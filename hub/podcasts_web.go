package main

// The Podcasts page: your subscriptions and their episodes, a player that saves where you
// stopped (as AntennaPod does, so either picks up where the other left off), podcast
// passwords for apps, and moving in from Nextcloud's gPodder Sync or a gPodder server.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

func (p *Podcasts) webRoutes(mux *http.ServeMux) {
	api := p.h.api
	mux.HandleFunc("GET /api/podcasts", api(p.apiOverview))
	mux.HandleFunc("POST /api/podcasts/subscribe", api(p.apiSubscribe))
	mux.HandleFunc("DELETE /api/podcasts/subscribe", api(p.apiUnsubscribe))
	mux.HandleFunc("GET /api/podcasts/feed", api(p.apiFeed))
	mux.HandleFunc("GET /api/podcasts/latest", api(p.apiLatest))
	mux.HandleFunc("POST /api/podcasts/play", api(p.apiPlay))
	mux.HandleFunc("POST /api/podcasts/devices", api(p.apiNewDevice))
	mux.HandleFunc("DELETE /api/podcasts/devices/{id}", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		if !p.deleteDevice(r.PathValue("id")) {
			jsonErr(w, 404, errors.New("not found"))
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/podcasts/import/opml", api(p.apiImportOPML))
	mux.HandleFunc("POST /api/podcasts/import", api(p.apiImport))
	mux.HandleFunc("GET /api/podcasts/export.opml", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		w.Header().Set("Content-Disposition", `attachment; filename="podcasts.opml"`)
		p.writeOPML(w)
	}))
	mux.HandleFunc("GET /api/podcasts/media", api(p.apiMedia))
	mux.HandleFunc("POST /api/podcasts/connect", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct{ F string }
		_ = readJSON(r, &in)
		name, err := p.allowFlow(in.F)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "name": name})
	}))
	mux.HandleFunc("GET /podcasts/connect", func(w http.ResponseWriter, r *http.Request) {
		if p.h.auth.Session(r) == nil {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, podConnectPage)
	})
}

type epState struct {
	Position int    `json:"position"`
	Total    int    `json:"total,omitempty"`
	Played   bool   `json:"played,omitempty"`
	At       string `json:"at,omitempty"`
}

// states: the newest play position of each episode.
func (p *Podcasts) states() map[string]epState {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]epState{}
	for _, a := range p.d.Actions {
		if a.Action != "play" || a.Position == nil {
			continue
		}
		s := epState{Position: *a.Position, At: a.Timestamp}
		if a.Total != nil {
			s.Total = *a.Total
		}
		s.Played = s.Total > 0 && s.Position >= s.Total-30
		out[a.Episode] = s
	}
	return out
}

func (p *Podcasts) apiOverview(w http.ResponseWriter, r *http.Request, _ *Session) {
	subs := []map[string]any{}
	for _, u := range p.subscribed() {
		e := map[string]any{"url": u, "title": u}
		if f := p.feeds.cached(u); f != nil {
			e["title"], e["image"], e["author"], e["count"] = f.Title, f.Image, f.Author, len(f.Episodes)
			if len(f.Episodes) > 0 {
				e["latest"] = f.Episodes[0].Date
			}
			if f.Error != "" {
				e["error"] = f.Error
			}
		}
		subs = append(subs, e)
	}
	sort.SliceStable(subs, func(i, j int) bool {
		return strings.ToLower(fmt.Sprint(subs[i]["title"])) < strings.ToLower(fmt.Sprint(subs[j]["title"]))
	})
	p.mu.Lock()
	devs := []map[string]any{}
	for _, d := range p.d.Devices {
		devs = append(devs, map[string]any{"id": d.ID, "name": d.Name, "kind": d.Kind, "hint": d.Hint, "created": d.Created, "lastUsed": d.LastUsed})
	}
	nActs := len(p.d.Actions)
	p.mu.Unlock()
	writeJSON(w, 200, map[string]any{"subs": subs, "devices": devs, "actions": nActs, "origin": p.h.dialdeck.origin(r), "user": p.h.cfg.User})
	// fill in feeds never read yet, in the background
	go func() {
		for _, s := range subs {
			if _, ok := s["count"]; !ok {
				p.feeds.get(s["url"].(string), 6*time.Hour)
			}
		}
	}()
}

func (p *Podcasts) apiSubscribe(w http.ResponseWriter, r *http.Request, _ *Session) {
	var in struct{ URL string }
	_ = readJSON(r, &in)
	u := cleanFeedURL(in.URL)
	if u == "" {
		jsonErr(w, 400, errors.New("enter the feed's address (http:// or https://)"))
		return
	}
	f := p.feeds.get(u, time.Minute)
	if f.Error != "" && len(f.Episodes) == 0 {
		jsonErr(w, 400, errors.New(f.Error))
		return
	}
	if err := p.changeSubs([]string{u}, nil); err != nil {
		jsonErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "title": f.Title})
}

func (p *Podcasts) apiUnsubscribe(w http.ResponseWriter, r *http.Request, _ *Session) {
	if err := p.changeSubs(nil, []string{r.URL.Query().Get("url")}); err != nil {
		jsonErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (p *Podcasts) apiFeed(w http.ResponseWriter, r *http.Request, _ *Session) {
	u := cleanFeedURL(r.URL.Query().Get("url"))
	if u == "" {
		jsonErr(w, 400, errors.New("bad feed address"))
		return
	}
	age := time.Hour
	if r.URL.Query().Get("refresh") == "1" {
		age = 0
	}
	writeJSON(w, 200, map[string]any{"feed": p.feeds.get(u, age), "states": p.states(), "subscribed": contains(p.subscribed(), u)})
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// apiLatest: the newest episodes of every subscription.
func (p *Podcasts) apiLatest(w http.ResponseWriter, r *http.Request, _ *Session) {
	type row struct {
		podEpisode
		Podcast      string `json:"podcast"`
		PodcastTitle string `json:"podcastTitle"`
		PodcastImage string `json:"podcastImage,omitempty"`
	}
	subs := p.subscribed()
	feeds := make([]*podFeed, len(subs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i, u := range subs {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			sem <- struct{}{}
			feeds[i] = p.feeds.get(u, 2*time.Hour)
			<-sem
		}(i, u)
	}
	wg.Wait()
	rows := []row{}
	for i, f := range feeds {
		for j, e := range f.Episodes {
			if j >= 20 {
				break
			}
			rows = append(rows, row{e, subs[i], f.Title, f.Image})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Date.After(rows[j].Date) })
	if len(rows) > 80 {
		rows = rows[:80]
	}
	writeJSON(w, 200, map[string]any{"episodes": rows, "states": p.states()})
}

func (p *Podcasts) apiPlay(w http.ResponseWriter, r *http.Request, s *Session) {
	var in struct {
		Podcast, Episode, GUID   string
		Started, Position, Total int
	}
	if err := readJSON(r, &in); err != nil || in.Episode == "" || in.Podcast == "" {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	a := podAction{Podcast: in.Podcast, Episode: in.Episode, GUID: in.GUID, Action: "play", Device: "web",
		Timestamp: time.Now().UTC().Format("2006-01-02T15:04:05"), Started: &in.Started, Position: &in.Position}
	if in.Total > 0 {
		a.Total = &in.Total
	}
	if err := p.addActions([]podAction{a}, "web"); err != nil {
		jsonErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (p *Podcasts) apiNewDevice(w http.ResponseWriter, r *http.Request, _ *Session) {
	var in struct{ Name string }
	_ = readJSON(r, &in)
	d, tok, err := p.newDevice(in.Name, "gpodder")
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"id": d.ID, "password": tok, "user": p.h.cfg.User})
}

// apiMedia plays an episode through the hub: for http:// episodes on an https:// hub page
// (browsers refuse those) and ones on your own network. Only episodes of your feeds.
func (p *Podcasts) apiMedia(w http.ResponseWriter, r *http.Request, _ *Session) {
	u := r.URL.Query().Get("url")
	ok := false
	for _, s := range p.subscribed() {
		if f := p.feeds.cached(s); f != nil {
			for _, e := range f.Episodes {
				if e.URL == u {
					ok = true
					break
				}
			}
		}
		if ok {
			break
		}
	}
	if !ok {
		jsonErr(w, 404, errors.New("that episode isn't in your podcasts"))
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), "GET", u, nil)
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	if rg := r.Header.Get("Range"); rg != "" {
		req.Header.Set("Range", rg)
	}
	req.Header.Set("User-Agent", "S71Hub-Podcasts/1.0")
	resp, err := p.h.web(0).Do(req)
	if err != nil {
		jsonErr(w, 502, err)
		return
	}
	defer resp.Body.Close()
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (p *Podcasts) apiImportOPML(w http.ResponseWriter, r *http.Request, _ *Session) {
	urls, err := parseOPML(r.Body)
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	if err := p.changeSubs(urls, nil); err != nil {
		jsonErr(w, 500, err)
		return
	}
	L.Infof("podcasts", "imported %d podcasts from an OPML file", len(urls))
	writeJSON(w, 200, map[string]any{"subs": len(urls)})
}

// apiImport moves your podcasts in from Nextcloud's gPodder Sync or a gPodder server.
func (p *Podcasts) apiImport(w http.ResponseWriter, r *http.Request, _ *Session) {
	var in struct{ Kind, URL, User, Password string }
	if readJSON(r, &in) != nil || in.URL == "" || in.User == "" || in.Password == "" {
		jsonErr(w, 400, errors.New("enter the server's address, your username and password"))
		return
	}
	base := strings.TrimRight(strings.TrimSpace(in.URL), "/")
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "https://" + base
	}
	base = strings.TrimSuffix(base, "/index.php")
	subs, acts, err := importPodcasts(p.h.web(0), in.Kind, base, in.User, in.Password)
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	if err := p.changeSubs(subs, nil); err != nil {
		jsonErr(w, 500, err)
		return
	}
	if err := p.addActions(acts, "imported"); err != nil {
		jsonErr(w, 500, err)
		return
	}
	L.Infof("podcasts", "moved in from %s: %d podcasts, %d episode actions", in.Kind, len(subs), len(acts))
	writeJSON(w, 200, map[string]any{"subs": len(subs), "actions": len(acts)})
}

func importPodcasts(web *http.Client, kind, base, user, pass string) ([]string, []podAction, error) {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Timeout: 2 * time.Minute, Jar: jar, Transport: web.Transport}
	get := func(method, u string, v any) error {
		req, err := http.NewRequest(method, u, nil)
		if err != nil {
			return err
		}
		req.SetBasicAuth(user, pass)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("OCS-APIRequest", "true")
		resp, err := c.Do(req)
		if err != nil {
			return fmt.Errorf("can't reach %s: %v", base, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			return errors.New("the server refused the username or password (for Nextcloud, use an app password: Settings → Security)")
		}
		if resp.StatusCode == 404 {
			return fmt.Errorf("%s isn't there (HTTP 404): is this the right kind of server?", u)
		}
		if resp.StatusCode != 200 {
			return fmt.Errorf("%s answered HTTP %d", u, resp.StatusCode)
		}
		if v == nil {
			return nil
		}
		return json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(v)
	}
	var subs []string
	var acts struct {
		Actions []podAction `json:"actions"`
	}
	switch kind {
	case "nextcloud":
		var s struct{ Add, Remove []string }
		if err := get("GET", base+"/index.php/apps/gpoddersync/subscriptions?since=0", &s); err != nil {
			return nil, nil, err
		}
		subs = s.Add
		if err := get("GET", base+"/index.php/apps/gpoddersync/episode_action?since=0", &acts); err != nil {
			return nil, nil, err
		}
	case "gpodder":
		u := url.PathEscape(user)
		if err := get("POST", base+"/api/2/auth/"+u+"/login.json", nil); err != nil {
			return nil, nil, err
		}
		if err := get("GET", base+"/subscriptions/"+u+".json", &subs); err != nil {
			// servers without the all-devices list: each device's own
			var devs []struct{ ID string }
			if err2 := get("GET", base+"/api/2/devices/"+u+".json", &devs); err2 != nil {
				return nil, nil, err
			}
			seen := map[string]bool{}
			for _, d := range devs {
				var s struct{ Add []string }
				if get("GET", base+"/api/2/subscriptions/"+u+"/"+url.PathEscape(d.ID)+".json?since=0", &s) == nil {
					for _, x := range s.Add {
						if !seen[x] {
							seen[x] = true
							subs = append(subs, x)
						}
					}
				}
			}
		}
		if err := get("GET", base+"/api/2/episodes/"+u+".json?since=0", &acts); err != nil {
			return nil, nil, err
		}
	default:
		return nil, nil, errors.New("pick Nextcloud or gPodder")
	}
	return subs, acts.Actions, nil
}

const podConnectPage = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Allow a podcast app · RaidPilot</title><link rel="stylesheet" href="/assets/hub.css">
<style>body{display:grid;place-items:center;min-height:100vh;margin:0}.box{max-width:420px;margin:20px}</style></head>
<body><div class="card box"><h2 style="margin-top:0">Allow a podcast app?</h2>
<p class="muted" id="m">AntennaPod (or another podcast app) asks to sync your podcasts with RaidPilot: your subscriptions and what you played. It gets its own password, listed on the hub's Podcasts page, where you can remove it.</p>
<div class="row" id="b"><button class="btn primary" id="ok">Allow</button><a class="btn" href="/">Cancel</a></div></div>
<script>
const f=new URLSearchParams(location.search).get('f')||'';
document.getElementById('ok').onclick=async()=>{
  const r=await fetch('/api/podcasts/connect',{method:'POST',headers:{'Content-Type':'application/json','X-S71':'1'},body:JSON.stringify({f})});
  const j=await r.json().catch(()=>({}));
  document.getElementById('b').remove();
  document.getElementById('m').textContent=r.ok?'Done: go back to the app, it finishes signing in by itself. You can close this page.':(j.error||'That did not work.');
};
</script></body></html>`
