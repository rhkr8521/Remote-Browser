package main

import (
	"bytes"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// Screen은 가상 화면 하나다. Chrome과 앱이 하나씩 쓴다.
type Screen struct {
	id, display string
	output      string // 가상 화면의 출력 이름
	node        string // 앱이 그릴 때 쓰는 GPU 장치. 비어 있으면 CPU로 그린다
	w, h, hz    int
	input       *Input
	ime         *IME
	imeSocket   string
	wine        bool        // Wine으로 실행하는 앱. 창이 화면을 채우지 않고, 입력창에 있는지 알 수 없다
	full        atomic.Bool // 맨 앞 창이 전체 화면인지
	visible     atomic.Bool // 보이는 창이 있는지
	gathering   atomic.Bool
	dpi         atomic.Int64 // 앱을 켤 때 정한 배율. 96이 100%다. 정하지 않았으면 0
	cursor      atomic.Pointer[cursorMsg]
	frames      string // 배율에 맞춘 창 관리자 설정 파일
	wmPid       func() int
	focus       focusRest
}

// imeState는 조합 중인 글자를 원격 화면에 바로 보여 줄 수 있는지 알린다.
func (sc *Screen) imeState() map[string]any {
	return map[string]any{"t": "ime", "on": sc.ime.ready(), "live": sc.wine}
}

func (sc *Screen) env() []string {
	return append(mesaEnv(), "DISPLAY="+sc.display, "GTK_IM_MODULE=rb", "GTK_IM_MODULE_FILE=/etc/remote-browser/immodules.cache", "RB_IM_SOCKET="+sc.imeSocket)
}

func (sc *Screen) cmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.Env = sc.env()
	return c
}

// scale은 이 화면을 접속한 브라우저의 몇 배 크기로 그리는지다. 고해상도 모니터에서 글자가 또렷해진다.
func (sc *Screen) scale() float64 {
	if d := sc.dpi.Load(); d > 0 {
		return float64(d) / 96
	}
	return 1
}

const openboxConfig = "/etc/remote-browser/openbox.xml"

// scaleFrames는 폴더 창 등의 제목 표시줄을 앱의 배율에 맞춘다. 창 관리자가 떠 있으면 바로 적용한다.
func (sc *Screen) scaleFrames() {
	b, err := os.ReadFile(openboxConfig)
	if err == nil && sc.frames != "" {
		err = os.WriteFile(sc.frames, frameConfig(b, sc.scale()), 0o600)
	}
	if err != nil {
		log.Print(err)
	} else if sc.frames != "" && sc.wmPid() > 0 {
		syscall.Kill(sc.wmPid(), syscall.SIGUSR2) // openbox가 설정을 다시 읽는다
	}
}

func frameConfig(b []byte, scale float64) []byte {
	b = bytes.ReplaceAll(b, []byte("<size>10</size>"), fmt.Appendf(nil, "<size>%d</size>", int(math.Round(10*scale))))
	if scale >= 1.5 {
		b = bytes.Replace(b, []byte("<name>remote-browser</name>"), []byte("<name>remote-browser-2x</name>"), 1)
	}
	return b
}

// screenDPI는 접속한 화면의 배율을 앱에 쓸 값으로 바꾼다.
func screenDPI(ratio float64) int64 {
	if !(ratio > 1) { // 숫자가 아닌 값도 거른다
		return 96
	}
	return int64(math.Round(min(ratio, 2)*4)) * 24
}

// clean은 컨테이너를 다시 시작했을 때 남아 있는 잠금 파일을 지운다.
func (sc *Screen) clean() {
	num := strings.TrimPrefix(sc.display, ":")
	os.Remove("/tmp/.X" + num + "-lock")
	os.Remove("/tmp/.X11-unix/X" + num)
}

func (sc *Screen) ready(tries int) bool {
	for range tries {
		time.Sleep(100 * time.Millisecond)
		if sc.cmd("xset", "q").Run() == nil {
			return true
		}
	}
	return false
}

func (sc *Screen) setup(w, h, hz int) {
	sc.cmd("setxkbmap", "us").Run()
	sc.cmd("xset", "r", "off").Run() // 키 반복은 사용자 쪽 키보드가 만든다
	sc.cmd("xset", "s", "off").Run()
	sc.resize(w, h, hz)
}

// resize는 실제로 적용된 크기를 돌려준다. H.264 때문에 가로세로는 짝수여야 한다.
func (sc *Screen) resize(w, h, hz int) bool {
	if w == sc.w && h == sc.h && hz == sc.hz {
		return false
	}
	line := modeline(w, h, hz)
	mode := line[0]
	sc.cmd("xrandr", append([]string{"--newmode"}, line...)...).Run()
	sc.cmd("xrandr", "--addmode", sc.output, mode).Run()
	if out, err := sc.cmd("xrandr", "--output", sc.output, "--mode", mode).CombinedOutput(); err != nil {
		log.Printf(tr("화면 크기 %s 변경 실패: %s", "Could not change the screen size to %s: %s"), mode, strings.TrimSpace(string(out)))
		return false
	}
	sc.w, sc.h, sc.hz = w, h, hz
	return true
}

func xvfb(display, xauth string) []string {
	return []string{"Xvfb", display, "-screen", "0", fmt.Sprintf("%dx%dx24", maxW, maxH), "-nolisten", "tcp", "-noreset", "-auth", xauth}
}
