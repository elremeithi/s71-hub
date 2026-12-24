package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestAssetCache(t *testing.T) {
	static, _ := fs.Sub(webFS, "web")
	h := assetCache(static, http.FileServerFS(static))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/assets/hub.js", nil))
	tag := w.Header().Get("ETag")
	if w.Code != 200 || tag == "" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("first: %d etag=%q cc=%q", w.Code, tag, w.Header().Get("Cache-Control"))
	}
	r := httptest.NewRequest("GET", "/assets/hub.js", nil)
	r.Header.Set("If-None-Match", tag)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNotModified {
		t.Fatalf("revalidate: %d", w.Code)
	}
}

func TestStampAssets(t *testing.T) {
	out := string(stampAssets([]byte(`<link rel="stylesheet" href="/assets/hub.css"><script src="/assets/hub.js"></script><img src="/assets/nope.png">`)))
	if !regexp.MustCompile(`href="/assets/hub.css\?v=[0-9a-f]{10}"`).MatchString(out) || !regexp.MustCompile(`src="/assets/hub.js\?v=[0-9a-f]{10}"`).MatchString(out) || !strings.Contains(out, `src="/assets/nope.png"`) {
		t.Fatal(out)
	}
}
