package main

import (
	"encoding/json"
	"fmt"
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

// smbEnv: the phone-prompt test hub with the file shares watched, and a clock to move.
func smbEnv(t *testing.T, s SMBSettings) (*Hub, *SMBWatch, http.Handler, *time.Time, *[]func()) {
	t.Helper()
	h, _, _, _, timers := approvalEnv(t)
	setApprovals(h, ApprovalSettings{SignIns: "off", Timeout: 10})
	h.smb = newSMBWatch(h, filepath.Join(t.TempDir(), "smb-devices.json"))
	now := time.Now()
	h.smb.now = func() time.Time { return now }
	s.Set = true
	_ = h.store.Update(func(st *State) error { st.SMB.Settings = s; return nil })
	mux := http.NewServeMux()
	h.approvalRoutes(mux)
	h.smbRoutes(mux)
	return h, h.smb, mux, &now, timers
}

type smbPC struct{ addr, user, shares string }

// status is what "smbstatus -p --json; smbstatus -S --json" prints (Samba 4.19) for these.
func status(cs ...smbPC) string {
	var ss, ts []string
	for i, c := range cs {
		ss = append(ss, fmt.Sprintf(`"%d":{"session_id":"%d","server_id":{"pid":"%d"},"uid":99,"username":%q,"remote_machine":%q,"hostname":"ipv4:%s:49114","session_dialect":"SMB3_11"}`, i, i, i, c.user, c.addr, c.addr))
		ts = append(ts, fmt.Sprintf(`"9%d":{"service":"IPC$","session_id":"%d","machine":%q}`, i, i, c.addr))
		for j, s := range strings.Fields(c.shares) {
			ts = append(ts, fmt.Sprintf(`"%d%d":{"service":%q,"session_id":"%d","machine":%q}`, i, j, s, i, c.addr))
		}
	}
	return `{"version":"4.19.5","sessions":{` + strings.Join(ss, ",") + "}}\n\n" + `{"version":"4.19.5","tcons":{` + strings.Join(ts, ",") + "}}\n"
}

func authLine(at time.Time, addr, user, pc, st string) string {
	return fmt.Sprintf(`  {"timestamp":"%s","type":"Authentication","Authentication":{"version":{"major":1,"minor":3},"eventId":4625,"status":%q,"localAddress":"ipv4:192.168.1.2:445","remoteAddress":"ipv4:%s:51952","serviceDescription":"SMB2","authDescription":null,"clientDomain":"WORKGROUP","clientAccount":%q,"workstation":%q,"becameAccount":null}}`,
		at.UTC().Format("2006-01-02T15:04:05.000000-0700"), st, addr, user, pc) + "\n"
}

// report hands the hub one report from the helper.
func report(t *testing.T, w *SMBWatch, st, neigh, auth string, blocked ...string) {
	t.Helper()
	var snap smbSnapshot
	if err := snap.readStatus([]byte(st)); err != nil {
		t.Fatal(err)
	}
	snap.neigh, snap.events = parseNeigh([]byte(neigh)), parseSMBAuth([]byte(auth))
	w.handle(smbReport{At: w.now().Unix(), Running: true, JSON: true, Log: true, Blocked: blocked}, snap)
}

func neighOf(pairs ...string) string {
	var b strings.Builder
	for i := 0; i < len(pairs); i += 2 {
		b.WriteString(pairs[i] + " dev br0 lladdr " + pairs[i+1] + " REACHABLE\n")
	}
	return b.String()
}

const (
	mac1 = "52:54:00:00:00:01"
	mac2 = "52:54:00:00:00:02"
	mac3 = "52:54:00:00:00:03"
)

func shareText(h *Hub) []string {
	var out []string
	for _, p := range h.approvals.Pending() {
		out = append(out, p["title"].(string)+" | "+p["text"].(string))
	}
	return out
}

func TestSharesLearnQuietly(t *testing.T) {
	h, w, _, now, _ := smbEnv(t, SMBSettings{On: true, Learn: 3, Wrong: 5})
	pc := smbPC{"192.168.1.20", "bob", "media docs"}
	n := neighOf("192.168.1.20", mac1, "192.168.1.21", mac2)
	report(t, w, status(pc), n, "")
	*now = now.Add(48 * time.Hour)
	report(t, w, status(pc, smbPC{"192.168.1.21", "nobody", "media"}), n, "")
	if p := shareText(h); len(p) != 0 {
		t.Fatalf("the first days are quiet: %v", p)
	}
	if len(w.known) != 2 || w.known[0].New || w.known[1].New {
		t.Fatalf("both are remembered: %+v", w.known)
	}
	// after that, a new one is asked about, once its shares had time to show up
	*now = now.Add(48 * time.Hour)
	st := status(pc, smbPC{"192.168.1.30", "alice", "docs"})
	n += neighOf("192.168.1.30", mac3)
	report(t, w, st, n, authLine(*now, "192.168.1.30", "alice", "STRANGER", "NT_STATUS_OK"))
	if p := shareText(h); len(p) != 0 {
		t.Fatalf("waits a little: %v", p)
	}
	*now = now.Add(10 * time.Second)
	report(t, w, st, n, "")
	p := shareText(h)
	if len(p) != 1 || !strings.HasPrefix(p[0], "New computer on your file shares | STRANGER at 192.168.1.30 connected as alice to docs. It hasn't been here before.") {
		t.Fatalf("%v", p)
	}
	for i := 0; i < 5; i++ {
		*now = now.Add(10 * time.Second)
		report(t, w, st, n, "")
	}
	if p := shareText(h); len(p) != 1 {
		t.Fatalf("one prompt: %v", p)
	}
	id := h.approvals.Pending()[0]["id"].(string)
	if got := fmt.Sprint(h.approvals.Pending()[0]["answers"]); got != "[me block panic]" {
		t.Fatalf("the buttons Shelf shows: %s", got)
	}
	if res, err := h.approvals.Answer(id, "me", "", "", "Pixel 7"); err != nil || !strings.Contains(res, "remembered") {
		t.Fatalf("%q %v", res, err)
	}
	// gone and back the next day, at another address: the network card says it's the same one
	*now = now.Add(24 * time.Hour)
	report(t, w, status(pc), n, "")
	report(t, w, status(pc, smbPC{"192.168.1.44", "alice", "docs"}), neighOf("192.168.1.20", mac1, "192.168.1.44", mac3), "")
	*now = now.Add(20 * time.Second)
	report(t, w, status(pc, smbPC{"192.168.1.44", "alice", "docs"}), neighOf("192.168.1.20", mac1, "192.168.1.44", mac3), "")
	if p := shareText(h); len(p) != 0 {
		t.Fatalf("a new address from the router isn't a new computer: %v", p)
	}
	// its old address with another card is another computer
	st = status(smbPC{"192.168.1.30", "alice", "docs"})
	report(t, w, st, neighOf("192.168.1.30", "52:54:00:00:00:99"), "")
	*now = now.Add(20 * time.Second)
	report(t, w, st, neighOf("192.168.1.30", "52:54:00:00:00:99"), "")
	if p := shareText(h); len(p) != 1 || !strings.Contains(p[0], "A device at 192.168.1.30") {
		t.Fatalf("a known address with another network card: %v", p)
	}
	// what it learned is there after a restart
	w.save(*now)
	if w2 := newSMBWatch(h, w.path); len(w2.known) != len(w.known) || w2.since != w.since {
		t.Fatalf("saved: %+v", w2.known)
	}
}

func TestSharesNoLearning(t *testing.T) {
	h, w, _, now, _ := smbEnv(t, SMBSettings{On: true, Learn: 0})
	pc := smbPC{"192.168.1.20", "bob", "media"}
	report(t, w, status(pc), "", "")
	*now = now.Add(time.Minute)
	report(t, w, status(pc), "", "")
	if p := shareText(h); len(p) != 0 {
		t.Fatalf("already connected when it was turned on: %v", p)
	}
	report(t, w, status(pc, smbPC{"192.168.1.21", "nobody", "media"}), "", "")
	*now = now.Add(time.Minute)
	report(t, w, status(pc, smbPC{"192.168.1.21", "nobody", "media"}), "", "")
	if p := shareText(h); len(p) != 1 || !strings.Contains(p[0], "connected as a guest to media") {
		t.Fatalf("%v", p)
	}
	// a short visit nobody saw in smbstatus is in the sign-in log
	auth := authLine(*now, "192.168.1.22", "Owner", "LAPTOP", "NT_STATUS_NO_SUCH_USER")
	report(t, w, status(pc), "", auth)
	*now = now.Add(time.Minute)
	report(t, w, status(pc), "", auth)
	if p := shareText(h); len(p) != 2 || !strings.Contains(strings.Join(p, "\n"), "LAPTOP at 192.168.1.22 tried to sign in as Owner, which isn't a user here") {
		t.Fatalf("%v", p)
	}
}

func TestSharesAway(t *testing.T) {
	h, w, _, now, _ := smbEnv(t, SMBSettings{On: true, Learn: 0, Away: true})
	setApprovals(h, ApprovalSettings{SignIns: "off", Timeout: 10, Away: awayNow()})
	pc := smbPC{"192.168.1.20", "bob", "media"}
	report(t, w, status(pc), "", "") // connected all along
	report(t, w, status(), "", "")
	*now = now.Add(31 * time.Minute)
	setApprovals(h, ApprovalSettings{SignIns: "off", Timeout: 10, Away: []AwayRange{{From: now.Hour(), To: (now.Hour() + 2) % 24}}})
	report(t, w, status(), "", "")
	report(t, w, status(pc), "", "")
	*now = now.Add(10 * time.Second)
	report(t, w, status(pc), "", "")
	if p := shareText(h); len(p) != 1 || !strings.Contains(p[0], "File shares used while you're away") || !strings.Contains(p[0], "bob to media, during your away hours") {
		t.Fatalf("%v", p)
	}
	// the hub restarting at night doesn't ask about everything that's connected
	_, _ = h.approvals.Answer(h.approvals.Pending()[0]["id"].(string), "me", "", "", "x")
	w.save(*now)
	w2 := newSMBWatch(h, w.path)
	*now = now.Add(13 * time.Hour)
	w2.now = w.now
	setApprovals(h, ApprovalSettings{SignIns: "off", Timeout: 10, Away: []AwayRange{{From: now.Hour(), To: (now.Hour() + 1) % 24}}})
	report(t, w2, status(pc), "", "")
	*now = now.Add(10 * time.Second)
	report(t, w2, status(pc), "", "")
	if p := shareText(h); len(p) != 0 {
		t.Fatalf("after a restart: %v", p)
	}
}

func TestSharesWrongPasswords(t *testing.T) {
	h, w, _, now, _ := smbEnv(t, SMBSettings{On: true, Learn: 3, Wrong: 5})
	old := strings.Repeat(authLine(now.Add(-time.Hour), "192.168.1.66", "bob", "OLD", "NT_STATUS_WRONG_PASSWORD"), 9)
	report(t, w, status(), "", old)
	auth := old
	// a PC trying its own user name over and over isn't guessing
	for i := 0; i < 20; i++ {
		auth += authLine(now.Add(time.Duration(i)*time.Millisecond), "192.168.1.21", "Owner", "DESKTOP", "NT_STATUS_NO_SUCH_USER")
	}
	for i := 0; i < 4; i++ {
		auth += authLine(now.Add(time.Duration(i)*time.Millisecond), "192.168.1.66", "bob", "EVIL", "NT_STATUS_WRONG_PASSWORD")
	}
	report(t, w, status(), "", auth)
	report(t, w, status(), "", auth) // the same lines again don't count twice
	if p := shareText(h); len(p) != 0 {
		t.Fatalf("four are not five: %v", p)
	}
	auth += authLine(now.Add(time.Second), "192.168.1.66", "admin", "EVIL", "NT_STATUS_WRONG_PASSWORD")
	report(t, w, status(), "", auth)
	if p := shareText(h); len(p) != 1 || !strings.HasPrefix(p[0], "Wrong passwords on your file shares | EVIL at 192.168.1.66 tried 5 wrong passwords in the last 10 minutes, as bob, admin.") {
		t.Fatalf("also while learning: %v", p)
	}
	id := h.approvals.Pending()[0]["id"].(string)
	if res, _ := h.approvals.Answer(id, "me", "", "", "x"); !strings.Contains(res, "for a day") {
		t.Fatal(res)
	}
	*now = now.Add(2 * time.Hour)
	for i := 0; i < 30; i++ {
		auth += authLine(now.Add(time.Duration(i)*time.Millisecond), "192.168.1.66", "bob", "EVIL", "NT_STATUS_WRONG_PASSWORD")
	}
	report(t, w, status(), "", auth)
	if p := shareText(h); len(p) != 0 {
		t.Fatalf("hushed: %v", p)
	}
}

func TestSharesBlockAndUndo(t *testing.T) {
	h, w, mux, now, timers := smbEnv(t, SMBSettings{On: true, Learn: 0, Then: "block"})
	report(t, w, status(), "", "")
	bad := smbPC{"192.168.1.30", "alice", "docs"}
	n := neighOf("192.168.1.30", mac3, "fd00::30", mac3, "192.168.1.20", mac1)
	st := strings.Replace(status(bad, smbPC{"fd00::30", "alice", "docs"}), "ipv4:fd00::30", "ipv6:fd00::30", 1)
	report(t, w, st, n, "")
	*now = now.Add(10 * time.Second)
	report(t, w, st, n, "")
	if len(h.approvals.Pending()) != 1 {
		t.Fatalf("IPv4 and IPv6 of one network card are one computer: %v", shareText(h))
	}
	b := fmt.Sprintf(`{"at":%d,"version":3,"smb":true,"nfs":false}`, time.Now().Unix())
	_ = os.MkdirAll(h.hostDir(), 0o755)
	_ = os.WriteFile(filepath.Join(h.hostDir(), "helper.json"), []byte(b), 0o644)
	(*timers)[len(*timers)-1]() // nobody answers
	want := func() string {
		b, _ := os.ReadFile(filepath.Join(h.hostDir(), "smb-want"))
		return string(b)
	}
	if !strings.Contains(want(), "block 192.168.1.30\n") || !strings.Contains(want(), "block fd00::30\n") || !strings.HasSuffix(want(), "\nend\n") {
		t.Fatalf("both addresses are blocked: %q", want())
	}
	if r := h.store.Get().Approvals.Recent; len(r) != 1 || !strings.HasPrefix(r[0].Result, "No answer: blocked: ") {
		t.Fatalf("%+v", r)
	}
	// the same network card at a new address
	report(t, w, status(smbPC{"192.168.1.77", "alice", "docs"}), neighOf("192.168.1.77", mac3), "", "192.168.1.30", "fd00::30")
	*now = now.Add(10 * time.Second)
	report(t, w, status(smbPC{"192.168.1.77", "alice", "docs"}), neighOf("192.168.1.77", mac3), "", "192.168.1.30", "fd00::30")
	if p := shareText(h); len(p) != 1 || !strings.Contains(p[0], "A blocked computer is back") || !strings.Contains(p[0], "is back at 192.168.1.77") {
		t.Fatalf("%v", p)
	}
	call := func(method, path, body string, app bool) *httptest.ResponseRecorder {
		r := preq(method, "192.168.1.20", path, body)
		if app {
			tok, _ := h.auth.NewAppSession(r, "Extension", "")
			r.Header.Set("Authorization", "Bearer "+tok)
			r.Header.Set("X-S71", "1")
		} else {
			signedIn(t, h, r)
		}
		return pcall(mux, r)
	}
	if w := call("GET", "/api/server/shares", "", false); w.Code != 200 || !strings.Contains(w.Body.String(), `"addr":"192.168.1.30"`) || !strings.Contains(w.Body.String(), `"state":"on"`) {
		t.Fatalf("listed: %d %s", w.Code, w.Body)
	}
	if w := call("POST", "/api/server/shares/undo", `{"addr":"192.168.1.30"}`, false); w.Code != 403 {
		t.Fatalf("undoing takes the password: %d", w.Code)
	}
	if w := call("POST", "/api/server/shares/undo", `{"addr":"192.168.1.30","code":"testpass123"}`, false); w.Code != 200 {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	if strings.Contains(want(), "192.168.1.30") || !strings.Contains(want(), "fd00::30") {
		t.Fatalf("undone: %q", want())
	}
	for _, a := range []string{"127.0.0.1", "::1", "0.0.0.0", "192.168.1.0/24", "*", "ALL", "$(reboot)", "", "224.0.0.1"} {
		if w := call("POST", "/api/server/shares/block", string(mustJSON(map[string]string{"addr": a})), false); w.Code != 409 {
			t.Fatalf("block %q: %d %s", a, w.Code, w.Body)
		}
	}
	if w := call("POST", "/api/server/shares/block", `{"addr":"::ffff:192.168.1.55"}`, false); w.Code != 200 || !strings.Contains(want(), "block 192.168.1.55\n") {
		t.Fatalf("block from the page: %d %q", w.Code, want())
	}
	// an app's token gets nowhere, with the password or without
	before := want()
	for _, c := range [][3]string{{"GET", "/api/server/shares", ""}, {"PUT", "/api/server/shares/settings", `{"settings":{"on":false},"code":"testpass123"}`},
		{"POST", "/api/server/shares/block", `{"addr":"192.168.1.20"}`}, {"POST", "/api/server/shares/undo", `{"addr":"fd00::30","code":"testpass123"}`},
		{"POST", "/api/server/shares/forget", `{"id":"` + w.known[0].ID + `"}`}} {
		if w := call(c[0], c[1], c[2], true); w.Code != 403 {
			t.Fatalf("an app: %s %s: %d %s", c[0], c[1], w.Code, w.Body)
		}
	}
	if want() != before || !h.store.Get().SMB.Settings.On {
		t.Fatal("an app changed something")
	}
}

// The prompts' answers over the API: the phone that was set up, or a browser; no other app.
func TestSharesAnswerNeedsThePhone(t *testing.T) {
	h, w, mux, now, _ := smbEnv(t, SMBSettings{On: true, Learn: 0})
	report(t, w, status(), "", "")
	st := status(smbPC{"192.168.1.30", "alice", "docs"})
	report(t, w, st, "", "")
	*now = now.Add(10 * time.Second)
	report(t, w, st, "", "")
	id := h.approvals.Pending()[0]["id"].(string)
	answer := func(tok, ans string) *httptest.ResponseRecorder {
		r := preq("POST", "192.168.1.40", "/api/approvals/"+id, `{"answer":"`+ans+`","key":"kphone","sig":""}`)
		r.Header.Set("X-S71", "1")
		r.Header.Set("Authorization", "Bearer "+tok)
		return pcall(mux, r)
	}
	phone, ps := h.auth.NewAppSession(httptest.NewRequest("POST", "/", nil), "Pixel 7", "android")
	_ = h.store.Update(func(s *State) error {
		s.UnlockKeys[0].Session = ps.ID
		s.UnlockKeys[0].Added = now.UnixMilli()
		return nil
	})
	fake, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/", nil), "Pixel 7", "android") // same name, only the app password
	desk, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/", nil), "PC", "windows")
	for _, tok := range []string{fake, desk} {
		for _, ans := range []string{"me", "block"} {
			if w := answer(tok, ans); w.Code != 403 || !strings.Contains(w.Body.String(), "signed out") {
				t.Fatalf("another app answered %s: %d %s", ans, w.Code, w.Body)
			}
		}
	}
	if len(h.store.Get().SMB.Blocked) != 0 || len(h.approvals.Pending()) != 1 {
		t.Fatal("nothing changed")
	}
	if w := answer(phone, "block"); w.Code != 200 || !strings.Contains(w.Body.String(), "Not blocked yet") {
		t.Fatalf("the phone; no helper runs in this test: %d %s", w.Code, w.Body)
	}
	if b := h.store.Get().SMB.Blocked; len(b) != 1 || b[0].Addr != "192.168.1.30" || b[0].User != "alice" {
		t.Fatalf("%+v", b)
	}
	// a phone set up before the hub kept its sign-in: the sign-in that was there then
	_ = h.store.Update(func(s *State) error { s.UnlockKeys[0].Session = ""; return nil })
	h.approvals.add(&Approval{Kind: "share", IP: "192.168.1.31"})
	id = h.approvals.Pending()[0]["id"].(string)
	*now = now.Add(time.Hour)
	if w := answer(phone, "me"); w.Code != 200 {
		t.Fatalf("set up earlier: %d %s", w.Code, w.Body)
	}
	_ = h.store.Update(func(s *State) error { s.UnlockKeys[0].Added = 1; return nil })
	h.approvals.add(&Approval{Kind: "share", IP: "192.168.1.31"})
	id = h.approvals.Pending()[0]["id"].(string)
	if w := answer(phone, "me"); w.Code != 403 {
		t.Fatalf("a sign-in from after it was set up: %d", w.Code)
	}
}

func TestSharesNoStorm(t *testing.T) {
	h, w, _, now, timers := smbEnv(t, SMBSettings{On: true, Learn: 0})
	report(t, w, status(), "", "")
	var cs []smbPC
	for i := 0; i < 40; i++ {
		cs = append(cs, smbPC{fmt.Sprintf("192.168.1.%d", 100+i), "nobody", "media"})
	}
	total := 0
	for i := 0; i < 60; i++ { // ten minutes, nobody answering
		report(t, w, status(cs...), "", "")
		*now = now.Add(10 * time.Second)
		if n := len(h.approvals.Pending()); n > smbMaxOpen {
			t.Fatalf("%d prompts at once", n)
		}
		if i%10 == 9 {
			for _, f := range (*timers)[total:] {
				f()
			}
			total = len(*timers)
		}
	}
	if total != smbMaxHour {
		t.Fatalf("%d prompts in an hour", total)
	}
	n := 0
	for _, d := range w.known {
		if d.New && d.Asked == 0 {
			n++
		}
	}
	if n != 40-smbMaxHour {
		t.Fatalf("the others stay on the list as new: %d", n)
	}
}

func TestSharesUntrustedText(t *testing.T) {
	bad := "PC\n<img src=x>\u202e\u0000\u200bok" + strings.Repeat("A", 200)
	b, _ := json.Marshal(bad)
	var snap smbSnapshot
	if err := snap.readStatus([]byte(`{"sessions":{"1":{"username":` + string(b) + `,"remote_machine":` + string(b) + `,"hostname":"ipv4:192.168.1.9:1"},
		"2":{"username":"x","hostname":"ipv4:$(reboot):1"},"3":{"username":7,"remote_machine":null,"hostname":"ipv4:192.168.1.10:1"}}}`)); err != nil {
		t.Fatal(err)
	}
	if len(snap.sessions) != 2 {
		t.Fatalf("%+v", snap.sessions)
	}
	s := snap.sessions[0]
	if strings.ContainsAny(s.name+s.user, "\n\x00\u202e\u200b") || len([]rune(s.name)) > 40 || !strings.HasPrefix(s.name, "PC <img src=x>ok") && !strings.HasPrefix(s.name, "PC<img src=x>ok") {
		t.Fatalf("%q", s.name)
	}
	// a name that looks like a log line stays inside its JSON string
	ev := parseSMBAuth([]byte(authLine(time.Now(), "192.168.1.9", "bob\n"+authLine(time.Now(), "192.168.1.1", "x", "y", "NT_STATUS_OK"), "z", "NT_STATUS_WRONG_PASSWORD")))
	if len(ev) != 1 || ev[0].addr != "192.168.1.9" {
		t.Fatalf("%+v", ev)
	}
	for in, want := range map[string]string{"ipv4:192.168.1.5:49114": "192.168.1.5", "ipv6:fd00::5:49114": "fd00::5", "ipv6:::ffff:192.168.1.5:445": "192.168.1.5", "ipv4:../../etc:1": "", "unix:/run/x": "", "": ""} {
		if got := smbAddr(in); got != want {
			t.Fatalf("%q: %q", in, got)
		}
	}
	for in, want := range map[string]string{"192.168.1.5": "192.168.1.5", "172.17.4.5/16": "172.17.0.0/16", "52:54:00:AA:BB:CC": "52:54:00:aa:bb:cc", "LAPTOP": "", "192.168.1.": ""} {
		if got, err := parseQuiet(in); got != want || (err == nil) != (want != "") {
			t.Fatalf("quiet %q: %q %v", in, got, err)
		}
	}
	if !quietSMB([]string{"172.17.0.0/16", mac1}, "172.17.0.9", "") || !quietSMB([]string{mac1}, "192.168.1.5", mac1) || quietSMB([]string{"172.17.0.0/16", mac1}, "192.168.1.5", mac2) {
		t.Fatal("quiet list")
	}
}

// The helper's part, with stand-ins for Samba's commands and folders of its own.
func TestHelperShares(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	h, _ := serverEnv(t)
	h.smb = newSMBWatch(h, filepath.Join(t.TempDir(), "smb-devices.json"))
	sc, err := h.helperScript()
	if err != nil {
		t.Fatal(err)
	}
	dir, d := t.TempDir(), h.hostDir()
	_ = os.MkdirAll(d, 0o755)
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	scr := write("helper.sh", strings.ReplaceAll(sc, h.hostDirOnServer(), d))
	calls := filepath.Join(dir, "calls")
	evil := `"; touch ` + dir + `/owned; $(touch ` + dir + `/owned)`
	evilJSON, _ := json.Marshal(evil)
	write("bin/smbstatus", "#!/bin/sh\ncase $1 in -p) cat <<'E'\n{\"sessions\":{\"1\":{\"username\":"+string(evilJSON)+",\"hostname\":\"ipv4:192.168.1.30:5000\"}}}\nE\n;; *) echo '{\"tcons\":{}}' ;; esac\n")
	write("bin/smbcontrol", "#!/bin/sh\necho \"smbcontrol $*\" >> "+calls+"\n")
	write("bin/testparm", "#!/bin/sh\n[ -e "+dir+"/broken ] && exit 1\ngrep '^\\[' $2 | sort -u\n")
	write("bin/pgrep", "#!/bin/sh\n[ \"$2\" = smbd ]\n")
	write("bin/ip", "#!/bin/sh\ncase \"$1\" in -o) echo '2: br0    inet 192.168.1.2/24 brd 192.168.1.255 scope global br0' ;; *) echo '192.168.1.30 dev br0 lladdr "+mac3+" STALE' ;; esac\n")
	conf := "[global]\n\tinclude = /etc/samba/smb-names.conf\n\tlogging = syslog@0\n\n\t# hook for user-defined samba config\n\tinclude = /boot/config/smb-extra.conf\n\n\t# auto-configured shares\n\tinclude = /etc/samba/smb-shares.conf\n"
	etc := filepath.Join(dir, "etc")
	smbConf := write("etc/smb.conf", conf)
	extra := write("smb-extra.conf", "[global]\r\nlog level = 1 auth:2\r\n[mine]\npath = /x")
	extraWas := read(extra)
	keep := filepath.Join(dir, "flash", "smb-blocked")
	run := func() {
		t.Helper()
		cmd := exec.Command("bash", scr)
		cmd.Env = append(os.Environ(), "PATH="+dir+"/bin:"+os.Getenv("PATH"), "S71_HELPER_SECONDS=1", "S71_UNLOCK_BIN="+dir+"/s71-unlock", "S71_RC_SAMBA=/bin/true", "S71_RC_NFSD=/bin/true",
			"S71_SMB_ETC="+etc, "S71_SMB_EXTRA="+extra, "S71_SMB_KEEP="+keep, "S71_SMB_LOG="+dir+"/log/s71-auth.log")
		if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
			t.Fatalf("%v: %s", err, out)
		}
	}

	run()
	if read(smbConf) != conf || read(filepath.Join(d, "smb.json")) != "" {
		t.Fatal("never asked: nothing is touched")
	}

	// watching, with a block
	_ = h.store.Update(func(s *State) error {
		s.SMB.Settings = SMBSettings{Set: true, On: true, Wrong: 5}
		s.SMB.Blocked = []SMBBlock{{Addr: "192.168.1.30"}, {Addr: "fd00::30"}, {Addr: "192.168.1.2"}}
		return nil
	})
	h.smb.syncWant()
	_ = os.MkdirAll(filepath.Join(dir, "log"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "log", "s71-auth.log"), []byte("{}\n"), 0o644)
	run()
	got := read(smbConf)
	hook := "[global]\n\t# hook for S71 Hub\n\tinclude = " + etc + "/s71-hub.conf\n\n"
	if strings.Replace(got, hook, "", 1) != conf || strings.Index(got, hook) > strings.Index(got, "# auto-configured shares") || strings.Index(got, hook) < strings.Index(got, "smb-extra.conf") {
		t.Fatalf("one line, between the owner's settings and Unraid's shares:\n%s", got)
	}
	hub := read(filepath.Join(etc, "s71-hub.conf"))
	if !strings.Contains(hub, "\nlogging = syslog@0 file\n") || !strings.Contains(hub, "\nlog level = 1 auth:2 auth_json_audit:3@"+dir+"/log/s71-auth.log\n") {
		t.Fatalf("Unraid's and the owner's logging stays, with the sign-ins next to it:\n%s", hub)
	}
	files, _ := filepath.Glob(filepath.Join(etc, "s71-hub", "*"))
	for i := range files {
		files[i] = filepath.Base(files[i])
	}
	slices.Sort(files)
	if fmt.Sprint(files) != "[192.168.1.30.conf fd00::30.conf fd00__30.conf]" {
		t.Fatalf("a file for each blocked address, and none for the server itself: %v", files)
	}
	c := read(calls)
	if !strings.HasPrefix(c, "smbcontrol all reload-config\n") || !strings.Contains(c, "smbcontrol smbd kill-client-ip 192.168.1.30\n") || !strings.Contains(c, "smbcontrol smbd kill-client-ip fd00::30\n") {
		t.Fatalf("calls: %s", c)
	}
	var rep smbReport
	if err := json.Unmarshal([]byte(read(filepath.Join(d, "smb.json"))), &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.Running || !rep.JSON || !rep.Log || rep.Error != "" || fmt.Sprint(rep.Blocked, rep.Refused) != "[192.168.1.30 fd00::30] [192.168.1.2]" {
		t.Fatalf("%+v", rep)
	}
	var snap smbSnapshot
	if err := snap.readStatus([]byte(read(filepath.Join(d, "smb-now.json")))); err != nil || len(snap.sessions) != 1 || snap.sessions[0].addr != "192.168.1.30" {
		t.Fatalf("%v %+v", err, snap)
	}
	if parseNeigh([]byte(read(filepath.Join(d, "smb-neigh"))))["192.168.1.30"] != mac3 {
		t.Fatal("neighbours")
	}
	if _, err := os.Stat(filepath.Join(dir, "owned")); err == nil {
		t.Fatal("a user name ran a command")
	}
	if read(extra) != extraWas {
		t.Fatal("the owner's smb-extra.conf is never touched")
	}

	// still the same: no reload, nothing written again
	_ = os.Remove(calls)
	run()
	if read(smbConf) != got || strings.Contains(read(calls), "reload") {
		t.Fatalf("again: %s", read(calls))
	}

	// a link in the hub's folder is replaced, never written through
	link := write("linked", "untouched")
	for _, f := range []string{"smb.json", "smb.json.tmp", "smb-auth.tmp", "smb-now.json", "smb-neigh.tmp"} {
		_ = os.Remove(filepath.Join(d, f))
		if err := os.Symlink(link, filepath.Join(d, f)); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if fi, err := os.Lstat(filepath.Join(d, "smb.json")); read(link) != "untouched" || err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("%q %v", read(link), err)
	}

	// a restart: Unraid's own smb.conf is back, and the array (the hub's folder) isn't there yet
	write("etc/smb.conf", conf)
	_ = os.RemoveAll(filepath.Join(etc, "s71-hub"))
	_ = os.Remove(filepath.Join(etc, "s71-hub.conf"))
	_ = os.Rename(d, d+".gone")
	run()
	if !strings.Contains(read(filepath.Join(etc, "s71-hub", "192.168.1.30.conf")), "hosts deny = ALL") || !strings.Contains(read(smbConf), hook) {
		t.Fatal("the blocks are back before the hub is")
	}
	_ = os.Rename(d+".gone", d)

	// a half-written file is left alone, and nonsense in it is skipped
	_ = os.WriteFile(filepath.Join(d, "smb-want"), []byte("watch\n"), 0o644)
	run()
	if read(filepath.Join(etc, "s71-hub", "192.168.1.30.conf")) == "" {
		t.Fatal("half a file undid the blocks")
	}
	_ = os.WriteFile(filepath.Join(d, "smb-want"), []byte("block ../../x\nblock $(touch "+dir+"/owned)\nblock ALL\nblock *\nblock 192.168.1.31\nend\n"), 0o644)
	run()
	files, _ = filepath.Glob(filepath.Join(etc, "s71-hub", "*"))
	if len(files) != 1 || filepath.Base(files[0]) != "192.168.1.31.conf" {
		t.Fatalf("%v", files)
	}

	// everything undone and off
	_ = h.store.Update(func(s *State) error { s.SMB = SMBState{Settings: SMBSettings{Set: true}}; return nil })
	h.smb.syncWant()
	run()
	files, _ = filepath.Glob(filepath.Join(etc, "s71-hub", "*"))
	if len(files) != 0 || read(keep) != "" || strings.Contains(read(filepath.Join(etc, "s71-hub.conf")), "log level") || read(filepath.Join(d, "smb.json")) != "" {
		t.Fatalf("left over: %v %q", files, read(filepath.Join(etc, "s71-hub.conf")))
	}

	// Samba doesn't take the file: it stays as it was, and the hub hears why
	write("etc/smb.conf", conf)
	write("broken", "")
	_, _ = h.smb.Block("192.168.1.30", "test")
	run()
	_ = json.Unmarshal([]byte(read(filepath.Join(d, "smb.json"))), &rep)
	if read(smbConf) != conf || !strings.Contains(rep.Error, "didn't accept") {
		t.Fatalf("%s %+v", read(smbConf), rep)
	}
	if strings.Contains(read(filepath.Join(d, "smb.json")), `"blocked":["`) {
		t.Fatal("it must not claim the block works")
	}
}
