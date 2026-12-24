package main

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// egress is the browser's only way out: a SOCKS5 server on a socket file, in a process and under
// a user of its own. It looks names up itself, checks each address it is about to connect to,
// and connects to exactly that address, so a name that changes its answer in between (DNS
// rebinding) changes nothing.
//
// It only makes IPv4 connections. Devices at home often have public IPv6 addresses, which nothing
// tells apart from the internet's.
type egress struct {
	lookup func(ctx context.Context, name string) ([]netip.Addr, error)
	dial   func(ctx context.Context, to netip.AddrPort) (net.Conn, error)
	own    func() []netip.Prefix // this container's networks, also where they use public addresses
	extra  *extraBlocks
	slots  chan struct{} // connections at a time
}

const (
	maxConns    = 600
	dialTimeout = 15 * time.Second
	idleConn    = 10 * time.Minute
)

func newEgress(block string) (*egress, error) {
	extra, err := parseBlocks(block)
	if err != nil {
		return nil, err
	}
	e := &egress{own: ownNetworks, extra: extra, slots: make(chan struct{}, maxConns)}
	e.lookup = func(ctx context.Context, name string) ([]netip.Addr, error) {
		// The dot at the end: this name, not one in the home network's own domain.
		return net.DefaultResolver.LookupNetIP(ctx, "ip4", strings.TrimSuffix(name, ".")+".")
	}
	e.dial = func(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
		return (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp4", to.String())
	}
	extra.lookup = e.lookup
	return e, nil
}

// notInternet are the IPv4 ranges that aren't the internet (IANA's special-purpose registry),
// and the public address where Microsoft's cloud answers its own machines about themselves.
var notInternet = prefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.0.2.0/24", "192.31.196.0/24", "192.52.193.0/24", "192.88.99.0/24", "192.168.0.0/16", "192.175.48.0/24",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4", "168.63.129.16/32")

func prefixes(ss ...string) (out []netip.Prefix) {
	for _, s := range ss {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

func in(a netip.Addr, ps []netip.Prefix) bool {
	return slices.ContainsFunc(ps, func(p netip.Prefix) bool { return p.Contains(a) })
}

func ownNetworks() (out []netip.Prefix) {
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}

// allowed says whether an address is on the internet.
func (e *egress) allowed(ctx context.Context, a netip.Addr) bool {
	return a.Is4() && !in(a, notInternet) && !in(a, e.own()) && !e.extra.has(ctx, a)
}

// homeName says whether a name can only be one in a home network. Those aren't even looked up.
func homeName(n string) bool {
	n = strings.ToLower(strings.TrimSuffix(n, "."))
	last := n[strings.LastIndexByte(n, '.')+1:]
	return !strings.Contains(n, ".") || strings.HasSuffix(n, ".home.arpa") ||
		slices.Contains([]string{"local", "localhost", "localdomain", "lan", "home", "internal", "intranet", "private", "corp", "arpa", "onion"}, last)
}

// The ports of web pages. Not the ones below 1024 that belong to mail, files and remote control.
func webPort(p uint16) bool { return p == 80 || p == 443 || p >= 1024 }

var errRefused = errors.New("refused")

// connect opens the connection, or says why not: errRefused when it isn't to the internet.
func (e *egress) connect(ctx context.Context, host string, port uint16) (net.Conn, error) {
	if !webPort(port) {
		return nil, errRefused
	}
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else if homeName(host) {
		return nil, errRefused
	} else if addrs, err = e.lookup(ctx, host); err != nil {
		return nil, err
	}
	err := errRefused
	for _, a := range addrs {
		if a = a.Unmap(); !e.allowed(ctx, a) {
			continue
		}
		var c net.Conn
		if c, err = e.dial(ctx, netip.AddrPortFrom(a, port)); err == nil {
			return c, nil
		}
	}
	return nil, err
}

func (e *egress) serve(l net.Listener) error {
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		select {
		case e.slots <- struct{}{}:
			go func() {
				defer func() { <-e.slots }()
				defer c.Close()
				e.one(c)
			}()
		default:
			c.Close()
		}
	}
}

// one speaks SOCKS5 (RFC 1928) with one connection: CONNECT only, no sign-in, as the socket's
// file permissions say who may use it.
func (e *egress) one(c net.Conn) {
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
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	up, err := e.connect(ctx, host, port)
	cancel()
	if err != nil {
		var dns *net.DNSError
		var ne net.Error
		switch {
		case errors.Is(err, errRefused):
			log.Printf("refused %.100q port %d: not a page on the internet", host, port)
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

// extraBlocks is the "Also block" setting: addresses, ranges, and names such as the home's own
// one on the internet, whose address changes. Many routers answer on it from the inside.
type extraBlocks struct {
	nets   []netip.Prefix
	names  []string
	lookup func(ctx context.Context, name string) ([]netip.Addr, error)

	mu    sync.Mutex
	at    time.Time
	addrs []netip.Addr
}

func parseBlocks(s string) (*extraBlocks, error) {
	x := &extraBlocks{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(", ;\n\t", r) }) {
		if p, err := netip.ParsePrefix(f); err == nil {
			x.nets = append(x.nets, p.Masked())
		} else if a, err := netip.ParseAddr(f); err == nil {
			x.nets = append(x.nets, netip.PrefixFrom(a, a.BitLen()))
		} else if strings.ContainsAny(f, "/:*@") || !strings.Contains(f, ".") {
			return nil, errors.New(f + " is not an address, a range such as 198.51.100.0/24, or a name such as home.example.com")
		} else {
			x.names = append(x.names, f)
		}
	}
	return x, nil
}

func (x *extraBlocks) has(ctx context.Context, a netip.Addr) bool {
	if in(a, x.nets) {
		return true
	}
	if len(x.names) == 0 {
		return false
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if time.Since(x.at) > time.Minute {
		x.at = time.Now()
		var now []netip.Addr
		failed := false
		for _, n := range x.names {
			as, err := x.lookup(ctx, n)
			failed = failed || err != nil
			for _, a := range as {
				now = append(now, a.Unmap())
			}
		}
		if failed { // keep what is known rather than letting it through
			now = append(now, x.addrs...)
		}
		x.addrs = now
	}
	return slices.Contains(x.addrs, a)
}

// runEgress is the "egress" process.
func runEgress() error {
	log.SetPrefix("internet: ")
	e, err := newEgress(os.Getenv("IB_BLOCK"))
	if err != nil {
		return err
	}
	socket := cmp.Or(os.Getenv("IB_EGRESS_SOCKET"), egressSocket)
	_ = os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o660); err != nil { // the browser's user is in this socket's group
		return err
	}
	return e.serve(l)
}
