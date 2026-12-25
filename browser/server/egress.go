package main

import (
	"cmp"
	"context"
	"errors"
	"log"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"s71gate/socks"
)

// egress is the browser's only way out: a SOCKS5 server on a socket file (xpra/gate/socks), in a
// process and under a user of its own. It looks names up itself, checks each address it is about
// to connect to, and connects to exactly that address, so a name that changes its answer in
// between (DNS rebinding) changes nothing.
//
// It only makes IPv4 connections (see socks.Lookup).
type egress struct {
	lookup func(ctx context.Context, name string) ([]netip.Addr, error)
	dial   func(ctx context.Context, to netip.AddrPort) (net.Conn, error)
	own    func() []netip.Prefix // this container's networks, also where they use public addresses
	extra  *extraBlocks
}

func newEgress(block string) (*egress, error) {
	extra, err := parseBlocks(block)
	if err != nil {
		return nil, err
	}
	e := &egress{lookup: socks.Lookup, dial: socks.Dial, own: socks.OwnNetworks, extra: extra}
	extra.lookup = e.lookup
	return e, nil
}

// allowed says whether an address is on the internet.
func (e *egress) allowed(ctx context.Context, a netip.Addr) bool {
	return a.Is4() && !socks.In(a, socks.NotInternet) && !socks.In(a, e.own()) && !e.extra.has(ctx, a)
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

// connect opens the connection, or says why not: socks.ErrRefused when it isn't to the internet.
func (e *egress) connect(ctx context.Context, host string, port uint16) (net.Conn, error) {
	if !webPort(port) {
		return nil, socks.ErrRefused
	}
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else if homeName(host) {
		return nil, socks.ErrRefused
	} else if addrs, err = e.lookup(ctx, host); err != nil {
		return nil, err
	}
	err := socks.ErrRefused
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
	return socks.Serve(l, e.connect, func(host string, port uint16) {
		log.Printf("refused %.100q port %d: not a page on the internet", host, port)
	})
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
	if socks.In(a, x.nets) {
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
