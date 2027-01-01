package main

// Home network: what is on it, how good its line to the internet is, and what happens when the power
// goes. Four things on one page:
//
//	the line    every 30 seconds: does the internet answer, does the router, do names work. When it was
//	            away is written down, so there is something to show the provider.
//	its speed   measured now and then with Cloudflare's speed test, if you ask for it.
//	devices     as Pi-hole knows them, with names you give them, a notice when a new one turns up, and a
//	            button that wakes a sleeping computer.
//	the UPS     read from the machine it's plugged into (a Synology, for example) over the network: a
//	            notice when the power goes, and Unraid shut down in time.
//
//	/config/homenet/homenet.json   settings, devices, when the line and the power were away
//	/config/homenet/speeds.json    the measurements

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	homenetApp   = "homenet"
	hnMostAways  = 2000
	hnMostSpeeds = 20_000 // two years of one an hour
	hnMostHours  = 24 * 60
)

// hnSettings is what can be chosen on the page.
type hnSettings struct {
	Watch      bool `json:"watch"`      // look whether the internet answers
	WatchSay   bool `json:"watchSay"`   // a notice after it was away
	SpeedEvery int  `json:"speedEvery"` // hours; 0: only when asked
	SpeedMost  int  `json:"speedMost"`  // MB for one measurement
	PlanDown   int  `json:"planDown"`   // what is paid for, in Mbit/s; 0: not said
	PlanUp     int  `json:"planUp"`
	NewSay     bool `json:"newSay"` // a notice when a new device turns up

	UPS              string `json:"ups"`              // where its server is, as host:port; empty: none
	UPSName          string `json:"upsName"`          // what it's called there
	UPSReplaceNotice bool   `json:"upsReplaceNotice"` // optional battery replacement advisory, off by default
	// RaidPilot can shut Unraid down itself, for those who don't use Unraid's NUT plugin.
	Shut        bool `json:"shut"`
	ShutMinutes int  `json:"shutMinutes"` // after so long on battery; 0: only when it runs low
	ShutCharge  int  `json:"shutCharge"`  // or when so many % are left; 0: only when it says so itself
}

func hnDefaults() hnSettings {
	return hnSettings{Watch: true, WatchSay: true, SpeedMost: 300, NewSay: true, ShutMinutes: 3, ShutCharge: 30}
}

func (s *hnSettings) check() error {
	if !slices.Contains([]int{0, 1, 3, 6, 12, 24}, s.SpeedEvery) {
		return errors.New("measure every 1, 3, 6, 12 or 24 hours, or not by itself")
	}
	for _, x := range []struct {
		v         *int
		low, high int
	}{{&s.SpeedMost, 25, 2000}, {&s.PlanDown, 0, 100_000}, {&s.PlanUp, 0, 100_000}, {&s.ShutMinutes, 0, 120}, {&s.ShutCharge, 0, 95}} {
		*x.v = min(max(*x.v, x.low), x.high)
	}
	if s.UPS != "" {
		at, err := upsAddr(s.UPS)
		if err != nil {
			return err
		}
		s.UPS = at
	}
	if s.UPSName = cmp.Or(strings.TrimSpace(s.UPSName), "ups"); !reUPSName.MatchString(s.UPSName) {
		return errors.New("that isn't the name of a UPS")
	}
	return nil
}

// hnAway is a time in which something was away: the internet, or the power.
type hnAway struct {
	From time.Time  `json:"from"`
	To   *time.Time `json:"to,omitempty"`   // nil: it still is
	What string     `json:"what,omitempty"` // the line: "line" (the router answered), "home" (it didn't), "" (not known), "names"
	Low  *int       `json:"low,omitempty"`  // the power: how low the battery went, in %
	Shut bool       `json:"shut,omitempty"` // Unraid was shut down for it
}

func (a hnAway) long() time.Duration {
	if a.To == nil {
		return time.Since(a.From)
	}
	return a.To.Sub(a.From)
}

// hnDevice is what RaidPilot itself knows about a device: the rest comes from Pi-hole each time.
type hnDevice struct {
	Name  string    `json:"name,omitempty"`
	Known bool      `json:"known,omitempty"`
	Wake  bool      `json:"wake,omitempty"` // has a button at the top
	Own   bool      `json:"own,omitempty"`  // typed in, not found
	IP    string    `json:"ip,omitempty"`
	First time.Time `json:"first"`
	Seen  time.Time `json:"seen"`
	// What the network said, so that a device that Pi-hole has forgotten still has a face.
	Host  string `json:"host,omitempty"`
	Maker string `json:"maker,omitempty"`
}

type hnHour struct {
	T    int64 `json:"t"`    // unix, the start of the hour
	Ms   int   `json:"ms"`   // the usual time an answer took
	All  int   `json:"all"`  // how often it looked
	Lost int   `json:"lost"` // how often nothing answered
}

type hnState struct {
	V        int                  `json:"v"`
	Settings hnSettings           `json:"settings"`
	Aways    []hnAway             `json:"aways,omitempty"`
	Cuts     []hnAway             `json:"cuts,omitempty"`
	Hours    []hnHour             `json:"hours,omitempty"`
	Devices  map[string]*hnDevice `json:"devices,omitempty"` // by MAC address, or ip-… for one that has none
	Began    bool                 `json:"began,omitempty"`   // the first list of devices is there: from now on one can be new
}

// HomeNet is the page and what works behind it.
type HomeNet struct {
	h      *Hub
	dir    string
	mu     sync.Mutex
	st     hnState
	broken error
	dirty  bool
	speeds []hnSpeed

	line  hnLine
	speed hnSpeeding
	devs  hnDevices
	ups   hnUPS

	kick map[string]chan struct{} // to look now, not when it's time
	say  func(level, subject, text string)
	now  func() time.Time
}

func newHomeNet(h *Hub) *HomeNet {
	n := &HomeNet{h: h, dir: filepath.Join(h.cfg.ConfigDir, homenetApp), kick: map[string]chan struct{}{}, now: time.Now}
	for _, k := range []string{"line", "devices", "ups", "speed"} {
		n.kick[k] = make(chan struct{}, 1)
	}
	n.line.dial = (&net.Dialer{Timeout: 4 * time.Second}).DialContext
	n.line.to = []string{"1.1.1.1:443", "9.9.9.9:443"}
	n.speed.at = "https://speed.cloudflare.com"
	n.ups.ask, n.ups.shut = upsAsk, func() error { return n.shutUnraid() }
	n.say = func(level, subject, text string) {
		if h.guard == nil {
			return
		}
		go func() { // without Unraid's keys, the phone app still shows it
			if err := h.guard.notifyAs(level, homenetApp, subject, text); err != nil && !errors.Is(err, errNoUnraid) {
				L.Warnf(homenetApp, "the notice “%s” didn't go out: %v", subject, err)
			}
		}()
	}
	n.reload()
	return n
}

func (n *HomeNet) Enabled() bool { return n != nil && n.h.main == nil && n.h.serviceOn(homenetApp) }

// reload reads it all again, after a restore too.
func (n *HomeNet) reload() {
	n.mu.Lock()
	defer n.mu.Unlock()
	st := hnState{Settings: hnDefaults()}
	b, err := os.ReadFile(filepath.Join(n.dir, "homenet.json"))
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	n.broken = nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		n.broken = fmt.Errorf("the settings of Home network can't be read (%v), so nothing is changed: restore them from a backup", err)
		st = hnState{Settings: hnDefaults()}
	}
	if st.Devices == nil {
		st.Devices = map[string]*hnDevice{}
	}
	for k, d := range st.Devices {
		if d == nil || hnKey(k) != k {
			delete(st.Devices, k)
		}
	}
	if err := st.Settings.check(); err != nil {
		st.Settings = hnDefaults()
	}
	n.st, n.dirty = st, false
	n.speeds = nil
	if b, err := os.ReadFile(filepath.Join(n.dir, "speeds.json")); err == nil {
		if json.Unmarshal(b, &n.speeds) != nil {
			n.speeds = nil
		}
	}
	n.line.reset()
	n.ups.reset()
}

// save writes the settings and what was noticed. Call it with n.mu held.
func (n *HomeNet) save() error {
	if n.broken != nil {
		return n.broken
	}
	n.st.V = 1
	n.st.Aways = lastOf(n.st.Aways, hnMostAways)
	n.st.Cuts = lastOf(n.st.Cuts, hnMostAways)
	n.st.Hours = lastOf(n.st.Hours, hnMostHours)
	b, err := json.Marshal(n.st)
	if err == nil {
		if err = os.MkdirAll(n.dir, 0o700); err == nil {
			err = writeFileAtomic(filepath.Join(n.dir, "homenet.json"), b, 0o600)
		}
	}
	if err != nil {
		L.Once("homenet-save", time.Hour, homenetApp, "error", "can't be saved: %v", err)
		return err
	}
	n.dirty = false
	return nil
}

func lastOf[T any](l []T, most int) []T { return l[max(0, len(l)-most):] }

func (n *HomeNet) settings() hnSettings {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.st.Settings
}

// Run watches for as long as RaidPilot runs. Each part has its own pace, and rests while the service is off.
func (n *HomeNet) Run(ctx context.Context) {
	loop := func(name string, fn func(context.Context) time.Duration) {
		for {
			wait := time.Minute
			if n.Enabled() {
				func() {
					defer func() {
						if e := recover(); e != nil {
							L.Errorf(homenetApp, "%s: %v", name, e)
						}
					}()
					wait = fn(ctx)
				}()
			}
			select {
			case <-time.After(wait):
			case <-n.kick[name]:
			case <-ctx.Done():
				return
			}
		}
	}
	go loop("line", n.lookLine)
	go loop("devices", n.lookDevices)
	go loop("ups", n.lookUPS)
	go loop("speed", n.lookSpeed)
	for {
		select {
		case <-time.After(10 * time.Minute):
		case <-ctx.Done():
		}
		n.mu.Lock()
		if n.dirty {
			_ = n.save()
		}
		n.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
	}
}

func (n *HomeNet) lookNow(part string) {
	select {
	case n.kick[part] <- struct{}{}:
	default:
	}
}

// ---------- the page ----------

// Snapshot collections under their owning locks. JSON lists must never be null.
func hnItems[T any](items []T) []T { return append([]T{}, items...) }

func (n *HomeNet) view() map[string]any {
	n.devs.mu.Lock()
	src, srcErr := hnItems(n.devs.from), n.devs.err
	n.devs.mu.Unlock()
	hs, helper := n.h.helper()
	n.mu.Lock()
	defer n.mu.Unlock()
	out := map[string]any{
		"settings": n.st.Settings, "line": n.line.view(), "aways": hnItems(lastOf(n.st.Aways, 300)), "hours": hnItems(n.st.Hours),
		"speeds": hnItems(lastOf(n.speeds, 2000)), "measuring": n.speed.view(), "nextSpeed": n.nextSpeed(),
		"devices": n.deviceList(), "devicesFrom": src, "devicesErr": srcErr,
		"ups": n.ups.view(), "cuts": hnItems(lastOf(n.st.Cuts, 300)),
		"helper": helper, "helperVersion": hs.Version, "helperNeeded": wakeHelperVersion,
		"notices": n.h.guard != nil && n.h.guard.url != "" && n.h.guard.key != "", "home": unraidAddr(),
	}
	if n.broken != nil {
		out["broken"] = n.broken.Error()
	}
	return out
}

// unraidAddr is Unraid's address at home, without the rest.
func unraidAddr() string {
	u, err := url.Parse(unraidHome())
	if err != nil {
		return ""
	}
	return hostOnly(u.Host)
}

func (n *HomeNet) routes(mux *http.ServeMux) {
	on := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return n.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !n.Enabled() {
				jsonErr(w, 409, errors.New("Home network is switched off under Settings, Services"))
				return
			}
			fn(w, r, s)
		})
	}
	mux.HandleFunc("GET /api/homenet", on(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		n.devs.mu.Lock()
		since := n.now().Sub(n.devs.at)
		old := since > 25*time.Second || n.devs.err != "" && since > 3*time.Second
		n.devs.mu.Unlock()
		if old { // while somebody looks at the page, it's fresher than otherwise
			n.lookNow("devices")
		}
		writeJSON(w, 200, n.view())
	}))

	mux.HandleFunc("PUT /api/homenet/settings", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		n.mu.Lock()
		next := n.st.Settings
		n.mu.Unlock()
		if readJSON(r, &next) != nil { // what isn't said stays as it was
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := next.check(); err != nil {
			jsonErr(w, 400, err)
			return
		}
		n.mu.Lock()
		was := n.st.Settings
		n.st.Settings = next
		err := n.save()
		if err != nil {
			n.st.Settings = was
		} else if was.UPS != next.UPS || was.UPSName != next.UPSName {
			n.ups.reset()
			if c := n.openCut(); c != nil { // nobody looks at that one any more
				now := n.now()
				c.To = &now
				_ = n.save()
			}
		}
		n.mu.Unlock()
		if err != nil {
			jsonErr(w, 500, err)
			return
		}
		if was.Shut != next.Shut {
			L.Warnf(homenetApp, "shutting Unraid down when the power is away: %s, by %s", map[bool]string{true: "on", false: "off"}[next.Shut], who(s))
		}
		n.lookNow("line")
		if next.UPS != "" && (was.UPS != next.UPS || was.UPSName != next.UPSName) {
			n.lookUPS(r.Context()) // so that the page shows it at once
		}
		writeJSON(w, 200, n.view())
	}))

	mux.HandleFunc("GET /api/homenet/speed", on(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		writeJSON(w, 200, map[string]any{"measuring": n.speed.view()})
	}))
	mux.HandleFunc("POST /api/homenet/speed", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if !n.speed.start(n, false) {
			jsonErr(w, 409, errors.New("it's being measured right now"))
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("POST /api/homenet/ups/find", on(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct{ At string }
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		at, err := upsAddr(in.At)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		got, err := n.ups.ask(r.Context(), at, "")
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		writeJSON(w, 200, map[string]any{"at": at, "names": hnItems(got.Names), "name": got.Name, "vars": got.Vars})
	}))

	mux.HandleFunc("POST /api/homenet/devices/known", on(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		n.mu.Lock()
		for _, d := range n.st.Devices {
			d.Known = true
		}
		err := n.save()
		n.mu.Unlock()
		if err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, n.view())
	}))

	mux.HandleFunc("PUT /api/homenet/devices/{id}", on(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		var in struct {
			Name        *string
			Known, Wake *bool
			IP          *string
			Add         bool
		}
		id := hnKey(r.PathValue("id"))
		if readJSON(r, &in) != nil || id == "" {
			jsonErr(w, 400, errors.New("a device's address looks like 3c:ec:ef:12:34:56"))
			return
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		d := n.st.Devices[id]
		if d == nil {
			if !in.Add || strings.HasPrefix(id, "ip-") {
				jsonErr(w, 404, errors.New("that device isn't in the list any more"))
				return
			}
			d = &hnDevice{Own: true, Known: true, Wake: true, First: n.now()}
		}
		was := *d
		if in.Name != nil {
			d.Name = plLine(*in.Name, 80)
		}
		if in.IP != nil {
			ip := net.ParseIP(strings.TrimSpace(*in.IP))
			if *in.IP != "" && (ip == nil || ip.To4() == nil) {
				*d = was
				jsonErr(w, 400, errors.New("that isn't an address such as 192.168.1.50"))
				return
			}
			d.IP = strings.TrimSpace(*in.IP)
		}
		if in.Known != nil {
			d.Known = *in.Known
		}
		if in.Wake != nil {
			d.Wake = *in.Wake
		}
		n.st.Devices[id] = d
		if err := n.save(); err != nil {
			*d = was
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("DELETE /api/homenet/devices/{id}", on(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		n.mu.Lock()
		delete(n.st.Devices, hnKey(r.PathValue("id")))
		err := n.save()
		n.mu.Unlock()
		if err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("POST /api/homenet/devices/{id}/wake", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		text, err := n.wake(hnKey(r.PathValue("id")), who(s))
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "text": text})
	}))
}

var reHexMAC = regexp.MustCompile(`^[0-9a-f]{12}$`)

// hnKey writes a hardware address in the one way it's kept: 3c:ec:ef:12:34:56. Devices behind another
// router have none; Pi-hole then says ip-192.168.1.5. Empty: neither.
func hnKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if ip, ok := strings.CutPrefix(s, "ip-"); ok {
		if p := net.ParseIP(ip); p != nil {
			return "ip-" + p.String()
		}
		return ""
	}
	s = strings.NewReplacer(":", "", "-", "", ".", "", " ", "").Replace(s)
	if !reHexMAC.MatchString(s) || s == "000000000000" || s == "ffffffffffff" {
		return ""
	}
	return s[:2] + ":" + s[2:4] + ":" + s[4:6] + ":" + s[6:8] + ":" + s[8:10] + ":" + s[10:]
}

// hnRandom says that a phone or computer made this address up, as iPhones, Android and Windows do for
// each network, so that nobody can follow them around.
func hnRandom(mac string) bool {
	return len(mac) == 17 && strings.ContainsRune("26ae", rune(mac[1]))
}
