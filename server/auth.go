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

type session struct {
	uid int
	exp time.Time
}

type Auth struct {
	cfg      *Config
	users    *Users
	mu       sync.Mutex
	sessions map[string]session
	fails    map[string]*failure
	failFile string             // 비어 있으면 저장하지 않는다
	onEnd    func(token string) // 세션이 끝났다
	warn     sync.Once
}

func newAuth(cfg *Config, users *Users) *Auth {
	a := &Auth{cfg: cfg, users: users, sessions: map[string]session{}, fails: map[string]*failure{}}
	go func() {
		for range time.Tick(10 * time.Minute) {
			a.mu.Lock()
			for k, v := range a.sessions {
				if time.Now().After(v.exp) {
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

// who는 로그인한 계정의 번호를 돌려준다. 로그인을 껐으면 모두 기본 계정이다.
func (a *Auth) who(r *http.Request) (uid int, ok bool) {
	if !a.cfg.Auth {
		return ownerUID, true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, found := a.sessions[a.token(r)]
	return s.uid, found && time.Now().Before(s.exp)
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
	_, ok := a.who(r)
	_, version := webPage()
	reply(w, 200, map[string]any{"auth": a.cfg.Auth, "ok": ok, "user": a.cfg.Username != "" || a.users.many(), "v": version})
}

// isBlocked는 a.mu를 잡고 부른다.
func (a *Auth) isBlocked(key string) bool { f := a.fails[key]; return f != nil && f.Blocked }

// otpKey는 한 계정의 인증 번호를 여러 주소에서 나눠 맞혀 보는 것을 막는다.
func otpKey(name string) string { return "2fa:" + name }

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	// JSON만 받으면 다른 사이트의 폼으로는 로그인 요청을 보낼 수 없다.
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		reply(w, 415, map[string]any{"error": "json"})
		return
	}
	var in struct{ User, Password, Code string }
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
	// 막힌 주소는 비밀번호가 맞아도 들어올 수 없다. 맞았는지도 알려 주지 않는다.
	refuse := func() {
		log.Printf(tr("차단된 주소의 로그인 시도 (%s)", "Login attempt from a blocked address (%s)"), ip)
		reply(w, 403, map[string]any{"error": "blocked", "ip": key})
	}
	a.mu.Lock()
	blocked := a.isBlocked(key)
	a.mu.Unlock()
	if blocked {
		refuse()
		return
	}
	acc, good := a.users.check(in.User, in.Password)

	a.mu.Lock()
	if a.isBlocked(key) { // 확인하는 사이에 막혔다
		a.mu.Unlock()
		refuse()
		return
	}
	otp := otpKey(acc.Name)
	reason := "wrong"
	if good && acc.TOTP != "" {
		switch {
		case a.isBlocked(otp):
			a.mu.Unlock()
			log.Printf(tr("2단계 인증이 잠긴 계정의 로그인 시도 (%s, %s)", "Login attempt with locked two-step verification (%s, %s)"), ip, acc.Name)
			reply(w, 403, map[string]any{"error": "otp-blocked", "key": otp})
			return
		case strings.TrimSpace(in.Code) == "":
			a.mu.Unlock()
			reply(w, 401, map[string]any{"error": "otp"})
			return
		case !a.users.useCode(acc.UID, acc.TOTP, in.Code):
			good, reason = false, "otp-wrong"
			if a.fail(otp, maxCodeFails) == 0 {
				log.Printf(tr("차단 (%s) 풀려면: remote-browser unblock %s", "Blocked (%s) To unblock: remote-browser unblock %s"), otp, otp)
			}
		}
	}
	if !good {
		left := a.fail(key, maxFails)
		a.mu.Unlock()
		if reason == "wrong" {
			log.Printf(tr("로그인 실패 (%s, %d/%d회)", "Login failed (%s, %d/%d)"), ip, maxFails-left, maxFails)
		} else {
			log.Printf(tr("로그인 실패 (%s, %s, 인증 번호 틀림, %d/%d회)", "Login failed (%s, %s, wrong verification code, %d/%d)"), ip, acc.Name, maxFails-left, maxFails)
		}
		if left == 0 {
			log.Printf(tr("차단 (%s) 풀려면: remote-browser unblock %s", "Blocked (%s) To unblock: remote-browser unblock %s"), key, key)
			reply(w, 403, map[string]any{"error": "blocked", "ip": key})
			return
		}
		reply(w, 401, map[string]any{"error": reason, "left": left})
		return
	}
	if a.fails[key] != nil || a.fails[otp] != nil {
		delete(a.fails, key)
		delete(a.fails, otp)
		a.save()
	}
	b := make([]byte, 32)
	rand.Read(b)
	tok := hex.EncodeToString(b)
	a.sessions[tok] = session{acc.UID, time.Now().Add(sessionTTL)}
	a.mu.Unlock()
	log.Printf(tr("로그인 성공 (%s)", "Login succeeded (%s)"), a.label(ip, acc.UID))
	a.setCookie(w, r, tok, int(sessionTTL.Seconds()))
	reply(w, 200, map[string]any{"ok": true})
}

// label은 기록에 남길 접속자다. 계정이 여럿이면 아이디도 적는다.
func (a *Auth) label(ip string, uid int) string {
	if list := a.users.list(); len(list) > 1 {
		for _, u := range list {
			if u.UID == uid {
				return ip + ", " + u.Name
			}
		}
	}
	return ip
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	tok := a.token(r)
	a.mu.Lock()
	s, found := a.sessions[tok]
	delete(a.sessions, tok)
	a.mu.Unlock()
	if found {
		log.Printf(tr("로그아웃 (%s)", "Logged out (%s)"), a.label(a.clientIP(r), s.uid))
		if a.onEnd != nil {
			a.onEnd(tok)
		}
	}
	a.setCookie(w, r, "", -1)
	reply(w, 200, map[string]any{"ok": true})
}

// drop은 계정을 지우거나 비밀번호, 2단계 인증을 바꿨을 때 그 계정의 로그인을 모두 끊는다.
func (a *Auth) drop(uid int) {
	var gone []string
	a.mu.Lock()
	for tok, s := range a.sessions {
		if s.uid == uid {
			gone = append(gone, tok)
			delete(a.sessions, tok)
		}
	}
	a.mu.Unlock()
	for _, tok := range gone {
		if a.onEnd != nil {
			a.onEnd(tok)
		}
	}
}

func (a *Auth) setCookie(w http.ResponseWriter, r *http.Request, v string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: v, Path: "/", MaxAge: age, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r, a.cfg)})
}

func isHTTPS(r *http.Request, cfg *Config) bool {
	return r.TLS != nil || (cfg.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https")
}
