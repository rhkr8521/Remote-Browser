package main

import (
	"log"
	"sync"
	"time"

	"github.com/jezek/xgb/xproto"
)

// 카카오톡에 새 메시지가 오면 접속한 사람의 브라우저에도 알린다. 카카오톡의 대화에는 손대지 않고, 화면
// 구석에 작은 알림 창이 뜨는 것만 본다. 그래서 누가 보냈는지는 알 수 없다.

// isToast는 새 메시지 알림처럼 화면 구석에 붙은 작은 창인지 본다.
func isToast(r rect, w, h int, scale float64) bool {
	at := func(v float64) int { return int(v * scale) }
	if r.w < at(180) || r.w > at(480) || r.h < at(50) || r.h > at(260) || r.w*2 > w {
		return false
	}
	left, right, top, bottom := r.x, w-r.x-r.w, r.y, h-r.y-r.h
	side := min(left, right) <= at(40) && min(left, right) >= -at(20)
	return side && (bottom >= -at(20) && bottom <= at(90) || top >= -at(20) && top <= at(40))
}

// alertWatch는 떠 있는 창을 기억한다. 값은 이미 알림으로 쳤는지다.
type alertWatch struct {
	seen   map[xproto.Window]bool
	small  map[xproto.Window]rect
	last   time.Time
	missed int
}

func newAlertWatch() *alertWatch {
	return &alertWatch{seen: map[xproto.Window]bool{}, small: map[xproto.Window]rect{}}
}

// check는 알림 창이 새로 떴는지 본다. 메시지가 잇달아 오면 5초에 한 번만 알린다.
func (a *alertWatch) check(now time.Time, wins map[xproto.Window]rect, w, h int, scale float64) bool {
	found := false
	for id, r := range wins {
		if !a.seen[id] { // 미끄러져 들어오는 동안에는 자리가 다르므로 떠 있는 내내 본다
			a.seen[id] = isToast(r, w, h, scale)
			found = found || a.seen[id]
		}
	}
	for id := range a.seen {
		if _, ok := wins[id]; !ok {
			delete(a.seen, id)
		}
	}
	if !found || now.Sub(a.last) < 5*time.Second {
		return false
	}
	a.last = now
	return true
}

// miss는 아무도 앱을 보지 않을 때 떴다가 사라진 작은 창을 끝내 알림으로 치지 않았으면 크기와 자리를 기록에
// 남긴다. 카카오톡이 알림 창의 모양을 바꿔 알림이 오지 않게 되면 이것으로 알아낸다. check보다 먼저 부른다.
func (a *alertWatch) miss(wins map[xproto.Window]rect, resting bool, w, h int, scale float64) (gone []rect) {
	for id, r := range a.small {
		if _, ok := wins[id]; !ok {
			delete(a.small, id)
			if !a.seen[id] && a.missed < 10 {
				a.missed++
				gone = append(gone, r)
			}
		}
	}
	for id, r := range wins {
		if resting && r.w >= int(120*scale) && r.h >= int(40*scale) && r.w*2 <= w && r.h*2 <= h {
			a.small[id] = r
		}
	}
	return gone
}

// shown은 그 프로그램이 띄운, 보이는 창을 모두 돌려준다. 알림 창은 창 관리자를 거치지 않아 windows에는 없다.
func (m *wm) shown(class string) map[xproto.Window]rect {
	out := map[xproto.Window]rect{}
	ids := m.list(m.root, "_NET_CLIENT_LIST")
	if tree, err := xproto.QueryTree(m.x, m.root).Reply(); err == nil {
		for _, w := range tree.Children {
			ids = append(ids, uint32(w))
		}
	}
	for _, id := range ids {
		w := xproto.Window(id)
		if r, ok := m.shape(w); ok && m.class(w) == class {
			out[w] = r
		}
	}
	return out
}

func (m *wm) class(w xproto.Window) string {
	c, err := xproto.GetProperty(m.x, false, w, xproto.AtomWmClass, xproto.AtomString, 0, 64).Reply()
	if err != nil {
		return ""
	}
	for i, b := range c.Value {
		if b == 0 {
			return string(c.Value[:i])
		}
	}
	return ""
}

// shape는 보이는 창의 자리다.
func (m *wm) shape(w xproto.Window) (rect, bool) {
	a, err := xproto.GetWindowAttributes(m.x, w).Reply()
	if err != nil || a.MapState != xproto.MapStateViewable || a.Class == xproto.WindowClassInputOnly {
		return rect{}, false
	}
	g, err := xproto.GetGeometry(m.x, xproto.Drawable(w)).Reply()
	if err != nil {
		return rect{}, false
	}
	at, err := xproto.TranslateCoordinates(m.x, w, m.root, 0, 0).Reply()
	if err != nil {
		return rect{}, false
	}
	return rect{int(at.DstX), int(at.DstY), int(g.Width), int(g.Height)}, true
}

// focusRest는 아무도 앱을 보지 않는 동안 앱의 입력 초점을 풀어 둔다. 열어 둔 대화방에 초점이 남아 있으면
// 카카오톡은 사용자가 보고 있다고 여겨 알리지 않고, 온 메시지를 읽은 것으로 처리한다.
type focusRest struct {
	mu   sync.Mutex
	m    *wm
	win  xproto.Window // 초점을 대신 받는, 보이지 않는 창
	from xproto.Window // 초점이 있던 창
	on   bool
}

func (f *focusRest) resting() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.on
}

func (f *focusRest) set(display string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.on == on {
		return
	}
	if f.m == nil {
		m, err := openWM(display)
		if err != nil {
			return
		}
		id, err := xproto.NewWindowId(m.x)
		if err == nil {
			err = xproto.CreateWindowChecked(m.x, 0, id, m.root, -10, -10, 1, 1, 0, xproto.WindowClassInputOnly, 0, xproto.CwOverrideRedirect, []uint32{1}).Check()
		}
		if err == nil {
			err = xproto.MapWindowChecked(m.x, id).Check()
		}
		if err != nil {
			m.x.Close()
			return
		}
		f.m, f.win = m, id
	}
	f.on = on
	if on {
		f.from = 0
		if a := f.m.list(f.m.root, "_NET_ACTIVE_WINDOW"); len(a) == 1 {
			f.from = xproto.Window(a[0])
		}
		xproto.SetInputFocusChecked(f.m.x, xproto.InputFocusPointerRoot, f.win, xproto.TimeCurrentTime).Check()
		return
	}
	now, err := xproto.GetInputFocus(f.m.x).Reply()
	if err != nil || now.Focus != f.win { // 그사이 다른 창이 초점을 받았다
		return
	}
	for _, v := range f.m.windows() {
		if v.id == f.from && !v.hidden {
			f.m.activate(v.id)
		}
	}
}

// looks는 이 사람이 원격 화면을 보고 있는지와 알림을 켰는지 적어 둔다.
func (c *Client) looks(looking, alerts bool) {
	c.srv.mu.Lock()
	c.away, c.alerts = !looking, alerts
	c.srv.mu.Unlock()
	c.srv.rest()
}

// rest는 알림을 켠 사람이 있고 앱을 보는 사람이 없으면 앱의 초점을 푼다.
func (s *Server) rest() {
	s.resize.Lock()
	apps := make([]*Screen, 0, len(s.apps))
	for _, sc := range s.apps {
		apps = append(apps, sc)
	}
	s.resize.Unlock()
	for _, sc := range apps {
		if !sc.wine {
			continue
		}
		s.mu.Lock()
		wanted, seen := false, false
		for c := range s.clients {
			wanted = wanted || c.alerts
			seen = seen || !c.away && s.screen.Load() == sc
		}
		s.mu.Unlock()
		sc.focus.set(sc.display, wanted && !seen)
	}
}

// alert는 알림을 켠 사람 가운데 지금 앱을 보고 있지 않은 사람에게 알린다.
func (s *Server) alert(a *appDef) {
	shown := s.screen.Load().id == a.id
	n := 0
	s.mu.Lock()
	for c := range s.clients {
		if c.alerts && (c.away || !shown) {
			c.push(map[string]any{"t": "alert", "app": a.id})
			n++
		}
	}
	s.mu.Unlock()
	if n > 0 {
		log.Printf(tr("%s: 새 알림을 브라우저 %d곳에 보냈습니다", "%s: sent a new alert to %d browser(s)"), a.name, n)
	}
}
