package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Hijri dates on the calendar page. When a month begins comes with the list of public holidays
// (holidays/hijri.py): what each country's authority announced or published. The months nobody has
// announced yet are worked out here, close to the calculated calendar, so that every month has 29 or
// 30 days; they're shown as expected, and one can be set by hand once it's announced.

type hijriList struct {
	Base map[string]string `json:"base"` // 1448-07 -> 2026-12-10, calculated
	By   []hijriAuthority  `json:"by"`
	keys []string
	base []int // days since 1970, in the order of keys
}

type hijriAuthority struct {
	ID      string              `json:"id"` // a country
	Country string              `json:"country"`
	Who     string              `json:"who"`
	URL     string              `json:"url"`
	Known   map[string][]string `json:"known"` // month -> its first day, how sure, and sometimes the source and its address
}

// How sure the start of a month is.
var hijriHow = map[string]string{
	"announced": "Announced",
	"calendar":  "On the published calendar",
	"expected":  "Worked out beforehand, no announcement read",
	"you":       "Set by you",
}

// HijriPick is what's chosen on the calendar page.
type HijriPick struct {
	On     bool              `json:"on,omitempty"`
	By     string            `json:"by,omitempty"`
	Months bool              `json:"months,omitempty"` // the month view goes by Hijri months
	Fixes  map[string]string `json:"fixes,omitempty"`  // set by hand: "AE 1448-09" -> its first day
}

// HijriMonth is a month as the page gets it. The start in the list is there when it was set by hand.
type HijriMonth struct {
	ID     string `json:"id"`
	Start  string `json:"start"`
	Days   int    `json:"days"`
	How    string `json:"how"`
	Source string `json:"source,omitempty"`
	URL    string `json:"url,omitempty"`
	Fixed  string `json:"fixed,omitempty"`
	// The days it can begin on, when it isn't known yet: then every month around it has 29 or 30 days.
	Can []string `json:"can,omitempty"`
}

var reHijriMonth = regexp.MustCompile(`^14\d\d-(0[1-9]|1[0-2])$`)

func dayNo(s string) (int, error) {
	t, err := time.Parse(time.DateOnly, s)
	return int(t.Unix() / 86400), err
}

func dayText(n int) string { return time.Unix(int64(n)*86400, 0).UTC().Format(time.DateOnly) }

// check makes sure the whole part can be used: months without gaps, and starts that fit together.
func (h *hijriList) check() error {
	h.keys, h.base = nil, nil
	for k := range h.Base {
		h.keys = append(h.keys, k)
	}
	slices.Sort(h.keys)
	if len(h.keys) < 24 || len(h.By) == 0 {
		return errors.New("the list of Hijri months isn't whole")
	}
	for i, k := range h.keys {
		n, err := dayNo(h.Base[k])
		if err != nil || !reHijriMonth.MatchString(k) || i > 0 && (n-h.base[i-1] < 29 || n-h.base[i-1] > 30) || i%12 != (int(k[5]-'0')*10+int(k[6]-'0')-1) {
			return fmt.Errorf("the list of Hijri months has a wrong one: %s on %q", k, h.Base[k])
		}
		h.base = append(h.base, n)
	}
	seen := map[string]bool{}
	for i := range h.By {
		a := &h.By[i]
		if len(a.ID) != 2 || a.Country == "" || a.Who == "" || !strings.HasPrefix(a.URL, "https://") || seen[a.ID] {
			return fmt.Errorf("the list of Hijri months has a wrong authority: %q", a.ID)
		}
		seen[a.ID] = true
		for k, v := range a.Known {
			n, err := 0, error(nil)
			if len(v) >= 2 {
				n, err = dayNo(v[0])
			}
			at, ok := slices.BinarySearch(h.keys, k)
			if len(v) != 2 && len(v) != 4 || err != nil || !ok || hijriHow[v[1]] == "" || v[1] == "you" || max(n-h.base[at], h.base[at]-n) > 2 {
				return fmt.Errorf("the list of Hijri months has a wrong one for %s: %s", a.ID, k)
			}
		}
		if h.solve(a, nil) == nil {
			return fmt.Errorf("the Hijri months of %s don't fit together", a.ID)
		}
	}
	return nil
}

func (h *hijriList) authority(id string) *hijriAuthority {
	for i := range h.By {
		if h.By[i].ID == id {
			return &h.By[i]
		}
	}
	return nil
}

// solve gives every month's first day: the known ones as they are, the others as close to the
// calculated calendar as they can be while each month has 29 or 30 days. nil when that can't be.
func (h *hijriList) solve(a *hijriAuthority, fixes map[string]string) []int {
	const far, reach = 1 << 20, 2 // a start is looked for up to so many days either side
	wide := 2*reach + 1
	cost, from := make([][]int, len(h.keys)), make([][]int, len(h.keys))
	for i, k := range h.keys {
		cost[i], from[i] = make([]int, wide), make([]int, wide)
		want, firm := h.base[i], false
		if v, ok := a.Known[k]; ok {
			want, _ = dayNo(v[0])
			firm = v[1] != "expected"
		}
		if f, ok := fixes[a.ID+" "+k]; ok && !firm {
			want, _ = dayNo(f)
			firm = true
		}
		for j := range wide {
			n := h.base[i] + j - reach
			c := 2 * max(n-want, want-n)
			if n < want {
				c++ // rather a day later than a day earlier
			}
			if firm && n != want {
				c = far
			}
			if i > 0 {
				best := 2 * far
				for p := range wide {
					if days := n - (h.base[i-1] + p - reach); (days == 29 || days == 30) && cost[i-1][p] < best {
						best, from[i][j] = cost[i-1][p], p
					}
				}
				c += best
			}
			cost[i][j] = min(c, 2*far)
		}
	}
	last := len(h.keys) - 1
	at := 0
	for j := range wide {
		if cost[last][j] < cost[last][at] {
			at = j
		}
	}
	if cost[last][at] >= far {
		return nil
	}
	out := make([]int, len(h.keys))
	for i := last; i >= 0; i-- {
		out[i] = h.base[i] + at - reach
		at = from[i][at]
	}
	return out
}

// months is one authority's calendar with what was set by hand. A day set by hand gives way as soon
// as the authority's own is known, and when it can't be so any more.
func (h *hijriList) months(a *hijriAuthority, fixes map[string]string) []HijriMonth {
	plain := h.solve(a, nil)
	days := h.solve(a, fixes)
	if days == nil {
		days, fixes = plain, nil
	}
	out := make([]HijriMonth, 0, len(days))
	for i, k := range h.keys {
		m := HijriMonth{ID: k, Start: dayText(days[i]), How: "expected", Days: 30}
		if i+1 < len(days) {
			m.Days = days[i+1] - days[i]
		}
		v, known := a.Known[k]
		if known {
			m.How = v[1]
		}
		if f, ok := fixes[a.ID+" "+k]; ok && m.How == "expected" && f == m.Start {
			m.How, m.Fixed = "you", dayText(plain[i])
		} else if known && m.How != "expected" {
			m.Source, m.URL = a.Who, a.URL
			if len(v) == 4 {
				m.Source, m.URL = v[2], v[3]
			}
		}
		out = append(out, m)
	}
	return out
}

// choices fills in the days each month that isn't known yet can begin on.
func (h *hijriList) choices(a *hijriAuthority, fixes map[string]string, months []HijriMonth) []HijriMonth {
	try := maps.Clone(fixes)
	if h.solve(a, try) == nil || try == nil {
		try = map[string]string{}
	}
	for i := range months {
		if m := &months[i]; m.How == "expected" || m.How == "you" {
			k := a.ID + " " + m.ID
			had, was := try[k]
			for n := h.base[i] - 2; n <= h.base[i]+2; n++ {
				if try[k] = dayText(n); h.solve(a, try) != nil {
					m.Can = append(m.Can, try[k])
				}
			}
			if delete(try, k); was {
				try[k] = had
			}
		}
	}
	return months
}

// ---------- the page ----------

// hijri gives the list's months. A list made before there were any has none: then what came with the hub.
func (o *Holidays) hijri() *hijriList {
	if l := o.get(); l.Hijri != nil {
		return l.Hijri
	}
	l, err := readHolidays(holidaysBuiltIn)
	if err != nil || l.Hijri == nil {
		return nil // the build's own test makes sure it's there
	}
	return l.Hijri
}

func (o *Holidays) hijriPick() HijriPick { return o.c.h.store.Get().Calendars.Hijri }

// near says whether something is about to be announced: a month's start, or a holiday that isn't
// certain, within two days. Then the hub looks every hour, however often it's set to otherwise.
func (o *Holidays) near(now time.Time) bool {
	soon := func(day string) bool {
		t, err := time.Parse(time.DateOnly, day)
		return err == nil && t.Sub(now) < 48*time.Hour && now.Sub(t) < 48*time.Hour
	}
	if p := o.hijriPick(); p.On {
		if h := o.hijri(); h != nil {
			if a := h.authority(p.By); a != nil && slices.ContainsFunc(h.months(a, p.Fixes), func(m HijriMonth) bool { return m.How == "expected" && soon(m.Start) }) {
				return true
			}
		}
	}
	l := o.get()
	for place, pick := range o.picks() {
		if p := l.byID[place]; p != nil && slices.ContainsFunc(l.days(p, pick), func(v HolidayView) bool { return v.How == "expected" && soon(v.Date) }) {
			return true
		}
	}
	return false
}

// hijriChanges compares two lists for the chosen authority's months still to come.
func (o *Holidays) hijriChanges(was, now *holidayList, at time.Time) []HolidayChange {
	p := o.hijriPick()
	if !p.On || was.Hijri == nil || now.Hijri == nil {
		return nil
	}
	a, b := was.Hijri.authority(p.By), now.Hijri.authority(p.By)
	if a == nil || b == nil {
		return nil
	}
	old, out := map[string]HijriMonth{}, []HolidayChange(nil)
	for _, m := range was.Hijri.months(a, nil) {
		old[m.ID] = m
	}
	since := at.AddDate(0, 0, -3).Format(time.DateOnly)
	for _, m := range now.Hijri.months(b, nil) {
		if w, ok := old[m.ID]; ok && max(m.Start, w.Start) >= since && (w.Start != m.Start || w.How != m.How) {
			out = append(out, HolidayChange{at, "hijri:" + p.By, m.ID, w.Start, w.How, m.Start, m.How})
		}
	}
	return out
}

func (o *Holidays) hijriRoutes(mux *http.ServeMux) {
	const quick = time.Minute
	view := func() (any, error) {
		h, p := o.hijri(), o.hijriPick()
		if h == nil {
			return nil, errors.New("there's no list of Hijri months")
		}
		type row struct {
			ID      string `json:"id"`
			Country string `json:"country"`
			Who     string `json:"who"`
			URL     string `json:"url"`
		}
		by := make([]row, 0, len(h.By))
		for _, a := range h.By {
			by = append(by, row{a.ID, a.Country, a.Who, a.URL})
		}
		out := map[string]any{"on": p.On, "by": p.By, "byMonths": p.Months, "authorities": by, "how": hijriHow, "months": []HijriMonth{}}
		if a := h.authority(p.By); a != nil {
			out["months"] = h.choices(a, p.Fixes, h.months(a, p.Fixes))
		}
		return out, nil
	}
	keep := func(p HijriPick) error {
		return o.c.h.store.Update(func(s *State) error { s.Calendars.Hijri = p; return nil })
	}
	mux.HandleFunc("GET /api/calendars/hijri", o.c.browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) { return view() }))
	mux.HandleFunc("PUT /api/calendars/hijri", o.c.browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		var in struct {
			On, ByMonths bool
			By           string
		}
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		o.work.Lock()
		defer o.work.Unlock()
		p, h := o.hijriPick(), o.hijri()
		p.On, p.Months, p.By = in.On, in.ByMonths, cmp.Or(in.By, p.By)
		if h == nil || h.authority(p.By) == nil {
			return nil, errors.New("choose whose dates to follow")
		}
		if err := keep(p); err != nil {
			return nil, err
		}
		return view()
	}))
	mux.HandleFunc("PUT /api/calendars/hijri/{month}", o.c.browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		var in struct {
			Start string
			Undo  bool
		}
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		o.work.Lock()
		defer o.work.Unlock()
		p, h, month := o.hijriPick(), o.hijri(), r.PathValue("month")
		var a *hijriAuthority
		if h != nil {
			a = h.authority(p.By)
		}
		if a == nil {
			return nil, errors.New("choose whose dates to follow")
		}
		i, ok := slices.BinarySearch(h.keys, month)
		if !ok {
			return nil, errors.New("that month isn't in the list")
		}
		if v, ok := a.Known[month]; ok && v[1] != "expected" && !in.Undo {
			return nil, errors.New("that month's start is known, so it can't be changed here")
		}
		fixes := map[string]string{}
		for k, v := range p.Fixes {
			fixes[k] = v
		}
		if delete(fixes, a.ID+" "+month); !in.Undo {
			n, err := dayNo(in.Start)
			if err != nil || max(n-h.base[i], h.base[i]-n) > 2 {
				return nil, errors.New("choose a day within two days of the calculated one, " + h.Base[month])
			}
			if fixes[a.ID+" "+month] = in.Start; h.solve(a, fixes) == nil {
				return nil, errors.New("then a month beside it wouldn't have 29 or 30 days")
			}
		}
		p.Fixes = fixes
		if err := keep(p); err != nil {
			return nil, err
		}
		return view()
	}))
}
