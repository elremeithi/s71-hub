package node

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"syncking/internal/secret"
)

func newTestNode(t *testing.T, name string) *Node {
	t.Helper()
	home := t.TempDir()
	n, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	n.cfg.DeviceName = name
	n.cfg.LAN, n.cfg.UseTracker, n.cfg.UseRelay = false, false, false
	n.cfg.ListenPort = 0
	n.cfg.DefaultFolderPath = filepath.Join(home, "data")
	if err := n.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Stop)
	return n
}

func (n *Node) addr() string { return fmt.Sprintf("127.0.0.1:%d", n.ListenPort()) }

func waitFor(t *testing.T, what string, d time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func fileIs(p, want string) func() bool {
	return func() bool {
		b, err := os.ReadFile(p)
		return err == nil && string(b) == want
	}
}

func gone(p string) func() bool {
	return func() bool { _, err := os.Stat(p); return os.IsNotExist(err) }
}

func mustAdd(t *testing.T, n *Node, o AddOptions, hosts ...string) string {
	t.Helper()
	fid, err := n.AddFolder(o)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) > 0 {
		if err := n.UpdateFolder(fid, FolderPatch{Hosts: &hosts}); err != nil {
			t.Fatal(err)
		}
		go n.dialOnce()
	}
	return fid
}

func TestSyncRWROEncrypted(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	ro := newTestNode(t, "RO")
	enc := newTestNode(t, "ENC")

	pa := filepath.Join(t.TempDir(), "fa")
	os.MkdirAll(filepath.Join(pa, "sub"), 0o755)
	os.WriteFile(filepath.Join(pa, "hello.txt"), []byte("hello world"), 0o644)
	big := strings.Repeat("0123456789abcdef", 200000) // 3.2 MB, multi-block
	os.WriteFile(filepath.Join(pa, "sub", "big.bin"), []byte(big), 0o644)

	// The hub's trash in a synced share stays there (v.Files below doesn't count it either).
	trashed := filepath.Join(".s71-trash", "20261224-195601-1f2e3d4c", "deleted.txt")
	os.MkdirAll(filepath.Dir(filepath.Join(pa, trashed)), 0o755)
	os.WriteFile(filepath.Join(pa, trashed), []byte("deleted"), 0o644)

	fid := mustAdd(t, a, AddOptions{Path: pa, Name: "Shared"})
	fv, _ := a.Folder(fid)

	pb := filepath.Join(t.TempDir(), "fb")
	mustAdd(t, b, AddOptions{Path: pb, Key: fv.Keys["rw"]}, a.addr())
	waitFor(t, "B gets hello", 20*time.Second, fileIs(filepath.Join(pb, "hello.txt"), "hello world"))
	waitFor(t, "B gets big", 20*time.Second, fileIs(filepath.Join(pb, "sub", "big.bin"), big))
	if !gone(filepath.Join(pb, ".s71-trash"))() {
		t.Error("deleted files were synced")
	}

	// encrypted peer only talks to A
	pe := filepath.Join(t.TempDir(), "fe")
	mustAdd(t, enc, AddOptions{Path: pe, Key: fv.Keys["enc"]}, a.addr())
	waitFor(t, "enc stores records", 20*time.Second, func() bool {
		v, _ := enc.Folder(fid)
		return v.Files == 3 && v.NeedFiles == 0
	})
	// no plaintext on the encrypted peer
	filepath.Walk(pe, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			b, _ := os.ReadFile(p)
			if strings.Contains(string(b), "hello world") || strings.Contains(info.Name(), "hello") {
				t.Fatalf("plaintext leaked on encrypted peer: %s", p)
			}
		}
		return nil
	})

	// read-only peer that can only reach the encrypted peer
	pr := filepath.Join(t.TempDir(), "fr")
	mustAdd(t, ro, AddOptions{Path: pr, Key: fv.Keys["ro"]}, enc.addr())
	waitFor(t, "RO via encrypted relay", 30*time.Second, fileIs(filepath.Join(pr, "sub", "big.bin"), big))

	// B edits, everyone converges
	os.WriteFile(filepath.Join(pb, "hello.txt"), []byte("edited by B"), 0o644)
	b.getFolder(fid).RequestScan()
	waitFor(t, "A gets edit", 20*time.Second, fileIs(filepath.Join(pa, "hello.txt"), "edited by B"))
	waitFor(t, "RO gets edit", 30*time.Second, fileIs(filepath.Join(pr, "hello.txt"), "edited by B"))

	// RO local change is not propagated, and can be overwritten
	os.WriteFile(filepath.Join(pr, "hello.txt"), []byte("ro scribble"), 0o644)
	ro.getFolder(fid).RequestScan()
	time.Sleep(3 * time.Second)
	if b, _ := os.ReadFile(filepath.Join(pa, "hello.txt")); string(b) != "edited by B" {
		t.Fatalf("RO change propagated: %q", b)
	}
	ro.getFolder(fid).OverwriteChanged()
	waitFor(t, "RO overwrite", 20*time.Second, fileIs(filepath.Join(pr, "hello.txt"), "edited by B"))

	// delete propagates and is archived
	os.Remove(filepath.Join(pa, "sub", "big.bin"))
	a.getFolder(fid).RequestScan()
	waitFor(t, "B delete", 20*time.Second, gone(filepath.Join(pb, "sub", "big.bin")))
	arch, _ := filepath.Glob(filepath.Join(pb, ".syncking", "Archive", "sub", "big.*.bin"))
	if len(arch) != 1 {
		t.Fatalf("expected archived copy, got %v", arch)
	}
	waitFor(t, "RO delete", 30*time.Second, gone(filepath.Join(pr, "sub", "big.bin")))
}

func TestConflict(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	pa, pb := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	os.MkdirAll(pa, 0o755)
	os.WriteFile(filepath.Join(pa, "doc.txt"), []byte("v0"), 0o644)
	fid := mustAdd(t, a, AddOptions{Path: pa})
	fv, _ := a.Folder(fid)
	mustAdd(t, b, AddOptions{Path: pb, Key: fv.Keys["rw"]}, a.addr())
	waitFor(t, "initial", 20*time.Second, fileIs(filepath.Join(pb, "doc.txt"), "v0"))

	// disconnect by pausing, edit both sides, resume
	pause, resume := true, false
	a.UpdateFolder(fid, FolderPatch{Paused: &pause})
	b.UpdateFolder(fid, FolderPatch{Paused: &pause})
	time.Sleep(500 * time.Millisecond)
	os.WriteFile(filepath.Join(pa, "doc.txt"), []byte("from A"), 0o644)
	os.WriteFile(filepath.Join(pb, "doc.txt"), []byte("from B!"), 0o644)
	a.UpdateFolder(fid, FolderPatch{Paused: &resume})
	b.UpdateFolder(fid, FolderPatch{Paused: &resume})

	waitFor(t, "converged with conflict copy", 40*time.Second, func() bool {
		ma, _ := filepath.Glob(filepath.Join(pa, "doc.Conflict-*.txt"))
		mb, _ := filepath.Glob(filepath.Join(pb, "doc.Conflict-*.txt"))
		da, _ := os.ReadFile(filepath.Join(pa, "doc.txt"))
		db, _ := os.ReadFile(filepath.Join(pb, "doc.txt"))
		ok := len(ma) == 1 && len(mb) == 1 && string(da) == string(db)
		if !ok && os.Getenv("DEBUG_CONFLICT") != "" {
			dump := func(p string) string {
				var out []string
				ents, _ := os.ReadDir(p)
				for _, e := range ents {
					b, _ := os.ReadFile(filepath.Join(p, e.Name()))
					out = append(out, e.Name()+"="+string(b))
				}
				return strings.Join(out, " ")
			}
			t.Logf("A: %s | B: %s", dump(pa), dump(pb))
		}
		return ok
	})
}

func TestApprovalLink(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	pa := filepath.Join(t.TempDir(), "a")
	os.MkdirAll(pa, 0o755)
	os.WriteFile(filepath.Join(pa, "x.txt"), []byte("secret stuff"), 0o644)
	fid := mustAdd(t, a, AddOptions{Path: pa, Name: "Team"})
	inv, err := a.CreateLink(fid, LinkOptions{Level: "ro", Approval: true, MaxUses: 1})
	if err != nil {
		t.Fatal(err)
	}
	// make sure the link carries a reachable host for the test
	link := inv.Link + "&h=" + a.addr()
	pb := filepath.Join(t.TempDir(), "b")
	if _, err := b.AcceptLink(link, AddOptions{Path: pb}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "approval request", 20*time.Second, func() bool { return len(a.Approvals()) == 1 })
	if _, err := os.Stat(filepath.Join(pb, "x.txt")); err == nil {
		t.Fatal("synced before approval")
	}
	if err := a.Decide(a.Approvals()[0].ID, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "B synced after approval", 20*time.Second, fileIs(filepath.Join(pb, "x.txt"), "secret stuff"))
	v, _ := b.Folder(fid)
	if v.Level != secret.ReadOnly.String() {
		t.Fatalf("expected ro, got %s", v.Level)
	}
}
