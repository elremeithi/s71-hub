package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Mail in the hub is Fastmail's own web app or Mozilla Thunderbird, each in a container of its own
// (fastmail/ and thunderbird/ in this repository). The hub shows it in the menu, checks that it's
// up, and opens it. Its address in the browser and its address from the hub can differ: the
// browser may come in through Cloudflare or Nginx Proxy Manager, while the hub reaches it on the
// LAN. Each has its own addresses; one of the two is Mail at a time.

const (
	mailFastmail    = "fastmail"
	mailThunderbird = "thunderbird"
)

type MailState struct {
	App string `json:"app,omitempty"` // which one Mail is: see app
	// Where the hub reaches each, e.g. http://192.168.1.10:8193, and where the browser opens it
	// (empty: the same address).
	FmURL    string `json:"fmUrl,omitempty"`
	FmPublic string `json:"fmPublic,omitempty"`
	TbURL    string `json:"tbUrl,omitempty"`
	TbPublic string `json:"tbPublic,omitempty"`
	// OpenAs is what Mail in the menu does: "" shows the hub's Mail page, "frame" shows
	// the mail app inside the hub (kept open while you use other apps), "full" opens it in
	// this tab, in place of the hub.
	OpenAs string `json:"openAs,omitempty"`
}

// app is the mail app Mail is: Fastmail unless Thunderbird was chosen.
func (s MailState) app() string {
	if s.App == mailThunderbird {
		return mailThunderbird
	}
	return mailFastmail
}

// urls are a mail app's two addresses: from the hub, and in the browser if that one differs.
func (s MailState) urls(app string) (url, public string) {
	if app == mailThunderbird {
		return s.TbURL, s.TbPublic
	}
	return s.FmURL, s.FmPublic
}

// addr is where the hub reaches the chosen mail app; open is where the browser opens it.
func (s MailState) addr() string { u, _ := s.urls(s.app()); return u }

func (s MailState) open() string { u, public := s.urls(s.app()); return cmp.Or(public, u) }

// mailApp is what differs between them in messages and in Unraid.
type mailApp struct{ name, container, env string }

// The containers' names in Unraid (their templates' Name).
var mailApps = map[string]mailApp{
	mailFastmail:    {"Fastmail", env("FASTMAIL_CONTAINER", "S71-Fastmail"), "FASTMAIL_CONTAINER"},
	mailThunderbird: {"Thunderbird", env("THUNDERBIRD_CONTAINER", "S71-Thunderbird"), "THUNDERBIRD_CONTAINER"},
}

type Mail struct {
	h      *Hub
	client *http.Client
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
		return "", errors.New("give a web address like http://192.168.1.10:8193 or https://mail.example.com")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// check asks the mail app whether it's up, and its version.
func (m *Mail) check(ctx context.Context, app mailApp, base string) (up bool, version, problem string) {
	p := m.probe(ctx, app, base)
	return p.Up, p.Version, p.Problem
}

// mailProbe is what a container says of itself.
type mailProbe struct {
	Up      bool
	Version string
	Problem string
	App     string   // fastmail, thunderbird; empty: it doesn't say
	Frames  []string // the addresses whose pages may show it; nil: it doesn't say
}

func (m *Mail) probe(ctx context.Context, app mailApp, base string) (p mailProbe) {
	get := func(path string) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(ctx, "GET", base+path, nil)
		return m.client.Do(req)
	}
	res, err := get("/healthz")
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			p.Problem = "it didn't answer in time. Check the address and that the " + app.container + " container is running."
			return p
		}
		p.Problem = "can't reach it (" + strings.TrimPrefix(err.Error(), "Get \""+base+"/healthz\": ") + "). Check the address and that the " + app.container + " container is running."
		return p
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		p.Problem = "it answered " + res.Status + " to a health check. Is this " + app.name + "'s address?"
		return p
	}
	p.Up = true
	for _, v := range res.Header.Values("Content-Security-Policy") {
		for _, rule := range strings.Split(v, ";") {
			if f := strings.Fields(rule); len(f) > 0 && f[0] == "frame-ancestors" {
				p.Frames = slices.DeleteFunc(append([]string{}, f[1:]...), func(s string) bool { return strings.HasPrefix(s, "'") })
			}
		}
	}
	if res, err := get("/api/version"); err == nil {
		var v map[string]any
		if json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&v) == nil {
			for _, k := range []string{"version", "server", "release"} {
				if s, ok := v[k].(string); ok && s != "" {
					p.Version = s
					break
				}
			}
			p.App, _ = v["app"].(string)
		}
		res.Body.Close()
	}
	return p
}

var mailStarts = 45 * time.Second // for a container that has just been started; a variable only for the tests

// use takes the app's container on this server: starts it if it's stopped, waits until it answers, and
// saves its address.
func (m *Mail) use(ctx context.Context, id string) (string, error) {
	app := mailApps[id]
	ctx, cancel := context.WithTimeout(ctx, mailStarts)
	defer cancel()
	c, err := m.h.findContainer(ctx, app)
	if err != nil {
		return "", err
	}
	if c == nil {
		return "", fmt.Errorf("%w named %s", errNoMailContainer, app.container)
	}
	if !c.Running {
		if _, err := m.h.setContainer(ctx, "mail", app, true, true); err != nil {
			return "", err
		}
	}
	var p mailProbe
	for {
		if c != nil && c.At != "" {
			if p = m.probe(ctx, app, c.At); p.Up {
				break
			}
		}
		select {
		case <-ctx.Done():
			if c == nil || c.At == "" {
				return "", fmt.Errorf("%s runs, but Unraid doesn't say where it answers. Type its address under Settings", app.container)
			}
			return "", fmt.Errorf("%s doesn't answer at %s. Its log in Unraid says why: without a password it stops right away", app.container, c.At)
		case <-time.After(time.Second):
		}
		if x, err := m.h.findContainer(ctx, app); err == nil {
			c = x
		}
	}
	if p.App != "" && p.App != id {
		return "", fmt.Errorf("something else answers at %s. Type the address of %s under Settings", c.At, app.name)
	}
	if err := m.h.store.Update(func(st *State) error {
		st.Mail.App = id
		if id == mailThunderbird {
			st.Mail.TbURL = c.At
		} else {
			st.Mail.FmURL = c.At
		}
		return nil
	}); err != nil {
		return "", err
	}
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer cancel()
	note, err := m.setContainers(ctx, true)
	if err != nil {
		L.Warnf("mail", "%v", err)
	}
	return note, nil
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
		out := map[string]any{"app": st.app(), "tbUrl": st.TbURL, "tbPublic": st.TbPublic,
			"fmUrl": st.FmURL, "fmPublic": st.FmPublic, "open": st.open(), "openAs": st.OpenAs}
		out["hub"] = h.dialdeck.origin(r)
		if base := st.addr(); base != "" {
			p := m.probe(r.Context(), mailApps[st.app()], base)
			out["up"], out["version"], out["problem"], out["frames"] = p.Up, p.Version, p.Problem, p.Frames
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /api/mail/find", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, h.found(r.Context(), mailApps[h.store.Get().Mail.app()]))
	}))
	mux.HandleFunc("POST /api/mail/use", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		id := h.store.Get().Mail.app()
		note, err := m.use(r.Context(), id)
		if err != nil {
			jsonErr(w, http.StatusConflict, err)
			return
		}
		L.Infof("mail", "%s set up %s at %s", who(s), mailApps[id].name, h.store.Get().Mail.addr())
		writeJSON(w, 200, map[string]any{"ok": true, "note": note})
	}))
	mux.HandleFunc("PUT /api/mail/settings", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			OpenAs string `json:"openAs"`
			// Left out: they stay as they are.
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
		for _, a := range []*string{in.TbURL, in.TbPublic, in.FmURL, in.FmPublic} {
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
				jsonErr(w, 400, errors.New("mail app: fastmail or thunderbird"))
				return
			}
		}
		var was, now MailState
		if err := h.store.Update(func(st *State) error {
			was = st.Mail
			st.Mail.OpenAs = in.OpenAs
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
		L.Infof("mail", "%s saved Mail's settings: %s at %s", who(s), mailApps[now.app()].name, cmp.Or(now.addr(), "(no address)"))
		// A new address for one of these usually means its container was only just added.
		if was.app() != now.app() || was.addr() != now.addr() {
			ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
			note, err := m.setContainers(ctx, true)
			cancel()
			if err != nil {
				L.Warnf("mail", "%v", err)
				note = "Mail is now " + mailApps[now.app()].name + ", but the containers weren't all switched: " + err.Error()
			}
			out["note"] = note
		}
		writeJSON(w, 200, out)
	}))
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
		if st.TbURL != "" || st.FmURL != "" { // Mail that was never set up may have no containers at all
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
// the other one's doesn't; with Mail off, neither does. The answer is what happened, for the person who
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
	note, err := set(st.app(), on)
	if err != nil && on {
		return "", err // the other one stays as it is: better than no mail at all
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
	for _, app := range mailServices {
		if app != st.app() {
			add(set(app, false))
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
