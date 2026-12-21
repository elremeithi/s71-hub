package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"syncking/internal/folder"
	"syncking/internal/secret"
)

// Linking a device gives it every folder of the identity automatically.
//
// identity/
//   folders/<fid>/<dev>.json  folder keys each device publishes (identity.go)
//   private/<fid>.json        a device made the folder private: other devices drop it
//   removed/<dev>.json        a device was removed from the identity: everyone bans it
//
// Enforcement is by the user's own (honest) devices, like bans. For a hard
// revocation, re-share the content under a new key.

type identityMark struct {
	By          string `json:"by"`
	Time        int64  `json:"time"`
	DeleteFiles bool   `json:"deleteFiles,omitempty"` // private: other devices also delete their copy
}

const (
	AutoAddAll      = "all"      // sync every folder fully
	AutoAddOnDemand = "ondemand" // placeholders, download files when opened
	AutoAddOff      = "off"
)

// AutoAddMode is the effective setting: phones default to on-demand so a
// large folder doesn't fill their storage.
func (n *Node) AutoAddMode() string {
	n.cfg.Lock()
	m := n.cfg.AutoAdd
	n.cfg.Unlock()
	switch m {
	case AutoAddAll, AutoAddOnDemand, AutoAddOff:
		return m
	}
	if isAndroid() {
		return AutoAddOnDemand
	}
	return AutoAddAll
}

func (n *Node) identityAutoLoop(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n.syncIdentity()
		}
	}
}

func readMarks(dir string) map[string]identityMark {
	out := map[string]identityMark{}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		var m identityMark
		if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil && json.Unmarshal(b, &m) == nil {
			out[strings.TrimSuffix(e.Name(), ".json")] = m
		}
	}
	return out
}

// syncIdentity applies what the user's other devices decided.
func (n *Node) syncIdentity() {
	n.identityMu.Lock()
	defer n.identityMu.Unlock()
	idFid, path, pending := n.identityFolder()
	if idFid == "" || pending || n.getFolder(idFid) == nil {
		return
	}

	removed := readMarks(filepath.Join(path, "removed"))
	if _, me := removed[n.DeviceID]; me {
		// Removed from my devices: delete every folder the others have too.
		for _, fv := range n.Folders() {
			if fv.Config.Identity || !othersHave(path, fv.ID, n.DeviceID) {
				continue
			}
			_ = n.RemoveFolder(fv.ID, n.safeToDelete(fv.Path, fv.ID))
		}
		n.Event("identity-removed", "", "", "", "this device was removed from your devices; their folders were deleted here")
		_ = n.LeaveIdentity()
		return
	}
	n.adoptNetwork(path)
	evict := readEvictions(path)
	private := readMarks(filepath.Join(path, "private"))
	devices := n.identityDeviceIDs(path)

	// Who must be refused in each local folder because of My devices decisions.
	for _, fv := range n.Folders() {
		want := map[string]bool{}
		for dev, m := range removed {
			// The identity folder itself stays open to a removed device for a
			// short while so it learns it was removed and deletes its copies.
			if !fv.Config.Identity || time.Since(time.Unix(m.Time, 0)) > removedGrace {
				want[dev] = true
			}
		}
		if !fv.Config.Identity {
			for dev := range evict[fv.ID] {
				want[dev] = true
			}
			if fv.Config.Private {
				for _, dev := range devices {
					want[dev] = true
				}
			}
		}
		delete(want, n.DeviceID)
		for dev := range want {
			if !slices.Contains(fv.Config.Evicted, dev) {
				n.identityBan(fv.ID, dev, true)
			}
		}
		for _, dev := range fv.Config.Evicted {
			if !want[dev] {
				n.identityBan(fv.ID, dev, false)
			}
		}
	}

	// Folders another of my devices removed from this one: delete them.
	for fid, devs := range evict {
		if _, me := devs[n.DeviceID]; !me {
			continue
		}
		n.markEvictedHere(fid, true)
		if fv, ok := n.Folder(fid); ok {
			del := n.safeToDelete(fv.Path, fid)
			if err := n.RemoveFolder(fid, del); err == nil {
				n.Event("folder-unshared", fid, "", devs[n.DeviceID].By, fv.Name+" was removed from this device by another of your devices")
			}
		}
	}
	n.cfg.Lock()
	here := slices.Clone(n.cfg.EvictedHere)
	n.cfg.Unlock()
	for _, fid := range here {
		if _, still := evict[fid][n.DeviceID]; !still {
			n.markEvictedHere(fid, false) // undone: it may be added again
		}
	}

	for fid, m := range private {
		fv, ok := n.Folder(fid)
		if !ok || fv.Config.Private || m.By == n.DeviceID {
			continue // not here, or this device is the one that made it private
		}
		del := m.DeleteFiles && n.safeToDelete(fv.Path, fid)
		if err := n.RemoveFolder(fid, del); err == nil {
			if del {
				n.Event("folder-unshared", fid, "", m.By, fv.Name+" was made private on another device; its copy here was deleted")
			} else {
				n.Event("folder-unshared", fid, "", m.By, fv.Name+" was made private on another device; files kept at "+fv.Path)
			}
		}
	}

	mode := n.AutoAddMode()
	if mode == AutoAddOff {
		return
	}
	n.cfg.Lock()
	skip := slices.Clone(n.cfg.IdentitySkip)
	base := n.cfg.DefaultFolderPath
	n.cfg.Unlock()
	for _, f := range n.Identity().Folders {
		if f.Local || slices.Contains(skip, f.Fid) || secret.ParseLevel(f.Level) < secret.ReadOnly {
			continue // encrypted-only copies can't be opened, so they aren't added as folders
		}
		if _, gone := private[f.Fid]; gone {
			continue
		}
		if _, out := evict[f.Fid][n.DeviceID]; out {
			continue
		}
		p := freeFolderPath(base, f.Name, f.Fid)
		if _, err := n.ConnectIdentityFolder(f.Fid, AddOptions{Path: p, Selective: mode == AutoAddOnDemand}); err == nil {
			n.Event("folder-auto-added", f.Fid, "", "", f.Name+" from your devices → "+p)
		}
	}
}

// freeFolderPath picks <base>/<name>, or "<name> (2)"… if that holds something else.
func freeFolderPath(base, name, fid string) string {
	name = strings.TrimSpace(strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(name))
	if name == "" || name == "." || name == ".." {
		name = "Folder-" + fid[:min(6, len(fid))]
	}
	for i := 1; ; i++ {
		p := filepath.Join(base, name)
		if i > 1 {
			p = filepath.Join(base, name+" ("+strconv.Itoa(i)+")")
		}
		if b, err := os.ReadFile(filepath.Join(p, folder.MetaDir, "ID")); err == nil {
			if strings.TrimSpace(string(b)) == fid {
				return p // an earlier copy of this same folder
			}
			continue
		}
		if ents, err := os.ReadDir(p); err != nil || len(ents) == 0 {
			return p
		}
	}
}

// SetFolderPrivate hides a folder from (or shares it again with) the user's
// other devices. Making it private also deletes their copies (see safeToDelete).
func (n *Node) SetFolderPrivate(fid string, private bool) error {
	n.cfg.Lock()
	fc := n.cfg.Folder(fid)
	if fc == nil {
		n.cfg.Unlock()
		return errors.New("no such folder")
	}
	fc.Private = private
	n.cfg.Unlock()
	if err := n.cfg.Save(); err != nil {
		return err
	}
	if _, path, pending := n.identityFolder(); path != "" && !pending {
		mark := filepath.Join(path, "private", fid+".json")
		if private {
			writeIfChanged(mark, identityMark{By: n.DeviceID, Time: time.Now().Unix(), DeleteFiles: true})
			// stop advertising it: remove every device's entry for this folder
			_ = os.RemoveAll(filepath.Join(path, "folders", fid))
		} else {
			_ = os.Remove(mark)
		}
	}
	n.publishIdentity()
	return nil
}

// RemoveIdentityDevice unlinks another device from the identity. All of the
// user's devices then refuse it in every folder.
func (n *Node) RemoveIdentityDevice(dev string) error {
	_, path, pending := n.identityFolder()
	if path == "" || pending {
		return errors.New("this device has no identity")
	}
	if dev == n.DeviceID {
		return n.LeaveIdentity()
	}
	if strings.ContainsAny(dev, "/\\.") || dev == "" {
		return errors.New("bad device ID")
	}
	writeIfChanged(filepath.Join(path, "removed", dev+".json"), identityMark{By: n.DeviceID, Time: time.Now().Unix()})
	_ = os.Remove(filepath.Join(path, "devices", dev+".json"))
	fdirs, _ := os.ReadDir(filepath.Join(path, "folders"))
	for _, fd := range fdirs {
		_ = os.Remove(filepath.Join(path, "folders", fd.Name(), dev+".json"))
	}
	if f := n.getFolder(n.identityFid()); f != nil {
		f.RequestScan()
	}
	n.syncIdentity() // ban it right away, before reporting success
	return nil
}

func (n *Node) identityFid() string { fid, _, _ := n.identityFolder(); return fid }

// ForgetFolder removes a folder on this device and, if it came from the
// identity, keeps it from being added again automatically.
func (n *Node) ForgetFolder(fid string, deleteFiles bool) error {
	if err := n.RemoveFolder(fid, deleteFiles); err != nil {
		return err
	}
	if n.identityFid() != "" {
		n.cfg.Lock()
		if !slices.Contains(n.cfg.IdentitySkip, fid) {
			n.cfg.IdentitySkip = append(n.cfg.IdentitySkip, fid)
		}
		n.cfg.Unlock()
		return n.cfg.Save()
	}
	return nil
}

// unskip lets a folder that was removed here be auto-added again (the user
// connected it by hand).
func (n *Node) unskip(fid string) {
	n.cfg.Lock()
	n.cfg.IdentitySkip = slices.DeleteFunc(n.cfg.IdentitySkip, func(s string) bool { return s == fid })
	n.cfg.Unlock()
}

// ConnectIdentityFolderByHand is ConnectIdentityFolder for a user's click:
// it also lifts an earlier "don't add again".
func (n *Node) ConnectIdentityFolderByHand(fid string, o AddOptions) (string, error) {
	if _, path, _ := n.identityFolder(); path != "" {
		if _, out := readEvictions(path)[fid][n.DeviceID]; out {
			return "", errors.New("this folder was removed from this device on another of your devices; undo it there")
		}
	}
	n.unskip(fid)
	_ = n.cfg.Save()
	return n.ConnectIdentityFolder(fid, o)
}

// safeToDelete guards deletions requested by another device: only a folder
// root that carries this folder's own marker, never a top-level location.
func (n *Node) safeToDelete(path, fid string) bool {
	p := filepath.Clean(path)
	b, err := os.ReadFile(filepath.Join(p, folder.MetaDir, "ID"))
	if err != nil || strings.TrimSpace(string(b)) != fid {
		return false
	}
	n.cfg.Lock()
	base := filepath.Clean(n.cfg.DefaultFolderPath)
	n.cfg.Unlock()
	home, _ := os.UserHomeDir()
	for _, top := range []string{base, filepath.Clean(n.Home), filepath.Clean(home)} {
		if top != "" && top != "." && p == top {
			return false
		}
	}
	// refuse a filesystem root and its direct children (/, /data, /mnt, C:\)
	parent := filepath.Dir(p)
	return parent != p && filepath.Dir(parent) != parent
}

// removedGrace is how long a removed device can still sync the identity
// folder, to learn it was removed and delete its copies, before it is refused.
const removedGrace = 10 * time.Minute

// readEvictions reads evict/<fid>/<dev>.json: folder fid removed from device dev.
func readEvictions(path string) map[string]map[string]identityMark {
	out := map[string]map[string]identityMark{}
	dirs, _ := os.ReadDir(filepath.Join(path, "evict"))
	for _, d := range dirs {
		if m := readMarks(filepath.Join(path, "evict", d.Name())); len(m) > 0 {
			out[d.Name()] = m
		}
	}
	return out
}

func othersHave(path, fid, self string) bool {
	ents, _ := os.ReadDir(filepath.Join(path, "folders", fid))
	for _, e := range ents {
		if strings.TrimSuffix(e.Name(), ".json") != self {
			return true
		}
	}
	return false
}

func (n *Node) identityDeviceIDs(path string) []string {
	var out []string
	ents, _ := os.ReadDir(filepath.Join(path, "devices"))
	for _, e := range ents {
		out = append(out, strings.TrimSuffix(e.Name(), ".json"))
	}
	return out
}

// identityBan refuses (or lets back) a device in a folder because of a My
// devices decision. Bans the user set by hand are never lifted here.
func (n *Node) identityBan(fid, dev string, on bool) {
	n.cfg.Lock()
	fc := n.cfg.Folder(fid)
	if fc == nil {
		n.cfg.Unlock()
		return
	}
	manual := slices.Contains(fc.Banned, dev) && !slices.Contains(fc.Evicted, dev)
	fc.Evicted = toggle(fc.Evicted, dev, on && !manual)
	down := slices.Contains(fc.Downgraded, dev)
	n.cfg.Unlock()
	if manual {
		return
	}
	_ = n.SetPeerAccess(fid, dev, on, down)
}

func (n *Node) markEvictedHere(fid string, on bool) {
	n.cfg.Lock()
	had := slices.Contains(n.cfg.EvictedHere, fid)
	if on != had {
		n.cfg.EvictedHere = toggle(n.cfg.EvictedHere, fid, on)
		n.cfg.IdentitySkip = toggle(n.cfg.IdentitySkip, fid, on)
	}
	n.cfg.Unlock()
	if on != had {
		_ = n.cfg.Save()
	}
}

// RemoveFolderFromDevice deletes a folder from another of my devices and
// refuses that device in it; undo lets it have the folder again.
func (n *Node) RemoveFolderFromDevice(fid, dev string, undo bool) error {
	_, path, pending := n.identityFolder()
	if path == "" || pending {
		return errors.New("this device has no identity")
	}
	if strings.ContainsAny(dev, "/\\.") || strings.ContainsAny(fid, "/\\.") || dev == "" || fid == "" {
		return errors.New("bad ID")
	}
	if dev == n.DeviceID {
		return errors.New("use Remove in the folder's settings for this device")
	}
	mark := filepath.Join(path, "evict", fid, dev+".json")
	if undo {
		_ = os.Remove(mark)
	} else {
		writeIfChanged(mark, identityMark{By: n.DeviceID, Time: time.Now().Unix(), DeleteFiles: true})
		_ = os.Remove(filepath.Join(path, "folders", fid, dev+".json"))
	}
	if f := n.getFolder(n.identityFid()); f != nil {
		f.RequestScan()
	}
	n.syncIdentity()
	return nil
}
