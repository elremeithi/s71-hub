package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*server, *http.ServeMux, string) {
	t.Helper()
	root := t.TempDir()
	s := &server{root: root, cache: t.TempDir(), flight: map[string]chan struct{}{}, secret: []byte("test-secret-test-secret-test-sec")}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sync/tree", s.auth(s.handleSyncTree))
	mux.HandleFunc("GET /api/sync/hash", s.auth(s.handleSyncHash))
	mux.HandleFunc("GET /api/sync/upload", s.auth(s.handleSyncOffset))
	mux.HandleFunc("PUT /api/sync/upload", s.write(s.handleSyncChunk))
	mux.HandleFunc("DELETE /api/sync/upload", s.write(s.handleSyncCancel))
	mux.HandleFunc("POST /api/sync/mkdir", s.write(s.handleMkdirAll))
	mux.HandleFunc("POST /api/sync/delete", s.write(s.handleSyncDelete))
	return s, mux, root
}

func do(t *testing.T, mux *http.ServeMux, method, url string, body []byte) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, url, bytes.NewReader(body))
	req.Header.Set("X-Shelf", "1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// upload sends b in chunks of size n, the way the app does.
func upload(t *testing.T, mux *http.ServeMux, dir, name, id string, b []byte, n int, mode string) map[string]any {
	t.Helper()
	q := fmt.Sprintf("/api/sync/upload?p=%s&name=%s&id=%s", dir, name, id)
	for off := 0; ; off += n {
		end := min(off+n, len(b))
		url := fmt.Sprintf("%s&offset=%d", q, off)
		if end == len(b) {
			url += fmt.Sprintf("&final=1&size=%d&sha256=%s&mtime=1700000000000&mode=%s", len(b), sum(b), mode)
		}
		code, out := do(t, mux, "PUT", url, b[off:end])
		if code != 200 {
			t.Fatalf("chunk at %d: %d %v", off, code, out)
		}
		if end == len(b) {
			return out
		}
	}
}

func TestSyncUploadNeverLosesServerFiles(t *testing.T) {
	_, mux, root := newTestServer(t)
	os.MkdirAll(filepath.Join(root, "Phone"), 0o755)
	os.WriteFile(filepath.Join(root, "Phone", "a.txt"), []byte("server"), 0o644)

	// A clash in keep mode gets a new name; the server file stays.
	out := upload(t, mux, "/Phone", "a.txt", "keep000001", []byte("phone"), 2, "keep")
	if out["path"] != "/Phone/a (2).txt" {
		t.Fatalf("keep mode path = %v", out["path"])
	}
	// Backup mode replaces it, moving the old file into .shelf-versions.
	out = upload(t, mux, "/Phone", "a.txt", "back000001", []byte("phone v2"), 3, "backup")
	if out["path"] != "/Phone/a.txt" {
		t.Fatalf("backup mode path = %v", out["path"])
	}
	got, _ := os.ReadFile(filepath.Join(root, "Phone", "a.txt"))
	vers, _ := filepath.Glob(filepath.Join(root, "Phone", versionsDir, "a~*.txt"))
	if string(got) != "phone v2" || len(vers) != 1 {
		t.Fatalf("after backup: %q, versions %v", got, vers)
	}
	if old, _ := os.ReadFile(vers[0]); string(old) != "server" {
		t.Fatalf("version holds %q", old)
	}
	// Identical content is recognised and not stored twice.
	out = upload(t, mux, "/Phone", "a.txt", "dupe000001", []byte("phone v2"), 100, "keep")
	if out["duplicate"] != true {
		t.Fatalf("duplicate not detected: %v", out)
	}
	// The listing hides versions and part files.
	_, tree := do(t, mux, "GET", "/api/sync/tree?p=/Phone", nil)
	files := tree["files"].([]any)
	if len(files) != 2 {
		t.Fatalf("tree files = %v", files)
	}
}

func TestSyncUploadResumesAndChecksContent(t *testing.T) {
	_, mux, root := newTestServer(t)
	data := bytes.Repeat([]byte("0123456789"), 1000)
	q := "/api/sync/upload?p=/New/Deep&name=f.bin&id=resume0001"
	if code, _ := do(t, mux, "PUT", q+"&offset=0", data[:4000]); code != 200 {
		t.Fatal("first chunk failed")
	}
	// A chunk at the wrong offset is refused with the right one.
	code, out := do(t, mux, "PUT", q+"&offset=10", data[10:20])
	if code != http.StatusConflict || out["offset"].(float64) != 4000 {
		t.Fatalf("wrong offset: %d %v", code, out)
	}
	if _, out := do(t, mux, "GET", q, nil); out["offset"].(float64) != 4000 {
		t.Fatalf("resume offset = %v", out)
	}
	// A wrong checksum discards the file.
	code, _ = do(t, mux, "PUT", fmt.Sprintf("%s&offset=4000&final=1&size=%d&sha256=%s", q, len(data), strings.Repeat("0", 64)), data[4000:])
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("bad checksum accepted: %d", code)
	}
	if _, err := os.Stat(filepath.Join(root, "New", "Deep", "f.bin")); err == nil {
		t.Fatal("file with bad checksum was kept")
	}
	out = upload(t, mux, "/New/Deep", "f.bin", "resume0002", data, 3000, "keep")
	if out["sha256"] != sum(data) {
		t.Fatalf("stored checksum %v", out["sha256"])
	}
	fi, _ := os.Stat(filepath.Join(root, "New", "Deep", "f.bin"))
	if fi.ModTime().UnixMilli() != 1700000000000 {
		t.Fatalf("mtime not kept: %v", fi.ModTime())
	}
}

func TestSyncTreeOfMissingFolder(t *testing.T) {
	_, mux, _ := newTestServer(t)
	_, out := do(t, mux, "GET", "/api/sync/tree?p=/Nope/Not/Here", nil)
	if out["exists"] != false {
		t.Fatalf("missing folder: %v", out)
	}
	if code, _ := do(t, mux, "POST", "/api/sync/mkdir", []byte(`{"path":"/Nope/Not/Here"}`)); code != 200 {
		t.Fatal("mkdir -p failed")
	}
	if _, out = do(t, mux, "GET", "/api/sync/tree?p=/Nope/Not/Here", nil); out["exists"] != true {
		t.Fatalf("after mkdir: %v", out)
	}
	if code, _ := do(t, mux, "GET", "/api/sync/tree?p=/../../etc", nil); code != 200 {
		// Cleaned to /etc inside the root: it simply does not exist there.
		t.Fatalf("traversal attempt: %d", code)
	}
}

func TestSyncChunkCutMidwayStillChecksOut(t *testing.T) {
	_, mux, root := newTestServer(t)
	data := bytes.Repeat([]byte("abcdefghij"), 5000) // 50000 bytes
	q := "/api/sync/upload?p=/Cut&name=v.mp4&id=cutmidway1"
	if code, _ := do(t, mux, "PUT", q+"&offset=0", data[:20000]); code != 200 {
		t.Fatal("first chunk failed")
	}
	// A dropped connection: some bytes of the next chunk reached the disk, but
	// the request never finished, so the saved checksum state does not cover them.
	part := filepath.Join(root, "Cut", ".shelf-part-cutmidway1")
	f, _ := os.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0)
	f.Write(data[20000:27000])
	f.Close()
	_, out := do(t, mux, "GET", q, nil)
	if out["offset"].(float64) != 27000 {
		t.Fatalf("resume offset = %v", out["offset"])
	}
	code, out := do(t, mux, "PUT", fmt.Sprintf("%s&offset=27000&final=1&size=%d&sha256=%s", q, len(data), sum(data)), data[27000:])
	if code != 200 || out["sha256"] != sum(data) {
		t.Fatalf("final after a cut chunk: %d %v", code, out)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "Cut", "v.mp4")); !bytes.Equal(got, data) {
		t.Fatal("stored file differs")
	}
}

func TestSyncCancelRemovesPart(t *testing.T) {
	s, mux, root := newTestServer(t)
	q := "/api/sync/upload?p=/C&name=x.bin&id=cancel0001"
	do(t, mux, "PUT", q+"&offset=0", []byte("partial"))
	if code, _ := do(t, mux, "DELETE", q, nil); code != 200 {
		t.Fatal("cancel failed")
	}
	if _, err := os.Stat(filepath.Join(root, "C", ".shelf-part-cancel0001")); err == nil {
		t.Fatal("part file left behind")
	}
	if _, err := os.Stat(s.statePath("cancel0001")); err == nil {
		t.Fatal("checksum state left behind")
	}
}

func TestSyncTreeWithNotePictures(t *testing.T) {
	s, mux, root := newTestServer(t)
	for _, p := range []string{"Notes/a.md", "Notes/.attachments.12/x.png", "Notes/.attachments.12/.hidden", "Notes/.other/y.txt", "Notes/.attachments./z.png", "Notes/.s71-trash/old/q.md"} {
		os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(p), 0o644)
	}
	paths := func(q string) string {
		code, out := do(t, mux, "GET", "/api/sync/tree?p=/Notes"+q, nil)
		if code != 200 || out["whole"] != true || out["trash"] != false {
			t.Fatalf("%d %v", code, out)
		}
		got := []string{}
		for _, f := range out["files"].([]any) {
			got = append(got, f.(map[string]any)["p"].(string))
		}
		return fmt.Sprint(got, out["pictures"])
	}
	if got := paths(""); got != "[a.md] false" {
		t.Error("without asking:", got)
	}
	if got := paths("&pictures=1"); got != "[.attachments.12/x.png a.md] true" {
		t.Error("with pictures:", got)
	}
	// The app may fetch and send one, though Shelf hides that folder.
	if _, _, err := s.resolve("/Notes/.attachments.12/x.png"); err != nil {
		t.Error(err)
	}
	for _, p := range []string{"/Notes/.other/y.txt", "/Notes/.attachments.12/.hidden", "/Notes/.attachments./z.png", "/Notes/.attachments.../x", "/Notes/.s71-trash/old/q.md"} {
		if _, _, err := s.resolve(p); err == nil {
			t.Error(p, "is open")
		}
	}
}

func TestSyncTreeSaysWhenItCouldNotReadAll(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	_, mux, root := newTestServer(t)
	os.MkdirAll(filepath.Join(root, "Notes", "closed"), 0o755)
	os.WriteFile(filepath.Join(root, "Notes", "closed", "a.md"), []byte("a"), 0o644)
	os.Chmod(filepath.Join(root, "Notes", "closed"), 0)
	defer os.Chmod(filepath.Join(root, "Notes", "closed"), 0o755)
	if _, out := do(t, mux, "GET", "/api/sync/tree?p=/Notes", nil); out["whole"] != false {
		t.Error(out)
	}
}

func TestSyncDelete(t *testing.T) {
	s, mux, root := newTestServer(t)
	del := func(p string, size, mtime int64, folders int) (int, map[string]any) {
		b, _ := json.Marshal(map[string]any{"path": p, "size": size, "mtime": mtime, "folders": folders})
		return do(t, mux, "POST", "/api/sync/delete", b)
	}
	put := func(p string) int64 {
		os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte("text"), 0o644)
		fi, _ := os.Stat(filepath.Join(root, p))
		return fi.ModTime().UnixMilli()
	}
	there := func(p string) bool { _, err := os.Lstat(filepath.Join(root, p)); return err == nil }

	at := put("Notes/Trip/a.md")
	if code, out := del("/Notes/Trip/a.md", 4, at, 9); code != 409 || !there("Notes/Trip/a.md") {
		t.Fatal("deleted without a trash", code, out)
	}
	s.trash = newTrash(root, 30)
	if _, out := do(t, mux, "GET", "/api/sync/tree?p=/Notes", nil); out["trash"] != true {
		t.Error("the list doesn't say there is a trash", out)
	}
	for name, x := range map[string]struct{ size, at int64 }{"another size": {5, at}, "changed since": {4, at - 60_000}} {
		if code, out := del("/Notes/Trip/a.md", x.size, x.at, 9); code != 409 || !there("Notes/Trip/a.md") {
			t.Error(name, code, out)
		}
	}
	if code, out := del("/Notes/Trip", 4, at, 0); code != 409 || !there("Notes/Trip") {
		t.Error("a folder went", code, out)
	}
	os.Symlink("a.md", filepath.Join(root, "Notes/Trip/link.md"))
	if code, out := del("/Notes/Trip/link.md", 4, at, 0); code != 409 || !there("Notes/Trip/link.md") {
		t.Error("a link went", code, out)
	}
	os.Remove(filepath.Join(root, "Notes/Trip/link.md"))
	for _, p := range []string{"/", "/Notes/../..", "/Notes/.shelf-versions", "/Notes/.s71-trash/x"} {
		if code, _ := del(p, 4, at, 0); code == 200 {
			t.Error(p, "was accepted")
		}
	}

	// One of two in a folder: the folder stays, also if the phone says it's gone there.
	at2 := put("Notes/Trip/b.md")
	code, out := del("/Notes/Trip/a.md", 4, at+1500, 1)
	if id, _ := out["trash"].(string); code != 200 || id == "" || there("Notes/Trip/a.md") || !there("Notes/Trip/b.md") {
		t.Fatal(code, out)
	}
	if list := s.trash.list(); len(list) != 1 || list[0].Name != "a.md" || list[0].From != "/Notes/Trip" {
		t.Errorf("in the trash: %+v", list)
	}
	// The last one: its folder goes too, but only as many as the phone says, and not "Notes".
	if code, out := del("/Notes/Trip/b.md", 4, at2, 1); code != 200 || there("Notes/Trip") || !there("Notes") {
		t.Error(code, out)
	}
	at = put("Notes/Kept/c.md")
	if code, out := del("/Notes/Kept/c.md", 4, at, 0); code != 200 || there("Notes/Kept/c.md") || !there("Notes/Kept") {
		t.Error("a folder the phone still has went", code, out)
	}
	if code, _ := del("/Notes/Kept/c.md", 4, at, 0); code != 200 {
		t.Error("gone already should be fine", code)
	}
	s.readonly = true
	if code, _ := del("/Notes/Kept/c.md", 4, at, 0); code != 403 {
		t.Error("on a read-only server", code)
	}
}
