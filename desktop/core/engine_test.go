package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeHub speaks just enough of the hub's clipboard API.
type fakeHub struct {
	mu      sync.Mutex
	sent    []string
	events  chan string
	revoked bool
}

func (f *fakeHub) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/app/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Password, Code string }
		json.NewDecoder(r.Body).Decode(&in)
		switch {
		case in.Password != "pw":
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"wrong username or password"}`)
		case in.Code == "":
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"Enter the code","needCode":true}`)
		default:
			fmt.Fprintf(w, `{"token":%q}`, strings.Repeat("a", 64))
		}
	})
	mux.HandleFunc("GET /api/clip/stream", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		revoked := f.revoked
		f.mu.Unlock()
		if revoked {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: hello\ndata: {\"items\":[],\"rules\":{\"keep\":60,\"block\":[\"secret\"]},\"you\":\"me\",\"devices\":[{\"id\":\"me\",\"device\":\"PC\"},{\"id\":\"ph\",\"device\":\"Pixel\"}]}\n\n")
		w.(http.Flusher).Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case ev := <-f.events:
				fmt.Fprint(w, ev)
				w.(http.Flusher).Flush()
			}
		}
	})
	mux.HandleFunc("POST /api/clip", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text string }
		json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		f.sent = append(f.sent, in.Text)
		f.mu.Unlock()
		fmt.Fprintf(w, `{"item":{"id":"x%d","text":%q,"fromId":"me"}}`, time.Now().UnixNano(), in.Text)
	})
	mux.HandleFunc("POST /api/app/logout", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{}`) })
	return mux
}

func (f *fakeHub) sentList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...)
}

type recorder struct {
	mu    sync.Mutex
	clip  string
	notes []Note
}

func (r *recorder) platform() Platform {
	return Platform{
		SetClipboard: func(t string) error { r.mu.Lock(); r.clip = t; r.mu.Unlock(); return nil },
		Notify:       func(n Note) { r.mu.Lock(); r.notes = append(r.notes, n); r.mu.Unlock() },
	}
}

func (r *recorder) get() (string, []Note) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.clip, append([]Note(nil), r.notes...)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	// 5 s: a reconnect waits 2 s first, and CI machines are slower than a desk.
	for i := 0; i < 250; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestClipboardSync(t *testing.T) {
	f := &fakeHub{events: make(chan string, 10)}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	cfg, err := LoadConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	a := NewApp(cfg, "test")
	a.P = rec.platform()

	// Two-step sign-in asks for the code.
	if err := a.SignIn(srv.URL, "admin", "pw", ""); err != ErrNeedCode {
		t.Fatalf("want ErrNeedCode, got %v", err)
	}
	if err := a.SignIn(srv.URL, "admin", "pw", "123456"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "connection", func() bool { return a.State()["connected"] == true })
	if o := a.State()["others"].([]string); len(o) != 1 || o[0] != "Pixel" {
		t.Fatalf("others: %v", o)
	}

	// Copies on this PC are sent; password-manager copies and never-sync text are not.
	a.OnLocalCopy("hello from the PC", false)
	a.OnLocalCopy("hello from the PC", false) // Windows double report
	a.OnLocalCopy("p@ssw0rd!", true)
	a.OnLocalCopy("my secret plan", false)
	waitFor(t, "send", func() bool { return len(f.sentList()) >= 1 })
	time.Sleep(100 * time.Millisecond)
	if s := f.sentList(); len(s) != 1 || s[0] != "hello from the PC" {
		t.Fatalf("sent: %q", s)
	}

	// Text from the phone lands on the clipboard and isn't sent back when Windows reports it.
	f.events <- "event: clip\ndata: {\"id\":\"p1\",\"text\":\"from the phone\",\"kind\":\"text\",\"from\":\"Pixel\",\"fromId\":\"ph\"}\n\n"
	waitFor(t, "clipboard", func() bool { c, _ := rec.get(); return c == "from the phone" })
	a.OnLocalCopy("from the phone", false)
	time.Sleep(100 * time.Millisecond)
	if len(f.sentList()) != 1 {
		t.Fatal("received text was sent back")
	}

	// A code goes on the clipboard at once, and the pop-up opens for it.
	f.events <- "event: clip\ndata: {\"id\":\"o1\",\"text\":\"Your code is 482913\",\"kind\":\"otp\",\"code\":\"482913\",\"from\":\"Pixel\",\"fromId\":\"ph\"}\n\n"
	waitFor(t, "code note", func() bool { _, n := rec.get(); return len(n) == 1 })
	_, notes := rec.get()
	if notes[0].CopyID != "o1" || notes[0].Code != "482913" || !notes[0].Copied {
		t.Fatalf("note: %+v", notes[0])
	}
	if c, _ := rec.get(); c != "482913" {
		t.Fatalf("code not copied: %q", c)
	}
	if n, _ := a.State()["note"].(Note); n.Code != "482913" {
		t.Fatalf("state note: %+v", a.State()["note"])
	}
	// Copy in the pop-up copies the code alone, again.
	rec.mu.Lock()
	rec.clip = ""
	rec.mu.Unlock()
	if err := a.CopyItem("o1"); err != nil {
		t.Fatal(err)
	}
	if c, _ := rec.get(); c != "482913" {
		t.Fatalf("copy button: %q", c)
	}

	// With the code pop-up off, codes are still copied, quietly.
	cfg.Update(func(c *Config) { c.Settings.NoCodePopup = true })
	f.events <- "event: clip\ndata: {\"id\":\"o2\",\"text\":\"OTP 771100\",\"kind\":\"otp\",\"code\":\"771100\",\"from\":\"Pixel\",\"fromId\":\"ph\"}\n\n"
	waitFor(t, "quiet copy", func() bool { c, _ := rec.get(); return c == "771100" })
	if _, n := rec.get(); len(n) != 1 {
		t.Fatalf("pop-up opened with codes off: %+v", n)
	}
	cfg.Update(func(c *Config) { c.Settings.NoCodePopup = false })

	// Items this PC sent itself are ignored when they come back.
	f.events <- "event: clip\ndata: {\"id\":\"m1\",\"text\":\"echo\",\"kind\":\"text\",\"fromId\":\"me\"}\n\n"
	time.Sleep(100 * time.Millisecond)
	if c, _ := rec.get(); c == "echo" {
		t.Fatal("own item applied")
	}

	// Signed out at the hub: the app stops and says so.
	f.mu.Lock()
	f.revoked = true
	f.mu.Unlock()
	srv.CloseClientConnections()
	// the note can come a moment after the sign-out itself
	waitFor(t, "signed out", func() bool {
		_, n := rec.get()
		return !a.SignedIn() && len(n) > 0 && strings.Contains(n[len(n)-1].Body, "signed out")
	})
	_, notes = rec.get()
	if !strings.Contains(notes[len(notes)-1].Body, "signed out") {
		t.Fatalf("last note: %+v", notes[len(notes)-1])
	}
}

func TestTokenSealed(t *testing.T) {
	dir := t.TempDir()
	Protect = func(b []byte) ([]byte, error) { return append([]byte("sealed:"), b...), nil }
	Unprotect = func(b []byte) ([]byte, error) { return []byte(strings.TrimPrefix(string(b), "sealed:")), nil }
	defer func() {
		Protect = func(b []byte) ([]byte, error) { return b, nil }
		Unprotect = Protect
	}()
	c, _ := LoadConfig(dir)
	c.SetToken("tok123")
	c2, _ := LoadConfig(dir)
	if c2.Token() != "tok123" || strings.Contains(c2.TokenEnc, "tok123") {
		t.Fatalf("token: %q enc %q", c2.Token(), c2.TokenEnc)
	}
}
