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
	"strings"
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
		out := map[string]any{"url": st.URL, "public": st.Public, "open": cmp.Or(st.Public, st.URL), "openAs": st.OpenAs}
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
		if err := h.store.Update(func(st *State) error { st.Mail = in; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("mail", "%s set S71 Mail's address to %s", who(s), cmp.Or(in.URL, "(none)"))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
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
