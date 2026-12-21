package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testGeoCSV = `1.0.0.0,1.0.0.255,AU
5.0.0.0,5.255.255.255,RU
8.8.8.0,8.8.8.255,US
94.200.0.0,94.207.255.255,AE
2001:4860::,2001:4860:ffff:ffff:ffff:ffff:ffff:ffff,US
2a00:1450::,2a00:1450:ffff:ffff:ffff:ffff:ffff:ffff,IE
`

func testFirewall(t *testing.T) (*Firewall, *Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := openStore(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFirewall(st, filepath.Join(dir, "geoip"))
	db, err := parseGeoCSV(strings.NewReader(testGeoCSV))
	if err != nil {
		t.Fatal(err)
	}
	f.db = db
	return f, st
}

func req(remote string, hdr ...string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = remote
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Add(hdr[i], hdr[i+1])
	}
	return r
}

func TestGeoLookup(t *testing.T) {
	f, _ := testFirewall(t)
	for ip, want := range map[string]string{"1.0.0.9": "AU", "5.1.2.3": "RU", "94.203.1.1": "AE", "8.8.4.4": "", "2a00:1450::1": "IE", "::ffff:8.8.8.8": "US"} {
		if got := f.db.Lookup(mustAddr(ip)); got != want {
			t.Errorf("%s: got %q want %q", ip, got, want)
		}
	}
}

func TestFirewallModes(t *testing.T) {
	f, _ := testFirewall(t)
	h := f.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	code := func(r *http.Request) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	ru, ae, lan := req("5.1.2.3:1234"), req("94.200.1.1:1"), req("192.168.1.20:5")

	f.apply(FirewallState{Mode: "block", Countries: []string{"ru"}})
	if code(ru) != 403 || code(ae) != 200 || code(lan) != 200 {
		t.Fatal("block mode")
	}
	f.apply(FirewallState{Mode: "allow", Countries: []string{"AE"}})
	if code(ru) != 403 || code(ae) != 200 || code(lan) != 200 {
		t.Fatal("allow mode")
	}
	if code(req("9.9.9.9:1")) != 403 {
		t.Fatal("unknown country must be blocked in allow mode")
	}
	f.apply(FirewallState{Mode: "allow", Countries: []string{"AE"}, AllowIPs: []string{"5.1.2.0/24"}})
	if code(ru) != 200 {
		t.Fatal("always-allowed address")
	}
	vs, blocked := f.recent(10)
	if len(vs) == 0 || blocked["RU"] == 0 {
		t.Fatalf("visitors not recorded: %+v %+v", vs, blocked)
	}
	f.apply(FirewallState{Mode: "off"})
	if code(ru) != 200 {
		t.Fatal("off")
	}
}

func TestFirewallProxyChain(t *testing.T) {
	f, _ := testFirewall(t)
	f.apply(FirewallState{Mode: "block", Countries: []string{"RU"}})
	cases := []struct {
		name string
		r    *http.Request
		ip   string
		ok   bool
	}{
		// A visitor in Russia sending a fake X-Forwarded-For straight to the hub.
		{"spoof direct", req("5.1.2.3:1", "X-Forwarded-For", "94.200.1.1"), "5.1.2.3", false},
		// Through a LAN proxy that appends: the leftmost entry is the visitor's own lie.
		{"spoof via proxy", req("192.168.1.2:1", "X-Forwarded-For", "94.200.1.1, 5.1.2.3"), "5.1.2.3", false},
		{"via proxy", req("192.168.1.2:1", "X-Forwarded-For", "94.200.1.1"), "94.200.1.1", true},
		// Cloudflare → proxy → hub: Cloudflare's country header is trusted.
		{"cloudflare", req("192.168.1.2:1", "X-Forwarded-For", "8.8.8.8, 162.158.1.1", "CF-IPCountry", "RU"), "8.8.8.8", false},
		// The same header from someone who did not come through Cloudflare is ignored.
		{"fake cf header", req("8.8.8.8:1", "CF-IPCountry", "RU"), "8.8.8.8", true},
		{"lan", req("10.0.0.5:1"), "10.0.0.5", true},
	}
	for _, c := range cases {
		f.mu.RLock()
		rule := f.rule
		f.mu.RUnlock()
		v := f.decide(c.r, rule)
		if v.IP != c.ip || v.Allowed != c.ok {
			t.Errorf("%s: got %+v", c.name, v)
		}
	}
}

func TestFirewallLockoutProtection(t *testing.T) {
	f, st := testFirewall(t)
	h := &Hub{cfg: &Config{User: "admin"}, store: st, firewall: f}
	mux := http.NewServeMux()
	// Stand-in for h.api: the tests here are about the rule, not sign-in.
	h.firewallRoutesForTest(mux)
	put := func(body string) int {
		r := httptest.NewRequest("PUT", "/api/firewall", strings.NewReader(body))
		r.RemoteAddr = "5.1.2.3:1"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if c := put(`{"mode":"block","countries":["RU"]}`); c != 409 {
		t.Fatalf("blocking yourself: %d", c)
	}
	if c := put(`{"mode":"allow","countries":[]}`); c != 400 {
		t.Fatalf("allow nothing: %d", c)
	}
	if c := put(`{"mode":"block","countries":["CN"]}`); c != 200 {
		t.Fatalf("valid: %d", c)
	}
	if got := st.Get().Firewall; got.Mode != "block" || got.Countries[0] != "CN" {
		t.Fatalf("not saved: %+v", got)
	}
}

func TestFirewallDownload(t *testing.T) {
	f, _ := testFirewall(t)
	f.db = nil
	f.minRows = 3
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "2026-12") {
			http.NotFound(w, r) // this month's file not out yet
			return
		}
		_, _ = io.WriteString(w, testGeoCSV)
	}))
	defer srv.Close()
	f.monthURLs = func(t time.Time) []string {
		return []string{srv.URL + "/dbip-country-lite-2026-12.csv.gz", srv.URL + "/dbip-country-lite-2026-11.csv.gz"}
	}
	f.now = func() time.Time { return time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) }
	if err := f.UpdateDB(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.info.Month != "2026-11" || f.info.Ranges != 6 {
		t.Fatalf("%+v", f.info)
	}
	// A restart loads it from disk.
	g := newFirewall(f.store, f.dir)
	if !g.hasDB() || g.db.Lookup(mustAddr("5.5.5.5")) != "RU" {
		t.Fatal("not reloaded")
	}
}

func TestCloudflareEdgeRule(t *testing.T) {
	f, st := testFirewall(t)
	var mu sync.Mutex
	var calls []string
	var rules []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"success":false,"errors":[{"message":"bad token"}]}`)
			return
		}
		ok := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": v}) }
		switch {
		case r.URL.Path == "/zones" && r.URL.Query().Get("name") == "example.com":
			ok([]map[string]string{{"id": "z1", "name": "example.com"}})
		case r.URL.Path == "/zones":
			ok([]any{})
		case strings.HasSuffix(r.URL.Path, "/entrypoint"):
			ok(map[string]any{"id": "rs1", "rules": append([]map[string]any{{"id": "other", "description": "my own rule", "expression": "true", "action": "block", "enabled": true}}, rules...)})
		case r.Method == "POST" && r.URL.Path == "/zones/z1/rulesets/rs1/rules":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			in["id"] = "mine"
			rules = append(rules, in)
			ok(nil)
		case r.Method == "PATCH" && r.URL.Path == "/zones/z1/rulesets/rs1/rules/mine":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			in["id"] = "mine"
			rules[0] = in
			ok(nil)
		case r.Method == "DELETE" && r.URL.Path == "/zones/z1/rulesets/rs1/rules/mine":
			rules = nil
			ok(nil)
		default:
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"success":false}`)
		}
	}))
	defer srv.Close()
	f.cfAPI, f.cfToken, f.cfHost = srv.URL, "tok", "hub.example.com"

	set := func(s FirewallState) {
		_ = st.Update(func(x *State) error { x.Firewall = s; return nil })
		f.apply(s)
		f.SyncEdge(context.Background())
	}
	set(FirewallState{Mode: "block", Countries: []string{"CN", "RU"}, Cloudflare: true})
	if f.edge.State != "ok" || len(rules) != 1 || rules[0]["expression"] != `(http.host eq "hub.example.com" and ip.src.country in {"CN" "RU"})` {
		t.Fatalf("add: %+v %+v", f.edge, rules)
	}
	set(FirewallState{Mode: "allow", Countries: []string{"AE"}, AllowIPs: []string{"203.0.113.7"}, Cloudflare: true})
	if len(rules) != 1 || rules[0]["expression"] != `(http.host eq "hub.example.com" and not ip.src.country in {"AE"} and not ip.src in {203.0.113.7})` {
		t.Fatalf("update: %+v", rules)
	}
	set(FirewallState{Mode: "allow", Countries: []string{"AE"}, Cloudflare: false})
	if len(rules) != 0 || f.edge.State != "off" {
		t.Fatalf("remove: %+v %+v", f.edge, rules)
	}
	for _, c := range calls {
		if strings.Contains(c, "/other") {
			t.Fatal("touched a rule it does not own")
		}
	}
	f.cfToken = "wrong"
	set(FirewallState{Mode: "block", Countries: []string{"CN"}, Cloudflare: true})
	if f.edge.State != "error" || !strings.Contains(f.edge.Info, "Zone WAF") {
		t.Fatalf("bad token: %+v", f.edge)
	}
}

func mustAddr(s string) netip.Addr { return netip.MustParseAddr(s) }

func (h *Hub) firewallRoutesForTest(mux *http.ServeMux) {
	h.registerFirewall(mux, func(fn func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { fn(w, r, &Session{}) }
	})
}
