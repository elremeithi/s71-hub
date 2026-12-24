package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// syncServerEnv is a hub with its routes, whose apps are stand-ins that only sleep.
func syncServerEnv(t *testing.T) (*Hub, http.Handler) {
	t.Helper()
	t.Setenv("SYNCSERVER_PORT", "")
	t.Setenv("SYNCKING_ADDRESS", "")
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.apps.Extra = h.appEnv
	for _, id := range []string{syncServer, "syncking"} {
		d := h.apps.Get(id).def
		d.Cmd, d.Dir, d.Config = []string{"sleep", "60"}, "/", ""
		t.Cleanup(func() { h.apps.Stop(id) })
	}
	mux := http.NewServeMux()
	h.syncServer.routes(mux)
	h.serviceRoutes(mux)
	mux.HandleFunc("/app/{id}/", h.appProxy)
	return h, mux
}

func (s *SyncServer) wait() { s.mu.Lock(); s.mu.Unlock() } // for Apply in the background

func TestSyncServerOffUntilSwitchedOn(t *testing.T) {
	h, srv := syncServerEnv(t)
	p := h.apps.Get(syncServer)
	has := func(env map[string]string, k string) bool { _, ok := env[k]; return ok }
	if p.def.On() || h.store.Get().SyncServer.Key != "" || has(h.appEnv("syncking"), "SYNCKING_SERVER") {
		t.Fatal("it should be off, without a key, and unknown to Syncking")
	}
	if slices.ContainsFunc(h.menu(), func(m MenuItem) bool { return m.ID == syncServer }) {
		t.Fatal("it has no page of its own, so it doesn't belong in the menu")
	}
	for _, part := range (&Backups{h: h}).parts() {
		if part.ID == syncServer || part.Dir == "" {
			t.Fatalf("backup part without a folder: %+v", part)
		}
	}
	r := preq("GET", "192.168.1.20", "/app/syncserver/", "")
	signedIn(t, h, r)
	if w := pcall(srv, r); w.Code != 404 {
		t.Fatalf("its status port must not be reachable through the hub: %d", w.Code)
	}

	if err := h.syncServer.Switch(true); err != nil {
		t.Fatal(err)
	}
	h.syncServer.Apply()
	st := h.store.Get().SyncServer
	if !p.def.On() || len(st.Key) != 32 {
		t.Fatalf("on, with a key: %v %q", p.def.On(), st.Key)
	}
	if env := h.appEnv(syncServer); env["SYNCKING_SERVER_KEY"] != st.Key || env["SYNCKING_SERVER_MBPS"] != "50" || env["SYNCKING_SERVER_OLD_APPS"] != "1" {
		t.Fatalf("server settings: %v", env)
	}
	if has(h.appEnv("syncking"), "SYNCKING_SERVER") {
		t.Fatal("without an address there is nothing to tell Syncking")
	}
	if err := h.store.Update(func(s *State) error { s.SyncServer.Addresses = []string{"sync.example.com:38401"}; return nil }); err != nil {
		t.Fatal(err)
	}
	h.syncServer.Apply()
	env := h.appEnv("syncking")
	if env["SYNCKING_SERVER"] != "http://sync.example.com:38401/key-"+st.Key || env["SYNCKING_SERVER_LOCAL"] != "127.0.0.1:38401" {
		t.Fatalf("Syncking's settings: %v", env)
	}
	// The key is in the environment, not in the command line, which every process can read.
	if strings.Contains(strings.Join(p.def.Cmd, " ")+strings.Join(syncServerDef(func(s string) string { return s }).Cmd, " "), st.Key) {
		t.Fatal("key in the command line")
	}

	// Still on after a restart of the hub, and off for good with ENABLE_SYNCSERVER=false.
	restart := func() *AppDef {
		re := &Hub{cfg: h.cfg, store: h.store}
		re.apps = newSupervisor(h.cfg, h.store.Get().Off...)
		re.syncServer = newSyncServer(re)
		return re.apps.Get(syncServer).def
	}
	if !restart().On() {
		t.Fatal("not kept across restarts")
	}
	t.Setenv("ENABLE_SYNCSERVER", "false")
	if restart().On() {
		t.Fatal("on, though the container settings say off")
	}
	if err := h.setService(syncServer, true); err == nil {
		t.Fatal("turned on a service the container switched off")
	}
	t.Setenv("ENABLE_SYNCSERVER", "true")

	if err := h.syncServer.Switch(false); err != nil {
		t.Fatal(err)
	}
	h.syncServer.Apply()
	if p.def.On() || has(h.appEnv("syncking"), "SYNCKING_SERVER") || h.store.Get().SyncServer.Key != st.Key {
		t.Fatal("off: Syncking no longer uses it, and the key stays for next time")
	}
}

// The address holds the key: only the signed-in browser may see or change it.
func TestSyncServerNotForApps(t *testing.T) {
	h, srv := syncServerEnv(t)
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "PC", "windows")
	calls := []struct{ method, path, body string }{
		{"GET", "/api/syncserver", ""},
		{"PUT", "/api/syncserver", `{"addresses":["evil.example.com"]}`},
		{"POST", "/api/syncserver/key", ""},
		{"PUT", "/api/services/syncserver", `{"on":true}`},
	}
	for _, c := range calls {
		r := preq(c.method, "192.168.1.20", c.path, c.body)
		r.Header.Set("X-S71", "1")
		if w := pcall(srv, r); w.Code != 401 {
			t.Errorf("%s %s without a sign-in: %d", c.method, c.path, w.Code)
		}
		r = preq(c.method, "192.168.1.20", c.path, c.body)
		r.Header.Set("X-S71", "1")
		r.Header.Set("Authorization", "Bearer "+tok)
		if w := pcall(srv, r); w.Code != 403 || strings.Contains(w.Body.String(), "key-") {
			t.Errorf("%s %s with an app token: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	if st := h.store.Get().SyncServer; st.On || st.Key != "" || len(st.Addresses) != 0 {
		t.Fatalf("something was changed: %+v", st)
	}
}

func TestSyncServerSettings(t *testing.T) {
	h, srv := syncServerEnv(t)
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		r := preq(method, "192.168.1.20", path, body)
		signedIn(t, h, r)
		w := pcall(srv, r)
		h.syncServer.wait()
		var v map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, v
	}
	if code, v := call("PUT", "/api/services/syncserver", `{"on":true}`); code != 200 || !strings.Contains(v["note"].(string), "address") {
		t.Fatalf("switched on: %d %v", code, v)
	}
	code, v := call("PUT", "/api/syncserver", `{"addresses":["192.168.1.10"," ","192.168.1.10:38401"],"mbps":20,"oldApps":false}`)
	st := h.store.Get().SyncServer
	if code != 200 || !slices.Equal(st.Addresses, []string{"192.168.1.10:38401"}) || st.mbps() != 20 || !st.NoOldApps {
		t.Fatalf("saved: %d %+v", code, st)
	}
	if a := v["addresses"].([]any)[0].(map[string]any); a["full"] != "http://192.168.1.10:38401/key-"+st.Key {
		t.Fatalf("shown: %v", a)
	}
	if env := h.appEnv(syncServer); env["SYNCKING_SERVER_MBPS"] != "20" || env["SYNCKING_SERVER_OLD_APPS"] != "0" {
		t.Fatalf("server settings: %v", env)
	}
	for _, bad := range []string{`{"addresses":["127.0.0.1"]}`, `{"addresses":["not an address"]}`, `{"mbps":-1}`,
		`{"addresses":["a.example.com","b.example.com","c.example.com","d.example.com"]}`, `{`} {
		if code, _ := call("PUT", "/api/syncserver", bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if now := h.store.Get().SyncServer; !slices.Equal(now.Addresses, st.Addresses) || now.mbps() != 20 {
		t.Fatalf("a refused change was partly saved: %+v", now)
	}
	if code, _ := call("POST", "/api/syncserver/key", ""); code != 200 || h.store.Get().SyncServer.Key == st.Key || len(h.store.Get().SyncServer.Key) != 32 {
		t.Fatalf("new key: %d", code)
	}
}

// The page shows what the server says, with the names the hub's Syncking has for the devices.
func TestSyncServerStatus(t *testing.T) {
	h, _ := syncServerEnv(t)
	serve := func(id string, answer map[string]string) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if a, ok := answer[r.URL.Path]; ok && r.Header.Get("X-S71-Hub") == h.cfg.Secret {
				_, _ = w.Write([]byte(a))
				return
			}
			http.NotFound(w, r)
		}))
		t.Cleanup(s.Close)
		h.apps.Get(id).def.Port = s.Listener.Addr().(*net.TCPAddr).Port
	}
	h.cfg.Secret = "s3cret"
	serve(syncServer, map[string]string{"/": `{"started":"2026-01-02T03:04:05Z","relaying":1,"relayed":3,"bytes":2048,"refused":7,"devices":[
		{"device":"PHONEPHONE","online":false,"old":true,"ip":"203.0.113.9","via":"sync.example.com:38401","seen":"2026-01-02T03:05:00Z"},
		{"device":"HUBHUBHUB","online":true,"ip":"127.0.0.1","via":"sync.example.com:38401","seen":"2026-01-02T04:05:00Z"},
		{"device":"UNKNOWNUNKNOWN","online":true,"ip":"203.0.113.10","seen":"2026-01-02T03:05:00Z"}]}`})
	serve("syncking", map[string]string{"/api/status": `{"device":"HUBHUBHUB","deviceName":"Server"}`, "/api/peers": `[]`,
		"/api/identity": `{"devices":[{"device":"PHONEPHONE","name":"Phone"}]}`})
	if err := h.store.Update(func(s *State) error {
		s.SyncServer = SyncServerState{On: true, Key: newSyncKey(), Addresses: []string{"192.168.1.10:38401"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p := h.apps.Get(syncServer)
	p.def.on.Store(true)
	p.state = "running"

	b, _ := json.Marshal(h.syncServer.view(preq("GET", "192.168.1.20", "/api/syncserver", "")))
	var v struct {
		Live struct {
			Bytes, Refused, Relaying int
			Devices                  []syncDevice
		}
		Error string
	}
	if err := json.Unmarshal(b, &v); err != nil || v.Error != "" {
		t.Fatalf("%v %s", err, b)
	}
	names := []string{}
	for _, d := range v.Live.Devices {
		names = append(names, d.Name)
	}
	if v.Live.Bytes != 2048 || v.Live.Refused != 7 || !slices.Equal(names, []string{"Device UNKNOWNU", "Server", "Phone"}) || !v.Live.Devices[1].Hub || !v.Live.Devices[2].Old {
		t.Fatalf("shown: %s", b)
	}
	// Not answering is said, not hidden.
	p.def.Port = 1
	if out := h.syncServer.view(preq("GET", "192.168.1.20", "/api/syncserver", "")); out["error"] == nil || out["live"] != nil {
		t.Fatalf("no answer from the server: %v", out)
	}
}

func TestSyncAddress(t *testing.T) {
	t.Setenv("SYNCSERVER_PORT", "")
	for in, want := range map[string]string{
		"sync.example.com":                   "sync.example.com:38401",
		" Sync.Example.com. ":                "sync.example.com:38401",
		"192.168.1.10:40000":                 "192.168.1.10:40000",
		"http://sync.example.com:38401/key-": "sync.example.com:38401",
		"2001:db8::1":                        "[2001:db8::1]:38401",
		"[2001:db8::1]:40000":                "[2001:db8::1]:40000",
		"tower":                              "tower:38401",
		"localhost":                          "",
		"127.0.0.1":                          "",
		"0.0.0.0":                            "",
		"a.example.com:99999":                "",
		"a b":                                "",
		"a.example.com,b.example.com":        "",
		"":                                   "",
	} {
		if got, err := syncAddress(in, false); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	if got, _ := syncAddress("192.168.1.10:8080", true); got != "192.168.1.10:38401" {
		t.Errorf("the port of a page isn't the server's: %q", got)
	}
}

func TestSyncNameWarning(t *testing.T) {
	ip := func(s string) []netip.Addr { return []netip.Addr{netip.MustParseAddr(s)} }
	if w := syncNameWarning(ip("104.16.1.1"), nil); !strings.Contains(w, "DNS only") {
		t.Errorf("a name behind Cloudflare: %q", w)
	}
	if w := syncNameWarning(ip("203.0.113.9"), nil); w != "" {
		t.Errorf("a name that points home: %q", w)
	}
	if w := syncNameWarning(nil, &net.DNSError{IsNotFound: true}); w == "" {
		t.Error("a name that doesn't exist: no warning")
	}
	if w := syncNameWarning(nil, errors.New("timeout")); w != "" {
		t.Errorf("DNS not answering says nothing about the name: %q", w)
	}
}

// Suggestions are for addresses that reach the server without a proxy in between.
func TestSyncServerSuggests(t *testing.T) {
	h, _ := syncServerEnv(t)
	at := func(host string) []string {
		r := preq("GET", "192.168.1.20", "/api/syncserver", "")
		r.Host = host
		return h.syncServer.suggest(r, nil)
	}
	if got := at("192.168.1.10:8080"); !slices.Equal(got, []string{"192.168.1.10:38401"}) {
		t.Errorf("opened at a home address: %v", got)
	}
	if got := at("hub.example.com"); len(got) != 0 {
		t.Errorf("the hub's public name usually goes through a web proxy: %v", got)
	}
	t.Setenv("SYNCKING_ADDRESS", "192.168.1.10")
	if err := h.syncServer.Switch(true); err != nil {
		t.Fatal(err)
	}
	if got := h.store.Get().SyncServer.Addresses; !slices.Equal(got, []string{"192.168.1.10:38401"}) {
		t.Errorf("SYNCKING_ADDRESS is filled in the first time: %v", got)
	}
}
