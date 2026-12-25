package main

// Phone prompts: "That was me / Block / Panic" on the phones set up to unlock the server.
//
// A prompt goes out for a new sign-in (web page or app), for a ransomware alert, and, when turned
// on, for a new computer on the file shares (smbwatch.go). During your
// away hours a new sign-in is held: it gets in only once you approve it on the phone with your
// fingerprint, face or PIN. Away hours are hours you set, plus, once the hub has seen enough of
// your own use, the hours of the day you're usually not on it (a simple count over the last four
// weeks, kept on the hub; no AI and nothing sent anywhere).
//
// Prompts reach the phone over its live clipboard connection, or through the relay when the
// phone can't reach the hub directly. Unanswered ones do what you chose: nothing, sign that
// device out, or press the panic button.

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type AwayRange struct {
	From int `json:"from"` // local hour, 0-23
	To   int `json:"to"`   // local hour it ends (not included); before From wraps past midnight
}

type ApprovalSettings struct {
	Set       bool        `json:"set"`       // false: never saved, use the defaults
	SignIns   string      `json:"signIns"`   // always | away | off
	Hold      bool        `json:"hold"`      // hold new sign-ins during away hours
	Alerts    bool        `json:"alerts"`    // prompt for ransomware alerts
	Timeout   int         `json:"timeout"`   // minutes to wait for an answer
	OnTimeout string      `json:"onTimeout"` // nothing | block | panic
	Learn     bool        `json:"learn"`     // learn away hours from your use
	Away      []AwayRange `json:"away"`
}

func (s ApprovalSettings) norm() ApprovalSettings {
	if !s.Set {
		return ApprovalSettings{Set: true, SignIns: "always", Hold: true, Alerts: true, Timeout: 10, OnTimeout: "nothing", Learn: true, Away: []AwayRange{}}
	}
	if !slices.Contains([]string{"always", "away", "off"}, s.SignIns) {
		s.SignIns = "always"
	}
	if !slices.Contains([]string{"nothing", "block", "panic"}, s.OnTimeout) {
		s.OnTimeout = "nothing"
	}
	s.Timeout = max(1, min(s.Timeout, 120))
	away := []AwayRange{} // never null in JSON: the Server page lists them
	for _, r := range s.Away {
		if r.From >= 0 && r.From < 24 && r.To >= 0 && r.To < 24 && r.From != r.To && len(away) < 6 {
			away = append(away, r)
		}
	}
	s.Away = away
	return s
}

type ApprovalState struct {
	Settings ApprovalSettings  `json:"settings"`
	Days     map[string]uint32 `json:"days,omitempty"` // local date -> the hours you used the hub (bits 0-23)
	Recent   []Approval        `json:"recent,omitempty"`
}

type Approval struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // signin | alert | login (a request to sign in, from login.go) | share (smbwatch.go)
	Title   string `json:"title"`
	Text    string `json:"text"`
	Device  string `json:"device,omitempty"`
	IP      string `json:"ip,omitempty"`
	At      int64  `json:"at"`
	Expires int64  `json:"expires"`
	Held    bool   `json:"held,omitempty"` // waiting to get in: "That was me" needs the phone's key
	Away    bool   `json:"away,omitempty"`
	Session string `json:"session,omitempty"`
	Answer  string `json:"answer,omitempty"` // me | block | panic | timeout
	By      string `json:"by,omitempty"`
	Done    int64  `json:"done,omitempty"`
	Result  string `json:"result,omitempty"`

	Login string `json:"login,omitempty"` // the sign-in request (kind login)

	ticket string // the waiting browser's, to collect its sign-in
	app    bool
	ttl    time.Duration // how long it waits, when not the settings' timeout

	dev, why string // kind share: the computer and the reason, in smbwatch.go
}

func (a *Approval) answers() []string {
	if a.Kind == "alert" {
		return []string{"me", "panic"}
	}
	return []string{"me", "block", "panic"}
}

type Approvals struct {
	h       *Hub
	mu      sync.Mutex
	pending map[string]*Approval
	done    map[string]*Approval // held sign-ins, kept a while for the waiting browser
	grants  map[string]time.Time // address -> until: an approved app sign-in may come back
	changed chan struct{}
	after   func(time.Duration, func()) *time.Timer
	now     func() time.Time
}

func newApprovals(h *Hub) *Approvals {
	return &Approvals{h: h, pending: map[string]*Approval{}, done: map[string]*Approval{}, grants: map[string]time.Time{},
		changed: make(chan struct{}), after: time.AfterFunc, now: time.Now}
}

func (a *Approvals) settings() ApprovalSettings { return a.h.store.Get().Approvals.Settings.norm() }

func (a *Approvals) phones() int { return len(a.h.store.Get().UnlockKeys) }

func (a *Approvals) signal() {
	close(a.changed)
	a.changed = make(chan struct{})
}

// ---------- away hours ----------

const dayFmt = "2006-01-02"

// MarkActive notes that you used the hub in this hour (the web page, or copying on a device).
func (a *Approvals) MarkActive(t time.Time) {
	if a == nil {
		return
	}
	t = t.In(time.Local)
	day, bit := t.Format(dayFmt), uint32(1)<<t.Hour()
	if a.h.store.Get().Approvals.Days[day]&bit != 0 {
		return
	}
	_ = a.h.store.Update(func(s *State) error {
		if s.Approvals.Days == nil {
			s.Approvals.Days = map[string]uint32{}
		}
		s.Approvals.Days[day] |= bit
		cut := t.AddDate(0, 0, -35).Format(dayFmt)
		for d := range s.Approvals.Days {
			if d < cut {
				delete(s.Approvals.Days, d)
			}
		}
		return nil
	})
}

// Usual: the hours of the day you used the hub on at least 3 of the last 28 days (an hour either
// side counts too, so 9:55 and 10:05 are the same habit). Learned: enough days to go by.
func (a *Approvals) Usual(now time.Time) (usual [24]bool, learned bool) {
	days := a.h.store.Get().Approvals.Days
	now = now.In(time.Local)
	var count [24]int
	active := 0
	for i := 0; i < 28; i++ {
		m := days[now.AddDate(0, 0, -i).Format(dayFmt)]
		if m == 0 {
			continue
		}
		active++
		for h := 0; h < 24; h++ {
			near := m&(1<<h) | m&(1<<((h+23)%24)) | m&(1<<((h+1)%24))
			if near != 0 {
				count[h]++
			}
		}
	}
	for h := range usual {
		usual[h] = count[h] >= 3
	}
	return usual, active >= 10
}

func inRange(r AwayRange, h int) bool {
	if r.From < r.To {
		return h >= r.From && h < r.To
	}
	return h >= r.From || h < r.To
}

// Away tells whether now is one of your away hours, and why.
func (a *Approvals) Away(now time.Time) (bool, string) {
	st := a.settings()
	h := now.In(time.Local).Hour()
	for _, r := range st.Away {
		if inRange(r, h) {
			return true, fmt.Sprintf("your away hours (%02d:00 to %02d:00)", r.From, r.To)
		}
	}
	if st.Learn {
		if usual, learned := a.Usual(now); learned && !usual[h] {
			return true, "an hour you're usually not on the hub"
		}
	}
	return false, ""
}

// ---------- sign-ins ----------

// SignIn is asked after the password and code were right, before the session is made. held is
// set when the sign-in must wait for the phone; ask when a prompt should follow it.
func (a *Approvals) SignIn(r *http.Request, device string, app bool) (held *Approval, ask, away bool) {
	if a == nil { // a person's: the phone's prompts are the owner's
		return nil, false, false
	}
	st := a.settings()
	if st.SignIns == "off" || a.phones() == 0 {
		return nil, false, false
	}
	ip := clientIP(r)
	now := a.now()
	a.mu.Lock()
	if until, ok := a.grants[ip]; ok && now.Before(until) {
		delete(a.grants, ip)
		a.mu.Unlock()
		return nil, false, false // approved on the phone a moment ago
	}
	a.mu.Unlock()
	away, why := a.Away(now)
	if st.Hold && away {
		ap := &Approval{Kind: "signin", Held: true, Away: true, Device: device, IP: ip, app: app, ticket: randHex(16),
			Title: "Someone is signing in to the hub", Text: device + " from " + ip + ", during " + why + ". It gets in only if you approve."}
		a.add(ap)
		go func() {
			_ = a.h.guard.sendFn("A sign-in to RaidPilot is waiting for you", device+" from "+ip+" is trying to sign in during "+why+". Approve or block it on your phone.")
		}()
		return ap, false, true
	}
	return nil, st.SignIns == "always" || away, away
}

// Signed is the prompt after a sign-in that got in.
func (a *Approvals) Signed(session, device, ip string, away bool) {
	text := device + " from " + ip
	if away {
		text += ", during an hour you're usually away"
	}
	a.add(&Approval{Kind: "signin", Session: session, Device: device, IP: ip, Away: away, Title: "New sign-in to the hub", Text: text})
}

// Alert is the prompt for a ransomware alert.
func (a *Approvals) Alert(subject, desc string) {
	if !a.settings().Alerts || a.phones() == 0 {
		return
	}
	a.add(&Approval{Kind: "alert", Title: "Possible ransomware", Text: subject + ". Panic locks the server down; That was me means a big copy or backup you started."})
}

func (a *Approvals) add(ap *Approval) {
	st := a.settings()
	now := a.now()
	ap.ID = randHex(8)
	ap.At = now.UnixMilli()
	ttl := time.Duration(st.Timeout) * time.Minute
	if ap.ttl > 0 {
		ttl = ap.ttl
	}
	ap.Expires = now.Add(ttl).UnixMilli()
	a.mu.Lock()
	a.pending[ap.ID] = ap
	a.signal()
	a.mu.Unlock()
	id := ap.ID
	a.after(ttl, func() { _, _ = a.finish(id, "timeout", "nobody (no answer in time)") })
	L.Warnf("approvals", "asked on the phone: %s: %s", ap.Title, ap.Text)
	if a.h.clip != nil {
		a.h.clip.toPhones(clipEvent{"approval", ap.public()})
	}
}

func (ap *Approval) public() map[string]any {
	p := map[string]any{"id": ap.ID, "kind": ap.Kind, "title": ap.Title, "text": ap.Text, "at": ap.At, "expires": ap.Expires,
		"held": ap.Held, "answers": ap.answers()}
	if ap.Login != "" {
		p["login"] = ap.Login // so the phone app can tell the sign-in it just asked for itself (login.js)
	}
	return p
}

func (a *Approvals) Pending() []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []map[string]any{}
	list := make([]*Approval, 0, len(a.pending))
	for _, ap := range a.pending {
		list = append(list, ap)
	}
	slices.SortFunc(list, func(x, y *Approval) int { return int(x.At - y.At) })
	for _, ap := range list {
		out = append(out, ap.public())
	}
	return out
}

// Wait returns the pending prompts as soon as there are any, or after d.
func (a *Approvals) Wait(ctx context.Context, d time.Duration) []map[string]any {
	t := time.NewTimer(d)
	defer t.Stop()
	for {
		a.mu.Lock()
		n, ch := len(a.pending), a.changed
		a.mu.Unlock()
		if n > 0 {
			return a.Pending()
		}
		select {
		case <-ch:
		case <-t.C:
			return a.Pending()
		case <-ctx.Done():
			return a.Pending()
		}
	}
}

func approveMessage(id, answer string) []byte {
	return []byte("s71-hub-approve\n" + id + "\n" + answer)
}

// Answer is an answer from a phone (or the hub's page). Letting a held sign-in in takes the
// phone's key, signed after a fingerprint, face or PIN; blocking and panic don't.
func (a *Approvals) Answer(id, answer, keyID, sig, by string) (string, error) {
	a.mu.Lock()
	ap := a.pending[id]
	a.mu.Unlock()
	if ap == nil {
		return "", errors.New("this prompt was already answered, or it ran out")
	}
	if !slices.Contains(ap.answers(), answer) {
		return "", errors.New("not an answer to this prompt")
	}
	if answer == "me" && ap.Held {
		var key *UnlockKey
		for _, k := range a.h.store.Get().UnlockKeys {
			if k.ID == keyID {
				key = &k
			}
		}
		if key == nil {
			return "", errors.New("letting a sign-in in takes a phone set up to unlock the server")
		}
		pub, err := parseUnlockKey(key.Pub)
		s, err2 := base64.StdEncoding.DecodeString(sig)
		sum := sha256.Sum256(approveMessage(id, answer))
		if err != nil || err2 != nil || !ecdsa.VerifyASN1(pub, sum[:], s) {
			return "", errors.New("the phone's signature doesn't match")
		}
		by = key.Device
	}
	return a.finish(id, answer, by)
}

var phonePanic = PanicOptions{Mode: "hold", Internet: true, Containers: true, Shares: true}

func (a *Approvals) finish(id, answer, by string) (string, error) {
	a.mu.Lock()
	ap := a.pending[id]
	if ap == nil {
		a.mu.Unlock()
		return "", errors.New("this prompt was already answered, or it ran out")
	}
	delete(a.pending, id)
	a.signal()
	a.mu.Unlock()
	switch ap.Kind {
	case "login":
		return a.finishLogin(ap, answer, by), nil
	case "share":
		return a.finishShare(ap, answer, by), nil
	}
	st := a.settings()
	act := answer
	if answer == "timeout" {
		act = st.OnTimeout
		if ap.Held && act == "nothing" {
			act = "block" // a held sign-in never gets in by itself
		}
		if ap.Kind == "alert" && act == "block" {
			act = "nothing"
		}
	}
	result := ""
	switch act {
	case "me":
		switch {
		case ap.Held:
			result = "Let in"
			if ap.app {
				a.mu.Lock()
				a.grants[ap.IP] = a.now().Add(10 * time.Minute)
				a.mu.Unlock()
				result = "Let in: sign in again within 10 minutes"
			}
		case ap.Kind == "alert":
			a.h.guard.Expected(2)
			result = "Marked as expected for 2 hours"
		default:
			result = "Confirmed"
		}
	case "block":
		if ap.Session != "" {
			a.h.auth.Revoke(ap.Session)
			if a.h.clip != nil {
				a.h.clip.Kick(ap.Session)
			}
			result = "Signed out"
		} else {
			result = "Kept out"
		}
	case "panic":
		if ap.Session != "" {
			a.h.auth.Revoke(ap.Session)
		}
		result = "Panic button pressed"
		go a.panic(by)
	default:
		result = "Left as it was"
	}
	if answer == "timeout" {
		result = "No answer: " + strings.ToLower(result[:1]) + result[1:]
	}
	now := a.now()
	ap.Answer, ap.By, ap.Done, ap.Result = answer, by, now.UnixMilli(), result
	if ap.Held {
		a.mu.Lock()
		a.done[id] = ap
		for k, d := range a.done {
			if now.Sub(time.UnixMilli(d.Done)) > 15*time.Minute {
				delete(a.done, k)
			}
		}
		a.mu.Unlock()
	}
	rec := *ap
	rec.ticket = ""
	_ = a.h.store.Update(func(s *State) error {
		s.Approvals.Recent = append([]Approval{rec}, s.Approvals.Recent...)
		if len(s.Approvals.Recent) > 30 {
			s.Approvals.Recent = s.Approvals.Recent[:30]
		}
		return nil
	})
	L.Warnf("approvals", "%s: %s (answered by %s)", ap.Title, result, by)
	if a.h.clip != nil {
		a.h.clip.toPhones(clipEvent{"approval-done", map[string]any{"id": id, "result": result}})
	}
	return result, nil
}

func (a *Approvals) panic(by string) {
	if a.h.panic == nil || a.h.panic.Locked() {
		return
	}
	if err := a.h.panic.Lock(nil, phonePanic, by); err != nil {
		L.Errorf("approvals", "panic: %v", err)
	}
}

// Collect lets the browser that waited in once its sign-in was approved.
func (a *Approvals) Collect(id, ticket string) (state string, ap *Approval) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p := a.pending[id]; p != nil && p.ticket == ticket && ticket != "" {
		return "waiting", nil
	}
	d := a.done[id]
	if d == nil || d.ticket != ticket || ticket == "" {
		return "unknown", nil
	}
	if d.Answer == "me" {
		delete(a.done, id) // once
		return "approved", d
	}
	return "refused", nil
}

// ---------- routes ----------

func (h *Hub) approvalRoutes(mux *http.ServeMux) {
	a := h.approvals
	mux.HandleFunc("GET /api/approvals", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		now := a.now()
		usual, learned := a.Usual(now)
		away, why := a.Away(now)
		st := h.store.Get().Approvals
		recent := st.Recent
		if recent == nil {
			recent = []Approval{}
		}
		writeJSON(w, 200, map[string]any{"pending": a.Pending(), "settings": st.Settings.norm(), "usual": usual, "learned": learned,
			"away": away, "awayWhy": why, "hour": now.In(time.Local).Hour(), "zone": now.In(time.Local).Format("MST"), "recent": recent,
			"phones": a.phones(), "relay": h.relay.Status()})
	}))
	mux.HandleFunc("PUT /api/approvals/settings", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Settings ApprovalSettings
			Code     string
		}
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := h.checkCode(r, in.Code); err != nil {
			jsonErr(w, 403, err)
			return
		}
		in.Settings.Set = true
		n := in.Settings.norm()
		_ = h.store.Update(func(st *State) error { st.Approvals.Settings = n; return nil })
		L.Warnf("approvals", "phone prompt settings changed by %s", who(s))
		writeJSON(w, 200, n)
	}))
	mux.HandleFunc("POST /api/approvals/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Answer, Key, Sig string }
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := h.shareAnswer(s, r.PathValue("id"), in.Key, in.Answer); err != nil {
			jsonErr(w, 403, err)
			return
		}
		res, err := a.Answer(r.PathValue("id"), in.Answer, in.Key, in.Sig, s.Device+" ("+clientIP(r)+")")
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		writeJSON(w, 200, map[string]any{"result": res})
	}))
	mux.HandleFunc("POST /api/approvals/panic", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if h.panic.Locked() {
			jsonErr(w, 409, errors.New("the server is already locked"))
			return
		}
		go a.panic(s.Device + " (" + clientIP(r) + ")")
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	// the browser of a held sign-in waits here, then gets its session
	mux.HandleFunc("POST /api/login/wait", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID, Ticket string }
		if readJSON(r, &in) != nil || r.Header.Get("X-S71") != "1" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		state, ap := a.Collect(in.ID, in.Ticket)
		if ap != nil {
			h.auth.newSession(w, r, "password", proofHeld) // the phone's key signed for it
			L.Infof("auth", "signed in on the web page after approval on the phone: %s from %s", deviceName(r), clientIP(r))
			h.record(SignInRecord{Method: "password", OK: true, Device: deviceName(r), IP: clientIP(r), Where: h.where(r), Note: "held, then let in on the phone"})
		}
		writeJSON(w, 200, map[string]any{"state": state})
	})
}
