package main

import (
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

const maxW, maxH = 3840, 2160

// Desktop은 가상 화면, 소리, 창 관리자, Chrome을 띄우고 죽으면 되살린다.
type Desktop struct {
	cfg      *Config
	mu       sync.Mutex
	procs    map[string]*exec.Cmd
	stopping bool
	w, h, hz int
	output   string // 가상 화면의 출력 이름
	node     string // Chrome이 그릴 때 쓰는 GPU 장치. 비어 있으면 CPU로 그린다
	gpuNote  string // GPU로 그리지 못하는 이유
}

func (d *Desktop) keep(name string, args ...string) {
	d.keepFunc(name, func() []string { return args })
}

// keepFunc은 다시 시작할 때마다 명령을 새로 만든다.
func (d *Desktop) keepFunc(name string, command func() []string) {
	go func() {
		for {
			start := time.Now()
			args := command()
			cmd := exec.Command(args[0], args[1:]...)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			cmd.Env = mesaEnv()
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
			log.Printf("%s 종료됨 (%v), 다시 시작합니다", name, err)
			if name == screenProc {
				log.Fatal("가상 화면이 종료되어 컨테이너를 다시 시작합니다")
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

const screenProc = "가상 화면"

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

// gpuScreen은 GPU로 그릴 수 있는(DRI3) 가상 화면이다. VNC 접속은 쓰지 않으므로
// 포트를 열지 않고, 비밀번호 없이는 아무도 붙을 수 없는 소켓만 만든다.
func gpuScreen(display, node string) []string {
	sock := filepath.Join(env("XDG_RUNTIME_DIR", "/tmp"), "screen.sock")
	return []string{"Xvnc", display, "-geometry", fmt.Sprintf("%dx%d", maxW, maxH), "-depth", "24", "-rendernode", node,
		"-SecurityTypes", "VncAuth", "-rfbport", "-1", "-rfbunixpath", sock, "-nolisten", "tcp", "-noreset", "-ac"}
}

func screenReady(tries int) bool {
	for range tries {
		time.Sleep(100 * time.Millisecond)
		if exec.Command("xset", "q").Run() == nil {
			return true
		}
	}
	return false
}

// works는 가상 화면이 뜨는지 미리 한 번 실행해 본다.
func works(screen []string) bool {
	cmd := exec.Command(screen[0], screen[1:]...)
	cmd.Env = mesaEnv()
	if cmd.Start() != nil {
		return false
	}
	ok := screenReady(50)
	cmd.Process.Signal(syscall.SIGTERM)
	cmd.Wait()
	return ok
}

func startDesktop(cfg *Config, fps int) (*Desktop, error) {
	d := &Desktop{cfg: cfg, procs: map[string]*exec.Cmd{}}
	display := os.Getenv("DISPLAY")
	num := strings.TrimPrefix(display, ":")
	os.Remove("/tmp/.X" + num + "-lock")
	sock := "/tmp/.X11-unix/X" + num
	os.Remove(sock)

	screen := []string{"Xvfb", display, "-screen", "0", fmt.Sprintf("%dx%dx24", maxW, maxH), "-nolisten", "tcp", "-noreset", "-ac"}
	d.output = "screen"
	if cfg.ChromeGPU {
		if d.node = renderNode(); d.node == "" {
			d.gpuNote = "nodevice"
			log.Print("Chrome 그리기에 쓸 수 있는 Intel/AMD GPU가 없어 CPU로 그립니다")
		} else if gpu := gpuScreen(display, d.node); works(gpu) {
			screen, d.output = gpu, "VNC-0"
		} else {
			d.node, d.gpuNote = "", "failed"
			log.Print("GPU 가상 화면을 시작할 수 없어 CPU로 그립니다")
		}
	}
	if !cfg.ChromeGPU && renderNode() != "" {
		d.gpuNote = "off"
	}
	d.keep(screenProc, screen...)
	if !screenReady(100) {
		return nil, fmt.Errorf("가상 화면이 시작되지 않았습니다")
	}
	exec.Command("setxkbmap", "us").Run()
	exec.Command("xset", "r", "off").Run() // 키 반복은 사용자 쪽 키보드가 만든다
	exec.Command("xset", "s", "off").Run()
	d.resize(1920, 1080, fps)

	d.keep("PulseAudio", "pulseaudio", "-n", "--daemonize=no", "--exit-idle-time=-1", "--log-level=error",
		"-L", "module-native-protocol-unix", "-L", "module-null-sink sink_name=out rate=48000 channels=2", "-L", "module-always-sink")
	d.keep("openbox", "openbox", "--config-file", "/etc/remote-browser/openbox.xml")
	return d, nil
}

func (d *Desktop) startChrome() {
	profile := filepath.Join(d.cfg.DataDir, "profile")
	// 컨테이너를 새로 만들면 호스트 이름이 바뀌어 이전 잠금 파일이 실행을 막는다.
	for _, f := range []string{"SingletonLock", "SingletonSocket", "SingletonCookie"} {
		os.Remove(filepath.Join(profile, f))
	}
	// 창 버튼(최소화 등)을 누르면 되돌릴 방법이 없으므로 처음부터 숨긴다.
	prefs := filepath.Join(profile, "Default", "Preferences")
	if _, err := os.Stat(prefs); os.IsNotExist(err) {
		os.MkdirAll(filepath.Dir(prefs), 0o700)
		os.WriteFile(prefs, []byte(`{"browser":{"custom_chrome_frame":false}}`), 0o600)
	}
	os.Setenv("LANGUAGE", d.cfg.Lang)
	args := []string{"google-chrome-stable", "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check",
		"--start-maximized", "--hide-crash-restore-bubble", "--password-store=basic", "--lang=" + d.cfg.Lang}
	if exec.Command("unshare", "-U", "true").Run() != nil {
		log.Print("경고: Chrome 보안 샌드박스를 켤 수 없습니다. --security-opt seccomp=unconfined 옵션으로 실행하세요.")
		args = append(args, "--no-sandbox", "--test-type")
	}
	var fs syscall.Statfs_t
	if syscall.Statfs("/dev/shm", &fs) == nil && uint64(fs.Blocks)*uint64(fs.Bsize) < 512<<20 {
		args = append(args, "--disable-dev-shm-usage")
	}
	d.keepFunc("Chrome", func() []string {
		all := slices.Clone(args)
		d.mu.Lock()
		if d.node != "" {
			// 가상 화면에는 실제 수직동기가 없어 기다리면 오히려 프레임을 놓친다.
			all = append(all, "--ignore-gpu-blocklist", "--use-gl=angle", "--use-angle=gl-egl", "--disable-gpu-vsync", "--render-node-override="+d.node,
				// GPU가 푼 영상은 이 가상 화면에 그릴 수 없어 재생이 오류로 멈춘다.
				"--disable-accelerated-video-decode", "--disable-gpu-memory-buffer-video-frames")
		}
		d.mu.Unlock()
		return append(append(all, d.cfg.ChromeFlags...), d.cfg.StartURL)
	})
	if d.node != "" {
		go d.checkGPU()
	}
}

// checkGPU는 Chrome이 실제로 GPU로 그리는지 보고, 아니면 CPU 방식으로 다시 시작한다.
// GPU 없이 GPU용 설정을 쓰면 CPU를 훨씬 많이 쓰기 때문이다.
func (d *Desktop) checkGPU() {
	// GPU를 잠깐 열었다가 포기하기도 하므로 5초 이어져야 인정한다.
	for tries, ok := 0, 0; tries < 30; {
		time.Sleep(time.Second)
		p := drawProcess()
		if p != "" {
			tries++ // Chrome이 뜬 뒤부터 센다
		}
		if usesGPU(p) {
			ok++
		} else {
			ok = 0
		}
		if ok >= 5 {
			log.Printf("Chrome 그리기: GPU (%s)", d.node)
			d.watchGPU()
			break
		}
	}
	log.Print("Chrome이 GPU로 그리지 못해 CPU 방식으로 다시 시작합니다")
	d.mu.Lock()
	d.node, d.gpuNote = "", "failed"
	c := d.procs["Chrome"]
	d.mu.Unlock()
	if c != nil && c.Process != nil {
		c.Process.Signal(syscall.SIGTERM)
	}
}

// watchGPU는 Chrome의 GPU 프로세스가 되풀이해서 죽으면 돌아온다. 죽을 때마다 재생 중인
// 영상이 오류로 멈추므로, 그대로 두는 것보다 CPU로 그리는 편이 낫다.
func (d *Desktop) watchGPU() {
	var crashes []time.Time
	chrome, last := d.pid("Chrome"), drawProcess()
	for {
		time.Sleep(time.Second)
		pid, p := d.pid("Chrome"), drawProcess()
		if pid != chrome { // Chrome 전체가 다시 시작된 것은 GPU 문제가 아니다
			chrome, last = pid, p
			continue
		}
		if p == "" || p == last {
			continue
		}
		if last != "" {
			log.Print("Chrome의 GPU 프로세스가 비정상 종료되어 다시 시작됐습니다")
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

// resize는 실제로 적용된 크기를 돌려준다. H.264 때문에 가로세로는 짝수여야 한다.
func (d *Desktop) resize(w, h, hz int) bool {
	if w == d.w && h == d.h && hz == d.hz {
		return false
	}
	line := modeline(w, h, hz)
	mode := line[0]
	exec.Command("xrandr", append([]string{"--newmode"}, line...)...).Run()
	exec.Command("xrandr", "--addmode", d.output, mode).Run()
	if out, err := exec.Command("xrandr", "--output", d.output, "--mode", mode).CombinedOutput(); err != nil {
		log.Printf("화면 크기 %s 변경 실패: %s", mode, strings.TrimSpace(string(out)))
		return false
	}
	d.w, d.h, d.hz = w, h, hz
	return true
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
