package core

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortrait(t *testing.T) {
	for _, v := range [][3]int32{{468, 1920, 1080}, {468, 1366, 700}, {936, 1920, 1032}, {468, 360, 800}} {
		w, h := PopupSize(v[0], v[1], v[2])
		if w > v[1] || h > v[2] || w*16 != h*9 || w <= 0 {
			t.Fatalf("bad fit %d %d", w, h)
		}
	}
}
func TestFolderPaths(t *testing.T) {
	for _, bad := range []string{"", "/", "../outside", "A/../../etc", "a//b", "a/./b", "C:/data", "a\\b", "file:stream", ".git/config", "a/end."} {
		if safeRelative(bad) {
			t.Errorf("unsafe %q", bad)
		}
	}
	if !safeRelative("Photos/2026/صورة 1.jpg") || !overlap("Photos", "photos/2026", "/") || overlap("Photos", "Photos2", "/") {
		t.Fatal("folder matching")
	}
}
func TestFolderGrant(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer rpf.test" || r.Header.Get("X-Shelf") != "1" || r.URL.Path != "/app/shelf/api/sync/tree" {
			t.Error("wrong file grant or destination")
		}
		w.WriteHeader(401)
	}))
	defer srv.Close()
	c := folderClient{srv.URL + "/app/shelf", "rpf.test", srv.Client()}
	if err := c.sync(t.Context(), FolderPair{t.TempDir(), "Data"}, filepath.Join(t.TempDir(), "index")); err == nil {
		t.Fatal("ignored rejection")
	}
}

// Integration fixture: an empty disposable file server from this repository.
func TestFolderRoundTrip(t *testing.T) {
	base := os.Getenv("RAIDPILOT_TEST_FILES")
	if !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Skip("needs disposable loopback file service")
	}
	target, _ := url.Parse(base)
	proxy := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewTLSServer(http.StripPrefix("/app/shelf", proxy))
	defer srv.Close()
	c := folderClient{srv.URL + "/app/shelf", "rpf.test", srv.Client()}
	first, second := t.TempDir(), t.TempDir()
	db := t.TempDir()
	sync := func(dir string) {
		t.Helper()
		if err := c.sync(t.Context(), FolderPair{dir, "Example"}, filepath.Join(db, filepath.Base(dir)+".json")); err != nil {
			t.Fatal(err)
		}
	}
	write := func(dir, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "two words.txt"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(dir, content string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(dir, "two words.txt"))
		if err != nil || string(got) != content {
			t.Fatalf("%s got %q %v", dir, got, err)
		}
	}
	write(first, "initial")
	large := bytes.Repeat([]byte{9}, (4<<20)+42)
	if err := os.WriteFile(filepath.Join(first, "large.bin"), large, 0600); err != nil {
		t.Fatal(err)
	}
	sync(first)
	sync(second)
	read(second, "initial")
	if data, e := os.ReadFile(filepath.Join(second, "large.bin")); e != nil || !bytes.Equal(data, large) {
		t.Fatal("chunked upload")
	}
	write(second, "second edit")
	sync(second)
	sync(first)
	read(first, "second edit")
	write(second, "from second")
	write(first, "from first")
	sync(first)
	sync(second)
	sync(first)
	for _, dir := range []string{first, second} {
		read(dir, "from first")
		matches, _ := filepath.Glob(filepath.Join(dir, "two words (PC *).txt"))
		if len(matches) != 1 {
			t.Fatalf("conflicts: %v", matches)
		}
		if b, _ := os.ReadFile(matches[0]); string(b) != "from second" {
			t.Fatal("missing other edit")
		}
	}
	if err := os.Remove(filepath.Join(first, "two words.txt")); err != nil {
		t.Fatal(err)
	}
	sync(first)
	read(first, "from first")
}
