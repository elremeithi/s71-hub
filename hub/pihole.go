package main

// Pi-hole: the hub manages the Pi-hole on S71 (its own container, version 6) through Pi-hole's
// API, signed in with an app password: blocking on and off, today's numbers, recent lookups with
// one-click allow or block, the allow and block lists, and blocklists. Phones reach it over the
// hub's WireGuard tunnel (wg.go).

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// PiholeState is how the hub reaches Pi-hole, in state.json.
type PiholeState struct {
	URL      string `json:"url,omitempty"`      // its web address, e.g. http://192.168.1.53
	Password string `json:"password,omitempty"` // an app password (Pi-hole: Settings, Web interface / API)
	DNS      string `json:"dns,omitempty"`      // where it answers lookups; empty: the web address's host, port 53
}

type Pihole struct {
	dynamic dynManager
	h       *Hub
	mu      sync.Mutex
	sid     string
	key     string // the settings the session belongs to
	client  *http.Client
}

func newPihole(h *Hub) *Pihole {
	return &Pihole{h: h, client: &http.Client{}} // each call has its own time limit
}

func (p *Pihole) Enabled() bool { return p.h.serviceOn("pihole") }

// piholeDNS is where phones' lookups go: host:port.
func (h *Hub) piholeDNS() string {
	st := h.store.Get().Pihole
	if st.DNS != "" {
		if _, _, err := net.SplitHostPort(st.DNS); err == nil {
			return st.DNS
		}
		return net.JoinHostPort(strings.Trim(st.DNS, "[]"), "53")
	}
	if u, err := url.Parse(st.URL); err == nil && u.Hostname() != "" {
		return net.JoinHostPort(u.Hostname(), "53")
	}
	return ""
}

var errPiholeNotSet = errors.New("Pi-hole isn't set up yet: give its address and an app password")

// call sends one request to Pi-hole's API, signing in first and again when the session ends.
func (p *Pihole) call(ctx context.Context, method, path string, body, out any) error {
	st := p.h.store.Get().Pihole
	if st.URL == "" {
		return errPiholeNotSet
	}
	base := strings.TrimRight(st.URL, "/")
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	for try := 0; try < 2; try++ {
		sid, err := p.session(ctx, base, st.Password)
		if err != nil {
			return err
		}
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, base+"/api"+path, rd)
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if sid != "" {
			req.Header.Set("X-FTL-SID", sid)
		}
		res, err := p.client.Do(req)
		if err != nil {
			return unreachable(err)
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized && try == 0 {
			p.mu.Lock()
			p.sid = ""
			p.mu.Unlock()
			continue
		}
		if res.StatusCode >= 300 {
			return piholeErr(res.StatusCode, b)
		}
		if out == nil || len(b) == 0 {
			return nil
		}
		if s, ok := out.(*string); ok {
			*s = string(b)
			return nil
		}
		return json.Unmarshal(b, out)
	}
	return errors.New("Pi-hole refused the app password")
}

// unreachable explains a failed connection. "No route to host" and timeouts from a Docker
// container to an address on the same LAN almost always mean Pi-hole sits on Unraid's br0
// (its own IP) and Unraid keeps containers from reaching such addresses.
func unreachable(err error) error {
	if errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
		return fmt.Errorf("can't reach Pi-hole (%v). If Pi-hole has its own IP on this server, turn on Unraid Settings, Docker, Host access to custom networks (stop Docker to change it)", err)
	}
	return fmt.Errorf("can't reach Pi-hole: %v", err)
}

func piholeErr(code int, b []byte) error {
	var e struct {
		Error struct{ Message, Hint string } `json:"error"`
	}
	if json.Unmarshal(b, &e) == nil && e.Error.Message != "" {
		if e.Error.Hint != "" {
			return fmt.Errorf("Pi-hole: %s (%s)", e.Error.Message, e.Error.Hint)
		}
		return fmt.Errorf("Pi-hole: %s", e.Error.Message)
	}
	return fmt.Errorf("Pi-hole answered %d", code)
}

func (p *Pihole) session(ctx context.Context, base, password string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := base + "\x00" + password
	if p.sid != "" && p.key == key {
		return p.sid, nil
	}
	b, _ := json.Marshal(map[string]string{"password": password})
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/api/auth", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := p.client.Do(req)
	if err != nil {
		return "", unreachable(err)
	}
	defer res.Body.Close()
	var out struct {
		Session struct {
			Valid bool   `json:"valid"`
			SID   string `json:"sid"`
			Msg   string `json:"message"`
		} `json:"session"`
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode == http.StatusNotFound {
		return "", errors.New("that address has no Pi-hole 6 API (Pi-hole 5 isn't supported: update it to 6)")
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("that address doesn't look like Pi-hole 6 (answered %d)", res.StatusCode)
	}
	if !out.Session.Valid {
		return "", errors.New("Pi-hole refused the app password")
	}
	p.sid, p.key = out.Session.SID, key
	return p.sid, nil
}

var blockedStatus = map[string]bool{"GRAVITY": true, "REGEX": true, "DENYLIST": true, "GRAVITY_CNAME": true, "REGEX_CNAME": true, "DENYLIST_CNAME": true,
	"EXTERNAL_BLOCKED_IP": true, "EXTERNAL_BLOCKED_NULL": true, "EXTERNAL_BLOCKED_NXRA": true, "EXTERNAL_BLOCKED_EDE15": true, "SPECIAL_DOMAIN": true}

var domainRe = regexp.MustCompile(`^(?i)[a-z0-9_*]([a-z0-9_*-]*[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?)*\.?$`)

// suggested blocklists, one click each on the page
// piholeSuggested are well-kept lists, grouped: general ones, the trackers built into devices and
// apps (the service keeps working), whole services (the service stops working), and services
// that let devices go around Pi-hole.
var piholeSuggested = []piholeList{
	{"basics", "HaGeZi Multi PRO", "Ads, tracking and telemetry everywhere, Google Analytics included. The best single list to start with.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/pro.txt"},
	{"basics", "HaGeZi Multi PRO++", "Everything in PRO, plus Google Tag Manager, Google ad clicks and DoubleClick: the rest of Google's tracking. Use it instead of PRO. A few sites and sponsored search results may not open.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/pro.plus.txt"},
	{"basics", "HaGeZi Threat Intelligence", "Malware, phishing, scams and crypto-jacking.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/tif.txt"},
	{"basics", "HaGeZi Pop-up ads", "Pop-up and pop-under networks on streaming and download sites.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/popupads.txt"},
	{"makers", "Apple", "Telemetry built into iPhone, iPad, Mac and Apple TV. Apple services keep working.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.apple.txt"},
	{"makers", "Google ads (DoubleClick)", "Google's ad servers. Search, Gmail, Maps and YouTube keep working.", "https://raw.githubusercontent.com/nickspaargaren/no-google/master/categories/doubleclickparsed"},
	{"makers", "Samsung", "Telemetry built into Galaxy phones, tablets and TVs.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.samsung.txt"},
	{"makers", "Xiaomi, Redmi and POCO", "Telemetry built into MIUI and HyperOS.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.xiaomi.txt"},
	{"makers", "Huawei and Honor", "Telemetry built into Huawei devices.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.huawei.txt"},
	{"makers", "OnePlus, OPPO and Realme", "Telemetry of ColorOS and OxygenOS, which report to OPPO's HeyTap.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.oppo-realme.txt"},
	{"makers", "Vivo", "Telemetry built into Vivo phones.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.vivo.txt"},
	{"makers", "TikTok tracking", "TikTok's fingerprinting and tracking. TikTok itself keeps working.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.tiktok.txt"},
	{"makers", "TikTok tracking, aggressive", "More of TikTok's tracking; can break parts of the app.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.tiktok.extended.txt"},
	{"makers", "Amazon", "Telemetry of Echo, Fire TV, Kindle and the Amazon apps.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.amazon.txt"},
	{"makers", "Microsoft", "Telemetry of Windows, Office and MSN.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.winoffice.txt"},
	{"makers", "LG TVs (webOS)", "Telemetry and ads built into LG TVs.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.lgwebos.txt"},
	{"makers", "Roku", "Telemetry and ads built into Roku players and TVs.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.roku.txt"},
	{"services", "Facebook, Instagram and Messenger", "All of Meta's social apps stop working, not only their tracking.", "https://blocklistproject.github.io/Lists/facebook.txt"},
	{"services", "WhatsApp", "WhatsApp stops working.", "https://blocklistproject.github.io/Lists/whatsapp.txt"},
	{"services", "TikTok", "TikTok stops working.", "https://blocklistproject.github.io/Lists/tiktok.txt"},
	{"services", "X (Twitter)", "X stops working.", "https://blocklistproject.github.io/Lists/twitter.txt"},
	{"services", "YouTube", "YouTube stops working, in the app and on the web.", "https://blocklistproject.github.io/Lists/youtube.txt"},
	{"services", "Snapchat, Facebook, Instagram, TikTok, X and other social networks", "Every major social network at once (not WhatsApp or Twitch).", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/social.txt"},
	{"services", "Fortnite", "Fortnite stops working.", "https://blocklistproject.github.io/Lists/fortnite.txt"},
	{"services", "Gambling", "Betting and casino sites and apps.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/gambling.txt"},
	{"services", "Adult sites", "Pornography and other adult content.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/nsfw.txt"},
	{"services", "All of Google", "Every Google service, including Search, Gmail, YouTube and Android's own services. Android phones won't work properly with this.", "https://raw.githubusercontent.com/nickspaargaren/no-google/master/pihole-google.txt"},
	{"bypass", "Encrypted DNS, VPN and proxy services", "Stops apps and browsers from going around Pi-hole with their own DNS or a VPN. The hub's own tunnel isn't on it.", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/doh-vpn-proxy-bypass.txt"},
}

// piholeHarmful are lists that break things people rely on; the Lists tab says so beside them.
var piholeHarmful = map[string]string{
	"https://raw.githubusercontent.com/nickspaargaren/no-google/master/categories/analyticsparsed": "Despite its name it also blocks YouTube (youtube.googleapis.com) and Google's push notifications (fcm.googleapis.com), so apps stop getting notifications. HaGeZi Multi PRO already blocks Google Analytics. Remove it, then update the blocklists.",
}

type piholeList struct {
	Group string `json:"group"`
	Name  string `json:"name"`
	Note  string `json:"note"`
	URL   string `json:"url"`
}

func (p *Pihole) routes(mux *http.ServeMux) {
	h := p.h
	on := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !p.Enabled() {
				jsonErr(w, 404, errors.New("Pi-hole is switched off in Settings, Services"))
				return
			}
			fn(w, r, s)
		})
	}
	fail := func(w http.ResponseWriter, err error) {
		code := http.StatusBadGateway
		if errors.Is(err, errPiholeNotSet) {
			code = http.StatusConflict
		}
		jsonErr(w, code, err)
	}
	mux.HandleFunc("GET /api/pihole", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		st := h.store.Get().Pihole
		out := map[string]any{"url": st.URL, "dns": h.piholeDNS(), "passwordSet": st.Password != "", "suggested": piholeSuggested, "harmful": piholeHarmful}
		if st.URL == "" {
			writeJSON(w, 200, out)
			return
		}
		ctx := r.Context()
		var sum, blocking, topB, topC map[string]any
		var wg sync.WaitGroup
		var errs [4]error
		for i, x := range []struct {
			path string
			dst  *map[string]any
		}{{"/stats/summary", &sum}, {"/dns/blocking", &blocking}, {"/stats/top_domains?blocked=true&count=10", &topB}, {"/stats/top_clients?count=10", &topC}} {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = p.call(ctx, "GET", x.path, nil, x.dst) }()
		}
		wg.Wait()
		if errs[0] != nil {
			out["error"] = errs[0].Error()
			writeJSON(w, 200, out)
			return
		}
		out["summary"], out["blocking"], out["topBlocked"], out["topClients"] = sum, blocking, topB, topC
		writeJSON(w, 200, out)
	}))
	// insights gathers everything the Overview and Insights tabs show, in one round of calls.
	mux.HandleFunc("GET /api/pihole/insights", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		parts := []struct{ key, path string }{
			{"summary", "/stats/summary"},
			{"blocking", "/dns/blocking"},
			{"history", "/history"},
			{"clientHistory", "/history/clients?N=6"},
			{"upstreams", "/stats/upstreams"},
			{"topAllowed", "/stats/top_domains?count=10"},
			{"topBlocked", "/stats/top_domains?blocked=true&count=10"},
			{"topClients", "/stats/top_clients?count=10"},
			{"topBlockedClients", "/stats/top_clients?blocked=true&count=10"},
			{"recentBlocked", "/stats/recent_blocked?count=12"},
			{"ftl", "/info/ftl"},
			{"metrics", "/info/metrics"},
			{"messages", "/info/messages"},
			{"version", "/info/version"},
			{"system", "/info/system"},
			{"lists", "/lists?type=block"},
		}
		out := map[string]any{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		var first error
		for _, x := range parts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var v any
				err := p.call(r.Context(), "GET", x.path, nil, &v)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					if x.key == "summary" {
						first = err
					}
					return
				}
				out[x.key] = v
			}()
		}
		wg.Wait()
		if first != nil {
			fail(w, first)
			return
		}
		writeJSON(w, 200, out)
	}))
	// live returns the counters and the lookups newer than ?after= (a lookup id), for the live view.
	mux.HandleFunc("GET /api/pihole/live", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		var sum map[string]any
		var qs struct {
			Queries []map[string]any `json:"queries"`
		}
		var wg sync.WaitGroup
		var e1, e2 error
		wg.Add(2)
		go func() { defer wg.Done(); e1 = p.call(r.Context(), "GET", "/stats/summary", nil, &sum) }()
		go func() { defer wg.Done(); e2 = p.call(r.Context(), "GET", "/queries?length=100", nil, &qs) }()
		wg.Wait()
		if e1 != nil || e2 != nil {
			fail(w, cmp.Or(e1, e2))
			return
		}
		var newest int64
		fresh := []map[string]any{}
		for _, x := range qs.Queries {
			id, _ := x["id"].(float64)
			newest = max(newest, int64(id))
			if int64(id) > after {
				st, _ := x["status"].(string)
				x["blocked"] = blockedStatus[st]
				fresh = append(fresh, x)
			}
		}
		writeJSON(w, 200, map[string]any{"summary": sum, "queries": fresh, "newest": newest, "at": time.Now().UnixMilli()})
	}))
	mux.HandleFunc("PUT /api/pihole/settings", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in PiholeState
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
		in.URL = strings.TrimSuffix(in.URL, "/admin")
		u, err := url.Parse(in.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			jsonErr(w, 400, errors.New("give Pi-hole's web address, e.g. http://192.168.1.53"))
			return
		}
		old := h.store.Get().Pihole
		if in.Password == "" {
			in.Password = old.Password
		}
		in.DNS = strings.TrimSpace(in.DNS)
		_ = h.store.Update(func(st *State) error { st.Pihole = in; return nil })
		var ver any
		if err := p.call(r.Context(), "GET", "/info/version", nil, &ver); err != nil {
			L.Warnf("pihole", "connecting to Pi-hole at %s failed: %v", in.URL, err)
			_ = h.store.Update(func(st *State) error { st.Pihole = old; return nil })
			fail(w, err)
			return
		}
		L.Infof("pihole", "%s connected the hub to Pi-hole at %s", who(s), in.URL)
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("POST /api/pihole/restart", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		// FTL schedules the restart and replies before going away. If it drops the
		// session, call signs in again on the first status check.
		var out struct{ Status string }
		if err := p.call(r.Context(), "POST", "/action/restartdns", nil, &out); err != nil {
			fail(w, err)
			return
		}
		if out.Status != "success" {
			fail(w, errors.New("Pi-hole did not confirm the DNS restart"))
			return
		}
		L.Infof("pihole", "%s requested a Pi-hole DNS restart", who(s))
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/pihole/blocking", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			On      bool `json:"on"`
			Minutes int  `json:"minutes"` // 0: until turned back
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		body := map[string]any{"blocking": in.On, "timer": nil}
		if !in.On && in.Minutes > 0 {
			body["timer"] = min(in.Minutes, 24*60) * 60
		}
		var out map[string]any
		if err := p.call(r.Context(), "POST", "/dns/blocking", body, &out); err != nil {
			fail(w, err)
			return
		}
		L.Infof("pihole", "%s turned blocking %s", who(s), map[bool]string{true: "on", false: "off"}[in.On])
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /api/pihole/queries", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		base := url.Values{"length": {"300"}}
		if c := r.URL.Query().Get("client"); c != "" {
			base.Set("client_ip", c)
		}
		// q searches names and devices at once: the name looked up, the device's address or
		// name as Pi-hole knows it, and the names of the hub's phones. Pi-hole takes * wildcards.
		search := strings.Trim(strings.TrimSpace(r.URL.Query().Get("q")), "*")
		asks := []url.Values{base}
		if search != "" {
			with := func(k, v string) url.Values {
				q := url.Values{}
				for x, y := range base {
					q[x] = y
				}
				q.Set(k, v)
				return q
			}
			asks = []url.Values{with("domain", "*"+search+"*"), with("client_name", "*"+search+"*")}
			if net.ParseIP(search) != nil || strings.Trim(search, "0123456789.") == "" {
				asks = append(asks, with("client_ip", search+"*"))
			}
			for _, ph := range h.store.Get().WG.Peers {
				if strings.Contains(strings.ToLower(ph.Name), strings.ToLower(search)) {
					asks = append(asks, with("client_ip", ph.IP))
				}
			}
		}
		results := make([][]map[string]any, len(asks))
		errs := make([]error, len(asks))
		var wg sync.WaitGroup
		for i, q := range asks {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var out struct {
					Queries []map[string]any `json:"queries"`
				}
				errs[i] = p.call(r.Context(), "GET", "/queries?"+q.Encode(), nil, &out)
				results[i] = out.Queries
			}()
		}
		wg.Wait()
		if errs[0] != nil {
			fail(w, errs[0])
			return
		}
		seen := map[float64]bool{}
		list := []map[string]any{}
		for _, rs := range results {
			for _, x := range rs {
				id, _ := x["id"].(float64)
				if !seen[id] {
					seen[id] = true
					list = append(list, x)
				}
			}
		}
		if search != "" {
			// Keep only real matches, in case a Pi-hole version ignores one of the filters.
			low := strings.ToLower(search)
			phone := map[string]bool{}
			for _, ph := range h.store.Get().WG.Peers {
				if strings.Contains(strings.ToLower(ph.Name), low) {
					phone[ph.IP] = true
				}
			}
			list = slices.DeleteFunc(list, func(x map[string]any) bool {
				d, _ := x["domain"].(string)
				c, _ := x["client"].(map[string]any)
				ip, _ := c["ip"].(string)
				name, _ := c["name"].(string)
				return !strings.Contains(strings.ToLower(d), low) && !strings.HasPrefix(ip, search) && !strings.Contains(strings.ToLower(name), low) && !phone[ip]
			})
		}
		if len(asks) > 1 {
			slices.SortFunc(list, func(a, b map[string]any) int {
				ta, _ := a["time"].(float64)
				tb, _ := b["time"].(float64)
				return cmp.Compare(tb, ta)
			})
			list = list[:min(len(list), 300)]
		}
		if r.URL.Query().Get("blocked") == "1" {
			list = slices.DeleteFunc(list, func(x map[string]any) bool { st, _ := x["status"].(string); return !blockedStatus[st] })
		}
		for _, x := range list {
			st, _ := x["status"].(string)
			x["blocked"] = blockedStatus[st]
		}
		writeJSON(w, 200, map[string]any{"queries": list, "searched": search != ""})
	}))
	mux.HandleFunc("GET /api/pihole/domains", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var out map[string]any
		if err := p.call(r.Context(), "GET", "/domains", nil, &out); err != nil {
			fail(w, err)
			return
		}
		if out == nil {
			fail(w, errors.New("Pi-hole did not return its domain list"))
			return
		}
		describePiholeServices(out)
		writeJSON(w, 200, out)
	}))
	kindOK := func(t, k string) bool { return (t == "allow" || t == "deny") && (k == "exact" || k == "regex") }
	mux.HandleFunc("POST /api/pihole/domains", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Domain, Type, Kind, Comment string
			Service                     *piholeService
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if in.Service != nil {
			if in.Type != "allow" || in.Kind != "" || in.Domain != "" || in.Comment != "" {
				jsonErr(w, 400, errors.New("a service needs its own allow rule"))
				return
			}
			pattern, err := in.Service.pattern()
			if err != nil {
				jsonErr(w, 400, err)
				return
			}
			in.Domain, in.Kind, in.Comment = pattern, "regex", serviceNote+" "+in.Service.Name
		}
		in.Domain = strings.ToLower(strings.TrimSpace(in.Domain))
		if in.Kind == "" {
			in.Kind = "exact"
		}
		if in.Kind == "exact" {
			in.Domain = siteName(in.Domain)
		}
		if !kindOK(in.Type, in.Kind) || in.Domain == "" || (in.Kind == "exact" && !domainRe.MatchString(in.Domain)) {
			jsonErr(w, 400, errors.New("give a domain name, e.g. tracker.example.com"))
			return
		}
		if in.Kind == "regex" {
			if _, err := regexp.Compile(in.Domain); err != nil {
				jsonErr(w, 400, fmt.Errorf("not a valid pattern: %v", err))
				return
			}
		}
		body := map[string]any{"domain": in.Domain, "comment": ourComment(in.Comment)}
		if in.Service != nil {
			body["groups"] = []int{0}
		}
		var out map[string]any
		if err := p.call(r.Context(), "POST", "/domains/"+in.Type+"/"+in.Kind, body, &out); err != nil {
			fail(w, err)
			return
		}
		// Pi-hole can return HTTP success with per-item errors.
		processed, _ := out["processed"].(map[string]any)
		if errs, _ := processed["errors"].([]any); len(errs) > 0 {
			item, _ := errs[0].(map[string]any)
			msg, _ := item["error"].(string)
			switch {
			case !strings.Contains(strings.ToLower(msg), "unique"):
				fail(w, fmt.Errorf("Pi-hole: %s", cmp.Or(msg, "rule rejected")))
			case in.Service != nil:
				jsonErr(w, 409, errors.New("a rule for these service domains already exists"))
			default:
				jsonErr(w, 409, fmt.Errorf("%s is already on that list", in.Domain))
			}
			return
		}
		if success, _ := processed["success"].([]any); in.Service != nil && len(success) == 0 {
			fail(w, errors.New("Pi-hole did not confirm the service rule"))
			return
		}
		L.Infof("pihole", "%s added %s to the %s list", who(s), in.Domain, map[string]string{"allow": "allow", "deny": "block"}[in.Type])
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("DELETE /api/pihole/domains/{type}/{kind}/{domain}", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		t, k, d := r.PathValue("type"), r.PathValue("kind"), r.PathValue("domain")
		if !kindOK(t, k) || d == "" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := p.call(r.Context(), "DELETE", "/domains/"+t+"/"+k+"/"+url.PathEscape(d), nil, nil); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("GET /api/pihole/lists", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var out map[string]any
		if err := p.call(r.Context(), "GET", "/lists", nil, &out); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("POST /api/pihole/lists", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Address, Comment, Type string }
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if in.Type != "allow" {
			in.Type = "block"
		}
		u, err := url.Parse(strings.TrimSpace(in.Address))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			jsonErr(w, 400, errors.New("give the list's web address (https://…)"))
			return
		}
		var out map[string]any
		if err := p.call(r.Context(), "POST", "/lists?type="+in.Type, map[string]any{"address": u.String(), "comment": in.Comment}, &out); err != nil {
			fail(w, err)
			return
		}
		L.Infof("pihole", "%s added the blocklist %s", who(s), u.String())
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("PUT /api/pihole/lists", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Address string `json:"address"`
			Enabled bool   `json:"enabled"`
		}
		if err := readJSON(r, &in); err != nil || in.Address == "" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		var cur struct {
			Lists []struct {
				Address string `json:"address"`
				Type    string `json:"type"`
				Comment string `json:"comment"`
				Groups  []int  `json:"groups"`
			} `json:"lists"`
		}
		if err := p.call(r.Context(), "GET", "/lists/"+url.PathEscape(in.Address), nil, &cur); err != nil {
			fail(w, err)
			return
		}
		if len(cur.Lists) == 0 {
			jsonErr(w, 404, errors.New("Pi-hole has no such list"))
			return
		}
		x := cur.Lists[0]
		if len(x.Groups) == 0 {
			x.Groups = []int{0} // the Default group
		}
		var out map[string]any
		body := map[string]any{"comment": x.Comment, "type": x.Type, "groups": x.Groups, "enabled": in.Enabled}
		if err := p.call(r.Context(), "PUT", "/lists/"+url.PathEscape(in.Address)+"?type="+url.QueryEscape(x.Type), body, &out); err != nil {
			fail(w, err)
			return
		}
		L.Infof("pihole", "%s turned the blocklist %s %s", who(s), in.Address, map[bool]string{true: "on", false: "off"}[in.Enabled])
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("DELETE /api/pihole/lists", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		a, t := r.URL.Query().Get("address"), r.URL.Query().Get("type")
		if t != "allow" {
			t = "block"
		}
		if a == "" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := p.call(r.Context(), "DELETE", "/lists/"+url.PathEscape(a)+"?type="+t, nil, nil); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	// Updating the blocklists takes a minute or more; the page waits for Pi-hole's own report.
	mux.HandleFunc("POST /api/pihole/gravity", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
		defer cancel()
		var text string
		if err := p.call(ctx, "POST", "/action/gravity", nil, &text); err != nil {
			fail(w, err)
			return
		}
		lines := []string{}
		for l := range strings.SplitSeq(text, "\n") {
			l = strings.TrimSpace(ansiRe.ReplaceAllString(l, ""))
			if l != "" {
				lines = append(lines, l)
			}
		}
		L.Infof("pihole", "%s updated the blocklists", who(s))
		writeJSON(w, 200, map[string]any{"lines": lines})
	}))
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// siteName makes a site's name of what was typed or pasted: https://www.example.com/page is www.example.com.
func siteName(s string) string {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(u.Hostname(), ".")
}

// ourComment marks what was added here, so the page can tell it from what Pi-hole got elsewhere.
func ourComment(note string) string {
	note = strings.Join(strings.Fields(note), " ")
	if r := []rune(note); len(r) > 200 {
		note = string(r[:200])
	}
	if note == "" {
		return "RaidPilot"
	}
	return "RaidPilot: " + note
}
