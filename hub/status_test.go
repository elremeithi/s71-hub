package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A stand-in for the Unraid GraphQL API, answering the queries the status page makes.
func fakeUnraid(t *testing.T) *httptest.Server {
	t.Helper()
	answers := map[string]string{
		"info {":           `{"info":{"os":{"uptime":"2026-11-28T04:12:00Z"},"cpu":{"brand":"Intel Core i5-13500","cores":14,"threads":20},"versions":{"core":{"unraid":"7.2.2"}}},"vars":{"name":"Tower"}}`,
		"metrics {":        `{"metrics":{"cpu":{"percentTotal":18.2},"memory":{"total":68719476736,"used":27917287424,"percentTotal":41},"network":[{"name":"eth0","rxSec":118000000,"txSec":6200000},{"name":"docker0","rxSec":5,"txSec":5}]}}`,
		"array {":          `{"array":{"state":"STARTED","capacity":{"kilobytes":{"free":"33600000000","used":"62400000000","total":"96000000000"}},"parityCheckStatus":{"status":"COMPLETED","running":false},` + disksJSON + `}}`,
		"parityHistory":    `{"parityHistory":[{"date":"2026-12-01T02:00:00Z","duration":76440,"speed":"152 MB/s","status":"OK","errors":0},{"date":"2026-11-01T02:00:00Z","duration":76000,"speed":"150 MB/s","status":"OK","errors":0}]}`,
		"shareMoverActive": `{"vars":{"shareMoverActive":true}}`,
		"docker {":         `{"docker":{"containers":[{"id":"a1","names":["/plex"],"state":"RUNNING"},{"id":"b2","names":["/jellyfin"],"state":"EXITED"},{"id":"c3","names":["/radarr"],"state":"RUNNING"}]}}`,
		"vms {":            `{"vms":{"domains":[{"name":"Windows 11","state":"RUNNING"},{"name":"Ubuntu test","state":"SHUTOFF"}]}}`,
		"upsDevices":       `{"upsDevices":[{"status":"ONLINE","battery":{"chargeLevel":100,"estimatedRuntime":2520},"power":{"loadPercentage":18,"currentPower":156}}]}`,
		"server {":         `{"server":{"lanip":"192.168.1.10","remoteurl":"https://tower.example.com"}}`,
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "k" {
			w.WriteHeader(401)
			return
		}
		var in struct{ Query string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		for k, v := range answers {
			if strings.Contains(in.Query, k) {
				_, _ = io.WriteString(w, `{"data":`+v+`}`)
				return
			}
		}
		_, _ = io.WriteString(w, `{"errors":[{"message":"unknown query"}]}`)
	}))
}

// Five 12 TB data disks; disk3 is hot, so it must break the group.
const disksJSON = `"parities":[{"name":"parity","size":17578328064,"status":"DISK_OK","temp":34,"numErrors":0,"type":"PARITY","isSpinning":true,"warning":45,"critical":55}],
"disks":[
 {"name":"disk1","size":11718885324,"status":"DISK_OK","temp":33,"numErrors":0,"fsSize":11718885324,"fsUsed":10664185645,"type":"DATA","isSpinning":true,"warning":45,"critical":55},
 {"name":"disk2","size":11718885324,"status":"DISK_OK","temp":null,"numErrors":0,"fsSize":11718885324,"fsUsed":9843863672,"type":"DATA","isSpinning":false,"warning":45,"critical":55},
 {"name":"disk3","size":11718885324,"status":"DISK_OK","temp":46,"numErrors":0,"fsSize":11718885324,"fsUsed":9023541699,"type":"DATA","isSpinning":true,"warning":45,"critical":55},
 {"name":"disk4","size":11718885324,"status":"DISK_OK","temp":31,"numErrors":0,"fsSize":11718885324,"fsUsed":6000000000,"type":"DATA","isSpinning":true,"warning":45,"critical":55},
 {"name":"disk5","size":11718885324,"status":"DISK_OK","temp":null,"numErrors":0,"fsSize":11718885324,"fsUsed":6000000000,"type":"DATA","isSpinning":false,"warning":45,"critical":55},
 {"name":"disk6","size":11718885324,"status":"DISK_OK","temp":36,"numErrors":0,"fsSize":11718885324,"fsUsed":6000000000,"type":"DATA","isSpinning":true,"warning":45,"critical":55}],
"caches":[{"name":"cache","size":1953514584,"status":"DISK_OK","temp":41,"numErrors":0,"fsSize":1953514584,"fsUsed":820476125,"type":"CACHE","isSpinning":true,"rotational":false}]`

func testStatus(t *testing.T, unraid string) (*Hub, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	st, err := openStore(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{User: "admin", Password: "testpass123"}
	auth, err := newAuth(cfg, filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := &Hub{cfg: cfg, store: st, auth: auth, guard: &Guard{url: unraid, key: "k"}}
	h.status = newStatusPage(h, "")
	mux := http.NewServeMux()
	h.statusRoutes(mux, func(w http.ResponseWriter) { _, _ = io.WriteString(w, "<html>status</html>") })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "hub") })
	return h, h.status.Wrap(mux)
}

func get(t *testing.T, hd http.Handler, host, path string) (int, string) {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	if host != "" {
		r.Host = host
	}
	w := httptest.NewRecorder()
	hd.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func setPublic(t *testing.T, h *Hub, fn func(*PublicState)) {
	t.Helper()
	_ = h.store.Update(func(s *State) error { p := normalizePublic(s.Public); fn(&p); s.Public = p; return nil })
	h.status.mu.Lock()
	h.status.cached = nil
	h.status.mu.Unlock()
}

func TestStatusOffAnswersNotFound(t *testing.T) {
	_, hd := testStatus(t, "")
	for _, p := range []string{"/status", "/status/data"} {
		if c, _ := get(t, hd, "", p); c != 404 {
			t.Errorf("%s while off: got %d, want 404", p, c)
		}
	}
	if c, _ := get(t, hd, "", "/api/public"); c != 401 {
		t.Errorf("settings without sign-in: got %d, want 401", c)
	}
}

func TestStatusDefaults(t *testing.T) {
	p := normalizePublic(PublicState{Widgets: []PubWidget{{ID: "disks", On: true, Size: "x"}, {ID: "nope", On: true}, {ID: "disks"}}})
	if p.Enabled || p.Refresh != 30 || p.SvcMode != "count" {
		t.Fatalf("defaults: %+v", p)
	}
	if len(p.Widgets) != len(pubCatalog) || p.Widgets[0].ID != "disks" || p.Widgets[0].Size != "l" {
		t.Fatalf("widgets: %+v", p.Widgets)
	}
	if !p.Widgets[0].Opts["group"] || !p.Widgets[0].Opts["cache"] {
		t.Fatalf("disk options should default on: %+v", p.Widgets[0].Opts)
	}
	for _, w := range p.Widgets {
		if w.ID == "happening" && (w.Opts["clients"] || w.Opts["alerts"] || !w.Opts["containers"]) {
			t.Fatalf("happening options: %+v", w.Opts)
		}
		if (w.ID == "network" || w.ID == "media") && w.On {
			t.Fatalf("%s must be off by default", w.ID)
		}
	}
	if normalizePublic(PublicState{Host: "https://Status.Example.com/x"}).Host != "status.example.com" {
		t.Fatal("host not cleaned")
	}
}

func TestStatusData(t *testing.T) {
	u := fakeUnraid(t)
	defer u.Close()
	h, hd := testStatus(t, u.URL)
	setPublic(t, h, func(p *PublicState) {
		p.Enabled = true
		p.Title = "S71 Server"
		p.SvcMode = "names"
		p.Services = []string{"plex", "jellyfin", "gone"}
	})
	c, body := get(t, hd, "", "/status/data")
	if c != 200 {
		t.Fatalf("data: %d %s", c, body)
	}
	for _, leak := range []string{"192.168.1.10", "tower.example.com", "serial", "radarr"} {
		if strings.Contains(body, leak) {
			t.Errorf("feed holds %q: %s", leak, body)
		}
	}
	var d struct {
		Online  bool
		Title   string
		State   struct{ Level, Text string }
		Widgets []struct {
			ID   string
			Data map[string]any
		}
	}
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		t.Fatal(err)
	}
	if !d.Online || d.Title != "S71 Server" || len(d.Widgets) != 9 {
		t.Fatalf("feed: %+v", d)
	}
	if d.State.Level != "ok" {
		t.Errorf("state: %+v", d.State) // a hot disk alone is a yellow temperature, not a problem
	}
	w := map[string]map[string]any{}
	for _, x := range d.Widgets {
		w[x.ID] = x.Data
	}
	if w["storage"]["total"] != 96000000000.0*1024 {
		t.Errorf("storage total: %v", w["storage"]["total"])
	}
	rows := w["disks"]["rows"].([]any)
	var names []string
	for _, r := range rows {
		names = append(names, r.(map[string]any)["name"].(string))
	}
	// The hot disk 3 breaks the run: disks 1-2 are too few to group, disks 4-6 become one row.
	if got := strings.Join(names, ","); got != "Parity,Disk 1,Disk 2,Disk 3,Disk 4–6,Cache" {
		t.Errorf("disk rows: %s", got)
	}
	if rows[3].(map[string]any)["hot"] != true {
		t.Errorf("disk 3 should be hot: %v", rows[3])
	}
	svc := w["services"]
	if svc["running"] != 2.0 || svc["total"] != 3.0 || svc["more"] != 0.0 {
		t.Errorf("services: %v", svc)
	}
	if n := svc["names"].([]any); n[1].(map[string]any)["state"] != "exited" || n[2].(map[string]any)["state"] != "missing" {
		t.Errorf("service names: %v", n)
	}
	if w["load"]["rx"] != 118000000.0 {
		t.Errorf("network should count eth0 only: %v", w["load"]["rx"])
	}
	if w["parity"]["cleanRuns"] != 2.0 {
		t.Errorf("parity: %v", w["parity"])
	}
	if w["happening"]["rows"].([]any)[0].(map[string]any)["kind"] != "mover" {
		t.Errorf("happening: %v", w["happening"])
	}

	// Percentages only, the services as a count, and the network widget turned on.
	setPublic(t, h, func(p *PublicState) {
		p.SvcMode = "count"
		for i := range p.Widgets {
			switch p.Widgets[i].ID {
			case "storage":
				p.Widgets[i].Opts["exact"] = false
			case "network":
				p.Widgets[i].On = true
			case "disks":
				p.Widgets[i].On = false
			}
		}
	})
	_, body = get(t, hd, "", "/status/data")
	if strings.Contains(body, `"total":98`) || strings.Contains(body, `"plex"`) || strings.Contains(body, `"id":"disks"`) {
		t.Errorf("options not applied: %s", body)
	}
	if !strings.Contains(body, "192.168.1.10") || !strings.Contains(body, `"public":"tower.example.com"`) {
		t.Errorf("network widget missing: %s", body)
	}
}

func TestStatusUnreachable(t *testing.T) {
	h, hd := testStatus(t, "http://127.0.0.1:1/graphql")
	setPublic(t, h, func(p *PublicState) { p.Enabled = true })
	_, body := get(t, hd, "", "/status/data")
	if !strings.Contains(body, `"online":false`) || !strings.Contains(body, "Server unreachable") || strings.Contains(body, `"data"`) {
		t.Fatalf("unreachable: %s", body)
	}
}

func TestStatusOwnDomain(t *testing.T) {
	h, hd := testStatus(t, "")
	setPublic(t, h, func(p *PublicState) { p.Enabled = true; p.Host = "status.example.com" })
	if c, b := get(t, hd, "status.example.com", "/"); c != 200 || !strings.Contains(b, "status") {
		t.Errorf("/ on own domain: %d %s", c, b)
	}
	for _, p := range []string{"/login", "/api/public", "/app/shelf/", "/assets/hub.js"} {
		if c, _ := get(t, hd, "status.example.com:443", p); c != 404 {
			t.Errorf("%s on own domain: %d, want 404", p, c)
		}
	}
	if c, b := get(t, hd, "hub.example.com", "/"); c != 200 || b != "hub" {
		t.Errorf("hub domain: %d %s", c, b)
	}
}

func TestStatusHistoryKept30Days(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status-history.csv")
	p := newStatusPage(&Hub{}, path)
	now := time.Now()
	// 31 days of points, one every 15 seconds, oldest first, as if the hub had been running.
	for at := now.Add(-31 * 24 * time.Hour); !at.After(now); at = at.Add(histMinStep) {
		p.history = append(p.history, pubSample{at, 12.34, 40})
	}
	p.addSample(pubSample{now.Add(time.Second), 50, 41}) // trims; the first save writes the whole file
	st, _ := os.Stat(path)
	t.Logf("30 days at 15 s: %d points, %.1f MB", len(p.history), float64(st.Size())/1e6)

	// Later points are added to the end of the file, not by rewriting it.
	p.addSample(pubSample{now.Add(16 * time.Second), 60, 42})
	st2, _ := os.Stat(path)
	if d := st2.Size() - st.Size(); d < 10 || d > 30 {
		t.Fatalf("one point should add one line, grew by %d bytes", d)
	}
	// A line cut short by a power cut is skipped.
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.WriteString("17000")
	_ = f.Close()

	// After a restart the points are back, minus the ones older than 30 days.
	q := newStatusPage(&Hub{}, path)
	if len(q.history) == 0 || q.history[0].At.Before(now.Add(-histKeep-time.Minute)) {
		t.Fatalf("kept %d points", len(q.history))
	}
	if n := len(q.history); n < histMaxPts-5 || n > histMaxPts+5 {
		t.Fatalf("30 days should be about %d points, got %d", histMaxPts, n)
	}
	if last := q.history[len(q.history)-1]; last.CPU != 60 || q.history[0].CPU != 12.3 {
		t.Fatalf("values: first %v last %v", q.history[0], last)
	}
	// The chart gets the last 24 hours as 5-minute averages.
	pts := q.historyPoints()
	if n := len(pts); n < 287 || n > 290 {
		t.Fatalf("chart points: %d", n)
	}
	if lastPt := pts[len(pts)-1]; lastPt[1] < 12.3 || lastPt[1] > 60 {
		t.Fatalf("last 5 minutes should average the points in it: %v", lastPt)
	}
	// A damaged file gives up only the damaged lines.
	if err := os.WriteFile(path, []byte("nope\n1700000000,x,1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := newStatusPage(&Hub{}, path); len(r.history) != 0 {
		t.Fatal("damaged lines should be skipped")
	}
}

func TestStatusHistorySetting(t *testing.T) {
	if normalizePublic(PublicState{}).HistEvery != 15 {
		t.Fatal("default should be 15 seconds")
	}
	if normalizePublic(PublicState{HistEvery: 60}).HistEvery != 60 || normalizePublic(PublicState{HistEvery: 7}).HistEvery != 15 {
		t.Fatal("setting not kept or not checked")
	}
}
