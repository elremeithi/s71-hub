package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func linksEnv(t *testing.T) (*Hub, http.Handler, string) {
	t.Helper()
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.clip = newClipboard(h)
	h.approvals = newApprovals(h)
	mux := http.NewServeMux()
	h.links.routes(mux)
	t.Cleanup(func() { // no saves after the test's folder is gone
		h.links.mu.Lock()
		if h.links.save != nil {
			h.links.save.Stop()
		}
		h.links.mu.Unlock()
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("the hub")) })
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	return h, h.links.Wrap(mux), rec.Header().Get("Set-Cookie")
}

func lcall(srv http.Handler, method, host, path, cookie, body string, out any) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = host
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
		r.Header.Set("X-S71", "1")
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if out != nil {
		_ = json.Unmarshal(w.Body.Bytes(), out)
	}
	return w
}

func TestSlugRules(t *testing.T) {
	for _, ok := range []string{"abc", "My-Link", "x2026", strings.Repeat("a", 48)} {
		if _, err := checkSlug(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "ab", strings.Repeat("a", 49), "-abc", "abc-", "a--b", "a_b", "a.b", "a/b", "über", "api", "QR", "login", "assets", "with space"} {
		if _, err := checkSlug(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if s, _ := checkSlug(" Hello "); s != "hello" {
		t.Errorf("not lower-cased: %q", s)
	}
	for range 200 {
		s := randomSlug(6)
		if _, err := checkSlug(s); len(s) != 6 || (err != nil && !slicesHas(reservedSlugs, s)) || strings.ContainsAny(s, "01lio") {
			t.Fatalf("random name %q", s)
		}
	}
	for _, bad := range []string{"javascript:alert(1)", "data:text/html,x", "file:///etc/passwd", "ftp://example.com/", "//example.com/x", "example.com", "http://", "https://exa mple.com/"} {
		if _, err := checkTarget(bad); err == nil {
			t.Errorf("target %q accepted", bad)
		}
	}
	if _, err := checkTarget("https://example.com/a?b=c#d"); err != nil {
		t.Error(err)
	}
}

func slicesHas(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestShortLinkRedirects(t *testing.T) {
	h, srv, cookie := linksEnv(t)
	const short = "go.example.com"
	if w := lcall(srv, "PUT", "hub.example.org", "/api/links/settings", cookie, `{"host":"GO.example.com","public":true}`, nil); w.Code != 200 {
		t.Fatalf("settings: %d %s", w.Code, w.Body)
	}
	if w := lcall(srv, "PUT", "hub.example.org", "/api/links/settings", cookie, `{"host":"hub.example.org","public":true}`, nil); w.Code != 400 {
		t.Fatal("accepted the hub's own address as the short domain")
	}
	var made struct {
		Link shortLink
		URL  string
	}
	if w := lcall(srv, "POST", "hub.example.org", "/api/links", cookie, `{"target":"https://example.com/page","slug":"Docs"}`, &made); w.Code != 200 || made.Link.Slug != "docs" || made.URL != "https://go.example.com/docs" || made.Link.Code != 302 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := lcall(srv, "POST", "hub.example.org", "/api/links", cookie, `{"target":"https://example.com/other","slug":"docs"}`, nil); w.Code != 400 {
		t.Fatal("same name twice")
	}
	if w := lcall(srv, "POST", "hub.example.org", "/api/links", cookie, `{"target":"javascript:alert(1)"}`, nil); w.Code != 400 {
		t.Fatal("javascript: target accepted")
	}
	var rnd struct{ Link shortLink }
	lcall(srv, "POST", "hub.example.org", "/api/links", cookie, `{"target":"http://example.org/","code":301}`, &rnd)
	if len(rnd.Link.Slug) != 6 || rnd.Link.Code != 301 {
		t.Fatalf("random link: %+v", rnd.Link)
	}

	// anyone, on the short domain, without signing in
	w := lcall(srv, "GET", short, "/docs", "", "", nil)
	if w.Code != 302 || w.Header().Get("Location") != "https://example.com/page" {
		t.Fatalf("short domain: %d %v", w.Code, w.Header())
	}
	if w := lcall(srv, "GET", short+":443", "/DOCS", "", "", nil); w.Code != 302 {
		t.Fatalf("upper case / port: %d", w.Code)
	}
	if w := lcall(srv, "GET", short, "/"+rnd.Link.Slug, "", "", nil); w.Code != 301 || w.Header().Get("Location") != "http://example.org/" {
		t.Fatalf("301: %d", w.Code)
	}
	// and on the hub's own address at /s/
	if w := lcall(srv, "GET", "hub.example.org", "/s/docs", "", "", nil); w.Code != 302 {
		t.Fatalf("/s/ on the hub: %d", w.Code)
	}
	// nothing else of the hub on the short domain
	for _, p := range []string{"/api/links", "/login", "/app/shelf/", "/assets/hub.js", "/a/b"} {
		if w := lcall(srv, "GET", short, p, cookie, "", nil); w.Code != 404 || strings.Contains(w.Body.String(), "the hub") {
			t.Errorf("%s on the short domain: %d %s", p, w.Code, w.Body)
		}
	}
	if w := lcall(srv, "POST", short, "/docs", "", "", nil); w.Code != 405 {
		t.Errorf("POST on the short domain: %d", w.Code)
	}
	if w := lcall(srv, "GET", short, "/nothing", "", "", nil); w.Code != 404 {
		t.Errorf("unknown link: %d", w.Code)
	}

	// clicks are counted
	var list struct{ Links []shortLink }
	lcall(srv, "GET", "hub.example.org", "/api/links", cookie, "", &list)
	for _, x := range list.Links {
		if x.Slug == "docs" && (x.Clicks != 3 || x.LastUsed.IsZero()) {
			t.Fatalf("clicks: %+v", x)
		}
	}

	// switched off: not found
	if w := lcall(srv, "PUT", "hub.example.org", "/api/links/docs", cookie, `{"off":true}`, nil); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := lcall(srv, "GET", short, "/docs", "", "", nil); w.Code != 404 || w.Header().Get("Location") != "" {
		t.Fatalf("off link: %d", w.Code)
	}
	if w := lcall(srv, "PUT", "hub.example.org", "/api/links/docs", cookie, `{"off":false,"target":"data:text/html,x"}`, nil); w.Code != 400 {
		t.Fatal("edited to a data: address")
	}
	// a bad address that got into the file is never followed
	h.links.mu.Lock()
	h.links.find("docs").Off = false
	h.links.find("docs").Target = "javascript:alert(1)"
	h.links.mu.Unlock()
	if w := lcall(srv, "GET", short, "/docs", "", "", nil); w.Code != 404 || w.Header().Get("Location") != "" {
		t.Fatalf("javascript: followed: %d %v", w.Code, w.Header())
	}

	// private: only signed in (on the hub's address)
	lcall(srv, "PUT", "hub.example.org", "/api/links/settings", cookie, `{"host":"go.example.com","public":false}`, nil)
	if w := lcall(srv, "GET", short, "/"+rnd.Link.Slug, "", "", nil); w.Code != 403 {
		t.Fatalf("private link opened: %d", w.Code)
	}
	if w := lcall(srv, "GET", "hub.example.org", "/s/"+rnd.Link.Slug, cookie, "", nil); w.Code != 301 {
		t.Fatalf("private link for the owner: %d", w.Code)
	}

	// delete
	if w := lcall(srv, "DELETE", "hub.example.org", "/api/links/"+rnd.Link.Slug, cookie, "", nil); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := lcall(srv, "GET", "hub.example.org", "/s/"+rnd.Link.Slug, cookie, "", nil); w.Code != 404 {
		t.Fatalf("deleted link: %d", w.Code)
	}

	// switched off as a service: the short domain is just another name for the hub again
	if err := h.setService("links", false); err != nil {
		t.Fatal(err)
	}
	if w := lcall(srv, "GET", "hub.example.org", "/s/docs", "", "", nil); w.Code != 404 {
		t.Fatalf("service off: %d", w.Code)
	}
	if w := lcall(srv, "GET", "hub.example.org", "/api/links", cookie, "", nil); w.Code != 404 {
		t.Fatalf("API with the service off: %d", w.Code)
	}
}

func TestLinksNeedSignIn(t *testing.T) {
	_, srv, _ := linksEnv(t)
	for _, c := range [][2]string{
		{"GET", "/api/links"}, {"PUT", "/api/links/settings"}, {"POST", "/api/links"}, {"PUT", "/api/links/abc"}, {"DELETE", "/api/links/abc"},
		{"GET", "/api/qr?text=hi"}, {"POST", "/api/qr"}, {"DELETE", "/api/qr/abc"},
		{"GET", "/api/reader"}, {"POST", "/api/reader/feeds"}, {"DELETE", "/api/reader/feeds?url=x"}, {"POST", "/api/reader/refresh"},
		{"POST", "/api/reader/items/abc"}, {"POST", "/api/reader/read-all"}, {"POST", "/api/reader/import.opml"}, {"GET", "/api/reader/export.opml"},
	} {
		if w := lcall(srv, c[0], "hub.example.org", c[1], "", `{}`, nil); w.Code != 401 {
			t.Errorf("%s %s without sign-in: %d", c[0], c[1], w.Code)
		}
	}
}

// ---------- QR: decode what was drawn ----------

// qrDecode reads a QR symbol of versions 1-6 at any level and mask, written in byte mode,
// independently of the encoder: format bits, unmasking, the zigzag, blocks, the segment.
func qrDecode(t *testing.T, m [][]bool) string {
	t.Helper()
	n := len(m)
	ver := (n - 17) / 4
	if ver < 1 || ver > 6 || 17+4*ver != n {
		t.Fatalf("size %d", n)
	}
	at := func(x, y int) bool { return m[y][x] }
	// format: bits read from around the top-left finder, most significant first
	fmtBits := 0
	for x := 0; x <= 5; x++ {
		fmtBits = fmtBits<<1 | b2i(at(x, 8))
	}
	fmtBits = fmtBits<<1 | b2i(at(7, 8))
	fmtBits = fmtBits<<1 | b2i(at(8, 8))
	fmtBits = fmtBits<<1 | b2i(at(8, 7))
	for y := 5; y >= 0; y-- {
		fmtBits = fmtBits<<1 | b2i(at(8, y))
	}
	level, mask := -1, -1
	for d := 0; d < 32; d++ {
		v := d << 10
		for i := 14; i >= 10; i-- {
			if v&(1<<i) != 0 {
				v ^= 0x537 << (i - 10)
			}
		}
		if ((d<<10)|v)^0x5412 == fmtBits {
			level, mask = d>>3, d&7
		}
	}
	if mask < 0 {
		t.Fatalf("format bits %015b unreadable", fmtBits)
	}
	// level bits: L=01 M=00 Q=11 H=10
	lv := map[int]int{1: 0, 0: 1, 3: 2, 2: 3}[level]
	total := []int{0, 26, 44, 70, 100, 134, 172}[ver]
	blocks := [][4][2]int{{}, {{1, 7}, {1, 10}, {1, 13}, {1, 17}}, {{1, 10}, {1, 16}, {1, 22}, {1, 28}}, {{1, 15}, {1, 26}, {2, 18}, {2, 22}},
		{{1, 20}, {2, 18}, {2, 26}, {4, 16}}, {{1, 26}, {2, 24}, {4, 18}, {4, 22}}, {{2, 18}, {4, 16}, {4, 24}, {4, 28}}}[ver][lv]
	fn := func(x, y int) bool { // function patterns
		switch {
		case x < 9 && y < 9, x >= n-8 && y < 9, x < 9 && y >= n-8, x == 6, y == 6:
			return true
		case ver >= 2 && x >= n-9 && x <= n-5 && y >= n-9 && y <= n-5:
			return true
		}
		return false
	}
	masks := []func(i, j int) bool{
		func(i, j int) bool { return (i+j)%2 == 0 }, func(i, j int) bool { return i%2 == 0 }, func(i, j int) bool { return j%3 == 0 },
		func(i, j int) bool { return (i+j)%3 == 0 }, func(i, j int) bool { return (i/2+j/3)%2 == 0 }, func(i, j int) bool { return (i*j)%2+(i*j)%3 == 0 },
		func(i, j int) bool { return ((i*j)%2+(i*j)%3)%2 == 0 }, func(i, j int) bool { return ((i+j)%2+(i*j)%3)%2 == 0 },
	}
	var bits []bool
	up := true
	for x := n - 1; x > 0; x -= 2 {
		if x == 6 {
			x--
		}
		for k := 0; k < n; k++ {
			y := k
			if up {
				y = n - 1 - k
			}
			for _, xx := range []int{x, x - 1} {
				if !fn(xx, y) {
					bits = append(bits, at(xx, y) != masks[mask](y, xx))
				}
			}
		}
		up = !up
	}
	cw := make([]byte, total)
	for i := range cw {
		for j := 0; j < 8; j++ {
			cw[i] = cw[i]<<1 | byte(b2i(bits[i*8+j]))
		}
	}
	nb := blocks[0]
	per := (total - nb*blocks[1]) / nb
	data := make([]byte, 0, nb*per)
	for b := 0; b < nb; b++ {
		for k := 0; k < per; k++ {
			data = append(data, cw[k*nb+b])
		}
	}
	rd, pos := func(nbit int) int {
		return 0
	}, 0
	rd = func(nbit int) int {
		v := 0
		for i := 0; i < nbit; i++ {
			v = v<<1 | int(data[pos/8]>>(7-pos%8)&1)
			pos++
		}
		return v
	}
	if mode := rd(4); mode != 4 {
		t.Fatalf("mode %d, want byte mode", mode)
	}
	cnt := rd(8)
	out := make([]byte, cnt)
	for i := range out {
		out[i] = byte(rd(8))
	}
	return string(out)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

var reSVGRun = regexp.MustCompile(`M(\d+) (\d+)h(\d+)v1h-\d+z`)

func TestQRDecodes(t *testing.T) {
	for _, text := range []string{"https://go.example.com/docs", "hello, world", "https://example.com/a/rather/long/address?with=some&more=things-in-it-to-reach-a-bigger-version"} {
		c, err := qrMake(text)
		if err != nil {
			t.Fatal(err)
		}
		// SVG: the runs of dark modules, back into a grid
		svg := string(qrSVG(c))
		if !strings.HasPrefix(svg, "<svg") {
			t.Fatal(svg[:40])
		}
		n := c.Size
		grid := make([][]bool, n)
		for i := range grid {
			grid[i] = make([]bool, n)
		}
		for _, mm := range reSVGRun.FindAllStringSubmatch(svg, -1) {
			x, _ := strconv.Atoi(mm[1])
			y, _ := strconv.Atoi(mm[2])
			w, _ := strconv.Atoi(mm[3])
			for k := 0; k < w; k++ {
				grid[y-4][x-4+k] = true
			}
		}
		if got := qrDecode(t, grid); got != text {
			t.Fatalf("SVG reads %q, want %q", got, text)
		}
		// PNG: sample the middle of each module
		img, err := png.Decode(bytes.NewReader(qrPNGImage(c, 5)))
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds().Dx() != (n+8)*5 {
			t.Fatalf("PNG width %d", img.Bounds().Dx())
		}
		pg := make([][]bool, n)
		for y := range pg {
			pg[y] = make([]bool, n)
			for x := range pg[y] {
				r, _, _, _ := img.At((x+4)*5+2, (y+4)*5+2).RGBA()
				pg[y][x] = r < 0x8000
			}
		}
		if got := qrDecode(t, pg); got != text {
			t.Fatalf("PNG reads %q, want %q", got, text)
		}
	}
	if _, err := qrMake(""); err == nil {
		t.Error("empty text")
	}
	if _, err := qrMake(strings.Repeat("x", qrMaxText+1)); err == nil {
		t.Error("too long")
	}
}

func TestQRHosted(t *testing.T) {
	_, srv, cookie := linksEnv(t)
	lcall(srv, "PUT", "hub.example.org", "/api/links/settings", cookie, `{"host":"go.example.com","public":true}`, nil)
	lcall(srv, "POST", "hub.example.org", "/api/links", cookie, `{"target":"https://example.com/","slug":"home-page"}`, nil)
	w := lcall(srv, "GET", "go.example.com", "/qr/home-page.svg", "", "", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("hosted link QR: %d", w.Code)
	}
	if w := lcall(srv, "GET", "go.example.com", "/qr/home-page.png?dl=1", "", "", nil); w.Code != 200 || !bytes.HasPrefix(w.Body.Bytes(), []byte("\x89PNG")) || !strings.Contains(w.Header().Get("Content-Disposition"), "qr-home-page.png") {
		t.Fatalf("hosted PNG: %d %v", w.Code, w.Header())
	}
	var saved struct{ QR savedQR }
	if w := lcall(srv, "POST", "hub.example.org", "/api/qr", cookie, `{"text":"WIFI:S:Example;T:WPA;P:secret;;","name":"Guest Wi-Fi"}`, &saved); w.Code != 200 || len(saved.QR.ID) != 10 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if w := lcall(srv, "GET", "go.example.com", "/qr/t/"+saved.QR.ID+".svg", "", "", nil); w.Code != 200 {
		t.Fatalf("saved QR: %d", w.Code)
	}
	if w := lcall(srv, "GET", "go.example.com", "/qr/t/nothere.svg", "", "", nil); w.Code != 404 {
		t.Fatalf("unknown saved QR: %d", w.Code)
	}
	if w := lcall(srv, "GET", "hub.example.org", "/api/qr?text=hello&fmt=png", cookie, "", nil); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("QR of text: %d", w.Code)
	}
}

// ---------- the reader ----------

const rss2 = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:dc="http://purl.org/dc/elements/1.1/">
<channel><title>Example &amp; News</title><link>https://example.com/</link><atom:link href="https://example.com/feed" rel="self"/>
<item><title>First &lt;b&gt;post&lt;/b&gt;</title><link>/posts/1</link><guid isPermaLink="false">p1</guid><pubDate>Mon, 21 Dec 2026 10:00:00 +0000</pubDate>
  <description><![CDATA[<p>Hello <script>alert(1)</script><img src=x onerror=alert(2)> world</p>]]></description><dc:creator>Sam</dc:creator></item>
<item><title>Second</title><link>javascript:alert(1)</link><guid>p2</guid><dc:date>2026-12-22T08:00:00Z</dc:date><content:encoded><![CDATA[<div>Only content &nbsp; here</div>]]></content:encoded></item>
</channel></rss>`

const atom = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom"><title type="html">Atom &lt;i&gt;Example&lt;/i&gt;</title>
<link href="https://example.org/" rel="alternate"/><link href="https://example.org/atom.xml" rel="self"/>
<entry><title>An entry</title><id>urn:uuid:1</id><updated>2026-12-20T09:30:00Z</updated><published>2026-12-19T09:30:00Z</published>
<link rel="alternate" href="https://example.org/e/1"/><summary type="html">&lt;p&gt;Short &lt;b&gt;summary&lt;/b&gt;&lt;/p&gt;</summary><author><name>Kim</name></author></entry>
<entry><title>Content only</title><id>urn:uuid:2</id><updated>2026-12-23T09:30:00Z</updated><link href="e/2"/><content type="html">&lt;p&gt;Body&lt;/p&gt;</content></entry>
</feed>`

const rdf = `<?xml version="1.0"?>
<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/">
<channel rdf:about="https://example.net/"><title>RDF Example</title><link>https://example.net/</link></channel>
<item rdf:about="https://example.net/a"><title>RDF item</title><link>https://example.net/a</link><dc:date>2026-12-01T00:00:00Z</dc:date></item>
</rdf:RDF>`

func TestReaderParse(t *testing.T) {
	f, err := parseReaderFeed(strings.NewReader(rss2), "https://example.com/feed")
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Example & News" || f.Site != "https://example.com/" || len(f.Items) != 2 {
		t.Fatalf("RSS: %+v", f)
	}
	a, b := f.Items[0], f.Items[1]
	if a.Title != "First post" || a.Link != "https://example.com/posts/1" || a.Author != "Sam" || a.Date.Day() != 21 {
		t.Fatalf("RSS item: %+v", a)
	}
	if strings.ContainsAny(a.Summary, "<>") || strings.Contains(a.Summary, "onerror") || !strings.Contains(a.Summary, "Hello") || !strings.Contains(a.Summary, "world") {
		t.Fatalf("summary not plain text: %q", a.Summary)
	}
	if b.Link != "" || b.Summary != "Only content here" || b.Date.Day() != 22 {
		t.Fatalf("RSS item 2 (javascript: link must go): %+v", b)
	}
	if a.ID == b.ID || a.ID != itemID("https://example.com/feed", "p1") {
		t.Fatal("item ids")
	}

	f, err = parseReaderFeed(strings.NewReader(atom), "https://example.org/atom.xml")
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Atom Example" || f.Site != "https://example.org/" || len(f.Items) != 2 {
		t.Fatalf("Atom: %+v", f)
	}
	if e := f.Items[0]; e.Title != "An entry" || e.Link != "https://example.org/e/1" || e.Summary != "Short summary" || e.Author != "Kim" || e.Date.Day() != 19 {
		t.Fatalf("Atom entry: %+v", e)
	}
	if e := f.Items[1]; e.Link != "https://example.org/e/2" || e.Summary != "Body" {
		t.Fatalf("Atom entry 2: %+v", e)
	}

	f, err = parseReaderFeed(strings.NewReader(rdf), "https://example.net/rss")
	if err != nil || f.Title != "RDF Example" || len(f.Items) != 1 || f.Items[0].Link != "https://example.net/a" {
		t.Fatalf("RDF: %+v %v", f, err)
	}

	latin := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><rss><channel><title>Caf\xe9</title><item><title>x</title></item></channel></rss>"
	if f, err := parseReaderFeed(strings.NewReader(latin), "https://example.com/l"); err != nil || f.Title != "Café" {
		t.Fatalf("latin-1: %+v %v", f, err)
	}

	for name, bad := range map[string]string{
		"html":      "<!doctype html><html><body><p>not a feed</p></body></html>",
		"garbage":   "\x00\x01 not xml at all",
		"empty":     "",
		"json":      `{"items":[]}`,
		"empty rss": "<rss><channel></channel></rss>",
	} {
		if _, err := parseReaderFeed(strings.NewReader(bad), "https://example.com/x"); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// cut off half way: what was read still counts, or it fails cleanly
	if f, err := parseReaderFeed(strings.NewReader(rss2[:len(rss2)/2]), "https://example.com/feed"); err == nil && f.Title == "" {
		t.Error("truncated feed")
	}
}

func TestReaderFlowAndOPML(t *testing.T) {
	h, srv, cookie := linksEnv(t)
	var hits atomic.Int64 // the feed fetches run in their own goroutines
	feedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		switch r.URL.Path {
		case "/rss":
			_, _ = w.Write([]byte(rss2))
		case "/atom":
			_, _ = w.Write([]byte(atom))
		default:
			http.NotFound(w, r)
		}
	}))
	defer feedSrv.Close()
	for _, p := range []string{"/rss", "/atom"} {
		if w := lcall(srv, "POST", "hub.example.org", "/api/reader/feeds", cookie, `{"url":"`+feedSrv.URL+p+`"}`, nil); w.Code != 200 {
			t.Fatalf("subscribe %s: %d %s", p, w.Code, w.Body)
		}
	}
	if w := lcall(srv, "POST", "hub.example.org", "/api/reader/feeds", cookie, `{"url":"`+feedSrv.URL+`/missing"}`, nil); w.Code != 400 {
		t.Fatal("subscribed to a missing feed")
	}
	if w := lcall(srv, "POST", "hub.example.org", "/api/reader/feeds", cookie, `{"url":"file:///etc/passwd"}`, nil); w.Code != 400 {
		t.Fatal("file: feed")
	}
	var ov struct {
		Feeds  []map[string]any
		Items  []map[string]any
		Unread int
	}
	lcall(srv, "GET", "hub.example.org", "/api/reader", cookie, "", &ov)
	if len(ov.Feeds) != 2 || len(ov.Items) != 4 || ov.Unread != 4 {
		t.Fatalf("overview: %+v", ov)
	}
	id := ov.Items[0]["id"].(string)
	lcall(srv, "POST", "hub.example.org", "/api/reader/items/"+id, cookie, `{"read":true,"star":true}`, nil)
	lcall(srv, "GET", "hub.example.org", "/api/reader?show=unread", cookie, "", &ov)
	if len(ov.Items) != 3 || ov.Unread != 3 {
		t.Fatalf("after reading one: %d %d", len(ov.Items), ov.Unread)
	}
	lcall(srv, "GET", "hub.example.org", "/api/reader?show=starred", cookie, "", &ov)
	if len(ov.Items) != 1 || ov.Items[0]["id"] != id {
		t.Fatal("starred")
	}
	// refreshing asks with the ETag and keeps read marks
	before := hits.Load()
	if w := lcall(srv, "POST", "hub.example.org", "/api/reader/refresh", cookie, `{}`, nil); w.Code != 200 || hits.Load() != before+2 {
		t.Fatalf("refresh: %d hits %d", w.Code, hits.Load()-before)
	}
	var mk map[string]int
	lcall(srv, "POST", "hub.example.org", "/api/reader/read-all", cookie, `{"feed":"`+feedSrv.URL+`/rss"}`, &mk)
	if mk["marked"] != 2 { // the starred one was in the Atom feed
		t.Fatalf("read all in one feed: %v", mk)
	}
	lcall(srv, "GET", "hub.example.org", "/api/reader", cookie, "", &ov)
	if ov.Unread != 1 {
		t.Fatalf("unread %d", ov.Unread)
	}

	// OPML round trip
	w := lcall(srv, "GET", "hub.example.org", "/api/reader/export.opml", cookie, "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `xmlUrl="`+feedSrv.URL+`/rss"`) {
		t.Fatalf("export: %s", w.Body)
	}
	urls, err := parseOPML(bytes.NewReader(w.Body.Bytes()))
	if err != nil || len(urls) != 2 {
		t.Fatalf("export reads back: %v %v", urls, err)
	}
	h2, srv2, cookie2 := linksEnv(t)
	var im map[string]int
	if w := lcall(srv2, "POST", "hub.example.org", "/api/reader/import.opml", cookie2, w.Body.String(), &im); w.Code != 200 || im["feeds"] != 2 {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	h2.links.mu.Lock()
	got := []string{h2.links.d.Feeds[0].URL, h2.links.d.Feeds[1].URL}
	h2.links.mu.Unlock()
	if got[0] != feedSrv.URL+"/rss" || got[1] != feedSrv.URL+"/atom" {
		t.Fatalf("imported %v", got)
	}
	if w := lcall(srv2, "POST", "hub.example.org", "/api/reader/import.opml", cookie2, "<html>no</html>", nil); w.Code != 400 {
		t.Fatal("bad OPML accepted")
	}
	for i := 0; i < 200; i++ { // the import's background fetch
		h2.links.mu.Lock()
		done := !h2.links.d.Feeds[0].Checked.IsZero() && !h2.links.d.Feeds[1].Checked.IsZero()
		h2.links.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // and its save

	// unsubscribe drops the feed's items
	lcall(srv, "DELETE", "hub.example.org", "/api/reader/feeds?url="+feedSrv.URL+"/atom", cookie, "", nil)
	lcall(srv, "GET", "hub.example.org", "/api/reader", cookie, "", &ov)
	if len(ov.Feeds) != 1 || len(ov.Items) != 2 {
		t.Fatalf("after unsubscribing: %d feeds %d items", len(ov.Feeds), len(ov.Items))
	}
	_ = h
}

func TestReaderKeepsNewest(t *testing.T) {
	h := testHub(t)
	l := h.links
	l.d.Feeds = []*rssFeed{{URL: "https://example.com/f"}}
	pf := &parsedFeed{Title: "F"}
	for i := range rdrKeepPerFeed + 50 {
		pf.Items = append(pf.Items, rssItem{ID: strconv.Itoa(i), Feed: "https://example.com/f", Title: "t", Date: time.Unix(int64(i)*60, 0)})
	}
	l.d.Items = []*rssItem{{ID: "old-star", Feed: "https://example.com/f", Star: true, Date: time.Unix(0, 0)}}
	l.merge("https://example.com/f", pf)
	if len(l.d.Items) != rdrKeepPerFeed+1 || l.d.Items[0].ID != strconv.Itoa(rdrKeepPerFeed+49) || l.d.Items[len(l.d.Items)-1].ID != "old-star" {
		t.Fatalf("kept %d, first %s, last %s", len(l.d.Items), l.d.Items[0].ID, l.d.Items[len(l.d.Items)-1].ID)
	}
}
