package main

// One search over everything RaidPilot keeps: files, papers, notes, chats, places, the calendar,
// contacts, links, the reader, podcasts, the clipboard, movies and shows, and containers. Each part is
// asked at the same time and sends what it finds at once, so that a slow one holds nobody up.
//
// Never searched: DialDeck, which this server can't read by design, the passwords in Vaultwarden, and
// one-time codes. Everyone searches only what is theirs or shared with them.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	srFew       = 6   // of one part, when all are asked
	srMany      = 100 // of one part, when only that is asked
	srTime      = 12 * time.Second
	srMostFiles = 600_000 // names that are kept in memory
	srFresh     = 2 * time.Minute
	srSame      = 20 * time.Second // while somebody types, a list isn't fetched again for every letter
	srKeep      = 15 * time.Minute // names go out of memory when nobody has searched for so long
)

var errAppSearch = errors.New("the search only works in a browser signed in to RaidPilot, not for apps")

type srHit struct {
	Title findBit  `json:"title"`
	Text  *findBit `json:"text,omitempty"` // where the words are, when they aren't in the title
	Sub   string   `json:"sub,omitempty"`
	Day   string   `json:"day,omitempty"`  // 2026-12-24, which the page writes the way people there do
	Go    string   `json:"go"`             // where it opens in RaidPilot
	App   string   `json:"app,omitempty"`  // the app that page belongs to
	Open  string   `json:"open,omitempty"` // a web address
	Copy  string   `json:"copy,omitempty"`
	Pic   string   `json:"pic,omitempty"`
	Icon  string   `json:"icon,omitempty"`

	long  string // the text in which the words are looked up
	score int
	at    time.Time
}

type srFound struct {
	hits []srHit
	all  int    // how many there are
	near bool   // nothing has the words exactly: these have some a letter off
	note string // what the page says under them
}

// srAsk is one question.
type srAsk struct {
	q     string
	words []findWord
	most  int
	s     *Session
}

type srPart struct {
	id, name string
	on       func() bool
	find     func(ctx context.Context, a *srAsk, put func(srFound)) error
}

type OneSearch struct {
	h     *Hub
	names *srNames
	cal   *srCalendar

	arrMu sync.Mutex
	arrAt time.Time
	arr   []*arrTitle

	boxMu sync.Mutex
	boxAt time.Time
	box   []aiContainer
}

func newOneSearch(h *Hub) *OneSearch {
	return &OneSearch{h: h, names: &srNames{h: h}, cal: &srCalendar{files: map[string]*srEntry{}}}
}

func (x *OneSearch) parts() []srPart {
	h, own := x.h, x.h.main == nil
	list := []srPart{
		{documentsApp, "Documents", h.documents.Enabled, x.documents},
		{"notes", "Notes", h.notesOn, x.notes},
		{"calendar", "Calendar", h.calendars.Enabled, x.calendar},
		{"contacts", "Contacts", h.calendars.Enabled, x.contacts},
		{placesApp, "Places", func() bool { return h.places.Enabled() || h.timeline.Enabled() }, x.places},
		{"files", "Files", func() bool { return h.appOn("shelf") }, x.names.find},
		{"flowchat", "Flowchat", func() bool { return h.appOn("flowchat") }, x.chats},
		{"clipboard", "Clipboard", func() bool { return own || h.serviceOn(clipApp) }, x.clipboard},
		{"links", "Links", h.links.Enabled, x.links},
		{"reader", "Reader", h.links.Enabled, x.reader},
		{"podcasts", "Podcasts", h.podcasts.Enabled, x.podcasts},
	}
	if own {
		list = append(list,
			srPart{"arrdeck", "Movies and shows", func() bool { return h.appOn("arrdeck") && len(h.arrEach("", "")) > 0 }, x.movies},
			srPart{"containers", "Containers", func() bool { return h.guard != nil && h.guard.url != "" && h.guard.key != "" }, x.containers})
	}
	return slices.DeleteFunc(list, func(p srPart) bool { return !p.on() })
}

// ---------- finding in a list ----------

// srThing is one of many: its words, folded, and what to show when it's among the first.
type srThing struct {
	title, rest string
	at          time.Time
	plus        int
	show        func() srHit
}

// score says how good a find it is; 0 when a word is missing.
func (a *srAsk) score(title, rest string, near bool) int {
	n := 0
	for i := range a.words {
		w := &a.words[i]
		at, to := w.at(title, 0)
		if at < 0 && near {
			at, to = w.near(title)
		}
		if at >= 0 {
			n += 8
			if at == 0 {
				n += 3
			}
			if after, _ := utf8.DecodeRuneInString(title[to:]); to == len(title) || !wordRune(after) { // the whole word
				n += 2
			}
			continue
		}
		at, _ = w.at(rest, 0)
		if at < 0 && near {
			at, _ = w.near(rest)
		}
		if at < 0 {
			return 0
		}
		n++
	}
	return n
}

// pick gives the best of a list. When nothing has the words, those with a typing mistake do.
func (a *srAsk) pick(ctx context.Context, things []srThing) srFound {
	var f srFound
	if len(a.words) == 0 {
		return f
	}
	type cand struct{ i, score int }
	for _, f.near = range []bool{false, true} {
		var c []cand
		for i := range things {
			if i%512 == 0 && ctx.Err() != nil {
				return f
			}
			if n := a.score(things[i].title, things[i].rest, f.near); n > 0 {
				c = append(c, cand{i, n + things[i].plus})
			}
		}
		if len(c) == 0 {
			continue
		}
		slices.SortStableFunc(c, func(x, y cand) int {
			return cmp.Or(cmp.Compare(y.score, x.score), things[y.i].at.Compare(things[x.i].at))
		})
		f.all = len(c)
		for _, x := range c[:min(len(c), a.most)] {
			h := things[x.i].show()
			a.mark(&h, f.near)
			f.hits = append(f.hits, h)
		}
		return f
	}
	f.near = false
	return f
}

// mark puts the found words in bold.
func (a *srAsk) mark(h *srHit, near bool) {
	h.Title = markBits(trimRunes(h.Title.Text, 240), a.words, near)
	if h.long == "" {
		return
	}
	title := foldText(h.Title.Text)
	var rest []findWord
	for i := range a.words {
		at, _ := a.words[i].at(title, 0)
		if at < 0 && near {
			at, _ = a.words[i].near(title)
		}
		if at < 0 {
			rest = append(rest, a.words[i])
		}
	}
	if len(rest) == 0 {
		return
	}
	if b, ok := bitOf(h.long, rest, near); ok {
		h.Text = &b
	}
}

func trimRunes(s string, most int) string {
	for i := range s {
		if most--; most < 0 {
			return s[:i] + "…"
		}
	}
	return s
}

func srTitle(s string) findBit { return findBit{Text: cmp.Or(plLine(s, 300), "(No title)")} }

// ---------- the parts ----------

func (x *OneSearch) documents(_ context.Context, a *srAsk, put func(srFound)) error {
	d := x.h.documents
	hits, near := d.search(a.q, srMany*5)
	f := srFound{all: len(hits), near: near}
	for _, y := range hits[:min(len(hits), a.most)] {
		d.mu.Lock()
		doc := d.find(y.ID)
		if doc == nil {
			d.mu.Unlock()
			continue
		}
		c := *doc
		d.mu.Unlock()
		sub := []string{dcKindOf(c.Kind).Name}
		if c.Who != "" && !strings.Contains(c.Title, c.Who) {
			sub = append(sub, c.Who)
		}
		if c.Amount != "" {
			sub = append(sub, c.Amount)
		}
		h := srHit{Title: srTitle(c.Title), Text: y.Bit, Sub: strings.Join(sub, " · "), Day: c.Date, Go: "#/documents/" + c.ID, Icon: "documents"}
		if c.Thumb {
			h.Pic = fmt.Sprintf("/api/documents/%s/thumb?%d", c.ID, c.Mod)
		}
		a.mark(&h, near)
		f.hits = append(f.hits, h)
	}
	put(f)
	return nil
}

// flowchat asks Flowchat, which keeps the chats and the notes.
func (x *OneSearch) flowchat(ctx context.Context, a *srAsk, path string, out any) error {
	h := x.h
	p := h.apps.Get("flowchat")
	done, err := h.apps.use(ctx, p)
	if err != nil {
		return err
	}
	defer done()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s", p.def.Port, path), nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-S71-Hub", h.cfg.Secret)
	req.Header.Set("X-S71-User", h.cfg.User)
	req.Header.Set("X-S71-Prefix", "")
	if a.s != nil {
		req.Header.Set("X-S71-Session", a.s.ID)
		req.Header.Set("X-S71-Device", a.s.Device)
	}
	resp, err := (&http.Client{Timeout: srTime}).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Flowchat doesn't answer")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict { // Notes as files is switched off
		return nil
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("Flowchat answered %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

func (x *OneSearch) notes(ctx context.Context, a *srAsk, put func(srFound)) error {
	var r struct {
		Hits []struct{ P, X string }
	}
	if err := x.flowchat(ctx, a, "/api/notefiles/find?q="+url.QueryEscape(a.q), &r); err != nil {
		return err
	}
	f := srFound{all: len(r.Hits)}
	for _, n := range r.Hits[:min(len(r.Hits), a.most)] {
		h := srHit{Title: srTitle(strings.TrimSuffix(path.Base(n.P), path.Ext(n.P))), Go: "/app/flowchat/notes/#" + srEscape(n.P), App: notesApp, Icon: "notes", long: strings.TrimPrefix(n.X, "…")}
		if dir := path.Dir(n.P); dir != "." {
			h.Sub = dir
		}
		a.mark(&h, false)
		f.hits = append(f.hits, h)
	}
	put(f)
	return nil
}

func (x *OneSearch) chats(ctx context.Context, a *srAsk, put func(srFound)) error {
	var r struct {
		All  int
		Hits []struct {
			ID, Kind, Title, Text, Device string
			TS                            float64
		}
	}
	if err := x.flowchat(ctx, a, fmt.Sprintf("/api/find?most=%d&q=%s", a.most, url.QueryEscape(a.q)), &r); err != nil {
		return err
	}
	f := srFound{all: r.All}
	for _, m := range r.Hits {
		h := srHit{App: "flowchat", Icon: "flowchat", Sub: m.Device, Day: time.UnixMilli(int64(m.TS)).Format(time.DateOnly)}
		switch m.Kind {
		case "note":
			h.Title, h.long, h.Go, h.Icon, h.Sub = srTitle(m.Title), m.Text, "/app/flowchat/#note-"+m.ID, "notes", "Encrypted note"
		case "file":
			h.Title, h.Go = srTitle(m.Title), "/app/flowchat/#msg-"+m.ID
		default:
			h.Go = "/app/flowchat/#msg-" + m.ID
			b, ok := bitOf(m.Text, a.words, false)
			if !ok {
				b = findBit{Text: trimRunes(m.Text, 200)}
			}
			h.Title = b
			f.hits = append(f.hits, h)
			continue
		}
		a.mark(&h, false)
		f.hits = append(f.hits, h)
	}
	put(f)
	return nil
}

func (x *OneSearch) places(ctx context.Context, a *srAsk, put func(srFound)) error {
	var things []srThing
	if p := x.h.places; p.Enabled() {
		p.mu.Lock()
		for _, y := range p.list {
			c := *y
			names := make([]string, len(c.Files))
			for i, f := range c.Files {
				names[i] = f.Name
			}
			t := srThing{title: foldText(c.Name), rest: foldText(strings.Join([]string{c.Address, c.About, c.Group, strings.Join(names, " ")}, " ")), at: c.Changed}
			if c.Star {
				t.plus = 2
			}
			t.show = func() srHit {
				return srHit{Title: srTitle(c.Name), Sub: cmp.Or(c.Address, c.Group), Go: "#/places/" + c.ID, Icon: placesApp, long: c.About + " " + strings.Join(names, " ")}
			}
			things = append(things, t)
		}
		p.mu.Unlock()
	}
	if t := x.h.timeline; t.Enabled() {
		t.mu.Lock()
		saved := make([]tlPlace, len(t.places))
		for i, y := range t.places {
			saved[i] = *y
		}
		t.mu.Unlock()
		for _, y := range saved {
			if slices.ContainsFunc(things, func(o srThing) bool { return o.title == foldText(y.Name) }) {
				continue // it's in both lists
			}
			things = append(things, srThing{title: foldText(y.Name), at: y.Created, show: func() srHit {
				return srHit{Title: srTitle(y.Name), Sub: "Timeline", Go: "#/timeline/places", Icon: "timeline"}
			}})
		}
	}
	put(a.pick(ctx, things))
	return nil
}

func (x *OneSearch) links(ctx context.Context, a *srAsk, put func(srFound)) error {
	l := x.h.links
	var things []srThing
	l.mu.Lock()
	for _, y := range l.d.Links {
		c := *y
		things = append(things, srThing{title: foldText(c.Title + " " + c.Slug), rest: foldText(c.Target), at: c.Created, show: func() srHit {
			return srHit{Title: srTitle(cmp.Or(c.Title, c.Slug)), Sub: "Short link: " + c.Slug, Go: "#/links/links", Open: srWeb(c.Target), Icon: "link", long: c.Target}
		}})
	}
	for _, y := range l.d.QRs {
		c := *y
		things = append(things, srThing{title: foldText(c.Name), rest: foldText(c.Text), at: c.Created, show: func() srHit {
			return srHit{Title: srTitle(cmp.Or(c.Name, c.Text)), Sub: "QR code", Go: "#/links/qr", Open: srWeb(c.Text), Icon: "link", long: c.Text}
		}})
	}
	l.mu.Unlock()
	put(a.pick(ctx, things))
	return nil
}

func (x *OneSearch) reader(ctx context.Context, a *srAsk, put func(srFound)) error {
	l := x.h.links
	var things []srThing
	l.mu.Lock()
	feeds := map[string]string{}
	for _, y := range l.d.Feeds {
		feeds[y.URL] = y.Title
		c := *y
		things = append(things, srThing{title: foldText(c.Title), rest: foldText(c.URL), plus: 2, show: func() srHit {
			return srHit{Title: srTitle(cmp.Or(c.Title, c.URL)), Sub: "A feed you follow", Go: "#/links/reader", Open: srWeb(c.Site), Icon: "links"}
		}})
	}
	for _, y := range l.d.Items {
		c := *y
		t := srThing{title: foldText(c.Title), rest: foldText(c.Author + " " + c.Summary), at: c.Date, show: func() srHit {
			return srHit{Title: srTitle(c.Title), Sub: feeds[c.Feed], Day: srDay(c.Date), Go: "#/links/reader", Open: srWeb(c.Link), Icon: "links", long: c.Summary}
		}}
		if c.Star {
			t.plus = 2
		}
		things = append(things, t)
	}
	l.mu.Unlock()
	put(a.pick(ctx, things))
	return nil
}

func (x *OneSearch) podcasts(ctx context.Context, a *srAsk, put func(srFound)) error {
	p := x.h.podcasts
	var things []srThing
	for _, u := range p.subscribed() {
		f := p.feeds.cached(u)
		if f == nil {
			continue
		}
		to := "#/podcasts/feed/" + url.PathEscape(u)
		things = append(things, srThing{title: foldText(f.Title), rest: foldText(f.Author + " " + f.Summary), at: f.Fetched, plus: 4, show: func() srHit {
			return srHit{Title: srTitle(f.Title), Sub: cmp.Or(f.Author, "Podcast"), Go: to, Icon: "podcasts", long: f.Summary}
		}})
		for i := range f.Episodes {
			e := &f.Episodes[i]
			things = append(things, srThing{title: foldText(e.Title), rest: foldText(f.Title + " " + e.Summary), at: e.Date, show: func() srHit {
				return srHit{Title: srTitle(e.Title), Sub: f.Title, Day: srDay(e.Date), Go: to, Icon: "podcasts", long: e.Summary}
			}})
		}
	}
	put(a.pick(ctx, things))
	return nil
}

func (x *OneSearch) clipboard(ctx context.Context, a *srAsk, put func(srFound)) error {
	var things []srThing
	for _, c := range x.h.clip.Items() {
		if c.Kind == "otp" || c.Kind == "image" || c.Text == "" {
			continue
		}
		things = append(things, srThing{title: foldText(c.Text), at: c.At, show: func() srHit {
			h := srHit{Title: srTitle(c.Text), Sub: "From " + c.From, Day: srDay(c.At), Go: "#/clipboard", Copy: c.Text, Icon: "clip"}
			if len(c.Text) > 200 {
				h.long = c.Text
			}
			return h
		}})
	}
	put(a.pick(ctx, things))
	return nil
}

func (x *OneSearch) movies(ctx context.Context, a *srAsk, put func(srFound)) error {
	x.arrMu.Lock()
	defer x.arrMu.Unlock()
	if x.arr == nil || time.Since(x.arrAt) > 5*time.Minute {
		// Goes on when the asker has typed another letter meanwhile: that search waits for the same list.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), srTime)
		defer cancel()
		var all []*arrTitle
		for _, p := range x.h.arrEach("", "") {
			lib, err := arrLibrary(ctx, p.svc, p.c)
			if err != nil {
				return err
			}
			all = append(all, lib...)
		}
		x.arr, x.arrAt = all, time.Now()
	}
	things := make([]srThing, 0, len(x.arr))
	for _, t := range x.arr {
		other := make([]string, 0, len(t.AlternateTitles)+1)
		if t.OriginalTitle != t.Title {
			other = append(other, t.OriginalTitle)
		}
		for _, o := range t.AlternateTitles {
			other = append(other, o.Title)
		}
		year := ""
		if t.Year > 0 {
			year = fmt.Sprintf(" (%d)", t.Year)
		}
		things = append(things, srThing{title: foldText(t.Title + year), rest: foldText(strings.Join(other, " ")), show: func() srHit {
			return srHit{Title: srTitle(t.Title + year), Sub: strings.TrimPrefix(t.state(), arrThere), Go: "/app/arrdeck/", App: "arrdeck", Icon: "arrdeck", long: strings.Join(other, ", ")}
		}})
	}
	put(a.pick(ctx, things))
	return nil
}

func (x *OneSearch) containers(ctx context.Context, a *srAsk, put func(srFound)) error {
	x.boxMu.Lock()
	defer x.boxMu.Unlock()
	if time.Since(x.boxAt) > srSame {
		list, err := aiContainers(ctx, x.h)
		if err != nil {
			return err
		}
		x.box, x.boxAt = list, time.Now()
	}
	var things []srThing
	for _, c := range x.box {
		things = append(things, srThing{title: foldText(c.name()), show: func() srHit {
			return srHit{Title: srTitle(c.name()), Sub: c.Status, Go: "/app/raidpilot/#/docker", App: "raidpilot", Icon: "raidpilot"}
		}})
	}
	put(a.pick(ctx, things))
	return nil
}

func srDay(t time.Time) string {
	if t.Year() < 1971 {
		return ""
	}
	return t.Local().Format(time.DateOnly)
}

// srWeb gives an address only if it's a web page's.
func srWeb(u string) string {
	if p, err := url.Parse(u); err != nil || p.Host == "" || p.Scheme != "http" && p.Scheme != "https" {
		return ""
	}
	return u
}

// srEscape writes a path for a link, each name by itself.
func srEscape(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = strings.ReplaceAll(url.QueryEscape(parts[i]), "+", "%20")
	}
	return strings.Join(parts, "/")
}

// ---------- files ----------

// srNames finds files by their names. Walking through a big share takes a while, above all when its
// disks sleep, so the names stay in memory for as long as somebody is searching. What's known is shown at
// once, and again when the walk that brings it up to date has ended.
type srNames struct {
	h    *Hub
	mu   sync.Mutex
	list []srFile
	root string
	at   time.Time // when the walk began that list comes from
	used time.Time
	walk *srWalk
}

type srFile struct {
	rel, low string
	dir      bool
}

type srWalk struct {
	root string
	list []srFile // grows, under srNames.mu
	full bool     // there are more files than are kept
	done chan struct{}
}

func (n *srNames) find(ctx context.Context, a *srAsk, put func(srFound)) error {
	root := n.h.shelfRoot()
	n.mu.Lock()
	n.used = time.Now()
	if n.root != root {
		n.list, n.root, n.at = nil, root, time.Time{}
	}
	old, w := n.list, n.walk
	if w != nil && w.root != root {
		w = nil
	}
	if w == nil && time.Since(n.at) > srFresh {
		w = &srWalk{root: root, done: make(chan struct{})}
		n.walk = w
		go n.run(w)
	}
	n.mu.Unlock()

	m := srMatch{a: a, words: slices.Clone(a.words)}
	for i := range m.words {
		m.words[i].start = false // names run words together: MyInvoice2026.pdf
	}
	if old != nil {
		m.add(ctx, old)
		put(m.found(root))
	}
	if w == nil {
		return nil
	}
	if old != nil {
		select {
		case <-w.done:
		case <-ctx.Done():
			return nil // what was shown is good enough
		}
		m = srMatch{a: a, words: m.words}
	}
	seen, tick := 0, time.NewTicker(300*time.Millisecond)
	defer tick.Stop()
	for shown := -1; ; {
		ended := false
		select {
		case <-w.done:
			ended = true
		case <-tick.C:
		case <-ctx.Done():
			if f := m.found(root); f.all > 0 {
				f.note = "RaidPilot is still going through the files: search again in a moment for the rest."
				put(f)
				return nil
			}
			return errors.New("RaidPilot is still going through the files: search again in a moment")
		}
		n.mu.Lock()
		more := w.list[seen:]
		n.mu.Unlock()
		m.add(ctx, more)
		seen += len(more)
		if ended || m.all != shown {
			f := m.found(root)
			if ended && w.full {
				f.note = fmt.Sprintf("Only the first %d files were looked at.", srMostFiles)
			}
			if put(f); ended {
				return nil
			}
			shown = m.all
		}
	}
}

func (n *srNames) run(w *srWalk) {
	from := time.Now()
	defer func() {
		if e := recover(); e != nil {
			L.Errorf("search", "going through the files: %v", e)
		}
		n.mu.Lock()
		if n.walk == w {
			n.walk = nil
			if n.root == w.root {
				n.list, n.at = w.list, from
			}
		}
		n.mu.Unlock()
		close(w.done)
		time.AfterFunc(srKeep, n.drop)
	}()
	var some []srFile
	flush := func() {
		n.mu.Lock()
		w.list = append(w.list, some...)
		n.mu.Unlock()
		some = some[:0]
	}
	count := 0
	_ = filepath.WalkDir(w.root, func(p string, e fs.DirEntry, err error) error {
		if err != nil || p == w.root {
			return nil
		}
		if strings.HasPrefix(e.Name(), ".") {
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if count++; count > srMostFiles || time.Since(from) > 10*time.Minute {
			w.full = true
			return fs.SkipAll
		}
		rel := filepath.ToSlash(strings.TrimPrefix(p[len(w.root):], string(filepath.Separator)))
		f := srFile{rel: rel, low: foldText(rel), dir: e.IsDir()}
		if f.low == rel {
			f.low = rel // one text in memory instead of two
		}
		if some = append(some, f); len(some) == 2000 {
			flush()
		}
		return nil
	})
	flush()
}

func (n *srNames) drop() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if left := srKeep - time.Since(n.used); left > 0 && n.list != nil {
		time.AfterFunc(left+time.Second, n.drop)
		return
	}
	n.list, n.at = nil, time.Time{}
}

// srMatch collects the files that fit.
type srMatch struct {
	a     *srAsk
	words []findWord
	best  []srScored
	all   int
}

type srScored struct {
	srFile
	score int
}

func (m *srMatch) add(ctx context.Context, list []srFile) {
	if len(m.words) == 0 {
		return
	}
	for i := range list {
		if i%4096 == 0 && ctx.Err() != nil {
			return
		}
		f := &list[i]
		slash := strings.LastIndexByte(f.low, '/') + 1
		name, dir := f.low[slash:], f.low[:slash]
		score, own := 0, 0
		for j := range m.words {
			w := &m.words[j]
			at, to := w.at(name, 0)
			if at < 0 {
				if at, _ = w.at(dir, 0); at < 0 { // a folder it's in says so
					own = -1
					break
				}
				score++
				continue
			}
			own++
			score += 8
			if at == 0 {
				score += 3
			} else if before, _ := utf8.DecodeLastRuneInString(name[:at]); !wordRune(before) {
				score += 2
			}
			if to == len(name) {
				score += 2
			} else if after, _ := utf8.DecodeRuneInString(name[to:]); !wordRune(after) {
				score += 2
			}
		}
		if own <= 0 { // in its own name there has to be at least one
			continue
		}
		if f.dir {
			score += 2
		}
		m.all++
		m.best = append(m.best, srScored{*f, score})
		if len(m.best) > 40*srMany {
			m.sort()
			m.best = m.best[:10*srMany]
		}
	}
}

func (m *srMatch) sort() {
	slices.SortStableFunc(m.best, func(a, b srScored) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(strings.Count(a.rel, "/"), strings.Count(b.rel, "/")), cmp.Compare(len(a.rel), len(b.rel)), cmp.Compare(a.low, b.low))
	})
}

var rePicName = regexp.MustCompile(`(?i)\.(?:jpe?g|png|gif|webp|avif|heic|bmp|tiff?|mp4|mkv|mov|avi|webm|m4v)$`)

func (m *srMatch) found(root string) srFound {
	m.sort()
	f := srFound{all: m.all}
	for _, x := range m.best {
		if len(f.hits) == m.a.most {
			break
		}
		fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(x.rel)))
		if err != nil { // it went away since
			f.all--
			continue
		}
		dir, name := path.Split(x.rel)
		h := srHit{Sub: cmp.Or(strings.TrimSuffix(dir, "/"), "Shelf"), App: "shelf", Day: srDay(fi.ModTime())}
		h.Title = markBits(trimRunes(name, 240), m.words, false)
		if x.dir {
			h.Icon, h.Go = "folder", "/app/shelf/#/"+srEscape(x.rel)
		} else {
			h.Icon, h.Go = "doc", "/app/shelf/#/"+srEscape(strings.TrimSuffix(dir, "/"))+"?sel="+srEscape(name)
			h.Sub += " · " + bytesText(fi.Size())
			if rePicName.MatchString(name) {
				h.Pic = fmt.Sprintf("/app/shelf/api/thumb?p=%s&v=%d-%d", url.QueryEscape("/"+x.rel), fi.ModTime().UnixMilli(), fi.Size())
			}
		}
		f.hits = append(f.hits, h)
	}
	return f
}

// ---------- calendar and contacts ----------

// srCalendar keeps what the events, tasks and contacts say, so that only changed ones are read again.
type srCalendar struct {
	mu    sync.Mutex
	files map[string]*srEntry
	items []CalItem
	at    time.Time // when the calendar server gave items
}

type srEntry struct {
	mod  time.Time
	size int64
	seen time.Time

	kind             string // event, task, contact; empty: nothing to find
	name             string
	day, clock       string
	repeats, done    bool
	place, text      string
	phones, mails    []string
	company          string
	lowTitle, lowAll string
}

func (x *OneSearch) entries(ctx context.Context, contacts bool, each func(it CalItem, file string, e *srEntry)) error {
	c := x.h.calendars
	x.cal.mu.Lock()
	defer x.cal.mu.Unlock()
	now := time.Now()
	if now.Sub(x.cal.at) > srSame {
		items, err := c.items(ctx)
		if err != nil {
			return err
		}
		x.cal.items, x.cal.at = items, now
	}
	for _, it := range x.cal.items {
		if (it.Kind == "contacts") != contacts {
			continue
		}
		dir := filepath.Join(c.dir, "data", "collection-root", c.owner, it.ID)
		list, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range list {
			if strings.HasPrefix(f.Name(), ".") || f.IsDir() {
				continue
			}
			fi, err := f.Info()
			if err != nil {
				continue
			}
			p := filepath.Join(dir, f.Name())
			e := x.cal.files[p]
			if e == nil || !e.mod.Equal(fi.ModTime()) || e.size != fi.Size() {
				b, err := os.ReadFile(p)
				if err != nil {
					continue
				}
				e = readCalEntry(b)
				e.mod, e.size = fi.ModTime(), fi.Size()
				x.cal.files[p] = e
			}
			e.seen = now
			each(it, f.Name(), e)
		}
	}
	for k, e := range x.cal.files { // what's gone
		if now.Sub(e.seen) > time.Hour {
			delete(x.cal.files, k)
		}
	}
	return nil
}

// readCalEntry takes the words out of an event, a task or a contact.
func readCalEntry(b []byte) *srEntry {
	e := &srEntry{}
	_, lines := calLines(b)
	var more, digits []string
	depth, inside := 0, false
	for _, l := range lines {
		name, v := calProp(l)
		switch name {
		case "BEGIN":
			depth++
			kind := map[string]string{"VEVENT": "event", "VTODO": "task", "VCARD": "contact"}[strings.ToUpper(v)]
			inside = kind != "" && (e.kind == "" || e.kind == kind)
			if inside && e.kind == "" {
				e.kind = kind
			}
			continue
		case "END":
			depth--
			inside = inside && depth > 0 && strings.ToUpper(v) == "VALARM"
			continue
		}
		if !inside || v == "" {
			continue
		}
		switch name {
		case "SUMMARY", "FN":
			e.name = cmp.Or(e.name, calUnescape.Replace(v))
		case "DTSTART", "DUE":
			if e.kind == "task" && name != "DUE" || e.day != "" {
				continue
			}
			e.day, e.clock = calWhen(v)
		case "RRULE":
			e.repeats = true
		case "STATUS":
			e.done = strings.EqualFold(v, "COMPLETED")
		case "LOCATION":
			e.place = cmp.Or(e.place, calUnescape.Replace(v))
		case "DESCRIPTION", "NOTE":
			e.text = strings.TrimSpace(e.text + " " + trimRunes(calUnescape.Replace(v), 20_000))
		case "CATEGORIES", "NICKNAME", "TITLE", "ROLE", "BDAY":
			more = append(more, calUnescape.Replace(v))
		case "ORG":
			e.company = strings.Trim(strings.ReplaceAll(calUnescape.Replace(strings.ReplaceAll(v, `\;`, "\x00")), ";", " "), " ")
			e.company = strings.ReplaceAll(e.company, "\x00", ";")
		case "ADR":
			more = append(more, strings.Join(strings.Fields(strings.ReplaceAll(calUnescape.Replace(v), ";", " ")), " "))
		case "TEL":
			v = strings.TrimPrefix(v, "tel:")
			e.phones = append(e.phones, v)
			d := strings.Map(func(r rune) rune {
				if r < '0' || r > '9' {
					return -1
				}
				return r
			}, foldText(v))
			digits = append(digits, d)
			if len(d) > 9 { // +971 50 123 4567 is what 050 1234567 looks for
				digits = append(digits, "0"+d[len(d)-9:])
			}
		case "EMAIL":
			e.mails = append(e.mails, v)
		case "X-ADDRESSBOOKSERVER-KIND", "KIND":
			if strings.EqualFold(v, "group") {
				return &srEntry{}
			}
		}
	}
	if e.kind == "contact" {
		more = append(more, e.company)
	}
	e.lowTitle = foldText(e.name)
	e.lowAll = foldText(strings.Join(slices.Concat([]string{e.place, e.text}, more, e.phones, digits, e.mails), " "))
	return e
}

// calWhen turns 20261224T130000Z into a day and a time here.
func calWhen(v string) (day, clock string) {
	if t, err := time.Parse("20060102T150405Z", v); err == nil {
		t = t.Local()
		return t.Format(time.DateOnly), t.Format("15:04")
	}
	if t, err := time.Parse("20060102T150405", v); err == nil {
		return t.Format(time.DateOnly), t.Format("15:04")
	}
	if t, err := time.Parse("20060102", v); err == nil {
		return t.Format(time.DateOnly), ""
	}
	return "", ""
}

func (x *OneSearch) calendar(ctx context.Context, a *srAsk, put func(srFound)) error {
	var things []srThing
	now := time.Now()
	err := x.entries(ctx, false, func(it CalItem, _ string, e *srEntry) {
		if e.kind != "event" && e.kind != "task" {
			return
		}
		t := srThing{title: e.lowTitle, rest: e.lowAll}
		if d, err := time.ParseInLocation(time.DateOnly, e.day, time.Local); err == nil {
			t.at = now.Add(-time.Duration(math.Abs(float64(d.Sub(now))))) // the nearest first
			if d.After(now.AddDate(0, 0, -1)) || e.repeats {
				t.plus = 1
			}
		}
		t.show = func() srHit {
			h := srHit{Title: srTitle(e.name), Day: e.day, Go: "#/calendars", Icon: "calendars", long: strings.TrimSpace(e.place + " " + e.text)}
			sub := []string{it.Name}
			switch {
			case e.kind == "task":
				h.Go += "/tasks"
				sub = append(sub, map[bool]string{true: "Task, done", false: "Task"}[e.done])
			case e.day != "":
				h.Go += "/" + e.day
			}
			if e.clock != "" {
				sub = append(sub, e.clock)
			}
			if e.repeats {
				sub = append(sub, "Repeats")
			}
			h.Sub = strings.Join(sub, " · ")
			return h
		}
		things = append(things, t)
	})
	if err != nil {
		return err
	}
	put(a.pick(ctx, things))
	return nil
}

var reAskedPhone = regexp.MustCompile(`^\+?[\d\s()./-]{5,30}$`)

func (x *OneSearch) contacts(ctx context.Context, a *srAsk, put func(srFound)) error {
	if q := foldText(a.q); reAskedPhone.MatchString(q) { // a phone number, however it's written
		b := *a
		d := strings.Map(func(r rune) rune {
			if r < '0' || r > '9' {
				return -1
			}
			return r
		}, q)
		b.words = findWords(strings.TrimPrefix(d, "00"))
		a = &b
	}
	var things []srThing
	err := x.entries(ctx, true, func(it CalItem, file string, e *srEntry) {
		if e.kind != "contact" {
			return
		}
		things = append(things, srThing{title: e.lowTitle, rest: e.lowAll, show: func() srHit {
			var sub []string
			for _, l := range [][]string{{e.company}, e.phones[:min(1, len(e.phones))], e.mails[:min(1, len(e.mails))]} {
				if len(l) > 0 && l[0] != "" && l[0] != e.name {
					sub = append(sub, l[0])
				}
			}
			h := srHit{Title: srTitle(e.name), Sub: strings.Join(sub, " · "), Go: "#/calendars/contacts/" + srEscape(it.ID+"/"+file), Icon: "users", long: e.text}
			if len(e.phones) > 0 {
				h.Copy = e.phones[0]
			}
			return h
		}})
	})
	if err != nil {
		return err
	}
	slices.SortStableFunc(things, func(a, b srThing) int { return cmp.Compare(a.title, b.title) })
	put(a.pick(ctx, things))
	return nil
}

// ---------- asking ----------

// ask asks every part at once. put gets what one of them has found, which replaces what it had before.
func (x *OneSearch) ask(ctx context.Context, parts []srPart, a *srAsk, put func(p srPart, f srFound, err error)) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, p := range parts {
		wg.Go(func() {
			say := func(f srFound, err error) {
				mu.Lock()
				defer mu.Unlock()
				if ctx.Err() == nil || err != nil || len(f.hits) > 0 {
					put(p, f, err)
				}
			}
			defer func() {
				if e := recover(); e != nil {
					L.Errorf("search", "%s: %v", p.name, e)
					say(srFound{}, errors.New("this couldn't be searched: see Logs"))
				}
			}()
			err := p.find(ctx, a, func(f srFound) { say(f, nil) })
			switch {
			case errors.Is(err, context.Canceled):
			case errors.Is(err, context.DeadlineExceeded):
				say(srFound{}, errors.New("this took too long"))
			case err != nil:
				say(srFound{}, err)
			}
		})
	}
	wg.Wait()
}

func newAsk(q string, most int, s *Session) *srAsk {
	q = strings.TrimSpace(strings.ToValidUTF8(q, ""))
	if utf8.RuneCountInString(q) > 200 {
		q = string([]rune(q)[:200])
	}
	return &srAsk{q: q, words: findWords(q), most: most, s: s}
}

func (x *OneSearch) routes(mux *http.ServeMux) {
	// One line of JSON for every part, as soon as it has something.
	mux.HandleFunc("GET /api/search", x.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if s.App {
			jsonErr(w, http.StatusForbidden, errAppSearch)
			return
		}
		parts, most := x.parts(), srFew
		if one := r.URL.Query().Get("part"); one != "" {
			parts, most = slices.DeleteFunc(parts, func(p srPart) bool { return p.id != one }), srMany
		}
		a := newAsk(r.URL.Query().Get("q"), most, s)
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no") // nginx would keep the lines until the last one
		out, fl := json.NewEncoder(w), http.NewResponseController(w)
		names := []map[string]string{}
		for _, p := range parts {
			names = append(names, map[string]string{"id": p.id, "name": p.name})
		}
		_ = out.Encode(map[string]any{"parts": names})
		_ = fl.Flush()
		if len(a.words) > 0 {
			ctx, cancel := context.WithTimeout(r.Context(), srTime)
			defer cancel()
			x.ask(ctx, parts, a, func(p srPart, f srFound, err error) {
				line := map[string]any{"id": p.id, "hits": append([]srHit{}, f.hits...), "all": f.all}
				if f.near {
					line["near"] = true
				}
				if f.note != "" {
					line["note"] = f.note
				}
				if err != nil {
					line["error"] = err.Error()
				}
				_ = out.Encode(line)
				_ = fl.Flush()
			})
		}
		_ = out.Encode(map[string]any{"done": true})
	}))
}

// ---------- the phone app and the assistant ----------

// searchFirst puts the search into the menu of the phone app, whose own drawer has no box for it: it opens
// what it doesn't know as a page of RaidPilot's, #/search.
func searchFirst(r *http.Request, menu []MenuItem) []MenuItem {
	if !strings.Contains(r.UserAgent(), " S71HubApp/") {
		return menu
	}
	return append([]MenuItem{{ID: "search", Name: "Search"}}, menu...)
}

// aiFind answers "where is …" in the assistant's chat, with names and places only: what a file or a note
// says stays out of the model.
func aiFind(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	ask := newAsk(a.str("words"), 4, nil)
	if len(ask.words) == 0 {
		return "", errors.New("say which words to look for")
	}
	ctx, cancel := context.WithTimeout(ctx, srTime)
	defer cancel()
	parts := h.search.parts()
	got := map[string]srFound{}
	h.search.ask(ctx, parts, ask, func(p srPart, f srFound, err error) {
		if err == nil {
			got[p.id] = f
		}
	})
	var b strings.Builder
	for _, near := range []bool{false, true} {
		for _, p := range parts {
			f := got[p.id]
			if f.near != near || len(f.hits) == 0 {
				continue
			}
			fmt.Fprintf(&b, "**%s** (%d)\n", p.name, f.all)
			for _, x := range f.hits {
				where := strings.Join(slices.DeleteFunc([]string{x.Sub, x.Day}, func(s string) bool { return s == "" }), ", ")
				if where != "" {
					where = ": " + where
				}
				fmt.Fprintf(&b, "- %s%s\n", strings.NewReplacer("*", "", "`", "").Replace(x.Title.Text), where)
			}
		}
		if b.Len() > 0 {
			break // what's only close is worth saying when there's nothing else
		}
	}
	if b.Len() == 0 {
		return fmt.Sprintf("Nothing has “%s”.", ask.q), nil
	}
	return b.String() + "Search in the menu (Ctrl+K) opens them.", nil
}
