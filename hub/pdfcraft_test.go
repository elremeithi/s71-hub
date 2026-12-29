package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPDFCraftIndependent(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SHELF_ROOT", root)
	t.Setenv("ENABLE_OFFICE", "false")
	t.Setenv("ENABLE_PDFCRAFT", "true")
	h, handler, cookie := pplEnv(t)
	for _, name := range []string{"Invoice.PDF", "Notes.docx"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	request := func(path string, status int) string {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d, want %d", path, w.Code, status)
		}
		return w.Body.String()
	}
	request("/api/office", 404)
	request("/pdfcraft/edit?path=Invoice.PDF", 200)
	request("/api/pdfcraft/list", 404)
	request("/api/pdfcraft/file?path=Invoice.PDF", 404)
	if h.office.versionsDir(filepath.Join(root, "Invoice.PDF")) != h.pdfcraft.versionsDir(filepath.Join(root, "Invoice.PDF")) {
		t.Fatal("PDF history moved")
	}
	t.Setenv("ENABLE_OFFICE", "true")
	request("/api/office/file?path=Invoice.PDF", 400)
	list := request("/api/office/list", 200)
	if strings.Contains(list, "Invoice.PDF") || !strings.Contains(list, "Notes.docx") {
		t.Fatal(list)
	}
	t.Setenv("ENABLE_PDFCRAFT", "false")
	request("/api/pdfcraft/list", 404)
	request("/pdfcraft/edit?path=Invoice.PDF", 404)
	request("/api/office", 200)
}

func TestPDFCraftUpgrade(t *testing.T) {
	h := testHub(t)
	old := filepath.Join(h.office.dir(), "apps", "old", "pdfcraft")
	if err := os.MkdirAll(old, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path string, b []byte) {
		t.Helper()
		if err := os.WriteFile(path, b, 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(old, "index.html"), []byte("old PDF editor"))
	write(filepath.Join(h.office.dir(), "apps", "current"), []byte("old"))
	pkg := officePackage(t, map[string][]byte{"./pdfcraft/index.html": []byte("new PDF editor"), "./wordcraft/index.html": []byte("Word")})
	for _, o := range []*Office{h.office, h.pdfcraft} {
		write(filepath.Join(o.dir(), o.packageName()), pkg)
		if err := o.install(); err != nil {
			t.Fatal(err)
		}
		_, folder := h.pdfcraft.installed()
		b, err := os.ReadFile(filepath.Join(folder, "pdfcraft", "index.html"))
		if err != nil || (o == h.office && string(b) != "old PDF editor") || (o == h.pdfcraft && string(b) != "new PDF editor") {
			t.Fatalf("%s: %s %v", o.service, b, err)
		}
		_, installed := o.installed()
		other := "pdfcraft"
		if o == h.pdfcraft {
			other = "wordcraft"
		}
		if _, err := os.Stat(filepath.Join(installed, other)); !os.IsNotExist(err) {
			t.Fatalf("%s included %s", o.service, other)
		}
	}
}

func TestPDFLease(t *testing.T) {
	t.Setenv("ENABLE_PDFCRAFT", "true")
	h, handler, cookie := pplEnv(t)
	o := h.pdfcraft
	a, b := &Session{ID: "one"}, &Session{ID: "two"}
	req := func(s *Session, method, id string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/pdfcraft/session?mode=normal", strings.NewReader("%PDF-1.7\n"))
		r.Header.Set("X-PDF-Session", id)
		w := httptest.NewRecorder()
		if method == "PUT" {
			o.pdfSave(w, r, s)
		} else {
			o.pdfSession(w, r, s)
		}
		if w.Code != status {
			t.Fatalf("%s got %d expected %d", method, w.Code, status)
		}
		var result struct{ ID string }
		_ = json.Unmarshal(w.Body.Bytes(), &result)
		return result.ID
	}
	normal := req(a, "POST", "", 200)
	req(b, "PUT", normal, 403)
	req(b, "DELETE", normal, 404)
	req(a, "PUT", normal, 204)
	req(a, "PUT", normal, 204)
	req(a, "DELETE", normal, 204)
	req(a, "PUT", normal, 403)
	r := httptest.NewRequest("POST", "/api/pdfcraft/session", nil)
	r.Header.Set("X-S71", "1")
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var v struct {
		ID      string
		Private bool
	}
	if json.Unmarshal(w.Body.Bytes(), &v) != nil || !v.Private || v.ID == "" {
		t.Fatalf("private lease %d", w.Code)
	}
	owner := h.auth.Quiet(r)
	req(owner, "PUT", v.ID, 403)
	req(owner, "POST", v.ID, 204)
	logout := httptest.NewRequest("POST", "/api/logout", nil)
	logout.AddCookie(cookie)
	logout.Header.Set("X-S71", "1")
	handler.ServeHTTP(httptest.NewRecorder(), logout)
	req(owner, "POST", v.ID, 404)
	expired := req(a, "POST", "", 200)
	o.mu.Lock()
	o.pdfSessions[expired].expires = time.Now().Add(-time.Minute)
	o.mu.Unlock()
	req(a, "POST", expired, 404)
	req(a, "PUT", expired, 403)
	o.closePDF(a.ID)
	files, _ := filepath.Glob(filepath.Join(o.dir(), "documents", "*", "*"))
	if len(files) != 2 || filepath.Base(filepath.Dir(files[0])) != normal {
		t.Fatal(files)
	}
}

func TestPDFGuestOnly(t *testing.T) {
	t.Setenv("ENABLE_PDFCRAFT", "true")
	h, _, cookie := pplEnv(t)
	dir := filepath.Join(h.pdfcraft.dir(), "apps")
	if err := os.MkdirAll(filepath.Join(dir, "test", "pdfcraft"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"current": "test", "test/pdfcraft/index.html": "viewer", "test/versions.json": "sensitive"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	g := h.pdfcraft.guestPDF()
	check := func(host, method, p string, code int) {
		t.Helper()
		r := httptest.NewRequest(method, p, nil)
		r.Host = host
		r.AddCookie(cookie)
		r.Header.Set("X-Forwarded-Host", "hub.s71nas.com")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != code || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "sensitive") {
			t.Fatalf("%s %s %d", host, p, w.Code)
		}
		if code == 200 && p == "/" && !strings.Contains(w.Body.String(), `data-guest="true"`) {
			t.Fatal("not private")
		}
	}
	check(pdfGuestHost, "GET", "/", 200)
	check(pdfGuestHost, "GET", "/pdfcraft/app/pdfcraft/index.html", 200)
	check(pdfGuestHost, "POST", "/", 404)
	for _, path := range []string{"preview", "execute", "resume", "auto", "pause", "stop", "abort", "disarm"} {
		check(pdfGuestHost, "POST", "/api/arraypilot/"+path, 404)
	}
	for _, host := range []string{"hub.s71nas.com", "localhost", "pdf.s71nas.com.attacker.invalid", pdfGuestHost} {
		if host != pdfGuestHost {
			check(host, "GET", "/", 404)
		}
		for _, p := range []string{"/login", "/api/arraypilot/dashboard", "/api/arraypilot/history", "/api/me", "/api/pdfcraft/list", "/api/pdfcraft/save", "/api/pieces/read", "/app/shelf/", "/pdfcraft/edit", "/pdfcraft/app/versions.json", "/pdfcraft/app/pdfcraft/%2e%2e/versions.json", "/pdfcraft/app/pdfcraft/../../api/me", "//api/me"} {
			check(host, "GET", p, 404)
		}
	}
}

func TestGuestPDFVirtualHost(t *testing.T) {
	t.Setenv("ENABLE_PDFCRAFT", "true")
	h, _, cookie := pplEnv(t)
	handler := h.pdfcraft.withGuestPDF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(202)
	}))
	check := func(host, path string, want int) {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.Host = host
		r.Header.Set("X-Forwarded-Host", "hub.s71nas.com")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Location") != "" {
			t.Fatalf("%s %s: %d", host, path, w.Code)
		}
		if want == 200 && !strings.Contains(w.Body.String(), `data-guest="true"`) {
			t.Fatal("expected private-only editor")
		}
	}
	for _, host := range []string{pdfGuestHost, "PDF.S71NAS.COM:443", pdfGuestHost + ".", pdfGuestHost + ":8080"} {
		for _, p := range []string{"/login", "/api/arraypilot/dashboard", "/api/arraypilot/history", "/api/me", "/api/panic", "/api/pdfcraft/session", "/api/pdfcraft/save", "/app/shelf/", "/healthz", "/pdfcraft/edit", "/assets/hub.js", "/pdfcraft/app/pdfcraft/../../../api/me"} {
			check(host, p, 404)
		}
	}
	check(pdfGuestHost, "/", 200)
	check("hub.s71nas.com", "/api/me", 202)
	check("localhost:8080", "/healthz", 202)
	t.Setenv("ENABLE_PDFCRAFT", "false")
	check(pdfGuestHost, "/", 404)
}
