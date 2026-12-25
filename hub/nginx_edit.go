package main

// Changes on the Nginx page (nginx.go). Three things make them safe:
//
//   - Nginx Proxy Manager keeps an entry that nginx refuses, and the site is then gone. The hub
//     puts such a change back at once and says what nginx didn't like.
//   - What an entry was before is kept, so every change and every deletion can be undone.
//   - RaidPilot's own site can't be switched off, deleted or closed from here, and a change to it
//     is put back when RaidPilot doesn't answer at its address any more.
//
// A change that opens something asks for the owner's code first, so that a sign-in somebody else
// got hold of can't.

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func atoiOr(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	return def
}

// ngxIn is what the page sends. What's left out takes the default in a new entry, and stays as it
// is in one there is.
type ngxIn struct {
	Names      *string        `json:"names"`  // "films", or several with commas
	Target     *string        `json:"target"` // 192.168.1.10:7878; for a redirect, where to
	Cert       *string        `json:"cert"`   // a number, "auto", "new" or "none"
	SSL        *bool          `json:"ssl"`
	HTTP2      *bool          `json:"http2"`
	HSTS       *bool          `json:"hsts"`
	HSTSSub    *bool          `json:"hstsSub"`
	Websockets *bool          `json:"websockets"`
	Exploits   *bool          `json:"exploits"`
	Cache      *bool          `json:"cache"`
	Proto      *bool          `json:"proto"` // believe the X-Forwarded-Proto of what's in front
	Guard      *bool          `json:"guard"`
	List       *int           `json:"list"`
	Advanced   *string        `json:"advanced"`
	Locations  *[]ngxLocation `json:"locations"`
	Status     *int           `json:"status"`   // a redirect's number: 301, 302, 307, 308
	KeepPath   *bool          `json:"keepPath"` // a redirect keeps what comes after the name
	Port       *int           `json:"port"`
	TCP        *bool          `json:"tcp"`
	UDP        *bool          `json:"udp"`
	Confirm    string         `json:"confirm"` // the owner's code
}

// ngxLocation is a path that goes somewhere else than the rest of its site.
type ngxLocation struct {
	Path     string `json:"path"`
	Target   string `json:"target"`
	Advanced string `json:"advanced"`
	List     int    `json:"list"`
}

func (d *NginxDefaults) clean() error {
	d.Domain = strings.Trim(strings.ToLower(strings.TrimSpace(d.Domain)), ".")
	if d.Domain != "" && !reHost.MatchString(d.Domain) {
		return ngxBad("the domain should look like example.com")
	}
	d.Host = strings.TrimSpace(d.Host)
	if d.Host != "" && !reNgxHost.MatchString(d.Host) {
		return ngxBad("the server's address should look like 192.168.1.10")
	}
	if d.Cert != "auto" && d.Cert != "new" && d.Cert != "none" && atoiOr(d.Cert, 0) < 1 {
		d.Cert = "auto"
	}
	d.HSTS = d.HSTS && d.SSL
	d.HSTSSub = d.HSTSSub && d.HSTS
	d.Advanced = strings.TrimSpace(d.Advanced)
	if t, _ := cutGate(d.Advanced); t != "" {
		return ngxBad("leave RaidPilot's own text out: \"Behind RaidPilot's sign-in\" puts it in by itself, with a key for each site")
	}
	return nil
}

// ---------------------------------------------------------------- the gateway's text

var reGateText = regexp.MustCompile(`(?s)[ \t]*# (?:RaidPilot|S71 Hub) gateway for .*?# end of the (?:RaidPilot|S71 Hub) gateway[^\n]*\n?`)

// cutGate takes the gateway's text out of a site's own.
func cutGate(s string) (text, rest string) {
	text = strings.Join(reGateText.FindAllString(s, -1), "")
	if text == "" {
		return "", s
	}
	return text, strings.TrimSpace(reGateText.ReplaceAllString(s, ""))
}

func (g *Gateway) addresses() (hub, local string) {
	if g == nil {
		return "", ""
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.st.HubURL, g.st.Local
}

// siteFor is the gateway's site that has one of these names.
func (g *Gateway) siteFor(names []string) (GateSite, bool) {
	if g == nil {
		return GateSite{}, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.st.Sites {
		if slices.Contains(names, hostOnly(s.Host)) {
			return s, true
		}
	}
	return GateSite{}, false
}

func (g *Gateway) npmText(s GateSite) string {
	_, local := g.addresses()
	return gateNPM(s, local)
}

// put adds a site to the gateway, or changes the one with its number. It's for the Nginx page,
// which asks for the owner's code itself where one is needed.
func (g *Gateway) put(in GateSite) (GateSite, error) {
	hub, local := g.addresses()
	if !g.enabled() || hub == "" || local == "" {
		return in, ngxBad("RaidPilot's sign-in for other sites isn't set up yet: enter its two addresses under Settings → Gateway first")
	}
	var out GateSite
	err := g.update(func(st *GatewayState) error {
		s, err := checkGateSite(in, st.HubURL, st.Sites)
		if err != nil {
			return &ngxErr{code: 400, msg: err.Error()}
		}
		if i := slices.IndexFunc(st.Sites, func(o GateSite) bool { return in.ID != "" && o.ID == in.ID }); i >= 0 {
			s.Key = st.Sites[i].Key
			st.Sites[i] = s
		} else {
			if len(st.Sites) >= gateMaxSites {
				return ngxBad("the gateway has %d sites already: remove one under Settings → Gateway first", gateMaxSites)
			}
			s.ID, s.Key = randHex(4), randHex(32)
			st.Sites = append(st.Sites, s)
		}
		out = s
		return nil
	})
	return out, err
}

func (g *Gateway) drop(id string) {
	_ = g.update(func(st *GatewayState) error {
		st.Sites = slices.DeleteFunc(st.Sites, func(o GateSite) bool { return o.ID == id })
		return nil
	})
	g.h.auth.CloseGates(id, "")
}

// ---------------------------------------------------------------- one change

// ngxChange is a change by one person at one moment.
type ngxChange struct {
	n    *Nginx
	r    *http.Request
	who  string
	code string
	own  []string // RaidPilot's own names
	ok   bool     // the code was right
}

func (n *Nginx) change(r *http.Request, s *Session, code string) *ngxChange {
	return &ngxChange{n: n, r: r.Clone(context.WithoutCancel(r.Context())), who: who(s), code: code, own: n.ownNames(r)}
}

// ownNames are the names RaidPilot itself is opened at.
func (n *Nginx) ownNames(r *http.Request) []string {
	out := []string{}
	hub, _ := n.h.gateway.addresses()
	for _, u := range []string{hub, env("HUB_PUBLIC_URL", ""), "https://" + r.Host} {
		if p, err := url.Parse(u); err == nil && reHost.MatchString(strings.ToLower(p.Hostname())) && !reNgxIP.MatchString(p.Hostname()) {
			if s := strings.ToLower(p.Hostname()); !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// confirm asks for the owner's code, once for each change.
func (c *ngxChange) confirm(why string) error {
	if c.ok {
		return nil
	}
	if strings.TrimSpace(c.code) == "" {
		return &ngxErr{code: http.StatusPreconditionRequired, msg: "this needs your code", why: why}
	}
	if err := c.n.h.checkCode(c.r, c.code); err != nil {
		return &ngxErr{code: http.StatusForbidden, msg: err.Error()}
	}
	c.ok = true
	return nil
}

func (c *ngxChange) ours(names []string) bool {
	return slices.ContainsFunc(names, func(s string) bool { return slices.Contains(c.own, s) })
}

// home says whether a site goes to RaidPilot, under a name RaidPilot may not know as its own.
func (c *ngxChange) home(r ngxRow) bool {
	_, local := c.n.h.gateway.addresses()
	at := fmt.Sprintf("%s:%d", r.str("forward_host"), r.num("forward_port"))
	return r.num("forward_port") > 0 && (at == strings.TrimPrefix(local, "http://") || at == c.r.Host)
}

// reaches says whether the hub gets to Nginx Proxy Manager itself through this site.
func (c *ngxChange) reaches(names []string) bool {
	u, err := url.Parse(c.n.h.store.Get().Nginx.URL)
	return err == nil && slices.Contains(names, strings.ToLower(u.Hostname()))
}

// ngxWant is how an entry should be.
type ngxWant struct {
	f       map[string]any // its fields, without the gateway's text
	guard   bool
	gate    *GateSite // the gateway's settings for it, when they're known: from an undo
	newCert bool      // ask for a certificate first
}

func setIf[T any](f map[string]any, k string, v *T, def T, fresh bool) {
	if v != nil {
		f[k] = *v
	} else if fresh {
		f[k] = def
	}
}

// want works out the fields from what the page sent, on top of cur (nil for a new entry).
func (c *ngxChange) want(ctx context.Context, k ngxKind, cur ngxRow, in ngxIn) (ngxWant, error) {
	n, d := c.n, c.n.defaults()
	w, fresh := ngxWant{f: map[string]any{}}, cur == nil
	if !fresh {
		w.f = n.fieldsOf(k, cur)
		text, _ := cutGate(cur.str("advanced_config"))
		w.guard = text != ""
	}
	has := func(f string) bool { return slices.Contains(k.fields, f) }
	names := ngxRow(cur).names()

	if has("domain_names") && (in.Names != nil || fresh) {
		l, err := ngxNames(typed(in.Names), d.Domain)
		if err != nil {
			return w, err
		}
		names, w.f["domain_names"] = l, l
	}
	if in.Target != nil || fresh {
		if err := c.target(ctx, k, w.f, strings.TrimSpace(typed(in.Target)), d); err != nil {
			return w, err
		}
	}
	switch k.id {
	case "sites":
		setIf(w.f, "allow_websocket_upgrade", in.Websockets, d.Websockets, fresh)
		setIf(w.f, "block_exploits", in.Exploits, d.Exploits, fresh)
		setIf(w.f, "caching_enabled", in.Cache, d.Cache, fresh)
		setIf(w.f, "access_list_id", in.List, d.List, fresh)
		if in.Proto != nil && (*in.Proto || !fresh) {
			w.f["trust_forwarded_proto"] = *in.Proto
		}
		if in.Guard != nil {
			w.guard = *in.Guard
		} else if fresh {
			w.guard = d.Guard && !c.ours(names)
		}
		if in.Locations != nil {
			l, err := c.locations(ctx, *in.Locations, d)
			if err != nil {
				return w, err
			}
			if !samePaths(w.f["locations"], l) {
				w.f["locations"] = l
			}
		}
		if w.f["locations"] == nil {
			w.f["locations"] = []any{}
		}
	case "redirects":
		setIf(w.f, "block_exploits", in.Exploits, d.Exploits, fresh)
		setIf(w.f, "preserve_path", in.KeepPath, true, fresh)
		setIf(w.f, "forward_http_code", in.Status, 301, fresh)
		if s := toInt(w.f["forward_http_code"]); !slices.Contains([]int{300, 301, 302, 303, 307, 308}, s) {
			return w, ngxBad("%d isn't a kind of redirect", s)
		}
	case "ports":
		setIf(w.f, "incoming_port", in.Port, 0, fresh)
		setIf(w.f, "tcp_forwarding", in.TCP, true, fresh)
		setIf(w.f, "udp_forwarding", in.UDP, false, fresh)
		if p := toInt(w.f["incoming_port"]); p < 1 || p > 65535 {
			return w, ngxBad("enter the port that opens, from 1 to 65535")
		} else if p == 80 || p == 81 || p == 443 {
			return w, ngxBad("port %d is nginx's own", p)
		}
		if w.f["tcp_forwarding"] != true && w.f["udp_forwarding"] != true {
			return w, ngxBad("choose TCP, UDP or both")
		}
	}
	if has("advanced_config") {
		if in.Advanced != nil {
			t, rest := cutGate(*in.Advanced)
			w.f["advanced_config"] = strings.TrimSpace(rest)
			w.guard = w.guard || t != "" && k.id == "sites"
		} else if fresh {
			w.f["advanced_config"] = map[bool]string{true: d.Advanced}[k.id == "sites"]
		}
	}
	if has("ssl_forced") {
		setIf(w.f, "ssl_forced", in.SSL, d.SSL, fresh)
		setIf(w.f, "http2_support", in.HTTP2, d.HTTP2, fresh)
		setIf(w.f, "hsts_enabled", in.HSTS, d.HSTS, fresh)
		setIf(w.f, "hsts_subdomains", in.HSTSSub, d.HSTSSub, fresh)
	}
	if err := c.cert(ctx, k, &w, names, in, d, fresh); err != nil {
		return w, err
	}
	return w, nil
}

// cert picks the certificate. "auto" is one there is that's good for all the names, or a new one.
func (c *ngxChange) cert(ctx context.Context, k ngxKind, w *ngxWant, names []string, in ngxIn, d NginxDefaults, fresh bool) error {
	pick := "none"
	switch {
	case in.Cert != nil:
		pick = *in.Cert
	case fresh && k.id != "ports":
		pick = d.Cert
	case !fresh && in.Names != nil && toInt(w.f["certificate_id"]) > 0: // is it still good for the new names?
		pick = fmt.Sprint(toInt(w.f["certificate_id"]))
	case !fresh:
		return nil
	}
	switch pick {
	case "none", "0", "":
		w.f["certificate_id"] = 0
		return nil
	case "new":
		w.newCert = true
		return nil
	}
	certs, err := c.n.certs(ctx)
	if err != nil {
		return err
	}
	if id := atoiOr(pick, 0); id > 0 {
		i := slices.IndexFunc(certs, func(x ngxCert) bool { return x.ID == id })
		// one that was chosen for this very site is taken, whatever it says: it may be behind something else
		if i >= 0 && (in.Cert != nil || k.id == "ports" || certs[i].coversAll(names)) {
			w.f["certificate_id"] = id
			return nil
		}
		if i < 0 && in.Cert != nil {
			return ngxBad("that certificate isn't there any more: choose another")
		}
	}
	best := ngxCert{}
	for _, x := range certs {
		if x.coversAll(names) && x.until().After(time.Now()) && (best.ID == 0 || x.until().After(best.until())) {
			best = x
		}
	}
	if best.ID != 0 {
		w.f["certificate_id"] = best.ID
		return nil
	}
	w.newCert = true
	return nil
}

func typed(p *string) (v string) {
	if p != nil {
		v = *p
	}
	return v
}

func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	return 0
}

var (
	reNgxHost = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9._-]*[A-Za-z0-9_])?$|^\[[0-9a-fA-F:]+\]$`)
	reNgxPath = regexp.MustCompile(`^/[^\s;{}"'#\\]*$`)
)

// ngxAim is where something goes.
type ngxAim struct {
	scheme, host, path string
	port               int
	told               bool // http or https was typed
}

// aim reads "192.168.1.10:7878", "https://nas:5001", or a port alone, which is on the usual server.
func aim(s string, d NginxDefaults) (a ngxAim, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return a, ngxBad("enter where it goes, like 192.168.1.10:7878")
	}
	if rest, ok := strings.CutPrefix(s, "https://"); ok {
		a.scheme, a.told, s = "https", true, rest
	} else if rest, ok := strings.CutPrefix(s, "http://"); ok {
		a.scheme, a.told, s = "http", true, rest
	} else if strings.Contains(s, "://") {
		return a, ngxBad("it can only go to an http or https address")
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s, a.path = s[:i], strings.TrimSuffix(s[i:], "/")
	}
	if p := atoiOr(strings.TrimPrefix(s, ":"), 0); p > 0 {
		if d.Host == "" {
			return a, ngxBad("write the server's address in front, like 192.168.1.10:%d, or enter your server under Defaults", p)
		}
		s = d.Host + ":" + strconv.Itoa(p)
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		a.host, a.port = h, atoiOr(p, -1)
		if strings.Contains(h, ":") {
			a.host = "[" + h + "]"
		}
	} else {
		a.host, a.port = s, map[bool]int{true: 443, false: 80}[a.scheme == "https"]
	}
	if a.port < 1 || a.port > 65535 {
		return a, ngxBad("%q has no port that exists: it should look like 192.168.1.10:7878", s)
	}
	if !reNgxHost.MatchString(a.host) || a.path != "" && !reNgxPath.MatchString(a.path) {
		return a, ngxBad("%q isn't an address nginx can go to: it should look like 192.168.1.10:7878", s)
	}
	return a, nil
}

// speaks finds out whether something talks http or https, so that nobody has to know.
func speaks(ctx context.Context, a ngxAim) (scheme string, answers bool) {
	ctx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	addr := net.JoinHostPort(strings.Trim(a.host, "[]"), strconv.Itoa(a.port))
	var nd net.Dialer
	conn, err := nd.DialContext(ctx, "tcp", addr)
	if err != nil {
		return map[bool]string{true: "https", false: "http"}[a.port == 443 || a.port == 8443], false
	}
	defer conn.Close()
	t := tls.Client(conn, &tls.Config{InsecureSkipVerify: true}) // only to see what it speaks: nothing is sent
	if err := t.HandshakeContext(ctx); err == nil || strings.Contains(err.Error(), "remote error: tls") || strings.Contains(err.Error(), "protocol version") {
		return "https", true // also when it's too old, or wants a certificate from its visitors
	}
	return "http", true
}

// target fills in where an entry goes.
func (c *ngxChange) target(ctx context.Context, k ngxKind, f map[string]any, s string, d NginxDefaults) error {
	if k.id == "closed" {
		return nil
	}
	if k.id == "redirects" {
		scheme := "auto"
		for _, x := range []string{"https", "http"} {
			if rest, ok := strings.CutPrefix(s, x+"://"); ok {
				scheme, s = x, rest
			}
		}
		s = strings.TrimSuffix(s, "/")
		host, _, _ := strings.Cut(s, "/")
		if !reNgxHost.MatchString(hostOnly(host)) || !strings.Contains(host, ".") || strings.ContainsAny(s, " ;{}\"'#\\$") {
			return ngxBad("enter where it sends people, like www.example.com")
		}
		f["forward_scheme"], f["forward_domain_name"] = scheme, s
		return nil
	}
	a, err := aim(s, d)
	if err != nil {
		return err
	}
	if k.id == "ports" {
		if a.told || a.path != "" || !strings.Contains(s, ":") && atoiOr(s, 0) == 0 {
			return ngxBad("a port goes to an address and a port, like 192.168.1.10:25565")
		}
		f["forwarding_host"], f["forwarding_port"] = strings.Trim(a.host, "[]"), a.port
		return nil
	}
	if !a.told {
		a.scheme, _ = speaks(ctx, a)
	}
	f["forward_scheme"], f["forward_host"], f["forward_port"] = a.scheme, a.host+a.path, a.port
	return nil
}

func (c *ngxChange) locations(ctx context.Context, in []ngxLocation, d NginxDefaults) ([]any, error) {
	out := []any{}
	for _, l := range in {
		l.Path = strings.TrimSpace(l.Path)
		if l.Path == "" && strings.TrimSpace(l.Target) == "" {
			continue
		}
		if !strings.HasPrefix(l.Path, "/") && !strings.HasPrefix(l.Path, "=") && !strings.HasPrefix(l.Path, "~") && !strings.HasPrefix(l.Path, "^~") {
			l.Path = "/" + l.Path
		}
		if strings.HasPrefix(l.Path, gateReserved) {
			return nil, ngxBad("%s is RaidPilot's own", l.Path)
		}
		a, err := aim(l.Target, d)
		if err != nil {
			return nil, err
		}
		if !a.told {
			a.scheme, _ = speaks(ctx, a)
		}
		m := map[string]any{"path": l.Path, "forward_scheme": a.scheme, "forward_host": a.host, "forward_port": a.port, "advanced_config": strings.TrimSpace(l.Advanced)}
		if a.path != "" {
			m["forward_path"] = a.path
		}
		if l.List > 0 {
			m["access_list_id"] = l.List
		}
		out = append(out, m)
	}
	return out, nil
}

// fieldsOf is an entry as the hub would write it, without the gateway's text.
func (n *Nginx) fieldsOf(k ngxKind, r ngxRow) map[string]any {
	f := map[string]any{}
	for _, x := range k.fields {
		if v, ok := r[x]; ok && v != nil {
			f[x] = v
		}
	}
	if _, ok := f["advanced_config"]; ok {
		_, f["advanced_config"] = cutGate(r.str("advanced_config"))
	}
	if k.id == "sites" && f["locations"] == nil {
		f["locations"] = []any{}
	}
	return f
}

// plain gives a value the types it'd have coming from JSON, so that two can be compared.
func plain(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// same compares a field, taking 0 and 1 for the switches they stand for.
func same(a, b any) bool {
	a, b = plain(a), plain(b)
	if x, ok := a.(bool); ok {
		if y, ok := b.(float64); ok {
			return x == (y != 0)
		}
	}
	if y, ok := b.(bool); ok {
		if x, ok := a.(float64); ok {
			return y == (x != 0)
		}
	}
	return reflect.DeepEqual(a, b)
}

func (n *Nginx) one(ctx context.Context, k ngxKind, id int) (ngxRow, error) {
	if id < 1 {
		return nil, &ngxErr{code: 404, msg: "no such " + k.what}
	}
	var r ngxRow
	err := n.call(ctx, "GET", fmt.Sprintf("%s/%d", k.path, id), nil, &r)
	var e *ngxErr
	if errors.As(err, &e) && e.code == 404 {
		return nil, &ngxErr{code: 404, msg: "this " + k.what + " isn't there any more"}
	}
	return r, err
}

// save adds an entry (id 0) or changes one.
func (c *ngxChange) save(ctx context.Context, k ngxKind, id int, in ngxIn) (any, error) {
	var cur ngxRow
	if id != 0 {
		r, err := c.n.one(ctx, k, id)
		if err != nil {
			return nil, err
		}
		cur = r
	}
	w, err := c.want(ctx, k, cur, in)
	if err != nil {
		return nil, err
	}
	row, err := c.apply(ctx, k, cur, w, "changed")
	if err != nil {
		return nil, err
	}
	return c.n.shown(k, row, c.own), nil
}

// allowed refuses what would lock somebody out, and asks for the code for what opens something.
func (c *ngxChange) allowed(k ngxKind, cur ngxRow, w ngxWant) error {
	names := ngxRow(plain(w.f).(map[string]any)).names()
	if k.id == "sites" && w.guard {
		if len(names) != 1 {
			return ngxBad("RaidPilot's sign-in works for one name at a time: give each name a site of its own")
		}
		if strings.HasPrefix(names[0], "*.") {
			return ngxBad("RaidPilot's sign-in needs a full name, not one with *")
		}
		if c.ours(names) {
			return ngxBad("this is RaidPilot's own site: it has this sign-in already")
		}
		if c.reaches(names) {
			return ngxBad("RaidPilot reaches Nginx Proxy Manager through this name, so it would lock itself out: connect it by its address at home first, like http://192.168.1.10:81")
		}
		if toInt(w.f["certificate_id"]) == 0 && !w.newCert {
			return ngxBad("RaidPilot's sign-in needs https: give the site a certificate")
		}
	}
	if cur == nil {
		if s, _ := w.f["advanced_config"].(string); s != "" && s != c.n.defaults().Advanced || len(textsOf(w.f["locations"])) > 0 {
			if err := c.confirm("Text for nginx can open anything on the server."); err != nil {
				return err
			}
		}
		return c.exposes(k, w)
	}
	was, _ := cutGate(cur.str("advanced_config"))
	before := c.n.fieldsOf(k, cur)
	if c.ours(cur.names()) {
		for _, s := range cur.names() {
			if slices.Contains(c.own, s) && !slices.Contains(names, s) {
				return ngxBad("%s is where RaidPilot itself is opened: it has to stay", s)
			}
		}
		if toInt(w.f["access_list_id"]) != 0 && !same(before["access_list_id"], w.f["access_list_id"]) {
			return ngxBad("an access list on RaidPilot's own site could keep you out of it. Do that in Nginx Proxy Manager itself")
		}
		if err := c.confirm("This is RaidPilot's own site."); err != nil {
			return err
		}
	} else if c.home(cur) {
		if err := c.confirm("This site goes to RaidPilot itself."); err != nil {
			return err
		}
	}
	if was != "" && !w.guard {
		return c.confirm("The site is then open to anybody who knows its name, without RaidPilot's sign-in.")
	}
	if toInt(before["access_list_id"]) != 0 && !same(before["access_list_id"], w.f["access_list_id"]) && !w.guard {
		return c.confirm("Without this access list the site may be open to anybody who knows its name.")
	}
	if !same(before["advanced_config"], w.f["advanced_config"]) || !same(textsOf(before["locations"]), textsOf(w.f["locations"])) {
		return c.confirm("Text for nginx can open anything on the server.")
	}
	paths := !same(before["locations"], w.f["locations"])
	if paths && slices.ContainsFunc(pathsOf(before["locations"]), func(p ngxRow) bool { return p.num("access_list_id") > 0 }) && !w.guard {
		return c.confirm("A path of this site has an access list. Without it, the path may be open to anybody.")
	}
	if paths || !same(before["forward_host"], w.f["forward_host"]) || !same(before["forward_port"], w.f["forward_port"]) {
		return c.exposes(k, w)
	}
	return nil
}

// pathsOf are a site's paths that go somewhere else.
func pathsOf(v any) []ngxRow {
	out := []ngxRow{}
	l, _ := plain(v).([]any)
	for _, x := range l {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// textsOf are the nginx texts of a site's paths.
func textsOf(v any) []string {
	out := []string{}
	for _, p := range pathsOf(v) {
		if s := p.str("advanced_config"); s != "" {
			out = append(out, p.str("path")+" "+s)
		}
	}
	return out
}

// samePaths compares paths by what they do, whatever else Nginx Proxy Manager keeps with them.
func samePaths(a, b any) bool {
	short := func(v any) (out []string) {
		for _, p := range pathsOf(v) {
			out = append(out, fmt.Sprintf("%q %q %q %d %q %q %d", p.str("path"), p.str("forward_scheme"), p.str("forward_host"), p.num("forward_port"), p.str("forward_path"), strings.TrimSpace(p.str("advanced_config")), p.num("access_list_id")))
		}
		return out
	}
	return slices.Equal(short(a), short(b))
}

// exposes asks for the code when a site would show the pages that run the server to the internet.
func (c *ngxChange) exposes(k ngxKind, w ngxWant) error {
	if w.guard || k.id != "sites" && k.id != "ports" {
		return nil
	}
	f := ngxRow(plain(w.f).(map[string]any))
	at := func(host string, port int) bool {
		for _, x := range []struct{ base, def string }{{unraidHome(), "80"}, {c.n.h.store.Get().Nginx.URL, "80"}} {
			u, err := url.Parse(x.base)
			if err != nil || u.Host == "" {
				continue
			}
			p := cmp.Or(u.Port(), map[bool]string{true: "443", false: x.def}[u.Scheme == "https"])
			if strings.EqualFold(u.Hostname(), host) && (p == strconv.Itoa(port) || x.base == unraidHome() && port == 443) {
				return true
			}
		}
		return false
	}
	host, port := f.str("forward_host"), f.num("forward_port")
	if k.id == "ports" {
		host, port = f.str("forwarding_host"), f.num("forwarding_port")
		if port == 22 || port == 445 || port == 139 {
			return c.confirm("This opens the server's terminal or its files to the internet.")
		}
	}
	host, _, _ = strings.Cut(host, "/")
	if at(host, port) || slices.ContainsFunc(pathsOf(w.f["locations"]), func(p ngxRow) bool { return at(p.str("forward_host"), p.num("forward_port")) }) {
		return c.confirm("This page runs the server. Without RaidPilot's sign-in, anybody on the internet can try passwords on it.")
	}
	return nil
}

// apply writes an entry the way it's wanted. cur is how it is now, nil for a new one.
func (c *ngxChange) apply(ctx context.Context, k ngxKind, cur ngxRow, w ngxWant, what string) (ngxRow, error) {
	n := c.n
	if err := c.allowed(k, cur, w); err != nil {
		return nil, err
	}
	names := ngxRow(plain(w.f).(map[string]any)).names()
	if w.guard {
		ids := []int{toInt(w.f["access_list_id"])}
		for _, p := range pathsOf(w.f["locations"]) {
			ids = append(ids, p.num("access_list_id"))
		}
		if err := c.listFits(ctx, ids); err != nil {
			return nil, err
		}
	}
	if w.newCert {
		crt, err := n.newCert(ctx, names, nil)
		if err != nil {
			return nil, err
		}
		w.f["certificate_id"] = crt.ID
	}
	if v, ok := w.f["ssl_forced"]; ok && toInt(w.f["certificate_id"]) == 0 && v == true { // it does this too, without saying
		w.f["ssl_forced"], w.f["http2_support"], w.f["hsts_enabled"], w.f["hsts_subdomains"] = false, false, false, false
	}

	// the gateway knows the site first, so that it's never open in between
	send := maps.Clone(w.f)
	undoGate := func() {}
	if w.guard {
		site, back, err := c.gateFor(cur, names[0], w)
		if err != nil {
			return nil, err
		}
		undoGate = back
		if site.Kind == "unraid" {
			send["allow_websocket_upgrade"], send["block_exploits"], send["caching_enabled"] = true, false, false
		}
		send["advanced_config"] = strings.TrimSpace(n.h.gateway.npmText(site) + "\n" + ngxRow(w.f).str("advanced_config"))
	}

	var row ngxRow
	if cur == nil {
		err := n.call(ctx, "POST", k.path, send, &row)
		if err != nil {
			if told(err) {
				undoGate()
			}
			return nil, err
		}
		if row, err = n.one(ctx, k, row.num("id")); err != nil { // the answer came before nginx was asked
			return nil, err
		}
		if why, off := row.offline(); off {
			_ = n.call(ctx, "DELETE", fmt.Sprintf("%s/%d", k.path, row.num("id")), nil, nil)
			undoGate()
			return nil, ngxBad("nginx didn't accept it, so nothing was added: %s", why)
		}
		L.Infof("nginx", "%s added %s", c.who, k.called(row))
		return row, nil
	}

	id, was := cur.num("id"), map[string]any{}
	for f, v := range send {
		if same(cur[f], v) || cur[f] == nil && same(v, []any{}) {
			delete(send, f)
			continue
		}
		if o, ok := cur[f]; ok {
			was[f] = o
			if o == nil && f == "locations" {
				was[f] = []any{}
			}
		}
	}
	if len(send) == 0 {
		return cur, nil
	}
	_, offBefore := cur.offline()
	mine := ""
	if l := cur.names(); len(l) > 0 && (c.ours(l) || c.home(cur)) {
		s := l[max(0, slices.IndexFunc(l, func(s string) bool { return slices.Contains(c.own, s) }))]
		if n.hubAnswers(ctx, s) {
			mine = s
		}
	}
	path := fmt.Sprintf("%s/%d", k.path, id)
	putBack := func() {
		if err := n.call(ctx, "PUT", path, was, nil); err != nil {
			L.Errorf("nginx", "couldn't put %s back as it was: %v", cur.title(k), err)
		}
		undoGate()
	}
	err := n.call(ctx, "PUT", path, send, nil)
	if err == nil {
		row, err = n.one(ctx, k, id)
	}
	if err != nil {
		if told(err) {
			undoGate()
		}
		return nil, err
	}
	if why, off := row.offline(); off && !offBefore {
		putBack()
		return nil, ngxBad("nginx didn't accept it, so everything is as it was: %s", why)
	}
	if mine != "" && !n.stillThere(ctx, mine) {
		putBack()
		return nil, ngxBad("RaidPilot didn't answer at %s any more after this change, so everything is as it was", mine)
	}
	n.remember(c, k, cur, slices.Sorted(maps.Keys(send)), what)
	L.Infof("nginx", "%s %s %s (%s)", c.who, what, k.called(row), strings.Join(slices.Sorted(maps.Keys(send)), ", "))
	return row, nil
}

// told says whether Nginx Proxy Manager answered that it won't do something. With no answer at all,
// it may have done it.
func told(err error) bool {
	var e *ngxErr
	return errors.As(err, &e) && e.code < 500
}

// stillThere gives nginx a few seconds to take a change before RaidPilot counts as gone.
func (n *Nginx) stillThere(ctx context.Context, name string) bool {
	for range 4 {
		if n.hubAnswers(ctx, name) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
	return false
}

// hubAnswers says whether RaidPilot is there at one of its own names.
func (n *Nginx) hubAnswers(ctx context.Context, name string) bool {
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+name+"/healthz", nil)
	if err != nil {
		return false
	}
	res, err := n.client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 16))
	return res.StatusCode == 200 && strings.TrimSpace(string(b)) == "ok"
}

// listFits refuses an access list that would let people past the hub's sign-in.
func (c *ngxChange) listFits(ctx context.Context, ids []int) error {
	if slices.Max(ids) == 0 {
		return nil
	}
	l, err := c.n.lists(ctx)
	if err != nil {
		return err
	}
	for _, x := range l {
		if x.Any && slices.Contains(ids, x.ID) {
			return ngxBad("the access list %q lets people in who meet any one of its rules, and so past RaidPilot's sign-in. Take the list off, or make it ask for all of them", x.Name)
		}
	}
	return nil
}

// gateFor makes sure the gateway knows a site, and says how to take that back.
func (c *ngxChange) gateFor(cur ngxRow, name string, w ngxWant) (GateSite, func(), error) {
	g := c.n.h.gateway
	if s, ok := g.siteFor([]string{name}); ok {
		return s, func() {}, nil
	}
	if s, ok := g.siteFor(cur.names()); ok { // its name changes; how it's protected stays
		old := s
		s.Host = name
		if s.Label == hostOnly(old.Host) {
			s.Label = ""
		}
		s, err := g.put(s)
		if err != nil {
			return s, nil, err
		}
		g.h.auth.CloseGates(s.ID, "")
		return s, func() { _, _ = g.put(old) }, nil
	}
	f := ngxRow(plain(w.f).(map[string]any))
	if u, err := url.Parse(unraidHome()); err == nil && u.Host != "" && f.str("forward_host") == u.Hostname() && strconv.Itoa(f.num("forward_port")) == cmp.Or(u.Port(), map[bool]string{true: "443", false: "80"}[u.Scheme == "https"]) {
		return GateSite{}, nil, ngxBad("these are Unraid's own pages, which need more than a sign-in in front: add them under Settings → Gateway → Add Unraid's own pages. Then switch this on here")
	}
	label, _, _ := strings.Cut(name, ".")
	s := GateSite{Label: strings.ToUpper(label[:1]) + label[1:], Minutes: 480}
	if w.gate != nil {
		s = *w.gate
	}
	s.ID, s.Host = "", name
	s, err := g.put(s)
	return s, func() { g.drop(s.ID) }, err
}

// turn switches an entry on or off.
func (c *ngxChange) turn(ctx context.Context, k ngxKind, id int, on bool) (any, error) {
	cur, err := c.n.one(ctx, k, id)
	if err != nil {
		return nil, err
	}
	if cur.yes("enabled") == on {
		return c.n.shown(k, cur, c.own), nil
	}
	if !on {
		if err := c.closing(cur, "switch it off"); err != nil {
			return nil, err
		}
	} else if text, _ := cutGate(cur.str("advanced_config")); text == "" {
		if err := c.exposes(k, ngxWant{f: c.n.fieldsOf(k, cur)}); err != nil {
			return nil, err
		}
	}
	verb := map[bool]string{true: "enable", false: "disable"}
	path := fmt.Sprintf("%s/%d/", k.path, id)
	if err := c.n.call(ctx, "POST", path+verb[on], nil, nil); err != nil {
		return nil, err
	}
	row, err := c.n.one(ctx, k, id)
	if err != nil {
		return nil, err
	}
	if why, off := row.offline(); on && off {
		_ = c.n.call(ctx, "POST", path+verb[false], nil, nil)
		return nil, ngxBad("nginx didn't accept it, so it's off again: %s", why)
	}
	L.Infof("nginx", "%s switched %s %s", c.who, k.called(cur), map[bool]string{true: "on", false: "off"}[on])
	return c.n.shown(k, row, c.own), nil
}

// closing refuses to take away the way to RaidPilot itself.
func (c *ngxChange) closing(cur ngxRow, what string) error {
	if c.ours(cur.names()) {
		return ngxBad("this is how you open RaidPilot from outside, so it can't %s", what)
	}
	if c.reaches(cur.names()) {
		return ngxBad("RaidPilot reaches Nginx Proxy Manager through this site: connect it by its address at home first, like http://192.168.1.10:81")
	}
	if c.home(cur) {
		return c.confirm("This site goes to RaidPilot itself. If it's how you open RaidPilot from outside, that stops working.")
	}
	return nil
}

func (c *ngxChange) remove(ctx context.Context, k ngxKind, id int) (any, error) {
	cur, err := c.n.one(ctx, k, id)
	if err != nil {
		return nil, err
	}
	if err := c.closing(cur, "delete it"); err != nil {
		return nil, err
	}
	if err := c.n.call(ctx, "DELETE", fmt.Sprintf("%s/%d", k.path, id), nil, nil); err != nil {
		return nil, err
	}
	u := c.n.remember(c, k, cur, nil, "deleted")
	if text, _ := cutGate(cur.str("advanced_config")); text != "" {
		if s, ok := c.n.h.gateway.siteFor(cur.names()); ok {
			c.n.h.gateway.drop(s.ID) // its settings are in what's kept for undoing
		}
	}
	L.Warnf("nginx", "%s deleted %s", c.who, k.called(cur))
	return map[string]any{"undo": u}, nil
}

// guard puts the gateway's text into the site with this name, or again into every site where it's
// old: after the gateway's addresses or a site's settings changed.
func (c *ngxChange) guard(ctx context.Context, host string) (any, error) {
	k := ngxKinds[0]
	rows, err := c.n.rows(ctx, k)
	if err != nil {
		return nil, err
	}
	host = hostOnly(strings.ToLower(strings.TrimSpace(host)))
	done := []string{}
	for _, r := range rows {
		names := r.names()
		text, _ := cutGate(r.str("advanced_config"))
		site, known := c.n.h.gateway.siteFor(names)
		if host != "" && !slices.Contains(names, host) || !known || host == "" && (text == "" || strings.TrimSpace(text) == strings.TrimSpace(c.n.h.gateway.npmText(site))) {
			continue
		}
		if _, err := c.apply(ctx, k, r, ngxWant{f: c.n.fieldsOf(k, r), guard: true}, "changed"); err != nil {
			return nil, fmt.Errorf("%s: %w", r.title(k), err)
		}
		done = append(done, r.title(k))
	}
	if host != "" && len(done) == 0 {
		return nil, ngxBad("Nginx Proxy Manager has no site named %s yet: add it on the Nginx page, with \"Behind RaidPilot's sign-in\" on", host)
	}
	return map[string]any{"sites": done}, nil
}

// ---------------------------------------------------------------- undo

// ngxUndo is how an entry was before a change.
type ngxUndo struct {
	ID      string         `json:"id"`
	At      time.Time      `json:"at"`
	Kind    string         `json:"kind"`
	What    string         `json:"what"` // changed or deleted
	Title   string         `json:"title"`
	By      string         `json:"by"`
	Host    int            `json:"host"` // the entry's number
	Changed []string       `json:"changed,omitempty"`
	Fields  map[string]any `json:"fields"` // without the gateway's text, which holds a key
	Guard   bool           `json:"guard,omitempty"`
	Gate    *GateSite      `json:"gate,omitempty"` // without its key
	Enabled bool           `json:"enabled"`
}

const ngxUndoMax = 100

func (n *Nginx) loadUndoLocked() {
	if n.read {
		return
	}
	n.read = true
	if b, err := os.ReadFile(n.undoFile()); err == nil {
		if err := json.Unmarshal(b, &n.undos); err != nil {
			L.Warnf("nginx", "what earlier changes were can't be read: %v", err)
		}
	}
}

func (n *Nginx) saveUndoLocked() {
	b, _ := json.Marshal(n.undos)
	if err := writeFileAtomic(n.undoFile(), b, 0o600); err != nil {
		L.Warnf("nginx", "couldn't keep how it was, so this change can't be undone after a restart: %v", err)
	}
}

// remember keeps how an entry was.
func (n *Nginx) remember(c *ngxChange, k ngxKind, cur ngxRow, changed []string, what string) string {
	u := ngxUndo{ID: randHex(6), At: time.Now().UTC(), Kind: k.id, What: what, Title: cur.title(k), By: c.who, Host: cur.num("id"), Changed: changed, Fields: n.fieldsOf(k, cur), Enabled: cur.yes("enabled")}
	if text, _ := cutGate(cur.str("advanced_config")); text != "" {
		u.Guard = true
		if s, ok := n.h.gateway.siteFor(cur.names()); ok {
			s.Key = ""
			u.Gate = &s
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.loadUndoLocked()
	n.undos = append([]ngxUndo{u}, n.undos...)
	n.undos = n.undos[:min(len(n.undos), ngxUndoMax)]
	n.saveUndoLocked()
	return u.ID
}

func (n *Nginx) undoList() []map[string]any {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.loadUndoLocked()
	out := []map[string]any{}
	for _, u := range n.undos {
		out = append(out, map[string]any{"id": u.ID, "at": u.At.UnixMilli(), "kind": u.Kind, "what": u.What, "title": u.Title, "by": u.By, "changed": u.Changed})
	}
	return out
}

func (c *ngxChange) undo(ctx context.Context, id string) (any, error) {
	n := c.n
	n.mu.Lock()
	n.loadUndoLocked()
	i := slices.IndexFunc(n.undos, func(u ngxUndo) bool { return u.ID == id })
	var u ngxUndo
	if i >= 0 {
		u = n.undos[i]
	}
	n.mu.Unlock()
	if i < 0 {
		return nil, &ngxErr{code: 404, msg: "this change isn't kept any more"}
	}
	k, err := ngxKindOf(u.Kind)
	if err != nil {
		return nil, err
	}
	w := ngxWant{f: maps.Clone(u.Fields), guard: u.Guard, gate: u.Gate}
	if cid := toInt(w.f["certificate_id"]); cid > 0 { // it may be gone by now
		certs, err := n.certs(ctx)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(certs, func(x ngxCert) bool { return x.ID == cid }) {
			auto := "auto"
			if err := c.cert(ctx, k, &w, ngxRow(w.f).names(), ngxIn{Cert: &auto}, n.defaults(), false); err != nil {
				return nil, err
			}
		}
	}
	if lid := toInt(w.f["access_list_id"]); lid > 0 {
		lists, err := n.lists(ctx)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(lists, func(x ngxList) bool { return x.ID == lid }) {
			return nil, ngxBad("the access list that protected it is gone, so putting it back would open it to everybody. Make the list again and add the site by hand")
		}
	}
	cur, err := n.one(ctx, k, u.Host)
	var e *ngxErr
	if errors.As(err, &e) && e.code == 404 {
		cur, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	row, err := c.apply(ctx, k, cur, w, "changed")
	if err != nil {
		return nil, err
	}
	if cur == nil && !u.Enabled {
		if err := n.call(ctx, "POST", fmt.Sprintf("%s/%d/disable", k.path, row.num("id")), nil, nil); err == nil {
			row["enabled"] = false
		}
	}
	n.mu.Lock()
	n.undos = slices.DeleteFunc(n.undos, func(x ngxUndo) bool { return x.ID == id })
	n.saveUndoLocked()
	n.mu.Unlock()
	return n.shown(k, row, c.own), nil
}

// ---------------------------------------------------------------- does it work?

// check opens a site the way a visitor would, and says what's wrong when it doesn't answer.
func (n *Nginx) check(ctx context.Context, k ngxKind, r ngxRow) map[string]any {
	say := func(state, text string, a ...any) map[string]any {
		return map[string]any{"state": state, "text": fmt.Sprintf(text, a...)}
	}
	if !r.yes("enabled") {
		return say("bad", "It's switched off.")
	}
	if why, off := r.offline(); off {
		return say("bad", "nginx refused it: %s", why)
	}
	ctx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	goes := ""
	if k.id == "sites" || k.id == "ports" {
		a := ngxAim{host: r.str("forward_host"), port: r.num("forward_port")}
		if k.id == "ports" {
			a = ngxAim{host: r.str("forwarding_host"), port: r.num("forwarding_port")}
		}
		a.host, _, _ = strings.Cut(a.host, "/")
		scheme, answers := speaks(ctx, a)
		at := fmt.Sprintf("%s:%d", a.host, a.port)
		switch {
		case k.id == "ports" && !r.yes("tcp_forwarding"):
			return say("warn", "It's UDP only, which can't be tried from here.")
		case k.id == "ports" && answers:
			return say("ok", "%s answers. The port itself has to be open on Nginx Proxy Manager's container and in your router too.", at)
		case !answers:
			goes = "Nothing answers at " + at + " from RaidPilot: is that app running, and is the port right?"
			if k.id == "ports" {
				return say("bad", "%s", goes)
			}
		case scheme != r.str("forward_scheme"):
			goes = fmt.Sprintf("%s speaks %s, but the site goes to it with %s.", at, scheme, r.str("forward_scheme"))
		}
	}
	name := r.names()[0]
	if strings.HasPrefix(name, "*.") {
		return say("warn", "%s", cmp.Or(goes, "It's for every name under "+name[2:]+": try one in a browser."))
	}
	if _, err := net.DefaultResolver.LookupHost(ctx, name); err != nil {
		var d *net.DNSError
		if errors.As(err, &d) && d.IsNotFound {
			return say("bad", "%s isn't known on the internet yet: add it to your domain's DNS (in Cloudflare: DNS → Add record), going where your other sites go. %s", name, goes)
		}
		L.Warnf("nginx", "looking up %s: %v", name, err)
		return say("warn", "RaidPilot can't look up names on the internet right now, so it couldn't try %s. %s", name, goes)
	}
	scheme := map[bool]string{true: "https", false: "http"}[r.num("certificate_id") > 0]
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+name+"/", nil)
	if err != nil {
		return say("bad", "%v", err)
	}
	req.Header.Set("Accept", "text/html")
	req.Header.Set("User-Agent", "RaidPilot/"+version)
	res, err := n.client.Do(req)
	if err != nil {
		var ce *tls.CertificateVerificationError
		if errors.As(err, &ce) {
			return say("bad", "Its certificate isn't right: %v", ce.Err)
		}
		return say("bad", "%s doesn't answer: %v. %s", name, errors.Unwrap(err), goes)
	}
	defer res.Body.Close()
	_, _ = bufio.NewReader(io.LimitReader(res.Body, 1<<16)).ReadString(0)
	hub, _ := n.h.gateway.addresses()
	text, _ := cutGate(r.str("advanced_config"))
	loc := res.Header.Get("Location")
	switch {
	case hub != "" && strings.HasPrefix(loc, hub+"/gate/start?"):
		return say("ok", "It works, and asks for RaidPilot's sign-in.")
	case text != "":
		return say("bad", "It's set to ask for RaidPilot's sign-in, but answered without it (HTTP %d).", res.StatusCode)
	case res.StatusCode == 502 || res.StatusCode == 504 || res.StatusCode == 522 || res.StatusCode == 523 || res.StatusCode == 521:
		return say("bad", "%s answers, but what's behind it doesn't (HTTP %d). %s", name, res.StatusCode, goes)
	case k.id == "redirects" && loc != "":
		return say("ok", "It sends people to %s.", loc)
	case k.id == "closed" && res.StatusCode == 404:
		return say("ok", "It says there's nothing there, as it should.")
	case res.StatusCode >= 500:
		return say("bad", "%s answers with an error (HTTP %d). %s", name, res.StatusCode, goes)
	}
	return say("ok", "It works (HTTP %d).", res.StatusCode)
}
