package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeTables stands in for iptables: enough of -S and iptables-restore to load, look and clear.
type fakeTables struct {
	mu     sync.Mutex
	chains map[string][]string // "iptables filter INPUT" -> rules
	order  map[string][]string // "iptables filter" -> chains
	broken func(cmd, script string) error
	loads  int
}

func newFakeTables() *fakeTables {
	f := &fakeTables{chains: map[string][]string{}, order: map[string][]string{}}
	for _, c := range []string{"iptables", "ip6tables"} {
		for _, t := range []string{"filter", "mangle"} {
			f.order[c+" "+t] = []string{"INPUT", "FORWARD", "OUTPUT"}
		}
		f.order[c+" filter"] = append(f.order[c+" filter"], "DOCKER-USER")
		f.chains[c+" filter FORWARD"] = []string{"-j DOCKER-USER", "-j OTHERS"}
		f.chains[c+" filter INPUT"] = []string{"-p tcp -j ACCEPT"}
	}
	return f
}

func (f *fakeTables) run(stdin, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if cmd, ok := strings.CutSuffix(name, "-restore"); ok {
		f.loads++
		if f.broken != nil {
			if err := f.broken(cmd, stdin); err != nil {
				return "", err
			}
		}
		table := ""
		for _, l := range strings.Split(strings.TrimSpace(stdin), "\n") {
			w := strings.SplitN(l, " ", 3)
			k := cmd + " " + table + " "
			if len(w) > 1 {
				k += w[1]
			}
			switch {
			case strings.HasPrefix(l, "*"):
				table = l[1:]
			case strings.HasPrefix(l, ":"):
				c := strings.TrimPrefix(w[0], ":")
				k = cmd + " " + table
				if !slices.Contains(f.order[k], c) {
					f.order[k] = append(f.order[k], c)
				}
				f.chains[k+" "+c] = nil
			case w[0] == "-A":
				f.chains[k] = append(f.chains[k], w[2])
			case w[0] == "-I":
				f.chains[k] = slices.Insert(f.chains[k], 0, strings.TrimPrefix(w[2], "1 "))
			case w[0] == "-D":
				i := slices.Index(f.chains[k], w[2])
				if i < 0 {
					return "", errors.New("no such rule")
				}
				f.chains[k] = slices.Delete(f.chains[k], i, i+1)
			case w[0] == "-F":
				f.chains[k] = nil
			case w[0] == "-X":
				o := f.order[cmd+" "+table]
				f.order[cmd+" "+table] = slices.DeleteFunc(slices.Clone(o), func(c string) bool { return c == w[1] })
			}
		}
		return "", nil
	}
	table := args[slices.Index(args, "-t")+1]
	var b strings.Builder
	for _, c := range f.order[name+" "+table] {
		if slices.Contains([]string{"INPUT", "FORWARD", "OUTPUT"}, c) {
			fmt.Fprintf(&b, "-P %s ACCEPT\n", c)
		} else {
			fmt.Fprintf(&b, "-N %s\n", c)
		}
	}
	for _, c := range f.order[name+" "+table] {
		for _, r := range f.chains[name+" "+table+" "+c] {
			fmt.Fprintf(&b, "-A %s %s\n", c, r)
		}
	}
	return b.String(), nil
}

const testTOTP = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" // RFC 6238's test secret, "12345678901234567890"

func testApp(t *testing.T) (*App, *fakeTables) {
	t.Helper()
	d := t.TempDir()
	f := newFakeTables()
	fw := newFirewall()
	fw.run, fw.proc = f.run, filepath.Join(d, "proc")
	_ = os.MkdirAll(fw.proc, 0o755)
	_ = os.WriteFile(fw.proc+"/if_inet6", nil, 0o644)
	a := &App{boot: d + "/boot", run: d + "/run", templates: d + "/tpl", plugin: d, notifier: "/nowhere", fw: fw, now: time.Now,
		log: func(f string, v ...any) { t.Logf(f, v...) }}
	return a, f
}

func writeTemplate(a *App, name, repo string, conf ...string) {
	var b strings.Builder
	fmt.Fprintf(&b, `<?xml version="1.0"?><Container version="2"><Name>x</Name><Repository>%s</Repository>`, repo)
	for i := 0; i < len(conf); i += 2 {
		fmt.Fprintf(&b, "\n<Config Name=\"n\" Target=\"%s\" Default=\"\" Type=\"Variable\">%s</Config>", conf[i], conf[i+1])
	}
	_ = os.MkdirAll(a.templates, 0o755)
	_ = os.WriteFile(filepath.Join(a.templates, name), []byte(b.String()+"</Container>"), 0o644)
}

func testService(t *testing.T) (*Service, *fakeTables, *testPhone) {
	t.Helper()
	a, f := testApp(t)
	writeTemplate(a, "my-S71-Hub.xml", "ghcr.io/elremeithi/s71-hub:latest", "HUB_TOTP_SECRET", testTOTP, "HUB_PASSWORD", "hub password",
		"/config", "/mnt/user/appdata/hub")
	s := newService(a)
	s.started = a.now().Add(-time.Minute)
	s.pause = func(time.Duration) {}
	s.restRun = func(bool) {}
	s.dial = &net.Dialer{Timeout: time.Second, Resolver: net.DefaultResolver}
	ph := newTestPhone()
	key, _ := a.hubKey()
	b, _ := json.Marshal(Phones{Phones: []Phone{ph.Phone}, Proof: codeProof(key, "totp", testTOTP)})
	if err := writeFile(a.phonesFile(), b); err != nil {
		t.Fatal(err)
	}
	return s, f, ph
}

type testPhone struct {
	Phone
	key *ecdsa.PrivateKey
}

func newTestPhone() *testPhone {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	return &testPhone{Phone{ID: "k1", Device: "a phone", Pub: base64.StdEncoding.EncodeToString(der), Seal: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))}, k}
}

func (p *testPhone) sign(nonce string, restore bool) string {
	sum := sha256.Sum256(unlockMessage(nonce, p.ID, restore))
	s, _ := ecdsa.SignASN1(rand.Reader, p.key, sum[:])
	return base64.StdEncoding.EncodeToString(s)
}

// codeAt is the authenticator app's side.
// codeAt is the authenticator app's side.
func codeAt(at time.Time) string {
	m := hmac.New(sha1.New, []byte("12345678901234567890"))
	_ = binary.Write(m, binary.BigEndian, at.Unix()/30)
	h := m.Sum(nil)
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(h[h[19]&15:])&0x7fffffff)%1000000)
}

func TestCode(t *testing.T) {
	c := hubConf{totp: testTOTP}
	// RFC 6238, appendix B (SHA-1), the last six digits
	for at, code := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 20000000000: "353130"} {
		if !c.codeOK(code, time.Unix(at, 0)) || !c.codeOK(" "+code+" ", time.Unix(at+30, 0)) {
			t.Errorf("%s at %d should be right", code, at)
		}
		if c.codeOK(code, time.Unix(at+90, 0)) || c.codeOK("", time.Unix(at, 0)) || c.codeOK("123456", time.Unix(at, 0)) {
			t.Errorf("wrong or old codes pass at %d", at)
		}
	}
	if p := (hubConf{password: "hub password"}); !p.codeOK("hub password", time.Now()) || p.codeOK("", time.Now()) || p.codeOK("no", time.Now()) {
		t.Error("the password, when two-step sign-in is off")
	}
	if (hubConf{}).codeOK("", time.Now()) || (hubConf{totp: "not base32!"}).codeOK("000000", time.Now()) {
		t.Error("no secret, no way in")
	}
}

func TestRulesHomeFirst(t *testing.T) {
	named := prefixes("100.64.0.0/10", "2001:db8:5::/48")
	for _, six := range []bool{false, true} {
		o := ruleOpts{six: six, home: homeNets(six, named, prefixes("198.51.100.0/24", "2001:db8:1::/64", "192.168.1.0/24")), tailscale: true, relay: true, vpnPorts: []int{51820}}
		want := []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "100.64.0.0/10", "198.51.100.0/24"}
		if six {
			want = []string{"fc00::/7", "fe80::/10", "2001:db8:5::/48", "2001:db8:1::/64"}
		}
		if got := fmt.Sprint(o.home); got != "["+strings.Join(want, " ")+"]" {
			t.Errorf("home: %s", got)
		}
		for _, plain := range []bool{false, true} {
			o.plain = plain
			for _, rules := range [][]string{filterRules(o), mangleRules(o)} {
				cut := map[string]bool{}
				for _, r := range rules {
					w := strings.Fields(r)
					if cut[w[1]] && w[1] != chainDst {
						t.Errorf("a rule after the end of %s: %s", w[1], r)
					}
					if len(w) == 4 && w[3] == "DROP" {
						cut[w[1]] = true
					}
				}
				all := strings.Join(rules, "\n") + "\n"
				for _, p := range want {
					if !strings.Contains(all, "-A "+chainFwd+" -s "+p+" -g "+chainDst+"\n") || !strings.Contains(all, "-A "+chainDst+" -d "+p+" -j RETURN\n") {
						t.Errorf("%s isn't open", p)
					}
				}
			}
			if all := strings.Join(filterRules(o), "\n"); strings.Index(all, "-A "+chainIn+" -i lo -j RETURN") != 0 ||
				strings.Contains(all, "mark") == plain || strings.Contains(all, "REJECT") == plain {
				t.Errorf("rules:\n%s", all)
			}
			tunnel := "-A " + chainFwd + " -p udp -m conntrack --ctstate DNAT --ctorigdstport 51820 -j RETURN"
			if slices.Contains(filterRules(o), tunnel) == plain || slices.Contains(mangleRules(o), tunnel) == plain {
				t.Errorf("a VPN in a container, plain %v", plain)
			}
		}
	}
}

func TestConnected(t *testing.T) {
	v4 := connected4(`Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
br0	00000000	0101A8C0	0003	0	0	0	00000000	0	0	0
br0	0001A8C0	00000000	0001	0	0	0	00FFFFFF	0	0	0
eth1	006433C6	00000000	0001	0	0	0	00FFFFFF	0	0	0
tun0	00000000	00000000	0001	0	0	0	00000080	0	0	0
br0	00000000	00000000	0001	0	0	0	00000000	0	0	0
wg0	0A0071CB	00000000	0001	0	0	0	FFFFFFFF	0	0	0
br0	097100CB	0101A8C0	0007	0	0	0	FFFFFFFF	0	0	0
`)
	if fmt.Sprint(v4) != "[192.168.1.0/24 198.51.100.0/24]" {
		t.Errorf("IPv4: %v", v4)
	}
	v6 := connected6(`20010db8000100000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     br0
fe800000000000000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     br0
00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003     br0
20010db8000200000000000000000000 40 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003     br0
20010db8000300000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     wg0
ff000000000000000000000000000000 08 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     br0
`)
	if fmt.Sprint(v6) != "[2001:db8:1::/64 fe80::/64]" {
		t.Errorf("IPv6: %v", v6)
	}
}

func TestSettings(t *testing.T) {
	a, _ := testApp(t)
	if s := a.settings(); s.Port != defaultPort || !s.Relay || s.Tailscale {
		t.Fatalf("defaults: %+v", s)
	}
	s := defaults()
	for _, bad := range []string{"RANGES=0.0.0.0/0", "RANGES=::/0", "RANGES=128.0.0.0/1", "RANGES=2000::/3", "RANGES=x", "VPN_PORTS=0", "VPN_PORTS=a", "PORT=80", "TAILSCALE=maybe", "X=1", "RANGES=1.2.3.4\"; reboot"} {
		k, v, _ := strings.Cut(bad, "=")
		if s.set(k, v) == nil {
			t.Errorf("%s was taken", bad)
		}
	}
	for _, good := range []string{"RANGES=100.64.0.0/10, 10.253.0.5\n2001:db8:1::7/48", "VPN_PORTS=51820/udp 51821", "PORT=off", "TAILSCALE=yes", "RELAY=no"} {
		k, v, _ := strings.Cut(good, "=")
		if err := s.set(k, v); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	if err := a.saveSettings(s); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(a.boot + "/s71-panic.cfg")
	if string(b) != "PORT=\"off\"\nRANGES=\"100.64.0.0/10 10.253.0.5/32 2001:db8:1::/48\"\nVPN_PORTS=\"51820 51821\"\nTAILSCALE=\"yes\"\nRELAY=\"no\"\n" {
		t.Errorf("file:\n%s", b)
	}
	if fmt.Sprint(a.settings()) != fmt.Sprint(s) {
		t.Errorf("read back: %+v", a.settings())
	}
	_ = os.WriteFile(a.boot+"/s71-panic.cfg", []byte("PORT=\"5400\"\r\nRANGES=\"0.0.0.0/0\"\ngarbage\x00"), 0o600)
	if s := a.settings(); s.Port != 5400 || len(s.Ranges) != 0 {
		t.Errorf("a damaged file: %+v", s)
	}
}

func TestLockAndUnlock(t *testing.T) {
	a, f := testApp(t)
	before, _ := f.run("", "iptables", "-t", "filter", "-S")
	l, err := a.Lock(0, "me")
	if err != nil || !l.Locked || len(l.Problems) != 0 || !a.load().Locked {
		t.Fatalf("lock: %+v %v", l, err)
	}
	for _, c := range []string{"INPUT", "OUTPUT", "FORWARD", "DOCKER-USER"} {
		if r := f.chains["ip6tables filter "+c]; len(r) == 0 || !strings.HasPrefix(r[0], "-j S71-PANIC-") {
			t.Errorf("%s: %v", c, r)
		}
	}
	if !a.fw.InPlace(a.settings()) {
		t.Error("in place after the lock")
	}
	n := f.loads
	if a.Match(); f.loads != n {
		t.Error("nothing changed, so nothing to load")
	}
	f.chains["iptables filter FORWARD"] = append([]string{"-j DOCKER-FORWARD"}, f.chains["iptables filter FORWARD"]...)
	if _, ok := a.Match(); !ok || f.chains["iptables filter FORWARD"][0] != "-j S71-PANIC-FWD" || len(f.chains["iptables filter FORWARD"]) != 4 {
		t.Errorf("back on top: %v", f.chains["iptables filter FORWARD"])
	}
	// a second lock keeps the longer one
	if l, _ = a.Lock(a.now().Add(time.Minute).UnixMilli(), "me"); l.Until != 0 {
		t.Errorf("a timed lock doesn't shorten one until unlocked: %+v", l)
	}
	f.chains["iptables filter FORWARD"] = f.chains["iptables filter FORWARD"][:3:3]
	f.chains["iptables filter FORWARD"] = []string{"-j S71-PANIC-FWD", "-j DOCKER-USER", "-j OTHERS"}
	if l, err = a.Unlock("me"); err != nil || l.Locked || len(l.Problems) != 0 {
		t.Fatalf("unlock: %+v %v", l, err)
	}
	if after, _ := f.run("", "iptables", "-t", "filter", "-S"); after != before {
		t.Errorf("the rest of the firewall changed:\n%s\n%s", before, after)
	}
	if _, err := os.Stat(a.lockFile()); err == nil {
		t.Error("the flash drive still has the lock")
	}
}

func TestLockSurvives(t *testing.T) {
	a, f := testApp(t)
	_, _ = a.Lock(0, "me")
	_ = os.RemoveAll(a.run) // a restart
	*f = *newFakeTables()
	a.fw.last = map[string]string{}
	if l, ok := a.Match(); !l.Locked || !ok || !a.fw.On() {
		t.Fatalf("after a restart: %+v", l)
	}
	// a damaged lock file: locked, and it can be unlocked
	_ = os.RemoveAll(a.run)
	_ = os.WriteFile(a.lockFile(), []byte("\x00\x00"), 0o600)
	if !a.load().Locked {
		t.Fatal("a damaged lock file must not unlock")
	}
	if l, err := a.Unlock("me"); err != nil || l.Locked || a.load().Locked {
		t.Fatalf("unlock: %+v %v", l, err)
	}
	_ = os.RemoveAll(a.run)
	if a.load().Locked {
		t.Fatal("unlocked for good")
	}
	// time's up
	now := time.Now()
	a.now = func() time.Time { return now }
	_, _ = a.Lock(now.Add(10*time.Minute).UnixMilli(), "me")
	now = now.Add(9 * time.Minute)
	if l, _ := a.Match(); !l.Locked {
		t.Fatal("too early")
	}
	now = now.Add(time.Minute)
	if l, _ := a.Match(); l.Locked || a.fw.On() || a.load().Locked {
		t.Fatal("the time is up")
	}
}

func TestFlashDriveGone(t *testing.T) {
	a, _ := testApp(t)
	_ = os.WriteFile(a.boot, nil, 0o600) // a file where the folder should be: nothing can be written
	l, err := a.Lock(0, "me")
	if err != nil || !a.load().Locked || !a.fw.On() || !strings.Contains(strings.Join(l.Problems, ""), "flash drive can't be written") {
		t.Fatalf("it locks anyway, and says so: %+v %v", l, err)
	}
	if l, err = a.Unlock("me"); err != nil || a.load().Locked || a.fw.On() {
		t.Fatalf("and unlocks: %+v %v", l, err)
	}
}

func TestHalfway(t *testing.T) {
	a, f := testApp(t)
	f.broken = func(cmd, script string) error {
		if cmd == "ip6tables" {
			return errors.New("line 3 failed")
		}
		return nil
	}
	l, err := a.Lock(0, "me")
	if err != nil || len(l.Problems) != 2 || !strings.HasPrefix(l.Problems[0], "IPv6 is NOT cut off: line 3 failed") && !strings.HasPrefix(l.Problems[1], "IPv6 is NOT cut off: line 3 failed") {
		if len(l.Problems) != 1 || !strings.HasPrefix(l.Problems[0], "IPv6 is NOT cut off: line 3 failed") {
			t.Fatalf("it says what isn't cut: %+v %v", l, err)
		}
	}
	f.broken = nil
	if l, ok := a.Match(); !ok || len(l.Problems) != 0 || len(a.load().Problems) != 0 {
		t.Fatalf("tried again: %+v", l)
	}
	// marks missing: everything but the relay's way out
	_, _ = a.Unlock("me")
	f.broken = func(_, script string) error {
		if strings.Contains(script, "CONNMARK") {
			return errors.New("no CONNMARK")
		}
		return nil
	}
	l, _ = a.Lock(0, "me")
	if len(l.Problems) != 2 || !strings.Contains(l.Problems[0], "is cut off, but the relay") {
		t.Fatalf("without marks: %v", l.Problems)
	}
	if !a.fw.InPlace(a.settings()) {
		t.Error("and it doesn't keep loading")
	}
}

func TestPhoneUnlock(t *testing.T) {
	s, _, ph := testService(t)
	now := time.Now()
	s.a.now = func() time.Time { return now }
	try := func(from string, change func(*phoneTry)) (int, error) {
		n, _ := s.challenge()["nonce"].(string)
		in := phoneTry{Key: ph.ID, Nonce: n, Sig: ph.sign(n, false), Code: codeAt(now)}
		if change != nil {
			change(&in)
		}
		return s.phoneUnlock(from, in)
	}
	if c, _ := try("192.168.1.50", nil); c != 409 {
		t.Fatalf("not locked: %d", c)
	}
	_, _ = s.a.Lock(0, "me")
	other := newTestPhone()
	used := ""
	for i, x := range []struct {
		what   string
		change func(*phoneTry)
	}{
		{"wrong code", func(in *phoneTry) { in.Code = "000000"; used = in.Nonce }},
		{"no code", func(in *phoneTry) { in.Code = "" }},
		{"a number used before", func(in *phoneTry) { in.Nonce = used; in.Sig = ph.sign(used, false) }},
		{"a made-up number", func(in *phoneTry) { in.Nonce = randHex(16); in.Sig = ph.sign(in.Nonce, false) }},
		{"another phone's signature", func(in *phoneTry) { in.Sig = other.sign(in.Nonce, false) }},
		{"start again what was running, not signed for", func(in *phoneTry) { in.Restore = true }},
		{"an unknown phone", func(in *phoneTry) { in.Key = "k2" }},
		{"no signature", func(in *phoneTry) { in.Sig = "" }},
	} {
		if c, err := try(fmt.Sprintf("10.0.0.%d", i), x.change); c != 403 || !s.a.load().Locked {
			t.Errorf("%s: %d %v", x.what, c, err)
		}
	}
	// too old
	n, _ := s.challenge()["nonce"].(string)
	now = now.Add(challengeTTL + time.Second)
	if c, _ := s.phoneUnlock("10.0.1.1", phoneTry{Key: ph.ID, Nonce: n, Sig: ph.sign(n, false), Code: codeAt(now)}); c != 403 {
		t.Errorf("an old number: %d", c)
	}
	// wrong codes count for the phone, from whatever address (two were spent above)
	for i := range 3 {
		if c, _ := try(fmt.Sprintf("10.0.2.%d", i), func(in *phoneTry) { in.Code = "000000" }); c != 403 {
			t.Fatalf("try %d: %d", i, c)
		}
	}
	if c, err := try("relay", nil); c != 429 || !s.a.load().Locked {
		t.Fatalf("too many: %d %v", c, err)
	}
	now = now.Add(31 * time.Second)
	restored := make(chan bool, 1)
	s.restRun = func(r bool) { restored <- r }
	c, err := try("192.168.1.50", func(in *phoneTry) { in.Restore = true; in.Sig = ph.sign(in.Nonce, true) })
	if c != 200 || s.a.load().Locked || s.a.fw.On() || !strings.Contains(s.a.load().EndedBy, "a phone") {
		t.Fatalf("unlock: %d %v %+v", c, err, s.a.load())
	}
	if !<-restored {
		t.Error("asked to start again what was running")
	}
}

// Without a way to check the code, no phone gets in, however good its signature is.
func TestNoCodeNoUnlock(t *testing.T) {
	s, _, ph := testService(t)
	_, _ = s.a.Lock(0, "me")
	try := func() (int, error) {
		n, _ := s.challenge()["nonce"].(string)
		return s.phoneUnlock("192.168.1.50", phoneTry{Key: ph.ID, Nonce: n, Sig: ph.sign(n, false), Code: codeAt(time.Now())})
	}
	writeTemplate(s.a, "my-S71-Hub.xml", "ghcr.io/elremeithi/s71-hub:latest", "HUB_TOTP_SECRET", "MZXW6YTBOI======MZXW6YTBOI", "HUB_PASSWORD", "x")
	if c, err := try(); c != 503 || !s.a.load().Locked {
		t.Errorf("another secret in the template: %d %v", c, err)
	}
	writeTemplate(s.a, "my-S71-Hub.xml", "plexinc/plex", "HUB_TOTP_SECRET", testTOTP)
	if c, err := try(); c != 503 || !s.a.load().Locked {
		t.Errorf("no template: %d %v", c, err)
	}
	// two templates: the one the hub uses counts
	writeTemplate(s.a, "my-A-old-hub.xml", "ghcr.io/elremeithi/s71-hub:1.0", "HUB_PASSWORD", "old")
	writeTemplate(s.a, "my-S71-Hub.xml", "ghcr.io/elremeithi/s71-hub:latest", "HUB_TOTP_SECRET", testTOTP)
	if c, err := try(); c != 200 {
		t.Errorf("the right one of two templates: %d %v", c, err)
	}
}

// hubSays sends a sealed message as the hub does.
func hubSays(t *testing.T, srv http.Handler, key, from string, req request) (int, map[string]any, []byte) {
	t.Helper()
	plain, _ := json.Marshal(req)
	e, _ := sealBox(hubSealKey(key), sealAAD("req", "hub", ""), plain)
	e.K = "hub"
	body, _ := json.Marshal(e)
	code, out := post(srv, from, "/v1/hub", body)
	return code, openAnswer(t, hubSealKey(key), "hub", req.N, out), body
}

func post(srv http.Handler, from, path string, body []byte) (int, []byte) {
	r := httptest.NewRequest("POST", path, bytes.NewReader(body))
	r.RemoteAddr = net.JoinHostPort(from, "4000")
	r.Header.Set("X-S71", "1")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

func openAnswer(t *testing.T, key []byte, id, nonce string, out []byte) map[string]any {
	var e envelope
	_ = json.Unmarshal(out, &e)
	if e.C == "" {
		return nil
	}
	b, err := sealOpen(key, sealAAD("res", id, nonce), e)
	if err != nil {
		t.Fatalf("the answer doesn't open: %v", err)
	}
	if _, err := sealOpen(key, sealAAD("res", id, "another"), e); err == nil {
		t.Fatal("the answer isn't bound to its question")
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func ask(p string, at time.Time, body any) request {
	b, _ := json.Marshal(body)
	return request{P: p, B: b, T: at.UnixMilli(), N: randHex(16)}
}

func TestHub(t *testing.T) {
	s, _, ph := testService(t)
	srv := s.routes()
	key, _ := s.a.hubKey()
	const hub = "172.17.0.5"
	now := time.Now()
	s.a.now = func() time.Time { return now }

	early := ask("unlock", now, map[string]string{"how": "at home"})
	code, out, lockMsg := hubSays(t, srv, key, hub, ask("lock", now, map[string]any{"until": 0, "by": "Edge\non Windows"}))
	if code != 200 || out["s"] != 200.0 || !s.a.load().Locked || s.a.load().By != "the hub: Edge on Windows" {
		t.Fatalf("lock: %d %v %+v", code, out, s.a.load())
	}
	now = now.Add(time.Second)
	if c, _ := post(srv, hub, "/v1/hub", lockMsg); c != 409 {
		t.Errorf("the same message again: %d", c)
	}
	s.a.save(Lock{Locked: true, Since: now.UnixMilli()})
	if c, _, _ := hubSays(t, srv, key, hub, early); c != 409 || !s.a.load().Locked {
		t.Errorf("an unlock from before the lock: %d", c)
	}
	started := s.started
	s.started = now.Add(time.Second)
	if c, _, _ := hubSays(t, srv, key, hub, ask("unlock", now, nil)); c != 409 || !s.a.load().Locked {
		t.Errorf("an unlock from before the service started: %d", c)
	}
	s.started = started
	if c, _, _ := hubSays(t, srv, key, hub, ask("unlock", now.Add(-3*time.Minute), nil)); c != 409 {
		t.Errorf("an old one: %d", c)
	}
	// a phone can't be added during a lock
	now = now.Add(time.Second)
	proof := codeProof(key, "totp", testTOTP)
	if _, out, _ = hubSays(t, srv, key, hub, ask("hello", now, Phones{Phones: []Phone{{ID: "evil"}, ph.Phone}, Proof: proof})); out["s"] != 200.0 || len(s.a.phones().Phones) != 1 {
		t.Errorf("hello during a lock: %v %v", out, s.a.phones())
	}
	// the phone's key as the hub's, and a wrong key
	if c, _, _ := hubSays(t, srv, "not the key, but as long as one is", hub, ask("unlock", now, nil)); c != 401 {
		t.Errorf("a wrong key: %d", c)
	}
	if _, out, _ = hubSays(t, srv, key, hub, ask("unlock", now, map[string]string{"how": "at home"})); out["s"] != 200.0 || s.a.load().Locked || s.a.fw.On() {
		t.Fatalf("unlock: %v", out)
	}
	_, out, _ = hubSays(t, srv, key, hub, ask("hello", now, Phones{Phones: []Phone{ph.Phone, {ID: "k2", Pub: ph.Pub}}, Proof: proof}))
	b := out["b"].(map[string]any)
	if len(s.a.phones().Phones) != 2 || b["phones"] != 2.0 || b["phoneWhy"] != nil || b["service"] != true {
		t.Errorf("hello: %v", out)
	}
	for range 5 {
		hubSays(t, srv, "not the key, but as long as one is", "192.168.1.66", ask("unlock", now, nil))
	}
	if c, _, _ := hubSays(t, srv, "not the key, but as long as one is", "192.168.1.66", ask("unlock", now, nil)); c != 429 {
		t.Errorf("guessing keys: %d", c)
	}
	if c, _, _ := hubSays(t, srv, key, hub, ask("hello", now, Phones{Phones: []Phone{ph.Phone}, Proof: proof})); c != 200 {
		t.Errorf("the hub isn't held up by someone else's guesses: %d", c)
	}
}

func TestHTTP(t *testing.T) {
	s, _, ph := testService(t)
	srv := s.routes()
	_, _ = s.a.Lock(0, "me")
	get := func(head ...string) (int, map[string]any) {
		r := httptest.NewRequest("GET", "/api/panic/challenge", nil)
		r.RemoteAddr = "192.168.1.50:4000"
		for i := 0; i < len(head); i += 2 {
			r.Header.Set(head[i], head[i+1])
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	c, m := get()
	if c != 200 || m["active"] != true || m["since"] == nil {
		t.Fatalf("challenge: %d %v", c, m)
	}
	if c, _ := get("X-Forwarded-For", "203.0.113.9"); c != 403 {
		t.Errorf("through a proxy: %d", c)
	}
	nonce := m["nonce"].(string)
	body, _ := json.Marshal(map[string]any{"key": ph.ID, "nonce": nonce, "sig": ph.sign(nonce, false), "code": codeAt(time.Now()), "restore": false})
	r := httptest.NewRequest("POST", "/api/panic/remote-unlock", bytes.NewReader(body))
	r.RemoteAddr = "192.168.1.50:4000"
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 400 || !s.a.load().Locked {
		t.Errorf("a web page's request: %d", w.Code)
	}
	if c, out := post(srv, "192.168.1.50", "/api/panic/remote-unlock", body); c != 200 || s.a.load().Locked {
		t.Fatalf("the phone's own message: %d %s", c, out)
	}
	for range perMinute {
		get()
	}
	if c, _ := get(); c != 429 {
		t.Errorf("a flood: %d", c)
	}
}

type fakeConn struct {
	net.Conn
	from   string
	closed bool
}

func (c *fakeConn) RemoteAddr() net.Addr {
	return net.TCPAddrFromAddrPort(netip.MustParseAddrPort(c.from))
}
func (c *fakeConn) Close() error { c.closed = true; return nil }

type fakeListener struct {
	net.Listener
	conns []*fakeConn
}

func (l *fakeListener) Accept() (net.Conn, error) {
	if len(l.conns) == 0 {
		return nil, io.EOF
	}
	c := l.conns[0]
	l.conns = l.conns[1:]
	return c, nil
}

func TestOnlyHome(t *testing.T) {
	s, _, _ := testService(t)
	st := s.a.settings()
	_ = st.set("RANGES", "100.64.0.0/10")
	_ = s.a.saveSettings(st)
	_ = os.WriteFile(s.a.fw.proc+"/ipv6_route", []byte("20010db8000100000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     br0\n"), 0o644)
	var all []*fakeConn
	for _, from := range []string{"203.0.113.9:1", "[2001:db8:9::9]:1", "8.8.8.8:1", "[::ffff:203.0.113.9]:1", "192.168.1.50:1", "100.64.0.2:1", "[2001:db8:1::50]:1", "[fe80::1%eth0]:1", "[::ffff:10.0.0.1]:1", "127.0.0.1:1"} {
		all = append(all, &fakeConn{from: from})
	}
	l := &homeListener{Listener: &fakeListener{conns: slices.Clone(all)}, s: s, open: map[string]int{}}
	n := 0
	for {
		c, err := l.Accept()
		if err != nil {
			break
		}
		n++
		if n == 1 {
			_ = c.Close()
			_ = c.Close()
		}
	}
	if n != 6 {
		t.Errorf("%d let in", n)
	}
	for i, c := range all {
		if want := i < 5; c.closed != want {
			t.Errorf("%s: closed %v", c.from, c.closed)
		}
	}
	if len(l.open) != 5 {
		t.Errorf("open: %v", l.open)
	}
	l.Listener = &fakeListener{}
	for range maxConnsPerIP + 5 {
		l.Listener.(*fakeListener).conns = append(l.Listener.(*fakeListener).conns, &fakeConn{from: "192.168.1.77:1"})
	}
	for n = 0; ; n++ {
		if _, err := l.Accept(); err != nil {
			break
		}
	}
	if n != maxConnsPerIP {
		t.Errorf("one address holds %d connections", n)
	}
}

// The relay, both kinds: the hub's place is taken during a lock, and given back after it.
func TestRelay(t *testing.T) {
	for _, kind := range []string{"websocket", "poll"} {
		t.Run(kind, func(t *testing.T) {
			s, _, ph := testService(t)
			jobs, replies := make(chan string), make(chan []byte, 5)
			mux := http.NewServeMux()
			authed := func(r *http.Request) bool {
				return r.Header.Get("Authorization") == "Bearer relay-token-relay-token"
			}
			if kind == "websocket" {
				mux.HandleFunc("GET /v1/hub/ws", func(w http.ResponseWriter, r *http.Request) {
					if !authed(r) {
						w.WriteHeader(401)
						return
					}
					c, err := websocket.Accept(w, r, nil)
					if err != nil {
						return
					}
					defer c.CloseNow()
					gone := make(chan struct{})
					go func() {
						defer close(gone)
						for {
							var m struct{ Body json.RawMessage }
							_, b, err := c.Read(context.Background())
							if err != nil {
								return
							}
							if json.Unmarshal(b, &m) == nil {
								replies <- m.Body
							}
						}
					}()
					for {
						select {
						case j := <-jobs:
							_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"job","id":"1","body":`+j+`}`))
						case <-gone:
							return
						}
					}
				})
			} else {
				mux.HandleFunc("GET /v1/hub/next", func(w http.ResponseWriter, r *http.Request) {
					if !authed(r) {
						w.WriteHeader(401)
						return
					}
					select {
					case j := <-jobs:
						_, _ = w.Write([]byte(`[{"id":"1","body":` + j + `}]`))
					case <-time.After(300 * time.Millisecond):
						_, _ = w.Write([]byte("[]"))
					case <-r.Context().Done():
					}
				})
			}
			mux.HandleFunc("POST /v1/hub/reply/1", func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				replies <- b
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			s.a.fw.proc = t.TempDir()

			// straight to the client: a relay on 127.0.0.1 counts as home, and stays the hub's
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			states := make(chan bool, 100)
			rc := &relayClient{url: srv.URL, token: "relay-token-relay-token", hc: srv.Client(), ws: srv.Client(),
				handle: s.relayMessage, state: func(ok bool, _ error) {
					select {
					case states <- ok:
					default:
					}
				}}
			go rc.run(ctx)
			for ok := range states {
				if ok {
					break
				}
			}
			_, _ = s.a.Lock(0, "me")
			sk, _ := base64.StdEncoding.DecodeString(ph.Seal)
			send := func(p string, body any) (map[string]any, string) {
				req := ask(p, time.Now(), body)
				plain, _ := json.Marshal(req)
				e, _ := sealBox(sk, sealAAD("req", ph.ID, ""), plain)
				e.K = ph.ID
				j, _ := json.Marshal(e)
				jobs <- string(j)
				return openAnswer(t, sk, ph.ID, req.N, <-replies), string(j)
			}
			out, first := send("challenge", nil)
			nonce, _ := out["b"].(map[string]any)["nonce"].(string)
			if out["s"] != 200.0 || nonce == "" {
				t.Fatalf("challenge: %v", out)
			}
			jobs <- first
			if b := <-replies; !strings.Contains(string(b), `"c"`) || !s.a.load().Locked {
				t.Errorf("the same message again: %s", b)
			}
			if out, _ = send("unlock", map[string]any{"nonce": nonce, "sig": ph.sign(nonce, false), "code": "000000"}); out["s"] != 403.0 {
				t.Fatalf("wrong code: %v", out)
			}
			out, _ = send("challenge", nil)
			nonce = out["b"].(map[string]any)["nonce"].(string)
			if out, _ = send("unlock", map[string]any{"nonce": nonce, "sig": ph.sign(nonce, false), "code": codeAt(time.Now())}); out["s"] != 200.0 || s.a.load().Locked {
				t.Fatalf("unlock: %v", out)
			}
			// the hub's key opens nothing here
			key, _ := s.a.hubKey()
			e, _ := sealBox(hubSealKey(key), sealAAD("req", "hub", ""), []byte(`{}`))
			e.K = "hub"
			j, _ := json.Marshal(e)
			if out := fmt.Sprint(s.relayMessage(ctx, j)); !strings.Contains(out, "doesn't know this phone") {
				t.Errorf("the hub's messages don't come this way: %s", out)
			}
		})
	}
}

func TestRelayWho(t *testing.T) {
	s, _, _ := testService(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go s.runRelay(ctx)
	is := func(want relayState) {
		t.Helper()
		var got relayState
		for range 50 {
			s.mu.Lock()
			got = s.relay
			s.mu.Unlock()
			if got == want {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Errorf("relay: %+v, want %+v", got, want)
	}
	is(relayState{})
	writeTemplate(s.a, "my-S71-Hub.xml", "ghcr.io/elremeithi/s71-hub", "HUB_TOTP_SECRET", testTOTP, "RELAY_URL", "http://127.0.0.1:1/", "RELAY_TOKEN", "x")
	is(relayState{On: true}) // ready, for a lock
	_, _ = s.a.Lock(0, "me")
	time.Sleep(1500 * time.Millisecond)
	is(relayState{On: true}) // a relay at home stays the hub's
}

func TestCommands(t *testing.T) {
	a, _ := testApp(t)
	t.Setenv("S71P_BOOT", a.boot)
	cmd := func(in string, args ...string) (int, string) {
		var b bytes.Buffer
		c := run(a, args, strings.NewReader(in), &b)
		return c, b.String()
	}
	if c, out := cmd("no\n", "lock"); c != 0 || !strings.Contains(out, "Nothing was changed") || a.load().Locked {
		t.Errorf("no: %d %s", c, out)
	}
	if c, out := cmd("", "lock", "--dry-run"); c != 0 || !strings.Contains(out, "*filter") || a.load().Locked || a.fw.On() {
		t.Errorf("dry run: %d %s", c, out)
	}
	if c, _ := cmd("yes\n", "lock"); c != 0 || !a.load().Locked {
		t.Errorf("lock: %d", c)
	}
	if _, out := cmd("", "status"); !strings.Contains(out, "LOCKED since") || !strings.Contains(out, "by the terminal") {
		t.Errorf("status: %s", out)
	}
	// the hub's part is undone by s71-unlock.php, which isn't here
	if c, out := cmd("", "unlock", "-y"); c != 2 || a.load().Locked || a.fw.On() || !strings.Contains(out, "s71-unlock.php is missing") {
		t.Errorf("unlock: %d %s", c, out)
	}
	if c, _ := cmd("", "lock", "--for", "10s", "-y"); c != 1 || a.load().Locked {
		t.Errorf("too short: %d", c)
	}
	if c, out := cmd("", "settings", "RANGES=0.0.0.0/0"); c != 1 || !strings.Contains(out, "too wide") {
		t.Errorf("settings: %d %s", c, out)
	}
	_, k1 := cmd("", "key")
	_, k2 := cmd("", "key")
	_, k3 := cmd("", "key", "--new", "-y")
	if len(strings.TrimSpace(k1)) != 64 || k1 != k2 || k1 == k3 {
		t.Errorf("keys: %s %s %s", k1, k2, k3)
	}
}

// rc.s71-panic with a stand-in for the program: it puts the lock back before the service runs,
// starts a service that died again, keeps only one, and stops all of it.
func TestRC(t *testing.T) {
	dir := t.TempDir()
	log, bin := filepath.Join(dir, "log"), filepath.Join(dir, "panic")
	stub := "#!/bin/bash\necho \"$1\" >> " + log + "\n[ \"$1\" = service ] && echo $$ > " + dir + "/pid && exec sleep 60\nexit 0\n"
	if err := os.WriteFile(bin, []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	rc := func(what string) string {
		c := exec.Command("./rc.s71-panic", what)
		c.Env = append(os.Environ(), "S71P_BIN="+bin, "S71P_RUN="+filepath.Join(dir, "run"))
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", what, err, out)
		}
		return string(out)
	}
	defer rc("stop")
	calls := func() string { b, _ := os.ReadFile(log); return strings.Join(strings.Fields(string(b)), " ") }
	pid := func() int {
		b, _ := os.ReadFile(filepath.Join(dir, "pid"))
		n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		return n
	}
	wait := func(want string) {
		t.Helper()
		for i := 0; i < 80 && calls() != want; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		if calls() != want {
			t.Fatalf("got %q, want %q", calls(), want)
		}
		time.Sleep(200 * time.Millisecond)
	}
	rc("start")
	wait("apply service")
	if out := rc("start"); !strings.Contains(out, "already") {
		t.Fatal(out)
	}
	wait("apply service apply")
	syscall.Kill(pid(), syscall.SIGKILL)
	wait("apply service apply service")
	last := pid()
	rc("stop")
	time.Sleep(3500 * time.Millisecond)
	if syscall.Kill(last, 0) == nil || calls() != "apply service apply service" {
		t.Fatalf("still running after stop: %s", calls())
	}
	rc("restart")
	wait("apply service apply service apply service")
}

// The relay as it's shipped (relay/), with the phone's side of it: what goes in at /v1/send comes
// to the plugin and back.
func TestRealRelay(t *testing.T) {
	dir := t.TempDir()
	b := exec.Command("go", "build", "-o", dir+"/relay", ".")
	b.Dir = "../relay"
	if out, err := b.CombinedOutput(); err != nil {
		t.Skipf("can't build the relay here: %s", out)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	relay := exec.Command(dir + "/relay")
	relay.Env = []string{"RELAY_ADDR=" + addr, "RELAY_TOKEN=relay-token-relay-token-relay"}
	if err := relay.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = relay.Process.Kill(); _ = relay.Wait() }()

	s, _, ph := testService(t)
	s.a.fw.proc = t.TempDir()
	_, _ = s.a.Lock(0, "me")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	rc := &relayClient{url: "http://" + addr, token: "relay-token-relay-token-relay", hc: http.DefaultClient, ws: http.DefaultClient, handle: s.relayMessage, state: func(bool, error) {}}
	go rc.run(ctx)

	sk, _ := base64.StdEncoding.DecodeString(ph.Seal)
	send := func(p string, body any) map[string]any {
		t.Helper()
		var last string
		for range 60 {
			req := ask(p, time.Now(), body)
			plain, _ := json.Marshal(req)
			e, _ := sealBox(sk, sealAAD("req", ph.ID, ""), plain)
			e.K = ph.ID
			j, _ := json.Marshal(e)
			res, err := http.Post("http://"+addr+"/v1/send", "application/json", bytes.NewReader(j))
			if err == nil {
				b, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if res.StatusCode == 200 {
					return openAnswer(t, sk, ph.ID, req.N, b)
				}
				last = string(b)
			}
			time.Sleep(200 * time.Millisecond) // the plugin isn't connected yet
		}
		t.Fatalf("no answer through the relay: %s", last)
		return nil
	}
	nonce, _ := send("challenge", nil)["b"].(map[string]any)["nonce"].(string)
	if out := send("unlock", map[string]any{"nonce": nonce, "sig": ph.sign(nonce, false), "code": codeAt(time.Now())}); out["s"] != 200.0 || s.a.load().Locked {
		t.Fatalf("unlock: %v", out)
	}
}
