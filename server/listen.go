package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// peekConn은 첫 바이트를 미리 본 뒤 그대로 이어서 읽게 해 준다.
type peekConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekConn) Read(b []byte) (int, error) { return c.r.Read(b) }

type chanListener struct {
	addr net.Addr
	ch   chan net.Conn
}

func (l *chanListener) Accept() (net.Conn, error) {
	c, ok := <-l.ch
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}
func (l *chanListener) Close() error   { return nil }
func (l *chanListener) Addr() net.Addr { return l.addr }

// splitListener는 포트 하나로 들어온 연결을 HTTP(S)와 WebRTC(TCP)로 나눈다.
// WebRTC는 2바이트 길이로 시작하므로 첫 바이트가 0x00~0x05이고, TLS는 0x16이다.
func splitListener(ln net.Listener, tlsCfg *tls.Config) (web, media net.Listener) {
	w := &chanListener{ln.Addr(), make(chan net.Conn)}
	m := &chanListener{ln.Addr(), make(chan net.Conn)}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			go func() {
				p := &peekConn{c, bufio.NewReader(c)}
				c.SetReadDeadline(time.Now().Add(10 * time.Second))
				b, err := p.r.Peek(1)
				if err != nil {
					c.Close()
					return
				}
				c.SetReadDeadline(time.Time{})
				switch {
				case b[0] == 0x16:
					w.ch <- tls.Server(p, tlsCfg)
				case b[0] <= 0x05:
					m.ch <- p
				default:
					w.ch <- p
				}
			}()
		}
	}()
	return w, m
}

func loadTLS(cfg *Config) (*tls.Config, error) {
	crt, key := cfg.TLSCert, cfg.TLSKey
	if crt == "" || key == "" {
		dir := filepath.Join(cfg.DataDir, "tls")
		crt, key = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
		if _, err := os.Stat(key); err != nil {
			if err := selfSigned(dir, crt, key); err != nil {
				return nil, err
			}
		}
	}
	pair, err := tls.LoadX509KeyPair(crt, key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}, nil
}

func selfSigned(dir, crt, key string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	t := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "remote-browser"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{"localhost", "remote-browser"}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return err
	}
	if err := os.WriteFile(crt, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return err
	}
	return os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
}
