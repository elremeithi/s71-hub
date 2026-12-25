package main

// Unlocking from the phone. While the server is unlocked, the RaidPilot app makes a key on the phone
// (in Android's hardware key store, usable only after a fingerprint, face or the phone's PIN) and
// gives the hub its public half, with the hub code. During a lock, the app asks for a one-time
// challenge, signs it with that key, and sends it with the hub code. A password alone can't
// unlock: it needs the phone, the person holding it, and the code.
//
// These two calls are the only ones answered from outside the home network while locked. The
// Cloudflare panic rule lets them through too, so the phone can unlock over the usual address
// when that still leads to the hub, or over a VPN or the home Wi-Fi when it doesn't.

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

type UnlockKey struct {
	ID     string `json:"id"`
	Device string `json:"device"`
	Pub    string `json:"pub"` // base64 X.509 SubjectPublicKeyInfo, EC P-256
	Added  int64  `json:"added"`
	Used   int64  `json:"used,omitempty"`
	Seal   string `json:"seal,omitempty"` // base64 AES key shared with the phone, for the relay
	// Session is the phone's sign-in when it was set up (empty: before the hub kept it).
	Session string `json:"session,omitempty"`
}

const (
	unlockChallengePath = "/api/panic/challenge"
	unlockRemotePath    = "/api/panic/remote-unlock"
	challengeTTL        = 2 * time.Minute
)

type challenges struct {
	mu sync.Mutex
	m  map[string]time.Time
}

var unlockNonces = &challenges{m: map[string]time.Time{}}

func (c *challenges) issue() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, exp := range c.m {
		if now.After(exp) {
			delete(c.m, k)
		}
	}
	if len(c.m) > 200 { // nobody needs this many at once
		for k := range c.m {
			delete(c.m, k)
			break
		}
	}
	n := randHex(16)
	c.m[n] = now.Add(challengeTTL)
	return n
}

// take uses a challenge up: each is good for one try.
func (c *challenges) take(n string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	exp, ok := c.m[n]
	delete(c.m, n)
	return ok && time.Now().Before(exp)
}

// unlockMessage is what the phone signs.
func unlockMessage(nonce, keyID string, restore bool) []byte {
	r := "0"
	if restore {
		r = "1"
	}
	return []byte("s71-hub-unlock\n" + nonce + "\n" + keyID + "\n" + r)
}

func parseUnlockKey(pub string) (*ecdsa.PublicKey, error) {
	der, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pub))
	if err != nil {
		return nil, errors.New("the key isn't base64")
	}
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, errors.New("the key isn't a public key")
	}
	ek, ok := k.(*ecdsa.PublicKey)
	if !ok || ek.Curve.Params().BitSize != 256 {
		return nil, errors.New("the key must be EC P-256")
	}
	return ek, nil
}

// remoteRoutes answers the phone's two calls, locked or not.
func (p *Panic) remote(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.Method == "GET" && r.URL.Path == unlockChallengePath:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, p.challenge())
		return true
	case r.Method == "POST" && r.URL.Path == unlockRemotePath:
		p.remoteUnlock(w, r)
		return true
	}
	return false
}

func (p *Panic) challenge() map[string]any {
	out := map[string]any{"active": p.locked.Load()}
	if p.locked.Load() {
		out["nonce"] = unlockNonces.issue()
		out["since"] = p.h.store.Get().Panic.Since
	}
	return out
}

func (p *Panic) remoteUnlock(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key, Nonce, Sig, Code string
		Restore               bool
	}
	if readJSON(r, &in) != nil || r.Header.Get("X-S71") == "" {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	code, err := p.unlockWith(r, in.Key, in.Nonce, in.Sig, in.Code, in.Restore, "")
	if err != nil {
		jsonErr(w, code, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// unlockWith checks a phone's signed unlock and the hub code, then unlocks.
func (p *Panic) unlockWith(r *http.Request, keyID, nonce, sig, code string, restore bool, via string) (int, error) {
	if !p.locked.Load() {
		return 409, errors.New("the server isn't locked")
	}
	h := p.h
	var key *UnlockKey
	why := "the phone's key isn't one the hub knows"
	err := h.auth.throttled(r, func() bool {
		if !unlockNonces.take(nonce) {
			why = "the request is too old: try again"
			return false
		}
		for _, k := range h.store.Get().UnlockKeys {
			if k.ID == keyID {
				key = &k
			}
		}
		if key == nil {
			return false
		}
		pub, err := parseUnlockKey(key.Pub)
		s, err2 := base64.StdEncoding.DecodeString(sig)
		sum := sha256.Sum256(unlockMessage(nonce, key.ID, restore))
		if err != nil || err2 != nil || !ecdsa.VerifyASN1(pub, sum[:], s) {
			why = "the phone's signature doesn't match"
			return false
		}
		if h.auth.totpKey != nil {
			why = "wrong code"
			return strings.TrimSpace(code) != "" && h.auth.totpOK(code)
		}
		why = "wrong password"
		return code != "" && code == h.cfg.Password
	})
	if err != nil {
		if !strings.HasPrefix(err.Error(), "too many") {
			err = errors.New(why)
		}
		L.Warnf("panic", "unlock from a phone refused: %v (%s)", err, clientIP(r))
		return 403, err
	}
	_ = h.store.Update(func(s *State) error {
		for i := range s.UnlockKeys {
			if s.UnlockKeys[i].ID == key.ID {
				s.UnlockKeys[i].Used = time.Now().UnixMilli()
			}
		}
		return nil
	})
	if via == "" {
		via = "the phone " + key.Device + " (" + clientIP(r) + ")"
	}
	how := "from " + via
	if restore {
		how += ", and what was running was started again"
	}
	go func() {
		if err := p.Unlock(restore, how); err != nil {
			L.Errorf("panic", "unlock: %v", err)
		}
	}()
	return 200, nil
}

func (h *Hub) unlockKeyRoutes(mux *http.ServeMux) {
	// the phone adds its key: signed in as the app, with the hub code
	mux.HandleFunc("POST /api/app/unlock-key", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Pub, Code string }
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if !s.App {
			jsonErr(w, 403, errors.New("add the key from the RaidPilot app on the phone"))
			return
		}
		if _, err := parseUnlockKey(in.Pub); err != nil {
			jsonErr(w, 400, err)
			return
		}
		if err := h.checkCode(r, in.Code); err != nil {
			jsonErr(w, 403, err)
			return
		}
		seal := make([]byte, 32)
		_, _ = rand.Read(seal)
		k := UnlockKey{ID: "k" + randHex(8), Device: s.Device, Pub: strings.TrimSpace(in.Pub), Added: time.Now().UnixMilli(), Seal: base64.StdEncoding.EncodeToString(seal), Session: s.ID}
		err := h.store.Update(func(st *State) error {
			if len(st.UnlockKeys) >= 10 {
				return errors.New("ten phones can already unlock the server: remove one on the Server page first")
			}
			st.UnlockKeys = append(st.UnlockKeys, k)
			return nil
		})
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		L.Warnf("panic", "%s can now unlock the server (%s)", s.Device, clientIP(r))
		h.panic.plugin.Changed()
		go func() {
			_ = h.guard.sendFn("A phone can now unlock the server", s.Device+" was set up to unlock the server after the panic button. If this wasn't you, remove it on the hub's Server page.")
		}()
		out := map[string]any{"id": k.ID, "seal": k.Seal}
		if h.relay.On() {
			out["relay"] = h.relay.url
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /api/panic/keys", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		out := []map[string]any{}
		for _, k := range h.store.Get().UnlockKeys {
			out = append(out, map[string]any{"id": k.ID, "device": k.Device, "added": k.Added, "used": k.Used})
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("DELETE /api/panic/keys/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		id := r.PathValue("id")
		found := false
		_ = h.store.Update(func(st *State) error {
			for i, k := range st.UnlockKeys {
				if k.ID == id {
					st.UnlockKeys = append(st.UnlockKeys[:i], st.UnlockKeys[i+1:]...)
					found = true
					break
				}
			}
			return nil
		})
		if !found {
			jsonErr(w, 404, errors.New("no such phone"))
			return
		}
		L.Infof("panic", "a phone can no longer unlock the server (removed by %s)", who(s))
		h.panic.plugin.Changed()
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}
