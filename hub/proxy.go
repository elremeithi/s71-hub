package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var frameAncestors = regexp.MustCompile(`frame-ancestors[^;]*`)

// appProxy serves /app/<id>/... from the app's internal port, with the prefix removed.
func (h *Hub) appProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p := h.apps.Get(id)
	if p == nil || p.def.NoPage {
		http.NotFound(w, r)
		return
	}
	sess := h.auth.Session(r)
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer rpf.") {
		if sess == nil || !sess.Folders || id != "shelf" || !isHTTPS(r) {
			jsonErr(w, 401, errors.New("pair folder sync again"))
			return
		}
		if strings.HasPrefix(r.URL.Path, folderPiecePrefix+"/") {
			// Never forward the outer envelope to Shelf's unrestricted transfer router.
			if h.folderTx == nil || !h.appOn(id) || r.Header.Get("X-Shelf") != "1" {
				jsonErr(w, 403, errors.New("folder transfers unavailable"))
				return
			}
			h.folderTx.ServeHTTP(w, r)
			return
		}
		if h.folderTx != nil {
			w.Header().Set("X-RaidPilot-Folder-Pieces", "1")
		}
		r.Header.Del("Authorization")
		r.Header.Del("Cookie")
	}
	al := p.def.AppLogin
	if sess == nil && (al == nil || !appRequest(al, r)) {
		if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		http.Error(w, `{"error":"Not signed in to RaidPilot"}`, http.StatusUnauthorized)
		return
	}
	if !h.appOn(id) {
		http.Error(w, p.def.Name+" is switched off. Turn it on in RaidPilot: Settings, Services.", http.StatusServiceUnavailable)
		return
	}
	prefix := "/app/" + id
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	if sess == nil && al != nil && r.Method == http.MethodPost && rest == al.Path && !h.appLogin(w, r, al) {
		return
	}
	if rest == "" {
		http.Redirect(w, r, prefix+"/"+p.def.Entry, http.StatusSeeOther)
		return
	}
	if len(p.def.Allow) > 0 {
		ok := false
		for _, a := range p.def.Allow {
			if strings.HasPrefix(rest, a) {
				ok = true
			}
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
	}
	h.serveApp(w, r, p, prefix, rest, sess)
}

// appAtHost serves an app at its old address (see import.go): every path is the app's, and the
// app checks its own sign-in, as its old container did.
func (h *Hub) appAtHost(w http.ResponseWriter, r *http.Request, id string) {
	p := h.apps.Get(id)
	if p == nil || !slicesContains(hostApps, id) {
		http.NotFound(w, r)
		return
	}
	if !p.def.On() {
		http.Error(w, p.def.Name+" is switched off. Turn it on in RaidPilot: Settings, Services.", http.StatusServiceUnavailable)
		return
	}
	if al := p.def.AppLogin; al != nil && r.Method == http.MethodPost && r.URL.Path == al.Path && !h.appLogin(w, r, al) {
		return
	}
	h.serveApp(w, r, p, "", r.URL.Path, nil)
}

func (h *Hub) serveApp(w http.ResponseWriter, r *http.Request, p *Proc, prefix, rest string, sess *Session) {
	confirmed, ok := h.appConfirmed(w, r, p, rest, sess)
	if !ok {
		return
	}
	done, err := h.apps.use(r.Context(), p)
	if err != nil {
		http.Error(w, p.def.Name+": "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer done()
	target := &url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(p.def.Port)}
	rp := &httputil.ReverseProxy{
		FlushInterval: -1, // live updates (server-sent events) and video streaming
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = rest
			pr.Out.URL.RawPath = ""
			if raw := pr.In.URL.RawPath; raw != "" {
				pr.Out.URL.RawPath = strings.TrimPrefix(raw, prefix)
			}
			pr.Out.Host = pr.In.Host // apps build links and check origins against the address in the browser
			pr.SetXForwarded()
			if isHTTPS(pr.In) {
				pr.Out.Header.Set("X-Forwarded-Proto", "https")
			}
			for k := range pr.Out.Header {
				if strings.HasPrefix(strings.ToLower(k), "x-s71-") {
					pr.Out.Header.Del(k)
				}
			}
			pr.Out.Header.Set("X-S71-Prefix", prefix)
			if sess != nil { // without a hub sign-in the app checks its own token
				pr.Out.Header.Set("X-S71-Hub", h.cfg.Secret)
				pr.Out.Header.Set("X-S71-User", h.cfg.User)
				pr.Out.Header.Set("X-S71-Session", sess.ID)
				pr.Out.Header.Set("X-S71-Device", sess.Device)
				pr.Out.Header.Set("X-S71-Code-Kind", h.codeKind())
				if confirmed {
					pr.Out.Header.Set("X-S71-Confirmed", "1")
				}
			}
			stripHubCookie(pr.Out)
		},
		ModifyResponse: func(res *http.Response) error {
			hd := res.Header
			if hd.Get("X-Frame-Options") != "" {
				hd.Set("X-Frame-Options", "SAMEORIGIN")
			}
			for _, k := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
				if v := hd.Get(k); v != "" {
					hd.Set(k, frameAncestors.ReplaceAllString(v, "frame-ancestors 'self'"))
				}
			}
			if loc := hd.Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
				hd.Set("Location", prefix+loc)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			L.Once("proxy:"+p.def.ID, time.Minute, p.def.ID, "error", "not answering through the hub (%s %s): %v", r.Method, r.URL.Path, err)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(p.def.Name + " is not answering (it may still be starting). Open Settings > Apps in the hub to see its log."))
		},
	}
	rp.ServeHTTP(w, r)
}

// appConfirmed checks the code (or password) someone typed for a change in an app that needs one,
// by the same rule as the Server page. The app never sees it: it only hears that it was right.
func (h *Hub) appConfirmed(w http.ResponseWriter, r *http.Request, p *Proc, rest string, sess *Session) (confirmed, ok bool) {
	v := r.Header.Get("X-S71-Code")
	if v == "" || sess == nil || sess.App {
		return false, true
	}
	code, err := url.QueryUnescape(v) // a header can't hold every character a password can
	if err == nil {
		err = h.checkCode(r, code)
	}
	if err != nil {
		L.Warnf(p.def.ID, "%s %s refused: %v (%s)", r.Method, rest, err, clientIP(r))
		jsonErr(w, http.StatusForbidden, err)
		return false, false
	}
	L.Warnf(p.def.ID, "%s %s, confirmed with the code by %s", r.Method, rest, who(sess))
	return true, true
}

// appRequest reports whether a request without a hub sign-in should go to the app, which then
// checks its own sign-in: everything from its phone app, the app's web view (with the app's
// cookie) and TVs opening cast links. A browser opening a page without either is sent to the hub
// sign-in instead.
func appRequest(al *AppLogin, r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return true
	}
	if r.Header.Get("Authorization") != "" || r.URL.Query().Get("ct") != "" {
		return true
	}
	_, err := r.Cookie(al.Cookie)
	return err == nil
}

// appLogin answers a phone app's sign-in: it checks the hub user and password (or the app
// password), then swaps in the internal credentials so the app itself issues its usual token.
// It reports whether the request should go on to the app.
func (h *Hub) appLogin(w http.ResponseWriter, r *http.Request, al *AppLogin) bool {
	var in struct{ User, Password string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		jsonErr(w, http.StatusBadRequest, errors.New("bad request"))
		return false
	}
	if old := h.store.Get().Import.LoginFor[appOfLogin(h, al)]; old[1] != "" && h.auth.CheckLogin(r, in.User, in.Password, old[0], old[1]) {
		// the user and password of the app's old container, which its phone and PC apps still have
	} else if err := h.auth.CheckAppPassword(r, in.User, in.Password, al); err != nil {
		jsonErr(w, http.StatusUnauthorized, err)
		return false
	}
	user, pass := al.User, al.Password
	if al.Now != nil {
		pass = al.Now()
	}
	if ie := h.importedEnv(appOfLogin(h, al)); ie[al.UserEnv] != "" && ie[al.PassEnv] != "" {
		user, pass = ie[al.UserEnv], ie[al.PassEnv]
	}
	b, _ := json.Marshal(map[string]string{"user": user, "password": pass})
	r.Body = io.NopCloser(bytes.NewReader(b))
	r.ContentLength = int64(len(b))
	r.Header.Set("Content-Length", strconv.Itoa(len(b)))
	r.Header.Set("Content-Type", "application/json")
	return true
}

func stripHubCookie(r *http.Request) {
	cs := r.Cookies()
	if len(cs) == 0 {
		return
	}
	var keep []string
	for _, c := range cs {
		if c.Name != cookieName {
			keep = append(keep, c.Name+"="+c.Value)
		}
	}
	r.Header.Del("Cookie")
	if len(keep) > 0 {
		r.Header.Set("Cookie", strings.Join(keep, "; "))
	}
}

func appOfLogin(h *Hub, al *AppLogin) string {
	for _, d := range h.apps.Defs() {
		if d.AppLogin == al {
			return d.ID
		}
	}
	return ""
}
