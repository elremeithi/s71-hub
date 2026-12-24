package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Off-site copy: an encrypted copy of your folders somewhere outside the house. Backrest makes it,
// in a container of its own (backrest/ in this repository has the template), and restic encrypts it
// before it leaves. The hub connects to Backrest, starts and stops its container, shows how each
// copy is doing, and says so in an Unraid notification when one fails, is late, or can't be made
// because Backrest doesn't answer. Where the copy goes and what's in it is set in Backrest itself.
//
// Backrest's settings hold the password of the copy and the keys to where it is. The hub reads them
// once, to set the first sign-in, and never passes them on.

const offsiteCopy = "offsite" // its service id

type OffsiteState struct {
	On     bool   `json:"on,omitempty"`
	URL    string `json:"url,omitempty"`    // where the hub reaches it, e.g. http://192.168.1.10:9898
	Public string `json:"public,omitempty"` // where the browser opens it; empty: URL
	User   string `json:"user,omitempty"`
	Key    string `json:"key,omitempty"` // Backrest's password
	// KeptKey: you said the copy's password is written down somewhere else than on this server.
	KeptKey bool `json:"keptKey,omitempty"`
	// Restored is when a restore last worked.
	Restored time.Time `json:"restored,omitzero"`
	// Told is when each problem was last in a notification.
	Told map[string]time.Time `json:"told,omitempty"`
}

func (s OffsiteState) open() string { return cmp.Or(s.Public, s.URL) }
func (s OffsiteState) ready() bool  { return s.URL != "" && s.User != "" && s.Key != "" }

var offsiteApp = mailApp{"Backrest", env("BACKREST_CONTAINER", "S71-Backrest"), "BACKREST_CONTAINER"}

const (
	offsiteLook  = 30 * time.Minute   // between two looks at how the copies are doing
	offsiteAway  = 24 * time.Hour     // without an answer, before you're told
	offsiteAgain = 3 * 24 * time.Hour // before you're told of the same problem again
	offsiteQuick = 3 * time.Second    // how long "Back up now" waits for an error
	offsiteStart = 45 * time.Second
)

type Offsite struct {
	h      *Hub
	client *http.Client
	quick  time.Duration

	mu sync.Mutex
	up time.Time // when Backrest last answered, or since when it has been expected to
}

func newOffsite(h *Hub) *Offsite {
	L.Secrets(h.store.Get().Offsite.Key)
	return &Offsite{h: h, up: time.Now(), quick: offsiteQuick, client: &http.Client{Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}} // the password goes to this address only
}

func (o *Offsite) allowed() bool { return envOn(offsiteCopy) }

// Enabled is off until it's switched on in the hub, as it needs a container of its own.
func (o *Offsite) Enabled() bool { return o.allowed() && o.h.store.Get().Offsite.On }

func (o *Offsite) seen(t time.Time) { o.mu.Lock(); o.up = t; o.mu.Unlock() }

// offsiteError is what Backrest answered when it said no.
type offsiteError struct {
	msg  string
	code int
}

func (e *offsiteError) Error() string { return e.msg }

var errOffsiteAway = errors.New("Backrest didn't answer. Check its address and that the " + offsiteApp.container + " container is running")

// call asks Backrest's API. Without a user it asks as a stranger.
func (o *Offsite) call(ctx context.Context, st OffsiteState, method string, in, out any) error {
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, "POST", st.URL+"/v1."+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if st.User != "" {
		req.SetBasicAuth(st.User, st.Key)
	}
	res, err := o.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errOffsiteAway
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return errOffsiteAway
	}
	if res.StatusCode != 200 {
		var e struct{ Message string }
		_ = json.Unmarshal(raw, &e)
		if res.StatusCode == http.StatusUnauthorized {
			e.Message = "Backrest doesn't take that name and password. Use the ones you sign in to Backrest with"
		}
		return &offsiteError{cmp.Or(clipLine(e.Message, 400), "Backrest answered "+res.Status), res.StatusCode}
	}
	if json.Unmarshal(raw, out) != nil {
		return errors.New("that address isn't Backrest's")
	}
	return nil
}

// connect checks an address, name and password. A new Backrest has no sign-in, and lets everyone
// on the home network change it: then these become its sign-in. It says whether they did.
func (o *Offsite) connect(ctx context.Context, st OffsiteState) (first bool, err error) {
	if up, _, problem := o.h.mail.check(ctx, offsiteApp, st.URL); !up {
		return false, errors.New("Backrest: " + problem)
	}
	var cfg map[string]json.RawMessage // the whole of it goes back as it came, but for the sign-in
	err = o.call(ctx, OffsiteState{URL: st.URL}, "Backrest/GetConfig", struct{}{}, &cfg)
	if e := (*offsiteError)(nil); errors.As(err, &e) && e.code == http.StatusUnauthorized {
		return false, o.call(ctx, st, "Backrest/GetConfig", struct{}{}, &cfg)
	}
	if err != nil {
		return false, err
	}
	if cfg["version"] == nil {
		return false, errors.New("that address isn't Backrest's")
	}
	var auth struct{ Users []json.RawMessage }
	_ = json.Unmarshal(cfg["auth"], &auth)
	if len(auth.Users) > 0 {
		return false, errors.New("Backrest's sign-in is switched off, so everyone on your network can change it. Switch it on in Backrest (Settings), then connect")
	}
	if len(st.Key) < 8 {
		return false, errors.New("this Backrest has no sign-in yet, and gets the one you type here. Its password needs at least 8 characters")
	}
	var hash struct{ Value string }
	if err := o.call(ctx, OffsiteState{URL: st.URL}, "Authentication/HashPassword", map[string]string{"value": st.Key}, &hash); err != nil {
		return false, err
	}
	if hash.Value == "" {
		return false, errors.New("Backrest didn't take the password")
	}
	cfg["auth"], _ = json.Marshal(map[string]any{"users": []any{map[string]string{"name": st.User, "passwordBcrypt": hash.Value}}})
	var name string
	if _ = json.Unmarshal(cfg["instance"], &name); name == "" {
		cfg["instance"], _ = json.Marshal("unraid") // the name on the copies; Backrest wants one before anything else
	}
	if err := o.call(ctx, OffsiteState{URL: st.URL}, "Backrest/SetConfig", cfg, &struct{}{}); err != nil {
		return false, err
	}
	return true, o.call(ctx, st, "Backrest/GetConfig", struct{}{}, &struct{}{})
}

// int64s are strings in Backrest's answers.
type bigInt int64

func (n *bigInt) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseInt(strings.Trim(string(b), `"`), 10, 64)
	*n = bigInt(v)
	return err
}

func (n bigInt) time() time.Time {
	if n <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(int64(n))
}

type offsiteSummary struct {
	PlanSummaries []struct {
		ID               string
		ProtectedBytes   bigInt
		TotalSnapshots   bigInt
		NextBackupTimeMs bigInt
		RecentBackups    struct {
			FlowID      []bigInt
			TimestampMs []bigInt
			Status      []string
			BytesAdded  []bigInt
		}
		HistoryLast30days []struct{ Overdue bool }
	}
}

type offsiteOps struct {
	Operations []struct {
		FlowID           bigInt
		Status           string
		UnixTimeStartMs  bigInt
		DisplayMessage   string
		OperationBackup  *struct{}
		OperationRestore *struct{}
	}
}

// OffsitePlan is one copy: some folders that go to one place on a schedule.
type OffsitePlan struct {
	ID string `json:"id"`
	// State: never, running, ok, partly (some files couldn't be read), failed.
	State   string    `json:"state"`
	Running bool      `json:"running"`
	Late    bool      `json:"late"`          // no good copy for longer than its schedule allows
	Good    time.Time `json:"good,omitzero"` // the last good copy
	Bad     time.Time `json:"bad,omitzero"`  // the last one that failed, if it was later
	Problem string    `json:"problem,omitempty"`
	Next    time.Time `json:"next,omitzero"`
	Size    int64     `json:"size"`
	Kept    int64     `json:"kept"` // how many earlier states can be brought back
}

// plans turns Backrest's summary and its latest work into what the page shows.
func (s offsiteSummary) plans(ops offsiteOps) []OffsitePlan {
	out := []OffsitePlan{}
	why := map[bigInt]string{}
	for _, op := range ops.Operations {
		if op.OperationBackup != nil && op.DisplayMessage != "" {
			why[op.FlowID] = clipLine(op.DisplayMessage, 300)
		}
	}
	for _, p := range s.PlanSummaries {
		x := OffsitePlan{ID: p.ID, State: "never", Next: p.NextBackupTimeMs.time(), Size: int64(p.ProtectedBytes), Kept: int64(p.TotalSnapshots)}
		if n := len(p.HistoryLast30days); n > 0 {
			x.Late = p.HistoryLast30days[n-1].Overdue
		}
		r := p.RecentBackups // the newest first
		for i, st := range r.Status {
			var at time.Time
			if i < len(r.TimestampMs) {
				at = r.TimestampMs[i].time()
			}
			switch st {
			case "STATUS_INPROGRESS":
				x.Running = true
				continue
			case "STATUS_SUCCESS", "STATUS_WARNING":
				x.Good = at
				if x.State == "never" {
					x.State = map[bool]string{true: "ok", false: "partly"}[st == "STATUS_SUCCESS"]
				}
			case "STATUS_ERROR":
				if x.State == "never" {
					x.State, x.Bad = "failed", at
					if i < len(r.FlowID) {
						x.Problem = why[r.FlowID[i]]
					}
				}
				continue // is there a good one before it?
			default:
				continue // cancelled
			}
			break
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b OffsitePlan) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// status asks how the copies are doing, and remembers a restore that worked.
func (o *Offsite) status(ctx context.Context) ([]OffsitePlan, error) {
	st := o.h.store.Get().Offsite
	if !st.ready() {
		return nil, errors.New("Backrest isn't connected yet")
	}
	var sum offsiteSummary
	var ops offsiteOps
	if err := o.call(ctx, st, "Backrest/GetSummaryDashboard", struct{}{}, &sum); err != nil {
		return nil, err
	}
	if err := o.call(ctx, st, "Backrest/GetOperations", map[string]any{"selector": struct{}{}, "lastN": "120"}, &ops); err != nil {
		return nil, err
	}
	o.seen(time.Now())
	var restored time.Time
	for _, op := range ops.Operations {
		if at := op.UnixTimeStartMs.time(); op.OperationRestore != nil && op.Status == "STATUS_SUCCESS" && at.After(restored) {
			restored = at
		}
	}
	if restored.After(st.Restored) {
		if err := o.h.store.Update(func(s *State) error { s.Offsite.Restored = restored; return nil }); err != nil {
			L.Warnf(offsiteCopy, "couldn't remember the restore: %v", err)
		}
	}
	return sum.plans(ops), nil
}

// problems are the ones worth a notification, by a key that stays the same while one lasts.
func (o *Offsite) problems(plans []OffsitePlan, err error, now time.Time) map[string]string {
	out := map[string]string{}
	if err != nil {
		o.mu.Lock()
		away := now.Sub(o.up)
		o.mu.Unlock()
		if e := (*offsiteError)(nil); errors.As(err, &e) && e.code == http.StatusUnauthorized {
			out["signin"] = "Backrest no longer takes the hub's sign-in, so the hub can't see whether the copies are made. Type it again on the hub's Backup page."
		} else if away >= offsiteAway {
			out["away"] = fmt.Sprintf("Backrest hasn't answered for %s, so no copies are being made. Is the %s container running?", days(away), offsiteApp.container)
		}
		return out
	}
	for _, p := range plans {
		last := "There is no good copy yet."
		if !p.Good.IsZero() {
			last = "The last good copy is from " + days(now.Sub(p.Good)) + " ago."
		}
		switch {
		case p.State == "failed" && !p.Running:
			out["failed:"+p.ID] = strings.TrimSpace(fmt.Sprintf("%s: the last copy failed. %s %s", p.ID, last, p.Problem))
		case p.Late && !p.Running:
			out["late:"+p.ID] = fmt.Sprintf("%s: a copy is overdue. %s", p.ID, last)
		}
	}
	return out
}

func days(d time.Duration) string {
	if h := int(d.Hours()); h < 48 {
		return plural(max(h, 1), "hour")
	}
	return plural(int(d.Hours()/24), "day")
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// look checks the copies and tells you what's wrong: once, and again every few days while it lasts.
func (o *Offsite) look(ctx context.Context, now time.Time) {
	if !o.Enabled() || !o.h.store.Get().Offsite.ready() {
		o.seen(now)
		return
	}
	plans, err := o.status(ctx)
	bad := o.problems(plans, err, now)
	told := o.h.store.Get().Offsite.Told
	next := map[string]time.Time{}
	var say, fresh []string
	for k, text := range bad {
		if t, ok := told[k]; ok && now.Sub(t) < offsiteAgain {
			next[k] = t
			continue
		}
		say, fresh = append(say, text), append(fresh, k)
	}
	if err != nil { // what isn't known now isn't over
		for k, t := range told {
			if _, ok := next[k]; !ok && !slices.Contains(fresh, k) {
				next[k] = t
			}
		}
	}
	if len(say) > 0 {
		slices.Sort(say)
		L.Warnf(offsiteCopy, "%s", strings.Join(say, " "))
		if err := o.h.guard.sendFn("The copy outside your home needs a look", strings.Join(say, "\n")); err != nil {
			L.Warnf(offsiteCopy, "couldn't send an Unraid notification: %v", err) // the next look tries again
		} else {
			for _, k := range fresh {
				next[k] = now
			}
		}
	}
	if len(next) == len(told) && len(fresh) == 0 {
		return
	}
	if err := o.h.store.Update(func(s *State) error { s.Offsite.Told = next; return nil }); err != nil {
		L.Warnf(offsiteCopy, "%v", err)
	}
}

func (o *Offsite) Run(ctx context.Context) {
	t := time.NewTicker(offsiteLook)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			c, cancel := context.WithTimeout(ctx, time.Minute)
			o.look(c, now)
			cancel()
		}
	}
}

// Switch turns the service on or off, and the container with it: Backrest must run for its
// schedule to run.
func (o *Offsite) Switch(ctx context.Context, on bool) (note string) {
	o.seen(time.Now())
	if o.h.store.Get().Offsite.URL == "" {
		return ""
	}
	note, err := o.h.setContainer(ctx, offsiteCopy, offsiteApp, on, on)
	if err != nil {
		L.Warnf(offsiteCopy, "%v", err)
		return "The off-site copy is " + map[bool]string{true: "on", false: "off"}[on] + " in the hub, but its container wasn't changed: " + err.Error()
	}
	return note
}

// backup starts a copy now. Backrest answers when it's finished, which can take hours, so this
// only waits long enough to hear of a quick failure. The copy goes on without the hub.
func (o *Offsite) backup(ctx context.Context, plan string) error {
	ctx, cancel := context.WithTimeout(ctx, o.quick)
	defer cancel()
	err := o.call(ctx, o.h.store.Get().Offsite, "Backrest/Backup", map[string]string{"value": plan}, &struct{}{})
	if errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

var errAppOffsite = errors.New("the off-site copy is managed on the hub's web page, not from an app")

func (o *Offsite) routes(mux *http.ServeMux) {
	h := o.h
	on := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if s.App {
				jsonErr(w, 403, errAppOffsite)
				return
			}
			if !o.Enabled() {
				jsonErr(w, 404, errors.New("The off-site copy is switched off in Settings, Services"))
				return
			}
			fn(w, r, s)
		})
	}
	mux.HandleFunc("GET /api/offsite", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		st := h.store.Get().Offsite
		out := map[string]any{"url": st.URL, "public": st.Public, "user": st.User, "keySet": st.Key != "", "open": st.open(),
			"keptKey": st.KeptKey, "container": offsiteApp.container, "plans": []OffsitePlan{}}
		if st.ready() {
			plans, err := o.status(r.Context())
			if err != nil {
				out["problem"] = err.Error()
			} else {
				out["up"], out["plans"] = true, plans
			}
			if t := h.store.Get().Offsite.Restored; !t.IsZero() {
				out["restored"] = t
			}
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("PUT /api/offsite/settings", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			URL, Public, User string
			Key               string // empty: it stays
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		for _, a := range []*string{&in.URL, &in.Public} {
			var err error
			if *a, err = mailAddr(*a); err != nil {
				jsonErr(w, 400, errors.New("give a web address like http://192.168.1.10:9898 or https://backrest.example.com"))
				return
			}
		}
		in.User = strings.TrimSpace(in.User)
		if in.URL == "" || in.User == "" || strings.Contains(in.User, ":") {
			jsonErr(w, 400, errors.New("give Backrest's address, and the name and password to sign in to it with"))
			return
		}
		L.Secrets(in.Key)
		was := h.store.Get().Offsite
		now := was
		now.URL, now.Public, now.User, now.Key = in.URL, in.Public, in.User, cmp.Or(in.Key, was.Key)
		// The password was for the old address and name. Another one has to be given with it.
		if now.Key == "" || in.Key == "" && (was.URL != now.URL || was.User != now.User) {
			jsonErr(w, 400, errors.New("type Backrest's password too"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), offsiteStart)
		defer cancel()
		// Saved only when it works, so that a wrong address never gets the password for later.
		first, err := o.connect(ctx, now)
		if err != nil {
			jsonErr(w, 502, err)
			return
		}
		if err := h.store.Update(func(st *State) error {
			st.Offsite.URL, st.Offsite.Public, st.Offsite.User, st.Offsite.Key = now.URL, now.Public, now.User, now.Key
			return nil
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		o.seen(time.Now())
		L.Infof(offsiteCopy, "%s connected Backrest at %s", who(s), now.URL)
		note := "Connected"
		if first {
			note = "Connected. Backrest had no sign-in yet: it now asks for this name and password"
		}
		writeJSON(w, 200, map[string]any{"ok": true, "note": note})
	}))
	mux.HandleFunc("POST /api/offsite/kept-key", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if err := h.store.Update(func(st *State) error { st.Offsite.KeptKey = true; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	mux.HandleFunc("POST /api/offsite/backup", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Plan string }
		if err := readJSON(r, &in); err != nil || in.Plan == "" {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		if err := o.backup(r.Context(), in.Plan); err != nil {
			code := 502
			if e := (*offsiteError)(nil); errors.As(err, &e) && e.code == 404 {
				code = 404
			}
			jsonErr(w, code, err)
			return
		}
		L.Infof(offsiteCopy, "%s started a copy of %q", who(s), clipLine(in.Plan, 60))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}
