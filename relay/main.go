// S71 Relay: lets your phone reach the S71 Hub when nothing else can (away from home, no VPN,
// or during a panic lock with nginx stopped). The hub keeps an outgoing connection to the relay
// and picks up what phones send it; the relay passes the answers back.
//
// Everything a phone sends is encrypted with a key only the phone and the hub have, so the relay
// sees sealed bytes: it can't read them, change them, or make up its own. The hub signs in to
// the relay with RELAY_TOKEN, so nobody else can pose as the hub.
//
//	RELAY_TOKEN   (required) the same long random text as the hub's RELAY_TOKEN
//	RELAY_DOMAIN  serve HTTPS on :443 with a Let's Encrypt certificate for this name
//	RELAY_ADDR    without RELAY_DOMAIN: where to listen for plain HTTP (default :8080), for use
//	              behind your own HTTPS proxy
//	RELAY_CERTS   where certificates are kept (default ./certs)
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme/autocert"
)

const (
	maxBody    = 64 << 10
	maxQueue   = 100
	hubGone    = 90 * time.Second // no poll for this long: the hub isn't connected
	waitHub    = 30 * time.Second // how long the hub's poll is held
	waitReply  = 55 * time.Second // how long a phone waits for the hub's answer
	sendsPerIP = 60               // a minute
)

type job struct {
	id    string
	body  json.RawMessage
	reply chan []byte
}

type Relay struct {
	token    string
	mu       sync.Mutex
	queue    []*job
	waiting  map[string]*job // sent to the hub, answer pending
	wake     chan struct{}
	lastPoll time.Time
	rate     map[string]*bucket
	now      func() time.Time
}

type bucket struct {
	n     int
	reset time.Time
}

func newRelay(token string) *Relay {
	return &Relay{token: token, waiting: map[string]*job{}, wake: make(chan struct{}), rate: map[string]*bucket{}, now: time.Now}
}

func (s *Relay) notify() {
	close(s.wake)
	s.wake = make(chan struct{})
}

func (s *Relay) connected() bool { return s.now().Sub(s.lastPoll) < hubGone }

func ipOf(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func (s *Relay) allow(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	b := s.rate[ip]
	if b == nil || now.After(b.reset) {
		if len(s.rate) > 10000 {
			s.rate = map[string]*bucket{}
		}
		b = &bucket{reset: now.Add(time.Minute)}
		s.rate[ip] = b
	}
	b.n++
	return b.n <= sendsPerIP
}

func jsonErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (s *Relay) hubAuth(r *http.Request) bool {
	t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1
}

func randID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// send: a phone's sealed message, answered with the hub's sealed reply.
func (s *Relay) send(w http.ResponseWriter, r *http.Request) {
	if !s.allow(ipOf(r)) {
		jsonErr(w, 429, "too many requests: wait a minute")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil || !json.Valid(body) {
		jsonErr(w, 400, "bad request")
		return
	}
	j := &job{id: randID(), body: body, reply: make(chan []byte, 1)}
	s.mu.Lock()
	if !s.connected() {
		s.mu.Unlock()
		jsonErr(w, 503, "the hub isn't connected to the relay")
		return
	}
	if len(s.queue)+len(s.waiting) >= maxQueue {
		s.mu.Unlock()
		jsonErr(w, 503, "the relay is busy: try again")
		return
	}
	s.queue = append(s.queue, j)
	s.notify()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waiting, j.id)
		for i, q := range s.queue {
			if q == j {
				s.queue = append(s.queue[:i], s.queue[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
	}()
	t := time.NewTimer(waitReply)
	defer t.Stop()
	select {
	case b := <-j.reply:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	case <-t.C:
		jsonErr(w, 504, "the hub didn't answer in time")
	case <-r.Context().Done():
	}
}

// next: the hub picks up what phones sent, waiting up to 30 seconds for something to arrive.
func (s *Relay) next(w http.ResponseWriter, r *http.Request) {
	if !s.hubAuth(r) {
		jsonErr(w, 401, "wrong relay token")
		return
	}
	// answer at once, so the hub knows it's connected while it waits
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	t := time.NewTimer(waitHub)
	defer t.Stop()
	for {
		s.mu.Lock()
		s.lastPoll = s.now()
		if len(s.queue) > 0 {
			out := []map[string]any{}
			for _, j := range s.queue {
				out = append(out, map[string]any{"id": j.id, "body": j.body})
				s.waiting[j.id] = j
			}
			s.queue = nil
			s.mu.Unlock()
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		wake := s.wake
		s.mu.Unlock()
		select {
		case <-wake:
		case <-t.C:
			_, _ = w.Write([]byte("[]"))
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Relay) reply(w http.ResponseWriter, r *http.Request) {
	if !s.hubAuth(r) {
		jsonErr(w, 401, "wrong relay token")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil || !json.Valid(body) {
		jsonErr(w, 400, "bad request")
		return
	}
	s.mu.Lock()
	j := s.waiting[r.PathValue("id")]
	delete(s.waiting, r.PathValue("id"))
	s.mu.Unlock()
	if j == nil {
		jsonErr(w, 404, "the phone stopped waiting")
		return
	}
	j.reply <- body
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (s *Relay) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/send", s.send)
	mux.HandleFunc("GET /v1/hub/next", s.next)
	mux.HandleFunc("POST /v1/hub/reply/{id}", s.reply)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		c := s.connected()
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true, "hub": c})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { jsonErr(w, 404, "not found") })
	return mux
}

func main() {
	token := strings.TrimSpace(os.Getenv("RELAY_TOKEN"))
	if len(token) < 24 {
		log.Fatal("set RELAY_TOKEN to a long random text (24 characters or more), the same as the hub's")
	}
	s := newRelay(token)
	srv := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	if d := strings.TrimSpace(os.Getenv("RELAY_DOMAIN")); d != "" {
		dir := os.Getenv("RELAY_CERTS")
		if dir == "" {
			dir = "certs"
		}
		m := &autocert.Manager{Prompt: autocert.AcceptTOS, HostPolicy: autocert.HostWhitelist(d), Cache: autocert.DirCache(dir)}
		srv.Addr = ":443"
		srv.TLSConfig = m.TLSConfig()
		go func() {
			log.Fatal(http.ListenAndServe(":80", m.HTTPHandler(nil)))
		}()
		log.Printf("S71 Relay on https://%s", d)
		log.Fatal(srv.ListenAndServeTLS("", ""))
	}
	srv.Addr = os.Getenv("RELAY_ADDR")
	if srv.Addr == "" {
		srv.Addr = ":8080"
	}
	log.Printf("S71 Relay on http://%s (put HTTPS in front of it)", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
