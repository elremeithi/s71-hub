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
	"slices"
	"strings"
	"sync"
	"time"
)

// S71 Mail runs in a container of its own (it's large: a Rust server, a web client and a
// sandboxed renderer). The hub shows it in the menu, checks that it's up, and opens it. Its
// address in the browser and its address from the hub can differ: the browser may come in
// through Cloudflare or Nginx Proxy Manager, while the hub reaches it on the LAN.
//
// Mozilla Thunderbird and Fastmail's own web app, each in a container of its own too
// (thunderbird/ and fastmail/ in this repository), can take its place. Each has its own
// addresses; one of the three is Mail in the hub at a time.

type MailState struct {
	// App is what Mail is: "" is S71 Mail, "thunderbird" is Thunderbird, "fastmail" is Fastmail.
	App    string `json:"app,omitempty"`
	URL    string `json:"url,omitempty"`    // where the hub reaches it, e.g. http://192.168.1.10:8190
	Public string `json:"public,omitempty"` // where the browser opens it; empty: URL
	// The same two addresses for Thunderbird, and for Fastmail.
	TbURL    string `json:"tbUrl,omitempty"`
	TbPublic string `json:"tbPublic,omitempty"`
	FmURL    string `json:"fmUrl,omitempty"`
	FmPublic string `json:"fmPublic,omitempty"`
	// OpenAs is what Mail in the menu does: "" shows the hub's Mail page, "frame" shows
	// the mail app inside the hub (kept open while you use other apps), "full" opens it in
	// this tab, in place of the hub.
	OpenAs string `json:"openAs,omitempty"`
	// NotifyKey is the SHA-256 (hex) of the key S71 Mail sends with new-mail and code
	// notices (MW_S71_HUB_KEY on its container). The key itself is shown once.
	NotifyKey string `json:"notifyKey,omitempty"`
	// NewMail shows a pop-up in the hub for each new message, not only for codes.
	NewMail bool `json:"newMail,omitempty"`
}

const (
	mailThunderbird = "thunderbird"
	mailFastmail    = "fastmail"
)

// urls are a mail app's two addresses: from the hub, and in the browser if that one differs.
func (s MailState) urls(app string) (url, public string) {
	switch app {
	case mailThunderbird:
		return s.TbURL, s.TbPublic
	case mailFastmail:
		return s.FmURL, s.FmPublic
	}
	return s.URL, s.Public
}

// addr is where the hub reaches the chosen mail app; open is where the browser opens it.
func (s MailState) addr() string { u, _ := s.urls(s.App); return u }

func (s MailState) open() string { u, public := s.urls(s.App); return cmp.Or(public, u) }

// mailApp is what differs between them in messages and in Unraid.
type mailApp struct{ name, container, env string }

// The containers' names in Unraid (their templates' Name).
var mailApps = map[string]mailApp{
	"":              {"S71 Mail", env("MAIL_CONTAINER", "S71-Mail"), "MAIL_CONTAINER"},
	mailThunderbird: {"Thunderbird", env("THUNDERBIRD_CONTAINER", "S71-Thunderbird"), "THUNDERBIRD_CONTAINER"},
	mailFastmail:    {"Fastmail", env("FASTMAIL_CONTAINER", "S71-Fastmail"), "FASTMAIL_CONTAINER"},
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

// check asks the mail app whether it's up, and its version.
func (m *Mail) check(ctx context.Context, app mailApp, base string) (up bool, version, problem string) {
	get := func(path string) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(ctx, "GET", base+path, nil)
		return m.client.Do(req)
	}
	res, err := get("/healthz")
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			return false, "", "it didn't answer in time. Check the address and that the " + app.container + " container is running."
		}
		return false, "", "can't reach it (" + strings.TrimPrefix(err.Error(), "Get \""+base+"/healthz\": ") + "). Check the address and that the " + app.container + " container is running."
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return false, "", "it answered " + res.Status + " to a health check. Is this " + app.name + "'s address?"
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
		out := map[string]any{"app": st.App, "url": st.URL, "public": st.Public, "tbUrl": st.TbURL, "tbPublic": st.TbPublic,
			"fmUrl": st.FmURL, "fmPublic": st.FmPublic, "open": st.open(), "openAs": st.OpenAs, "notify": st.NotifyKey != "", "newMail": st.NewMail, "lastNotice": m.lastNotice()}
		if base := st.addr(); base != "" {
			up, ver, problem := m.check(r.Context(), mailApps[st.App], base)
			out["up"], out["version"], out["problem"] = up, ver, problem
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("PUT /api/mail/settings", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			URL     string `json:"url"`
			Public  string `json:"public"`
			OpenAs  string `json:"openAs"`
			NewMail bool   `json:"newMail"`
			// Left out by a page from before these apps: they stay as they are.
			App      *string `json:"app"`
			TbURL    *string `json:"tbUrl"`
			TbPublic *string `json:"tbPublic"`
			FmURL    *string `json:"fmUrl"`
			FmPublic *string `json:"fmPublic"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		for _, a := range []*string{&in.URL, &in.Public, in.TbURL, in.TbPublic, in.FmURL, in.FmPublic} {
			if a == nil {
				continue
			}
			var err error
			if *a, err = mailAddr(*a); err != nil {
				jsonErr(w, 400, err)
				return
			}
		}
		if in.OpenAs != "" && in.OpenAs != "frame" && in.OpenAs != "full" {
			jsonErr(w, 400, errors.New("open as: empty, frame or full"))
			return
		}
		if in.App != nil {
			if _, ok := mailApps[*in.App]; !ok {
				jsonErr(w, 400, errors.New("mail app: empty (S71 Mail), thunderbird or fastmail"))
				return
			}
		}
		var was, now MailState
		if err := h.store.Update(func(st *State) error {
			was = st.Mail
			st.Mail.URL, st.Mail.Public, st.Mail.OpenAs, st.Mail.NewMail = in.URL, in.Public, in.OpenAs, in.NewMail
			for _, x := range []struct{ to, from *string }{{&st.Mail.App, in.App}, {&st.Mail.TbURL, in.TbURL}, {&st.Mail.TbPublic, in.TbPublic},
				{&st.Mail.FmURL, in.FmURL}, {&st.Mail.FmPublic, in.FmPublic}} {
				if x.from != nil {
					*x.to = *x.from
				}
			}
			now = st.Mail
			return nil
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		out := map[string]any{"ok": true}
		L.Infof("mail", "%s saved Mail's settings: %s at %s", who(s), mailApps[now.App].name, cmp.Or(now.addr(), "(no address)"))
		// A new address for one of these usually means its container was only just added.
		if was.App != now.App || now.App != "" && was.addr() != now.addr() {
			ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
			note, err := m.setContainers(ctx, true)
			cancel()
			if err != nil {
				L.Warnf("mail", "%v", err)
				note = "Mail is now " + mailApps[now.App].name + ", but the containers weren't all switched: " + err.Error()
			}
			out["note"] = note
		}
		writeJSON(w, 200, out)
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

// follow makes the containers follow Mail's switches (they run apart from the hub) and says what
// happened, for the person who flipped one.
func (m *Mail) follow(ctx context.Context) string {
	st, on := m.h.store.Get().Mail, m.Enabled()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	note, err := m.setContainers(ctx, on)
	if err != nil {
		note = ""
		if st.URL != "" || st.TbURL != "" || st.FmURL != "" { // Mail that was never set up may have no containers at all
			L.Warnf("mail", "%v", err)
			return "Mail is " + map[bool]string{true: "on", false: "off"}[on] + " in the hub, but its container wasn't changed: " + err.Error()
		}
	}
	if on && st.addr() == "" {
		return strings.TrimPrefix(note+". Now set it up: Mail, in the menu.", ". ")
	}
	return note
}

var errNoMailContainer = errors.New("Unraid has no container")

// setContainers makes the containers follow the hub: with Mail on, the chosen app's runs and
// the others' don't; with Mail off, none does. The answer is what happened, for the person who
// flipped the switch.
func (m *Mail) setContainers(ctx context.Context, on bool) (string, error) {
	st := m.h.store.Get().Mail
	set := func(app string, on bool) (string, error) {
		note, err := m.setContainer(ctx, mailApps[app], on)
		if url, _ := st.urls(app); err != nil && !on && url == "" && errors.Is(err, errNoMailContainer) {
			return "", nil // one that isn't installed doesn't have to be stopped
		}
		return note, err
	}
	note, err := set(st.App, on)
	if err != nil && on {
		return "", err // the other ones stay as they are: better than no mail at all
	}
	notes, problems := []string{}, []string{}
	add := func(note string, err error) {
		if err != nil {
			if p := err.Error(); !slices.Contains(problems, p) { // e.g. the hub can't reach Unraid: say it once
				problems = append(problems, p)
			}
		} else if note != "" && (len(notes) == 0 || !strings.HasSuffix(note, "already stopped")) { // else nothing happened there
			notes = append(notes, note)
		}
	}
	add(note, err)
	for _, o := range mailServices {
		if o.app != st.App {
			add(set(o.app, false))
		}
	}
	if len(problems) > 0 {
		return "", errors.New(strings.Join(problems, "; "))
	}
	return strings.Join(notes, ". "), nil
}

// setContainer starts or stops a mail app's container, and sets whether it starts with the
// server, so off means off until it's switched on again.
func (m *Mail) setContainer(ctx context.Context, app mailApp, on bool) (string, error) {
	return m.h.setContainer(ctx, "mail", app, on, on)
}

// setContainer starts or stops a container the hub has a page for, and sets whether it starts
// with the server. It goes through the Unraid API (UNRAID_URL and UNRAID_API_KEY). tag is for the log.
func (h *Hub) setContainer(ctx context.Context, tag string, app mailApp, on, auto bool) (string, error) {
	cs, err := h.unraidContainers(ctx)
	if err != nil {
		return "", err
	}
	var c *ucContainer
	for i := range cs {
		if strings.EqualFold(cs[i].name(), app.container) {
			c = &cs[i]
		}
	}
	if c == nil {
		return "", fmt.Errorf("%w named %s (set %s in the hub's container settings if yours is named differently)", errNoMailContainer, app.container, app.env)
	}
	running := strings.EqualFold(c.State, "running")
	if c.AutoStart != nil && *c.AutoStart != auto {
		if err := h.setAutostart(ctx, map[string]bool{c.ID: auto}); err != nil {
			L.Warnf(tag, "couldn't change whether %s starts with the server: %v", c.name(), err)
		}
	}
	if running == on {
		return map[bool]string{true: c.name() + " was already running", false: c.name() + " was already stopped"}[on], nil
	}
	verb := map[bool]string{true: "start", false: "stop"}[on]
	var out map[string]any
	if err := h.unraidGQL(ctx, `mutation($id: PrefixedID!) { docker { `+verb+`(id: $id) { state } } }`, map[string]any{"id": c.ID}, &out); err != nil {
		return "", fmt.Errorf("couldn't %s %s: %w", verb, c.name(), err)
	}
	L.Infof(tag, "%s %s", map[bool]string{true: "started", false: "stopped"}[on], c.name())
	return map[bool]string{true: "Started " + c.name(), false: "Stopped " + c.name() + "; it stays off, also after a restart of the server"}[on], nil
}
