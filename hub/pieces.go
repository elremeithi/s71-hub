package main

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"raidpilot/transfer"
)

// Files come and go in small checked pieces (apps/shelf/transfer): a page or an app sends the pieces to
// /api/pieces, and once all are here the file is handed to the address it's for, as if it had come there in one
// request. So everything that takes a file can take it over a line that breaks off, and through a proxy that lets
// no more than 100 MB through.

func (h *Hub) piecesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /assets/transfer.js", transferJS)
	s, err := transfer.New("/api/pieces", transfer.Options{
		State: filepath.Join(h.cfg.ConfigDir, "transfers"),
		Owner: func(r *http.Request) string {
			if _, app := sessionToken(r); app {
				if s := h.auth.Quiet(r); s != nil && len(s.PhoneGrants) > 0 {
					return "phone-" + s.ID
				}
				return "app" // an app never learns what a browser sent
			}
			return "browser"
		},
		Allow: func(r *http.Request, method string, to *url.URL) error {
			session := h.auth.Quiet(r)
			if session == nil || session.App && (!appMay(&http.Request{Method: method, URL: to}) || !session.phoneAllows(to.Path)) {
				return errors.New("an app can't do this: open RaidPilot in a browser")
			}
			return nil
		},
		Own:   func(path string) { _ = os.Chown(path, h.cfg.PUID, h.cfg.PGID) },
		Inner: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.front().ServeHTTP(w, r) }),
		Log:   func(f string, a ...any) { L.Warnf("transfer", f, a...) },
	})
	if err != nil {
		L.Warnf("transfer", "files can't come in pieces: %v", err)
		return
	}
	mux.HandleFunc("/api/pieces/", h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) { s.ServeHTTP(w, r) }))
}

// front is where every request begins: it finds out whose it is.
func (h *Hub) front() http.Handler {
	if h.main != nil {
		return h.main.mux
	}
	return h.mux
}

func transferJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(transfer.JS)))
}

// takePiece adds a request's body to f, an upload that has at of its size bytes. A file that came whole, checked,
// takes f's place on the disk instead of being copied: f is empty then, and open on the same file.
func takePiece(r *http.Request, f *os.File, path string, at, size int64) (int64, error) {
	if b, ok := r.Body.(*transfer.Body); ok && at == 0 && r.ContentLength == size {
		mode := os.FileMode(0o600)
		if fi, err := f.Stat(); err == nil {
			mode = fi.Mode().Perm()
		}
		if n, ok := transfer.Take(r, path); ok {
			_ = b.File.Chmod(mode)
			if x, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
				defer x.Close()
				err = syscall.Dup3(int(x.Fd()), int(f.Fd()), syscall.O_CLOEXEC)
				return n, err
			} else {
				return 0, err
			}
		}
	}
	return io.Copy(f, io.LimitReader(r.Body, size-at+1))
}
