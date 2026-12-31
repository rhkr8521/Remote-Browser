package main

import (
	"log"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/composite"
	"github.com/jezek/xgb/damage"
	"github.com/jezek/xgb/shape"
	"github.com/jezek/xgb/xproto"
)

// Chrome은 합성기(창의 그림자와 투명도를 그리는 프로그램)가 없으면 팝업을 테두리 없는 네모로 그린다.
// 진짜 합성기는 화면 전체를 매번 한 번 더 그려 영상이 느려지므로, 있다고만 알리고 필요한 일만 대신한다.
// 창 안에 그리는 말풍선은 Chrome이 그림자까지 스스로 그린다. 메뉴처럼 따로 뜨는 창은 그림자 자리가
// 검게 나오므로 불투명한 부분만 남기고 얇은 테두리를 두른다.

const (
	popupWait  = 400 * time.Millisecond // 이 안에 그림이 다 나오지 않아도 팝업을 보여 준다
	claimAfter = 3 * time.Second
)

// noFade는 팝업이 서서히 나타나고 사라지지 않게 한다. 합성기가 없으면 검은색에서 밝아지는 것으로 보인다.
const noFade = "--wm-window-animations-disabled"

type popup struct {
	w, h  int
	dmg   damage.Damage
	shown bool
	since time.Time          // 화면에 뜬 때. 뜨지 않았으면 0
	shape []xproto.Rectangle // 정하지 않았으면 nil. 빈틈없는 네모는 정하지 않는다
}

// span은 한 줄에서 불투명한 부분이다. 없으면 from이 to보다 크거나 같다.
type span struct{ from, to int }

// opaque는 32비트 그림에서 줄마다 불투명한 부분을 찾는다. 원래 반투명한 팝업도 있어 가장 짙은 곳을
// 기준으로 한다. 아직 그려지지 않았으면 nil을 돌려준다.
func opaque(px []byte, w, h int) (rows []span, solid bool) {
	if w <= 0 || h <= 0 || len(px) < w*h*4 {
		return nil, false
	}
	top := byte(0)
	for i := 3; i < w*h*4; i += 4 {
		top = max(top, px[i])
	}
	if top < 32 {
		return nil, false
	}
	limit := byte(int(top) * 4 / 5)
	rows = make([]span, h)
	for y := range rows {
		row := px[y*w*4 : (y+1)*w*4]
		a, b := 0, w
		for a < b && row[a*4+3] < limit {
			a++
		}
		for b > a && row[b*4-1] < limit {
			b--
		}
		rows[y] = span{a, b}
	}
	return rows, top >= 250
}

// ring은 불투명한 부분을 사방으로 1픽셀 넓힌다. 넓어진 만큼이 테두리가 된다.
func ring(rows []span, w int) []span {
	out := make([]span, len(rows))
	for y := range rows {
		s := span{w, 0}
		for _, r := range rows[max(0, y-1):min(len(rows), y+2)] {
			if r.from < r.to {
				s = span{min(s.from, max(0, r.from-1)), max(s.to, min(w, r.to+1))}
			}
		}
		out[y] = s
	}
	return out
}

// rectangles는 같은 줄을 합쳐 X 서버에 보낼 모양을 만든다.
func rectangles(rows []span) (out []xproto.Rectangle) {
	for y, r := range rows {
		if r.from >= r.to {
			continue
		}
		if n := len(out) - 1; n >= 0 && int(out[n].X) == r.from && int(out[n].Width) == r.to-r.from && int(out[n].Y)+int(out[n].Height) == y {
			out[n].Height++
			continue
		}
		out = append(out, xproto.Rectangle{X: int16(r.from), Y: int16(y), Width: uint16(r.to - r.from), Height: 1})
	}
	return out
}

// filled는 테두리 안쪽까지 그려졌는지 본다.
func filled(px []byte, w int, rows []span) bool {
	for i := 1; i < 8; i++ {
		y := len(rows) * i / 8
		if r := rows[y]; r.from >= r.to || px[(y*w+(r.from+r.to)/2)*4+3] < 200 {
			return false
		}
	}
	return true
}

// edgeColor는 팝업의 바탕이 밝은지 어두운지에 맞춘 테두리 색이다.
func edgeColor(px []byte, w int, rows []span) uint32 {
	r := rows[len(rows)/2]
	if r.from >= r.to {
		return 0xffc4c7c5
	}
	at := (len(rows)/2*w + min(r.from+2, r.to-1)) * 4
	if int(px[at])+int(px[at+1])+int(px[at+2]) < 3*128 {
		return 0xff5f6368
	}
	return 0xffc4c7c5
}

type popups struct {
	x    *xgb.Conn
	root xproto.Window
	own  xproto.Window // 합성기가 있다고 알리는 데 쓰는 창
	atom xproto.Atom
	all  map[xproto.Window]*popup

	windows map[xproto.Window]bool // 떠 있는 보통 창
	since   time.Time              // 보통 창이 하나라도 떠 있기 시작한 때
	claimed bool
}

// dressPopups는 이 화면에 뜨는 팝업의 모양을 다듬는다. 실패해도 팝업은 전처럼 네모로 나올 뿐이다.
func (sc *Screen) dressPopups() error {
	x, err := xgb.NewConnDisplay(sc.display)
	if err != nil {
		return err
	}
	p := &popups{x, xproto.Setup(x).DefaultScreen(x).Root, 0, 0, map[xproto.Window]*popup{}, map[xproto.Window]bool{}, time.Time{}, false}
	if err := p.start(); err != nil {
		x.Close()
		return err
	}
	go p.run()
	return nil
}

func (p *popups) start() error {
	for _, init := range []func(*xgb.Conn) error{composite.Init, damage.Init, shape.Init} {
		if err := init(p.x); err != nil {
			return err
		}
	}
	if _, err := composite.QueryVersion(p.x, 0, 4).Reply(); err != nil {
		return err
	}
	if _, err := damage.QueryVersion(p.x, 1, 1).Reply(); err != nil {
		return err
	}
	if err := xproto.ChangeWindowAttributesChecked(p.x, p.root, xproto.CwEventMask, []uint32{xproto.EventMaskSubstructureNotify}).Check(); err != nil {
		return err
	}
	atom, err := xproto.InternAtom(p.x, false, 13, "_NET_WM_CM_S0").Reply()
	if err != nil {
		return err
	}
	p.atom = atom.Atom
	if p.own, err = xproto.NewWindowId(p.x); err != nil {
		return err
	}
	return xproto.CreateWindowChecked(p.x, 0, p.own, p.root, -5, -5, 1, 1, 0, xproto.WindowClassInputOnly, 0, 0, nil).Check()
}

// claim은 창이 뜨고 조금 지난 뒤에 합성기가 있다고 알리고, 창이 모두 닫히면 거둔다. 켜질 때부터 알리면
// 프로그램이 가상 화면의 GPU가 다루지 못하는 형식을 골라 CPU로 그리게 된다.
func (p *popups) claim(now time.Time) {
	switch {
	case len(p.windows) == 0:
		p.since = time.Time{}
	case p.since.IsZero():
		p.since = now
	}
	on := !p.since.IsZero() && now.Sub(p.since) > claimAfter
	if on == p.claimed {
		return
	}
	p.claimed = on
	owner := p.own
	if !on {
		owner = 0
	}
	xproto.SetSelectionOwner(p.x, owner, p.atom, 0)
}

func (p *popups) run() {
	defer p.x.Close()
	events := make(chan xgb.Event, 64)
	go func() {
		defer close(events)
		for {
			ev, err := p.x.WaitForEvent()
			if ev == nil && err == nil {
				return
			}
			if ev != nil {
				events <- ev
			}
		}
	}()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return
			}
			p.handle(ev)
		case now := <-tick.C:
			p.claim(now)
			for id, v := range p.all {
				if !v.shown && !v.since.IsZero() && now.Sub(v.since) > 2*popupWait {
					p.show(id, v)
				}
			}
		}
	}
}

func (p *popups) handle(ev xgb.Event) {
	switch ev := ev.(type) {
	case xproto.CreateNotifyEvent:
		if ev.OverrideRedirect && ev.Parent == p.root {
			p.adopt(ev.Window)
		}
	case xproto.MapNotifyEvent:
		if !ev.OverrideRedirect {
			p.windows[ev.Window] = true
		}
		if v := p.all[ev.Window]; v != nil && v.since.IsZero() {
			v.since = time.Now()
			p.dress(ev.Window, v)
		}
	case xproto.UnmapNotifyEvent:
		delete(p.windows, ev.Window)
		if v := p.all[ev.Window]; v != nil { // 툴팁처럼 다시 쓰는 창
			p.hide(ev.Window, v)
			v.since = time.Time{}
		}
	case xproto.ConfigureNotifyEvent:
		if v := p.all[ev.Window]; v != nil && (v.w != int(ev.Width) || v.h != int(ev.Height)) {
			v.w, v.h = int(ev.Width), int(ev.Height)
			if v.shape != nil { // 옛 모양에 잘리지 않게 풀고, 새 모양을 정할 때까지 숨긴다
				v.shape = nil
				shape.Mask(p.x, shape.SoSet, shape.SkBounding, ev.Window, 0, 0, 0)
				shape.Mask(p.x, shape.SoSet, shape.SkClip, ev.Window, 0, 0, 0)
				p.hide(ev.Window, v)
			}
		}
	case xproto.DestroyNotifyEvent:
		delete(p.windows, ev.Window)
		delete(p.all, ev.Window)
	case damage.NotifyEvent:
		// 비우지 않으면 더 알리지 않는다. 보여 준 뒤에는 마우스를 움직일 때마다 그림을 읽을 까닭이 없다.
		if v := p.all[xproto.Window(ev.Drawable)]; v != nil && !v.shown {
			damage.Subtract(p.x, ev.Damage, 0, 0)
			if !v.since.IsZero() {
				p.dress(xproto.Window(ev.Drawable), v)
			}
		}
	}
}

// adopt는 투명도가 있는 새 팝업을 맡는다. 자기 그림을 따로 갖게 하고(Automatic), 모양을 정할 때까지는
// 화면에 나오지 않게 한다(Manual). 다른 창 뒤에 숨기면 Chrome이 가려졌다고 보고 그리지 않는다.
func (p *popups) adopt(id xproto.Window) {
	g, err := xproto.GetGeometry(p.x, xproto.Drawable(id)).Reply()
	if err != nil || g.Depth != 32 {
		return
	}
	a, err := xproto.GetWindowAttributes(p.x, id).Reply()
	if err != nil || a.Class != xproto.WindowClassInputOutput {
		return
	}
	dmg, err := damage.NewDamageId(p.x)
	if err != nil {
		return
	}
	if composite.RedirectWindowChecked(p.x, id, composite.RedirectAutomatic).Check() != nil ||
		composite.RedirectWindowChecked(p.x, id, composite.RedirectManual).Check() != nil ||
		damage.CreateChecked(p.x, dmg, xproto.Drawable(id), damage.ReportLevelNonEmpty).Check() != nil {
		return
	}
	v := &popup{w: int(g.Width), h: int(g.Height), dmg: dmg}
	p.all[id] = v
	if a.MapState != xproto.MapStateUnmapped {
		v.since = time.Now()
		p.dress(id, v)
	}
}

func (p *popups) show(id xproto.Window, v *popup) {
	if !v.shown {
		v.shown = true
		composite.UnredirectWindow(p.x, id, composite.RedirectManual)
	}
}

func (p *popups) hide(id xproto.Window, v *popup) {
	if v.shown {
		v.shown, v.since = false, time.Now()
		composite.RedirectWindow(p.x, id, composite.RedirectManual)
		damage.Subtract(p.x, v.dmg, 0, 0)
	}
}

// dress는 다 그려진 그림을 보고 모양을 정한다. 모양을 정하면 그림이 지워지고 프로그램이 다시 그리므로,
// 다시 그려진 것을 보고 나서 보여 준다.
func (p *popups) dress(id xproto.Window, v *popup) {
	img, err := xproto.GetImage(p.x, xproto.ImageFormatZPixmap, xproto.Drawable(id), 0, 0, uint16(v.w), uint16(v.h), 0xffffffff).Reply()
	if err != nil {
		return
	}
	rows, solid := opaque(img.Data, v.w, v.h)
	late := time.Since(v.since) > popupWait
	if rows == nil || !solid && !late {
		return // 아직 그리지 않았거나 서서히 나타나는 중이다
	}
	if v.shape != nil {
		if filled(img.Data, v.w, rows) || late {
			p.show(id, v)
		}
		return
	}
	inner := rectangles(rows)
	if len(inner) == 1 && int(inner[0].Width) == v.w && int(inner[0].Height) == v.h { // 선택 목록 등은 자기 테두리가 있다
		p.show(id, v)
		return
	}
	v.shape = inner
	xproto.ChangeWindowAttributes(p.x, id, xproto.CwBorderPixel, []uint32{edgeColor(img.Data, v.w, rows)})
	shape.Rectangles(p.x, shape.SoSet, shape.SkClip, xproto.ClipOrderingUnsorted, id, 0, 0, inner)
	shape.Rectangles(p.x, shape.SoSet, shape.SkBounding, xproto.ClipOrderingUnsorted, id, 0, 0, rectangles(ring(rows, v.w)))
}

func (sc *Screen) keepPopups() {
	if err := sc.dressPopups(); err != nil {
		log.Printf(tr("팝업 테두리를 켜지 못했습니다: %v", "Could not enable popup borders: %v"), err)
	}
}
