package main

// Files that people put in the hub's backups folder (or the appdata share) by hand, offered when
// restoring or importing, so nothing has to be uploaded from the browser.

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type foundFile struct {
	Where    string    `json:"where,omitempty"` // "backups" or "appdata"
	Path     string    `json:"path"`            // inside that folder, with /
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// findFiles lists matching files under root, at most depth folders down, newest first, within
// a time limit (big apps keep many files in appdata).
func findFiles(root string, depth int, maxSize int64, match func(string) bool) []foundFile {
	out := []foundFile{}
	deadline := time.Now().Add(4 * time.Second)
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || time.Now().After(deadline) {
			if d != nil && d.IsDir() && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if p != root && (strings.Count(rel, string(filepath.Separator)) >= depth || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || !d.Type().IsRegular() || !match(d.Name()) {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.Size() <= maxSize {
			out = append(out, foundFile{Path: filepath.ToSlash(rel), Size: fi.Size(), Modified: fi.ModTime()})
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

// serveFileFrom sends root/rel if it really is a matching file inside root (not a link out of it).
func serveFileFrom(w http.ResponseWriter, r *http.Request, root, rel string, maxSize int64, match func(string) bool) {
	rel = filepath.FromSlash(rel)
	full := filepath.Join(root, rel)
	if rel == "" || filepath.IsAbs(rel) || !strings.HasPrefix(full, filepath.Clean(root)+string(filepath.Separator)) || !match(filepath.Base(full)) || strings.HasPrefix(filepath.Base(full), ".") {
		writeJSON(w, 400, map[string]any{"error": "not a file this can use"})
		return
	}
	real, err := filepath.EvalSymlinks(full)
	rr, err2 := filepath.EvalSymlinks(root)
	if err != nil || err2 != nil || !strings.HasPrefix(real, rr+string(filepath.Separator)) {
		writeJSON(w, 404, map[string]any{"error": "file not found"})
		return
	}
	fi, err := os.Stat(full)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxSize {
		writeJSON(w, 404, map[string]any{"error": "file not found"})
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, full)
}

// backupHostPath: where a folder of the container is on the server (e.g. /mnt/user/backups/s71-hub), for messages.
func backupHostPath(dir string) string {
	if h := mounts(hostMountsFn())[dir]; h != "" {
		return h
	}
	return dir
}

// Other files in the backups folder (not the hub's own zips), e.g. an nzb360 backup for ArrDeck.
const otherBackupMax = 32 << 20

func isOtherBackup(name string) bool { return !strings.HasSuffix(strings.ToLower(name), ".part") }

// otherBackupFiles: files in the backups folder that aren't the hub's own backup zips.
func otherBackupFiles(dir string) []foundFile {
	files := []foundFile{}
	for _, f := range findFiles(dir, 2, otherBackupMax, isOtherBackup) {
		if !strings.HasSuffix(strings.ToLower(f.Path), ".zip") || strings.Contains(f.Path, "/") {
			files = append(files, f)
		} else if bi, err := readInfo(filepath.Join(dir, f.Path)); err != nil || bi == nil {
			files = append(files, f)
		}
	}
	return files
}
