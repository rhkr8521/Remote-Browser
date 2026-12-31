package main

import (
	"image"
	"image/color"
	"image/draw"
)

// 창을 넓히면 대화 한 줄의 왼쪽(이름과 내용)과 오른쪽(시각과 숫자) 사이가 벌어진다. 그대로 알림에 붙이면 글자가
// 작아져 읽을 수 없으므로, 창의 크기와 상관없이 빈 곳을 빼고 같은 너비로 모은다.

const (
	rowWidth = 240 // 100% 배율에서 사진의 너비. 알림에 붙일 때 정해진 크기로 키우므로, 좁게 담을수록 글자가 커진다
	rowText  = 126 // 글자가 시작하는 곳. 그 왼쪽은 프로필 사진이다
	rowLines = 3   // 긴 내용은 이만큼까지 줄을 바꿔 담는다
)

// inked는 열이나 행에 글자가 있는지 보는 데 쓴다. 바탕색은 back과 비교한다.
func inked(p *image.RGBA, r rect, back []byte) bool {
	r = r.cut(rect{0, 0, p.Rect.Dx(), p.Rect.Dy()})
	for y := r.y; y < r.y+r.h; y++ {
		for x := r.x; x < r.x+r.w; x++ {
			q := p.Pix[y*p.Stride+x*4:]
			for i := range 3 {
				if d := int(q[i]) - int(back[i]); d > 40 || d < -40 {
					return true
				}
			}
		}
	}
	return false
}

// chatRow는 숫자 b가 붙은 대화 한 줄의 사진을 만든다.
func chatRow(p *image.RGBA, b rect, scale float64) *image.RGBA {
	at := func(v float64) int { return int(v * scale) }
	r := row(b, p.Rect.Dx(), p.Rect.Dy(), scale)
	paste := func(to *image.RGBA, x, y int, from rect) {
		draw.Draw(to, image.Rect(x, y, x+from.w, y+from.h), p, image.Pt(from.x, from.y), draw.Src)
	}
	plain := func() *image.RGBA {
		out := image.NewRGBA(image.Rect(0, 0, r.w, r.h))
		paste(out, 0, 0, r)
		return out
	}
	width, text, end := at(rowWidth), at(rowText), r.x+r.w
	if r.w <= width+at(20) {
		return plain()
	}
	back := p.Pix[min(b.y+b.h/2, r.y+r.h-1)*p.Stride+max(b.x-at(5), 0)*4:]
	column := func(x, y, h int) bool { return inked(p, rect{x, y, 1, h}, back) }

	// 프로필 사진 왼쪽의 여백을 뺀다
	start := r.x + at(6)
	for start < at(100) && !column(start, b.y-at(10), b.h) {
		start++
	}
	start = max(r.x, start-at(8))
	r.w, r.x = r.x+r.w-start, start

	// 오른쪽: 숫자와 그 위의 시각
	right, stop := b.x, b.x+b.w
	gap := 0
	for x := end - at(6); x > b.x+b.w-at(110) && gap < at(12); x-- { // 창 끝의 스크롤 막대와 테두리는 뺀다
		if column(x, r.y+at(6), b.y-at(3)-r.y-at(6)) {
			right, stop, gap = min(right, x), max(stop, x+1), 0
		} else if x < b.x+b.w {
			gap++
		}
	}
	right, stop = right-at(6), min(stop+at(8), end)
	left := width - (stop - right) // 왼쪽에 쓸 너비

	// 내용이 적힌 줄의 위아래. 숫자의 가운데에서 시작해 글자가 없는 곳까지 넓힌다
	mid, top, bottom := b.y+b.h/2, 0, 0
	clear := func(y int) bool { return !inked(p, rect{text, y, b.x - at(6) - text, 1}, back) }
	for top = mid; top > mid-at(16) && !clear(top-1); top-- {
	}
	for bottom = mid; bottom < mid+at(16) && !clear(bottom); bottom++ {
	}
	last := b.x - at(6) // 내용의 끝
	for last > text && !column(last-1, top, bottom-top) {
		last--
	}
	for text < last && !column(text, top, bottom-top) {
		text++
	}
	// cut은 limit 앞에서 끊을 곳을 찾는다. 한글은 글자 안에도 틈이 있으므로 가장 넓은 틈, 곧 띄어쓰기에서 끊는다.
	cut := func(from, limit, y, h int) int {
		best, widest := limit, 0
		for x := limit - 1; x > max(from, limit-at(70)); x-- {
			run := 0
			for x-run > from && !column(x-run, y, h) {
				run++
			}
			if run > widest+at(1) || widest == 0 && run > 0 { // 비슷하면 뒤쪽을 고른다
				best, widest = x-run+1, run
			}
			x -= run
		}
		return best
	}
	breakAt := func(from, limit int) int {
		if last <= limit {
			return last
		}
		return cut(from, limit, top, bottom-top)
	}
	type line struct{ from, to int }
	var more []line
	first := breakAt(text, r.x+left)
	wraps := bottom-top >= 5 && top > mid-at(16) && bottom < mid+at(16) // 한 줄로 적혀 있을 때만 나눈다
	for x := first; wraps && x < last && len(more) < rowLines-1; {
		for x < last && !column(x, top, bottom-top) {
			x++
		}
		to := breakAt(x, x+width-(text-r.x)-at(10))
		more = append(more, line{x, to})
		x = to
	}

	step := bottom - top + at(5)
	out := image.NewRGBA(image.Rect(0, 0, width, r.h+len(more)*step))
	wipe := func(to image.Rectangle) {
		draw.Draw(out, to, image.NewUniform(color.RGBA{back[0], back[1], back[2], 255}), image.Point{}, draw.Src)
	}
	wipe(out.Rect)
	paste(out, 0, 0, rect{r.x, r.y, min(left, right-r.x), r.h})
	if over := r.x + left; top > r.y && inked(p, rect{over - at(2), r.y, at(2), top - r.y}, back) { // 이름이 길다
		wipe(image.Rect(cut(text, over, r.y, top-r.y)-r.x, 0, left, top-r.y))
	}
	paste(out, left, 0, rect{right, r.y, stop - right, r.h})
	// 끊은 곳부터 숫자 앞까지는 글자의 조각이 남지 않게 지운다
	wipe(image.Rect(min(first-r.x, left), top-r.y, left+b.x-at(2)-right, bottom-r.y))
	for i, l := range more {
		paste(out, text-r.x, bottom-r.y+at(5)+i*step, rect{l.from, top, l.to - l.from, bottom - top})
	}
	return out
}
