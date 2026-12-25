package main

// Private DNS for phones that don't use the tunnel: Android's own setting of that name sends every
// lookup over TLS (RFC 7858) to a server by its name, and needs no app and no VPN. The hub answers
// there and asks Pi-hole.
//
// Android can't send a password, so each phone has a name of its own with a long random part, which
// is what lets it in. A caller with another name doesn't even get to see the certificate, so this
// isn't an open DNS server. All the names end in one domain, and one certificate for *.domain covers
// them. It comes from Nginx Proxy Manager, which also renews it.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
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

	"golang.org/x/net/dns/dnsmessage"
)

// DNSState is what's set for Private DNS, in state.json.
type DNSState struct {
	On     bool       `json:"on,omitempty"`
	Domain string     `json:"domain,omitempty"` // the phones' names end in it
	Phones []DNSPhone `json:"phones,omitempty"`
}

type DNSPhone struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Label   string    `json:"label"` // the first part of its DNS name, which is its secret
	IP      string    `json:"ip"`    // it has none of its own here: Pi-hole lists the phone by this one
	Created time.Time `json:"created"`
}

// dnsSubnet is where those addresses come from, next to the tunnel's.
var dnsSubnet = netip.MustParsePrefix("10.71.1.0/24")

const (
	dnsIdle      = 60 * time.Second // Android closes after 20 s without a lookup
	dnsAtOnce    = 16               // lookups of one connection being answered
	dnsPerWindow = 1500             // lookups of one phone in dnsWindow; a heavy page takes about 100
	dnsWindow    = 10 * time.Second
)

type dnsStat struct {
	Seen   time.Time
	OK     int64
	Failed int64
	start  time.Time // of the window that n counts in
	n      int
}

// PhoneDNS answers phones' lookups over TLS.
type PhoneDNS struct {
	h    *Hub
	file string // the certificate, kept for a start without Nginx Proxy Manager

	mu      sync.Mutex
	l       net.Listener
	conns   map[net.Conn]string // with the phone's id
	cert    *tls.Certificate
	problem string // why the port isn't open
	certErr string // why there is no (newer) certificate
	stats   map[string]*dnsStat
	heard   int64 // connections that reached the port, also of strangers
	heardAt time.Time

	roots *x509.CertPool // what counts as a real certificate: nil for the usual ones (tests have their own)
}

func newPhoneDNS(h *Hub, dir string) *PhoneDNS {
	d := &PhoneDNS{h: h, file: filepath.Join(dir, "phone-dns.pem"), conns: map[net.Conn]string{}, stats: map[string]*dnsStat{}}
	if b, err := os.ReadFile(d.file); err == nil {
		d.cert, _ = readCert(b)
	}
	return d
}

func dnsListen() string {
	v := strings.TrimSpace(env("PHONE_DNS_LISTEN", ":853"))
	if !strings.Contains(v, ":") {
		v = ":" + v
	}
	return v
}

// On says whether phones can use it.
func (d *PhoneDNS) On() bool {
	st := d.h.store.Get().DNS
	return st.On && st.Domain != "" && d.h.serviceOn("pihole") && (d.h.panic == nil || !d.h.panic.Locked())
}

// Apply opens or closes the port to match the settings.
func (d *PhoneDNS) Apply() {
	d.mu.Lock()
	defer d.mu.Unlock()
	st := d.h.store.Get().DNS
	if !d.On() { // asked with the lock held, so that the panic button can't come in between
		d.stopLocked()
		return
	}
	for c, id := range d.conns { // a phone that was taken out, or got another name
		if !slices.ContainsFunc(st.Phones, func(p DNSPhone) bool { return p.ID == id }) {
			_ = c.Close()
		}
	}
	if d.l != nil {
		return
	}
	err := ownPortErr(portOf(dnsListen()), d.h.portsTaken())
	var l net.Listener
	if err == nil {
		l, err = net.Listen("tcp", dnsListen())
	}
	if err != nil {
		d.problem = err.Error()
		L.Once("phone-dns-port", time.Hour, "phones", "error", "port %s can't be opened, so Private DNS doesn't work: %v", portOf(dnsListen()), err)
		return
	}
	d.l, d.problem = l, ""
	L.Infof("phones", "listening on port %s for phones' Private DNS", portOf(dnsListen()))
	go d.accept(&dropConns{Listener: l, slots: newDropSlots(32, 256)}, l)
}

func (d *PhoneDNS) stopLocked() {
	d.problem = ""
	if d.l == nil {
		return
	}
	_ = d.l.Close()
	d.l = nil
	for c := range d.conns {
		_ = c.Close()
	}
	L.Infof("phones", "Private DNS is closed")
}

func (d *PhoneDNS) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopLocked()
}

// Run keeps the certificate fresh, and opens the port again when something else had it.
func (d *PhoneDNS) Run(ctx context.Context) {
	var next time.Time
	for {
		d.Apply()
		if now := time.Now(); d.On() && now.After(next) {
			next = now.Add(12 * time.Hour)
			if err := d.refresh(ctx); err != nil && !d.certFits() {
				next = now.Add(5 * time.Minute)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// ---------- the certificate ----------

// readCert reads a certificate with its chain and its key, all in one text.
func readCert(b []byte) (*tls.Certificate, error) {
	c, err := tls.X509KeyPair(b, b)
	if err != nil {
		return nil, err
	}
	if c.Leaf == nil {
		c.Leaf, err = x509.ParseCertificate(c.Certificate[0])
	}
	return &c, err
}

func certFor(c *tls.Certificate, domain string) bool {
	return c != nil && c.Leaf != nil && domain != "" && c.Leaf.VerifyHostname("x."+domain) == nil && time.Now().Before(c.Leaf.NotAfter)
}

func (d *PhoneDNS) certFits() bool {
	domain := d.h.store.Get().DNS.Domain
	d.mu.Lock()
	defer d.mu.Unlock()
	return certFor(d.cert, domain)
}

// refresh takes the certificate from Nginx Proxy Manager when that has a newer one.
func (d *PhoneDNS) refresh(ctx context.Context) error {
	domain := d.h.store.Get().DNS.Domain
	err := d.fetch(ctx, domain)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.certErr = ""
	if err != nil {
		d.certErr = err.Error()
		if d.cert == nil || time.Until(d.cert.Leaf.NotAfter) < 14*24*time.Hour {
			L.Once("phone-dns-cert", 24*time.Hour, "phones", "warn", "no new certificate for Private DNS: %v", err)
		}
	}
	return err
}

func (d *PhoneDNS) fetch(ctx context.Context, domain string) error {
	n := d.h.nginx
	if n == nil || !n.Connected() {
		return errors.New("the certificate comes from Nginx Proxy Manager: connect it on the Nginx page first")
	}
	ctx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	all, err := n.certs(ctx)
	if err != nil {
		return err
	}
	var best *ngxCert
	other := false
	for _, c := range all {
		if !slices.ContainsFunc(c.Names, func(s string) bool { return strings.EqualFold(s, "*."+domain) }) {
			continue
		}
		if c.Provider != "letsencrypt" { // it doesn't hand those out
			other = true
			continue
		}
		if best == nil || c.until().After(best.until()) {
			best = &c
		}
	}
	switch {
	case best == nil && other:
		return fmt.Errorf("the certificate for *.%s was uploaded, and Nginx Proxy Manager only hands out the ones it got from Let's Encrypt itself", domain)
	case best == nil:
		return fmt.Errorf("there's no certificate for *.%s yet", domain)
	}
	d.mu.Lock()
	have := d.cert
	d.mu.Unlock()
	if certFor(have, domain) && !best.until().After(have.Leaf.NotAfter.Add(24*time.Hour)) {
		return nil
	}
	var b []byte
	if err := n.call(ctx, "GET", fmt.Sprintf("/nginx/certificates/%d/download", best.ID), nil, &b); err != nil {
		return err
	}
	text, err := certFromZip(b)
	if err != nil {
		return err
	}
	c, err := readCert(text)
	if err != nil {
		return fmt.Errorf("the certificate from Nginx Proxy Manager can't be read: %w", err)
	}
	if !certFor(c, domain) {
		return fmt.Errorf("the certificate for *.%s in Nginx Proxy Manager has run out: renew it on the Nginx page", domain)
	}
	if err := writeFileAtomic(d.file, text, 0o600); err != nil {
		L.Warnf("phones", "can't keep the certificate for Private DNS: %v", err)
	}
	d.mu.Lock()
	d.cert = c
	d.mu.Unlock()
	L.Infof("phones", "Private DNS uses the certificate for *.%s, good until %s", domain, c.Leaf.NotAfter.Format("2 January 2006"))
	return nil
}

// certFromZip takes the certificate, its chain and its key out of the download: cert1.pem,
// chain1.pem, fullchain1.pem and privkey1.pem, with a number that grows at each renewal.
func certFromZip(b []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, errors.New("Nginx Proxy Manager didn't send the certificate's files")
	}
	var out bytes.Buffer
	for _, want := range []string{"fullchain", "privkey"} {
		i := slices.IndexFunc(zr.File, func(f *zip.File) bool { return strings.HasPrefix(filepath.Base(f.Name), want) })
		if i < 0 {
			return nil, fmt.Errorf("the certificate's files from Nginx Proxy Manager have no %s", want)
		}
		rc, err := zr.File[i].Open()
		if err != nil {
			return nil, err
		}
		p, err := io.ReadAll(io.LimitReader(rc, 1<<20))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		if blk, _ := pem.Decode(p); blk == nil {
			return nil, fmt.Errorf("%s from Nginx Proxy Manager is no certificate file", zr.File[i].Name)
		}
		out.Write(bytes.TrimSpace(p))
		out.WriteByte('\n')
	}
	return out.Bytes(), nil
}

// ---------- answering ----------

// phoneNamed is the phone that a full name belongs to.
func (d *PhoneDNS) phoneNamed(name string) (DNSPhone, bool) {
	st := d.h.store.Get().DNS
	label, ok := strings.CutSuffix(strings.ToLower(strings.TrimSuffix(name, ".")), "."+st.Domain)
	if !ok || !d.On() {
		return DNSPhone{}, false
	}
	i := slices.IndexFunc(st.Phones, func(p DNSPhone) bool { return p.Label == label })
	if i < 0 {
		return DNSPhone{}, false
	}
	return st.Phones[i], true
}

var errDNSStranger = errors.New("not a phone of this hub")

func (d *PhoneDNS) accept(l, own net.Listener) {
	conf := &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(hi *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if _, ok := d.phoneNamed(hi.ServerName); !ok {
			return nil, errDNSStranger
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.cert == nil {
			return nil, errors.New("no certificate yet")
		}
		return d.cert, nil
	}}
	for {
		c, err := l.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			d.mu.Lock()
			if d.l == own { // it wasn't closed on purpose: Run opens it again
				d.l, d.problem = nil, err.Error()
			}
			d.mu.Unlock()
			return
		}
		d.mu.Lock()
		d.heard++
		d.heardAt = time.Now()
		d.mu.Unlock()
		go d.serve(tls.Server(c, conf))
	}
}

func (d *PhoneDNS) serve(c *tls.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if err := c.Handshake(); err != nil {
		return
	}
	// Asked again here: a connection that carries on an earlier one doesn't ask for the certificate.
	p, ok := d.phoneNamed(c.ConnectionState().ServerName)
	if !ok {
		return
	}
	src := netip.MustParseAddr(p.IP)
	d.mu.Lock()
	d.conns[c] = p.ID
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.conns, c)
		d.mu.Unlock()
	}()
	if _, ok := d.phoneNamed(p.Label + "." + d.h.store.Get().DNS.Domain); !ok { // taken out just now
		return
	}

	var (
		wg    sync.WaitGroup
		write sync.Mutex
		slots = make(chan struct{}, dnsAtOnce)
	)
	defer wg.Wait()
	for {
		_ = c.SetReadDeadline(time.Now().Add(dnsIdle))
		var n [2]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(n[:]))
		if _, err := io.ReadFull(c, q); err != nil || len(q) < 12 {
			return
		}
		if !d.mayAsk(p.ID) {
			L.Once("phone-dns-many-"+p.ID, time.Hour, "phones", "warn", "%s sends too many lookups through Private DNS, so it was cut off for a moment", p.Name)
			return
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			a := d.answer(p, src, q)
			if a == nil {
				return
			}
			write.Lock()
			defer write.Unlock()
			_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
			_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...))
		})
	}
}

// mayAsk counts a lookup, and says whether the phone may still have it answered.
func (d *PhoneDNS) mayAsk(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.stats[id]
	if s == nil {
		s = &dnsStat{}
		d.stats[id] = s
	}
	now := time.Now()
	if now.Sub(s.start) > dnsWindow {
		s.start, s.n = now, 0
	}
	s.n++
	s.Seen = now
	return s.n <= dnsPerWindow
}

func (d *PhoneDNS) answer(p DNSPhone, src netip.Addr, q []byte) []byte {
	a, err := d.h.phones.resolve(src, q)
	d.mu.Lock()
	if s := d.stats[p.ID]; s != nil {
		if err != nil {
			s.Failed++
		} else {
			s.OK++
		}
	}
	d.mu.Unlock()
	if err != nil {
		L.Once("phone-dns-fail", time.Minute, "phones", "warn", "a lookup from %s failed: %v", p.Name, err)
	}
	if a == nil {
		a = dnsFailed(q)
	}
	return a
}

// dnsFailed says that a lookup can't be answered now, so that the phone doesn't wait for it.
func dnsFailed(q []byte) []byte {
	var pr dnsmessage.Parser
	head, err := pr.Start(q)
	if err != nil {
		return nil
	}
	qs, err := pr.AllQuestions()
	if err != nil {
		return nil
	}
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: head.ID, Response: true, OpCode: head.OpCode, RecursionDesired: head.RecursionDesired, RecursionAvailable: true, RCode: dnsmessage.RCodeServerFailure}, Questions: qs}
	b, err := m.Pack()
	if err != nil {
		return nil
	}
	return b
}

// ---------- the page ----------

func (d *PhoneDNS) view() map[string]any {
	st := d.h.store.Get().DNS
	d.mu.Lock()
	defer d.mu.Unlock()
	list := []map[string]any{}
	for _, p := range st.Phones {
		m := map[string]any{"id": p.ID, "name": p.Name, "host": p.Label + "." + st.Domain, "ip": p.IP, "ok": 0, "failed": 0}
		if s := d.stats[p.ID]; s != nil {
			m["seen"], m["ok"], m["failed"] = s.Seen, s.OK, s.Failed
		}
		list = append(list, m)
	}
	cert := map[string]any{"ok": certFor(d.cert, st.Domain), "problem": d.certErr, "nginx": d.h.nginx != nil && d.h.nginx.Connected()}
	if d.cert != nil && d.cert.Leaf != nil {
		cert["until"] = d.cert.Leaf.NotAfter
	}
	out := map[string]any{"on": st.On, "domain": st.Domain, "phones": list, "port": portOf(dnsListen()), "up": d.l != nil, "problem": d.problem, "cert": cert, "heard": d.heard}
	if d.heard > 0 {
		out["heardAt"] = d.heardAt
	}
	return out
}

// dnsReach is what a look from the outside gave.
type dnsReach struct {
	OK   bool   `json:"ok"`
	Text string `json:"text"`
	More string `json:"more,omitempty"`
}

// check goes to a phone's name as the phone would. dial and look are the network's.
func (d *PhoneDNS) check(ctx context.Context, p DNSPhone, look func(context.Context, string) ([]netip.Addr, error), dial func(context.Context, string, string) (net.Conn, error)) dnsReach {
	domain := d.h.store.Get().DNS.Domain
	host := p.Label + "." + domain
	ctx, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	addrs, err := look(ctx, host)
	if none := new(net.DNSError); err != nil && !(errors.As(err, &none) && none.IsNotFound) {
		return dnsReach{Text: "The name can't be looked up from here now. Try again in a moment.", More: err.Error()}
	}
	if len(addrs) == 0 {
		return dnsReach{Text: fmt.Sprintf("The name leads nowhere yet. Where your domain's DNS is, add a record for *.%s that leads to your home's address.", domain)}
	}
	for _, a := range addrs {
		if inPrefixes(a.Unmap(), cloudflareRanges) {
			return dnsReach{Text: fmt.Sprintf("The name leads to Cloudflare's proxy, which only passes on websites. In Cloudflare, set the record for *.%s to DNS only (the grey cloud).", domain)}
		}
	}
	if !d.certFits() {
		return dnsReach{Text: "There is no certificate yet, so phones can't connect."}
	}
	away := "Couldn't get through to port 853. Forward that TCP port on your router to this server, and give the RaidPilot container the port. Some routers also don't let the server call your home's address from inside. Then only the phone can tell, on mobile data."
	c, err := dial(ctx, "tcp", net.JoinHostPort(addrs[0].Unmap().String(), "853"))
	if err != nil {
		return dnsReach{Text: away, More: err.Error()}
	}
	defer c.Close()
	dl, _ := ctx.Deadline()
	_ = c.SetDeadline(dl)
	t := tls.Client(c, &tls.Config{ServerName: host, RootCAs: d.roots})
	if err := t.Handshake(); err != nil {
		var bad *tls.CertificateVerificationError
		if errors.As(err, &bad) {
			return dnsReach{Text: "Port 853 answers with a certificate that phones don't accept. Does something else have that port?", More: err.Error()}
		}
		return dnsReach{Text: "Something answers on port 853, but it isn't this RaidPilot.", More: err.Error()}
	}
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: 853, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("example.com."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	b, _ := q.Pack()
	_, err = t.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...))
	a := make([]byte, 14)
	if err == nil {
		_, err = io.ReadFull(t, a)
	}
	if err != nil {
		return dnsReach{Text: "It's reached, but a lookup gets no answer.", More: err.Error()}
	}
	if code := a[5] & 0x0f; code != 0 {
		return dnsReach{Text: "It's reached, but Pi-hole doesn't answer. Check Pi-hole's settings here."}
	}
	return dnsReach{OK: true, Text: "It works: the name leads here, and a lookup was answered."}
}

func (d *PhoneDNS) routes(mux *http.ServeMux) {
	h := d.h
	show := func(w http.ResponseWriter) { writeJSON(w, 200, d.view()) }
	mux.HandleFunc("PUT /api/phones/private", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			On     *bool   `json:"on"`
			Domain *string `json:"domain"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		domain := ""
		if in.Domain != nil {
			l, err := ngxNames(*in.Domain, "")
			if err != nil || len(l) != 1 {
				jsonErr(w, 400, errors.New("enter the domain that the phones' names end in, like dns.example.com"))
				return
			}
			domain = strings.TrimPrefix(l[0], "*.")
		}
		err := h.store.Update(func(st *State) error {
			if domain != "" {
				st.DNS.Domain = domain
			}
			if in.On != nil {
				if *in.On && st.DNS.Domain == "" {
					return errors.New("first enter the domain that the phones' names end in")
				}
				st.DNS.On = *in.On
			}
			return nil
		})
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		d.Apply()
		if d.On() {
			_ = d.refresh(r.Context()) // the page says what's wrong
		}
		if in.On != nil {
			L.Infof("phones", "%s switched Private DNS %s", who(s), map[bool]string{true: "on", false: "off"}[*in.On])
		}
		show(w)
	}))
	mux.HandleFunc("POST /api/phones/private/certificate", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		_ = d.refresh(r.Context())
		show(w)
	}))
	mux.HandleFunc("POST /api/phones/private", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Name string `json:"name"`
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
		p := DNSPhone{ID: randHex(6), Name: in.Name, Label: "p" + randHex(10), Created: time.Now()}
		if err := h.store.Update(func(st *State) error {
			if st.DNS.Domain == "" {
				return errors.New("first enter the domain that the phones' names end in")
			}
			for a := dnsSubnet.Addr().Next(); dnsSubnet.Contains(a) && a.As4()[3] < 255; a = a.Next() {
				if !slices.ContainsFunc(st.DNS.Phones, func(x DNSPhone) bool { return x.IP == a.String() }) {
					p.IP = a.String()
					st.DNS.Phones = append(slices.Clone(st.DNS.Phones), p)
					return nil
				}
			}
			return errors.New("that's more phones than fit")
		}); err != nil {
			jsonErr(w, 409, err)
			return
		}
		L.Infof("phones", "%s added the phone %q to Private DNS", who(s), p.Name)
		writeJSON(w, 200, map[string]any{"id": p.ID, "name": p.Name, "host": p.Label + "." + h.store.Get().DNS.Domain})
	}))
	mux.HandleFunc("DELETE /api/phones/private/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var name string
		_ = h.store.Update(func(st *State) error {
			st.DNS.Phones = slices.DeleteFunc(slices.Clone(st.DNS.Phones), func(p DNSPhone) bool {
				if p.ID != r.PathValue("id") {
					return false
				}
				name = p.Name
				return true
			})
			return nil
		})
		d.Apply()
		if name != "" {
			L.Infof("phones", "%s took the phone %q out of Private DNS", who(s), name)
		}
		show(w)
	}))
	mux.HandleFunc("POST /api/phones/private/{id}/check", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		st := h.store.Get().DNS
		i := slices.IndexFunc(st.Phones, func(p DNSPhone) bool { return p.ID == r.PathValue("id") })
		if i < 0 {
			jsonErr(w, 404, errors.New("no such phone"))
			return
		}
		var nd net.Dialer
		look := func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
		}
		writeJSON(w, 200, d.check(r.Context(), st.Phones[i], look, nd.DialContext))
	}))
}
