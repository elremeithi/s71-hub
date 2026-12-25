package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Syncking server: lookup and relay for your own Syncking devices, so they find and reach each
// other when they can't connect directly (mobile data, or a hub on Docker's bridge network). It
// is Syncking's own server in its private mode, run next to Syncking: one port, and only for
// devices that know its key, which is part of its address (apps/syncking/internal/relay).
//
// It is off until it's switched on under Settings → Services. The hub's Syncking then uses it by
// itself, and hands the address to linked devices and in the QR codes that link new ones.

const (
	syncServer     = "syncserver"
	syncServerPort = "38401" // unless SYNCSERVER_PORT says otherwise
	syncServerMbps = 50
	maxSyncAddrs   = 3
)

type SyncServerState struct {
	On        bool     `json:"on,omitempty"`
	Key       string   `json:"key,omitempty"`
	Addresses []string `json:"addresses,omitempty"` // host:port, as devices reach it
	Mbps      *int     `json:"mbps,omitempty"`      // speed limit for everything relayed; 0 = none
	NoOldApps bool     `json:"noOldApps,omitempty"` // refuse apps that send the key unencrypted
}

func (s SyncServerState) mbps() int {
	if s.Mbps == nil {
		return syncServerMbps
	}
	return *s.Mbps
}

func (s SyncServerState) full(addr string) string { return "http://" + addr + "/key-" + s.Key }

func syncServerListenPort() string { return env("SYNCSERVER_PORT", syncServerPort) }

func syncServerDef(ad func(string) string) *AppDef {
	port := syncServerListenPort()
	return &AppDef{
		ID: syncServer, Name: "Syncking server", Desc: "Helps your Syncking devices find and reach each other away from home. Only devices with its address get in.",
		Port: 47807, OptIn: true, NoPage: true,
		Cmd:      []string{ad("syncking/syncking-server"), "private", "-listen", ":" + port, "-status", "127.0.0.1:47807"},
		External: []string{"Port " + port},
	}
}

// SyncServer keeps the running server and the hub's Syncking in line with the settings.
type SyncServer struct {
	h *Hub

	mu      sync.Mutex // one change at a time
	applied string     // what the hub's Syncking was last started with

	warnMu sync.Mutex
	warns  map[string]syncWarn
}

type syncWarn struct {
	text  string
	until time.Time
}

func newSyncServer(h *Hub) *SyncServer {
	s := &SyncServer{h: h, warns: map[string]syncWarn{}}
	st := h.store.Get().SyncServer
	if st.Key != "" {
		L.Secrets(st.Key)
	}
	if p := h.apps.Get(syncServer); st.On && !p.def.Locked {
		p.def.on.Store(true)
		p.state = "stopped"
	}
	s.applied = fmt.Sprint(s.env("syncking"))
	return s
}

// env is what the server and the hub's Syncking get on top of their own settings.
func (s *SyncServer) env(id string) map[string]string {
	st := s.h.store.Get().SyncServer
	switch id {
	case syncServer:
		return map[string]string{"SYNCKING_SERVER_KEY": st.Key, "SYNCKING_SERVER_MBPS": strconv.Itoa(st.mbps()),
			"SYNCKING_SERVER_OLD_APPS": map[bool]string{true: "0", false: "1"}[st.NoOldApps]}
	case "syncking":
		if !s.h.apps.Get(syncServer).def.On() || len(st.Addresses) == 0 {
			return nil
		}
		full := []string{}
		for _, a := range st.Addresses {
			full = append(full, st.full(a))
		}
		// The hub's Syncking uses the server inside the container: its address may not work from here.
		return map[string]string{"SYNCKING_SERVER": strings.Join(full, ","), "SYNCKING_SERVER_LOCAL": "127.0.0.1:" + syncServerListenPort()}
	}
	return nil
}

// appEnv is what each app gets on top of its own settings when it starts.
func (h *Hub) appEnv(id string) map[string]string {
	out := h.importedEnv(id)
	if h.syncServer != nil {
		for k, v := range h.syncServer.env(id) {
			out[k] = v
		}
	}
	if id == vaultApp && h.vault != nil {
		return h.vault.env()
	}
	return out
}

// Switch turns the server on or off. The first time, it makes the key.
func (s *SyncServer) Switch(on bool) error {
	return s.h.store.Update(func(st *State) error {
		st.SyncServer.On = on
		if on && st.SyncServer.Key == "" {
			st.SyncServer.Key = newSyncKey()
		}
		if on && len(st.SyncServer.Addresses) == 0 {
			for _, a := range strings.Split(env("SYNCKING_ADDRESS", ""), ",") {
				if v, err := syncAddress(a, true); err == nil && len(st.SyncServer.Addresses) < maxSyncAddrs {
					st.SyncServer.Addresses = append(st.SyncServer.Addresses, v)
				}
			}
		}
		return nil
	})
}

// Apply starts, restarts or stops the server as the settings say, and restarts the hub's
// Syncking when what it's told about the server changed.
func (s *SyncServer) Apply() {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.h.store.Get().SyncServer
	L.Secrets(st.Key)
	apps := s.h.apps
	on := st.On && !apps.Get(syncServer).def.Locked
	apps.Stop(syncServer)
	apps.SetOn(syncServer, on)
	apps.Start(syncServer)
	if now := fmt.Sprint(s.env("syncking")); now != s.applied {
		s.applied = now
		if apps.Get("syncking").def.On() {
			apps.Stop("syncking")
			apps.Start("syncking")
		}
	}
}

func newSyncKey() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return strings.ToLower(base32.StdEncoding.EncodeToString(b))
}

var reHostName = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?)*\.?$`)

// syncAddress reads an address as typed ("sync.example.com", "192.168.1.10:40000", a pasted
// http:// address) and returns host:port. ownPort drops a port given with it.
func syncAddress(in string, ownPort bool) (string, error) {
	s := strings.ToLower(strings.TrimSpace(in))
	if _, rest, ok := strings.Cut(s, "://"); ok {
		s = rest
	}
	s, _, _ = strings.Cut(s, "/")
	host, port := s, syncServerListenPort()
	if h, p, err := net.SplitHostPort(s); err == nil {
		host = h
		if !ownPort {
			port = p
		}
	}
	host = strings.Trim(host, "[]")
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%q is not a port number (1-65535)", port)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.IsLoopback() || ip.IsUnspecified() || ip.Zone() != "" {
			return "", fmt.Errorf("%s only works on the server itself: enter the address your devices use", host)
		}
	} else if !reHostName.MatchString(host) || len(host) > 200 || host == "localhost" {
		return "", fmt.Errorf("%q isn't an address: enter a name like sync.example.com or an IP address like 192.168.1.10", strings.TrimSpace(in))
	}
	return net.JoinHostPort(strings.TrimSuffix(host, "."), port), nil
}

// suggest lists addresses that probably work, to pick from: where Syncking is reached, the
// address the hub was opened at if it's one on the local network, and the phones' tunnel's name,
// which also points straight at home.
func (s *SyncServer) suggest(r *http.Request, have []string) []string {
	out := []string{}
	add := func(a string) {
		if v, err := syncAddress(a, true); err == nil && !slices.Contains(have, v) && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	for _, a := range strings.Split(env("SYNCKING_ADDRESS", ""), ",") {
		add(a)
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil && isLocalAddr(ip) {
		add(r.Host)
	}
	if e := s.h.store.Get().WG.Endpoint; e != "" {
		add(e)
	}
	return out
}

// warn says what is wrong with a name, as far as DNS shows it. Remembered for ten minutes.
func (s *SyncServer) warn(ctx context.Context, addr string) string {
	host, _, _ := net.SplitHostPort(addr)
	if _, err := netip.ParseAddr(host); err == nil {
		return ""
	}
	s.warnMu.Lock()
	w, ok := s.warns[host]
	s.warnMu.Unlock()
	if ok && time.Now().Before(w.until) {
		return w.text
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	w = syncWarn{text: syncNameWarning(ips, err), until: time.Now().Add(10 * time.Minute)}
	s.warnMu.Lock()
	s.warns[host] = w
	s.warnMu.Unlock()
	return w.text
}

func syncNameWarning(ips []netip.Addr, err error) string {
	var de *net.DNSError
	switch {
	case errors.As(err, &de) && de.IsNotFound:
		return "This name isn't in DNS yet."
	case err != nil:
		return ""
	case slices.ContainsFunc(ips, func(ip netip.Addr) bool { return inPrefixes(ip.Unmap(), cloudflareRanges) }):
		return "This name goes through Cloudflare's proxy, which doesn't carry this. Set its DNS record to DNS only (grey cloud), or use another name."
	}
	return ""
}

// ---------- what the page shows ----------

type syncDevice struct {
	Name   string    `json:"name"`
	Hub    bool      `json:"hub"` // the hub's own Syncking
	Online bool      `json:"online"`
	Old    bool      `json:"old"`
	IP     string    `json:"ip"`
	Via    string    `json:"via"`
	Seen   time.Time `json:"seen"`
}

type syncAddr struct {
	Address string    `json:"address"`
	Full    string    `json:"full"`
	Warning string    `json:"warning,omitempty"`
	Used    time.Time `json:"used,omitzero"` // last time a device came through it
}

func (s *SyncServer) view(r *http.Request) map[string]any {
	st := s.h.store.Get().SyncServer
	p := s.h.apps.Get(syncServer)
	p.mu.Lock()
	state, since, restarts := p.state, p.since, p.restarts
	p.mu.Unlock()
	out := map[string]any{"on": p.def.On(), "locked": p.def.Locked, "state": state, "since": since, "restarts": restarts,
		"port": syncServerListenPort(), "suggest": s.suggest(r, st.Addresses), "mbps": st.mbps(), "oldApps": !st.NoOldApps,
		"syncking": s.h.apps.Get("syncking").def.On(), "maxAddresses": maxSyncAddrs}

	var live struct {
		Started     time.Time `json:"started"`
		Relaying    int       `json:"relaying"`
		Relayed     int64     `json:"relayed"`
		Bytes       int64     `json:"bytes"`
		Refused     int64     `json:"refused"`
		LastRefused time.Time `json:"lastRefused"`
		Devices     []struct {
			Device, IP, Via string
			Online, Old     bool
			Seen            time.Time
		} `json:"devices"`
	}
	used := map[string]time.Time{}
	if p.def.On() && state == "running" {
		if err := s.get(r.Context(), p.def.Port, "/", &live); err != nil {
			out["error"] = "The server is running but doesn't say how it's doing: " + err.Error()
		} else {
			names, self := s.names(r.Context())
			devs := []syncDevice{}
			for _, d := range live.Devices {
				devs = append(devs, syncDevice{Name: cmp.Or(names[d.Device], "Device "+d.Device[:min(8, len(d.Device))]), Hub: d.Device == self,
					Online: d.Online, Old: d.Old, IP: d.IP, Via: d.Via, Seen: d.Seen})
				if d.Device != self && d.Seen.After(used[d.Via]) {
					used[d.Via] = d.Seen
				}
			}
			slices.SortFunc(devs, func(a, b syncDevice) int {
				if a.Online != b.Online {
					return map[bool]int{true: -1, false: 1}[a.Online]
				}
				return strings.Compare(a.Name, b.Name)
			})
			out["live"] = map[string]any{"started": live.Started, "relaying": live.Relaying, "relayed": live.Relayed, "bytes": live.Bytes,
				"refused": live.Refused, "lastRefused": live.LastRefused, "devices": devs}
		}
	}
	addrs := []syncAddr{}
	for _, a := range st.Addresses {
		addrs = append(addrs, syncAddr{Address: a, Full: st.full(a), Warning: s.warn(r.Context(), a), Used: used[a]})
	}
	out["addresses"] = addrs
	return out
}

// names are the devices the hub's Syncking knows, and its own device ID.
func (s *SyncServer) names(ctx context.Context) (names map[string]string, self string) {
	names = map[string]string{}
	p := s.h.apps.Get("syncking")
	if !p.def.On() {
		return names, ""
	}
	type dev struct{ Device, Name string }
	var peers []dev
	var id struct{ Devices []dev }
	var me struct{ Device, DeviceName string }
	_ = s.get(ctx, p.def.Port, "/api/peers", &peers)
	_ = s.get(ctx, p.def.Port, "/api/identity", &id)
	_ = s.get(ctx, p.def.Port, "/api/status", &me)
	for _, d := range append(append(peers, id.Devices...), dev{me.Device, me.DeviceName}) {
		if d.Name != "" {
			names[d.Device] = d.Name
		}
	}
	return names, me.Device
}

func (s *SyncServer) get(ctx context.Context, port int, path string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(port)+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-S71-Hub", s.h.cfg.Secret)
	resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// ---------- routes ----------

func (s *SyncServer) routes(mux *http.ServeMux) {
	// The address lets any device in, so only the signed-in browser sees or changes it: a lost
	// app token doesn't give it away.
	api := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return s.h.api(func(w http.ResponseWriter, r *http.Request, ss *Session) {
			if ss.App {
				jsonErr(w, http.StatusForbidden, errAppSyncServer)
				return
			}
			fn(w, r, ss)
		})
	}
	mux.HandleFunc("GET /api/syncserver", api(func(w http.ResponseWriter, r *http.Request, _ *Session) { writeJSON(w, 200, s.view(r)) }))
	mux.HandleFunc("PUT /api/syncserver", api(func(w http.ResponseWriter, r *http.Request, ss *Session) {
		var in struct {
			Addresses *[]string `json:"addresses"`
			Mbps      *int      `json:"mbps"`
			OldApps   *bool     `json:"oldApps"`
		}
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		err := s.h.store.Update(func(st *State) error {
			now := st.SyncServer
			if in.Addresses != nil {
				now.Addresses = nil
				for _, a := range *in.Addresses {
					if strings.TrimSpace(a) == "" {
						continue
					}
					v, err := syncAddress(a, false)
					if err != nil {
						return err
					}
					if !slices.Contains(now.Addresses, v) {
						now.Addresses = append(now.Addresses, v)
					}
				}
				if len(now.Addresses) > maxSyncAddrs {
					return fmt.Errorf("%d addresses at most", maxSyncAddrs)
				}
			}
			if in.Mbps != nil {
				if *in.Mbps < 0 || *in.Mbps > 100000 {
					return errors.New("the speed limit is a number of Mbit/s, or 0 for none")
				}
				now.Mbps = in.Mbps
			}
			if in.OldApps != nil {
				now.NoOldApps = !*in.OldApps
			}
			st.SyncServer = now
			return nil
		})
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		L.Infof(syncServer, "%s changed the Syncking server's settings", who(ss))
		s.Apply()
		writeJSON(w, 200, s.view(r))
	}))
	mux.HandleFunc("POST /api/syncserver/key", api(func(w http.ResponseWriter, r *http.Request, ss *Session) {
		if err := s.h.store.Update(func(st *State) error { st.SyncServer.Key = newSyncKey(); return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof(syncServer, "%s made a new address (key) for the Syncking server", who(ss))
		s.Apply()
		writeJSON(w, 200, s.view(r))
	}))
}

var errAppSyncServer = errors.New("the Syncking server is set up on the hub's web page, not from an app")
