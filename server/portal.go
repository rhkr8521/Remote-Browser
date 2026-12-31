package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// Chrome은 파일을 고를 때 D-Bus의 데스크톱 포털에 창을 부탁한다. 서버가 그 포털이 되어
// 창 대신 사용자의 브라우저에 묻는다. 이 버스에는 Chrome과 서버만 붙는다.
const (
	portalPath    = "/org/freedesktop/portal/desktop"
	portalChooser = "org.freedesktop.portal.FileChooser"
	portalRequest = "org.freedesktop.portal.Request"
)

type portal struct {
	files *Files
	conn  *dbus.Conn
	mu    sync.Mutex
	open  map[dbus.ObjectPath]*pick
}

type portalFilter struct {
	Name  string
	Rules []struct {
		Kind    uint32 // 0: 이름 모양, 1: MIME
		Pattern string
	}
}

type portalProps struct{}

func (portalProps) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	if iface == portalChooser && name == "version" {
		return dbus.MakeVariant(uint32(4)), nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", nil)
}

func (portalProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	out := map[string]dbus.Variant{}
	if iface == portalChooser {
		out["version"] = dbus.MakeVariant(uint32(4))
	}
	return out, nil
}

// startPortal은 Chrome보다 먼저 불러야 한다.
func startPortal(d *Desktop, f *Files) error {
	addr := "unix:path=" + filepath.Join(env("XDG_RUNTIME_DIR", "/tmp"), "files.bus")
	os.Remove(strings.TrimPrefix(addr, "unix:path="))
	d.keep(d.screen, "D-Bus", "dbus-daemon", "--config-file=/etc/remote-browser/dbus.conf", "--nofork", "--address="+addr)
	p := &portal{files: f}
	var err error
	for i := 0; i < 50; i++ {
		if err = p.connect(addr); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	os.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	go func() {
		for {
			<-p.conn.Context().Done()
			for p.connect(addr) != nil {
				time.Sleep(time.Second)
			}
		}
	}()
	return nil
}

func (p *portal) connect(addr string) error {
	conn, err := dbus.Connect(addr)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.conn, p.open = conn, map[dbus.ObjectPath]*pick{}
	p.mu.Unlock()
	conn.Export(p, portalPath, portalChooser)
	conn.Export(portalProps{}, portalPath, "org.freedesktop.DBus.Properties")
	r, err := conn.RequestName("org.freedesktop.portal.Desktop", dbus.NameFlagDoNotQueue)
	if err == nil && r != dbus.RequestNameReplyPrimaryOwner {
		err = fmt.Errorf("name reply %d", r)
	}
	if err != nil {
		conn.Close()
	}
	return err
}

func option[T any](o map[string]dbus.Variant, key string) (v T) {
	if x, ok := o[key]; ok {
		x.Store(&v)
	}
	return v
}

var tokenOK = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func requestPath(sender dbus.Sender, o map[string]dbus.Variant) dbus.ObjectPath {
	token := option[string](o, "handle_token")
	if !tokenOK.MatchString(token) {
		token = "t" + newID()
	}
	who := strings.ReplaceAll(strings.TrimPrefix(string(sender), ":"), ".", "_")
	return dbus.ObjectPath(portalPath + "/request/" + who + "/" + token)
}

// respond는 메서드의 답(요청 경로)이 먼저 간 뒤에 결과를 보낸다.
func (p *portal) respond(conn *dbus.Conn, req dbus.ObjectPath, paths []string, extra map[string]dbus.Variant) {
	code, res := uint32(1), map[string]dbus.Variant{}
	if len(paths) > 0 {
		uris := []string{}
		for _, f := range paths {
			uris = append(uris, fileURI(f))
		}
		code = 0
		res["uris"] = dbus.MakeVariant(uris)
		for k, v := range extra {
			res[k] = v
		}
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		conn.Emit(req, portalRequest+".Response", code, res)
		p.mu.Lock()
		delete(p.open, req)
		p.mu.Unlock()
		conn.Export(nil, req, portalRequest)
	}()
}

type portalReq struct {
	p   *portal
	req dbus.ObjectPath
}

// Close는 Chrome이 탭을 닫는 등으로 더 기다리지 않을 때 온다.
func (r portalReq) Close() *dbus.Error {
	r.p.mu.Lock()
	k := r.p.open[r.req]
	r.p.mu.Unlock()
	if k != nil {
		go r.p.files.cancel(k)
	}
	return nil
}

func (p *portal) OpenFile(sender dbus.Sender, _, _ string, o map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	req := requestPath(sender, o)
	p.mu.Lock()
	conn := p.conn
	p.mu.Unlock()
	conn.Export(portalReq{p, req}, req, portalRequest)
	k := p.files.ask(option[bool](o, "multiple"), option[bool](o, "directory"), acceptList(option[[]portalFilter](o, "filters")),
		func(paths []string) { p.respond(conn, req, paths, nil) })
	if k != nil {
		p.mu.Lock()
		p.open[req] = k
		p.mu.Unlock()
	}
	return req, nil
}

// SaveFile은 묻지 않고 다운로드 폴더에 저장하게 한다. 저장이 끝나면 사용자의 브라우저로 간다.
func (p *portal) SaveFile(sender dbus.Sender, _, _ string, o map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	req := requestPath(sender, o)
	name, extra := option[string](o, "current_name"), map[string]dbus.Variant{}
	// 웹페이지는 그림까지 파일 하나에 담는 형식으로 저장한다. 기본값은 폴더를 따로 만든다.
	for _, f := range option[[]portalFilter](o, "filters") {
		for _, r := range f.Rules {
			if strings.EqualFold(r.Pattern, "*.mhtml") {
				name = strings.TrimSuffix(name, filepath.Ext(name)) + ".mhtml"
				extra["current_filter"] = dbus.MakeVariant(f)
			}
		}
	}
	p.mu.Lock()
	conn := p.conn
	p.mu.Unlock()
	p.respond(conn, req, []string{p.files.saveName(name)}, extra)
	return req, nil
}

var bracket = regexp.MustCompile(`\[(.)(.)\]`)

// acceptList는 Chrome의 첫 번째 필터를 <input accept>에 넣을 값으로 바꾼다.
func acceptList(filters []portalFilter) []string {
	if len(filters) == 0 {
		return nil
	}
	var out []string
	for _, r := range filters[0].Rules {
		v := bracket.ReplaceAllString(r.Pattern, "$1") // *.[pP][nN][gG]
		if r.Kind == 0 {
			v = strings.TrimPrefix(v, "*")
			if !strings.HasPrefix(v, ".") || strings.ContainsAny(v, "*?[") {
				return nil // 모든 파일
			}
		}
		out = append(out, strings.ToLower(v))
	}
	return out
}
