package main

// Unlocking through the hub's relay during a lock. The firewall cuts the hub's container off
// from the relay too, so the plugin takes its place there until the server is unlocked, with the
// relay address and token from the hub's own settings. The connection carries a mark that only
// root can set, and that mark is the only thing the firewall lets out for it: no address or port
// is opened. What phones send is sealed for them and the hub; the plugin has the same keys.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

const relaySocketMark = 0x53000000 // relayMark's value

type relayState struct {
	On        bool   `json:"on"` // the hub has a relay, and the plugin uses it
	Connected bool   `json:"connected,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (s *Service) setRelay(r relayState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Error != "" && r.Error != s.relay.Error {
		s.a.log("relay: %s", r.Error)
	}
	if r.Connected && !s.relay.Connected {
		s.a.log("connected to the relay, so phones can unlock through it")
	}
	s.relay = r
}

// markedDialer makes connections that the lock's firewall lets out, name lookups included.
func markedDialer() *net.Dialer {
	mark := func(_, _ string, c syscall.RawConn) error {
		var err error
		if e := c.Control(func(fd uintptr) {
			err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, relaySocketMark)
		}); e != nil {
			return e
		}
		return err
	}
	plain := &net.Dialer{Timeout: 10 * time.Second, Control: mark}
	return &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second, Control: mark,
		Resolver: &net.Resolver{PreferGo: true, Dial: plain.DialContext}}
}

func (s *Service) runRelay(ctx context.Context) {
	for ctx.Err() == nil {
		c, err := s.a.hubConf()
		want := s.a.settings().Relay && c.relayURL != "" && c.relayToken != "" && len(s.a.phones().Phones) > 0
		switch {
		case !want:
			s.setRelay(relayState{})
		case err != nil:
			s.setRelay(relayState{On: true, Error: err.Error()})
		case !s.a.load().Locked:
			s.setRelay(relayState{On: true})
		default:
			s.relayWhileLocked(ctx, c)
		}
		sleep(ctx, time.Second)
	}
}

// relayWhileLocked stays connected until the server is unlocked.
func (s *Service) relayWhileLocked(ctx context.Context, c hubConf) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer cancel()
		for ctx.Err() == nil && s.a.load().Locked {
			sleep(ctx, time.Second)
		}
		sleep(ctx, 3*time.Second) // the last answer gets out first
	}()
	d := s.dial
	// A relay on the home network or VPN: the hub still reaches it, so it stays the hub's.
	if u, err := url.Parse(c.relayURL); err == nil {
		ips, err := d.Resolver.LookupNetIP(ctx, "ip", u.Hostname())
		if err == nil && len(ips) > 0 && !slices.ContainsFunc(ips, func(ip netip.Addr) bool { return !s.home(ip) }) {
			s.setRelay(relayState{On: true})
			<-ctx.Done()
			return
		}
	}
	r := &relayClient{url: c.relayURL, token: c.relayToken, handle: s.relayMessage, state: func(ok bool, err error) {
		st := relayState{On: true, Connected: ok}
		if err != nil {
			st.Error = err.Error()
		}
		s.setRelay(st)
	}, hc: &http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 15 * time.Second, ForceAttemptHTTP2: true}}}
	r.ws = &http.Client{Transport: &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 15 * time.Second}}
	r.run(ctx)
}

// relayMessage opens a phone's message, does what it asks, and seals the answer.
func (s *Service) relayMessage(ctx context.Context, body []byte) any {
	var e envelope
	if json.Unmarshal(body, &e) != nil || e.K == "" {
		return map[string]string{"error": "bad request"}
	}
	ps := s.a.phones().Phones
	i := slices.IndexFunc(ps, func(p Phone) bool { return p.ID == e.K && p.Seal != "" })
	if i < 0 {
		return map[string]string{"error": "the server doesn't know this phone: set it up again"}
	}
	key, _ := base64.StdEncoding.DecodeString(ps[i].Seal)
	plain, err := sealOpen(key, sealAAD("req", e.K, ""), e)
	var req request
	if err != nil || json.Unmarshal(plain, &req) != nil || len(req.N) < 16 {
		return map[string]string{"error": "the message didn't open: set the phone up again"}
	}
	now := s.a.now()
	if d := now.Sub(time.UnixMilli(req.T)); d > 2*time.Minute || d < -2*time.Minute {
		return answer(key, e.K, req.N, 400, map[string]string{"error": "the phone's clock is off by more than two minutes"})
	}
	if !s.once.first(req.N, now) {
		return answer(key, e.K, req.N, 409, map[string]string{"error": "seen before"})
	}
	code, out := s.phoneCall(ctx, e.K, req)
	return answer(key, e.K, req.N, code, out)
}

// phoneCall answers as the hub would during a lock (phoneCall in hub/relay.go): the unlock, and
// nothing to approve.
func (s *Service) phoneCall(ctx context.Context, phone string, req request) (int, any) {
	switch req.P {
	case "challenge":
		return 200, s.challenge()
	case "unlock":
		var in phoneTry
		_ = json.Unmarshal(req.B, &in)
		in.Key = phone
		code, err := s.phoneUnlock("relay", in)
		if err != nil {
			return code, map[string]string{"error": err.Error()}
		}
		return 200, map[string]any{"ok": true}
	case "wait":
		sleep(ctx, 25*time.Second)
		return 200, []any{}
	case "approvals":
		return 200, []any{}
	case "panic":
		return 409, map[string]string{"error": "the server is already locked"}
	}
	return 409, map[string]string{"error": "the server is locked"}
}

// ---------- the connection, as in hub/relay.go ----------

type relayClient struct {
	url, token string
	hc, ws     *http.Client
	handle     func(ctx context.Context, body []byte) any
	state      func(ok bool, err error)
}

var errOtherKind = errors.New("the other kind of relay")

func (r *relayClient) run(ctx context.Context) {
	wait := 2 * time.Second
	socket := true // the Cloudflare Worker relay; the Go relay is asked for messages instead
	for turns := 0; ctx.Err() == nil; {
		var err error
		if socket {
			err = r.socket(ctx)
		} else {
			err = r.poll(ctx)
		}
		if errors.Is(err, errOtherKind) {
			socket = !socket
			if turns++; turns < 2 {
				continue
			}
			err = errors.New("nothing at the hub's relay address answers as an S71 Relay")
		}
		turns = 0
		if err == nil {
			wait = 2 * time.Second
			continue
		}
		if ctx.Err() != nil {
			break
		}
		r.state(false, err)
		sleep(ctx, wait)
		wait = min(wait*2, 30*time.Second)
	}
}

func relayStatus(code int) error {
	switch code {
	case 200, 101:
		return nil
	case 401:
		return errors.New("the relay turned down the hub's RELAY_TOKEN")
	case 404, 405:
		return errOtherKind
	}
	return fmt.Errorf("the relay answered HTTP %d", code)
}

func (r *relayClient) socket(ctx context.Context) error {
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	c, res, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(r.url, "http")+"/v1/hub/ws",
		&websocket.DialOptions{HTTPClient: r.ws, HTTPHeader: http.Header{"Authorization": {"Bearer " + r.token}}})
	cancel()
	if err != nil {
		if res != nil {
			if err := relayStatus(res.StatusCode); err != nil {
				return err
			}
		}
		return errors.New("can't reach the relay")
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	r.state(true, nil)
	cctx, stop := context.WithCancel(ctx)
	defer stop()
	pong := make(chan struct{}, 1)
	go func() { // keep-alive: a missing pong means the connection is gone
		defer stop()
		for cctx.Err() == nil {
			sleep(cctx, 30*time.Second)
			if c.Write(cctx, websocket.MessageText, []byte("ping")) != nil {
				return
			}
			select {
			case <-pong:
			case <-time.After(20 * time.Second):
				return
			case <-cctx.Done():
			}
		}
	}()
	for {
		_, b, err := c.Read(cctx)
		if err != nil {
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
			Type, ID string
			Body     json.RawMessage
		}
		if json.Unmarshal(b, &m) != nil || m.Type != "job" {
			continue
		}
		go func() {
			out, _ := json.Marshal(map[string]any{"type": "reply", "id": m.ID, "body": r.handle(cctx, m.Body)})
			_ = c.Write(cctx, websocket.MessageText, out)
		}()
	}
}

func (r *relayClient) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, r.url+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("Content-Type", "application/json")
	return r.hc.Do(req)
}

func (r *relayClient) poll(ctx context.Context) error {
	res, err := r.do(ctx, "GET", "/v1/hub/next", nil)
	if err != nil {
		return errors.New("can't reach the relay")
	}
	defer res.Body.Close()
	if err := relayStatus(res.StatusCode); err != nil {
		return err
	}
	r.state(true, nil)
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return errors.New("the connection to the relay dropped")
	}
	var jobs []struct {
		ID   string
		Body json.RawMessage
	}
	if json.Unmarshal(b, &jobs) != nil {
		return errors.New("the hub's relay address isn't an S71 Relay")
	}
	for _, j := range jobs {
		go func() {
			out, _ := json.Marshal(r.handle(ctx, j.Body))
			if res, err := r.do(ctx, "POST", "/v1/hub/reply/"+url.PathEscape(j.ID), out); err == nil {
				res.Body.Close()
			}
		}()
	}
	return nil
}
