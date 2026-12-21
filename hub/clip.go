package main

// Clipboard sync: the hub passes copied text between your devices (the S71 Hub app for Windows,
// the Shelf phone app and the hub's Clipboard page) the moment it is copied, and spots one-time
// codes (OTPs) so the other devices can show them with a Copy button.
//
// Privacy: clipboard items live only in the hub's memory, never on disk and never in backups.
// They are dropped after the time set on the Clipboard page (one-time codes after 10 minutes),
// and when the hub restarts. The rules (code keywords, never-sync patterns) are kept in the
// hub's settings so every device applies the same ones.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	clipMaxBytes  = 64 << 10 // longer text is not synced
	clipMaxItems  = 50
	clipOTPKeep   = 10 * time.Minute
	clipDupWindow = 15 * time.Second
)

type ClipState struct {
	Off      bool     `json:"off"`
	Keep     int      `json:"keep"`     // minutes an item is kept (10, 60, 1440)
	OTPOff   bool     `json:"otpOff"`   // don't look for one-time codes
	Keywords []string `json:"keywords"` // extra words that mark a one-time code message
	Block    []string `json:"block"`    // text matching any of these is never synced: plain words, or /regex/
}

func normalizeClip(in ClipState) ClipState {
	out := in
	if !slices.Contains([]int{10, 60, 1440}, out.Keep) {
		out.Keep = 60
	}
	out.Keywords = cleanList(in.Keywords, 40, 60)
	out.Block = cleanList(in.Block, 40, 200)
	return out
}

func cleanList(in []string, n, size int) []string {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || len(s) > size || slices.Contains(out, s) {
			continue
		}
		out = append(out, s)
		if len(out) == n {
			break
		}
	}
	return out
}

type ClipItem struct {
	ID      string    `json:"id"`
	Text    string    `json:"text"`
	Kind    string    `json:"kind"`           // text | otp | link
	Code    string    `json:"code,omitempty"` // the one-time code, for kind otp
	From    string    `json:"from"`           // device name
	FromID  string    `json:"fromId"`         // session id of the device that sent it
	Source  string    `json:"source"`         // copy | share | notification | typed
	At      time.Time `json:"at"`
	Expires time.Time `json:"expires"`
}

type clipClient struct {
	sess   string
	device string
	app    bool
	since  time.Time
	ch     chan clipEvent
	kick   chan struct{} // closed when the device is signed out
}

type clipEvent struct {
	name string
	data any
}

type Clipboard struct {
	h       *Hub
	mu      sync.Mutex
	items   []ClipItem // newest last
	clients map[*clipClient]bool
	now     func() time.Time
}

func newClipboard(h *Hub) *Clipboard {
	return &Clipboard{h: h, clients: map[*clipClient]bool{}, now: time.Now}
}

func (c *Clipboard) rules() ClipState { return normalizeClip(c.h.store.Get().Clip) }

// ---------- one-time codes ----------

// Words that mark a message carrying a one-time code, in English and Arabic. Each device uses the
// same list, plus any the user adds on the Clipboard page.
var otpKeywords = []string{"code", "otp", "one-time", "one time", "passcode", "verification", "verify",
	"security", "authentication", "pin", "login", "log in", "sign in", "sign-in", "2fa", "token",
	"رمز", "كود", "التحقق", "تحقق", "كلمة المرور"}

var (
	otpCand  = regexp.MustCompile(`(?:^|[^\p{L}\p{N}+/.:,_-])((?:[A-Z]{1,3}-)?\d{4,8}|\d{3}[ -]\d{3})(?:$|[^\p{L}\p{N}%/:_-])`)
	otpMoney = regexp.MustCompile(`(?i)(aed|usd|eur|sar|\$|€|£|درهم|ريال)\s*$`)
)

// detectOTP returns the one-time code in text, or "". A message counts when it has a code
// keyword and a 4-8 digit number (or 123-456, or G-123456) that isn't an amount, a year among
// other numbers, a phone number or part of a longer number.
func detectOTP(text string, extra []string) string {
	if len(text) > 1000 {
		return ""
	}
	low := strings.ToLower(text)
	kw := false
	for _, k := range append(append([]string{}, otpKeywords...), extra...) {
		if k != "" && strings.Contains(low, strings.ToLower(k)) {
			kw = true
			break
		}
	}
	if !kw {
		return ""
	}
	type cand struct {
		code string
		pos  int
	}
	var cs []cand
	for _, m := range otpCand.FindAllStringSubmatchIndex(text, -1) {
		raw := text[m[2]:m[3]]
		if otpMoney.MatchString(text[:m[2]]) {
			continue
		}
		code := strings.NewReplacer(" ", "", "-", "").Replace(raw)
		if i := strings.LastIndex(raw, "-"); i > 0 && raw[0] >= 'A' && raw[0] <= 'Z' {
			code = raw[i+1:] // G-123456: the code is the digits
		}
		cs = append(cs, cand{code, m[2]})
	}
	if len(cs) == 0 {
		return ""
	}
	// Prefer 6 digits, then the one closest to the keyword's side, i.e. the first found.
	for _, c := range cs {
		if len(c.code) == 6 {
			return c.code
		}
	}
	for _, c := range cs {
		if len(cs) > 1 && len(c.code) == 4 && (strings.HasPrefix(c.code, "19") || strings.HasPrefix(c.code, "20")) {
			continue // probably a year
		}
		return c.code
	}
	return cs[0].code
}

// blocked reports whether text matches a never-sync rule.
func blocked(text string, rules []string) bool {
	low := strings.ToLower(text)
	for _, r := range rules {
		if len(r) > 2 && strings.HasPrefix(r, "/") && strings.HasSuffix(r, "/") {
			if re, err := regexp.Compile(r[1 : len(r)-1]); err == nil && re.MatchString(text) {
				return true
			}
			continue
		}
		if strings.Contains(low, strings.ToLower(r)) {
			return true
		}
	}
	return false
}

var linkRe = regexp.MustCompile(`^https?://\S+$`)

// ---------- items ----------

func (c *Clipboard) expireLocked() {
	now := c.now()
	c.items = slices.DeleteFunc(c.items, func(it ClipItem) bool { return now.After(it.Expires) })
}

func (c *Clipboard) Items() []ClipItem {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expireLocked()
	out := slices.Clone(c.items)
	slices.Reverse(out) // newest first
	return out
}

var errClipOff = errors.New("clipboard sync is turned off on the hub")

// Add takes text from a device, applies the rules and sends it to the other devices.
// It returns the item, or a reason it was skipped.
func (c *Clipboard) Add(s *Session, text, source, kind string) (*ClipItem, string, error) {
	rules := c.rules()
	if rules.Off {
		return nil, "", errClipOff
	}
	if !utf8.ValidString(text) {
		return nil, "", errors.New("not text")
	}
	if strings.TrimSpace(text) == "" {
		return nil, "empty", nil
	}
	if len(text) > clipMaxBytes {
		return nil, "too long (over 64 KB)", nil
	}
	if blocked(text, rules.Block) {
		return nil, "matches a never-sync rule", nil
	}
	if !slices.Contains([]string{"copy", "share", "notification", "typed"}, source) {
		source = "copy"
	}
	now := c.now()
	it := ClipItem{ID: randHex(8), Text: text, Kind: "text", From: s.Device, FromID: s.ID, Source: source, At: now,
		Expires: now.Add(time.Duration(rules.Keep) * time.Minute)}
	if !rules.OTPOff {
		if code := detectOTP(text, rules.Keywords); code != "" {
			it.Kind, it.Code = "otp", code
		} else if kind == "otp" && source == "notification" {
			return nil, "no code found", nil
		}
	}
	if it.Kind == "otp" && it.Expires.After(now.Add(clipOTPKeep)) {
		it.Expires = now.Add(clipOTPKeep)
	}
	if it.Kind == "text" && linkRe.MatchString(strings.TrimSpace(text)) {
		it.Kind = "link"
	}
	if source == "notification" && it.Kind != "otp" {
		return nil, "only codes are sent from notifications", nil
	}
	c.mu.Lock()
	c.expireLocked()
	// The same text again within a few seconds (e.g. a device putting a received item on its own
	// clipboard and seeing it as a new copy) is not sent round again.
	for i := len(c.items) - 1; i >= 0; i-- {
		if p := c.items[i]; p.Text == text && now.Sub(p.At) < clipDupWindow {
			c.mu.Unlock()
			return &p, "already sent", nil
		}
	}
	c.items = append(c.items, it)
	if len(c.items) > clipMaxItems {
		c.items = c.items[len(c.items)-clipMaxItems:]
	}
	c.mu.Unlock()
	c.broadcast(clipEvent{"clip", it}, s.ID)
	return &it, "", nil
}

func (c *Clipboard) Delete(id string) bool {
	c.mu.Lock()
	n := len(c.items)
	c.items = slices.DeleteFunc(c.items, func(it ClipItem) bool { return id == "" || it.ID == id })
	ok := len(c.items) != n
	c.mu.Unlock()
	if ok {
		c.broadcast(clipEvent{"delete", map[string]string{"id": id}}, "")
	}
	return ok
}

// ---------- live stream ----------

func (c *Clipboard) broadcast(ev clipEvent, except string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for cl := range c.clients {
		if except != "" && cl.sess == except {
			continue
		}
		select {
		case cl.ch <- ev:
		default: // a stalled device misses it; it reloads the list when it reconnects
		}
	}
}

// Kick ends the live connections of a session that was signed out.
func (c *Clipboard) Kick(sessionID string) {
	c.mu.Lock()
	for cl := range c.clients {
		if cl.sess == sessionID {
			delete(c.clients, cl)
			close(cl.kick)
		}
	}
	c.mu.Unlock()
	c.broadcast(clipEvent{"devices", c.Devices()}, "")
}

type clipDevice struct {
	ID     string    `json:"id"`
	Device string    `json:"device"`
	App    bool      `json:"app"`
	Since  time.Time `json:"since"`
}

func (c *Clipboard) Devices() []clipDevice {
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[string]bool{}
	out := []clipDevice{}
	for cl := range c.clients {
		if seen[cl.sess] {
			continue
		}
		seen[cl.sess] = true
		out = append(out, clipDevice{cl.sess, cl.device, cl.app, cl.since})
	}
	slices.SortFunc(out, func(a, b clipDevice) int { return a.Since.Compare(b.Since) })
	return out
}

func (c *Clipboard) stream(w http.ResponseWriter, r *http.Request, s *Session) {
	fl, ok := w.(http.Flusher)
	if !ok {
		jsonErr(w, 500, errors.New("streaming not supported"))
		return
	}
	if c.rules().Off {
		jsonErr(w, 403, errClipOff)
		return
	}
	cl := &clipClient{sess: s.ID, device: s.Device, app: s.App, since: time.Now(), ch: make(chan clipEvent, 32), kick: make(chan struct{})}
	c.mu.Lock()
	c.clients[cl] = true
	c.mu.Unlock()
	c.broadcast(clipEvent{"devices", c.Devices()}, "")
	defer func() {
		c.mu.Lock()
		delete(c.clients, cl)
		c.mu.Unlock()
		c.broadcast(clipEvent{"devices", c.Devices()}, "")
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no") // nginx: pass events on at once
	send := func(ev clipEvent) bool {
		b, _ := json.Marshal(ev.data)
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.name, b); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	if !send(clipEvent{"hello", c.snapshot(s)}) {
		return
	}
	ping := time.NewTicker(25 * time.Second) // keeps proxies (and Cloudflare's 100 s limit) from closing it
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-cl.kick:
			return // signed out: it gets "not signed in" when it reconnects
		case ev := <-cl.ch:
			if !send(ev) {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

func (c *Clipboard) snapshot(s *Session) map[string]any {
	rules := c.rules()
	return map[string]any{"items": c.Items(), "rules": rules, "otpKeywords": otpKeywords, "devices": c.Devices(),
		"you": s.ID, "maxBytes": clipMaxBytes}
}

// ---------- routes ----------

// desktopDir holds the S71 Hub app for Windows, built into the container image.
func desktopDir() string { return env("HUB_DESKTOP_DIR", "/opt/s71/desktop") }

func (h *Hub) clipRoutes(mux *http.ServeMux) {
	c := h.clip
	mux.HandleFunc("GET /api/clip", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		out := c.snapshot(s)
		_, err := os.Stat(filepath.Join(desktopDir(), "S71Hub.exe"))
		out["windowsApp"] = err == nil
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /api/clip/stream", h.api(c.stream))
	mux.HandleFunc("POST /api/clip", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Text, Source, Kind string }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, clipMaxBytes*2)).Decode(&in); err != nil {
			jsonErr(w, 400, errors.New("bad request or text too long"))
			return
		}
		it, skipped, err := c.Add(s, in.Text, in.Source, in.Kind)
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		writeJSON(w, 200, map[string]any{"item": it, "skipped": skipped})
	}))
	mux.HandleFunc("DELETE /api/clip/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, map[string]bool{"ok": c.Delete(r.PathValue("id"))})
	}))
	mux.HandleFunc("DELETE /api/clip", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		c.Delete("")
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("PUT /api/clip/settings", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in ClipState
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		for _, b := range in.Block {
			if b = strings.TrimSpace(b); len(b) > 2 && strings.HasPrefix(b, "/") && strings.HasSuffix(b, "/") {
				if _, err := regexp.Compile(b[1 : len(b)-1]); err != nil {
					jsonErr(w, 400, fmt.Errorf("the pattern %s is not valid: %v", b, err))
					return
				}
			}
		}
		st := normalizeClip(in)
		if err := h.store.Update(func(x *State) error { x.Clip = st; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		if st.Off {
			c.Delete("")
		}
		log.Printf("clipboard settings changed by %s", s.Device)
		c.broadcast(clipEvent{"rules", st}, "")
		writeJSON(w, 200, c.snapshot(s))
	}))
	mux.HandleFunc("GET /api/clip/download/windows", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		p := filepath.Join(desktopDir(), "S71Hub.exe")
		if _, err := os.Stat(p); err != nil {
			jsonErr(w, 404, errors.New("the Windows app is not in this hub image"))
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="S71Hub.exe"`)
		http.ServeFile(w, r, p)
	}))
}
