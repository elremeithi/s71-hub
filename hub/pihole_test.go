package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// a stand-in for Pi-hole 6's API, as its OpenAPI spec describes it
type fakePihole struct {
	mu     sync.Mutex
	logins int
	sids   map[string]bool
	calls  []string
	bodies []string
}

func (f *fakePihole) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	if r.URL.Path == "/api/auth" && r.Method == "POST" {
		var in struct{ Password string }
		_ = json.Unmarshal(b, &in)
		if in.Password != "app-pass" {
			w.WriteHeader(401)
			io.WriteString(w, `{"session":{"valid":false,"sid":null,"message":"password incorrect"}}`)
			return
		}
		f.logins++
		sid := "sid" + string(rune('0'+f.logins))
		f.sids[sid] = true
		io.WriteString(w, `{"session":{"valid":true,"totp":false,"sid":"`+sid+`","csrf":"x","validity":300}}`)
		return
	}
	if !f.sids[r.Header.Get("X-FTL-SID")] {
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"key":"unauthorized","message":"Unauthorized","hint":null}}`)
		return
	}
	f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI())
	f.bodies = append(f.bodies, string(b))
	switch {
	case strings.Contains(string(b), "twice.example.com"):
		io.WriteString(w, `{"domains":[],"processed":{"success":[],"errors":[{"item":"twice.example.com","error":"UNIQUE constraint failed: domainlist.domain, domainlist.type"}]}}`)
	case r.URL.Path == "/api/info/version":
		io.WriteString(w, `{"version":{"ftl":{"local":{"version":"v6.4"}}}}`)
	case r.URL.Path == "/api/stats/summary":
		io.WriteString(w, `{"queries":{"total":7497,"blocked":3465,"percent_blocked":34.5},"clients":{"active":3,"total":5},"gravity":{"domains_being_blocked":240000,"last_update":1700000000}}`)
	case r.URL.Path == "/api/dns/blocking":
		io.WriteString(w, `{"blocking":"enabled","timer":null}`)
	case strings.HasPrefix(r.URL.Path, "/api/stats/top_"):
		io.WriteString(w, `{"domains":[{"domain":"tracker.example.com","count":12}],"clients":[{"ip":"10.71.0.2","name":"","count":40}]}`)
	case r.URL.Path == "/api/queries":
		io.WriteString(w, `{"queries":[{"id":1,"domain":"tracker.example.com","status":"GRAVITY","client":{"ip":"10.71.0.2"}},{"id":2,"domain":"example.com","status":"FORWARDED","client":{"ip":"10.71.0.2"}}]}`)
	case r.URL.Path == "/api/history":
		io.WriteString(w, `{"history":[{"timestamp":1700000000,"total":40,"cached":10,"blocked":12,"forwarded":18}]}`)
	case strings.HasPrefix(r.URL.Path, "/api/lists/") && r.Method == "GET":
		io.WriteString(w, `{"lists":[{"address":"https://lists.example.com/a.txt","type":"block","comment":"mine","groups":[0,2],"enabled":true}]}`)
	case strings.HasPrefix(r.URL.Path, "/api/info/messages"):
		w.WriteHeader(500)
	case r.URL.Path == "/api/action/gravity":
		io.WriteString(w, "\x1b[1m[i] Neutrino emissions detected...\x1b[0m\n\n[✓] Swapping databases\n")
	case r.Method == "DELETE":
		w.WriteHeader(204)
	default:
		io.WriteString(w, `{"domains":[],"lists":[]}`)
	}
}

func TestPiholeAPI(t *testing.T) {
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.clip = newClipboard(h)
	h.approvals = newApprovals(h)
	f := &fakePihole{sids: map[string]bool{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	mux := http.NewServeMux()
	h.pihole.routes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	cookie := rec.Header().Get("Set-Cookie")
	do := func(method, path, body string, out any) int {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Cookie", cookie)
		r.Header.Set("X-S71", "1")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if out != nil {
			_ = json.Unmarshal(w.Body.Bytes(), out)
		}
		return w.Code
	}

	// Not set up yet: the page says so instead of failing.
	var ov map[string]any
	if do("GET", "/api/pihole", "", &ov) != 200 || ov["summary"] != nil || ov["url"] != "" {
		t.Fatalf("before setup: %v", ov)
	}
	// A wrong app password is refused and not kept.
	if code := do("PUT", "/api/pihole/settings", `{"url":"`+srv.URL+`/admin/","password":"nope"}`, nil); code == 200 {
		t.Fatal("wrong password accepted")
	}
	if h.store.Get().Pihole.URL != "" {
		t.Fatal("kept settings that don't work")
	}
	if code := do("PUT", "/api/pihole/settings", `{"url":"`+srv.URL+`/admin/","password":"app-pass"}`, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	if got := h.store.Get().Pihole.URL; got != srv.URL {
		t.Fatalf("address kept as %q", got)
	}
	if do("GET", "/api/pihole", "", &ov) != 200 || ov["summary"] == nil || ov["blocking"] == nil || ov["passwordSet"] != true {
		t.Fatalf("overview: %v", ov)
	}
	// Leaving the password empty keeps the saved one.
	if code := do("PUT", "/api/pihole/settings", `{"url":"`+srv.URL+`","password":"","dns":"192.0.2.53"}`, nil); code != 200 || h.store.Get().Pihole.Password != "app-pass" {
		t.Fatalf("password kept: %d", code)
	}
	if h.piholeDNS() != "192.0.2.53:53" {
		t.Fatalf("dns: %s", h.piholeDNS())
	}

	// Pi-hole restarted: the session is gone and the hub signs in again.
	f.mu.Lock()
	f.sids = map[string]bool{}
	before := f.logins
	f.mu.Unlock()
	if do("GET", "/api/pihole", "", &ov) != 200 || ov["error"] != nil || f.logins == before {
		t.Fatalf("after a Pi-hole restart: %v", ov)
	}

	// Pausing blocking for 5 minutes sends Pi-hole a timer in seconds.
	if do("POST", "/api/pihole/blocking", `{"on":false,"minutes":5}`, nil) != 200 || !strings.Contains(f.bodies[len(f.bodies)-1], `"timer":300`) {
		t.Fatalf("pause: %v", f.bodies[len(f.bodies)-1])
	}
	var qs struct{ Queries []map[string]any }
	if do("GET", "/api/pihole/queries?blocked=1", "", &qs) != 200 || len(qs.Queries) != 1 || qs.Queries[0]["blocked"] != true {
		t.Fatalf("blocked lookups: %+v", qs)
	}
	// Search asks Pi-hole for matching names and devices and merges the answers.
	n := len(f.calls)
	if do("GET", "/api/pihole/queries?q=example", "", &qs) != 200 || len(qs.Queries) != 2 {
		t.Fatalf("search: %+v", qs)
	}
	got := strings.Join(f.calls[n:], " ")
	if !strings.Contains(got, "domain=%2Aexample%2A") || !strings.Contains(got, "client_name=%2Aexample%2A") {
		t.Fatalf("search calls: %s", got)
	}
	for _, bad := range []string{`{"domain":"not a domain","type":"deny"}`, `{"domain":"example.com","type":"everything"}`, `{"domain":"(","type":"deny","kind":"regex"}`} {
		if do("POST", "/api/pihole/domains", bad, nil) != 400 {
			t.Fatalf("accepted %s", bad)
		}
	}
	if do("POST", "/api/pihole/domains", `{"domain":"Tracker.Example.com","type":"deny"}`, nil) != 200 || f.calls[len(f.calls)-1] != "POST /api/domains/deny/exact" || !strings.Contains(f.bodies[len(f.bodies)-1], `"tracker.example.com"`) {
		t.Fatalf("block: %v %v", f.calls, f.bodies)
	}
	// What's added here is marked, so the page can list it; an address works too.
	for in, want := range map[string]string{
		`{"domain":"https://Login.Example.com/a?b=c","type":"allow","comment":" the  bank "}`: `{"comment":"RaidPilot: the bank","domain":"login.example.com"}`,
		`{"domain":"shop.example.com/","type":"allow"}`:                                       `{"comment":"RaidPilot","domain":"shop.example.com"}`,
	} {
		if do("POST", "/api/pihole/domains", in, nil) != 200 || strings.TrimSpace(f.bodies[len(f.bodies)-1]) != want {
			t.Errorf("%s: %s", in, f.bodies[len(f.bodies)-1])
		}
	}
	if do("POST", "/api/pihole/domains", `{"domain":"twice.example.com","type":"allow"}`, nil) != 409 {
		t.Error("a site that's there already")
	}
	if do("DELETE", "/api/pihole/domains/deny/regex/"+"%5E.%2A%5C.example%5C.com%24", "", nil) != 200 || !strings.HasPrefix(f.calls[len(f.calls)-1], "DELETE /api/domains/deny/regex/%5E.%2A%5C.example%5C.com") {
		t.Fatalf("delete pattern: %v", f.calls[len(f.calls)-1])
	}
	if do("POST", "/api/pihole/lists", `{"address":"javascript:alert(1)"}`, nil) != 400 {
		t.Fatal("accepted a list that isn't a web address")
	}
	list := piholeSuggested[0].URL
	if do("POST", "/api/pihole/lists", `{"address":"`+list+`"}`, nil) != 200 || f.calls[len(f.calls)-1] != "POST /api/lists?type=block" {
		t.Fatalf("add list: %v", f.calls[len(f.calls)-1])
	}
	if do("DELETE", "/api/pihole/lists?address="+strings.ReplaceAll(list, ":", "%3A"), "", nil) != 200 || !strings.Contains(f.calls[len(f.calls)-1], "/api/lists/https:%2F%2Fcdn.jsdelivr.net%2Fgh%2Fhagezi") {
		t.Fatalf("delete list: %v", f.calls[len(f.calls)-1])
	}
	// Turning a list off keeps its comment and groups.
	if do("PUT", "/api/pihole/lists", `{"address":"https://lists.example.com/a.txt","enabled":false}`, nil) != 200 ||
		f.calls[len(f.calls)-1] != "PUT /api/lists/https:%2F%2Flists.example.com%2Fa.txt?type=block" ||
		!strings.Contains(f.bodies[len(f.bodies)-1], `"groups":[0,2]`) || !strings.Contains(f.bodies[len(f.bodies)-1], `"enabled":false`) || !strings.Contains(f.bodies[len(f.bodies)-1], `"comment":"mine"`) {
		t.Fatalf("list off: %v %v", f.calls[len(f.calls)-1], f.bodies[len(f.bodies)-1])
	}
	// Insights: one part failing (messages) doesn't stop the rest.
	var in map[string]any
	if do("GET", "/api/pihole/insights", "", &in) != 200 || in["history"] == nil || in["upstreams"] == nil || in["summary"] == nil || in["messages"] != nil {
		t.Fatalf("insights: %v", in)
	}
	// Live: only the lookups newer than the one the page last saw.
	var lv struct {
		Queries []map[string]any
		Newest  int64
	}
	if do("GET", "/api/pihole/live?after=1", "", &lv) != 200 || lv.Newest != 2 || len(lv.Queries) != 1 || lv.Queries[0]["domain"] != "example.com" || lv.Queries[0]["blocked"] != false {
		t.Fatalf("live: %+v", lv)
	}
	var g struct{ Lines []string }
	if do("POST", "/api/pihole/gravity", "", &g) != 200 || len(g.Lines) != 2 || g.Lines[0] != "[i] Neutrino emissions detected..." {
		t.Fatalf("gravity: %q", g.Lines)
	}

	// Switched off: the page's calls stop.
	if err := h.setService("pihole", false); err != nil {
		t.Fatal(err)
	}
	if do("GET", "/api/pihole", "", nil) != 404 {
		t.Fatal("still answering while switched off")
	}
}

func TestPiholeSuggestedLists(t *testing.T) {
	seen := map[string]bool{}
	groups := map[string]bool{"basics": true, "makers": true, "services": true, "bypass": true}
	for _, x := range piholeSuggested {
		if !strings.HasPrefix(x.URL, "https://") || seen[x.URL] || !groups[x.Group] || x.Name == "" || x.Note == "" {
			t.Errorf("bad suggested list %+v", x)
		}
		seen[x.URL] = true
	}
}
