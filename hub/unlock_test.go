package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPhoneUnlock(t *testing.T) {
	h, _, srv := panicEnv(t)
	mux := srv
	h.panic.after = func(time.Duration, func()) *time.Timer { return time.NewTimer(time.Hour) }
	app := http2(h)

	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	pub := base64.StdEncoding.EncodeToString(der)

	// adding the key: only from the app, only with the code
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/", nil), "Pixel 7", "android")
	add := func(code string, bearer bool) *httptest.ResponseRecorder {
		r := preq("POST", "203.0.113.9", "/api/app/unlock-key", `{"pub":"`+pub+`","code":"`+code+`"}`)
		r.Header.Set("X-S71", "1")
		if bearer {
			r.Header.Set("Authorization", "Bearer "+tok)
		} else {
			signedIn(t, h, r)
		}
		return pcall(app, r)
	}
	if w := add("testpass123", false); w.Code != 403 {
		t.Fatalf("a web sign-in can't add a phone key: %d", w.Code)
	}
	if w := add("wrong", true); w.Code != 403 {
		t.Fatalf("wrong code: %d", w.Code)
	}
	w := add("testpass123", true)
	if w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	var added struct{ ID string }
	_ = json.Unmarshal(w.Body.Bytes(), &added)

	// not locked: nothing to do
	var c map[string]any
	_ = json.Unmarshal(pcall(mux, preq("GET", "203.0.113.9", "/api/panic/challenge", "")).Body.Bytes(), &c)
	if c["active"] != false || c["nonce"] != nil {
		t.Fatalf("challenge while unlocked: %v", c)
	}

	r := preq("POST", "192.168.1.20", "/api/panic", `{"mode":"hold"}`)
	signedIn(t, h, r)
	if w := pcall(mux, r); w.Code != 200 {
		t.Fatal(w.Body)
	}
	waitLock(h.panic)

	challenge := func() string {
		var c struct {
			Active bool
			Nonce  string
		}
		_ = json.Unmarshal(pcall(mux, preq("GET", "203.0.113.9", "/api/panic/challenge", "")).Body.Bytes(), &c)
		if !c.Active || len(c.Nonce) != 32 {
			t.Fatalf("challenge: %+v", c)
		}
		return c.Nonce
	}
	unlock := func(nonce, key, code string, restore bool, signer *ecdsa.PrivateKey) int {
		sum := sha256.Sum256(unlockMessage(nonce, key, restore))
		sig, _ := ecdsa.SignASN1(rand.Reader, signer, sum[:])
		body, _ := json.Marshal(map[string]any{"key": key, "nonce": nonce, "sig": base64.StdEncoding.EncodeToString(sig), "code": code, "restore": restore})
		r := preq("POST", "203.0.113.9", "/api/panic/remote-unlock", string(body))
		r.Header.Set("X-S71", "1")
		return pcall(mux, r).Code
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if c := unlock(challenge(), added.ID, "testpass123", false, other); c != 403 {
		t.Fatalf("another key: %d", c)
	}
	if c := unlock(challenge(), added.ID, "wrong", false, priv); c != 403 {
		t.Fatalf("wrong code: %d", c)
	}
	if c := unlock("0123456789abcdef0123456789abcdef", added.ID, "testpass123", false, priv); c != 403 {
		t.Fatalf("a made-up challenge: %d", c)
	}
	n := challenge()
	if c := unlock(n, "nobody", "testpass123", false, priv); c != 403 {
		t.Fatalf("unknown key: %d", c)
	}
	if c := unlock(n, added.ID, "testpass123", false, priv); c != 403 {
		t.Fatalf("a challenge is good for one try: %d", c)
	}
	if !h.panic.Locked() {
		t.Fatal("still locked after all that")
	}
	h.auth = mustAuth(t, h) // the refusals above count against the address; a new start
	if c := unlock(challenge(), added.ID, "testpass123", false, priv); c != 200 {
		t.Fatalf("unlock: %d", c)
	}
	waitLock(h.panic)
	for i := 0; i < 50 && h.panic.Locked(); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if h.panic.Locked() || !strings.Contains(h.store.Get().Panic.EndedHow, "Pixel 7") {
		t.Fatalf("unlocked from the phone: %+v", h.store.Get().Panic)
	}
	if h.store.Get().UnlockKeys[0].Used == 0 {
		t.Fatal("last used is kept")
	}
}

func mustAuth(t *testing.T, h *Hub) *Auth {
	t.Helper()
	a, err := newAuth(h.cfg, t.TempDir()+"/s.json")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestParseUnlockKey(t *testing.T) {
	priv, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if _, err := parseUnlockKey(base64.StdEncoding.EncodeToString(der)); err == nil {
		t.Fatal("P-384 is not accepted")
	}
	if _, err := parseUnlockKey("not base64!"); err == nil {
		t.Fatal("garbage is not accepted")
	}
}

func http2(h *Hub) *http.ServeMux {
	mux := http.NewServeMux()
	h.unlockKeyRoutes(mux)
	return mux
}
