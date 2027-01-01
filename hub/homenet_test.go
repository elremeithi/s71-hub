package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type hnSaid struct{ level, subject, text string }

func hnEnv(t *testing.T) (*Hub, *HomeNet, *[]hnSaid, func(m, p string, body any, want int) map[string]any) {
	t.Helper()
	t.Setenv("PIHOLE_URL", "")
	a := newApkEnv(t)
	n, owner := a.h.homenet, a.on()
	said := &[]hnSaid{}
	n.say = func(level, subject, text string) { *said = append(*said, hnSaid{level, subject, text}) }
	n.routes(a.mux)
	return a.h, n, said, func(method, path string, body any, want int) map[string]any {
		t.Helper()
		code, v, w := a.call(owner, method, path, body)
		if code != want {
			t.Fatalf("%s %s: %d %s, not %d", method, path, code, w.Body, want)
		}
		return v
	}
}

// A NUT server, as upsd speaks.
func nutServer(t *testing.T, vars map[string]string, clients []string, mode string) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if mode == "refuse" {
					return
				}
				for sc := bufio.NewScanner(c); sc.Scan(); {
					switch q := sc.Text(); {
					case q == "LIST UPS":
						fmt.Fprint(c, "BEGIN LIST UPS\nUPS cellar \"Old one\"\nUPS ups \"Back-UPS \\\"home\\\"\"\nEND LIST UPS\n")
					case q == "LIST VAR ups" && mode == "stale":
						fmt.Fprint(c, "ERR DATA-STALE\n")
					case q == "LIST VAR ups":
						fmt.Fprint(c, "BEGIN LIST VAR ups\n")
						for k, v := range vars {
							fmt.Fprintf(c, "VAR ups %s \"%s\"\n", k, v)
						}
						fmt.Fprint(c, "END LIST VAR ups\n")
					case q == "LIST CLIENT ups" && mode == "old":
						fmt.Fprint(c, "ERR INVALID-ARGUMENT\n")
					case q == "LIST CLIENT ups":
						fmt.Fprint(c, "BEGIN LIST CLIENT ups\n")
						for _, x := range clients {
							fmt.Fprintf(c, "CLIENT ups %s\n", x)
						}
						fmt.Fprint(c, "END LIST CLIENT ups\n")
					case q == "LOGOUT":
						fmt.Fprint(c, "OK Goodbye\n")
						return
					default:
						fmt.Fprint(c, "ERR UNKNOWN-COMMAND\n")
					}
				}
			}()
		}
	}()
	return l.Addr().String()
}

func TestUPSAsk(t *testing.T) {
	vars := map[string]string{"ups.status": "OL CHRG", "battery.charge": "97", "battery.runtime": "2520", "ups.load": "18", "ups.realpower.nominal": "865", "input.voltage": "231.0", "device.mfr": "American Power Conversion", "device.model": `Back-UPS \"X\" 1600`}
	at := nutServer(t, vars, []string{"127.0.0.1", "192.168.1.10", "192.168.1.10"}, "")
	u, err := upsAsk(t.Context(), at, "")
	if err != nil || u.Name != "ups" || !slices.Equal(u.Names, []string{"cellar", "ups"}) || u.onBattery() || !slices.Equal(u.Clients, []string{"127.0.0.1", "192.168.1.10"}) || !u.Counted || u.Vars["device.model"] != `Back-UPS "X" 1600` {
		t.Fatalf("%+v %v", u, err)
	}
	v := (&hnUPS{now: u}).view()
	if v["charge"] != 97.0 || v["left"] != 2520.0 || v["watts"] != 865*0.18 || v["model"] != `American Power Conversion Back-UPS "X" 1600` {
		t.Fatalf("%v", v)
	}
	if u, err := upsAsk(t.Context(), nutServer(t, vars, nil, "old"), "ups"); err != nil || u.Counted {
		t.Fatalf("a server from before LIST CLIENT: %+v %v", u, err)
	}
	for mode, want := range map[string]string{"refuse": "only speaks with devices you allow", "stale": "lost contact with the UPS"} {
		if _, err := upsAsk(t.Context(), nutServer(t, vars, nil, mode), ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", mode, err)
		}
	}
	if _, err := upsAsk(t.Context(), at, "attic"); err == nil || !strings.Contains(err.Error(), "but: cellar, ups") {
		t.Error(err)
	}
	web := httptest.NewServer(http.NotFoundHandler())
	defer web.Close()
	if _, err := upsAsk(t.Context(), strings.TrimPrefix(web.URL, "http://"), ""); err == nil {
		t.Error("a web server is no UPS server")
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	l.Close()
	if _, err := upsAsk(t.Context(), l.Addr().String(), ""); err == nil || !strings.Contains(err.Error(), "Enable network UPS server") {
		t.Error(err)
	}
	for in, want := range map[string]string{"192.168.1.20": "192.168.1.20:3493", " nas.local:4000 ": "nas.local:4000", "http://192.168.1.20/": "192.168.1.20:3493", "": "", "a b": "", "x:99999": "", "-oops": ""} {
		if got, err := upsAddr(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

func upsLike(status string, charge int) *upsNow {
	return &upsNow{Name: "ups", Vars: map[string]string{"ups.status": status, "battery.charge": strconv.Itoa(charge), "battery.runtime": "1200", "ups.load": "20"}}
}

func TestUPSPowerCut(t *testing.T) {
	_, n, said, _ := hnEnv(t)
	n.st.Settings.UPS, n.st.Settings.Shut = "192.168.1.20:3493", true
	n.st.Settings.UPSName = "ups"
	shut := 0
	n.ups.shut = func() error { shut++; return nil }
	at := time.Date(2026, 12, 26, 14, 0, 0, 0, time.Local)
	step := func(after time.Duration, u *upsNow, err error) {
		at = at.Add(after)
		n.upsStep(at, n.st.Settings, u, err)
	}
	last := func() string {
		if len(*said) == 0 {
			return ""
		}
		return (*said)[len(*said)-1].subject
	}
	step(0, upsLike("OL CHRG", 100), nil)
	step(10*time.Second, upsLike("OB DISCHRG", 100), nil) // a flicker
	step(5*time.Second, upsLike("OL", 100), nil)
	if len(*said) != 0 || len(n.st.Cuts) != 0 {
		t.Fatalf("a flicker is no power cut: %v", *said)
	}
	step(10*time.Second, upsLike("OL CAL OB", 60), nil)
	step(5*time.Second, upsLike("OL CAL OB", 40), nil)
	if len(*said) != 0 || shut != 0 {
		t.Fatal("a battery test is no power cut")
	}
	step(10*time.Second, upsLike("OB DISCHRG", 100), nil)
	step(5*time.Second, upsLike("OB DISCHRG", 99), nil)
	if last() != "The power is away" || (*said)[0].level != "ALERT" || !strings.Contains((*said)[0].text, "at 99 % and it lasts about 20 minutes") || !strings.Contains((*said)[0].text, "in 3 minutes") {
		t.Fatalf("%v", *said)
	}
	for range 34 { // up to 2 min 55
		step(5*time.Second, upsLike("OB DISCHRG", 90), nil)
	}
	if shut != 0 {
		t.Fatal("too early")
	}
	step(5*time.Second, upsLike("OB DISCHRG", 90), nil)
	step(5*time.Second, upsLike("OB DISCHRG", 88), nil)
	if shut != 1 || last() != "Unraid is shutting down" || !strings.Contains((*said)[len(*said)-1].text, "The power has been away for 3 minutes") {
		t.Fatalf("%d %v", shut, *said)
	}
	step(5*time.Second, upsLike("OB DISCHRG", 88), nil)
	if shut != 1 {
		t.Fatal("asked once is enough")
	}
	step(time.Minute, upsLike("OL CHRG", 85), nil)
	c := n.st.Cuts
	if len(c) != 1 || c[0].To == nil || !c[0].Shut || *c[0].Low != 88 || last() != "The power is back after 4 minutes" {
		t.Fatalf("%+v %v", c, *said)
	}

	// A low battery, a NAS that shuts everything down, and one that goes away: each is enough, also earlier.
	for name, fn := range map[string]func(){
		"low":    func() { step(5*time.Second, upsLike("OB LB", 9), nil); step(5*time.Second, upsLike("OB LB", 9), nil) },
		"charge": func() { step(5*time.Second, upsLike("OB", 30), nil); step(5*time.Second, upsLike("OB", 29), nil) },
		"fsd": func() {
			step(5*time.Second, upsLike("FSD OB LB", 9), nil)
			step(5*time.Second, upsLike("FSD OB LB", 9), nil)
		},
		"gone": func() {
			gone := errors.New("192.168.1.20 stopped answering")
			for range 7 {
				step(5*time.Second, nil, gone)
			}
		},
	} {
		n.ups.reset()
		n.st.Cuts, shut = nil, 0
		step(time.Hour, upsLike("OL", 100), nil)
		step(10*time.Second, upsLike("OB", 80), nil)
		step(5*time.Second, upsLike("OB", 80), nil)
		if shut != 0 {
			t.Fatalf("%s: too early", name)
		}
		if fn(); shut != 1 {
			t.Errorf("%s: asked %d times", name, shut)
		}
	}

	// On mains, a NAS that goes away is only worth a notice, and only after a while.
	n.ups.reset()
	n.st.Cuts, shut, *said = nil, 0, nil
	step(time.Hour, upsLike("OL", 100), nil)
	for range 40 {
		step(10*time.Second, nil, errors.New("192.168.1.20 doesn't answer"))
	}
	if shut != 0 || len(*said) != 1 || last() != "RaidPilot can't see the UPS" {
		t.Fatalf("%d %v", shut, *said)
	}
	// Not asked for: it never shuts down. And it says so when it can't.
	n.st.Settings.Shut = false
	step(10*time.Second, upsLike("OB LB", 5), nil)
	step(5*time.Second, upsLike("OB LB", 5), nil)
	step(5*time.Second, upsLike("OB LB", 5), nil)
	if shut != 0 {
		t.Fatal("it was switched off")
	}
	n.st.Settings.Shut, *said = true, nil
	n.ups.shut = func() error { return errors.New("the helper isn't running") }
	step(5*time.Second, upsLike("OB LB", 5), nil)
	if last() != "Unraid could not be shut down" {
		t.Fatalf("%v", *said)
	}
}

func TestUPSReplacementNoticeOffPreservesCriticalAlerts(t *testing.T) {
	_, n, said, call := hnEnv(t)
	if n.st.Settings.UPSReplaceNotice {
		t.Fatal("replacement advisory should default off")
	}
	n.st.Settings.UPS, n.st.Settings.UPSName = "192.0.2.20:3493", "ups"
	at := time.Date(2026, 12, 26, 14, 0, 0, 0, time.Local)
	step := func(status string, charge int) {
		at = at.Add(5 * time.Second)
		n.upsStep(at, n.st.Settings, upsLike(status, charge), nil)
	}
	step("OL RB", 100)
	if len(*said) != 0 {
		t.Fatalf("muted replace advisory: %v", *said)
	}
	// Exercise the real config API without changing the UPS host, avoiding a real lookup.
	call("PUT", "/api/homenet/settings", map[string]any{"upsReplaceNotice": true}, 200)
	if !n.settings().UPSReplaceNotice {
		t.Fatal("preference not saved")
	}
	step("OL RB", 100)
	step("OL RB", 100)
	if len(*said) != 1 || (*said)[0].subject != "UPS reported a replace-battery flag" {
		t.Fatalf("opt-in advisory: %v", *said)
	}
	call("PUT", "/api/homenet/settings", map[string]any{"upsReplaceNotice": false}, 200)
	at = at.Add(8 * 24 * time.Hour)
	step("OB RB LB", 8)
	step("OB RB LB", 7)
	if len(*said) != 3 || (*said)[1].subject != "The power is away" || (*said)[2].subject != "The UPS's battery is nearly empty" {
		t.Fatalf("critical notices changed: %v", *said)
	}
	if (*said)[1].level != "ALERT" || (*said)[2].level != "ALERT" {
		t.Fatal("critical severity changed")
	}
}

func TestHomeNetLine(t *testing.T) {
	_, n, said, _ := hnEnv(t)
	at := time.Date(2026, 12, 26, 9, 0, 0, 0, time.Local)
	step := func(after time.Duration, ok bool, names error, where string) time.Duration {
		at = at.Add(after)
		return n.lineStep(at, ok, 12*time.Millisecond, names, where)
	}
	step(0, true, nil, "")
	step(30*time.Second, false, nil, "line") // once can be anything
	step(5*time.Second, true, nil, "")
	if len(n.st.Aways) != 0 {
		t.Fatal("one lost answer isn't an outage")
	}
	step(30*time.Second, false, nil, "home")
	step(5*time.Second, false, nil, "home")
	step(5*time.Second, false, nil, "line")
	step(5*time.Minute, true, nil, "")
	a := n.st.Aways
	if len(a) != 1 || a[0].What != "line" || a[0].long() != 5*time.Minute+10*time.Second {
		t.Fatalf("%+v", a)
	}
	if len(*said) != 1 || (*said)[0].subject != "The internet was away for 5 minutes" || !strings.Contains((*said)[0].text, "the provider's line") {
		t.Fatalf("%v", *said)
	}
	for range 4 {
		step(time.Minute, true, errors.New("no names"), "")
	}
	step(3*time.Minute, true, errSkipped, "")
	step(time.Second, true, nil, "")
	if a := n.st.Aways; len(a) != 2 || a[1].What != "names" || a[1].To == nil || (*said)[1].subject != "Pi-hole was away for 6 minutes" {
		t.Fatalf("%+v %v", a, *said)
	}
	step(2*time.Hour, true, nil, "")
	if h := n.st.Hours; len(h) == 0 || h[0].Ms != 12 || h[0].Lost != 4 {
		t.Fatalf("%+v", h)
	}
	// What's kept is there again after a restart.
	n.mu.Lock()
	_ = n.save()
	n.mu.Unlock()
	n.reload()
	if len(n.st.Aways) != 2 || !n.st.Settings.Watch {
		t.Fatalf("%+v", n.st)
	}

	for _, x := range []struct{ home, gw, want string }{
		{"192.168.1.10", "192.168.1.254 172.18.0.1", "192.168.1.254 192.168.1.1"}, {"192.168.1.10", "172.17.0.1", "192.168.1.1"}, {"", "10.0.0.1 172.17.0.1 8.8.8.8 fe80::1 x", "10.0.0.1"},
		{"172.16.5.2", "172.16.5.1", "172.16.5.1"}, {"tower.local", "192.168.0.1", "192.168.0.1"}, {"192.168.1.1", "192.168.1.1", ""}, {"203.0.113.5", "", ""},
	} {
		if got := strings.Join(maybeRouter(x.home, strings.Fields(x.gw)), " "); got != x.want {
			t.Errorf("%s with %s: %q, not %q", x.home, x.gw, got, x.want)
		}
	}
	// A server that starts may have its network a moment later: that's no outage.
	n.line, n.st.Aways = hnLine{dial: n.line.dial}, nil
	for range 5 {
		step(5*time.Second, false, nil, "")
	}
	if step(5*time.Second, true, nil, ""); len(n.st.Aways) != 0 {
		t.Fatalf("%+v", n.st.Aways)
	}

	// The real looking: one address that answers is enough, and a machine that refuses is there.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	shut, _ := net.Listen("tcp", "127.0.0.1:0")
	shut.Close()
	n.line.to = []string{shut.Addr().String()}
	if _, ok := n.answers(t.Context()); !ok {
		t.Error("a machine that refuses is there")
	}
	n.line.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == l.Addr().String() {
			return net.Dial(network, addr)
		}
		return nil, errors.New("no route")
	}
	n.line.to = []string{"192.0.2.1:443", l.Addr().String(), "192.0.2.2:443"}
	for range 3 {
		if _, ok := n.answers(t.Context()); !ok {
			t.Error("one of three answers")
		}
	}
	n.line.to = []string{"192.0.2.1:443", "192.0.2.2:443"}
	if _, ok := n.answers(t.Context()); ok {
		t.Error("none answers")
	}
}

func TestHomeNetSpeed(t *testing.T) {
	_, n, said, call := hnEnv(t)
	var mu sync.Mutex
	var up int64
	mode := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		m := mode
		mu.Unlock()
		if m == "busy" {
			w.WriteHeader(429)
			return
		}
		w.Header().Set("Cf-Ray", "8f1234567890abcd-DXB")
		switch r.URL.Path {
		case "/__down":
			left, _ := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
			w.Header().Set("Content-Length", strconv.FormatInt(left, 10))
			b := make([]byte, 64<<10)
			for left > 0 { // about 20 MB/s in every connection
				k, err := w.Write(b[:min(left, int64(len(b)))])
				if err != nil {
					return
				}
				left -= int64(k)
				time.Sleep(3 * time.Millisecond)
			}
		case "/__up":
			k, _ := io.Copy(io.Discard, r.Body)
			mu.Lock()
			up += k
			mu.Unlock()
		}
	}))
	defer srv.Close()
	n.speed.at, n.line.to = srv.URL, []string{strings.TrimPrefix(srv.URL, "http://")}
	n.st.Settings.SpeedMost = 100
	call("POST", "/api/homenet/speed", nil, 200)
	call("POST", "/api/homenet/speed", nil, 409)
	wait := func() hnSpeed {
		for range 400 {
			if n.speed.view() == nil {
				n.mu.Lock()
				defer n.mu.Unlock()
				return n.speeds[len(n.speeds)-1]
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("it takes too long")
		return hnSpeed{}
	}
	r := wait()
	if r.Err != "" || r.Down < 100 || r.Down > 3000 || r.Up <= 0 || r.From != "DXB" || r.Used < 60 || r.Used > 130 || r.By != "asked" || r.Ms < 1 {
		t.Fatalf("%+v", r)
	}
	mu.Lock()
	mode = "busy"
	mu.Unlock()
	n.speed.start(n, true)
	if r := wait(); !strings.Contains(r.Err, "asks to wait") {
		t.Fatalf("%+v", r)
	}
	// By itself: only when that was chosen, and not again right after one that failed.
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.Local)
	n.now = func() time.Time { return now }
	n.mu.Lock()
	n.speeds = nil
	if n.nextSpeed() != 0 {
		t.Error("nobody asked for it")
	}
	n.st.Settings.SpeedEvery = 6
	n.speeds = []hnSpeed{{T: now.Add(-7 * time.Hour).Unix(), Down: 90}, {T: now.Add(-time.Hour).Unix(), Down: 90, By: "asked"}}
	if n.nextSpeed() != now.Unix() {
		t.Error("it's time")
	}
	n.speeds = append(n.speeds, hnSpeed{T: now.Unix(), Down: 90})
	if n.nextSpeed() != now.Add(6*time.Hour).Unix() {
		t.Error("six hours later")
	}
	n.st.Settings.PlanDown = 500
	n.mu.Unlock()
	for range 5 {
		n.keepSpeed(hnSpeed{T: now.Unix(), Down: 100, Up: 10})
	}
	if len(*said) != 1 || !strings.Contains((*said)[0].text, "less than half of your 500 Mbit/s") {
		t.Fatalf("%v", *said)
	}
}

func TestHomeNetDevices(t *testing.T) {
	h, n, said, call := hnEnv(t)
	now := time.Now()
	pi := map[string]*hnFound{
		"3c:ec:ef:12:34:56": {ip: "192.168.1.10", ips: []string{"192.168.1.10"}, host: "tower", maker: "Super Micro", first: now.AddDate(-1, 0, 0), seen: now},
		"ip-192.168.1.50":   {ip: "192.168.1.50", ips: []string{"192.168.1.50"}, host: "gaming-pc", first: now.AddDate(0, -2, 0), seen: now.Add(-time.Hour)},
		"aa:bb:cc:00:00:01": {ip: "192.168.1.60", ips: []string{"192.168.1.60"}, host: "Galaxy", first: now.AddDate(0, -2, 0), seen: now.Add(-2 * time.Minute)},
		"aa:bb:cc:00:00:02": {ip: "192.168.1.61", ips: []string{"192.168.1.61"}, first: now.AddDate(-2, 0, 0), seen: now.AddDate(0, -3, 0)},
	}
	n.devs.pi = func(context.Context) (map[string]*hnFound, error) { return pi, nil }
	_ = os.MkdirAll(h.hostDir(), 0o755)
	neigh := "192.168.1.50 dev br0 lladdr 1c:69:7a:aa:bb:cc REACHABLE\n172.17.0.4 dev docker0 lladdr 02:42:ac:11:00:04 REACHABLE\n192.168.1.99 dev br0 FAILED\n192.168.1.70 dev br0 lladdr 1c:69:7a:aa:bb:dd STALE\nnonsense\n"
	_ = os.WriteFile(filepath.Join(h.hostDir(), "neigh"), []byte(neigh), 0o644)
	n.lookDevices(t.Context())
	ids := func() (out []string) {
		for _, d := range call("GET", "/api/homenet", nil, 200)["devices"].([]any) {
			out = append(out, d.(map[string]any)["id"].(string))
		}
		slices.Sort(out)
		return out
	}
	if got := ids(); !slices.Equal(got, []string{"1c:69:7a:aa:bb:cc", "3c:ec:ef:12:34:56", "aa:bb:cc:00:00:01"}) || len(*said) != 0 {
		t.Fatalf("the first list is what's known: %v %v", got, *said)
	}
	if d := n.st.Devices["1c:69:7a:aa:bb:cc"]; d.Host != "gaming-pc" || !d.Known || time.Since(d.Seen) > time.Minute {
		t.Fatalf("the server's own list says which card has the address: %+v", d)
	}
	// Unraid was restarted and hasn't heard anyone yet: the PC that Pi-hole knows by its address is still the same one.
	_ = os.WriteFile(filepath.Join(h.hostDir(), "neigh"), nil, 0o644)
	pi["ip-192.168.1.50"] = &hnFound{ip: "192.168.1.50", ips: []string{"192.168.1.50"}, host: "gaming-pc", first: now, seen: now}
	n.lookDevices(t.Context())
	if got := ids(); len(got) != 3 || len(*said) != 0 {
		t.Fatalf("%v %v", got, *said)
	}
	// And one that was known by its address only keeps its name when its hardware address turns up.
	pi["ip-192.168.1.51"] = &hnFound{ip: "192.168.1.51", ips: []string{"192.168.1.51"}, first: now, seen: now}
	n.st.Devices["ip-192.168.1.51"] = &hnDevice{Name: "Laptop", Known: true, IP: "192.168.1.51", First: now}
	_ = os.WriteFile(filepath.Join(h.hostDir(), "neigh"), []byte(neigh+"192.168.1.51 dev br0 lladdr 1c:69:7a:aa:bb:ee REACHABLE\n"), 0o644)
	n.lookDevices(t.Context())
	if d := n.st.Devices["1c:69:7a:aa:bb:ee"]; d == nil || d.Name != "Laptop" || n.st.Devices["ip-192.168.1.51"] != nil || len(*said) != 0 {
		t.Fatalf("%+v %v", d, ids())
	}
	// The assistant knows them by name, and wakes one without its model when the name is exactly right.
	n.st.Devices["1c:69:7a:aa:bb:ee"].Wake = true
	for in, want := range map[string]string{"laptop": "1c:69:7a:aa:bb:ee", "the Laptop": "1c:69:7a:aa:bb:ee", "gaming pc": "1c:69:7a:aa:bb:cc", "tablet": "", "": ""} {
		if id, _, err := n.toWake(in); id != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", in, id, err)
		}
	}
	for in, want := range map[string]bool{"Wake up my laptop, please": true, "wake the laptop": true, "Turn on the laptop please.": true, "turn on the kitchen light": false, "wake the gaming pc": false, "how do I wake the laptop": false} {
		if q := homenetQuick(t.Context(), h, in); (q != nil) != want {
			t.Errorf("%q: %+v", in, q)
		}
	}
	if s, err := aiHomeNet(t.Context(), h, aiArgs{}); err != nil || !strings.Contains(s, "Internet: not looked yet.") || !strings.Contains(s, "Laptop") {
		t.Fatalf("%q %v", s, err)
	}
	if s, _ := aiHomeNet(t.Context(), h, aiArgs{"device": "laptop"}); !strings.Contains(s, "Laptop 192.168.1.51: at home now") {
		t.Fatalf("%q", s)
	}
	n.st.Devices["1c:69:7a:aa:bb:ee"].Wake = false
	delete(pi, "ip-192.168.1.51")

	// Later a new one is worth a notice; the same phone with another made-up address says so.
	pi["d4:6a:6a:01:02:03"] = &hnFound{ip: "192.168.1.77", ips: []string{"192.168.1.77"}, maker: "Hon Hai", first: now, seen: now}
	pi["aa:bb:cc:00:00:09"] = &hnFound{ip: "192.168.1.78", ips: []string{"192.168.1.78"}, host: "galaxy", first: now, seen: now}
	n.lookDevices(t.Context())
	n.lookDevices(t.Context())
	if len(*said) != 1 || (*said)[0].subject != "2 new devices are on your network" || !strings.Contains((*said)[0].text, "Something made by Hon Hai at 192.168.1.77") || !strings.Contains((*said)[0].text, "the same name as one you know") {
		t.Fatalf("%v", *said)
	}
	call("PUT", "/api/homenet/devices/D4-6A-6A-01-02-03", map[string]any{"name": "Printer", "known": true}, 200)
	if d := n.st.Devices["d4:6a:6a:01:02:03"]; d.Name != "Printer" || !d.Known {
		t.Fatalf("%+v", d)
	}
	call("POST", "/api/homenet/devices/known", nil, 200)
	call("PUT", "/api/homenet/devices/nonsense", map[string]any{"name": "x"}, 400)
	call("PUT", "/api/homenet/devices/00:11:22:33:44:55", map[string]any{"name": "x"}, 404)
	call("PUT", "/api/homenet/devices/00:11:22:33:44:55", map[string]any{"name": "Old PC", "ip": "oops", "add": true}, 400)
	call("PUT", "/api/homenet/devices/00:11:22:33:44:55", map[string]any{"name": "Old PC", "add": true}, 200)

	// Waking: only the helper can, and it has to be new enough.
	var woke []string
	n.devs.send = func(_ context.Context, mac net.HardwareAddr, _ string) { woke = append(woke, mac.String()) }
	call("POST", "/api/homenet/devices/00:11:22:33:44:55/wake", nil, 409)
	helper := func(v int) {
		_ = os.WriteFile(filepath.Join(h.hostDir(), "helper.json"), []byte(fmt.Sprintf(`{"at":%d,"version":%d}`, time.Now().Unix(), v)), 0o644)
	}
	helper(3)
	if e := call("POST", "/api/homenet/devices/00:11:22:33:44:55/wake", nil, 409)["error"].(string); !strings.Contains(e, "older version") {
		t.Fatal(e)
	}
	helper(4)
	call("POST", "/api/homenet/devices/00:11:22:33:44:55/wake", nil, 200)
	if left, _ := filepath.Glob(filepath.Join(h.hostDir(), "req-*")); len(left) != 1 || len(woke) != 3 {
		t.Fatalf("%v %v", left, woke)
	}
	call("DELETE", "/api/homenet/devices/00:11:22:33:44:55", nil, 200)
	if _, ok := n.st.Devices["00:11:22:33:44:55"]; ok {
		t.Fatal("it's gone")
	}
	if m := magic(net.HardwareAddr{1, 2, 3, 4, 5, 6}); len(m) != 102 || m[5] != 0xff || m[6] != 1 || m[101] != 6 {
		t.Fatalf("% x", m)
	}
}

func TestHomeNetSettings(t *testing.T) {
	h, n, _, call := hnEnv(t)
	call("PUT", "/api/homenet/settings", map[string]any{"speedEvery": 5}, 400)
	call("PUT", "/api/homenet/settings", map[string]any{"ups": "not an address"}, 400)
	at := nutServer(t, map[string]string{"ups.status": "OL", "battery.charge": "100"}, []string{"192.168.1.10"}, "")
	if got := call("POST", "/api/homenet/ups/find", map[string]any{"at": at}, 200); got["name"] != "ups" {
		t.Fatalf("%v", got)
	}
	v := call("PUT", "/api/homenet/settings", map[string]any{"ups": at, "speedEvery": 6, "speedMost": 9}, 200)
	s, u := v["settings"].(map[string]any), v["ups"].(map[string]any)
	if s["speedMost"] != 25.0 || s["watch"] != true || u["status"] != "OL" || u["clients"].([]any)[0] != "192.168.1.10" {
		t.Fatalf("%v", v)
	}
	if n.shutUnraid() == nil {
		t.Fatal("without the helper it can't")
	}
	if err := h.setService(homenetApp, false); err != nil {
		t.Fatal(err)
	}
	call("GET", "/api/homenet", nil, 409)
	if err := h.setService(homenetApp, true); err != nil {
		t.Fatal(err)
	}
	// Settings that can't be read are never overwritten.
	file := filepath.Join(n.dir, "homenet.json")
	_ = os.WriteFile(file, []byte("{broken"), 0o600)
	n.reload()
	if v := call("GET", "/api/homenet", nil, 200); v["broken"] == nil {
		t.Fatal("it should say so")
	}
	call("PUT", "/api/homenet/settings", map[string]any{"watch": false}, 500)
	if b, _ := os.ReadFile(file); string(b) != "{broken" {
		t.Fatalf("%s", b)
	}
}

// The helper really wakes: the signal arrives, and the list of who's at home is written.
func TestHelperWakes(t *testing.T) {
	for _, p := range []string{"bash", "php", "ip"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip("no " + p)
		}
	}
	h, _ := serverEnv(t)
	sc, err := h.helperScript()
	if err != nil {
		t.Fatal(err)
	}
	dir, d := t.TempDir(), h.hostDir()
	_ = os.MkdirAll(d, 0o755)
	sc = strings.ReplaceAll(sc, h.hostDirOnServer(), d)
	l, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.LocalAddr().String())
	sc = strings.Replace(sc, `foreach ([9, 7] as $port)`, `foreach ([`+port+`] as $port)`, 1)
	_ = os.WriteFile(filepath.Join(dir, "ip"), []byte("#!/bin/sh\ncase \"$*\" in\n*addr*) echo '4: br0    inet 127.0.0.1/8 brd 127.0.0.1 scope global br0'; echo '5: docker0    inet 172.17.0.1/16 brd 203.0.113.9 scope global docker0' ;;\n*neigh*) echo '192.168.1.50 dev br0 lladdr 1c:69:7a:aa:bb:cc REACHABLE'; echo '192.168.1.51 dev br0 FAILED' ;;\nesac\n"), 0o755)
	scr := filepath.Join(dir, "helper.sh")
	_ = os.WriteFile(scr, []byte(sc), 0o755)
	if err := h.hostWake("1c:69:7a:aa:bb:cc"); err != nil {
		t.Fatal(err)
	}
	if h.hostWake("1c:69:7a:aa:bb:c'") == nil || h.hostWake("ip-192.168.1.5") == nil {
		t.Fatal("only hardware addresses")
	}
	cmd := exec.Command("bash", scr)
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "S71_HELPER_SECONDS=1", "S71_RC_SAMBA=/bin/true", "S71_RC_NFSD=/bin/true", "S71_POWERDOWN=/bin/true", "S71_UNLOCK_BIN="+filepath.Join(dir, "s71-unlock"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b := make([]byte, 500)
	_ = l.SetReadDeadline(time.Now().Add(2 * time.Second))
	k, _, err := l.ReadFrom(b)
	if err != nil || string(b[:k]) != string(magic(net.HardwareAddr{0x1c, 0x69, 0x7a, 0xaa, 0xbb, 0xcc})) {
		t.Fatalf("% x %v", b[:k], err)
	}
	if lg, _ := os.ReadFile(filepath.Join(d, "helper.log")); !strings.Contains(string(lg), "woke 1c:69:7a:aa:bb:cc") {
		t.Fatalf("%s", lg)
	}
	if nb, _ := os.ReadFile(filepath.Join(d, "neigh")); string(nb) != "192.168.1.50 dev br0 lladdr 1c:69:7a:aa:bb:cc REACHABLE\n" {
		t.Fatalf("%q", nb)
	}
	if hs, ok := h.helper(); !ok || hs.Version < wakeHelperVersion {
		t.Fatalf("%+v", hs)
	}
}

func TestHomeNetCollections(t *testing.T) {
	_, n, _, call := hnEnv(t)
	check := func(v map[string]any, keys ...string) {
		t.Helper()
		for _, key := range keys {
			if _, ok := v[key].([]any); !ok {
				t.Errorf("%s is %T, want array", key, v[key])
			}
		}
	}
	for _, v := range []map[string]any{
		call("GET", "/api/homenet", nil, 200),
		call("PUT", "/api/homenet/settings", map[string]any{"watchSay": true}, 200),
		call("POST", "/api/homenet/devices/known", nil, 200),
	} {
		check(v, "aways", "hours", "speeds", "devices", "devicesFrom", "cuts")
		check(v["line"].(map[string]any), "to", "recent")
		u := v["ups"].(map[string]any)
		check(u, "day", "names", "clients")
		if u["clientsKnown"] != false {
			t.Error("unknown UPS clients reported as counted")
		}
	}
	n.ups.now = upsLike("OL", 90)
	n.ups.now.Counted = true
	u := call("GET", "/api/homenet", nil, 200)["ups"].(map[string]any)
	check(u, "clients", "names")
	if u["clientsKnown"] != true {
		t.Error("empty UPS client list lost")
	}
}

func TestHomeNetInternetTargets(t *testing.T) {
	_, n, _, _ := hnEnv(t)
	want := []string{"1.1.1.1:443", "9.9.9.9:443"}
	if !slices.Equal(n.line.to, want) || !slices.Equal(n.line.view()["to"].([]string), want) {
		t.Fatal("unexpected internet monitor targets")
	}
	// No network traffic. First verify rotation, then exercise all fallback attempts.
	var probes []string
	n.line.dial = func(_ context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" {
			t.Fatal("unexpected protocol")
		}
		probes = append(probes, address)
		client, peer := net.Pipe()
		peer.Close()
		return client, nil
	}
	for range 2 {
		if _, ok := n.answers(t.Context()); !ok {
			t.Fatal("expected successful probe")
		}
	}
	slices.Sort(probes)
	if !slices.Equal(probes, want) {
		t.Fatal("unexpected rotation")
	}
	attempts := make(chan string, 4)
	n.line.dial = func(_ context.Context, _, address string) (net.Conn, error) {
		attempts <- address
		return nil, errors.New("fixture outage")
	}
	if _, ok := n.answers(t.Context()); ok || len(attempts) != 3 {
		t.Fatal("expected initial failure and both retries")
	}
	for len(attempts) > 0 {
		if !slices.Contains(want, <-attempts) {
			t.Fatal("unexpected retry")
		}
	}
}
