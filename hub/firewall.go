package main

// Country firewall: block visitors from chosen countries, or allow only chosen countries.
//
// The visitor's country comes from, in order:
//   - Cloudflare's CF-IPCountry header, when the request really came through Cloudflare (the hop
//     that handed it to us is one of Cloudflare's published addresses);
//   - the free DB-IP "IP to Country Lite" database (CC BY 4.0), downloaded monthly to /config.
//
// Local addresses (LAN, VPN/Tailscale, Docker) are always allowed, so a bad rule can always be
// fixed from home. With a Cloudflare API token, the same rule is also kept as one custom WAF rule
// at Cloudflare, so blocked visitors never reach the server at all.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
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
	"time"
)

type FirewallState struct {
	Mode       string   `json:"mode"` // off | block | allow
	Countries  []string `json:"countries"`
	AllowIPs   []string `json:"allowIps"`
	Cloudflare bool     `json:"cloudflare"` // also keep the rule at Cloudflare
}

// Cloudflare's published ranges (https://www.cloudflare.com/ips/). Refreshed with the database.
var cloudflareDefault = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
	"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
	"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
	"2a06:98c0::/29", "2c0f:f248::/32",
}

// Addresses that are never public: these visitors are always let in.
var localPrefixes = mustPrefixes([]string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16",
	"100.64.0.0/10", // carrier-grade NAT, also Tailscale
	"::1/128", "fc00::/7", "fe80::/10",
})

func mustPrefixes(ss []string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range ss {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

func inPrefixes(a netip.Addr, ps []netip.Prefix) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func isLocalAddr(a netip.Addr) bool { return inPrefixes(a.Unmap(), localPrefixes) }

// ---------- country database ----------

type geoRange4 struct {
	lo, hi uint32
	cc     [2]byte
}
type geoRange6 struct {
	lo, hi [16]byte
	cc     [2]byte
}
type geoDB struct {
	v4 []geoRange4
	v6 []geoRange6
}

func (g *geoDB) Len() int { return len(g.v4) + len(g.v6) }

func (g *geoDB) Lookup(a netip.Addr) string {
	a = a.Unmap()
	if a.Is4() {
		b := a.As4()
		x := binary.BigEndian.Uint32(b[:])
		i := sort.Search(len(g.v4), func(i int) bool { return g.v4[i].lo > x }) - 1
		if i >= 0 && x <= g.v4[i].hi {
			return string(g.v4[i].cc[:])
		}
		return ""
	}
	x := a.As16()
	i := sort.Search(len(g.v6), func(i int) bool { return bytes.Compare(g.v6[i].lo[:], x[:]) > 0 }) - 1
	if i >= 0 && bytes.Compare(x[:], g.v6[i].hi[:]) <= 0 {
		return string(g.v6[i].cc[:])
	}
	return ""
}

// parseGeoCSV reads "start,end,CC" lines (the DB-IP country lite format), plain or gzip.
func parseGeoCSV(r io.Reader) (*geoDB, error) {
	br := bufio.NewReaderSize(r, 1<<16)
	if head, _ := br.Peek(2); len(head) == 2 && head[0] == 0x1f && head[1] == 0x8b {
		zr, err := gzip.NewReader(br)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		br = bufio.NewReaderSize(zr, 1<<16)
	}
	g := &geoDB{}
	sc := bufio.NewScanner(br)
	for sc.Scan() {
		f := strings.Split(strings.ReplaceAll(sc.Text(), `"`, ""), ",")
		if len(f) < 3 || len(f[2]) != 2 {
			continue
		}
		lo, e1 := netip.ParseAddr(f[0])
		hi, e2 := netip.ParseAddr(f[1])
		if e1 != nil || e2 != nil || lo.Is4() != hi.Is4() {
			continue
		}
		var cc [2]byte
		copy(cc[:], strings.ToUpper(f[2]))
		if lo.Is4() {
			l, h := lo.As4(), hi.As4()
			g.v4 = append(g.v4, geoRange4{binary.BigEndian.Uint32(l[:]), binary.BigEndian.Uint32(h[:]), cc})
		} else {
			g.v6 = append(g.v6, geoRange6{lo.As16(), hi.As16(), cc})
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	sort.Slice(g.v4, func(i, j int) bool { return g.v4[i].lo < g.v4[j].lo })
	sort.Slice(g.v6, func(i, j int) bool { return bytes.Compare(g.v6[i].lo[:], g.v6[j].lo[:]) < 0 })
	return g, nil
}

// ---------- the firewall ----------

type fwRule struct {
	mode      string
	countries map[string]bool
	allow     []netip.Prefix
}

type FwVisitor struct {
	IP      string    `json:"ip"`
	Country string    `json:"country"`
	Via     string    `json:"via"`
	Allowed bool      `json:"allowed"`
	Hits    int       `json:"hits"`
	Last    time.Time `json:"last"`
	Path    string    `json:"path"`
}

type GeoInfo struct {
	Source  string    `json:"source"`
	Month   string    `json:"month,omitempty"`
	Ranges  int       `json:"ranges"`
	Updated time.Time `json:"updated"`
	Tried   time.Time `json:"tried"`
	Error   string    `json:"error,omitempty"`
}

type EdgeStatus struct {
	State string    `json:"state"` // off | ok | error | pending
	Info  string    `json:"info,omitempty"`
	At    time.Time `json:"at"`
}

type Firewall struct {
	store    *Store
	dir      string
	geoURL   string // FIREWALL_GEOIP_URL: a fixed address instead of the monthly DB-IP file
	minRows  int
	disabled bool // FIREWALL=off in the container settings
	hc       *http.Client

	mu   sync.RWMutex
	rule fwRule
	db   *geoDB
	info GeoInfo
	cf   []netip.Prefix

	vmu      sync.Mutex
	visitors map[string]*FwVisitor
	blocked  map[string]int

	edgeMu    sync.Mutex
	edge      EdgeStatus
	cfToken   string
	cfZone    string
	cfHost    string
	cfAPI     string
	updMu     sync.Mutex
	now       func() time.Time
	monthURLs func(t time.Time) []string
}

func newFirewall(store *Store, dir string) *Firewall {
	f := &Firewall{
		store: store, dir: dir, geoURL: env("FIREWALL_GEOIP_URL", ""), minRows: 100000,
		disabled: strings.EqualFold(env("FIREWALL", ""), "off"),
		hc:       &http.Client{Timeout: 3 * time.Minute},
		cf:       mustPrefixes(cloudflareDefault), visitors: map[string]*FwVisitor{}, blocked: map[string]int{},
		cfToken: env("CLOUDFLARE_API_TOKEN", ""), cfZone: env("CLOUDFLARE_ZONE", ""), cfAPI: "https://api.cloudflare.com/client/v4",
		now: time.Now,
	}
	if u := env("HUB_PUBLIC_URL", ""); u != "" {
		if p, err := parseHost(u); err == nil {
			f.cfHost = p
		}
	}
	f.monthURLs = func(t time.Time) []string {
		var out []string
		for _, m := range []time.Time{t, t.AddDate(0, -1, 0)} {
			out = append(out, fmt.Sprintf("https://download.db-ip.com/free/dbip-country-lite-%s.csv.gz", m.Format("2006-01")))
		}
		return out
	}
	f.edge = EdgeStatus{State: "off"}
	f.apply(store.Get().Firewall)
	f.loadDB()
	return f
}

func parseHost(u string) (string, error) {
	if !strings.Contains(u, "://") {
		u = "https://" + u
	}
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return "", err
	}
	h := req.URL.Hostname()
	if h == "" {
		return "", errors.New("no host")
	}
	return strings.ToLower(h), nil
}

var ccRe = regexp.MustCompile(`^[A-Z][A-Z0-9]$`)

// normalize checks the settings and returns them cleaned, or an error to show.
func normalizeFirewall(in FirewallState) (FirewallState, []netip.Prefix, error) {
	out := FirewallState{Mode: in.Mode, Cloudflare: in.Cloudflare}
	if out.Mode == "" {
		out.Mode = "off"
	}
	if !slices.Contains([]string{"off", "block", "allow"}, out.Mode) {
		return out, nil, errors.New("unknown mode")
	}
	for _, c := range in.Countries {
		c = strings.ToUpper(strings.TrimSpace(c))
		if !ccRe.MatchString(c) {
			return out, nil, fmt.Errorf("%q is not a country code", c)
		}
		if !slices.Contains(out.Countries, c) {
			out.Countries = append(out.Countries, c)
		}
	}
	sort.Strings(out.Countries)
	var pre []netip.Prefix
	for _, s := range in.AllowIPs {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if err != nil {
			a, err2 := netip.ParseAddr(s)
			if err2 != nil {
				return out, nil, fmt.Errorf("%q is not an address or range (like 203.0.113.7 or 203.0.113.0/24)", s)
			}
			p = netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen())
		}
		p = p.Masked()
		if !slices.Contains(out.AllowIPs, p.String()) {
			out.AllowIPs = append(out.AllowIPs, p.String())
			pre = append(pre, p)
		}
	}
	if out.Mode == "allow" && len(out.Countries) == 0 {
		return out, nil, errors.New("choose at least one country to allow")
	}
	return out, pre, nil
}

func (f *Firewall) apply(st FirewallState) {
	st, pre, err := normalizeFirewall(st)
	if err != nil {
		log.Printf("firewall: ignoring saved settings: %v", err)
		st = FirewallState{Mode: "off"}
	}
	r := fwRule{mode: st.Mode, countries: map[string]bool{}, allow: pre}
	for _, c := range st.Countries {
		r.countries[c] = true
	}
	f.mu.Lock()
	f.rule = r
	f.mu.Unlock()
}

// client finds the visitor's real address. Each hop that handed the request on (the direct peer,
// then X-Forwarded-For from right to left) is trusted only while it is a local proxy or Cloudflare,
// so a visitor can't pick their own address by sending X-Forwarded-For themselves.
func (f *Firewall) client(r *http.Request) (ip netip.Addr, viaCF bool) {
	f.mu.RLock()
	cf := f.cf
	f.mu.RUnlock()
	return realClient(r, cf)
}

var cloudflareRanges = mustPrefixes(cloudflareDefault)

// realClient finds the visitor's real address. Each hop that handed the request on (the direct
// peer, then X-Forwarded-For from right to left) is trusted only while it is a local proxy or
// Cloudflare, so a visitor can't choose their own address by sending X-Forwarded-For themselves.
func realClient(r *http.Request, cf []netip.Prefix) (ip netip.Addr, viaCF bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	chain := []netip.Addr{}
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for _, s := range strings.Split(v, ",") {
			if a, err := netip.ParseAddr(strings.TrimSpace(s)); err == nil {
				chain = append(chain, a.Unmap())
			}
		}
	}
	chain = append(chain, peer.Unmap())
	for i := len(chain) - 1; i >= 0; i-- {
		a := chain[i]
		switch {
		case inPrefixes(a, cf):
			viaCF = true
		case isLocalAddr(a):
		default:
			return a, viaCF
		}
	}
	return chain[0], viaCF
}

type fwVerdict struct {
	IP      string `json:"ip"`
	Country string `json:"country"`
	Via     string `json:"via"` // local | cloudflare | database | unknown
	Allowed bool   `json:"allowed"`
	Why     string `json:"why"`
}

func (f *Firewall) decide(r *http.Request, rule fwRule) fwVerdict {
	ip, viaCF := f.client(r)
	v := fwVerdict{IP: ip.String(), Allowed: true}
	if !ip.IsValid() || isLocalAddr(ip) {
		v.Via, v.Why = "local", "local network"
		return v
	}
	if viaCF {
		if c := strings.ToUpper(strings.TrimSpace(r.Header.Get("CF-IPCountry"))); ccRe.MatchString(c) && c != "XX" {
			v.Country, v.Via = c, "cloudflare"
		}
	}
	if v.Country == "" {
		f.mu.RLock()
		db := f.db
		f.mu.RUnlock()
		if db != nil {
			if c := db.Lookup(ip); c != "" && c != "ZZ" {
				v.Country, v.Via = c, "database"
			}
		}
	}
	if v.Via == "" {
		v.Via = "unknown"
	}
	if inPrefixes(ip, rule.allow) {
		v.Why = "always-allowed address"
		return v
	}
	switch rule.mode {
	case "block":
		if rule.countries[v.Country] {
			v.Allowed, v.Why = false, "country is blocked"
		} else {
			v.Why = "country is not blocked"
		}
	case "allow":
		if rule.countries[v.Country] {
			v.Why = "country is allowed"
		} else if v.Country == "" {
			v.Allowed, v.Why = false, "country unknown"
		} else {
			v.Allowed, v.Why = false, "country is not on the allowed list"
		}
	default:
		v.Why = "firewall off"
	}
	return v
}

const fwBlockedPage = `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Not available</title>
<body style="margin:0;min-height:100vh;display:grid;place-items:center;background:#202020;color:#c5c5c5;font:15px system-ui,sans-serif">
<div style="text-align:center"><div style="font-size:20px;color:#fff;margin-bottom:6px">Not available</div>This server can't be reached from your location.</div>`

// Wrap puts the firewall in front of everything the hub serves.
func (f *Firewall) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.RLock()
		rule := f.rule
		f.mu.RUnlock()
		if f.disabled || rule.mode == "off" {
			next.ServeHTTP(w, r)
			return
		}
		v := f.decide(r, rule)
		if v.Via != "local" {
			f.note(v, r.URL.Path)
		}
		if v.Allowed {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.Header.Get("Accept"), "application/json") {
			jsonErr(w, http.StatusForbidden, errors.New("not available from your location"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, fwBlockedPage)
	})
}

func (f *Firewall) note(v fwVerdict, path string) {
	if len(path) > 80 {
		path = path[:80] + "…"
	}
	f.vmu.Lock()
	defer f.vmu.Unlock()
	if !v.Allowed {
		f.blocked[v.Country]++
	}
	x := f.visitors[v.IP]
	if x == nil {
		if len(f.visitors) >= 500 {
			var old string
			for k, o := range f.visitors {
				if old == "" || o.Last.Before(f.visitors[old].Last) {
					old = k
				}
			}
			delete(f.visitors, old)
		}
		x = &FwVisitor{IP: v.IP}
		f.visitors[v.IP] = x
	}
	x.Country, x.Via, x.Allowed, x.Path = v.Country, v.Via, v.Allowed, path
	x.Hits++
	x.Last = f.now()
}

func (f *Firewall) recent(n int) ([]FwVisitor, map[string]int) {
	f.vmu.Lock()
	defer f.vmu.Unlock()
	out := make([]FwVisitor, 0, len(f.visitors))
	for _, v := range f.visitors {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Last.After(out[j].Last) })
	if len(out) > n {
		out = out[:n]
	}
	b := map[string]int{}
	for k, v := range f.blocked {
		b[k] = v
	}
	return out, b
}

// ---------- database download ----------

type geoMeta struct {
	Source   string    `json:"source"`
	Month    string    `json:"month"`
	Updated  time.Time `json:"updated"`
	CFRanges []string  `json:"cfRanges,omitempty"`
}

func (f *Firewall) hasDB() bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.db != nil
}

func (f *Firewall) dbPath() string   { return filepath.Join(f.dir, "country.csv.gz") }
func (f *Firewall) metaPath() string { return filepath.Join(f.dir, "country.json") }

func (f *Firewall) loadDB() {
	var m geoMeta
	if b, err := os.ReadFile(f.metaPath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	if len(m.CFRanges) > 0 {
		if ps, err := parsePrefixes(m.CFRanges); err == nil {
			f.mu.Lock()
			f.cf = ps
			f.mu.Unlock()
		}
	}
	fh, err := os.Open(f.dbPath())
	if err != nil {
		return
	}
	defer fh.Close()
	db, err := parseGeoCSV(fh)
	if err != nil || db.Len() == 0 {
		log.Printf("firewall: country database unreadable: %v", err)
		return
	}
	f.mu.Lock()
	f.db = db
	f.info = GeoInfo{Source: m.Source, Month: m.Month, Ranges: db.Len(), Updated: m.Updated}
	f.mu.Unlock()
}

func parsePrefixes(ss []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range ss {
		p, err := netip.ParsePrefix(strings.TrimSpace(s))
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (f *Firewall) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "S71-Hub/"+version)
	res, err := f.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("%s: HTTP %d", url, res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 512<<20))
}

// UpdateDB downloads the country database (and Cloudflare's current address list).
func (f *Firewall) UpdateDB(ctx context.Context) error {
	f.updMu.Lock()
	defer f.updMu.Unlock()
	now := f.now()
	urls := f.monthURLs(now)
	if f.geoURL != "" {
		urls = []string{f.geoURL}
	}
	var data []byte
	var db *geoDB
	var src string
	var errs []string
	for _, u := range urls {
		b, err := f.get(ctx, u)
		if err == nil {
			db, err = parseGeoCSV(bytes.NewReader(b))
			if err == nil && db.Len() < f.minRows {
				err = fmt.Errorf("%s: only %d address ranges, expected far more", u, db.Len())
			}
		}
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		data, src = b, u
		break
	}
	if data == nil {
		msg := strings.Join(errs, "; ")
		f.mu.Lock()
		f.info.Tried, f.info.Error = now, msg
		f.mu.Unlock()
		return errors.New(msg)
	}
	month := ""
	if m := regexp.MustCompile(`(\d{4}-\d{2})`).FindString(src); m != "" {
		month = m
	}
	meta := geoMeta{Source: src, Month: month, Updated: now}
	// Cloudflare's address list, used to trust its country header. Keep the old list on failure.
	if b, err := f.get(ctx, "https://api.cloudflare.com/client/v4/ips"); err == nil {
		var res struct {
			Success bool
			Result  struct {
				IPv4 []string `json:"ipv4_cidrs"`
				IPv6 []string `json:"ipv6_cidrs"`
			}
		}
		if json.Unmarshal(b, &res) == nil && res.Success && len(res.Result.IPv4) > 5 {
			all := append(res.Result.IPv4, res.Result.IPv6...)
			if ps, err := parsePrefixes(all); err == nil {
				meta.CFRanges = all
				f.mu.Lock()
				f.cf = ps
				f.mu.Unlock()
			}
		}
	}
	// Store it compressed whatever it came as.
	if len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(data)
		_ = zw.Close()
		data = buf.Bytes()
	}
	if err := writeFileAtomic(f.dbPath(), data, 0o644); err != nil {
		return err
	}
	if err := writeFileAtomic(f.metaPath(), mustJSON(meta), 0o644); err != nil {
		return err
	}
	f.mu.Lock()
	f.db = db
	f.info = GeoInfo{Source: src, Month: month, Ranges: db.Len(), Updated: now, Tried: now}
	f.mu.Unlock()
	log.Printf("firewall: country database updated (%d ranges, %s)", db.Len(), src)
	return nil
}

// Run keeps the database fresh while the firewall is on. Nothing is downloaded while it is off.
func (f *Firewall) Run(ctx context.Context) {
	if f.Edge() {
		go f.SyncEdge(ctx)
	}
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		f.mu.RLock()
		on := f.rule.mode != "off" && !f.disabled
		info := f.info
		f.mu.RUnlock()
		now := f.now()
		stale := info.Ranges == 0 || (f.geoURL == "" && info.Month != now.Format("2006-01") && now.Day() >= 3) ||
			(f.geoURL != "" && now.Sub(info.Updated) > 30*24*time.Hour)
		if on && stale && now.Sub(info.Tried) > 12*time.Hour {
			if err := f.UpdateDB(ctx); err != nil {
				log.Printf("firewall: country database update failed: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ---------- Cloudflare ----------

const cfRuleName = "S71 Hub country firewall"

// Edge reports whether the rule should be kept at Cloudflare.
func (f *Firewall) Edge() bool {
	return f.cfToken != "" && f.store.Get().Firewall.Cloudflare
}

func (f *Firewall) setEdge(state, info string) {
	f.edgeMu.Lock()
	f.edge = EdgeStatus{State: state, Info: info, At: f.now()}
	f.edgeMu.Unlock()
}

func (f *Firewall) cfDo(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(mustJSON(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, f.cfAPI+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+f.cfToken)
	req.Header.Set("Content-Type", "application/json")
	res, err := f.hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	var env struct {
		Success bool
		Errors  []struct {
			Code    int
			Message string
		}
		Result json.RawMessage
	}
	_ = json.Unmarshal(b, &env)
	if res.StatusCode == 404 {
		return errNotFound
	}
	if res.StatusCode >= 300 || !env.Success {
		msg := fmt.Sprintf("HTTP %d", res.StatusCode)
		if len(env.Errors) > 0 {
			msg = env.Errors[0].Message
		}
		if res.StatusCode == 401 || res.StatusCode == 403 {
			msg += " (the API token needs Zone → Zone WAF → Edit and Zone → Zone → Read for this domain)"
		}
		return errors.New("Cloudflare: " + msg)
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

var errNotFound = errors.New("not found")

// cfExpression builds the WAF expression for the rule, or "" when nothing should be blocked.
func cfExpression(host string, st FirewallState) string {
	if st.Mode == "off" || len(st.Countries) == 0 {
		return ""
	}
	q := make([]string, len(st.Countries))
	for i, c := range st.Countries {
		q[i] = `"` + c + `"`
	}
	set := "{" + strings.Join(q, " ") + "}"
	expr := fmt.Sprintf(`(http.host eq "%s"`, host)
	if st.Mode == "block" {
		expr += " and ip.src.country in " + set
	} else {
		expr += " and not ip.src.country in " + set
	}
	if len(st.AllowIPs) > 0 {
		expr += " and not ip.src in {" + strings.Join(st.AllowIPs, " ") + "}"
	}
	return expr + ")"
}

// SyncEdge creates, changes or removes the one WAF custom rule the hub owns at Cloudflare.
// Other rules in the zone are left alone.
func (f *Firewall) SyncEdge(ctx context.Context) {
	if f.cfToken == "" {
		f.setEdge("off", "")
		return
	}
	st := f.store.Get().Firewall
	want := f.Edge() && !f.disabled
	if f.cfHost == "" {
		if want {
			f.setEdge("error", "Set the hub's public address (HUB_PUBLIC_URL) so the rule only covers the hub.")
		} else {
			f.setEdge("off", "")
		}
		return
	}
	f.setEdge("pending", "")
	expr := cfExpression(f.cfHost, st)
	if !want {
		expr = ""
	}
	info, err := f.syncEdge(ctx, expr)
	switch {
	case err != nil:
		f.setEdge("error", err.Error())
		log.Printf("firewall: %v", err)
	case expr == "":
		f.setEdge("off", info)
	default:
		f.setEdge("ok", info)
	}
}

// hubZone finds the hub's Cloudflare zone: CLOUDFLARE_ZONE, or the longest suffix of the hub's
// host that is a zone.
func (f *Firewall) hubZone(ctx context.Context) (id, name string, err error) {
	names := []string{f.cfZone}
	if f.cfZone == "" {
		names = nil
		parts := strings.Split(f.cfHost, ".")
		for i := 0; i < len(parts)-1; i++ {
			names = append(names, strings.Join(parts[i:], "."))
		}
	}
	for _, n := range names {
		if n == "" {
			continue
		}
		var zs []struct{ ID, Name string }
		if err := f.cfDo(ctx, "GET", "/zones?name="+n, nil, &zs); err != nil {
			return "", "", err
		}
		if len(zs) > 0 {
			return zs[0].ID, zs[0].Name, nil
		}
	}
	return "", "", fmt.Errorf("Cloudflare: no zone for %s on this account (or the token can't see it)", f.cfHost)
}

func (f *Firewall) syncEdge(ctx context.Context, expr string) (string, error) {
	zoneID, zoneName, err := f.hubZone(ctx)
	if err != nil {
		return "", err
	}
	type rule struct {
		ID          string `json:"id,omitempty"`
		Description string `json:"description"`
		Expression  string `json:"expression"`
		Action      string `json:"action"`
		Enabled     bool   `json:"enabled"`
	}
	var rs struct {
		ID    string
		Rules []rule
	}
	err = f.cfDo(ctx, "GET", "/zones/"+zoneID+"/rulesets/phases/http_request_firewall_custom/entrypoint", nil, &rs)
	if err != nil && !errors.Is(err, errNotFound) {
		return "", err
	}
	var mine *rule
	for i := range rs.Rules {
		if strings.HasPrefix(rs.Rules[i].Description, cfRuleName) {
			mine = &rs.Rules[i]
			break
		}
	}
	nr := rule{Description: cfRuleName + " (managed by RaidPilot; change it in the hub)", Expression: expr, Action: "block", Enabled: true}
	where := "zone " + zoneName
	switch {
	case expr == "" && mine == nil:
		return "no rule at Cloudflare", nil
	case expr == "":
		return "rule removed from " + where, f.cfDo(ctx, "DELETE", "/zones/"+zoneID+"/rulesets/"+rs.ID+"/rules/"+mine.ID, nil, nil)
	case rs.ID == "":
		return "rule added to " + where, f.cfDo(ctx, "POST", "/zones/"+zoneID+"/rulesets", map[string]any{
			"name": "default", "kind": "zone", "phase": "http_request_firewall_custom", "rules": []rule{nr},
		}, nil)
	case mine == nil:
		return "rule added to " + where, f.cfDo(ctx, "POST", "/zones/"+zoneID+"/rulesets/"+rs.ID+"/rules", nr, nil)
	case mine.Expression == expr && mine.Enabled && mine.Action == "block":
		return "rule in place in " + where, nil
	default:
		return "rule updated in " + where, f.cfDo(ctx, "PATCH", "/zones/"+zoneID+"/rulesets/"+rs.ID+"/rules/"+mine.ID, nr, nil)
	}
}

// ---------- API ----------

func (f *Firewall) status(r *http.Request) map[string]any {
	st := f.store.Get().Firewall
	if st.Mode == "" {
		st.Mode = "off"
	}
	f.mu.RLock()
	rule, info := f.rule, f.info
	f.mu.RUnlock()
	f.edgeMu.Lock()
	edge := f.edge
	f.edgeMu.Unlock()
	visitors, blocked := f.recent(40)
	you := f.decide(r, rule)
	return map[string]any{
		"settings": st, "you": you, "db": info, "edge": edge, "disabled": f.disabled,
		"cloudflareToken": f.cfToken != "", "publicHost": f.cfHost,
		"visitors": visitors, "blocked": blocked,
	}
}

func (h *Hub) firewallRoutes(mux *http.ServeMux) { h.registerFirewall(mux, h.api) }

func (h *Hub) registerFirewall(mux *http.ServeMux, api func(func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc) {
	f := h.firewall
	mux.HandleFunc("GET /api/firewall", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, f.status(r))
	}))
	mux.HandleFunc("PUT /api/firewall", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in FirewallState
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		st, pre, err := normalizeFirewall(in)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		rule := fwRule{mode: st.Mode, countries: map[string]bool{}, allow: pre}
		for _, c := range st.Countries {
			rule.countries[c] = true
		}
		if v := f.decide(r, rule); !v.Allowed {
			where := v.Country
			if where == "" {
				where = "an unknown country"
			}
			jsonErr(w, 409, fmt.Errorf("this would lock you out: you are at %s (%s). Allow that country, or add your address to Always allowed", v.IP, where))
			return
		}
		if err := h.store.Update(func(s *State) error { s.Firewall = st; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		f.apply(st)
		log.Printf("firewall: %s set mode %s (%s)", h.cfg.User, st.Mode, strings.Join(st.Countries, " "))
		if f.cfToken != "" {
			go f.SyncEdge(context.Background())
		}
		if st.Mode != "off" && !f.hasDB() {
			go func() { _ = f.UpdateDB(context.Background()) }()
		}
		writeJSON(w, 200, f.status(r))
	}))
	mux.HandleFunc("POST /api/firewall/update", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		if err := f.UpdateDB(ctx); err != nil {
			jsonErr(w, 502, err)
			return
		}
		if f.cfToken != "" {
			f.SyncEdge(ctx)
		}
		writeJSON(w, 200, f.status(r))
	}))
}
