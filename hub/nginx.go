package main

// Nginx: the hub runs Nginx Proxy Manager (its own container) through that program's own API, so
// its page isn't needed any more. The owner sets defaults once, and a new site then takes a name
// and an address: the rest comes from the defaults. This file has the connection, what the page
// shows and the calls; nginx_edit.go makes the changes.
//
// It's for the owner in a browser: an app's token and other people never get here, because
// whoever changes nginx decides what the internet can reach.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const nginxService = "nginx"

// NginxState is how the hub reaches Nginx Proxy Manager, in state.json.
type NginxState struct {
	URL      string         `json:"url,omitempty"`      // its address at home: http://192.168.1.10:81
	User     string         `json:"user,omitempty"`     // the e-mail address it's signed in with
	Secret   *sealEnvelope  `json:"secret,omitempty"`   // an ngxSecret, sealed with the hub's own key
	Defaults *NginxDefaults `json:"defaults,omitempty"` // what a new site starts with
}

// ngxSecret is what signs the hub in. An account with two-step sign-in can't be signed in to again
// without its owner, so there the token is kept, and renewed long before it ends.
type ngxSecret struct {
	Password string    `json:"password,omitempty"`
	Token    string    `json:"token,omitempty"`
	Until    time.Time `json:"until,omitzero"`
}

// NginxDefaults is what a new site gets unless it says otherwise.
type NginxDefaults struct {
	Domain     string `json:"domain"` // "films" becomes films.example.com
	Host       string `json:"host"`   // where a port alone goes: 192.168.1.10
	Cert       string `json:"cert"`   // a certificate's number, "auto", "new" or "none"
	SSL        bool   `json:"ssl"`    // send http visitors to https
	HTTP2      bool   `json:"http2"`
	HSTS       bool   `json:"hsts"`
	HSTSSub    bool   `json:"hstsSub"`
	Websockets bool   `json:"websockets"`
	Exploits   bool   `json:"exploits"` // NPM's "Block Common Exploits"
	Cache      bool   `json:"cache"`
	List       int    `json:"list"`  // an access list's number, 0 for none
	Guard      bool   `json:"guard"` // behind RaidPilot's sign-in (gateway.go)
	Advanced   string `json:"advanced,omitempty"`
}

type Nginx struct {
	h        *Hub
	client   *http.Client
	patience time.Duration // how long a change may take before the page is told to come back for it

	work sync.Mutex // one change at a time: each makes nginx read its settings again

	mu      sync.Mutex
	id      string // the settings the token belongs to
	tok     string
	until   time.Time
	refused error // the sign-in was turned down: trying again and again would lock the account

	jobs  map[string]*ngxJob
	undos []ngxUndo
	read  bool // undos were read from the disk
}

func newNginx(h *Hub) *Nginx {
	return &Nginx{h: h, patience: 8 * time.Second, jobs: map[string]*ngxJob{}, client: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (n *Nginx) Enabled() bool { return n != nil && n.h.serviceOn(nginxService) }

// Connected says whether the hub has a sign-in for Nginx Proxy Manager.
func (n *Nginx) Connected() bool { return n.Enabled() && n.h.store.Get().Nginx.URL != "" }

// ngxErr is an answer for the page. Why asks for the owner's code first, and says what for.
type ngxErr struct {
	code int
	msg  string
	why  string
}

func (e *ngxErr) Error() string { return e.msg }

func ngxBad(format string, a ...any) error { return &ngxErr{code: 400, msg: fmt.Sprintf(format, a...)} }

func ngxFail(w http.ResponseWriter, err error) {
	var e *ngxErr
	if !errors.As(err, &e) {
		jsonErr(w, http.StatusBadGateway, err)
		return
	}
	if e.why != "" {
		writeJSON(w, http.StatusPreconditionRequired, map[string]any{"error": e.msg, "why": e.why})
		return
	}
	jsonErr(w, e.code, e)
}

// ---------------------------------------------------------------- the connection

func (n *Nginx) sealKey() []byte {
	m := hmac.New(sha256.New, []byte(n.h.cfg.AppKey))
	m.Write([]byte("nginx proxy manager sign-in"))
	return m.Sum(nil)
}

func (n *Nginx) seal(s ngxSecret) (*sealEnvelope, error) {
	b, _ := json.Marshal(s)
	e, err := sealBox(n.sealKey(), []byte(nginxService), b)
	return &e, err
}

func (n *Nginx) secret(st NginxState) (ngxSecret, error) {
	var s ngxSecret
	if st.Secret == nil {
		return s, errNgxAgain
	}
	b, err := sealOpen(n.sealKey(), []byte(nginxService), *st.Secret)
	if err != nil || json.Unmarshal(b, &s) != nil {
		return s, errNgxAgain
	}
	return s, nil
}

var (
	errNgxNotSet = &ngxErr{code: 409, msg: "RaidPilot isn't connected to Nginx Proxy Manager yet"}
	errNgxAgain  = &ngxErr{code: 409, msg: "Nginx Proxy Manager doesn't accept RaidPilot's sign-in any more: connect it again"}
)

// ask sends one request. The answer's body is returned as it is.
func (n *Nginx) ask(ctx context.Context, base, method, path, token, ctype string, body io.Reader) ([]byte, error) {
	if _, ok := ctx.Deadline(); !ok {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 30*time.Second)
		defer stop()
	}
	req, err := http.NewRequestWithContext(ctx, method, base+"/api"+path, body)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := n.client.Do(req)
	if err != nil {
		return nil, ngxSilent(base, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, ngxSilent(base, err)
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 && (len(bytes.TrimSpace(b)) == 0 || json.Valid(b) || bytes.HasPrefix(b, []byte("PK\x03\x04"))) { // or a zip: a certificate's files
		return b, nil
	}
	var e struct {
		Error struct {
			Code    int
			Message string
		}
	}
	if json.Unmarshal(b, &e) == nil && e.Error.Message != "" {
		return nil, &ngxErr{code: res.StatusCode, msg: ngxPlain(e.Error.Message)}
	}
	if loc := res.Header.Get("Location"); loc != "" {
		return nil, ngxBad("%s sends on to another page instead of answering. Use Nginx Proxy Manager's address at home, like http://192.168.1.10:81", base)
	}
	if res.StatusCode == http.StatusBadGateway || res.StatusCode == http.StatusServiceUnavailable {
		return nil, &ngxErr{code: http.StatusBadGateway, msg: "Nginx Proxy Manager is starting, or its own database is down: try again in a minute"}
	}
	return nil, ngxBad("something answers at %s, but it isn't Nginx Proxy Manager (HTTP %d)", base, res.StatusCode)
}

// ngxSilent explains why there was no answer. No way to an address on the same network almost always
// means that it's a container with an address of its own, which Unraid keeps other containers from.
func ngxSilent(base string, err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	if errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
		return fmt.Errorf("Nginx Proxy Manager doesn't answer at %s (%v). If its container has an address of its own, switch on Unraid's Settings → Docker → Host access to custom networks", base, err)
	}
	return fmt.Errorf("Nginx Proxy Manager doesn't answer at %s: %v", base, err)
}

// ngxPlain makes Nginx Proxy Manager's own messages easier to read.
func ngxPlain(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "data/")
	switch {
	case strings.HasPrefix(s, "Internal Error"):
		return "Nginx Proxy Manager had an error of its own. Its container's log says more"
	case strings.Contains(s, "Invalid email or password"):
		return "Nginx Proxy Manager doesn't know this e-mail address and password"
	case strings.Contains(s, "Invalid verification code"):
		return "that code isn't right"
	case strings.Contains(s, "Permission Denied"), strings.Contains(s, "do not have permission"):
		return "this Nginx Proxy Manager account isn't allowed to do that: connect with an administrator's account"
	}
	return s
}

type ngxLogin struct {
	secret ngxSecret
	token  string
	until  time.Time
}

// signIn tries an account. more says it needs the code from its owner's authenticator app.
func (n *Nginx) signIn(ctx context.Context, base, user, password, otp string) (l ngxLogin, more bool, err error) {
	var a struct {
		Token        string    `json:"token"`
		Expires      time.Time `json:"expires"`
		TwoFactor    bool      `json:"requires_2fa"`
		Challenge    string    `json:"challenge_token"`
		ChallengeOld string    `json:"challengeToken"`
	}
	send := func(method, path, token string, body map[string]string) error {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		b, err := n.ask(ctx, base, method, path, token, "application/json", rd)
		if err != nil {
			return err
		}
		a.Token = ""
		return json.Unmarshal(b, &a)
	}
	if err = send("POST", "/tokens", "", map[string]string{"identity": user, "secret": password}); err != nil {
		return l, false, err
	}
	if !a.TwoFactor {
		if a.Token == "" {
			return l, false, ngxBad("something answers at %s, but it isn't Nginx Proxy Manager", base)
		}
		return ngxLogin{ngxSecret{Password: password}, a.Token, a.Expires}, false, nil
	}
	if otp == "" {
		return l, true, nil
	}
	if err = send("POST", "/tokens/2fa", "", map[string]string{"challenge_token": cmp.Or(a.Challenge, a.ChallengeOld), "code": otp}); err != nil {
		return l, true, err
	}
	if err = send("GET", "/tokens?expiry=30d", a.Token, nil); err != nil {
		return l, true, err
	}
	return ngxLogin{ngxSecret{Token: a.Token, Until: a.Expires}, a.Token, a.Expires}, false, nil
}

// token returns a token that works, signing in when there's none. old is one that was just refused.
func (n *Nginx) token(ctx context.Context, st NginxState, old string) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if st.Secret == nil {
		return "", errNgxAgain
	}
	if id := st.URL + " " + st.User + " " + st.Secret.C; n.id != id {
		n.id, n.tok, n.refused = id, "", nil
	}
	if n.tok != "" && n.tok != old && time.Until(n.until) > time.Minute {
		return n.tok, nil
	}
	if n.refused != nil {
		return "", n.refused
	}
	sec, err := n.secret(st)
	if err != nil {
		return "", err
	}
	if sec.Token != "" {
		if sec.Token == old || time.Until(sec.Until) < time.Minute {
			n.refused = errNgxAgain
			return "", n.refused
		}
		n.tok, n.until = sec.Token, sec.Until
		return n.tok, nil
	}
	l, more, err := n.signIn(ctx, st.URL, st.User, sec.Password, "")
	var e *ngxErr
	switch {
	case more: // two-step sign-in was switched on since
		n.refused = &ngxErr{code: 409, msg: "this Nginx Proxy Manager account has two-step sign-in now: connect it again, with a code"}
		return "", n.refused
	case errors.As(err, &e) && (e.code == 400 || e.code == 401 || e.code == 403):
		n.refused = errNgxAgain
		return "", n.refused
	case err != nil:
		return "", err
	}
	n.tok, n.until = l.token, l.until
	return n.tok, nil
}

// call sends one request to Nginx Proxy Manager's API, signed in.
func (n *Nginx) call(ctx context.Context, method, path string, body, out any) error {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	return n.callWith(ctx, method, path, "application/json", b, out)
}

func (n *Nginx) callWith(ctx context.Context, method, path, ctype string, body []byte, out any) error {
	st := n.h.store.Get().Nginx
	if st.URL == "" {
		return errNgxNotSet
	}
	old := ""
	for {
		tok, err := n.token(ctx, st, old)
		if err != nil {
			return err
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		b, err := n.ask(ctx, st.URL, method, path, tok, ctype, rd)
		var e *ngxErr
		if errors.As(err, &e) && e.code == http.StatusUnauthorized && old == "" {
			old = tok
			continue
		}
		if err != nil || out == nil || len(b) == 0 {
			return err
		}
		if p, ok := out.(*[]byte); ok {
			*p = b
			return nil
		}
		return json.Unmarshal(b, out)
	}
}

// Run renews a two-step account's token, so that its owner isn't asked for a code every month.
func (n *Nginx) Run(ctx context.Context) {
	for {
		if n.Connected() {
			n.renew(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(12 * time.Hour):
		}
	}
}

func (n *Nginx) renew(ctx context.Context) {
	st := n.h.store.Get().Nginx
	sec, err := n.secret(st)
	if err != nil || sec.Token == "" || time.Until(sec.Until) > 25*24*time.Hour {
		return
	}
	var a struct {
		Token   string    `json:"token"`
		Expires time.Time `json:"expires"`
	}
	if err := n.call(ctx, "GET", "/tokens?expiry=30d", nil, &a); err != nil || a.Token == "" {
		L.Warnf("nginx", "couldn't renew the sign-in to Nginx Proxy Manager: %v", err)
		return
	}
	e, err := n.seal(ngxSecret{Token: a.Token, Until: a.Expires})
	if err != nil {
		return
	}
	_ = n.h.store.Update(func(s *State) error {
		if s.Nginx.Secret != nil && s.Nginx.Secret.C == st.Secret.C {
			s.Nginx.Secret = e
		}
		return nil
	})
}

// ---------------------------------------------------------------- what the page shows

// ngxKind is one sort of entry in Nginx Proxy Manager, and the fields the hub reads and writes.
type ngxKind struct {
	id, path string
	what     string // in messages: "the site"
	fields   []string
}

var ngxKinds = []ngxKind{
	{"sites", "/nginx/proxy-hosts", "site", []string{"domain_names", "forward_scheme", "forward_host", "forward_port", "certificate_id", "ssl_forced", "hsts_enabled", "hsts_subdomains",
		"trust_forwarded_proto", "http2_support", "block_exploits", "caching_enabled", "allow_websocket_upgrade", "access_list_id", "advanced_config", "locations"}},
	{"redirects", "/nginx/redirection-hosts", "redirect", []string{"domain_names", "forward_http_code", "forward_scheme", "forward_domain_name", "preserve_path", "certificate_id", "ssl_forced",
		"hsts_enabled", "hsts_subdomains", "http2_support", "block_exploits", "advanced_config"}},
	{"ports", "/nginx/streams", "port", []string{"incoming_port", "forwarding_host", "forwarding_port", "tcp_forwarding", "udp_forwarding", "certificate_id"}},
	{"closed", "/nginx/dead-hosts", "closed name", []string{"domain_names", "certificate_id", "ssl_forced", "hsts_enabled", "hsts_subdomains", "http2_support", "advanced_config"}},
}

func ngxKindOf(id string) (ngxKind, error) {
	for _, k := range ngxKinds {
		if k.id == id {
			return k, nil
		}
	}
	return ngxKind{}, &ngxErr{code: 404, msg: "no such kind of entry"}
}

// ngxRow is an entry as Nginx Proxy Manager gives it.
type ngxRow map[string]any

func (r ngxRow) num(k string) int {
	f, _ := r[k].(float64)
	return int(f)
}

func (r ngxRow) str(k string) string { s, _ := r[k].(string); return s }

// yes reads a switch, which older versions store as 0 and 1.
func (r ngxRow) yes(k string) bool {
	switch v := r[k].(type) {
	case bool:
		return v
	case float64:
		return v != 0
	}
	return false
}

func (r ngxRow) names() []string {
	out := []string{}
	l, _ := r["domain_names"].([]any)
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// offline says whether nginx refused the entry, and why.
func (r ngxRow) offline() (string, bool) {
	m, _ := r["meta"].(map[string]any)
	on, known := m["nginx_online"].(bool)
	if !known || on || !r.yes("enabled") {
		return "", false
	}
	s, _ := m["nginx_err"].(string)
	return ngxSaid(s), true
}

var (
	reNgxStamp = regexp.MustCompile(`^\S+ \S+ \[(emerg|alert|crit|error)\] \d+#\d+: `)
	reNgxFile  = regexp.MustCompile(` in /\S+:\d+$`)
)

// ngxSaid is the part of nginx's complaint that helps.
func ngxSaid(s string) string {
	for l := range strings.SplitSeq(s, "\n") {
		if l = strings.TrimSpace(l); reNgxStamp.MatchString(l) {
			return reNgxFile.ReplaceAllString(reNgxStamp.ReplaceAllString(l, ""), "")
		}
	}
	return strings.TrimSpace(s)
}

// title is what an entry is called on the page and in the log.
func (r ngxRow) title(k ngxKind) string {
	if k.id == "ports" {
		return fmt.Sprintf("port %d", r.num("incoming_port"))
	}
	if l := r.names(); len(l) > 0 {
		return l[0]
	}
	return k.what
}

// called is an entry in the middle of a sentence: "the site films.example.com".
func (k ngxKind) called(r ngxRow) string {
	if k.id == "ports" {
		return r.title(k)
	}
	return "the " + k.what + " " + r.title(k)
}

// shown is an entry for the page: the fields the hub writes and how it's doing.
func (n *Nginx) shown(k ngxKind, r ngxRow, own []string) map[string]any {
	out := map[string]any{"id": r.num("id"), "enabled": r.yes("enabled"), "title": r.title(k)}
	for _, f := range k.fields {
		if v, ok := r[f]; ok {
			out[f] = v
		}
	}
	if why, off := r.offline(); off {
		out["error"] = cmp.Or(why, "nginx refused it")
	}
	names := r.names()
	if len(names) > 0 {
		out["own"] = slices.ContainsFunc(names, func(s string) bool { return slices.Contains(own, s) })
	}
	if k.id == "sites" {
		text, rest := cutGate(r.str("advanced_config"))
		out["advanced_config"] = rest // the guard's text holds a key, so it doesn't go to the page
		g := map[string]any{"on": text != ""}
		if text != "" {
			if s, ok := n.h.gateway.siteFor(names); ok {
				g["id"], g["label"] = s.ID, s.Label
				g["old"] = strings.TrimSpace(text) != strings.TrimSpace(n.h.gateway.npmText(s))
			} else {
				g["lost"] = true // closed to everybody: the hub doesn't know this site
			}
		}
		out["guard"] = g
		if out["locations"] == nil {
			out["locations"] = []any{}
		}
	}
	return out
}

// ngxCert is a certificate, as far as the hub needs it.
type ngxCert struct {
	ID       int            `json:"id"`
	Provider string         `json:"provider"`
	Name     string         `json:"nice_name"`
	Names    []string       `json:"domain_names"`
	Expires  string         `json:"expires_on"`
	Meta     map[string]any `json:"meta"`
}

// until is when it runs out. Nginx Proxy Manager gives the server's local time or UTC, depending
// on its version, so this is right to the day.
func (c ngxCert) until() time.Time {
	for _, f := range []string{time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(f, c.Expires); err == nil {
			return t
		}
	}
	return time.Time{}
}

// covers says whether a certificate is good for a name. A wildcard stands for one part only.
func (c ngxCert) covers(name string) bool {
	return slices.ContainsFunc(c.Names, func(d string) bool {
		d = strings.ToLower(d)
		if rest, ok := strings.CutPrefix(d, "*."); ok {
			_, up, dot := strings.Cut(name, ".")
			return dot && up == rest && !strings.HasPrefix(name, "*.") || name == d
		}
		return d == name
	})
}

func (c ngxCert) coversAll(names []string) bool {
	return !slices.ContainsFunc(names, func(s string) bool { return !c.covers(s) })
}

func (n *Nginx) certs(ctx context.Context) ([]ngxCert, error) {
	out := []ngxCert{}
	return out, n.call(ctx, "GET", "/nginx/certificates", nil, &out)
}

func (n *Nginx) rows(ctx context.Context, k ngxKind) ([]ngxRow, error) {
	out := []ngxRow{}
	return out, n.call(ctx, "GET", k.path, nil, &out)
}

func (n *Nginx) view(r *http.Request) map[string]any {
	st := n.h.store.Get().Nginx
	out := map[string]any{"set": st.URL != "", "url": st.URL, "user": st.User, "codeKind": n.h.codeKind()}
	if st.URL == "" {
		out["suggest"] = n.suggest()
		return out
	}
	ctx, stop := context.WithTimeout(r.Context(), 30*time.Second)
	defer stop()
	own := n.ownNames(r)
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
	)
	part := func(name string, need bool, fn func() (any, error)) {
		wg.Go(func() {
			v, err := fn()
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				out[name] = v
			} else if need && first == nil {
				first = err
			}
		})
	}
	// one after the other until there's a token, so that they don't all sign in at once
	if _, err := n.token(ctx, st, ""); err != nil {
		var e *ngxErr
		out["error"], out["again"] = err.Error(), errors.As(err, &e) && e.code == 409
		return out
	}
	for _, k := range ngxKinds {
		part(k.id, true, func() (any, error) {
			rows, err := n.rows(ctx, k)
			l := []map[string]any{}
			for _, x := range rows {
				l = append(l, n.shown(k, x, own))
			}
			return l, err
		})
	}
	part("certs", true, func() (any, error) {
		certs, err := n.certs(ctx)
		l := []map[string]any{}
		for _, c := range certs {
			dns, _ := c.Meta["dns_challenge"].(bool)
			l = append(l, map[string]any{"id": c.ID, "provider": c.Provider, "name": cmp.Or(c.Name, strings.Join(c.Names, ", ")), "names": c.Names, "until": c.until().UnixMilli(), "dns": dns})
		}
		return l, err
	})
	part("lists", true, func() (any, error) { return n.lists(ctx) })
	part("unknown", false, func() (any, error) {
		var s struct {
			Value string         `json:"value"`
			Meta  map[string]any `json:"meta"`
		}
		err := n.call(ctx, "GET", "/settings/default-site", nil, &s)
		return map[string]any{"value": s.Value, "redirect": s.Meta["redirect"], "html": s.Meta["html"]}, err
	})
	part("version", false, func() (any, error) {
		var v struct {
			Version struct{ Major, Minor, Revision int }
		}
		b, err := n.ask(ctx, st.URL, "GET", "/", "", "", nil)
		if err == nil {
			err = json.Unmarshal(b, &v)
		}
		return fmt.Sprintf("%d.%d.%d", v.Version.Major, v.Version.Minor, v.Version.Revision), err
	})
	wg.Wait()
	if first != nil {
		out["error"] = first.Error()
	}
	out["defaults"] = n.defaults()
	hub, local := n.h.gateway.addresses()
	out["gate"] = map[string]any{"ready": hub != "" && local != "" && n.h.gateway.enabled()}
	out["undo"] = n.undoList()
	return out
}

func (n *Nginx) defaults() NginxDefaults {
	if d := n.h.store.Get().Nginx.Defaults; d != nil {
		return *d
	}
	return NginxDefaults{Cert: "auto", SSL: true, HTTP2: true, Websockets: true, Exploits: true}
}

// suggest guesses Nginx Proxy Manager's address: on this server, at its usual port.
func (n *Nginx) suggest() string {
	if u, err := url.Parse(unraidHome()); err == nil && u.Hostname() != "" {
		return "http://" + u.Hostname() + ":81"
	}
	return ""
}

// learn makes the first defaults from the sites there are, so that a new one is like the others.
func (n *Nginx) learn(sites []ngxRow, certs []ngxCert) NginxDefaults {
	d := n.defaults()
	if len(sites) == 0 {
		return d
	}
	most := func(of func(ngxRow) string) string {
		count := map[string]int{}
		best := ""
		for _, s := range sites {
			if v := of(s); v != "" {
				if count[v]++; count[v] > count[best] || count[v] == count[best] && v < best {
					best = v
				}
			}
		}
		return best
	}
	half := func(k string) bool {
		c := 0
		for _, s := range sites {
			if s.yes(k) {
				c++
			}
		}
		return c*2 >= len(sites)
	}
	d.Domain = most(func(s ngxRow) string {
		if l := s.names(); len(l) > 0 {
			if _, up, ok := strings.Cut(l[0], "."); ok && strings.Contains(up, ".") {
				return up
			}
			return l[0]
		}
		return ""
	})
	d.Host = most(func(s ngxRow) string {
		if h := s.str("forward_host"); reNgxIP.MatchString(h) {
			return h
		}
		return ""
	})
	// one certificate for the whole domain is what new sites use; otherwise each gets its own
	for _, c := range certs {
		if d.Domain != "" && c.covers("x."+d.Domain) && time.Until(c.until()) > 0 {
			d.Cert = fmt.Sprint(c.ID)
		}
	}
	d.SSL, d.HTTP2, d.HSTS, d.HSTSSub = half("ssl_forced"), half("http2_support"), half("hsts_enabled"), half("hsts_subdomains")
	d.Websockets, d.Exploits, d.Cache = half("allow_websocket_upgrade"), half("block_exploits"), half("caching_enabled")
	return d
}

var reNgxIP = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)

// ngxTarget is a container that a site can go to.
type ngxTarget struct {
	Name   string `json:"name"`
	Target string `json:"target"`
	Icon   string `json:"icon,omitempty"`
}

// targets lists this server's containers with an open port, for the "goes to" box.
func (n *Nginx) targets(ctx context.Context) []ngxTarget {
	out := []ngxTarget{}
	var d struct {
		Docker struct {
			Containers []struct {
				Names      []string
				State      string
				WebUIURL   string `json:"webUiUrl"`
				LanIPPorts []string
				Ports      []struct {
					PrivatePort, PublicPort int
					Type                    string
				}
			}
		}
	}
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if err := n.h.unraidGQL(ctx, `query { docker { containers { names state webUiUrl lanIpPorts ports { privatePort publicPort type } } } }`, nil, &d); err != nil {
		return out
	}
	home := cmp.Or(n.defaults().Host, hostOnly(strings.TrimPrefix(strings.TrimPrefix(unraidHome(), "http://"), "https://")))
	for _, c := range d.Docker.Containers {
		if len(c.Names) == 0 || !strings.EqualFold(c.State, "running") {
			continue
		}
		t := ""
		if u, err := url.Parse(c.WebUIURL); err == nil && u.Port() != "" && reNgxIP.MatchString(u.Hostname()) {
			t = u.Scheme + "://" + u.Host // the page Unraid's own menu opens
		}
		for _, p := range c.LanIPPorts {
			if t == "" && strings.Contains(p, ":") {
				t = strings.TrimSuffix(p, "/tcp")
			}
		}
		for _, p := range c.Ports {
			if t == "" && p.PublicPort > 0 && strings.EqualFold(p.Type, "tcp") && home != "" {
				t = fmt.Sprintf("%s:%d", home, p.PublicPort)
			}
		}
		if t != "" {
			out = append(out, ngxTarget{Name: strings.TrimPrefix(c.Names[0], "/"), Target: t})
		}
	}
	slices.SortFunc(out, func(a, b ngxTarget) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// ---------------------------------------------------------------- changes that take a while

// ngxJob is a change. Asking for a certificate can take minutes, longer than Cloudflare waits for
// an answer, so the page is told a number and comes back for the outcome.
type ngxJob struct {
	id, title string
	done      chan struct{}
	at        time.Time
	res       any
	err       error
}

func (n *Nginx) do(w http.ResponseWriter, title string, fn func(ctx context.Context) (any, error)) {
	j := &ngxJob{id: randHex(6), title: title, done: make(chan struct{}), at: time.Now()}
	n.mu.Lock()
	for id, o := range n.jobs {
		if time.Since(o.at) > time.Hour {
			delete(n.jobs, id)
		}
	}
	n.jobs[j.id] = j
	n.mu.Unlock()
	go func() {
		defer close(j.done)
		defer func() {
			if x := recover(); x != nil {
				L.Errorf("nginx", "%s: %v", title, x)
				j.err = errors.New("something went wrong in RaidPilot: see Logs")
			}
		}()
		n.work.Lock()
		defer n.work.Unlock()
		ctx, stop := context.WithTimeout(context.Background(), 15*time.Minute)
		defer stop()
		j.res, j.err = fn(ctx)
	}()
	select {
	case <-j.done:
		n.outcome(w, j)
	case <-time.After(n.patience):
		writeJSON(w, http.StatusAccepted, map[string]any{"job": j.id, "title": title})
	}
}

func (n *Nginx) outcome(w http.ResponseWriter, j *ngxJob) {
	n.mu.Lock()
	delete(n.jobs, j.id)
	n.mu.Unlock()
	if j.err != nil {
		ngxFail(w, j.err)
		return
	}
	writeJSON(w, 200, j.res)
}

// ---------------------------------------------------------------- the calls

func (n *Nginx) routes(mux *http.ServeMux) {
	if n == nil {
		return
	}
	on := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return n.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			switch {
			case s.App:
				jsonErr(w, http.StatusForbidden, errors.New("apps can't see or change nginx: use RaidPilot in a browser"))
			case !n.Enabled():
				jsonErr(w, http.StatusNotFound, errors.New("the Nginx page is switched off"))
			default:
				fn(w, r, s)
			}
		})
	}
	mux.HandleFunc("GET /api/nginx", on(func(w http.ResponseWriter, r *http.Request, s *Session) { writeJSON(w, 200, n.view(r)) }))
	mux.HandleFunc("PUT /api/nginx/connection", on(n.connect))
	mux.HandleFunc("DELETE /api/nginx/connection", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		// the defaults stay, for when it's connected again
		if err := n.h.store.Update(func(st *State) error { st.Nginx = NginxState{Defaults: st.Nginx.Defaults}; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("nginx", "%s disconnected Nginx Proxy Manager", who(s))
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("PUT /api/nginx/defaults", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var body struct {
			NginxDefaults
			Confirm string `json:"confirm"`
		}
		if err := readJSON(r, &body); err != nil {
			jsonErr(w, 400, err)
			return
		}
		in := body.NginxDefaults
		err := in.clean()
		if err == nil && in.Advanced != "" && in.Advanced != n.defaults().Advanced { // new sites get it without asking again
			err = n.change(r, s, body.Confirm).confirm("Text for nginx can open anything on the server.")
		}
		if err != nil {
			ngxFail(w, err)
			return
		}
		if err := n.h.store.Update(func(st *State) error { st.Nginx.Defaults = &in; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, in)
	}))
	mux.HandleFunc("GET /api/nginx/targets", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, map[string]any{"targets": n.targets(r.Context())})
	}))
	mux.HandleFunc("GET /api/nginx/jobs/{id}", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		n.mu.Lock()
		j := n.jobs[r.PathValue("id")]
		n.mu.Unlock()
		if j == nil {
			jsonErr(w, 404, errors.New("RaidPilot was restarted in the meantime: look at the list to see whether it worked"))
			return
		}
		select {
		case <-j.done:
			n.outcome(w, j)
		case <-time.After(n.patience):
			writeJSON(w, http.StatusAccepted, map[string]any{"job": j.id, "title": j.title})
		}
	}))
	mux.HandleFunc("PUT /api/nginx/unknown", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Value, Redirect, HTML string }
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if u, err := url.Parse(in.Redirect); in.Value == "redirect" && (err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https") {
			jsonErr(w, 400, errors.New("enter where to send them, like https://example.com"))
			return
		}
		n.do(w, "Saving", func(ctx context.Context) (any, error) {
			err := n.call(ctx, "PUT", "/settings/default-site", map[string]any{"value": in.Value, "meta": map[string]string{"redirect": in.Redirect, "html": in.HTML}}, nil)
			return map[string]bool{"ok": true}, err
		})
	}))

	// the entries
	save := on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		k, err := ngxKindOf(r.PathValue("kind"))
		if err != nil {
			ngxFail(w, err)
			return
		}
		var in ngxIn
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		c := n.change(r, s, in.Confirm)
		id := atoiOr(r.PathValue("id"), 0)
		n.do(w, map[bool]string{true: "Adding it", false: "Saving"}[id == 0], func(ctx context.Context) (any, error) { return c.save(ctx, k, id, in) })
	})
	mux.HandleFunc("POST /api/nginx/hosts/{kind}", save)
	mux.HandleFunc("PUT /api/nginx/hosts/{kind}/{id}", save)
	one := func(title string, fn func(c *ngxChange, ctx context.Context, k ngxKind, id int) (any, error)) http.HandlerFunc {
		return on(func(w http.ResponseWriter, r *http.Request, s *Session) {
			k, err := ngxKindOf(r.PathValue("kind"))
			if err != nil {
				ngxFail(w, err)
				return
			}
			c, id := n.change(r, s, codeIn(r)), atoiOr(r.PathValue("id"), 0)
			n.do(w, title, func(ctx context.Context) (any, error) { return fn(c, ctx, k, id) })
		})
	}
	mux.HandleFunc("DELETE /api/nginx/hosts/{kind}/{id}", one("Deleting it", (*ngxChange).remove))
	mux.HandleFunc("POST /api/nginx/hosts/{kind}/{id}/on", one("Switching it on", func(c *ngxChange, ctx context.Context, k ngxKind, id int) (any, error) {
		return c.turn(ctx, k, id, true)
	}))
	mux.HandleFunc("POST /api/nginx/hosts/{kind}/{id}/off", one("Switching it off", func(c *ngxChange, ctx context.Context, k ngxKind, id int) (any, error) {
		return c.turn(ctx, k, id, false)
	}))
	mux.HandleFunc("POST /api/nginx/hosts/{kind}/{id}/check", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		k, err := ngxKindOf(r.PathValue("kind"))
		if err != nil {
			ngxFail(w, err)
			return
		}
		var row ngxRow
		if err := n.call(r.Context(), "GET", fmt.Sprintf("%s/%d", k.path, atoiOr(r.PathValue("id"), 0)), nil, &row); err != nil {
			ngxFail(w, err)
			return
		}
		writeJSON(w, 200, n.check(r.Context(), k, row))
	}))
	// the gateway's text: into the site of this name, or again into every site whose text is old
	mux.HandleFunc("POST /api/nginx/guard", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Host, Confirm string }
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		c := n.change(r, s, in.Confirm)
		n.do(w, "Putting the text into nginx", func(ctx context.Context) (any, error) { return c.guard(ctx, in.Host) })
	}))
	mux.HandleFunc("POST /api/nginx/undo/{id}", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		c, id := n.change(r, s, codeIn(r)), r.PathValue("id")
		n.do(w, "Putting it back", func(ctx context.Context) (any, error) { return c.undo(ctx, id) })
	}))
	mux.HandleFunc("GET /api/nginx/history", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		l, err := n.history(r.Context())
		if err != nil {
			ngxFail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"history": l})
	}))
	n.certRoutes(mux, on)
	n.listRoutes(mux, on)
}

// codeIn is the owner's code of a call that has nothing else to say.
func codeIn(r *http.Request) string {
	var in struct{ Confirm string }
	_ = readJSON(r, &in)
	return in.Confirm
}

// connect tries an account and keeps it.
func (n *Nginx) connect(w http.ResponseWriter, r *http.Request, s *Session) {
	var in struct{ URL, User, Password, OTP, Confirm string }
	if err := readJSON(r, &in); err != nil {
		jsonErr(w, 400, err)
		return
	}
	base := strings.TrimRight(strings.TrimSpace(in.URL), "/")
	base = strings.TrimSuffix(strings.TrimSuffix(base, "/login"), "/api")
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" {
		jsonErr(w, 400, errors.New("enter Nginx Proxy Manager's address, like http://192.168.1.10:81"))
		return
	}
	in.User = strings.TrimSpace(in.User)
	if in.User == "" || in.Password == "" {
		jsonErr(w, 400, errors.New("enter the e-mail address and password you sign in to Nginx Proxy Manager with"))
		return
	}
	if err := n.h.checkCode(r, in.Confirm); err != nil {
		jsonErr(w, 403, err)
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 40*time.Second)
	defer stop()
	l, more, err := n.signIn(ctx, base, in.User, in.Password, strings.TrimSpace(in.OTP))
	if err != nil {
		L.Warnf("nginx", "connecting to Nginx Proxy Manager at %s failed: %v", base, err)
		ngxFail(w, err)
		return
	}
	if more {
		writeJSON(w, 200, map[string]bool{"needOtp": true})
		return
	}
	var me struct{ Roles []string }
	b, err := n.ask(ctx, base, "GET", "/users/me", l.token, "", nil)
	if err == nil {
		err = json.Unmarshal(b, &me)
	}
	if err != nil {
		ngxFail(w, err)
		return
	}
	if !slices.Contains(me.Roles, "admin") {
		ngxFail(w, ngxBad("this account isn't an administrator in Nginx Proxy Manager, so it can't change everything this page does. Use one that is"))
		return
	}
	e, err := n.seal(l.secret)
	if err == nil {
		err = n.h.store.Update(func(st *State) error {
			st.Nginx.URL, st.Nginx.User, st.Nginx.Secret = base, in.User, e
			return nil
		})
	}
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	L.Infof("nginx", "%s connected Nginx Proxy Manager at %s", who(s), base)
	if n.h.store.Get().Nginx.Defaults == nil {
		sites, err := n.rows(ctx, ngxKinds[0])
		certs, err2 := n.certs(ctx)
		if err == nil && err2 == nil {
			d := n.learn(sites, certs)
			_ = n.h.store.Update(func(st *State) error { st.Nginx.Defaults = &d; return nil })
		}
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- certificates

var reNgxName = regexp.MustCompile(`^(\*\.)?[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?)+$`)

// ngxNames reads names as they're typed: with commas, spaces or on lines of their own.
func ngxNames(s, domain string) ([]string, error) {
	out := []string{}
	for _, x := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t' || r == '\r' }) {
		x = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(x, "https://"), "http://"), "/")
		x = strings.TrimSuffix(x, ".")
		switch {
		case x == "@" && domain != "":
			x = domain
		case !strings.Contains(strings.TrimPrefix(x, "*."), ".") && domain != "":
			x += "." + domain
		}
		if len(x) > 253 || !reNgxName.MatchString(x) || reNgxIP.MatchString(x) {
			return nil, ngxBad("%q can't be a site's name: enter one like films.example.com", x)
		}
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	if len(out) == 0 {
		return nil, ngxBad("enter a name, like films")
	}
	if len(out) > 100 {
		return nil, ngxBad("that's more than 100 names")
	}
	return out, nil
}

// newCert asks Let's Encrypt for a certificate, through Nginx Proxy Manager.
func (n *Nginx) newCert(ctx context.Context, names []string, meta map[string]any) (ngxCert, error) {
	var c ngxCert
	if meta == nil {
		if slices.ContainsFunc(names, func(s string) bool { return strings.HasPrefix(s, "*.") }) {
			return c, ngxBad("a certificate for a name with * needs your domain's DNS: make it under Certificates first, then choose it here")
		}
		meta = map[string]any{"dns_challenge": false}
	}
	err := n.call(ctx, "POST", "/nginx/certificates", map[string]any{"provider": "letsencrypt", "domain_names": names, "meta": meta}, &c)
	var e *ngxErr
	if errors.As(err, &e) {
		return c, &ngxErr{code: e.code, msg: "No certificate for " + strings.Join(names, ", ") + ": " + e.msg}
	}
	return c, err
}

// usedBy lists what uses a certificate or an access list.
func (n *Nginx) usedBy(ctx context.Context, field string, id int) ([]string, error) {
	out := []string{}
	for _, k := range ngxKinds {
		rows, err := n.rows(ctx, k)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			in := r.num(field) == id
			l, _ := r["locations"].([]any)
			for _, x := range l {
				if m, ok := x.(map[string]any); ok && ngxRow(m).num(field) == id {
					in = true
				}
			}
			if in {
				out = append(out, r.title(k))
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

func (n *Nginx) certRoutes(mux *http.ServeMux, on func(func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/nginx/dns", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		l := []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Credentials string `json:"credentials"`
		}{}
		if err := n.call(r.Context(), "GET", "/nginx/certificates/dns-providers", nil, &l); err != nil {
			ngxFail(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"dns": l})
	}))
	mux.HandleFunc("POST /api/nginx/certs", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Names, DNS, Credentials string
			Wait                    int // seconds for the DNS change to be seen
			Name, Cert, Key, Chain  string
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if in.Cert != "" || in.Key != "" { // one from elsewhere
			n.do(w, "Adding the certificate", func(ctx context.Context) (any, error) { return n.ownCert(ctx, s, in.Name, in.Cert, in.Key, in.Chain) })
			return
		}
		names, err := ngxNames(in.Names, n.defaults().Domain)
		if err != nil {
			ngxFail(w, err)
			return
		}
		var meta map[string]any
		if in.DNS != "" {
			if strings.TrimSpace(in.Credentials) == "" {
				ngxFail(w, ngxBad("fill in the key from your DNS provider"))
				return
			}
			meta = map[string]any{"dns_challenge": true, "dns_provider": in.DNS, "dns_provider_credentials": in.Credentials}
			if in.Wait > 0 {
				meta["propagation_seconds"] = min(in.Wait, 3600)
			}
		}
		n.do(w, "Asking Let's Encrypt for the certificate", func(ctx context.Context) (any, error) {
			c, err := n.newCert(ctx, names, meta)
			if err == nil {
				L.Infof("nginx", "%s made a certificate for %s", who(s), strings.Join(names, ", "))
			}
			return map[string]any{"id": c.ID}, err
		})
	}))
	mux.HandleFunc("POST /api/nginx/certs/{id}/renew", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		id := atoiOr(r.PathValue("id"), 0)
		n.do(w, "Renewing the certificate", func(ctx context.Context) (any, error) {
			return map[string]bool{"ok": true}, n.call(ctx, "POST", fmt.Sprintf("/nginx/certificates/%d/renew", id), nil, nil)
		})
	}))
	mux.HandleFunc("DELETE /api/nginx/certs/{id}", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		id := atoiOr(r.PathValue("id"), 0)
		n.do(w, "Deleting the certificate", func(ctx context.Context) (any, error) {
			used, err := n.usedBy(ctx, "certificate_id", id)
			if err != nil {
				return nil, err
			}
			if len(used) > 0 {
				return nil, &ngxErr{code: 409, msg: "it's in use by " + someNames(used) + ": give them another certificate first"}
			}
			err = n.call(ctx, "DELETE", fmt.Sprintf("/nginx/certificates/%d", id), nil, nil)
			if err == nil {
				L.Infof("nginx", "%s deleted certificate %d", who(s), id)
			}
			return map[string]bool{"ok": true}, err
		})
	}))
}

// ownCert adds a certificate that was made elsewhere.
func (n *Nginx) ownCert(ctx context.Context, s *Session, name, cert, key, chain string) (any, error) {
	if !strings.Contains(cert, "BEGIN CERTIFICATE") || !strings.Contains(key, "PRIVATE KEY") {
		return nil, ngxBad("paste the certificate and its key, each from its BEGIN line to its END line")
	}
	var c ngxCert
	if err := n.call(ctx, "POST", "/nginx/certificates", map[string]any{"provider": "other", "nice_name": cleanName(name, "My certificate")}, &c); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for _, f := range [][2]string{{"certificate", cert}, {"certificate_key", key}, {"intermediate_certificate", chain}} {
		if strings.TrimSpace(f[1]) == "" {
			continue
		}
		p, _ := mw.CreateFormFile(f[0], f[0]+".pem")
		_, _ = io.WriteString(p, strings.TrimSpace(f[1])+"\n")
	}
	_ = mw.Close()
	if err := n.callWith(ctx, "POST", fmt.Sprintf("/nginx/certificates/%d/upload", c.ID), mw.FormDataContentType(), b.Bytes(), nil); err != nil {
		_ = n.call(ctx, "DELETE", fmt.Sprintf("/nginx/certificates/%d", c.ID), nil, nil)
		return nil, err
	}
	L.Infof("nginx", "%s added a certificate of their own", who(s))
	return map[string]any{"id": c.ID}, nil
}

// someNames is a list for a message: the first few, and how many more.
func someNames(l []string) string {
	if len(l) > 4 {
		return strings.Join(l[:3], ", ") + fmt.Sprintf(" and %d more", len(l)-3)
	}
	return strings.Join(l, ", ")
}

// ---------------------------------------------------------------- access lists

type ngxList struct {
	ID      int             `json:"id"`
	Name    string          `json:"name"`
	Any     bool            `json:"satisfy_any"`
	Pass    bool            `json:"pass_auth"`
	Items   []ngxListUser   `json:"items"`
	Clients []ngxListClient `json:"clients"`
}

type ngxListUser struct {
	User     string `json:"username"`
	Password string `json:"password"` // empty when it comes back from Nginx Proxy Manager
}

type ngxListClient struct {
	Address   string `json:"address"`
	Directive string `json:"directive"` // allow or deny
}

func (n *Nginx) lists(ctx context.Context) ([]ngxList, error) {
	out := []ngxList{}
	return out, n.call(ctx, "GET", "/nginx/access-lists?expand=items,clients", nil, &out)
}

func (n *Nginx) listRoutes(mux *http.ServeMux, on func(func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc) {
	save := on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			ngxList
			Confirm string `json:"confirm"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		id := atoiOr(r.PathValue("id"), 0)
		body := map[string]any{"name": cleanName(in.Name, "Access list"), "satisfy_any": in.Any, "pass_auth": in.Pass}
		users, clients := []ngxListUser{}, []ngxListClient{}
		for _, u := range in.Items {
			if u.User = strings.TrimSpace(u.User); u.User == "" {
				continue
			}
			if id == 0 && u.Password == "" {
				jsonErr(w, 400, fmt.Errorf("give %s a password", u.User))
				return
			}
			users = append(users, u)
		}
		for _, c := range in.Clients {
			if c.Address = strings.TrimSpace(c.Address); c.Address == "" {
				continue
			}
			if c.Directive != "deny" {
				c.Directive = "allow"
			}
			clients = append(clients, c)
		}
		if len(users)+len(clients) == 0 {
			jsonErr(w, 400, errors.New("add at least one address or one name and password: an empty list lets everybody in"))
			return
		}
		body["items"], body["clients"] = users, clients
		if id != 0 {
			if err := n.change(r, s, in.Confirm).confirm("This list decides who gets in to the sites that use it."); err != nil {
				ngxFail(w, err)
				return
			}
		}
		n.do(w, "Saving the list", func(ctx context.Context) (any, error) {
			method, path := "POST", "/nginx/access-lists"
			if id != 0 {
				method, path = "PUT", fmt.Sprintf("/nginx/access-lists/%d", id)
				if in.Any {
					rows, err := n.rows(ctx, ngxKinds[0])
					if err != nil {
						return nil, err
					}
					for _, x := range rows {
						text, _ := cutGate(x.str("advanced_config"))
						if text != "" && (x.num("access_list_id") == id || slices.ContainsFunc(pathsOf(x["locations"]), func(p ngxRow) bool { return p.num("access_list_id") == id })) {
							return nil, ngxBad("%s uses this list and RaidPilot's sign-in. With \"one of the two is enough\", people could get in without that sign-in", x.title(ngxKinds[0]))
						}
					}
				}
			}
			var out ngxList
			err := n.call(ctx, method, path, body, &out)
			if err == nil {
				L.Infof("nginx", "%s saved the access list %s", who(s), body["name"])
			}
			return map[string]any{"id": out.ID}, err
		})
	})
	mux.HandleFunc("POST /api/nginx/lists", save)
	mux.HandleFunc("PUT /api/nginx/lists/{id}", save)
	mux.HandleFunc("DELETE /api/nginx/lists/{id}", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		id := atoiOr(r.PathValue("id"), 0)
		n.do(w, "Deleting the list", func(ctx context.Context) (any, error) {
			used, err := n.usedBy(ctx, "access_list_id", id)
			if err != nil {
				return nil, err
			}
			if len(used) > 0 { // Nginx Proxy Manager would open them to everybody
				return nil, &ngxErr{code: 409, msg: "it protects " + someNames(used) + ": take it off there first"}
			}
			err = n.call(ctx, "DELETE", fmt.Sprintf("/nginx/access-lists/%d", id), nil, nil)
			if err == nil {
				L.Infof("nginx", "%s deleted access list %d", who(s), id)
			}
			return map[string]bool{"ok": true}, err
		})
	}))
}

// ---------------------------------------------------------------- history

// history is Nginx Proxy Manager's own record of changes, whoever made them.
func (n *Nginx) history(ctx context.Context) ([]map[string]any, error) {
	var l []struct {
		At     string `json:"created_on"`
		Type   string `json:"object_type"`
		Action string `json:"action"`
		Meta   ngxRow `json:"meta"`
		User   struct{ Name string }
	}
	if err := n.call(ctx, "GET", "/audit-log?expand=user", nil, &l); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, x := range l {
		what := strings.Join(x.Meta.names(), ", ")
		for _, k := range []string{"nice_name", "name", "email"} {
			what = cmp.Or(what, x.Meta.str(k))
		}
		if p := x.Meta.num("incoming_port"); p > 0 && what == "" {
			what = fmt.Sprintf("port %d", p)
		}
		out = append(out, map[string]any{"at": ngxCert{Expires: x.At}.until().UnixMilli(), "type": x.Type, "action": x.Action, "what": what, "by": x.User.Name})
	}
	return out, nil
}

func (n *Nginx) undoFile() string { return filepath.Join(n.h.cfg.ConfigDir, "hub", "nginx-undo.json") }
