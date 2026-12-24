package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

func freeUDPPort(t *testing.T) int {
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

// a fake Pi-hole DNS: answers 192.0.2.7 and reports the client subnet each lookup carried
func fakeDNS(t *testing.T) (addr string, seen chan string) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	seen = make(chan string, 10)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil {
				continue
			}
			ecs := "none"
			for _, rr := range m.Additionals {
				if o, ok := rr.Body.(*dnsmessage.OPTResource); ok {
					for _, x := range o.Options {
						if x.Code == 8 && len(x.Data) >= 8 {
							ip, _ := netip.AddrFromSlice(x.Data[4:8])
							ecs = fmt.Sprintf("%s/%d", ip, x.Data[2])
						}
					}
				}
			}
			seen <- ecs
			m.Header.Response = true
			m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60}, Body: &dnsmessage.AResource{A: [4]byte{192, 0, 2, 7}}}}
			m.Additionals = nil
			out, _ := m.Pack()
			_, _ = pc.WriteTo(out, from)
		}
	}()
	return pc.LocalAddr().String(), seen
}

// a phone: WireGuard with its own network stack, set up from the hub's config text
func testPhone(t *testing.T, cfg string, endpoint string) *netstack.Net {
	t.Helper()
	val := func(k string) string {
		for l := range strings.SplitSeq(cfg, "\n") {
			if a, b, ok := strings.Cut(l, " = "); ok && a == k {
				return b
			}
		}
		t.Fatalf("no %s in %s", k, cfg)
		return ""
	}
	addr := netip.MustParsePrefix(val("Address")).Addr()
	tun, tnet, err := netstack.CreateNetTUN([]netip.Addr{addr}, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	dev := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	t.Cleanup(dev.Close)
	hexKey := func(b string) string { d, _ := base64.StdEncoding.DecodeString(b); return hex.EncodeToString(d) }
	ipc := fmt.Sprintf("private_key=%s\npublic_key=%s\nendpoint=%s\n", hexKey(val("PrivateKey")), hexKey(val("PublicKey")), endpoint)
	for a := range strings.SplitSeq(val("AllowedIPs"), ",") {
		ipc += "allowed_ip=" + strings.TrimSpace(a) + "\n"
	}
	if err := dev.IpcSet(ipc); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	return tnet
}

// an address of this machine that isn't loopback, for a server phones may reach
func outsideAddr(t *testing.T) string {
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			return n.IP.String()
		}
	}
	t.Skip("no non-loopback address here")
	return ""
}

func TestPhonesTunnel(t *testing.T) {
	port := freeUDPPort(t)
	t.Setenv("HUB_WG_PORT", strconv.Itoa(port))
	h := testHub(t)
	dnsAddr, seen := fakeDNS(t)
	h.phones.upstream = func() string { return dnsAddr }

	// a web server outside the tunnel, on a LAN address and on loopback
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "outside") }))
	defer ln.Close()
	webPort := ln.Addr().(*net.TCPAddr).Port
	lan := net.JoinHostPort(outsideAddr(t), strconv.Itoa(webPort))
	loop := net.JoinHostPort("127.0.0.1", strconv.Itoa(webPort))

	_ = h.store.Update(func(st *State) error { st.WG.Endpoint = "127.0.0.1"; return nil })
	add := func(name string, all bool) WGPeer {
		k := newWGKey()
		x := WGPeer{ID: randHex(6), Name: name, Key: b64(k), Pub: b64(wgPublic(k)), All: all, Created: time.Now()}
		_ = h.store.Update(func(st *State) error {
			x.IP, _ = nextWGAddr(st.WG.Peers)
			st.WG.Peers = append(st.WG.Peers, x)
			return nil
		})
		return x
	}
	dnsOnly, everything := add("Pixel", false), add("Tablet", true)
	h.phones.Apply()
	defer h.phones.Stop()
	if h.phones.err != "" {
		t.Fatal(h.phones.err)
	}
	endpoint := "127.0.0.1:" + strconv.Itoa(port)
	if c := h.phones.clientConfig(dnsOnly); !strings.Contains(c, "AllowedIPs = 10.71.0.1/32") || !strings.Contains(c, "Endpoint = 127.0.0.1:"+strconv.Itoa(port)) || !strings.Contains(c, "DNS = 10.71.0.1") {
		t.Fatalf("config:\n%s", c)
	}

	lookup := func(phone *netstack.Net, want string) {
		t.Helper()
		c, err := phone.DialUDPAddrPort(netip.AddrPort{}, netip.MustParseAddrPort("10.71.0.1:53"))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		q := dnsmessage.Message{Header: dnsmessage.Header{ID: 7, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("tracker.example.com."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
		b, _ := q.Pack()
		var got []byte
		for try := 0; try < 10 && got == nil; try++ { // the first packets also start the handshake
			_, _ = c.Write(b)
			_ = c.SetReadDeadline(time.Now().Add(time.Second))
			buf := make([]byte, 1500)
			if n, err := c.Read(buf); err == nil {
				got = buf[:n]
			}
		}
		var a dnsmessage.Message
		if got == nil || a.Unpack(got) != nil || len(a.Answers) != 1 {
			t.Fatalf("no answer through the tunnel")
		}
		if ecs := <-seen; ecs != want {
			t.Fatalf("Pi-hole saw the lookup from %s, want %s", ecs, want)
		}
	}
	get := func(phone *netstack.Net, addr string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		c, err := phone.DialContext(ctx, "tcp", addr)
		if err != nil {
			return err
		}
		defer c.Close()
		_, _ = io.WriteString(c, "GET / HTTP/1.0\r\n\r\n")
		_ = c.SetReadDeadline(time.Now().Add(4 * time.Second))
		b, _ := io.ReadAll(c)
		if !strings.Contains(string(b), "outside") {
			return fmt.Errorf("got %q", b)
		}
		return nil
	}

	// DNS only: lookups reach Pi-hole with the phone's address; nothing else gets through,
	// even when the phone sends everything into the tunnel.
	cfg := strings.Replace(h.phones.clientConfig(dnsOnly), "AllowedIPs = 10.71.0.1/32", "AllowedIPs = 0.0.0.0/0", 1)
	pixel := testPhone(t, cfg, endpoint)
	lookup(pixel, dnsOnly.IP+"/32")
	if err := get(pixel, lan); err == nil {
		t.Fatal("a DNS-only phone reached the network")
	}

	// Everything through S71: the network is reachable, the hub's loopback isn't.
	tablet := testPhone(t, h.phones.clientConfig(everything), endpoint)
	lookup(tablet, everything.IP+"/32")
	if err := get(tablet, lan); err != nil {
		t.Fatalf("everything through S71: %v", err)
	}
	if err := get(tablet, loop); err == nil {
		t.Fatal("a phone reached the hub's loopback")
	}
	if err := get(tablet, net.JoinHostPort(dnsOnly.IP, "80")); err == nil {
		t.Fatal("a phone reached another phone")
	}

	// Stats name the phones that connected.
	st := h.phones.stats()
	if st[dnsOnly.Pub].Seen.IsZero() || st[everything.Pub].Rx == 0 {
		t.Fatalf("stats: %+v", st)
	}
	if hd := h.phones.bind.last(); hd.Count == 0 || hd.At.IsZero() || hd.From == "" {
		t.Fatalf("packets reaching the hub weren't counted: %+v", hd)
	}
	if lk := h.phones.lookups; lk.OK == 0 {
		t.Fatalf("phones' lookups weren't counted: %+v", lk)
	}

	// Switching Pi-hole off stops the tunnel.
	if err := h.setService("pihole", false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		h.phones.mu.Lock()
		stopped := h.phones.dev == nil
		h.phones.mu.Unlock()
		if stopped {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("tunnel still running with Pi-hole switched off")
}

func TestClientSubnet(t *testing.T) {
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: 1}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("example.com."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	b, _ := q.Pack()
	for range 2 { // a second pass replaces the subnet instead of adding another
		var err error
		if b, err = withClientSubnet(b, netip.MustParseAddr("10.71.0.9")); err != nil {
			t.Fatal(err)
		}
	}
	var m dnsmessage.Message
	if err := m.Unpack(b); err != nil {
		t.Fatal(err)
	}
	if len(m.Additionals) != 1 {
		t.Fatalf("%d additional records", len(m.Additionals))
	}
	o := m.Additionals[0].Body.(*dnsmessage.OPTResource)
	if len(o.Options) != 1 || o.Options[0].Code != 8 || hex.EncodeToString(o.Options[0].Data) != "000120000a470009" {
		t.Fatalf("options: %+v", o.Options)
	}
	for _, a := range []string{"127.0.0.1", "::1", "169.254.1.1", "0.0.0.0", "224.0.0.1"} {
		if !tunnelBlocked(netip.MustParseAddr(a)) {
			t.Fatalf("%s not blocked", a)
		}
	}
	if tunnelBlocked(netip.MustParseAddr("192.168.1.10")) || tunnelBlocked(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("ordinary address blocked")
	}
}

func TestQuestionOf(t *testing.T) {
	m := dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("example.com."), Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET}}}
	q, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	if got := questionOf(q); got != "example.com (AAAA)" {
		t.Fatalf("questionOf: %q", got)
	}
	if got := questionOf([]byte{1}); got != "an unreadable name" {
		t.Fatalf("questionOf(junk): %q", got)
	}
}

// A Pi-hole (or the server behind it) that refuses lookups carrying the phone's address
// still answers the phone: the hub asks again without it.
func TestLookupRetriesWithoutClientSubnet(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil {
				continue
			}
			m.Header.Response = true
			if len(m.Additionals) > 0 {
				m.Header.RCode = dnsmessage.RCodeRefused
			}
			m.Additionals = nil
			b, _ := m.Pack()
			_, _ = pc.WriteTo(b, from)
		}
	}()
	phone := netip.MustParseAddr("10.71.0.2")
	p := &Phones{peers: map[netip.Addr]WGPeer{phone: {Name: "test"}}, upstream: func() string { return pc.LocalAddr().String() }}
	q, _ := (&dnsmessage.Message{Header: dnsmessage.Header{ID: 7, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("example.com."), Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET}}}).Pack()
	a, err := p.lookup(phone, q)
	if err != nil {
		t.Fatal(err)
	}
	var m dnsmessage.Message
	if err := m.Unpack(a); err != nil || m.Header.RCode != dnsmessage.RCodeSuccess || m.Header.ID != 7 {
		t.Fatalf("answer: %+v %v", m.Header, err)
	}
	if p.lookups.OK != 1 || p.lookups.Failed != 0 {
		t.Fatalf("counts: %+v", p.lookups)
	}
}
