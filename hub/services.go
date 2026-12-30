package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Services can be switched off in the hub's settings while it runs, to save memory and CPU: an
// app stops, a hub service stops answering and leaves the menu, and the assistant unloads its
// model. Their data stays, and is still backed up. ENABLE_<ID>=false in the container settings
// still switches one off for good: the hub can't turn that back on.

// envOn says whether the container settings allow a service (ENABLE_<ID>, on by default).
func envOn(id string) bool { return envBool("ENABLE_"+strings.ToUpper(id), true) }

// nativeServices are the services the hub runs itself, apart from the assistant.
var nativeServices = []string{notesApp, documentsApp, "dialdeck", "podcasts", "office", "pdfcraft", "pihole", nginxService, "mail", "torrents", "links", "timeline", placesApp, photosService, homenetApp, "pctools", phonePrivacy, "sms"}

// mailServices are the mail apps, each with a switch of its own. Mail is one of them at a time:
// switching one on switches the other off, and with both off there is no Mail in the hub.
// "mail" as a whole still works too: the last one used, or none.
var mailServices = []string{mailFastmail, mailThunderbird}

// isMail says whether a switch is Mail's, or one of its apps'.
func isMail(id string) bool { return id == "mail" || slices.Contains(mailServices, id) }

// serviceOn says whether a service the hub runs itself is allowed and not switched off.
func (h *Hub) serviceOn(id string) bool {
	if h != nil && h.main != nil {
		return h.main.serviceOn(id) && h.may(id)
	}
	return envOn(id) && (h == nil || h.store == nil || !h.store.isOff(id))
}

func (st *Store) isOff(id string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Contains(st.s.Off, id)
}

// Service is one row of the Services settings.
type Service struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	On     bool   `json:"on"`
	Locked bool   `json:"locked"` // off in the container settings
	// Env is the setting that locked it, when that isn't ENABLE_<ID>; Note says more under the name.
	Env  string `json:"env,omitempty"`
	Note string `json:"note,omitempty"`
}

func (h *Hub) services() []Service {
	out := []Service{}
	for _, d := range h.apps.Defs() {
		on := d.On()
		if d.ID == vaultApp { // it can be on and still wait for its address
			on = h.vault.Enabled()
		}
		out = append(out, Service{ID: d.ID, Name: d.Name, On: on, Locked: d.Locked})
	}
	names := map[string]string{notesApp: "Notes", documentsApp: "Documents", "dialdeck": "DialDeck", "podcasts": "Podcasts", "office": "Office", "pdfcraft": "PdfCraft", "pihole": "Pi-hole", nginxService: "Nginx", "torrents": "Torrents", "links": "Reader & Links", "timeline": "Timeline", placesApp: "Places", photosService: "Immich", homenetApp: "Home network", "pctools": "Tools", phonePrivacy: "Phone privacy", "sms": "SMS Sync"}
	for _, id := range nativeServices {
		if id == "mail" {
			for _, app := range mailServices {
				out = append(out, Service{ID: app, Name: mailApps[app].name, On: h.serviceOn(id) && h.store.Get().Mail.app() == app, Locked: !envOn(id),
					Env: "ENABLE_MAIL", Note: "Mail app, one at a time. With both off, Mail is gone from the hub."})
			}
			continue
		}
		s := Service{ID: id, Name: names[id], On: h.serviceOn(id), Locked: !envOn(id)}
		if id == notesApp {
			s.Note = "A page of its own for your notes. Flowchat keeps them, so it has to be on too."
		}
		out = append(out, s)
	}
	out = append(out, Service{ID: isolatedBrowser, Name: "Isolated browser", On: h.browser.Enabled(), Locked: !h.browser.allowed()})
	out = append(out, Service{ID: offsiteCopy, Name: "Off-site copy", On: h.offsite.Enabled(), Locked: !h.offsite.allowed()})
	out = append(out, Service{ID: dropApp, Name: "Drop", On: h.drop.Enabled(), Locked: !h.drop.allowed()})
	out = append(out, Service{ID: apkCleaner, Name: "App cleaner", On: h.apk.Enabled(), Locked: !h.apk.allowed(), Note: "Takes trackers out of Android apps you upload."})
	return append(out, Service{ID: "assistant", Name: "Assistant", On: h.store.Get().AI.On})
}

// setService switches a service on or off, at once and across restarts of the hub.
func (h *Hub) setService(id string, on bool) error {
	if id == "assistant" {
		if err := h.store.Update(func(st *State) error { st.AI.On = on; return nil }); err != nil {
			return err
		}
		go h.ai.eng.Apply()
		return nil
	}
	if app := id; slices.Contains(mailServices, app) {
		if on && envOn("mail") {
			if err := h.store.Update(func(st *State) error { st.Mail.App = app; return nil }); err != nil {
				return err
			}
		}
		if !on && h.store.Get().Mail.app() != app {
			return nil // the other one is Mail, or Mail is off: this one is off already
		}
		id = "mail"
	}
	p := h.apps.Get(id)
	if p == nil && id != isolatedBrowser && id != offsiteCopy && id != dropApp && id != apkCleaner && !slices.Contains(nativeServices, id) {
		return errNoService
	}
	if on && !envOn(id) {
		return fmt.Errorf("it's switched off in the container settings (ENABLE_%s=false): change that in Unraid, Docker tab, Edit", strings.ToUpper(id))
	}
	if id == syncServer {
		if err := h.syncServer.Switch(on); err != nil {
			return err
		}
		go h.syncServer.Apply()
		return nil
	}
	if id == calendarsApp {
		return h.calendars.Switch(on)
	}
	if id == vaultApp {
		return h.vault.Switch(on)
	}
	if id == isolatedBrowser { // off until it's switched on
		return h.store.Update(func(st *State) error { st.Browser.On = on; return nil })
	}
	if id == offsiteCopy {
		return h.store.Update(func(st *State) error { st.Offsite.On = on; return nil })
	}
	if id == dropApp {
		return h.drop.Switch(on)
	}
	if id == apkCleaner {
		return h.apk.Switch(on)
	}
	if err := h.store.Update(func(st *State) error {
		st.Off = slices.DeleteFunc(st.Off, func(x string) bool { return x == id })
		if !on {
			st.Off = append(st.Off, id)
		}
		return nil
	}); err != nil {
		return err
	}
	if h.people != nil && isPersonService(id) {
		go h.people.Follow()
	}
	switch {
	case p != nil:
		go h.apps.SetOn(id, on)
	case id == "dialdeck" && on:
		go h.dialdeck.StartWorker()
	case id == "dialdeck":
		go h.dialdeck.StopWorker()
	case id == "pihole" && h.phones != nil:
		go h.phones.Apply()
		if h.dns != nil {
			go h.dns.Apply()
		}
	}
	return nil
}

var errNoService = errors.New("no such service")

func (h *Hub) serviceRoutes(mux *http.ServeMux) {
	h.modeRoute(mux)
	mux.HandleFunc("PUT /api/services/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			On bool `json:"on"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		id := r.PathValue("id")
		if id == syncServer && s.App { // it opens a port to the internet
			jsonErr(w, 403, errAppSyncServer)
			return
		}
		if id == calendarsApp && s.App {
			jsonErr(w, 403, errAppCalendars)
			return
		}
		if id == vaultApp && s.App {
			jsonErr(w, 403, errAppVault)
			return
		}
		if id == isolatedBrowser && s.App {
			jsonErr(w, 403, errAppBrowser)
			return
		}
		if id == offsiteCopy && s.App {
			jsonErr(w, 403, errAppOffsite)
			return
		}
		if id == dropApp && s.App { // it opens a port to strangers
			jsonErr(w, 403, errAppDrop)
			return
		}
		if id == apkCleaner && s.App {
			jsonErr(w, 403, errAppApk)
			return
		}
		if err := h.setService(id, in.On); err != nil {
			code := 409
			if errors.Is(err, errNoService) {
				code = 404
			}
			jsonErr(w, code, err)
			return
		}
		if h.main == nil && s.Person == "" {
			// Only a filtered preset needs the full menu to reconstruct hidden
			// shortcuts. Standalone service handlers can run without a drawer.
			var choices []menuChoice
			mode := h.store.Get().MenuMode.Mode
			if mode == "Mobile" || mode == "Cloud" {
				choices = h.menuChoices()
			}
			if err := h.store.Update(func(st *State) error {
				if st.MenuMode.Mode != mode {
					return errors.New("preset changed, reload settings")
				}
				manualMode(st, choices)
				st.MenuMode.Hidden = slices.DeleteFunc(st.MenuMode.Hidden, func(x string) bool { return x == id || isMail(id) && x == "mail" })
				st.MenuMode.Revision++
				return nil
			}); err != nil {
				jsonErr(w, 500, err)
				return
			}
		}
		L.Infof("hub", "%s switched %s %s", who(s), id, map[bool]string{true: "on", false: "off"}[in.On])
		out := map[string]any{"ok": true}
		if isMail(id) && h.mail != nil {
			out["note"] = h.mail.follow(r.Context())
		}
		if id == isolatedBrowser {
			ctx, cancel := context.WithTimeout(r.Context(), browserStart)
			out["note"] = h.browser.Switch(ctx, in.On)
			cancel()
			if in.On && h.store.Get().Browser.URL == "" {
				out["note"] = "Switched on. Now set it up: Isolated browser, in the menu."
			}
		}
		if id == offsiteCopy {
			ctx, cancel := context.WithTimeout(r.Context(), offsiteStart)
			out["note"] = h.offsite.Switch(ctx, in.On)
			cancel()
			if in.On && !h.store.Get().Offsite.ready() {
				out["note"] = "Switched on. Now set it up: Backup & restore, Off-site copy."
			}
		}
		if id == dropApp && in.On && h.store.Get().Drop.Address == "" {
			out["note"] = "Switched on. Now set it up: Drop, in the menu."
		}
		if id == apkCleaner && in.On {
			out["note"] = "Switched on. It's in the menu now, as App cleaner."
		}
		if p := h.drop.trouble(); id == dropApp && in.On && p != "" {
			out["note"] = "Switched on, but its port can't be opened: " + p
		}
		if id == calendarsApp && in.On && len(h.store.Get().Calendars.Passwords) == 0 {
			out["note"] = "Switched on. It's in the menu now. Add your phone under Set up, next to it."
		}
		if id == vaultApp && in.On && h.vault.conf().Address == "" {
			out["note"] = "Switched on. Now give it an address: Vaultwarden, in the menu."
		}
		if id == syncServer && in.On && len(h.store.Get().SyncServer.Addresses) == 0 {
			out["note"] = "Switched on. Now add the address your devices reach it at: Set up, next to it."
		}
		writeJSON(w, 200, out)
	}))
}

// SetOn starts or stops an app that was switched on or off in the hub.
func (s *Supervisor) SetOn(id string, on bool) {
	p := s.procs[id]
	if p == nil || (on && p.def.Locked) || p.def.On() == on {
		return
	}
	p.def.on.Store(on)
	if on {
		p.mu.Lock()
		p.state = "stopped"
		p.mu.Unlock()
		s.Start(id)
		return
	}
	s.Stop(id)
	p.mu.Lock()
	p.state = "off"
	p.mu.Unlock()
}
