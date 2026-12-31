package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 영상은 포트 하나로 들어오지만 계정마다 다른 프로세스가 처리한다. 문지기(gate)가 패킷을 보고
// 어느 계정의 연결인지 찾아 유닉스 소켓으로 넘긴다. WebRTC 연결을 시작하는 패킷(STUN)에는
// 서버가 answer에 적어 준 이름(ufrag)이 들어 있으므로, 계정 쪽에서 그 이름을 미리 알려 준다.
const (
	frameData  = 0 // 주소 6바이트 + 패킷
	frameUfrag = 1 // 이름
	addrLen    = 6
	maxPacket  = 2048
	routeTTL   = 2 * time.Minute
	maxUfrags  = 128 // 계정 하나가 기억시킬 수 있는 이름의 수
)

func putAddr(b []byte, a netip.AddrPort) {
	ip := a.Addr().Unmap().As4()
	copy(b, ip[:])
	binary.BigEndian.PutUint16(b[4:], a.Port())
}

func getAddr(b []byte) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[:4])), binary.BigEndian.Uint16(b[4:]))
}

// stunUfrag는 STUN 연결 요청에서 받는 쪽의 이름을 꺼낸다.
func stunUfrag(b []byte) string {
	if len(b) < 20 || b[0] != 0 || b[1] != 1 || binary.BigEndian.Uint32(b[4:]) != 0x2112A442 {
		return ""
	}
	for b = b[20:]; len(b) >= 4; {
		kind, n := binary.BigEndian.Uint16(b), int(binary.BigEndian.Uint16(b[2:]))
		if len(b) < 4+n {
			return ""
		}
		if kind == 0x0006 {
			mine, _, _ := strings.Cut(string(b[4:4+n]), ":")
			return mine
		}
		b = b[min(len(b), 4+(n+3)&^3):]
	}
	return ""
}

/* ---------- 문지기 쪽 ---------- */

type route struct {
	link *link
	seen time.Time
}

type switchboard struct {
	udp    *net.UDPConn
	mu     sync.Mutex
	routes map[netip.AddrPort]*route
	ufrags map[string]*link
}

// link는 계정 프로세스 하나와 이어진 통로다. 프로세스가 다시 시작되면 다시 잇는다.
type link struct {
	sb     *switchboard
	dir    string
	out    chan []byte
	ufrags []string
	done   chan struct{}
}

func newSwitchboard(udp *net.UDPConn) *switchboard {
	return &switchboard{udp: udp, routes: map[netip.AddrPort]*route{}, ufrags: map[string]*link{}}
}

func (sb *switchboard) connect(dir string) *link {
	l := &link{sb: sb, dir: dir, out: make(chan []byte, 512), done: make(chan struct{})}
	go l.run()
	return l
}

func (l *link) close() {
	close(l.done)
	l.sb.forget(l)
}

func (sb *switchboard) forget(l *link) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	for a, r := range sb.routes {
		if r.link == l {
			delete(sb.routes, a)
		}
	}
	for _, u := range l.ufrags {
		if sb.ufrags[u] == l {
			delete(sb.ufrags, u)
		}
	}
	l.ufrags = nil
}

// find는 패킷을 보낼 계정을 찾는다. 처음 보는 주소는 STUN 요청의 이름으로만 받아 준다.
func (sb *switchboard) find(from netip.AddrPort, b []byte) *link {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if u := stunUfrag(b); u != "" { // 같은 주소로 새 연결을 시작했을 수 있다
		if l := sb.ufrags[u]; l != nil {
			sb.routes[from] = &route{l, time.Now()}
			return l
		}
	}
	if r := sb.routes[from]; r != nil {
		r.seen = time.Now()
		return r.link
	}
	return nil
}

func (sb *switchboard) learn(l *link, to netip.AddrPort) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if r := sb.routes[to]; r == nil {
		sb.routes[to] = &route{l, time.Now()}
	} else if r.link == l {
		r.seen = time.Now()
	}
}

func (sb *switchboard) register(l *link, ufrag string) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if ufrag == "" || sb.ufrags[ufrag] != nil {
		return
	}
	sb.ufrags[ufrag] = l
	if l.ufrags = append(l.ufrags, ufrag); len(l.ufrags) > maxUfrags {
		delete(sb.ufrags, l.ufrags[0])
		l.ufrags = l.ufrags[1:]
	}
}

func (sb *switchboard) sweep() {
	for range time.Tick(30 * time.Second) {
		sb.mu.Lock()
		for a, r := range sb.routes {
			if time.Since(r.seen) > routeTTL {
				delete(sb.routes, a)
			}
		}
		sb.mu.Unlock()
	}
}

func (sb *switchboard) run() {
	go sb.sweep()
	b := make([]byte, maxPacket)
	for {
		n, from, err := sb.udp.ReadFromUDPAddrPort(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		if l := sb.find(from, b[:n]); l != nil {
			f := make([]byte, 1+addrLen+n)
			putAddr(f[1:], from)
			copy(f[1+addrLen:], b[:n])
			select {
			case l.out <- f:
			default: // 한 계정이 멈춰도 다른 계정의 영상은 계속 나가야 한다
			}
		}
	}
}

func (l *link) run() {
	for {
		select {
		case <-l.done:
			return
		default:
		}
		c, err := net.Dial("unixpacket", filepath.Join(l.dir, "udp.sock"))
		if err != nil {
			time.Sleep(300 * time.Millisecond)
			continue
		}
		stop := make(chan struct{})
		go func() {
			for {
				select {
				case f := <-l.out:
					c.Write(f)
				case <-l.done:
					c.Close()
					return
				case <-stop:
					return
				}
			}
		}()
		l.read(c)
		close(stop)
		c.Close()
		l.sb.forget(l)
	}
}

func (l *link) read(c net.Conn) {
	b := make([]byte, maxPacket)
	for {
		n, err := c.Read(b)
		if err != nil || n == 0 {
			return
		}
		switch {
		case b[0] == frameUfrag:
			l.sb.register(l, string(b[1:n]))
		case b[0] == frameData && n > 1+addrLen:
			to := getAddr(b[1:])
			l.sb.learn(l, to)
			l.sb.udp.WriteToUDPAddrPort(b[1+addrLen:n], to)
		}
	}
}

// serveTCP는 UDP가 막힌 곳에서 TCP로 온 영상 연결을 계정에 잇는다.
func (sb *switchboard) serveTCP(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go sb.join(c.(*peekConn))
	}
}

func (sb *switchboard) join(c *peekConn) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	h, err := c.r.Peek(2)
	if err != nil {
		return
	}
	b, err := c.r.Peek(2 + int(binary.BigEndian.Uint16(h)))
	if err != nil {
		return
	}
	c.SetReadDeadline(time.Time{})
	sb.mu.Lock()
	l := sb.ufrags[stunUfrag(b[2:])]
	sb.mu.Unlock()
	if l == nil {
		return
	}
	w, err := net.Dial("unix", filepath.Join(l.dir, "tcp.sock"))
	if err != nil {
		return
	}
	defer w.Close()
	var head [2 * addrLen]byte
	putAddr(head[:], c.RemoteAddr().(*net.TCPAddr).AddrPort())
	putAddr(head[addrLen:], c.LocalAddr().(*net.TCPAddr).AddrPort())
	if _, err := w.Write(head[:]); err != nil {
		return
	}
	go func() {
		io.Copy(w, c)
		w.Close()
	}()
	io.Copy(c, w)
}

/* ---------- 계정 쪽 ---------- */

// packetConn은 문지기를 거치는 UDP 소켓처럼 쓴다.
type packetConn struct {
	port int
	in   chan []byte
	mu   sync.Mutex
	gate net.Conn
}

func listenPackets(path string, port int) (*packetConn, error) {
	ln, err := listenSocket("unixpacket", path)
	if err != nil {
		return nil, err
	}
	p := &packetConn{port: port, in: make(chan []byte, 512)}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				log.Fatal(err)
			}
			p.mu.Lock()
			if p.gate != nil {
				p.gate.Close()
			}
			p.gate = c
			p.mu.Unlock()
			go func() {
				b := make([]byte, maxPacket)
				for {
					n, err := c.Read(b)
					if err != nil || n == 0 {
						return
					}
					if n > 1+addrLen {
						p.in <- append([]byte(nil), b[1:n]...)
					}
				}
			}()
		}
	}()
	return p, nil
}

func (p *packetConn) send(f []byte) error {
	p.mu.Lock()
	c := p.gate
	p.mu.Unlock()
	if c == nil {
		return nil // 문지기가 다시 이을 때까지 잃어버린 패킷으로 친다
	}
	c.Write(f)
	return nil
}

func (p *packetConn) ReadFrom(b []byte) (int, net.Addr, error) {
	f := <-p.in
	return copy(b, f[addrLen:]), net.UDPAddrFromAddrPort(getAddr(f)), nil
}

func (p *packetConn) WriteTo(b []byte, to net.Addr) (int, error) {
	a, ok := to.(*net.UDPAddr)
	if !ok || a.IP.To4() == nil || len(b)+1+addrLen > maxPacket {
		return 0, net.ErrWriteToConnected
	}
	f := make([]byte, 1+addrLen+len(b))
	putAddr(f[1:], a.AddrPort())
	copy(f[1+addrLen:], b)
	return len(b), p.send(f)
}

// announce는 이 연결의 이름을 문지기에 알린다. answer를 보내기 전에 불러야 한다.
func (p *packetConn) announce(sdp string) {
	for _, line := range strings.Split(sdp, "\r\n") {
		if u, ok := strings.CutPrefix(line, "a=ice-ufrag:"); ok {
			p.send(append([]byte{frameUfrag}, u...))
			return
		}
	}
}

func (p *packetConn) Close() error                     { return nil }
func (p *packetConn) LocalAddr() net.Addr              { return &net.UDPAddr{IP: net.IPv4zero, Port: p.port} }
func (p *packetConn) SetDeadline(time.Time) error      { return nil }
func (p *packetConn) SetReadDeadline(time.Time) error  { return nil }
func (p *packetConn) SetWriteDeadline(time.Time) error { return nil }

// mediaConn은 문지기가 넘겨준 TCP 연결이다. 원래 주소를 그대로 보여 준다.
type mediaConn struct {
	net.Conn
	r             *bufio.Reader
	remote, local net.Addr
}

func (c *mediaConn) Read(b []byte) (int, error) { return c.r.Read(b) }
func (c *mediaConn) RemoteAddr() net.Addr       { return c.remote }
func (c *mediaConn) LocalAddr() net.Addr        { return c.local }

func listenMedia(path string, port int) (net.Listener, error) {
	ln, err := listenUnix(path)
	if err != nil {
		return nil, err
	}
	m := &chanListener{&net.TCPAddr{IP: net.IPv4zero, Port: port}, make(chan net.Conn)}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				log.Fatal(err)
			}
			go func() {
				var head [2 * addrLen]byte
				c.SetReadDeadline(time.Now().Add(5 * time.Second))
				if _, err := io.ReadFull(c, head[:]); err != nil {
					c.Close()
					return
				}
				c.SetReadDeadline(time.Time{})
				m.ch <- &mediaConn{c, bufio.NewReader(c), net.TCPAddrFromAddrPort(getAddr(head[:])), net.TCPAddrFromAddrPort(getAddr(head[addrLen:]))}
			}()
		}
	}()
	return m, nil
}
