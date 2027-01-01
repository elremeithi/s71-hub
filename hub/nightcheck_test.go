package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// checkEnv is a whole hub that listens, as outside tests, with an Unraid that says what's in say.
type checkEnv struct {
	t     *testing.T
	h     *Hub
	owner *http.Cookie
	c     pplCase
	told  []string // the notifications sent
	calls []string // what Unraid was asked to change
	say   map[string]string
}

func newCheckEnv(t *testing.T) *checkEnv {
	t.Helper()
	e := &checkEnv{t: t, say: map[string]string{
		"array": `{"array":{"state":"STARTED","capacity":{"kilobytes":{"free":"4000000000","used":"6000000000","total":"10000000000"}},
			"parities":[{"name":"parity","status":"DISK_OK","numErrors":0}],"disks":[{"name":"disk1","status":"DISK_OK","temp":33,"warning":45,"critical":55,"numErrors":0}],
			"caches":[{"name":"cache","status":"DISK_OK","fsSize":1000,"fsUsed":400}]}}`,
		"parityHistory": `{"parityHistory":[{"date":"` + time.Now().Add(-20*24*time.Hour).Format(time.RFC3339) + `","status":"OK","errors":0}]}`,
		"docker":        `{"docker":{"containers":[{"id":"1","names":["/plex"],"state":"RUNNING","status":"Up 3 days (healthy)","autoStart":true},{"id":"2","names":["/old"],"state":"EXITED","status":"Exited (0) 2 weeks ago","autoStart":false}]}}`,
		"upsDevices":    `{"upsDevices":[]}`,
	}}
	unraid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Query string }
		_ = json.NewDecoder(r.Body).Decode(&q)
		if strings.HasPrefix(strings.TrimSpace(q.Query), "mutation") {
			e.calls = append(e.calls, q.Query)
		}
		for k, v := range e.say {
			if strings.HasPrefix(strings.TrimLeft(strings.TrimPrefix(strings.TrimSpace(q.Query), "query"), " {"), k) {
				fmt.Fprintf(w, `{"data":%s}`, v)
				return
			}
		}
		_, _ = io.WriteString(w, `{"data":{}}`)
	}))
	t.Cleanup(unraid.Close)
	h, _, _, _, _ := approvalEnv(t)
	h.cfg.BackupDir = t.TempDir()
	h.nginx = newNginx(h)
	h, mux, owner := pplHub(t, h)
	h.guard.url, h.guard.key = unraid.URL, "k"
	e.h, e.owner, e.c = h, owner, pplCase{t, mux}
	h.check.wait, h.check.from = 0, time.Now()
	h.check.tell = func(importance, subject, text string) error {
		e.told = append(e.told, importance+": "+subject+"\n"+text)
		return nil
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h.cfg.Listen = strings.TrimPrefix(srv.URL, "http://")
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(outside.Close)
	old := checkClock
	checkClock = outside.URL
	t.Cleanup(func() { checkClock = old })
	e.backup("s71-hub-full-20260101-000000.zip", time.Now().Add(-5*time.Hour))
	if err := h.store.Update(func(s *State) error {
		s.Backup.Nightly, s.Backup.At = true, "03:00"
		s.Off = []string{} // everything the image switches on
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *checkEnv) backup(name string, at time.Time) string {
	e.t.Helper()
	p := filepath.Join(e.h.cfg.BackupDir, name)
	f, err := os.Create(p)
	if err != nil {
		e.t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, _ := z.Create("backup-info.json")
	_ = json.NewEncoder(w).Encode(BackupInfo{Format: 1, App: "s71-hub", Kind: "full", Created: at})
	w, _ = z.Create("config/hub/state.json")
	_, _ = w.Write([]byte(strings.Repeat("{}\n", 2000)))
	if err := errors.Join(z.Close(), f.Close(), os.Chtimes(p, at, at)); err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *checkEnv) round() map[string]CheckItem {
	e.t.Helper()
	r, err := e.h.check.round(context.Background(), "night")
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]CheckItem{}
	for _, i := range r.Items {
		if _, twice := out[i.ID]; twice {
			e.t.Errorf("two findings are called %s", i.ID)
		}
		if i.Text == "" || i.Name == "" {
			e.t.Errorf("an unfinished finding: %+v", i)
		}
		out[i.ID] = i
	}
	return out
}

func (e *checkEnv) want(got map[string]CheckItem, id, state, words string) {
	e.t.Helper()
	if i, ok := got[id]; !ok || i.State != state || !strings.Contains(i.Text+"\n"+i.More, words) {
		e.t.Errorf("%s: want %s with %q, got %+v", id, state, words, i)
	}
}

// snapshot is what's in a folder: names, sizes, content.
func snapshot(t *testing.T, dir string, skip ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || slices.Contains(skip, d.Name()) {
			return nil
		}
		b, _ := os.ReadFile(p)
		out[strings.TrimPrefix(p, dir)] = string(b)
		return nil
	})
	return out
}

func TestNightCheckOfAHealthyHub(t *testing.T) {
	e := newCheckEnv(t)
	settings := e.h.store.Get()
	files := snapshot(t, e.h.cfg.ConfigDir, "state.json", "nightcheck.json", "sessions.json")
	got := e.round()
	for id, i := range got {
		// the apps' own programs don't run in this test, so they're the only thing that may be broken
		if i.found() && !strings.HasPrefix(id, "app-") {
			t.Errorf("%s: %+v", id, i)
		}
	}
	for _, id := range []string{"storage", "pages", "doors", "clock", "unraid", "containers", "backup", "page-home", "page-people", "page-backups", "page-reader", "page-timeline", "log"} {
		e.want(got, id, "ok", "")
	}
	// It only looks. Nothing of the hub's is changed but its own notes, and Unraid isn't told to do anything.
	now := e.h.store.Get()
	now.Check, settings.Check = CheckState{}, CheckState{}
	if a, b := string(mustJSON(settings)), string(mustJSON(now)); a != b {
		t.Errorf("the check changed the settings:\n%s\n%s", a, b)
	}
	for p, was := range files {
		if b, err := os.ReadFile(e.h.cfg.ConfigDir + p); err != nil || string(b) != was {
			t.Errorf("the check changed %s: %v", p, err)
		}
	}
	for p := range snapshot(t, e.h.cfg.ConfigDir, "state.json", "nightcheck.json", "sessions.json") {
		if _, was := files[p]; !was && !strings.Contains(p, "/logs/") {
			t.Errorf("the check left %s behind", p)
		}
	}
	if len(e.calls) > 0 {
		t.Errorf("the check asked Unraid for changes: %q", e.calls)
	}
	if e.h.store.Get().Approvals.Days != nil {
		t.Error("the check counts as you being up")
	}
}

func TestNightCheckUPSReplacementNoticePreference(t *testing.T) {
	e := newCheckEnv(t)
	e.say["upsDevices"] = `{"upsDevices":[{"status":"REPLACEBATT","battery":{"chargeLevel":100}}]}`
	got := e.round()
	if strings.Contains(strings.ToLower(got["ups"].Text), "replac") || got["ups"].State == "bad" {
		t.Fatalf("disabled advisory: %+v", got["ups"])
	}
	e.h.homenet.mu.Lock()
	e.h.homenet.st.Settings.UPSReplaceNotice = true
	e.h.homenet.mu.Unlock()
	got = e.round()
	e.want(got, "ups", "warn", "replace-battery flag")
	e.h.homenet.mu.Lock()
	e.h.homenet.st.Settings.UPSReplaceNotice = false
	e.h.homenet.mu.Unlock()
	e.say["upsDevices"] = `{"upsDevices":[{"status":"ONBATT REPLACEBATT","battery":{"chargeLevel":20}}]}`
	got = e.round()
	e.want(got, "ups", "bad", "runs on the UPS's battery")
}

func TestNightCheckFindsWhatsBroken(t *testing.T) {
	e := newCheckEnv(t)
	arr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("X-Api-Key") != "right":
			w.WriteHeader(401)
		case strings.HasSuffix(r.URL.Path, "/health"):
			_, _ = io.WriteString(w, `[{"source":"IndexerStatusCheck","type":"warning","message":"Indexers unavailable due to failures: Tracker"},{"source":"UpdateCheck","type":"notice","message":"New update"}]`)
		default:
			_, _ = io.WriteString(w, `{"appName":"Radarr","version":"5"}`)
		}
	}))
	defer arr.Close()
	e.h.arrdeck.mu.Lock()
	e.h.arrdeck.srv = []ArrServer{{ID: "s1", Name: "Home", Radarr: &ArrConn{URL: arr.URL, Key: "right"}, Sonarr: &ArrConn{URL: arr.URL, Key: "wrong-key-123"}}}
	if err := e.h.arrdeck.saveLocked(); err != nil {
		t.Fatal(err)
	}
	e.h.arrdeck.mu.Unlock()
	for _, id := range []string{"arrdeck", "shelf"} {
		e.h.apps.Get(id).def.on.Store(true) // on, but nothing runs in this test
	}
	hole := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer hole.Close()
	e.say["array"] = `{"array":{"state":"STARTED","capacity":{"kilobytes":{"free":"100","used":"9900","total":"10000"}},
		"parities":[{"name":"parity","status":"DISK_DSBL"}],"disks":[{"name":"disk1","status":"DISK_OK","numErrors":7},{"name":"disk2","status":"DISK_OK","temp":61,"critical":55}],"caches":[{"name":"cache","fsSize":1000,"fsUsed":985}]}}`
	e.say["parityHistory"] = `{"parityHistory":[{"date":"2020-01-01T00:00:00Z","errors":0}]}`
	e.say["docker"] = `{"docker":{"containers":[{"id":"1","names":["/plex"],"state":"RUNNING","status":"Up 3 days (unhealthy)","autoStart":true},{"id":"2","names":["/db"],"state":"EXITED","status":"Exited (137) 1 hour ago","autoStart":true},{"id":"3","names":["/loop"],"state":"RESTARTING","status":"Restarting (1) 5 seconds ago","autoStart":true}]}}`
	e.say["upsDevices"] = `{"upsDevices":[{"status":"ONBATT","battery":{"chargeLevel":60}}]}`
	if err := e.h.store.Update(func(s *State) error { s.Pihole = PiholeState{URL: hole.URL, Password: "x"}; return nil }); err != nil {
		t.Fatal(err)
	}
	e.h.links.mu.Lock()
	e.h.links.d.Feeds = append(e.h.links.d.Feeds, &rssFeed{URL: "https://news.example.com/feed", Title: "News", Added: time.Now().Add(-30 * 24 * time.Hour), Fetched: time.Now().Add(-9 * 24 * time.Hour), Error: "404 Not Found"})
	e.h.links.mu.Unlock()
	// the only backup is old, and cut off in the middle
	old := time.Now().Add(-5 * 24 * time.Hour)
	p := e.backup("s71-hub-full-20260101-000000.zip", old)
	b, _ := os.ReadFile(p)
	copy(b[len(b)/3:], "damaged damaged damaged")
	if err := errors.Join(os.WriteFile(p, b, 0o600), os.Chtimes(p, old, old)); err != nil {
		t.Fatal(err)
	}
	L.Errorf("backup", "something with password=hunter22 went wrong 17 times")
	time.Sleep(5 * time.Millisecond)
	got := e.round()
	for _, x := range [][3]string{
		{"unraid:disk-parity", "bad", "disabled"}, {"unraid:disk-disk1", "bad", "7 read or write errors"}, {"unraid:disk-disk2", "bad", "61"},
		{"unraid:space-cache", "bad", "98%"}, {"unraid:space", "warn", "99%"}, {"unraid:parity", "warn", "days ago"},
		{"containers:plex", "bad", "health check"}, {"containers:db", "warn", "stopped"}, {"containers:loop", "bad", "stopping and starting"},
		{"ups", "bad", "battery"}, {"backup:late", "bad", "5 days old"}, {"backup:damaged", "bad", "damaged"},
		{"pihole", "bad", "doesn't answer"}, {"movies:s1-sonarr", "bad", "refuses the API key"}, {"movies:s1-radarr-IndexerStatusCheck", "warn", "Indexers unavailable"},
		{"feeds:https://news.example.com/feed", "warn", "9 days"}, {"log:backup", "warn", "something with"}, {"app-shelf", "bad", "isn't running"},
	} {
		e.want(got, x[0], x[1], x[2])
	}
	for id, i := range got {
		if strings.Contains(id, "UpdateCheck") {
			t.Error("a notice of Radarr's is a finding")
		}
		if s := i.Text + i.More; strings.Contains(s, "hunter22") || strings.Contains(s, "wrong-key-123") {
			t.Errorf("a secret is in the report: %+v", i)
		}
	}
	r := e.h.check.last()
	text := r.text()
	for _, w := range []string{"[BROKEN] Container plex (containers:plex)", "Details: ", "RaidPilot " + hubVersion(), "Fine: "} {
		if !strings.Contains(text, w) {
			t.Errorf("%q isn't in the text to copy:\n%s", w, text)
		}
	}
	if f := r.findings(); f[0].State != "bad" || f[len(f)-1].State != "warn" {
		t.Error("broken things don't come first")
	}
	// the major parts are tried before the smaller ones
	part := 0
	for _, i := range r.Items {
		if i.Part < part {
			t.Fatalf("%s comes after smaller things", i.ID)
		}
		part = i.Part
	}
}

// Anything that opens without a sign-in is the worst there is, so make sure it would be seen.
func TestNightCheckSeesAnOpenDoor(t *testing.T) {
	e := newCheckEnv(t)
	inner := e.c.mux
	leaky := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/people" {
			_, _ = io.WriteString(w, `{"people":[]}`)
			return
		}
		if r.URL.Path == "/assets/nginx.js" {
			w.WriteHeader(500)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	defer leaky.Close()
	e.h.cfg.Listen = strings.TrimPrefix(leaky.URL, "http://")
	got := e.round()
	e.want(got, "doors", "bad", "/api/people")
	e.want(got, "pages", "bad", "/assets/nginx.js")
}

func TestNightCheckClockAndAddress(t *testing.T) {
	e := newCheckEnv(t)
	wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", time.Now().Add(5*time.Minute).UTC().Format(http.TimeFormat))
	}))
	defer wrong.Close()
	checkClock = wrong.URL
	hub := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer hub.Close()
	t.Setenv("HUB_PUBLIC_URL", hub.URL)
	got := e.round()
	e.want(got, "clock", "bad", "behind")
	e.want(got, "address", "bad", "isn't accepted")
	tr := checkHTTP.Transport.(*http.Transport)
	was := tr.TLSClientConfig
	defer func() { tr.TLSClientConfig = was }()
	tr.TLSClientConfig = hub.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	e.want(e.round(), "address", "ok", "more days")
}

func TestNightCheckTellsOnlyWhatsNew(t *testing.T) {
	e := newCheckEnv(t)
	n := e.h.check
	rep := func(at time.Time, ids ...string) *CheckReport {
		r := &CheckReport{Start: at}
		for _, id := range ids {
			r.Items = append(r.Items, CheckItem{ID: id, Name: id, State: map[bool]string{true: "bad", false: "warn"}[strings.HasPrefix(id, "b")], Text: "broken"})
		}
		return r
	}
	day := time.Now()
	next := func(want int, ids ...string) {
		t.Helper()
		n.report(rep(day, ids...))
		if len(e.told) != want {
			t.Fatalf("after %v: %d notifications, want %d: %q", ids, len(e.told), want, e.told)
		}
		day = day.Add(24 * time.Hour)
	}
	next(0)
	next(1, "b1", "w1")
	if !strings.HasPrefix(e.told[0], "ALERT: Nightly check: 1 broken, 1 to look at") {
		t.Errorf("%q", e.told[0])
	}
	next(1, "b1", "w1") // the same: not every night
	next(1, "b1")
	next(2, "b1") // still there after three days
	next(3, "b1", "w2")
	next(3)       // all well again
	next(4, "w2") // so this one is new
	if !strings.HasPrefix(e.told[3], "WARNING: Nightly check: 1 to look at") {
		t.Errorf("%q", e.told[3])
	}
	n.tell = func(string, string, string) error { return errors.New("Unraid is away") }
	next(4, "b9")
	n.tell = func(_, s, _ string) error { e.told = append(e.told, s); return nil }
	next(5, "b9") // it couldn't be sent, so the next night does
}

func TestCheckDue(t *testing.T) {
	loc := time.FixedZone("here", 4*3600)
	at := func(s string) time.Time {
		x, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	since := at("2026-12-01 12:00")
	for _, c := range []struct {
		name string
		st   CheckState
		now  string
		want bool
	}{
		{"just before midnight", CheckState{Since: since, Last: at("2026-12-24 00:00")}, "2026-12-24 23:59", false},
		{"midnight", CheckState{Since: since, Last: at("2026-12-24 00:00")}, "2026-12-25 00:00", true},
		{"once a night", CheckState{Since: since, Last: at("2026-12-25 00:00")}, "2026-12-25 00:01", false},
		{"the server was off at midnight", CheckState{Since: since, Last: at("2026-12-23 00:00")}, "2026-12-25 09:30", true},
		{"off", CheckState{Since: since, Off: true}, "2026-12-25 00:00", false},
		{"the first day", CheckState{Since: at("2026-12-25 15:00")}, "2026-12-25 15:01", false},
		{"the first night", CheckState{Since: at("2026-12-25 15:00")}, "2026-12-26 00:00", true},
		{"another time", CheckState{Since: since, At: "04:30", Last: at("2026-12-24 04:30")}, "2026-12-25 04:29", false},
		{"another time, reached", CheckState{Since: since, At: "04:30", Last: at("2026-12-24 04:30")}, "2026-12-25 04:30", true},
		{"a time that isn't one", CheckState{Since: since, At: "soon"}, "2026-12-25 04:30", false},
	} {
		if got := checkDue(c.st, at(c.now)); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// Every finding's button has to lead to a page there is.
func TestNightCheckLeadsSomewhere(t *testing.T) {
	e := newCheckEnv(t)
	js, err := webFS.ReadFile("web/assets/hub.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range e.h.check.checks() {
		kind, id, _ := strings.Cut(c.page, "/")
		if kind == "" {
			continue
		}
		want := "kind === '" + kind + "'"
		switch {
		case kind == "app":
			if e.h.apps.Get(id) == nil && id != notesApp { // a page of Flowchat's own
				t.Errorf("%s leads to an app there isn't: %s", c.id, id)
			}
			continue
		case kind == "settings" && id != "":
			want += " && id === '" + id + "'"
		}
		if !strings.Contains(string(js), want) {
			t.Errorf("%s leads to %q, which isn't a page", c.id, c.page)
		}
	}
}

// What the pages ask for has to be there: an address that was renamed would be reported every night.
func TestNightCheckAsksWhatPagesAsk(t *testing.T) {
	e := newCheckEnv(t)
	var js strings.Builder
	files, _ := filepath.Glob("web/assets/*.js")
	more, _ := filepath.Glob("../apps/arrdeck/web/*.js")
	arr, _ := filepath.Glob("web/arrdeck/*")
	for _, f := range slices.Concat(files, more, arr, []string{"../apps/flowchat/public/notes/notes.js"}) {
		b, _ := os.ReadFile(f)
		js.Write(b)
	}
	for _, p := range e.h.check.pageCalls() {
		path, _, _ := strings.Cut(p.path, "?")
		if !strings.Contains(js.String(), strings.TrimPrefix(strings.TrimPrefix(path, "/app/arrdeck"), "/app/flowchat")) {
			t.Errorf("no page asks for %s", path)
		}
	}
}

func TestNightCheckAPI(t *testing.T) {
	e := newCheckEnv(t)
	do := func(method, path string, body any) (int, map[string]any) { return e.c.do(e.owner, method, path, body) }
	if code, out := do("GET", "/api/checkup", nil); code != 200 || out["on"] != true || out["at"] != "00:00" {
		t.Fatalf("at first: %d %v", code, out)
	}
	if code, _ := do("PUT", "/api/checkup", map[string]any{"at": "25:00"}); code != 400 {
		t.Errorf("25:00 is taken: %d", code)
	}
	if code, out := do("PUT", "/api/checkup", map[string]any{"on": false, "at": "01:15"}); code != 200 || out["on"] != false || out["at"] != "01:15" {
		t.Errorf("switching off: %d %v", code, out)
	}
	if st := e.h.store.Get().Check; !st.Off || checkDue(st, time.Now().Add(48*time.Hour)) {
		t.Errorf("off, and still due: %+v", st)
	}
	e.say["docker"] = `{"docker":{"containers":[{"id":"1","names":["/db"],"state":"EXITED","status":"Exited (1) 1 hour ago","autoStart":true}]}}`
	if code, out := do("POST", "/api/checkup/run", nil); code != 200 {
		t.Fatalf("run: %d %v", code, out)
	}
	var out map[string]any
	for range 600 {
		if _, out = do("GET", "/api/checkup", nil); out["live"] == nil && len(out["reports"].([]any)) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	list := out["reports"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["by"] != "you" {
		t.Fatalf("reports: %v", list)
	}
	if len(e.told) > 0 {
		t.Error("a check you started yourself sent a notification")
	}
	id := list[0].(map[string]any)["id"].(string)
	_, one := do("GET", "/api/checkup/"+id, nil)
	if !strings.Contains(one["text"].(string), "[LOOK] Container db") {
		t.Errorf("%v", one["text"])
	}
	if code, _ := do("GET", "/api/checkup/nope", nil); code != 404 {
		t.Errorf("an unknown report: %d", code)
	}
	// ignoring one takes it off the list, now and the next time
	warn := func(o map[string]any) float64 { return o["reports"].([]any)[0].(map[string]any)["warn"].(float64) }
	before := warn(out)
	if _, out = do("PUT", "/api/checkup/ignore", map[string]any{"id": "containers:db", "ignore": true}); warn(out) != before-1 {
		t.Errorf("ignored, and still counted: %v, was %v", warn(out), before)
	}
	if i := e.round()["containers:db"]; !i.Muted || i.State != "warn" {
		t.Errorf("the next check: %+v", i)
	}
	if n := newNightCheck(e.h); len(n.list) != 2 {
		t.Errorf("%d reports kept, want 2", len(n.list))
	}
	// one at a time
	e.h.check.mu.Lock()
	e.h.check.live = &CheckReport{}
	e.h.check.mu.Unlock()
	if code, _ := do("POST", "/api/checkup/run", nil); code != 409 {
		t.Errorf("a second one at once: %d", code)
	}
	if _, err := e.h.check.round(context.Background(), "you"); !errors.Is(err, errCheckBusy) {
		t.Errorf("a second round: %v", err)
	}
}

// A check that breaks or hangs mustn't stop the rest.
func TestNightCheckGoesOn(t *testing.T) {
	e := newCheckEnv(t)
	n := e.h.check
	got := n.try(context.Background(), nightTest{1, "x", "X", "home", func(context.Context, *checkSheet) { panic("oh no") }})
	if len(got) != 1 || got[0].State != "bad" || !strings.Contains(got[0].More, "oh no") || got[0].Part != 1 {
		t.Errorf("%+v", got)
	}
	tries := 0
	got = n.try(context.Background(), nightTest{1, "x", "X", "home", func(_ context.Context, s *checkSheet) {
		if tries++; tries == 1 {
			s.bad("not yet", "")
			return
		}
		s.ok("there now")
	}})
	if tries != 2 || len(got) != 1 || got[0].State != "ok" {
		t.Errorf("after %d tries: %+v", tries, got)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	r, err := n.round(ctx, "you")
	if err != nil || r.Cut == "" || len(r.Items) > 0 {
		t.Errorf("stopped: %v %+v", err, r)
	}
}

// The mark that opens the hub's own pages to the check is no use to anybody outside, and in a person's
// own hub it opens nothing.
func TestOwnCheckIsOnlyInside(t *testing.T) {
	e := newCheckEnv(t)
	for _, hd := range []string{"X-S71-Check", "Owncheck", "User-Agent"} {
		req := httptest.NewRequest("GET", "/api/me", nil)
		req.Header.Set(hd, "RaidPilot-check")
		w := httptest.NewRecorder()
		e.c.mux.ServeHTTP(w, req)
		if w.Code != 401 {
			t.Errorf("%s: %d", hd, w.Code)
		}
	}
	req := httptest.NewRequest("GET", "/api/me", nil).WithContext(context.WithValue(context.Background(), ownCheck{}, true))
	if s := e.h.auth.Session(req); s == nil || s.App {
		t.Errorf("the owner's hub: %+v", s)
	}
	person := &Auth{signIns: e.h.auth.signIns, cfg: e.h.cfg, person: "p1"}
	if s := person.Session(req); s != nil {
		t.Errorf("a person's hub: %+v", s)
	}
}

func TestAINightCheck(t *testing.T) {
	e := newCheckEnv(t)
	out, err := aiNightCheck(context.Background(), e.h, aiArgs{})
	if err != nil || !strings.Contains(out, "No check has run yet") {
		t.Errorf("%q %v", out, err)
	}
	e.say["docker"] = `{"docker":{"containers":[{"id":"1","names":["/db"],"state":"EXITED","status":"Exited (1) 1 hour ago","autoStart":true}]}}`
	e.round()
	if out, err = aiNightCheck(context.Background(), e.h, aiArgs{}); err != nil || !strings.Contains(out, "LOOK AT Container db") || !strings.Contains(out, "nothing was repaired") {
		t.Errorf("%q %v", out, err)
	}
	if !slices.ContainsFunc(e.h.aiTools(), func(t *aiTool) bool { return t.Name == "nightly_check" && t.Level == "auto" }) {
		t.Error("the assistant doesn't have it")
	}
}
