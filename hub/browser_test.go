package main

import (
	"encoding/json"
	"fmt"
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

func TestIsolatedLink(t *testing.T) {
	for in, want := range map[string]string{"": "", " https://example.com/a?b#c ": "https://example.com/a?b#c", "example.com": "https://example.com"} {
		if got, err := isolatedLink(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"javascript:alert(1)", "JAVASCRIPT:alert(1)//://", "data:text/html,x", "file:///etc/passwd", "ftp://example.com/", "about:config", "https://", "mailto:a@example.com",
		"https://bank.example.com@example.org/", "https://example.com/\nx", "https://example.com/" + strings.Repeat("a", 8000)} {
		if got, err := isolatedLink(in); err == nil {
			t.Errorf("took %q as %q", in, got)
		}
	}
}

// box is a pretend S71-Browser container, and the Unraid API that starts and stops it.
type box struct {
	mu      sync.Mutex
	running bool
	auto    bool
	open    []string
	mobile  []bool // of the open ones
	page    string // what it answers as the way in
	log     []string
}

func (b *box) took() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := strings.Join(b.log, ", ")
	b.log = nil
	return s
}

func (b *box) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.URL.Path == "/graphql" {
		q, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(q), "containers {"):
			fmt.Fprintf(w, `{"data":{"docker":{"containers":[{"id":"c:b","names":["/S71-Browser"],"state":"%s","autoStart":%v}]}}}`, map[bool]string{true: "RUNNING", false: "EXITED"}[b.running], b.auto)
			return
		case strings.Contains(string(q), "utostart"), strings.Contains(string(q), "utoStart"):
			b.auto = strings.Contains(string(q), `"autoStart":true`)
			b.log = append(b.log, fmt.Sprint("autostart ", b.auto))
		case strings.Contains(string(q), "start(id"):
			b.running = true
			b.log = append(b.log, "start")
		case strings.Contains(string(q), "stop(id"):
			b.running = false
			b.log = append(b.log, "stop")
		}
		io.WriteString(w, `{"data":{"docker":{}}}`)
		return
	}
	switch {
	case !b.running:
		w.WriteHeader(http.StatusBadGateway)
	case r.URL.Path == "/healthz":
		io.WriteString(w, "ok")
	case r.URL.Path == "/api/version":
		io.WriteString(w, `{"app":"browser","version":"140.1"}`)
	case r.Header.Get("Authorization") != "Bearer sample-password-1":
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"error":"wrong password"}`)
	case r.Method == "GET":
		list := []map[string]any{}
		for i, u := range b.open {
			list = append(list, map[string]any{"id": fmt.Sprint("s", i), "site": u, "mobile": b.mobile[i]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sessions": list, "max": 2, "idle": 30})
	case r.Method == "DELETE":
		b.log = append(b.log, "close "+r.URL.Path)
		b.open, b.mobile = nil, nil
		io.WriteString(w, `{"ok":true}`)
	case len(b.open) == 2 && r.URL.Path == "/api/sessions":
		w.WriteHeader(http.StatusConflict)
		io.WriteString(w, `{"error":"no more isolated browsers fit: close one first","full":true}`)
	default:
		var in struct {
			URL    string
			Mobile bool
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if r.URL.Path == "/api/sessions" {
			b.open, b.mobile = append(b.open, in.URL), append(b.mobile, in.Mobile)
			b.log = append(b.log, "open "+in.URL+map[bool]string{true: "(phone)"}[in.Mobile])
		} else {
			b.log = append(b.log, "back to "+r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "s0", "page": b.page})
	}
}

func browserEnv(t *testing.T) (*Hub, *box, func(method, path, body string) (int, map[string]any)) {
	t.Helper()
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.approvals = newApprovals(h)
	h.browser.poll = time.Millisecond
	b := &box{page: "/enter?t=" + strings.Repeat("ab", 24)}
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	h.guard = &Guard{url: srv.URL + "/graphql", key: "k"}
	mux := http.NewServeMux()
	h.browser.routes(mux)
	h.serviceRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	cookie := rec.Header().Get("Set-Cookie")
	do := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Cookie", cookie)
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		m := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	if err := h.store.Update(func(st *State) error {
		st.Browser = BrowserState{On: true, URL: srv.URL, Public: "https://browse.example.com", Key: "sample-password-1"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return h, b, do
}

func inMenu(h *Hub) bool {
	return slices.ContainsFunc(h.menu(), func(m MenuItem) bool { return m.ID == isolatedBrowser })
}

func TestBrowserIsOffByDefault(t *testing.T) {
	h, b, do := browserEnv(t)
	_ = h.store.Update(func(st *State) error { st.Browser = BrowserState{}; return nil })
	for _, c := range [][2]string{{"GET", "/api/browser"}, {"POST", "/api/browser/open"}, {"POST", "/api/browser/show"}, {"PUT", "/api/browser/settings"}, {"DELETE", "/api/browser/sessions/s0"}} {
		if code, _ := do(c[0], c[1], `{}`); code != 404 {
			t.Errorf("%v: %d while off", c, code)
		}
	}
	if inMenu(h) || b.took() != "" {
		t.Error("it shows, or did something, while off")
	}
	if code, m := do("PUT", "/api/services/browser", `{"on":true}`); code != 200 || !inMenu(h) || !strings.Contains(fmt.Sprint(m["note"]), "set it up") {
		t.Error(code, m)
	}
	t.Setenv("ENABLE_BROWSER", "false")
	if inMenu(h) || h.browser.Enabled() {
		t.Error("the container setting doesn't switch it off")
	}
	if code, _ := do("PUT", "/api/services/browser", `{"on":true}`); code != 409 {
		t.Error(code)
	}
}

func TestBrowserStartsAndStops(t *testing.T) {
	h, b, do := browserEnv(t)
	b.auto = true // as Unraid sets a new container
	code, m := do("POST", "/api/browser/open", `{"url":"https://example.com/x"}`)
	if want := "https://browse.example.com" + b.page; code != 200 || m["open"] != want {
		t.Fatal(code, m)
	}
	if s := b.took(); s != "autostart false, start, open https://example.com/x" {
		t.Error(s)
	}
	if code, _ = do("POST", "/api/browser/open", `{"url":""}`); code != 200 || b.took() != "open " {
		t.Error("an empty page:", code)
	}
	if code, m = do("POST", "/api/browser/open", `{"url":"example.org"}`); code != 409 || m["full"] != true {
		t.Error(code, m)
	}
	// Open sessions keep it running, however long ago they were opened.
	old := func() { h.browser.mu.Lock(); h.browser.used = time.Now().Add(-time.Hour); h.browser.mu.Unlock() }
	old()
	h.browser.stopUnused(t.Context())
	if s := b.took(); s != "" {
		t.Error("stopped while in use:", s)
	}
	if code, m = do("GET", "/api/browser", ""); code != 200 || m["up"] != true || m["version"] != "140.1" || len(m["sessions"].([]any)) != 2 || m["key"] != nil || strings.Contains(fmt.Sprint(m), "sample-password") {
		t.Error(code, m)
	}
	do("DELETE", "/api/browser/sessions/s0", "")
	b.took()
	h.browser.stopUnused(t.Context()) // only just closed
	if s := b.took(); s != "" {
		t.Error("too early:", s)
	}
	old()
	h.browser.stopUnused(t.Context())
	if s := b.took(); s != "stop" {
		t.Error(s)
	}
	h.browser.stopUnused(t.Context())
	if s := b.took(); s != "" {
		t.Error("again:", s)
	}
	// Kept running: the hub doesn't stop it.
	if code, m = do("PUT", "/api/browser/settings", `{"url":"`+h.store.Get().Browser.URL+`","always":true}`); code != 200 || b.took() != "autostart true, start" {
		t.Error(code, m)
	}
	old()
	h.browser.stopUnused(t.Context())
	if s := b.took(); s != "" {
		t.Error(s)
	}
	// Off means off, also after a restart of the server.
	if code, _ = do("PUT", "/api/services/browser", `{"on":false}`); code != 200 || b.took() != "autostart false, stop" {
		t.Error(code)
	}
}

// The menu goes back to the browser that's open, or starts a clean one: of the kind that fits the screen.
func TestBrowserShow(t *testing.T) {
	h, b, do := browserEnv(t)
	want := "https://browse.example.com" + b.page
	for i, c := range [][2]string{
		{"false", "start, open "}, // nothing open, and the container stopped
		{"false", "back to /api/sessions/s0/enter"},
		{"true", "open (phone)"},
		{"true", "back to /api/sessions/s1/enter"},
		{"false", "back to /api/sessions/s0/enter"},
	} {
		code, m := do("POST", "/api/browser/show", `{"mobile":`+c[0]+`}`)
		if s := b.took(); code != 200 || m["open"] != want || s != c[1] {
			t.Errorf("%d: %d %v %q", i, code, m, s)
		}
	}
	// No more fit, and none is of this kind: the last one rather than none.
	b.mu.Lock()
	b.mobile = []bool{false, false}
	b.mu.Unlock()
	if code, m := do("POST", "/api/browser/show", `{"mobile":true}`); code != 200 || m["open"] != want || b.took() != "back to /api/sessions/s1/enter" {
		t.Error(code, m)
	}
	_ = h.store.Update(func(st *State) error { st.Browser.Key = ""; return nil })
	if code, m := do("POST", "/api/browser/show", `{}`); code != 409 || m["setup"] != true || b.took() != "" {
		t.Error(code, m)
	}
}

func TestBrowserSecurity(t *testing.T) {
	h, b, do := browserEnv(t)
	b.running = true
	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "https://a@example.org/"} {
		if code, _ := do("POST", "/api/browser/open", `{"url":"`+bad+`"}`); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	// What it answers doesn't decide where the person's browser goes.
	for _, page := range []string{"//example.org/", ".example.org/", "@example.org/", "javascript:alert(1)", "/enter?t=x&next=//example.org", "/s/x/", ""} {
		b.mu.Lock()
		b.page, b.open, b.mobile = page, nil, nil
		b.mu.Unlock()
		if code, m := do("POST", "/api/browser/open", `{"url":"https://example.com"}`); code == 200 {
			t.Errorf("sent to %v", m["open"])
		}
	}
	b.took()

	// Without the header another site can't send, and with an app's token: nothing.
	mux := http.NewServeMux()
	h.browser.routes(mux)
	h.serviceRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/", nil), "PC", "windows")
	for _, c := range [][2]string{{"POST", "/api/browser/open"}, {"POST", "/api/browser/show"}, {"PUT", "/api/browser/settings"}, {"DELETE", "/api/browser/sessions/s0"}, {"POST", "/api/browser/sessions/s0/enter"}, {"GET", "/api/browser"}, {"PUT", "/api/services/browser"}} {
		for who, head := range map[string][]string{"nobody": {"X-S71", "1"}, "another site": {"Cookie", rec.Header().Get("Set-Cookie")}, "an app": {"Authorization", "Bearer " + tok, "X-S71", "1"}} {
			if who == "another site" && c[0] == "GET" {
				continue // it can't read the answer
			}
			r := httptest.NewRequest(c[0], c[1], strings.NewReader(`{"url":"https://example.com/","on":false}`))
			for i := 0; i < len(head); i += 2 {
				r.Header.Set(head[i], head[i+1])
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != 401 && w.Code != 403 {
				t.Errorf("%s, %v: %d", who, c, w.Code)
			}
		}
	}
	if s := b.took(); s != "" || !h.browser.Enabled() {
		t.Error("did", s)
	}

	// The password isn't sent to a new address by itself.
	seen := make(chan string, 9)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen <- r.Header.Get("Authorization") }))
	defer other.Close()
	if code, m := do("PUT", "/api/browser/settings", `{"url":"`+other.URL+`"}`); code != 200 || h.store.Get().Browser.Key != "" {
		t.Error(code, m)
	}
	do("GET", "/api/browser", "")
	do("POST", "/api/browser/open", `{"url":""}`)
	for len(seen) > 0 {
		if a := <-seen; a != "" {
			t.Error("sent", a)
		}
	}
	if code, m := do("PUT", "/api/browser/settings", `{"url":"`+other.URL+`","key":"wrong"}`); code != 200 || h.store.Get().Browser.Key != "wrong" {
		t.Error(code, m)
	}
}
