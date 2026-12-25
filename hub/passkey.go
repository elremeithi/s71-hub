package main

// Passkeys (WebAuthn), with github.com/go-webauthn/webauthn (BSD-3-Clause). Added in Settings
// while signed in (after the authenticator code, or the password when that's off), used on the
// sign-in page without a username. The relying party is the address the hub is opened at, or
// HUB_PASSKEY_RPID (e.g. example.com, to use one passkey on every hub address under it). Each
// passkey keeps the relying party it was made for and works only there.

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

type Passkey struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	RPID     string              `json:"rpId"`
	Cred     webauthn.Credential `json:"cred"`
	Created  int64               `json:"created"`
	LastUsed int64               `json:"lastUsed,omitempty"`
}

func (p Passkey) public() map[string]any {
	return map[string]any{"id": p.ID, "name": p.Name, "rpId": p.RPID, "created": p.Created, "lastUsed": p.LastUsed}
}

type ceremony struct {
	data    webauthn.SessionData
	rpID    string
	origin  string
	reg     bool
	expires time.Time
}

// passkeyUser is the hub's one user, as WebAuthn sees it.
type passkeyUser struct {
	id    []byte
	name  string
	creds []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte                         { return u.id }
func (u passkeyUser) WebAuthnName() string                       { return u.name }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.name }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// rpID is the relying party for this request: HUB_PASSKEY_RPID when the address is under it,
// else the address's host name. IP addresses can't have passkeys.
func (h *Hub) rpID(r *http.Request) (string, error) {
	host := r.Host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		host = hh
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" || net.ParseIP(strings.Trim(host, "[]")) != nil {
		return "", errors.New("passkeys need the hub's name in the address, not an IP address")
	}
	if want := strings.ToLower(strings.TrimSpace(env("HUB_PASSKEY_RPID", ""))); want != "" {
		if host != want && !strings.HasSuffix(host, "."+want) {
			return "", errors.New("this address isn't under HUB_PASSKEY_RPID (" + want + ")")
		}
		host = want
	}
	return host, nil
}

func (h *Hub) webauthnFor(r *http.Request) (*webauthn.WebAuthn, string, string, error) {
	rp, err := h.rpID(r)
	if err != nil {
		return nil, "", "", err
	}
	origin := requestOrigin(r)
	if !isHTTPS(r) && rp != "localhost" {
		return nil, "", "", errors.New("passkeys need the hub to be opened over https")
	}
	wa, err := webauthn.New(&webauthn.Config{RPID: rp, RPDisplayName: "RaidPilot", RPOrigins: []string{origin}})
	return wa, rp, origin, err
}

func (h *Hub) passkeyUser(rp string) passkeyUser {
	st := h.store.Get().Login
	id, _ := hex.DecodeString(st.UserID)
	u := passkeyUser{id: id, name: h.cfg.User}
	for _, p := range st.Passkeys {
		if p.RPID == rp {
			u.creds = append(u.creds, p.Cred)
		}
	}
	return u
}

func (l *Logins) keep(c *ceremony) string {
	id := randHex(16)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for k, x := range l.cers {
		if now.After(x.expires) {
			delete(l.cers, k)
		}
	}
	if len(l.cers) > 200 { // a flood of starts: forget the lot rather than grow
		l.cers = map[string]*ceremony{}
	}
	l.cers[id] = c
	return id
}

// take returns a ceremony once.
func (l *Logins) take(id string, reg bool) *ceremony {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := l.cers[id]
	delete(l.cers, id)
	if c == nil || c.reg != reg || l.now().After(c.expires) {
		return nil
	}
	return c
}

// passkeyLogin checks a passkey's answer and returns whose it is, and the passkey's id.
func (h *Hub) passkeyLogin(r *http.Request, c *ceremony, cred []byte) (*Hub, string, error) {
	wa, rp, origin, err := h.webauthnFor(r)
	if err != nil {
		return nil, "", err
	}
	if rp != c.rpID || origin != c.origin {
		return nil, "", errors.New("the address changed during sign-in")
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(cred)
	if err != nil {
		return nil, "", errors.New("the passkey's answer couldn't be read")
	}
	var whose *Hub
	var found *webauthn.Credential
	got, err := wa.ValidateDiscoverableLogin(func(rawID, handle []byte) (webauthn.User, error) {
		for _, x := range h.logins.everyone() {
			if user := x.passkeyUser(rp); len(user.id) > 0 && bytes.Equal(handle, user.id) {
				whose = x
				return user, nil
			}
		}
		return nil, errors.New("not a passkey for this hub")
	}, c.data, parsed)
	if err != nil {
		return nil, "", errors.New("that passkey isn't one of this hub's, or it didn't verify")
	}
	found = got
	if found.Authenticator.CloneWarning {
		return nil, "", errors.New("that passkey's counter went backwards, so it may be a copy: it was refused")
	}
	id := ""
	_ = whose.store.Update(func(s *State) error {
		for i := range s.Login.Passkeys {
			p := &s.Login.Passkeys[i]
			if p.RPID == rp && bytes.Equal(p.Cred.ID, found.ID) {
				p.Cred.Authenticator.SignCount = found.Authenticator.SignCount
				p.Cred.Flags = found.Flags
				p.LastUsed = time.Now().UnixMilli()
				id = p.ID
			}
		}
		return nil
	})
	if id == "" {
		return nil, "", errors.New("that passkey was removed")
	}
	return whose, id, nil
}

func (h *Hub) passkeyRoutes(mux *http.ServeMux) {
	l := h.logins
	mux.HandleFunc("POST /api/login/passkey/begin", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-S71") != "1" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if !l.ways().Passkey || !slices.ContainsFunc(l.everyone(), func(x *Hub) bool { return len(x.store.Get().Login.Passkeys) > 0 }) {
			jsonErr(w, 409, errors.New("signing in with a passkey isn't available"))
			return
		}
		if l.limited("pk:"+clientIP(r), 20) {
			jsonErr(w, 429, errors.New("too many tries from here: wait a few minutes"))
			return
		}
		wa, rp, origin, err := h.webauthnFor(r)
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		opts, data, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
		if err != nil {
			jsonErr(w, 500, err)
			return
		}
		id := l.keep(&ceremony{data: *data, rpID: rp, origin: origin, expires: l.now().Add(5 * time.Minute)})
		writeJSON(w, 200, map[string]any{"ceremony": id, "options": opts})
	})
	mux.HandleFunc("POST /api/login/passkey/finish", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Ceremony   string
			Credential json.RawMessage
		}
		if readJSON(r, &in) != nil || r.Header.Get("X-S71") != "1" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		c := l.take(in.Ceremony, false)
		if c == nil {
			jsonErr(w, 409, errors.New("this sign-in ran out: try again"))
			return
		}
		var why error
		var keyID string
		var x *Hub
		err := h.auth.locked(clientIP(r))
		if err == nil {
			if x, keyID, why = h.passkeyLogin(r, c, in.Credential); why != nil {
				err = h.auth.refuse(clientIP(r))
			}
		}
		if err != nil {
			msg := err.Error()
			if why != nil && !strings.HasPrefix(msg, "too many") {
				msg = why.Error()
			}
			L.Warnf("auth", "passkey sign-in refused from %s: %s", clientIP(r), msg)
			h.record(SignInRecord{Method: "passkey", Device: deviceName(r), IP: clientIP(r), Where: h.where(r), Note: msg})
			jsonErr(w, 401, errors.New(msg))
			return
		}
		x.auth.passed(clientIP(r))
		name := ""
		for _, p := range x.store.Get().Login.Passkeys {
			if p.ID == keyID {
				name = p.Name
			}
		}
		// a passkey is strong, but away hours still hold it for the phone, as a password would be
		held, ask, away := x.approvals.SignIn(r, deviceName(r), false)
		if held != nil {
			L.Warnf("auth", "passkey sign-in held for approval on the phone: %s from %s", deviceName(r), clientIP(r))
			writeJSON(w, 403, map[string]any{"error": "This sign-in waits for your approval on your phone.", "approval": held.ID, "ticket": held.ticket, "expires": held.Expires})
			return
		}
		id := x.auth.NewSessionVia(w, r, "passkey")
		x.approvals.MarkActive(time.Now())
		if ask {
			x.approvals.Signed(id, deviceName(r), clientIP(r), away)
		}
		L.Infof("auth", "signed in on the web page with the passkey %q: %s%s from %s", name, x.by(), deviceName(r), clientIP(r))
		x.record(SignInRecord{Method: "passkey", OK: true, Device: deviceName(r), IP: clientIP(r), Where: h.where(r), Note: "passkey " + name})
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	// adding one, signed in
	mux.HandleFunc("POST /api/passkeys/begin", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Code string }
		_ = readJSON(r, &in)
		if err := h.checkCode(r, in.Code); err != nil {
			jsonErr(w, 403, err)
			return
		}
		wa, rp, origin, err := h.webauthnFor(r)
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		if h.store.Get().Login.UserID == "" {
			uid := randHex(32)
			_ = h.store.Update(func(st *State) error {
				if st.Login.UserID == "" {
					st.Login.UserID = uid
				}
				return nil
			})
		}
		user := h.passkeyUser(rp)
		opts, data, err := wa.BeginRegistration(user,
			webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
			webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, RequireResidentKey: protocol.ResidentKeyRequired(), UserVerification: protocol.VerificationRequired}),
			webauthn.WithExclusions(webauthn.Credentials(user.creds).CredentialDescriptors()))
		if err != nil {
			jsonErr(w, 500, err)
			return
		}
		id := l.keep(&ceremony{data: *data, rpID: rp, origin: origin, reg: true, expires: l.now().Add(5 * time.Minute)})
		writeJSON(w, 200, map[string]any{"ceremony": id, "options": opts})
	}))
	mux.HandleFunc("POST /api/passkeys/finish", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Ceremony, Name string
			Credential     json.RawMessage
		}
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		c := l.take(in.Ceremony, true)
		if c == nil {
			jsonErr(w, 409, errors.New("this ran out: try again"))
			return
		}
		wa, rp, origin, err := h.webauthnFor(r)
		if err != nil || rp != c.rpID || origin != c.origin {
			jsonErr(w, 409, errors.New("the address changed while adding the passkey"))
			return
		}
		parsed, err := protocol.ParseCredentialCreationResponseBytes(in.Credential)
		if err != nil {
			jsonErr(w, 400, errors.New("the passkey's answer couldn't be read"))
			return
		}
		cred, err := wa.CreateCredential(h.passkeyUser(rp), c.data, parsed)
		if err != nil {
			jsonErr(w, 400, errors.New("the passkey didn't verify: "+err.Error()))
			return
		}
		name := cleanName(in.Name, deviceName(r))
		p := Passkey{ID: randHex(6), Name: name, RPID: rp, Cred: *cred, Created: time.Now().UnixMilli()}
		if err := h.store.Update(func(st *State) error {
			if len(st.Login.Passkeys) >= 20 {
				return errors.New("there are 20 passkeys already: remove one first")
			}
			st.Login.Passkeys = append(st.Login.Passkeys, p)
			return nil
		}); err != nil {
			jsonErr(w, 409, err)
			return
		}
		L.Warnf("auth", "passkey %q added for %s by %s", name, rp, who(s))
		writeJSON(w, 200, p.public())
	}))
	mux.HandleFunc("PUT /api/passkeys/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Name string }
		if readJSON(r, &in) != nil || strings.TrimSpace(in.Name) == "" {
			jsonErr(w, 400, errors.New("enter a name"))
			return
		}
		found := false
		name := cleanName(in.Name, "")
		_ = h.store.Update(func(st *State) error {
			for i := range st.Login.Passkeys {
				if st.Login.Passkeys[i].ID == r.PathValue("id") {
					st.Login.Passkeys[i].Name, found = name, true
				}
			}
			return nil
		})
		if !found {
			jsonErr(w, 404, errors.New("no such passkey"))
			return
		}
		L.Infof("auth", "passkey renamed to %q by %s", name, who(s))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("DELETE /api/passkeys/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		name := ""
		_ = h.store.Update(func(st *State) error {
			out := st.Login.Passkeys[:0]
			for _, p := range st.Login.Passkeys {
				if p.ID == r.PathValue("id") {
					name = p.Name
					continue
				}
				out = append(out, p)
			}
			st.Login.Passkeys = out
			return nil
		})
		if name == "" {
			jsonErr(w, 404, errors.New("no such passkey"))
			return
		}
		L.Warnf("auth", "passkey %q removed by %s", name, who(s))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}

func cleanName(n, def string) string {
	n = strings.Join(strings.Fields(n), " ")
	if n == "" {
		n = def
	}
	if r := []rune(n); len(r) > 40 {
		n = string(r[:40])
	}
	return n
}
