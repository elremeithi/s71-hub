package node

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSelectiveSync(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")

	pa := filepath.Join(t.TempDir(), "a")
	os.MkdirAll(filepath.Join(pa, "photos"), 0o755)
	os.WriteFile(filepath.Join(pa, "photos", "1.jpg"), []byte("jpeg-one"), 0o644)
	os.WriteFile(filepath.Join(pa, "notes.txt"), []byte("notes"), 0o644)
	fid := mustAdd(t, a, AddOptions{Path: pa})
	fv, _ := a.Folder(fid)

	pb := filepath.Join(t.TempDir(), "b")
	mustAdd(t, b, AddOptions{Path: pb, Key: fv.Keys["rw"], Selective: true}, a.addr())

	waitFor(t, "placeholders", 20*time.Second, func() bool {
		_, e1 := os.Stat(filepath.Join(pb, "photos", "1.jpg.synckp"))
		_, e2 := os.Stat(filepath.Join(pb, "notes.txt.synckp"))
		return e1 == nil && e2 == nil
	})
	if _, err := os.Stat(filepath.Join(pb, "notes.txt")); err == nil {
		t.Fatal("file downloaded without being selected")
	}
	// download a directory on demand
	b.getFolder(fid).SetSelected("photos", true)
	waitFor(t, "download on demand", 20*time.Second, fileIs(filepath.Join(pb, "photos", "1.jpg"), "jpeg-one"))
	// placeholders are not treated as deletions on the other side
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(filepath.Join(pa, "notes.txt")); err != nil {
		t.Fatal("placeholder propagated as delete")
	}
	// free up space again
	b.getFolder(fid).SetSelected("photos", false)
	if _, err := os.Stat(filepath.Join(pb, "photos", "1.jpg")); err == nil {
		t.Fatal("unselect did not free space")
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(filepath.Join(pa, "photos", "1.jpg")); err != nil {
		t.Fatal("freeing space deleted the file elsewhere")
	}
	// deleting a placeholder deletes the file everywhere
	os.Remove(filepath.Join(pb, "notes.txt.synckp"))
	b.getFolder(fid).RequestScan()
	waitFor(t, "placeholder delete propagates", 20*time.Second, gone(filepath.Join(pa, "notes.txt")))
}
