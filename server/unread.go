package main

import (
	"hash/fnv"
	"image"
	"log"
	"time"

	"github.com/jezek/xgb/composite"
	"github.com/jezek/xgb/xproto"
)

// 카카오톡은 알림 창을 띄우지 않고 채팅 목록의 숫자만 바꾸기도 한다. 그래서 아무도 카카오톡을 보지 않는 동안에는
// 목록에서 빨간 숫자를 찾아, 새로 생기거나 바뀐 대화가 있으면 그 줄을 사진으로 알린다. 목록이 다른 창에
// 가려져 있어도 되지만, 최소화했거나 닫았으면 볼 수 없다. 사진은 어디에도 저장하지 않는다.

// badge는 안 읽은 메시지 수를 적은 빨간 알약이다.
type badge struct {
	rect
	id uint64 // 그 줄의 마지막 메시지와 숫자. 자리가 바뀌어도 같다
}

func reddish(p []byte) bool {
	r, g, b := int(p[0]), int(p[1]), int(p[2])
	return r >= 200 && g <= 140 && b <= 140 && r-g >= 90 && r-b >= 90
}

func whitish(p []byte) bool { return p[0] >= 200 && p[1] >= 200 && p[2] >= 200 }

// badges는 목록 오른쪽의 숫자를 위에서부터 찾는다. rail은 왼쪽 메뉴에 붙은 숫자가 있는지다.
func badges(p *image.RGBA, scale float64) (rows []badge, rail bool) {
	w, h := p.Rect.Dx(), p.Rect.Dy()
	at := func(v float64) int { return int(v * scale) }
	seen := make([]bool, w*h)
	var stack []int
	for start := range seen {
		if seen[start] || !reddish(p.Pix[start*4:]) {
			continue
		}
		x0, y0, x1, y1, n := w, h, 0, 0, 0
		seen[start], stack = true, append(stack[:0], start)
		for len(stack) > 0 {
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := i%w, i/w
			x0, y0, x1, y1, n = min(x0, x), min(y0, y), max(x1, x+1), max(y1, y+1), n+1
			for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				nx, ny := x+d[0], y+d[1]
				if j := ny*w + nx; nx >= 0 && nx < w && ny >= 0 && ny < h && !seen[j] && reddish(p.Pix[j*4:]) {
					seen[j], stack = true, append(stack, j)
				}
			}
		}
		bw, bh := x1-x0, y1-y0
		if bh < at(11) || bh > at(26) || bw*10 < bh*9 || bw > bh*7/2 || n*100 < bw*bh*45 {
			continue
		}
		white := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if whitish(p.Pix[(y*w+x)*4:]) {
					white++
				}
			}
		}
		if white*100 < bw*bh*3 { // 숫자가 없으면 새 소식을 알리는 점이나 그림이다
			continue
		}
		r := rect{x0, y0, bw, bh}
		switch mid := x0 + bw/2; {
		case mid*10 >= w*6:
			rows = append(rows, badge{r, rowID(p, r, scale)})
		case mid <= at(90):
			rail = true
		}
	}
	return rows, rail
}

// rowID는 숫자와 그 왼쪽에 적힌 마지막 메시지로 대화를 구분한다. 프로필 사진과 시각은 저절로 바뀔 수 있어
// 빼고, 마우스가 올라가 바탕색이 달라져도 같게 글자만 본다.
func rowID(p *image.RGBA, b rect, scale float64) uint64 {
	w := p.Rect.Dx()
	sum := fnv.New64a()
	left, right := min(b.x, int(130*scale)), b.x+b.w
	for y := b.y; y < b.y+b.h; y++ {
		back := p.Pix[(y*w+left)*4:]
		for x := left; x < right; x++ {
			q, bit := p.Pix[(y*w+x)*4:], byte(0)
			if x >= b.x {
				if whitish(q) {
					bit = 1
				}
			} else if d := int(q[1]) - int(back[1]); d > 60 || d < -60 {
				bit = 1
			}
			sum.Write([]byte{bit})
		}
	}
	return sum.Sum64()
}

// row는 그 대화 한 줄의 자리다.
func row(b rect, w, h int, scale float64) rect {
	mid, left := b.y+b.h/2, int(64*scale)
	return rect{left, mid - int(46*scale), w - left, int(72 * scale)}.cut(rect{0, 0, w, h})
}

// unread는 아무도 보지 않는 동안의 목록을 지켜본다.
type unread struct {
	win     xproto.Window
	next    time.Time
	known   map[uint64]bool // nil이면 아직 처음 모습을 보지 않았다
	rail    bool
	told    bool
	pending uint64 // 바뀌는 중일 수 있어 한 번 더 볼 대화
}

// changed는 목록에 새 메시지가 있는지 보고 그 줄을 돌려준다. 처음 본 모습은 기준으로만 삼는다.
func (u *unread) changed(p *image.RGBA, scale float64) (found bool, pic *image.RGBA) {
	rows, rail := badges(p, scale)
	first := u.known == nil
	if first {
		u.known = map[uint64]bool{}
	}
	pending := uint64(0)
	for _, b := range rows {
		if u.known[b.id] {
			continue
		}
		if !first && b.id != u.pending { // 다음에도 그대로면 다 그려진 것이다
			if pending == 0 {
				pending = b.id
			}
			continue
		}
		u.known[b.id] = true
		if !first && !found {
			at := row(b.rect, p.Rect.Dx(), p.Rect.Dy(), scale)
			found, pic = true, image.NewRGBA(image.Rect(0, 0, at.w, at.h))
			for y := range at.h {
				copy(pic.Pix[y*pic.Stride:(y+1)*pic.Stride], p.Pix[(at.y+y)*p.Stride+at.x*4:])
			}
		}
	}
	u.pending = pending
	if !first && !found && pending == 0 && rail && !u.rail && len(rows) == 0 { // 친구 목록을 열어 두어 대화가 보이지 않는다
		found = true
	}
	u.rail = rail
	return found, pic
}

// watch는 보는 사람이 없을 때 1초마다 목록을 살핀다.
func (u *unread) watch(m *wm, resting bool, now time.Time, scale float64) (found bool, pic *image.RGBA) {
	if !resting {
		if u.win != 0 {
			composite.UnredirectWindow(m.x, u.win, composite.RedirectAutomatic)
		}
		*u = unread{told: u.told}
		return false, nil
	}
	if now.Before(u.next) {
		return false, nil
	}
	wait := u.next.IsZero()
	u.next = now.Add(time.Second)
	if wait { // 초점을 푼 모습으로 바뀔 때까지 기다린다
		return false, nil
	}
	var list window
	for _, v := range m.windows() {
		if name := m.title(v.id); !v.hidden && (name == "카카오톡" || name == "KakaoTalk") && v.area() > list.area() {
			list = v
		}
	}
	if list.id != u.win {
		if u.win != 0 {
			composite.UnredirectWindow(m.x, u.win, composite.RedirectAutomatic)
		}
		u.win, u.known = 0, nil
		if list.id != 0 && composite.RedirectWindowChecked(m.x, list.id, composite.RedirectAutomatic).Check() == nil {
			u.win = list.id
		}
		return false, nil
	}
	if u.win == 0 {
		if !u.told {
			u.told = true
			log.Print(tr("카카오톡: 목록 창이 닫혀 있거나 최소화되어 있어 새 메시지를 알아채지 못할 수 있습니다", "KakaoTalk: the chat list is closed or minimized, so new messages may be missed"))
		}
		return false, nil
	}
	p := m.content(u.win)
	if p == nil {
		return false, nil
	}
	first := u.known == nil
	found, pic = u.changed(p, scale)
	if first && !u.told {
		u.told = true
		log.Printf(tr("카카오톡: 보는 사람이 없어 새 메시지를 지켜봅니다 (목록 창 %dx%d, 안 읽은 대화 %d개)", "KakaoTalk: nobody is looking, watching for new messages (list %dx%d, %d unread chats)"), p.Rect.Dx(), p.Rect.Dy(), len(u.known))
	}
	return found, pic
}

func (m *wm) title(w xproto.Window) string {
	t, err := xproto.GetProperty(m.x, false, w, m.atom("_NET_WM_NAME"), xproto.GetPropertyTypeAny, 0, 64).Reply()
	if err != nil {
		return ""
	}
	return string(t.Value)
}

// content는 다른 창에 가려진 부분까지 창의 내용을 읽는다. 창을 composite로 돌려 둔 동안에만 된다.
func (m *wm) content(w xproto.Window) *image.RGBA {
	pix, err := xproto.NewPixmapId(m.x)
	if err != nil || composite.NameWindowPixmapChecked(m.x, w, pix).Check() != nil {
		return nil
	}
	defer xproto.FreePixmap(m.x, pix)
	g, err := xproto.GetGeometry(m.x, xproto.Drawable(pix)).Reply()
	if err != nil {
		return nil
	}
	return m.read(xproto.Drawable(pix), rect{0, 0, int(g.Width), int(g.Height)})
}
