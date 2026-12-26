package main

// The assistant's actions. The model only asks for an action; the hub decides whether it runs.
// Every action has a level (Assistant → Setup, per action):
//   auto     runs right away (looking things up)
//   approve  waits for you to press Approve on a card that says exactly what will happen
//   code     also needs your password, or your authenticator code if two-step sign-in is on
//   off      the model is not even told the action exists
// The card's wording comes from the hub, from the exact target the hub resolved, never from the
// model, and text the actions read back (logs, names) cannot approve anything.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type aiArgs map[string]any

func (a aiArgs) str(k string) string {
	switch v := a[k].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func (a aiArgs) num(k string, def int) int {
	switch v := a[k].(type) {
	case float64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func (a aiArgs) boolean(k string) bool {
	switch v := a[k].(type) {
	case bool:
		return v
	case string:
		return v == "true" || v == "yes"
	}
	return false
}

type aiTool struct {
	Name   string
	Desc   string
	Params map[string]any
	Level  string // default level
	Min    string // lowest level the setup page allows ("" = auto)
	Need   string // the service it needs, an aiLink's ID (ai_links.go), or ""
	Group  string // for the setup page
	Title  string // for the setup page
	Slow   string // what the card says while Prepare works, when that can take a while
	AutoOK bool   // may be set to run by itself, though it changes something
	Final  bool   // the hub's own result is the whole answer: the model isn't asked to repeat it
	// Prepare checks the arguments, finds the exact target and returns what the hub is about to
	// do, in words; it may add resolved values (ids) to the arguments. levelUp raises the level
	// for this one call (for example a forced VM power-off).
	Prepare func(ctx context.Context, h *Hub, a aiArgs) (label string, levelUp string, err error)
	// Target names the argument that says what the action is for. The user must have named it:
	// a small model sometimes picks the wrong thing late in a long conversation.
	Target string
	// Said is a word the user must have written for the action to make sense at all.
	Said string
	Run  func(ctx context.Context, h *Hub, a aiArgs) (string, error)
}

var levelRank = map[string]int{"auto": 0, "approve": 1, "code": 2}

func maxLevel(a, b string) string {
	if levelRank[b] > levelRank[a] {
		return b
	}
	return a
}

func obj(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

func strP(desc string, enum ...string) map[string]any {
	m := map[string]any{"type": "string", "description": desc}
	if len(enum) > 0 {
		m["enum"] = enum
	}
	return m
}

func (h *Hub) aiTools() []*aiTool {
	appIDs := []string{}
	for _, d := range h.apps.Defs() {
		if d.On() {
			appIDs = append(appIDs, d.ID)
		}
	}
	if h.dialdeck.Enabled() {
		appIDs = append(appIDs, "dialdeck")
	}
	out := []*aiTool{
		{Name: "hub_status", Group: "Hub", Title: "Check the hub and its apps", Level: "auto",
			Desc:   "Only RaidPilot itself and its built-in apps (running, crashed, restarts), the time, and any ransomware alert. For the server use server_status.",
			Params: obj(map[string]any{}), Run: aiHubStatus},
		{Name: "nightly_check", Group: "Hub", Title: "Read the nightly check", Level: "auto",
			Desc:   "What RaidPilot's own check of itself, its apps and the server found last night: what is broken and what to look at. It only reports.",
			Params: obj(map[string]any{}), Run: aiNightCheck},
		{Name: "find", Group: "Hub", Title: "Find files, papers, notes, events and contacts", Level: "auto", Final: true,
			Desc:   "Finds the user's own things by words: files, papers, notes, chats, places, calendar events, contacts, links, podcasts, movies. For \"where is\", \"find\", \"look for\".",
			Params: obj(map[string]any{"words": strP("The words to look for, without \"find\" or \"my\"")}, "words"), Run: aiFind},
		{Name: "server_status", Group: "Unraid", Title: "Check the server", Level: "auto", Need: "unraid",
			Desc:   "How the server is doing: array state, space, parity check, each disk (status, temperature, errors, how full), CPU and memory use.",
			Params: obj(map[string]any{}), Run: aiServerStatus},
		{Name: "list_containers", Group: "Unraid", Title: "List Docker containers", Level: "auto", Need: "unraid",
			Desc: "Docker containers on Unraid with their state and whether an update is waiting.", Params: obj(map[string]any{}),
			Run: func(ctx context.Context, h *Hub, a aiArgs) (string, error) { return aiListContainers(ctx, h) }},
		{Name: "list_vms", Group: "Unraid", Title: "List virtual machines", Level: "auto", Need: "unraid",
			Desc: "Virtual machines on Unraid and their state.", Params: obj(map[string]any{}),
			Run: func(ctx context.Context, h *Hub, a aiArgs) (string, error) { return aiListVMs(ctx, h) }},
		{Name: "activity", Group: "Unraid", Title: "See what is using the server", Level: "auto",
			Desc:   "What is using the disks and CPU right now: mover, parity, file transfers (which computer), containers, VMs.",
			Params: obj(map[string]any{}), Run: aiActivity},
		{Name: "read_logs", Group: "Logs", Title: "Read the hub's logs", Level: "auto",
			Desc: "Recent lines from the hub's log (the hub and every app). Use to find out why something failed.",
			Params: obj(map[string]any{
				"source": strP("Only this source: an app id, or hub, auth, http, backup, firewall, clipboard, guard, unraid-api. Leave out for all."),
				"level":  strP("Lowest level to show", "error", "warn", "info"),
				"search": strP("Words that must appear"),
			}), Run: aiReadLogs},
		{Name: "unraid_log", Group: "Logs", Title: "Read Unraid's logs", Level: "auto",
			Desc: "The end of one of Unraid's own logs, syslog by default.",
			Params: obj(map[string]any{
				"file":   strP("Log file name, for example syslog, docker.log, dmesg, libvirt/libvirtd.log"),
				"search": strP("Only lines with these words"),
			}), Run: aiUnraidLog},
		{Name: "restart_app", Group: "Hub", Title: "Restart a hub app", Level: "approve",
			Desc:   "Restart one of RaidPilot's own built-in apps (" + strings.Join(appIDs, ", ") + "). Not for Docker containers: use the container tool for those.",
			Params: obj(map[string]any{"app": strP("Hub app id", appIDs...)}, "app"), Target: "app",
			Prepare: func(ctx context.Context, h *Hub, a aiArgs) (string, string, error) {
				id := strings.ToLower(a.str("app"))
				if !slices.Contains(appIDs, id) {
					return "", "", fmt.Errorf("no app %q; the apps are: %s", id, strings.Join(appIDs, ", "))
				}
				a["app"] = id
				return "Restart the hub app " + h.appName(id), "", nil
			},
			Run: func(ctx context.Context, h *Hub, a aiArgs) (string, error) {
				id := a.str("app")
				if id == "dialdeck" {
					h.dialdeck.RestartWorker()
				} else {
					h.apps.Stop(id)
					h.apps.Start(id)
				}
				return h.appName(id) + " restarted.", nil
			}},
		{Name: "container", Group: "Unraid", Title: "Start, stop or restart a container", Level: "approve", Need: "unraid",
			Desc:   "Start, stop, restart, pause or unpause a Docker container on Unraid." + h.aiNames("containers"),
			Target: "name", Params: obj(map[string]any{"name": strP("Container name"),
				"action": strP("What to do", "start", "stop", "restart", "pause", "unpause")}, "name", "action"),
			Prepare: aiPrepContainer, Run: aiRunContainer},
		{Name: "vm", Group: "Unraid", Title: "Start, stop or restart a VM", Level: "approve", Need: "unraid",
			Desc:   "Start, shut down, pause, resume or reboot a virtual machine. force_stop pulls the plug." + h.aiNames("vms"),
			Target: "name", Params: obj(map[string]any{"name": strP("VM name"),
				"action": strP("What to do", "start", "stop", "pause", "resume", "reboot", "force_stop")}, "name", "action"),
			Prepare: aiPrepVM, Run: aiRunVM},
		{Name: "parity_check", Group: "Unraid", Title: "Start, pause or cancel a parity check", Level: "approve", Need: "unraid",
			Desc: "Start, pause, resume or cancel a parity check. correct=true fixes errors it finds.",
			Params: obj(map[string]any{"action": strP("What to do", "start", "pause", "resume", "cancel"),
				"correct": map[string]any{"type": "boolean", "description": "Write corrections (start only)"}}, "action"),
			Prepare: aiPrepParity, Run: aiRunParity, Said: "parity"},
		{Name: "array", Group: "Unraid", Title: "Start or stop the array", Level: "code", Min: "approve", Need: "unraid",
			Desc:    "Start or stop the Unraid array. Stopping it stops every share, container and VM that uses it.",
			Params:  obj(map[string]any{"action": strP("What to do", "start", "stop")}, "action"),
			Prepare: aiPrepArray, Run: aiRunArray, Said: "array"},
		{Name: "ha_states", Group: "Home Assistant", Title: "Look up Home Assistant devices", Level: "auto", Need: "ha",
			Desc: "Find Home Assistant devices and their state (lights, switches, sensors, doors...).",
			Params: obj(map[string]any{"search": strP("Words in the name or id, for example kitchen light"),
				"domain": strP("Only this kind, for example light, switch, sensor, climate, cover, lock")}), Run: aiHAStates},
		{Name: "ha_action", Group: "Home Assistant", Title: "Control a Home Assistant device", Level: "approve", Need: "ha",
			Desc: "Run a Home Assistant action on a device, for example light.turn_on, switch.turn_off, scene.turn_on, climate.set_temperature.",
			Params: obj(map[string]any{"action": strP("domain.service, for example light.turn_off"),
				"entity_id": strP("The device's entity id, from ha_states"),
				"data":      map[string]any{"type": "object", "description": "Extra settings, for example {\"brightness_pct\": 40}"}}, "action", "entity_id"),
			Prepare: aiPrepHA, Run: aiRunHA, Target: "entity_id"},
	}
	for _, l := range aiLinks {
		if l.Tools == nil {
			continue
		}
		for _, t := range l.Tools(h) {
			t.Need, t.Group = l.ID, l.Name
			out = append(out, t)
		}
	}
	return out
}

func (h *Hub) appName(id string) string {
	if id == "dialdeck" {
		return "DialDeck"
	}
	for _, d := range h.apps.Defs() {
		if d.ID == id {
			return d.Name
		}
	}
	return id
}

// ---- look-ups ----

func aiHubStatus(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "Time: %s. Hub %s, up %s.\nApps:\n", time.Now().Format("Mon 2 Jan 15:04"), version, time.Since(hubStarted).Round(time.Minute))
	for _, s := range h.apps.Status() {
		if s.State == "off" {
			continue
		}
		fmt.Fprintf(&b, "- %s (%s): %s since %s, %d restarts\n", s.Name, s.ID, s.State, s.Since.Format("15:04"), s.Restarts)
	}
	if h.dialdeck.Enabled() {
		b.WriteString("- DialDeck (dialdeck): built in\n")
	}
	if g := h.guard.State(); g != nil {
		fmt.Fprintf(&b, "RANSOMWARE ALERT: active=%v, clients %s, writing %s/s. %s\n", g.Active, strings.Join(g.Clients, ", "), sizeText(int64(g.Write)), g.Action)
	} else {
		b.WriteString("No ransomware alert.\n")
	}
	if n := len(L.Find(LogQuery{Min: "error", Limit: 500})); n > 0 {
		fmt.Fprintf(&b, "%d error lines in the recent log (read_logs level=error).\n", n)
	}
	return b.String(), nil
}

func pct(used, total float64) string {
	if total <= 0 {
		return "?"
	}
	return strconv.Itoa(int(used/total*100+0.5)) + "%"
}

func aiServerStatus(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	type disk struct {
		Name       string
		Status     string
		Temp       *int
		NumErrors  json.Number
		IsSpinning *bool
		FsSize     json.Number
		FsFree     json.Number
	}
	var res struct {
		Array struct {
			State    string
			Capacity struct {
				Kilobytes struct{ Free, Used, Total string }
			}
			Parity struct {
				Status   string
				Progress *int
				Running  bool
				Paused   bool
				Errors   *int
				Speed    string
			} `json:"parityCheckStatus"`
			Parities, Disks, Caches []disk
		}
		Metrics struct {
			CPU    struct{ PercentTotal float64 }
			Memory struct{ PercentTotal float64 }
		}
	}
	dq := `name status temp numErrors isSpinning fsSize fsFree`
	err := h.unraidGQL(ctx, `query { array { state capacity { kilobytes { free used total } }
		parityCheckStatus { status progress running paused errors speed }
		parities { `+dq+` } disks { `+dq+` } caches { `+dq+` } }
		metrics { cpu { percentTotal } memory { percentTotal } } }`, nil, &res)
	if err != nil {
		return "", err
	}
	ar := res.Array
	var problems []string
	used, _ := strconv.ParseFloat(ar.Capacity.Kilobytes.Used, 64)
	total, _ := strconv.ParseFloat(ar.Capacity.Kilobytes.Total, 64)
	var b strings.Builder
	fmt.Fprintf(&b, "Array: %s, %s of %s used (%s). CPU %.0f%%, memory %.0f%%.\n", ar.State,
		sizeText(int64(used*1024)), sizeText(int64(total*1024)), pct(used, total), res.Metrics.CPU.PercentTotal, res.Metrics.Memory.PercentTotal)
	p := ar.Parity
	switch {
	case p.Running && p.Paused:
		fmt.Fprintf(&b, "Parity check: paused at %d%%.\n", deref(p.Progress))
	case p.Running:
		fmt.Fprintf(&b, "Parity check: running, %d%%, %s, %d errors so far.\n", deref(p.Progress), p.Speed, deref(p.Errors))
	default:
		fmt.Fprintf(&b, "Parity check: not running (last: %s, %d errors).\n", strings.ToLower(p.Status), deref(p.Errors))
	}
	line := func(kind string, ds []disk) {
		for _, d := range ds {
			if d.Status != "" && d.Status != "DISK_OK" && d.Status != "DISK_NP" {
				problems = append(problems, fmt.Sprintf("%s is %s", d.Name, d.Status))
			}
			if n, _ := d.NumErrors.Int64(); n > 0 {
				problems = append(problems, fmt.Sprintf("%s has %d read/write errors", d.Name, n))
			}
			if d.Temp != nil && *d.Temp >= 50 {
				problems = append(problems, fmt.Sprintf("%s is hot (%d°C)", d.Name, *d.Temp))
			}
			if sz, _ := d.FsSize.Float64(); sz > 0 {
				if fr, _ := d.FsFree.Float64(); (sz-fr)/sz >= 0.9 {
					problems = append(problems, fmt.Sprintf("%s is %s full", d.Name, pct(sz-fr, sz)))
				}
			}
			s := fmt.Sprintf("- %s %s: %s", kind, d.Name, d.Status)
			if d.Temp != nil && *d.Temp > 0 {
				s += fmt.Sprintf(", %d°C", *d.Temp)
			} else if d.IsSpinning != nil && !*d.IsSpinning {
				s += ", spun down"
			}
			if n, _ := d.NumErrors.Int64(); n > 0 {
				s += fmt.Sprintf(", %d ERRORS", n)
			}
			sz, _ := d.FsSize.Float64()
			fr, _ := d.FsFree.Float64()
			if sz > 0 {
				s += ", " + pct(sz-fr, sz) + " full"
			}
			b.WriteString(s + "\n")
		}
	}
	line("parity", ar.Parities)
	line("disk", ar.Disks)
	line("cache", ar.Caches)
	if ar.State != "STARTED" {
		problems = append([]string{"the array is " + strings.ToLower(ar.State)}, problems...)
	}
	head := "Problems: none.\n"
	if len(problems) > 0 {
		head = "Problems: " + strings.Join(problems, "; ") + ".\n"
	}
	return head + b.String(), nil
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

type aiContainer struct {
	ID                string
	Names             []string
	State             string
	Status            string
	IsUpdateAvailable *bool
}

func (c aiContainer) name() string {
	if len(c.Names) == 0 {
		return c.ID
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

func aiContainers(ctx context.Context, h *Hub) ([]aiContainer, error) {
	var res struct {
		Docker struct{ Containers []aiContainer }
	}
	if err := h.unraidGQL(ctx, `query { docker { containers { id names state status isUpdateAvailable } } }`, nil, &res); err != nil {
		return nil, err
	}
	cs := res.Docker.Containers
	sort.Slice(cs, func(i, j int) bool { return strings.ToLower(cs[i].name()) < strings.ToLower(cs[j].name()) })
	return cs, nil
}

func aiListContainers(ctx context.Context, h *Hub) (string, error) {
	cs, err := aiContainers(ctx, h)
	if err != nil {
		return "", err
	}
	if len(cs) == 0 {
		return "No containers.", nil
	}
	var run, stop, paused, upd []string
	for _, c := range cs {
		switch strings.ToUpper(c.State) {
		case "RUNNING":
			run = append(run, c.name())
		case "PAUSED":
			paused = append(paused, c.name())
		default:
			stop = append(stop, c.name()+" ("+c.Status+")")
		}
		if c.IsUpdateAvailable != nil && *c.IsUpdateAvailable {
			upd = append(upd, c.name())
		}
	}
	list := func(l []string) string {
		if len(l) == 0 {
			return "none"
		}
		return strings.Join(l, ", ")
	}
	out := fmt.Sprintf("Stopped (%d): %s\nRunning (%d): %s\n", len(stop), list(stop), len(run), list(run))
	if len(paused) > 0 {
		out += fmt.Sprintf("Paused (%d): %s\n", len(paused), list(paused))
	}
	if len(upd) > 0 {
		out += fmt.Sprintf("Update waiting (%d): %s\n", len(upd), list(upd))
	}
	return out, nil
}

type aiVMDomain struct{ ID, Name, State string }

func aiVMs(ctx context.Context, h *Hub) ([]aiVMDomain, error) {
	var res struct {
		Vms struct{ Domains []aiVMDomain }
	}
	if err := h.unraidGQL(ctx, `query { vms { domains { id name state } } }`, nil, &res); err != nil {
		return nil, err
	}
	return res.Vms.Domains, nil
}

func aiListVMs(ctx context.Context, h *Hub) (string, error) {
	vs, err := aiVMs(ctx, h)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, v := range vs {
		st := strings.ToLower(v.State)
		if st == "shutoff" || st == "shutdown" {
			st = "off"
		}
		fmt.Fprintf(&b, "- %s: %s\n", v.Name, st)
	}
	if b.Len() == 0 {
		return "No virtual machines (or VMs are turned off in Unraid).", nil
	}
	return b.String(), nil
}

func aiActivity(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	act, err := h.sampler.Sample()
	if err != nil {
		return "", err
	}
	kinds := map[string]string{"mover": "Mover", "array": "Parity / array work", "smb": "File transfer (SMB) from", "nfs": "File transfer (NFS) from",
		"shares": "Share access", "container": "Container", "vm": "VM", "kernel": "System", "other": "Program"}
	var b strings.Builder
	if t := h.transfers.Now(); t != nil {
		fmt.Fprintf(&b, "- Large file transfer %s\n", t.line())
	}
	for i, g := range act.Groups {
		if i == 6 {
			break
		}
		k := kinds[g.Kind]
		if k == "" {
			k = g.Kind
		}
		fmt.Fprintf(&b, "- %s %s: CPU %.0f%%, reading %s/s, writing %s/s, memory %s\n", k, cmpStr(g.Ref, g.Name),
			g.CPU, sizeText(int64(g.Read)), sizeText(int64(g.Write)), sizeText(int64(g.Mem)))
	}
	if b.Len() == 0 {
		b.WriteString("The server is quiet.\n")
	}
	if g := h.guard.State(); g != nil && g.Active {
		fmt.Fprintf(&b, "RANSOMWARE ALERT ACTIVE: %s writing %s/s.\n", strings.Join(g.Clients, ", "), sizeText(int64(g.Write)))
	}
	return b.String(), nil
}

func cmpStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func aiReadLogs(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	q := LogQuery{Min: a.str("level"), Text: a.str("search"), Limit: 40}
	if q.Min == "" {
		q.Min = "info"
	}
	if s := a.str("source"); s != "" && s != "all" {
		q.Srcs = []string{strings.ToLower(s)}
	}
	es := L.Find(q)
	if len(es) == 0 {
		return "No matching log lines.", nil
	}
	var b strings.Builder
	for _, e := range es {
		fmt.Fprintf(&b, "%s %s [%s] %s\n", e.T.Format("Jan 2 15:04:05"), strings.ToUpper(e.Lvl), e.Src, aiClip(e.Msg, 300))
	}
	return b.String(), nil
}

func aiUnraidLog(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	files, _, err := h.unraidLogFiles(ctx)
	if err != nil {
		return "", err
	}
	want := strings.TrimPrefix(cmpStr(a.str("file"), "syslog"), "/var/log/")
	path := ""
	for _, f := range files {
		if f.Name == want || f.Path == want || strings.TrimPrefix(f.Path, "/var/log/") == want {
			path = f.Path
		}
	}
	if path == "" {
		names := []string{}
		for _, f := range files {
			names = append(names, f.Name)
		}
		return "", fmt.Errorf("no log %q; Unraid's logs are: %s", want, strings.Join(names, ", "))
	}
	lines, err := h.unraidLogTail(ctx, path, 3000)
	if err != nil {
		return "", err
	}
	words := strings.Fields(strings.ToLower(a.str("search")))
	out := []string{}
	for i := len(lines) - 1; i >= 0 && len(out) < 40; i-- {
		l := strings.ToLower(lines[i])
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(l, w) }) {
			out = append(out, aiClip(lines[i], 300))
		}
	}
	if len(out) == 0 {
		return "No matching lines in " + want + ".", nil
	}
	slices.Reverse(out)
	return strings.Join(out, "\n"), nil
}

func aiClip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// ---- Unraid actions ----

func pick[T any](items []T, name func(T) string, want, kind string) (T, error) {
	var zero T
	w := strings.ToLower(strings.TrimSpace(want))
	var hits []T
	for _, it := range items {
		if strings.ToLower(name(it)) == w {
			return it, nil
		}
		if w != "" && strings.Contains(strings.ToLower(name(it)), w) {
			hits = append(hits, it)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	all := []string{}
	for _, it := range items {
		all = append(all, name(it))
	}
	if len(hits) > 1 {
		names := []string{}
		for _, it := range hits {
			names = append(names, name(it))
		}
		return zero, fmt.Errorf("%q matches more than one %s: %s. Ask which one", want, kind, strings.Join(names, ", "))
	}
	return zero, fmt.Errorf("no %s named %q. They are: %s", kind, want, strings.Join(all, ", "))
}

var containerVerbs = map[string]string{"start": "Start", "stop": "Stop", "restart": "Restart", "pause": "Pause", "unpause": "Unpause"}

func aiPrepContainer(ctx context.Context, h *Hub, a aiArgs) (string, string, error) {
	act := strings.ToLower(a.str("action"))
	if containerVerbs[act] == "" {
		return "", "", errors.New("action must be start, stop, restart, pause or unpause")
	}
	cs, err := aiContainers(ctx, h)
	if err != nil {
		return "", "", err
	}
	c, err := pick(cs, aiContainer.name, a.str("name"), "container")
	if err != nil {
		return "", "", err
	}
	a["action"], a["_id"], a["name"] = act, c.ID, c.name()
	if h.panic.isSelf(PanicContainer{ID: c.ID, Name: c.name()}) {
		return "", "", errors.New("the hub cannot stop or restart its own container; do it in Unraid's Docker page")
	}
	return containerVerbs[act] + " the Docker container " + c.name(), "", nil
}

func aiRunContainer(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	act := a.str("action")
	var res map[string]any
	q := fmt.Sprintf(`mutation($id: PrefixedID!) { docker { %s(id: $id) { state status } } }`, act)
	if err := h.unraidGQL(ctx, q, map[string]any{"id": a.str("_id")}, &res); err != nil {
		return "", err
	}
	return fmt.Sprintf("Done: %s %s.", act, a.str("name")), nil
}

var vmVerbs = map[string]struct{ mut, words string }{
	"start": {"start", "Start"}, "stop": {"stop", "Shut down"}, "pause": {"pause", "Pause"}, "resume": {"resume", "Resume"},
	"reboot": {"reboot", "Reboot"}, "force_stop": {"forceStop", "Force off (like pulling the plug)"},
}

func aiPrepVM(ctx context.Context, h *Hub, a aiArgs) (string, string, error) {
	act := strings.ToLower(strings.ReplaceAll(a.str("action"), "-", "_"))
	v, ok := vmVerbs[act]
	if !ok {
		return "", "", errors.New("action must be start, stop, pause, resume, reboot or force_stop")
	}
	vs, err := aiVMs(ctx, h)
	if err != nil {
		return "", "", err
	}
	vm, err := pick(vs, func(d aiVMDomain) string { return d.Name }, a.str("name"), "virtual machine")
	if err != nil {
		return "", "", err
	}
	a["action"], a["_id"], a["name"] = act, vm.ID, vm.Name
	up := ""
	if act == "force_stop" {
		up = "code"
	}
	return v.words + " the virtual machine " + vm.Name, up, nil
}

func aiRunVM(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	v := vmVerbs[a.str("action")]
	var res map[string]any
	q := fmt.Sprintf(`mutation($id: PrefixedID!) { vm { %s(id: $id) } }`, v.mut)
	if err := h.unraidGQL(ctx, q, map[string]any{"id": a.str("_id")}, &res); err != nil {
		return "", err
	}
	return fmt.Sprintf("Done: %s %s.", a.str("action"), a.str("name")), nil
}

func aiPrepParity(ctx context.Context, h *Hub, a aiArgs) (string, string, error) {
	switch act := strings.ToLower(a.str("action")); act {
	case "start":
		a["action"] = act
		if a.boolean("correct") {
			return "Start a parity check that writes corrections", "", nil
		}
		return "Start a parity check (read only, no corrections)", "", nil
	case "pause", "resume", "cancel":
		a["action"] = act
		return map[string]string{"pause": "Pause", "resume": "Resume", "cancel": "Cancel"}[act] + " the parity check", "", nil
	}
	return "", "", errors.New("action must be start, pause, resume or cancel")
}

func aiRunParity(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	var res map[string]any
	var err error
	if act := a.str("action"); act == "start" {
		err = h.unraidGQL(ctx, `mutation($c: Boolean!) { parityCheck { start(correct: $c) } }`, map[string]any{"c": a.boolean("correct")}, &res)
	} else {
		err = h.unraidGQL(ctx, `mutation { parityCheck { `+act+` } }`, nil, &res)
	}
	if err != nil {
		return "", err
	}
	return "Done: parity check " + a.str("action") + ".", nil
}

func aiPrepArray(ctx context.Context, h *Hub, a aiArgs) (string, string, error) {
	switch act := strings.ToLower(a.str("action")); act {
	case "start":
		a["action"] = act
		return "Start the Unraid array", "", nil
	case "stop":
		a["action"] = act
		return "Stop the Unraid array (every share, container and VM on it stops, the hub included if its data is on the array)", "", nil
	}
	return "", "", errors.New("action must be start or stop")
}

func aiRunArray(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute) // stopping the array waits for everything on it
	defer cancel()
	var res struct {
		Array struct{ SetState struct{ State string } }
	}
	err := h.unraidGQL(ctx, `mutation($s: ArrayStateInputState!) { array { setState(input: {desiredState: $s}) { state } } }`,
		map[string]any{"s": strings.ToUpper(a.str("action"))}, &res)
	if err != nil {
		return "", err
	}
	return "Done. The array is now " + strings.ToLower(res.Array.SetState.State) + ".", nil
}

// ---- Home Assistant (its own API, with a long-lived token made in Home Assistant) ----

func haConfig() (string, string) {
	return strings.TrimRight(env("HA_URL", ""), "/"), env("HA_TOKEN", "")
}

func haDo(ctx context.Context, method, path string, body any, out any) error {
	base, tok := haConfig()
	if base == "" || tok == "" {
		return errors.New("set HA_URL and HA_TOKEN in the container settings to use Home Assistant")
	}
	var rd *strings.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	} else {
		rd = strings.NewReader("")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	res, err := localHTTP.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach Home Assistant at %s", base)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("Home Assistant answered HTTP %d", res.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(res.Body).Decode(out)
	}
	return nil
}

type haState struct {
	EntityID   string         `json:"entity_id"`
	State      string         `json:"state"`
	Attributes map[string]any `json:"attributes"`
}

func (s haState) name() string {
	if n, ok := s.Attributes["friendly_name"].(string); ok && n != "" {
		return n
	}
	return s.EntityID
}

func aiHAStates(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	var all []haState
	if err := haDo(ctx, http.MethodGet, "/api/states", nil, &all); err != nil {
		return "", err
	}
	dom := strings.ToLower(a.str("domain"))
	words := strings.Fields(strings.ToLower(a.str("search")))
	var b strings.Builder
	n := 0
	for _, s := range all {
		if dom != "" && !strings.HasPrefix(s.EntityID, dom+".") {
			continue
		}
		hay := strings.ToLower(s.EntityID + " " + s.name())
		if slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(hay, w) }) {
			continue
		}
		if n++; n > 40 {
			b.WriteString("(more; narrow the search)\n")
			break
		}
		line := fmt.Sprintf("- %s (%s): %s", s.EntityID, s.name(), s.State)
		if u, ok := s.Attributes["unit_of_measurement"].(string); ok {
			line += " " + u
		}
		b.WriteString(line + "\n")
	}
	if n == 0 {
		return "No matching Home Assistant devices.", nil
	}
	return b.String(), nil
}

var reHAName = regexp.MustCompile(`^[a-z_]+$`)

func aiPrepHA(ctx context.Context, h *Hub, a aiArgs) (string, string, error) {
	dom, svc, ok := strings.Cut(strings.ToLower(a.str("action")), ".")
	if !ok || !reHAName.MatchString(dom) || !reHAName.MatchString(svc) {
		return "", "", errors.New("action must look like light.turn_on")
	}
	ent := strings.ToLower(a.str("entity_id"))
	var st haState
	if err := haDo(ctx, http.MethodGet, "/api/states/"+ent, nil, &st); err != nil {
		return "", "", fmt.Errorf("no Home Assistant device %q (look it up with ha_states)", ent)
	}
	a["action"], a["entity_id"] = dom+"."+svc, ent
	label := fmt.Sprintf("Home Assistant: %s on %s (%s)", strings.ReplaceAll(svc, "_", " "), st.name(), ent)
	if d, ok := a["data"].(map[string]any); ok && len(d) > 0 {
		b, _ := json.Marshal(d)
		label += " with " + string(b)
	}
	up := ""
	if ed, _, _ := strings.Cut(ent, "."); slices.Contains([]string{"lock", "alarm_control_panel"}, dom) || slices.Contains([]string{"lock", "alarm_control_panel"}, ed) {
		up = "code" // unlocking doors and disarming alarms always needs your code
	}
	return label, up, nil
}

func aiRunHA(ctx context.Context, h *Hub, a aiArgs) (string, error) {
	dom, svc, _ := strings.Cut(a.str("action"), ".")
	body := map[string]any{}
	if d, ok := a["data"].(map[string]any); ok {
		for k, v := range d {
			body[k] = v
		}
	}
	body["entity_id"] = a.str("entity_id")
	if err := haDo(ctx, http.MethodPost, "/api/services/"+dom+"/"+svc, body, nil); err != nil {
		return "", err
	}
	time.Sleep(700 * time.Millisecond)
	var st haState
	if haDo(ctx, http.MethodGet, "/api/states/"+a.str("entity_id"), nil, &st) == nil {
		return fmt.Sprintf("Done. %s is now %s.", st.name(), st.State), nil
	}
	return "Done.", nil
}

func haOn() bool { u, t := haConfig(); return u != "" && t != "" }

// aiNames lists the container or VM names for the model, so it uses the exact name. They are
// cached for a few minutes: they are part of the prompt, which the engine keeps cached while it
// stays the same.
func (h *Hub) aiNames(kind string) string {
	aiNameCache.mu.Lock()
	defer aiNameCache.mu.Unlock()
	if c, ok := aiNameCache.m[kind]; ok && time.Since(c.at) < 5*time.Minute {
		return c.s
	}
	if h.guard == nil || h.guard.url == "" || h.guard.key == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var names []string
	switch kind {
	case "containers":
		cs, err := aiContainers(ctx, h)
		if err != nil {
			return ""
		}
		for _, c := range cs {
			names = append(names, c.name())
		}
	case "vms":
		vs, err := aiVMs(ctx, h)
		if err != nil {
			return ""
		}
		for _, v := range vs {
			names = append(names, v.Name)
		}
	}
	s := ""
	if len(names) > 0 {
		s = " The " + kind + " are: " + strings.Join(names, ", ") + "."
		if kind == "vms" {
			s = " The virtual machines are: " + strings.Join(names, ", ") + "."
		}
	}
	if aiNameCache.m == nil {
		aiNameCache.m = map[string]aiNameEntry{}
	}
	aiNameCache.m[kind] = aiNameEntry{s, time.Now()}
	return s
}

type aiNameEntry struct {
	s  string
	at time.Time
}

var aiNameCache struct {
	mu sync.Mutex
	m  map[string]aiNameEntry
}
