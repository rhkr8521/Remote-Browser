package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/damage"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

// 브라우저의 KeyboardEvent.code → X 키코드 (US 배열 기준)
var keycodes = map[string]byte{
	"Escape": 9, "Digit1": 10, "Digit2": 11, "Digit3": 12, "Digit4": 13, "Digit5": 14, "Digit6": 15, "Digit7": 16,
	"Digit8": 17, "Digit9": 18, "Digit0": 19, "Minus": 20, "Equal": 21, "Backspace": 22, "Tab": 23,
	"KeyQ": 24, "KeyW": 25, "KeyE": 26, "KeyR": 27, "KeyT": 28, "KeyY": 29, "KeyU": 30, "KeyI": 31, "KeyO": 32, "KeyP": 33,
	"BracketLeft": 34, "BracketRight": 35, "Enter": 36, "ControlLeft": 37,
	"KeyA": 38, "KeyS": 39, "KeyD": 40, "KeyF": 41, "KeyG": 42, "KeyH": 43, "KeyJ": 44, "KeyK": 45, "KeyL": 46,
	"Semicolon": 47, "Quote": 48, "Backquote": 49, "ShiftLeft": 50, "Backslash": 51,
	"KeyZ": 52, "KeyX": 53, "KeyC": 54, "KeyV": 55, "KeyB": 56, "KeyN": 57, "KeyM": 58,
	"Comma": 59, "Period": 60, "Slash": 61, "ShiftRight": 62, "NumpadMultiply": 63, "AltLeft": 64, "Space": 65,
	"F1": 67, "F2": 68, "F3": 69, "F4": 70, "F5": 71, "F6": 72, "F7": 73, "F8": 74, "F9": 75, "F10": 76,
	"Numpad7": 79, "Numpad8": 80, "Numpad9": 81, "NumpadSubtract": 82, "Numpad4": 83, "Numpad5": 84, "Numpad6": 85,
	"NumpadAdd": 86, "Numpad1": 87, "Numpad2": 88, "Numpad3": 89, "Numpad0": 90, "NumpadDecimal": 91,
	"F11": 95, "F12": 96, "NumpadEnter": 104, "ControlRight": 105, "NumpadDivide": 106, "AltRight": 108,
	"Home": 110, "ArrowUp": 111, "PageUp": 112, "ArrowLeft": 113, "ArrowRight": 114, "End": 115, "ArrowDown": 116,
	"PageDown": 117, "Insert": 118, "Delete": 119, "MetaLeft": 133, "MetaRight": 134, "ContextMenu": 135,
}

const (
	keyCtrl  = 37
	keyShift = 50
	keyV     = 55
)

type keyRef struct {
	code  byte
	shift bool
}

type Input struct {
	mu    sync.Mutex
	x     *xgb.Conn
	root  xproto.Window
	syms  map[xproto.Keysym]keyRef
	spare []byte // 배열에 없는 글자(한글 등)를 임시로 할당할 빈 키코드
	used  map[xproto.Keysym]byte
	owner map[byte]xproto.Keysym
	next  int
	held  map[byte]int
	per   int
	btns  map[byte]bool
	sc    *Screen
	typed time.Time // 마지막으로 키를 누른 때
}

func newInput(sc *Screen) (*Input, error) {
	xgb.Logger.SetOutput(io.Discard) // 인증 파일이 없다는 안내가 매번 찍히는 것을 막는다
	x, err := xgb.NewConnDisplay(sc.display)
	if err != nil {
		return nil, err
	}
	if err := xtest.Init(x); err != nil {
		return nil, err
	}
	setup := xproto.Setup(x)
	in := &Input{x: x, root: setup.DefaultScreen(x).Root, syms: map[xproto.Keysym]keyRef{},
		used: map[xproto.Keysym]byte{}, owner: map[byte]xproto.Keysym{}, held: map[byte]int{}, btns: map[byte]bool{}, sc: sc}
	lo, hi := setup.MinKeycode, setup.MaxKeycode
	m, err := xproto.GetKeyboardMapping(x, lo, byte(hi-lo+1)).Reply()
	if err != nil {
		return nil, err
	}
	in.per = int(m.KeysymsPerKeycode)
	for i := 0; i*in.per < len(m.Keysyms); i++ {
		row := m.Keysyms[i*in.per : (i+1)*in.per]
		code := byte(int(lo) + i)
		empty := true
		for _, s := range row {
			empty = empty && s == 0
		}
		if empty {
			in.spare = append(in.spare, code)
			continue
		}
		for lvl := 0; lvl < 2 && lvl < len(row); lvl++ {
			if _, dup := in.syms[row[lvl]]; row[lvl] != 0 && !dup {
				in.syms[row[lvl]] = keyRef{code, lvl == 1}
			}
		}
	}
	return in, nil
}

func (in *Input) fake(typ, detail byte, x, y int) {
	xtest.FakeInput(in.x, typ, detail, 0, in.root, int16(x), int16(y), 0)
}

func (in *Input) move(x, y int) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.fake(xproto.MotionNotify, 0, x, y)
}

func (in *Input) button(b byte, down bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if down {
		in.btns[b] = true
	} else {
		delete(in.btns, b)
	}
	in.fake(map[bool]byte{true: xproto.ButtonPress, false: xproto.ButtonRelease}[down], b, 0, 0)
}

func (in *Input) wheel(dx, dy int) {
	in.mu.Lock()
	defer in.mu.Unlock()
	turn := func(n int, neg, pos byte) {
		b := pos
		if n < 0 {
			n, b = -n, neg
		}
		for i := 0; i < min(n, 20); i++ {
			in.fake(xproto.ButtonPress, b, 0, 0)
			in.fake(xproto.ButtonRelease, b, 0, 0)
		}
	}
	turn(dy, 4, 5)
	turn(dx, 6, 7)
}

// releaseAll은 다른 화면으로 넘어갈 때 누르고 있던 키와 버튼을 놓는다.
func (in *Input) releaseAll() {
	in.mu.Lock()
	defer in.mu.Unlock()
	for k := range in.held {
		in.release(k)
	}
	for b := range in.btns {
		in.fake(xproto.ButtonRelease, b, 0, 0)
	}
	clear(in.held)
	clear(in.btns)
}

func (in *Input) press(code byte)   { in.fake(xproto.KeyPress, code, 0, 0) }
func (in *Input) release(code byte) { in.fake(xproto.KeyRelease, code, 0, 0) }

func (in *Input) key(code byte, down bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.typed = time.Now()
	if down {
		if in.held[code] > 0 { // 키 반복
			in.release(code)
		}
		in.held[code] = 1
		in.press(code)
	} else {
		delete(in.held, code)
		in.release(code)
	}
}

// text는 현재 배열과 상관없이 어떤 글자든 입력한다.
func (in *Input) text(s string) {
	if in.sc.wine && in.sc.ime.ready() { // Wine은 키 배치를 바꿔 가며 넣는 글자를 놓친다
		for i, line := range strings.Split(s, "\n") {
			if i > 0 {
				in.key(keycodes["Enter"], true)
				in.key(keycodes["Enter"], false)
			}
			if line != "" {
				in.commit(line)
			}
		}
		return
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	shiftHeld := in.held[keyShift] > 0
	for _, r := range s {
		var ref keyRef
		switch {
		case r == '\n' || r == '\r':
			ref = keyRef{code: keycodes["Enter"]}
		case r == '\t':
			ref = keyRef{code: keycodes["Tab"]}
		case r < 0x20:
			continue
		default:
			sym := xproto.Keysym(r)
			if r > 0xff {
				sym = xproto.Keysym(0x01000000 | uint32(r))
			}
			var ok bool
			if ref, ok = in.syms[sym]; !ok {
				if len(in.spare) == 0 {
					continue
				}
				ref = keyRef{code: in.assign(sym)}
			}
		}
		if ref.shift != shiftHeld {
			if ref.shift {
				in.press(keyShift)
			} else {
				in.release(keyShift)
			}
		}
		in.press(ref.code)
		in.release(ref.code)
		if ref.shift != shiftHeld {
			if ref.shift {
				in.release(keyShift)
			} else {
				in.press(keyShift)
			}
		}
	}
	in.x.Sync()
}

func (in *Input) assign(sym xproto.Keysym) byte {
	if c, ok := in.used[sym]; ok {
		return c
	}
	c := in.spare[in.next%len(in.spare)]
	in.next++
	if old, ok := in.owner[c]; ok {
		delete(in.used, old)
		// 앞서 보낸 글자를 Chrome이 처리하기 전에 키를 재사용하면 글자가 바뀐다.
		in.x.Sync()
		time.Sleep(25 * time.Millisecond)
	}
	in.used[sym], in.owner[c] = c, sym
	row := make([]xproto.Keysym, in.per)
	row[0] = sym
	if in.per > 1 {
		row[1] = sym
	}
	xproto.ChangeKeyboardMapping(in.x, 1, xproto.Keycode(c), byte(in.per), row)
	in.x.Sync()
	time.Sleep(4 * time.Millisecond)
	return c
}

// compose는 조합 중인 글자를 원격 입력창에 보여 주고, commit은 완성된 글자를 넣는다.
func (in *Input) compose(s string) {
	in.flush()
	in.sc.ime.send('p', s)
}

func (in *Input) commit(s string) {
	in.flush()
	if !in.sc.ime.send('c', s) {
		in.text(s)
	}
}

// flush는 앞서 보낸 키가 프로그램에 도착하게 한다.
func (in *Input) flush() {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.x.Sync()
	if in.sc.wine { // 키는 화면을 거쳐, 글자는 도우미를 거쳐 들어가므로 순서가 바뀌지 않게 잠깐 기다린다
		time.Sleep(time.Until(in.typed.Add(30 * time.Millisecond)))
	}
}

func (in *Input) paste(s string) {
	if s != "" && !(in.sc.wine && in.sc.ime.clip(s)) {
		cmd := in.sc.cmd("xclip", "-selection", "clipboard", "-in")
		cmd.Stdin = bytes.NewReader([]byte(s))
		if err := cmd.Run(); err != nil {
			log.Printf(tr("클립보드 설정 실패: %v", "Could not set the clipboard: %v"), err)
			return
		}
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	ctrl := in.held[keyCtrl] > 0
	if !ctrl {
		in.press(keyCtrl)
	}
	in.press(keyV)
	in.release(keyV)
	if !ctrl {
		in.release(keyCtrl)
	}
}

func readClipboard(sc *Screen) string {
	cmd := sc.cmd("timeout", "2", "xclip", "-selection", "clipboard", "-out", "-target", "UTF8_STRING")
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(out, 1<<20))
	io.Copy(io.Discard, out)
	if cmd.Wait() != nil {
		return ""
	}
	return string(b)
}

// watchX는 커서 모양, 클립보드, 화면 내용이 바뀔 때마다 알려 준다.
func watchX(sc *Screen, onCursor func(cursorMsg), onClipboard func(string), onDraw func(time.Time), onFullscreen, onWindows func(bool)) error {
	x, err := xgb.NewConnDisplay(sc.display)
	if err != nil {
		return err
	}
	if err := xfixes.Init(x); err != nil {
		return err
	}
	if _, err := xfixes.QueryVersion(x, 5, 0).Reply(); err != nil {
		return err
	}
	root := xproto.Setup(x).DefaultScreen(x).Root
	atom, err := xproto.InternAtom(x, false, 9, "CLIPBOARD").Reply()
	if err != nil {
		return err
	}
	xfixes.SelectCursorInput(x, root, xfixes.CursorNotifyMaskDisplayCursor)
	xfixes.SelectSelectionInput(x, root, atom.Atom, xfixes.SelectionEventMaskSetSelectionOwner)
	if err := damage.Init(x); err != nil {
		return err
	}
	if _, err := damage.QueryVersion(x, 1, 1).Reply(); err != nil {
		return err
	}
	dmg, err := damage.NewDamageId(x)
	if err != nil {
		return err
	}
	if err := damage.CreateChecked(x, dmg, xproto.Drawable(root), damage.ReportLevelNonEmpty).Check(); err != nil {
		return err
	}
	go watchWindows(x, root, onFullscreen, onWindows)
	go func() {
		for {
			ev, err := x.WaitForEvent()
			if ev == nil && err == nil {
				return
			}
			switch ev.(type) {
			case damage.NotifyEvent:
				damage.Subtract(x, dmg, 0, 0) // 비워야 다음 변화를 알려 준다
				onDraw(time.Now())
			case xfixes.CursorNotifyEvent:
				if c, err := xfixes.GetCursorImage(x).Reply(); err == nil {
					onCursor(encodeCursor(c))
				}
			case xfixes.SelectionNotifyEvent:
				go func() {
					if s := readClipboard(sc); s != "" {
						onClipboard(s)
					}
				}()
			}
		}
	}()
	return nil
}

// watchWindows는 맨 앞 창이 전체 화면인지, 보이는 창이 있는지 지켜본다.
func watchWindows(x *xgb.Conn, root xproto.Window, onFull, onVisible func(bool)) {
	atom := func(name string) xproto.Atom {
		r, err := xproto.InternAtom(x, false, uint16(len(name)), name).Reply()
		if err != nil {
			return 0
		}
		return r.Atom
	}
	active, state, full := atom("_NET_ACTIVE_WINDOW"), atom("_NET_WM_STATE"), atom("_NET_WM_STATE_FULLSCREEN")
	clients, hidden := atom("_NET_CLIENT_LIST"), atom("_NET_WM_STATE_HIDDEN")
	list := func(w xproto.Window, prop xproto.Atom) (out []uint32) {
		r, err := xproto.GetProperty(x, false, w, prop, xproto.GetPropertyTypeAny, 0, 32).Reply()
		if err != nil || r.Format != 32 {
			return nil
		}
		for v := r.Value; len(v) >= 4; v = v[4:] {
			out = append(out, xgb.Get32(v))
		}
		return out
	}
	was, seen := false, false
	for range time.Tick(200 * time.Millisecond) {
		visible := slices.ContainsFunc(list(root, clients), func(w uint32) bool {
			return !slices.Contains(list(xproto.Window(w), state), uint32(hidden))
		})
		if visible != seen {
			seen = visible
			onVisible(visible)
		}
		w := list(root, active)
		if len(w) == 0 || w[0] == 0 {
			continue
		}
		if now := slices.Contains(list(xproto.Window(w[0]), state), uint32(full)); now != was {
			was = now
			onFull(now)
		}
	}
}

// restoreWindows는 최소화한 창을 모두 되돌리고 창의 수를 돌려준다.
func (sc *Screen) restoreWindows() int {
	x, err := xgb.NewConnDisplay(sc.display)
	if err != nil {
		return 0
	}
	defer x.Close()
	root := xproto.Setup(x).DefaultScreen(x).Root
	atom := func(name string) xproto.Atom {
		if r, err := xproto.InternAtom(x, false, uint16(len(name)), name).Reply(); err == nil {
			return r.Atom
		}
		return 0
	}
	list := func(w xproto.Window, prop xproto.Atom) (out []uint32) {
		if r, err := xproto.GetProperty(x, false, w, prop, xproto.GetPropertyTypeAny, 0, 256).Reply(); err == nil && r.Format == 32 {
			for v := r.Value; len(v) >= 4; v = v[4:] {
				out = append(out, xgb.Get32(v))
			}
		}
		return out
	}
	active, state, hidden := atom("_NET_ACTIVE_WINDOW"), atom("_NET_WM_STATE"), uint32(atom("_NET_WM_STATE_HIDDEN"))
	all := list(root, atom("_NET_CLIENT_LIST"))
	for _, w := range all {
		if slices.Contains(list(xproto.Window(w), state), hidden) {
			ev := xproto.ClientMessageEvent{Format: 32, Window: xproto.Window(w), Type: active, Data: xproto.ClientMessageDataUnionData32New([]uint32{2, 0, 0, 0, 0})}
			xproto.SendEventChecked(x, false, root, xproto.EventMaskSubstructureRedirect|xproto.EventMaskSubstructureNotify, string(ev.Bytes())).Check()
		}
	}
	return len(all)
}

// keepInside는 새로 뜬 창이나, 화면이 작아져 밖으로 나간 창을 화면 안으로 옮긴다. 사용자가 직접
// 옮긴 창은 건드리지 않는다. 창이 화면을 채우지 않는 앱에서만 쓴다.
func (sc *Screen) keepInside() error {
	x, err := xgb.NewConnDisplay(sc.display)
	if err != nil {
		return err
	}
	root := xproto.Setup(x).DefaultScreen(x).Root
	name := "_NET_CLIENT_LIST"
	list, err := xproto.InternAtom(x, false, uint16(len(name)), name).Reply()
	if err != nil {
		x.Close()
		return err
	}
	go func() {
		defer x.Close()
		known, w, h := map[xproto.Window]bool{}, 0, 0
		for range time.Tick(250 * time.Millisecond) {
			full, err := xproto.GetGeometry(x, xproto.Drawable(root)).Reply()
			if err != nil {
				return // 가상 화면이 끝났다
			}
			resized := int(full.Width) != w || int(full.Height) != h
			w, h = int(full.Width), int(full.Height)
			r, err := xproto.GetProperty(x, false, root, list.Atom, xproto.GetPropertyTypeAny, 0, 256).Reply()
			if err != nil {
				return
			}
			now := map[xproto.Window]bool{}
			for v := r.Value; len(v) >= 4; v = v[4:] {
				win := xproto.Window(xgb.Get32(v))
				now[win] = true
				if known[win] && !resized {
					continue
				}
				g, err := xproto.GetGeometry(x, xproto.Drawable(win)).Reply()
				if err != nil {
					continue
				}
				at, err := xproto.TranslateCoordinates(x, win, root, 0, 0).Reply()
				if err != nil {
					continue
				}
				left, top := inside(int(at.DstX), int(g.Width), w), inside(int(at.DstY), int(g.Height), h)
				if left != int(at.DstX) || top != int(at.DstY) {
					xproto.ConfigureWindow(x, win, xproto.ConfigWindowX|xproto.ConfigWindowY, []uint32{uint32(left), uint32(top)})
				}
			}
			known = now
		}
	}()
	return nil
}

// inside는 창의 한쪽 위치를 화면 안으로 맞춘다. 창이 더 크면 제목 표시줄이 있는 앞쪽을 보인다.
func inside(at, size, screen int) int { return max(0, min(at, screen-size)) }

type cursorMsg struct {
	T   string `json:"t"`
	Img string `json:"img"`
	X   int    `json:"x"`
	Y   int    `json:"y"`
}

func encodeCursor(c *xfixes.GetCursorImageReply) cursorMsg {
	w, h := int(c.Width), int(c.Height)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	visible := false
	for i := 0; i < w*h && i < len(c.CursorImage); i++ {
		p := c.CursorImage[i]
		visible = visible || p>>24 != 0
		img.SetRGBA(i%w, i/w, color.RGBA{byte(p >> 16), byte(p >> 8), byte(p), byte(p >> 24)})
	}
	if !visible {
		return cursorMsg{T: "cursor"}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return cursorMsg{"cursor", base64.StdEncoding.EncodeToString(b.Bytes()), int(c.Xhot), int(c.Yhot)}
}
