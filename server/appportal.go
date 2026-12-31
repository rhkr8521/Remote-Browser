package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Claude는 파일을 고를 때 자기 세션의 데스크톱 포털에 부탁하고, 포털은 이 프로그램에 창을 띄우라고 한다.
// 창 대신 서버에 물어 사용자의 브라우저에서 고르게 한다. 폴더는 서버에 있는 작업 폴더를 고르는 것이므로
// 원래 창(GTK)에 그대로 넘긴다. 앱 사용자로, 앱의 세션 안에서 돈다.
const (
	implName    = "org.freedesktop.impl.portal.desktop.remotebrowser"
	implGTK     = "org.freedesktop.impl.portal.desktop.gtk"
	implChooser = "org.freedesktop.impl.portal.FileChooser"
	implRequest = "org.freedesktop.impl.portal.Request"
)

type options = map[string]dbus.Variant

type appPortal struct {
	conn *dbus.Conn
	sock string // 비어 있으면 모두 원래 창으로 넘긴다
}

func runAppPortal(a *appDef) error {
	if a == nil {
		return fmt.Errorf("APP_ID")
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	p := &appPortal{conn: conn}
	if env("RB_FILES", "") != "" {
		p.sock = a.filesSocket()
	}
	conn.Export(p, portalPath, implChooser)
	if r, err := conn.RequestName(implName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("name reply %d: %v", r, err)
	}
	<-conn.Context().Done()
	return nil
}

// closer는 앱이 창을 더 기다리지 않을 때 불린다.
type closer func()

func (c closer) Close() *dbus.Error { c(); return nil }

func (p *appPortal) gtk(method string, handle dbus.ObjectPath, args ...any) (uint32, options, *dbus.Error) {
	o := p.conn.Object(implGTK, portalPath)
	p.conn.Export(closer(func() { p.conn.Object(implGTK, handle).Go(implRequest+".Close", dbus.FlagNoReplyExpected, nil) }), handle, implRequest)
	defer p.conn.Export(nil, handle, implRequest)
	var code uint32
	res := options{}
	if err := o.Call(implChooser+"."+method, 0, append([]any{handle}, args...)...).Store(&code, &res); err != nil {
		return 2, options{}, nil
	}
	return code, res, nil
}

// ask는 서버에 한 줄을 보내고 답을 기다린다. 서버에 닿지 않으면 원래 창에서 고르게 한다.
func (p *appPortal) ask(handle dbus.ObjectPath, line string) (paths []string, here bool) {
	if p.sock == "" {
		return nil, true
	}
	c, err := net.DialTimeout("unix", p.sock, 3*time.Second)
	if err != nil {
		return nil, true
	}
	defer c.Close()
	p.conn.Export(closer(func() { c.Close() }), handle, implRequest) // 연결을 끊으면 서버가 취소한다
	defer p.conn.Export(nil, handle, implRequest)
	io.WriteString(c, line+"\n")
	s, err := bufio.NewReader(c).ReadString('\n')
	q := strings.Split(strings.TrimSuffix(s, "\n"), "\t")
	if err != nil || q[0] == "none" {
		return nil, false
	}
	return q[1:], q[0] != "ok"
}

func chosen(paths []string, o options) (uint32, options, *dbus.Error) {
	if len(paths) == 0 {
		return 1, options{}, nil
	}
	uris := []string{}
	for _, f := range paths {
		uris = append(uris, fileURI(f))
	}
	res := options{"uris": dbus.MakeVariant(uris), "writable": dbus.MakeVariant(true)}
	if f, ok := o["current_filter"]; ok {
		res["current_filter"] = f
	}
	return 0, res, nil
}

func (p *appPortal) OpenFile(handle dbus.ObjectPath, app, parent, title string, o options) (uint32, options, *dbus.Error) {
	if !option[bool](o, "directory") {
		many := "0"
		if option[bool](o, "multiple") {
			many = "1"
		}
		paths, here := p.ask(handle, "open\t"+many+"\t"+strings.Join(acceptList(option[[]portalFilter](o, "filters")), ","))
		if !here {
			return chosen(paths, o)
		}
	}
	return p.gtk("OpenFile", handle, app, parent, title, o)
}

func (p *appPortal) SaveFile(handle dbus.ObjectPath, app, parent, title string, o options) (uint32, options, *dbus.Error) {
	name := option[string](o, "current_name")
	if f := strings.TrimRight(string(option[[]byte](o, "current_file")), "\x00"); name == "" && f != "" {
		name = filepath.Base(f)
	}
	paths, here := p.ask(handle, "save\t"+badName.ReplaceAllString(name, "_"))
	if !here {
		return chosen(paths, o)
	}
	return p.gtk("SaveFile", handle, app, parent, title, o)
}

func (p *appPortal) SaveFiles(handle dbus.ObjectPath, app, parent, title string, o options) (uint32, options, *dbus.Error) {
	return p.gtk("SaveFiles", handle, app, parent, title, o)
}
