package main

import (
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
)

// parseProxies는 TRUST_PROXY를 읽는다. true면 이 서버에서 실행한 프록시만, 주소나 대역을 적으면 그 프록시를 믿는다.
// 포트는 프록시를 거치지 않고도 열려 있으므로, 아무나 보낸 X-Forwarded-For를 믿으면 로그인 차단을 피할 수 있다.
func parseProxies(v string, local func() []netip.Addr) (list []netip.Prefix, on, ok bool) {
	for _, s := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
		switch strings.ToLower(s) {
		case "0", "false", "off", "no":
			continue
		case "1", "true", "on", "yes":
			on = true
			for _, ip := range local() {
				list = append(list, netip.PrefixFrom(ip, ip.BitLen()))
			}
			continue
		}
		if ip, err := netip.ParseAddr(s); err == nil {
			ip = ip.Unmap()
			list = append(list, netip.PrefixFrom(ip, ip.BitLen()))
		} else if p, err := netip.ParsePrefix(s); err == nil {
			list = append(list, p.Masked())
		} else {
			return nil, false, false
		}
	}
	return list, on || len(list) > 0, true
}

// hostAddrs는 이 서버(호스트)에서 온 접속으로 볼 주소다. 호스트의 프록시가 localhost로 접속하면
// 컨테이너에는 도커 게이트웨이로 보이고, 호스트의 다른 주소로 접속하면 그 주소로 보인다.
func hostAddrs() (list []netip.Addr) {
	for _, s := range strings.Fields(os.Getenv("HOST_IPS")) {
		if ip, err := netip.ParseAddr(s); err == nil {
			list = append(list, ip.Unmap())
		}
	}
	routes, _ := os.ReadFile("/proc/net/route")
	dev, gw := defaultGateway(string(routes))
	// 도커의 가상 랜카드가 아니면(호스트 네트워크) 게이트웨이는 공유기이므로 localhost만 믿는다.
	index, _ := os.ReadFile("/sys/class/net/" + dev + "/ifindex")
	link, _ := os.ReadFile("/sys/class/net/" + dev + "/iflink")
	if len(index) > 0 && string(index) != string(link) {
		return append(list, gw)
	}
	return append(list, netip.MustParseAddr("127.0.0.1"), netip.IPv6Loopback())
}

func defaultGateway(routes string) (dev string, gw netip.Addr) {
	for _, l := range strings.Split(routes, "\n") {
		f := strings.Fields(l)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		if b, err := hex.DecodeString(f[2]); err == nil && len(b) == 4 && f[2] != "00000000" {
			return f[0], netip.AddrFrom4([4]byte{b[3], b[2], b[1], b[0]})
		}
	}
	return "", netip.Addr{}
}

func (a *Auth) clientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	// 앞쪽 값은 접속한 사람이 지어낼 수 있으므로 프록시가 붙인 마지막 값을 쓴다. 프록시가 줄을 따로 붙이기도 한다.
	lines := r.Header.Values("X-Forwarded-For")
	if !a.cfg.TrustProxy || len(lines) == 0 {
		return host
	}
	if !a.fromProxy(host) {
		a.strange.Do(func() {
			log.Printf(tr("믿는 프록시가 아닌 %s에서 보낸 X-Forwarded-For를 무시했습니다. 직접 설치한 프록시라면 설정에 TRUST_PROXY=%s로 적으세요.", "Ignored X-Forwarded-For from %s, which is not a trusted proxy. If it is your own proxy, set TRUST_PROXY=%s in the settings."), host, host)
		})
		return host
	}
	parts := strings.Split(lines[len(lines)-1], ",")
	if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
		return ip.String()
	}
	return host
}

func (a *Auth) fromProxy(host string) bool {
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap().WithZone("")
	for _, p := range a.cfg.Proxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
