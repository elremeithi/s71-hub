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
	t.Setenv("SHELF_PORT", "47900")
	if d := get(); d.OwnPort != "47900" {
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
		{"8180", ""}, {"47900", ""},
		{"abc", "not a port"}, {"0", "not a port"}, {"70000", "not a port"},
		{"47802", "kept for the apps"}, {"8080", "the hub"}, {"8443", "FastDAV"},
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

	r := httptest.NewRequest("GET", "http://shelf.s71nas.com/api/ls?p=x", nil)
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
	if seen.Host != "shelf.s71nas.com" {
		t.Fatalf("the app sees the address in the browser: %s", seen.Host)
	}
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Body.String() != "ok" {
		t.Fatal("healthz")
	}
	h.apps.Get("shelf").def.Enabled = false
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("turned off: %d", w.Code)
	}
}
