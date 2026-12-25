package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// An app's own port: the hub also serves each app on a port of its own, set in the container
// settings, so a reverse proxy, a tunnel or a bookmark can point straight at it, as at the app's
// old container. Every path there is the app's. Apps with their own sign-in (Shelf, Flowchat,
// FastDAV) check it themselves, as at an old address (see appAtHost). Dashboard and Syncking never
// had one: there the hub's sign-in comes first, served under /.s71/ so it can't clash with the app.

// ownPorts are each app's setting (the container port) and its default.
var ownPorts = map[string][2]string{
	"shelf":     {"SHELF_PORT", "8180"},
	"raidpilot": {"RAIDPILOT_PORT", "8181"},
	"syncking":  {"SYNCKING_WEB_PORT", "8182"},
	"fastdav":   {"FASTDAV_WEB_PORT", "8183"},
	"flowchat":  {"FLOWCHAT_PORT", "8184"},
	"arrdeck":   {"ARRDECK_PORT", "8185"},
}

// ownPortSetting is an app's own container port, or "" when it's turned off (off or 0).
func ownPortSetting(id string) string {
	s, ok := ownPorts[id]
	if !ok {
		return ""
	}
	v := strings.TrimSpace(env(s[0], s[1]))
	if v == "" || strings.EqualFold(v, "off") || v == "0" {
		return ""
	}
	return v
}

// hubLoginPrefix is where the hub's sign-in is served on the own port of an app without one.
const hubLoginPrefix = "/.s71"

// ownPortErr reports why an app's own port can't be used, or nil.
func ownPortErr(port string, taken map[string]string) error {
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%q is not a port number (1-65535)", port)
	}
	if n >= 47801 && n <= 47999 { // from 47900: other people's own apps (people_apps.go)
		return fmt.Errorf("port %d is kept for the apps inside the hub", n)
	}
	if other, ok := taken[strconv.Itoa(n)]; ok {
		return fmt.Errorf("port %d is already used by %s", n, other)
	}
	return nil
}

// portOf returns the port of a listen address like ":8080" or "0.0.0.0:8080".
func portOf(addr string) string {
	if _, p, err := net.SplitHostPort(addr); err == nil {
		return p
	}
	return strings.TrimPrefix(addr, ":")
}

// ownPortHandler serves one app on its own port.
func (h *Hub) ownPortHandler(id string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			_, _ = w.Write([]byte("ok"))
			return
		}
		if slicesContains(hostApps, id) {
			h.appAtHost(w, r, id)
			return
		}
		if id == "arrdeck" {
			h.pagePortHandler("app/arrdeck").ServeHTTP(w, r)
			return
		}
		h.appBehindHubLogin(w, r, id)
	})
}

// pagePortHandler serves the whole hub on an app's own port (ArrDeck's): everything is the hub
// as usual, its sign-in included, but it opens at that page instead of Dashboard. So an address
// pointed at this port works for the hub too, as it did when ArrDeck was a page of the hub.
func (h *Hub) pagePortHandler(page string) http.Handler {
	hub := securityHeaders(h.mux)
	open := `<script>if(!location.hash)location.hash='#/` + page + `'</script>`
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" || r.Method != http.MethodGet {
			hub.ServeHTTP(w, r)
			return
		}
		if h.auth.whose(r) != "" { // somebody else's RaidPilot, which doesn't have the page
			hub.ServeHTTP(w, r)
			return
		}
		if h.auth.Session(r) == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		b, err := fs.ReadFile(webFS, "web/index.html")
		if err != nil {
			http.Error(w, "missing page", 500)
			return
		}
		b = stampAssets(b)
		html := strings.Replace(string(b), `<script src="/assets/hub.js?`, open+`<script src="/assets/hub.js?`, 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		_, _ = w.Write([]byte(html))
	})
}

// appBehindHubLogin serves an app without a sign-in of its own (Dashboard, Syncking) on its own
// port: signed in to the hub, the whole site is the app; otherwise the hub's sign-in page.
func (h *Hub) appBehindHubLogin(w http.ResponseWriter, r *http.Request, id string) {
	if rest, ok := strings.CutPrefix(r.URL.Path, hubLoginPrefix+"/"); ok {
		switch {
		case r.Method == http.MethodGet && rest == "login":
			if h.auth.Session(r) != nil {
				http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
				return
			}
			if h.auth.whose(r) != "" {
				notOwners(w, "This app")
				return
			}
			h.ownPortLogin(w)
		case r.Method == http.MethodGet && rest == "login/approve":
			h.ownPortPage(w, "approve.html")
		case strings.HasPrefix(rest, "assets/") || rest == "api/config" || rest == "api/login" || rest == "api/login/wait" ||
			slicesContains(loginPublic, rest) || strings.HasPrefix(rest, "api/login/requests"):
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/" + rest
			r2.URL.RawPath = ""
			r2.Header.Set("X-S71-Base", hubLoginPrefix) // so a QR code's link comes back here
			h.mux.ServeHTTP(w, r2)
		default:
			http.NotFound(w, r)
		}
		return
	}
	p := h.apps.Get(id)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	if !p.def.On() {
		http.Error(w, p.def.Name+" is switched off. Turn it on in RaidPilot: Settings, Services.", http.StatusServiceUnavailable)
		return
	}
	s := h.auth.Session(r)
	if s == nil && h.auth.whose(r) != "" {
		notOwners(w, p.def.Name)
		return
	}
	if s == nil || s.App {
		if r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/api/") {
			http.Redirect(w, r, hubLoginPrefix+"/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		http.Error(w, "Sign in to RaidPilot first.", http.StatusUnauthorized)
		return
	}
	h.approvals.MarkActive(time.Now())
	h.serveApp(w, r, p, "", r.URL.Path, s)
}

// ownPortLogin is the hub's sign-in page, with its files under /.s71/.
func (h *Hub) ownPortLogin(w http.ResponseWriter) { h.ownPortPage(w, "login.html") }

func (h *Hub) ownPortPage(w http.ResponseWriter, name string) {
	b, err := fs.ReadFile(webFS, "web/"+name)
	if err != nil {
		http.Error(w, "missing page", 500)
		return
	}
	page := strings.ReplaceAll(string(b), `"/assets/`, `"`+hubLoginPrefix+`/assets/`)
	page = strings.ReplaceAll(page, `<link rel="manifest" href="/manifest.webmanifest">`, "")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(page))
}

// portsTaken are the container ports already listening (the host side of a port mapping can differ).
func (h *Hub) portsTaken() map[string]string {
	taken := map[string]string{
		"8443":                        "FastDAV",
		env("SYNCKING_PORT", "38400"): "Syncking",
		syncServerListenPort():        "the Syncking server",
	}
	taken[portOf(h.cfg.Listen)] = "the hub"
	return taken
}

// appPortServers makes the servers for the apps' own ports. A port that can't be used is logged
// and left out; the hub and the other apps carry on.
func (h *Hub) appPortServers() []*http.Server {
	taken := h.portsTaken()
	var out []*http.Server
	for _, d := range h.apps.Defs() {
		if d.OwnPort == "" || d.Locked { // also for apps switched off in the hub, which can be turned back on
			continue
		}
		if err := ownPortErr(d.OwnPort, taken); err != nil {
			L.Errorf(d.ID, "own port not opened: %v. Change it in the container settings.", err)
			continue
		}
		taken[d.OwnPort] = d.Name
		out = append(out, &http.Server{
			Addr:              ":" + d.OwnPort,
			Handler:           requestLog(h.panic.Wrap(h.firewall.Wrap(h.ownPortHandler(d.ID)))),
			ReadHeaderTimeout: 20 * time.Second,
			ConnState:         h.panic.ConnState,
			ErrorLog:          log.New(L, "[http "+d.ID+"] ", 0),
		})
		how := "with its own sign-in"
		if !slicesContains(hostApps, d.ID) {
			how = "behind the hub's sign-in"
		}
		L.Infof(d.ID, "also served on its own port %s, %s", d.OwnPort, how)
	}
	return out
}

// serveAppPorts starts the apps' own ports.
func serveAppPorts(srvs []*http.Server) {
	for _, s := range srvs {
		go func(s *http.Server) {
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				L.Errorf("hub", "own port %s: %v", portOf(s.Addr), err)
			}
		}(s)
	}
}
