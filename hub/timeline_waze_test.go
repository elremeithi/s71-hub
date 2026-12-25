package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// wazeFile is laid out as Waze's own files are: parts with a heading, a line of column names, and
// a drive on each line.
func wazeFile(rows ...string) string {
	return "\ufeffSearches\r\nTimestamp,Terms\r\n2026-12-01 09:00:00 UTC,2026-12-01 09:00:00+00(1.0 2.0)\r\n\r\n" +
		"Location details\r\nTimestamp,Coordinates\r\n" + strings.Join(rows, "\r\n") + "\r\n\r\n" +
		"Favorites\r\nName,Coordinates\r\nHome,2026-12-01 09:00:00+00(3.0 4.0)\r\n"
}

// wazeRow is a drive of n points, one every sec seconds, going north from lat, lon.
func wazeRow(at time.Time, n, sec int, lat, lon float64) string {
	var pts []string
	for i := range n {
		pts = append(pts, fmt.Sprintf("%s+00(%.6f %.6f)", at.Add(time.Duration(i*sec)*time.Second).UTC().Format(time.DateTime), lon, lat+float64(i)*0.0002))
	}
	return at.UTC().Format(time.DateTime) + " UTC," + strings.Join(pts, "|")
}

func TestParseWaze(t *testing.T) {
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	at := now.Add(-48 * time.Hour)
	drives, untimed := parseWaze(wazeFile(
		wazeRow(at.Add(2*time.Hour), 31, 2, 25.18, 55.26),                                                                 // the later one first
		`2024-02-18 10:32:03 UTC,2024-02-18 10:32:03 UTC(56.9355 24.175612)|2024-02-18 10:33:03 GMT(56.9365 24.175612)`,   // before August 2024: latitude first
		`2024-01-02 10:32:03 GMT,(24.237699 56.989057)|(24.2377 56.99)`,                                                   // no times
		`2106-02-07 00:47:05 UTC,2106-02-07 00:47:05+00(24.161379 56.966374)|2161-04-06 19:14:24+00(24.161251 56.966407)`, // nonsense Waze really writes
		`2026-12-23 08:00:00 UTC,2026-12-23 08:00:00+00(55.0 25.0)`,                                                       // one point is no drive
		wazeRow(at, 4, 60, 25.1, -55.2),
	), now)
	if untimed != 1 || len(drives) != 3 {
		t.Fatalf("%d drives, %d without times: %+v", len(drives), untimed, drives)
	}
	old, first, second := drives[0].points, drives[1].points, drives[2].points
	if len(old) != 2 || old[0].Lat != 56.9355 || old[0].Lon != 24.175612 {
		t.Errorf("the old way of writing: %+v", old)
	}
	if len(first) != 4 || first[0].T != at.UnixMilli() || first[0].Lat != 25.1 || first[0].Lon != -55.2 {
		t.Errorf("first drive: %+v", first)
	}
	// a minute of points two seconds apart: one in ten seconds
	if len(second) != 7 || second[6].T-second[0].T != 60_000 || second[1].T-second[0].T != 10_000 {
		t.Errorf("second drive: %+v", second)
	}
	for _, s := range []string{"", "hello", "name,lat\nHome,2026-12-01 09:00:00+00(3.0 4.0)", "Location details", wazeFile("")} {
		if d, n := parseWaze(s, now); len(d) != 0 || n != 0 {
			t.Errorf("%.30q: %d drives, %d without times", s, len(d), n)
		}
	}
}

func TestWazeDrives(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -3)
	// the phone recorded the first drive itself, once a minute
	var mine []tlIn
	for i := range 11 {
		lat, lon := 25.1+float64(i)*0.001, 55.2
		mine = append(mine, tlIn{T: day.Add(8*time.Hour + time.Duration(i)*time.Minute + 400*time.Millisecond).UnixMilli(), Lat: &lat, Lon: &lon, Acc: 10})
	}
	if _, err := h.timeline.add(mine, "Test phone"); err != nil {
		t.Fatal(err)
	}
	was := h.timeline.status
	file := wazeFile(wazeRow(day.Add(8*time.Hour), 61, 10, 25.1, 55.2), wazeRow(day.Add(12*time.Hour), 61, 10, 25.2, 55.3))

	// a lost phone's sign-in can't use it, nor can a stranger
	for _, tk := range []string{tok, ""} {
		if w := tcall(srv, "POST", "/api/timeline/waze", "", tk, file, nil); w.Code != 401 && w.Code != 403 {
			t.Errorf("without a browser's sign-in: %d", w.Code)
		}
	}
	var v struct {
		Drives, Untimed, Points, Fresh int
		First, Last                    int64
		Lines                          [][][2]float64
	}
	if w := tcall(srv, "POST", "/api/timeline/waze?check=1", cookie, "", file, &v); w.Code != 200 {
		t.Fatalf("check: %d %s", w.Code, w.Body)
	}
	if v.Drives != 2 || v.Points != 122 || v.Fresh != 61 || v.First != day.Add(8*time.Hour).UnixMilli() || len(v.Lines) != 2 || v.Lines[1][0] != [2]float64{25.2, 55.3} {
		t.Errorf("check: %+v", v)
	}
	date := day.Format(time.DateOnly)
	if n := len(h.timeline.readDayLocked(date)); n != 11 {
		t.Fatalf("looking at the file kept something: %d points", n)
	}
	var res tlResult
	tcall(srv, "POST", "/api/timeline/waze", cookie, "", file, &res)
	if res.Accepted != 61 || len(h.timeline.readDayLocked(date)) != 72 {
		t.Errorf("added: %+v", res)
	}
	if h.timeline.status != was {
		t.Errorf("it says a phone sent them: %+v", h.timeline.status)
	}
	res = tlResult{Accepted: -1}
	tcall(srv, "POST", "/api/timeline/waze", cookie, "", file, &res)
	if res.Accepted != 0 {
		t.Errorf("the same file again: %+v", res)
	}
	// the day shows both drives
	var d struct {
		Trips []tlTrip `json:"trips"`
	}
	tcall(srv, "GET", "/api/timeline/day?tz=UTC&date="+date, cookie, "", "", &d)
	if n := len(d.Trips); n == 0 || d.Trips[n-1].End != day.Add(12*time.Hour+10*time.Minute).UnixMilli() || d.Trips[n-1].Via != "Waze" {
		t.Errorf("the day: %+v", d.Trips)
	}
	// more points of the same kind next to those that came before (a long drive is sent in parts),
	// but none of another kind
	lat, lon := 25.3, 55.4
	near := day.Add(12*time.Hour + 10*time.Minute + 20*time.Second).UnixMilli()
	for _, c := range []struct {
		via  string
		want int
	}{{"Vela Maps", 0}, {"Waze", 1}} {
		if res, _ := h.timeline.add([]tlIn{{T: near, Lat: &lat, Lon: &lon, Acc: 5, Via: c.via, Fill: true}}, ""); res.Accepted != c.want {
			t.Errorf("a later point from %s: %+v", c.via, res)
		}
	}
	if w := tcall(srv, "POST", "/api/timeline/waze?check=1", cookie, "", "a,b\n1,2", nil); w.Code != 400 || !strings.Contains(w.Body.String(), "account_activity") {
		t.Errorf("another file: %d %s", w.Code, w.Body)
	}
	if got := wazeLink(25.1, -55.2); got != "https://waze.com/ul?ll=25.1%2C-55.2&navigate=yes" {
		t.Error(got)
	}
}

// The phone says which map app led the way; the trip says so when it did for a good part of it.
func TestTripWith(t *testing.T) {
	_, srv, cookie, tok := timelineEnv(t)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -2)
	var body []string
	for i := range 40 {
		via := ""
		if i >= 6 {
			via = `,"via":"Ungoogled Maps"`
		}
		body = append(body, fmt.Sprintf(`{"t":%d,"lat":%.5f,"lon":55.2,"acc":5,"speed":15%s}`, day.Add(9*time.Hour+time.Duration(i)*10*time.Second).UnixMilli(), 25+float64(i)*0.0013, via))
	}
	var res tlResult
	tcall(srv, "POST", "/api/timeline/points", "", tok, `{"points":[`+strings.Join(body, ",")+`]}`, &res)
	if res.Accepted != 40 {
		t.Fatalf("%+v", res)
	}
	var d struct {
		Trips []tlTrip `json:"trips"`
	}
	tcall(srv, "GET", "/api/timeline/day?tz=UTC&date="+day.Format(time.DateOnly), cookie, "", "", &d)
	if len(d.Trips) != 1 || d.Trips[0].Via != "Ungoogled Maps" || d.Trips[0].Mode != "driving" {
		t.Errorf("%+v", d.Trips)
	}
	some := make([]tlPoint, 20)
	for i := range 4 {
		some[i].Via = "Waze"
	}
	if got := tlVia(some); got != "" {
		t.Errorf("a fifth of the way: %q", got)
	}
	some[4].Via = "Waze"
	if got := tlVia(some); got != "Waze" {
		t.Errorf("a quarter of the way: %q", got)
	}
	// how it's kept: as before without an app, so older days stay as they are
	if b := string(mustJSON(tlPoint{T: 1, Lat: 2, Lon: 3, Acc: 4})); strings.Join(strings.Fields(b), "") != "[1,2,3,4,null,null,null]" {
		t.Error(b)
	}
}

// Two drives with nothing recorded between them are two trips; a flight stays one.
func TestTripsApart(t *testing.T) {
	var pts []tlPoint
	drive := func(at time.Duration, n int, lat, step float64) {
		for i := range n {
			pts = append(pts, tlPoint{T: (at + time.Duration(i)*time.Minute).Milliseconds(), Lat: lat + float64(i)*step, Lon: 55, Acc: 10})
		}
	}
	drive(8*time.Hour, 10, 25, 0.005)
	drive(15*time.Hour, 10, 25.01, 0.005) // 4 km from where the first one ended
	if got := detectTrips(pts, nil, 100); len(got) != 2 || got[0].End != pts[9].T || got[1].Start != pts[10].T || got[1].From != 10 {
		t.Errorf("%+v", got)
	}
	drive(19*time.Hour, 5, 40, 0.005) // 1,600 km on, 4 hours later
	if got := detectTrips(pts, nil, 100); len(got) != 2 || got[1].To != len(pts)-1 {
		t.Errorf("with a flight: %+v", got)
	}
}
