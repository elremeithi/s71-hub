package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func officePackage(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, b := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write(b)
	}
	_ = tw.Close()
	_ = zw.Close()
	return buf.Bytes()
}

type officeCall struct {
	t *testing.T
	o *Office
	s *Session
}

func (c officeCall) do(fn func(http.ResponseWriter, *http.Request, *Session), method, url string, body []byte, out any) (int, http.Header) {
	c.t.Helper()
	r := httptest.NewRequest(method, url, bytes.NewReader(body))
	w := httptest.NewRecorder()
	fn(w, r, c.s)
	if out != nil {
		_ = json.Unmarshal(w.Body.Bytes(), out)
	}
	return w.Code, w.Header()
}

func TestOfficeInstallAndServe(t *testing.T) {
	h := testHub(t)
	o := h.office
	wasm := bytes.Repeat([]byte("\x00asm-test-"), 10000) // > 32 KB: stored compressed
	pkg := officePackage(t, map[string][]byte{
		"./wordcraft/index.html":           []byte("<html>WordCraft</html>"),
		"./wordcraft/wordcraft-ab_bg.wasm": wasm,
		"./fonts/Amiri-Regular.ttf":        []byte("font"),
		"./fonts/OFL-amiri.txt":            []byte("licence"),
		"./versions.json":                  []byte(`{"wordcraft":{"version":"0.22.0"}}`),
	})
	_ = os.MkdirAll(o.dir(), 0o755)
	if err := os.WriteFile(filepath.Join(o.dir(), "office-apps.tar.gz"), pkg, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := o.install(); err != nil {
		t.Fatal(err)
	}
	tag, dir := o.installed()
	if tag == "" || dir == "" {
		t.Fatal("not installed")
	}
	if _, err := os.Stat(filepath.Join(dir, "wordcraft", "wordcraft-ab_bg.wasm.gz")); err != nil {
		t.Fatal("the wasm should be kept compressed")
	}
	serve := func(path, enc string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.SetPathValue("rest", strings.TrimPrefix(path, "/office/app/"))
		if enc != "" {
			r.Header.Set("Accept-Encoding", enc)
		}
		w := httptest.NewRecorder()
		o.serveApp(w, r)
		return w
	}
	w := serve("/office/app/wordcraft/wordcraft-ab_bg.wasm", "gzip, br")
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Content-Type") != "application/wasm" ||
		!strings.Contains(w.Header().Get("Content-Security-Policy"), "connect-src 'self'") {
		t.Fatalf("wasm: %d %v", w.Code, w.Header())
	}
	zr, _ := gzip.NewReader(w.Body)
	if got, _ := io.ReadAll(zr); !bytes.Equal(got, wasm) {
		t.Fatal("compressed wasm differs")
	}
	if w := serve("/office/app/wordcraft/wordcraft-ab_bg.wasm", ""); !bytes.Equal(w.Body.Bytes(), wasm) {
		t.Fatal("a browser without gzip gets the plain file")
	}
	if w := serve("/office/app/wordcraft/index.html", "gzip"); w.Code != 200 || !strings.Contains(w.Body.String(), "WordCraft") || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("index: %d %s", w.Code, w.Body)
	}
	if w := serve("/office/app/../apps/current", ""); w.Code == 200 && strings.Contains(w.Body.String(), "office-") {
		t.Fatal("served a file outside the apps")
	}
	// a package that points outside its folder is refused
	bad := officePackage(t, map[string][]byte{"../../evil.txt": []byte("x")})
	if err := officeUnpack(bytes.NewReader(bad), filepath.Join(t.TempDir(), "x")); err == nil {
		// path.Clean("/../../evil.txt") is "/evil.txt": inside; check nothing escaped
		if _, err := os.Stat(filepath.Join(filepath.Dir(t.TempDir()), "evil.txt")); err == nil {
			t.Fatal("wrote outside the folder")
		}
	}
	// the overview names the version
	var ov struct {
		Installed string
		Apps      []map[string]any
		Fonts     []string
	}
	officeCall{t, o, &Session{ID: "s1"}}.do(o.apiOverview, "GET", "/api/office", nil, &ov)
	if ov.Installed != tag || ov.Apps[0]["version"] != "0.22.0" || ov.Apps[0]["installed"] != true || ov.Apps[1]["installed"] != false ||
		len(ov.Fonts) != 1 || ov.Fonts[0] != "Amiri-Regular.ttf" {
		t.Fatalf("%+v", ov)
	}
}

func TestOfficeDocuments(t *testing.T) {
	h := testHub(t)
	o := h.office
	root := t.TempDir()
	t.Setenv("SHELF_ROOT", root)
	_ = os.MkdirAll(filepath.Join(root, "Work", ".hidden"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "Work", "Report.docx"), []byte("v1"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "Work", "notes.zip"), []byte("z"), 0o644)
	a := officeCall{t, o, &Session{ID: "a"}}

	var list struct {
		Folders []string
		Files   []map[string]any
	}
	a.do(o.apiList, "GET", "/api/office/list?path=Work", nil, &list)
	if len(list.Files) != 1 || list.Files[0]["app"] != "wordcraft" || len(list.Folders) != 0 {
		t.Fatalf("list: %+v", list)
	}
	for _, p := range []string{"../etc/passwd", "Work/.hidden/x.docx", ".x.docx"} {
		if code, _ := a.do(o.apiGetFile, "GET", "/api/office/file?path="+p, nil, nil); code != 400 && code != 404 {
			t.Fatalf("%s: %d", p, code)
		}
	}
	code, hd := a.do(o.apiGetFile, "GET", "/api/office/file?path=Work/Report.docx", nil, nil)
	ver := hd.Get("X-Office-Version")
	if code != 200 || ver == "" {
		t.Fatal("get")
	}
	// someone else saves meanwhile: the stale save is refused
	time.Sleep(10 * time.Millisecond)
	_ = os.WriteFile(filepath.Join(root, "Work", "Report.docx"), []byte("v2 by another"), 0o644)
	if code, _ := a.do(o.apiPutFile, "PUT", "/api/office/file?path=Work/Report.docx&version="+ver, []byte("mine"), nil); code != 409 {
		t.Fatalf("stale save: %d", code)
	}
	_, hd = a.do(o.apiGetFile, "GET", "/api/office/file?path=Work/Report.docx", nil, nil)
	var put struct{ Version string }
	if code, _ := a.do(o.apiPutFile, "PUT", "/api/office/file?path=Work/Report.docx&version="+hd.Get("X-Office-Version"), []byte("v3"), &put); code != 200 || put.Version == "" {
		t.Fatalf("save: %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "Work", "Report.docx")); string(b) != "v3" {
		t.Fatal(string(b))
	}
	// the content before the save was kept
	var vs struct{ Versions []map[string]any }
	a.do(o.apiVersions, "GET", "/api/office/versions?path=Work/Report.docx", nil, &vs)
	if len(vs.Versions) != 1 {
		t.Fatalf("versions: %+v", vs)
	}
	id := vs.Versions[0]["id"].(string)
	if code, _ := a.do(o.apiRestore, "POST", "/api/office/versions/restore?path=Work/Report.docx&id="+id, nil, nil); code != 200 {
		t.Fatal("restore")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "Work", "Report.docx")); string(b) != "v2 by another" {
		t.Fatal("restored: " + string(b))
	}
	a.do(o.apiVersions, "GET", "/api/office/versions?path=Work/Report.docx", nil, &vs)
	if len(vs.Versions) != 2 {
		t.Fatalf("after restore: %d versions", len(vs.Versions))
	}
	if code, _ := a.do(o.apiRestore, "POST", "/api/office/versions/restore?path=Work/Report.docx&id=../../x", nil, nil); code != 404 {
		t.Fatal("a bad version id")
	}
	// only the last 10 are kept
	for i := 0; i < 14; i++ {
		_, hd = a.do(o.apiGetFile, "GET", "/api/office/file?path=Work/Report.docx", nil, nil)
		time.Sleep(2 * time.Millisecond)
		a.do(o.apiPutFile, "PUT", "/api/office/file?path=Work/Report.docx&version="+hd.Get("X-Office-Version"), []byte{byte('a' + i)}, nil)
	}
	a.do(o.apiVersions, "GET", "/api/office/versions?path=Work/Report.docx", nil, &vs)
	if len(vs.Versions) != officeVersions {
		t.Fatalf("kept %d versions", len(vs.Versions))
	}
	// new files never overwrite
	var nf struct{ Path, Name, Version string }
	a.do(o.apiNewFile, "POST", "/api/office/file?dir=Work&name=Report.docx", []byte("new"), &nf)
	if nf.Name != "Report (2).docx" || nf.Path != "Work/Report (2).docx" || nf.Version == "" {
		t.Fatalf("new: %+v", nf)
	}
	if code, _ := a.do(o.apiNewFile, "POST", "/api/office/file?dir=../x&name=a.docx", []byte("x"), nil); code != 400 {
		t.Fatal("new file outside Shelf")
	}
	if code, _ := a.do(o.apiNewFile, "POST", "/api/office/file?dir=Work&name=a.docx", nil, nil); code != 400 {
		t.Fatal("an empty save")
	}
	des, _ := os.ReadDir(filepath.Join(root, "Work"))
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".office-") {
			t.Fatal("a temporary file was left: " + de.Name())
		}
	}
	// two people with the file open see each other
	b := officeCall{t, o, &Session{ID: "b"}}
	var lk struct{ Others []map[string]any }
	a.do(o.apiLock, "POST", "/api/office/lock?path=Work/Report.docx&tab=1", nil, &lk)
	if len(lk.Others) != 0 {
		t.Fatal("alone")
	}
	b.do(o.apiLock, "POST", "/api/office/lock?path=Work/Report.docx&tab=9", nil, &lk)
	if len(lk.Others) != 1 {
		t.Fatalf("others: %+v", lk)
	}
	b.do(o.apiUnlock, "DELETE", "/api/office/lock?path=Work/Report.docx&tab=9", nil, nil)
	a.do(o.apiLock, "POST", "/api/office/lock?path=Work/Report.docx&tab=1", nil, &lk)
	if len(lk.Others) != 0 {
		t.Fatal("b closed it")
	}
	o.nowFunc = func() time.Time { return time.Now().Add(5 * time.Minute) } // a tab that stopped answering
	b.do(o.apiLock, "POST", "/api/office/lock?path=Work/Report.docx&tab=9", nil, &lk)
	if len(lk.Others) != 0 {
		t.Fatal("a stale lock should expire")
	}
}
