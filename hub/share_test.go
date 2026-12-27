package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestShareToShelfAndFlowchat(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SHELF_ROOT", root)
	os.MkdirAll(filepath.Join(root, "Photos", "2026"), 0o755)
	os.MkdirAll(filepath.Join(root, ".hidden"), 0o755)
	h := testHub(t)
	h.cfg.Secret = "s3cret"
	for _, id := range []string{"shelf", "flowchat"} {
		if p := h.apps.Get(id); p != nil {
			p.def.on.Store(true)
		}
	}
	sess := &Session{ID: "sess1", Device: "Pixel 8 (Shelf)", App: true}
	call := func(fn func(http.ResponseWriter, *http.Request, *Session), method, target, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		w := httptest.NewRecorder()
		fn(w, r, sess)
		return w
	}
	w := call(h.apiShelfFolders, "GET", "/api/share/shelf/folders", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"Photos"`) || strings.Contains(w.Body.String(), "hidden") {
		t.Fatalf("folders: %d %s", w.Code, w.Body.String())
	}
	if w := call(h.apiShelfFolders, "GET", "/api/share/shelf/folders?path=Photos", ""); !strings.Contains(w.Body.String(), `"2026"`) {
		t.Fatalf("sub folders: %s", w.Body.String())
	}
	for i := 0; i < 2; i++ {
		if w := call(h.apiShareShelf, "POST", "/api/share/shelf?dir=Photos/2026&name=cat.jpg", "jpegdata"); w.Code != 200 {
			t.Fatalf("save: %d %s", w.Code, w.Body.String())
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, "Photos", "2026", "cat (2).jpg")); string(b) != "jpegdata" {
		t.Fatal("a second file with the same name must not overwrite the first")
	}
	for _, bad := range []string{"../x", ".hidden", "Photos/../../x"} {
		if w := call(h.apiShareShelf, "POST", "/api/share/shelf?dir="+bad+"&name=a.txt", "x"); w.Code == 200 {
			t.Fatalf("saved into %q", bad)
		}
	}
	if w := call(h.apiShareShelf, "POST", "/api/share/shelf?dir=&name=../../evil.txt", "x"); w.Code != 200 {
		t.Fatalf("name: %d", w.Code)
	} else if _, err := os.Stat(filepath.Join(root, "_.._evil.txt")); err != nil {
		t.Fatal("a name with slashes must become a plain name in the folder")
	}

	// Flowchat gets the message as the phone's own session
	var got http.Header
	var gotBody, gotPath string
	fc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, gotPath = r.Header.Clone(), r.URL.RequestURI()
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(201)
		w.Write([]byte(`{"id":"1"}`))
	}))
	defer fc.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(fc.URL, "http://"))
	h.apps.Get("flowchat").def.Port, _ = strconv.Atoi(port)
	if w := call(h.apiShareFlowchat, "POST", "/api/share/flowchat", `{"text":"hello"}`); w.Code != 201 {
		t.Fatalf("flowchat: %d %s", w.Code, w.Body.String())
	}
	var m map[string]string
	json.Unmarshal([]byte(gotBody), &m)
	if gotPath != "/api/messages" || m["text"] != "hello" || got.Get("X-S71-Hub") != "s3cret" || got.Get("X-S71-Session") != "sess1" || got.Get("X-S71-Device") != "Pixel 8 (Shelf)" {
		t.Fatalf("flowchat got %s %s %v", gotPath, gotBody, got)
	}
	// and a note, in the words Flowchat knows
	if w := call(h.apiShareNotes, "POST", "/api/share/notes", `{"title":"Soup","text":"lentils","add":true}`); w.Code != 201 || gotPath != "/api/notes/share" || strings.Join(strings.Fields(gotBody), "") != `{"title":"Soup","text":"lentils","add":true}` {
		t.Fatalf("a note: %d %s %s", w.Code, gotPath, gotBody)
	}
	r := httptest.NewRequest("POST", "/api/share/flowchat?name=a/b.pdf", strings.NewReader("pdf"))
	r.Header.Set("Content-Type", "application/pdf")
	w = httptest.NewRecorder()
	h.apiShareFlowchat(w, r, sess)
	if w.Code != 201 || gotPath != "/api/upload?name=a_b.pdf" || gotBody != "pdf" || got.Get("Content-Type") != "application/pdf" {
		t.Fatalf("flowchat file: %d %s %s", w.Code, gotPath, gotBody)
	}
}
