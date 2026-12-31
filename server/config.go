package main

import (
	"crypto/rand"
	"encoding/base32"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	Port         int
	DataDir      string
	Auth         bool
	Username     string
	Password     string
	PublicIPs    []string
	LanIP        string // 이 서버의 내부망 주소. 관리 명령이 시작할 때 알려 준다
	TurnAPI      string
	TurnID       string
	TurnToken    string
	StartURL     string
	Lang         string
	Encoder      string
	FPS          int
	MaxBitrate   int // kbps
	AudioBitrate int // kbps
	ForceHTTPS   bool
	TLSCert      string
	TLSKey       string
	TrustProxy   bool
	Proxies      []netip.Prefix // X-Forwarded-For를 믿을 프록시
	ChromeFlags  []string
	ChromeGPU    bool
	Apps         bool
	Files        bool
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def, lo, hi int) int {
	s := env(k, "")
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < lo || v > hi {
		log.Fatalf(tr("%s=%q 값이 잘못되었습니다 (%d~%d 사이의 숫자)", "%s=%q is not valid (use a number from %d to %d)"), k, s, lo, hi)
	}
	return v
}

// 오타가 조용히 로그인을 꺼 버리지 않도록 알 수 없는 값은 거부한다.
func envBool(k string, def bool) bool {
	switch s := strings.ToLower(env(k, "")); s {
	case "":
		return def
	case "1", "true", "on", "yes":
		return true
	case "0", "false", "off", "no":
		return false
	default:
		log.Fatalf(tr("%s=%q 값이 잘못되었습니다 (true 또는 false)", "%s=%q is not valid (use true or false)"), k, s)
		return def
	}
}

// loadConfig는 설정을 읽는다. 비밀번호와 키는 문지기(gate)만 받는다.
func loadConfig(gate bool) *Config {
	c := &Config{
		Port:         envInt("PORT", 8080, 1, 65535),
		DataDir:      env("DATA_DIR", "/data"),
		Auth:         envBool("AUTH", true),
		StartURL:     env("START_URL", "https://www.google.com"),
		Lang:         env("BROWSER_LANG", "ko"),
		Encoder:      env("ENCODER", "auto"),
		FPS:          envInt("FPS", 60, 5, 120),
		MaxBitrate:   envInt("MAX_BITRATE", 12000, 500, 100000),
		AudioBitrate: envInt("AUDIO_BITRATE", 160, 16, 510),
		ForceHTTPS:   envBool("FORCE_HTTPS", false),
		TLSCert:      env("TLS_CERT", ""),
		TLSKey:       env("TLS_KEY", ""),
		ChromeFlags:  strings.Fields(env("CHROME_FLAGS", "")),
		ChromeGPU:    envBool("CHROME_GPU", false),
		Apps:         envBool("APPS", true),
	}
	proxies, on, ok := parseProxies(env("TRUST_PROXY", ""), hostAddrs)
	if !ok {
		log.Fatalf(tr("TRUST_PROXY=%q 값이 잘못되었습니다 (true, false 또는 프록시 주소)", "TRUST_PROXY=%q is not valid (use true, false or the proxy's address)"), env("TRUST_PROXY", ""))
	}
	c.Proxies, c.TrustProxy = proxies, on
	for _, ip := range strings.Split(env("PUBLIC_IP", ""), ",") {
		if ip = strings.TrimSpace(ip); ip != "" {
			c.PublicIPs = append(c.PublicIPs, ip)
		}
	}
	if ip := net.ParseIP(env("LAN_IP", "")).To4(); ip != nil && ip.IsPrivate() {
		c.LanIP = ip.String()
	}
	// 앱은 명령을 실행할 수 있으므로 로그인 없이는 열어 주지 않는다.
	c.Apps = c.Apps && c.Auth && os.Getenv("APPS_READY") == "1"
	c.Files = c.Auth && os.Getenv("FILES_READY") == "1"
	if !gate {
		return c
	}
	c.Username, c.Password = env("LOGIN_USER", ""), takeSecret("PASSWORD")
	c.TurnAPI, c.TurnID, c.TurnToken = env("TURN_API", "https://rtc.live.cloudflare.com"), env("TURN_KEY_ID", ""), takeSecret("TURN_KEY_API_TOKEN")
	if f := env("PASSWORD_FILE", ""); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			log.Fatalf(tr("PASSWORD_FILE을 읽을 수 없습니다: %v", "Could not read PASSWORD_FILE: %v"), err)
		}
		c.Password = strings.TrimRight(string(b), "\r\n")
	}
	if c.Auth && c.Password == "" {
		c.Password = generatedPassword(filepath.Join(c.DataDir, "password"))
	}
	return c
}

func generatedPassword(path string) string {
	pw := ""
	if b, err := os.ReadFile(path); err == nil {
		pw = strings.TrimSpace(string(b))
	}
	if pw == "" {
		b := make([]byte, 10)
		rand.Read(b)
		pw = strings.ToLower(base32.StdEncoding.EncodeToString(b))
		if err := os.WriteFile(path, []byte(pw+"\n"), 0o600); err != nil {
			log.Printf(tr("생성한 비밀번호를 저장하지 못했습니다: %v", "Could not save the generated password: %v"), err)
		}
	}
	log.Printf("==============================================")
	log.Print(tr("  PASSWORD를 지정하지 않아 자동 생성했습니다", "  PASSWORD is not set, so one was generated"))
	log.Printf(tr("  로그인 비밀번호: %s", "  Login password: %s"), pw)
	log.Printf("==============================================")
	return pw
}
