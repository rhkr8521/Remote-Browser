package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	cookieName = "rb_session"
	sessionTTL = 7 * 24 * time.Hour
)

type Auth struct {
	cfg      *Config
	mu       sync.Mutex
	sessions map[string]time.Time
	fails    map[string]*failure
	failFile string // 비어 있으면 저장하지 않는다
	onLogout func(token string)
	warn     sync.Once
}

func newAuth(cfg *Config) *Auth {
	a := &Auth{cfg: cfg, sessions: map[string]time.Time{}, fails: map[string]*failure{}}
	go func() {
		for range time.Tick(10 * time.Minute) {
			a.mu.Lock()
			for k, v := range a.sessions {
				if time.Now().After(v) {
					delete(a.sessions, k)
				}
			}
			a.forget()
			a.mu.Unlock()
		}
	}()
	return a
}

func (a *Auth) token(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

func (a *Auth) ok(r *http.Request) bool {
	if !a.cfg.Auth {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, found := a.sessions[a.token(r)]
	return found && time.Now().Before(exp)
}

func (a *Auth) clientIP(r *http.Request) string {
	if a.cfg.TrustProxy {
		// 앞쪽 값은 사용자가 위조할 수 있으므로 프록시가 붙인 마지막 값을 쓴다.
		parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
			return ip.String()
		}
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func equal(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (a *Auth) status(w http.ResponseWriter, r *http.Request) {
	reply(w, 200, map[string]any{"auth": a.cfg.Auth, "ok": a.ok(r), "user": a.cfg.Username != "", "apps": a.cfg.Apps})
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	// JSON만 받으면 다른 사이트의 폼으로는 로그인 요청을 보낼 수 없다.
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		reply(w, 415, map[string]any{"error": "json"})
		return
	}
	var in struct{ User, Password string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		reply(w, 400, map[string]any{"error": "bad"})
		return
	}
	if !a.cfg.TrustProxy && r.Header.Get("Cf-Connecting-Ip") != "" {
		a.warn.Do(func() {
			log.Print(tr("경고: Cloudflare를 거친 접속이 모두 같은 주소로 보여 한 명이 틀려도 함께 차단됩니다. 설정에서 TRUST_PROXY=true로 바꾸세요.", "Warning: all visitors through Cloudflare share one address, so one person's wrong passwords block everyone. Set TRUST_PROXY=true in the settings."))
		})
	}
	ip := a.clientIP(r)
	key := ipKey(ip)
	userOK := a.cfg.Username == "" || equal(in.User, a.cfg.Username)
	good := equal(in.Password, a.cfg.Password) && userOK

	a.mu.Lock()
	// 막힌 주소는 비밀번호가 맞아도 들어올 수 없다. 맞았는지도 알려 주지 않는다.
	if f := a.fails[key]; f != nil && f.Blocked {
		a.mu.Unlock()
		log.Printf(tr("차단된 주소의 로그인 시도 (%s)", "Login attempt from a blocked address (%s)"), ip)
		reply(w, 403, map[string]any{"error": "blocked", "ip": key})
		return
	}
	if !good {
		left := a.fail(key)
		a.mu.Unlock()
		log.Printf(tr("로그인 실패 (%s, %d/%d회)", "Login failed (%s, %d/%d)"), ip, maxFails-left, maxFails)
		if left == 0 {
			log.Printf(tr("차단 (%s) 풀려면: remote-browser unblock %s", "Blocked (%s) To unblock: remote-browser unblock %s"), key, key)
			reply(w, 403, map[string]any{"error": "blocked", "ip": key})
			return
		}
		reply(w, 401, map[string]any{"error": "wrong", "left": left})
		return
	}
	if _, found := a.fails[key]; found {
		delete(a.fails, key)
		a.save()
	}
	b := make([]byte, 32)
	rand.Read(b)
	tok := hex.EncodeToString(b)
	a.sessions[tok] = time.Now().Add(sessionTTL)
	a.mu.Unlock()
	log.Printf(tr("로그인 성공 (%s)", "Login succeeded (%s)"), ip)
	a.setCookie(w, r, tok, int(sessionTTL.Seconds()))
	reply(w, 200, map[string]any{"ok": true})
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	tok := a.token(r)
	a.mu.Lock()
	_, found := a.sessions[tok]
	delete(a.sessions, tok)
	a.mu.Unlock()
	if found {
		log.Printf(tr("로그아웃 (%s)", "Logged out (%s)"), a.clientIP(r))
		if a.onLogout != nil {
			a.onLogout(tok)
		}
	}
	a.setCookie(w, r, "", -1)
	reply(w, 200, map[string]any{"ok": true})
}

func (a *Auth) setCookie(w http.ResponseWriter, r *http.Request, v string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: v, Path: "/", MaxAge: age, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r, a.cfg)})
}

func isHTTPS(r *http.Request, cfg *Config) bool {
	return r.TLS != nil || (cfg.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https")
}
