package main

// The phones' WireGuard tunnel ends in a network stack inside the hub (gVisor's, as WireGuard's
// own userspace build uses), so the container needs no extra rights or kernel tunnel device.
// The tunnel device below is adapted from golang.zx2c4.com/wireguard/tun/netstack (MIT,
// Copyright (C) 2017-2025 WireGuard LLC), with the stack open to the hub: it answers DNS at the
// tunnel's own address and, for phones sending everything through S71, connects TCP and UDP out
// from the hub.

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.zx2c4.com/wireguard/tun"
	"gvisor.dev/gvisor/pkg/buffer"
	gvlog "gvisor.dev/gvisor/pkg/log"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	gvheader "gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/icmp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

// wgNet is the tunnel device and the network stack behind it.
type wgNet struct {
	ep       *channel.Endpoint
	stack    *stack.Stack
	events   chan tun.Event
	notify   *channel.NotificationHandle
	incoming chan *buffer.View
	mtu      int
	closeMu  sync.Once

	self netip.Addr // the tunnel's own address, where phones send DNS
	// policy decides what a phone may reach; dns answers a lookup from a phone.
	policy func(src, dst netip.AddrPort, proto string) bool
	dns    func(src netip.Addr, q []byte) ([]byte, error)
	// dial connects out from the hub, for phones sending everything through S71.
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

func newWGNet(self netip.Addr, mtu int) (*wgNet, error) {
	gvlog.SetLevel(gvlog.Warning) // its notes on dropped packets would fill the container log
	n := &wgNet{
		ep: channel.New(1024, uint32(mtu), ""),
		stack: stack.New(stack.Options{
			NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol, ipv6.NewProtocol},
			TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol, icmp.NewProtocol4, icmp.NewProtocol6},
			HandleLocal:        false,
		}),
		events:   make(chan tun.Event, 10),
		incoming: make(chan *buffer.View),
		mtu:      mtu,
		self:     self,
	}
	sack := tcpip.TCPSACKEnabled(true)
	if err := n.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &sack); err != nil {
		return nil, errors.New(err.String())
	}
	n.notify = n.ep.AddNotify(n)
	if err := n.stack.CreateNIC(1, n.ep); err != nil {
		return nil, errors.New(err.String())
	}
	// Take packets for any address (everything through S71) and answer as that address.
	if err := n.stack.SetPromiscuousMode(1, true); err != nil {
		return nil, errors.New(err.String())
	}
	if err := n.stack.SetSpoofing(1, true); err != nil {
		return nil, errors.New(err.String())
	}
	if err := n.stack.AddProtocolAddress(1, tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: tcpip.AddrFromSlice(self.AsSlice()).WithPrefix()}, stack.AddressProperties{}); err != nil {
		return nil, errors.New(err.String())
	}
	n.stack.AddRoute(tcpip.Route{Destination: gvheader.IPv4EmptySubnet, NIC: 1})
	n.stack.AddRoute(tcpip.Route{Destination: gvheader.IPv6EmptySubnet, NIC: 1})
	tcpFwd := tcp.NewForwarder(n.stack, 0, 2048, n.handleTCP)
	n.stack.SetTransportProtocolHandler(tcp.ProtocolNumber, tcpFwd.HandlePacket)
	udpFwd := udp.NewForwarder(n.stack, n.handleUDP)
	n.stack.SetTransportProtocolHandler(udp.ProtocolNumber, udpFwd.HandlePacket)
	n.events <- tun.EventUp
	return n, nil
}

// ---------- tun.Device ----------

func (n *wgNet) Name() (string, error)    { return "s71", nil }
func (n *wgNet) File() *os.File           { return nil }
func (n *wgNet) Events() <-chan tun.Event { return n.events }
func (n *wgNet) MTU() (int, error)        { return n.mtu, nil }
func (n *wgNet) BatchSize() int           { return 1 }

func (n *wgNet) Read(buf [][]byte, sizes []int, offset int) (int, error) {
	view, ok := <-n.incoming
	if !ok {
		return 0, os.ErrClosed
	}
	c, err := view.Read(buf[0][offset:])
	if err != nil {
		return 0, err
	}
	sizes[0] = c
	return 1, nil
}

func (n *wgNet) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		p := b[offset:]
		if len(p) == 0 {
			continue
		}
		pkb := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(p)})
		switch p[0] >> 4 {
		case 4:
			n.ep.InjectInbound(gvheader.IPv4ProtocolNumber, pkb)
		case 6:
			n.ep.InjectInbound(gvheader.IPv6ProtocolNumber, pkb)
		default:
			pkb.DecRef()
			return 0, syscall.EAFNOSUPPORT
		}
	}
	return len(bufs), nil
}

// WriteNotify hands a packet from the stack to WireGuard.
func (n *wgNet) WriteNotify() {
	pkt := n.ep.Read()
	if pkt == nil {
		return
	}
	view := pkt.ToView()
	pkt.DecRef()
	defer func() { _ = recover() }() // closed while a packet was on its way out
	n.incoming <- view
}

func (n *wgNet) Close() error {
	n.closeMu.Do(func() {
		n.stack.RemoveNIC(1)
		n.stack.Close()
		n.ep.RemoveNotify(n.notify)
		n.ep.Close()
		close(n.events)
		close(n.incoming)
	})
	return nil
}

// ---------- traffic from phones ----------

func addrPort(a tcpip.Address, port uint16) netip.AddrPort {
	ip, _ := netip.AddrFromSlice(a.AsSlice())
	return netip.AddrPortFrom(ip.Unmap(), port)
}

func (n *wgNet) handleTCP(r *tcp.ForwarderRequest) {
	id := r.ID()
	src, dst := addrPort(id.RemoteAddress, id.RemotePort), addrPort(id.LocalAddress, id.LocalPort)
	isDNS := dst.Addr() == n.self && dst.Port() == 53
	if !isDNS && (n.policy == nil || !n.policy(src, dst, "tcp")) {
		r.Complete(true)
		return
	}
	var out net.Conn
	if !isDNS {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		c, err := n.dial(ctx, "tcp", dst.String())
		cancel()
		if err != nil {
			r.Complete(true)
			return
		}
		out = c
	}
	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	if terr != nil {
		if out != nil {
			out.Close()
		}
		r.Complete(true)
		return
	}
	r.Complete(false)
	in := gonet.NewTCPConn(&wq, ep)
	if isDNS {
		go n.serveTCPDNS(src.Addr(), in)
		return
	}
	go pipeConns(in, out)
}

func (n *wgNet) handleUDP(r *udp.ForwarderRequest) {
	id := r.ID()
	src, dst := addrPort(id.RemoteAddress, id.RemotePort), addrPort(id.LocalAddress, id.LocalPort)
	isDNS := dst.Addr() == n.self && dst.Port() == 53
	if !isDNS && (n.policy == nil || !n.policy(src, dst, "udp")) {
		return
	}
	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	if terr != nil {
		return
	}
	in := gonet.NewUDPConn(&wq, ep)
	if isDNS {
		go n.serveUDPDNS(src.Addr(), in)
		return
	}
	go func() {
		defer in.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		out, err := n.dial(ctx, "udp", dst.String())
		cancel()
		if err != nil {
			return
		}
		defer out.Close()
		relayUDP(in, out, 2*time.Minute)
	}()
}

// relayUDP passes datagrams both ways until neither side has sent anything for idle.
func relayUDP(a, b net.Conn, idle time.Duration) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		buf := make([]byte, 65535)
		for {
			_ = src.SetReadDeadline(time.Now().Add(idle))
			k, err := src.Read(buf)
			if err != nil {
				break
			}
			if _, err := dst.Write(buf[:k]); err != nil {
				break
			}
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
}

func pipeConns(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if c, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = c.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
	a.Close()
	b.Close()
}

// serveUDPDNS answers the lookups a phone sends from one port, then lets the port go.
func (n *wgNet) serveUDPDNS(src netip.Addr, c *gonet.UDPConn) {
	defer c.Close()
	buf := make([]byte, 65535)
	for {
		_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
		k, err := c.Read(buf)
		if err != nil {
			return
		}
		q := append([]byte(nil), buf[:k]...)
		go func() {
			if a, err := n.dns(src, q); err == nil {
				_, _ = c.Write(phoneUDPAnswer(q, a))
			}
		}()
	}
}

// A full answer retrieved over TCP may exceed the phone's UDP budget.
// Return a complete TC response so the phone can retry over tunnel TCP.
func phoneUDPAnswer(q, a []byte) []byte {
	if len(a) <= 512 {
		return a
	}
	var query dnsmessage.Message
	if query.Unpack(q) != nil {
		return nil
	}
	limit := 512
	for _, r := range query.Additionals {
		if r.Header.Type == dnsmessage.TypeOPT {
			limit = max(512, min(1232, int(r.Header.Class)))
		}
	}
	if len(a) <= limit {
		return a
	}
	var p dnsmessage.Parser
	header, err := p.Start(a)
	if err != nil {
		return nil
	}
	header.Truncated = true
	header.AuthenticData = false
	b, _ := (&dnsmessage.Message{Header: header, Questions: query.Questions}).Pack()
	return b
}

func (n *wgNet) serveTCPDNS(src netip.Addr, c net.Conn) {
	defer c.Close()
	for {
		_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
		var l [2]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(l[:]))
		if _, err := io.ReadFull(c, q); err != nil {
			return
		}
		a, err := n.dns(src, q)
		if err != nil {
			return
		}
		out := binary.BigEndian.AppendUint16(nil, uint16(len(a)))
		if _, err := c.Write(append(out, a...)); err != nil {
			return
		}
	}
}

// withClientSubnet adds the phone's tunnel address to a lookup as an EDNS client subnet, which
// Pi-hole reads (its dns.EDNS0ECS setting, on by default) to list each phone on its own.
func withClientSubnet(q []byte, client netip.Addr) ([]byte, error) {
	var m dnsmessage.Message
	if err := m.Unpack(q); err != nil {
		return nil, err
	}
	addr := client.Unmap()
	family, bits := uint16(1), 32
	if addr.Is6() {
		family, bits = 2, 128
	}
	ecs := binary.BigEndian.AppendUint16(nil, family)
	ecs = append(ecs, byte(bits), 0)
	ecs = append(ecs, addr.AsSlice()...)
	opt := dnsmessage.Option{Code: 8, Data: ecs}
	for i, rr := range m.Additionals {
		if o, ok := rr.Body.(*dnsmessage.OPTResource); ok {
			if rr.Header.Class > 1232 {
				m.Additionals[i].Header.Class = 1232
			}
			keep := o.Options[:0]
			for _, x := range o.Options {
				if x.Code != 8 {
					keep = append(keep, x)
				}
			}
			o.Options = append(keep, opt)
			m.Additionals[i].Body = o
			return m.Pack()
		}
	}
	var h dnsmessage.ResourceHeader
	if err := h.SetEDNS0(1232, dnsmessage.RCodeSuccess, false); err != nil {
		return nil, err
	}
	m.Additionals = append(m.Additionals, dnsmessage.Resource{Header: h, Body: &dnsmessage.OPTResource{Options: []dnsmessage.Option{opt}}})
	return m.Pack()
}

// tunnelBlocked are addresses a phone may never reach through S71: the hub's own loopback, where
// the apps listen without their own sign-in, and other addresses that only make sense locally.
func tunnelBlocked(a netip.Addr) bool {
	a = a.Unmap()
	return !a.IsValid() || a.IsLoopback() || a.IsUnspecified() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() || a.IsInterfaceLocalMulticast()
}
