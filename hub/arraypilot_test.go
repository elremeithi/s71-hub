package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type arrayTransport func(*http.Request) (*http.Response, error)

func (fn arrayTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func TestArrayPilotScope(t *testing.T) {
	h, handler, c := pplEnv(t)
	dir := t.TempDir()
	read, op := strings.Repeat("a", 64), strings.Repeat("b", 64)
	t.Setenv("ARRAYPILOT_READ_FILE", filepath.Join(dir, "read"))
	t.Setenv("ARRAYPILOT_OPERATE_FILE", filepath.Join(dir, "op"))
	t.Setenv("ENABLE_RAIDPILOT", "true")
	mux := http.NewServeMux()
	hits := 0
	h.arrayPilotRoutes(mux, arrayTransport(func(r *http.Request) (*http.Response, error) {
		hits++
		want := read
		if r.Method == "POST" {
			want = op
		}
		if r.URL.Host != "arraypilot:8080" || r.Header.Get("Authorization") != "Bearer "+want || r.Header.Get("Cookie") != "" {
			t.Fatal("incorrect service boundary")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	}))
	call := func(m http.Handler, method, path, data string, auth, csrf bool, status int) {
		r := httptest.NewRequest(method, "https://hub.invalid/api/arraypilot/"+path, strings.NewReader(data))
		if auth {
			r.AddCookie(c)
		}
		if csrf {
			r.Header.Set("X-S71", "1")
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://hub.invalid")
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), read) || strings.Contains(w.Body.String(), op) {
			t.Fatalf("%s status %d expected %d", path, w.Code, status)
		}
	}
	call(handler, "GET", "dashboard", "", false, true, 401)
	call(handler, "GET", "dashboard", "", true, true, 200)
	if err := os.WriteFile(filepath.Join(dir, "read"), []byte(read), 0600); err != nil {
		t.Fatal(err)
	}
	call(mux, "GET", "dashboard", "", true, true, 200)
	call(mux, "POST", "pause", "{}", true, true, 403)
	if err := os.WriteFile(filepath.Join(dir, "op"), []byte(op), 0600); err != nil {
		t.Fatal(err)
	}
	// Production uses a nil transport. Setting either credential must never turn on a connection.
	call(handler, "GET", "dashboard", "", true, true, 200)
	call(handler, "GET", "history", "", true, true, 403)
	call(handler, "GET", "plan/"+read, "", true, true, 403)
	for _, path := range []string{"preview", "execute", "resume", "auto", "pause", "stop", "abort", "disarm"} {
		call(handler, "POST", path, "{}", true, true, 403)
	}
	for _, origin := range []string{"", "https://guest.invalid"} {
		r := httptest.NewRequest("POST", "https://hub.invalid/api/arraypilot/pause", strings.NewReader("{}"))
		r.AddCookie(c)
		r.Header.Set("X-S71", "1")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("unexpected origin status %d", w.Code)
		}
	}
	call(mux, "POST", "pause", "{}", true, false, 403)
	call(mux, "POST", "auto", `{"enabled":true,"dry_run":false}`, true, true, 403)
	call(mux, "POST", "execute", `{"id":"`+read+`","confirm":"`+read+`","review":"invalid"}`, true, true, 409)
	call(mux, "GET", "plan/invalid", "", true, true, 404)
	call(mux, "POST", "pause", "{}", true, true, 200)
	if hits != 2 {
		t.Fatalf("unexpected upstream requests %d", hits)
	}
}

func TestArrayPilotMemberDenied(t *testing.T) {
	_, handler, owner := pplEnv(t)
	p := pplCase{t, handler}
	_, key := p.invite(owner, "sam", "links")
	member := p.join(key, "differentPass987")
	for _, method := range []string{"GET", "POST"} {
		path := "/api/arraypilot/dashboard"
		if method == "POST" {
			path = "/api/arraypilot/preview"
		}
		r := httptest.NewRequest(method, "https://hub.invalid"+path, strings.NewReader("{}"))
		r.AddCookie(member)
		r.Header.Set("X-S71", "1")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://hub.invalid")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 404 && w.Code != 403 {
			t.Fatalf("member %s: %d", method, w.Code)
		}
	}
}
