package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNotices(t *testing.T) {
	h := testHub(t)
	p := filepath.Join(t.TempDir(), "notices.json")
	n := newNotices(h, p)
	now := time.Unix(1_800_000_000, 0)
	n.now = func() time.Time { return now }
	h.clip = newClipboard(h)
	phone := &clipClient{app: true, kind: "android", ch: make(chan clipEvent, 9), kick: make(chan struct{})}
	desk := &clipClient{ch: make(chan clipEvent, 9), kick: make(chan struct{})}
	h.clip.clients[phone], h.clip.clients[desk] = true, true

	fail, ok := func() error { return errors.New("no") }(), error(nil)
	n.add("ALERT", "homenet", "The power is away", "At 14:00.", false)(ok)
	if len(phone.ch) != 1 || len(desk.ch) != 0 {
		t.Fatalf("phones got %d, others %d", len(phone.ch), len(desk.ch))
	}
	ev := <-phone.ch
	if x := ev.data.(Notice); ev.name != "notice" || x.Title != "The power is away" || x.ID == "" || x.Page != "homenet" {
		t.Fatalf("%+v", ev)
	}
	// It happens again: another notice. Sent again only because Unraid didn't take it: not another one.
	now = now.Add(time.Minute)
	n.add("ALERT", "homenet", "The power is away", "At 14:00.", false)(fail)
	n.add("ALERT", "homenet", "The power is away", "At 14:01.", false)(fail)
	if len(n.view()) != 2 {
		t.Fatalf("%+v", n.view())
	}
	now = now.Add(24 * time.Hour)
	n.add("ALERT", "homenet", "The power is away", "At 14:00.", false)(ok) // the same words the next day, and now it's taken
	if len(n.view()) != 2 {
		t.Fatalf("%+v", n.view())
	}
	n.add("ALERT", "homenet", "The power is away", "At 14:00.", false)(ok)
	if v := n.view(); len(v) != 3 || v[0].At <= v[1].At || v[0].Failed != 0 {
		t.Fatalf("%+v", v)
	}
	if again := newNotices(h, p); len(again.list) != 3 {
		t.Fatalf("after a restart: %d", len(again.list))
	}
	for i := range noticesMost + 5 {
		n.add("INFO", "home", strconv.Itoa(i), "x", false)(ok)
	}
	if v := n.view(); len(v) != noticesMost || v[0].Title != strconv.Itoa(noticesMost+4) {
		t.Fatalf("%d", len(v))
	}
	now = now.Add(noticesDays + time.Hour)
	if len(n.view()) != 0 {
		t.Fatal("old ones stay")
	}

	// Through the guard, without Unraid's keys: the phones have it all the same.
	h.guard = &Guard{notices: n}
	if err := h.guard.notify(ransomware+"files", "x"); !errors.Is(err, errNoUnraid) {
		t.Fatal(err)
	}
	if v := n.view(); len(v) != 1 || !v[0].Prompted || v[0].Level != "ALERT" {
		t.Fatalf("%+v", v)
	}
	n.failed("of RaidPilot", errors.New("no space left on device"))
	for end := time.Now().Add(5 * time.Second); len(n.view()) < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a failed backup says nothing")
		}
	}
	if v := n.view()[0]; v.Title != "The backup of RaidPilot failed" || !strings.HasPrefix(v.Text, "No space left") {
		t.Fatalf("%+v", v)
	}
}

// What the phone's own sign-in gets: the notices, and the computers with a Wake button. Not the other devices.
func TestDeviceRoutes(t *testing.T) {
	h, n, _, call := hnEnv(t)
	mux := http.NewServeMux()
	h.deviceRoutes(mux)
	n.routes(mux)
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Phone", "android")
	app := func(method, path string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Header.Set("X-S71", "1")
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var v map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, v
	}
	n.st.Devices = map[string]*hnDevice{"1c:69:7a:aa:bb:cc": {}, "1c:69:7a:aa:bb:dd": {}}
	call("PUT", "/api/homenet/devices/1c:69:7a:aa:bb:cc", map[string]any{"name": "Office PC", "wake": true}, 200)
	call("PUT", "/api/homenet/devices/1c:69:7a:aa:bb:dd", map[string]any{"name": "Secret thing"}, 200)
	code, v := app("GET", "/api/wake")
	if l, _ := v["computers"].([]any); code != 200 || len(l) != 1 || l[0].(map[string]any)["name"] != "Office PC" {
		t.Fatalf("%d %v", code, v)
	}
	if code, _ := app("POST", "/api/wake/1c:69:7a:aa:bb:dd"); code != 404 {
		t.Fatalf("one without the button: %d", code)
	}
	if code, v := app("POST", "/api/wake/1c:69:7a:aa:bb:cc"); code != 409 || !strings.Contains(v["error"].(string), "helper") { // there is none in this test
		t.Fatalf("%d %v", code, v)
	}
	for _, p := range []string{"/api/homenet", "/api/homenet/speed"} {
		if code, _ := app("GET", p); code != 403 {
			t.Fatalf("GET %s with an app token: %d", p, code)
		}
	}
	if code, _ := app("GET", "/api/notices"); code != 404 { // someone who isn't the owner has none
		t.Fatal(code)
	}
	h.notices = newNotices(h, filepath.Join(t.TempDir(), "n.json"))
	h.notices.add("INFO", "home", "Hello", "x", false)
	if code, v := app("GET", "/api/notices"); code != 200 || len(v["notices"].([]any)) != 1 {
		t.Fatalf("%d %v", code, v)
	}
}
