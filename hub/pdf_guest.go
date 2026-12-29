package main

import (
	"net/http"
	"path"
	"strings"
	"time"
)

const pdfGuestHost = "pdf.s71nas.com"

// The Unraid bridge publishes the web port but may not publish 8098.
// Cloudflare pins the origin Host. Dispatch before the hub's login,
// gateway, proxy and panic routes. Never fall through on a guest error.
func (o *Office) withGuestPDF(hub http.Handler) http.Handler {
	guest := o.guestPDF()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, _, _ := strings.Cut(r.Host, ":")
		if strings.EqualFold(strings.TrimRight(name, "."), pdfGuestHost) {
			guest.ServeHTTP(w, r)
			return
		}
		hub.ServeHTTP(w, r)
	})
}

// This listener never calls the hub router, even if the Host header is forged.
// It only serves the static PDF engine. One document lives in each tab.
func (o *Office) guestPDF() http.Handler {
	slots := make(chan struct{}, 12)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		host := strings.ToLower(r.Host)
		if (o.h.panic != nil && o.h.panic.Locked()) || (host != pdfGuestHost && host != pdfGuestHost+":443" && host != pdfGuestHost+":8098") || !o.Enabled() || r.URL.IsAbs() || r.ContentLength != 0 || (r.Method != "GET" && r.Method != "HEAD") {
			http.NotFound(w, r)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(429)
			return
		}
		if r.URL.Path == "/" {
			pdfPage(w, true)
			return
		}
		p := r.URL.Path
		if !strings.HasPrefix(p, "/pdfcraft/app/pdfcraft/") || p != path.Clean(p) || p != r.URL.EscapedPath() || strings.Contains(p, "\\") {
			http.NotFound(w, r)
			return
		}
		switch path.Ext(p) {
		case ".js", ".wasm", ".mjs", ".css", ".woff2", ".png", ".svg":
		case ".html":
			if p != "/pdfcraft/app/pdfcraft/index.html" {
				http.NotFound(w, r)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
		r.SetPathValue("rest", strings.TrimPrefix(p, "/pdfcraft/app/"))
		o.serveApp(w, r)
	})
}

func (o *Office) guestServer() *http.Server {
	return &http.Server{Addr: ":8098", Handler: o.guestPDF(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
}
