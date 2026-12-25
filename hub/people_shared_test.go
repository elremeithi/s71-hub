package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
)

// arrSpy stands in for one of ArrDeck's services. What it's asked is written down, and every
// answer has things in it that are the owner's alone.
type arrSpy struct {
	mu    sync.Mutex
	asked []string
	next  http.Handler
}

func (s *arrSpy) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.asked)
}

func (s *arrSpy) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.asked) == 0 {
		return ""
	}
	return s.asked[len(s.asked)-1]
}

const ownersOnly = "ONLY-THE-OWNERS"

func (s *arrSpy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.asked = append(s.asked, r.Method+" "+r.URL.RequestURI())
	s.mu.Unlock()
	secret := map[string]any{"path": "/data/" + ownersOnly, "downloadUrl": "http://prowlarr/1?apikey=" + ownersOnly, "statusMessages": []any{map[string]any{"title": ownersOnly}}}
	title := func(more map[string]any) map[string]any {
		m := map[string]any{"id": 50, "title": "Interstellar", "year": 2014, "folderName": ownersOnly, "rootFolderPath": ownersOnly, "tags": []any{ownersOnly}, "genres": []any{"Drama", map[string]any{"x": ownersOnly}},
			"images":    []any{map[string]any{"coverType": "poster", "url": "/MediaCover/50/poster.jpg", "extra": ownersOnly}},
			"ratings":   map[string]any{"imdb": map[string]any{"value": 8.7, "type": ownersOnly}},
			"movieFile": map[string]any{"size": 20, "relativePath": ownersOnly, "path": ownersOnly, "quality": map[string]any{"quality": map[string]any{"name": "Bluray-1080p", "source": ownersOnly}}}}
		for k, v := range secret {
			m[k] = v
		}
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	say := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if r.Method != http.MethodGet {
		s.next.ServeHTTP(w, r)
		return
	}
	switch p := strings.TrimPrefix(r.URL.Path, "/api/v3"); p {
	case "/movie/50":
		say(title(nil))
	case "/movie", "/series":
		say([]any{title(nil), title(map[string]any{"id": 51})})
	case "/series/60":
		say(title(map[string]any{"id": 60, "seasons": []any{map[string]any{"seasonNumber": 1, "monitored": true, "images": ownersOnly, "statistics": map[string]any{"episodeCount": 9, "releaseGroups": []any{ownersOnly}}}}}))
	case "/calendar", "/episode":
		say([]any{map[string]any{"id": 7, "title": "Pilot", "seasonNumber": 1, "series": title(nil), "episodeFile": secret, "comments": ownersOnly}})
	case "/queue":
		say(map[string]any{"page": 1, "indexer": ownersOnly, "records": []any{map[string]any{"id": 3, "size": 10, "sizeleft": 4, "status": "downloading", "title": ownersOnly, "indexer": ownersOnly, "downloadId": ownersOnly, "outputPath": ownersOnly, "movie": title(nil)}}})
	case "/MediaCover/50/poster-250.jpg":
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = io.WriteString(w, "a picture")
	case "/MediaCover/50/fanart.jpg":
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<script>"+ownersOnly+"</script>")
	default:
		s.next.ServeHTTP(w, r)
	}
}

// pplArr gives the owner's ArrDeck two servers with everything in them.
func pplArr(t *testing.T, h *Hub) (*fakeArr, map[string]*arrSpy, func()) {
	f := newFakeArr()
	spies := map[string]*arrSpy{}
	var stops []func()
	at := func(svc string) *ArrConn {
		s := &arrSpy{next: http.NotFoundHandler()}
		if arrLooks[svc] != nil {
			s.next = f.handler(svc)
		}
		srv := httptest.NewServer(s)
		stops = append(stops, srv.Close)
		spies[svc] = s
		return &ArrConn{URL: srv.URL, Key: svc + "-key", User: "owner-name", Pass: "owner-pass"}
	}
	full := ArrServer{ID: "s1", Name: "Home", Radarr: at("radarr"), Sonarr: at("sonarr"), Prowlarr: at("prowlarr"), Mangarr: at("mangarr"), MangaHarbor: at("mangaharbor")}
	b, _ := json.Marshal([]ArrServer{full, {ID: "s2", Name: "Books", Mangarr: full.Mangarr}})
	if err := os.MkdirAll(h.cfg.ConfigDir+"/arrdeck", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.arrdeck.path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		for _, s := range stops {
			s()
		}
		stops = nil
	}
	t.Cleanup(stop)
	return f, spies, stop
}

func TestPeopleArrDeck(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	f, spies, stop := pplArr(t, h)
	id, k1 := c.invite(owner, "sara", "arrdeck")
	_, k2 := c.invite(owner, "omar", "links")
	sara, omar := c.join(k1, pplPass), c.join(k2, pplPass)
	const at = "/app/arrdeck/api/arrdeck"
	asked := func() int {
		n := 0
		for _, s := range spies {
			n += s.count()
		}
		return n
	}
	ask := func(ck *http.Cookie, method, path string, body any) (int, string) {
		t.Helper()
		w, _ := loginDo(t, mux, loginCall{method: method, path: path, body: body, cookie: ck, ip: "192.168.1.30"})
		for _, no := range []string{ownersOnly, "127.0.0.1", "-key", "owner-name", "owner-pass", "/data", "/old"} {
			if strings.Contains(w.Body.String(), no) {
				t.Errorf("%s %s says %q: %.300s", method, path, no, w.Body)
			}
		}
		return w.Code, w.Body.String()
	}

	// her menu and page have it, and omar's don't
	_, me := c.do(sara, "GET", "/api/me", nil)
	if b, _ := json.Marshal(me); !strings.Contains(string(b), `"path":"/app/arrdeck/"`) || !strings.Contains(string(b), `"id":"arrdeck"`) {
		t.Errorf("her menu: %s", b)
	}
	if code, page := ask(sara, "GET", "/app/arrdeck/", nil); code != 200 || !strings.Contains(page, "/app/arrdeck") || !strings.Contains(page, "arrdeck.js") {
		t.Errorf("page: %d %.200s", code, page)
	}
	if code, js := ask(sara, "GET", "/app/arrdeck/assets/arrdeck-app.js", nil); code != 200 || !strings.Contains(js, "ArrDeckBase") {
		t.Errorf("script: %d", code)
	}
	if code, _ := ask(sara, "GET", "/app/arrdeck/assets/people.js", nil); code != 404 {
		t.Errorf("another file of the hub's: %d", code)
	}
	for _, p := range []string{"/app/arrdeck/", at + "/servers", at + "/s/s1/radarr/api/v3/movie"} {
		if code, _ := ask(omar, "GET", p, nil); code != 403 {
			t.Errorf("omar at %s: %d", p, code)
		}
	}
	code, list := ask(sara, "GET", at+"/servers", nil)
	if want := `{"person":true,"servers":[{"id":"s1","name":"Home","radarr":true,"sonarr":true}]}`; code != 200 || strings.TrimSpace(list) != want {
		t.Errorf("servers: %d %s", code, list)
	}

	// what she may look at comes without what's only the owner's (ask checks that)
	for _, x := range [][3]string{
		{"radarr/api/v3/movie", `"title":"Interstellar"`, "GET /api/v3/movie?"},
		{"radarr/api/v3/movie/50", `"name":"Bluray-1080p"`, "GET /api/v3/movie/50?"},
		{"radarr/api/v3/movie/lookup?term=dune&apikey=x", `"title":"Dune"`, "GET /api/v3/movie/lookup?term=dune"},
		{"radarr/api/v3/calendar?start=2026-12-25&end=2027-01-25&unmonitored=true", `"id":7`, "GET /api/v3/calendar?end=2027-01-25&start=2026-12-25"},
		{"radarr/api/v3/queue?page=1&pageSize=100&includeMovie=true", `"records":[{"id":3`, "GET /api/v3/queue?includeMovie=true&page=1&pageSize=100"},
		{"radarr/api/v3/qualityprofile", `"name":"HD-1080p"`, "GET /api/v3/qualityprofile?"},
		{"radarr/api/v3/rootfolder", `[{"path":"old"},{"path":"movies"}]`, "GET /api/v3/rootfolder"},
		{"radarr/MediaCover/50/poster-250.jpg", "a picture", "GET /MediaCover/50/poster-250.jpg"},
		{"sonarr/api/v3/series", `"poster"`, "GET /api/v3/series?"},
		{"sonarr/api/v3/series/60", `"episodeCount":9`, "GET /api/v3/series/60?"},
		{"sonarr/api/v3/series/lookup?term=severance", `"title":"Severance"`, "GET /api/v3/series/lookup?term=severance"},
		{"sonarr/api/v3/episode?seriesId=60&includeEpisodeFile=true", `"title":"Pilot"`, "GET /api/v3/episode?includeEpisodeFile=true&seriesId=60"},
		{"sonarr/api/v3/queue?page=1", `"sizeleft":4`, "GET /api/v3/queue?page=1"},
	} {
		svc, _, _ := strings.Cut(x[0], "/")
		if code, body := ask(sara, "GET", at+"/s/s1/"+x[0], nil); code != 200 || !strings.Contains(body, x[1]) {
			t.Errorf("%s: %d %.300s", x[0], code, body)
		}
		if got := spies[svc].last(); got != x[2] {
			t.Errorf("%s asked for %q, want %q", x[0], got, x[2])
		}
	}
	if code, _ := ask(sara, "GET", at+"/s/s1/radarr/MediaCover/50/fanart.jpg", nil); code != 404 {
		t.Errorf("a picture that is a page: %d", code)
	}

	// nothing else reaches any of the services
	before := asked()
	for _, x := range []string{
		"GET prowlarr/api/v1/indexer", "GET prowlarr/api/v1/search?query=x", "POST prowlarr/api/v1/search", "GET mangarr/api/v1/series", "GET mangaharbor/api/sources", "GET other/api/v3/movie",
		"GET radarr/api/v3/release?movieId=50", "POST radarr/api/v3/release", "GET radarr/api/v3/history", "GET radarr/api/v3/indexer", "GET radarr/api/v3/downloadclient", "GET radarr/api/v3/notification",
		"GET radarr/api/v3/system/status", "GET radarr/api/v3/system/backup", "GET radarr/api/v3/log", "GET radarr/api/v3/log/file", "GET radarr/api/v3/config/host", "GET radarr/api/v3/rootfolder/1", "GET radarr/api/v3/command",
		"GET radarr/api/v3/movie/lookup/tmdb?tmdbId=1", "GET radarr/api/v3/series", "GET sonarr/api/v3/movie", "GET radarr/api/v1/movie", "GET radarr/api/v3/movie/50/..%2f..%2fsystem%2fstatus", "GET radarr/api/v3/movie%2f..%2findexer",
		"GET radarr/api/v3/movie/", "GET radarr/api/v3/movie/x", "GET radarr/backup/manual/x.zip", "GET radarr/feed/v3/calendar/radarr.ics", "GET radarr/MediaCover/..%2fapi%2fv3%2findexer", "GET radarr/MediaCover/50/config.xml", "GET radarr/",
		"PUT radarr/api/v3/movie/50", "DELETE radarr/api/v3/movie/50?deleteFiles=true", "PATCH radarr/api/v3/movie/50", "DELETE radarr/api/v3/queue/3?removeFromClient=true", "PUT sonarr/api/v3/series/60", "DELETE sonarr/api/v3/series/60",
		"PUT sonarr/api/v3/episode/monitor", "POST radarr/api/v3/movie/editor", "POST radarr/api/v3/movie/import", "POST radarr/api/v3/rootfolder", "POST radarr/api/v3/series", "POST sonarr/api/v3/movie", "POST radarr/api/v3/indexer",
	} {
		method, p, _ := strings.Cut(x, " ")
		if code, body := ask(sara, method, at+"/s/s1/"+p, map[string]any{}); code != 403 {
			t.Errorf("%s: %d %.200s", x, code, body)
		}
	}
	for _, x := range []string{"PUT /servers", "POST /servers", "POST /test", "GET /backup-files", "GET /backup-files/file?path=x.zip", "POST /import", "GET /"} {
		method, p, _ := strings.Cut(x, " ")
		if code, body := ask(sara, method, at+p, map[string]any{}); code != 403 {
			t.Errorf("%s: %d %.200s", x, code, body)
		}
	}
	for _, body := range []map[string]any{
		{"name": "RefreshMovie"}, {"name": "RssSync"}, {"name": "Backup"}, {"name": "MissingMoviesSearch"}, {"name": "RenameMovie", "movieIds": []int{50}}, {"name": "MoviesSearch"}, {"name": "MoviesSearch", "movieIds": []int{50, 51}}, {"name": "SeriesSearch", "seriesId": 60}, {},
	} {
		if code, _ := ask(sara, "POST", at+"/s/s1/radarr/api/v3/command", body); code != 403 {
			t.Errorf("command %v: %d", body, code)
		}
	}
	if code, _ := ask(sara, "GET", at+"/s/s2/radarr/api/v3/movie", nil); code != 404 {
		t.Errorf("a server without Radarr: %d", code)
	}
	if n := asked() - before; n != 0 {
		t.Errorf("%d of the refused requests were passed on", n)
	}
	// and not without the header that other sites can't send
	r := httptest.NewRequest("POST", at+"/s/s1/radarr/api/v3/command", strings.NewReader(`{"name":"MoviesSearch","movieIds":[50]}`))
	r.AddCookie(sara)
	w := httptest.NewRecorder()
	if mux.ServeHTTP(w, r); w.Code != 403 || asked() != before {
		t.Errorf("from another site: %d", w.Code)
	}

	// adding: only the number and the choices count, whatever else is sent
	movie := func(more map[string]any) map[string]any {
		m := map[string]any{"tmdbId": 1, "title": "Something else", "id": 999, "path": "/etc", "folder": "x", "tags": []int{1}, "monitored": false, "rootFolderPath": "movies", "qualityProfileId": 4,
			"minimumAvailability": "announced", "addOptions": map[string]any{"searchForMovie": false, "monitor": "movieAndCollection", "ignoreEpisodesWithFiles": true}}
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	add := at + "/s/s1/radarr/api/v3/movie"
	if code, body := ask(sara, "POST", add, movie(nil)); code != 201 || !strings.Contains(body, `"title":"Dune"`) {
		t.Fatalf("adding: %d %s", code, body)
	}
	got := f.added[0]
	opts, _ := got["addOptions"].(map[string]any)
	if got["title"] != "Dune" || got["rootFolderPath"] != "/data/movies" || got["qualityProfileId"] != 4.0 || got["minimumAvailability"] != "announced" || got["monitored"] != true ||
		opts["searchForMovie"] != false || opts["monitor"] != "movieOnly" || len(opts) != 2 || got["path"] != nil || got["id"] != nil || got["folder"] != nil || got["tags"] != nil {
		t.Errorf("added: %v", got)
	}
	for _, bad := range []map[string]any{{"rootFolderPath": "/etc"}, {"rootFolderPath": "/data/movies"}, {"rootFolderPath": ""}, {"tmdbId": 0}, {"tmdbId": -1}, {"qualityProfileId": 0}, {"minimumAvailability": "x"}} {
		if code, body := ask(sara, "POST", add, movie(bad)); code != 400 {
			t.Errorf("%v: %d %s", bad, code, body)
		}
	}
	if code, body := ask(sara, "POST", add, movie(map[string]any{"tmdbId": 4040})); code != 502 && code != 404 {
		t.Errorf("a movie that isn't there: %d %s", code, body)
	}
	f.refuse = "Heat"
	if code, body := ask(sara, "POST", add, movie(map[string]any{"tmdbId": 7})); code != 409 || !strings.Contains(body, "in the library already") {
		t.Errorf("one that Radarr refuses: %d %s", code, body)
	}
	if code, body := ask(sara, "POST", at+"/s/s1/sonarr/api/v3/series", map[string]any{"tvdbId": 101, "rootFolderPath": "tv", "qualityProfileId": 1, "seriesType": "anime", "seasonFolder": false,
		"addOptions": map[string]any{"monitor": "firstSeason", "searchForMissingEpisodes": true, "searchForCutoffUnmetEpisodes": true}}); code != 201 || !strings.Contains(body, `"title":"Severance"`) {
		t.Fatalf("adding a show: %d %s", code, body)
	}
	got = f.added[1]
	opts, _ = got["addOptions"].(map[string]any)
	if got["title"] != "Severance" || got["rootFolderPath"] != "/tv" || got["seriesType"] != "anime" || got["seasonFolder"] != false || opts["monitor"] != "firstSeason" || opts["searchForMissingEpisodes"] != true || opts["searchForCutoffUnmetEpisodes"] != false {
		t.Errorf("added show: %v", got)
	}
	if len(f.added) != 2 {
		t.Errorf("%d titles added", len(f.added))
	}
	// searching for one that's there
	for _, x := range []struct {
		svc  string
		body map[string]any
	}{
		{"radarr", map[string]any{"name": "MoviesSearch", "movieIds": []int{50}}}, {"sonarr", map[string]any{"name": "EpisodeSearch", "episodeIds": []int{7}}},
		{"sonarr", map[string]any{"name": "SeasonSearch", "seriesId": 60, "seasonNumber": 0}}, {"sonarr", map[string]any{"name": "SeriesSearch", "seriesId": 60}},
	} {
		if code, body := ask(sara, "POST", at+"/s/s1/"+x.svc+"/api/v3/command", x.body); code != 200 || spies[x.svc].last() != "POST /api/v3/command" {
			t.Errorf("%v: %d %s", x.body, code, body)
		}
	}

	// services that are down: in words, with no address in them (ask checks that)
	stop()
	for _, p := range []string{"radarr/api/v3/movie", "sonarr/api/v3/rootfolder"} {
		if code, body := ask(sara, "GET", at+"/s/s1/"+p, nil); code != 502 || !strings.Contains(body, "ask the owner") {
			t.Errorf("%s when it's down: %d %s", p, code, body)
		}
	}

	// closed again for her, and for everybody
	if code, out := c.do(owner, "PUT", "/api/people/"+id, map[string]any{"may": []string{}}); code != 200 {
		t.Fatalf("closing: %d %v", code, out)
	}
	if code, _ := ask(sara, "GET", at+"/servers", nil); code != 403 {
		t.Errorf("closed for her: %d", code)
	}
	if code, out := c.do(owner, "PUT", "/api/people/"+id, map[string]any{"may": []string{"arrdeck"}, "code": "testpass123"}); code != 200 {
		t.Fatalf("opening: %d %v", code, out)
	}
	if code, _ := ask(sara, "GET", at+"/servers", nil); code != 200 {
		t.Errorf("opened again: %d", code)
	}
	if err := h.setService("arrdeck", false); err != nil {
		t.Fatal(err)
	}
	if code, _ := ask(sara, "GET", at+"/servers", nil); code != 403 {
		t.Errorf("ArrDeck switched off: %d", code)
	}
}

func TestKeepJSON(t *testing.T) {
	k := keepOnly("id name").and("sub", keepOnly("a"))
	for in, want := range map[string]string{
		`[{"id":1,"x":2},{"id":12345678901234567,"sub":{"a":1,"b":2}}]`: `[{"id":1},{"id":12345678901234567,"sub":{"a":1}}]`,
		" \n\t [ ] ":                         `[]`,
		`{"id":1,"x":{"id":2}}`:              `{"id":1}`,
		`{"records":[{"id":1,"x":2}],"x":3}`: `{"records":[{"id":1}]}`,
		`{"id":{"secret":1},"name":["a",{"secret":1}],"sub":[{"a":1,"b":2}]}`: `{"name":["a"],"sub":[{"a":1}]}`,
		`{"sub":"text","id":null}`: `{"id":null,"sub":"text"}`,
	} {
		var out bytes.Buffer
		if err := keepJSON(&out, strings.NewReader(in), k); err != nil || strings.TrimSpace(out.String()) != want {
			t.Errorf("%s\n gave %s (%v)\n want %s", in, out.String(), err, want)
		}
	}
	for _, in := range []string{"", "<html>secret</html>", `"secret"`, `[{"id":1},`, `[1,2]`, `["secret"]`, `{"id":1`} {
		var out bytes.Buffer
		err := keepJSON(&out, strings.NewReader(in), k)
		if err == nil || strings.Contains(out.String(), "secret") || !json.Valid(out.Bytes()) {
			t.Errorf("%q gave %q, %v", in, out.String(), err)
		}
	}
}

func TestPeopleTorrents(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	fp := &fakeProwlarr{}
	ps := httptest.NewServer(fp)
	defer ps.Close()
	fp.base = ps.URL
	fq := &fakeQbit{sids: map[string]bool{}, saves: "/data/torrents/"}
	qs := httptest.NewServer(fq)
	defer qs.Close()
	id, k1 := c.invite(owner, "sara", "torrents")
	_, k2 := c.invite(owner, "omar", "torrents")
	_, k3 := c.invite(owner, "noor", "links")
	sara, omar, noor := c.join(k1, pplPass), c.join(k2, pplPass), c.join(k3, pplPass)
	ask := func(ck *http.Cookie, method, path string, body any) (int, map[string]any) {
		t.Helper()
		w, out := loginDo(t, mux, loginCall{method: method, path: path, body: body, cookie: ck, ip: "192.168.1.30"})
		for _, no := range []string{fakeProwlarrKey, fakeQbitPass, "127.0.0.1", "/data/torrents", `"admin"`} {
			if strings.Contains(w.Body.String(), no) {
				t.Errorf("%s %s says %q: %.300s", method, path, no, w.Body)
			}
		}
		return w.Code, out
	}

	// before it's set up
	if code, out := ask(sara, "GET", "/api/torrents", nil); code != 200 || out["prowlarr"] != false || out["qbit"] != false {
		t.Errorf("not set up: %d %v", code, out)
	}
	if code, out := ask(sara, "GET", "/api/torrents/search?q=ubuntu", nil); code != 409 || !strings.Contains(fmt.Sprint(out["error"]), "ask the owner") {
		t.Errorf("searching before: %d %v", code, out)
	}
	_ = h.store.Update(func(st *State) error {
		st.Torrents = TorrentsState{ProwlarrURL: ps.URL, ProwlarrKey: fakeProwlarrKey, QbitURL: qs.URL, QbitUser: "admin", QbitPass: fakeQbitPass, Category: "hub"}
		return nil
	})
	code, out := ask(sara, "GET", "/api/torrents", nil)
	if b, _ := json.Marshal(out); code != 200 || string(b) != `{"person":true,"prowlarr":true,"qbit":true}` {
		t.Errorf("her view: %d %s", code, b)
	}
	if _, me := c.do(sara, "GET", "/api/me", nil); fmt.Sprint(me["torrents"]) != "map[enabled:true]" {
		t.Errorf("me: %v", me["torrents"])
	}
	for _, x := range [][2]string{{"GET", "/api/torrents"}, {"GET", "/api/torrents/downloads"}, {"POST", "/api/torrents/add"}} {
		if code, _ := ask(noor, x[0], x[1], map[string]any{}); code != 403 {
			t.Errorf("noor, %s: %d", x[1], code)
		}
	}
	if code, _ := ask(sara, "PUT", "/api/torrents/settings", map[string]any{"qbitUrl": "http://192.168.1.1"}); code != 403 {
		t.Errorf("settings: %d", code)
	}

	// searching and adding
	code, out = ask(sara, "GET", "/api/torrents/indexers", nil)
	if code != 200 || len(out["indexers"].([]any)) != 2 {
		t.Errorf("indexers: %d %v", code, out)
	}
	code, out = ask(sara, "GET", "/api/torrents/search?q=ubuntu", nil)
	if code != 200 || len(out["results"].([]any)) != 4 {
		t.Fatalf("search: %d %v", code, out)
	}
	pick := ""
	for _, x := range out["results"].([]any) {
		if m := x.(map[string]any); m["title"] == "Ubuntu 24.04 desktop" {
			pick = m["id"].(string)
		}
	}
	if code, out := ask(sara, "POST", "/api/torrents/add", map[string]any{"id": pick}); code != 200 {
		t.Fatalf("add: %d %v", code, out)
	}
	tag := h.people.byID(id).torrentTag()
	if a := fq.added[0]; a["file"] == "" || a["tags"] != tag || a["savepath"] != "/data/torrents/sara" || a["autoTMM"] != "false" || a["category"] != "hub" {
		t.Errorf("added: %v", a)
	}
	_ = h.store.Update(func(st *State) error { st.Torrents.SavePath = "/downloads/hub"; return nil })
	bad := "magnet:?xt=urn:btih:" + strings.Repeat("d", 40) + "&dn=A+name&tr=" + url.QueryEscape("http://192.168.1.1/announce") + "&tr=" + url.QueryEscape("udp://tracker.example.com:1337") +
		"&ws=" + url.QueryEscape("http://192.168.1.1/reboot") + "&xs=" + url.QueryEscape("http://192.168.1.1/x.torrent") + "&as=http://nas/&x.pe=192.168.1.1:22"
	if code, out := ask(omar, "POST", "/api/torrents/add", map[string]any{"magnet": bad}); code != 200 {
		t.Fatalf("magnet: %d %v", code, out)
	}
	if a := fq.added[1]; a["urls"] != "magnet:?xt=urn:btih:"+strings.Repeat("d", 40)+"&dn=A+name&tr="+url.QueryEscape("udp://tracker.example.com:1337") || a["savepath"] != "/downloads/hub/omar" || a["tags"] == tag {
		t.Errorf("magnet: %v", a)
	}
	for _, m := range []string{"", "https://example.com/x.torrent", "file:///etc/passwd", "magnet:?dn=x", "magnet:?xt=urn:btih:short"} {
		if code, _ := ask(sara, "POST", "/api/torrents/add", map[string]any{"magnet": m}); code != 409 {
			t.Errorf("%q: %d", m, code)
		}
	}
	if len(fq.added) != 2 {
		t.Errorf("%d were sent", len(fq.added))
	}

	// she sees and touches only what's hers
	hash := func(c string) string { return strings.Repeat(c, 40) }
	fq.mu.Lock()
	fq.torrent = []map[string]any{
		{"hash": hash("a"), "name": "The owner's", "tags": "", "category": "hub"}, {"hash": hash("b"), "name": "Hers", "tags": "linux, " + tag, "category": "hub"},
		{"hash": hash("c"), "name": "His", "tags": h.people.byUser("omar").torrentTag()}, {"hash": hash("d"), "name": "Nearly", "tags": tag + "x, x" + tag + ",sara"},
	}
	fq.calls = nil
	fq.mu.Unlock()
	names := func(ck *http.Cookie) (all []string) {
		_, out := ask(ck, "GET", "/api/torrents/downloads", nil)
		for _, x := range out["downloads"].([]any) {
			all = append(all, fmt.Sprintf("%v by %v %v", x.(map[string]any)["name"], x.(map[string]any)["by"], x.(map[string]any)["tags"]))
		}
		return all
	}
	if got := names(sara); !slices.Equal(got, []string{"Hers by <nil> <nil>"}) {
		t.Errorf("hers: %v", got)
	}
	if got := names(omar); !slices.Equal(got, []string{"His by <nil> <nil>"}) {
		t.Errorf("his: %v", got)
	}
	_, out = c.do(owner, "GET", "/api/torrents/downloads", nil)
	if b, _ := json.Marshal(out); len(out["downloads"].([]any)) != 4 || !strings.Contains(string(b), `"by":"sara"`) || !strings.Contains(string(b), `"by":"omar"`) {
		t.Errorf("the owner's list: %s", b)
	}
	for _, x := range []string{"a", "c", "d", "e"} {
		for _, m := range [][2]string{{"POST", "/pause"}, {"POST", "/resume"}, {"DELETE", "?files=1"}} {
			if code, _ := ask(sara, m[0], "/api/torrents/downloads/"+hash(x)+m[1], nil); code != 404 {
				t.Errorf("%s %s of %s: %d", m[0], m[1], x, code)
			}
		}
	}
	if code, _ := ask(sara, "DELETE", "/api/torrents/downloads/all?files=1", nil); code != 400 {
		t.Errorf("all of them: %d", code)
	}
	if calls := strings.Join(fq.calls, "\n"); strings.Contains(calls, "pause") || strings.Contains(calls, "stop") || strings.Contains(calls, "delete") {
		t.Errorf("reached qBittorrent: %s", calls)
	}
	for _, m := range [][2]string{{"POST", "/pause"}, {"POST", "/resume"}, {"DELETE", "?files=1"}} {
		if code, out := ask(sara, m[0], "/api/torrents/downloads/"+strings.ToUpper(hash("b"))+m[1], nil); code != 200 {
			t.Errorf("%s %s of hers: %d %v", m[0], m[1], code, out)
		}
	}
	if calls := strings.Join(fq.calls, "\n"); !strings.Contains(calls, "delete deleteFiles=true&hashes="+hash("b")) {
		t.Errorf("her delete: %s", calls)
	}

	// qBittorrent down, and Torrents switched off
	qs.Close()
	if code, out := ask(sara, "GET", "/api/torrents/downloads", nil); code != 502 || !strings.Contains(fmt.Sprint(out["error"]), "ask the owner") {
		t.Errorf("down: %d %v", code, out)
	}
	if err := h.setService("torrents", false); err != nil {
		t.Fatal(err)
	}
	if code, _ := ask(sara, "GET", "/api/torrents", nil); code != 403 {
		t.Errorf("off: %d", code)
	}
}

func TestPublicTracker(t *testing.T) {
	for s, want := range map[string]bool{
		"udp://tracker.example.com:1337/announce": true, "https://tracker.example.com/announce": true, "wss://t.example.com": true, "http://93.184.216.34/a": true,
		"http://192.168.1.1/": false, "http://10.0.0.1": false, "http://127.0.0.1:8080": false, "http://localhost/": false, "http://nas/": false, "http://nas.local/": false, "http://router.lan": false,
		"http://[::1]/": false, "http://[fe80::1]/": false, "http://[::ffff:192.168.1.1]/": false, "http://2130706433/": false, "http://0x7f.1/": false, "http://127.1/": false, "http://x.home.arpa./": false,
		"ftp://tracker.example.com": false, "http://u:p@tracker.example.com": false, "http://": false, "x": false, "http://tower.LOCAL/": false,
	} {
		if publicTracker(s) != want {
			t.Errorf("%s: %v", s, !want)
		}
	}
	for in, want := range map[string]string{"/downloads": "/downloads/sara", "/downloads/": "/downloads/sara", `D:\Torrents`: `D:\Torrents\sara`, `D:\`: `D:\sara`, "D:/T/": "D:/T/sara", "/": "/sara", " \n": ""} {
		if got := torrentFolder(in, "sara"); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
