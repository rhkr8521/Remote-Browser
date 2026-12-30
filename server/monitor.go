package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const hdPixels = 1280 * 720

// softPixels까지는 해상도를 먼저 낮추고, 그 아래로는 프레임을 30까지 낮춘 뒤에만 내려간다.
const softPixels = 1600 * 900

// Health는 디버그 화면에 보여 주는 서버 상태다.
type Health struct {
	Captured  int  // 1초 동안 인코딩한 프레임
	Drawn     int  // 1초 동안 Chrome이 화면을 새로 그린 횟수
	CPU       int  // 서버 전체 CPU 사용률(%)
	ChromeGPU bool // Chrome이 GPU 장치를 열고 있는지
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

// firstWait초 동안 안정적이면 한 단계 올려 본다. 올리자마자 다시 버거워지면 기다리는
// 시간을 두 배로 늘려, 영상을 보는 중에 오르내리기를 반복하지 않게 한다.
const firstWait = 10

type limits struct {
	pixels, fps int
	fast        bool // 화질보다 속도를 우선하는 인코더 설정
}

// limiter는 서버가 버거울 때 인코더 설정, 해상도, 프레임 순서로 낮춘다.
// 창 모드에서는 Chrome이 늘 원래 크기로 그리므로, Chrome부터 느리면 해상도를 낮춰도
// 소용없어 바로 프레임을 맞춘다. 전체 화면에서는 Chrome도 줄인 크기로 그려 도움이 된다.
// 시작할 때 잰 속도는 Chrome이 쉬고 있을 때의 값이라 실제 부하를 보고 다시 맞춰야 한다.
type limiter struct {
	limits
	hasFast, full bool
	prev          []limits
	slow, hot, ok int // 각 상태가 이어진 시간(초)
	wait          int // 다시 올려 보기까지 기다릴 시간(초)
	trial         int // 올려 본 뒤로 지난 시간(초). 올려 본 적이 없으면 크다
}

func newLimiter(p VideoProfile, full bool) *limiter {
	return &limiter{full: full, limits: limits{pixels: p.MaxPixels, fps: p.FPS}, hasFast: p.Fast != nil, wait: firstWait, trial: 1 << 20}
}

// step은 1초마다 부른다. 한도를 바꿨으면 true다. stuck은 전체 화면에서 Chrome의
// 그리기 스레드가 코어 하나를 다 쓰고 있다는 뜻이다.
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
	count(&l.ok, !behind && cpu < 80)
	if l.ok > 0 && drawn < 10 && cpu < 50 {
		l.ok += 3 // 멈춘 화면은 부담이 없으니 더 빨리 선명하게 되돌린다
	}
	l.trial++

	next := l.limits
	switch {
	case l.slow >= 4 || l.hot >= 10:
		switch {
		case l.hasFast && !l.fast && !stuck:
			next.fast = true
		case pixels > softPixels && (l.full || drawn*100 >= l.fps*75):
			next.pixels = max(softPixels, pixels*7/10)
		case l.fps > 30:
			// 낼 수 있는 만큼만 낮춘다 (5fps 단위).
			next.fps = max(30, min(l.fps-5, (min(captured, drawn)+2)/5*5))
		case pixels > hdPixels:
			next.pixels = max(hdPixels, pixels*7/10)
		default:
			return false
		}
		l.prev = append(l.prev, l.limits)
		switch {
		case l.trial > 15:
			l.wait = firstWait
		case next.fps < l.fps:
			l.wait = min(l.wait*2, 120)
		default: // 해상도를 올려 보는 것은 눈에 띄므로 더 드물게 한다
			l.wait = min(l.wait*2, 600)
		}
	case l.ok >= l.wait && len(l.prev) > 0:
		next = l.prev[len(l.prev)-1]
		l.prev = l.prev[:len(l.prev)-1]
		l.trial = 0
	default:
		return false
	}
	l.limits = next
	l.slow, l.hot, l.ok = 0, 0, 0
	return true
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

// drawProcess는 화면을 그리는 Chrome GPU 프로세스의 /proc 경로다.
func drawProcess() string {
	procs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range procs {
		if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), "--type=gpu-process") {
			return filepath.Dir(p)
		}
	}
	return ""
}

// usesGPU는 프로세스가 실제로 GPU 장치를 열었는지 확인한다.
func usesGPU(proc string) bool {
	fds, _ := filepath.Glob(proc + "/fd/*")
	for _, fd := range fds {
		if to, _ := os.Readlink(fd); strings.HasPrefix(to, "/dev/dri/") || strings.HasPrefix(to, "/dev/nvidia") {
			return true
		}
	}
	return false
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
	s.shrunk = on
	s.limit = s.limiters[0]
	if on {
		s.limit = s.limiters[1]
	}
	s.limit.slow, s.limit.hot, s.limit.ok = 0, 0, 0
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
	seen, gpu, proc, ticks := 0, false, "", map[string]int{}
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
			if p := drawProcess(); p != proc {
				proc, ticks = p, map[string]int{}
			}
			gpu = usesGPU(proc)
		}
		load := busiest(proc, ticks)
		seen++
		h.ChromeGPU = gpu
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
		changed := s.limit.step(s.outW*s.outH, handled, h.Drawn, h.CPU, s.shrunk && load >= 85)
		skipSame(h.Drawn*100 <= s.limit.fps*60)
		if changed {
			s.applySize()
			log.Printf("서버 부하에 맞춰 영상을 %s, %d×%d, %d fps로 바꿉니다 (CPU %d%%, 처리 %d fps)", s.stream.enc.Load().Name, s.outW, s.outH, s.limit.fps, h.CPU, handled)
		}
		s.resize.Unlock()
	}
}
