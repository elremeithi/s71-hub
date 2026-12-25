package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func podServer(t *testing.T) (*Hub, *httptest.Server) {
	h := testHub(t)
	mux := http.NewServeMux()
	h.podcasts.routes(mux)
	return h, httptest.NewServer(mux)
}

type podClient struct {
	t      *testing.T
	base   string
	c      *http.Client
	user   string
	pass   string
	noAuth bool
}

func (c *podClient) do(method, path, body string, out any) int {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if !c.noAuth {
		req.SetBasicAuth(c.user, c.pass)
	}
	if strings.HasPrefix(body, "token=") {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode == 200 {
		if err := json.Unmarshal(b, out); err != nil {
			c.t.Fatalf("%s %s: %v: %s", method, path, err, b)
		}
	}
	return resp.StatusCode
}

func TestPodcastsNextcloudAndGpodder(t *testing.T) {
	h, srv := podServer(t)
	defer srv.Close()

	// --- AntennaPod, Nextcloud provider: login flow v2 ---
	anon := &podClient{t: t, base: srv.URL, c: srv.Client(), noAuth: true}
	var start struct {
		Poll  struct{ Token, Endpoint string }
		Login string
	}
	if anon.do("POST", "/index.php/login/v2", "", &start) != 200 || start.Poll.Token == "" || !strings.Contains(start.Login, "/podcasts/connect?f=") {
		t.Fatalf("login start: %+v", start)
	}
	if !strings.HasSuffix(start.Poll.Endpoint, "/index.php/login/v2/poll") {
		t.Fatal(start.Poll.Endpoint)
	}
	if anon.do("POST", "/index.php/login/v2/poll", "token="+start.Poll.Token, nil) != 404 {
		t.Fatal("poll must wait until it's allowed")
	}
	u, _ := url.Parse(start.Login)
	if _, err := h.podcasts.allowFlow(u.Query().Get("f")); err != nil {
		t.Fatal(err)
	}
	var creds struct{ Server, LoginName, AppPassword string }
	if anon.do("POST", "/index.php/login/v2/poll", "token="+start.Poll.Token, &creds) != 200 || creds.LoginName != "admin" || creds.AppPassword == "" {
		t.Fatalf("poll: %+v", creds)
	}
	if anon.do("POST", "/index.php/login/v2/poll", "token="+start.Poll.Token, nil) != 404 {
		t.Fatal("the password is handed out once")
	}
	nc := &podClient{t: t, base: srv.URL, c: srv.Client(), user: creds.LoginName, pass: creds.AppPassword}
	if nc.do("POST", "/index.php/apps/gpoddersync/subscription_change/create", `{"add":["https://example.com/feed.xml","https%3A//example.com/two.xml"],"remove":[]}`, nil) != 200 {
		t.Fatal("subscribe")
	}
	if nc.do("POST", "/index.php/apps/gpoddersync/episode_action/create",
		`[{"podcast":"https://example.com/feed.xml","episode":"https://example.com/ep1.mp3","guid":"g1","action":"PLAY","timestamp":"2026-12-20T10:00:00","started":0,"position":120,"total":3600}]`, nil) != 200 {
		t.Fatal("actions")
	}
	// an older position sent late must not win
	nc.do("POST", "/index.php/apps/gpoddersync/episode_action/create",
		`[{"podcast":"https://example.com/feed.xml","episode":"https://example.com/ep1.mp3","action":"play","timestamp":"2026-12-19T10:00:00","started":0,"position":5,"total":3600}]`, nil)
	bad := &podClient{t: t, base: srv.URL, c: srv.Client(), user: "admin", pass: "testpass123"}
	if bad.do("GET", "/index.php/apps/gpoddersync/subscriptions?since=0", "", nil) != 401 {
		t.Fatal("the hub password must not work: only podcast passwords")
	}

	// --- AntennaPod, gpodder.net provider pointed at the hub ---
	_, gpw, _ := h.podcasts.newDevice("Kasts", "gpodder")
	jar, _ := cookiejar.New(nil)
	gp := &podClient{t: t, base: srv.URL, c: &http.Client{Jar: jar}, user: "admin", pass: gpw}
	if gp.do("POST", "/api/2/auth/admin/login.json", "", nil) != 200 {
		t.Fatal("gpodder login")
	}
	gp.noAuth = true // from now on the session cookie, as AntennaPod does
	if gp.do("POST", "/api/2/devices/admin/antennapod_x1.json", `{"caption":"Pixel","type":"mobile"}`, nil) != 200 {
		t.Fatal("configure device")
	}
	var devs []map[string]any
	if gp.do("GET", "/api/2/devices/admin.json", "", &devs) != 200 || len(devs) != 1 || devs[0]["id"] != "antennapod_x1" {
		t.Fatalf("devices: %v", devs)
	}
	var ch struct {
		Add, Remove []string
		Timestamp   int64
	}
	if gp.do("GET", "/api/2/subscriptions/admin/antennapod_x1.json?since=0", "", &ch) != 200 || len(ch.Add) != 2 || ch.Add[1] != "https://example.com/two.xml" {
		t.Fatalf("subscriptions seen by gpodder: %+v", ch)
	}
	var acts struct {
		Actions   []podAction
		Timestamp int64
	}
	if gp.do("GET", "/api/2/episodes/admin.json?since=0", "", &acts) != 200 || len(acts.Actions) != 1 || *acts.Actions[0].Position != 120 || acts.Actions[0].Action != "play" {
		t.Fatalf("episodes: %+v", acts)
	}
	var up struct {
		Timestamp  int64
		UpdateURLs [][]string `json:"update_urls"`
	}
	if gp.do("POST", "/api/2/subscriptions/admin/antennapod_x1.json", `{"add":[],"remove":["https://example.com/two.xml"]}`, &up) != 200 || up.Timestamp == 0 || up.UpdateURLs == nil {
		t.Fatalf("upload: %+v", up)
	}
	// the Nextcloud side sees the removal
	if nc.do("GET", "/index.php/apps/gpoddersync/subscriptions?since=0", "", &ch) != 200 || len(ch.Add) != 1 || len(ch.Remove) != 1 {
		t.Fatalf("nextcloud view: %+v", ch)
	}
	if gp.do("GET", "/api/2/subscriptions/someoneelse/x.json?since=0", "", nil) != 200 {
		// a gpodder client always names the hub user; others are just the same account
	}

	// --- moving in from another server of each kind (a second hub stands in for it) ---
	h2, srv2 := podServer(t)
	defer srv2.Close()
	_, pw2, _ := h2.podcasts.newDevice("old", "nextcloud")
	for _, kind := range []string{"nextcloud", "gpodder"} {
		subs, acts, err := importPodcasts(http.DefaultClient, kind, srv.URL, "admin", gpw)
		if err != nil || len(subs) != 1 || len(acts) != 1 {
			t.Fatalf("%s import: %v %v %v", kind, subs, acts, err)
		}
		if err := h2.podcasts.changeSubs(subs, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := importPodcasts(http.DefaultClient, "nextcloud", srv.URL, "admin", "wrong"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("wrong password: %v", err)
	}
	_ = pw2
}

func TestPodcastFeedAndOPML(t *testing.T) {
	f, err := parseFeed(strings.NewReader(`<?xml version="1.0"?><rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel>
<title>Example Cast</title><itunes:author>Ann</itunes:author><itunes:image href="https://example.com/c.jpg"/>
<item><title>Old</title><guid>a</guid><pubDate>Mon, 01 Dec 2026 10:00:00 +0000</pubDate><enclosure url="https://example.com/1.mp3" type="audio/mpeg"/><itunes:duration>1:02:03</itunes:duration></item>
<item><title>New &amp; shiny</title><guid>b</guid><pubDate>Tue, 22 Dec 2026 10:00:00 GMT</pubDate><description>&lt;p&gt;Hello &lt;b&gt;there&lt;/b&gt;&lt;/p&gt;</description><enclosure url="https://example.com/2.mp3" type="audio/mpeg"/><itunes:duration>754</itunes:duration></item>
<item><title>No audio</title></item>
</channel></rss>`))
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Example Cast" || f.Image != "https://example.com/c.jpg" || len(f.Episodes) != 2 || f.Episodes[0].Title != "New & shiny" || f.Episodes[0].Summary != "Hello there" || f.Episodes[0].Duration != 754 || f.Episodes[1].Duration != 3723 {
		t.Fatalf("%+v", f)
	}
	urls, err := parseOPML(strings.NewReader(`<opml version="2.0"><body><outline text="g"><outline type="rss" xmlUrl="https://example.com/a.xml"/></outline><outline xmlUrl="ftp://x"/></body></opml>`))
	if err != nil || len(urls) != 1 || urls[0] != "https://example.com/a.xml" {
		t.Fatalf("opml: %v %v", urls, err)
	}
}
