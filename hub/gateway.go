package main

// The gateway: the hub's sign-in in front of other sites on the server (Unraid's page, Nginx Proxy
// Manager, the router), using nginx's auth_request. For every request to such a site nginx asks the
// hub first, and lets it through only on a 204:
//
//  1. Signed out, nginx passes the visitor to /gate/n/signin, which sends a browser on to
//     /gate/start on the hub's own address (and answers anything else with a plain 401).
//  2. /gate/start is the hub's usual sign-in page (login.go). Once signed in to the hub, it sends
//     the browser back to the site with a code: used once, good for a minute, for that site and
//     that browser only.
//  3. The site's reserved path /.s71-gate/cb, which nginx passes to the hub, swaps the code for a
//     cookie on the site's own host.
//
// What keeps it closed:
//   - The hub's session cookie never leaves the hub's host. The site's cookie is another random
//     token, "__Host-" (so no other subdomain can set it), and only good for the site it was made
//     for: not on the hub, not on another site.
//   - It hangs off the hub session it came from, so signing out, removing the device or the panic
//     button ends it at the next request. App tokens are never a browser session, so they can't
//     get one.
//   - Each site has a key in its nginx text. Without it the /gate/n/ addresses answer nothing, so
//     a device on the network can't pass itself off as nginx. nginx sends only the headers listed
//     there, never the visitor's own.
//   - The code is bound to a cookie the site gave this browser at step 1, so a link made in one
//     browser does nothing in another.
//   - The browser is only ever sent to a listed site, at an address put together from the list.
//   - No answer, a locked hub or a site that isn't listed: nginx keeps the site closed.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	gateNginx     = "/gate/n/"    // what nginx calls on the hub
	gateReserved  = "/.s71-gate/" // the path kept for the gateway on each site
	gateCookie    = "__Host-s71_gate"
	gateTryCookie = "__Host-s71_gate_try" // ties a sign-in to the browser that started it
	gateStateTTL  = time.Hour             // from being sent to sign in, to being back
	gateCodeTTL   = time.Minute
	gateMaxSites  = 40
	gateMaxURI    = 1500 // longer addresses open the site's front page after signing in
	gateRounds    = 30   // times one browser may be sent back to one site in loginReqWindow

	gateMaxMinutes = 30 * 24 * 60
)

// GateSite is one protected site.
type GateSite struct {
	ID      string   `json:"id"`
	Host    string   `json:"host"` // unraid.example.com, or with a port
	Label   string   `json:"label"`
	Minutes int      `json:"minutes"`          // how long a sign-in lasts
	Again   bool     `json:"again"`            // ask for the person again, not just for a hub sign-in
	Open    []string `json:"open,omitempty"`   // paths let through without a sign-in, for apps
	Key     string   `json:"key"`              // in the site's nginx text
	Strong  bool     `json:"strong"`           // the password isn't enough: the phone's prompt or a passkey
	Kind    string   `json:"kind,omitempty"`   // "unraid" for Unraid's own pages (unraidweb.go)
	Direct  string   `json:"direct,omitempty"` // Unraid's address at home
}

type GatewayState struct {
	HubURL string     `json:"hubUrl,omitempty"` // where people sign in: https://hub.example.com
	Local  string     `json:"local,omitempty"`  // where nginx reaches the hub: http://192.168.1.10:8080
	Sites  []GateSite `json:"sites,omitempty"`
}

// GateSignIn is one browser let in to one site. It's kept in the browser's hub session (auth.go).
type GateSignIn struct {
	Site string    `json:"site"`
	Hash string    `json:"hash"` // sha256 of the cookie
	IP   string    `json:"ip"`
	At   time.Time `json:"at"`
	Seen time.Time `json:"seen"`
}

type gateCode struct {
	site, try, session, uri string
	person                  string // whose session it is, "" for the owner's
	expires                 time.Time
}

// gateTry is what a browser carries from the site to the hub's sign-in page, signed by the hub.
type gateTry struct {
	Site string `json:"s,omitempty"`
	Try  string `json:"n,omitempty"` // sha256 of the site's gateTryCookie
	URI  string `json:"u,omitempty"`
	At   int64  `json:"t"` // ns
	// For an app that signs in with RaidPilot (oidc.go): its id, and what it asked for.
	App string `json:"a,omitempty"`
	Q   string `json:"q,omitempty"`
}

type Gateway struct {
	h      *Hub
	macKey []byte
	client *http.Client // for Check
	now    func() time.Time

	mu    sync.Mutex
	st    GatewayState // a copy of the settings: nginx asks for every picture and script
	codes map[string]gateCode
	asked map[string]time.Time // site -> when nginx last asked about it
}

func newGateway(h *Hub) *Gateway {
	g := &Gateway{h: h, macKey: make([]byte, 32), codes: map[string]gateCode{}, asked: map[string]time.Time{}, now: time.Now,
		client: &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if _, err := rand.Read(g.macKey); err != nil {
		panic(err)
	}
	g.load()
	return g
}

func (g *Gateway) enabled() bool { return g != nil && envOn("gateway") }

func (g *Gateway) load() {
	st := g.h.store.Get().Gateway
	for _, s := range st.Sites {
		L.Secrets(s.Key)
	}
	g.mu.Lock()
	g.st = st
	g.mu.Unlock()
}

func (g *Gateway) site(id string) (GateSite, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.st.Sites {
		if s.ID == id {
			return s, true
		}
	}
	return GateSite{}, false
}

func (s GateSite) url() string        { return "https://" + s.Host }
func (s GateSite) ttl() time.Duration { return time.Duration(s.Minutes) * time.Minute }

// ---------- the sign-ins, kept in the hub sessions ----------

// LetIn adds a sign-in for a site to a hub session that's still signed in.
func (a *Auth) LetIn(session string, g GateSignIn) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.sessions {
		if s.ID != session || s.App || time.Since(s.Seen) > s.ttl() {
			continue
		}
		// Copied, never changed in place: a copy of the session may be in use. Two tabs coming back
		// at once each get a cookie and only one stays in the browser, so the last few stay valid.
		var same, keep []GateSignIn
		for _, o := range s.Gates {
			switch {
			case time.Since(o.At) > gateMaxMinutes*time.Minute: // no site lets anyone in for longer
			case o.Site == g.Site:
				same = append(same, o)
			default:
				keep = append(keep, o)
			}
		}
		s.Gates = append(append(keep, same[max(0, len(same)-2):]...), g)
		a.dirty = true
		return true
	}
	return false
}

// GateOpen reports whether a site's cookie is good: made for that site, not older than the site
// allows, and its hub session still signed in. person is whose session that is.
func (a *Auth) GateOpen(tok, site string, ttl time.Duration) (person string, ok bool) {
	if len(tok) != 64 {
		return "", false
	}
	hash := hashToken(tok)
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.sessions {
		if s.App || now.Sub(s.Seen) > s.ttl() {
			continue
		}
		for i, g := range s.Gates {
			if g.Hash != hash {
				continue
			}
			if g.Site != site || now.Sub(g.At) > ttl {
				return "", false
			}
			if now.Sub(g.Seen) > 10*time.Minute {
				s.Gates = slices.Clone(s.Gates)
				s.Gates[i].Seen = now
				a.dirty = true
			}
			return s.Person, true
		}
	}
	return "", false
}

// keepGates ends the sign-ins for sites that aren't open to that person any more.
func (a *Auth) keepGates(may func(person, site string) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.sessions {
		if s.Person == "" || len(s.Gates) == 0 {
			continue
		}
		var keep []GateSignIn
		for _, g := range s.Gates {
			if may(s.Person, g.Site) {
				keep = append(keep, g)
			}
		}
		a.dirty = a.dirty || len(keep) < len(s.Gates)
		s.Gates = keep
	}
}

// CloseGates ends the sign-ins for a site: all of them, or one session's.
func (a *Auth) CloseGates(site, session string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, s := range a.sessions {
		if session != "" && s.ID != session {
			continue
		}
		var keep []GateSignIn
		for _, g := range s.Gates {
			if g.Site == site {
				n++
			} else {
				keep = append(keep, g)
			}
		}
		s.Gates = keep
	}
	a.dirty = a.dirty || n > 0
	return n
}

// gateList lists who's let in to a site, the newest sign-in of each hub session.
func (a *Auth) gateList(site GateSite) []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []map[string]any{}
	for _, s := range a.sessions {
		if time.Since(s.Seen) > s.ttl() {
			continue
		}
		var last *GateSignIn
		for i, g := range s.Gates {
			if g.Site == site.ID && time.Since(g.At) <= site.ttl() {
				last = &s.Gates[i]
			}
		}
		if last != nil {
			out = append(out, map[string]any{"session": s.ID, "person": s.Person, "device": s.Device, "ip": last.IP, "at": last.At.UnixMilli(),
				"seen": last.Seen.UnixMilli(), "until": last.At.Add(site.ttl()).UnixMilli()})
		}
	}
	slices.SortFunc(out, func(x, y map[string]any) int { return int(y["at"].(int64) - x["at"].(int64)) })
	return out
}

// ---------- the trip to the sign-in page and back ----------

func (g *Gateway) mac(body string) string {
	m := hmac.New(sha256.New, g.macKey)
	m.Write([]byte("s71-gate-try\n" + body))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (g *Gateway) seal(t gateTry) string {
	b, _ := json.Marshal(t)
	body := base64.RawURLEncoding.EncodeToString(b)
	return body + "." + g.mac(body)
}

// open checks a sealed trip; old is set when it's genuine but took too long.
func (g *Gateway) open(v string) (t gateTry, old bool, err error) {
	bad := errors.New("not a sign-in link of this hub")
	body, sum, ok := strings.Cut(v, ".")
	if !ok || subtle.ConstantTimeCompare([]byte(sum), []byte(g.mac(body))) != 1 {
		return t, false, bad
	}
	b, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil || json.Unmarshal(b, &t) != nil {
		return t, false, bad
	}
	return t, g.now().Sub(time.Unix(0, t.At)) > gateStateTTL, nil
}

// loginFor says what the sign-in page was opened for, from its address; nothing when it's the
// hub's own sign-in.
func (g *Gateway) loginFor(v string) loginFor {
	if v == "" || g == nil {
		return loginFor{}
	}
	t, _, err := g.open(v)
	if err != nil {
		return loginFor{}
	}
	if t.App != "" {
		return g.h.oidc.loginFor(t)
	}
	s, ok := g.site(t.Site)
	if !ok || !g.enabled() {
		return loginFor{}
	}
	return loginFor{Site: s.Label, ID: s.ID, Person: s.Again, Strong: s.Strong, People: s.forPeople() && g.h.openToSome(s.ID)}
}

// issue makes the one-time code that takes a signed-in browser back to the site.
func (g *Gateway) issue(c gateCode) string {
	code := randHex(32)
	now := g.now()
	c.expires = now.Add(gateCodeTTL)
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, x := range g.codes {
		if now.After(x.expires) {
			delete(g.codes, k)
		}
	}
	g.codes[hashToken(code)] = c
	return code
}

// take returns a code's details once.
func (g *Gateway) take(code string) (gateCode, bool) {
	k := hashToken(code)
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.codes[k]
	delete(g.codes, k)
	return c, ok && !g.now().After(c.expires)
}

// cleanURI is the page to go back to, always a path on the site itself.
func cleanURI(raw string) string {
	if len(raw) > gateMaxURI || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, gateReserved) {
		return "/"
	}
	for i := range len(raw) {
		if raw[i] <= ' ' || raw[i] > '~' || raw[i] == '\\' {
			return "/"
		}
	}
	return raw
}

// ---------- paths left open ----------

// plainPath is the path of a raw request address when every server reads it the same way: letters,
// digits and -._~ only, so nothing encoded, no "..", no ";" and no doubled slashes. Anything else
// could mean one path to the hub and another to the site behind it.
func plainPath(raw string) (string, bool) {
	p, _, _ := strings.Cut(raw, "?")
	if !strings.HasPrefix(p, "/") {
		return "", false
	}
	for i := range len(p) {
		c := p[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("/-._~", c) >= 0) {
			return "", false
		}
	}
	segs := strings.Split(p[1:], "/")
	for i, s := range segs {
		if s == "." || s == ".." || s == "" && i < len(segs)-1 {
			return "", false
		}
	}
	return p, true
}

// lets reports whether a request is for a path left open. rewrite is any header the visitor sent
// that some servers take the path from instead: then the path in the address proves nothing.
func (s GateSite) lets(raw, rewrite string) bool {
	if len(s.Open) == 0 || rewrite != "" {
		return false
	}
	p, ok := plainPath(raw)
	return ok && slices.ContainsFunc(s.Open, func(o string) bool { return p == o || strings.HasPrefix(p, o+"/") })
}

// ---------- what nginx calls ----------

// Wrap answers nginx's own calls, whatever host name they carry, before any page of the hub.
func (g *Gateway) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		what, ok := strings.CutPrefix(r.URL.Path, gateNginx)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !g.enabled() {
			jsonErr(w, http.StatusServiceUnavailable, errors.New("the gateway is switched off (ENABLE_GATEWAY=false)"))
			return
		}
		id, key, _ := strings.Cut(r.Header.Get("X-S71-Gate-Key"), ".")
		s, ok := g.site(id)
		if !ok || s.Key == "" || subtle.ConstantTimeCompare([]byte(key), []byte(s.Key)) != 1 {
			L.Once("gate-key:"+clientIP(r), time.Minute, "auth", "warn", "gateway: refused %s: no site has that key. If it's your nginx, paste the site's text again (Settings, Gateway)", clientIP(r))
			jsonErr(w, http.StatusForbidden, errors.New("no protected site has this key"))
			return
		}
		switch {
		case what == "check":
			g.check(w, r, s)
		case what == "signin":
			g.signin(w, r, s)
		case what == "cb" && r.Method == http.MethodGet:
			g.callback(w, r, s)
		default:
			http.NotFound(w, r)
		}
	})
}

func (g *Gateway) signedIn(r *http.Request, s GateSite) bool {
	c, err := r.Cookie(gateCookie)
	if err != nil {
		return false
	}
	person, ok := g.h.auth.GateOpen(c.Value, s.ID, s.ttl())
	return ok && g.h.mayOpenSite(person, s)
}

// check answers auth_request: 204 lets the request through, 401 doesn't.
func (g *Gateway) check(w http.ResponseWriter, r *http.Request, s GateSite) {
	g.mu.Lock()
	g.asked[s.ID] = g.now()
	g.mu.Unlock()
	if g.signedIn(r, s) || s.lets(r.Header.Get("X-S71-Gate-Uri"), r.Header.Get("X-S71-Gate-Rewrite")) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// a challenge no browser knows, so none shows a password box; some HTTP clients fail without one
	w.Header().Set("WWW-Authenticate", `S71-Gateway realm="`+s.Host+`"`)
	w.WriteHeader(http.StatusUnauthorized)
}

// signin is where nginx passes a request that was refused. Someone opening a page is sent to sign
// in; anything else (an app, a script, a form, a picture, a WebSocket) gets a 401 that says why.
func (g *Gateway) signin(w http.ResponseWriter, r *http.Request, s GateSite) {
	method, mode, dest := r.Header.Get("X-S71-Gate-Method"), r.Header.Get("Sec-Fetch-Mode"), r.Header.Get("Sec-Fetch-Dest")
	wantsPage := strings.Contains(r.Header.Get("Accept"), "text/html")
	home := `<a style="color:#ff8c2f" href="` + html.EscapeString(s.url()) + `/" target="_top">Open ` + html.EscapeString(s.Label) + `</a>`
	refuse := func(title, msg string) {
		w.Header().Set("WWW-Authenticate", `S71-Gateway realm="`+s.Host+`"`)
		if wantsPage {
			linkPage(w, http.StatusUnauthorized, title, msg+"<br><br>"+home)
			return
		}
		jsonErr(w, http.StatusUnauthorized, errors.New("not signed in: "+s.Host+" is behind the RaidPilot sign-in. Open "+s.url()+"/ in a browser and sign in"))
	}
	if g.signedIn(r, s) {
		// The refusal came from something else in nginx, such as an access list with a password.
		// Signing in again wouldn't change that, and would go round in circles.
		refuse("Signed in, but nginx says no", "RaidPilot lets you in to "+html.EscapeString(s.Label)+", but nginx has another check on this site, such as an access list. Turn that off there, or don't put this site behind the gateway.")
		return
	}
	top := (method == "GET" || method == "HEAD") && (mode == "navigate" && (dest == "document" || dest == "") || mode == "" && wantsPage)
	if !top {
		refuse("Sign in again", "You're not signed in to "+html.EscapeString(s.Label)+" (any more). If you were sending a form, it didn't go through.")
		return
	}
	g.mu.Lock()
	hub := g.st.HubURL
	g.mu.Unlock()
	// several tabs opening at once share the cookie, so each of them gets back in
	try := ""
	if c, err := r.Cookie(gateTryCookie); err == nil && len(c.Value) == 64 {
		try = c.Value
	} else {
		try = randHex(32)
	}
	http.SetCookie(w, &http.Cookie{Name: gateTryCookie, Value: try, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(gateStateTTL.Seconds())})
	t := gateTry{Site: s.ID, Try: hashToken(try), URI: cleanURI(r.Header.Get("X-S71-Gate-Uri")), At: g.now().UnixNano()}
	w.Header().Set("Location", hub+"/gate/start?r="+g.seal(t))
	w.WriteHeader(http.StatusFound)
}

// visitorIP is the visitor's address, for the records. The request is known to come from nginx, so
// the chain it hands on is used here whatever HUB_TRUST_PROXY says.
func (g *Gateway) visitorIP(r *http.Request) string {
	if a, _ := realClient(r, cloudflareRanges); a.IsValid() {
		return a.String()
	}
	return clientIP(r)
}

// callback swaps the code for the site's cookie. It runs on the site's own host, through nginx.
func (g *Gateway) callback(w http.ResponseWriter, r *http.Request, s GateSite) {
	c, ok := g.take(r.URL.Query().Get("code"))
	try := ""
	if ck, err := r.Cookie(gateTryCookie); err == nil {
		try = hashToken(ck.Value)
	}
	why := ""
	switch {
	case !ok:
		why = "the code was used, ran out or never was one"
	case c.site != s.ID:
		why = "the code was for another site"
	case try == "" || subtle.ConstantTimeCompare([]byte(try), []byte(c.try)) != 1:
		why = "the code was made in another browser"
	case !g.h.mayOpenSite(c.person, s):
		why = "it isn't open to them any more"
	}
	ip := g.visitorIP(r)
	tok := randHex(32)
	if now := time.Now(); why == "" && !g.h.auth.LetIn(c.session, GateSignIn{Site: s.ID, Hash: hashToken(tok), IP: ip, At: now, Seen: now}) {
		why = "the hub sign-in it came from has ended"
	}
	if why != "" {
		if g.signedIn(r, s) { // the Back button, for example
			w.Header().Set("Location", s.url()+"/")
			w.WriteHeader(http.StatusFound)
			return
		}
		L.Once("gate-code:"+ip, 10*time.Second, "auth", "warn", "gateway: sign-in to %s refused from %s: %s", s.Host, ip, why)
		linkPage(w, http.StatusBadRequest, "This sign-in link doesn't work any more", `It works once, for a minute, in the browser it was made in. <a style="color:#ff8c2f" href="`+html.EscapeString(s.url())+`/">Open `+html.EscapeString(s.Label)+`</a> to start again. If this keeps happening, allow cookies for `+html.EscapeString(s.Host)+".")
		return
	}
	x := g.h
	if o := g.h.people.byID(c.person); o != nil {
		x = o.Hub
	}
	L.Infof("auth", "gateway: %s%s opened %s from %s", x.by(), deviceName(r), s.Host, ip)
	x.record(SignInRecord{Method: "gateway", OK: true, Device: deviceName(r), IP: ip, Where: g.h.where(r), Note: s.Label + " (" + s.Host + ")"})
	http.SetCookie(w, &http.Cookie{Name: gateCookie, Value: tok, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(s.ttl().Seconds())})
	w.Header().Set("Location", s.url()+c.uri)
	w.WriteHeader(http.StatusFound)
}

// ---------- on the hub's own address ----------

// fresh reports whether the person showed it's them for this very trip: after it began, and just
// now, since this address stays in the browser's history for whoever sits down there next.
func (g *Gateway) fresh(s *Session, t gateTry, strong bool) bool {
	at := s.Verified
	if strong {
		at = s.Proved
	}
	return at.After(time.Unix(0, t.At)) && g.now().Sub(at) < gateCodeTTL
}

// start is the sign-in page for a site, on the hub's address. Signed in (again, for a site that
// asks for that), the browser goes back to the site with a code. Apps that sign in with RaidPilot
// come here too (oidc.go).
func (g *Gateway) start(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	v := r.URL.Query().Get("r")
	t, old, err := g.open(v)
	if err != nil {
		linkPage(w, http.StatusBadRequest, "This link doesn't work any more", "Open the site you wanted again.")
		return
	}
	if t.App != "" {
		g.h.oidc.start(w, r, t, old)
		return
	}
	if !g.enabled() {
		linkPage(w, http.StatusNotFound, "Not found", "The gateway is switched off on this hub.")
		return
	}
	s, ok := g.site(t.Site)
	if !ok {
		linkPage(w, http.StatusNotFound, "Not listed", "This site isn't behind this hub's sign-in (any more).")
		return
	}
	if old { // left open for hours: start over at the site, which keeps the page asked for
		w.Header().Set("Location", s.url()+t.URI)
		w.WriteHeader(http.StatusFound)
		return
	}
	x, sess := g.h.asWho(r)
	if sess != nil && !g.h.mayOpenSite(x.person, s) { // signing in again as the same person wouldn't help
		notOpen(w, s.Label)
		return
	}
	if sess == nil || sess.App || s.Again && !g.fresh(sess, t, s.Strong) {
		g.page(w, s.Label, s.Again && sess != nil)
		return
	}
	if g.h.logins.limited("gate:"+sess.ID+":"+s.ID, gateRounds) {
		L.Once("gate-round:"+sess.ID, time.Minute, "auth", "warn", "gateway: %s was sent back to %s %d times in 10 minutes: stopped", sess.Device, s.Host, gateRounds)
		linkPage(w, http.StatusTooManyRequests, "Going round in circles", html.EscapeString(s.Label)+" keeps sending you back to sign in. Wait a few minutes. If it goes on, allow cookies for "+html.EscapeString(s.Host)+" in this browser.")
		return
	}
	code := g.issue(gateCode{site: s.ID, try: t.Try, session: sess.ID, person: x.person, uri: t.URI})
	w.Header().Set("Location", s.url()+gateReserved+"cb?code="+code)
	w.WriteHeader(http.StatusFound)
}

// page is the hub's sign-in page, saying what it's for.
func (g *Gateway) page(w http.ResponseWriter, what string, again bool) {
	b, err := webFS.ReadFile("web/login.html")
	if err != nil {
		http.Error(w, "missing page", 500)
		return
	}
	sub := "Sign in to open " + what
	if again {
		sub = what + " asks again: confirm it's you"
	}
	b = []byte(strings.Replace(string(stampAssets(b)), "Sign in to your server", html.EscapeString(sub), 1))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b)
}

// notOpen is what somebody sees at a site or app that isn't open to them.
func notOpen(w http.ResponseWriter, what string) {
	linkPage(w, http.StatusForbidden, "Not open to you", html.EscapeString(what)+" isn't open to you: ask the owner of this RaidPilot. To sign in as somebody else here, sign out in RaidPilot first.")
}

// ---------- settings ----------

var (
	reGateLocal = regexp.MustCompile(`^http://([A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?)(:[0-9]{1,5})?$`)
	reGateHub   = regexp.MustCompile(`^https://([^/:?#@]+)(:[0-9]{1,5})?$`)
	reGateHost  = regexp.MustCompile(`^([^/:?#@]+)(:[0-9]{1,5})?$`)
)

// gateHost checks a site's host name, with a port if it isn't 443.
func gateHost(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.TrimSuffix(strings.TrimPrefix(v, "https://"), "/")
	m := reGateHost.FindStringSubmatch(v)
	if m == nil || !reHost.MatchString(m[1]) || len(m[1]) > 253 {
		return "", errors.New("enter the site's host name, like unraid.example.com")
	}
	if net.ParseIP(m[1]) != nil {
		return "", errors.New("the site needs a name, like unraid.example.com: an IP address has no certificate, so browsers refuse the gateway's cookie")
	}
	return strings.TrimSuffix(v, ":443"), nil
}

func checkGateAddresses(hub, local string) (string, string, error) {
	hub = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(hub)), "/")
	local = strings.TrimSuffix(strings.TrimSpace(local), "/")
	if m := reGateHub.FindStringSubmatch(hub); m == nil || !reHost.MatchString(m[1]) {
		return "", "", errors.New("enter the hub's own address with https, like https://hub.example.com")
	}
	if !reGateLocal.MatchString(local) {
		return "", "", errors.New("enter the address nginx reaches the hub at, like http://192.168.1.10:8080")
	}
	return hub, local, nil
}

// checkGateSite cleans up a site from the form; others are the ones listed already.
func checkGateSite(in GateSite, hub string, others []GateSite) (GateSite, error) {
	var err error
	if in.Host, err = gateHost(in.Host); err != nil {
		return in, err
	}
	name := hostOnly(in.Host)
	if name == hostOnly(strings.TrimPrefix(hub, "https://")) {
		return in, errors.New("that's the hub's own address: it has this sign-in already")
	}
	for _, o := range others {
		if o.ID != in.ID && hostOnly(o.Host) == name { // browsers share a host's cookies between its ports
			return in, errors.New(o.Host + " is listed already")
		}
	}
	in.Label = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, in.Label)
	in.Label = cleanName(in.Label, name)
	if in.Minutes < 5 || in.Minutes > gateMaxMinutes {
		return in, errors.New("a sign-in can last from 5 minutes to 30 days")
	}
	var open []string
	for _, p := range in.Open {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		p = "/" + strings.Trim(p, "/")
		if _, ok := plainPath(p); !ok || p == "/" || strings.HasPrefix(p+"/", gateReserved) {
			return in, fmt.Errorf("%q can't be left open: enter a path such as /graphql, with letters, digits and - . _ ~ only", p)
		}
		if !slices.Contains(open, p) {
			open = append(open, p)
		}
	}
	if len(open) > 10 {
		return in, errors.New("leave at most 10 paths open")
	}
	in.Open = open
	in.Again = in.Again || in.Strong
	switch in.Kind {
	case "":
		in.Direct = ""
	case gateUnraid:
		if err := checkUnraidSite(&in); err != nil {
			return in, err
		}
	default:
		return in, errors.New("no such kind of site")
	}
	return in, nil
}

// suggest fills in the addresses the first time.
func (g *Gateway) suggest(r *http.Request) (hub, local string) {
	if u := strings.TrimRight(env("HUB_PUBLIC_URL", ""), "/"); strings.HasPrefix(u, "https://") {
		hub = u
	} else if isHTTPS(r) {
		hub = requestOrigin(r)
	}
	for _, u := range []string{"http://" + r.Host, env("UNRAID_URL", "")} {
		p, err := url.Parse(u)
		if err != nil {
			continue
		}
		if a, err := netip.ParseAddr(p.Hostname()); err == nil && a.Is4() && isLocalAddr(a) && !a.IsLoopback() {
			port := portOf(g.h.cfg.Listen)
			if u == "http://"+r.Host && p.Port() != "" {
				port = p.Port()
			}
			return hub, "http://" + a.String() + ":" + port
		}
	}
	return hub, ""
}

// probe opens a site from the hub, signed out, to see whether nginx really asks first.
func (g *Gateway) probe(s GateSite) (state, text string) {
	g.mu.Lock()
	hub, local := g.st.HubURL, g.st.Local
	g.mu.Unlock()
	req, err := http.NewRequest(http.MethodGet, s.url()+"/", nil)
	if err != nil {
		return "unknown", err.Error()
	}
	req.Header.Set("Accept", "text/html")
	req.Header.Set("User-Agent", "S71-Hub/"+version)
	res, err := g.client.Do(req)
	if err != nil {
		return "unknown", "The hub couldn't open " + s.url() + " itself: " + err.Error() + ". Try it in a private window: it should ask you to sign in."
	}
	_ = res.Body.Close()
	switch loc := res.Header.Get("Location"); {
	case res.StatusCode == http.StatusFound && strings.HasPrefix(loc, hub+"/gate/start?"):
		return "ok", "Signed out, " + s.Host + " asks for the hub's sign-in."
	case res.StatusCode == http.StatusServiceUnavailable || res.StatusCode == http.StatusInternalServerError:
		return "closed", fmt.Sprintf("Closed to everyone (HTTP %d): nginx gets no answer from the hub at %s. Check that address, then paste the site's nginx text again.", res.StatusCode, local)
	case res.StatusCode == http.StatusForbidden:
		return "closed", "Closed to everyone (HTTP 403): the nginx text has an old key, or something else there refuses. Paste the site's nginx text again."
	case res.StatusCode == http.StatusUnauthorized:
		return "closed", "Closed, but nginx asks for a password of its own (HTTP 401). Take the access list off this site."
	}
	return "open", fmt.Sprintf("NOT protected: it answers without a sign-in (HTTP %d). Paste the site's nginx text, and check that the site has no access list set to Satisfy Any.", res.StatusCode)
}

func (g *Gateway) view(r *http.Request) map[string]any {
	g.mu.Lock()
	st := g.st
	asked := map[string]int64{}
	for k, t := range g.asked {
		asked[k] = t.UnixMilli()
	}
	g.mu.Unlock()
	sites := []map[string]any{}
	for _, s := range st.Sites {
		open := s.Open
		if open == nil {
			open = []string{}
		}
		in := g.h.auth.gateList(s)
		for _, x := range in {
			if id := x["person"].(string); id != "" {
				p, _ := g.h.people.person(id)
				x["person"] = p.shown()
			}
		}
		sites = append(sites, map[string]any{"id": s.ID, "host": s.Host, "label": s.Label, "minutes": s.Minutes, "again": s.Again, "strong": s.Strong, "kind": s.Kind, "direct": s.Direct, "open": open,
			"asked": asked[s.ID], "signIns": in})
	}
	hub, local := g.suggest(r)
	return map[string]any{"enabled": g.enabled(), "nginx": g.h.nginx.Connected(), "hubUrl": st.HubURL, "local": st.Local, "suggestHub": hub, "suggestLocal": local, "suggestUnraid": unraidHome(), "sites": sites,
		"phones": len(g.h.store.Get().UnlockKeys), "passkeys": len(g.h.store.Get().Login.Passkeys),
		"codeKind": map[bool]string{true: "totp", false: "password"}[g.h.auth.secondStep() != nil]}
}

// browserOnly keeps the gateway's settings to a signed-in browser: they decide who gets in where,
// and an app's token must not.
func (g *Gateway) browserOnly(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
	return g.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if s.App {
			jsonErr(w, http.StatusForbidden, errors.New("apps can't see or change the gateway: use the hub in a browser"))
			return
		}
		fn(w, r, s)
	})
}

func (g *Gateway) update(fn func(st *GatewayState) error) error {
	err := g.h.store.Update(func(s *State) error { return fn(&s.Gateway) })
	g.load()
	return err
}

var errNoSite = errors.New("no such site")

func (g *Gateway) routes(mux *http.ServeMux) {
	if g == nil {
		return
	}
	mux.HandleFunc("GET /gate/start", g.start)
	mux.HandleFunc("GET /api/gateway", g.browserOnly(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, g.view(r))
	}))
	mux.HandleFunc("PUT /api/gateway", g.browserOnly(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ HubURL, Local, Code string }
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		hub, local, err := checkGateAddresses(in.HubURL, in.Local)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		if err := g.h.checkCode(r, in.Code); err != nil {
			jsonErr(w, 403, err)
			return
		}
		if err := g.update(func(st *GatewayState) error { st.HubURL, st.Local = hub, local; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Warnf("auth", "gateway: addresses set to %s (sign-in) and %s (nginx) by %s", hub, local, who(s))
		writeJSON(w, 200, g.view(r))
	}))
	save := g.browserOnly(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			GateSite
			Code string
		}
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		in.GateSite.ID, in.GateSite.Key = r.PathValue("id"), "" // never from the form
		id := in.GateSite.ID
		if old, ok := g.site(id); ok {
			in.GateSite.Kind = old.Kind // what it is doesn't change
		}
		g.mu.Lock()
		cur := g.st
		g.mu.Unlock()
		if cur.HubURL == "" || cur.Local == "" {
			jsonErr(w, 409, errors.New("set the two addresses first"))
			return
		}
		site, err := checkGateSite(in.GateSite, cur.HubURL, cur.Sites)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		if err := g.h.checkCode(r, in.Code); err != nil {
			jsonErr(w, 403, err)
			return
		}
		signOut := false
		err = g.update(func(st *GatewayState) error {
			// again under the lock, against the list as it is now
			if site, err = checkGateSite(site, st.HubURL, st.Sites); err != nil {
				return err
			}
			if id == "" {
				if len(st.Sites) >= gateMaxSites {
					return fmt.Errorf("there are %d sites already: remove one first", gateMaxSites)
				}
				site.ID, site.Key = randHex(4), randHex(32)
				st.Sites = append(st.Sites, site)
				return nil
			}
			i := slices.IndexFunc(st.Sites, func(o GateSite) bool { return o.ID == id })
			if i < 0 {
				return errNoSite
			}
			old := st.Sites[i]
			site.Key = old.Key
			signOut = old.Host != site.Host || site.Again && !old.Again || site.Strong && !old.Strong // the old sign-ins asked for less
			st.Sites[i] = site
			return nil
		})
		if err != nil {
			jsonErr(w, map[bool]int{true: 404, false: 409}[errors.Is(err, errNoSite)], err)
			return
		}
		if signOut {
			g.h.auth.CloseGates(site.ID, "")
		}
		L.Warnf("auth", "gateway: %s (%s) %s by %s", site.Label, site.Host, map[bool]string{true: "added", false: "changed"}[id == ""], who(s))
		writeJSON(w, 200, map[string]any{"id": site.ID})
	})
	mux.HandleFunc("POST /api/gateway/sites", save)
	mux.HandleFunc("PUT /api/gateway/sites/{id}", save)
	// a removed site stays closed until its text is taken out of nginx, so this needs no code
	mux.HandleFunc("DELETE /api/gateway/sites/{id}", g.browserOnly(func(w http.ResponseWriter, r *http.Request, s *Session) {
		site, ok := g.site(r.PathValue("id"))
		if !ok {
			jsonErr(w, 404, errNoSite)
			return
		}
		if err := g.update(func(st *GatewayState) error {
			st.Sites = slices.DeleteFunc(st.Sites, func(o GateSite) bool { return o.ID == site.ID })
			return nil
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		g.h.auth.CloseGates(site.ID, "")
		L.Warnf("auth", "gateway: %s (%s) removed by %s", site.Label, site.Host, who(s))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	// ?session= ends one browser's sign-in, otherwise everyone's
	mux.HandleFunc("DELETE /api/gateway/sites/{id}/signins", g.browserOnly(func(w http.ResponseWriter, r *http.Request, s *Session) {
		site, ok := g.site(r.PathValue("id"))
		if !ok {
			jsonErr(w, 404, errNoSite)
			return
		}
		n := g.h.auth.CloseGates(site.ID, r.URL.Query().Get("session"))
		L.Infof("auth", "gateway: sign-ins to %s ended by %s", site.Host, who(s))
		writeJSON(w, 200, map[string]any{"ended": n})
	}))
	mux.HandleFunc("GET /api/gateway/sites/{id}/nginx", g.browserOnly(func(w http.ResponseWriter, r *http.Request, s *Session) {
		site, ok := g.site(r.PathValue("id"))
		if !ok {
			jsonErr(w, 404, errNoSite)
			return
		}
		g.mu.Lock()
		local := g.st.Local
		g.mu.Unlock()
		writeJSON(w, 200, map[string]any{"npm": gateNPM(site, local), "nginx": gateServer(site, local)})
	}))
	mux.HandleFunc("POST /api/gateway/sites/{id}/check", g.browserOnly(func(w http.ResponseWriter, r *http.Request, s *Session) {
		site, ok := g.site(r.PathValue("id"))
		if !ok {
			jsonErr(w, 404, errNoSite)
			return
		}
		state, text := g.probe(site)
		writeJSON(w, 200, map[string]any{"state": state, "text": text, "also": g.unraidSays(site)})
	}))
}
