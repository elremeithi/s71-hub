package node

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Both devices created their own identity first; B then links to A's.
func TestSwitchIdentity(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	if err := a.CreateIdentity("Me"); err != nil {
		t.Fatal(err)
	}
	if err := b.CreateIdentity("B alone"); err != nil {
		t.Fatal(err)
	}
	inv, err := a.LinkDeviceLink()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.JoinIdentity(inv.Link + "&h=" + a.addr()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "approval request", 20*time.Second, func() bool { return len(a.Approvals()) == 1 })
	if err := a.Decide(a.Approvals()[0].ID, true); err != nil {
		t.Fatal(err)
	}
	both := func(n *Node) func() bool {
		return func() bool { id := n.Identity(); return id.Name == "Me" && len(id.Devices) == 2 }
	}
	waitFor(t, "B sees both devices", 30*time.Second, both(b))
	waitFor(t, "A sees both devices", 30*time.Second, both(a))

	// Now linked to another device: switching again must be deliberate.
	c := newTestNode(t, "C")
	if err := c.CreateIdentity("C"); err != nil {
		t.Fatal(err)
	}
	inv2, _ := c.LinkDeviceLink()
	if err := b.JoinIdentity(inv2.Link); err == nil {
		t.Fatal("expected an error while linked to other devices")
	}
	if err := b.LeaveIdentity(); err != nil {
		t.Fatal(err)
	}
	if b.Identity().Exists {
		t.Fatal("identity still present after leaving")
	}
}

// A pending link (other device offline, or never approved) can be cancelled
// and replaced by another link.
func TestCancelPendingIdentity(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	if err := a.CreateIdentity("Me"); err != nil {
		t.Fatal(err)
	}
	dead, _ := a.LinkDeviceLink()
	if err := b.JoinIdentity(dead.Link + "&h=127.0.0.1:1"); err != nil { // unreachable
		t.Fatal(err)
	}
	if !b.Identity().Pending {
		t.Fatal("expected a pending link")
	}
	if err := b.LeaveIdentity(); err != nil {
		t.Fatal(err)
	}
	if id := b.Identity(); id.Exists || id.Pending {
		t.Fatal("still linking after cancel")
	}
	good, _ := a.LinkDeviceLink()
	if err := b.JoinIdentity(good.Link + "&h=" + a.addr()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "approval request", 20*time.Second, func() bool { return len(a.Approvals()) >= 1 })
	for _, ap := range a.Approvals() {
		_ = a.Decide(ap.ID, true)
	}
	waitFor(t, "linked", 30*time.Second, func() bool { return len(b.Identity().Devices) == 2 })
}

// Linking a device is enough: it gets every folder without copying keys.
func TestAutoAddFolders(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	pPhotos, pSecret := filepath.Join(t.TempDir(), "Photos"), filepath.Join(t.TempDir(), "Secret")
	os.MkdirAll(pPhotos, 0o755)
	os.MkdirAll(pSecret, 0o755)
	os.WriteFile(filepath.Join(pPhotos, "cat.jpg"), []byte("meow"), 0o644)
	os.WriteFile(filepath.Join(pSecret, "diary.txt"), []byte("dear diary"), 0o644)
	photos := mustAdd(t, a, AddOptions{Path: pPhotos, Name: "Photos"})
	secretFid := mustAdd(t, a, AddOptions{Path: pSecret, Name: "Secret"})
	if err := a.CreateIdentity("Me"); err != nil {
		t.Fatal(err)
	}
	inv, _ := a.LinkDeviceLink()
	if err := b.JoinIdentity(inv.Link + "&h=" + a.addr()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "approval request", 20*time.Second, func() bool { return len(a.Approvals()) == 1 })
	_ = a.Decide(a.Approvals()[0].ID, true)

	base := b.cfg.DefaultFolderPath
	start := time.Now()
	waitFor(t, "B gets both folders with their files", 40*time.Second, func() bool {
		b.syncIdentity()
		ok := fileIs(filepath.Join(base, "Photos", "cat.jpg"), "meow")() &&
			fileIs(filepath.Join(base, "Secret", "diary.txt"), "dear diary")()
		if !ok && time.Since(start) > 15*time.Second {
			id := b.Identity()
			var fs []string
			for _, f := range b.Folders() {
				fs = append(fs, "B:"+f.Name+" state="+f.State+" peers="+itoa(len(f.Peers))+" files="+itoa(f.Files)+" need="+itoa(f.NeedFiles)+" err="+f.Error+" remote="+itoa(b.getFolder(f.ID).RemoteCount()))
			}
			for _, f := range a.Folders() {
				fs = append(fs, "A:"+f.Name+" state="+f.State+" peers="+itoa(len(f.Peers))+" files="+itoa(f.Files)+" remote="+itoa(a.getFolder(f.ID).RemoteCount()))
			}
			for _, e := range append(a.Events(0, 0), b.Events(0, 0)...) {
				if e.Type == "auth-failed" || e.Type == "bad-records" {
					fs = append(fs, "EVENT "+e.Type+" "+e.FolderName)
				}
			}
			t.Logf("devices=%d | %v", len(id.Devices), strings.Join(fs, "\n"))
			start = time.Now()
		}
		return ok
	})

	// A makes Secret private: B stops syncing it but keeps the files.
	priv := true
	if err := a.UpdateFolder(secretFid, FolderPatch{Private: &priv}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Secret removed from B", 30*time.Second, func() bool {
		b.syncIdentity()
		_, has := b.Folder(secretFid)
		return !has
	})
	if _, err := os.Stat(filepath.Join(base, "Secret")); !os.IsNotExist(err) {
		t.Fatal("a private folder's copy on other devices must be deleted")
	}
	if !fileIs(filepath.Join(pSecret, "diary.txt"), "dear diary")() {
		t.Fatal("the device that made it private must keep it")
	}
	if !fileIs(filepath.Join(base, "Photos", "cat.jpg"), "meow")() {
		t.Fatal("other folders must be untouched")
	}
	for range 3 {
		b.syncIdentity()
	}
	if _, has := b.Folder(secretFid); has {
		t.Fatal("private folder was added again")
	}

	// B removes Photos itself: it must not come back.
	if err := b.ForgetFolder(photos, false); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		b.syncIdentity()
	}
	if _, has := b.Folder(photos); has {
		t.Fatal("folder removed by the user was added again")
	}

	// A removes B from its devices: A refuses B everywhere.
	if err := a.RemoveIdentityDevice(b.DeviceID); err != nil {
		t.Fatal(err)
	}
	if len(a.Identity().Devices) != 1 {
		t.Fatal("removed device still listed")
	}
	fv, _ := a.Folder(photos)
	if !slices.Contains(fv.Config.Banned, b.DeviceID) {
		t.Fatal("removed device not banned")
	}
}

func TestSafeToDelete(t *testing.T) {
	n := newTestNode(t, "N")
	root := t.TempDir()
	mk := func(p, fid string) string {
		os.MkdirAll(filepath.Join(p, ".syncking"), 0o755)
		os.WriteFile(filepath.Join(p, ".syncking", "ID"), []byte(fid), 0o644)
		return p
	}
	good := mk(filepath.Join(root, "Docs"), "abc")
	if !n.safeToDelete(good, "abc") {
		t.Fatal("a normal folder should be deletable")
	}
	if n.safeToDelete(good, "other") {
		t.Fatal("marker for another folder must refuse")
	}
	if n.safeToDelete(filepath.Join(root, "missing"), "abc") {
		t.Fatal("no marker must refuse")
	}
	n.cfg.DefaultFolderPath = mk(filepath.Join(root, "share"), "s")
	if n.safeToDelete(n.cfg.DefaultFolderPath, "s") {
		t.Fatal("the default folder location must never be deleted")
	}
	if n.safeToDelete("/", "x") || n.safeToDelete("/data", "x") {
		t.Fatal("filesystem roots must never be deleted")
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

// linkedPair links B to A's identity and waits until B has all of A's folders.
func linkedPair(t *testing.T, a, b *Node, wantOnB ...string) {
	t.Helper()
	if err := a.CreateIdentity("Me"); err != nil {
		t.Fatal(err)
	}
	inv, _ := a.LinkDeviceLink()
	if err := b.JoinIdentity(inv.Link + "&h=" + a.addr()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "approval request", 20*time.Second, func() bool { return len(a.Approvals()) == 1 })
	_ = a.Decide(a.Approvals()[0].ID, true)
	waitFor(t, "B has the folders", 40*time.Second, func() bool {
		b.syncIdentity()
		for _, p := range wantOnB {
			if _, err := os.Stat(filepath.Join(b.cfg.DefaultFolderPath, p)); err != nil {
				return false
			}
		}
		return true
	})
}

func TestRemoveFolderFromDevice(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	pa := filepath.Join(t.TempDir(), "Photos")
	os.MkdirAll(pa, 0o755)
	os.WriteFile(filepath.Join(pa, "cat.jpg"), []byte("meow"), 0o644)
	fid := mustAdd(t, a, AddOptions{Path: pa, Name: "Photos"})
	linkedPair(t, a, b, "Photos/cat.jpg")
	onB := filepath.Join(b.cfg.DefaultFolderPath, "Photos")

	if err := a.RemoveFolderFromDevice(fid, b.DeviceID, false); err != nil {
		t.Fatal(err)
	}
	if fv, _ := a.Folder(fid); !slices.Contains(fv.Config.Banned, b.DeviceID) {
		t.Fatal("A must refuse B in the folder right away")
	}
	waitFor(t, "B's copy deleted", 30*time.Second, func() bool {
		b.syncIdentity()
		_, err := os.Stat(onB)
		return os.IsNotExist(err)
	})
	if !fileIs(filepath.Join(pa, "cat.jpg"), "meow")() {
		t.Fatal("A must keep its folder")
	}
	if _, err := b.ConnectIdentityFolderByHand(fid, AddOptions{Path: onB}); err == nil {
		t.Fatal("B must not be able to reconnect it itself")
	}
	for range 3 {
		b.syncIdentity()
	}
	if _, has := b.Folder(fid); has {
		t.Fatal("folder came back on B")
	}

	// Undo: B gets it again.
	if err := a.RemoveFolderFromDevice(fid, b.DeviceID, true); err != nil {
		t.Fatal(err)
	}
	if fv, _ := a.Folder(fid); slices.Contains(fv.Config.Banned, b.DeviceID) {
		t.Fatal("undo must lift the ban")
	}
	waitFor(t, "B has it again", 40*time.Second, func() bool {
		b.syncIdentity()
		return fileIs(filepath.Join(onB, "cat.jpg"), "meow")()
	})
}

func TestPrivateBansAndManualBanKept(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	pa := filepath.Join(t.TempDir(), "Secret")
	os.MkdirAll(pa, 0o755)
	os.WriteFile(filepath.Join(pa, "x.txt"), []byte("x"), 0o644)
	fid := mustAdd(t, a, AddOptions{Path: pa, Name: "Secret"})
	linkedPair(t, a, b, "Secret/x.txt")
	priv, pub := true, false
	_ = a.UpdateFolder(fid, FolderPatch{Private: &priv})
	a.syncIdentity()
	if fv, _ := a.Folder(fid); !slices.Contains(fv.Config.Banned, b.DeviceID) {
		t.Fatal("a private folder must refuse my other devices")
	}
	_ = a.UpdateFolder(fid, FolderPatch{Private: &pub})
	a.syncIdentity()
	if fv, _ := a.Folder(fid); slices.Contains(fv.Config.Banned, b.DeviceID) {
		t.Fatal("sharing it again must lift that ban")
	}
	// A ban set by hand survives My devices decisions.
	_ = a.SetPeerAccess(fid, b.DeviceID, true, false)
	_ = a.UpdateFolder(fid, FolderPatch{Private: &priv})
	a.syncIdentity()
	_ = a.UpdateFolder(fid, FolderPatch{Private: &pub})
	a.syncIdentity()
	if fv, _ := a.Folder(fid); !slices.Contains(fv.Config.Banned, b.DeviceID) {
		t.Fatal("a manual ban must not be lifted")
	}
}

func TestRemovedDeviceDeletesFolders(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	pa := filepath.Join(t.TempDir(), "Docs")
	os.MkdirAll(pa, 0o755)
	os.WriteFile(filepath.Join(pa, "d.txt"), []byte("d"), 0o644)
	mustAdd(t, a, AddOptions{Path: pa, Name: "Docs"})
	linkedPair(t, a, b, "Docs/d.txt")
	if err := a.RemoveIdentityDevice(b.DeviceID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "B deletes my folders and leaves", 40*time.Second, func() bool {
		b.syncIdentity()
		_, err := os.Stat(filepath.Join(b.cfg.DefaultFolderPath, "Docs"))
		return os.IsNotExist(err) && !b.Identity().Exists
	})
	if !fileIs(filepath.Join(pa, "d.txt"), "d")() {
		t.Fatal("A must keep its folder")
	}
}
