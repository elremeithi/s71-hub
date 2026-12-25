package main

// Server controls: reboot, shut down, the array and file sharing.
//
// The array goes through the Unraid API. Unraid's API can't reboot, shut down or turn SMB and
// NFS off, so those go through a small helper script the owner installs once with the User
// Scripts plugin (web/host-helper.sh). The hub leaves a request file in its own appdata folder
// (hub/host), and the helper, which runs every minute and watches for about a minute each time,
// carries it out within seconds. It also keeps SMB or NFS off while a "locked" file is there.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type helperStatus struct {
	At      int64 `json:"at"` // unix seconds
	Version int   `json:"version"`
	SMB     bool  `json:"smb"`
	NFS     bool  `json:"nfs"`
}

func (h *Hub) hostDir() string { return filepath.Join(h.cfg.ConfigDir, "hub", "host") }

// helper reads the helper's last report; ok is false when it hasn't been heard from lately.
func (h *Hub) helper() (helperStatus, bool) {
	var st helperStatus
	b, err := os.ReadFile(filepath.Join(h.hostDir(), "helper.json"))
	if err != nil || json.Unmarshal(b, &st) != nil {
		return st, false
	}
	return st, time.Since(time.Unix(st.At, 0)) < 2*time.Minute
}

var hostActions = map[string]bool{"reboot": true, "shutdown": true, "smb-off": true, "smb-on": true, "nfs-off": true, "nfs-on": true}

// hostRequest leaves a request for the helper. The off actions also leave a "locked" file, so the
// helper keeps that sharing off (Unraid would start it again with the array) until it's turned on.
func (h *Hub) hostRequest(action string) error {
	if !hostActions[action] {
		return errors.New("unknown action")
	}
	d := h.hostDir()
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	kind, onOff, _ := strings.Cut(action, "-")
	if kind == "smb" || kind == "nfs" {
		lock := filepath.Join(d, kind+".locked")
		if onOff == "off" {
			if err := os.WriteFile(lock, []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644); err != nil {
				return err
			}
		} else if err := os.Remove(lock); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	// one line, in the exact shape the helper reads; named by time, so the helper takes them in order
	line := fmt.Sprintf(`{"action":"%s","at":%d}`+"\n", action, time.Now().Unix())
	if err := writeFileAtomic(filepath.Join(d, fmt.Sprintf("req-%d-%s.json", time.Now().UnixNano(), randHex(3))), []byte(line), 0o644); err != nil {
		return err
	}
	L.Warnf("server", "asked the helper to %s", action)
	return nil
}

// helperScript is the helper with the hub's folder, as the server sees it, filled in.
func (h *Hub) helperScript() (string, error) {
	b, err := webFS.ReadFile("web/host-helper.sh")
	if err != nil {
		return "", err
	}
	unlock, err := webFS.ReadFile("web/s71-unlock.php")
	if err != nil {
		return "", err
	}
	smb, err := webFS.ReadFile("web/host-smb.sh")
	if err != nil {
		return "", err
	}
	b = bytes.Replace(b, []byte("__S71_UNLOCK__\n"), unlock, 1)
	b = bytes.Replace(b, []byte("__S71_SMB__\n"), smb, 1)
	dir := h.hostDirOnServer()
	if dir == "" {
		return "", errors.New("the hub can't tell where /config is on the server")
	}
	return string(bytes.ReplaceAll(b, []byte("__DIR__"), []byte(dir))), nil
}

func (h *Hub) hostDirOnServer() string {
	ms := mounts(hostMountsFn())
	if host := ms.toHost(h.hostDir()); host != "" {
		return host
	}
	if v := env("HUB_CONFIG_HOST", ""); v != "" {
		return filepath.Join(v, "hub", "host")
	}
	return "/mnt/user/appdata/s71-hub/hub/host"
}

// checkCode is the extra check before a risky action: the authenticator code, or the password
// when two-step sign-in is off. Throttled like the sign-in.
func (h *Hub) checkCode(r *http.Request, code string) error {
	err := h.auth.throttled(r, func() bool {
		if h.auth.totpKey != nil {
			return strings.TrimSpace(code) != "" && h.auth.totpOK(code)
		}
		return code != "" && code == h.cfg.Password
	})
	if err != nil && !strings.HasPrefix(err.Error(), "too many") {
		if h.auth.totpKey != nil {
			return errors.New("wrong code")
		}
		return errors.New("wrong password")
	}
	return err
}

// codeKind says what checkCode asks for: "totp" or "password".
func (h *Hub) codeKind() string {
	if h.auth.totpKey != nil {
		return "totp"
	}
	return "password"
}

func (h *Hub) arrayState(ctx context.Context) string {
	var res struct{ Array struct{ State string } }
	if err := h.unraidGQL(ctx, `query { array { state } }`, nil, &res); err != nil {
		return ""
	}
	return strings.ToLower(res.Array.State)
}

func (h *Hub) serverRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/server", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		st, ok := h.helper()
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		_, smbLocked := os.Stat(filepath.Join(h.hostDir(), "smb.locked"))
		_, nfsLocked := os.Stat(filepath.Join(h.hostDir(), "nfs.locked"))
		out := map[string]any{"helper": ok, "helperVersion": st.Version, "smb": st.SMB, "nfs": st.NFS, "smbLocked": smbLocked == nil, "nfsLocked": nfsLocked == nil,
			"unraid": h.guard.url != "" && h.guard.key != "", "codeKind": h.codeKind(),
			"dir": h.hostDirOnServer()}
		if h.panic != nil {
			out["plugin"] = h.panic.plugin.view()
		}
		if st.At > 0 {
			out["seen"] = st.At * 1000
		}
		if out["unraid"] == true {
			out["array"] = h.arrayState(ctx)
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /api/server/helper.sh", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		sc, err := h.helperScript()
		if err != nil {
			jsonErr(w, 500, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(sc))
	}))
	mux.HandleFunc("POST /api/server/action", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Action, Code string }
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("bad request"))
			return
		}
		// turning sharing off only protects, so it needs no code; everything else does
		if in.Action != "smb-off" && in.Action != "nfs-off" {
			if err := h.checkCode(r, in.Code); err != nil {
				L.Warnf("server", "%s refused: %v (%s)", in.Action, err, clientIP(r))
				jsonErr(w, 403, err)
				return
			}
		}
		L.Warnf("server", "%s by %s", in.Action, who(s))
		switch in.Action {
		case "array-stop", "array-start":
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
				defer cancel()
				var res map[string]any
				err := h.unraidGQL(ctx, `mutation($s: ArrayStateInputState!) { array { setState(input: {desiredState: $s}) { state } } }`,
					map[string]any{"s": strings.ToUpper(strings.TrimPrefix(in.Action, "array-"))}, &res)
				if err != nil {
					L.Errorf("server", "%s: %v", in.Action, err)
				}
			}()
		default:
			if !hostActions[in.Action] {
				jsonErr(w, 400, errors.New("unknown action"))
				return
			}
			if _, ok := h.helper(); !ok && (in.Action == "reboot" || in.Action == "shutdown") {
				jsonErr(w, 409, errors.New("the RaidPilot helper isn't running on the server yet: set it up below first"))
				return
			}
			if err := h.hostRequest(in.Action); err != nil {
				jsonErr(w, 500, err)
				return
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}

// toHost turns a path in this container into the server's path, through the deepest mount.
func (ms mounts) toHost(p string) string {
	best, rest := "", ""
	for c := range ms {
		if r, ok := under(c, p); ok && len(c) > len(best) {
			best, rest = c, r
		}
	}
	if best == "" {
		return ""
	}
	return normHost(filepath.Join(ms[best], rest))
}
