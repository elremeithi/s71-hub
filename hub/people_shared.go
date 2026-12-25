package main

// Services of the owner's that can be opened to other people: ArrDeck's movies and shows, and
// Torrents. Nothing of a person's request is passed on as it came. What they may ask for is listed
// here, what they send is put together again from the few things they can choose, and of the
// answers they get only what the page shows: no addresses, keys, paths or settings.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ---------- ArrDeck: movies and shows ----------

// arrKeep are the parts of an answer that are kept: nil for one that's kept as it is, when it's a
// plain value or a list of them.
type arrKeep map[string]arrKeep

func keepOnly(names string) arrKeep {
	k := arrKeep{}
	for _, n := range strings.Fields(names) {
		k[n] = nil
	}
	return k
}

func (k arrKeep) and(name string, sub arrKeep) arrKeep { k[name] = sub; return k }

var (
	arrRating   = keepOnly("value votes")
	arrRatings  = keepOnly("value votes").and("imdb", arrRating).and("tmdb", arrRating).and("rottenTomatoes", arrRating).and("metacritic", arrRating)
	arrImages   = keepOnly("coverType url remoteUrl")
	arrQuality  = arrKeep{"quality": keepOnly("name")}
	arrFile     = keepOnly("size").and("quality", arrQuality)
	arrCounts   = keepOnly("episodeFileCount episodeCount totalEpisodeCount sizeOnDisk percentOfEpisodes")
	arrMovieOut = keepOnly("id title sortTitle year added monitored hasFile isAvailable status sizeOnDisk overview certification runtime genres studio inCinemas digitalRelease physicalRelease imdbId tmdbId youTubeTrailerId minimumAvailability remotePoster").
			and("ratings", arrRatings).and("images", arrImages).and("movieFile", arrFile)
	arrSeriesOut = keepOnly("id title sortTitle year added monitored status overview certification runtime genres network nextAiring imdbId tmdbId tvdbId seriesType remotePoster").
			and("ratings", arrRatings).and("images", arrImages).and("statistics", arrCounts).and("seasons", keepOnly("seasonNumber monitored").and("statistics", arrCounts))
	arrEpisodeOut = keepOnly("id seriesId seasonNumber episodeNumber title airDateUtc hasFile monitored").and("episodeFile", arrFile).and("series", arrSeriesOut)
	arrQueueOut   = keepOnly("id size sizeleft timeleft status trackedDownloadStatus").and("movie", arrMovieOut).and("series", arrSeriesOut).and("episode", arrEpisodeOut)
	arrNameOut    = keepOnly("id name")
)

// arrLook is something a person may look at: its path under /api/v3, the parts of the question
// that are passed on, and what's kept of the answer.
type arrLook struct {
	path *regexp.Regexp
	ask  []string
	keep arrKeep
}

var arrLooks = map[string][]arrLook{
	"radarr": {
		{regexp.MustCompile(`^movie$`), nil, arrMovieOut},
		{regexp.MustCompile(`^movie/[0-9]{1,9}$`), nil, arrMovieOut},
		{regexp.MustCompile(`^movie/lookup$`), []string{"term"}, arrMovieOut},
		{regexp.MustCompile(`^calendar$`), []string{"start", "end"}, arrMovieOut},
		{regexp.MustCompile(`^queue$`), []string{"page", "pageSize", "includeMovie"}, arrQueueOut},
		{regexp.MustCompile(`^qualityprofile$`), nil, arrNameOut},
	},
	"sonarr": {
		{regexp.MustCompile(`^series$`), nil, arrSeriesOut},
		{regexp.MustCompile(`^series/[0-9]{1,9}$`), nil, arrSeriesOut},
		{regexp.MustCompile(`^series/lookup$`), []string{"term"}, arrSeriesOut},
		{regexp.MustCompile(`^episode$`), []string{"seriesId", "includeEpisodeFile"}, arrEpisodeOut},
		{regexp.MustCompile(`^calendar$`), []string{"start", "end", "includeSeries"}, arrEpisodeOut},
		{regexp.MustCompile(`^queue$`), []string{"page", "pageSize", "includeSeries", "includeEpisode"}, arrQueueOut},
		{regexp.MustCompile(`^qualityprofile$`), nil, arrNameOut},
		{regexp.MustCompile(`^languageprofile$`), nil, arrNameOut},
	},
}

var reArrPicture = regexp.MustCompile(`^MediaCover/[0-9]{1,9}/(poster|fanart|banner|screenshot|clearlogo|headshot)(-[0-9]{2,4})?\.(jpg|jpeg|png|webp)$`)

var errArrAway = errors.New("it isn't answering right now: ask the owner of this RaidPilot if it stays like that")

// arrRoutes is ArrDeck for a person: the same page, with only what they may do behind it.
func (o *personHub) arrRoutes(mux *http.ServeMux) {
	const at = "/app/arrdeck"
	h, a := o.Hub, o.main.arrdeck
	mux.HandleFunc("GET "+at, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, at+"/", http.StatusSeeOther) })
	mux.HandleFunc("GET "+at+"/{$}", func(w http.ResponseWriter, r *http.Request) { serveArrDeckPage(w, at) })
	mux.HandleFunc("GET "+at+"/assets/{file}", serveArrDeckAsset)
	mux.HandleFunc("POST "+at+"/api/arrdeck/client-error", h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	api := func(fn func(w http.ResponseWriter, r *http.Request, svc string, c *ArrConn)) http.HandlerFunc {
		return h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
			svc := r.PathValue("svc")
			if arrLooks[svc] == nil {
				jsonErr(w, http.StatusForbidden, errNotYours)
				return
			}
			a.fresh()
			c, err := a.find(r.PathValue("sid"), svc)
			if err != nil {
				jsonErr(w, http.StatusNotFound, err)
				return
			}
			fn(w, r, svc, c)
		})
	}
	mux.HandleFunc("GET "+at+"/api/arrdeck/servers", h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		a.fresh()
		out := []map[string]any{}
		for _, s := range a.public() {
			m := map[string]any{"id": s["id"], "name": s["name"]}
			for svc := range arrLooks {
				if s[svc] != nil {
					m[svc] = true
				}
			}
			if len(m) > 2 {
				out = append(out, m)
			}
		}
		writeJSON(w, 200, map[string]any{"servers": out, "person": true})
	}))
	mux.HandleFunc("GET "+at+"/api/arrdeck/s/{sid}/{svc}/{rest...}", api(o.arrRead))
	mux.HandleFunc("POST "+at+"/api/arrdeck/s/{sid}/{svc}/api/v3/{what}", api(func(w http.ResponseWriter, r *http.Request, svc string, c *ArrConn) {
		switch what := r.PathValue("what"); {
		case "/"+what == arrPath(svc):
			o.arrAdds(w, r, svc, c)
		case what == "command":
			o.arrSearch(w, r, svc, c)
		default:
			jsonErr(w, http.StatusForbidden, errNotYours)
		}
	}))
}

func (o *personHub) arrRead(w http.ResponseWriter, r *http.Request, svc string, c *ArrConn) {
	rest := r.PathValue("rest")
	if reArrPicture.MatchString(rest) {
		res, err := arrFetch(r.Context(), svc, c, "/"+rest, "image/*")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer res.Body.Close()
		ct := res.Header.Get("Content-Type")
		if !slices.Contains([]string{"image/jpeg", "image/png", "image/webp"}, ct) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "private, max-age=86400")
		_, _ = io.Copy(w, io.LimitReader(res.Body, 30<<20))
		return
	}
	what, ok := strings.CutPrefix(rest, "api/v3/")
	if ok && what == "rootfolder" {
		fs, err := arrFolders(r.Context(), svc, c)
		if err != nil {
			o.arrFailed(w, svc, err)
			return
		}
		out := []map[string]any{}
		for _, f := range fs {
			out = append(out, map[string]any{"path": f.Name})
		}
		writeJSON(w, 200, out)
		return
	}
	i := slices.IndexFunc(arrLooks[svc], func(l arrLook) bool { return ok && l.path.MatchString(what) })
	if i < 0 {
		jsonErr(w, http.StatusForbidden, errNotYours)
		return
	}
	look, q := arrLooks[svc][i], url.Values{}
	for _, k := range look.ask {
		if v := r.URL.Query().Get(k); v != "" && len(v) <= 300 {
			q.Set(k, v)
		}
	}
	res, err := arrFetch(r.Context(), svc, c, "/api/v3/"+what+"?"+q.Encode(), "application/json")
	if err != nil {
		o.arrFailed(w, svc, err)
		return
	}
	defer res.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	bw := bufio.NewWriterSize(w, 64<<10)
	if err := keepJSON(bw, res.Body, look.keep); err != nil && r.Context().Err() == nil {
		L.Warnf("arrdeck", "%s: %s's answer to %s: %v", o.cfg.User, arrApp(svc), what, err)
	}
	_ = bw.Flush()
}

func arrFetch(ctx context.Context, svc string, c *ArrConn, at, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+at, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Api-Key", c.Key)
	req.Header.Set("Accept", accept)
	if c.User != "" {
		req.SetBasicAuth(c.User, c.Pass)
	}
	res, err := arrHTTP(c.SelfSigned).Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("%s answered HTTP %d", arrApp(svc), res.StatusCode)
	}
	return res, nil
}

// arrFailed tells the owner's log what went wrong, and the person only that it did.
func (o *personHub) arrFailed(w http.ResponseWriter, svc string, err error) {
	L.Warnf("arrdeck", "%s couldn't use %s: %v", o.cfg.User, arrApp(svc), err)
	jsonErr(w, http.StatusBadGateway, fmt.Errorf("%s: %w", arrApp(svc), errArrAway))
}

// keepJSON copies a JSON answer with only the parts to keep, one entry of a list at a time: a
// large library is tens of megabytes. A page of a list, with its entries under "records", comes
// out the same way.
func keepJSON(w io.Writer, r io.Reader, k arrKeep) error {
	br := bufio.NewReaderSize(io.LimitReader(r, 200<<20), 64<<10)
	first, err := br.Peek(1)
	for ; err == nil && strings.ContainsRune(" \t\r\n", rune(first[0])); first, err = br.Peek(1) {
		_, _ = br.ReadByte()
	}
	dec := json.NewDecoder(br)
	dec.UseNumber()
	if err != nil || first[0] != '[' {
		var v map[string]any
		if err == nil {
			err = dec.Decode(&v)
		}
		if v == nil {
			v = map[string]any{}
		}
		if rec, ok := v["records"]; ok {
			_ = json.NewEncoder(w).Encode(map[string]any{"records": k.of(rec)})
		} else {
			_ = json.NewEncoder(w).Encode(k.of(v))
		}
		return err
	}
	_, _ = dec.Token()
	_, _ = io.WriteString(w, "[")
	defer func() { _, _ = io.WriteString(w, "]\n") }()
	for n := 0; dec.More(); n++ {
		var v map[string]any
		if err := dec.Decode(&v); err != nil {
			return err
		}
		if n > 0 {
			_, _ = io.WriteString(w, ",")
		}
		b, err := json.Marshal(k.of(v))
		if err != nil {
			return err
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
	}
	return nil
}

// of is what's kept of v.
func (k arrKeep) of(v any) any {
	switch v := v.(type) {
	case []any:
		out := make([]any, 0, len(v))
		for _, x := range v {
			if _, isMap := x.(map[string]any); isMap && k == nil {
				continue
			}
			out = append(out, k.of(x))
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for name, sub := range k {
			x, ok := v[name]
			if _, isMap := x.(map[string]any); !ok || isMap && sub == nil {
				continue
			}
			out[name] = sub.of(x)
		}
		return out
	}
	return v
}

type arrFolder struct{ Name, Path string }

// arrFolders are the root folders, by the names a person sees: the last part of each path, or the
// whole of it when two end the same.
func arrFolders(ctx context.Context, svc string, c *ArrConn) ([]arrFolder, error) {
	var roots []struct{ Path string }
	if err := arrCall(ctx, svc, c, http.MethodGet, "/rootfolder", nil, &roots); err != nil {
		return nil, err
	}
	name := func(p string) string { return path.Base(strings.ReplaceAll(p, "\\", "/")) }
	out := []arrFolder{}
	for _, x := range roots {
		f := arrFolder{name(x.Path), x.Path}
		for _, y := range roots {
			if y.Path != x.Path && strings.EqualFold(name(y.Path), f.Name) {
				f.Name = x.Path
			}
		}
		out = append(out, f)
	}
	return out, nil
}

// arrAdds adds a title. The page sends what ArrDeck's own does; only the title's number and the
// choices are read, and the title is looked up again.
func (o *personHub) arrAdds(w http.ResponseWriter, r *http.Request, svc string, c *ArrConn) {
	var in struct {
		TmdbID, TvdbID, QualityProfileID, LanguageProfileID int
		RootFolderPath, MinimumAvailability, SeriesType     string
		SeasonFolder                                        *bool
		AddOptions                                          struct {
			Monitor                                  string
			SearchForMovie, SearchForMissingEpisodes bool
		}
	}
	if readJSON(r, &in) != nil {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	id, opt := in.TmdbID, arrAddOpts{Quality: in.QualityProfileID, MinAvail: "released", Monitor: "all", SeasonFolder: in.SeasonFolder == nil || *in.SeasonFolder,
		Language: in.LanguageProfileID, Search: in.AddOptions.SearchForMovie || in.AddOptions.SearchForMissingEpisodes}
	if svc == "sonarr" {
		id = in.TvdbID
		opt.Monitor, opt.Type = in.AddOptions.Monitor, in.SeriesType
	} else {
		opt.MinAvail = in.MinimumAvailability
	}
	if id <= 0 || opt.Quality <= 0 || !slices.Contains([]string{"announced", "inCinemas", "released"}, opt.MinAvail) ||
		!slices.Contains([]string{"all", "future", "missing", "existing", "firstSeason", "latestSeason", "pilot", "none"}, opt.Monitor) ||
		!slices.Contains([]string{"", "standard", "daily", "anime"}, opt.Type) {
		jsonErr(w, 400, errors.New("that can't be added like this"))
		return
	}
	fs, err := arrFolders(r.Context(), svc, c)
	if err != nil {
		o.arrFailed(w, svc, err)
		return
	}
	i := slices.IndexFunc(fs, func(f arrFolder) bool { return f.Name == in.RootFolderPath })
	if i < 0 {
		jsonErr(w, 400, errors.New("pick one of the folders in the list"))
		return
	}
	opt.Folder = fs[i].Path
	name, added, err := arrAddAs(r.Context(), svc, c, strconv.Itoa(id), opt)
	if err != nil {
		L.Warnf("arrdeck", "%s couldn't add %s to %s: %v", o.cfg.User, name, arrApp(svc), err)
		switch {
		case errors.Is(err, errArrGone):
			jsonErr(w, http.StatusNotFound, err)
			return
		case name == "":
			jsonErr(w, http.StatusBadGateway, fmt.Errorf("%s: %w", arrApp(svc), errArrAway))
			return
		}
		jsonErr(w, http.StatusConflict, fmt.Errorf("%s didn't take it: it may be in the library already", arrApp(svc)))
		return
	}
	L.Infof("arrdeck", "%s added %s to %s", o.cfg.User, name, arrApp(svc))
	keep := arrMovieOut
	if svc == "sonarr" {
		keep = arrSeriesOut
	}
	writeJSON(w, http.StatusCreated, keep.of(added))
}

// arrSearch has Radarr or Sonarr search for a title that's in the library.
func (o *personHub) arrSearch(w http.ResponseWriter, r *http.Request, svc string, c *ArrConn) {
	var in struct {
		Name                 string
		MovieIDs, EpisodeIDs []int
		SeriesID             int
		SeasonNumber         *int
	}
	if readJSON(r, &in) != nil {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	out := map[string]any{"name": in.Name}
	ok := false
	switch svc + " " + in.Name {
	case "radarr MoviesSearch":
		ok, out["movieIds"] = len(in.MovieIDs) == 1, in.MovieIDs
	case "sonarr EpisodeSearch":
		ok, out["episodeIds"] = len(in.EpisodeIDs) == 1, in.EpisodeIDs
	case "sonarr SeasonSearch":
		ok, out["seriesId"], out["seasonNumber"] = in.SeriesID > 0 && in.SeasonNumber != nil, in.SeriesID, in.SeasonNumber
	case "sonarr SeriesSearch":
		ok, out["seriesId"] = in.SeriesID > 0, in.SeriesID
	}
	if !ok {
		jsonErr(w, http.StatusForbidden, errNotYours)
		return
	}
	if err := arrCall(r.Context(), svc, c, http.MethodPost, "/command", out, nil); err != nil {
		o.arrFailed(w, svc, err)
		return
	}
	L.Infof("arrdeck", "%s started a search in %s (%s)", o.cfg.User, arrApp(svc), in.Name)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- Torrents ----------

// torrentTag is what someone's downloads are marked with in qBittorrent. The id keeps them apart
// from those of a person who had the same username before.
func (o *personHub) torrentTag() string { return torrentTagStart + o.cfg.User + " " + o.person }

const torrentTagStart = "RaidPilot "

func torrentTagUser(tags string) string {
	for _, tag := range strings.Split(tags, ",") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(tag), torrentTagStart); ok {
			user, id, _ := strings.Cut(rest, " ")
			if rePersonID.MatchString(id) {
				return user
			}
		}
	}
	return ""
}

func hasTag(tags, tag string) bool {
	return slices.ContainsFunc(strings.Split(tags, ","), func(s string) bool { return strings.TrimSpace(s) == tag })
}

// torrentRoutes is Torrents for a person: they search with the owner's Prowlarr, and see and
// manage the downloads they added themselves, which are saved in a folder with their username.
func (o *personHub) torrentRoutes(mux *http.ServeMux) {
	h, t, tag := o.Hub, o.main.torrents, o.torrentTag()
	fail := func(w http.ResponseWriter, err error) {
		switch {
		case errors.Is(err, errProwlarrNotSet), errors.Is(err, errQbitNotSet):
			jsonErr(w, http.StatusConflict, errors.New("this isn't set up yet: ask the owner of this RaidPilot"))
		case errors.Is(err, errQbitNoTorrent):
			jsonErr(w, http.StatusNotFound, errors.New("that download isn't there any more"))
		case errors.Is(err, errPickGone), errors.Is(err, errNoMagnet), errors.Is(err, errQbitRefused):
			jsonErr(w, http.StatusConflict, err)
		default:
			L.Warnf("torrents", "%s: %v", o.cfg.User, t.scrub(err))
			jsonErr(w, http.StatusBadGateway, fmt.Errorf("Torrents: %w", errArrAway))
		}
	}
	mine := func(ctx context.Context) ([]TorrentDownload, error) {
		all, err := t.list(ctx)
		if err != nil {
			return nil, err
		}
		out := []TorrentDownload{}
		for _, d := range all {
			if hasTag(d.Tags, tag) {
				d.Tags, d.By, d.Category = "", "", ""
				out = append(out, d)
			}
		}
		return out, nil
	}
	mux.HandleFunc("GET /api/torrents", h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		st := t.h.store.Get().Torrents
		writeJSON(w, 200, map[string]any{"person": true, "prowlarr": st.ProwlarrURL != "" && st.ProwlarrKey != "", "qbit": st.QbitURL != ""})
	}))
	mux.HandleFunc("GET /api/torrents/indexers", h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		list, err := t.indexers(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"indexers": list})
	}))
	mux.HandleFunc("GET /api/torrents/search", h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) { t.apiSearch(w, r, fail) }))
	mux.HandleFunc("POST /api/torrents/add", h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct{ ID, Magnet string }
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if in.ID == "" {
			var err error
			if in.Magnet, err = plainMagnet(in.Magnet); err != nil {
				fail(w, err)
				return
			}
		}
		title, err := t.addPick(r.Context(), in.ID, in.Magnet, torrentFor{Tag: tag, Folder: o.cfg.User})
		if err != nil {
			fail(w, err)
			return
		}
		L.Infof("torrents", "%s sent %q to qBittorrent", o.cfg.User, title)
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("GET /api/torrents/downloads", h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		list, err := mine(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"downloads": list})
	}))
	own := func(fn func(ctx context.Context, w http.ResponseWriter, r *http.Request, hash string) error) http.HandlerFunc {
		return h.api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
			hash := strings.ToLower(r.PathValue("hash"))
			if !torrentHashRe.MatchString(hash) {
				jsonErr(w, 400, errors.New("bad request"))
				return
			}
			list, err := mine(r.Context())
			if err == nil && !slices.ContainsFunc(list, func(d TorrentDownload) bool { return strings.EqualFold(d.Hash, hash) }) {
				err = errQbitNoTorrent
			}
			if err == nil {
				err = fn(r.Context(), w, r, hash)
			}
			if err != nil {
				fail(w, err)
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true})
		})
	}
	mux.HandleFunc("POST /api/torrents/downloads/{hash}/pause", own(func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, hash string) error {
		return t.pause(ctx, hash, true)
	}))
	mux.HandleFunc("POST /api/torrents/downloads/{hash}/resume", own(func(ctx context.Context, _ http.ResponseWriter, _ *http.Request, hash string) error {
		return t.pause(ctx, hash, false)
	}))
	mux.HandleFunc("DELETE /api/torrents/downloads/{hash}", own(func(ctx context.Context, _ http.ResponseWriter, r *http.Request, hash string) error {
		return t.remove(ctx, hash, r.URL.Query().Get("files") == "1", o.cfg.User)
	}))
}

// plainMagnet is a magnet link with only what's needed to download it: which torrent, its name and
// its trackers on the internet. One can also name addresses to fetch things from, and qBittorrent
// would do that from inside the home network.
func plainMagnet(in string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(in))
	if err != nil || !strings.EqualFold(u.Scheme, "magnet") {
		return "", errNoMagnet
	}
	q := u.Query()
	var out []string
	for _, xt := range q["xt"] {
		if reMagnetHash.MatchString(xt) {
			out = append(out, "xt="+xt)
		}
	}
	if len(out) == 0 {
		return "", errNoMagnet
	}
	if dn := q.Get("dn"); dn != "" {
		out = append(out, "dn="+url.QueryEscape(aiClip(dn, 300)))
	}
	n := 0
	for _, tr := range q["tr"] {
		if n < 50 && len(tr) <= 500 && publicTracker(tr) {
			out = append(out, "tr="+url.QueryEscape(tr))
			n++
		}
	}
	return "magnet:?" + strings.Join(out, "&"), nil
}

var reMagnetHash = regexp.MustCompile(`(?i)^urn:(btih:([0-9a-f]{40}|[a-z2-7]{32})|btmh:1220[0-9a-f]{64})$`)

func publicTracker(s string) bool {
	u, err := url.Parse(s)
	if err != nil || !slices.Contains([]string{"http", "https", "udp", "ws", "wss"}, strings.ToLower(u.Scheme)) || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if a, err := netip.ParseAddr(host); err == nil {
		return publicAddr(a)
	}
	if last := host[strings.LastIndex(host, ".")+1:]; last == host || last == "" || last[0] >= '0' && last[0] <= '9' { // a name at home, or an address written another way
		return false
	}
	for _, home := range []string{".local", ".lan", ".home", ".internal", ".localhost", ".home.arpa", ".localdomain", ".box"} {
		if strings.HasSuffix(host, home) {
			return false
		}
	}
	return true
}
