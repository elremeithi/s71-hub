package main

import (
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func jsonErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
}

// api wraps hub API handlers: signed in, and a custom header on changes (browsers cannot send it
// cross-site without a preflight, which blocks request forgery).
func (h *Hub) api(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := h.auth.Session(r)
		if s == nil {
			if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") && !appMay(r) {
				jsonErr(w, http.StatusForbidden, errors.New("an app can't do this: open the hub in a browser"))
				return
			}
			jsonErr(w, http.StatusUnauthorized, errors.New("not signed in"))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-S71") != "1" {
			jsonErr(w, http.StatusForbidden, errors.New("missing X-S71 header"))
			return
		}
		if (!s.App || r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/clip")) && !isOwnCheck(r) {
			h.approvals.MarkActive(time.Now()) // learning your usual hours
		}
		fn(w, r, s)
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "same-origin")
		if !strings.HasPrefix(r.URL.Path, "/app/") {
			hd.Set("X-Frame-Options", "SAMEORIGIN")
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Hub) routes() http.Handler {
	mux := http.NewServeMux()
	ak := newAuthentik(h)
	ak.routes(mux)
	h.mux = h.people.Wrap(mux) // each person gets their own hub
	static, _ := fs.Sub(webFS, "web")
	files := http.FileServerFS(static)

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.Handle("GET /assets/", assetCache(static, files))
	mux.Handle("GET /assets/scanner/{file}", scannerFiles(env("HUB_SCANNER_DIR", "/opt/s71/scanner")))
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if h.auth.Session(r) != nil {
			http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
			return
		}
		serveFile(w, static, "login.html")
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if h.auth.Session(r) == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		serveFile(w, static, "index.html")
	})
	// a signed-in device opens a sign-in request's QR code here (the request is in the #fragment)
	mux.HandleFunc("GET /login/approve", func(w http.ResponseWriter, r *http.Request) { serveFile(w, static, "approve.html") })
	// Other apps link here with a link for the isolated browser, in the #fragment. It asks first.
	mux.HandleFunc("GET /open", func(w http.ResponseWriter, r *http.Request) { serveFile(w, static, "open.html") })
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) { serveFile(w, static, "manifest.webmanifest") })
	// The service worker only shows code notifications and brings the hub forward when one is clicked.
	mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		serveFile(w, static, "sw.js")
	})

	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		f := h.gateway.loginFor(r.URL.Query().Get("gate"))
		writeJSON(w, 200, map[string]any{"authentik": ak.visible(r), "totp": h.auth.secondStep() != nil, "version": version, "ways": h.logins.WaysFor(f), "person": f.Person, "strong": f.Strong, "site": f.Site,
			"people": (f.Site == "" || f.People) && len(h.people.all()) > 0}) // then the page asks who you are
	})
	mux.HandleFunc("POST /api/login", h.loginPassword)
	h.piecesRoutes(mux)
	h.sessionRoutes(mux)
	h.menuRoute(mux)
	// for "What do I write here?" next to an address (web/assets/addrhelp.js)
	mux.HandleFunc("GET /api/containers", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		list, err := h.containersAt(r.Context(), h.nginx.defaults().Host)
		if err != nil {
			jsonErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, 200, map[string]any{"containers": list})
	}))
	mux.HandleFunc("GET /api/me", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, map[string]any{
			"user": h.cfg.User, "version": hubVersion(), "session": s.ID, "menu": searchFirst(r, h.menu()), "menuMode": h.modeView(),
			"apps": h.apps.Status(), "dialdeck": map[string]any{"enabled": h.dialdeck.Enabled()}, "podcasts": map[string]any{"enabled": h.podcasts.Enabled()}, "office": map[string]any{"enabled": h.office.Enabled()}, "pdfcraft": map[string]any{"enabled": h.pdfcraft.Enabled()}, "pihole": map[string]any{"enabled": h.pihole.Enabled()}, "nginx": map[string]any{"enabled": h.nginx.Enabled()}, photosService: map[string]any{"enabled": h.photos.Enabled()}, "mail": map[string]any{"enabled": h.mail.Enabled(), "app": h.store.Get().Mail.app(), "openAs": h.store.Get().Mail.OpenAs, "open": h.store.Get().Mail.open()}, "torrents": map[string]any{"enabled": h.torrents.Enabled()}, "links": map[string]any{"enabled": h.links.Enabled()}, "timeline": map[string]any{"enabled": h.timeline.Enabled()}, "assistant": map[string]any{"on": h.store.Get().AI.On}, "browser": map[string]any{"enabled": h.browser.Enabled()}, "arrdeck": map[string]any{"enabled": h.apps.Get("arrdeck").def.On()}, "drop": map[string]any{"enabled": h.drop.Enabled()}, "services": h.services(),
			"pctools":         map[string]any{"enabled": h.pctools.Enabled()},
			placesApp:         map[string]any{"enabled": h.places.Enabled()},
			documentsApp:      map[string]any{"enabled": h.documents.Enabled()},
			homenetApp:        map[string]any{"enabled": h.homenet.Enabled()},
			"sms":             map[string]any{"enabled": h.serviceOn("sms")},
			phonePrivacy:      map[string]any{"enabled": h.privacy.Enabled()},
			apkCleaner:        map[string]any{"enabled": h.apk.Enabled()},
			"calendars":       map[string]any{"enabled": h.calendars.Enabled()},
			vaultApp:          h.vault.brief(r),
			"backupEncrypted": h.cfg.BackupPassword != "", "versions": h.versionList(), "checkup": h.check.brief(),
		})
	}))
	mux.HandleFunc("GET /api/apps/{id}/logs", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if r.PathValue("id") == "dialdeck" {
			writeJSON(w, 200, map[string]any{"lines": h.dialdeck.logs.all()})
			return
		}
		p := h.apps.Get(r.PathValue("id"))
		if p == nil {
			jsonErr(w, 404, errors.New("no such app"))
			return
		}
		writeJSON(w, 200, map[string]any{"lines": p.logs.all()})
	}))
	mux.HandleFunc("POST /api/apps/{id}/restart", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		id := r.PathValue("id")
		if id == "dialdeck" {
			h.dialdeck.RestartWorker()
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		if h.apps.Get(id) == nil {
			jsonErr(w, 404, errors.New("no such app"))
			return
		}
		go func() { h.apps.Stop(id); h.apps.Start(id) }()
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/guard/stop-array", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		log.Printf("ransomware alert: %s asked to stop the array (session %s)", h.cfg.User, s.ID)
		if err := h.guard.StopArray(); err != nil {
			jsonErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	mux.HandleFunc("POST /api/guard/expected", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Hours int }
		_ = readJSON(r, &in)
		h.guard.Expected(in.Hours)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	mux.HandleFunc("GET /api/activity", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		h.sampler.apiActivity(w, h.guard, h.transfers)
	}))
	h.transfers.routes(mux)
	// Desktop and phone apps sign in here and get a bearer token (listed under Settings → Signed-in
	// devices, where it can be signed out). With two-step sign-in on, the app asks for the code.
	mux.HandleFunc("POST /api/app/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			User, Password, Code, Device, Kind string
			Folders                            bool
		}
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		x := h.at(in.User)
		if needCode, err := x.auth.checkLogin(r, in.User, in.Password, in.Code); err != nil {
			// The code is asked for whoever it is when the owner has one, so nothing here says which names there are.
			if needCode || h.auth.secondStep() != nil && strings.TrimSpace(in.Code) == "" && !strings.HasPrefix(err.Error(), "too many") {
				msg := errNeedCode.Error()
				if !needCode && len(h.people.all()) > 0 {
					msg = "Wrong username or password, or the code from your authenticator app is missing"
				}
				writeJSON(w, 401, map[string]any{"error": msg, "needCode": true})
				return
			}
			jsonErr(w, 401, err)
			return
		}
		dev := strings.TrimSpace(in.Device)
		if dev == "" {
			dev = "App"
		}
		held, ask, away := x.approvals.SignIn(r, dev, true)
		if held != nil {
			L.Warnf("auth", "app sign-in held for approval on the phone: %s from %s", dev, clientIP(r))
			jsonErr(w, 403, errors.New("this sign-in waits for your approval on your phone: approve it, then sign in again"))
			return
		}
		var tok, folder string
		var s *Session
		if in.Folders {
			if in.Kind != "windows" || !isHTTPS(r) || !validPhoneGrants([]string{"clipboard", "folders"}, x.phoneServices()) {
				jsonErr(w, 403, errors.New("Windows folder sync needs HTTPS and access to Clipboard and Files"))
				return
			}
			tok, s = x.auth.newPhoneToken(r, in.Device, in.Kind, []string{"clipboard", "folders"}, false)
			folder, _ = x.auth.issueAppToken(r, "Folders · "+s.Device, "windows", nil, true, s.ID)
		} else {
			tok, s = x.auth.NewAppSession(r, in.Device, in.Kind)
		}
		if ask {
			x.approvals.Signed(s.ID, s.Device, s.IP, away)
		}
		x.record(SignInRecord{Method: "app", OK: true, Device: s.Device, IP: s.IP, Where: h.where(r)})
		L.Infof("auth", "app signed in: %s%s (%s) from %s", x.by(), s.Device, map[string]string{"": "app", "windows": "Windows app", "android": "phone app"}[s.Kind], s.IP)
		out := map[string]any{"token": tok, "id": s.ID, "user": x.cfg.User, "version": version}
		if folder != "" {
			out["folders"] = "rpf." + folder
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, out)
	})

	h.logRoutes(mux)
	h.ai.routes(mux)
	h.importRoutes(mux)
	h.panicRoutes(mux)
	h.serverRoutes(mux)
	h.unraidRoutes(mux)
	h.smbRoutes(mux)
	h.unlockKeyRoutes(mux)
	h.approvalRoutes(mux)
	h.loginRoutes(mux)
	h.peopleRoutes(mux)
	h.gateway.routes(mux)
	h.oidc.routes(mux)
	h.dialdeck.routes(mux)
	h.shareRoutes(mux)
	h.downloads.routes(mux)
	h.podcasts.routes(mux)
	h.office.routes(mux)
	h.pdfcraft.routes(mux)
	h.arrayPilotRoutes(mux, nil)
	h.migrationRoutes(mux, migrationWorker)
	h.serviceRoutes(mux)
	h.guideRoutes(mux)
	h.pihole.routes(mux)
	h.pihole.dynamicRoutes(mux)
	h.nginx.routes(mux)
	h.photos.routes(mux)
	if h.check != nil {
		h.check.routes(mux)
	}
	h.mail.routes(mux)
	h.torrents.routes(mux)
	h.links.routes(mux)
	h.timeline.routes(mux)
	h.pctools.routes(mux)
	h.places.routes(mux)
	h.smsRoutes(mux)
	h.documents.routes(mux)
	h.homenet.routes(mux)
	h.deviceRoutes(mux)
	h.search.routes(mux)
	mux.HandleFunc("GET /api/market-news/{feed}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if h.main == nil && !h.store.Get().MenuMode.visible(menuChoice{ID: "marketnews", Kind: "Online"}) {
			http.Error(w, "Market news is off in your preset", 403)
			return
		}
		marketNews(w, r, s)
	}))
	h.phoneApps.routes(mux)
	h.privacy.routes(mux)
	h.phones.routes(mux)
	h.dns.routes(mux)
	h.syncServer.routes(mux)
	h.calendars.routes(mux)
	h.vault.routes(mux)
	h.browser.routes(mux)
	h.offsite.routes(mux)
	h.drop.routes(mux)
	h.apk.routes(mux)
	h.backups.routes(mux)

	h.firewallRoutes(mux)
	h.clipRoutes(mux)
	h.glanceRoutes(mux)
	h.statusRoutes(mux, func(w http.ResponseWriter) { serveFile(w, static, "status.html") })
	mux.HandleFunc("/app/{id}/", h.appProxy)
	mux.HandleFunc("/app/{id}", h.appProxy)
	return h.links.Wrap(h.appHosts(securityHeaders(h.mux)))
}

// sessionRoutes are signing out, and the devices signed in: the owner's, or a person's (people.go).
func (h *Hub) sessionRoutes(mux *http.ServeMux) {
	h.phoneSyncRoutes(mux)
	h.phonePairRoutes(mux)
	mux.HandleFunc("POST /api/logout", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		h.pdfcraft.closePDF(s.ID)
		h.auth.EndSession(w, r)
		L.Infof("auth", "signed out: %s", who(s))
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/app/logout", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		h.pdfcraft.closePDF(s.ID)
		h.auth.Revoke(s.ID)
		h.clip.Kick(s.ID)
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("GET /api/sessions", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		list := h.auth.List()
		slices.SortFunc(list, func(a, b Session) int { return b.Seen.Compare(a.Seen) })
		writeJSON(w, 200, map[string]any{"sessions": list, "current": s.ID})
	}))
	mux.HandleFunc("DELETE /api/sessions/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		ok := h.auth.Revoke(r.PathValue("id"))
		h.clip.Kick(r.PathValue("id"))
		L.Infof("auth", "a signed-in device was signed out by %s (session %s)", who(s), shortID(r.PathValue("id")))
		writeJSON(w, 200, map[string]bool{"ok": ok})
	}))
}

// menuRoute keeps the order of the menu.
func (h *Hub) menuRoute(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/menu", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Order []string }
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		valid := h.allMenuIDs()
		var order []string
		for _, id := range in.Order {
			if slices.Contains(valid, id) && !slices.Contains(order, id) {
				order = append(order, id)
			}
		}
		if err := h.store.Update(func(st *State) error { st.MenuOrder = order; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]any{"menu": searchFirst(r, h.menu())})
	}))
}

func serveFile(w http.ResponseWriter, fsys fs.FS, name string) {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	ct := "text/html; charset=utf-8"
	if strings.HasSuffix(name, ".webmanifest") {
		ct = "application/manifest+json"
	} else if strings.HasSuffix(name, ".js") {
		ct = "text/javascript; charset=utf-8"
	}
	if strings.HasSuffix(name, ".html") {
		b = stampAssets(b)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

func safeNext(n string) string {
	if u, err := url.Parse(n); err == nil && strings.HasPrefix(n, "/") && !strings.HasPrefix(n, "//") && u.Host == "" {
		return n
	}
	return "/"
}

func (h *Hub) allMenuIDs() []string {
	if h.main != nil {
		return personMenuIDs()
	}
	// Dashboard is the home page, so it has no menu entry of its own.
	ids := []string{}
	for _, d := range h.apps.Defs() {
		if d.ID != "raidpilot" && !d.NoPage {
			ids = append(ids, d.ID)
		}
	}
	return append(ids, notesApp, documentsApp, "dialdeck", "podcasts", "office", "pdfcraft", "pihole", nginxService, "mail", calendarsApp, vaultApp, "torrents", "links", "timeline", placesApp, photosService, homenetApp, isolatedBrowser, "pctools", phonePrivacy, "sms", dropApp, apkCleaner)
}

// menu returns the enabled apps in the saved order: the order set in the hub wins, then the
// container setting HUB_MENU_ORDER, then the built-in order.
type MenuItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

func (h *Hub) menuOrder() []string {
	all := h.allMenuIDs()
	order := h.store.Get().MenuOrder
	if len(order) == 0 {
		order = h.cfg.MenuOrder
	}
	seen := map[string]bool{}
	var ids []string
	for _, id := range append(append([]string{}, order...), all...) {
		if slices.Contains(all, id) && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func (h *Hub) menu() []MenuItem {
	if h.main != nil {
		return h.personMenu()
	}
	out := []MenuItem{}
	for _, id := range h.menuOrder() {
		if id == "dialdeck" {
			if h.dialdeck.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "DialDeck"})
			}
			continue
		}
		if id == "pdfcraft" {
			if h.pdfcraft.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "PdfCraft"})
			}
			continue
		}
		if id == "office" {
			if h.office.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Office"})
			}
			continue
		}
		if id == "mail" {
			if h.mail.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Mail"})
			}
			continue
		}
		if id == calendarsApp {
			if h.calendars.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Calendar & contacts"})
			}
			continue
		}
		if id == vaultApp {
			if h.vault.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Vaultwarden"})
			}
			continue
		}
		if id == isolatedBrowser {
			if h.browser.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Isolated browser"})
			}
			continue
		}
		if id == "torrents" {
			if h.torrents.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Torrents"})
			}
			continue
		}
		if id == "pihole" {
			if h.pihole.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Pi-hole"})
			}
			continue
		}
		if id == nginxService {
			if h.nginx.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Nginx"})
			}
			continue
		}
		if id == photosService {
			if h.photos.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Immich"})
			}
			continue
		}
		if id == "timeline" {
			if h.timeline.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Timeline"})
			}
			continue
		}
		if id == notesApp {
			if h.notesOn() {
				out = append(out, notesItem())
			}
			continue
		}
		if id == documentsApp {
			if h.documents.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Documents"})
			}
			continue
		}
		if id == homenetApp {
			if h.homenet.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Home network"})
			}
			continue
		}
		if id == placesApp {
			if h.places.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Places"})
			}
			continue
		}
		if id == "sms" {
			if h.serviceOn(id) {
				out = append(out, MenuItem{ID: id, Name: "SMS Sync"})
			}
			continue
		}
		if id == phonePrivacy {
			if h.privacy.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Phone privacy"})
			}
			continue
		}
		if id == "pctools" {
			if h.pctools.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Tools"})
			}
			continue
		}
		if id == apkCleaner {
			if h.apk.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "App cleaner"})
			}
			continue
		}
		if id == dropApp {
			if h.drop.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Drop"})
			}
			continue
		}
		if id == "links" {
			if h.links.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Reader & Links"})
			}
			continue
		}
		if id == "podcasts" {
			if h.podcasts.Enabled() {
				out = append(out, MenuItem{ID: id, Name: "Podcasts"})
			}
			continue
		}
		p := h.apps.Get(id)
		if p.def.On() {
			out = append(out, MenuItem{ID: id, Name: p.def.Name, Path: "/app/" + id + "/" + p.def.Entry})
		}
	}
	return out
}

// loginPassword is the sign-in with the password (and authenticator code): always there.
func (h *Hub) loginPassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ User, Password, Code string }
	if readJSON(r, &in) != nil {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	x := h.at(in.User) // whose name it is: nobody's is checked as the owner's, and refused
	if needCode, err := x.auth.checkLogin(r, in.User, in.Password, in.Code); err != nil {
		if needCode {
			writeJSON(w, 401, map[string]any{"error": err.Error(), "needCode": true})
			return
		}
		if err.Error() == "wrong username or password" || err.Error() == "wrong username, password or code" {
			h.notices.loginFailure()
		}
		x.record(SignInRecord{Method: "password", Device: deviceName(r), IP: clientIP(r), Where: h.where(r), Note: err.Error()})
		jsonErr(w, 401, err)
		return
	}
	held, ask, away := x.approvals.SignIn(r, deviceName(r), false)
	if held != nil {
		L.Warnf("auth", "sign-in held for approval on the phone: %s from %s", deviceName(r), clientIP(r))
		writeJSON(w, 403, map[string]any{"error": "This sign-in waits for your approval on your phone.", "approval": held.ID, "ticket": held.ticket, "expires": held.Expires})
		return
	}
	id := x.auth.NewSession(w, r)
	x.approvals.MarkActive(time.Now())
	if ask {
		x.approvals.Signed(id, deviceName(r), clientIP(r), away)
	}
	L.Infof("auth", "signed in on the web page: %s%s from %s", x.by(), deviceName(r), clientIP(r))
	x.record(SignInRecord{Method: "password", OK: true, Device: deviceName(r), IP: clientIP(r), Where: h.where(r)})
	writeJSON(w, 200, map[string]bool{"ok": true})
}
