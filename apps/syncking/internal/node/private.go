package node

import (
	"context"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"syncking/internal/relay"
)

// Private servers: a tracker and relay on one port, with its key in the address (see
// relay.Address). An address is kept among the trackers, and its host:port among the relays, so
// that older apps linked to this device can use them as they are.

// NormalizeServers pairs each private server among the trackers with its relay entry, and moves
// one that was entered as a relay to where it belongs.
func NormalizeServers(trackers, relays []string) (t, r []string) {
	add := func(list []string, s string) []string {
		if slices.Contains(list, s) {
			return list
		}
		return append(list, s)
	}
	t, r = []string{}, []string{}
	private := []string{}
	for _, s := range slices.Concat(trackers, relays) {
		if a, ok := relay.ParseAddress(s); ok {
			private = append(private, a.Host)
		}
	}
	for _, s := range trackers {
		if a, ok := relay.ParseAddress(s); ok {
			s = a.String()
		}
		t = add(t, s)
	}
	for _, s := range relays {
		if a, ok := relay.ParseAddress(s); ok {
			t, s = add(t, a.String()), a.Host
		}
		r = add(r, s)
	}
	for _, h := range private {
		r = add(r, h)
	}
	return t, r
}

// privateServers are the private servers in the settings, by host:port.
func (n *Node) privateServers() map[string]relay.Address {
	n.cfg.Lock()
	defer n.cfg.Unlock()
	out := map[string]relay.Address{}
	for _, s := range n.cfg.Trackers {
		if a, ok := relay.ParseAddress(s); ok {
			out[a.Host] = a
		}
	}
	return out
}

func (n *Node) privateAddresses() []string {
	out := []string{}
	for _, a := range n.privateServers() {
		out = append(out, a.String())
	}
	slices.Sort(out)
	return out
}

// dialServer connects to a tracker or relay. The one RaidPilot runs next to this Syncking is
// dialled inside the container (SYNCKING_SERVER_LOCAL): its public address may not work from here.
func (n *Node) dialServer(ctx context.Context, network, addr string) (net.Conn, error) {
	if local := os.Getenv("SYNCKING_SERVER_LOCAL"); local != "" {
		n.cfg.Lock()
		mine := slices.ContainsFunc(n.cfg.HubServers, func(s string) bool {
			a, ok := relay.ParseAddress(s)
			return ok && a.Host == strings.ToLower(addr)
		})
		n.cfg.Unlock()
		if mine {
			addr = local
		}
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	return d.DialContext(ctx, network, addr)
}

// dialRelay connects to a relay, ready for its line protocol.
func (n *Node) dialRelay(addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if a, ok := n.privateServers()[strings.ToLower(addr)]; ok {
		return a.Dial(ctx, n.cert, n.dialServer)
	}
	return n.dialServer(ctx, "tcp", addr)
}

// trackerClient is the web client for a tracker: for a private server, one that proves it knows
// the key and keeps the connection for the next folders.
func (n *Node) trackerClient(addr string) *http.Client {
	a, ok := relay.ParseAddress(addr)
	if !ok {
		return httpClient
	}
	if c, ok := n.srvClients.Load(a); ok {
		return c.(*http.Client)
	}
	c, _ := n.srvClients.LoadOrStore(a, &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{
		MaxIdleConnsPerHost: 1, IdleConnTimeout: 60 * time.Second,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return a.Dial(ctx, n.cert, n.dialServer) }}})
	return c.(*http.Client)
}

// fromLink is Config.NetworkTime for servers that came with a link: the device that made the link
// shares the full list, so this one doesn't share its own in the meantime.
const fromLink = 1

// addServers starts using private servers that came with a link.
func (n *Node) addServers(addrs []string) {
	n.cfg.Lock()
	t, r := slices.Clone(n.cfg.Trackers), slices.Clone(n.cfg.Relays)
	for _, s := range addrs {
		if a, ok := relay.ParseAddress(s); ok && len(t) < 8 {
			t = append(t, a.String())
		}
	}
	t, r = NormalizeServers(t, r)
	changed := len(t) != len(n.cfg.Trackers)
	if changed {
		if len(n.cfg.Trackers)+len(n.cfg.Relays) == 0 {
			n.cfg.NetworkTime = fromLink
		}
		n.cfg.Trackers, n.cfg.Relays, n.cfg.UseTracker, n.cfg.UseRelay = t, r, true, true
	}
	n.cfg.Unlock()
	if changed {
		_ = n.cfg.Save()
		if n.relays != nil {
			n.relays.reconfigure()
		}
	}
}

// ---------- the server RaidPilot runs ----------

// withHubServers puts the hub's servers first in the lists, in place of those it gave before.
func withHubServers(trackers, relays, before, now []string) (t, r []string) {
	gone := func(s string) bool {
		return slices.ContainsFunc(before, func(b string) bool {
			a, ok := relay.ParseAddress(b)
			return ok && (s == a.String() || s == a.Host)
		})
	}
	t = append(slices.Clone(now), slices.DeleteFunc(slices.Clone(trackers), gone)...)
	return NormalizeServers(t, slices.DeleteFunc(slices.Clone(relays), gone))
}

// useHubServers applies SYNCKING_SERVER, the addresses of the private server that RaidPilot runs
// next to this Syncking, and shares them with the linked devices when they are new. Without it
// (the server is off, or this isn't in the hub) the addresses it gave before go.
func (n *Node) useHubServers() {
	now := []string{}
	for _, s := range strings.Split(os.Getenv("SYNCKING_SERVER"), ",") {
		if a, ok := relay.ParseAddress(s); ok {
			now = append(now, a.String())
		}
	}
	n.cfg.Lock()
	before := n.cfg.HubServers
	if slices.Equal(now, before) {
		n.cfg.Unlock()
		return
	}
	n.cfg.Trackers, n.cfg.Relays = withHubServers(n.cfg.Trackers, n.cfg.Relays, before, now)
	n.cfg.HubServers = now
	if len(now) > 0 {
		n.cfg.UseTracker, n.cfg.UseRelay = true, true
	}
	n.cfg.Unlock()
	_ = n.cfg.Save()
	// When it's switched off, linked devices keep the address: it works again when it's back on.
	if len(now) > 0 {
		n.ShareNetwork()
	}
}
