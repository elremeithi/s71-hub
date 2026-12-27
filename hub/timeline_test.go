package main

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func timelineEnv(t *testing.T) (*Hub, http.Handler, string, string) {
	t.Helper()
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.approvals, h.logins = newApprovals(h), newLogins(h)
	mux := http.NewServeMux()
	h.timeline.routes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Test phone", "android")
	return h, mux, rec.Header().Get("Set-Cookie"), tok
}

// tcall calls the timeline as the phone does (a bearer token) or as the page (a cookie).
func tcall(srv http.Handler, method, path, cookie, token, body string, out any) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie != "" || token != "" {
		r.Header.Set("X-S71", "1")
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if out != nil {
		_ = json.Unmarshal(w.Body.Bytes(), out)
	}
	return w
}

type synthPt struct {
	t        time.Time
	lat, lon float64
	acc      float64
}

func pointsJSON(ps []synthPt) string {
	var b strings.Builder
	b.WriteString(`{"points":[`)
	for i, p := range ps {
		if i > 0 {
			b.WriteByte(',')
		}
		acc := p.acc
		if acc == 0 {
			acc = 12
		}
		fmt.Fprintf(&b, `{"t":%d,"lat":%f,"lon":%f,"acc":%f,"speed":1.2,"alt":31,"bat":80}`, p.t.UnixMilli(), p.lat, p.lon, acc)
	}
	b.WriteString(`]}`)
	return b.String()
}

// Moves about 1.1 m per 1e-5 degrees of latitude.
const home, work = 52.5200, 52.5400 // about 2.2 km apart, on lon 13.4050

// synthDay: at home until 08:00, a 30-minute trip, at work until 17:00, back, at home. A
// point a minute while moving and every 4 minutes while still, with GPS jitter and one jump.
func synthDay(day time.Time) []synthPt {
	var ps []synthPt
	at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	jit := func(i int) float64 { return float64(i%5-2) * 0.00008 } // up to about 18 m
	stay := func(lat float64, from, to time.Time) {
		for i, t := 0, from; !t.After(to); i, t = i+1, t.Add(4*time.Minute) {
			ps = append(ps, synthPt{t: t, lat: lat + jit(i), lon: 13.4050 - jit(i)})
		}
	}
	move := func(a, b float64, from time.Time, mins int) {
		for i := 1; i < mins; i++ {
			ps = append(ps, synthPt{t: from.Add(time.Duration(i) * time.Minute), lat: a + (b-a)*float64(i)/float64(mins), lon: 13.4050})
		}
	}
	stay(home, at(6, 0), at(8, 0))
	move(home, work, at(8, 0), 30)
	stay(work, at(8, 30), at(12, 0))
	ps = append(ps, synthPt{t: at(12, 1), lat: work + 0.004, lon: 13.4050}) // a GPS jump of 440 m
	ps = append(ps, synthPt{t: at(12, 2), lat: work + 0.01, lon: 13.41, acc: 900})
	stay(work, at(12, 3), at(17, 0))
	move(work, home, at(17, 0), 25)
	stay(home, at(17, 25), at(22, 0))
	return ps
}

func TestTimelineUploadAuthAndLimits(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	body := pointsJSON(synthDay(day)[:10])

	if w := tcall(srv, "POST", "/api/timeline/points", "", "", body, nil); w.Code != 401 {
		t.Fatalf("no sign-in: %d", w.Code)
	}
	if w := tcall(srv, "POST", "/api/timeline/points", "", strings.Repeat("0", 64), body, nil); w.Code != 401 {
		t.Fatalf("unknown token: %d", w.Code)
	}
	r := httptest.NewRequest("POST", "/api/timeline/points", strings.NewReader(body)) // no X-S71
	r.Header.Set("Authorization", "Bearer "+tok)
	if w := httptest.NewRecorder(); func() int { srv.ServeHTTP(w, r); return w.Code }() != 403 {
		t.Fatal("upload without X-S71 accepted")
	}

	var res tlResult
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, body, &res); w.Code != 200 || res.Accepted != 10 || res.Duplicates != 0 {
		t.Fatalf("upload: %d %+v %s", w.Code, res, w.Body)
	}
	// the same batch again: all duplicates, nothing added
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, body, &res); w.Code != 200 || res.Accepted != 0 || res.Duplicates != 10 {
		t.Fatalf("again: %d %+v", w.Code, res)
	}
	if got := len(h.timeline.readDayLocked("2026-12-20")); got != 10 {
		t.Fatalf("%d points on disk", got)
	}
	// bad points are counted, not stored, and don't fail the batch
	bad := `{"points":[{"t":1,"lat":1,"lon":1,"acc":5},{"t":1766200000000,"lat":95,"lon":1,"acc":5},{"t":1766200000000,"lon":1,"acc":5},
		{"t":1766200000000,"lat":0,"lon":0,"acc":5},{"t":1766200000000,"lat":1,"lon":1,"acc":-1},{"t":4102444800000,"lat":1,"lon":1,"acc":5},
		{"t":1766200000001,"lat":1,"lon":1,"acc":5,"speed":-3,"bat":400}]}`
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, bad, &res); w.Code != 200 || res.Rejected != 6 || res.Accepted != 1 {
		t.Fatalf("bad points: %d %+v", w.Code, res)
	}
	p := h.timeline.readDayLocked(time.UnixMilli(1766200000001).UTC().Format(time.DateOnly))
	if len(p) != 1 || p[0].Spd != nil || p[0].Bat != nil {
		t.Fatalf("odd extras kept: %+v", p)
	}
	// too many at once, too big, not JSON
	many := make([]synthPt, tlMaxBatch+1)
	for i := range many {
		many[i] = synthPt{t: day.Add(time.Duration(i) * time.Second), lat: 1, lon: 1}
	}
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(many), nil); w.Code != 413 {
		t.Fatalf("too many: %d", w.Code)
	}
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, `{"points":[`+strings.Repeat(" ", tlMaxBody)+`]}`, nil); w.Code != 413 {
		t.Fatalf("too big: %d", w.Code)
	}
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, `nope`, nil); w.Code != 400 {
		t.Fatalf("not JSON: %d", w.Code)
	}
	// the page can read it; the status says which phone sent it
	var v map[string]any
	if w := tcall(srv, "GET", "/api/timeline", cookie, "", "", &v); w.Code != 200 || v["status"].(map[string]any)["lastDevice"] != "Test phone" {
		t.Fatalf("status: %d %v", w.Code, v)
	}
	// switched off: nothing answers
	if err := h.setService("timeline", false); err != nil {
		t.Fatal(err)
	}
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, body, nil); w.Code != 404 {
		t.Fatalf("off: %d", w.Code)
	}
}

func TestStayDetection(t *testing.T) {
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	var pts []tlPoint
	for _, p := range synthDay(day) {
		pts = append(pts, tlPoint{T: p.t.UnixMilli(), Lat: p.lat, Lon: p.lon, Acc: cmpOr(p.acc, 12)})
	}
	pts = tlUsable(pts)
	stays := detectStays(pts, 100, 10*time.Minute)
	if len(stays) != 3 {
		for _, s := range stays {
			t.Logf("%s-%s %.5f", time.UnixMilli(s.Start).UTC().Format("15:04"), time.UnixMilli(s.End).UTC().Format("15:04"), s.Lat)
		}
		t.Fatalf("%d stays, want home, work (one, despite the jump), home", len(stays))
	}
	want := []struct {
		lat        float64
		start, end string
	}{{home, "06:00", "08:00"}, {work, "08:30", "17:00"}, {home, "17:25", "21:57"}}
	for i, w := range want {
		s := stays[i]
		if d := tlDist(s.Lat, s.Lon, w.lat, 13.4050); d > 30 {
			t.Errorf("stay %d is %.0f m off", i, d)
		}
		// the first minute or two of walking is still within the stay's 100 m
		near := func(ms int64, hm string) bool {
			w, _ := time.Parse("15:04", hm)
			w = day.Add(time.Duration(w.Hour())*time.Hour + time.Duration(w.Minute())*time.Minute)
			return time.UnixMilli(ms).Sub(w).Abs() <= 3*time.Minute
		}
		if !near(s.Start, w.start) || !near(s.End, w.end) {
			t.Errorf("stay %d is %s-%s, want about %s-%s", i, time.UnixMilli(s.Start).UTC().Format("15:04"), time.UnixMilli(s.End).UTC().Format("15:04"), w.start, w.end)
		}
	}
	trips := detectTrips(pts, stays, 100)
	if len(trips) != 2 {
		t.Fatalf("%d trips", len(trips))
	}
	if d := trips[0].Distance; d < 2000 || d > 2500 {
		t.Errorf("trip of %.0f m, want about 2.2 km", d)
	}
	if trips[0].Mode != "walking" && trips[0].Mode != "cycling" {
		t.Errorf("mode %q", trips[0].Mode)
	}

	// moving all the time: no stays
	var drive []tlPoint
	for i := range 60 {
		drive = append(drive, tlPoint{T: day.Add(time.Duration(i) * time.Minute).UnixMilli(), Lat: 50 + float64(i)*0.01, Lon: 8, Acc: 10})
	}
	if s := detectStays(drive, 100, 10*time.Minute); len(s) != 0 {
		t.Errorf("stays while driving: %d", len(s))
	}
	if tr := detectTrips(drive, nil, 100); len(tr) != 1 || tr[0].Mode != "driving" {
		t.Errorf("drive: %+v", tr)
	}
	// still, but too short to count
	short := []tlPoint{{T: 0, Lat: 50, Lon: 8, Acc: 5}, {T: 5 * 60_000, Lat: 50, Lon: 8, Acc: 5}}
	if s := detectStays(short, 100, 10*time.Minute); len(s) != 0 {
		t.Errorf("5 minutes counted as a stay")
	}
	// two points an hour apart at one spot (the phone's distance filter): an hour's stay
	still := []tlPoint{{T: 0, Lat: 50, Lon: 8, Acc: 5}, {T: 3600_000, Lat: 50.0001, Lon: 8, Acc: 5}}
	if s := detectStays(still, 100, 10*time.Minute); len(s) != 1 {
		t.Errorf("sparse stay not found")
	}
	if len(detectStays(nil, 100, time.Minute)) != 0 || len(detectTrips(nil, nil, 100)) != 0 {
		t.Error("empty day")
	}
}

func cmpOr(a, b float64) float64 {
	if a != 0 {
		return a
	}
	return b
}

// Every point the hub has belongs to something on the page: a stay, a trip, a short stop, or the
// ones that are too imprecise. A short stop can be named, and keeps its name when it gets longer.
func TestTimelineEveryPointShows(t *testing.T) {
	_, srv, cookie, tok := timelineEnv(t)
	type res struct {
		Path     [][]float64 `json:"path"`
		Rough    [][]float64 `json:"rough"`
		Stays    []tlStay    `json:"stays"`
		Stops    []tlStay    `json:"stops"`
		Trips    []tlTrip    `json:"trips"`
		Recorded int         `json:"recorded"`
	}
	get := func(date string) (d res) {
		t.Helper()
		if w := tcall(srv, "GET", "/api/timeline/day?tz=UTC&date="+date, cookie, "", "", &d); w.Code != 200 {
			t.Fatal(w.Body)
		}
		own := make([]int, len(d.Path))
		for _, s := range append(slices.Clone(d.Stays), d.Stops...) {
			for i := s.First; i <= s.Final; i++ {
				own[i]++
			}
		}
		for i, n := range own {
			if n > 1 {
				t.Fatalf("%s: point %d is in %d stops", date, i, n)
			}
		}
		for _, tr := range d.Trips {
			for i := tr.From; i <= tr.To; i++ {
				own[i]++
			}
		}
		if i := slices.Index(own, 0); i >= 0 || len(d.Path)+len(d.Rough) != d.Recorded {
			t.Fatalf("%s: point %d is in nothing; %d + %d of %d points", date, i, len(d.Path), len(d.Rough), d.Recorded)
		}
		return d
	}
	send := func(ps []synthPt) {
		t.Helper()
		if w := tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(ps), nil); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	send(synthDay(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)))
	if d := get("2026-12-20"); len(d.Stays) != 3 || len(d.Trips) != 2 || len(d.Rough) != 1 || d.Rough[0][3] <= tlMaxAccuracy {
		t.Fatalf("%d stays, %d trips, rough %v", len(d.Stays), len(d.Trips), d.Rough)
	}
	// the first six minutes of a recording: no stay yet, but a stop with all of its points
	at := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	var ps []synthPt
	for i := range 36 {
		ps = append(ps, synthPt{t: at.Add(time.Duration(i) * 10 * time.Second), lat: home + float64(i%3)*1e-5, lon: 13.4050})
	}
	send(ps)
	d := get("2026-12-21")
	if len(d.Stays) != 0 || len(d.Trips) != 0 || len(d.Stops) != 1 || d.Stops[0].Points != 36 || d.Stops[0].ID != itoa64(at.UnixMilli()) || d.Stops[0].Named != nil {
		t.Fatalf("a short stop: %+v", d)
	}
	s := d.Stops[0]
	if w := tcall(srv, "POST", "/api/timeline/answers", cookie, "", fmt.Sprintf(`{"from":%d,"to":%d,"lat":%f,"lon":%f,"name":"The barber"}`, s.Start, s.End, s.Lat, s.Lon), nil); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if d = get("2026-12-21"); d.Stops[0].Named == nil || d.Stops[0].Named.Name != "The barber" {
		t.Fatalf("named: %+v", d.Stops)
	}
	send([]synthPt{{t: at.Add(40 * time.Minute), lat: home, lon: 13.4050}})
	if d = get("2026-12-21"); len(d.Stops) != 0 || len(d.Stays) != 1 || d.Stays[0].Named == nil || d.Stays[0].Named.Name != "The barber" {
		t.Fatalf("now a stay: %+v", d)
	}
	// alone, or at another spot: stops of their own
	send([]synthPt{{t: at.Add(26 * time.Hour), lat: home, lon: 13.4050}, {t: at.Add(27 * time.Hour), lat: home + .0015, lon: 13.4050}})
	get("2026-12-22")
	if got := detectStops([]tlPoint{{T: 1, Lat: 1}, {T: 2, Lat: 1}, {T: 3, Lat: 1.1}, {T: 4, Lat: 1}}, nil, nil, 100); len(got) != 3 || got[0].Points != 2 || got[2].First != 3 {
		t.Errorf("stops: %+v", got)
	}
}

func TestTimelineDayAndPlaces(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(synthDay(day)), nil); w.Code != 200 {
		t.Fatal(w.Body)
	}
	type dayRes struct {
		Path  [][]float64 `json:"path"`
		Stays []tlStay    `json:"stays"`
		Trips []tlTrip    `json:"trips"`
		Skip  int         `json:"skipped"`
	}
	var d dayRes
	if w := tcall(srv, "GET", "/api/timeline/day?date=2026-12-20&tz=UTC", cookie, "", "", &d); w.Code != 200 || len(d.Stays) != 3 || len(d.Trips) != 2 || d.Skip != 1 {
		t.Fatalf("day: %d stays %d trips %d skipped %d", w.Code, len(d.Stays), len(d.Trips), d.Skip)
	}
	if d.Stays[1].Place != nil {
		t.Fatal("named before any place")
	}
	// name the work stay; the stay is named, the home ones aren't
	var pl map[string]any
	body := fmt.Sprintf(`{"name":"Office \"East\" & Co","lat":%f,"lon":%f,"radius":150}`, d.Stays[1].Lat, d.Stays[1].Lon)
	if w := tcall(srv, "POST", "/api/timeline/places", cookie, "", body, &pl); w.Code != 200 {
		t.Fatal(w.Body)
	}
	tcall(srv, "GET", "/api/timeline/day?date=2026-12-20&tz=UTC", cookie, "", "", &d)
	if d.Stays[1].Place == nil || d.Stays[1].Place.Name != `Office "East" & Co` || d.Stays[0].Place != nil || d.Stays[2].Place != nil {
		t.Fatalf("places: %+v", d.Stays)
	}
	// a smaller place nearer home: the nearest place wins; one just outside doesn't count
	h.timeline.mu.Lock()
	ps := h.timeline.places
	h.timeline.mu.Unlock()
	if p := matchPlace(home+0.0005, 13.4050, []*tlPlace{{Name: "far", Lat: home, Lon: 13.4050, Radius: 50}}); p != nil {
		t.Error("55 m away matched a 50 m place")
	}
	near := &tlPlace{Name: "near", Lat: work, Lon: 13.4050, Radius: 100}
	if p := matchPlace(work, 13.4050, append([]*tlPlace{near}, ps...)); p != near && tlDist(ps[0].Lat, ps[0].Lon, work, 13.4050) > 1 {
		t.Errorf("matched %v", p)
	}
	// bad places
	for _, b := range []string{`{"name":"","lat":1,"lon":1}`, `{"name":"x","lat":91,"lon":1}`, `{"name":"x","lat":1,"lon":1,"radius":5}`, `{"name":"` + strings.Repeat("x", 101) + `","lat":1,"lon":1}`} {
		if w := tcall(srv, "POST", "/api/timeline/places", cookie, "", b, nil); w.Code != 400 {
			t.Errorf("%s: %d", b, w.Code)
		}
	}
	// another time zone moves the day's edges
	var d2 dayRes
	tcall(srv, "GET", "/api/timeline/day?date=2026-12-20&tz=Asia/Dubai", cookie, "", "", &d2)
	if len(d2.Path) >= len(d.Path) || len(d2.Path) == 0 {
		t.Errorf("Dubai day has %d points, UTC day %d", len(d2.Path), len(d.Path))
	}
	var m struct {
		Days map[string]int `json:"days"`
	}
	tcall(srv, "GET", "/api/timeline/month?month=2026-12&tz=UTC", cookie, "", "", &m)
	if len(m.Days) != 1 || m.Days["2026-12-20"] == 0 {
		t.Errorf("month: %v", m.Days)
	}
	// the day's track as GPX
	w := tcall(srv, "GET", "/api/timeline/day.gpx?date=2026-12-20&tz=UTC", cookie, "", "", nil)
	if w.Code != 200 || strings.Count(w.Body.String(), "<trkpt") != len(d.Path) || xml.Unmarshal(w.Body.Bytes(), new(struct{})) != nil {
		t.Errorf("day GPX: %d", w.Code)
	}

	// delete the day: gone; places stay
	if w := tcall(srv, "DELETE", "/api/timeline/day?date=2026-12-20&tz=UTC", cookie, "", "", nil); w.Code != 200 {
		t.Fatal(w.Body)
	}
	tcall(srv, "GET", "/api/timeline/day?date=2026-12-20&tz=UTC", cookie, "", "", &d)
	if len(d.Path) != 0 || len(d.Stays) != 0 {
		t.Fatal("day still there")
	}
	if _, err := os.Stat(h.timeline.dayPath("2026-12-20")); !os.IsNotExist(err) {
		t.Fatal("empty day file kept")
	}
	// delete everything: the places stay, they're the ones of the Places page
	tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(synthDay(day)), nil)
	if w := tcall(srv, "DELETE", "/api/timeline", cookie, "", "", nil); w.Code != 200 {
		t.Fatal(w.Body)
	}
	var all map[string]any
	tcall(srv, "GET", "/api/timeline", cookie, "", "", &all)
	if all["days"].(float64) != 0 || len(all["places"].([]any)) != 1 {
		t.Fatalf("after deleting everything: %v", all)
	}
}

func TestTimelineRetentionAndSettings(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	now := time.Now().UTC()
	old, recent := now.AddDate(0, 0, -40), now.AddDate(0, 0, -2)
	tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON([]synthPt{{t: old, lat: 1, lon: 1}, {t: recent, lat: 1, lon: 1}}), nil)
	if n := h.timeline.prune(now); n != 0 {
		t.Fatal("pruned with keep forever")
	}
	for _, bad := range []string{`{"keepDays":12}`, `{"tileUrl":"ftp://example.com/{z}/{x}/{y}.png"}`, `{"tileUrl":"https://example.com/tiles.png"}`, `{"stayRadius":5}`, `{"stayMinutes":600}`} {
		if w := tcall(srv, "PUT", "/api/timeline/settings", cookie, "", bad, nil); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	var v map[string]any
	if w := tcall(srv, "PUT", "/api/timeline/settings", cookie, "", `{"keepDays":30,"tileUrl":"https://tiles.example.com/{z}/{x}/{y}.png","attribution":"Example tiles"}`, &v); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if v["tileUrl"] != "https://tiles.example.com/{z}/{x}/{y}.png" || v["attribution"] != "Example tiles" {
		t.Errorf("settings: %v", v)
	}
	time.Sleep(50 * time.Millisecond) // the prune started by saving
	h.timeline.prune(now)
	ds := h.timeline.dates()
	if len(ds) != 1 || ds[0] != recent.Format(time.DateOnly) {
		t.Errorf("after keeping 30 days: %v", ds)
	}
	// back to OpenStreetMap: the default credit comes back
	tcall(srv, "PUT", "/api/timeline/settings", cookie, "", `{"keepDays":0,"tileUrl":"","attribution":"x"}`, &v)
	if v["tileUrl"] != tlDefaultTiles || v["attribution"] != tlDefaultAttr {
		t.Errorf("defaults: %v", v)
	}
}

func TestTimelineLinksAndExports(t *testing.T) {
	// Organic Maps' own test cases (libs/ge0/ge0_tests/url_generator_tests.cpp)
	for _, c := range []struct {
		lat, lon float64
		want     string
	}{{-90, -180, "AAAAAAAAA"}, {90, -180, "qqqqqqqqq"}, {90, 179.999999, "_________"}, {-90, 179.999999, "VVVVVVVVV"}, {90, 0, "6qqqqqqqq"}, {-0.000001, -0.000001, "P________"}} {
		if got := ge0LatLon(c.lat, c.lon, 9); got != c.want {
			t.Errorf("ge0(%v,%v) = %s, want %s", c.lat, c.lon, got, c.want)
		}
	}
	for _, c := range []struct {
		zoom       float64
		name, want string
	}{{19, "Name", "https://omaps.app/8wAAAAAAAA/Name"}, {20, "Name", "https://omaps.app/_wAAAAAAAA/Name"}, {8.25, "Name", "https://omaps.app/RwAAAAAAAA/Name"},
		{19, "Hello World", "https://omaps.app/8wAAAAAAAA/Hello_World"}, {19, "'Hello,World!%$", "https://omaps.app/8wAAAAAAAA/%27Hello%2CWorld%21%25%24"}, {19, "", "https://omaps.app/8wAAAAAAAA"}} {
		if got := organicLink(0, 0, c.zoom, c.name); got != c.want {
			t.Errorf("organic(%v, %q) = %s, want %s", c.zoom, c.name, got, c.want)
		}
	}
	if got := geoURI(33.8904075, 35.5066454, "Falafel M. Sahyoun"); got != "geo:33.890408,35.506645?z=16&q=33.890408,35.506645(Falafel%20M.%20Sahyoun)" {
		t.Errorf("geo: %s", got)
	}
	if got := osmLink(48.858093, 2.294694); got != "https://www.openstreetmap.org/?mlat=48.858093&mlon=2.294694#map=17/48.858093/2.294694" {
		t.Errorf("osm: %s", got)
	}

	ps := []*tlPlace{{Name: `Café <Home> & "garden"`, Lat: 52.52, Lon: 13.405, Radius: 100}, {Name: "Work", Lat: -33.8688, Lon: 151.2093, Radius: 200}}
	var gpx struct {
		Wpt []struct {
			Lat  float64 `xml:"lat,attr"`
			Lon  float64 `xml:"lon,attr"`
			Name string  `xml:"name"`
		} `xml:"wpt"`
	}
	if err := xml.Unmarshal(placesGPX(ps), &gpx); err != nil || len(gpx.Wpt) != 2 || gpx.Wpt[0].Name != ps[0].Name || gpx.Wpt[1].Lon != 151.2093 {
		t.Errorf("GPX: %v %+v", err, gpx)
	}
	var kml struct {
		Doc struct {
			P []struct {
				Name   string `xml:"name"`
				Coords string `xml:"Point>coordinates"`
			} `xml:"Placemark"`
		} `xml:"Document"`
	}
	if err := xml.Unmarshal(placesKML(ps), &kml); err != nil || len(kml.Doc.P) != 2 || kml.Doc.P[0].Name != ps[0].Name || kml.Doc.P[1].Coords != "151.2093,-33.8688" {
		t.Errorf("KML: %v %+v", err, kml)
	}
	var gj struct {
		Type     string `json:"type"`
		Features []struct {
			Geometry struct {
				Coordinates []float64 `json:"coordinates"`
			} `json:"geometry"`
			Properties map[string]any `json:"properties"`
		} `json:"features"`
	}
	if err := json.Unmarshal(placesGeoJSON(ps), &gj); err != nil || gj.Type != "FeatureCollection" || len(gj.Features) != 2 ||
		gj.Features[1].Geometry.Coordinates[0] != 151.2093 || gj.Features[0].Properties["name"] != ps[0].Name {
		t.Errorf("GeoJSON: %v %+v", err, gj)
	}
	if b := placesGeoJSON(nil); !strings.Contains(string(b), `"features": []`) {
		t.Errorf("empty GeoJSON: %s", b)
	}

	// through the API, with the places' links
	_, srv, cookie, _ := timelineEnv(t)
	var p map[string]any
	tcall(srv, "POST", "/api/timeline/places", cookie, "", `{"name":"Home","lat":52.52,"lon":13.405}`, &p)
	links := p["links"].(map[string]any)
	if p["radius"].(float64) != 100 || !strings.HasPrefix(links["geo"].(string), "geo:52.52,13.405?") || !strings.HasPrefix(links["organic"].(string), "https://omaps.app/") {
		t.Errorf("place: %v", p)
	}
	for ext, typ := range map[string]string{"gpx": "application/gpx+xml", "kml": "application/vnd.google-earth.kml+xml", "geojson": "application/geo+json"} {
		w := tcall(srv, "GET", "/api/timeline/places."+ext, cookie, "", "", nil)
		if w.Code != 200 || w.Header().Get("Content-Type") != typ || !strings.Contains(w.Body.String(), "Home") || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
			t.Errorf("%s: %d %s", ext, w.Code, w.Header())
		}
	}
	if w := tcall(srv, "GET", "/api/timeline/places.gpx", "", "", "", nil); w.Code != 401 {
		t.Errorf("export without sign-in: %d", w.Code)
	}
	id := p["id"].(string)
	if w := tcall(srv, "PUT", "/api/timeline/places/"+id, cookie, "", `{"name":"Home 2","lat":52.52,"lon":13.405,"radius":80}`, &p); w.Code != 200 || p["name"] != "Home 2" {
		t.Errorf("rename: %d %v", w.Code, p)
	}
	if w := tcall(srv, "DELETE", "/api/timeline/places/"+id, cookie, "", "", nil); w.Code != 200 {
		t.Errorf("delete: %d", w.Code)
	}
	if w := tcall(srv, "DELETE", "/api/timeline/places/"+id, cookie, "", "", nil); w.Code != 404 {
		t.Errorf("delete again: %d", w.Code)
	}
}

// An app's token sends points and nothing else.
func TestTimelineAppsOnlySend(t *testing.T) {
	_, srv, cookie, tok := timelineEnv(t)
	for _, c := range [][2]string{{"GET", "/api/timeline"}, {"GET", "/api/timeline/day?date=2026-01-05"}, {"GET", "/api/timeline/month?month=2026-01"},
		{"GET", "/api/timeline/day.gpx?date=2026-01-05"}, {"GET", "/api/timeline/places.kml"}, {"DELETE", "/api/timeline"}, {"DELETE", "/api/timeline/day?date=2026-01-05"}, {"PUT", "/api/timeline/settings"}, {"POST", "/api/timeline/places"}} {
		if w := tcall(srv, c[0], c[1], "", tok, `{}`, nil); w.Code != 403 {
			t.Errorf("%s %s with an app token: %d", c[0], c[1], w.Code)
		}
	}
	if w := tcall(srv, "GET", "/api/timeline", cookie, "", "", nil); w.Code != 200 {
		t.Fatalf("web page: %d", w.Code)
	}
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, `{"points":[{"t":1767600000000,"lat":1,"lon":2,"acc":5}]}`, nil); w.Code != 200 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
}
