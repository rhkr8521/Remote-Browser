package main

import (
	"bytes"
	"encoding/base64"
	"hash/crc32"
	"image"
	"image/draw"
	"image/png"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jezek/xgb/xproto"
)

// 카카오톡에 새 메시지가 오면 접속한 사람의 브라우저에도 알린다. 카카오톡의 대화에는 손대지 않고, 화면
// 구석에 뜬 작은 알림 창을 사진으로 찍어 보낸다. 사진은 어디에도 저장하지 않는다.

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

// alertWatch는 떠 있는 창을 기억한다. seen은 한 번이라도 알림 창으로 본 창이다.
type alertWatch struct {
	seen   map[xproto.Window]bool
	old    map[xproto.Window]bool // 누가 앱을 보는 동안에도 떠 있던 창
	fresh  map[xproto.Window]rect // 아무도 보지 않는 동안 새로 뜬 창
	toasts map[xproto.Window]*toast
	last   time.Time
	missed int
}

type toast struct {
	rect
	born      time.Time
	sum, sent uint32 // 방금 찍은 사진과 마지막으로 보낸 사진
	told      bool
}

func newAlertWatch() *alertWatch {
	return &alertWatch{seen: map[xproto.Window]bool{}, old: map[xproto.Window]bool{}, fresh: map[xproto.Window]rect{}, toasts: map[xproto.Window]*toast{}}
}

// check는 알릴 메시지가 있는지 보고 알림 창의 사진을 돌려준다. 창이 미끄러지거나 그려지는 동안을 피해, 자리와
// 그림이 두 번 이어서 같을 때 보낸다. 떠 있는 창의 내용이 바뀌면 다음 메시지가 온 것이므로 다시 알린다.
func (a *alertWatch) check(now time.Time, wins map[xproto.Window]rect, w, h int, scale float64, photo func(rect) *image.RGBA) (found bool, pic *image.RGBA) {
	const gap = 2 * time.Second // 알림 사이의 가장 짧은 간격이자, 그림이 멈추지 않을 때 기다리는 시간
	free := now.Sub(a.last) >= gap
	for _, id := range slices.Sorted(maps.Keys(wins)) {
		r := wins[id]
		// 아무도 보지 않는데 저절로 뜬 창이면 자리가 어디든 알림이다
		if _, ok := a.fresh[id]; !isToast(r, w, h, scale) && !(ok && toastSized(r, scale)) {
			continue
		}
		a.seen[id] = true
		if framed(id, wins) {
			continue
		}
		t := a.toasts[id]
		if t == nil {
			t = &toast{born: now}
			a.toasts[id] = t
		}
		p := photo(r)
		if p != nil && blank(p) {
			p = nil
		}
		sum := uint32(0)
		if p != nil {
			sum = crc32.ChecksumIEEE(p.Pix)
		}
		still := p != nil && t.rect == r && t.sum == sum
		t.rect, t.sum = r, sum
		if t.told && sum == t.sent || found || !free || !still && (t.told || now.Sub(t.born) < gap) {
			continue
		}
		t.told, t.sent = true, sum
		found, pic = true, p
	}
	for id, t := range a.toasts {
		if _, ok := wins[id]; !ok {
			if !t.told && !found && free { // 찍기 전에 사라졌어도 알리기는 한다
				found = true
			}
			delete(a.toasts, id)
		}
	}
	for id := range a.seen {
		if _, ok := wins[id]; !ok {
			delete(a.seen, id)
		}
	}
	if found {
		a.last = now
	}
	return found, pic
}

// framed는 다른 창을 감싼 그림자 창인지 본다. 같은 알림을 두 번 보내지 않게 안쪽 창만 쓴다.
func framed(id xproto.Window, wins map[xproto.Window]rect) bool {
	r := wins[id]
	for other, o := range wins {
		c := r.cut(o)
		if other == id || c.w <= 0 || c.h <= 0 || c.area()*10 < o.area()*8 || o.area()*2 < r.area() {
			continue
		}
		if o.area() < r.area() || o.area() == r.area() && other < id {
			return true
		}
	}
	return false
}

// blank는 아직 아무것도 그리지 않은 창인지 본다.
func blank(p *image.RGBA) bool {
	for i := 4; i < len(p.Pix); i += 4 {
		if [4]byte(p.Pix[i:i+4]) != [4]byte(p.Pix[:4]) {
			return false
		}
	}
	return true
}

// photo는 화면에 보이는 그대로 찍는다.
func (m *wm) photo(r rect, w, h int) *image.RGBA {
	r = r.cut(rect{0, 0, w, h})
	if r.w <= 0 || r.h <= 0 {
		return nil
	}
	return m.read(xproto.Drawable(m.root), r)
}

func (m *wm) read(from xproto.Drawable, r rect) *image.RGBA {
	got, err := xproto.GetImage(m.x, xproto.ImageFormatZPixmap, from, int16(r.x), int16(r.y), uint16(r.w), uint16(r.h), ^uint32(0)).Reply()
	if err != nil || len(got.Data) < r.w*r.h*4 {
		return nil
	}
	p := image.NewRGBA(image.Rect(0, 0, r.w, r.h))
	for i := 0; i < len(p.Pix); i += 4 {
		p.Pix[i], p.Pix[i+1], p.Pix[i+2], p.Pix[i+3] = got.Data[i+2], got.Data[i+1], got.Data[i], 255
	}
	return p
}

// cardWidth는 알림의 사진 칸을 고해상도 화면에서도 채우는 너비다. 작은 사진은 브라우저가 키워 주지 않는다.
const cardWidth = 720

// card는 사진을 브라우저 알림에 붙일 PNG로 만든다.
func card(p *image.RGBA) []byte {
	if p == nil {
		return nil
	}
	var b bytes.Buffer
	if png.Encode(&b, enlarge(frame(p), cardWidth)) != nil {
		return nil
	}
	return b.Bytes()
}

// frame은 가로세로를 2:1로 맞춘다. 비율이 다르면 Windows와 Android가 양 끝을 잘라 이름이나 내용이 보이지
// 않는다. 남는 자리는 알림 창의 바탕색으로 채운다.
func frame(p *image.RGBA) *image.RGBA {
	w, h := p.Rect.Dx(), p.Rect.Dy()
	box := image.NewRGBA(image.Rect(0, 0, max(w, h*2), max(h, (w+1)/2)))
	draw.Draw(box, box.Rect, image.NewUniform(p.At(min(3, w-1), h/2)), image.Point{}, draw.Src)
	at := image.Pt((box.Rect.Dx()-w)/2, (box.Rect.Dy()-h)/2)
	draw.Draw(box, p.Rect.Add(at), p, image.Point{}, draw.Src)
	return box
}

// enlarge는 width보다 작은 사진을 이웃한 점을 섞어 부드럽게 키운다.
func enlarge(p *image.RGBA, width int) *image.RGBA {
	w, h := p.Rect.Dx(), p.Rect.Dy()
	if w >= width {
		return p
	}
	height := (h*width + w/2) / w
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	// spot은 새 점이 놓이는 원래 자리의 두 점과, 뒤쪽 점을 섞는 비율(256분의 몇)이다
	spot := func(i, from, to int) (a, b, mix int) {
		v := max(0, ((2*i+1)*from*128)/to-128)
		a = min(v>>8, from-1)
		return a, min(a+1, from-1), v & 255
	}
	for y := range height {
		y0, y1, my := spot(y, h, height)
		for x := range width {
			x0, x1, mx := spot(x, w, width)
			for c := range 4 {
				px := func(x, y int) int { return int(p.Pix[y*p.Stride+x*4+c]) }
				top := px(x0, y0)*(256-mx) + px(x1, y0)*mx
				low := px(x0, y1)*(256-mx) + px(x1, y1)*mx
				out.Pix[y*out.Stride+x*4+c] = byte((top*(256-my) + low*my) >> 16)
			}
		}
	}
	return out
}

// toastSized는 대화창이나 도움말이 아니라 알림 창만 한 크기인지 본다.
func toastSized(r rect, scale float64) bool {
	at := func(v float64) int { return int(v * scale) }
	return r.w >= at(150) && r.w <= at(600) && r.h >= at(40) && r.h <= at(400) && r.w > r.h/2
}

// note는 아무도 앱을 보지 않는 동안 새로 뜬 창을 적어 두고, 끝내 알림으로 치지 않은 채 사라진 창을 돌려준다.
// 카카오톡이 알림 창의 모양을 바꿔 알림이 오지 않게 되면 이것으로 알아낸다. check보다 먼저 부른다.
func (a *alertWatch) note(wins map[xproto.Window]rect, resting bool) (gone []rect) {
	for id, r := range a.fresh {
		if _, ok := wins[id]; !ok {
			delete(a.fresh, id)
			if !a.seen[id] && a.missed < 20 {
				a.missed++
				gone = append(gone, r)
			}
		}
	}
	for id := range a.old {
		if _, ok := wins[id]; !ok {
			delete(a.old, id)
		}
	}
	for id, r := range wins {
		if !resting {
			a.old[id] = true
			delete(a.fresh, id)
		} else if !a.old[id] && r.w >= 40 && r.h >= 20 {
			a.fresh[id] = r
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
		if w, h, err := f.m.size(); err == nil { // 목록 위에 있으면 그 줄의 색이 달라지므로 빈 곳으로 치운다
			xproto.WarpPointer(f.m.x, 0, f.m.root, 0, 0, 0, 0, int16(w-1), int16(h-1))
		}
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
	turned := c.alerts != alerts
	c.away, c.alerts = !looking, alerts
	c.srv.mu.Unlock()
	if turned && alerts {
		log.Print(tr("새 메시지 알림을 켠 브라우저가 연결되었습니다", "a browser with message alerts on is connected"))
	}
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
func (s *Server) alert(a *appDef, pic []byte) {
	shown := s.screen.Load().id == a.id
	n, looking := 0, 0
	msg := map[string]any{"t": "alert", "app": a.id}
	if len(pic) > 0 {
		msg["img"] = base64.StdEncoding.EncodeToString(pic)
	}
	s.mu.Lock()
	for c := range s.clients {
		if c.alerts && (c.away || !shown) {
			c.push(msg)
			n++
		} else if c.alerts {
			looking++
		}
	}
	note := n == 0 && looking > 0 && time.Since(s.alertNote) > 10*time.Minute
	if note {
		s.alertNote = time.Now()
	}
	s.mu.Unlock()
	if note {
		log.Printf(tr("%s: 알림 창이 떴지만, 알림을 켠 사람이 화면을 보고 있어 보내지 않았습니다", "%s: an alert appeared but was not sent because everyone with alerts on is looking at it"), a.name)
	}
	if n > 0 && len(pic) > 0 {
		log.Printf(tr("%s: 새 알림을 브라우저 %d곳에 보냈습니다", "%s: sent a new alert to %d browser(s)"), a.name, n)
	} else if n > 0 {
		log.Printf(tr("%s: 새 알림을 사진 없이 브라우저 %d곳에 보냈습니다", "%s: sent a new alert without a picture to %d browser(s)"), a.name, n)
	}
}
