package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestMailAddr(t *testing.T) {
	for in, want := range map[string]string{"": "", "192.168.1.10:8193/": "http://192.168.1.10:8193", " https://mail.example.com/ ": "https://mail.example.com"} {
		if got, err := mailAddr(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"javascript:alert(1)", "ftp://example.com", "http://", "http://example.com/?x=1"} {
		if _, err := mailAddr(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestMailAPI(t *testing.T) {
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.clip = newClipboard(h)
	h.approvals = newApprovals(h)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			io.WriteString(w, "ok")
		case "/api/version":
			io.WriteString(w, `{"version":"26.12.0"}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	mux := http.NewServeMux()
	h.mail.routes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	cookie := rec.Header().Get("Set-Cookie")
	do := func(method, path, body string, out any) int {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Cookie", cookie)
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if out != nil {
			_ = json.Unmarshal(w.Body.Bytes(), out)
		}
		return w.Code
	}
	var m map[string]any
	if do("GET", "/api/mail", "", &m) != 200 || m["app"] != "fastmail" || m["fmUrl"] != "" || m["up"] != nil {
		t.Fatalf("before setup: %v", m)
	}
	if do("PUT", "/api/mail/settings", `{"fmUrl":"javascript:x"}`, nil) != 400 {
		t.Fatal("accepted a bad address")
	}
	if do("PUT", "/api/mail/settings", `{"fmUrl":"`+srv.URL+`/","fmPublic":"https://mail.example.com"}`, nil) != 200 {
		t.Fatal("settings")
	}
	if do("GET", "/api/mail", "", &m) != 200 || m["up"] != true || m["version"] != "26.12.0" || m["open"] != "https://mail.example.com" {
		t.Fatalf("up: %v", m)
	}
	srv.Close()
	if do("GET", "/api/mail", "", &m) != 200 || m["up"] != false || !strings.Contains(m["problem"].(string), "can't reach it") {
		t.Fatalf("down: %v", m)
	}
	if err := h.setService("mail", false); err != nil {
		t.Fatal(err)
	}
	if do("GET", "/api/mail", "", nil) != 404 {
		t.Fatal("still answering while switched off")
	}
}
