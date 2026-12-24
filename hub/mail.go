package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// S71 Mail runs in a container of its own (it's large: a Rust server, a web client and a
// sandboxed renderer). The hub shows it in the menu, checks that it's up, and opens it. Its
// address in the browser and its address from the hub can differ: the browser may come in
// through Cloudflare or Nginx Proxy Manager, while the hub reaches it on the LAN.

type MailState struct {
	URL    string `json:"url,omitempty"`    // where the hub reaches it, e.g. http://192.168.1.10:8190
	Public string `json:"public,omitempty"` // where the browser opens it; empty: URL
	// OpenAs is what Mail in the menu does: "" shows the hub's Mail page, "frame" shows
	// S71 Mail inside the hub (kept open while you use other apps), "full" opens it in
	// this tab, in place of the hub.
	OpenAs string `json:"openAs,omitempty"`
	// NotifyKey is the SHA-256 (hex) of the key S71 Mail sends with new-mail and code
	// notices (MW_S71_HUB_KEY on its container). The key itself is shown once.
	NotifyKey string `json:"notifyKey,omitempty"`
	// NewMail shows a pop-up in the hub for each new message, not only for codes.
	NewMail bool `json:"newMail,omitempty"`
}

type Mail struct {
	h      *Hub
	client *http.Client

	mu           sync.Mutex
	window, last time.Time // notices: the current minute, and the latest one
	count        int
}

func newMail(h *Hub) *Mail { return &Mail{h: h, client: &http.Client{Timeout: 8 * time.Second}} }

func (m *Mail) Enabled() bool { return m.h.serviceOn("mail") }

// mailAddr checks an address the user typed and returns it without a trailing slash.
func mailAddr(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("give a web address like http://192.168.1.10:8190 or https://mail.example.com")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// check asks S71 Mail whether it's up, and its version.
func (m *Mail) check(ctx context.Context, base string) (up bool, version, problem string) {
	get := func(path string) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(ctx, "GET", base+path, nil)
		return m.client.Do(req)
	}
	res, err := get("/healthz")
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			return false, "", "it didn't answer in time. Check the address and that the S71-Mail container is running."
		}
		return false, "", "can't reach it (" + strings.TrimPrefix(err.Error(), "Get \""+base+"/healthz\": ") + "). Check the address and that the S71-Mail container is running."
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return false, "", "it answered " + res.Status + " to a health check. Is this S71 Mail's address?"
	}
	if res, err := get("/api/version"); err == nil {
		var v map[string]any
		if json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&v) == nil {
			for _, k := range []string{"version", "server", "release"} {
				if s, ok := v[k].(string); ok && s != "" {
					version = s
					break
				}
			}
		}
		res.Body.Close()
	}
	return true, version, ""
}

func (m *Mail) routes(mux *http.ServeMux) {
	h := m.h
	on := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !m.Enabled() {
				jsonErr(w, 404, errors.New("Mail is switched off in Settings, Services"))
				return
			}
			fn(w, r, s)
		})
	}
	mux.HandleFunc("GET /api/mail", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		st := h.store.Get().Mail
		out := map[string]any{"url": st.URL, "public": st.Public, "open": cmp.Or(st.Public, st.URL), "openAs": st.OpenAs,
			"notify": st.NotifyKey != "", "newMail": st.NewMail, "lastNotice": m.lastNotice()}
		if st.URL != "" {
			up, ver, problem := m.check(r.Context(), st.URL)
			out["up"], out["version"], out["problem"] = up, ver, problem
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("PUT /api/mail/settings", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in MailState
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		var err error
		if in.URL, err = mailAddr(in.URL); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if in.Public, err = mailAddr(in.Public); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if in.OpenAs != "" && in.OpenAs != "frame" && in.OpenAs != "full" {
			jsonErr(w, 400, errors.New("open as: empty, frame or full"))
			return
		}
		if err := h.store.Update(func(st *State) error {
			st.Mail.URL, st.Mail.Public, st.Mail.OpenAs, st.Mail.NewMail = in.URL, in.Public, in.OpenAs, in.NewMail
			return nil
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("mail", "%s set S71 Mail's address to %s", who(s), cmp.Or(in.URL, "(none)"))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}

// mailNoticeMax caps how many notices S71 Mail may send a minute, so a flood of mail
// (or a wrong setup) can't flood every device.
const mailNoticeMax = 30

// mailNotice is what S71 Mail sends for a new message in an inbox.
type mailNotice struct {
	From    string `json:"from"`
	Subject string `json:"subject"`
	Text    string `json:"text"` // the start of the message, to look for a code
}

func (m *Mail) lastNotice() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.last.IsZero() {
		return ""
	}
	return m.last.UTC().Format(time.RFC3339)
}

// allowNotice counts a notice against the per-minute cap.
func (m *Mail) allowNotice(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if now.Sub(m.window) >= time.Minute {
		m.window, m.count = now, 0
	}
	if m.count >= mailNoticeMax {
		return false
	}
	m.count++
	m.last = now
	return true
}

func notifyKeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// noticeRoutes are the routes S71 Mail and the settings page use for notifications.
func (m *Mail) noticeRoutes(mux *http.ServeMux) {
	h := m.h
	// A new key replaces the old one; it is shown once.
	mux.HandleFunc("POST /api/mail/notify-key", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		key := "s71m_" + randHex(24)
		if err := h.store.Update(func(st *State) error { st.Mail.NotifyKey = notifyKeyHash(key); return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("mail", "%s made a new notification key for S71 Mail", who(s))
		writeJSON(w, 200, map[string]any{"key": key})
	}))
	mux.HandleFunc("DELETE /api/mail/notify-key", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if err := h.store.Update(func(st *State) error { st.Mail.NotifyKey = ""; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("mail", "%s turned off S71 Mail notifications", who(s))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	// S71 Mail calls this with its key, not a session.
	mux.HandleFunc("POST /api/mail/notify", func(w http.ResponseWriter, r *http.Request) {
		st := h.store.Get().Mail
		key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if st.NotifyKey == "" || key == "" ||
			subtle.ConstantTimeCompare([]byte(notifyKeyHash(key)), []byte(st.NotifyKey)) != 1 {
			jsonErr(w, 401, errors.New("wrong or missing notification key"))
			return
		}
		if !m.Enabled() {
			jsonErr(w, 404, errors.New("Mail is switched off in Settings, Services"))
			return
		}
		var in mailNotice
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
			jsonErr(w, 400, errors.New("bad notice"))
			return
		}
		in.From, in.Subject, in.Text = clipLine(in.From, 200), clipLine(in.Subject, 300), clipText(in.Text, 2000)
		if !m.allowNotice(time.Now()) {
			jsonErr(w, 429, errors.New("too many notices this minute"))
			return
		}
		// A code goes to every device's clipboard like one from a phone notification.
		text := strings.TrimSpace(in.Subject + "\n" + in.Text)
		svc := &Session{ID: "s71-mail", Device: "S71 Mail"}
		it, _, err := h.clip.Add(svc, text, "notification", "otp")
		code := err == nil && it != nil && it.Kind == "otp"
		if !code && st.NewMail {
			h.clip.broadcast(clipEvent{"mail", map[string]any{"from": in.From, "subject": in.Subject, "at": time.Now()}}, "")
		}
		writeJSON(w, 200, map[string]any{"code": code})
	})
}

// clipLine keeps one line of at most n characters.
func clipLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	return clipText(s, n)
}

// clipText keeps at most n characters of valid text.
func clipText(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// mailContainer is the S71 Mail container's name in Unraid (its template's Name).
var mailContainer = env("MAIL_CONTAINER", "S71-Mail")

// setContainer starts or stops the S71 Mail container when Mail is switched on or off in
// the hub, and sets whether it starts with the server, so off means off until it's switched
// on again. It goes through the Unraid API (UNRAID_URL and UNRAID_API_KEY). The answer is
// what happened, for the person who flipped the switch.
func (m *Mail) setContainer(ctx context.Context, on bool) (string, error) {
	cs, err := m.h.unraidContainers(ctx)
	if err != nil {
		return "", err
	}
	var c *ucContainer
	for i := range cs {
		if strings.EqualFold(cs[i].name(), mailContainer) {
			c = &cs[i]
		}
	}
	if c == nil {
		return "", fmt.Errorf("Unraid has no container named %s (set MAIL_CONTAINER in the hub's container settings if yours is named differently)", mailContainer)
	}
	running := strings.EqualFold(c.State, "running")
	if c.AutoStart != nil && *c.AutoStart != on {
		if err := m.h.setAutostart(ctx, map[string]bool{c.ID: on}); err != nil {
			L.Warnf("mail", "couldn't change whether %s starts with the server: %v", c.name(), err)
		}
	}
	if running == on {
		return map[bool]string{true: c.name() + " was already running", false: c.name() + " was already stopped"}[on], nil
	}
	verb := map[bool]string{true: "start", false: "stop"}[on]
	var out map[string]any
	if err := m.h.unraidGQL(ctx, `mutation($id: PrefixedID!) { docker { `+verb+`(id: $id) { state } } }`, map[string]any{"id": c.ID}, &out); err != nil {
		return "", fmt.Errorf("couldn't %s %s: %w", verb, c.name(), err)
	}
	L.Infof("mail", "%s %s", map[bool]string{true: "started", false: "stopped"}[on], c.name())
	return map[bool]string{true: "Started " + c.name(), false: "Stopped " + c.name() + "; it stays off, also after a restart of the server"}[on], nil
}
