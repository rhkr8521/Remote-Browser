package main

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

type chat struct{ text, count int }

// listOf는 카카오톡 목록을 흉내 낸 그림이다. text와 count가 다르면 글자와 숫자의 모양이 다르다.
func listOf(scale int, back color.Color, chats ...chat) *image.RGBA {
	s := func(v int) int { return v * scale }
	p := image.NewRGBA(image.Rect(0, 0, s(390), s(640)))
	fill := func(x, y, w, h int, c color.Color) {
		draw.Draw(p, image.Rect(s(x), s(y), s(x+w), s(y+h)), image.NewUniform(c), image.Point{}, draw.Src)
	}
	red, white := color.RGBA{254, 78, 53, 255}, color.RGBA{255, 255, 255, 255}
	fill(0, 0, 390, 640, back)
	for i, c := range chats {
		y := 100 + i*72
		fill(80, y+10, 44, 44, red) // 빨간 프로필 사진
		fill(136, y+12, 60, 12, color.Black)
		for n := range 8 {
			if c.text>>n&1 == 1 {
				fill(140+n*12, y+36, 7, 10, color.RGBA{90, 90, 90, 255})
			}
		}
		if c.count > 0 {
			fill(350, y+34, 22, 16, red)
			for n := range 3 {
				if c.count>>n&1 == 1 {
					fill(354+n*5, y+38, 3, 8, white)
				}
			}
		}
	}
	fill(375, 20, 6, 6, red) // 새 소식 점
	return p
}

func TestUnread(t *testing.T) {
	light, gray := color.RGBA{255, 255, 255, 255}, color.RGBA{240, 240, 240, 255}
	for _, scale := range []int{1, 2} {
		u := unread{}
		for i, c := range []struct {
			back  color.Color
			chats []chat
			want  bool
		}{
			{light, []chat{{3, 1}, {5, 0}, {9, 0}}, false}, // 처음부터 있던 숫자
			{light, []chat{{3, 1}, {5, 0}, {9, 0}}, false},
			{light, []chat{{7, 1}, {3, 1}, {5, 0}}, false}, // 바뀌는 중일 수 있다
			{light, []chat{{7, 1}, {3, 1}, {5, 0}}, true},  // 새 대화가 맨 위로 왔다
			{light, []chat{{7, 1}, {3, 1}, {5, 0}}, false},
			{light, []chat{{3, 1}, {7, 1}, {5, 0}}, false}, // 순서만 바뀌었다
			{gray, []chat{{3, 1}, {7, 1}, {5, 0}}, false},  // 바탕색만 바뀌었다
			{light, []chat{{7, 1}, {3, 0}, {5, 0}}, false}, // 휴대폰에서 읽었다
			{light, []chat{{11, 2}, {3, 0}, {5, 0}}, false},
			{light, []chat{{11, 2}, {3, 0}, {5, 0}}, true}, // 같은 대화에 또 왔다
			{light, nil, false},
		} {
			got, pic := u.changed(listOf(scale, c.back, c.chats...), float64(scale))
			if got != c.want || got != (pic != nil) {
				t.Errorf("%d배 %d번째: %v", scale, i, got)
			}
			if pic != nil && (pic.Rect.Dy() != 72*scale || pic.Rect.Dx() != rowWidth*scale) {
				t.Errorf("%d배 %d번째: 사진 크기 %v", scale, i, pic.Rect)
			}
		}
	}
}

// 창을 아무리 넓혀도 사진의 너비는 같고, 이름과 내용의 끝과 숫자가 모두 들어 있어야 한다.
func TestChatRow(t *testing.T) {
	red, gray := color.RGBA{254, 78, 53, 255}, color.RGBA{90, 90, 90, 255}
	for _, scale := range []int{1, 2} {
		for _, wide := range []int{390, 420, 800, 1200, 1900} {
			for _, words := range []int{0, 2, 8, 60} {
				s := func(v int) int { return v * scale }
				p := image.NewRGBA(image.Rect(0, 0, s(wide), s(300)))
				fill := func(x, y, w, h int, c color.Color) {
					draw.Draw(p, image.Rect(s(x), s(y), s(x+w), s(y+h)), image.NewUniform(c), image.Point{}, draw.Src)
				}
				fill(0, 0, wide, 300, color.White)
				fill(134, 112, 60, 12, color.Black)
				count := 0
				for n := range words {
					if x := 134 + n*14; x+10 < wide-50 {
						fill(x, 136, 10, 10, gray)
						count++
					}
				}
				fill(wide-60, 113, 45, 9, gray)
				fill(wide-36, 134, 22, 16, red)
				got := chatRow(p, rect{s(wide - 36), s(134), s(22), s(16)}, float64(scale))
				if got.Rect.Dx() != s(rowWidth) {
					t.Errorf("%d배 %d: 너비 %d", scale, wide, got.Rect.Dx())
				}
				seen := map[color.RGBA]int{}
				for y := range got.Rect.Dy() {
					for x := range got.Rect.Dx() {
						seen[got.RGBAAt(x, y)]++
					}
				}
				unit := scale * scale
				if seen[red] != 22*16*unit || seen[color.RGBA{0, 0, 0, 255}] != 60*12*unit {
					t.Errorf("%d배 %d: 이름이나 숫자가 잘림 %v", scale, wide, seen)
				}
				if text := seen[gray]/unit - 45*9; words <= 8 && text != count*100 || words > 8 && (text < min(count, 26)*100 || text%100 != 0) {
					t.Errorf("%d배 %d 글자 %d개: 내용 %d", scale, wide, count, text)
				}
			}
		}
	}
}
