package main

// The notices RaidPilot sends to Unraid (the power went, a backup failed, a new device at home), kept here
// too, so that the phone app can show them at once: over its live connection, and asked for again after a
// time without one.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"
)

const (
	noticesMost  = 100
	noticesDays  = 30 * 24 * time.Hour
	noticeRetry  = 2 * time.Minute // the ransomware watch tries again every few seconds, with other figures
	noticeRetry2 = 40 * time.Hour  // others try again the next day, with the same words
)

// A Notice is one of them. Prompted: the phones that can answer it were asked as well (approve.go).
type Notice struct {
	Critical string `json:"critical,omitempty"`
	Severity int    `json:"severity,omitempty"`
	ID       string `json:"id"`
	At       int64  `json:"at"` // unix, milliseconds
	Level    string `json:"level"`
	Page     string `json:"page"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	Prompted bool   `json:"prompted,omitempty"`
	Failed   int64  `json:"failed,omitempty"` // when Unraid last didn't take it: whoever sent it tries again
}

type Notices struct {
	monitor criticalMonitor
	h       *Hub
	path    string
	now     func() time.Time

	mu   sync.Mutex
	list []*Notice // the oldest first
}

func newNotices(h *Hub, path string) *Notices {
	n := &Notices{h: h, path: path, now: time.Now}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &n.list); err != nil {
			L.Warnf("hub", "the earlier notices can't be read: %v", err)
			n.list = nil
		}
		n.list = slices.DeleteFunc(n.list, func(x *Notice) bool { return x == nil })
	}
	return n
}

// add keeps a notice and passes it to the phones. done is called with what Unraid said about it.
func (n *Notices) add(level, page, title, text string, prompted bool) (done func(error)) {
	return n.emit(level, page, title, text, prompted, "", 0)
}
func (n *Notices) emit(level, page, title, text string, prompted bool, category string, severity int) func(error) {
	if n == nil {
		return func(error) {}
	}
	n.mu.Lock()
	now := n.now()
	if category != "" {
		for _, y := range n.list {
			if y.Critical == category && y.Severity >= severity && now.Sub(time.UnixMilli(y.At)) < 30*time.Minute {
				n.mu.Unlock()
				return func(error) {}
			}
		}
	}
	var x *Notice
	for _, y := range n.list {
		if y.Critical != category || y.Failed == 0 || y.Title != title {
			continue
		}
		if ago := now.Sub(time.UnixMilli(y.Failed)); ago < noticeRetry || ago < noticeRetry2 && y.Text == text {
			x = y // the phones have it
		}
	}
	fresh := x == nil
	if fresh {
		x = &Notice{Critical: category, Severity: severity, ID: randHex(8), At: now.UnixMilli(), Level: level, Page: page, Title: title, Text: text, Prompted: prompted}
		n.list = append(n.list, x)
		n.list = slices.DeleteFunc(n.list, func(y *Notice) bool { return now.Sub(time.UnixMilli(y.At)) > noticesDays })
		if k := len(n.list) - noticesMost; k > 0 {
			n.list = slices.Delete(n.list, 0, k)
		}
		n.save()
	}
	out := *x
	n.mu.Unlock()
	if fresh && n.h.clip != nil {
		n.h.clip.toPhones(clipEvent{"notice", out.shown()})
	}
	return func(err error) {
		n.mu.Lock()
		defer n.mu.Unlock()
		was := x.Failed
		x.Failed = 0
		if err != nil {
			x.Failed = n.now().UnixMilli()
		}
		if x.Failed != was {
			n.save()
		}
	}
}

func (x Notice) shown() Notice { x.Failed = 0; return x }

// save writes them down, with n.mu held.
func (n *Notices) save() {
	if err := writeFileAtomic(n.path, mustJSON(n.list), 0o600); err != nil {
		L.Warnf("hub", "the notices couldn't be saved: %v", err)
	}
}

// view is the last ones, the newest first.
func (n *Notices) view() []Notice {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]Notice, 0, len(n.list))
	for _, x := range slices.Backward(n.list) {
		if n.now().Sub(time.UnixMilli(x.At)) <= noticesDays {
			out = append(out, x.shown())
		}
	}
	return out
}

// failed is the notice about a backup that was to be made by itself and wasn't.
func (n *Notices) failed(what string, err error) {
	if n == nil || err == nil {
		return
	}
	go func() {
		if e := n.h.guard.notifyAs("WARNING", "backup", "The backup "+what+" failed", plUpper(err.Error())+". RaidPilot tries again at the next time."); e != nil && !errors.Is(e, errNoUnraid) {
			L.Warnf("backup", "the notice about it didn't go out: %v", e)
		}
	}()
}

// deviceRoutes is what the phone app does with them, and its button that wakes a computer: only the owner's.
func (h *Hub) deviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notices", h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		if h.notices == nil {
			jsonErr(w, 404, errors.New("only the owner gets the server's notices"))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		list := h.notices.view()
		if r.URL.Query().Get("critical") == "1" {
			list = slices.DeleteFunc(list, func(x Notice) bool { return x.Critical == "" })
		}
		writeJSON(w, 200, map[string]any{"notices": list, "coverage": h.notices.coverage()})
	}))
	on := func(fn func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc {
		return h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !h.homenet.Enabled() {
				jsonErr(w, 404, errors.New("Home network is switched off: Settings, Services"))
				return
			}
			fn(w, r, s)
		})
	}
	// The computers with a Wake button, by name, and nothing about the others at home.
	mux.HandleFunc("GET /api/wake", on(func(w http.ResponseWriter, _ *http.Request, _ *Session) {
		writeJSON(w, 200, map[string]any{"computers": h.homenet.wakeable()})
	}))
	mux.HandleFunc("POST /api/wake/{id}", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		id := hnKey(r.PathValue("id"))
		if !slices.ContainsFunc(h.homenet.wakeable(), func(c hnWakeable) bool { return c.ID == id }) {
			jsonErr(w, 404, errors.New("that computer has no Wake button any more: Home network, Devices"))
			return
		}
		text, err := h.homenet.wake(id, who(s))
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "text": text})
	}))
}

type hnWakeable struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Here   bool      `json:"here,omitempty"` // it's on, as far as is known
	Waking *hnWaking `json:"waking,omitempty"`
}

// wakeable is the computers with a Wake button at the top of the page.
func (n *HomeNet) wakeable() []hnWakeable {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := []hnWakeable{}
	for _, x := range n.deviceList() {
		if x.Wake {
			out = append(out, hnWakeable{x.ID, n.deviceName(x.ID), x.Here, x.Waking})
		}
	}
	return out
}
