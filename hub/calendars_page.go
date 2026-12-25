package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Calendars & contacts in the hub's menu (web/assets/calendar.js). It reads and changes the same
// files as the phones do, by asking Radicale as a phone would, so each side sees the other's changes.
//
// The hub hands the page the entries as they are (.ics and .vcf text), and stores what the page
// sends. What an entry means is worked out in one place only, web/assets/cal-core.js.

var (
	errCalGone    = errors.New("it isn't there any more: it was deleted or moved on another device")
	errCalChanged = errors.New("it was changed on another device meanwhile, so nothing was saved here")
	errCalSame    = errors.New("that calendar or address book has this one already")
)

const (
	calPageSpan = 400 * 24 * time.Hour // the most days one question may cover
	calBdays    = "birthdays-"         // + the address book's id: its birthdays as a calendar
)

// calPageItem is a calendar or address book on the page. Tag changes when anything in it does.
type calPageItem struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Count    int    `json:"count"`
	Tag      string `json:"tag"`
	ReadOnly bool   `json:"readOnly,omitempty"`
	Holidays string `json:"holidays,omitempty"` // the place whose public holidays it has

	owner string
}

func (i calPageItem) path() string { return "/" + i.owner + "/" + i.ID + "/" }
func (i calPageItem) ext() string  { return CalItem{Kind: i.Kind}.ext() }

// calPageEntry is one event, task or contact: a file. In a list of contacts, pictures are left out.
type calPageEntry struct {
	Name  string `json:"name"`
	Etag  string `json:"etag"`
	Data  string `json:"data"`
	Photo bool   `json:"photo,omitempty"`
}

type calPageList struct {
	Tag     string         `json:"tag"`
	Entries []calPageEntry `json:"entries"`
	Error   string         `json:"error,omitempty"`
}

type calBook struct {
	tag  string
	list []calPageEntry
}

// tag is a fingerprint of a calendar's files. Each change makes a new file, so names, times and
// file numbers are enough, and nothing has to be read.
func (c *Calendars) tag(owner, id string) string {
	h := sha256.New()
	dir := filepath.Join(c.dir, "data", "collection-root", owner, id)
	list, _ := os.ReadDir(dir)
	for _, f := range list {
		i, err := f.Info()
		if err != nil || strings.HasPrefix(f.Name(), ".") {
			continue
		}
		var n uint64
		if st, ok := i.Sys().(*syscall.Stat_t); ok {
			n = uint64(st.Ino)
		}
		fmt.Fprintf(h, "%s|%d|%d|%d\n", f.Name(), n, i.Size(), i.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil)[:9])
}

func (c *Calendars) pageItems(ctx context.Context) ([]calPageItem, error) {
	list, err := c.items(ctx)
	if err != nil {
		return nil, err
	}
	out, days := []calPageItem{}, []calPageItem{}
	for _, it := range list {
		p := calPageItem{ID: it.ID, Kind: it.Kind, Name: it.Name, Color: it.Color, Count: it.Count, Tag: c.tag(c.owner, it.ID), owner: c.owner}
		out = append(out, p)
		if it.Birthdays {
			days = append(days, calPageItem{ID: calBdays + it.ID, Kind: "calendar", Name: "Birthdays: " + it.Name, Color: it.Color, Tag: p.Tag, ReadOnly: true, owner: c.owner})
		}
	}
	return slices.Concat(out, days, c.hol.pageItems()), nil
}

func (c *Calendars) pageItem(ctx context.Context, id string) (calPageItem, error) {
	list, err := c.pageItems(ctx)
	if err != nil {
		return calPageItem{}, err
	}
	i := slices.IndexFunc(list, func(x calPageItem) bool { return x.ID == id })
	if i < 0 {
		return calPageItem{}, errNoCalendar
	}
	return list[i], nil
}

type calReport struct {
	Responses []struct {
		Href  string `xml:"DAV: href"`
		Stats []struct {
			Status string `xml:"DAV: status"`
			Prop   struct {
				Etag string `xml:"DAV: getetag"`
				Cal  string `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
				Card string `xml:"urn:ietf:params:xml:ns:carddav address-data"`
			} `xml:"DAV: prop"`
		} `xml:"DAV: propstat"`
	} `xml:"DAV: response"`
}

const calAsk = `<C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><D:prop><D:getetag/><C:calendar-data/></D:prop><C:filter><C:comp-filter name="VCALENDAR"><C:comp-filter name="%s">%s</C:comp-filter></C:comp-filter></C:filter></C:calendar-query>`

func calAskEvents(from, to time.Time) string {
	const f = "20060102T150405Z"
	return fmt.Sprintf(calAsk, "VEVENT", `<C:time-range start="`+from.UTC().Format(f)+`" end="`+to.UTC().Format(f)+`"/>`)
}

const calAskBook = `<C:addressbook-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav"><D:prop><D:getetag/><C:address-data/></D:prop></C:addressbook-query>`

const calAskEtags = `<D:propfind xmlns:D="DAV:"><D:prop><D:getetag/></D:prop></D:propfind>`

// report asks for a calendar's entries: with REPORT for the entries themselves, with PROPFIND for
// their names and etags only.
func (c *Calendars) report(ctx context.Context, it calPageItem, method, question string) ([]calPageEntry, error) {
	b, err := c.must(ctx, c.owner, method, it.path(), "application/xml", []byte(question), "Depth", "1")
	if err != nil {
		return nil, err
	}
	return calEntries(b, method == "PROPFIND")
}

// calNames gives only the names out of such an answer.
func calNames(b []byte) ([]string, error) {
	list, err := calEntries(b, true)
	names := make([]string, len(list))
	for i, e := range list {
		names[i] = e.Name
	}
	return names, err
}

// calEntries reads the calendar server's answer. bare: names and etags alone will do.
func calEntries(b []byte, bare bool) ([]calPageEntry, error) {
	var ms calReport
	if err := xml.Unmarshal(b, &ms); err != nil {
		return nil, fmt.Errorf("the calendar server's answer can't be read: %w", err)
	}
	out := []calPageEntry{}
	for _, r := range ms.Responses {
		href, err := url.PathUnescape(r.Href)
		if err != nil || strings.HasSuffix(href, "/") { // the calendar itself
			continue
		}
		for _, st := range r.Stats {
			if data := st.Prop.Cal + st.Prop.Card; strings.Contains(st.Status, " 200") && (data != "" || bare) {
				out = append(out, calPageEntry{Name: path.Base(href), Etag: st.Prop.Etag, Data: data})
			}
		}
	}
	return out, nil
}

// lists asks several calendars at once. One that fails doesn't hide the others.
func (c *Calendars) lists(ctx context.Context, items []calPageItem, ask func(calPageItem) ([]calPageEntry, error)) map[string]calPageList {
	out := map[string]calPageList{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slot := make(chan struct{}, 4)
	for _, it := range items {
		wg.Go(func() {
			slot <- struct{}{}
			defer func() { <-slot }()
			l := calPageList{Tag: it.Tag} // from before the question: a change meanwhile is asked for again
			list, err := ask(it)
			if err != nil {
				l.Error, l.Tag = err.Error(), ""
			}
			l.Entries = list
			if list == nil {
				l.Entries = []calPageEntry{}
			}
			mu.Lock()
			out[it.ID] = l
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}

// contacts gives an address book without its pictures, which may be most of it. It's kept until
// something in the book changes.
func (c *Calendars) contacts(ctx context.Context, it calPageItem) ([]calPageEntry, error) {
	kept, _ := c.books.Load(it.ID)
	old, _ := kept.(calBook)
	if old.list != nil && old.tag == it.Tag {
		return old.list, nil
	}
	list, err := c.bookChanges(ctx, it, old.list)
	if list == nil && err == nil {
		if list, err = c.report(ctx, it, "REPORT", calAskBook); err == nil {
			for i := range list {
				list[i].Data, list[i].Photo = calLite(list[i].Data)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	c.books.Store(it.ID, calBook{it.Tag, list})
	return list, nil
}

// bookChanges brings a list of contacts up to date by asking only for those that changed: with
// pictures, a whole book can be many megabytes. It gives nil when the whole book is the better way.
func (c *Calendars) bookChanges(ctx context.Context, it calPageItem, old []calPageEntry) ([]calPageEntry, error) {
	if len(old) == 0 {
		return nil, nil
	}
	now, err := c.report(ctx, it, "PROPFIND", calAskEtags)
	if err != nil {
		return nil, err
	}
	have := make(map[string]calPageEntry, len(old))
	for _, e := range old {
		have[e.Name] = e
	}
	list, ask := make([]calPageEntry, 0, len(now)), []string{}
	for _, e := range now {
		if h, ok := have[e.Name]; ok && h.Etag == e.Etag {
			list = append(list, h)
		} else {
			ask = append(ask, e.Name)
		}
	}
	if len(ask) > 100 {
		return nil, nil
	}
	if len(ask) > 0 {
		changed, err := c.report(ctx, it, "REPORT", it.askFor(ask...))
		if err != nil {
			return nil, err
		}
		for _, e := range changed {
			e.Data, e.Photo = calLite(e.Data)
			list = append(list, e)
		}
	}
	return list, nil
}

// calLite leaves out a contact's pictures, sounds and keys, and says whether it has a picture.
func calLite(data string) (string, bool) {
	raw, whole := calLines([]byte(data))
	var b strings.Builder
	photo := false
	for i, l := range whole {
		switch name, _ := calProp(l); name {
		case "PHOTO":
			photo = photo || calEmbedded(l)
			continue
		case "LOGO", "SOUND", "KEY":
			continue
		}
		b.WriteString(raw[i] + "\r\n")
	}
	return b.String(), photo
}

// calEmbedded says whether a PHOTO line holds the picture itself. One that's only an address on
// another site isn't fetched: that site would learn who looks at the contact.
func calEmbedded(l string) bool {
	_, v := calProp(l)
	low := strings.ToLower(v[:min(len(v), 10)])
	return v != "" && !strings.HasPrefix(low, "http:") && !strings.HasPrefix(low, "https:")
}

var calPictures = []string{"image/jpeg", "image/png", "image/gif", "image/webp"}

// calPicture takes the picture out of a contact. Its kind is told from the picture itself.
func calPicture(data string) ([]byte, string) {
	_, whole := calLines([]byte(data))
	for _, l := range whole {
		name, v := calProp(l)
		if name != "PHOTO" || !calEmbedded(l) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(v), "data:") { // Radicale escapes the ; and , of these
			_, v, _ = strings.Cut(v, ",")
		}
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(v), ""))
		if err != nil {
			continue
		}
		if t := http.DetectContentType(b); slices.Contains(calPictures, t) {
			return b, t
		}
	}
	return nil, ""
}

// calEntryName says whether a name from the page is that of an entry, and not a path elsewhere.
func calEntryName(s string) bool {
	return s != "" && len(s) <= 250 && !strings.HasPrefix(s, ".") && !strings.ContainsAny(s, "/\\\x00\r\n")
}

// askFor is the question for entries by name, so that the text and its etag come from the same moment.
func (i calPageItem) askFor(names ...string) string {
	what, ns, data := "calendar", "caldav", "calendar-data"
	if i.Kind == "contacts" {
		what, ns, data = "addressbook", "carddav", "address-data"
	}
	var b strings.Builder
	for _, n := range names {
		b.WriteString("<D:href>" + xmlText((&url.URL{Path: i.path() + n}).EscapedPath()) + "</D:href>")
	}
	return `<C:` + what + `-multiget xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:` + ns + `"><D:prop><D:getetag/><C:` + data + `/></D:prop>` + b.String() + `</C:` + what + `-multiget>`
}

func (c *Calendars) entry(ctx context.Context, it calPageItem, name string) (calPageEntry, error) {
	list, err := c.report(ctx, it, "REPORT", it.askFor(name))
	if err != nil {
		return calPageEntry{}, err
	}
	if len(list) == 0 {
		return calPageEntry{}, errCalGone
	}
	list[0].Photo = it.Kind == "contacts" && strings.Contains(strings.ToUpper(list[0].Data), "PHOTO") && func() bool { b, _ := calPicture(list[0].Data); return b != nil }()
	return list[0], nil
}

// calOne checks what the page sends: one event or contact, and of the right kind.
func calOne(it calPageItem, data string) error {
	f, err := readCalFile([]byte(data))
	if err != nil {
		return err
	}
	if f.kind != it.Kind || len(f.entries) != 1 {
		return errors.New("that isn't one entry for this calendar or address book")
	}
	return nil
}

// save stores one entry. Without an etag it's a new one, and never replaces another.
func (c *Calendars) save(ctx context.Context, it calPageItem, name, data, etag string) (calPageEntry, error) {
	if it.ReadOnly {
		return calPageEntry{}, errors.New("this calendar can only be looked at")
	}
	if err := calOne(it, data); err != nil {
		return calPageEntry{}, err
	}
	if len(data) > calMaxItem {
		return calPageEntry{}, errors.New("that's too big: 20 MB at most")
	}
	typ := map[string]string{"calendar": "text/calendar; charset=utf-8", "contacts": "text/vcard; charset=utf-8"}[it.Kind]
	head := []string{"If-Match", etag}
	if etag == "" {
		head = []string{"If-None-Match", "*"}
	}
	code, b, err := c.do(ctx, c.owner, "PUT", it.path()+name, typ, []byte(data), head...)
	switch {
	case err != nil:
		return calPageEntry{}, err
	case code == http.StatusPreconditionFailed:
		return calPageEntry{}, errCalChanged
	case code == http.StatusConflict:
		return calPageEntry{}, errCalSame
	case code == http.StatusBadRequest:
		return calPageEntry{}, errors.New("the calendar server couldn't read it, so it wasn't saved. Its log says why")
	case code >= 300:
		return calPageEntry{}, fmt.Errorf("the calendar server refused it (%d %s)", code, trimTo(strings.TrimSpace(string(b)), 200))
	}
	return c.entry(ctx, it, name) // Radicale writes it its own way, so the page gets what's stored
}

// moveEntry puts an entry into another calendar or address book, and gives it as it is there.
func (c *Calendars) moveEntry(ctx context.Context, from, to calPageItem, name, etag string) (calPageEntry, error) {
	if from.ReadOnly || to.ReadOnly || from.Kind != to.Kind {
		return calPageEntry{}, errors.New("it can't be moved there")
	}
	now, err := c.entry(ctx, from, name)
	if err != nil {
		return calPageEntry{}, err
	}
	if now.Etag != etag {
		return calPageEntry{}, errCalChanged
	}
	for _, n := range []string{name, randHex(16) + to.ext()} { // the name may be taken there
		code, b, err := c.do(ctx, c.owner, "MOVE", from.path()+name, "", nil, "Destination", c.base+(&url.URL{Path: to.path() + n}).EscapedPath(), "Overwrite", "F")
		switch {
		case err != nil:
			return calPageEntry{}, err
		case code == http.StatusPreconditionFailed:
			continue
		case code == http.StatusConflict:
			return calPageEntry{}, errCalSame
		case code >= 300:
			return calPageEntry{}, fmt.Errorf("the calendar server refused it (%d %s)", code, trimTo(strings.TrimSpace(string(b)), 200))
		}
		return c.entry(ctx, to, n)
	}
	return calPageEntry{}, errCalSame
}

// firstRead has the calendar server read what was just brought in. It remembers what it found, so
// neither the page nor a phone waits for that later: 5000 events take it about 15 seconds, once.
func (c *Calendars) firstRead(id string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		it, err := c.pageItem(ctx, id)
		if err != nil {
			return
		}
		if it.Kind == "contacts" {
			_, _ = c.contacts(ctx, it)
			return
		}
		now := time.Now()
		_, _ = c.report(ctx, it, "REPORT", calAskEvents(now, now.AddDate(0, 0, 1)))
	}()
}

func (c *Calendars) pageRoutes(mux *http.ServeMux) {
	const quick, slow = 30 * time.Second, 3 * time.Minute
	type call = func(ctx context.Context, r *http.Request, s *Session) (any, error)

	mux.HandleFunc("GET /api/calendars/page", c.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if s.App {
			jsonErr(w, http.StatusForbidden, errAppCalendars)
			return
		}
		out := map[string]any{"on": c.Enabled(), "items": []calPageItem{}}
		if p := c.app(); p != nil && c.Enabled() {
			p.mu.Lock()
			out["state"] = p.state
			p.mu.Unlock()
		}
		if out["state"] == "running" {
			ctx, cancel := context.WithTimeout(r.Context(), quick)
			defer cancel()
			if list, err := c.pageItems(ctx); err != nil {
				out["error"] = err.Error()
			} else {
				out["items"] = list
			}
		}
		writeJSON(w, http.StatusOK, out)
	}))

	// The entries of all calendars, or of those in ?ids=a,b.
	list := func(kind string, ask func(ctx context.Context, r *http.Request) (func(calPageItem) ([]calPageEntry, error), error)) call {
		return func(ctx context.Context, r *http.Request, s *Session) (any, error) {
			fn, err := ask(ctx, r)
			if err != nil {
				return nil, err
			}
			items, err := c.pageItems(ctx)
			if err != nil {
				return nil, err
			}
			ids := strings.Split(r.URL.Query().Get("ids"), ",")
			items = slices.DeleteFunc(items, func(x calPageItem) bool {
				return x.Kind != kind || ids[0] != "" && !slices.Contains(ids, x.ID)
			})
			return map[string]any{"lists": c.lists(ctx, items, fn)}, nil
		}
	}
	mux.HandleFunc("GET /api/calendars/events", c.browser(slow, list("calendar", func(ctx context.Context, r *http.Request) (func(calPageItem) ([]calPageEntry, error), error) {
		from, err1 := time.Parse("2006-01-02", r.URL.Query().Get("from"))
		to, err2 := time.Parse("2006-01-02", r.URL.Query().Get("to"))
		if err1 != nil || err2 != nil || !to.After(from) || to.Sub(from) > calPageSpan {
			return nil, errors.New("ask for a range of days, at most a year")
		}
		// A day more on both sides, for the time zones.
		q := calAskEvents(from.AddDate(0, 0, -1), to.AddDate(0, 0, 1))
		return func(it calPageItem) ([]calPageEntry, error) { return c.report(ctx, it, "REPORT", q) }, nil
	})))
	mux.HandleFunc("GET /api/calendars/tasks", c.browser(slow, list("calendar", func(ctx context.Context, r *http.Request) (func(calPageItem) ([]calPageEntry, error), error) {
		return func(it calPageItem) ([]calPageEntry, error) {
			if it.ReadOnly {
				return nil, nil
			}
			return c.report(ctx, it, "REPORT", fmt.Sprintf(calAsk, "VTODO", ""))
		}, nil
	})))
	mux.HandleFunc("GET /api/calendars/contacts", c.browser(slow, list("contacts", func(ctx context.Context, r *http.Request) (func(calPageItem) ([]calPageEntry, error), error) {
		return func(it calPageItem) ([]calPageEntry, error) { return c.contacts(ctx, it) }, nil
	})))

	// One entry.
	one := func(fn func(ctx context.Context, r *http.Request, it calPageItem, name string) (any, error)) http.HandlerFunc {
		return c.browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
			name := r.PathValue("name")
			if !calEntryName(name) {
				return nil, errCalGone
			}
			it, err := c.pageItem(ctx, r.PathValue("id"))
			if err != nil {
				return nil, err
			}
			return fn(ctx, r, it, name)
		})
	}
	const at = " /api/calendars/items/{id}/entries/{name}"
	mux.HandleFunc("GET"+at, one(func(ctx context.Context, r *http.Request, it calPageItem, name string) (any, error) {
		return c.entry(ctx, it, name)
	}))
	mux.HandleFunc("PUT"+at, one(func(ctx context.Context, r *http.Request, it calPageItem, name string) (any, error) {
		var in struct{ Data, Etag string }
		if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2*calMaxItem)).Decode(&in); err != nil {
			return nil, errors.New("it didn't arrive whole, or it's too big")
		}
		return c.save(ctx, it, name, in.Data, in.Etag)
	}))
	mux.HandleFunc("DELETE"+at, one(func(ctx context.Context, r *http.Request, it calPageItem, name string) (any, error) {
		etag := r.URL.Query().Get("etag")
		if it.ReadOnly || etag == "" {
			return nil, errors.New("this can't be deleted here")
		}
		code, _, err := c.do(ctx, c.owner, "DELETE", it.path()+name, "", nil, "If-Match", etag)
		switch {
		case err != nil:
			return nil, err
		case code == http.StatusPreconditionFailed:
			return nil, errCalChanged
		case code == http.StatusNotFound:
			return nil, errCalGone
		case code >= 300:
			return nil, fmt.Errorf("the calendar server refused it (%d)", code)
		}
		return map[string]bool{"ok": true}, nil
	}))
	mux.HandleFunc("POST"+at+"/move", one(func(ctx context.Context, r *http.Request, it calPageItem, name string) (any, error) {
		var in struct{ To, Etag string }
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		to, err := c.pageItem(ctx, in.To)
		if err != nil {
			return nil, err
		}
		return c.moveEntry(ctx, it, to, name, in.Etag)
	}))
	mux.HandleFunc("GET"+at+"/photo", c.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if s.App {
			jsonErr(w, http.StatusForbidden, errAppCalendars)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), quick)
		defer cancel()
		var b []byte
		var typ string
		if name, id := r.PathValue("name"), r.PathValue("id"); c.Enabled() && calEntryName(name) && calEntryName(id) {
			if code, data, err := c.do(ctx, c.owner, "GET", "/"+c.owner+"/"+id+"/"+name, "", nil); err == nil && code == http.StatusOK {
				b, typ = calPicture(string(data))
			}
		}
		if b == nil {
			jsonErr(w, http.StatusNotFound, errors.New("no picture"))
			return
		}
		hd := w.Header()
		hd.Set("Content-Type", typ)
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		hd.Set("Cache-Control", "private, max-age=31536000, immutable") // the page asks with ?v=<etag>
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	}))
}
