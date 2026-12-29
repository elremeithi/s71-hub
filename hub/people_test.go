package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const pplPass = "a long enough one"

// pplEnv is a whole hub, all its routes behind what tells people apart, and the owner's cookie.
func pplEnv(t *testing.T) (*Hub, http.Handler, *http.Cookie) {
	t.Helper()
	h, _, _, _, _ := approvalEnv(t)
	return pplHub(t, h)
}

func pplHub(t *testing.T, h *Hub) (*Hub, http.Handler, *http.Cookie) {
	t.Helper()
	dir := h.cfg.ConfigDir
	if err := os.MkdirAll(filepath.Join(dir, "hub"), 0o700); err != nil {
		t.Fatal(err)
	}
	h.store.path = filepath.Join(dir, "hub", "state.json") // where it is outside tests, for the backups
	if h.firewall == nil {
		h.firewall = newFirewall(h.store, t.TempDir())
	}
	if h.panic == nil {
		h.panic = newPanic(h, filepath.Join(dir, "panic"))
	}
	if h.clip == nil {
		h.clip = newClipboard(h)
	}
	if h.approvals == nil {
		h.approvals = newApprovals(h)
	}
	setApprovals(h, ApprovalSettings{SignIns: "off", Timeout: 10})
	h.dialdeck = newDialDeck(h)
	h.sampler = newSampler()
	h.backups = newBackups(h)
	h.status = newStatusPage(h, filepath.Join(dir, "status.csv"))
	h.ai = newAssistant(h, dir)
	h.logins = newLogins(h)
	h.gateway = newGateway(h)
	h.oidc = newOIDC(h)
	h.relay = newRelayClient(h)
	h.people = newPeople(h)
	h.smb = newSMBWatch(h, filepath.Join(dir, "smb-devices.json"))
	h.privacy = newPhonePrivacy(h, dir)
	h.transfers = newTransfers(h, filepath.Join(dir, "transfers.json"))
	h.check = newNightCheck(h)
	mux := h.routes()
	h.people.Apply()
	t.Cleanup(func() {
		h.people.Close()
		h.auth.mu.Lock()
		h.auth.dirty = false // the list is saved every 5 seconds, and the folder is about to go
		h.auth.mu.Unlock()
	})
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	return h, mux, rec.Result().Cookies()[0]
}

type pplCase struct {
	t   *testing.T
	mux http.Handler
}

// do asks as whoever the cookie belongs to.
func (c pplCase) do(cookie *http.Cookie, method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	w, out := loginDo(c.t, c.mux, loginCall{method: method, path: path, body: body, cookie: cookie, ip: "192.168.1.30"})
	return w.Code, out
}

// invite adds somebody and gives the key of their link.
func (c pplCase) invite(owner *http.Cookie, user string, may ...string) (id, key string) {
	c.t.Helper()
	code, out := c.do(owner, "POST", "/api/people", map[string]any{"user": user, "name": strings.ToUpper(user[:1]) + user[1:], "may": may, "code": "testpass123"})
	if code != 200 {
		c.t.Fatalf("adding %s: %d %v", user, code, out)
	}
	link := out["link"].(string)
	_, key, _ = strings.Cut(link, "/join#")
	if len(key) != 32 || !strings.Contains(out["qr"].(string), "<svg") {
		c.t.Fatalf("link %q", link)
	}
	return out["id"].(string), key
}

// join uses a link and gives the cookie of the new sign-in.
func (c pplCase) join(key, pass string) *http.Cookie {
	c.t.Helper()
	w, _ := loginDo(c.t, c.mux, loginCall{method: "POST", path: "/api/join", body: map[string]any{"key": key, "password": pass}, ip: "192.168.1.30"})
	if w.Code != 200 {
		c.t.Fatalf("join: %d %s", w.Code, w.Body)
	}
	return w.Result().Cookies()[0]
}

func (c pplCase) login(user, pass, code string) (int, map[string]any, *http.Cookie) {
	c.t.Helper()
	w, out := loginDo(c.t, c.mux, loginCall{method: "POST", path: "/api/login", body: map[string]any{"user": user, "password": pass, "code": code}, ip: "192.168.1.31"})
	if ck := w.Result().Cookies(); len(ck) > 0 {
		return w.Code, out, ck[0]
	}
	return w.Code, out, nil
}

// hubPaths are all the hub's addresses, read from the program itself, so that a new one is tested too.
func hubPaths(t *testing.T) [][2]string {
	t.Helper()
	files, _ := filepath.Glob("*.go")
	re := regexp.MustCompile(`\.Handle(?:Func)?\("(?:([A-Z]+) )?(/[^"]*)"`)
	hole := regexp.MustCompile(`\{[^}]*\}`)
	var out [][2]string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "drop_guest.go" { // the guests' page has an address of its own
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			p := strings.ReplaceAll(m[2], "{$}", "")
			p = hole.ReplaceAllString(p, "x")
			method := m[1]
			if method == "" {
				method = "GET"
			}
			out = append(out, [2]string{method, p})
		}
	}
	if len(out) < 250 {
		t.Fatalf("only %d addresses found", len(out))
	}
	return out
}

// Nothing is open to a person but what the owner opened, whatever address they try.
func TestPeopleReachOnlyWhatsOpen(t *testing.T) {
	t.Setenv("SHELF_ROOT", t.TempDir())
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	_, key := c.invite(owner, "sara")
	sara := c.join(key, pplPass)
	o := h.people.byUser("sara")

	own := regexp.MustCompile(`^/$|^/login$|^/api/(me|menu|search|phone-sync|phone-pair|sessions(/x)?|account(/.*)?|passkeys(/.*)?|login/(settings|trust|requests(/.*)?|scan|look|inspect.*)|approvals|share/targets|logout|app/logout|downloads(/x)?|pieces/)$|^/assets/transfer.js$`)
	tried := 0
	for _, mp := range hubPaths(t) {
		method, path := mp[0], mp[1]
		r := httptest.NewRequest(method, path, nil)
		if _, pat := everybodys.Handler(r); pat != "" {
			continue
		}
		if p, device := h.people.device(r); device && p == nil {
			continue // their devices have passwords of their own
		}
		if _, pat := o.own.Handler(r); pat != "" {
			if !own.MatchString(path) {
				t.Errorf("%s %s is one of their own pages: is it meant to be?", method, path)
			}
			continue
		}
		w, _ := loginDo(t, mux, loginCall{method: method, path: path, cookie: sara, ip: "192.168.1.30"})
		if w.Code != 403 || !strings.Contains(w.Body.String(), "ask the owner") {
			t.Errorf("%s %s gave %d %.80s", method, path, w.Code, w.Body)
		}
		tried++
	}
	if tried < 200 {
		t.Fatalf("only %d addresses tried", tried)
	}
	// with everything opened that can be, the rest of the hub stays shut
	code, out := c.do(owner, "PUT", "/api/people/"+o.person, map[string]any{"may": []string{"clip", "shelf", "flowchat", "office", "arrdeck", "torrents", "links", "podcasts", "timeline", "dialdeck", "calendars"}, "code": "testpass123"})
	if code != 200 {
		t.Fatalf("opening: %d %v", code, out)
	}
	for _, p := range []string{"/api/people", "/api/guides", "/api/transfers", "/api/server", "/api/backups", "/api/firewall", "/api/logs", "/api/ai", "/api/panic", "/api/pihole", "/api/nginx", "/api/nginx/history", "/api/containers", "/api/vaultwarden", "/api/vaultwarden/old", "/api/checkup", "/api/checkup/x", "/api/torrents/settings", "/api/pctools", "/api/phoneapps", "/api/phoneprivacy", "/api/drop", "/api/immich",
		"/api/arrdeck", "/api/activity", "/api/public", "/api/gateway", "/api/services", "/app/raidpilot/", "/app/arrdeck/api/arrdeck/backup-files", "/app/syncking/", "/app/fastdav/", "/app/calendars/"} {
		if code, out := c.do(sara, "GET", p, nil); code != 403 {
			t.Errorf("%s with everything open: %d %v", p, code, out)
		}
	}
	if code, _ := c.do(sara, "GET", "/api/links", nil); code != 200 {
		t.Errorf("links weren't opened: %d", code)
	}
	if code, _ := c.do(sara, "POST", "/api/services/links", map[string]any{"on": false}); code == 200 {
		t.Error("a person switched off a service")
	}
	if code, _ := c.do(sara, "POST", "/api/office/install", nil); code != 403 {
		t.Errorf("a person can install the office apps: %d", code)
	}
	// what's the owner's inside the services that were opened
	for _, x := range [][3]any{
		{"PUT", "/api/dialdeck", map[string]any{"storage": "webdav", "davUrl": "http://192.168.1.1/"}},
		{"PUT", "/api/timeline/names/countries", map[string]any{"countries": []string{"AE"}}},
		{"PUT", "/api/login/settings", map[string]any{"device": false}},
	} {
		if code, out := c.do(sara, x[0].(string), x[1].(string), x[2]); code != 403 {
			t.Errorf("%s %s: %d %v", x[0], x[1], code, out)
		}
	}
	_, _ = c.do(sara, "PUT", "/api/links/settings", map[string]any{"host": "go.example.com", "public": true})
	if h.store.Get().Links.Host != "" || o.store.Get().Links.Host != "" {
		t.Error("a person set the short domain")
	}
	// a page says it in words, with a way back
	r := httptest.NewRequest("GET", "/app/syncking/", nil)
	r.Header.Set("Accept", "text/html")
	r.AddCookie(sara)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "Not open to you") {
		t.Errorf("page: %d %.120s", w.Code, w.Body)
	}
}

func TestPeopleKeepTheirDataApart(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	all := []string{"clip", "links", "podcasts", "timeline", "dialdeck"}
	_, k1 := c.invite(owner, "sara", all...)
	_, k2 := c.invite(owner, "omar", all...)
	who := map[string]*http.Cookie{"owner": owner, "sara": c.join(k1, pplPass), "omar": c.join(k2, pplPass)}
	for n, ck := range who {
		if code, out := c.do(ck, "POST", "/api/links", map[string]any{"target": "https://example.com/" + n, "slug": "of-" + n}); code != 200 {
			t.Fatalf("%s: %d %v", n, code, out)
		}
		if code, out := c.do(ck, "POST", "/api/clip", map[string]any{"text": "copied by " + n}); code != 200 {
			t.Fatalf("%s: %d %v", n, code, out)
		}
	}
	for n, ck := range who {
		for _, p := range []string{"/api/links", "/api/clip"} {
			_, out := c.do(ck, "GET", p, nil)
			b, _ := json.Marshal(out)
			for m := range who {
				if strings.Contains(string(b), "of-"+m) || strings.Contains(string(b), "copied by "+m) {
					if m != n {
						t.Errorf("%s sees what %s has in %s", n, m, p)
					}
				} else if m == n {
					t.Errorf("%s doesn't see their own in %s: %s", n, p, b)
				}
			}
		}
		_, me := c.do(ck, "GET", "/api/me", nil)
		if want := map[string]string{"owner": "admin", "sara": "sara", "omar": "omar"}[n]; me["user"] != want || (me["person"] == true) != (n != "owner") {
			t.Errorf("%s is %v, person %v", n, me["user"], me["person"])
		}
	}
	// one name for one link, whoever made it; and everybody's links work for a visitor
	if code, _ := c.do(who["omar"], "POST", "/api/links", map[string]any{"target": "https://example.com/", "slug": "of-sara"}); code == 200 {
		t.Error("a link's name was given twice")
	}
	for n := range who {
		w, _ := loginDo(t, mux, loginCall{method: "GET", path: "/s/of-" + n, ip: "203.0.113.9"})
		if w.Code != 302 || w.Header().Get("Location") != "https://example.com/"+n {
			t.Errorf("the link of %s: %d %s", n, w.Code, w.Header().Get("Location"))
		}
	}
	// their files lie in a folder of their own
	for _, u := range []string{"sara", "omar"} {
		o := h.people.byUser(u)
		if _, err := os.Stat(filepath.Join(h.people.root(), o.person, "links", "links.json")); err != nil {
			t.Error(err)
		}
	}
	// signed-in devices: each sees and ends only their own
	_, out := c.do(who["sara"], "GET", "/api/sessions", nil)
	mine := out["sessions"].([]any)
	if len(mine) != 1 {
		t.Fatalf("sara sees %d devices", len(mine))
	}
	_, out = c.do(owner, "GET", "/api/sessions", nil)
	for _, s := range out["sessions"].([]any) {
		if id := s.(map[string]any)["id"].(string); id == mine[0].(map[string]any)["id"] {
			t.Error("the owner's list has sara's device")
		} else {
			_, _ = c.do(who["sara"], "DELETE", "/api/sessions/"+id, nil)
		}
	}
	if code, _ := c.do(owner, "GET", "/api/me", nil); code != 200 {
		t.Error("sara signed the owner out")
	}
}

func TestPeopleInvitation(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	// adding somebody takes the code, and a name that can be used
	for _, x := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{"user": "sara", "code": "wrong"}, 403},
		{map[string]any{"user": "Admin", "code": "testpass123"}, 409},
		{map[string]any{"user": "a b", "code": "testpass123"}, 400},
		{map[string]any{"user": "../x", "code": "testpass123"}, 400},
		{map[string]any{"user": "sara", "may": []string{"backups"}, "code": "testpass123"}, 400},
		{map[string]any{"user": "sara", "may": []string{"pihole"}, "code": "testpass123"}, 400},
	} {
		if code, out := c.do(owner, "POST", "/api/people", x.body); code != x.want {
			t.Errorf("%v: %d %v", x.body, code, out)
		}
	}
	id, key := c.invite(owner, "sara", "links")
	if code, _ := c.do(owner, "POST", "/api/people", map[string]any{"user": "SARA", "code": "testpass123"}); code != 409 {
		t.Errorf("the same name twice: %d", code)
	}
	if b, _ := os.ReadFile(h.store.path); strings.Contains(string(b), key) {
		t.Error("the link's key is kept")
	}
	if code, out, _ := c.login("sara", "", ""); code != 401 {
		t.Errorf("signed in before the invitation was used: %d %v", code, out)
	}
	code, out := c.do(nil, "POST", "/api/join/look", map[string]any{"key": key})
	if code != 200 || out["user"] != "sara" || out["again"] != false || fmt.Sprint(out["services"]) != "[Reader & Links]" {
		t.Fatalf("look: %d %v", code, out)
	}
	for _, p := range []string{"short", "sara", "sara123456"} {
		if code, _ := c.do(nil, "POST", "/api/join", map[string]any{"key": key, "password": p}); code != 400 {
			t.Errorf("the password %q: %d", p, code)
		}
	}
	first := c.join(key, pplPass)
	if code, me := c.do(first, "GET", "/api/me", nil); code != 200 || me["name"] != "Sara" {
		t.Fatalf("%d %v", code, me)
	}
	// it works once
	if code, _ := c.do(nil, "POST", "/api/join", map[string]any{"key": key, "password": "another long one"}); code != 404 {
		t.Errorf("used twice: %d", code)
	}
	// a new link: nothing changes until it's used, then the old password and devices are out
	code, out = c.do(owner, "POST", "/api/people/"+id+"/invite", map[string]any{"code": "testpass123"})
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	_, again, _ := strings.Cut(out["link"].(string), "#")
	if code, _ := c.do(first, "GET", "/api/me", nil); code != 200 {
		t.Error("a new link signed her out by itself")
	}
	second := c.join(again, "another long one")
	if code, _ := c.do(first, "GET", "/api/me", nil); code != 401 {
		t.Errorf("the old device is still in: %d", code)
	}
	if code, _, _ := c.login("sara", pplPass, ""); code != 401 {
		t.Errorf("the old password still works: %d", code)
	}
	if code, _ := c.do(second, "GET", "/api/me", nil); code != 200 {
		t.Error("the new device isn't in")
	}
	// it runs out, and it's no use for somebody who's switched off
	code, out = c.do(owner, "POST", "/api/people/"+id+"/invite", map[string]any{"code": "testpass123"})
	_, late, _ := strings.Cut(out["link"].(string), "#")
	_ = h.people.change(id, func(x *Person) error { x.InviteUntil = time.Now().Add(-time.Minute); return nil })
	if code, _ := c.do(nil, "POST", "/api/join", map[string]any{"key": late, "password": pplPass}); code != 404 {
		t.Errorf("an old link: %d", code)
	}
	_ = h.people.change(id, func(x *Person) error { x.InviteUntil, x.Off = time.Now().Add(time.Hour), true; return nil })
	if code, _ := c.do(nil, "POST", "/api/join", map[string]any{"key": late, "password": pplPass}); code != 404 {
		t.Errorf("a link of somebody switched off: %d", code)
	}
	// guessing is slowed down
	last := 0
	for range 60 {
		last, _ = c.do(nil, "POST", "/api/join/look", map[string]any{"key": randHex(16)})
	}
	if last != 429 {
		t.Errorf("60 guesses: %d", last)
	}
}

func TestPeopleSignInAndOut(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	id, key := c.invite(owner, "sara", "links", "clip")
	c.join(key, pplPass)
	if code, _, _ := c.login("sara", "testpass123", ""); code != 401 {
		t.Error("the owner's password opened somebody else's")
	}
	if code, _, _ := c.login("admin", pplPass, ""); code != 401 {
		t.Error("somebody's password opened the owner's")
	}
	code, out, sara := c.login("SARA", pplPass, "")
	if code != 200 || sara == nil {
		t.Fatalf("%d %v", code, out)
	}
	// a wrong password and a name nobody has look the same
	c1, o1, _ := c.login("sara", "not the right one", "")
	c2, o2, _ := c.login("nobody", "not the right one", "")
	if c1 != c2 || fmt.Sprint(o1) != fmt.Sprint(o2) {
		t.Errorf("sara: %d %v, nobody: %d %v", c1, o1, c2, o2)
	}
	// the owner's list says who
	_, st := c.do(owner, "GET", "/api/login/settings", nil)
	if b, _ := json.Marshal(st["recent"]); !strings.Contains(string(b), `"user":"sara"`) {
		t.Errorf("recent sign-ins: %s", b)
	}
	// her own list has only hers
	_, st = c.do(sara, "GET", "/api/login/settings", nil)
	if b, _ := json.Marshal(st["recent"]); strings.Contains(string(b), "admin") {
		t.Errorf("sara sees %s", b)
	}

	// an authenticator app of her own
	code, out = c.do(sara, "POST", "/api/account/codes", nil)
	sec, _ := out["secret"].(string)
	k, err := totpSecret(sec)
	if code != 200 || err != nil || !strings.Contains(out["uri"].(string), "RaidPilot:sara") {
		t.Fatalf("%d %v %v", code, out, err)
	}
	now := func() string { return pplCode(k) }
	if code, _ := c.do(sara, "PUT", "/api/account/codes", map[string]any{"current": "wrong", "code": now()}); code != 403 {
		t.Errorf("set up without the password: %d", code)
	}
	if code, _ := c.do(sara, "PUT", "/api/account/codes", map[string]any{"current": pplPass, "code": "000000"}); code != 400 {
		t.Errorf("set up with a wrong code: %d", code)
	}
	if code, out := c.do(sara, "PUT", "/api/account/codes", map[string]any{"current": pplPass, "code": now()}); code != 200 || out["codes"] != true {
		t.Fatalf("%d %v", code, out)
	}
	if code, out, _ := c.login("sara", pplPass, ""); code != 401 || out["needCode"] != true {
		t.Errorf("without the code: %d %v", code, out)
	}
	if code, out, _ := c.login("sara", "not the right one", ""); code != 401 || out["needCode"] == true {
		t.Errorf("a wrong password tells there's a code: %d %v", code, out)
	}
	h.auth.mu.Lock()
	clear(h.auth.fails)
	h.auth.mu.Unlock()
	if code, out, _ := c.login("sara", pplPass, now()); code != 200 {
		t.Errorf("with the code: %d %v", code, out)
	}
	if code, _, _ := c.login("admin", "testpass123", ""); code != 200 {
		t.Error("her authenticator app asks the owner for a code")
	}
	if code, _ := c.do(sara, "DELETE", "/api/account/codes", map[string]any{"code": now()}); code != 200 {
		t.Errorf("taking it off: %d", code)
	}

	// her own password, which signs out the other devices
	_, _, other := c.login("sara", pplPass, "")
	if code, _ := c.do(sara, "PUT", "/api/account/password", map[string]any{"current": "wrong", "password": "a new long one"}); code != 403 {
		t.Errorf("changed without the current one: %d", code)
	}
	if code, out := c.do(sara, "PUT", "/api/account/password", map[string]any{"current": pplPass, "password": "a new long one"}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if a, _ := c.do(sara, "GET", "/api/me", nil); a != 200 {
		t.Error("changing it signed out this device")
	}
	if a, _ := c.do(other, "GET", "/api/me", nil); a != 401 {
		t.Errorf("the other device is still in: %d", a)
	}
	if b, _ := os.ReadFile(h.store.path); strings.Contains(string(b), "a new long one") || !strings.Contains(string(b), "$argon2id$") {
		t.Error("the password isn't kept as it should be")
	}

	// switched off: out at once, and in again only by signing in
	if code, _ := c.do(owner, "PUT", "/api/people/"+id, map[string]any{"off": true}); code != 200 {
		t.Fatal(code)
	}
	if a, _ := c.do(sara, "GET", "/api/me", nil); a != 401 {
		t.Errorf("switched off, but %d", a)
	}
	if a, _, _ := c.login("sara", "a new long one", ""); a != 401 {
		t.Errorf("signed in while switched off: %d", a)
	}
	if a, _ := c.do(owner, "PUT", "/api/people/"+id, map[string]any{"off": false}); a != 403 {
		t.Errorf("switched on without the code: %d", a)
	}
	if a, _ := c.do(owner, "PUT", "/api/people/"+id, map[string]any{"off": false, "code": "testpass123"}); a != 200 {
		t.Errorf("switched on: %d", a)
	}
	if a, _ := c.do(sara, "GET", "/api/me", nil); a != 401 {
		t.Errorf("the old sign-in came back: %d", a)
	}
	_, _, sara = c.login("sara", "a new long one", "")

	// closing something needs no code, and works at once
	if a, _ := c.do(owner, "PUT", "/api/people/"+id, map[string]any{"may": []string{"clip"}}); a != 200 {
		t.Error(a)
	}
	if a, _ := c.do(sara, "GET", "/api/links", nil); a != 403 {
		t.Errorf("closed, but %d", a)
	}
	if a, _ := c.do(owner, "PUT", "/api/people/"+id, map[string]any{"may": []string{"clip", "links"}}); a != 403 {
		t.Errorf("opened without the code: %d", a)
	}

	// Panic signs everybody out, not only the owner
	if n := len(h.auth.endAll(func(string) bool { return true })); n < 2 {
		t.Errorf("%d signed out", n)
	}
	if a, _ := c.do(sara, "GET", "/api/me", nil); a != 401 {
		t.Error("still in after Panic")
	}
}

// pplCode is what an authenticator app shows now.
func pplCode(key []byte) string {
	for i := range 1000000 {
		if s := fmt.Sprintf("%06d", i); totpMatches(key, s) {
			return s
		}
	}
	return ""
}

// Asking a signed-in device: the right person's, and nobody else hears of it.
func TestPeopleApproveTheirOwn(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	_, k1 := c.invite(owner, "sara")
	_, k2 := c.invite(owner, "omar")
	sara, omar := c.join(k1, pplPass), c.join(k2, pplPass)
	pending := func(ck *http.Cookie) []any {
		_, out := c.do(ck, "GET", "/api/login/requests", nil)
		l, _ := out["pending"].([]any)
		return l
	}
	ask := func(body map[string]any, ip string) map[string]any {
		w, j := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request", body: body, ip: ip})
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return j
	}
	_, conf := c.do(nil, "GET", "/api/config", nil)
	if conf["people"] != true {
		t.Error("the sign-in page doesn't know there are more people")
	}
	j := ask(map[string]any{"user": "sara"}, "203.0.113.20")
	if len(pending(sara)) != 1 || len(pending(omar)) != 0 || len(pending(owner)) != 0 {
		t.Fatalf("asked: sara %d, omar %d, owner %d", len(pending(sara)), len(pending(omar)), len(pending(owner)))
	}
	id := j["id"].(string)
	for n, ck := range map[string]*http.Cookie{"omar": omar, "owner": owner} {
		if code, _ := c.do(ck, "POST", "/api/login/requests/"+id, map[string]any{"answer": "approve", "code": j["code"]}); code == 200 {
			t.Errorf("%s answered for sara", n)
		}
	}
	if code, out := c.do(sara, "POST", "/api/login/requests/"+id, map[string]any{"answer": "approve", "code": j["code"]}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	w, out := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request/wait", body: map[string]any{"id": j["id"], "ticket": j["ticket"]}, ip: "203.0.113.20"})
	if out["state"] != "approved" {
		t.Fatalf("%v", out)
	}
	if _, me := c.do(w.Result().Cookies()[0], "GET", "/api/me", nil); me["user"] != "sara" {
		t.Errorf("signed in as %v", me["user"])
	}
	// a name nobody has waits like any other, and is told to nobody
	n := ask(map[string]any{"user": "nobody"}, "203.0.113.21")
	if len(pending(sara))+len(pending(omar))+len(pending(owner)) != 0 {
		t.Error("somebody was asked about a name nobody has")
	}
	if len(n) != len(j) {
		t.Errorf("the answers differ: %v and %v", n, j)
	}
	if _, out := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request/wait", body: map[string]any{"id": n["id"], "ticket": n["ticket"]}, ip: "203.0.113.21"}); out["state"] != "waiting" {
		t.Errorf("%v", out)
	}
	// a QR code is for whoever scans and approves it
	q := ask(map[string]any{"qr": true}, "203.0.113.22")
	_, qk, _ := strings.Cut(q["link"].(string), "#")
	h.logins.mu.Lock()
	secret := h.logins.reqs[q["id"].(string)].QRKey
	h.logins.mu.Unlock()
	if !strings.Contains(qk, secret) {
		t.Fatalf("link %q", q["link"])
	}
	if code, out := c.do(omar, "POST", "/api/login/requests/"+q["id"].(string), map[string]any{"answer": "approve", "key": secret}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	w, _ = loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request/wait", body: map[string]any{"id": q["id"], "ticket": q["ticket"]}, ip: "203.0.113.22"})
	if _, me := c.do(w.Result().Cookies()[0], "GET", "/api/me", nil); me["user"] != "omar" {
		t.Errorf("signed in as %v", me["user"])
	}
}

func TestPeopleTrustedBrowserIsAccountBound(t *testing.T) {
	_, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	_, key := c.invite(owner, "sara")
	sara := c.join(key, pplPass)
	if code, _ := c.do(sara, "PUT", "/api/login/trust", map[string]any{"trusted": true, "code": pplPass}); code != 200 {
		t.Fatalf("member cannot enroll own browser: %d", code)
	}
	q := startReq(t, mux, false)
	if code, _ := c.do(sara, "POST", "/api/login/requests/"+q["id"].(string), map[string]any{"answer": "approve", "quick": true}); code == 200 {
		t.Fatal("trusted member approved owner's sign-in")
	}
	if _, out := c.do(owner, "GET", "/api/login/requests", nil); out["trusted"] != false {
		t.Fatal("trust transferred to owner")
	}
}

func TestPeoplePasskey(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	const host = "hub.example.com"
	_, key := c.invite(owner, "sara")
	sara := c.join(key, pplPass)
	mine := addSoftKey(t, h, mux, owner, host)
	k := newSoftKey(host)
	w, b := loginDo(t, mux, loginCall{method: "POST", path: "/api/passkeys/begin", body: map[string]any{"code": pplPass}, cookie: sara, host: host})
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	cred := k.create(t, b["options"].(map[string]any))
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/passkeys/finish", body: map[string]any{"ceremony": b["ceremony"], "name": "Her phone", "credential": cred}, cookie: sara, host: host}); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for u, k := range map[string]*softKey{"admin": mine, "sara": k} {
		w, _ := passkeySignIn(t, mux, k, host)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", u, w.Code, w.Body)
		}
		if _, me := c.do(w.Result().Cookies()[0], "GET", "/api/me", nil); me["user"] != u {
			t.Errorf("%s's passkey signed in %v", u, me["user"])
		}
	}
	_, lg := c.do(sara, "GET", "/api/login/settings", nil)
	if n := len(lg["passkeys"].([]any)); n != 1 {
		t.Errorf("sara sees %d passkeys", n)
	}
	// switched off, the passkey is no use
	_ = h.people.change(h.people.byUser("sara").person, func(x *Person) error { x.Off = true; return nil })
	if w, _ := passkeySignIn(t, mux, k, host); w.Code == 200 {
		t.Error("signed in while switched off")
	}
}

// The phone app of a person: their own clipboard and timeline, never a browser's powers.
func TestPeopleAppToken(t *testing.T) {
	_, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	_, key := c.invite(owner, "sara", "clip", "links")
	sara := c.join(key, pplPass)
	code, out := c.do(nil, "POST", "/api/app/login", map[string]any{"user": "sara", "password": pplPass, "device": "Her phone", "kind": "android"})
	tok, _ := out["token"].(string)
	if code != 200 || tok == "" {
		t.Fatalf("%d %v", code, out)
	}
	app := func(method, path string, body string) int {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if a := app("POST", "/api/clip", `{"text":"from her phone"}`); a != 200 {
		t.Errorf("sending what was copied: %d", a)
	}
	if _, out := c.do(sara, "GET", "/api/clip", nil); !strings.Contains(fmt.Sprint(out), "from her phone") {
		t.Error("it didn't arrive on her page")
	}
	if _, out := c.do(owner, "GET", "/api/clip", nil); strings.Contains(fmt.Sprint(out), "from her phone") {
		t.Error("it arrived at the owner's")
	}
	for _, x := range [][2]string{{"GET", "/api/people"}, {"PUT", "/api/account"}, {"PUT", "/api/account/password"}, {"POST", "/api/account/codes"}, {"DELETE", "/api/account/codes"}, {"POST", "/api/passkeys/begin"},
		{"GET", "/api/sessions"}, {"GET", "/api/links"}, {"GET", "/api/server"}, {"POST", "/api/panic"}, {"GET", "/api/timeline/days"}} {
		if a := app(x[0], x[1], "{}"); a != 401 && a != 403 {
			t.Errorf("an app's token may %s %s: %d", x[0], x[1], a)
		}
	}
}

// What a page fetches for a person comes from the internet only.
func TestPeopleFetchOnlyFromTheInternet(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	c.invite(owner, "sara", "links")
	hit := false
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true; _, _ = io.WriteString(w, "secret") }))
	defer home.Close()
	o := h.people.byUser("sara")
	if _, err := o.web(5 * time.Second).Get(home.URL); err == nil || hit || !strings.Contains(err.Error(), "isn't on the internet") {
		t.Errorf("a person's hub reached the home network: %v", err)
	}
	if r, err := h.web(5 * time.Second).Get(home.URL); err != nil {
		t.Errorf("the owner's doesn't: %v", err)
	} else {
		r.Body.Close()
	}
	for a, want := range map[string]bool{"8.8.8.8": true, "2606:4700:4700::1111": true, "192.168.1.1": false, "10.0.0.1": false, "172.17.0.1": false, "127.0.0.1": false, "100.64.0.1": false, "169.254.169.254": false,
		"0.0.0.0": false, "::1": false, "::": false, "fe80::1%eth0": false, "fd00::1": false, "::ffff:192.168.1.1": false, "64:ff9b::c0a8:101": false, "2002:c0a8:101::1": false, "224.0.0.1": false, "255.255.255.255": false} {
		if got := publicAddr(netip.MustParseAddr(a)); got != want {
			t.Errorf("%s on the internet: %v", a, got)
		}
	}
}

func TestPeopleRemovedAndRestored(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	id, key := c.invite(owner, "sara", "links")
	sara := c.join(key, pplPass)
	if code, _ := c.do(sara, "POST", "/api/links", map[string]any{"target": "https://example.com/", "slug": "hers"}); code != 200 {
		t.Fatal(code)
	}
	// a backup has what people keep, and who they are
	var sel []Part
	for _, p := range h.backups.parts() {
		if p.ID == peoplePart || p.ID == "hub" {
			sel = append(sel, p)
		}
	}
	if len(sel) != 2 {
		t.Fatalf("parts: %v", sel)
	}
	name, err := h.backups.run(&Job{}, "full", sel)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(h.cfg.BackupDir, name)
	z, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(z.File, func(f *zip.File) bool { return strings.HasSuffix(f.Name, id+"/links/links.json") }) {
		t.Error("her links aren't in the backup")
	}
	z.Close()

	// removed: gone at once, set aside for 30 days
	if code, _ := c.do(owner, "POST", "/api/people/"+id+"/remove", map[string]any{"code": "wrong"}); code != 403 {
		t.Errorf("removed without the code: %d", code)
	}
	if code, out := c.do(owner, "POST", "/api/people/"+id+"/remove", map[string]any{"code": "testpass123"}); code != 200 || len(out["people"].([]any)) != 0 {
		t.Fatalf("%d %v", code, out)
	}
	if a, _ := c.do(sara, "GET", "/api/me", nil); a != 401 {
		t.Errorf("still in: %d", a)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "GET", path: "/s/hers", ip: "203.0.113.9"}); w.Code == 302 {
		t.Error("her link still works")
	}
	if _, err := os.Stat(filepath.Join(h.people.root(), id)); err == nil {
		t.Error("her folder is still in use")
	}
	kept, _ := filepath.Glob(filepath.Join(h.people.kept(), id+"-*", "data", "links", "links.json"))
	if len(kept) != 1 {
		t.Fatalf("set aside: %v", kept)
	}
	h.people.forget(time.Now().Add(29 * 24 * time.Hour))
	if _, err := os.Stat(kept[0]); err != nil {
		t.Error("forgotten before its time")
	}

	// brought back from the backup, with her password and links
	zr, _ := zip.OpenReader(file)
	m := &Manifest{}
	for _, f := range zr.File {
		if f.Name == "manifest.json" {
			r, _ := f.Open()
			_ = json.NewDecoder(r).Decode(m)
			r.Close()
		}
	}
	zr.Close()
	if err := h.backups.restore(&Job{}, file, h.cfg.BackupPassword, m, []string{"hub", peoplePart}, false); err != nil {
		t.Fatal(err)
	}
	code, out, back := c.login("sara", pplPass, "")
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if _, out := c.do(back, "GET", "/api/links", nil); !strings.Contains(fmt.Sprint(out), "hers") {
		t.Errorf("her links didn't come back: %v", out)
	}

	h.people.forget(time.Now().Add(31 * 24 * time.Hour))
	if _, err := os.Stat(kept[0]); err == nil {
		t.Error("not forgotten after 30 days")
	}
}

// Calendars: one server for everybody, and each sees only their own collections and devices.
func TestPeopleCalendars(t *testing.T) {
	h, _, _ := calEnv(t)
	h, mux, owner := pplHub(t, h)
	calOn(t, h)
	c := pplCase{t, mux}
	id, key := c.invite(owner, "sara", "calendars")
	sara := c.join(key, pplPass)
	names := func(ck *http.Cookie) string {
		_, out := c.do(ck, "GET", "/api/calendars", nil)
		var l []string
		items, _ := out["items"].([]any)
		for _, x := range items {
			l = append(l, x.(map[string]any)["name"].(string))
		}
		slices.Sort(l)
		return strings.Join(l, ",")
	}
	for n, ck := range map[string]*http.Cookie{"Mine": owner, "Hers": sara} {
		if code, out := c.do(ck, "POST", "/api/calendars/items", map[string]any{"kind": "calendar", "name": n}); code != 200 {
			t.Fatalf("%s: %d %v", n, code, out)
		}
	}
	if a, b := names(owner), names(sara); !strings.Contains(a, "Mine") || strings.Contains(a, "Hers") || !strings.Contains(b, "Hers") || strings.Contains(b, "Mine") {
		t.Errorf("owner sees %q, sara %q", a, b)
	}
	code, out := c.do(sara, "POST", "/api/calendars/devices", map[string]any{"name": "Her phone"})
	pw, _ := out["password"].(string)
	if code != 200 || pw == "" {
		t.Fatalf("%d %v", code, out)
	}
	home := calDav(mux, pw, "PROPFIND", calPrefix+"/", "", "Depth", "1").Body.String()
	if strings.Contains(home, "Mine") {
		t.Error("her phone sees the owner's calendar")
	}
	own := calDav(mux, pw, "PROPFIND", calPrefix+"/u-"+id+"/", "", "Depth", "1")
	if own.Code != 207 || !strings.Contains(own.Body.String(), "Hers") {
		t.Errorf("her phone: %d %.300s", own.Code, own.Body)
	}
	if w := calDav(mux, pw, "PROPFIND", calPrefix+"/owner/", "", "Depth", "1"); w.Code == 207 && strings.Contains(w.Body.String(), "Mine") {
		t.Error("her phone got in to the owner's")
	}
	if w := calDav(mux, "wrong", "PROPFIND", calPrefix+"/", "", "Depth", "1"); w.Code != 401 {
		t.Errorf("a wrong password: %d", w.Code)
	}
	if a, out := c.do(sara, "PUT", "/api/calendars/holidays-check", map[string]any{"every": 3}); a == 200 || !strings.Contains(fmt.Sprint(out), "only the owner") {
		t.Errorf("a person set how often it looks: %d %v", a, out)
	}
	// closed: her phone is out, the owner's go on
	if a, _ := c.do(owner, "PUT", "/api/people/"+id, map[string]any{"may": []string{}}); a != 200 {
		t.Fatal(a)
	}
	if w := calDav(mux, pw, "PROPFIND", calPrefix+"/u-"+id+"/", "", "Depth", "1"); w.Code == 207 {
		t.Error("closed, but her phone still gets in")
	}
	// removed: her calendars are set aside, the owner's stay
	if a, out := c.do(owner, "POST", "/api/people/"+id+"/remove", map[string]any{"code": "testpass123"}); a != 200 {
		t.Fatalf("%d %v", a, out)
	}
	if k, _ := filepath.Glob(filepath.Join(h.people.kept(), id+"-*", "calendars")); len(k) != 1 {
		t.Errorf("her calendars weren't set aside: %v", k)
	}
	if !strings.Contains(names(owner), "Mine") {
		t.Error("the owner's calendar is gone")
	}
}

// Sites behind the gateway and the apps' own ports are the owner's. A person signed in there is
// told so: sending them to the sign-in page again would go round and round.
func TestPeopleAtTheOwnersDoors(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	_, key := c.invite(owner, "sara", "links")
	sara := c.join(key, pplPass)

	e := &gwEnv{t: t, h: h, srv: h.panic.Wrap(h.firewall.Wrap(h.gateway.Wrap(mux)))}
	e.unraid = GateSite{ID: "aaaa0001", Host: "unraid.example.com", Label: "Unraid", Minutes: 60, Key: strings.Repeat("a", 64)}
	e.sites(e.unraid)
	gate, _ := e.signIn(e.unraid, "/Main", owner)
	e.check(e.unraid, 204, "the owner", gate)
	_, start := e.begin(e.unraid, "/Main")
	if w := e.hub(start, sara); w.Code != 403 || !strings.Contains(w.Body.String(), "Unraid isn't open to you") {
		t.Errorf("sara at a site: %d %.200s", w.Code, w.Body)
	}
	e.check(e.unraid, 401, "her hub cookie at the site", sara, &http.Cookie{Name: gateCookie, Value: sara.Value})

	var seen bool
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = true; _, _ = io.WriteString(w, "raidpilot") }))
	defer app.Close()
	var port int
	_, _ = fmt.Sscanf(app.URL[strings.LastIndex(app.URL, ":")+1:], "%d", &port)
	h.apps.Get("raidpilot").def.Port = port
	h.apps.Get("raidpilot").def.on.Store(true)
	at := func(id, path string, ck *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://server:8181"+path, nil)
		r.AddCookie(ck)
		w := httptest.NewRecorder()
		h.ownPortHandler(id).ServeHTTP(w, r)
		return w
	}
	for _, p := range []string{"/docker", "/api/containers", "/.s71/login"} {
		if w := at("raidpilot", p, sara); w.Code != 403 || seen {
			t.Errorf("sara at Dashboard's own port, %s: %d, reached %v", p, w.Code, seen)
		}
	}
	if w := at("raidpilot", "/docker", owner); w.Body.String() != "raidpilot" {
		t.Errorf("the owner there: %d", w.Code)
	}
	// ArrDeck's own port is the whole hub: hers, without ArrDeck
	if w := at("arrdeck", "/", sara); w.Code != 200 || strings.Contains(w.Body.String(), "location.hash='#/app/arrdeck'") {
		t.Errorf("sara at ArrDeck's port: %d", w.Code)
	}
	if w := at("arrdeck", "/app/arrdeck/", sara); w.Code != 403 {
		t.Errorf("sara at ArrDeck: %d", w.Code)
	}
}

// Signing in as yourself doesn't wipe out the wrong tries for somebody else's name, so nobody
// with a sign-in here can go on guessing the owner's password.
func TestPeopleCantGuessForEver(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	_, key := c.invite(owner, "sara", "links")
	c.join(key, pplPass)
	locked := false
	for i := range 8 {
		if _, out, _ := c.login("admin", fmt.Sprintf("guess number %d", i), ""); strings.HasPrefix(fmt.Sprint(out["error"]), "too many") {
			locked = true
			break
		}
		if code, _, _ := c.login("sara", pplPass, ""); code != 200 && i < 4 {
			t.Fatalf("sara, after %d wrong tries: %d", i+1, code)
		}
	}
	if !locked {
		t.Fatal("8 wrong passwords for the owner, and still no wait")
	}
	h.auth.mu.Lock()
	clear(h.auth.fails)
	h.auth.mu.Unlock()
	// each one's own right password forgives their own tries
	for range 3 {
		for range 2 {
			c.login("sara", "not the right one", "")
			c.login("admin", "not the right one", "")
		}
		if a, _, _ := c.login("sara", pplPass, ""); a != 200 {
			t.Fatalf("sara: %d", a)
		}
		if a, _, _ := c.login("admin", "testpass123", ""); a != 200 {
			t.Fatalf("the owner: %d", a)
		}
	}
	if len(h.auth.fails) != 0 {
		t.Errorf("still counted: %v", h.auth.fails)
	}
}

// The owner's username is the container's setting. If it's changed to one somebody has here, the
// owner gets in, not them.
func TestPeopleOwnerTakesTheirName(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	_, key := c.invite(owner, "sara", "links")
	c.join(key, pplPass)
	h.cfg.User = "Sara"
	h.people.Apply()
	if code, _, _ := c.login("sara", pplPass, ""); code != 401 {
		t.Errorf("the other sara: %d", code)
	}
	code, _, ck := c.login("sara", "testpass123", "")
	if code != 200 {
		t.Fatalf("the owner: %d", code)
	}
	if _, me := c.do(ck, "GET", "/api/me", nil); me["person"] == true || me["user"] != "Sara" {
		t.Errorf("not the owner's: %v", me["user"])
	}
}
