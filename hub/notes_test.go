package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// notesHub is a hub with a Shelf folder of its own and backups, and notes as files in "docs/Notes".
func notesHub(t *testing.T) (h *Hub, shelf string) {
	t.Helper()
	h = testHub(t)
	h.cfg.PUID, h.cfg.PGID = os.Getuid(), os.Getgid()
	h.cfg.BackupDir = t.TempDir()
	h.backups = newBackups(h)
	shelf = filepath.Join(t.TempDir(), "shelf")
	t.Setenv("SHELF_ROOT", shelf)
	write(t, filepath.Join(shelf, "docs", "Notes", "a.md"), "A")
	write(t, filepath.Join(h.cfg.ConfigDir, "flowchat", "notefiles.json"), `{"on":true,"folder":"docs/Notes"}`)
	write(t, filepath.Join(h.cfg.ConfigDir, "flowchat", "notes.json"), "sealed notes")
	return h, shelf
}

func write(t *testing.T, p, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func partOf(b *Backups, id string) (Part, bool) {
	ps := b.parts()
	i := slices.IndexFunc(ps, func(p Part) bool { return p.ID == id })
	if i < 0 {
		return Part{}, false
	}
	return ps[i], true
}

// backUp makes a backup of the parts and returns what is in it.
func backUp(t *testing.T, b *Backups, ids ...string) (string, *Manifest) {
	t.Helper()
	var sel []Part
	for _, id := range ids {
		p, ok := partOf(b, id)
		if !ok {
			t.Fatalf("no part %s", id)
		}
		p.App = "" // nothing runs here
		sel = append(sel, p)
	}
	name, err := b.run(&Job{}, "full", sel)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(b.h.cfg.BackupDir, name)
	m, err := readManifest(file, b.h.cfg.BackupPassword)
	if err != nil {
		t.Fatal(err)
	}
	return file, m
}

func TestNotesInBackup(t *testing.T) {
	h, shelf := notesHub(t)
	dir := filepath.Join(shelf, "docs", "Notes")
	write(t, filepath.Join(shelf, "secret.md"), "elsewhere")
	for p, text := range map[string]string{
		"Work/Plan.md": "plan", "Work/.attachments.12/pic (1).png": "png", "Work/.attachments.12/form.pdf": "pdf", "old.jpg": "jpg", "سفر/رحلة.txt": "trip",
		"big.iso": "no note", ".s71-trash/x/gone.md": "gone", ".notes-trash/y/gone.md": "gone", ".hidden.md": "hidden", "Work/.notes-0123456789abcdef.part": "half", ".attachments.12": "a file",
	} {
		write(t, filepath.Join(dir, p), text)
	}
	if err := os.Symlink(filepath.Join(shelf, "secret.md"), filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shelf, filepath.Join(dir, "up")); err != nil {
		t.Fatal(err)
	}
	_, m := backUp(t, h.backups, "flowchat", notesPart)
	var got []string
	for _, e := range m.Entries {
		if rel, ok := strings.CutPrefix(e.Path, "notes/"); ok && e.Type == "file" {
			got = append(got, rel)
		}
		if e.Type == "symlink" {
			t.Errorf("a link is in the backup: %s", e.Path)
		}
	}
	slices.Sort(got)
	want := []string{"Work/.attachments.12/form.pdf", "Work/.attachments.12/pic (1).png", "Work/Plan.md", "a.md", "old.jpg", "سفر/رحلة.txt"}
	if !slices.Equal(got, want) {
		t.Errorf("in the backup: %q, want %q", got, want)
	}
	if !slices.ContainsFunc(m.Entries, func(e FileRec) bool { return e.Path == "flowchat/notes.json" }) {
		t.Error("the encrypted notes are not in the backup")
	}
	if n, _ := dirSize(dir, nil, keepNote); n != int64(len("pdf"+"png"+"plan"+"A"+"jpg"+"trip")) {
		t.Errorf("size %d", n)
	}
}

// The notes are a part of full backups from the moment a folder is set, also when they are
// switched off again, and never when the folder leads out of Shelf's files.
func TestNotesPart(t *testing.T) {
	h, shelf := notesHub(t)
	conf := filepath.Join(h.cfg.ConfigDir, "flowchat", "notefiles.json")
	has := func() bool { p, ok := partOf(h.backups, notesPart); return ok && !p.Big }
	if !has() {
		t.Error("not in a full backup")
	}
	write(t, conf, `{"on":false,"folder":"docs/Notes"}`)
	if !has() {
		t.Error("switched off, the files are not backed up any more")
	}
	if err := os.Symlink("/etc", filepath.Join(shelf, "out")); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"", "/", "missing", "..", "../x", "docs/../../x", ".hidden", "out", "docs/.s71-trash"} {
		write(t, conf, `{"on":true,"folder":"`+folder+`"}`)
		if p, ok := partOf(h.backups, notesPart); ok {
			t.Errorf("folder %q: %s would be backed up", folder, p.Dir)
		}
	}
	os.Remove(conf)
	if has() {
		t.Error("a part without the notes ever being switched on")
	}
}

func TestNotesRestore(t *testing.T) {
	h, shelf := notesHub(t)
	h.cfg.BackupPassword = "backup-password"
	b := h.backups
	dir := filepath.Join(shelf, "docs", "Notes")
	write(t, filepath.Join(dir, "Work", ".attachments.1", "p.png"), "png")
	write(t, filepath.Join(dir, "Work", "same.md"), "same")
	day := time.Date(2024, 3, 5, 10, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(dir, "a.md"), day, day); err != nil {
		t.Fatal(err)
	}
	file, m := backUp(t, b, notesPart)

	// Changed, new and deleted since.
	write(t, filepath.Join(dir, "a.md"), "A, changed later")
	write(t, filepath.Join(dir, "new.md"), "new")
	if err := os.RemoveAll(filepath.Join(dir, "Work", ".attachments.1")); err != nil {
		t.Fatal(err)
	}
	restore := func() error { return b.restore(&Job{}, file, h.cfg.BackupPassword, m, []string{notesPart}, false) }
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(dir, "a.md")); got != "A" {
		t.Errorf("a.md is %q", got)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "a.md")); !fi.ModTime().Equal(day) {
		t.Errorf("its date is %v", fi.ModTime())
	}
	aside, _ := filepath.Glob(filepath.Join(dir, "a (before restore *).md"))
	if len(aside) != 1 || readFile(t, aside[0]) != "A, changed later" {
		t.Errorf("the changed note was not kept: %v", aside)
	}
	if readFile(t, filepath.Join(dir, "new.md")) != "new" || readFile(t, filepath.Join(dir, "Work", ".attachments.1", "p.png")) != "png" {
		t.Error("a new note or a picture is gone")
	}
	if got, _ := filepath.Glob(filepath.Join(dir, "Work", "*before restore*")); len(got) != 0 {
		t.Errorf("a note that was the same is kept twice: %v", got)
	}
	if got, _ := filepath.Glob(filepath.Join(dir, ".notes-restore-*")); len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}

	// On a new server: Flowchat's settings come from the backup, and the folder is made.
	if err := os.RemoveAll(filepath.Join(shelf, "docs")); err != nil {
		t.Fatal(err)
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(dir, "Work", "same.md")) != "same" {
		t.Error("not restored into a new folder")
	}
	os.Remove(filepath.Join(h.cfg.ConfigDir, "flowchat", "notefiles.json"))
	if err := restore(); err == nil || !strings.Contains(err.Error(), "Notes as files") {
		t.Errorf("without a folder: %v", err)
	}
}

// Nothing leads a restore out of the folder: not a link in it, nor a backup made by hand.
func TestNotesRestoreStaysInside(t *testing.T) {
	h, shelf := notesHub(t)
	b := h.backups
	dir := filepath.Join(shelf, "docs", "Notes")
	write(t, filepath.Join(dir, "Work", "b.md"), "B")
	file, m := backUp(t, b, notesPart)
	out := t.TempDir()
	if err := os.RemoveAll(filepath.Join(dir, "Work")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(dir, "Work")); err != nil {
		t.Fatal(err)
	}
	if err := b.restore(&Job{}, file, "", m, []string{notesPart}, false); err == nil {
		t.Error("restored through a link")
	}
	for i, p := range []string{"notes/../../x.md", "notes/.s71-trash/x.md", "notes/l", "notes/run.sh"} {
		e := m.Entries[slices.IndexFunc(m.Entries, func(e FileRec) bool { return e.Type == "file" })]
		e.Path = p
		if i == 2 {
			e.Type, e.Target = "symlink", out
		}
		if err := b.restore(&Job{}, file, "", &Manifest{Entries: []FileRec{e}}, []string{notesPart}, false); err != nil {
			t.Errorf("%s: %v", p, err) // left out, not an error
		}
	}
	if des, _ := os.ReadDir(out); len(des) != 0 {
		t.Errorf("written outside: %v", des)
	}
	for _, p := range []string{"docs/x.md", "x.md", "docs/Notes/.s71-trash", "docs/Notes/l", "docs/Notes/run.sh"} {
		if _, err := os.Lstat(filepath.Join(shelf, p)); err == nil {
			t.Errorf("%s was written", p)
		}
	}
}

func TestNotesEnv(t *testing.T) {
	t.Setenv("SHELF_ROOT", "/somewhere")
	t.Setenv("TRASH_DAYS", "7")
	env := func() []string {
		for _, d := range testHub(t).apps.Defs() {
			if d.ID == "flowchat" {
				return d.Env
			}
		}
		return nil
	}
	if e := env(); !slices.Contains(e, "NOTES_ROOT=/somewhere") || !slices.Contains(e, "TRASH_DAYS=7") {
		t.Errorf("Flowchat isn't told where Shelf's files are: %v", e)
	}
	t.Setenv("ENABLE_NOTES", "false")
	if slices.ContainsFunc(env(), func(s string) bool { return strings.HasPrefix(s, "NOTES_ROOT") }) {
		t.Error("offered although ENABLE_NOTES=false")
	}
}
