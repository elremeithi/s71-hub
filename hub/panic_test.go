package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// panicServer stands in for the Unraid API, Cloudflare and the router.
type panicServer struct {
	mu      sync.Mutex
	calls   []string
	rules   map[string]string // rule id -> expression
	running map[string]bool
	auto    map[string]bool
	vmOn    bool
	extra   [][2]string       // more containers: id, name
	at      map[string]string // where Unraid says a running one answers: id -> 192.168.1.10:8193
}

func (s *panicServer) log(c string) { s.mu.Lock(); s.calls = append(s.calls, c); s.mu.Unlock() }

func (s *panicServer) has(c string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.calls, c)
}

func (s *panicServer) unraid(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Query     string
		Variables map[string]any
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	s.mu.Lock()
	defer s.mu.Unlock()
	id, _ := in.Variables["id"].(string)
	q := in.Query
	switch {
	case strings.Contains(q, "containers"):
		type c struct {
			ID        string   `json:"id"`
			Names     []string `json:"names"`
			State     string   `json:"state"`
			AutoStart bool     `json:"autoStart"`
			At        []string `json:"lanIpPorts"`
		}
		var cs []c
		for _, x := range append([][2]string{{"c:plex", "/plex"}, {"c:npm", "/nginx-proxy-manager"}, {"c:old", "/old"}, {"c:hub", "/S71-Hub"}}, s.extra...) {
			st := "EXITED"
			if s.running[x[0]] {
				st = "RUNNING"
			}
			var at []string
			if s.running[x[0]] && s.at[x[0]] != "" {
				at = []string{s.at[x[0]] + "/tcp"}
			}
			cs = append(cs, c{x[0], []string{x[1]}, st, s.auto[x[0]], at})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"docker": map[string]any{"containers": cs}}})
		return
	case strings.Contains(q, "domains"):
		st := "SHUTOFF"
		if s.vmOn {
			st = "RUNNING"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"vms": map[string]any{"domains": []map[string]string{{"id": "v:ha", "name": "HomeAssistant", "state": st}}}}})
		return
	case strings.Contains(q, "updateAutostartConfiguration"):
		var es []string
		for _, x := range in.Variables["e"].([]any) {
			e := x.(map[string]any)
			s.auto[e["id"].(string)] = e["autoStart"].(bool)
			if e["autoStart"].(bool) {
				es = append(es, e["id"].(string))
			}
		}
		s.calls = append(s.calls, "autostart on: "+strings.Join(es, ","))
	case strings.Contains(q, "docker { stop"):
		s.running[id] = false
		s.calls = append(s.calls, "stop "+id)
	case strings.Contains(q, "docker { start"):
		s.running[id] = true
		s.calls = append(s.calls, "start "+id)
	case strings.Contains(q, "vm { stop"):
		s.vmOn = false
		s.calls = append(s.calls, "vm stop "+id)
	case strings.Contains(q, "vm { start"):
		s.vmOn = true
		s.calls = append(s.calls, "vm start "+id)
	case strings.Contains(q, "createNotification"):
		s.calls = append(s.calls, "notify")
	}
	_, _ = w.Write([]byte(`{"data":{}}`))
}

func (s *panicServer) cloudflare(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	ok := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": v}) }
	p := strings.TrimPrefix(r.URL.Path, "/cf")
	switch {
	case r.Method == "GET" && strings.HasPrefix(p, "/zones") && r.URL.Query().Get("name") != "":
		if r.URL.Query().Get("name") == "example.com" {
			ok([]map[string]string{{"id": "z1", "name": "example.com"}})
		} else {
			ok([]any{})
		}
	case r.Method == "GET" && strings.HasSuffix(p, "/entrypoint"):
		var rules []map[string]string
		for id := range s.rules {
			rules = append(rules, map[string]string{"id": id, "description": panicRuleName + " (managed)"})
		}
		rules = append(rules, map[string]string{"id": "other", "description": "someone else's rule"})
		ok(map[string]any{"id": "rs1", "rules": rules})
	case r.Method == "POST" && p == "/zones/z1/rulesets/rs1/rules":
		var in map[string]any
		_ = json.Unmarshal(b, &in)
		s.rules["r1"] = in["expression"].(string)
		s.calls = append(s.calls, "cf add "+in["expression"].(string)+" "+in["action"].(string))
		ok(nil)
	case r.Method == "DELETE" && p == "/zones/z1/rulesets/rs1/rules/r1":
		delete(s.rules, "r1")
		s.calls = append(s.calls, "cf remove")
		ok(nil)
	default:
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"unexpected ` + r.Method + ` ` + p + `"}]}`))
	}
}

func panicEnv(t *testing.T) (*Hub, *panicServer, http.Handler) {
	t.Helper()
	h := testHub(t)
	h.dialdeck = nil
	for _, d := range h.apps.Defs() {
		d.on.Store(false)
	}
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	s := &panicServer{rules: map[string]string{}, running: map[string]bool{"c:plex": true, "c:npm": true, "c:hub": true}, auto: map[string]bool{"c:plex": true, "c:old": false, "c:npm": true, "c:hub": true}, vmOn: true}
	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", s.unraid)
	mux.HandleFunc("/cf/", s.cloudflare)
	mux.HandleFunc("/router/", func(w http.ResponseWriter, r *http.Request) {
		s.log("router " + strings.TrimPrefix(r.URL.Path, "/router/"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h.guard = &Guard{url: srv.URL + "/graphql", key: "k"}
	h.guard.sendFn = h.guard.notify
	h.guard.gqlFn = func(q string, _ map[string]any) error {
		if strings.Contains(q, "ArrayStop") {
			s.log("array stop")
		}
		return nil
	}
	h.firewall = newFirewall(h.store, t.TempDir())
	h.firewall.cfToken, h.firewall.cfAPI, h.firewall.cfHost = "token", srv.URL+"/cf", "hub.example.com"
	t.Setenv("PANIC_ROUTER_LOCK_URL", srv.URL+"/router/lock")
	t.Setenv("PANIC_ROUTER_UNLOCK_URL", srv.URL+"/router/unlock")
	h.panic = newPanic(h, filepath.Join(h.cfg.ConfigDir, "panic"))
	h.panic.selfID = ""
	app := http.NewServeMux()
	h.panicRoutes(app)
	app.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("the hub")) })
	return h, s, h.panic.Wrap(app)
}

func signedIn(t *testing.T, h *Hub, r *http.Request) {
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	for _, c := range rec.Result().Cookies() {
		r.AddCookie(c)
	}
	r.Header.Set("X-S71", "1")
}

func pcall(srv http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}

func preq(method, from, path, body string) *http.Request {
	r := httptest.NewRequest(method, "http://hub.example.com"+path, strings.NewReader(body))
	r.RemoteAddr = from + ":40000"
	r.Header.Set("Content-Type", "application/json")
	return r
}

// waitLock waits for the background steps of a lock to finish.
func waitLock(p *Panic) { p.mu.Lock(); p.mu.Unlock() }

func TestPanicTenMinutes(t *testing.T) {
	h, s, srv := panicEnv(t)
	var fire func()
	var after time.Duration
	h.panic.after = func(d time.Duration, f func()) *time.Timer { after, fire = d, f; return time.NewTimer(time.Hour) }

	r := preq("POST", "192.168.1.20", "/api/panic", `{"mode":"10m","internet":true,"containers":true,"array":true,"router":true}`)
	signedIn(t, h, r)
	if w := pcall(srv, r); w.Code != 200 {
		t.Fatalf("lock: %d %s", w.Code, w.Body)
	}
	waitLock(h.panic)
	if !h.panic.Locked() || len(h.auth.List()) != 0 {
		t.Fatal("locked, and everyone signed out")
	}
	for _, c := range []string{"notify", "cf add " + panicExpr + " block", "router lock", "autostart on: c:hub", "stop c:plex", "stop c:npm", "vm stop v:ha"} {
		if !s.has(c) {
			t.Errorf("missing %q in %v", c, s.calls)
		}
	}
	if s.has("stop c:hub") || s.has("array stop") {
		t.Fatalf("the hub never stops itself, and a 10-minute lock never stops the array: %v", s.calls)
	}
	if after < 9*time.Minute || after > 10*time.Minute {
		t.Fatalf("unlocks in %s", after)
	}

	// outside: nothing but "locked", whatever the path or the sign-in
	for _, path := range []string{"/", "/api/panic", "/app/shelf/", "/assets/hub.css"} {
		w := pcall(srv, preq("GET", "203.0.113.9", path, ""))
		if w.Code != 503 || !strings.Contains(w.Body.String(), "Server locked") || strings.Contains(w.Body.String(), "Plex") {
			t.Fatalf("outside %s: %d %s", path, w.Code, w.Body)
		}
	}
	cf := preq("GET", "173.245.48.5", "/api/panic", "") // through Cloudflare, claiming a home address
	cf.Header.Set("X-Forwarded-For", "192.168.1.20")
	if w := pcall(srv, cf); w.Code != 503 {
		t.Fatalf("through Cloudflare is not home: %d", w.Code)
	}
	vpn := pcall(srv, preq("GET", "100.100.1.2", "/", ""))
	if vpn.Code != 503 {
		t.Fatal("a VPN address is not home")
	}
	// at home: the unlock page
	if w := pcall(srv, preq("GET", "192.168.1.20", "/", "")); w.Code != 200 || !strings.Contains(w.Body.String(), "Unlock") {
		t.Fatalf("home page: %d", w.Code)
	}
	var v map[string]any
	_ = json.Unmarshal(pcall(srv, preq("GET", "192.168.1.20", "/api/panic", "")).Body.Bytes(), &v)
	if v["active"] != true || v["running"].(float64) != 2 || v["vms"].(float64) != 1 || v["report"] == "" {
		t.Fatalf("home view: %v", v)
	}
	if w := pcall(srv, preq("POST", "192.168.1.20", "/api/apps", "{}")); w.Code != 423 {
		t.Fatalf("other calls: %d", w.Code)
	}
	if w := pcall(srv, preq("GET", "192.168.1.20", "/healthz", "")); w.Body.String() != "the hub" {
		t.Fatal("the health check still answers")
	}

	// ten minutes later
	fire()
	if h.panic.Locked() {
		t.Fatal("still locked")
	}
	for _, c := range []string{"cf remove", "router unlock", "autostart on: c:plex,c:npm,c:hub", "start c:plex", "start c:npm", "vm start v:ha"} {
		if !s.has(c) {
			t.Errorf("missing %q in %v", c, s.calls)
		}
	}
	if s.has("start c:old") || s.has("start c:hub") {
		t.Fatalf("only what was running starts again: %v", s.calls)
	}
	if w := pcall(srv, preq("GET", "203.0.113.9", "/", "")); w.Body.String() != "the hub" {
		t.Fatal("open again")
	}
}

func TestPanicUntilUnlocked(t *testing.T) {
	h, s, srv := panicEnv(t)
	h.panic.after = func(time.Duration, func()) *time.Timer { t.Fatal("no timer for a lock until unlocked"); return nil }
	r := preq("POST", "203.0.113.9", "/api/panic", `{"mode":"hold","internet":false,"containers":true,"array":true,"router":false}`)
	signedIn(t, h, r)
	if w := pcall(srv, r); w.Code != 200 {
		t.Fatalf("lock: %d %s", w.Code, w.Body)
	}
	waitLock(h.panic)
	if !s.has("array stop") || s.has("cf add "+panicExpr+" block") || s.has("router lock") {
		t.Fatalf("calls: %v", s.calls)
	}

	// the hub restarts (the array came back): still locked
	p2 := newPanic(h, h.panic.dir)
	if !p2.Locked() {
		t.Fatal("a restart must not unlock")
	}

	unlock := func(from, body string) int {
		r := preq("POST", from, "/api/panic/unlock", body)
		r.Header.Set("X-S71", "1")
		return pcall(srv, r).Code
	}
	if c := unlock("203.0.113.9", `{"user":"admin","password":"testpass123"}`); c != 503 {
		t.Fatalf("from outside: %d", c)
	}
	if c := unlock("192.168.1.20", `{"user":"admin","password":"wrong"}`); c != 401 {
		t.Fatalf("wrong password: %d", c)
	}
	if c := unlock("192.168.1.20", `{"user":"admin","password":"testpass123","restore":false}`); c != 200 {
		t.Fatalf("unlock: %d", c)
	}
	if h.panic.Locked() || s.has("start c:plex") || !s.has("autostart on: c:plex,c:npm,c:hub") {
		t.Fatalf("unlocked without starting anything, autostart as it was: %v", s.calls)
	}
	if st := h.store.Get().Panic; st.Active || !strings.Contains(st.EndedHow, "at home") {
		t.Fatalf("state: %+v", st)
	}
	r = preq("GET", "192.168.1.20", "/api/panic", "")
	signedIn(t, h, r)
	var v map[string]any
	_ = json.Unmarshal(pcall(srv, r).Body.Bytes(), &v)
	if reps, _ := v["reports"].([]any); len(reps) != 1 {
		t.Fatalf("the report is kept: %v", v["reports"])
	}
}

func TestPanicNeedsSignIn(t *testing.T) {
	h, _, srv := panicEnv(t)
	if w := pcall(srv, preq("POST", "192.168.1.20", "/api/panic", `{"mode":"hold"}`)); w.Code != 401 {
		t.Fatalf("%d", w.Code)
	}
	if h.panic.Locked() {
		t.Fatal("locked without a sign-in")
	}
}

var panicExpr = `not http.request.uri.path in {"/api/panic/challenge" "/api/panic/remote-unlock"}`

// The hub knows its own container by its Docker id, so it can be renamed; another container that
// is called RaidPilot (the old, separate one) is not the hub.
func TestOwnContainer(t *testing.T) {
	const id = "4f1d2c3b4a5968778695a4b3c2d1e0f0"
	p := &Panic{selfID: id}
	for _, c := range []struct {
		c    PanicContainer
		want bool
	}{
		{PanicContainer{ID: "server:" + id, Name: "RaidPilot"}, true},
		{PanicContainer{ID: "server:0011223344556677", Name: "RaidPilot"}, false},
		{PanicContainer{ID: "server:0011223344556677", Name: "S71-Hub"}, true},
	} {
		if got := p.isSelf(c.c); got != c.want {
			t.Errorf("%+v: own container %v, want %v", c.c, got, c.want)
		}
	}
	if (*Panic)(nil).isSelf(PanicContainer{Name: "plex"}) {
		t.Error("plex is not the hub")
	}
}
