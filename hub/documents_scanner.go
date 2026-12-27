package main

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
)

// The scanner's engine (scanner/): a program and three small AI models that the browser runs itself, to
// find a page in the camera's picture and make a bent one flat. They're built into the image next to the
// hub, not into it, as they're 47 MB. Without them (a hub built by hand) the scanner goes by its own rules.

var scannerFile = regexp.MustCompile(`^[a-z]+\.(js|wasm|onnx|txt)$`)

func scannerFiles(dir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("file")
		if !scannerFile.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		// Their address has a hash of what's in them; only the program itself is asked for by its name.
		if r.URL.Query().Has("v") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		switch filepath.Ext(name) {
		case ".js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		case ".wasm":
			w.Header().Set("Content-Type", "application/wasm")
		case ".onnx":
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		http.ServeContent(w, r, "", fi.ModTime(), f)
	}
}
