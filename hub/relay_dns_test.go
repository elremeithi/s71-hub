package main

import (
	"context"
	"encoding/binary"
	"fmt"
	d "golang.org/x/net/dns/dnsmessage"
	"golang.zx2c4.com/wireguard/conn/bindtest"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
	"io"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

var relayPhone = netip.MustParseAddr("10.71.0.2")

func relayQuery(name string, typ d.Type) []byte {
	q, _ := (&d.Message{Header: d.Header{ID: 0xabcd, RecursionDesired: true}, Questions: []d.Question{{Name: d.MustNewName(name + ".example."), Type: typ, Class: d.ClassINET}}}).Pack()
	return q
}

type relayFixture struct {
	udp, tcp atomic.Int32
	port     atomic.Uint32
	ecs      atomic.Bool
	addr     string
}

func (f *relayFixture) answer(q []byte, tcp bool) []byte {
	var m d.Message
	if m.Unpack(q) != nil || len(m.Questions) != 1 {
		return nil
	}
	key := m.Questions[0]
	name := key.Name.String()
	if tcp && len(m.Additionals) > 0 {
		f.ecs.Store(true)
	}
	m.Additionals = nil
	m.Response = true
	h := d.ResourceHeader{Name: key.Name, Class: d.ClassINET, TTL: 30}
	if name == "stream.example." {
		m.Answers = append(m.Answers, d.Resource{Header: h, Body: &d.CNAMEResource{CNAME: d.MustNewName("edge.example.")}})
		h.Name = d.MustNewName("edge.example.")
	}
	var body d.ResourceBody = &d.AResource{A: [4]byte{192, 0, 2, 4}}
	switch key.Type {
	case d.TypeAAAA:
		body = &d.AAAAResource{AAAA: [16]byte{0x20, 0x01, 0xd, 0xb8}}
	case 64, 65:
		body = &d.UnknownResource{Type: key.Type, Data: []byte{0, 1, 0}}
	}
	m.Answers = append(m.Answers, d.Resource{Header: h, Body: body})
	if name == "large.example." {
		for i := 0; i < 40; i++ {
			m.Answers = append(m.Answers, m.Answers[0])
		}
		if !tcp {
			m.Truncated = true
			m.Answers = nil
		}
	}
	if name == "block.example." {
		m.Answers = nil
		m.RCode = d.RCodeNameError
	}
	if name == "dead.example." {
		return nil
	}
	if !tcp {
		switch name {
		case "stream.example.":
			return nil
		case "tc.example.":
			m.Truncated = true
			m.Answers = nil
		case "badid.example.":
			m.ID++
		case "badq.example.":
			m.Questions[0].Name = d.MustNewName("other.example.")
		case "short.example.":
			return []byte{0xab, 0xcd, 0x80}
		case "echo.example.":
			return q
		}
	}
	if name == "bothbad.example." {
		m.ID++
	}
	b, _ := m.Pack()
	return b
}
func localRelay(t *testing.T) *relayFixture {
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	f := &relayFixture{addr: l.Addr().String()}
	pc, e := net.ListenPacket("udp4", f.addr)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 65535)
		for {
			n, src, e := pc.ReadFrom(buf)
			if e != nil {
				return
			}
			f.udp.Add(1)
			f.port.Store(uint32(src.(*net.UDPAddr).Port))
			if r := f.answer(buf[:n], false); r != nil {
				var m d.Message
				if m.Unpack(r) == nil && len(m.Questions) == 1 && m.Questions[0].Name.String() == "port.example." {
					other, err := net.ListenPacket("udp4", "127.0.0.1:0")
					if err == nil {
						other.WriteTo(r, src)
						other.Close()
					}
					continue
				}
				pc.WriteTo(r, src)
			}
		}
	}()
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				c.SetDeadline(time.Now().Add(4 * time.Second))
				var n uint16
				if binary.Read(c, binary.BigEndian, &n) != nil {
					return
				}
				q := make([]byte, n)
				if _, e := io.ReadFull(c, q); e != nil {
					return
				}
				f.tcp.Add(1)
				if r := f.answer(q, true); r != nil {
					c.Write(binary.BigEndian.AppendUint16(nil, uint16(len(r))))
					c.Write(r)
				}
			}(c)
		}
	}()
	return f
}
func TestRelayDNSDrop(t *testing.T) {
	f := localRelay(t)
	p := &Phones{upstream: func() string { return f.addr }, peers: map[netip.Addr]WGPeer{relayPhone: {}}}
	for _, name := range []string{"thumb", "stream"} {
		before := time.Now()
		a, err := p.lookup(relayPhone, relayQuery(name, d.TypeA))
		t.Logf("%s elapsed=%v udp=%d tcp=%d", name, time.Since(before), f.udp.Load(), f.tcp.Load())
		var m d.Message
		if err != nil || m.Unpack(a) != nil || m.ID != 0xabcd || len(m.Answers) == 0 {
			t.Fatalf("no valid %s answer: %v", name, err)
		}
		if name == "stream" && (len(m.Answers) != 2 || !f.ecs.Load() || f.tcp.Load() != 1) {
			t.Fatal("missing CNAME or TCP with ECS")
		}
	}
}

func TestRelayDNSValidation(t *testing.T) {
	f := localRelay(t)
	p := &Phones{upstream: func() string { return f.addr }, peers: map[netip.Addr]WGPeer{relayPhone: {}}}
	for _, name := range []string{"tc", "port", "short", "badid", "badq", "echo", "bothbad", "block", "dead"} {
		t.Run(name, func(t *testing.T) {
			before := f.tcp.Load()
			start := time.Now()
			a, e := p.lookup(relayPhone, relayQuery(name, d.TypeA))
			var m d.Message
			if e != nil || m.Unpack(a) != nil || m.ID != 0xabcd || !m.Response || m.Truncated || m.Questions[0].Name.String() != name+".example." {
				t.Fatal("bad answer")
			}
			if time.Since(start) > 3500*time.Millisecond {
				t.Fatal("overall deadline")
			}
			if name == "block" {
				if f.tcp.Load() != before || m.RCode != d.RCodeNameError {
					t.Fatal("negative retried")
				}
				return
			}
			if f.tcp.Load() == before || f.port.Load() == 0 {
				t.Fatal("no TCP retry or missing UDP port")
			}
			if name == "bothbad" || name == "dead" {
				if m.RCode != d.RCodeServerFailure {
					t.Fatal("expected SERVFAIL")
				}
				return
			}
			if m.RCode != d.RCodeSuccess || len(m.Answers) != 1 {
				t.Fatal("no valid answer")
			}
		})
	}
}
func TestRelayDNSBudget(t *testing.T) {
	var m d.Message
	q := relayQuery("stream", d.TypeAAAA)
	m.Unpack(q)
	var h d.ResourceHeader
	h.SetEDNS0(4096, d.RCodeSuccess, true)
	m.Additionals = []d.Resource{{Header: h, Body: &d.OPTResource{}}}
	edns, _ := m.Pack()
	tagged, e := withClientSubnet(edns, relayPhone)
	if e != nil || m.Unpack(tagged) != nil || m.Additionals[0].Header.Class != 1232 || m.Additionals[0].Header.TTL&0x8000 == 0 {
		t.Fatal("EDNS cap or DO")
	}
	m.Response = true
	for i := 0; i < 50; i++ {
		m.Answers = append(m.Answers, d.Resource{Header: d.ResourceHeader{Name: m.Questions[0].Name, Class: d.ClassINET}, Body: &d.AAAAResource{}})
	}
	full, _ := m.Pack()
	for _, query := range [][]byte{q, edns} {
		var tc d.Message
		b := phoneUDPAnswer(query, full)
		if len(b) > 512 || tc.Unpack(b) != nil || !tc.Truncated || tc.ID != m.ID || len(tc.Answers) != 0 {
			t.Fatal("bad TC")
		}
	}
	m.Answers = m.Answers[:24]
	mid, _ := m.Pack()
	if len(mid) < 513 || len(phoneUDPAnswer(edns, mid)) != len(mid) || len(phoneUDPAnswer(q, mid)) >= 512 {
		t.Fatal("UDP budget")
	}
}
func TestRelayDNSWireGuard(t *testing.T) {
	// The real encrypted WireGuard protocol over paired in-memory transports.
	// The only external sockets are the synthetic resolver on loopback.
	f := localRelay(t)
	p := &Phones{upstream: func() string { return f.addr }, peers: map[netip.Addr]WGPeer{relayPhone: {}}}
	n, err := newWGNet(wgSelf, 1420)
	if err != nil {
		t.Fatal(err)
	}
	n.policy, n.dns = p.allowed, p.lookup
	tun, phone, err := netstack.CreateNetTUN([]netip.Addr{relayPhone}, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	binds := bindtest.NewChannelBinds()
	log := device.NewLogger(device.LogLevelSilent, "")
	server := device.NewDevice(n, binds[0], log)
	defer server.Close()
	client := device.NewDevice(tun, binds[1], log)
	defer client.Close()
	sk, ck := newWGKey(), newWGKey()
	if err := server.IpcSet(fmt.Sprintf("private_key=%x\npublic_key=%x\nallowed_ip=10.71.0.2/32\n", sk, wgPublic(ck))); err != nil {
		t.Fatal(err)
	}
	if err := client.IpcSet(fmt.Sprintf("private_key=%x\npublic_key=%x\nallowed_ip=10.71.0.1/32\nendpoint=127.0.0.1:2\n", ck, wgPublic(sk))); err != nil {
		t.Fatal(err)
	}
	if err := server.Up(); err != nil {
		t.Fatal(err)
	}
	if err := client.Up(); err != nil {
		t.Fatal(err)
	}
	c, err := phone.DialUDPAddrPort(netip.AddrPort{}, netip.MustParseAddrPort("10.71.0.1:53"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, typ := range []d.Type{d.TypeA, d.TypeAAAA, 64, 65} {
		q := relayQuery("stream", typ)
		c.SetDeadline(time.Now().Add(4 * time.Second))
		if _, err := c.Write(q); err != nil {
			t.Fatal(err)
		}
		a := make([]byte, 1500)
		n, err := c.Read(a)
		var m d.Message
		if err != nil || m.Unpack(a[:n]) != nil || len(m.Answers) != 2 || m.Answers[0].Header.Type != d.TypeCNAME || m.Answers[1].Header.Type != typ || m.ID != 0xabcd {
			t.Fatalf("type %d relay failure %v", typ, err)
		}
	}
	if f.tcp.Load() != 4 || !f.ecs.Load() {
		t.Fatal("lost ECS or missing retries")
	}

	// No EDNS on the phone. Its 512-byte UDP budget must yield a TC,
	// followed by a complete length-framed DNS response on tunnel TCP.
	q := relayQuery("large", d.TypeA)
	c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write(q); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1500)
	size, err := c.Read(buf)
	var truncated d.Message
	if err != nil || truncated.Unpack(buf[:size]) != nil || !truncated.Truncated || size > 512 {
		t.Fatal("missing phone TC")
	}
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	stream, err := phone.DialContext(ctx, "tcp", "10.71.0.1:53")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err = stream.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...)); err != nil {
		t.Fatal(err)
	}
	var length uint16
	if err = binary.Read(stream, binary.BigEndian, &length); err != nil {
		t.Fatal(err)
	}
	msg := make([]byte, length)
	var full d.Message
	if _, err = io.ReadFull(stream, msg); err != nil || full.Unpack(msg) != nil || full.ID != 0xabcd || full.Truncated || len(full.Answers) != 41 {
		t.Fatal("missing full TCP answer")
	}
}
