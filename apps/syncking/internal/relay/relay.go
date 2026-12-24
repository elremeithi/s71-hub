// Package relay implements the Syncking relay protocol (server and line helpers).
//
// The relay never sees plaintext: peers run TLS end-to-end through it.
//
//	REGISTER <device>            control connection; relay pushes "INCOMING <token> <from>"
//	CONNECT <target> <from>      dialer; relay answers "OK" once the target accepted
//	ACCEPT <token>               target's data connection; relay answers "OK"
package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

// relayIdle ends a relayed connection when nothing passes for this long. Devices ping each other
// every minute, so only a dead one is cut.
const relayIdle = 5 * time.Minute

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
	mu      sync.Mutex
	ctrl    map[string][]net.Conn // a device's control connections, newest last
	waiting map[string]chan net.Conn
	active  int          // connections being relayed now
	total   atomic.Int64 // and since the start
	bytes   atomic.Int64

	// The private server (private.go) sets these; without them anyone may use the relay.
	Allow       func(c net.Conn, dev string) bool // may this connection act as this device
	Limit       *rate.Limiter                     // bytes/sec for everything relayed, nil = no limit
	MaxSessions int                               // relayed connections at once, 0 = no limit
	PerDevice   int                               // control connections a device may keep; the oldest goes first
}

func NewServer() *Server {
	return &Server{ctrl: map[string][]net.Conn{}, waiting: map[string]chan net.Conn{}, PerDevice: 1}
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
	return len(s.ctrl), s.total.Load(), s.bytes.Load()
}

// registered lists the devices that can be reached through the relay now.
func (s *Server) registered() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]bool, len(s.ctrl))
	for dev := range s.ctrl {
		out[dev] = true
	}
	return out
}

func (s *Server) allowed(c net.Conn, dev string) bool { return s.Allow == nil || s.Allow(c, dev) }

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
		_ = c.SetDeadline(time.Time{})
		s.mu.Lock()
		ch := s.waiting[f[1]]
		delete(s.waiting, f[1])
		if ch != nil {
			ch <- c // never blocks: the token is used once
		}
		s.mu.Unlock()
		if ch == nil {
			c.Close()
		} else if k, ok := c.(interface{ known() }); ok {
			k.known()
		}
	default:
		c.Close()
	}
}

func (s *Server) register(dev string, c net.Conn) {
	if !s.allowed(c, dev) {
		_, _ = c.Write([]byte("ERR not-allowed\n"))
		c.Close()
		return
	}
	s.mu.Lock()
	list := append(s.ctrl[dev], c)
	for len(list) > max(s.PerDevice, 1) {
		list[0].Close()
		list = list[1:]
	}
	s.ctrl[dev] = slices.Clone(list)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		left := slices.DeleteFunc(slices.Clone(s.ctrl[dev]), func(x net.Conn) bool { return x == c })
		if len(left) == 0 {
			delete(s.ctrl, dev)
		} else {
			s.ctrl[dev] = left
		}
		s.mu.Unlock()
		c.Close()
	}()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	_, _ = c.Write([]byte("OK\n"))
	for {
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Minute))
		if _, err := ReadLine(c, 64); err != nil { // PING keepalives
			return
		}
	}
}

func (s *Server) connect(target, from string, c net.Conn) {
	refuse := func(why string) {
		_, _ = c.Write([]byte("ERR " + why + "\n"))
		c.Close()
	}
	if !s.allowed(c, from) {
		refuse("not-allowed")
		return
	}
	tok := make([]byte, 16)
	_, _ = rand.Read(tok)
	token := hex.EncodeToString(tok)
	ch := make(chan net.Conn, 1)
	s.mu.Lock()
	ctrl := s.ctrl[target]
	busy := s.MaxSessions > 0 && s.active+len(s.waiting) >= s.MaxSessions
	if len(ctrl) > 0 && !busy {
		s.waiting[token] = ch
	}
	s.mu.Unlock()
	if len(ctrl) == 0 {
		refuse("not-registered")
		return
	}
	if busy {
		refuse("busy")
		return
	}
	// Every control connection of the device gets the call: one may be dead without the relay
	// knowing yet (a phone that changed network). The first answer takes it.
	told := false
	for _, x := range ctrl {
		_ = x.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := x.Write([]byte("INCOMING " + token + " " + from + "\n")); err == nil {
			told = true
		} else {
			x.Close()
		}
	}
	var other net.Conn
	why := "unreachable"
	if told {
		why = "timeout"
		select {
		case other = <-ch:
		case <-time.After(20 * time.Second):
		}
	}
	s.mu.Lock()
	delete(s.waiting, token)
	if other == nil {
		select {
		case other = <-ch: // it answered at the last moment
		default:
		}
	}
	if other != nil {
		s.active++
	}
	s.mu.Unlock()
	if other == nil {
		refuse(why)
		return
	}
	s.total.Add(1)
	_ = c.SetDeadline(time.Time{})
	_, _ = c.Write([]byte("OK\n"))
	_, _ = other.Write([]byte("OK\n"))
	s.splice(c, other)
	s.mu.Lock()
	s.active--
	s.mu.Unlock()
}

func (s *Server) splice(a, b net.Conn) {
	var wg sync.WaitGroup
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		s.pass(dst, src)
		dst.Close()
		src.Close()
	}
	wg.Add(2)
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
	log.Printf("relay session closed")
}

// pass moves bytes one way until either side ends, counting them as they go.
func (s *Server) pass(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		_ = src.SetReadDeadline(time.Now().Add(relayIdle))
		n, err := src.Read(buf)
		if n > 0 {
			if s.Limit != nil {
				_ = s.Limit.WaitN(context.Background(), n)
			}
			_ = dst.SetWriteDeadline(time.Now().Add(2 * time.Minute))
			if _, err := dst.Write(buf[:n]); err != nil {
				return
			}
			s.bytes.Add(int64(n))
		}
		if err != nil {
			return
		}
	}
}
