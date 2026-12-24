package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMailContainerFollowsSwitch(t *testing.T) {
	h, s, _ := panicEnv(t)
	h.mail = newMail(h)
	s.extra = [][2]string{{"c:mail", "/S71-Mail"}}
	s.running["c:mail"], s.auto["c:mail"] = true, true

	note, err := h.mail.setContainers(context.Background(), false)
	if err != nil || !strings.Contains(note, "Stopped S71-Mail") {
		t.Fatalf("off: %q %v", note, err)
	}
	if s.running["c:mail"] || s.auto["c:mail"] || !slices.Contains(s.calls, "stop c:mail") {
		t.Fatalf("off: running %v autostart %v calls %v", s.running["c:mail"], s.auto["c:mail"], s.calls)
	}
	if s.auto["c:plex"] != true || !s.running["c:plex"] {
		t.Fatal("other containers changed")
	}
	if note, err = h.mail.setContainers(context.Background(), false); err != nil || !strings.Contains(note, "already stopped") {
		t.Fatalf("off again: %q %v", note, err)
	}
	if note, err = h.mail.setContainers(context.Background(), true); err != nil || !s.running["c:mail"] || !s.auto["c:mail"] {
		t.Fatalf("on: %q %v", note, err)
	}

	s.extra = nil
	if _, err = h.mail.setContainers(context.Background(), true); err == nil || !strings.Contains(err.Error(), "MAIL_CONTAINER") {
		t.Fatalf("missing container: %v", err)
	}
}

// mailSettings is a hub with both mail containers and the settings route.
func mailSettings(t *testing.T) (*Hub, *panicServer, func(body string) (int, string)) {
	h, s, _ := panicEnv(t)
	h.mail = newMail(h)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	s.extra = [][2]string{{"c:mail", "/S71-Mail"}, {"c:tb", "/S71-Thunderbird"}}
	s.running["c:mail"], s.auto["c:mail"] = true, true
	mux := http.NewServeMux()
	h.mail.routes(mux)
	h.serviceRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	return h, s, func(body string) (int, string) {
		t.Helper()
		path := "/api/mail/settings"
		if strings.Contains(body, `"on"`) {
			path = "/api/services/mail"
		}
		r := httptest.NewRequest("PUT", path, strings.NewReader(body))
		r.Header.Set("Cookie", rec.Header().Get("Set-Cookie"))
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out struct{ Note, Error string }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out.Note + out.Error
	}
}

func TestMailAppSwitchesContainers(t *testing.T) {
	h, s, put := mailSettings(t)
	want := func(when string, mail, tb bool) {
		t.Helper()
		if s.running["c:mail"] != mail || s.auto["c:mail"] != mail || s.running["c:tb"] != tb || s.auto["c:tb"] != tb {
			t.Fatalf("%s: running %v autostart %v", when, s.running, s.auto)
		}
	}
	const addrs = `"url":"192.168.1.10:8190","public":"https://mail.example.com","openAs":"frame","tbUrl":"192.168.1.10:8191","tbPublic":""`

	code, note := put(`{"app":"thunderbird",` + addrs + `}`)
	if code != 200 || !strings.Contains(note, "Started S71-Thunderbird") || !strings.Contains(note, "Stopped S71-Mail") {
		t.Fatalf("to Thunderbird: %d %q", code, note)
	}
	want("to Thunderbird", false, true)
	st := h.store.Get().Mail
	if st.open() != "http://192.168.1.10:8191" || st.URL != "http://192.168.1.10:8190" || st.Public != "https://mail.example.com" || st.OpenAs != "frame" {
		t.Fatalf("saved %+v", st)
	}

	// Saving again without a change leaves the containers alone, and so does a page from
	// before Thunderbird, which doesn't send its settings.
	n := len(s.calls)
	if code, note = put(`{"app":"thunderbird",` + addrs + `}`); code != 200 || note != "" {
		t.Fatalf("again: %d %q", code, note)
	}
	if code, note = put(`{"url":"192.168.1.10:8190"}`); code != 200 || note != "" {
		t.Fatalf("old page: %d %q", code, note)
	}
	if st = h.store.Get().Mail; st.App != mailThunderbird || st.TbURL == "" || len(s.calls) != n {
		t.Fatalf("old page changed %+v, calls %v", st, s.calls[n:])
	}

	// Off stops both, on starts the chosen one only.
	s.running["c:mail"], s.auto["c:mail"] = true, true
	if code, note = put(`{"on":false}`); code != 200 || !strings.Contains(note, "Stopped S71-Thunderbird") {
		t.Fatalf("off: %d %q", code, note)
	}
	want("off", false, false)
	if code, note = put(`{"on":true}`); code != 200 || !strings.Contains(note, "Started S71-Thunderbird") {
		t.Fatalf("on: %d %q", code, note)
	}
	want("on", false, true)

	if code, note = put(`{"app":"",` + addrs + `}`); code != 200 || !strings.Contains(note, "Started S71-Mail") {
		t.Fatalf("back to S71 Mail: %d %q", code, note)
	}
	want("back", true, false)
	if h.store.Get().Mail.open() != "https://mail.example.com" {
		t.Fatalf("back: opens %s", h.store.Get().Mail.open())
	}
	if code, _ = put(`{"app":"outlook"}`); code != 400 {
		t.Fatalf("unknown app: %d", code)
	}
}

// Without the chosen container the other one keeps running, and the person is told why.
func TestMailAppMissingContainer(t *testing.T) {
	h, s, put := mailSettings(t)
	s.extra = s.extra[:1]
	code, note := put(`{"app":"thunderbird","tbUrl":"192.168.1.10:8191"}`)
	if code != 200 || !strings.Contains(note, "S71-Thunderbird") || !strings.Contains(note, "THUNDERBIRD_CONTAINER") {
		t.Fatalf("missing: %d %q", code, note)
	}
	if !s.running["c:mail"] || h.store.Get().Mail.App != mailThunderbird {
		t.Fatalf("missing: S71 Mail running %v, app %q", s.running["c:mail"], h.store.Get().Mail.App)
	}
	// S71 Mail alone, as before Thunderbird: its missing container is no problem.
	if code, note = put(`{"app":"","url":"192.168.1.10:8190","tbUrl":""}`); code != 200 || !strings.Contains(note, "S71-Mail was already running") || strings.Contains(note, "THUNDERBIRD") {
		t.Fatalf("back: %d %q", code, note)
	}
	if code, note = put(`{"on":false}`); code != 200 || !strings.Contains(note, "Stopped S71-Mail") || strings.Contains(note, "wasn't") {
		t.Fatalf("off: %d %q", code, note)
	}
}

// Settings saved before Thunderbird was a choice still mean S71 Mail.
func TestMailOldState(t *testing.T) {
	var st State
	if err := json.Unmarshal([]byte(`{"mail":{"url":"http://192.168.1.10:8190","openAs":"full","notifyKey":"ab"}}`), &st); err != nil {
		t.Fatal(err)
	}
	if m := st.Mail; m.App != "" || m.addr() != "http://192.168.1.10:8190" || m.open() != m.URL || m.OpenAs != "full" || m.NotifyKey != "ab" {
		t.Fatalf("%+v", m)
	}
}
