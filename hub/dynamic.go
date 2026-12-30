package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

var dynSources = []string{
	"https://raw.githubusercontent.com/hagezi/dns-blocklists/main/adblock/light.txt",
	"https://raw.githubusercontent.com/hagezi/dns-blocklists/main/adblock/tif.mini.txt",
	"https://raw.githubusercontent.com/StevenBlack/hosts/master/data/StevenBlack/hosts",
}

const dynMarker = "RaidPilot Dynamic v1"
const dynTTL = 48 * time.Hour
const dynInterval = 8 * time.Hour
const dynLimit = 250

type dynHit struct {
	Domain  string
	Sources int
}
type dynState struct {
	Version                     int
	AI, Schedule, Auto, Enabled bool
	Last, Attempt               time.Time
	Problem                     string
	Allow                       []string
	Preview, Current, Previous  []dynHit
	CurrentAt, PreviousAt       time.Time
	Binding                     string
}
type dynManager struct {
	mu      sync.Mutex
	refresh sync.Mutex
	ready   atomic.Bool
}
type dynInput struct {
	Action  string
	Version int
	Confirm bool
	Allow   []string
	Domains []string
}

func dynDomain(raw string) string {
	if len(raw) > 512 || strings.ContainsAny(raw, " /:@?#*%\\\t\r\n") {
		return ""
	}
	d, e := idna.Lookup.ToASCII(raw)
	d = strings.TrimSuffix(strings.ToLower(d), ".")
	if e != nil || len(d) > 253 || net.ParseIP(d) != nil {
		return ""
	}
	for _, l := range strings.Split(d, ".") {
		if len(l) == 0 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return ""
		}
	}
	suffix, icann := publicsuffix.PublicSuffix(d)
	if !icann || suffix == d {
		return ""
	}
	return d
}
func dynSafe(d string, allow []string) bool {
	if d == "" {
		return false
	}
	for _, roots := range [][]string{strings.Fields("youtube.com youtube-nocookie.com youtu.be googlevideo.com ytimg.com ggpht.com googleapis.com google.com gstatic.com googleusercontent.com googleadservices.com doubleclick.net google-analytics.com googleweblight.com googlezip.net googleplay.com android.com microsoft.com windowsupdate.com live.com apple.com icloud.com amazonaws.com cloudfront.net fastly.net fastly.com akamai.net akamaiedge.net akamaized.net edgesuite.net azureedge.net cdn77.org cloudflare.com cloudflare.net cloudflare-dns.com jsdelivr.net github.com githubusercontent.com github.io pi-hole.net quad9.net s71nas.com"), allow} {
		for _, a := range roots {
			if d == a || strings.HasSuffix(d, "."+a) {
				return false
			}
		}
	}
	return true
}
func dynParse(i int, b []byte, now time.Time, found map[string]int) error {
	sc := bufio.NewScanner(bytes.NewReader(b))
	fresh := i == 2
	valid := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i < 2 {
			if strings.HasPrefix(line, "! Last modified: ") {
				t, e := time.Parse("02 Jan 2006 15:04 MST", strings.TrimPrefix(line, "! Last modified: "))
				fresh = e == nil && strings.HasSuffix(line, " UTC") && now.Sub(t) <= dynTTL && !t.After(now.Add(15*time.Minute))
			}
			if !strings.HasPrefix(line, "||") || !strings.HasSuffix(line, "^") {
				continue
			}
			line = line[2 : len(line)-1]
		} else {
			fields := strings.Fields(strings.SplitN(line, "#", 2)[0])
			if len(fields) != 2 || fields[0] != "0.0.0.0" {
				continue
			}
			line = fields[1]
		}
		if d := dynDomain(line); d != "" {
			found[d] |= 1 << i
			valid++
		}
		if len(found) > 450000 {
			return errors.New("too many entries")
		}
	}
	if sc.Err() != nil || !fresh || valid < 100 {
		return errors.New("missing, stale or incomplete evidence")
	}
	return nil
}
func dynFetch(ctx context.Context, now time.Time) (map[string]int, error) {
	found := map[string]int{}
	c := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i, src := range dynSources {
		req, _ := http.NewRequestWithContext(ctx, "GET", src, nil)
		res, e := c.Do(req)
		if e != nil {
			return nil, errors.New("source unavailable")
		}
		b, e := io.ReadAll(io.LimitReader(res.Body, 12<<20))
		res.Body.Close()
		before := len(found)
		if e != nil || len(b) >= 12<<20 || res.StatusCode != 200 || dynParse(i, b, now, found) != nil || (i < 2 && len(found)-before < 10000) {
			return nil, errors.New("source validation failed")
		}
	}
	return found, nil
}
func dynBoth(mask int) bool { return mask&4 != 0 && mask&3 != 0 }
func dynSelect(found map[string]int, s dynState) []dynHit {
	// Reserve room for existing entries. Never widen a subdomain into a parent.
	var hits []dynHit
	for _, h := range s.Current {
		if m := found[h.Domain]; m != 0 && dynSafe(h.Domain, s.Allow) {
			hits = append(hits, dynHit{h.Domain, m})
		}
		delete(found, h.Domain)
	}
	var names []string
	for d := range found {
		names = append(names, d)
	}
	sort.Strings(names)
	for _, both := range []bool{true, false} {
		for _, d := range names {
			if len(hits) >= dynLimit {
				return hits
			}
			if dynBoth(found[d]) == both && dynSafe(d, s.Allow) {
				hits = append(hits, dynHit{d, found[d]})
			}
		}
	}
	return hits
}
func dynPromote(s *dynState, domains []string, auto bool, now time.Time) error {
	if s.Last.IsZero() || now.Sub(s.Last) > dynTTL || now.Before(s.Last) || s.Problem != "" {
		return errors.New("refresh valid sources first")
	}
	var next []dynHit
	changes := 0
	known := map[string]bool{}
	for _, h := range s.Current {
		known[h.Domain] = true
	}
	for _, h := range s.Preview {
		if !dynSafe(h.Domain, s.Allow) || h.Sources == 0 {
			continue
		}
		if auto {
			if !dynBoth(h.Sources) {
				continue
			}
			if !known[h.Domain] && changes >= 10 {
				continue
			}
		} else if !slices.Contains(domains, h.Domain) {
			continue
		}
		if !known[h.Domain] {
			changes++
		}
		delete(known, h.Domain)
		next = append(next, h)
	}
	if len(next) == 0 || (!auto && len(domains) != len(next)) || changes+len(known) > 10 {
		return errors.New("review required: choose a nonempty list with at most 10 changes")
	}
	if !slices.Equal(next, s.Current) {
		s.Previous, s.PreviousAt = s.Current, s.CurrentAt
	}
	s.Current, s.CurrentAt = next, s.Last
	return nil
}
func (p *Pihole) dynPath() string { return filepath.Join(p.h.cfg.ConfigDir, "dynamic-policy.json") }
func (p *Pihole) dynRead() (dynState, error) {
	var s dynState
	b, e := os.ReadFile(p.dynPath())
	if os.IsNotExist(e) {
		return s, nil
	}
	if e == nil {
		e = json.Unmarshal(b, &s)
	}
	return s, e
}
func (p *Pihole) dynSave(s *dynState) error {
	s.Version++
	b, e := json.Marshal(s)
	if e != nil {
		return e
	}
	return writeFileAtomic(p.dynPath(), b, 0600)
}
func (p *Pihole) dynRefresh(ctx context.Context, version int, scheduled bool) error {
	if !p.dynamic.refresh.TryLock() {
		return errors.New("refresh in progress")
	}
	defer p.dynamic.refresh.Unlock()
	p.dynamic.mu.Lock()
	s, e := p.dynRead()
	now := time.Now().UTC()
	if e != nil || s.Version != version || now.Sub(s.Attempt) < 5*time.Minute || scheduled && (!s.Schedule || now.Sub(s.Attempt) < dynInterval) {
		p.dynamic.mu.Unlock()
		return errors.New("refresh cooling down or policy changed")
	}
	s.Attempt = now
	e = p.dynSave(&s)
	p.dynamic.mu.Unlock()
	if e != nil {
		return e
	}
	found, err := dynFetch(ctx, now)
	p.dynamic.mu.Lock()
	defer p.dynamic.mu.Unlock()
	latest, e := p.dynRead()
	if e != nil || latest.Version != s.Version {
		return errors.New("policy changed during refresh")
	}
	s.Problem = "Feed check failed. Last snapshot retained."
	if err == nil {
		preview := dynSelect(found, s)
		if len(preview) > 0 {
			s.Preview, s.Last, s.Problem = preview, now, ""
			if scheduled && s.Auto && s.Enabled {
				if dynPromote(&s, nil, true, now) != nil {
					s.Problem = "Automatic update held for review."
				}
			}
		}
	}
	return p.dynSave(&s)
}
func (p *Pihole) dynamicLoop(ctx context.Context) {
	tick := time.NewTicker(10 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !p.Enabled() {
				continue
			}
			p.dynamic.mu.Lock()
			s, e := p.dynRead()
			p.dynamic.mu.Unlock()
			if e != nil {
				continue
			}
			if s.Enabled && !dynValid(s, time.Now()) {
				p.dynamic.mu.Lock()
				if cur, err := p.dynRead(); err == nil && cur.Enabled && !dynValid(cur, time.Now()) {
					_ = p.dynChange(ctx, &cur, dynInput{Action: "disable", Confirm: true})
				}
				p.dynamic.mu.Unlock()
				continue
			}
			if s.Schedule && time.Since(s.Attempt) >= dynInterval {
				_ = p.dynRefresh(ctx, s.Version, true)
			}
		}
	}
}

const dynFile = "/raidpilot-dynamic.txt"

type dynTarget struct {
	URL, Bind, Peer string
	Group           int
}

func dynConfig() (dynTarget, bool) {
	t := dynTarget{URL: os.Getenv("RAIDPILOT_DYNAMIC_URL"), Bind: os.Getenv("RAIDPILOT_DYNAMIC_BIND"), Peer: os.Getenv("RAIDPILOT_DYNAMIC_PEER")}
	t.Group, _ = strconv.Atoi(os.Getenv("RAIDPILOT_DYNAMIC_GROUP"))
	u, e := url.Parse(t.URL)
	ip, port, err := net.SplitHostPort(t.Bind)
	return t, e == nil && u.Scheme == "https" && u.User == nil && u.Host != "" && u.String() == "https://"+u.Host+dynFile &&
		(strings.HasSuffix(u.Hostname(), ".home.arpa") || net.ParseIP(u.Hostname()).IsPrivate()) &&
		err == nil && net.ParseIP(ip).IsPrivate() && port != "" && net.ParseIP(t.Peer).IsPrivate() && t.Group > 0
}
func (t dynTarget) binding(p *Pihole) string {
	return fmt.Sprintf("%s|%s|%s|%d", p.h.store.Get().Pihole.URL, t.URL, t.Peer, t.Group)
}
func dynValid(s dynState, now time.Time) bool {
	if len(s.Current) == 0 || len(s.Current) > dynLimit || now.Before(s.CurrentAt) || now.Sub(s.CurrentAt) > dynTTL {
		return false
	}
	for _, h := range s.Current {
		if h.Sources == 0 || dynDomain(h.Domain) != h.Domain || !dynSafe(h.Domain, s.Allow) {
			return false
		}
	}
	return true
}
func dynServe(w http.ResponseWriter, r *http.Request, s dynState, t dynTarget, now time.Time) {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip != t.Peer || r.Method != "GET" || r.RequestURI != dynFile || r.TLS == nil || !s.Enabled || !dynValid(s, now) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintln(w, "# RaidPilot Dynamic - exact entries, private use only")
	fmt.Fprintln(w, "# HaGeZi Multi LIGHT and TIF Mini GPL-3.0 https://github.com/hagezi/dns-blocklists")
	fmt.Fprintln(w, "# Steven Black MIT https://github.com/StevenBlack/hosts/blob/master/license.txt")
	for _, h := range s.Current {
		fmt.Fprintln(w, h.Domain)
	}
}

// This endpoint never shares a listener with the hub, login or PdfCraft.
func (p *Pihole) dynamicTLS() {
	t, ok := dynConfig()
	if !ok {
		return
	}
	d := filepath.Join(p.h.cfg.ConfigDir, "dynamic-tls")
	srv := &http.Server{Addr: t.Bind, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 15 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !p.Enabled() {
				http.NotFound(w, r)
				return
			}
			p.dynamic.mu.Lock()
			s, e := p.dynRead()
			p.dynamic.mu.Unlock()
			if e != nil || s.Binding != t.binding(p) {
				http.NotFound(w, r)
				return
			}
			dynServe(w, r, s, t, time.Now())
		})}
	pair, e := tls.LoadX509KeyPair(filepath.Join(d, "cert.pem"), filepath.Join(d, "key.pem"))
	if e != nil {
		return
	}
	ln, e := tls.Listen("tcp", t.Bind, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}})
	if e != nil {
		return
	}
	p.dynamic.ready.Store(true)
	defer p.dynamic.ready.Store(false)
	_ = srv.Serve(ln)
}

type dynCall func(context.Context, string, string, any, any) error

func dynSwitch(ctx context.Context, t dynTarget, on bool, call dynCall) error {
	path := "/lists/" + url.PathEscape(t.URL) + "?type=block"
	check := func() (bool, error) {
		var cur struct {
			Lists []struct {
				Address, Comment, Type string
				Groups                 []int
				Enabled                bool
			}
		}
		err := call(ctx, "GET", path, nil, &cur)
		if err != nil || len(cur.Lists) != 1 {
			return false, errors.New("dedicated list unavailable")
		}
		x := cur.Lists[0]
		if x.Address != t.URL || x.Type != "block" || x.Comment != dynMarker || !slices.Equal(x.Groups, []int{t.Group}) {
			return false, errors.New("list ownership or group mismatch")
		}
		return x.Enabled, nil
	}
	state, e := check()
	if e != nil {
		return e
	}
	if state == on {
		return nil
	}
	body := map[string]any{"enabled": on, "type": "block", "comment": dynMarker, "groups": []int{t.Group}}
	if call(ctx, "PUT", path, body, nil) != nil {
		return errors.New("Pi-hole update unconfirmed")
	}
	if readback, e := check(); e != nil || readback != on {
		return errors.New("Pi-hole readback failed")
	}
	return nil
}
func (p *Pihole) dynChange(ctx context.Context, s *dynState, in dynInput) error {
	now := time.Now().UTC()
	t, configured := dynConfig()
	if in.Action != "disable" && in.Version != s.Version {
		return errors.New("reload the current policy")
	}
	if in.Action == "ai" {
		s.AI = in.Confirm
		return p.dynSave(s)
	}
	if in.Action == "pause" {
		s.Auto = false
		s.Schedule = false
		return p.dynSave(s)
	}
	if !in.Confirm {
		return errors.New("confirmation required")
	}
	switch in.Action {
	case "allow":
		if len(in.Allow) > 200 {
			return errors.New("too many exceptions")
		}
		var allow []string
		for _, raw := range in.Allow {
			d := dynDomain(raw)
			if d == "" {
				return errors.New("invalid exception")
			}
			if !slices.Contains(allow, d) {
				allow = append(allow, d)
			}
		}
		s.Allow = allow
		remove := func(h dynHit) bool { return !dynSafe(h.Domain, allow) }
		s.Preview = slices.DeleteFunc(s.Preview, remove)
		s.Previous = slices.DeleteFunc(s.Previous, remove)
		s.Current = slices.DeleteFunc(s.Current, remove)
		if len(s.Current) == 0 && s.Enabled {
			return errors.New("disable before removing the final entry")
		}
	case "approve":
		if err := dynPromote(s, in.Domains, false, now); err != nil {
			return err
		}
		s.Auto = false
	case "rollback":
		s.Current, s.Previous = s.Previous, s.Current
		s.CurrentAt, s.PreviousAt = s.PreviousAt, s.CurrentAt
		if !dynValid(*s, now) {
			return errors.New("no usable previous snapshot")
		}
		s.Auto = false
		s.Schedule = false
	case "schedule":
		s.Schedule = true
		s.Auto = false
	case "auto":
		if !s.Enabled || !configured || t.binding(p) != s.Binding || !dynValid(*s, now) {
			return errors.New("enable a verified list first")
		}
		s.Schedule = true
		s.Auto = true
	case "enable", "disable":
		on := in.Action == "enable"
		if !configured || s.Binding != "" && s.Binding != t.binding(p) {
			return errors.New("verify the dedicated HTTPS listener and group")
		}
		if on && (!dynValid(*s, now) || s.Enabled || !p.dynamic.ready.Load()) {
			return errors.New("listener or snapshot not ready")
		}
		if !on {
			s.Schedule = false
			s.Auto = false
			if e := p.dynSave(s); e != nil {
				return e
			}
		}
		if on && s.Binding == "" {
			s.Binding = t.binding(p)
			if e := p.dynSave(s); e != nil {
				return e
			}
		}
		if err := dynSwitch(ctx, t, on, p.call); err != nil {
			return err
		}
		s.Enabled = on
		s.Binding = t.binding(p)
	default:
		return errors.New("unknown policy action")
	}
	return p.dynSave(s)
}
func (p *Pihole) dynamicRoutes(mux *http.ServeMux) {
	handler := p.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if p.h.main != nil || s.Person != "" || s.App || !p.Enabled() {
			http.Error(w, "owner only", 403)
			return
		}
		var in dynInput
		if r.Method == "POST" {
			if readJSON(r, &in) != nil {
				http.Error(w, "invalid action", 400)
				return
			}
			if in.Action == "preview" {
				if err := p.dynRefresh(r.Context(), in.Version, false); err != nil {
					jsonErr(w, 409, errors.New("refresh held, retry in five minutes"))
					return
				}
			}
		}
		p.dynamic.mu.Lock()
		defer p.dynamic.mu.Unlock()
		state, e := p.dynRead()
		if e != nil {
			http.Error(w, "policy unavailable", 503)
			return
		}
		if r.Method == "POST" && in.Action != "preview" {
			if err := p.dynChange(r.Context(), &state, in); err != nil {
				jsonErr(w, 409, errors.New("Change not verified. Check snapshot age, selection limit and dedicated group. For emergency disable, also verify the dedicated list in Pi-hole."))
				return
			}
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, 200, map[string]any{"policy": state, "ready": p.dynamic.ready.Load()})
	})
	mux.HandleFunc("GET /api/pihole/dynamic", handler)
	mux.HandleFunc("POST /api/pihole/dynamic", handler)
}
