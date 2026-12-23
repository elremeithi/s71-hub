package main

import (
	"context"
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
	"sync"
	"testing"
	"time"
)

// approvalEnv: the panic test hub, with one phone set up and the sign-in routes.
func approvalEnv(t *testing.T) (*Hub, http.Handler, *ecdsa.PrivateKey, UnlockKey, *[]func()) {
	t.Helper()
	h, _, _ := panicEnv(t)
	h.clip = newClipboard(h)
	h.approvals = newApprovals(h)
	var timers []func()
	var mu sync.Mutex
	h.approvals.after = func(_ time.Duration, f func()) *time.Timer {
		mu.Lock()
		timers = append(timers, f)
		mu.Unlock()
		return time.NewTimer(time.Hour)
	}
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	seal := make([]byte, 32)
	_, _ = rand.Read(seal)
	k := UnlockKey{ID: "kphone", Device: "Pixel 7", Pub: base64.StdEncoding.EncodeToString(der), Seal: base64.StdEncoding.EncodeToString(seal)}
	_ = h.store.Update(func(s *State) error { s.UnlockKeys = []UnlockKey{k}; return nil })
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		// the same as the real route, without the credential check
		held, ask, away := h.approvals.SignIn(r, deviceName(r), false)
		if held != nil {
			writeJSON(w, 403, map[string]any{"approval": held.ID, "ticket": held.ticket})
			return
		}
		id := h.auth.NewSession(w, r)
		if ask {
			h.approvals.Signed(id, deviceName(r), clientIP(r), away)
		}
		writeJSON(w, 200, map[string]any{"ok": true, "id": id})
	})
	h.approvalRoutes(mux)
	h.relay = newRelayClient(h)
	return h, mux, priv, k, &timers
}

func setApprovals(h *Hub, s ApprovalSettings) {
	s.Set = true
	_ = h.store.Update(func(st *State) error { st.Approvals.Settings = s; return nil })
}

func awayNow() []AwayRange {
	hr := time.Now().Hour()
	return []AwayRange{{From: hr, To: (hr + 1) % 24}}
}

func signApprove(t *testing.T, priv *ecdsa.PrivateKey, id string) string {
	sum := sha256.Sum256(approveMessage(id, "me"))
	sig, err := ecdsa.SignASN1(rand.Reader, priv, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(sig)
}

func TestHeldSignIn(t *testing.T) {
	h, mux, priv, k, _ := approvalEnv(t)
	setApprovals(h, ApprovalSettings{SignIns: "always", Hold: true, Timeout: 10, Away: awayNow()})

	w := pcall(mux, preq("POST", "203.0.113.5", "/api/login", `{}`))
	var held struct{ Approval, Ticket string }
	_ = json.Unmarshal(w.Body.Bytes(), &held)
	if w.Code != 403 || held.Approval == "" || held.Ticket == "" || len(w.Result().Cookies()) != 0 {
		t.Fatalf("held: %d %s", w.Code, w.Body)
	}
	wait := func(ticket string) (string, *httptest.ResponseRecorder) {
		r := preq("POST", "203.0.113.5", "/api/login/wait", `{"id":"`+held.Approval+`","ticket":"`+ticket+`"}`)
		r.Header.Set("X-S71", "1")
		w := pcall(mux, r)
		var out struct{ State string }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out.State, w
	}
	if s, _ := wait(held.Ticket); s != "waiting" {
		t.Fatalf("waiting: %s", s)
	}
	if s, _ := wait("guess"); s != "unknown" {
		t.Fatalf("another browser: %s", s)
	}
	// letting it in takes the phone's key
	if _, err := h.approvals.Answer(held.Approval, "me", "", "", "the page"); err == nil {
		t.Fatal("no signature")
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if _, err := h.approvals.Answer(held.Approval, "me", k.ID, signApprove(t, other, held.Approval), "x"); err == nil {
		t.Fatal("another key")
	}
	if res, err := h.approvals.Answer(held.Approval, "me", k.ID, signApprove(t, priv, held.Approval), "x"); err != nil || res != "Let in" {
		t.Fatalf("approve: %q %v", res, err)
	}
	s, w2 := wait(held.Ticket)
	if s != "approved" || len(w2.Result().Cookies()) != 1 {
		t.Fatalf("approved: %s %v", s, w2.Result().Cookies())
	}
	if s, _ := wait(held.Ticket); s != "unknown" {
		t.Fatalf("collected once: %s", s)
	}
	if r := h.store.Get().Approvals.Recent; len(r) != 1 || r[0].By != "Pixel 7" {
		t.Fatalf("recent: %+v", r)
	}
}

func TestHeldSignInTimesOut(t *testing.T) {
	h, mux, _, _, timers := approvalEnv(t)
	setApprovals(h, ApprovalSettings{SignIns: "always", Hold: true, Timeout: 5, OnTimeout: "nothing", Away: awayNow()})
	w := pcall(mux, preq("POST", "203.0.113.5", "/api/login", `{}`))
	var held struct{ Approval, Ticket string }
	_ = json.Unmarshal(w.Body.Bytes(), &held)
	(*timers)[0]()
	if st, _ := h.approvals.Collect(held.Approval, held.Ticket); st != "refused" {
		t.Fatalf("a held sign-in never gets in by itself: %s", st)
	}
	if h.panic.Locked() {
		t.Fatal("no panic for nothing")
	}
}

func TestSignInPromptBlock(t *testing.T) {
	h, mux, _, _, _ := approvalEnv(t)
	setApprovals(h, ApprovalSettings{SignIns: "always", Hold: true, Timeout: 10})
	w := pcall(mux, preq("POST", "203.0.113.5", "/api/login", `{}`))
	if w.Code != 200 {
		t.Fatalf("not away: lets in: %d", w.Code)
	}
	p := h.approvals.Pending()
	if len(p) != 1 || p[0]["held"] != false {
		t.Fatalf("a prompt follows: %v", p)
	}
	if len(h.auth.List()) != 1 {
		t.Fatal("signed in")
	}
	if res, err := h.approvals.Answer(p[0]["id"].(string), "block", "", "", "Pixel 7"); err != nil || res != "Signed out" {
		t.Fatalf("block: %q %v", res, err)
	}
	if len(h.auth.List()) != 0 {
		t.Fatal("block signs it out")
	}
	if _, err := h.approvals.Answer(p[0]["id"].(string), "me", "", "", "x"); err == nil {
		t.Fatal("answered once")
	}
}

func TestSignInOff(t *testing.T) {
	h, mux, _, _, _ := approvalEnv(t)
	setApprovals(h, ApprovalSettings{SignIns: "off", Hold: true, Away: awayNow()})
	if w := pcall(mux, preq("POST", "203.0.113.5", "/api/login", `{}`)); w.Code != 200 || len(h.approvals.Pending()) != 0 {
		t.Fatalf("off: %d %v", w.Code, h.approvals.Pending())
	}
	_ = h.store.Update(func(s *State) error { s.UnlockKeys = nil; return nil })
	setApprovals(h, ApprovalSettings{SignIns: "always", Hold: true, Away: awayNow()})
	if w := pcall(mux, preq("POST", "203.0.113.5", "/api/login", `{}`)); w.Code != 200 {
		t.Fatalf("without a phone nothing is held: %d", w.Code)
	}
}

func TestAlertTimeoutPanics(t *testing.T) {
	h, _, _, _, timers := approvalEnv(t)
	setApprovals(h, ApprovalSettings{SignIns: "always", Alerts: true, Timeout: 10, OnTimeout: "panic"})
	h.approvals.Alert("Possible ransomware: files being rewritten from PC", "")
	if len(h.approvals.Pending()) != 1 {
		t.Fatal("asked")
	}
	(*timers)[0]()
	for i := 0; i < 100 && !h.panic.Locked(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !h.panic.Locked() || !strings.Contains(h.store.Get().Panic.By, "nobody") {
		t.Fatalf("no answer: panic: %+v", h.store.Get().Panic)
	}
	waitLock(h.panic)
}

func TestAwayHours(t *testing.T) {
	h, _, _, _, _ := approvalEnv(t)
	setApprovals(h, ApprovalSettings{Learn: true})
	now := time.Date(2026, 12, 22, 3, 30, 0, 0, time.Local)
	if away, _ := h.approvals.Away(now); away {
		t.Fatal("nothing learned yet: not away")
	}
	// 12 days of use from 9 to 17
	_ = h.store.Update(func(s *State) error {
		s.Approvals.Days = map[string]uint32{}
		for i := 0; i < 12; i++ {
			var m uint32
			for hr := 9; hr <= 17; hr++ {
				m |= 1 << hr
			}
			s.Approvals.Days[now.AddDate(0, 0, -i).Format(dayFmt)] = m
		}
		return nil
	})
	usual, learned := h.approvals.Usual(now)
	if !learned || !usual[8] || !usual[12] || !usual[18] || usual[3] || usual[20] {
		t.Fatalf("usual: %v %v", usual, learned)
	}
	if away, why := h.approvals.Away(now); !away || !strings.Contains(why, "usually") {
		t.Fatalf("3:30 is away: %v %s", away, why)
	}
	if away, _ := h.approvals.Away(now.Add(9 * time.Hour)); away {
		t.Fatal("12:30 is not")
	}
	setApprovals(h, ApprovalSettings{Learn: false, Away: []AwayRange{{From: 22, To: 6}}})
	if away, _ := h.approvals.Away(now); !away {
		t.Fatal("22 to 6 wraps past midnight")
	}
	if away, _ := h.approvals.Away(now.Add(9 * time.Hour)); away {
		t.Fatal("12:30")
	}
	h.approvals.MarkActive(now)
	if h.store.Get().Approvals.Days[now.Format(dayFmt)]&(1<<3) == 0 {
		t.Fatal("marked")
	}
}

// sealFor makes what the phone sends through the relay.
func sealFor(t *testing.T, k UnlockKey, what string, body any, at time.Time, nonce string) []byte {
	b, _ := json.Marshal(body)
	plain, _ := json.Marshal(sealedRequest{P: what, B: b, T: at.UnixMilli(), N: nonce})
	sk, _ := base64.StdEncoding.DecodeString(k.Seal)
	env, err := sealBox(sk, sealAAD("req", k.ID, ""), plain)
	if err != nil {
		t.Fatal(err)
	}
	env.K = k.ID
	out, _ := json.Marshal(env)
	return out
}

func openFor(t *testing.T, k UnlockKey, nonce string, reply any) (int, map[string]any) {
	t.Helper()
	env, ok := reply.(sealEnvelope)
	if !ok {
		t.Fatalf("not sealed: %v", reply)
	}
	sk, _ := base64.StdEncoding.DecodeString(k.Seal)
	plain, err := sealOpen(sk, sealAAD("res", k.ID, nonce), env)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	var out struct {
		S int
		B json.RawMessage
	}
	_ = json.Unmarshal(plain, &out)
	var m map[string]any
	_ = json.Unmarshal(out.B, &m)
	return out.S, m
}

func TestRelaySealed(t *testing.T) {
	h, _, priv, k, _ := approvalEnv(t)
	ctx := context.Background()
	rc := h.relay
	now := time.Now()

	code, out := openFor(t, k, "n0000000000000001", rc.handle(ctx, sealFor(t, k, "challenge", nil, now, "n0000000000000001")))
	if code != 200 || out["active"] != false {
		t.Fatalf("challenge: %d %v", code, out)
	}
	if c, _ := openFor(t, k, "n0000000000000001", rc.handle(ctx, sealFor(t, k, "challenge", nil, now, "n0000000000000001"))); c != 409 {
		t.Fatalf("replayed: %d", c)
	}
	if c, _ := openFor(t, k, "n0000000000000002", rc.handle(ctx, sealFor(t, k, "challenge", nil, now.Add(-5*time.Minute), "n0000000000000002"))); c != 400 {
		t.Fatalf("old: %d", c)
	}
	// an answer sealed for another question doesn't open
	env := rc.handle(ctx, sealFor(t, k, "challenge", nil, now, "n0000000000000003")).(sealEnvelope)
	sk, _ := base64.StdEncoding.DecodeString(k.Seal)
	if _, err := sealOpen(sk, sealAAD("res", k.ID, "n0000000000000004"), env); err == nil {
		t.Fatal("answers are bound to their question")
	}
	// someone else's key, or the relay making one up
	bad := k
	bad.Seal = base64.StdEncoding.EncodeToString(make([]byte, 32))
	if m, ok := rc.handle(ctx, sealFor(t, bad, "panic", nil, now, "n0000000000000005")).(map[string]string); !ok || m["error"] == "" {
		t.Fatal("a made-up message is turned away")
	}
	if h.panic.Locked() {
		t.Fatal("and does nothing")
	}

	// a held sign-in let in through the relay, with the phone's signature
	setApprovals(h, ApprovalSettings{SignIns: "always", Hold: true, Timeout: 10, Away: awayNow()})
	held, _, _ := h.approvals.SignIn(preq("POST", "203.0.113.5", "/", ""), "Chrome on Windows", false)
	code, out = openFor(t, k, "n0000000000000006", rc.handle(ctx, sealFor(t, k, "answer", map[string]string{"id": held.ID, "answer": "me", "sig": signApprove(t, priv, held.ID)}, now, "n0000000000000006")))
	if code != 200 || out["result"] != "Let in" {
		t.Fatalf("answer: %d %v", code, out)
	}

	// panic through the relay, then unlock through it
	if c, _ := openFor(t, k, "n0000000000000007", rc.handle(ctx, sealFor(t, k, "panic", nil, now, "n0000000000000007"))); c != 200 {
		t.Fatal("panic")
	}
	for i := 0; i < 100 && !h.panic.Locked(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	waitLock(h.panic)
	_, ch := openFor(t, k, "n0000000000000008", rc.handle(ctx, sealFor(t, k, "challenge", nil, now, "n0000000000000008")))
	nonce, _ := ch["nonce"].(string)
	sum := sha256.Sum256(unlockMessage(nonce, k.ID, false))
	sig, _ := ecdsa.SignASN1(rand.Reader, priv, sum[:])
	code, out = openFor(t, k, "n0000000000000009", rc.handle(ctx, sealFor(t, k, "unlock", map[string]any{"nonce": nonce, "sig": base64.StdEncoding.EncodeToString(sig), "code": "testpass123"}, now, "n0000000000000009")))
	if code != 200 {
		t.Fatalf("unlock: %d %v", code, out)
	}
	for i := 0; i < 100 && h.panic.Locked(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if h.panic.Locked() || !strings.Contains(h.store.Get().Panic.EndedHow, "through the relay") {
		t.Fatalf("unlocked: %+v", h.store.Get().Panic)
	}
}

// The hub's loop against a stand-in relay: picks a message up and posts the sealed answer back.
func TestRelayClientLoop(t *testing.T) {
	h, _, _, k, _ := approvalEnv(t)
	msg := sealFor(t, k, "approvals", nil, time.Now(), "n000000000000000a")
	got := make(chan []byte, 1)
	served := false
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer relay-token-relay-token-1234" {
			w.WriteHeader(401)
			return
		}
		switch {
		case r.URL.Path == "/v1/hub/next":
			mu.Lock()
			first := !served
			served = true
			mu.Unlock()
			if first {
				_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "j1", "body": json.RawMessage(msg)}})
				return
			}
			time.Sleep(50 * time.Millisecond)
			_, _ = w.Write([]byte("[]"))
		case r.URL.Path == "/v1/hub/reply/j1":
			var b json.RawMessage
			_ = json.NewDecoder(r.Body).Decode(&b)
			got <- b
		default:
			w.WriteHeader(404) // as the Go relay does: no WebSocket there
		}
	}))
	defer srv.Close()
	h.relay.url, h.relay.token = srv.URL, "relay-token-relay-token-1234"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.relay.Run(ctx)
	select {
	case b := <-got:
		var env sealEnvelope
		_ = json.Unmarshal(b, &env)
		if c, _ := openFor(t, k, "n000000000000000a", env); c != 200 {
			t.Fatalf("answer: %d", c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
	}
	if st := h.relay.Status(); st["connected"] != true {
		t.Fatalf("status: %v", st)
	}
	if e := panicExpression(h.relay.Host()); !strings.Contains(e, `http.host ne "127.0.0.1"`) {
		t.Fatalf("the relay passes the Cloudflare rule: %s", e)
	}
}

// The Server page reads these lists: they must never be null, even before anything is set.
func TestApprovalListsNeverNull(t *testing.T) {
	for _, s := range []ApprovalSettings{{}, {Set: true}, {Set: true, Away: []AwayRange{{From: 5, To: 5}}}} {
		if b, _ := json.Marshal(s.norm()); strings.Contains(string(b), `"away":null`) {
			t.Fatalf("away is null: %s", b)
		}
	}
}
