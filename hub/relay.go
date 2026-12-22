package main

// The hub's side of the S71 Relay (see relay/ in this repository). The hub keeps an outgoing
// connection to the relay, picks up what phones sent there and answers it. This keeps working
// during a panic lock: it's one outgoing connection to one address you chose.
//
// Each phone set up to unlock the server shares a 32-byte key with the hub. Its messages are
// sealed with AES-256-GCM: the relay carries them but can't read, change or make them up, and
// each answer is bound to its question. A message older than two minutes, or seen before, is
// turned away, so the relay can't replay one either.

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type sealEnvelope struct {
	K  string `json:"k,omitempty"` // the phone's key id
	IV string `json:"iv"`
	C  string `json:"c"`
}

type sealedRequest struct {
	P string          `json:"p"` // what: challenge, unlock, approvals, wait, answer, panic
	B json.RawMessage `json:"b,omitempty"`
	T int64           `json:"t"` // ms
	N string          `json:"n"` // once only
}

func sealAAD(kind, keyID, nonce string) []byte {
	if kind == "req" {
		return []byte("s71r1 req " + keyID)
	}
	return []byte("s71r1 res " + keyID + " " + nonce)
}

func sealBox(key, aad, plain []byte) (sealEnvelope, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return sealEnvelope{}, err
	}
	g, _ := cipher.NewGCM(blk)
	iv := make([]byte, g.NonceSize())
	_, _ = rand.Read(iv)
	return sealEnvelope{IV: base64.StdEncoding.EncodeToString(iv), C: base64.StdEncoding.EncodeToString(g.Seal(nil, iv, plain, aad))}, nil
}

func sealOpen(key, aad []byte, e sealEnvelope) ([]byte, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, _ := cipher.NewGCM(blk)
	iv, err := base64.StdEncoding.DecodeString(e.IV)
	c, err2 := base64.StdEncoding.DecodeString(e.C)
	if err != nil || err2 != nil || len(iv) != g.NonceSize() {
		return nil, errors.New("not sealed")
	}
	return g.Open(nil, iv, c, aad)
}

type RelayClient struct {
	h     *Hub
	url   string
	token string
	hc    *http.Client
	mu    sync.Mutex
	seen  map[string]time.Time
	ok    time.Time // last good poll
	err   string
	now   func() time.Time
}

func newRelayClient(h *Hub) *RelayClient {
	u := strings.TrimRight(strings.TrimSpace(env("RELAY_URL", "")), "/")
	return &RelayClient{h: h, url: u, token: strings.TrimSpace(env("RELAY_TOKEN", "")), hc: &http.Client{Timeout: 45 * time.Second},
		seen: map[string]time.Time{}, now: time.Now}
}

func (rc *RelayClient) On() bool { return rc != nil && rc.url != "" && rc.token != "" }

// Host is the relay's name, so the panic button's Cloudflare rule doesn't block the relay too
// when it's on one of your domains.
func (rc *RelayClient) Host() string {
	if !rc.On() {
		return ""
	}
	u, err := url.Parse(rc.url)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func (rc *RelayClient) Status() map[string]any {
	if !rc.On() {
		return map[string]any{"on": false}
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return map[string]any{"on": true, "url": rc.url, "connected": rc.now().Sub(rc.ok) < 90*time.Second, "error": rc.err}
}

func (rc *RelayClient) Run(ctx context.Context) {
	if !rc.On() {
		return
	}
	L.Infof("relay", "connecting to the relay at %s", rc.url)
	wait := 5 * time.Second
	ws := true // the Cloudflare Worker relay; the Go relay answers 404 and is asked the old way
	for ctx.Err() == nil {
		if ws {
			err := rc.socket(ctx)
			if errors.Is(err, errNoSocket) {
				ws = false
				continue
			}
			rc.fail(err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = min(wait*2, time.Minute)
			continue
		}
		jobs, err := rc.next(ctx)
		if errors.Is(err, errNoPoll) {
			ws = true // a Worker relay after all, or a wrong address: try again after a pause
			rc.fail(errors.New("nothing at that address answers as an S71 Relay"))
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = min(wait*2, time.Minute)
			continue
		}
		rc.mu.Lock()
		if err != nil {
			if rc.err != err.Error() {
				L.Warnf("relay", "relay: %v", err)
			}
			rc.err = err.Error()
		} else {
			if rc.err != "" {
				L.Infof("relay", "connected to the relay again")
			}
			rc.err, rc.ok = "", rc.now()
		}
		rc.mu.Unlock()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = min(wait*2, time.Minute)
			continue
		}
		wait = 5 * time.Second
		for _, j := range jobs {
			go rc.answer(ctx, j.ID, j.Body)
		}
	}
}

var (
	errNoSocket = errors.New("the relay has no WebSocket")
	errNoPoll   = errors.New("the relay takes only a WebSocket")
)

func (rc *RelayClient) fail(err error) {
	if err == nil {
		return
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.err != err.Error() {
		L.Warnf("relay", "relay: %v", err)
	}
	rc.err = err.Error()
}

func (rc *RelayClient) connected() {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.err != "" {
		L.Infof("relay", "connected to the relay again")
	}
	rc.err, rc.ok = "", rc.now()
}

// socket stays connected to a Worker relay over a WebSocket until it drops. Cloudflare answers
// the keep-alive itself, so the relay sleeps (and costs nothing) while nobody sends anything.
func (rc *RelayClient) socket(ctx context.Context) error {
	u := "ws" + strings.TrimPrefix(rc.url, "http") + "/v1/hub/ws"
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	c, res, err := websocket.Dial(dctx, u, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + rc.token}}})
	cancel()
	if err != nil {
		if res != nil {
			switch res.StatusCode {
			case 404, 405:
				return errNoSocket
			case 401:
				return errors.New("the relay turned down RELAY_TOKEN: set the same on both")
			}
			return fmt.Errorf("the relay answered HTTP %d", res.StatusCode)
		}
		return errors.New("can't reach the relay")
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	rc.connected()
	cctx, stop := context.WithCancel(ctx)
	defer stop()
	pong := make(chan struct{}, 1)
	go func() { // keep-alive: a missing pong means the connection is gone
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-cctx.Done():
				return
			case <-t.C:
			}
			if c.Write(cctx, websocket.MessageText, []byte("ping")) != nil {
				stop()
				return
			}
			select {
			case <-pong:
				rc.connected()
			case <-time.After(20 * time.Second):
				rc.fail(errors.New("the relay stopped answering"))
				stop()
				return
			case <-cctx.Done():
				return
			}
		}
	}()
	for {
		_, b, err := c.Read(cctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return errors.New("the connection to the relay dropped")
		}
		if string(b) == "pong" {
			select {
			case pong <- struct{}{}:
			default:
			}
			continue
		}
		var m struct {
			Type string          `json:"type"`
			ID   string          `json:"id"`
			Body json.RawMessage `json:"body"`
		}
		if json.Unmarshal(b, &m) != nil || m.Type != "job" {
			continue
		}
		go func() {
			out, _ := json.Marshal(map[string]any{"type": "reply", "id": m.ID, "body": rc.handle(cctx, m.Body)})
			_ = c.Write(cctx, websocket.MessageText, out)
		}()
	}
}

type relayJob struct {
	ID   string          `json:"id"`
	Body json.RawMessage `json:"body"`
}

func (rc *RelayClient) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rc.url+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+rc.token)
	req.Header.Set("Content-Type", "application/json")
	return rc.hc.Do(req)
}

func (rc *RelayClient) next(ctx context.Context) ([]relayJob, error) {
	res, err := rc.do(ctx, "GET", "/v1/hub/next", nil)
	if err != nil {
		return nil, errors.New("can't reach the relay")
	}
	defer res.Body.Close()
	if res.StatusCode == 401 {
		return nil, errors.New("the relay turned down RELAY_TOKEN: set the same on both")
	}
	if res.StatusCode == 404 {
		return nil, errNoPoll
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("the relay answered HTTP %d", res.StatusCode)
	}
	rc.mu.Lock()
	rc.ok, rc.err = rc.now(), "" // the relay answered; what phones sent comes when there is some
	rc.mu.Unlock()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, errors.New("the connection to the relay dropped")
	}
	var jobs []relayJob
	if json.Unmarshal(b, &jobs) != nil {
		return nil, errors.New("that address isn't an S71 Relay")
	}
	return jobs, nil
}

func (rc *RelayClient) answer(ctx context.Context, id string, body []byte) {
	out := rc.handle(ctx, body)
	b, _ := json.Marshal(out)
	res, err := rc.do(ctx, "POST", "/v1/hub/reply/"+url.PathEscape(id), b)
	if err == nil {
		res.Body.Close()
	}
}

// handle opens a phone's message, does what it asks, and seals the answer.
func (rc *RelayClient) handle(ctx context.Context, body []byte) any {
	var env sealEnvelope
	if json.Unmarshal(body, &env) != nil || env.K == "" {
		return map[string]string{"error": "bad request"}
	}
	var key *UnlockKey
	for _, k := range rc.h.store.Get().UnlockKeys {
		if k.ID == env.K && k.Seal != "" {
			key = &k
		}
	}
	if key == nil {
		return map[string]string{"error": "the hub doesn't know this phone: set it up again"}
	}
	sk, _ := base64.StdEncoding.DecodeString(key.Seal)
	plain, err := sealOpen(sk, sealAAD("req", key.ID, ""), env)
	var req sealedRequest
	if err != nil || json.Unmarshal(plain, &req) != nil || len(req.N) < 16 {
		L.Warnf("relay", "a message through the relay didn't open (key %s)", key.ID)
		return map[string]string{"error": "the message didn't open: set the phone up again"}
	}
	now := rc.now()
	if d := now.Sub(time.UnixMilli(req.T)); d > 2*time.Minute || d < -2*time.Minute {
		return rc.seal(sk, key.ID, req.N, 400, map[string]string{"error": "the phone's clock is off by more than two minutes"})
	}
	rc.mu.Lock()
	_, dup := rc.seen[req.N]
	rc.seen[req.N] = now
	for n, t := range rc.seen {
		if now.Sub(t) > 5*time.Minute {
			delete(rc.seen, n)
		}
	}
	rc.mu.Unlock()
	if dup {
		return rc.seal(sk, key.ID, req.N, 409, map[string]string{"error": "seen before"})
	}
	code, out := rc.h.phoneCall(ctx, *key, req.P, req.B)
	return rc.seal(sk, key.ID, req.N, code, out)
}

func (rc *RelayClient) seal(key []byte, keyID, nonce string, code int, out any) any {
	b, _ := json.Marshal(map[string]any{"s": code, "b": out})
	env, err := sealBox(key, sealAAD("res", keyID, nonce), b)
	if err != nil {
		return map[string]string{"error": "can't seal"}
	}
	return env
}

// phoneCall answers what a phone asked through the relay; the same as the direct calls.
func (h *Hub) phoneCall(ctx context.Context, key UnlockKey, what string, body json.RawMessage) (int, any) {
	via := "the phone " + key.Device + " (through the relay)"
	switch what {
	case "challenge":
		return 200, h.panic.challenge()
	case "unlock":
		var in struct {
			Nonce, Sig, Code string
			Restore          bool
		}
		_ = json.Unmarshal(body, &in)
		r := &http.Request{RemoteAddr: "relay", Header: http.Header{}}
		code, err := h.panic.unlockWith(r, key.ID, in.Nonce, in.Sig, in.Code, in.Restore, via)
		if err != nil {
			return code, map[string]string{"error": err.Error()}
		}
		return 200, map[string]any{"ok": true}
	case "approvals":
		return 200, h.approvals.Pending()
	case "wait":
		return 200, h.approvals.Wait(ctx, 25*time.Second)
	case "answer":
		var in struct{ ID, Answer, Sig string }
		_ = json.Unmarshal(body, &in)
		res, err := h.approvals.Answer(in.ID, in.Answer, key.ID, in.Sig, via)
		if err != nil {
			return 409, map[string]string{"error": err.Error()}
		}
		return 200, map[string]any{"result": res}
	case "panic":
		if h.panic.Locked() {
			return 409, map[string]string{"error": "the server is already locked"}
		}
		go h.approvals.panic(via)
		return 200, map[string]any{"ok": true}
	}
	return 404, map[string]string{"error": "the hub doesn't know that"}
}
