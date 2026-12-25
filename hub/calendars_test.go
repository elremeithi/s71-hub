package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// calEnv is a hub with a real Radicale. RADICALE_PYTHON says which Python has it: the build makes
// one from calendars/requirements.txt.
func calEnv(t *testing.T) (*Hub, http.Handler, func(method, path string, body any) (int, map[string]any)) {
	t.Helper()
	if os.Getenv("RADICALE_PYTHON") == "" {
		t.Skip("needs Radicale: pip install -r calendars/requirements.txt, and RADICALE_PYTHON=its python")
	}
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.cfg.PUID, h.cfg.PGID = os.Getuid(), os.Getgid()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	p := h.apps.Get(calendarsApp)
	for i, a := range p.def.Cmd {
		if a == "127.0.0.1:"+strconv.Itoa(calPort) {
			p.def.Cmd[i] = "127.0.0.1:" + strconv.Itoa(port)
		}
	}
	p.def.Dir, p.def.Port, h.calendars.base = "/", port, "http://127.0.0.1:"+strconv.Itoa(port)
	t.Cleanup(func() {
		h.apps.Stop(calendarsApp)
		// The list of sessions is saved every 5 seconds, which must not bring back the folder the test removes.
		h.auth.mu.Lock()
		h.auth.dirty = false
		h.auth.mu.Unlock()
	})
	mux := http.NewServeMux()
	h.calendars.routes(mux)
	h.serviceRoutes(mux)
	mux.HandleFunc("/app/{id}/", h.appProxy)
	return h, mux, func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		b, raw := body.(string)
		if !raw && body != nil {
			j, _ := json.Marshal(body)
			b = string(j)
		}
		r := preq(method, "192.168.1.20", path, b)
		r.Header.Set("X-S71", "1")
		signedIn(t, h, r)
		w := pcall(mux, r)
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
}

func calOn(t *testing.T, h *Hub) {
	t.Helper()
	if err := h.calendars.Switch(true); err != nil {
		t.Fatal(err)
	}
	p := h.apps.Get(calendarsApp)
	for range 200 {
		p.mu.Lock()
		s := p.state
		p.mu.Unlock()
		if s == "running" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("it didn't start: %v", p.logs.all())
}

// dav asks as a device does.
func calDav(srv http.Handler, pw, method, path, body string, head ...string) *httptest.ResponseRecorder {
	r := preq(method, "192.168.1.20", path, body)
	r.Header.Del("Content-Type")
	if pw != "" {
		r.SetBasicAuth("whoever", pw)
	}
	for i := 0; i+1 < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	return pcall(srv, r)
}

func calEvent(uid, title string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\nBEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTAMP:20261224T100000Z\r\nDTSTART:20261224T100000Z\r\nSUMMARY:" + title + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
}

const calSample = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Sabre//Sabre VObject 4.5//EN\r\nX-WR-CALNAME:Family عائلة\r\nX-APPLE-CALENDAR-COLOR:#0082c9\r\n" +
	"BEGIN:VTIMEZONE\r\nTZID:Europe/London\r\nBEGIN:STANDARD\r\nDTSTART:19701025T020000\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0000\r\nEND:STANDARD\r\nEND:VTIMEZONE\r\n" +
	"BEGIN:VEVENT\r\nUID:one\r\nDTSTART;TZID=Europe/London:20261224T100000\r\nSUMMARY:Breakfast\r\nRRULE:FREQ=WEEKLY\r\nBEGIN:VALARM\r\nACTION:DISPLAY\r\nDESCRIPTION:Eat\r\nTRIGGER:-PT15M\r\nEND:VALARM\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nUID:one\r\nRECURRENCE-ID;TZID=Europe/London:20261231T100000\r\nDTSTART;TZID=Europe/London:20261231T120000\r\nSUMMARY:Late breakfast\r\nEND:VEVENT\r\n" +
	"BEGIN:VTODO\r\nUID:two\r\nSUMMARY:Buy\r\n  milk\r\nEND:VTODO\r\n"

func TestCalendarsOffUntilSwitchedOn(t *testing.T) {
	h := testHub(t)
	p := h.apps.Get(calendarsApp)
	if p.def.On() || !p.def.OptIn {
		t.Fatal("it should start off")
	}
	inMenu := func() bool {
		return slices.ContainsFunc(h.menu(), func(m MenuItem) bool { return m.ID == calendarsApp && m.Path == "" })
	}
	if inMenu() {
		t.Fatal("it's off, so it doesn't belong in the menu")
	}
	parts := (&Backups{h: h}).parts()
	i := slices.IndexFunc(parts, func(p Part) bool { return p.ID == calendarsApp })
	if i < 0 || parts[i].Dir != p.def.Config || !slices.Equal(parts[i].Skip, []string{"cache"}) {
		t.Fatalf("backups: %d %+v", i, parts)
	}
	mux := http.NewServeMux()
	h.calendars.routes(mux)
	for _, path := range []string{"/cal/", "/cal/s71/", "/.well-known/caldav"} {
		if w := calDav(mux, "x", "PROPFIND", path, ""); w.Code != 404 {
			t.Errorf("%s while off: %d", path, w.Code)
		}
	}
	if err := h.store.Update(func(st *State) error { st.Calendars.On = true; return nil }); err != nil {
		t.Fatal(err)
	}
	h.apps = newSupervisor(h.cfg) // a restart of the hub
	if newCalendars(h); !h.apps.Get(calendarsApp).def.On() || !inMenu() {
		t.Fatal("it should still be on after a restart, and in the menu")
	}
	if err := h.setService("mail", false); err != nil || !inMenu() {
		t.Fatalf("it doesn't need Mail: %v", err)
	}
	h.apps = newSupervisor(h.cfg)
	h.apps.Get(calendarsApp).def.Locked = true // ENABLE_CALENDARS=false
	if newCalendars(h); h.apps.Get(calendarsApp).def.On() {
		t.Fatal("ENABLE_CALENDARS=false should win")
	}
}

func TestCalMay(t *testing.T) {
	me, guest := CalPassword{}, CalPassword{Guest: "guest-1"}
	for _, c := range []struct {
		p            CalPassword
		method, path string
		want         bool
	}{
		{me, "PROPFIND", "/cal/", true},
		{me, "PUT", "/cal/", false},
		{me, "PROPFIND", "/cal/s71/", true},
		{me, "DELETE", "/cal/s71/", false},
		{me, "MKCALENDAR", "/cal/s71/new/", true},
		{me, "PROPPATCH", "/cal/s71/new", true},
		{me, "PUT", "/cal/s71/new/1.ics", true},
		{me, "MOVE", "/cal/s71/new/1.ics", true},
		{me, "MOVE", "/cal/s71/new/", false},
		{me, "POST", "/cal/s71/new/", false},
		{me, "PUT", "/cal/s71/new/1.ics/x", false},
		{me, "GET", "/cal/guest-1/a/", false},
		{me, "POST", "/cal/.sharing/v1/map/list", false},
		{me, "GET", "/cal/.token/v1/x", false},
		{me, "GET", "/cal/.web/", false},
		{me, "GET", "/cal/s71/../guest-1/", false},
		{me, "GET", "/cal/s71//x", false},
		{me, "GET", "/calx/s71/", false},
		{guest, "PROPFIND", "/cal/", true},
		{guest, "REPORT", "/cal/guest-1/a/", true},
		{guest, "PUT", "/cal/guest-1/a/1.ics", true}, // Radicale says whether this one may be changed
		{guest, "GET", "/cal/s71/a/", false},
		{guest, "MKCALENDAR", "/cal/guest-1/new/", false},
		{guest, "MKCOL", "/cal/guest-1/new/", false},
		{guest, "PUT", "/cal/guest-1/new/", false},
		{guest, "PROPPATCH", "/cal/guest-1/a/", false},
		{guest, "DELETE", "/cal/guest-1/a/", false},
	} {
		if got := calMay(c.p, c.method, c.path); got != c.want {
			t.Errorf("%q %s %s: %v", c.p.user(), c.method, c.path, got)
		}
	}
}

func TestCalLogLine(t *testing.T) {
	const at = "[2026-12-24 21:27:31 +0000] [73/Thread-1] "
	for in, want := range map[string]string{
		at + "[WARNING] Bad PUT request on '/s71/x/'":                                                    "warn Bad PUT request on '/s71/x/'",
		at + "[ERROR] An exception":                                                                      "error An exception",
		at + "[WARNING] Logging level set to: 'WARNING'":                                                 "info ",
		at + "[WARNING] Storage location: '/config/calendars/data' does not exist, creating now":         "info ",
		at + "[ERROR] PUT response status for '/s71/x/' in 0.003 seconds gzip 31 bytes: 400 Bad Request": "info ",
		at + "[ERROR] PUT response status for '/s71/x/' in 0.003 seconds: 500 Internal Server Error":     "error PUT response status for '/s71/x/' in 0.003 seconds: 500 Internal Server Error",
		"Traceback (most recent call last):":                                                             "info Traceback (most recent call last):",
	} {
		if lvl, msg := calLogLine(in); lvl+" "+msg != want {
			t.Errorf("%s: %q", in, lvl+" "+msg)
		}
	}
}

func TestReadCalFile(t *testing.T) {
	f, err := readCalFile([]byte("\xef\xbb\xbf" + strings.ReplaceAll(calSample, "\r\n", "\n") + "END:VCALENDAR"))
	if err != nil || f.name != "Family عائلة" || f.color != "#0082c9" || len(f.entries) != 2 || !strings.HasPrefix(f.zones, "BEGIN:VTIMEZONE") {
		t.Fatalf("%v %+v", err, f)
	}
	if e := f.entries[0]; e.uid != "one" || strings.Count(e.text, "BEGIN:VEVENT") != 2 || e.title != "Breakfast" {
		t.Fatalf("an event and its changed date belong together: %+v", e)
	}
	if e := f.entries[1]; e.title != "Buy milk" || !strings.Contains(e.text, "SUMMARY:Buy\r\n  milk\r\n") {
		t.Fatalf("a folded line: %+v", e)
	}
	f, err = readCalFile([]byte("BEGIN:VCARD\nVERSION:3.0\nFN:No Uid\nitem1.TEL;TYPE=\"a:b\":1\nEND:VCARD\nBEGIN:VCARD\nVERSION:4.0\nUID:u\nFN:Ann\\, Lee\nEND:VCARD\n"))
	if err != nil || f.kind != "contacts" || len(f.entries) != 2 || !strings.Contains(f.entries[0].text, "\r\nUID:"+f.entries[0].uid+"\r\n") || f.entries[1].title != "Ann, Lee" {
		t.Fatalf("%v %+v", err, f)
	}
	for _, bad := range []string{"", "hello", "<html>", "BEGIN:VCALENDAR\nEND:VCALENDAR", "BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:1", "BEGIN:VCARD\nEND:VCARD\nEND:VCARD", "VERSION:VCALENDAR"} {
		if _, err := readCalFile([]byte(bad)); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestCalendars(t *testing.T) {
	h, srv, api := calEnv(t)
	if code, _ := api("POST", "/api/calendars/items", map[string]string{"kind": "calendar", "name": "x"}); code != 409 {
		t.Fatalf("making one while it is off: %d", code)
	}
	calOn(t, h)

	// ---- a device of your own
	for _, pw := range []string{"", "wrong", "testpass123"} { // nor the hub's own password
		if w := calDav(srv, pw, "PROPFIND", "/cal/", ""); w.Code != 401 || !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Basic ") {
			t.Fatalf("password %q: %d", pw, w.Code)
		}
	}
	code, dev := api("POST", "/api/calendars/devices", map[string]any{"name": "My phone"})
	pw, _ := dev["password"].(string)
	if code != 200 || len(pw) != 23 || strings.Contains(string(mustJSON(h.store.Get())), pw) || !strings.HasPrefix(dev["qr"].(string), "<svg") {
		t.Fatalf("%d %v", code, dev)
	}
	if want := "caldav://admin:" + pw + "@hub.example.com/cal/"; dev["link"] != want {
		t.Fatalf("the link for DAVx5: %v, not %v", dev["link"], want)
	}
	if got := setupLink("https://hub.example.com", "admin", "a-b"); got != "davx5://admin:a-b@hub.example.com/cal/" {
		t.Fatal(got)
	}
	if w := calDav(srv, "", "PROPFIND", "/.well-known/caldav", ""); w.Code != 301 || w.Header().Get("Location") != "/cal/" {
		t.Fatalf("well-known: %d", w.Code)
	}
	who := `<propfind xmlns="DAV:"><prop><current-user-principal/></prop></propfind>`
	for _, as := range []string{pw, strings.ToUpper(strings.ReplaceAll(pw, "-", ""))} {
		w := calDav(srv, as, "PROPFIND", "/cal/", who, "Depth", "0", "X-Remote-User", "guest-1", "X-Script-Name", "/evil")
		if w.Code != 207 || !strings.Contains(w.Body.String(), "/cal/s71/") || strings.Contains(w.Body.String(), "evil") {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	if h.store.Get().Calendars.Passwords[0].LastUsed.IsZero() {
		t.Fatal("last used")
	}

	// ---- calendars and address books
	if code, _ := api("POST", "/api/calendars/items", map[string]string{"kind": "calendar", "name": " Work & <play> ", "color": "#ff8800"}); code != 200 {
		t.Fatal(code)
	}
	code, v := api("POST", "/api/calendars/items", map[string]string{"kind": "contacts", "name": "People"})
	item := func(v map[string]any, name string) map[string]any {
		t.Helper()
		for _, x := range v["items"].([]any) {
			if m := x.(map[string]any); m["name"] == name {
				return m
			}
		}
		t.Fatalf("no %q in %v", name, v["items"])
		return nil
	}
	work, people := item(v, "Work & <play>"), item(v, "People")
	if code != 200 || work["color"] != "#ff8800" || work["kind"] != "calendar" || people["kind"] != "contacts" || work["count"] != 0.0 {
		t.Fatalf("%d %v", code, v)
	}
	path := func(m map[string]any) string { return "/cal/s71/" + m["id"].(string) + "/" }
	if w := calDav(srv, pw, "PUT", path(work)+"a.ics", calEvent("a", "Meeting"), "Content-Type", "text/calendar"); w.Code != 201 {
		t.Fatalf("a phone adds an event: %d %s", w.Code, w.Body)
	}
	card := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:c1\r\nFN:Ann Lee\r\nN:Lee;Ann;;;\r\nBDAY:19900305\r\nEND:VCARD\r\n"
	if w := calDav(srv, pw, "PUT", path(people)+"c1.vcf", card, "Content-Type", "text/vcard"); w.Code != 201 {
		t.Fatalf("a phone adds a contact: %d %s", w.Code, w.Body)
	}
	// One it already has must not be overwritten by one that didn't see it.
	if w := calDav(srv, pw, "PUT", path(work)+"a.ics", calEvent("a", "Other"), "If-None-Match", "*"); w.Code != 412 {
		t.Fatalf("If-None-Match: %d", w.Code)
	}
	if code, v = api("PUT", "/api/calendars/items/"+work["id"].(string), map[string]string{"name": "Work", "color": "#00ff00"}); code != 200 || item(v, "Work")["color"] != "#00ff00" || item(v, "Work")["count"] != 1.0 {
		t.Fatalf("renaming: %d %v", code, v)
	}
	// Moving an event to another calendar, from a phone that uses https.
	_, v = api("POST", "/api/calendars/items", map[string]string{"kind": "calendar", "name": "Home"})
	home := item(v, "Home")
	for _, bad := range []string{"https://other.example.com" + path(home) + "a.ics", "https://hub.example.com/cal/guest-1/x/a.ics", "https://hub.example.com/cal/.sharing/x/a.ics"} {
		if w := calDav(srv, pw, "MOVE", path(work)+"a.ics", "", "Destination", bad); w.Code != 403 {
			t.Fatalf("%s: %d", bad, w.Code)
		}
	}
	if w := calDav(srv, pw, "MOVE", path(work)+"a.ics", "", "Destination", "https://hub.example.com"+path(home)+"a%20b.ics"); w.Code != 201 {
		t.Fatalf("moving: %d %s", w.Code, w.Body)
	}
	if w := calDav(srv, pw, "GET", path(home)+"a%20b.ics", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "SUMMARY:Meeting") {
		t.Fatalf("moved: %d", w.Code)
	}

	// ---- birthdays
	bday := "/api/calendars/items/" + people["id"].(string) + "/birthdays"
	for range 2 {
		if code, v = api("PUT", bday, map[string]bool{"on": true}); code != 200 || item(v, "People")["birthdays"] != true || len(v["items"].([]any)) != 3 {
			t.Fatalf("birthdays: %d %v", code, v)
		}
	}
	w := calDav(srv, pw, "PROPFIND", "/cal/s71/", `<propfind xmlns="DAV:"><prop><displayname/><resourcetype/></prop></propfind>`, "Depth", "1")
	if !strings.Contains(w.Body.String(), "Birthdays: People") {
		t.Fatalf("the phone should see the birthdays: %s", w.Body)
	}
	if w = calDav(srv, pw, "GET", "/cal/s71/birthdays-"+people["id"].(string)+"/", ""); !strings.Contains(w.Body.String(), "Ann Lee") || !strings.Contains(w.Body.String(), "FREQ=YEARLY") {
		t.Fatalf("birthdays: %d %s", w.Code, w.Body)
	}
	if code, _ = api("PUT", "/api/calendars/items/"+home["id"].(string)+"/birthdays", map[string]bool{"on": true}); code != 400 {
		t.Fatal("a calendar has no birthdays")
	}

	// ---- someone else
	if code, _ = api("POST", "/api/calendars/devices", map[string]any{"name": "Sam", "guest": true}); code != 400 {
		t.Fatal("without a calendar there is nothing to see")
	}
	_, g := api("POST", "/api/calendars/devices", map[string]any{"name": "Sam", "guest": true, "shares": map[string]string{home["id"].(string): "r"}})
	gpw, gid := g["password"].(string), g["id"].(string)
	gpath := "/cal/guest-" + gid + "/" + home["id"].(string) + "/"
	if strings.Contains(g["link"].(string), "admin") {
		t.Fatal("they shouldn't learn the hub's name")
	}
	if w = calDav(srv, gpw, "GET", gpath+"a%20b.ics", ""); w.Code != 200 {
		t.Fatalf("looking: %d %s", w.Code, w.Body)
	}
	if w = calDav(srv, gpw, "PROPFIND", "/cal/guest-"+gid+"/", "", "Depth", "1"); strings.Contains(w.Body.String(), work["id"].(string)) || !strings.Contains(w.Body.String(), home["id"].(string)) {
		t.Fatalf("they see only what was picked: %s", w.Body)
	}
	for _, try := range [][2]string{{"PUT", gpath + "new.ics"}, {"DELETE", gpath + "a%20b.ics"}, {"DELETE", gpath}, {"MKCALENDAR", "/cal/guest-" + gid + "/mine/"}, {"GET", path(work)}, {"GET", path(home)}} {
		if w = calDav(srv, gpw, try[0], try[1], calEvent("new", "New")); w.Code != 403 && w.Code != 401 {
			t.Fatalf("%s %s should be refused: %d", try[0], try[1], w.Code)
		}
	}
	if code, v = api("PUT", "/api/calendars/devices/"+gid, map[string]any{"shares": map[string]string{home["id"].(string): "rw"}}); code != 200 || item(v, "Home")["shares"].(map[string]any)[gid] != "rw" {
		t.Fatalf("%d %v", code, v)
	}
	if w = calDav(srv, gpw, "PUT", gpath+"new.ics", calEvent("new", "From Sam")); w.Code != 201 {
		t.Fatalf("now they may: %d %s", w.Code, w.Body)
	}
	if w = calDav(srv, pw, "GET", path(home)+"new.ics", ""); !strings.Contains(w.Body.String(), "From Sam") {
		t.Fatalf("and it's in your own calendar: %d", w.Code)
	}
	if code, _ = api("PUT", "/api/calendars/devices/"+dev["id"].(string), map[string]any{"shares": map[string]string{}}); code != 400 {
		t.Fatal("your own device sees everything")
	}

	// ---- deleting keeps a copy, also from the phone, and also when it is shared
	if w = calDav(srv, pw, "DELETE", path(home), ""); w.Code != 204 {
		t.Fatalf("deleting: %d %s", w.Code, w.Body)
	}
	_, v = api("GET", "/api/calendars", nil)
	del := v["deleted"].([]any)
	if len(v["items"].([]any)) != 2 || len(del) != 1 || del[0].(map[string]any)["name"] != "Home" {
		t.Fatalf("%v", v)
	}
	if code, _ = api("DELETE", "/api/calendars/items/"+people["id"].(string), nil); code != 200 {
		t.Fatalf("one with birthdays: %d", code)
	}
	if code, res := api("POST", "/api/calendars/deleted/"+url.PathEscape(del[0].(map[string]any)["file"].(string))+"/restore", nil); code != 200 || res["name"] != "Home" || res["done"] != 2.0 {
		t.Fatalf("bringing it back: %d %v", code, res)
	}
	if code, _ = api("POST", "/api/calendars/deleted/..%2F..%2Fstate.json/restore", nil); code != 404 {
		t.Fatalf("a path: %d", code)
	}

	// ---- a password that's removed opens nothing any more
	if code, _ = api("DELETE", "/api/calendars/devices/"+gid, nil); code != 200 {
		t.Fatal(code)
	}
	if w = calDav(srv, gpw, "PROPFIND", "/cal/", ""); w.Code != 401 {
		t.Fatalf("removed: %d", w.Code)
	}
	if sh, err := h.calendars.shares(t.Context()); err != nil || len(sh) != 0 {
		t.Fatalf("nothing should be left shared: %v %v", sh, err)
	}

	// ---- an app's token gets nothing of the settings
	tok, _ := h.auth.NewAppSession(preq("POST", "192.168.1.20", "/", ""), "PC", "")
	for _, try := range [][2]string{{"GET", "/api/calendars"}, {"POST", "/api/calendars/devices"}, {"POST", "/api/calendars/import"}, {"DELETE", "/api/calendars/items/x"}, {"GET", "/api/calendars/items/x/file"}, {"PUT", "/api/services/calendars"}} {
		r := preq(try[0], "192.168.1.20", try[1], "{}")
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("X-S71", "1")
		if w := pcall(srv, r); w.Code != 403 {
			t.Errorf("an app: %s %s: %d %s", try[0], try[1], w.Code, w.Body)
		}
	}
	if w = calDav(srv, tok, "PROPFIND", "/cal/", ""); w.Code != 401 {
		t.Fatalf("nor as a password: %d", w.Code)
	}
}

func TestCalendarsImport(t *testing.T) {
	h, srv, api := calEnv(t)
	calOn(t, h)
	_, dev := api("POST", "/api/calendars/devices", map[string]any{"name": "Phone"})
	pw := dev["password"].(string)
	get := func(id any) string { return calDav(srv, pw, "GET", "/cal/s71/"+id.(string)+"/", "").Body.String() }

	code, r := api("POST", "/api/calendars/import", calSample+"END:VCALENDAR\r\n")
	if code != 200 || r["total"] != 2.0 || r["done"] != 2.0 || r["name"] != "Family عائلة" || len(r["bad"].([]any)) != 0 {
		t.Fatalf("%d %v", code, r)
	}
	if b := get(r["id"]); !strings.Contains(b, "Late breakfast") || !strings.Contains(b, "Buy milk") && !strings.Contains(b, "Buy\r\n  milk") || !strings.Contains(b, "TRIGGER:-PT15M") {
		t.Fatal(b)
	}
	_, v := api("GET", "/api/calendars", nil)
	if it := v["items"].([]any)[0].(map[string]any); it["color"] != "#0082c9" {
		t.Fatalf("its colour: %v", it)
	}

	// One broken event doesn't stop the others, and is named.
	code, r = api("POST", "/api/calendars/import?name=Old", strings.Replace(calSample, "X-WR-CALNAME:Family عائلة\r\n", "", 1)+"BEGIN:VEVENT\r\nUID:bad\r\nDTSTART:notadate\r\nSUMMARY:Broken\\, sadly\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	if code != 200 || r["name"] != "Old" || r["total"] != 3.0 || r["done"] != 2.0 || fmt.Sprint(r["bad"]) != "[Broken, sadly]" {
		t.Fatalf("%d %v", code, r)
	}
	if b := get(r["id"]); !strings.Contains(b, "TZID:Europe/London") || !strings.Contains(b, "Late breakfast") || strings.Contains(b, "Broken") {
		t.Fatal(b)
	}

	// Many, as from a real calendar of years.
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:x\n")
	for i := range 1000 {
		fmt.Fprintf(&b, "BEGIN:VEVENT\nUID:e%d\nDTSTART:20260101T100000Z\nSUMMARY:Event %d\nEND:VEVENT\n", i, i)
	}
	b.WriteString("END:VCALENDAR\n")
	start := time.Now()
	if code, r = api("POST", "/api/calendars/import", b.String()); code != 200 || r["done"] != 1000.0 || r["name"] != "Calendar" {
		t.Fatalf("%d %v", code, r)
	}
	t.Logf("1000 events in %s", time.Since(start).Round(time.Millisecond))
	if code, _ = api("POST", "/api/calendars/import", "hello"); code != 400 {
		t.Fatalf("not a calendar: %d", code)
	}

	// The download is a whole file, and comes back in.
	id := r["id"].(string)
	req := preq("GET", "192.168.1.20", "/api/calendars/items/"+id+"/file", "")
	signedIn(t, h, req)
	w := pcall(srv, req)
	file, _ := io.ReadAll(w.Body)
	if f, err := readCalFile(file); err != nil || len(f.entries) != 1000 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("%d %v %d", w.Code, err, len(f.entries))
	}
}
