package main

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Public holidays in the calendar: one read-only calendar per country or region, also for phones.
//
// The list is made by holidays/build.py on GitHub, from governments' own lists where it can read
// one and from two collections elsewhere. No source is right about every country, so each day says
// how sure it is, and one that isn't official can be set right by hand once it's announced. When
// the list has it as official, that wins over what was set by hand.
//
// In Radicale the calendars belong to a user of their own, holidayOwner, and are shared with the
// owner to look at, so that no device can change them.

//go:embed holidays.json.gz
var holidaysBuiltIn []byte

const (
	holidayOwner   = "holidays"
	calHolidays    = "holidays-" // + holidaySlug: how the owner sees one
	holidayListURL = "https://github.com/elremeithi/s71-hub/releases/download/holidays/holidays.json.gz"
)

// How sure a day is. holidays/build.py says what each means.
var holidayHow = map[string]string{
	"official": "Official",
	"law":      "Set by law. The government can still move it",
	"agree":    "Two collections agree. No official list was checked",
	"one":      "Not certain: only one collection has it",
	"expected": "Expected: not announced yet, so it can move by a day or two",
	"you":      "Set by you",
}

type holidayDay struct {
	Date string
	Name int
	How  string
}

func (d *holidayDay) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[]any{&d.Date, &d.Name, &d.How})
}

type holidaySource struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	To   int    `json:"to,omitempty"`  // the last year an official list has
	Day  string `json:"day,omitempty"` // of an announcement: the day it's about
}

type holidayPlace struct {
	ID        string          `json:"id"` // AE, GB-SCT, AE+gov
	Country   string          `json:"country"`
	Region    string          `json:"region"`
	Days      []holidayDay    `json:"days"`
	Official  *holidaySource  `json:"official"`
	Law       *holidaySource  `json:"law"`
	Announced []holidaySource `json:"announced"`
	Note      string          `json:"note"`
	Alone     bool            `json:"alone"` // only one collection knows this place
}

func (p *holidayPlace) name() string {
	switch {
	case p.Region != "":
		return p.Country + ", " + p.Region
	case strings.HasSuffix(p.ID, "+gov"):
		return p.Country + ", government offices"
	}
	return p.Country
}

type holidayList struct {
	Made   time.Time      `json:"made"`
	From   int            `json:"from"`
	To     int            `json:"to"`
	Names  []string       `json:"names"`
	Places []holidayPlace `json:"places"`
	Hijri  *hijriList     `json:"hijri"` // hijri.go
	byID   map[string]*holidayPlace
}

var (
	reHolidayPlace = regexp.MustCompile(`^[A-Z]{2}(\+gov|-[A-Za-z0-9_]{1,60})?$`)
	errNoHolidays  = errors.New("there's no list of holidays for that place")
)

// readHolidays reads a list and checks it whole: a broken one must never reach the calendar.
func readHolidays(b []byte) (*holidayList, error) {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(z, 32<<20))
	if err != nil {
		return nil, err
	}
	l, slugs := &holidayList{byID: map[string]*holidayPlace{}}, map[string]bool{}
	if err := json.Unmarshal(raw, l); err != nil {
		return nil, err
	}
	if l.Made.IsZero() || l.To < l.From || len(l.Places) < 200 {
		return nil, errors.New("the list of holidays isn't whole")
	}
	for i := range l.Places {
		p := &l.Places[i]
		if !reHolidayPlace.MatchString(p.ID) || p.Country == "" || slugs[holidaySlug(p.ID)] {
			return nil, fmt.Errorf("the list of holidays has a wrong place: %q", p.ID)
		}
		for _, d := range p.Days {
			t, err := time.Parse(time.DateOnly, d.Date)
			if err != nil || t.Year() < l.From || t.Year() > l.To || d.Name < 0 || d.Name >= len(l.Names) || holidayHow[d.How] == "" || d.How == "you" {
				return nil, fmt.Errorf("the list of holidays has a wrong day for %s: %q", p.ID, d.Date)
			}
		}
		l.byID[p.ID], slugs[holidaySlug(p.ID)] = p, true
	}
	if l.Hijri != nil {
		if err := l.Hijri.check(); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// HolidayPick is a place whose holidays are in the calendar.
type HolidayPick struct {
	Color string `json:"color,omitempty"`
	Sure  bool   `json:"sure,omitempty"` // leave out expected and uncertain days
	// What was set by hand: a day's key -> its date, or "" when it isn't a holiday.
	Fixes map[string]string `json:"fixes,omitempty"`
}

// HolidayView is a day as it's shown. Key stays the same when an expected date moves: the year, the
// name, and which one of that name it is.
type HolidayView struct {
	Key   string `json:"key"`
	Date  string `json:"date"`
	Name  string `json:"name"`
	How   string `json:"how"`
	Fixed string `json:"fixed,omitempty"` // set by hand: the date in the list
	Off   bool   `json:"off,omitempty"`   // set by hand: not a holiday
}

func (l *holidayList) days(p *holidayPlace, pick HolidayPick) []HolidayView {
	out, seen := make([]HolidayView, 0, len(p.Days)), map[string]int{}
	for _, d := range p.Days {
		v := HolidayView{Date: d.Date, Name: l.Names[d.Name], How: d.How}
		k := d.Date[:4] + "|" + v.Name
		seen[k]++
		v.Key = fmt.Sprintf("%s|%d", k, seen[k])
		if to, ok := pick.Fixes[v.Key]; ok && d.How != "official" {
			v.Fixed, v.How, v.Off = d.Date, "you", to == ""
			v.Date = cmp.Or(to, d.Date)
		}
		out = append(out, v)
	}
	slices.SortStableFunc(out, func(a, b HolidayView) int { return cmp.Compare(a.Date, b.Date) })
	return out
}

// source is where a day comes from, in words, and the address to check it at.
func (p *holidayPlace) source(v HolidayView) (string, string) {
	if v.How == "official" {
		for _, a := range p.Announced {
			if a.Day == v.Date {
				return a.Name, a.URL
			}
		}
		if p.Official != nil {
			return p.Official.Name, p.Official.URL
		}
	}
	if v.How == "law" && p.Law != nil {
		return p.Law.Name, p.Law.URL
	}
	return "", ""
}

func holidaySlug(place string) string {
	return strings.ToLower(strings.ReplaceAll(place, "+", "_"))
}

// holidayEvents makes the calendar's files: name -> text. A file's name holds a fingerprint of its
// text, so what's there already needn't be written again.
func (l *holidayList) events(p *holidayPlace, pick HolidayPick) map[string]string {
	out := map[string]string{}
	esc := strings.NewReplacer("\\", "\\\\", ";", "\\;", ",", "\\,", "\n", "\\n").Replace
	for _, v := range l.days(p, pick) {
		if v.Off || pick.Sure && (v.How == "expected" || v.How == "one") {
			continue
		}
		day, _ := time.Parse(time.DateOnly, v.Date)
		title := v.Name + map[string]string{"expected": " (expected)", "one": " (not certain)"}[v.How]
		about := holidayHow[v.How] + "."
		name, link := p.source(v)
		if name != "" {
			about += "\nSource: " + name + "."
		}
		body := []string{
			"DTSTAMP:20260101T000000Z", // the same each time, so that nothing changes on phones without a reason
			"DTSTART;VALUE=DATE:" + day.Format("20060102"),
			"DTEND;VALUE=DATE:" + day.AddDate(0, 0, 1).Format("20060102"),
			"SUMMARY:" + esc(title),
			"DESCRIPTION:" + esc(about),
			"TRANSP:TRANSPARENT",
			"X-S71-HOLIDAY:" + esc(p.ID+"|"+v.How+"|"+v.Key),
		}
		if link != "" {
			body = append(body, "URL:"+link)
		}
		sum := sha256.Sum256([]byte(strings.Join(body, "\n")))
		id := "holiday-" + holidaySlug(p.ID) + "-" + v.Date + "-" + hex.EncodeToString(sum[:6])
		var b strings.Builder
		for _, s := range slices.Concat([]string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//S71 Hub//Holidays//EN", "BEGIN:VEVENT", "UID:" + id}, body, []string{"END:VEVENT", "END:VCALENDAR"}) {
			b.WriteString(calFold(s))
		}
		out[id+".ics"] = b.String()
	}
	return out
}

// calFold breaks a long line as iCalendar wants it: at most 75 bytes, and never inside a letter.
func calFold(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if w := len(string(r)); n+w > 74 {
			b.WriteString("\r\n ")
			n = 1
		}
		b.WriteRune(r)
		n += len(string(r))
	}
	return b.String() + "\r\n"
}

// Holidays keeps the list and the calendars made from it.
type Holidays struct {
	c     *Calendars
	owner string    // in Radicale: holidayOwner, or for a person (people.go) one of their own
	from  *Holidays // a person's: whose list it is, which is one for everybody
	url   string
	mu    sync.Mutex // the list
	list  *holidayList
	work  sync.Mutex // one change of the calendars at a time
}

func newHolidays(c *Calendars) *Holidays {
	o := &Holidays{c: c, owner: holidayOwner, url: holidayListURL}
	if m := c.h.main; m != nil {
		o.owner, o.from = holidayOwner+"-"+c.h.person, m.calendars.hol
	}
	return o
}

func (o *Holidays) file() string { return filepath.Join(o.c.dir, "holidays.json.gz") }

// get gives the newest list there is: what came with the hub, or what was brought in since.
func (o *Holidays) get() *holidayList {
	if o.from != nil {
		return o.from.get()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.list == nil {
		l, err := readHolidays(holidaysBuiltIn)
		if err != nil {
			panic(err) // the build's own test reads it too
		}
		o.list = l
		if b, err := os.ReadFile(o.file()); err == nil {
			if l, err := readHolidays(b); err == nil && l.Made.After(o.list.Made) {
				o.list = l
			}
		}
	}
	return o.list
}

// refresh brings in a newer list. One that isn't whole, or doesn't have a place in use, is refused.
func (o *Holidays) refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, "GET", o.url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		L.Warnf(calendarsApp, "public holidays: %v", err)
		return errors.New("GitHub, where the list of holidays is, can't be reached")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the new list of holidays can't be fetched (%d)", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return err
	}
	l, err := readHolidays(b)
	if err != nil {
		return err
	}
	if !l.Made.After(o.get().Made) {
		return nil
	}
	if o.get().Hijri != nil && l.Hijri == nil {
		return errors.New("the new list of holidays has no Hijri months, so the old one stays")
	}
	for id := range o.c.h.store.Get().Calendars.Holidays {
		if p := l.byID[id]; p == nil || len(p.Days) == 0 {
			return fmt.Errorf("the new list of holidays has nothing for %s, so the old one stays", id)
		}
	}
	if err := os.WriteFile(o.file()+".new", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(o.file()+".new", o.file()); err != nil {
		return err
	}
	o.mu.Lock()
	o.list = l
	o.mu.Unlock()
	L.Infof(calendarsApp, "a new list of public holidays, made on %s", l.Made.Format(time.DateOnly))
	return nil
}

// ---------- the calendars ----------

func (o *Holidays) picks() map[string]HolidayPick { return o.c.h.store.Get().Calendars.Holidays }

// sync makes one place's calendar what the list says, and touches nothing that's right already.
func (o *Holidays) sync(ctx context.Context, place string, props bool) error {
	pick, on := o.picks()[place]
	l := o.get()
	p := l.byID[place]
	if !on || p == nil {
		return errNoHolidays
	}
	c, slug := o.c, holidaySlug(place)
	dir := "/" + o.owner + "/" + slug + "/"
	look := calProps("calendar", "Public holidays: "+p.name(), cmp.Or(pick.Color, "#d13438"))
	code, b, err := c.do(ctx, o.owner, "PROPFIND", dir, "application/xml", []byte(calAskEtags))
	switch {
	case err != nil:
		return err
	case code == http.StatusNotFound:
		b = nil
		if _, err := c.must(ctx, o.owner, "MKCOL", dir, "application/xml", []byte(`<mkcol xmlns="DAV:"><set><prop><resourcetype><collection/><calendar xmlns="urn:ietf:params:xml:ns:caldav"/></resourcetype>`+look+`</prop></set></mkcol>`)); err != nil {
			return err
		}
	case code >= 300:
		return fmt.Errorf("the calendar server refused it (%d)", code)
	case props:
		if _, err := c.must(ctx, o.owner, "PROPPATCH", dir, "application/xml", []byte(`<propertyupdate xmlns="DAV:"><set><prop>`+look+`</prop></set></propertyupdate>`)); err != nil {
			return err
		}
	}
	want := l.events(p, pick)
	if b != nil {
		have, err := calNames(b)
		if err != nil {
			return err
		}
		for _, name := range have {
			if _, ok := want[name]; ok {
				delete(want, name)
			} else if _, err := c.must(ctx, o.owner, "DELETE", dir+name, "", nil); err != nil {
				return err
			}
		}
	}
	for name, data := range want {
		if _, err := c.must(ctx, o.owner, "PUT", dir+name, "text/calendar; charset=utf-8", []byte(data), "If-None-Match", "*"); err != nil {
			return err
		}
	}
	return o.show(ctx, slug, dir)
}

// show shares the calendar with the owner, to look at only.
func (o *Holidays) show(ctx context.Context, slug, dir string) error {
	c, seen := o.c, "/"+o.c.owner+"/"+calHolidays+slug+"/"
	c.mu.Lock()
	defer c.mu.Unlock()
	have, err := c.shares(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(have, func(s calShare) bool { return s.PathOrToken == seen }) {
		return nil
	}
	b, _ := json.Marshal(map[string]any{"PathOrToken": seen, "PathMapped": dir, "User": o.c.owner, "Permissions": "r", "Enabled": true, "Hidden": false})
	if _, err := c.must(ctx, o.owner, "POST", "/.sharing/v1/map/create", "application/json", b); err != nil {
		return err
	}
	b, _ = json.Marshal(map[string]any{"PathOrToken": seen, "Enabled": true, "Hidden": false})
	_, err = c.must(ctx, o.c.owner, "POST", "/.sharing/v1/map/update", "application/json", b)
	return err
}

// remove takes one place's calendar away, here and on the devices.
func (o *Holidays) remove(ctx context.Context, place string) error {
	c, slug := o.c, holidaySlug(place)
	c.mu.Lock()
	defer c.mu.Unlock()
	b, _ := json.Marshal(map[string]any{"PathOrToken": "/" + o.c.owner + "/" + calHolidays + slug + "/"})
	if code, _, err := c.do(ctx, o.owner, "POST", "/.sharing/v1/map/delete", "application/json", b); err != nil {
		return err
	} else if code >= 300 && code != http.StatusNotFound {
		return fmt.Errorf("the calendar server refused it (%d)", code)
	}
	code, _, err := c.do(ctx, o.owner, "DELETE", "/"+o.owner+"/"+slug+"/", "", nil)
	if err == nil && code >= 300 && code != http.StatusNotFound {
		err = fmt.Errorf("the calendar server refused it (%d)", code)
	}
	return err
}

// syncAll goes through every place. One that fails doesn't stop the others.
func (o *Holidays) syncAll(ctx context.Context) error {
	var all []error
	for place := range o.picks() {
		if err := o.sync(ctx, place, false); err != nil {
			all = append(all, fmt.Errorf("%s: %w", place, err))
		}
	}
	return errors.Join(all...)
}

// HolidayCheck is how often the hub looks for changes, and what the last look gave.
type HolidayCheck struct {
	Every   int             `json:"every,omitempty"` // hours; 0 is once a day
	Last    time.Time       `json:"last,omitzero"`
	Error   string          `json:"error,omitempty"`
	Changes []HolidayChange `json:"changes,omitempty"` // the newest first
}

// HolidayChange is a day that a new list has otherwise. No From: it's new. No To: it's gone.
type HolidayChange struct {
	At    time.Time `json:"at"`
	Place string    `json:"place"`
	Name  string    `json:"name"`
	From  string    `json:"from,omitempty"`
	Was   string    `json:"was,omitempty"`
	To    string    `json:"to,omitempty"`
	How   string    `json:"how,omitempty"`
}

var holidayEvery = []int{3, 6, 12, 24, 72, 168} // the list itself is made every 3 hours

func (k HolidayCheck) every() time.Duration { return time.Duration(cmp.Or(k.Every, 24)) * time.Hour }

// due says whether it's time to look. After a look that failed the next one comes within the hour, and
// also when something is about to be announced (near, in hijri.go).
func (k HolidayCheck) due(now time.Time, near bool) bool {
	wait := k.every()
	if k.Error != "" || near {
		wait = min(wait, time.Hour)
	}
	return now.Sub(k.Last) >= wait || k.Last.After(now)
}

func (o *Holidays) checked() HolidayCheck {
	if o.from != nil {
		return o.from.checked()
	}
	return o.c.h.store.Get().Calendars.HolidayCheck
}

// changes compares two lists for the places in use, for the days still to come that both cover.
func (o *Holidays) changes(was, now *holidayList, at time.Time) []HolidayChange {
	out, today := []HolidayChange{}, at.Format(time.DateOnly)
	for place := range o.picks() {
		a, b := was.byID[place], now.byID[place]
		if a == nil || b == nil {
			continue
		}
		old := map[string]HolidayView{}
		for _, v := range was.days(a, HolidayPick{}) {
			old[v.Key] = v
		}
		for _, v := range now.days(b, HolidayPick{}) {
			w, ok := old[v.Key]
			delete(old, v.Key)
			if y, _ := strconv.Atoi(v.Date[:4]); y <= was.To && max(v.Date, w.Date) >= today && (!ok || w.Date != v.Date || w.How != v.How) {
				out = append(out, HolidayChange{at, place, v.Name, w.Date, w.How, v.Date, v.How})
			}
		}
		for _, w := range old {
			if w.Date >= today {
				out = append(out, HolidayChange{At: at, Place: place, Name: w.Name, From: w.Date, Was: w.How})
			}
		}
	}
	slices.SortFunc(out, func(a, b HolidayChange) int {
		return cmp.Or(cmp.Compare(a.Place, b.Place), cmp.Compare(cmp.Or(a.To, a.From), cmp.Or(b.To, b.From)), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// check looks for a new list, brings the calendars up to date, and keeps what came of it.
func (o *Holidays) check(ctx context.Context) error {
	if o.from != nil {
		o.work.Lock()
		defer o.work.Unlock()
		return o.syncAll(ctx)
	}
	o.work.Lock()
	defer o.work.Unlock()
	was, at := o.get(), time.Now()
	err := o.refresh(ctx)
	if err != nil {
		err = fmt.Errorf("The last check failed: %w", err) // shown as a sentence
	}
	err = errors.Join(err, o.syncAll(ctx))
	news := []HolidayChange{}
	if l := o.get(); l != was {
		news = append(o.changes(was, l, at), o.hijriChanges(was, l, at)...)
	}
	for _, n := range news {
		L.Infof(calendarsApp, "public holidays, %s: %s was %s %s, now %s %s", n.Place, n.Name, cmp.Or(n.From, "not there"), n.Was, cmp.Or(n.To, "not there"), n.How)
	}
	return errors.Join(err, o.c.h.store.Update(func(s *State) error {
		k := &s.Calendars.HolidayCheck
		k.Last, k.Error = at, ""
		if err != nil {
			k.Error = trimTo(err.Error(), 300)
		}
		all := slices.Concat(news, k.Changes)
		k.Changes = all[:min(len(all), 40)]
		return nil
	}))
}

func (o *Holidays) dueNow() bool { now := time.Now(); return o.checked().due(now, o.near(now)) }

// run looks for changes as often as it's set to. After a start, the calendars are first made what the
// list says: the hub itself may have come with a newer one.
func (o *Holidays) run(ctx context.Context) {
	if o.from != nil {
		o.follow(ctx)
		return
	}
	for first := true; ; time.Sleep(5 * time.Minute) {
		if len(o.picks()) == 0 && !o.hijriPick().On || !o.c.running() || !first && !o.dueNow() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		var err error
		if o.dueNow() {
			err = o.check(ctx)
		} else {
			o.work.Lock()
			err = o.syncAll(ctx)
			o.work.Unlock()
		}
		cancel()
		if first = false; err != nil {
			L.Warnf(calendarsApp, "public holidays: %v", err)
		}
	}
}

// follow keeps a person's holidays as the list says, whenever the hub has a new one.
func (o *Holidays) follow(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var last *holidayList
	for {
		if l := o.get(); l != last && len(o.picks()) > 0 && o.c.running() {
			c, cancel := context.WithTimeout(ctx, 5*time.Minute)
			if err := o.check(c); err != nil {
				L.Warnf(calendarsApp, "public holidays: %v", err)
			}
			cancel()
			last = l
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (c *Calendars) running() bool {
	p := c.app()
	if p == nil || !c.Enabled() {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state == "running"
}

// pageItems are the holidays among the page's calendars.
func (o *Holidays) pageItems() []calPageItem {
	out, l := []calPageItem{}, o.get()
	for place, pick := range o.picks() {
		if p := l.byID[place]; p != nil {
			slug := holidaySlug(place)
			out = append(out, calPageItem{ID: calHolidays + slug, Kind: "calendar", Name: "Public holidays: " + p.name(), Color: cmp.Or(pick.Color, "#d13438"), Tag: o.c.tag(o.owner, slug), ReadOnly: true, Holidays: place, owner: o.c.owner})
		}
	}
	slices.SortFunc(out, func(a, b calPageItem) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func (o *Holidays) routes(mux *http.ServeMux) {
	type call = func(ctx context.Context, r *http.Request, s *Session) (any, error)
	const quick = time.Minute

	mux.HandleFunc("GET /api/calendars/holidays", o.c.browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		l, picks := o.get(), o.picks()
		type row struct {
			ID       string `json:"id"`
			Country  string `json:"country"`
			Region   string `json:"region,omitempty"`
			Official bool   `json:"official,omitempty"`
			On       bool   `json:"on,omitempty"`
		}
		out := make([]row, 0, len(l.Places))
		for _, p := range l.Places {
			if len(p.Days) > 0 {
				_, on := picks[p.ID]
				out = append(out, row{p.ID, p.Country, p.Region, p.Official != nil, on})
			}
		}
		k := o.checked()
		k.Every = int(k.every() / time.Hour)
		return map[string]any{"made": l.Made, "from": l.From, "to": l.To, "places": out, "check": k, "choices": holidayEvery}, nil
	}))
	mux.HandleFunc("PUT /api/calendars/holidays-check", o.c.browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		var in struct{ Every int }
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		if o.from != nil {
			return nil, errOwnerSets
		}
		if !slices.Contains(holidayEvery, in.Every) {
			return nil, errors.New("choose how often to look")
		}
		return map[string]bool{"ok": true}, o.c.h.store.Update(func(s *State) error { s.Calendars.HolidayCheck.Every = in.Every; return nil })
	}))
	mux.HandleFunc("POST /api/calendars/holidays-check", o.c.browser(3*time.Minute, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		if err := o.check(ctx); err != nil {
			return nil, err
		}
		return o.checked(), nil
	}))

	o.hijriRoutes(mux)

	// view is one place with all its days, whether it's in the calendar or not.
	view := func(place string) (any, error) {
		l := o.get()
		p := l.byID[place]
		if p == nil {
			return nil, errNoHolidays
		}
		pick, on := o.picks()[place]
		return map[string]any{
			"id": place, "name": p.name(), "on": on, "color": cmp.Or(pick.Color, "#d13438"), "sure": pick.Sure, "days": l.days(p, pick), "how": holidayHow,
			"official": p.Official, "law": p.Law, "announced": p.Announced, "note": p.Note, "alone": p.Alone, "made": l.Made, "from": l.From, "to": l.To,
		}, nil
	}
	mux.HandleFunc("GET /api/calendars/holidays/{place}", o.c.browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		return view(r.PathValue("place"))
	}))

	// change edits what's kept about a place, and makes its calendar so. When that fails, nothing is kept.
	change := func(fn func(r *http.Request, l *holidayList, p *holidayPlace, pick *HolidayPick, on bool) error) http.HandlerFunc {
		return o.c.browser(3*time.Minute, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
			o.work.Lock()
			defer o.work.Unlock()
			l, place := o.get(), r.PathValue("place")
			p := l.byID[place]
			if p == nil || len(p.Days) == 0 {
				return nil, errNoHolidays
			}
			old, on := o.picks()[place]
			pick := HolidayPick{Color: old.Color, Sure: old.Sure, Fixes: map[string]string{}}
			for k, v := range old.Fixes {
				pick.Fixes[k] = v
			}
			if err := fn(r, l, p, &pick, on); err != nil {
				return nil, err
			}
			if err := o.keep(place, &pick); err != nil {
				return nil, err
			}
			if err := o.sync(ctx, place, true); err != nil {
				if on {
					_ = o.keep(place, &old)
				} else {
					_ = o.keep(place, nil)
				}
				return nil, err
			}
			return view(place)
		})
	}
	mux.HandleFunc("PUT /api/calendars/holidays/{place}", change(func(r *http.Request, l *holidayList, p *holidayPlace, pick *HolidayPick, on bool) error {
		var in struct {
			Color string
			Sure  bool
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if in.Color != "" && (len(in.Color) != 7 || !reColor.MatchString(in.Color)) {
			return errors.New("choose a colour")
		}
		pick.Color, pick.Sure = cmp.Or(in.Color, pick.Color), in.Sure
		return nil
	}))
	mux.HandleFunc("PUT /api/calendars/holidays/{place}/day", change(func(r *http.Request, l *holidayList, p *holidayPlace, pick *HolidayPick, on bool) error {
		var in struct {
			Key  string
			Date string // where it is, "" when it isn't a holiday
			Undo bool
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if !on {
			return errNoHolidays
		}
		i := slices.IndexFunc(l.days(p, HolidayPick{}), func(v HolidayView) bool { return v.Key == in.Key })
		if i < 0 {
			return errors.New("that day isn't in the list any more")
		}
		day := l.days(p, HolidayPick{})[i]
		switch {
		case day.How == "official":
			return errors.New("that day is official, so it can't be changed here")
		case in.Undo:
			delete(pick.Fixes, in.Key)
			return nil
		case in.Date != "":
			t, err := time.Parse(time.DateOnly, in.Date)
			was, _ := time.Parse(time.DateOnly, day.Date)
			if d := t.Sub(was); err != nil || d > 31*24*time.Hour || d < -31*24*time.Hour {
				return errors.New("choose a day within a month of the one in the list")
			}
		}
		pick.Fixes[in.Key] = in.Date
		return nil
	}))
	mux.HandleFunc("DELETE /api/calendars/holidays/{place}", o.c.browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		o.work.Lock()
		defer o.work.Unlock()
		place := r.PathValue("place")
		if _, on := o.picks()[place]; !on {
			return nil, errNoHolidays
		}
		if err := o.remove(ctx, place); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, o.keep(place, nil)
	}))
}

// keep stores what's chosen for a place; nil takes it out. The map is made anew, as others may be reading it.
func (o *Holidays) keep(place string, pick *HolidayPick) error {
	return o.c.h.store.Update(func(s *State) error {
		m := map[string]HolidayPick{}
		for k, v := range s.Calendars.Holidays {
			m[k] = v
		}
		if delete(m, place); pick != nil {
			m[place] = *pick
		}
		s.Calendars.Holidays = m
		return nil
	})
}
