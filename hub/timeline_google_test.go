package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The four ways Google writes a location history, as small as they get.
const (
	gglRecords = `{"locations":[
 {"latitudeE7":251972000,"longitudeE7":552744000,"accuracy":20,"source":"WIFI","timestamp":"2019-01-05T04:00:00.000Z","activity":[{"activity":[{"type":"STILL","confidence":99}]}]},
 {"latitudeE7":251972010,"longitudeE7":552744010,"accuracy":20,"timestamp":"2019-01-05T04:00:20Z"},
 {"latitudeE7":251972020,"longitudeE7":552744020,"accuracy":20,"timestamp":"2019-01-05T04:08:00Z"},
 {"latitudeE7":252100000,"longitudeE7":552900000,"accuracy":15,"timestampMs":"1546661700000"},
 {"latitudeE7":252100000,"longitudeE7":552900000,"accuracy":18000,"timestamp":"2019-01-05T04:30:00Z"},
 {"latitudeE7":"odd","longitudeE7":552900000,"accuracy":15,"timestamp":"2019-01-05T04:31:00Z"},
 {"accuracy":15,"timestamp":"2019-01-05T04:32:00Z"},
 {"latitudeE7":252100000,"longitudeE7":4847967296,"accuracy":15,"timestamp":"2019-01-05T05:00:00Z"}
]}`
	gglMonth = `{"timelineObjects":[
 {"placeVisit":{"location":{"latitudeE7":252532000,"longitudeE7":553652000,"placeId":"x","address":"Dubai","name":"Dubai Museum"},"duration":{"startTimestamp":"2019-01-07T08:00:00Z","endTimestamp":"2019-01-07T09:05:00Z"},"placeConfidence":"HIGH_CONFIDENCE"}},
 {"activitySegment":{"startLocation":{"latitudeE7":252532000,"longitudeE7":553652000},"endLocation":{"latitudeE7":252732000,"longitudeE7":553652000},"duration":{"startTimestampMs":"1546851900000","endTimestampMs":"1546852500000"},"waypointPath":{"waypoints":[{"latE7":252582000,"lngE7":553652000}]}}},
 {"placeVisit":{"location":{"name":"A guess"},"centerLatE7":252732000,"centerLngE7":553652000,"duration":{"startTimestamp":"2019-01-07T09:15:00Z","endTimestamp":"2019-01-07T09:20:00Z"},"placeConfidence":"LOW_CONFIDENCE"}}
]}`
	gglAndroid = `{"semanticSegments":[
 {"startTime":"2024-06-15T09:00:00.000+02:00","endTime":"2024-06-15T10:00:00.000+02:00","visit":{"topCandidate":{"placeId":"c","placeLocation":{"latLng":"48.8566°, 2.3522°"}}}},
 {"startTime":"2024-06-15T10:00:00.000+02:00","endTime":"2024-06-15T10:30:00.000+02:00","activity":{"start":{"latLng":"48.8566°, 2.3522°"},"end":{"latLng":"48.8606°, 2.3376°"}}},
 {"startTime":"2024-06-15T12:00:00.000+02:00","endTime":"2024-06-15T14:00:00.000+02:00","timelinePath":[{"point":"48.8606°, 2.3376°","time":"2024-06-15T12:35:00.000+02:00"}]}],
 "rawSignals":[{"position":{"LatLng":"48.8567°, 2.3523°","accuracyMeters":15,"timestamp":"2024-06-15T07:31:00.000Z"}},{"wifiScan":{"devicesRecords":[]}}],
 "userLocationProfile":{"frequentPlaces":[]}}`
	gglIPhone = `[
 {"endTime":"2023-08-27T17:04:26.999-05:00","startTime":"2023-08-27T16:48:56.000-05:00","visit":{"topCandidate":{"placeLocation":"geo:27.720022,-97.347951"}}},
 {"endTime":"2023-08-28T00:00:00.000Z","startTime":"2023-08-27T22:30:00.000Z","timelinePath":[{"point":"geo:27.701123,-97.362988","durationMinutesOffsetFromStartTime":"4"}]},
 {"startTime":"2023-08-27T14:48:56.000-06:00","timelineMemory":{"destinations":[]}}
]`
)

// gglShow writes points as "0105 04:00 25.1972 55.2744".
func gglShow(pts []gglPoint) []string {
	out := []string{}
	for _, p := range pts {
		lat, lon := p.at()
		out = append(out, fmt.Sprintf("%s %.4f %.4f", time.UnixMilli(p.t).UTC().Format("0102 15:04"), lat, lon))
	}
	return out
}

func TestGoogleFormats(t *testing.T) {
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		// 04:08 is the last moment before moving on; 18 km off and 484° east are left out or put right
		{"Records.json", gglRecords, []string{"0105 04:00 25.1972 55.2744", "0105 04:08 25.1972 55.2744", "0105 04:15 25.2100 55.2900", "0105 05:00 25.2100 55.3000"}},
		{"a month", gglMonth, []string{"0107 08:00 25.2532 55.3652", "0107 08:10 25.2532 55.3652", "0107 08:20 25.2532 55.3652", "0107 08:30 25.2532 55.3652", "0107 08:40 25.2532 55.3652", "0107 08:50 25.2532 55.3652",
			"0107 09:00 25.2532 55.3652", "0107 09:05 25.2532 55.3652", "0107 09:07 25.2582 55.3652", "0107 09:15 25.2732 55.3652", "0107 09:20 25.2732 55.3652"}},
		// 7:31 was measured, so the visit's own points near it aren't needed
		{"Android", gglAndroid, []string{"0615 07:00 48.8566 2.3522", "0615 07:10 48.8566 2.3522", "0615 07:20 48.8566 2.3522", "0615 07:31 48.8567 2.3523", "0615 07:50 48.8566 2.3522", "0615 08:00 48.8566 2.3522", "0615 08:30 48.8606 2.3376", "0615 10:35 48.8606 2.3376"}},
		{"iPhone", gglIPhone, []string{"0827 21:48 27.7200 -97.3480", "0827 21:58 27.7200 -97.3480", "0827 22:04 27.7200 -97.3480", "0827 22:34 27.7011 -97.3630"}},
		{"with a mark at the start", "\ufeff" + gglIPhone, []string{"0827 21:48 27.7200 -97.3480", "0827 21:58 27.7200 -97.3480", "0827 22:04 27.7200 -97.3480", "0827 22:34 27.7011 -97.3630"}},
	} {
		g := newGglImport(time.Now())
		if err := g.read(strings.NewReader(c.text)); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		g.order()
		if got := gglShow(g.raw); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n  %s\nnot\n  %s", c.name, strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))
		}
		// cut off anywhere it says so, or takes what it is, and never fails
		for i := range c.text {
			_ = newGglImport(time.Now()).read(strings.NewReader(c.text[:i]))
		}
	}
	for _, other := range []string{"", "  ", "hello", `{"deviceSettings":[{"a":1}]}`, `["a",1,null]`, `{"locations":{}}`, `{"timelineEdits":[{"deviceId":"1"}]}`, `null`, `{"locations":[]}`} {
		if err := newGglImport(time.Now()).read(strings.NewReader(other)); err == nil {
			t.Errorf("took %q for a location history", other)
		}
	}
	if err := newGglImport(time.Now()).read(strings.NewReader(gglRecords[:len(gglRecords)-40])); err == nil || !strings.Contains(err.Error(), "cut off") {
		t.Errorf("a file that's cut off: %v", err)
	}
}

func TestGoogleIntoTheTimeline(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	tl := h.timeline
	// The phone recorded a bit of that day itself, a little elsewhere.
	lat, lon := 25.0, 55.0
	if _, err := tl.add([]tlIn{{T: time.Date(2019, 1, 7, 8, 30, 0, 0, time.UTC).UnixMilli(), Lat: &lat, Lon: &lon, Acc: 5}}, "Test phone"); err != nil {
		t.Fatal(err)
	}
	if _, err := tl.addHints([]tlHint{{Name: "Mine", Lat: 25, Lon: 55, From: "Vela Maps"}}); err != nil {
		t.Fatal(err)
	}
	for _, tk := range []string{tok, ""} {
		for _, c := range []string{"POST /api/timeline/google/file?new=1", "GET /api/timeline/google", "POST /api/timeline/google", "DELETE /api/timeline/google"} {
			m, p, _ := strings.Cut(c, " ")
			if w := tcall(srv, m, p, "", tk, gglMonth, nil); w.Code != 401 && w.Code != 403 {
				t.Errorf("%s with token %q: %d", c, tk, w.Code)
			}
		}
	}
	if w := tcall(srv, "GET", "/api/timeline/google", cookie, "", "", nil); w.Code != 404 {
		t.Errorf("nothing was read yet: %d", w.Code)
	}
	if w := tcall(srv, "POST", "/api/timeline/google/file?new=1&one=1", cookie, "", `{"a":1}`, nil); w.Code != 400 || !strings.Contains(w.Body.String(), "Records.json") {
		t.Errorf("another file: %d %s", w.Code, w.Body)
	}

	// A ZIP as Takeout makes it, and one file sent smaller on the way.
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	for n, s := range map[string]string{"Takeout/Location History (Timeline)/Records.json": gglRecords, "Takeout/Location History (Timeline)/Settings.json": `{"deviceSettings":[]}`, "Takeout/archive_browser.html": "<html>",
		"Takeout/Location History (Timeline)/Semantic Location History/2019/2019_JANUARY.json": gglMonth} {
		w, _ := zw.Create(n)
		_, _ = w.Write([]byte(s))
	}
	_ = zw.Close()
	var gz bytes.Buffer
	gw := gzip.NewWriter(&gz)
	_, _ = gw.Write([]byte(gglAndroid))
	_ = gw.Close()
	if w := tcall(srv, "POST", "/api/timeline/google/file?new=1", cookie, "", z.String(), nil); w.Code != 200 {
		t.Fatalf("the ZIP: %d %s", w.Code, w.Body)
	}
	if w := tcall(srv, "POST", "/api/timeline/google/file?gz=1", cookie, "", gz.String(), nil); w.Code != 200 {
		t.Fatalf("a small one: %d %s", w.Code, w.Body)
	}
	if l, _ := filepath.Glob(filepath.Join(tl.dir, ".google-*")); len(l) != 0 {
		t.Errorf("left lying: %q", l)
	}
	var v struct {
		Files, Other, Points, Days, NewDays, Names int
		Years                                      map[string]int
		Dots                                       [][2]float64
		First, Last                                int64
	}
	if w := tcall(srv, "GET", "/api/timeline/google", cookie, "", "", &v); w.Code != 200 || v.Files != 3 || v.Other != 1 || v.Days != 3 || v.NewDays != 2 || v.Years["2019"] != 2 || v.Years["2024"] != 1 || v.Names != 1 || len(v.Dots) < 4 {
		t.Fatalf("what's in it: %d %+v", w.Code, v)
	}
	if got := len(tl.dates()); got != 1 {
		t.Fatalf("something was kept before the yes: %d days", got)
	}
	keep := func() (last map[string]any) {
		t.Helper()
		if w := tcall(srv, "POST", "/api/timeline/google", cookie, "", "", nil); w.Code != 200 {
			t.Fatalf("keeping: %d %s", w.Code, w.Body)
		}
		for range 200 {
			tcall(srv, "GET", "/api/timeline/google", cookie, "", "", &last)
			if last["keeping"] == false {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("it never ended")
		return
	}
	if r := keep(); r["error"] != "" || r["done"] != 3.0 || r["total"] != 3.0 {
		t.Errorf("after keeping: %v", r)
	}
	if w := tcall(srv, "POST", "/api/timeline/google", cookie, "", "", nil); w.Code != 409 {
		t.Errorf("kept twice: %d", w.Code)
	}
	if got := tl.dates(); !slices.Equal(got, []string{"2019-01-05", "2019-01-07", "2024-06-15"}) {
		t.Errorf("days: %q", got)
	}
	// Nothing within a quarter of an hour of what the phone recorded.
	for _, p := range tl.readDayLocked("2019-01-07") {
		at := time.UnixMilli(p.T).UTC().Format("15:04")
		if p.Fill && at > "08:15" && at < "08:45" {
			t.Errorf("Google's point at %s is beside the phone's own", at)
		}
	}
	names := []string{}
	for _, x := range tl.hints {
		names = append(names, x.From+": "+x.Name)
	}
	if !slices.Equal(names, []string{"Vela Maps: Mine", "Google Maps: Dubai Museum"}) {
		t.Errorf("names: %q", names)
	}
	// Photos find their place in it.
	if la, lo, m, ok := tl.whereAt(time.Date(2019, 1, 5, 4, 5, 0, 0, time.UTC)); !ok || m > 300 || tlDist(la, lo, 25.1972, 55.2744) > 100 {
		t.Errorf("where at: %v %v %v %v", la, lo, m, ok)
	}
	// Again: nothing twice.
	count := func() (n int) {
		for _, d := range tl.dates() {
			n += len(tl.readDayLocked(d))
		}
		return
	}
	was := count()
	tcall(srv, "POST", "/api/timeline/google/file?new=1", cookie, "", z.String(), nil)
	if r := keep(); r["added"] != 0.0 || count() != was {
		t.Errorf("the same files again: %v, %d points and then %d", r, was, count())
	}
	// The dots are where the points are, also west of Greenwich.
	tcall(srv, "POST", "/api/timeline/google/file?new=1", cookie, "", gglIPhone, nil)
	v.Dots = nil
	tcall(srv, "GET", "/api/timeline/google", cookie, "", "", &v)
	for _, p := range v.Dots {
		if tlDist(p[0], p[1], 27.720022, -97.347951) > 200 && tlDist(p[0], p[1], 27.701123, -97.362988) > 200 {
			t.Errorf("a dot at %v", p)
		}
	}
	if len(v.Dots) != 2 {
		t.Errorf("%d dots", len(v.Dots))
	}
	// Left alone, it's forgotten.
	tl.ggl.used = time.Now().Add(-time.Hour)
	if w := tcall(srv, "GET", "/api/timeline/google", cookie, "", "", nil); w.Code != 404 {
		t.Errorf("still waiting after an hour: %d", w.Code)
	}
	if w := tcall(srv, "POST", "/api/timeline/google/file?new=1", cookie, "", "PK\x03\x04 not a zip", nil); w.Code != 400 || !strings.Contains(w.Body.String(), "ZIP") {
		t.Errorf("a broken ZIP: %d %s", w.Code, w.Body)
	}
}

// Ten years fit: a position every minute is a gigabyte or so. This tries a small part of it, and
// GOOGLE_SAMPLES can name a folder with files of your own to look at.
func TestGoogleLarge(t *testing.T) {
	var b bytes.Buffer
	b.WriteString(`{"locations":[`)
	at := time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)
	const days = 60
	for i := range days * 1440 {
		if i > 0 {
			b.WriteByte(',')
		}
		lat := 251972000
		if m := i % 1440; m > 480 && m < 540 { // an hour on the way each day
			lat += (m - 480) * 10_000
		}
		fmt.Fprintf(&b, `{"latitudeE7":%d,"longitudeE7":%d,"accuracy":20,"source":"WIFI","deviceTag":1,"timestamp":"%s"}`, lat+i%7*10, 552744000, at.Add(time.Duration(i)*time.Minute).Format(time.RFC3339))
	}
	b.WriteString(`]}`)
	g := newGglImport(time.Now())
	if err := g.read(&b); err != nil {
		t.Fatal(err)
	}
	g.order()
	if n := len(g.raw) / days; n < 150 || n > 260 {
		t.Errorf("%d points a day are left of 1440", n)
	}
	dir := os.Getenv("GOOGLE_SAMPLES")
	if dir == "" {
		return
	}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".json" {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		g := newGglImport(time.Now())
		err = g.read(f)
		raw, about := len(g.raw), len(g.about)
		g.order()
		t.Logf("%-70s %v, %d positions, %d from visits, %d names, first %v", filepath.Base(p), err, raw, about, len(g.names), gglShow(g.raw[:min(2, len(g.raw))]))
		return nil
	})
}
