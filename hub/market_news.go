package main

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Public feeds only. Requests contain no session data or user-selected URL.
type marketItem struct {
	Title string
	URL   string
	Date  time.Time
}
type marketFeed struct {
	endpoint    string
	mu          sync.Mutex
	last, retry time.Time
	items       []marketItem
	failed      bool
}

var marketFeeds = map[string]*marketFeed{
	"coindesk": {endpoint: "https://www.coindesk.com/arc/outboundfeeds/rss/"},
	"decrypt":  {endpoint: "https://decrypt.co/feed"},
}
var marketClient = &http.Client{Timeout: 7 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func marketParse(r io.Reader, host string, now time.Time) ([]marketItem, error) {
	const limit = 512 << 10
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	bad := errors.New("feed unavailable")
	if err != nil || len(data) > limit {
		return nil, bad
	}
	var rss struct {
		Items []struct {
			Title string `xml:"title"`
			Link  string `xml:"link"`
			Date  string `xml:"pubDate"`
		} `xml:"channel>item"`
	}
	if xml.Unmarshal(data, &rss) != nil {
		return nil, bad
	}
	var result []marketItem
	for _, x := range rss.Items {
		u, e := url.Parse(strings.TrimSpace(x.Link))
		if e != nil || u.Scheme != "https" || u.Host != host || u.User != nil || len(u.Path) < 2 || len(u.Path) > 1024 || strings.ContainsAny(u.Path, "\\\r\n") {
			continue
		}
		u.RawQuery = ""
		u.ForceQuery = false
		u.Fragment = ""
		title := strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if unicode.Is(unicode.Cf, r) {
				return -1
			}
			return r
		}, x.Title)), " ")
		t, e := time.Parse(time.RFC1123Z, x.Date)
		if e != nil {
			t, e = time.Parse(time.RFC1123, x.Date)
		}
		if e != nil || t.After(now.Add(5*time.Minute)) || now.Sub(t) > 7*24*time.Hour || title == "" || len(title) > 700 {
			continue
		}
		result = append(result, marketItem{title, u.String(), t.UTC()})
		if len(result) >= 50 {
			break
		}
	}
	if len(result) == 0 {
		return nil, bad
	}
	return result, nil
}
func (f *marketFeed) read(c *http.Client, now time.Time) ([]marketItem, time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !now.Before(f.retry) {
		f.retry = now.Add(5 * time.Minute)
		f.failed = true
		res, err := c.Get(f.endpoint)
		if err == nil {
			defer res.Body.Close()
			if res.StatusCode == 200 {
				u, _ := url.Parse(f.endpoint)
				if items, err := marketParse(res.Body, u.Host, now); err == nil {
					f.items = items
					f.last = now
					f.failed = false
					f.retry = now.Add(15 * time.Minute)
				}
			}
		}
	}
	if now.Sub(f.last) > 24*time.Hour {
		return nil, time.Time{}, true
	}
	return f.items, f.last, f.failed
}
func marketNews(w http.ResponseWriter, r *http.Request, _ *Session) {
	f := marketFeeds[r.PathValue("feed")]
	if f == nil {
		http.NotFound(w, r)
		return
	}
	items, at, stale := f.read(marketClient, time.Now())
	w.Header().Set("Cache-Control", "private, no-store")
	if len(items) == 0 {
		http.Error(w, "Feed unavailable", 503)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "at": at, "stale": stale})
}
