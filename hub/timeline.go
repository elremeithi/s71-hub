package main

// Timeline: a location history of your own, instead of Google's. The Shelf phone app records
// where the phone is and sends the points here in batches; the Timeline page shows each day on
// a map, with the stays (timeline_stays.go) and trips worked out from them. A stay can be saved
// as a named place; later stays inside it get its name. Places export as GPX, KML and GeoJSON
// (bookmark files Organic Maps, OsmAnd, Vela Maps and others import) and each has geo:,
// OpenStreetMap and Organic Maps links.
//
// Privacy: points stay on the hub and are only shown to the signed-in owner. Days can be deleted
// one by one or all at once, and old days can be dropped after a set time (kept forever unless
// changed). The map pictures come from the tile server set on the page (OpenStreetMap unless
// changed): it sees the areas you look at, never your points.
//
// Kept in /config/timeline: days/YYYY-MM-DD.json (one file of points per day, by UTC date),
// places.json, suggestions.json (names the phone's map app sent, timeline_names.go) and
// status.json.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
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
	"unicode/utf8"
)

const (
	tlMaxBody      = 2 << 20 // one upload
	tlMaxBatch     = 5000    // points in one upload
	tlMaxPerDay    = 100_000 // points kept for one day
	tlFillGap      = 90_000  // ms: points brought in later don't go this near to the others
	tlMaxPlaces    = plMost  // the same places as in Places (places_both.go)
	tlRadius       = 100     // metres, of a place nobody gave a size
	tlDefaultTiles = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"
	tlDefaultAttr  = "© OpenStreetMap contributors"
)

// TimelineState: the settings, kept with the hub's other settings.
type TimelineState struct {
	TileURL     string `json:"tileUrl,omitempty"`
	Attribution string `json:"attribution,omitempty"`
	KeepDays    int    `json:"keepDays,omitempty"`    // 0: forever
	StayRadius  int    `json:"stayRadius,omitempty"`  // metres, 100 unless set
	StayMinutes int    `json:"stayMinutes,omitempty"` // 10 unless set
	// Names: the countries whose place names are kept here (timeline_names.go).
	Names []string `json:"names,omitempty"`
	// NoAuto: a stay without an answer is only offered names, and gets none by itself.
	NoAuto bool `json:"noAuto,omitempty"`
}

var tlKeepChoices = []int{0, 30, 90, 180, 365, 730, 1825}

func (s TimelineState) radius() float64 { return float64(cmp.Or(s.StayRadius, 100)) }
func (s TimelineState) minStay() time.Duration {
	return time.Duration(cmp.Or(s.StayMinutes, 10)) * time.Minute
}

// tlPoint is one recorded location. On disk: [t, lat, lon, acc, speed, alt, battery], with null
// for what the phone didn't send.
type tlPoint struct {
	T    int64 // ms since 1970, UTC
	Lat  float64
	Lon  float64
	Acc  float64 // metres
	Spd  *float64
	Alt  *float64
	Bat  *int
	Via  string // the map app that led the way then, if any
	Fill bool   // brought in later from that app, for times the phone didn't record itself
}

func (p tlPoint) MarshalJSON() ([]byte, error) {
	a := []any{p.T, round6(p.Lat), round6(p.Lon), math.Round(p.Acc*10) / 10, p.Spd, p.Alt, p.Bat}
	if p.Via != "" || p.Fill {
		a = append(a, p.Via)
	}
	if p.Fill {
		a = append(a, 1)
	}
	return json.Marshal(a)
}

func (p *tlPoint) UnmarshalJSON(b []byte) error {
	var a []json.RawMessage
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	if len(a) < 4 {
		return errors.New("short point")
	}
	_ = json.Unmarshal(a[0], &p.T)
	_ = json.Unmarshal(a[1], &p.Lat)
	_ = json.Unmarshal(a[2], &p.Lon)
	_ = json.Unmarshal(a[3], &p.Acc)
	if len(a) > 4 {
		_ = json.Unmarshal(a[4], &p.Spd)
	}
	if len(a) > 5 {
		_ = json.Unmarshal(a[5], &p.Alt)
	}
	if len(a) > 6 {
		_ = json.Unmarshal(a[6], &p.Bat)
	}
	if len(a) > 7 {
		_ = json.Unmarshal(a[7], &p.Via)
	}
	p.Fill = len(a) > 8
	return nil
}

type tlDayFile struct {
	V int       `json:"v"`
	P []tlPoint `json:"p"`
}

type tlPlace struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Lat     float64   `json:"lat"`
	Lon     float64   `json:"lon"`
	Radius  int       `json:"radius"` // metres
	Created time.Time `json:"created"`
}

type tlStatus struct {
	LastUpload time.Time `json:"lastUpload,omitzero"`
	LastDevice string    `json:"lastDevice,omitempty"`
	LastPoint  int64     `json:"lastPoint,omitempty"`
}

type tlDay struct {
	dates  []string // the UTC date files it was worked out from
	result map[string]any
}

type Timeline struct {
	h      *Hub
	dir    string
	mu     sync.Mutex
	places []*tlPlace
	status tlStatus
	cache  map[string]*tlDay // date|tz
	hints  []tlHint
	names  *placeNames

	answers []tlAnswer // by time (timeline_ask.go)
	away    []tlAway   // by time (timeline_away.go)

	gglMu   sync.Mutex // timeline_google.go
	gglRead sync.Mutex // one file at a time
	ggl     *gglImport // what was read and waits for a yes

	stays    map[string]*tlFileStays // by UTC date, for the visits (timeline_visits.go)
	staysFor [2]float64              // the size and length of a stay they were found with
}

func newTimeline(h *Hub) *Timeline {
	t := &Timeline{h: h, dir: filepath.Join(h.cfg.ConfigDir, "timeline"), cache: map[string]*tlDay{}}
	_ = os.MkdirAll(filepath.Join(t.dir, "days"), 0o700) // so backups find the folder
	gglLeftovers(t.dir)
	t.reload()
	if h.main != nil { // the names of places are one collection for everybody
		t.names = h.main.timeline.names
		return t
	}
	t.names = newPlaceNames(t)
	return t
}

func (t *Timeline) Enabled() bool { return t.h.serviceOn("timeline") }

func (t *Timeline) settings() TimelineState {
	st := t.h.store.Get().Timeline
	if t.h.main != nil {
		st.Names = t.h.main.store.Get().Timeline.Names
	}
	return st
}

// reload reads places and status again (after a restore).
func (t *Timeline) reload() {
	var pl struct {
		Places []*tlPlace `json:"places"`
	}
	var st tlStatus
	if b, err := os.ReadFile(filepath.Join(t.dir, "places.json")); err == nil {
		if err := json.Unmarshal(b, &pl); err != nil {
			L.Errorf("timeline", "can't read places.json: %v", err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(t.dir, "status.json")); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	var sg struct {
		Places []tlHint `json:"places"`
	}
	if b, err := os.ReadFile(t.hintsFile()); err == nil {
		_ = json.Unmarshal(b, &sg)
	}
	answers, away := t.loadAnswers(), t.loadAway()
	t.mu.Lock()
	t.places, t.status, t.hints, t.answers, t.away, t.cache, t.stays = pl.Places, st, sg.Places, answers, away, map[string]*tlDay{}, nil
	t.mu.Unlock()
}

func (t *Timeline) savePlacesLocked() error {
	t.cache = map[string]*tlDay{} // stays take their names from places
	ps := t.places
	if ps == nil {
		ps = []*tlPlace{}
	}
	return writeFileAtomic(filepath.Join(t.dir, "places.json"), mustJSON(map[string]any{"places": ps}), 0o600)
}

// ---------- points on disk ----------

var reTLDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func (t *Timeline) dayPath(date string) string { return filepath.Join(t.dir, "days", date+".json") }

func (t *Timeline) readDayLocked(date string) []tlPoint {
	b, err := os.ReadFile(t.dayPath(date))
	if err != nil {
		return nil
	}
	var f tlDayFile
	if err := json.Unmarshal(b, &f); err != nil {
		L.Errorf("timeline", "can't read %s: %v", date, err)
		return nil
	}
	return f.P
}

func (t *Timeline) writeDayLocked(date string, pts []tlPoint) error {
	t.dropCacheLocked(date)
	if len(pts) == 0 {
		err := os.Remove(t.dayPath(date))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	b, err := json.Marshal(tlDayFile{V: 1, P: pts})
	if err != nil {
		return err
	}
	return writeFileAtomic(t.dayPath(date), b, 0o600)
}

func (t *Timeline) dropCacheLocked(date string) {
	delete(t.stays, date)
	for k, d := range t.cache {
		if slices.Contains(d.dates, date) {
			delete(t.cache, k)
		}
	}
}

// dates lists the UTC dates that have points, oldest first.
func (t *Timeline) dates() []string {
	ents, _ := os.ReadDir(filepath.Join(t.dir, "days"))
	var out []string
	for _, e := range ents {
		if d, ok := strings.CutSuffix(e.Name(), ".json"); ok && reTLDate.MatchString(d) {
			out = append(out, d)
		}
	}
	slices.Sort(out)
	return out
}

// ---------- uploads ----------

// tlIn is a point as the phone sends it.
type tlIn struct {
	T     int64    `json:"t"` // ms since 1970
	Lat   *float64 `json:"lat"`
	Lon   *float64 `json:"lon"`
	Acc   float64  `json:"acc"`
	Speed *float64 `json:"speed"`
	Alt   *float64 `json:"alt"`
	Bat   *int     `json:"bat"`
	Via   string   `json:"via"`  // the map app that led the way
	Fill  bool     `json:"fill"` // only for times nothing else is known about
}

type tlResult struct {
	Accepted   int `json:"accepted"`
	Duplicates int `json:"duplicates"`
	Rejected   int `json:"rejected"`
	// Away: vacation mode is on, so the phone asks about no place.
	Away bool `json:"away"`
}

var tlEarliest = time.Date(2005, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

// checkPoint turns an uploaded point into a stored one, or says it can't be used.
func checkPoint(in tlIn, now time.Time) (tlPoint, bool) {
	if in.Lat == nil || in.Lon == nil || in.T < tlEarliest || in.T > now.Add(24*time.Hour).UnixMilli() {
		return tlPoint{}, false
	}
	lat, lon := *in.Lat, *in.Lon
	if math.IsNaN(lat) || math.IsNaN(lon) || lat < -90 || lat > 90 || lon < -180 || lon > 180 || (lat == 0 && lon == 0) {
		return tlPoint{}, false
	}
	if math.IsNaN(in.Acc) || in.Acc < 0 || in.Acc > 100_000 {
		return tlPoint{}, false
	}
	p := tlPoint{T: in.T, Lat: lat, Lon: lon, Acc: in.Acc}
	if v := in.Speed; v != nil && *v >= 0 && *v < 400 {
		s := math.Round(*v*10) / 10
		p.Spd = &s
	}
	if v := in.Alt; v != nil && *v > -1000 && *v < 20000 {
		a := math.Round(*v)
		p.Alt = &a
	}
	if v := in.Bat; v != nil && *v >= 0 && *v <= 100 {
		b := *v
		p.Bat = &b
	}
	if len(in.Via) <= 60 {
		p.Via = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, in.Via))
	}
	p.Fill = in.Fill
	return p, true
}

// add stores points, each once: a point with a time already kept is a duplicate (the phone
// sends a batch again when it didn't hear the answer). Without a device they came from a file.
func (t *Timeline) add(in []tlIn, device string) (tlResult, error) { return t.put(in, device, false) }

// known says whether the Timeline knows where the phone was at x, a point brought in later: from
// the phone itself, or from another app. old is in time order.
func known(old []tlPoint, x tlPoint) bool {
	i, _ := slices.BinarySearchFunc(old, x.T-tlFillGap, func(p tlPoint, at int64) int { return cmp.Compare(p.T, at) })
	for ; i < len(old) && old[i].T <= x.T+tlFillGap; i++ {
		if !old[i].Fill || old[i].Via != x.Via {
			return true
		}
	}
	return false
}

// put is add, or with dry set only says what add would do.
func (t *Timeline) put(in []tlIn, device string, dry bool) (tlResult, error) {
	now := time.Now()
	var res tlResult
	byDay := map[string][]tlPoint{}
	for _, x := range in {
		p, ok := checkPoint(x, now)
		if !ok {
			res.Rejected++
			continue
		}
		d := time.UnixMilli(p.T).UTC().Format(time.DateOnly)
		byDay[d] = append(byDay[d], p)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var last int64
	for d, add := range byDay {
		old := t.readDayLocked(d)
		was := slices.Clone(old)
		// Two phones can report distinct fixes at the same millisecond. Use the
		// precision written to the day file so a retry after a restart still matches.
		type fix struct {
			at       int64
			lat, lon float64
		}
		key := func(p tlPoint) fix { return fix{p.T, round6(p.Lat), round6(p.Lon)} }
		seen := make(map[fix]bool, len(old)+len(add))
		for _, p := range old {
			seen[key(p)] = true
		}
		n := 0
		for _, p := range add {
			switch {
			case seen[key(p)] || p.Fill && known(was, p):
				res.Duplicates++
			case len(old) >= tlMaxPerDay:
				res.Rejected++
			default:
				seen[key(p)] = true
				old = append(old, p)
				n++
				last = max(last, p.T)
			}
		}
		if n == 0 || dry {
			res.Accepted += n
			continue
		}
		slices.SortFunc(old, func(a, b tlPoint) int { return cmp.Compare(a.T, b.T) })
		if err := t.writeDayLocked(d, old); err != nil {
			return res, err
		}
		res.Accepted += n
	}
	if len(in) > 0 && device != "" && !dry {
		t.status.LastUpload, t.status.LastDevice = now.UTC(), device
		t.status.LastPoint = max(t.status.LastPoint, last)
		_ = writeFileAtomic(filepath.Join(t.dir, "status.json"), mustJSON(t.status), 0o600)
	}
	return res, nil
}

// ---------- days ----------

// tlZone is the browser's time zone, or the hub's.
func tlZone(name string) *time.Location {
	if name != "" && len(name) < 64 {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.Local
}

func tlBounds(date string, loc *time.Location) (time.Time, time.Time, error) {
	d, err := time.ParseInLocation(time.DateOnly, date, loc)
	if err != nil {
		return time.Time{}, time.Time{}, errors.New("the day must look like 2026-12-24")
	}
	return d, d.AddDate(0, 0, 1), nil
}

// utcDates: the UTC date files that hold [from, to).
func utcDates(from, to time.Time) []string {
	var out []string
	for d := from.UTC().Truncate(24 * time.Hour); d.Before(to); d = d.Add(24 * time.Hour) {
		out = append(out, d.Format(time.DateOnly))
	}
	return out
}

// pointsBetween returns the points in [from, to), in time order; the caller holds t.mu.
func (t *Timeline) pointsBetweenLocked(from, to time.Time) ([]tlPoint, []string) {
	dates := utcDates(from, to)
	var out []tlPoint
	for _, d := range dates {
		for _, p := range t.readDayLocked(d) {
			if p.T >= from.UnixMilli() && p.T < to.UnixMilli() {
				out = append(out, p)
			}
		}
	}
	return out, dates
}

// day works out a day: its path, stays and trips. Kept until its points or the places change.
func (t *Timeline) day(date, tz string) (map[string]any, error) {
	loc := tlZone(tz)
	from, to, err := tlBounds(date, loc)
	if err != nil {
		return nil, err
	}
	st := t.settings()
	key := fmt.Sprintf("%s|%s|%v|%v", date, loc, st.radius(), st.minStay())
	t.mu.Lock()
	defer t.mu.Unlock()
	if c := t.cache[key]; c != nil {
		return c.result, nil
	}
	all, dates := t.pointsBetweenLocked(from, to)
	pts := tlUsable(all)
	stays := detectStays(pts, st.radius(), st.minStay())
	trips := detectTrips(pts, stays, st.radius())
	stops := detectStops(pts, stays, trips, st.radius())
	var whole []tlStay
	name := func(s *tlStay) {
		if p := matchPlace(s.Lat, s.Lon, t.places); p != nil {
			s.Place = &tlRef{ID: p.ID, Name: p.Name}
		} else {
			if whole == nil {
				whole = t.staysAroundLocked(from, to, tlNightsBack)
			}
			t.nameStayLocked(s, whole, loc)
		}
		s.Lat, s.Lon = round6(s.Lat), round6(s.Lon)
	}
	for i := range stops {
		name(&stops[i])
	}
	for i := range stays {
		s := &stays[i]
		name(s)
		// a stay at the very start or end of the day likely goes on past it
		s.Before = s.First == 0 && time.Duration(s.Start-from.UnixMilli())*time.Millisecond < time.Hour
		s.After = s.Final == len(pts)-1 && to.Before(time.Now()) && time.Duration(to.UnixMilli()-s.End)*time.Millisecond < time.Hour
	}
	if stays == nil {
		stays = []tlStay{}
	}
	if stops == nil {
		stops = []tlStay{}
	}
	if trips == nil {
		trips = []tlTrip{}
	}
	path := make([][]any, len(pts))
	dist := 0.0
	for i, p := range pts {
		path[i] = tlShown(p)
	}
	rough := [][]any{} // too imprecise for the map
	for _, p := range all {
		if p.Acc > tlMaxAccuracy {
			rough = append(rough, tlShown(p))
		}
	}
	for _, tr := range trips {
		dist += tr.Distance
	}
	res := map[string]any{"date": date, "tz": loc.String(), "start": from.UnixMilli(), "end": to.UnixMilli(),
		"path": path, "rough": rough, "stays": stays, "stops": stops, "trips": trips,
		"distance": dist, "recorded": len(all), "skipped": len(all) - len(pts)}
	if a := t.awayAtLocked(from.UnixMilli(), to.UnixMilli()); a != nil {
		res["away"] = map[string]any{"country": a.Country, "place": a.Place}
	}
	t.cache[key] = &tlDay{dates: dates, result: res}
	if len(t.cache) > 200 {
		for k := range t.cache {
			if k != key {
				delete(t.cache, k)
				break
			}
		}
	}
	return res, nil
}

// tlShown is a point as the page gets it: lat, lon, time, how exact in metres, and speed in m/s if the phone sent it.
func tlShown(p tlPoint) []any {
	a := []any{round6(p.Lat), round6(p.Lon), p.T, math.Round(p.Acc)}
	if p.Spd != nil {
		a = append(a, math.Round(*p.Spd*10)/10)
	}
	return a
}

// month lists the days of a month (in the browser's time zone) that have points, with counts.
func (t *Timeline) month(month, tz string) (map[string]int, error) {
	loc := tlZone(tz)
	m, err := time.ParseInLocation("2006-01", month, loc)
	if err != nil {
		return nil, errors.New("the month must look like 2026-12")
	}
	t.mu.Lock()
	pts, _ := t.pointsBetweenLocked(m, m.AddDate(0, 1, 0))
	t.mu.Unlock()
	out := map[string]int{}
	for _, p := range pts {
		out[time.UnixMilli(p.T).In(loc).Format(time.DateOnly)]++
	}
	return out, nil
}

// deleteBetween drops the points in [from, to).
func (t *Timeline) deleteBetween(from, to time.Time) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, d := range utcDates(from, to) {
		old := t.readDayLocked(d)
		keep := slices.DeleteFunc(slices.Clone(old), func(p tlPoint) bool { return p.T >= from.UnixMilli() && p.T < to.UnixMilli() })
		if len(keep) == len(old) {
			continue
		}
		n += len(old) - len(keep)
		if err := t.writeDayLocked(d, keep); err != nil {
			return n, err
		}
	}
	return n, t.dropAnswersLocked(from.UnixMilli(), to.UnixMilli())
}

// deleteAll drops every point. The named places stay: they are the ones of the Places page too.
func (t *Timeline) deleteAll() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := os.RemoveAll(filepath.Join(t.dir, "days")); err != nil {
		return err
	}
	_ = os.MkdirAll(filepath.Join(t.dir, "days"), 0o700)
	t.hints = nil
	t.stays = nil
	t.answers = nil
	t.status = tlStatus{}
	_ = os.Remove(filepath.Join(t.dir, "status.json"))
	_ = os.Remove(t.hintsFile())
	return errors.Join(t.saveAnswersLocked(), t.setAwayLocked(nil), t.savePlacesLocked())
}

// prune drops days older than the time set to keep them; days are kept forever unless set.
func (t *Timeline) prune(now time.Time) int {
	keep := t.settings().KeepDays
	if keep <= 0 {
		return 0
	}
	cut := now.UTC().AddDate(0, 0, -keep).Format(time.DateOnly)
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, d := range t.dates() {
		if d < cut && t.writeDayLocked(d, nil) == nil {
			n++
		}
	}
	if day, err := time.Parse(time.DateOnly, cut); err == nil {
		if err := t.dropAnswersLocked(0, day.UnixMilli()); err != nil {
			L.Warnf("timeline", "couldn't drop old answers: %v", err)
		}
		if old := func(a tlAway) bool { return a.To != 0 && a.To < day.UnixMilli() }; slices.ContainsFunc(t.away, old) {
			if err := t.setAwayLocked(slices.DeleteFunc(slices.Clone(t.away), old)); err != nil {
				L.Warnf("timeline", "couldn't drop old vacations: %v", err)
			}
		}
	}
	return n
}

// Run drops old days every few hours, when a time to keep them is set, and looks for newer place
// names.
func (t *Timeline) Run(ctx context.Context) {
	tk := time.NewTicker(6 * time.Hour)
	defer tk.Stop()
	for {
		if n := t.prune(time.Now()); n > 0 {
			L.Infof("timeline", "dropped %d old days", n)
		}
		if t.Enabled() && t.h.main == nil {
			t.names.update(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
	}
}

// ---------- places ----------

func newPlaceID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func checkPlace(p *tlPlace) error {
	p.Name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, p.Name))
	switch {
	case p.Name == "":
		return errors.New("give the place a name")
	case utf8.RuneCountInString(p.Name) > 100:
		return errors.New("the name is too long (100 characters at most)")
	case math.IsNaN(p.Lat) || math.IsNaN(p.Lon) || p.Lat < -90 || p.Lat > 90 || p.Lon < -180 || p.Lon > 180:
		return errors.New("that's not a place on Earth")
	}
	if p.Radius == 0 {
		p.Radius = tlRadius
	}
	if p.Radius < 20 || p.Radius > 5000 {
		return errors.New("the size must be 20 to 5000 metres")
	}
	p.Lat, p.Lon = round6(p.Lat), round6(p.Lon)
	return nil
}

// placeView: a place with its links, as the page sees it.
func placeView(p *tlPlace) map[string]any {
	return map[string]any{"id": p.ID, "name": p.Name, "lat": p.Lat, "lon": p.Lon, "radius": p.Radius, "created": p.Created,
		"links": map[string]string{"geo": geoURI(p.Lat, p.Lon, p.Name), "osm": osmLink(p.Lat, p.Lon), "organic": organicLink(p.Lat, p.Lon, 16, p.Name), "waze": wazeLink(p.Lat, p.Lon)}}
}

func (t *Timeline) placeList() []map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]map[string]any, 0, len(t.places))
	for _, p := range t.places {
		out = append(out, placeView(p))
	}
	slices.SortFunc(out, func(a, b map[string]any) int {
		return strings.Compare(strings.ToLower(a["name"].(string)), strings.ToLower(b["name"].(string)))
	})
	return out
}

// ---------- links and bookmark files ----------

func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

func fmtCoord(v float64) string { return strconv.FormatFloat(round6(v), 'f', -1, 64) }

func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

// omEscape percent-encodes everything but letters, digits and -_.~ (as Organic Maps does).
func omEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// geoURI is a geo: link (RFC 5870, with the q=lat,lon(name) most map apps read): Android opens it
// in the map app you choose, such as Organic Maps, OsmAnd or Vela Maps.
func geoURI(lat, lon float64, name string) string {
	ll := fmtCoord(lat) + "," + fmtCoord(lon)
	u := "geo:" + ll + "?z=16"
	if name != "" {
		u += "&q=" + ll + "(" + omEscape(name) + ")"
	}
	return u
}

func osmLink(lat, lon float64) string {
	la, lo := fmtCoord(lat), fmtCoord(lon)
	return "https://www.openstreetmap.org/?mlat=" + la + "&mlon=" + lo + "#map=17/" + la + "/" + lo
}

// organicLink is Organic Maps' short link (its "ge0" code: zoom, then the point, in 10
// characters), which opens in the app, or on its web page where the app isn't installed.
func organicLink(lat, lon, zoom float64, name string) string {
	const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	z := 0
	switch {
	case zoom <= 4:
	case zoom >= 19.75:
		z = 63
	default:
		z = int((zoom - 4) * 4)
	}
	b := []byte{alpha[z]}
	b = append(b, ge0LatLon(lat, lon, 9)...)
	u := "https://omaps.app/" + string(b)
	if name != "" {
		// spaces and underscores swap places in the name
		n := strings.Map(func(r rune) rune {
			switch r {
			case ' ':
				return '_'
			case '_':
				return ' '
			}
			return r
		}, name)
		u += "/" + omEscape(n)
	}
	return u
}

// ge0LatLon encodes a point as Organic Maps' ge0 does: 30 bits each for latitude and longitude,
// interleaved three bits at a time into base-64 characters.
func ge0LatLon(lat, lon float64, n int) string {
	const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	const bits = 30
	maxV := float64(int64(1)<<bits - 1)
	x := (lat + 90) / 180 * maxV
	latI := int64(0)
	switch {
	case x < 0:
	case x > maxV:
		latI = int64(maxV)
	default:
		latI = int64(x + 0.5)
	}
	// longitude into [-180, 180)
	l := lon
	if l >= 0 {
		l = math.Mod(l+180, 360) - 180
	} else {
		l = math.Mod(l-180, 360) + 180
		if l >= 180 {
			l -= 360
		}
	}
	y := (l+180)/360*(maxV+1) + 0.5
	lonI := int64(0)
	if y > 0 && y < maxV+1 {
		lonI = int64(y)
	}
	out := make([]byte, n)
	for i, shift := 0, bits-3; i < n; i, shift = i+1, shift-3 {
		la, lo := latI>>shift&7, lonI>>shift&7
		c := (la>>2&1)<<5 | (lo>>2&1)<<4 | (la>>1&1)<<3 | (lo>>1&1)<<2 | (la&1)<<1 | lo&1
		out[i] = alpha[c]
	}
	return string(out)
}

func xmlText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func placesGPX(ps []*tlPlace) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<gpx version="1.1" creator="RaidPilot" xmlns="http://www.topografix.com/GPX/1/1">` + "\n")
	b.WriteString("  <metadata><name>RaidPilot places</name></metadata>\n")
	for _, p := range ps {
		fmt.Fprintf(&b, "  <wpt lat=\"%s\" lon=\"%s\"><name>%s</name></wpt>\n", fmtCoord(p.Lat), fmtCoord(p.Lon), xmlText(p.Name))
	}
	b.WriteString("</gpx>\n")
	return []byte(b.String())
}

func placesKML(ps []*tlPlace) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<kml xmlns="http://www.opengis.net/kml/2.2">` + "\n<Document>\n  <name>RaidPilot places</name>\n")
	for _, p := range ps {
		fmt.Fprintf(&b, "  <Placemark><name>%s</name><Point><coordinates>%s,%s</coordinates></Point></Placemark>\n", xmlText(p.Name), fmtCoord(p.Lon), fmtCoord(p.Lat))
	}
	b.WriteString("</Document>\n</kml>\n")
	return []byte(b.String())
}

func placesGeoJSON(ps []*tlPlace) []byte {
	type feat struct {
		Type       string         `json:"type"`
		Geometry   map[string]any `json:"geometry"`
		Properties map[string]any `json:"properties"`
	}
	fs := []feat{}
	for _, p := range ps {
		fs = append(fs, feat{Type: "Feature", Geometry: map[string]any{"type": "Point", "coordinates": []float64{round6(p.Lon), round6(p.Lat)}},
			Properties: map[string]any{"name": p.Name, "radius": p.Radius}})
	}
	return mustJSON(map[string]any{"type": "FeatureCollection", "features": fs})
}

// dayGPX is a day's path as a GPX track.
func dayGPX(date string, pts []tlPoint) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<gpx version="1.1" creator="RaidPilot" xmlns="http://www.topografix.com/GPX/1/1">` + "\n")
	fmt.Fprintf(&b, "  <trk><name>%s</name><trkseg>\n", xmlText(date))
	for _, p := range pts {
		fmt.Fprintf(&b, "    <trkpt lat=\"%s\" lon=\"%s\">", fmtCoord(p.Lat), fmtCoord(p.Lon))
		if p.Alt != nil {
			fmt.Fprintf(&b, "<ele>%s</ele>", strconv.FormatFloat(*p.Alt, 'f', -1, 64))
		}
		fmt.Fprintf(&b, "<time>%s</time></trkpt>\n", time.UnixMilli(p.T).UTC().Format(time.RFC3339))
	}
	b.WriteString("  </trkseg></trk>\n</gpx>\n")
	return []byte(b.String())
}

// ---------- settings ----------

func checkTiles(u string) error {
	if u == "" {
		return nil
	}
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" {
		return errors.New("the map tile address must start with https://")
	}
	for _, k := range []string{"{z}", "{x}", "{y}"} {
		if !strings.Contains(u, k) {
			return errors.New("the map tile address needs {z}, {x} and {y}, like " + tlDefaultTiles)
		}
	}
	if len(u) > 300 || strings.ContainsAny(u, "\"'<> ") {
		return errors.New("that map tile address can't be used")
	}
	return nil
}

func (t *Timeline) settingsView() map[string]any {
	st := t.settings()
	t.mu.Lock()
	status, hints := t.status, len(t.hints)
	t.mu.Unlock()
	dates := t.dates()
	out := map[string]any{"tileUrl": cmp.Or(st.TileURL, tlDefaultTiles), "attribution": cmp.Or(st.Attribution, tlDefaultAttr),
		"customTiles": st.TileURL != "", "keepDays": st.KeepDays, "keepChoices": tlKeepChoices,
		"stayRadius": int(st.radius()), "stayMinutes": int(st.minStay() / time.Minute), "status": status, "days": len(dates), "suggestions": hints, "names": len(st.Names), "noAuto": st.NoAuto, "away": t.awayView()}
	if len(dates) > 0 {
		out["first"], out["last"] = dates[0], dates[len(dates)-1]
	}
	return out
}

// ---------- routes ----------

func (t *Timeline) routes(mux *http.ServeMux) {
	api := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return t.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !t.Enabled() {
				jsonErr(w, 404, errors.New("Timeline is switched off"))
				return
			}
			// Apps (the phone, the browser extension) only send points, names of places, what you said
			// about a stay and vacation mode, and get public names near a point: where you've been is shown and
			// deleted on the web page alone, so a lost app token doesn't give it away.
			if s.App && !(r.Method == http.MethodPost && slices.Contains([]string{"/api/timeline/points", "/api/timeline/suggestions", "/api/timeline/near", "/api/timeline/answers", "/api/timeline/away"}, r.URL.Path)) {
				jsonErr(w, 403, errors.New("apps can only send points and names of places to the timeline"))
				return
			}
			fn(w, r, s)
		})
	}
	download := func(w http.ResponseWriter, name, typ string, b []byte) {
		w.Header().Set("Content-Type", typ)
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	}

	// The phone sends what it recorded: {"points": [{t, lat, lon, acc, speed?, alt?, bat?}]}.
	mux.HandleFunc("POST /api/timeline/points", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		body, err := io.ReadAll(io.LimitReader(r.Body, tlMaxBody+1))
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		if len(body) > tlMaxBody {
			jsonErr(w, 413, fmt.Errorf("too much at once: send at most %d points and 2 MB in one go", tlMaxBatch))
			return
		}
		var in struct {
			Points []tlIn `json:"points"`
		}
		if err := json.Unmarshal(body, &in); err != nil {
			jsonErr(w, 400, errors.New("that's not a list of points"))
			return
		}
		if len(in.Points) > tlMaxBatch {
			jsonErr(w, 413, fmt.Errorf("too many points at once: %d at most", tlMaxBatch))
			return
		}
		res, err := t.add(in.Points, cmp.Or(s.Device, "the web page"))
		if err != nil {
			L.Errorf("timeline", "saving points: %v", err)
			jsonErr(w, 500, errors.New("the hub couldn't save the points"))
			return
		}
		res.Away = t.awayOn()
		writeJSON(w, 200, res)
	}))
	t.googleRoutes(mux, api)
	// Waze's own data: with ?check=1 it only says what's in the file.
	mux.HandleFunc("POST /api/timeline/waze", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, wazeMaxBody))
		if err != nil {
			jsonErr(w, 413, errors.New("that file is too big: 64 MB at most"))
			return
		}
		drives, untimed := parseWaze(string(body), time.Now())
		if len(drives) == 0 && untimed == 0 {
			jsonErr(w, 400, errors.New("there are no drives in it: choose the files whose names begin with account_activity, from the ZIP that Waze sent you"))
			return
		}
		if r.URL.Query().Get("check") != "" {
			writeJSON(w, 200, t.wazeView(drives, untimed))
			return
		}
		res, err := t.add(wazePoints(drives), "")
		if err != nil {
			L.Errorf("timeline", "saving Waze's drives: %v", err)
			jsonErr(w, 500, errors.New("the hub couldn't save the drives"))
			return
		}
		L.Infof("timeline", "Waze's drives brought in: %d points", res.Accepted)
		writeJSON(w, 200, res)
	}))

	mux.HandleFunc("GET /api/timeline", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		out := t.settingsView()
		out["places"] = t.placeList()
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /api/timeline/day", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		res, err := t.day(r.URL.Query().Get("date"), r.URL.Query().Get("tz"))
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		writeJSON(w, 200, res)
	}))
	mux.HandleFunc("GET /api/timeline/month", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		days, err := t.month(r.URL.Query().Get("month"), r.URL.Query().Get("tz"))
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"days": days})
	}))
	mux.HandleFunc("GET /api/timeline/day.gpx", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		date := r.URL.Query().Get("date")
		from, to, err := tlBounds(date, tlZone(r.URL.Query().Get("tz")))
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		t.mu.Lock()
		pts, _ := t.pointsBetweenLocked(from, to)
		t.mu.Unlock()
		download(w, "timeline-"+date+".gpx", "application/gpx+xml", dayGPX(date, tlUsable(pts)))
	}))
	mux.HandleFunc("DELETE /api/timeline/day", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		date := r.URL.Query().Get("date")
		from, to, err := tlBounds(date, tlZone(r.URL.Query().Get("tz")))
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		n, err := t.deleteBetween(from, to)
		if err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("timeline", "%s deleted %s (%d points)", who(s), date, n)
		writeJSON(w, 200, map[string]any{"deleted": n})
	}))
	mux.HandleFunc("DELETE /api/timeline", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if err := t.deleteAll(); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("timeline", "%s deleted the whole timeline", who(s))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("PUT /api/timeline/settings", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in TimelineState
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		in.TileURL = strings.TrimSpace(in.TileURL)
		if in.TileURL == tlDefaultTiles {
			in.TileURL = ""
		}
		in.Attribution = strings.TrimSpace(in.Attribution)
		if in.Attribution == tlDefaultAttr || in.TileURL == "" {
			in.Attribution = ""
		}
		switch {
		case checkTiles(in.TileURL) != nil:
			jsonErr(w, 400, checkTiles(in.TileURL))
			return
		case len(in.Attribution) > 200:
			jsonErr(w, 400, errors.New("the map credit is too long"))
			return
		case !slices.Contains(tlKeepChoices, in.KeepDays):
			jsonErr(w, 400, errors.New("pick how long to keep days from the list"))
			return
		case in.StayRadius != 0 && (in.StayRadius < 30 || in.StayRadius > 500):
			jsonErr(w, 400, errors.New("a stay's size must be 30 to 500 metres"))
			return
		case in.StayMinutes != 0 && (in.StayMinutes < 3 || in.StayMinutes > 120):
			jsonErr(w, 400, errors.New("a stay must be 3 to 120 minutes"))
			return
		}
		if in.StayRadius == 100 {
			in.StayRadius = 0
		}
		if in.StayMinutes == 10 {
			in.StayMinutes = 0
		}
		if err := t.h.store.Update(func(st *State) error {
			in.Names = st.Timeline.Names // chosen apart from the rest (timeline_names.go)
			st.Timeline = in
			return nil
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		t.mu.Lock()
		t.cache = map[string]*tlDay{} // whether stays get names by themselves
		t.mu.Unlock()
		if in.KeepDays > 0 {
			go t.prune(time.Now())
		}
		writeJSON(w, 200, t.settingsView())
	}))

	t.namesRoutes(mux, api, download)

	// A change of a named place, which Places gets too (places_both.go).
	change := func(w http.ResponseWriter, fn func(list []*tlPlace) (now []*tlPlace, y *tlPlace, gone bool, code int, err error)) {
		t.h.places.both.Lock()
		defer t.h.places.both.Unlock()
		t.mu.Lock()
		was := t.places
		now, y, gone, code, err := fn(slices.Clone(was))
		if err == nil {
			t.places = now
			if err = t.savePlacesLocked(); err != nil {
				t.places, code = was, 500
			}
		}
		t.mu.Unlock()
		if err != nil {
			jsonErr(w, code, err)
			return
		}
		t.h.places.fromTimeline(*y, gone)
		if gone {
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
		writeJSON(w, 200, placeView(y))
	}
	at := func(list []*tlPlace, r *http.Request) int {
		return slices.IndexFunc(list, func(p *tlPlace) bool { return p.ID == r.PathValue("id") })
	}
	errGone := errors.New("no such place")
	mux.HandleFunc("POST /api/timeline/places", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var p tlPlace
		if err := readJSON(r, &p); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if err := checkPlace(&p); err != nil {
			jsonErr(w, 400, err)
			return
		}
		p.ID, p.Created = newPlaceID(), time.Now().UTC()
		change(w, func(list []*tlPlace) ([]*tlPlace, *tlPlace, bool, int, error) {
			if len(list) >= tlMaxPlaces {
				return nil, nil, false, 409, fmt.Errorf("%d places at most", tlMaxPlaces)
			}
			return append(list, &p), &p, false, 0, nil
		})
	}))
	mux.HandleFunc("PUT /api/timeline/places/{id}", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in tlPlace
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if err := checkPlace(&in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		change(w, func(list []*tlPlace) ([]*tlPlace, *tlPlace, bool, int, error) {
			i := at(list, r)
			if i < 0 {
				return nil, nil, false, 404, errGone
			}
			in.ID, in.Created = list[i].ID, list[i].Created
			list[i] = &in
			return list, &in, false, 0, nil
		})
	}))
	mux.HandleFunc("DELETE /api/timeline/places/{id}", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		change(w, func(list []*tlPlace) ([]*tlPlace, *tlPlace, bool, int, error) {
			i := at(list, r)
			if i < 0 {
				return nil, nil, false, 404, errGone
			}
			y := list[i]
			return slices.Delete(list, i, i+1), y, true, 0, nil
		})
	}))
	for _, ext := range []string{"gpx", "kml", "geojson"} {
		mux.HandleFunc("GET /api/timeline/places."+ext, api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
			t.mu.Lock()
			ps := slices.Clone(t.places)
			t.mu.Unlock()
			switch ext {
			case "gpx":
				download(w, "places.gpx", "application/gpx+xml", placesGPX(ps))
			case "kml":
				download(w, "places.kml", "application/vnd.google-earth.kml+xml", placesKML(ps))
			default:
				download(w, "places.geojson", "application/geo+json", placesGeoJSON(ps))
			}
		}))
	}
}
