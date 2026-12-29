package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ArrDeck: a web client for Radarr, Sonarr, Prowlarr, Bazarr and Mangarr. Connections (address, API key, optional
// basic auth) are kept on the hub; the browser calls /api/arrdeck/<server>/<service>/<path> and the
// hub adds the key, so API keys never reach the browser.

type ArrConn struct {
	URL        string `json:"url"`
	Key        string `json:"key,omitempty"`
	User       string `json:"user,omitempty"`
	Pass       string `json:"pass,omitempty"`
	SelfSigned bool   `json:"selfSigned,omitempty"`
	// Flavor tells the two apps called Mangarr apart: "asion" (github.com/Asion001/mangarr, the
	// default) or "kiran" (github.com/KiranTheRam/mangarr). Their APIs differ.
	Flavor string `json:"flavor,omitempty"`
}

type ArrServer struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Radarr   *ArrConn `json:"radarr,omitempty"`
	Sonarr   *ArrConn `json:"sonarr,omitempty"`
	Bazarr   *ArrConn `json:"bazarr,omitempty"`
	Prowlarr *ArrConn `json:"prowlarr,omitempty"`
	Mangarr  *ArrConn `json:"mangarr,omitempty"`
	// MangaHarbor: a manga downloader with no login or API key; only its address is used.
	MangaHarbor *ArrConn `json:"mangaharbor,omitempty"`
}

type ArrDeck struct {
	path string
	mu   sync.Mutex
	srv  []ArrServer
	mod  time.Time // the file's time when read; the hub (Move in) and the ArrDeck app both write it
	uid  int       // owner of the file when the hub (root) writes it, so the app can read it
	gid  int
}

var arrServices = []string{"radarr", "sonarr", "prowlarr", "bazarr", "mangarr", "mangaharbor"}

// Bazarr uses unversioned endpoints, including installations under a URL base.
func arrStatusURL(base, svc, path string) string {
	if svc == "bazarr" {
		return base + "/api" + path
	}
	return base + "/api/" + apiVersion(svc) + path
}

// apiVersion is the API path each service uses.
func apiVersion(svc string) string {
	if svc == "prowlarr" || svc == "mangarr" {
		return "v1"
	}
	return "v3"
}

func newArrDeck(h *Hub) *ArrDeck {
	a := &ArrDeck{path: filepath.Join(h.cfg.ConfigDir, "arrdeck", "servers.json"), uid: h.cfg.PUID, gid: h.cfg.PGID}
	a.load()
	return a
}

func newArrDeckAt(path string) *ArrDeck {
	a := &ArrDeck{path: path}
	a.load()
	return a
}

// fresh reads the servers again when the other process changed the file.
func (a *ArrDeck) fresh() {
	fi, err := os.Stat(a.path)
	if err != nil {
		return
	}
	a.mu.Lock()
	same := fi.ModTime().Equal(a.mod)
	a.mu.Unlock()
	if !same {
		a.load()
	}
}

func (a *ArrDeck) load() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.srv = nil
	if b, err := os.ReadFile(a.path); err == nil {
		_ = json.Unmarshal(b, &a.srv)
	}
	if fi, err := os.Stat(a.path); err == nil {
		a.mod = fi.ModTime()
	}
	// first start: seed from the container settings
	if len(a.srv) == 0 {
		s := ArrServer{ID: randHex(4), Name: "Home"}
		for _, svc := range arrServices {
			u, k := env(strings.ToUpper(svc)+"_URL", ""), env(strings.ToUpper(svc)+"_API_KEY", "")
			if u != "" && (k != "" || svc == "mangaharbor") {
				c := &ArrConn{URL: normURL(u), Key: k}
				if svc == "mangarr" {
					c.Flavor = strings.ToLower(env("MANGARR_FLAVOR", "asion"))
				}
				s.set(svc, c)
			}
		}
		if s.Radarr != nil || s.Sonarr != nil || s.Prowlarr != nil || s.Bazarr != nil || s.Mangarr != nil || s.MangaHarbor != nil {
			a.srv = []ArrServer{s}
			_ = a.saveLocked()
		}
	}
}

func (a *ArrDeck) saveLocked() error {
	_ = os.MkdirAll(filepath.Dir(a.path), 0o700)
	err := writeFileAtomic(a.path, mustJSON(a.srv), 0o600)
	if err == nil && os.Geteuid() == 0 && a.uid > 0 {
		_ = os.Lchown(a.path, a.uid, a.gid)
		_ = os.Lchown(filepath.Dir(a.path), a.uid, a.gid)
	}
	if fi, e := os.Stat(a.path); e == nil {
		a.mod = fi.ModTime()
	}
	return err
}

func (s *ArrServer) get(svc string) *ArrConn {
	switch svc {
	case "radarr":
		return s.Radarr
	case "sonarr":
		return s.Sonarr
	case "bazarr":
		return s.Bazarr
	case "prowlarr":
		return s.Prowlarr
	case "mangarr":
		return s.Mangarr
	case "mangaharbor":
		return s.MangaHarbor
	}
	return nil
}

func (s *ArrServer) set(svc string, c *ArrConn) {
	switch svc {
	case "radarr":
		s.Radarr = c
	case "sonarr":
		s.Sonarr = c
	case "bazarr":
		s.Bazarr = c
	case "prowlarr":
		s.Prowlarr = c
	case "mangarr":
		s.Mangarr = c
	case "mangaharbor":
		s.MangaHarbor = c
	}
}

var reScheme = regexp.MustCompile(`(?i)^(https?)[:/]+`)

func normURL(u string) string {
	// drop spaces and invisible characters (zero-width spaces, byte order marks...) that come
	// along when an address is copied from a web page or a chat, so it never fails unseen
	u = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, u)
	// typos in the scheme: https:://, https:/, https///, HTTPS://
	if m := reScheme.FindStringSubmatch(u); m != nil {
		u = strings.ToLower(m[1]) + "://" + u[len(m[0]):]
	}
	if u != "" && !strings.Contains(u, "://") {
		u = "http://" + u
	}
	return strings.TrimRight(u, "/")
}

// routes are served by the ArrDeck app (arrdeck_app.go); wrap checks the request came from the
// hub for a signed-in user.
func (a *ArrDeck) routes(mux *http.ServeMux, wrap func(func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc) {
	fresh := func(fn func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc {
		return wrap(func(w http.ResponseWriter, r *http.Request, s *Session) { a.fresh(); fn(w, r, s) })
	}
	mux.HandleFunc("GET /api/arrdeck/servers", fresh(a.apiList))
	// files copied into the hub's backups folder (e.g. an nzb360 backup), to import without uploading
	mux.HandleFunc("GET /api/arrdeck/backup-files", wrap(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		dir := env("HUB_BACKUP_DIR", "/backups")
		files := otherBackupFiles(dir)
		writeJSON(w, 200, map[string]any{"files": files, "dir": env("HUB_BACKUP_HOST", dir)})
	}))
	mux.HandleFunc("GET /api/arrdeck/backup-files/file", wrap(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		serveFileFrom(w, r, env("HUB_BACKUP_DIR", "/backups"), r.URL.Query().Get("path"), otherBackupMax, isOtherBackup)
	}))
	mux.HandleFunc("PUT /api/arrdeck/servers", fresh(a.apiSave))
	mux.HandleFunc("POST /api/arrdeck/test", fresh(a.apiTest))
	mux.HandleFunc("/api/arrdeck/s/{sid}/{svc}/{rest...}", fresh(a.apiProxy))
}

// public view: keys are replaced by their last 4 characters
func (a *ArrDeck) public() []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []map[string]any{}
	for _, s := range a.srv {
		m := map[string]any{"id": s.ID, "name": s.Name}
		for _, svc := range arrServices {
			if c := s.get(svc); c != nil {
				hint := ""
				if len(c.Key) > 4 {
					hint = c.Key[len(c.Key)-4:]
				}
				m[svc] = map[string]any{"url": c.URL, "keyHint": hint, "user": c.User, "passSet": c.Pass != "", "selfSigned": c.SelfSigned, "flavor": c.Flavor}
			}
		}
		out = append(out, m)
	}
	return out
}

func (a *ArrDeck) apiList(w http.ResponseWriter, r *http.Request, _ *Session) {
	writeJSON(w, 200, map[string]any{"servers": a.public()})
}

// apiSave replaces the server list. A connection sent without a key (or password) keeps the
// stored one, so the browser never needs to know it.
func (a *ArrDeck) apiSave(w http.ResponseWriter, r *http.Request, _ *Session) {
	var in []ArrServer
	if readJSON(r, &in) != nil {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	a.mu.Lock()
	old := map[string]ArrServer{}
	for _, s := range a.srv {
		old[s.ID] = s
	}
	seen := make(map[string]bool)
	var out []ArrServer
	for _, s := range in {
		if s.ID == "" {
			s.ID = randHex(4)
		}
		if seen[s.ID] || strings.ContainsAny(s.ID, "/?#") || s.ID == "." || s.ID == ".." {
			a.mu.Unlock()
			jsonErr(w, 400, errors.New("invalid or duplicate server ID"))
			return
		}
		seen[s.ID] = true
		if strings.TrimSpace(s.Name) == "" {
			s.Name = "Server"
		}
		o, had := old[s.ID]
		for _, svc := range arrServices {
			c := s.get(svc)
			if c == nil || strings.TrimSpace(c.URL) == "" {
				s.set(svc, nil)
				continue
			}
			c.URL = normURL(c.URL)
			if svc != "mangarr" || (c.Flavor != "asion" && c.Flavor != "kiran") {
				c.Flavor = ""
			}
			if had {
				if oc := o.get(svc); oc != nil {
					if oc.URL != c.URL {
						if (oc.Key != "" && c.Key == "") || (oc.Pass != "" && c.User == oc.User && c.Pass == "") {
							a.mu.Unlock()
							jsonErr(w, 400, errors.New("Re-enter credentials for "+svc+" after changing its address"))
							return
						}
						continue
					}
					if c.Key == "" {
						c.Key = oc.Key
					}
					if c.Pass == "" && c.User == oc.User {
						c.Pass = oc.Pass
					}
				}
			}
		}
		out = append(out, s)
	}
	before := a.srv
	a.srv = out
	err := a.saveLocked()
	if err != nil {
		a.srv = before
	}
	a.mu.Unlock()
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"servers": a.public()})
}

func (a *ArrDeck) find(sid, svc string) (*ArrConn, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.srv {
		if s.ID == sid {
			if c := s.get(svc); c != nil {
				cp := *c
				return &cp, nil
			}
			return nil, errors.New(svc + " is not set up for this server")
		}
	}
	return nil, errors.New("unknown server")
}

func client(selfSigned bool, timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if selfSigned {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &http.Client{Transport: tr, Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
			return http.ErrUseLastResponse
		}
		return nil
	}}
}

// apiTest checks a connection (stored or given) by asking for system/status.
func (a *ArrDeck) apiTest(w http.ResponseWriter, r *http.Request, _ *Session) {
	var in struct {
		Server string
		Svc    string
		Conn   ArrConn
	}
	if readJSON(r, &in) != nil || !slices.Contains(arrServices, in.Svc) {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	c := in.Conn
	c.URL = normURL(c.URL)
	if stored, err := a.find(in.Server, in.Svc); err == nil && stored.URL == c.URL {
		if c.Key == "" {
			c.Key = stored.Key
		}
		if c.Pass == "" && c.User == stored.User {
			c.Pass = stored.Pass
		}
	}
	if in.Svc == "mangaharbor" {
		writeJSON(w, 200, testMangaHarbor(c))
		return
	}
	req, err := http.NewRequest("GET", arrStatusURL(c.URL, in.Svc, "/system/status"), nil)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "bad address"})
		return
	}
	req.Header.Set("X-Api-Key", c.Key)
	if c.User != "" {
		req.SetBasicAuth(c.User, c.Pass)
	}
	res, err := client(c.SelfSigned, 12*time.Second).Do(req)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": cleanNetErr(err)})
		return
	}
	defer res.Body.Close()
	var st struct {
		AppName, Version string
		Data             struct {
			BazarrVersion string `json:"bazarr_version"`
		}
		GoVersion   string `json:"goVersion"`
		SeriesCount *int   `json:"series_count"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&st)
	flavor := ""
	if in.Svc == "mangarr" {
		switch {
		case st.GoVersion != "":
			flavor = "asion"
		case st.SeriesCount != nil:
			flavor = "kiran"
		}
	}
	if res.StatusCode != 200 {
		msg := res.Status
		if res.StatusCode == 401 {
			msg = "wrong API key"
		}
		writeJSON(w, 200, map[string]any{"ok": false, "error": msg})
		return
	}
	if in.Svc == "bazarr" {
		st.AppName = "Bazarr"
		st.Version = st.Data.BazarrVersion
	}
	if st.AppName == "" && in.Svc == "mangarr" {
		st.AppName = "Mangarr" // its status has no app name
	}
	if st.Version == "" {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "that address answered, but not as " + in.Svc})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "app": st.AppName, "version": st.Version, "flavor": flavor})
}

// testMangaHarbor checks a MangaHarbor address: it has no status page, so it asks for its sources.
func testMangaHarbor(c ArrConn) map[string]any {
	req, err := http.NewRequest("GET", c.URL+"/api/sources", nil)
	if err != nil {
		return map[string]any{"ok": false, "error": "bad address"}
	}
	if c.User != "" {
		req.SetBasicAuth(c.User, c.Pass)
	}
	res, err := client(c.SelfSigned, 12*time.Second).Do(req)
	if err != nil {
		return map[string]any{"ok": false, "error": cleanNetErr(err)}
	}
	defer res.Body.Close()
	var st struct {
		Sources []struct{ ID, Name string }
	}
	if res.StatusCode != 200 {
		return map[string]any{"ok": false, "error": res.Status}
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&st) != nil || len(st.Sources) == 0 {
		return map[string]any{"ok": false, "error": "that address answered, but not as MangaHarbor"}
	}
	return map[string]any{"ok": true, "app": "MangaHarbor", "version": strconv.Itoa(len(st.Sources)) + " sources"}
}

func cleanNetErr(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "certificate"):
		return "certificate not trusted (turn on \"allow self-signed\")"
	case strings.Contains(s, "connection refused"):
		return "connection refused"
	case strings.Contains(s, "no such host"):
		return "address not found"
	case strings.Contains(s, "Timeout") || strings.Contains(s, "timeout"):
		return "no answer (timed out)"
	}
	return s
}

func (a *ArrDeck) apiProxy(w http.ResponseWriter, r *http.Request, _ *Session) {
	svc := r.PathValue("svc")
	if !slices.Contains(arrServices, svc) {
		http.NotFound(w, r)
		return
	}
	c, err := a.find(r.PathValue("sid"), svc)
	if err != nil {
		jsonErr(w, 404, err)
		return
	}
	rest := r.PathValue("rest")
	if !strings.HasPrefix(rest, "api/") && !strings.HasPrefix(rest, "MediaCover/") {
		jsonErr(w, 400, errors.New("only API and poster requests are passed on"))
		return
	}
	target := c.URL + "/" + (&url.URL{Path: rest}).EscapedPath()
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	req.ContentLength = r.ContentLength // some apps (Python servers) don't read chunked bodies
	if c.Key != "" {
		req.Header.Set("X-Api-Key", c.Key)
	}
	cover := isCoverPath(rest) || (svc == "mangaharbor" && (rest == "api/cover" || rest == "api/read/page"))
	if cover {
		req.Header.Set("Accept", "image/*")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if c.User != "" {
		req.SetBasicAuth(c.User, c.Pass)
	}
	res, err := client(c.SelfSigned, 200*time.Second).Do(req)
	if err != nil {
		jsonErr(w, 502, errors.New(svc+": "+cleanNetErr(err)))
		return
	}
	defer res.Body.Close()
	for _, k := range []string{"Content-Type", "Content-Length", "Last-Modified", "ETag"} {
		if v := res.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	if strings.HasPrefix(rest, "MediaCover/") || cover {
		w.Header().Set("Cache-Control", "private, max-age=86400")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

// isCoverPath is Mangarr's series cover (api/v1/series/<id>/cover), served by Mangarr itself.
func isCoverPath(rest string) bool {
	p := strings.Split(rest, "/")
	return len(p) == 5 && p[0] == "api" && p[2] == "series" && p[4] == "cover"
}
