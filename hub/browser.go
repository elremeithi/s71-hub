package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The isolated browser opens links you don't trust in a browser on the server instead of on this
// PC. It runs in a container of its own, S71-Browser (browser/ in this repository), which keeps
// it off the home network and wipes each session. The hub passes links to it, shows it, and, with
// the Unraid API, starts the container when it's needed and stops it when it's not.
//
// A link opens only when a signed-in person says so. Other pages can link to /open#<link>, which
// shows the link and asks first; nothing here opens one because a page was visited.

const isolatedBrowser = "browser" // its service id

type BrowserState struct {
	On     bool   `json:"on,omitempty"`
	URL    string `json:"url,omitempty"`    // where the hub reaches it, e.g. http://192.168.1.10:8192
	Public string `json:"public,omitempty"` // where the browser opens it; empty: URL
	Key    string `json:"key,omitempty"`    // the container's password
	// OpenAs is where a session shows: "" inside the hub, "full" in place of it.
	OpenAs string `json:"openAs,omitempty"`
	// Always keeps the container running. Otherwise the hub starts and stops it as needed.
	Always bool `json:"always,omitempty"`
}

func (s BrowserState) open() string { return cmp.Or(s.Public, s.URL) }

var browserApp = mailApp{"the isolated browser", env("BROWSER_CONTAINER", "S71-Browser"), "BROWSER_CONTAINER"}

const (
	browserUnused = 10 * time.Minute // without a session, before the container is stopped
	browserStart  = 45 * time.Second // for the container to start and answer
)

type Browser struct {
	h      *Hub
	client *http.Client
	poll   time.Duration

	work sync.Mutex // starting, stopping and opening, one at a time: a stop must not hit a session that just opened
	mu   sync.Mutex
	used time.Time // when a session was last open
}

func newBrowser(h *Hub) *Browser {
	L.Secrets(h.store.Get().Browser.Key)
	return &Browser{h: h, poll: 500 * time.Millisecond, used: time.Now(), client: &http.Client{Timeout: 50 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}} // the password goes to this address only
}

func (b *Browser) allowed() bool { return envOn(isolatedBrowser) }

// Enabled is off until it's switched on in the hub.
func (b *Browser) Enabled() bool { return b.allowed() && b.h.store.Get().Browser.On }

// canManage says whether the hub can start and stop the container; managed, whether it does.
func (b *Browser) canManage() bool {
	g := b.h.guard
	return g != nil && g.url != "" && g.key != ""
}

func (b *Browser) managed() bool { return !b.h.store.Get().Browser.Always && b.canManage() }

func (b *Browser) touch() { b.mu.Lock(); b.used = time.Now(); b.mu.Unlock() }

// isolatedLink checks a link before it's passed on: http and https only, and without a name and
// password in it. The container checks again.
func isolatedLink(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil // an empty page
	}
	if !strings.Contains(s, "://") && !strings.HasPrefix(strings.ToLower(s), "javascript:") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || len(s) > 8000 ||
		strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return "", errors.New("only http and https links can be opened")
	}
	if u.User != nil {
		return "", errors.New("this link has a name or password in front of the @, which hides where it really goes: it goes to " + u.Hostname())
	}
	return u.String(), nil
}

// browserError is what the container answered when it said no.
type browserError struct {
	msg  string
	code int
	full bool
}

func (e *browserError) Error() string { return e.msg }

// call asks the container's API, with its password.
func (b *Browser) call(ctx context.Context, method, path string, in, out any) error {
	st := b.h.store.Get().Browser
	if st.URL == "" || st.Key == "" {
		return errors.New("set the isolated browser's address and password first")
	}
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, method, st.URL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+st.Key)
	res, err := b.client.Do(req)
	if err != nil {
		return errors.New("the isolated browser didn't answer. Check its address and that the " + browserApp.container + " container is running")
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != 200 {
		var e struct {
			Error string `json:"error"`
			Full  bool   `json:"full"`
		}
		_ = json.Unmarshal(raw, &e)
		if res.StatusCode == http.StatusForbidden {
			e.Error = "the isolated browser doesn't take the password that's set here. Use the one in the " + browserApp.container + " container (IB_PASSWORD)"
		}
		return &browserError{cmp.Or(clipLine(e.Error, 300), "the isolated browser answered "+res.Status), res.StatusCode, e.Full}
	}
	if out != nil && json.Unmarshal(raw, out) != nil {
		return errors.New("that address isn't the isolated browser's")
	}
	return nil
}

// BrowserSession is one that is open now.
type BrowserSession struct {
	ID        string    `json:"id"`
	Site      string    `json:"site"`
	Created   time.Time `json:"created"`
	Watched   bool      `json:"watched"`
	Mobile    bool      `json:"mobile"` // it shows pages as a phone does
	Left      int       `json:"left"`   // seconds until it closes by itself
	Downloads []string  `json:"downloads"`
}

type browserList struct {
	Sessions []BrowserSession `json:"sessions"`
	Max      int              `json:"max"`
	Idle     int              `json:"idle"` // minutes
}

func (b *Browser) list(ctx context.Context) (l browserList, err error) {
	err = b.call(ctx, "GET", "/api/sessions", nil, &l)
	if err == nil && len(l.Sessions) > 0 {
		b.touch()
	}
	return l, err
}

// awake makes sure the container runs and answers, starting it if the hub may.
func (b *Browser) awake(ctx context.Context) error {
	base := b.h.store.Get().Browser.URL
	up, _, problem := b.h.mail.check(ctx, browserApp, base)
	if up {
		return nil
	}
	if !b.managed() {
		return errors.New("the isolated browser: " + problem)
	}
	ctx, cancel := context.WithTimeout(ctx, browserStart)
	defer cancel()
	if _, err := b.h.setContainer(ctx, isolatedBrowser, browserApp, true, false); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s was started, but it doesn't answer at %s. Its log in Unraid says why", browserApp.container, base)
		case <-time.After(b.poll):
		}
		if up, _, _ := b.h.mail.check(ctx, browserApp, base); up {
			return nil
		}
	}
}

// The way into a session, which the container makes for one use. Nothing else it could answer
// gets into the address the person's browser goes to.
var browserTicket = regexp.MustCompile(`^/enter\?t=[0-9a-f]{32,128}$`)

// opening is what the container opens a session with.
type opening struct {
	URL    string `json:"url"`
	Mobile bool   `json:"mobile,omitempty"` // for a phone's screen: mobile pages and a small bar
}

// show is the way back into the browser that's open, or into a clean one: what the menu does.
func (b *Browser) show(ctx context.Context, mobile bool) (string, error) {
	b.work.Lock()
	defer b.work.Unlock()
	if err := b.awake(ctx); err != nil {
		return "", err
	}
	b.touch()
	l, err := b.list(ctx)
	if err != nil {
		return "", err
	}
	back := func(either bool) string {
		for _, s := range slices.Backward(l.Sessions) { // the last one first
			if s.Mobile != mobile && !either {
				continue
			}
			if at, err := b.enter(ctx, "/api/sessions/"+url.PathEscape(s.ID)+"/enter", nil); err == nil {
				return at
			}
		}
		return ""
	}
	if at := back(false); at != "" {
		return at, nil
	}
	at, err := b.enter(ctx, "/api/sessions", opening{Mobile: mobile})
	if e := (*browserError)(nil); errors.As(err, &e) && e.full {
		if at := back(true); at != "" { // the other kind, rather than none
			return at, nil
		}
	}
	return at, err
}

// open passes a link on and says where the person's browser finds it.
func (b *Browser) open(ctx context.Context, link string, mobile bool) (string, error) {
	b.work.Lock()
	defer b.work.Unlock()
	if err := b.awake(ctx); err != nil {
		return "", err
	}
	b.touch()
	return b.enter(ctx, "/api/sessions", opening{link, mobile})
}

func (b *Browser) enter(ctx context.Context, path string, in any) (string, error) {
	var a struct{ Page string }
	if err := b.call(ctx, "POST", path, in, &a); err != nil {
		return "", err
	}
	if !browserTicket.MatchString(a.Page) {
		return "", errors.New("that address isn't the isolated browser's")
	}
	return b.h.store.Get().Browser.open() + a.Page, nil
}

// stopUnused stops the container when nothing has been open in it for a while.
func (b *Browser) stopUnused(ctx context.Context) {
	if !b.Enabled() || !b.managed() || b.h.store.Get().Browser.URL == "" {
		return
	}
	b.work.Lock()
	defer b.work.Unlock()
	l, err := b.list(ctx)
	b.mu.Lock()
	unused := time.Since(b.used) >= browserUnused
	b.mu.Unlock()
	if err != nil || len(l.Sessions) > 0 || !unused {
		return // not running, or not known to be unused
	}
	if note, err := b.h.setContainer(ctx, isolatedBrowser, browserApp, false, false); err != nil {
		L.Warnf(isolatedBrowser, "not used for a while, but %v", err)
	} else {
		L.Infof(isolatedBrowser, "not used for a while. %s", note)
	}
	b.touch() // not again right away
}

func (b *Browser) Run() {
	for range time.Tick(time.Minute) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		b.stopUnused(ctx)
		cancel()
	}
}

// Switch turns the service on or off, and the container with it.
func (b *Browser) Switch(ctx context.Context, on bool) (note string) {
	st := b.h.store.Get().Browser
	if st.URL == "" || on && !st.Always {
		return "" // not set up, or it starts with the first link
	}
	b.work.Lock()
	defer b.work.Unlock()
	note, err := b.h.setContainer(ctx, isolatedBrowser, browserApp, on, on)
	if err != nil {
		L.Warnf(isolatedBrowser, "%v", err)
		return "The isolated browser is " + map[bool]string{true: "on", false: "off"}[on] + " in the hub, but its container wasn't changed: " + err.Error()
	}
	return note
}

var errAppBrowser = errors.New("the isolated browser is used on the hub's web page, not from an app")

func (b *Browser) routes(mux *http.ServeMux) {
	h := b.h
	on := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if s.App { // a way in is worth a sign-in, and an app's password alone isn't
				jsonErr(w, 403, errAppBrowser)
				return
			}
			if !b.Enabled() {
				jsonErr(w, 404, errors.New("The isolated browser is switched off in Settings, Services"))
				return
			}
			fn(w, r, s)
		})
	}
	fail := func(w http.ResponseWriter, err error) {
		out, code := map[string]any{"error": err.Error()}, 502
		if e := (*browserError)(nil); errors.As(err, &e) && (e.code == 400 || e.code == 404 || e.code == 409) {
			out["full"], code = e.full, e.code
		}
		writeJSON(w, code, out)
	}
	mux.HandleFunc("GET /api/browser", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		st := h.store.Get().Browser
		out := map[string]any{"url": st.URL, "public": st.Public, "keySet": st.Key != "", "openAs": st.OpenAs, "always": st.Always,
			"canManage": b.canManage(), "container": browserApp.container, "hub": h.dialdeck.origin(r), "sessions": []BrowserSession{}}
		if st.URL != "" && st.Key != "" {
			up, ver, problem := h.mail.check(r.Context(), browserApp, st.URL)
			out["up"], out["version"], out["problem"] = up, ver, problem
			if up {
				if l, err := b.list(r.Context()); err != nil {
					out["up"], out["problem"] = false, err.Error()
				} else {
					out["sessions"], out["max"], out["idle"] = l.Sessions, l.Max, l.Idle
				}
			}
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /api/browser/find", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, h.found(r.Context(), browserApp))
	}))
	mux.HandleFunc("PUT /api/browser/settings", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			URL, Public, OpenAs string
			Key                 string // empty: it stays
			Always              bool
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		for _, a := range []*string{&in.URL, &in.Public} {
			var err error
			if *a, err = mailAddr(*a); err != nil {
				jsonErr(w, 400, errors.New("give a web address like http://192.168.1.10:8192 or https://browse.example.com"))
				return
			}
		}
		if in.OpenAs != "" && in.OpenAs != "full" {
			jsonErr(w, 400, errors.New("open as: empty or full"))
			return
		}
		in.Key = strings.TrimSpace(in.Key)
		L.Secrets(in.Key)
		var was, now BrowserState
		if err := h.store.Update(func(st *State) error {
			was = st.Browser
			now = BrowserState{On: was.On, URL: in.URL, Public: in.Public, Key: cmp.Or(in.Key, was.Key), OpenAs: in.OpenAs, Always: in.Always}
			// The password was for the old address. A new one has to be given with it.
			if in.Key == "" && was.URL != "" && was.URL != now.URL {
				now.Key = ""
			}
			st.Browser = now
			return nil
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof(isolatedBrowser, "%s saved the isolated browser's settings: %s", who(s), cmp.Or(now.URL, "(no address)"))
		out := map[string]any{"ok": true}
		if now.Key == "" && was.Key != "" {
			out["note"] = "Give the container's password again, as its address changed"
		} else if b.canManage() && now.Always && now.URL != "" && (!was.Always || was.URL != now.URL) {
			ctx, cancel := context.WithTimeout(r.Context(), browserStart)
			out["note"] = b.Switch(ctx, true)
			cancel()
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("POST /api/browser/open", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in opening
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		link, err := isolatedLink(in.URL)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		at, err := b.open(r.Context(), link, in.Mobile)
		if err != nil {
			fail(w, err)
			return
		}
		L.Infof(isolatedBrowser, "%s opened a session", who(s)) // not which site
		writeJSON(w, 200, map[string]any{"open": at, "as": h.store.Get().Browser.OpenAs})
	}))
	mux.HandleFunc("POST /api/browser/show", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Mobile bool }
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		st := h.store.Get().Browser
		if st.URL == "" || st.Key == "" {
			writeJSON(w, 409, map[string]any{"error": "set the isolated browser up first", "setup": true})
			return
		}
		at, err := b.show(r.Context(), in.Mobile)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"open": at, "as": st.OpenAs})
	}))
	id := func(r *http.Request) string { return url.PathEscape(r.PathValue("id")) }
	mux.HandleFunc("POST /api/browser/sessions/{id}/enter", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		at, err := b.enter(r.Context(), "/api/sessions/"+id(r)+"/enter", nil)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"open": at, "as": h.store.Get().Browser.OpenAs})
	}))
	mux.HandleFunc("DELETE /api/browser/sessions/{id}", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if err := b.call(r.Context(), "DELETE", "/api/sessions/"+id(r), nil, nil); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}
