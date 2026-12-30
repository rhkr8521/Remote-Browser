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

// softPixels까지는 해상도를 먼저 낮추고, 그 아래로는 프레임을 30으로 낮춘 뒤에만 내려간다.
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

type limits struct {
	pixels, fps int
	fast        bool // 화질보다 속도를 우선하는 인코더 설정
}

// limiter는 서버가 버거울 때 인코더 설정, 해상도, 프레임 순서로 낮춘다.
// Chrome부터 60fps를 못 그리면 해상도를 낮춰도 소용없으므로 바로 30fps로 바꾼다.
// 시작할 때 잰 속도는 Chrome이 쉬고 있을 때의 값이라 실제 부하를 보고 다시 맞춰야 한다.
type limiter struct {
	limits
	hasFast       bool
	prev          []limits
	slow, hot, ok int // 각 상태가 이어진 시간(초)
	wait          int // 다시 올려 보기까지 기다릴 시간(초)
}

func newLimiter(p VideoProfile) *limiter {
	return &limiter{limits: limits{pixels: p.MaxPixels, fps: p.FPS}, hasFast: p.Fast != nil, wait: 60}
}

// step은 1초마다 부른다. 한도를 바꿨으면 true다.
func (l *limiter) step(pixels, captured, drawn, cpu int) bool {
	count := func(n *int, on bool) {
		if on {
			*n++
		} else {
			*n = 0
		}
	}
	behind := captured*100 < l.fps*85
	count(&l.slow, behind)
	count(&l.hot, cpu >= 95)
	count(&l.ok, !behind && cpu < 50)

	next := l.limits
	switch {
	case l.slow >= 4 || l.hot >= 10:
		if l.hasFast && !l.fast {
			next.fast = true
		} else if l.fps > 30 && (pixels <= softPixels || drawn*100 < l.fps*75) {
			next.fps = 30
		} else if pixels > hdPixels {
			floor := hdPixels
			if l.fps > 30 {
				floor = softPixels
			}
			next.pixels = max(floor, pixels*7/10)
		} else {
			return false
		}
		l.prev = append(l.prev, l.limits)
		l.wait = min(l.wait*2, 1800)
	case l.ok >= l.wait && len(l.prev) > 0:
		next = l.prev[len(l.prev)-1]
		l.prev = l.prev[:len(l.prev)-1]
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

// chromeUsesGPU는 Chrome의 GPU 프로세스가 실제로 GPU 장치를 열었는지 확인한다.
func chromeUsesGPU() bool {
	procs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range procs {
		if b, err := os.ReadFile(p); err != nil || !strings.Contains(string(b), "--type=gpu-process") {
			continue
		}
		fds, _ := filepath.Glob(filepath.Dir(p) + "/fd/*")
		for _, fd := range fds {
			if to, _ := os.Readlink(fd); strings.HasPrefix(to, "/dev/dri/") || strings.HasPrefix(to, "/dev/nvidia") {
				return true
			}
		}
	}
	return false
}

type Monitor struct {
	mu     sync.Mutex
	health Health
}

func (m *Monitor) get() Health { m.mu.Lock(); defer m.mu.Unlock(); return m.health }

func (s *Server) monitor() {
	var busy, total uint64
	var frames, draws, skips int64
	seen, gpu := 0, false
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
			gpu = chromeUsesGPU()
		}
		seen++
		h.ChromeGPU = gpu
		s.health.mu.Lock()
		s.health.health = h
		s.health.mu.Unlock()
		if seen < 4 || handled == 0 { // 막 연결했거나 화면 크기를 바꾸는 중
			continue
		}
		s.resize.Lock()
		changed := s.limit.step(s.outW*s.outH, handled, h.Drawn, h.CPU)
		skipSame(h.Drawn*100 <= s.limit.fps*60)
		if changed {
			s.applySize()
			log.Printf("서버 부하에 맞춰 영상을 %s, %d×%d, %d fps로 바꿉니다 (CPU %d%%, 처리 %d fps)", s.stream.enc.Load().Name, s.outW, s.outH, s.limit.fps, h.CPU, handled)
		}
		s.resize.Unlock()
	}
}
