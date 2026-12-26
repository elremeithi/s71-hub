package main

// The trash: a deleted file or folder is moved to a hidden folder at the top of the share it
// was in, and removed for good after some days. A move within a share is instant and needs no
// space, however large the folder is.
//
// Shelf, FastDAV and the hub hold the same copy of this file (a test in FastDAV compares them), so
// all three see one trash where they serve the same share. On disk:
//
//	<share>/.s71-trash/20261224-195601-1f2e3d4c/holiday.jpg    what was deleted
//	<share>/.s71-trash/20261224-195601-1f2e3d4c.json           where it was, from the share's top

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const trashDir = ".s71-trash"

// trashIDTime is the start of an id: when it was deleted, in UTC. The age is read from it, so
// an entry whose note is lost is still removed on time.
const trashIDTime = "20060102-150405"

var trashID = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{8}$`)

var (
	errWholeShare = errors.New("a whole share can't go to the trash: open it and delete what is inside, or delete the share on the server")
	errNotInTrash = errors.New("that is no longer in the trash")
	errTrashPlace = errors.New("this can't go to the trash, because it is a link to another disk or share")
)

// mountinfoFile is replaced in tests.
var mountinfoFile = "/proc/self/mountinfo"

// trash works on the shares below root.
type trash struct {
	root string
	days int // how long things are kept; 0 = there is no trash, a delete is final
}

type trashNote struct {
	Path string `json:"path"` // from the top of the share, with slashes
}

type trashed struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	From    string `json:"from"` // the folder it was in, from root
	Dir     bool   `json:"dir,omitempty"`
	Size    int64  `json:"size"`
	Deleted int64  `json:"deleted"` // Unix milliseconds
	Until   int64  `json:"until"`   // when it is removed for good
}

// trashDays reads TRASH_DAYS: 30 when it isn't set or isn't a number.
func trashDays() int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("TRASH_DAYS"))); err == nil && n >= 0 {
		return min(n, 3650)
	}
	return 30
}

// newTrash is the trash for everything below root.
func newTrash(root string, days int) *trash {
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	return &trash{root: root, days: days}
}

// keep is how long an entry stays. With the trash switched off, what is still in it is kept
// for the usual time.
func (t *trash) keep() time.Duration {
	days := t.days
	if days == 0 {
		days = 30
	}
	return time.Duration(days) * 24 * time.Hour
}

// inTrash reports whether a slash path leads into a trash folder.
func inTrash(rel string) bool { return slices.Contains(strings.Split(rel, "/"), trashDir) }

// share is one mounted folder at or below root.
type share struct {
	dir string
	all bool // Unraid's /mnt/user: each folder directly in it is a share of its own
}

// shares lists root and the folders mounted below it.
func (t *trash) shares() []share {
	out := []share{{dir: t.root}}
	data, _ := os.ReadFile(mountinfoFile)
	rootMount := ""
	for line := range strings.Lines(string(data)) {
		f := strings.Fields(line)
		sep := slices.Index(f, "-")
		if len(f) < 10 || sep < 0 || sep+1 >= len(f) {
			continue
		}
		unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
		at := unescape.Replace(f[4])
		// Unraid's user shares are one file system (shfs), and field 4 is the folder in it.
		all := f[3] == "/" && strings.HasPrefix(f[sep+1], "fuse.shfs")
		switch {
		case below(t.root, at) && len(at) >= len(rootMount): // root is this mount, or in it
			rootMount = at
			out[0].all = all && at == t.root
		case below(at, t.root):
			out = append(out, share{dir: at, all: all})
		}
	}
	return out
}

// below reports whether p is dir or something in it.
func below(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// top is the top of the share that holds the folder dir.
func (t *trash) top(dir string) (string, error) {
	best := share{}
	for _, s := range t.shares() {
		if below(dir, s.dir) && len(s.dir) >= len(best.dir) {
			best = s
		}
	}
	if best.dir == "" {
		return "", errTrashPlace
	}
	if !best.all {
		return best.dir, nil
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(dir[len(best.dir):], "/"), "/")
	if name == "" {
		return "", errWholeShare
	}
	return filepath.Join(best.dir, name), nil
}

// tops lists every place a trash folder can be.
func (t *trash) tops() []string {
	var out []string
	for _, s := range t.shares() {
		if !s.all {
			out = append(out, s.dir)
			continue
		}
		des, _ := os.ReadDir(s.dir)
		for _, de := range des {
			if de.IsDir() {
				out = append(out, filepath.Join(s.dir, de.Name()))
			}
		}
	}
	slices.Sort(out) // a disk mounted as one of the shares is in there twice
	return slices.Compact(out)
}

// put moves what is at abs to the trash and returns its id. Nothing there is not an error, as
// with os.RemoveAll; the id is then empty.
func (t *trash) put(abs string) (string, error) {
	if _, err := os.Lstat(abs); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	if abs = filepath.Clean(abs); abs == t.root {
		return "", errWholeShare
	}
	// A linked folder on the way can lead to another share.
	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", err
	}
	name := filepath.Base(abs)
	top, err := t.top(dir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(top, filepath.Join(dir, name))
	if err != nil {
		return "", err
	}

	box := filepath.Join(top, trashDir)
	if err := os.Mkdir(box, 0o777); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	if !realDir(box) {
		return "", errTrashPlace
	}
	rnd := make([]byte, 4)
	rand.Read(rnd)
	id := time.Now().UTC().Format(trashIDTime) + "-" + hex.EncodeToString(rnd)
	slot := filepath.Join(box, id)
	note, _ := json.Marshal(trashNote{Path: filepath.ToSlash(rel)})
	if err := os.WriteFile(slot+".json", note, 0o666); err != nil {
		os.Remove(slot + ".json")
		return "", err
	}
	if err = os.Mkdir(slot, 0o777); err == nil {
		err = os.Rename(filepath.Join(dir, name), filepath.Join(slot, name))
	}
	if err != nil {
		os.Remove(slot) // both only if empty
		os.Remove(slot + ".json")
		os.Remove(box)
		switch {
		case errors.Is(err, syscall.EBUSY):
			return "", errWholeShare
		case errors.Is(err, syscall.EXDEV):
			return "", errTrashPlace
		}
		return "", err
	}
	return id, nil
}

func realDir(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir()
}

// each calls fn for every entry: the top of its share, its id and when it was deleted.
func (t *trash) each(fn func(top, id string, deleted time.Time)) {
	for _, top := range t.tops() {
		box := filepath.Join(top, trashDir)
		if !realDir(box) {
			continue
		}
		des, _ := os.ReadDir(box)
		for _, de := range des {
			if !de.IsDir() || !trashID.MatchString(de.Name()) {
				continue
			}
			if at, err := time.Parse(trashIDTime, de.Name()[:len(trashIDTime)]); err == nil {
				fn(top, de.Name(), at)
			}
		}
	}
}

// find returns the share an entry is in.
func (t *trash) find(id string) (top string, err error) {
	t.each(func(at, have string, _ time.Time) {
		if have == id {
			top = at
		}
	})
	if top == "" {
		return "", errNotInTrash
	}
	return top, nil
}

// inside returns the deleted file or folder of an entry, and the path in the share it had. The
// share's users can write the note, so the path is kept inside the share.
func inside(top, id string) (name, rel string, fi fs.FileInfo, err error) {
	slot := filepath.Join(top, trashDir, id)
	des, err := os.ReadDir(slot)
	if err != nil {
		return "", "", nil, err
	}
	if len(des) == 0 {
		return "", "", nil, errNotInTrash
	}
	name = des[0].Name()
	if fi, err = des[0].Info(); err != nil {
		return "", "", nil, err
	}
	var note trashNote
	if b, err := os.ReadFile(slot + ".json"); err == nil {
		_ = json.Unmarshal(b, &note)
	}
	rel = path.Clean("/" + note.Path)[1:]
	if rel == "" || inTrash(rel) || strings.ContainsRune(rel, 0) {
		rel = name // the note is lost: back to the top of the share
	}
	return name, rel, fi, nil
}

// list returns what is in the trash, the last deleted first.
func (t *trash) list() []trashed {
	out := []trashed{}
	t.each(func(top, id string, deleted time.Time) {
		_, rel, fi, err := inside(top, id)
		if err != nil {
			return
		}
		from, err := filepath.Rel(t.root, filepath.Join(top, filepath.Dir(filepath.FromSlash(rel))))
		if err != nil {
			return
		}
		e := trashed{ID: id, Name: path.Base(rel), From: path.Join("/", filepath.ToSlash(from)), Dir: fi.IsDir(),
			Deleted: deleted.UnixMilli(), Until: deleted.Add(t.keep()).UnixMilli()}
		if !e.Dir {
			e.Size = fi.Size()
		}
		out = append(out, e)
	})
	slices.SortFunc(out, func(a, b trashed) int { return strings.Compare(b.ID, a.ID) })
	return out
}

// restore puts an entry back where it was and returns its path from root. If the name is taken
// by now, it gets a free one next to it.
func (t *trash) restore(id string) (string, error) {
	top, err := t.find(id)
	if err != nil {
		return "", err
	}
	name, rel, _, err := inside(top, id)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(top, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o777); err != nil {
		return "", err
	}
	// The folders on the way may have become a link to somewhere else since.
	dir, err := filepath.EvalSymlinks(filepath.Dir(dst))
	if err != nil {
		return "", err
	}
	if !below(dir, top) {
		return "", errors.New("the folder it was in now leads to another place; move that link away first")
	}
	dst = freeName(filepath.Join(dir, filepath.Base(dst)))
	slot := filepath.Join(top, trashDir, id)
	if err := os.Rename(filepath.Join(slot, name), dst); err != nil {
		return "", err
	}
	clearSlot(slot)
	back, err := filepath.Rel(t.root, dst)
	if err != nil {
		return "", err
	}
	return "/" + filepath.ToSlash(back), nil
}

// freeName returns p, or "name (2).ext" and so on if p is taken.
func freeName(p string) string {
	ext := filepath.Ext(p)
	stem := strings.TrimSuffix(p, ext)
	for i, c := 2, p; ; i++ {
		if _, err := os.Lstat(c); errors.Is(err, fs.ErrNotExist) {
			return c
		}
		c = stem + " (" + strconv.Itoa(i) + ")" + ext
	}
}

// clearSlot removes an entry's leftovers, and the trash folder with the last one.
func clearSlot(slot string) {
	os.Remove(slot)
	os.Remove(slot + ".json")
	os.Remove(filepath.Dir(slot))
}

// remove deletes one entry for good.
func (t *trash) remove(id string) error {
	top, err := t.find(id)
	if err != nil {
		return err
	}
	return dropSlot(top, id)
}

func dropSlot(top, id string) error {
	slot := filepath.Join(top, trashDir, id)
	if err := os.RemoveAll(slot); err != nil {
		return err
	}
	clearSlot(slot)
	return nil
}

// purge deletes for good what was deleted before the given time.
func (t *trash) purge(before time.Time) error {
	var first error
	t.each(func(top, id string, deleted time.Time) {
		if deleted.Before(before) {
			if err := dropSlot(top, id); err != nil && first == nil {
				first = err
			}
		}
	})
	return first
}

// tidy removes what has been kept long enough.
func (t *trash) tidy() error { return t.purge(time.Now().Add(-t.keep())) }
