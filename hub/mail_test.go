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
	for in, want := range map[string]string{"": "", "192.168.1.10:8190/": "http://192.168.1.10:8190", " https://mail.example.com/ ": "https://mail.example.com"} {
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
	if do("GET", "/api/mail", "", &m) != 200 || m["url"] != "" || m["up"] != nil {
		t.Fatalf("before setup: %v", m)
	}
	if do("PUT", "/api/mail/settings", `{"url":"javascript:x"}`, nil) != 400 {
		t.Fatal("accepted a bad address")
	}
	if do("PUT", "/api/mail/settings", `{"url":"`+srv.URL+`/","public":"https://mail.example.com"}`, nil) != 200 {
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

func TestMailNotify(t *testing.T) {
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.clip = newClipboard(h)
	h.approvals = newApprovals(h)
	mux := http.NewServeMux()
	h.mail.routes(mux)
	h.mail.noticeRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	cookie := rec.Header().Get("Set-Cookie")
	do := func(method, path, auth, body string, out any) int {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth == "" {
			r.Header.Set("Cookie", cookie)
			r.Header.Set("X-S71", "1")
		} else {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if out != nil {
			_ = json.Unmarshal(w.Body.Bytes(), out)
		}
		return w.Code
	}
	otp := `{"from":"Example <no-reply@example.com>","subject":"Your sign-in code","text":"Your verification code is 482913. It expires in 10 minutes."}`
	if c := do("POST", "/api/mail/notify", "s71m_nothing", otp, nil); c != 401 {
		t.Fatalf("no key set: %d", c)
	}
	var k struct{ Key string }
	if do("POST", "/api/mail/notify-key", "", "", &k) != 200 || !strings.HasPrefix(k.Key, "s71m_") {
		t.Fatalf("key: %v", k)
	}
	if st := h.store.Get().Mail; st.NotifyKey == "" || strings.Contains(st.NotifyKey, k.Key) {
		t.Fatal("the key must be stored only as a hash")
	}
	var m map[string]any
	if do("GET", "/api/mail", "", "", &m); m["notify"] != true {
		t.Fatalf("status: %v", m)
	}
	if c := do("POST", "/api/mail/notify", k.Key+"x", otp, nil); c != 401 {
		t.Fatalf("wrong key: %d", c)
	}
	var out struct{ Code bool }
	if c := do("POST", "/api/mail/notify", k.Key, otp, &out); c != 200 || !out.Code {
		t.Fatalf("code: %d %v", c, out)
	}
	items := h.clip.Items()
	if len(items) != 1 || items[0].Kind != "otp" || items[0].Code != "482913" || items[0].From != "S71 Mail" {
		t.Fatalf("clipboard: %+v", items)
	}
	plain := `{"from":"a@example.com","subject":"Lunch?","text":"See you at noon."}`
	if c := do("POST", "/api/mail/notify", k.Key, plain, &out); c != 200 || out.Code {
		t.Fatalf("plain: %d %v", c, out)
	}
	if len(h.clip.Items()) != 1 {
		t.Fatal("a message without a code must not reach the clipboard")
	}
	// The per-minute cap.
	for i := 0; i < mailNoticeMax; i++ {
		do("POST", "/api/mail/notify", k.Key, plain, nil)
	}
	if c := do("POST", "/api/mail/notify", k.Key, plain, nil); c != 429 {
		t.Fatalf("cap: %d", c)
	}
	if do("DELETE", "/api/mail/notify-key", "", "", nil) != 200 || do("POST", "/api/mail/notify", k.Key, otp, nil) != 401 {
		t.Fatal("turning the key off")
	}
}
