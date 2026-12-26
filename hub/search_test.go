package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type srLine struct {
	ID    string
	Hits  []srHit
	All   int
	Near  bool
	Note  string
	Error string
	Parts []struct{ ID, Name string }
	Done  bool
}

// srRead reads the answer: the last line of every part, and the parts in order.
func srRead(t *testing.T, r io.Reader) (parts []string, got map[string]srLine) {
	t.Helper()
	got = map[string]srLine{}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 8<<20)
	n, done := 0, false
	for sc.Scan() {
		var l srLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("%v: %s", err, sc.Text())
		}
		if n++; n == 1 {
			for _, p := range l.Parts {
				parts = append(parts, p.ID)
			}
			continue
		}
		if done {
			t.Fatal("something came after the end")
		}
		if done = l.Done; !done {
			got[l.ID] = l
		}
	}
	if !done {
		t.Fatal("it never said it was done")
	}
	return parts, got
}

func srTitles(l srLine) (out []string) {
	for _, h := range l.Hits {
		out = append(out, h.Title.Text)
	}
	return out
}

func srShare(t *testing.T, names ...string) string {
	t.Helper()
	share := t.TempDir()
	t.Setenv("SHELF_ROOT", share)
	was := mountinfoFile
	mountinfoFile = filepath.Join(share, "no-such-file")
	t.Cleanup(func() { mountinfoFile = was })
	for _, n := range names {
		p := filepath.Join(share, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(n, "/") {
			_ = os.MkdirAll(p, 0o755)
		} else if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return share
}

func srFind(t *testing.T, h *Hub, find func(context.Context, *srAsk, func(srFound)) error, q string) srFound {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	var last srFound
	if err := find(ctx, newAsk(q, srFew, nil), func(f srFound) { last = f }); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return last
}

func srNamesOf(f srFound) (out []string) {
	for _, h := range f.hits {
		out = append(out, h.Title.Text)
	}
	return out
}

func TestSearchFiles(t *testing.T) {
	share := srShare(t, "Bills/2026/DEWA May 2026.pdf", "Bills/2026/MyInvoice2026.pdf", "Bills/2025/DEWA May 2025.pdf", "Photos/dewa.jpg", "Photos/Café/été.png",
		"أوراق/فاتورة الكهرباء.pdf", ".s71-trash/ab/DEWA May 2026.pdf", "Films/.hidden dewa.mkv", "DEWA/", "Music/song #1 50% a?b.mp3", "Bills/2026/notes.txt")
	h := testHub(t)
	n := h.search.names
	check := func(q string, want ...string) srFound {
		t.Helper()
		f := srFind(t, h, n.find, q)
		if got := srNamesOf(f); !slices.Equal(got, want) {
			t.Fatalf("%q found %q, not %q", q, got, want)
		}
		return f
	}
	check("dewa", "DEWA", "dewa.jpg", "DEWA May 2025.pdf", "DEWA May 2026.pdf") // the folder first, then the shortest way there
	check("dewa 2026", "DEWA May 2026.pdf")
	check("bills dewa 2025", "DEWA May 2025.pdf") // a folder's name counts too
	check("bills", "Bills")                       // but not every file in it
	check("invoice", "MyInvoice2026.pdf")         // in the middle of a word
	check("cafe ete", "été.png")
	check("كهربا", "فاتورة الكهرباء.pdf")
	check("hidden")
	check("nothing like it")
	check("  ")

	f := check("song", "song #1 50% a?b.mp3")
	if got := f.hits[0].Go; got != "/app/shelf/#/Music?sel=song%20%231%2050%25%20a%3Fb.mp3" {
		t.Fatal(got)
	}
	f = check("dewa jpg", "dewa.jpg")
	if x := f.hits[0]; !strings.HasPrefix(x.Pic, "/app/shelf/api/thumb?p=%2FPhotos%2Fdewa.jpg&v=") || x.Sub != "Photos · 1 B" || x.Day == "" || len(x.Title.Bold) != 2 {
		t.Fatalf("%+v", x)
	}
	if x := check("films", "Films").hits[0]; x.Go != "/app/shelf/#/Films" || x.Icon != "folder" || x.Sub != "Shelf" {
		t.Fatalf("%+v", x)
	}

	// What was deleted since goes, and a new file shows once the names are older than a little while.
	if err := os.Remove(filepath.Join(share, "Photos", "dewa.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, "Photos", "dewa bill.jpg"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	check("dewa", "DEWA", "DEWA May 2025.pdf", "DEWA May 2026.pdf")
	n.mu.Lock()
	n.at = time.Now().Add(-2 * srFresh)
	n.mu.Unlock()
	check("dewa", "DEWA", "dewa bill.jpg", "DEWA May 2025.pdf", "DEWA May 2026.pdf")

	// Nobody searches any more: the names go out of memory.
	n.mu.Lock()
	n.used = time.Now().Add(-2 * srKeep)
	n.mu.Unlock()
	n.drop()
	if n.list != nil {
		t.Fatal("the names stay in memory")
	}
}

// With a great many files it still has to be quick, letter by letter.
func TestSearchManyFiles(t *testing.T) {
	h := testHub(t)
	srShare(t)
	n := h.search.names
	for i := range 300_000 {
		rel := fmt.Sprintf("Media/Shows/Series %d/Season %d/Episode %d.mkv", i/200, i/20%10, i)
		n.list = append(n.list, srFile{rel: rel, low: foldText(rel)})
	}
	n.root, n.at = h.shelfRoot(), time.Now()
	from := time.Now()
	f := srFind(t, h, n.find, "episode 77")
	if took := time.Since(from); took > 3*time.Second {
		t.Fatalf("it took %v", took)
	}
	t.Logf("%d of 300,000 names in %v", f.all, time.Since(from))
}

func TestSearchEverything(t *testing.T) {
	srShare(t, "Bills/DEWA May.pdf", "Bills/other.txt")
	e, owner, app := plEnv(t)
	h := e.h
	h.clip = newClipboard(h)
	h.search.routes(e.mux)
	h.links.routes(e.mux)
	h.timeline.routes(e.mux)
	do := func(method, path string, body any) map[string]any {
		t.Helper()
		code, v, _ := e.call(owner, method, path, body)
		if code >= 300 {
			t.Fatalf("%s %s: %d %v", method, path, code, v)
		}
		return v
	}
	do("POST", "/api/places", map[string]any{"name": "DEWA office", "address": "Al Quoz, Dubai", "about": "Ask for the blue form", "lat": 25.13, "lon": 55.24})
	h.links.mu.Lock()
	h.links.d.Links = append(h.links.d.Links, &shortLink{Slug: "pay", Title: "Pay DEWA", Target: "https://example.com/pay"}, &shortLink{Slug: "odd", Title: "Odd DEWA", Target: "javascript:alert(1)"})
	h.links.d.Items = append(h.links.d.Items, &rssItem{Feed: "https://example.com/feed", Title: "News of the day", Summary: "What DEWA says about summer", Link: "https://example.com/news"})
	h.links.mu.Unlock()
	h.timeline.mu.Lock()
	h.timeline.places = append(h.timeline.places, &tlPlace{ID: "a", Name: "DEWA office"}, &tlPlace{ID: "b", Name: "Dewa gym"})
	h.timeline.mu.Unlock()
	for _, c := range [][2]string{{"the DEWA account is 12345", "text"}, {"Your DEWA code is 445566", "otp"}} {
		if _, _, err := h.clip.Add(owner, c[0], "typed", c[1], ""); err != nil {
			t.Fatal(err)
		}
	}
	// Flowchat, which keeps the notes and the chats
	var mu sync.Mutex
	var asked []string
	fc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		if r.Header.Get("X-S71-Hub") != h.cfg.Secret || r.URL.Query().Get("q") != "dewa" {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/api/find" {
			_, _ = io.WriteString(w, `{"all":7,"hits":[{"id":"m1","kind":"text","text":"paid dewa today","ts":1766700000000,"device":"PC"},{"id":"n1","kind":"note","title":"Dewa login","text":"number 77","ts":1766700000000,"device":"PC"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"hits":[{"p":"Home/Bills & more.md","x":"…call dewa about it","n":3}],"words":["dewa"]}`)
	}))
	defer fc.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(fc.URL, "http://"))
	h.apps.Get("flowchat").def.Port, _ = strconv.Atoi(port)

	search := func(q string) ([]string, map[string]srLine) {
		t.Helper()
		_, _, w := e.call(owner, "GET", "/api/search?"+q, nil)
		if w.Code != 200 || w.Header().Get("X-Accel-Buffering") != "no" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return srRead(t, w.Body)
	}
	parts, got := search("q=dewa")
	if !slices.Contains(parts, "files") || !slices.Contains(parts, placesApp) || slices.Contains(parts, "dialdeck") || slices.Contains(parts, vaultApp) {
		t.Fatal(parts)
	}
	for id, want := range map[string][]string{
		"files": {"DEWA May.pdf"}, placesApp: {"DEWA office", "Dewa gym"}, "links": {"Pay DEWA", "Odd DEWA"}, "reader": {"News of the day"},
		"clipboard": {"the DEWA account is 12345"}, "notes": {"Bills & more"}, "flowchat": {"paid dewa today", "Dewa login"},
	} {
		l := got[id]
		if g := srTitles(l); l.Error != "" || !slices.Equal(g, want) {
			t.Errorf("%s: %q %s, not %q", id, g, l.Error, want)
		}
	}
	if x := got["notes"].Hits[0]; x.Go != "/app/flowchat/notes/#Home/Bills%20%26%20more.md" || x.App != notesApp || x.Text == nil || x.Text.Text != "call dewa about it" || len(x.Text.Bold) != 1 {
		t.Errorf("%+v %+v", x, x.Text)
	}
	if x := got["flowchat"]; x.All != 7 || x.Hits[0].Go != "/app/flowchat/#msg-m1" || x.Hits[1].Go != "/app/flowchat/#note-n1" {
		t.Errorf("%+v", x)
	}
	if x := got["links"].Hits; x[0].Open != "https://example.com/pay" || x[1].Open != "" {
		t.Errorf("only web pages may open: %+v", x)
	}
	if _, got = search("q=blue+dewa"); len(got[placesApp].Hits) != 1 || got[placesApp].Near || got[placesApp].Hits[0].Text.Text != "Ask for the blue form" {
		t.Errorf("%+v", got[placesApp])
	}
	if _, got = search("q=dewaa+offise"); len(got[placesApp].Hits) != 1 || !got[placesApp].Near {
		t.Errorf("a typing mistake: %+v", got[placesApp])
	}
	if _, got = search("q=445566"); len(got["clipboard"].Hits) != 0 {
		t.Error("one-time codes are never found")
	}
	if parts, got = search("q=dewa&part=files"); !slices.Equal(parts, []string{"files"}) || len(got) != 1 {
		t.Error(parts, got)
	}
	asked = nil
	if _, got = search("q=+"); len(got) != 0 || asked != nil {
		t.Error("nothing was asked, yet:", got, asked)
	}
	if code, _, _ := e.call(app, "GET", "/api/search?q=dewa", nil); code != http.StatusForbidden {
		t.Errorf("an app's token may search: %d", code)
	}
	// One part that fails leaves the rest alone.
	fc.Close()
	if _, got = search("q=dewa"); got["notes"].Error == "" || len(got["files"].Hits) != 1 {
		t.Errorf("%+v", got)
	}
	// What the assistant says
	out, err := aiFind(context.Background(), h, aiArgs{"words": "dewa"})
	if err != nil || !strings.Contains(out, "**Places** (2)\n- DEWA office: Al Quoz, Dubai\n") || strings.Contains(out, "blue form") || strings.Contains(out, "445566") {
		t.Error(out, err)
	}
	if out, _ = aiFind(context.Background(), h, aiArgs{"words": "zzzz qqqq"}); out != "Nothing has “zzzz qqqq”." {
		t.Error(out)
	}
	// The phone app's menu
	r := httptest.NewRequest("GET", "/", nil)
	if m := searchFirst(r, []MenuItem{{ID: "shelf"}}); len(m) != 1 {
		t.Error(m)
	}
	r.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 16) S71HubApp/2.7")
	if m := searchFirst(r, []MenuItem{{ID: "shelf"}}); len(m) != 2 || m[0].ID != "search" {
		t.Error(m)
	}
}

func TestSearchCalendarAndContacts(t *testing.T) {
	h, _, api := calEnv(t)
	calOn(t, h)
	for kind, name := range map[string]string{"calendar": "Home", "contacts": "People"} {
		if code, v := api("POST", "/api/calendars/items", map[string]string{"kind": kind, "name": name}); code != 200 {
			t.Fatal(code, v)
		}
	}
	c := h.calendars
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	items, err := c.items(ctx)
	if err != nil {
		t.Fatal(err)
	}
	where := map[string]string{}
	for _, it := range items {
		where[it.Kind] = filepath.Join(c.dir, "data", "collection-root", c.owner, it.ID)
	}
	if len(where) != 2 {
		t.Fatalf("%+v", items)
	}
	put := func(kind, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(where[kind], name), []byte(strings.ReplaceAll(text, "\n", "\r\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	soon, past := time.Now().AddDate(0, 0, 9), time.Now().AddDate(-2, 0, 0)
	event := func(uid, name, day, more string) string {
		return "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//x//x//EN\nBEGIN:VEVENT\nUID:" + uid + "\nDTSTAMP:20260101T000000Z\nDTSTART;VALUE=DATE:" + day + "\nSUMMARY:" + name + "\n" + more + "BEGIN:VALARM\nACTION:DISPLAY\nDESCRIPTION:Ring the secret bell\nTRIGGER:-PT15M\nEND:VALARM\nEND:VEVENT\nEND:VCALENDAR\n"
	}
	put("calendar", "a.ics", event("a", "Dentist", past.Format("20060102"), "LOCATION:Old clinic\\, Deira\n"))
	put("calendar", "b.ics", event("b", "Dentist again", soon.Format("20060102"), "DESCRIPTION:Bring the X-ray\\nand the card\n"))
	put("calendar", "c.ics", "BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//x//x//EN\nBEGIN:VTODO\nUID:c\nDTSTAMP:20260101T000000Z\nSUMMARY:Call the dentist\nSTATUS:COMPLETED\nEND:VTODO\nEND:VCALENDAR\n")
	put("contacts", "p q.vcf", "BEGIN:VCARD\nVERSION:3.0\nUID:p\nFN:Dr. Médina\nN:Médina;;;;\nORG:Bright Teeth;Front desk\nTEL;TYPE=WORK:+971 50 123 4567\nEMAIL:desk@example.com\nNOTE:Speaks Arabic\nPHOTO;ENCODING=b;TYPE=JPEG:QUJD\nEND:VCARD\n")
	put("contacts", "g.vcf", "BEGIN:VCARD\nVERSION:3.0\nUID:g\nFN:Medina friends\nX-ADDRESSBOOKSERVER-KIND:group\nEND:VCARD\n")

	f := srFind(t, h, h.search.calendar, "dentist")
	if got := srNamesOf(f); !slices.Equal(got, []string{"Dentist again", "Dentist", "Call the dentist"}) { // what's to come first
		t.Fatal(got)
	}
	if x := f.hits[0]; x.Go != "#/calendars/"+soon.Format(time.DateOnly) || x.Day != soon.Format(time.DateOnly) {
		t.Errorf("%+v", x)
	}
	if x := f.hits[2]; x.Go != "#/calendars/tasks" || !strings.HasSuffix(x.Sub, "Task, done") {
		t.Errorf("%+v", x)
	}
	if f = srFind(t, h, h.search.calendar, "deira"); len(f.hits) != 1 || f.hits[0].Text == nil || f.hits[0].Text.Text != "Old clinic, Deira" {
		t.Errorf("%+v", f.hits)
	}
	if f = srFind(t, h, h.search.calendar, "secret bell"); len(f.hits) != 0 {
		t.Errorf("a reminder's text isn't the event's: %+v", f.hits)
	}
	for _, q := range []string{"medina", "bright teeth", "0501234567", "+971501234567", "050 123", "00971 50 123 4567", "desk@example.com", "speaks arabic", "١٢٣٤٥٦٧"} {
		if f = srFind(t, h, h.search.contacts, q); len(f.hits) != 1 || f.hits[0].Title.Text != "Dr. Médina" {
			t.Errorf("%s: %+v", q, f.hits)
		}
	}
	if x := f.hits; len(x) == 1 && (!strings.HasSuffix(x[0].Go, "/p%20q.vcf") || !strings.HasPrefix(x[0].Go, "#/calendars/contacts/") || x[0].Copy != "+971 50 123 4567" || x[0].Sub != "Bright Teeth Front desk · +971 50 123 4567 · desk@example.com") {
		t.Errorf("%+v", x[0])
	}
	// a changed event is read again
	put("calendar", "a.ics", event("a", "Barber", past.Format("20060102"), ""))
	if f = srFind(t, h, h.search.calendar, "barber"); len(f.hits) != 1 {
		t.Errorf("%+v", f.hits)
	}
}

// Everybody finds only what is theirs.
func TestSearchOfOthers(t *testing.T) {
	srShare(t)
	_, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	_, key := c.invite(owner, "sara", placesApp, "links")
	sara := c.join(key, "saras own password 1")
	ask := func(who *http.Cookie, q string) (parts []string, names []string) {
		t.Helper()
		w, _ := loginDo(t, mux, loginCall{method: "GET", path: "/api/search?q=" + q, cookie: who, ip: "192.168.1.30"})
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		parts, got := srRead(t, w.Body)
		for _, l := range got {
			names = append(names, srTitles(l)...)
		}
		slices.Sort(names)
		return parts, names
	}
	for who, name := range map[*http.Cookie]string{owner: "Secret beach", sara: "Secret garden"} {
		if code, v := c.do(who, "POST", "/api/places", map[string]any{"name": name, "lat": 25.1, "lon": 55.2}); code >= 300 {
			t.Fatal(code, v)
		}
	}
	if parts, names := ask(sara, "secret"); !slices.Equal(names, []string{"Secret garden"}) || !slices.Equal(parts, []string{placesApp, "links", "reader"}) {
		t.Fatal(parts, names)
	}
	if parts, names := ask(owner, "secret"); !slices.Contains(names, "Secret beach") || slices.Contains(names, "Secret garden") {
		t.Fatal(parts, names)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "GET", path: "/api/search?q=secret", ip: "192.168.1.30"}); w.Code != http.StatusUnauthorized {
		t.Fatal("without a sign-in:", w.Code)
	}
}
