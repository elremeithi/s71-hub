package main

// Endpoints for the Android app's folder sync.
//
// Uploads are resumable: a file is sent in chunks that are appended to a
// hidden part file next to its destination, so a dropped connection only
// costs the current chunk. When the last chunk arrives the server checks the
// size and SHA-256 the client announced, and only then moves the file into
// place. A sync never overwrites anything on the server: a name clash either
// keeps both files, or moves the old one into a hidden .shelf-versions folder
// first. It deletes only when the phone's owner switched that on, only into
// the trash, and only a file that is still the one the phone knew.

import (
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"raidpilot/transfer"
)

const versionsDir = ".shelf-versions"

var uploadID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// notePictures reports whether a hidden folder holds the pictures of a note (.attachments.12,
// next to the note), as Nextcloud and Flowchat keep them. It stays out of lists, but a sync that
// asks for them gets them.
func notePictures(name string) bool {
	id, ok := strings.CutPrefix(name, ".attachments.")
	return ok && id != "" && !strings.HasPrefix(id, ".")
}

// handleSyncTree lists every file and folder below p, recursively. "whole" says that nothing in it
// was unreadable: what is missing from a list that isn't whole may still be there. "trash" says that
// /api/sync/delete works, "pictures" that the notes' pictures are in the list.
func (s *server) handleSyncTree(w http.ResponseWriter, r *http.Request) {
	rel, abs, err := s.resolve(r.URL.Query().Get("p"))
	if err != nil {
		fsError(w, err)
		return
	}
	pictures := r.URL.Query().Get("pictures") == "1"
	type file struct {
		Path  string `json:"p"`
		Size  int64  `json:"s"`
		MTime int64  `json:"m"`
	}
	files, dirs := []file{}, []string{}
	fi, err := os.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		writeJSON(w, map[string]any{"path": rel, "exists": false, "files": files, "dirs": dirs})
		return
	}
	if err != nil {
		fsError(w, err)
		return
	}
	if !fi.IsDir() {
		httpError(w, http.StatusConflict, "that path is a file, not a folder")
		return
	}
	ctx, whole := r.Context(), true
	err = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			whole = whole && errors.Is(err, fs.ErrNotExist) && p != abs
			return nil
		}
		if p == abs {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") && !(pictures && d.IsDir() && notePictures(d.Name())) && (!s.showHidden || d.Name() == versionsDir || d.Name() == trashDir || strings.HasPrefix(d.Name(), ".shelf-")) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		sub, _ := filepath.Rel(abs, p)
		sub = filepath.ToSlash(sub)
		if s.strays(p, d) {
			return nil
		}
		info, err := os.Stat(p) // follow symlinks
		if err != nil {
			whole = whole && errors.Is(err, fs.ErrNotExist)
			return nil
		}
		if info.IsDir() {
			dirs = append(dirs, sub)
		} else if info.Mode().IsRegular() {
			files = append(files, file{sub, info.Size(), info.ModTime().UnixMilli()})
		}
		return nil
	})
	if err != nil {
		return // client went away
	}
	writeJSON(w, map[string]any{"path": rel, "exists": true, "writable": !s.readonly && writable(abs), "files": files, "dirs": dirs,
		"whole": whole, "trash": s.trash != nil && s.trash.days > 0 && !s.readonly, "pictures": pictures})
}

// handleSyncDelete moves a file that was deleted on the phone to the trash, if it is still the one
// the phone knew: the same size and time. "folders" is how many of the folders around it are gone on
// the phone too; they go if nothing is left in them.
func (s *server) handleSyncDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path    string
		Size    int64
		MTime   int64
		Folders int
	}
	if !readJSON(w, r, &in) {
		return
	}
	rel, abs, err := s.resolve(in.Path)
	if err != nil {
		fsError(w, err)
		return
	}
	if rel == "/" || path.Base(rel) == versionsDir {
		httpError(w, http.StatusBadRequest, "invalid path")
		return
	}
	if s.trash == nil || s.trash.days == 0 {
		httpError(w, http.StatusConflict, "this server has no trash, so a sync doesn't delete anything here")
		return
	}
	fi, err := os.Lstat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		writeJSON(w, map[string]any{"ok": true, "trash": ""}) // gone already
		return
	}
	if err != nil {
		fsError(w, err)
		return
	}
	if !fi.Mode().IsRegular() {
		httpError(w, http.StatusConflict, "that isn't a file")
		return
	}
	if d := fi.ModTime().UnixMilli() - in.MTime; fi.Size() != in.Size || d > 2000 || d < -2000 {
		httpError(w, http.StatusConflict, "it changed on the server since the last sync, so it stays")
		return
	}
	id, err := s.trash.put(abs)
	if err != nil {
		fsError(w, err)
		return
	}
	for dir := path.Dir(rel); in.Folders > 0 && dir != "/" && dir != "."; dir = path.Dir(dir) {
		if os.Remove(filepath.Join(s.root, filepath.FromSlash(dir))) != nil { // something is still in it
			break
		}
		in.Folders--
	}
	writeJSON(w, map[string]any{"ok": true, "trash": id})
}

// fileSum returns a file's SHA-256, remembering it while the file is unchanged.
var sumCache sync.Map // path|size|mtime -> sum

func fileSum(p string, fi fs.FileInfo) string {
	key := fmt.Sprintf("%s|%d|%d", p, fi.Size(), fi.ModTime().UnixNano())
	if v, ok := sumCache.Load(key); ok {
		return v.(string)
	}
	sum, _, err := hashFile(p)
	if err != nil {
		return ""
	}
	sumCache.Store(key, sum)
	return sum
}

// handleSyncHash returns the SHA-256 of one file.
func (s *server) handleSyncHash(w http.ResponseWriter, r *http.Request) {
	_, abs, err := s.resolve(r.URL.Query().Get("p"))
	if err != nil {
		fsError(w, err)
		return
	}
	fi, err := os.Stat(abs)
	if err != nil || fi.IsDir() {
		fsError(w, fs.ErrNotExist)
		return
	}
	sum := fileSum(abs, fi)
	if sum == "" {
		httpError(w, http.StatusInternalServerError, "cannot read the file")
		return
	}
	writeJSON(w, map[string]any{"sha256": sum, "s": fi.Size(), "m": fi.ModTime().UnixMilli()})
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || fi.IsDir() {
		return "", 0, fs.ErrNotExist
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// partTarget resolves the destination of a chunked upload and its part file.
func (s *server) partTarget(w http.ResponseWriter, r *http.Request) (rel, dst, part string, ok bool) {
	q := r.URL.Query()
	rel, dst, err := s.resolve(q.Get("p") + "/" + q.Get("name"))
	if err != nil || rel == "/" || path.Base(rel) == versionsDir {
		httpError(w, http.StatusBadRequest, "invalid upload path")
		return "", "", "", false
	}
	id := q.Get("id")
	if !uploadID.MatchString(id) {
		httpError(w, http.StatusBadRequest, "invalid upload id")
		return "", "", "", false
	}
	return rel, dst, filepath.Join(filepath.Dir(dst), ".shelf-part-"+id), true
}

// handleSyncOffset tells a client how much of an interrupted upload arrived.
func (s *server) handleSyncOffset(w http.ResponseWriter, r *http.Request) {
	_, _, part, ok := s.partTarget(w, r)
	if !ok {
		return
	}
	var n int64
	if fi, err := os.Stat(part); err == nil {
		n = fi.Size()
	}
	writeJSON(w, map[string]any{"offset": n})
}

// Checksum state of an upload in progress, kept between chunks so the last
// chunk does not have to re-read the whole file (a proxy such as Cloudflare
// gives up on a request after 100 seconds).
type partState struct {
	Part   string `json:"part"`   // the part file next to the destination
	Offset int64  `json:"offset"` // bytes covered by Digest
	Digest []byte `json:"digest"` // marshalled SHA-256 state
}

func (s *server) statePath(id string) string { return filepath.Join(s.cache, "uploads", id+".json") }

// partHash returns the SHA-256 of the first size bytes of part, resuming from
// the saved state and hashing only what it does not cover yet.
func (s *server) partHash(id, part string, size int64) (hash.Hash, error) {
	h := sha256.New()
	var from int64
	var st partState
	if b, err := os.ReadFile(s.statePath(id)); err == nil && json.Unmarshal(b, &st) == nil && st.Part == part && st.Offset <= size {
		if h.(encoding.BinaryUnmarshaler).UnmarshalBinary(st.Digest) == nil {
			from = st.Offset
		} else {
			h = sha256.New()
		}
	}
	if from < size {
		f, err := os.Open(part)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if _, err := f.Seek(from, io.SeekStart); err != nil {
			return nil, err
		}
		if _, err := io.CopyN(h, f, size-from); err != nil {
			return nil, err
		}
	}
	return h, nil
}

func (s *server) saveState(id, part string, h hash.Hash, offset int64) {
	d, err := h.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return
	}
	b, _ := json.Marshal(partState{Part: part, Offset: offset, Digest: d})
	p := s.statePath(id)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if os.WriteFile(p+".tmp", b, 0o644) == nil {
		os.Rename(p+".tmp", p)
	}
}

func (s *server) dropUpload(id, part string) {
	os.Remove(part)
	os.Remove(s.statePath(id))
}

// handleSyncCancel discards an unfinished upload.
func (s *server) handleSyncCancel(w http.ResponseWriter, r *http.Request) {
	_, _, part, ok := s.partTarget(w, r)
	if !ok {
		return
	}
	s.dropUpload(r.URL.Query().Get("id"), part)
	writeJSON(w, map[string]any{"ok": true})
}

// handleSyncChunk appends one chunk at the given offset. With final=1 it
// verifies the whole file and moves it into place.
func (s *server) handleSyncChunk(w http.ResponseWriter, r *http.Request) {
	rel, dst, part, ok := s.partTarget(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	id := q.Get("id")
	offset, err := strconv.ParseInt(q.Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		httpError(w, http.StatusBadRequest, "invalid offset")
		return
	}
	if err := os.MkdirAll(filepath.Dir(part), 0o777); err != nil {
		fsError(w, err)
		return
	}
	if q.Get("final") == "1" && offset == 0 { // it came in pieces and is here already
		if n, ok := transfer.Take(r, part); ok {
			os.Remove(s.statePath(id))
			h, err := s.partHash(id, part, n)
			if err != nil {
				s.dropUpload(id, part)
				fsError(w, err)
				return
			}
			s.finishUpload(w, r, rel, dst, part, h, n)
			return
		}
	}
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE, 0o666)
	if err != nil {
		fsError(w, err)
		return
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		fsError(w, err)
		return
	}
	if fi.Size() != offset {
		f.Close()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		fmt.Fprintf(w, `{"error":"offset mismatch","offset":%d}`, fi.Size())
		return
	}
	h, err := s.partHash(id, part, offset)
	if err != nil {
		f.Close()
		fsError(w, err)
		return
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		f.Close()
		fsError(w, err)
		return
	}
	// The file and the checksum see the same bytes; what arrived before a
	// dropped connection is kept, and the client resumes after it.
	n, err := io.Copy(io.MultiWriter(f, h), r.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	s.saveState(id, part, h, offset+n)
	if err != nil {
		httpError(w, http.StatusInternalServerError, "chunk interrupted: "+err.Error())
		return
	}
	size := offset + n
	if q.Get("final") != "1" {
		writeJSON(w, map[string]any{"offset": size})
		return
	}
	s.finishUpload(w, r, rel, dst, part, h, size)
}

// finishUpload checks the whole file before it becomes visible.
func (s *server) finishUpload(w http.ResponseWriter, r *http.Request, rel, dst, part string, h hash.Hash, size int64) {
	q := r.URL.Query()
	id := q.Get("id")
	wantSize, _ := strconv.ParseInt(q.Get("size"), 10, 64)
	sum := hex.EncodeToString(h.Sum(nil))
	if size != wantSize || (q.Get("sha256") != "" && !strings.EqualFold(q.Get("sha256"), sum)) {
		s.dropUpload(id, part)
		httpError(w, http.StatusUnprocessableEntity, "the uploaded file does not match its checksum; it was discarded, please retry")
		return
	}
	if ms, err := strconv.ParseInt(q.Get("mtime"), 10, 64); err == nil && ms > 0 {
		t := time.UnixMilli(ms)
		os.Chtimes(part, t, t)
	}

	final, duplicate, err := placeFile(part, dst, sum, size, q.Get("mode") == "backup")
	os.Remove(s.statePath(id))
	if err != nil {
		os.Remove(part)
		fsError(w, err)
		return
	}
	writeJSON(w, map[string]any{
		"path":      path.Join(path.Dir(rel), filepath.Base(final)),
		"size":      size,
		"sha256":    sum,
		"duplicate": duplicate,
	})
}

// partJanitor removes uploads nobody has continued for a few days.
func (s *server) partJanitor() {
	for {
		dir := filepath.Join(s.cache, "uploads")
		des, _ := os.ReadDir(dir)
		for _, de := range des {
			fi, err := de.Info()
			if err != nil || time.Since(fi.ModTime()) < 72*time.Hour {
				continue
			}
			var st partState
			if b, err := os.ReadFile(filepath.Join(dir, de.Name())); err == nil && json.Unmarshal(b, &st) == nil &&
				strings.HasPrefix(filepath.Base(st.Part), ".shelf-part-") {
				os.Remove(st.Part)
			}
			os.Remove(filepath.Join(dir, de.Name()))
		}
		time.Sleep(time.Hour)
	}
}

// placeFile moves a verified part file to dst without losing anything that
// is already there. If dst holds identical content the part is dropped. In
// backup mode an existing different file is moved to .shelf-versions and
// replaced; otherwise the new file gets a free "name (2)" style name.
func placeFile(part, dst, sum string, size int64, backup bool) (final string, duplicate bool, err error) {
	if fi, err := os.Stat(dst); err == nil {
		if fi.IsDir() {
			return placeFile(part, uniquePath(dst), sum, size, false)
		}
		if fi.Size() == size && fileSum(dst, fi) == sum {
			os.Chtimes(dst, fi.ModTime(), mustStat(part).ModTime())
			os.Remove(part)
			return dst, true, nil
		}
		if backup {
			vdir := filepath.Join(filepath.Dir(dst), versionsDir)
			if err := os.MkdirAll(vdir, 0o777); err != nil {
				return "", false, err
			}
			ext := filepath.Ext(dst)
			stem := strings.TrimSuffix(filepath.Base(dst), ext)
			keep := uniquePath(filepath.Join(vdir, stem+"~"+fi.ModTime().Format("2006-01-02_150405")+ext))
			if err := os.Rename(dst, keep); err != nil {
				return "", false, err
			}
		} else {
			dst = uniquePath(dst)
		}
	}
	if err := os.Rename(part, dst); err != nil {
		return "", false, err
	}
	return dst, false, nil
}

func mustStat(p string) fs.FileInfo {
	fi, err := os.Stat(p)
	if err != nil {
		return zeroInfo{}
	}
	return fi
}

type zeroInfo struct{}

func (zeroInfo) Name() string       { return "" }
func (zeroInfo) Size() int64        { return 0 }
func (zeroInfo) Mode() fs.FileMode  { return 0 }
func (zeroInfo) ModTime() time.Time { return time.Now() }
func (zeroInfo) IsDir() bool        { return false }
func (zeroInfo) Sys() any           { return nil }

// handleMkdirAll creates a folder and any missing parents.
func (s *server) handleMkdirAll(w http.ResponseWriter, r *http.Request) {
	var in struct{ Path string }
	if !readJSON(w, r, &in) {
		return
	}
	rel, abs, err := s.resolve(in.Path)
	if err != nil {
		fsError(w, err)
		return
	}
	if err := os.MkdirAll(abs, 0o777); err != nil {
		fsError(w, err)
		return
	}
	writeJSON(w, map[string]any{"path": rel})
}
