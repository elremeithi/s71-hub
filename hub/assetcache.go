package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"strings"
	"sync"
)

// assetCache makes browsers and caches in front of the hub (a Cloudflare proxy, NPM) check
// with the hub before reusing a page file: Cache-Control no-cache plus an ETag from the file's
// contents. Without it, a cache can keep an old hub.js after an update, and pages break.
// The embedded files have no dates, so the ETag is the only way to answer "not changed".
func assetCache(fsys fs.FS, next http.Handler) http.Handler {
	var tags sync.Map // file name -> ETag
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if pv := r.PathValue("file"); pv != "" {
			name = pv
		}
		tag, ok := tags.Load(name)
		if !ok {
			if b, err := fs.ReadFile(fsys, name); err == nil {
				sum := sha256.Sum256(b)
				tag = `"` + hex.EncodeToString(sum[:8]) + `"`
				tags.Store(name, tag)
			}
		}
		if t, _ := tag.(string); t != "" {
			w.Header().Set("ETag", t)
		}
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}
