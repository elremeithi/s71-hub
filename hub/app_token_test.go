package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// An app's token does what the apps do, and nothing else: not even read a list of backups.
func TestAppTokenLimits(t *testing.T) {
	h, _, _, cookie := loginEnv(t)
	h.backups = newBackups(h)
	mux := http.NewServeMux()
	h.backups.routes(mux)
	h.loginRoutes(mux)
	h.approvalRoutes(mux)
	h.serviceRoutes(mux)
	file := filepath.Join(h.cfg.BackupDir, "b.zip")
	if err := os.WriteFile(file, []byte("the hub's settings"), 0o600); err != nil {
		t.Fatal(err)
	}
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Phone", "android")
	do := func(method, path, body string, app bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-S71", "1")
		if app {
			r.Header.Set("Authorization", "Bearer "+tok)
		} else {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for _, c := range [][3]string{
		{"GET", "/api/backups", ""}, {"GET", "/api/backups/file/b.zip", ""}, {"HEAD", "/api/backups/file/b.zip", ""}, {"DELETE", "/api/backups/file/b.zip", ""},
		{"PUT", "/api/backups/settings", "{}"}, {"POST", "/api/backups/upload", "x"}, {"POST", "/api/restore", "{}"},
		{"GET", "/api/login/settings", ""}, {"PUT", "/api/login/settings", "{}"}, {"PUT", "/api/approvals/settings", "{}"},
		{"PUT", "/api/services/office", `{"on":false}`},
	} {
		if w := do(c[0], c[1], c[2], true); w.Code != 403 || strings.Contains(w.Body.String(), "settings") {
			t.Errorf("%s %s with an app token: %d %s", c[0], c[1], w.Code, w.Body)
		}
	}
	if _, err := os.Stat(file); err != nil {
		t.Error("an app token deleted a backup")
	}
	if len(h.store.Get().Off) != 0 {
		t.Error("an app token switched a service off")
	}
	for _, p := range []string{"/api/approvals", "/api/login/requests"} {
		if w := do("GET", p, "", true); w.Code != 200 {
			t.Errorf("GET %s with an app token: %d %s", p, w.Code, w.Body)
		}
	}
	if w := do("GET", "/api/backups/file/b.zip", "", false); w.Code != 200 || w.Body.String() != "the hub's settings" {
		t.Errorf("a signed-in browser can't download a backup: %d", w.Code)
	}
}

// Every hub call in the apps' own code is one their token is good for.
func TestAppTokenCoversTheApps(t *testing.T) {
	for _, c := range [][2]string{
		{"POST", "/api/app/logout"}, {"POST", "/api/app/unlock-key"},
		{"GET", "/api/clip"}, {"POST", "/api/clip"}, {"GET", "/api/clip/stream"}, {"POST", "/api/clip/image?source=x"}, {"GET", "/api/clip/image/ab12"},
		{"GET", "/api/share/targets"}, {"GET", "/api/share/shelf/folders?path=%2Fa"}, {"POST", "/api/share/shelf?dir=a&name=b"}, {"POST", "/api/share/flowchat?name=b"},
		{"GET", "/api/approvals"}, {"POST", "/api/approvals/ab12"}, {"POST", "/api/approvals/panic"}, {"POST", "/api/timeline/points"},
	} {
		if !appMay(httptest.NewRequest(c[0], c[1], nil)) {
			t.Errorf("%s %s is refused", c[0], c[1])
		}
	}
	for _, p := range []string{"/api/clip/../backups", "/api/clip/image/../../backups", "/api//backups", "/api/clip/settings", "/api/me", "/", "/app/shelf/"} {
		if appMay(httptest.NewRequest("GET", p, nil)) {
			t.Errorf("GET %s is allowed", p)
		}
	}
	// The Windows app is in this repository, so a call added there without adding it here is caught.
	src, err := os.ReadFile("../desktop/core/client.go")
	if err != nil {
		t.Skip(err)
	}
	n := 0
	for _, m := range regexp.MustCompile(`"(/api/[a-z/-]+)`).FindAllStringSubmatch(string(src), -1) {
		if m[1] == "/api/app/login" { // before it has a token
			continue
		}
		n++
		p := m[1]
		if strings.HasSuffix(p, "/") {
			p += "ab12"
		} else if p == "/api/pieces" { // where the sender of files begins its addresses
			p += "/start"
		}
		if !appMay(httptest.NewRequest("GET", p, nil)) && !appMay(httptest.NewRequest("POST", p, nil)) {
			t.Errorf("the Windows app calls %s, which its token isn't good for", m[1])
		}
	}
	if n < 5 {
		t.Errorf("found only %d calls in the Windows app", n)
	}
}
