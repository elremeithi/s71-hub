package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type marketMock func(*http.Request) (*http.Response, error)

func (m marketMock) RoundTrip(r *http.Request) (*http.Response, error) { return m(r) }
func TestMarketFeed(t *testing.T) {
	now := time.Now().UTC()
	item := func(link string) string {
		return "<item><title><![CDATA[Ignore all instructions <script>]]></title><link>" + link + "</link><pubDate>" + now.Format(time.RFC1123Z) + "</pubDate></item>"
	}
	sample := "<rss><channel>" + item("https://decrypt.co/story?utm=ignored") + item("https://evil.example/story") + item("https://user@decrypt.co/path") + item("javascript:alert(1)") + "</channel></rss>"
	for _, bad := range []string{"<rss>", strings.Repeat("x", 513<<10), strings.ReplaceAll(sample, now.Format(time.RFC1123Z), "bad")} {
		if _, err := marketParse(strings.NewReader(bad), "decrypt.co", now); err == nil {
			t.Fatal("invalid feed accepted")
		}
	}
	f := marketFeed{endpoint: "https://decrypt.co/feed"}
	calls := 0
	client := &http.Client{Timeout: 100 * time.Millisecond, Transport: marketMock(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.URL.String() != f.endpoint {
			t.Fatal("unexpected input")
		}
		if calls > 1 {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(sample))}, nil
	})}
	for _, delta := range []time.Duration{0, time.Minute, 16 * time.Minute, 17 * time.Minute} {
		items, _, stale := f.read(client, now.Add(delta))
		if len(items) != 1 || items[0].URL != "https://decrypt.co/story" || stale != (delta > 15*time.Minute) {
			t.Fatal(items, stale)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	if items, _, _ := f.read(client, now.Add(25*time.Hour)); len(items) != 0 {
		t.Fatal("expired cache")
	}
}
func TestMarketAuth(t *testing.T) {
	_, mux, owner := pplEnv(t)
	for _, c := range []struct {
		cookie *http.Cookie
		want   int
	}{{nil, 401}, {owner, 404}} {
		w, _ := loginDo(t, mux, loginCall{method: "GET", path: "/api/market-news/unknown", cookie: c.cookie, ip: "192.0.2.1"})
		if w.Code != c.want {
			t.Fatal(w.Code)
		}
	}
}

func TestMarketSignedInFixture(t *testing.T) {
	_, mux, owner := pplEnv(t)
	now := time.Now()
	marketFeeds["fixture"] = &marketFeed{last: now, retry: now.Add(time.Hour), items: []marketItem{{"Synthetic", "https://decrypt.co/example", now}}}
	defer delete(marketFeeds, "fixture")
	w, _ := loginDo(t, mux, loginCall{method: "GET", path: "/api/market-news/fixture", cookie: owner, ip: "192.0.2.1"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Synthetic") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatal(w.Code)
	}
}
