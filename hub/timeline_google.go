package main

// Timeline: past years from Google. Google has written its location history in four ways, and all of
// them can be brought in, as they are or in the ZIP they came in:
//
//	Records.json                 Takeout until 2024: every position, often a gigabyte
//	2019_JANUARY.json            Takeout until 2024: visits with the names of places, and ways
//	Timeline.json                Google Maps on Android since 2024, exported on the phone
//	location-history.json        the same on an iPhone, written differently
//
// They are read as they come in, item by item, and thinned: a point a minute while moving and one in
// ten minutes while still says enough. Nothing is kept until you've seen it on a map and said yes.
// What a phone recorded for the Timeline itself always wins over Google's.

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	gglMaxBody   = 8 << 30
	gglMaxPoints = 8_000_000 // a good century
	gglMove      = 60_000    // ms between two points on the way
	gglStill     = 600_000   // ms between two points while still
	gglMoved     = 50.0      // metres
	gglOwnGap    = 900_000   // ms: not this near to what a phone recorded itself
	gglWait      = 30 * time.Minute
	gglDots      = 4000 // points for the map that asks "is this you?"
)

// gglPoint is small, as there can be millions.
type gglPoint struct {
	t        int64
	lat, lon int32 // 1e-7 degrees, as Google writes them
	acc      uint8
}

func (p gglPoint) at() (float64, float64) { return float64(p.lat) / 1e7, float64(p.lon) / 1e7 }

type gglName struct {
	name     string
	lat, lon int32
}

// gglImport is what has been read and waits for your yes.
type gglImport struct {
	used   time.Time
	raw    []gglPoint // positions with their times
	about  []gglPoint // from visits and ways, for times without any position
	skip   gglPoint   // the last position that was left out
	names  map[gglName]int
	files  int
	other  int // files that hold no positions
	now    int64
	busy   bool // being kept
	done   int
	total  int
	err    string
	ready  bool // put in order
	result tlResult
}

func newGglImport(now time.Time) *gglImport {
	return &gglImport{names: map[gglName]int{}, now: now.Add(24 * time.Hour).UnixMilli()}
}

var (
	errGglMany = errors.New("there's more in these files than the Timeline can take")
	errGglNone = errors.New("no positions in it: choose Records.json, the files of Semantic Location History, Timeline.json from the phone, or the ZIP they came in")
)

func (g *gglImport) point(t int64, lat, lon int64, acc float64) (gglPoint, bool) {
	// some old files wrote positions beyond 180° as if the number had run over
	if lat > 900_000_000 {
		lat -= 1 << 32
	}
	if lon > 1_800_000_000 {
		lon -= 1 << 32
	}
	if t < tlEarliest || t > g.now || lat < -900_000_000 || lat > 900_000_000 || lon < -1_800_000_000 || lon > 1_800_000_000 || lat == 0 && lon == 0 || !(acc >= 0 && acc <= tlMaxAccuracy) {
		return gglPoint{}, false
	}
	return gglPoint{t, int32(lat), int32(lon), uint8(min(255, math.Round(acc)))}, true
}

// position takes one of Google's positions, unless the last one says it already.
func (g *gglImport) position(t int64, lat, lon int64, acc float64) error {
	p, ok := g.point(t, lat, lon, acc)
	if !ok {
		return nil
	}
	if n := len(g.raw); n > 0 {
		last := g.raw[n-1]
		la, lo := last.at()
		pa, po := p.at()
		if gap := p.t - last.t; gap >= 0 {
			moved := tlDist(la, lo, pa, po) >= gglMoved
			if gap < gglMove || gap < gglStill && !moved {
				g.skip = p
				return nil
			}
			if moved && g.skip.t > last.t && g.skip.t < p.t { // when the stay ended
				g.raw = append(g.raw, g.skip)
			}
		}
	}
	if len(g.raw) >= gglMaxPoints {
		return errGglMany
	}
	g.raw = append(g.raw, p)
	return nil
}

// visit is a stay at one place.
func (g *gglImport) visit(from, to int64, lat, lon int64) error {
	if to < from || to-from > 90*24*3600_000 {
		to = from
	}
	for t := from; ; t += gglStill {
		if p, ok := g.point(min(t, to), lat, lon, 50); ok {
			g.about = append(g.about, p)
		}
		if t >= to {
			break
		}
	}
	if len(g.about) > gglMaxPoints {
		return errGglMany
	}
	return nil
}

// way is a list of points without times between two moments: they get theirs by the distance.
func (g *gglImport) way(from, to int64, at [][2]int64) {
	var pts []gglPoint
	for _, a := range at {
		if p, ok := g.point(from, a[0], a[1], 100); ok {
			pts = append(pts, p)
		}
	}
	if to <= from && len(pts) > 0 { // no end: where it began is all that's known
		pts, to = pts[:1], from
	}
	if len(pts) == 0 || to-from > 48*3600_000 || len(g.about)+len(pts) > gglMaxPoints {
		return
	}
	d := make([]float64, len(pts))
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1].at()
		x, y := pts[i].at()
		d[i] = d[i-1] + tlDist(a, b, x, y)
	}
	for i := range pts {
		if all := d[len(d)-1]; all > 0 {
			pts[i].t = from + int64(float64(to-from)*d[i]/all)
		}
	}
	g.about = append(g.about, pts...)
}

// ---------- reading ----------

// gglTime is a time as Google writes it: text, milliseconds or seconds, as text or as a number.
type gglTime int64

func (t *gglTime) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n < 100_000_000_000 {
			n *= 1000
		}
		*t = gglTime(n)
	} else if x, err := time.Parse(time.RFC3339, s); err == nil {
		*t = gglTime(x.UnixMilli())
	}
	return nil // a time that can't be read is 0, and what has it is left out
}

// gglNum is a number that's sometimes written as text.
type gglNum float64

func (n *gglNum) UnmarshalJSON(b []byte) error {
	v, _ := strconv.ParseFloat(strings.Trim(string(b), `"`), 64)
	*n = gglNum(v)
	return nil
}

// gglAt is "25.1972°, 55.2744°" or "geo:25.1972,55.2744".
type gglAt struct {
	lat, lon int64
	ok       bool
}

func (a *gglAt) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil {
		var o struct{ LatLng *gglAt } // in the visits of Android's file
		if json.Unmarshal(b, &o) == nil && o.LatLng != nil {
			*a = *o.LatLng
		}
		return nil
	}
	x, y, ok := strings.Cut(strings.TrimPrefix(strings.ReplaceAll(s, "°", ""), "geo:"), ",")
	lat, e1 := strconv.ParseFloat(strings.TrimSpace(x), 64)
	lon, e2 := strconv.ParseFloat(strings.TrimSpace(y), 64)
	if ok && e1 == nil && e2 == nil && math.Abs(lat) <= 90 && math.Abs(lon) <= 180 {
		*a = gglAt{int64(math.Round(lat * 1e7)), int64(math.Round(lon * 1e7)), true}
	}
	return nil
}

type gglSpan struct {
	StartTimestamp, StartTimestampMs, EndTimestamp, EndTimestampMs gglTime
}

func (s gglSpan) times() (int64, int64) {
	return int64(cmp.Or(s.StartTimestamp, s.StartTimestampMs)), int64(cmp.Or(s.EndTimestamp, s.EndTimestampMs))
}

type gglE7 struct {
	LatitudeE7, LongitudeE7, LatE7, LngE7 int64
}

func (e gglE7) at() (int64, int64) {
	return cmp.Or(e.LatitudeE7, e.LatE7), cmp.Or(e.LongitudeE7, e.LngE7)
}

// gglRecord is a position in Records.json.
type gglRecord struct {
	gglE7
	Accuracy               gglNum
	Timestamp, TimestampMs gglTime
}

// gglObject is a visit or a way in the monthly files.
type gglObject struct {
	PlaceVisit *struct {
		Location struct {
			gglE7
			Name string
		}
		OtherCandidateLocations  []gglE7
		CenterLatE7, CenterLngE7 int64
		Duration                 gglSpan
		PlaceConfidence          string
		SimplifiedRawPath        gglPath
	}
	ActivitySegment *struct {
		StartLocation, EndLocation gglE7
		Duration                   gglSpan
		WaypointPath               struct{ Waypoints []gglE7 }
		TransitPath                struct{ TransitStops []gglE7 }
		SimplifiedRawPath          gglPath
	}
}

type gglPath struct {
	Points []struct {
		gglE7
		AccuracyMeters, AccuracyMillimeters gglNum
		Timestamp, TimestampMs              gglTime
	}
}

// gglSegment is a visit or a way as phones export it today.
type gglSegment struct {
	StartTime, EndTime gglTime
	Visit              *struct {
		TopCandidate struct{ PlaceLocation gglAt }
	}
	Activity     *struct{ Start, End gglAt }
	TimelinePath []struct {
		Point                              gglAt
		Time                               gglTime
		DurationMinutesOffsetFromStartTime gglNum
	}
}

type gglSignal struct {
	Position *struct {
		LatLng         gglAt
		AccuracyMeters gglNum
		Timestamp      gglTime
	}
}

func (g *gglImport) record(x *gglRecord) error {
	lat, lon := x.at()
	return g.position(int64(cmp.Or(x.Timestamp, x.TimestampMs)), lat, lon, float64(x.Accuracy))
}

func (g *gglImport) path(p gglPath) error {
	for _, x := range p.Points {
		lat, lon := x.at()
		if err := g.position(int64(cmp.Or(x.Timestamp, x.TimestampMs)), lat, lon, cmp.Or(float64(x.AccuracyMeters), float64(x.AccuracyMillimeters)/1000, 50)); err != nil {
			return err
		}
	}
	return nil
}

func (g *gglImport) object(x *gglObject) error {
	if v := x.PlaceVisit; v != nil {
		lat, lon := v.Location.at()
		if lat == 0 && lon == 0 {
			lat, lon = v.CenterLatE7, v.CenterLngE7
		}
		if lat == 0 && lon == 0 && len(v.OtherCandidateLocations) > 0 {
			lat, lon = v.OtherCandidateLocations[0].at()
		}
		from, to := v.Duration.times()
		if p, ok := g.point(from, lat, lon, 0); ok && v.Location.Name != "" && v.PlaceConfidence != "LOW_CONFIDENCE" {
			g.names[gglName{placeText(v.Location.Name, 100), p.lat, p.lon}]++
		}
		if err := g.visit(from, to, lat, lon); err != nil {
			return err
		}
		return g.path(v.SimplifiedRawPath)
	}
	if a := x.ActivitySegment; a != nil {
		from, to := a.Duration.times()
		at := [][2]int64{}
		add := func(l ...gglE7) {
			for _, e := range l {
				lat, lon := e.at()
				at = append(at, [2]int64{lat, lon})
			}
		}
		add(a.StartLocation)
		add(a.WaypointPath.Waypoints...)
		add(a.TransitPath.TransitStops...)
		add(a.EndLocation)
		g.way(from, to, at)
		return g.path(a.SimplifiedRawPath)
	}
	return nil
}

func (g *gglImport) segment(x *gglSegment) error {
	from, to := int64(x.StartTime), int64(x.EndTime)
	if v := x.Visit; v != nil && v.TopCandidate.PlaceLocation.ok {
		return g.visit(from, to, v.TopCandidate.PlaceLocation.lat, v.TopCandidate.PlaceLocation.lon)
	}
	if a := x.Activity; a != nil && a.Start.ok && a.End.ok {
		g.way(from, to, [][2]int64{{a.Start.lat, a.Start.lon}, {a.End.lat, a.End.lon}})
	}
	for _, p := range x.TimelinePath {
		if p.Point.ok {
			if err := g.position(cmp.Or(int64(p.Time), from+int64(float64(p.DurationMinutesOffsetFromStartTime)*60_000)), p.Point.lat, p.Point.lon, 50); err != nil {
				return err
			}
		}
	}
	return nil
}

// eachOf reads a list item by item, so a file of any size takes no memory.
func eachOf[T any](d *json.Decoder, fn func(*T) error) error {
	if t, err := d.Token(); err != nil || t != json.Delim('[') {
		return cmp.Or(err, errGglNone)
	}
	for d.More() {
		var x T
		if err := d.Decode(&x); err != nil {
			var wrong *json.UnmarshalTypeError
			if errors.As(err, &wrong) { // one odd entry doesn't spoil the rest
				continue
			}
			return err
		}
		if err := fn(&x); err != nil {
			return err
		}
	}
	_, err := d.Token()
	return err
}

// read takes one of Google's files. errGglNone: it's something else.
func (g *gglImport) read(r io.Reader) error {
	b := bufio.NewReaderSize(r, 1<<20)
	if h, _ := b.Peek(3); bytes.Equal(h, []byte("\ufeff")) {
		_, _ = b.Discard(3)
	}
	var first byte
	for {
		c, err := b.ReadByte()
		if err != nil {
			return errGglNone
		}
		if c != ' ' && c != '\n' && c != '\r' && c != '\t' {
			first = c
			_ = b.UnreadByte()
			break
		}
	}
	d := json.NewDecoder(b)
	broken := func(err error) error {
		var syn *json.SyntaxError
		if errors.As(err, &syn) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return errors.New("the file is damaged or cut off")
		}
		return err
	}
	was := len(g.raw) + len(g.about)
	switch first {
	case '[':
		if err := eachOf(d, g.segment); err != nil {
			return broken(err)
		}
	case '{':
		_, _ = d.Token()
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return broken(err)
			}
			switch k {
			case "locations":
				err = eachOf(d, g.record)
			case "timelineObjects":
				err = eachOf(d, g.object)
			case "semanticSegments":
				err = eachOf(d, g.segment)
			case "rawSignals":
				err = eachOf(d, func(x *gglSignal) error {
					if p := x.Position; p != nil && p.LatLng.ok {
						return g.position(int64(p.Timestamp), p.LatLng.lat, p.LatLng.lon, float64(p.AccuracyMeters))
					}
					return nil
				})
			default:
				var skip json.RawMessage
				err = d.Decode(&skip)
			}
			if err != nil {
				return broken(err)
			}
		}
	default:
		return errGglNone
	}
	g.ready = false
	if len(g.raw)+len(g.about) == was {
		return errGglNone
	}
	return nil
}

// readZip reads every file of Google's in a ZIP.
func (g *gglImport) readZip(f *os.File) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return errors.New("the ZIP is damaged or not complete")
	}
	found := 0
	for _, e := range z.File {
		if e.FileInfo().IsDir() || !strings.EqualFold(path.Ext(e.Name), ".json") {
			continue
		}
		r, err := e.Open()
		if err != nil {
			return errors.New("the ZIP can't be opened: unpack it and choose the files in it")
		}
		err = g.read(io.LimitReader(r, gglMaxBody))
		r.Close()
		switch {
		case err == nil:
			found++
			g.files++
		case errors.Is(err, errGglNone): // Takeout holds a lot besides
			g.other++
		default:
			return fmt.Errorf("%s: %w", path.Base(e.Name), err)
		}
	}
	if found == 0 {
		return errGglNone
	}
	return nil
}

// order puts everything into one row by time: positions, and for times without any, what's known
// from visits and ways.
func (g *gglImport) order() {
	if g.ready {
		return
	}
	by := func(a, b gglPoint) int { return cmp.Compare(a.t, b.t) }
	one := func(l []gglPoint) []gglPoint {
		slices.SortStableFunc(l, by)
		return slices.CompactFunc(l, func(a, b gglPoint) bool { return a.t == b.t })
	}
	g.raw, g.about = one(g.raw), one(g.about)
	out := make([]gglPoint, 0, len(g.raw)+len(g.about))
	i := 0
	for _, p := range g.about {
		for i < len(g.raw) && g.raw[i].t < p.t {
			out = append(out, g.raw[i])
			i++
		}
		if i > 0 && p.t-g.raw[i-1].t < gglStill || i < len(g.raw) && g.raw[i].t-p.t < gglStill {
			continue
		}
		out = append(out, p)
	}
	g.raw, g.about, g.ready = append(out, g.raw[i:]...), nil, true
}

// ---------- keeping it ----------

func gglDay(t int64) string { return time.UnixMilli(t).UTC().Format(time.DateOnly) }

// days calls fn with the points of each day.
func (g *gglImport) days(fn func(date string, pts []gglPoint) bool) {
	const day = 24 * 3600_000
	for i := 0; i < len(g.raw); {
		j, end := i, (g.raw[i].t/day+1)*day
		for j < len(g.raw) && g.raw[j].t < end {
			j++
		}
		if !fn(gglDay(g.raw[i].t), g.raw[i:j]) {
			return
		}
		i = j
	}
}

// putGoogleDayLocked adds a day of Google's points to what's there, away from everything that a phone
// recorded itself.
func (t *Timeline) putGoogleDayLocked(date string, pts []gglPoint) (added int, err error) {
	old := t.readDayLocked(date)
	own, seen := make([]int64, 0, len(old)), make(map[int64]bool, len(old))
	for _, p := range old {
		seen[p.T] = true
		if !p.Fill {
			own = append(own, p.T)
		}
	}
	for _, p := range pts {
		i, _ := slices.BinarySearch(own, p.t-gglOwnGap)
		if seen[p.t] || i < len(own) && own[i] <= p.t+gglOwnGap || len(old) >= tlMaxPerDay {
			continue
		}
		lat, lon := p.at()
		old = append(old, tlPoint{T: p.t, Lat: lat, Lon: lon, Acc: float64(p.acc), Fill: true})
		added++
	}
	if added == 0 {
		return 0, nil
	}
	slices.SortFunc(old, func(a, b tlPoint) int { return cmp.Compare(a.T, b.T) })
	return added, t.writeDayLocked(date, old)
}

// keepGoogle writes it day by day, so the Timeline stays usable meanwhile.
func (t *Timeline) keepGoogle(g *gglImport) {
	n, err := 0, error(nil)
	g.days(func(date string, pts []gglPoint) bool {
		var k int
		t.mu.Lock()
		k, err = t.putGoogleDayLocked(date, pts)
		t.mu.Unlock()
		n += k
		t.gglMu.Lock()
		g.done++
		g.result.Accepted = n
		t.gglMu.Unlock()
		return err == nil
	})
	if err == nil {
		t.googleNames(g)
	}
	t.gglMu.Lock()
	defer t.gglMu.Unlock()
	g.busy, g.used = false, time.Now()
	g.raw, g.about = nil, nil
	if err != nil {
		g.err = "the hub couldn't save it all: " + err.Error()
		L.Errorf("timeline", "saving Google's history: %v", err)
		return
	}
	L.Infof("timeline", "Google's history brought in: %d points in %d days", n, g.done)
}

// googleNames offers the names Google had for places, the ones you went to most, as far as there's
// room: names from your own map app are never pushed out by them.
func (t *Timeline) googleNames(g *gglImport) {
	t.mu.Lock()
	room := tlMaxHints - len(t.hints)
	t.mu.Unlock()
	all := slices.SortedFunc(maps.Keys(g.names), func(a, b gglName) int {
		return cmp.Or(cmp.Compare(g.names[b], g.names[a]), cmp.Compare(a.name, b.name), cmp.Compare(a.lat, b.lat), cmp.Compare(a.lon, b.lon))
	})
	var in []tlHint
	for _, n := range all[:min(len(all), max(0, room))] {
		in = append(in, tlHint{Name: n.name, Lat: float64(n.lat) / 1e7, Lon: float64(n.lon) / 1e7, From: "Google Maps"})
	}
	if _, err := t.addHints(in); err != nil {
		L.Warnf("timeline", "couldn't keep Google's names of places: %v", err)
	}
}

// ---------- the page ----------

// googleLocked is what's waiting, unless it was left lying.
func (t *Timeline) googleLocked() *gglImport {
	if g := t.ggl; g != nil && !g.busy && time.Since(g.used) > gglWait {
		t.ggl = nil
	}
	return t.ggl
}

// googleView says what was read, with dots for a map.
func (t *Timeline) googleView(g *gglImport) map[string]any {
	g.order()
	years, days, fresh := map[string]int{}, 0, 0
	cells := map[[2]int32]bool{}
	size := int32(20_000) // about 200 m, more when that's too many dots
	fill := func() {
		clear(cells)
		for _, p := range g.raw {
			cells[[2]int32{p.lat / size, p.lon / size}] = true
			if len(cells) > gglDots {
				return
			}
		}
	}
	for fill(); len(cells) > gglDots; fill() {
		size *= 3
	}
	g.days(func(date string, pts []gglPoint) bool {
		days++
		years[date[:4]]++
		if _, err := os.Stat(t.dayPath(date)); err != nil {
			fresh++
		}
		return true
	})
	dots := make([][2]float64, 0, len(cells))
	for c := range cells {
		dots = append(dots, [2]float64{round6((float64(c[0]) + .5) * float64(size) / 1e7), round6((float64(c[1]) + .5) * float64(size) / 1e7)})
	}
	return map[string]any{"files": g.files, "other": g.other, "points": len(g.raw), "days": days, "newDays": fresh, "years": years, "names": len(g.names),
		"first": g.raw[0].t, "last": g.raw[len(g.raw)-1].t, "dots": dots}
}

// googleFile reads what the browser sends: a file, that file made smaller on the way, or a ZIP.
func (t *Timeline) googleFile(g *gglImport, body io.Reader, gz bool) error {
	if gz {
		z, err := gzip.NewReader(body)
		if err != nil {
			return errors.New("the file didn't arrive whole: try again")
		}
		body = io.LimitReader(z, gglMaxBody)
	}
	b := bufio.NewReader(body)
	if h, _ := b.Peek(4); string(h) != "PK\x03\x04" {
		err := g.read(b)
		if err == nil {
			g.files++
		}
		return err
	}
	f, err := os.CreateTemp(t.dir, ".google-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := io.Copy(f, b); err != nil {
		return fmt.Errorf("the ZIP didn't arrive whole: %w", err)
	}
	return g.readZip(f)
}

func (t *Timeline) googleRoutes(mux *http.ServeMux, api func(func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc) {
	busy := errors.New("the last files are still being read or kept: wait a moment")
	none := errors.New("the files aren't here any more: choose them again")
	// One file after another; ?new=1 begins again.
	mux.HandleFunc("POST /api/timeline/google/file", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		if !t.gglRead.TryLock() {
			jsonErr(w, 409, busy)
			return
		}
		defer t.gglRead.Unlock()
		t.gglMu.Lock()
		g := t.googleLocked()
		if g != nil && g.busy {
			t.gglMu.Unlock()
			jsonErr(w, 409, busy)
			return
		}
		if fresh := r.URL.Query().Get("new") != ""; !fresh && g == nil {
			t.gglMu.Unlock()
			jsonErr(w, 409, none)
			return
		} else if fresh || g.total > 0 {
			g = newGglImport(time.Now())
			t.ggl = g
		}
		g.used = time.Now().Add(24 * time.Hour) // not while it's being read
		t.gglMu.Unlock()
		err := t.googleFile(g, http.MaxBytesReader(w, r.Body, gglMaxBody), r.URL.Query().Get("gz") != "")
		t.gglMu.Lock()
		g.used = time.Now()
		t.gglMu.Unlock()
		if errors.Is(err, errGglNone) && r.URL.Query().Get("one") == "" { // one of many: go on with the others
			g.other++
			err = nil
		}
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		writeJSON(w, 200, map[string]any{"files": g.files, "other": g.other})
	}))
	mux.HandleFunc("GET /api/timeline/google", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		if !t.gglRead.TryLock() {
			jsonErr(w, 409, busy)
			return
		}
		defer t.gglRead.Unlock()
		t.gglMu.Lock()
		defer t.gglMu.Unlock()
		g := t.googleLocked()
		switch {
		case g == nil:
			jsonErr(w, 404, none)
		case g.total > 0:
			writeJSON(w, 200, map[string]any{"keeping": g.busy, "done": g.done, "total": g.total, "added": g.result.Accepted, "error": g.err})
		case len(g.raw)+len(g.about) == 0:
			jsonErr(w, 400, errGglNone)
		default:
			v := t.googleView(g)
			if keep := t.settings().KeepDays; keep > 0 {
				v["keepDays"] = keep
			}
			writeJSON(w, 200, v)
		}
	}))
	mux.HandleFunc("POST /api/timeline/google", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		if !t.gglRead.TryLock() {
			jsonErr(w, 409, busy)
			return
		}
		defer t.gglRead.Unlock()
		t.gglMu.Lock()
		defer t.gglMu.Unlock()
		g := t.googleLocked()
		if g == nil || g.total > 0 || len(g.raw)+len(g.about) == 0 {
			jsonErr(w, 409, none)
			return
		}
		g.order()
		g.days(func(string, []gglPoint) bool { g.total++; return true })
		g.busy = true
		go t.keepGoogle(g)
		writeJSON(w, 200, map[string]any{"keeping": true, "total": g.total})
	}))
	mux.HandleFunc("DELETE /api/timeline/google", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		t.gglMu.Lock()
		if t.ggl != nil && !t.ggl.busy {
			t.ggl = nil
		}
		t.gglMu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}

// gglLeftovers removes a ZIP that a stopped hub left behind.
func gglLeftovers(dir string) {
	l, _ := filepath.Glob(filepath.Join(dir, ".google-*.zip"))
	for _, f := range l {
		_ = os.Remove(f)
	}
}
