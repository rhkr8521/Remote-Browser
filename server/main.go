package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed web
var webFiles embed.FS

type Server struct {
	cfg     *Config
	auth    *Auth
	relay   *Relay
	stream  *Streamer
	desktop *Desktop
	files   *Files                 // 파일 주고받기를 껐으면 nil
	screen  atomic.Pointer[Screen] // 지금 보내는 화면. 바꿀 때는 resize를 잡는다

	appMu   sync.Mutex
	app     *Screen // 앱 화면. 처음 열 때 만든다
	wantApp atomic.Bool

	chromeGone atomic.Bool // 보이는 Chrome 창이 없다(닫았거나 최소화했다)

	mu      sync.Mutex
	clients map[*Client]struct{}
	last    *Client // 마지막으로 조작한 사람
	drawn   drawCounter
	health  Monitor

	resize             sync.Mutex // 아래 값과 화면 크기를 지킨다
	limit              *limiter
	limiters           [2]*limiter // 창 모드, 전체 화면
	fullscreen, shrunk bool        // 전체 화면인지, 그래서 Chrome도 줄였는지
	still              bool        // 화면이 멈춰 있어 원래 해상도로 보내는 중
	wantW, wantH       int         // 사용자의 창 크기
	outW, outH         int         // 보내는 영상 크기
	outFast            bool
}

type Client struct {
	srv   *Server
	ws    *websocket.Conn
	token string
	send  chan any
	done  chan struct{}
	once  sync.Once
	peer  *Peer
	keys  map[byte]bool
	btns  map[byte]bool
	relay []iceServer

	byName bool // 도메인 이름으로 접속했다
}

type message struct {
	T    string  `json:"t"`
	SDP  string  `json:"sdp"`
	Host string  `json:"host"`
	W    int     `json:"w"`
	H    int     `json:"h"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	B    int     `json:"b"`
	D    bool    `json:"d"`
	C    string  `json:"c"`
	S    string  `json:"s"`
}

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		c := http.Client{Timeout: 3 * time.Second}
		r, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", envInt("PORT", 8080, 1, 65535)))
		if err != nil || r.StatusCode != 200 {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "apps" {
		runAppHost()
	}
	if len(os.Args) > 2 && os.Args[1] == "open" {
		if err := openLink(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && slices.Contains([]string{"blocked", "unblock", "status"}, os.Args[1]) {
		os.Exit(runAdmin(os.Args[1:]))
	}
	gstInit()
	if len(os.Args) > 1 && os.Args[1] == "bench" {
		p := chooseEncoder(env("ENCODER", "auto"), envInt("FPS", 60, 5, 120))
		fmt.Printf(tr("선택: %s, %d fps, 최대 %d 픽셀\n", "Selected: %s, %d fps, up to %d pixels\n"), p.Enc.Name, p.FPS, p.MaxPixels)
		return
	}
	cfg := loadConfig()
	tlsCfg, err := loadTLS(cfg)
	if err != nil {
		log.Fatalf(tr("TLS 인증서 오류: %v", "TLS certificate error: %v"), err)
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", cfg.Port))
	if err != nil {
		log.Fatal(err)
	}
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{Port: cfg.Port})
	if err != nil {
		log.Fatal(err)
	}
	udp.SetWriteBuffer(4 << 20)
	udp.SetReadBuffer(1 << 20)

	profile := chooseEncoder(cfg.Encoder, cfg.FPS)
	log.Printf(tr("영상: %s, %d fps", "Video: %s, %d fps"), profile.Enc.Name, profile.FPS)
	desktop, err := startDesktop(cfg, profile.FPS)
	if err != nil {
		log.Fatal(err)
	}
	web, media := splitListener(ln, tlsCfg)
	stream, err := newStreamer(cfg, profile, udp, media)
	if err != nil {
		log.Fatal(err)
	}
	s := &Server{cfg: cfg, auth: newAuth(cfg), stream: stream, desktop: desktop, clients: map[*Client]struct{}{}}
	s.resetLimits()
	s.auth.onLogout = s.kick
	if s.relay = newRelay(cfg); s.relay != nil {
		go s.relay.get() // 미리 받아 두면 첫 접속이 빠르고, 키가 틀렸으면 로그로 바로 알 수 있다
	}
	s.auth.failFile = filepath.Join(cfg.DataDir, "auth", "fails.json")
	s.auth.loadFails()
	go s.serveAdmin()
	s.screen.Store(desktop.screen)
	if err := s.watch(desktop.screen); err != nil {
		log.Fatalf(tr("X 이벤트 오류: %v", "X event error: %v"), err)
	}
	stream.start()
	go s.monitor()
	if cfg.Files {
		if s.files, err = newFiles(s, filepath.Join(cfg.DataDir, "transfer")); err == nil {
			err = startPortal(desktop, s.files)
		}
		if err != nil {
			log.Printf(tr("파일 올리기를 켤 수 없습니다: %v", "Could not enable file uploads: %v"), err)
		}
		if s.files != nil {
			go s.files.run()
		}
	}
	desktop.startChrome()
	if cfg.Apps {
		go s.listenOpen()
	}

	httpSrv := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(quiet{}, "", 0)}
	go func() { log.Fatal(httpSrv.Serve(web)) }()
	if !cfg.Auth {
		log.Print(tr("경고: 로그인이 꺼져 있습니다. 주소를 아는 누구나 이 브라우저를 쓸 수 있습니다.", "Warning: login is off. Anyone who knows the address can use this browser."))
	}
	log.Printf(tr("준비 완료: http://<서버 주소>:%d (https도 같은 포트)", "Ready: http://<server address>:%d (https on the same port)"), cfg.Port)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	log.Print(tr("종료 중...", "Shutting down..."))
	var wg sync.WaitGroup
	if cfg.Apps {
		wg.Add(1)
		go func() { defer wg.Done(); s.stopApp() }()
	}
	desktop.stop()
	wg.Wait()
}

// 자체 서명 인증서 때문에 생기는 TLS 핸드셰이크 로그는 버린다.
type quiet struct{}

func (quiet) Write(b []byte) (int, error) { return len(b), nil }

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFiles, "web")
	mux.Handle("GET /", http.FileServerFS(static))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/status", s.auth.status)
	mux.HandleFunc("POST /api/login", s.auth.login)
	mux.HandleFunc("POST /api/logout", s.auth.logout)
	mux.HandleFunc("GET /ws", s.serveWS)
	mux.HandleFunc("GET /api/apps", s.guard(nil, s.listApps))
	mux.HandleFunc("POST /api/apps/{id}/{action}", s.guard(nil, s.appAction))
	if f := s.files; f != nil {
		mux.HandleFunc("GET /api/files/{id}", s.guard(&s.cfg.Files, f.get))
		mux.HandleFunc("DELETE /api/files/{id}", s.guard(&s.cfg.Files, f.discard))
		mux.HandleFunc("PUT /api/uploads/{id}", s.guard(&s.cfg.Files, f.put))
		mux.HandleFunc("POST /api/uploads/{id}", s.guard(&s.cfg.Files, f.end))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.ForceHTTPS && !isHTTPS(r, s.cfg) && r.URL.Path != "/healthz" {
			http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; media-src 'self' blob:; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		mux.ServeHTTP(w, r)
	})
}

// gorilla의 기본 CheckOrigin은 다른 사이트에서 온 연결을 거부한다.
var upgrader = websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	if !s.auth.ok(r) {
		http.Error(w, "login required", http.StatusUnauthorized)
		return
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(2 << 20)
	c := &Client{srv: s, ws: ws, token: s.auth.token(r), send: make(chan any, 64), done: make(chan struct{}), byName: byName(r.Host),
		keys: map[byte]bool{}, btns: map[byte]bool{}}
	s.mu.Lock()
	s.clients[c] = struct{}{}
	sc := s.screen.Load()
	c.send <- map[string]any{"t": "app", "id": sc.id}
	c.send <- map[string]any{"t": "ime", "on": sc.ime.ready()}
	c.send <- map[string]any{"t": "gone", "on": s.chromeGone.Load()}
	if m := sc.cursor.Load(); m != nil {
		c.send <- *m
	}
	s.mu.Unlock()
	ip, start := s.auth.clientIP(r), time.Now()
	log.Printf(tr("접속 시작 (%s)", "Connected (%s)"), ip)
	go c.writeLoop()
	c.readLoop()
	log.Printf(tr("접속 끝 (%s, %s)", "Disconnected (%s, %s)"), ip, time.Since(start).Round(time.Second))
}

func (c *Client) push(v any) {
	select {
	case c.send <- v:
	case <-c.done:
	default: // 밀린 연결 때문에 다른 사용자가 멈추지 않게 버린다
	}
}

func (c *Client) close() { c.once.Do(func() { close(c.done); c.ws.Close() }) }

func (c *Client) writeLoop() {
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	defer c.close()
	for {
		var err error
		select {
		case v := <-c.send:
			c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			err = c.ws.WriteJSON(v)
		case <-ping.C:
			c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			err = c.ws.WriteMessage(websocket.PingMessage, nil)
		case <-c.done:
			return
		}
		if err != nil {
			return
		}
	}
}

func (c *Client) readLoop() {
	defer c.cleanup()
	alive := func(string) error { return c.ws.SetReadDeadline(time.Now().Add(40 * time.Second)) }
	c.ws.SetPongHandler(alive)
	for {
		alive("")
		_, b, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		var m message
		if json.Unmarshal(b, &m) == nil {
			c.handle(&m)
		}
	}
}

// 연결이 끊긴 순간 누르고 있던 키와 버튼이 눌린 채로 남지 않게 한다.
func (c *Client) releaseAll() {
	for k := range c.keys {
		c.srv.screen.Load().input.key(k, false)
	}
	for b := range c.btns {
		c.srv.screen.Load().input.button(b, false)
	}
	clear(c.keys)
	clear(c.btns)
}

func (c *Client) cleanup() {
	c.close()
	c.releaseAll()
	if c.peer != nil {
		c.peer.close()
	}
	c.srv.mu.Lock()
	delete(c.srv.clients, c)
	if c.srv.last == c {
		c.srv.last = nil
	}
	c.srv.mu.Unlock()
}

func (s *Server) connected(c *Client) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.clients[c]
	return ok
}

func (s *Server) sameLogin(token string) *Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		if c.token == token {
			return c
		}
	}
	return nil
}

// lastUser는 파일을 주고받을 사람이다. 아무도 조작하지 않았으면 접속한 사람 중 하나를 고른다.
func (s *Server) lastUser() *Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last != nil {
		return s.last
	}
	for c := range s.clients {
		return c
	}
	return nil
}

func (c *Client) handle(m *message) {
	s := c.srv
	if m.T == "b" || m.T == "k" {
		s.mu.Lock()
		s.last = c
		s.mu.Unlock()
	}
	input := s.screen.Load().input
	switch m.T {
	case "offer":
		if c.peer != nil {
			c.peer.close()
			c.peer = nil
		}
		if s.stream.idle() { // 혼자 새로 접속했으면 예전에 낮춘 화질을 잊고 다시 판단한다
			s.resize.Lock()
			s.resetLimits()
			s.resize.Unlock()
		}
		s.setSize(m.W, m.H)
		p, sdp, err := s.stream.connect(m.SDP, s.hostIPs(m.Host), c.relay, func() {})
		if err != nil {
			log.Printf(tr("연결 협상 실패: %v", "Could not negotiate the connection: %v"), err)
			c.push(map[string]any{"t": "error"})
			return
		}
		c.peer = p
		s.resize.Lock()
		c.push(map[string]any{"t": "answer", "sdp": sdp, "w": s.screen.Load().w, "h": s.screen.Load().h})
		s.resize.Unlock()
	case "ice": // 브라우저가 연결을 시작하기 전에 묻는다
		c.relay = nil
		if c.byName {
			c.relay = s.relay.get()
		}
		c.push(map[string]any{"t": "ice", "servers": c.relay})
	case "cand":
		if c.peer != nil && c.relay != nil {
			c.peer.addCandidate(m.S)
		}
	case "size":
		s.setSize(m.W, m.H)
	case "m":
		input.move(int(m.X), int(m.Y))
	case "b":
		b, ok := map[int]byte{0: 1, 1: 2, 2: 3, 3: 8, 4: 9}[m.B]
		if !ok || (!m.D && !c.btns[b]) {
			return
		}
		input.move(int(m.X), int(m.Y))
		input.button(b, m.D)
		if m.D {
			c.btns[b] = true
		} else {
			delete(c.btns, b)
		}
	case "w":
		input.wheel(int(m.X), int(m.Y))
	case "k":
		k, ok := keycodes[m.C]
		if !ok || (!m.D && !c.keys[k]) {
			return
		}
		input.key(k, m.D)
		if m.D {
			c.keys[k] = true
		} else {
			delete(c.keys, k)
		}
	case "x":
		input.text(m.S)
	case "ime": // 조합 중
		input.compose(m.S)
	case "imc": // 조합 끝
		input.commit(m.S)
	case "paste":
		input.paste(m.S)
	case "up":
		c.releaseAll()
	case "stat":
		if c.peer != nil {
			c.push(s.stat())
		}
	}
}

func (s *Server) setSize(w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	if w < minW { // Chrome 창은 이보다 좁아지지 않아 오른쪽이 잘린다. 비율을 지켜 키우고 줄여서 보여 준다
		w, h = minW, h*minW/w
	}
	s.resize.Lock()
	defer s.resize.Unlock()
	s.wantW, s.wantH = w, h
	s.applySize()
}

// applySize는 화면을 사용자의 창 크기에 맞춘다. 서버가 느리면 Chrome의 크기는
// 그대로 두고 보내는 영상만 줄인다. resize를 잡고 불러야 한다.
func (s *Server) applySize() {
	d := s.screen.Load()
	w, h := fitSize(s.wantW, s.wantH, maxW*maxH)
	if s.shrunk {
		w, h = fitSize(w, h, s.limit.pixels)
	}
	pixels, fast := s.limit.pixels, s.limit.fast
	if s.still { // 멈춘 화면은 부담이 없으므로 원래 해상도로 선명하게 보낸다
		pixels, fast = maxW*maxH, false
	}
	ow, oh := fitSize(w, h, pixels)
	hz := s.limit.fps
	if w == d.w && h == d.h && hz == d.hz && ow == s.outW && oh == s.outH && fast == s.outFast {
		return
	}
	s.stream.pauseCapture(func() {
		moved := w != d.w || h != d.h
		if d.resize(w, h, hz) && moved {
			time.Sleep(150 * time.Millisecond) // Chrome이 새 크기로 그리기 전의 빈 화면을 보내지 않는다
		}
		s.outW, s.outH = fitSize(d.w, d.h, pixels)
		s.outFast = fast
		s.stream.display = d.display
		s.stream.setOutput(s.outW, s.outH, d.hz, s.outFast)
	})
	s.stream.needKey.Store(true)
	s.broadcast(map[string]any{"t": "size", "w": d.w, "h": d.h})
}

// stat은 디버그 화면에 보여 줄 서버 쪽 정보다.
func (s *Server) stat() map[string]any {
	h, enc := s.health.get(), s.stream.enc.Load()
	s.resize.Lock()
	hz, limited := s.screen.Load().hz, s.screen.Load().hz < s.cfg.FPS || s.outW < min(maxW, s.wantW)&^1
	s.resize.Unlock()
	drawGPU, drawNote := s.desktop.drawInfo()
	return map[string]any{"t": "stat", "kbps": s.stream.targetKbps(), "enc": enc.Name, "hw": enc.Hardware, "encGPU": enc.maker(), "gpuNote": s.stream.profile.GPUNote,
		"captured": h.Captured, "drawn": h.Drawn, "hz": hz, "cpu": h.CPU, "chromeGPU": h.ChromeGPU, "drawGPU": drawGPU, "drawNote": drawNote, "limited": limited}
}

// hostIPs는 사용자가 주소창에 친 이름을 IP로 바꾼다.
func (s *Server) hostIPs(host string) []string {
	if len(s.cfg.PublicIPs) > 0 {
		return s.cfg.PublicIPs
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil {
		if ip.To4() != nil {
			return []string{ip.String()}
		}
		return nil
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return []string{"127.0.0.1"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ips, _ := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	var out []string
	for _, ip := range ips {
		if len(out) < 4 {
			out = append(out, ip.String())
		}
	}
	return out
}

func (s *Server) broadcast(v any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		c.push(v)
	}
}

// watch는 화면에 입력 장치를 붙이고 변화를 지켜본다. 보이지 않는 화면의 변화는 보내지 않는다.
func (s *Server) watch(sc *Screen) (err error) {
	if sc.input, err = newInput(sc); err != nil {
		return err
	}
	active := func() bool { return s.screen.Load() == sc }
	if sc.ime, err = newIME(sc.imeSocket, func(on bool) {
		if active() {
			s.broadcast(map[string]any{"t": "ime", "on": on})
		}
	}); err != nil {
		return err
	}
	return watchX(sc, func(m cursorMsg) {
		sc.cursor.Store(&m)
		if active() {
			s.broadcast(m)
		}
	}, func(t string) {
		if active() {
			s.broadcast(map[string]any{"t": "clip", "s": t})
		}
	}, func(t time.Time) {
		if active() {
			screenChanged()
			s.drawn.tick(t)
		}
	}, func(on bool) {
		sc.full.Store(on)
		if active() {
			s.onFullscreen(on)
		}
	}, func(on bool) { s.onWindows(sc, on) })
}

// kick은 로그아웃한 세션의 화면 연결을 바로 끊는다.
func (s *Server) kick(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		if c.token == token {
			c.close()
		}
	}
}
