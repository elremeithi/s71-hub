package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/yeka/zip"
)

// Flowchat can keep notes as Markdown files in a folder inside Shelf's files (its notefiles.js).
// They aren't in Flowchat's own folder, so its backup doesn't hold them, and a backup of the
// shared folders is off by default. They are a part of their own instead: in every full backup
// from the moment a folder is set.

const (
	notesPart = "notes"
	notesApp  = "notes"   // the menu entry: a page of Flowchat's own, /app/flowchat/notes/
	notesMax  = 512 << 20 // a larger "note" is a log or a dump with a .txt name
)

var (
	noteFile   = regexp.MustCompile(`(?i)\.(md|markdown|txt|note)$`)
	noteImage  = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|avif|bmp|svg)$`)
	noteAttach = regexp.MustCompile(`^\.attachments\.[\w-]{1,64}$`)
)

// notesFolder is the folder set in Flowchat, inside Shelf's files, or "" when none is.
// It is kept when the notes are switched off: the files are still there.
func (h *Hub) notesFolder() string {
	data, err := os.ReadFile(filepath.Join(h.cfg.ConfigDir, "flowchat", "notefiles.json"))
	if err != nil {
		return ""
	}
	var c struct{ Folder string }
	if json.Unmarshal(data, &c) != nil {
		return ""
	}
	return strings.Trim(c.Folder, "/")
}

// notesDir is where that folder really is, and an error when it isn't there or leads out of Shelf.
func (h *Hub) notesDir() (string, error) {
	folder := h.notesFolder()
	if folder == "" {
		return "", errors.New("no folder for notes is set in Flowchat")
	}
	dir, err := h.shelfDir(folder)
	if err != nil {
		return "", fmt.Errorf("the notes folder %q: %w", folder, err)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("the notes folder %q isn't in Shelf's files", folder)
	}
	return real, nil
}

// notesParts is the notes folder as a part of the backup; none when no folder is set or it isn't there.
func (b *Backups) notesParts() []Part {
	dir, err := b.h.notesDir()
	if err != nil {
		return nil
	}
	return []Part{{ID: notesPart, Name: "Flowchat: notes as files", Dir: dir, Keep: keepNote}}
}

// keepNote says what of the notes folder is a note or belongs to one: the folder can hold other
// files too, and those are Shelf's. Links are left out: one could lead anywhere on the server.
func keepNote(rel string, fi os.FileInfo) bool {
	if rel == "." {
		return fi.IsDir()
	}
	attached := false
	for _, s := range strings.Split(filepath.ToSlash(rel), "/") {
		in := noteAttach.MatchString(s)
		if strings.HasPrefix(s, ".") && !in { // hidden: a trash, a file being written, or ".."
			return false
		}
		attached = attached || in
	}
	if fi.IsDir() {
		return true
	}
	if !fi.Mode().IsRegular() || strings.HasPrefix(fi.Name(), ".") {
		return false
	}
	return attached || noteImage.MatchString(fi.Name()) || noteFile.MatchString(fi.Name()) && fi.Size() <= notesMax
}

// recInfo is a file in a backup, for keepNote.
type recInfo struct{ FileRec }

func (r recInfo) Name() string       { return path.Base(r.Path) }
func (r recInfo) Size() int64        { return r.FileRec.Size }
func (r recInfo) ModTime() time.Time { return r.MTime }
func (r recInfo) IsDir() bool        { return r.Type == "dir" }
func (r recInfo) Sys() any           { return nil }
func (r recInfo) Mode() fs.FileMode {
	switch r.Type {
	case "dir":
		return fs.ModeDir | 0o755
	case "file":
		return 0o644
	}
	return fs.ModeIrregular
}

// restoreNotes puts the notes of a backup into the folder that is set now. Nothing is lost by it:
// notes the backup doesn't have stay, and one that is different now is kept beside the restored one.
func (b *Backups) restoreNotes(byName map[string]*zip.File, m *Manifest, pw string, prog progressWriter) error {
	folder := b.h.notesFolder()
	if folder == "" {
		return errors.New(`there is no folder to put them in: switch on "Notes as files" in Flowchat first, or restore Flowchat from this backup too`)
	}
	dir, err := b.h.shelfDir(folder)
	if err != nil {
		return err
	}
	top, err := filepath.EvalSymlinks(b.h.shelfRoot())
	if err != nil {
		return errors.New("Shelf's files can't be reached")
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := notesMkdir(top, filepath.FromSlash(folder), FileRec{UID: b.h.cfg.PUID, GID: b.h.cfg.PGID}); err != nil {
			return err
		}
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil || !strings.HasPrefix(dir, top+string(filepath.Separator)) {
		return errors.New("the notes folder is outside Shelf")
	}
	var entries []FileRec
	for _, e := range m.Entries {
		if rel, ok := strings.CutPrefix(e.Path, notesPart+"/"); ok && keepNote(rel, recInfo{e}) {
			entries = append(entries, e)
		}
	}
	// All of them beside the notes first, checked, and only then into place.
	tmp, err := os.MkdirTemp(dir, ".notes-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := extract(byName, entries, notesPart, tmp, pw, prog); err != nil {
		return err
	}
	stamp := time.Now().Format("2006-01-02 15.04.05")
	for _, e := range entries {
		rel := filepath.FromSlash(strings.TrimPrefix(e.Path, notesPart+"/"))
		from, to := filepath.Join(tmp, rel), filepath.Join(dir, rel)
		if e.Type == "dir" {
			if err := notesMkdir(dir, rel, e); err != nil {
				return err
			}
			continue
		}
		if err := notesMkdir(dir, filepath.Dir(rel), e); err != nil {
			return err
		}
		if fi, err := os.Lstat(to); err == nil {
			if fi.Mode().IsRegular() && sameFile(from, to) {
				continue
			}
			ext := filepath.Ext(to)
			aside := fmt.Sprintf("%s (before restore %s)%s", strings.TrimSuffix(to, ext), stamp, ext)
			if err := os.Rename(to, aside); err != nil {
				return err
			}
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
	}
	return nil
}

// notesMkdir makes a folder of the notes if it isn't there, with e's owner. A link on the way is refused.
func notesMkdir(dir, rel string, e FileRec) error {
	if rel == "." {
		return nil
	}
	p := dir
	for _, s := range strings.Split(rel, string(filepath.Separator)) {
		p = filepath.Join(p, s)
		fi, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			if err := os.Mkdir(p, 0o777); err != nil {
				return err
			}
			_ = os.Chown(p, e.UID, e.GID)
			if e.Type == "dir" {
				_ = os.Chmod(p, os.FileMode(e.Mode)&os.ModePerm)
			}
			continue
		}
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s is in the way: it isn't a folder", p)
		}
	}
	return nil
}

func sameFile(a, b string) bool {
	x, err := os.Open(a)
	if err != nil {
		return false
	}
	defer x.Close()
	y, err := os.OpenFile(b, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer y.Close()
	p, q := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, err1 := io.ReadFull(x, p)
		k, err2 := io.ReadFull(y, q)
		if n != k || !slices.Equal(p[:n], q[:k]) {
			return false
		}
		if err1 != nil || err2 != nil {
			return err1 != nil && err2 != nil
		}
	}
}

// notesOn says whether Notes is in the menu. Flowchat keeps the notes, so it has to be on; somebody
// else needs Shelf too, because theirs are files in their own folder.
func (h *Hub) notesOn() bool {
	if h.main != nil {
		return h.main.serviceOn(notesApp) && h.appOn("flowchat") && h.appOn("shelf")
	}
	return h.serviceOn(notesApp) && h.appOn("flowchat")
}

func notesItem() MenuItem {
	return MenuItem{ID: notesApp, Name: "Notes", Path: "/app/flowchat/notes/"}
}

// notesEnv tells Flowchat where Shelf's files are, so it can offer to keep notes there
// (ENABLE_NOTES=false: it doesn't).
func notesEnv(pass func(...string) []string) []string {
	if !envOn("notes") {
		return nil
	}
	return append([]string{"NOTES_ROOT=" + shelfShare()}, pass("SHELF_READONLY", "TRASH_DAYS")...)
}
