package main

// Phones: a WireGuard server in the hub that gives phones the Pi-hole on S71 over mobile data.
// Each phone gets a tunnel address and a QR code for the WireGuard (or WG Tunnel) app. Its
// lookups go to Pi-hole with the phone's own address attached, so Pi-hole lists each phone. A
// phone is "DNS only" (only lookups use the tunnel) or sends everything through S71, which then
// connects out for it like an exit node. The hub enforces the mode, whatever the phone's
// settings say. Part of the Pi-hole service: switched off with it.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/net/dns/dnsmessage"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/curve25519"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"rsc.io/qr"
)

// WGState is the phones' tunnel settings, in state.json.
type WGState struct {
	Endpoint string   `json:"endpoint,omitempty"` // the public name phones connect to, e.g. vpn.example.com
	Port     int      `json:"port,omitempty"`     // the port forwarded on the router; 0: the container's
	Peers    []WGPeer `json:"peers,omitempty"`
}

type WGPeer struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Key     string    `json:"key"` // the phone's private key, to show its QR code again
	Pub     string    `json:"pub"`
	IP      string    `json:"ip"`
	All     bool      `json:"all"` // everything through S71, not only lookups
	Created time.Time `json:"created"`
}

var (
	wgSubnet = netip.MustParsePrefix("10.71.0.0/24")
	wgSelf   = netip.MustParseAddr("10.71.0.1")
)

type Phones struct {
	h    *Hub
	mu   sync.Mutex
	priv [32]byte
	dev  *device.Device
	net  *wgNet
	bind *heardBind
	// lookups counts phones' lookups and keeps the last failure, for the Phones page.
	lookups struct {
		OK, Failed int64
		LastErr    string    `json:"lastError,omitempty"`
		LastErrAt  time.Time `json:"lastErrorAt,omitzero"`
	}
	err string
	// peers by tunnel address, for the traffic policy
	peers map[netip.Addr]WGPeer
	// upstream gives Pi-hole's DNS address; dial connects out for phones (tests replace both).
	upstream func() string
	dial     func(ctx context.Context, network, addr string) (net.Conn, error)
}

func wgListenPort() int {
	p, _ := strconv.Atoi(env("HUB_WG_PORT", "51820"))
	if p <= 0 || p > 65535 {
		p = 51820
	}
	return p
}

func newPhones(h *Hub) *Phones {
	p := &Phones{h: h, peers: map[netip.Addr]WGPeer{}}
	p.priv = loadWGKey(filepath.Join(h.cfg.ConfigDir, "hub", "wireguard.key"))
	var d net.Dialer
	p.dial = d.DialContext
	p.upstream = h.piholeDNS
	return p
}

// loadWGKey reads the server's key, making one the first time.
func loadWGKey(path string) [32]byte {
	var k [32]byte
	if b, err := os.ReadFile(path); err == nil {
		if d, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b))); err == nil && len(d) == 32 {
			copy(k[:], d)
			return k
		}
	}
	k = newWGKey()
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(k[:])+"\n"), 0o600)
	return k
}

func newWGKey() [32]byte {
	var k [32]byte
	_, _ = rand.Read(k[:])
	k[0] &= 248
	k[31] = (k[31] & 127) | 64
	return k
}

func wgPublic(priv [32]byte) [32]byte {
	var pub [32]byte
	out, _ := curve25519.X25519(priv[:], curve25519.Basepoint)
	copy(pub[:], out)
	return pub
}

func b64(k [32]byte) string { return base64.StdEncoding.EncodeToString(k[:]) }

func keyHex(b64key string) string {
	d, _ := base64.StdEncoding.DecodeString(b64key)
	return hex.EncodeToString(d)
}

// Apply starts, reconfigures or stops the tunnel to match the settings.
func (p *Phones) Apply() {
	st := p.h.store.Get().WG
	p.mu.Lock()
	defer p.mu.Unlock()
	p.peers = map[netip.Addr]WGPeer{}
	for _, x := range st.Peers {
		if a, err := netip.ParseAddr(x.IP); err == nil {
			p.peers[a] = x
		}
	}
	if !p.h.serviceOn("pihole") || len(st.Peers) == 0 {
		p.stopLocked()
		return
	}
	if p.dev == nil {
		n, err := newWGNet(wgSelf, 1420)
		if err != nil {
			p.err = err.Error()
			return
		}
		n.self, n.dial = wgSelf, p.dial
		n.policy, n.dns = p.allowed, p.lookup
		logger := &device.Logger{Verbosef: device.DiscardLogf, Errorf: func(f string, a ...any) { L.Warnf("phones", "tunnel: "+f, a...) }}
		p.bind = &heardBind{Bind: conn.NewDefaultBind()}
		p.dev, p.net = device.NewDevice(n, p.bind, logger), n
	}
	var cfg strings.Builder
	fmt.Fprintf(&cfg, "private_key=%s\nlisten_port=%d\nreplace_peers=true\n", hex.EncodeToString(p.priv[:]), wgListenPort())
	for _, x := range st.Peers {
		fmt.Fprintf(&cfg, "public_key=%s\nreplace_allowed_ips=true\nallowed_ip=%s/32\n", keyHex(x.Pub), x.IP)
	}
	if err := p.dev.IpcSet(cfg.String()); err != nil {
		p.err = "WireGuard settings: " + err.Error()
		p.stopLocked()
		return
	}
	if err := p.dev.Up(); err != nil {
		p.err = fmt.Sprintf("can't listen on UDP port %d: %v", wgListenPort(), err)
		p.stopLocked()
		return
	}
	p.err = ""
}

func (p *Phones) stopLocked() {
	if p.dev != nil {
		p.dev.Close()
		p.dev, p.net, p.bind = nil, nil, nil
	}
}

func (p *Phones) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked()
}

// allowed says what a phone may reach: only its lookups when it's DNS only; with everything
// through S71, anything but the hub's own loopback and other phones.
func (p *Phones) allowed(src, dst netip.AddrPort, _ string) bool {
	p.mu.Lock()
	peer, ok := p.peers[src.Addr()]
	p.mu.Unlock()
	if !ok || !peer.All {
		return false
	}
	return !tunnelBlocked(dst.Addr()) && !wgSubnet.Contains(dst.Addr())
}

// lookup passes a phone's lookup to Pi-hole with the phone's address attached.
func (p *Phones) lookup(src netip.Addr, q []byte) ([]byte, error) {
	p.mu.Lock()
	_, ok := p.peers[src]
	p.mu.Unlock()
	if !ok {
		return nil, errors.New("not a phone of this hub")
	}
	a, fail := p.resolve(src, q)
	p.mu.Lock()
	if fail != nil {
		p.lookups.Failed++
		if time.Since(p.lookups.LastErrAt) > time.Minute {
			L.Warnf("phones", "a lookup from %s failed: %v", src, fail)
		}
		p.lookups.LastErr, p.lookups.LastErrAt = fail.Error(), time.Now()
	} else {
		p.lookups.OK++
	}
	p.mu.Unlock()
	if a == nil {
		if failure := dnsFailed(q); failure != nil {
			return failure, nil
		}
		return nil, fail
	}
	return a, nil
}

// resolve asks Pi-hole, for a phone with that address. There can be an answer and a failure: when
// Pi-hole refuses.
func (p *Phones) resolve(src netip.Addr, q []byte) ([]byte, error) {
	up := p.upstream()
	if up == "" {
		return nil, errors.New("no Pi-hole set")
	}
	// A missing UDP answer can mean a dropped datagram, even without a TC
	// response. Retry the identical query (including ECS) at the same server.
	// Keep the plain compatibility retry inside a single overall deadline.
	var query dnsmessage.Message
	if query.Unpack(q) != nil || query.Response || len(query.Questions) != 1 {
		return nil, errors.New("invalid phone DNS query")
	}
	until := time.Now().Add(3 * time.Second)
	ask := func(wire []byte) ([]byte, error) {
		a, err := dnsExchange("udp", up, wire, until)
		if err == nil && validDNSAnswer(&query, a) {
			return a, nil
		}
		a, err = dnsExchange("tcp", up, wire, until)
		if err != nil {
			return nil, err
		}
		if !validDNSAnswer(&query, a) {
			return nil, errors.New("invalid DNS response")
		}
		return a, nil
	}
	refused := func(a []byte) bool { return len(a) > 3 && a[3]&0x0f == 5 }
	a, err := []byte(nil), errors.New("no answer")
	if withECS, e := withClientSubnet(q, src); e == nil {
		a, err = ask(withECS)
	}
	// Without the phone's address, or when Pi-hole (or the server it asks) refuses a lookup
	// that carries it, ask plainly: Pi-hole then credits the hub, but the phone gets its answer.
	if err != nil || refused(a) {
		a, err = ask(q)
	}
	if err != nil {
		return nil, err
	}
	if refused(a) {
		// The refusal still goes back to the phone, so it gives up at once instead of waiting.
		return a, fmt.Errorf("Pi-hole at %s refused the lookup of %s. If every lookup fails, set Pi-hole's Settings, DNS, Interface settings to \"Permit all origins\" (or FTLCONF_dns_listeningMode=all)", up, questionOf(q))
	}
	return a, nil
}

// questionOf names what a lookup asks for, e.g. "example.com (A)", for the log.
func questionOf(q []byte) string {
	var pr dnsmessage.Parser
	if _, err := pr.Start(q); err != nil {
		return "an unreadable name"
	}
	qq, err := pr.Question()
	if err != nil {
		return "an unreadable name"
	}
	return fmt.Sprintf("%s (%s)", strings.TrimSuffix(qq.Name.String(), "."), strings.TrimPrefix(qq.Type.String(), "Type"))
}

// A connected UDP socket checks the resolver's address and port. Check
// message identity and framing on both transports before returning any data.
func validDNSAnswer(query *dnsmessage.Message, wire []byte) bool {
	var a dnsmessage.Message
	if a.Unpack(wire) != nil || !a.Response || a.ID != query.ID || a.OpCode != query.OpCode || a.Truncated || len(a.Questions) != 1 {
		return false
	}
	x, y := a.Questions[0], query.Questions[0]
	return x.Type == y.Type && x.Class == y.Class && strings.EqualFold(x.Name.String(), y.Name.String())
}

func dnsExchange(network, addr string, q []byte, until time.Time) ([]byte, error) {
	budget := 600 * time.Millisecond
	if network == "tcp" {
		budget = 1200 * time.Millisecond
	}
	if limit := time.Now().Add(budget); limit.Before(until) {
		until = limit
	}
	dialer := net.Dialer{Deadline: until}
	c, err := dialer.Dial(network, addr)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := c.SetDeadline(until); err != nil {
		return nil, err
	}
	if network == "tcp" {
		msg := append([]byte{byte(len(q) >> 8), byte(len(q))}, q...)
		if _, err := c.Write(msg); err != nil {
			return nil, err
		}
		var l [2]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return nil, err
		}
		a := make([]byte, int(l[0])<<8|int(l[1]))
		_, err = io.ReadFull(c, a)
		return a, err
	}
	if _, err := c.Write(q); err != nil {
		return nil, err
	}
	buf := make([]byte, 65535)
	k, err := c.Read(buf)
	return buf[:k], err
}

// ---------- phones' settings ----------

// clientConfig is the phone's WireGuard settings, as the QR code carries them.
func (p *Phones) clientConfig(x WGPeer) string {
	st := p.h.store.Get().WG
	port := st.Port
	if port == 0 {
		port = wgListenPort()
	}
	allowed := wgSelf.String() + "/32"
	if x.All {
		allowed = "0.0.0.0/0, ::/0"
	}
	return fmt.Sprintf("[Interface]\nPrivateKey = %s\nAddress = %s/32\nDNS = %s\n\n[Peer]\nPublicKey = %s\nAllowedIPs = %s\nEndpoint = %s\n",
		x.Key, x.IP, wgSelf, b64(wgPublic(p.priv)), allowed, net.JoinHostPort(st.Endpoint, strconv.Itoa(port)))
}

func qrPNG(text string) (string, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	c.Scale = 6
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(c.PNG()), nil
}

type phoneStat struct {
	Seen   time.Time `json:"seen,omitzero"`
	Rx, Tx int64
}

// stats reads when each phone last connected and how much it sent, by public key.
func (p *Phones) stats() map[string]phoneStat {
	p.mu.Lock()
	dev := p.dev
	p.mu.Unlock()
	out := map[string]phoneStat{}
	if dev == nil {
		return out
	}
	s, err := dev.IpcGet()
	if err != nil {
		return out
	}
	var cur string
	for line := range strings.SplitSeq(s, "\n") {
		k, v, _ := strings.Cut(line, "=")
		switch k {
		case "public_key":
			if b, err := hex.DecodeString(v); err == nil {
				cur = base64.StdEncoding.EncodeToString(b)
			}
		case "last_handshake_time_sec":
			if sec, _ := strconv.ParseInt(v, 10, 64); sec > 0 {
				x := out[cur]
				x.Seen = time.Unix(sec, 0)
				out[cur] = x
			}
		case "rx_bytes", "tx_bytes":
			n, _ := strconv.ParseInt(v, 10, 64)
			x := out[cur]
			if k == "rx_bytes" {
				x.Rx = n
			} else {
				x.Tx = n
			}
			out[cur] = x
		}
	}
	return out
}

func nextWGAddr(peers []WGPeer) (string, error) {
	for a := wgSelf.Next(); wgSubnet.Contains(a) && a.As4()[3] < 255; a = a.Next() {
		if !slices.ContainsFunc(peers, func(x WGPeer) bool { return x.IP == a.String() }) {
			return a.String(), nil
		}
	}
	return "", errors.New("no free tunnel addresses left")
}

func (p *Phones) routes(mux *http.ServeMux) {
	h := p.h
	view := func(x WGPeer, st map[string]phoneStat) map[string]any {
		s := st[x.Pub]
		return map[string]any{"id": x.ID, "name": x.Name, "ip": x.IP, "all": x.All, "created": x.Created, "seen": s.Seen, "rx": s.Rx, "tx": s.Tx}
	}
	mux.HandleFunc("GET /api/phones", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		st := h.store.Get().WG
		stats := p.stats()
		list := []map[string]any{}
		for _, x := range st.Peers {
			list = append(list, view(x, stats))
		}
		p.mu.Lock()
		running, perr, bind, lk := p.dev != nil, p.err, p.bind, p.lookups
		p.mu.Unlock()
		writeJSON(w, 200, map[string]any{"endpoint": st.Endpoint, "port": st.Port, "listenPort": wgListenPort(), "running": running, "error": perr, "phones": list, "dns": h.piholeDNS(), "heard": bind.last(), "lookups": lk, "private": h.dns.view()})
	}))
	mux.HandleFunc("PUT /api/phones/settings", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Endpoint string `json:"endpoint"`
			Port     int    `json:"port"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		in.Endpoint = strings.TrimSpace(in.Endpoint)
		if in.Endpoint == "" || strings.ContainsAny(in.Endpoint, " /:@") && !strings.HasPrefix(in.Endpoint, "[") {
			jsonErr(w, 400, errors.New("give the name (or address) phones reach S71 at, without a port, e.g. vpn.example.com"))
			return
		}
		if in.Port < 0 || in.Port > 65535 {
			jsonErr(w, 400, errors.New("the port is a number from 1 to 65535"))
			return
		}
		_ = h.store.Update(func(st *State) error { st.WG.Endpoint, st.WG.Port = in.Endpoint, in.Port; return nil })
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("POST /api/phones", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Name string `json:"name"`
			All  bool   `json:"all"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" || len(in.Name) > 60 {
			jsonErr(w, 400, errors.New("give the phone a name"))
			return
		}
		if h.store.Get().WG.Endpoint == "" {
			jsonErr(w, 409, errors.New("first set the name phones reach S71 at"))
			return
		}
		k := newWGKey()
		x := WGPeer{ID: randHex(6), Name: in.Name, Key: b64(k), Pub: b64(wgPublic(k)), All: in.All, Created: time.Now()}
		if err := h.store.Update(func(st *State) error {
			ip, err := nextWGAddr(st.WG.Peers)
			x.IP = ip
			if err == nil {
				st.WG.Peers = append(st.WG.Peers, x)
			}
			return err
		}); err != nil {
			jsonErr(w, 409, err)
			return
		}
		p.Apply()
		L.Infof("phones", "%s added the phone %q", who(s), x.Name)
		p.writeConfig(w, x)
	}))
	mux.HandleFunc("GET /api/phones/{id}/config", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		i := slices.IndexFunc(h.store.Get().WG.Peers, func(x WGPeer) bool { return x.ID == r.PathValue("id") })
		if i < 0 {
			jsonErr(w, 404, errors.New("no such phone"))
			return
		}
		p.writeConfig(w, h.store.Get().WG.Peers[i])
	}))
	mux.HandleFunc("PUT /api/phones/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Name string `json:"name"`
			All  bool   `json:"all"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		var x WGPeer
		err := h.store.Update(func(st *State) error {
			i := slices.IndexFunc(st.WG.Peers, func(x WGPeer) bool { return x.ID == r.PathValue("id") })
			if i < 0 {
				return errors.New("no such phone")
			}
			if n := strings.TrimSpace(in.Name); n != "" && len(n) <= 60 {
				st.WG.Peers[i].Name = n
			}
			st.WG.Peers[i].All = in.All
			x = st.WG.Peers[i]
			return nil
		})
		if err != nil {
			jsonErr(w, 404, err)
			return
		}
		p.Apply()
		p.writeConfig(w, x)
	}))
	mux.HandleFunc("DELETE /api/phones/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var name string
		_ = h.store.Update(func(st *State) error {
			st.WG.Peers = slices.DeleteFunc(st.WG.Peers, func(x WGPeer) bool {
				if x.ID == r.PathValue("id") {
					name = x.Name
					return true
				}
				return false
			})
			return nil
		})
		p.Apply()
		if name != "" {
			L.Infof("phones", "%s removed the phone %q", who(s), name)
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}

func (p *Phones) writeConfig(w http.ResponseWriter, x WGPeer) {
	text := p.clientConfig(x)
	img, err := qrPNG(text)
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"id": x.ID, "name": x.Name, "config": text, "qr": img, "file": safeFileName(x.Name) + ".conf"})
}

func safeFileName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 128 && (r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	if out := strings.Trim(b.String(), "-"); out != "" && len(out) <= 15 {
		return out
	} else if len(out) > 15 {
		return out[:15]
	}
	return "s71-phone"
}
