package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGlance(t *testing.T) {
	unraid := fakeUnraid(t)
	defer unraid.Close()
	ph := httptest.NewServer(&fakePihole{sids: map[string]bool{}})
	defer ph.Close()
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.clip = newClipboard(h)
	h.approvals = newApprovals(h)
	mux := http.NewServeMux()
	h.glanceRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	cookie := rec.Header().Get("Set-Cookie")
	ask := func(path, name, value string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set(name, value)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	const all = "/api/glance?parts=server,pihole,torrents,nonsense"
	fresh := func() map[string]any {
		t.Helper()
		mux = http.NewServeMux() // nothing kept from before
		h.glanceRoutes(mux)
		c, out := ask(all, "Cookie", cookie)
		if c != 200 {
			t.Fatalf("HTTP %d", c)
		}
		return out
	}

	// Only a browser's sign-in: not nobody, and not an app's token.
	if c, _ := ask(all, "X-S71", "1"); c != 401 {
		t.Fatalf("without a sign-in: %d", c)
	}
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Pixel", "android")
	if c, _ := ask(all, "Authorization", "Bearer "+tok); c != 401 {
		t.Fatalf("an app's token: %d", c)
	}

	// Nothing set up: each part says so by itself.
	out := fresh()
	part := func(id string) map[string]any { m, _ := out[id].(map[string]any); return m }
	if part("server")["error"] != "connect the hub to Unraid first" || part("pihole")["error"] != "connect the hub to Pi-hole first" || part("torrents")["error"] != "switched off" || out["nonsense"] != nil {
		t.Fatalf("not set up: %v", out)
	}

	h.guard.url, h.guard.key = unraid.URL, "k"
	_ = h.store.Update(func(s *State) error { s.Pihole = PiholeState{URL: ph.URL, Password: "app-pass"}; return nil })
	out = fresh()
	sv, pi := part("server"), part("pihole")
	if sv["level"] != "ok" || sv["cpu"] != 18.2 || sv["mem"] != 41.0 || sv["running"] != 2.0 || sv["containers"] != 3.0 || sv["hot"] != 46.0 || sv["total"] != 96000000000.0*1024 || sv["uptime"].(float64) <= 0 {
		t.Fatalf("server: %v", sv)
	}
	if sv["alerts"] != nil { // this Unraid doesn't answer that question: the rest still comes
		t.Fatalf("alerts: %v", sv)
	}
	if pi["on"] != true || pi["percent"] != 34.5 || pi["queries"] != 7497.0 || pi["timer"] != nil {
		t.Fatalf("pihole: %v", pi)
	}
	b, _ := json.Marshal(out)
	for _, private := range []string{"plex", "Tower", "disk1", ph.URL, unraid.URL, "app-pass"} {
		if strings.Contains(string(b), private) {
			t.Fatalf("%q is in the answer: %s", private, b)
		}
	}

	// Kept for a moment, whatever happens to the server meanwhile; a tap asks again.
	unraid.Close()
	if _, out = ask(all, "Cookie", cookie); part("server")["error"] != nil {
		t.Fatalf("asked again at once: %v", part("server"))
	}
	time.Sleep(1100 * time.Millisecond)
	if _, out = ask(all+"&fresh=1", "Cookie", cookie); part("server")["error"] != "Unraid isn't answering" || part("pihole")["error"] != nil {
		t.Fatalf("fresh: %v", out)
	}
}

// Widgets ask on their own: that keeps no sign-in alive, and doesn't look like you being up.
func TestGlanceIsNotUse(t *testing.T) {
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.clip = newClipboard(h)
	h.approvals = newApprovals(h)
	mux := http.NewServeMux()
	h.glanceRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	r := httptest.NewRequest("GET", "/api/glance?parts=torrents", nil)
	r.Header.Set("Cookie", rec.Header().Get("Set-Cookie"))
	set := func(ago time.Duration) (seen time.Time) {
		h.auth.mu.Lock()
		defer h.auth.mu.Unlock()
		for _, s := range h.auth.sessions {
			if ago > 0 {
				s.Seen = time.Now().Add(-ago)
			}
			seen = s.Seen
		}
		return seen
	}
	before := set(20 * 24 * time.Hour)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 || !set(0).Equal(before) {
		t.Fatalf("HTTP %d, last used moved from %v to %v", w.Code, before, set(0))
	}
	if st := h.store.Get().Approvals; len(st.Days) != 0 {
		t.Fatalf("it learned hours from a widget: %+v", st)
	}
	set(sessionTTL + time.Hour)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("an old sign-in still works: %d", w.Code)
	}
	if h.auth.Session(r) != nil {
		t.Fatal("the old sign-in came back")
	}
}
