package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// A change in an app that needs the code: the hub checks it, and only the hub can say it was right.
func TestAppCode(t *testing.T) {
	h, _, _, _, _ := approvalEnv(t)
	if h.apps == nil {
		h.apps = newSupervisor(h.cfg)
	}
	var seen *http.Request
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.Clone(r.Context()) }))
	defer app.Close()
	u, _ := url.Parse(app.URL)
	rp := h.apps.Get("raidpilot")
	rp.def.Port, _ = strconv.Atoi(u.Port())
	rp.def.on.Store(true)
	mux := http.NewServeMux()
	mux.HandleFunc("/app/{id}/", h.appProxy)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	cookie := rec.Result().Cookies()[0]
	do := func(srv http.Handler, path string, hd ...string) *httptest.ResponseRecorder {
		seen = nil
		r := httptest.NewRequest("POST", path, strings.NewReader("{}"))
		for i := 0; i+1 < len(hd); i += 2 {
			r.Header.Set(hd[i], hd[i+1])
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	in := cookie.Name + "=" + cookie.Value
	const path = "/app/raidpilot/api/s/1/plugins/install"

	if w := do(mux, path, "Cookie", in, "X-S71-Confirmed", "1"); w.Code != 200 || seen.Header.Get("X-S71-Confirmed") != "" || seen.Header.Get("X-S71-Code-Kind") != "password" {
		t.Fatalf("the page can't say it itself: %d %v", w.Code, seen.Header)
	}
	if w := do(mux, path, "Cookie", in, "X-S71-Code", "wrong"); w.Code != 403 || seen != nil {
		t.Fatalf("a wrong password: %d, the app was asked: %v", w.Code, seen != nil)
	}
	h.cfg.Password = "pässword 1+1%"
	if w := do(mux, path, "Cookie", in, "X-S71-Code", url.QueryEscape(h.cfg.Password)); w.Code != 200 || seen.Header.Get("X-S71-Confirmed") != "1" || seen.Header.Get("X-S71-Code") != "" {
		t.Fatalf("the right one: %d %v", w.Code, seen)
	}
	// app tokens have no way in here, with or without the password
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/", nil), "phone", "android")
	own := h.ownPortHandler("raidpilot")
	for _, x := range []struct {
		srv  http.Handler
		path string
	}{{mux, path}, {own, "/api/s/1/plugins/install"}, {own, "/api/s/1/docker/x/action/stop"}} {
		for _, hd := range [][]string{{"Authorization", "Bearer " + tok}, {"Cookie", cookieName + "=" + tok}} {
			if w := do(x.srv, x.path, append(hd, "X-S71-Code", url.QueryEscape(h.cfg.Password))...); w.Code != 401 || seen != nil {
				t.Fatalf("an app's token, %s: %d", x.path, w.Code)
			}
		}
	}
	// guessing runs into the same limit as everywhere else
	last := 0
	for range 30 {
		last = do(mux, path, "Cookie", in, "X-S71-Code", "wrong").Code
	}
	if w := do(mux, path, "Cookie", in, "X-S71-Code", url.QueryEscape(h.cfg.Password)); w.Code != 403 || last != 403 || !strings.Contains(w.Body.String(), "too many") {
		t.Fatalf("after 30 guesses: %d %s", w.Code, w.Body)
	}
}
