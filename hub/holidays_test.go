package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// holidayTestList is a small list with enough places to count as whole.
func holidayTestList(t *testing.T, made string, edit func(m map[string]any)) []byte {
	t.Helper()
	places := []any{
		map[string]any{"id": "AE", "country": "United Arab Emirates", "days": []any{[]any{"2027-01-01", 0, "official"}, []any{"2027-03-09", 1, "expected"}, []any{"2027-03-10", 2, "expected"}, []any{"2027-03-11", 2, "expected"}, []any{"2027-12-02", 3, "law"}},
			"law": map[string]string{"name": "The portal", "url": "https://example.com/law"}, "announced": []any{map[string]string{"day": "2027-01-01", "name": "The announcement; of December, 2026", "url": "https://example.com/news"}}},
		map[string]any{"id": "GB-SCT", "country": "United Kingdom", "region": "Scotland", "days": []any{[]any{"2027-01-01", 0, "official"}, []any{"2027-06-01", 4, "one"}}, "official": map[string]any{"name": "GOV.UK", "url": "https://example.com/uk", "to": 2027}},
	}
	for a := 'A'; len(places) < 210; a++ {
		for b := 'A'; b <= 'Z' && len(places) < 210; b++ {
			if id := string(a) + string(b); id != "AE" {
				places = append(places, map[string]any{"id": id, "country": id, "days": []any{[]any{"2027-01-01", 0, "agree"}}})
			}
		}
	}
	m := map[string]any{"made": made, "from": 2026, "to": 2028, "names": []string{"New Year's Day", "Eid al-Fitr", "Eid al-Fitr Holiday", "National Day", "Königstag, عيد " + strings.Repeat("ß", 60)}, "places": places}
	if edit != nil {
		edit(m)
	}
	raw, _ := json.Marshal(m)
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = z.Write(raw)
	_ = z.Close()
	return b.Bytes()
}

// The list that comes with the hub: whole, for years that matter, and never surer than it can be.
func TestHolidaysBuiltIn(t *testing.T) {
	l, err := readHolidays(holidaysBuiltIn)
	if err != nil {
		t.Fatal(err)
	}
	if l.To < l.Made.Year()+2 || len(l.byID) < 900 {
		t.Fatalf("to %d, %d places", l.To, len(l.byID))
	}
	moon := 0
	for _, p := range l.Places {
		for _, d := range p.Days {
			n := strings.ToLower(l.Names[d.Name])
			if strings.Contains(n, "eid al-") && d.Date > l.Made.Format(time.DateOnly) {
				if moon++; d.How != "expected" && d.How != "official" {
					t.Errorf("%s %s %s is given as %s, though it follows the moon", p.ID, d.Date, n, d.How)
				}
			}
			if strings.Contains(n, "estimated") {
				t.Errorf("%s %s: %s", p.ID, d.Date, n)
			}
			if d.How == "official" && p.Official == nil && len(p.Announced) == 0 || d.How == "law" && p.Law == nil {
				t.Errorf("%s %s is %s without a source", p.ID, d.Date, d.How)
			}
		}
		if p.Official != nil && p.Official.To < l.Made.AddDate(0, 3, 0).Year() {
			t.Errorf("%s: the official list ends with %d", p.ID, p.Official.To)
		}
	}
	if moon < 500 {
		t.Errorf("only %d days that follow the moon", moon)
	}
	for place, want := range map[string]string{"GB": "2027-12-27", "GB-SCT": "2027-11-30", "FR": "2027-07-14", "JP": "2027-05-05", "US": "2027-07-05", "SG": "2027-08-09", "HK": "2027-03-26"} {
		ok := false
		for _, d := range l.byID[place].Days {
			ok = ok || d.Date == want && d.How == "official"
		}
		if !ok && l.From <= 2027 {
			t.Errorf("%s has no official %s", place, want)
		}
		n := 0
		for _, d := range l.byID[place].Days {
			if d.How == "official" && strings.HasPrefix(d.Date, strconv.Itoa(l.From)) {
				n++
			}
		}
		if n < 5 {
			t.Errorf("%s has %d official days in %d", place, n, l.From)
		}
	}
}

func TestReadHolidaysRefuses(t *testing.T) {
	if _, err := readHolidays(holidayTestList(t, "2026-12-25T00:00:00Z", nil)); err != nil {
		t.Fatal(err)
	}
	place := func(m map[string]any, i int) map[string]any { return m["places"].([]any)[i].(map[string]any) }
	for name, edit := range map[string]func(m map[string]any){
		"few places":    func(m map[string]any) { m["places"] = m["places"].([]any)[:50] },
		"twice":         func(m map[string]any) { place(m, 1)["id"] = "AE" },
		"a path":        func(m map[string]any) { place(m, 1)["id"] = "../x" },
		"no such day":   func(m map[string]any) { place(m, 0)["days"] = []any{[]any{"2027-02-30", 0, "agree"}} },
		"another year":  func(m map[string]any) { place(m, 0)["days"] = []any{[]any{"2031-02-03", 0, "agree"}} },
		"no such name":  func(m map[string]any) { place(m, 0)["days"] = []any{[]any{"2027-02-03", 99, "agree"}} },
		"unknown how":   func(m map[string]any) { place(m, 0)["days"] = []any{[]any{"2027-02-03", 0, "sure"}} },
		"set by nobody": func(m map[string]any) { place(m, 0)["days"] = []any{[]any{"2027-02-03", 0, "you"}} },
		"no date":       func(m map[string]any) { delete(m, "made") },
	} {
		if _, err := readHolidays(holidayTestList(t, "2026-12-25T00:00:00Z", edit)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if _, err := readHolidays([]byte("<html>")); err == nil {
		t.Error("a page: taken")
	}
}

func TestHolidayFixes(t *testing.T) {
	l, _ := readHolidays(holidayTestList(t, "2026-12-25T00:00:00Z", nil))
	p := l.byID["AE"]
	pick := HolidayPick{Fixes: map[string]string{"2027|Eid al-Fitr|1": "2027-03-10", "2027|Eid al-Fitr Holiday|2": "", "2027|New Year's Day|1": "2027-01-04"}}
	got := []string{}
	for _, v := range l.days(p, pick) {
		got = append(got, v.Date+" "+v.How+" "+v.Fixed)
	}
	if s := strings.Join(got, ", "); s != "2027-01-01 official , 2027-03-10 you 2027-03-09, 2027-03-10 expected , 2027-03-11 you 2027-03-11, 2027-12-02 law " {
		t.Fatal(s)
	}
	ev := l.events(p, pick)
	all := ""
	for name, data := range ev {
		if !strings.HasPrefix(name, "holiday-ae-2027-") {
			t.Error(name)
		}
		for _, line := range strings.Split(data, "\r\n") {
			if len(line) > 75 {
				t.Errorf("a line of %d bytes", len(line))
			}
		}
		if f, err := readCalFile([]byte(data)); err != nil || len(f.entries) != 1 || f.kind != "calendar" {
			t.Errorf("%v: %s", err, data)
		}
		all += strings.ReplaceAll(data, "\r\n ", "")
	}
	if len(ev) != 4 || !strings.Contains(all, "SUMMARY:Eid al-Fitr\r\n") || !strings.Contains(all, "SUMMARY:Eid al-Fitr Holiday (expected)") || !strings.Contains(all, `Source: The announcement\; of December\, 2026.`) || !strings.Contains(all, "URL:https://example.com/news") {
		t.Fatalf("%d: %s", len(ev), all)
	}
	if n := len(l.events(p, HolidayPick{Sure: true})); n != 2 {
		t.Errorf("only sure days: %d", n)
	}
	// Long names of more than one byte a letter stay whole.
	for _, data := range l.events(l.byID["GB-SCT"], HolidayPick{}) {
		if s := strings.ReplaceAll(data, "\r\n ", ""); strings.Contains(s, "Königstag") && !strings.Contains(s, `Königstag\, عيد `+strings.Repeat("ß", 60)+" (not certain)") {
			t.Error(s)
		}
	}
}

func TestHolidaysInCalendar(t *testing.T) {
	h, srv, api := calEnv(t)
	calOn(t, h)
	hol := h.calendars.hol
	next := holidayTestList(t, "2027-02-01T00:00:00Z", nil)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(next) }))
	defer web.Close()
	hol.url = web.URL
	hol.list, _ = readHolidays(holidayTestList(t, "2026-12-25T00:00:00Z", nil))

	if code, v := api("GET", "/api/calendars/holidays", nil); code != 200 || len(v["places"].([]any)) != 210 {
		t.Fatalf("%d %v", code, v)
	}
	if code, _ := api("PUT", "/api/calendars/holidays/ZZ", map[string]any{}); code == 200 {
		t.Fatal("a place that isn't there")
	}
	if code, _ := api("PUT", "/api/calendars/holidays/AE", map[string]any{"color": "red"}); code == 200 {
		t.Fatal("a colour that isn't one")
	}
	if code, v := api("PUT", "/api/calendars/holidays/AE", map[string]any{"color": "#107c10"}); code != 200 || v["on"] != true || v["color"] != "#107c10" {
		t.Fatalf("%d %v", code, v)
	}
	_, dev := api("POST", "/api/calendars/devices", map[string]any{"name": "Phone"})
	pw := dev["password"].(string)
	const at = "/cal/s71/holidays-ae/"
	etags := func() string {
		w := calDav(srv, pw, "PROPFIND", at, calAskEtags, "Depth", "1")
		list, err := calEntries(w.Body.Bytes(), true)
		if w.Code != 207 || err != nil {
			t.Fatalf("%d %v %s", w.Code, err, w.Body)
		}
		s := ""
		for _, e := range list {
			s += e.Name + e.Etag + "\n"
		}
		return s
	}
	// The phone finds it, reads it and can't change it.
	if w := calDav(srv, pw, "PROPFIND", "/cal/s71/", `<propfind xmlns="DAV:"><prop><displayname/></prop></propfind>`, "Depth", "1"); !strings.Contains(w.Body.String(), "Public holidays: United Arab Emirates") {
		t.Fatalf("the phone doesn't see it: %s", w.Body)
	}
	first := etags()
	if strings.Count(first, "\n") != 5 {
		t.Fatal(first)
	}
	name, _, _ := strings.Cut(first, ".ics")
	if w := calDav(srv, pw, "PUT", at+"mine.ics", calEvent("mine", "Mine")); w.Code < 400 {
		t.Fatalf("the phone could add to it: %d", w.Code)
	}
	if w := calDav(srv, pw, "DELETE", at+name+".ics", ""); w.Code < 400 {
		t.Fatalf("the phone could delete from it: %d", w.Code)
	}
	if w := calDav(srv, pw, "PROPFIND", "/cal/holidays/ae/", calAskEtags, "Depth", "1"); w.Code < 400 {
		t.Fatalf("the phone reaches the original: %d", w.Code)
	}
	// The page has it, and can't change it either.
	_, v := api("GET", "/api/calendars/page", nil)
	items := v["items"].([]any)
	last := items[len(items)-1].(map[string]any)
	if last["id"] != "holidays-ae" || last["readOnly"] != true || last["holidays"] != "AE" {
		t.Fatalf("%v", items)
	}
	if code, _ := api("DELETE", "/api/calendars/items/holidays-ae/entries/"+name+".ics?etag=x", nil); code == 200 {
		t.Fatal("deleted from the page")
	}
	if _, v := api("GET", "/api/calendars", nil); strings.Contains(string(must(json.Marshal(v["items"]))), "holidays-ae") {
		t.Fatal("it's among the owner's own calendars")
	}
	_, v = api("GET", "/api/calendars/events?ids=holidays-ae&from=2027-03-01&to=2027-04-01", nil)
	if s := string(must(json.Marshal(v))); strings.Count(s, "(expected)") != 3 || !strings.Contains(s, "X-S71-HOLIDAY:AE|expected|2027|Eid al-Fitr|1") {
		t.Fatal(s)
	}
	// Going over it again changes nothing, so phones have nothing to do.
	ctx := context.Background()
	if err := hol.syncAll(ctx); err != nil || etags() != first {
		t.Fatalf("%v %s", err, etags())
	}
	// Set by hand, then a new list with that day as official.
	day := "/api/calendars/holidays/AE/day"
	for in, want := range map[string]int{`{"key":"2027|Eid al-Fitr|1","date":"2027-06-09"}`: 400, `{"key":"2027|New Year's Day|1","date":"2027-01-02"}`: 400, `{"key":"2027|Nothing|1","date":"2027-01-02"}`: 400, `{"key":"2027|Eid al-Fitr|1","date":"soon"}`: 400} {
		if code, v := api("PUT", day, json.RawMessage(in)); code != want {
			t.Errorf("%s: %d %v", in, code, v)
		}
	}
	if code, v := api("PUT", day, map[string]any{"key": "2027|Eid al-Fitr|1", "date": "2027-03-10"}); code != 200 {
		t.Fatalf("%d %v", code, v)
	}
	if s := etags(); !strings.Contains(s, "holiday-ae-2027-03-10-") || strings.Contains(s, "holiday-ae-2027-03-09-") {
		t.Fatal(s)
	}
	next = holidayTestList(t, "2027-03-08T00:00:00Z", func(m map[string]any) {
		m["places"].([]any)[0].(map[string]any)["days"] = []any{[]any{"2027-01-01", 0, "official"}, []any{"2027-03-08", 1, "official"}}
	})
	if code, v := api("POST", "/api/calendars/holidays-check", nil); code != 200 {
		t.Fatalf("%d %v", code, v)
	}
	k := hol.checked()
	if k.Last.IsZero() || k.Error != "" || k.due(time.Now(), false) || !k.due(time.Now().Add(25*time.Hour), false) || k.due(time.Now().Add(23*time.Hour), false) {
		t.Fatalf("it looks once a day: %+v", k)
	}
	if n := k.Changes; len(n) != 4 || n[0].Name != "Eid al-Fitr" || n[0].From != "2027-03-09" || n[0].To != "2027-03-08" || n[0].Was != "expected" || n[0].How != "official" || n[3].Name != "National Day" || n[3].To != "" {
		t.Fatalf("%+v", n)
	}
	for every, want := range map[int]int{3: 200, 168: 200, 0: 400, 1: 400, -24: 400} {
		if code, v := api("PUT", "/api/calendars/holidays-check", map[string]int{"every": every}); code != want {
			t.Errorf("every %d: %d %v", every, code, v)
		}
	}
	if s := etags(); strings.Count(s, "\n") != 2 || !strings.Contains(s, "holiday-ae-2027-03-08-") {
		t.Fatal(s)
	}
	// Lists that are broken, older, or without a place in use don't replace it.
	good := hol.get().Made
	for what, b := range map[string][]byte{"broken": next[:200], "older": holidayTestList(t, "2026-01-01T00:00:00Z", nil), "without it": holidayTestList(t, "2027-05-01T00:00:00Z", func(m map[string]any) { m["places"].([]any)[0].(map[string]any)["days"] = []any{} })} {
		next = b
		if err := hol.refresh(ctx); (err == nil) != (what == "older") || !hol.get().Made.Equal(good) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// A look that fails says so, keeps the calendar, and is tried again within the hour.
	next = []byte("<html>")
	kept := etags()
	if code, _ := api("POST", "/api/calendars/holidays-check", nil); code == 200 || etags() != kept {
		t.Fatal("a page taken as a list")
	}
	if k := hol.checked(); k.Error == "" || len(k.Changes) != 4 || !k.due(time.Now().Add(61*time.Minute), false) {
		t.Fatalf("%+v", k)
	}
	// After a restart the newest list is there, and what was chosen.
	again := newHolidays(h.calendars)
	if !again.get().Made.Equal(good) || again.picks()["AE"].Color != "#107c10" {
		t.Fatalf("%v %v", again.get().Made, again.picks())
	}
	if code, v := api("DELETE", "/api/calendars/holidays/AE", nil); code != 200 {
		t.Fatalf("%d %v", code, v)
	}
	if w := calDav(srv, pw, "PROPFIND", at, calAskEtags, "Depth", "1"); w.Code != 404 {
		t.Fatalf("still there: %d", w.Code)
	}
	if code, _ := api("PUT", "/api/calendars/holidays/AE", map[string]any{}); code != 200 {
		t.Fatal("can't be added again")
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
