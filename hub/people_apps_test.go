package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// pplApps is a hub with the real Shelf and Flowchat, for two people.
func pplApps(t *testing.T) (h *Hub, mux http.Handler, owner *http.Cookie, share string) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node isn't installed")
	}
	apps := t.TempDir()
	_ = os.MkdirAll(filepath.Join(apps, "shelf"), 0o755)
	cmd := exec.Command("go", "build", "-o", filepath.Join(apps, "shelf", "shelf"), ".")
	cmd.Dir = "../apps/shelf"
	if out, err := cmd.CombinedOutput(); err != nil {
		if os.Getenv("CI") == "" {
			t.Skipf("Shelf can't be built here: %s", out)
		}
		t.Fatalf("Shelf can't be built: %s", out)
	}
	chat, _ := filepath.Abs("../apps/flowchat")
	if err := os.Symlink(chat, filepath.Join(apps, "flowchat")); err != nil {
		t.Fatal(err)
	}
	share = t.TempDir()
	t.Setenv("SHELF_ROOT", share)
	was := personPorts
	personPorts = freePorts(t, 10) // the tests run side by side, perhaps each with the same process number
	t.Cleanup(func() { personPorts = was })
	h0, _, _, _, _ := approvalEnv(t)
	h0.cfg.AppsDir, h0.cfg.PUID, h0.cfg.PGID = apps, os.Getuid(), os.Getgid()
	h, mux, owner = pplHub(t, h0)
	return h, mux, owner, share
}

type appAsk struct {
	cookie       *http.Cookie
	method, path string
	bearer, body string
}

func (c pplCase) app(a appAsk) (int, string) {
	c.t.Helper()
	r := httptest.NewRequest(a.method, a.path, strings.NewReader(a.body))
	r.RemoteAddr = "192.168.1.40:5000"
	r.Header.Set("X-S71", "1")
	r.Header.Set("X-Shelf", "1")
	r.Header.Set("Origin", "http://"+r.Host)
	if strings.HasPrefix(a.body, "{") {
		r.Header.Set("Content-Type", "application/json")
	}
	if a.cookie != nil {
		r.AddCookie(a.cookie)
	}
	if a.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+a.bearer)
	}
	w := httptest.NewRecorder()
	c.mux.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func (c pplCase) shelfLogin(user, pass string) (int, string) {
	c.t.Helper()
	b, _ := json.Marshal(map[string]string{"user": user, "password": pass})
	code, out := c.app(appAsk{method: "POST", path: "/app/shelf/api/login", body: string(b)})
	var v struct{ Token string }
	_ = json.Unmarshal([]byte(out), &v)
	return code, v.Token
}

// freePorts finds the first of n ports in a row that nobody uses.
func freePorts(t *testing.T, n int) int {
	t.Helper()
next:
	for range 200 {
		first := 20000 + rand.IntN(12000) // below the ones the system hands out
		for p := first; p < first+n; p++ {
			l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
			if err != nil {
				continue next
			}
			l.Close()
		}
		return first
	}
	t.Fatal("no free ports")
	return 0
}

func plainJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func appState(o *personHub, id string) string {
	p := o.apps.procs[id]
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func TestPeopleOwnApps(t *testing.T) {
	h, mux, owner, share := pplApps(t)
	c := pplCase{t, mux}
	has := func(p, want string) {
		t.Helper()
		if b, _ := os.ReadFile(filepath.Join(share, filepath.FromSlash(p))); string(b) != want {
			t.Errorf("%s holds %q, not %q", p, b, want)
		}
	}
	_ = os.WriteFile(filepath.Join(share, "secret.txt"), []byte("the owner's"), 0o600)
	_, key := c.invite(owner, "sara", "shelf", "flowchat", "office", "clip")
	sara := c.join(key, pplPass)
	_, key = c.invite(owner, "omar", "shelf", "flowchat")
	omar := c.join(key, pplPass)
	s, o := h.people.byUser("sara"), h.people.byUser("omar")
	if fi, err := os.Stat(filepath.Join(share, "People", "sara")); err != nil || !fi.IsDir() {
		t.Fatalf("no folder for sara: %v", err)
	}
	if appState(s, "shelf") != "stopped" || appState(s, "flowchat") != "stopped" {
		t.Error("an app runs before anybody opened it")
	}
	_, me := c.do(sara, "GET", "/api/me", nil)
	if js := plainJSON(me); !strings.Contains(js, `"path":"/app/shelf/"`) || !strings.Contains(js, `"id":"flowchat","name":"Flowchat","state":"running"`) {
		t.Errorf("their menu: %s", js)
	}

	// each has their own files
	if code, out := c.app(appAsk{sara, "PUT", "/app/shelf/api/upload?p=/&name=hers.txt", "", "sara's"}); code != 200 {
		t.Fatalf("upload: %d %s", code, out)
	}
	if code, out := c.app(appAsk{omar, "PUT", "/app/shelf/api/upload?p=/&name=his.txt", "", "omar's"}); code != 200 {
		t.Fatalf("upload: %d %s", code, out)
	}
	has("People/sara/hers.txt", "sara's")
	has("People/omar/his.txt", "omar's")
	if _, out := c.app(appAsk{sara, "GET", "/app/shelf/api/ls?p=/", "", ""}); !strings.Contains(out, "hers.txt") || strings.Contains(out, "his.txt") || strings.Contains(out, "secret") {
		t.Errorf("sara sees %s", out)
	}
	for _, p := range []string{"/app/shelf/files/../secret.txt", "/app/shelf/files/..%2f..%2fsecret.txt", "/app/shelf/files/%2e%2e/%2e%2e/secret.txt", "/app/shelf/files/..%5c..%5csecret.txt", "/app/shelf/api/ls?p=/../../"} {
		if _, out := c.app(appAsk{sara, "GET", p, "", ""}); strings.Contains(out, "the owner's") || strings.Contains(out, `"secret`) {
			t.Errorf("%s shows the owner's: %s", p, out)
		}
	}

	// their phones sign in to Shelf by name, and what each gets opens their own only
	code, st := c.shelfLogin("Sara", pplPass)
	if code != 200 || !strings.HasSuffix(st, "~"+s.person) {
		t.Fatalf("Shelf's sign-in: %d %q", code, st)
	}
	_, ot := c.shelfLogin("omar", pplPass)
	ls := func(tok string) (int, string) {
		return c.app(appAsk{method: "GET", path: "/app/shelf/api/ls?p=/", bearer: tok})
	}
	if code, out := ls(st); code != 200 || !strings.Contains(out, "hers.txt") {
		t.Errorf("sara's phone: %d %s", code, out)
	}
	if code, out := ls(ot); code != 200 || !strings.Contains(out, "his.txt") || strings.Contains(out, "hers.txt") {
		t.Errorf("omar's phone: %d %s", code, out)
	}
	sig, _, _ := strings.Cut(st, "~")
	for _, tok := range []string{sig + "~" + o.person, sig, sig + "~", "~" + s.person, sig + "x~" + s.person} {
		if code, out := ls(tok); code == 200 {
			t.Errorf("token %q opens %s", tok, out)
		}
	}
	if code, _ := c.shelfLogin("sara", "not her password"); code != 401 {
		t.Errorf("a wrong password: %d", code)
	}
	if code, _ := c.app(appAsk{method: "GET", path: "/app/shelf/api/ls?p=/", bearer: st, cookie: owner}); code == 200 {
		t.Error("the owner's sign-in was answered from somebody else's Shelf")
	}
	// a TV opens a link without any sign-in
	_, out := c.app(appAsk{sara, "GET", "/app/shelf/api/cast/link?p=/hers.txt", "", ""})
	var cast struct{ File string }
	_ = json.Unmarshal([]byte(out), &cast)
	if code, out := c.app(appAsk{method: "GET", path: "/app/shelf" + cast.File}); code != 200 || out != "sara's" {
		t.Errorf("the TV's link %q: %d %s", cast.File, code, out)
	}
	if code, _ := c.app(appAsk{method: "GET", path: "/app/shelf" + strings.Replace(cast.File, "~"+s.person, "~"+o.person, 1)}); code == 200 {
		t.Error("the link opens somebody else's Shelf")
	}

	// each has their own chat, and what the phone shares goes there
	say := func(who *http.Cookie, text string) {
		t.Helper()
		if code, out := c.app(appAsk{who, "POST", "/app/flowchat/api/messages", "", `{"text":"` + text + `"}`}); code/100 != 2 {
			t.Fatalf("a message: %d %s", code, out)
		}
	}
	chat := func(who *http.Cookie) string {
		_, out := c.app(appAsk{who, "GET", "/app/flowchat/api/messages", "", ""})
		return out
	}
	say(sara, "hello from sara")
	say(omar, "hello from omar")
	if out := chat(sara); !strings.Contains(out, "from sara") || strings.Contains(out, "from omar") {
		t.Errorf("sara's chat: %s", out)
	}
	// their notes are files in their own folder
	if js := plainJSON(me); !strings.Contains(js, `"path":"/app/flowchat/notes/"`) {
		t.Errorf("no Notes in her menu: %s", js)
	}
	if code, out := c.app(appAsk{sara, "PUT", "/app/flowchat/api/notefiles", "", `{"on":true,"folder":"Notes"}`}); code != 200 {
		t.Errorf("switching notes on: %d %s", code, out)
	}
	if _, out := c.app(appAsk{sara, "GET", "/app/flowchat/api/notefiles", "", ""}); !strings.Contains(out, `"cloud":false`) {
		t.Errorf("she's offered to fetch notes from a Nextcloud: %s", out)
	}
	if code, out := c.app(appAsk{sara, "POST", "/app/flowchat/api/notefiles/note", "", `{"title":"Mine","folder":"","body":"a thought"}`}); code/100 != 2 {
		t.Errorf("a note: %d %s", code, out)
	}
	has("People/sara/Notes/Mine.md", "a thought")
	if code, out := c.app(appAsk{sara, "POST", "/app/flowchat/api/notefiles/nextcloud", "", `{"url":"http://127.0.0.1:1","user":"a","pass":"b"}`}); code != 403 {
		t.Errorf("she can have the server ask around the network: %d %s", code, out)
	}
	if code, out := c.app(appAsk{omar, "GET", "/app/flowchat/api/notefiles/note?p=Mine.md", "", ""}); code == 200 {
		t.Errorf("omar reads her note: %s", out)
	}
	if code, out := c.app(appAsk{omar, "PUT", "/app/flowchat/api/notefiles", "", `{"on":true,"folder":"../sara/Notes"}`}); code == 200 {
		t.Errorf("omar keeps his notes in her folder: %s", out)
	}
	_, lg := c.do(nil, "POST", "/api/app/login", map[string]any{"user": "sara", "password": pplPass, "device": "Her phone", "kind": "android"})
	tok, _ := lg["token"].(string)
	if _, out := c.app(appAsk{method: "GET", path: "/api/share/targets", bearer: tok}); out != `{"documents":false,"flowchat":true,"notes":true,"shelf":true}`+"\n" {
		t.Errorf("what her phone can share to: %s", out)
	}
	if code, out := c.app(appAsk{method: "POST", path: "/api/share/shelf?dir=&name=shared.txt", bearer: tok, body: "from the phone"}); code != 200 {
		t.Errorf("sharing to Shelf: %d %s", code, out)
	}
	has("People/sara/shared.txt", "from the phone")
	if code, out := c.app(appAsk{method: "POST", path: "/api/share/flowchat", bearer: tok, body: `{"text":"shared words"}`}); code/100 != 2 || !strings.Contains(chat(sara), "shared words") {
		t.Errorf("sharing to Flowchat: %d %s", code, out)
	}
	if code, out := c.app(appAsk{method: "POST", path: "/api/share/shelf?dir=../omar&name=x.txt", bearer: tok, body: "x"}); code == 200 {
		t.Errorf("shared into another folder: %s", out)
	}

	// Office works on the same folder, and shows who else has a document open
	_ = os.WriteFile(filepath.Join(share, "People", "sara", "plan.docx"), []byte("v1"), 0o644)
	_ = os.WriteFile(filepath.Join(share, "People", "omar", "his.docx"), []byte("v1"), 0o644)
	if _, out := c.app(appAsk{sara, "GET", "/api/office/list?path=", "", ""}); !strings.Contains(out, "plan.docx") || strings.Contains(out, "his.docx") {
		t.Errorf("her documents: %s", out)
	}
	if code, out := c.app(appAsk{omar, "GET", "/api/office/list?path=", "", ""}); code != 403 {
		t.Errorf("Office isn't open to omar: %d %s", code, out)
	}
	_ = os.Symlink(filepath.Join(share, "secret.txt"), filepath.Join(share, "People", "sara", "link.docx"))
	if code, out := c.app(appAsk{sara, "GET", "/api/office/file?path=link.docx", "", ""}); code == 200 {
		t.Errorf("a link leads out of her folder: %s", out)
	}
	lock := func(who *http.Cookie, path string) string {
		_, out := c.app(appAsk{who, "POST", "/api/office/lock?tab=1&path=" + path, "", ""})
		return out
	}
	lock(owner, "People/sara/plan.docx")
	if out := lock(sara, "plan.docx"); !strings.Contains(out, `"who"`) {
		t.Errorf("she doesn't see that the owner has it open: %s", out)
	}

	// they stop when nobody uses them, and come back with everything
	s.apps.rest(time.Now().Add(personAppIdle - time.Minute))
	if appState(s, "flowchat") != "running" {
		t.Error("stopped too soon")
	}
	p := s.apps.procs["flowchat"]
	p.mu.Lock()
	p.using++ // a page that's open
	p.mu.Unlock()
	s.apps.rest(time.Now().Add(personAppIdle + time.Minute))
	if appState(s, "flowchat") != "running" || appState(s, "shelf") != "stopped" {
		t.Errorf("after a while: Flowchat, in use, %s; Shelf %s", appState(s, "flowchat"), appState(s, "shelf"))
	}
	p.mu.Lock()
	p.using--
	p.mu.Unlock()
	s.apps.rest(time.Now().Add(personAppIdle + time.Minute))
	if appState(s, "flowchat") != "stopped" {
		t.Error("Flowchat still runs")
	}
	if out := chat(sara); !strings.Contains(out, "from sara") {
		t.Errorf("her messages are gone: %s", out)
	}
	if code, _ := ls(st); code != 200 {
		t.Errorf("her phone has to sign in again after a rest: %d", code)
	}

	// a backup holds their chats, not the pictures Shelf made; it pauses their apps meanwhile
	_ = os.WriteFile(filepath.Join(s.cfg.ConfigDir, "shelf", "thumb.jpg"), []byte("x"), 0o644)
	resume := h.people.Pause()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	if _, err := s.apps.use(ctx, p); !errors.Is(err, errAppBusy) || appState(s, "flowchat") != "stopped" {
		t.Errorf("while paused: %v, %s", err, appState(s, "flowchat"))
	}
	cancel()
	h.people.Apply() // a change meanwhile doesn't wait for it
	resume()
	name, err := h.backups.run(&Job{}, "full", h.backups.parts())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(name)
	if len(b) == 0 {
		b, _ = os.ReadFile(filepath.Join(h.cfg.BackupDir, name))
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if all := strings.Join(names, "\n"); !strings.Contains(all, "people/"+s.person+"/flowchat/messages.jsonl") || strings.Contains(all, "/shelf/") {
		t.Errorf("the backup has:\n%s", all)
	}
	if out := chat(sara); !strings.Contains(out, "from sara") {
		t.Errorf("after the backup: %s", out)
	}

	// Shelf's sign-ins end with a sign-out everywhere, and with a new password
	if code, _ := c.do(owner, "POST", "/api/people/"+s.person+"/signout", nil); code != 200 {
		t.Fatal(code)
	}
	if code, _ := ls(st); code != 401 {
		t.Errorf("her phone after a sign-out everywhere: %d", code)
	}
	if code, _ := ls(ot); code != 200 {
		t.Errorf("omar's phone was signed out too: %d", code)
	}
	_, _, sara = c.login("sara", pplPass, "")
	_, st = c.shelfLogin("sara", pplPass)
	if code, out := c.do(sara, "PUT", "/api/account/password", map[string]any{"current": pplPass, "password": pplPass + " now"}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if code, _ := ls(st); code != 401 {
		t.Errorf("her phone after a new password: %d", code)
	}

	// with an authenticator app the folder sync needs a password made for it, which opens nothing else
	if err := h.people.change(s.person, func(x *Person) error { x.TOTP = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"; return nil }); err != nil {
		t.Fatal(err)
	}
	if code, _ := c.shelfLogin("sara", pplPass+" now"); code != 401 {
		t.Errorf("Shelf's sign-in without a code: %d", code)
	}
	ap := newCalPassword()
	_ = h.people.change(s.person, func(x *Person) error { x.AppPass = hashToken(calPlain(ap)); return nil })
	code, st = c.shelfLogin("sara", ap)
	if code != 200 {
		t.Errorf("with the password for apps: %d", code)
	}
	if code, _, _ := c.login("sara", ap, ""); code == 200 {
		t.Error("the password for apps opens RaidPilot")
	}
	if code, _ := c.app(appAsk{sara, "DELETE", "/api/account/app-password", "", ""}); code != 200 {
		t.Errorf("taking it away: %d", code)
	}
	if code, _ := ls(st); code != 401 {
		t.Errorf("her phone after it was taken away: %d", code)
	}

	// another folder: her Shelf shows that one from then on
	put := func(id string, body map[string]any) (int, string) {
		body["code"] = "testpass123"
		code, out := c.do(owner, "PUT", "/api/people/"+id, body)
		return code, plainJSON(out)
	}
	_ = os.Symlink("/etc", filepath.Join(share, "elsewhere"))
	_ = os.WriteFile(filepath.Join(share, "a file"), nil, 0o644)
	for _, f := range []string{"/", "../..", "People", "People/omar", "people/OMAR/x", ".hidden", "Family/.trash", "elsewhere", "elsewhere/x", "a file", "a\x01b"} {
		if code, out := put(s.person, map[string]any{"folder": f}); code == 200 {
			t.Errorf("folder %q was taken: %.80s", f, out)
		}
	}
	if code, out := c.do(owner, "PUT", "/api/people/"+s.person, map[string]any{"folder": "Family/Sara"}); code != 403 {
		t.Errorf("another folder without the code: %d %v", code, out)
	}
	c.app(appAsk{sara, "GET", "/app/shelf/api/ls?p=/", "", ""})
	if code, out := put(s.person, map[string]any{"folder": "Family/Sara"}); code != 200 || !strings.Contains(out, `"folder":"Family/Sara"`) {
		t.Fatalf("another folder: %d %s", code, out)
	}
	if code, out := c.app(appAsk{sara, "PUT", "/app/shelf/api/upload?p=/&name=new.txt", "", "in the new one"}); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	has("Family/Sara/new.txt", "in the new one")
	if code, _ := put(s.person, map[string]any{"folder": ""}); code != 200 || h.store.Get().People[0].Folder != "" {
		t.Errorf("back to the usual folder: %d", code)
	}

	// closed: by the owner for her, and for everybody
	c.app(appAsk{sara, "GET", "/app/shelf/api/ls?p=/", "", ""})
	chat(sara)
	if code, _ := put(s.person, map[string]any{"may": []string{"flowchat"}}); code != 200 {
		t.Fatal(code)
	}
	if code, _ := c.app(appAsk{sara, "GET", "/app/shelf/api/ls?p=/", "", ""}); code != 403 || appState(s, "shelf") != "stopped" {
		t.Errorf("Shelf closed to her: %d, %s", code, appState(s, "shelf"))
	}
	// Flowchat goes on, without the notes: they were in what Shelf showed her
	if out := chat(sara); !strings.Contains(out, "from sara") {
		t.Errorf("her chat went with Shelf: %s", out)
	}
	if code, out := c.app(appAsk{sara, "GET", "/app/flowchat/api/notefiles/note?p=Mine.md", "", ""}); code != 404 {
		t.Errorf("her notes are still there: %d %s", code, out)
	}
	if _, me := c.do(sara, "GET", "/api/me", nil); strings.Contains(plainJSON(me), "flowchat/notes") {
		t.Error("Notes is still in her menu")
	}
	if code, _ := c.shelfLogin("sara", pplPass+" now"); code == 200 || code == 403 {
		t.Errorf("Shelf's sign-in tells that she's somebody here: %d", code)
	}
	chat(omar)
	if err := h.store.Update(func(st *State) error { st.Off = append(st.Off, "flowchat"); return nil }); err != nil {
		t.Fatal(err)
	}
	h.people.Follow()
	if code, _ := c.app(appAsk{omar, "GET", "/app/flowchat/api/messages", "", ""}); code != 503 || appState(o, "flowchat") != "stopped" {
		t.Errorf("Flowchat switched off: %d, %s", code, appState(o, "flowchat"))
	}

	// taken out: the files stay in the owner's Shelf
	if code, _ := c.app(appAsk{omar, "GET", "/app/shelf/api/ls?p=/", "", ""}); code != 200 {
		t.Fatal(code)
	}
	if code, _ := c.do(owner, "POST", "/api/people/"+o.person+"/remove", map[string]any{"code": "testpass123"}); code != 200 {
		t.Fatal(code)
	}
	if appState(o, "shelf") != "stopped" {
		t.Error("a removed person's Shelf still runs")
	}
	has("People/omar/his.txt", "omar's")
	if o.shelfRoot() == filepath.Join(share, "People") || o.filesReady() == nil {
		t.Errorf("a request that was on its way now sees %s", o.shelfRoot())
	}
	if code, _ := ls(ot); code == 200 {
		t.Error("a removed person's phone still gets in")
	}
}

// Ports are handed out again, and never to two people.
func TestPeoplePorts(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	ports := func() map[int]bool {
		out := map[int]bool{}
		for _, o := range h.people.each() {
			for _, d := range o.apps.Defs() {
				if out[d.Port] {
					t.Errorf("port %d twice", d.Port)
				}
				if d.Port < 47900 || d.Port > 47999 {
					t.Errorf("port %d", d.Port)
				}
				out[d.Port] = true
			}
		}
		return out
	}
	var ids []string
	for _, u := range []string{"aa", "bb", "cc"} {
		id, _ := c.invite(owner, u)
		ids = append(ids, id)
	}
	if n := len(ports()); n != 6 {
		t.Fatalf("%d ports", n)
	}
	c.do(owner, "POST", "/api/people/"+ids[1]+"/remove", map[string]any{"code": "testpass123"})
	c.invite(owner, "dd")
	if p := ports(); len(p) != 6 || p[47906] {
		t.Errorf("the free ones weren't used again: %v", p)
	}
	for _, p := range []string{"47900", "47999"} {
		if ownPortErr(p, map[string]string{}) == nil {
			t.Errorf("an app of the owner's can take %s", p)
		}
	}
}
