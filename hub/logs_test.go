package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLogRedaction(t *testing.T) {
	l := newLogs(io.Discard)
	l.Secrets("hunter2-hub-pass", "UNRAIDKEY123456")
	for in, bad := range map[string]string{
		"login with hunter2-hub-pass failed":           "hunter2",
		"x-api-key: UNRAIDKEY123456":                   "UNRAIDKEY",
		"GET /api?password=letmein123&x=1":             "letmein123",
		`{"apiKey":"abcdef0123456789"}`:                "abcdef0123",
		"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.x": "eyJhbGci",
		"fetch https://admin:s3cret@nas.example.com/x": "s3cret",
		"token=0123456789abcdef":                       "0123456789",
	} {
		l.Add("t", "info", in)
		got := l.Find(LogQuery{Limit: 1})[0].Msg
		if strings.Contains(got, bad) || !strings.Contains(got, "•••") {
			t.Errorf("%q -> %q still shows %q", in, got, bad)
		}
	}
	l.Add("t", "info", "sign-in failed: wrong password")
	if got := l.Find(LogQuery{Limit: 1})[0].Msg; got != "sign-in failed: wrong password" {
		t.Errorf("ordinary words were masked: %q", got)
	}
}

func TestLogClassifyAndLevels(t *testing.T) {
	l := newLogs(io.Discard)
	lg := log.New(l, "", 0)
	lg.Printf("[shelf] serving /data on 127.0.0.1:47802")
	lg.Printf("firewall: country database update failed: timeout")
	lg.Printf("backup saved: full-2026.zip")
	lg.Printf("something plain")
	lg.Printf("[flowchat] Warning: the generated password is saved in the data folder")
	got := l.Find(LogQuery{})
	want := [][2]string{{"shelf", "info"}, {"firewall", "error"}, {"backup", "info"}, {"hub", "info"}, {"flowchat", "warn"}}
	if len(got) != len(want) {
		t.Fatalf("got %d entries: %+v", len(got), got)
	}
	for i, w := range want {
		if got[i].Src != w[0] || got[i].Lvl != w[1] {
			t.Errorf("%q: got %s/%s, want %s/%s", got[i].Msg, got[i].Src, got[i].Lvl, w[0], w[1])
		}
	}
	if got[1].Msg != "country database update failed: timeout" {
		t.Errorf("prefix kept: %q", got[1].Msg)
	}
	for s, want := range map[string]string{"level=warn msg=x": "warn", "[ERROR] boom": "error", "INFO all good": "info", "DEBUG tick": "debug", "connection refused": "error"} {
		if g := guessLevel(s); g != want {
			t.Errorf("guessLevel(%q) = %s, want %s", s, g, want)
		}
	}
	// filters
	if n := len(l.Find(LogQuery{Min: "warn"})); n != 2 {
		t.Errorf("warn and up: %d", n)
	}
	if n := len(l.Find(LogQuery{Srcs: []string{"shelf", "backup"}})); n != 2 {
		t.Errorf("two sources: %d", n)
	}
	if n := len(l.Find(LogQuery{Text: "DATABASE timeout"})); n != 1 {
		t.Errorf("search: %d", n)
	}
	// debug entries only when detailed logging is on
	l.Debugf("http", "GET / 200")
	if n := len(l.Find(LogQuery{Srcs: []string{"http"}})); n != 0 {
		t.Error("debug kept while off")
	}
	l.debug.Store(true)
	l.Debugf("http", "GET / 200")
	if n := len(l.Find(LogQuery{Srcs: []string{"http"}})); n != 1 {
		t.Error("debug dropped while on")
	}
	// Once
	for i := 0; i < 5; i++ {
		l.Once("k", time.Hour, "x", "error", "down")
	}
	if n := len(l.Find(LogQuery{Srcs: []string{"x"}})); n != 1 {
		t.Errorf("Once logged %d times", n)
	}
}

func TestLogFileSurvivesRestartAndRotates(t *testing.T) {
	dir := t.TempDir()
	l := newLogs(io.Discard)
	l.Add("hub", "info", "before open") // start-up lines come before Open
	if err := l.Open(dir); err != nil {
		t.Fatal(err)
	}
	l.Add("shelf", "error", "it broke\nsecond line")
	l2 := newLogs(io.Discard)
	if err := l2.Open(dir); err != nil {
		t.Fatal(err)
	}
	got := l2.Find(LogQuery{})
	if len(got) != 2 || got[0].Msg != "before open" || got[1].Src != "shelf" || got[1].Lvl != "error" {
		t.Fatalf("after restart: %+v", got)
	}
	// rotation
	big := strings.Repeat("x", 1<<20)
	for i := 0; i < 12; i++ {
		l2.Add("hub", "info", big)
	}
	if _, err := os.Stat(filepath.Join(dir, "hub.1.log")); err != nil {
		t.Fatal("not rotated")
	}
	if st, _ := os.Stat(filepath.Join(dir, "hub.log")); st.Size() >= logFileMax {
		t.Fatal("hub.log kept growing")
	}
}

func TestUnraidLogsFromMount(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HUB_UNRAID_LOGS", root)
	os.MkdirAll(filepath.Join(root, "nginx"), 0o755)
	os.WriteFile(filepath.Join(root, "syslog"), []byte("Dec 21 03:00:01 Tower emhttpd: Spinning down disk 3\nDec 21 03:00:02 Tower kernel: BTRFS error (device loop2): bad tree block\nnext line, no time\n"), 0o644)
	os.WriteFile(filepath.Join(root, "nginx", "error.log"), []byte("2026/12/21 03:00:00 [error] 12#12: upstream timed out\n"), 0o644)
	os.WriteFile(filepath.Join(root, "wtmp"), []byte{0, 1, 2}, 0o644)
	os.WriteFile(filepath.Join(t.TempDir(), "outside"), []byte("secret"), 0o644)
	h := &Hub{guard: &Guard{}}
	files, src, err := h.unraidLogFiles(context.Background())
	if err != nil || src != "mount" {
		t.Fatal(src, err)
	}
	if len(files) != 2 || files[0].Name != "syslog" || files[1].Path != "/var/log/nginx/error.log" {
		t.Fatalf("files: %+v", files)
	}
	lines, err := h.unraidLogTail(context.Background(), "/var/log/syslog", 2)
	if err != nil || len(lines) != 2 || !strings.Contains(lines[0], "BTRFS") {
		t.Fatalf("tail: %v %v", lines, err)
	}
	for _, p := range []string{"/var/log/../../etc/passwd", "/var/log/wtmp", "/etc/shadow"} {
		if _, err := h.unraidLogTail(context.Background(), p, 10); err == nil {
			t.Errorf("%s was read", p)
		}
	}
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)
	e := parseUnraidLine("syslog", "Dec 21 03:00:02 Tower kernel: BTRFS error (device loop2): bad tree block", now)
	if e.T.Year() != 2026 || e.T.Hour() != 3 || e.Lvl != "error" || !strings.HasPrefix(e.Msg, "kernel: BTRFS") {
		t.Errorf("syslog line: %+v", e)
	}
	jan := time.Date(2027, 1, 2, 0, 0, 0, 0, time.Local)
	if e := parseUnraidLine("syslog", "Dec 31 23:59:59 Tower kernel: x", jan); e.T.Year() != 2026 {
		t.Errorf("December line read in January: %v", e.T)
	}
}

func TestLogsBundleAndRequestLog(t *testing.T) {
	h := testHub(t)
	L.Secrets("bundle-secret-value")
	L.Errorf("shelf", "used bundle-secret-value to sign in")
	root := t.TempDir()
	t.Setenv("HUB_UNRAID_LOGS", root)
	os.WriteFile(filepath.Join(root, "syslog"), []byte("Dec 21 03:00:01 Tower sshd: password=hunter2 accepted\n"), 0o644)
	t.Setenv("NOTIFY_WEBHOOK", "https://discord.example.com/api/webhooks/1/zzhooksecretzz")
	t.Setenv("ENABLE_SHELF", "true")
	var b bytes.Buffer
	h.writeBundle(context.Background(), &b)
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, f := range z.File {
		rc, _ := f.Open()
		c, _ := io.ReadAll(rc)
		names[f.Name] = string(c)
	}
	for _, n := range []string{"README.txt", "hub/state.json", "unraid/syslog", "unraid/_files.txt"} {
		if _, ok := names[n]; !ok {
			t.Errorf("bundle has no %s (has %v)", n, keys(names))
		}
	}
	for n, c := range names {
		if strings.Contains(c, "bundle-secret-value") || strings.Contains(c, "hunter2") || strings.Contains(c, "zzhooksecretzz") {
			t.Errorf("%s shows a secret", n)
		}
	}

	if !strings.Contains(names["hub/state.json"], `"ENABLE_SHELF=true"`) || !strings.Contains(names["hub/state.json"], `"NOTIFY_WEBHOOK"`) {
		t.Error("state.json should show harmless values, and other settings by name")
	}

	// the request log: errors always, everything when detailed logging is on
	hd := requestLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boom" {
			http.Error(w, "no", 500)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	before := len(L.Find(LogQuery{Srcs: []string{"http"}, Limit: 20000}))
	hd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/boom?token=abc", nil))
	hd.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/fine", nil))
	got := L.Find(LogQuery{Srcs: []string{"http"}, Limit: 20000})[before:]
	if len(got) != 1 || got[0].Lvl != "error" || !strings.Contains(got[0].Msg, "GET /boom 500") || strings.Contains(got[0].Msg, "token") {
		t.Fatalf("request log: %+v", got)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func testHub(t testing.TB) *Hub {
	t.Helper()
	dir := t.TempDir()
	st, err := openStore(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{User: "admin", Password: "testpass123", ConfigDir: dir, BackupDir: dir, AppsDir: dir}
	h := &Hub{cfg: cfg, store: st, guard: &Guard{}}
	h.apps = newSupervisor(cfg)
	h.dialdeck = newDialDeck(h)
	h.downloads = newDownloads(h)
	h.podcasts = newPodcasts(h)
	h.office = newOffice(h)
	h.pdfcraft = newPDFCraft(h)
	h.arrdeck = newArrDeck(h)
	h.pihole = newPihole(h)
	h.mail = newMail(h)
	h.browser = newBrowser(h)
	h.offsite = newOffsite(h)
	h.drop = newDrop(h)
	h.apk = newApkClean(h)
	h.torrents = newTorrents(h)
	h.links = newLinks(h)
	h.timeline = newTimeline(h)
	h.places = newPlaces(h)
	h.documents = newDocuments(h)
	h.homenet = newHomeNet(h)
	h.search = newOneSearch(h)
	h.photos = newPhotos(h)
	h.pctools = newPCTools(h)
	h.phoneApps = newPhoneApps(h)
	h.phones = newPhones(h)
	h.dns = newPhoneDNS(h, t.TempDir())
	h.syncServer = newSyncServer(h)
	h.calendars = newCalendars(h)
	h.vault = newVault(h)
	return h
}
