package main

import (
	"context"
	"log"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"s71gate/socks"
)

// sites are the addresses Fastmail's web app uses, from the Content-Security-Policy it sent on
// 25 December 2026. That also names a host for error reports (sentry.io) and one for visitor
// statistics (innocraft.cloud); the app doesn't need those, so they stay out. The extension has
// the same list for what may open in a window here (extension/background.js).
//
// Pictures in mail come through fastmailusercontent.com, never from the sender's server.
var sites = []string{
	"*.fastmail.com",            // the app and its server
	"*.fastmailusercontent.com", // messages' attachments and pictures
	"*.fastmailcdn.com",         // the senders' logos
	"user.fm",                   // pictures people put in their own Fastmail files
	"hcaptcha.com",              // "are you a person", now and then at sign-in
	"*.hcaptcha.com",
}

func isSite(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, s := range sites {
		if tail, any := strings.CutPrefix(s, "*"); host == s || any && strings.HasSuffix(host, tail) {
			return true
		}
	}
	return false
}

// out says where the browser may connect to: https on Fastmail's own addresses. The browser has
// no other way to the network (xpra/gate/jail). Names are looked up here, and the answer has to
// be an address on the internet, so nobody's name server can point one of them at this house.
type out struct {
	lookup func(ctx context.Context, name string) ([]netip.Addr, error)
	dial   func(ctx context.Context, to netip.AddrPort) (net.Conn, error)
	own    func() []netip.Prefix

	mu   sync.Mutex
	said map[string]time.Time // refused places in the log, once a day each
}

func (o *out) refused(host string, port uint16) {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := time.Now()
	if now.Sub(o.said[host]) < 24*time.Hour || len(o.said) > 1000 {
		return
	}
	if o.said == nil {
		o.said = map[string]time.Time{}
	}
	o.said[host] = now
	log.Printf("refused %.100q port %d: not an address Fastmail needs (said once a day)", host, port)
}

func (o *out) connect(ctx context.Context, host string, port uint16) (net.Conn, error) {
	if port != 443 || !isSite(host) {
		return nil, socks.ErrRefused
	}
	addrs, err := o.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	err = socks.ErrRefused
	for _, a := range addrs {
		if a = a.Unmap(); !a.Is4() || socks.In(a, socks.NotInternet) || socks.In(a, o.own()) {
			continue
		}
		var c net.Conn
		if c, err = o.dial(ctx, netip.AddrPortFrom(a, port)); err == nil {
			return c, nil
		}
	}
	return nil, err
}
