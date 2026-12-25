package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const (
	fakeProwlarrKey = "prowlarr-key-0123456789abcdef"
	fakeQbitPass    = "qbit-pass-secret-42"
)

// a stand-in for Prowlarr's API: indexers, a search, and download links that carry the key
type fakeProwlarr struct {
	mu      sync.Mutex
	queries []string
	base    string
}

func (f *fakeProwlarr) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(r.URL.Path, "/1/download") {
		if r.URL.Query().Get("apikey") != fakeProwlarrKey {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Query().Get("link") {
		case "file":
			io.WriteString(w, "d8:announce30:http://tracker.example.org/anne")
		case "magnet":
			http.Redirect(w, r, "magnet:?xt=urn:btih:"+strings.Repeat("b", 40)+"&dn=Redirected", http.StatusFound)
		default:
			io.WriteString(w, "<html>not a torrent</html>")
		}
		return
	}
	if r.Header.Get("X-Api-Key") != fakeProwlarrKey {
		w.WriteHeader(401)
		return
	}
	switch r.URL.Path {
	case "/api/v1/indexer":
		io.WriteString(w, `[{"id":2,"name":"Zeta","protocol":"torrent","enable":true},{"id":1,"name":"alpha","protocol":"torrent","enable":true},{"id":3,"name":"Off","protocol":"torrent","enable":false},{"id":4,"name":"News","protocol":"usenet","enable":true}]`)
	case "/api/v1/search":
		f.queries = append(f.queries, r.URL.RawQuery)
		dl := func(link string) string { return f.base + "/1/download?apikey=" + fakeProwlarrKey + "&link=" + link }
		res := []map[string]any{
			{"guid": "g1", "title": "Ubuntu 24.04 desktop", "size": 6000000000, "seeders": 900, "leechers": 12, "indexer": "alpha", "protocol": "torrent", "publishDate": "2026-12-01T00:00:00Z", "downloadUrl": dl("file"), "infoUrl": "https://indexer.example.org/t/1", "categories": []map[string]any{{"id": 4000, "name": "PC"}}},
			{"guid": "magnet:?xt=urn:btih:" + strings.Repeat("a", 40), "title": "Debian 13 netinst", "size": 700000000, "seeders": 50, "leechers": 1, "indexer": "Zeta", "protocol": "torrent", "magnetUrl": "magnet:?xt=urn:btih:" + strings.Repeat("a", 40) + "&dn=Debian", "infoUrl": f.base + "/info?apikey=" + fakeProwlarrKey},
			{"guid": "g3", "title": "Fedora 41", "size": 2000000000, "seeders": 5, "indexer": "Zeta", "protocol": "torrent", "downloadUrl": dl("magnet")},
			{"guid": "g4", "title": "Broken", "size": 1, "indexer": "Zeta", "protocol": "torrent", "downloadUrl": dl("html")},
			{"guid": "g5", "title": "A usenet post", "size": 1, "indexer": "News", "protocol": "usenet", "downloadUrl": dl("file")},
		}
		_ = json.NewEncoder(w).Encode(res)
	default:
		w.WriteHeader(404)
	}
}

// a stand-in for qBittorrent's Web API v2 (version 4: pause and resume, not stop and start)
type fakeQbit struct {
	mu      sync.Mutex
	logins  int
	sids    map[string]bool
	added   []map[string]string // form fields, and "file" for an uploaded .torrent
	calls   []string
	torrent []map[string]any
	saves   string // its default folder
}

func (f *fakeQbit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/api/v2/auth/login" {
		_ = r.ParseForm()
		if r.Header.Get("Referer") == "" {
			w.WriteHeader(401)
			return
		}
		if r.PostForm.Get("username") != "admin" || r.PostForm.Get("password") != fakeQbitPass {
			io.WriteString(w, "Fails.")
			return
		}
		f.logins++
		sid := "s" + strings.Repeat("x", f.logins)
		f.sids[sid] = true
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: sid})
		io.WriteString(w, "Ok.")
		return
	}
	if c, err := r.Cookie("SID"); err != nil || !f.sids[c.Value] {
		w.WriteHeader(403)
		io.WriteString(w, "Forbidden")
		return
	}
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	switch r.URL.Path {
	case "/api/v2/torrents/add":
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			w.WriteHeader(400)
			return
		}
		got := map[string]string{}
		for k, v := range r.MultipartForm.Value {
			got[k] = v[0]
		}
		if fh := r.MultipartForm.File["torrents"]; len(fh) > 0 {
			fl, _ := fh[0].Open()
			b, _ := io.ReadAll(fl)
			got["file"] = string(b)
			got["filename"] = fh[0].Filename
		}
		f.added = append(f.added, got)
		io.WriteString(w, "Ok.")
	case "/api/v2/app/defaultSavePath":
		_, _ = io.WriteString(w, f.saves)
	case "/api/v2/torrents/info":
		_ = json.NewEncoder(w).Encode(f.torrent)
	case "/api/v2/torrents/pause", "/api/v2/torrents/resume", "/api/v2/torrents/delete":
		_ = r.ParseForm()
		f.calls[len(f.calls)-1] += " " + r.PostForm.Encode()
	default:
		w.WriteHeader(404)
	}
}

func TestTorrents(t *testing.T) {
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.clip = newClipboard(h)
	h.approvals = newApprovals(h)
	fp := &fakeProwlarr{}
	ps := httptest.NewServer(fp)
	defer ps.Close()
	fp.base = ps.URL
	fq := &fakeQbit{sids: map[string]bool{}, torrent: []map[string]any{{"hash": strings.Repeat("c", 40), "name": "Ubuntu", "size": 6000000000, "progress": 0.5, "dlspeed": 1000000, "state": "downloading", "eta": 3000, "num_seeds": 40, "num_leechs": 2, "added_on": 1700000000}}}
	qs := httptest.NewServer(fq)
	defer qs.Close()

	mux := http.NewServeMux()
	h.torrents.routes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	cookie := rec.Header().Get("Set-Cookie")
	var bodies []string
	do := func(method, path, body string, out any) int {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Cookie", cookie)
		r.Header.Set("X-S71", "1")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		bodies = append(bodies, w.Body.String())
		if out != nil {
			_ = json.Unmarshal(w.Body.Bytes(), out)
		}
		return w.Code
	}

	// Signed out: nothing.
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/torrents", nil))
	if w.Code != 401 {
		t.Fatalf("signed out: %d", w.Code)
	}
	// Not set up: searching says so.
	var e map[string]any
	if code := do("GET", "/api/torrents/search?q=ubuntu", "", &e); code != 409 || !strings.Contains(e["error"].(string), "Prowlarr isn't set up") {
		t.Fatalf("not set up: %d %v", code, e)
	}

	// Wrong key and wrong password are refused, with plain words, and not kept.
	if code := do("PUT", "/api/torrents/settings", `{"prowlarrUrl":"`+ps.URL+`/","prowlarrKey":"wrong-key","qbitUrl":"`+qs.URL+`","qbitUser":"admin","qbitPass":"nope"}`, &e); code != 502 {
		t.Fatalf("wrong secrets accepted: %d", code)
	}
	if msg := e["error"].(string); !strings.Contains(msg, "Prowlarr refused the API key") || !strings.Contains(msg, "qBittorrent refused the user name or password") {
		t.Fatalf("error: %q", msg)
	}
	if h.store.Get().Torrents.ProwlarrURL != "" {
		t.Fatal("kept settings that don't work")
	}
	if code := do("PUT", "/api/torrents/settings", `{"prowlarrUrl":"ftp://x"}`, nil); code != 400 {
		t.Fatalf("bad address: %d", code)
	}
	var view map[string]any
	if code := do("PUT", "/api/torrents/settings", `{"prowlarrUrl":"`+ps.URL+`/","prowlarrKey":"`+fakeProwlarrKey+`","qbitUrl":"`+qs.URL+`","qbitUser":"admin","qbitPass":"`+fakeQbitPass+`","category":"hub","savePath":"/downloads/hub"}`, &view); code != 200 {
		t.Fatalf("settings: %d %s", code, bodies[len(bodies)-1])
	}
	if view["prowlarrKeySet"] != true || view["qbitPassSet"] != true || view["prowlarrUrl"] != ps.URL {
		t.Fatalf("view: %v", view)
	}
	// Saving again without the secrets keeps them.
	if code := do("PUT", "/api/torrents/settings", `{"prowlarrUrl":"`+ps.URL+`","qbitUrl":"`+qs.URL+`","qbitUser":"admin","category":"hub","savePath":"/downloads/hub"}`, nil); code != 200 {
		t.Fatalf("settings again: %d %s", code, bodies[len(bodies)-1])
	}
	if st := h.store.Get().Torrents; st.ProwlarrKey != fakeProwlarrKey || st.QbitPass != fakeQbitPass {
		t.Fatal("secrets lost when saved again")
	}

	var ix struct{ Indexers []torrentIndexer }
	if code := do("GET", "/api/torrents/indexers", "", &ix); code != 200 || len(ix.Indexers) != 2 || ix.Indexers[0].Name != "alpha" {
		t.Fatalf("indexers: %d %+v", code, ix)
	}

	var sr struct{ Results []TorrentResult }
	if code := do("GET", "/api/torrents/search?q=linux+iso&cat=2000,abc,5000&indexer=1", "", &sr); code != 200 {
		t.Fatalf("search: %d %s", code, bodies[len(bodies)-1])
	}
	if got := fp.queries[len(fp.queries)-1]; !strings.Contains(got, "query=linux+iso") || !strings.Contains(got, "type=search") || !strings.Contains(got, "categories=2000&categories=5000") || !strings.Contains(got, "indexerIds=1") {
		t.Fatalf("query sent: %s", got)
	}
	if len(sr.Results) != 4 { // the usenet post is left out
		t.Fatalf("results: %+v", sr.Results)
	}
	byTitle := map[string]TorrentResult{}
	for _, x := range sr.Results {
		byTitle[x.Title] = x
	}
	if u := byTitle["Ubuntu 24.04 desktop"]; u.Seeders != 900 || u.Leechers != 12 || u.Size != 6000000000 || u.Indexer != "alpha" || u.Category != "PC" || u.Info != "https://indexer.example.org/t/1" || u.ID == "" {
		t.Fatalf("result: %+v", u)
	}
	if byTitle["Debian 13 netinst"].Info != "" {
		t.Fatal("an info link with the key reached the browser")
	}
	if code := do("GET", "/api/torrents/search?q=", "", nil); code != 400 {
		t.Fatalf("empty search: %d", code)
	}

	// Download: a .torrent file, a magnet from the result, a magnet from a redirect, a pasted magnet.
	for _, title := range []string{"Ubuntu 24.04 desktop", "Debian 13 netinst", "Fedora 41"} {
		if code := do("POST", "/api/torrents/add", `{"id":"`+byTitle[title].ID+`"}`, nil); code != 200 {
			t.Fatalf("add %s: %d %s", title, code, bodies[len(bodies)-1])
		}
	}
	if code := do("POST", "/api/torrents/add", `{"magnet":"magnet:?xt=urn:btih:`+strings.Repeat("d", 40)+`"}`, nil); code != 200 {
		t.Fatalf("add magnet: %d", code)
	}
	if len(fq.added) != 4 {
		t.Fatalf("added: %v", fq.added)
	}
	if a := fq.added[0]; !strings.HasPrefix(a["file"], "d8:announce") || a["filename"] != "Ubuntu 24.04 desktop.torrent" || a["category"] != "hub" || a["savepath"] != "/downloads/hub" || a["urls"] != "" {
		t.Fatalf("file add: %v", a)
	}
	if a := fq.added[1]; !strings.HasPrefix(a["urls"], "magnet:?xt=urn:btih:aaaa") || a["file"] != "" {
		t.Fatalf("magnet add: %v", a)
	}
	if a := fq.added[2]; !strings.Contains(a["urls"], "dn=Redirected") {
		t.Fatalf("redirect add: %v", a)
	}
	if a := fq.added[3]; !strings.HasPrefix(a["urls"], "magnet:?xt=urn:btih:dddd") {
		t.Fatalf("pasted add: %v", a)
	}
	if code := do("POST", "/api/torrents/add", `{"id":"`+byTitle["Broken"].ID+`"}`, &e); code != 502 || !strings.Contains(e["error"].(string), "didn't give a torrent file") {
		t.Fatalf("broken result: %d %v", code, e)
	}
	if code := do("POST", "/api/torrents/add", `{"id":"nope"}`, nil); code != 410 {
		t.Fatalf("unknown id: %d", code)
	}
	if code := do("POST", "/api/torrents/add", `{"magnet":"https://example.com/x"}`, nil); code != 400 {
		t.Fatalf("not a magnet: %d", code)
	}

	// The list, and signing in again when qBittorrent's session has ended.
	fq.mu.Lock()
	fq.sids = map[string]bool{}
	fq.mu.Unlock()
	var dl struct{ Downloads []TorrentDownload }
	if code := do("GET", "/api/torrents/downloads", "", &dl); code != 200 || len(dl.Downloads) != 1 || dl.Downloads[0].Progress != 0.5 || dl.Downloads[0].DlSpeed != 1000000 || dl.Downloads[0].State != "downloading" {
		t.Fatalf("downloads: %d %+v", code, dl)
	}
	hash := strings.Repeat("c", 40)
	if code := do("POST", "/api/torrents/downloads/"+hash+"/pause", "", nil); code != 200 {
		t.Fatalf("pause: %d %s", code, bodies[len(bodies)-1])
	}
	if code := do("POST", "/api/torrents/downloads/"+hash+"/resume", "", nil); code != 200 {
		t.Fatalf("resume: %d", code)
	}
	if code := do("DELETE", "/api/torrents/downloads/"+hash+"?files=1", "", nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if code := do("POST", "/api/torrents/downloads/not-a-hash/pause", "", nil); code != 400 {
		t.Fatalf("bad hash: %d", code)
	}
	calls := strings.Join(fq.calls, "\n")
	for _, want := range []string{"POST /api/v2/torrents/stop", "POST /api/v2/torrents/pause hashes=" + hash, "POST /api/v2/torrents/resume hashes=" + hash, "POST /api/v2/torrents/delete deleteFiles=true&hashes=" + hash} {
		if !strings.Contains(calls, want) {
			t.Fatalf("missing %q in\n%s", want, calls)
		}
	}

	// Wrong password later on: a plain message.
	_ = h.store.Update(func(st *State) error { st.Torrents.QbitPass = "changed-elsewhere"; return nil })
	if code := do("GET", "/api/torrents/downloads", "", &e); code != 502 || e["error"] != "qBittorrent refused the user name or password" {
		t.Fatalf("auth failure: %d %v", code, e)
	}
	_ = h.store.Update(func(st *State) error { st.Torrents.QbitPass = fakeQbitPass; return nil })

	// Switched off: nothing answers.
	if err := h.setService("torrents", false); err != nil {
		t.Fatal(err)
	}
	if code := do("GET", "/api/torrents", "", nil); code != 404 {
		t.Fatalf("off: %d", code)
	}

	// No answer ever carried a secret.
	for _, b := range bodies {
		if strings.Contains(b, fakeProwlarrKey) || strings.Contains(b, fakeQbitPass) {
			t.Fatalf("a secret reached the browser: %s", b)
		}
	}
}

func TestTorrentsScrub(t *testing.T) {
	h := testHub(t)
	_ = h.store.Update(func(st *State) error { st.Torrents.ProwlarrKey = fakeProwlarrKey; return nil })
	_, _, err := h.torrents.fetchTorrent(t.Context(), "http://127.0.0.1:1/1/download?apikey="+fakeProwlarrKey)
	if err == nil || strings.Contains(err.Error(), fakeProwlarrKey) {
		t.Fatalf("error: %v", err)
	}
}
