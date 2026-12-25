package main

import (
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTimelineAwayStretches(t *testing.T) {
	h, _, _, _ := timelineEnv(t)
	tl := h.timeline
	day0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	at := func(hours float64) int64 { return day0.Add(time.Duration(hours * float64(time.Hour))).UnixMilli() }
	list := func() string {
		tl.mu.Lock()
		defer tl.mu.Unlock()
		var out []string
		for _, a := range tl.away {
			end := "on"
			if a.To != 0 {
				end = fmt.Sprint(time.Duration(a.To-day0.UnixMilli()) * time.Millisecond / time.Hour)[:0] + fmt.Sprintf("%.0f", float64(a.To-day0.UnixMilli())/3.6e6)
			}
			out = append(out, fmt.Sprintf("%.0f-%s %s/%s", float64(a.From-day0.UnixMilli())/3.6e6, end, a.Country, a.Place))
		}
		return strings.Join(out, ", ")
	}
	for _, s := range []struct {
		what           string
		on             bool
		country, place string
		hours          float64
		phone          bool
		want           string
	}{
		{"off when it's off", false, "", "", 0, false, ""},
		{"the phone never switches it on", true, "JP", "", 0, true, ""},
		{"on, before leaving", true, "JP", "Kyoto", 0, false, "0-on JP/Kyoto"},
		{"landed there", true, "JP", "", 20, true, "0-on JP/Kyoto"},
		{"switched on once more", true, "", "", 21, false, "0-on JP/Kyoto"},
		{"another town", true, "JP", "Osaka", 72, false, "0-72 JP/Kyoto, 72-on JP/Osaka"},
		{"a slip, put right", true, "JP", "Nara", 73, false, "0-72 JP/Kyoto, 72-on JP/Nara"},
		{"another country, by itself", true, "KR", "", 100, true, "0-72 JP/Kyoto, 72-100 JP/Nara, 100-on KR/"},
		{"its town, days later", true, "KR", "Seoul", 150, false, "0-72 JP/Kyoto, 72-100 JP/Nara, 100-on KR/Seoul"},
		{"back home", false, "", "", 200, false, "0-72 JP/Kyoto, 72-100 JP/Nara, 100-200 KR/Seoul"},
		{"no, not yet", true, "", "", 200.5, false, "0-72 JP/Kyoto, 72-100 JP/Nara, 100-on KR/Seoul"},
		{"now", false, "", "", 210, false, "0-72 JP/Kyoto, 72-100 JP/Nara, 100-210 KR/Seoul"},
		{"the next one, without a place", true, "", "", 500, false, "0-72 JP/Kyoto, 72-100 JP/Nara, 100-210 KR/Seoul, 500-on /"},
		{"the phone knows the country", true, "IT", "", 530, true, "0-72 JP/Kyoto, 72-100 JP/Nara, 100-210 KR/Seoul, 500-on IT/"},
		{"an old word from the phone", false, "", "", 300, false, "0-72 JP/Kyoto, 72-100 JP/Nara, 100-210 KR/Seoul"},
	} {
		if err := tl.goAway(s.on, s.country, s.place, at(s.hours), s.phone); err != nil {
			t.Fatal(err)
		}
		if got := list(); got != s.want {
			t.Errorf("%s: %s\nnot %s", s.what, got, s.want)
		}
	}
	// It's kept over a restart, and goes with old days.
	tl.reload()
	if got := list(); !strings.HasSuffix(got, "100-210 KR/Seoul") {
		t.Errorf("after a restart: %s", got)
	}
	_ = h.store.Update(func(st *State) error { st.Timeline.KeepDays = 30; return nil })
	tl.prune(day0.Add(34 * 24 * time.Hour)) // days before the 5th go
	if got := list(); got != "72-100 JP/Nara, 100-210 KR/Seoul" {
		t.Errorf("after old days went: %s", got)
	}
	if err := tl.deleteAll(); err != nil || list() != "" {
		t.Errorf("after deleting everything: %v %s", err, list())
	}
	if _, err := os.Stat(tl.awayFile()); !os.IsNotExist(err) {
		t.Error("the file is still there")
	}
}

func TestTimelineAwayNames(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	namesAt(t, h, 25.1, 55.2, "5 5 restaurant Noodles", "20 -15 cafe Beans")
	_ = h.store.Update(func(st *State) error { st.Timeline.NoAuto = true; return nil })
	noon := func(d int) time.Time { return time.Date(2026, 11, d, 9, 0, 0, 0, time.UTC) } // 13:00 there
	var pts []synthPt
	for d := 1; d <= 6; d++ {
		pts = append(pts, stayPts(noon(d), 40*time.Minute, 25.1, 55.2)...)
		pts = append(pts, stayPts(noon(d).Add(9*time.Hour), 9*time.Hour, 25.3, 55.4)...) // the night, somewhere without names
	}
	tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON(pts), nil)
	type answer struct {
		Stays []tlStay
		Away  *struct{ Country, Place string }
	}
	day := func(d int) answer {
		t.Helper()
		var out answer
		if w := tcall(srv, "GET", fmt.Sprintf("/api/timeline/day?date=2026-11-%02d&tz=Asia/Dubai", d), cookie, "", "", &out); w.Code != 200 || len(out.Stays) < 2 {
			t.Fatalf("day %d: %d %s", d, w.Code, w.Body)
		}
		return out
	}
	named := func(s tlStay) string {
		if s.Named == nil {
			return ""
		}
		return s.Named.Name
	}
	at := func(d answer, hour int) tlStay {
		for _, s := range d.Stays {
			if x := time.UnixMilli(s.Start).UTC().Hour(); x == hour {
				return s
			}
		}
		t.Fatalf("no stay at %d: %+v", hour, d.Stays)
		return tlStay{}
	}
	if d := day(3); named(at(d, 9)) != "" || d.Away != nil {
		t.Fatalf("names are only offered here: %+v", d)
	}
	// from the evening of the 2nd to the 5th
	if err := h.timeline.goAway(true, "AE", "Hatta", noon(2).Add(5*time.Hour).UnixMilli(), false); err != nil {
		t.Fatal(err)
	}
	if err := h.timeline.goAway(false, "", "", noon(5).UnixMilli(), false); err != nil {
		t.Fatal(err)
	}
	for d, want := range map[int]string{1: "", 2: "", 3: "Noodles", 4: "Noodles", 6: ""} {
		if got := named(at(day(d), 9)); got != want {
			t.Errorf("day %d: %q, not %q", d, got, want)
		}
	}
	if d := day(4); d.Away == nil || d.Away.Place != "Hatta" || d.Away.Country != "AE" {
		t.Errorf("where the day was: %+v", d.Away)
	} else if got := named(at(d, 18)); got != tlStayedName {
		t.Errorf("the night: %q %+v", got, d.Stays)
	}
	if d := day(6); d.Away != nil {
		t.Errorf("back home: %+v", d.Away)
	}
	// What you say goes before it, as ever.
	s := at(day(4), 9)
	tcall(srv, "POST", "/api/timeline/answers", cookie, "", fmt.Sprintf(`{"from":%d,"to":%d,"lat":%f,"lon":%f,"name":"Beans"}`, s.Start, s.End, s.Lat, s.Lon), nil)
	if got := at(day(4), 9).Named; got == nil || got.Name != "Beans" || got.Auto {
		t.Errorf("after an answer: %+v", got)
	}
}

func TestTimelineAwayAPI(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	namesAt(t, h, 25.1, 55.2, "5 5 restaurant Noodles")
	h.timeline.names.url = "http://127.0.0.1:9/" // nothing is fetched here
	post := func(want int, c, token, body string) map[string]any {
		t.Helper()
		out := map[string]any{}
		if w := tcall(srv, "POST", "/api/timeline/away", c, token, body, &out); w.Code != want {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
		return out
	}
	near := func() map[string]any {
		out := map[string]any{}
		tcall(srv, "POST", "/api/timeline/near", "", tok, `{"lat":25.1,"lon":55.2,"acc":10}`, &out)
		return out
	}
	sent := func() any {
		out := map[string]any{}
		tcall(srv, "POST", "/api/timeline/points", "", tok, pointsJSON([]synthPt{{time.Now(), 25.1, 55.2, 10}}), &out)
		return out["away"]
	}
	post(401, "", "", `{"on":true}`)
	post(400, cookie, "", `{"on":true,"country":"Japan"}`)
	post(400, "", tok, `nonsense`)
	if n := near(); n["likely"] != true || n["away"] != false || sent() != false {
		t.Fatalf("before: %+v", n)
	}
	// From the phone, an hour ago: it hears no more than whether it's on.
	ago := time.Now().Add(-time.Hour).UnixMilli()
	if out := post(200, "", tok, fmt.Sprintf(`{"on":true,"country":"jp","place":" Kyoto\n","at":%d}`, ago)); len(out) != 2 || out["away"] != true {
		t.Fatalf("the phone hears %+v", out)
	}
	if n := near(); n["likely"] != false || n["away"] != true || len(n["names"].([]any)) != 0 || sent() != true {
		t.Fatalf("on vacation: %+v", n)
	}
	if got := h.store.Get().Timeline.Names; len(got) != 2 || got[1] != "JP" {
		t.Errorf("the country's names: %v", got)
	}
	var page struct {
		Away struct {
			On, Names      bool
			From           int64
			Country, Place string
			Past           []tlAway
		}
	}
	tcall(srv, "GET", "/api/timeline", cookie, "", "", &page)
	if a := page.Away; !a.On || !a.Names || a.From != ago || a.Country != "JP" || a.Place != "Kyoto" || len(a.Past) != 0 {
		t.Errorf("the page: %+v", a)
	}
	// The app can't read it, or forget one.
	for _, m := range []string{"GET", "DELETE"} {
		if w := tcall(srv, m, "/api/timeline/away?from=1", "", tok, "", nil); w.Code < 400 {
			t.Errorf("%s by the app: %d", m, w.Code)
		}
	}
	if !appMay(httptest.NewRequest("POST", "/api/timeline/away", nil)) || appMay(httptest.NewRequest("DELETE", "/api/timeline/away", nil)) {
		t.Error("what apps may do")
	}
	// Which country the phone is in counts only when nobody has said.
	if out := post(200, "", tok, `{"on":true,"country":"AE","fill":true}`); out["away"] != true {
		t.Errorf("the phone hears %+v", out)
	}
	if out := post(200, cookie, "", `{"on":true}`); out["country"] != "JP" || out["place"] != "Kyoto" {
		t.Errorf("what was said is gone: %+v", out)
	}
	post(200, cookie, "", `{"on":false}`)
	if out := post(200, "", tok, `{"on":true,"country":"AE","fill":true}`); out["away"] != false {
		t.Errorf("a phone's country switched it on: %+v", out)
	}
	post(200, cookie, "", `{"on":true}`)
	tcall(srv, "DELETE", "/api/timeline/away?from=0", cookie, "", "", nil)
	// Only a phone's word can be an automatic one.
	if out := post(200, cookie, "", `{"on":true,"country":"KR","moved":true}`); out["country"] != "KR" {
		t.Errorf("from the page: %+v", out)
	}
	if out := post(200, cookie, "", `{"on":false}`); out["on"] != false || len(out["past"].([]any)) != 1 {
		t.Fatalf("off: %+v", out)
	}
	if near()["likely"] != true || sent() != false {
		t.Error("back home, it asks again")
	}
	out := map[string]any{}
	tcall(srv, "DELETE", fmt.Sprintf("/api/timeline/away?from=%d", ago), cookie, "", "", &out)
	if len(out["past"].([]any)) != 0 {
		t.Errorf("forgotten: %+v", out)
	}
	for range tlAwayPhone {
		tcall(srv, "POST", "/api/timeline/away", "", tok, `{"on":true}`, nil)
	}
	post(429, "", tok, `{"on":true}`)
}
