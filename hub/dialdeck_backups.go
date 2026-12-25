package main

// DialDeck's restore can pick a backup file that is already on the server instead of one
// uploaded from the browser: from the hub's backups folder (/backups, where you can copy files
// by hand) or the appdata share (the hub's read-only "Old app data" folder, /import =
// /mnt/user/appdata). A signed-in DialDeck device lists them and fetches one; the browser then
// restores it as it does an uploaded file.

import (
	"net/http"
	"os"
	"strings"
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

type ddBackupFile = foundFile

// findDialDeckBackups: the hub's backups folder first, then the appdata share a few folders
// deep (appdata/<app>/<folder>/<file>).
func (d *DialDeck) findDialDeckBackups() (files []ddBackupFile, appdataMounted bool) {
	files = []ddBackupFile{}
	for _, f := range findFiles(d.h.cfg.BackupDir, 2, ddBackupMax, isDialDeckBackupName) {
		f.Where = "backups"
		files = append(files, f)
	}
	if fi, err := os.Stat(importRoot()); err == nil && fi.IsDir() {
		appdataMounted = true
		for _, f := range findFiles(importRoot(), 3, ddBackupMax, isDialDeckBackupName) {
			f.Where = "appdata"
			files = append(files, f)
		}
	}
	return files, appdataMounted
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
		if d.h.main != nil { // the old backups on the server are the owner's
			jsonErr(w, http.StatusForbidden, errOwnerOnly)
			return false
		}
		return true
	}
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Sign in to the hub in DialDeck's Sync settings first"})
	return false
}

func (d *DialDeck) apiBackups(w http.ResponseWriter, r *http.Request) {
	if !d.deviceOK(w, r) {
		return
	}
	files, mounted := d.findDialDeckBackups()
	out := map[string]any{"files": files, "folder": importHost(mounts(hostMountsFn())), "backupsFolder": backupHostPath(d.h.cfg.BackupDir)}
	if !mounted {
		out["blocked"] = `Map "Old app data" (/import) to /mnt/user/appdata in the hub's container settings, so the hub can also read the backups in the appdata share.`
	}
	writeJSON(w, 200, out)
}

func (d *DialDeck) apiBackupFile(w http.ResponseWriter, r *http.Request) {
	if !d.deviceOK(w, r) {
		return
	}
	root := importRoot()
	if r.URL.Query().Get("where") == "backups" {
		root = d.h.cfg.BackupDir
	}
	serveFileFrom(w, r, root, r.URL.Query().Get("path"), ddBackupMax, isDialDeckBackupName)
}
