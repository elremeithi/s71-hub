package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfficeUpload(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SHELF_ROOT", root)
	os.Mkdir(filepath.Join(root, "Work"), 0700)
	h, _, _, cookie := loginEnv(t)
	o := newOffice(h)
	h.office = o
	apps := filepath.Join(o.dir(), "apps")
	for _, a := range officeApps {
		dir := filepath.Join(apps, "fixture", a.ID)
		os.MkdirAll(dir, 0700)
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(fmt.Sprintf(`<script>const id=%q;addEventListener("message",e=>{if(e.data.type===id+":open")document.body.textContent=e.data.name+" "+e.data.bytes.byteLength});parent.postMessage({type:id+":ready"},location.origin)</script>`, a.ID)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(apps, "current"), []byte("fixture"), 0600)
	m := http.NewServeMux()
	h.mux = m
	o.routes(m)
	h.piecesRoutes(m)
	for _, tc := range []struct {
		name         string
		auth, header bool
		size         int64
		want         int
	}{
		{"a.docx", false, true, 1, 401}, {"a.docx", true, false, 1, 403}, {"../a.docx", true, true, 1, 400}, {"a.xlsm", true, true, 1, 400}, {"a.docx", true, true, officeUploadLimit + 1, 413}, {"a.docx", true, true, 1, 400}, {"a.docx&dir=../escape", true, true, 1, 400}} {
		r := httptest.NewRequest("POST", "/api/office/upload?name="+tc.name, strings.NewReader("x"))
		r.ContentLength = tc.size
		if tc.auth {
			r.AddCookie(cookie)
		}
		if tc.header {
			r.Header.Set("X-S71", "1")
		}
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%+v got %d %s", tc, w.Code, w.Body.String())
		}
	}
	if os.Getenv("TEST_BROWSER") == "" {
		return
	}
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><main></main><div id="toast"></div>`)
	})
	m.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"user":"fixture"}`) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { r.AddCookie(cookie); m.ServeHTTP(w, r) }))
	defer srv.Close()
	if b, e := exec.Command("python3", "../tests/office_upload_ui.py", srv.URL).CombinedOutput(); e != nil {
		t.Fatalf("%s %s", e, b)
	}
}

func TestOfficeUploadAccounts(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SHELF_ROOT", root)
	h, m, owner := pplEnv(t)
	accounts := pplCase{t, m}
	apps := filepath.Join(h.office.dir(), "apps")
	editor := filepath.Join(apps, "fixture", "wordcraft")
	os.MkdirAll(editor, 0700)
	os.WriteFile(filepath.Join(editor, "index.html"), []byte("fixture"), 0600)
	os.WriteFile(filepath.Join(apps, "current"), []byte("fixture"), 0600)
	_, key := accounts.invite(owner, "reader1", "office")
	first := accounts.join(key, "dummy-example-123")
	_, key = accounts.invite(owner, "reader2", "office")
	second := accounts.join(key, "dummy-example-456")
	_, key = accounts.invite(owner, "reader3", "timeline")
	denied := accounts.join(key, "dummy-example-789")
	doc := func(extra string) []byte {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		item, _ := w.Create("[Content_Types].xml")
		fmt.Fprint(item, `<Types><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`)
		item, _ = w.Create("word/document.xml")
		fmt.Fprint(item, "<document/>")
		if extra != "" {
			item, _ = w.Create(extra)
			fmt.Fprint(item, "bad")
		}
		w.Close()
		return b.Bytes()
	}
	ask := func(c *http.Cookie, method, path string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/office/"+path, bytes.NewReader(body))
		r.AddCookie(c)
		r.Header.Set("X-S71", "1")
		r.RemoteAddr = "192.168.1.30:3211"
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		return w
	}
	const upload = "upload?name=test.docx"
	const get = "file?path=test.docx"
	for _, bad := range []string{"../other", "word/vbaProject.bin", "word/activeX/a", "WORD/DOCUMENT.XML"} {
		if w := ask(first, "POST", upload, doc(bad)); w.Code != 400 {
			t.Fatalf("invalid package %d %s", w.Code, w.Body)
		}
	}
	if w := ask(denied, "POST", upload, doc("")); w.Code != 403 && w.Code != 404 {
		t.Fatalf("grant %d", w.Code)
	}
	data := doc("")
	if w := ask(first, "POST", upload, data); w.Code != 201 {
		t.Fatalf("save %d %s", w.Code, w.Body)
	}
	if w := ask(first, "GET", get, nil); w.Code != 200 || !bytes.Equal(data, w.Body.Bytes()) {
		t.Fatalf("read %d", w.Code)
	}
	if w := ask(second, "GET", get, nil); w.Code == 200 {
		t.Fatal("cross-account document")
	}
	if w := ask(second, "POST", upload, data); w.Code != 201 || !strings.Contains(w.Body.String(), `"path":"test.docx"`) {
		t.Fatalf("collision between accounts %d %s", w.Code, w.Body)
	}
}
