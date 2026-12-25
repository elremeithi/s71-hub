package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, p, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
}

func read(p string) string { b, _ := os.ReadFile(p); return string(b) }

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// mounts makes the trash see these mounts: "<folder in the file system> <mount point> <type>".
func mounts(t *testing.T, lines ...string) {
	t.Helper()
	var sb strings.Builder
	for i, l := range lines {
		f := strings.Split(l, " ")
		fmt.Fprintf(&sb, "%d 1 0:%d %s %s rw,relatime - %s src rw\n", 100+i, 40+i, f[0], strings.ReplaceAll(f[1], " ", `\040`), f[2])
	}
	p := filepath.Join(t.TempDir(), "mountinfo")
	write(t, p, sb.String())
	old := mountinfoFile
	mountinfoFile = p
	t.Cleanup(func() { mountinfoFile = old })
}

func TestTrashPutListRestore(t *testing.T) {
	root := t.TempDir()
	tr := newTrash(root, 30)
	write(t, filepath.Join(root, "a/b/photo.jpg"), "one")
	write(t, filepath.Join(root, "a/b/trip/day1.jpg"), "day")

	if id, err := tr.put(filepath.Join(root, "missing")); id != "" || err != nil {
		t.Fatalf("nothing to delete: %q %v", id, err)
	}
	file, err := tr.put(filepath.Join(root, "a/b/photo.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := tr.put(filepath.Join(root, "a/b/trip"))
	if err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(root, "a/b/photo.jpg")) || exists(filepath.Join(root, "a/b/trip")) {
		t.Fatal("still there after the delete")
	}
	got := map[string]trashed{}
	for _, e := range tr.list() {
		got[e.ID] = e
	}
	if e := got[file]; e.Name != "photo.jpg" || e.From != "/a/b" || e.Dir || e.Size != 3 || e.Until-e.Deleted != 30*86400*1000 {
		t.Errorf("file entry: %+v", e)
	}
	if e := got[dir]; e.Name != "trip" || !e.Dir {
		t.Errorf("folder entry: %+v", e)
	}

	// The name is taken and the folder is gone by the time it comes back.
	write(t, filepath.Join(root, "a/b/photo.jpg"), "two")
	if p, err := tr.restore(file); err != nil || p != "/a/b/photo (2).jpg" {
		t.Fatalf("restore: %q %v", p, err)
	}
	if read(filepath.Join(root, "a/b/photo.jpg")) != "two" || read(filepath.Join(root, "a/b/photo (2).jpg")) != "one" {
		t.Error("a restore must not replace what is there now")
	}
	os.RemoveAll(filepath.Join(root, "a"))
	if p, err := tr.restore(dir); err != nil || p != "/a/b/trip" || read(filepath.Join(root, "a/b/trip/day1.jpg")) != "day" {
		t.Fatalf("restore a folder: %q %v", p, err)
	}
	if _, err := tr.restore(file); err != errNotInTrash {
		t.Errorf("restoring twice: %v", err)
	}
	if exists(filepath.Join(root, trashDir)) {
		t.Error("an empty trash folder stays behind")
	}
}

func TestTrashTidyKeepsWhatIsNotDue(t *testing.T) {
	root := t.TempDir()
	tr := newTrash(root, 30)
	write(t, filepath.Join(root, "new.txt"), "new")
	fresh, _ := tr.put(filepath.Join(root, "new.txt"))
	old := func(days int) string {
		id := time.Now().UTC().Add(-time.Duration(days)*24*time.Hour-time.Hour).Format(trashIDTime) + "-0000000" + fmt.Sprint(days%10)
		write(t, filepath.Join(root, trashDir, id, "x"), "x")
		return id
	}
	due, notDue := old(30), old(29)
	write(t, filepath.Join(root, trashDir, "mine", "keep.txt"), "not an entry")
	if err := tr.tidy(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{fresh: true, notDue: true, due: false, "mine": true} {
		if exists(filepath.Join(root, trashDir, id)) != want {
			t.Errorf("%s: there=%v, want %v", id, !want, want)
		}
	}
	// Without its note, an entry comes back at the top.
	if p, err := tr.restore(notDue); err != nil || p != "/x" {
		t.Errorf("restore without a note: %q %v", p, err)
	}
	// Switched off, what is left is still kept for the usual time.
	if err := newTrash(root, 0).tidy(); err != nil || !exists(filepath.Join(root, trashDir, fresh)) {
		t.Error("switching the trash off emptied it")
	}
}

func TestTrashSharesOfUnraid(t *testing.T) {
	root := t.TempDir() // stands for /mnt/user
	mounts(t, "/ / overlay", "/ "+root+" fuse.shfs", "/data "+root+"/usb ext4")
	tr := newTrash(root, 30)
	write(t, filepath.Join(root, "photos/2024/a.jpg"), "a")
	write(t, filepath.Join(root, "docs/b.txt"), "b")
	write(t, filepath.Join(root, "usb/deep/c.txt"), "c")
	for _, p := range []string{"photos/2024/a.jpg", "docs/b.txt", "usb/deep/c.txt"} {
		if _, err := tr.put(filepath.Join(root, p)); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if share := strings.Split(p, "/")[0]; !exists(filepath.Join(root, share, trashDir)) {
			t.Errorf("%s: not in the trash of its share", p)
		}
	}
	if exists(filepath.Join(root, trashDir)) {
		t.Error("a trash folder in /mnt/user would be a new share")
	}
	if n := len(tr.list()); n != 3 {
		t.Errorf("list: %d entries, want 3", n)
	}
	if _, err := tr.put(filepath.Join(root, "photos")); err != errWholeShare || !exists(filepath.Join(root, "photos")) {
		t.Errorf("deleting a whole share: %v", err)
	}
	// FastDAV serves one of these shares; both see one trash.
	if l := newTrash(filepath.Join(root, "docs"), 30).list(); len(l) != 1 || l[0].Name != "b.txt" || l[0].From != "/" {
		t.Errorf("the same share on its own: %+v", l)
	}
}

func TestTrashStaysInTheShare(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	tr := newTrash(root, 30)
	entry := func(note string) string {
		id := time.Now().UTC().Format(trashIDTime) + "-" + fmt.Sprintf("%08x", len(note))
		write(t, filepath.Join(root, trashDir, id, "f"), "f")
		write(t, filepath.Join(root, trashDir, id+".json"), note)
		return id
	}
	for note, want := range map[string]string{
		`{"path":"../../../out/f1"}`:       "/out/f1",
		`{"path":"/abs/f22"}`:              "/abs/f22",
		`{"path":".s71-trash/x/hidden/f"}`: "/f",
		`{"path":""}`:                      "/f (2)",
	} {
		id := entry(note)
		if want == "/f (2)" {
			write(t, filepath.Join(root, "f"), "taken")
		} else if want == "/f" {
			os.Remove(filepath.Join(root, "f"))
		}
		if p, err := tr.restore(id); err != nil || p != want {
			t.Errorf("%s: restored to %q, %v; want %s", note, p, err, want)
		}
	}

	// A linked folder that leads out of the share.
	if err := os.Symlink(other, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if p, err := tr.restore(entry(`{"path":"link/sub/escaped"}`)); err == nil {
		t.Errorf("restored through a link to %q", p)
	}
	if exists(filepath.Join(other, "sub/escaped")) {
		t.Error("a file was written outside the share")
	}
	write(t, filepath.Join(other, "far.txt"), "far")
	if _, err := tr.put(filepath.Join(root, "link/far.txt")); err != errTrashPlace || !exists(filepath.Join(other, "far.txt")) {
		t.Errorf("deleting behind a link: %v", err)
	}
	// Deleting the link itself leaves its target alone.
	if _, err := tr.put(filepath.Join(root, "link")); err != nil || !exists(filepath.Join(other, "far.txt")) {
		t.Errorf("deleting a link: %v", err)
	}

	for _, id := range []string{"", "..", "../x", "mine", "20261224-195601-zzzzzzzz"} {
		if err := tr.remove(id); err != errNotInTrash {
			t.Errorf("remove %q: %v", id, err)
		}
	}

	// A trash folder that is a link is not used, and nothing behind it is removed.
	linked := t.TempDir()
	write(t, filepath.Join(other, "20200101-000000-00000000", "precious"), "x")
	os.Symlink(other, filepath.Join(linked, trashDir))
	write(t, filepath.Join(linked, "a"), "a")
	lt := newTrash(linked, 30)
	if _, err := lt.put(filepath.Join(linked, "a")); err != errTrashPlace || !exists(filepath.Join(linked, "a")) {
		t.Errorf("a linked trash folder: %v", err)
	}
	if lt.tidy(); !exists(filepath.Join(other, "20200101-000000-00000000", "precious")) {
		t.Error("tidy removed something behind a link")
	}
}

func TestDeleteOverHTTP(t *testing.T) {
	s, mux, root := newTestServer(t)
	s.trash = newTrash(root, 30)
	mux.HandleFunc("POST /api/delete", s.write(s.handleDelete))
	mux.HandleFunc("GET /api/trash", s.auth(s.handleTrash))
	mux.HandleFunc("POST /api/trash/restore", s.write(s.handleTrashRestore))
	mux.HandleFunc("POST /api/trash/delete", s.write(s.handleTrashDelete))
	mux.HandleFunc("POST /api/trash/empty", s.write(s.handleTrashEmpty))
	mux.HandleFunc("GET /api/ls", s.auth(s.handleList))
	mux.HandleFunc("GET /api/search", s.auth(s.handleSearch))
	mux.HandleFunc("GET /files/", s.auth(s.handleFile))
	mux.HandleFunc("POST /api/transfer", s.write(s.handleTransfer))
	post := func(url, body string) (int, map[string]any) { return do(t, mux, http.MethodPost, url, []byte(body)) }

	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		write(t, filepath.Join(root, "dir", n), n)
	}
	code, out := post("/api/delete", `{"paths":["/dir/a.txt","/dir/b.txt"]}`) // what the phone app sends
	ids, _ := out["trash"].([]any)
	if code != 200 || len(ids) != 2 {
		t.Fatalf("delete: %d %v", code, out)
	}
	if code, out = post("/api/delete", `{"paths":["/dir/c.txt"],"forever":true}`); code != 200 || len(out["trash"].([]any)) != 0 || exists(filepath.Join(root, "dir/c.txt")) {
		t.Fatalf("delete for good: %d %v", code, out)
	}

	// Nothing but /api/trash leads into the trash, even when hidden files are shown.
	s.showHidden = true
	box := "/" + trashDir + "/" + ids[0].(string) + "/a.txt"
	for _, u := range []string{"/files" + box, "/files/dir/..%2F" + trashDir + "/" + ids[0].(string) + "/a.txt", "/api/ls?p=/" + trashDir} {
		if code, _ := do(t, mux, "GET", u, nil); code != 404 {
			t.Errorf("%s: %d, want 404", u, code)
		}
	}
	for _, u := range []string{"/api/ls?p=/", "/api/search?p=/&q=a", "/api/sync/tree?p=/"} {
		if _, out := do(t, mux, "GET", u, nil); strings.Contains(fmt.Sprint(out), trashDir) || strings.Contains(fmt.Sprint(out), "a.txt") {
			t.Errorf("%s shows the trash: %v", u, out)
		}
	}
	for _, body := range []string{`{"paths":["/` + trashDir + `"],"forever":true}`, `{"paths":["/"]}`} {
		if code, _ := post("/api/delete", body); code != 400 {
			t.Errorf("%s: %d, want 400", body, code)
		}
	}
	if code, _ := post("/api/transfer", `{"from":["/dir"],"to":"/`+trashDir+`"}`); code == 200 {
		t.Error("something was moved into the trash folder by hand")
	}

	if _, out = do(t, mux, "GET", "/api/trash", nil); len(out["items"].([]any)) != 2 || out["days"] != 30.0 {
		t.Fatalf("list: %v", out)
	}
	if code, out = post("/api/trash/restore", `{"id":"`+ids[0].(string)+`"}`); code != 200 || out["path"] != "/dir/a.txt" || read(filepath.Join(root, "dir/a.txt")) != "a.txt" {
		t.Fatalf("restore: %d %v", code, out)
	}
	if code, _ = post("/api/trash/empty", `{}`); code != 200 || exists(filepath.Join(root, trashDir)) {
		t.Fatalf("empty: %d", code)
	}

	s.readonly = true
	for _, u := range []string{"/api/delete", "/api/trash/restore", "/api/trash/delete", "/api/trash/empty"} {
		if code, _ := post(u, `{}`); code != 403 {
			t.Errorf("%s on a read-only server: %d", u, code)
		}
	}
	s.readonly = false
	s.trash = newTrash(root, 0)
	if code, _ := post("/api/delete", `{"paths":["/dir/a.txt"]}`); code != 200 || exists(filepath.Join(root, trashDir)) || exists(filepath.Join(root, "dir/a.txt")) {
		t.Errorf("with the trash off: %d", code)
	}
}

// A copied folder doesn't take the trash along.
func TestCopyLeavesTheTrash(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "share/keep.txt"), "k")
	write(t, filepath.Join(root, "share", trashDir, "20261224-000000-00000000/old"), "o")
	if err := (&server{}).copyTree(filepath.Join(root, "share"), filepath.Join(root, "copy")); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(root, "copy/keep.txt")) || exists(filepath.Join(root, "copy", trashDir)) {
		t.Error("the copy has the trash, or misses a file")
	}
}
