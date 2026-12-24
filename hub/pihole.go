package main

// Pi-hole: the hub manages the Pi-hole on S71 (its own container, version 6) through Pi-hole's
// API, signed in with an app password: blocking on and off, today's numbers, recent lookups with
// one-click allow or block, the allow and block lists, and blocklists. Phones reach it over the
// hub's WireGuard tunnel (wg.go).

import (
	"bytes"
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
	h      *Hub
	mu     sync.Mutex
	sid    string
	key    string // the settings the session belongs to
	client *http.Client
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
var piholeSuggested = []struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}{
	{"HaGeZi Multi PRO: ads, tracking, telemetry", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/pro.txt"},
	{"HaGeZi Threat Intelligence: malware, phishing, scams", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/tif.txt"},
	{"HaGeZi Samsung: the phone's own tracking", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.samsung.txt"},
	{"HaGeZi Xiaomi: the phone's own tracking", "https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/native.xiaomi.txt"},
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
		out := map[string]any{"url": st.URL, "dns": h.piholeDNS(), "passwordSet": st.Password != "", "suggested": piholeSuggested}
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
		var out struct {
			Queries []map[string]any `json:"queries"`
		}
		q := url.Values{"length": {"300"}}
		if c := r.URL.Query().Get("client"); c != "" {
			q.Set("client_ip", c)
		}
		if err := p.call(r.Context(), "GET", "/queries?"+q.Encode(), nil, &out); err != nil {
			fail(w, err)
			return
		}
		list := out.Queries
		if r.URL.Query().Get("blocked") == "1" {
			list = slices.DeleteFunc(list, func(x map[string]any) bool { st, _ := x["status"].(string); return !blockedStatus[st] })
		}
		for _, x := range list {
			st, _ := x["status"].(string)
			x["blocked"] = blockedStatus[st]
		}
		writeJSON(w, 200, map[string]any{"queries": list})
	}))
	mux.HandleFunc("GET /api/pihole/domains", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var out map[string]any
		if err := p.call(r.Context(), "GET", "/domains", nil, &out); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	kindOK := func(t, k string) bool { return (t == "allow" || t == "deny") && (k == "exact" || k == "regex") }
	mux.HandleFunc("POST /api/pihole/domains", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Domain, Type, Kind, Comment string }
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		in.Domain = strings.ToLower(strings.TrimSpace(in.Domain))
		if in.Kind == "" {
			in.Kind = "exact"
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
		var out map[string]any
		if err := p.call(r.Context(), "POST", "/domains/"+in.Type+"/"+in.Kind, map[string]any{"domain": in.Domain, "comment": in.Comment}, &out); err != nil {
			fail(w, err)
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
