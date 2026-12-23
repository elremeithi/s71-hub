package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func serverEnv(t *testing.T) (*Hub, http.Handler) {
	t.Helper()
	h, _, _ := panicEnv(t)
	mux := http.NewServeMux()
	h.serverRoutes(mux)
	return h, mux
}

func alive(t *testing.T, h *Hub, smb bool) {
	t.Helper()
	_ = os.MkdirAll(h.hostDir(), 0o755)
	b := fmt.Sprintf(`{"at":%d,"version":1,"smb":%v,"nfs":false}`, time.Now().Unix(), smb)
	if err := os.WriteFile(filepath.Join(h.hostDir(), "helper.json"), []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
}

func requests(t *testing.T, h *Hub) []string {
	t.Helper()
	fs, _ := filepath.Glob(filepath.Join(h.hostDir(), "req-*.json"))
	var out []string
	for _, f := range fs {
		b, _ := os.ReadFile(f)
		var r struct {
			Action string
			At     int64
		}
		if json.Unmarshal(b, &r) != nil || time.Since(time.Unix(r.At, 0)) > time.Minute {
			t.Fatalf("request %s", b)
		}
		out = append(out, r.Action)
	}
	return out
}

func TestServerActions(t *testing.T) {
	h, srv := serverEnv(t)
	act := func(body string) *httptest.ResponseRecorder {
		r := preq("POST", "192.168.1.20", "/api/server/action", body)
		signedIn(t, h, r)
		return pcall(srv, r)
	}
	if w := act(`{"action":"reboot","code":"testpass123"}`); w.Code != 409 {
		t.Fatalf("reboot without the helper: %d", w.Code)
	}
	alive(t, h, true)
	if w := act(`{"action":"reboot"}`); w.Code != 403 {
		t.Fatalf("reboot needs the password: %d", w.Code)
	}
	if w := act(`{"action":"reboot","code":"wrong"}`); w.Code != 403 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	if w := act(`{"action":"reboot","code":"testpass123"}`); w.Code != 200 {
		t.Fatalf("reboot: %d %s", w.Code, w.Body)
	}
	if w := act(`{"action":"smb-off"}`); w.Code != 200 {
		t.Fatalf("turning SMB off needs no password: %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(h.hostDir(), "smb.locked")); err != nil {
		t.Fatal("SMB off stays off")
	}
	if w := act(`{"action":"smb-on"}`); w.Code != 403 {
		t.Fatalf("turning SMB on needs the password: %d", w.Code)
	}
	if w := act(`{"action":"rm -rf","code":"testpass123"}`); w.Code != 400 {
		t.Fatalf("only known actions: %d", w.Code)
	}
	got := strings.Join(requests(t, h), ",")
	if !strings.Contains(got, "reboot") || !strings.Contains(got, "smb-off") || strings.Contains(got, "smb-on") {
		t.Fatalf("requests: %s", got)
	}
	r := preq("GET", "192.168.1.20", "/api/server/helper.sh", "")
	signedIn(t, h, r)
	if sc := pcall(srv, r).Body.String(); !strings.Contains(sc, "#!/bin/bash") || strings.Contains(sc, "__DIR__") {
		t.Fatal("the script comes with the folder filled in")
	}
}

func TestPanicLocksShares(t *testing.T) {
	h, _, srv := panicEnv(t)
	alive(t, h, true)
	h.panic.after = func(time.Duration, func()) *time.Timer { return time.NewTimer(time.Hour) }
	r := preq("POST", "192.168.1.20", "/api/panic", `{"mode":"hold","shares":true}`)
	signedIn(t, h, r)
	if w := pcall(srv, r); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	waitLock(h.panic)
	for _, k := range []string{"smb", "nfs"} {
		if _, err := os.Stat(filepath.Join(h.hostDir(), k+".locked")); err != nil {
			t.Fatalf("%s is kept off", k)
		}
	}
	if got := strings.Join(requests(t, h), ","); !strings.Contains(got, "smb-off") || !strings.Contains(got, "nfs-off") {
		t.Fatalf("requests: %s", got)
	}
	if err := h.panic.Unlock(true, "test"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(requests(t, h), ","); !strings.Contains(got, "smb-on") || strings.Contains(got, "nfs-on") {
		t.Fatalf("SMB was on, so it comes back; NFS was off, so it stays off: %s", got)
	}
	for _, k := range []string{"smb", "nfs"} {
		if _, err := os.Stat(filepath.Join(h.hostDir(), k+".locked")); err == nil {
			t.Fatalf("%s lock is gone", k)
		}
	}
}

// The helper script itself, with stand-ins for Unraid's commands.
func TestHelperScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	h, _ := serverEnv(t)
	sc, err := h.helperScript()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	d := h.hostDir()
	_ = os.MkdirAll(d, 0o755)
	sc = strings.ReplaceAll(sc, h.hostDirOnServer(), d)
	calls := filepath.Join(dir, "calls")
	stub := func(name string) string {
		p := filepath.Join(dir, name)
		_ = os.WriteFile(p, []byte("#!/bin/sh\necho \""+name+" $*\" >> "+calls+"\n"), 0o755)
		return p
	}
	scr := filepath.Join(dir, "helper.sh")
	_ = os.WriteFile(scr, []byte(sc), 0o755)
	if err := h.hostRequest("smb-off"); err != nil {
		t.Fatal(err)
	}
	_ = h.hostRequest("nfs-on")
	old := fmt.Sprintf(`{"action":"reboot","at":%d}`, time.Now().Add(-10*time.Minute).Unix())
	_ = os.WriteFile(filepath.Join(d, "req-old.json"), []byte(old+"\n"), 0o644)
	run := func() {
		cmd := exec.Command("bash", scr)
		cmd.Env = append(os.Environ(), "S71_HELPER_SECONDS=1", "S71_RC_SAMBA="+stub("samba"), "S71_RC_NFSD="+stub("nfsd"), "S71_POWERDOWN="+stub("powerdown"), "S71_UNLOCK_BIN="+filepath.Join(dir, "s71-unlock"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run()
	b, _ := os.ReadFile(calls)
	if string(b) != "samba stop\nnfsd start\n" {
		t.Fatalf("calls: %q", b)
	}
	if lg, _ := os.ReadFile(filepath.Join(d, "helper.log")); !strings.Contains(string(lg), "ignored an old request (reboot)") {
		t.Fatalf("an old request is ignored: %s", lg)
	}
	if _, ok := h.helper(); !ok {
		t.Fatal("the helper reports in")
	}
	if left, _ := filepath.Glob(filepath.Join(d, "req-*")); len(left) != 0 {
		t.Fatalf("requests are used up: %v", left)
	}
	_ = h.hostRequest("reboot")
	run()
	if b, _ := os.ReadFile(calls); !strings.HasSuffix(string(b), "powerdown -r\n") {
		t.Fatalf("reboot: %q", b)
	}
}
