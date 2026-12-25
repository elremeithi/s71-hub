package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMailContainerFollowsSwitch(t *testing.T) {
	h, s, _ := panicEnv(t)
	h.mail = newMail(h)
	s.extra = [][2]string{{"c:fm", "/S71-Fastmail"}}
	s.running["c:fm"], s.auto["c:fm"] = true, true

	note, err := h.mail.setContainers(context.Background(), false)
	if err != nil || !strings.Contains(note, "Stopped S71-Fastmail") {
		t.Fatalf("off: %q %v", note, err)
	}
	if s.running["c:fm"] || s.auto["c:fm"] || !slices.Contains(s.calls, "stop c:fm") {
		t.Fatalf("off: running %v autostart %v calls %v", s.running["c:fm"], s.auto["c:fm"], s.calls)
	}
	if s.auto["c:plex"] != true || !s.running["c:plex"] {
		t.Fatal("other containers changed")
	}
	if note, err = h.mail.setContainers(context.Background(), false); err != nil || !strings.Contains(note, "already stopped") {
		t.Fatalf("off again: %q %v", note, err)
	}
	if note, err = h.mail.setContainers(context.Background(), true); err != nil || !s.running["c:fm"] || !s.auto["c:fm"] {
		t.Fatalf("on: %q %v", note, err)
	}

	s.extra = nil
	if _, err = h.mail.setContainers(context.Background(), true); err == nil || !strings.Contains(err.Error(), "FASTMAIL_CONTAINER") {
		t.Fatalf("missing container: %v", err)
	}
}

// mailSettings is a hub with the two mail containers and the settings route.
func mailSettings(t *testing.T) (*Hub, *panicServer, func(body string) (int, string)) {
	h, s, call := mailCalls(t)
	return h, s, func(body string) (int, string) {
		t.Helper()
		path := "/api/mail/settings"
		if strings.Contains(body, `"on"`) {
			path = "/api/services/mail"
		}
		if id, rest, ok := strings.Cut(body, " "); ok && strings.HasPrefix(rest, `{"on"`) { // one mail app's own switch
			path, body = "/api/services/"+id, rest
		}
		code, out := call("PUT", path, body)
		note, _ := out["note"].(string)
		problem, _ := out["error"].(string)
		return code, note + problem
	}
}

func mailCalls(t *testing.T) (*Hub, *panicServer, func(method, path, body string) (int, map[string]any)) {
	h, s, _ := panicEnv(t)
	h.mail = newMail(h)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	s.extra = [][2]string{{"c:fm", "/S71-Fastmail"}, {"c:tb", "/S71-Thunderbird"}}
	s.running["c:fm"], s.auto["c:fm"] = true, true
	mux := http.NewServeMux()
	h.mail.routes(mux)
	h.serviceRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	return h, s, func(method, path, body string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Cookie", rec.Header().Get("Set-Cookie"))
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
}

func TestMailAppSwitchesContainers(t *testing.T) {
	h, s, put := mailSettings(t)
	want := func(when string, fm, tb bool) {
		t.Helper()
		if s.running["c:fm"] != fm || s.auto["c:fm"] != fm || s.running["c:tb"] != tb || s.auto["c:tb"] != tb {
			t.Fatalf("%s: running %v autostart %v", when, s.running, s.auto)
		}
	}
	const addrs = `"fmUrl":"192.168.1.10:8193","fmPublic":"fastmail.example.com","openAs":"frame","tbUrl":"192.168.1.10:8191","tbPublic":""`

	code, note := put(`{"app":"thunderbird",` + addrs + `}`)
	if code != 200 || note != "Started S71-Thunderbird. Stopped S71-Fastmail; it stays off, also after a restart of the server" {
		t.Fatalf("to Thunderbird: %d %q", code, note)
	}
	want("to Thunderbird", false, true)
	st := h.store.Get().Mail
	if st.open() != "http://192.168.1.10:8191" || st.FmURL != "http://192.168.1.10:8193" || st.FmPublic != "http://fastmail.example.com" || st.OpenAs != "frame" {
		t.Fatalf("saved %+v", st)
	}

	// Saving again without a change leaves the containers alone, and so does a save that names
	// no app and no addresses.
	n := len(s.calls)
	if code, note = put(`{"app":"thunderbird",` + addrs + `}`); code != 200 || note != "" {
		t.Fatalf("again: %d %q", code, note)
	}
	if code, note = put(`{"openAs":"frame"}`); code != 200 || note != "" || h.store.Get().Mail != st || len(s.calls) != n {
		t.Fatalf("a part: %d %q %+v, calls %v", code, note, h.store.Get().Mail, s.calls[n:])
	}

	// Off stops both, on starts the chosen one only.
	s.running["c:fm"], s.auto["c:fm"] = true, true
	if code, note = put(`{"on":false}`); code != 200 || !strings.Contains(note, "Stopped S71-Thunderbird") {
		t.Fatalf("off: %d %q", code, note)
	}
	want("off", false, false)
	if code, note = put(`{"on":true}`); code != 200 || !strings.Contains(note, "Started S71-Thunderbird") {
		t.Fatalf("on: %d %q", code, note)
	}
	want("on", false, true)

	if code, note = put(`{"app":"fastmail",` + addrs + `}`); code != 200 || !strings.Contains(note, "Started S71-Fastmail") {
		t.Fatalf("back to Fastmail: %d %q", code, note)
	}
	want("back", true, false)
	if h.store.Get().Mail.addr() != "http://192.168.1.10:8193" || h.store.Get().Mail.open() != "http://fastmail.example.com" {
		t.Fatalf("back: opens %s", h.store.Get().Mail.open())
	}
	for _, bad := range []string{`{"app":"outlook"}`, `{"app":""}`, `{"fmUrl":"ftp://192.168.1.10"}`, `{"openAs":"tab"}`} {
		if code, _ = put(bad); code != 400 || h.store.Get().Mail.app() != mailFastmail {
			t.Fatalf("%s: %d", bad, code)
		}
	}
}

// Without the chosen container the other one keeps running, and the person is told why.
func TestMailAppMissingContainer(t *testing.T) {
	h, s, put := mailSettings(t)
	s.extra = s.extra[:1]
	code, note := put(`{"app":"thunderbird","fmUrl":"192.168.1.10:8193","tbUrl":"192.168.1.10:8191"}`)
	if code != 200 || !strings.Contains(note, "S71-Thunderbird") || !strings.Contains(note, "THUNDERBIRD_CONTAINER") {
		t.Fatalf("missing: %d %q", code, note)
	}
	if !s.running["c:fm"] || h.store.Get().Mail.app() != mailThunderbird {
		t.Fatalf("missing: Fastmail running %v, app %q", s.running["c:fm"], h.store.Get().Mail.App)
	}
	// Fastmail alone: the other one's missing container is no problem, and isn't mentioned.
	if code, note = put(`{"app":"fastmail","tbUrl":""}`); code != 200 || note != "S71-Fastmail was already running" {
		t.Fatalf("back: %d %q", code, note)
	}
	if code, note = put(`{"on":false}`); code != 200 || note != "Stopped S71-Fastmail; it stays off, also after a restart of the server" {
		t.Fatalf("off: %d %q", code, note)
	}
	if code, note = put(`{"on":true}`); code != 200 || note != "Started S71-Fastmail" {
		t.Fatalf("on: %d %q", code, note)
	}
}

// Each mail app has a switch: one runs at a time, and with both off Mail isn't in the hub at all.
func TestMailAppsHaveSwitches(t *testing.T) {
	h, s, put := mailSettings(t)
	if code, _ := put(`{"app":"fastmail","fmUrl":"192.168.1.10:8193","tbUrl":"192.168.1.10:8191","openAs":"frame"}`); code != 200 {
		t.Fatal("settings")
	}
	// on: which switch shows on; the containers must agree, and Mail is in the hub with either.
	want := func(when, on string) {
		t.Helper()
		for _, v := range h.services() {
			if v.ID == "mail" {
				t.Fatalf("%s: Mail still has a row of its own", when)
			}
			if isMail(v.ID) && (v.On != (v.ID == on) || v.Locked) {
				t.Fatalf("%s: row %+v", when, v)
			}
		}
		for c, id := range map[string]string{"c:tb": "thunderbird", "c:fm": "fastmail"} {
			if s.running[c] != (id == on) || s.auto[c] != (id == on) {
				t.Fatalf("%s: running %v autostart %v", when, s.running, s.auto)
			}
		}
		if h.mail.Enabled() != (on != "") {
			t.Fatalf("%s: Mail in the hub: %v", when, h.mail.Enabled())
		}
	}
	want("before", "fastmail")
	for _, x := range []struct{ do, on, note string }{
		{`thunderbird {"on":true}`, "thunderbird", "Started S71-Thunderbird. Stopped S71-Fastmail"},
		{`fastmail {"on":false}`, "thunderbird", "already running"}, // off already: Thunderbird stays
		{`thunderbird {"on":false}`, "", "Stopped S71-Thunderbird"},
		{`thunderbird {"on":false}`, "", "already stopped"},
		{`fastmail {"on":true}`, "fastmail", "Started S71-Fastmail"},
		{`thunderbird {"on":false}`, "fastmail", "already running"},
		{`fastmail {"on":false}`, "", "Stopped S71-Fastmail"},
	} {
		if code, note := put(x.do); code != 200 || !strings.Contains(note, x.note) {
			t.Fatalf("%s: %d %q", x.do, code, note)
		}
		want(x.do, x.on)
	}
	if st := h.store.Get().Mail; st.FmURL == "" || st.TbURL == "" || st.OpenAs != "frame" {
		t.Fatalf("switching off lost the settings: %+v", st)
	}
	if code, _ := put(`{"app":"thunderbird"}`); code != 404 {
		t.Fatalf("Mail's settings answer %d while it's off", code)
	}
	if code, _ := put(`s71mail {"on":true}`); code != 404 || h.mail.Enabled() {
		t.Fatalf("a mail app that's gone: %d", code)
	}

	t.Setenv("ENABLE_MAIL", "false")
	if code, msg := put(`thunderbird {"on":true}`); code != 409 || !strings.Contains(msg, "ENABLE_MAIL") || h.store.Get().Mail.app() != mailFastmail {
		t.Fatalf("locked: %d %q", code, msg)
	}
	for _, v := range h.services() {
		if isMail(v.ID) && (!v.Locked || v.On || v.Env != "ENABLE_MAIL") {
			t.Fatalf("locked row: %+v", v)
		}
	}
}

// Mail that was never set up can be switched off without a word about containers, and switched
// on with a hint where to set it up.
func TestMailSwitchBeforeSetup(t *testing.T) {
	_, s, put := mailSettings(t)
	s.extra = nil
	if code, note := put(`fastmail {"on":false}`); code != 200 || note != "" {
		t.Fatalf("off: %d %q", code, note)
	}
	if code, note := put(`thunderbird {"on":true}`); code != 200 || !strings.HasPrefix(note, "Now set it up") {
		t.Fatalf("on: %d %q", code, note)
	}
}

// The first address given for an app starts its container: it was usually only just added.
func TestMailFirstAddress(t *testing.T) {
	_, s, put := mailSettings(t)
	s.running["c:fm"], s.auto["c:fm"] = false, false
	if code, note := put(`{"fmUrl":"192.168.1.10:8193"}`); code != 200 || note != "Started S71-Fastmail" || !s.auto["c:fm"] {
		t.Fatalf("%d %q", code, note)
	}
}

// Settings from when S71 Mail was a choice: Mail is Fastmail then, what belonged to S71 Mail is
// dropped with the next save, and the two others' addresses stay.
func TestMailOldState(t *testing.T) {
	var st State
	if err := json.Unmarshal([]byte(`{"mail":{"url":"http://192.168.1.10:8190","public":"https://mail.example.com","openAs":"full","notifyKey":"ab","newMail":true,"tbUrl":"http://192.168.1.10:8191"}}`), &st); err != nil {
		t.Fatal(err)
	}
	if m := st.Mail; m.app() != mailFastmail || m.addr() != "" || m.open() != "" || m.OpenAs != "full" || m.TbURL != "http://192.168.1.10:8191" {
		t.Fatalf("%+v", m)
	}
	b, _ := json.Marshal(st.Mail)
	if string(b) != `{"tbUrl":"http://192.168.1.10:8191","openAs":"full"}` {
		t.Fatalf("saved as %s", b)
	}
}

// box answers as one of the mail containers does.
func mailBox(t *testing.T, app string, frames string) (at string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'self' "+frames)
		if r.URL.Path == "/api/version" {
			_ = json.NewEncoder(w).Encode(map[string]string{"app": app, "version": "153.0"})
		}
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

// RaidPilot finds the container by itself: no address to type.
func TestMailFindsItsContainer(t *testing.T) {
	h, s, call := mailCalls(t)
	s.extra = nil
	if code, out := call("GET", "/api/mail/find", ""); code != 200 || out["container"] != nil || out["problem"] != nil {
		t.Fatalf("not added yet: %d %v", code, out)
	}
	if code, out := call("POST", "/api/mail/use", ""); code != 409 || !strings.Contains(out["error"].(string), "S71-Fastmail") {
		t.Fatalf("not added yet: %d %v", code, out)
	}

	// added, and stopped: one press starts it, waits for it and saves its address
	s.extra = [][2]string{{"c:fm", "/S71-Fastmail"}, {"c:tb", "/S71-Thunderbird"}}
	s.running["c:fm"], s.running["c:tb"] = false, true
	s.at = map[string]string{"c:fm": mailBox(t, "fastmail", "http://192.168.1.10:8080 https://hub.example.com")}
	_, out := call("GET", "/api/mail/find", "")
	if c := out["container"].(map[string]any); c["name"] != "S71-Fastmail" || c["running"] != false {
		t.Fatalf("stopped: %v", out)
	}
	if code, out := call("POST", "/api/mail/use", ""); code != 200 {
		t.Fatalf("use: %d %v", code, out)
	}
	if st := h.store.Get().Mail; st.FmURL != "http://"+s.at["c:fm"] || st.app() != mailFastmail || !s.running["c:fm"] || s.running["c:tb"] {
		t.Fatalf("saved %+v, running %v", st, s.running)
	}
	_, out = call("GET", "/api/mail", "")
	if out["up"] != true || out["version"] != "153.0" || !slices.Equal(anyStrings(out["frames"]), []string{"http://192.168.1.10:8080", "https://hub.example.com"}) {
		t.Fatalf("then: %v", out)
	}

	// another program at its address isn't taken for it, and one that doesn't answer isn't saved
	_ = h.store.Update(func(st *State) error { st.Mail.FmURL = ""; return nil })
	s.at["c:fm"] = mailBox(t, "thunderbird", "")
	if code, out := call("POST", "/api/mail/use", ""); code != 409 || !strings.Contains(out["error"].(string), "something else") || h.store.Get().Mail.FmURL != "" {
		t.Fatalf("something else: %d %v", code, out)
	}
	s.at["c:fm"] = "127.0.0.1:1"
	short, stop := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer stop()
	if _, err := h.mail.use(short, mailFastmail); err == nil || !strings.Contains(err.Error(), "doesn't answer") || h.store.Get().Mail.FmURL != "" {
		t.Fatalf("no answer: %v", err)
	}

	// no way to ask Unraid: the page says so, and the address can be typed
	h.guard.key = ""
	if code, out := call("GET", "/api/mail/find", ""); code != 200 || out["problem"] == nil {
		t.Fatalf("without Unraid: %d %v", code, out)
	}
}

func anyStrings(v any) (out []string) {
	l, _ := v.([]any)
	for _, x := range l {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// The page's command puts the template on the server with the hub's address in the right field: tried
// with the templates themselves.
func TestCompanionCommand(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node here")
	}
	js, _ := webFS.ReadFile("web/assets/hub.js")
	src := string(js)
	from := strings.Index(src, "const boxCommand = ")
	fn := src[from : from+strings.Index(src[from:], "\n};\n")+4]
	for _, x := range [][3]string{{"fastmail", "S71-Fastmail", "FM_FRAME_ANCESTORS"}, {"thunderbird", "S71-Thunderbird", "TB_FRAME_ANCESTORS"}, {"browser", "S71-Browser", "IB_FRAME_ANCESTORS"}} {
		tpl := filepath.Join("..", x[0], "s71-"+x[0]+".xml")
		before, err := os.ReadFile(tpl)
		if err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(node, "-e", `const location = { origin: "https://hub.example.com" };`+fn+`process.stdout.write(boxCommand(...process.argv.slice(1)))`, x[0], x[1], x[2], "http://192.168.1.10:8080").Output()
		if err != nil {
			t.Fatal(err)
		}
		cmd := string(out)
		if !strings.Contains(cmd, "/main/"+x[0]+"/s71-"+x[0]+".xml)") || !strings.Contains(cmd, "/templates-user/my-"+x[1]+".xml;") {
			t.Fatalf("%s: %s", x[0], cmd)
		}
		to := filepath.Join(t.TempDir(), "my.xml")
		cmd = strings.Replace(cmd, "/boot/config/plugins/dockerMan/templates-user/my-"+x[1]+".xml", to, 1)
		cmd = "curl() { cat " + tpl + "; }; " + cmd
		if out, err := exec.Command("bash", "-c", cmd).CombinedOutput(); err != nil || string(out) != "Done\n" {
			t.Fatalf("%s: %v %s", x[0], err, out)
		}
		after, _ := os.ReadFile(to)
		var a, b struct {
			Config []struct {
				Target string `xml:",attr"`
				Value  string `xml:",chardata"`
			}
		}
		if xml.Unmarshal(before, &b) != nil || xml.Unmarshal(after, &a) != nil || len(a.Config) != len(b.Config) {
			t.Fatalf("%s: the template broke:\n%s", x[0], after)
		}
		for i, c := range a.Config {
			want := b.Config[i].Value
			if c.Target == x[2] {
				want = "https://hub.example.com http://192.168.1.10:8080"
			}
			if c.Value != want {
				t.Errorf("%s, %s: %q, want %q", x[0], c.Target, c.Value, want)
			}
		}
		if out, _ := exec.Command("bash", "-c", cmd).CombinedOutput(); string(out) != "It is there already\n" {
			t.Errorf("%s again: %s", x[0], out)
		}
	}
}
