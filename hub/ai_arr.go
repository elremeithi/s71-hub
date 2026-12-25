package main

// The assistant and ArrDeck: finding, adding and looking after movies (Radarr) and shows (Sonarr)
// on the servers set up in ArrDeck. A pasted list is read here, line by line, and never by the
// model: it's exact, and quick however long the list is. Every title is looked up in Radarr or
// Sonarr, and the card shows what was found, to untick or correct before anything is added.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const arrMost = 150 // titles on one card

func arrOn(h *Hub) bool {
	if h.arrdeck == nil {
		return false
	}
	if p := h.apps.Get("arrdeck"); p == nil || !p.def.On() {
		return false
	}
	return h.arrServer("radarr", "") != nil || h.arrServer("sonarr", "") != nil
}

func arrTools(h *Hub) []*aiTool {
	return []*aiTool{
		{Name: "add_titles", Title: "Add movies and shows", Level: "approve",
			Desc: "Get, add or download movies and shows, one or many at once.",
			Params: obj(map[string]any{
				"titles": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Each title by itself, with the year if the user gave it."}}),
			Slow: "Looking up the titles", Prepare: arrPrepAdd, Run: arrRunAdd, Final: true, AutoOK: true},
		{Name: "find_in_library", Title: "Look in the library", Level: "auto",
			Desc:   "Is a movie or show already in the library, is it downloaded, which episodes are missing. Without a title: totals.",
			Params: obj(map[string]any{"title": strP("Title")}), Run: arrFind},
		{Name: "download_progress", Title: "See downloads and what's coming", Level: "auto",
			Desc:   "See how far movies and shows are that are already downloading, what comes out in the next 7 days, or problems in Radarr and Sonarr. It starts nothing.",
			Params: obj(map[string]any{"what": strP("Which", "downloading", "upcoming", "problems")}, "what"), Run: arrDownloads},
		{Name: "title_action", Title: "Search again, stop following or remove a title", Level: "approve", Target: "title",
			Desc: "For a movie or show already in the library: search for it again, follow or unfollow it, or remove it (its files stay).",
			Params: obj(map[string]any{"title": strP("Title"),
				"action": strP("What to do", "search", "follow", "unfollow", "remove")}, "title", "action"),
			Prepare: arrPrepTitle, Run: arrRunTitle, AutoOK: true},
	}
}

// ---- Radarr and Sonarr ----

var arrKinds = []struct{ svc, kind, word, words string }{{"radarr", "movie", "movie", "movies"}, {"sonarr", "show", "show", "shows"}}

func arrApp(svc string) string { return map[string]string{"radarr": "Radarr", "sonarr": "Sonarr"}[svc] }

// arrServer is the ArrDeck server to use for svc: the one the user named, or the first.
func (h *Hub) arrServer(svc, said string) *ArrServer {
	h.arrdeck.fresh()
	h.arrdeck.mu.Lock()
	defer h.arrdeck.mu.Unlock()
	var first *ArrServer
	for _, s := range h.arrdeck.srv {
		if s.get(svc) == nil {
			continue
		}
		if said != "" && len(h.arrdeck.srv) > 1 && strings.Contains(" "+arrNorm(said)+" ", " "+arrNorm(s.Name)+" ") {
			return &s
		}
		if first == nil {
			first = &s
		}
	}
	return first
}

var arrClients = map[bool]func() *http.Client{
	false: sync.OnceValue(func() *http.Client { return client(false, 90*time.Second) }),
	true:  sync.OnceValue(func() *http.Client { return client(true, 90*time.Second) }),
}

func arrHTTP(selfSigned bool) *http.Client { return arrClients[selfSigned]() }

// arrCall asks Radarr or Sonarr. An error says what the app itself answered.
func arrCall(ctx context.Context, svc string, c *ArrConn, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.URL+"/api/"+apiVersion(svc)+path, body)
	if err != nil {
		return fmt.Errorf("%s: bad address", arrApp(svc))
	}
	req.Header.Set("X-Api-Key", c.Key)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.User != "" {
		req.SetBasicAuth(c.User, c.Pass)
	}
	res, err := arrHTTP(c.SelfSigned).Do(req)
	if err != nil {
		return fmt.Errorf("%s: %s", arrApp(svc), cleanNetErr(err))
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 200<<20))
	if err != nil {
		return fmt.Errorf("%s: %s", arrApp(svc), cleanNetErr(err))
	}
	if res.StatusCode >= 300 {
		if res.StatusCode == http.StatusUnauthorized {
			return fmt.Errorf("%s refused the API key set in ArrDeck", arrApp(svc))
		}
		var many []struct{ ErrorMessage string }
		var one struct{ Message string }
		if json.Unmarshal(b, &many) == nil && len(many) > 0 && many[0].ErrorMessage != "" {
			return errors.New(aiClip(many[0].ErrorMessage, 200))
		}
		if json.Unmarshal(b, &one) == nil && one.Message != "" {
			return errors.New(aiClip(one.Message, 200))
		}
		return fmt.Errorf("%s answered HTTP %d", arrApp(svc), res.StatusCode)
	}
	if out == nil {
		return nil
	}
	if json.Unmarshal(b, out) != nil {
		return fmt.Errorf("%s gave an answer that isn't its own: check its address in ArrDeck", arrApp(svc))
	}
	return nil
}

// arrTitle is a movie or show, from the library or from a lookup.
type arrTitle struct {
	ID               int
	Title            string
	OriginalTitle    string
	AlternateTitles  []struct{ Title string }
	Year             int
	TmdbID           int
	TvdbID           int
	RemotePoster     string
	Images           []struct{ CoverType, RemoteURL string }
	Path             string
	QualityProfileID int
	Monitored        bool
	Status           string
	Network          string
	Overview         string
	NextAiring       string
	HasFile          bool
	IsAvailable      bool
	SizeOnDisk       int64
	MinAvail         string `json:"minimumAvailability"`
	Ratings          struct {
		Votes int
		Imdb  struct{ Votes int }
		Tmdb  struct{ Votes int }
	}
	Statistics struct {
		EpisodeFileCount, EpisodeCount, TotalEpisodeCount int
		SizeOnDisk                                        int64
	}

	svc string
}

func (t *arrTitle) name() string {
	if t.Year > 0 && !strings.Contains(t.Title, strconv.Itoa(t.Year)) {
		return fmt.Sprintf("%s (%d)", t.Title, t.Year)
	}
	return t.Title
}

func (t *arrTitle) votes() int {
	return max(t.Ratings.Votes, t.Ratings.Imdb.Votes, t.Ratings.Tmdb.Votes)
}

// key says which title it is, the same in the library and in every lookup.
func (t *arrTitle) key() string {
	if t.svc == "radarr" {
		return "movie-" + strconv.Itoa(t.TmdbID)
	}
	return "show-" + strconv.Itoa(t.TvdbID)
}

func (t *arrTitle) poster() string {
	u := t.RemotePoster
	for _, i := range t.Images {
		if u == "" && i.CoverType == "poster" {
			u = i.RemoteURL
		}
	}
	if !strings.HasPrefix(u, "https://") {
		return ""
	}
	return strings.Replace(u, "image.tmdb.org/t/p/original/", "image.tmdb.org/t/p/w92/", 1)
}

func arrPath(svc string) string {
	if svc == "radarr" {
		return "/movie"
	}
	return "/series"
}

func arrLibrary(ctx context.Context, svc string, c *ArrConn) ([]*arrTitle, error) {
	var ts []*arrTitle
	err := arrCall(ctx, svc, c, http.MethodGet, arrPath(svc), nil, &ts)
	for _, t := range ts {
		t.svc = svc
	}
	return ts, err
}

// ---- matching ----

// arrMatch chooses among what the lookups found: best first, and whether that's certain.
func arrMatch(w arrWant, found []*arrTitle) (best []*arrTitle, sure bool) {
	if w.Term != "" {
		return found, len(found) > 0
	}
	type cand struct {
		t     *arrTitle
		named bool // it has the title asked for
		full  bool // the last number was part of the title
		year  bool // and the year, if one was given
	}
	var cs []cand
	for _, t := range found {
		c := cand{t: t}
		if w.Full != w.Title && t.called(w.Full) {
			c.named, c.full, c.year = true, true, true
		} else if t.called(w.Title) {
			c.named, c.year = true, w.Year == 0 || (t.Year >= w.Year-1 && t.Year <= w.Year+1)
		}
		cs = append(cs, c)
	}
	rank := func(c cand) int {
		switch {
		case c.named && c.year && (c.full || c.t.Year == w.Year):
			return 0
		case c.named && c.year:
			return 1
		case c.named:
			return 2
		}
		return 3
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if a, b := rank(cs[i]), rank(cs[j]); a != b {
			return a < b
		}
		return rank(cs[i]) < 3 && cs[i].t.votes() > cs[j].t.votes()
	})
	for _, c := range cs {
		best = append(best, c.t)
	}
	if len(cs) == 0 || rank(cs[0]) > 1 {
		return best, false
	}
	// More than one has the title: certain only when the year decides, or one is far better known.
	for _, c := range cs[1:] {
		if rank(c) == rank(cs[0]) && cs[0].t.votes() < 10*max(c.t.votes(), 1) {
			return best, false
		}
	}
	return best, true
}

// arrShelf is one of the two apps while titles are added: its library and how to add to it.
type arrShelf struct {
	Svc, Server, Name string
	conn              *ArrConn
	have              map[string]*arrTitle
	lib               []*arrTitle
	profiles          []struct {
		ID   int
		Name string
	}
	roots []struct {
		Path      string
		FreeSpace int64
	}
}

func (h *Hub) arrShelf(ctx context.Context, svc, said string) (*arrShelf, error) {
	s := h.arrServer(svc, said)
	if s == nil {
		return nil, nil
	}
	x := &arrShelf{Svc: svc, Server: s.ID, Name: s.Name, conn: s.get(svc), have: map[string]*arrTitle{}}
	errs := make(chan error, 3)
	go func() { var err error; x.lib, err = arrLibrary(ctx, svc, x.conn); errs <- err }()
	go func() { errs <- arrCall(ctx, svc, x.conn, http.MethodGet, "/qualityprofile", nil, &x.profiles) }()
	go func() { errs <- arrCall(ctx, svc, x.conn, http.MethodGet, "/rootfolder", nil, &x.roots) }()
	var err error
	for range 3 {
		if e := <-errs; err == nil {
			err = e
		}
	}
	if err != nil {
		return nil, err
	}
	if len(x.profiles) == 0 || len(x.roots) == 0 {
		return nil, fmt.Errorf("%s has no quality profile or no root folder yet: set it up in %s first", arrApp(svc), arrApp(svc))
	}
	for _, t := range x.lib {
		x.have[t.key()] = t
	}
	return x, nil
}

func (x *arrShelf) prefer(what string) string { return "arr." + x.Server + "." + x.Svc + "." + what }

// options are the quality and the folder: what was picked last time, else what most of the library uses.
func (x *arrShelf) options(last map[string]string) []aiOption {
	most := func(of func(*arrTitle) string) string {
		n, best := map[string]int{}, ""
		for _, t := range x.lib {
			if v := of(t); v != "" {
				if n[v]++; n[v] > n[best] {
					best = v
				}
			}
		}
		return best
	}
	q := aiOption{ID: x.prefer("quality"), Name: "Quality in " + arrApp(x.Svc)}
	for _, p := range x.profiles {
		q.Values = append(q.Values, aiChoice{ID: strconv.Itoa(p.ID), Name: p.Name})
	}
	f := aiOption{ID: x.prefer("folder"), Name: map[string]string{"radarr": "Folder for movies", "sonarr": "Folder for shows"}[x.Svc]}
	for _, r := range x.roots {
		f.Values = append(f.Values, aiChoice{ID: r.Path, Name: r.Path + " (" + sizeText(r.FreeSpace) + " free)"})
	}
	q.choose(last[q.ID], most(func(t *arrTitle) string { return strconv.Itoa(t.QualityProfileID) }))
	f.choose(last[f.ID], most(func(t *arrTitle) string {
		in := ""
		for _, r := range x.roots {
			if strings.HasPrefix(t.Path, r.Path) && len(r.Path) > len(in) {
				in = r.Path
			}
		}
		return in
	}))
	return []aiOption{q, f}
}

// choose sets the first of these that can be chosen, else the first there is.
func (o *aiOption) choose(vs ...string) {
	for _, v := range vs {
		if v != "" && slices.ContainsFunc(o.Values, func(c aiChoice) bool { return c.ID == v }) {
			o.Value = v
			return
		}
	}
	if len(o.Values) > 0 {
		o.Value = o.Values[0].ID
	}
}

func (x *arrShelf) lookup(ctx context.Context, term string) ([]*arrTitle, error) {
	var ts []*arrTitle
	if err := arrCall(ctx, x.Svc, x.conn, http.MethodGet, arrPath(x.Svc)+"/lookup?term="+url.QueryEscape(term), nil, &ts); err != nil {
		return nil, err
	}
	for _, t := range ts {
		t.svc = x.Svc
	}
	return ts, nil
}

// arrPrepAdd looks everything up and fills the card.
func arrPrepAdd(ctx context.Context, h *Hub, a aiArgs) (string, string, error) {
	card := aiCardOf(ctx)
	ws, said := arrWanted(a, card.Said)
	if len(ws) == 0 {
		return "", "", errors.New("no titles found in the message. Ask the user which movies or shows to add")
	}
	rest := 0
	if len(ws) > arrMost {
		rest = len(ws) - arrMost
		ws = ws[:arrMost]
	}
	need := map[string]bool{}
	for _, w := range ws {
		need["radarr"] = need["radarr"] || w.Kind != "show"
		need["sonarr"] = need["sonarr"] || w.Kind != "movie"
	}
	shelves := map[string]*arrShelf{}
	for _, k := range arrKinds {
		if !need[k.svc] {
			continue
		}
		x, err := h.arrShelf(ctx, k.svc, strings.Join(card.Said[:min(1, len(card.Said))], " "))
		if err != nil {
			return "", "", err
		}
		if x != nil {
			shelves[k.svc] = x
		}
	}
	if len(shelves) == 0 {
		missing := "Radarr"
		if need["sonarr"] {
			missing = "Sonarr"
		}
		return "", "", fmt.Errorf("%s isn't set up in ArrDeck", missing)
	}

	items := make([][]aiItem, len(ws))
	var wg sync.WaitGroup
	var mu sync.Mutex
	done, slots := 0, make(chan struct{}, 4)
	for i, w := range ws {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			its := arrLookForAll(ctx, w, shelves)
			mu.Lock()
			defer mu.Unlock()
			items[i] = its
			if done++; len(ws) > 5 && ctx.Err() == nil {
				card.step(fmt.Sprintf("Looked up %d of %d", done, len(ws)))
			}
		}()
	}
	wg.Wait()
	card.Step = ""
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	// Two lines can turn out to be the same title.
	seen := map[string]bool{}
	card.Items = card.Items[:0]
	for _, it := range slices.Concat(items...) {
		it.ID = "t" + strconv.Itoa(len(card.Items))
		if len(it.Pick) > 0 {
			if seen[it.Pick[0].ID] {
				continue
			}
			seen[it.Pick[0].ID] = true
		}
		if card.Level == "auto" && it.State == "check" {
			it.On = false // nobody looks at the card, so only what's certain is added
		}
		card.Items = append(card.Items, it)
	}
	last := h.store.Get().AI.Picks
	for _, k := range arrKinds {
		if x := shelves[k.svc]; x != nil && slices.ContainsFunc(card.Items, func(it aiItem) bool {
			return slices.ContainsFunc(it.Pick, func(c aiChoice) bool { return strings.HasPrefix(c.ID, k.kind+"-") }) && it.State != "have"
		}) {
			card.Options = append(card.Options, x.options(last)...)
		}
	}
	a.keep("rest", rest)
	servers := map[string]string{}
	for svc, x := range shelves {
		servers[svc] = x.Server
	}
	a.keep("servers", servers)

	n, ticked := 0, 0
	for _, it := range card.Items {
		if it.State == "new" || it.State == "check" {
			n++
		}
		if it.On {
			ticked++
		}
	}
	if n == 0 {
		card.Answer = arrReply(card.Items, rest, true, false)
		return "Look up " + plural(len(card.Items), "title"), "", nil
	}
	up := ""
	if !said || ticked == 0 {
		up = "approve" // titles the model thought of: the user looks first, whatever the setting
	}
	return "Add " + arrCount(card.Items, false), up, nil
}

// arrCount says how many movies and shows are ticked, or could be.
func arrCount(items []aiItem, ticked bool) string {
	n := map[string]int{}
	for _, it := range items {
		if len(it.Pick) > 0 && (it.State == "new" || it.State == "check") && (it.On || !ticked) {
			n[strings.SplitN(it.Pick[0].ID, "-", 2)[0]]++
		}
	}
	var out []string
	for _, k := range arrKinds {
		if n[k.kind] > 0 {
			out = append(out, plural(n[k.kind], k.word))
		}
	}
	if len(out) == 0 {
		return "nothing"
	}
	return strings.Join(out, " and ")
}

var reArrAnd = regexp.MustCompile(`(?i)\s*(?:[,;&]\s*(?:and\s+)?|\band\s+)`)

func (it *aiItem) certain() bool { return it.State == "new" || it.State == "have" }

// arrLookForAll finds a title, or several written as one, such as "Andor and Heat". Both are
// tried: only the lookup knows that "The Good, the Bad and the Ugly" is one.
func arrLookForAll(ctx context.Context, w arrWant, shelves map[string]*arrShelf) []aiItem {
	var parts []arrWant
	if w.Term == "" {
		for _, p := range reArrAnd.Split(w.Raw, 40) {
			if x, ok := arrWantOf(p, w.Kind); ok {
				parts = append(parts, x)
			}
		}
	}
	if len(parts) < 2 {
		return []aiItem{arrLookLead(ctx, w, shelves)}
	}
	var whole aiItem
	out := make([]aiItem, len(parts))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	do := func(to *aiItem, w arrWant) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			*to = arrLookLead(ctx, w, shelves)
			<-slots
		}()
	}
	if len(parts) < 6 {
		do(&whole, w)
	}
	for i := range parts {
		do(&out[i], parts[i])
	}
	wg.Wait()
	if whole.certain() || !slices.ContainsFunc(out, func(it aiItem) bool { return it.certain() || it.On }) && whole.State == "check" {
		return []aiItem{whole}
	}
	return out
}

var reArrOne = regexp.MustCompile(`(?i)^(?:the\s+|a\s+)?(movie|film|tv[ -]?show|tv[ -]?series|show|series|anime)\s+(?:called\s+|named\s+)?(.+)$`)

// arrLookLead finds a title that may have what it is in front: "the show Severance". Not every
// title that starts so means that: "The Show Must Go On".
func arrLookLead(ctx context.Context, w arrWant, shelves map[string]*arrShelf) aiItem {
	m := reArrOne.FindStringSubmatch(w.Raw)
	if m == nil || w.Term != "" {
		return arrLookFor(ctx, w, shelves)
	}
	x, ok := arrWantOf(m[2], arrKindOf(m[1]))
	if !ok {
		return arrLookFor(ctx, w, shelves)
	}
	it := arrLookFor(ctx, x, shelves)
	if !it.certain() {
		if o := arrLookFor(ctx, w, shelves); o.certain() {
			return o
		}
	}
	return it
}

// arrLookFor finds one title and says what the card should show for it.
func arrLookFor(ctx context.Context, w arrWant, shelves map[string]*arrShelf) aiItem {
	it := aiItem{Name: w.Full, State: "none", Note: "Not found"}
	if w.Full == "" {
		it.Name = w.Term
	} else if w.Year > 0 && w.Full == w.Title {
		it.Name = fmt.Sprintf("%s (%d)", w.Title, w.Year)
	}
	type found struct {
		best []*arrTitle
		sure bool
	}
	var fs []found
	var fail error
	for _, k := range arrKinds {
		x := shelves[k.svc]
		if x == nil || (w.Kind != "" && w.Kind != k.kind) {
			continue
		}
		terms := []string{w.Full}
		if w.Term != "" {
			terms = []string{w.Term}
		} else if w.Full != w.Title {
			terms = append(terms, w.Title) // the last number may be a year
		} else if w.Year > 0 && k.svc == "radarr" {
			terms = []string{fmt.Sprintf("%s %d", w.Title, w.Year), w.Title}
		}
		var all []*arrTitle
		for _, t := range terms {
			ts, err := x.lookup(ctx, t)
			if err != nil {
				fail = err
				continue
			}
			for _, t := range ts {
				if !slices.ContainsFunc(all, func(o *arrTitle) bool { return o.key() == t.key() }) {
					all = append(all, t)
				}
			}
			if _, sure := arrMatch(w, all); sure {
				break
			}
		}
		if best, sure := arrMatch(w, all); len(best) > 0 {
			fs = append(fs, found{best[:min(5, len(best))], sure})
		}
	}
	if len(fs) == 0 {
		if fail != nil {
			it.Note = arrBroken + ": " + fail.Error()
		}
		return it
	}
	// A movie and a show can share a title: take the certain one, and ask when both are.
	if len(fs) == 2 {
		named := func(f found) bool { return f.best[0].called(w.Title) || f.best[0].called(w.Full) }
		if (fs[1].sure && !fs[0].sure) || (!fs[0].sure && named(fs[1]) && !named(fs[0])) {
			fs[0], fs[1] = fs[1], fs[0]
		}
		fs[0].sure = fs[0].sure && !named(fs[1])
	}
	first := fs[0].best[0]
	for _, f := range fs {
		for _, t := range f.best {
			it.Pick = append(it.Pick, aiChoice{ID: t.key(), Name: t.describe(), Title: t.name(), Image: t.poster()})
		}
	}
	it.Name, it.Image, it.Note = first.name(), first.poster(), first.sort()
	if have := shelves[first.svc].have[first.key()]; have != nil && (fs[0].sure || first.called(w.Title) || first.called(w.Full)) {
		it.State, it.Note, it.On = "have", have.state(), false
		return it
	}
	if fs[0].sure {
		it.State, it.On = "new", true
		return it
	}
	it.State = "check"
	it.On = first.called(w.Title) || first.called(w.Full)
	if it.On && w.Year > 0 && w.Full == w.Title && (first.Year < w.Year-1 || first.Year > w.Year+1) {
		it.On = false
	}
	if it.On {
		it.Note = "More than one has this title"
	} else {
		it.Note = "For “" + aiClip(w.Full, 60) + "”: is this the one?"
	}
	return it
}

func (t *arrTitle) sort() string {
	if t.svc == "radarr" {
		return "Movie"
	}
	if t.Network != "" {
		return "Show, " + t.Network
	}
	return "Show"
}

func (t *arrTitle) describe() string {
	return t.name() + ", " + strings.ToLower(t.sort()[:1]) + t.sort()[1:]
}

// state says how far a title in the library is.
func (t *arrTitle) state() string {
	s := ""
	if t.svc == "radarr" {
		switch {
		case t.HasFile:
			s = arrThere + "downloaded"
		case !t.IsAvailable:
			s = arrThere + "not released yet"
		default:
			s = arrThere + "still missing"
		}
	} else {
		s = arrThere + fmt.Sprintf("%d of %d episodes", t.Statistics.EpisodeFileCount, t.Statistics.EpisodeCount)
	}
	if !t.Monitored {
		s += ", not followed"
	}
	return s
}

// arrRunAdd adds what's still ticked.
func arrRunAdd(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	card := aiCardOf(ctx)
	servers, rest := map[string]string{}, 0
	a.kept("servers", &servers)
	a.kept("rest", &rest)
	picks := map[string]string{}
	for _, o := range card.Options {
		picks[o.ID] = o.Value
	}
	if len(picks) > 0 {
		_ = h.store.Update(func(s *State) error {
			m := map[string]string{}
			for k, v := range s.AI.Picks {
				m[k] = v
			}
			for k, v := range picks {
				m[k] = v
			}
			s.AI.Picks = m
			return nil
		})
	}
	total := 0
	for _, it := range card.Items {
		if it.On && len(it.Pick) > 0 {
			total++
		}
	}
	card.Label = "Add " + arrCount(card.Items, true)
	conns := map[string]*ArrConn{}
	added, failed, n := []aiItem{}, map[string]string{}, 0
	minAvail := ""
	for _, it := range card.Items {
		if !it.On || len(it.Pick) == 0 {
			continue
		}
		if n++; total > 3 {
			card.step(fmt.Sprintf("Adding %d of %d: %s", n, total, it.Name))
		}
		kind, id, _ := strings.Cut(it.Pick[0].ID, "-")
		svc := map[string]string{"movie": "radarr", "show": "sonarr"}[kind]
		c := conns[svc]
		if c == nil {
			var err error
			if c, err = h.arrdeck.find(servers[svc], svc); err != nil {
				return "", err
			}
			conns[svc] = c
		}
		if svc == "radarr" && minAvail == "" {
			minAvail = arrAvailability(ctx, c)
		}
		pre := "arr." + servers[svc] + "." + svc + "."
		name := it.Name
		if t, err := arrAdd(ctx, svc, c, id, picks[pre+"quality"], picks[pre+"folder"], minAvail); err != nil {
			failed[name] = err.Error()
		} else {
			it.Name = t
			added = append(added, it)
		}
	}
	card.Step = ""
	L.Infof("assistant", "ArrDeck: added %d of %d titles", len(added), total)
	if len(added) == 0 && len(failed) > 0 {
		for k, v := range failed {
			return "", fmt.Errorf("nothing was added. %s: %s", k, v)
		}
	}
	return arrDone(added, failed, card, rest), nil
}

// arrAvailability is when a movie counts as out: as most of the library has it.
func arrAvailability(ctx context.Context, c *ArrConn) string {
	n, best := map[string]int{}, "released"
	if lib, err := arrLibrary(ctx, "radarr", c); err == nil {
		for _, t := range lib {
			if n[t.MinAvail]++; t.MinAvail != "" && n[t.MinAvail] > n[best] {
				best = t.MinAvail
			}
		}
	}
	return best
}

// arrAdd adds one title the way ArrDeck's own Add does: the lookup's answer with the choices filled in.
func arrAdd(ctx context.Context, svc string, c *ArrConn, id, quality, folder, minAvail string) (string, error) {
	q, _ := strconv.Atoi(quality)
	name, _, err := arrAddAs(ctx, svc, c, id, arrAddOpts{Quality: q, Folder: folder, MinAvail: minAvail, Monitor: "all", SeasonFolder: true, Search: true})
	return name, err
}

var errArrGone = errors.New("it wasn't found any more")

// arrAddOpts are the choices for a new title. MinAvail is for a movie; Monitor (which episodes),
// Type and SeasonFolder are for a show.
type arrAddOpts struct {
	Quality, Language    int
	Folder, MinAvail     string
	Monitor, Type        string
	SeasonFolder, Search bool
}

// arrAddAs also gives what Radarr or Sonarr made of it.
func arrAddAs(ctx context.Context, svc string, c *ArrConn, id string, opt arrAddOpts) (string, map[string]any, error) {
	var o map[string]any
	if svc == "radarr" {
		if err := arrCall(ctx, svc, c, http.MethodGet, "/movie/lookup/tmdb?tmdbId="+url.QueryEscape(id), nil, &o); err != nil {
			return "", nil, err
		}
	} else {
		var os []map[string]any
		if err := arrCall(ctx, svc, c, http.MethodGet, "/series/lookup?term="+url.QueryEscape("tvdb:"+id), nil, &os); err != nil {
			return "", nil, err
		}
		if len(os) > 0 {
			o = os[0]
		}
	}
	if o == nil || o["title"] == nil {
		return "", nil, errArrGone
	}
	b, _ := json.Marshal(o)
	t := &arrTitle{svc: svc}
	_ = json.Unmarshal(b, t)
	o["qualityProfileId"], o["rootFolderPath"], o["monitored"] = opt.Quality, opt.Folder, svc == "radarr" || opt.Monitor != "none"
	delete(o, "id")
	delete(o, "path")
	if svc == "radarr" {
		o["minimumAvailability"] = opt.MinAvail
		o["addOptions"] = map[string]any{"searchForMovie": opt.Search, "monitor": "movieOnly"}
	} else {
		o["seasonFolder"] = opt.SeasonFolder
		if opt.Type != "" {
			o["seriesType"] = opt.Type
		}
		var lps []struct{ ID int }
		if arrCall(ctx, svc, c, http.MethodGet, "/languageprofile", nil, &lps) == nil && len(lps) > 0 { // Sonarr 3
			o["languageProfileId"] = lps[0].ID
			if slices.ContainsFunc(lps, func(x struct{ ID int }) bool { return x.ID == opt.Language }) {
				o["languageProfileId"] = opt.Language
			}
		}
		o["addOptions"] = map[string]any{"monitor": opt.Monitor, "searchForMissingEpisodes": opt.Search, "searchForCutoffUnmetEpisodes": false}
	}
	var added map[string]any
	err := arrCall(ctx, svc, c, http.MethodPost, arrPath(svc), o, &added)
	return t.name(), added, err
}

func arrNames(names []string) string {
	const most = 25
	if len(names) > most {
		return strings.Join(names[:most], ", ") + fmt.Sprintf(" and %d more", len(names)-most)
	}
	return strings.Join(names, ", ")
}

// arrDone is the reply after adding. The hub writes it itself: at once, and with nothing made up.
func arrDone(added []aiItem, failed map[string]string, card *aiCard, rest int) string {
	var b strings.Builder
	if len(added) > 0 {
		names := []string{}
		for _, it := range added {
			names = append(names, it.Name)
		}
		fmt.Fprintf(&b, "Added %s and started looking for downloads: %s.", arrCount(added, true), arrNames(names))
	} else {
		b.WriteString("Nothing was added.")
	}
	for _, k := range sortedKeys(failed) {
		fmt.Fprintf(&b, "\n- Not added: %s. %s", k, failed[k])
	}
	left := []aiItem{}
	for _, it := range card.Items {
		if !it.On {
			left = append(left, it)
		}
	}
	if s := arrReply(left, rest, false, card.Level == "auto"); s != "" {
		b.WriteString("\n" + s)
	}
	return b.String()
}

// arrReply says what's already there and what wasn't added. alone: it's the whole answer. auto:
// nobody saw the card, so say how to get the uncertain ones.
func arrReply(left []aiItem, rest int, alone, auto bool) string {
	var have, none, look []string
	broken := ""
	for _, it := range left {
		switch it.State {
		case "have":
			have = append(have, it.Name)
		case "none":
			none = append(none, it.Name)
			if strings.HasPrefix(it.Note, arrBroken) {
				broken = it.Note
			}
		default:
			look = append(look, it.Name)
		}
	}
	if alone && len(left) == 1 && rest == 0 && broken == "" {
		if len(have) == 1 {
			return have[0] + " is already in your library (" + strings.TrimPrefix(left[0].Note, arrThere) + ")."
		}
		return "I couldn't find “" + left[0].Name + "”. Check the spelling, or send its IMDb link."
	}
	var out []string
	if len(have) > 0 {
		out = append(out, "- Already in your library: "+arrNames(have))
	}
	if len(none) > 0 {
		out = append(out, "- Not found: "+arrNames(none))
	}
	if broken != "" {
		out = append(out, "- "+broken)
	}
	if len(look) > 0 && auto {
		out = append(out, "- Not added, because I'm not sure which one you mean: "+arrNames(look)+". Send them with their year.")
	} else if len(look) > 0 {
		out = append(out, "- Left out: "+arrNames(look))
	}
	if rest > 0 {
		out = append(out, fmt.Sprintf("- The list goes on: the last %s weren't looked at. Send them in another message.", plural(rest, "title")))
	}
	return strings.Join(out, "\n")
}

const (
	arrBroken = "Couldn't look it up"
	arrThere  = "Already there, "
)

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// ---- looking things up ----

type arrPlace struct {
	svc, server string
	c           *ArrConn
}

// arrEach is Radarr and Sonarr, or the one that has this kind of title.
func (h *Hub) arrEach(kind, said string) []arrPlace {
	var out []arrPlace
	for _, k := range arrKinds {
		if s := h.arrServer(k.svc, said); s != nil && (kind == "" || kind == k.kind) {
			out = append(out, arrPlace{k.svc, s.ID, s.get(k.svc)})
		}
	}
	return out
}

// arrInLibrary finds a title in the library, best match first.
func (h *Hub) arrInLibrary(ctx context.Context, title, said string) ([]*arrTitle, map[string]arrPlace, error) {
	w, ok := arrWantOf(title, "")
	if !ok {
		return nil, nil, errors.New("which title?")
	}
	var exact, near []*arrTitle
	places := map[string]arrPlace{}
	for _, p := range h.arrEach(w.Kind, said) {
		lib, err := arrLibrary(ctx, p.svc, p.c)
		if err != nil {
			return nil, nil, err
		}
		places[p.svc] = p
		n := arrNorm(w.Title)
		for _, t := range lib {
			switch {
			case w.Full != w.Title && t.called(w.Full), t.called(w.Title) && (w.Year == 0 || w.Year == t.Year):
				exact = append(exact, t)
			case n != "" && strings.Contains(" "+arrNorm(t.Title)+" ", " "+n+" "):
				near = append(near, t)
			}
		}
	}
	if len(exact) > 0 {
		return exact, places, nil
	}
	return near, places, nil
}

func arrFind(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	said := strings.Join(aiCardOf(ctx).Said, " ")
	if a.str("title") == "" {
		var out []string
		for _, p := range h.arrEach("", said) {
			lib, err := arrLibrary(ctx, p.svc, p.c)
			if err != nil {
				return "", err
			}
			var size int64
			done, eps, all := 0, 0, 0
			for _, t := range lib {
				size += max(t.SizeOnDisk, t.Statistics.SizeOnDisk)
				if t.HasFile {
					done++
				}
				eps, all = eps+t.Statistics.EpisodeFileCount, all+t.Statistics.EpisodeCount
			}
			if p.svc == "radarr" {
				out = append(out, fmt.Sprintf("Movies: %d, %d downloaded, %s.", len(lib), done, sizeText(size)))
			} else {
				out = append(out, fmt.Sprintf("Shows: %d, %d of %d episodes downloaded, %s.", len(lib), eps, all, sizeText(size)))
			}
		}
		return strings.Join(out, "\n"), nil
	}
	ts, _, err := h.arrInLibrary(ctx, a.str("title"), said)
	if err != nil {
		return "", err
	}
	if len(ts) == 0 {
		return fmt.Sprintf("%q is not in the library. add_titles can add it.", a.str("title")), nil
	}
	var b strings.Builder
	for _, t := range ts[:min(10, len(ts))] {
		size := max(t.SizeOnDisk, t.Statistics.SizeOnDisk)
		fmt.Fprintf(&b, "- %s: %s", t.describe(), strings.TrimPrefix(t.state(), arrThere))
		if size > 0 {
			fmt.Fprintf(&b, ", %s", sizeText(size))
		}
		if at, err := time.Parse(time.RFC3339, t.NextAiring); err == nil {
			fmt.Fprintf(&b, ", next episode %s", at.Local().Format("Mon 2 Jan 15:04"))
		}
		b.WriteString(".\n")
	}
	if len(ts) > 10 {
		fmt.Fprintf(&b, "And %d more.\n", len(ts)-10)
	}
	return b.String(), nil
}

func arrDownloads(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	what := strings.ToLower(a.str("what"))
	var out []string
	var fail error
	for _, p := range h.arrEach("", strings.Join(aiCardOf(ctx).Said, " ")) {
		var ls []string
		var err error
		switch what {
		case "upcoming":
			ls, err = arrUpcoming(ctx, p)
		case "problems":
			var hs []struct{ Type, Message string }
			err = arrCall(ctx, p.svc, p.c, http.MethodGet, "/health", nil, &hs)
			for _, x := range hs {
				ls = append(ls, "- "+arrApp(p.svc)+" "+x.Type+": "+x.Message)
			}
		default:
			ls, err = arrQueue(ctx, p)
		}
		if err != nil {
			fail = err
			out = append(out, "- "+err.Error())
			continue
		}
		out = append(out, ls...)
	}
	if len(out) == 0 {
		return map[string]string{"upcoming": "Nothing comes out in the next 7 days.", "problems": "Radarr and Sonarr report no problems."}[what] +
			map[bool]string{true: "Nothing is downloading.", false: ""}[what != "upcoming" && what != "problems"], nil
	}
	if fail != nil && len(out) == 1 {
		return "", fail
	}
	return strings.Join(out, "\n"), nil
}

func arrQueue(ctx context.Context, p arrPlace) ([]string, error) {
	var q struct {
		TotalRecords int
		Records      []struct {
			Title, Status, Timeleft, TrackedDownloadStatus string
			Size, Sizeleft                                 float64
			Movie                                          *arrTitle
			Series                                         *arrTitle
			Episode                                        *struct{ SeasonNumber, EpisodeNumber int }
			StatusMessages                                 []struct {
				Title    string
				Messages []string
			}
		}
	}
	if err := arrCall(ctx, p.svc, p.c, http.MethodGet, "/queue?pageSize=30&includeMovie=true&includeSeries=true&includeEpisode=true", nil, &q); err != nil {
		return nil, err
	}
	var out []string
	for _, r := range q.Records {
		name := r.Title
		if r.Movie != nil && r.Movie.Title != "" {
			name = r.Movie.name()
		} else if r.Series != nil && r.Episode != nil {
			name = fmt.Sprintf("%s S%02dE%02d", r.Series.Title, r.Episode.SeasonNumber, r.Episode.EpisodeNumber)
		}
		l := fmt.Sprintf("- %s: %s, %s of %s", name, r.Status, pct(r.Size-r.Sizeleft, r.Size), sizeText(int64(r.Size)))
		if r.Timeleft != "" && r.Timeleft != "00:00:00" {
			l += ", " + r.Timeleft + " left"
		}
		if r.TrackedDownloadStatus == "warning" || r.TrackedDownloadStatus == "error" {
			for _, m := range r.StatusMessages {
				l += ". Problem: " + aiClip(strings.Join(append(m.Messages, ""), " "), 150)
				break
			}
		}
		out = append(out, l)
	}
	if q.TotalRecords > len(q.Records) {
		out = append(out, fmt.Sprintf("- and %d more in %s", q.TotalRecords-len(q.Records), arrApp(p.svc)))
	}
	return out, nil
}

func arrUpcoming(ctx context.Context, p arrPlace) ([]string, error) {
	now := time.Now()
	var es []struct {
		arrTitle
		Series                                     *arrTitle
		SeasonNumber, EpisodeNumber                int
		AirDateUtc                                 time.Time
		InCinemas, DigitalRelease, PhysicalRelease time.Time
	}
	q := fmt.Sprintf("/calendar?includeSeries=true&start=%s&end=%s", now.UTC().Format("2006-01-02"), now.AddDate(0, 0, 7).UTC().Format("2006-01-02"))
	if err := arrCall(ctx, p.svc, p.c, http.MethodGet, q, nil, &es); err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if p.svc == "sonarr" {
			if e.Series != nil {
				out = append(out, fmt.Sprintf("- %s: %s S%02dE%02d “%s”", e.AirDateUtc.Local().Format("Mon 2 Jan 15:04"), e.Series.Title, e.SeasonNumber, e.EpisodeNumber, e.Title))
			}
			continue
		}
		for _, d := range []struct {
			at time.Time
			as string
		}{{e.InCinemas, "in cinemas"}, {e.DigitalRelease, "out digitally"}, {e.PhysicalRelease, "out on disc"}} {
			if !d.at.IsZero() && d.at.After(now.AddDate(0, 0, -1)) && d.at.Before(now.AddDate(0, 0, 8)) {
				out = append(out, fmt.Sprintf("- %s: %s, %s", d.at.Local().Format("Mon 2 Jan"), e.name(), d.as))
				break
			}
		}
	}
	return out[:min(30, len(out))], nil
}

// ---- a title already in the library ----

func arrPrepTitle(ctx context.Context, h *Hub, a aiArgs) (string, string, error) {
	act := strings.ToLower(a.str("action"))
	ts, places, err := h.arrInLibrary(ctx, a.str("title"), strings.Join(aiCardOf(ctx).Said, " "))
	if err != nil {
		return "", "", err
	}
	if len(ts) == 0 {
		return "", "", fmt.Errorf("%q is not in the library. Use add_titles to add it", a.str("title"))
	}
	if len(ts) > 1 {
		names := []string{}
		for _, t := range ts[:min(8, len(ts))] {
			names = append(names, t.describe())
		}
		return "", "", fmt.Errorf("%q matches more than one: %s. Ask which one", a.str("title"), strings.Join(names, "; "))
	}
	t := ts[0]
	p := places[t.svc]
	a["_svc"], a["_server"], a["_id"], a["_name"], a["action"] = t.svc, p.server, strconv.Itoa(t.ID), t.name(), act
	switch act {
	case "search":
		return "Search again for " + t.name(), "", nil
	case "follow":
		return "Follow " + t.name() + ", so missing parts are downloaded", "", nil
	case "unfollow":
		return "Stop following " + t.name() + ". What's downloaded stays", "", nil
	case "remove":
		return "Remove " + t.name() + " from " + arrApp(t.svc) + ". Its files stay on the disk", "approve", nil
	}
	return "", "", errors.New("action must be search, follow, unfollow or remove")
}

func arrRunTitle(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	svc, id := a.str("_svc"), a.str("_id")
	c, err := h.arrdeck.find(a.str("_server"), svc)
	if err != nil {
		return "", err
	}
	n, err := strconv.Atoi(id)
	if err != nil || n <= 0 {
		return "", errors.New("that title is gone")
	}
	at := path.Join(arrPath(svc), strconv.Itoa(n))
	switch a.str("action") {
	case "search":
		cmd := map[string]any{"name": "MoviesSearch", "movieIds": []int{n}}
		if svc == "sonarr" {
			cmd = map[string]any{"name": "SeriesSearch", "seriesId": n}
		}
		if err := arrCall(ctx, svc, c, http.MethodPost, "/command", cmd, nil); err != nil {
			return "", err
		}
		return "Searching for " + a.str("_name") + " now.", nil
	case "follow", "unfollow":
		var o map[string]any
		if err := arrCall(ctx, svc, c, http.MethodGet, at, nil, &o); err != nil {
			return "", err
		}
		o["monitored"] = a.str("action") == "follow"
		if err := arrCall(ctx, svc, c, http.MethodPut, at, o, nil); err != nil {
			return "", err
		}
		return map[string]string{"follow": "Following ", "unfollow": "No longer following "}[a.str("action")] + a.str("_name") + ".", nil
	case "remove":
		if err := arrCall(ctx, svc, c, http.MethodDelete, at+"?deleteFiles=false", nil, nil); err != nil {
			return "", err
		}
		return "Removed " + a.str("_name") + ". Its files are still on the disk.", nil
	}
	return "", errors.New("unknown action")
}
