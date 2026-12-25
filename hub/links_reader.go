package main

// The reader of Reader & Links: RSS 2.0, RSS 1.0 and Atom feeds, fetched by the hub every hour
// (an answer of "not changed" costs nothing), with read, unread and starred items. Feed text
// is kept as plain text only: the page never shows a feed's HTML.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type rssFeed struct {
	URL     string    `json:"url"`
	Title   string    `json:"title"`
	Site    string    `json:"site,omitempty"`
	Added   time.Time `json:"added"`
	Fetched time.Time `json:"fetched,omitzero"` // last good answer
	Checked time.Time `json:"checked,omitzero"` // last try
	Error   string    `json:"error,omitempty"`
	ETag    string    `json:"etag,omitempty"`
	LastMod string    `json:"lastMod,omitempty"`
}

type rssItem struct {
	ID      string    `json:"id"`
	Feed    string    `json:"feed"` // the feed's address
	Title   string    `json:"title"`
	Link    string    `json:"link,omitempty"`
	Summary string    `json:"summary,omitempty"` // plain text
	Author  string    `json:"author,omitempty"`
	Date    time.Time `json:"date"`
	Got     time.Time `json:"got"`
	Read    bool      `json:"read,omitempty"`
	Star    bool      `json:"star,omitempty"`
}

const (
	rdrMaxFeeds    = 500
	rdrKeepPerFeed = 300
	rdrMaxBody     = 8 << 20
	rdrEvery       = time.Hour
)

// ---------- reading a feed ----------

type rdrLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type rdrRSSItem struct {
	Title   string    `xml:"title"`
	Links   []rdrLink `xml:"link"`
	GUID    string    `xml:"guid"`
	About   string    `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# about,attr"`
	PubDate string    `xml:"pubDate"`
	DCDate  string    `xml:"http://purl.org/dc/elements/1.1/ date"`
	Desc    string    `xml:"description"`
	Content string    `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
	Author  string    `xml:"author"`
	Creator string    `xml:"http://purl.org/dc/elements/1.1/ creator"`
}

type rdrEntry struct {
	Title     string    `xml:"title"`
	ID        string    `xml:"id"`
	Updated   string    `xml:"updated"`
	Published string    `xml:"published"`
	Summary   string    `xml:"summary"`
	Content   string    `xml:"content"`
	Links     []rdrLink `xml:"link"`
	Author    struct {
		Name string `xml:"name"`
	} `xml:"author"`
}

type rdrDoc struct {
	XMLName xml.Name
	Channel struct {
		Title string       `xml:"title"`
		Links []rdrLink    `xml:"link"`
		Items []rdrRSSItem `xml:"item"`
	} `xml:"channel"`
	Items   []rdrRSSItem `xml:"item"` // RSS 1.0 keeps its items beside the channel
	Title   string       `xml:"title"`
	Links   []rdrLink    `xml:"link"`
	Entries []rdrEntry   `xml:"entry"`
}

type parsedFeed struct {
	Title, Site string
	Items       []rssItem
}

// latin1 reads ISO-8859-1 (and, near enough, Windows-1252) as UTF-8.
func latin1(r io.Reader) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		br := bufio.NewReader(r)
		bw := bufio.NewWriter(pw)
		for {
			b, err := br.ReadByte()
			if err != nil {
				_ = bw.Flush()
				pw.CloseWithError(err)
				return
			}
			_, _ = bw.WriteRune(rune(b))
		}
	}()
	return pr
}

// absURL resolves a link from a feed against base and keeps only web addresses.
func absURL(base *url.URL, s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func pickLink(ls []rdrLink, atom bool) string {
	for _, l := range ls {
		if atom && l.Href != "" && (l.Rel == "" || l.Rel == "alternate") {
			return l.Href
		}
		if !atom && l.Href == "" && strings.TrimSpace(l.Text) != "" {
			return strings.TrimSpace(l.Text)
		}
	}
	return ""
}

func rdrDate(ss ...string) time.Time {
	for _, s := range ss {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if t := parseFeedDate(s); !t.IsZero() {
			return t
		}
		for _, f := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "Mon, 2 Jan 2006 15:04:05 GMT", "Mon, 2 Jan 06 15:04:05 -0700", "Mon, 02 Jan 2006 15:04:05 Z"} {
			if t, err := time.Parse(f, s); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

func itemID(feed, key string) string {
	s := sha256.Sum256([]byte(feed + "\x00" + key))
	return hex.EncodeToString(s[:10])
}

// parseReaderFeed reads an RSS or Atom document; feedURL resolves relative links.
func parseReaderFeed(r io.Reader, feedURL string) (*parsedFeed, error) {
	dec := xml.NewDecoder(io.LimitReader(r, rdrMaxBody))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = func(cs string, in io.Reader) (io.Reader, error) {
		switch strings.ToLower(cs) {
		case "utf-8", "utf8", "us-ascii", "ascii", "":
			return in, nil
		case "iso-8859-1", "latin1", "latin-1", "windows-1252", "cp1252", "iso-8859-15":
			return latin1(in), nil
		}
		return nil, fmt.Errorf("the feed's text encoding (%s) isn't supported", cs)
	}
	var d rdrDoc
	if err := dec.Decode(&d); err != nil {
		return nil, errors.New("this isn't an RSS or Atom feed (it can't be read)")
	}
	base, _ := url.Parse(feedURL)
	f := &parsedFeed{}
	now := time.Now()
	add := func(key, title, link, sum, author string, date time.Time) {
		link = absURL(base, link)
		title = plainText(title, 300)
		sum = plainText(sum, 600)
		if key = strings.TrimSpace(key); key == "" {
			key = link
		}
		if key == "" {
			key = title + "\x00" + date.String()
		}
		if title == "" && link == "" && sum == "" {
			return
		}
		if title == "" {
			title = plainText(sum, 90)
		}
		if date.IsZero() || date.After(now.Add(48*time.Hour)) {
			date = now
		}
		f.Items = append(f.Items, rssItem{ID: itemID(feedURL, key), Feed: feedURL, Title: title, Link: link, Summary: sum, Author: plainText(author, 120), Date: date})
	}
	switch d.XMLName.Local {
	case "feed":
		f.Title, f.Site = plainText(d.Title, 200), absURL(base, pickLink(d.Links, true))
		for _, e := range d.Entries {
			sum := e.Summary
			if strings.TrimSpace(sum) == "" {
				sum = e.Content
			}
			add(e.ID, e.Title, pickLink(e.Links, true), sum, e.Author.Name, rdrDate(e.Published, e.Updated))
		}
	case "rss", "RDF":
		c := d.Channel
		f.Title, f.Site = plainText(c.Title, 200), absURL(base, pickLink(c.Links, false))
		items := c.Items
		if d.XMLName.Local == "RDF" {
			items = append(items, d.Items...)
		}
		for _, it := range items {
			sum := it.Desc
			if strings.TrimSpace(sum) == "" {
				sum = it.Content
			}
			link := pickLink(it.Links, false)
			if link == "" && strings.HasPrefix(strings.TrimSpace(it.GUID), "http") {
				link = it.GUID
			}
			add(orText(it.GUID, it.About), it.Title, link, sum, orText(it.Author, it.Creator), rdrDate(it.PubDate, it.DCDate))
		}
	default:
		return nil, errors.New("this isn't an RSS or Atom feed")
	}
	if f.Title == "" && len(f.Items) == 0 {
		return nil, errors.New("this isn't an RSS or Atom feed (it's empty)")
	}
	if f.Title == "" {
		f.Title = feedURL
	}
	if !utf8.ValidString(f.Title) {
		f.Title = strings.ToValidUTF8(f.Title, "")
	}
	return f, nil
}

func orText(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

var readerClient = &http.Client{Timeout: 20 * time.Second}

// fetchReaderFeed asks for a feed, saying what it already has; nil, nil: not changed.
func fetchReaderFeed(ctx context.Context, u, etag, lastMod string) (*parsedFeed, string, string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, "", "", err
	}
	req.Header.Set("User-Agent", "S71Hub-Reader/1.0")
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml;q=0.9, text/xml;q=0.9, */*;q=0.5")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastMod != "" {
		req.Header.Set("If-Modified-Since", lastMod)
	}
	resp, err := readerClient.Do(req)
	if err != nil {
		return nil, "", "", errors.New("can't reach the feed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return nil, etag, lastMod, nil
	}
	if resp.StatusCode != 200 {
		return nil, "", "", fmt.Errorf("the feed answered HTTP %d", resp.StatusCode)
	}
	f, err := parseReaderFeed(resp.Body, u)
	if err != nil {
		return nil, "", "", err
	}
	return f, resp.Header.Get("ETag"), resp.Header.Get("Last-Modified"), nil
}

// ---------- keeping feeds ----------

func (l *Links) feed(u string) *rssFeed {
	for _, f := range l.d.Feeds {
		if f.URL == u {
			return f
		}
	}
	return nil
}

// merge adds a fetch's new items and trims the feed to its newest items (starred ones stay).
func (l *Links) merge(u string, pf *parsedFeed) {
	f := l.feed(u)
	if f == nil {
		return
	}
	if pf.Title != "" {
		f.Title = pf.Title
	}
	if pf.Site != "" {
		f.Site = pf.Site
	}
	have := map[string]*rssItem{}
	for _, it := range l.d.Items {
		if it.Feed == u {
			have[it.ID] = it
		}
	}
	now := time.Now()
	for _, it := range pf.Items {
		if x := have[it.ID]; x != nil {
			x.Title, x.Link, x.Summary, x.Author = it.Title, it.Link, it.Summary, it.Author
			continue
		}
		it.Got = now
		n := it
		l.d.Items = append(l.d.Items, &n)
		have[it.ID] = &n
	}
	// newest first, keep rdrKeepPerFeed of this feed
	slices.SortStableFunc(l.d.Items, func(a, b *rssItem) int { return b.Date.Compare(a.Date) })
	kept, n := l.d.Items[:0], 0
	for _, it := range l.d.Items {
		if it.Feed == u {
			n++
			if n > rdrKeepPerFeed && !it.Star {
				continue
			}
		}
		kept = append(kept, it)
	}
	clear(l.d.Items[len(kept):])
	l.d.Items = kept
}

var refreshing sync.Map // feed address -> true while it's being fetched

// refresh fetches one feed and keeps what's new.
func (l *Links) refresh(ctx context.Context, u string) error {
	if _, busy := refreshing.LoadOrStore(u, true); busy {
		return nil
	}
	defer refreshing.Delete(u)
	l.mu.Lock()
	f := l.feed(u)
	if f == nil {
		l.mu.Unlock()
		return errors.New("not subscribed")
	}
	etag, lm := f.ETag, f.LastMod
	l.mu.Unlock()
	pf, etag, lm, err := fetchReaderFeed(ctx, u, etag, lm)
	l.mu.Lock()
	defer l.mu.Unlock()
	if f = l.feed(u); f == nil {
		return nil
	}
	f.Checked = time.Now()
	if err != nil {
		f.Error = err.Error()
	} else {
		f.Error, f.ETag, f.LastMod, f.Fetched = "", etag, lm, time.Now()
		if pf != nil {
			l.merge(u, pf)
		}
	}
	if serr := l.saveLocked(); serr != nil {
		L.Warnf("links", "saving: %v", serr)
	}
	return err
}

// refreshDue fetches the feeds not checked for an hour, four at a time.
func (l *Links) refreshDue(ctx context.Context, all bool) {
	l.mu.Lock()
	var due []string
	for _, f := range l.d.Feeds {
		if all || time.Since(f.Checked) >= rdrEvery {
			due = append(due, f.URL)
		}
	}
	l.mu.Unlock()
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, u := range due {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			_ = l.refresh(ctx, u)
		}()
	}
	wg.Wait()
}

// Run fetches the feeds on schedule while Reader & Links is on.
func (l *Links) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		if l.Enabled() && (l.h.panic == nil || !l.h.panic.Locked()) {
			l.refreshDue(ctx, false)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (l *Links) subscribe(ctx context.Context, raw string, fetch bool) (*rssFeed, error) {
	u, err := checkTarget(raw)
	if err != nil {
		return nil, errors.New("enter the feed's address (http:// or https://)")
	}
	var pf *parsedFeed
	var etag, lm string
	if fetch {
		if pf, etag, lm, err = fetchReaderFeed(ctx, u, "", ""); err != nil {
			return nil, err
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if f := l.feed(u); f != nil {
		return f, nil
	}
	if len(l.d.Feeds) >= rdrMaxFeeds {
		return nil, fmt.Errorf("you follow %d feeds, the most there can be", rdrMaxFeeds)
	}
	f := &rssFeed{URL: u, Title: u, Added: time.Now()}
	l.d.Feeds = append(l.d.Feeds, f)
	if pf != nil {
		f.Checked, f.Fetched, f.ETag, f.LastMod = time.Now(), time.Now(), etag, lm
		l.merge(u, pf)
	}
	return f, l.saveLocked()
}

// ---------- OPML ----------

func (l *Links) writeOPML(w io.Writer) {
	d := opmlDoc{Version: "2.0"}
	d.Head.Title = "RaidPilot reader"
	l.mu.Lock()
	for _, f := range l.d.Feeds {
		d.Body.Outlines = append(d.Body.Outlines, opmlOutline{Text: f.Title, Title: f.Title, Type: "rss", XMLURL: f.URL})
	}
	l.mu.Unlock()
	b, _ := xml.MarshalIndent(d, "", "  ")
	_, _ = io.WriteString(w, xml.Header)
	_, _ = w.Write(b)
}

// ---------- the API ----------

func (l *Links) readerRoutes(mux *http.ServeMux, api func(func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/reader", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		q := r.URL.Query()
		feed, show := q.Get("feed"), q.Get("show")
		off, _ := strconv.Atoi(q.Get("offset"))
		l.mu.Lock()
		unread := map[string]int{}
		titles := map[string]string{}
		for _, f := range l.d.Feeds {
			titles[f.URL] = f.Title
		}
		items := []rssItem{}
		total, unreadAll, starred := 0, 0, 0
		for _, it := range l.d.Items {
			if !it.Read {
				unread[it.Feed]++
				unreadAll++
			}
			if it.Star {
				starred++
			}
			if feed != "" && it.Feed != feed || show == "unread" && it.Read || show == "starred" && !it.Star {
				continue
			}
			if total >= off && len(items) < 100 {
				items = append(items, *it)
			}
			total++
		}
		feeds := []map[string]any{}
		for _, f := range l.d.Feeds {
			feeds = append(feeds, map[string]any{"url": f.URL, "title": f.Title, "site": f.Site, "unread": unread[f.URL], "error": f.Error, "fetched": f.Fetched, "checked": f.Checked})
		}
		l.mu.Unlock()
		slices.SortStableFunc(feeds, func(a, b map[string]any) int {
			return strings.Compare(strings.ToLower(a["title"].(string)), strings.ToLower(b["title"].(string)))
		})
		out := make([]map[string]any, 0, len(items))
		for _, it := range items {
			out = append(out, map[string]any{"id": it.ID, "feed": it.Feed, "feedTitle": titles[it.Feed], "title": it.Title, "link": it.Link, "summary": it.Summary, "author": it.Author, "date": it.Date, "read": it.Read, "star": it.Star})
		}
		writeJSON(w, 200, map[string]any{"feeds": feeds, "items": out, "total": total, "unread": unreadAll, "starred": starred})
	}))
	mux.HandleFunc("POST /api/reader/feeds", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ URL string }
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		f, err := l.subscribe(r.Context(), in.URL, true)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		L.Infof("links", "%s subscribed to %s", who(s), f.URL)
		writeJSON(w, 200, map[string]any{"ok": true, "title": f.Title, "url": f.URL})
	}))
	mux.HandleFunc("DELETE /api/reader/feeds", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		u := r.URL.Query().Get("url")
		l.mu.Lock()
		defer l.mu.Unlock()
		l.d.Feeds = slices.DeleteFunc(l.d.Feeds, func(f *rssFeed) bool { return f.URL == u })
		l.d.Items = slices.DeleteFunc(l.d.Items, func(it *rssItem) bool { return it.Feed == u })
		if err := l.saveLocked(); err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/reader/refresh", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct{ URL string }
		_ = readJSON(r, &in)
		if in.URL == "" {
			ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
			defer cancel()
			l.refreshDue(ctx, true)
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		if err := l.refresh(r.Context(), in.URL); err != nil {
			jsonErr(w, 502, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/reader/items/{id}", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct {
			Read *bool `json:"read"`
			Star *bool `json:"star"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		i := slices.IndexFunc(l.d.Items, func(it *rssItem) bool { return it.ID == r.PathValue("id") })
		if i < 0 {
			jsonErr(w, 404, errors.New("no such item"))
			return
		}
		if in.Read != nil {
			l.d.Items[i].Read = *in.Read
		}
		if in.Star != nil {
			l.d.Items[i].Star = *in.Star
		}
		l.saveSoon()
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/reader/read-all", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct{ Feed string }
		_ = readJSON(r, &in)
		l.mu.Lock()
		defer l.mu.Unlock()
		n := 0
		for _, it := range l.d.Items {
			if !it.Read && (in.Feed == "" || it.Feed == in.Feed) {
				it.Read = true
				n++
			}
		}
		if err := l.saveLocked(); err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]int{"marked": n})
	}))
	mux.HandleFunc("POST /api/reader/import.opml", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		urls, err := parseOPML(r.Body)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		n := 0
		for _, u := range urls {
			if _, err := l.subscribe(r.Context(), u, false); err == nil {
				n++
			}
		}
		L.Infof("links", "%s imported %d feeds from OPML", who(s), n)
		go l.refreshDue(context.Background(), false)
		writeJSON(w, 200, map[string]int{"feeds": n})
	}))
	mux.HandleFunc("GET /api/reader/export.opml", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		w.Header().Set("Content-Type", "text/x-opml; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="feeds.opml"`)
		l.writeOPML(w)
	}))
}
