package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type dropEnv struct {
	t    *testing.T
	h    *Hub
	root string // Shelf's files
	mux  *http.ServeMux
	url  string // the guests' port
}

func newDropEnv(t *testing.T) *dropEnv {
	t.Helper()
	if n := dropRounds; n < 600_000 {
		t.Fatalf("passwords are hashed with %d rounds", n)
	} else {
		dropRounds = 1000
		t.Cleanup(func() { dropRounds = n })
	}
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	e := &dropEnv{t: t, h: h, root: t.TempDir(), mux: http.NewServeMux()}
	t.Setenv("SHELF_ROOT", e.root)
	h.cfg.BackupDir = t.TempDir()
	h.drop.guest.room = func(int64, int64) int64 { return 1 << 40 } // whatever this machine has left
	h.drop.routes(e.mux)
	h.serviceRoutes(e.mux)
	if err := h.store.Update(func(s *State) error {
		s.Drop = DropState{On: true, Address: "https://share.example.com"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := h.drop.guest.server(nil)
	go func() { _ = srv.Serve(limitDropConns(l)) }()
	t.Cleanup(func() { srv.Close() })
	e.url = "http://" + l.Addr().String()
	e.dir("Wedding")
	return e
}

func (e *dropEnv) dir(p string) string {
	e.t.Helper()
	d := filepath.Join(e.root, p)
	if err := os.MkdirAll(d, 0o777); err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *dropEnv) write(p, text string) {
	e.t.Helper()
	e.dir(filepath.Dir(p))
	if err := os.WriteFile(filepath.Join(e.root, p), []byte(text), 0o666); err != nil {
		e.t.Fatal(err)
	}
}

// owner calls the hub's own API, signed in with a browser.
func (e *dropEnv) owner(method, path string, body any) (int, map[string]any) {
	e.t.Helper()
	b, _ := json.Marshal(body)
	r := preq(method, "192.168.1.20", path, string(b))
	signedIn(e.t, e.h, r)
	w := pcall(e.mux, r)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

type dropURL struct{ id, key string }

func dropDay(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }

// link makes one, with the page's defaults and what's in more.
func (e *dropEnv) link(more map[string]any) dropURL {
	e.t.Helper()
	in := map[string]any{"folder": "Wedding", "look": true, "add": true, "ends": dropDay(30), "maxBytes": 20 << 30, "maxFile": 4 << 30}
	for k, v := range more {
		in[k] = v
	}
	code, out := e.owner("POST", "/api/drop/links", in)
	if code != 200 {
		e.t.Fatalf("making a link: %d %v", code, out)
	}
	for _, x := range out["links"].([]any) {
		if l := x.(map[string]any); l["id"] == out["made"] {
			u := l["url"].(string)
			_, frag, _ := strings.Cut(u, "https://share.example.com/#")
			if len(frag) != dropIDLen+dropKey {
				e.t.Fatalf("the link is %q", u)
			}
			return dropURL{frag[:dropIDLen], frag[dropIDLen:]}
		}
	}
	e.t.Fatal("the new link isn't in the list")
	return dropURL{}
}

type dropVisitor struct {
	t    *testing.T
	base string
	c    *http.Client
	last *http.Response
}

func (e *dropEnv) visitor(l dropURL) *dropVisitor {
	jar, _ := cookiejar.New(nil)
	return &dropVisitor{t: e.t, base: e.url + "/g/" + l.id, c: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
}

// guest is a visitor who's in.
func (e *dropEnv) guest(l dropURL, name string) *dropVisitor {
	e.t.Helper()
	v := e.visitor(l)
	if code, b := v.do("POST", "/open", map[string]any{"key": l.key, "name": name}); code != 200 {
		e.t.Fatalf("opening: %d %s", code, b)
	}
	return v
}

func (v *dropVisitor) do(method, path string, body any, headers ...string) (int, string) {
	v.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	r, err := http.NewRequest(method, v.base+path, rd)
	if err != nil {
		v.t.Fatal(err)
	}
	if method != "GET" {
		r.Header.Set("X-Drop", "1")
	}
	for i := 0; i < len(headers); i += 2 {
		if headers[i+1] == "" {
			r.Header.Del(headers[i])
			continue
		}
		r.Header.Set(headers[i], headers[i+1])
	}
	res, err := v.c.Do(r)
	if err != nil {
		v.t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		v.t.Fatalf("%s %s: %v", method, path, err)
	}
	v.last = res
	return res.StatusCode, string(b)
}

func (v *dropVisitor) json(method, path string, body any) (int, map[string]any) {
	v.t.Helper()
	code, b := v.do(method, path, body)
	out := map[string]any{}
	_ = json.Unmarshal([]byte(b), &out)
	return code, out
}

// put adds a whole file and gives the name it got.
func (v *dropVisitor) put(name string, data []byte) string {
	v.t.Helper()
	code, out := v.json("POST", "/add", map[string]any{"name": name, "size": len(data), "time": time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC).UnixMilli()})
	if code != 200 {
		v.t.Fatalf("adding %s: %d %v", name, code, out)
	}
	id := out["id"].(string)
	for at := 0; at < len(data); at += dropPiece {
		code, out = v.json("PUT", fmt.Sprintf("/add/%s?at=%d", id, at), data[at:min(len(data), at+dropPiece)])
		if code != 200 {
			v.t.Fatalf("a piece of %s: %d %v", name, code, out)
		}
	}
	if out["done"] != true {
		v.t.Fatalf("%s isn't finished: %v", name, out)
	}
	return fmt.Sprint(out["name"])
}

func (v *dropVisitor) names(path string) []string {
	v.t.Helper()
	code, out := v.json("GET", "/list?p="+url.QueryEscape(path), nil)
	if code != 200 {
		v.t.Fatalf("list %q: %d", path, code)
	}
	names := []string{}
	for _, f := range out["files"].([]any) {
		names = append(names, f.(map[string]any)["n"].(string))
	}
	slices.Sort(names)
	return names
}

// ---------- the owner's side ----------

func TestDropOwner(t *testing.T) {
	e := newDropEnv(t)
	e.write("Wedding/a.jpg", "x")
	e.dir(".s71-trash/old")
	e.dir("AppData/plex")
	_ = os.Symlink("/etc", filepath.Join(e.root, "etc"))
	_ = os.Symlink(filepath.Join(e.root, "Wedding"), filepath.Join(e.root, "same"))

	ok := map[string]any{"folder": "Wedding", "look": true, "add": true, "ends": dropDay(30), "maxBytes": 20 << 30, "maxFile": 4 << 30}
	for what, change := range map[string]map[string]any{
		"no last day":            {"ends": ""},
		"a day in the past":      {"ends": dropDay(-1)},
		"more than a year":       {"ends": dropDay(400)},
		"all of Shelf":           {"folder": ""},
		"all of Shelf, as /":     {"folder": "/"},
		"the folder above":       {"folder": "Wedding/.."},
		"outside":                {"folder": "../" + filepath.Base(e.h.cfg.ConfigDir)},
		"Shelf's trash":          {"folder": ".s71-trash"},
		"inside the trash":       {"folder": ".s71-trash/old"},
		"apps' settings":         {"folder": "AppData/plex"},
		"a link to elsewhere":    {"folder": "etc"},
		"a link to a folder":     {"folder": "same"},
		"a file":                 {"folder": "Wedding/a.jpg"},
		"a folder that is gone":  {"folder": "Party"},
		"nothing allowed":        {"look": false, "add": false},
		"no limit for all files": {"maxBytes": 0},
		"no limit for one file":  {"maxFile": 0},
		"one more than all":      {"maxFile": 30 << 30},
		"a short password":       {"password": "12345"},
	} {
		in := map[string]any{}
		for _, m := range []map[string]any{ok, change} {
			for k, v := range m {
				in[k] = v
			}
		}
		if code, out := e.owner("POST", "/api/drop/links", in); code != 400 || out["error"] == nil {
			t.Errorf("%s: %d %v", what, code, out["error"])
		}
	}

	if code, out := e.owner("GET", "/api/drop/folders?path=", nil); code != 200 || fmt.Sprint(out["folders"]) != "[AppData Wedding]" || out["refused"] == nil {
		t.Errorf("folders: %d %v", code, out)
	}
	if code, out := e.owner("POST", "/api/drop/folders", map[string]any{"path": "Wedding", "name": "Party: 1/2"}); code != 200 || out["path"] != "Wedding/Party_ 1_2" {
		t.Errorf("new folder: %d %v", code, out)
	}
	for _, p := range []string{"..", "/etc", "etc", ".s71-trash", "Wedding/../.."} {
		if code, out := e.owner("GET", "/api/drop/folders?path="+url.QueryEscape(p), nil); code != 400 {
			t.Errorf("folder %q: %d %v", p, code, out)
		}
	}

	l := e.link(map[string]any{"name": "Our <b>day</b>", "password": "confetti"})
	_, out := e.owner("GET", "/api/drop", nil)
	x := out["links"].([]any)[0].(map[string]any)
	if x["name"] != "Our <b>day</b>" || x["open"] != true || x["password"] != true || x["lastDay"] != dropDay(30) || x["folder"] != "Wedding" {
		t.Errorf("the link: %v", x)
	}
	if code, q := e.owner("GET", "/api/drop/links/"+l.id+"/qr", nil); code != 200 || !strings.HasPrefix(q["svg"].(string), "<svg") {
		t.Errorf("QR: %d", code)
	}

	// Change: a new password ends the guests' sign-ins, another change doesn't.
	v := e.visitor(l)
	if code, b := v.do("POST", "/open", map[string]any{"key": l.key, "name": "Sam", "password": "confetti"}); code != 200 {
		t.Fatal(code, b)
	}
	edit := map[string]any{"name": "Day", "look": true, "add": false, "ends": dropDay(3)}
	if code, _ := e.owner("PUT", "/api/drop/links/"+l.id, edit); code != 200 {
		t.Fatal(code)
	}
	if code, i := v.json("GET", "/info", nil); code != 200 || i["title"] != "Day" || i["add"] != false {
		t.Errorf("after a change: %d %v", code, i)
	}
	edit["password"] = "rice and petals"
	e.owner("PUT", "/api/drop/links/"+l.id, edit)
	if code, _ := v.do("GET", "/info", nil); code != 404 {
		t.Errorf("after a new password: %d", code)
	}

	// End, open again, delete. The files stay.
	if code, _ := e.owner("POST", "/api/drop/links/"+l.id+"/end", nil); code != 200 {
		t.Fatal(code)
	}
	if code, _ := v.do("POST", "/open", map[string]any{"key": l.key, "name": "Sam", "password": "rice and petals"}); code != 404 {
		t.Errorf("an ended link opens: %d", code)
	}
	e.owner("PUT", "/api/drop/links/"+l.id, edit)
	if code, _ := v.do("POST", "/open", map[string]any{"key": l.key, "name": "Sam", "password": "rice and petals"}); code != 200 {
		t.Errorf("a link that was opened again: %d", code)
	}
	if code, _ := e.owner("DELETE", "/api/drop/links/"+l.id, nil); code != 200 {
		t.Fatal(code)
	}
	if code, _ := e.owner("DELETE", "/api/drop/links/"+l.id, nil); code != 404 {
		t.Errorf("deleted twice: %d", code)
	}
	if _, err := os.Stat(filepath.Join(e.root, "Wedding/a.jpg")); err != nil {
		t.Error("deleting the link deleted a file")
	}
}

func TestDropRefusesTheHubsOwnFolders(t *testing.T) {
	e := newDropEnv(t)
	base := t.TempDir()
	t.Setenv("SHELF_ROOT", base)
	e.h.cfg.ConfigDir, e.h.cfg.BackupDir = filepath.Join(base, "tower/hub"), filepath.Join(base, "safe")
	for _, d := range []string{"tower/hub/drop", "safe/old", "Photos"} {
		_ = os.MkdirAll(filepath.Join(base, d), 0o777)
	}
	for _, d := range []string{"tower", "tower/hub", "tower/hub/drop", "safe", "safe/old"} {
		if err := e.h.drop.refused(d); err == nil {
			t.Errorf("%s can be shared", d)
		}
	}
	// the same folder under another name: /mnt/user on the server, mounted twice
	old := hostMountsFn
	t.Cleanup(func() { hostMountsFn = old })
	hostMountsFn = func() map[string]string {
		return map[string]string{base: "/mnt/user", "/config": "/mnt/cache/tower/hub"}
	}
	e.h.cfg.ConfigDir = "/config"
	for d, want := range map[string]bool{"tower": false, "tower/hub/drop": false, "Photos": true} {
		if err := e.h.drop.refused(d); (err == nil) != want {
			t.Errorf("%s: %v", d, err)
		}
	}
}

// A whole pool, with every app's settings in it, isn't for guests, wherever the hub's own are.
func TestDropRefusesFoldersWithAppdata(t *testing.T) {
	e := newDropEnv(t)
	for _, d := range []string{"user/appdata/app", "user/Photos"} {
		if err := os.MkdirAll(filepath.Join(e.root, d), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	for folder, want := range map[string]string{"user": "appdata", "user/appdata": "appdata", "user/appdata/app": "appdata", "user/Photos": ""} {
		_, err := e.h.drop.create(dropIn{Folder: folder, Look: true, Ends: time.Now().AddDate(0, 0, 2).Format("2006-01-02")})
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", folder, err)
		}
	}
}

func TestDropAddress(t *testing.T) {
	for in, want := range map[string]string{
		"share.example.com":             "https://share.example.com",
		" https://Share.example.com/ ":  "https://share.example.com",
		"https://share.example.com:443": "https://share.example.com",
		"http://192.168.1.10:8186":      "http://192.168.1.10:8186",
		"":                              "", "ftp://share.example.com": "", "https://": "", "https://a:b@share.example.com": "",
		"https://share.example.com/x": "", "https://share.example.com/#x": "", "javascript:alert(1)": "",
		"https://hub.example.com": "", "hub.example.com": "", // the hub's own
	} {
		got, err := dropAddress(in, "https://hub.example.com")
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

// An app's token comes from an app password, without the authenticator code: it can't open doors.
func TestDropNotForApps(t *testing.T) {
	e := newDropEnv(t)
	l := e.link(nil)
	tok, _ := e.h.auth.NewAppSession(httptest.NewRequest("GET", "/", nil), "PC", "windows")
	src, _ := os.ReadFile("drop.go")
	routes := regexp.MustCompile(`HandleFunc\("([A-Z]+) (/api/drop[^"]*)"`).FindAllStringSubmatch(string(src), -1)
	if len(routes) < 10 {
		t.Fatalf("found %d routes", len(routes))
	}
	routes = append(routes, []string{"", "PUT", "/api/services/drop"})
	for _, m := range routes {
		p := strings.ReplaceAll(m[2], "{id}", l.id)
		r := preq(m[1], "192.168.1.20", p, `{"on":true}`)
		r.Header.Set("X-S71", "1")
		r.Header.Set("Authorization", "Bearer "+tok)
		if w := pcall(e.mux, r); w.Code != 403 || strings.Contains(w.Body.String(), l.key) {
			t.Errorf("an app: %s %s: %d %s", m[1], p, w.Code, w.Body)
		}
		r = preq(m[1], "192.168.1.20", p, `{"on":true}`)
		r.Header.Set("X-S71", "1")
		if w := pcall(e.mux, r); w.Code != 401 {
			t.Errorf("not signed in: %s %s: %d", m[1], p, w.Code)
		}
	}
}

// ---------- the port ----------

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func TestDropPort(t *testing.T) {
	h, _, _ := panicEnv(t)
	port := freePort(t)
	t.Setenv("DROP_LISTEN", "127.0.0.1:"+port)
	t.Setenv("SHELF_ROOT", t.TempDir())
	t.Cleanup(h.drop.Stop)
	mux := http.NewServeMux()
	h.serviceRoutes(mux)
	h.drop.routes(mux)
	answers := func() bool {
		c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		r, err := c.Get("http://127.0.0.1:" + port + "/")
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == 200
	}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := preq(method, "192.168.1.20", path, body)
		signedIn(t, h, r)
		return pcall(mux, r)
	}

	h.drop.Apply()
	if h.drop.Enabled() || answers() {
		t.Fatal("it isn't off by default")
	}
	if w := do("GET", "/api/drop", ""); w.Code != 409 {
		t.Errorf("its page while it's off: %d", w.Code)
	}
	if w := do("PUT", "/api/services/drop", `{"on":true}`); w.Code != 200 || !strings.Contains(w.Body.String(), "Now set it up") {
		t.Fatalf("switching on: %d %s", w.Code, w.Body)
	}
	if !answers() {
		t.Fatal("it's on, and doesn't answer")
	}

	// A connection that's open is cut when it's switched off, and by the panic lock.
	hold := func() net.Conn {
		c, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
		_, _ = c.Read(make([]byte, 100))
		return c
	}
	cut := func(c net.Conn) bool {
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, err := io.Copy(io.Discard, c)
		ne, ok := err.(net.Error)
		return !(ok && ne.Timeout())
	}
	c := hold()
	if w := do("PUT", "/api/services/drop", `{"on":false}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if answers() || !cut(c) {
		t.Error("it's off, and still answers")
	}
	do("PUT", "/api/services/drop", `{"on":true}`)
	c = hold()
	if err := h.panic.Lock(httptest.NewRequest("POST", "/", nil), PanicOptions{Mode: "hold"}, "you"); err != nil {
		t.Fatal(err)
	}
	waitLock(h.panic)
	if answers() || !cut(c) {
		t.Error("the server is locked, and guests still get in")
	}
	h.drop.Apply()
	if answers() {
		t.Error("it opened again while the server is locked")
	}
	if err := h.panic.Unlock(false, "test"); err != nil {
		t.Fatal(err)
	}
	if !answers() {
		t.Error("it stays closed after the lock")
	}

	// The container's own setting is above the switch.
	t.Setenv("ENABLE_DROP", "false")
	h.drop.Apply()
	if answers() {
		t.Error("ENABLE_DROP=false, and it answers")
	}
	if w := do("PUT", "/api/services/drop", `{"on":true}`); w.Code != 409 {
		t.Errorf("switched on against ENABLE_DROP=false: %d", w.Code)
	}
}

func TestDropPortTaken(t *testing.T) {
	e := newDropEnv(t)
	t.Setenv("DROP_LISTEN", "8180") // Shelf's
	e.h.drop.Apply()
	if _, out := e.owner("GET", "/api/drop", nil); out["up"] != false || !strings.Contains(fmt.Sprint(out["problem"]), "Shelf") {
		t.Errorf("%v %v", out["up"], out["problem"])
	}
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv("DROP_LISTEN", strconv.Itoa(l.Addr().(*net.TCPAddr).Port))
	e.h.drop.Apply()
	if _, out := e.owner("GET", "/api/drop", nil); out["up"] != false || !strings.Contains(fmt.Sprint(out["problem"]), "in use") {
		t.Errorf("%v %v", out["up"], out["problem"])
	}
}

// Nothing of the hub answers on the guests' port, whoever asks, and guest links don't open on the
// hub's own address. This reads every route from the source, so that a new one is covered too.
func TestDropAlone(t *testing.T) {
	e := newDropEnv(t)
	l := e.link(nil)
	files, _ := filepath.Glob("*.go")
	re := regexp.MustCompile(`Handle(?:Func)?\((?:calPrefix\+)?"([^"]*)"`)
	own := map[string]bool{}
	var hub []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			if f == "drop_guest.go" {
				own[m[1]] = true
			} else {
				hub = append(hub, m[1])
			}
		}
	}
	if len(hub) < 250 || len(own) != 14 {
		t.Fatalf("found %d routes of the hub and %d of Drop", len(hub), len(own))
	}
	hub = append(hub, "/.s71/login", "/.well-known/caldav", "/calendars/x/", "GET /s/x", "GET /web/index.html", "GET /page.html", "GET /g/", "GET /g/"+l.id, "GET /debug/pprof/", "GET /drop/page.html", "TRACE /", "CONNECT /", "OPTIONS /", "OPTIONS /g/"+l.id+"/open", "BREW /")
	v := e.guest(l, "Sam")
	me := httptest.NewRequest("GET", "/", nil)
	signedIn(t, e.h, me) // even the owner
	param := regexp.MustCompile(`\{[^}]*\}`)
	seen := 0
	for _, pat := range hub {
		method, p, ok := strings.Cut(pat, " ")
		if !ok {
			method, p = "GET", pat
		}
		p = param.ReplaceAllString(strings.ReplaceAll(p, "{$}", ""), "x")
		if p == "/" && method == "GET" || !strings.HasPrefix(p, "/") {
			continue // its own page, checked below
		}
		for _, m := range []string{method, "GET", "POST"} {
			if p == "/" && m == "GET" {
				continue
			}
			r := preq(m, "192.168.1.20", p, "{}")
			for _, c := range append(me.Cookies(), v.cookies()...) {
				r.AddCookie(c)
			}
			r.Header.Set("X-S71", "1")
			r.Header.Set("X-Drop", "1")
			w := pcall(e.h.drop.guest, r)
			if w.Code != 404 || w.Body.String() != "Not found\n" {
				t.Errorf("%s %s answers on the guests' port: %d %.80s", m, p, w.Code, w.Body)
			}
			seen++
		}
	}
	if seen < 700 {
		t.Errorf("only %d requests were tried", seen)
	}

	// The page says nothing about what it runs on.
	for _, p := range []string{"/", "/page.js", "/page.css"} {
		r, err := http.Get(e.url + p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		all := strings.ToLower(fmt.Sprint(r.Header) + string(b))
		for _, s := range []string{"s71", "hub", "unraid", "x-powered", "[server"} {
			if strings.Contains(all, s) {
				t.Errorf("%s says %q", p, s)
			}
		}
		if r.StatusCode != 200 || len(b) < 300 || strings.Contains(string(b), "{{v}}") {
			t.Errorf("%s: %d, %d bytes", p, r.StatusCode, len(b))
		}
	}

	// And the hub doesn't know the guests' paths.
	hubMux := http.NewServeMux()
	e.h.drop.routes(hubMux)
	src, _ := os.ReadFile("api.go")
	if !strings.Contains(string(src), `mux.Handle("GET /assets/"`) || strings.Contains(string(src), "web/drop") {
		t.Error("what the hub serves of web/ has changed: make sure that web/drop isn't in it")
	}
	for pat := range own {
		if slices.Contains(hub, pat) && pat != "GET /{$}" {
			t.Errorf("%s is a route of the hub too", pat)
		}
	}
}

func (v *dropVisitor) cookies() []*http.Cookie {
	u, _ := url.Parse(v.base + "/x")
	return v.c.Jar.Cookies(u)
}

// ---------- getting in ----------

// A wrong, an ended and a deleted link look the same, and so does everything without a sign-in.
func TestDropOneAnswer(t *testing.T) {
	e := newDropEnv(t)
	e.write("Wedding/a.jpg", "x")
	good, ended, gone, pass := e.link(nil), e.link(nil), e.link(nil), e.link(map[string]any{"password": "confetti"})
	in := map[string]*dropVisitor{"ended": e.guest(ended, "Sam"), "deleted": e.guest(gone, "Sam")}
	e.owner("POST", "/api/drop/links/"+ended.id+"/end", nil)
	e.owner("DELETE", "/api/drop/links/"+gone.id, nil)
	wrong := strings.Repeat("a", dropKey)

	answer := func(v *dropVisitor, method, path string, body any) string {
		code, b := v.do(method, path, body)
		hd := v.last.Header.Clone()
		hd.Del("Date")
		return fmt.Sprint(code, b, hd)
	}
	want := answer(e.visitor(dropURL{"nosuchid", ""}), "GET", "/nothing", nil)
	if !strings.HasPrefix(want, "404 Not found") && !strings.HasPrefix(want, "404Not found") {
		t.Fatal(want)
	}
	for what, l := range map[string]dropURL{
		"an unknown link": {"nosuchid", wrong}, "a wrong key": {good.id, wrong}, "no key": {good.id, ""}, "another link's key": {good.id, pass.key},
		"a wrong key of one with a password": {pass.id, wrong}, "an ended link": ended, "a deleted link": gone, "an ended link's wrong key": {ended.id, wrong},
	} {
		for _, body := range []map[string]any{{"key": l.key}, {"key": l.key, "name": "Sam", "password": "confetti"}} {
			if got := answer(e.visitor(l), "POST", "/open", body); got != want {
				t.Errorf("%s: %s\nwant %s", what, got, want)
			}
		}
	}
	paths := [][2]string{{"GET", "/info"}, {"GET", "/list?p="}, {"GET", "/file?p=a.jpg"}, {"GET", "/file?p=nothing"}, {"GET", "/thumb?p=a.jpg"}, {"GET", "/zip"}, {"POST", "/add"}, {"GET", "/add/x"}, {"PUT", "/add/x?at=0"}, {"DELETE", "/add/x"}}
	in["a visitor who isn't in"] = e.visitor(good)
	other := e.guest(pass2(e), "Sam") // in, but at another link
	other.base = e.url + "/g/" + good.id
	in["a guest of another link"] = other
	for what, v := range in {
		for _, p := range paths {
			if got := answer(v, p[0], p[1], map[string]any{"name": "x.jpg", "size": 1}); got != want {
				t.Errorf("%s: %s %s: %s", what, p[0], p[1], got)
			}
		}
	}

	// With the right key, a password is asked for, and the link's name isn't told before it.
	v := e.visitor(pass)
	if code, b := v.do("POST", "/open", map[string]any{"key": pass.key}); code != 401 || b != `{"password":true}`+"\n" {
		t.Errorf("without the password: %d %s", code, b)
	}
	// A made-up or changed cookie doesn't get in.
	g := e.guest(good, "Sam")
	c := g.cookies()[0]
	if c.Name != dropCookie {
		t.Fatal(c)
	}
	for _, val := range []string{"", "x.y", c.Value + "x", "A" + c.Value, strings.Split(c.Value, ".")[0] + "."} {
		r := preq("GET", "203.0.113.5", "/g/"+good.id+"/info", "")
		r.AddCookie(&http.Cookie{Name: dropCookie, Value: val})
		if w := pcall(e.h.drop.guest, r); w.Code != 404 {
			t.Errorf("cookie %q: %d", val, w.Code)
		}
	}
	set := g.last
	if code, _ := g.do("POST", "/open", map[string]any{"key": good.key, "name": "Sam"}, "Origin", "https://share.example.com"); code != 200 {
		t.Fatal(code)
	}
	set = g.last
	if sc := set.Header.Get("Set-Cookie"); !strings.Contains(sc, "HttpOnly") || !strings.Contains(sc, "SameSite=Strict") || !strings.Contains(sc, "Secure") || !strings.Contains(sc, "Path=/g/"+good.id) {
		t.Errorf("the cookie: %s", sc)
	}
}

func pass2(e *dropEnv) dropURL { return e.link(nil) }

func TestDropKeyIsSecret(t *testing.T) {
	e := newDropEnv(t)
	seen := map[string]bool{}
	letters := map[rune]int{}
	for range 200 {
		k := dropRandom(dropKey)
		if seen[k] || len(k) != 26 { // 26 of 32 characters: 130 bits
			t.Fatal("not random enough")
		}
		seen[k] = true
		for _, c := range k {
			letters[c]++
		}
	}
	if len(letters) != 32 || len(dropABC) != 32 {
		t.Errorf("%d different characters", len(letters))
	}

	L.debug.Store(true)
	t.Cleanup(func() { L.debug.Store(false) })
	l := e.link(map[string]any{"password": "confetti-77"})
	v := e.visitor(l)
	v.do("POST", "/open", map[string]any{"key": l.key})
	v.do("POST", "/open", map[string]any{"key": l.key, "name": "Sam", "password": "wrong-pass"})
	v.do("POST", "/open", map[string]any{"key": l.key, "name": "Sam", "password": "confetti-77"})
	v.do("GET", "/list?p="+l.key, nil)
	v.put("beach.jpg", []byte("xyz"))
	L.Warnf(dropApp, "a mistake that logs https://share.example.com/#%s%s", l.id, l.key)
	logged := 0
	for _, x := range L.Find(LogQuery{Srcs: []string{dropApp}, Limit: 20000}) {
		if strings.Contains(x.Msg, l.id) {
			logged++
		}
		for _, s := range []string{l.key, "confetti-77", "wrong-pass", v.cookies()[0].Value, "beach.jpg"} {
			if strings.Contains(x.Msg, s) {
				t.Errorf("in the log: %s", x.Msg)
			}
		}
	}
	if logged < 5 {
		t.Errorf("only %d lines were logged: the check above says nothing", logged)
	}
	fi, err := os.Stat(e.h.drop.store.linksFile())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("links.json: %v %v", fi.Mode(), err)
	}
	if fi, _ := os.Stat(e.h.drop.store.dir); fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("its folder: %v", fi.Mode())
	}
	if b, _ := os.ReadFile(e.h.drop.store.linksFile()); strings.Contains(string(b), "confetti-77") {
		t.Error("the password is kept readable")
	}
}

func TestDropPasswordTries(t *testing.T) {
	e := newDropEnv(t)
	l, l2 := e.link(map[string]any{"password": "confetti"}), e.link(map[string]any{"password": "confetti"})
	try := func(l dropURL, pw, from string, hd ...string) int {
		r := preq("POST", from, "/g/"+l.id+"/open", fmt.Sprintf(`{"key":%q,"name":"Sam","password":%q}`, l.key, pw))
		r.Header.Set("X-Drop", "1")
		for i := 0; i < len(hd); i += 2 {
			r.Header.Set(hd[i], hd[i+1])
		}
		w := pcall(e.h.drop.guest, r)
		if w.Code == 429 && w.Header().Get("Retry-After") == "" {
			t.Error("no Retry-After")
		}
		return w.Code
	}
	for i := range 5 {
		if c := try(l, "guess"+strconv.Itoa(i), "203.0.113.5"); c != 401 {
			t.Fatalf("guess %d: %d", i, c)
		}
	}
	if c := try(l, "confetti", "203.0.113.5"); c != 429 {
		t.Errorf("after five wrong ones, the right one: %d", c)
	}
	if c := try(l, "confetti", "203.0.113.5", "X-Forwarded-For", "203.0.113.77", "CF-Connecting-IP", "203.0.113.78"); c != 429 {
		t.Errorf("a made-up address got around the limit: %d", c)
	}
	if c := try(l, "confetti", "203.0.113.6"); c != 200 {
		t.Errorf("another address: %d", c)
	}
	if c := try(l2, "confetti", "203.0.113.5"); c != 200 {
		t.Errorf("another link: %d", c)
	}
	// One home has many IPv6 addresses.
	for i := range 5 {
		try(l2, "guess", fmt.Sprintf("[2001:db8:1:2::%d]", i+1))
	}
	if c := try(l2, "confetti", "[2001:db8:1:2:9::9]"); c != 429 {
		t.Errorf("another address of the same IPv6 network: %d", c)
	}
	// From many addresses, the link's own limit counts.
	n := 0
	for i := range 60 {
		if try(l, "guess", fmt.Sprintf("198.51.100.%d", i+1)) == 429 {
			break
		}
		n++
	}
	if n < 20 || n > 30 {
		t.Errorf("%d guesses from many addresses", n)
	}
	if c := try(l, "confetti", "192.0.2.9"); c != 429 {
		t.Errorf("the link's own limit: %d", c)
	}
	// Behind a proxy the hub trusts, it's the visitor's address that counts.
	t.Setenv("HUB_TRUST_PROXY", "true")
	for range 5 {
		try(l2, "guess", "192.168.1.2", "X-Forwarded-For", "203.0.113.50")
	}
	if a, b := try(l2, "confetti", "192.168.1.2", "X-Forwarded-For", "203.0.113.50"), try(l2, "confetti", "192.168.1.2", "X-Forwarded-For", "203.0.113.51"); a != 429 || b != 200 {
		t.Errorf("behind a proxy: %d %d", a, b)
	}
}

func TestDropTriesDontGrow(t *testing.T) {
	var d dropTries
	for i := range 6000 {
		d.failed(strconv.Itoa(i), 5, time.Hour)
	}
	if len(d.m) > 5000 {
		t.Errorf("%d kept", len(d.m))
	}
}

// Another site can't make a guest's browser add or cancel something.
func TestDropOtherSites(t *testing.T) {
	e := newDropEnv(t)
	l := e.link(nil)
	v := e.guest(l, "Sam")
	_, out := v.json("POST", "/add", map[string]any{"name": "a.jpg", "size": 3})
	id := out["id"].(string)
	for _, hd := range [][]string{{"X-Drop", ""}, {"Sec-Fetch-Site", "cross-site"}, {"Sec-Fetch-Site", "same-site"}, {"X-Drop", "0"}} {
		for _, p := range [][2]string{{"POST", "/open"}, {"POST", "/add"}, {"PUT", "/add/" + id + "?at=0"}, {"DELETE", "/add/" + id}} {
			if code, b := v.do(p[0], p[1], map[string]any{"key": l.key, "name": "b.jpg", "size": 1}, hd...); code != 404 {
				t.Errorf("%v %v: %d %s", hd, p, code, b)
			}
		}
	}
	if h := v.last.Header.Get("Access-Control-Allow-Origin"); h != "" {
		t.Error(h)
	}
	if code, _ := v.do("PUT", "/add/"+id+"?at=0", []byte("abc"), "Sec-Fetch-Site", "same-origin"); code != 200 {
		t.Errorf("from the page itself: %d", code)
	}
}

// ---------- looking ----------

func TestDropStaysInTheFolder(t *testing.T) {
	e := newDropEnv(t)
	e.write("secret.txt", "outside")
	e.write("Wedding/beach.jpg", "a picture")
	e.write("Wedding/Day 1/cake.jpg", "cake")
	e.write("Wedding/.hidden.jpg", "hidden")
	e.write("Wedding/.s71-trash/old.jpg", "trash")
	e.write("Wedding/.shelf-versions/beach.jpg/1.jpg", "version")
	e.write("Wedding/"+dropPart(strings.Repeat("a", 32)), "unfinished")
	w := filepath.Join(e.root, "Wedding")
	for name, to := range map[string]string{"out.txt": "../secret.txt", "abs.txt": filepath.Join(e.root, "secret.txt"), "up": "..", "etc": "/etc", "in.jpg": "beach.jpg", "inside": "Day 1"} {
		if err := os.Symlink(to, filepath.Join(w, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(w, "pipe.jpg"), 0o666); err != nil {
		t.Fatal(err)
	}
	asked := []string{}
	e.h.drop.guest.thumb = func(_ context.Context, rel string, _ bool) (*http.Response, error) {
		asked = append(asked, rel)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/jpeg"}}, Body: io.NopCloser(strings.NewReader("small"))}, nil
	}
	v := e.guest(e.link(nil), "Sam")

	if got := v.names(""); fmt.Sprint(got) != "[Day 1 beach.jpg]" {
		t.Errorf("guests see %q", got)
	}
	if got := v.names("Day 1"); fmt.Sprint(got) != "[cake.jpg]" {
		t.Errorf("in a folder guests see %q", got)
	}
	bad := []string{"../secret.txt", "..", ".", "/", "//", "/etc/passwd", "Day 1/../../secret.txt", "Day 1/..", "Day 1/", "/beach.jpg", ".hidden.jpg", ".s71-trash", ".s71-trash/old.jpg", ".shelf-versions/beach.jpg/1.jpg",
		dropPart(strings.Repeat("a", 32)), "out.txt", "abs.txt", "up", "up/secret.txt", "etc", "etc/passwd", "in.jpg", "inside", "inside/cake.jpg", "pipe.jpg", "beach.jpg/x", "beach.jpg\x00", "Day 1\\..\\..\\secret.txt", "..\\secret.txt",
		"%2e%2e/secret.txt", strings.Repeat("a/", 40) + "a", strings.Repeat("a", 300), "\xff\xfe"}
	for _, p := range bad {
		for _, what := range []string{"/list", "/file", "/file?view=1", "/thumb", "/zip"} {
			sep := map[bool]string{true: "&", false: "?"}[strings.Contains(what, "?")]
			if code, b := v.do("GET", what+sep+"p="+url.QueryEscape(p), nil); code != 404 || b != "Not found\n" {
				t.Errorf("%s of %q: %d %.60q", what, p, code, b)
			}
		}
	}
	if len(asked) > 0 {
		t.Errorf("small pictures were asked for: %q", asked)
	}
	for p, want := range map[string]string{"beach.jpg": "a picture", "Day 1/cake.jpg": "cake"} {
		if code, b := v.do("GET", "/file?p="+url.QueryEscape(p), nil); code != 200 || b != want {
			t.Errorf("%s: %d %q", p, code, b)
		}
		if code, b := v.do("GET", "/thumb?p="+url.QueryEscape(p), nil); code != 200 || b != "small" {
			t.Errorf("%s, small: %d %q", p, code, b)
		}
	}
	if fmt.Sprint(asked) != "[Wedding/beach.jpg Wedding/Day 1/cake.jpg]" && fmt.Sprint(asked) != "[Wedding/Day 1/cake.jpg Wedding/beach.jpg]" {
		t.Errorf("asked Shelf for %q", asked)
	}

	// the zip has the same files
	code, b := v.do("GET", "/zip", nil)
	zr, err := zip.NewReader(strings.NewReader(b), int64(len(b)))
	if code != 200 || err != nil {
		t.Fatal(code, err)
	}
	got := []string{}
	for _, f := range zr.File {
		got = append(got, f.Name)
	}
	slices.Sort(got)
	if fmt.Sprint(got) != "[Day 1/cake.jpg beach.jpg]" {
		t.Errorf("the zip has %q", got)
	}

	d := e.dir("Wedding/many")
	for i := range 40 {
		_ = os.WriteFile(filepath.Join(d, strconv.Itoa(i)+".txt"), nil, 0o666)
	}
	old := dropZipMax
	dropZipMax = 41
	t.Cleanup(func() { dropZipMax = old })
	if code, _ := v.do("GET", "/zip", nil); code != 413 {
		t.Errorf("a zip of 42 files, with 41 allowed: %d", code)
	}
	if code, _ := v.do("GET", "/zip?p=many", nil); code != 200 {
		t.Errorf("a zip of 40 files: %d", code)
	}

	// the folder itself becomes a link to somewhere else
	if err := os.Rename(w, w+"2"); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink("/etc", w)
	for _, p := range []string{"/list", "/file?p=passwd", "/zip"} {
		if code, _ := v.do("GET", p, nil); code != 404 {
			t.Errorf("the folder is a link to /etc now, %s: %d", p, code)
		}
	}
	if code, _ := v.do("POST", "/add", map[string]any{"name": "x.jpg", "size": 1}); code != 500 {
		t.Errorf("adding to it: %d", code)
	}
}

func TestDropOnlyAddOnlyLook(t *testing.T) {
	e := newDropEnv(t)
	e.write("Wedding/beach.jpg", "x")
	v := e.guest(e.link(map[string]any{"look": false}), "Sam")
	for _, p := range []string{"/list", "/file?p=beach.jpg", "/thumb?p=beach.jpg", "/zip"} {
		if code, _ := v.do("GET", p, nil); code != 404 {
			t.Errorf("only add, %s: %d", p, code)
		}
	}
	_, out := v.json("POST", "/add", map[string]any{"name": "beach.jpg", "size": 1})
	if _, out = v.json("PUT", "/add/"+out["id"].(string)+"?at=0", []byte("y")); out["done"] != true || out["name"] != nil {
		t.Errorf("the answer tells what's there already: %v", out) // it's "beach (2).jpg"
	}
	v = e.guest(e.link(map[string]any{"add": false}), "Sam")
	if code, _ := v.do("POST", "/add", map[string]any{"name": "x.jpg", "size": 1}); code != 404 {
		t.Errorf("only look, adding: %d", code)
	}
	if fmt.Sprint(v.names("")) != "[beach (2).jpg beach.jpg]" {
		t.Errorf("%q", v.names(""))
	}
	// Shelf set to read only is stronger than a link.
	l := e.link(nil)
	t.Setenv("SHELF_READONLY", "true")
	v = e.guest(l, "Sam")
	if code, i := v.json("GET", "/info", nil); code != 200 || i["add"] != false {
		t.Errorf("read only: %d %v", code, i)
	}
	if code, _ := v.do("POST", "/add", map[string]any{"name": "x.jpg", "size": 1}); code != 404 {
		t.Errorf("read only, adding: %d", code)
	}
}

// A guest's file never runs as a page on the guests' address.
func TestDropNothingRuns(t *testing.T) {
	e := newDropEnv(t)
	evil := "<html><script>alert(1)</script>"
	files := map[string]string{ // name -> type it may be shown as
		"a.html": "", "a.htm": "", "a.xhtml": "", "a.svg": "", "a.svgz": "", "a.pdf": "", "a.xml": "", "a.js": "", "a.css": "", "a.txt": "", "a.mhtml": "", "a.swf": "", "a": "", "a.jpg.html": "", "a.shtml": "", "a.wasm": "", "a.json": "",
		"a.jpg": "image/jpeg", "b.JPG": "image/jpeg", "a.html.png": "image/png", "a.gif": "image/gif", "a.webp": "image/webp", "a.heic": "image/heic", "a.mp4": "video/mp4", "a.mov": "video/quicktime", "a.mp3": "audio/mpeg",
	}
	for n := range files {
		e.write("Wedding/"+n, evil)
	}
	v := e.guest(e.link(nil), "Sam")
	for n, ct := range files {
		for _, view := range []string{"", "&view=1", "&view=true", "&view=1&type=text/html"} {
			code, _ := v.do("GET", "/file?p="+url.QueryEscape(n)+view, nil)
			hd := v.last.Header
			inline := ct != "" && strings.Contains(view+"&", "&view=1&")
			want := ct
			if want == "" {
				want = "application/octet-stream"
			}
			how, _, _ := strings.Cut(hd.Get("Content-Disposition"), ";")
			if code != 200 || hd.Get("Content-Type") != want || (how == "inline") != inline || !inline && how != "attachment" {
				t.Errorf("%s%s: %d %s %s", n, view, code, hd.Get("Content-Type"), hd.Get("Content-Disposition"))
			}
			if hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("Content-Security-Policy") != "default-src 'none'; sandbox; frame-ancestors 'none'" {
				t.Errorf("%s: %v", n, hd)
			}
		}
	}
	// a name that tries to add a header
	e.write("Wedding/a\"; filename=b.html", evil)
	v.do("GET", "/file?p="+url.QueryEscape("a\"; filename=b.html"), nil)
	if d := v.last.Header.Get("Content-Disposition"); d != `attachment; filename="a\"; filename=b.html"` {
		t.Error(d)
	}
	// the page itself
	r, _ := http.Get(e.url + "/")
	r.Body.Close()
	csp := r.Header.Get("Content-Security-Policy")
	for _, s := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'"} {
		if !strings.Contains(csp, s) {
			t.Errorf("the page's policy is %q", csp)
		}
	}
	if strings.Contains(csp, "unsafe") {
		t.Error(csp)
	}
	// what Shelf answers is only used as a picture
	e.h.drop.guest.thumb = func(context.Context, string, bool) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/svg+xml"}}, Body: io.NopCloser(strings.NewReader(evil))}, nil
	}
	if code, _ := v.do("GET", "/thumb?p=a.jpg", nil); code != 404 {
		t.Errorf("a small picture that isn't a JPEG: %d", code)
	}
	// parts of a file, for videos
	if code, b := v.do("GET", "/file?p=a.mp4&view=1", nil, "Range", "bytes=1-4"); code != 206 || b != "html" {
		t.Errorf("a range: %d %q", code, b)
	}
	if v.last.Header.Get("X-Accel-Buffering") != "no" {
		t.Error("nginx may fetch the whole file ahead, and send it on after the link has ended")
	}
}

// ---------- adding ----------

func TestDropNames(t *testing.T) {
	long := strings.Repeat("ä", 300)
	for in, want := range map[string]string{
		"IMG_0001.jpg": "IMG_0001.jpg", "Été à la plage.jpg": "Été à la plage.jpg", "写真.png": "写真.png",
		"../../etc/passwd": "", "a/b.jpg": "a_b.jpg", `C:\x\b.jpg`: "C__x_b.jpg", "a\u2215b\u2044c\uff0fd\uff3ce\u29f8.jpg": "a_b_c_d_e_.jpg",
		"a\x00b\r\n\t.jpg": "ab.jpg", "a\u202egpj.exe": "agpj.exe", "a\u200b\ufeffb.jpg": "ab.jpg", "a\u00a0 b.jpg": "a b.jpg", "\xff.jpg": "_.jpg", "a\u3164.jpg": "a.jpg",
		"": "", " ": "", ".": "", "..": "", "...": "", ".htaccess": "", " .hidden": "", "\u200b.hidden": "", "\u2024hidden": "", "\uff0e\uff0e": "", dropPart(strings.Repeat("a", 32)): "",
		"photo.jpg. . ": "photo.jpg", "CON": "_CON", "nul.txt": "_nul.txt", "com1 .jpg": "_com1 .jpg", "LPT9": "_LPT9", "console.jpg": "console.jpg", `a<b>"c"|d?*.jpg`: "a_b__c__d__.jpg",
		"desktop.ini": "", "Desktop.INI": "", "x.lnk": "", "x.LNK.": "", "x.l\u200bnk": "", "x.scf": "", "x.url": "", "x.library-ms": "", "autorun.inf": "",
		long + ".jpeg":       strings.Repeat("ä", 97) + ".jpeg",
		"a." + long:          "a." + strings.Repeat("ä", 99),
		"IMG (2).tar.gz":     "IMG (2).tar.gz",
		"a  \u2003  b.jpg":   "a b.jpg",
		"-rf":                "-rf",
		"a\u2028b\u2029.jpg": "ab.jpg",
	} {
		got, err := dropName(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
		if got != "" && (!dropVisible(got) || len(got) > dropNameMax || strings.ContainsAny(got, `/\`)) {
			t.Errorf("%q gives %q", in, got)
		}
	}
}

func TestDropAdding(t *testing.T) {
	e := newDropEnv(t)
	e.write("Wedding/beach.jpg", "the owner's")
	l := e.link(nil)
	v := e.guest(l, "Sam \u202e<i>")
	big := bytes.Repeat([]byte("0123456789abcdef"), (dropPiece*2+16000)/16)

	if n := v.put("beach.jpg", []byte("a guest's")); n != "beach (2).jpg" {
		t.Errorf("a name that's taken became %q", n)
	}
	if n := v.put("beach.jpg", big); n != "beach (3).jpg" {
		t.Errorf("a name that's taken twice became %q", n)
	}
	if b, _ := os.ReadFile(filepath.Join(e.root, "Wedding/beach.jpg")); string(b) != "the owner's" {
		t.Error("a guest replaced a file")
	}
	b, _ := os.ReadFile(filepath.Join(e.root, "Wedding/beach (3).jpg"))
	if !bytes.Equal(b, big) {
		t.Error("the large file isn't the same")
	}
	fi, _ := os.Stat(filepath.Join(e.root, "Wedding/beach (3).jpg"))
	if fi.ModTime().UTC().Format("2006-01-02 15:04") != "2024-05-06 07:08" {
		t.Errorf("its date: %v", fi.ModTime())
	}

	// The same name at the same moment, many times: every file is kept.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() { e.guest(l, "Guest"+strconv.Itoa(i)).put("same.jpg", []byte(strconv.Itoa(i))) })
	}
	wg.Wait()
	texts := map[string]bool{}
	list, _ := filepath.Glob(filepath.Join(e.root, "Wedding/same*.jpg"))
	for _, p := range list {
		b, _ := os.ReadFile(p)
		texts[string(b)] = true
	}
	if len(list) != 8 || len(texts) != 8 {
		t.Errorf("of 8 files, %d are there: %v", len(texts), list)
	}
	if left, _ := filepath.Glob(filepath.Join(e.root, "Wedding/.*")); len(left) > 0 {
		t.Errorf("left over: %v", left)
	}

	// What the owner sees.
	_, out := e.owner("GET", "/api/drop/links/"+l.id+"/added", nil)
	added := out["added"].([]any)
	last := added[len(added)-1].(map[string]any)
	if len(added) != 10 || last["by"] != "Sam <i>" || last["file"] != "beach (2).jpg" || last["size"] != 9.0 || last["from"] != "127.0.0.1" {
		t.Errorf("added: %d, the first %v", len(added), last)
	}
	_, out = e.owner("GET", "/api/drop", nil)
	x := out["links"].([]any)[0].(map[string]any)
	if x["files"] != 10.0 || x["bytes"] != float64(9+len(big)+8) || x["opened"] != 9.0 {
		t.Errorf("the link: %v", x)
	}
	// It's saved, though a little later.
	e.h.drop.store.flush()
	s := &dropStore{dir: e.h.drop.store.dir}
	s.load()
	if g, ok := s.link(l.id); !ok || g.Files != 10 || len(g.Added) != 10 {
		t.Errorf("saved: %+v", g)
	}
}

// Disks without hard links (some network shares, exFAT) take another way to the same result.
func TestDropPlaceWithoutLinks(t *testing.T) {
	e := newDropEnv(t)
	e.write("Wedding/a.jpg", "old")
	d, err := openDrop(e.root, "Wedding")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	noLinks := func(string, string) error { return syscall.EPERM }
	id := strings.Repeat("b", 32)
	e.write("Wedding/"+dropPart(id), "new")
	if n, err := d.placeWith(noLinks, id, "a.jpg"); err != nil || n != "a (2).jpg" {
		t.Fatal(n, err)
	}
	for n, want := range map[string]string{"a.jpg": "old", "a (2).jpg": "new"} {
		if b, _ := os.ReadFile(filepath.Join(e.root, "Wedding", n)); string(b) != want {
			t.Errorf("%s: %q", n, b)
		}
	}
	if n, err := d.placeWith(noLinks, strings.Repeat("c", 32), "b.jpg"); err == nil {
		t.Errorf("placed something that isn't there as %s", n)
	}
	if _, err := os.Stat(filepath.Join(e.root, "Wedding/b.jpg")); err == nil {
		t.Error("an empty file stays")
	}
}

// A connection that breaks in the middle of a piece: what came stays, and the rest follows.
func TestDropResume(t *testing.T) {
	e := newDropEnv(t)
	l := e.link(nil)
	v := e.guest(l, "Sam")
	data := bytes.Repeat([]byte("abcdefghijklmnop"), (dropPiece+4<<20)/16)
	_, out := v.json("POST", "/add", map[string]any{"name": "film.mp4", "size": len(data)})
	id := out["id"].(string)
	path := "/g/" + l.id + "/add/" + id

	c, err := net.Dial("tcp", strings.TrimPrefix(e.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(c, "PUT %s?at=0 HTTP/1.1\r\nHost: x\r\nX-Drop: 1\r\nCookie: %s=%s\r\nContent-Length: %d\r\n\r\n", path, dropCookie, v.cookies()[0].Value, dropPiece)
	if _, err := c.Write(data[:3<<20]); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	// It isn't there yet for anyone, and a second piece at the same time has to wait.
	if got := v.names(""); len(got) != 0 {
		t.Errorf("an unfinished file is visible: %q", got)
	}
	if code, o := v.json("PUT", "/add/"+id+"?at=0", []byte("zzz")); code != 409 || o["busy"] != true {
		t.Errorf("two pieces at once: %d %v", code, o)
	}
	c.Close()
	var at float64
	for range 100 {
		_, o := v.json("GET", "/add/"+id, nil)
		at, _ = o["at"].(float64)
		if code, _ := v.do("PUT", "/add/"+id+"?at=1", []byte("z")); code == 409 && at > 0 && !e.busy(id) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if at != 3<<20 {
		t.Fatalf("%v bytes were kept, not %d", at, 3<<20)
	}
	// The hub starts again: it still knows the upload.
	e.h.drop.store.flush()
	e.h.drop.store.load()

	for _, bad := range []string{"0", "1", "-5", "x", "", strconv.Itoa(len(data)), "9223372036854775807"} {
		if code, _ := v.do("PUT", "/add/"+id+"?at="+bad, []byte("zz")); code != 409 && code != 400 {
			t.Errorf("a piece at %q: %d", bad, code)
		}
	}
	if code, _ := v.do("PUT", "/add/"+id+"?at="+strconv.Itoa(3<<20), data[3<<20:3<<20+dropPiece+1]); code != 400 {
		t.Errorf("a piece that's too large: %d", code)
	}
	if code, _ := v.do("PUT", "/add/"+id+"?at="+strconv.Itoa(3<<20), append(data[3<<20:len(data):len(data)], 'x')); code != 400 {
		t.Errorf("more than the file's size: %d", code)
	}
	for pos := 3 << 20; pos < len(data); {
		end := min(len(data), pos+dropPiece)
		code, o := v.json("PUT", "/add/"+id+"?at="+strconv.Itoa(pos), data[pos:end])
		if code != 200 {
			t.Fatal(code, o)
		}
		pos = end
	}
	b, _ := os.ReadFile(filepath.Join(e.root, "Wedding/film.mp4"))
	if !bytes.Equal(b, data) {
		t.Error("the file isn't the same")
	}
	// A file that's complete but couldn't be put in its place: an empty piece at the end does it.
	_, out = v.json("POST", "/add", map[string]any{"name": "late.txt", "size": 3})
	late := out["id"].(string)
	e.write("Wedding/"+dropPart(late), "abc")
	if code, o := v.json("PUT", "/add/"+late+"?at=3", nil); code != 200 || o["name"] != "late.txt" {
		t.Errorf("finishing: %d %v", code, o)
	}
	_ = os.Remove(filepath.Join(e.root, "Wedding/late.txt"))
	// The last answer may have got lost: asking again gives it again, and doesn't add it twice.
	for _, m := range []string{"GET", "PUT"} {
		if code, o := v.json(m, "/add/"+id+"?at=0", []byte("abc")); code != 200 || o["done"] != true || o["name"] != "film.mp4" {
			t.Errorf("%s after the end: %d %v", m, code, o)
		}
	}
	if got := v.names(""); len(got) != 1 {
		t.Errorf("%q", got)
	}
}

func (e *dropEnv) busy(id string) bool {
	s := e.h.drop.store
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ups[id] != nil && s.ups[id].busy
}

func TestDropLimits(t *testing.T) {
	e := newDropEnv(t)
	mb := 1 << 20
	l := e.link(map[string]any{"maxBytes": 5 * mb, "maxFile": 2 * mb})
	v := e.guest(l, "Sam")
	add := func(v *dropVisitor, size int) (int, map[string]any) {
		return v.json("POST", "/add", map[string]any{"name": "a.jpg", "size": size})
	}
	if code, o := add(v, 2*mb+1); code != 413 || !strings.Contains(fmt.Sprint(o["error"]), "2 MB") {
		t.Errorf("a file that's too large: %d %v", code, o)
	}
	for _, n := range []int{0, -1} {
		if code, _ := add(v, n); code != 422 {
			t.Errorf("a file of %d bytes: %d", n, code)
		}
	}
	v.put("a.jpg", make([]byte, 2*mb))
	_, o := add(v, 2*mb) // on its way: its room is taken
	if code, x := add(v, 2*mb); code != 413 || !strings.Contains(fmt.Sprint(x["error"]), "5 MB") {
		t.Errorf("more than the link takes: %d %v", code, x)
	}
	if code, i := v.json("GET", "/info", nil); code != 200 || i["left"] != float64(mb) {
		t.Errorf("left: %v", i["left"])
	}
	if code, _ := v.do("DELETE", "/add/"+o["id"].(string), nil); code != 200 {
		t.Error("cancelling:", code)
	}
	if left, _ := filepath.Glob(filepath.Join(e.root, "Wedding/.*")); len(left) > 0 {
		t.Errorf("left after cancelling: %v", left)
	}
	if code, _ := add(v, 2*mb); code != 200 {
		t.Errorf("after cancelling: %d", code)
	}
	// What the owner moves away still counts.
	_ = os.Remove(filepath.Join(e.root, "Wedding/a.jpg"))
	if code, _ := add(v, 2*mb); code != 413 {
		t.Error("the limit is what was added, not what's left of it")
	}

	// unfinished uploads
	l = e.link(nil)
	v = e.guest(l, "Sam")
	for i := range dropGuestUps {
		if code, _ := add(v, mb); code != 200 {
			t.Fatalf("upload %d: %d", i, code)
		}
	}
	if code, _ := add(v, mb); code != 503 || v.last.Header.Get("Retry-After") != "" && code == 200 {
		t.Errorf("one more than a guest may: %d", code)
	}
	if code, _ := add(e.guest(l, "Ann"), mb); code != 200 {
		t.Errorf("another guest: %d", code)
	}
	for i := range 10 { // many names don't help
		w := e.guest(l, "Guest"+strconv.Itoa(i))
		for range dropGuestUps {
			add(w, mb)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(e.root, "Wedding/.*")); len(left) > dropLinkOpen+1 {
		t.Errorf("%d unfinished uploads", len(left))
	}
	// after an hour without a piece they make way
	s := e.h.drop.store
	s.mu.Lock()
	for _, u := range s.ups {
		u.Last = time.Now().Add(-2 * time.Hour)
	}
	s.mu.Unlock()
	if code, _ := add(v, mb); code != 200 {
		t.Errorf("after an hour: %d", code)
	}

	// The hub as a whole takes 200. Then old ones of other links make way too, but only then.
	other := e.guest(e.link(nil), "Kim")
	s.mu.Lock()
	n := 0
	for id, u := range s.ups {
		if u.done != "" {
			delete(s.ups, id) // these don't count
		}
	}
	for i := 0; len(s.ups) < dropMaxOpen; i++ {
		id := randHex(16)
		s.ups[id] = &dropUpload{ID: id, Link: l.id, Guest: "g" + strconv.Itoa(i), Name: "x", Size: 1, Last: time.Now()}
		n++
	}
	for _, u := range s.ups {
		u.Last = time.Now()
	}
	s.mu.Unlock()
	if code, _ := add(other, mb); n < 100 || code != 503 {
		t.Errorf("one more than all links may: %d", code)
	}
	s.mu.Lock()
	for _, u := range s.ups {
		u.Last = time.Now().Add(-2 * time.Hour)
	}
	s.mu.Unlock()
	if code, _ := add(other, mb); code != 200 {
		t.Errorf("after an hour, all links: %d", code)
	}

	// number of files
	s.mu.Lock()
	s.findLocked(l.id).Files = dropMaxFiles
	s.mu.Unlock()
	if code, _ := add(v, mb); code != 413 {
		t.Errorf("one file too many: %d", code)
	}
}

func TestDropFullDisk(t *testing.T) {
	const gb = 1 << 30
	for _, x := range [][3]int64{{gb, 10 * gb, 0}, {100 * gb, 20 * 1024 * gb, 90 * gb}, {30 * gb, 100 * gb, 25 * gb}} {
		if got := dropRoom(x[0], x[1]); got != x[2] {
			t.Errorf("%d GB free of %d: room for %d", x[0]/gb, x[1]/gb, got/gb)
		}
	}
	e := newDropEnv(t)
	v := e.guest(e.link(nil), "Sam")
	room := int64(10)
	e.h.drop.guest.room = func(free, size int64) int64 {
		if free <= 0 || size < free {
			t.Errorf("free %d of %d", free, size)
		}
		return room
	}
	if code, o := v.json("POST", "/add", map[string]any{"name": "a.jpg", "size": 11}); code != 507 || !strings.Contains(fmt.Sprint(o["error"]), "no room") {
		t.Errorf("a file that doesn't fit: %d %v", code, o)
	}
	if left, _ := filepath.Glob(filepath.Join(e.root, "Wedding/.*")); len(left) > 0 {
		t.Errorf("left: %v", left)
	}
	_, o := v.json("POST", "/add", map[string]any{"name": "a.jpg", "size": 10})
	room = 5 // someone else filled it meanwhile
	if code, _ := v.do("PUT", "/add/"+o["id"].(string)+"?at=0", []byte("0123456789")); code != 507 {
		t.Errorf("a piece that doesn't fit: %d", code)
	}
	room = 100
	if code, _ := v.do("PUT", "/add/"+o["id"].(string)+"?at=0", []byte("0123456789")); code != 200 {
		t.Errorf("when there is room again: %d", code)
	}
}

func TestDropSlots(t *testing.T) {
	s := newDropSlots(2, 20)
	var free []func()
	n := 0
	for i := range 12 { // one address with many names
		if f, ok := s.take("g"+strconv.Itoa(i), "203.0.113.5"); ok {
			free = append(free, f)
			n++
		}
	}
	if n != 2*dropPerAddr {
		t.Errorf("one address got %d", n)
	}
	a, ok1 := s.take("sam", "203.0.113.6")
	b, ok2 := s.take("sam", "203.0.113.6")
	_, ok3 := s.take("sam", "203.0.113.7")
	if !ok1 || !ok2 || ok3 {
		t.Error("a guest's own limit", ok1, ok2, ok3)
	}
	a()
	b()
	for _, f := range free {
		f()
	}
	if len(s.by) != 0 || s.n != 0 {
		t.Errorf("left: %v", s.by)
	}
	for i := range 30 {
		if _, ok := s.take(strconv.Itoa(i), strconv.Itoa(i)); ok != (i < 20) {
			t.Fatalf("number %d: %v", i, ok)
		}
	}

	// One link never gets everything: there is room for the guests of another.
	l := newDropSlots(1, 4)
	for i := range 5 {
		if _, ok := l.takeFor("party", "p"+strconv.Itoa(i), strconv.Itoa(i)); ok != (i < 3) {
			t.Errorf("guest %d of one link: %v", i, ok)
		}
	}
	if _, ok := l.takeFor("other", "sam", "x"); !ok {
		t.Error("a guest of another link was shut out")
	}

	// On the port: many downloads at once are turned away, not queued without end.
	e := newDropEnv(t)
	v := e.guest(e.link(nil), "Sam")
	e.h.drop.guest.sends.all = 0
	if code, _ := v.do("GET", "/file?p=x", nil); code != 503 || v.last.Header.Get("Retry-After") == "" {
		t.Errorf("busy: %d", code)
	}
}

// The country firewall and its neutral page are in front of the guests' port too.
func TestDropFirewall(t *testing.T) {
	fw, _ := testFirewall(t)
	fw.apply(FirewallState{Mode: "block", Countries: []string{"RU"}})
	srv := testHub(t).drop.guest.server(fw)
	for from, want := range map[string]int{"5.1.2.3": 403, "94.200.1.1": 200, "192.168.1.20": 200} {
		r := preq("GET", from, "/", "")
		w := pcall(srv.Handler, r)
		if w.Code != want {
			t.Errorf("a guest from %s: %d", from, w.Code)
		}
		if b := strings.ToLower(w.Body.String()); strings.Contains(b, "s71") || strings.Contains(b, "unraid") {
			t.Errorf("the page says what runs here: %s", b)
		}
	}
}

func TestDropServerLimits(t *testing.T) {
	e := newDropEnv(t)
	srv := e.h.drop.guest.server(nil)
	if srv.ReadHeaderTimeout <= 0 || srv.ReadHeaderTimeout > 20*time.Second || srv.ReadTimeout <= 0 || srv.WriteTimeout <= 0 || srv.IdleTimeout <= 0 {
		t.Error("a request can take for ever")
	}
	r, _ := http.NewRequest("GET", e.url+"/", nil)
	r.Header.Set("X-Long", strings.Repeat("a", 64<<10))
	res, err := http.DefaultClient.Do(r)
	if err == nil {
		res.Body.Close()
		if res.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
			t.Errorf("64 KB of headers: %d", res.StatusCode)
		}
	}
	v := e.visitor(e.link(nil))
	if code, _ := v.do("POST", "/open", map[string]any{"key": strings.Repeat("a", 20<<10)}); code != 400 {
		t.Errorf("a long body: %d", code)
	}
	// connections of one address
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	dc := &dropConns{Listener: l, slots: newDropSlots(2, 2)}
	go func() {
		for {
			if _, err := dc.Accept(); err != nil {
				return
			}
		}
	}()
	open := 0
	for range 5 {
		c, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		if _, err := c.Read(make([]byte, 1)); err != io.EOF && !strings.Contains(err.Error(), "reset") {
			open++
		}
	}
	if open != 2 {
		t.Errorf("%d connections of at most 2", open)
	}
}

// Ending a link stops what's going on.
func TestDropEndsTransfers(t *testing.T) {
	e := newDropEnv(t)
	l := e.link(nil)
	v := e.guest(l, "Sam")
	_, out := v.json("POST", "/add", map[string]any{"name": "a.jpg", "size": 4})
	id := out["id"].(string)
	v.do("PUT", "/add/"+id+"?at=0", []byte("ab"))
	e.owner("POST", "/api/drop/links/"+l.id+"/end", nil)
	if code, _ := v.do("PUT", "/add/"+id+"?at=2", []byte("cd")); code != 404 {
		t.Errorf("a piece after the end: %d", code)
	}
	if left, _ := os.ReadDir(filepath.Join(e.root, "Wedding")); len(left) > 0 {
		t.Errorf("left: %v", left)
	}

	// So does a change that takes away what is being done, and a new password.
	s := e.h.drop.store
	l = e.link(nil)
	was, _ := s.link(l.id)
	if !s.live(&was, true) || !s.live(&was, false) {
		t.Error("an open link isn't live")
	}
	for _, x := range []struct {
		change    map[string]any
		add, look bool
	}{{map[string]any{"look": true}, false, true}, {map[string]any{"add": true}, true, false}, {map[string]any{"look": true, "add": true, "password": "confetti"}, false, false}} {
		in := map[string]any{"ends": dropDay(3), "maxBytes": 1 << 30, "maxFile": 1 << 30}
		for k, v := range x.change {
			in[k] = v
		}
		if code, o := e.owner("PUT", "/api/drop/links/"+l.id, in); code != 200 {
			t.Fatal(code, o)
		}
		if a, b := s.live(&was, true), s.live(&was, false); a != x.add || b != x.look {
			t.Errorf("after %v: add %v, look %v", x.change, a, b)
		}
	}

	live := true
	w := httptest.NewRecorder()
	b := &dropBody{ResponseWriter: w, rc: http.NewResponseController(w), live: func() bool { return live }, end: time.Now().Add(time.Hour)}
	if _, err := b.Write([]byte("a")); err != nil {
		t.Error(err)
	}
	live, b.next = false, time.Time{}
	if _, err := b.Write([]byte("a")); err == nil {
		t.Error("a download goes on after the end")
	}
	in := &dropInput{r: strings.NewReader("abc"), rc: http.NewResponseController(w), live: func() bool { return live }, end: time.Now().Add(time.Hour)}
	if _, err := in.Read(make([]byte, 1)); err == nil {
		t.Error("an upload goes on after the end")
	}
	live, in.end = true, time.Now().Add(-time.Second)
	if _, err := in.Read(make([]byte, 1)); err == nil {
		t.Error("a piece can take for ever")
	}
}

func TestDropTidy(t *testing.T) {
	e := newDropEnv(t)
	l := e.link(nil)
	v := e.guest(l, "Sam")
	start := func() string {
		_, out := v.json("POST", "/add", map[string]any{"name": "a.jpg", "size": 4})
		return out["id"].(string)
	}
	old, fresh := start(), start()
	s := e.h.drop.store
	s.mu.Lock()
	s.ups[old].Last = time.Now().Add(-25 * time.Hour)
	s.mu.Unlock()
	day := time.Now().Add(-25 * time.Hour)
	for n, at := range map[string]time.Time{dropPart(strings.Repeat("d", 32)): day, dropPart(strings.Repeat("e", 32)): time.Now(), ".s71-drop-mine.part": day, ".shelf-part-1": day, "old.jpg": day} {
		e.write("Wedding/"+n, "x")
		_ = os.Chtimes(filepath.Join(e.root, "Wedding", n), at, at)
	}
	e.h.drop.guest.tidy(true)
	var got []string
	list, _ := os.ReadDir(filepath.Join(e.root, "Wedding"))
	for _, x := range list {
		got = append(got, x.Name())
	}
	want := []string{dropPart(fresh), dropPart(strings.Repeat("e", 32)), ".s71-drop-mine.part", ".shelf-part-1", "old.jpg"}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("left %q\nwant %q", got, want)
	}
	if code, _ := v.do("GET", "/add/"+old, nil); code != 404 {
		t.Errorf("the old upload: %d", code)
	}
}

// What guests add belongs to PUID:PGID, and only what they may read is read. Needs root, as in the
// container.
func TestDropRights(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	e := newDropEnv(t)
	e.h.cfg.PUID, e.h.cfg.PGID = 99, 100
	e.h.drop.guest.uid, e.h.drop.guest.gid = 99, 100
	old := syscall.Umask(0o002)
	t.Cleanup(func() { syscall.Umask(old) })
	w := filepath.Join(e.root, "Wedding")
	_ = os.Chown(w, 99, 100)
	_ = os.Chown(e.root, 99, 100)
	for d := filepath.Dir(e.root); d != "/" && d != filepath.Clean(os.TempDir()); d = filepath.Dir(d) {
		_ = os.Chmod(d, 0o755) // the way there
	}
	e.write("Wedding/root.jpg", "only the hub's own user may read this")
	_ = os.Chmod(filepath.Join(w, "root.jpg"), 0o600)
	e.write("Wedding/group.jpg", "root's group")
	_ = os.Chown(filepath.Join(w, "group.jpg"), 0, 0)
	_ = os.Chmod(filepath.Join(w, "group.jpg"), 0o640)
	v := e.guest(e.link(nil), "Sam")
	for _, n := range []string{"root.jpg", "group.jpg"} {
		if code, _ := v.do("GET", "/file?p="+n, nil); code != 404 {
			t.Errorf("%s: %d", n, code)
		}
	}
	name := v.put("a.jpg", []byte("abc"))
	fi, err := os.Stat(filepath.Join(w, name))
	if err != nil {
		t.Fatal(err)
	}
	if st := fi.Sys().(*syscall.Stat_t); st.Uid != 99 || st.Gid != 100 || fi.Mode().Perm() != 0o664 {
		t.Errorf("the file is %d:%d %v", st.Uid, st.Gid, fi.Mode())
	}
	if code, out := e.owner("POST", "/api/drop/folders", map[string]any{"path": "", "name": "New"}); code != 200 {
		t.Fatal(code, out)
	}
	fi, _ = os.Stat(filepath.Join(e.root, "New"))
	if st := fi.Sys().(*syscall.Stat_t); st.Uid != 99 || st.Gid != 100 || fi.Mode().Perm() != 0o775 {
		t.Errorf("the folder is %d:%d %v", st.Uid, st.Gid, fi.Mode())
	}
	// a folder that PUID can't write to is told to the owner, not to the guests
	_ = os.Mkdir(filepath.Join(e.root, "Locked"), 0o755)
	if code, out := e.owner("POST", "/api/drop/links", map[string]any{"folder": "Locked", "look": true, "add": true, "ends": dropDay(1), "maxBytes": 1 << 30, "maxFile": 1 << 30}); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "PUID") {
		t.Errorf("a folder without rights: %d %v", code, out["error"])
	}

	// The rest of the hub keeps its own rights: the threads that gave them up are gone.
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			if err := asFileUser(99, 100, func() error { _, err := os.ReadFile(filepath.Join(w, "root.jpg")); return err }); err == nil {
				t.Error("PUID read root's file")
			}
			if _, err := os.ReadFile(filepath.Join(w, "root.jpg")); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if err := asFileUser(99, 100, func() error { panic("oops") }); err == nil || !strings.Contains(err.Error(), "oops") {
		t.Errorf("a panic: %v", err)
	}
}

// ---------- backup ----------

func TestDropBackup(t *testing.T) {
	e := newDropEnv(t)
	h := e.h
	h.syncServer, h.calendars = newSyncServer(h), newCalendars(h)
	h.backups = newBackups(h)
	t.Setenv("DROP_LISTEN", "127.0.0.1:"+freePort(t))
	t.Cleanup(h.drop.Stop)
	h.drop.Apply()
	l := e.link(map[string]any{"password": "confetti"})
	other := e.link(nil)
	e.guest(other, "Sam").put("a.jpg", []byte("abc"))
	h.drop.store.flush()
	_, out := e.guest(other, "Ann").json("POST", "/add", map[string]any{"name": "b.jpg", "size": 5})
	if out["id"] == nil {
		t.Fatal(out)
	}

	parts := slices.DeleteFunc(h.backups.parts(), func(p Part) bool { return p.ID != dropApp })
	if len(parts) != 1 {
		t.Fatal("Drop isn't in the backups")
	}
	name, err := h.backups.run(&Job{}, "part", parts)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(h.cfg.BackupDir, name)
	zr, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if strings.Contains(f.Name, "a.jpg") || strings.Contains(f.Name, "uploads") {
			t.Errorf("the backup has %s", f.Name)
		}
	}
	zr.Close()

	e.owner("DELETE", "/api/drop/links/"+l.id, nil)
	m, err := readManifest(file, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.backups.restore(&Job{}, file, "", m, []string{dropApp}, false); err != nil {
		t.Fatal(err)
	}
	if code, o := e.visitor(l).do("POST", "/open", map[string]any{"key": l.key, "name": "Sam", "password": "confetti"}); code != 200 {
		t.Errorf("the restored link: %d %s", code, o)
	}
	if x, ok := h.drop.store.link(other.id); !ok || x.Files != 1 || len(x.Added) != 1 {
		t.Errorf("the restored list: %+v", x)
	}
	if h.drop.srv == nil {
		t.Error("the port stays closed after a restore")
	}
	if fi, _ := os.Stat(h.drop.store.linksFile()); fi.Mode().Perm() != 0o600 {
		t.Error("restored with other rights:", fi.Mode())
	}
	// a request that was going on meanwhile doesn't write the old links over the restored ones
	h.drop.pause()
	h.drop.store.mu.Lock()
	h.drop.store.list = nil
	h.drop.store.saveSoonLocked()
	h.drop.store.mu.Unlock()
	h.drop.store.flush()
	h.drop.reload()
	if _, ok := h.drop.store.link(l.id); !ok {
		t.Error("the restored links were written over")
	}
	// the address and the switch are in the hub's own part
	b, _ := json.Marshal(h.store.Get())
	if !strings.Contains(string(b), `"drop":{"on":true,"address":"https://share.example.com"}`) {
		t.Error("the settings aren't in the hub's state")
	}
}

// A piece that was changed on its way isn't kept: the page is told where to go on.
func TestDropDamagedPiece(t *testing.T) {
	e := newDropEnv(t)
	l := e.link(nil)
	v := e.guest(l, "Sam")
	data := bytes.Repeat([]byte("0123456789"), 60_000)
	_, out := v.json("POST", "/add", map[string]any{"name": "a.bin", "size": len(data)})
	id := out["id"].(string)
	put := func(at int, b []byte, sum string) (int, map[string]any) {
		code, text := v.do("PUT", fmt.Sprintf("/add/%s?at=%d", id, at), b, "X-Sum", sum)
		var o map[string]any
		_ = json.Unmarshal([]byte(text), &o)
		return code, o
	}
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	if c, o := put(0, data[:200_000], sum(data[:200_000])); c != 200 || o["at"] != 200_000. {
		t.Fatal(c, o)
	}
	bad := bytes.Clone(data[200_000:400_000])
	bad[5]++
	if c, o := put(200_000, bad, sum(data[200_000:400_000])); c != 409 || o["at"] != 200_000. {
		t.Fatal("a damaged piece:", c, o)
	}
	if _, o := v.json("GET", "/add/"+id, nil); o["at"] != 200_000. {
		t.Fatal("it was kept:", o)
	}
	if c, o := put(200_000, data[200_000:], sum(data[200_000:])); c != 200 || o["done"] != true {
		t.Fatal(c, o)
	}
}
