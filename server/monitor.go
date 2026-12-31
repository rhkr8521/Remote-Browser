package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const hdPixels = 1280 * 720

// softPixels까지는 해상도를 먼저 낮추고, 그 아래로는 프레임을 30까지 낮춘 뒤에만 내려간다.
const softPixels = 1600 * 900

// Health는 디버그 화면에 보여 주는 서버 상태다.
type Health struct {
	Captured  int    // 1초 동안 인코딩한 프레임
	Drawn     int    // 1초 동안 Chrome이 화면을 새로 그린 횟수
	CPU       int    // 서버 전체 CPU 사용률(%)
	ChromeGPU bool   // 보고 있는 화면을 GPU로 그리는지
	DrawNote  string // 앱을 GPU로 그리지 않는 이유
}

// drawCounter는 화면이 바뀐 횟수를 센다. 한 프레임이 여러 조각으로 나뉘어
// 그려지면 알림도 여러 번 오므로 가까운 것은 하나로 친다.
type drawCounter struct {
	n    atomic.Int64
	last time.Time
}

func (d *drawCounter) tick(now time.Time) {
	if now.Sub(d.last) > 5*time.Millisecond {
		d.n.Add(1)
	}
	d.last = now
}

// firstWait초 동안 안정적이면 낮춘 것 하나를 올려 본다. 올리자마자 다시 버거워지면
// 되돌리고 그 항목만 40초, 120초로 더 오래 쉬게 해, 오르내리기를 반복하지 않게 한다.
const firstWait = 10

type limits struct {
	pixels, fps int
	fast        bool // 화질보다 속도를 우선하는 인코더 설정
}

// 따로따로 회복하는 항목. 이 순서로 올려 본다.
const (
	knobFPS = iota
	knobPixels
	knobFast
	knobs
)

// 계속 실패해도 이 시간(초)마다는 다시 올려 본다.
const maxWait = 120

// 처음 올려 보는 비율. 해상도는 한 번에 올리면 실패하기 쉬워 절반씩 올린다.
var firstPart = [knobs]float64{1, 0.5, 1}

type knob struct {
	age   int     // 마지막으로 바꾼 뒤 지난 시간(초)
	fails int     // 연달아 실패한 횟수 (최대 2)
	up    bool    // 마지막으로 바꾼 것이 올린 것인지
	part  float64 // 원래 값까지 남은 차이 중 한 번에 올려 볼 비율. 실패하면 절반이 된다
}

// limiter는 서버가 버거울 때 인코더 설정, 해상도, 프레임 순서로 낮춘다.
// 창 모드에서는 Chrome이 늘 원래 크기로 그리므로, Chrome부터 느리면 해상도를 낮춰도
// 소용없어 바로 프레임을 맞춘다. 전체 화면에서는 Chrome도 줄인 크기로 그려 도움이 된다.
// 시작할 때 잰 속도는 Chrome이 쉬고 있을 때의 값이라 실제 부하를 보고 다시 맞춰야 한다.
type limiter struct {
	limits
	base, before  limits // 원래 값, 올려 보기 직전 값
	hasFast, full bool
	slow, hot, ok int // 각 상태가 이어진 시간(초)
	knob          [knobs]knob
	trial         int // 올려 보는 중인 항목. 없으면 -1
	since         int // 올려 본 뒤로 지난 시간(초)
}

func newLimiter(p VideoProfile, full bool) *limiter {
	l := &limiter{full: full, limits: limits{pixels: p.MaxPixels, fps: p.FPS}, hasFast: p.Fast != nil, trial: -1}
	l.base = l.limits
	for i := range l.knob {
		l.knob[i].part = firstPart[i]
	}
	return l
}

func (l *limiter) settle() { l.slow, l.hot, l.ok = 0, 0, 0 }

// step은 1초마다 부른다. 한도를 바꿨으면 true다. stuck은 Chrome의 그리기 스레드가
// 코어 하나를 다 쓰고 있다는 뜻이다.
func (l *limiter) step(pixels, captured, drawn, cpu int, stuck bool) bool {
	count := func(n *int, on bool) {
		if on {
			*n++
		} else {
			*n = 0
		}
	}
	behind := captured*100 < l.fps*85 || (stuck && drawn*100 < l.fps*85)
	count(&l.slow, behind)
	count(&l.hot, cpu >= 95)
	count(&l.ok, !behind && cpu < 90)
	for i := range l.knob {
		l.knob[i].age++
	}
	if l.since++; l.trial >= 0 && l.since >= firstWait {
		l.knob[l.trial].fails /= 2 // 올린 값을 감당한다
		l.trial = -1
	}

	changed := false
	switch {
	case l.trial >= 0 && (l.slow >= 3 || l.hot >= 8):
		k := &l.knob[l.trial]
		k.age, k.up, k.fails, k.part = 0, false, min(2, k.fails+1), max(0.25, k.part/2)
		l.limits, l.trial, changed = l.before, -1, true
	case l.slow >= 4 || l.hot >= 10:
		changed = l.lower(pixels, min(captured, drawn), drawn, stuck)
	case l.trial < 0 && l.ok >= firstWait:
		changed = l.raise()
	}
	if changed {
		l.settle()
	}
	return changed
}

func (l *limiter) lower(pixels, reach, drawn int, stuck bool) bool {
	which := knobPixels
	switch {
	case l.hasFast && !l.fast && !stuck:
		which, l.fast = knobFast, true
	case pixels > softPixels && (l.full || !stuck && drawn*100 >= l.fps*75):
		l.pixels = max(softPixels, pixels*7/10)
	case l.fps > 30:
		// 낼 수 있는 만큼만 낮춘다 (5fps 단위).
		which, l.fps = knobFPS, max(30, min(l.fps-5, (reach+2)/5*5))
	case pixels > hdPixels:
		l.pixels = max(hdPixels, pixels*7/10)
	default:
		return false
	}
	k := &l.knob[which]
	if k.up && k.age < 60 { // 올린 지 얼마 안 돼 다시 내려왔으면 실패로 친다
		k.fails = min(2, k.fails+1)
	} else if k.age >= 60 {
		k.fails, k.part = 0, firstPart[which]
	}
	k.age, k.up = 0, false
	return true
}

func (l *limiter) raise() bool {
	for i := range l.knob {
		k := &l.knob[i]
		next := l.limits
		if k.age < min(maxWait, firstWait<<(2*k.fails)) {
			continue
		}
		if k.age >= maxWait {
			k.part = firstPart[i]
		}
		switch i {
		case knobFPS:
			next.fps = min(l.base.fps, l.fps+max(5, int(float64(l.base.fps-l.fps)*k.part)/5*5))
		case knobPixels:
			next.pixels = min(l.base.pixels, l.pixels+max(l.pixels/6, int(float64(l.base.pixels-l.pixels)*k.part)))
		case knobFast:
			next.fast = false
		}
		if next == l.limits {
			continue
		}
		k.age, k.up = 0, true
		l.before, l.limits, l.trial, l.since = l.limits, next, i, 0
		return true
	}
	return false
}

// cpuTimes는 /proc/stat 첫 줄에서 일한 시간과 전체 시간을 읽는다.
func cpuTimes(stat string) (busy, total uint64) {
	line, _, _ := strings.Cut(stat, "\n")
	for i, f := range strings.Fields(line) {
		var v uint64
		if i == 0 || i > 8 { // guest 시간은 user에 이미 들어 있다
			continue
		}
		fmt.Sscan(f, &v)
		total += v
		if i != 4 && i != 5 { // idle, iowait
			busy += v
		}
	}
	return busy, total
}

// drawProcess는 화면을 그리는 프로세스의 /proc 경로다. Chrome으로 만든 프로그램은 GPU 프로세스가 따로 있고,
// Windows용 앱은 스스로 그린다.
func drawProcess(app string) string {
	procs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range procs {
		if st, err := os.Stat(p); err != nil || int(st.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
			continue // 다른 계정의 Chrome이다
		}
		if b, err := os.ReadFile(p); err == nil && (strings.HasSuffix(app, ".exe") && strings.Contains(string(b), app) || strings.Contains(string(b), "--type=gpu-process") && strings.Contains(string(b), "/"+app)) {
			return filepath.Dir(p)
		}
	}
	return ""
}

// usesGPU는 프로세스가 실제로 GPU에 일을 시켰는지 확인한다. 장치를 열어만 놓고
// CPU로 그리는 경우가 있어, 커널이 알려 주는 GPU 사용 시간까지 본다.
func usesGPU(proc string) bool {
	if proc == "" {
		return false
	}
	fds, _ := filepath.Glob(proc + "/fd/*")
	for _, fd := range fds {
		to, _ := os.Readlink(fd)
		if strings.HasPrefix(to, "/dev/nvidia") {
			return true
		}
		if strings.HasPrefix(to, "/dev/dri/") {
			b, _ := os.ReadFile(proc + "/fdinfo/" + filepath.Base(fd))
			if gpuWorked(string(b)) {
				return true
			}
		}
	}
	return false
}

func gpuWorked(fdinfo string) bool {
	for _, line := range strings.Split(fdinfo, "\n") {
		k, v, _ := strings.Cut(line, ":")
		if (strings.HasPrefix(k, "drm-engine-") || strings.HasPrefix(k, "drm-cycles-")) && !strings.HasPrefix(k, "drm-engine-capacity-") {
			var n uint64
			if fmt.Sscan(v, &n); n > 0 {
				return true
			}
		}
	}
	// 일을 시킨 적이 없으면 항목 자체를 빼는 드라이버도 있다. drm- 줄이 하나도 없으면
	// 사용 시간을 알려 주지 않는 오래된 커널이라 장치를 연 것만으로 판단한다.
	return !strings.Contains(fdinfo, "drm-")
}

// threadTicks는 스레드가 쓴 CPU 시간이다. 리눅스에서 1초에 100이면 코어 하나를 다 쓴 것이다.
func threadTicks(stat string) int {
	f := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(f) < 13 {
		return 0
	}
	var u, k int
	fmt.Sscan(f[11], &u)
	fmt.Sscan(f[12], &k)
	return u + k
}

// busiest는 지난번에 부른 뒤로 가장 바빴던 스레드의 CPU 사용량이다.
func busiest(proc string, last map[string]int) (most int) {
	tasks, _ := filepath.Glob(proc + "/task/*/stat")
	for _, t := range tasks {
		b, _ := os.ReadFile(t)
		n := threadTicks(string(b))
		if old, ok := last[t]; ok {
			most = max(most, n-old)
		}
		last[t] = n
	}
	return most
}

// shrink는 전체 화면 동영상을 볼 때 Chrome도 보내는 크기로만 그리게 한다. 영상만 보이는
// 화면이라 배치가 달라지지 않고, 어차피 줄여서 보내므로 화질도 같다. 창 모드로
// 돌아오면 원래 크기로 되돌린다. resize를 잠그고 불러야 한다.
func (s *Server) shrink(on bool) {
	if s.shrunk == on {
		return
	}
	s.shrunk, s.still = on, false
	s.limit = s.limiters[0]
	if on {
		s.limit = s.limiters[1]
	}
	s.limit.settle()
	s.applySize()
}

func (s *Server) onFullscreen(on bool) {
	s.resize.Lock()
	defer s.resize.Unlock()
	s.fullscreen = on
	if !on {
		s.shrink(false)
	}
}

// resetLimits는 새로 접속한 사람이 이전 상태의 낮은 화질로 시작하지 않게 한다.
func (s *Server) resetLimits() {
	s.limiters = [2]*limiter{newLimiter(s.stream.profile, false), newLimiter(s.stream.profile, true)}
	s.limit = s.limiters[0]
	if s.shrunk {
		s.limit = s.limiters[1]
	}
}

type Monitor struct {
	mu     sync.Mutex
	health Health
}

func (m *Monitor) get() Health { m.mu.Lock(); defer m.mu.Unlock(); return m.health }

func (s *Server) monitor() {
	var busy, total uint64
	var frames, draws, skips int64
	quiet, moving := 0, 0 // 화면이 멈춰 있던 시간, 다시 움직인 시간(초)
	seen, gpu, note, proc, ticks := 0, false, "", "", map[string]int{}
	for range time.Tick(time.Second) {
		b, _ := os.ReadFile("/proc/stat")
		nb, nt := cpuTimes(string(b))
		nf, nd, ns := s.stream.frames.Load(), s.drawn.n.Load(), skippedFrames()
		h := Health{Captured: int(nf - frames), Drawn: int(nd - draws)}
		handled := h.Captured + int(ns-skips) // 건너뛴 것도 제때 처리한 프레임이다
		if nt > total {
			h.CPU = int((nb - busy) * 100 / (nt - total))
		}
		busy, total, frames, draws, skips = nb, nt, nf, nd, ns
		if s.stream.idle() {
			seen = 0
			continue
		}
		if seen%10 == 0 {
			p, a := "", findApp(s.screen.Load().id) // Chrome과 앱은 다른 사용자로 돌아 그쪽에 물어본다
			gpu, note = false, ""
			if a == nil {
				now := s.desktop.chromeDraw()
				p, gpu = now.Proc, now.GPU
			}
			if p != proc {
				proc, ticks = p, map[string]int{}
			}
			if a != nil {
				how, _ := a.ask("GET", "/drawing", "")
				if gpu = how == "gpu"; how == "failed" || how == "ready" {
					note = how
				}
			}
		}
		load := busiest(proc, ticks)
		seen++
		h.ChromeGPU, h.DrawNote = gpu, note
		s.health.mu.Lock()
		s.health.health = h
		s.health.mu.Unlock()
		if seen < 4 || handled == 0 { // 막 연결했거나 화면 크기를 바꾸는 중
			continue
		}
		s.resize.Lock()
		if s.fullscreen && !s.shrunk && h.Drawn >= 20 { // 전체 화면으로 영상을 재생하는 중
			s.shrink(true)
			s.resize.Unlock()
			continue
		}
		if h.Drawn < 5 {
			quiet++
		} else {
			quiet = 0
		}
		if h.Drawn >= 15 {
			moving++
		} else {
			moving = 0
		}
		if s.still && moving >= 2 || !s.still && quiet >= 3 && !s.shrunk {
			s.still = !s.still
			s.limit.settle()
			s.applySize()
		}
		if s.still {
			skipSame(true)
			s.resize.Unlock()
			continue
		}
		changed := s.limit.step(s.outW*s.outH, handled, h.Drawn, h.CPU, load >= 85)
		skipSame(h.Drawn*100 <= s.limit.fps*60)
		if changed {
			s.applySize()
			log.Printf(tr("서버 부하에 맞춰 영상을 %s, %d×%d, %d fps로 바꿉니다 (CPU %d%%, 처리 %d fps)", "Adjusting video to server load: %s, %d×%d, %d fps (CPU %d%%, handling %d fps)"), s.stream.enc.Load().Name, s.outW, s.outH, s.limit.fps, h.CPU, handled)
		}
		s.resize.Unlock()
	}
}
