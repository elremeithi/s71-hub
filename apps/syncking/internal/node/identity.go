package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"syncking/internal/secret"
)

// An identity is a hidden, internal RW folder synced between all devices of
// one person. Each device publishes its own record and its folder list into
// it, which powers "My devices" and the "All folders" view: any folder on
// any linked device can be connected here with one click.

type identityFile struct {
	Name    string `json:"name"`
	Created int64  `json:"created"`
}

type IdentityDevice struct {
	Device   string `json:"device"`
	Name     string `json:"name"`
	OS       string `json:"os"`
	Version  string `json:"version"`
	LastSeen int64  `json:"lastSeen"`
	Online   bool   `json:"online"`
	This     bool   `json:"this"`
}

type identityFolderEntry struct {
	Fid   string `json:"fid"`
	Name  string `json:"name"`
	Key   string `json:"key"`
	Level string `json:"level"`
	Bytes int64  `json:"bytes"`
	Files int    `json:"files"`
}

type IdentityRef struct {
	Device string `json:"device"`
	Name   string `json:"name"`
}

type IdentityFolder struct {
	Fid         string        `json:"fid"`
	Name        string        `json:"name"`
	Level       string        `json:"level"`
	Devices     []string      `json:"devices"`
	On          []IdentityRef `json:"on"`          // devices that have it
	RemovedFrom []IdentityRef `json:"removedFrom"` // devices it was removed from (undo possible)
	RemovedHere bool          `json:"removedHere"` // another device removed it from this one
	Local       bool          `json:"local"`
	Bytes       int64         `json:"bytes"`
	Files       int           `json:"files"`
}

type IdentityInfo struct {
	Exists  bool             `json:"exists"`
	Pending bool             `json:"pending"`
	Name    string           `json:"name"`
	Fid     string           `json:"fid,omitempty"`
	Devices []IdentityDevice `json:"devices"`
	Folders []IdentityFolder `json:"folders"`
}

func (n *Node) identityFolder() (fid, path string, pending bool) {
	n.cfg.Lock()
	defer n.cfg.Unlock()
	for _, fc := range n.cfg.Folders {
		if fc.Identity {
			return fc.ID, fc.Path, fc.Pending != nil
		}
	}
	return "", "", false
}

func (n *Node) CreateIdentity(name string) error {
	if fid, _, _ := n.identityFolder(); fid != "" {
		return errors.New("an identity already exists on this device")
	}
	if strings.TrimSpace(name) == "" {
		name = n.cfg.DeviceName
	}
	path := filepath.Join(n.Home, "identity")
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	js, _ := json.Marshal(identityFile{Name: name, Created: time.Now().Unix()})
	if err := os.WriteFile(filepath.Join(path, "identity.json"), js, 0o600); err != nil {
		return err
	}
	_, err := n.AddFolder(AddOptions{Path: path, Name: "Identity", Key: secret.Generate().String(), Identity: true})
	if err != nil {
		return err
	}
	n.publishIdentity()
	return nil
}

// LinkDeviceLink creates a one-time, approval-required link that adds another
// device to this identity.
func (n *Node) LinkDeviceLink() (*Invite, error) {
	fid, _, pending := n.identityFolder()
	if fid == "" || pending {
		return nil, errors.New("create an identity first")
	}
	return n.CreateLink(fid, LinkOptions{Level: "rw", ExpireHours: 24, MaxUses: 1, Approval: true})
}

func (n *Node) JoinIdentity(link string) error {
	p, err := ParseLink(link)
	if err != nil {
		return err
	}
	if !p.Identity {
		return errors.New("this is not a device-linking link")
	}
	if fid, _, _ := n.identityFolder(); fid != "" {
		if fid == p.Fid {
			return errors.New("this device is already linked to that identity")
		}
		// A device that only has its own, unlinked identity can switch to
		// the other one; leaving a shared identity must be deliberate.
		if len(n.Identity().Devices) > 1 {
			return errors.New("this device is linked to other devices: leave its identity first")
		}
		if err := n.LeaveIdentity(); err != nil {
			return err
		}
	}
	_, err = n.AcceptLink(link, AddOptions{})
	return err
}

// LeaveIdentity unlinks this device: it stops syncing the identity and
// forgets it. Other devices keep the identity; regular folders are untouched.
func (n *Node) LeaveIdentity() error {
	fid, path, _ := n.identityFolder()
	if fid == "" {
		return errors.New("this device has no identity")
	}
	if err := n.RemoveFolder(fid, false); err != nil {
		return err
	}
	if path != "" && filepath.Dir(filepath.Clean(path)) == filepath.Clean(n.Home) {
		_ = os.RemoveAll(path)
	}
	return nil
}

func (n *Node) identityLoop(ctx context.Context) {
	t := time.NewTicker(30 * time.Minute)
	defer t.Stop()
	for {
		n.publishIdentity()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func writeIfChanged(p string, v any) {
	js, _ := json.MarshalIndent(v, "", " ")
	if old, err := os.ReadFile(p); err == nil && string(old) == string(js) {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	_ = os.WriteFile(p, js, 0o600)
}

// publishIdentity writes this device's entry and folder list into the identity folder.
func (n *Node) publishIdentity() {
	fid, path, pending := n.identityFolder()
	if fid == "" || pending || n.getFolder(fid) == nil {
		return
	}
	devFile := filepath.Join(path, "devices", n.DeviceID+".json")
	var prev IdentityDevice
	if b, err := os.ReadFile(devFile); err == nil {
		_ = json.Unmarshal(b, &prev)
	}
	d := IdentityDevice{Device: n.DeviceID, Name: n.cfg.DeviceName, OS: osName(), Version: Version, LastSeen: prev.LastSeen}
	if time.Now().Unix()-prev.LastSeen > 25*60 {
		d.LastSeen = time.Now().Unix()
	}
	writeIfChanged(devFile, d)

	mine := map[string]bool{}
	for _, fv := range n.Folders() {
		if fv.Config.Identity || fv.Config.Pending != nil || fv.Config.Private {
			continue
		}
		f := n.getFolder(fv.ID)
		if f == nil {
			continue
		}
		mine[fv.ID] = true
		k := f.Key()
		writeIfChanged(filepath.Join(path, "folders", fv.ID, n.DeviceID+".json"), identityFolderEntry{
			Fid: fv.ID, Name: fv.Name, Key: k.String(), Level: k.Level.String(), Bytes: fv.Bytes, Files: fv.Files})
	}
	dirs, _ := os.ReadDir(filepath.Join(path, "folders"))
	for _, e := range dirs {
		if !mine[e.Name()] {
			_ = os.Remove(filepath.Join(path, "folders", e.Name(), n.DeviceID+".json"))
		}
	}
	if f := n.getFolder(fid); f != nil {
		f.RequestScan()
	}
}

func (n *Node) Identity() IdentityInfo {
	fid, path, pending := n.identityFolder()
	info := IdentityInfo{Exists: fid != "", Pending: pending, Fid: fid, Devices: []IdentityDevice{}, Folders: []IdentityFolder{}}
	if fid == "" || pending {
		return info
	}
	var idf identityFile
	if b, err := os.ReadFile(filepath.Join(path, "identity.json")); err == nil {
		_ = json.Unmarshal(b, &idf)
	}
	info.Name = idf.Name
	names := map[string]string{}
	removed := readMarks(filepath.Join(path, "removed"))
	private := readMarks(filepath.Join(path, "private"))
	ents, _ := os.ReadDir(filepath.Join(path, "devices"))
	for _, e := range ents {
		var d IdentityDevice
		if _, gone := removed[strings.TrimSuffix(e.Name(), ".json")]; gone {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(path, "devices", e.Name())); err == nil && json.Unmarshal(b, &d) == nil {
			d.This = d.Device == n.DeviceID
			n.mu.Lock()
			d.Online = d.This || n.conns[d.Device] != nil
			n.mu.Unlock()
			names[d.Device] = d.Name
			info.Devices = append(info.Devices, d)
		}
	}
	sort.Slice(info.Devices, func(i, j int) bool {
		return info.Devices[i].This || (!info.Devices[j].This && info.Devices[i].Name < info.Devices[j].Name)
	})
	evict := readEvictions(path)
	nameOf := func(dev string) string {
		if nm := names[dev]; nm != "" {
			return nm
		}
		return ShortID(dev)
	}
	fdirs, _ := os.ReadDir(filepath.Join(path, "folders"))
	for _, fd := range fdirs {
		if _, hidden := private[fd.Name()]; hidden {
			continue
		}
		agg := IdentityFolder{On: []IdentityRef{}, RemovedFrom: []IdentityRef{}}
		agg.Fid = fd.Name()
		for dev := range evict[agg.Fid] {
			if dev == n.DeviceID {
				agg.RemovedHere = true
			} else if _, gone := removed[dev]; !gone {
				agg.RemovedFrom = append(agg.RemovedFrom, IdentityRef{dev, nameOf(dev)})
			}
		}
		agg.Local = n.getFolder(agg.Fid) != nil
		devs, _ := os.ReadDir(filepath.Join(path, "folders", fd.Name()))
		best := secret.None
		for _, de := range devs {
			var e identityFolderEntry
			b, err := os.ReadFile(filepath.Join(path, "folders", fd.Name(), de.Name()))
			if err != nil || json.Unmarshal(b, &e) != nil {
				continue
			}
			dev := strings.TrimSuffix(de.Name(), ".json")
			if _, gone := removed[dev]; gone {
				continue
			}
			name := names[dev]
			if name == "" {
				name = ShortID(dev)
			}
			agg.Devices = append(agg.Devices, name)
			agg.On = append(agg.On, IdentityRef{dev, name})
			if l := secret.ParseLevel(e.Level); l > best {
				best = l
				agg.Name, agg.Level = e.Name, e.Level
			}
			if e.Bytes > agg.Bytes {
				agg.Bytes, agg.Files = e.Bytes, e.Files
			}
		}
		if len(agg.Devices) > 0 {
			info.Folders = append(info.Folders, agg)
		}
	}
	sort.Slice(info.Folders, func(i, j int) bool { return info.Folders[i].Name < info.Folders[j].Name })
	return info
}

// ConnectIdentityFolder syncs a folder that exists on another linked device.
func (n *Node) ConnectIdentityFolder(fid string, o AddOptions) (string, error) {
	_, path, _ := n.identityFolder()
	if path == "" {
		return "", errors.New("no identity")
	}
	devs, _ := os.ReadDir(filepath.Join(path, "folders", fid))
	var bestKey string
	best := secret.None
	var name string
	for _, de := range devs {
		var e identityFolderEntry
		b, err := os.ReadFile(filepath.Join(path, "folders", fid, de.Name()))
		if err != nil || json.Unmarshal(b, &e) != nil {
			continue
		}
		if l := secret.ParseLevel(e.Level); l > best {
			best, bestKey, name = l, e.Key, e.Name
		}
	}
	if bestKey == "" {
		return "", errors.New("folder not found in identity")
	}
	if o.Name == "" {
		o.Name = name
	}
	o.Key = bestKey
	return n.AddFolder(o)
}

func (n *Node) RenameDevice(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("name required")
	}
	n.cfg.Lock()
	n.cfg.DeviceName = name
	n.cfg.Unlock()
	n.publishIdentity()
	return n.cfg.Save()
}
