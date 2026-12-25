package main

// Sign in with RaidPilot: other apps on the server (Immich, Jellyfin, Open WebUI, Paperless) take the
// hub's sign-in as theirs, over OpenID Connect. The hub is the provider, with the one flow that all
// of them speak: the authorization code flow, signed with RS256, with PKCE when the app uses it.
//
//  1. The app sends the browser to /oidc/authorize. Signed out, that's the hub's usual sign-in page
//     (/gate/start, shared with the gateway).
//  2. Signed in, the browser goes back to the app with a code: used once, good for a minute.
//  3. The app swaps the code for a token itself, server to server, with its secret: who it is.
//
// What keeps it closed:
//   - Only apps the owner added, each with a random secret. The hub keeps the secret's hash.
//   - The browser is only ever sent to an address listed for that app, letter for letter. An app or
//     address that isn't listed gets a page here, never a redirect.
//   - It's the owner's sign-in. Somebody in people.go gets into an app only when the owner opened it to
//     them, and that's asked again when the code is swapped and when the token is used.
//   - What an app hears is the name, the username, the e-mail address and the group. All of them are
//     the owner's to set: apps find an account by its e-mail address, so nobody may choose their own.
//   - The token is for asking who this is, for an hour. It opens nothing on the hub.
//
// After that the app keeps a sign-in of its own, which ends there and not here.

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math/big"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	oidcTokenTTL = time.Hour
	oidcMostApps = 40
	oidcMostBack = 12
	oidcMaxQuery = 4000 // what an app may send along: its state and nonce are the long ones

	groupOwner  = "raidpilot-admins" // the owner
	groupPeople = "raidpilot-users"  // everybody, the owner too
)

// OIDCApp is one app that takes the hub's sign-in.
type OIDCApp struct {
	ID      string    `json:"id"` // its client ID
	Name    string    `json:"name"`
	Kind    string    `json:"kind,omitempty"` // which app it is, for the steps the page shows
	URL     string    `json:"url,omitempty"`  // where people open it
	Back    []string  `json:"back"`           // the addresses the browser may be sent back to
	Hash    string    `json:"hash"`           // sha256 of its secret
	Again   bool      `json:"again,omitempty"`
	Strong  bool      `json:"strong,omitempty"`
	Created time.Time `json:"created"`
	Used    time.Time `json:"used,omitzero"`
}

type OIDCState struct {
	Issuer string    `json:"issuer,omitempty"` // the hub's own https address
	Key    string    `json:"key,omitempty"`    // PKCS #8, base64
	Sub    string    `json:"sub,omitempty"`    // the owner's id in the apps
	Mail   string    `json:"mail,omitempty"`   // the owner's address
	Apps   []OIDCApp `json:"apps,omitempty"`
}

// oidcAsk is what an app asks for: the parameters of /oidc/authorize, once they're checked.
type oidcAsk struct {
	App       OIDCApp
	Back      string
	State     string
	Nonce     string
	Challenge string
	Scope     []string
	Quiet     bool // prompt=none: no page, a yes or a no
	Again     bool // prompt=login
	MaxAge    int  // seconds since they last showed it's them; -1 for any
}

type oidcCode struct {
	oidcAsk
	person  string // "" for the owner
	at      time.Time
	expires time.Time
	token   string // the hash of the token it gave: a code used twice takes that back
	twice   bool   // also when both came at the same moment
}

type oidcToken struct {
	app, person string
	scope       []string
	expires     time.Time
}

type OIDC struct {
	h      *Hub
	now    func() time.Time
	mu     sync.Mutex
	codes  map[string]*oidcCode // by hash, like the tokens
	tokens map[string]oidcToken
	key    *rsa.PrivateKey // read from, and kept with, keyText
	text   string
}

func newOIDC(h *Hub) *OIDC {
	return &OIDC{h: h, now: time.Now, codes: map[string]*oidcCode{}, tokens: map[string]oidcToken{}}
}

func (o *OIDC) app(id string) (OIDCApp, bool) {
	if o == nil || id == "" {
		return OIDCApp{}, false
	}
	for _, a := range o.h.store.Get().OIDC.Apps {
		if a.ID == id {
			return a, true
		}
	}
	return OIDCApp{}, false
}

// ---------- who may open what ----------

// asWho is the hub and the session a browser's request came with: the owner's, or somebody else's.
func (h *Hub) asWho(r *http.Request) (*Hub, *Session) {
	if id := h.auth.whose(r); id != "" {
		if o := h.people.byID(id); o != nil {
			return o.Hub, o.auth.Session(r)
		}
		return h, nil
	}
	return h, h.auth.Session(r)
}

// mayEnter says whether somebody may open a site behind the gateway or an app here, by its id: the
// owner may, others what the owner opened to them. Ask mayOpenSite or mayOpenApp instead, which know
// what can't be opened to anybody.
func (h *Hub) mayEnter(person, door string) bool {
	if person == "" {
		return true
	}
	if h.people == nil {
		return false
	}
	x, ok := h.people.person(person)
	return ok && slices.Contains(x.Doors, door) && !strings.EqualFold(x.User, h.cfg.User)
}

func (h *Hub) mayOpenSite(person string, s GateSite) bool {
	return person == "" || s.forPeople() && h.mayEnter(person, s.ID)
}

func (h *Hub) mayOpenApp(person string, a OIDCApp) bool {
	return person == "" || !a.Strong && h.mayEnter(person, a.ID)
}

// Door is another site or app that can be opened to people.
type Door struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	App  bool   `json:"app"` // signs in with RaidPilot, and hears who it is
}

// doors are the sites and apps that can be opened to people. What takes more than a password is the
// owner's alone, and so are Unraid's own pages.
func (h *Hub) doors() []Door {
	out := []Door{}
	st := h.store.Get()
	for _, s := range st.Gateway.Sites {
		if s.forPeople() {
			out = append(out, Door{ID: s.ID, Name: s.Label, URL: s.url() + "/"})
		}
	}
	for _, a := range st.OIDC.Apps {
		if !a.Strong {
			out = append(out, Door{ID: a.ID, Name: a.Name, URL: a.URL, App: true})
		}
	}
	return out
}

// doorsOf are the ones open to somebody.
func (h *Hub) doorsOf(x Person) []Door {
	return slices.DeleteFunc(h.doors(), func(d Door) bool { return !slices.Contains(x.Doors, d.ID) })
}

func (s GateSite) forPeople() bool { return !s.Strong && s.Kind == "" }

// ---------- the key ----------

// signer is the key that signs who somebody is, made the first time it's needed.
func (o *OIDC) signer() (*rsa.PrivateKey, error) {
	text := o.h.store.Get().OIDC.Key
	o.mu.Lock()
	defer o.mu.Unlock()
	if text == "" {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, err
		}
		b, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			return nil, err
		}
		if err := o.h.store.Update(func(st *State) error {
			if st.OIDC.Key == "" {
				st.OIDC.Key = base64.StdEncoding.EncodeToString(b)
			}
			text = st.OIDC.Key
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if o.key != nil && o.text == text {
		return o.key, nil
	}
	b, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, errors.New("the sign-in key can't be read")
	}
	k, err := x509.ParsePKCS8PrivateKey(b)
	if err != nil {
		return nil, fmt.Errorf("the sign-in key can't be read: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("the sign-in key isn't an RSA key")
	}
	o.key, o.text = rk, text
	return rk, nil
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// jwk is the public half, as apps read it. Its name is its thumbprint (RFC 7638).
func jwk(k *rsa.PublicKey) map[string]any {
	e, n := b64url(big.NewInt(int64(k.E)).Bytes()), b64url(k.N.Bytes())
	sum := sha256.Sum256([]byte(`{"e":"` + e + `","kty":"RSA","n":"` + n + `"}`))
	return map[string]any{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": b64url(sum[:]), "n": n, "e": e}
}

func signJWT(k *rsa.PrivateKey, claims map[string]any) (string, error) {
	head, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": jwk(&k.PublicKey)["kid"]})
	body, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	text := b64url(head) + "." + b64url(body)
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return text + "." + b64url(sig), nil
}

// ---------- what an app asks ----------

// oidcNo is a refusal that the app hears about, in the words of the protocol.
type oidcNo struct{ code, text string }

func (e *oidcNo) Error() string { return e.text }

// read checks what an app asks for. An error that is an *oidcNo is for the app; any other means the
// browser mustn't be sent anywhere.
func (o *OIDC) read(q url.Values) (oidcAsk, error) {
	a := oidcAsk{MaxAge: -1}
	for _, k := range []string{"client_id", "redirect_uri", "response_type", "scope", "state", "nonce", "code_challenge", "code_challenge_method", "prompt", "max_age", "response_mode"} {
		if len(q[k]) > 1 {
			return a, errors.New("The app sent " + k + " twice.")
		}
	}
	app, ok := o.app(q.Get("client_id"))
	if !ok {
		return a, errors.New("No app with this client ID is set up here (any more). The owner of this RaidPilot adds apps under Settings, Sign-in for apps.")
	}
	a.App, a.Back = app, q.Get("redirect_uri")
	if !slices.Contains(app.Back, a.Back) {
		back := a.Back
		if len(back) > 300 {
			back = back[:300] + "…"
		}
		if back == "" {
			back = "nothing"
		}
		return a, errors.New(app.Name + " asked to be sent back to an address that isn't on its list: " + back + " . If that's right, the owner of this RaidPilot adds it under Settings, Sign-in for apps.")
	}
	a.State, a.Nonce = q.Get("state"), q.Get("nonce")
	no := func(code, text string) (oidcAsk, error) { return a, &oidcNo{code, text} }
	switch {
	case q.Has("request"):
		return no("request_not_supported", "request objects aren't supported")
	case q.Has("request_uri"):
		return no("request_uri_not_supported", "request objects aren't supported")
	case q.Get("response_type") != "code":
		return no("unsupported_response_type", "only the authorization code flow is supported: response_type=code")
	case q.Get("response_mode") != "" && q.Get("response_mode") != "query":
		return no("invalid_request", "only response_mode=query is supported")
	}
	for _, s := range strings.Fields(q.Get("scope")) {
		if slices.Contains(oidcScopes, s) && !slices.Contains(a.Scope, s) {
			a.Scope = append(a.Scope, s)
		}
	}
	if !slices.Contains(a.Scope, "openid") {
		return no("invalid_scope", "the scope has to have openid in it")
	}
	a.Challenge = q.Get("code_challenge")
	if a.Challenge != "" && (q.Get("code_challenge_method") != "S256" || !reChallenge.MatchString(a.Challenge)) {
		return no("invalid_request", "only code_challenge_method=S256 is supported")
	}
	if a.Challenge == "" && q.Get("code_challenge_method") != "" {
		return no("invalid_request", "code_challenge is missing")
	}
	prompt := strings.Fields(q.Get("prompt"))
	a.Quiet, a.Again = slices.Contains(prompt, "none"), slices.Contains(prompt, "login")
	if a.Quiet && len(prompt) > 1 {
		return no("invalid_request", "prompt=none goes with nothing else")
	}
	if v := q.Get("max_age"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return no("invalid_request", "max_age isn't a number of seconds")
		}
		a.MaxAge = n
	}
	return a, nil
}

var (
	oidcScopes  = []string{"openid", "profile", "email", "groups"}
	reChallenge = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	reVerifier  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

// back sends the browser back to the app with an answer.
func (o *OIDC) back(w http.ResponseWriter, a oidcAsk, answer url.Values) {
	if a.State != "" {
		answer.Set("state", a.State)
	}
	answer.Set("iss", o.h.store.Get().OIDC.Issuer)
	sep := "?"
	if strings.Contains(a.Back, "?") {
		sep = "&"
	}
	w.Header().Set("Location", a.Back+sep+answer.Encode())
	w.WriteHeader(http.StatusFound)
}

func (o *OIDC) refuse(w http.ResponseWriter, a oidcAsk, err error) {
	var no *oidcNo
	if errors.As(err, &no) {
		o.back(w, a, url.Values{"error": {no.code}, "error_description": {no.text}})
		return
	}
	linkPage(w, http.StatusBadRequest, "This app can't sign in here", html.EscapeString(err.Error()))
}

// verifiedAt is when the person last showed it's them; for a sign-in approved on another page of the
// hub, when that was.
func (s *Session) verifiedAt() time.Time {
	if s.Verified.IsZero() {
		return s.Created
	}
	return s.Verified
}

// loginFor says what the sign-in page was opened for (gateway.go).
func (o *OIDC) loginFor(t gateTry) loginFor {
	q, err := url.ParseQuery(t.Q)
	if err != nil {
		return loginFor{}
	}
	a, err := o.read(q)
	if err != nil {
		return loginFor{}
	}
	return loginFor{Site: a.App.Name, ID: a.App.ID, Person: a.App.Again || a.Again || a.MaxAge >= 0, Strong: a.App.Strong, People: !a.App.Strong && o.h.openToSome(a.App.ID)}
}

// openToSome says whether somebody besides the owner may open it.
func (h *Hub) openToSome(door string) bool {
	return slices.ContainsFunc(h.people.all(), func(x *Hub) bool { return h.mayEnter(x.person, door) })
}

// enough says whether a session will do for what's asked, without asking for the person again.
func (o *OIDC) enough(s *Session, a oidcAsk) bool {
	return s != nil && !s.App && !a.App.Again && !a.App.Strong && !a.Again && (a.MaxAge < 0 || o.now().Sub(s.verifiedAt()) <= time.Duration(a.MaxAge)*time.Second)
}

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

// authorize is where an app sends the browser.
func (o *OIDC) authorize(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	if r.Method == http.MethodPost { // some apps send a form: the sign-in cookie comes only with a link
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if r.ParseForm() != nil || len(r.PostForm) == 0 {
			linkPage(w, http.StatusBadRequest, "This app can't sign in here", "The app sent something that can't be read.")
			return
		}
		w.Header().Set("Location", "/oidc/authorize?"+r.PostForm.Encode())
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	if len(r.URL.RawQuery) > oidcMaxQuery {
		linkPage(w, http.StatusBadRequest, "This app can't sign in here", "The app's request is too long.")
		return
	}
	a, err := o.read(r.URL.Query())
	if err != nil {
		o.refuse(w, a, err)
		return
	}
	x, s := o.h.asWho(r)
	if o.enough(s, a) {
		o.let(w, r, a, x, s)
		return
	}
	if a.Quiet {
		o.refuse(w, a, &oidcNo{"login_required", "not signed in to RaidPilot"})
		return
	}
	w.Header().Set("Location", "/gate/start?r="+o.h.gateway.seal(gateTry{App: a.App.ID, Q: r.URL.RawQuery, At: o.h.gateway.now().UnixNano()}))
	w.WriteHeader(http.StatusFound)
}

// start is the sign-in page for an app (gateway.go's address): once signed in, on to the app.
func (o *OIDC) start(w http.ResponseWriter, r *http.Request, t gateTry, old bool) {
	if old { // left open for hours
		linkPage(w, http.StatusBadRequest, "This took too long", "Open the app again and sign in there.")
		return
	}
	q, err := url.ParseQuery(t.Q)
	if err != nil {
		linkPage(w, http.StatusBadRequest, "This link doesn't work any more", "Open the app again.")
		return
	}
	a, err := o.read(q) // checked again: the app may have been changed since
	if err != nil {
		o.refuse(w, a, err)
		return
	}
	x, s := o.h.asWho(r)
	if !o.enough(s, a) && (s == nil || s.App || !o.h.gateway.fresh(s, t, a.App.Strong)) {
		o.h.gateway.page(w, a.App.Name, s != nil)
		return
	}
	o.let(w, r, a, x, s)
}

// let sends a signed-in browser back to the app with a code, when they may open it.
func (o *OIDC) let(w http.ResponseWriter, r *http.Request, a oidcAsk, x *Hub, s *Session) {
	if !o.h.mayOpenApp(x.person, a.App) {
		if a.Quiet {
			o.refuse(w, a, &oidcNo{"access_denied", "not open to this person"})
			return
		}
		notOpen(w, a.App.Name)
		return
	}
	if o.h.logins.limited("gate:"+s.ID+":"+a.App.ID, gateRounds) {
		L.Once("gate-round:"+s.ID, time.Minute, "auth", "warn", "sign-in for apps: %s was sent back to %s %d times in 10 minutes: stopped", s.Device, a.App.Name, gateRounds)
		linkPage(w, http.StatusTooManyRequests, "Going round in circles", html.EscapeString(a.App.Name)+" keeps sending you back to sign in. Wait a few minutes. If it goes on, check the app's own log: it may not accept the answer.")
		return
	}
	code := randHex(32)
	now := o.now()
	o.mu.Lock()
	for k, c := range o.codes {
		if now.Sub(c.expires) > 10*time.Minute { // used ones are kept a while, to notice a second use
			delete(o.codes, k)
		}
	}
	o.codes[hashToken(code)] = &oidcCode{oidcAsk: a, person: x.person, at: s.verifiedAt(), expires: now.Add(gateCodeTTL)}
	o.mu.Unlock()
	L.Infof("auth", "sign-in for apps: %s%s opened %s from %s", x.by(), s.Device, a.App.Name, clientIP(r))
	x.record(SignInRecord{Method: "gateway", OK: true, Device: deviceName(r), IP: clientIP(r), Where: o.h.where(r), Note: a.App.Name})
	o.back(w, a, url.Values{"code": {code}})
}

// ---------- what an app's server asks ----------

func oidcErr(w http.ResponseWriter, status int, code, text string) {
	writeJSON(w, status, map[string]any{"error": code, "error_description": text})
}

// caller checks an app's ID and secret, sent as a password or in the form.
func (o *OIDC) caller(r *http.Request) (OIDCApp, bool) {
	id, secret := r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	if u, p, ok := r.BasicAuth(); ok {
		if secret != "" || id != "" && id != u {
			return OIDCApp{}, false
		}
		id, secret = u, p // hexadecimal, both of them: the same with or without the encoding
	}
	a, ok := o.app(id)
	return a, ok && a.Hash != "" && subtle.ConstantTimeCompare([]byte(hashToken(secret)), []byte(a.Hash)) == 1
}

// token swaps a code for who it is.
func (o *OIDC) token(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oidcErr(w, http.StatusBadRequest, "invalid_request", "the form can't be read")
		return
	}
	a, ok := o.caller(r)
	if !ok {
		L.Once("oidc-secret:"+clientIP(r), time.Minute, "auth", "warn", "sign-in for apps: refused %s: the client ID or secret is wrong", clientIP(r))
		w.Header().Set("WWW-Authenticate", `Basic realm="RaidPilot"`)
		oidcErr(w, http.StatusUnauthorized, "invalid_client", "the client ID or the secret is wrong")
		return
	}
	if g := r.PostForm.Get("grant_type"); g != "authorization_code" {
		oidcErr(w, http.StatusBadRequest, "unsupported_grant_type", "only authorization_code is supported")
		return
	}
	now := o.now()
	k := hashToken(r.PostForm.Get("code"))
	verifier := r.PostForm.Get("code_verifier")
	why := ""
	o.mu.Lock()
	c := o.codes[k]
	switch {
	case c == nil:
		why = "the code ran out or never was one"
	case c.App.ID != a.ID: // left alone: it isn't theirs to use up
		why = "the code was for another app"
	case c.token != "":
		why = "the code was used already"
		delete(o.tokens, c.token)
		c.twice = true
	case now.After(c.expires):
		why = "the code ran out"
	case c.Back != r.PostForm.Get("redirect_uri"):
		why = "redirect_uri isn't the one the code was asked with"
	case c.Challenge == "" && verifier != "":
		why = "code_verifier came without a code_challenge before it"
	case c.Challenge != "" && !pkceOK(c.Challenge, verifier):
		why = "code_verifier doesn't fit"
	}
	tok := randHex(32)
	if c != nil && c.App.ID == a.ID && c.token == "" {
		c.token = hashToken(tok) // used up, whatever came of it
	}
	o.mu.Unlock()
	if why == "" && !o.h.mayOpenApp(c.person, a) {
		why = "this app isn't open to them any more"
	}
	if why != "" {
		L.Warnf("auth", "sign-in for apps: %s was refused: %s", a.Name, why)
		oidcErr(w, http.StatusBadRequest, "invalid_grant", why)
		return
	}
	key, err := o.signer()
	if err != nil {
		L.Errorf("auth", "sign-in for apps: %v", err)
		oidcErr(w, http.StatusInternalServerError, "server_error", "the hub couldn't sign the answer")
		return
	}
	st := o.h.store.Get().OIDC
	claims := o.claims(c.person, c.Scope)
	claims["iss"], claims["aud"] = st.Issuer, a.ID
	claims["iat"], claims["exp"], claims["auth_time"] = now.Unix(), now.Add(oidcTokenTTL).Unix(), c.at.Unix()
	half := sha256.Sum256([]byte(tok))
	claims["at_hash"] = b64url(half[:16])
	if c.Nonce != "" {
		claims["nonce"] = c.Nonce
	}
	id, err := signJWT(key, claims)
	if err != nil {
		oidcErr(w, http.StatusInternalServerError, "server_error", "the hub couldn't sign the answer")
		return
	}
	o.mu.Lock()
	for k, t := range o.tokens {
		if now.After(t.expires) {
			delete(o.tokens, k)
		}
	}
	twice := c.twice
	if !twice {
		o.tokens[hashToken(tok)] = oidcToken{app: a.ID, person: c.person, scope: c.Scope, expires: now.Add(oidcTokenTTL)}
	}
	o.mu.Unlock()
	if twice {
		oidcErr(w, http.StatusBadRequest, "invalid_grant", "the code was used already")
		return
	}
	_ = o.h.store.Update(func(st *State) error {
		for i := range st.OIDC.Apps {
			if st.OIDC.Apps[i].ID == a.ID {
				st.OIDC.Apps[i].Used = time.Now()
			}
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"access_token": tok, "token_type": "Bearer", "expires_in": int(oidcTokenTTL.Seconds()), "id_token": id, "scope": strings.Join(c.Scope, " ")})
}

func pkceOK(challenge, verifier string) bool {
	sum := sha256.Sum256([]byte(verifier))
	return reVerifier.MatchString(verifier) && subtle.ConstantTimeCompare([]byte(b64url(sum[:])), []byte(challenge)) == 1
}

// claims is what an app hears about somebody, by what it asked for.
func (o *OIDC) claims(person string, scope []string) map[string]any {
	st := o.h.store.Get().OIDC
	sub, user, name, addr, groups := st.Sub, o.h.cfg.User, o.h.cfg.User, st.Mail, []string{groupOwner, groupPeople}
	if person != "" {
		x, _ := o.h.people.person(person)
		sub, user, name, addr, groups = x.ID, x.User, x.shown(), x.Mail, []string{groupPeople}
	}
	out := map[string]any{"sub": sub}
	if slices.Contains(scope, "profile") {
		out["name"], out["preferred_username"] = name, user
	}
	if slices.Contains(scope, "email") && addr != "" {
		out["email"], out["email_verified"] = addr, true // the owner says whose it is
	}
	if slices.Contains(scope, "groups") {
		out["groups"] = groups
	}
	return out
}

// userinfo says who a token is for.
func (o *OIDC) userinfo(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	o.mu.Lock()
	t, ok := o.tokens[hashToken(strings.TrimSpace(tok))]
	o.mu.Unlock()
	var a OIDCApp
	if ok {
		a, ok = o.app(t.app)
	}
	if !ok || o.now().After(t.expires) || !o.h.mayOpenApp(t.person, a) {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		oidcErr(w, http.StatusUnauthorized, "invalid_token", "the token ran out or never was one")
		return
	}
	writeJSON(w, http.StatusOK, o.claims(t.person, t.scope))
}

func (o *OIDC) discovery(w http.ResponseWriter, _ *http.Request) {
	st := o.h.store.Get().OIDC
	if st.Issuer == "" || len(st.Apps) == 0 {
		jsonErr(w, http.StatusNotFound, errors.New("no apps are set up to sign in with this RaidPilot"))
		return
	}
	i := st.Issuer
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer": i, "authorization_endpoint": i + "/oidc/authorize", "token_endpoint": i + "/oidc/token", "userinfo_endpoint": i + "/oidc/userinfo", "jwks_uri": i + "/oidc/keys",
		"response_types_supported": []string{"code"}, "response_modes_supported": []string{"query"}, "grant_types_supported": []string{"authorization_code"},
		"subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"}, "scopes_supported": oidcScopes,
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"}, "code_challenge_methods_supported": []string{"S256"},
		"claims_supported":            []string{"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce", "name", "preferred_username", "email", "email_verified", "groups"},
		"request_parameter_supported": false, "request_uri_parameter_supported": false, "authorization_response_iss_parameter_supported": true,
	})
}

// ---------- settings ----------

// cleanMail checks an e-mail address; empty is allowed.
func cleanMail(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return "", nil
	}
	a, err := mail.ParseAddress(v)
	if err != nil || a.Address != v || len(v) > 254 {
		return "", errors.New("that isn't an e-mail address")
	}
	return v, nil
}

// mailTaken: apps find an account by its address, so two people can't have the same one.
func mailTaken(st *State, person, addr string) error {
	if addr == "" {
		return nil
	}
	if (person != "" && strings.EqualFold(st.OIDC.Mail, addr)) || slices.ContainsFunc(st.People, func(x Person) bool { return x.ID != person && strings.EqualFold(x.Mail, addr) }) {
		return errors.New("somebody has that e-mail address already. Apps tell people apart by it")
	}
	return nil
}

var reAppScheme = regexp.MustCompile(`^[a-z][a-z0-9+-]*(\.[a-z0-9+-]+)*$`)

// noScheme are the ones that run or open something in the browser itself.
var noScheme = []string{"javascript", "data", "vbscript", "blob", "file", "about", "ftp", "ws", "wss", "view-source", "intent", "content", "chrome", "s71hub"}

// checkBack checks an address an app may be sent back to. Without encryption anyone on the way could
// read the code, so http is for the home network only.
func checkBack(v string) (string, error) {
	v = strings.TrimSpace(v)
	u, err := url.Parse(v)
	if err != nil || u.Scheme == "" || u.Fragment != "" || strings.Contains(v, "#") || u.User != nil || len(v) > 500 || strings.ContainsAny(v, " \\\"<>*") || slices.ContainsFunc([]byte(v), func(c byte) bool { return c < ' ' || c > '~' }) {
		return "", fmt.Errorf("%q isn't an address an app can be sent back to: enter it whole, like https://photos.example.com/auth/login", v)
	}
	switch u.Scheme {
	case "https":
		if u.Hostname() == "" {
			return "", fmt.Errorf("%q has no host name", v)
		}
	case "http":
		if !homeHost(strings.ToLower(u.Hostname())) {
			return "", fmt.Errorf("%s isn't encrypted, so it can only be used at home: start it with https", v)
		}
	default:
		if !reAppScheme.MatchString(u.Scheme) || slices.Contains(noScheme, u.Scheme) {
			return "", fmt.Errorf("%q can't be used", v)
		}
	}
	return v, nil
}

var reKind = regexp.MustCompile(`^[a-z0-9-]{0,30}$`)

func checkOIDCApp(in OIDCApp, others []OIDCApp) (OIDCApp, error) {
	in.Name = cleanName(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, in.Name), "")
	if in.Name == "" {
		return in, errors.New("give the app a name")
	}
	if slices.ContainsFunc(others, func(o OIDCApp) bool { return o.ID != in.ID && strings.EqualFold(o.Name, in.Name) }) {
		return in, errors.New("there's an app with that name already")
	}
	if !reKind.MatchString(in.Kind) {
		return in, errors.New("no such kind of app")
	}
	if in.URL = strings.TrimSpace(in.URL); in.URL != "" {
		u, err := url.Parse(in.URL)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil || len(in.URL) > 300 {
			return in, errors.New("enter where you open the app, like https://photos.example.com")
		}
	}
	back := []string{}
	for _, v := range in.Back {
		if strings.TrimSpace(v) == "" {
			continue
		}
		v, err := checkBack(v)
		if err != nil {
			return in, err
		}
		if !slices.Contains(back, v) {
			back = append(back, v)
		}
	}
	if len(back) == 0 {
		return in, errors.New("enter at least one address the app is sent back to")
	}
	if len(back) > oidcMostBack {
		return in, fmt.Errorf("an app can have at most %d addresses", oidcMostBack)
	}
	in.Back = back
	in.Again = in.Again || in.Strong
	return in, nil
}

func (o *OIDC) view(r *http.Request) map[string]any {
	st := o.h.store.Get()
	apps := []map[string]any{}
	for _, a := range st.OIDC.Apps {
		m := map[string]any{"id": a.ID, "name": a.Name, "kind": a.Kind, "url": a.URL, "back": a.Back, "again": a.Again, "strong": a.Strong, "people": 0}
		if !a.Used.IsZero() {
			m["used"] = a.Used.UnixMilli()
		}
		if !a.Strong {
			n := 0
			for _, x := range st.People {
				if slices.Contains(x.Doors, a.ID) {
					n++
				}
			}
			m["people"] = n
		}
		apps = append(apps, m)
	}
	hub := st.OIDC.Issuer
	if hub == "" {
		if hub = st.Gateway.HubURL; hub == "" {
			hub, _ = o.h.gateway.suggest(r)
		}
	}
	return map[string]any{"issuer": st.OIDC.Issuer, "suggest": hub, "mail": st.OIDC.Mail, "user": o.h.cfg.User, "apps": apps, "codeKind": o.h.codeKind(),
		"phones": len(st.UnlockKeys), "passkeys": len(st.Login.Passkeys), "groupOwner": groupOwner, "groupPeople": groupPeople}
}

// probe opens the address from the hub, as the apps will have to.
func (o *OIDC) probe() (bool, string) {
	i := o.h.store.Get().OIDC.Issuer
	res, err := o.h.gateway.client.Get(i + "/.well-known/openid-configuration")
	if err != nil {
		return false, "The server itself can't open " + i + ": " + err.Error() + ". Apps on it need to. If that name works away from home and not here, your router doesn't let the home network use its own internet address: point the name at the server in your home's DNS, such as Pi-hole."
	}
	defer res.Body.Close()
	var d struct{ Issuer string }
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&d); res.StatusCode != http.StatusOK || err != nil || d.Issuer != i {
		return false, fmt.Sprintf("Something else answers at %s from the server (HTTP %d). Check that the name leads to RaidPilot there, with nothing like an access list or Cloudflare Access in front.", i, res.StatusCode)
	}
	return true, "The server can reach RaidPilot at " + i + ", so its apps can too."
}

var errNoApp = errors.New("no such app")

func (o *OIDC) routes(mux *http.ServeMux) {
	if o == nil {
		return
	}
	mux.HandleFunc("GET /.well-known/openid-configuration", o.discovery)
	mux.HandleFunc("GET /oidc/keys", func(w http.ResponseWriter, r *http.Request) {
		if len(o.h.store.Get().OIDC.Apps) == 0 {
			http.NotFound(w, r)
			return
		}
		k, err := o.signer()
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"keys": []any{jwk(&k.PublicKey)}})
	})
	mux.HandleFunc("GET /oidc/authorize", o.authorize)
	mux.HandleFunc("POST /oidc/authorize", o.authorize)
	mux.HandleFunc("POST /oidc/token", o.token)
	mux.HandleFunc("GET /oidc/userinfo", o.userinfo)
	mux.HandleFunc("POST /oidc/userinfo", o.userinfo)

	page := o.h.gateway.browserOnly
	mux.HandleFunc("GET /api/oidc", page(func(w http.ResponseWriter, r *http.Request, s *Session) { writeJSON(w, 200, o.view(r)) }))
	mux.HandleFunc("PUT /api/oidc", page(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Issuer, Mail, Code string }
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		hub, _, err := checkGateAddresses(in.Issuer, "http://127.0.0.1")
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		addr, err := cleanMail(in.Mail)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		if err := o.h.checkCode(r, in.Code); err != nil {
			jsonErr(w, 403, err)
			return
		}
		if err := o.h.store.Update(func(st *State) error {
			if err := mailTaken(st, "", addr); err != nil {
				return err
			}
			st.OIDC.Issuer, st.OIDC.Mail = strings.TrimSuffix(hub, ":443"), addr
			if st.OIDC.Sub == "" {
				st.OIDC.Sub = randHex(8)
			}
			return nil
		}); err != nil {
			jsonErr(w, 409, err)
			return
		}
		L.Warnf("auth", "sign-in for apps: the address set to %s by %s", hub, who(s))
		writeJSON(w, 200, o.view(r))
	}))
	save := page(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Name, Kind, URL, Code string
			Back                  []string
			Again, Strong         bool
		}
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		id := r.PathValue("id")
		st := o.h.store.Get().OIDC
		if st.Issuer == "" {
			jsonErr(w, 409, errors.New("save RaidPilot's own address first"))
			return
		}
		app, err := checkOIDCApp(OIDCApp{ID: id, Name: in.Name, Kind: in.Kind, URL: in.URL, Back: in.Back, Again: in.Again, Strong: in.Strong}, st.Apps)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		if err := o.h.checkCode(r, in.Code); err != nil {
			jsonErr(w, 403, err)
			return
		}
		secret := ""
		if err := o.h.store.Update(func(st *State) error {
			if app, err = checkOIDCApp(app, st.OIDC.Apps); err != nil { // again, against the list as it is now
				return err
			}
			if id == "" {
				if len(st.OIDC.Apps) >= oidcMostApps {
					return fmt.Errorf("there are %d apps already: remove one first", oidcMostApps)
				}
				secret = randHex(32)
				app.ID, app.Hash, app.Created = randHex(8), hashToken(secret), time.Now()
				st.OIDC.Apps = append(st.OIDC.Apps, app)
				return nil
			}
			i := slices.IndexFunc(st.OIDC.Apps, func(x OIDCApp) bool { return x.ID == id })
			if i < 0 {
				return errNoApp
			}
			was := st.OIDC.Apps[i]
			app.Hash, app.Created, app.Used = was.Hash, was.Created, was.Used
			st.OIDC.Apps[i] = app
			return nil
		}); err != nil {
			jsonErr(w, map[bool]int{true: 404, false: 409}[errors.Is(err, errNoApp)], err)
			return
		}
		L.Secrets(secret)
		L.Warnf("auth", "sign-in for apps: %s %s by %s", app.Name, map[bool]string{true: "added", false: "changed"}[id == ""], who(s))
		writeJSON(w, 200, map[string]any{"id": app.ID, "secret": secret})
	})
	mux.HandleFunc("POST /api/oidc/apps", save)
	mux.HandleFunc("PUT /api/oidc/apps/{id}", save)
	mux.HandleFunc("POST /api/oidc/apps/{id}/secret", page(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Code string }
		_ = readJSON(r, &in)
		app, ok := o.app(r.PathValue("id"))
		if !ok {
			jsonErr(w, 404, errNoApp)
			return
		}
		if err := o.h.checkCode(r, in.Code); err != nil {
			jsonErr(w, 403, err)
			return
		}
		secret := randHex(32)
		if err := o.h.store.Update(func(st *State) error {
			for i := range st.OIDC.Apps {
				if st.OIDC.Apps[i].ID == app.ID {
					st.OIDC.Apps[i].Hash = hashToken(secret)
					return nil
				}
			}
			return errNoApp
		}); err != nil {
			jsonErr(w, 409, err)
			return
		}
		L.Secrets(secret)
		L.Warnf("auth", "sign-in for apps: a new secret for %s made by %s", app.Name, who(s))
		writeJSON(w, 200, map[string]any{"id": app.ID, "secret": secret})
	}))
	mux.HandleFunc("DELETE /api/oidc/apps/{id}", page(func(w http.ResponseWriter, r *http.Request, s *Session) {
		app, ok := o.app(r.PathValue("id"))
		if !ok {
			jsonErr(w, 404, errNoApp)
			return
		}
		if err := o.h.store.Update(func(st *State) error {
			st.OIDC.Apps = slices.DeleteFunc(st.OIDC.Apps, func(x OIDCApp) bool { return x.ID == app.ID })
			return nil
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Warnf("auth", "sign-in for apps: %s removed by %s", app.Name, who(s))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("POST /api/oidc/check", page(func(w http.ResponseWriter, r *http.Request, s *Session) {
		ok, text := o.probe()
		writeJSON(w, 200, map[string]any{"ok": ok, "text": text})
	}))
}
