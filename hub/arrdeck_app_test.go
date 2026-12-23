package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ArrDeck runs as an app of its own: it answers only requests the hub vouches for, its page
// works under the hub's /app/arrdeck/, and it sees servers the hub saved (Move in).
func TestArrDeckApp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "servers.json")
	a := newArrDeckAt(path)
	mux := arrDeckMux(a, "s3cret")
	do := func(method, p string, hub bool, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, p, strings.NewReader(body))
		if hub {
			r.Header.Set("X-S71-Hub", "s3cret")
			r.Header.Set("X-S71-Prefix", "/app/arrdeck")
			r.Header.Set("X-S71", "1")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := do("GET", "/api/arrdeck/servers", false, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("without the hub: %d", w.Code)
	}
	if w := do("GET", "/", false, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("page without the hub: %d", w.Code)
	}
	w := do("GET", "/", true, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `window.ArrDeckBase = "/app/arrdeck"`) || !strings.Contains(w.Body.String(), `src="assets/arrdeck.js?v=`) {
		t.Fatalf("page: %d %s", w.Code, w.Body.String())
	}
	for _, f := range []string{"arrdeck.js", "arrdeck-app.js", "arrdeck-import.js", "hub.css", "arrdeck.css"} {
		if w := do("GET", "/assets/"+f, false, ""); w.Code != 200 || w.Body.Len() == 0 {
			t.Fatalf("asset %s: %d", f, w.Code)
		}
	}
	if w := do("GET", "/assets/hub.js", false, ""); w.Code != 404 {
		t.Fatalf("only ArrDeck's files: %d", w.Code)
	}
	if w := do("GET", "/api/arrdeck/servers", true, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"servers":[]`) {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}
	// the hub (Move in) writes the file: the app sees it without a restart
	time.Sleep(20 * time.Millisecond)
	hub := newArrDeckAt(path)
	hub.mu.Lock()
	hub.srv = []ArrServer{{ID: "a1", Name: "Home", Radarr: &ArrConn{URL: "http://127.0.0.1:1", Key: "k"}}}
	_ = hub.saveLocked()
	hub.mu.Unlock()
	if w := do("GET", "/api/arrdeck/servers", true, ""); !strings.Contains(w.Body.String(), `"Home"`) || strings.Contains(w.Body.String(), `"k"`) {
		t.Fatalf("after the hub saved: %s", w.Body.String())
	}
	if w := do("POST", "/api/arrdeck/client-error", true, `{"error":"boom","agent":"Firefox"}`); w.Code != 200 {
		t.Fatalf("client error: %d", w.Code)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if lvl, msg := arrDeckLogLine("2026/12/23 10:00:00 WARN  [arrdeck] GET /x → 404 (1ms)"); lvl != "warn" || msg != "GET /x → 404 (1ms)" {
		t.Fatalf("log line: %q %q", lvl, msg)
	}
	if appVersion("arrdeck") != arrDeckVersion || ownPortSetting("arrdeck") != "8185" {
		t.Fatal("version or port")
	}
}

// MangaHarbor has no status page or key: Test asks for its sources, and the proxy passes calls on.
func TestArrDeckMangaHarbor(t *testing.T) {
	mh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sources":
			_, _ = w.Write([]byte(`{"sources":[{"id":"mangapill","name":"MangaPill"},{"id":"mangaread","name":"MangaRead"}]}`))
		case "/api/library":
			_, _ = w.Write([]byte(`[{"id":"Berserk","title":"Berserk"}]`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mh.Close()
	if r := testMangaHarbor(ArrConn{URL: mh.URL}); r["ok"] != true || r["version"] != "2 sources" {
		t.Fatalf("test: %v", r)
	}
	if r := testMangaHarbor(ArrConn{URL: mh.URL + "/nothing"}); r["ok"] == true {
		t.Fatalf("a wrong address passed: %v", r)
	}
	a := newArrDeckAt(filepath.Join(t.TempDir(), "servers.json"))
	a.srv = []ArrServer{{ID: "s1", Name: "Home", MangaHarbor: &ArrConn{URL: mh.URL}}}
	mux := http.NewServeMux()
	a.routes(mux, func(fn func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { fn(w, r, &Session{}) }
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/arrdeck/s/s1/mangaharbor/api/library", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Berserk") {
		t.Fatalf("proxy: %d %s", rec.Code, rec.Body.String())
	}
}
