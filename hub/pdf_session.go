package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The server leases a workspace to one login and one tab. In private mode
// it never receives document bytes, file names, versions or export data.
const pdfLease = 15 * time.Minute
const pdfMax = 50000000

type pdfSession struct {
	owner   string
	private bool
	expires time.Time
	timer   *time.Timer
}

func (o *Office) dropPDFLocked(id string) {
	if p := o.pdfSessions[id]; p != nil {
		p.timer.Stop()
		delete(o.pdfSessions, id)
	}
}

func (o *Office) closePDF(owner string) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for id, p := range o.pdfSessions {
		if p.owner == owner {
			o.dropPDFLocked(id)
		}
	}
}

func (o *Office) pdfSession(w http.ResponseWriter, r *http.Request, s *Session) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.Header.Get("X-PDF-Session")
	o.mu.Lock()
	defer o.mu.Unlock()
	if r.Method == "POST" && id == "" {
		if len(o.pdfSessions) >= 128 {
			w.WriteHeader(429)
			return
		}
		if o.pdfSessions == nil {
			o.pdfSessions = make(map[string]*pdfSession)
		}
		id = randHex(24)
		p := &pdfSession{owner: s.ID, private: r.URL.Query().Get("mode") != "normal", expires: time.Now().Add(pdfLease)}
		o.pdfSessions[id] = p
		p.timer = time.AfterFunc(pdfLease, func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			if o.pdfSessions[id] == p && !time.Now().Before(p.expires) {
				o.dropPDFLocked(id)
			}
		})
		writeJSON(w, 200, map[string]any{"id": id, "private": p.private})
		return
	}
	p := o.pdfSessions[id]
	if p == nil || p.owner != s.ID || !time.Now().Before(p.expires) {
		w.WriteHeader(404)
		return
	}
	if r.Method == "DELETE" {
		o.dropPDFLocked(id)
	} else {
		p.expires = time.Now().Add(pdfLease)
		p.timer.Reset(pdfLease)
	}
	w.WriteHeader(204)
}

func (o *Office) pdfSave(w http.ResponseWriter, r *http.Request, s *Session) {
	id := r.Header.Get("X-PDF-Session")
	allowed := func() bool {
		p := o.pdfSessions[id]
		return p != nil && !p.private && p.owner == s.ID && time.Now().Before(p.expires)
	}
	o.mu.Lock()
	ok := allowed()
	o.mu.Unlock()
	if !ok {
		w.WriteHeader(403)
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, pdfMax))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	if !bytes.HasPrefix(b, []byte("%PDF-")) {
		w.WriteHeader(400)
		return
	}
	// ConfigDir is account-specific. Only server-generated IDs are path components.
	dir := filepath.Join(o.dir(), "documents", id)
	if err = os.MkdirAll(dir, 0700); err != nil {
		w.WriteHeader(500)
		return
	}
	tmp, err := os.CreateTemp(dir, ".saving-")
	if err != nil {
		w.WriteHeader(500)
		return
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if e := tmp.Close(); err != nil || e != nil {
		w.WriteHeader(500)
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if !allowed() {
		w.WriteHeader(403)
		return
	}
	if os.Rename(tmp.Name(), filepath.Join(dir, time.Now().UTC().Format("20060102T150405.000000000")+"-"+randHex(8)+".pdf")) != nil {
		w.WriteHeader(500)
		return
	}
	w.WriteHeader(204)
}

func pdfPage(w http.ResponseWriter, guest bool) {
	b, err := webFS.ReadFile("web/pdf-session.html")
	if err != nil {
		w.WriteHeader(500)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	policy := officeCSP
	if guest {
		policy = strings.Replace(policy, "frame-ancestors 'self'", "frame-ancestors 'none'", 1)
		policy = strings.Replace(policy, "connect-src 'self' data: blob:", "connect-src 'none'", 1)
		b = bytes.Replace(b, []byte("data-guest=\"false\""), []byte("data-guest=\"true\""), 1)
	}
	h.Set("Content-Security-Policy", policy)
	_, _ = w.Write(b)
}
