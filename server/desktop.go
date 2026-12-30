package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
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
}

func (d *Desktop) keep(name string, args ...string) {
	go func() {
		for {
			start := time.Now()
			cmd := exec.Command(args[0], args[1:]...)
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
			log.Printf("%s 종료됨 (%v), 다시 시작합니다", name, err)
			if name == "Xvfb" {
				log.Fatal("가상 화면이 종료되어 컨테이너를 다시 시작합니다")
			}
			if time.Since(start) < 5*time.Second {
				time.Sleep(2 * time.Second)
			}
		}
	}()
}

func startDesktop(cfg *Config, fps int) (*Desktop, error) {
	d := &Desktop{cfg: cfg, procs: map[string]*exec.Cmd{}}
	display := os.Getenv("DISPLAY")
	num := strings.TrimPrefix(display, ":")
	os.Remove("/tmp/.X" + num + "-lock")
	sock := "/tmp/.X11-unix/X" + num
	os.Remove(sock)

	d.keep("Xvfb", "Xvfb", display, "-screen", "0", fmt.Sprintf("%dx%dx24", maxW, maxH), "-nolisten", "tcp", "-noreset", "-ac")
	ready := false
	for i := 0; i < 100 && !ready; i++ {
		time.Sleep(100 * time.Millisecond)
		ready = exec.Command("xset", "q").Run() == nil
	}
	if !ready {
		return nil, fmt.Errorf("가상 화면(Xvfb)이 시작되지 않았습니다")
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
	args = append(args, d.cfg.ChromeFlags...)
	d.keep("Chrome", append(args, d.cfg.StartURL)...)
}

// resize는 실제로 적용된 크기를 돌려준다. H.264 때문에 가로세로는 짝수여야 한다.
func (d *Desktop) resize(w, h, hz int) bool {
	if w == d.w && h == d.h && hz == d.hz {
		return false
	}
	line := modeline(w, h, hz)
	mode := line[0]
	exec.Command("xrandr", append([]string{"--newmode"}, line...)...).Run()
	exec.Command("xrandr", "--addmode", "screen", mode).Run()
	if out, err := exec.Command("xrandr", "--output", "screen", "--mode", mode).CombinedOutput(); err != nil {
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
