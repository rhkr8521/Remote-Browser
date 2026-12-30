package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testAuth() *Auth { return newAuth(&Config{Auth: true, Password: "secret"}) }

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
	if a.ok(r) {
		t.Fatal("쿠키 없이 통과함")
	}
	r.AddCookie(w.Result().Cookies()[0])
	if !a.ok(r) {
		t.Fatal("로그인한 세션이 거부됨")
	}
	a.logout(httptest.NewRecorder(), r)
	if a.ok(r) {
		t.Fatal("로그아웃 후에도 통과함")
	}
}

func TestLoginLockout(t *testing.T) {
	a := testAuth()
	for i := 0; i < freeTries; i++ {
		if w := post(a, `{"password":"x"}`, "application/json"); w.Code != 401 {
			t.Fatal(i, w.Code)
		}
	}
	if w := post(a, `{"password":"secret"}`, "application/json"); w.Code != 429 {
		t.Fatalf("잠금 중 로그인이 처리됨: %d", w.Code)
	}
}

func TestWebSocketNeedsLogin(t *testing.T) {
	s := &Server{cfg: &Config{Auth: true}, auth: testAuth()}
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, httptest.NewRequest("GET", "/ws", nil))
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

func TestRateControl(t *testing.T) {
	clock := time.Now()
	r := newRateControl(12000)
	r.now = func() time.Time { return clock }
	var seq, lost uint32
	run := func(secs int, loss, rtt, recv float64) int {
		for i := 0; i < secs; i++ {
			seq += 1000
			lost += uint32(1000 * loss)
			r.onReport(seq, lost)
			for j := 0; j < 10; j++ {
				clock = clock.Add(100 * time.Millisecond)
				r.onProbe(rtt, recv)
			}
		}
		return r.get()
	}
	if v := run(20, 0.03, 20, 8000); v != 12000 {
		t.Fatalf("3%% 손실에서 화질이 유지되어야 함: %d", v)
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
