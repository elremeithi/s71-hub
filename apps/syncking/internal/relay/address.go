package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// A private server (private.go) has one address with its key in it:
//
//	http://sync.example.com:38401/key-<key>
//
// It is written as a tracker address on purpose: apps from before private servers (1.0.10 and
// older) can use it as one, with sync.example.com:38401 as their relay, so the key reaches the
// server without them knowing about keys. Newer apps recognise it and never send the key: they
// open TLS to the server, and both sides prove they know the key for that connection.

type Address struct {
	Host string // host:port, lower case
	Key  string
}

var reKey = regexp.MustCompile(`^[A-Za-z0-9]{24,64}$`)

// ValidKey says whether a private server's key is long and plain enough.
func ValidKey(k string) bool { return reKey.MatchString(k) }

// NewKey makes a private server's key (160 random bits).
func NewKey() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return strings.ToLower(base32.StdEncoding.EncodeToString(b))
}

// ParseAddress reads a private server's address; ok is false for anything else, such as an
// ordinary tracker.
func ParseAddress(s string) (a Address, ok bool) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return a, false
	}
	key, ok := strings.CutPrefix(strings.Trim(u.Path, "/"), "key-")
	if !ok || !ValidKey(key) || u.Port() == "" || u.Hostname() == "" {
		return a, false
	}
	return Address{Host: strings.ToLower(net.JoinHostPort(u.Hostname(), u.Port())), Key: key}, true
}

func (a Address) String() string { return "http://" + a.Host + "/key-" + a.Key }

// DeviceID is a device's ID: the hash of its certificate's public key.
func DeviceID(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(h[:])[:40]
}

const privateProto = "syncking-server/1"

// proof shows that one side knows the key, for one TLS connection only.
func proof(key, who string, cs tls.ConnectionState) (string, error) {
	ekm, err := cs.ExportKeyingMaterial("syncking-server", nil, 32)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(who + "\n"))
	m.Write(ekm)
	return hex.EncodeToString(m.Sum(nil)), nil
}

// ErrKey is the answer to a wrong key.
var ErrKey = errors.New("the server doesn't accept this address any more: copy its current address again")

// Dial connects to the private server as the device that owns cert. After it returns, the
// connection takes HTTP (the tracker) or the relay's lines.
func (a Address) Dial(ctx context.Context, cert tls.Certificate, dial func(ctx context.Context, network, addr string) (net.Conn, error)) (net.Conn, error) {
	raw, err := dial(ctx, "tcp", a.Host)
	if err != nil {
		return nil, err
	}
	_ = raw.SetDeadline(time.Now().Add(15 * time.Second))
	// Any certificate will do: the server's proof below is what shows it's the right one.
	tc := tls.Client(raw, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13,
		InsecureSkipVerify: true, NextProtos: []string{privateProto}})
	if err := a.introduce(ctx, tc); err != nil {
		raw.Close()
		return nil, err
	}
	_ = raw.SetDeadline(time.Time{})
	return tc, nil
}

func (a Address) introduce(ctx context.Context, tc *tls.Conn) error {
	if err := tc.HandshakeContext(ctx); err != nil {
		return err
	}
	cs := tc.ConnectionState()
	mine, err := proof(a.Key, "device", cs)
	if err != nil {
		return err
	}
	theirs, err := proof(a.Key, "server", cs)
	if err != nil {
		return err
	}
	if _, err := tc.Write([]byte("KEY " + mine + "\n")); err != nil {
		return err
	}
	line, err := ReadLine(tc, 128)
	if err != nil {
		return err
	}
	if !hmac.Equal([]byte(line), []byte("OK "+theirs)) {
		return ErrKey
	}
	return nil
}
