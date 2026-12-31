package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"rsc.io/qr"

	"github.com/jezek/xgb/xproto"
)

func testAuthWith(cfg *Config) *Auth {
	u, _ := newUsers(cfg, "")
	return newAuth(cfg, u)
}

func testAuth() *Auth { return testAuthWith(&Config{Auth: true, Password: "secret"}) }

func loggedIn(a *Auth, r *http.Request) bool { _, ok := a.who(r); return ok }

func testGate(a *Auth) *Gate {
	return &Gate{cfg: a.cfg, auth: a, users: a.users, links: map[int]*backend{}, conns: map[string]map[*http.Request]context.CancelFunc{}}
}

func post(a *Auth, body, ctype string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/login", strings.NewReader(body))
	r.Header.Set("Content-Type", ctype)
	w := httptest.NewRecorder()
	a.login(w, r)
	return w
}

func TestLoginSession(t *testing.T) {
	a := testAuth()
	if w := post(a, `{"password":"secret"}`, "text/plain"); w.Code != 415 {
		t.Fatalf("JSON이 아닌 요청이 통과함: %d", w.Code)
	}
	w := post(a, `{"password":"secret"}`, "application/json")
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	r := httptest.NewRequest("GET", "/ws", nil)
	if loggedIn(a, r) {
		t.Fatal("쿠키 없이 통과함")
	}
	r.AddCookie(w.Result().Cookies()[0])
	if !loggedIn(a, r) {
		t.Fatal("로그인한 세션이 거부됨")
	}
	a.logout(httptest.NewRecorder(), r)
	if loggedIn(a, r) {
		t.Fatal("로그아웃 후에도 통과함")
	}
}

func TestLoginBlock(t *testing.T) {
	const right, wrong = `{"password":"secret"}`, `{"password":"x"}`
	a := testAuth()
	a.failFile = t.TempDir() + "/auth/fails.json"
	try := func(body string, want int) {
		t.Helper()
		if w := post(a, body, "application/json"); w.Code != want {
			t.Fatalf("%s: %d, 기대 %d", body, w.Code, want)
		}
	}
	for range maxFails - 1 {
		try(wrong, 401)
	}
	try(right, 200) // 맞히면 처음부터 다시 센다
	for range maxFails - 1 {
		try(wrong, 401)
	}
	try(wrong, 403)
	try(right, 403)

	// 다시 시작해도, 오래 지나도 풀리지 않는다.
	file := a.failFile
	a = testAuth()
	a.failFile = file
	a.loadFails()
	for _, f := range a.fails {
		f.Last = f.Last.Add(-1000 * time.Hour)
	}
	a.forget()
	try(right, 403)

	w := httptest.NewRecorder()
	a.blockedList(w, nil)
	if !strings.Contains(w.Body.String(), "192.0.2.1") {
		t.Errorf("차단 목록에 없음: %q", w.Body)
	}
	for ip, want := range map[string]int{"192.0.2.9": 404, "192.0.2.1": 200} {
		w = httptest.NewRecorder()
		a.unblock(w, httptest.NewRequest("POST", "/unblock?ip="+ip, nil))
		if w.Code != want {
			t.Errorf("%s 해제: %d", ip, w.Code)
		}
	}
	try(right, 200)
}

func TestIPKey(t *testing.T) {
	for in, want := range map[string]string{"10.0.0.7": "10.0.0.7", "::ffff:10.0.0.7": "10.0.0.7", "2001:db8:1:2:3::4": "2001:db8:1:2::/64", "x\ny": "unknown"} {
		if got := ipKey(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestWebSocketNeedsLogin(t *testing.T) {
	w := httptest.NewRecorder()
	testGate(testAuth()).routes().ServeHTTP(w, httptest.NewRequest("GET", "/ws", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
}

func TestFitSize(t *testing.T) {
	for _, c := range [][3]int{{1367, 769, 3840 * 2160}, {99999, 99999, 3840 * 2160}, {1920, 1080, 1280 * 720}, {1, 1, 1280 * 720}} {
		w, h := fitSize(c[0], c[1], c[2])
		if w%2 != 0 || h%2 != 0 || w*h > c[2] || w < 100 || h < 100 {
			t.Fatal(c, w, h)
		}
	}
}

func TestHostCandidates(t *testing.T) {
	in := "v=0\r\na=candidate:1 1 udp 2130706431 172.17.0.2 8080 typ host\r\na=candidate:2 1 tcp 1671430143 172.17.0.2 8080 typ host tcptype passive\r\n"
	out := addHostCandidates(in, []string{"192.168.0.5"})
	if strings.Count(out, "192.168.0.5 8080") != 2 || strings.Count(out, "172.17.0.2") != 2 {
		t.Fatal(out)
	}
}

func TestHostIPs(t *testing.T) {
	s := &Server{cfg: &Config{LanIP: "192.168.0.10"}}
	for host, want := range map[string]string{"10.1.2.3": "10.1.2.3", "localhost": "127.0.0.1", "nowhere.invalid": "192.168.0.10"} {
		if got := strings.Join(s.hostIPs(host), " "); got != want {
			t.Errorf("%s: %q", host, got)
		}
	}
	s.cfg.PublicIPs = []string{"203.0.113.5"} // 직접 정한 주소가 먼저다
	if got := strings.Join(s.hostIPs("nowhere.invalid"), " "); got != "203.0.113.5" {
		t.Error(got)
	}
}

func TestRateControl(t *testing.T) {
	clock := time.Now()
	r := newRateControl(12000)
	r.now = func() time.Time { return clock }
	var seq, lost uint32
	sent := int64(12000)
	run := func(secs int, loss, rtt, recv float64) int {
		for i := 0; i < secs; i++ {
			seq += 1000
			lost += uint32(1000 * loss)
			r.onReport(seq, lost)
			for j := 0; j < 10; j++ {
				clock = clock.Add(100 * time.Millisecond)
				r.onProbe(rtt, recv, sent)
			}
		}
		return r.get()
	}
	if v := run(20, 0.03, 20, 8000); v != 12000 {
		t.Fatalf("3%% 손실에서 화질이 유지되어야 함: %d", v)
	}
	if v := run(20, 0, 150, 11500); v != 12000 {
		t.Fatalf("보낸 만큼 받고 있으면 응답이 늦어도 화질을 지켜야 함: %d", v)
	}
	if v := run(1, 0, 400, 6000); v > 6000 {
		t.Fatalf("회선이 막히면 받은 속도 아래로 내려가야 함: %d", v)
	}
	if v := run(35, 0, 20, 6000); v != 12000 {
		t.Fatalf("회복되지 않음: %d", v)
	}
	if v := run(10, 0.4, 20, 3000); v > 3000 {
		t.Fatalf("큰 손실에서 내려가야 함: %d", v)
	}
}

func TestModelineRefreshRate(t *testing.T) {
	for _, c := range [][3]int{{1920, 1080, 60}, {2560, 1440, 60}, {3840, 2160, 60}, {686, 874, 60}, {1280, 720, 30}} {
		var mhz float64
		fmt.Sscan(modeline(c[0], c[1], c[2])[1], &mhz)
		if hz := mhz * 1e6 / float64(c[0]*c[1]); math.Abs(hz-float64(c[2])) > 0.01 {
			t.Errorf("%dx%d: %.2f Hz, want %d", c[0], c[1], hz, c[2])
		}
	}
}

func TestLimiter(t *testing.T) {
	l := newLimiter(VideoProfile{FPS: 60, MaxPixels: 1920 * 1080}, false)
	drawn, stuck := 60, false
	run := func(sec, captured, cpu int) (n int) {
		for range sec {
			if l.step(min(l.pixels, 1920*1080), captured, drawn, cpu, stuck) {
				n++
			}
		}
		return n
	}
	if run(120, 60, 80) != 0 || run(3, 30, 80) != 0 || run(1, 60, 80) != 0 {
		t.Fatal("정상이거나 잠깐 느린 경우에는 바꾸지 않아야 한다")
	}
	if run(4, 40, 99) != 1 || l.pixels >= 1920*1080 || l.fps != 60 {
		t.Fatalf("먼저 해상도를 낮춰야 한다: %+v", l.limits)
	}
	run(60, 20, 99)
	if l.pixels != hdPixels || l.fps != 30 {
		t.Fatalf("계속 느리면 720p 30fps까지 낮춰야 한다: %+v", l.limits)
	}
	if run(60, 30, 99) != 0 {
		t.Fatal("더 낮출 수 없으면 그대로 둔다")
	}
	run(2*1800*4, 60, 20)
	if l.pixels != 1920*1080 || l.fps != 60 {
		t.Fatalf("여유가 생기면 원래대로 돌아와야 한다: %+v", l.limits)
	}
	l = newLimiter(VideoProfile{FPS: 60, MaxPixels: 1920 * 1080, Fast: &Encoder{}}, false)
	if run(4, 40, 99) != 1 || !l.fast || l.pixels != 1920*1080 {
		t.Fatalf("해상도보다 인코더 설정을 먼저 바꿔야 한다: %+v", l.limits)
	}
	drawn = 35
	if run(4, 40, 99) != 1 || l.fps != 35 || l.pixels != 1920*1080 {
		t.Fatalf("Chrome이 느리면 해상도를 지키고 낼 수 있는 프레임으로 바꿔야 한다: %+v", l.limits)
	}
}

func TestLimiterMatchesReachableFPS(t *testing.T) {
	l := newLimiter(VideoProfile{FPS: 60, MaxPixels: 3840 * 2160}, false)
	for range 4 {
		l.step(l.pixels, 44, 42, 80, false)
	}
	if l.fps != 40 || l.pixels != 3840*2160 {
		t.Fatalf("창 모드에서 Chrome이 느리면 낼 수 있는 프레임에 맞춰야 한다: %+v", l.limits)
	}
	l = newLimiter(VideoProfile{FPS: 60, MaxPixels: 2560 * 1440}, true)
	for range 4 {
		l.step(l.pixels, 58, 45, 60, true)
	}
	if l.fps != 60 || l.pixels >= 2560*1440 {
		t.Fatalf("전체 화면에서는 그리는 크기를 먼저 줄여야 한다: %+v", l.limits)
	}
}

func TestLimiterRecovers(t *testing.T) {
	l := newLimiter(VideoProfile{FPS: 60, MaxPixels: 2560 * 1440, Fast: &Encoder{}}, false)
	base := l.limits
	// can은 서버가 1초에 처리할 수 있는 양(만 화소)이다. 고화질 설정은 1.3배가 든다.
	run := func(sec, can int) (n int) {
		for range sec {
			cost := float64(l.pixels) / 1e4
			if !l.fast {
				cost *= 1.3
			}
			if l.step(l.pixels, min(l.fps, int(float64(can)/cost)), l.fps, 60, false) {
				n++
			}
		}
		return n
	}
	run(60, 7000)
	if !l.fast || l.pixels == base.pixels {
		t.Fatalf("버거우면 낮춰야 한다: %+v", l.limits)
	}
	if run(90, 40000); l.limits != base {
		t.Fatalf("여유가 생기면 프레임, 해상도, 인코더가 모두 돌아와야 한다: %+v", l.limits)
	}
	run(120, 15000)
	if n := run(1200, 15000); n > 40 {
		t.Fatalf("계속 버거우면 오르내리기를 반복하지 않아야 한다: %d번", n)
	}
	if l.pixels <= softPixels {
		t.Fatalf("원래 해상도가 버거우면 중간 해상도를 찾아야 한다: %+v", l.limits)
	}
	if run(400, 40000); l.limits != base {
		t.Fatalf("오래 버거웠어도 결국 돌아와야 한다: %+v", l.limits)
	}
}

func TestLimiterRaisesSeparately(t *testing.T) {
	l := newLimiter(VideoProfile{FPS: 60, MaxPixels: 1920 * 1080, Fast: &Encoder{}}, false)
	l.limits = limits{pixels: softPixels, fps: 45, fast: true}
	for range 120 { // Chrome이 45fps 넘게는 못 그려도 해상도와 인코더 화질은 돌아와야 한다
		f := min(l.fps, 45)
		l.step(l.pixels, f, f, 60, false)
	}
	if l.pixels != 1920*1080 || l.fast {
		t.Fatalf("프레임이 막혀도 화질은 회복해야 한다: %+v", l.limits)
	}
}

func TestGPUWorked(t *testing.T) {
	for in, want := range map[string]bool{
		"pos:\t0\ndrm-driver:\tamdgpu\ndrm-engine-gfx:\t0 ns\ndrm-engine-dec:\t0 ns\n": false,
		"drm-driver:\ti915\ndrm-engine-render:\t9288864723 ns\n":                       true,
		"drm-driver:\ti915\ndrm-engine-render:\t0 ns\ndrm-engine-capacity-video:\t2\n": false,
		"drm-driver:\tamdgpu\ndrm-client-id:\t7\n":                                     false,
		"pos:\t0\nflags:\t02\n": true,
	} {
		if gpuWorked(in) != want {
			t.Errorf("%q", in)
		}
	}
}

// 창 모드에서 전송은 제때 되지만 Chrome이 40장밖에 못 그리면, 해상도는 두고 40fps로 고르게 보낸다.
func TestLimiterFollowsSlowChrome(t *testing.T) {
	for _, drawn := range []int{40, 48} {
		l := newLimiter(VideoProfile{FPS: 60, MaxPixels: 1774 * 994, Fast: &Encoder{}}, false)
		for range 6 {
			l.step(1774*994, 58, drawn, 60, true)
		}
		if l.fps != drawn/5*5 && l.fps != (drawn+2)/5*5 || l.pixels != 1774*994 || l.fast {
			t.Errorf("그림 %d: %+v", drawn, l.limits)
		}
	}
}

func TestThreadTicks(t *testing.T) {
	if n := threadTicks("12 (Viz (x) y) R 1 2 3 4 5 6 7 8 9 10 70 15 0 0 20\n"); n != 85 {
		t.Fatalf("ticks=%d", n)
	}
}

func TestCPUTimes(t *testing.T) {
	if b, n := cpuTimes("cpu  10 0 5 80 5 0 0 0 3 0\ncpu0 1 1 1 1\n"); b != 15 || n != 100 {
		t.Fatalf("busy=%d total=%d", b, n)
	}
}

func TestAppsByArch(t *testing.T) {
	ids := func(arch string) (out []string) {
		for _, a := range appsFor(arch) {
			out = append(out, a.id)
		}
		return
	}
	if got := ids("amd64"); !slices.Equal(got, []string{"claude", "kakao"}) {
		t.Errorf("x64 앱: %v", got)
	}
	if got := ids("arm64"); !slices.Equal(got, []string{"claude"}) { // Wine으로 실행할 수 없다
		t.Errorf("arm64 앱: %v", got)
	}
	if _, _, ok := checkLink("claude://login", ""); ok {
		t.Error("다른 앱의 주소를 열 수 있음")
	}
}

func TestInside(t *testing.T) {
	for _, c := range [][4]int{{765, 390, 1280, 765}, {1000, 390, 1280, 890}, {-20, 390, 1280, 0}, {221, 640, 712, 72}, {50, 640, 500, 0}} {
		if got := inside(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("inside(%d, %d, %d) = %d, 기대 %d", c[0], c[1], c[2], got, c[3])
		}
	}
}

func TestCheckLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://claude.ai/oauth?x=1&y=2\n": "chrome", "http://localhost:4123/callback": "chrome", "claude://login/google-auth?code=1": "app",
		"file:///etc/passwd": "", "--no-sandbox": "", "javascript:alert(1)": "", "chrome://settings": "", "https://": "", "claude:": "", "": "",
	} {
		_, app, ok := checkLink(in, "claude")
		if got := map[bool]string{true: map[bool]string{true: "app", false: "chrome"}[app]}[ok]; got != want {
			t.Errorf("checkLink(%q) = %q", in, got)
		}
	}
}

// serveWorker는 계정 쪽 서버를 유닉스 소켓에 띄운다.
func serveWorker(t *testing.T, uid int, h http.Handler) {
	t.Helper()
	must(os.MkdirAll(workerDir(uid), 0o700))
	ln, err := listenUnix(filepath.Join(workerDir(uid), "http.sock"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
}

func TestAppsNeedLogin(t *testing.T) {
	t.Setenv("RB_RUN", t.TempDir())
	a := testAuthWith(&Config{Auth: true, Apps: true, Password: "x"})
	s := &Server{cfg: a.cfg}
	serveWorker(t, ownerUID, s.routes())
	h := testGate(a).routes()
	call := func(method, path, ctype, token string) int {
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Header.Set("Content-Type", ctype)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	a.sessions["tok"] = session{ownerUID, time.Now().Add(time.Hour)}
	for _, c := range []struct {
		method, path, ctype, token string
		want                       int
	}{
		{"GET", "/api/apps", "", "", 401},
		{"POST", "/api/apps/claude/open", "application/json", "", 401},
		{"POST", "/api/apps/claude/open", "text/plain", "tok", 415},
		{"POST", "/api/apps/other/open", "application/json", "tok", 404},
		{"GET", "/internal/status", "", "tok", 404},
	} {
		if got := call(c.method, c.path, c.ctype, c.token); got != c.want {
			t.Errorf("%s %s = %d, 기대 %d", c.method, c.path, got, c.want)
		}
	}
	s.cfg = &Config{Auth: true}
	if got := call("POST", "/api/apps/claude/open", "application/json", "tok"); got != 404 {
		t.Errorf("꺼 두었는데 %d", got)
	}
}

func TestIME(t *testing.T) {
	path := t.TempDir() + "/im.sock"
	changes := make(chan bool, 4)
	m, err := newIME(path, func(on bool) { changes <- on })
	if err != nil {
		t.Fatal(err)
	}
	if m.send('c', "글") {
		t.Error("입력창이 없는데 보냈다고 함")
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("f\n"))
	if on := <-changes; !on || !m.ready() {
		t.Error("포커스를 알지 못함")
	}
	got := make(chan string, 1)
	go func() {
		b := make([]byte, 100)
		n, _ := c.Read(b)
		got <- string(b[:n])
		c.Write([]byte("k\n"))
	}()
	if !m.send('p', "하\nc한") || <-got != "p하c한\n" { // 줄바꿈으로 다른 명령을 끼워 넣을 수 없어야 한다
		t.Error("조합 글자가 잘못 전달됨")
	}
	go func() {
		b := make([]byte, 100)
		n, _ := c.Read(b)
		got <- string(b[:n])
		c.Write([]byte("k"))
	}()
	if !m.clip("한 줄\r\n\t둘째\x00") || <-got != "v한 줄\x01\t둘째\n" {
		t.Error("붙여 넣을 글자가 잘못 전달됨")
	}
	c.Close()
	if on := <-changes; on || m.ready() {
		t.Error("연결이 끊긴 것을 알지 못함")
	}
}

func TestRelay(t *testing.T) {
	status, calls := 201, 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/turn/keys/id/credentials/generate-ice-servers" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("잘못된 요청: %s", r.URL.Path)
		}
		w.WriteHeader(status)
		fmt.Fprint(w, `{"iceServers":[{"urls":["stun:s:3478","stun:s:443"]},{"urls":["turn:t:3478?transport=udp","turn:t:3478?transport=tcp","turns:t:5349?transport=tcp","turn:t:443?transport=udp","turns:t:443?transport=tcp"],"username":"u","credential":"c"}]}`)
	}))
	defer api.Close()
	r := newRelay(&Config{TurnAPI: api.URL, TurnID: "id", TurnToken: "tok"})
	got := fmt.Sprint(r.get())
	if got != "[{[stun:s:3478]  } {[turn:t:3478?transport=udp turns:t:443?transport=tcp] u c}]" {
		t.Error(got)
	}
	r.get()
	if calls != 1 {
		t.Errorf("요청 %d번", calls)
	}
	// 갱신에 실패해도 아직 유효한 정보를 쓰고, 유효 기간이 지나면 쓰지 않는다.
	status = 500
	r.got, r.tried = time.Now().Add(-20*time.Hour), time.Time{}
	if len(r.get()) == 0 {
		t.Error("유효한 정보를 버림")
	}
	r.got = time.Now().Add(-48 * time.Hour)
	if r.get() != nil {
		t.Error("만료된 정보를 씀")
	}
	if newRelay(&Config{}).get() != nil {
		t.Error("키 없이 중계를 씀")
	}
	for host, want := range map[string]bool{"a.example.com": true, "a.example.com:8080": true, "10.0.0.1:8080": false, "[::1]:8080": false, "::1": false, "localhost:8080": false} {
		if byName(host) != want {
			t.Error(host)
		}
	}
}

func fileServer(t *testing.T) (*Files, *Client, http.Handler) {
	t.Setenv("RB_RUN", t.TempDir())
	s := &Server{cfg: &Config{Auth: true, Files: true, Password: "x"}, clients: map[*Client]struct{}{}}
	a := testAuthWith(s.cfg)
	root := t.TempDir()
	must(os.MkdirAll(filepath.Join(root, "down"), 0o700))
	must(os.MkdirAll(filepath.Join(root, "up"), 0o700))
	f, err := newFiles(s, root, func(name string) { markSent(filepath.Join(root, "down", name)) })
	if err != nil {
		t.Fatal(err)
	}
	s.files = []*Files{f}
	c := &Client{srv: s, send: make(chan any, 16), done: make(chan struct{})}
	s.clients[c] = struct{}{}
	a.sessions["tok"] = session{ownerUID, time.Now().Add(time.Hour)}
	serveWorker(t, ownerUID, s.routes())
	return f, c, testGate(a).routes()
}

func call(h http.Handler, method, path, body string, login bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if method == "POST" {
		r.Header.Set("Content-Type", "application/json")
	}
	if login {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: "tok"})
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func next(c *Client) map[string]any {
	select {
	case v := <-c.send:
		return v.(map[string]any)
	default:
		return nil
	}
}

func TestDownload(t *testing.T) {
	f, c, h := fileServer(t)
	now := time.Now()
	file := filepath.Join(f.down, "한글 파일.txt")
	os.WriteFile(file, []byte("0123456789"), 0o600)
	os.WriteFile(filepath.Join(f.down, "b.zip.crdownload"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(f.down, "b.zip"), nil, 0o600)
	f.scan(now)
	if next(c) != nil {
		t.Fatal("다 받기 전에 보냄")
	}
	f.scan(now.Add(2 * time.Second))
	m := next(c)
	if m == nil || m["t"] != "file" || m["name"] != "한글 파일.txt" {
		t.Fatalf("알림: %v", m)
	}
	f.scan(now.Add(20 * time.Second))
	if m := next(c); m != nil {
		t.Fatalf("두 번 알림: %v", m)
	}
	url := "/api/files/" + m["id"].(string)
	if w := call(h, "GET", url, "", false); w.Code != 401 {
		t.Fatalf("로그인 없이 %d", w.Code)
	}
	// 받을 사람이 끊기면 다음 사람에게 간다.
	c2 := &Client{srv: f.srv, send: make(chan any, 16), done: make(chan struct{})}
	delete(f.srv.clients, c)
	f.srv.clients[c2] = struct{}{}
	f.scan(now.Add(21 * time.Second))
	if m := next(c2); m == nil || m["t"] != "file" {
		t.Fatalf("다시 접속한 사람에게 알리지 않음: %v", m)
	}
	w := call(h, "GET", url, "", true)
	if w.Body.String() != "0123456789" || !strings.Contains(w.Header().Get("Content-Disposition"), "filename*=utf-8''%ED%95%9C") {
		t.Fatalf("%q %v", w.Body, w.Header())
	}
	if m := next(c2); m == nil || m["t"] != "filedone" {
		t.Fatalf("완료 알림: %v", m)
	}
	f.scan(time.Now().Add(keepSent + time.Second))
	if _, err := os.Stat(file); err == nil {
		t.Fatal("보낸 파일이 남음")
	}
}

func TestDownloadResume(t *testing.T) {
	f, c, h := fileServer(t)
	os.WriteFile(filepath.Join(f.down, "a.bin"), []byte("0123456789"), 0o600)
	f.scan(time.Now())
	f.scan(time.Now().Add(2 * time.Second))
	url := "/api/files/" + next(c)["id"].(string)
	get := func(rng string) {
		r := httptest.NewRequest("GET", url, nil)
		r.Header.Set("Range", rng)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: "tok"})
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	get("bytes=0-3")
	if next(c) != nil {
		t.Fatal("일부만 받았는데 끝난 것으로 봄")
	}
	get("bytes=4-")
	if m := next(c); m == nil || m["t"] != "filedone" {
		t.Fatal("이어받아 끝낸 것을 모름")
	}
	// 다시 시작한 서버는 이미 보낸 파일을 또 보내지 않는다.
	f.seen = map[string]*download{}
	f.scan(time.Now())
	if _, err := os.Stat(filepath.Join(f.down, "a.bin")); err == nil {
		t.Fatal("보낸 파일이 남음")
	}
}

func TestUpload(t *testing.T) {
	f, c, h := fileServer(t)
	var got []string
	answered := 0
	ask := func(multiple, dir bool) string {
		got = nil
		f.ask(multiple, dir, []string{".png"}, func(p []string, _ bool) { got = p; answered++ })
		return "/api/uploads/" + next(c)["id"].(string)
	}
	u := ask(true, false)
	if w := call(h, "PUT", u+"?i=0&off=0&name=a", "x", false); w.Code != 401 {
		t.Fatalf("로그인 없이 %d", w.Code)
	}
	for _, bad := range []string{"i=0&off=0&name=../x", "i=0&off=0&name=/etc/x", "i=0&off=0&name=a/b", "i=0&off=0&name=..", "i=0&off=0&name=", "i=-1&off=0&name=a", "i=0&off=5&name=a", "i=0&off=0&name=a%00b"} {
		if w := call(h, "PUT", u+"?"+bad, "x", true); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	for _, q := range []string{"i=0&off=0&name=%ED%95%9C.txt", "i=0&off=3&name=%ED%95%9C.txt", "i=0&off=3&name=%ED%95%9C.txt", "i=1&off=0&name=b"} {
		if w := call(h, "PUT", u+"?"+q, "abc", true); w.Code != 200 {
			t.Fatalf("%s: %d", q, w.Code)
		}
	}
	if w := call(h, "POST", u, `{"ok":true,"size":8}`, true); w.Code != 409 {
		t.Fatalf("크기가 달라도 받음: %d", w.Code)
	}
	call(h, "POST", u, `{"ok":true,"size":9}`, true)
	if len(got) != 2 || filepath.Base(got[0]) != "한.txt" {
		t.Fatalf("%v", got)
	}
	if b, _ := os.ReadFile(got[0]); string(b) != "abcabc" {
		t.Fatalf("%q", b)
	}
	next(c)
	u = ask(false, true) // 폴더
	call(h, "PUT", u+"?i=0&off=0&name=dir/a/b.txt", "1", true)
	call(h, "PUT", u+"?i=1&off=0&name=dir/c.txt", "2", true)
	call(h, "POST", u, `{"ok":true,"size":2}`, true)
	if len(got) != 1 || filepath.Base(got[0]) != "dir" {
		t.Fatalf("폴더: %v", got)
	}
	next(c)

	u = ask(false, false)
	call(h, "PUT", u+"?i=0&off=0&name=a", "1", true)
	call(h, "POST", u, `{"ok":false}`, true)
	if got != nil || answered != 3 {
		t.Fatal("취소가 전달되지 않음")
	}
	if w := call(h, "PUT", u+"?i=0&off=1&name=a", "1", true); w.Code != 404 {
		t.Fatalf("취소한 뒤에도 받음: %d", w.Code)
	}
}

func TestAcceptList(t *testing.T) {
	type rule = struct {
		Kind    uint32
		Pattern string
	}
	got := acceptList([]portalFilter{{Rules: []rule{{0, "*.[pP][nN][gG]"}, {0, "*.jpg"}, {1, "image/webp"}}}, {Rules: []rule{{0, "*"}}}})
	if strings.Join(got, ",") != ".png,.jpg,image/webp" {
		t.Fatal(got)
	}
	if got := acceptList([]portalFilter{{Rules: []rule{{0, "*"}}}}); got != nil {
		t.Fatal(got)
	}
}

// RFC 6238 부록 B의 시험 값(뒤 여섯 자리)
func TestTOTP(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 20000000000: "353130"} {
		if got := totpCode(secret, at/totpStep); got != want {
			t.Errorf("%d: %s, 기대 %s", at, got, want)
		}
	}
	now := time.Unix(1234567890, 0)
	step := now.Unix() / totpStep
	for d, want := range map[int64]bool{-2: false, -1: true, 0: true, 1: true, 2: false} {
		if _, ok := matchTOTP(secret, totpCode(secret, step+d), now, 0); ok != want {
			t.Errorf("%d단계 차이: %v", d, ok)
		}
	}
	if _, ok := matchTOTP(secret, totpCode(secret, step), now, step); ok {
		t.Error("이미 쓴 번호를 다시 받음")
	}
	if _, ok := matchTOTP("", "000000", now, 0); ok {
		t.Error("키가 없는데 통과함")
	}
}

func body(user, pass, code string) string {
	b, _ := json.Marshal(map[string]string{"user": user, "password": pass, "code": code})
	return string(b)
}

func TestTwoStepLogin(t *testing.T) {
	a := testAuth()
	try := func(code string, status int, want string) {
		t.Helper()
		w := post(a, body("", "secret", code), "application/json")
		if w.Code != status || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%q: %d %s", code, w.Code, w.Body)
		}
	}
	link, err := a.users.startTOTP("admin", "h")
	if err != nil {
		t.Fatal(err)
	}
	try("", 200, "ok") // 번호를 확인하기 전에는 켜지지 않는다
	u, _ := url.Parse(link)
	secret := u.Query().Get("secret")
	step := time.Now().Unix() / totpStep
	if _, err := a.users.confirmTOTP("admin", "nope"); err != errCode {
		t.Fatal(err)
	}
	if _, err := a.users.confirmTOTP("admin", totpCode(secret, step-1)); err != nil {
		t.Fatal(err)
	}
	try("", 401, `"otp"`)
	if len(a.fails) != 0 {
		t.Fatal("번호를 묻는 것을 실패로 셈")
	}
	if w := post(a, body("", "bad", totpCode(secret, step)), "application/json"); !strings.Contains(w.Body.String(), `"wrong"`) {
		t.Fatalf("비밀번호가 틀렸는데 %s", w.Body)
	}
	try("abcdef", 401, `"otp-wrong"`)
	try(totpCode(secret, step), 200, "ok")
	try(totpCode(secret, step), 401, `"otp-wrong"`) // 같은 번호는 한 번만

	// 주소를 바꿔 가며 번호를 맞혀 보면 계정의 2단계 인증이 잠긴다.
	a.fails = map[string]*failure{}
	a.cfg.TrustProxy, a.cfg.Proxies = true, []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32")}
	from := func(ip int, code string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/login", strings.NewReader(body("admin", "secret", code)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("10.0.0.%d", ip))
		w := httptest.NewRecorder()
		a.login(w, r)
		return w
	}
	for i := range maxCodeFails {
		from(i, "abcdef")
	}
	if w := from(99, totpCode(secret, step+1)); w.Code != 403 || !strings.Contains(w.Body.String(), "otp-blocked") {
		t.Fatalf("잠기지 않음: %d %s", w.Code, w.Body)
	}
	w := httptest.NewRecorder()
	a.unblock(w, httptest.NewRequest("POST", "/unblock?ip=2fa:admin", nil))
	if w := from(99, totpCode(secret, step+1)); w.Code != 200 {
		t.Fatalf("풀리지 않음: %d %s", w.Code, w.Body)
	}
}

func TestAccounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth", "users.json")
	cfg := &Config{Auth: true, Password: "secret"}
	u, err := newUsers(cfg, path)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]error{"admin": errExists, "": errName, "../x": errName, "Kim": errName, "a b": errName, "kim": nil} {
		if err := u.add(name, "password1"); err != want {
			t.Errorf("%q: %v", name, err)
		}
	}
	if u.add("lee", "short") != errShort || u.add("kim", "password1") != errExists || u.remove("admin") != errOwner {
		t.Error("잘못된 계정을 받음")
	}
	a := newAuth(cfg, u)
	login := func(user, pass string, want int) {
		t.Helper()
		if w := post(a, body(user, pass, ""), "application/json"); w.Code != want {
			t.Fatalf("%s/%s: %d", user, pass, w.Code)
		}
		a.fails = map[string]*failure{}
	}
	login("kim", "password1", 200)
	login("Kim", "password1", 200)
	login("kim", "secret", 401)
	login("", "secret", 200)
	login("", "password1", 401)
	login("nobody", "secret", 401)
	uids := map[int]int{}
	for _, s := range a.sessions {
		uids[s.uid]++
	}
	if uids[firstUID] != 2 || uids[ownerUID] != 1 {
		t.Fatalf("%v", uids)
	}
	// 지운 계정의 로그인은 끊기고 번호는 다시 쓰지 않는다.
	ended := 0
	a.onEnd = func(string) { ended++ }
	u.remove("kim")
	a.drop(firstUID)
	u.add("kim", "password2")
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "password2") {
		t.Error("비밀번호를 그대로 저장함")
	}
	again, err := newUsers(cfg, path)
	if k, ok := again.get("kim"); err != nil || !ok || k.UID != firstUID+1 || ended != 2 {
		t.Fatalf("%v %+v %d", err, k, ended)
	}
	// 읽을 수 없는 파일을 빈 목록으로 여기면 2단계 인증이 꺼진다.
	os.WriteFile(path, []byte("{"), 0o600)
	if _, err := newUsers(cfg, path); err == nil {
		t.Error("깨진 계정 파일을 받음")
	}
}

// 두 계정이 같은 포트를 쓸 때 요청과 영상이 자기 계정으로만 가는지 본다.
func TestGateRoutes(t *testing.T) {
	t.Setenv("RB_RUN", t.TempDir())
	a := testAuth()
	g := testGate(a)
	for _, uid := range []int{ownerUID, firstUID} {
		serveWorker(t, uid, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "%d %q %q %q", uid, r.Header.Get("Cookie"), r.Header.Get(headRelay), r.Header.Get(headSession))
		}))
	}
	a.sessions["one"] = session{ownerUID, time.Now().Add(time.Hour)}
	a.sessions["two"] = session{firstUID, time.Now().Add(time.Hour)}
	ask := func(tok string) string {
		r := httptest.NewRequest("GET", "/api/apps", nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		r.Header.Set(headRelay, "fake")
		r.Header.Set(headSession, "fake")
		w := httptest.NewRecorder()
		g.routes().ServeHTTP(w, r)
		return w.Body.String()
	}
	one, two := ask("one"), ask("two")
	if !strings.HasPrefix(one, fmt.Sprint(ownerUID, ` "" "" "`)) || !strings.HasPrefix(two, fmt.Sprint(firstUID, ` "" "" "`)) || strings.Contains(one+two, "fake") {
		t.Fatal(one, two)
	}

	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	sb := newSwitchboard(udp)
	go sb.run()
	conns := map[int]*packetConn{}
	for _, uid := range []int{ownerUID, firstUID} {
		p, err := listenPackets(filepath.Join(workerDir(uid), "udp.sock"), 1)
		if err != nil {
			t.Fatal(err)
		}
		conns[uid] = p
		sb.connect(workerDir(uid))
	}
	for _, p := range conns {
		for range 100 {
			p.mu.Lock()
			ok := p.gate != nil
			p.mu.Unlock()
			if ok {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	// 통로마다 따로 처리되므로, 주인의 이름이 등록된 것을 보고 나서 가로채기를 시도한다.
	registered := func(ufrag string) {
		t.Helper()
		for range 250 {
			sb.mu.Lock()
			ok := sb.ufrags[ufrag] != nil
			sb.mu.Unlock()
			if ok {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s 이름이 등록되지 않음", ufrag)
	}
	conns[ownerUID].announce("v=0\r\na=ice-ufrag:own\r\n")
	registered("own")
	conns[firstUID].announce("v=0\r\na=ice-ufrag:own\r\n") // 남의 이름은 가로챌 수 없다
	conns[firstUID].announce("v=0\r\na=ice-ufrag:kim\r\n") // 같은 통로는 순서대로 처리된다
	registered("kim")
	for uid, ufrag := range map[int]string{ownerUID: "own", firstUID: "kim"} {
		c, err := net.DialUDP("udp4", nil, udp.LocalAddr().(*net.UDPAddr))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		name := ufrag + ":peer"
		stun := append([]byte{0, 1, 0, byte(4 + (len(name)+3)&^3), 0x21, 0x12, 0xA4, 0x42, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 0, 6, 0, byte(len(name))}, name...)
		stun = append(stun, make([]byte, (4-len(name)%4)%4)...)
		c.Write([]byte("stranger")) // STUN 전에는 아무 데도 가지 않는다
		c.Write(stun)
		c.Write([]byte("media"))
		b := make([]byte, 100)
		for _, want := range []string{string(stun), "media"} {
			for i := 0; len(conns[uid].in) == 0; i++ { // ReadFrom은 끝없이 기다린다
				if i == 250 {
					t.Fatalf("%s: 패킷이 오지 않음", ufrag)
				}
				time.Sleep(20 * time.Millisecond)
			}
			n, from, _ := conns[uid].ReadFrom(b)
			if string(b[:n]) != want || from.String() != c.LocalAddr().String() {
				t.Fatalf("%s: %q %v", ufrag, b[:n], from)
			}
			conns[uid].WriteTo([]byte("back"), from)
			c.SetReadDeadline(time.Now().Add(2 * time.Second))
			if n, err := c.Read(b); err != nil || string(b[:n]) != "back" {
				t.Fatal(err)
			}
		}
	}
}

func TestQR(t *testing.T) {
	code, err := qr.Encode("otpauth://totp/x?secret=ABC", qr.L)
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(drawQR(code), "\n"); lines != (code.Size+5)/2 {
		t.Errorf("%d줄", lines)
	}
}

// 로그인을 꺼 두면 계정 명령은 아무것도 바꾸지 않고 거절해야 한다.
func TestAccountsNeedLogin(t *testing.T) {
	cfg := &Config{Auth: false}
	users, err := newUsers(cfg, filepath.Join(t.TempDir(), "users.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, w, _ := os.Pipe()
	defer r.Close()
	defer w.Close()
	g := &Gate{cfg: cfg, users: users, auth: newAuth(cfg, users), notify: w}
	rec := httptest.NewRecorder()
	g.adminRoutes().ServeHTTP(rec, httptest.NewRequest("POST", "/user/add?name=kim", strings.NewReader("long-password")))
	if rec.Code != 409 || users.many() {
		t.Fatalf("로그인이 꺼졌는데 계정이 추가됨: %d %s", rec.Code, rec.Body)
	}
}

// 업데이트한 뒤 캐시에 남은 옛 app.js가 새 index.html과 섞이면 화면이 나오지 않는다.
func TestWebFilesDoNotMix(t *testing.T) {
	h := testGate(testAuth()).routes()
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w := get("/")
	_, version := webPage()
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("첫 화면: %d %v", w.Code, w.Header())
	}
	for _, f := range []string{"app.js", "style.css"} {
		if !strings.Contains(w.Body.String(), `"`+f+"?v="+version+`"`) {
			t.Errorf("%s 주소에 버전이 없음", f)
		}
		want, _ := webFiles.ReadFile("web/" + f)
		if got := get("/" + f + "?v=" + version); got.Code != 200 || !bytes.Equal(got.Body.Bytes(), want) || got.Header().Get("CDN-Cache-Control") != "no-store" {
			t.Errorf("%s: %d %v", f, got.Code, got.Header())
		}
	}
}

// 화면 코드가 찾는 요소가 index.html에 모두 있어야 한다. 하나라도 없으면 거기서 멈춘다.
func TestWebElementsExist(t *testing.T) {
	js, _ := webFiles.ReadFile("web/app.js")
	page, _ := webPage()
	for _, m := range regexp.MustCompile(`\$\('([a-z0-9-]+)'\)`).FindAllSubmatch(js, -1) {
		if !bytes.Contains(page, []byte(`id="`+string(m[1])+`"`)) {
			t.Errorf("index.html에 %s가 없음", m[1])
		}
	}
}

func TestExposed(t *testing.T) {
	r := rect{0, 0, 100, 100}
	for _, c := range []struct {
		above []rect
		want  int
	}{
		{nil, 10000},
		{[]rect{{200, 0, 50, 50}}, 10000},
		{[]rect{{-10, -10, 200, 200}}, 0},
		{[]rect{{0, 0, 50, 100}, {50, 0, 50, 100}}, 0},
		{[]rect{{25, 25, 50, 50}}, 7500},
		{[]rect{{0, 0, 60, 60}, {40, 40, 60, 60}}, 10000 - 3600 - 3600 + 400},
	} {
		if got := exposed(r, c.above); got != c.want {
			t.Errorf("exposed(%v) = %d, 기대 %d", c.above, got, c.want)
		}
	}
}

func TestArrange(t *testing.T) {
	// 넓은 화면에서는 가려진 창들이 빈자리로 가고, 보이던 창은 그대로 있다.
	wins := []rect{{420, 60, 380, 560}, {440, 80, 380, 560}, {400, 30, 500, 640}}
	if top := arrange(1920, 1000, wins); top != -1 || wins[2] != (rect{400, 30, 500, 640}) {
		t.Fatalf("%v %v", top, wins)
	}
	for i, r := range wins {
		if exposed(r, wins[i+1:])*2 < r.area() || lost(r, 1920, 1000, 1) {
			t.Errorf("%d번 창이 아직 가려짐: %v", i, wins)
		}
	}
	// 좁은 화면에서는 옮기지 않고 가장 아래 창을 올린다.
	small := []rect{{0, 0, 390, 640}, {0, 0, 390, 640}, {0, 0, 390, 640}}
	if top := arrange(400, 700, small); top != 0 || small[0] != small[1] {
		t.Errorf("%d %v", top, small)
	}
}

func TestLost(t *testing.T) {
	for r, want := range map[rect]bool{
		{0, 0, 390, 640}: false, {-300, 10, 390, 640}: false, {1204, 10, 390, 640}: true, {-360, 10, 390, 640}: true, {1250, 10, 390, 640}: true,
		{100, 690, 390, 640}: true, {100, -40, 390, 640}: true, {5, 5, 20, 20}: false,
	} {
		if got := lost(r, 1280, 712, 1); got != want {
			t.Errorf("lost(%v) = %v", r, got)
		}
	}
}

func TestLostScaled(t *testing.T) { // 크게 그리는 화면에서는 같은 픽셀이 더 작게 보인다
	if r := (rect{2440, 300, 760, 1120}); lost(r, 2560, 1440, 1) || !lost(r, 2560, 1440, 2) {
		t.Error("배율을 따지지 않음")
	}
}

func TestNewlyHidden(t *testing.T) {
	big, chat := window{1, false, rect{0, 0, 500, 700}}, window{2, false, rect{10, 10, 380, 600}}
	told := func(screen int, all ...window) (n int) {
		was := map[xproto.Window]int{}
		for range 10 {
			if newlyHidden(all, was, screen) {
				n++
			}
		}
		return n
	}
	if told(1920*1080, big, chat) != 0 {
		t.Error("보이는 창을 숨었다고 함")
	}
	if n := told(1920*1080, chat, big); n != 1 {
		t.Errorf("덮인 창은 한 번만 알려야 함: %d", n)
	}
	if told(500*700, chat, big) != 0 {
		t.Error("화면을 채운 창에 덮인 것은 알리지 않아야 함")
	}
	chat.hidden = true
	if told(1920*1080, chat, big) != 1 {
		t.Error("최소화한 창을 알리지 않음")
	}
	big.hidden = true
	if told(1920*1080, chat, big) != 0 {
		t.Error("모두 최소화하면 Chrome으로 돌아가므로 알리지 않아야 함")
	}
}

func TestScreenDPI(t *testing.T) {
	for in, want := range map[float64]int64{0: 96, 1: 96, 1.1: 96, 1.25: 120, 1.5: 144, 2: 192, 3: 192, -1: 96, math.NaN(): 96, math.Inf(1): 192} {
		if got := screenDPI(in); got != want {
			t.Errorf("screenDPI(%v) = %d, 기대 %d", in, got, want)
		}
	}
}

func TestClientIP(t *testing.T) {
	a := testAuth()
	a.cfg.Proxies, _, _ = parseProxies("172.17.0.1,10.1.0.0/16", nil)
	ask := func(from string, lines ...string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = from
		for _, l := range lines {
			r.Header.Add("X-Forwarded-For", l)
		}
		return a.clientIP(r)
	}
	if got := ask("172.17.0.1:5", "1.1.1.1"); got != "172.17.0.1" {
		t.Errorf("TRUST_PROXY가 꺼졌는데 믿음: %s", got)
	}
	a.cfg.TrustProxy = true
	for _, c := range []struct {
		from  string
		lines []string
		want  string
	}{
		{"172.17.0.1:5", []string{"9.9.9.9, 1.1.1.1"}, "1.1.1.1"},
		{"172.17.0.1:5", []string{"9.9.9.9", "1.1.1.1"}, "1.1.1.1"}, // 프록시가 줄을 따로 붙인다
		{"[::ffff:172.17.0.1]:5", []string{"1.1.1.1"}, "1.1.1.1"},
		{"10.1.2.3:5", []string{"1.1.1.1"}, "1.1.1.1"},
		{"192.168.0.7:5", []string{"1.1.1.1"}, "192.168.0.7"}, // 프록시를 거치지 않은 접속
		{"127.0.0.1:5", []string{"1.1.1.1"}, "127.0.0.1"},     // 컨테이너 안의 앱
		{"172.17.0.1:5", []string{"junk"}, "172.17.0.1"},
		{"172.17.0.1:5", nil, "172.17.0.1"},
	} {
		if got := ask(c.from, c.lines...); got != c.want {
			t.Errorf("%s %q: %s, 기대 %s", c.from, c.lines, got, c.want)
		}
	}
}

func TestParseProxies(t *testing.T) {
	local := func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("172.17.0.1")} }
	for in, want := range map[string]string{"": "[]", "false": "[]", "true": "[172.17.0.1/32]", "true, 10.0.0.5": "[172.17.0.1/32 10.0.0.5/32]", "10.0.0.9/8": "[10.0.0.0/8]"} {
		if got, on, ok := parseProxies(in, local); !ok || on != (want != "[]") || fmt.Sprint(got) != want {
			t.Errorf("%q: %v %v %v", in, got, on, ok)
		}
	}
	if _, _, ok := parseProxies("proxy.example", local); ok {
		t.Error("잘못된 값을 받음")
	}
	dev, gw := defaultGateway("Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\neth0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\neth0\t00000000\t010011AC\t0003\t0\t0\t0\t00000000\n")
	if dev != "eth0" || gw.String() != "172.17.0.1" {
		t.Errorf("%s %s", dev, gw)
	}
}

// 계정 하나를 가진 사람이 자기 계정으로 로그인해 가며 다른 계정을 끝없이 맞혀 볼 수 없어야 한다.
func TestLoginKeepsOtherFailures(t *testing.T) {
	cfg := &Config{Auth: true, Password: "secret"}
	u, _ := newUsers(cfg, filepath.Join(t.TempDir(), "users.json"))
	u.add("kim", "password1")
	a := newAuth(cfg, u)
	try := func(user, pass string, want int) {
		t.Helper()
		if w := post(a, body(user, pass, ""), "application/json"); w.Code != want {
			t.Fatalf("%s/%s: %d, 기대 %d", user, pass, w.Code, want)
		}
	}
	try("kim", "x", 401)
	try("kim", "password1", 200) // 자기가 틀린 것은 지운다
	if len(a.fails) != 0 {
		t.Fatal("자기 실패가 남음")
	}
	for range maxFails - 2 {
		try("", "x", 401)
	}
	try("nobody", "x", 401)
	try("kim", "password1", 200)
	try("", "x", 403)
	try("kim", "password1", 403)
}

// 걸린 시간으로 어떤 아이디가 있는지 알 수 없어야 한다.
func TestLoginTiming(t *testing.T) {
	cfg := &Config{Auth: true, Password: "secret"}
	u, _ := newUsers(cfg, filepath.Join(t.TempDir(), "users.json"))
	u.add("kim", "password1")
	took := func(name string) time.Duration {
		start := time.Now()
		u.check(name, "x")
		return time.Since(start)
	}
	took("kim")
	base := took("nobody")
	for _, name := range []string{"admin", "kim"} {
		if d := took(name); d < base/4 {
			t.Errorf("%s가 너무 빠름: %v (없는 아이디 %v)", name, d, base)
		}
	}
}

func TestOpenPlain(t *testing.T) {
	dir := t.TempDir()
	at := func(n string) string { return filepath.Join(dir, n) }
	must(os.WriteFile(at("file"), []byte("x"), 0o600))
	must(os.Symlink(at("file"), at("link")))
	must(syscall.Mkfifo(at("pipe"), 0o600))
	for name, want := range map[string]bool{"file": true, "link": false, "pipe": false, ".": false} {
		f, err := openPlain(at(name))
		if (err == nil) != want {
			t.Errorf("%s: %v", name, err)
		}
		if f != nil {
			f.Close()
		}
	}
}

func TestAppFor(t *testing.T) {
	for link, want := range map[string]string{"claude://login?x=1": "claude", "https://claude.ai": "", "file:///etc/passwd": "", "claudex://a": ""} {
		a := appFor(link)
		if a.id != want {
			t.Errorf("%s: %q", link, a.id)
		}
		if _, app, ok := checkLink(link, a.scheme); app != (want != "") || ok != (want != "" || strings.HasPrefix(link, "https:")) {
			t.Errorf("%s: %v %v", link, app, ok)
		}
	}
}

// 창을 닫으면 다시 열 때까지 기다리고, 비정상 종료나 설정 변경은 바로 다시 켜야 한다.
func TestChromeReopen(t *testing.T) {
	h := &chromeHost{cfg: &Config{}, reopen: make(chan struct{}, 1)}
	if !h.open("https://a") || h.link != "https://a" {
		t.Error("꺼져 있을 때 주소를 기억하지 않음")
	}
	if h.waitReopen(errCode, time.Hour) || h.waitReopen(nil, time.Second) {
		t.Error("비정상 종료를 닫은 것으로 봄")
	}
	h.restart = true
	if !h.waitReopen(errCode, time.Second) || h.restart {
		t.Error("설정 변경을 처리하지 않음")
	}
	done := make(chan bool)
	go func() { done <- h.waitReopen(nil, time.Hour) }()
	for h.mu.Lock(); !h.closed; h.mu.Lock() {
		h.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	h.mu.Unlock()
	if !h.open("https://b") || !<-done || h.link != "https://b" || h.closed {
		t.Error("닫힌 Chrome을 다시 켜지 않음")
	}
}
