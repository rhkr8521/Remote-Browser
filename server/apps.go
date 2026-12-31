package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// appDef는 메뉴에서 여는 앱이다. 앱마다 서버나 Chrome과 다른 사용자로, 다른 가상 화면에서 실행한다.
// 그래서 앱이 Chrome이나 다른 앱의 로그인 정보를 읽거나 화면을 엿볼 수 없다. 서버와는 아래 파일로만 이어진다.
type appDef struct {
	id, name, display  string
	update, run, again []string // 내려받기, 실행, 이미 떠 있는 앱의 창을 다시 보이기
	folder             []string // 폴더 창 열기
	scheme             string   // 웹페이지에서 이 앱으로 돌아올 때 쓰는 주소
	draws              string   // 화면을 그리는 실행 파일
	wine               bool     // Wine으로 실행하는 Windows용 앱
}

func (a *appDef) hostSocket() string { return "/run/rb-apps/" + a.id + "/apps.sock" } // 앱 사용자가 열고 서버가 접속한다
func (a *appDef) openSocket() string { return a.shared("open.sock") }                 // 서버가 열고 앱이 접속한다
func (a *appDef) xauth() string      { return a.shared("Xauthority") }                // 이 앱의 화면에만 붙을 수 있는 키
func (a *appDef) shared(file string) string {
	return "/run/rb-open/" + a.id + "/" + file
}

var appDefs = appsFor(runtime.GOARCH)

func appsFor(arch string) []*appDef {
	list := []*appDef{{id: "claude", name: "Claude", display: ":1", scheme: "claude", draws: "claude-desktop/claude-desktop",
		update: []string{"claude-update"}, run: []string{"run-claude"}, again: []string{"claude-desktop"}}}
	if arch == "amd64" { // Windows용 프로그램을 Wine으로 실행하므로 x64에서만 된다
		list = append(list, &appDef{id: "kakao", name: tr("카카오톡", "KakaoTalk"), display: ":2", wine: true, draws: "KakaoTalk.exe",
			update: []string{"kakaotalk", "update"}, run: []string{"kakaotalk", "run"}, again: []string{"kakaotalk", "show"}, folder: []string{"kakaotalk", "folder"}})
	}
	return list
}

func findApp(id string) *appDef {
	for _, a := range appDefs {
		if a.id == id {
			return a
		}
	}
	return nil
}

// appFor는 주소의 앞부분(claude:)을 쓰는 앱을 찾는다. 없으면 아무 주소도 앱으로 넘기지 않는 빈 값이다.
func appFor(link string) *appDef {
	for _, a := range appDefs {
		if a.scheme != "" && strings.HasPrefix(link, a.scheme+":") {
			return a
		}
	}
	return &appDef{}
}

/* ---------- 앱 사용자로 도는 쪽 ---------- */

type appHost struct {
	app   *appDef
	mu    sync.Mutex
	state string // stopped, preparing, running, failed (밖에는 stopping도 알린다)
	cmd   *exec.Cmd
	quit  bool     // 사용자가 종료를 눌렀다
	again []string // 끝나는 중에 다시 열어 달라고 했으면 그때 쓸 값
	dpi   string   // 다음에 켤 때 쓸 화면 배율
	node  string   // 다음에 켤 때 그리는 데 쓸 GPU 장치
	noGPU bool     // GPU로 그려 봤지만 되지 않았다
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
func (h *appHost) open(link, dpi, node string) {
	args := []string{}
	if link != "" {
		args = append(args, link)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dpi, h.node = dpi, node
	switch h.state {
	case "preparing":
		return
	case "running":
		if h.quit { // 끝나는 중인 앱에 겹쳐 띄우지 않고, 끝난 뒤 다시 연다
			h.again = args
			return
		}
		cmd := command(h.app.again, args)
		if cmd.Start() == nil {
			go cmd.Wait()
		}
		return
	}
	h.state, h.quit, h.again = "preparing", false, nil
	go h.run(args)
}

func command(name, args []string) *exec.Cmd {
	return exec.Command(name[0], append(slices.Clone(name[1:]), args...)...)
}

func (h *appHost) run(args []string) {
	set := func(state string, cmd *exec.Cmd) {
		h.mu.Lock()
		h.state, h.cmd = state, cmd
		h.mu.Unlock()
	}
	up := command(h.app.update, nil)
	up.Stdout, up.Stderr = os.Stdout, os.Stderr
	if err := up.Run(); err != nil {
		log.Printf(tr("%s 내려받기 실패: %v", "Could not download %s: %v"), h.app.name, err)
		set("failed", nil)
		return
	}
	h.mu.Lock()
	dpi, node := h.dpi, h.node
	if h.noGPU {
		node = ""
	}
	h.mu.Unlock()
	start := args
	if !h.app.wine {
		start = append([]string{noFade}, args...)
		if node != "" { // Windows용 앱은 필요할 때 스스로 GPU를 쓴다
			start = append(gpuFlags(node), start...)
		}
	}
	cmd := command(h.app.run, start)
	cmd.Env = append(os.Environ(), "APP_DPI="+dpi)
	if h.app.wine && node != "" { // 가상 화면의 수직동기를 기다리면 1초에 몇 장밖에 그리지 못한다
		cmd.Env = append(cmd.Env, "vblank_mode=0")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if os.Getenv("DEBUG") != "" {
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	}
	began := time.Now()
	if err := cmd.Start(); err != nil {
		log.Printf(tr("%s 실행 실패: %v", "Could not start %s: %v"), h.app.name, err)
		set("failed", nil)
		return
	}
	log.Printf(tr("%s 실행됨", "%s started"), h.app.name)
	set("running", cmd)
	if node != "" && !h.app.wine {
		go h.checkGPU(cmd, node)
	}
	err := cmd.Wait()
	// 앱이 데이터를 모두 저장하고 끝날 때까지 기다린다. 그 전에 다시 열면 두 개가 겹친다.
	group := -cmd.Process.Pid
	syscall.Kill(group, syscall.SIGTERM)
	for i := 0; i < 80 && syscall.Kill(group, 0) == nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	syscall.Kill(group, syscall.SIGKILL)
	log.Printf(tr("%s 종료됨 (%v)", "%s exited (%v)"), h.app.name, err)
	h.mu.Lock()
	quit := h.quit
	h.mu.Unlock()
	if err != nil && !quit && time.Since(began) < 10*time.Second {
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

// checkGPU는 앱이 GPU로 그리지 못하면 CPU 방식으로 다시 켠다. 쓰던 중에 GPU 문제가 되풀이되면
// 하던 일이 끊기지 않게 그대로 두고 다음에 켤 때부터 CPU로 그린다.
func (h *appHost) checkGPU(cmd *exec.Cmd, node string) {
	live := func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cmd == cmd && !h.quit
	}
	ok := drawsWithGPU(h.app.name, h.app.draws, node, live)
	if ok {
		gpuCrashes(h.app.name, h.app.draws, func() int { return cmd.Process.Pid }, live)
	}
	if !live() {
		return
	}
	h.mu.Lock()
	h.noGPU = true
	h.mu.Unlock()
	if ok {
		log.Printf(tr("%s의 GPU 문제가 되풀이되어 다음에 켤 때부터 CPU로 그립니다", "The GPU keeps failing in %s, it will be drawn with the CPU from the next start"), h.app.name)
		return
	}
	log.Printf(tr("%s 앱이 GPU로 그리지 못해 CPU 방식으로 다시 시작합니다", "%s could not draw with the GPU, restarting with the CPU"), h.app.name)
	h.stop()
	h.mu.Lock()
	h.again = []string{}
	h.mu.Unlock()
}

// drawing은 앱이 지금 무엇으로 그리는지 알려 준다. 앱은 다른 사용자라 서버가 직접 볼 수 없다.
func (h *appHost) drawing() string {
	h.mu.Lock()
	failed, node := h.noGPU, h.node
	h.mu.Unlock()
	if usesGPU(drawProcess(h.app.draws)) {
		return "gpu"
	} else if failed {
		return "failed"
	} else if h.app.wine && node != "" {
		return "ready"
	}
	return "cpu"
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

func runAppHost(id string) {
	app := findApp(id)
	if app == nil {
		log.Fatalf(tr("알 수 없는 명령: %s", "Unknown command: %s"), id)
	}
	ln, err := listenUnix(app.hostSocket())
	if err != nil {
		log.Fatalf(tr("앱 실행기 오류: %v", "App launcher error: %v"), err)
	}
	h := &appHost{app: app, state: "stopped"}
	mux := http.NewServeMux()
	var files *saver
	if root := os.Getenv("RB_FILES"); root != "" {
		files = newSaver(app, root, os.Getenv("HOME"))
		go files.run()
		mux.HandleFunc("POST /sent", func(_ http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
			if name := string(b); name != "" && name == filepath.Base(name) {
				markSent(filepath.Join(root, "down", name))
			}
		})
	}
	if app.wine {
		got := newReceived(os.Getenv("HOME"), files)
		mux.HandleFunc("GET /received", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, got.count()) })
		mux.HandleFunc("POST /clear", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, got.clear()) })
		mux.HandleFunc("POST /folder", func(w http.ResponseWriter, _ *http.Request) {
			if h.get() == "running" {
				if cmd := command(app.folder, []string{got.folder()}); cmd.Start() == nil {
					go cmd.Wait()
				}
			}
		})
	}
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, h.get()) })
	mux.HandleFunc("POST /open", func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 16<<10))
		h.open(string(b), r.FormValue("dpi"), r.FormValue("node"))
	})
	mux.HandleFunc("GET /drawing", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, h.drawing()) })
	mux.HandleFunc("POST /stop", func(http.ResponseWriter, *http.Request) { h.stop() })
	log.Fatal(http.Serve(ln, mux))
}

// listenUnix의 소켓은 폴더에 정해 둔 그룹만 접속할 수 있다.
func listenUnix(path string) (net.Listener, error) { return listenSocket("unix", path) }

func listenSocket(network, path string) (net.Listener, error) {
	os.Remove(path)
	ln, err := net.Listen(network, path)
	if err != nil {
		return nil, err
	}
	return ln, os.Chmod(path, 0o660)
}

// openLink는 앱이 원격 Chrome에 주소를 열 때(로그인 화면 등), 그리고 Chrome이 claude: 주소로
// 앱에 돌아갈 때 xdg-open 대신 실행된다.
func openLink(addr string) error {
	path := os.Getenv("RB_OPEN_SOCKET") // Chrome에서 불렀다
	if app := findApp(os.Getenv("APP_ID")); app != nil {
		path = app.openSocket()
	}
	c, err := net.DialTimeout("unix", path, 3*time.Second)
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

// checkLink는 웹 주소와 그 앱의 주소만 통과시킨다. file:이나 옵션처럼 보이는 값은 넘기지 않는다.
func checkLink(s, scheme string) (link string, app, ok bool) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Host == "" || len(s) > 8192 {
		return "", false, false
	}
	switch {
	case u.Scheme == "http", u.Scheme == "https":
		return u.String(), false, true
	case scheme != "" && u.Scheme == scheme:
		return u.String(), true, true
	}
	return "", false, false
}

func unixTransport(path string) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
}

// ask는 앱을 켜고 끄는 쪽에 묻거나 시킨다.
func (a *appDef) ask(method, path, body string) (string, error) {
	client := http.Client{Timeout: 5 * time.Second, Transport: unixTransport(a.hostSocket())}
	defer client.CloseIdleConnections()
	req, _ := http.NewRequest(method, "http://apps"+path, strings.NewReader(body))
	r, err := client.Do(req)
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

// listenOpen은 앱이나 Chrome이(a가 nil) 여는 주소를 받는다.
func (s *Server) listenOpen(path string, a *appDef) {
	ln, err := listenUnix(path)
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
			to := a
			if to == nil { // Chrome은 claude: 같은 주소로 앱에 돌아간다
				to = appFor(line)
			}
			link, app, ok := checkLink(line, to.scheme)
			if ok && app {
				ok = s.openApp(to, link, 1) == nil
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
func (s *Server) openApp(a *appDef, link string, ratio float64) error {
	s.appMu.Lock()
	defer s.appMu.Unlock()
	state, _ := a.ask("GET", "/state", "")
	dpi := int64(96)
	if a.wine {
		dpi = screenDPI(ratio)
	}
	sc := s.apps[a.id]
	if sc == nil {
		var err error
		s.resize.Lock()
		k := float64(dpi) / 96
		w, h := fitSize(int(float64(s.wantW)*k), int(float64(s.wantH)*k), maxW*maxH) // 앱이 지금 화면의 가운데에 창을 띄우게 한다
		s.resize.Unlock()
		sc, err = s.desktop.startAppScreen(a, w, h, dpi, func(what string, pic []byte) {
			if what == "alert" {
				s.alert(a, pic)
			} else if s.screen.Load() == s.appScreen(a.id) {
				s.broadcast(map[string]any{"t": "hidden", "app": a.id})
			}
		})
		if err == nil {
			err = s.watch(sc)
		}
		if err != nil {
			log.Printf(tr("앱 화면을 만들 수 없습니다: %v", "Could not create the app screen: %v"), err)
			return err
		}
		s.resize.Lock()
		if s.apps == nil {
			s.apps = map[string]*Screen{}
		}
		s.apps[a.id] = sc
		s.resize.Unlock()
	}
	if state != "running" && state != "preparing" { // 배율은 앱을 켤 때만 바꿀 수 있다
		if sc.dpi.Swap(dpi) != dpi && a.wine {
			sc.scaleFrames()
		}
	}
	s.wantApp.Store(sc)
	if _, err := a.ask("POST", fmt.Sprintf("/open?dpi=%d&node=%s", sc.dpi.Load(), url.QueryEscape(sc.node)), link); err != nil {
		log.Printf(tr("앱을 열 수 없습니다: %v", "Could not open the app: %v"), err)
		return err
	}
	if state == "running" {
		if sc.visible.Load() { // 끝나는 중이면 새 창이 뜰 때까지 기다린다
			s.wantApp.Store(nil)
			s.show(sc)
		}
		go sc.gather()
	}
	return nil
}

func (s *Server) appScreen(id string) *Screen {
	s.resize.Lock()
	defer s.resize.Unlock()
	return s.apps[id]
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
			if sc.minimized() { // 작업 표시줄이 없으니 되돌리는 방법을 알려 준다
				s.broadcast(map[string]any{"t": "away", "app": sc.id})
			}
		}
	} else if s.wantApp.CompareAndSwap(sc, nil) {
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
	old.input.compose("")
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
	s.broadcast(sc.imeState())
	go s.rest()
}

// waitStop은 서버를 끌 때 앱이 데이터를 저장하고 끝나기를 기다린다.
func (a *appDef) waitStop() {
	if state, err := a.ask("GET", "/state", ""); err != nil || state != "running" {
		return
	}
	a.ask("POST", "/stop", "")
	for range 50 {
		time.Sleep(100 * time.Millisecond)
		if state, err := a.ask("GET", "/state", ""); err != nil || state == "stopped" || state == "failed" {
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
		for _, a := range appDefs {
			state, err := a.ask("GET", "/state", "")
			if err != nil {
				state = "failed"
			}
			list = append(list, appInfo{a.id, a.name, state, now == a.id})
		}
	}
	reply(w, 200, list)
}

func (s *Server) appAction(w http.ResponseWriter, r *http.Request) {
	var err error
	id, action, app := r.PathValue("id"), r.PathValue("action"), findApp(r.PathValue("id"))
	switch {
	case id == "chrome" && action == "open":
		s.wantApp.Store(nil)
		s.show(s.desktop.screen)
		go s.desktop.openChrome("")
	case app != nil && s.cfg.Apps && action == "open":
		var ask struct{ Scale float64 } // 접속한 모니터의 배율
		json.NewDecoder(io.LimitReader(r.Body, 1000)).Decode(&ask)
		err = s.openApp(app, "", ask.Scale)
	case app != nil && app.wine && s.cfg.Apps && action == "folder":
		_, err = app.ask("POST", "/folder", "")
	case app != nil && app.wine && s.cfg.Apps && action == "clear":
		var out string
		if out, err = app.ask("POST", "/clear", ""); err == nil {
			n, _ := strconv.Atoi(out)
			if sc := s.appScreen(id); sc != nil { // 열어 둔 폴더 창에는 지운 파일이 그대로 보인다
				sc.closeFolders()
			}
			log.Printf(tr("%s: 받은 파일 %d개를 지웠습니다", "%s: deleted %d received files"), app.name, n)
			reply(w, 200, map[string]any{"n": n})
			return
		}
	case app != nil && s.cfg.Apps && action == "stop":
		s.wantApp.Store(nil)
		_, err = app.ask("POST", "/stop", "")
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

// deskMenu는 앱의 빈 곳을 오른쪽 클릭한 사람에게 받은 파일을 정리하는 메뉴를 띄우게 한다.
func (c *Client) deskMenu(id string) {
	a := findApp(id)
	if a == nil {
		return
	}
	out, err := a.ask("GET", "/received", "")
	if err != nil {
		return
	}
	var n, size int64
	fmt.Sscan(out, &n, &size)
	c.push(map[string]any{"t": "desk", "app": id, "n": n, "size": size})
}
