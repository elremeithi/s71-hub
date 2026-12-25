package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// hijriTestPart is the "hijri" part of a small list: two years calculated, and what each authority said.
func hijriTestPart(known map[string]map[string][]string) map[string]any {
	base, day := map[string]string{}, time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC)
	for i := range 24 {
		base[fmt.Sprintf("%d-%02d", 1448+i/12, i%12+1)] = day.Format(time.DateOnly)
		day = day.AddDate(0, 0, 29+(i+1)%2) // 30, 29, 30, ...
	}
	by := []any{}
	for _, id := range []string{"AE", "SA"} {
		by = append(by, map[string]any{"id": id, "country": "Country " + id, "who": "Authority " + id, "url": "https://example.com/" + id, "known": known[id]})
	}
	return map[string]any{"base": base, "by": by}
}

func hijriTest(t *testing.T, known map[string]map[string][]string) (*hijriList, error) {
	t.Helper()
	l, err := readHolidays(holidayTestList(t, "2026-12-25T00:00:00Z", func(m map[string]any) { m["hijri"] = hijriTestPart(known) }))
	if err != nil {
		return nil, err
	}
	return l.Hijri, nil
}

func fits(t *testing.T, what string, months []HijriMonth) {
	t.Helper()
	for i, m := range months {
		if m.Days < 29 || m.Days > 30 || i > 0 && dayText(must(dayNo(months[i-1].Start))+months[i-1].Days) != m.Start {
			t.Errorf("%s: %+v after %+v", what, m, months[max(i-1, 0)])
		}
	}
}

func TestHijriMonths(t *testing.T) {
	// 1448: 16 June, 16 July, 14 August, 13 September, 12 October, 11 November, 10 December,
	// 9 January, 7 February, 9 March, 7 April, 7 May.
	h, err := hijriTest(t, map[string]map[string][]string{"AE": {"1448-07": {"2026-12-11", "announced", "The news", "https://example.com/news"}, "1448-09": {"2027-02-08", "expected"}}})
	if err != nil {
		t.Fatal(err)
	}
	a := h.authority("AE")
	at := func(months []HijriMonth, id string) HijriMonth {
		return months[slices.IndexFunc(months, func(m HijriMonth) bool { return m.ID == id })]
	}
	m := h.months(a, nil)
	fits(t, "as it is", m)
	if x := at(m, "1448-07"); x.Start != "2026-12-11" || x.How != "announced" || x.Source != "The news" || x.URL != "https://example.com/news" {
		t.Errorf("%+v", x)
	}
	// The next month is where it was, as 29 days fit; Ramadan is where the authority expects it.
	if x, y := at(m, "1448-08"), at(m, "1448-09"); x.Start != "2027-01-09" || x.How != "expected" || y.Start != "2027-02-08" || y.How != "expected" || y.Source != "" {
		t.Errorf("%+v %+v", x, y)
	}
	// Set by hand: that month is so, and the ones beside it give way.
	m = h.months(a, map[string]string{"AE 1448-10": "2027-03-10", "SA 1448-11": "2027-04-09"})
	fits(t, "by hand", m)
	if x := at(m, "1448-10"); x.Start != "2027-03-10" || x.How != "you" || x.Fixed != "2027-03-09" {
		t.Errorf("%+v", x)
	}
	// Only days that fit are offered: Rajab began a day late, so Sha'ban can't be later than 10 January.
	c := h.choices(a, nil, h.months(a, nil))
	if x, y := at(c, "1448-07"), at(c, "1448-08"); x.Can != nil || strings.Join(y.Can, " ") != "2027-01-09 2027-01-10" {
		t.Errorf("%v %v", x.Can, y.Can)
	}
	// What the authority said can't be overruled, and what can't be so is left out.
	for _, f := range []map[string]string{{"AE 1448-07": "2026-12-10"}, {"AE 1448-08": "2027-01-11"}} {
		m = h.months(a, f)
		fits(t, "overruled", m)
		if x, y := at(m, "1448-07"), at(m, "1448-08"); x.Start != "2026-12-11" || x.How != "announced" || y.How != "expected" {
			t.Errorf("%v: %+v %+v", f, x, y)
		}
	}
	// Two days late and then on time still fits, when the four months between have 29 days each.
	h, err = hijriTest(t, map[string]map[string][]string{"AE": {"1448-09": {"2027-02-09", "announced"}, "1449-01": {"2027-06-05", "announced"}}})
	if err != nil {
		t.Fatal(err)
	}
	fits(t, "late", h.months(h.authority("AE"), nil))

	for what, known := range map[string]map[string][]string{
		"31 days":       {"1448-07": {"2026-12-10", "announced"}, "1448-08": {"2027-01-10", "announced"}},
		"28 days":       {"1448-07": {"2026-12-12", "announced"}, "1448-08": {"2027-01-09", "announced"}},
		"far off":       {"1448-07": {"2026-12-14", "announced"}},
		"no such day":   {"1448-07": {"2026-12-41", "announced"}},
		"no such month": {"1448-13": {"2026-12-10", "announced"}},
		"set by nobody": {"1448-07": {"2026-12-10", "you"}},
		"half a source": {"1448-07": {"2026-12-10", "announced", "Someone"}},
		"nothing":       {"1448-07": {}},
	} {
		if _, err := hijriTest(t, map[string]map[string][]string{"AE": known}); err == nil {
			t.Errorf("%s: taken", what)
		}
	}
}

// The months that come with the hub: whole, for each authority, and never surer than they can be.
func TestHijriBuiltIn(t *testing.T) {
	l, err := readHolidays(holidaysBuiltIn)
	if err != nil {
		t.Fatal(err)
	}
	h := l.Hijri
	if h == nil || len(h.By) < 5 || h.Base[h.keys[0]] > fmt.Sprintf("%d-01-01", l.From) || h.Base[h.keys[len(h.keys)-1]] < fmt.Sprintf("%d-12-01", l.To) {
		t.Fatal("the Hijri months don't cover the years of the list")
	}
	today := l.Made.Format(time.DateOnly)
	for i := range h.By {
		a := &h.By[i]
		m := h.months(a, nil)
		fits(t, a.ID, m)
		n := 0
		for _, x := range m {
			if x.How != "expected" && x.Start > l.Made.AddDate(0, -5, 0).Format(time.DateOnly) {
				n++
			}
			if x.How == "announced" && x.Start > l.Made.AddDate(0, 0, 14).Format(time.DateOnly) {
				t.Errorf("%s: %s can't be announced yet", a.ID, x.ID)
			}
			if mm := x.ID[5:]; a.ID != "TR" && x.Start > today && (mm == "09" || mm == "10" || mm == "12") && x.How == "calendar" {
				t.Errorf("%s: %s is given as certain before it's announced", a.ID, x.ID)
			}
		}
		if n == 0 {
			t.Errorf("%s: nothing is known of the last months", a.ID)
		}
	}
	// The months whose announcements were checked by hand.
	for k, want := range map[string]string{"AE 1447-09": "2026-02-18", "AE 1447-10": "2026-03-20", "AE 1447-12": "2026-05-18", "AE 1448-04": "2026-09-13", "AE 1448-07": "2026-12-10", "SA 1448-04": "2026-09-12", "MA 1448-07": "2026-12-11"} {
		id, month, _ := strings.Cut(k, " ")
		if _, there := h.Base[month]; !there {
			continue // a list of later years
		}
		if v := h.authority(id).Known[month]; len(v) < 2 || v[0] != want {
			t.Errorf("%s: %v, not %s", k, v, want)
		}
	}
}

func TestHijriPage(t *testing.T) {
	h, _, api := calEnv(t)
	calOn(t, h)
	hol := h.calendars.hol
	list := func(made string, known map[string][]string) []byte {
		return holidayTestList(t, made, func(m map[string]any) {
			m["hijri"] = hijriTestPart(map[string]map[string][]string{"AE": known})
		})
	}
	next := list("2027-02-08T00:00:00Z", map[string][]string{"1448-07": {"2026-12-10", "announced"}, "1448-10": {"2027-03-10", "announced"}})
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(next) }))
	defer web.Close()
	hol.url = web.URL
	hol.list, _ = readHolidays(list("2026-12-25T00:00:00Z", map[string][]string{"1448-07": {"2026-12-10", "announced"}}))

	const at = "/api/calendars/hijri"
	if code, v := api("GET", at, nil); code != 200 || v["on"] != false || len(v["authorities"].([]any)) != 2 || len(v["months"].([]any)) != 0 {
		t.Fatalf("it starts switched off: %d %v", code, v)
	}
	for _, in := range []string{`{"on":true}`, `{"on":true,"by":"ZZ"}`} {
		if code, _ := api("PUT", at, json.RawMessage(in)); code != 400 {
			t.Errorf("%s: %d", in, code)
		}
	}
	if code, v := api("PUT", at, map[string]any{"on": true, "by": "AE", "byMonths": true}); code != 200 || v["on"] != true || v["byMonths"] != true || len(v["months"].([]any)) != 24 {
		t.Fatalf("%d %v", code, v)
	}
	for in, want := range map[string]int{
		"1448-07 2026-12-11": 400, // the authority said so
		"1448-10 2027-03-20": 400, // far off
		"1448-10 soon":       400,
		"1470-01 2027-03-10": 400,
		"1448-08 2027-01-10": 400, // Rajab would have 31 days
		"1448-09 2027-02-08": 200,
	} {
		month, start, _ := strings.Cut(in, " ")
		if code, v := api("PUT", at+"/"+month, map[string]any{"start": start}); code != want {
			t.Errorf("%s: %d %v", in, code, v)
		}
	}
	how := func(id string) string {
		_, v := api("GET", at, nil)
		for _, x := range v["months"].([]any) {
			if m := x.(map[string]any); m["id"] == id {
				return m["start"].(string) + " " + m["how"].(string)
			}
		}
		return ""
	}
	if s := how("1448-09"); s != "2027-02-08 you" {
		t.Error(s)
	}
	// It looks every hour around a start that isn't announced, and otherwise once a day.
	for day, want := range map[string]bool{"2027-01-08T12:00:00Z": true, "2027-01-20T12:00:00Z": false, "2026-12-10T12:00:00Z": false, "2027-02-08T12:00:00Z": false, "2027-03-08T12:00:00Z": true} {
		if now, _ := time.Parse(time.RFC3339, day); hol.near(now) != want {
			t.Errorf("%s: near is %v", day, !want)
		}
	}
	if k := (HolidayCheck{Last: time.Now().Add(-2 * time.Hour)}); k.due(time.Now(), false) || !k.due(time.Now(), true) {
		t.Error("it doesn't look every hour when something is near")
	}
	// A new list with an announcement: the page has it, and the changes say so.
	if code, v := api("POST", "/api/calendars/holidays-check", nil); code != 200 {
		t.Fatalf("%d %v", code, v)
	}
	if s := how("1448-10"); s != "2027-03-10 announced" {
		t.Error(s)
	}
	if n := hol.checked().Changes; time.Now().Before(time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)) && (len(n) != 3 || n[1].Place != "hijri:AE" || n[1].Name != "1448-10" || n[1].From != "2027-03-09" || n[1].To != "2027-03-10" || n[1].How != "announced" || n[0].Name != "1448-09" || n[0].To != "2027-02-08" || n[2].Name != "1448-11") { // the months beside it move along
		t.Errorf("%+v", n)
	}
	if code, _ := api("PUT", at+"/1448-09", map[string]any{"undo": true}); code != 200 || !strings.HasSuffix(how("1448-09"), " expected") {
		t.Error("what was set by hand can't be undone: ", how("1448-09"))
	}
	// A list without the months doesn't replace one that has them.
	next = holidayTestList(t, "2027-03-20T00:00:00Z", nil)
	if code, _ := api("POST", "/api/calendars/holidays-check", nil); code == 200 || how("1448-10") != "2027-03-10 announced" {
		t.Error("a list without Hijri months was taken")
	}
	if code, v := api("PUT", at, map[string]any{"on": false}); code != 200 || v["on"] != false || v["by"] != "AE" {
		t.Fatalf("%d %v", code, v)
	}
	if hol.near(time.Date(2027, 1, 8, 12, 0, 0, 0, time.UTC)) {
		t.Error("switched off, it still looks every hour")
	}
}
