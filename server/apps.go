package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 앱(Claude)은 서버나 Chrome과 다른 사용자(dev)로, 다른 가상 화면에서 실행한다. 그래서 앱이
// Chrome의 로그인 정보를 읽거나 Chrome 화면을 엿볼 수 없다. 두 쪽은 아래 파일로만 이어진다.
const (
	appsSocket = "/run/rb-apps/apps.sock" // dev가 열고 서버가 접속한다
	openSocket = "/run/rb-open/open.sock" // 서버가 열고 dev가 접속한다
	appDisplay = ":1"
	appXauth   = "/run/rb-open/Xauthority" // 앱 화면에만 붙을 수 있는 키
)

/* ---------- dev 사용자로 도는 쪽 ---------- */

type appHost struct {
	mu    sync.Mutex
	state string // stopped, preparing, running, failed (밖에는 stopping도 알린다)
	cmd   *exec.Cmd
	quit  bool     // 사용자가 종료를 눌렀다
	again []string // 끝나는 중에 다시 열어 달라고 했으면 그때 쓸 값
}

func (h *appHost) get() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state == "running" && h.quit {
		return "stopping"
	}
	return h.state
}

// open은 앱을 시작한다. 이미 떠 있으면 그 창을 다시 보여 주거나 주소를 넘긴다.
func (h *appHost) open(link string) {
	args := []string{}
	if link != "" {
		args = append(args, link)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch h.state {
	case "preparing":
		return
	case "running":
		if h.quit { // 끝나는 중인 앱에 겹쳐 띄우지 않고, 끝난 뒤 다시 연다
			h.again = args
			return
		}
		cmd := exec.Command("claude-desktop", args...)
		if cmd.Start() == nil {
			go cmd.Wait()
		}
		return
	}
	h.state, h.quit, h.again = "preparing", false, nil
	go h.run(args)
}

func (h *appHost) run(args []string) {
	set := func(state string, cmd *exec.Cmd) {
		h.mu.Lock()
		h.state, h.cmd = state, cmd
		h.mu.Unlock()
	}
	up := exec.Command("claude-update")
	up.Stdout, up.Stderr = os.Stdout, os.Stderr
	if err := up.Run(); err != nil {
		log.Printf(tr("Claude를 내려받지 못했습니다: %v", "Could not download Claude: %v"), err)
		set("failed", nil)
		return
	}
	cmd := exec.Command("run-claude", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if os.Getenv("DEBUG") != "" {
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		log.Printf(tr("Claude 실행 실패: %v", "Could not start Claude: %v"), err)
		set("failed", nil)
		return
	}
	set("running", cmd)
	err := cmd.Wait()
	// 앱이 데이터를 모두 저장하고 끝날 때까지 기다린다. 그 전에 다시 열면 두 개가 겹친다.
	group := -cmd.Process.Pid
	syscall.Kill(group, syscall.SIGTERM)
	for i := 0; i < 80 && syscall.Kill(group, 0) == nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	syscall.Kill(group, syscall.SIGKILL)
	log.Printf(tr("Claude 종료됨 (%v)", "Claude exited (%v)"), err)
	h.mu.Lock()
	quit := h.quit
	h.mu.Unlock()
	if err != nil && !quit && time.Since(start) < 10*time.Second {
		set("failed", nil)
		return
	}
	set("stopped", nil)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.again != nil && h.state == "stopped" {
		args, h.again = h.again, nil
		h.state, h.quit = "preparing", false
		go h.run(args)
	}
}

func (h *appHost) stop() {
	h.mu.Lock()
	cmd := h.cmd
	h.quit = true
	h.mu.Unlock()
	if cmd == nil {
		return
	}
	pid := cmd.Process.Pid // 새 세션으로 시작했으므로 그룹 번호와 같다
	syscall.Kill(-pid, syscall.SIGTERM)
	time.AfterFunc(5*time.Second, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.cmd == cmd {
			syscall.Kill(-pid, syscall.SIGKILL)
		}
	})
}

func runAppHost() {
	ln, err := listenUnix(appsSocket)
	if err != nil {
		log.Fatalf(tr("앱 실행기 오류: %v", "App launcher error: %v"), err)
	}
	h := &appHost{state: "stopped"}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, h.get()) })
	mux.HandleFunc("POST /open", func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 16<<10))
		h.open(string(b))
	})
	mux.HandleFunc("POST /stop", func(http.ResponseWriter, *http.Request) { h.stop() })
	log.Fatal(http.Serve(ln, mux))
}

// listenUnix의 소켓은 폴더에 정해 둔 그룹만 접속할 수 있다.
func listenUnix(path string) (net.Listener, error) {
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	return ln, os.Chmod(path, 0o660)
}

// openLink는 앱이 원격 Chrome에 주소를 열 때(로그인 화면 등), 그리고 Chrome이 claude: 주소로
// 앱에 돌아갈 때 xdg-open 대신 실행된다.
func openLink(addr string) error {
	c, err := net.DialTimeout("unix", openSocket, 3*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte(addr + "\n")); err != nil {
		return err
	}
	if s, _ := bufio.NewReader(c).ReadString('\n'); s != "ok\n" {
		return errors.New(tr("열 수 없는 주소입니다", "this address cannot be opened"))
	}
	return nil
}

/* ---------- 서버 쪽 ---------- */

// checkLink는 웹 주소와 Claude 앱 주소만 통과시킨다. file:이나 옵션처럼 보이는 값은 넘기지 않는다.
func checkLink(s string) (link string, app, ok bool) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Host == "" || len(s) > 8192 {
		return "", false, false
	}
	switch u.Scheme {
	case "http", "https":
		return u.String(), false, true
	case "claude":
		return u.String(), true, true
	}
	return "", false, false
}

var hostClient = &http.Client{Timeout: 5 * time.Second, Transport: unixTransport(appsSocket)}

func unixTransport(path string) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
}

func askHost(method, path, body string) (string, error) {
	req, _ := http.NewRequest(method, "http://apps"+path, strings.NewReader(body))
	r, err := hostClient.Do(req)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 100))
	if err == nil && r.StatusCode != 200 {
		err = fmt.Errorf(tr("상태 %d", "status %d"), r.StatusCode)
	}
	return string(bytes.TrimSpace(b)), err
}

func (s *Server) listenOpen() {
	ln, err := listenUnix(openSocket)
	if err != nil {
		log.Printf(tr("앱과 Chrome을 잇는 기능을 켤 수 없습니다: %v", "Could not connect apps with Chrome: %v"), err)
		return
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			line, _ := bufio.NewReaderSize(c, 16<<10).ReadString('\n')
			link, app, ok := checkLink(line)
			if ok && app {
				ok = s.openApp(link) == nil
			} else if ok {
				s.desktop.openChrome(link)
				s.show(s.desktop.screen)
			}
			if ok {
				c.Write([]byte("ok\n"))
			} else {
				c.Write([]byte("no\n"))
			}
		}()
	}
}

// openApp은 앱을 띄운다. 화면은 앱의 창이 나타난 뒤에 넘어간다(onWindows).
func (s *Server) openApp(link string) error {
	s.appMu.Lock()
	defer s.appMu.Unlock()
	if s.app == nil {
		sc, err := s.desktop.startAppScreen()
		if err == nil {
			err = s.watch(sc)
		}
		if err != nil {
			log.Printf(tr("앱 화면을 만들 수 없습니다: %v", "Could not create the app screen: %v"), err)
			return err
		}
		s.app = sc
	}
	s.wantApp.Store(true)
	state, _ := askHost("GET", "/state", "")
	if _, err := askHost("POST", "/open", link); err != nil {
		log.Printf(tr("앱을 열 수 없습니다: %v", "Could not open the app: %v"), err)
		return err
	}
	if state == "running" && s.app.visible.Load() { // 끝나는 중이면 새 창이 뜰 때까지 기다린다
		s.wantApp.Store(false)
		s.show(s.app)
	}
	return nil
}

// onWindows는 앱의 창이 나타나면 앱 화면으로, 모두 닫히거나 최소화되면 Chrome으로 바꾼다.
func (s *Server) onWindows(sc *Screen, visible bool) {
	sc.visible.Store(visible)
	if sc == s.desktop.screen {
		s.chromeGone.Store(!visible)
		s.broadcast(map[string]any{"t": "gone", "on": !visible})
		return
	}
	if !visible {
		if s.screen.Load() == sc {
			s.show(s.desktop.screen)
		}
	} else if s.wantApp.CompareAndSwap(true, false) {
		s.show(sc)
	}
}

// show는 사용자에게 보내는 화면을 바꾼다. 함께 접속한 사람 모두에게 적용된다.
func (s *Server) show(sc *Screen) {
	s.resize.Lock()
	defer s.resize.Unlock()
	old := s.screen.Load()
	if old == sc {
		return
	}
	old.input.releaseAll()
	old.ime.send('p', "")
	s.screen.Store(sc)
	s.fullscreen, s.shrunk, s.still = sc.full.Load(), false, false
	s.limit = s.limiters[0]
	s.limit.settle()
	if s.wantW > 0 {
		s.outW = 0 // 크기가 같아도 새 화면으로 다시 캡처한다
		s.applySize()
	} else {
		s.stream.pauseCapture(func() { s.stream.display = sc.display })
	}
	if c := sc.cursor.Load(); c != nil {
		s.broadcast(*c)
	}
	s.broadcast(map[string]any{"t": "app", "id": sc.id})
	s.broadcast(map[string]any{"t": "ime", "on": sc.ime.ready()})
}

// stopApp은 서버를 끌 때 앱이 데이터를 저장하고 끝나기를 기다린다.
func (s *Server) stopApp() {
	if state, err := askHost("GET", "/state", ""); err != nil || state != "running" {
		return
	}
	askHost("POST", "/stop", "")
	for range 50 {
		time.Sleep(100 * time.Millisecond)
		if state, err := askHost("GET", "/state", ""); err != nil || state == "stopped" || state == "failed" {
			return
		}
	}
}

type appInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Active bool   `json:"active"`
}

func (s *Server) listApps(w http.ResponseWriter, _ *http.Request) {
	now := s.screen.Load().id
	list := []appInfo{{"chrome", "Chrome", "running", now == "chrome"}}
	if s.chromeGone.Load() {
		list[0].State = "stopped"
	}
	if s.cfg.Apps {
		state, err := askHost("GET", "/state", "")
		if err != nil {
			state = "failed"
		}
		list = append(list, appInfo{"claude", "Claude", state, now == "claude"})
	}
	reply(w, 200, list)
}

func (s *Server) appAction(w http.ResponseWriter, r *http.Request) {
	var err error
	if r.PathValue("id") != "chrome" && !s.cfg.Apps {
		http.NotFound(w, r)
		return
	}
	switch r.PathValue("id") + " " + r.PathValue("action") {
	case "chrome open":
		s.wantApp.Store(false)
		s.show(s.desktop.screen)
		go s.desktop.openChrome("")
	case "claude open":
		err = s.openApp("")
	case "claude stop":
		s.wantApp.Store(false)
		_, err = askHost("POST", "/stop", "")
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		reply(w, 503, map[string]any{"error": "apps"})
		return
	}
	reply(w, 200, map[string]any{"ok": true})
}

// guard는 기능이 켜져 있고(nil이면 항상) 로그인한 사용자만 통과시킨다.
func (s *Server) guard(on *bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case on != nil && !*on:
			http.NotFound(w, r)
		case !s.auth.ok(r):
			reply(w, 401, map[string]any{"error": "login"})
		case r.Method == "POST" && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json"): // 다른 사이트의 폼을 막는다
			reply(w, 415, map[string]any{"error": "json"})
		default:
			next(w, r)
		}
	}
}
