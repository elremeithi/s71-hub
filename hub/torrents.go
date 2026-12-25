package main

// Torrents: search every indexer in Prowlarr and send a result to qBittorrent, then watch the
// downloads. The hub talks to both on the browser's behalf, so the browser never sees
// Prowlarr's API key or qBittorrent's password. Prowlarr's download links carry its API key, so
// search results reach the browser only as short ids the hub looks up when one is downloaded.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TorrentsState is how the hub reaches Prowlarr and qBittorrent, in state.json.
type TorrentsState struct {
	ProwlarrURL string `json:"prowlarrUrl,omitempty"`
	ProwlarrKey string `json:"prowlarrKey,omitempty"` // Prowlarr: Settings, General, API Key
	QbitURL     string `json:"qbitUrl,omitempty"`
	QbitUser    string `json:"qbitUser,omitempty"`
	QbitPass    string `json:"qbitPass,omitempty"`
	Category    string `json:"category,omitempty"` // qBittorrent category for what the hub adds
	SavePath    string `json:"savePath,omitempty"` // empty: qBittorrent's own default
}

type Torrents struct {
	h      *Hub
	client *http.Client // each call has its own time limit

	mu      sync.Mutex // the search results
	lmu     sync.Mutex // the qBittorrent session
	sid     string     // qBittorrent's session cookie
	sidKey  string     // the settings that session belongs to
	results map[string]torrentPick
}

// torrentPick is what the hub keeps of a search result until it's downloaded.
type torrentPick struct {
	Title    string
	Magnet   string
	Download string // Prowlarr's link; it carries the API key
	At       time.Time
}

func newTorrents(h *Hub) *Torrents {
	t := &Torrents{h: h, results: map[string]torrentPick{}}
	t.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if h != nil && h.store != nil {
		st := h.store.Get().Torrents
		L.Secrets(st.ProwlarrKey, st.QbitPass)
	}
	return t
}

func (t *Torrents) Enabled() bool { return t.h.serviceOn("torrents") }

var (
	errProwlarrNotSet = errors.New("Prowlarr isn't set up yet: give its address and API key in Settings")
	errQbitNotSet     = errors.New("qBittorrent isn't set up yet: give its address, user name and password in Settings")
)

const (
	torrentSearchMax  = 500      // results shown for one search
	torrentKeepPicks  = 3000     // search results remembered for Download
	torrentFileMax    = 10 << 20 // a .torrent file
	torrentAnswerMax  = 32 << 20 // any answer from Prowlarr or qBittorrent
	torrentPickMaxAge = 6 * time.Hour
)

// scrub takes the secrets out of an error before anyone sees it: Go puts request addresses in
// its errors, and Prowlarr's download links carry the API key.
func (t *Torrents) scrub(err error) error {
	if err == nil {
		return nil
	}
	st := t.h.store.Get().Torrents
	msg := err.Error()
	for _, s := range []string{st.ProwlarrKey, st.QbitPass, url.QueryEscape(st.ProwlarrKey), url.QueryEscape(st.QbitPass)} {
		if len(s) >= 4 {
			msg = strings.ReplaceAll(msg, s, "…")
		}
	}
	return errors.New(msg)
}

// reachErr explains a failed connection in plain words.
func reachErr(name string, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
		return fmt.Errorf("%s didn't answer in time", name)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("stopped waiting for %s", name)
	}
	return fmt.Errorf("can't reach %s: %v", name, err)
}

func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

// ---------- Prowlarr

func (t *Torrents) prowlarr(ctx context.Context, path string, q url.Values, out any) error {
	st := t.h.store.Get().Torrents
	if st.ProwlarrURL == "" || st.ProwlarrKey == "" {
		return errProwlarrNotSet
	}
	ctx, cancel := withTimeout(ctx, 20*time.Second)
	defer cancel()
	u := st.ProwlarrURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Api-Key", st.ProwlarrKey)
	req.Header.Set("Accept", "application/json")
	res, err := t.client.Do(req)
	if err != nil {
		return t.scrub(reachErr("Prowlarr", err))
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, torrentAnswerMax+1))
	if err != nil {
		return t.scrub(reachErr("Prowlarr", err))
	}
	if len(b) > torrentAnswerMax {
		return errors.New("Prowlarr's answer was too large")
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return errors.New("Prowlarr refused the API key")
	case res.StatusCode == http.StatusNotFound:
		return errors.New("that address has no Prowlarr API (check the address, and the URL base if Prowlarr has one)")
	case res.StatusCode >= 300:
		var e struct{ Message string }
		if json.Unmarshal(b, &e) == nil && e.Message != "" {
			return t.scrub(fmt.Errorf("Prowlarr: %s", e.Message))
		}
		return fmt.Errorf("Prowlarr answered %d", res.StatusCode)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return errors.New("that address doesn't look like Prowlarr")
	}
	return nil
}

type torrentIndexer struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Enable   bool   `json:"enable"`
}

func (t *Torrents) indexers(ctx context.Context) ([]torrentIndexer, error) {
	var all []torrentIndexer
	if err := t.prowlarr(ctx, "/api/v1/indexer", nil, &all); err != nil {
		return nil, err
	}
	out := []torrentIndexer{}
	for _, x := range all {
		if x.Enable && x.Protocol == "torrent" {
			out = append(out, torrentIndexer{ID: x.ID, Name: x.Name, Protocol: x.Protocol, Enable: true})
		}
	}
	slices.SortFunc(out, func(a, b torrentIndexer) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// TorrentResult is one search result as the browser sees it: no links, only an id.
type TorrentResult struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Size      int64  `json:"size"`
	Seeders   int    `json:"seeders"`
	Leechers  int    `json:"leechers"`
	Indexer   string `json:"indexer"`
	Published string `json:"published,omitempty"`
	Info      string `json:"info,omitempty"` // the result's page on the indexer's site
	Category  string `json:"category,omitempty"`
}

// prowlarrResult is the part of Prowlarr's release resource the hub uses.
type prowlarrResult struct {
	GUID        string `json:"guid"`
	Title       string `json:"title"`
	Size        int64  `json:"size"`
	Seeders     *int   `json:"seeders"`
	Leechers    *int   `json:"leechers"`
	Indexer     string `json:"indexer"`
	Protocol    string `json:"protocol"`
	PublishDate string `json:"publishDate"`
	DownloadURL string `json:"downloadUrl"`
	MagnetURL   string `json:"magnetUrl"`
	InfoURL     string `json:"infoUrl"`
	Categories  []struct {
		Name string `json:"name"`
	} `json:"categories"`
}

func (t *Torrents) search(ctx context.Context, query string, cats, idx []int) ([]TorrentResult, error) {
	q := url.Values{"query": {query}, "type": {"search"}, "limit": {strconv.Itoa(torrentSearchMax)}}
	for _, c := range cats {
		q.Add("categories", strconv.Itoa(c))
	}
	for _, i := range idx {
		q.Add("indexerIds", strconv.Itoa(i))
	}
	ctx, cancel := withTimeout(ctx, 90*time.Second) // Prowlarr asks every indexer and waits for the slow ones
	defer cancel()
	var raw []prowlarrResult
	if err := t.prowlarr(ctx, "/api/v1/search", q, &raw); err != nil {
		return nil, err
	}
	key := t.h.store.Get().Torrents.ProwlarrKey
	out := []TorrentResult{}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prunePicks()
	for _, x := range raw {
		if x.Protocol != "" && x.Protocol != "torrent" {
			continue
		}
		magnet := ""
		if strings.HasPrefix(strings.ToLower(x.MagnetURL), "magnet:") {
			magnet = x.MagnetURL
		} else if strings.HasPrefix(strings.ToLower(x.GUID), "magnet:") {
			magnet = x.GUID
		}
		dl := x.DownloadURL
		if !strings.HasPrefix(dl, "http://") && !strings.HasPrefix(dl, "https://") {
			dl = ""
		}
		if magnet == "" && dl == "" {
			continue
		}
		info := x.InfoURL
		if !strings.HasPrefix(info, "https://") && !strings.HasPrefix(info, "http://") || key != "" && strings.Contains(info, key) {
			info = ""
		}
		r := TorrentResult{ID: randID(), Title: x.Title, Size: x.Size, Indexer: x.Indexer, Published: x.PublishDate, Info: info}
		if x.Seeders != nil {
			r.Seeders = *x.Seeders
		}
		if x.Leechers != nil {
			r.Leechers = *x.Leechers
		}
		if len(x.Categories) > 0 {
			r.Category = x.Categories[0].Name
		}
		t.results[r.ID] = torrentPick{Title: x.Title, Magnet: magnet, Download: dl, At: time.Now()}
		out = append(out, r)
		if len(out) >= torrentSearchMax {
			break
		}
	}
	// the oldest go first when there are too many
	for len(t.results) > torrentKeepPicks {
		var oldest string
		var at time.Time
		for k, v := range t.results {
			if oldest == "" || v.At.Before(at) {
				oldest, at = k, v.At
			}
		}
		delete(t.results, oldest)
	}
	return out, nil
}

func (t *Torrents) prunePicks() {
	for k, v := range t.results {
		if time.Since(v.At) > torrentPickMaxAge {
			delete(t.results, k)
		}
	}
}

func randID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// fetchTorrent gets what a Prowlarr download link points to: a .torrent file, or (as many
// indexers do) a redirect to a magnet link.
func (t *Torrents) fetchTorrent(ctx context.Context, link string) (magnet string, file []byte, err error) {
	ctx, cancel := withTimeout(ctx, 45*time.Second)
	defer cancel()
	for hop := 0; hop < 5; hop++ {
		req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
		if err != nil {
			return "", nil, t.scrub(err)
		}
		res, err := t.client.Do(req)
		if err != nil {
			return "", nil, t.scrub(reachErr("the indexer", err))
		}
		b, rerr := io.ReadAll(io.LimitReader(res.Body, torrentFileMax+1))
		res.Body.Close()
		if res.StatusCode >= 300 && res.StatusCode < 400 {
			loc := res.Header.Get("Location")
			if strings.HasPrefix(strings.ToLower(loc), "magnet:") {
				return loc, nil, nil
			}
			next, perr := res.Request.URL.Parse(loc)
			if loc == "" || perr != nil || (next.Scheme != "http" && next.Scheme != "https") {
				return "", nil, errors.New("the indexer sent the download somewhere the hub can't follow")
			}
			link = next.String()
			continue
		}
		if rerr != nil {
			return "", nil, t.scrub(reachErr("the indexer", rerr))
		}
		if res.StatusCode >= 300 {
			return "", nil, fmt.Errorf("the indexer didn't give the torrent (answered %d); try another result", res.StatusCode)
		}
		if len(b) > torrentFileMax {
			return "", nil, errors.New("that torrent file is too large")
		}
		if s := strings.TrimSpace(string(b)); strings.HasPrefix(strings.ToLower(s), "magnet:") {
			return s, nil, nil
		}
		if len(b) == 0 || b[0] != 'd' { // a .torrent file is a bencoded dictionary
			return "", nil, errors.New("the indexer didn't give a torrent file; try another result")
		}
		return "", b, nil
	}
	return "", nil, errors.New("the indexer redirected too many times")
}

// ---------- qBittorrent

// qbitLogin signs in to qBittorrent's Web API and keeps its session cookie.
func (t *Torrents) qbitLogin(ctx context.Context, st TorrentsState, fresh bool) (string, error) {
	t.lmu.Lock()
	defer t.lmu.Unlock()
	key := st.QbitURL + "\x00" + st.QbitUser + "\x00" + st.QbitPass
	if !fresh && t.sidKey == key {
		return t.sid, nil
	}
	form := url.Values{"username": {st.QbitUser}, "password": {st.QbitPass}}
	req, err := http.NewRequestWithContext(ctx, "POST", st.QbitURL+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", st.QbitURL) // qBittorrent checks it against its own address
	req.Header.Set("Origin", st.QbitURL)
	res, err := t.client.Do(req)
	if err != nil {
		return "", t.scrub(reachErr("qBittorrent", err))
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	body := strings.TrimSpace(string(b))
	switch {
	case res.StatusCode == http.StatusForbidden:
		return "", errors.New("qBittorrent has blocked the hub's address after too many failed sign-ins; wait, or restart qBittorrent")
	case res.StatusCode == http.StatusNotFound:
		return "", errors.New("that address has no qBittorrent Web API (turn on Tools, Options, Web UI in qBittorrent)")
	case res.StatusCode >= 300:
		return "", fmt.Errorf("qBittorrent answered %d to the sign-in", res.StatusCode)
	case body == "Fails.":
		return "", errors.New("qBittorrent refused the user name or password")
	case body != "Ok.":
		return "", errors.New("that address doesn't look like qBittorrent")
	}
	sid := ""
	for _, c := range res.Cookies() {
		if c.Name == "SID" || strings.HasSuffix(c.Name, "_SID") {
			sid = c.Name + "=" + c.Value
		}
	}
	t.sid, t.sidKey = sid, key // no cookie: qBittorrent lets the hub in without signing in
	return sid, nil
}

// qbit sends one request to qBittorrent's Web API, signing in again when the session has ended.
func (t *Torrents) qbit(ctx context.Context, method, path string, body io.Reader, ctype string, out any) error {
	st := t.h.store.Get().Torrents
	if st.QbitURL == "" {
		return errQbitNotSet
	}
	ctx, cancel := withTimeout(ctx, 20*time.Second)
	defer cancel()
	var payload []byte
	if body != nil {
		var err error
		if payload, err = io.ReadAll(body); err != nil {
			return err
		}
	}
	for try := 0; try < 2; try++ {
		sid, err := t.qbitLogin(ctx, st, try > 0)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, method, st.QbitURL+"/api/v2"+path, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		req.Header.Set("Referer", st.QbitURL)
		req.Header.Set("Origin", st.QbitURL)
		if sid != "" {
			req.Header.Set("Cookie", sid)
		}
		res, err := t.client.Do(req)
		if err != nil {
			return t.scrub(reachErr("qBittorrent", err))
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, torrentAnswerMax+1))
		res.Body.Close()
		if err != nil {
			return t.scrub(reachErr("qBittorrent", err))
		}
		if res.StatusCode == http.StatusForbidden && try == 0 {
			continue // the session ended
		}
		switch {
		case res.StatusCode == http.StatusForbidden:
			return errors.New("qBittorrent refused the user name or password")
		case res.StatusCode == http.StatusNotFound:
			return errQbitNoTorrent
		case res.StatusCode == http.StatusUnsupportedMediaType:
			return errors.New("qBittorrent couldn't read that torrent")
		case res.StatusCode >= 300:
			if msg := strings.TrimSpace(string(b)); msg != "" && len(msg) < 200 {
				return t.scrub(fmt.Errorf("qBittorrent: %s", msg))
			}
			return fmt.Errorf("qBittorrent answered %d", res.StatusCode)
		case len(b) > torrentAnswerMax:
			return errors.New("qBittorrent's answer was too large")
		}
		if s, ok := out.(*string); ok {
			*s = string(b)
			return nil
		}
		if out != nil {
			if err := json.Unmarshal(b, out); err != nil {
				return errors.New("qBittorrent's answer wasn't understood")
			}
		}
		return nil
	}
	return errors.New("qBittorrent refused the user name or password")
}

var errQbitNoTorrent = errors.New("qBittorrent has no such torrent or call")

func (t *Torrents) qbitForm(ctx context.Context, path string, form url.Values) error {
	return t.qbit(ctx, "POST", path, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", nil)
}

var (
	errPickGone    = errors.New("that result is too old: search again")
	errNoMagnet    = errors.New("paste a magnet link (it starts with magnet:?)")
	errQbitRefused = errors.New("qBittorrent didn't take it (it may be in the list already)")
)

// torrentFor is who a download is for when it isn't the owner: the tag it gets in qBittorrent, and
// the folder of their own it's saved in. With that, deleting someone's download with its files can
// never take a file of anybody else's that has the same name.
type torrentFor struct{ Tag, Folder string }

// addPick sends a search result (by its id) or a magnet link to qBittorrent.
func (t *Torrents) addPick(ctx context.Context, id, magnet string, who torrentFor) (title string, err error) {
	var pick torrentPick
	switch magnet = strings.TrimSpace(magnet); {
	case id != "":
		t.mu.Lock()
		p, ok := t.results[id]
		t.mu.Unlock()
		if !ok {
			return "", errPickGone
		}
		pick = p
	case strings.HasPrefix(strings.ToLower(magnet), "magnet:?"):
		pick = torrentPick{Magnet: magnet, Title: "a magnet link"}
	default:
		return "", errNoMagnet
	}
	if t.h.store.Get().Torrents.QbitURL == "" {
		return "", errQbitNotSet
	}
	link, file := pick.Magnet, []byte(nil)
	if link == "" {
		if link, file, err = t.fetchTorrent(ctx, pick.Download); err != nil {
			return "", err
		}
	}
	return pick.Title, t.add(ctx, link, file, pick.Title, who)
}

func (t *Torrents) remove(ctx context.Context, hash string, files bool, by string) error {
	if err := t.qbitForm(ctx, "/torrents/delete", url.Values{"hashes": {strings.ToLower(hash)}, "deleteFiles": {strconv.FormatBool(files)}}); err != nil {
		return err
	}
	L.Infof("torrents", "%s removed a torrent from qBittorrent%s", by, map[bool]string{true: ", with its files", false: ""}[files])
	return nil
}

// add sends a magnet link or a .torrent file to qBittorrent.
func (t *Torrents) add(ctx context.Context, magnet string, file []byte, name string, who torrentFor) error {
	st := t.h.store.Get().Torrents
	if who.Folder != "" {
		if st.SavePath == "" {
			if err := t.qbit(ctx, "GET", "/app/defaultSavePath", nil, "", &st.SavePath); err != nil {
				return err
			}
		}
		if st.SavePath = torrentFolder(st.SavePath, who.Folder); st.SavePath == "" {
			return errors.New("qBittorrent didn't say where it saves downloads")
		}
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if file != nil {
		fw, _ := mw.CreateFormFile("torrents", torrentFileName(name))
		_, _ = fw.Write(file)
	} else {
		_ = mw.WriteField("urls", magnet)
	}
	if st.Category != "" {
		_ = mw.WriteField("category", st.Category)
	}
	if st.SavePath != "" {
		_ = mw.WriteField("savepath", st.SavePath)
	}
	if who.Tag != "" {
		_ = mw.WriteField("tags", who.Tag)
		_ = mw.WriteField("autoTMM", "false") // or a category's own folder would win over theirs
		_ = mw.WriteField("useDownloadPath", "false")
	}
	_ = mw.Close()
	var answer string
	if err := t.qbit(ctx, "POST", "/torrents/add", &buf, mw.FormDataContentType(), &answer); err != nil {
		return err
	}
	if strings.TrimSpace(answer) == "Fails." {
		return errQbitRefused
	}
	return nil
}

// torrentFolder is a folder inside where qBittorrent saves, which can be a Windows path.
func torrentFolder(in, name string) string {
	in = strings.TrimSpace(in)
	sep := "/"
	if !strings.Contains(in, "/") && strings.Contains(in, `\`) {
		sep = `\`
	}
	if in == "" {
		return ""
	}
	return strings.TrimRight(in, sep) + sep + name
}

func torrentFileName(name string) string {
	name = regexp.MustCompile(`[^\w .()\[\]-]+`).ReplaceAllString(name, "_")
	if len(name) > 120 {
		name = name[:120]
	}
	if name == "" {
		name = "download"
	}
	return name + ".torrent"
}

// TorrentDownload is one torrent in qBittorrent, as the page shows it.
type TorrentDownload struct {
	Hash     string  `json:"hash"`
	Name     string  `json:"name"`
	Size     int64   `json:"size"`
	Progress float64 `json:"progress"`
	DlSpeed  int64   `json:"dlspeed"`
	UpSpeed  int64   `json:"upspeed"`
	State    string  `json:"state"`
	ETA      int64   `json:"eta"`
	Seeds    int     `json:"num_seeds"`
	Peers    int     `json:"num_leechs"`
	Category string  `json:"category"`
	Tags     string  `json:"tags,omitempty"`
	By       string  `json:"by,omitempty"` // who added it, when it wasn't the owner (people_shared.go)
	Added    int64   `json:"added_on"`
	Ratio    float64 `json:"ratio"`
}

func (t *Torrents) list(ctx context.Context) ([]TorrentDownload, error) {
	var out []TorrentDownload
	if err := t.qbit(ctx, "GET", "/torrents/info?sort=added_on&reverse=true", nil, "", &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []TorrentDownload{}
	}
	for i := range out {
		out[i].By = torrentTagUser(out[i].Tags)
	}
	return out, nil
}

// pause stops or starts torrents. qBittorrent 5 renamed pause and resume to stop and start.
func (t *Torrents) pause(ctx context.Context, hash string, stop bool) error {
	neu, old := "/torrents/start", "/torrents/resume"
	if stop {
		neu, old = "/torrents/stop", "/torrents/pause"
	}
	err := t.qbitForm(ctx, neu, url.Values{"hashes": {hash}})
	if errors.Is(err, errQbitNoTorrent) {
		err = t.qbitForm(ctx, old, url.Values{"hashes": {hash}})
	}
	return err
}

var torrentHashRe = regexp.MustCompile(`^[0-9a-fA-F]{40}$|^[0-9a-fA-F]{64}$`)

// cleanServiceURL checks an address typed in Settings: http or https, no trailing slash.
func cleanServiceURL(name, s string) (string, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("give %s's web address, e.g. http://192.168.1.10:%s", name, map[string]string{"Prowlarr": "9696", "qBittorrent": "8080"}[name])
	}
	return s, nil
}

// ---------- routes

func (t *Torrents) routes(mux *http.ServeMux) {
	h := t.h
	on := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !t.Enabled() {
				jsonErr(w, 404, errors.New("Torrents is switched off in Settings, Services"))
				return
			}
			fn(w, r, s)
		})
	}
	fail := func(w http.ResponseWriter, err error) {
		code := http.StatusBadGateway
		switch {
		case errors.Is(err, errProwlarrNotSet), errors.Is(err, errQbitNotSet):
			code = http.StatusConflict
		case errors.Is(err, errQbitNoTorrent):
			code, err = 404, errors.New("qBittorrent doesn't have that torrent")
		}
		jsonErr(w, code, t.scrub(err))
	}
	// The settings, without the secrets: only whether they're saved.
	view := func() map[string]any {
		st := h.store.Get().Torrents
		return map[string]any{
			"prowlarrUrl": st.ProwlarrURL, "prowlarrKeySet": st.ProwlarrKey != "",
			"qbitUrl": st.QbitURL, "qbitUser": st.QbitUser, "qbitPassSet": st.QbitPass != "",
			"category": st.Category, "savePath": st.SavePath,
			"prowlarr": st.ProwlarrURL != "" && st.ProwlarrKey != "", "qbit": st.QbitURL != "",
		}
	}
	mux.HandleFunc("GET /api/torrents", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, view())
	}))
	mux.HandleFunc("PUT /api/torrents/settings", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in TorrentsState
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		var err error
		if in.ProwlarrURL, err = cleanServiceURL("Prowlarr", in.ProwlarrURL); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if in.QbitURL, err = cleanServiceURL("qBittorrent", in.QbitURL); err != nil {
			jsonErr(w, 400, err)
			return
		}
		old := h.store.Get().Torrents
		in.ProwlarrKey = strings.TrimSpace(in.ProwlarrKey)
		if in.ProwlarrKey == "" && in.ProwlarrURL != "" {
			in.ProwlarrKey = old.ProwlarrKey
		}
		if in.QbitPass == "" && in.QbitURL != "" {
			in.QbitPass = old.QbitPass
		}
		in.QbitUser = strings.TrimSpace(in.QbitUser)
		in.Category = strings.TrimSpace(in.Category)
		in.SavePath = strings.TrimSpace(in.SavePath)
		if in.ProwlarrURL != "" && in.ProwlarrKey == "" {
			jsonErr(w, 400, errors.New("give Prowlarr's API key (Prowlarr: Settings, General)"))
			return
		}
		if len(in.Category) > 100 || len(in.SavePath) > 1000 || strings.ContainsAny(in.Category+in.SavePath, "\x00\r\n") {
			jsonErr(w, 400, errors.New("that category or folder isn't valid"))
			return
		}
		L.Secrets(in.ProwlarrKey, in.QbitPass)
		_ = h.store.Update(func(st *State) error { st.Torrents = in; return nil })
		// Check both answer before keeping the settings.
		var problems []string
		if in.ProwlarrURL != "" {
			if _, err := t.indexers(r.Context()); err != nil {
				problems = append(problems, t.scrub(err).Error())
			}
		}
		if in.QbitURL != "" {
			if _, err := t.qbitLogin(r.Context(), in, true); err != nil {
				problems = append(problems, t.scrub(err).Error())
			}
		}
		if len(problems) > 0 {
			_ = h.store.Update(func(st *State) error { st.Torrents = old; return nil })
			L.Warnf("torrents", "connecting failed: %s", strings.Join(problems, "; "))
			jsonErr(w, http.StatusBadGateway, errors.New(strings.Join(problems, ". ")))
			return
		}
		L.Infof("torrents", "%s saved the Torrents settings (Prowlarr %s, qBittorrent %s)", who(s), in.ProwlarrURL, in.QbitURL)
		writeJSON(w, 200, view())
	}))
	mux.HandleFunc("GET /api/torrents/indexers", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		list, err := t.indexers(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"indexers": list})
	}))
	mux.HandleFunc("GET /api/torrents/search", on(func(w http.ResponseWriter, r *http.Request, s *Session) { t.apiSearch(w, r, fail) }))
	// Download a search result (by its id), or a magnet link typed in.
	mux.HandleFunc("POST /api/torrents/add", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			ID     string `json:"id"`
			Magnet string `json:"magnet"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		title, err := t.addPick(r.Context(), in.ID, in.Magnet, torrentFor{})
		switch {
		case errors.Is(err, errPickGone):
			jsonErr(w, http.StatusGone, err)
			return
		case errors.Is(err, errNoMagnet):
			jsonErr(w, 400, err)
			return
		case err != nil:
			fail(w, err)
			return
		}
		L.Infof("torrents", "%s sent %q to qBittorrent", who(s), title)
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("GET /api/torrents/downloads", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		list, err := t.list(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"downloads": list})
	}))
	mux.HandleFunc("POST /api/torrents/downloads/{hash}/{action}", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		hash, action := r.PathValue("hash"), r.PathValue("action")
		if !torrentHashRe.MatchString(hash) || (action != "pause" && action != "resume") {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := t.pause(r.Context(), strings.ToLower(hash), action == "pause"); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("DELETE /api/torrents/downloads/{hash}", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		hash := r.PathValue("hash")
		if !torrentHashRe.MatchString(hash) {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := t.remove(r.Context(), hash, r.URL.Query().Get("files") == "1", who(s)); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}

func (t *Torrents) apiSearch(w http.ResponseWriter, r *http.Request, fail func(http.ResponseWriter, error)) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" || len(q) > 300 {
		jsonErr(w, 400, errors.New("type what to search for"))
		return
	}
	nums := func(key string) []int {
		var out []int
		for _, v := range strings.Split(r.URL.Query().Get(key), ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 && len(out) < 50 {
				out = append(out, n)
			}
		}
		return out
	}
	started := time.Now()
	res, err := t.search(r.Context(), q, nums("cat"), nums("indexer"))
	if err != nil {
		fail(w, err)
		return
	}
	L.Debugf("torrents", "search %q: %d results in %s", q, len(res), time.Since(started).Round(time.Millisecond))
	writeJSON(w, 200, map[string]any{"results": res})
}
