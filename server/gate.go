package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 문지기(gate)는 밖에서 오는 연결을 모두 받아 로그인을 확인하고, 그 계정의 프로세스(worker)로
// 넘긴다. 비밀번호와 2단계 인증 키는 문지기만 읽을 수 있고, Chrome은 다른 사용자로 돌아 볼 수 없다.
type Gate struct {
	cfg    *Config
	auth   *Auth
	users  *Users
	relay  *Relay
	media  *switchboard
	notify io.Writer // 계정이 바뀌었다고 감독(supervisor)에게 알린다. 없으면 계정을 추가할 수 없다

	mu    sync.Mutex
	links map[int]*backend
	conns map[string]map[*http.Request]context.CancelFunc // 로그인마다 열려 있는 화면 연결
}

type backend struct {
	proxy *httputil.ReverseProxy
	http  *http.Client
	link  *link
}

const (
	headSession = "X-Rb-Session" // 같은 로그인인지 구분하는 값. 로그인 쿠키 자체는 넘기지 않는다
	headRelay   = "X-Rb-Relay"
	headWho     = "X-Rb-Who" // 기록에 남길 접속자
)

func runDir() string {
	if os.Getuid() == 0 || os.Getenv("RB_RUN") != "" {
		return env("RB_RUN", "/run/rb")
	}
	return filepath.Join(env("XDG_RUNTIME_DIR", "/tmp"), "rb")
}

func workerDir(uid int) string { return filepath.Join(runDir(), strconv.Itoa(uid)) }

func newBackend(uid int, sb *switchboard) *backend {
	tr := unixTransport(filepath.Join(workerDir(uid), "http.sock"))
	tr.DisableCompression = true
	b := &backend{http: &http.Client{Transport: tr, Timeout: 4 * time.Second}}
	b.proxy = &httputil.ReverseProxy{
		Transport: tr,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host = "http", "worker"
			p.Out.Host = p.In.Host // worker가 다른 사이트에서 온 연결인지 확인할 때 쓴다
			p.Out.Header.Del("Cookie")
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if !errors.Is(err, context.Canceled) {
				reply(w, 503, map[string]any{"error": "starting"})
			}
		},
		ErrorLog: log.New(quiet{}, "", 0),
	}
	if sb != nil {
		b.link = sb.connect(workerDir(uid))
	}
	return b
}

func (g *Gate) backend(uid int) *backend {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.links[uid] == nil {
		g.links[uid] = newBackend(uid, g.media)
	}
	return g.links[uid]
}

func (g *Gate) forgetBackend(uid int) {
	g.mu.Lock()
	b := g.links[uid]
	delete(g.links, uid)
	g.mu.Unlock()
	if b != nil && b.link != nil {
		b.link.close()
	}
}

func runGate() {
	cfg := loadConfig(true)
	tlsCfg, err := loadTLS(cfg)
	if err != nil {
		log.Fatalf(tr("TLS 인증서 오류: %v", "TLS certificate error: %v"), err)
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", cfg.Port))
	if err != nil {
		log.Fatal(err)
	}
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{Port: cfg.Port})
	if err != nil {
		log.Fatal(err)
	}
	udp.SetWriteBuffer(4 << 20)
	udp.SetReadBuffer(1 << 20)
	users, err := newUsers(cfg, usersPath(cfg.DataDir))
	if err != nil { // 읽지 못한 채로 열면 2단계 인증이 꺼진 것과 같다
		log.Fatalf(tr("계정 정보를 읽지 못했습니다: %v", "Could not read the accounts: %v"), err)
	}
	g := &Gate{cfg: cfg, users: users, auth: newAuth(cfg, users), relay: newRelay(cfg), media: newSwitchboard(udp),
		links: map[int]*backend{}, conns: map[string]map[*http.Request]context.CancelFunc{}}
	if fd := envInt("RB_NOTIFY", 0, 0, 100); fd > 0 {
		g.notify = os.NewFile(uintptr(fd), "notify")
	}
	g.auth.onEnd = g.kick
	g.auth.failFile = filepath.Join(cfg.DataDir, "auth", "fails.json")
	g.auth.loadFails()
	if g.relay != nil {
		go g.relay.get() // 미리 받아 두면 첫 접속이 빠르고, 키가 틀렸으면 로그로 바로 알 수 있다
	}
	for i, a := range users.list() {
		g.backend(a.UID)
		if i > 0 && a.Name == strings.ToLower(users.owner()) {
			log.Printf(tr("경고: LOGIN_USER와 이름이 같은 계정(%s)은 로그인할 수 없습니다.", "Warning: the account %s cannot log in because LOGIN_USER is the same name."), a.Name)
		}
	}
	go g.media.run()
	web, media := splitListener(ln, tlsCfg)
	go g.media.serveTCP(media)
	go g.serveAdmin()
	if !cfg.Auth {
		log.Print(tr("경고: 로그인이 꺼져 있습니다. 주소를 아는 누구나 이 브라우저를 쓸 수 있습니다.", "Warning: login is off. Anyone who knows the address can use this browser."))
	}
	srv := &http.Server{Handler: g.routes(), ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(quiet{}, "", 0)}
	log.Fatal(srv.Serve(web))
}

// 자체 서명 인증서 때문에 생기는 TLS 핸드셰이크 로그는 버린다.
type quiet struct{}

func (quiet) Write(b []byte) (int, error) { return len(b), nil }

// webPage는 첫 화면과 화면 파일의 버전을 돌려준다. 내용이 바뀌면 파일 주소도 바뀌게 해서,
// 업데이트한 뒤 어딘가에 남아 있던 옛 파일이 새 화면과 섞이지 않게 한다.
var webPage = sync.OnceValues(func() (page []byte, version string) {
	page, err := webFiles.ReadFile("web/index.html")
	must(err)
	sum := sha256.New()
	for _, f := range []string{"app.js", "style.css"} {
		b, err := webFiles.ReadFile("web/" + f)
		must(err)
		sum.Write(b)
	}
	version = hex.EncodeToString(sum.Sum(nil))[:12]
	for _, f := range []string{"app.js", "style.css"} {
		page = bytes.Replace(page, []byte(`"`+f+`"`), []byte(`"`+f+"?v="+version+`"`), 1)
	}
	return page, version
})

func (g *Gate) routes() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFiles, "web")
	page, _ := webPage()
	mux.Handle("GET /", http.FileServerFS(static))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /healthz", g.healthz)
	mux.HandleFunc("GET /api/status", g.auth.status)
	mux.HandleFunc("POST /api/login", g.auth.login)
	mux.HandleFunc("POST /api/logout", g.auth.logout)
	mux.HandleFunc("GET /ws", g.serveWS)
	for _, p := range []string{"GET /api/apps", "POST /api/apps/{id}/{action}", "GET /api/files/{id}", "DELETE /api/files/{id}", "PUT /api/uploads/{id}", "POST /api/uploads/{id}"} {
		mux.HandleFunc(p, g.forward)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.cfg.ForceHTTPS && !isHTTPS(r, g.cfg) && r.URL.Path != "/healthz" {
			http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; media-src 'self' blob:; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		h.Set("CDN-Cache-Control", "no-store") // Cloudflare 같은 중간 서버가 옛 파일을 남겨 두지 않게 한다
		mux.ServeHTTP(w, r)
	})
}

// healthz는 기본 계정의 화면까지 준비됐을 때만 정상이라고 답한다.
func (g *Gate) healthz(w http.ResponseWriter, _ *http.Request) {
	r, err := g.backend(ownerUID).http.Get("http://worker/healthz")
	if err != nil {
		http.Error(w, "starting", http.StatusServiceUnavailable)
		return
	}
	r.Body.Close()
	w.Write([]byte("ok"))
}

// prepare는 로그인을 확인하고 worker에 넘길 요청을 만든다. 로그인하지 않았으면 nil이다.
func (g *Gate) prepare(r *http.Request) (*http.Request, int) {
	uid, ok := g.auth.who(r)
	if !ok {
		return nil, 0
	}
	out := r.Clone(r.Context())
	for k := range out.Header { // 밖에서 넣은 값을 worker가 믿지 않게 한다
		if strings.HasPrefix(k, "X-Rb-") {
			delete(out.Header, k)
		}
	}
	sum := sha256.Sum256([]byte(g.auth.token(r)))
	out.Header.Set(headSession, hex.EncodeToString(sum[:16]))
	out.Header.Set(headWho, g.auth.label(g.auth.clientIP(r), uid))
	return out, uid
}

func (g *Gate) forward(w http.ResponseWriter, r *http.Request) {
	out, uid := g.prepare(r)
	switch {
	case out == nil:
		reply(w, 401, map[string]any{"error": "login"})
	case r.Method == "POST" && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json"): // 다른 사이트의 폼을 막는다
		reply(w, 415, map[string]any{"error": "json"})
	default:
		g.backend(uid).proxy.ServeHTTP(w, out)
	}
}

func (g *Gate) serveWS(w http.ResponseWriter, r *http.Request) {
	out, uid := g.prepare(r)
	if out == nil {
		http.Error(w, "login required", http.StatusUnauthorized)
		return
	}
	if byName(r.Host) {
		if s := g.relay.get(); s != nil {
			b, _ := json.Marshal(s)
			out.Header.Set(headRelay, string(b))
		}
	}
	ctx, cancel := context.WithCancel(out.Context())
	defer cancel()
	out = out.WithContext(ctx)
	tok := g.auth.token(r)
	g.mu.Lock()
	if g.conns[tok] == nil {
		g.conns[tok] = map[*http.Request]context.CancelFunc{}
	}
	g.conns[tok][r] = cancel
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		if delete(g.conns[tok], r); len(g.conns[tok]) == 0 {
			delete(g.conns, tok)
		}
		g.mu.Unlock()
	}()
	if _, ok := g.auth.who(r); !ok { // 등록하는 사이에 로그아웃했다
		return
	}
	who, start := g.auth.label(g.auth.clientIP(r), uid), time.Now()
	log.Printf(tr("접속 시작 (%s)", "Connected (%s)"), who)
	g.backend(uid).proxy.ServeHTTP(w, out)
	log.Printf(tr("접속 끝 (%s, %s)", "Disconnected (%s, %s)"), who, time.Since(start).Round(time.Second))
}

// kick은 끝난 로그인의 화면 연결을 바로 끊는다.
func (g *Gate) kick(token string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, cancel := range g.conns[token] {
		cancel()
	}
}

/* ---------- 관리 명령 ---------- */

// 관리 명령은 컨테이너 안의 서버 사용자만 접속할 수 있는 소켓으로 받는다.
func adminSocket() string {
	return filepath.Join(env("XDG_RUNTIME_DIR", "/tmp/runtime-app"), "admin.sock")
}

func (g *Gate) serveAdmin() {
	ln, err := listenUnix(adminSocket())
	if err != nil {
		log.Printf(tr("관리 명령을 받을 수 없습니다: %v", "Could not accept admin commands: %v"), err)
		return
	}
	log.Printf(tr("관리 명령 오류: %v", "Admin command error: %v"), http.Serve(ln, g.adminRoutes()))
}

func (g *Gate) adminRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /blocked", g.auth.blockedList)
	mux.HandleFunc("GET /status", g.adminStatus)
	mux.HandleFunc("POST /unblock", g.auth.unblock)
	do := func(pattern string, fn func(name string, r *http.Request) (string, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			out, err := "", errAuthOff
			if g.cfg.Auth {
				out, err = fn(r.URL.Query().Get("name"), r)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			io.WriteString(w, out)
		})
	}
	password := func(r *http.Request) string {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		return strings.TrimRight(string(b), "\r\n")
	}
	mux.HandleFunc("GET /users", func(w http.ResponseWriter, _ *http.Request) {
		for _, a := range g.users.list() {
			fmt.Fprintf(w, "%s %s %s\n", a.Name, map[bool]string{true: "owner", false: "user"}[a.UID == ownerUID], map[bool]string{true: "on", false: "off"}[a.TOTP != ""])
		}
	})
	do("POST /user/add", func(name string, r *http.Request) (string, error) {
		if g.notify == nil {
			return "", errRootless
		}
		if err := g.users.add(name, password(r)); err != nil {
			return "", err
		}
		a, _ := g.users.get(name)
		g.notify.Write([]byte("\n"))
		log.Printf(tr("계정 추가 (%s)", "Account added (%s)"), name)
		g.backend(a.UID)
		for range 100 { // 감독이 계정의 프로세스를 띄울 때까지 기다린다
			if _, err := os.Stat(filepath.Join(workerDir(a.UID), "http.sock")); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		return "", nil
	})
	do("POST /user/remove", func(name string, _ *http.Request) (string, error) {
		a, _ := g.users.get(name)
		if err := g.users.remove(name); err != nil {
			return "", err
		}
		g.auth.drop(a.UID)
		g.forgetBackend(a.UID)
		if g.notify != nil {
			g.notify.Write([]byte("\n"))
		}
		log.Printf(tr("계정 삭제 (%s)", "Account removed (%s)"), a.Name)
		for range 250 { // 데이터까지 지워지기를 기다린다
			if _, err := os.Stat(accountDir(g.cfg.DataDir, a.UID)); os.IsNotExist(err) {
				return "", nil
			}
			time.Sleep(100 * time.Millisecond)
		}
		return "", errSlow
	})
	do("POST /user/password", func(name string, r *http.Request) (string, error) {
		if err := g.users.setPassword(name, password(r)); err != nil {
			return "", err
		}
		a, _ := g.users.get(name)
		g.auth.drop(a.UID)
		log.Printf(tr("계정 비밀번호 변경 (%s)", "Account password changed (%s)"), a.Name)
		return "", nil
	})
	do("POST /2fa/new", func(name string, r *http.Request) (string, error) {
		return g.users.startTOTP(name, r.URL.Query().Get("arg"))
	})
	do("POST /2fa/confirm", func(name string, r *http.Request) (string, error) {
		uid, err := g.users.confirmTOTP(name, r.URL.Query().Get("arg"))
		if err != nil {
			return "", err
		}
		a, _ := g.users.get(name)
		g.auth.drop(uid)
		g.auth.unlock(otpKey(a.Name))
		log.Printf(tr("2단계 인증 켜짐 (%s)", "Two-step verification on (%s)"), a.Name)
		return "", nil
	})
	do("POST /2fa/off", func(name string, _ *http.Request) (string, error) {
		a, found := g.users.get(name)
		if !found {
			return "", errMissing
		}
		if err := g.users.setTOTP(a.UID, ""); err != nil {
			return "", err
		}
		g.auth.unlock(otpKey(a.Name))
		log.Printf(tr("2단계 인증 꺼짐 (%s)", "Two-step verification off (%s)"), a.Name)
		return "", nil
	})
	return mux
}

var (
	errAuthOff  = errors.New("auth-off")
	errRootless = errors.New("rootless")
	errSlow     = errors.New("slow")
)

// adminStatus는 서버의 관리 명령이 읽기 쉽게 한 줄에 한 값씩 알려 준다.
func (g *Gate) adminStatus(w http.ResponseWriter, _ *http.Request) {
	if r, err := g.backend(ownerUID).http.Get("http://worker/internal/status"); err == nil {
		io.Copy(w, io.LimitReader(r.Body, 4096))
		r.Body.Close()
	}
	blocked, twofa := 0, 0
	g.auth.mu.Lock()
	for _, f := range g.auth.fails {
		if f.Blocked {
			blocked++
		}
	}
	g.auth.mu.Unlock()
	list := g.users.list()
	for _, a := range list {
		if a.TOTP != "" {
			twofa++
		}
	}
	fmt.Fprintf(w, "blocked=%d\naccounts=%d\ntwofa=%d\n", blocked, len(list), twofa)
}

var adminErrors = map[string][2]string{
	"name":     {"아이디는 영어 소문자, 숫자, 점(.), 밑줄(_), 빼기(-)로 32자까지 쓸 수 있습니다", "Use up to 32 lowercase letters, digits, dots, underscores or hyphens for the username"},
	"exists":   {"이미 있는 아이디입니다", "This username is already taken"},
	"missing":  {"없는 계정입니다", "There is no such account"},
	"short":    {"비밀번호는 8자 이상이어야 합니다", "Use 8 characters or more for the password"},
	"owner":    {"기본 계정에는 할 수 없습니다", "This cannot be done to the main account"},
	"code":     {"번호가 맞지 않습니다. 서버와 휴대폰의 시각이 맞는지 확인하세요", "The code is wrong. Check that the clocks on the server and phone are right"},
	"full":     {"계정을 더 만들 수 없습니다", "No more accounts can be created"},
	"save":     {"저장하지 못했습니다. 디스크 공간을 확인하세요", "Could not save. Check the disk space"},
	"auth-off": {"로그인이 꺼져 있습니다 (AUTH=false)", "Login is off (AUTH=false)"},
	"rootless": {"컨테이너를 root가 아닌 사용자로 시작해서 계정을 추가할 수 없습니다", "Accounts need the container to start as root"},
	"slow":     {"계정은 지웠지만 데이터가 아직 남아 있습니다. remote-browser를 다시 시작하면 지워집니다", "The account is gone but its data is not yet. Restarting remote-browser deletes it"},
}

func runAdmin(args []string) int {
	fail := func(ko, en string, v ...any) int {
		fmt.Fprintln(os.Stderr, append([]any{tr(ko, en)}, v...)...)
		return 1
	}
	arg := func(i int) string {
		if len(args) > i {
			return args[i]
		}
		return ""
	}
	c := http.Client{Timeout: 40 * time.Second, Transport: unixTransport(adminSocket())}
	var r *http.Response
	var err error
	switch args[0] {
	case "blocked", "status", "users":
		r, err = c.Get("http://admin/" + args[0])
	case "unblock":
		if arg(1) == "" {
			fail("해제할 주소를 적으세요 (모두: all)", "Give the address to unblock (or: all)")
			return 2
		}
		r, err = c.Post("http://admin/unblock?ip="+url.QueryEscape(arg(1)), "", nil)
	default: // user <하는 일> <이름>, 2fa <하는 일> <이름> [값]
		var body io.Reader
		if args[0] == "user" && arg(1) != "remove" {
			body = os.Stdin // 비밀번호가 프로세스 목록에 보이지 않게 한다
		}
		q := url.Values{"name": {arg(2)}, "arg": {arg(3)}}
		r, err = c.Post("http://admin/"+args[0]+"/"+url.PathEscape(arg(1))+"?"+q.Encode(), "text/plain", body)
	}
	if err != nil {
		return fail("서버에 연결할 수 없습니다:", "Could not reach the server:", err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	switch {
	case args[0] == "unblock" && r.StatusCode == http.StatusNotFound:
		return fail("차단된 주소가 아닙니다.", "This address is not blocked.")
	case r.StatusCode == http.StatusConflict:
		code := strings.TrimSpace(string(b))
		if m, ok := adminErrors[code]; ok {
			return fail(m[0], m[1])
		}
		return fail("실패:", "Failed:", code)
	case r.StatusCode != 200:
		return fail("실패:", "Failed:", r.Status)
	case args[0] == "unblock":
		for _, k := range strings.Fields(string(b)) {
			fmt.Printf(tr("차단을 해제했습니다: %s\n", "Unblocked: %s\n"), k)
		}
	case args[0] == "2fa" && arg(1) == "new":
		return printTOTP(string(b))
	default:
		os.Stdout.Write(b)
	}
	return 0
}
