package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"s71gate"
)

const testPass = "sample-password-1"

// world is the page with a pretend supervisor and pretend screens behind it.
type world struct {
	*testing.T
	v   *web
	srv *httptest.Server
	mu  sync.Mutex
	all []session
	log []string
	now time.Time
}

func newWorld(t *testing.T) *world {
	t.Helper()
	g, err := gate.New(app, testPass, []byte("0123456789abcdef0123456789abcdef"), []string{"https://hub.example.com"}, "140.1")
	if err != nil {
		t.Fatal(err)
	}
	w := &world{T: t, now: time.Now()}
	dir := t.TempDir()
	client := fstest.MapFS{"index.html": {Data: []byte("<script>start()</script>")}, "js/Client.js": {Data: []byte("client")}}
	n := 0
	w.v, err = newWeb(g, func(q request) (answer, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		a := answer{}
		switch q.Op {
		case "open":
			w.log = append(w.log, "open "+q.URL)
			if len(w.all) == 2 {
				return answer{Error: errFull.Error(), Full: true}, nil
			}
			n++
			a.ID = strings.Repeat(strconv.Itoa(n), 24)
			w.all = append(w.all, session{ID: a.ID, Slot: n, Ready: true, Mobile: q.Mobile, Created: w.now})
		case "close":
			w.log = append(w.log, "close "+q.ID)
			for i, s := range w.all {
				if s.ID == q.ID {
					w.all = append(w.all[:i:i], w.all[i+1:]...)
					break
				}
			}
		}
		a.Sessions = append([]session{}, w.all...)
		return a, nil
	}, func(slot int) string { return filepath.Join(dir, strconv.Itoa(slot)) }, client, 30*time.Minute, 2)
	if err != nil {
		t.Fatal(err)
	}
	w.v.now = func() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.now }
	w.srv = httptest.NewServer(g)
	t.Cleanup(w.srv.Close)
	return w
}

func (w *world) later(d time.Duration) { w.mu.Lock(); w.now = w.now.Add(d); w.mu.Unlock() }

func (w *world) took() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := strings.Join(w.log, ", ")
	w.log = nil
	return s
}

func (w *world) do(method, path, body string, head ...string) (*http.Response, map[string]any) {
	w.Helper()
	r, _ := http.NewRequest(method, w.srv.URL+path, strings.NewReader(body))
	for i := 0; i < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		w.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusSwitchingProtocols {
		return res, nil // a connection, without an end to read to
	}
	b, _ := io.ReadAll(res.Body)
	m := map[string]any{}
	_ = json.Unmarshal(b, &m)
	m["body"] = string(b)
	return res, m
}

// open is the hub's way in: with the password, then the ticket in the person's own browser.
func (w *world) open(link string) (id, cookie string) {
	w.Helper()
	res, m := w.do("POST", "/api/sessions", `{"url":"`+link+`"}`, "Authorization", "Bearer "+testPass)
	if res.StatusCode != 200 {
		w.Fatal(res.StatusCode, m)
	}
	res, _ = w.do("GET", m["page"].(string), "")
	id = m["id"].(string)
	if res.StatusCode != 303 || res.Header.Get("Location") != "/s/"+id+"/?signedin" || len(res.Cookies()) != 1 {
		w.Fatal(res.StatusCode, res.Header)
	}
	return id, res.Cookies()[0].Name + "=" + res.Cookies()[0].Value
}

func TestNothingWithoutSignIn(t *testing.T) {
	w := newWorld(t)
	w.open("https://example.com/")
	w.took()
	for _, c := range [][3]string{{"POST", "/api/sessions", `{"url":"https://example.com/"}`}, {"GET", "/api/sessions", ""}, {"DELETE", "/api/sessions/" + strings.Repeat("1", 24), ""},
		{"GET", "/s/" + strings.Repeat("1", 24) + "/", ""}, {"GET", "/pages/session.js", ""}, {"GET", "/x/", ""}, {"GET", "/x//", ""}, {"GET", "/x/" + strings.Repeat("0", 48) + "/", ""}, {"GET", "/enter", ""}, {"GET", "/enter?t=", ""}} {
		res, m := w.do(c[0], c[1], c[2], "X-S71", "1")
		if res.StatusCode/100 == 2 && !strings.Contains(m["body"].(string), `type="password"`) || res.Header.Get("Set-Cookie") != "" {
			t.Errorf("%s %s: %d %.200s", c[0], c[1], res.StatusCode, m["body"])
		}
		for _, h := range []string{"Bearer wrong-password-1", "Bearer ", testPass + "x", "Basic " + testPass} {
			if strings.HasPrefix(c[1], "/api/") && c[0] == "POST" {
				if res, _ := w.do(c[0], c[1], c[2], "Authorization", h); res.StatusCode != 403 {
					t.Errorf("%q: %d", h, res.StatusCode)
				}
			}
		}
	}
	if s := w.took(); s != "" {
		t.Error("did", s)
	}
}

func TestTicketsWorkOnce(t *testing.T) {
	w := newWorld(t)
	_, m := w.do("POST", "/api/sessions", `{"url":""}`, "Authorization", "Bearer "+testPass)
	page := m["page"].(string)
	if res, _ := w.do("POST", page, ""); res.Header.Get("Set-Cookie") != "" {
		t.Error("a POST signs in")
	}
	_, m = w.do("POST", "/api/sessions/"+m["id"].(string)+"/enter", "", "Authorization", "Bearer "+testPass)
	page = m["page"].(string)
	if res, _ := w.do("GET", page, ""); res.Header.Get("Set-Cookie") == "" {
		t.Fatal("doesn't sign in")
	}
	if res, _ := w.do("GET", page, ""); res.Header.Get("Set-Cookie") != "" || res.Header.Get("Location") != "/" {
		t.Error("a second time")
	}
	_, m = w.do("POST", "/api/sessions/"+m["id"].(string)+"/enter", "", "Authorization", "Bearer "+testPass)
	w.later(ticketFor + time.Second)
	if res, _ := w.do("GET", m["page"].(string), ""); res.Header.Get("Set-Cookie") != "" {
		t.Error("too late")
	}
}

// Another site can make the person's browser send requests here with its cookie. None may do anything.
func TestOtherSitesCantDriveIt(t *testing.T) {
	w := newWorld(t)
	id, cookie := w.open("https://example.com/")
	w.took()
	for _, c := range [][2]string{{"POST", "/api/sessions"}, {"DELETE", "/api/sessions/" + id}, {"POST", "/api/sessions/" + id + "/used"}} {
		if res, _ := w.do(c[0], c[1], `{"url":"https://example.org/"}`, "Cookie", cookie, "Content-Type", "text/plain"); res.StatusCode != 403 {
			t.Errorf("%v: %d", c, res.StatusCode)
		}
	}
	// No link opens anything by being followed.
	for _, p := range []string{"/?url=https://example.org/", "/api/sessions?url=https://example.org/", "/s/" + id + "/?url=https://example.org/"} {
		w.do("GET", p, "", "Cookie", cookie)
	}
	if s := w.took(); s != "" {
		t.Error("did", s)
	}
	if res, m := w.do("POST", "/api/sessions", `{"url":"https://example.org/"}`, "Cookie", cookie, "X-S71", "1"); res.StatusCode != 200 || strings.Contains(m["page"].(string), "enter") {
		t.Error(res.StatusCode, m)
	}
	if res, m := w.do("POST", "/api/sessions", `{"url":"https://example.org/"}`, "Cookie", cookie, "X-S71", "1"); res.StatusCode != 409 || m["full"] != true {
		t.Error(res.StatusCode, m)
	}
	w.took()
	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "https://a@example.org/"} {
		if res, _ := w.do("POST", "/api/sessions", `{"url":"`+bad+`"}`, "Cookie", cookie, "X-S71", "1"); res.StatusCode != 400 {
			t.Errorf("%s: %d", bad, res.StatusCode)
		}
	}
	if s := w.took(); s != "" {
		t.Error("did", s)
	}
}

func TestPhoneSession(t *testing.T) {
	w := newWorld(t)
	w.open("https://example.com/")
	_, m := w.do("POST", "/api/sessions", `{"url":"","mobile":true}`, "Authorization", "Bearer "+testPass)
	for id, want := range map[string]bool{strings.Repeat("1", 24): false, m["id"].(string): true} {
		if _, s := w.do("GET", "/api/sessions/"+id, "", "Authorization", "Bearer "+testPass); s["mobile"] != want {
			t.Error(id, s)
		}
	}
}

func TestScreenPage(t *testing.T) {
	w := newWorld(t)
	id, cookie := w.open("https://example.com/")
	_, m := w.do("GET", "/api/sessions/"+id, "", "Cookie", cookie)
	screen := m["screen"].(string)
	if _, list := w.do("GET", "/api/sessions", "", "Cookie", cookie); strings.Contains(list["body"].(string), strings.Split(screen, "/")[2]) {
		t.Error("the list gives the screens' addresses")
	}
	res, m := w.do("GET", screen, "") // no cookie: the page has an origin of its own
	csp := res.Header.Get("Content-Security-Policy")
	if res.StatusCode != 200 || !strings.Contains(m["body"].(string), "start()") {
		t.Fatal(res.StatusCode, m)
	}
	for _, want := range []string{"sandbox allow-scripts;", "default-src 'none'", "'sha256-", "worker-src blob:;", "frame-ancestors 'self' https://hub.example.com"} {
		if !strings.Contains(csp, want) {
			t.Errorf("no %s in %s", want, csp)
		}
	}
	if s, _, _ := strings.Cut(csp[strings.Index(csp, "script-src"):], ";"); strings.Contains(s, "unsafe") || strings.Contains(csp, "allow-same-origin") {
		t.Error(csp)
	}
	if res, _ := w.do("GET", screen+"js/Client.js", ""); res.StatusCode != 200 {
		t.Error(res.StatusCode)
	}
	if res, _ := w.do("POST", screen, ""); res.StatusCode != 405 {
		t.Error(res.StatusCode)
	}
	if res, _ := w.do("GET", screen+"../../../etc/passwd", ""); res.StatusCode == 200 {
		t.Error("left its folder")
	}

	// The connection goes to the session's own screen, without the cookie, and only from this page.
	l, err := net.Listen("unix", w.v.screen(1))
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan *http.Request, 1)
	go func() {
		_ = http.Serve(l, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			got <- r
			rw.Header().Set("Upgrade", "websocket")
			rw.Header().Set("Connection", "Upgrade")
			rw.WriteHeader(101)
		}))
	}()
	up := []string{"Connection", "Upgrade", "Upgrade", "websocket", "Cookie", cookie, "Origin"}
	if res, _ := w.do("GET", screen, "", append(up, "https://example.org")...); res.StatusCode != 403 {
		t.Error("another site connects:", res.StatusCode)
	}
	if res, _ := w.do("GET", screen, "", append(up, "null")...); res.StatusCode != 101 {
		t.Error(res.StatusCode)
	}
	select {
	case r := <-got:
		if r.Header.Get("Cookie") != "" || r.URL.Path != "/" {
			t.Error(r.URL, r.Header)
		}
	case <-time.After(5 * time.Second):
		t.Error("nothing arrived")
	}
	w.do("DELETE", "/api/sessions/"+id, "", "Cookie", cookie, "X-S71", "1")
	if res, _ := w.do("GET", screen, ""); res.StatusCode != 404 {
		t.Error("the address still works after the end:", res.StatusCode)
	}
}

func TestIdleSessionsEnd(t *testing.T) {
	w := newWorld(t)
	a, _ := w.open("https://example.com/")
	b, _ := w.open("https://example.org/")
	w.took()
	w.v.watch(a, 1) // someone looks at the first one only
	w.later(leftAlone - time.Second)
	w.v.closeIdle()
	if s := w.took(); s != "" {
		t.Fatal("too early:", s)
	}
	w.later(2 * time.Second)
	w.v.closeIdle()
	if s := w.took(); s != "close "+b {
		t.Fatal(s)
	}
	w.later(30*time.Minute - leftAlone - time.Minute)
	if _, m := w.do("GET", "/api/sessions/"+a, "", "Authorization", "Bearer "+testPass); m["warn"] != true {
		t.Error("no warning", m)
	}
	w.do("POST", "/api/sessions/"+a+"/used", "", "Authorization", "Bearer "+testPass)
	w.later(29 * time.Minute)
	w.v.closeIdle()
	if s := w.took(); s != "" {
		t.Fatal("in use:", s)
	}
	w.later(time.Minute)
	w.v.closeIdle()
	if s := w.took(); s != "close "+a {
		t.Fatal(s)
	}
}

func TestPages(t *testing.T) {
	w := newWorld(t)
	id, cookie := w.open("https://example.com/")
	// Without the cookie: to the sign-in page, which says so when the browser didn't keep it.
	for path, to := range map[string]string{"/s/" + id + "/": "/", "/s/" + id + "/?signedin": "/?signedin"} {
		if res, _ := w.do("GET", path, ""); res.StatusCode != 303 || res.Header.Get("Location") != to {
			t.Errorf("%s: %d %s", path, res.StatusCode, res.Header.Get("Location"))
		}
	}
	for path, code := range map[string]int{"/": 200, "/s/" + id + "/": 200, "/s/" + id: 404, "/s/../": 404, "/s/x/": 404, "/pages/session.js": 200, "/pages/browser.css": 200, "/pages/": 404, "/pages/start.html": 404, "/nope": 404} {
		res, _ := w.do("GET", path, "", "Cookie", cookie)
		if res.StatusCode != code && !(code == 404 && res.StatusCode/100 == 3) {
			t.Errorf("%s: %d", path, res.StatusCode)
		}
		if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'self' https://hub.example.com") || strings.Contains(csp, "unsafe") && code == 200 && path[len(path)-1] == '/' {
			t.Errorf("%s: %s", path, csp)
		}
	}
}
