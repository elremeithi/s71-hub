package main

// The S71 Panic plugin (panic-plugin/): the panic button's other half, on Unraid itself. During a
// lock it cuts the internet off with the server's own firewall, for every container too, and it
// can unlock with Docker down. The hub asks it to lock and to unlock, and tells it which phones
// may unlock. Without PANIC_PLUGIN_KEY none of this runs, and a lock works as it always did.
//
// The two talk in sealed messages (AES-256-GCM, as with phones over the relay), so the key never
// travels and nobody on the network can read, change or repeat one.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type PanicPlugin struct {
	h    *Hub
	url  string
	text string // the key as it's shown in Unraid
	key  []byte
	hc   *http.Client
	kick chan struct{}

	mu   sync.Mutex
	last pluginStatus
	at   time.Time // the last answer
	err  error     // why the last call failed
}

// pluginStatus is what the plugin answers (Status in panic-plugin/main.go).
type pluginStatus struct {
	Version string `json:"version"`
	Lock    struct {
		Locked   bool     `json:"locked"`
		Problems []string `json:"problems"`
	} `json:"lock"`
	Phones   int    `json:"phones"`
	PhoneWhy string `json:"phoneWhy"`
	Relay    struct {
		On bool `json:"on"`
	} `json:"relay"`
	Uncovered []string `json:"uncovered"`
}

// newPanicPlugin returns nil when the plugin isn't set up. Every method can be called on nil.
func newPanicPlugin(h *Hub) *PanicPlugin {
	text := strings.TrimSpace(env("PANIC_PLUGIN_KEY", ""))
	if text == "" {
		return nil
	}
	addr := strings.TrimRight(strings.TrimSpace(env("PANIC_PLUGIN_URL", "")), "/")
	if addr == "" { // the plugin runs where Unraid does
		if u, err := url.Parse(env("UNRAID_URL", "")); err == nil && u.Hostname() != "" {
			host := u.Hostname()
			if strings.Contains(host, ":") {
				host = "[" + host + "]"
			}
			addr = "http://" + host + ":5371"
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil // it's on this server
	return &PanicPlugin{h: h, url: addr, text: text, key: pluginSealKey(text), kick: make(chan struct{}, 1),
		hc: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// pluginSealKey turns the text from Unraid into a key (hubSealKey in panic-plugin/seal.go).
func pluginSealKey(text string) []byte {
	k := sha256.Sum256([]byte("s71-panic hub\n" + text))
	return k[:]
}

// call asks the plugin for one thing and keeps its answer for the Server page.
func (p *PanicPlugin) call(ctx context.Context, what string, body any) (st pluginStatus, err error) {
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if (err == nil) != (p.err == nil) || p.at.IsZero() && p.err == nil {
			if err != nil {
				L.Warnf("panic", "the S71 Panic plugin: %v", err)
			} else {
				L.Infof("panic", "connected to the S71 Panic plugin %s on the server", st.Version)
			}
		}
		if p.err = err; err == nil {
			p.last, p.at = st, time.Now()
		}
	}()
	if p.url == "" {
		return st, errors.New("no address for it: set UNRAID_URL or PANIC_PLUGIN_URL in the container settings")
	}
	b, _ := json.Marshal(body)
	nonce := randHex(16)
	inner, _ := json.Marshal(map[string]any{"p": what, "b": json.RawMessage(b), "t": time.Now().UnixMilli(), "n": nonce})
	e, err := sealBox(p.key, sealAAD("req", "hub", ""), inner)
	if err != nil {
		return st, err
	}
	e.K = "hub"
	msg, _ := json.Marshal(e)
	req, err := http.NewRequestWithContext(ctx, "POST", p.url+"/v1/hub", bytes.NewReader(msg))
	if err != nil {
		return st, errors.New("PANIC_PLUGIN_URL isn't an address, such as http://192.168.1.10:5371")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := p.hc.Do(req)
	if err != nil {
		return st, fmt.Errorf("no answer from %s: is it installed, and running?", p.url)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var ans struct {
		sealEnvelope
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &ans) != nil || ans.C == "" { // not sealed: it couldn't read the question
		if ans.Error == "" {
			ans.Error = fmt.Sprintf("%s answered HTTP %d, and isn't the plugin", p.url, res.StatusCode)
		}
		return st, errors.New(ans.Error)
	}
	plain, err := sealOpen(p.key, sealAAD("res", "hub", nonce), ans.sealEnvelope)
	if err != nil {
		return st, errors.New("its answer isn't sealed with the right key")
	}
	var out struct {
		S int
		B json.RawMessage
	}
	if json.Unmarshal(plain, &out) != nil {
		return st, errors.New("its answer isn't readable")
	}
	if out.S != 200 {
		var m struct{ Error string }
		_ = json.Unmarshal(out.B, &m)
		if m.Error == "" {
			m.Error = fmt.Sprintf("it answered %d", out.S)
		}
		return st, errors.New(m.Error)
	}
	if err := json.Unmarshal(out.B, &st); err != nil {
		return st, errors.New("its answer isn't readable")
	}
	return st, nil
}

// proof tells the plugin which code the hub checks, without sending it: the plugin finds the same
// secret in the hub's template on the flash drive, and checks a phone's code the way the hub does.
func (p *PanicPlugin) proof() string {
	kind, secret := "password", p.h.cfg.Password
	if p.h.auth.secondStep() != nil {
		kind, secret = "totp", p.h.cfg.TOTPSecret
	}
	m := hmac.New(sha256.New, []byte(p.text))
	m.Write([]byte("s71-panic code\n" + kind + "\n" + strings.TrimSpace(secret)))
	return hex.EncodeToString(m.Sum(nil))
}

// hello tells the plugin which phones may unlock. During a lock it keeps the list it had.
func (p *PanicPlugin) hello(ctx context.Context) error {
	type phone struct {
		ID     string `json:"id"`
		Device string `json:"device"`
		Pub    string `json:"pub"`
		Seal   string `json:"seal"`
	}
	phones := []phone{}
	for _, k := range p.h.store.Get().UnlockKeys {
		phones = append(phones, phone{k.ID, k.Device, k.Pub, k.Seal})
	}
	_, err := p.call(ctx, "hello", map[string]any{"phones": phones, "proof": p.proof()})
	return err
}

// keepInTouch says hello at start, when a phone is added or removed, and every few minutes.
func (p *PanicPlugin) keepInTouch(ctx context.Context) {
	if p == nil {
		return
	}
	for {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		wait := 5 * time.Minute
		if p.hello(c) != nil {
			wait = 30 * time.Second
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-p.kick:
		case <-time.After(wait):
		}
	}
}

// Changed sends the phones again soon.
func (p *PanicPlugin) Changed() {
	if p == nil {
		return
	}
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

// view is for the panic dialog and the Server page; nil when the plugin isn't set up.
func (p *PanicPlugin) view() map[string]any {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]any{"ok": p.err == nil && !p.at.IsZero(), "version": p.last.Version, "phones": p.last.Phones, "phoneWhy": p.last.PhoneWhy,
		"relay": p.last.Relay.On, "locked": p.last.Lock.Locked, "problems": p.last.Lock.Problems}
	if p.err != nil {
		out["error"] = p.err.Error()
	}
	if !p.at.IsZero() {
		out["seen"] = p.at.UnixMilli()
	}
	return out
}

// lock is one of the panic button's steps. What it says goes in the report.
func (p *PanicPlugin) lock(ctx context.Context, st *PanicState) (info string, err error) {
	c, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	ans, err := p.call(c, "lock", map[string]any{"until": st.Until, "by": st.By})
	if err != nil {
		return "", err
	}
	if len(ans.Lock.Problems) > 0 {
		return "", errors.New(strings.Join(ans.Lock.Problems, "; "))
	}
	info = "your home network stays open"
	if len(ans.Uncovered) > 0 && !st.Opts.Containers { // stopped anyway otherwise
		info += "; not covered, because they have their own address on your network: " + strings.Join(ans.Uncovered, ", ")
	}
	return info, nil
}

func (p *PanicPlugin) unlock(ctx context.Context, how string) error {
	if p == nil {
		return errors.New("the hub no longer has its key (PANIC_PLUGIN_KEY). Unlock in Unraid: Settings, S71 Panic")
	}
	c, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	st, err := p.call(c, "unlock", map[string]any{"how": how})
	if err != nil {
		return fmt.Errorf("%w. Unlock in Unraid: Settings, S71 Panic", err)
	}
	if len(st.Lock.Problems) > 0 {
		return errors.New(strings.Join(st.Lock.Problems, "; "))
	}
	return nil
}
