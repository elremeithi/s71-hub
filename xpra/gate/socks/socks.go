// Package socks is the way out for a browser that has no network of its own (package jail): a
// SOCKS5 server on a socket file. The container says where each connection may go, with the
// function it gives Serve.
package socks

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	maxConns = 600 // at a time
	idleConn = 10 * time.Minute

	DialTimeout = 15 * time.Second
)

// ErrRefused is Connect's answer for a place the browser may not go.
var ErrRefused = errors.New("refused")

// Connect opens a connection to a name or an address, or says why not.
type Connect func(ctx context.Context, host string, port uint16) (net.Conn, error)

// Lookup finds a name's IPv4 addresses. Devices at home often have public IPv6 addresses, which
// nothing tells apart from the internet's, so the browsers' connections are IPv4 only.
func Lookup(ctx context.Context, name string) ([]netip.Addr, error) {
	// The dot at the end: this name, not one in the home network's own domain.
	return net.DefaultResolver.LookupNetIP(ctx, "ip4", strings.TrimSuffix(name, ".")+".")
}

// Dial connects to exactly this address.
func Dial(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
	return (&net.Dialer{Timeout: DialTimeout}).DialContext(ctx, "tcp4", to.String())
}

// NotInternet are the IPv4 ranges that aren't the internet (IANA's special-purpose registry),
// and the public address where Microsoft's cloud answers its own machines about themselves.
var NotInternet = Prefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.0.2.0/24", "192.31.196.0/24", "192.52.193.0/24", "192.88.99.0/24", "192.168.0.0/16", "192.175.48.0/24",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4", "168.63.129.16/32")

func Prefixes(ss ...string) (out []netip.Prefix) {
	for _, s := range ss {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

// In says whether an address is in one of the ranges.
func In(a netip.Addr, ps []netip.Prefix) bool {
	return slices.ContainsFunc(ps, func(p netip.Prefix) bool { return p.Contains(a) })
}

// OwnNetworks are this container's networks, also where they use public addresses.
func OwnNetworks() (out []netip.Prefix) {
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}

// Serve answers on a socket until it is closed. It says which places it refused.
func Serve(l net.Listener, connect Connect, refused func(host string, port uint16)) error {
	slots := make(chan struct{}, maxConns)
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				defer c.Close()
				one(c, connect, refused)
			}()
		default:
			c.Close()
		}
	}
}

// one speaks SOCKS5 (RFC 1928) with one connection: CONNECT only, no sign-in, as the socket's
// file permissions say who may use it.
func one(c net.Conn, connect Connect, refused func(host string, port uint16)) {
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	b := make([]byte, 262)
	if _, err := io.ReadFull(c, b[:2]); err != nil || b[0] != 5 {
		return
	}
	if _, err := io.ReadFull(c, b[:b[1]]); err != nil {
		return
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return
	}
	if _, err := io.ReadFull(c, b[:4]); err != nil || b[0] != 5 {
		return
	}
	reply := func(code byte) { _, _ = c.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0}) }
	cmd, kind := b[1], b[3]
	var host string
	switch kind {
	case 1, 4: // an IPv4 or IPv6 address
		n := map[byte]int{1: 4, 4: 16}[kind]
		if _, err := io.ReadFull(c, b[:n]); err != nil {
			return
		}
		a, _ := netip.AddrFromSlice(b[:n])
		host = a.String()
	case 3:
		if _, err := io.ReadFull(c, b[:1]); err != nil {
			return
		}
		n := int(b[0])
		if _, err := io.ReadFull(c, b[:n]); err != nil {
			return
		}
		host = string(b[:n])
	default:
		reply(8)
		return
	}
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(b[:2])
	if cmd != 1 {
		reply(7) // no listening and no UDP
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), DialTimeout)
	up, err := connect(ctx, host, port)
	cancel()
	if err != nil {
		var dns *net.DNSError
		var ne net.Error
		switch {
		case errors.Is(err, ErrRefused):
			refused(host, port)
			reply(2)
		case errors.As(err, &dns) && dns.IsNotFound:
			reply(4)
		case errors.Is(err, syscall.ECONNREFUSED): // Firefox then tries http where https isn't there
			reply(5)
		case errors.As(err, &ne) && ne.Timeout():
			reply(6)
		default:
			reply(1)
		}
		return
	}
	defer up.Close()
	_ = c.SetDeadline(time.Time{})
	reply(0)
	pipe(c, up)
}

// pipe passes bytes both ways until both sides are done, or nothing has moved for a while.
func pipe(a, b net.Conn) {
	var wg sync.WaitGroup
	oneWay := func(to, from net.Conn) {
		defer wg.Done()
		buf := make([]byte, 32<<10)
		for {
			_ = from.SetReadDeadline(time.Now().Add(idleConn))
			n, err := from.Read(buf)
			if n > 0 {
				_ = to.SetWriteDeadline(time.Now().Add(idleConn))
				if _, err := to.Write(buf[:n]); err != nil {
					from.Close()
					return
				}
				_ = to.SetReadDeadline(time.Now().Add(idleConn)) // a long download one way isn't idle
			}
			if err != nil {
				if h, ok := to.(interface{ CloseWrite() error }); ok && err == io.EOF {
					_ = h.CloseWrite()
				} else {
					to.Close()
				}
				return
			}
		}
	}
	wg.Add(2)
	go oneWay(a, b)
	go oneWay(b, a)
	wg.Wait()
}
