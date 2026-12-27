package main

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"raidpilot/transfer"
)

// piecesRoutes lets files come and go in small checked pieces (the transfer package): the pieces of an upload are
// put together in the folder it's for, and then it's handed to the address that takes it.
func (s *server) piecesRoutes(mux *http.ServeMux) {
	upload := func(method string, to *url.URL) bool {
		return method == http.MethodPut && (to.Path == "/api/sync/upload" || to.Path == "/api/upload")
	}
	t, err := transfer.New("/api/pieces", transfer.Options{
		State: filepath.Join(s.cache, "transfers"),
		Name:  ".shelf-part-", // never shown in a folder
		Owner: func(*http.Request) string { return "" },
		Allow: func(_ *http.Request, method string, to *url.URL) error {
			if method != http.MethodGet && !upload(method, to) {
				return errors.New("this address takes no files")
			}
			return nil
		},
		Dir: func(_ *http.Request, method string, to *url.URL) string {
			q := to.Query()
			rel, abs, err := s.resolve(q.Get("p") + "/" + q.Get("name"))
			if err != nil || rel == "/" || !upload(method, to) || os.MkdirAll(filepath.Dir(abs), 0o777) != nil {
				return ""
			}
			return filepath.Dir(abs)
		},
		Inner: mux,
		Log:   log.Printf,
	})
	if err != nil {
		log.Printf("files can't come in pieces: %v", err)
		return
	}
	mux.HandleFunc("GET /api/pieces/", s.auth(t.ServeHTTP))
	mux.HandleFunc("/api/pieces/", s.write(t.ServeHTTP))
}
