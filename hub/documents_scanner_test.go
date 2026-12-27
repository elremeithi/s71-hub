package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestScannerFiles(t *testing.T) {
	dir := t.TempDir()
	for n, s := range map[string]string{"scanner.js": "1", "ort.wasm": "2", "gate.onnx": "3", ".secret": "4"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	mux.Handle("GET /assets/scanner/{file}", scannerFiles(dir))
	for _, c := range []struct {
		at         string
		code       int
		kind, keep string
	}{
		{"scanner.js", 200, "text/javascript; charset=utf-8", "no-cache"},
		{"ort.wasm?v=ab", 200, "application/wasm", "public, max-age=31536000, immutable"},
		{"gate.onnx?v=ab", 200, "application/octet-stream", "public, max-age=31536000, immutable"},
		{"orient.onnx", 404, "", ""}, {".secret", 404, "", ""}, {"..%2f..%2fetc%2fpasswd", 404, "", ""},
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/assets/scanner/"+c.at, nil))
		if w.Code != c.code || c.code == 200 && (w.Header().Get("Content-Type") != c.kind || w.Header().Get("Cache-Control") != c.keep) {
			t.Errorf("%s: %d %v", c.at, w.Code, w.Header())
		}
	}
}
