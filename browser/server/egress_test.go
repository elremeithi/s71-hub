package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"s71gate/socks"
)

// testEgress answers names from a list, and writes down where it would have connected to.
func testEgress(t *testing.T, block string, names map[string][]string) (*egress, func() []string) {
	t.Helper()
	e, err := newEgress(block)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var dialled []string
	e.own = func() []netip.Prefix { return socks.Prefixes("8.8.4.0/24") } // a bridge with public addresses
	e.lookup = func(_ context.Context, n string) (out []netip.Addr, err error) {
		mu.Lock()
		defer mu.Unlock()
		list, ok := names[n]
		if !ok {
			return nil, &net.DNSError{Err: "no such host", Name: n, IsNotFound: true}
		}
		if strings.HasPrefix(n, "rebind") && len(list) > 1 { // another answer each time
			names[n], list = list[1:], list[:1]
		}
		for _, a := range list {
			out = append(out, netip.MustParseAddr(a))
		}
		return out, nil
	}
	e.extra.lookup = e.lookup
	e.dial = func(_ context.Context, to netip.AddrPort) (net.Conn, error) {
		mu.Lock()
		dialled = append(dialled, to.String())
		mu.Unlock()
		a, b := net.Pipe()
		go func() { _, _ = io.Copy(b, b) }() // an echo
		return a, nil
	}
	return e, func() []string { mu.Lock(); defer mu.Unlock(); d := dialled; dialled = nil; return d }
}

func TestOnlyTheInternet(t *testing.T) {
	e, dialled := testEgress(t, "198.51.100.7, 1.2.3.0/24 home.example.com", map[string][]string{
		"home.example.com": {"9.9.9.9"}, "good.example.com": {"93.184.215.14"}, "lan.example.com": {"192.168.1.10"},
		"mapped.example.com": {"::ffff:10.0.0.1"}, "mixed.example.com": {"192.168.1.10", "93.184.215.14"}, "v6.example.com": {"2606:2800:21f::1"},
		"alias.example.com": {"9.9.9.9"}, "bridge.example.com": {"8.8.4.4"},
	})
	for _, host := range []string{
		"192.168.1.10", "10.1.2.3", "172.16.0.1", "172.17.0.1", "172.31.255.255", "127.0.0.1", "127.8.8.8", "0.0.0.0", "0.1.2.3", "169.254.169.254", "169.254.0.1",
		"100.64.0.1", "100.127.255.255", "192.0.0.192", "198.18.0.1", "224.0.0.251", "239.255.255.250", "255.255.255.255", "168.63.129.16", "203.0.113.5",
		"::1", "::", "fe80::1", "fc00::1", "fd00:ec2::254", "ff02::1", "2606:2800:21f::1", "::ffff:192.168.1.10", "::ffff:127.0.0.1", "64:ff9b::c0a8:10a", "2002:c0a8:10a::1", "::192.168.1.10",
		"1.2.3.4", "9.9.9.9", "8.8.4.4", // "Also block", a blocked name's address, this container's own network
		"lan.example.com", "mapped.example.com", "v6.example.com", "alias.example.com", "bridge.example.com", "home.example.com",
		"localhost", "LOCALHOST.", "tower", "tower.local", "Tower.Local.", "nas.lan", "x.home.arpa", "metadata.google.internal", "x.localhost", "",
	} {
		if c, err := e.connect(context.Background(), host, 80); !errors.Is(err, socks.ErrRefused) {
			t.Errorf("%q: %v %v", host, c, err)
		}
	}
	if d := dialled(); len(d) != 0 {
		t.Fatalf("connected to %v", d)
	}
	for host, want := range map[string]string{"good.example.com": "93.184.215.14:80", "93.184.215.14": "93.184.215.14:80", "::ffff:93.184.215.14": "93.184.215.14:80",
		"mixed.example.com": "93.184.215.14:80", "172.15.0.1": "172.15.0.1:80", "172.32.0.1": "172.32.0.1:80", "100.128.0.1": "100.128.0.1:80", "192.167.1.1": "192.167.1.1:80"} {
		if _, err := e.connect(context.Background(), host, 80); err != nil {
			t.Errorf("%s: %v", host, err)
		}
		if d := dialled(); len(d) != 1 || d[0] != want {
			t.Errorf("%s went to %v", host, d)
		}
	}
	for port, ok := range map[uint16]bool{80: true, 443: true, 8443: true, 0: false, 22: false, 25: false, 139: false, 445: false, 465: false, 587: false} {
		if _, err := e.connect(context.Background(), "good.example.com", port); (err == nil) != ok {
			t.Errorf("port %d: %v", port, err)
		}
	}
}

// A name that is on the internet when it's checked and at home a moment later.
func TestRebinding(t *testing.T) {
	e, dialled := testEgress(t, "", map[string][]string{"rebind.example.com": {"93.184.215.14", "192.168.1.10", "127.0.0.1", "93.184.215.14", "10.0.0.1"}})
	for range 5 {
		_, _ = e.connect(context.Background(), "rebind.example.com", 80)
	}
	if d := strings.Join(dialled(), " "); d != "93.184.215.14:80 93.184.215.14:80" {
		t.Error("connected to", d)
	}
}

func TestBlockedNameKeepsItsAddress(t *testing.T) {
	names := map[string][]string{"home.example.com": {"9.9.9.9"}}
	e, _ := testEgress(t, "home.example.com", names)
	at := netip.MustParseAddr("9.9.9.9")
	if e.allowed(t.Context(), at) {
		t.Fatal("not blocked")
	}
	delete(names, "home.example.com") // the name can't be looked up for a while
	e.extra.at = time.Now().Add(-time.Hour)
	if e.allowed(t.Context(), at) {
		t.Error("a failed lookup opened it")
	}
}

func TestParseBlocks(t *testing.T) {
	for _, bad := range []string{"http://example.com", "tower", "*.example.com", "1.2.3.4:80"} {
		if _, err := parseBlocks(bad); err == nil {
			t.Error("took", bad)
		}
	}
	if x, err := parseBlocks(" 1.2.3.4,5.6.0.0/16\nhome.example.com "); err != nil || len(x.nets) != 2 || len(x.names) != 1 {
		t.Error(x, err)
	}
}

func TestSocks(t *testing.T) {
	e, _ := testEgress(t, "", map[string][]string{"good.example.com": {"93.184.215.14"}})
	l, err := net.Listen("unix", filepath.Join(t.TempDir(), "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() { _ = e.serve(l) }()
	ask := func(cmd, kind byte, host []byte, port uint16) (net.Conn, byte) {
		c, err := net.Dial("unix", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = c.Write([]byte{5, 1, 0})
		b := make([]byte, 10)
		if _, err := io.ReadFull(c, b[:2]); err != nil || b[1] != 0 {
			t.Fatal(b, err)
		}
		if kind == 3 {
			host = append([]byte{byte(len(host))}, host...)
		}
		_, _ = c.Write(binary.BigEndian.AppendUint16(append([]byte{5, cmd, 0, kind}, host...), port))
		if _, err := io.ReadFull(c, b); err != nil {
			t.Fatal(err)
		}
		return c, b[1]
	}
	c, code := ask(1, 3, []byte("good.example.com"), 443)
	if code != 0 {
		t.Fatal("code", code)
	}
	b := make([]byte, 5)
	if _, _ = c.Write([]byte("hello")); true {
		if _, err := io.ReadFull(c, b); err != nil || string(b) != "hello" {
			t.Errorf("%q %v", b, err)
		}
	}
	for name, x := range map[string]struct {
		cmd, kind byte
		host      []byte
		want      byte
	}{
		"home":        {1, 1, []byte{192, 168, 1, 10}, 2},
		"IPv6":        {1, 4, net.ParseIP("2606:2800:21f::1"), 2},
		"mapped":      {1, 4, net.ParseIP("192.168.1.10"), 2},
		"listen":      {2, 1, []byte{93, 184, 215, 14}, 7},
		"UDP":         {3, 1, []byte{93, 184, 215, 14}, 7},
		"no such":     {1, 3, []byte("no.example.com"), 4},
		"own machine": {1, 3, []byte("localhost"), 2},
	} {
		if _, code := ask(x.cmd, x.kind, x.host, 443); code != x.want {
			t.Errorf("%s: code %d, want %d", name, code, x.want)
		}
	}
}
