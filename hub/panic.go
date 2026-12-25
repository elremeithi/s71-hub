package main

// Panic button: lock the server down at once when something looks wrong (ransomware, a break-in,
// a stolen password), and keep a report of what was going on for later.
//
// Pressing it:
//   - locks the hub: everyone is signed out, open connections are cut, the apps stop, and every
//     page answers "Server locked". Only a computer on the home network sees the unlock page;
//   - tells Unraid, so the email and Discord notifications go out;
//   - adds a block-everything rule at Cloudflare (with the firewall's API token), so nothing
//     from the internet gets through to the domain;
//   - calls the router's lock address, when one is set (PANIC_ROUTER_LOCK_URL);
//   - has Unraid's firewall cut the internet off, with the S71 Panic plugin (panicplugin.go);
//   - stops every container (nginx and tunnels included) and VM, and turns off their autostart,
//     so a server restart doesn't bring them back;
//   - when chosen, stops the array: file sharing ends and no disk can be changed. The hub stops
//     with it; once the array is started at home, the hub comes back still locked.
//
// "For 10 minutes" undoes all of it by itself. "Until I unlock it" waits for the owner, at home,
// with the hub password and the authenticator code.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const panicRuleName = "S71 Hub panic"

type PanicStep struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	State string `json:"state"` // ok | failed | skipped
	Info  string `json:"info,omitempty"`
	At    int64  `json:"at"`
}

type PanicContainer struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Running   bool   `json:"running"`
	AutoStart bool   `json:"autoStart"`
}

type PanicVM struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type PanicOptions struct {
	Mode       string `json:"mode"` // 10m | hold
	Internet   bool   `json:"internet"`
	Containers bool   `json:"containers"`
	Array      bool   `json:"array"`
	Router     bool   `json:"router"`
	Shares     bool   `json:"shares"` // turn SMB and NFS off, through the RaidPilot helper
}

type PanicState struct {
	Active  bool         `json:"active"`
	Opts    PanicOptions `json:"opts"`
	Since   int64        `json:"since"`           // ms
	Until   int64        `json:"until,omitempty"` // ms; 0: until unlocked
	By      string       `json:"by"`
	Steps   []PanicStep  `json:"steps"`
	Report  string       `json:"report,omitempty"` // file name in /config/hub/panic
	Summary []string     `json:"summary,omitempty"`

	Containers []PanicContainer `json:"containers,omitempty"` // as they were before
	VMs        []PanicVM        `json:"vms,omitempty"`        // the ones that were running
	Zones      []string         `json:"zones,omitempty"`      // Cloudflare zone ids with the rule
	SharesWere []string         `json:"sharesWere,omitempty"` // smb, nfs: which were on (to turn on again)
	SharesLock []string         `json:"sharesLock,omitempty"` // which the panic button locked (not already off)
	Firewall   bool             `json:"firewall,omitempty"`   // the S71 Panic plugin was asked to lock

	Ended    int64  `json:"ended,omitempty"`
	EndedHow string `json:"endedHow,omitempty"`
}

type Panic struct {
	h      *Hub
	dir    string
	locked atomic.Bool
	mu     sync.Mutex // one lock or unlock at a time
	timer  *time.Timer

	lockURL, unlockURL string
	zones              string // PANIC_CLOUDFLARE_ZONES: "" (the hub's zone), "all", or names
	selfID             string // this container's Docker id, so the hub never stops itself
	hc                 *http.Client
	plugin             *PanicPlugin                                // nil without the S71 Panic plugin
	after              func(d time.Duration, f func()) *time.Timer // for tests

	connMu sync.Mutex
	conns  map[net.Conn]struct{}
}

func newPanic(h *Hub, dir string) *Panic {
	p := &Panic{h: h, dir: dir, lockURL: env("PANIC_ROUTER_LOCK_URL", ""), unlockURL: env("PANIC_ROUTER_UNLOCK_URL", ""),
		zones: env("PANIC_CLOUDFLARE_ZONES", ""), selfID: selfContainerID(), hc: &http.Client{Timeout: 20 * time.Second},
		after: time.AfterFunc, conns: map[net.Conn]struct{}{}, plugin: newPanicPlugin(h)}
	p.locked.Store(h.store.Get().Panic.Active)
	return p
}

func (p *Panic) Locked() bool { return p.locked.Load() }

var reDockerID = regexp.MustCompile(`/containers/([0-9a-f]{64})/`)

// selfContainerID finds this container's id in its mounts (Docker mounts its hostname file from
// /var/lib/docker/containers/<id>/).
func selfContainerID() string {
	if b, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		if m := reDockerID.FindSubmatch(b); m != nil {
			return string(m[1])
		}
	}
	h, _ := os.Hostname()
	return h
}

func (p *Panic) isSelf(c PanicContainer) bool {
	if p != nil && len(p.selfID) >= 12 && strings.Contains(strings.ToLower(c.ID), strings.ToLower(p.selfID[:12])) {
		return true
	}
	n := strings.ToLower(strings.ReplaceAll(c.Name, "_", "-"))
	return n == "s71-hub" || n == "s71hub" || n == "s71 hub"
}

// ConnState keeps the open connections, so a lock cuts them all (live pages, clipboard streams).
func (p *Panic) ConnState(c net.Conn, s http.ConnState) {
	p.connMu.Lock()
	defer p.connMu.Unlock()
	switch s {
	case http.StateNew, http.StateHijacked:
		p.conns[c] = struct{}{}
	case http.StateClosed:
		delete(p.conns, c)
	}
}

func (p *Panic) cutConnections() int {
	p.connMu.Lock()
	defer p.connMu.Unlock()
	n := 0
	for c := range p.conns {
		_ = c.Close()
		delete(p.conns, c)
		n++
	}
	return n
}

// ---------- Unraid ----------

type ucContainer struct {
	ID        string   `json:"id"`
	Names     []string `json:"names"`
	State     string   `json:"state"`
	AutoStart *bool    `json:"autoStart"`
}

func (c ucContainer) name() string {
	if len(c.Names) == 0 {
		return c.ID
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

func (h *Hub) unraidContainers(ctx context.Context) ([]ucContainer, error) {
	var res struct {
		Docker struct{ Containers []ucContainer }
	}
	err := h.unraidGQL(ctx, `query { docker { containers { id names state autoStart } } }`, nil, &res)
	if err != nil && len(res.Docker.Containers) == 0 {
		res.Docker.Containers = nil
		err = h.unraidGQL(ctx, `query { docker { containers { id names state } } }`, nil, &res)
	}
	if err != nil && len(res.Docker.Containers) == 0 {
		return nil, err
	}
	return res.Docker.Containers, nil
}

// setAutostart changes some containers' autostart. Unraid takes the whole list at once, so every
// container is sent, the others as they are now.
func (h *Hub) setAutostart(ctx context.Context, change map[string]bool) error {
	cs, err := h.unraidContainers(ctx)
	if err != nil {
		return err
	}
	var entries []map[string]any
	for _, c := range cs {
		on := c.AutoStart != nil && *c.AutoStart
		if v, ok := change[c.ID]; ok {
			on = v
		} else if c.AutoStart == nil {
			return errors.New("this Unraid version doesn't say which containers start with the server")
		}
		entries = append(entries, map[string]any{"id": c.ID, "autoStart": on})
	}
	var out map[string]any
	return h.unraidGQL(ctx, `mutation($e: [DockerAutostartEntryInput!]!) { docker { updateAutostartConfiguration(entries: $e) } }`,
		map[string]any{"e": entries}, &out)
}

func (h *Hub) unraidVMs(ctx context.Context) ([]aiVMDomain, error) {
	var res struct {
		Vms struct{ Domains []aiVMDomain }
	}
	if err := h.unraidGQL(ctx, `query { vms { domains { id name state } } }`, nil, &res); err != nil {
		return nil, err
	}
	return res.Vms.Domains, nil
}

// ---------- locking ----------

func (p *Panic) step(st *PanicState, key, name, state, info string) {
	st.Steps = append(st.Steps, PanicStep{Key: key, Name: name, State: state, Info: info, At: time.Now().UnixMilli()})
	lvl := L.Infof
	if state == "failed" {
		lvl = L.Errorf
	}
	if info != "" {
		lvl("panic", "%s: %s (%s)", name, state, info)
	} else {
		lvl("panic", "%s: %s", name, state)
	}
	cp := *st
	_ = p.h.store.Update(func(s *State) error { s.Panic = cp; return nil })
	p.writeHostCopy(cp)
}

// ---------- unlocking from the server itself (s71-unlock) ----------

// writeHostCopy keeps what the lock changed next to the helper's files, so s71-unlock can undo it
// from the Unraid terminal when the hub can't (Docker down, for example).
func (p *Panic) writeHostCopy(st PanicState) {
	st.Steps, st.Summary, st.Report = nil, nil, ""
	if err := os.MkdirAll(p.h.hostDir(), 0o755); err != nil {
		return
	}
	if err := writeFileAtomic(filepath.Join(p.h.hostDir(), "panic.json"), mustJSON(st), 0o644); err != nil {
		L.Warnf("panic", "can't keep the lock details for s71-unlock: %v", err)
	}
}

// hostUnlocked reports whether s71-unlock was run since the lock began, and clears its note.
func (p *Panic) hostUnlocked() bool {
	f := filepath.Join(p.h.hostDir(), "unlocked.json")
	b, err := os.ReadFile(f)
	if err != nil {
		return false
	}
	_ = os.Remove(f)
	var m struct{ At int64 }
	if json.Unmarshal(b, &m) != nil {
		return false
	}
	return p.locked.Load() && m.At >= p.h.store.Get().Panic.Since/1000 // whole seconds
}

// watchHost finishes an unlock done with s71-unlock: at start, and every few seconds while locked.
func (p *Panic) watchHost(ctx context.Context) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		if p.hostUnlocked() {
			// s71-unlock did the rest; this puts autostart back too, in case Docker was down then
			if err := p.Unlock(false, "from the server's terminal (s71-unlock)"); err != nil {
				L.Errorf("panic", "finishing the unlock from s71-unlock: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Lock locks the server down. The slow steps run in the background; the hub is locked at once.
func (p *Panic) Lock(r *http.Request, o PanicOptions, by string) error {
	p.mu.Lock()
	if p.locked.Load() {
		p.mu.Unlock()
		return errors.New("already locked")
	}
	if o.Mode != "10m" {
		o.Mode = "hold"
	}
	if o.Mode == "10m" {
		o.Array = false // the hub stops with the array, so nothing would bring it back by itself
	}
	now := time.Now()
	st := PanicState{Active: true, Opts: o, Since: now.UnixMilli(), By: by}
	if o.Mode == "10m" {
		st.Until = now.Add(10 * time.Minute).UnixMilli()
	}
	report := p.snapshot(r, st) // before anyone is signed out
	st.Report, st.Summary = report.file, report.summary
	if err := p.h.store.Update(func(s *State) error { s.Panic = st; return nil }); err != nil {
		p.mu.Unlock()
		return err
	}
	p.locked.Store(true)
	L.Warnf("panic", "SERVER LOCKED by %s (%s)", by, map[string]string{"10m": "for 10 minutes", "hold": "until unlocked at home"}[o.Mode])
	go func() {
		defer p.mu.Unlock()
		p.runLock(&st)
	}()
	return nil
}

func (p *Panic) runLock(st *PanicState) {
	h := p.h
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// 1. the hub itself
	n := len(h.auth.endAll(func(string) bool { return true })) // everybody's, not only the owner's
	time.Sleep(300 * time.Millisecond)                         // the answer to the button gets out first
	cut := p.cutConnections()
	if h.dialdeck != nil {
		h.dialdeck.StopWorker()
	}
	if h.phones != nil {
		h.phones.Stop()
	}
	if h.dns != nil {
		h.dns.Stop()
	}
	if h.ai != nil {
		h.ai.eng.Stop()
	}
	if h.drop != nil {
		h.drop.Apply() // closed while the lock is on
	}
	h.apps.StopAll()
	for _, o := range h.people.each() { // they start again when they're opened, which the lock doesn't let happen
		o.apps.haltAll()
	}
	p.step(st, "hub", "Lock the hub", "ok", fmt.Sprintf("%d sign-ins ended, %d connections cut, apps stopped", n, cut))

	// 2. tell the owner
	until := "until it's unlocked at home"
	if st.Until > 0 {
		until = "until " + time.UnixMilli(st.Until).Format("15:04")
	}
	msg := fmt.Sprintf("The panic button was pressed by %s at %s. The server is locked %s.", st.By, time.UnixMilli(st.Since).Format("15:04"), until)
	if len(st.Summary) > 0 {
		msg += " What was going on: " + strings.Join(st.Summary, "; ") + "."
	}
	if err := h.guard.sendFn("Server locked (panic button)", msg); err != nil {
		p.step(st, "notify", "Tell Unraid (email, Discord)", "failed", err.Error())
	} else {
		p.step(st, "notify", "Tell Unraid (email, Discord)", "ok", "")
	}

	// 3. the internet
	if st.Opts.Internet && (p.plugin == nil || h.firewall.cfToken != "") {
		zones, info, err := p.cloudflare(ctx, true, nil)
		st.Zones = zones
		switch {
		case err != nil:
			p.step(st, "internet", "Cut the internet off at Cloudflare", "failed", err.Error())
		default:
			p.step(st, "internet", "Cut the internet off at Cloudflare", "ok", info)
		}
	}
	if st.Opts.Router {
		if err := p.callRouter(ctx, p.lockURL, "lock"); err != nil {
			p.step(st, "router", "Cut the server off at the router", "failed", err.Error())
		} else {
			p.step(st, "router", "Cut the server off at the router", "ok", "")
		}
	}
	if st.Opts.Internet && p.plugin != nil { // after Cloudflare and the router, which it would cut off
		st.Firewall = true // even if it fails: it may have locked and the answer got lost
		if info, err := p.plugin.lock(ctx, st); err != nil {
			p.step(st, "firewall", "Cut the internet off with Unraid's firewall", "failed", err.Error())
		} else {
			p.step(st, "firewall", "Cut the internet off with Unraid's firewall", "ok", info)
		}
	}

	// 4. file sharing: off at once, so no computer can change another file
	if st.Opts.Shares {
		hs, alive := h.helper()
		lockedBefore := func(k string) bool { _, err := os.Stat(filepath.Join(h.hostDir(), k+".locked")); return err == nil }
		for k, on := range map[string]bool{"smb": hs.SMB || !alive, "nfs": hs.NFS} {
			if !lockedBefore(k) {
				st.SharesLock = append(st.SharesLock, k)
				if on {
					st.SharesWere = append(st.SharesWere, k)
				}
			}
		}
		err := h.hostRequest("smb-off")
		if err == nil {
			err = h.hostRequest("nfs-off")
		}
		switch {
		case err != nil:
			p.step(st, "shares", "Lock up file sharing (SMB, NFS)", "failed", err.Error())
		case !alive:
			p.step(st, "shares", "Lock up file sharing (SMB, NFS)", "failed", "the RaidPilot helper isn't running on the server, so SMB stays on (set it up on the Server page)")
		default:
			p.step(st, "shares", "Lock up file sharing (SMB, NFS)", "ok", "off within seconds, and kept off until you unlock")
		}
	}

	// 5. containers and VMs
	if st.Opts.Containers {
		p.stopContainers(ctx, st)
		p.stopVMs(ctx, st)
	}

	// 6. the array, last: the hub stops with it
	if st.Opts.Array {
		p.step(st, "array", "Stop the array", "ok", "stopping now; the hub stops with it")
		if err := h.guard.StopArray(); err != nil {
			p.step(st, "array", "Stop the array", "failed", err.Error())
		}
	}

	if st.Until > 0 {
		p.schedule(st.Until)
	}
}

func (p *Panic) stopContainers(ctx context.Context, st *PanicState) {
	cs, err := p.h.unraidContainers(ctx)
	if err != nil {
		p.step(st, "containers", "Stop every container", "failed", err.Error())
		return
	}
	off := map[string]bool{}
	var list []PanicContainer
	for _, c := range cs {
		pc := PanicContainer{ID: c.ID, Name: c.name(), Running: strings.EqualFold(c.State, "running") || strings.EqualFold(c.State, "paused"),
			AutoStart: c.AutoStart != nil && *c.AutoStart}
		list = append(list, pc)
		if !p.isSelf(pc) {
			off[c.ID] = false
		}
	}
	st.Containers = list
	auto := "autostart off"
	if err := p.h.setAutostart(ctx, off); err != nil {
		auto = "autostart could not be turned off: " + err.Error()
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var stopped, failed []string
	sem := make(chan struct{}, 4)
	for _, c := range list {
		if !c.Running || p.isSelf(c) {
			continue
		}
		wg.Add(1)
		go func(c PanicContainer) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var out map[string]any
			err := p.h.unraidGQL(ctx, `mutation($id: PrefixedID!) { docker { stop(id: $id) { state } } }`, map[string]any{"id": c.ID}, &out)
			mu.Lock()
			if err != nil {
				failed = append(failed, c.Name)
			} else {
				stopped = append(stopped, c.Name)
			}
			mu.Unlock()
		}(c)
	}
	wg.Wait()
	sort.Strings(stopped)
	info := fmt.Sprintf("%d stopped, %s", len(stopped), auto)
	if len(failed) > 0 {
		sort.Strings(failed)
		p.step(st, "containers", "Stop every container", "failed", info+"; could not stop "+strings.Join(failed, ", "))
		return
	}
	p.step(st, "containers", "Stop every container", "ok", info)
}

func (p *Panic) stopVMs(ctx context.Context, st *PanicState) {
	vms, err := p.h.unraidVMs(ctx)
	if err != nil {
		p.step(st, "vms", "Stop every VM", "failed", err.Error())
		return
	}
	var failed []string
	for _, v := range vms {
		if !strings.EqualFold(v.State, "running") && !strings.EqualFold(v.State, "paused") {
			continue
		}
		st.VMs = append(st.VMs, PanicVM{ID: v.ID, Name: v.Name})
		var out map[string]any
		// a clean shut-down first, so the VM's disks are left whole; pulled off if it refuses
		if err := p.h.unraidGQL(ctx, `mutation($id: PrefixedID!) { vm { stop(id: $id) } }`, map[string]any{"id": v.ID}, &out); err != nil {
			if err := p.h.unraidGQL(ctx, `mutation($id: PrefixedID!) { vm { forceStop(id: $id) } }`, map[string]any{"id": v.ID}, &out); err != nil {
				failed = append(failed, v.Name)
			}
		}
	}
	if len(failed) > 0 {
		p.step(st, "vms", "Stop every VM", "failed", "could not stop "+strings.Join(failed, ", "))
		return
	}
	p.step(st, "vms", "Stop every VM", "ok", fmt.Sprintf("%d shutting down", len(st.VMs)))
}

func (p *Panic) schedule(until int64) {
	d := time.Until(time.UnixMilli(until))
	if d < 0 {
		d = 0
	}
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = p.after(d, func() {
		if err := p.Unlock(true, "after 10 minutes, by itself"); err != nil {
			L.Errorf("panic", "unlocking by itself: %v", err)
		}
	})
}

// Resume runs at start: a 10-minute lock that ran out while the hub was down ends now.
func (p *Panic) Resume() {
	st := p.h.store.Get().Panic
	if !st.Active {
		return
	}
	L.Warnf("panic", "the server is still locked (since %s)", time.UnixMilli(st.Since).Format("Jan 2 15:04"))
	if st.Until > 0 {
		p.schedule(st.Until)
	}
}

// ---------- unlocking ----------

func (p *Panic) Unlock(restore bool, how string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.locked.Load() {
		return nil
	}
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	h := p.h
	st := h.store.Get().Panic
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	var problems []string
	if st.Firewall || p.plugin != nil && st.Opts.Internet { // first: the hub can't reach Cloudflare before it
		if err := p.plugin.unlock(ctx, how); err != nil {
			problems = append(problems, "Unraid's firewall: "+err.Error())
		}
	}
	if len(st.Zones) > 0 {
		if _, _, err := p.cloudflare(ctx, false, st.Zones); err != nil {
			problems = append(problems, "Cloudflare: "+err.Error())
		}
	}
	if st.Opts.Router && p.unlockURL != "" {
		if err := p.callRouter(ctx, p.unlockURL, "unlock"); err != nil {
			problems = append(problems, "router: "+err.Error())
		}
	}
	if len(st.Containers) > 0 {
		auto := map[string]bool{}
		for _, c := range st.Containers {
			if !p.isSelf(c) {
				auto[c.ID] = c.AutoStart
			}
		}
		if err := h.setAutostart(ctx, auto); err != nil {
			problems = append(problems, "autostart: "+err.Error())
		}
		if restore {
			for _, c := range st.Containers {
				if !c.Running || p.isSelf(c) {
					continue
				}
				var out map[string]any
				if err := h.unraidGQL(ctx, `mutation($id: PrefixedID!) { docker { start(id: $id) { state } } }`, map[string]any{"id": c.ID}, &out); err != nil {
					problems = append(problems, "start "+c.Name+": "+err.Error())
				}
			}
		}
	}
	if st.Opts.Shares {
		// the lock always goes; sharing comes back on only if it was on and that was asked for
		for _, k := range st.SharesLock {
			if restore && slices.Contains(st.SharesWere, k) {
				if err := h.hostRequest(k + "-on"); err != nil {
					problems = append(problems, k+": "+err.Error())
				}
			} else if err := os.Remove(filepath.Join(h.hostDir(), k+".locked")); err != nil && !errors.Is(err, os.ErrNotExist) {
				problems = append(problems, k+": "+err.Error())
			}
		}
	}
	if restore {
		for _, v := range st.VMs {
			var out map[string]any
			if err := h.unraidGQL(ctx, `mutation($id: PrefixedID!) { vm { start(id: $id) } }`, map[string]any{"id": v.ID}, &out); err != nil {
				problems = append(problems, "start "+v.Name+": "+err.Error())
			}
		}
	}
	st.Active, st.Ended, st.EndedHow = false, time.Now().UnixMilli(), how
	if len(problems) > 0 {
		st.EndedHow += "; not done: " + strings.Join(problems, "; ")
	}
	if err := h.store.Update(func(s *State) error { s.Panic = st; return nil }); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(h.hostDir(), "panic.json"))
	p.locked.Store(false)
	h.apps.StartAll()
	if h.dialdeck != nil {
		h.dialdeck.StartWorker()
	}
	if h.phones != nil {
		go h.phones.Apply()
	}
	if h.dns != nil {
		go h.dns.Apply()
	}
	if h.ai != nil {
		go h.ai.eng.Apply()
	}
	if h.drop != nil {
		h.drop.Apply()
	}
	L.Warnf("panic", "server unlocked %s", st.EndedHow)
	_ = h.guard.sendFn("Server unlocked", "The panic lock ended "+st.EndedHow+".")
	return nil
}

// ---------- Cloudflare ----------

// cloudflare adds (on) or removes the block-everything rule in each zone.
func (p *Panic) cloudflare(ctx context.Context, on bool, zones []string) ([]string, string, error) {
	f := p.h.firewall
	if f.cfToken == "" {
		return nil, "", errors.New("no Cloudflare API token (CLOUDFLARE_API_TOKEN in the container settings)")
	}
	type zone struct{ id, name string }
	var zs []zone
	switch {
	case !on:
		for _, id := range zones {
			zs = append(zs, zone{id, id})
		}
	case strings.EqualFold(p.zones, "all"):
		var list []struct{ ID, Name string }
		if err := f.cfDo(ctx, "GET", "/zones?per_page=50", nil, &list); err != nil {
			return nil, "", err
		}
		for _, z := range list {
			zs = append(zs, zone{z.ID, z.Name})
		}
	case p.zones != "":
		for _, n := range strings.FieldsFunc(p.zones, func(r rune) bool { return r == ',' || r == ' ' }) {
			var list []struct{ ID, Name string }
			if err := f.cfDo(ctx, "GET", "/zones?name="+n, nil, &list); err != nil {
				return nil, "", err
			}
			if len(list) == 0 {
				return nil, "", fmt.Errorf("no zone %s on this Cloudflare account", n)
			}
			zs = append(zs, zone{list[0].ID, list[0].Name})
		}
	default:
		id, name, err := f.hubZone(ctx)
		if err != nil {
			return nil, "", err
		}
		zs = append(zs, zone{id, name})
	}
	var done, names, problems []string
	for _, z := range zs {
		if err := p.zoneRule(ctx, z.id, on); err != nil {
			problems = append(problems, z.name+": "+err.Error())
			if !on {
				done = append(done, z.id) // try again next time
			}
			continue
		}
		if on {
			done = append(done, z.id)
		}
		names = append(names, z.name)
	}
	if len(problems) > 0 {
		return done, "", errors.New(strings.Join(problems, "; "))
	}
	return done, "every visitor is blocked at " + strings.Join(names, ", "), nil
}

func (p *Panic) zoneRule(ctx context.Context, zoneID string, on bool) error {
	f := p.h.firewall
	var rs struct {
		ID    string
		Rules []struct{ ID, Description string }
	}
	err := f.cfDo(ctx, "GET", "/zones/"+zoneID+"/rulesets/phases/http_request_firewall_custom/entrypoint", nil, &rs)
	if err != nil && !errors.Is(err, errNotFound) {
		return err
	}
	mine := ""
	for _, r := range rs.Rules {
		if strings.HasPrefix(r.Description, panicRuleName) {
			mine = r.ID
		}
	}
	rule := map[string]any{"description": panicRuleName + " (managed by RaidPilot; unlock the server in the hub to remove it)",
		"expression": panicExpression(p.h.relay.Host()), "action": "block", "enabled": true}
	switch {
	case !on && mine == "":
		return nil
	case !on:
		return f.cfDo(ctx, "DELETE", "/zones/"+zoneID+"/rulesets/"+rs.ID+"/rules/"+mine, nil, nil)
	case mine != "":
		return f.cfDo(ctx, "PATCH", "/zones/"+zoneID+"/rulesets/"+rs.ID+"/rules/"+mine, rule, nil)
	case rs.ID == "":
		return f.cfDo(ctx, "POST", "/zones/"+zoneID+"/rulesets", map[string]any{
			"name": "default", "kind": "zone", "phase": "http_request_firewall_custom", "rules": []any{rule}}, nil)
	default:
		rule["position"] = map[string]any{"index": 1} // first, so no earlier rule lets anyone through
		return f.cfDo(ctx, "POST", "/zones/"+zoneID+"/rulesets/"+rs.ID+"/rules", rule, nil)
	}
}

func (p *Panic) callRouter(ctx context.Context, u, event string) error {
	if u == "" {
		return errors.New("no router address set (PANIC_ROUTER_LOCK_URL)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(mustJSON(map[string]string{"event": event, "from": "S71 Hub"})))
	if err != nil {
		return errors.New("the router address is not a valid URL")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := p.hc.Do(req)
	if err != nil {
		return errors.New("the router did not answer")
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("the router answered HTTP %d", res.StatusCode)
	}
	return nil
}

// ---------- the report ----------

type panicReport struct {
	file    string
	summary []string
}

func rate(b float64) string { return sizeText(int64(b)) + "/s" }

// snapshot keeps what was going on when the button was pressed: activity, the ransomware alert,
// sign-ins, visitors and the logs.
func (p *Panic) snapshot(r *http.Request, st PanicState) panicReport {
	h := p.h
	rep := map[string]any{"at": time.UnixMilli(st.Since).Format(time.RFC3339), "by": st.By, "options": st.Opts}
	var sum []string
	if g := h.guard.State(); g != nil {
		rep["ransomwareAlert"] = g
		who := "an unknown computer"
		if len(g.Clients) > 0 {
			who = strings.Join(g.Clients, ", ")
		}
		sum = append(sum, fmt.Sprintf("ransomware alert: %s reading %s and writing %s", who, rate(g.Read), rate(g.Write)))
	}
	if h.sampler != nil {
		if a, err := h.sampler.Sample(); err == nil {
			rep["activity"] = a
			for i, g := range a.Groups {
				if i >= 4 || g.Read+g.Write < 1<<20 {
					break
				}
				what := g.Kind
				if g.Ref != "" {
					what += " " + g.Ref
				}
				sum = append(sum, fmt.Sprintf("%s (%s) reading %s, writing %s", what, g.Name, rate(g.Read), rate(g.Write)))
			}
		}
	}
	var signins []Session
	for _, s := range h.auth.List() {
		if time.Since(s.Seen) < 24*time.Hour {
			signins = append(signins, s)
		}
	}
	rep["signins"] = signins
	if len(signins) > 0 {
		var w []string
		for i, s := range signins {
			if i == 3 {
				break
			}
			w = append(w, s.Device+" from "+s.IP+" at "+s.Seen.Format("15:04"))
		}
		sum = append(sum, "signed in: "+strings.Join(w, ", "))
	}
	if h.firewall != nil {
		v, blocked := h.firewall.recent(100)
		rep["visitors"], rep["blockedCountries"] = v, blocked
	}
	rep["logs"] = L.Find(LogQuery{Min: "info", Limit: 500})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if cs, err := h.unraidContainers(ctx); err == nil {
		rep["containers"] = cs
	}
	if vs, err := h.unraidVMs(ctx); err == nil {
		rep["vms"] = vs
	}
	name := "panic-" + time.UnixMilli(st.Since).Format("20060102-150405") + ".json"
	if err := os.MkdirAll(p.dir, 0o700); err == nil {
		b, _ := json.MarshalIndent(rep, "", " ")
		if err := writeFileAtomic(filepath.Join(p.dir, name), b, 0o600); err != nil {
			name = ""
		}
	}
	return panicReport{file: name, summary: sum}
}

// ---------- who may see what while locked ----------

// homeAddr: an address on the home network. VPN and carrier-grade NAT addresses are not: the
// unlock is only for someone who is really at home.
var homePrefixes = mustPrefixes([]string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "fc00::/7", "fe80::/10", "::1/128"})

func homeAddr(a netip.Addr) bool { return a.IsValid() && inPrefixes(a.Unmap(), homePrefixes) }

func (p *Panic) atHome(r *http.Request) bool {
	ip, viaCF := realClient(r, cloudflareRanges)
	return !viaCF && homeAddr(ip)
}

const lockedOutside = `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Locked</title>
<style>body{margin:0;min-height:100vh;display:grid;place-items:center;background:#202020;color:#fff;font:15px 'Segoe UI',system-ui,sans-serif;text-align:center;padding:20px;box-sizing:border-box}p{color:#bbb}</style></head>
<body><div><h1>Server locked</h1><p>This server was locked by its owner.</p></div></body></html>`

// Wrap answers every request while the server is locked.
func (p *Panic) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.remote(w, r) { // the phone's unlock, from anywhere
			return
		}
		if !p.locked.Load() || r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-S71-Locked", "1") // the phone app knows to offer the unlock
		if strings.HasPrefix(r.URL.Path, gateNginx) {
			// nginx takes any 200 as "let them in", so it must not get the locked page
			jsonErr(w, http.StatusServiceUnavailable, errors.New("the server is locked"))
			return
		}
		if !p.atHome(r) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, lockedOutside)
			return
		}
		switch {
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/assets/"):
			next.ServeHTTP(w, r)
		case r.Method == "GET" && r.URL.Path == "/api/panic":
			writeJSON(w, 200, p.view(true))
		case r.Method == "POST" && r.URL.Path == "/api/panic/unlock":
			p.apiUnlock(w, r)
		case r.Method == "GET":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			b, _ := webFS.ReadFile("web/locked.html")
			_, _ = w.Write(bytes.ReplaceAll(b, []byte("{{user}}"), []byte(html.EscapeString(p.h.cfg.User))))
		default:
			jsonErr(w, http.StatusLocked, errors.New("the server is locked"))
		}
	})
}

func (p *Panic) apiUnlock(w http.ResponseWriter, r *http.Request) {
	var in struct {
		User, Password, Code string
		Restore              bool
	}
	if readJSON(r, &in) != nil || r.Header.Get("X-S71") == "" {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	if err := p.h.auth.CheckCredentials(r, in.User, in.Password, in.Code); err != nil {
		jsonErr(w, 401, err)
		return
	}
	how := "at home"
	if in.Restore {
		how += ", and what was running was started again"
	}
	if err := p.Unlock(in.Restore, how+" ("+clientIP(r)+")"); err != nil {
		jsonErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (p *Panic) view(home bool) map[string]any {
	st := p.h.store.Get().Panic
	out := map[string]any{"active": st.Active, "since": st.Since, "until": st.Until, "mode": st.Opts.Mode}
	if !home {
		return out
	}
	running, vms := 0, len(st.VMs)
	for _, c := range st.Containers {
		if c.Running && !p.isSelf(c) {
			running++
		}
	}
	out["by"], out["steps"], out["summary"], out["report"] = st.By, st.Steps, st.Summary, st.Report
	out["running"], out["vms"], out["ended"], out["endedHow"] = running, vms, st.Ended, st.EndedHow
	out["totp"] = p.h.auth.secondStep() != nil
	return out
}

// ---------- API (signed in, not locked) ----------

func (h *Hub) panicRoutes(mux *http.ServeMux) {
	p := h.panic
	mux.HandleFunc("GET /api/panic", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		v := p.view(true)
		v["cloudflare"] = h.firewall.cfToken != ""
		v["router"] = p.lockURL != ""
		v["plugin"] = p.plugin.view()
		_, v["helper"] = h.helper()
		v["unraid"] = h.guard.url != "" && h.guard.key != ""
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		if cs, err := h.unraidContainers(ctx); err == nil {
			n := 0
			for _, c := range cs {
				pc := PanicContainer{ID: c.ID, Name: c.name()}
				if strings.EqualFold(c.State, "running") && !p.isSelf(pc) {
					n++
				}
			}
			v["runningNow"] = n
		}
		if vs, err := h.unraidVMs(ctx); err == nil {
			n := 0
			for _, x := range vs {
				if strings.EqualFold(x.State, "running") {
					n++
				}
			}
			v["vmsNow"] = n
		}
		v["reports"] = p.reports()
		writeJSON(w, 200, v)
	}))
	mux.HandleFunc("POST /api/panic", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var o PanicOptions
		if readJSON(r, &o) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		by := s.Device + " (" + clientIP(r) + ")"
		if err := p.Lock(r, o, by); err != nil {
			jsonErr(w, 409, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("GET /api/panic/report/{name}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		name := r.PathValue("name")
		if !slices.Contains(p.reports(), name) {
			jsonErr(w, 404, errors.New("no such report"))
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		http.ServeFile(w, r, filepath.Join(p.dir, name))
	}))
}

var rePanicReport = regexp.MustCompile(`^panic-\d{8}-\d{6}\.json$`)

func (p *Panic) reports() []string {
	es, _ := os.ReadDir(p.dir)
	out := []string{}
	for _, e := range es {
		if rePanicReport.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
}

// panicExpression blocks everything but the phone's unlock, and the relay when it's on one of
// your domains (the hub's connection to it, and the phone's, would be blocked too).
func panicExpression(relayHost string) string {
	e := `not http.request.uri.path in {"` + unlockChallengePath + `" "` + unlockRemotePath + `"}`
	if relayHost != "" {
		e = `(` + e + `) and http.host ne "` + strings.ReplaceAll(relayHost, `"`, "") + `"`
	}
	return e
}
