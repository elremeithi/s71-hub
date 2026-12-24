package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

const testKey = "abcdefghijklmnopqrstuvwxyz234567"

var lookup = strings.Repeat("ab", 16)

type device struct {
	id   string
	cert tls.Certificate
}

func newDevice(t *testing.T) device {
	t.Helper()
	c, err := selfSigned()
	if err != nil {
		t.Fatal(err)
	}
	return device{DeviceID(c.PrivateKey.(ed25519.PrivateKey).Public().(ed25519.PublicKey)), c}
}

// from dials with a source address on the loopback network, so tests can be several machines.
func from(ip string) func(context.Context, string, string) (net.Conn, error) {
	d := net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(ip)}}
	return d.DialContext
}

func startPrivate(t *testing.T, o PrivateOptions) (*Private, Address) {
	t.Helper()
	o.Key = testKey
	p, err := NewPrivate(o)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go p.Serve(ln)
	return p, Address{Host: ln.Addr().String(), Key: testKey}
}

func (d device) dial(t *testing.T, a Address) net.Conn {
	t.Helper()
	c, err := a.Dial(context.Background(), d.cert, from("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	return c
}

func say(t *testing.T, c net.Conn, line string) string {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := c.Write([]byte(line + "\n")); err != nil {
		return "closed"
	}
	l, err := ReadLine(c, 256)
	if err != nil {
		return "closed"
	}
	return l
}

func plain(t *testing.T, a Address, ip string) net.Conn {
	t.Helper()
	c, err := from(ip)(context.Background(), "tcp", a.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func announce(t *testing.T, cl *http.Client, url string, a Announce) (int, AnnounceResponse) {
	t.Helper()
	b, _ := json.Marshal(a)
	resp, err := cl.Post(url+"/announce", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var r AnnounceResponse
	_ = json.NewDecoder(resp.Body).Decode(&r)
	return resp.StatusCode, r
}

func (d device) web(a Address, ip string) *http.Client {
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return a.Dial(ctx, d.cert, from(ip))
	}}}
}

func plainWeb(ip string) *http.Client {
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: from(ip)}}
}

func TestAddress(t *testing.T) {
	for in, host := range map[string]string{
		"http://sync.example.com:38401/key-" + testKey: "sync.example.com:38401",
		" Sync.Example.com:38401/key-" + testKey + "/": "sync.example.com:38401",
		"http://[2001:db8::1]:38401/key-" + testKey:    "[2001:db8::1]:38401",
	} {
		a, ok := ParseAddress(in)
		if !ok || a.Host != host || a.Key != testKey {
			t.Errorf("%q: %+v %v", in, a, ok)
		}
		if b, ok := ParseAddress(a.String()); !ok || b != a {
			t.Errorf("%q doesn't come back the same: %+v", a, b)
		}
	}
	for _, in := range []string{"", "http://tracker.example.com", "tracker.example.com:38380", "http://x:1/key-short", "http://x/key-" + testKey,
		"https://x:1/key-" + testKey, "http://u:p@x:1/key-" + testKey, "http://x:1/key-" + testKey + "?a=1", "http://x:1/key-" + testKey + "/more"} {
		if a, ok := ParseAddress(in); ok {
			t.Errorf("%q taken as %+v", in, a)
		}
	}
	if k := NewKey(); !ValidKey(k) || k == NewKey() {
		t.Errorf("bad key %q", k)
	}
}

func TestPrivateNeedsKey(t *testing.T) {
	for _, k := range []string{"", "short", strings.Repeat("a", 23), strings.Repeat("a", 30) + "/"} {
		if _, err := NewPrivate(PrivateOptions{Key: k}); err == nil {
			t.Errorf("started with key %q", k)
		}
	}
}

// Two devices with the key find each other and talk; the relay counts what passes.
func TestPrivateRelay(t *testing.T) {
	p, a := startPrivate(t, PrivateOptions{OldApps: true})
	d1, d2 := newDevice(t), newDevice(t)

	ctrl := d2.dial(t, a)
	if got := say(t, ctrl, "REGISTER "+d2.id); got != "OK" {
		t.Fatalf("register: %s", got)
	}
	port := a.Host[strings.LastIndexByte(a.Host, ':'):]
	named := Address{Host: "sync.example.com" + port, Key: a.Key} // the address devices have; it leads to the test server
	web := func(d device, ip string) *http.Client {
		return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return a.Dial(ctx, d.cert, from(ip)) }}}
	}
	if code, _ := announce(t, web(d2, "127.0.0.1"), named.String(), Announce{Lookup: lookup, Device: d2.id, Port: 38400, Addrs: []string{"172.17.0.2:38400"}}); code != 200 {
		t.Fatalf("announce: %d", code)
	}
	code, r := announce(t, web(d1, "127.0.0.1"), named.String(), Announce{Lookup: lookup, Device: d1.id, Port: 5000})
	want := []string{"sync.example.com:38400", "172.17.0.2:38400", "relay://sync.example.com" + port}
	if code != 200 || len(r.Peers) != 1 || r.Peers[0].Device != d2.id || !slices.Equal(r.Peers[0].Addrs, want) {
		t.Fatalf("got %d %+v, want %v", code, r, want)
	}

	c1 := d1.dial(t, a)
	_, _ = c1.Write([]byte("CONNECT " + d2.id + " " + d1.id + "\n"))
	in, err := ReadLine(ctrl, 256)
	f := strings.Fields(in)
	if err != nil || len(f) != 3 || f[0] != "INCOMING" || f[2] != d1.id {
		t.Fatalf("call: %q %v", in, err)
	}
	c2 := d2.dial(t, a)
	if got := say(t, c2, "ACCEPT "+f[1]); got != "OK" {
		t.Fatalf("accept: %s", got)
	}
	if l, err := ReadLine(c1, 64); l != "OK" {
		t.Fatalf("connect: %q %v", l, err)
	}
	msg := bytes.Repeat([]byte("x"), 100_000)
	go c1.Write(msg)
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(c2, got); err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("relayed wrongly: %v", err)
	}
	// Counted while the connection is still open.
	for i := 0; p.Status().Bytes != int64(len(msg)); i++ {
		if i > 100 {
			t.Fatalf("status: %+v", p.Status())
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := p.Status()
	i := slices.IndexFunc(st.Devices, func(x PrivateDevice) bool { return x.Device == d2.id })
	if st.Relaying != 1 || st.Relayed != 1 || len(st.Devices) != 2 || !st.Devices[i].Online || st.Devices[i].Old || st.Devices[i].Via != "sync.example.com"+port {
		t.Fatalf("status: %+v", st)
	}
	// The token worked once.
	if got := say(t, d2.dial(t, a), "ACCEPT "+f[1]); got != "closed" {
		t.Fatalf("token taken twice: %s", got)
	}
	c1.Close()
	for i := 0; p.Status().Relaying != 0; i++ {
		if i > 100 {
			t.Fatal("still relaying after one side left")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Nobody gets anything without the key, by any way in.
func TestPrivateStrangers(t *testing.T) {
	defer func(d time.Duration) { oldWait = d }(oldWait)
	oldWait = 300 * time.Millisecond
	p, a := startPrivate(t, PrivateOptions{OldApps: true})
	mine, stranger := newDevice(t), newDevice(t)
	ctrl := mine.dial(t, a)
	if got := say(t, ctrl, "REGISTER "+mine.id); got != "OK" {
		t.Fatal(got)
	}

	wrong := Address{Host: a.Host, Key: strings.Repeat("z", 32)}
	if _, err := wrong.Dial(context.Background(), stranger.cert, from("127.0.0.1")); !errors.Is(err, ErrKey) {
		t.Fatalf("wrong key: %v", err)
	}
	for _, line := range []string{"REGISTER " + stranger.id, "CONNECT " + mine.id + " " + stranger.id, "CONNECT " + mine.id + " " + mine.id, "ACCEPT 00112233445566778899aabbccddeeff"} {
		if got := say(t, plain(t, a, "127.0.0.1"), line); got != "ERR not-allowed" && got != "closed" {
			t.Errorf("%s: %s", line, got)
		}
	}
	an := Announce{Lookup: lookup, Device: stranger.id, Port: 1}
	for _, u := range []string{"http://" + a.Host, "http://" + a.Host + "/key-", wrong.String()} {
		if code, _ := announce(t, plainWeb("127.0.0.1"), u, an); code != 404 {
			t.Errorf("announce at %s: %d", u, code)
		}
	}
	if resp, err := plainWeb("127.0.0.1").Get("http://" + a.Host + "/"); err != nil || resp.StatusCode != 404 {
		t.Errorf("status page for a stranger: %v %v", resp, err)
	}
	// TLS, but no proof: with a certificate and without.
	raw := plain(t, a, "127.0.0.1")
	tc := tls.Client(raw, &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{stranger.cert}})
	if got := say(t, tc, "REGISTER "+stranger.id); got != "ERR key" {
		t.Errorf("TLS without the key: %s", got)
	}
	if got := say(t, tls.Client(plain(t, a, "127.0.0.1"), &tls.Config{InsecureSkipVerify: true}), "KEY x"); got != "closed" {
		t.Errorf("TLS without a certificate: %s", got)
	}
	if got := say(t, plain(t, a, "127.0.0.1"), "SSH-2.0-x"); got != "closed" {
		t.Errorf("noise: %s", got)
	}
	// The device was never bothered, and nothing was relayed.
	_ = ctrl.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if l, err := ReadLine(ctrl, 64); err == nil {
		t.Errorf("a stranger reached the device: %q", l)
	}
	if st := p.Status(); st.Relayed != 0 || st.Bytes != 0 || len(st.Devices) != 1 || st.Refused < 8 {
		t.Errorf("status: %+v", st)
	}

	// With the key, a device is still only itself.
	if got := say(t, stranger.dial(t, a), "REGISTER "+mine.id); got != "ERR not-allowed" {
		t.Errorf("took another device's place: %s", got)
	}
	if got := say(t, stranger.dial(t, a), "CONNECT "+mine.id+" "+mine.id); got != "ERR not-allowed" {
		t.Errorf("called as another device: %s", got)
	}
	if code, _ := announce(t, stranger.web(a, "127.0.0.1"), a.String(), Announce{Lookup: lookup, Device: mine.id}); code != 403 {
		t.Errorf("announced as another device: %d", code)
	}
}

// Apps from before private servers: the tracker address as it is, and a plain relay.
func TestPrivateOldApps(t *testing.T) {
	_, a := startPrivate(t, PrivateOptions{OldApps: true})
	d := newDevice(t)

	// It opens the relay first and asks the tracker a moment later.
	ctrl := plain(t, a, "127.0.0.5")
	go func() {
		time.Sleep(500 * time.Millisecond)
		announce(t, plainWeb("127.0.0.5"), a.String(), Announce{Lookup: lookup, Device: d.id, Port: 5000, Addrs: []string{"relay://" + a.Host, "10.0.0.5:5000"}})
	}()
	if got := say(t, ctrl, "REGISTER "+d.id); got != "OK" {
		t.Fatalf("register: %s", got)
	}
	// Another device is told about it, with the relay's address once.
	other := newDevice(t)
	var r AnnounceResponse
	for i := 0; i < 50 && len(r.Peers) == 0; i++ {
		_, r = announce(t, other.web(a, "127.0.0.1"), a.String(), Announce{Lookup: lookup, Device: other.id, Port: 6000})
		time.Sleep(50 * time.Millisecond)
	}
	if want := []string{"127.0.0.1:5000", "10.0.0.5:5000", "relay://" + a.Host}; len(r.Peers) != 1 || !slices.Equal(r.Peers[0].Addrs, want) {
		t.Fatalf("got %+v, want %v", r.Peers, want)
	}
	// The new app calls the old one through the relay.
	c := other.dial(t, a)
	_, _ = c.Write([]byte("CONNECT " + d.id + " " + other.id + "\n"))
	in, _ := ReadLine(ctrl, 256)
	f := strings.Fields(in)
	if len(f) != 3 {
		t.Fatalf("call: %q", in)
	}
	if got := say(t, plain(t, a, "127.0.0.5"), "ACCEPT "+f[1]); got != "OK" {
		t.Fatalf("accept: %s", got)
	}

	// Knowing its device ID isn't enough: not from a neighbouring address (other customers of the
	// same provider), not from another network, nor as another device.
	oldWaitWas := oldWait
	oldWait = 200 * time.Millisecond
	defer func() { oldWait = oldWaitWas }()
	for _, from := range []string{"127.0.0.6", "127.9.9.9"} {
		if got := say(t, plain(t, a, from), "REGISTER "+d.id); got != "ERR not-allowed" {
			t.Errorf("from %s: %s", from, got)
		}
		if got := say(t, plain(t, a, from), "CONNECT "+other.id+" "+d.id); got != "ERR not-allowed" {
			t.Errorf("calling from %s: %s", from, got)
		}
	}
	if got := say(t, plain(t, a, "127.0.0.5"), "REGISTER "+other.id); got != "ERR not-allowed" {
		t.Errorf("as another device: %s", got)
	}
	// Someone who caught an old app's key can't take the place of a device that proves who it is.
	announce(t, plainWeb("127.0.0.5"), a.String(), Announce{Lookup: lookup, Device: other.id, Port: 1})
	if got := say(t, other.dial(t, a), "REGISTER "+other.id); got != "OK" {
		t.Fatal(got)
	}
	if got := say(t, plain(t, a, "127.0.0.5"), "REGISTER "+other.id); got != "ERR not-allowed" {
		t.Errorf("took a proven device's place: %s", got)
	}
}

func TestPrivateOldAppsOff(t *testing.T) {
	_, a := startPrivate(t, PrivateOptions{})
	if got := say(t, plain(t, a, "127.0.0.1"), "GET /key-"+testKey+"/ HTTP/1.0\r\n\r"); got != "closed" {
		t.Errorf("plain request answered: %s", got)
	}
	d := newDevice(t)
	if got := say(t, d.dial(t, a), "REGISTER "+d.id); got != "OK" {
		t.Errorf("new app: %s", got)
	}
}

// Strangers can't use up the places, and a device with several addresses for the server keeps a
// few connections at most.
func TestPrivateLimits(t *testing.T) {
	p, a := startPrivate(t, PrivateOptions{Rate: 1 << 20})
	for range maxPerStranger {
		plain(t, a, "127.0.0.9") // open, and silent
	}
	d := newDevice(t)
	deadline := time.Now().Add(5 * time.Second)
	for {
		p.door.mu.Lock()
		n := p.door.n
		p.door.mu.Unlock()
		if n == maxPerStranger {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d strangers", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := a.Dial(context.Background(), d.cert, from("127.0.0.9")); err == nil {
		t.Error("one more from the same address was let in")
	}
	var ctrl []net.Conn
	for range maxControl + 1 { // from elsewhere it works, and known devices take no stranger's place
		c := d.dial(t, a)
		if got := say(t, c, "REGISTER "+d.id); got != "OK" {
			t.Fatal(got)
		}
		ctrl = append(ctrl, c)
	}
	if _, err := ReadLine(ctrl[0], 64); err == nil {
		t.Error("the oldest connection was kept")
	}
	if st := p.Status(); len(st.Devices) != 1 || !st.Devices[0].Online {
		t.Errorf("status: %+v", st)
	}

	// All its connections are called; the first answer is taken. Then the speed limit.
	o := newDevice(t)
	c1 := o.dial(t, a)
	_, _ = c1.Write([]byte("CONNECT " + d.id + " " + o.id + "\n"))
	tokens := map[string]bool{}
	for _, c := range ctrl[1:] {
		l, err := ReadLine(c, 256)
		if err != nil {
			t.Fatal(err)
		}
		tokens[strings.Fields(l)[1]] = true
	}
	if len(tokens) != 1 {
		t.Fatalf("tokens: %v", tokens)
	}
	c2 := d.dial(t, a)
	for tok := range tokens {
		if got := say(t, c2, "ACCEPT "+tok); got != "OK" {
			t.Fatal(got)
		}
	}
	if l, _ := ReadLine(c1, 64); l != "OK" {
		t.Fatal(l)
	}
	size := 1<<20 + 256<<10 // the burst, then a second's worth
	go c1.Write(make([]byte, size))
	start := time.Now()
	if _, err := io.ReadFull(c2, make([]byte, size)); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 700*time.Millisecond || d > 5*time.Second {
		t.Errorf("1 MB/s limit: %s", d)
	}
}

func TestTrackerForgets(t *testing.T) {
	tr := NewTracker()
	tr.max = 1
	a := Announce{Lookup: lookup, Device: "A"}
	tr.Announce(a, nil)
	if _, err := tr.announce(Announce{Lookup: strings.Repeat("cd", 16), Device: "B"}, &trackerEntry{}, nil); err == nil {
		t.Error("over its limit")
	}
	tr.expire(time.Now().Add(announceTTL + time.Second))
	if n, _ := tr.Stats(); n != 0 {
		t.Errorf("%d kept", n)
	}
}
