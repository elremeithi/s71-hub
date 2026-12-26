package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// guideSteps reads every step out of the page's list: "pihole.connect" and whether you tick it yourself.
func guideSteps(t *testing.T) (steps map[string]bool, guides []string) {
	b, err := os.ReadFile("web/assets/guides_list.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	src = src[strings.Index(src, "const GUIDES = ["):]
	src = src[:strings.Index(src, "\n];")]
	steps = map[string]bool{}
	top := regexp.MustCompile(`(?m)^  \{ id: '([a-z]+)'`)
	at := top.FindAllStringSubmatchIndex(src, -1)
	step := regexp.MustCompile(`\{ id: '([a-z]+)',([^{]{0,40}?)( by: 'me',)?( opt: true,)?( by: 'me',)? t: '`)
	for i, m := range at {
		end := len(src)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		id, part := src[m[2]:m[3]], src[m[3]:end]
		guides = append(guides, id)
		for _, s := range step.FindAllStringSubmatch(part, -1) {
			steps[id+"."+s[1]] = strings.Contains(s[0], "by: 'me'")
		}
	}
	return steps, guides
}

// Every step that ticks itself has to be one that the hub tells, and the other way round.
func TestGuidesKnowTheirSteps(t *testing.T) {
	steps, guides := guideSteps(t)
	if len(guides) < 35 || len(steps) < 60 {
		t.Fatalf("read %d guides and %d steps out of the list", len(guides), len(steps))
	}
	src, _ := os.ReadFile("guides.go")
	told := map[string]bool{}
	for _, m := range regexp.MustCompile(`is\("([a-z]+\.[a-z]+)"`).FindAllStringSubmatch(string(src), -1) {
		told[m[1]] = true
	}
	for s, me := range steps {
		if me && told[s] {
			t.Errorf("%s is ticked by hand, but the hub knows it", s)
		}
		if !me && !told[s] && !strings.HasPrefix(s, "mail.which") && s != "homenet.wake" {
			t.Errorf("%s would never be ticked: guides.go doesn't tell it", s)
		}
		id, step, _ := strings.Cut(s, ".")
		if !guideID.MatchString(id) || !guideStep.MatchString(step) {
			t.Errorf("%s has a name that the hub refuses", s)
		}
	}
	for _, id := range guides {
		if n := strings.Count(strings.Join(guides, " ")+" ", id+" "); n > 1 && id != "links" {
			t.Errorf("two guides are called %s", id)
		}
	}
}

func TestGuides(t *testing.T) {
	shelf := t.TempDir()
	t.Setenv("SHELF_ROOT", shelf)
	t.Setenv("HUB_PUBLIC_URL", "")
	e := newApkEnv(t)
	h, owner := e.h, e.on()
	h.guideRoutes(e.mux)
	var done, seen []string
	list := func(v any) (out []string) {
		l, ok := v.([]any)
		if !ok {
			t.Fatalf("not a list: %v", v)
		}
		for _, x := range l {
			out = append(out, x.(string))
		}
		return out
	}
	look := func() string {
		t.Helper()
		code, v, w := e.call(owner, "GET", "/api/guides", nil)
		if code != 200 {
			t.Fatalf("guides: %d %s", code, w.Body)
		}
		done, seen = list(v["done"]), list(v["seen"])
		return w.Body.String()
	}
	if look(); len(seen) != 0 {
		t.Fatalf("opened on a new hub: %v", seen)
	}
	for _, s := range []string{"pihole.connect", "nginx.connect", "shelf.files", "documents.folder", "calendars.on", "drop.address", "assistant.model", "phone.app"} {
		if slices.Contains(done, s) {
			t.Errorf("%s is done on a new hub", s)
		}
	}
	// what gets set up is ticked by itself
	os.WriteFile(filepath.Join(shelf, "a.txt"), []byte("x"), 0o644)
	h.store.Update(func(st *State) error {
		st.Pihole.URL, st.Nginx.URL, st.Drop.Address = "http://192.168.1.53", "http://192.168.1.10:81", "https://share.example.com"
		st.Offsite.Restored = time.Now()
		return nil
	})
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Phone", "android")
	look()
	for _, s := range []string{"pihole.connect", "nginx.connect", "shelf.files", "drop.address", "offsite.tried", "phone.app"} {
		if !slices.Contains(done, s) {
			t.Errorf("%s isn't ticked: %v", s, done)
		}
	}
	// what the hub can't see is ticked by hand, and remembered, as is that a guide was opened
	put := func(id string, body any) int {
		code, _, _ := e.call(owner, "PUT", "/api/guides/"+id, body)
		return code
	}
	if put("syncserver", map[string]any{"step": "port"}) != 200 || put("pihole", map[string]any{}) != 200 || put("pihole", map[string]any{}) != 200 {
		t.Fatal("ticking failed")
	}
	if look(); !slices.Contains(done, "syncserver.port") || !slices.Equal(seen, []string{"syncserver", "pihole"}) {
		t.Fatalf("after ticking: %v %v", done, seen)
	}
	if put("syncserver", map[string]any{"step": "port", "undo": true}) != 200 {
		t.Fatal("undo failed")
	}
	if look(); slices.Contains(done, "syncserver.port") {
		t.Error("still ticked")
	}
	for _, bad := range []string{"A", "pi-hole", strings.Repeat("x", 40)} {
		if code := put(bad, map[string]any{}); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code := put("pihole", map[string]any{"step": "../x"}); code != 400 {
		t.Errorf("a step's name: %d", code)
	}
	// no guide opens by itself, if you say so
	for _, q := range []bool{true, false} {
		if code, _, _ := e.call(owner, "PUT", "/api/guides", map[string]any{"quiet": q}); code != 200 || h.store.Get().Guides.Quiet != q {
			t.Errorf("quiet %v: %d", q, code)
		}
	}
	// it tells that a setting is there, never the setting
	h.store.Update(func(st *State) error {
		st.Pihole.Password, st.Offsite.Key = "very-secret-1", "very-secret-2"
		return nil
	})
	if body := look(); strings.Contains(body, "very-secret") || strings.Contains(body, "192.168.1.53") {
		t.Errorf("tells a setting: %s", body)
	}
	// the phone's own sign-in can't ask, tick or make a secret
	for _, c := range [][2]string{{"GET", "/api/guides"}, {"PUT", "/api/guides/pihole"}, {"POST", "/api/guides/signin/code"}} {
		r := httptest.NewRequest(c[0], c[1], strings.NewReader("{}"))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		if e.mux.ServeHTTP(w, r); w.Code != 403 {
			t.Errorf("%v from an app: %d", c, w.Code)
		}
	}

	// a secret for the authenticator app: only a try, nothing is switched on
	code, v, _ := e.call(owner, "POST", "/api/guides/signin/code", map[string]any{})
	sec, _ := v["secret"].(string)
	if qr, _ := v["qr"].(string); code != 200 || len(sec) != 32 || !strings.Contains(qr, "<svg") {
		t.Fatalf("%d %v", code, v)
	}
	key, err := totpSecret(sec)
	if err != nil {
		t.Fatal(err)
	}
	try := func(c string) int {
		code, _, _ := e.call(owner, "POST", "/api/guides/signin/code", map[string]any{"secret": sec, "code": c})
		return code
	}
	if try(pplCode(key)) != 200 || try("12345") != 400 || try("") != 400 {
		t.Error("the app's code has to pass, and others not")
	}
	if h.auth.secondStep() != nil || slices.Contains(h.setupDone(), "signin.code") {
		t.Error("a try switched it on")
	}
}
