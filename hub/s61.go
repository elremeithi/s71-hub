package main

import (
	"bufio"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Raw frames never enter the regular log store or export bundles.
type s61Event struct {
	At       int64  `json:"at"`
	Priority int    `json:"priority"`
	Category string `json:"category"`
	Message  string `json:"message"`
}
type s61Receiver struct {
	active atomic.Int32
	mu     sync.Mutex
	events []s61Event
}

func (r *s61Receiver) online() bool { return r.active.Load() > 0 }

var modern = regexp.MustCompile(`^<([0-9]{1,3})>1 (?:-|[0-9T:.+Z-]+) [^ ]+ ([a-zA-Z]+) [^ ]+ [^ ]+ (?:-|(?:\[[^\]]+\])+) (.+)$`)
var legacy = regexp.MustCompile(`^<([0-9]{1,3})>[A-Z][a-z]{2} [ 0-9][0-9] [0-9:]{8} [^ ]+ ([a-zA-Z]+)(?:\[[0-9]+\])?: (.+)$`)
var s61Types = map[string]string{"system": "System", "storage": "Storage", "backup": "Backup", "hyperbackup": "Backup", "security": "Security", "connection": "Connection"}
var s61Blocked = regexp.MustCompile(`(?i)\b(file[ -]?transfer|access|smb|ftp|webdav|nfs|download|upload|shared folder|read file|open file)\b`)

func parseS61(line string, now time.Time) (s61Event, bool) {
	if len(line) > 8192 || strings.ContainsAny(line, "\r\n\x00") {
		return s61Event{}, false
	}
	match := modern.FindStringSubmatch(line)
	if match == nil {
		match = legacy.FindStringSubmatch(line)
	}
	if match == nil {
		return s61Event{}, false
	}
	pri, _ := strconv.Atoi(match[1])
	kind := s61Types[strings.ToLower(match[2])]
	if pri > 191 || pri%8 > 4 || kind == "" || s61Blocked.MatchString(match[3]) {
		return s61Event{}, false
	}
	msg := kind + " service reported an issue"
	// Only anchored, known templates can change the summary. No free text survives.
	switch strings.ToLower(strings.TrimSpace(match[3])) {
	case "drive failed", "disk failed":
		if kind == "Storage" {
			msg = "Drive failure reported"
		}
	case "storage pool degraded":
		if kind == "Storage" {
			msg = "Storage pool degraded"
		}
	case "backup failed":
		if kind == "Backup" {
			msg = "Backup failed"
		}
	case "intrusion confirmed":
		if kind == "Security" {
			msg = "Intrusion confirmed by S61"
		}
	case "connection failed":
		if kind == "Connection" {
			msg = "Connection failed"
		}
	}
	return s61Event{now.UnixMilli(), pri % 8, kind, msg}, true
}
func (r *s61Receiver) prune(now time.Time) {
	r.events = slices.DeleteFunc(r.events, func(e s61Event) bool { return e.At < now.Add(-24*time.Hour).UnixMilli() })
}
func (h *Hub) s61Accept(line string, now time.Time) {
	e, ok := parseS61(line, now)
	if !ok {
		return
	}
	r := &h.s61
	r.mu.Lock()
	r.prune(now)
	if len(r.events) >= 200 {
		r.events = slices.Delete(r.events, 0, 1)
	}
	r.events = append(r.events, e)
	r.mu.Unlock()
	if e.Priority <= 2 {
		level := 1
		if e.Priority < 2 {
			level = 2
		}
		h.notices.signal("s61", level)
	}
}
func (h *Hub) s61View(w http.ResponseWriter, r *http.Request, s *Session) {
	if h.main != nil || h.notices == nil || s.App {
		http.NotFound(w, r)
		return
	}
	h.s61.mu.Lock()
	h.s61.prune(time.Now())
	events := append([]s61Event{}, h.s61.events...)
	h.s61.mu.Unlock()
	slices.Reverse(events)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"connected": h.s61.online(), "events": events})
}
func s61Private(ip netip.Addr) bool {
	return ip.Is4() && (ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip))
}
func s61Peer(remote, expected netip.Addr, cert []byte, pin string) bool {
	sum := sha256.Sum256(cert)
	return s61Private(remote) && remote == expected && len(cert) > 0 && hex.EncodeToString(sum[:]) == pin
}
func (h *Hub) startS61() error {
	bind := os.Getenv("S61_BIND_IP")
	if bind == "" {
		return nil
	}
	addr, _ := netip.ParseAddr(bind)
	source, _ := netip.ParseAddr(os.Getenv("S61_SOURCE_IP"))
	pin := strings.ToLower(os.Getenv("S61_CLIENT_SHA256"))
	invalid := errors.New("invalid S61 configuration")
	if !s61Private(addr) || !s61Private(source) || !regexp.MustCompile("^[a-f0-9]{64}$").MatchString(pin) {
		return invalid
	}
	cert, err := tls.LoadX509KeyPair(os.Getenv("S61_CERT"), os.Getenv("S61_KEY"))
	if err != nil {
		return invalid
	}
	pem, err := os.ReadFile(os.Getenv("S61_CLIENT_CA"))
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(pem) {
		return invalid
	}
	cfg := s61TLS(cert, pool)
	ln, err := net.Listen("tcp4", net.JoinHostPort(bind, "6514"))
	if err != nil {
		return err
	}
	slots := make(chan struct{}, 3)
	// Purge even when no sender or dashboard is connected.
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case now := <-ticker.C:
				h.s61.mu.Lock()
				h.s61.prune(now)
				h.s61.mu.Unlock()
			}
		}
	}()
	go func() {
		defer ln.Close()
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			ip := c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
			if ip != source {
				c.Close()
				continue
			}
			select {
			case slots <- struct{}{}:
			default:
				c.Close()
				continue
			}
			go func() {
				defer func() { <-slots }()
				defer c.Close()
				sc := tls.Server(c, cfg)
				sc.SetDeadline(time.Now().Add(8 * time.Second))
				if sc.Handshake() != nil {
					return
				}
				peers := sc.ConnectionState().PeerCertificates
				if len(peers) == 0 || !s61Peer(ip, source, peers[0].Raw, pin) {
					return
				}
				h.s61.active.Add(1)
				defer h.s61.active.Add(-1)
				reader := bufio.NewReaderSize(sc, 8193)
				for {
					sc.SetReadDeadline(time.Now().Add(10 * time.Minute))
					line, err := s61Frame(reader)
					if err != nil {
						return
					}
					h.s61Accept(line, time.Now())
				}
			}()
		}
	}()
	return nil
}
func s61TLS(cert tls.Certificate, pool *x509.CertPool) *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool, MinVersion: tls.VersionTLS12}
}
func s61Frame(r *bufio.Reader) (string, error) {
	first, err := r.Peek(1)
	if err != nil {
		return "", err
	}
	if first[0] == '<' {
		b, e := r.ReadSlice('\n')
		return strings.TrimRight(string(b), "\r\n"), e
	}
	size := 0
	for i := 0; i < 5; i++ {
		ch, e := r.ReadByte()
		if e != nil {
			return "", e
		}
		if ch == ' ' && size > 0 && size <= 8192 {
			b := make([]byte, size)
			_, e = io.ReadFull(r, b)
			return string(b), e
		}
		if ch < '0' || ch > '9' {
			break
		}
		size = 10*size + int(ch-'0')
	}
	return "", errors.New("invalid frame")
}
