package main

import (
	"crypto/ecdsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

const gwHub = "https://hub.example.com"

type gwEnv struct {
	t      *testing.T
	h      *Hub
	srv    http.Handler // as the hub serves it: panic lock, firewall, gateway, then the pages
	phone  *ecdsa.PrivateKey
	cookie *http.Cookie // a signed-in hub browser
	unraid GateSite
	npm    GateSite
	routes *http.ServeMux
}

func gatewayEnv(t *testing.T) *gwEnv {
	t.Helper()
	h, mux, priv, cookie := loginEnv(t)
	h.gateway = newGateway(h)
	h.gateway.routes(mux.(*http.ServeMux))
	e := &gwEnv{t: t, h: h, phone: priv, cookie: cookie, routes: mux.(*http.ServeMux)}
	e.srv = h.panic.Wrap(h.firewall.Wrap(h.gateway.Wrap(mux)))
	e.unraid = GateSite{ID: "aaaa0001", Host: "unraid.example.com", Label: "Unraid", Minutes: 60, Key: strings.Repeat("a", 64)}
	e.npm = GateSite{ID: "bbbb0002", Host: "npm.example.net", Label: "Proxy manager", Minutes: 60, Key: strings.Repeat("b", 64)}
	e.sites(e.unraid, e.npm)
	return e
}

func (e *gwEnv) sites(s ...GateSite) {
	e.t.Helper()
	if err := e.h.gateway.update(func(st *GatewayState) error {
		*st = GatewayState{HubURL: gwHub, Local: "http://192.168.1.10:8080", Sites: s}
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
}

// nginx is a call as the generated nginx text makes it.
func (e *gwEnv) nginx(s GateSite, what, uri string, cookies []*http.Cookie, hd ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", gateNginx+what, nil)
	r.RemoteAddr = "192.168.1.10:40000"
	r.Header.Set("X-S71-Gate-Key", s.ID+"."+s.Key)
	r.Header.Set("X-S71-Gate-Uri", uri)
	r.Header.Set("X-S71-Gate-Method", "GET")
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Chrome/130.0")
	r.Header.Set("Accept", "text/html,*/*")
	for i := 0; i+1 < len(hd); i += 2 {
		r.Header.Set(hd[i], hd[i+1])
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	return w
}

func (e *gwEnv) hub(path string, c *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Host = "hub.example.com"
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	return w
}

func gwCookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name && c.MaxAge >= 0 {
			return c
		}
	}
	return nil
}

// begin opens a page of a site signed out: the browser's try cookie, and the hub address it's sent to.
func (e *gwEnv) begin(s GateSite, uri string, cookies ...*http.Cookie) (*http.Cookie, string) {
	e.t.Helper()
	w := e.nginx(s, "signin", uri, cookies)
	loc := w.Header().Get("Location")
	if w.Code != 302 || !strings.HasPrefix(loc, gwHub+"/gate/start?r=") {
		e.t.Fatalf("signin: %d %q %s", w.Code, loc, w.Body)
	}
	return gwCookie(w, gateTryCookie), strings.TrimPrefix(loc, gwHub)
}

// code goes through the hub's side, signed in there, and returns the way back to the site.
func (e *gwEnv) code(start string, c *http.Cookie) *url.URL {
	e.t.Helper()
	w := e.hub(start, c)
	if w.Code != 302 {
		e.t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e *gwEnv) signIn(s GateSite, uri string, c *http.Cookie) (*http.Cookie, string) {
	e.t.Helper()
	try, start := e.begin(s, uri)
	u := e.code(start, c)
	if u.Scheme != "https" || u.Host != s.Host || u.Path != gateReserved+"cb" {
		e.t.Fatalf("sent back to %s", u)
	}
	w := e.nginx(s, "cb?"+u.RawQuery, u.RequestURI(), []*http.Cookie{try})
	if w.Code != 302 {
		e.t.Fatalf("callback: %d %s", w.Code, w.Body)
	}
	return gwCookie(w, gateCookie), w.Header().Get("Location")
}

func (e *gwEnv) check(s GateSite, want int, why string, cookies ...*http.Cookie) {
	e.t.Helper()
	if w := e.nginx(s, "check", "/", cookies); w.Code != want {
		e.t.Fatalf("%s: check says %d, want %d", why, w.Code, want)
	}
}

func TestGatewaySignIn(t *testing.T) {
	e := gatewayEnv(t)
	e.check(e.unraid, 401, "signed out")
	gate, back := e.signIn(e.unraid, "/Main?x=1&y=%2F", e.cookie)
	if back != "https://unraid.example.com/Main?x=1&y=%2F" {
		t.Fatalf("not back to the page asked for: %s", back)
	}
	if gate == nil || !gate.Secure || !gate.HttpOnly || gate.SameSite != http.SameSiteLaxMode || gate.Domain != "" || gate.Path != "/" || gate.MaxAge != 3600 {
		t.Fatalf("cookie: %+v", gate)
	}
	e.check(e.unraid, 204, "signed in", gate)
	// on record, with the site's name and the visitor's address, one line however often it's opened
	e.signIn(e.unraid, "/", e.cookie)
	n := 0
	for _, r := range e.h.store.Get().Login.Recent {
		if r.Method == "gateway" {
			n++
			if !strings.Contains(r.Note, "Unraid") || r.IP != "203.0.113.9" || !r.OK {
				t.Fatalf("record: %+v", r)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d records", n)
	}
	// and gone after as long as a sign-in lasts there
	old := e.unraid
	old.Minutes = 0
	e.sites(old, e.npm)
	e.check(old, 401, "ran out", gate)
}

func TestGatewayCookieWorksInOnePlace(t *testing.T) {
	e := gatewayEnv(t)
	gate, _ := e.signIn(e.unraid, "/", e.cookie)
	e.check(e.npm, 401, "on another site", gate)
	// on the hub, under its own name or the hub's
	asHub := &http.Cookie{Name: cookieName, Value: gate.Value}
	for _, c := range []*http.Cookie{gate, asHub} {
		if w, _ := loginDo(t, e.srv, loginCall{method: "GET", path: "/api/login/settings", cookie: c}); w.Code != 401 {
			t.Fatalf("the site's cookie works on the hub: %d", w.Code)
		}
	}
	if w := e.hub("/gate/start?r=x", asHub); w.Code == 302 {
		t.Fatal("the site's cookie starts another sign-in")
	}
	// the hub's cookie doesn't open the site, under any name
	e.check(e.unraid, 401, "the hub's cookie", e.cookie, &http.Cookie{Name: gateCookie, Value: e.cookie.Value})
	// signing in never sets a cookie for a parent domain
	try, start := e.begin(e.unraid, "/")
	if try.Domain != "" || !strings.HasPrefix(try.Name, "__Host-") {
		t.Fatalf("try cookie: %+v", try)
	}
	if w := e.hub(start, e.cookie); len(w.Result().Cookies()) != 0 {
		t.Fatalf("cookies from the start page: %v", w.Result().Cookies())
	}
	// the session list doesn't give the cookie's hash away
	for _, s := range e.h.auth.List() {
		if s.Gates != nil {
			t.Fatal("the device list shows the sites' cookies")
		}
	}
}

func TestGatewayRevoked(t *testing.T) {
	session := func(e *gwEnv) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(e.cookie)
		return e.h.auth.Session(r).ID
	}
	for name, end := range map[string]func(e *gwEnv){
		"device removed": func(e *gwEnv) { e.h.auth.Revoke(session(e)) },
		"signed out of the hub": func(e *gwEnv) {
			r := httptest.NewRequest("POST", "/api/logout", nil)
			r.AddCookie(e.cookie)
			e.h.auth.EndSession(httptest.NewRecorder(), r)
		},
		"site's sign-ins ended": func(e *gwEnv) {
			if w, j := loginDo(t, e.srv, loginCall{method: "DELETE", path: "/api/gateway/sites/aaaa0001/signins", cookie: e.cookie}); w.Code != 200 || j["ended"] != 1.0 {
				t.Fatalf("end: %d %s", w.Code, w.Body)
			}
		},
		"hub session unused for a month": func(e *gwEnv) {
			e.h.auth.mu.Lock()
			for _, s := range e.h.auth.sessions {
				s.Seen = time.Now().Add(-sessionTTL - time.Minute)
			}
			e.h.auth.mu.Unlock()
		},
		"site removed": func(e *gwEnv) { e.sites(e.npm) },
	} {
		t.Run(name, func(t *testing.T) {
			e := gatewayEnv(t)
			gate, _ := e.signIn(e.unraid, "/", e.cookie)
			e.check(e.unraid, 204, "before", gate)
			end(e)
			if w := e.nginx(e.unraid, "check", "/", []*http.Cookie{gate}); w.Code == 204 {
				t.Fatal("still open")
			}
		})
	}
}

// The panic lock answers its own page with a 200 to the home network, and nginx takes any 200 as
// "let them in": nginx's calls must be refused instead, at home and outside.
func TestGatewayPanicLockCloses(t *testing.T) {
	e := gatewayEnv(t)
	gate, _ := e.signIn(e.unraid, "/", e.cookie)
	e.h.panic.locked.Store(true)
	for _, ip := range []string{"192.168.1.50", "203.0.113.9"} {
		for _, what := range []string{"check", "signin", "cb?code=x"} {
			if w := e.nginx(e.unraid, what, "/", []*http.Cookie{gate}, "X-Forwarded-For", ip); w.Code != 503 {
				t.Fatalf("locked, %s from %s: %d", what, ip, w.Code)
			}
		}
	}
}

// The country firewall judges the visitor nginx names, not nginx, and closes the site too.
func TestGatewayFirewall(t *testing.T) {
	e := gatewayEnv(t)
	f, _ := testFirewall(t)
	e.h.firewall.db = f.db
	gate, _ := e.signIn(e.unraid, "/", e.cookie)
	e.h.firewall.apply(FirewallState{Mode: "block", Countries: []string{"RU"}})
	for ip, want := range map[string]int{"5.1.2.3": 403, "94.200.1.1": 204} {
		if w := e.nginx(e.unraid, "check", "/", []*http.Cookie{gate}, "X-Forwarded-For", ip); w.Code != want {
			t.Fatalf("from %s: %d, want %d", ip, w.Code, want)
		}
	}
}

func TestGatewayAppTokensNeverPass(t *testing.T) {
	e := gatewayEnv(t)
	tok, app := e.h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Shelf", "android")
	asCookie := &http.Cookie{Name: cookieName, Value: tok}
	_, start := e.begin(e.unraid, "/")
	if w := e.hub(start, asCookie); w.Code != 200 || !strings.Contains(w.Body.String(), "Sign in to open Unraid") {
		t.Fatalf("an app token as the hub's cookie: %d", w.Code)
	}
	r := httptest.NewRequest("GET", start, nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("an app token as a bearer: %d", w.Code)
	}
	if w := e.nginx(e.unraid, "check", "/", []*http.Cookie{{Name: gateCookie, Value: tok}}, "Authorization", "Bearer "+tok); w.Code != 401 {
		t.Fatalf("an app token at the site: %d", w.Code)
	}
	if e.h.auth.LetIn(app.ID, GateSignIn{Site: e.unraid.ID, Hash: "x", At: time.Now()}) {
		t.Fatal("an app session was let in")
	}
	// it can't approve a sign-in meant for a site, or see or change the sites (their keys, where people are sent)
	_, q := loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login/request", body: map[string]any{"gate": strings.TrimPrefix(start, "/gate/start?r=")}, ip: "203.0.113.9"})
	for _, c := range []struct {
		method, path string
		body         string
	}{
		{"POST", "/api/login/requests/" + q["id"].(string), `{"answer":"approve","code":"` + q["code"].(string) + `"}`},
		{"GET", "/api/gateway", ""},
		{"GET", "/api/gateway/sites/aaaa0001/nginx", ""},
		{"PUT", "/api/gateway", `{"hubUrl":"https://evil.example.org","local":"http://192.168.1.10:8080","code":"testpass123"}`},
		{"POST", "/api/gateway/sites", `{"host":"evil.example.org","minutes":60,"code":"testpass123"}`},
		{"PUT", "/api/gateway/sites/aaaa0001", `{"host":"evil.example.org","minutes":60,"code":"testpass123"}`},
		{"DELETE", "/api/gateway/sites/aaaa0001", ""},
		{"DELETE", "/api/gateway/sites/aaaa0001/signins", ""},
		{"POST", "/api/gateway/sites/aaaa0001/check", ""},
	} {
		r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		e.srv.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Errorf("app: %s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
}

func TestGatewayCode(t *testing.T) {
	e := gatewayEnv(t)
	cb := func(s GateSite, u *url.URL, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		return e.nginx(s, "cb?"+u.RawQuery, u.RequestURI(), cookies)
	}
	refused := func(what string, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 400 || gwCookie(w, gateCookie) != nil || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %v", what, w.Code, w.Header())
		}
	}
	// used once
	try, start := e.begin(e.unraid, "/")
	u := e.code(start, e.cookie)
	if w := cb(e.unraid, u, try); w.Code != 302 {
		t.Fatalf("first use: %d", w.Code)
	}
	refused("replayed", cb(e.unraid, u, try))
	// in the browser that started it: a link an attacker made does nothing for you, and yours nothing for them
	u = e.code(start, e.cookie)
	refused("no cookie of its own", cb(e.unraid, u))
	refused("burnt by the wrong browser", cb(e.unraid, u, try))
	other, _ := e.begin(e.unraid, "/")
	u = e.code(start, e.cookie)
	refused("another browser", cb(e.unraid, u, other))
	// for one site
	u = e.code(start, e.cookie)
	refused("another site", cb(e.npm, u, try))
	// for a minute
	u = e.code(start, e.cookie)
	e.h.gateway.now = func() time.Time { return time.Now().Add(gateCodeTTL + time.Second) }
	refused("too late", cb(e.unraid, u, try))
	e.h.gateway.now = time.Now
	// while the hub sign-in lasts
	u = e.code(start, e.cookie)
	for _, s := range e.h.auth.List() {
		e.h.auth.Revoke(s.ID)
	}
	refused("signed out meanwhile", cb(e.unraid, u, try))
	refused("made up", cb(e.unraid, &url.URL{RawQuery: "code=" + strings.Repeat("0", 64)}, try))
	refused("empty", cb(e.unraid, &url.URL{}, try))
}

// Several tabs of one site opening at once each get back in, and a browser that already is in
// isn't stopped by a used-up link (the Back button).
func TestGatewayTabs(t *testing.T) {
	e := gatewayEnv(t)
	try, a := e.begin(e.unraid, "/a")
	again, b := e.begin(e.unraid, "/b", try)
	if again.Value != try.Value {
		t.Fatal("the second tab took the first one's cookie away")
	}
	ua, ub := e.code(a, e.cookie), e.code(b, e.cookie)
	wa := e.nginx(e.unraid, "cb?"+ua.RawQuery, "", []*http.Cookie{try})
	wb := e.nginx(e.unraid, "cb?"+ub.RawQuery, "", []*http.Cookie{try})
	if wa.Header().Get("Location") != "https://unraid.example.com/a" || wb.Header().Get("Location") != "https://unraid.example.com/b" {
		t.Fatalf("%v %v", wa.Header(), wb.Header())
	}
	e.check(e.unraid, 204, "first tab's cookie", gwCookie(wa, gateCookie))
	e.check(e.unraid, 204, "second tab's cookie", gwCookie(wb, gateCookie))
	if w := e.nginx(e.unraid, "cb?"+ua.RawQuery, "", []*http.Cookie{try, gwCookie(wb, gateCookie)}); w.Code != 302 || w.Header().Get("Location") != "https://unraid.example.com/" {
		t.Fatalf("back button: %d", w.Code)
	}
}

func TestGatewayRedirectsOnlyToListedSites(t *testing.T) {
	e := gatewayEnv(t)
	// a made-up or changed link goes nowhere
	_, start := e.begin(e.unraid, "/")
	v := strings.TrimPrefix(start, "/gate/start?r=")
	body, sum, _ := strings.Cut(v, ".")
	forged := newGateway(e.h).seal(gateTry{Site: e.unraid.ID, URI: "/", At: time.Now().UnixNano()})
	for _, bad := range []string{"", "x", body, body + ".", "A" + body + "." + sum, forged, "https://evil.example.org", v + "&next=https://evil.example.org&site=https://evil.example.org&rd=//evil.example.org"} {
		w := e.hub("/gate/start?r="+bad, e.cookie)
		if loc := w.Header().Get("Location"); loc != "" && !strings.HasPrefix(loc, "https://unraid.example.com/.s71-gate/cb?") {
			t.Fatalf("%q sent to %q", bad, loc)
		}
		if bad == "" || bad == forged {
			if w.Code != 400 {
				t.Fatalf("%q: %d", bad, w.Code)
			}
		}
	}
	// a site taken off the list is no target any more
	e.sites(e.npm)
	if w := e.hub(start, e.cookie); w.Code != 404 || w.Header().Get("Location") != "" {
		t.Fatalf("unlisted: %d %v", w.Code, w.Header())
	}
	e.sites(e.unraid, e.npm)
	// the page asked for stays on the site, whatever it looks like
	for uri, want := range map[string]string{
		"//evil.example.org/x":          "https://unraid.example.com//evil.example.org/x",
		"/\\evil.example.org":           "https://unraid.example.com/",
		"https://evil.example.org/":     "https://unraid.example.com/",
		"@evil.example.org/":            "https://unraid.example.com/",
		"/a\r\nSet-Cookie: x=1":         "https://unraid.example.com/",
		"/.s71-gate/cb?code=1":          "https://unraid.example.com/",
		"/" + strings.Repeat("a", 3000): "https://unraid.example.com/",
		"":                              "https://unraid.example.com/",
	} {
		if _, back := e.signIn(e.unraid, uri, e.cookie); back != want {
			t.Errorf("%q: back to %q, want %q", uri, back, want)
		}
	}
	// a sign-in page left open too long starts over at the site
	_, start = e.begin(e.unraid, "/Docker")
	e.h.gateway.now = func() time.Time { return time.Now().Add(2 * gateStateTTL) }
	if w := e.hub(start, e.cookie); w.Header().Get("Location") != "https://unraid.example.com/Docker" {
		t.Fatalf("old page: %d %v", w.Code, w.Header())
	}
}

// Without a site's key nobody but its nginx gets an answer, whatever headers they send.
func TestGatewayNeedsTheKey(t *testing.T) {
	e := gatewayEnv(t)
	gate, _ := e.signIn(e.unraid, "/", e.cookie)
	for name, key := range map[string]string{"none": "", "only the id": e.unraid.ID, "wrong": e.unraid.ID + "." + strings.Repeat("0", 64), "no id": "." + e.unraid.Key,
		"another site's": e.unraid.ID + "." + e.npm.Key, "unknown site": "cccc0003." + e.unraid.Key} {
		for _, what := range []string{"check", "signin", "cb?code=1"} {
			w := e.nginx(e.unraid, what, "/", []*http.Cookie{gate}, "X-S71-Gate-Key", key,
				"X-Original-URL", "https://unraid.example.com/", "X-Forwarded-Host", "unraid.example.com", "X-Forwarded-Uri", "/", "X-Real-IP", "127.0.0.1")
			if w.Code != 403 || w.Header().Get("Location") != "" {
				t.Fatalf("%s key, %s: %d", name, what, w.Code)
			}
		}
	}
	// the key says which site it is, not the host names in the request
	r := httptest.NewRequest("GET", gateNginx+"check", nil)
	r.Host = "unraid.example.com"
	r.Header.Set("X-Forwarded-Host", "unraid.example.com")
	r.Header.Set("X-S71-Gate-Key", e.npm.ID+"."+e.npm.Key)
	r.AddCookie(gate)
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("a spoofed host name: %d", w.Code)
	}
	if w := e.nginx(e.unraid, "nothing", "/", nil); w.Code != 404 {
		t.Fatalf("unknown call: %d", w.Code)
	}
	// switched off, everything stays closed
	t.Setenv("ENABLE_GATEWAY", "false")
	if w := e.nginx(e.unraid, "check", "/", []*http.Cookie{gate}); w.Code != 503 {
		t.Fatalf("switched off: %d", w.Code)
	}
}

func TestGatewayRefusals(t *testing.T) {
	e := gatewayEnv(t)
	page := []string{"Accept", "text/html,application/xhtml+xml", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document"}
	for _, c := range []struct {
		name string
		hd   []string
		want int
	}{
		{"a page", page, 302},
		{"an old browser", []string{"Accept", "text/html"}, 302},
		{"curl", []string{"Accept", "*/*"}, 401},
		{"an app", []string{"Accept", "application/json"}, 401},
		{"a script's fetch", []string{"Accept", "text/html", "Sec-Fetch-Mode", "cors", "Sec-Fetch-Dest", "empty"}, 401},
		{"a picture", []string{"Accept", "image/*", "Sec-Fetch-Mode", "no-cors", "Sec-Fetch-Dest", "image"}, 401},
		{"a frame", []string{"Accept", "text/html", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "iframe"}, 401},
		{"a WebSocket", []string{"Accept", "", "Sec-Fetch-Mode", "websocket", "Sec-Fetch-Dest", "empty"}, 401},
		{"a form", append(append([]string{}, page...), "X-S71-Gate-Method", "POST"), 401},
	} {
		w := e.nginx(e.unraid, "signin", "/x", nil, c.hd...)
		if w.Code != c.want || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %v", c.name, w.Code, w.Header())
		}
		if c.want == 401 && (w.Header().Get("Location") != "" || !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "S71-Gateway ") || !strings.Contains(w.Body.String(), "https://unraid.example.com/")) {
			t.Errorf("%s: %v %s", c.name, w.Header(), w.Body)
		}
	}
	// signed in but refused by something else in nginx: say so instead of going round in circles
	gate, _ := e.signIn(e.unraid, "/", e.cookie)
	if w := e.nginx(e.unraid, "signin", "/", []*http.Cookie{gate}, page...); w.Code != 401 || !strings.Contains(w.Body.String(), "access list") {
		t.Fatalf("loop: %d %s", w.Code, w.Body)
	}
	// and a browser that keeps coming back without its cookie is stopped
	_, start := e.begin(e.npm, "/")
	last := 0
	for range gateRounds + 1 {
		last = e.hub(start, e.cookie).Code
	}
	if last != 429 {
		t.Fatalf("no end to the circle: %d", last)
	}
}

// A site that asks again takes the person: the password, a passkey or the phone's own prompt,
// since they were sent there. A hub tab left open somewhere isn't enough.
func TestGatewayAskAgain(t *testing.T) {
	e := gatewayEnv(t)
	e.unraid.Again = true
	e.sites(e.unraid, e.npm)
	_, start := e.begin(e.unraid, "/")
	gateParam := strings.TrimPrefix(start, "/gate/start?r=")
	if w := e.hub(start, e.cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "asks again") || w.Header().Get("Location") != "" {
		t.Fatalf("let straight in: %d", w.Code)
	}
	// a request for it isn't shown on hub pages and can't be approved there
	w, q := loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login/request", body: map[string]any{"gate": gateParam}, cookie: e.cookie})
	if w.Code != 200 {
		t.Fatalf("request: %d %s", w.Code, w.Body)
	}
	id := q["id"].(string)
	if len(e.h.logins.Pending()) != 0 {
		t.Fatal("shown on hub pages")
	}
	if w, _ := loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login/requests/" + id, body: map[string]any{"answer": "approve", "code": q["code"]}, cookie: e.cookie}); w.Code != 409 {
		t.Fatalf("approved on a hub page: %d", w.Code)
	}
	if w, _ := loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login/request", body: map[string]any{"qr": true, "gate": gateParam}, cookie: e.cookie}); w.Code != 409 {
		t.Fatalf("QR code: %d", w.Code)
	}
	if ways := strings.Join(e.h.logins.WaysFor(e.h.gateway.loginFor(gateParam)), " "); ways != "device password" {
		t.Fatalf("ways: %s", ways)
	}
	// the phone's prompt names the site, and its key lets the same browser session through
	p := e.h.approvals.Pending()
	if len(p) != 1 || !strings.Contains(p[0]["text"].(string), "to open Unraid") {
		t.Fatalf("prompt: %v", p)
	}
	pid := p[0]["id"].(string)
	if _, err := e.h.approvals.Answer(pid, "me", "kphone", signApprove(t, e.phone, pid), "phone"); err != nil {
		t.Fatal(err)
	}
	before := e.h.auth.Count()
	w, out := loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login/request/wait", body: map[string]any{"id": id, "ticket": q["ticket"]}, cookie: e.cookie})
	fresh := gwCookie(w, cookieName)
	if out["state"] != "approved" || fresh == nil {
		t.Fatalf("collect: %v", out)
	}
	if e.h.auth.Count() != before {
		t.Fatal("signing in again made a second device")
	}
	if w, _ := loginDo(t, e.srv, loginCall{method: "GET", path: "/api/login/settings", cookie: e.cookie}); w.Code != 401 {
		t.Fatal("the old cookie still works")
	}
	if w := e.hub(start, fresh); w.Code != 302 {
		t.Fatalf("after the phone's prompt: %d", w.Code)
	}
	// the same address, opened from the history of a browser left alone, asks again
	e.h.gateway.now = func() time.Time { return time.Now().Add(gateCodeTTL) }
	if w := e.hub(start, fresh); w.Code != 200 {
		t.Fatalf("an address from the history: %d", w.Code)
	}
	e.h.gateway.now = time.Now
	// next time it asks again
	_, start = e.begin(e.unraid, "/")
	if w := e.hub(start, fresh); w.Code != 200 {
		t.Fatalf("not asked again: %d", w.Code)
	}
	// an approval typed on a hub page signs in to the hub, but isn't enough here
	j := startReq(t, e.srv, false)
	if w, _ := loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login/requests/" + j["id"].(string), body: map[string]any{"answer": "approve", "code": j["code"]}, cookie: fresh}); w.Code != 200 {
		t.Fatalf("hub approval: %d", w.Code)
	}
	_, rec := waitReq(t, e.srv, j)
	if w := e.hub(start, gwCookie(rec, cookieName)); w.Code != 200 {
		t.Fatalf("a hub page's approval opened it: %d", w.Code)
	}
	// the password is
	w, _ = loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login", body: map[string]any{"user": "admin", "password": "testpass123"}, cookie: fresh})
	if w.Code != 200 {
		t.Fatalf("password: %d", w.Code)
	}
	if w := e.hub(start, gwCookie(w, cookieName)); w.Code != 302 {
		t.Fatalf("after the password: %d", w.Code)
	}
}

func TestGatewayOpenPaths(t *testing.T) {
	e := gatewayEnv(t)
	e.unraid.Open = []string{"/graphql", "/api/v1"}
	e.sites(e.unraid, e.npm)
	for uri, want := range map[string]int{
		"/graphql": 204, "/graphql/": 204, "/graphql?query=x&a=../..": 204, "/graphql/sub/x-1.json": 204, "/api/v1/status": 204,
		"/": 401, "/graphqlx": 401, "/api/v2": 401, "/Main": 401, "": 401, "graphql": 401, "/GRAPHQL": 401,
		// addresses the site behind could read differently from the hub
		"/graphql/../Main": 401, "/graphql/..": 401, "/graphql/./x": 401, "/graphql//Main": 401, "//graphql": 401,
		"/graphql/%2e%2e/Main": 401, "/graphql/..%2fMain": 401, "/graphql%2f..%2fMain": 401, "/graphql/%252e%252e/Main": 401,
		"/graphql/..;/Main": 401, "/graphql;x=1/Main": 401, "/graphql\\..\\Main": 401, "/graphql#/../Main": 401, "/graphql/\x00": 401, "/graphql/é": 401,
		"/Main?/graphql": 401, "http://x/graphql": 401,
	} {
		if w := e.nginx(e.unraid, "check", uri, nil); w.Code != want {
			t.Errorf("%q: %d, want %d", uri, w.Code, want)
		}
	}
	if w := e.nginx(e.unraid, "check", "/graphql", nil, "X-S71-Gate-Rewrite", "/Main"); w.Code != 401 {
		t.Errorf("a header that names another path: %d", w.Code)
	}
	if w := e.nginx(e.npm, "check", "/graphql", nil); w.Code != 401 {
		t.Errorf("open on another site too: %d", w.Code)
	}
}

func TestGatewaySettings(t *testing.T) {
	e := gatewayEnv(t)
	call := func(method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
		return loginDo(t, e.srv, loginCall{method: method, path: path, body: body, cookie: e.cookie})
	}
	site := func(host string, more ...any) map[string]any {
		m := map[string]any{"host": host, "label": "X", "minutes": 60, "code": "testpass123"}
		for i := 0; i+1 < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	for _, bad := range []map[string]any{
		site("192.168.1.10"), site("unraid"), site("hub.example.com"), site("hub.example.com:8443"), site("unraid.example.com"), site("UNRAID.example.com:444"),
		site("a.example.com/path"), site("a.example.com;return 200"), site("a.example.com\nallow all"), site("a b.example.com"), site("user@a.example.com"), site("*.example.com"), site(""),
		site("a.example.com", "minutes", 0), site("a.example.com", "minutes", 99999999),
		site("a.example.com", "open", []string{"/"}), site("a.example.com", "open", []string{"/a/../b"}), site("a.example.com", "open", []string{"/a b"}), site("a.example.com", "open", []string{"/%2e"}), site("a.example.com", "open", []string{"/.s71-gate"}),
	} {
		if w, _ := call("POST", "/api/gateway/sites", bad); w.Code != 400 {
			t.Errorf("%v: %d %s", bad, w.Code, w.Body)
		}
	}
	if w, _ := call("POST", "/api/gateway/sites", site("a.example.com", "code", "wrong")); w.Code != 403 {
		t.Fatalf("without the password: %d", w.Code)
	}
	w, j := call("POST", "/api/gateway/sites", site("https://A.example.com/", "label", " My\nsite;} ", "key", "chosen", "id", "chosen", "open", []string{"graphql/", " ", "/graphql"}))
	if w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	s, ok := e.h.gateway.site(j["id"].(string))
	if !ok || s.Host != "a.example.com" || len(s.Key) != 64 || s.ID == "chosen" || s.Label != "My site;}" || strings.Join(s.Open, " ") != "/graphql" {
		t.Fatalf("saved: %+v", s)
	}
	for _, bad := range [][2]string{{"http://hub.example.com", "http://192.168.1.10:8080"}, {"https://hub.example.com/x", "http://192.168.1.10:8080"}, {"https://hub.example.com", "https://192.168.1.10:8080"},
		{"https://hub.example.com", "http://192.168.1.10:8080/x"}, {"https://hub.example.com", "http://192.168.1.10:8080;"}, {"https://hub.example.com", ""}} {
		if w, _ := call("PUT", "/api/gateway", map[string]any{"hubUrl": bad[0], "local": bad[1], "code": "testpass123"}); w.Code != 400 {
			t.Errorf("%v: %d", bad, w.Code)
		}
	}
	// the list never carries the keys; the nginx text does
	w, _ = call("GET", "/api/gateway", nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), s.Key) || strings.Contains(w.Body.String(), `"key"`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if w, j := call("GET", "/api/gateway/sites/"+s.ID+"/nginx", nil); w.Code != 200 || !strings.Contains(j["npm"].(string), s.ID+"."+s.Key) || !strings.Contains(j["nginx"].(string), "server_name a.example.com;") {
		t.Fatalf("nginx: %d", w.Code)
	}
	// asking again from now on ends the sign-ins that didn't; so does another host name
	gate, _ := e.signIn(e.unraid, "/", e.cookie)
	if w, _ := call("PUT", "/api/gateway/sites/"+e.unraid.ID, site(e.unraid.Host, "again", true)); w.Code != 200 {
		t.Fatalf("change: %d %s", w.Code, w.Body)
	}
	e.check(e.unraid, 401, "asks again now", gate)
	if n, _ := e.h.gateway.site(e.unraid.ID); n.Key != e.unraid.Key || !n.Again {
		t.Fatalf("changing a site changed its key: %+v", n)
	}
	if w, _ := call("PUT", "/api/gateway/sites/none", site("b.example.com")); w.Code != 404 {
		t.Fatalf("no such site: %d", w.Code)
	}
	if w, _ := call("DELETE", "/api/gateway/sites/"+s.ID, nil); w.Code != 200 {
		t.Fatalf("remove: %d", w.Code)
	}
	if _, ok := e.h.gateway.site(s.ID); ok {
		t.Fatal("still listed")
	}
	// kept across a restart
	if g := newGateway(e.h); len(g.st.Sites) != 2 || g.st.HubURL != gwHub {
		t.Fatalf("after a restart: %+v", g.st)
	}
}

// What nginx is given: every location of ours that reaches the hub passes on none of the
// visitor's own headers, and nothing makes NPM drop its own "location /".
func TestGatewayNginxText(t *testing.T) {
	s := GateSite{ID: "aaaa0001", Host: "unraid.example.com:8443", Label: "Unraid {hub} $x", Minutes: 60, Key: strings.Repeat("a", 64)}
	text := gateNPM(s, "http://192.168.1.10:8080")
	if npmOwn := regexp.MustCompile(`(?im)^(?:.*;)?\s*?location\s*?/\s*?{`); npmOwn.MatchString(text) { // NPM's own check (backend/internal/nginx.js)
		t.Fatal("NPM would leave out its own location /")
	}
	if n := strings.Count(text, "proxy_pass http"); n != 3 || strings.Count(text, "proxy_pass_request_headers off;") != n || strings.Count(text, s.ID+"."+s.Key) != n || strings.Count(text, "auth_request off;") != n+1 {
		t.Fatalf("locations: %s", text)
	}
	if strings.Contains(strings.ReplaceAll(text, "Unraid {hub} $x", ""), "{hub}") || strings.Contains(text, "{key}") || strings.Contains(text, "{headers}") {
		t.Fatalf("not filled in: %s", text)
	}
	full := gateServer(s, "http://192.168.1.10:8080")
	if !strings.Contains(full, "listen 8443 ssl;") || !strings.Contains(full, "server_name unraid.example.com;") || strings.Count(full, "{") != strings.Count(full, "}") {
		t.Fatalf("server block: %s", full)
	}
	b, _ := json.Marshal(s)
	if !strings.Contains(string(b), `"key"`) {
		t.Fatal("the key must be kept, to show the text again")
	}
}
