package core

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

func PopupSize(preferred, width, height int32) (int32, int32) {
	unit := max(1, min(preferred/9, width/9, height/16))
	return 9 * unit, 16 * unit
}

type FolderPair struct{ Local, Remote string }
type folderRunner struct {
	mu     sync.Mutex
	serial sync.Mutex
	wake   chan struct{}
	cancel context.CancelFunc
	status string
}

func (a *App) folderState() map[string]any {
	a.Cfg.mu.Lock()
	pairs, linked := slices.Clone(a.Cfg.Pairs), a.Cfg.FolderSecret != ""
	a.Cfg.mu.Unlock()
	f := &a.folders
	f.mu.Lock()
	defer f.mu.Unlock()
	return map[string]any{"linked": linked, "pairs": pairs, "status": f.status}
}

func overlap(a, b, sep string) bool {
	a = strings.ToLower(a) + sep
	b = strings.ToLower(b) + sep
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

func (a *App) changeFolders(action, local, remote string, index int) error {
	f := &a.folders
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.wake == nil || !a.SignedIn() {
		return errors.New("sign in with folder sync first")
	}
	if action != "sync" {
		a.Cfg.mu.Lock()
		pairs := slices.Clone(a.Cfg.Pairs)
		a.Cfg.mu.Unlock()
		switch action {
		case "add":
			local = filepath.Clean(strings.TrimSpace(local))
			remote = strings.Trim(strings.TrimSpace(remote), "/")
			if !filepath.IsAbs(local) || filepath.Dir(local) == local || strings.HasPrefix(local, `\\`) || !safeRelative(remote) {
				return errors.New("choose a local subfolder and a named RaidPilot folder")
			}
			actual, err := filepath.EvalSymlinks(local)
			if err != nil {
				return err
			}
			local = actual
			if fi, err := os.Stat(local); err != nil || !fi.IsDir() || filepath.Dir(local) == local || overlap(local, filepath.Dir(a.Cfg.path), string(os.PathSeparator)) {
				return errors.New("choose an existing folder outside RaidPilot settings")
			}
			for _, p := range pairs {
				if overlap(local, p.Local, string(os.PathSeparator)) || overlap(remote, p.Remote, "/") {
					return errors.New("choose folders that do not overlap another pair")
				}
			}
			pairs = append(pairs, FolderPair{local, remote})
		case "remove":
			if index < 0 || index >= len(pairs) {
				return errors.New("unknown folder pair")
			}
			pairs = slices.Delete(pairs, index, index+1)
		default:
			return errors.New("unknown folder action")
		}
		if f.cancel != nil {
			f.cancel()
		}
		if err := a.Cfg.Update(func(c *Config) { c.Pairs = pairs }); err != nil {
			return err
		}
	}
	f.status = "Queued"
	select {
	case f.wake <- struct{}{}:
	default:
	}
	return nil
}

func (a *App) startFolders(ctx context.Context) {
	f := &a.folders
	f.mu.Lock()
	defer f.mu.Unlock()
	a.Cfg.mu.Lock()
	encoded, server, user := a.Cfg.FolderSecret, a.Cfg.Server, a.Cfg.User
	a.Cfg.mu.Unlock()
	f.wake = nil
	f.status = ""
	if encoded == "" {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return
	}
	key, err := Unprotect(raw)
	if err != nil || !strings.HasPrefix(string(key), "rpf.") {
		f.status = "Sign in again to reconnect folders"
		return
	}
	wake := make(chan struct{}, 1)
	f.wake = wake
	client := folderClient{server + "/app/shelf", string(key), &http.Client{Timeout: 10 * time.Minute, CheckRedirect: noFolderRedirect}}
	go func() {
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			case <-wake:
			}
			f.serial.Lock()
			f.mu.Lock()
			if ctx.Err() != nil {
				f.mu.Unlock()
				f.serial.Unlock()
				return
			}
			run, cancel := context.WithCancel(ctx)
			f.cancel = cancel
			a.Cfg.mu.Lock()
			pairs := slices.Clone(a.Cfg.Pairs)
			a.Cfg.mu.Unlock()
			f.status = "Syncing…"
			f.mu.Unlock()
			var problems []string
			for _, p := range pairs {
				if run.Err() != nil {
					break
				}
				id := sha256.Sum256([]byte(server + "\x00" + user + "\x00" + p.Local + "\x00" + p.Remote))
				db := filepath.Join(filepath.Dir(a.Cfg.path), fmt.Sprintf("sync-%x.json", id[:16]))
				if err := client.sync(run, p, db); err != nil {
					problems = append(problems, p.Remote+": "+err.Error())
				}
			}
			f.mu.Lock()
			if run.Err() == nil {
				f.status = "Last sync " + time.Now().Format("15:04")
				if len(problems) > 0 {
					f.status = strings.Join(problems, " · ")
				}
				if len(pairs) == 0 {
					f.status = ""
				}
			}
			cancel()
			f.mu.Unlock()
			f.serial.Unlock()
			timer.Reset(5 * time.Minute)
		}
	}()
}

func safeRelative(s string) bool {
	if !filepath.IsLocal(s) || path.Clean(s) != s || strings.ContainsAny(s, "\\:") || strings.ContainsRune(s, 0) {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
	}
	return true
}

type syncStamp struct {
	LocalTime, RemoteTime, Size int64
	Sum                         string
}

func writeIndex(db string, idx map[string]syncStamp) error {
	b, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	if err = os.WriteFile(db+".tmp", b, 0600); err != nil {
		return err
	}
	return os.Rename(db+".tmp", db)
}
