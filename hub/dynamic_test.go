package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDynamicEvidence(t *testing.T) {
	if dynDomain("BÜCHER.de.") != "xn--bcher-kva.de" {
		t.Fatal("idna")
	}
	for _, d := range []string{"*.example.com", "com", "co.uk", "127.0.0.1", "bad..com", "bad name.com", "a.com/e", "a.com:22", "a.com%20", "foo_.com", "x.local", "test.github.io", "beacon.example.com.."} {
		if dynDomain(d) != "" {
			t.Fatal(d)
		}
	}
	for _, d := range []string{"redirector.googlevideo.com", "manifest.googlevideo.com", "youtubei.googleapis.com", "www.youtube.com", "i.ytimg.com", "a.cloudfront.net", "cdn.allowed.com"} {
		if dynSafe(d, []string{"allowed.com"}) {
			t.Fatal(d)
		}
	}
	now := time.Date(2026, 12, 30, 5, 0, 0, 0, time.UTC)
	found := map[string]int{}
	var feed, hosts strings.Builder
	feed.WriteString("! Last modified: 30 Dec 2026 03:00 UTC\n||*.example.com^\n@@||bad.com^\n")
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&feed, "||track%d.example.com^\n", i)
		fmt.Fprintf(&hosts, "0.0.0.0 track%d.example.com\n", i)
	}
	for _, i := range []int{0, 1, 2} {
		b := []byte(feed.String())
		if i == 2 {
			b = []byte(hosts.String())
		}
		if e := dynParse(i, b, now, found); e != nil {
			t.Fatal(e)
		}
	}
	if len(found) != 120 || found["track10.example.com"] != 7 || found["example.com"] != 0 {
		t.Fatal("not exact")
	}
	if dynParse(1, []byte(feed.String()), now.Add(72*time.Hour), map[string]int{}) == nil {
		t.Fatal("expired")
	}
	if dynParse(0, []byte("error"), now, map[string]int{}) == nil {
		t.Fatal("bad feed")
	}
	found["a.example.com"] = 3
	s := dynState{Last: now}
	s.Preview = dynSelect(found, s)
	if dynBoth(3) || dynPromote(&s, nil, true, now) != nil || len(s.Current) != 10 {
		t.Fatal("auto guard")
	}
	if dynPromote(&s, nil, false, now) == nil || len(s.Current) != 10 {
		t.Fatal("empty overwrite")
	}
	if dynPromote(&s, nil, true, now.Add(49*time.Hour)) == nil {
		t.Fatal("expired")
	}
}
func TestDynamicSwitch(t *testing.T) {
	target := dynTarget{URL: "https://list.home.arpa/raidpilot-dynamic.txt", Group: 42}
	enabled, wrong := false, false
	writes := 0
	mock := func(ctx context.Context, method, path string, body, out any) error {
		if path != "/lists/https:%2F%2Flist.home.arpa%2Fraidpilot-dynamic.txt?type=block" {
			t.Fatal(path)
		}
		if method == "GET" {
			group := 42
			if wrong {
				group = 0
			}
			return json.Unmarshal([]byte(fmt.Sprintf(`{"lists":[{"address":"%s","comment":"RaidPilot Dynamic v1","type":"block","groups":[%d],"enabled":%t}]}`, target.URL, group, enabled)), out)
		}
		if method != "PUT" {
			t.Fatal(method)
		}
		writes++
		m := body.(map[string]any)
		if m["groups"].([]int)[0] != 42 {
			t.Fatal("wrong group")
		}
		enabled = m["enabled"].(bool)
		return nil
	}
	for _, on := range []bool{true, true, false} {
		if dynSwitch(context.Background(), target, on, mock) != nil || enabled != on {
			t.Fatal("switch")
		}
	}
	wrong = true
	if dynSwitch(context.Background(), target, true, mock) == nil || writes != 2 {
		t.Fatal("group mismatch")
	}
}
func TestDynamicTLS(t *testing.T) {
	now := time.Now()
	s := dynState{Enabled: true, Current: []dynHit{{"tracker.example.com", 5}}, CurrentAt: now}
	target := dynTarget{Peer: "192.168.1.7"}
	check := func(ip, path string, at time.Time, want int) {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = ip + ":12345"
		req.TLS = &tls.ConnectionState{}
		rec := httptest.NewRecorder()
		dynServe(rec, req, s, target, at)
		if rec.Code != want || want == 200 && !strings.HasSuffix(rec.Body.String(), "\ntracker.example.com\n") {
			t.Fatal(rec.Code)
		}
	}
	check(target.Peer, dynFile, now, 200)
	check(target.Peer, "/api/me", now, 404)
	check(target.Peer, dynFile, now.Add(49*time.Hour), 404)
	check("192.168.1.8", dynFile, now, 404)
	s.Enabled = false
	check(target.Peer, dynFile, now, 404)
}
func TestDynamicPolicy(t *testing.T) {
	h := testHub(t)
	p := h.pihole
	now := time.Now().UTC()
	s := dynState{Last: now, Preview: []dynHit{{"one.example.com", 1}, {"two.example.com", 5}}}
	toggle := func(a string, c bool, domains ...string) error {
		return p.dynChange(context.Background(), &s, dynInput{Action: a, Confirm: c, Version: s.Version, Domains: domains})
	}
	if toggle("approve", false, "one.example.com") == nil {
		t.Fatal("missing approval")
	}
	if toggle("approve", true, "one.example.com") != nil || toggle("approve", true, "two.example.com") != nil || toggle("rollback", true) != nil {
		t.Fatal("snapshots")
	}
	saved, e := p.dynRead()
	if e != nil || len(saved.Current) != 1 || saved.Current[0].Domain != "one.example.com" || saved.Schedule || saved.Enabled || saved.AI {
		t.Fatal("rollback")
	}
	if toggle("auto", true) == nil || toggle("enable", true) == nil {
		t.Fatal("not provisioned")
	}
	if toggle("schedule", true) != nil || !s.Schedule || s.Auto {
		t.Fatal("schedule")
	}
	if toggle("pause", false) != nil || s.Schedule {
		t.Fatal("pause")
	}
}
func TestDynamicOwner(t *testing.T) {
	h, mux, owner := pplEnv(t)
	for _, c := range []struct {
		method string
		cookie *http.Cookie
		want   int
	}{{"GET", nil, 401}, {"GET", owner, 200}, {"POST", owner, 403}} {
		req := httptest.NewRequest(c.method, "/api/pihole/dynamic", nil)
		if c.cookie != nil {
			req.AddCookie(c.cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != c.want {
			t.Fatalf("%s: %d expected %d", c.method, w.Code, c.want)
		}
	}
	isolated := http.NewServeMux()
	h.pihole.dynamicRoutes(isolated)
	h.main = &Hub{}
	defer func() { h.main = nil }()
	req := httptest.NewRequest("GET", "/api/pihole/dynamic", nil)
	req.AddCookie(owner)
	w := httptest.NewRecorder()
	isolated.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
