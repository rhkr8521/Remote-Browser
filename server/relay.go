package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	turnTTL     = 48 * time.Hour // Cloudflare가 허용하는 최대. 이보다 오래 켜 두면 다시 연결된다
	turnRefresh = 12 * time.Hour
)

type iceServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// Relay는 Cloudflare TURN의 임시 접속 정보를 받아 온다. Cloudflare 터널은 웹페이지만 전달하므로
// 포트를 열 수 없는 서버의 영상은 TURN으로 중계해야 한다. 원래 키는 브라우저에 보내지 않는다.
type Relay struct {
	api, id, token string
	mu             sync.Mutex
	servers        []iceServer
	got, tried     time.Time
}

func newRelay(cfg *Config) *Relay {
	if cfg.TurnID == "" || cfg.TurnToken == "" {
		if cfg.TurnID != cfg.TurnToken {
			log.Print(tr("경고: TURN_KEY_ID와 TURN_KEY_API_TOKEN을 모두 정해야 영상 중계를 쓸 수 있습니다.", "Warning: set both TURN_KEY_ID and TURN_KEY_API_TOKEN to relay video."))
		}
		return nil
	}
	return &Relay{api: cfg.TurnAPI, id: cfg.TurnID, token: cfg.TurnToken}
}

func (r *Relay) get() []iceServer {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.got) > turnRefresh && time.Since(r.tried) > 10*time.Second {
		r.tried = time.Now()
		if s, err := r.fetch(); err != nil {
			log.Printf(tr("Cloudflare TURN 접속 정보를 받지 못했습니다: %v", "Could not get Cloudflare TURN credentials: %v"), err)
		} else {
			r.servers, r.got = s, time.Now()
		}
	}
	if time.Since(r.got) > turnTTL-time.Hour {
		return nil
	}
	return r.servers
}

func (r *Relay) fetch() ([]iceServer, error) {
	body, _ := json.Marshal(map[string]any{"ttl": int(turnTTL.Seconds())})
	req, err := http.NewRequest("POST", r.api+"/v1/turn/keys/"+url.PathEscape(r.id)+"/credentials/generate-ice-servers", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")
	c := http.Client{Timeout: 5 * time.Second}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return nil, fmt.Errorf(tr("응답 %d. 키를 확인하세요", "status %d, check the keys"), res.StatusCode)
	}
	var out struct{ IceServers []iceServer }
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out); err != nil {
		return nil, err
	}
	if s := pickServers(out.IceServers); len(s) > 0 {
		return s, nil
	}
	return nil, errors.New(tr("쓸 수 있는 서버가 없습니다", "no usable servers"))
}

// pickServers는 종류마다 하나씩만 남긴다. 많으면 연결이 느려진다.
// UDP가 막힌 곳에서도 되도록 443번 포트의 TLS를 함께 둔다.
func pickServers(in []iceServer) []iceServer {
	kind := func(u string) string {
		switch {
		case strings.HasPrefix(u, "stun:"):
			return "stun"
		case strings.HasPrefix(u, "turn:") && !strings.Contains(u, "transport=tcp"):
			return "udp"
		case strings.HasPrefix(u, "turns:") && strings.Contains(u, ":443"):
			return "tls"
		}
		return ""
	}
	seen := map[string]bool{"": true}
	var out []iceServer
	for _, s := range in {
		keep := s
		keep.URLs = nil
		for _, u := range s.URLs {
			if k := kind(u); !seen[k] {
				seen[k] = true
				keep.URLs = append(keep.URLs, u)
			}
		}
		if len(keep.URLs) > 0 {
			out = append(out, keep)
		}
	}
	return out
}

func pionServers(in []iceServer) (out []webrtc.ICEServer) {
	for _, s := range in {
		out = append(out, webrtc.ICEServer{URLs: s.URLs, Username: s.Username, Credential: s.Credential})
	}
	return out
}

// byName은 도메인 이름으로 접속했는지 알려 준다. IP로 접속했다면 서버에 바로 닿으므로 중계가 필요 없다.
func byName(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	return host != "localhost" && net.ParseIP(strings.Trim(host, "[]")) == nil
}
