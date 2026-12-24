package relay

import (
	"bufio"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

// Private is a tracker and relay for one owner's devices: both on one port, and only for those
// who know its key (see Address). There is no way to run it without a key.
//
// Each connection is one of these:
//   - TLS, from today's apps: the device proves its ID with its certificate and that it knows the
//     key, without sending it; then come HTTP (tracker) or the relay's lines, inside the TLS.
//   - plain HTTP, from older apps: the key is in the path of the tracker address.
//   - plain relay lines, from older apps: they carry no key, so they are taken only from a device
//     that asked the tracker with the key from the same network in the last quarter of an hour.
//
// Anything else is closed. Strangers get few places and little time, and learn nothing.
type Private struct {
	Version string

	key     string
	oldApps bool
	relay   *Server
	tracker *Tracker
	web     *http.Server
	webIn   *handoff
	tls     *tls.Config
	door    door
	open    atomic.Int64
	started time.Time

	mu      sync.Mutex
	devices map[string]*PrivateDevice
	old     map[string]time.Time // "device network" of older apps that showed the key -> until when
	refused int64
	refLast time.Time // the last one turned away
	refLog  time.Time // and the last one logged
}

type PrivateOptions struct {
	Key     string
	Rate    int64 // bytes/sec for everything relayed, 0 = no limit
	OldApps bool  // let in apps that can only send the key in the clear
	Version string
}

// PrivateDevice is one device in the status.
type PrivateDevice struct {
	Device string    `json:"device"`
	Online bool      `json:"online"` // connected to the relay now
	Old    bool      `json:"old"`    // an older app: its connection to the server isn't encrypted
	IP     string    `json:"ip"`
	Via    string    `json:"via,omitempty"` // the server address it used
	Seen   time.Time `json:"seen"`
}

type PrivateStatus struct {
	Service     string          `json:"service"`
	Version     string          `json:"version"`
	Started     time.Time       `json:"started"`
	Relaying    int             `json:"relaying"` // connections being relayed now
	Relayed     int64           `json:"relayed"`  // and since the start
	Bytes       int64           `json:"bytes"`
	Refused     int64           `json:"refused"` // connections turned away since the start
	LastRefused time.Time       `json:"lastRefused,omitzero"`
	Devices     []PrivateDevice `json:"devices"`
}

const (
	maxOpen        = 512 // connections in all
	maxStrangers   = 64  // of those, ones that haven't shown the key
	maxPerStranger = 16  // from one address
	maxRelaying    = 64
	maxControl     = 4 // a device's control connections: one per address it has for the server
	maxDevices     = 500
	strangerTime   = 15 * time.Second
)

// oldWait is how long an older app's relay connection waits for its tracker request, which it
// sends at about the same time.
var oldWait = 10 * time.Second

func NewPrivate(o PrivateOptions) (*Private, error) {
	if !ValidKey(o.Key) {
		return nil, errors.New("the key must be 24 to 64 letters and digits")
	}
	cert, err := selfSigned()
	if err != nil {
		return nil, err
	}
	p := &Private{Version: o.Version, key: o.Key, oldApps: o.OldApps, relay: NewServer(), tracker: NewTracker(), started: time.Now(),
		devices: map[string]*PrivateDevice{}, old: map[string]time.Time{}}
	p.relay.Allow, p.relay.MaxSessions, p.relay.PerDevice = p.allow, maxRelaying, maxControl
	if o.Rate > 0 {
		p.relay.Limit = rate.NewLimiter(rate.Limit(o.Rate), int(max(o.Rate/8, 256<<10)))
	}
	p.tracker.max = 10000
	p.tls = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert, NextProtos: []string{privateProto}}
	p.webIn = &handoff{ch: make(chan net.Conn), done: make(chan struct{})}
	p.web = &http.Server{Handler: http.HandlerFunc(p.serveHTTP), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0),
		ConnContext: func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, callerKey{}, c) }}
	return p, nil
}

// Serve takes connections until ln closes.
func (p *Private) Serve(ln net.Listener) error {
	p.webIn.addr = ln.Addr()
	go func() { _ = p.web.Serve(p.webIn) }()
	defer p.web.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				p.tracker.expire(now)
				p.forget(now)
			}
		}
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			time.Sleep(100 * time.Millisecond) // out of file handles, for example
			continue
		}
		go p.handle(c)
	}
}

// caller is one connection, with what is known about who is on the other end.
type caller struct {
	net.Conn
	r     *bufio.Reader // starts with the bytes already looked at
	ip    netip.Addr
	dev   string // proven by its certificate; "" for an older app
	leave func() // gives back its place among the strangers
	gone  func()
}

type callerKey struct{}

func (c *caller) Read(b []byte) (int, error) { return c.r.Read(b) }
func (c *caller) known()                     { c.leave() } // it gave a token the relay made for it
func (c *caller) Close() error {
	c.leave()
	c.gone()
	return c.Conn.Close()
}

func (p *Private) handle(raw net.Conn) {
	ip := addrOf(raw.RemoteAddr())
	leave, ok := p.door.enter(ip)
	if p.open.Add(1) > maxOpen || !ok {
		p.open.Add(-1)
		leave()
		p.refuse(ip, "too many connections")
		raw.Close()
		return
	}
	c := &caller{Conn: raw, r: bufio.NewReader(raw), ip: ip, leave: leave, gone: sync.OnceFunc(func() { p.open.Add(-1) })}
	_ = c.SetDeadline(time.Now().Add(strangerTime))
	first, err := c.r.Peek(1)
	if err != nil {
		c.Close()
		return
	}
	if first[0] == 0x16 { // a TLS handshake
		if c = p.introduce(c); c == nil {
			return
		}
		if first, err = c.r.Peek(1); err != nil {
			c.Close()
			return
		}
	} else if !p.oldApps {
		p.refuse(ip, "not encrypted")
		c.Close()
		return
	}
	switch first[0] {
	case 'G', 'P', 'H': // GET, POST, HEAD
		_ = c.SetDeadline(time.Time{}) // the web server sets its own
		p.webIn.give(c)
	case 'R', 'C', 'A': // REGISTER, CONNECT, ACCEPT
		_ = c.SetDeadline(time.Now().Add(strangerTime + 30*time.Second))
		p.relay.handle(c)
	default:
		p.refuse(ip, "not a Syncking device")
		c.Close()
	}
}

// introduce does the TLS handshake and checks that the device knows the key. It returns the
// connection inside the TLS, or nil after closing it.
func (p *Private) introduce(c *caller) *caller {
	tc := tls.Server(c, p.tls)
	fail := func(why string) *caller {
		p.refuse(c.ip, why)
		c.Close()
		return nil
	}
	if err := tc.Handshake(); err != nil {
		return fail("not a Syncking device")
	}
	cs := tc.ConnectionState()
	pub, ok := cs.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	if !ok {
		return fail("not a Syncking device")
	}
	theirs, err1 := proof(p.key, "device", cs)
	mine, err2 := proof(p.key, "server", cs)
	line, err := ReadLine(tc, 128)
	if err != nil || err1 != nil || err2 != nil {
		return fail("no key")
	}
	if !hmac.Equal([]byte(line), []byte("KEY "+theirs)) {
		_, _ = tc.Write([]byte("ERR key\n"))
		return fail("wrong key")
	}
	if _, err := tc.Write([]byte("OK " + mine + "\n")); err != nil {
		c.Close()
		return nil
	}
	c.leave()
	return &caller{Conn: tc, r: bufio.NewReader(tc), ip: c.ip, dev: DeviceID(pub), leave: c.leave, gone: c.gone}
}

// allow decides whether a relay connection may act as a device.
func (p *Private) allow(nc net.Conn, dev string) bool {
	c, ok := nc.(*caller)
	if !ok || dev == "" || len(dev) > 64 {
		return false
	}
	if c.dev != "" {
		if c.dev != dev {
			return false
		}
	} else {
		// An older app: its tracker request, with the key, may be a moment behind.
		until := time.Now().Add(oldWait)
		for !p.knownOld(dev, c.ip) {
			if time.Now().After(until) {
				p.refuse(c.ip, "no key")
				return false
			}
			time.Sleep(250 * time.Millisecond)
		}
		if p.relay.heldBy(dev, func(x net.Conn) bool { o, ok := x.(*caller); return ok && o.dev != "" }) {
			return false // a device that proved who it is keeps its place
		}
		c.leave()
	}
	p.saw(dev, c, "")
	return true
}

// heldBy says whether a control connection of the device passes the test.
func (s *Server) heldBy(dev string, test func(net.Conn) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.ctrl[dev], test)
}

// ---------- the tracker over HTTP ----------

func (p *Private) serveHTTP(w http.ResponseWriter, r *http.Request) {
	c := r.Context().Value(callerKey{}).(*caller)
	rest, ok := p.pathKey(r.URL.Path)
	if !ok {
		p.refuse(c.ip, "wrong key")
		w.Header().Set("Connection", "close")
		http.NotFound(w, r)
		return
	}
	c.leave()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case rest == "" || rest == "/":
		_ = json.NewEncoder(w).Encode(map[string]any{"service": "syncking-server", "version": p.Version, "private": true})
	case rest == "/announce" && r.Method == http.MethodPost:
		p.announce(w, r, c)
	default:
		http.NotFound(w, r)
	}
}

// pathKey checks the key in /key-<key>/... and returns what follows.
func (p *Private) pathKey(path string) (rest string, ok bool) {
	key, rest := strings.TrimPrefix(path, "/key-"), ""
	if i := strings.IndexByte(key, '/'); i >= 0 {
		key, rest = key[:i], key[i:]
	}
	return rest, strings.HasPrefix(path, "/key-") && subtle.ConstantTimeCompare([]byte(key), []byte(p.key)) == 1
}

// reHost is what a device may have in its server address: a name or an address, and a port.
var reHost = regexp.MustCompile(`^([A-Za-z0-9._-]{1,253}|\[[0-9A-Fa-f:.%]{2,60}\]):[0-9]{1,5}$`)

func (p *Private) announce(w http.ResponseWriter, r *http.Request, c *caller) {
	var a Announce
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&a); err != nil || !a.Valid() ||
		slices.ContainsFunc(a.Addrs, func(s string) bool { return len(s) > 280 }) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if c.dev != "" && c.dev != a.Device {
		http.Error(w, "that's another device's ID", http.StatusForbidden)
		return
	}
	self := "" // the server's address as this device has it
	if reHost.MatchString(r.Host) {
		self = r.Host
	}
	if c.dev == "" {
		p.showedKey(a.Device, c.ip)
	}
	p.saw(a.Device, c, self)

	e := &trackerEntry{port: a.Port, proven: c.dev != "", local: c.ip.IsLoopback()}
	if a.Port > 0 && a.Port < 65536 && !e.local {
		e.addrs = append(e.addrs, netip.AddrPortFrom(c.ip, uint16(a.Port)).String())
	}
	for _, x := range a.Addrs[:min(len(a.Addrs), 16)] {
		// Its own relay entry for this server is left out: each device is told below to use the
		// address that it reaches the server at itself.
		if self == "" || x != "relay://"+self {
			e.addrs = append(e.addrs, x)
		}
	}
	reachable := p.relay.registered()
	resp, err := p.tracker.announce(a, e, func(dev string, x *trackerEntry) []string {
		addrs := slices.Clone(x.addrs)
		if self == "" {
			return addrs
		}
		if x.local && x.port > 0 { // the hub's own Syncking: at the server's address, on its own port
			host, _, _ := net.SplitHostPort(self)
			addrs = append([]string{net.JoinHostPort(host, strconv.Itoa(x.port))}, addrs...)
		}
		if reachable[dev] {
			addrs = append(addrs, "relay://"+self)
		}
		return addrs
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// ---------- who is there ----------

// showedKey lets an older app use the relay for a while: the device, from the network it asked from.
func (p *Private) showedKey(dev string, ip netip.Addr) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.old) < 4*maxDevices {
		p.old[dev+" "+network(ip)] = time.Now().Add(announceTTL)
	}
}

func (p *Private) knownOld(dev string, ip netip.Addr) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Now().Before(p.old[dev+" "+network(ip)])
}

// network is what one household shares: an IPv4 address, or an IPv6 /64. Neighbouring IPv4
// addresses belong to other people (a mobile provider's customers), so they don't count, even if
// that leaves out an older app whose provider gives each connection another address.
func network(ip netip.Addr) string {
	if ip.Is4() {
		return ip.String()
	}
	n, _ := ip.Prefix(64)
	return n.String()
}

func (p *Private) saw(dev string, c *caller, via string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.devices[dev]
	if d == nil {
		if len(p.devices) >= maxDevices {
			return
		}
		d = &PrivateDevice{Device: dev}
		p.devices[dev] = d
	}
	d.Old, d.IP, d.Seen, d.Via = c.dev == "", c.ip.String(), time.Now(), cmp.Or(via, d.Via)
}

// refuse counts a connection that was turned away, and logs at most one a minute.
func (p *Private) refuse(ip netip.Addr, why string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refused++
	p.refLast = time.Now()
	if p.refLast.Sub(p.refLog) > time.Minute {
		p.refLog = p.refLast
		log.Printf("refused a connection from %s: %s (%d refused since the start)", ip, why, p.refused)
	}
}

// forget drops what is too old to matter: a day for devices, the time given for older apps' keys.
func (p *Private) forget(now time.Time) {
	up := p.relay.registered()
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, until := range p.old {
		if now.After(until) {
			delete(p.old, k)
		}
	}
	for dev, d := range p.devices {
		if !up[dev] && now.Sub(d.Seen) > 24*time.Hour {
			delete(p.devices, dev)
		}
	}
}

func (p *Private) Status() PrivateStatus {
	up := p.relay.registered()
	_, relayed, bytes := p.relay.Stats()
	p.relay.mu.Lock()
	active := p.relay.active
	p.relay.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	st := PrivateStatus{Service: "syncking-server", Version: p.Version, Started: p.started, Relaying: active, Relayed: relayed, Bytes: bytes,
		Refused: p.refused, LastRefused: p.refLast, Devices: []PrivateDevice{}}
	for _, d := range p.devices {
		x := *d
		x.Online = up[d.Device]
		st.Devices = append(st.Devices, x)
	}
	slices.SortFunc(st.Devices, func(a, b PrivateDevice) int { return cmp.Compare(a.Device, b.Device) })
	return st
}

// ---------- strangers ----------

// door limits connections that haven't shown the key yet, so strangers can't use up the server.
type door struct {
	mu   sync.Mutex
	n    int
	byIP map[netip.Addr]int
}

func (d *door) enter(ip netip.Addr) (leave func(), ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.byIP == nil {
		d.byIP = map[netip.Addr]int{}
	}
	if d.n >= maxStrangers || d.byIP[ip] >= maxPerStranger {
		return func() {}, false
	}
	d.n++
	d.byIP[ip]++
	return sync.OnceFunc(func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.n--
		if d.byIP[ip]--; d.byIP[ip] <= 0 {
			delete(d.byIP, ip)
		}
	}), true
}

func addrOf(a net.Addr) netip.Addr {
	if t, ok := a.(*net.TCPAddr); ok {
		return t.AddrPort().Addr().Unmap().WithZone("")
	}
	return netip.IPv4Unspecified()
}

// handoff is a listener that gives the web server the connections that turned out to be HTTP.
type handoff struct {
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
	addr net.Addr
}

func (h *handoff) give(c net.Conn) {
	select {
	case h.ch <- c:
	case <-h.done:
		c.Close()
	}
}

func (h *handoff) Accept() (net.Conn, error) {
	select {
	case c := <-h.ch:
		return c, nil
	case <-h.done:
		return nil, net.ErrClosed
	}
}

func (h *handoff) Close() error   { h.once.Do(func() { close(h.done) }); return nil }
func (h *handoff) Addr() net.Addr { return h.addr }

// selfSigned makes the certificate for this run. Nobody checks it: the proof of the key, which
// covers the TLS connection, is what tells devices that this is their server.
func selfSigned() (tls.Certificate, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "syncking"},
		NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().Add(30 * 365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, err
}
