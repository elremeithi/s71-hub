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
		case strings.HasSuffix(r.URL.Path, "/s71-hub/releases/tags/android-latest"):
			fmt.Fprintf(w, `{"tag_name":"android-latest","assets":[
            {"name":"raidpilot-android-27-3.3.apk","browser_download_url":"%[1]s/old","size":3},
            {"name":"raidpilot-android-29-3.10.apk","browser_download_url":"%[1]s/apk","size":7},
            {"name":"raidpilot-android-28-3.9.apk","browser_download_url":"%[1]s/old","size":3}]}`, gh.URL)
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
		if w.Code != 200 || w.Body.String() != "APKDATA" || !strings.Contains(w.Header().Get("Content-Disposition"), "raidpilot-android-29-3.10.apk") {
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
	if _, err := os.Stat(filepath.Join(h.downloads.dir(), "raidpilot-android-29-3.10.apk")); err != nil {
		t.Fatal(err)
	}
}

func TestRaidPilotBadDigest(t *testing.T) {
	h := testHub(t)
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("damaged")) }))
	defer gh.Close()
	def, _ := h.downloads.def("shelf-android")
	f := filepath.Join(h.downloads.dir(), "raidpilot-android-27-3.3.apk")
	err := h.downloads.fetch(def, &dlRelease{URL: gh.URL, Size: 7, Digest: "sha256:bad"}, f)
	if err == nil || h.downloads.cached(def) != nil {
		t.Fatal("saved damaged APK")
	}
}
