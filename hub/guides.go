package main

import (
	"cmp"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Setup guides: for each service, what has to be done the first time, one small step after the
// other. The words and the steps are in web/assets/guides.js. This file tells the page which of
// them are done already, from what the hub has saved: it asks no other program, so it's quick
// enough to be called whenever a page opens. It never tells a setting itself, only that it's there.

type GuidesState struct {
	// Seen are the guides that opened by themselves once. They don't do that again, on any device.
	Seen []string `json:"seen,omitempty"`
	// Ticked are the steps you said are done, as "service.step": those the hub can't see itself,
	// such as opening a port in the router.
	Ticked []string `json:"ticked,omitempty"`
	// Quiet: no guide opens by itself.
	Quiet bool `json:"quiet,omitempty"`
}

var guideID, guideStep = regexp.MustCompile(`^[a-z]{2,20}$`), regexp.MustCompile(`^[a-z]{1,20}$`)

// setupDone lists the steps that are done, as "service.step".
func (h *Hub) setupDone() []string {
	st := h.store.Get()
	done := append([]string{}, st.Guides.Ticked...)
	is := func(step string, yes bool) {
		if yes && !slices.Contains(done, step) {
			done = append(done, step)
		}
	}
	// the hub itself
	key := env("UNRAID_URL", "") != "" && env("UNRAID_API_KEY", "") != ""
	is("unraid.key", key)
	is("unraid.actions", key && env("UNRAID_ACTION_API_KEY", "") != "")
	is("outside.address", strings.HasPrefix(env("HUB_PUBLIC_URL", ""), "https://"))
	is("outside.proxy", envBool("HUB_TRUST_PROXY", false))
	is("signin.code", h.cfg.TOTPSecret != "")
	is("signin.passkey", len(st.Login.Passkeys) > 0)
	is("signin.phone", len(st.UnlockKeys) > 0)
	is("backup.password", h.cfg.BackupPassword != "")
	is("backup.nightly", st.Backup.Nightly)
	if help, ok := h.helper(); ok {
		is("helper.on", true)
		is("helper.new", help.Version >= wakeHelperVersion)
	}
	for _, s := range h.auth.List() {
		is("phone.app", s.App && s.Kind == "android")
		is("windows.app", s.App && s.Kind == "windows")
	}
	is("gateway.address", st.Gateway.HubURL != "" && st.Gateway.Local != "")
	is("gateway.site", len(st.Gateway.Sites) > 0)
	is("signinapps.address", st.OIDC.Issuer != "")
	is("signinapps.app", len(st.OIDC.Apps) > 0)
	is("people.one", len(st.People) > 0)
	is("public.on", st.Public.Enabled)
	is("firewall.on", st.Firewall.Mode == "block" || st.Firewall.Mode == "allow")
	is("clipboard.on", !st.Clip.Off)
	// the apps
	is("shelf.files", shelfHasFiles())
	is("syncking.address", env("SYNCKING_ADDRESS", "") != "" || st.SyncServer.On && len(st.SyncServer.Addresses) > 0)
	is("syncserver.on", st.SyncServer.On)
	is("syncserver.address", len(st.SyncServer.Addresses) > 0)
	is("notes.folder", h.notesFolder() != "")
	if h.arrdeck != nil {
		h.arrdeck.fresh()
		h.arrdeck.mu.Lock()
		movies, find := false, false
		for _, s := range h.arrdeck.srv {
			movies = movies || s.Radarr != nil && s.Radarr.URL != "" || s.Sonarr != nil && s.Sonarr.URL != "" || s.Mangarr != nil && s.Mangarr.URL != "" || s.MangaHarbor != nil && s.MangaHarbor.URL != ""
			find = find || s.Prowlarr != nil && s.Prowlarr.URL != ""
		}
		h.arrdeck.mu.Unlock()
		is("arrdeck.server", movies)
		is("arrdeck.prowlarr", find)
	}
	is("dialdeck.browser", len(st.DialDeck.Devices) > 0 || st.DialDeck.Storage == "webdav" && st.DialDeck.DavURL != "")
	is("dialdeck.shots", st.DialDeck.ShotsMode != "off" && st.DialDeck.ShotsURL != "")
	if h.podcasts != nil && h.podcasts.Enabled() {
		is("podcasts.one", len(h.podcasts.subscribed()) > 0)
	}
	if h.pdfcraft.Enabled() {
		_, dir := h.pdfcraft.installed()
		is("pdfcraft.installed", dir != "")
	}
	if h.office != nil && h.office.Enabled() {
		_, dir := h.office.installed()
		is("office.installed", dir != "")
	}
	// the services
	is("pihole.connect", st.Pihole.URL != "")
	is("pihole.away", len(st.WG.Peers) > 0 || st.DNS.On && len(st.DNS.Phones) > 0)
	is("nginx.connect", st.Nginx.URL != "")
	is("nginx.defaults", st.Nginx.Defaults != nil && st.Nginx.Defaults.Domain != "")
	is("mail.address", st.Mail.addr() != "")
	is("mail.opens", st.Mail.OpenAs != "")
	is("calendars.on", st.Calendars.On)
	is("calendars.device", len(st.Calendars.Passwords) > 0)
	is("calendars.holidays", len(st.Calendars.Holidays) > 0 || st.Calendars.Hijri.On)
	if h.vault != nil {
		c := h.vault.conf()
		is("vaultwarden.on", c.On)
		is("vaultwarden.address", c.Address != "")
		is("vaultwarden.reached", c.Address != "" && c.Reached == c.Address)
	}
	is("torrents.prowlarr", st.Torrents.ProwlarrURL != "")
	is("torrents.qbit", st.Torrents.QbitURL != "")
	if h.links != nil {
		h.links.mu.Lock()
		is("links.feed", len(h.links.d.Feeds) > 0)
		h.links.mu.Unlock()
	}
	if h.timeline != nil {
		h.timeline.mu.Lock()
		is("timeline.phone", !h.timeline.status.LastUpload.IsZero())
		h.timeline.mu.Unlock()
	}
	is("timeline.countries", len(st.Timeline.Names) > 0)
	if h.places != nil {
		h.places.mu.Lock()
		is("places.one", len(h.places.list) > 0)
		h.places.mu.Unlock()
	}
	if h.documents != nil {
		h.documents.mu.Lock()
		is("documents.folder", h.documents.st.Folder != "")
		is("documents.one", len(h.documents.st.Docs) > 0)
		h.documents.mu.Unlock()
	}
	is("immich.folder", st.Photos.Folder != "")
	is("immich.connect", st.Photos.URL != "")
	is("immich.library", st.Photos.Library != "")
	if h.homenet != nil {
		h.homenet.mu.Lock()
		s := h.homenet.st.Settings
		h.homenet.mu.Unlock()
		is("homenet.plan", s.PlanDown > 0)
		is("homenet.ups", s.UPS != "")
	}
	is("browser.on", st.Browser.On)
	is("browser.connect", st.Browser.URL != "" && st.Browser.Key != "")
	if h.privacy != nil {
		h.privacy.mu.Lock()
		is("phoneprivacy.report", len(h.privacy.phones) > 0)
		h.privacy.mu.Unlock()
	}
	is("drop.on", st.Drop.On)
	is("drop.address", st.Drop.Address != "")
	is("apkclean.on", st.ApkClean.On)
	is("offsite.on", st.Offsite.On)
	is("offsite.connect", st.Offsite.URL != "" && st.Offsite.Key != "")
	is("offsite.password", st.Offsite.KeptKey)
	is("offsite.tried", !st.Offsite.Restored.IsZero())
	is("assistant.on", st.AI.On)
	is("assistant.model", st.AI.Engine == "external" && st.AI.URL != "" || st.AI.Engine != "external" && st.AI.Model != "")
	return done
}

// shelfHasFiles says whether the folder that Shelf shows is there and has something in it.
func shelfHasFiles() bool {
	d, err := os.Open(shelfShare())
	if err != nil {
		return false
	}
	defer d.Close()
	names, _ := d.Readdirnames(1)
	return len(names) > 0
}

func (h *Hub) guideRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/guides", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		hub, local := h.gateway.addresses()
		writeJSON(w, 200, map[string]any{
			"done": h.setupDone(), "seen": append([]string{}, h.store.Get().Guides.Seen...), "quiet": h.store.Get().Guides.Quiet,
			"home":  unraidAddr(), // the server's number at home, to show the right one in the examples
			"local": local, "hub": cmp.Or(strings.TrimRight(env("HUB_PUBLIC_URL", ""), "/"), hub),
			"proxy": envBool("HUB_TRUST_PROXY", false), "codeKind": h.codeKind(),
		})
	}))
	mux.HandleFunc("PUT /api/guides", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Quiet *bool }
		if readJSON(r, &in) != nil || in.Quiet == nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := h.store.Update(func(st *State) error { st.Guides.Quiet = *in.Quiet; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"quiet": *in.Quiet})
	}))
	mux.HandleFunc("PUT /api/guides/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Step string // one that's done; empty: the guide was opened
			Undo bool   // it isn't after all
		}
		id := r.PathValue("id")
		if !guideID.MatchString(id) || readJSON(r, &in) != nil || in.Step != "" && !guideStep.MatchString(in.Step) {
			jsonErr(w, 400, errors.New("there's no such guide"))
			return
		}
		add := func(l *[]string, x string) {
			if !slices.Contains(*l, x) && len(*l) < 400 {
				*l = append(slices.Clone(*l), x)
			}
		}
		err := h.store.Update(func(st *State) error {
			add(&st.Guides.Seen, id)
			switch step := id + "." + in.Step; {
			case in.Step == "":
			case in.Undo:
				st.Guides.Ticked = slices.DeleteFunc(slices.Clone(st.Guides.Ticked), func(x string) bool { return x == step })
			default:
				add(&st.Guides.Ticked, step)
			}
			return nil
		})
		if err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]any{"done": h.setupDone()})
	}))
	// A secret for an authenticator app, and a try of its code before the secret goes into the
	// container settings: a wrong one there would lock you out. The hub keeps neither.
	mux.HandleFunc("POST /api/guides/signin/code", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Secret, Code string }
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if in.Secret != "" {
			key, err := totpSecret(in.Secret)
			if err != nil || !totpMatches(key, in.Code) {
				jsonErr(w, 400, errors.New("that isn't the code the app shows now. Type the newest one; if it's still wrong, check the phone's clock"))
				return
			}
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		b := make([]byte, 20)
		rand.Read(b)
		sec := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
		out := map[string]any{"secret": sec}
		if c, err := qrMake("otpauth://totp/" + url.PathEscape("RaidPilot:"+h.cfg.User) + "?secret=" + sec + "&issuer=RaidPilot"); err == nil {
			out["qr"] = string(qrSVG(c))
		}
		writeJSON(w, 200, out)
	}))
}
