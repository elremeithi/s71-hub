package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"syncking/internal/config"
	"syncking/internal/folder"
	"syncking/internal/ignore"
	"syncking/internal/secret"
)

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

func (n *Node) startFolder(fc config.FolderConfig, isNew bool) error {
	key, err := secret.Parse(fc.Key)
	if err != nil {
		return err
	}
	f, err := folder.New(fc, key, n.DeviceID, n.short, n.db, n, n)
	if err != nil {
		return err
	}
	if isNew {
		if err := f.Init(); err != nil {
			return err
		}
	}
	f.SetSuspended(n.cfg.Suspended)
	n.mu.Lock()
	n.folders[f.ID] = f
	conns := make([]*Conn, 0, len(n.conns))
	for _, c := range n.conns {
		conns = append(conns, c)
	}
	n.mu.Unlock()
	go f.Run(n.ctx)
	for _, c := range conns {
		c.refresh(f.ID)
	}
	go n.announceFolder(f.ID)
	return nil
}

// refresh re-runs the folder handshake for one folder on this connection.
func (c *Conn) refresh(fid string) {
	c.mu.Lock()
	delete(c.answered, fid)
	c.mu.Unlock()
	c.sendFolders()
	c.answerHints()
}

type AddOptions struct {
	Path         string `json:"path"`
	Name         string `json:"name"`
	Key          string `json:"key"` // empty = create new folder
	Selective    bool   `json:"selective"`
	SendOnly     bool   `json:"sendOnly"`
	KeepDeletes  bool   `json:"keepDeletes"`
	CameraBackup bool   `json:"cameraBackup"`
	Identity     bool   `json:"-"`
}

// AddFolder creates a new shared folder or joins an existing one with a key.
func (n *Node) AddFolder(o AddOptions) (string, error) {
	var key *secret.Key
	var err error
	if strings.TrimSpace(o.Key) == "" {
		key = secret.Generate()
	} else if key, err = secret.Parse(o.Key); err != nil {
		return "", err
	}
	if o.Selective && key.CanRead() {
	}
	fid := key.FolderID()
	if n.getFolder(fid) != nil {
		return fid, errors.New("this folder is already synced on this device")
	}
	if o.Path == "" {
		name := o.Name
		if name == "" {
			name = "Folder-" + fid[:6]
		}
		o.Path = filepath.Join(n.cfg.DefaultFolderPath, name)
	}
	abs, err := filepath.Abs(o.Path)
	if err != nil {
		return "", err
	}
	if err := n.checkPathFree(abs); err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", err
	}
	if o.Name == "" {
		o.Name = filepath.Base(abs)
	}
	fc := config.NewFolderConfig(fid, o.Name, abs, key.String(), n.cfg.ArchiveDays)
	fc.Selective, fc.SendOnly, fc.KeepDeletes, fc.Identity, fc.CameraBackup = o.Selective, o.SendOnly, o.KeepDeletes, o.Identity, o.CameraBackup
	n.cfg.Lock()
	replaced := false
	for i := range n.cfg.Folders {
		if n.cfg.Folders[i].ID == fid { // pending join becoming real
			n.cfg.Folders[i] = fc
			replaced = true
		}
	}
	if !replaced {
		n.cfg.Folders = append(n.cfg.Folders, fc)
	}
	n.cfg.Unlock()
	if err := n.cfg.Save(); err != nil {
		return "", err
	}
	if err := n.startFolder(fc, true); err != nil {
		return "", err
	}
	n.Event("folder-added", fid, "", n.DeviceID, o.Name)
	n.publishIdentity()
	return fid, nil
}

func (n *Node) checkPathFree(abs string) error {
	n.cfg.Lock()
	defer n.cfg.Unlock()
	for _, fc := range n.cfg.Folders {
		if fc.Pending != nil {
			continue
		}
		a, b := filepath.Clean(fc.Path)+string(filepath.Separator), abs+string(filepath.Separator)
		if strings.HasPrefix(a, b) || strings.HasPrefix(b, a) {
			return fmt.Errorf("path overlaps synced folder %q", fc.Name)
		}
	}
	return nil
}

func (n *Node) RemoveFolder(fid string, deleteFiles bool) error {
	n.mu.Lock()
	f := n.folders[fid]
	delete(n.folders, fid)
	n.mu.Unlock()
	var path string
	n.cfg.Lock()
	out := n.cfg.Folders[:0]
	for _, fc := range n.cfg.Folders {
		if fc.ID == fid {
			path = fc.Path
			continue
		}
		out = append(out, fc)
	}
	n.cfg.Folders = out
	n.cfg.Unlock()
	if err := n.cfg.Save(); err != nil {
		return err
	}
	if f != nil {
		f.Stop()
	}
	for _, b := range []string{"rec/", "loc/", "sel/"} {
		_ = n.db.DropBucket(b + fid)
	}
	for _, c := range n.connsFor(fid) {
		c.mu.Lock()
		delete(c.shared, fid)
		c.mu.Unlock()
	}
	if path != "" {
		if deleteFiles {
			_ = os.RemoveAll(path)
		} else {
			_ = os.RemoveAll(filepath.Join(path, folder.MetaDir))
		}
	}
	n.Event("folder-removed", fid, "", n.DeviceID, "")
	n.publishIdentity()
	return nil
}

// FolderPatch is a partial folder settings update.
type FolderPatch struct {
	Name        *string   `json:"name"`
	Paused      *bool     `json:"paused"`
	Selective   *bool     `json:"selective"`
	SendOnly    *bool     `json:"sendOnly"`
	KeepDeletes *bool     `json:"keepDeletes"`
	Archive     *bool     `json:"archive"`
	ArchiveDays *int      `json:"archiveDays"`
	RescanSecs  *int      `json:"rescanSecs"`
	UseLAN      *bool     `json:"useLan"`
	UseTracker  *bool     `json:"useTracker"`
	UseRelay    *bool     `json:"useRelay"`
	Hosts       *[]string `json:"hosts"`
	IgnoreList  *string   `json:"ignoreList"`
	Private     *bool     `json:"private"` // hide from my other linked devices
}

func (n *Node) UpdateFolder(fid string, p FolderPatch) error {
	if p.Selective != nil && *p.Selective {
	}
	n.cfg.Lock()
	fc := n.cfg.Folder(fid)
	if fc == nil {
		n.cfg.Unlock()
		return errors.New("no such folder")
	}
	set := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	if p.Name != nil && strings.TrimSpace(*p.Name) != "" {
		fc.Name = strings.TrimSpace(*p.Name)
	}
	set(&fc.Paused, p.Paused)
	set(&fc.Selective, p.Selective)
	set(&fc.SendOnly, p.SendOnly)
	set(&fc.KeepDeletes, p.KeepDeletes)
	set(&fc.Archive, p.Archive)
	set(&fc.UseLAN, p.UseLAN)
	set(&fc.UseTracker, p.UseTracker)
	set(&fc.UseRelay, p.UseRelay)
	if p.ArchiveDays != nil && *p.ArchiveDays > 0 {
		fc.ArchiveDays = *p.ArchiveDays
	}
	if p.RescanSecs != nil && *p.RescanSecs >= 30 {
		fc.RescanSecs = *p.RescanSecs
	}
	if p.Hosts != nil {
		fc.Hosts = trimAll(*p.Hosts)
	}
	c := *fc
	n.cfg.Unlock()
	if err := n.cfg.Save(); err != nil {
		return err
	}
	if f := n.getFolder(fid); f != nil {
		f.SetCfg(c)
		if p.IgnoreList != nil && f.Key().CanRead() {
			_ = os.WriteFile(filepath.Join(c.Path, folder.MetaDir, "IgnoreList"), []byte(*p.IgnoreList), 0o644)
			f.RequestScan()
		}
		if p.Selective != nil && !*p.Selective {
			_ = f.SetSelected("", true) // turning selective off downloads everything
		}
	}
	if p.Paused != nil {
		for _, cn := range n.allConns() {
			cn.refresh(fid)
		}
	}
	if p.Private != nil && *p.Private != c.Private {
		return n.SetFolderPrivate(fid, *p.Private)
	}
	n.publishIdentity()
	return nil
}

func (n *Node) IgnoreList(fid string) string {
	n.cfg.Lock()
	fc := n.cfg.Folder(fid)
	n.cfg.Unlock()
	if fc == nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(fc.Path, folder.MetaDir, "IgnoreList"))
	if err != nil {
		return ignore.DefaultList
	}
	return string(b)
}

func (n *Node) allConns() []*Conn {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]*Conn, 0, len(n.conns))
	for _, c := range n.conns {
		out = append(out, c)
	}
	return out
}

type FolderView struct {
	folder.Status
	Config   config.FolderConfig `json:"config"`
	Keys     map[string]string   `json:"keys"`
	PeerInfo []FolderPeer        `json:"peerInfo"`
}

type FolderPeer struct {
	Device     string `json:"device"`
	Name       string `json:"name"`
	Level      string `json:"level"`
	Online     bool   `json:"online"`
	LastSeen   int64  `json:"lastSeen"`
	Via        string `json:"via,omitempty"`
	Need       int64  `json:"need"`
	Have       int64  `json:"have"`
	Banned     bool   `json:"banned"`
	Downgraded bool   `json:"downgraded"`
}

func (n *Node) Folders() []FolderView {
	n.cfg.Lock()
	fcs := append([]config.FolderConfig(nil), n.cfg.Folders...)
	n.cfg.Unlock()
	var out []FolderView
	for _, fc := range fcs {
		out = append(out, n.folderView(fc))
	}
	return out
}

func (n *Node) Folder(fid string) (FolderView, bool) {
	n.cfg.Lock()
	fc := n.cfg.Folder(fid)
	var c config.FolderConfig
	if fc != nil {
		c = *fc
	}
	n.cfg.Unlock()
	if fc == nil {
		return FolderView{}, false
	}
	return n.folderView(c), true
}

func (n *Node) folderView(fc config.FolderConfig) FolderView {
	v := FolderView{Config: fc, Keys: map[string]string{}}
	v.Config.Key = ""
	f := n.getFolder(fc.ID)
	if f == nil {
		v.Status = folder.Status{ID: fc.ID, Name: fc.Name, Path: fc.Path, State: "waiting", Pending: fc.Pending, Paused: fc.Paused}
		if fc.Pending != nil && fc.Pending.Status != "" {
			v.State = fc.Pending.Status
		}
		return v
	}
	v.Status = f.Status()
	k := f.Key()
	for _, l := range []secret.Level{secret.ReadWrite, secret.ReadOnly, secret.Encrypted} {
		if s := k.At(l); s != "" {
			v.Keys[l.String()] = s
		}
	}
	online := map[string]*Conn{}
	for _, c := range n.connsFor(fc.ID) {
		online[c.Dev] = c
	}
	n.mu.Lock()
	for dev, kp := range n.known {
		lvl, ok := kp.Folders[fc.ID]
		if !ok {
			continue
		}
		fp := FolderPeer{Device: dev, Name: kp.Name, Level: lvl, LastSeen: kp.LastSeen,
			Banned: config.Contains(fc.Banned, dev), Downgraded: config.Contains(fc.Downgraded, dev)}
		if c := online[dev]; c != nil {
			fp.Online, fp.Via = true, c.Via
			c.mu.Lock()
			if p, ok := c.progress[fc.ID]; ok {
				fp.Need, fp.Have = p.Need, p.Have
				fp.Level = p.Level
			}
			c.mu.Unlock()
		}
		v.PeerInfo = append(v.PeerInfo, fp)
	}
	n.mu.Unlock()
	sort.Slice(v.PeerInfo, func(i, j int) bool { return v.PeerInfo[i].Name < v.PeerInfo[j].Name })
	return v
}

// SetPeerAccess implements folder permission management: banning a
// device or refusing its changes. Enforced by every honest peer that has
// this setting; for a hard revocation, rotate the key (re-share the folder).
func (n *Node) SetPeerAccess(fid, dev string, banned, downgraded bool) error {
	n.cfg.Lock()
	fc := n.cfg.Folder(fid)
	if fc == nil {
		n.cfg.Unlock()
		return errors.New("no such folder")
	}
	fc.Banned = toggle(fc.Banned, dev, banned)
	fc.Downgraded = toggle(fc.Downgraded, dev, downgraded)
	c := *fc
	n.cfg.Unlock()
	if err := n.cfg.Save(); err != nil {
		return err
	}
	if f := n.getFolder(fid); f != nil {
		f.SetCfg(c)
	}
	if banned {
		n.mu.Lock()
		cn := n.conns[dev]
		n.mu.Unlock()
		if cn != nil {
			cn.mu.Lock()
			delete(cn.shared, fid)
			cn.mu.Unlock()
			if f := n.getFolder(fid); f != nil {
				f.PeerGone(dev)
			}
		}
	}
	return nil
}

func toggle(list []string, s string, on bool) []string {
	out := []string{}
	for _, x := range list {
		if x != s {
			out = append(out, x)
		}
	}
	if on {
		out = append(out, s)
	}
	return out
}

// Suspend pauses all syncing (used by mobile run conditions and "Pause all").
func (n *Node) Suspend(b bool) {
	n.cfg.Lock()
	n.cfg.Suspended = b
	n.cfg.Unlock()
	_ = n.cfg.Save()
	n.mu.Lock()
	for _, f := range n.folders {
		f.SetSuspended(b)
	}
	n.mu.Unlock()
}
