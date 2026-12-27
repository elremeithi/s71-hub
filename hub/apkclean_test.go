package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var apkTestCookie string

type apkEnv struct {
	t   *testing.T
	h   *Hub
	c   *ApkClean
	mux *http.ServeMux
}

// newApkEnv has a stand-in for the Java program: a script that answers as the first line of the "app" says.
func newApkEnv(t *testing.T) *apkEnv {
	t.Helper()
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.cfg.PUID, h.cfg.PGID = os.Getuid(), os.Getgid()
	h.cfg.BackupDir = t.TempDir()
	tool := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(tool, []byte(`#!/bin/sh
echo "P 10 Opening it"
if [ "$1" = clean ]; then
  read -r key; [ "$key" = "-----BEGIN PRIVATE KEY-----" ] || exit 1
  [ -f list.json ] && [ -f in.apk ] || exit 1
  cat plan.json > "$6"; echo '{"calls":4,"functions":1,"addresses":12,"switches":9,"rights":1,"files":0,"left":0}' > report.json
  exit 0
fi
case "$(head -n 1 in.apk)" in
sorry) echo "E There's no Android app in this file"; exit 3;;
crash) echo "Exception in thread main" >&2; exit 1;;
slow) sleep 60;;
link) ln -s "$(tail -n 1 in.apk)" scan.json;;
bank) signs='"secure","purchases"';;
play) signs='"pairip"';;
esac
[ -L scan.json ] || cat > scan.json <<END
{"parts":1,"package":"com.example.player","name":"Tunes\u202e","version":"1.2","code":12,"minSdk":21,"targetSdk":35,"abis":["arm64-v8a"],"icon":"../../key.pem","intact":true,"signer":"ab",
 "trackers":[{"id":"adjust","classes":3,"hosts":["app.adjust.com","<b>"]},{"id":"onesignal","classes":9,"hosts":[]},{"id":"nobody","classes":1,"hosts":[]}],"signs":[$signs],
 "others":["api.example.com","sub.tracker.example.org","\"><script>"]}
END
echo "P 90 Checking its signature"
`), 0o755); err != nil {
		t.Fatal(err)
	}
	h.apk.tool = []string{tool}
	h.apk.clamscan, h.apk.freshclam = "", ""
	h.apk.soon = nil // the lists aren't fetched from the internet
	e := &apkEnv{t: t, h: h, c: h.apk, mux: http.NewServeMux()}
	h.apk.routes(e.mux)
	h.serviceRoutes(e.mux)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.apk.Run(ctx); close(done) }()
	t.Cleanup(func() { stop(); <-done })
	return e
}

func (e *apkEnv) call(s *Session, method, path string, body any) (int, map[string]any, *httptest.ResponseRecorder) {
	e.t.Helper()
	var r *http.Request
	switch b := body.(type) {
	case nil:
		r = httptest.NewRequest(method, path, nil)
	case string:
		r = httptest.NewRequest(method, path, strings.NewReader(b))
	default:
		j, _ := json.Marshal(b)
		r = httptest.NewRequest(method, path, bytes.NewReader(j))
	}
	r.Header.Set("X-S71", "1")
	if s != nil && s.App {
		r.Header.Set("Authorization", "Bearer "+s.ID)
	} else if s != nil {
		r.AddCookie(&http.Cookie{Name: apkTestCookie, Value: s.ID})
	}
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w
}

// upload sends a file in two pieces, and waits until it has been looked through.
func (e *apkEnv) upload(s *Session, name, data string) *apkApp {
	e.t.Helper()
	code, v, _ := e.call(s, "POST", "/api/apkclean/uploads", map[string]any{"name": name, "size": len(data)})
	if code != 200 {
		e.t.Fatalf("start of the upload: %d %v", code, v)
	}
	id, half := v["id"].(string), len(data)/2
	if code, v, _ := e.call(s, "PUT", "/api/apkclean/uploads/"+id+"?offset=0", data[:half]); code != 200 || v["offset"] != float64(half) {
		e.t.Fatalf("first piece: %d %v", code, v)
	}
	if code, v, _ := e.call(s, "PUT", "/api/apkclean/uploads/"+id+"?offset=0", data[half:]); code != 409 || v["offset"] != float64(half) {
		e.t.Fatalf("a piece at the wrong place: %d %v", code, v)
	}
	if code, _, _ := e.call(s, "PUT", fmt.Sprintf("/api/apkclean/uploads/%s?offset=%d", id, half), data[half:]+"more"); code != 400 {
		e.t.Fatalf("a piece that's too long: %d", code)
	}
	if code, v, _ := e.call(s, "PUT", fmt.Sprintf("/api/apkclean/uploads/%s?offset=%d", id, half), data[half:]); code != 200 || v["done"] != true {
		e.t.Fatalf("second piece: %d %v", code, v)
	}
	return e.wait(id)
}

func (e *apkEnv) wait(id string) *apkApp {
	e.t.Helper()
	for range 500 {
		e.c.mu.Lock()
		a := e.c.find(id)
		if a != nil && a.State != "scan" && a.State != "clean" {
			cp := &apkApp{ID: a.ID, State: a.State, Error: a.Error, Scan: a.Scan, Plan: a.Plan, Report: a.Report, Original: a.Original}
			e.c.mu.Unlock()
			return cp
		}
		e.c.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatal("it never got done")
	return nil
}

// session signs a browser in. Its ID is the cookie.
func (e *apkEnv) session() *Session {
	w := httptest.NewRecorder()
	e.h.auth.NewSession(w, httptest.NewRequest("POST", "/api/login", nil))
	c := w.Result().Cookies()[0]
	apkTestCookie = c.Name
	return &Session{ID: c.Value}
}

func (e *apkEnv) on() *Session {
	e.t.Helper()
	s := e.session()
	if code, v, _ := e.call(s, "PUT", "/api/services/"+apkCleaner, map[string]any{"on": true}); code != 200 || !strings.Contains(fmt.Sprint(v["note"]), "App cleaner") {
		e.t.Fatalf("switching it on: %d %v", code, v)
	}
	return s
}

func TestApkCleanerIsOffAndOnlyForBrowsers(t *testing.T) {
	e := newApkEnv(t)
	s := e.session()
	if e.c.Enabled() {
		t.Error("it's on before anybody switched it on")
	}
	if code, _, _ := e.call(s, "GET", "/api/apkclean", nil); code != 409 {
		t.Errorf("off, and it answers %d", code)
	}
	if slices.ContainsFunc(e.h.menu(), func(m MenuItem) bool { return m.ID == apkCleaner }) {
		t.Error("off, and it's in the menu")
	}
	e.on()
	if !slices.ContainsFunc(e.h.menu(), func(m MenuItem) bool { return m.ID == apkCleaner }) {
		t.Error("on, and it isn't in the menu")
	}
	token, _ := e.h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "phone", "android")
	app := &Session{App: true, ID: token}
	for _, x := range []string{"GET /api/apkclean", "POST /api/apkclean/uploads", "POST /api/apkclean/check", "GET /api/apkclean/apps/0123456789abcdef/file", "PUT /api/services/apkclean"} {
		m, p, _ := strings.Cut(x, " ")
		if code, _, _ := e.call(app, m, p, map[string]any{}); code != 403 {
			t.Errorf("%s with an app's token: %d", x, code)
		}
		if code, _, _ := e.call(nil, m, p, map[string]any{}); code != 401 {
			t.Errorf("%s by a stranger: %d", x, code)
		}
	}
	t.Setenv("ENABLE_APKCLEAN", "false")
	if e.c.Enabled() {
		t.Error("ENABLE_APKCLEAN=false, and it's on")
	}
}

func TestApkCleanerCleans(t *testing.T) {
	e := newApkEnv(t)
	s := e.on()
	if err := os.MkdirAll(filepath.Join(e.c.dir, "lists"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.c.listFile("blocks.txt"), []byte("another.example\ntracker.example.org\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := e.upload(s, `C:\apps\tunes.apk`, "app\nwith some code")
	if a.State != "ready" || a.Scan == nil {
		t.Fatalf("after the upload: %+v", a)
	}
	if a.Scan.Name != "Tunes" || a.Scan.Icon != "" || a.Scan.Package != "com.example.player" {
		t.Errorf("what the program wrote was taken as it is: %+v", a.Scan)
	}
	if len(a.Scan.Trackers) != 2 || a.Scan.Trackers[0].Name == "" || !slices.Equal(a.Scan.Trackers[0].Hosts, []string{"app.adjust.com"}) {
		t.Errorf("trackers: %+v", a.Scan.Trackers)
	}
	if want := []apkOther{{"api.example.com", false}, {"sub.tracker.example.org", true}}; !slices.Equal(a.Scan.Others, want) {
		t.Errorf("other addresses: %+v", a.Scan.Others)
	}
	path := "/api/apkclean/apps/" + a.ID
	if code, _, _ := e.call(s, "GET", path+"/file", nil); code != 404 {
		t.Errorf("a file before there is one: %d", code)
	}
	if code, _, _ := e.call(s, "POST", path+"/clean", map[string]any{"trackers": []string{"nobody", "sentry"}}); code != 400 {
		t.Errorf("nothing of this app chosen: %d", code)
	}
	if code, v, _ := e.call(s, "POST", path+"/clean", map[string]any{"trackers": []string{"adjust", "sentry"}, "hosts": []string{"sub.tracker.example.org", "evil.example.com"}}); code != 200 {
		t.Fatalf("clean: %d %v", code, v)
	}
	if a = e.wait(a.ID); a.State != "done" || a.Report == nil || a.Report.Calls != 4 || a.Report.Size == 0 {
		t.Fatalf("after cleaning: %+v %+v", a, a.Report)
	}
	_, _, w := e.call(s, "GET", path+"/file", nil)
	var plan apkPlan
	if err := json.Unmarshal(w.Body.Bytes(), &plan); err != nil || !slices.Equal(plan.Trackers, []string{"adjust"}) || !slices.Equal(plan.Hosts, []string{"sub.tracker.example.org"}) {
		t.Errorf("the program was asked to cut %+v (%v)", plan, err)
	}
	if h := w.Header(); !strings.Contains(h.Get("Content-Disposition"), `"Tunes 1.2 cleaned.apk"`) || h.Get("Content-Type") != "application/vnd.android.package-archive" {
		t.Errorf("headers: %v", h)
	}

	// the key: one for good, and only the hub can read it
	key := filepath.Join(e.c.dir, "key.pem")
	fi, err := os.Stat(key)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the key: %v %v", fi, err)
	}
	k1, _ := os.ReadFile(key)
	p, rest := pem.Decode(k1)
	if _, err := x509.ParsePKCS8PrivateKey(p.Bytes); err != nil {
		t.Error(err)
	}
	p, _ = pem.Decode(rest)
	if crt, err := x509.ParseCertificate(p.Bytes); err != nil || time.Until(crt.NotAfter) < 35*365*24*time.Hour {
		t.Errorf("the certificate: %v %v", crt, err)
	}
	if k2, err := e.c.key(); err != nil || !bytes.Equal(k1, k2) {
		t.Error("another key the second time")
	}
	if err := os.WriteFile(key, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.key(); err == nil {
		t.Error("a damaged key was replaced: cleaned apps on phones couldn't be updated any more")
	}

	// a restart, and then a week later: the original goes, the cleaned app stays
	e.c.reload()
	if a = e.wait(a.ID); a.State != "done" || !a.Original {
		t.Fatalf("after a restart: %+v", a)
	}
	if code, _, _ := e.call(s, "PUT", path+"/watch", map[string]any{"on": false}); code != 200 { // or it stays, to be checked again
		t.Fatal(code)
	}
	e.c.tidy(time.Now().Add(6 * 24 * time.Hour))
	if a = e.wait(a.ID); !a.Original {
		t.Error("the original went too early")
	}
	e.c.tidy(time.Now().Add(8 * 24 * time.Hour))
	if a = e.wait(a.ID); a.Original || a.Report == nil {
		t.Errorf("after a week: %+v", a)
	}
	if _, err := os.Stat(filepath.Join(e.c.work(a.ID), "in.apk")); err == nil {
		t.Error("the original is still on the disk")
	}
	if code, _, _ := e.call(s, "POST", path+"/clean", map[string]any{"trackers": []string{"adjust"}}); code != 409 {
		t.Errorf("cleaning without the original: %d", code)
	}
	if code, _, _ := e.call(s, "DELETE", path, nil); code != 200 {
		t.Errorf("delete: %d", code)
	}
	if _, err := os.Stat(e.c.work(a.ID)); err == nil {
		t.Error("deleted, and its folder is still there")
	}
}

func TestApkCleanerRefuses(t *testing.T) {
	e := newApkEnv(t)
	s := e.on()
	for name, size := range map[string]int64{"notes.txt": 10, "empty.apk": 0, "huge.apk": apkMost + 1, ".apk": 10} {
		if code, _, _ := e.call(s, "POST", "/api/apkclean/uploads", map[string]any{"name": name, "size": size}); code != 400 {
			t.Errorf("%s of %d bytes: %d", name, size, code)
		}
	}
	if a := e.upload(s, "x.apk", "sorry\nxx"); a.State != "failed" || a.Error != "There's no Android app in this file" {
		t.Errorf("a file that isn't an app: %+v", a)
	}
	if a := e.upload(s, "x.apk", "crash\nxx"); a.State != "failed" || a.Error != errApkTool.Error() {
		t.Errorf("a crash: %+v", a)
	}
	// the program's folder is a stranger's: a link in it must not lead to the hub's own files
	secret := filepath.Join(e.h.cfg.ConfigDir, "secret.json")
	if err := os.WriteFile(secret, []byte(`{"package":"com.example.secret","name":"secret"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if a := e.upload(s, "x.apk", "link\n"+secret); a.State != "failed" || a.Scan != nil {
		t.Errorf("a link to another file was followed: %+v", a)
	}
	a := e.upload(s, "pay.apk", "bank\nxxxx")
	path := "/api/apkclean/apps/" + a.ID + "/clean"
	if code, _, _ := e.call(s, "POST", path, map[string]any{"trackers": []string{"adjust"}}); code != 409 {
		t.Errorf("a bank's app without being sure: %d", code)
	}
	if code, _, _ := e.call(s, "POST", path, map[string]any{"trackers": []string{"adjust"}, "sure": true}); code != 200 {
		t.Errorf("a bank's app, and sure: %d", code)
	}
	e.wait(a.ID)
	a = e.upload(s, "game.apk", "play\nxxxx")
	if code, v, _ := e.call(s, "POST", "/api/apkclean/apps/"+a.ID+"/clean", map[string]any{"trackers": []string{"adjust"}, "sure": true}); code != 409 || !strings.Contains(fmt.Sprint(v["error"]), "wouldn't start") {
		t.Errorf("an app that can't work once it's changed: %d %v", code, v)
	}
	for _, id := range []string{"..", "%2e%2e%2f", "0123456789abcdef"} {
		if code, _, _ := e.call(s, "GET", "/api/apkclean/apps/"+id+"/file", nil); code < 300 {
			t.Errorf("%s: %d", id, code)
		}
	}
}

func TestApkCleanerStops(t *testing.T) {
	e := newApkEnv(t)
	s := e.on()
	_, v, _ := e.call(s, "POST", "/api/apkclean/uploads", map[string]any{"name": "slow.apk", "size": 5})
	id := v["id"].(string)
	e.call(s, "PUT", "/api/apkclean/uploads/"+id+"?offset=0", "slow\n")
	going := func() bool {
		e.c.mu.Lock()
		defer e.c.mu.Unlock()
		a := e.c.find(id)
		return a != nil && a.stop != nil && a.percent == 4 // a tenth of the first part
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 500 {
			if ok() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal(what)
	}
	until("it doesn't start", going)
	e.call(s, "PUT", "/api/services/apkclean", map[string]any{"on": false})
	until("switched off, and it goes on", func() bool { return !going() })
	e.call(s, "PUT", "/api/services/apkclean", map[string]any{"on": true})
	until("switched on again, and it doesn't go on", going)
	if code, _, _ := e.call(s, "DELETE", "/api/apkclean/apps/"+id, nil); code != 200 {
		t.Errorf("delete: %d", code)
	}
	until("deleted, and its folder stays", func() bool { _, err := os.Stat(e.c.work(id)); return os.IsNotExist(err) })
}

func TestApkOwnList(t *testing.T) {
	l, err := checkApkOwn(apkOwnList)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Trackers) < 350 {
		t.Errorf("only %d trackers", len(l.Trackers))
	}
	kinds := map[string]bool{}
	for _, x := range l.Trackers {
		kinds[x.Kind] = true
	}
	page, _ := os.ReadFile("web/assets/apkclean.js")
	for k := range kinds {
		if !bytes.Contains(page, []byte("['"+k+"', ")) {
			t.Errorf("the page has no words for %q", k)
		}
	}
	for _, bad := range []string{
		`{"made":"2026-01-01","trackers":[]}`, `[]`, `x`,
		strings.Replace(string(apkOwnList), `"com/adjust/sdk/"`, `"com/"`, 1),
		strings.Replace(string(apkOwnList), `"com/adjust/sdk/"`, `"com/google/"`, 1),
		strings.Replace(string(apkOwnList), `"com/adjust/sdk/"`, `"androidx/core/"`, 1),
		strings.Replace(string(apkOwnList), `"adjust.com"`, `"googleapis.com"`, 1),
		strings.Replace(string(apkOwnList), `"adjust.com"`, `"co.uk"`, 1),
		strings.Replace(string(apkOwnList), `"adjust.com"`, `"com"`, 1),
	} {
		if bad == string(apkOwnList) {
			t.Fatal("the test doesn't change the list any more")
		}
		if _, err := checkApkOwn([]byte(bad)); err == nil {
			t.Errorf("taken: %.60s", bad)
		}
	}
}

// exodusSample is a database in the form of εxodus', with n trackers besides these.
func exodusSample(n int) string {
	var b strings.Builder
	b.WriteString(`{"trackers":{"1":{"id":1,"name":"Example Ads","code_signature":"com.example.ads.|net.example_ads.sdk","network_signature":"ads\\.example\\.net|google\\.com|.*\\.example-ads\\.net","website":"https://example.net","categories":["Advertisement","Analytics"]},
"2":{"id":2,"name":"Too wide","code_signature":"com.google.|com.|androidx.core.|okhttp3.","network_signature":"googleapis\\.com|(a|b)\\.example","categories":["Analytics"]},
"3":{"id":3,"name":"Adjust again","code_signature":"com.adjust.","network_signature":"adjust-more\\.example\\.net","categories":["Analytics"]},
"4":{"id":4,"name":"Example Maps","code_signature":"com.example.maps.","network_signature":"","categories":[{"name":"Location"}]}`)
	for i := range n {
		fmt.Fprintf(&b, `,"%d":{"name":"Number %d","code_signature":"org.example.t%d.","network_signature":"","categories":["Crash reporting"]}`, i+10, i, i)
	}
	return b.String() + "}}"
}

func TestApkExodus(t *testing.T) {
	x, err := readExodus([]byte(exodusSample(200)))
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]apkTracker{}
	for _, v := range x {
		by[v.ID] = v
	}
	a := by["ex-example-ads"]
	if a.Kind != "ads" || a.Off || !slices.Equal(a.Pkgs, []string{"com/example/ads/", "net/example_ads/sdk/"}) || !slices.Equal(a.Hosts, []string{"ads.example.net", "example-ads.net"}) {
		t.Errorf("%+v", a)
	}
	if v, ok := by["ex-too-wide"]; ok {
		t.Errorf("half of every app would be cut: %+v", v)
	}
	if m := by["ex-example-maps"]; !m.Off || m.Note == "" || m.Kind != "location" {
		t.Errorf("%+v", m)
	}
	own, _ := checkApkOwn(apkOwnList)
	all := apkMerge(own.Trackers, x)
	if n := len(own.Trackers) + 202; len(all) != n {
		t.Errorf("%d trackers together, not %d", len(all), n)
	}
	if slices.ContainsFunc(all, func(v apkTracker) bool { return v.ID == "ex-adjust-again" }) {
		t.Error("a tracker of RaidPilot's own list came twice")
	}
	for _, bad := range []string{exodusSample(10), `{"trackers":[]}`, `{}`, `<html>`} {
		if _, err := readExodus([]byte(bad)); err == nil {
			t.Errorf("taken: %.40s", bad)
		}
	}
}

func TestApkListsUpdate(t *testing.T) {
	e := newApkEnv(t)
	s := e.on()
	var blocks strings.Builder
	blocks.WriteString("# a list\n")
	for i := range 12_000 {
		fmt.Fprintf(&blocks, "t%d.example.net\n", i)
	}
	blocks.WriteString("com\ngoogleapis.com\nnot a name\n")
	newer := strings.Replace(string(apkOwnList), `{"made":"2026-`, `{"made":"2036-`, 1)
	newer = strings.Replace(newer, `"trackers":[`, `"trackers":[`+"\n"+`{"id":"brand-new","name":"Brand New","by":"New","kind":"ads","pkgs":["org/example/brandnew/"]},`, 1)
	answers, asked := map[string]string{"/own": newer, "/exodus": exodusSample(200), "/blocks": blocks.String(),
		"/rules": string(apkOwnRules), "/spies": spies(30), "/spyFiles": spyFiles(600), "/reports": reports(t, 6000, "")}, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := answers[r.URL.Path]
		tag := fmt.Sprintf(`"%d"`, len(body))
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(304)
			return
		}
		asked++
		if body == "" {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("ETag", tag)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	e.c.src = apkSources{own: srv.URL + "/own", exodus: srv.URL + "/exodus", blocks: srv.URL + "/blocks",
		rules: srv.URL + "/rules", spies: srv.URL + "/spies", spyFiles: srv.URL + "/spyFiles", reports: srv.URL + "/reports", danger: srv.URL + "/blocks"}
	own, _ := checkApkOwn(apkOwnList)
	if n := len(e.c.trackers()); n != len(own.Trackers) {
		t.Fatalf("%d trackers before the first look", n)
	}
	if !e.c.lists.due(0, time.Now()) || e.c.lists.due(-1, time.Now()) {
		t.Error("the first look is due at once, unless it's switched off")
	}
	code, v, _ := e.call(s, "POST", "/api/apkclean/check", nil)
	want := len(own.Trackers) + 1 + 202
	if l, _ := v["lists"].(map[string]any); code != 200 || l["trackers"] != float64(want) || l["servers"] != float64(12_000) {
		t.Fatalf("after a look: %d %v", code, v["lists"])
	}
	if e.c.lists.due(1, time.Now().Add(23*time.Hour)) || !e.c.lists.due(1, time.Now().Add(25*time.Hour)) || e.c.lists.due(7, time.Now().Add(6*24*time.Hour)) {
		t.Error("the next look is at the wrong time")
	}
	if got := e.c.blocked([]string{"a.t5.example.net", "t6.example.net", "example.net"}); len(got) != 2 || !got["a.t5.example.net"] {
		t.Errorf("blocked: %v", got)
	}
	n := asked
	e.c.Look(context.Background())
	if asked != n {
		t.Error("lists that didn't change were sent again")
	}
	// after a restart they're still there; a list that's broken or gone changes nothing
	e.c.reload()
	if n := len(e.c.trackers()); n != want {
		t.Errorf("%d trackers after a restart, not %d", n, want)
	}
	answers["/own"], answers["/exodus"], answers["/blocks"] = `{"made":"2037-01-01","trackers":[{"id":"x","pkgs":["com/"]}]}`, "", "<html>"
	answers["/rules"], answers["/spies"], answers["/spyFiles"], answers["/reports"] = `{"made":"2037-01-01"}`, "", "x", "<html>"
	e.c.Look(context.Background())
	if n := len(e.c.trackers()); n != want {
		t.Errorf("%d trackers after bad answers, not %d", n, want)
	}
	for _, x := range e.c.lists.view(1, time.Now())["sources"].([]any) {
		if x.(map[string]any)["error"] == "" {
			t.Errorf("no error shown: %v", x)
		}
	}
	if !e.c.lists.due(7, time.Now().Add(7*time.Hour)) {
		t.Error("after a failed look the next one is within hours")
	}
	// a list with an older date than the one in this version isn't used
	answers["/own"] = strings.Replace(newer, `{"made":"2036-`, `{"made":"2006-`, 1)
	e.c.lists.own = own
	e.c.Look(context.Background())
	if slices.ContainsFunc(e.c.trackers(), func(t apkTracker) bool { return t.ID == "brand-new" }) {
		t.Error("an older list took the place of the newer one")
	}
	for every, want := range map[int]int{1: 200, 7: 200, 30: 200, -1: 200, 2: 400, 0: 400} {
		if code, _, _ := e.call(s, "PUT", "/api/apkclean/settings", map[string]any{"every": every}); code != want {
			t.Errorf("every %d days: %d", every, code)
		}
	}
}
