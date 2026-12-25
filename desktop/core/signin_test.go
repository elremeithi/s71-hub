package core

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSigninRequests(t *testing.T) {
	f := &fakeHub{events: make(chan string, 10)}
	var mu sync.Mutex
	pending := []string{signinJSON("old", 60)}
	var answers []string
	mux := http.NewServeMux()
	mux.Handle("/", f.handler())
	mux.HandleFunc("GET /api/login/requests", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(w, `{"pending":[%s]}`, strings.Join(pending, ","))
	})
	mux.HandleFunc("POST /api/login/requests/{id}", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("X-S71") != "1" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(403)
			return
		}
		answers = append(answers, r.PathValue("id")+" "+string(b))
		if r.PathValue("id") == "late" {
			pending = nil
			w.WriteHeader(409)
			fmt.Fprint(w, `{"error":"this sign-in request was already approved"}`)
			return
		}
		fmt.Fprint(w, `{"result":"Turned down"}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cfg, err := LoadConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	a := NewApp(cfg, "test")
	a.P = rec.platform()
	ids := func() string {
		out := []string{}
		for _, q := range a.State()["signins"].([]Signin) {
			out = append(out, q.ID)
		}
		return strings.Join(out, " ")
	}
	notes := func() int { _, n := rec.get(); return len(n) }

	// Made before this PC connected: shown once it does.
	if err := a.SignIn(srv.URL, "admin", "pw", "123456"); err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	waitFor(t, "the request made earlier", func() bool { return ids() == "old" && notes() == 1 })
	if _, n := rec.get(); n[0].Signin != "old" || n[0].Title != "" {
		t.Fatalf("note: %+v", n[0])
	}
	if n, _ := a.State()["note"].(Note); n.Signin != "" {
		t.Fatal("a request replaced the last note")
	}

	// Over the live connection, once even if the hub says it twice.
	ask := func(id string) string { return "event: signin-request\ndata: " + signinJSON(id, 120) + "\n\n" }
	f.events <- ask("a")
	f.events <- ask("a")
	waitFor(t, "a request", func() bool { return ids() == "old a" })
	time.Sleep(50 * time.Millisecond)
	if notes() != 2 {
		t.Fatalf("%d pop-ups for two requests", notes())
	}

	// Turned down here: the only thing the app ever answers.
	if res, err := a.DeclineSignin("a"); err != nil || res != "Turned down" {
		t.Fatalf("decline: %q %v", res, err)
	}
	if ids() != "old" {
		t.Fatalf("still listed: %s", ids())
	}
	mu.Lock()
	if len(answers) != 1 || answers[0] != `a {"answer":"decline"}` {
		t.Fatalf("answers: %q", answers)
	}
	mu.Unlock()
	if _, err := a.DeclineSignin("made-up"); err == nil {
		t.Fatal("answered a request it never showed")
	}

	// Answered on another device, and a list that still had it doesn't bring it back.
	f.events <- "event: signin-done\ndata: {\"id\":\"old\"}\n\n"
	waitFor(t, "the end of a request", func() bool { return ids() == "" })
	a.loadSignins(t.Context())
	if ids() != "" {
		t.Fatalf("came back: %s", ids())
	}

	// Answered elsewhere a moment before: the hub's words, and the list is right again.
	f.events <- ask("late")
	waitFor(t, "a request", func() bool { return ids() == "late" })
	if _, err := a.DeclineSignin("late"); err == nil || !strings.Contains(err.Error(), "already approved") {
		t.Fatalf("late answer: %v", err)
	}
	if ids() != "" {
		t.Fatalf("still listed: %s", ids())
	}

	// The switch keeps the pop-up closed, not the request away.
	cfg.Update(func(c *Config) { c.Settings.NoSigninPopup = true })
	n := notes()
	f.events <- ask("quiet")
	waitFor(t, "a quiet request", func() bool { return ids() == "quiet" })
	if notes() != n {
		t.Fatal("the pop-up opened with its switch off")
	}

	// It runs out by itself, by this PC's clock, whatever the hub's says.
	a.mu.Lock()
	a.now = func() time.Time { return time.Now().Add(121 * time.Second) }
	a.mu.Unlock()
	if ids() != "" {
		t.Fatalf("ran out, still listed: %s", ids())
	}
}

// signinJSON is a request as the hub sends it, from a hub whose clock is a year behind.
func signinJSON(id string, secs int64) string {
	at := time.Now().AddDate(-1, 0, 0).UnixMilli()
	b, _ := json.Marshal(map[string]any{"id": id, "device": "Firefox on Linux", "ip": "203.0.113.9", "where": "", "at": at, "expires": at + secs*1000, "qr": false, "site": ""})
	return string(b)
}

// An older hub has no such list: the app goes on without it.
func TestSigninsOldHub(t *testing.T) {
	f := &fakeHub{events: make(chan string, 1)}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	cfg, _ := LoadConfig(t.TempDir())
	rec := &recorder{}
	a := NewApp(cfg, "test")
	a.P = rec.platform()
	if err := a.SignIn(srv.URL, "admin", "pw", "123456"); err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	waitFor(t, "connection", func() bool { return a.State()["connected"] == true })
	time.Sleep(100 * time.Millisecond)
	if _, n := rec.get(); len(n) != 0 || len(a.State()["signins"].([]Signin)) != 0 {
		t.Fatalf("notes %+v", n)
	}
}
