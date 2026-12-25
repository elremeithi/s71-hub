package main

// Sign in with RaidPilot (oidc.go), played through as an app and a browser would, and the sites and
// apps opened to other people.

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	oiHub  = "https://hub.example.com"
	oiBack = "https://photos.example.com/auth/login"
	oiVer  = "a-verifier-that-is-long-enough-for-the-rules-0123456789"
)

// oiApp is an app that signs people in with the hub.
type oiApp struct {
	pplCase
	owner      *http.Cookie
	id, secret string
}

func oidcEnv(t *testing.T) (*Hub, *oiApp) {
	t.Helper()
	h, mux, owner := pplEnv(t)
	a := &oiApp{pplCase: pplCase{t, mux}, owner: owner}
	if code, out := a.do(owner, "PUT", "/api/oidc", map[string]any{"issuer": oiHub + "/", "mail": "Me@Example.com", "code": "testpass123"}); code != 200 || out["issuer"] != oiHub || out["mail"] != "me@example.com" {
		t.Fatalf("settings: %d %v", code, out)
	}
	a.id, a.secret = a.newApp(map[string]any{"name": "Immich", "kind": "immich", "url": "https://photos.example.com", "back": []string{oiBack, "app.immich:///oauth-callback"}})
	return h, a
}

func (a *oiApp) newApp(in map[string]any) (id, secret string) {
	a.t.Helper()
	in["code"] = "testpass123"
	code, out := a.do(a.owner, "POST", "/api/oidc/apps", in)
	if code != 200 {
		a.t.Fatalf("adding %v: %d %v", in["name"], code, out)
	}
	return out["id"].(string), out["secret"].(string)
}

func (a *oiApp) ask(over ...string) url.Values {
	sum := sha256.Sum256([]byte(oiVer))
	q := url.Values{"client_id": {a.id}, "redirect_uri": {oiBack}, "response_type": {"code"}, "scope": {"openid profile email offline_access"}, "state": {"st-1 &x"}, "nonce": {"n-1"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
	for i := 0; i+1 < len(over); i += 2 {
		if q.Del(over[i]); over[i+1] != "" {
			q.Set(over[i], over[i+1])
		}
	}
	return q
}

// get opens a page of the hub as a browser does.
func (a *oiApp) get(path string, c *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Host = "hub.example.com"
	r.RemoteAddr = "192.168.1.30:5000"
	r.Header.Set("Accept", "text/html")
	r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Chrome/130.0")
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	a.mux.ServeHTTP(w, r)
	return w
}

func (a *oiApp) authorize(q url.Values, c *http.Cookie) *httptest.ResponseRecorder {
	return a.get("/oidc/authorize?"+q.Encode(), c)
}

// answer is what the browser takes back to the app.
func (a *oiApp) answer(w *httptest.ResponseRecorder) url.Values {
	a.t.Helper()
	u, err := url.Parse(w.Header().Get("Location"))
	if w.Code != 302 || err != nil || !strings.HasPrefix(w.Header().Get("Location"), oiBack+"?") {
		a.t.Fatalf("not sent back to the app: %d %q %.300s", w.Code, w.Header().Get("Location"), w.Body)
	}
	if q := u.Query(); q.Get("state") != "st-1 &x" || q.Get("iss") != oiHub {
		a.t.Fatalf("answer: %v", q)
	}
	return u.Query()
}

func (a *oiApp) code(c *http.Cookie, over ...string) string {
	a.t.Helper()
	code := a.answer(a.authorize(a.ask(over...), c)).Get("code")
	if len(code) != 64 {
		a.t.Fatalf("code %q", code)
	}
	return code
}

// swap is the app's server asking for the token, with its secret as a password or in the form.
func (a *oiApp) swap(code string, form bool, over ...string) (int, map[string]any) {
	a.t.Helper()
	q := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {oiBack}, "code_verifier": {oiVer}}
	if form {
		q.Set("client_id", a.id)
		q.Set("client_secret", a.secret)
	}
	for i := 0; i+1 < len(over); i += 2 {
		if q.Del(over[i]); over[i+1] != "" {
			q.Set(over[i], over[i+1])
		}
	}
	r := httptest.NewRequest("POST", "/oidc/token", strings.NewReader(q.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr = "192.168.1.10:41000"
	if !form {
		r.SetBasicAuth(a.id, a.secret)
	}
	w := httptest.NewRecorder()
	a.mux.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Header().Get("Cache-Control") != "no-store" {
		a.t.Error("the token's answer may be kept")
	}
	return w.Code, out
}

func (a *oiApp) userinfo(tok any) (int, map[string]any) {
	r := httptest.NewRequest("GET", "/oidc/userinfo", nil)
	s, _ := tok.(string)
	r.Header.Set("Authorization", "Bearer "+s)
	w := httptest.NewRecorder()
	a.mux.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// opened checks an ID token with the key the hub publishes, and gives what it says.
func (a *oiApp) opened(tok any) map[string]any {
	a.t.Helper()
	p := strings.Split(tok.(string), ".")
	if len(p) != 3 {
		a.t.Fatalf("id token %v", tok)
	}
	dec := func(s string) []byte {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			a.t.Fatal(err)
		}
		return b
	}
	var head struct{ Alg, Kid string }
	_ = json.Unmarshal(dec(p[0]), &head)
	var set struct {
		Keys []struct{ Kid, Kty, Alg, Use, N, E string }
	}
	_ = json.Unmarshal(a.get("/oidc/keys", nil).Body.Bytes(), &set)
	if len(set.Keys) != 1 || head.Alg != "RS256" || set.Keys[0].Kid != head.Kid || head.Kid == "" || set.Keys[0].Kty != "RSA" {
		a.t.Fatalf("keys %+v for %+v", set, head)
	}
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(dec(set.Keys[0].N)), E: int(new(big.Int).SetBytes(dec(set.Keys[0].E)).Int64())}
	sum := sha256.Sum256([]byte(p[0] + "." + p[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], dec(p[2])); err != nil || pub.N.BitLen() != 2048 {
		a.t.Fatalf("signature: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(dec(p[1]), &out); err != nil {
		a.t.Fatal(err)
	}
	return out
}

func TestOIDCSignIn(t *testing.T) {
	h, a := oidcEnv(t)
	var d map[string]any
	_ = json.Unmarshal(a.get("/.well-known/openid-configuration", nil).Body.Bytes(), &d)
	if d["issuer"] != oiHub || d["token_endpoint"] != oiHub+"/oidc/token" || d["authorization_endpoint"] != oiHub+"/oidc/authorize" || d["jwks_uri"] != oiHub+"/oidc/keys" {
		t.Fatalf("discovery: %v", d)
	}

	// signed out: the hub's sign-in page, saying what for; signed in there, on to the app
	w := a.authorize(a.ask(), nil)
	start := w.Header().Get("Location")
	if w.Code != 302 || !strings.HasPrefix(start, "/gate/start?r=") {
		t.Fatalf("signed out: %d %q", w.Code, start)
	}
	if w := a.get(start, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Sign in to open Immich") {
		t.Fatalf("sign-in page: %d %.200s", w.Code, w.Body)
	}
	if _, cfg := a.do(nil, "GET", "/api/config?gate="+url.QueryEscape(strings.TrimPrefix(start, "/gate/start?r=")), nil); cfg["site"] != "Immich" || cfg["people"] != false || cfg["person"] != false {
		t.Errorf("sign-in page's settings: %v", cfg)
	}
	_, _, me := a.login("admin", "testpass123", "")
	code := a.answer(a.get(start, me)).Get("code")
	status, out := a.swap(code, false)
	if status != 200 || out["token_type"] != "Bearer" || out["expires_in"] != 3600.0 || out["scope"] != "openid profile email" || out["refresh_token"] != nil {
		t.Fatalf("token: %d %v", status, out)
	}
	c := a.opened(out["id_token"])
	half := sha256.Sum256([]byte(out["access_token"].(string)))
	now := float64(time.Now().Unix())
	if c["iss"] != oiHub || c["aud"] != a.id || c["nonce"] != "n-1" || c["preferred_username"] != "admin" || c["email"] != "me@example.com" || c["email_verified"] != true || c["groups"] != nil ||
		c["at_hash"] != base64.RawURLEncoding.EncodeToString(half[:16]) || c["exp"].(float64) < now+3000 || c["iat"].(float64) > now+1 || c["auth_time"].(float64) > now+1 || c["auth_time"].(float64) < now-60 {
		t.Errorf("who it is: %v", c)
	}
	if status, u := a.userinfo(out["access_token"]); status != 200 || u["sub"] != c["sub"] || u["email"] != "me@example.com" || u["name"] != "admin" || len(u["sub"].(string)) < 12 {
		t.Errorf("userinfo: %d %v", status, u)
	}
	if status, _ := a.userinfo("nonsense"); status != 401 {
		t.Errorf("userinfo with nonsense: %d", status)
	}
	// the token opens nothing on the hub
	for _, name := range []string{"Bearer", "cookie"} {
		r := httptest.NewRequest("GET", "/api/clip", nil)
		if name == "Bearer" {
			r.Header.Set("Authorization", "Bearer "+out["access_token"].(string))
		} else {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: out["access_token"].(string)})
		}
		w := httptest.NewRecorder()
		a.mux.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Errorf("the app's token as the hub's %s: %d", name, w.Code)
		}
	}
	// a code used twice is somebody else's work: what it gave is taken back
	if status, again := a.swap(code, false); status != 400 || again["error"] != "invalid_grant" {
		t.Errorf("second use: %d %v", status, again)
	}
	if status, _ := a.userinfo(out["access_token"]); status != 401 {
		t.Errorf("the token after its code was used twice: %d", status)
	}
	// already signed in: straight back; the secret in the form, groups, and no PKCE
	status, out = a.swap(a.code(a.owner, "scope", "openid groups", "code_challenge", "", "code_challenge_method", "", "nonce", ""), true, "code_verifier", "")
	c = a.opened(out["id_token"])
	if status != 200 || c["email"] != nil || c["name"] != nil || c["nonce"] != nil || !slices.Equal([]any{groupOwner, groupPeople}, c["groups"].([]any)) {
		t.Errorf("groups only: %d %v", status, c)
	}
	// on record, with the app's name; and the key stays the same
	if rec := h.store.Get().Login.Recent; !slices.ContainsFunc(rec, func(r SignInRecord) bool {
		return r.Method == "gateway" && r.Note == "Immich" && r.IP == "192.168.1.30"
	}) {
		t.Errorf("records: %+v", rec)
	}
	key := h.store.Get().OIDC.Key
	h.oidc = newOIDC(h)
	if a.get("/oidc/keys", nil); h.store.Get().OIDC.Key != key || key == "" {
		t.Error("another key after a restart")
	}
	if h.store.Get().OIDC.Apps[0].Hash == a.secret || strings.Contains(string(mustJSON(h.store.Get())), a.secret) {
		t.Error("the secret itself is kept")
	}
}

// Everything that doesn't fit is refused, each for its own reason.
func TestOIDCCodeWorksInOnePlace(t *testing.T) {
	h, a := oidcEnv(t)
	b := *a
	b.id, b.secret = a.newApp(map[string]any{"name": "Other", "back": []string{oiBack}})
	for name, over := range map[string][]string{
		"another address":       {"redirect_uri", "https://photos.example.com/user-settings"},
		"no address":            {"redirect_uri", ""},
		"wrong verifier":        {"code_verifier", oiVer + "x"},
		"no verifier":           {"code_verifier", ""},
		"the challenge instead": {"code_verifier", a.ask().Get("code_challenge")},
	} {
		code := a.code(a.owner)
		if status, out := a.swap(code, false, over...); status != 400 || out["error"] != "invalid_grant" || out["id_token"] != nil {
			t.Errorf("%s: %d %v", name, status, out)
		}
		if status, _ := a.swap(code, false); status != 400 {
			t.Errorf("%s: the code still works after a wrong try", name)
		}
	}
	// a verifier for a code that was asked without one: somebody took the challenge out on the way
	if status, out := a.swap(a.code(a.owner, "code_challenge", "", "code_challenge_method", ""), false); status != 400 {
		t.Errorf("challenge taken out: %d %v", status, out)
	}
	// another app can't use it, or use it up
	code := a.code(a.owner)
	if status, out := b.swap(code, false); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("another app's: %d %v", status, out)
	}
	if status, _ := a.swap(code, false); status != 200 {
		t.Errorf("its own app, after another one tried: %d", status)
	}
	bad := *a
	for _, x := range [][2]string{{a.id, "wrong"}, {a.id, ""}, {a.id, b.secret}, {"nobody", a.secret}, {"", ""}} {
		bad.id, bad.secret = x[0], x[1]
		for _, form := range []bool{false, true} {
			if status, out := bad.swap(a.code(a.owner), form); status != 401 || out["error"] != "invalid_client" {
				t.Errorf("client %q, form %v: %d %v", x[0], form, status, out)
			}
		}
	}
	if status, out := a.swap("", false, "grant_type", "refresh_token"); status != 400 || out["error"] != "unsupported_grant_type" {
		t.Errorf("refresh: %d %v", status, out)
	}
	// out of time
	code = a.code(a.owner)
	h.oidc.now = func() time.Time { return time.Now().Add(gateCodeTTL + time.Second) }
	if status, _ := a.swap(code, false); status != 400 {
		t.Errorf("an old code: %d", status)
	}
	h.oidc.now = time.Now
	_, out := a.swap(a.code(a.owner), false)
	h.oidc.now = func() time.Time { return time.Now().Add(oidcTokenTTL + time.Second) }
	if status, _ := a.userinfo(out["access_token"]); status != 401 {
		t.Errorf("an old token: %d", status)
	}
	h.oidc.now = time.Now
	// a new secret ends the old one, and removing the app ends it all
	code = a.code(a.owner)
	_, res := a.do(a.owner, "POST", "/api/oidc/apps/"+a.id+"/secret", map[string]any{"code": "testpass123"})
	if status, _ := a.swap(code, false); status != 401 {
		t.Errorf("the old secret: %d", status)
	}
	a.secret = res["secret"].(string)
	status, out := a.swap(code, false)
	if status != 200 {
		t.Errorf("the new secret: %d %v", status, out)
	}
	code = a.code(a.owner)
	if status, _ := a.do(a.owner, "DELETE", "/api/oidc/apps/"+a.id, nil); status != 200 {
		t.Fatal("couldn't remove the app")
	}
	if status, _ := a.swap(code, false); status != 401 {
		t.Errorf("a removed app: %d", status)
	}
	if status, _ := a.userinfo(out["access_token"]); status != 401 {
		t.Errorf("a removed app's token: %d", status)
	}
}

// Many at once with the same code: at most one gets an answer, and what it got is worth nothing once
// the others have tried.
func TestOIDCCodeAtTheSameMoment(t *testing.T) {
	_, a := oidcEnv(t)
	code := a.code(a.owner)
	type got struct {
		status int
		token  any
	}
	all := make(chan got, 8)
	for range cap(all) {
		go func() {
			status, out := a.swap(code, false)
			all <- got{status, out["access_token"]}
		}()
	}
	in := 0
	var tokens []any
	for range cap(all) {
		if g := <-all; g.status == 200 {
			in++
			tokens = append(tokens, g.token)
		}
	}
	if in > 1 {
		t.Errorf("%d got in with one code", in)
	}
	for _, tok := range tokens {
		if status, _ := a.userinfo(tok); status != 401 {
			t.Errorf("a token from a code that was used 8 times: %d", status)
		}
	}
}

// The browser is only ever sent to an address on the app's list.
func TestOIDCSendsNowhereElse(t *testing.T) {
	_, a := oidcEnv(t)
	for name, over := range map[string][]string{
		"unknown app":        {"client_id", "0123456789abcdef"},
		"no app":             {"client_id", ""},
		"no address":         {"redirect_uri", ""},
		"another site":       {"redirect_uri", "https://evil.example.net/auth/login"},
		"a longer path":      {"redirect_uri", oiBack + "/../../x"},
		"another host":       {"redirect_uri", "https://photos.example.com.evil.example.net/auth/login"},
		"a query":            {"redirect_uri", oiBack + "?x=1"},
		"capitals":           {"redirect_uri", strings.ToUpper(oiBack)},
		"markup in the page": {"redirect_uri", `https://x/"><script>alert(1)</script>`},
	} {
		for _, c := range []*http.Cookie{a.owner, nil} {
			w := a.authorize(a.ask(over...), c)
			if w.Code != 400 || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "<script") {
				t.Errorf("%s: %d to %q", name, w.Code, w.Header().Get("Location"))
			}
		}
	}
	q := a.ask()
	q.Add("redirect_uri", "https://evil.example.net/")
	if w := a.authorize(q, a.owner); w.Code != 400 || w.Header().Get("Location") != "" {
		t.Errorf("two addresses: %d to %q", w.Code, w.Header().Get("Location"))
	}
	// what's wrong with the rest is told to the app
	for want, over := range map[string][]string{
		"unsupported_response_type": {"response_type", "token"},
		"invalid_scope":             {"scope", "profile"},
		"request_not_supported":     {"request", "x.y.z"},
		"request_uri_not_supported": {"request_uri", "https://photos.example.com/r"},
		"invalid_request":           {"code_challenge_method", "plain"},
		"login_required":            {"prompt", "none"},
	} {
		if got := a.answer(a.authorize(a.ask(over...), nil)); got.Get("error") != want || got.Get("code") != "" {
			t.Errorf("%v: %v", over, got)
		}
	}
	if got := a.answer(a.authorize(a.ask("prompt", "none"), a.owner)); got.Get("code") == "" {
		t.Errorf("prompt=none, signed in: %v", got)
	}
	// the phone app's own address
	w := a.authorize(a.ask("redirect_uri", "app.immich:///oauth-callback"), a.owner)
	if !strings.HasPrefix(w.Header().Get("Location"), "app.immich:///oauth-callback?code=") {
		t.Errorf("the phone app: %q", w.Header().Get("Location"))
	}
	// a form instead of a link: the same request again, as a link
	r := httptest.NewRequest("POST", "/oidc/authorize", strings.NewReader(a.ask().Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, r)
	if rec.Code != 303 || !strings.HasPrefix(rec.Header().Get("Location"), "/oidc/authorize?") {
		t.Errorf("form: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if a.answer(a.get(rec.Header().Get("Location"), a.owner)).Get("code") == "" {
		t.Error("no code after the form")
	}
	// a link made by nobody here, and one that's hours old
	if w := a.get("/gate/start?r=x.y", a.owner); w.Code != 400 {
		t.Errorf("a made-up trip: %d", w.Code)
	}
}

func TestOIDCAsksAgain(t *testing.T) {
	h, a := oidcEnv(t)
	put := func(in map[string]any) {
		t.Helper()
		in["name"], in["back"], in["code"] = "Immich", []string{oiBack}, "testpass123"
		if code, out := a.do(a.owner, "PUT", "/api/oidc/apps/"+a.id, in); code != 200 {
			t.Fatalf("%d %v", code, out)
		}
	}
	asks := func(what string, w *httptest.ResponseRecorder) string {
		t.Helper()
		loc := w.Header().Get("Location")
		if !strings.HasPrefix(loc, "/gate/start?r=") {
			t.Fatalf("%s: %d %q", what, w.Code, loc)
		}
		if p := a.get(loc, a.owner); p.Code != 200 || !strings.Contains(p.Body.String(), "Immich asks again") {
			t.Fatalf("%s: %d %.200s", what, p.Code, p.Body)
		}
		return loc
	}
	asks("prompt=login", a.authorize(a.ask("prompt", "login"), a.owner))
	asks("max_age=0", a.authorize(a.ask("max_age", "0"), a.owner))
	a.code(a.owner, "max_age", "3600")
	put(map[string]any{"again": true})
	if got := a.answer(a.authorize(a.ask("prompt", "none"), a.owner)); got.Get("error") != "login_required" {
		t.Errorf("no page wanted: %v", got)
	}
	start := asks("again", a.authorize(a.ask(), a.owner))
	_, _, me := a.login("admin", "testpass123", "")
	if a.answer(a.get(start, me)).Get("code") == "" {
		t.Error("the password isn't enough")
	}
	put(map[string]any{"strong": true})
	start = asks("strong", a.authorize(a.ask(), a.owner))
	_, _, me = a.login("admin", "testpass123", "")
	if w := a.get(start, me); w.Code != 200 {
		t.Errorf("the password opens an app that wants more: %d %q", w.Code, w.Header().Get("Location"))
	}
	h.auth.mu.Lock()
	for _, s := range h.auth.sessions {
		s.Proved, s.Verified = time.Now(), time.Now()
	}
	h.auth.mu.Unlock()
	if a.answer(a.get(start, me)).Get("code") == "" {
		t.Error("a passkey isn't enough")
	}
}

func TestOIDCSettings(t *testing.T) {
	h, a := oidcEnv(t)
	for v, ok := range map[string]bool{
		"https://a.example.com/x": true, "https://a.example.com:8443/x?y=1": true, "http://192.168.1.10:2283/auth/login": true, "http://tower:2283/x": true, "http://tower.local/x": true, "http://localhost:3000/cb": true,
		"app.immich:///oauth-callback": true, "audiobookshelf://oauth": true, "com.example.app:/cb": true,
		"http://a.example.com/x": false, "http://8.8.8.8/x": false, "https:///x": false, "https://a.example.com/x#y": false, "https://a.example.com/#": false, "https://u:p@a.example.com/": false, "https://*.example.com/": false,
		"javascript:alert(1)": false, "JavaScript:alert(1)": false, "data:text/html,x": false, "file:///etc/passwd": false, "intent://x": false, "s71hub:approve?x=1": false, "/auth/login": false, "a.example.com/x": false, "": false, "https://a.example.com/a b": false, "https://a.example.com/\n": true,
		"https://a.example.com/\r\nSet-Cookie:x": false, "https://a.example.com/é": false,
	} {
		if _, err := checkBack(v); (err == nil) != ok {
			t.Errorf("%q: %v", v, err)
		}
	}
	for name, in := range map[string]map[string]any{
		"no name":      {"name": " ", "back": []string{oiBack}},
		"same name":    {"name": "immich", "back": []string{oiBack}},
		"no address":   {"name": "X", "back": []string{" "}},
		"bad address":  {"name": "X", "back": []string{"http://x.example.com/"}},
		"bad page":     {"name": "X", "back": []string{oiBack}, "url": "javascript:alert(1)"},
		"unknown kind": {"name": "X", "back": []string{oiBack}, "kind": "<b>"},
	} {
		in["code"] = "testpass123"
		if code, out := a.do(a.owner, "POST", "/api/oidc/apps", in); code != 400 {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	// changes take the code, and only a signed-in browser sees any of it
	for _, x := range [][2]string{{"PUT", "/api/oidc"}, {"POST", "/api/oidc/apps"}, {"PUT", "/api/oidc/apps/" + a.id}, {"POST", "/api/oidc/apps/" + a.id + "/secret"}} {
		if code, out := a.do(a.owner, x[0], x[1], map[string]any{"issuer": oiHub, "name": "X", "back": []string{oiBack}, "code": "nope"}); code != 403 {
			t.Errorf("%s %s without the code: %d %v", x[0], x[1], code, out)
		}
		h.auth.mu.Lock()
		clear(h.auth.fails)
		h.auth.mu.Unlock()
	}
	_, app := a.do(a.owner, "GET", "/api/oidc", nil)
	if s := string(mustJSON(app)); strings.Contains(s, "hash") || strings.Contains(s, h.store.Get().OIDC.Apps[0].Hash) {
		t.Errorf("the page gets more than it needs: %s", s)
	}
	if code, _ := a.do(nil, "GET", "/api/oidc", nil); code != 401 {
		t.Errorf("signed out: %d", code)
	}
	// nothing is answered before there's an app
	_ = h.store.Update(func(st *State) error { st.OIDC.Apps = nil; return nil })
	for _, p := range []string{"/.well-known/openid-configuration", "/oidc/keys"} {
		if w := a.get(p, nil); w.Code != 404 {
			t.Errorf("%s without apps: %d", p, w.Code)
		}
	}
}

// Apps opened to somebody: they get in as themselves, for as long as it's open to them.
func TestOIDCPeople(t *testing.T) {
	h, a := oidcEnv(t)
	sid, key := a.invite(a.owner, "sara", "links")
	sara := a.join(key, pplPass)
	if w := a.authorize(a.ask(), sara); w.Code != 403 || !strings.Contains(w.Body.String(), "Immich isn't open to you") {
		t.Fatalf("not opened: %d %q", w.Code, w.Header().Get("Location"))
	}
	if got := a.answer(a.authorize(a.ask("prompt", "none"), sara)); got.Get("error") != "access_denied" {
		t.Errorf("not opened, no page wanted: %v", got)
	}
	set := func(want int, in map[string]any) map[string]any {
		t.Helper()
		code, out := a.do(a.owner, "PUT", "/api/people/"+sid, in)
		if code != want {
			t.Fatalf("%v: %d %v", in, code, out)
		}
		return out
	}
	set(403, map[string]any{"doors": []string{a.id}})
	set(403, map[string]any{"mail": "sara@example.com"})
	set(400, map[string]any{"doors": []string{"nothing"}, "code": "testpass123"})
	set(400, map[string]any{"mail": "sara", "code": "testpass123"})
	set(409, map[string]any{"mail": "ME@example.com", "code": "testpass123"}) // the owner's: she'd be the owner in the app
	out := set(200, map[string]any{"doors": []string{a.id}, "mail": "Sara@example.com", "code": "testpass123"})
	if p := out["people"].([]any)[0].(map[string]any); p["mail"] != "sara@example.com" || len(p["doors"].([]any)) != 1 {
		t.Errorf("people: %v", p)
	}
	if code, _ := a.do(a.owner, "PUT", "/api/oidc", map[string]any{"issuer": oiHub, "mail": "sara@example.com", "code": "testpass123"}); code != 409 {
		t.Errorf("the owner takes her address: %d", code)
	}
	if _, me := a.do(sara, "GET", "/api/me", nil); len(me["doors"].([]any)) != 1 || me["doors"].([]any)[0].(map[string]any)["url"] != "https://photos.example.com" {
		t.Errorf("her page: %v", me["doors"])
	}
	status, tok := a.swap(a.code(sara, "scope", "openid profile email groups"), false)
	if status != 200 {
		t.Fatalf("token: %d %v", status, tok)
	}
	c := a.opened(tok["id_token"])
	if c["preferred_username"] != "sara" || c["name"] != "Sara" || c["email"] != "sara@example.com" || c["sub"] != sid || !slices.Equal([]any{groupPeople}, c["groups"].([]any)) {
		t.Errorf("who she is: %v", c)
	}
	// she can't say she's somebody else
	for _, in := range []map[string]any{{"name": "Sara", "mail": "me@example.com"}, {"name": "Sara", "Mail": "me@example.com", "user": "admin", "doors": []string{"x"}}} {
		a.do(sara, "PUT", "/api/account", in)
	}
	if x, _ := h.people.person(sid); x.Mail != "sara@example.com" || x.User != "sara" {
		t.Errorf("changed by herself: %+v", x)
	}
	if code, _ := a.do(sara, "GET", "/api/oidc", nil); code != 403 {
		t.Errorf("she sees the settings: %d", code)
	}
	// the sign-in page asks who's there now, and her password will do
	start := a.authorize(a.ask(), nil).Header().Get("Location")
	if _, cfg := a.do(nil, "GET", "/api/config?gate="+url.QueryEscape(strings.TrimPrefix(start, "/gate/start?r=")), nil); cfg["people"] != true {
		t.Errorf("sign-in page: %v", cfg)
	}
	_, _, ck := a.login("sara", pplPass, "")
	if a.answer(a.get(start, ck)).Get("code") == "" {
		t.Error("not in with her password")
	}
	// closed: neither a code she has nor a token works any more
	code := a.code(sara)
	set(200, map[string]any{"doors": []string{}})
	if status, _ := a.swap(code, false); status != 400 {
		t.Errorf("a code after closing: %d", status)
	}
	if status, _ := a.userinfo(tok["access_token"]); status != 401 {
		t.Errorf("a token after closing: %d", status)
	}
	// switched off
	set(200, map[string]any{"doors": []string{a.id}, "code": "testpass123"})
	code = a.code(sara)
	set(200, map[string]any{"off": true})
	if status, _ := a.swap(code, false); status != 400 {
		t.Errorf("a code after switching her off: %d", status)
	}
	set(200, map[string]any{"off": false, "code": "testpass123"})
	// an app that wants more than a password is the owner's alone
	if code, out := a.do(a.owner, "PUT", "/api/oidc/apps/"+a.id, map[string]any{"name": "Immich", "back": []string{oiBack}, "strong": true, "code": "testpass123"}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	_, _, ck = a.login("sara", pplPass, "")
	if w := a.get(a.authorize(a.ask(), ck).Header().Get("Location"), ck); w.Code == 302 {
		t.Errorf("sara at a strong app: %d %q", w.Code, w.Header().Get("Location"))
	}
	if _, v := a.do(a.owner, "GET", "/api/people", nil); len(v["doors"].([]any)) != 0 {
		t.Errorf("it can still be opened to people: %v", v["doors"])
	}
}

// A site behind the gateway, opened to somebody.
func TestGatewayOpenToPeople(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	sid, key := c.invite(owner, "sara", "links")
	sara := c.join(key, pplPass)
	e := &gwEnv{t: t, h: h, srv: h.panic.Wrap(h.firewall.Wrap(h.gateway.Wrap(mux)))}
	site := GateSite{ID: "aaaa0001", Host: "books.example.com", Label: "Books", Minutes: 60, Key: strings.Repeat("a", 64)}
	strict := GateSite{ID: "bbbb0002", Host: "npm.example.com", Label: "Proxy manager", Minutes: 60, Key: strings.Repeat("b", 64), Again: true, Strong: true}
	unraid := GateSite{ID: "cccc0003", Host: "unraid.example.com", Label: "Unraid", Minutes: 60, Key: strings.Repeat("c", 64), Kind: gateUnraid}
	again := GateSite{ID: "dddd0004", Host: "films.example.com", Label: "Films", Minutes: 60, Key: strings.Repeat("d", 64), Again: true}
	e.sites(site, strict, unraid, again)
	set := func(want int, in map[string]any) {
		t.Helper()
		if code, out := c.do(owner, "PUT", "/api/people/"+sid, in); code != want {
			t.Fatalf("%v: %d %v", in, code, out)
		}
	}
	set(400, map[string]any{"doors": []string{strict.ID}, "code": "testpass123"})
	set(400, map[string]any{"doors": []string{unraid.ID}, "code": "testpass123"})
	_, start := e.begin(site, "/")
	if w := e.hub(start, sara); w.Code != 403 {
		t.Fatalf("before it's opened: %d", w.Code)
	}
	set(200, map[string]any{"doors": []string{site.ID, again.ID}, "code": "testpass123"})
	gate, back := e.signIn(site, "/shelf?x=1", sara)
	if back != "https://books.example.com/shelf?x=1" {
		t.Errorf("back to %s", back)
	}
	e.check(site, 204, "opened to her", gate)
	e.check(again, 401, "her cookie at another site", gate)
	var note SignInRecord
	for _, r := range h.store.Get().Login.Recent {
		if r.Method == "gateway" {
			note = r
		}
	}
	if note.User != "sara" || !strings.Contains(note.Note, "Books") {
		t.Errorf("record: %+v", note)
	}
	if _, v := c.do(owner, "GET", "/api/gateway", nil); v["sites"].([]any)[0].(map[string]any)["signIns"].([]any)[0].(map[string]any)["person"] != "Sara" {
		t.Errorf("who's in: %v", v["sites"])
	}
	// a site that asks again takes her password, once
	_, start = e.begin(again, "/")
	if w := e.hub(start, sara); w.Code == 302 {
		t.Error("she wasn't asked again")
	}
	_, _, ck := c.login("sara", pplPass, "")
	if w := e.hub(start, ck); w.Code != 302 {
		t.Errorf("after her password: %d", w.Code)
	}
	// the owner's phone answers for the owner only, whatever name is typed, and says nothing about it
	gateOf := func(start string) string {
		return strings.TrimPrefix(start, "/gate/start?r=")
	}
	for _, u := range []string{"sara", "nobody", "admin"} {
		h.logins.mu.Lock()
		clear(h.logins.starts)
		h.logins.mu.Unlock()
		if code, out := c.do(nil, "POST", "/api/login/request", map[string]any{"gate": gateOf(start), "user": u}); code != 200 || out["code"] == nil {
			t.Errorf("%s asks: %d %v", u, code, out)
		}
	}
	if _, p := c.do(ck, "GET", "/api/login/requests", nil); len(p["pending"].([]any)) != 0 {
		t.Errorf("sara is asked: %v", p)
	}
	// for the other site, her own signed-in device lets her in
	_, start = e.begin(site, "/")
	_, req := c.do(nil, "POST", "/api/login/request", map[string]any{"gate": gateOf(start), "user": "sara"})
	if code, out := c.do(ck, "POST", "/api/login/requests/"+req["id"].(string), map[string]any{"answer": "approve", "code": req["code"]}); code != 200 {
		t.Errorf("she approves her own: %d %v", code, out)
	}
	w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request/wait", body: map[string]any{"id": req["id"], "ticket": req["ticket"]}, ip: "192.168.1.31"})
	if ck2 := w.Result().Cookies(); len(ck2) == 0 || e.hub(start, ck2[0]).Code != 302 {
		t.Errorf("after approving: %d %s", w.Code, w.Body)
	}
	// closed: shut at the next click, a code on its way too, and opening it again needs a new sign-in
	try, start := e.begin(site, "/")
	u := e.code(start, sara)
	set(200, map[string]any{"doors": []string{again.ID}})
	e.check(site, 401, "closed to her", gate)
	if w := e.nginx(site, "cb?"+u.RawQuery, u.RequestURI(), []*http.Cookie{try}); w.Code != 400 {
		t.Errorf("a code after closing: %d", w.Code)
	}
	set(200, map[string]any{"doors": []string{site.ID}, "code": "testpass123"})
	e.check(site, 401, "her old cookie", gate)
	// a site that turns strict is the owner's alone from then on
	gate, _ = e.signIn(site, "/", sara)
	strictNow := site
	strictNow.Strong, strictNow.Again = true, true
	e.sites(strictNow)
	e.check(strictNow, 401, "strict now", gate)
	e.sites(site)
	gate, _ = e.signIn(site, "/", sara)
	mine, _ := e.signIn(site, "/", owner)
	set(200, map[string]any{"off": true})
	e.check(site, 401, "switched off", gate)
	e.check(site, 204, "the owner still", mine)
}
