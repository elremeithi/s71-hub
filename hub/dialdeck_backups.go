package main

// DialDeck's restore can pick a backup file that is already on the server, in the appdata
// share (the hub's read-only "Old app data" folder, /import = /mnt/user/appdata), instead of
// one uploaded from the browser. A signed-in DialDeck device lists them and fetches one; the
// browser then restores it as it does an uploaded file.

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const ddBackupMax = 64 << 20

// isDialDeckBackupName: DialDeck's own exports and the other speed-dial add-ons' backups it can import.
func isDialDeckBackupName(name string) bool {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, ".group_speed_dial"):
		return true
	case strings.HasSuffix(n, ".json"):
		return strings.Contains(n, "dialdeck") || strings.Contains(n, "speed_dial") || strings.Contains(n, "speeddial") || strings.Contains(n, "speed-dial")
	}
	return false
}

type ddBackupFile struct {
	Path     string    `json:"path"` // inside the appdata share
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// findDialDeckBackups walks the appdata share a few folders deep (appdata/<app>/<folder>/<file>),
// within a time limit, as big apps keep many files there.
func findDialDeckBackups(root string) []ddBackupFile {
	out := []ddBackupFile{}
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
			if p != root && (strings.Count(rel, string(filepath.Separator)) >= 3 || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !isDialDeckBackupName(d.Name()) {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.Size() <= ddBackupMax {
			out = append(out, ddBackupFile{Path: filepath.ToSlash(rel), Size: fi.Size(), Modified: fi.ModTime()})
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

func (d *DialDeck) backupRoutes(mux *http.ServeMux) {
	opt := d.cors(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("OPTIONS /dialdeck/backups", opt)
	mux.HandleFunc("OPTIONS /dialdeck/backups/file", opt)
	mux.HandleFunc("GET /dialdeck/backups", d.cors(d.apiBackups))
	mux.HandleFunc("GET /dialdeck/backups/file", d.cors(d.apiBackupFile))
}

// deviceOK: a DialDeck device's own sign-in (not the screenshot worker's).
func (d *DialDeck) deviceOK(w http.ResponseWriter, r *http.Request) bool {
	if who, ok := d.davAuth(r); ok && who != "worker" && d.Enabled() {
		return true
	}
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Sign in to the hub in DialDeck's Sync settings first"})
	return false
}

func (d *DialDeck) apiBackups(w http.ResponseWriter, r *http.Request) {
	if !d.deviceOK(w, r) {
		return
	}
	root := importRoot()
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		writeJSON(w, 200, map[string]any{"files": []ddBackupFile{}, "folder": importHost(mounts(hostMountsFn())),
			"blocked": `Map "Old app data" (/import) to /mnt/user/appdata in the hub's container settings, so the hub can read the backups there.`})
		return
	}
	writeJSON(w, 200, map[string]any{"files": findDialDeckBackups(root), "folder": importHost(mounts(hostMountsFn()))})
}

func (d *DialDeck) apiBackupFile(w http.ResponseWriter, r *http.Request) {
	if !d.deviceOK(w, r) {
		return
	}
	root := importRoot()
	rel := filepath.FromSlash(r.URL.Query().Get("path"))
	full := filepath.Join(root, rel)
	if rel == "" || filepath.IsAbs(rel) || !strings.HasPrefix(full, filepath.Clean(root)+string(filepath.Separator)) || !isDialDeckBackupName(full) {
		writeJSON(w, 400, map[string]any{"error": "not a DialDeck backup in the appdata share"})
		return
	}
	// The file itself, not a link out of the share.
	if real, err := filepath.EvalSymlinks(full); err != nil || !strings.HasPrefix(real, mustEval(root)+string(filepath.Separator)) {
		writeJSON(w, 404, map[string]any{"error": "file not found"})
		return
	}
	fi, err := os.Stat(full)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > ddBackupMax {
		writeJSON(w, 404, map[string]any{"error": "file not found"})
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, full)
}

func mustEval(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}
