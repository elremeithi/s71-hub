package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// testCA makes certificates as Let's Encrypt would, and packs them as Nginx Proxy Manager does.
type testCA struct {
	t    *testing.T
	key  *ecdsa.PrivateKey
	cert *x509.Certificate
	pool *x509.CertPool
	n    int64
}

func newTestCA(t *testing.T) *testCA {
	t.Helper()
	ca := &testCA{t: t, pool: x509.NewCertPool(), n: 1}
	ca.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(1, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &ca.key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	ca.cert, _ = x509.ParseCertificate(der)
	ca.pool.AddCert(ca.cert)
	return ca
}

func (ca *testCA) zip(name string, until time.Time) []byte {
	ca.t.Helper()
	ca.n++
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(ca.n), DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: until}, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		ca.t.Fatal(err)
	}
	k, _ := x509.MarshalPKCS8PrivateKey(key)
	leaf := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	chain := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.cert.Raw})
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, f := range []struct {
		n string
		b []byte
	}{{"cert2.pem", leaf}, {"chain2.pem", chain}, {"fullchain2.pem", append(bytes.Clone(leaf), chain...)}, {"privkey2.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k})}} {
		w, _ := zw.Create(f.n)
		_, _ = w.Write(f.b)
	}
	_ = zw.Close()
	return b.Bytes()
}

// askTLS is what a phone does: a lookup over an open connection.
func askTLS(c net.Conn, id uint16, name string) (dnsmessage.Message, error) {
	var m dnsmessage.Message
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: id, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	b, err := q.Pack()
	if err != nil {
		return m, err
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...)); err != nil {
		return m, err
	}
	var n [2]byte
	if _, err := io.ReadFull(c, n[:]); err != nil {
		return m, err
	}
	a := make([]byte, binary.BigEndian.Uint16(n[:]))
	if _, err := io.ReadFull(c, a); err != nil {
		return m, err
	}
	return m, m.Unpack(a)
}

func TestPhoneDNS(t *testing.T) {
	port := freePort(t)
	t.Setenv("PHONE_DNS_LISTEN", "127.0.0.1:"+port)
	e := nginxEnv(t, false)
	h, npm := e.h, e.npm
	if npm == nil {
		t.Skip("a real Nginx Proxy Manager can't get these certificates")
	}
	ca := newTestCA(t)
	h.phones, h.dns = newPhones(h), newPhoneDNS(h, t.TempDir())
	h.dns.roots = ca.pool
	pihole, seen := fakeDNS(t)
	h.phones.upstream = func() string { return pihole }
	h.phones.routes(e.mux.(*http.ServeMux))
	h.dns.routes(e.mux.(*http.ServeMux))
	t.Cleanup(h.dns.Stop)
	cert := func(v map[string]any) map[string]any { return v["cert"].(map[string]any) }

	// Nothing is open before it's set up, and it says what's missing.
	e.want(409, "PUT", "/api/phones/private", map[string]any{"on": true})
	e.want(409, "POST", "/api/phones/private", map[string]any{"name": "Pixel"})
	e.want(400, "PUT", "/api/phones/private", map[string]any{"domain": "not a domain"})
	v := e.want(200, "PUT", "/api/phones/private", map[string]any{"on": true, "domain": "*.DNS.example.com"})
	if v["domain"] != "dns.example.com" || v["up"] != true || cert(v)["ok"] != false || !strings.Contains(fmt.Sprint(cert(v)["problem"]), "connect it on the Nginx page") {
		t.Fatalf("without Nginx: %v", v)
	}
	e.want(200, "PUT", "/api/nginx/connection", map[string]any{"url": e.url, "user": npmUser, "password": npmPass, "confirm": e.code})
	if v = e.want(200, "POST", "/api/phones/private/certificate", nil); !strings.Contains(fmt.Sprint(cert(v)["problem"]), "no certificate for *.dns.example.com yet") {
		t.Fatalf("without a certificate: %v", v)
	}
	// certificates: one for another name, one that was uploaded, then the right one
	soon, later := time.Now().Add(20*24*time.Hour), time.Now().Add(80*24*time.Hour)
	stamp := func(at time.Time) string { return at.UTC().Format("2006-01-02 15:04:05") }
	give := func(id int, provider, name string, until time.Time) {
		npm.mu.Lock()
		defer npm.mu.Unlock()
		if npm.files == nil {
			npm.files = map[int][]byte{}
		}
		npm.rows["certificates"] = append(npm.rows["certificates"], map[string]any{"id": id, "provider": provider, "nice_name": name, "domain_names": []any{name}, "expires_on": stamp(until)})
		npm.files[id] = ca.zip(name, until)
	}
	give(101, "letsencrypt", "*.example.com", later)
	give(102, "other", "*.dns.example.com", later)
	if v = e.want(200, "POST", "/api/phones/private/certificate", nil); !strings.Contains(fmt.Sprint(cert(v)["problem"]), "was uploaded") {
		t.Fatalf("with an uploaded one: %v", v)
	}
	give(103, "letsencrypt", "*.dns.example.com", soon)
	if v = e.want(200, "POST", "/api/phones/private/certificate", nil); cert(v)["ok"] != true || cert(v)["problem"] != "" {
		t.Fatalf("with a good one: %v", v)
	}

	e.want(400, "POST", "/api/phones/private", map[string]any{"name": " "})
	x := e.want(200, "POST", "/api/phones/private", map[string]any{"name": "Pixel"})
	host, id := x["host"].(string), x["id"].(string)
	if label, ok := strings.CutSuffix(host, ".dns.example.com"); !ok || len(label) != 21 {
		t.Fatalf("the name: %s", host)
	}
	tickets := tls.NewLRUClientSessionCache(4)
	dial := func(name string) (*tls.Conn, error) {
		d := net.Dialer{Timeout: 5 * time.Second}
		return tls.DialWithDialer(&d, "tcp", "127.0.0.1:"+port, &tls.Config{ServerName: name, RootCAs: ca.pool, ClientSessionCache: tickets})
	}
	c, err := dial(host)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		m, err := askTLS(c, uint16(7+i), "example.com.")
		if err != nil || m.ID != uint16(7+i) || len(m.Answers) != 1 {
			t.Fatalf("lookup %d: %+v %v", i, m, err)
		}
		if s := <-seen; s != "10.71.1.1/32" {
			t.Fatalf("Pi-hole sees %s", s)
		}
	}
	// Many at once on one connection, as Android sends them: each gets its own answer.
	want := map[uint16]bool{}
	for i := range uint16(40) {
		q := dnsmessage.Message{Header: dnsmessage.Header{ID: 100 + i, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("example.org."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
		b, _ := q.Pack()
		if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...)); err != nil {
			t.Fatal(err)
		}
		want[100+i] = true
	}
	go func() {
		for range 40 {
			<-seen
		}
	}()
	for range 40 {
		var n [2]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			t.Fatal(err)
		}
		a := make([]byte, binary.BigEndian.Uint16(n[:]))
		if _, err := io.ReadFull(c, a); err != nil {
			t.Fatal(err)
		}
		delete(want, binary.BigEndian.Uint16(a))
	}
	if len(want) != 0 {
		t.Fatalf("no answer to %v", want)
	}
	v = e.want(200, "GET", "/api/phones", nil)["private"].(map[string]any)
	if p := v["phones"].([]any)[0].(map[string]any); p["ok"] != float64(43) || p["failed"] != float64(0) || p["host"] != host {
		t.Fatalf("counted: %v", p)
	}

	// Strangers get nothing, not even the certificate.
	for _, n := range []string{"pffffffffffffffffffff.dns.example.com", "dns.example.com", "x." + host, "example.com"} {
		if c, err := dial(n); err == nil {
			t.Fatalf("%s got in: %v", n, c.ConnectionState())
		} else if e := new(tls.CertificateVerificationError); errors.As(err, &e) {
			t.Fatalf("%s saw the certificate", n)
		}
	}

	// A renewed certificate takes the old one's place; the same one isn't fetched again.
	if err := h.dns.refresh(t.Context()); err != nil || time.Until(h.dns.cert.Leaf.NotAfter) > 21*24*time.Hour {
		t.Fatal("changed for nothing", err)
	}
	give(104, "letsencrypt", "*.dns.example.com", later)
	if err := h.dns.refresh(t.Context()); err != nil || time.Until(h.dns.cert.Leaf.NotAfter) < 79*24*time.Hour {
		t.Fatal("not renewed", err)
	}
	if d := newPhoneDNS(h, filepath.Dir(h.dns.file)); !d.certFits() {
		t.Fatal("the certificate isn't there after a restart")
	}

	// Pi-hole is gone: the phone hears that at once.
	h.phones.upstream = func() string { return "" }
	if m, err := askTLS(c, 9, "example.com."); err != nil || m.RCode != dnsmessage.RCodeServerFailure || m.ID != 9 {
		t.Fatalf("without Pi-hole: %+v %v", m, err)
	}
	h.phones.upstream = func() string { return pihole }

	// The look from outside.
	p := h.store.Get().DNS.Phones[0]
	to := func(a ...string) func(context.Context, string) ([]netip.Addr, error) {
		return func(_ context.Context, name string) ([]netip.Addr, error) {
			if name != host {
				t.Errorf("looked up %s", name)
			}
			l := []netip.Addr{}
			for _, x := range a {
				l = append(l, netip.MustParseAddr(x))
			}
			return l, nil
		}
	}
	there := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "198.51.100.7:853" {
			t.Errorf("dialled %s", addr)
		}
		var d net.Dialer
		return d.DialContext(ctx, network, "127.0.0.1:"+port)
	}
	nobody := func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("timed out") }
	go func() { <-seen }()
	for _, q := range []struct {
		got  dnsReach
		ok   bool
		text string
	}{
		{h.dns.check(t.Context(), p, to(), nobody), false, "add a record for *.dns.example.com"},
		{h.dns.check(t.Context(), p, to("104.21.3.4"), nobody), false, "grey cloud"},
		{h.dns.check(t.Context(), p, to("198.51.100.7"), nobody), false, "Forward that TCP port"},
		{h.dns.check(t.Context(), p, to("198.51.100.7"), there), true, "It works"},
	} {
		if q.got.OK != q.ok || !strings.Contains(q.got.Text, q.text) {
			t.Errorf("%+v, not %q", q.got, q.text)
		}
	}

	// A phone that's taken out is cut off, also with a connection that carries on an earlier one.
	if c2, err := dial(host); err != nil {
		t.Fatal(err)
	} else if _, err := askTLS(c2, 1, "example.com."); err != nil || !c2.ConnectionState().DidResume {
		t.Fatalf("again: %v, resumed %v", err, c2.ConnectionState().DidResume)
	} else {
		<-seen
		c2.Close()
	}
	e.want(200, "DELETE", "/api/phones/private/"+id, nil)
	if _, err := askTLS(c, 10, "example.com."); err == nil {
		t.Fatal("still answered")
	}
	if c2, err := dial(host); err == nil {
		if _, err := askTLS(c2, 1, "example.com."); err == nil {
			t.Fatal("answered again after it was taken out")
		}
	}

	// Off is off, and so is the panic button.
	open := func() bool {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+port, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	if !open() {
		t.Fatal("closed too soon")
	}
	h.panic.locked.Store(true)
	h.dns.Apply()
	if open() {
		t.Fatal("open during a lock")
	}
	h.panic.locked.Store(false)
	h.dns.Apply()
	if !open() {
		t.Fatal("not open again")
	}
	if v = e.want(200, "PUT", "/api/phones/private", map[string]any{"on": false}); v["up"] != false || open() {
		t.Fatalf("switched off: %v", v)
	}
}

func TestPhoneDNSTooMany(t *testing.T) {
	d := &PhoneDNS{stats: map[string]*dnsStat{}}
	for i := range dnsPerWindow {
		if !d.mayAsk("a") {
			t.Fatalf("stopped at %d", i)
		}
	}
	if d.mayAsk("a") || !d.mayAsk("b") {
		t.Fatal("the limit isn't each phone's own")
	}
	d.stats["a"].start = time.Now().Add(-dnsWindow - time.Second)
	if !d.mayAsk("a") {
		t.Fatal("it doesn't start again")
	}
}
