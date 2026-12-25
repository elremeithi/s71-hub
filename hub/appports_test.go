package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestShelfOwnPortSetting(t *testing.T) {
	get := func() *AppDef {
		for _, d := range appDefs(&Config{ConfigDir: t.TempDir(), AppsDir: t.TempDir()}) {
			if d.ID == "shelf" {
				return d
			}
		}
		t.Fatal("no shelf")
		return nil
	}
	if d := get(); d.OwnPort != "8180" || len(d.External) != 1 || d.External[0] != "Own port 8180" {
		t.Fatalf("default: %q %v", d.OwnPort, d.External)
	}
	t.Setenv("SHELF_PORT", "48000")
	if d := get(); d.OwnPort != "48000" {
		t.Fatalf("changed: %q", d.OwnPort)
	}
	for _, off := range []string{"off", "OFF", "0"} {
		t.Setenv("SHELF_PORT", off)
		if d := get(); d.OwnPort != "" || d.External != nil {
			t.Fatalf("%s: %q %v", off, d.OwnPort, d.External)
		}
	}
}

func TestOwnPortChecked(t *testing.T) {
	taken := map[string]string{"8080": "the hub", "8443": "FastDAV"}
	for _, c := range []struct {
		port string
		bad  string
	}{
		{"8180", ""}, {"48000", ""}, {"47800", ""},
		{"abc", "not a port"}, {"0", "not a port"}, {"70000", "not a port"},
		{"47802", "kept for the apps"}, {"47900", "kept for the apps"}, {"47999", "kept for the apps"}, {"8080", "the hub"}, {"8443", "FastDAV"},
	} {
		err := ownPortErr(c.port, taken)
		if (c.bad == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.bad)) {
			t.Errorf("%s: %v", c.port, err)
		}
	}
	if portOf(":8080") != "8080" || portOf("0.0.0.0:9000") != "9000" {
		t.Fatal("portOf")
	}
}

func TestOwnPortServesTheApp(t *testing.T) {
	h := testHub(t)
	var seen *http.Request
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Clone(r.Context())
		_, _ = w.Write([]byte("shelf"))
	}))
	defer app.Close()
	u, _ := url.Parse(app.URL)
	port, _ := strconv.Atoi(u.Port())
	h.apps.Get("shelf").def.Port = port
	srv := h.ownPortHandler("shelf")

	r := httptest.NewRequest("GET", "http://shelf.example.com/api/ls?p=x", nil)
	r.Header.Set("Authorization", "Bearer t")
	r.Header.Set("X-S71-Hub", "forged")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Body.String() != "shelf" || seen == nil {
		t.Fatalf("the own port goes to the app: %d %q", w.Code, w.Body.String())
	}
	if seen.URL.Path != "/api/ls" || seen.Header.Get("Authorization") != "Bearer t" || seen.Header.Get("X-S71-Hub") != "" || seen.Header.Get("X-S71-User") != "" {
		t.Fatalf("the app must check its own sign-in, never trust the hub's: %s %v", seen.URL, seen.Header)
	}
	if seen.Host != "shelf.example.com" {
		t.Fatalf("the app sees the address in the browser: %s", seen.Host)
	}
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Body.String() != "ok" {
		t.Fatal("healthz")
	}
	h.apps.Get("shelf").def.on.Store(false)
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("turned off: %d", w.Code)
	}
}

// Dashboard and Syncking have no sign-in of their own: on their own port the hub's comes first.
func TestOwnPortHubLogin(t *testing.T) {
	h, mux, _, _, _ := approvalEnv(t)
	if h.apps == nil {
		h.apps = newSupervisor(h.cfg)
	}
	h.mux = mux
	var seen *http.Request
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Clone(r.Context())
		_, _ = w.Write([]byte("raidpilot"))
	}))
	defer app.Close()
	u, _ := url.Parse(app.URL)
	port, _ := strconv.Atoi(u.Port())
	h.apps.Get("raidpilot").def.Port = port
	h.apps.Get("raidpilot").def.on.Store(true)
	srv := h.ownPortHandler("raidpilot")
	do := func(method, path, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://server:8181"+path, strings.NewReader("{}"))
		r.Header.Set("X-S71", "1")
		r.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	if w := do("GET", "/docker?x=1", ""); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/.s71/login?next=%2Fdocker%3Fx%3D1" || seen != nil {
		t.Fatalf("not signed in: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := do("GET", "/api/containers", ""); w.Code != http.StatusUnauthorized || seen != nil {
		t.Fatalf("api without sign-in: %d", w.Code)
	}
	if w := do("GET", "/.s71/login", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"/.s71/assets/login.js"`) || strings.Contains(w.Body.String(), `"/assets/`) {
		t.Fatalf("login page: %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "/.s71/settings", ""); w.Code != 404 {
		t.Fatalf("only the sign-in is served under /.s71/: %d", w.Code)
	}
	// the other ways of signing in work there too, and a QR code's link comes back to /.s71/
	h.logins = newLogins(h)
	h.loginRoutes(mux.(*http.ServeMux))
	if w := do("POST", "/.s71/api/login/request", ""); w.Code != 200 {
		t.Fatalf("sign-in request: %d %s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest("POST", "http://server:8181/.s71/api/login/request", strings.NewReader(`{"qr":true}`))
	r.Header.Set("X-S71", "1")
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil)) // a device to scan it
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"link":"http://server:8181/.s71/login/approve#`) {
		t.Fatalf("QR request: %d %s", rec.Code, rec.Body.String())
	}
	if w := do("GET", "/.s71/login/approve", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"/.s71/assets/approve.js"`) {
		t.Fatalf("approve page: %d", w.Code)
	}
	w := do("POST", "/.s71/api/login", "")
	ck := w.Result().Cookies()
	if w.Code != 200 || len(ck) == 0 {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body.String())
	}
	if w := do("GET", "/docker", ck[0].Name+"="+ck[0].Value); w.Body.String() != "raidpilot" || seen == nil {
		t.Fatalf("signed in: %d %s", w.Code, w.Body.String())
	}
	if seen.URL.Path != "/docker" || seen.Header.Get("X-S71-Hub") != h.cfg.Secret || seen.Header.Get("X-S71-Prefix") != "" {
		t.Fatalf("the app gets the hub's sign-in at its root: %s %v", seen.URL, seen.Header)
	}
	if ownPortSetting("raidpilot") != "8181" {
		t.Fatal("default port")
	}
	t.Setenv("RAIDPILOT_PORT", "off")
	if ownPortSetting("raidpilot") != "" {
		t.Fatal("off")
	}
}

// ArrDeck is a page of the hub: its own port is the hub, behind its sign-in, opening at ArrDeck.

// ArrDeck's own port is the whole hub, behind its sign-in, opening at ArrDeck; hub paths work there.
func TestArrDeckPort(t *testing.T) {
	h, mux, _, _, _ := approvalEnv(t)
	h.mux = mux
	srv := h.ownPortHandler("arrdeck")
	get := func(path, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://server:8185"+path, nil)
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	if w := get("/", ""); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Fatalf("not signed in: %d %s", w.Code, w.Header().Get("Location"))
	}
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	ck := rec.Result().Cookies()[0]
	w := get("/", ck.Name+"="+ck.Value)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `location.hash='#/app/arrdeck'</script><script src="/assets/hub.js?v=`) {
		t.Fatalf("signed in: %d %s", w.Code, w.Body.String())
	}
	// other paths are the hub's own (here the test hub's sign-in route), not ArrDeck's
	r := httptest.NewRequest("POST", "http://server:8185/api/login", strings.NewReader("{}"))
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code == http.StatusNotFound {
		t.Fatalf("hub route on the arrdeck port: %d", w.Code)
	}
}
