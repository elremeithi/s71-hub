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

// mailSettings is a hub with the three mail containers and the settings route.
func mailSettings(t *testing.T) (*Hub, *panicServer, func(body string) (int, string)) {
	h, s, _ := panicEnv(t)
	h.mail = newMail(h)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	s.extra = [][2]string{{"c:mail", "/S71-Mail"}, {"c:tb", "/S71-Thunderbird"}, {"c:fm", "/S71-Fastmail"}}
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
		if id, rest, ok := strings.Cut(body, " "); ok && strings.HasPrefix(rest, `{"on"`) { // one mail app's own switch
			path, body = "/api/services/"+id, rest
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

	// Off stops them all, on starts the chosen one only.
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

// Each mail app has a switch: one runs at a time, and with both off Mail isn't in the hub at all.
func TestMailAppsHaveSwitches(t *testing.T) {
	h, s, put := mailSettings(t)
	if code, _ := put(`{"app":"","url":"192.168.1.10:8190","tbUrl":"192.168.1.10:8191","openAs":"frame"}`); code != 200 {
		t.Fatal("settings")
	}
	// on: which switch shows on; the containers must agree, and Mail is in the hub with either.
	want := func(when, on string) {
		t.Helper()
		for _, v := range h.services() {
			if v.ID == "mail" {
				t.Fatalf("%s: Mail still has a row of its own", when)
			}
			if _, ok := mailService(v.ID); ok && (v.On != (v.ID == on) || v.Locked) {
				t.Fatalf("%s: row %+v", when, v)
			}
		}
		for c, id := range map[string]string{"c:mail": "s71mail", "c:tb": "thunderbird", "c:fm": "fastmail"} {
			if s.running[c] != (id == on) || s.auto[c] != (id == on) {
				t.Fatalf("%s: running %v autostart %v", when, s.running, s.auto)
			}
		}
		if h.mail.Enabled() != (on != "") {
			t.Fatalf("%s: Mail in the hub: %v", when, h.mail.Enabled())
		}
	}
	want("before", "s71mail")
	for _, x := range []struct{ do, on, note string }{
		{`thunderbird {"on":true}`, "thunderbird", "Started S71-Thunderbird"},
		{`s71mail {"on":false}`, "thunderbird", "already running"}, // off already: Thunderbird stays
		{`thunderbird {"on":false}`, "", "Stopped S71-Thunderbird"},
		{`thunderbird {"on":false}`, "", "already stopped"},
		{`fastmail {"on":true}`, "fastmail", "Started S71-Fastmail"},
		{`thunderbird {"on":false}`, "fastmail", "already running"},
		{`thunderbird {"on":true}`, "thunderbird", "Started S71-Thunderbird. Stopped S71-Fastmail"},
		{`s71mail {"on":true}`, "s71mail", "Started S71-Mail"},
		{`s71mail {"on":false}`, "", "Stopped S71-Mail"},
	} {
		if code, note := put(x.do); code != 200 || !strings.Contains(note, x.note) {
			t.Fatalf("%s: %d %q", x.do, code, note)
		}
		want(x.do, x.on)
	}
	if st := h.store.Get().Mail; st.URL == "" || st.TbURL == "" || st.OpenAs != "frame" {
		t.Fatalf("switching off lost the settings: %+v", st)
	}
	if code, _ := put(`{"app":"thunderbird"}`); code != 404 {
		t.Fatalf("Mail's settings answer %d while it's off", code)
	}

	t.Setenv("ENABLE_MAIL", "false")
	if code, msg := put(`thunderbird {"on":true}`); code != 409 || !strings.Contains(msg, "ENABLE_MAIL") || h.store.Get().Mail.App != "" {
		t.Fatalf("locked: %d %q", code, msg)
	}
	for _, v := range h.services() {
		if _, ok := mailService(v.ID); ok && (!v.Locked || v.On || v.Env != "ENABLE_MAIL") {
			t.Fatalf("locked row: %+v", v)
		}
	}
}

// Mail that was never set up can be switched off without a word about containers, and switched
// on with a hint where to set it up.
func TestMailSwitchBeforeSetup(t *testing.T) {
	_, s, put := mailSettings(t)
	s.extra = nil
	if code, note := put(`s71mail {"on":false}`); code != 200 || note != "" {
		t.Fatalf("off: %d %q", code, note)
	}
	if code, note := put(`thunderbird {"on":true}`); code != 200 || !strings.HasPrefix(note, "Now set it up") {
		t.Fatalf("on: %d %q", code, note)
	}
}

// Fastmail as the mail app: its own addresses, its container runs alone, and the others' settings stay.
func TestMailFastmail(t *testing.T) {
	h, s, put := mailSettings(t)
	if code, _ := put(`{"app":"thunderbird","url":"192.168.1.10:8190","tbUrl":"192.168.1.10:8191"}`); code != 200 {
		t.Fatal("settings")
	}
	// A page from before Fastmail, or one that only sends its own part, leaves the rest alone.
	code, note := put(`{"app":"fastmail","url":"192.168.1.10:8190","fmUrl":"192.168.1.10:8193","fmPublic":"fastmail.example.com"}`)
	if code != 200 || note != "Started S71-Fastmail. Stopped S71-Thunderbird; it stays off, also after a restart of the server" {
		t.Fatalf("to Fastmail: %d %q", code, note)
	}
	if !s.running["c:fm"] || !s.auto["c:fm"] || s.running["c:mail"] || s.running["c:tb"] {
		t.Fatalf("to Fastmail: running %v", s.running)
	}
	st := h.store.Get().Mail
	if st.addr() != "http://192.168.1.10:8193" || st.open() != "http://fastmail.example.com" || st.TbURL != "http://192.168.1.10:8191" || st.URL != "http://192.168.1.10:8190" {
		t.Fatalf("saved %+v", st)
	}
	if code, note = put(`{"url":"192.168.1.10:8190","tbUrl":"192.168.1.10:8191"}`); code != 200 || note != "" || h.store.Get().Mail != st {
		t.Fatalf("old page: %d %q %+v", code, note, h.store.Get().Mail)
	}
	if code, _ = put(`{"app":"fastmail","fmUrl":"ftp://192.168.1.10"}`); code != 400 {
		t.Fatalf("bad address: %d", code)
	}

	// Without its container the other one keeps running, and the person is told what is missing.
	if code, _ = put(`{"app":"thunderbird"}`); code != 200 || !s.running["c:tb"] || s.running["c:fm"] {
		t.Fatalf("back: %v", s.running)
	}
	s.extra = s.extra[:2]
	code, note = put(`{"app":"fastmail","fmUrl":""}`)
	if code != 200 || !strings.Contains(note, "S71-Fastmail") || !strings.Contains(note, "FASTMAIL_CONTAINER") || !s.running["c:tb"] {
		t.Fatalf("missing: %d %q %v", code, note, s.running)
	}
}

// Someone who never chose Fastmail doesn't hear of its container.
func TestMailWithoutFastmail(t *testing.T) {
	_, s, put := mailSettings(t)
	s.extra = s.extra[:2]
	for _, x := range [][2]string{
		{`{"app":"thunderbird","url":"192.168.1.10:8190","tbUrl":"192.168.1.10:8191"}`, "Started S71-Thunderbird. Stopped S71-Mail; it stays off, also after a restart of the server"},
		{`{"on":false}`, "Stopped S71-Thunderbird; it stays off, also after a restart of the server"},
		{`{"on":true}`, "Started S71-Thunderbird"},
	} {
		if code, note := put(x[0]); code != 200 || note != x[1] {
			t.Fatalf("%s: %d %q", x[0], code, note)
		}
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
