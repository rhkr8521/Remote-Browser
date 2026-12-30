package main

import (
	"fmt"
	"log"
	"runtime"
	"strings"
	"time"
)

// Encoder는 GStreamer 인코더 하나와 그 앞단 색상 변환을 묶은 것이다.
type Encoder struct {
	Name        string
	Hardware    bool
	Element     string
	Chain       string // %d 자리에 kbps
	BitrateProp string // 비어 있으면 재생 중 비트레이트 변경 불가
	fps         float64
}

type VideoProfile struct {
	Enc       Encoder
	FPS       int
	MaxPixels int
}

func encoders() []Encoder {
	threads := max(2, min(8, runtime.NumCPU()*2/3))
	conv := fmt.Sprintf("videoconvert n-threads=%d", min(4, threads))
	x264 := func(preset string) string {
		return conv + " ! video/x-raw,format=I420 ! x264enc name=enc tune=zerolatency speed-preset=" + preset +
			fmt.Sprintf(" threads=%d", threads) + " key-int-max=600 vbv-buf-capacity=150 bitrate=%d"
	}
	va := func(el string) string {
		return "vapostproc ! video/x-raw(memory:VAMemory),format=NV12 ! " + el +
			" name=enc rate-control=cbr b-frames=0 ref-frames=1 key-int-max=600 bitrate=%d"
	}
	return []Encoder{
		{Name: "nvenc", Hardware: true, Element: "nvh264enc", BitrateProp: "bitrate",
			Chain: conv + " ! video/x-raw,format=NV12 ! nvh264enc name=enc preset=low-latency-hq rc-mode=cbr zerolatency=true gop-size=600 bitrate=%d"},
		{Name: "vaapi", Hardware: true, Element: "vah264enc", BitrateProp: "bitrate", Chain: va("vah264enc")},
		{Name: "vaapi-lp", Hardware: true, Element: "vah264lpenc", BitrateProp: "bitrate", Chain: va("vah264lpenc")},
		{Name: "v4l2", Hardware: true, Element: "v4l2h264enc",
			Chain: conv + " ! video/x-raw,format=I420 ! v4l2h264enc name=enc extra-controls=\"controls,repeat_sequence_header=1,video_bitrate=%d000\" ! video/x-h264,level=(string)4.2"},
		{Name: "x264", Element: "x264enc", BitrateProp: "bitrate", Chain: x264("superfast")},
		{Name: "x264-fast", Element: "x264enc", BitrateProp: "bitrate", Chain: x264("ultrafast")},
	}
}

func (e Encoder) pipeline(src string, kbps int) string {
	return src + " ! " + fmt.Sprintf(e.Chain, kbps) +
		" ! video/x-h264,profile=constrained-baseline ! h264parse config-interval=-1" +
		" ! video/x-h264,stream-format=byte-stream,alignment=au ! appsink name=sink sync=false max-buffers=4"
}

// measure는 1080p를 실제로 인코딩해 초당 프레임 수를 잰다.
func (e Encoder) measure() (float64, error) {
	src := "videotestsrc horizontal-speed=7 num-buffers=240 ! video/x-raw,format=BGRx,width=1920,height=1080,framerate=60/1"
	p, err := NewPipeline(e.pipeline(src, 8000))
	if err != nil {
		return 0, err
	}
	defer p.Close()
	deadline := time.Now().Add(5 * time.Second)
	var start time.Time
	n := 0
	for time.Now().Before(deadline) {
		f, err := p.Pull(200)
		if err != nil {
			if n == 0 {
				return 0, err
			}
			break
		}
		if f == nil {
			continue
		}
		if n == 0 {
			start = time.Now()
			deadline = start.Add(1500 * time.Millisecond)
		}
		n++
	}
	if n < 5 {
		return 0, fmt.Errorf("프레임이 나오지 않음")
	}
	return float64(n-1) / time.Since(start).Seconds(), nil
}

// chooseEncoder는 장치 이름이 아니라 실측 속도로 인코더를 고른다.
// 하드웨어 인코더가 있어도 목표 프레임을 못 내는 GPU가 있기 때문이다.
func chooseEncoder(want string, fps int) VideoProfile {
	const full = maxW * maxH
	var tested []Encoder
	for _, e := range encoders() {
		if want != "auto" && e.Name != want && !(want == "vaapi" && e.Name == "vaapi-lp") {
			continue
		}
		if !gstHas(e.Element) {
			continue
		}
		v, err := e.measure()
		if err != nil {
			log.Printf("인코더 %-10s 사용 불가 (%s)", e.Name, strings.TrimSpace(err.Error()))
			continue
		}
		e.fps = v
		log.Printf("인코더 %-10s 1080p %.0f fps", e.Name, v)
		tested = append(tested, e)
		// Chrome 자체도 CPU를 쓰므로 소프트웨어 인코더에는 여유를 더 둔다.
		need := float64(fps) * 1.6
		if e.Hardware {
			need = float64(fps) * 1.3
		}
		if v >= need {
			// 1080p에서 잰 속도이므로 더 큰 화면은 여유가 있는 만큼만 허용한다.
			return VideoProfile{e, fps, min(full, int(1920*1080*v/need))}
		}
	}
	if len(tested) == 0 {
		if want != "auto" {
			log.Printf("ENCODER=%s 를 쓸 수 없어 자동 선택으로 바꿉니다", want)
			return chooseEncoder("auto", fps)
		}
		log.Fatal("사용할 수 있는 H.264 인코더가 없습니다")
	}
	best := tested[0]
	score := func(e Encoder) float64 {
		if e.Hardware {
			return e.fps * 1.5
		}
		return e.fps
	}
	for _, e := range tested {
		if score(e) > score(best) {
			best = e
		}
	}
	p := VideoProfile{best, fps, full}
	if score(best) < float64(fps)*1.6 {
		p.MaxPixels = hdPixels // 느린 장비에서는 해상도를 먼저 낮춘다
		if score(best)*2.25 < float64(fps)*1.6 {
			p.FPS = min(fps, 30)
		}
	}
	return p
}
