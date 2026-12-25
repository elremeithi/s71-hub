package main

// Podcast feeds for the web player: fetched by the hub (so http feeds and feeds on your own
// network work), read into episodes, and kept for a while in /config/podcasts/feeds.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type podEpisode struct {
	Title    string    `json:"title"`
	GUID     string    `json:"guid,omitempty"`
	URL      string    `json:"url"` // the enclosure: the episode's id in the sync APIs
	Type     string    `json:"type,omitempty"`
	Date     time.Time `json:"date"`
	Duration int       `json:"duration,omitempty"` // seconds
	Summary  string    `json:"summary,omitempty"`
	Image    string    `json:"image,omitempty"`
	Link     string    `json:"link,omitempty"`
}

type podFeed struct {
	URL      string       `json:"url"`
	Title    string       `json:"title"`
	Author   string       `json:"author,omitempty"`
	Image    string       `json:"image,omitempty"`
	Summary  string       `json:"summary,omitempty"`
	Link     string       `json:"link,omitempty"`
	Episodes []podEpisode `json:"episodes"`
	Fetched  time.Time    `json:"fetched"`
	Error    string       `json:"error,omitempty"`
}

type feedCache struct {
	dir string
	mu  sync.Mutex
	m   map[string]*podFeed
	inf map[string]*sync.Mutex
	web *http.Client
}

func newFeedCache(dir string) *feedCache {
	return &feedCache{dir: dir, m: map[string]*podFeed{}, inf: map[string]*sync.Mutex{}, web: &http.Client{Timeout: 30 * time.Second}}
}

func feedFile(dir, url string) string {
	s := sha256.Sum256([]byte(url))
	return filepath.Join(dir, hex.EncodeToString(s[:12])+".json")
}

// get returns the feed, fetching it when older than maxAge (a stale copy if fetching fails).
func (c *feedCache) get(url string, maxAge time.Duration) *podFeed {
	c.mu.Lock()
	f := c.m[url]
	if f == nil {
		if b, err := os.ReadFile(feedFile(c.dir, url)); err == nil {
			var x podFeed
			if json.Unmarshal(b, &x) == nil {
				f = &x
				c.m[url] = f
			}
		}
	}
	lk := c.inf[url]
	if lk == nil {
		lk = &sync.Mutex{}
		c.inf[url] = lk
	}
	c.mu.Unlock()
	if f != nil && time.Since(f.Fetched) < maxAge {
		return f
	}
	lk.Lock()
	defer lk.Unlock()
	c.mu.Lock()
	if g := c.m[url]; g != nil && time.Since(g.Fetched) < maxAge {
		c.mu.Unlock()
		return g
	}
	c.mu.Unlock()
	nf, err := fetchFeed(c.web, url)
	if err != nil {
		if f != nil {
			cp := *f
			cp.Error = err.Error()
			return &cp
		}
		return &podFeed{URL: url, Title: url, Episodes: []podEpisode{}, Error: err.Error()}
	}
	c.mu.Lock()
	c.m[url] = nf
	c.mu.Unlock()
	if os.MkdirAll(c.dir, 0o700) == nil {
		if b, err := json.Marshal(nf); err == nil {
			_ = os.WriteFile(feedFile(c.dir, url), b, 0o600)
		}
	}
	return nf
}

// cached: only what is already here, without fetching.
func (c *feedCache) cached(url string) *podFeed {
	c.mu.Lock()
	f := c.m[url]
	c.mu.Unlock()
	if f != nil {
		return f
	}
	if b, err := os.ReadFile(feedFile(c.dir, url)); err == nil {
		var x podFeed
		if json.Unmarshal(b, &x) == nil {
			return &x
		}
	}
	return nil
}

func fetchFeed(web *http.Client, url string) (*podFeed, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "S71Hub-Podcasts/1.0")
	req.Header.Set("Accept", "application/rss+xml, application/xml, text/xml, */*")
	resp, err := web.Do(req)
	if err != nil {
		return nil, fmt.Errorf("can't reach the feed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("the feed answered HTTP %d", resp.StatusCode)
	}
	f, err := parseFeed(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	f.URL = url
	f.Fetched = time.Now()
	return f, nil
}

// RSS 2.0 with the iTunes tags (what podcasts use); Atom feeds with enclosures too.
type rssDoc struct {
	XMLName xml.Name
	Channel struct {
		Title  string `xml:"title"`
		Link   string `xml:"link"`
		Desc   string `xml:"description"`
		Author string `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd author"`
		IImage struct {
			Href string `xml:"href,attr"`
		} `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd image"`
		Image struct {
			URL string `xml:"url"`
		} `xml:"image"`
		Items []struct {
			Title   string `xml:"title"`
			GUID    string `xml:"guid"`
			Link    string `xml:"link"`
			PubDate string `xml:"pubDate"`
			Desc    string `xml:"description"`
			Summary string `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd summary"`
			Dur     string `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd duration"`
			IImage  struct {
				Href string `xml:"href,attr"`
			} `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd image"`
			Enc struct {
				URL  string `xml:"url,attr"`
				Type string `xml:"type,attr"`
			} `xml:"enclosure"`
		} `xml:"item"`
	} `xml:"channel"`
	// Atom
	Title   string `xml:"title"`
	Entries []struct {
		Title   string `xml:"title"`
		ID      string `xml:"id"`
		Updated string `xml:"updated"`
		Summary string `xml:"summary"`
		Links   []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
			Type string `xml:"type,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

func plainText(s string, max int) string {
	s = html.UnescapeString(tagRe.ReplaceAllString(s, " "))
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		s = s[:max]
		if i := strings.LastIndex(s, " "); i > max/2 {
			s = s[:i]
		}
		s += "…"
	}
	return s
}

func parseDuration(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	parts := strings.Split(s, ":")
	n := 0
	for _, p := range parts {
		v, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return 0
		}
		n = n*60 + int(v)
	}
	return n
}

func parseFeedDate(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, f := range []string{time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "2 Jan 2006 15:04:05 -0700", time.RFC3339, "Mon, 02 Jan 2006 15:04 -0700", "2006-01-02"} {
		if t, err := time.Parse(f, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func parseFeed(r io.Reader) (*podFeed, error) {
	dec := xml.NewDecoder(r)
	dec.Strict = false
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	var d rssDoc
	if err := dec.Decode(&d); err != nil {
		return nil, errors.New("this isn't a podcast feed (RSS)")
	}
	f := &podFeed{Episodes: []podEpisode{}}
	if d.XMLName.Local == "feed" {
		f.Title = strings.TrimSpace(d.Title)
		for _, e := range d.Entries {
			ep := podEpisode{Title: strings.TrimSpace(e.Title), GUID: e.ID, Date: parseFeedDate(e.Updated), Summary: plainText(e.Summary, 400)}
			for _, l := range e.Links {
				if l.Rel == "enclosure" {
					ep.URL, ep.Type = l.Href, l.Type
				} else if ep.Link == "" {
					ep.Link = l.Href
				}
			}
			if ep.URL != "" {
				f.Episodes = append(f.Episodes, ep)
			}
		}
	} else {
		c := d.Channel
		f.Title, f.Link, f.Author = strings.TrimSpace(c.Title), strings.TrimSpace(c.Link), strings.TrimSpace(c.Author)
		f.Summary = plainText(c.Desc, 600)
		f.Image = strings.TrimSpace(c.IImage.Href)
		if f.Image == "" {
			f.Image = strings.TrimSpace(c.Image.URL)
		}
		for _, it := range c.Items {
			if it.Enc.URL == "" {
				continue
			}
			sum := it.Summary
			if sum == "" {
				sum = it.Desc
			}
			f.Episodes = append(f.Episodes, podEpisode{Title: strings.TrimSpace(it.Title), GUID: strings.TrimSpace(it.GUID), URL: strings.TrimSpace(it.Enc.URL), Type: it.Enc.Type,
				Date: parseFeedDate(it.PubDate), Duration: parseDuration(it.Dur), Summary: plainText(sum, 400), Image: strings.TrimSpace(it.IImage.Href), Link: strings.TrimSpace(it.Link)})
		}
	}
	if f.Title == "" && len(f.Episodes) == 0 {
		return nil, errors.New("this isn't a podcast feed (RSS)")
	}
	sort.SliceStable(f.Episodes, func(i, j int) bool { return f.Episodes[i].Date.After(f.Episodes[j].Date) })
	if len(f.Episodes) > 1000 {
		f.Episodes = f.Episodes[:1000]
	}
	return f, nil
}

// ---------- OPML ----------

type opmlDoc struct {
	XMLName xml.Name `xml:"opml"`
	Version string   `xml:"version,attr"`
	Head    struct {
		Title string `xml:"title"`
	} `xml:"head"`
	Body struct {
		Outlines []opmlOutline `xml:"outline"`
	} `xml:"body"`
}

type opmlOutline struct {
	Text     string        `xml:"text,attr,omitempty"`
	Title    string        `xml:"title,attr,omitempty"`
	Type     string        `xml:"type,attr,omitempty"`
	XMLURL   string        `xml:"xmlUrl,attr,omitempty"`
	Outlines []opmlOutline `xml:"outline"`
}

func parseOPML(r io.Reader) ([]string, error) {
	var d opmlDoc
	dec := xml.NewDecoder(io.LimitReader(r, 8<<20))
	dec.Strict = false
	if err := dec.Decode(&d); err != nil {
		return nil, errors.New("this isn't an OPML file")
	}
	var out []string
	var walk func([]opmlOutline)
	walk = func(os []opmlOutline) {
		for _, o := range os {
			if u := cleanFeedURL(o.XMLURL); u != "" {
				out = append(out, u)
			}
			walk(o.Outlines)
		}
	}
	walk(d.Body.Outlines)
	return out, nil
}

func (p *Podcasts) writeOPML(w http.ResponseWriter) {
	d := opmlDoc{Version: "2.0"}
	d.Head.Title = "RaidPilot podcasts"
	for _, u := range p.subscribed() {
		title := u
		if f := p.feeds.cached(u); f != nil && f.Title != "" {
			title = f.Title
		}
		d.Body.Outlines = append(d.Body.Outlines, opmlOutline{Text: title, Title: title, Type: "rss", XMLURL: u})
	}
	b, _ := xml.MarshalIndent(d, "", "  ")
	w.Header().Set("Content-Type", "text/x-opml; charset=utf-8")
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(b)
}
