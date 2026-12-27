package main

// Tools, Windows & Linux: installer files kept on the server: drivers, licensed apps, tools. They are uploaded
// from the page in pieces, each written straight to disk, so a large file never sits in memory
// and one that stopped halfway carries on where it was, also after a restart of the hub. Pieces
// of 8 MB also fit through proxies that refuse large requests. Files copied into the folder over
// the network (/config/pctools-files) are listed too.
//
// Every file is shown with its SHA-256, and one that changed outside this page is marked.
// They are only ever sent to a signed-in browser, always as a download.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	pcPiece     = 8 << 20
	pcKeepFree  = 1 << 30            // left free on the disk, whatever is uploaded
	pcUploadTTL = 7 * 24 * time.Hour // an upload nobody finished is deleted after this
	pcMaxUps    = 20
	pcSettle    = 10 * time.Second // a file changed less than this ago may still be being copied
)

// pcFile is what is known about a file besides its name.
type pcFile struct {
	Group   string    `json:"group,omitempty"`
	Version string    `json:"version,omitempty"`
	Notes   string    `json:"notes,omitempty"`
	Added   time.Time `json:"added,omitzero"`
	By      string    `json:"by,omitempty"`
	Size    int64     `json:"size"`
	MTime   time.Time `json:"mtime,omitzero"` // Size and MTime: when SHA256 was worked out
	SHA256  string    `json:"sha256,omitempty"`
	Was     string    `json:"was,omitempty"` // the sum before something other than this page changed the file
}

func (f *pcFile) current(fi fs.FileInfo) bool {
	return f != nil && f.SHA256 != "" && f.Size == fi.Size() && f.MTime.Equal(fi.ModTime())
}

type pcUpload struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Size    int64      `json:"size"`
	Group   string     `json:"group,omitempty"`
	Version string     `json:"version,omitempty"`
	Notes   string     `json:"notes,omitempty"`
	By      string     `json:"by"`
	Started time.Time  `json:"started"`
	sess    string     // the browser that entered the code for it
	busy    sync.Mutex // one piece at a time
}

// Unfinished uploads are hidden .part files, which backups leave out.
func (u *pcUpload) data() string { return "." + u.ID + ".data.part" }
func (u *pcUpload) info() string { return "." + u.ID + ".info.part" }

// root opens the folder: nothing opened through it can lead outside, not even over a link.
func (t *PCTools) root() (*os.Root, error) {
	if err := os.MkdirAll(t.dir, 0o775); err != nil {
		return nil, err
	}
	return os.OpenRoot(t.dir)
}

// checkFileName keeps the last part of a name, without what other systems don't allow.
func checkFileName(s string) (string, error) {
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	s = strings.Map(func(c rune) rune {
		if strings.ContainsRune(`<>:"|?*`, c) {
			return '_'
		}
		return c
	}, s)
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	switch {
	case s == "" || strings.HasPrefix(s, "."):
		return "", errors.New("the file needs a name that doesn't start with a dot")
	case !utf8.ValidString(s) || strings.ContainsFunc(s, hidden):
		return "", errors.New("the file's name has invisible characters in it: rename it first")
	case len(s) > 200:
		return "", errors.New("the file's name is too long: 200 characters at most")
	}
	return s, nil
}

func (t *PCTools) loadUploads() {
	names, _ := filepath.Glob(filepath.Join(t.dir, ".*.info.part"))
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, n := range names {
		u := &pcUpload{}
		b, err := os.ReadFile(n)
		if err == nil && json.Unmarshal(b, u) == nil && u.ID != "" && filepath.Base(n) == u.info() {
			t.ups[u.ID] = u
		}
	}
}

func (t *PCTools) offset(u *pcUpload) int64 {
	if fi, err := os.Lstat(filepath.Join(t.dir, u.data())); err == nil {
		return fi.Size()
	}
	return 0
}

func (t *PCTools) dropUpload(u *pcUpload) {
	t.mu.Lock()
	delete(t.ups, u.ID)
	t.mu.Unlock()
	_ = os.Remove(filepath.Join(t.dir, u.data()))
	_ = os.Remove(filepath.Join(t.dir, u.info()))
}

func (t *PCTools) free() int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(t.dir, &st); err != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

// Run works out sums and clears unfinished uploads, for as long as the hub runs.
func (t *PCTools) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if t.Enabled() {
			t.expireUploads(time.Now())
			t.sumFiles(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-t.hashes:
		}
	}
}

func (t *PCTools) expireUploads(now time.Time) {
	t.mu.Lock()
	var old []*pcUpload
	for _, u := range t.ups {
		last := u.Started
		if fi, err := os.Lstat(filepath.Join(t.dir, u.data())); err == nil && fi.ModTime().After(last) {
			last = fi.ModTime()
		}
		if now.Sub(last) > pcUploadTTL {
			old = append(old, u)
		}
	}
	t.mu.Unlock()
	for _, u := range old {
		if u.busy.TryLock() {
			t.dropUpload(u)
			u.busy.Unlock()
			L.Infof("pctools", "deleted the unfinished upload of %s after a week", u.Name)
		}
	}
}

// onDisk lists the files in the folder, and how many folders there are in it (which aren't shown).
func (t *PCTools) onDisk() ([]fs.FileInfo, int) {
	des, _ := os.ReadDir(t.dir)
	var out []fs.FileInfo
	folders := 0
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".") {
			continue
		}
		if de.IsDir() {
			folders++
			continue
		}
		if fi, err := de.Info(); err == nil && fi.Mode().IsRegular() {
			out = append(out, fi)
		}
	}
	return out, folders
}

// sumFiles works out the SHA-256 of new and changed files, one after the other.
func (t *PCTools) sumFiles(ctx context.Context) {
	list, _ := t.onDisk()
	for _, fi := range list {
		name := fi.Name()
		t.mu.Lock()
		ok := t.d.Files[name].current(fi)
		t.mu.Unlock()
		if ok || time.Since(fi.ModTime()) < pcSettle && time.Since(fi.ModTime()) >= 0 && !t.uploaded(name, fi) {
			continue
		}
		sum, after, err := t.sum(ctx, name)
		if err != nil {
			if ctx.Err() == nil {
				L.Once("pctools-sum:"+name, time.Hour, "pctools", "warn", "can't read %s: %v", name, err)
			}
			continue
		}
		if after.Size() != fi.Size() || !after.ModTime().Equal(fi.ModTime()) {
			continue // it changed while it was read: next time
		}
		t.mu.Lock()
		f := t.d.Files[name]
		if f == nil {
			f = &pcFile{Added: fi.ModTime(), By: "copied into the folder"}
			t.d.Files[name] = f
		}
		if f.SHA256 != "" && f.SHA256 != sum {
			f.Was = cmp.Or(f.Was, f.SHA256)
			L.Warnf("pctools", "%s was changed outside the Tools page: its SHA-256 was %s and is %s now", name, f.SHA256, sum)
		}
		if f.Was == sum {
			f.Was = ""
		}
		f.SHA256, f.Size, f.MTime = sum, fi.Size(), fi.ModTime()
		if err := t.saveLocked(); err != nil {
			L.Warnf("pctools", "saving: %v", err)
		}
		t.mu.Unlock()
	}
}

// uploaded: the file came whole from the page, so there is no need to wait for it to settle.
func (t *PCTools) uploaded(name string, fi fs.FileInfo) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	f := t.d.Files[name]
	return f != nil && f.SHA256 == "" && f.Size == fi.Size() && f.MTime.Equal(fi.ModTime())
}

func (t *PCTools) sum(ctx context.Context, name string) (string, fs.FileInfo, error) {
	root, err := t.root()
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for ctx.Err() == nil {
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if errors.Is(err, io.EOF) {
			fi, err := f.Stat()
			return hex.EncodeToString(h.Sum(nil)), fi, err
		}
		if err != nil {
			return "", nil, err
		}
	}
	return "", nil, ctx.Err()
}

func (t *PCTools) wake() {
	select {
	case t.hashes <- struct{}{}:
	default:
	}
}

func (t *PCTools) fileView() map[string]any {
	list, folders := t.onDisk()
	files := []map[string]any{}
	t.mu.Lock()
	defer t.mu.Unlock()
	waiting, seen := false, map[string]bool{}
	for _, fi := range list {
		f := t.d.Files[fi.Name()]
		seen[fi.Name()] = true
		m := map[string]any{"name": fi.Name(), "size": fi.Size(), "modified": fi.ModTime()}
		if f != nil {
			m["group"], m["version"], m["notes"], m["added"], m["by"], m["was"] = f.Group, f.Version, f.Notes, f.Added, f.By, f.Was
		}
		if f.current(fi) {
			m["sha256"] = f.SHA256
		} else {
			waiting = true
		}
		files = append(files, m)
	}
	// known, but not in the folder: after moving to a new server without the files, say
	for name, f := range t.d.Files {
		if !seen[name] {
			files = append(files, map[string]any{"name": name, "size": f.Size, "missing": true, "sha256": f.SHA256, "group": f.Group, "version": f.Version, "notes": f.Notes, "added": f.Added, "by": f.By})
		}
	}
	slices.SortFunc(files, func(a, b map[string]any) int {
		return cmp.Compare(strings.ToLower(a["name"].(string)), strings.ToLower(b["name"].(string)))
	})
	ups := []map[string]any{}
	for _, u := range t.ups {
		ups = append(ups, map[string]any{"id": u.ID, "name": u.Name, "size": u.Size, "offset": t.offset(u), "started": u.Started})
	}
	slices.SortFunc(ups, func(a, b map[string]any) int { return cmp.Compare(a["id"].(string), b["id"].(string)) })
	if waiting {
		t.wake()
	}
	return map[string]any{"list": files, "uploads": ups, "folders": folders, "free": max(0, t.free()-pcKeepFree), "piece": pcPiece, "inBackup": t.d.FilesInBackup}
}

func (t *PCTools) fileRoutes(on, guarded func(string, func(http.ResponseWriter, *http.Request, *Session) error)) {
	meta := func(group, version, notes string) (string, string, string, error) {
		group, version = strings.TrimSpace(group), strings.TrimSpace(version)
		if err := cmp.Or(checkLine("the group", group, 40), checkLine("the version", version, 60)); err != nil {
			return "", "", "", err
		}
		notes, err := checkBody("the note", "", notes)
		if err == nil && len(notes) > 4000 {
			err = errors.New("the note is too long: 4000 characters at most")
		}
		return group, version, notes, err
	}

	// starts an upload: the pieces follow
	guarded("POST /api/pctools/uploads", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in pcUpload
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		u := &pcUpload{ID: randHex(8), Size: in.Size, By: who(s), Started: time.Now(), sess: s.ID}
		var err error
		if u.Name, err = checkFileName(in.Name); err != nil {
			return err
		}
		if u.Group, u.Version, u.Notes, err = meta(in.Group, in.Version, in.Notes); err != nil {
			return err
		}
		if in.Size <= 0 {
			return errors.New("the file is empty")
		}
		if err := os.MkdirAll(t.dir, 0o775); err != nil {
			return codeErr{500, err}
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		if len(t.ups) >= pcMaxUps {
			return codeErr{409, errors.New("there are 20 unfinished uploads: finish or delete some first")}
		}
		room := t.free() - pcKeepFree
		for _, o := range t.ups {
			room -= o.Size - t.offset(o)
		}
		if in.Size > room {
			return codeErr{507, fmt.Errorf("there isn't room for it: %s is needed and %s is free (1 GB is always kept free)", sizeText(in.Size), sizeText(max(0, room)))}
		}
		if err := writeFileAtomic(filepath.Join(t.dir, u.info()), mustJSON(u), 0o600); err != nil {
			return codeErr{500, err}
		}
		t.ups[u.ID] = u
		writeJSON(w, 200, map[string]any{"id": u.ID, "offset": 0, "piece": pcPiece})
		return nil
	})

	upload := func(r *http.Request) (*pcUpload, error) {
		t.mu.Lock()
		defer t.mu.Unlock()
		if u := t.ups[r.PathValue("id")]; u != nil {
			return u, nil
		}
		return nil, codeErr{404, errors.New("this upload isn't there any more: start again")}
	}
	on("GET /api/pctools/uploads/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		u, err := upload(r)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"offset": t.offset(u), "size": u.Size})
		return nil
	})
	on("DELETE /api/pctools/uploads/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		u, err := upload(r)
		if err != nil {
			return err
		}
		if !u.busy.TryLock() {
			return codeErr{409, errors.New("a piece of it is just arriving: stop the upload first")}
		}
		defer u.busy.Unlock()
		t.dropUpload(u)
		writeJSON(w, 200, map[string]any{"ok": true})
		return nil
	})

	// one piece: ?offset= says where it goes, which must be where the file ends now
	on("PUT /api/pctools/uploads/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		u, err := upload(r)
		if err != nil {
			return err
		}
		if !u.busy.TryLock() {
			return codeErr{409, errors.New("another piece of this file is still arriving")}
		}
		defer u.busy.Unlock()
		if u.sess != s.ID { // carried on by another browser, or after a restart
			if t.unlocked(s) == 0 {
				return errPCLocked
			}
			u.sess = s.ID
		}
		root, err := t.root()
		if err != nil {
			return codeErr{500, err}
		}
		defer root.Close()
		f, err := root.OpenFile(u.data(), os.O_WRONLY|os.O_CREATE, 0o600)
		if err != nil {
			return codeErr{500, err}
		}
		defer f.Close()
		at, err := f.Seek(0, io.SeekEnd)
		if err != nil {
			return codeErr{500, err}
		}
		if off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64); err != nil || off != at {
			writeJSON(w, 409, map[string]any{"error": "this piece doesn't follow the last one", "offset": at})
			return nil
		}
		n, err := takePiece(r, f, filepath.Join(root.Name(), u.data()), at, u.Size)
		if at+n > u.Size {
			_ = f.Truncate(at)
			return errors.New("this is more than the file was said to be: it changed meanwhile, or it's another one")
		}
		if err != nil {
			// what arrived stays: the page asks how far it got and carries on
			if t.free() < 16<<20 {
				return codeErr{507, errors.New("the disk is full")}
			}
			return fmt.Errorf("the upload stopped: %w", err)
		}
		if at+n < u.Size {
			writeJSON(w, 200, map[string]any{"offset": at + n})
			return nil
		}
		if err := f.Sync(); err != nil {
			return codeErr{500, err}
		}
		name, err := t.finish(root, f, u)
		if err != nil {
			return codeErr{500, err}
		}
		L.Infof("pctools", "%s uploaded %s (%s)", who(s), name, sizeText(u.Size))
		writeJSON(w, 200, map[string]any{"offset": u.Size, "done": true, "name": name})
		return nil
	})

	on("GET /api/pctools/files/{name}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		name := r.PathValue("name")
		if n, err := checkFileName(name); err != nil || n != name {
			return errPCGone
		}
		root, err := t.root()
		if err != nil {
			return codeErr{500, err}
		}
		defer root.Close()
		if fi, err := root.Lstat(name); err != nil || !fi.Mode().IsRegular() {
			return errPCGone
		}
		f, err := root.Open(name)
		if err != nil {
			return errPCGone
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return errPCGone
		}
		// always a download: a page or picture among them must not open as part of the hub
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "private, no-cache")
		http.ServeContent(w, r, "", fi.ModTime(), f)
		return nil
	})
	on("PUT /api/pctools/files/{name}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in pcFile
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		group, version, notes, err := meta(in.Group, in.Version, in.Notes)
		if err != nil {
			return err
		}
		return t.change(w, nil, func() error {
			f := t.d.Files[r.PathValue("name")]
			if f == nil {
				return codeErr{409, errors.New("its SHA-256 is still being worked out: try again in a moment")}
			}
			f.Group, f.Version, f.Notes, f.Was = group, version, notes, "" // saving says you have seen that it changed
			return nil
		})
	})
	on("DELETE /api/pctools/files/{name}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		name := r.PathValue("name")
		if n, err := checkFileName(name); err != nil || n != name {
			return errPCGone
		}
		root, err := t.root()
		if err != nil {
			return codeErr{500, err}
		}
		defer root.Close()
		return t.change(w, nil, func() error {
			if fi, err := root.Lstat(name); err == nil && fi.IsDir() {
				return errPCGone
			}
			if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return codeErr{500, err}
			}
			delete(t.d.Files, name)
			L.Infof("pctools", "%s deleted %s", who(s), name)
			return nil
		})
	})
	on("PUT /api/pctools/files-in-backup", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct{ On bool }
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		return t.change(w, nil, func() error { t.d.FilesInBackup = in.On; return nil })
	})
}

// finish gives a complete upload its name. One that is taken stays: the new file gets (2).
func (t *PCTools) finish(root *os.Root, f *os.File, u *pcUpload) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	name, ext := u.Name, filepath.Ext(u.Name)
	for i := 2; ; i++ {
		_, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return "", err
		}
		name = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(u.Name, ext), i, ext)
	}
	_ = f.Chown(t.h.cfg.PUID, t.h.cfg.PGID)
	_ = f.Chmod(0o640)
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if err := root.Rename(u.data(), name); err != nil {
		return "", err
	}
	_ = root.Remove(u.info())
	delete(t.ups, u.ID)
	t.d.Files[name] = &pcFile{Group: u.Group, Version: u.Version, Notes: u.Notes, Added: time.Now(), By: u.By, Size: fi.Size(), MTime: fi.ModTime()}
	t.wake()
	return name, t.saveLocked()
}
