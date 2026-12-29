package main

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"math/big"
	"net"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestS61(t *testing.T) {
	now := time.Now()
	h := testHub(t)
	h.notices = newNotices(h, filepath.Join(t.TempDir(), "n.json"))
	for _, format := range []string{"<%d>1 2026-01-01T00:00:00Z nas Storage - - - ", "<%d>Dec  2 12:34:56 nas Storage[12]: "} {
		for i := 0; i < 8; i++ {
			line := fmt.Sprintf(format, 128+i) + "password=secret /private/f.jpg address 1.2.3.4"
			e, ok := parseS61(line, now)
			if ok != (i <= 4) || ok && (e.Message != "Storage service reported an issue" || e.Priority != i) {
				t.Fatal(i, e)
			}
			for _, wire := range []string{line + "\r\n", fmt.Sprintf("%d %s", len(line), line)} {
				got, err := s61Frame(bufio.NewReader(strings.NewReader(wire)))
				if err != nil || got != line {
					t.Fatal("frame")
				}
			}
		}
	}
	for _, s := range []string{"<195>Dec  2 12:00:00 nas Storage: failing", "<130>1 - nas FTP - - - backup failed", "<130>1 - nas System - - - SMB access", "<130>1 - nas Connection - - - file transfer", "garbage"} {
		if _, ok := parseS61(s, now); ok {
			t.Fatal("disallowed")
		}
	}
	ip := netip.MustParseAddr("192.168.12.5")
	cert := []byte("test")
	pin := fmt.Sprintf("%x", sha256.Sum256(cert))
	if !s61Peer(ip, ip, cert, pin) || s61Peer(ip, ip.Next(), cert, pin) || s61Peer(ip, ip, []byte("wrong"), pin) || s61Private(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("source")
	}
	for range 210 {
		h.s61Accept("<132>1 - nas Backup - - - Backup failed", now)
	}
	h.s61Accept("<131>1 - nas System - - - fault", now)
	if len(h.s61.events) != 200 || len(h.notices.view()) != 0 {
		t.Fatal("warnings")
	}
	h.s61Accept("<130>1 - nas Storage - - - disk failed", now)
	if len(h.notices.view()) != 1 || h.notices.view()[0].Critical != "s61" {
		t.Fatal("critical")
	}
	w := httptest.NewRecorder()
	h.s61View(w, httptest.NewRequest("GET", "/api/logs/s61", nil), &Session{App: true})
	if w.Code != 404 {
		t.Fatal("app token")
	}
	h.s61.prune(now.Add(25 * time.Hour))
	if len(h.s61.events) != 0 {
		t.Fatal("retention")
	}
}

func TestS61TLS(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	model := x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"fixture.invalid"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, &model, &model, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
	ca := x509.NewCertPool()
	ca.AddCert(leaf)
	for _, client := range []bool{true, false} {
		a, b := net.Pipe()
		server := tls.Server(a, s61TLS(cert, ca))
		config := &tls.Config{RootCAs: ca, ServerName: "fixture.invalid", MinVersion: tls.VersionTLS12}
		if client {
			config.Certificates = []tls.Certificate{cert}
		}
		a.SetDeadline(time.Now().Add(2 * time.Second))
		b.SetDeadline(time.Now().Add(2 * time.Second))
		result := make(chan error, 1)
		go func() { result <- server.Handshake(); a.Close() }()
		e := tls.Client(b, config).Handshake()
		b.Close()
		serr := <-result
		if client && (e != nil || serr != nil) || !client && serr == nil {
			t.Fatalf("client %v: %v %v", client, e, serr)
		}
	}
}
