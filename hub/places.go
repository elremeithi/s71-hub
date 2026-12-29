package main

// Places: one list of locations for all your phones. Each has a name, a position or an address, what
// you want to remember about it, and files. The RaidPilot app on the phone shows the list, also
// without a connection, and starts the way there in Vela, Ungoogled Maps, Waze or any other map app
// that's on that phone.
//
// It is not the Timeline: nothing here says where you've been. Phones may read the list and add to it
// with their app's sign-in, because that is what it's for; changing and deleting takes the browser.
//
//	/config/places/places.json       the list
//	/config/places/files/<id>/<id>   the files, named by their number: their real names are in the list

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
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
	"unicode/utf8"
)

const (
	placesApp    = "places"
	plMost       = 5000
	plMostFiles  = 30 // for one place
	plMostFile   = 50 << 20
	plMostInAll  = 2 << 30
	plMostImport = 32 << 20
	plNear       = 25_000.0 // metres around a point that names are looked for
)

type plFile struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Size  int64     `json:"size"`
	Added time.Time `json:"added"`
}

type plPlace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Without a position there is an address, and the map app looks that up.
	Lat     *float64  `json:"lat,omitempty"`
	Lon     *float64  `json:"lon,omitempty"`
	Address string    `json:"address,omitempty"`
	About   string    `json:"about,omitempty"`
	Group   string    `json:"group,omitempty"`
	Icon    string    `json:"icon,omitempty"` // an emoji
	Star    bool      `json:"star,omitempty"`
	Mode    string    `json:"mode,omitempty"` // empty: by car; w: on foot; b: by bicycle
	App     string    `json:"app,omitempty"`  // the map app for this one, whatever the phone's own choice is
	Files   []plFile  `json:"files,omitempty"`
	Created time.Time `json:"created"`
	Changed time.Time `json:"changed"`
}

// plApps are the map apps one can be tied to; phones know them by the same names (Navigate.java).
var plApps = []string{"vela", "ungoogled", "waze", "google", "organic", "comaps", "osmand", "here", "magic"}

type Places struct {
	h      *Hub
	dir    string
	both   sync.Mutex // held while a change goes to the Timeline too (places_both.go)
	mu     sync.Mutex
	list   []*plPlace
	rev    int64
	broken error
	osm    string // where addresses are looked up
	short  func(host string) bool
	client *http.Client
	osmMu  sync.Mutex
	osmAt  time.Time
}

func newPlaces(h *Hub) *Places {
	p := &Places{h: h, dir: filepath.Join(h.cfg.ConfigDir, placesApp), osm: "https://nominatim.openstreetmap.org/search", short: plGoogle}
	p.client = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	p.reload()
	return p
}

func (p *Places) Enabled() bool { return p != nil && p.h.serviceOn(placesApp) }

func (p *Places) file() string { return filepath.Join(p.dir, "places.json") }

type plState struct {
	V    int        `json:"v"`
	Rev  int64      `json:"rev"`
	List []*plPlace `json:"places"`
}

// reload reads the list again, after a restore too.
func (p *Places) reload() {
	p.mu.Lock()
	defer p.mu.Unlock()
	var st plState
	b, err := os.ReadFile(p.file())
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	p.broken = nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		p.broken = fmt.Errorf("the list of places can't be read (%v), so nothing is changed: restore it from a backup", err)
	}
	p.list = slices.DeleteFunc(st.List, func(x *plPlace) bool { return x == nil || !rePlaceID.MatchString(x.ID) })
	if p.rev != 0 { // a phone that has the list from before a restore has to fetch it again
		st.Rev = p.next()
	}
	p.rev = st.Rev
}

func (p *Places) save() error {
	if p.broken != nil {
		return p.broken
	}
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return err
	}
	rev := p.next()
	b, err := json.MarshalIndent(plState{V: 1, Rev: rev, List: p.list}, "", " ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(p.file(), b, 0o600); err != nil {
		return err
	}
	p.rev = rev
	return nil
}

// next is the number of the list after a change: the time, so that a list from a backup never has
// the number of another one.
func (p *Places) next() int64 { return max(time.Now().UnixMilli(), p.rev+1) }

var (
	rePlaceID  = regexp.MustCompile(`^[0-9a-f]{12}$`)
	errNoPlace = errors.New("there is no such place any more")
)

func plID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func plLine(s string, most int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if hidden(r) {
			return ' '
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > most {
		s = strings.TrimSpace(string(r[:most]))
	}
	return s
}

// clean puts a place in order and says what's wrong with it.
func (x *plPlace) clean() error {
	x.Name, x.Address, x.Group = plLine(x.Name, 120), plLine(x.Address, 300), plLine(x.Group, 60)
	x.About = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(x.About, ""), "\r\n", "\n"))
	if utf8.RuneCountInString(x.About) > 20_000 {
		return errors.New("the description is too long (20,000 characters at most)")
	}
	if x.Name == "" {
		x.Name = x.Address
	}
	if x.Name == "" {
		return errors.New("give the place a name")
	}
	if x.Icon = strings.TrimSpace(x.Icon); len(x.Icon) > 40 || strings.ContainsFunc(x.Icon, func(r rune) bool { return r < 0x80 || r != 0x200d && hidden(r) }) {
		x.Icon = "" // emoji are made of several characters, joined by U+200D
	}
	if (x.Lat == nil) != (x.Lon == nil) {
		return errors.New("a position needs both numbers")
	}
	if x.Lat != nil {
		if !plOnEarth(*x.Lat, *x.Lon) {
			return errors.New("that's not a place on Earth")
		}
		la, lo := round6(*x.Lat), round6(*x.Lon)
		x.Lat, x.Lon = &la, &lo
	} else if x.Address == "" {
		return errors.New("pick where it is on the map, paste a link to it, or type its address")
	}
	if !slices.Contains([]string{"", "w", "b"}, x.Mode) {
		x.Mode = ""
	}
	if !slices.Contains(plApps, x.App) {
		x.App = ""
	}
	return nil
}

func plOnEarth(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 // false for NaN too
}

func (p *Places) find(id string) (int, *plPlace) {
	i := slices.IndexFunc(p.list, func(x *plPlace) bool { return x.ID == id })
	if i < 0 {
		return -1, nil
	}
	return i, p.list[i]
}

// same says whether a place is in the list already: the same name at the same spot.
func (p *Places) same(x *plPlace) bool {
	return slices.ContainsFunc(p.list, func(y *plPlace) bool {
		if !strings.EqualFold(x.Name, y.Name) {
			return false
		}
		// Keep new or conflicting details from another phone. A plain retry or
		// a less detailed copy of the same place adds nothing.
		if x.About != "" && x.About != y.About || x.Group != "" && x.Group != y.Group ||
			x.Address != "" && !strings.EqualFold(x.Address, y.Address) || x.Star && !y.Star ||
			x.Icon != "" && x.Icon != y.Icon || x.Mode != "" && x.Mode != y.Mode || x.App != "" && x.App != y.App {
			return false
		}
		if x.Lat == nil || y.Lat == nil {
			return x.Lat == nil && y.Lat == nil && strings.EqualFold(x.Address, y.Address)
		}
		return tlDist(*x.Lat, *x.Lon, *y.Lat, *y.Lon) < 60
	})
}

// add puts new places in the list, without those that are there already, and says how many.
func (p *Places) add(in []*plPlace) (added int, err error) {
	p.both.Lock()
	defer p.both.Unlock()
	added, err = p.addHere(in)
	if added > 0 {
		p.toTimeline(slices.DeleteFunc(slices.Clone(in), func(x *plPlace) bool { return x.ID == "" }))
	}
	return added, err
}

func (p *Places) addHere(in []*plPlace) (added int, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	was, now := p.list, time.Now().UTC().Truncate(time.Second)
	for _, x := range in {
		x.ID = ""
		if x.clean() != nil || p.same(x) {
			continue
		}
		if len(p.list) >= plMost {
			p.list = was
			return 0, fmt.Errorf("%d places at most", plMost)
		}
		x.ID, x.Files, x.Created, x.Changed = plID(), nil, now, now
		p.list = append(p.list[:len(p.list):len(p.list)], x)
		added++
	}
	if added == 0 {
		return 0, nil
	}
	if err := p.save(); err != nil {
		p.list = was
		return 0, err
	}
	return added, nil
}

func (p *Places) dropFiles(id string) { _ = os.RemoveAll(filepath.Join(p.dir, "files", id)) }

func (p *Places) used() (n int64) {
	for _, x := range p.list {
		for _, f := range x.Files {
			n += f.Size
		}
	}
	return n
}

func (p *Places) view() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	list := make([]plPlace, 0, len(p.list))
	for _, x := range p.list {
		y := *x
		y.Files = slices.Clone(x.Files)
		list = append(list, y)
	}
	slices.SortStableFunc(list, func(a, b plPlace) int {
		if a.Star != b.Star {
			if a.Star {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	out := map[string]any{"rev": p.rev, "places": list}
	if p.broken != nil {
		out["error"] = p.broken.Error()
	}
	return out
}

// ---------- files ----------

// plShown are the files a browser may show; all others are downloaded.
var plShown = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".pdf": "application/pdf"}

func plFileName(s string) string {
	s = strings.NewReplacer("/", "-", "\\", "-").Replace(s)
	s = strings.TrimLeft(plLine(s, 150), ".")
	return cmp.Or(strings.TrimSpace(s), "file")
}

func (p *Places) take(id, name string, body io.Reader) (*plFile, error) {
	room := func() error {
		_, x := p.find(id)
		switch {
		case x == nil:
			return errNoPlace
		case len(x.Files) >= plMostFiles:
			return fmt.Errorf("%d files for one place at most", plMostFiles)
		case p.used() >= plMostInAll:
			return fmt.Errorf("the files of all places are %s together, which is the most", bytesText(plMostInAll))
		}
		return p.broken
	}
	p.mu.Lock()
	err := room()
	p.mu.Unlock()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(p.dir, "files", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f := &plFile{ID: plID(), Name: plFileName(name), Added: time.Now().UTC().Truncate(time.Second)}
	to := filepath.Join(dir, f.ID)
	out, err := os.OpenFile(to+".part", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(out, io.LimitReader(body, plMostFile+1))
	if err == nil {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	switch {
	case err != nil:
	case n > plMostFile:
		err = fmt.Errorf("a file can be %s at most", bytesText(plMostFile))
	case n == 0:
		err = errors.New("that file is empty")
	default:
		err = os.Rename(to+".part", to)
	}
	if err != nil {
		os.Remove(to + ".part")
		return nil, err
	}
	f.Size = n
	p.mu.Lock()
	defer p.mu.Unlock()
	if err = room(); err == nil { // it may have been deleted meanwhile
		_, x := p.find(id)
		was := x.Files
		x.Files = append(slices.Clone(was), *f)
		if err = p.save(); err != nil {
			x.Files = was
		}
	}
	if err != nil {
		os.Remove(to)
		return nil, err
	}
	return f, nil
}

func (p *Places) send(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	var f *plFile
	if _, x := p.find(r.PathValue("id")); x != nil {
		if i := slices.IndexFunc(x.Files, func(f plFile) bool { return f.ID == r.PathValue("file") }); i >= 0 {
			c := x.Files[i]
			f = &c
		}
	}
	p.mu.Unlock()
	if f == nil {
		jsonErr(w, 404, errors.New("there is no such file any more"))
		return
	}
	in, err := os.Open(filepath.Join(p.dir, "files", r.PathValue("id"), f.ID))
	if err != nil {
		jsonErr(w, 404, errors.New("the file isn't there any more"))
		return
	}
	defer in.Close()
	hd := w.Header()
	how, typ := "attachment", "application/octet-stream"
	if t := plShown[strings.ToLower(filepath.Ext(f.Name))]; t != "" && r.URL.Query().Get("save") != "1" {
		how, typ = "inline", t
	}
	if typ != "application/pdf" { // Chrome's own viewer doesn't work in a sandbox
		hd.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	hd.Set("Content-Type", typ)
	hd.Set("Content-Disposition", mime.FormatMediaType(how, map[string]string{"filename": f.Name}))
	hd.Set("Cache-Control", "private, max-age=604800")
	http.ServeContent(w, r, "", f.Added, in)
}

// ---------- finding ----------

type plHit struct {
	Name    string  `json:"name"`
	Address string  `json:"address,omitempty"`
	Kind    string  `json:"kind,omitempty"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Metres  int     `json:"m,omitempty"`
}

// nearby looks for a name in the lists of shops and places the Timeline has here, around a point.
func (p *Places) nearby(q string, lat, lon float64) []plHit {
	if p.h.timeline == nil || p.h.timeline.names == nil {
		return nil
	}
	words := strings.Fields(strings.ToLower(q))
	var out []plHit
	for _, n := range p.h.timeline.names.within(lat, lon, plNear) { // the nearest first
		all := strings.ToLower(n.Name + " " + n.Other + " " + n.Kind)
		if slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(all, w) }) {
			continue
		}
		if out = append(out, plHit{Name: n.Name, Address: n.Other, Kind: n.Kind, Lat: n.Lat, Lon: n.Lon, Metres: n.Metres}); len(out) == 30 {
			break
		}
	}
	return out
}

// onOSM asks OpenStreetMap for a name or an address. Only when you press that button: what you
// typed goes there, with the whole degree you're looking at, never where you are.
func (p *Places) onOSM(ctx context.Context, q string, near *[2]float64, lang string) ([]plHit, error) {
	p.osmMu.Lock() // one at a time and no more than one a second, as they ask
	defer p.osmMu.Unlock()
	if d := time.Second - time.Since(p.osmAt); d > 0 {
		time.Sleep(d)
	}
	p.osmAt = time.Now()
	v := url.Values{"q": {q}, "format": {"jsonv2"}, "limit": {"10"}}
	if near != nil {
		la, lo := float64(int(near[0])), float64(int(near[1]))
		v.Set("viewbox", fmt.Sprintf("%g,%g,%g,%g", lo-1, la+1, lo+1, la-1))
	}
	req, err := http.NewRequestWithContext(ctx, "GET", p.osm+"?"+v.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "RaidPilot (self-hosted, https://github.com/elremeithi/s71-hub)")
	req.Header.Set("Accept-Language", cmp.Or(lang, "en"))
	res, err := p.client.Do(req)
	if err != nil {
		return nil, errors.New("OpenStreetMap can't be reached now")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("OpenStreetMap didn't answer (%d): try again in a minute", res.StatusCode)
	}
	var in []struct {
		Lat, Lon, Name, Type string
		Show                 string `json:"display_name"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&in); err != nil {
		return nil, errors.New("OpenStreetMap's answer can't be read")
	}
	out := []plHit{}
	for _, x := range in {
		la, e1 := strconv.ParseFloat(x.Lat, 64)
		lo, e2 := strconv.ParseFloat(x.Lon, 64)
		if e1 != nil || e2 != nil || !plOnEarth(la, lo) {
			continue
		}
		name := cmp.Or(x.Name, strings.SplitN(x.Show, ",", 2)[0])
		h := plHit{Name: plLine(name, 120), Address: plLine(x.Show, 300), Kind: strings.ReplaceAll(plLine(x.Type, 40), "_", " "), Lat: round6(la), Lon: round6(lo)}
		if h.Kind == "yes" {
			h.Kind = ""
		}
		out = append(out, h)
	}
	return out, nil
}

// ---------- the calls ----------

func (p *Places) routes(mux *http.ServeMux) {
	on := func(pattern string, fn func(w http.ResponseWriter, r *http.Request, s *Session)) {
		mux.HandleFunc(pattern, p.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !p.Enabled() {
				jsonErr(w, 404, errors.New("Places is switched off: Settings, Services"))
				return
			}
			fn(w, r, s)
		}))
	}
	fail := func(w http.ResponseWriter, err error) {
		code := 400
		if errors.Is(err, errNoPlace) {
			code = 404
		}
		jsonErr(w, code, err)
	}
	// The phones fetch the list with the number of the one they have.
	on("GET /api/places", func(w http.ResponseWriter, r *http.Request, s *Session) {
		v := p.view()
		if rev := r.URL.Query().Get("rev"); rev != "" && rev == fmt.Sprint(v["rev"]) {
			writeJSON(w, 200, map[string]any{"rev": v["rev"], "same": true})
			return
		}
		if !s.App {
			st := TimelineState{}
			if t := p.h.timeline; t != nil {
				st = t.settings()
				v["timeline"] = t.Enabled()
			}
			v["names"], v["tileUrl"], v["attribution"], v["customTiles"] = len(st.Names), cmp.Or(st.TileURL, tlDefaultTiles), cmp.Or(st.Attribution, tlDefaultAttr), st.TileURL != ""
		}
		writeJSON(w, 200, v)
	})
	on("POST /api/places", func(w http.ResponseWriter, r *http.Request, s *Session) {
		x := &plPlace{}
		if err := readJSON(r, x); err != nil {
			fail(w, err)
			return
		}
		if err := x.clean(); err != nil {
			fail(w, err)
			return
		}
		n, err := p.add([]*plPlace{x})
		if err != nil {
			fail(w, err)
			return
		}
		if n == 0 {
			jsonErr(w, 409, fmt.Errorf("%s is in the list already", x.Name))
			return
		}
		L.Infof(placesApp, "%s added a place", who(s))
		writeJSON(w, 200, x)
	})
	on("PUT /api/places/{id}", func(w http.ResponseWriter, r *http.Request, _ *Session) {
		in := &plPlace{}
		if err := readJSON(r, in); err != nil {
			fail(w, err)
			return
		}
		if err := in.clean(); err != nil {
			fail(w, err)
			return
		}
		p.both.Lock()
		defer p.both.Unlock()
		p.mu.Lock()
		i, x := p.find(r.PathValue("id"))
		if x == nil {
			p.mu.Unlock()
			fail(w, errNoPlace)
			return
		}
		in.ID, in.Files, in.Created, in.Changed = x.ID, x.Files, x.Created, time.Now().UTC().Truncate(time.Second)
		p.list[i] = in
		if err := p.save(); err != nil {
			p.list[i] = x
			p.mu.Unlock()
			jsonErr(w, 500, err)
			return
		}
		p.mu.Unlock()
		p.toTimeline([]*plPlace{in})
		writeJSON(w, 200, in)
	})
	on("DELETE /api/places/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) {
		p.both.Lock()
		defer p.both.Unlock()
		p.mu.Lock()
		i, x := p.find(r.PathValue("id"))
		if x == nil {
			p.mu.Unlock()
			fail(w, errNoPlace)
			return
		}
		was := p.list
		p.list = slices.Delete(slices.Clone(was), i, i+1)
		if err := p.save(); err != nil {
			p.list = was
			p.mu.Unlock()
			jsonErr(w, 500, err)
			return
		}
		p.dropFiles(x.ID)
		p.mu.Unlock()
		p.toTimeline(nil, x.ID)
		L.Infof(placesApp, "%s deleted a place", who(s))
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	on("POST /api/places/{id}/files", func(w http.ResponseWriter, r *http.Request, _ *Session) {
		if r.ContentLength > plMostFile {
			fail(w, fmt.Errorf("a file can be %s at most", bytesText(plMostFile)))
			return
		}
		f, err := p.take(r.PathValue("id"), r.URL.Query().Get("name"), r.Body)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, f)
	})
	on("GET /api/places/{id}/files/{file}", func(w http.ResponseWriter, r *http.Request, _ *Session) { p.send(w, r) })
	on("DELETE /api/places/{id}/files/{file}", func(w http.ResponseWriter, r *http.Request, _ *Session) {
		p.mu.Lock()
		defer p.mu.Unlock()
		_, x := p.find(r.PathValue("id"))
		if x == nil {
			fail(w, errNoPlace)
			return
		}
		was := x.Files
		x.Files = slices.DeleteFunc(slices.Clone(was), func(f plFile) bool { return f.ID == r.PathValue("file") })
		if len(x.Files) == len(was) {
			jsonErr(w, 404, errors.New("there is no such file any more"))
			return
		}
		if err := p.save(); err != nil {
			x.Files = was
			jsonErr(w, 500, err)
			return
		}
		os.Remove(filepath.Join(p.dir, "files", x.ID, r.PathValue("file"))) // a name that was in the list
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	// What was pasted: numbers, or a link from a map app.
	on("POST /api/places/read", func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct{ Text string }
		if err := readJSON(r, &in); err != nil {
			fail(w, err)
			return
		}
		at, err := p.read(r.Context(), in.Text)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, at)
	})
	on("GET /api/places/search", func(w http.ResponseWriter, r *http.Request, _ *Session) {
		v := r.URL.Query()
		q := plLine(v.Get("q"), 200)
		if utf8.RuneCountInString(q) < 2 {
			writeJSON(w, 200, map[string]any{"found": []plHit{}})
			return
		}
		var near *[2]float64
		la, e1 := strconv.ParseFloat(v.Get("lat"), 64)
		lo, e2 := strconv.ParseFloat(v.Get("lon"), 64)
		if e1 == nil && e2 == nil && plOnEarth(la, lo) {
			near = &[2]float64{la, lo}
		}
		var found []plHit
		var err error
		if v.Get("osm") == "1" {
			found, err = p.onOSM(r.Context(), q, near, plLine(r.Header.Get("Accept-Language"), 100))
		} else if near != nil {
			found = p.nearby(q, la, lo)
		}
		if err != nil {
			jsonErr(w, 502, err)
			return
		}
		writeJSON(w, 200, map[string]any{"found": append([]plHit{}, found...)})
	})
	on("POST /api/places/import", func(w http.ResponseWriter, r *http.Request, s *Session) {
		b, err := io.ReadAll(io.LimitReader(r.Body, plMostImport+1))
		if err == nil && len(b) > plMostImport {
			err = fmt.Errorf("that file is too big (%s at most)", bytesText(plMostImport))
		}
		var in []*plPlace
		if err == nil {
			in, err = plImport(r.URL.Query().Get("name"), b)
		}
		n := 0
		if err == nil {
			n, err = p.add(in)
		}
		if err != nil {
			fail(w, err)
			return
		}
		blind := 0
		for _, x := range in {
			if x.Lat == nil && x.ID != "" {
				blind++
			}
		}
		L.Infof(placesApp, "%s brought in %d places from a file", who(s), n)
		writeJSON(w, 200, map[string]any{"read": len(in), "added": n, "noPosition": blind})
	})
	on("GET /api/places/export/{ext}", func(w http.ResponseWriter, r *http.Request, _ *Session) {
		p.mu.Lock()
		list := slices.Clone(p.list)
		p.mu.Unlock()
		b, typ := plExport(r.PathValue("ext"), list)
		if b == nil {
			jsonErr(w, 404, errors.New("not found"))
			return
		}
		w.Header().Set("Content-Type", typ)
		w.Header().Set("Content-Disposition", `attachment; filename="places.`+r.PathValue("ext")+`"`)
		_, _ = w.Write(b)
	})
}
