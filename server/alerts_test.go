package main

import (
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"
)

func TestAlerts(t *testing.T) {
	const w, h = 1920, 1080
	corner := rect{w - 330, h - 120, 320, 110}
	for name, c := range map[string]struct {
		r     rect
		scale float64
		want  bool
	}{
		"오른쪽 아래":     {corner, 1, true},
		"화면 끝에 붙음":   {rect{w - 300, h - 90, 300, 90}, 1, true},
		"오른쪽 위":      {rect{w - 330, 10, 320, 110}, 1, true},
		"두 배 배율":     {rect{w - 660, h - 240, 640, 220}, 2, true},
		"가운데 메뉴":     {rect{800, 500, 200, 200}, 1, false},
		"구석의 카카오톡 창": {rect{w - 390, h - 640, 390, 640}, 1, false},
		"작은 도움말":     {rect{w - 100, h - 30, 90, 20}, 1, false},
		"들어오는 중":     {rect{w - 5, h - 120, 320, 110}, 1, false},
	} {
		if got := isToast(c.r, w, h, c.scale); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}

	a, now := newAlertWatch(), time.Unix(1000, 0)
	big := rect{100, 100, 390, 640}
	none, sliding, toast := map[xproto.Window]rect{1: big}, map[xproto.Window]rect{1: big, 5: {w - 5, h - 120, 320, 110}}, map[xproto.Window]rect{1: big, 5: corner}
	for i, c := range []struct {
		after time.Duration
		wins  map[xproto.Window]rect
		want  bool
	}{
		{0, none, false},
		{time.Second, sliding, false}, // 들어오는 중
		{time.Second, toast, true},
		{10 * time.Second, toast, false}, // 같은 알림
		{time.Second, none, false},
		{time.Second, toast, true}, // 닫혔다가 다시 떴다
		{time.Second, none, false},
		{time.Second, toast, false}, // 방금 알렸다
	} {
		now = now.Add(c.after)
		if gone := a.miss(c.wins, true, w, h, 1); len(gone) > 0 {
			t.Errorf("%d번째: 알림으로 친 창을 놓쳤다고 함", i)
		}
		if got := a.check(now, c.wins, w, h, 1); got != c.want {
			t.Errorf("%d번째: %v", i, got)
		}
	}
	middle := map[xproto.Window]rect{7: {600, 400, 300, 100}}
	for i, c := range []struct {
		wins map[xproto.Window]rect
		want int
	}{{middle, 0}, {middle, 0}, {none, 1}, {none, 0}} {
		if gone := a.miss(c.wins, true, w, h, 1); len(gone) != c.want {
			t.Errorf("놓친 창 %d번째: %v", i, gone)
		}
		a.check(now, c.wins, w, h, 1)
	}
}
