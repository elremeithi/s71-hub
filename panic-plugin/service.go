package main

// The service: keeps the firewall as the lock says, and answers the hub and phones on the home
// network and VPN.
//
// It listens on one port, for home and VPN addresses only:
//
//	GET  /api/panic/challenge      is it locked? With a one-time number to sign
//	POST /api/panic/remote-unlock  a phone's signed unlock, with the hub code
//	POST /v1/hub                   the hub: lock, unlock, hello (sealed with the shared key)
//
// The first two are the same as the hub's, so the phone app needs nothing new: this server's
// address and port go in its second address. An unlock takes the same as at the hub: a key in a
// phone that was set up while the server was unlocked, used with a fingerprint, and the hub code.

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Phone is a phone the hub set up to unlock the server.
type Phone struct {
	ID     string `json:"id"`
	Device string `json:"device"`
	Pub    string `json:"pub"`  // base64 X.509 SubjectPublicKeyInfo, EC P-256
	Seal   string `json:"seal"` // base64 AES key, for the relay
}

// Phones is what the hub last told the plugin.
type Phones struct {
	Phones []Phone `json:"phones"`
	Proof  string  `json:"proof"` // which code the hub checks (codeProof)
}

func (a *App) phonesFile() string { return filepath.Join(a.boot, "phones.json") }

func (a *App) phones() (p Phones) {
	b, _ := os.ReadFile(a.phonesFile())
	_ = json.Unmarshal(b, &p)
	return p
}

type Service struct {
	a       *App
	started time.Time

	mu      sync.Mutex
	nonces  map[string]time.Time
	rates   map[string]*rate
	fails   map[string]*fails
	hubSeen time.Time
	relay   relayState
	kick    chan struct{} // something changed: look now

	once    onceOnly
	pause   func(time.Duration) // after a wrong try
	restRun func(restore bool)
	dial    *net.Dialer // to the relay
}

type rate struct {
	n     int
	reset time.Time
}

type fails struct {
	n     int
	until time.Time
	last  time.Time
}

func newService(a *App) *Service {
	s := &Service{a: a, started: a.now(), nonces: map[string]time.Time{}, rates: map[string]*rate{}, fails: map[string]*fails{},
		kick: make(chan struct{}, 1), pause: time.Sleep, dial: markedDialer()}
	s.restRun = func(restore bool) {
		out, err := a.Rest(restore)
		if err != nil {
			a.notify(true, "Server unlocked, but not everything is back", err.Error()+". "+strings.Join(strings.Fields(out), " "))
		}
	}
	return s
}

func (s *Service) changed() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// ---------- who may connect ----------

// home tells whether an address is on the home network or a VPN you named.
func (s *Service) home(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if ip.IsLoopback() {
		return true
	}
	f := ipv4
	if ip.Is6() {
		f = ipv6
	}
	for _, p := range s.a.fw.opts(f, s.a.settings()).home {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// homeListener hangs up on everyone else before a byte is read, and on anyone holding too many
// connections open.
type homeListener struct {
	net.Listener
	s    *Service
	mu   sync.Mutex
	open map[string]int
}

const maxConnsPerIP = 20

func (l *homeListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ip := addrOf(c.RemoteAddr().String())
		if !ip.IsValid() || !l.s.home(ip) {
			_ = c.Close()
			continue
		}
		k := ipKey(ip)
		l.mu.Lock()
		full := l.open[k] >= maxConnsPerIP
		if !full {
			l.open[k]++
		}
		l.mu.Unlock()
		if full {
			_ = c.Close()
			continue
		}
		return &countedConn{Conn: c, done: sync.OnceFunc(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.open[k]--; l.open[k] <= 0 {
				delete(l.open, k)
			}
		})}, nil
	}
}

type countedConn struct {
	net.Conn
	done func()
}

func (c *countedConn) Close() error { c.done(); return c.Conn.Close() }

func addrOf(hostport string) netip.Addr {
	ap, err := netip.ParseAddrPort(hostport)
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr().Unmap()
}

// ipKey: one IPv6 device has many addresses, so its whole network counts as one.
func ipKey(ip netip.Addr) string {
	if ip = ip.WithZone(""); ip.Is6() {
		p, _ := ip.Prefix(64)
		return p.String()
	}
	return ip.String()
}

// ---------- limits ----------

const perMinute = 60 // requests from one address

func (s *Service) allow(who string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.a.now()
	r := s.rates[who]
	if r == nil || now.After(r.reset) {
		for k, v := range s.rates {
			if now.After(v.reset) {
				delete(s.rates, k)
			}
		}
		r = &rate{reset: now.Add(time.Minute)}
		s.rates[who] = r
	}
	r.n++
	return r.n <= perMinute
}

// wait is how long one has to wait after wrong tries: five are free, then 30 seconds, doubling up
// to an hour, as at the hub.
func (s *Service) wait(who string) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.fails[who]; f != nil {
		return max(0, f.until.Sub(s.a.now()))
	}
	return 0
}

func (s *Service) wrong(who string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.a.now()
	for k, f := range s.fails {
		if now.Sub(f.last) > 24*time.Hour {
			delete(s.fails, k)
		}
	}
	f := s.fails[who]
	if f == nil {
		f = &fails{}
		s.fails[who] = f
	}
	f.n++
	f.last = now
	if f.n >= 5 {
		f.until = now.Add(min(30*time.Second<<min(f.n-5, 7), time.Hour))
	}
}

func (s *Service) right(who ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range who {
		delete(s.fails, w)
	}
}

// ---------- phones ----------

const challengeTTL = 2 * time.Minute

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Service) challenge() map[string]any {
	l := s.a.load()
	out := map[string]any{"active": l.Locked}
	if !l.Locked {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.a.now()
	for k, exp := range s.nonces {
		if now.After(exp) {
			delete(s.nonces, k)
		}
	}
	n := randHex(16)
	if len(s.nonces) < 5000 { // each address gets 60 a minute at most
		s.nonces[n] = now.Add(challengeTTL)
	}
	out["nonce"], out["since"] = n, l.Since
	return out
}

// take uses a one-time number up: each is good for one try.
func (s *Service) take(n string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	exp, ok := s.nonces[n]
	delete(s.nonces, n)
	return ok && s.a.now().Before(exp)
}

// unlockMessage is what the phone signs, the same as for the hub (hub/unlock.go).
func unlockMessage(nonce, keyID string, restore bool) []byte {
	r := "0"
	if restore {
		r = "1"
	}
	return []byte("s71-hub-unlock\n" + nonce + "\n" + keyID + "\n" + r)
}

func parsePub(pub string) (*ecdsa.PublicKey, error) {
	der, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pub))
	if err != nil {
		return nil, errors.New("the key isn't base64")
	}
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, errors.New("the key isn't a public key")
	}
	ek, ok := k.(*ecdsa.PublicKey)
	if !ok || ek.Curve.Params().BitSize != 256 {
		return nil, errors.New("the key must be EC P-256")
	}
	return ek, nil
}

type phoneTry struct {
	Key, Nonce, Sig, Code string
	Restore               bool
}

// phoneUnlock checks a phone's signed unlock and the hub code, then unlocks. from is the
// phone's address, or "relay". Wrong tries count for the address and, once the signature was
// right, for the phone, so going round through the relay gives no more tries.
func (s *Service) phoneUnlock(from string, in phoneTry) (int, error) {
	if !s.a.load().Locked {
		return 409, errors.New("the server isn't locked")
	}
	refuse := func(why string, who ...string) (int, error) {
		for _, w := range who {
			s.wrong(w)
		}
		s.a.log("unlock from a phone refused: %s (%s)", why, from)
		s.pause(400 * time.Millisecond)
		return 403, errors.New(why)
	}
	if d := s.wait(from); d > 0 {
		return 429, fmt.Errorf("too many attempts, try again in %s", d.Round(time.Second))
	}
	if !s.take(in.Nonce) {
		return refuse("the request is too old: try again", from)
	}
	ps := s.a.phones().Phones
	i := slices.IndexFunc(ps, func(p Phone) bool { return p.ID == in.Key })
	if i < 0 {
		return refuse("this server doesn't know the phone's key", from)
	}
	phone := ps[i]
	pub, err := parsePub(phone.Pub)
	sig, err2 := base64.StdEncoding.DecodeString(in.Sig)
	sum := sha256.Sum256(unlockMessage(in.Nonce, phone.ID, in.Restore))
	if err != nil || err2 != nil || !ecdsa.VerifyASN1(pub, sum[:], sig) {
		return refuse("the phone's signature doesn't match", from)
	}
	who := "phone " + phone.ID
	if d := s.wait(who); d > 0 {
		return 429, fmt.Errorf("too many attempts, try again in %s", d.Round(time.Second))
	}
	c, err := s.a.hubConf()
	if err != nil {
		s.a.log("unlock from a phone refused: %v", err)
		return 503, fmt.Errorf("%w. Unlock from Unraid's web page or its terminal instead", err)
	}
	if !c.codeOK(in.Code, s.a.now()) {
		return refuse(map[string]string{"totp": "wrong code", "password": "wrong password"}[c.kind()], from, who)
	}
	s.right(from, who)
	by := "the phone " + phone.Device + " (" + from + ")"
	if from == "relay" {
		by = "the phone " + phone.Device + " (through the relay)"
	}
	l, err := s.a.Unlock(by)
	if err != nil {
		return 500, err
	}
	if len(l.Problems) > 0 {
		s.a.notify(true, "Unlocking the server had problems", strings.Join(l.Problems, "; "))
	} else {
		s.a.notify(false, "Server unlocked", "The firewall lock was ended by "+by+".")
	}
	go s.restRun(in.Restore)
	return 200, nil
}

// ---------- the hub ----------

// openHub opens a message from the hub. Besides what the seal gives, it must be newer than the
// service and than the lock, so one that was caught earlier can't end a later lock. (The hub
// runs on this server: it's the same clock.)
func (s *Service) openHub(body []byte) (key []byte, req request, code int, err error) {
	var e envelope
	if json.Unmarshal(body, &e) != nil || e.K != "hub" {
		return nil, req, 400, errors.New("bad request")
	}
	text, err := s.a.hubKey()
	if err != nil {
		return nil, req, 500, errors.New("the plugin can't read its key on the flash drive")
	}
	key = hubSealKey(text)
	plain, err := sealOpen(key, sealAAD("req", "hub", ""), e)
	if err != nil || json.Unmarshal(plain, &req) != nil || len(req.N) < 16 {
		return nil, req, 401, errors.New("wrong key: copy it from Settings > S71 Panic in Unraid to the hub's container settings")
	}
	now, t := s.a.now(), time.UnixMilli(req.T)
	if d := now.Sub(t); d > 2*time.Minute || d < -2*time.Minute || t.Before(s.started) || req.T < s.a.load().Since || !s.once.first(req.N, now) {
		return key, req, 409, errors.New("an old message")
	}
	return key, req, 200, nil
}

func (s *Service) hubCall(req request) (int, any) {
	s.mu.Lock()
	s.hubSeen = s.a.now()
	s.mu.Unlock()
	switch req.P {
	case "hello":
		var in Phones
		if json.Unmarshal(req.B, &in) != nil || len(in.Phones) > 50 {
			return 400, map[string]string{"error": "bad request"}
		}
		// While locked, the list stays as it was: nothing can be let in during a lock.
		if !s.a.load().Locked {
			b, _ := json.Marshal(in)
			if old, _ := os.ReadFile(s.a.phonesFile()); string(old) != string(b) {
				if err := writeFile(s.a.phonesFile(), b); err != nil {
					return 500, map[string]string{"error": "the plugin can't write to the flash drive: " + err.Error()}
				}
				s.a.log("the hub sent the phones that can unlock: %d", len(in.Phones))
			}
		}
		return 200, s.status()
	case "lock":
		var in struct {
			Until int64
			By    string
		}
		if json.Unmarshal(req.B, &in) != nil {
			return 400, map[string]string{"error": "bad request"}
		}
		_, err := s.a.Lock(in.Until, "the hub: "+oneLine(in.By))
		if err != nil {
			return 500, map[string]string{"error": err.Error()}
		}
		s.changed()
		return 200, s.status()
	case "unlock":
		var in struct{ How string }
		_ = json.Unmarshal(req.B, &in)
		if _, err := s.a.Unlock("the hub: " + oneLine(in.How)); err != nil {
			return 500, map[string]string{"error": err.Error()}
		}
		s.changed()
		return 200, s.status()
	}
	return 404, map[string]string{"error": "this plugin doesn't know that: update it"}
}

func oneLine(v string) string {
	v = strings.Join(strings.Fields(v), " ")
	return string([]rune(v)[:min(200, len([]rune(v)))])
}

// ---------- HTTP ----------

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	reply(w, code, map[string]string{"error": err.Error()})
}

func (s *Service) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/panic/challenge", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, s.challenge()) })
	mux.HandleFunc("POST /api/panic/remote-unlock", func(w http.ResponseWriter, r *http.Request) {
		var in phoneTry
		// the header keeps web pages out: a browser asks first before sending it, and gets no answer
		if r.Header.Get("X-S71") == "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in) != nil {
			fail(w, 400, errors.New("bad request"))
			return
		}
		code, err := s.phoneUnlock(ipKey(addrOf(r.RemoteAddr)), in)
		if err != nil {
			fail(w, code, err)
			return
		}
		s.changed()
		reply(w, 200, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /v1/hub", func(w http.ResponseWriter, r *http.Request) {
		from := ipKey(addrOf(r.RemoteAddr))
		if d := s.wait("hub " + from); d > 0 {
			fail(w, 429, fmt.Errorf("too many wrong keys, try again in %s", d.Round(time.Second)))
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
		if err != nil {
			fail(w, 400, errors.New("bad request"))
			return
		}
		key, req, code, err := s.openHub(body)
		if err != nil {
			if code == 401 {
				s.wrong("hub " + from)
				s.a.log("a message with the wrong key, from %s", from)
			}
			fail(w, code, err)
			return
		}
		s.right("hub " + from)
		code, out := s.hubCall(req)
		reply(w, 200, answer(key, "hub", req.N, code, out))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A proxy passing on someone else's request: it may come from the internet.
		for _, h := range []string{"X-Forwarded-For", "X-Real-Ip", "Forwarded", "Cf-Connecting-Ip"} {
			if r.Header.Get(h) != "" {
				fail(w, 403, errors.New("this address answers only on the home network, not through a proxy"))
				return
			}
		}
		if !s.allow(ipKey(addrOf(r.RemoteAddr))) {
			fail(w, 429, errors.New("too many requests: wait a minute"))
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// listen serves until ctx ends or the port in the settings changes.
func (s *Service) listen(ctx context.Context) {
	said := ""
	for ctx.Err() == nil {
		port := s.a.settings().Port
		if port == 0 {
			sleep(ctx, 5*time.Second)
			continue
		}
		network := "tcp"
		if _, err := os.Stat(s.a.fw.proc + "/if_inet6"); err != nil {
			network = "tcp4"
		}
		l, err := net.Listen(network, fmt.Sprintf(":%d", port))
		if err != nil {
			if said != err.Error() {
				said = err.Error()
				s.a.log("can't listen on port %d, so the hub and phones can't reach the plugin: %v", port, err)
			}
			sleep(ctx, 10*time.Second)
			continue
		}
		said = ""
		s.a.log("listening on port %d, for home and VPN addresses", port)
		srv := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
			WriteTimeout: 2 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
		stop := make(chan struct{})
		go func() {
			for ctx.Err() == nil && s.a.settings().Port == port {
				sleep(ctx, 2*time.Second)
			}
			_ = srv.Close()
			close(stop)
		}()
		_ = srv.Serve(&homeListener{Listener: l, s: s, open: map[string]int{}})
		<-stop
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// Run is the service.
func (s *Service) Run(ctx context.Context) {
	if _, err := s.a.hubKey(); err != nil {
		s.a.log("can't keep the hub's key on the flash drive: %v", err)
	}
	go s.listen(ctx)
	go s.runRelay(ctx)
	var last time.Time
	var was bool
	every := time.Duration(0)
	for {
		l := s.a.load()
		if l.Locked != was || time.Since(last) >= every {
			var ok bool
			l, ok = s.a.Match()
			was, last = l.Locked, time.Now()
			switch {
			case !ok:
				every = 20 * time.Second // don't hammer a firewall that refuses
			case l.Locked:
				every = 3 * time.Second
			default:
				every = time.Minute
			}
		}
		s.writeState()
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
		case <-time.After(time.Second):
		}
	}
}
