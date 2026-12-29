package main

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	cookieName = "s71_session"
	sessionTTL = 30 * 24 * time.Hour
	appTTL     = 180 * 24 * time.Hour // apps stay signed in while used at least every 6 months
)

func (s *Session) ttl() time.Duration {
	if s.App {
		return appTTL
	}
	return sessionTTL
}

type Session struct {
	ID      string    `json:"id"` // public id, used for device lists and app sessions
	Device  string    `json:"device"`
	IP      string    `json:"ip"`
	Created time.Time `json:"created"`
	Seen    time.Time `json:"seen"`
	// App is set for a desktop or phone app's sign-in (a bearer token, not a cookie).
	App bool `json:"app,omitempty"`
	// Kind is the app's platform: "windows" (the RaidPilot app) or "android" (Shelf).
	Kind string `json:"kind,omitempty"`
	// Method is how it signed in: password, device (approved on a signed-in device), qr or passkey.
	Method string `json:"method,omitempty"`
	// Trusted permits an explicit approval without number entry for this browser session only.
	// It never supplies proof of the person for protected sites.
	Trusted       bool     `json:"trusted,omitempty"`
	PhoneGrants   []string `json:"phoneGrants,omitempty"`
	Folders       bool     `json:"folders,omitempty"`
	DesktopParent string   `json:"desktopParent,omitempty"`
	// Verified is when the person last showed it's them in this browser: with the password, a
	// passkey, or their fingerprint, face or PIN on the phone. An approval typed on another hub
	// page doesn't count. Sites that ask again go by this (gateway.go).
	Verified time.Time `json:"verified,omitzero"`
	// Proved is when they last did so with something they hold: a passkey, or the phone's own key.
	// The password doesn't count. Unraid's own pages go by this (unraidweb.go).
	Proved time.Time `json:"proved,omitzero"`
	// Gates are the other sites this browser is let in to (gateway.go). They live in the session,
	// so whatever ends it (sign-out, removing the device, the panic button) ends them too.
	Gates []GateSignIn `json:"gates,omitempty"`
	// Person is whose sign-in it is: empty for the owner, else a person's id (people.go).
	Person string `json:"person,omitempty"`

	user string // that person's name, for the logs
}

// Auth is the sign-ins of one person: the owner, or someone in people.go. It never sees anyone
// else's, so what asks the owner's Auth for a session gets none for another person's cookie or
// token: everything in the hub is closed to them unless people.go opens it.
type Auth struct {
	cfg     *Config
	totpKey []byte // the owner's
	person  string // "" for the owner
	acct    func() (Person, bool)
	*signIns
}

// signIns is what they all share: the sessions, and the count of failures of each address.
type signIns struct {
	path     string
	mu       sync.Mutex
	sessions map[string]*Session // key: sha256(token)
	fails    map[string]*failCount
	dirty    bool

	codes bool        // the owner has an authenticator app: every refusal names the code then, whoever it's for
	cover atomic.Bool // there are more people: a check takes as long for a name nobody has
}

// forPerson is the same sign-ins as one person sees them. acct gives what is known of them now.
func (a *Auth) forPerson(id string, cfg *Config, acct func() (Person, bool)) *Auth {
	return &Auth{cfg: cfg, person: id, acct: acct, signIns: a.signIns}
}

// secondStep is the key of the authenticator app, or nil when there's none.
func (a *Auth) secondStep() []byte {
	if a.acct == nil {
		return a.totpKey
	}
	p, _ := a.acct()
	k, _ := totpSecret(p.TOTP)
	return k
}

// passOK checks this person's password.
func (a *Auth) passOK(pass string) bool {
	if pass == "" {
		return false
	}
	if a.acct == nil {
		if a.cover.Load() {
			checkPassword("", pass)
		}
		return subtle.ConstantTimeCompare([]byte(pass), []byte(a.cfg.Password)) == 1
	}
	p, ok := a.acct()
	return checkPassword(p.Pass, pass) && ok
}

// totpSecret reads an authenticator app's secret; empty gives nil.
func totpSecret(s string) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	k, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "=", "").Replace(s)))
	if err != nil || len(k) < 10 {
		return nil, errors.New("not a valid base32 secret (at least 16 characters)")
	}
	return k, nil
}

// failCount is an address's wrong tries. They add up over everybody it tried, and each person's
// right password forgives only the tries for their own: or somebody with a sign-in here could go
// on guessing the owner's password for ever, signing in as themselves now and then.
type failCount struct {
	by    map[string]int // by whose sign-in it was
	until time.Time
}

func (f *failCount) n() int {
	n := 0
	for _, x := range f.by {
		n += x
	}
	return n
}

func newAuth(cfg *Config, path string) (*Auth, error) {
	a := &Auth{cfg: cfg, signIns: &signIns{path: path, sessions: map[string]*Session{}, fails: map[string]*failCount{}}}
	k, err := totpSecret(cfg.TOTPSecret)
	if err != nil {
		return nil, fmt.Errorf("HUB_TOTP_SECRET is %w", err)
	}
	a.totpKey, a.codes = k, k != nil
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &a.sessions)
	}
	go a.saver()
	return a, nil
}

func (a *signIns) saver() {
	for range time.Tick(5 * time.Second) {
		a.mu.Lock()
		if !a.dirty {
			a.mu.Unlock()
			continue
		}
		now := time.Now()
		for k, s := range a.sessions {
			if now.Sub(s.Seen) > s.ttl() {
				delete(a.sessions, k)
			}
		}
		b := mustJSON(a.sessions)
		a.dirty = false
		a.mu.Unlock()
		if err := writeFileAtomic(a.path, b, 0o600); err != nil {
			log.Printf("saving sessions: %v", err)
		}
	}
}

func hashToken(t string) string {
	s := sha256.Sum256([]byte(t))
	return hex.EncodeToString(s[:])
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if envBool("HUB_TRUST_PROXY", false) {
		// The nearest public address in the proxy chain: the leftmost entry is whatever the
		// visitor sent, so it can't be used for sign-in limits.
		if a, _ := realClient(r, cloudflareRanges); a.IsValid() {
			return a.String()
		}
	}
	return host
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]), "https")
}

// totpOK checks a 6-digit RFC 6238 code, allowing one step of clock drift.
func (a *Auth) totpOK(code string) bool {
	key := a.secondStep()
	if key == nil {
		return true
	}
	return totpMatches(key, code)
}

func totpMatches(key []byte, code string) bool {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return false
	}
	step := time.Now().Unix() / 30
	for d := int64(-1); d <= 1; d++ {
		var msg [8]byte
		binary.BigEndian.PutUint64(msg[:], uint64(step+d))
		m := hmac.New(sha1.New, key)
		m.Write(msg[:])
		h := m.Sum(nil)
		o := h[len(h)-1] & 0x0f
		v := (binary.BigEndian.Uint32(h[o:o+4]) & 0x7fffffff) % 1000000
		want := []byte{byte('0' + v/100000%10), byte('0' + v/10000%10), byte('0' + v/1000%10), byte('0' + v/100%10), byte('0' + v/10%10), byte('0' + v%10)}
		if subtle.ConstantTimeCompare(want, []byte(code)) == 1 {
			return true
		}
	}
	return false
}

// CheckCredentials verifies user, password and (if set up) the authenticator code, with throttling
// per client address. It is used by the web sign-in and by DialDeck's device sign-in.
func (a *Auth) CheckCredentials(r *http.Request, user, pass, code string) error {
	return a.throttled(r, func() bool {
		userOK := subtle.ConstantTimeCompare([]byte(strings.ToLower(user)), []byte(strings.ToLower(a.cfg.User))) == 1
		passOK := a.passOK(pass)
		return userOK && passOK && a.totpOK(code)
	})
}

var errNeedCode = errors.New("Enter the code from your authenticator app")

// checkLogin is CheckCredentials for a page or app that can ask for the code after the password.
// It says so only when the password is right, except for the owner, whose page always asks.
func (a *Auth) checkLogin(r *http.Request, user, pass, code string) (needCode bool, err error) {
	if a.acct == nil || a.secondStep() == nil || strings.TrimSpace(code) != "" {
		return false, a.CheckCredentials(r, user, pass, code)
	}
	ip := clientIP(r)
	if err := a.locked(ip); err != nil {
		return false, err
	}
	if strings.EqualFold(user, a.cfg.User) && a.passOK(pass) {
		a.failed(ip) // until the code is right too, so that one password known doesn't help to try others
		return true, errNeedCode
	}
	return false, a.refuse(ip)
}

// CheckAppPassword verifies a sign-in from a phone app that cannot ask for an authenticator code:
// the hub user with the app's own password (appPass), or with the hub password when two-step
// sign-in is off. Throttled like the web sign-in.
func (a *Auth) CheckAppPassword(r *http.Request, user, pass string, al *AppLogin) error {
	err := a.throttled(r, func() bool {
		userOK := subtle.ConstantTimeCompare([]byte(strings.ToLower(user)), []byte(strings.ToLower(a.cfg.User))) == 1
		appOK := al.AppPassword != "" && subtle.ConstantTimeCompare([]byte(pass), []byte(al.AppPassword)) == 1 || al.Extra != nil && al.Extra(pass)
		hubOK := a.passOK(pass) && a.secondStep() == nil // the password first: an answer takes as long for every name
		return userOK && (appOK || hubOK)
	})
	if err != nil && !strings.HasPrefix(err.Error(), "too many") {
		return errors.New("wrong username or password")
	}
	return err
}

// CheckLogin checks a user and password against one pair (an app's old sign-in), counting
// failures like the hub's own sign-in. It reports only a match: a miss leaves the hub's own check
// to run, which counts as well.
func (a *Auth) CheckLogin(r *http.Request, user, pass, wantUser, wantPass string) bool {
	a.mu.Lock()
	f := a.fails[clientIP(r)]
	locked := f != nil && time.Now().Before(f.until)
	a.mu.Unlock()
	if locked {
		return false
	}
	userOK := subtle.ConstantTimeCompare([]byte(strings.ToLower(user)), []byte(strings.ToLower(wantUser))) == 1
	passOK := subtle.ConstantTimeCompare([]byte(pass), []byte(wantPass)) == 1
	return userOK && passOK
}

// throttled runs ok, counting failures per client address and locking out repeat offenders.
func (a *Auth) throttled(r *http.Request, ok func() bool) error {
	ip := clientIP(r)
	if err := a.locked(ip); err != nil {
		return err
	}
	if !ok() {
		return a.refuse(ip)
	}
	a.passed(ip)
	return nil
}

// passed forgives an address its wrong tries for this person.
func (a *Auth) passed(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.fails[ip]; f != nil {
		delete(f.by, a.person)
		if len(f.by) == 0 {
			delete(a.fails, ip)
		}
	}
}

// locked says how long an address has to wait, if it does.
func (a *signIns) locked(ip string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.fails[ip]; f != nil && time.Now().Before(f.until) {
		return errors.New("too many attempts, try again in " + time.Until(f.until).Round(time.Second).String())
	}
	return nil
}

func (a *Auth) failed(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.fails[ip]
	if f == nil {
		f = &failCount{by: map[string]int{}}
		a.fails[ip] = f
	}
	f.by[a.person]++
	if n := f.n(); n >= 5 {
		d := 30 * time.Second << min(n-5, 7)
		f.until = time.Now().Add(min(d, time.Hour))
	}
}

func (a *Auth) refuse(ip string) error {
	a.failed(ip)
	L.Warnf("auth", "failed sign-in from %s", ip)
	time.Sleep(400 * time.Millisecond)
	if a.codes {
		return errors.New("wrong username, password or code")
	}
	return errors.New("wrong username or password")
}

func deviceName(r *http.Request) string {
	ua := r.UserAgent()
	browser := "Browser"
	for _, b := range []struct{ k, n string }{{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(ua, b.k) {
			browser = b.n
			break
		}
	}
	if strings.Contains(ua, " S71HubApp/") {
		browser = "RaidPilot app" // only a name in the lists: anyone can send it, so nothing may depend on it
	}
	osName := ""
	for _, o := range []struct{ k, n string }{{"Android", "Android"}, {"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Windows", "Windows"}, {"Mac OS", "Mac"}, {"Linux", "Linux"}} {
		if strings.Contains(ua, o.k) {
			osName = o.n
			break
		}
	}
	if osName == "" {
		return browser
	}
	return browser + " on " + osName
}

func (a *Auth) NewSession(w http.ResponseWriter, r *http.Request) string {
	return a.NewSessionVia(w, r, "password")
}

// NewSessionVia signs a browser in with the hub's cookie. Every way of signing in ends here, so
// the apps behind the hub (which trust only this cookie) see the same kind of session.
// A browser that's signed in already (a site behind the gateway asked it to sign in again) keeps
// its session, under a new cookie: the old one stops working.
func (a *Auth) NewSessionVia(w http.ResponseWriter, r *http.Request, method string) string {
	return a.newSession(w, r, method, map[string]proof{"password": proofPassword, "passkey": proofHeld}[method])
}

// proof is how the person showed it's them.
type proof int

const (
	proofNone     proof = iota // an approval typed on another hub page: anyone there could give it
	proofPassword              // what they know
	proofHeld                  // what they hold: a passkey, or the phone and its fingerprint, face or PIN
)

func (a *Auth) newSession(w http.ResponseWriter, r *http.Request, method string, by proof) string {
	tok := randHex(32)
	now := time.Now()
	s := &Session{ID: randHex(6), Created: now, Person: a.person}
	a.mu.Lock()
	if c, err := r.Cookie(cookieName); err == nil {
		k := hashToken(c.Value)
		if old := a.sessions[k]; old != nil && !old.App && now.Sub(old.Seen) <= old.ttl() {
			delete(a.sessions, k)
			if old.Person == a.person { // someone else's ends here, with all it was let in to
				s = old
			}
		}
	}
	id := s.ID
	s.Device, s.IP, s.Seen, s.Method = deviceName(r), clientIP(r), now, method
	if method == "passkey" && by == proofHeld {
		s.Trusted = true
	}
	if by >= proofPassword {
		s.Verified = now
	}
	if by >= proofHeld {
		s.Proved = now
	}
	a.sessions[hashToken(tok)] = s
	a.dirty = true
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: a.cfg.CookieSecure || isHTTPS(r), MaxAge: int(sessionTTL.Seconds())})
	return id
}

// NewAppSession signs in a desktop or phone app and returns its bearer token.
func (a *Auth) NewAppSession(r *http.Request, device, kind string) (string, *Session) {
	return a.newPhoneToken(r, device, kind, nil, false)
}

func (a *Auth) newPhoneToken(r *http.Request, device, kind string, grants []string, folders bool) (string, *Session) {
	return a.issueAppToken(r, device, kind, grants, folders, "")
}
func (a *Auth) issueAppToken(r *http.Request, device, kind string, grants []string, folders bool, parent string) (string, *Session) {
	tok := randHex(32)
	now := time.Now()
	device = strings.TrimSpace(device)
	if len(device) > 60 {
		device = device[:60]
	}
	if device == "" {
		device = "App"
	}
	s := &Session{ID: randHex(6), Device: device, IP: clientIP(r), Created: now, Seen: now, App: true, Kind: appKind(kind), Method: "password", Person: a.person, PhoneGrants: grants, Folders: folders, DesktopParent: parent}
	if grants != nil || folders {
		s.Method = "device"
	}
	a.mu.Lock()
	a.sessions[hashToken(tok)] = s
	a.dirty = true
	a.mu.Unlock()
	cp := *s
	return tok, &cp
}

// appCalls is everything an app's token is good for: what the Windows and Android apps do. The
// token is kept on a phone or PC for months, so it must not open the rest of the hub: backups
// hold the hub's own settings and keys, and a restore replaces them. A new call for an app has
// to be added here; everything else needs a signed-in browser.
var appCalls = func() *http.ServeMux {
	mux := http.NewServeMux()
	for _, p := range []string{
		"POST /api/app/logout", "POST /api/app/unlock-key",
		"GET /api/clip", "POST /api/clip", "DELETE /api/clip", "DELETE /api/clip/{id}",
		"GET /api/clip/stream", "POST /api/clip/image", "GET /api/clip/image/{id}",
		"GET /api/share/targets", "GET /api/share/shelf/folders", "POST /api/share/shelf", "POST /api/share/flowchat",
		"GET /api/approvals", "POST /api/approvals/{id}", // the phone's own key signs the answer
		"GET /api/login/requests", "POST /api/login/requests/{id}", // to decline only
		"POST /api/timeline/points", "POST /api/timeline/suggestions",
		"POST /api/timeline/near", "POST /api/timeline/answers", // public names near a point, and what you said
		"POST /api/timeline/away", // vacation mode
		"POST /api/phone-sync",
		"POST /api/sms/sync",     // append only, Android owner session
		"POST /api/phoneprivacy", // the phone's privacy check
		// the phones' apps (phoneapps.go): what's there, adding to it, and fetching it. Nothing is
		// deleted or replaced from an app.
		"GET /api/phoneapps", "POST /api/phoneapps/phones", "POST /api/phoneapps/uploads", "PUT /api/phoneapps/uploads/{id}", "POST /api/phoneapps/uploads/{id}/done",
		"GET /api/phoneapps/apps/{id}/parts/{n}", "GET /api/phoneapps/icons/{pkg}",
		// the list of places (places.go): to read, and to add to. Nothing is changed or deleted from an app.
		"GET /api/places", "POST /api/places", "POST /api/places/read", "GET /api/places/{id}/files/{file}",
		// a paper for Documents (documents.go): only to add one
		"POST /api/documents",
		// the notices, and the computers with a Wake button (notices.go); a new note, or a line added
		// to the one named Shared (share.go). Notes can't be read.
		// files in pieces (pieces.go): only for the addresses in this list
		"POST /api/pieces/start", "PUT /api/pieces/one", "GET /api/pieces/read", "GET /api/pieces/{id}", "PUT /api/pieces/{id}", "DELETE /api/pieces/{id}", "POST /api/pieces/{id}/finish",
		"GET /api/notices", "GET /api/wake", "POST /api/wake/{id}", "POST /api/share/notes",
	} {
		mux.HandleFunc(p, func(http.ResponseWriter, *http.Request) {})
	}
	return mux
}()

// appMay reports whether an app's token is good for this request.
func appMay(r *http.Request) bool {
	_, pattern := appCalls.Handler(r)
	return pattern != ""
}

// Session returns the signed-in session for the request, or nil. Browsers use the cookie;
// apps send "Authorization: Bearer <token>", accepted only for what apps do (appCalls), never
// passed on to the apps behind the hub. Each kind of token works only its own way.
func (a *Auth) Session(r *http.Request) *Session { return a.session(r, true) }

// Quiet is Session for what a device asks by itself, such as a widget on the phone's home
// screen: it doesn't count as use, so it keeps no sign-in alive that nobody uses any more.
func (a *Auth) Quiet(r *http.Request) *Session { return a.session(r, false) }

// sessionToken is the token a request came with, and whether it's an app's.
func sessionToken(r *http.Request) (tok string, app bool) {
	if b, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer rpf."); ok && strings.HasPrefix(r.URL.Path, "/app/shelf/") {
		return b, true
	}
	if c, err := r.Cookie(cookieName); err == nil {
		return c.Value, false
	}
	if b, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && strings.HasPrefix(r.URL.Path, "/api/") {
		return strings.TrimSpace(b), true
	}
	return "", false
}

// whose says whose sign-in a request came with: a person's id. Nothing for the owner's, for none
// and for one that ran out.
func (a *signIns) whose(r *http.Request) string {
	tok, app := sessionToken(r)
	if len(tok) != 64 {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions[hashToken(tok)]; s != nil && s.App == app && time.Since(s.Seen) <= s.ttl() {
		return s.Person
	}
	return ""
}

func (a *Auth) session(r *http.Request, use bool) *Session {
	if isOwnCheck(r) && a.person == "" { // the nightly check, inside the hub
		return &Session{ID: "nightcheck", Device: "Nightly check", Created: time.Now(), Seen: time.Now()}
	}
	tok, app := sessionToken(r)
	folder := app && folderCall(r)
	if len(tok) != 64 || app && !folder && !appMay(r) {
		return nil
	}
	k := hashToken(tok)
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[k]
	if s == nil || s.App != app || s.Person != a.person || s.Folders != folder || app && !folder && !s.phoneAllows(r.URL.Path) {
		return nil
	}
	if time.Since(s.Seen) > s.ttl() {
		delete(a.sessions, k)
		a.dirty = true
		return nil
	}
	if use && time.Since(s.Seen) > 10*time.Minute {
		s.Seen = time.Now()
		a.dirty = true
	}
	if app {
		s.IP = clientIP(r)
	}
	cp := *s
	cp.Gates = nil
	if a.acct != nil {
		cp.user = a.cfg.User
	}
	return &cp
}

// Change only the current browser's session. Recheck it after the password or code check.
func (a *Auth) trustBrowser(r *http.Request, trusted bool) bool {
	tok, app := sessionToken(r)
	if app || len(tok) != 64 {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[hashToken(tok)]
	if s == nil || s.App || s.Person != a.person || time.Since(s.Seen) > s.ttl() {
		return false
	}
	s.Trusted = trusted
	a.dirty = true
	return true
}

func (a *Auth) EndSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		a.mu.Lock()
		delete(a.sessions, hashToken(c.Value))
		a.dirty = true
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1})
}

func (a *Auth) List() []Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Session, 0, len(a.sessions))
	for _, s := range a.sessions {
		if s.Person != a.person {
			continue
		}
		cp := *s
		cp.Gates = nil
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seen.After(out[j].Seen) })
	return out
}

// Count is how many browsers are signed in (apps can't approve a sign-in, so they don't count).
func (a *Auth) Count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, s := range a.sessions {
		if s.Person == a.person && !s.App && time.Since(s.Seen) <= s.ttl() {
			n++
		}
	}
	return n
}

func (a *Auth) Revoke(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, s := range a.sessions {
		if s.ID == id && s.Person == a.person {
			if s.Kind == "windows" && !s.Folders && id != "" {
				for key, child := range a.sessions {
					if child.Person == s.Person && child.Folders && child.DesktopParent == id {
						delete(a.sessions, key)
					}
				}
			}
			delete(a.sessions, k)
			a.dirty = true
			return true
		}
	}
	return false
}

// endAll signs out every device whose person passes, and returns their sessions.
func (a *signIns) endAll(which func(person string) bool) []Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []Session
	for k, s := range a.sessions {
		if which(s.Person) {
			delete(a.sessions, k)
			a.dirty = true
			out = append(out, *s)
		}
	}
	return out
}

// browsers is how many browsers are signed in, whoever's they are.
func (a *signIns) browsers() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, s := range a.sessions {
		if !s.App && time.Since(s.Seen) <= s.ttl() {
			n++
		}
	}
	return n
}

func appKind(k string) string {
	if k == "windows" || k == "android" {
		return k
	}
	return ""
}
