package main

import (
	"bufio"
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

// IME는 조합 중인 글자(한글 등)를 원격 입력창 안에 보여 주는 입력기(ime/im-rb.c)와 이어진다.
type IME struct {
	mu       sync.Mutex
	focused  *imeConn // 입력창에 포커스가 있는 프로그램. 없으면 완성된 글자만 키로 보낸다
	onChange func(bool)
	sending  sync.Mutex
}

type imeConn struct {
	c   net.Conn
	ack chan struct{}
}

func newIME(path string, onChange func(bool)) (*IME, error) {
	ln, err := listenUnix(path)
	if err != nil {
		return nil, err
	}
	m := &IME{onChange: onChange}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				log.Printf(tr("입력기 연결 오류: %v", "Input method connection error: %v"), err)
				return
			}
			go m.serve(&imeConn{c, make(chan struct{}, 1)})
		}
	}()
	return m, nil
}

func (m *IME) focus(to *imeConn, only *imeConn) {
	m.mu.Lock()
	if only != nil && m.focused != only { // 다른 프로그램이 이미 포커스를 가져갔다
		m.mu.Unlock()
		return
	}
	changed := (m.focused != nil) != (to != nil)
	m.focused = to
	m.mu.Unlock()
	if changed {
		m.onChange(to != nil)
	}
}

func (m *IME) ready() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.focused != nil
}

func (m *IME) serve(c *imeConn) {
	defer func() { c.c.Close(); m.focus(nil, c) }()
	in := bufio.NewReaderSize(c.c, 64)
	for {
		b, err := in.ReadByte()
		if err != nil {
			return
		}
		switch b {
		case 'f':
			m.focus(c, nil)
		case 'b':
			m.focus(nil, c)
		case 'k':
			select {
			case c.ack <- struct{}{}:
			default:
			}
		}
	}
}

// send는 입력기가 처리할 때까지 기다린다. 그래야 뒤이어 보내는 키와 순서가 바뀌지 않는다.
func (m *IME) send(kind byte, s string) bool {
	return m.request(kind, oneLine(s), 300*time.Millisecond)
}

// clip은 Wine으로 실행하는 앱의 클립보드에 글자를 넣는다. 명령이 한 줄이라 줄바꿈은 바꿔서 보낸다.
func (m *IME) clip(s string) bool {
	return m.request('v', strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return 1
		case r < 0x20 && r != '\t', r == 0x7f:
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "")), 2*time.Second)
}

func (m *IME) request(kind byte, s string, wait time.Duration) bool {
	if m == nil {
		return false
	}
	m.sending.Lock()
	defer m.sending.Unlock()
	m.mu.Lock()
	c := m.focused
	m.mu.Unlock()
	if c == nil {
		return false
	}
	select {
	case <-c.ack:
	default:
	}
	c.c.SetWriteDeadline(time.Now().Add(wait))
	if _, err := c.c.Write([]byte(string(kind) + s + "\n")); err != nil {
		c.c.Close()
		return false
	}
	select {
	case <-c.ack:
	case <-time.After(wait):
	}
	return true
}

// oneLine은 줄바꿈 같은 제어 문자를 빼고 길이를 제한한다.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if r := []rune(s); len(r) > 500 {
		s = string(r[:500])
	}
	return s
}
