package main

// Public status page: a read-only page at /status (and optionally its own host name) that anyone
// can open without signing in. It shows only the widgets turned on in the hub, and its data feed
// (/status/data) holds only what those widgets show: it is built from scratch for the public, never
// a copy of a private API answer. Serial numbers are never included; computer names, addresses,
// container names and alerts only when their option is on.
//
// The hub reads the Unraid API once per refresh period for everyone, so visitors add no load.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type PubWidget struct {
	ID   string          `json:"id"`
	On   bool            `json:"on"`
	Size string          `json:"size"` // s | m | l
	Opts map[string]bool `json:"opts,omitempty"`
}

type PublicState struct {
	Enabled   bool        `json:"enabled"`
	Title     string      `json:"title"`
	Message   string      `json:"message"`
	Host      string      `json:"host"`         // its own domain, e.g. status.example.com (optional)
	Refresh   int         `json:"refresh"`      // seconds
	HistEvery int         `json:"historyEvery"` // seconds between Load history points
	Widgets   []PubWidget `json:"widgets"`
	Services  []string    `json:"services"`     // container names shown (Services widget, "names" mode)
	SvcMode   string      `json:"servicesMode"` // count | names
}

// The widgets, in their default order, with their default size and options.
var pubCatalog = []struct {
	ID, Name, Desc, Size string
	On                   bool
	Opts                 [][3]string // key, label, default ("1" on)
}{
	{"server", "Server", "Uptime, Unraid version, processor and memory", "s", true, nil},
	{"storage", "Storage", "Array state, space used and free, parity valid", "s", true, [][3]string{{"exact", "Exact sizes (off: percentages only)", "1"}}},
	{"parity", "Parity check", "Last result, history, progress while running", "s", true, nil},
	{"happening", "What's happening", "Mover, parity, file transfers, busy containers", "m", true, [][3]string{{"clients", "Computer names and addresses", ""}, {"containers", "Container names", "1"}, {"alerts", "Ransomware alerts", ""}}},
	{"load", "Load", "Processor, memory and network, with the last 24 hours", "m", true, nil},
	{"disks", "Disks", "Each disk: space, temperature, spun down. Never serial numbers.", "l", true, [][3]string{{"group", "Group identical data disks", "1"}, {"cache", "Cache pools", "1"}}},
	{"power", "Power (UPS)", "On mains or battery, charge, load, runtime", "s", true, nil},
	{"services", "Services", "Which containers are running", "l", true, nil},
	{"vms", "Virtual machines", "Running and stopped VMs", "s", true, nil},
	{"network", "Network addresses", "The server's local and public address. Off by default.", "s", false, nil},
	{"media", "Media library", "Movies, shows and manga counts from ArrDeck", "s", false, nil},
}

func pubCatalogIDs() []string {
	var ids []string
	for _, c := range pubCatalog {
		ids = append(ids, c.ID)
	}
	return ids
}

// normalizePublic fills in defaults and drops anything unknown, so old or hand-edited settings work.
func normalizePublic(in PublicState) PublicState {
	out := in
	out.Title = strings.TrimSpace(out.Title)
	if len(out.Title) > 80 {
		out.Title = out.Title[:80]
	}
	out.Message = strings.TrimSpace(out.Message)
	if len(out.Message) > 400 {
		out.Message = out.Message[:400]
	}
	out.Host = strings.ToLower(strings.TrimSpace(out.Host))
	if h, err := parseHost(out.Host); err == nil && out.Host != "" {
		out.Host = h
	} else {
		out.Host = ""
	}
	if !slices.Contains([]int{10, 30, 60, 300}, out.Refresh) {
		out.Refresh = 30
	}
	if !slices.Contains([]int{15, 30, 60, 300}, out.HistEvery) {
		out.HistEvery = 15
	}
	if out.SvcMode != "names" {
		out.SvcMode = "count"
	}
	var svc []string
	for _, s := range out.Services {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(svc, s) && len(svc) < 100 {
			svc = append(svc, s)
		}
	}
	out.Services = svc
	seen := map[string]bool{}
	var ws []PubWidget
	for _, w := range in.Widgets {
		i := slices.IndexFunc(pubCatalog, func(c struct {
			ID, Name, Desc, Size string
			On                   bool
			Opts                 [][3]string
		}) bool {
			return c.ID == w.ID
		})
		if i < 0 || seen[w.ID] {
			continue
		}
		seen[w.ID] = true
		ws = append(ws, fixWidget(w, i))
	}
	for i, c := range pubCatalog { // new widgets appear at the end, with their defaults
		if !seen[c.ID] {
			ws = append(ws, fixWidget(PubWidget{ID: c.ID, On: c.On, Size: c.Size, Opts: nil}, i))
		}
	}
	out.Widgets = ws
	return out
}

func fixWidget(w PubWidget, i int) PubWidget {
	c := pubCatalog[i]
	if w.Size != "s" && w.Size != "m" && w.Size != "l" {
		w.Size = c.Size
	}
	opts := map[string]bool{}
	for _, o := range c.Opts {
		v, ok := w.Opts[o[0]]
		if !ok {
			v = o[2] == "1"
		}
		opts[o[0]] = v
	}
	w.Opts = opts
	return w
}

// ---------- collecting ----------

type pubSample struct {
	At       time.Time
	CPU, Mem float64
}

type StatusPage struct {
	h      *Hub
	client *http.Client

	mu     sync.Mutex
	cached map[string]any
	at     time.Time
	err    string
	errAt  time.Time

	hmu       sync.Mutex
	history   []pubSample
	histPath  string // where the history is kept between restarts ("" = memory only)
	compacted time.Time
	histErrAt time.Time
}

func newStatusPage(h *Hub, histPath string) *StatusPage {
	p := &StatusPage{h: h, client: &http.Client{Timeout: 15 * time.Second}, histPath: histPath}
	p.loadHistory()
	return p
}

func (p *StatusPage) settings() PublicState { return normalizePublic(p.h.store.Get().Public) }

// gql runs one query against the Unraid API (UNRAID_URL / UNRAID_API_KEY) and decodes data into out.
func (p *StatusPage) gql(ctx context.Context, query string, out any) error {
	g := p.h.guard
	if g.url == "" || g.key == "" {
		return errors.New("the hub has no Unraid address (UNRAID_URL and UNRAID_API_KEY in the container settings)")
	}
	body, _ := json.Marshal(map[string]any{"query": query})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", g.key)
	res, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the Unraid API")
	}
	defer res.Body.Close()
	var env struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&env); err != nil {
		return fmt.Errorf("Unraid API answered HTTP %d", res.StatusCode)
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		if len(env.Errors) > 0 {
			return errors.New("Unraid API: " + env.Errors[0].Message)
		}
		return fmt.Errorf("Unraid API answered HTTP %d", res.StatusCode)
	}
	return json.Unmarshal(env.Data, out)
}

// Raw shapes of the Unraid answers (only the fields the page can use).
type uDisk struct {
	Name       string   `json:"name"`
	Size       float64  `json:"size"`
	Status     string   `json:"status"`
	Temp       *float64 `json:"temp"`
	NumErrors  float64  `json:"numErrors"`
	FsSize     *float64 `json:"fsSize"`
	FsUsed     *float64 `json:"fsUsed"`
	Type       string   `json:"type"`
	IsSpinning *bool    `json:"isSpinning"`
	Warning    *float64 `json:"warning"`
	Critical   *float64 `json:"critical"`
	Rotational *bool    `json:"rotational"`
}
type uParity struct {
	Status     string   `json:"status"`
	Progress   *float64 `json:"progress"`
	Speed      any      `json:"speed"`
	Errors     *float64 `json:"errors"`
	Running    *bool    `json:"running"`
	Paused     *bool    `json:"paused"`
	Correcting *bool    `json:"correcting"`
	Date       any      `json:"date"`
	Duration   *float64 `json:"duration"`
}

// uArray is what qArray answers.
type uArray struct {
	Array struct {
		State    string
		Capacity struct {
			Kilobytes struct{ Free, Used, Total any }
		}
		ParityCheckStatus uParity
		Parities, Disks   []uDisk
		Caches            []uDisk
	}
}

// health is the server's state in a word (ok, warn or bad) and in a few.
func (ar *uArray) health() (level, text string) {
	level, text = "ok", "All systems normal"
	warnf := func(l, t string) {
		if level == "ok" || (level == "warn" && l == "bad") {
			level, text = l, t
		}
	}
	if ar.Array.State != "" && ar.Array.State != "STARTED" {
		warnf("bad", "Array stopped")
	}
	for _, d := range append(append([]uDisk{}, ar.Array.Parities...), ar.Array.Disks...) {
		if strings.Contains(d.Status, "DSBL") || strings.Contains(d.Status, "INVALID") || strings.Contains(d.Status, "WRONG") {
			warnf("bad", "A disk needs attention")
		} else if d.NumErrors > 0 || (d.Temp != nil && d.Critical != nil && *d.Temp >= *d.Critical) {
			warnf("warn", "A disk needs attention")
		}
	}
	if ps := ar.Array.ParityCheckStatus; ps.Running != nil && *ps.Running {
		warnf("warn", "Parity check running")
	}
	return level, text
}

const (
	qInfo    = `query { info { os { uptime } cpu { brand cores threads } versions { core { unraid } } } vars { name } }`
	qMetrics = `query { metrics { cpu { percentTotal } memory { total used percentTotal } network { name rxSec txSec } } }`
	qArray   = `query { array { state capacity { kilobytes { free used total } } parityCheckStatus { status progress speed errors running paused correcting date duration }
		parities { ...D } disks { ...D } caches { ...D } } }
		fragment D on ArrayDisk { name size status temp numErrors fsSize fsUsed type isSpinning warning critical rotational }`
	qHistory  = `query { parityHistory { date duration speed status errors } }`
	qMover    = `query { vars { shareMoverActive } }`
	qDocker   = `query { docker { containers { id names state } } }`
	qVMs      = `query { vms { domains { name state } } }`
	qUPS      = `query { upsDevices { status battery { chargeLevel estimatedRuntime } power { loadPercentage currentPower } } }`
	qNetwork  = `query { server { lanip remoteurl } }`
	pubMinAge = 5 * time.Second
)

// Data returns the public feed, read fresh at most once per refresh period.
func (p *StatusPage) Data(ctx context.Context) map[string]any {
	st := p.settings()
	maxAge := time.Duration(st.Refresh) * time.Second / 2
	if maxAge < pubMinAge {
		maxAge = pubMinAge
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cached != nil && time.Since(p.at) < maxAge {
		return p.cached
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	p.cached, p.at = p.build(ctx, st), time.Now()
	return p.cached
}

func (p *StatusPage) build(ctx context.Context, st PublicState) map[string]any {
	on := map[string]PubWidget{}
	for _, w := range st.Widgets {
		if w.On {
			on[w.ID] = w
		}
	}
	need := func(ids ...string) bool {
		for _, id := range ids {
			if _, ok := on[id]; ok {
				return true
			}
		}
		return false
	}
	// Ask Unraid for what the enabled widgets need, in parallel.
	var (
		wg                                    sync.WaitGroup
		infoR, metR, arrR, histR, movR, dockR json.RawMessage
		vmsR, upsR, netR                      json.RawMessage
		eInfo, eMetrics, eArr, eHist, eMov    error
		eDock, eVMs, eUPS, eNetwork           error
	)
	run := func(q string, out *json.RawMessage, e *error) {
		wg.Add(1)
		go func() { defer wg.Done(); *e = p.gql(ctx, q, out) }()
	}
	run(qInfo, &infoR, &eInfo) // always: it tells whether the server answers, and its name
	if need("load", "server") {
		run(qMetrics, &metR, &eMetrics)
	}
	if need("storage", "parity", "disks", "happening") {
		run(qArray, &arrR, &eArr)
	}
	if need("parity") {
		run(qHistory, &histR, &eHist)
	}
	if need("happening") {
		run(qMover, &movR, &eMov)
	}
	if need("services", "happening") {
		run(qDocker, &dockR, &eDock)
	}
	if need("vms") {
		run(qVMs, &vmsR, &eVMs)
	}
	if need("power") {
		run(qUPS, &upsR, &eUPS)
	}
	if need("network") {
		run(qNetwork, &netR, &eNetwork)
	}
	var act *Activity
	if need("happening") && p.h.sampler != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a, err := p.h.sampler.Sample(); err == nil && a.Available {
				act = a
			}
		}()
	}
	var media map[string]any
	if need("media") {
		wg.Add(1)
		go func() { defer wg.Done(); media = p.mediaCounts(ctx) }()
	}
	wg.Wait()

	out := map[string]any{"title": st.Title, "message": st.Message, "refresh": st.Refresh, "at": time.Now().UTC()}
	if eInfo != nil {
		p.err, p.errAt = eInfo.Error(), time.Now()
		out["online"] = false
		out["state"] = map[string]string{"level": "down", "text": "Server unreachable"}
		out["widgets"] = []any{}
		return out
	}
	out["online"] = true
	var inf struct {
		Info struct {
			OS  struct{ Uptime any }
			CPU struct {
				Brand          string
				Cores, Threads float64
			}
			Versions struct{ Core struct{ Unraid string } }
		}
		Vars struct{ Name string }
	}
	_ = json.Unmarshal(infoR, &inf)
	if out["title"] == "" {
		out["title"] = inf.Vars.Name
	}
	var met struct {
		Metrics struct {
			CPU     struct{ PercentTotal float64 }
			Memory  struct{ Total, Used, PercentTotal float64 }
			Network []struct {
				Name         string
				RxSec, TxSec float64
			}
		}
	}
	_ = json.Unmarshal(metR, &met)
	var ar uArray
	_ = json.Unmarshal(arrR, &ar)

	level, text := "ok", "All systems normal"
	if eArr == nil && arrR != nil {
		level, text = ar.health()
	}

	var widgets []map[string]any
	add := func(w PubWidget, data map[string]any, err error) {
		item := map[string]any{"id": w.ID, "size": w.Size}
		if err != nil {
			item["error"] = "Not available right now"
		} else {
			item["data"] = data
		}
		widgets = append(widgets, item)
	}
	for _, w := range st.Widgets {
		if !w.On {
			continue
		}
		switch w.ID {
		case "server":
			add(w, map[string]any{"uptime": uptimeSeconds(inf.Info.OS.Uptime), "unraid": inf.Info.Versions.Core.Unraid,
				"cpu": strings.TrimSpace(inf.Info.CPU.Brand), "cores": inf.Info.CPU.Cores, "threads": inf.Info.CPU.Threads, "memory": met.Metrics.Memory.Total}, nil)
		case "storage":
			k := ar.Array.Capacity.Kilobytes
			total, used := num(k.Total)*1024, num(k.Used)*1024
			d := map[string]any{"state": ar.Array.State, "pct": pctOf(used, total),
				"data": len(ar.Array.Disks), "parity": len(ar.Array.Parities), "cache": len(ar.Array.Caches), "parityValid": parityValid(ar.Array.Parities)}
			if w.Opts["exact"] {
				d["total"], d["used"], d["free"] = total, used, num(k.Free)*1024
			}
			add(w, d, eArr)
		case "parity":
			add(w, parityWidget(ar.Array.ParityCheckStatus, histR), eArr)
		case "happening":
			add(w, p.happening(w, ar.Array.ParityCheckStatus, movR, dockR, act), eArr)
		case "load":
			var rx, tx float64
			for _, n := range met.Metrics.Network {
				if isPhysicalNIC(n.Name) {
					rx += n.RxSec
					tx += n.TxSec
				}
			}
			add(w, map[string]any{"cpu": met.Metrics.CPU.PercentTotal, "mem": met.Metrics.Memory.PercentTotal, "memUsed": met.Metrics.Memory.Used,
				"rx": rx, "tx": tx, "history": p.historyPoints(), "now": time.Now().Unix()}, eMetrics)
		case "disks":
			add(w, disksWidget(ar.Array.Parities, ar.Array.Disks, ar.Array.Caches, w.Opts["group"], w.Opts["cache"]), eArr)
		case "power":
			add(w, upsWidget(upsR), eUPS)
		case "services":
			add(w, servicesWidget(dockR, st), eDock)
		case "vms":
			add(w, vmsWidget(vmsR), eVMs)
		case "network":
			var n struct {
				Server struct{ Lanip, Remoteurl string }
			}
			_ = json.Unmarshal(netR, &n)
			pub := ""
			if h, err := parseHost(n.Server.Remoteurl); err == nil && n.Server.Remoteurl != "" {
				pub = h
			}
			add(w, map[string]any{"lan": n.Server.Lanip, "public": pub}, eNetwork)
		case "media":
			add(w, media, nil)
		}
	}
	out["state"] = map[string]string{"level": level, "text": text}
	out["widgets"] = widgets
	return out
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		var f float64
		_, _ = fmt.Sscan(x, &f)
		return f
	}
	return 0
}

func pctOf(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	return a / b * 100
}

// uptimeSeconds: Unraid gives uptime as the boot time (ISO) or seconds, depending on the version.
func uptimeSeconds(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		if t, err := time.Parse(time.RFC3339, x); err == nil {
			return time.Since(t).Seconds()
		}
		return num(x)
	}
	return 0
}

func isPhysicalNIC(n string) bool {
	return strings.HasPrefix(n, "eth") || strings.HasPrefix(n, "bond") || strings.HasPrefix(n, "en") || (strings.HasPrefix(n, "br") && !strings.HasPrefix(n, "br-"))
}

func parityValid(ps []uDisk) bool {
	if len(ps) == 0 {
		return false
	}
	for _, d := range ps {
		if d.Status != "" && d.Status != "DISK_OK" {
			return false
		}
	}
	return true
}

func parityWidget(ps uParity, histR json.RawMessage) map[string]any {
	d := map[string]any{}
	if ps.Running != nil && *ps.Running {
		d["running"] = true
		d["paused"] = ps.Paused != nil && *ps.Paused
		d["progress"] = ps.Progress
		d["correcting"] = ps.Correcting != nil && *ps.Correcting
		d["errors"] = ps.Errors
	}
	var h struct {
		ParityHistory []struct {
			Date     any
			Duration *float64
			Speed    any
			Status   string
			Errors   *float64
		}
	}
	_ = json.Unmarshal(histR, &h)
	type run struct {
		t      time.Time
		errs   float64
		dur    float64
		speed  any
		status string
	}
	var runs []run
	for _, x := range h.ParityHistory {
		t := parseWhen(x.Date)
		if t.IsZero() {
			continue
		}
		r := run{t: t, speed: x.Speed, status: x.Status}
		if x.Errors != nil {
			r.errs = *x.Errors
		}
		if x.Duration != nil {
			r.dur = *x.Duration
		}
		runs = append(runs, r)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].t.After(runs[j].t) })
	if len(runs) > 0 {
		l := runs[0]
		d["last"] = map[string]any{"date": l.t, "errors": l.errs, "duration": l.dur, "speed": l.speed, "status": l.status}
		clean := 0
		for _, r := range runs {
			if r.errs != 0 || (r.status != "" && !strings.EqualFold(r.status, "OK") && !strings.Contains(strings.ToLower(r.status), "ok")) {
				break
			}
			clean++
		}
		d["cleanRuns"] = clean
		d["runs"] = len(runs)
	} else if t := parseWhen(ps.Date); !t.IsZero() {
		d["last"] = map[string]any{"date": t, "errors": ps.Errors, "duration": ps.Duration, "speed": ps.Speed}
	}
	return d
}

func parseWhen(v any) time.Time {
	switch x := v.(type) {
	case string:
		for _, f := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006 Jan 2 15:04:05", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(f, x); err == nil {
				return t
			}
		}
	case float64:
		if x > 1e12 {
			return time.UnixMilli(int64(x))
		}
		if x > 1e8 {
			return time.Unix(int64(x), 0)
		}
	}
	return time.Time{}
}

func diskRow(d uDisk) map[string]any {
	r := map[string]any{"name": diskName(d.Name), "size": d.Size * 1024, "state": "active"}
	if d.IsSpinning != nil && !*d.IsSpinning && (d.Rotational == nil || *d.Rotational) {
		r["state"] = "standby"
	}
	if d.Temp != nil && *d.Temp > 0 {
		r["temp"] = *d.Temp
		if d.Warning != nil && *d.Warning > 0 && *d.Temp >= *d.Warning {
			r["hot"] = true
		}
	}
	if d.FsSize != nil && *d.FsSize > 0 && d.FsUsed != nil {
		r["pct"] = *d.FsUsed / *d.FsSize * 100
	}
	switch {
	case strings.Contains(d.Status, "DSBL"), strings.Contains(d.Status, "INVALID"), strings.Contains(d.Status, "WRONG"):
		r["problem"] = "disabled"
	case strings.Contains(d.Status, "NP"):
		r["problem"] = "missing"
	case d.NumErrors > 0:
		r["problem"] = fmt.Sprintf("%.0f errors", d.NumErrors)
	}
	return r
}

// diskName turns "disk3" into "Disk 3", "parity2" into "Parity 2".
func diskName(n string) string {
	for _, p := range []string{"parity", "disk", "cache"} {
		if strings.HasPrefix(n, p) {
			rest := strings.TrimPrefix(n, p)
			name := strings.ToUpper(p[:1]) + p[1:]
			if rest != "" {
				name += " " + rest
			}
			return name
		}
	}
	if n == "" {
		return "Disk"
	}
	return strings.ToUpper(n[:1]) + n[1:]
}

func disksWidget(par, data, cache []uDisk, group, withCache bool) map[string]any {
	rows := []map[string]any{}
	for _, d := range par {
		rows = append(rows, diskRow(d))
	}
	// Runs of 3 or more data disks of the same size with nothing wrong become one row.
	for i := 0; i < len(data); {
		j := i
		if group {
			for j+1 < len(data) && data[j+1].Size == data[i].Size {
				j++
			}
		}
		healthy := func(k int) bool { r := diskRow(data[k]); return r["problem"] == nil && r["hot"] == nil }
		if j-i+1 >= 3 {
			// break the run at any disk that needs attention
			k := i
			for k <= j {
				if !healthy(k) {
					rows = append(rows, diskRow(data[k]))
					k++
					continue
				}
				e := k
				for e+1 <= j && healthy(e+1) {
					e++
				}
				if e-k+1 >= 3 {
					rows = append(rows, groupRow(data[k:e+1]))
				} else {
					for x := k; x <= e; x++ {
						rows = append(rows, diskRow(data[x]))
					}
				}
				k = e + 1
			}
		} else {
			for x := i; x <= j; x++ {
				rows = append(rows, diskRow(data[x]))
			}
		}
		i = j + 1
	}
	if withCache {
		for _, d := range cache {
			r := diskRow(d)
			r["cache"] = true
			rows = append(rows, r)
		}
	}
	return map[string]any{"rows": rows}
}

func groupRow(ds []uDisk) map[string]any {
	var used, size float64
	var tmin, tmax float64 = 1e9, 0
	standby := 0
	for _, d := range ds {
		r := diskRow(d)
		if d.FsSize != nil && d.FsUsed != nil {
			used += *d.FsUsed
			size += *d.FsSize
		}
		if t, ok := r["temp"].(float64); ok {
			tmin, tmax = min(tmin, t), max(tmax, t)
		}
		if r["state"] == "standby" {
			standby++
		}
	}
	r := map[string]any{"name": diskName(ds[0].Name) + "–" + strings.TrimPrefix(ds[len(ds)-1].Name, "disk"), "count": len(ds), "size": ds[0].Size * 1024, "standby": standby}
	if size > 0 {
		r["pct"] = used / size * 100
	}
	if tmax > 0 {
		r["tempMin"], r["tempMax"] = tmin, tmax
	}
	return r
}

func upsWidget(raw json.RawMessage) map[string]any {
	var u struct {
		UpsDevices []struct {
			Status  string
			Battery struct{ ChargeLevel, EstimatedRuntime *float64 }
			Power   struct{ LoadPercentage, CurrentPower *float64 }
		}
	}
	_ = json.Unmarshal(raw, &u)
	if len(u.UpsDevices) == 0 {
		return map[string]any{"none": true}
	}
	d := u.UpsDevices[0]
	return map[string]any{"status": d.Status, "charge": d.Battery.ChargeLevel, "runtime": d.Battery.EstimatedRuntime, "load": d.Power.LoadPercentage, "watts": d.Power.CurrentPower}
}

type uContainer struct {
	ID    string   `json:"id"`
	Names []string `json:"names"`
	State string   `json:"state"`
}

func containerName(c uContainer) string {
	if len(c.Names) == 0 {
		return ""
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

func containersOf(raw json.RawMessage) []uContainer {
	var d struct {
		Docker struct{ Containers []uContainer }
	}
	_ = json.Unmarshal(raw, &d)
	return d.Docker.Containers
}

func servicesWidget(raw json.RawMessage, st PublicState) map[string]any {
	cs := containersOf(raw)
	running := 0
	for _, c := range cs {
		if strings.EqualFold(c.State, "RUNNING") {
			running++
		}
	}
	d := map[string]any{"running": running, "total": len(cs)}
	if st.SvcMode == "names" {
		var list []map[string]any
		for _, name := range st.Services {
			state := "missing"
			for _, c := range cs {
				if strings.EqualFold(containerName(c), name) {
					state = strings.ToLower(c.State)
				}
			}
			list = append(list, map[string]any{"name": name, "state": state})
		}
		d["names"] = list
		d["more"] = max(0, len(cs)-len(list))
	}
	return d
}

func vmsWidget(raw json.RawMessage) map[string]any {
	var v struct {
		Vms struct {
			Domains []struct{ Name, State string }
		}
	}
	_ = json.Unmarshal(raw, &v)
	running := 0
	var list []map[string]any
	for _, d := range v.Vms.Domains {
		if strings.EqualFold(d.State, "RUNNING") {
			running++
		}
		list = append(list, map[string]any{"name": d.Name, "state": strings.ToLower(d.State)})
	}
	return map[string]any{"running": running, "total": len(list), "list": list}
}

// happening is the public version of Dashboard's "What's happening": functions, not processes.
func (p *StatusPage) happening(w PubWidget, ps uParity, movR, dockR json.RawMessage, act *Activity) map[string]any {
	var rows []map[string]any
	if ps.Running != nil && *ps.Running {
		r := map[string]any{"kind": "parity", "title": "Parity check", "text": "Checking the parity disks", "progress": ps.Progress}
		if ps.Paused != nil && *ps.Paused {
			r["text"] = "Paused"
		}
		rows = append(rows, r)
	}
	var mv struct {
		Vars struct{ ShareMoverActive *bool }
	}
	_ = json.Unmarshal(movR, &mv)
	moverOn := mv.Vars.ShareMoverActive != nil && *mv.Vars.ShareMoverActive
	if act != nil {
		var sharesR, sharesW float64
		var clients []string
		transfers := 0
		cont := map[string]float64{}
		names := map[string]string{}
		for _, c := range containersOf(dockR) {
			names[c.ID] = containerName(c)
		}
		for _, g := range act.Groups {
			switch g.Kind {
			case "mover":
				moverOn = true
			case "shares":
				sharesR += g.Read
				sharesW += g.Write
			case "smb", "nfs":
				transfers++
				if g.Ref != "" {
					clients = append(clients, g.Ref)
				}
			case "container":
				cont[g.Ref] += g.Read + g.Write + g.CPU*1e6
			}
		}
		if t := p.h.transfers.Now(); t != nil {
			r := map[string]any{"kind": "transfer", "title": "Large file transfer", "text": "Copying to the server", "rate": t.Rate}
			if t.Out {
				r["text"] = "Copying from the server"
			}
			if w.Opts["clients"] {
				r["who"] = cmp.Or(t.Name, strings.Join(t.Who, " or "))
			}
			rows = append(rows, r)
		} else if transfers > 0 {
			dir := "Reading and writing"
			switch {
			case sharesW > 2*sharesR:
				dir = "Copying to the server"
			case sharesR > 2*sharesW:
				dir = "Copying from the server"
			}
			r := map[string]any{"kind": "transfer", "title": "File transfer", "text": dir, "rate": sharesR + sharesW}
			if w.Opts["clients"] && len(clients) > 0 {
				r["who"] = strings.Join(clients, ", ")
			} else if transfers > 1 {
				r["who"] = fmt.Sprintf("%d computers", transfers)
			}
			rows = append(rows, r)
		}
		type cv struct {
			id string
			v  float64
		}
		var cl []cv
		for id, v := range cont {
			cl = append(cl, cv{id, v})
		}
		sort.Slice(cl, func(i, j int) bool { return cl[i].v > cl[j].v })
		shown := 0
		for _, c := range cl {
			if shown == 3 {
				break
			}
			name := ""
			for id, n := range names {
				if c.id != "" && (strings.HasPrefix(id, c.id) || strings.HasPrefix(c.id, id) || strings.HasSuffix(id, c.id)) {
					name = n
				}
			}
			title := "An app is busy"
			if w.Opts["containers"] && name != "" {
				title = name
			}
			rows = append(rows, map[string]any{"kind": "container", "title": title, "text": "Busy"})
			shown++
		}
	}
	if moverOn {
		rows = append([]map[string]any{{"kind": "mover", "title": "Mover", "text": "Moving files from cache to the array"}}, rows...)
	}
	if w.Opts["alerts"] {
		if a := p.h.guard.State(); a != nil && a.Active {
			rows = append([]map[string]any{{"kind": "alert", "title": "Possible ransomware activity", "text": "Files are being rewritten quickly; the owner has been alerted"}}, rows...)
		}
	}
	return map[string]any{"rows": rows}
}

func (p *StatusPage) mediaCounts(ctx context.Context) map[string]any {
	a := p.h.arrdeck
	if a == nil {
		return map[string]any{}
	}
	a.fresh()
	a.mu.Lock()
	var srv *ArrServer
	if len(a.srv) > 0 {
		s := a.srv[0]
		srv = &s
	}
	a.mu.Unlock()
	out := map[string]any{}
	if srv == nil {
		return out
	}
	count := func(svc, path, key string) {
		c := srv.get(svc)
		if c == nil {
			return
		}
		req, err := http.NewRequestWithContext(ctx, "GET", c.URL+"/api/"+apiVersion(svc)+path, nil)
		if err != nil {
			return
		}
		req.Header.Set("X-Api-Key", c.Key)
		if c.User != "" {
			req.SetBasicAuth(c.User, c.Pass)
		}
		res, err := client(c.SelfSigned, 15*time.Second).Do(req)
		if err != nil {
			return
		}
		defer res.Body.Close()
		var list []json.RawMessage
		if res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&list) == nil {
			out[key] = len(list)
		}
	}
	count("radarr", "/movie", "movies")
	count("sonarr", "/series", "shows")
	count("mangarr", "/series", "manga")
	return out
}

// ---------- load history ----------

// While the hub runs, it records processor and memory use every 15 seconds (or as set under
// Public page), whether the public page is on or off. It keeps 30 days in /config/hub/status-history.csv,
// so the points survive restarts and go into backups; older points are dropped as new ones come.
//
// The file is one line per point, "unix seconds,cpu %,memory %", oldest first. New points are
// added to its end (no rewriting the whole file every 15 seconds); once an hour it is rewritten
// without the points older than 30 days. The chart gets the last 24 hours as 5-minute averages.
const (
	histKeep    = 30 * 24 * time.Hour
	histChart   = 24 * time.Hour
	histBucket  = 5 * time.Minute
	histMinStep = 15 * time.Second
	histMaxPts  = int(histKeep / histMinStep)
	histCompact = time.Hour
)

// recording: the hub records the whole time it runs, whether the public page is on or off,
// as long as it has an Unraid address. Signed-in pages read it from /api/history.
func (p *StatusPage) recording(PublicState) bool {
	return p.h.guard != nil && p.h.guard.url != "" && p.h.guard.key != ""
}

func (p *StatusPage) RunHistory(ctx context.Context) {
	for {
		st := p.settings()
		every := time.Duration(st.HistEvery) * time.Second
		wait := every
		if p.recording(st) {
			p.hmu.Lock()
			var since time.Duration = every
			if n := len(p.history); n > 0 {
				since = time.Since(p.history[n-1].At)
			}
			p.hmu.Unlock()
			if since >= every-time.Second {
				p.sampleHistory(ctx)
			} else {
				wait = every - since
			}
		}
		// Check at least every 15 seconds, so a change of setting applies quickly.
		wait = min(max(wait, time.Second), histMinStep)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (p *StatusPage) sampleHistory(ctx context.Context) {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var m struct {
		Metrics struct {
			CPU    struct{ PercentTotal float64 }
			Memory struct{ PercentTotal float64 }
		}
	}
	if err := p.gql(c, qMetrics, &m); err != nil {
		return
	}
	p.addSample(pubSample{time.Now(), m.Metrics.CPU.PercentTotal, m.Metrics.Memory.PercentTotal})
}

func histLine(s pubSample) string {
	return fmt.Sprintf("%d,%s,%s\n", s.At.Unix(), strconv.FormatFloat(round1(s.CPU), 'f', -1, 64), strconv.FormatFloat(round1(s.Mem), 'f', -1, 64))
}

func (p *StatusPage) addSample(s pubSample) {
	p.hmu.Lock()
	defer p.hmu.Unlock()
	p.history = append(p.history, s)
	trimmed := p.trimLocked(s.At)
	if p.histPath == "" {
		return
	}
	if trimmed && time.Since(p.compacted) >= histCompact {
		p.compactLocked()
		return
	}
	f, err := os.OpenFile(p.histPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.WriteString(histLine(s))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil && time.Since(p.histErrAt) > time.Hour {
		p.histErrAt = time.Now()
		log.Printf("public page: saving the load history: %v", err)
	}
}

// trimLocked drops points older than 30 days (and keeps the count bounded whatever the clock does).
func (p *StatusPage) trimLocked(now time.Time) bool {
	before := len(p.history)
	cut := now.Add(-histKeep)
	i := sort.Search(len(p.history), func(i int) bool { return !p.history[i].At.Before(cut) })
	p.history = p.history[i:]
	if n := len(p.history) - histMaxPts - 100; n > 0 {
		p.history = p.history[n:]
	}
	return len(p.history) != before
}

// compactLocked rewrites the file with only the points kept.
func (p *StatusPage) compactLocked() {
	p.compacted = time.Now()
	var b strings.Builder
	b.Grow(len(p.history) * 24)
	for _, s := range p.history {
		b.WriteString(histLine(s))
	}
	if err := writeFileAtomic(p.histPath, []byte(b.String()), 0o600); err != nil {
		log.Printf("public page: saving the load history: %v", err)
	}
}

func (p *StatusPage) loadHistory() {
	if p.histPath == "" {
		return
	}
	f, err := os.Open(p.histPath)
	if err != nil {
		return
	}
	defer f.Close()
	var pts []pubSample
	bad := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), ",")
		if len(parts) != 3 {
			bad++
			continue
		}
		t, e1 := strconv.ParseInt(parts[0], 10, 64)
		c, e2 := strconv.ParseFloat(parts[1], 64)
		m, e3 := strconv.ParseFloat(parts[2], 64)
		if e1 != nil || e2 != nil || e3 != nil {
			bad++ // e.g. a line cut short by a power cut: skip it
			continue
		}
		pts = append(pts, pubSample{time.Unix(t, 0), c, m})
	}
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].At.Before(pts[j].At) })
	p.hmu.Lock()
	defer p.hmu.Unlock()
	p.history = pts
	if p.trimLocked(time.Now()) || bad > 0 {
		p.compactLocked()
	} else {
		p.compacted = time.Now()
	}
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// historyPoints is what the public chart shows: the last 24 hours, as 5-minute averages.
func (p *StatusPage) historyPoints() [][3]float64 { return p.historyRange(histChart, histBucket) }

// historyRange gives the points of the last span, averaged per bucket (stamped with the latest
// time in each bucket). Buckets with no points are left out, so gaps stay visible.
func (p *StatusPage) historyRange(span, bucket time.Duration) [][3]float64 {
	p.hmu.Lock()
	defer p.hmu.Unlock()
	cut := time.Now().Add(-span)
	i := sort.Search(len(p.history), func(i int) bool { return !p.history[i].At.Before(cut) })
	out := [][3]float64{}
	var key int64 = -1
	var n, cpu, mem float64
	var last int64
	flush := func() {
		if n > 0 {
			out = append(out, [3]float64{float64(last), round1(cpu / n), round1(mem / n)})
		}
		n, cpu, mem = 0, 0, 0
	}
	step := max(int64(bucket/time.Second), 1)
	for _, s := range p.history[i:] {
		if k := s.At.Unix() / step; k != key {
			flush()
			key = k
		}
		n++
		cpu += s.CPU
		mem += s.Mem
		last = s.At.Unix()
	}
	flush()
	return out
}

// ---------- serving ----------

// IsStatusHost reports whether the request came in on the page's own domain.
func (p *StatusPage) IsStatusHost(r *http.Request) bool {
	st := p.settings()
	if !st.Enabled || st.Host == "" {
		return false
	}
	h := r.Host
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	return strings.EqualFold(h, st.Host)
}

// Wrap keeps the page's own domain to the page alone: everything else answers Not found there.
func (p *StatusPage) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.IsStatusHost(r) {
			switch {
			case r.URL.Path == "/" || r.URL.Path == "/status":
				r2 := r.Clone(r.Context())
				r2.URL.Path = "/status"
				next.ServeHTTP(w, r2)
			case r.URL.Path == "/status/data", r.URL.Path == "/assets/status.js", r.URL.Path == "/assets/status.css", r.URL.Path == "/assets/icon.png", r.URL.Path == "/assets/icon.svg":
				next.ServeHTTP(w, r)
			default:
				http.NotFound(w, r)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

func pubHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func (h *Hub) statusRoutes(mux *http.ServeMux, page func(http.ResponseWriter)) {
	p := h.status
	// a signed-in admin can look at the page while it is off (Preview)
	allowed := func(r *http.Request) bool { return p.settings().Enabled || h.auth.Session(r) != nil }
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		if !allowed(r) {
			http.NotFound(w, r)
			return
		}
		pubHeaders(w)
		w.Header().Set("Cache-Control", "no-cache")
		page(w)
	})
	mux.HandleFunc("GET /status/data", func(w http.ResponseWriter, r *http.Request) {
		if !allowed(r) {
			http.NotFound(w, r)
			return
		}
		pubHeaders(w)
		w.Header().Set("Cache-Control", "no-store")
		out := p.Data(r.Context())
		if out["online"] == false && h.auth.Session(r) != nil { // only a signed-in admin sees why
			c := make(map[string]any, len(out)+1)
			for k, v := range out {
				c[k] = v
			}
			p.mu.Lock()
			c["reason"] = p.err
			p.mu.Unlock()
			out = c
		}
		writeJSON(w, 200, out)
	})
	mux.HandleFunc("GET /api/public", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		h.writePublicSettings(w)
	}))
	mux.HandleFunc("PUT /api/public", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in PublicState
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		st := normalizePublic(in)
		if err := h.store.Update(func(x *State) error { x.Public = st; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		p.mu.Lock()
		p.cached = nil // show the change right away
		p.mu.Unlock()
		log.Printf("public page: %s turned it %s", h.cfg.User, map[bool]string{true: "on", false: "off"}[st.Enabled])
		h.writePublicSettings(w)
	}))
	// The full load history for signed-in pages: ?hours=1..720 (default 24), ?points=max points (default 300).
	mux.HandleFunc("GET /api/history", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		hours, points := 24, 300
		if v, err := strconv.Atoi(r.URL.Query().Get("hours")); err == nil && v >= 1 && v <= 720 {
			hours = v
		}
		if v, err := strconv.Atoi(r.URL.Query().Get("points")); err == nil && v >= 10 && v <= 5000 {
			points = v
		}
		span := time.Duration(hours) * time.Hour
		bucket := max(span/time.Duration(points), histMinStep)
		writeJSON(w, 200, map[string]any{"every": p.settings().HistEvery, "bucket": int(bucket / time.Second),
			"recording": p.recording(p.settings()), "points": p.historyRange(span, bucket), "now": time.Now().Unix()})
	}))
	mux.HandleFunc("GET /api/public/containers", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var raw json.RawMessage
		if err := p.gql(r.Context(), qDocker, &raw); err != nil {
			jsonErr(w, 502, err)
			return
		}
		var names []string
		for _, c := range containersOf(raw) {
			if n := containerName(c); n != "" {
				names = append(names, n)
			}
		}
		sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
		writeJSON(w, 200, map[string]any{"names": names})
	}))
}

func (h *Hub) writePublicSettings(w http.ResponseWriter) {
	st := h.status.settings()
	var cat []map[string]any
	for _, c := range pubCatalog {
		var opts []map[string]string
		for _, o := range c.Opts {
			opts = append(opts, map[string]string{"key": o[0], "label": o[1]})
		}
		cat = append(cat, map[string]any{"id": c.ID, "name": c.Name, "desc": c.Desc, "opts": opts})
	}
	pub := env("HUB_PUBLIC_URL", "")
	writeJSON(w, 200, map[string]any{"settings": st, "catalog": cat, "publicUrl": strings.TrimRight(pub, "/"),
		"unraid": h.guard.url != "" && h.guard.key != ""})
}
