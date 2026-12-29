package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	list := request("/api/pdfcraft/list", 200)
	if !strings.Contains(list, "Invoice.PDF") || strings.Contains(list, "Notes.docx") {
		t.Fatal(list)
	}
	request("/api/pdfcraft/file?path=Notes.docx", 400)
	request("/api/pdfcraft/file?path=Invoice.PDF", 200)
	if h.office.versionsDir(filepath.Join(root, "Invoice.PDF")) != h.pdfcraft.versionsDir(filepath.Join(root, "Invoice.PDF")) {
		t.Fatal("PDF history moved")
	}
	t.Setenv("ENABLE_OFFICE", "true")
	request("/api/office/file?path=Invoice.PDF", 400)
	list = request("/api/office/list", 200)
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
