package main

// Podcasts: a podcast sync server built into the hub, with a web player (podcasts_web.go).
//
// AntennaPod (and other apps) sync subscriptions and what was played, and where, through
// either of the two APIs it knows, both served here with the same data:
//   - Nextcloud's "gPodder Sync" app: /index.php/apps/gpoddersync/…, signed in with Nextcloud's
//     login flow v2 (AntennaPod opens the hub in the browser, you allow it, it gets its own
//     device password).
//   - the gpodder.net API v2: /api/2/…, with your hub username and a podcast password made on
//     the Podcasts page (never the hub password).
//
// Everything is kept in /config/podcasts/podcasts.json. Subscriptions are shared by every
// device (as Nextcloud's app does); for each episode only the newest action of each kind is
// kept, which is all players use.

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type podSub struct {
	URL     string `json:"url"`
	Changed int64  `json:"changed"` // server time (unix seconds) of the last add or remove
	Removed bool   `json:"removed,omitempty"`
	Added   int64  `json:"added,omitempty"`
}

type podAction struct {
	Podcast   string `json:"podcast"`
	Episode   string `json:"episode"`
	GUID      string `json:"guid,omitempty"`
	Action    string `json:"action"` // download, play, delete, new
	Timestamp string `json:"timestamp,omitempty"`
	Started   *int   `json:"started,omitempty"`
	Position  *int   `json:"position,omitempty"`
	Total     *int   `json:"total,omitempty"`
	Device    string `json:"device,omitempty"`
	Saved     int64  `json:"-"` // when it reached the server
}

// podActionFile keeps Saved in the file (it isn't sent to apps).
type podActionFile struct {
	podAction
	Saved int64 `json:"saved"`
}

type podDevice struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"` // nextcloud | gpodder
	Hash     string    `json:"hash"`
	Hint     string    `json:"hint"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"lastUsed,omitempty"`
}

type gpDevice struct {
	Caption string `json:"caption"`
	Type    string `json:"type"`
}

type podData struct {
	Subs     map[string]*podSub  `json:"subs"`
	Actions  []podActionFile     `json:"actions"`
	Devices  []podDevice         `json:"devices"`
	GDevices map[string]gpDevice `json:"gpodderDevices"`
}

type Podcasts struct {
	h    *Hub
	mu   sync.Mutex
	d    podData
	path string

	flows    *podFlows         // one list for everybody: the app that asks isn't signed in
	sessions map[string]string // gpodder.net session cookie -> device id
	feeds    *feedCache
}

// podFlows are the Nextcloud sign-ins going on, by poll token.
type podFlows struct {
	mu sync.Mutex
	m  map[string]*podFlow
}

type podFlow struct {
	poll, login string
	user        string // who allowed it
	created     time.Time
	device      string // filled when allowed
	password    string
	name        string
}

func (p *Podcasts) Enabled() bool { return p.h.serviceOn("podcasts") }

func newPodcasts(h *Hub) *Podcasts {
	p := &Podcasts{h: h, path: filepath.Join(h.cfg.ConfigDir, "podcasts", "podcasts.json"),
		flows: &podFlows{m: map[string]*podFlow{}}, sessions: map[string]string{}}
	if h.main != nil {
		p.flows = h.main.podcasts.flows
	}
	p.reload()
	_ = os.MkdirAll(filepath.Dir(p.path), 0o700) // so backups find the folder
	p.feeds = newFeedCache(filepath.Join(h.cfg.ConfigDir, "podcasts", "feeds"))
	p.feeds.web = h.web(30 * time.Second)
	return p
}

// reload reads the data file again (after a restore).
func (p *Podcasts) reload() {
	d := podData{}
	if b, err := os.ReadFile(p.path); err == nil {
		if err := json.Unmarshal(b, &d); err != nil {
			L.Errorf("podcasts", "can't read %s: %v", p.path, err)
		}
	}
	if d.Subs == nil {
		d.Subs = map[string]*podSub{}
	}
	if d.GDevices == nil {
		d.GDevices = map[string]gpDevice{}
	}
	p.mu.Lock()
	p.d = d
	p.mu.Unlock()
}

// save writes the data; the caller holds p.mu.
func (p *Podcasts) save() error {
	if err := os.MkdirAll(filepath.Dir(p.path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(p.d)
	if err != nil {
		return err
	}
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.path)
}

func nowUnix() int64 { return time.Now().Unix() }

// ---------- the shared data ----------

func cleanFeedURL(u string) string {
	u = strings.TrimSpace(strings.ReplaceAll(u, "%3A", ":"))
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") || len(u) > 2000 {
		return ""
	}
	return u
}

// changeSubs adds and removes subscriptions; returns the urls it rewrote (none: kept as sent).
func (p *Podcasts) changeSubs(add, remove []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := nowUnix()
	for _, u := range add {
		if u = cleanFeedURL(u); u == "" {
			continue
		}
		s := p.d.Subs[u]
		if s == nil {
			p.d.Subs[u] = &podSub{URL: u, Changed: now, Added: now}
		} else if s.Removed {
			s.Removed, s.Changed = false, now
		}
	}
	for _, u := range remove {
		if s := p.d.Subs[cleanFeedURL(u)]; s != nil && !s.Removed {
			s.Removed, s.Changed = true, now
		}
	}
	return p.save()
}

// subChanges: what was added and removed at or after since (a server time).
func (p *Podcasts) subChanges(since int64) (add, remove []string, ts int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	add, remove = []string{}, []string{}
	for _, s := range p.d.Subs {
		if s.Changed < since {
			continue
		}
		if s.Removed {
			remove = append(remove, s.URL)
		} else {
			add = append(add, s.URL)
		}
	}
	sort.Strings(add)
	sort.Strings(remove)
	return add, remove, nowUnix()
}

func (p *Podcasts) subscribed() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []string{}
	for _, s := range p.d.Subs {
		if !s.Removed {
			out = append(out, s.URL)
		}
	}
	sort.Strings(out)
	return out
}

func actionTime(a podAction) time.Time {
	for _, f := range []string{"2006-01-02T15:04:05", time.RFC3339, "2006-01-02T15:04:05.000"} {
		if t, err := time.Parse(f, a.Timestamp); err == nil {
			return t
		}
	}
	return time.Time{}
}

// addActions keeps, for each episode, the newest action of each kind.
func (p *Podcasts) addActions(in []podAction, device string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := nowUnix()
	idx := map[string]int{}
	key := func(a podAction) string { return a.Podcast + "\n" + a.Episode + "\n" + a.Action }
	for i, a := range p.d.Actions {
		idx[key(a.podAction)] = i
	}
	for _, a := range in {
		a.Action = strings.ToLower(strings.TrimSpace(a.Action))
		if a.Episode == "" || a.Podcast == "" || !strings.Contains("download play delete new flattr", a.Action) || a.Action == "" {
			continue
		}
		if a.Device == "" {
			a.Device = device
		}
		if a.Timestamp == "" {
			a.Timestamp = time.Now().UTC().Format("2006-01-02T15:04:05")
		}
		a.Saved = now
		if i, ok := idx[key(a)]; ok {
			if actionTime(a).Before(actionTime(p.d.Actions[i].podAction)) {
				continue // an older one, sent late by a device that was offline
			}
			p.d.Actions[i] = podActionFile{a, now}
			continue
		}
		idx[key(a)] = len(p.d.Actions)
		p.d.Actions = append(p.d.Actions, podActionFile{a, now})
	}
	if n := len(p.d.Actions); n > 200000 { // keep the newest
		sort.Slice(p.d.Actions, func(i, j int) bool { return p.d.Actions[i].Saved < p.d.Actions[j].Saved })
		p.d.Actions = append([]podActionFile{}, p.d.Actions[n-200000:]...)
	}
	return p.save()
}

func (p *Podcasts) actionsSince(since int64, podcast, device string) ([]podAction, int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []podAction{}
	for _, a := range p.d.Actions {
		if a.Saved < since || podcast != "" && a.Podcast != podcast || device != "" && a.Device != device {
			continue
		}
		x := a.podAction
		out = append(out, x)
	}
	sort.SliceStable(out, func(i, j int) bool { return actionTime(out[i]).Before(actionTime(out[j])) })
	return out, nowUnix()
}

// ---------- devices and sign-in ----------

func (p *Podcasts) newDevice(name, kind string) (podDevice, string, error) {
	if len(name) > 60 {
		name = name[:60]
	}
	tok := "pc-" + randHex(20)
	dv := podDevice{ID: randHex(6), Name: strings.TrimSpace(name), Kind: kind, Hash: hashToken(tok), Hint: tok[len(tok)-4:], Created: time.Now()}
	if dv.Name == "" {
		dv.Name = "Podcast app"
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.d.Devices = append(p.d.Devices, dv)
	return dv, tok, p.save()
}

func (p *Podcasts) deleteDevice(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, d := range p.d.Devices {
		if d.ID == id {
			p.d.Devices = append(p.d.Devices[:i], p.d.Devices[i+1:]...)
			for k, v := range p.sessions {
				if v == id {
					delete(p.sessions, k)
				}
			}
			_ = p.save()
			return true
		}
	}
	return false
}

// hasSession says whether an app's gpodder.net cookie is one of this person's.
func (p *Podcasts) hasSession(cookie string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.sessions[cookie]
	return ok
}

// auth: Basic with the hub username and a podcast password, or a gpodder.net session cookie.
func (p *Podcasts) auth(r *http.Request) (*podDevice, bool) {
	if !p.Enabled() {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	find := func(pred func(*podDevice) bool) *podDevice {
		for i := range p.d.Devices {
			if pred(&p.d.Devices[i]) {
				d := &p.d.Devices[i]
				if time.Since(d.LastUsed) > time.Hour {
					d.LastUsed = time.Now()
					_ = p.save()
				}
				cp := *d
				return &cp
			}
		}
		return nil
	}
	if u, pw, ok := r.BasicAuth(); ok {
		if !strings.EqualFold(u, p.h.cfg.User) {
			return nil, false
		}
		hsh := hashToken(pw)
		d := find(func(d *podDevice) bool { return subtle.ConstantTimeCompare([]byte(hsh), []byte(d.Hash)) == 1 })
		return d, d != nil
	}
	if c, err := r.Cookie("sessionid"); err == nil {
		if id, ok := p.sessions[c.Value]; ok {
			d := find(func(d *podDevice) bool { return d.ID == id })
			return d, d != nil
		}
	}
	return nil, false
}

func podJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (p *Podcasts) need(fn func(http.ResponseWriter, *http.Request, *podDevice)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d, ok := p.auth(r)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="S71 Hub podcasts"`)
			podJSON(w, 401, map[string]string{"error": "sign in with your hub username and a podcast password from the hub's Podcasts page"})
			return
		}
		fn(w, r, d)
	}
}

func sinceParam(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	if n < 0 {
		n = 0
	}
	return n
}

func readBody(r *http.Request, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil
	}
	return json.Unmarshal(b, v)
}

func (p *Podcasts) routes(mux *http.ServeMux) {
	// Nextcloud "gPodder Sync"
	mux.HandleFunc("POST /index.php/login/v2", p.ncLoginStart)
	mux.HandleFunc("POST /index.php/login/v2/poll", p.ncLoginPoll)
	mux.HandleFunc("GET /status.php", func(w http.ResponseWriter, r *http.Request) {
		podJSON(w, 200, map[string]any{"installed": true, "maintenance": false, "needsDbUpgrade": false, "productname": "RaidPilot"})
	})
	mux.HandleFunc("GET /index.php/apps/gpoddersync/subscriptions", p.need(func(w http.ResponseWriter, r *http.Request, _ *podDevice) {
		add, rm, ts := p.subChanges(sinceParam(r))
		podJSON(w, 200, map[string]any{"add": add, "remove": rm, "timestamp": ts})
	}))
	mux.HandleFunc("POST /index.php/apps/gpoddersync/subscription_change/create", p.need(func(w http.ResponseWriter, r *http.Request, _ *podDevice) {
		var in struct{ Add, Remove []string }
		if err := readBody(r, &in); err != nil {
			podJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		if err := p.changeSubs(in.Add, in.Remove); err != nil {
			podJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		podJSON(w, 200, map[string]any{"timestamp": nowUnix()})
	}))
	mux.HandleFunc("GET /index.php/apps/gpoddersync/episode_action", p.need(func(w http.ResponseWriter, r *http.Request, _ *podDevice) {
		acts, ts := p.actionsSince(sinceParam(r), "", "")
		podJSON(w, 200, map[string]any{"actions": acts, "timestamp": ts})
	}))
	mux.HandleFunc("POST /index.php/apps/gpoddersync/episode_action/create", p.need(func(w http.ResponseWriter, r *http.Request, d *podDevice) {
		var in []podAction
		if err := readBody(r, &in); err != nil {
			podJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		if err := p.addActions(in, d.Name); err != nil {
			podJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		podJSON(w, 200, map[string]any{"timestamp": nowUnix()})
	}))

	// gpodder.net API v2
	mux.HandleFunc("POST /api/2/auth/{user}/{op}", p.gpAuth)
	mux.HandleFunc("GET /api/2/devices/{file}", p.need(p.gpDevices))
	mux.HandleFunc("POST /api/2/devices/{user}/{file}", p.need(p.gpConfigureDevice))
	mux.HandleFunc("GET /api/2/subscriptions/{user}/{file}", p.need(func(w http.ResponseWriter, r *http.Request, _ *podDevice) {
		add, rm, ts := p.subChanges(sinceParam(r))
		podJSON(w, 200, map[string]any{"add": add, "remove": rm, "timestamp": ts})
	}))
	mux.HandleFunc("POST /api/2/subscriptions/{user}/{file}", p.need(func(w http.ResponseWriter, r *http.Request, _ *podDevice) {
		var in struct{ Add, Remove []string }
		if err := readBody(r, &in); err != nil {
			podJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		if err := p.changeSubs(in.Add, in.Remove); err != nil {
			podJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		podJSON(w, 200, map[string]any{"timestamp": nowUnix(), "update_urls": [][]string{}})
	}))
	// every subscription, for any device (also in gpodder.net's older v1 place)
	allSubs := p.need(func(w http.ResponseWriter, r *http.Request, _ *podDevice) {
		if strings.HasSuffix(r.URL.Path, ".opml") {
			p.writeOPML(w)
			return
		}
		podJSON(w, 200, p.subscribed())
	})
	mux.HandleFunc("GET /api/2/subscriptions/{file}", allSubs)
	mux.HandleFunc("GET /subscriptions/{file}", allSubs)
	mux.HandleFunc("GET /api/2/episodes/{file}", p.need(func(w http.ResponseWriter, r *http.Request, _ *podDevice) {
		q := r.URL.Query()
		acts, ts := p.actionsSince(sinceParam(r), q.Get("podcast"), q.Get("device"))
		podJSON(w, 200, map[string]any{"actions": acts, "timestamp": ts})
	}))
	mux.HandleFunc("POST /api/2/episodes/{file}", p.need(func(w http.ResponseWriter, r *http.Request, d *podDevice) {
		var in []podAction
		if err := readBody(r, &in); err != nil {
			podJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		if err := p.addActions(in, d.Name); err != nil {
			podJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		podJSON(w, 200, map[string]any{"timestamp": nowUnix(), "update_urls": [][]string{}})
	}))
	mux.HandleFunc("GET /api/2/sync-devices/{file}", p.need(func(w http.ResponseWriter, r *http.Request, _ *podDevice) {
		p.mu.Lock()
		ids := []string{}
		for id := range p.d.GDevices {
			ids = append(ids, id)
		}
		p.mu.Unlock()
		sort.Strings(ids)
		podJSON(w, 200, map[string]any{"synchronized": [][]string{ids}, "not-synchronized": []string{}})
	}))
	mux.HandleFunc("POST /api/2/sync-devices/{file}", p.need(func(w http.ResponseWriter, r *http.Request, _ *podDevice) {
		podJSON(w, 200, map[string]any{"synchronized": [][]string{}, "not-synchronized": []string{}}) // always one group here
	}))

	p.webRoutes(mux)
}

func (p *Podcasts) userOK(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSuffix(r.PathValue("user"), ".json"), p.h.cfg.User)
}

func (p *Podcasts) gpAuth(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("op") {
	case "login.json":
		d, ok := p.auth(r)
		if !ok || !p.userOK(r) {
			w.Header().Set("WWW-Authenticate", `Basic realm="S71 Hub podcasts"`)
			podJSON(w, 401, map[string]string{"error": "wrong username or podcast password"})
			L.Warnf("podcasts", "gPodder sign-in refused from %s", clientIP(r))
			return
		}
		sid := randHex(24)
		p.mu.Lock()
		p.sessions[sid] = d.ID
		if len(p.sessions) > 1000 {
			for k := range p.sessions {
				delete(p.sessions, k)
				break
			}
		}
		p.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "sessionid", Value: sid, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"})
		podJSON(w, 200, map[string]any{})
	case "logout.json":
		if c, err := r.Cookie("sessionid"); err == nil {
			p.mu.Lock()
			delete(p.sessions, c.Value)
			p.mu.Unlock()
		}
		podJSON(w, 200, map[string]any{})
	default:
		http.NotFound(w, r)
	}
}

func (p *Podcasts) gpDevices(w http.ResponseWriter, r *http.Request, _ *podDevice) {
	p.mu.Lock()
	n := 0
	for _, s := range p.d.Subs {
		if !s.Removed {
			n++
		}
	}
	out := []map[string]any{}
	for id, d := range p.d.GDevices {
		out = append(out, map[string]any{"id": id, "caption": d.Caption, "type": d.Type, "subscriptions": n})
	}
	p.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i]["id"].(string) < out[j]["id"].(string) })
	podJSON(w, 200, out)
}

func (p *Podcasts) gpConfigureDevice(w http.ResponseWriter, r *http.Request, _ *podDevice) {
	id := strings.TrimSuffix(r.PathValue("file"), ".json")
	if id == "" || len(id) > 100 {
		podJSON(w, 400, map[string]string{"error": "bad device id"})
		return
	}
	var in struct{ Caption, Type string }
	_ = readBody(r, &in)
	p.mu.Lock()
	d := p.d.GDevices[id]
	if in.Caption != "" {
		d.Caption = in.Caption
	}
	if in.Type != "" {
		d.Type = in.Type
	}
	if d.Type == "" {
		d.Type = "mobile"
	}
	p.d.GDevices[id] = d
	err := p.save()
	p.mu.Unlock()
	if err != nil {
		podJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	podJSON(w, 200, map[string]any{})
}

// ---------- Nextcloud login flow v2 ----------

func (p *Podcasts) ncLoginStart(w http.ResponseWriter, r *http.Request) {
	if !p.Enabled() {
		http.NotFound(w, r)
		return
	}
	f := &podFlow{poll: randHex(32), login: randHex(16), created: time.Now(), name: deviceName(r)}
	p.flows.mu.Lock()
	for k, x := range p.flows.m {
		if time.Since(x.created) > 20*time.Minute {
			delete(p.flows.m, k)
		}
	}
	if len(p.flows.m) > 50 {
		p.flows.mu.Unlock()
		podJSON(w, 429, map[string]string{"error": "too many sign-ins waiting"})
		return
	}
	p.flows.m[f.poll] = f
	p.flows.mu.Unlock()
	o := p.h.dialdeck.origin(r)
	podJSON(w, 200, map[string]any{"poll": map[string]string{"token": f.poll, "endpoint": o + "/index.php/login/v2/poll"}, "login": o + "/podcasts/connect?f=" + f.login})
}

func (p *Podcasts) ncLoginPoll(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	tok := r.PostFormValue("token")
	p.flows.mu.Lock()
	f := p.flows.m[tok]
	if f != nil && time.Since(f.created) > 20*time.Minute {
		delete(p.flows.m, tok)
		f = nil
	}
	if f == nil || f.password == "" {
		p.flows.mu.Unlock()
		podJSON(w, 404, map[string]any{})
		return
	}
	delete(p.flows.m, tok)
	pw, user := f.password, f.user
	p.flows.mu.Unlock()
	podJSON(w, 200, map[string]string{"server": p.h.dialdeck.origin(r), "loginName": user, "appPassword": pw})
}

// allowFlow: you allowed the app in the browser, signed in to the hub.
func (p *Podcasts) allowFlow(login string) (string, error) {
	p.flows.mu.Lock()
	var f *podFlow
	for _, x := range p.flows.m {
		if subtle.ConstantTimeCompare([]byte(x.login), []byte(login)) == 1 && time.Since(x.created) < 20*time.Minute {
			f = x
		}
	}
	done := f != nil && f.password != ""
	p.flows.mu.Unlock()
	if f == nil {
		return "", errors.New("this sign-in has expired: start it again in the app")
	}
	if done {
		return f.name, nil
	}
	name := "AntennaPod"
	if f.name != "" && !strings.Contains(strings.ToLower(f.name), "unknown") {
		name = "AntennaPod (" + f.name + ")"
	}
	_, tok, err := p.newDevice(name, "nextcloud")
	if err != nil {
		return "", err
	}
	p.flows.mu.Lock()
	f.password, f.user = tok, p.h.cfg.User
	p.flows.mu.Unlock()
	L.Infof("podcasts", "podcast app allowed: %s", name)
	return name, nil
}
