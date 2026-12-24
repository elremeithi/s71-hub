package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// s71-unlock, as the helper installs it, undoes a lock with the hub out of the picture, and the
// hub finishes the unlock when it sees that.
func TestS71Unlock(t *testing.T) {
	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("no php")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	h, s, srv := panicEnv(t)
	dir := t.TempDir()
	d := h.hostDir()
	_ = os.MkdirAll(d, 0o755)
	_ = os.WriteFile(filepath.Join(d, "smb.locked"), nil, 0o644)

	// lock: Cloudflare, router, containers (internet on, so the rule is added)
	r := preq("POST", "203.0.113.9", "/api/panic", `{"mode":"hold","internet":true,"containers":true,"router":true}`)
	signedIn(t, h, r)
	if w := pcall(srv, r); w.Code != 200 {
		t.Fatalf("lock: %d %s", w.Code, w.Body)
	}
	waitLock(h.panic)
	if len(s.rules) != 1 {
		t.Fatalf("the rule is on: %v", s.calls)
	}
	// pretend file sharing was locked by this lock too
	_ = h.store.Update(func(x *State) error {
		x.Panic.SharesLock, x.Panic.SharesWere = []string{"smb"}, []string{"smb"}
		return nil
	})
	h.panic.writeHostCopy(h.store.Get().Panic)

	// the helper installs the command
	sc, err := h.helperScript()
	if err != nil {
		t.Fatal(err)
	}
	sc = strings.ReplaceAll(sc, h.hostDirOnServer(), d)
	_ = os.WriteFile(filepath.Join(dir, "helper.sh"), []byte(sc), 0o755)
	bin := filepath.Join(dir, "s71-unlock")
	calls := filepath.Join(dir, "calls")
	stub := func(name string) string {
		p := filepath.Join(dir, "bin", name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("#!/bin/sh\necho \""+name+" $*\" >> "+calls+"\n"), 0o755)
		return p
	}
	helper := exec.Command("bash", filepath.Join(dir, "helper.sh"))
	helper.Env = append(os.Environ(), "S71_HELPER_SECONDS=0", "S71_UNLOCK_BIN="+bin)
	if out, err := helper.CombinedOutput(); err != nil {
		t.Fatalf("helper: %v %s", err, out)
	}
	if b, _ := os.ReadFile(bin); !strings.HasPrefix(string(b), "#!/usr/bin/php") || !strings.Contains(string(b), "'"+d+"'") {
		t.Fatalf("installed with the hub's folder: %.200s", b)
	}

	// the hub's template on the flash drive, with its token and router address
	tpl := filepath.Join(dir, "templates")
	_ = os.MkdirAll(tpl, 0o755)
	_ = os.WriteFile(filepath.Join(tpl, "my-S71-Hub.xml"), []byte(`<?xml version="1.0"?><Container><Name>S71-Hub</Name><Repository>ghcr.io/elremeithi/s71-hub:latest</Repository>
<Config Name="t" Target="CLOUDFLARE_API_TOKEN" Type="Variable">token</Config>
<Config Name="r" Target="PANIC_ROUTER_UNLOCK_URL" Type="Variable">`+h.firewall.cfAPI[:len(h.firewall.cfAPI)-3]+`/router/unlock</Config></Container>`), 0o644)
	_ = os.WriteFile(filepath.Join(tpl, "my-plex.xml"), []byte(`<?xml version="1.0"?><Container><Repository>plex</Repository><Config Target="CLOUDFLARE_API_TOKEN">wrong</Config></Container>`), 0o644)
	auto := filepath.Join(dir, "docker", "unraid-autostart")
	_ = os.MkdirAll(filepath.Dir(auto), 0o755)
	_ = os.WriteFile(auto, []byte("other 5\n"), 0o644)
	stub("docker")
	stub("virsh")

	run := func(stdin string, args ...string) (string, error) {
		cmd := exec.Command("php", append([]string{bin}, args...)...)
		cmd.Env = append(os.Environ(), "S71_HOST_DIR="+d, "S71_TEMPLATES="+tpl, "S71_CF_API="+h.firewall.cfAPI,
			"S71_RC_SAMBA="+stub("samba"), "S71_RC_NFSD="+stub("nfsd"), "S71_AUTOSTART="+auto, "S71_PANIC_BIN="+stub("s71-panic"), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, _ := run("no\n"); !strings.Contains(out, "Nothing was changed") || len(s.rules) != 1 {
		t.Fatalf("no: %s", out)
	}
	out, err := run("", "--restore", "-y")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c, _ := os.ReadFile(calls)
	a, _ := os.ReadFile(auto)
	switch {
	case len(s.rules) != 0 || !s.has("cf remove"):
		t.Fatalf("Cloudflare rule left: %v\n%s", s.calls, out)
	case !s.has("router unlock"):
		t.Fatalf("router: %v\n%s", s.calls, out)
	case !strings.HasPrefix(string(c), "s71-panic firewall-off"):
		t.Fatalf("the S71 Panic plugin's firewall lets go first: %s\n%s", c, out)
	case !strings.Contains(string(c), "samba start"):
		t.Fatalf("smb: %s\n%s", c, out)
	case fileThere(filepath.Join(d, "smb.locked")):
		t.Fatal("smb lock left")
	case !strings.Contains(string(a), "other 5\n") || !strings.Contains(string(a), "plex"):
		t.Fatalf("autostart: %q\n%s", a, out)
	case !strings.Contains(string(c), "docker start plex"):
		t.Fatalf("containers: %s\n%s", c, out)
	case !strings.Contains(out, "Unlocked."):
		t.Fatalf("output:\n%s", out)
	}

	// the hub sees it and finishes the unlock
	if !h.panic.Locked() || !h.panic.hostUnlocked() {
		t.Fatal("the hub sees the note")
	}
	if err := h.panic.Unlock(false, "from the server's terminal (s71-unlock)"); err != nil {
		t.Fatal(err)
	}
	if st := h.store.Get().Panic; h.panic.Locked() || st.Active || !strings.Contains(st.EndedHow, "s71-unlock") || fileThere(filepath.Join(d, "panic.json")) {
		t.Fatalf("hub after: %+v", st)
	}
	t.Log(out)
}

func fileThere(p string) bool { _, err := os.Stat(p); return err == nil }
