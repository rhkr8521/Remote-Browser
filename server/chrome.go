package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Chrome은 화면을 전달하는 프로그램(worker)과 다른 사용자로 돈다. 그래서 Chrome이 뚫려도 Claude나 카카오톡의
// 화면에 붙는 키와 접속자에게 가는 통로에는 닿지 못한다. chromeHost는 Chrome 쪽 사용자로 돌면서 worker가
// 시키는 대로 Chrome을 켜고 끈다.

// shareDir는 worker가 Chrome에 열어 주는 것(이 화면의 키, 소리, 한글 입력, 파일 선택)을 둔다.
func shareDir(uid int) string { return filepath.Join(runDir(), fmt.Sprintf("open%d", uid)) }

// hostDir에는 worker가 chromeHost에 일을 시키는 소켓이 있다.
func hostDir(uid int) string { return filepath.Join(runDir(), fmt.Sprintf("host%d", uid)) }

func chromeEnv(uid int) map[string]string {
	at := func(file string) string { return filepath.Join(shareDir(uid), file) }
	return map[string]string{"XAUTHORITY": at("Xauthority"), "PULSE_SERVER": "unix:" + at("pulse.sock"), "RB_IM_SOCKET": at("im.sock"), "RB_OPEN_SOCKET": at("open.sock"),
		"GTK_IM_MODULE": "rb", "GTK_IM_MODULE_FILE": "/etc/remote-browser/immodules.cache"}
}

func busAddress(uid int) string { return "unix:path=" + filepath.Join(shareDir(uid), "files.bus") }

type chromeSetup struct {
	Node string `json:"node"` // 그릴 때 쓰는 GPU 장치. 비어 있으면 CPU로 그린다
	Note string `json:"note"` // GPU로 그리지 못하는 이유
	Bus  string `json:"bus"`  // 파일 선택을 넘겨받는 D-Bus
}

type chromeDraw struct {
	Node string `json:"node"`
	Note string `json:"note"`
	Proc string `json:"proc"` // 그리는 프로세스의 /proc 경로
	GPU  bool   `json:"gpu"`  // 실제로 GPU를 쓰고 있다
}

type chromeHost struct {
	cfg  *Config
	down string // 다운로드 폴더

	mu       sync.Mutex
	cmd      *exec.Cmd
	set      chromeSetup
	started  bool
	stopping bool
	closed   bool          // 사용자가 Chrome 창을 모두 닫아 끝났다
	restart  bool          // 설정을 바꾸려고 일부러 끝내는 중이다
	link     string        // 다음에 켤 때 열 주소
	reopen   chan struct{} // 닫힌 Chrome을 다시 켜라는 신호
}

func runChromeHost() {
	if name := os.Getenv("RB_ACCOUNT"); name != "" {
		log.SetPrefix("[" + name + "] ")
		log.SetFlags(log.Ltime | log.Lmsgprefix)
	}
	syscall.Umask(0o007) // 다운로드한 파일을 worker가 읽어 보낼 수 있어야 한다
	cfg := loadConfig(false)
	h := &chromeHost{cfg: cfg, down: filepath.Join(cfg.DataDir, "transfer", "down"), reopen: make(chan struct{}, 1)}
	ln, err := listenUnix(filepath.Join(hostDir(envInt("RB_UID", ownerUID, 1, 1<<30)), "chrome.sock"))
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(http.Serve(ln, h.routes()))
}

func (h *chromeHost) routes() http.Handler {
	mux := http.NewServeMux()
	body := func(r *http.Request) string {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 16<<10))
		return string(b)
	}
	mux.HandleFunc("POST /start", func(w http.ResponseWriter, r *http.Request) {
		var set chromeSetup
		if json.Unmarshal([]byte(body(r)), &set) != nil {
			w.WriteHeader(400)
			return
		}
		h.start(set)
	})
	// 꺼져 있던 Chrome을 켰으면 "started"
	mux.HandleFunc("POST /open", func(w http.ResponseWriter, r *http.Request) {
		if h.open(body(r)) {
			io.WriteString(w, "started")
		}
	})
	mux.HandleFunc("POST /window", func(_ http.ResponseWriter, r *http.Request) { h.newWindow(body(r)) })
	mux.HandleFunc("POST /stop", func(http.ResponseWriter, *http.Request) { h.stop() })
	mux.HandleFunc("GET /draw", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(h.draw()) })
	mux.HandleFunc("POST /sent", func(w http.ResponseWriter, r *http.Request) {
		if name := body(r); name != "" && name == filepath.Base(name) {
			markSent(filepath.Join(h.down, name))
		}
	})
	return mux
}

// markSent는 다시 시작해도 또 보내지 않게 표시한다. 파일의 주인만 할 수 있다.
func markSent(file string) { os.Chmod(file, 0o440) }

func (h *chromeHost) profile() string { return filepath.Join(h.cfg.DataDir, "profile") }

func (h *chromeHost) start(set chromeSetup) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.started {
		return
	}
	h.started, h.set = true, set
	profile := h.profile()
	// 컨테이너를 새로 만들면 호스트 이름이 바뀌어 이전 잠금 파일이 실행을 막는다.
	for _, f := range []string{"SingletonLock", "SingletonSocket", "SingletonCookie"} {
		os.Remove(filepath.Join(profile, f))
	}
	showWindowButtons(profile)
	os.Setenv("LANGUAGE", h.cfg.Lang)
	if os.Getenv("LANG") == "" { // 없으면 한글 파일 이름을 저장하거나 읽지 못한다
		os.Setenv("LANG", "C.UTF-8")
	}
	if set.Bus != "" {
		os.Setenv("DBUS_SESSION_BUS_ADDRESS", set.Bus)
	}
	args := []string{"--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check",
		"--start-maximized", "--hide-crash-restore-bubble", "--password-store=basic", noFade, "--lang=" + h.cfg.Lang}
	if exec.Command("unshare", "-U", "true").Run() != nil {
		log.Print(tr("경고: Chrome 보안 샌드박스를 켤 수 없습니다. --security-opt seccomp=unconfined 옵션으로 실행하세요.", "Warning: the Chrome security sandbox cannot be enabled. Run with --security-opt seccomp=unconfined."))
		args = append(args, "--no-sandbox", "--test-type")
	}
	var fs syscall.Statfs_t
	if syscall.Statfs("/dev/shm", &fs) == nil && uint64(fs.Blocks)*uint64(fs.Bsize) < 512<<20 {
		args = append(args, "--disable-dev-shm-usage")
	}
	go h.run(args)
	if set.Node != "" {
		go h.checkGPU()
	}
}

func chromeCmd(args ...string) *exec.Cmd {
	cmd := exec.Command("google-chrome-stable", args...)
	cmd.Env = mesaEnv()
	return cmd
}

// run은 Chrome을 띄우고 죽으면 되살린다.
func (h *chromeHost) run(args []string) {
	for {
		began := time.Now()
		h.mu.Lock()
		if h.stopping {
			h.mu.Unlock()
			return
		}
		all := slices.Clone(args)
		if h.set.Node != "" {
			all = append(all, gpuFlags(h.set.Node)...)
		}
		all = append(append(all, h.cfg.ChromeFlags...), cmp.Or(h.link, h.cfg.StartURL))
		h.link = ""
		cmd := chromeCmd(all...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if os.Getenv("DEBUG") != "" {
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		}
		err := cmd.Start()
		if err == nil {
			h.cmd = cmd
		}
		h.mu.Unlock()
		if err == nil {
			err = cmd.Wait()
		}
		h.mu.Lock()
		h.cmd = nil
		stop := h.stopping
		h.mu.Unlock()
		if stop {
			return
		}
		if h.waitReopen(err, time.Since(began)) {
			continue
		}
		log.Printf(tr("%s 종료됨 (%v), 다시 시작합니다", "%s exited (%v), restarting"), "Chrome", err)
		if time.Since(began) < 5*time.Second {
			time.Sleep(2 * time.Second)
		}
	}
}

// waitReopen은 사용자가 Chrome을 닫았으면 다시 열 때까지 기다린다. 비정상 종료면 바로 false를 돌려준다.
func (h *chromeHost) waitReopen(err error, ran time.Duration) bool {
	h.mu.Lock()
	if h.restart {
		h.restart = false
		h.mu.Unlock()
		return true
	}
	if err != nil || ran < 3*time.Second {
		h.mu.Unlock()
		return false
	}
	h.closed = true
	h.mu.Unlock()
	log.Print(tr("Chrome을 닫았습니다. 메뉴에서 다시 열 수 있습니다.", "Chrome was closed. It can be opened again from the menu."))
	<-h.reopen
	return true
}

// open은 Chrome이 꺼져 있으면 켜고 true를 돌려준다.
func (h *chromeHost) open(link string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		h.closed, h.link = false, link
		h.reopen <- struct{}{}
		return true
	}
	if h.cmd == nil { // 곧 다시 시작된다
		h.link = cmp.Or(link, h.link)
		return true
	}
	return false
}

func (h *chromeHost) newWindow(link string) {
	args := []string{"--user-data-dir=" + h.profile()}
	if link != "" {
		args = append(args, link)
	}
	cmd := chromeCmd(args...)
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}

// stop은 Chrome이 프로필을 저장하고 끝날 때까지 기다린다.
func (h *chromeHost) stop() {
	h.mu.Lock()
	h.stopping = true
	c := h.cmd
	h.mu.Unlock()
	if c == nil {
		return
	}
	c.Process.Signal(syscall.SIGTERM)
	for range 70 {
		if h.pid() == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (h *chromeHost) pid() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cmd == nil {
		return 0
	}
	return h.cmd.Process.Pid
}

func (h *chromeHost) draw() chromeDraw {
	h.mu.Lock()
	d := chromeDraw{Node: h.set.Node, Note: h.set.Note}
	h.mu.Unlock()
	d.Proc = drawProcess("chrome/chrome")
	d.GPU = usesGPU(d.Proc)
	return d
}

// checkGPU는 Chrome이 GPU로 그리지 못하면 CPU 방식으로 다시 시작한다.
// GPU 없이 GPU용 설정을 쓰면 CPU를 훨씬 많이 쓰기 때문이다.
func (h *chromeHost) checkGPU() {
	always := func() bool { return true }
	if drawsWithGPU("Chrome", "chrome/chrome", h.set.Node, always) {
		gpuCrashes("Chrome", "chrome/chrome", h.pid, always)
	}
	log.Print(tr("Chrome이 GPU로 그리지 못해 CPU 방식으로 다시 시작합니다", "Chrome could not draw with the GPU, restarting with the CPU"))
	h.mu.Lock()
	h.set.Node, h.set.Note = "", "failed"
	c := h.cmd
	h.restart = c != nil
	h.mu.Unlock()
	if c != nil {
		c.Process.Signal(syscall.SIGTERM)
	}
}

/* ---------- worker 쪽 ---------- */

type chromeLink struct{ client http.Client }

func newChromeLink(uid int) *chromeLink {
	return &chromeLink{http.Client{Timeout: 10 * time.Second, Transport: unixTransport(filepath.Join(hostDir(uid), "chrome.sock"))}}
}

func (l *chromeLink) ask(method, path, body string) (string, error) {
	req, _ := http.NewRequest(method, "http://chrome"+path, strings.NewReader(body))
	r, err := l.client.Do(req)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err == nil && r.StatusCode != 200 {
		err = fmt.Errorf(tr("상태 %d", "status %d"), r.StatusCode)
	}
	return string(b), err
}

func (d *Desktop) startChrome() {
	d.mu.Lock()
	b, _ := json.Marshal(d.chromeSet)
	d.mu.Unlock()
	var err error
	for range 50 { // 함께 띄운 chromeHost가 아직 준비 중일 수 있다
		if _, err = d.chrome.ask("POST", "/start", string(b)); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	log.Printf(tr("Chrome을 켤 수 없습니다: %v", "Could not start Chrome: %v"), err)
}

// openChrome은 닫힌 Chrome을 다시 켜거나 최소화한 창을 되돌린다. link가 있으면 새 탭으로 연다.
func (d *Desktop) openChrome(link string) {
	start := func(link string) bool {
		s, _ := d.chrome.ask("POST", "/open", link)
		return s == "started"
	}
	if start(link) {
		return
	}
	if link != "" {
		d.chrome.ask("POST", "/window", link)
	}
	if d.screen.restoreWindows() > 0 || link != "" {
		return
	}
	// 창은 닫혔는데 아직 끝나는 중이거나, 확장 프로그램 때문에 창 없이 남아 있다.
	for range 30 {
		time.Sleep(100 * time.Millisecond)
		if start("") || d.screen.restoreWindows() > 0 {
			return
		}
	}
	d.chrome.ask("POST", "/window", "")
}

// chromeDraw는 Chrome이 무엇으로 그리는지 묻는다. 다른 사용자의 프로그램이라 직접 볼 수 없다.
func (d *Desktop) chromeDraw() chromeDraw {
	var now chromeDraw
	s, err := d.chrome.ask("GET", "/draw", "")
	if err != nil || json.Unmarshal([]byte(s), &now) != nil {
		return chromeDraw{}
	}
	d.mu.Lock()
	if d.chromeSet.Node != "" && now.Node == "" && now.Note != "" { // GPU로 그리다 CPU로 바꿨다
		d.chromeSet.Node, d.chromeSet.Note = "", now.Note
	}
	d.mu.Unlock()
	return now
}

// drawInfo는 Chrome이 그리는 GPU의 제조사와, GPU를 쓰지 않는 이유를 돌려준다.
func (d *Desktop) drawInfo() (maker, note string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.chromeSet.Node != "" {
		maker = gpuMaker(d.chromeSet.Node)
	}
	return maker, d.chromeSet.Note
}

func (d *Desktop) stop() {
	d.chrome.ask("POST", "/stop", "")
	d.mu.Lock()
	d.stopping = true
	d.mu.Unlock()
}
