package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/binary"
	"encoding/json"
	"fmt"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Only a local TLS IdP. No calls to the real issuer, no registered client or saved secrets.
func TestAuthentikFlow(t *testing.T) {
	h, _, _, _ := loginEnv(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	replaced, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	secret := randHex(32)
	var issuer string
	var challenge, nonce, mode string
	var calls int
	idp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			iss, ep := issuer, issuer+"/token"
			if mode == "discovery" {
				iss += "/wrong"
			}
			if mode == "foreign" {
				ep = "https://other.invalid/token"
			}
			writeJSON(w, 200, map[string]any{"issuer": iss, "authorization_endpoint": issuer + "/authorize", "token_endpoint": ep, "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			if mode == "offline" {
				http.Error(w, "down", 503)
				return
			}
			k := key
			if mode == "rotated" {
				k = replaced
			}
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &k.PublicKey, Use: "sig", Algorithm: "RS256", KeyID: "local"}}})
		case "/token":
			calls++
			user, pw, _ := r.BasicAuth()
			if user != "fixture" || pw != secret || r.FormValue("code") != "synthetic" || r.FormValue("redirect_uri") != akBase+akCallback || r.FormValue("grant_type") != "authorization_code" || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != challenge {
				t.Error("PKCE or token request mismatch")
				http.Error(w, "bad", 403)
				return
			}
			claims := jwt.MapClaims{"iss": issuer, "aud": "fixture", "sub": "stable-fixture", "preferred_username": "akadmin", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(), "nonce": nonce}
			switch mode {
			case "iss", "aud", "nonce", "sub", "preferred_username", "azp":
				claims[mode] = "wrong"
			case "expired":
				claims["exp"] = time.Now().Add(-time.Minute).Unix()
			case "issuer-down":
				http.Error(w, "provider returned private errors", 500)
				return
			case "multi":
				claims["aud"] = []string{"fixture", "other"}
			}
			tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			tok.Header["kid"] = "local"
			if mode == "alg" {
				tok.Method = jwt.SigningMethodRS512
				tok.Header["alg"] = "RS512"
			}
			raw, e := tok.SignedString(key)
			if e != nil {
				t.Error(e)
			}
			writeJSON(w, 200, map[string]any{"id_token": raw, "access_token": "synthetic", "token_type": "Bearer"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idp.Close()
	issuer = idp.URL
	a := akClient(h, issuer, "fixture", secret, "stable-fixture", idp.Client().Transport)
	mux := http.NewServeMux()
	a.routes(mux)
	h.sessionRoutes(mux)
	do := func(method, path string, c *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, akBase+path, nil)
		req.Header.Set("Origin", akBase)
		req.Header.Set("X-S71", "1")
		if c != nil {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), "private errors") {
			t.Fatal("secret leak")
		}
		return w
	}
	for _, m := range []string{"ok", "rotated", "offline", "nonce", "iss", "aud", "multi", "azp", "expired", "preferred_username", "sub", "alg", "issuer-down", "expired-flow", "duplicate", "foreign", "discovery"} {
		t.Run(m, func(t *testing.T) {
			mode = m
			start := do("POST", "/auth/authentik/start", nil)
			redirect := start.Header().Get("Location")
			if m == "foreign" || m == "discovery" {
				if redirect != "/login?authentik=failed" {
					t.Fatal("bad discovery accepted")
				}
				return
			}
			if start.Code != 303 || !strings.HasPrefix(redirect, issuer+"/authorize?") {
				t.Fatalf("start %d", start.Code)
			}
			u, _ := url.Parse(redirect)
			q := u.Query()
			challenge, nonce = q.Get("code_challenge"), q.Get("nonce")
			state := q.Get("state")
			if len(challenge) != 43 || q.Get("code_challenge_method") != "S256" || state == "" || nonce == "" || q.Get("redirect_uri") != akBase+akCallback || q.Get("response_type") != "code" {
				t.Fatal("bad request")
			}
			c := start.Result().Cookies()[0]
			if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" {
				t.Fatal("binding")
			}
			path := akCallback + "?code=synthetic&state=" + state
			if m == "expired-flow" {
				x := a.pending[state]
				x.expires = time.Now().Add(-time.Second)
				a.pending[state] = x
			}
			if m == "duplicate" {
				path += "&state=invalid"
			}
			before := calls
			if do("GET", path, akBinding("other", 1)).Header().Get("Location") != "/login?authentik=failed" || calls != before {
				t.Fatal("browser mismatch")
			}
			result := do("GET", path, c)
			var session *http.Cookie
			for _, cookie := range result.Result().Cookies() {
				if cookie.Name == cookieName {
					session = cookie
				}
			}
			if m == "ok" {
				if session == nil || !session.Secure || !session.HttpOnly || result.Header().Get("Location") != "/" {
					t.Fatal("session missing")
				}
				r := httptest.NewRequest("GET", akBase+"/", nil)
				r.AddCookie(session)
				s := h.auth.Session(r)
				if s == nil || s.App || s.Trusted || s.Method != "authentik" || !s.Verified.IsZero() || !s.Proved.IsZero() {
					t.Fatal("session privileges")
				}
				if do("POST", "/api/logout", session).Code != 200 || h.auth.Session(r) != nil {
					t.Fatal("logout")
				}
			} else if session != nil || result.Header().Get("Location") != "/login?authentik=failed" {
				t.Fatal("unexpected success")
			}
			before = calls
			if do("GET", path, c).Header().Get("Location") != "/login?authentik=failed" || calls != before {
				t.Fatal("replay")
			}
		})
	}
}
func TestAuthentikBoundaries(t *testing.T) {
	h, m, _, existing := loginEnv(t)
	t.Setenv("HUB_AUTHENTIK_MAPPING", "")
	if newAuthentik(h) != nil {
		t.Fatal("enabled by default")
	}
	a := akClient(h, akIssuer, "id", "fixture", "subject", nil)
	routes := http.NewServeMux()
	a.routes(routes)
	token, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "fixture", "android")
	for _, label := range []string{"origin", "host", "android", "bearer", "session", "http"} {
		r := httptest.NewRequest("POST", akBase+"/auth/authentik/start", nil)
		r.Header.Set("Origin", akBase)
		switch label {
		case "origin":
			r.Header.Set("Origin", "https://other.invalid")
		case "host":
			r.Host = "pdf.s71nas.com"
		case "android":
			r.Header.Set("User-Agent", "test S71HubApp/3.20")
		case "bearer":
			r.Header.Set("Authorization", "Bearer "+token)
		case "session":
			r.AddCookie(existing)
		case "http":
			r.TLS = nil
		}
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		if w.Code != 403 && w.Code != 404 {
			t.Fatal(label, w.Code)
		}
	}
	r := httptest.NewRequest("GET", "/api/notices", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	if s := h.auth.Session(r); s == nil || !s.App {
		t.Fatal("device session")
	}
	h.auth.totpKey = []byte("synthetic test key")
	w, _ := loginDo(t, m, loginCall{method: "POST", path: "/api/login", body: map[string]string{"user": "admin", "password": "testpass123"}})
	if w.Code != 401 || len(w.Result().Cookies()) != 0 {
		t.Fatal("local TOTP lost")
	}

	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(time.Now().Unix()/30))
	mac := hmac.New(sha1.New, h.auth.totpKey)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	code := fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[sum[19]&15:])&0x7fffffff)%1000000)
	w, _ = loginDo(t, m, loginCall{method: "POST", path: "/api/login", body: map[string]string{"user": "admin", "password": h.cfg.Password, "code": code}})
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatal("native TOTP acceptance")
	}
}
