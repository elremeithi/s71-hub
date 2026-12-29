package main

// Reader & Links: short links on a short domain of their own, QR codes for them (or for any
// text), and an RSS/Atom reader (links_reader.go), as one service the hub runs itself.
//
// Short links answer without the hub's sign-in, so anyone can open them: on the short domain
// (Settings: e.g. go.example.com, pointed at the hub) every path is a link, and on the hub's
// own address at /s/<name>. Nothing else of the hub answers on the short domain. Making and
// changing links, the reader and the QR maker need the sign-in, as everything else does.
//
// Kept in /config/links/links.json (links, saved QR codes, feeds and their items).

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// LinksState: the settings, kept with the hub's other settings.
type LinksState struct {
	Host     string `json:"host,omitempty"`     // the short domain, e.g. go.example.com
	NoPublic bool   `json:"noPublic,omitempty"` // short links only for the signed-in (default: anyone)
}

type shortLink struct {
	Slug     string    `json:"slug"`
	Target   string    `json:"target"`
	Title    string    `json:"title,omitempty"`
	Code     int       `json:"code"` // 301 or 302
	Off      bool      `json:"off,omitempty"`
	Clicks   int64     `json:"clicks"`
	LastUsed time.Time `json:"lastUsed,omitzero"`
	Created  time.Time `json:"created"`
}

// savedQR: a QR code of any text, kept so its image has an address that doesn't change.
type savedQR struct {
	ID      string    `json:"id"`
	Name    string    `json:"name,omitempty"`
	Text    string    `json:"text"`
	Created time.Time `json:"created"`
}

type linksData struct {
	Links []*shortLink `json:"links"`
	QRs   []*savedQR   `json:"qrs"`
	Feeds []*rssFeed   `json:"feeds"`
	Items []*rssItem   `json:"items"`
}

type Links struct {
	h    *Hub
	path string
	mu   sync.Mutex
	d    linksData
	save *time.Timer // a click is saved a few seconds later, with any others
	web  *http.Client
}

func newLinks(h *Hub) *Links {
	l := &Links{h: h, path: filepath.Join(h.cfg.ConfigDir, "links", "links.json"), web: h.web(20 * time.Second)}
	l.reload()
	_ = os.MkdirAll(filepath.Dir(l.path), 0o700) // so backups find the folder
	return l
}

func (l *Links) Enabled() bool { return l.h.serviceOn("links") }

// reload reads the data file again (after a restore).
func (l *Links) reload() {
	d := linksData{}
	if b, err := os.ReadFile(l.path); err == nil {
		if err := json.Unmarshal(b, &d); err != nil {
			L.Errorf("links", "can't read %s: %v", l.path, err)
		}
	}
	l.mu.Lock()
	l.d = d
	l.mu.Unlock()
}

// saveLocked writes the data; the caller holds l.mu.
func (l *Links) saveLocked() error {
	if l.save != nil {
		l.save.Stop()
		l.save = nil
	}
	b, err := json.Marshal(l.d)
	if err != nil {
		return err
	}
	return writeFileAtomic(l.path, b, 0o600)
}

// saveSoon saves within a few seconds; the caller holds l.mu.
func (l *Links) saveSoon() {
	if l.save != nil {
		return
	}
	l.save = time.AfterFunc(5*time.Second, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.save = nil
		if err := l.saveLocked(); err != nil {
			L.Warnf("links", "saving: %v", err)
		}
	})
}

func (l *Links) settings() LinksState {
	st := l.h.store.Get().Links
	if l.h.main != nil { // the address is one for everybody
		st.Host = l.h.main.store.Get().Links.Host
	}
	return st
}

// everyones are the links of all people, the owner's first: they share one address, so a name is
// one person's only.
func (l *Links) everyones() []*Links {
	m := cmp.Or(l.h.main, l.h)
	out := []*Links{m.links}
	for _, x := range m.people.all() {
		out = append(out, x.links)
	}
	return out
}

// holder is whose link or saved QR code it is, or the owner's when there's none.
func (l *Links) holder(has func(*Links) bool) *Links {
	for _, x := range l.everyones() {
		x.mu.Lock()
		ok := has(x)
		x.mu.Unlock()
		if ok {
			return x
		}
	}
	return l
}

var slugs sync.Mutex // one new link at a time, so that two people can't take the same name

// ---------- names ----------

var reSlug = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

const slugMin, slugMax = 3, 48

// Names a short link can't have: the hub's own paths and words people could be fooled by.
var reservedSlugs = []string{"api", "app", "apps", "assets", "s", "qr", "login", "logout", "signin", "signout", "admin",
	"healthz", "health", "status", "static", "settings", "hub", "www", "mail", "new", "edit", "delete", "links", "link",
	"reader", "help", "about", "index", "home", "manifest", "sw", "robots", "favicon", "account", "password", "security",
	"podcasts", "office", "pdfcraft", "dialdeck", "pihole", "nginx", "backup", "logs", "share", "download", "downloads", "index-php", "wp-admin"}

// checkSlug says what's wrong with a name for a short link, or returns it in lower case.
func checkSlug(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case len(s) < slugMin || len(s) > slugMax:
		return "", errors.New("the name must be 3 to 48 characters")
	case !reSlug.MatchString(s):
		return "", errors.New("use only letters, digits and - (not at the start or end)")
	case strings.Contains(s, "--"):
		return "", errors.New("don't use two - in a row")
	case slices.Contains(reservedSlugs, s):
		return "", errors.New("“" + s + "” is reserved: choose another name")
	}
	return s, nil
}

// Random names leave out letters and digits that look alike (0 o 1 l i).
const slugChars = "abcdefghjkmnpqrstuvwxyz23456789"

func randomSlug(n int) string {
	b := make([]byte, n)
	for i := range b {
		k, err := rand.Int(rand.Reader, big.NewInt(int64(len(slugChars))))
		if err != nil {
			panic(err)
		}
		b[i] = slugChars[k.Int64()]
	}
	return string(b)
}

// checkTarget allows only web addresses as where a link goes (no javascript:, data:, file:…).
func checkTarget(s string) (string, error) {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(s) > 4000 || strings.ContainsAny(s, " \t\r\n") {
		return "", errors.New("enter a web address starting with http:// or https://")
	}
	return u.String(), nil
}

func (l *Links) find(slug string) *shortLink {
	for _, x := range l.d.Links {
		if x.Slug == slug {
			return x
		}
	}
	return nil
}

func (l *Links) add(target, slug, title string, code int) (*shortLink, error) {
	t, err := checkTarget(target)
	if err != nil {
		return nil, err
	}
	if code != 301 {
		code = 302
	}
	slugs.Lock()
	defer slugs.Unlock()
	taken := func(slug string) bool {
		for _, x := range l.everyones() {
			x.mu.Lock()
			had := x.find(slug) != nil
			x.mu.Unlock()
			if had {
				return true
			}
		}
		return false
	}
	if strings.TrimSpace(slug) != "" {
		if slug, err = checkSlug(slug); err != nil {
			return nil, err
		}
		if taken(slug) {
			return nil, errors.New("there is already a short link named " + slug)
		}
	} else {
		for i := 0; ; i++ {
			slug = randomSlug(6 + i/20) // 7 characters if 6 keep clashing
			if _, err := checkSlug(slug); err == nil && !taken(slug) {
				break
			}
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.d.Links) >= 10000 {
		return nil, errors.New("you have 10,000 short links: delete some first")
	}
	x := &shortLink{Slug: slug, Target: t, Title: cutText(title, 200), Code: code, Created: time.Now()}
	l.d.Links = append(l.d.Links, x)
	return x, l.saveLocked()
}

func cutText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = s[:n]
	}
	return s
}

// ---------- opening a short link ----------

// shortHost: the request came in on the short domain.
func (l *Links) shortHost(r *http.Request) bool {
	h := l.settings().Host
	return h != "" && hostOnly(r.Host) == h && l.Enabled()
}

// public: may this visitor open short links (and their QR images)?
func (l *Links) public(r *http.Request) bool {
	return !l.settings().NoPublic || l.h.auth.Session(r) != nil
}

// Wrap keeps the short domain to short links alone: nothing else of the hub answers there.
func (l *Links) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.shortHost(r) || r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		pubHeaders(w)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/")
		switch {
		case p == "":
			linkPage(w, http.StatusOK, "Short links", "This address opens short links.")
		case p == "robots.txt":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, "User-agent: *\nDisallow: /\n")
		case strings.HasPrefix(p, "qr/"):
			l.serveQR(w, r, strings.TrimPrefix(p, "qr/"))
		case strings.Contains(p, "/"):
			linkPage(w, http.StatusNotFound, "Not found", "There is no short link here.")
		default:
			l.open(w, r, p)
		}
	})
}

// open sends the visitor on to where the link goes.
func (l *Links) open(w http.ResponseWriter, r *http.Request, slug string) {
	pubHeaders(w)
	slug = strings.ToLower(slug)
	l = l.holder(func(x *Links) bool { return x.find(slug) != nil })
	if !l.Enabled() {
		linkPage(w, http.StatusNotFound, "Not found", "There is no short link here.")
		return
	}
	if !l.public(r) {
		linkPage(w, http.StatusForbidden, "Private link", "This short link is only for its owner.")
		return
	}
	l.mu.Lock()
	x := l.find(slug)
	if x == nil || x.Off {
		l.mu.Unlock()
		linkPage(w, http.StatusNotFound, "Not found", "There is no short link here, or it was switched off.")
		return
	}
	target, code := x.Target, x.Code
	if r.Method == http.MethodGet {
		x.Clicks++
		x.LastUsed = time.Now()
		l.saveSoon()
	}
	l.mu.Unlock()
	t, err := checkTarget(target) // again: never send anyone to anything but a web address
	if err != nil {
		linkPage(w, http.StatusNotFound, "Not found", "This short link has no valid address.")
		return
	}
	if code == 301 {
		w.Header().Set("Cache-Control", "public, max-age=86400")
	} else {
		code = 302
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("Location", t)
	w.WriteHeader(code)
}

func linkPage(w http.ResponseWriter, code int, title, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if code != http.StatusOK {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(code)
	_, _ = io.WriteString(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>`+title+`</title></head>`+
		`<body style="margin:0;min-height:100vh;display:grid;place-items:center;background:#202020;color:#fff;font:15px system-ui,sans-serif"><div style="text-align:center;padding:24px"><h1 style="font-weight:600;font-size:22px">`+title+`</h1><p style="color:#c5c5c5">`+msg+`</p></div></body></html>`)
}

// serveQR: qr/<link>.svg|png, or qr/t/<id>.svg|png for a saved QR code.
func (l *Links) serveQR(w http.ResponseWriter, r *http.Request, file string) {
	pubHeaders(w)
	saved := strings.HasPrefix(file, "t/")
	file = strings.TrimPrefix(file, "t/")
	name, ext, ok := strings.Cut(file, ".")
	if !ok || (ext != "svg" && ext != "png") {
		http.NotFound(w, r)
		return
	}
	name = strings.ToLower(name)
	l = l.holder(func(x *Links) bool {
		if saved {
			return slices.ContainsFunc(x.d.QRs, func(q *savedQR) bool { return q.ID == name })
		}
		return x.find(name) != nil
	})
	if !l.Enabled() || !l.public(r) {
		http.NotFound(w, r)
		return
	}
	var text string
	l.mu.Lock()
	if saved {
		for _, q := range l.d.QRs {
			if q.ID == name {
				text = q.Text
			}
		}
	} else if x := l.find(name); x != nil && !x.Off {
		text = l.shortURL(r, x.Slug)
	}
	l.mu.Unlock()
	if text == "" {
		http.NotFound(w, r)
		return
	}
	writeQR(w, text, ext, r.URL.Query().Get("dl") != "", name)
}

func writeQR(w http.ResponseWriter, text, ext string, download bool, name string) {
	c, err := qrMake(text)
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	if download {
		name = strings.Map(func(c rune) rune {
			if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
				return c
			}
			return -1
		}, strings.ToLower(name))
		w.Header().Set("Content-Disposition", `attachment; filename="qr-`+cmp.Or(name, "code")+`.`+ext+`"`)
	}
	w.Header().Set("Cache-Control", "no-cache")
	if ext == "png" {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(qrPNGImage(c, 10))
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = w.Write(qrSVG(c))
}

// base: where short links start, on the short domain if there is one.
func (l *Links) base(r *http.Request) string {
	if h := l.settings().Host; h != "" {
		return "https://" + h + "/"
	}
	return l.h.dialdeck.origin(r) + "/s/"
}

// qrBase: where hosted QR images start.
func (l *Links) qrBase(r *http.Request) string {
	if h := l.settings().Host; h != "" {
		return "https://" + h + "/qr/"
	}
	return l.h.dialdeck.origin(r) + "/qr/"
}

func (l *Links) shortURL(r *http.Request, slug string) string { return l.base(r) + slug }

// ---------- the API ----------

func (l *Links) routes(mux *http.ServeMux) {
	// opening links and their QR images on the hub's own address
	mux.HandleFunc("GET /s/{slug}", func(w http.ResponseWriter, r *http.Request) { l.open(w, r, r.PathValue("slug")) })
	mux.HandleFunc("GET /qr/{file}", func(w http.ResponseWriter, r *http.Request) { l.serveQR(w, r, r.PathValue("file")) })
	mux.HandleFunc("GET /qr/t/{file}", func(w http.ResponseWriter, r *http.Request) { l.serveQR(w, r, "t/"+r.PathValue("file")) })

	api := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return l.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !l.Enabled() {
				jsonErr(w, 404, errors.New("Reader & Links is switched off"))
				return
			}
			fn(w, r, s)
		})
	}
	mux.HandleFunc("GET /api/links", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		st := l.settings()
		l.mu.Lock()
		links := make([]shortLink, 0, len(l.d.Links))
		for _, x := range l.d.Links {
			links = append(links, *x)
		}
		qrs := make([]savedQR, 0, len(l.d.QRs))
		for _, q := range l.d.QRs {
			qrs = append(qrs, *q)
		}
		l.mu.Unlock()
		slices.Reverse(links)
		slices.Reverse(qrs)
		writeJSON(w, 200, map[string]any{"host": st.Host, "public": !st.NoPublic, "hostFixed": l.h.main != nil, "base": l.base(r), "qrBase": l.qrBase(r), "links": links, "qrs": qrs})
	}))
	mux.HandleFunc("PUT /api/links/settings", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Host   string `json:"host"`
			Public bool   `json:"public"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if l.h.main != nil {
			in.Host = "" // the owner sets the address
		}
		host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(in.Host), "."))
		host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
		host = strings.TrimSuffix(host, "/")
		if host != "" && !reHost.MatchString(host) {
			jsonErr(w, 400, errors.New("enter a domain name, such as go.example.com"))
			return
		}
		if host != "" && host == hostOnly(r.Host) {
			jsonErr(w, 400, errors.New("that's the hub's own address: the short domain needs a name of its own"))
			return
		}
		if host != "" && host == l.h.store.Get().Public.Host {
			jsonErr(w, 400, errors.New("that domain is used by the public page"))
			return
		}
		if host != "" && l.h.main == nil && host == l.h.vault.host() {
			jsonErr(w, 400, errors.New("that domain is Vaultwarden's"))
			return
		}
		if err := l.h.store.Update(func(st *State) error { st.Links = LinksState{Host: host, NoPublic: !in.Public}; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("links", "%s set the short domain to %q (public: %v)", who(s), host, in.Public)
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/links", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct {
			Target, Slug, Title string
			Code                int
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		x, err := l.add(in.Target, in.Slug, in.Title, in.Code)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"link": x, "url": l.shortURL(r, x.Slug)})
	}))
	mux.HandleFunc("PUT /api/links/{slug}", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct {
			Target *string `json:"target"`
			Title  *string `json:"title"`
			Code   *int    `json:"code"`
			Off    *bool   `json:"off"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		var t string
		if in.Target != nil {
			var err error
			if t, err = checkTarget(*in.Target); err != nil {
				jsonErr(w, 400, err)
				return
			}
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		x := l.find(strings.ToLower(r.PathValue("slug")))
		if x == nil {
			jsonErr(w, 404, errors.New("no such short link"))
			return
		}
		if in.Target != nil {
			x.Target = t
		}
		if in.Title != nil {
			x.Title = cutText(*in.Title, 200)
		}
		if in.Code != nil {
			x.Code = map[bool]int{true: 301, false: 302}[*in.Code == 301]
		}
		if in.Off != nil {
			x.Off = *in.Off
		}
		if err := l.saveLocked(); err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]any{"link": x})
	}))
	mux.HandleFunc("DELETE /api/links/{slug}", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		slug := strings.ToLower(r.PathValue("slug"))
		l.mu.Lock()
		defer l.mu.Unlock()
		n := len(l.d.Links)
		l.d.Links = slices.DeleteFunc(l.d.Links, func(x *shortLink) bool { return x.Slug == slug })
		if len(l.d.Links) == n {
			jsonErr(w, 404, errors.New("no such short link"))
			return
		}
		if err := l.saveLocked(); err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	// QR codes of any text: made on the fly, or saved so the image keeps its address
	mux.HandleFunc("GET /api/qr", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		q := r.URL.Query()
		ext := q.Get("fmt")
		if ext != "png" {
			ext = "svg"
		}
		text := q.Get("text")
		if s := q.Get("link"); s != "" {
			l.mu.Lock()
			x := l.find(strings.ToLower(s))
			l.mu.Unlock()
			if x == nil {
				jsonErr(w, 404, errors.New("no such short link"))
				return
			}
			text = l.shortURL(r, x.Slug)
		}
		writeQR(w, text, ext, q.Get("dl") != "", cmp.Or(q.Get("link"), "code"))
	}))
	mux.HandleFunc("POST /api/qr", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct{ Text, Name string }
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if _, err := qrMake(in.Text); err != nil {
			jsonErr(w, 400, err)
			return
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		if len(l.d.QRs) >= 2000 {
			jsonErr(w, 400, errors.New("you have 2,000 saved QR codes: delete some first"))
			return
		}
		q := &savedQR{ID: randomSlug(10), Name: cutText(in.Name, 120), Text: in.Text, Created: time.Now()}
		l.d.QRs = append(l.d.QRs, q)
		if err := l.saveLocked(); err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]any{"qr": q})
	}))
	mux.HandleFunc("DELETE /api/qr/{id}", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.d.QRs = slices.DeleteFunc(l.d.QRs, func(q *savedQR) bool { return q.ID == r.PathValue("id") })
		if err := l.saveLocked(); err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	l.readerRoutes(mux, api)
}
