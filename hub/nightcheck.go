package main

// The nightly check: at midnight RaidPilot goes through itself, from what matters most to small
// things, and writes down what needs a look. It only reads. It never repairs, restarts or changes
// anything, and what it says comes from trying things, not from the assistant's AI model.
//
// nightcheck_parts.go has the checks themselves, in the order they run.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	checkKeep  = 14                 // reports kept
	checkMost  = 12 * time.Minute   // for a whole round
	checkEach  = 45 * time.Second   // for one check
	checkSlow  = 6 * time.Second    // a page that takes longer is worth a word
	checkAgain = 3 * 24 * time.Hour // before you're told again about the same findings
	checkUp    = 5 * time.Minute    // after a start the apps get this long before a round begins
)

// CheckState is what's set for it.
type CheckState struct {
	Off    bool      `json:"off,omitempty"`
	At     string    `json:"at,omitempty"`     // HH:MM on the server's clock; empty: midnight
	Since  time.Time `json:"since,omitzero"`   // switched on: no round is due for before that
	Last   time.Time `json:"last,omitzero"`    // when the last round by itself began
	Ignore []string  `json:"ignore,omitempty"` // findings you don't want to hear about
	// Told is what the last notification was about, and when it went out.
	Told   []string  `json:"told,omitempty"`
	ToldAt time.Time `json:"toldAt,omitzero"`
	// Restarts is how often each app had been restarted, to see what happened in between.
	Restarts map[string]int `json:"restarts,omitempty"`
	Boot     time.Time      `json:"boot,omitzero"` // of the start that was counted from
}

func (st CheckState) at() string { return cmp.Or(st.At, "00:00") }

// CheckItem is one thing that was tried.
type CheckItem struct {
	ID    string `json:"id"` // stays the same from night to night
	Part  int    `json:"part"`
	Name  string `json:"name"`
	State string `json:"state"`          // ok, warn (worth a look), bad (broken) or skip (not tried)
	Text  string `json:"text"`           // what was found, for the owner
	More  string `json:"more,omitempty"` // details for whoever fixes it
	Go    string `json:"go,omitempty"`   // the page to look at
	Took  int64  `json:"took,omitempty"` // milliseconds
	// Muted: you said you don't want to hear about it.
	Muted bool `json:"muted,omitempty"`
}

func (i CheckItem) found() bool { return i.State == "warn" || i.State == "bad" }

// CheckReport is one round.
type CheckReport struct {
	ID      string      `json:"id"`
	Start   time.Time   `json:"start"`
	End     time.Time   `json:"end,omitzero"`
	By      string      `json:"by"` // night or you
	Version string      `json:"version"`
	Items   []CheckItem `json:"items"`
	Cut     string      `json:"cut,omitempty"` // why it stopped early
}

var checkParts = []string{"The main parts", "Services", "Smaller things"}

// count says how many are broken, worth a look and fine.
func (r *CheckReport) count() (bad, warn, ok int) {
	for _, i := range r.Items {
		switch {
		case i.Muted:
		case i.State == "bad":
			bad++
		case i.State == "warn":
			warn++
		case i.State == "ok":
			ok++
		}
	}
	return
}

// findings are what needs a look, broken things first.
func (r *CheckReport) findings() []CheckItem {
	out := []CheckItem{}
	for _, i := range r.Items {
		if i.found() && !i.Muted {
			out = append(out, i)
		}
	}
	slices.SortStableFunc(out, func(a, b CheckItem) int { return strings.Compare(a.State, b.State) })
	return out
}

func (r *CheckReport) line() string {
	bad, warn, ok := r.count()
	switch {
	case bad+warn == 0 && ok == 0:
		return "nothing was tested"
	case bad+warn == 0:
		return fmt.Sprintf("all %d tests fine", ok)
	case bad == 0:
		return fmt.Sprintf("%d to look at, %d fine", warn, ok)
	case warn == 0:
		return fmt.Sprintf("%d broken, %d fine", bad, ok)
	}
	return fmt.Sprintf("%d broken, %d to look at, %d fine", bad, warn, ok)
}

// text is the report to copy: everything somebody needs to fix the findings, and nothing secret.
func (r *CheckReport) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "RaidPilot check of %s\nRaidPilot %s, %s\n", r.Start.Local().Format("Mon 2 Jan 2006 15:04"), r.Version, r.line())
	if r.Cut != "" {
		fmt.Fprintf(&b, "Stopped early: %s\n", r.Cut)
	}
	for _, i := range r.findings() {
		fmt.Fprintf(&b, "\n[%s] %s (%s)\n  %s\n", map[string]string{"bad": "BROKEN", "warn": "LOOK"}[i.State], i.Name, i.ID, i.Text)
		if i.More != "" {
			fmt.Fprintf(&b, "  Details: %s\n", strings.ReplaceAll(i.More, "\n", "\n    "))
		}
	}
	var fine, skipped, muted []string
	for _, i := range r.Items {
		switch {
		case i.found() && i.Muted:
			muted = append(muted, i.Name+": "+i.Text)
		case i.State == "ok":
			fine = append(fine, i.Name)
		case i.State == "skip":
			skipped = append(skipped, i.Name)
		}
	}
	for _, l := range []struct {
		name string
		list []string
	}{{"Fine", fine}, {"Not tested", skipped}, {"Ignored by you", muted}} {
		if len(l.list) > 0 {
			fmt.Fprintf(&b, "\n%s: %s\n", l.name, strings.Join(l.list, ", "))
		}
	}
	return L.Redact(b.String())
}

// NightCheck runs the rounds and keeps their reports.
type NightCheck struct {
	h    *Hub
	path string
	tell func(importance, subject, text string) error // an Unraid notification; tests replace it
	wait time.Duration                                // before something that failed is tried again
	from time.Time                                    // the log before this isn't looked at; for tests, which share one log

	mu   sync.Mutex
	list []*CheckReport // the newest first
	live *CheckReport
	of   int // how many checks the round has
	at   int // which one it's at
	stop context.CancelFunc
}

func newNightCheck(h *Hub) *NightCheck {
	n := &NightCheck{h: h, path: filepath.Join(h.cfg.ConfigDir, "hub", "nightcheck.json"), wait: 5 * time.Second}
	n.tell = func(importance, subject, text string) error {
		return h.guard.notifyAs(importance, "settings/checkup", subject, text)
	}
	if b, err := os.ReadFile(n.path); err == nil {
		if err := json.Unmarshal(b, &n.list); err != nil {
			L.Warnf("check", "the earlier reports can't be read: %v", err)
			n.list = nil
		}
	}
	return n
}

// checkDue says whether a round is due: the latest time it should have begun is after the last one
// that did. A server that was off at midnight gets its round after it starts.
func checkDue(st CheckState, now time.Time) bool {
	if st.Off || st.Since.IsZero() {
		return false
	}
	at, err := time.ParseInLocation("15:04", st.at(), now.Location())
	if err != nil {
		return false
	}
	slot := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
	if slot.After(now) {
		slot = time.Date(now.Year(), now.Month(), now.Day()-1, at.Hour(), at.Minute(), 0, 0, now.Location())
	}
	return st.Last.Before(slot) && st.Since.Before(slot)
}

// Run starts the round of each night.
func (n *NightCheck) Run(ctx context.Context) {
	if n.h.store.Get().Check.Since.IsZero() {
		if err := n.h.store.Update(func(s *State) error { s.Check.Since = time.Now(); return nil }); err != nil {
			L.Warnf("check", "%v", err)
		}
	}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if now.Sub(hubStarted) < checkUp || !checkDue(n.h.store.Get().Check, now) || n.h.panic != nil && n.h.panic.Locked() {
				continue
			}
			if b := n.h.backups; b != nil && b.busy() {
				continue // one at a time on an older server; it's due again in a moment
			}
			if err := n.h.store.Update(func(s *State) error { s.Check.Last = now; return nil }); err != nil {
				L.Warnf("check", "%v", err)
				continue
			}
			if rep, err := n.round(ctx, "night"); err == nil {
				n.report(rep)
			}
		}
	}
}

var errCheckBusy = errors.New("a check is already running")

// round goes through everything, one after the other. It gives the finished report.
func (n *NightCheck) round(ctx context.Context, by string) (*CheckReport, error) {
	todo := n.checks()
	ctx, stop := context.WithTimeout(ctx, checkMost)
	defer stop()
	n.mu.Lock()
	if n.live != nil {
		n.mu.Unlock()
		return nil, errCheckBusy
	}
	r := &CheckReport{ID: randHex(6), Start: time.Now(), By: by, Version: hubVersion(), Items: []CheckItem{}}
	n.live, n.of, n.at, n.stop = r, len(todo), 0, stop
	n.mu.Unlock()
	st := n.h.store.Get().Check
	for i, c := range todo {
		n.mu.Lock()
		n.at = i
		n.mu.Unlock()
		if ctx.Err() != nil {
			break
		}
		items := n.try(ctx, c)
		for k := range items {
			items[k].Muted = items[k].found() && slices.Contains(st.Ignore, items[k].ID)
		}
		n.mu.Lock()
		r.Items = append(r.Items, items...)
		n.mu.Unlock()
	}
	n.mu.Lock()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		r.Cut = fmt.Sprintf("it took longer than %d minutes, so the smaller things weren't all tested", int(checkMost.Minutes()))
	case ctx.Err() != nil:
		r.Cut = "it was stopped"
	}
	r.End = time.Now()
	n.live, n.stop = nil, nil
	n.list = append([]*CheckReport{r}, n.list...)
	if len(n.list) > checkKeep {
		n.list = n.list[:checkKeep]
	}
	b, _ := json.Marshal(n.list)
	done := *r // the kept one changes when a finding is ignored
	done.Items = slices.Clone(r.Items)
	r = &done
	n.mu.Unlock()
	if err := writeFileAtomic(n.path, b, 0o600); err != nil {
		L.Warnf("check", "the report couldn't be kept: %v", err)
	}
	n.countRestarts()
	L.Infof("check", "went through RaidPilot in %s: %s", r.End.Sub(r.Start).Round(time.Second), r.line())
	return r, nil
}

// try runs one check, and once more a little later when it found something: at midnight things may just
// be restarting, or disks waking up.
func (n *NightCheck) try(ctx context.Context, c nightTest) []CheckItem {
	begin := time.Now()
	items := n.once(ctx, c)
	if !slices.ContainsFunc(items, CheckItem.found) || time.Since(begin) > checkEach/2 {
		return items
	}
	select {
	case <-ctx.Done():
		return items
	case <-time.After(n.wait):
	}
	if again := n.once(ctx, c); ctx.Err() == nil {
		return again
	}
	return items
}

// once runs one check. One that breaks or hangs is a finding of its own; the round goes on.
func (n *NightCheck) once(ctx context.Context, c nightTest) []CheckItem {
	ctx, stop := context.WithTimeout(ctx, checkEach)
	defer stop()
	begin := time.Now()
	done := make(chan []CheckItem, 1)
	go func() {
		s := &checkSheet{ID: c.id, Name: c.name, Go: c.page}
		defer func() {
			if p := recover(); p != nil {
				s = &checkSheet{ID: c.id, Name: c.name, Go: c.page}
				s.bad("This check itself broke, which is a fault in RaidPilot.", fmt.Sprint(p))
			}
			done <- s.items
		}()
		c.run(ctx, s)
	}()
	var items []CheckItem
	select {
	case items = <-done:
	case <-ctx.Done():
		select { // it may have been giving its answer just then
		case items = <-done:
		case <-time.After(2 * time.Second):
			s := &checkSheet{ID: c.id, Name: c.name, Go: c.page}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				s.warn(fmt.Sprintf("No answer within %d seconds.", int(checkEach.Seconds())), "")
			}
			items = s.items
		}
	}
	took := time.Since(begin).Milliseconds()
	for i := range items {
		items[i].Part = c.part
		items[i].Text, items[i].More = clipLine(L.Redact(items[i].Text), 600), L.Redact(items[i].More)
		if len(items) == 1 {
			items[i].Took = took
		}
	}
	return items
}

// report sends the notification: when something is new, or still there after a few days.
func (n *NightCheck) report(r *CheckReport) {
	found := r.findings()
	st := n.h.store.Get().Check
	ids, fresh := []string{}, 0
	for _, i := range found {
		ids = append(ids, i.ID)
		if !slices.Contains(st.Told, i.ID) {
			fresh++
		}
	}
	if len(found) == 0 {
		if len(st.Told) > 0 { // all is well again, so the next one counts as new
			_ = n.h.store.Update(func(s *State) error { s.Check.Told = nil; return nil })
		}
		return
	}
	if fresh == 0 && r.Start.Sub(st.ToldAt) < checkAgain {
		return
	}
	bad, warn, _ := r.count()
	subject := fmt.Sprintf("Nightly check: %d broken, %d to look at", bad, warn)
	switch {
	case bad == 0:
		subject = fmt.Sprintf("Nightly check: %d to look at", warn)
	case warn == 0:
		subject = fmt.Sprintf("Nightly check: %d broken", bad)
	}
	lines := []string{}
	for i, f := range found {
		if i == 5 {
			lines = append(lines, fmt.Sprintf("and %d more", len(found)-i))
			break
		}
		lines = append(lines, f.Name+": "+clipLine(f.Text, 140))
	}
	importance := "WARNING"
	if bad > 0 {
		importance = "ALERT"
	}
	if err := n.tell(importance, subject, strings.Join(lines, "\n")); err != nil {
		L.Warnf("check", "couldn't send an Unraid notification: %v", err)
		return // the next night tries again
	}
	if err := n.h.store.Update(func(s *State) error { s.Check.Told, s.Check.ToldAt = ids, r.Start; return nil }); err != nil {
		L.Warnf("check", "%v", err)
	}
}

func (n *NightCheck) countRestarts() {
	m := map[string]int{}
	for _, a := range n.h.apps.Status() {
		m[a.ID] = a.Restarts
	}
	_ = n.h.store.Update(func(s *State) error { s.Check.Restarts, s.Check.Boot = m, hubStarted; return nil })
}

// last is the newest finished report, or nil.
func (n *NightCheck) last() *CheckReport {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.list) == 0 {
		return nil
	}
	c := *n.list[0]
	c.Items = slices.Clone(c.Items)
	return &c
}

// brief is what the Settings page says about it.
func (n *NightCheck) brief() map[string]any {
	if n == nil {
		return nil
	}
	st := n.h.store.Get().Check
	out := map[string]any{"on": !st.Off, "at": st.at()}
	if r := n.last(); r != nil {
		out["last"], out["line"] = r.Start, r.line()
	}
	return out
}

func (n *NightCheck) view() map[string]any {
	st := n.h.store.Get().Check
	n.mu.Lock()
	defer n.mu.Unlock()
	reports := []map[string]any{}
	for _, r := range n.list {
		bad, warn, ok := r.count()
		reports = append(reports, map[string]any{"id": r.ID, "start": r.Start, "end": r.End, "by": r.By, "bad": bad, "warn": warn, "ok": ok, "line": r.line()})
	}
	out := map[string]any{"on": !st.Off, "at": st.at(), "zone": time.Now().Format("MST"), "now": time.Now().Format("15:04"), "parts": checkParts, "reports": reports, "ignore": st.Ignore}
	if n.live != nil {
		names := n.checks()
		at := min(n.at, len(names)-1)
		out["live"] = map[string]any{"start": n.live.Start, "done": n.at, "of": n.of, "name": names[at].name, "items": n.live.Items}
	}
	return out
}

func (n *NightCheck) find(id string) *CheckReport {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, r := range n.list {
		if r.ID == id {
			c := *r
			c.Items = slices.Clone(r.Items)
			return &c
		}
	}
	return nil
}

func (n *NightCheck) routes(mux *http.ServeMux) {
	h := n.h
	mux.HandleFunc("GET /api/checkup", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) { writeJSON(w, 200, n.view()) }))
	mux.HandleFunc("GET /api/checkup/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		rep := n.find(r.PathValue("id"))
		if rep == nil {
			jsonErr(w, 404, errors.New("that report isn't kept any more"))
			return
		}
		writeJSON(w, 200, map[string]any{"report": rep, "line": rep.line(), "text": rep.text()})
	}))
	mux.HandleFunc("PUT /api/checkup", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			On *bool   `json:"on"`
			At *string `json:"at"`
		}
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if in.At != nil {
			if _, err := time.Parse("15:04", *in.At); err != nil {
				jsonErr(w, 400, errors.New("give the time as hours and minutes, like 00:00"))
				return
			}
		}
		if err := h.store.Update(func(s *State) error {
			// what was due under the old setting isn't started now
			s.Check.Since = time.Now()
			if in.On != nil {
				s.Check.Off = !*in.On
			}
			if in.At != nil {
				s.Check.At = *in.At
			}
			return nil
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("check", "nightly check: %s by %s", map[bool]string{true: "on at " + h.store.Get().Check.at(), false: "off"}[!h.store.Get().Check.Off], who(s))
		writeJSON(w, 200, n.view())
	}))
	mux.HandleFunc("POST /api/checkup/run", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		n.mu.Lock()
		busy := n.live != nil
		n.mu.Unlock()
		if busy {
			jsonErr(w, 409, errCheckBusy)
			return
		}
		go func() { _, _ = n.round(context.Background(), "you") }()
		time.Sleep(50 * time.Millisecond) // so that the answer shows it running
		writeJSON(w, 200, n.view())
	}))
	mux.HandleFunc("POST /api/checkup/stop", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		n.mu.Lock()
		if n.stop != nil {
			n.stop()
		}
		n.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("PUT /api/checkup/ignore", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			ID     string `json:"id"`
			Ignore bool   `json:"ignore"`
		}
		if readJSON(r, &in) != nil || in.ID == "" || len(in.ID) > 300 {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := h.store.Update(func(s *State) error {
			s.Check.Ignore = slices.DeleteFunc(s.Check.Ignore, func(x string) bool { return x == in.ID })
			if in.Ignore {
				s.Check.Ignore = append(s.Check.Ignore, in.ID)
				if len(s.Check.Ignore) > 200 {
					s.Check.Ignore = s.Check.Ignore[1:]
				}
			}
			return nil
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		n.mu.Lock()
		if len(n.list) > 0 { // the newest report follows; the earlier ones stay as they were
			for i := range n.list[0].Items {
				if it := &n.list[0].Items[i]; it.ID == in.ID && it.found() {
					it.Muted = in.Ignore
				}
			}
		}
		b, _ := json.Marshal(n.list)
		n.mu.Unlock()
		_ = writeFileAtomic(n.path, b, 0o600)
		writeJSON(w, 200, n.view())
	}))
}

// ---------- asking RaidPilot itself ----------

// ownCheck marks a request the check makes inside the hub, on the owner's behalf. A request from
// outside can't carry it: it's a value in this program's memory, not something that's sent.
type ownCheck struct{}

func isOwnCheck(r *http.Request) bool { on, _ := r.Context().Value(ownCheck{}).(bool); return on }

// answer collects what a page's own data call answers.
type answer struct {
	head http.Header
	code int
	body bytes.Buffer
}

const answerMost = 32 << 20

func (a *answer) Header() http.Header { return a.head }
func (a *answer) WriteHeader(c int) {
	if a.code == 0 {
		a.code = c
	}
}
func (a *answer) Write(b []byte) (int, error) {
	a.WriteHeader(200)
	if a.body.Len()+len(b) > answerMost {
		return 0, errors.New("the answer is too long")
	}
	return a.body.Write(b)
}
func (a *answer) Flush() {}

// get opens one of the hub's own addresses, as the owner's browser does. Only GET: nothing can change.
func (n *NightCheck) get(ctx context.Context, path string) (a *answer, took time.Duration, err error) {
	req, err := http.NewRequestWithContext(context.WithValue(ctx, ownCheck{}, true), http.MethodGet, "http://127.0.0.1"+path, nil)
	if err != nil {
		return nil, 0, err
	}
	req.RemoteAddr, req.RequestURI = "127.0.0.1:0", path
	a = &answer{head: http.Header{}}
	begin := time.Now()
	defer func() { // an app that breaks off in the middle ends the call this way
		took = time.Since(begin)
		if p := recover(); p != nil {
			err = fmt.Errorf("it broke off: %v", p)
		}
	}()
	n.h.mux.ServeHTTP(a, req)
	if a.code == 0 {
		a.code = 200
	}
	return a, 0, nil
}

// ask gets what one of the hub's pages starts with.
func (n *NightCheck) ask(ctx context.Context, path string) (map[string]any, time.Duration, error) {
	a, took, err := n.get(ctx, path)
	if err != nil {
		return nil, took, err
	}
	var out map[string]any
	jerr := json.Unmarshal(a.body.Bytes(), &out)
	if a.code != 200 {
		why, _ := out["error"].(string)
		return out, took, fmt.Errorf("HTTP %d: %s", a.code, cmp.Or(why, clipLine(a.body.String(), 200), http.StatusText(a.code)))
	}
	if jerr != nil {
		return nil, took, fmt.Errorf("the answer isn't what the page expects: %w", jerr)
	}
	return out, took, nil
}

// checkSheet is where a check writes what it found.
type checkSheet struct {
	ID, Name, Go string
	items        []CheckItem
}

func (s *checkSheet) put(state, text, more string) {
	s.items = append(s.items, CheckItem{ID: s.ID, Name: s.Name, Go: s.Go, State: state, Text: text, More: more})
}
func (s *checkSheet) ok(text string)         { s.put("ok", text, "") }
func (s *checkSheet) skip(text string)       { s.put("skip", text, "") }
func (s *checkSheet) warn(text, more string) { s.put("warn", text, more) }
func (s *checkSheet) bad(text, more string)  { s.put("bad", text, more) }

// of is a finding about one of several things: one site, one feed. Its id tells them apart.
func (s *checkSheet) of(id, name string) *checkOne { return &checkOne{s, s.ID + ":" + id, name} }

type checkOne struct {
	s        *checkSheet
	id, name string
}

func (o *checkOne) put(state, text, more string) {
	o.s.items = append(o.s.items, CheckItem{ID: o.id, Name: o.name, Go: o.s.Go, State: state, Text: text, More: more})
}

// fine says all is well, unless something was found.
func (s *checkSheet) fine(text string) {
	if !slices.ContainsFunc(s.items, CheckItem.found) {
		s.ok(text)
	}
}

// ---------- the assistant ----------

// aiNightCheck reads the last report to the assistant. It starts none: that takes a minute or two,
// and a small model that picked it by mistake would keep you waiting.
func aiNightCheck(_ context.Context, h *Hub, _ aiArgs) (string, error) {
	n := h.check
	if n == nil {
		return "", errors.New("not available here")
	}
	r := n.last()
	if r == nil {
		return "No check has run yet. The nightly one runs at " + h.store.Get().Check.at() + ". To run one now: Settings, Nightly check, Check now.", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Check of %s: %s.\n", r.Start.Local().Format("Mon 2 Jan 15:04"), r.line())
	for i, f := range r.findings() {
		if i == 12 {
			b.WriteString("More is on the page Settings, Nightly check.\n")
			break
		}
		fmt.Fprintf(&b, "- %s %s: %s\n", map[string]string{"bad": "BROKEN", "warn": "LOOK AT"}[f.State], f.Name, clipLine(f.Text, 220))
	}
	b.WriteString("It only reports; nothing was repaired. To run it again: Settings, Nightly check, Check now.")
	return b.String(), nil
}
