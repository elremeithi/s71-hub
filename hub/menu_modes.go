package main

import (
	"errors"
	"net/http"
	"slices"
)

// Only passive, owner-only handlers are eligible for service changes.
// Never start a worker, expose a listener or restore a delegated grant.
var presetServices = []string{notesApp, "office", placesApp, "podcasts", phonePrivacy}

func presetAllowed(st *State, id string) bool {
	if !envOn(id) || !slices.Contains(presetServices, id) {
		return false
	}
	if id == notesApp && (!envOn("flowchat") || slices.Contains(st.Off, "flowchat")) {
		return false
	}
	for _, person := range st.People {
		if slices.Contains(person.May, id) || id == notesApp && slices.Contains(person.May, "flowchat") {
			return false
		}
	}
	return true
}
func saveManual(st *State) {
	m := &st.MenuMode
	m.Saved = true
	m.UserOff = nil
	for _, id := range presetServices {
		if slices.Contains(st.Off, id) {
			m.UserOff = append(m.UserOff, id)
		}
	}
}
func applyMode(st *State, mode string) {
	m := &st.MenuMode
	if m.Mode == "" || m.Mode == "User" || !m.Saved {
		saveManual(st)
	}
	for _, id := range presetServices {
		if !presetAllowed(st, id) {
			continue
		}
		off := mode == "Mobile" || mode == "User" && slices.Contains(m.UserOff, id)
		if off == slices.Contains(st.Off, id) {
			continue
		}
		if off {
			st.Off = append(st.Off, id)
		} else {
			st.Off = slices.DeleteFunc(st.Off, func(x string) bool { return x == id })
		}
	}
}
func manualMode(st *State, choices []menuChoice) {
	m := &st.MenuMode
	if m.Mode != "" && m.Mode != "User" {
		m.Hidden = nil
		for _, c := range choices {
			if !m.visible(c) {
				m.Hidden = append(m.Hidden, c.ID)
			}
		}
	}
	m.Mode = "User"
	saveManual(st)
}

type MenuMode struct {
	Saved    bool     `json:"saved,omitempty"`
	UserOff  []string `json:"userOff,omitempty"`
	Mode     string   `json:"mode"`
	Hidden   []string `json:"hidden,omitempty"`
	Revision int      `json:"revision"`
}
type menuChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

var phoneChoices = []menuChoice{
	{"phone-qr", "QR Scanner", "Local"}, {"phone-alarms", "Alarms", "Local"},
	{"phone-notices", "Notifications & toasts", "Local"}, {"phone-codes", "One-time codes", "Hybrid"},
	{"phone-battery", "Battery monitor", "Local"}, {"phone-awake", "Keep apps awake", "Local"},
	{"phone-widgets", "Widgets and shortcuts", "Local"},
	{"phone-ticker", "Crypto ticker", "Online"}, {"phone-sync", "Sync folders", "Online"},
	{"phone-clip", "Clipboard sync", "Online"}, {"phone-settings", "Sync phone settings", "Online"},
	{"phone-sms", "SMS Sync", "Online"}, {"phone-timeline", "Timeline recording", "Online"},
	{"phone-cast", "Play on a TV", "Online"}, {"phone-apps", "Phone apps", "Online"},
	{"phone-privacy", "Privacy check", "Online"}, {"phone-malware", "Malware check", "Hybrid"},
}

func (h *Hub) menuChoices() []menuChoice {
	out := append(slices.Clone(phoneChoices), menuChoice{"marketnews", "Crypto market news", "Online"})
	st := h.store.Get()
	for _, m := range h.menu() {
		if !presetAllowed(&st, m.ID) && m.ID != "raidpilot" && m.ID != "search" {
			out = append(out, menuChoice{m.ID, m.Name, "Hub"})
		}
	}
	out = append(out, menuChoice{"clipboard", "Clipboard", "Hub"})
	if h.store.Get().AI.On {
		out = append(out, menuChoice{"assistant", "Assistant", "Hub"})
	}
	return out
}
func (m MenuMode) visible(c menuChoice) bool {
	switch m.Mode {
	case "Mobile":
		return c.Kind == "Local" || c.Kind == "Hybrid"
	case "Cloud":
		return c.Kind != "Local"
	case "All":
		return true
	default:
		return !slices.Contains(m.Hidden, c.ID)
	}
}
func (h *Hub) modeView() any {
	if h.main != nil {
		return nil
	}
	st := h.store.Get()
	m := st.MenuMode
	managed := []string{}
	for _, id := range presetServices {
		if presetAllowed(&st, id) {
			managed = append(managed, id)
		}
	}
	if m.Mode == "" {
		m.Mode = "User"
	}
	choices := h.menuChoices()
	var hidden []string
	for _, c := range choices {
		if !m.visible(c) {
			hidden = append(hidden, c.ID)
		}
	}
	return map[string]any{"managed": managed, "userOff": m.UserOff, "selected": m.Mode, "revision": m.Revision, "choices": choices, "hidden": hidden}
}
func (h *Hub) modeRoute(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/menu-mode", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if h.main != nil || s.Person != "" || s.App {
			http.Error(w, "owner only", 403)
			return
		}
		var in struct {
			Mode, ID string
			On       *bool
			Revision int
		}
		if readJSON(r, &in) != nil || !slices.Contains([]string{"Mobile", "Cloud", "All", "User"}, in.Mode) {
			http.Error(w, "invalid mode", 400)
			return
		}
		choices := h.menuChoices()
		if in.ID != "" && (in.Mode != "User" || in.On == nil || !slices.ContainsFunc(choices, func(c menuChoice) bool { return c.ID == in.ID })) {
			http.Error(w, "invalid choice", 400)
			return
		}
		err := h.store.Update(func(st *State) error {
			m := &st.MenuMode
			if in.Revision != m.Revision {
				return errors.New("settings changed, reload first")
			}
			if in.ID != "" {
				// Start manual editing from the current preset. Retain unavailable choices.
				next := []string{}
				for _, id := range m.Hidden {
					if !slices.ContainsFunc(choices, func(c menuChoice) bool { return c.ID == id }) {
						next = append(next, id)
					}
				}
				for _, c := range choices {
					on := m.visible(c)
					if c.ID == in.ID {
						on = *in.On
					}
					if !on {
						next = append(next, c.ID)
					}
				}
				m.Hidden = next
				saveManual(st)
			} else {
				applyMode(st, in.Mode)
			}
			m.Mode = in.Mode
			m.Revision++
			return nil
		})
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		writeJSON(w, 200, h.modeView())
	}))
}
