package main

import (
	"image"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/composite"
	"github.com/jezek/xgb/xproto"
)

// 여기에는 작업 표시줄이 없다. 그래서 창 여러 개를 띄우는 앱(카카오톡)에서는 최소화하거나 다른 창에
// 완전히 덮인 창을 꺼낼 방법이 없다. 새 창은 늘 맨 앞에 두고, 메뉴에서 앱을 누르면 숨은 창을 모두 보인다.

type rect struct{ x, y, w, h int }

func (r rect) area() int { return max(0, r.w) * max(0, r.h) }

func (r rect) cut(o rect) rect {
	x, y := max(r.x, o.x), max(r.y, o.y)
	return rect{x, y, min(r.x+r.w, o.x+o.w) - x, min(r.y+r.h, o.y+o.h) - y}
}

// exposed는 위에 놓인 창들에 가리지 않고 보이는 넓이다.
func exposed(r rect, above []rect) int {
	if r.area() == 0 {
		return 0
	}
	for i, o := range above {
		c := r.cut(o)
		if c.w <= 0 || c.h <= 0 {
			continue
		}
		rest := above[i+1:] // 덮인 부분을 빼고 남은 네 조각을 다시 본다
		return exposed(rect{r.x, r.y, r.w, c.y - r.y}, rest) + exposed(rect{r.x, c.y + c.h, r.w, r.y + r.h - c.y - c.h}, rest) +
			exposed(rect{r.x, c.y, c.x - r.x, c.h}, rest) + exposed(rect{c.x + c.w, c.y, r.x + r.w - c.x - c.w, c.h}, rest)
	}
	return r.area()
}

// arrange는 아래에서 위 순서로 받은 창 가운데 거의 가려진 것을 빈자리로 옮긴다. 화면이 좁아 옮길 곳이
// 없으면 그중 가장 아래 것을 맨 앞으로 올리게 그 번호를 돌려준다. 다시 누르면 다음 창이 올라온다.
func arrange(w, h int, wins []rect) (raise int) {
	raise = -1
	for i, r := range wins {
		if r.area() == 0 || exposed(r, wins[i+1:])*100 >= r.area()*35 {
			continue
		}
		best, cost := r, r.area()
		for sx := range 13 {
			for sy := range 5 {
				at := rect{max(0, w-r.w) * sx / 12, max(0, h-r.h) * sy / 4, r.w, r.h}
				covered := 0
				for j, o := range wins {
					if c := at.cut(o); j != i && c.w > 0 && c.h > 0 {
						covered += c.area()
					}
				}
				if covered < cost {
					best, cost = at, covered
				}
			}
		}
		if cost*2 < r.area() {
			wins[i] = best
		} else if raise < 0 {
			raise = i
		}
	}
	return raise
}

// inside는 창의 한쪽 위치를 화면 안으로 맞춘다. 창이 더 크면 제목 표시줄이 있는 앞쪽을 보인다.
func inside(at, size, screen int) int { return max(0, min(at, screen-size)) }

// lost는 창이 화면 밖으로 나가 마우스로 다시 끌어올 수 없는지 알려 준다.
func lost(r rect, w, h int, scale float64) bool {
	c := r.cut(rect{0, 0, w, h})
	return c.w < min(int(80*scale), r.w) || c.h < min(int(30*scale), r.h) || r.y < int(-20*scale)
}

type window struct {
	id     xproto.Window
	hidden bool
	rect
}

// wm은 가상 화면의 창 관리자에게 묻고 시킨다.
type wm struct {
	x     *xgb.Conn
	root  xproto.Window
	atoms map[string]xproto.Atom
}

func openWM(display string) (*wm, error) {
	x, err := xgb.NewConnDisplay(display)
	if err != nil {
		return nil, err
	}
	return &wm{x, xproto.Setup(x).DefaultScreen(x).Root, map[string]xproto.Atom{}}, nil
}

func (m *wm) atom(name string) xproto.Atom {
	if a, ok := m.atoms[name]; ok {
		return a
	}
	r, err := xproto.InternAtom(m.x, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0
	}
	m.atoms[name] = r.Atom
	return r.Atom
}

func (m *wm) list(w xproto.Window, prop string) (out []uint32) {
	r, err := xproto.GetProperty(m.x, false, w, m.atom(prop), xproto.GetPropertyTypeAny, 0, 256).Reply()
	if err != nil || r.Format != 32 {
		return nil
	}
	for v := r.Value; len(v) >= 4; v = v[4:] {
		out = append(out, xgb.Get32(v))
	}
	return out
}

func (m *wm) tell(w xproto.Window, what string, data ...uint32) {
	ev := xproto.ClientMessageEvent{Format: 32, Window: w, Type: m.atom(what), Data: xproto.ClientMessageDataUnionData32New(append(data, make([]uint32, 5-len(data))...))}
	xproto.SendEventChecked(m.x, false, m.root, xproto.EventMaskSubstructureRedirect|xproto.EventMaskSubstructureNotify, string(ev.Bytes())).Check()
}

func (m *wm) raise(w xproto.Window)    { m.tell(w, "_NET_RESTACK_WINDOW", 2, 0, 0) } // 입력하던 곳은 그대로 둔다
func (m *wm) activate(w xproto.Window) { m.tell(w, "_NET_ACTIVE_WINDOW", 2) }

// move는 제목 표시줄까지 친 왼쪽 위를 옮긴다. 그냥 옮기면 Wine의 창은 안쪽이 기준이라 제목 표시줄이 밀려난다.
func (m *wm) move(w xproto.Window, x, y int) {
	const northWest, hasX, hasY, pager = 1, 1 << 8, 1 << 9, 2 << 12
	m.tell(w, "_NET_MOVERESIZE_WINDOW", northWest|hasX|hasY|pager, uint32(x), uint32(y))
}

func (m *wm) size() (w, h int, err error) {
	g, err := xproto.GetGeometry(m.x, xproto.Drawable(m.root)).Reply()
	if err != nil {
		return 0, 0, err
	}
	return int(g.Width), int(g.Height), nil
}

// windows는 창을 아래에서 위 순서로 돌려준다.
func (m *wm) windows() (out []window) {
	hidden := uint32(m.atom("_NET_WM_STATE_HIDDEN"))
	for _, id := range m.list(m.root, "_NET_CLIENT_LIST_STACKING") {
		w := xproto.Window(id)
		g, err := xproto.GetGeometry(m.x, xproto.Drawable(w)).Reply()
		if err != nil {
			continue
		}
		at, err := xproto.TranslateCoordinates(m.x, w, m.root, 0, 0).Reply()
		if err != nil {
			continue
		}
		r := rect{int(at.DstX), int(at.DstY), int(g.Width), int(g.Height)}
		if f := m.list(w, "_NET_FRAME_EXTENTS"); len(f) == 4 && f[2] > 0 { // 제목 표시줄까지 창으로 친다: 왼쪽, 오른쪽, 위, 아래
			r = rect{r.x - int(f[0]), r.y - int(f[2]), r.w + int(f[0]+f[1]), r.h + int(f[2]+f[3])}
		}
		out = append(out, window{w, slices.Contains(m.list(w, "_NET_WM_STATE"), hidden), r})
	}
	return out
}

// restore는 최소화한 창을 모두 되돌리고 창의 수를 돌려준다.
func (m *wm) restore() int {
	all := m.windows()
	for _, w := range all {
		if w.hidden {
			m.activate(w.id)
		}
	}
	return len(all)
}

// minimized는 최소화한 창이 있는지 본다.
func (sc *Screen) minimized() bool {
	m, err := openWM(sc.display)
	if err != nil {
		return false
	}
	defer m.x.Close()
	return slices.ContainsFunc(m.windows(), func(w window) bool { return w.hidden })
}

// closeFolders는 Wine의 폴더 창을 닫는다.
func (sc *Screen) closeFolders() {
	m, err := openWM(sc.display)
	if err != nil {
		return
	}
	defer m.x.Close()
	for _, w := range m.windows() {
		c, err := xproto.GetProperty(m.x, false, w.id, xproto.AtomWmClass, xproto.AtomString, 0, 64).Reply()
		if err == nil && strings.HasPrefix(string(c.Value), "explorer.exe\x00") {
			m.tell(w.id, "_NET_CLOSE_WINDOW", 0, 2)
		}
	}
}

func (sc *Screen) restoreWindows() int {
	m, err := openWM(sc.display)
	if err != nil {
		return 0
	}
	defer m.x.Close()
	return m.restore()
}

// gather는 숨은 창을 모두 보이게 한다. 앱이 스스로 창을 띄우는 동안에는 자리가 바뀌므로 기다렸다가 놓는다.
func (sc *Screen) gather() {
	if !sc.gathering.CompareAndSwap(false, true) {
		return
	}
	defer sc.gathering.Store(false)
	m, err := openWM(sc.display)
	if err != nil {
		return
	}
	defer m.x.Close()
	m.restore()
	if !sc.wine { // 창 하나가 화면을 채우는 앱은 늘어놓을 것이 없다
		return
	}
	var last []window
	for i, same := 0, 0; i < 20 && (i < 6 || same < 4); i++ {
		time.Sleep(200 * time.Millisecond)
		now := m.windows()
		if same++; !slices.Equal(now, last) {
			same, last = 0, now
		}
	}
	w, h, err := m.size()
	if err != nil {
		return
	}
	shown := slices.DeleteFunc(last, func(w window) bool { return w.hidden })
	rects := make([]rect, len(shown))
	for i, v := range shown {
		rects[i] = v.rect
	}
	top := arrange(w, h, rects)
	for i, v := range shown {
		if rects[i] != v.rect {
			m.move(v.id, rects[i].x, rects[i].y)
		}
	}
	if top >= 0 {
		m.activate(shown[top].id)
	}
}

// tendWindows는 창이 화면을 채우지 않는 앱의 창을 돌본다. 새 창은 화면 안의 맨 앞에 두고, 끌어올 수 없을 만큼
// 밖으로 나간 창은 되돌린다. 사용자가 옮긴 창은 그 밖에는 건드리지 않는다. 숨은 창이 생기면 "hidden", 새 메시지 알림이 뜨면 "alert"로 on을 부른다.
func (sc *Screen) tendWindows(on func(what string, pic []byte)) error {
	m, err := openWM(sc.display)
	if err != nil {
		return err
	}
	go func() {
		defer m.x.Close()
		known, covered, away, w, h := map[xproto.Window]bool{}, map[xproto.Window]int{}, map[xproto.Window]rect{}, 0, 0
		alerts, list := newAlertWatch(), unread{}
		listed := composite.Init(m.x) == nil
		if listed {
			_, err := composite.QueryVersion(m.x, 0, 4).Reply()
			listed = err == nil
		}
		for range time.Tick(250 * time.Millisecond) {
			fw, fh, err := m.size()
			if err != nil {
				return // 가상 화면이 끝났다
			}
			resized := fw != w || fh != h
			w, h = fw, fh
			all := m.windows()
			order := m.list(m.root, "_NET_CLIENT_LIST") // 먼저 뜬 순서
			slices.SortStableFunc(all, func(a, b window) int {
				return slices.Index(order, uint32(a.id)) - slices.Index(order, uint32(b.id))
			})
			now := map[xproto.Window]bool{}
			for _, v := range all {
				now[v.id] = true
				if v.hidden {
					continue
				}
				if !known[v.id] {
					// 창 관리자는 사용자가 다른 창을 쓰던 중이면 새 창을 뒤에 둔다. 여기서는 그러면 찾을 수 없다.
					m.raise(v.id)
				}
				out := false
				if lost(v.rect, w, h, sc.scale()) { // 끌고 있거나 움직이는 중이면 멈출 때까지 기다린다
					out = away[v.id] == v.rect && !m.held()
					away[v.id] = v.rect
				} else {
					delete(away, v.id)
				}
				if known[v.id] && !resized && !out {
					continue
				}
				if x, y := inside(v.x, v.w, w), inside(v.y, v.h, h); x != v.x || y != v.y {
					m.move(v.id, x, y)
				}
			}
			known = now
			if newlyHidden(m.windows(), covered, w*h) {
				on("hidden", nil)
			}
			small := m.shown("kakaotalk.exe")
			for _, r := range alerts.note(small, sc.focus.resting()) {
				log.Printf(tr("카카오톡: 새 메시지 알림으로 치지 않은 창 (크기 %dx%d, 위치 %d,%d, 화면 %dx%d)", "KakaoTalk: window not treated as a message alert (size %dx%d, position %d,%d, screen %dx%d)"), r.w, r.h, r.x, r.y, w, h)
			}
			found, pic := alerts.check(time.Now(), small, w, h, sc.scale(), func(r rect) *image.RGBA { return m.photo(r, w, h) })
			if listed { // 알림 창이 뜬 메시지는 목록에서 다시 알리지 않는다
				if more, row := list.watch(m, sc.focus.resting(), time.Now(), sc.scale()); more && !found && time.Since(alerts.last) > 4*time.Second {
					found, pic = true, row
				}
			}
			if found {
				on("alert", card(pic))
			}
		}
	}()
	return nil
}

func (m *wm) held() bool {
	p, err := xproto.QueryPointer(m.x, m.root).Reply()
	return err == nil && p.Mask&xproto.KeyButMaskButton1 != 0
}

// newlyHidden은 보이는 창이 있는데 다른 창이 최소화되거나 완전히 덮인 채로 있는지 본다. 창이 뜨는 동안 잠깐
// 덮인 것과, 닫으면 되는 화면을 채운 창(사진 보기 등)에 덮인 것은 치지 않는다. was에 이어진 횟수를 적어 둔다.
func newlyHidden(all []window, was map[xproto.Window]int, screen int) (found bool) {
	var above []rect
	now := map[xproto.Window]int{}
	visible := false
	for i := len(all) - 1; i >= 0; i-- {
		v := all[i]
		if v.w < 150 || v.h < 150 { // 알림이나 도구 창
			continue
		}
		if v.hidden || exposed(v.rect, above)*20 < v.area() {
			now[v.id] = was[v.id] + 1
			found = found || now[v.id] == 4
		} else {
			visible = true
		}
		if !v.hidden && v.area()*10 < screen*9 {
			above = append(above, v.rect)
		}
	}
	clear(was)
	maps.Copy(was, now)
	return found && visible
}
