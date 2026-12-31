package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	maxFails   = 5              // 이만큼 틀리면 관리자가 풀어 줄 때까지 막는다
	failMemory = 24 * time.Hour // 막히기 전의 실패는 이 시간이 지나면 잊는다
	maxTracked = 20000
)

type failure struct {
	Count   int       `json:"count"`
	Last    time.Time `json:"last"`
	Blocked bool      `json:"blocked,omitempty"`
}

// ipKey는 차단 단위다. IPv6는 한 사람이 주소를 얼마든지 바꿀 수 있어 /64로 묶는다.
func ipKey(s string) string {
	ip := net.ParseIP(s)
	if ip == nil {
		return "unknown"
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// loadFails는 다시 시작해도 차단이 풀리지 않게 저장해 둔 목록을 읽는다.
func (a *Auth) loadFails() {
	b, err := os.ReadFile(a.failFile)
	if err != nil {
		return
	}
	if err := json.Unmarshal(b, &a.fails); err != nil || a.fails == nil {
		log.Printf(tr("차단 목록을 읽지 못해 새로 시작합니다: %v", "Could not read the block list, starting a new one: %v"), err)
		a.fails = map[string]*failure{}
	}
}

// forget과 save는 a.mu를 잡고 부른다.
func (a *Auth) forget() {
	for k, f := range a.fails {
		if !f.Blocked && time.Since(f.Last) > failMemory {
			delete(a.fails, k)
		}
	}
}

func (a *Auth) save() {
	if a.failFile == "" {
		return
	}
	b, _ := json.Marshal(a.fails)
	tmp := a.failFile + ".tmp"
	err := os.MkdirAll(filepath.Dir(a.failFile), 0o700)
	if err == nil {
		err = os.WriteFile(tmp, b, 0o600)
	}
	if err == nil {
		err = os.Rename(tmp, a.failFile)
	}
	if err != nil {
		log.Printf(tr("차단 목록을 저장하지 못했습니다: %v", "Could not save the block list: %v"), err)
	}
}

// fail은 틀린 로그인을 세고, 남은 기회를 돌려준다. a.mu를 잡고 부른다.
func (a *Auth) fail(key string) int {
	f := a.fails[key]
	if f == nil || (!f.Blocked && time.Since(f.Last) > failMemory) {
		if len(a.fails) >= maxTracked {
			a.forget()
		}
		f = &failure{}
		a.fails[key] = f
	}
	f.Count++
	f.Last = time.Now()
	f.Blocked = f.Count >= maxFails
	a.save()
	return max(maxFails-f.Count, 0)
}

func (a *Auth) blockedList(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var lines []string
	for k, f := range a.fails {
		if f.Blocked {
			lines = append(lines, fmt.Sprintf("%s  %s", f.Last.Format("2006-01-02 15:04:05"), k))
		}
	}
	sort.Strings(lines)
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
}

func (a *Auth) unblock(w http.ResponseWriter, r *http.Request) {
	who := r.URL.Query().Get("ip")
	a.mu.Lock()
	defer a.mu.Unlock()
	var freed []string
	for k, f := range a.fails {
		if who == "all" && f.Blocked || who != "all" && (k == who || k == ipKey(who)) {
			freed = append(freed, k)
			delete(a.fails, k)
		}
	}
	if len(freed) == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	a.save()
	sort.Strings(freed)
	for _, k := range freed {
		log.Printf(tr("차단 해제 (%s)", "Unblocked (%s)"), k)
		fmt.Fprintln(w, k)
	}
}

// 관리 명령은 컨테이너 안의 서버 사용자만 접속할 수 있는 소켓으로 받는다.
func adminSocket() string {
	return filepath.Join(env("XDG_RUNTIME_DIR", "/tmp/runtime-app"), "admin.sock")
}

// adminStatus는 서버의 관리 명령이 읽기 쉽게 한 줄에 한 값씩 알려 준다.
func (s *Server) adminStatus(w http.ResponseWriter, _ *http.Request) {
	enc := s.stream.enc.Load()
	draw, _ := s.desktop.drawInfo()
	s.auth.mu.Lock()
	blocked := 0
	for _, f := range s.auth.fails {
		if f.Blocked {
			blocked++
		}
	}
	s.auth.mu.Unlock()
	fmt.Fprintf(w, "encoder=%s\nencoder_gpu=%s\ndraw_gpu=%s\nblocked=%d\n", enc.Name, enc.maker(), draw, blocked)
}

func (s *Server) serveAdmin() {
	ln, err := listenUnix(adminSocket())
	if err != nil {
		log.Printf(tr("관리 명령을 받을 수 없습니다: %v", "Could not accept admin commands: %v"), err)
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /blocked", s.auth.blockedList)
	mux.HandleFunc("GET /status", s.adminStatus)
	mux.HandleFunc("POST /unblock", s.auth.unblock)
	log.Printf(tr("관리 명령 오류: %v", "Admin command error: %v"), http.Serve(ln, mux))
}

func runAdmin(args []string) int {
	c := http.Client{Timeout: 5 * time.Second, Transport: unixTransport(adminSocket())}
	var r *http.Response
	var err error
	if args[0] != "unblock" {
		r, err = c.Get("http://admin/" + args[0])
	} else if len(args) > 1 {
		r, err = c.Post("http://admin/unblock?ip="+url.QueryEscape(args[1]), "", nil)
	} else {
		fmt.Fprintln(os.Stderr, tr("해제할 주소를 적으세요 (모두: all)", "Give the address to unblock (or: all)"))
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, tr("서버에 연결할 수 없습니다:", "Could not reach the server:"), err)
		return 1
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	if args[0] == "unblock" && r.StatusCode == http.StatusNotFound {
		fmt.Fprintln(os.Stderr, tr("차단된 주소가 아닙니다.", "This address is not blocked."))
		return 1
	}
	if r.StatusCode != 200 {
		fmt.Fprintln(os.Stderr, r.Status)
		return 1
	}
	if args[0] == "unblock" {
		for _, k := range strings.Fields(string(b)) {
			fmt.Printf(tr("차단을 해제했습니다: %s\n", "Unblocked: %s\n"), k)
		}
		return 0
	}
	os.Stdout.Write(b)
	return 0
}
