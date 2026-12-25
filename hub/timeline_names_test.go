package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// stayPts are points at one spot, every five minutes.
func stayPts(from time.Time, d time.Duration, lat, lon float64) []synthPt {
	var out []synthPt
	for t := time.Duration(0); t <= d; t += 5 * time.Minute {
		out = append(out, synthPt{from.Add(t), lat, lon, 10})
	}
	return out
}

func TestTimelineVisits(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	day := func(d, hour int) time.Time { return time.Date(2026, 11, d, hour, 0, 0, 0, time.UTC) }
	var pts []synthPt
	for d := 1; d <= 3; d++ { // at home each night, over midnight, and in the same café each noon
		pts = append(pts, stayPts(day(d, 11), time.Hour, 25.1001, 55.2+float64(d)*0.0001)...)
		pts = append(pts, stayPts(day(d, 20), 9*time.Hour, 25.2, 55.3)...)
	}
	pts = append(pts, stayPts(day(2, 15), 30*time.Minute, 25.4, 55.5)...) // somewhere once
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(pts), nil); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := tcall(srv, "POST", "/api/timeline/places", cookie, "", `{"name":"Home","lat":25.2,"lon":55.3,"radius":100}`, nil); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var v struct {
		Places, Spots []tlVisits
		Once          int
	}
	tcall(srv, "GET", "/api/timeline/visits", cookie, "", "", &v)
	if len(v.Places) != 1 || v.Places[0].Name != "Home" || v.Places[0].Count != 3 || v.Places[0].Total != (27*time.Hour).Milliseconds() {
		t.Fatalf("home should have three nights of nine hours, each one visit: %+v", v.Places)
	}
	if len(v.Spots) != 1 || v.Spots[0].Count != 3 || v.Once != 1 || v.Spots[0].First != day(1, 11).UnixMilli() || v.Spots[0].Last != day(3, 11).UnixMilli() {
		t.Fatalf("the café should have three visits, and one spot was visited once: %+v, %d once", v.Spots, v.Once)
	}
	var at struct{ List []tlVisit }
	tcall(srv, "GET", fmt.Sprintf("/api/timeline/visits/at?lat=%f&lon=%f", v.Spots[0].Lat, v.Spots[0].Lon), cookie, "", "", &at)
	if len(at.List) != 3 || at.List[0].Start != day(3, 11).UnixMilli() {
		t.Fatalf("the café's visits, newest first: %+v", at.List)
	}
	if w := tcall(srv, "GET", "/api/timeline/visits/at?lat=1&lon=1", cookie, "", "", nil); w.Code != 404 {
		t.Fatal("a spot never visited has visits", w.Code)
	}

	// Naming the café moves its visits there; a day deleted takes its visits with it.
	var p struct{ ID string }
	tcall(srv, "POST", "/api/timeline/places", cookie, "", `{"name":"The café","lat":25.1001,"lon":55.2002,"radius":100}`, &p)
	tcall(srv, "DELETE", "/api/timeline/day?date=2026-11-03&tz=UTC", cookie, "", "", nil)
	v.Places, v.Spots = nil, nil
	tcall(srv, "GET", "/api/timeline/visits", cookie, "", "", &v)
	if len(v.Places) != 2 || v.Places[1].Count != 2 || len(v.Spots) != 0 || v.Places[0].Count != 2+1 {
		t.Fatalf("after naming and deleting a day: %+v %+v", v.Places, v.Spots)
	}

	// The list for Vela Maps, in its own form.
	w := tcall(srv, "GET", "/api/timeline/places.vela.json?tz=Asia/Dubai", cookie, "", "", nil)
	var lists []struct {
		ID, Name, Icon string
		Color          int64
		Places         []struct {
			ID, Name, Note string
			Lat, Lng       float64
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &lists); err != nil || len(lists) != 1 || !strings.HasPrefix(lists[0].ID, "list:raidpilot:") || len(lists[0].Places) != 2 {
		t.Fatalf("%v %s", err, w.Body)
	}
	if c := lists[0].Places[1]; c.Name != "The café" || c.Lat != 25.1001 || c.Lng != 55.2002 || c.Note != "2 visits, last on 2 Nov 2026" || c.ID != "raidpilot:"+p.ID {
		t.Fatalf("%+v", c)
	}
	_ = h
}

// testNames is a file of place names as placenames/build.py makes it.
func testNames(t *testing.T, id, made string, rows map[string][]string) []byte {
	t.Helper()
	cells, body, n := map[string][2]int64{}, bytes.Buffer{}, 0
	for cell, lines := range rows {
		var z bytes.Buffer
		w := gzip.NewWriter(&z)
		fmt.Fprint(w, strings.Join(lines, "\n")+"\n")
		w.Close()
		cells[cell] = [2]int64{int64(body.Len()), int64(z.Len())}
		body.Write(z.Bytes())
		n += len(lines)
	}
	head, _ := json.Marshal(map[string]any{"v": 1, "id": id, "made": made, "count": n, "cell": 0.02, "cells": cells}) // on one line
	return append(append(head, '\n'), body.Bytes()...)
}

func TestTimelinePlaceNames(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	file := testNames(t, "AE", "2026-12-17", map[string][]string{
		// 25.1/0.02 = 1255, 55.2/0.02 = 2760; the second is just over the edge of the first's square
		"1255,2760": {"2510010\t5520010\tcoffee_shop\tThe Bean\tالحبة", "2511500\t5521500\tbank\tFar Bank\t"},
		"1255,2759": {"2510005\t5519990\tbakery\tCrumbs\t", "bad line", "x\ty\tz\tNo\t"},
	})
	sum := sha256.Sum256(file)
	index := func(made, hash string) []byte {
		return mustJSON(map[string]any{"v": 1, "countries": []map[string]any{{"id": "AE", "count": 3, "size": len(file), "made": made, "sha256": hash}}})
	}
	files := map[string][]byte{"/index.json": index("2026-12-17", hex.EncodeToString(sum[:])), "/ae.names": file}
	var asked []string
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		if b, ok := files[r.URL.Path]; ok {
			_, _ = w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	defer web.Close()
	n := h.timeline.names
	n.url = web.URL + "/"

	if w := tcall(srv, "PUT", "/api/timeline/names/countries", cookie, "", `{"countries":["../x"]}`, nil); w.Code != 400 {
		t.Fatal("a country that isn't one was taken", w.Code)
	}
	if err := h.store.Update(func(s *State) error { s.Timeline.Names = []string{"AE"}; return nil }); err != nil {
		t.Fatal(err)
	}
	n.update(context.Background())
	if n.err != "" || n.files["AE"] == nil {
		t.Fatal("the names didn't arrive:", n.err)
	}
	var got struct{ Names []tlName }
	tcall(srv, "GET", "/api/timeline/names?lat=25.1&lon=55.2", cookie, "", "", &got)
	if len(got.Names) != 2 || got.Names[0].Name != "Crumbs" || got.Names[1].Name != "The Bean" || got.Names[1].Kind != "coffee shop" || got.Names[1].Other != "الحبة" || got.Names[0].Metres > 15 {
		t.Fatalf("%+v", got.Names)
	}
	if strings.Contains(strings.Join(asked, " "), "25.1") || len(asked) != 2 {
		t.Fatal("asked elsewhere about a spot:", asked)
	}

	// What the phone's map app knows comes first; an app can send it but never read anything.
	send := `{"places":[{"name":"Bean & Co\u202e\n","lat":25.10001,"lon":55.20002,"from":"Vela Maps"},{"name":"","lat":1,"lon":1},{"name":"Off","lat":200,"lon":1}]}`
	var r struct{ Taken int }
	if w := tcall(srv, "POST", "/api/timeline/suggestions", "", tok, send, &r); w.Code != 200 || r.Taken != 1 {
		t.Fatal(w.Code, w.Body)
	}
	tcall(srv, "POST", "/api/timeline/suggestions", "", tok, send, &r)
	if r.Taken != 1 || len(h.timeline.hints) != 1 {
		t.Fatal("sent twice:", r.Taken, len(h.timeline.hints))
	}
	got.Names = nil
	tcall(srv, "GET", "/api/timeline/names?lat=25.1&lon=55.2", cookie, "", "", &got)
	if len(got.Names) != 3 || got.Names[0].Name != "Bean & Co" || got.Names[0].From != "Vela Maps" {
		t.Fatalf("%+v", got.Names)
	}
	for _, c := range [][2]string{{"GET", "/names?lat=25.1&lon=55.2"}, {"GET", "/visits"}, {"GET", "/visits/at?lat=25.1&lon=55.2"}, {"GET", "/names/countries"}, {"DELETE", "/suggestions"}, {"GET", "/places.vela.json"}, {"PUT", "/names/countries"}} {
		if w := tcall(srv, c[0], "/api/timeline"+c[1], "", tok, "", nil); w.Code != 403 {
			t.Errorf("an app's token may %s %s: %d", c[0], c[1], w.Code)
		}
	}
	if !appMay(httptest.NewRequest("POST", "/api/timeline/suggestions", nil)) || appMay(httptest.NewRequest("GET", "/api/timeline/visits", nil)) {
		t.Error("the list of what apps may do")
	}

	// A stay without a name says what may be there, until it has one.
	pts := stayPts(time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC), time.Hour, 25.1, 55.2)
	tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(pts), nil)
	var day struct{ Stays []tlStay }
	tcall(srv, "GET", "/api/timeline/day?date=2026-11-01&tz=UTC", cookie, "", "", &day)
	if len(day.Stays) != 1 || len(day.Stays[0].Guess) != 3 || day.Stays[0].Guess[0].Name != "Bean & Co" {
		t.Fatalf("%+v", day.Stays)
	}
	tcall(srv, "DELETE", "/api/timeline/suggestions", cookie, "", "", nil)
	day.Stays = nil
	tcall(srv, "GET", "/api/timeline/day?date=2026-11-01&tz=UTC", cookie, "", "", &day)
	if day.Stays[0].Guess[0].Name != "Crumbs" {
		t.Fatalf("%+v", day.Stays[0].Guess)
	}

	// A newer list that arrives damaged leaves the old one; the page's other settings keep the
	// countries; and a country no longer chosen is removed.
	files["/index.json"], n.when = index("2027-01-21", strings.Repeat("0", 64)), time.Time{}
	n.update(context.Background())
	if n.err == "" || n.files["AE"].Made != "2026-12-17" {
		t.Fatal("a damaged list was used")
	}
	if left, _ := filepath.Glob(filepath.Join(n.dir, "*.new")); len(left) != 0 {
		t.Fatal(left)
	}
	tcall(srv, "PUT", "/api/timeline/settings", cookie, "", `{"names":["XX"],"keepDays":0}`, nil)
	if s := h.timeline.settings().Names; len(s) != 1 || s[0] != "AE" {
		t.Fatal("the other settings changed the countries:", s)
	}
	if m := newPlaceNames(h.timeline); m.files["AE"] == nil {
		t.Fatal("the names aren't there after a restart")
	}
	_ = h.store.Update(func(s *State) error { s.Timeline.Names = nil; return nil })
	n.update(context.Background())
	if _, err := os.Stat(n.file("AE")); err == nil || len(n.within(25.1, 55.2, namesReach)) != 0 {
		t.Fatal("a country no longer chosen is still here")
	}
}

// TestPlaceNamesMade reads the files placenames/build.py made, in the workflow that publishes them.
func TestPlaceNamesMade(t *testing.T) {
	dir := os.Getenv("PLACE_NAMES")
	if dir == "" {
		t.Skip("PLACE_NAMES isn't set")
	}
	var x nameIndex
	b, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil || json.Unmarshal(b, &x) != nil || x.V != 1 || len(x.Countries) < 200 {
		t.Fatalf("the index: %v, %d countries", err, len(x.Countries))
	}
	for _, c := range x.Countries {
		b, err := os.ReadFile(filepath.Join(dir, strings.ToLower(c.ID)+".names"))
		if err != nil {
			t.Fatal(err)
		}
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != c.SHA256 || int64(len(b)) != c.Size || c.Size > namesMaxFile {
			t.Errorf("%s isn't what the index says", c.ID)
		}
		f, err := openNames(filepath.Join(dir, strings.ToLower(c.ID)+".names"))
		if err != nil || f.ID != c.ID || f.Count != c.Count {
			t.Errorf("%s: %v", c.ID, err)
		}
	}
	// A few spots everyone knows: a large mall, a museum and a park have shops and cafés by them.
	for _, s := range []struct {
		country  string
		lat, lon float64
	}{{"ae", 25.1972, 55.2790}, {"fr", 48.8606, 2.3376}, {"jp", 35.6595, 139.7005}} {
		f, err := openNames(filepath.Join(dir, s.country+".names"))
		if err != nil {
			t.Error(err)
			continue
		}
		got := f.near(s.lat, s.lon, namesReach)
		if len(got) < 5 {
			t.Errorf("%s: %d names", s.country, len(got))
			continue
		}
		t.Logf("%s: %d names, nearest %q", s.country, len(got), got[0].Name)
	}
}
