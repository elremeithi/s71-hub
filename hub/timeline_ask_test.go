package main

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// namesAt gives the Timeline a small list of names, each at some metres north and east of a point.
func namesAt(t *testing.T, h *Hub, lat, lon float64, rows ...string) {
	t.Helper()
	cells := map[string][]string{}
	for _, r := range rows { // "north east kind name"
		var n, e float64
		var kind string
		f := strings.SplitN(r, " ", 4)
		fmt.Sscan(f[0], &n)
		fmt.Sscan(f[1], &e)
		kind = f[2]
		la, lo := lat+n/111_195, lon+e/(111_195*0.9055) // at 25.1 degrees north
		c := fmt.Sprintf("%d,%d", int(la/0.02), int(lo/0.02))
		cells[c] = append(cells[c], fmt.Sprintf("%d\t%d\t%s\t%s\t", int(la*1e5+0.5), int(lo*1e5+0.5), kind, f[3]))
	}
	n := h.timeline.names
	_ = os.MkdirAll(n.dir, 0o700)
	if err := os.WriteFile(n.file("AE"), testNames(t, "AE", "2026-12-17", cells), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := openNames(n.file("AE"))
	if err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	n.files["AE"] = f
	n.mu.Unlock()
	_ = h.store.Update(func(st *State) error { st.Timeline.Names = []string{"AE"}; return nil })
	h.timeline.mu.Lock()
	h.timeline.cache = map[string]*tlDay{}
	h.timeline.mu.Unlock()
}

func TestTimelineLikeliest(t *testing.T) {
	loc := tlZone("Asia/Dubai")
	at := func(h, m int) time.Time { return time.Date(2026, 12, 15, h, m, 0, 0, loc) }
	name := func(n, kind string, m int) tlName { return tlName{Name: n, Kind: kind, Metres: m} }
	mall := []tlName{name("Dubai Mall", "shopping mall", 90), name("Tory", "shopping mall", 20), name("KFC in Dubai Mall", "fast food restaurant", 60), name("Zara - The Dubai Mall", "store", 70),
		name("Heathrow Airport", "airport", 160), name("Beans", "coffee shop", 22), name("Books", "store", 25), name("Threads", "store", 30), name("Shoes", "store", 24), name("The Dubai Mall Cinema", "movie theater", 80), name("Gold Dubai Mall", "store", 90)}
	street := []tlName{name("Noodles", "restaurant", 15), name("Smile", "dental clinic", 14), name("Acme Trading", "professional service", 8), name("Cash", "atm", 2), name("City Hotel", "hotel", 20)}
	for _, c := range []struct {
		what string
		s    tlSpot
		in   []tlName
		want string // "" for no name by itself
	}{
		{"an evening in a mall", tlSpot{acc: 40, from: at(18, 0), to: at(20, 0)}, mall, "Dubai Mall"},
		{"lunch", tlSpot{acc: 12, from: at(13, 0), to: at(13, 45)}, street, "Noodles"},
		{"a night", tlSpot{acc: 12, from: at(22, 0), to: at(31, 0)}, street, "City Hotel"},
		{"a night over a shop", tlSpot{acc: 12, from: at(22, 0), to: at(31, 0)}, street[:4], ""},
		{"a day at work", tlSpot{acc: 12, from: at(8, 30), to: at(17, 30)}, street, "Acme Trading"},
		{"only a cash machine", tlSpot{acc: 12, from: at(13, 0), to: at(13, 45)}, street[3:4], ""},
		{"a shop across the road", tlSpot{acc: 10, from: at(13, 0), to: at(13, 45)}, []tlName{name("Far", "restaurant", 120)}, ""},
		{"the same, with a phone that isn't sure", tlSpot{acc: 70, from: at(13, 0), to: at(13, 45)}, []tlName{name("Far", "restaurant", 120)}, "Far"},
		{"an airport that nothing speaks for", tlSpot{acc: 12, from: at(13, 0), to: at(16, 0)}, []tlName{name("Heathrow Airport", "airport", 170)}, ""},
		{"a beach", tlSpot{acc: 12, from: at(16, 0), to: at(18, 0)}, []tlName{name("Kite Beach", "beach", 120), name("Easy Fix", "automotive service", 110)}, "Kite Beach"},
		{"nothing there", tlSpot{acc: 12, from: at(16, 0), to: at(18, 0)}, nil, ""},
		{"no times", tlSpot{acc: 12}, street, "Noodles"},
	} {
		got, ok := c.s.rank(c.in, nil, 5)
		best := ""
		if ok {
			best = got[0].Name
		}
		if best != c.want {
			t.Errorf("%s: %q, not %q: %+v", c.what, best, c.want, got)
		}
		if !slices.IsSortedFunc(got, func(a, b tlName) int { return b.Sure - a.Sure }) {
			t.Errorf("%s: not in order: %+v", c.what, got)
		}
	}
	// said before: that goes a long way, but not to the next street
	near := tlSpot{acc: 12, from: at(13, 0), to: at(13, 45)}
	if got, _ := near.rank(street, map[string]int{"smile": 1}, 5); got[0].Name != "Smile" {
		t.Errorf("after saying so once: %+v", got)
	}
	// a stay over two midnights, and one that touches the night
	if !isNight(at(20, 0), at(20+34, 0)) || !isNight(at(1, 0), at(4, 30)) || isNight(at(22, 0), at(25, 0)) || isNight(at(9, 0), at(18, 0)) {
		t.Error("nights")
	}
}

type askDay struct{ Stays []tlStay }

func TestTimelineAnswers(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	namesAt(t, h, 25.1, 55.2, "5 5 restaurant Noodles", "20 -15 cafe Beans", "-25 20 pharmacy Pills")
	day := func(d int) tlStay {
		t.Helper()
		var out askDay
		if w := tcall(srv, "GET", fmt.Sprintf("/api/timeline/day?date=2026-11-%02d&tz=Asia/Dubai", d), cookie, "", "", &out); w.Code != 200 || len(out.Stays) != 1 {
			t.Fatalf("day %d: %d %s", d, w.Code, w.Body)
		}
		return out.Stays[0]
	}
	noon := func(d int) time.Time { return time.Date(2026, 11, d, 9, 0, 0, 0, time.UTC) } // 13:00 there
	var pts []synthPt
	for d := 1; d <= 6; d++ {
		pts = append(pts, stayPts(noon(d), 40*time.Minute, 25.1, 55.2)...)
		pts = append(pts, synthPt{noon(d).Add(5 * time.Hour), 25.3, 55.4, 10}) // and somewhere else after
	}
	tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(pts), nil)
	auto := func(d int, want string) {
		t.Helper()
		if s := day(d); s.Named == nil || !s.Named.Auto || s.Named.Name != want || len(s.Guess) != 3 || s.Acc != 10 {
			t.Fatalf("day %d: %+v %+v, not %s by itself", d, s.Named, s.Guess, want)
		}
	}
	auto(1, "Noodles")

	say := func(want int, c, token, body string) {
		t.Helper()
		if w := tcall(srv, "POST", "/api/timeline/answers", c, token, body, nil); w.Code != want {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	stay := func(d int) string {
		s := day(d)
		return fmt.Sprintf(`"from":%d,"to":%d,"lat":%f,"lon":%f`, s.Start, s.End, s.Lat, s.Lon)
	}
	// one answer counts for that stay, and tips the scales for the others, which stay guesses
	say(200, cookie, "", `{`+stay(1)+`,"name":"Beans","kind":"cafe","plat":25.10018,"plon":55.19985}`)
	if s := day(1); s.Named == nil || s.Named.Auto || s.Named.Name != "Beans" || s.Named.Kind != "cafe" || s.Guess != nil {
		t.Fatalf("after an answer: %+v", s.Named)
	}
	sure := day(2)
	auto(2, "Beans")
	if auto(3, "Beans"); day(3).Named.Sure != sure.Named.Sure {
		t.Error("a guess made the next one more certain")
	}
	// another answer instead of the first; what's typed by hand is a name like any other
	say(200, cookie, "", `{`+stay(1)+`,"name":"  Dad's\n office "}`)
	if len(h.timeline.answers) != 1 || day(1).Named.Name != "Dad's  office" {
		t.Fatalf("%+v", h.timeline.answers)
	}
	auto(2, "Dad's  office")
	// no place at all: no name there, and the others get none by themselves until you say one again
	say(200, cookie, "", `{`+stay(1)+`,"none":true,"name":"x"}`)
	if s := day(1); s.Named == nil || !s.Named.None || s.Named.Name != "" {
		t.Fatalf("not a place: %+v", s.Named)
	}
	if s := day(2); s.Named != nil || len(s.Guess) != 3 {
		t.Fatalf("a name by itself where you said there's none: %+v", s.Named)
	}
	// taken back
	if w := tcall(srv, "DELETE", fmt.Sprintf("/api/timeline/answers?from=%d&to=%d", day(1).Start, day(1).End), cookie, "", "", nil); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	auto(1, "Noodles")

	// the phone fills in, and never over what was said on the page
	phone := func(at time.Time, name string) string {
		return fmt.Sprintf(`{"at":%d,"lat":25.1,"lon":55.2,"name":%q}`, at.UnixMilli(), name)
	}
	say(400, "", tok, phone(noon(1).Add(10*time.Minute), "Pills")) // weeks ago
	now := time.Now()
	today := now.Add(-50 * time.Minute)
	tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(stayPts(today, 40*time.Minute, 25.1, 55.2)), nil)
	last := func() *tlNamed {
		h.timeline.mu.Lock()
		defer h.timeline.mu.Unlock()
		s := h.timeline.allStaysLocked()
		x := s[len(s)-1]
		h.timeline.nameStayLocked(&x, s, time.UTC)
		return x.Named
	}
	say(200, "", tok, phone(today.Add(10*time.Minute), "Pills"))
	if n := last(); n == nil || n.Auto || n.Name != "Pills" {
		t.Fatalf("from the phone: %+v", n)
	}
	say(200, cookie, "", fmt.Sprintf(`{"from":%d,"to":%d,"lat":25.1,"lon":55.2,"name":"Beans"}`, today.UnixMilli(), today.Add(40*time.Minute).UnixMilli()))
	say(200, "", tok, phone(today.Add(20*time.Minute), "Pills"))
	if n := last(); n.Name != "Beans" {
		t.Fatalf("the phone went over the page: %+v", n)
	}
	for _, bad := range []string{`{}`, `x`, `{"at":1,"lat":25,"lon":55}`, phone(now.Add(time.Hour), "Later"), strings.Replace(phone(now, "A"), "25.1", "95", 1), phone(now, " \u202e ")} {
		say(400, "", tok, bad)
	}

	// visits are gathered by the name you gave
	var v struct {
		Named, Spots []tlVisits
	}
	tcall(srv, "GET", "/api/timeline/visits?tz=Asia/Dubai", cookie, "", "", &v)
	if len(v.Named) != 1 || v.Named[0].Name != "Beans" || v.Named[0].Count != 1 || len(v.Spots) != 1 || v.Spots[0].Count != 6 || v.Spots[0].Guess[0].Name != "Beans" {
		t.Fatalf("%+v", v)
	}
	var one struct{ List []tlVisit }
	if tcall(srv, "GET", "/api/timeline/visits/at?lat=25.1&lon=55.2&name=Beans", cookie, "", "", &one); len(one.List) != 1 {
		t.Fatalf("%+v", one)
	}
	one.List = nil
	if tcall(srv, "GET", "/api/timeline/visits/at?lat=25.1&lon=55.2", cookie, "", "", &one); len(one.List) != 6 {
		t.Fatalf("%+v", one)
	}

	// a saved place goes before it all; names by themselves can be switched off
	var p struct{ ID string }
	tcall(srv, "POST", "/api/timeline/places", cookie, "", `{"name":"Lunch","lat":25.1,"lon":55.2,"radius":60}`, &p)
	if s := day(2); s.Place == nil || s.Place.Name != "Lunch" || s.Named != nil {
		t.Fatalf("a saved place: %+v", s)
	}
	tcall(srv, "DELETE", "/api/timeline/places/"+p.ID, cookie, "", "", nil)
	auto(2, "Beans")
	tcall(srv, "PUT", "/api/timeline/settings", cookie, "", `{"noAuto":true}`, nil)
	if s := day(2); s.Named != nil || len(s.Guess) != 3 {
		t.Fatalf("switched off: %+v", s)
	}
	tcall(srv, "PUT", "/api/timeline/settings", cookie, "", `{}`, nil)

	// kept over a restart, and gone with the day and with everything
	n := len(h.timeline.answers)
	h.timeline.reload()
	if len(h.timeline.answers) != n || n != 2 {
		t.Fatalf("after a restart: %d of %d", len(h.timeline.answers), n)
	}
	tcall(srv, "DELETE", "/api/timeline/day?tz=UTC&date="+today.UTC().Format(time.DateOnly), cookie, "", "", nil)
	tcall(srv, "DELETE", "/api/timeline/day?tz=UTC&date="+now.UTC().Format(time.DateOnly), cookie, "", "", nil)
	if len(h.timeline.answers) != 0 {
		t.Fatalf("answers of a deleted day: %+v", h.timeline.answers)
	}
	say(200, cookie, "", `{`+stay(1)+`,"name":"Beans"}`)
	tcall(srv, "DELETE", "/api/timeline", cookie, "", "", nil)
	if _, err := os.Stat(filepath.Join(h.timeline.dir, "answers.json")); err == nil || len(h.timeline.answers) != 0 {
		t.Fatal("answers are left after deleting everything")
	}
}

// Where you sleep isn't the shop downstairs, by night or by day; and an answer given in the evening
// holds for the morning after.
func TestTimelineNights(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	namesAt(t, h, 25.1, 55.2, "3 3 store Rugs", "5 -5 restaurant Noodles")
	var pts []synthPt
	for d := 1; d <= 4; d++ {
		pts = append(pts, stayPts(time.Date(2026, 11, d, 18, 0, 0, 0, time.UTC), 9*time.Hour, 25.1, 55.2)...) // 22:00 to 7:00
		pts = append(pts, synthPt{time.Date(2026, 11, d+1, 5, 0, 0, 0, time.UTC), 25.3, 55.4, 10})
	}
	pts = append(pts, stayPts(time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC), 50*time.Minute, 25.1, 55.2)...)
	tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(pts), nil)
	get := func(d int) askDay {
		var out askDay
		tcall(srv, "GET", fmt.Sprintf("/api/timeline/day?date=2026-11-%02d&tz=Asia/Dubai", d), cookie, "", "", &out)
		return out
	}
	for d, n := range map[int]int{2: 2, 5: 2} {
		out := get(d)
		if len(out.Stays) != n {
			t.Fatalf("day %d: %+v", d, out.Stays)
		}
		for _, s := range out.Stays {
			if s.Named == nil || s.Named.Name != tlHomeName || !s.Named.Auto {
				t.Errorf("day %d, %v: %+v", d, time.UnixMilli(s.Start).UTC(), s.Named)
			}
		}
	}
	s := get(2).Stays[1] // the evening of the 2nd
	body := fmt.Sprintf(`{"from":%d,"to":%d,"lat":25.1,"lon":55.2,"name":"Mum's"}`, s.Start, s.End)
	if w := tcall(srv, "POST", "/api/timeline/answers", cookie, "", body, nil); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if m := get(3).Stays[0]; m.Named == nil || m.Named.Auto || m.Named.Name != "Mum's" {
		t.Errorf("the morning after: %+v", m.Named)
	}
	if m := get(5).Stays[1]; m.Named == nil || !m.Named.Auto || m.Named.Name != "Mum's" {
		t.Errorf("days later: %+v", m.Named)
	}
	// Home is somewhere else already: not a second one here
	tcall(srv, "DELETE", fmt.Sprintf("/api/timeline/answers?from=%d&to=%d", s.Start, s.End), cookie, "", "", nil)
	tcall(srv, "POST", "/api/timeline/places", cookie, "", `{"name":"home","lat":25.4,"lon":55.5}`, nil)
	if m := get(3).Stays[0]; m.Named != nil {
		t.Errorf("two homes: %+v", m.Named)
	}
}

// What the phone hears is public names, the same as anybody would, whatever is known here.
func TestTimelineNearTellsNothing(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	namesAt(t, h, 25.1, 55.2, "5 5 restaurant Noodles", "20 -15 cafe Beans")
	ask := func(c, token string) string {
		t.Helper()
		from := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC).UnixMilli()
		w := tcall(srv, "POST", "/api/timeline/near", c, token, fmt.Sprintf(`{"lat":25.1,"lon":55.2,"acc":12,"from":%d,"to":%d,"tz":"Asia/Dubai"}`, from, from+30*60_000), nil)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	before := ask("", tok)
	if !strings.Contains(before, `"Noodles"`) || !strings.Contains(before, `"likely":true`) || !strings.Contains(before, `"kind":"cafe"`) {
		t.Fatal(before)
	}
	// a history, places, places from the map app and answers, all right there
	var pts []synthPt
	for d := 1; d <= 20; d++ {
		pts = append(pts, stayPts(time.Date(2026, 11, d, 18, 0, 0, 0, time.UTC), 10*time.Hour, 25.1, 55.2)...)
		pts = append(pts, synthPt{time.Date(2026, 11, d+1, 9, 0, 0, 0, time.UTC), 25.3, 55.4, 10})
	}
	tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(pts), nil)
	tcall(srv, "POST", "/api/timeline/suggestions", "", tok, `{"places":[{"name":"Secret café","lat":25.1,"lon":55.2,"from":"Vela Maps"}]}`, nil)
	for d := 1; d <= 5; d++ {
		at := time.Date(2026, 11, d, 19, 0, 0, 0, time.UTC).UnixMilli()
		tcall(srv, "POST", "/api/timeline/answers", cookie, "", fmt.Sprintf(`{"at":%d,"lat":25.1,"lon":55.2,"name":"Beans"}`, at), nil)
	}
	tcall(srv, "POST", "/api/timeline/places", cookie, "", `{"name":"My flat","lat":25.1,"lon":55.2}`, nil)
	if after := ask("", tok); after != before {
		t.Errorf("the phone hears something of yours:\n%s\n%s", before, after)
	}
	if web := ask(cookie, ""); web != before {
		t.Errorf("another answer for the page: %s", web)
	}
	for _, body := range []string{`x`, `{"lat":95,"lon":1}`, `{"lat":1,"lon":181}`, `{"lat":1,"lon":1,"acc":-1}`} {
		if w := tcall(srv, "POST", "/api/timeline/near", "", tok, body, nil); w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	// a stolen token can't sweep a town
	last := 0
	for range tlNearAsks {
		last = tcall(srv, "POST", "/api/timeline/near", "", tok, `{"lat":25.1,"lon":55.2}`, nil).Code
	}
	if last != 429 {
		t.Errorf("no end to the questions: %d", last)
	}
	for _, c := range [][2]string{{"GET", "/answers"}, {"DELETE", "/answers?from=0&to=99999999999999"}, {"GET", "/near"}, {"GET", "/day?date=2026-11-01"}} {
		if w := tcall(srv, c[0], "/api/timeline"+c[1], "", tok, "", nil); w.Code < 400 {
			t.Errorf("an app's token may %s %s: %d", c[0], c[1], w.Code)
		}
	}
	if !appMay(httptest.NewRequest("POST", "/api/timeline/near", nil)) || appMay(httptest.NewRequest("DELETE", "/api/timeline/answers", nil)) {
		t.Error("the list of what apps may do")
	}
	if len(h.timeline.answers) != 5 {
		t.Error("answers are gone")
	}
}
