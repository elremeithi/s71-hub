package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// arrDeckVersion is ArrDeck's own version, shown in Settings (scripts/versions.sh reads it).
const arrDeckVersion = "1.2.0"

// selfPath is this program's own file, for starting ArrDeck as an app of its own.
func selfPath() string {
	if p, err := os.Executable(); err == nil {
		return p
	}
	return os.Args[0]
}

// runArrDeckApp is "hub arrdeck": ArrDeck as an app of its own, started and watched by the hub
// like the other apps. The hub serves it at /app/arrdeck/ (and on ARRDECK_PORT) behind its
// sign-in, and vouches for each request with the secret it shares with its apps.
func runArrDeckApp() {
	L.out = os.Stdout // the hub keeps the app's output as its log
	secret := os.Getenv("S71_HUB_SECRET")
	if secret == "" {
		L.Errorf("arrdeck", "S71_HUB_SECRET is not set: ArrDeck runs only when the hub starts it")
		os.Exit(2)
	}
	L.Secrets(secret)
	a := newArrDeckAt(filepath.Join(env("ARRDECK_DATA", "/config/arrdeck"), "servers.json"))
	mux := arrDeckMux(a, secret)
	addr := "127.0.0.1:" + env("PORT", "47806")
	L.Infof("arrdeck", "ArrDeck %s listening on %s, %d server(s) set up", arrDeckVersion, addr, len(a.srv))
	srv := &http.Server{Addr: addr, Handler: arrDeckLog(mux), ReadHeaderTimeout: 20 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		L.Errorf("arrdeck", "%v", err)
		os.Exit(1)
	}
}

func arrDeckMux(a *ArrDeck, secret string) *http.ServeMux {
	fromHub := func(r *http.Request) bool {
		return subtle.ConstantTimeCompare([]byte(r.Header.Get("X-S71-Hub")), []byte(secret)) == 1
	}
	wrap := func(fn func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !fromHub(r) {
				jsonErr(w, http.StatusUnauthorized, errors.New("sign in to the hub"))
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-S71") != "1" {
				jsonErr(w, http.StatusForbidden, errors.New("missing X-S71 header"))
				return
			}
			fn(w, r, &Session{ID: r.Header.Get("X-S71-Session"), Device: r.Header.Get("X-S71-Device")})
		}
	}
	mux := http.NewServeMux()
	a.routes(mux, wrap)
	// the page reports what stopped it from loading, so it shows in ArrDeck's log
	mux.HandleFunc("POST /api/arrdeck/client-error", wrap(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct{ Error, Agent string }
		_ = readJSON(r, &in)
		L.Errorf("arrdeck", "the page didn't load in the browser: %s (%s)", trimTo(in.Error, 500), trimTo(in.Agent, 200))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /assets/{file}", serveArrDeckAsset)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if !fromHub(r) {
			http.Error(w, "Open ArrDeck from the hub.", http.StatusUnauthorized)
			return
		}
		serveArrDeckPage(w, r.Header.Get("X-S71-Prefix"))
	})
	return mux
}

var arrDeckAssets = func() fs.FS { sub, _ := fs.Sub(webFS, "web/assets"); return sub }()

func serveArrDeckPage(w http.ResponseWriter, prefix string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	page := strings.ReplaceAll(arrDeckPage, "__BASE__", jsString(prefix))
	_, _ = w.Write([]byte(strings.ReplaceAll(page, "__V__", arrDeckAssetsVersion(arrDeckAssets))))
}

func serveArrDeckAsset(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	switch file {
	case "hub.css", "arrdeck.css", "addrhelp.js", "arrdeck.js", "arrdeck-import.js", "arrdeck-app.js", "icon.svg", "icon.png":
	default:
		http.NotFound(w, r)
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path, r2.URL.RawPath = "/assets/"+file, ""
	assetCache(arrDeckAssets, http.StripPrefix("/assets", http.FileServer(http.FS(arrDeckAssets)))).ServeHTTP(w, r2)
}

// arrDeckLog logs each request's failures, so problems show in ArrDeck's own log.
func arrDeckLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		d := time.Since(start).Round(time.Millisecond)
		if sw.code == 0 {
			sw.code = 200
		}
		switch {
		case sw.code >= 500:
			L.Errorf("arrdeck", "%s %s → %d (%s)", r.Method, r.URL.Path, sw.code, d)
		case sw.code >= 400:
			L.Warnf("arrdeck", "%s %s → %d (%s)", r.Method, r.URL.Path, sw.code, d)
		default:
			L.Debugf("arrdeck", "%s %s → %d (%s)", r.Method, r.URL.Path, sw.code, d)
		}
	})
}

// arrDeckLogLine reads the level from ArrDeck's own log lines ("2006/01/02 15:04:05 WARN  [arrdeck] …").
func arrDeckLogLine(s string) (string, string) {
	f := strings.Fields(s)
	if len(f) >= 4 && strings.HasPrefix(f[3], "[") {
		msg := strings.TrimSpace(s[strings.Index(s, f[3])+len(f[3]):])
		return strings.ToLower(f[2]), msg
	}
	return guessLevel(s), strings.TrimSpace(s)
}

func trimTo(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// arrDeckAssetsVersion is a short fingerprint of ArrDeck's files. The page asks for them with
// it, so after an update no browser can keep running copies it stored before.
var (
	arrDeckVerOnce sync.Once
	arrDeckVer     string
)

func arrDeckAssetsVersion(fsys fs.FS) string {
	arrDeckVerOnce.Do(func() {
		h := sha256.New()
		for _, f := range []string{"hub.css", "arrdeck.css", "arrdeck-app.js", "arrdeck-import.js", "addrhelp.js", "arrdeck.js"} {
			b, _ := fs.ReadFile(fsys, f)
			h.Write(b)
		}
		arrDeckVer = hex.EncodeToString(h.Sum(nil))[:10]
	})
	return arrDeckVer
}

func jsString(s string) string { return string(mustJSON(s)) }

// The page uses relative addresses, so it works at /app/arrdeck/ and on its own port.
const arrDeckPage = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="theme-color" content="#1c1c1c">
<title>ArrDeck</title>
<link rel="icon" href="assets/icon.svg" type="image/svg+xml">
<link rel="stylesheet" href="assets/hub.css?v=__V__">
<link rel="stylesheet" href="assets/arrdeck.css?v=__V__">
<style>html,body{height:100%;margin:0;overflow:hidden;overflow:clip}body{display:flex}</style>
</head>
<body>
<div class="page" id="main"><div class="muted" style="padding:24px"><span class="spin"></span> Loading ArrDeck…</div></div>
<div id="dlg"></div>
<div id="toast"></div>
<script>window.ArrDeckBase = __BASE__;</script>
<script src="assets/arrdeck-app.js?v=__V__"></script>
<script src="assets/arrdeck-import.js?v=__V__"></script>
<script src="assets/addrhelp.js?v=__V__"></script>
<script src="assets/arrdeck.js?v=__V__"></script>
<script>window.arrDeckStart();</script>
</body>
</html>
`
