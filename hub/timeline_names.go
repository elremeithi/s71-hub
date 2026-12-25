package main

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// The names of shops, offices and other places, to name a stay with what is really there.
//
// They come from Overture Maps, an open collection, as one file per country that
// placenames/build.py makes on GitHub. The owner picks the countries, and the hub fetches each
// whole file, so that looking up a name happens here alone: nobody is asked what is at a place
// you've been to.

const (
	namesURL     = "https://github.com/elremeithi/s71-hub/releases/download/places/"
	namesMaxFile = 700 << 20
	namesReach   = 150.0 // metres: how far from a stay a name may be. Indoors a phone is often this wrong
)

// tlName is a name for a spot, and where it is from.
type tlName struct {
	Name   string  `json:"name"`
	Other  string  `json:"other,omitempty"` // the same in another script
	Kind   string  `json:"kind,omitempty"`  // "coffee shop"
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Metres int     `json:"m"`
	From   string  `json:"from,omitempty"` // the map app it was sent from; empty: Overture Maps
}

// nameIndex is the list of countries there are files for.
type nameIndex struct {
	V         int           `json:"v"`
	Countries []nameCountry `json:"countries"`
}

type nameCountry struct {
	ID     string `json:"id"` // AE
	Count  int    `json:"count"`
	Size   int64  `json:"size"`
	Made   string `json:"made"` // the date of Overture's release
	SHA256 string `json:"sha256"`
}

// nameFile is one country's file: a line of JSON, which says where each square's names are, and
// after it the squares, each packed on its own. Only the squares around a spot are ever read.
type nameFile struct {
	path  string
	start int64               // where the squares begin
	V     int                 `json:"v"`
	ID    string              `json:"id"`
	Made  string              `json:"made"`
	Count int                 `json:"count"`
	Cell  float64             `json:"cell"`  // a square's side, in degrees
	Cells map[string][2]int64 `json:"cells"` // "row,column" -> where it is and how long
}

type placeNames struct {
	t     *Timeline
	dir   string
	url   string
	mu    sync.Mutex
	files map[string]*nameFile
	index nameIndex
	when  time.Time // the index was fetched
	busy  map[string]bool
	err   string
}

func newPlaceNames(t *Timeline) *placeNames {
	n := &placeNames{t: t, dir: filepath.Join(t.h.cfg.ConfigDir, "place-names"), url: namesURL, files: map[string]*nameFile{}, busy: map[string]bool{}}
	for _, id := range t.settings().Names {
		if f, err := openNames(n.file(id)); err == nil {
			n.files[id] = f
		}
	}
	return n
}

var reCountry = regexp.MustCompile(`^[A-Z]{2}$`)

func (n *placeNames) file(id string) string {
	return filepath.Join(n.dir, strings.ToLower(id)+".names")
}

func openNames(path string) (*nameFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head, err := bufio.NewReaderSize(io.LimitReader(f, 64<<20), 1<<16).ReadBytes('\n')
	if err != nil {
		return nil, errors.New("not a file of place names")
	}
	out := &nameFile{path: path, start: int64(len(head))}
	if err := json.Unmarshal(head, out); err != nil || out.V != 1 || out.Cell < 0.001 || out.Cell > 1 || !reCountry.MatchString(out.ID) || len(out.Cells) == 0 {
		return nil, errors.New("not a file of place names")
	}
	return out, nil
}

// near reads the names within reach metres of a point, nearest first.
func (f *nameFile) near(lat, lon, reach float64) []tlName {
	r, err := os.Open(f.path)
	if err != nil {
		return nil
	}
	defer r.Close()
	dy := reach / 111_000
	dx := dy / math.Max(0.05, math.Cos(lat*math.Pi/180))
	cell := func(v float64) int { return int(math.Floor(v / f.Cell)) }
	var out []tlName
	for y := cell(lat - dy); y <= cell(lat+dy); y++ {
		for x := cell(lon - dx); x <= cell(lon+dx); x++ {
			at, ok := f.Cells[strconv.Itoa(y)+","+strconv.Itoa(x)]
			if !ok || at[1] <= 0 || at[1] > 32<<20 {
				continue
			}
			z, err := gzip.NewReader(io.NewSectionReader(r, f.start+at[0], at[1]))
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(io.LimitReader(z, 64<<20))
			for sc.Scan() { // lat, lon (in 1/100000 degree), kind, name, other name
				p := strings.SplitN(sc.Text(), "\t", 5)
				if len(p) != 5 || p[3] == "" {
					continue
				}
				la, e1 := strconv.Atoi(p[0])
				lo, e2 := strconv.Atoi(p[1])
				if e1 != nil || e2 != nil {
					continue
				}
				v := tlName{Name: p[3], Other: p[4], Kind: strings.ReplaceAll(p[2], "_", " "), Lat: float64(la) / 1e5, Lon: float64(lo) / 1e5}
				if d := tlDist(lat, lon, v.Lat, v.Lon); d <= reach {
					v.Metres = int(math.Round(d))
					out = append(out, v)
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b tlName) int { return cmp.Compare(a.Metres, b.Metres) })
	return out
}

func (n *placeNames) near(lat, lon float64) []tlName {
	n.mu.Lock()
	files := make([]*nameFile, 0, len(n.files))
	for _, f := range n.files {
		files = append(files, f)
	}
	n.mu.Unlock()
	var out []tlName
	for _, f := range files {
		out = append(out, f.near(lat, lon, namesReach)...)
	}
	slices.SortStableFunc(out, func(a, b tlName) int { return cmp.Compare(a.Metres, b.Metres) })
	return out
}

func (n *placeNames) get(ctx context.Context, name string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", n.url+name, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errors.New("GitHub, where the place names are, can't be reached")
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("the place names can't be fetched (%d)", res.StatusCode)
	}
	return res, nil
}

// look fetches the list of countries, at most once an hour.
func (n *placeNames) look(ctx context.Context) error {
	n.mu.Lock()
	fresh := time.Since(n.when) < time.Hour
	n.mu.Unlock()
	if fresh {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := n.get(ctx, "index.json")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var x nameIndex
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&x); err != nil || x.V != 1 || len(x.Countries) == 0 {
		return errors.New("the list of place names can't be read")
	}
	x.Countries = slices.DeleteFunc(x.Countries, func(c nameCountry) bool { return !reCountry.MatchString(c.ID) })
	n.mu.Lock()
	n.index, n.when = x, time.Now()
	n.mu.Unlock()
	return nil
}

// refresh fetches the files of the chosen countries that are missing or have a newer one, and
// removes those of countries no longer chosen.
func (n *placeNames) refresh(ctx context.Context) error {
	want := n.t.settings().Names
	n.mu.Lock()
	for id := range n.files {
		if !slices.Contains(want, id) {
			delete(n.files, id)
			_ = os.Remove(n.file(id))
		}
	}
	n.mu.Unlock()
	if len(want) == 0 {
		return nil
	}
	if err := n.look(ctx); err != nil {
		return err
	}
	var errs []error
	for _, id := range want {
		n.mu.Lock()
		have := n.files[id]
		i := slices.IndexFunc(n.index.Countries, func(c nameCountry) bool { return c.ID == id })
		var c nameCountry
		if i >= 0 {
			c = n.index.Countries[i]
		}
		skip := n.busy[id] || i < 0 || have != nil && have.Made >= c.Made
		if !skip {
			n.busy[id] = true
		}
		n.mu.Unlock()
		if skip {
			continue
		}
		f, err := n.fetch(ctx, c)
		n.mu.Lock()
		delete(n.busy, id)
		if err == nil {
			n.files[id] = f
		}
		n.mu.Unlock()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		L.Infof("timeline", "place names for %s: %d, of %s", id, f.Count, f.Made)
	}
	return errors.Join(errs...)
}

func (n *placeNames) fetch(ctx context.Context, c nameCountry) (*nameFile, error) {
	if c.Size <= 0 || c.Size > namesMaxFile {
		return nil, fmt.Errorf("the place names for %s are too large", c.ID)
	}
	if err := os.MkdirAll(n.dir, 0o700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	res, err := n.get(ctx, strings.ToLower(c.ID)+".names")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	tmp := n.file(c.ID) + ".new"
	w, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp)
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(w, sum), io.LimitReader(res.Body, c.Size+1))
	if err = errors.Join(err, w.Close()); err != nil {
		return nil, fmt.Errorf("the place names for %s didn't arrive whole", c.ID)
	}
	if hex.EncodeToString(sum.Sum(nil)) != c.SHA256 {
		return nil, fmt.Errorf("the place names for %s arrived damaged, or a new list is just being put up: try again later", c.ID)
	}
	if f, err := openNames(tmp); err != nil || f.ID != c.ID {
		return nil, fmt.Errorf("the place names for %s can't be read", c.ID)
	}
	if err := os.Rename(tmp, n.file(c.ID)); err != nil {
		return nil, err
	}
	return openNames(n.file(c.ID))
}

// update runs refresh and remembers what went wrong, for the page.
func (n *placeNames) update(ctx context.Context) {
	err := n.refresh(ctx)
	n.mu.Lock()
	n.err = ""
	if err != nil {
		n.err = err.Error()
		L.Warnf("timeline", "place names: %v", err)
	}
	n.mu.Unlock()
	n.t.mu.Lock()
	n.t.cache = map[string]*tlDay{} // the days show what may be there
	n.t.mu.Unlock()
}

func (n *placeNames) view(ctx context.Context) map[string]any {
	err := n.look(ctx)
	n.mu.Lock()
	defer n.mu.Unlock()
	type row struct {
		nameCountry
		On   bool   `json:"on"`
		Here int    `json:"here"` // how many names are here
		Of   string `json:"of,omitempty"`
		Busy bool   `json:"busy,omitempty"`
	}
	want := n.t.settings().Names
	rows := []row{}
	add := func(c nameCountry) {
		r := row{nameCountry: c, On: slices.Contains(want, c.ID), Busy: n.busy[c.ID]}
		if f := n.files[c.ID]; f != nil {
			r.Here, r.Of = f.Count, f.Made
		}
		rows = append(rows, r)
	}
	for _, c := range n.index.Countries {
		add(c)
	}
	for _, id := range want { // chosen, but the list can't be reached now
		if !slices.ContainsFunc(rows, func(r row) bool { return r.ID == id }) {
			add(nameCountry{ID: id})
		}
	}
	problem := n.err
	if err != nil {
		problem = err.Error()
	}
	return map[string]any{"countries": rows, "problem": problem}
}

// ---------- suggestions from the phone's map app ----------

// tlHint is a place that a map app on the phone knows: shared to RaidPilot, or from its saved
// places. Apps can only add these; what they're for is decided on the page.
type tlHint struct {
	Name string  `json:"name"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	From string  `json:"from,omitempty"` // "Vela Maps"
	At   int64   `json:"at,omitempty"`   // when it was sent, ms
}

const tlMaxHints = 5000

func placeText(s string, most int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 { // and marks that turn text around
			return ' '
		}
		return r
	}, s))
	if r := []rune(s); len(r) > most {
		s = strings.TrimSpace(string(r[:most]))
	}
	return s
}

func (t *Timeline) hintsFile() string { return filepath.Join(t.dir, "suggestions.json") }

// addHints keeps the places a phone sent, and says how many it could use: not how many are new,
// as that would tell what's here.
func (t *Timeline) addHints(in []tlHint) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	key := func(h tlHint) string {
		return strings.ToLower(h.Name) + "|" + strconv.FormatFloat(h.Lat, 'f', 4, 64) + "|" + strconv.FormatFloat(h.Lon, 'f', 4, 64)
	}
	have := map[string]bool{}
	for _, h := range t.hints {
		have[key(h)] = true
	}
	added, used := 0, 0
	for _, h := range in {
		h.Name, h.From, h.At = placeText(h.Name, 100), placeText(h.From, 40), time.Now().UnixMilli()
		if h.Name == "" || math.IsNaN(h.Lat) || math.IsNaN(h.Lon) || math.Abs(h.Lat) > 90 || math.Abs(h.Lon) > 180 || h.Lat == 0 && h.Lon == 0 {
			continue
		}
		used++
		h.Lat, h.Lon = round6(h.Lat), round6(h.Lon)
		if k := key(h); !have[k] {
			have[k] = true
			t.hints = append(t.hints, h)
			added++
		}
	}
	if added == 0 {
		return used, nil
	}
	if n := len(t.hints); n > tlMaxHints {
		t.hints = slices.Clone(t.hints[n-tlMaxHints:])
	}
	t.cache = map[string]*tlDay{}
	return used, writeFileAtomic(t.hintsFile(), mustJSON(map[string]any{"places": t.hints}), 0o600)
}

// guesses are names for a spot: first what your own map app says is there, then what the open
// collection has, nearest first. They stay suggestions until you pick one.
func (t *Timeline) guesses(lat, lon float64, most int) []tlName {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.guessesLocked(lat, lon, most)
}

func (t *Timeline) guessesLocked(lat, lon float64, most int) []tlName {
	var own []tlName
	for _, h := range t.hints {
		if d := tlDist(lat, lon, h.Lat, h.Lon); d <= namesReach {
			own = append(own, tlName{Name: h.Name, Lat: h.Lat, Lon: h.Lon, Metres: int(math.Round(d)), From: cmp.Or(h.From, "your phone")})
		}
	}
	slices.SortStableFunc(own, func(a, b tlName) int { return cmp.Compare(a.Metres, b.Metres) })
	out := []tlName{}
	seen := map[string]bool{}
	for _, v := range append(own, t.names.near(lat, lon)...) {
		if k := strings.ToLower(v.Name); !seen[k] && len(out) < most {
			seen[k] = true
			out = append(out, v)
		}
	}
	return out
}

// ---------- to the map app ----------

// placesVela is a list in the form Vela Maps itself writes, with your visits in each place's note.
// Vela passes over a list it has already, by its id, so each download is a list of its own.
func placesVela(ps []*tlVisits, now time.Time, loc *time.Location) []byte {
	type place struct {
		ID   string  `json:"id"`
		Name string  `json:"name"`
		Lat  float64 `json:"lat"`
		Lng  float64 `json:"lng"`
		Note string  `json:"note,omitempty"`
	}
	list := struct {
		ID          string  `json:"id"`
		Name        string  `json:"name"`
		Icon        string  `json:"icon"`
		Color       int64   `json:"color"`
		Description string  `json:"description"`
		Places      []place `json:"places"`
	}{ID: "list:raidpilot:" + strconv.FormatInt(now.Unix(), 36), Name: "RaidPilot, " + now.In(loc).Format("2 Jan 2006"), Icon: "bookmark", Color: 0xFFFF8C2F,
		Description: "Your named places from RaidPilot's Timeline.", Places: []place{}}
	for _, p := range ps {
		x := place{ID: "raidpilot:" + p.ID, Name: p.Name, Lat: p.Lat, Lng: p.Lon}
		if p.Count > 0 {
			x.Note = fmt.Sprintf("%s, last on %s", plural(p.Count, "visit"), time.UnixMilli(p.Last).In(loc).Format("2 Jan 2006"))
		}
		list.Places = append(list.Places, x)
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode([]any{list})
	return b.Bytes()
}

// ---------- routes ----------

func (t *Timeline) namesRoutes(mux *http.ServeMux, api func(func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc, download func(http.ResponseWriter, string, string, []byte)) {
	point := func(r *http.Request) (float64, float64, error) {
		lat, e1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
		lon, e2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
		if e1 != nil || e2 != nil || !(math.Abs(lat) <= 90 && math.Abs(lon) <= 180) {
			return 0, 0, errors.New("that's not a place on Earth")
		}
		return lat, lon, nil
	}
	mux.HandleFunc("GET /api/timeline/visits", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		writeJSON(w, 200, t.visitsView())
	}))
	// The times at one place (?id=) or at a spot without a name (?lat=&lon=).
	mux.HandleFunc("GET /api/timeline/visits/at", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		id := r.URL.Query().Get("id")
		var lat, lon float64
		if id == "" {
			var err error
			if lat, lon, err = point(r); err != nil {
				jsonErr(w, 400, err)
				return
			}
		}
		res, err := t.visitsTo(id, lat, lon)
		if err != nil {
			jsonErr(w, 404, err)
			return
		}
		writeJSON(w, 200, res)
	}))
	mux.HandleFunc("GET /api/timeline/names", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		lat, lon, err := point(r)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"names": t.guesses(lat, lon, 15), "countries": len(t.settings().Names)})
	}))
	mux.HandleFunc("GET /api/timeline/names/countries", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		writeJSON(w, 200, t.names.view(r.Context()))
	}))
	mux.HandleFunc("PUT /api/timeline/names/countries", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		if t.h.main != nil {
			jsonErr(w, 403, errOwnerSets)
			return
		}
		var in struct {
			Countries []string `json:"countries"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		slices.Sort(in.Countries)
		in.Countries = slices.Compact(in.Countries)
		if len(in.Countries) > 40 || slices.ContainsFunc(in.Countries, func(c string) bool { return !reCountry.MatchString(c) }) {
			jsonErr(w, 400, errors.New("pick up to 40 countries from the list"))
			return
		}
		if err := t.h.store.Update(func(st *State) error { st.Timeline.Names = in.Countries; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		go t.names.update(context.Background())
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	// The phone sends what its map app knows: {"places": [{name, lat, lon, from?}]}.
	mux.HandleFunc("POST /api/timeline/suggestions", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Places []tlHint `json:"places"`
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, tlMaxBody+1))
		if err != nil || len(body) > tlMaxBody || json.Unmarshal(body, &in) != nil || len(in.Places) > tlMaxHints {
			jsonErr(w, 400, fmt.Errorf("that's not a list of at most %d places", tlMaxHints))
			return
		}
		n, err := t.addHints(in.Places)
		if err != nil {
			jsonErr(w, 500, errors.New("the hub couldn't save the places"))
			return
		}
		writeJSON(w, 200, map[string]any{"taken": n})
	}))
	mux.HandleFunc("DELETE /api/timeline/suggestions", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		t.mu.Lock()
		t.hints, t.cache = nil, map[string]*tlDay{}
		err := os.Remove(t.hintsFile())
		t.mu.Unlock()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("GET /api/timeline/places.vela.json", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		t.mu.Lock()
		places, _ := t.visitsLocked()
		t.mu.Unlock()
		download(w, "raidpilot-vela-lists.json", "application/json", placesVela(places, time.Now(), tlZone(r.URL.Query().Get("tz"))))
	}))
}
