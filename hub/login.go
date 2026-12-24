package main

// One sign-in for the whole hub, in this order:
//
//  1. Approve on a signed-in device: the new browser asks, and shows a two-digit number. Every
//     hub page that's open on a signed-in device (and the phones, as a prompt) is asked; on a
//     hub page you type the number you see on the new screen, so a prompt can't be approved
//     blindly. The phone shows the number and needs your fingerprint, face or PIN.
//  2. A passkey (passkey.go).
//  3. A QR code: the new browser shows one; a signed-in phone opens it and approves there.
//  4. The password (and authenticator code), always there: it's how the hub is first set up,
//     and it can't be switched off, so you can't lock yourself out.
//
// A request lasts two minutes, is used once, and each address may make only a few at a time.
// Everything is logged (no codes, tickets or keys) and kept in the recent sign-ins.

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	loginReqTTL     = 2 * time.Minute
	loginReqPerIP   = 5 // requests an address may make in loginReqWindow
	loginReqWindow  = 10 * time.Minute
	loginReqMaxOpen = 10 // waiting requests at once, from everyone
	loginReqOutside = 15 // requests from outside the home network in loginReqWindow, all addresses together
	loginFailsKept  = 25 // failed sign-ins kept, so a flood of them can't push out the real ones
)

// LoginWays are the ways of signing in that are allowed. The password is always allowed.
type LoginWays struct {
	Set     bool `json:"set"`
	Device  bool `json:"device"`
	Passkey bool `json:"passkey"`
	QR      bool `json:"qr"`
}

func (w LoginWays) norm() LoginWays {
	if !w.Set {
		return LoginWays{Set: true, Device: true, Passkey: true, QR: true}
	}
	return w
}

// SignInRecord is one line of the recent sign-ins (Settings).
type SignInRecord struct {
	At     int64  `json:"at"`
	Method string `json:"method"` // password | device | qr | passkey | app | gateway
	OK     bool   `json:"ok"`
	Device string `json:"device"`
	IP     string `json:"ip"`
	Where  string `json:"where,omitempty"`
	Note   string `json:"note,omitempty"`
	Tries  int    `json:"tries,omitempty"` // failed tries in a row from this address
}

type LoginState struct {
	Ways     LoginWays      `json:"ways"`
	Passkeys []Passkey      `json:"passkeys,omitempty"`
	UserID   string         `json:"userId,omitempty"` // the passkeys' user handle (random)
	Recent   []SignInRecord `json:"recent,omitempty"`
}

type loginReq struct {
	ID      string
	Ticket  string // the new browser's secret, to collect its sign-in
	Code    string // the number shown on the new browser
	QRKey   string // in the QR code's link
	QR      bool
	Device  string
	IP      string
	Where   string
	At      time.Time
	Expires time.Time
	State   string // waiting | approved | declined | expired
	By      string
	Prompt  string // the phone prompt's id (approve.go)
	Phone   bool   // approved on the phone, with its fingerprint, face or PIN
	For     loginFor
}

// loginFor is what a sign-in is for, when it's to open a site behind the gateway (gateway.go).
type loginFor struct {
	Site string // its name, shown where the sign-in is approved
	// Person: the site asks for the person again. An approval typed on a hub page isn't
	// enough then, since anyone at a computer left signed in could give it: only the phone's
	// prompt (fingerprint, face or PIN), a passkey or the password are.
	Person bool
	// Strong: the password isn't enough either.
	Strong bool
}

// takes is what the site takes, in words.
func (f loginFor) takes() string {
	if f.Strong {
		return f.Site + " takes your phone's prompt or a passkey"
	}
	return f.Site + " takes your phone's prompt, a passkey or your password"
}

func (q *loginReq) public() map[string]any {
	return map[string]any{"id": q.ID, "device": q.Device, "ip": q.IP, "where": q.Where, "at": q.At.UnixMilli(), "expires": q.Expires.UnixMilli(), "qr": q.QR, "site": q.For.Site}
}

type Logins struct {
	h      *Hub
	mu     sync.Mutex
	reqs   map[string]*loginReq
	starts map[string][]time.Time // address -> when it asked (requests and passkey starts)
	cers   map[string]*ceremony   // passkey ceremonies (passkey.go)
	now    func() time.Time
}

func newLogins(h *Hub) *Logins {
	return &Logins{h: h, reqs: map[string]*loginReq{}, starts: map[string][]time.Time{}, cers: map[string]*ceremony{}, now: time.Now}
}

func (l *Logins) ways() LoginWays { return l.h.store.Get().Login.Ways.norm() }

// approvers: signed-in browsers, plus phones set up to answer prompts.
func (l *Logins) approvers() int { return l.h.auth.Count() + len(l.h.store.Get().UnlockKeys) }

// Ways lists the ways the sign-in page offers, best first. The password is always last.
func (l *Logins) Ways() []string { return l.WaysFor(loginFor{}) }

// WaysFor lists the ways that are enough for what the sign-in is for. It can be empty: a site that
// takes only the phone's prompt or a passkey, with neither set up.
func (l *Logins) WaysFor(f loginFor) []string {
	w := l.ways()
	out := []string{}
	n := l.approvers()
	if f.Person {
		n, w.QR = len(l.h.store.Get().UnlockKeys), false
	}
	if w.Device && n > 0 {
		out = append(out, "device")
	}
	if w.Passkey && len(l.h.store.Get().Login.Passkeys) > 0 {
		out = append(out, "passkey")
	}
	if w.QR && l.h.auth.Count() > 0 {
		out = append(out, "qr")
	}
	if f.Strong {
		return out
	}
	return append(out, "password")
}

// limited counts a start from an address; false when it asked too often.
func (l *Logins) limited(ip string, n int) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	list := slices.DeleteFunc(l.starts[ip], func(t time.Time) bool { return now.Sub(t) > loginReqWindow })
	if len(list) >= n {
		l.starts[ip] = list
		return true
	}
	l.starts[ip] = append(list, now)
	for k, v := range l.starts {
		if len(v) == 0 || now.Sub(v[len(v)-1]) > loginReqWindow {
			delete(l.starts, k)
		}
	}
	return false
}

func twoDigits() string {
	n, err := rand.Int(rand.Reader, big.NewInt(90))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%02d", n.Int64()+10)
}

// where is the rough place an address is in: its country, when the hub can tell.
func (h *Hub) where(r *http.Request) string {
	if h.firewall == nil {
		return ""
	}
	v := h.firewall.decide(r, fwRule{})
	if v.Via == "local" {
		return "local network"
	}
	return v.Country
}

func (h *Hub) record(rec SignInRecord) {
	rec.At = time.Now().UnixMilli()
	if !rec.OK && strings.HasPrefix(rec.Note, "too many") {
		return // locked out: the failures before it are on record
	}
	_ = h.store.Update(func(s *State) error {
		if rec.Method == "gateway" {
			// opening one site again and again is one line, so it can't push out the others
			s.Login.Recent = slices.DeleteFunc(s.Login.Recent, func(o SignInRecord) bool {
				return o.Method == rec.Method && o.Note == rec.Note && o.IP == rec.IP && o.Device == rec.Device && rec.At-o.At < loginReqWindow.Milliseconds()
			})
		}
		if !rec.OK {
			// tries in a row from one address are one line, with how many
			rec.Tries = 1
			fails := 0
			s.Login.Recent = slices.DeleteFunc(s.Login.Recent, func(o SignInRecord) bool {
				if o.OK {
					return false
				}
				if o.IP == rec.IP && o.Method == rec.Method && rec.At-o.At < loginReqWindow.Milliseconds() {
					rec.Tries += max(o.Tries, 1)
					return true
				}
				fails++
				return fails >= loginFailsKept
			})
		}
		s.Login.Recent = append([]SignInRecord{rec}, s.Login.Recent...)
		if len(s.Login.Recent) > 50 {
			s.Login.Recent = s.Login.Recent[:50]
		}
		return nil
	})
}

var errLoginLimit = errors.New("too many sign-in requests from here: wait a few minutes, or use your password")

// Start makes a sign-in request for the browser r. With qr it's answered by opening the QR
// code's link on a signed-in device; otherwise every signed-in device is asked.
func (l *Logins) Start(r *http.Request, qr bool, f loginFor) (*loginReq, error) {
	w := l.ways()
	switch {
	case f.Person && (qr || len(l.h.store.Get().UnlockKeys) == 0):
		return nil, errors.New(f.takes())
	case qr && (!w.QR || l.h.auth.Count() == 0):
		return nil, errors.New("signing in with a QR code isn't available")
	case !qr && (!w.Device || l.approvers() == 0):
		return nil, errors.New("approving on a signed-in device isn't available")
	}
	ip := clientIP(r)
	if l.limited(ip, loginReqPerIP) {
		L.Warnf("auth", "sign-in requests refused for %s: too many", ip)
		return nil, errLoginLimit
	}
	where := l.h.where(r)
	if !qr && where != "local network" && l.limited("outside", loginReqOutside) {
		L.Warnf("auth", "sign-in request refused for %s: too many from outside in the last 10 minutes", ip)
		return nil, errLoginLimit
	}
	now := l.now()
	q := &loginReq{ID: randHex(8), Ticket: randHex(16), Code: twoDigits(), QR: qr, Device: deviceName(r), IP: ip, Where: where,
		At: now, Expires: now.Add(loginReqTTL), State: "waiting", For: f}
	if qr {
		q.QRKey = randHex(16)
	}
	l.mu.Lock()
	l.sweepLocked()
	open := 0
	for _, x := range l.reqs {
		if x.State == "waiting" {
			open++
		}
	}
	if open >= loginReqMaxOpen {
		l.mu.Unlock()
		return nil, errLoginLimit
	}
	l.reqs[q.ID] = q
	l.mu.Unlock()
	how := "approval on a signed-in device"
	if qr {
		how = "a QR code"
	}
	to := "to sign in"
	if f.Site != "" {
		how += ", to open " + f.Site
		to += " to open " + f.Site
	}
	L.Infof("auth", "sign-in request (%s): %s from %s%s", how, q.Device, q.IP, whereSuffix(q.Where))
	if !qr {
		if l.h.clip != nil && !f.Person {
			l.h.clip.toDesks(clipEvent{"signin-request", q.public()})
		}
		if l.h.approvals != nil && len(l.h.store.Get().UnlockKeys) > 0 {
			ap := &Approval{Kind: "login", Held: true, Login: q.ID, Device: q.Device, IP: q.IP, ttl: loginReqTTL,
				Title: "Sign-in request: number " + q.Code,
				Text:  q.Device + " from " + q.IP + whereSuffix(q.Where) + " wants " + to + ". Approve only if " + q.Code + " shows on the screen you're signing in on."}
			l.h.approvals.add(ap)
			l.mu.Lock()
			q.Prompt = ap.ID
			l.mu.Unlock()
		}
	}
	return q, nil
}

func whereSuffix(w string) string {
	if w == "" {
		return ""
	}
	return " (" + w + ")"
}

// sweepLocked forgets requests that ended a while ago, and runs out the old ones.
func (l *Logins) sweepLocked() {
	now := l.now()
	for k, q := range l.reqs {
		if q.State == "waiting" && now.After(q.Expires) {
			q.State = "expired"
		}
		if now.Sub(q.Expires) > 5*time.Minute {
			delete(l.reqs, k)
		}
	}
}

// Pending lists the requests waiting for a signed-in device (QR ones are answered by link).
func (l *Logins) Pending() []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked()
	out := []map[string]any{}
	for _, q := range l.reqs {
		if q.State == "waiting" && !q.QR && !q.For.Person {
			out = append(out, q.public())
		}
	}
	slices.SortFunc(out, func(a, b map[string]any) int { return int(a["at"].(int64) - b["at"].(int64)) })
	return out
}

// Peek shows a request to a signed-in device about to answer it. A QR request needs its key.
func (l *Logins) Peek(id, key string) (map[string]any, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked()
	q := l.reqs[id]
	if q == nil || q.QR && (key == "" || subtle.ConstantTimeCompare([]byte(key), []byte(q.QRKey)) != 1) {
		return nil, errors.New("this sign-in request ran out, or the link is wrong")
	}
	out := q.public()
	out["state"] = q.State
	return out, nil
}

// Answer is a signed-in device's answer. Approving needs the number shown on the new screen
// (or, for a QR request, the key from its link); a wrong number turns the request down.
func (l *Logins) Answer(id string, approve bool, code, key, by string) (string, error) {
	l.mu.Lock()
	l.sweepLocked()
	q := l.reqs[id]
	if q == nil || q.QR && subtle.ConstantTimeCompare([]byte(key), []byte(q.QRKey)) != 1 {
		l.mu.Unlock()
		return "", errors.New("this sign-in request ran out, or the link is wrong")
	}
	if approve && q.For.Person {
		l.mu.Unlock()
		return "", errors.New(q.For.takes() + ", not an approval here")
	}
	if q.State != "waiting" {
		st := q.State
		l.mu.Unlock()
		return "", errors.New("this sign-in request was already " + map[string]string{"approved": "approved", "declined": "turned down", "expired": "out of time"}[st])
	}
	wrong := approve && !q.QR && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(code)), []byte(q.Code)) != 1
	l.mu.Unlock()
	if wrong {
		l.decide(id, false, false, by, "the wrong number was entered")
		return "", errors.New("that's not the number on the new screen, so the request was turned down. Start again there")
	}
	return l.decide(id, approve, false, by, ""), nil
}

// decide ends a waiting request once, from any device; phone is set when it was approved with the
// phone's own key. why is set when it was turned down for a reason.
func (l *Logins) decide(id string, approve, phone bool, by, why string) string {
	l.mu.Lock()
	q := l.reqs[id]
	if q == nil || q.State != "waiting" {
		l.mu.Unlock()
		return "Already answered"
	}
	if l.now().After(q.Expires) {
		q.State = "expired"
		l.mu.Unlock()
		return "Ran out"
	}
	q.By = by
	result := "Approved"
	if approve {
		q.State, q.Phone = "approved", phone
	} else {
		q.State = "declined"
		result = "Turned down"
	}
	prompt := q.Prompt
	cp := *q
	l.mu.Unlock()
	method := "device"
	if cp.QR {
		method = "qr"
	}
	if approve {
		L.Infof("auth", "sign-in request approved by %s: %s from %s%s", by, cp.Device, cp.IP, whereSuffix(cp.Where))
	} else {
		note := "turned down by " + by
		if why != "" {
			note += ": " + why
		}
		L.Warnf("auth", "sign-in request %s: %s from %s%s", note, cp.Device, cp.IP, whereSuffix(cp.Where))
		l.h.record(SignInRecord{Method: method, Device: cp.Device, IP: cp.IP, Where: cp.Where, Note: note})
	}
	l.closed(id)
	if prompt != "" && l.h.approvals != nil {
		l.h.approvals.dismiss(prompt, result)
	}
	return result
}

// closed tells the open hub pages the request is over, so its pop-up goes away.
func (l *Logins) closed(id string) {
	if l.h.clip != nil {
		l.h.clip.toDesks(clipEvent{"signin-done", map[string]any{"id": id}})
	}
}

// Collect is the new browser checking on its request; an approved one signs it in, once.
func (l *Logins) Collect(w http.ResponseWriter, r *http.Request, id, ticket string) string {
	l.mu.Lock()
	l.sweepLocked()
	q := l.reqs[id]
	if q == nil || ticket == "" || subtle.ConstantTimeCompare([]byte(ticket), []byte(q.Ticket)) != 1 {
		l.mu.Unlock()
		return "unknown"
	}
	st := q.State
	if st == "approved" {
		delete(l.reqs, id) // once
	}
	cp := *q
	l.mu.Unlock()
	if st == "expired" {
		l.closed(id)
	}
	if st != "approved" {
		return st
	}
	method := "device"
	if cp.QR {
		method = "qr"
	}
	by := proofNone
	if cp.Phone {
		by = proofHeld
	}
	l.h.auth.newSession(w, r, method, by)
	l.h.approvals.MarkActive(time.Now())
	L.Infof("auth", "signed in on the web page with %s: %s from %s (approved by %s)", map[string]string{"device": "approval on a signed-in device", "qr": "a QR code"}[method], deviceName(r), clientIP(r), cp.By)
	l.h.record(SignInRecord{Method: method, OK: true, Device: deviceName(r), IP: clientIP(r), Where: l.h.where(r), Note: "approved by " + cp.By})
	return "approved"
}

// Cancel is the new browser giving up.
func (l *Logins) Cancel(id, ticket string) {
	l.mu.Lock()
	q := l.reqs[id]
	if q == nil || q.State != "waiting" || subtle.ConstantTimeCompare([]byte(ticket), []byte(q.Ticket)) != 1 {
		l.mu.Unlock()
		return
	}
	q.State = "expired"
	prompt := q.Prompt
	l.mu.Unlock()
	l.closed(id)
	if prompt != "" && l.h.approvals != nil {
		l.h.approvals.dismiss(prompt, "Cancelled on the new screen")
	}
}

// ---------- the phone's side (prompts in approve.go) ----------

// finishLogin is the phone's answer to a sign-in request ("me" took its fingerprint and key).
func (a *Approvals) finishLogin(ap *Approval, answer, by string) string {
	var result string
	switch answer {
	case "me":
		result = a.h.logins.decide(ap.Login, true, true, by, "")
	case "block":
		result = a.h.logins.decide(ap.Login, false, false, by, "")
	case "panic":
		a.h.logins.decide(ap.Login, false, false, by, "the panic button")
		result = "Panic button pressed"
		go a.panic(by)
	default:
		result = "Ran out"
	}
	a.closed(ap, answer, by, result)
	return result
}

// dismiss closes a prompt that was answered somewhere else.
func (a *Approvals) dismiss(id, result string) {
	a.mu.Lock()
	ap := a.pending[id]
	if ap == nil {
		a.mu.Unlock()
		return
	}
	delete(a.pending, id)
	a.signal()
	a.mu.Unlock()
	a.closed(ap, "elsewhere", "another device", result)
}

// closed keeps a finished prompt in the recent list and clears it from the phones.
func (a *Approvals) closed(ap *Approval, answer, by, result string) {
	ap.Answer, ap.By, ap.Done, ap.Result = answer, by, a.now().UnixMilli(), result
	rec := *ap
	rec.ticket = ""
	_ = a.h.store.Update(func(s *State) error {
		s.Approvals.Recent = append([]Approval{rec}, s.Approvals.Recent...)
		if len(s.Approvals.Recent) > 30 {
			s.Approvals.Recent = s.Approvals.Recent[:30]
		}
		return nil
	})
	if a.h.clip != nil {
		a.h.clip.toPhones(clipEvent{"approval-done", map[string]any{"id": ap.ID, "result": result}})
	}
}

// ---------- routes ----------

// loginPublic are the sign-in routes the sign-in page uses before it's signed in (also served
// under /.s71/ on the own ports of apps without a sign-in of their own, see appports.go).
var loginPublic = []string{"api/login/request", "api/login/request/wait", "api/login/request/cancel", "api/login/passkey/begin", "api/login/passkey/finish"}

func (h *Hub) loginRoutes(mux *http.ServeMux) {
	l := h.logins
	// the new browser: ask, wait, give up
	mux.HandleFunc("POST /api/login/request", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			QR   bool
			Gate string // from the gateway's sign-in page: what it's to open
		}
		if readJSON(r, &in) != nil || r.Header.Get("X-S71") != "1" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		q, err := l.Start(r, in.QR, h.gateway.loginFor(in.Gate))
		if err != nil {
			code := 409
			if errors.Is(err, errLoginLimit) {
				code = 429
			}
			jsonErr(w, code, err)
			return
		}
		out := map[string]any{"id": q.ID, "ticket": q.Ticket, "code": q.Code, "expires": q.Expires.UnixMilli()}
		if q.QR {
			link := requestOrigin(r) + loginBase(r) + "/login/approve#" + q.ID + "." + q.QRKey
			if c, err := qrMake(link); err == nil {
				out["qr"] = string(qrSVG(c))
			}
			out["link"] = link
			delete(out, "code")
		}
		writeJSON(w, 200, out)
	})
	mux.HandleFunc("POST /api/login/request/wait", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID, Ticket string }
		if readJSON(r, &in) != nil || r.Header.Get("X-S71") != "1" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		writeJSON(w, 200, map[string]any{"state": l.Collect(w, r, in.ID, in.Ticket)})
	})
	mux.HandleFunc("POST /api/login/request/cancel", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID, Ticket string }
		if readJSON(r, &in) != nil || r.Header.Get("X-S71") != "1" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		l.Cancel(in.ID, in.Ticket)
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	// signed-in devices: see the requests and answer them
	mux.HandleFunc("GET /api/login/requests", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, map[string]any{"pending": l.Pending()})
	}))
	mux.HandleFunc("POST /api/login/requests/{id}/peek", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Key string }
		_ = readJSON(r, &in)
		out, err := l.Peek(r.PathValue("id"), in.Key)
		if err != nil {
			jsonErr(w, 404, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("POST /api/login/requests/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Answer, Code, Key string }
		if readJSON(r, &in) != nil || in.Answer != "approve" && in.Answer != "decline" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		// An app signs in with its own password, without the authenticator code, so its token must
		// never turn into a browser sign-in. Phones approve with their unlock key (approve.go).
		if s.App && in.Answer == "approve" {
			jsonErr(w, 403, errors.New("apps can't approve a sign-in: use a signed-in browser"))
			return
		}
		res, err := l.Answer(r.PathValue("id"), in.Answer == "approve", in.Code, in.Key, s.Device+" ("+clientIP(r)+")")
		if err != nil {
			jsonErr(w, 409, err)
			return
		}
		writeJSON(w, 200, map[string]any{"result": res})
	}))
	// Settings: the ways allowed, passkeys and recent sign-ins
	mux.HandleFunc("GET /api/login/settings", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		st := h.store.Get().Login
		keys := []map[string]any{}
		for _, p := range st.Passkeys {
			keys = append(keys, p.public())
		}
		recent := st.Recent
		if recent == nil {
			recent = []SignInRecord{}
		}
		rp, rpErr := h.rpID(r)
		out := map[string]any{"ways": st.Ways.norm(), "passkeys": keys, "recent": recent, "rpId": rp,
			"codeKind": map[bool]string{true: "totp", false: "password"}[h.auth.totpKey != nil]}
		if rpErr != nil {
			out["rpError"] = rpErr.Error()
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("PUT /api/login/settings", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Ways LoginWays
			Code string
		}
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := h.checkCode(r, in.Code); err != nil {
			jsonErr(w, 403, err)
			return
		}
		in.Ways.Set = true
		_ = h.store.Update(func(st *State) error { st.Login.Ways = in.Ways; return nil })
		L.Warnf("auth", "sign-in ways changed by %s: device approval %s, passkeys %s, QR code %s, password always on", who(s), onOff(in.Ways.Device), onOff(in.Ways.Passkey), onOff(in.Ways.QR))
		writeJSON(w, 200, in.Ways)
	}))
	h.passkeyRoutes(mux)
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// requestOrigin is the address the browser used, e.g. https://hub.example.com.
func requestOrigin(r *http.Request) string {
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// loginBase is where the sign-in lives: /.s71 on an app's own port (appports.go), else the root.
func loginBase(r *http.Request) string {
	if r.Header.Get("X-S71-Base") == hubLoginPrefix {
		return hubLoginPrefix
	}
	return ""
}
