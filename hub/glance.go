package main

// A few figures for the widgets of the RaidPilot app on the phone's home screen: GET /api/glance.
// Widgets ask by themselves every now and then, so this differs from the hub's other calls:
//
//   - it only reads, and answers with a handful of numbers: no names, addresses or settings;
//   - it doesn't count as use. The sign-in still ends after a month in which nobody opened the
//     hub, and the hub doesn't learn from it at what hours you're usually up (approve.go);
//   - what it read is kept for a moment, so several widgets cost the server one look.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

const glanceKeep = 15 * time.Second

type glancePart struct {
	mu  sync.Mutex
	at  time.Time
	out map[string]any
}

// get answers with the part as it was a moment ago, or reads it again. Several callers at once
// wait for the one that's reading.
func (g *glancePart) get(ctx context.Context, keep time.Duration, read func(context.Context) (map[string]any, error)) map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.out != nil && time.Since(g.at) < keep {
		return g.out
	}
	// Not the caller's own context: a phone that gives up doesn't spoil the answer for the next.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	out, err := read(ctx)
	if err != nil {
		out = map[string]any{"error": err.Error()}
	}
	g.out, g.at = out, time.Now()
	return out
}

func (h *Hub) glanceRoutes(mux *http.ServeMux) {
	parts := map[string]struct {
		*glancePart
		read func(context.Context) (map[string]any, error)
	}{
		"server":   {&glancePart{}, h.glanceServer},
		"pihole":   {&glancePart{}, h.glancePihole},
		"torrents": {&glancePart{}, h.glanceTorrents},
	}
	mux.HandleFunc("GET /api/glance", func(w http.ResponseWriter, r *http.Request) {
		// The browser sign-in of the app's own pages. An app's token isn't enough (appCalls).
		if h.auth.Quiet(r) == nil {
			jsonErr(w, http.StatusUnauthorized, errors.New("not signed in"))
			return
		}
		keep := glanceKeep
		if r.URL.Query().Get("fresh") == "1" { // a tap on the widget, which may have changed something
			keep = time.Second
		}
		out := map[string]any{"at": time.Now().UnixMilli()}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, id := range strings.Split(r.URL.Query().Get("parts"), ",") {
			p, ok := parts[id]
			if !ok {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				v := p.get(r.Context(), keep, p.read)
				mu.Lock()
				out[id] = v
				mu.Unlock()
			}()
		}
		wg.Wait()
		writeJSON(w, 200, out)
	})
}

var errGlanceOff = errors.New("switched off")

func (h *Hub) glanceServer(ctx context.Context) (map[string]any, error) {
	if h.guard == nil || h.guard.url == "" || h.guard.key == "" {
		return nil, errors.New("connect the hub to Unraid first")
	}
	var ar uArray
	var met struct {
		Metrics struct {
			CPU    struct{ PercentTotal float64 }
			Memory struct{ PercentTotal float64 }
		}
	}
	var dock struct {
		Docker struct{ Containers []struct{ State string } }
	}
	var inf struct {
		Info struct{ OS struct{ Uptime any } }
	}
	var notes struct {
		Notifications struct {
			Overview struct {
				Unread struct{ Warning, Alert float64 }
			}
		}
	}
	errs := make([]error, 5)
	var wg sync.WaitGroup
	for i, q := range []struct {
		query string
		out   any
	}{{qArray, &ar}, {qMetrics, &met}, {qDocker, &dock}, {qInfo, &inf}, {`query { notifications { overview { unread { warning alert } } } }`, &notes}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var raw json.RawMessage
			if errs[i] = h.unraidGQL(ctx, q.query, nil, &raw); errs[i] == nil {
				errs[i] = json.Unmarshal(raw, q.out)
			}
		}()
	}
	wg.Wait()
	if errs[0] != nil {
		return nil, errors.New("Unraid isn't answering")
	}
	out := map[string]any{}
	out["level"], out["text"] = ar.health()
	k := ar.Array.Capacity.Kilobytes
	if used, total := num(k.Used)*1024, num(k.Total)*1024; total > 0 {
		out["used"], out["total"] = used, total
	}
	hot := 0.0
	for _, ds := range [][]uDisk{ar.Array.Parities, ar.Array.Disks, ar.Array.Caches} {
		for _, d := range ds {
			if d.Temp != nil {
				hot = max(hot, *d.Temp)
			}
		}
	}
	if hot > 0 {
		out["hot"] = hot
	}
	if errs[1] == nil {
		out["cpu"], out["mem"] = met.Metrics.CPU.PercentTotal, met.Metrics.Memory.PercentTotal
	}
	if errs[2] == nil {
		run := 0
		for _, c := range dock.Docker.Containers {
			if strings.EqualFold(c.State, "running") {
				run++
			}
		}
		out["running"], out["containers"] = run, len(dock.Docker.Containers)
	}
	if errs[3] == nil {
		out["uptime"] = uptimeSeconds(inf.Info.OS.Uptime)
	}
	if errs[4] == nil {
		out["alerts"] = notes.Notifications.Overview.Unread.Warning + notes.Notifications.Overview.Unread.Alert
	}
	return out, nil
}

func (h *Hub) glancePihole(ctx context.Context) (map[string]any, error) {
	if h.pihole == nil || !h.pihole.Enabled() {
		return nil, errGlanceOff
	}
	var sum struct {
		Queries struct {
			Total   float64 `json:"total"`
			Blocked float64 `json:"blocked"`
			Percent float64 `json:"percent_blocked"`
		} `json:"queries"`
	}
	var blk struct {
		Blocking string   `json:"blocking"`
		Timer    *float64 `json:"timer"`
	}
	var e1, e2 error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); e1 = h.pihole.call(ctx, "GET", "/stats/summary", nil, &sum) }()
	go func() { defer wg.Done(); e2 = h.pihole.call(ctx, "GET", "/dns/blocking", nil, &blk) }()
	wg.Wait()
	switch {
	case errors.Is(e1, errPiholeNotSet):
		return nil, errors.New("connect the hub to Pi-hole first")
	case e1 != nil || e2 != nil:
		return nil, errors.New("Pi-hole isn't answering")
	}
	out := map[string]any{"on": blk.Blocking == "enabled", "queries": sum.Queries.Total, "blocked": sum.Queries.Blocked, "percent": sum.Queries.Percent}
	if blk.Timer != nil {
		out["timer"] = *blk.Timer // seconds until it changes back
	}
	return out, nil
}

func (h *Hub) glanceTorrents(ctx context.Context) (map[string]any, error) {
	if h.torrents == nil || !h.torrents.Enabled() || h.store.Get().Torrents.QbitURL == "" {
		return nil, errGlanceOff
	}
	list, err := h.torrents.list(ctx)
	if err != nil {
		return nil, errors.New("qBittorrent isn't answering")
	}
	var down, up int64
	active := 0
	for _, t := range list {
		down += t.DlSpeed
		up += t.UpSpeed
		if t.Progress < 1 && t.DlSpeed > 0 {
			active++
		}
	}
	return map[string]any{"down": down, "up": up, "active": active}, nil
}
