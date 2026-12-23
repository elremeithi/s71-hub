package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownloadsServeLatestApk(t *testing.T) {
	var gh *httptest.Server
	hits := 0
	gh = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/shelf/releases"):
			fmt.Fprintf(w, `[{"tag_name":"windows-v1.0","assets":[{"name":"ShelfSync-1.0-x64.exe","browser_download_url":"%[1]s/x","size":3}]},
				{"tag_name":"android-v1.10","assets":[{"name":"SHA256SUMS","size":1},{"name":"shelf-android-1.10.apk","browser_download_url":"%[1]s/apk","size":7}]}]`, gh.URL)
		case r.URL.Path == "/apk":
			hits++
			w.Write([]byte("APKDATA"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()
	h := testHub(t)
	h.downloads.api = gh.URL
	get := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/downloads/shelf-android", nil)
		r.SetPathValue("id", "shelf-android")
		w := httptest.NewRecorder()
		h.downloads.apiGet(w, r, &Session{})
		return w
	}
	for i := 0; i < 2; i++ {
		w := get()
		if w.Code != 200 || w.Body.String() != "APKDATA" || !strings.Contains(w.Header().Get("Content-Disposition"), "shelf-android-1.10.apk") {
			t.Fatalf("download: %d %q %v", w.Code, w.Body.String(), w.Header())
		}
	}
	if hits != 1 {
		t.Fatalf("the APK was fetched %d times, want once", hits)
	}
	// GitHub down: the kept copy is still served
	gh.Close()
	h.downloads = newDownloads(h)
	h.downloads.api = "http://127.0.0.1:1"
	if w := get(); w.Code != 200 || w.Body.String() != "APKDATA" {
		t.Fatalf("offline: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(h.downloads.dir(), "shelf-android-1.10.apk")); err != nil {
		t.Fatal(err)
	}
}
