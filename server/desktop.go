package main

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const maxW, maxH, minW = 3840, 2160, 500

// Desktop은 가상 화면, 소리, 창 관리자, Chrome을 띄우고 죽으면 되살린다.
type Desktop struct {
	cfg      *Config
	mu       sync.Mutex
	procs    map[string]*exec.Cmd
	stopping bool
	screen   *Screen
	node     string // Chrome이 그릴 때 쓰는 GPU 장치. 비어 있으면 CPU로 그린다
	gpuNote  string // GPU로 그리지 못하는 이유

	closed  bool          // 사용자가 Chrome 창을 모두 닫아 끝났다
	restart bool          // 설정을 바꾸려고 일부러 끝내는 중이다
	link    string        // 다음에 켤 때 열 주소
	reopen  chan struct{} // 닫힌 Chrome을 다시 켜라는 신호
}

func (d *Desktop) keep(sc *Screen, name string, args ...string) {
	d.keepFunc(sc, name, func() []string { return args })
}

// keepFunc은 다시 시작할 때마다 명령을 새로 만든다.
func (d *Desktop) keepFunc(sc *Screen, name string, command func() []string) {
	go func() {
		for {
			start := time.Now()
			args := command()
			cmd := sc.cmd(args[0], args[1:]...)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if os.Getenv("DEBUG") != "" {
				cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			}
			d.mu.Lock()
			if d.stopping {
				d.mu.Unlock()
				return
			}
			err := cmd.Start()
			d.procs[name] = cmd
			d.mu.Unlock()
			if err == nil {
				err = cmd.Wait()
			}
			d.mu.Lock()
			delete(d.procs, name)
			stop := d.stopping
			d.mu.Unlock()
			if stop {
				return
			}
			if name == "Chrome" && d.waitReopen(err, time.Since(start)) {
				continue
			}
			log.Printf(tr("%s 종료됨 (%v), 다시 시작합니다", "%s exited (%v), restarting"), name, err)
			if name == screenProc || strings.HasPrefix(name, appScreenProc) {
				log.Fatal(tr("가상 화면이 종료되어 컨테이너를 다시 시작합니다", "The virtual display exited, restarting the container"))
			}
			if time.Since(start) < 5*time.Second {
				time.Sleep(2 * time.Second)
			}
		}
	}()
}

// mesaEnv는 Chrome과 가상 화면이 Intel/AMD용 드라이버(Mesa)만 쓰게 한다. NVIDIA를
// 연결하면 NVIDIA용 EGL이 컨테이너에 함께 들어와 먼저 선택되는데, 가상 화면에는 쓸 수 없다.
func mesaEnv() []string {
	return append(os.Environ(), "__EGL_VENDOR_LIBRARY_FILENAMES=/usr/share/glvnd/egl_vendor.d/50_mesa.json", "__GLX_VENDOR_LIBRARY_NAME=mesa")
}

var screenProc, appScreenProc, appWM = tr("가상 화면", "Virtual display"), tr("앱 화면", "App display"), tr("앱 openbox", "App openbox")

// renderNode는 Chrome이 그리는 데 쓸 GPU를 찾는다. NVIDIA 드라이버는 가상 화면과
// 버퍼를 나눠 쓰지 못하므로 뺀다.
var renderNode = sync.OnceValue(func() string {
	nodes, _ := filepath.Glob("/dev/dri/renderD*")
	for _, n := range nodes {
		drv, _ := os.Readlink("/sys/class/drm/" + filepath.Base(n) + "/device/driver")
		if strings.HasPrefix(filepath.Base(drv), "nvidia") {
			continue
		}
		if f, err := os.OpenFile(n, os.O_RDWR, 0); err == nil {
			f.Close()
			return n
		}
	}
	return ""
})

// gpuFlags는 Chrome으로 만든 프로그램이 gpuScreen에 GPU로 그리게 한다.
func gpuFlags(node string) []string {
	// 가상 화면에는 실제 수직동기가 없어 기다리면 오히려 프레임을 놓친다.
	return []string{"--ignore-gpu-blocklist", "--use-gl=angle", "--use-angle=gl-egl", "--disable-gpu-vsync", "--render-node-override=" + node,
		// GPU가 푼 영상은 이 가상 화면에 그릴 수 없어 재생이 오류로 멈춘다.
		"--disable-accelerated-video-decode", "--disable-gpu-memory-buffer-video-frames"}
}

// gpuScreen은 GPU로 그릴 수 있는(DRI3) 가상 화면이다. VNC 접속은 쓰지 않으므로
// 포트를 열지 않고, 비밀번호 없이는 아무도 붙을 수 없는 소켓만 만든다.
func gpuScreen(display, node string) []string {
	sock := filepath.Join(env("XDG_RUNTIME_DIR", "/tmp"), "screen"+strings.TrimPrefix(display, ":")+".sock")
	return []string{"Xvnc", display, "-geometry", fmt.Sprintf("%dx%d", maxW, maxH), "-depth", "24", "-rendernode", node,
		"-SecurityTypes", "VncAuth", "-rfbport", "-1", "-rfbunixpath", sock, "-nolisten", "tcp", "-noreset", "-auth", os.Getenv("XAUTHORITY")}
}

// works는 가상 화면이 뜨는지 미리 한 번 실행해 본다.
func works(sc *Screen, server []string) bool {
	cmd := sc.cmd(server[0], server[1:]...)
	if cmd.Start() != nil {
		return false
	}
	ok := sc.ready(50)
	cmd.Process.Signal(syscall.SIGTERM)
	cmd.Wait()
	return ok
}

// writeXauth는 가상 화면에 붙을 때 필요한 키를 만든다. 서버는 모든 화면의 키를 갖고,
// 앱은 자기 화면의 키만 받으므로 Chrome 화면을 보거나 키를 입력할 수 없다.
func writeXauth(apps bool) error {
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	entry := func(num string) []byte {
		key := make([]byte, 16)
		rand.Read(key)
		b := []byte{1, 0} // 256: 같은 컴퓨터
		for _, f := range []string{host, num, "MIT-MAGIC-COOKIE-1", string(key)} {
			b = append(append(b, byte(len(f)>>8), byte(len(f))), f...)
		}
		return b
	}
	all := entry(strings.TrimPrefix(os.Getenv("DISPLAY"), ":"))
	path := filepath.Join(env("XDG_RUNTIME_DIR", "/tmp"), "Xauthority")
	os.Setenv("XAUTHORITY", path)
	if apps {
		for _, a := range appDefs {
			key := entry(strings.TrimPrefix(a.display, ":"))
			if err := os.WriteFile(a.xauth(), key, 0o640); err != nil {
				return err
			}
			all = append(all, key...)
		}
	}
	return os.WriteFile(path, all, 0o600)
}

func startDesktop(cfg *Config, fps int) (*Desktop, error) {
	sc := &Screen{id: "chrome", display: os.Getenv("DISPLAY"), output: "screen", imeSocket: filepath.Join(env("XDG_RUNTIME_DIR", "/tmp"), "im.sock")}
	d := &Desktop{cfg: cfg, procs: map[string]*exec.Cmd{}, screen: sc, reopen: make(chan struct{}, 1)}
	sc.clean()
	if err := writeXauth(cfg.Apps); err != nil {
		return nil, fmt.Errorf(tr("화면 접근 키를 만들 수 없습니다: %w", "could not create the display access key: %w"), err)
	}
	server := xvfb(sc.display, os.Getenv("XAUTHORITY"))
	if cfg.ChromeGPU {
		if d.node = renderNode(); d.node == "" {
			d.gpuNote = "nodevice"
			log.Print(tr("Chrome 그리기에 쓸 수 있는 Intel/AMD GPU가 없어 CPU로 그립니다", "No Intel/AMD GPU can draw Chrome, using the CPU"))
		} else if gpu := gpuScreen(sc.display, d.node); works(sc, gpu) {
			server, sc.output = gpu, "VNC-0"
		} else {
			d.node, d.gpuNote = "", "failed"
			log.Print(tr("GPU 가상 화면을 시작할 수 없어 CPU로 그립니다", "Could not start the GPU display, drawing with the CPU"))
		}
	}
	if !cfg.ChromeGPU && renderNode() != "" {
		d.gpuNote = "off"
	}
	d.keep(sc, screenProc, server...)
	if !sc.ready(100) {
		return nil, errors.New(tr("가상 화면이 시작되지 않았습니다", "the virtual display did not start"))
	}
	sc.setup(1920, 1080, fps)

	d.keep(sc, "PulseAudio", "pulseaudio", "-n", "--daemonize=no", "--exit-idle-time=-1", "--log-level=error",
		"-L", "module-native-protocol-unix", "-L", "module-null-sink sink_name=out rate=48000 channels=2", "-L", "module-always-sink")
	d.keep(sc, "openbox", "openbox", "--config-file", "/etc/remote-browser/openbox.xml")
	return d, nil
}

// startAppScreen은 앱을 처음 열 때 앱 전용 화면을 만든다. 쓰지 않으면 메모리를 쓰지 않는다.
func (d *Desktop) startAppScreen(a *appDef, w, h int, onHidden func()) (*Screen, error) {
	sc := &Screen{id: a.id, display: a.display, output: "screen", imeSocket: a.shared("im.sock"), wine: a.wine}
	server, wm := appScreenProc+" "+a.name, appWM+" "+a.name
	if d.pid(server) == 0 {
		sc.clean()
		run := xvfb(a.display, os.Getenv("XAUTHORITY"))
		d.mu.Lock()
		node := d.node // Chrome도 GPU로 그리지 못했으면 비어 있다
		d.mu.Unlock()
		if node != "" {
			if gpu := gpuScreen(a.display, node); works(sc, gpu) {
				run, sc.output, sc.node = gpu, "VNC-0", node
			}
			sc.clean()
		}
		d.keep(sc, server, run...)
	}
	if !sc.ready(100) {
		return nil, errors.New(tr("가상 화면이 시작되지 않았습니다", "the virtual display did not start"))
	}
	sc.setup(w, h, 60)
	sc.cmd("xsetroot", "-solid", "#23282a").Run() // 창이 화면보다 작은 앱의 바탕
	if d.pid(wm) == 0 {
		d.keep(sc, wm, "openbox", "--config-file", "/etc/remote-browser/openbox.xml")
		if a.wine {
			return sc, sc.tendWindows(onHidden)
		}
	}
	return sc, nil
}

func (d *Desktop) profile() string { return filepath.Join(d.cfg.DataDir, "profile") }

func (d *Desktop) startChrome() {
	profile := d.profile()
	// 컨테이너를 새로 만들면 호스트 이름이 바뀌어 이전 잠금 파일이 실행을 막는다.
	for _, f := range []string{"SingletonLock", "SingletonSocket", "SingletonCookie"} {
		os.Remove(filepath.Join(profile, f))
	}
	showWindowButtons(profile)
	os.Setenv("LANGUAGE", d.cfg.Lang)
	if os.Getenv("LANG") == "" { // 없으면 한글 파일 이름을 저장하거나 읽지 못한다
		os.Setenv("LANG", "C.UTF-8")
	}
	args := []string{"google-chrome-stable", "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check",
		"--start-maximized", "--hide-crash-restore-bubble", "--password-store=basic", "--lang=" + d.cfg.Lang}
	if exec.Command("unshare", "-U", "true").Run() != nil {
		log.Print(tr("경고: Chrome 보안 샌드박스를 켤 수 없습니다. --security-opt seccomp=unconfined 옵션으로 실행하세요.", "Warning: the Chrome security sandbox cannot be enabled. Run with --security-opt seccomp=unconfined."))
		args = append(args, "--no-sandbox", "--test-type")
	}
	var fs syscall.Statfs_t
	if syscall.Statfs("/dev/shm", &fs) == nil && uint64(fs.Blocks)*uint64(fs.Bsize) < 512<<20 {
		args = append(args, "--disable-dev-shm-usage")
	}
	d.keepFunc(d.screen, "Chrome", func() []string {
		all := slices.Clone(args)
		d.mu.Lock()
		if d.node != "" {
			all = append(all, gpuFlags(d.node)...)
		}
		link := cmp.Or(d.link, d.cfg.StartURL)
		d.link = ""
		d.mu.Unlock()
		return append(append(all, d.cfg.ChromeFlags...), link)
	})
	if d.node != "" {
		go d.checkGPU()
	}
}

// showWindowButtons는 Chrome 창에 최소화·크기 조절·닫기 단추를 보이게 한다. 예전 버전은
// 숨겨 두었으므로 한 번만 바꾸고, 그 뒤에 사용자가 Chrome 설정에서 바꾼 것은 그대로 둔다.
func showWindowButtons(profile string) {
	done := filepath.Join(profile, ".window-buttons")
	if _, err := os.Stat(done); err == nil {
		return
	}
	file := filepath.Join(profile, "Default", "Preferences")
	prefs, browser := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if b, err := os.ReadFile(file); err == nil {
		if json.Unmarshal(b, &prefs) != nil || prefs["browser"] != nil && json.Unmarshal(prefs["browser"], &browser) != nil {
			return
		}
	} else if !os.IsNotExist(err) {
		return
	}
	browser["custom_chrome_frame"] = json.RawMessage("true")
	prefs["browser"], _ = json.Marshal(browser)
	b, err := json.Marshal(prefs)
	if err != nil {
		return
	}
	os.MkdirAll(filepath.Dir(file), 0o700)
	if os.WriteFile(file+".new", b, 0o600) == nil && os.Rename(file+".new", file) == nil {
		os.WriteFile(done, nil, 0o600)
	}
}

// waitReopen은 사용자가 Chrome을 닫았으면 다시 열 때까지 기다린다. 비정상 종료면 바로 false를 돌려준다.
func (d *Desktop) waitReopen(err error, ran time.Duration) bool {
	d.mu.Lock()
	if d.restart {
		d.restart = false
		d.mu.Unlock()
		return true
	}
	if err != nil || ran < 3*time.Second {
		d.mu.Unlock()
		return false
	}
	d.closed = true
	d.mu.Unlock()
	log.Print(tr("Chrome을 닫았습니다. 메뉴에서 다시 열 수 있습니다.", "Chrome was closed. It can be opened again from the menu."))
	<-d.reopen
	return true
}

// openChrome은 닫힌 Chrome을 다시 켜거나 최소화한 창을 되돌린다. link가 있으면 새 탭으로 연다.
func (d *Desktop) openChrome(link string) {
	if d.start(link) {
		return
	}
	if link != "" {
		d.newWindow(link)
	}
	if d.screen.restoreWindows() > 0 || link != "" {
		return
	}
	// 창은 닫혔는데 아직 끝나는 중이거나, 확장 프로그램 때문에 창 없이 남아 있다.
	for range 30 {
		time.Sleep(100 * time.Millisecond)
		if d.start("") || d.screen.restoreWindows() > 0 {
			return
		}
	}
	d.newWindow()
}

// start는 Chrome이 꺼져 있으면 켜고 true를 돌려준다.
func (d *Desktop) start(link string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		d.closed, d.link = false, link
		d.reopen <- struct{}{}
		return true
	}
	if d.procs["Chrome"] == nil { // 곧 다시 시작된다
		d.link = cmp.Or(link, d.link)
		return true
	}
	return false
}

func (d *Desktop) newWindow(link ...string) {
	cmd := exec.Command("google-chrome-stable", append([]string{"--user-data-dir=" + d.profile()}, link...)...)
	cmd.Env = d.screen.env()
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}

// checkGPU는 Chrome이 GPU로 그리지 못하면 CPU 방식으로 다시 시작한다.
// GPU 없이 GPU용 설정을 쓰면 CPU를 훨씬 많이 쓰기 때문이다.
func (d *Desktop) checkGPU() {
	pid := func() int { return d.pid("Chrome") }
	always := func() bool { return true }
	if drawsWithGPU("Chrome", "chrome/chrome", d.node, always) {
		gpuCrashes("Chrome", "chrome/chrome", pid, always)
	}
	log.Print(tr("Chrome이 GPU로 그리지 못해 CPU 방식으로 다시 시작합니다", "Chrome could not draw with the GPU, restarting with the CPU"))
	d.mu.Lock()
	d.node, d.gpuNote = "", "failed"
	c := d.procs["Chrome"]
	d.restart = c != nil
	d.mu.Unlock()
	if c != nil && c.Process != nil {
		c.Process.Signal(syscall.SIGTERM)
	}
}

// drawsWithGPU는 프로그램이 실제로 GPU로 그리는지 기다려 본다. live가 거짓이 되면 그만둔다.
func drawsWithGPU(name, app, node string, live func() bool) bool {
	// GPU를 잠깐 열었다가 포기하기도 하므로 5초 이어져야 인정한다.
	for tries, ok := 0, 0; tries < 30 && live(); {
		time.Sleep(time.Second)
		p := drawProcess(app)
		if p != "" {
			tries++ // 프로그램이 뜬 뒤부터 센다
		}
		if usesGPU(p) {
			ok++
		} else {
			ok = 0
		}
		if ok >= 5 {
			log.Printf(tr("%s 그리기: GPU (%s)", "Drawing %s with the GPU (%s)"), name, node)
			return true
		}
	}
	return false
}

// gpuCrashes는 그리는 프로세스가 되풀이해서 죽으면 돌아온다. 죽을 때마다 재생 중인
// 영상이 오류로 멈추므로, 그대로 두는 것보다 CPU로 그리는 편이 낫다.
func gpuCrashes(name, app string, main func() int, live func() bool) {
	var crashes []time.Time
	was, last := main(), drawProcess(app)
	for live() {
		time.Sleep(time.Second)
		pid, p := main(), drawProcess(app)
		if pid != was { // 프로그램 전체가 다시 시작된 것은 GPU 문제가 아니다
			was, last = pid, p
			continue
		}
		if p == "" || p == last {
			continue
		}
		if last != "" {
			log.Printf(tr("%s의 GPU 프로세스가 비정상 종료되어 다시 시작됐습니다", "The GPU process of %s crashed and was restarted"), name)
			crashes = append(crashes, time.Now())
			if n := len(crashes); n >= 2 && time.Since(crashes[n-2]) < 10*time.Minute {
				return
			}
		}
		last = p
	}
}

func (d *Desktop) pid(name string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.procs[name]; c != nil && c.Process != nil {
		return c.Process.Pid
	}
	return 0
}

// drawInfo는 Chrome이 그리는 GPU의 제조사와, GPU를 쓰지 않는 이유를 돌려준다.
func (d *Desktop) drawInfo() (maker, note string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.node != "" {
		maker = gpuMaker(d.node)
	}
	return maker, d.gpuNote
}

// modeline은 주사율이 정확히 hz가 되는 화면 모드를 만든다. Chrome은 이 주사율에
// 맞춰 그리므로, 픽셀 클럭(MHz)이 틀리면 영상 프레임을 버린다.
func modeline(w, h, hz int) []string {
	s := fmt.Sprint
	return []string{fmt.Sprintf("%dx%d@%d", w, h, hz), fmt.Sprintf("%.6f", float64(w*h*hz)/1e6),
		s(w), s(w), s(w), s(w), s(h), s(h), s(h), s(h)}
}

// fitSize는 요청한 창 크기를 화면 한도와 인코더 성능에 맞춘다.
func fitSize(w, h, maxPixels int) (int, int) {
	w, h = max(320, min(maxW, w)), max(240, min(maxH, h))
	for w*h > maxPixels {
		w, h = w*95/100, h*95/100
	}
	return w &^ 1, h &^ 1
}

// stop은 Chrome이 프로필을 저장하고 끝날 때까지 기다린다.
func (d *Desktop) stop() {
	d.mu.Lock()
	d.stopping = true
	c := d.procs["Chrome"]
	d.mu.Unlock()
	if c != nil && c.Process != nil {
		c.Process.Signal(syscall.SIGTERM)
		for i := 0; i < 70; i++ {
			d.mu.Lock()
			_, alive := d.procs["Chrome"]
			d.mu.Unlock()
			if !alive {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}
