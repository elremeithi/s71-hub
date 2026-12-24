package main

// Sealed messages, the same as between the hub and phones (hub/relay.go): AES-256-GCM with a key
// both sides have, a time and a one-time number inside, and each answer bound to its question.
// The hub talks to the plugin with them, and phones do through the relay.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

type envelope struct {
	K  string `json:"k,omitempty"` // whose key: "hub", or a phone's id
	IV string `json:"iv"`
	C  string `json:"c"`
}

type request struct {
	P string          `json:"p"` // what is asked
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

func sealBox(key, aad, plain []byte) (envelope, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return envelope{}, err
	}
	g, _ := cipher.NewGCM(blk)
	iv := make([]byte, g.NonceSize())
	_, _ = rand.Read(iv)
	return envelope{IV: base64.StdEncoding.EncodeToString(iv), C: base64.StdEncoding.EncodeToString(g.Seal(nil, iv, plain, aad))}, nil
}

func sealOpen(key, aad []byte, e envelope) ([]byte, error) {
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

// hubSealKey turns the text you paste in the hub's settings into a key.
func hubSealKey(text string) []byte {
	k := sha256.Sum256([]byte("s71-panic hub\n" + text))
	return k[:]
}

// answer seals a status and a body for the one who asked.
func answer(key []byte, keyID, nonce string, code int, out any) any {
	b, _ := json.Marshal(map[string]any{"s": code, "b": out})
	e, err := sealBox(key, sealAAD("res", keyID, nonce), b)
	if err != nil {
		return map[string]string{"error": "can't seal"}
	}
	return e
}

// onceOnly turns away a message that was seen before.
type onceOnly struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func (o *onceOnly) first(n string, now time.Time) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.seen == nil {
		o.seen = map[string]time.Time{}
	}
	for k, t := range o.seen {
		if now.Sub(t) > 5*time.Minute {
			delete(o.seen, k)
		}
	}
	if _, dup := o.seen[n]; dup {
		return false
	}
	o.seen[n] = now
	return true
}
