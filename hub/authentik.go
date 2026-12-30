package main

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	oidcclient "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Independent of the hub's OIDC provider. There is exactly one explicit owner
// mapping, no automatic linking, and no IdP access token accepted by hub APIs.
const (
	akHost     = "hub.s71nas.com"
	akBase     = "https://" + akHost
	akCallback = "/auth/authentik/callback"
	akIssuer   = "https://auth.s71nas.com/application/o/raidpilot/"
	akCookie   = "__Host-rp-ak"
	akTTL      = 3 * time.Minute
)

type akAttempt struct {
	browser, nonce, verifier string
	expires                  time.Time
	provider                 *oidcclient.Provider
}
type authentik struct {
	h                               *Hub
	issuer, client, secret, subject string
	httpClient                      *http.Client
	mu                              sync.Mutex
	pending                         map[string]akAttempt
	slots                           chan struct{}
}

func newAuthentik(h *Hub) *authentik {
	if h.main != nil || h.auth == nil || h.auth.person != "" || h.cfg.User != "admin" || os.Getenv("HUB_AUTHENTIK_MAPPING") != "akadmin=admin" {
		return nil
	}
	id, sub := os.Getenv("HUB_AUTHENTIK_CLIENT_ID"), os.Getenv("HUB_AUTHENTIK_SUB")
	if id == "" || sub == "" || sub == "akadmin" || strings.TrimSpace(sub) != sub || len(sub) > 255 || len(id) > 256 {
		return nil
	}
	f, err := os.Open("/run/secrets/raidpilot_authentik")
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&^0640 != 0 || info.Size() > 4096 {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	secret := strings.TrimSpace(string(b))
	if err != nil || len(secret) < 16 || len(b) > 4096 {
		return nil
	}
	return akClient(h, akIssuer, id, secret, sub, http.DefaultTransport)
}
func akClient(h *Hub, issuer, id, secret, sub string, rt http.RoundTripper) *authentik {
	return &authentik{h: h, issuer: issuer, client: id, secret: secret, subject: sub, pending: map[string]akAttempt{}, slots: make(chan struct{}, 4),
		httpClient: &http.Client{Transport: rt, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (a *authentik) visible(r *http.Request) bool {
	return a != nil && r.Host == akHost && isHTTPS(r) && r.Header.Get("Authorization") == "" && !strings.Contains(r.UserAgent(), "S71HubApp/")
}
func (a *authentik) routes(m *http.ServeMux) {
	if a == nil {
		return
	}
	m.HandleFunc("POST /auth/authentik/start", a.handle)
	m.HandleFunc("GET "+akCallback, a.handle)
}
func (a *authentik) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	if !a.visible(r) || a.h.auth.Session(r) != nil || a.h.auth.locked(clientIP(r)) != nil || a.h.cfg.User != "admin" || a.h.auth.person != "" {
		http.NotFound(w, r)
		return
	}
	fail := func() { http.Redirect(w, r, "/login?authentik=failed", http.StatusSeeOther) }
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		fail()
		return
	}
	ctx, cancel := context.WithTimeout(oidcclient.ClientContext(r.Context(), a.httpClient), 12*time.Second)
	defer cancel()
	if r.Method == http.MethodPost {
		if r.Header.Get("Origin") != akBase || r.URL.RawQuery != "" || r.ContentLength != 0 {
			http.Error(w, "Invalid start", 403)
			return
		}
		if !a.start(ctx, w) {
			fail()
		}
		return
	}
	if r.Method != http.MethodGet || !a.finish(ctx, w, r) {
		fail()
	}
}
func (a *authentik) config(p *oidcclient.Provider) *oauth2.Config {
	ep := p.Endpoint()
	ep.AuthStyle = oauth2.AuthStyleInHeader
	return &oauth2.Config{ClientID: a.client, ClientSecret: a.secret, Endpoint: ep, RedirectURL: akBase + akCallback, Scopes: []string{"openid", "profile"}}
}
func akBinding(value string, age int) *http.Cookie {
	return &http.Cookie{Name: akCookie, Value: value, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, Path: "/", MaxAge: age}
}
func (a *authentik) start(ctx context.Context, w http.ResponseWriter) bool {
	p, err := oidcclient.NewProvider(ctx, a.issuer)
	if err != nil {
		return false
	}
	var doc struct {
		Keys string `json:"jwks_uri"`
	}
	if p.Claims(&doc) != nil {
		return false
	}
	issuer, _ := url.Parse(a.issuer)
	for _, s := range []string{p.Endpoint().AuthURL, p.Endpoint().TokenURL, doc.Keys} {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || u.Host != issuer.Host || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
			return false
		}
	}
	now := time.Now()
	state := randHex(32)
	flow := akAttempt{browser: randHex(32), nonce: randHex(32), verifier: oauth2.GenerateVerifier(), expires: now.Add(akTTL), provider: p}
	a.mu.Lock()
	for k, v := range a.pending {
		if !v.expires.After(now) {
			delete(a.pending, k)
		}
	}
	if len(a.pending) >= 128 {
		a.mu.Unlock()
		return false
	}
	a.pending[state] = flow
	a.mu.Unlock()
	http.SetCookie(w, akBinding(flow.browser, int(akTTL.Seconds())))
	w.Header().Set("Location", a.config(p).AuthCodeURL(state, oauth2.S256ChallengeOption(flow.verifier), oidcclient.Nonce(flow.nonce), oauth2.SetAuthURLParam("prompt", "login")))
	w.WriteHeader(http.StatusSeeOther)
	return true
}
func (a *authentik) finish(ctx context.Context, w http.ResponseWriter, r *http.Request) bool {
	if len(r.URL.RawQuery) > 8192 {
		return false
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["state"]) != 1 || len(q["code"]) != 1 || q.Get("code") == "" || q.Has("error") || (q.Has("iss") && (len(q["iss"]) != 1 || q.Get("iss") != a.issuer)) {
		return false
	}
	binding, err := r.Cookie(akCookie)
	if err != nil {
		return false
	}
	state := q.Get("state")
	a.mu.Lock()
	flow, ok := a.pending[state]
	if ok && flow.browser == binding.Value {
		delete(a.pending, state)
	} else {
		ok = false
	}
	a.mu.Unlock()
	if !ok {
		return false
	}
	http.SetCookie(w, akBinding("", -1))
	if !time.Now().Before(flow.expires) {
		return false
	}
	token, err := a.config(flow.provider).Exchange(ctx, q.Get("code"), oauth2.VerifierOption(flow.verifier))
	if err != nil {
		return false
	}
	raw, _ := token.Extra("id_token").(string)
	// A new verifier per attempt fetches current keys, never an old cached key on failure.
	v := flow.provider.VerifierContext(ctx, &oidcclient.Config{ClientID: a.client, SupportedSigningAlgs: []string{"RS256"}})
	id, err := v.Verify(ctx, raw)
	if err != nil || id.Subject != a.subject || id.Nonce != flow.nonce || len(id.Audience) != 1 ||
		id.IssuedAt.IsZero() || id.IssuedAt.After(time.Now().Add(time.Minute)) || id.IssuedAt.Before(flow.expires.Add(-akTTL-time.Minute)) || !time.Now().Before(flow.expires) {
		return false
	}
	var claims struct {
		Username string `json:"preferred_username"`
		Party    string `json:"azp"`
	}
	if id.Claims(&claims) != nil || claims.Username != "akadmin" || (claims.Party != "" && claims.Party != a.client) {
		return false
	}
	h := a.h
	// A held login requires the existing interactive phone ceremony. Never mint
	// a session on that path or issue an approval a browser cannot collect.
	if approvals := h.approvals; approvals != nil {
		st := approvals.settings()
		if st.Hold && st.SignIns != "off" && approvals.phones() > 0 {
			if away, _ := approvals.Away(approvals.now()); away {
				return false
			}
		}
	}
	held, ask, away := h.approvals.SignIn(r, deviceName(r), false)
	if held != nil {
		return false
	}
	sid := h.auth.NewSessionVia(w, r, "authentik")
	h.approvals.MarkActive(time.Now())
	if ask {
		h.approvals.Signed(sid, deviceName(r), clientIP(r), away)
	}
	h.record(SignInRecord{Method: "authentik", OK: true, Device: deviceName(r), IP: clientIP(r)})
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return true
}
