package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestDialDeckBackupsFromAppdata(t *testing.T) {
	share := t.TempDir()
	t.Setenv("HUB_IMPORT_DIR", share)
	put := func(rel, body string) {
		p := filepath.Join(share, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	put("dialdeck/dialdeck-backup-2026-12-01.json", `{"format":"dialdeck-backup"}`)
	put("backups/backup.group_speed_dial", `{}`)
	put("plex/Library/Application Support/deep/dialdeck-backup.json", `{}`) // too deep: not searched
	put("sonarr/config.xml", `<x/>`)
	outside := filepath.Join(t.TempDir(), "dialdeck-backup-secret.json")
	os.WriteFile(outside, []byte(`{}`), 0o644)
	os.Symlink(outside, filepath.Join(share, "dialdeck", "link-dialdeck.json"))

	h := testHub(t)
	os.WriteFile(filepath.Join(h.cfg.BackupDir, "dialdeck-backup-by-hand.json"), []byte(`{"by":"hand"}`), 0o644)
	tok, err := h.dialdeck.newDevice("Firefox")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.dialdeck.routes(mux)
	get := func(path, pass string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if pass != "" {
			r.SetBasicAuth("admin", pass)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := get("/dialdeck/backups", ""); w.Code != 401 {
		t.Fatalf("without sign-in: %d", w.Code)
	}
	if w := get("/dialdeck/backups", "wrong"); w.Code != 401 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	w := get("/dialdeck/backups", tok)
	var out struct{ Files []ddBackupFile }
	json.Unmarshal(w.Body.Bytes(), &out)
	got := map[string]bool{}
	for _, f := range out.Files {
		got[f.Where+":"+f.Path] = true
	}
	if w.Code != 200 || !got["appdata:dialdeck/dialdeck-backup-2026-12-01.json"] || !got["appdata:backups/backup.group_speed_dial"] || !got["backups:dialdeck-backup-by-hand.json"] || len(got) != 3 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("the extension needs CORS")
	}
	if w := get("/dialdeck/backups/file?path="+url.QueryEscape("dialdeck/dialdeck-backup-2026-12-01.json"), tok); w.Code != 200 || w.Body.String() != `{"format":"dialdeck-backup"}` {
		t.Fatalf("file: %d %s", w.Code, w.Body.String())
	}
	if w := get("/dialdeck/backups/file?where=backups&path=dialdeck-backup-by-hand.json", tok); w.Code != 200 || w.Body.String() != `{"by":"hand"}` {
		t.Fatalf("backups folder file: %d %s", w.Code, w.Body.String())
	}
	for _, bad := range []string{"../" + filepath.Base(filepath.Dir(outside)) + "/dialdeck-backup-secret.json", "sonarr/config.xml", "dialdeck/link-dialdeck.json", "/etc/passwd"} {
		if w := get("/dialdeck/backups/file?path="+url.QueryEscape(bad), tok); w.Code == 200 {
			t.Fatalf("%s was served", bad)
		}
	}
}

func TestOtherFilesInBackupsFolder(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "nzb360-backup.txt"), []byte("nzb"), 0o644)
	os.MkdirAll(filepath.Join(dir, "phone"), 0o755)
	os.WriteFile(filepath.Join(dir, "phone", "settings.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(dir, ".x.zip.part"), []byte("p"), 0o644)
	if f := otherBackupFiles(dir); len(f) != 2 {
		t.Fatalf("others: %+v", f)
	}
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		serveFileFrom(w, httptest.NewRequest("GET", "/", nil), dir, p, otherBackupMax, isOtherBackup)
		return w
	}
	if w := get("phone/settings.json"); w.Code != 200 || w.Body.String() != "{}" {
		t.Fatalf("file: %d %s", w.Code, w.Body.String())
	}
	for _, bad := range []string{"../x", "/etc/passwd", ".x.zip.part", ""} {
		if get(bad).Code == 200 {
			t.Fatalf("%q was served", bad)
		}
	}
}
