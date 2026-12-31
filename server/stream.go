package main

import (
	"fmt"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/nack"
	"github.com/pion/logging"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
)

const (
	h264Fmtp = "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"
	opusFmtp = "minptime=10;useinbandfec=1;stereo=1;sprop-stereo=1"
	minKbps  = 500
)

// Streamer는 화면과 소리를 한 번만 인코딩해 접속한 모든 사용자에게 보낸다.
type Streamer struct {
	cfg     *Config
	profile VideoProfile
	api     *webrtc.API
	video   *webrtc.TrackLocalStaticRTP
	audio   *webrtc.TrackLocalStaticRTP

	mu    sync.Mutex
	peers map[*Peer]struct{}
	wake  *sync.Cond

	captureMu       sync.Mutex // 화면 캡처 중이거나 크기를 바꾸는 동안 잡는다
	outW, outH, fps int        // 보내는 영상의 크기와 목표 프레임. captureMu로 지킨다
	display         string     // 캡처할 화면. captureMu로 지킨다
	enc             atomic.Pointer[Encoder]
	hold            atomic.Int32
	needKey         atomic.Bool
	frames          atomic.Int64 // 지금까지 인코딩한 프레임
	bytes           atomic.Int64 // 지금까지 인코딩한 양
}

type Peer struct {
	s    *Streamer
	pc   *webrtc.PeerConnection
	rate *rateControl
}

func newStreamer(cfg *Config, profile VideoProfile, udp net.PacketConn, tcp net.Listener) (*Streamer, error) {
	m := &webrtc.MediaEngine{}
	fb := []webrtc.RTCPFeedback{{Type: "nack"}, {Type: "nack", Parameter: "pli"}, {Type: "ccm", Parameter: "fir"}}
	h264 := webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: h264Fmtp, RTCPFeedback: fb}
	opus := webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2, SDPFmtpLine: opusFmtp}
	for _, r := range []struct {
		c    webrtc.RTPCodecCapability
		pt   webrtc.PayloadType
		kind webrtc.RTPCodecType
	}{
		{h264, 102, webrtc.RTPCodecTypeVideo},
		{webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeRTX, ClockRate: 90000, SDPFmtpLine: "apt=102"}, 103, webrtc.RTPCodecTypeVideo},
		{opus, 111, webrtc.RTPCodecTypeAudio},
	} {
		if err := m.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: r.c, PayloadType: r.pt}, r.kind); err != nil {
			return nil, err
		}
	}

	reg := &interceptor.Registry{}
	resend, err := nack.NewResponderInterceptor(nack.ResponderSize(4096))
	if err != nil {
		return nil, err
	}
	reg.Add(resend)
	if err := webrtc.ConfigureRTCPReports(reg); err != nil {
		return nil, err
	}

	lf := logging.NewDefaultLoggerFactory()
	se := webrtc.SettingEngine{LoggerFactory: lf}
	se.SetICEUDPMux(webrtc.NewICEUDPMux(lf.NewLogger("ice-udp"), udp))
	se.SetICETCPMux(webrtc.NewICETCPMux(lf.NewLogger("ice-tcp"), tcp, 64))
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeTCP4})
	se.SetICETimeouts(5*time.Second, 15*time.Second, 2*time.Second)

	s := &Streamer{cfg: cfg, profile: profile, peers: map[*Peer]struct{}{},
		api: webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(reg), webrtc.WithSettingEngine(se))}
	s.wake = sync.NewCond(&s.mu)
	s.setOutput(1920, 1080, profile.FPS, false)
	// 스트림 ID가 같아야 브라우저가 영상과 소리를 동기화한다.
	if s.video, err = webrtc.NewTrackLocalStaticRTP(h264, "video", "screen"); err != nil {
		return nil, err
	}
	if s.audio, err = webrtc.NewTrackLocalStaticRTP(opus, "audio", "screen"); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Streamer) start() {
	go s.videoLoop()
	go s.audioLoop()
}

// 보는 사람이 없으면 캡처와 인코딩을 멈춰 CPU를 쓰지 않는다.
func (s *Streamer) waitForPeers() {
	s.mu.Lock()
	for len(s.peers) == 0 {
		s.wake.Wait()
	}
	s.mu.Unlock()
}

func (s *Streamer) idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.peers) == 0
}

func (s *Streamer) targetKbps() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.cfg.MaxBitrate
	for p := range s.peers {
		t = min(t, p.rate.get())
	}
	return t
}

func (s *Streamer) videoLoop() {
	pack := rtp.NewPacketizer(1200, 0, 0, &codecs.H264Payloader{}, rtp.NewRandomSequencer(), 90000)
	for {
		s.waitForPeers()
		if s.hold.Load() > 0 {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		if err := s.captureVideo(pack); err != nil {
			log.Printf(tr("영상 캡처 오류, 다시 시작합니다: %v", "Video capture error, restarting: %v"), err)
			time.Sleep(time.Second)
		}
	}
}

func (s *Streamer) captureVideo(pack rtp.Packetizer) error {
	s.captureMu.Lock()
	defer s.captureMu.Unlock()
	kbps := s.targetKbps()
	enc := s.enc.Load()
	src := fmt.Sprintf("ximagesrc name=screen display-name=%s use-damage=false show-pointer=false ! video/x-raw,framerate=%d/1", s.display, s.fps)
	p, err := NewPipeline(enc.pipeline(src, s.outW, s.outH, kbps))
	if err != nil {
		return err
	}
	defer p.Close()
	lastKey, lastRate := time.Now(), time.Now()
	for {
		f, err := p.Pull(100)
		if err != nil {
			return err
		}
		if s.hold.Load() > 0 || s.idle() {
			return nil
		}
		now := time.Now()
		if s.needKey.Load() && now.Sub(lastKey) > 300*time.Millisecond {
			s.needKey.Store(false)
			lastKey = now
			p.Keyframe()
		}
		if enc.BitrateProp != "" && now.Sub(lastRate) > 50*time.Millisecond {
			lastRate = now
			if t := s.targetKbps(); t < kbps*97/100 || t > kbps*103/100 || (t == s.cfg.MaxBitrate && t != kbps) {
				kbps = t
				p.SetInt(enc.BitrateProp, kbps)
			}
		}
		if f == nil {
			continue
		}
		s.frames.Add(1)
		ts := uint32(f.Time / 100000 * 9)
		s.bytes.Add(int64(len(f.Data)))
		for _, pkt := range pack.Packetize(f.Data, 0) {
			pkt.Timestamp = ts
			s.video.WriteRTP(pkt)
		}
	}
}

func (s *Streamer) audioLoop() {
	const frame = 480 // 10ms
	desc := fmt.Sprintf("pulsesrc device=out.monitor provide-clock=false buffer-time=60000 latency-time=10000"+
		" ! audio/x-raw,format=S16LE,rate=48000,channels=2 ! opusenc bitrate=%d frame-size=10 audio-type=generic"+
		" ! appsink name=sink sync=false max-buffers=50", s.cfg.AudioBitrate*1000)
	var seq uint16
	var ts uint32
	for {
		s.waitForPeers()
		p, err := NewPipeline(desc)
		if err != nil {
			log.Printf(tr("소리 캡처 오류: %v", "Audio capture error: %v"), err)
			time.Sleep(time.Second)
			continue
		}
		for !s.idle() {
			f, err := p.Pull(200)
			if err != nil {
				log.Printf(tr("소리 캡처 오류, 다시 시작합니다: %v", "Audio capture error, restarting: %v"), err)
				time.Sleep(time.Second)
				break
			}
			if f == nil {
				continue
			}
			// 평소에는 일정하게 증가시키고, 실제 시각과 크게 벌어졌을 때만 맞춘다.
			ts += frame
			want := uint32(f.Time / 125000 * 6)
			if d := int32(want - ts); d > 1920 || d < -1920 {
				ts = want
			}
			seq++
			s.audio.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: seq, Timestamp: ts}, Payload: f.Data})
		}
		p.Close()
	}
}

// setOutput은 보내는 영상의 크기와 프레임, 인코더를 정한다. pauseCapture 안에서 불러야 한다.
func (s *Streamer) setOutput(w, h, fps int, fast bool) {
	s.outW, s.outH, s.fps = w, h, fps
	enc := s.profile.Enc
	if fast {
		enc = *s.profile.Fast
	}
	s.enc.Store(&enc)
}

// pauseCapture는 화면 크기를 바꾸는 동안 캡처를 멈춘다.
func (s *Streamer) pauseCapture(fn func()) {
	s.hold.Add(1)
	s.captureMu.Lock()
	fn()
	s.hold.Add(-1)
	s.captureMu.Unlock()
}

// connect는 브라우저의 offer를 받아 answer를 돌려준다.
func (s *Streamer) connect(offer string, hostIPs []string, relay []iceServer, onClose func()) (*Peer, string, error) {
	pc, err := s.api.NewPeerConnection(webrtc.Configuration{ICEServers: pionServers(relay)})
	if err != nil {
		return nil, "", err
	}
	p := &Peer{s: s, pc: pc, rate: newRateControl(s.cfg.MaxBitrate)}
	fail := func(err error) (*Peer, string, error) { pc.Close(); return nil, "", err }

	for _, t := range []*webrtc.TrackLocalStaticRTP{s.video, s.audio} {
		sender, err := pc.AddTrack(t)
		if err != nil {
			return fail(err)
		}
		go p.readRTCP(sender, t == s.video)
	}
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		switch st {
		case webrtc.PeerConnectionStateConnected:
			if pair, err := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair(); err == nil && pair != nil {
				how := tr("직접", "direct")
				if pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay {
					how = tr("중계", "relayed")
				}
				log.Printf(tr("영상 연결됨 (%s, %s)", "Video connected (%s, %s)"), pair.Local.Protocol, how)
			}
			s.mu.Lock()
			s.peers[p] = struct{}{}
			s.wake.Broadcast()
			s.mu.Unlock()
			s.needKey.Store(true)
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			s.remove(p)
			onClose()
		}
	})
	pc.OnDataChannel(func(d *webrtc.DataChannel) { p.probe(d) })
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return fail(err)
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return fail(err)
	}
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		return fail(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
	return p, addHostCandidates(pc.LocalDescription().SDP, hostIPs), nil
}

// probe는 영상과 같은 경로로 작은 패킷을 주고받아 지연 변화를 빠르게 알아낸다.
func (p *Peer) probe(d *webrtc.DataChannel) {
	start := time.Now()
	var sentKbps atomic.Int64 // 최근 0.5초 동안 보낸 속도
	d.OnMessage(func(m webrtc.DataChannelMessage) {
		var sent, kbps float64
		if n, _ := fmt.Sscanf(string(m.Data), "%g %g", &sent, &kbps); n == 2 {
			if rtt := time.Since(start).Seconds()*1000 - sent; rtt >= 0 && kbps >= 0 {
				p.rate.onProbe(rtt, kbps, sentKbps.Load())
			}
		}
	})
	d.OnOpen(func() {
		var past []int64
		for d.ReadyState() == webrtc.DataChannelStateOpen {
			if past = append(past, p.s.bytes.Load()); len(past) > 5 {
				sentKbps.Store((past[len(past)-1] - past[0]) * 8 / 500)
				past = past[1:]
			}
			if d.SendText(fmt.Sprintf("%.1f", time.Since(start).Seconds()*1000)) != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
}

// addCandidate는 브라우저가 알려 준 바깥 주소나 중계 주소로도 연결을 시도하게 한다.
func (p *Peer) addCandidate(c string) {
	mid, line := "0", uint16(0)
	if err := p.pc.AddICECandidate(webrtc.ICECandidateInit{Candidate: c, SDPMid: &mid, SDPMLineIndex: &line}); err != nil {
		log.Printf(tr("연결 주소를 쓸 수 없습니다: %v", "Could not use the connection address: %v"), err)
	}
}

func (p *Peer) close() {
	p.s.remove(p)
	p.pc.Close()
}

func (s *Streamer) remove(p *Peer) {
	s.mu.Lock()
	delete(s.peers, p)
	s.mu.Unlock()
}

func (p *Peer) readRTCP(sender *webrtc.RTPSender, video bool) {
	ssrc := uint32(sender.GetParameters().Encodings[0].SSRC)
	for {
		pkts, _, err := sender.ReadRTCP()
		if err != nil {
			return
		}
		if !video {
			continue
		}
		for _, pkt := range pkts {
			switch r := pkt.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				p.s.needKey.Store(true)
			case *rtcp.ReceiverReport:
				for _, rep := range r.Reports {
					if rep.SSRC == ssrc { // 재전송(RTX) 스트림의 보고는 제외
						p.rate.onReport(rep.LastSequenceNumber, rep.TotalLost)
					}
				}
			}
		}
	}
}

// addHostCandidates는 컨테이너 내부 IP로 만들어진 후보를 사용자가 실제로 접속한
// 주소로도 복제한다. 덕분에 서버 IP를 따로 설정하지 않아도 된다.
func addHostCandidates(sdp string, ips []string) string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(sdp, "\r\n") {
		if f := strings.Fields(line); strings.HasPrefix(line, "a=candidate:") && len(f) >= 8 {
			for i, ip := range ips {
				g := append([]string(nil), f...)
				g[0] = fmt.Sprintf("a=candidate:9%d%s", i, map[bool]string{true: "1", false: "2"}[strings.EqualFold(f[2], "udp")])
				g[4] = ip
				key := strings.ToLower(f[2]) + f[1] + ip
				if !seen[key] {
					seen[key] = true
					out = append(out, strings.Join(g, " "))
				}
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\r\n")
}

// rateControl은 손실률과 지연 증가를 보고 비트레이트를 조절한다.
// 무선에서 흔한 몇 % 손실은 재전송으로 복구되므로 화질을 낮추지 않고,
// 회선이 실제로 막혔을 때(지연 급증, 큰 손실)만 받은 속도에 맞춰 낮춘다.
type rateControl struct {
	mu        sync.Mutex
	now       func() time.Time
	kbps      float64
	max       float64
	ceiling   float64 // 마지막으로 막혔던 속도. 이 근처까지는 빠르게 회복한다
	minRTT    float64
	recent    []float64
	lastQueue float64
	lastDown  time.Time
	lastUp    time.Time
	started   bool
	seq       uint32
	lost      int32
	since     time.Time
}

func newRateControl(maxKbps int) *rateControl {
	return &rateControl{now: time.Now, kbps: float64(min(maxKbps, 8000)), max: float64(maxKbps)}
}

func (r *rateControl) get() int { r.mu.Lock(); defer r.mu.Unlock(); return int(r.kbps) }

func (r *rateControl) down(kbps float64) {
	r.lastDown = r.now()
	r.kbps = min(r.max, max(minKbps, kbps))
}

func (r *rateControl) up() {
	now := r.now()
	if now.Sub(r.lastDown) < 1500*time.Millisecond || now.Sub(r.lastUp) < time.Second {
		return
	}
	r.lastUp = now
	step := 1.12
	if now.Sub(r.lastDown) > 15*time.Second || r.kbps > r.ceiling*1.1 {
		r.ceiling = 0
	}
	if r.ceiling > 0 {
		step = 1.04
		if r.kbps < r.ceiling*0.85 {
			step = 1.25
		}
	}
	r.kbps = min(r.max, r.kbps*step)
}

// onReport는 수신 보고의 누적값으로 손실률을 구한다. 표본이 적으면 기다린다.
func (r *rateControl) onReport(seq, totalLost uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	lost := int32(totalLost<<8) >> 8 // 24비트 부호 있는 값
	if !r.started {
		r.started, r.seq, r.lost, r.since = true, seq, lost, r.now()
		return
	}
	n := seq - r.seq
	if age := r.now().Sub(r.since); age < 900*time.Millisecond || (n < 150 && age < 3*time.Second) || n == 0 {
		return
	}
	loss := float64(max(0, lost-r.lost)) / float64(n)
	r.seq, r.lost, r.since = seq, lost, r.now()
	switch {
	case loss > 0.10 && r.now().Sub(r.lastDown) < 2*time.Second:
		// 방금 낮춘 회선 막힘이 뒤늦게 보고된 것이다
	case loss > 0.10:
		r.ceiling = r.kbps
		r.down(r.kbps * (1 - loss))
	case loss < 0.05:
		r.up()
	}
}

// onProbe는 0.1초마다 잰 왕복 시간(ms)과 최근 수신 속도를 받는다.
// 세 번 연속으로 지연이 늘었으면 회선에 패킷이 쌓이는 중이므로 곧바로 낮춘다.
//
// 보낸 만큼 다 받고 있다면 회선이 아니라 서버나 접속한 PC가 바빠 응답이 늦은 것이다.
func (r *rateControl) onProbe(rtt, recvKbps float64, sentKbps int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.minRTT == 0 || rtt < r.minRTT {
		r.minRTT = rtt
	} else {
		r.minRTT += (rtt - r.minRTT) * 0.001 // 경로가 바뀐 경우를 천천히 따라간다
	}
	r.recent = append(r.recent, rtt)
	if len(r.recent) > 3 {
		r.recent = r.recent[1:]
	}
	queue := slices.Min(r.recent) - r.minRTT
	if len(r.recent) < 3 || queue < 50 || (queue < 600 && recvKbps >= float64(sentKbps)*0.85) {
		return
	}
	since := r.now().Sub(r.lastDown)
	if since < 400*time.Millisecond || (since < 2*time.Second && queue < r.lastQueue*0.9) {
		return // 이미 낮췄고 밀린 패킷이 빠지는 중
	}
	r.lastQueue = queue
	// 화면이 멈춰 있어 받은 양이 적은 경우에는 한 번에 많이 내리지 않는다.
	r.ceiling = min(r.kbps, max(recvKbps, r.kbps*0.5))
	r.down(r.ceiling * 0.8)
}
