package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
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
	shadow := map[xproto.Window]rect{1: big, 4: {corner.x - 8, corner.y - 8, corner.w + 16, corner.h + 16}, 5: corner}
	pic := func(n byte) *image.RGBA { // 0은 아직 그리지 않은 창
		p := image.NewRGBA(image.Rect(0, 0, 4, 2))
		p.Pix[5] = n
		return p
	}
	for i, c := range []struct {
		after time.Duration
		wins  map[xproto.Window]rect
		draws byte
		want  int // 0 없음, 1 사진 없이, 2 사진과 함께
	}{
		{0, none, 0, 0},
		{time.Second, sliding, 1, 0}, // 들어오는 중
		{time.Second / 4, toast, 0, 0},
		{time.Second / 4, toast, 1, 0}, // 그리는 중
		{time.Second / 4, toast, 2, 0},
		{time.Second / 4, toast, 2, 2},  // 다 그렸다
		{10 * time.Second, toast, 2, 0}, // 같은 메시지
		{time.Second / 4, toast, 3, 0},
		{time.Second / 4, toast, 3, 2}, // 떠 있는 동안 다음 메시지가 왔다
		{time.Second / 4, toast, 4, 0},
		{time.Second / 4, toast, 4, 0}, // 방금 알렸으니 조금 기다린다
		{2 * time.Second, toast, 4, 2},
		{10 * time.Second, none, 0, 0},
		{time.Second, toast, 4, 0},
		{time.Second / 4, toast, 4, 2}, // 닫혔다가 같은 내용으로 다시 떴다
		{10 * time.Second, none, 0, 0},
		{time.Second, toast, 5, 0},
		{time.Second / 4, none, 0, 1}, // 찍기 전에 사라졌다
		{10 * time.Second, toast, 0, 0},
		{2 * time.Second, toast, 0, 1}, // 끝내 그려지지 않았다
		{10 * time.Second, none, 0, 0},
		{10 * time.Second, shadow, 6, 0},
		{time.Second / 4, shadow, 6, 2},
		{3 * time.Second, shadow, 6, 0}, // 그림자 창으로 한 번 더 알리지 않는다
		{10 * time.Second, none, 0, 0},
	} {
		now = now.Add(c.after)
		if gone := a.note(c.wins, true); len(gone) > 0 {
			t.Errorf("%d번째: 알림으로 친 창을 놓쳤다고 함", i)
		}
		got := 0
		if found, p := a.check(now, c.wins, w, h, 1, func(rect) *image.RGBA { return pic(c.draws) }); p != nil {
			got = 2
		} else if found {
			got = 1
		}
		if got != c.want {
			t.Errorf("%d번째: %v", i, got)
		}
	}
}

// 아무도 보지 않는 동안 새로 뜬 창은 자리가 어디든 알리고, 보는 동안 뜬 창과 크기가 다른 창은 알리지 않는다.
func TestFresh(t *testing.T) {
	const w, h = 1280, 712
	a, now := newAlertWatch(), time.Unix(1000, 0)
	main := rect{445, 36, 390, 640}
	menu, middle, tall, tiny := rect{500, 200, 200, 200}, rect{5, 60, 300, 100}, rect{600, 20, 380, 500}, rect{10, 10, 60, 24}
	for i, c := range []struct {
		wins    map[xproto.Window]rect
		resting bool
		want    bool
		gone    int
	}{
		{map[xproto.Window]rect{1: main, 2: menu}, false, false, 0},
		{map[xproto.Window]rect{1: main, 2: menu}, true, false, 0}, // 보는 동안 뜬 메뉴
		{map[xproto.Window]rect{1: main, 3: middle}, true, false, 0},
		{map[xproto.Window]rect{1: main, 3: middle}, true, true, 0},
		{map[xproto.Window]rect{1: main, 4: tall, 5: tiny}, true, false, 0},
		{map[xproto.Window]rect{1: main, 4: tall, 5: tiny}, true, false, 0},
		{map[xproto.Window]rect{1: main}, true, false, 2},
		{map[xproto.Window]rect{1: main, 6: middle}, false, false, 0}, // 보는 동안에는 구석의 창만
		{map[xproto.Window]rect{1: main, 6: middle}, false, false, 0},
	} {
		now = now.Add(10 * time.Second)
		if gone := a.note(c.wins, c.resting); len(gone) != c.gone {
			t.Errorf("%d번째: 놓친 창 %v", i, gone)
		}
		pic := func(rect) *image.RGBA {
			p := image.NewRGBA(image.Rect(0, 0, 2, 2))
			p.Pix[5] = 9
			return p
		}
		if got, _ := a.check(now, c.wins, w, h, 1, pic); got != c.want {
			t.Errorf("%d번째: %v", i, got)
		}
	}
}

// 브라우저 알림이 사진의 양 끝을 자르지 않게 2:1이어야 한다.
func TestCard(t *testing.T) {
	for _, size := range [][2]int{{320, 105}, {321, 110}, {200, 180}} {
		p := image.NewRGBA(image.Rect(0, 0, size[0], size[1]))
		p.Set(size[0]-1, size[1]-1, color.RGBA{255, 0, 0, 255})
		big, err := png.Decode(bytes.NewReader(card(p)))
		if err != nil {
			t.Fatal(err)
		}
		if b := big.Bounds(); b.Dx() != cardWidth || b.Dy() < cardWidth/2-2 || b.Dy() > cardWidth/2+2 {
			t.Errorf("%v: 키운 크기 %v", size, b)
		}
		got := frame(p)
		b := got.Bounds()
		if d := b.Dx() - 2*b.Dy(); d < -1 || d > 1 || b.Dx() < size[0] || b.Dy() < size[1] {
			t.Errorf("%v: %v", size, b)
		}
		if r, _, _, _ := got.At((b.Dx()-size[0])/2+size[0]-1, (b.Dy()-size[1])/2+size[1]-1).RGBA(); r != 0xffff {
			t.Errorf("%v: 사진이 가운데에 없음", size)
		}
	}
	flat := image.NewRGBA(image.Rect(0, 0, 10, 5))
	draw.Draw(flat, flat.Rect, image.NewUniform(color.RGBA{10, 200, 255, 255}), image.Point{}, draw.Src)
	flat.Set(9, 4, color.RGBA{255, 0, 0, 255})
	big := enlarge(flat, 30)
	if big.Rect.Dx() != 30 || big.Rect.Dy() != 15 || big.RGBAAt(0, 0) != flat.RGBAAt(0, 0) || big.RGBAAt(15, 7) != flat.RGBAAt(5, 2) || big.RGBAAt(29, 14) != flat.RGBAAt(9, 4) {
		t.Errorf("키운 그림이 다름: %v %v %v", big.Rect, big.RGBAAt(15, 7), big.RGBAAt(29, 14))
	}
	if enlarge(flat, 5) != flat {
		t.Error("큰 그림은 그대로 두어야 한다")
	}
	if card(nil) != nil {
		t.Error("사진이 없는데 만들었다")
	}
}
