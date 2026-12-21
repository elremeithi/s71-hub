// Package relay implements the Syncking relay protocol (server and line helpers).
//
// The relay never sees plaintext: peers run TLS end-to-end through it.
//
//	REGISTER <device>            control connection; relay pushes "INCOMING <token> <from>"
//	CONNECT <target> <from>      dialer; relay answers "OK" once the target accepted
//	ACCEPT <token>               target's data connection; relay answers "OK"
package relay

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"time"
)

// ReadLine reads one '\n'-terminated line byte-by-byte so no payload bytes
// after the line are consumed (TLS starts right after it).
func ReadLine(c net.Conn, max int) (string, error) {
	var b []byte
	one := make([]byte, 1)
	for len(b) < max {
		if _, err := c.Read(one); err != nil {
			return "", err
		}
		if one[0] == '\n' {
			return strings.TrimSpace(string(b)), nil
		}
		b = append(b, one[0])
	}
	return "", errors.New("line too long")
}

type Server struct {
	mu       sync.Mutex
	ctrl     map[string]net.Conn
	waiting  map[string]chan net.Conn
	Sessions int64
	Bytes    int64
	MaxRate  int // bytes/sec per session, 0 = unlimited
}

func NewServer() *Server {
	return &Server{ctrl: map[string]net.Conn{}, waiting: map[string]chan net.Conn{}}
}

func (s *Server) Serve(ln net.Listener) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go s.handle(c)
	}
}

func (s *Server) Stats() (devices int, sessions int64, bytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.ctrl), s.Sessions, s.Bytes
}

func (s *Server) handle(c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(20 * time.Second))
	line, err := ReadLine(c, 256)
	if err != nil {
		c.Close()
		return
	}
	f := strings.Fields(line)
	if len(f) == 0 {
		c.Close()
		return
	}
	switch f[0] {
	case "REGISTER":
		if len(f) != 2 {
			c.Close()
			return
		}
		s.register(f[1], c)
	case "CONNECT":
		if len(f) != 3 {
			c.Close()
			return
		}
		s.connect(f[1], f[2], c)
	case "ACCEPT":
		if len(f) != 2 {
			c.Close()
			return
		}
		s.mu.Lock()
		ch := s.waiting[f[1]]
		delete(s.waiting, f[1])
		s.mu.Unlock()
		if ch == nil {
			c.Close()
			return
		}
		_ = c.SetReadDeadline(time.Time{})
		ch <- c
	default:
		c.Close()
	}
}

func (s *Server) register(dev string, c net.Conn) {
	s.mu.Lock()
	if old := s.ctrl[dev]; old != nil {
		old.Close()
	}
	s.ctrl[dev] = c
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.ctrl[dev] == c {
			delete(s.ctrl, dev)
		}
		s.mu.Unlock()
		c.Close()
	}()
	_, _ = c.Write([]byte("OK\n"))
	for {
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Minute))
		if _, err := ReadLine(c, 64); err != nil { // PING keepalives
			return
		}
	}
}

func (s *Server) connect(target, from string, c net.Conn) {
	s.mu.Lock()
	ctrl := s.ctrl[target]
	tok := make([]byte, 16)
	_, _ = rand.Read(tok)
	token := hex.EncodeToString(tok)
	ch := make(chan net.Conn, 1)
	if ctrl != nil {
		s.waiting[token] = ch
	}
	s.mu.Unlock()
	if ctrl == nil {
		_, _ = c.Write([]byte("ERR not-registered\n"))
		c.Close()
		return
	}
	if _, err := ctrl.Write([]byte("INCOMING " + token + " " + from + "\n")); err != nil {
		_, _ = c.Write([]byte("ERR unreachable\n"))
		c.Close()
		return
	}
	select {
	case other := <-ch:
		_ = c.SetReadDeadline(time.Time{})
		_, _ = c.Write([]byte("OK\n"))
		_, _ = other.Write([]byte("OK\n"))
		s.mu.Lock()
		s.Sessions++
		s.mu.Unlock()
		s.splice(c, other)
	case <-time.After(20 * time.Second):
		s.mu.Lock()
		delete(s.waiting, token)
		s.mu.Unlock()
		_, _ = c.Write([]byte("ERR timeout\n"))
		c.Close()
	}
}

func (s *Server) splice(a, b net.Conn) {
	var wg sync.WaitGroup
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		n, _ := io.Copy(dst, src)
		s.mu.Lock()
		s.Bytes += n
		s.mu.Unlock()
		dst.Close()
		src.Close()
	}
	wg.Add(2)
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
	log.Printf("relay session closed")
}
