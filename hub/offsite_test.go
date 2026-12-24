package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Answers of Backrest 1.15.1: a plan that works, with a copy being made now, and one whose folder is gone.
const (
	backrestSummary = `{"repoSummaries":[{"id":"away"}], "planSummaries":[
{"id":"photos", "backupsSuccessLast30days":"1", "totalSnapshots":"2", "nextBackupTimeMs":"1798167600000", "recentBackups":{"flowId":["11", "7"], "timestampMs":["1798146904638", "1798146815309"], "durationMs":["1000", "1763"], "status":["STATUS_INPROGRESS", "STATUS_SUCCESS"], "bytesAdded":["0", "3004130"]}, "protectedBytes":"3000035", "historyLast30days":[{"timestampMs":"1798070400000", "bytesAdded":"3004130", "statusCounts":[{"count":"1", "status":"STATUS_SUCCESS"}]}]},
{"id":"gone", "backupsFailed30days":"1", "nextBackupTimeMs":"1798171200000", "recentBackups":{"flowId":["9"], "timestampMs":["1798146817637"], "durationMs":["1000"], "status":["STATUS_ERROR"], "bytesAdded":["0"]}, "historyLast30days":[{"timestampMs":"1798070400000", "statusCounts":[{"count":"1", "status":"STATUS_ERROR"}]}]},
{"id":"new"}], "configPath":"/config/config.json", "dataPath":"/data"}`
	backrestOps = `{"operations":[{"id":"4", "modno":"4", "flowId":"4", "planId":"photos", "status":"STATUS_PENDING", "unixTimeStartMs":"1798167600000", "operationBackup":{}},
{"id":"9", "modno":"15", "flowId":"9", "repoId":"away", "planId":"gone", "status":"STATUS_ERROR", "unixTimeStartMs":"1798146817637", "unixTimeEndMs":"1798146818612", "displayMessage":"failed to backup: path /shares/not-there does not exist", "logref":"t-4201", "operationBackup":{}},
{"id":"14", "flowId":"14", "planId":"photos", "status":"STATUS_ERROR", "unixTimeStartMs":"1798146990000", "operationRestore":{"path":"/shares/a.txt"}},
{"id":"12", "flowId":"12", "planId":"photos", "status":"STATUS_SUCCESS", "unixTimeStartMs":"1798146950000", "operationRestore":{"path":"/shares/a.txt"}}]}`
)

// pretend is a Backrest that starts without a sign-in, and the Unraid API.
type pretend struct {
	mu      sync.Mutex
	user    string // "" until SetConfig
	pass    string
	config  map[string]json.RawMessage
	summary string
	down    bool
	hang    bool
	log     []string
}

func (p *pretend) set(fn func()) { p.mu.Lock(); fn(); p.mu.Unlock() }

func (p *pretend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case r.URL.Path == "/graphql" && strings.Contains(string(body), "createNotification"):
		p.log = append(p.log, "notice "+string(body))
		io.WriteString(w, `{"data":{"createNotification":{"id":"n"}}}`)
		return
	case r.URL.Path == "/graphql" && strings.Contains(string(body), "containers {"):
		io.WriteString(w, `{"data":{"docker":{"containers":[{"id":"c:b","names":["/S71-Backrest"],"state":"`+map[bool]string{true: "EXITED", false: "RUNNING"}[p.down]+`","autoStart":true}]}}}`)
		return
	case r.URL.Path == "/graphql":
		if strings.Contains(string(body), "stop(id") {
			p.down = true
			p.log = append(p.log, "stop")
		}
		io.WriteString(w, `{"data":{"docker":{}}}`)
		return
	case p.down:
		w.WriteHeader(502)
		return
	case r.URL.Path == "/healthz":
		io.WriteString(w, "OK")
		return
	case r.URL.Path == "/api/version":
		io.WriteString(w, "<!doctype html><html>") // Backrest's page answers what it doesn't know
		return
	case r.URL.Path == "/v1.Authentication/HashPassword":
		var in struct{ Value string }
		_ = json.Unmarshal(body, &in)
		p.pass = in.Value
		io.WriteString(w, `{"value":"hash-of-it"}`)
		return
	}
	if u, k, _ := r.BasicAuth(); p.user != "" && (u != p.user || k != p.pass) {
		http.Error(w, "Unauthorized (No Authorization Header)", 401)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/v1.Backrest/") {
	case "GetConfig":
		_ = json.NewEncoder(w).Encode(p.config)
	case "SetConfig":
		p.config = nil
		_ = json.Unmarshal(body, &p.config)
		var a struct {
			Users []struct{ Name, PasswordBcrypt string }
		}
		_ = json.Unmarshal(p.config["auth"], &a)
		p.user = a.Users[0].Name
		w.Write(body)
	case "GetSummaryDashboard":
		io.WriteString(w, p.summary)
	case "GetOperations":
		io.WriteString(w, backrestOps)
	case "Backup":
		p.log = append(p.log, string(body))
		switch {
		case strings.Contains(string(body), "gone"):
			w.WriteHeader(500)
			io.WriteString(w, `{"code":"unknown","message":"failed to backup: path /shares/not-there does not exist"}`)
		case p.hang:
			p.mu.Unlock()
			<-r.Context().Done()
			p.mu.Lock()
		default:
			io.WriteString(w, `{}`)
		}
	default:
		w.WriteHeader(404)
	}
}

func offsiteEnv(t *testing.T) (*Hub, *pretend, string, func(method, path, body string) (int, map[string]any)) {
	t.Helper()
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.approvals = newApprovals(h)
	h.offsite.quick = 50 * time.Millisecond
	p := &pretend{summary: backrestSummary, config: map[string]json.RawMessage{"version": json.RawMessage(`7`), "auth": json.RawMessage(`{"disabled":true}`),
		"sync": json.RawMessage(`{"identity":{"keyId":"ed25519.sample"}}`)}}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	h.guard = &Guard{url: srv.URL + "/graphql", key: "k"}
	h.guard.sendFn = h.guard.notify
	mux := http.NewServeMux()
	h.offsite.routes(mux)
	h.serviceRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	cookie := rec.Header().Get("Set-Cookie")
	return h, p, srv.URL, func(method, path, body string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Cookie", cookie)
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "sample-password") {
			t.Errorf("%s %s passes the password on: %s", method, path, w.Body)
		}
		m := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
}

func TestOffsiteConnect(t *testing.T) {
	h, p, url, do := offsiteEnv(t)
	if code, _ := do("GET", "/api/offsite", ""); code != 404 {
		t.Fatalf("it's on without being switched on: %d", code)
	}
	if code, m := do("PUT", "/api/services/offsite", `{"on":true}`); code != 200 || !strings.Contains(m["note"].(string), "set it up") {
		t.Fatalf("switch on: %d %v", code, m)
	}
	put := func(user, key string) (int, map[string]any) {
		return do("PUT", "/api/offsite/settings", `{"url":"`+url+`/","user":"`+user+`","key":"`+key+`"}`)
	}
	if code, m := put("me", "short"); code != 502 || !strings.Contains(m["error"].(string), "8 characters") {
		t.Fatalf("a short first password: %d %v", code, m)
	}
	if h.store.Get().Offsite.URL != "" || p.user != "" {
		t.Fatal("something was saved")
	}
	// A new Backrest gets this sign-in, and keeps the rest of its settings.
	if code, m := put("me", "sample-password-1"); code != 200 || !strings.Contains(m["note"].(string), "no sign-in yet") {
		t.Fatalf("connect: %d %v", code, m)
	}
	if p.user != "me" || p.pass != "sample-password-1" || string(p.config["instance"]) != `"unraid"` || !strings.Contains(string(p.config["sync"]), "ed25519.sample") ||
		!strings.Contains(string(p.config["auth"]), "hash-of-it") || strings.Contains(string(p.config["auth"]), "disabled") {
		t.Fatalf("it got %s", p.config)
	}
	// Now it has one: only the right one connects.
	if code, m := put("me", "sample-password-2"); code != 502 || !strings.Contains(m["error"].(string), "doesn't take") {
		t.Fatalf("a wrong password: %d %v", code, m)
	}
	if code, m := put("me", ""); code != 200 || m["note"] != "Connected" {
		t.Fatalf("the saved password: %d %v", code, m)
	}
	// The saved password goes to no other address.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("asked %s", r.URL) }))
	defer other.Close()
	if code, _ := do("PUT", "/api/offsite/settings", `{"url":"`+other.URL+`","user":"me"}`); code != 400 {
		t.Fatalf("a new address without a password: %d", code)
	}
	if st := h.store.Get().Offsite; st.URL != url || st.Key != "sample-password-1" {
		t.Fatalf("saved %+v", st)
	}
	// One whose sign-in was switched off isn't changed.
	p.set(func() { p.user, p.config["auth"] = "", json.RawMessage(`{"disabled":true,"users":[{"name":"x"}]}`) })
	if code, m := put("me", "sample-password-3"); code != 502 || !strings.Contains(m["error"].(string), "switched off") {
		t.Fatalf("no sign-in on purpose: %d %v", code, m)
	}
	// Something else at that address.
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "<html>") }))
	defer web.Close()
	if code, m := do("PUT", "/api/offsite/settings", `{"url":"`+web.URL+`","user":"me","key":"sample-password-1"}`); code != 502 || !strings.Contains(m["error"].(string), "isn't Backrest") {
		t.Fatalf("another program: %d %v", code, m)
	}
}

func TestOffsiteStatus(t *testing.T) {
	h, p, url, do := offsiteEnv(t)
	p.user, p.pass = "me", "sample-password-1"
	if err := h.store.Update(func(st *State) error {
		st.Offsite = OffsiteState{On: true, URL: url, User: "me", Key: "sample-password-1"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	code, m := do("GET", "/api/offsite", "")
	if code != 200 || m["up"] != true || m["keySet"] != true || !h.store.Get().Offsite.Restored.Equal(time.UnixMilli(1798146950000)) {
		t.Fatalf("%d %v", code, m)
	}
	raw, _ := json.Marshal(m["plans"])
	var got []OffsitePlan
	_ = json.Unmarshal(raw, &got)
	if len(got) != 3 || got[0].ID != "gone" || got[1].ID != "new" || got[2].ID != "photos" {
		t.Fatalf("plans: %s", raw)
	}
	if g := got[0]; g.State != "failed" || g.Problem != "failed to backup: path /shares/not-there does not exist" || !g.Good.IsZero() || g.Bad.IsZero() {
		t.Errorf("gone: %+v", g)
	}
	if g := got[1]; g.State != "never" || g.Running {
		t.Errorf("new: %+v", g)
	}
	if g := got[2]; g.State != "ok" || !g.Running || g.Good.UnixMilli() != 1798146815309 || g.Size != 3000035 || g.Kept != 2 || g.Next.UnixMilli() != 1798167600000 {
		t.Errorf("photos: %+v", g)
	}
	// Start one: a quick failure is told, a long one goes on.
	if code, m := do("POST", "/api/offsite/backup", `{"plan":"gone"}`); code != 502 || !strings.Contains(m["error"].(string), "does not exist") {
		t.Errorf("a copy that fails: %d %v", code, m)
	}
	p.set(func() { p.hang = true })
	if code, m := do("POST", "/api/offsite/backup", `{"plan":"photos"}`); code != 200 {
		t.Errorf("a long copy: %d %v", code, m)
	}
	if code, _ := do("POST", "/api/offsite/kept-key", ``); code != 200 || !h.store.Get().Offsite.KeptKey {
		t.Errorf("kept key: %d", code)
	}
	// Off stops the container; its page is gone.
	if code, m := do("PUT", "/api/services/offsite", `{"on":false}`); code != 200 || !strings.HasPrefix(m["note"].(string), "Stopped S71-Backrest") || !p.down {
		t.Errorf("off: %d %v", code, m)
	}
	if code, _ := do("GET", "/api/offsite", ""); code != 404 {
		t.Errorf("still there: %d", code)
	}
}

func TestOffsitePlans(t *testing.T) {
	for name, c := range map[string]struct{ status, state string }{
		"cancelled then good": {`"STATUS_USER_CANCELLED","STATUS_SUCCESS"`, "ok"},
		"failed after good":   {`"STATUS_ERROR","STATUS_SUCCESS"`, "failed"},
		"good after failed":   {`"STATUS_SUCCESS","STATUS_ERROR"`, "ok"},
		"some files skipped":  {`"STATUS_WARNING","STATUS_ERROR"`, "partly"},
	} {
		var s offsiteSummary
		if err := json.Unmarshal([]byte(`{"planSummaries":[{"id":"a","recentBackups":{"flowId":["2","1"],"timestampMs":["2000","1000"],"status":[`+c.status+`]}}]}`), &s); err != nil {
			t.Fatal(err)
		}
		p := s.plans(offsiteOps{})[0]
		if p.State != c.state || p.Good.IsZero() || (p.State == "failed") == p.Bad.IsZero() {
			t.Errorf("%s: %+v", name, p)
		}
	}
}

func TestOffsiteNotices(t *testing.T) {
	h, p, url, _ := offsiteEnv(t)
	p.user, p.pass = "me", "sample-password-1"
	if err := h.store.Update(func(st *State) error {
		st.Offsite = OffsiteState{On: true, URL: url, User: "me", Key: "sample-password-1"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	look := func(after time.Duration) string {
		t.Helper()
		p.set(func() { p.log = nil })
		now = now.Add(after)
		h.offsite.look(context.Background(), now)
		var s string
		p.set(func() { s = strings.Join(p.log, "\n") })
		return s
	}
	if s := look(0); !strings.Contains(s, "gone: the last copy failed. There is no good copy yet. failed to backup") || strings.Contains(s, "photos") {
		t.Errorf("a failure: %s", s)
	}
	if s := look(time.Hour); s != "" {
		t.Errorf("told twice: %s", s)
	}
	if s := look(73 * time.Hour); !strings.Contains(s, "gone") {
		t.Errorf("not told again after three days: %q", s)
	}
	// It doesn't answer for a while: not a problem yet, and what was told stays told.
	p.set(func() { p.down = true })
	h.offsite.seen(now)
	if s := look(time.Hour); s != "" {
		t.Errorf("told after an hour: %s", s)
	}
	if s := look(24 * time.Hour); !strings.Contains(s, "hasn't answered for 25 hours") {
		t.Errorf("not told after a day: %q", s)
	}
	p.set(func() { p.down = false })
	if s := look(time.Minute); s != "" {
		t.Errorf("told the failure again: %s", s)
	}
	// It works, then it's late, then it fails anew.
	good := `{"planSummaries":[{"id":"gone","recentBackups":{"flowId":["20"],"timestampMs":["1798146815309"],"status":["STATUS_SUCCESS"]},"historyLast30days":[{},{"overdue":true}]}]}`
	p.set(func() { p.summary = strings.Replace(good, "true", "false", 1) })
	if s := look(time.Minute); s != "" || len(h.store.Get().Offsite.Told) != 0 {
		t.Errorf("all is well: %q, still told %v", s, h.store.Get().Offsite.Told)
	}
	p.set(func() { p.summary = good })
	if s := look(time.Minute); !strings.Contains(s, "gone: a copy is overdue. The last good copy is from") {
		t.Errorf("late: %q", s)
	}
	p.set(func() { p.summary = backrestSummary })
	if s := look(time.Minute); !strings.Contains(s, "the last copy failed") {
		t.Errorf("a new failure: %q", s)
	}
	// Someone changed the password in Backrest.
	p.set(func() { p.pass = "sample-password-9" })
	if s := look(time.Minute); !strings.Contains(s, "no longer takes") || strings.Contains(s, "sample-password") {
		t.Errorf("sign-in: %q", s)
	}
	// Off: no notices.
	_ = h.store.Update(func(st *State) error { st.Offsite.On = false; st.Offsite.Told = nil; return nil })
	if s := look(time.Hour); s != "" {
		t.Errorf("off: %s", s)
	}
	// Without a working Unraid API it tries again at the next look.
	_ = h.store.Update(func(st *State) error { st.Offsite.On = true; return nil })
	h.guard.sendFn = func(string, string) error { return errors.New("no") }
	look(time.Minute)
	h.guard.sendFn = h.guard.notify
	if s := look(time.Minute); !strings.Contains(s, "no longer takes") {
		t.Errorf("not tried again: %q", s)
	}
}

func TestOffsiteNotForApps(t *testing.T) {
	h, _, _, _ := offsiteEnv(t)
	mux := http.NewServeMux()
	h.offsite.routes(mux)
	h.serviceRoutes(mux)
	_ = h.store.Update(func(st *State) error { st.Offsite.On = true; return nil })
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/", nil), "Phone", "android")
	for _, c := range [][2]string{{"GET", "/api/offsite"}, {"PUT", "/api/offsite/settings"}, {"POST", "/api/offsite/backup"}, {"POST", "/api/offsite/kept-key"}, {"PUT", "/api/services/offsite"}} {
		r := httptest.NewRequest(c[0], c[1], strings.NewReader(`{"on":false}`))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Errorf("%s %s: %d for an app", c[0], c[1], w.Code)
		}
	}
}
