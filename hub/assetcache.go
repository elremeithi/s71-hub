package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"regexp"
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

var (
	assetRefs   = regexp.MustCompile(`(src|href)="/assets/([A-Za-z0-9._/-]+)"`)
	assetStamps sync.Map // file name -> short hash of its contents
)

// stampAssets adds ?v=<hash of the file> to a page's /assets/ links, so after an update every
// browser and every cache in front of the hub (Cloudflare, NPM) fetches the new hub.js and
// hub.css instead of reusing old ones.
func stampAssets(html []byte) []byte {
	return assetRefs.ReplaceAllFunc(html, func(m []byte) []byte {
		sub := assetRefs.FindSubmatch(m)
		name := string(sub[2])
		v, ok := assetStamps.Load(name)
		if !ok {
			b, err := fs.ReadFile(webFS, "web/assets/"+name)
			if err != nil {
				return m
			}
			sum := sha256.Sum256(b)
			v = hex.EncodeToString(sum[:5])
			assetStamps.Store(name, v)
		}
		return []byte(string(sub[1]) + `="/assets/` + name + "?v=" + v.(string) + `"`)
	})
}
