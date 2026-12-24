package node

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"syncking/internal/config"
	"syncking/internal/proto"
	"syncking/internal/relay"
	"syncking/internal/secret"
)

type Invite struct {
	Token    string          `json:"token"`
	Fid      string          `json:"fid"`
	Level    string          `json:"level"`
	Created  int64           `json:"created"`
	Expires  int64           `json:"expires,omitempty"`
	UsesLeft int             `json:"usesLeft"` // -1 = unlimited
	Approval bool            `json:"approval"`
	Approved map[string]bool `json:"approved,omitempty"`
	Denied   map[string]bool `json:"denied,omitempty"`
	Link     string          `json:"link"`
}

type Approval struct {
	ID         string `json:"id"`
	Token      string `json:"token"`
	Fid        string `json:"fid"`
	FolderName string `json:"folderName"`
	Device     string `json:"device"`
	DeviceName string `json:"deviceName"`
	Level      string `json:"level"`
	Time       int64  `json:"time"`
}

type LinkOptions struct {
	Level       string `json:"level"`       // rw | ro | enc
	ExpireHours int    `json:"expireHours"` // 0 = never
	MaxUses     int    `json:"maxUses"`     // 0 = unlimited
	Approval    bool   `json:"approval"`
	KeyOnly     bool   `json:"keyOnly"` // link embeds the key itself (no approval possible)
	Server      bool   `json:"server"`  // the device may use this one's private servers: for the user's own devices
}

const LinkScheme = "syncking://link"

// CreateLink makes a shareable link for a folder.
func (n *Node) CreateLink(fid string, o LinkOptions) (*Invite, error) {
	f := n.getFolder(fid)
	if f == nil {
		return nil, errors.New("no such folder")
	}
	lvl := secret.ParseLevel(o.Level)
	if lvl == secret.None {
		lvl = secret.ReadWrite
	}
	key := f.Key()
	if key.At(lvl) == "" {
		return nil, fmt.Errorf("this device cannot grant %s access", lvl)
	}
	name := f.Cfg().Name
	q := url.Values{}
	q.Set("f", name)
	if s := n.privateAddresses(); len(s) > 0 && (o.Server || f.Cfg().Identity) {
		q.Set("s", strings.Join(s, ","))
	}
	if o.KeyOnly {
		q.Set("k", key.At(lvl))
		return &Invite{Fid: fid, Level: lvl.String(), Created: time.Now().Unix(), Link: LinkScheme + "#" + q.Encode()}, nil
	}
	inv := &Invite{Token: fmt.Sprintf("%x", secret.RandomBytes(16)), Fid: fid, Level: lvl.String(), Created: time.Now().Unix(),
		UsesLeft: -1, Approval: o.Approval, Approved: map[string]bool{}, Denied: map[string]bool{}}
	if o.ExpireHours > 0 {
		inv.Expires = time.Now().Add(time.Duration(o.ExpireHours) * time.Hour).Unix()
	}
	if o.MaxUses > 0 {
		inv.UsesLeft = o.MaxUses
	}
	q.Set("i", fid)
	q.Set("t", inv.Token)
	q.Set("d", n.DeviceID)
	q.Set("h", strings.Join(n.localAddrs(), ","))
	if f.Cfg().Identity {
		q.Set("x", "identity")
	}
	inv.Link = LinkScheme + "#" + q.Encode()
	if err := n.db.Put("invites", inv.Token, inv); err != nil {
		return nil, err
	}
	return inv, nil
}

func (n *Node) Invites(fid string) []Invite {
	var out []Invite
	_ = n.db.ForEach("invites", func(k string, js []byte) error {
		var inv Invite
		if jsonUnmarshal(js, &inv) == nil && (fid == "" || inv.Fid == fid) {
			out = append(out, inv)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out
}

func (n *Node) RevokeInvite(token string) error { return n.db.Delete("invites", token) }

type ParsedLink struct {
	Name     string
	Key      string
	Fid      string
	Token    string
	Issuer   string
	Hosts    []string
	Identity bool
	Servers  []string // private servers the device gets with it
}

func ParseLink(link string) (*ParsedLink, error) {
	link = strings.TrimSpace(link)
	if !strings.Contains(link, "://") && (strings.HasPrefix(strings.ToUpper(link), "W") || strings.HasPrefix(strings.ToUpper(link), "R") || strings.HasPrefix(strings.ToUpper(link), "E")) {
		if k, err := secret.Parse(link); err == nil {
			return &ParsedLink{Key: link, Fid: k.FolderID()}, nil
		}
	}
	i := strings.IndexAny(link, "#?")
	if i < 0 {
		return nil, errors.New("not a Syncking link or key")
	}
	q, err := url.ParseQuery(link[i+1:])
	if err != nil {
		return nil, err
	}
	p := &ParsedLink{Name: q.Get("f"), Key: q.Get("k"), Fid: q.Get("i"), Token: q.Get("t"), Issuer: q.Get("d"),
		Identity: q.Get("x") == "identity"}
	if h := q.Get("h"); h != "" {
		p.Hosts = strings.Split(h, ",")
	}
	for _, s := range strings.Split(q.Get("s"), ",") {
		if a, ok := relay.ParseAddress(s); ok && len(p.Servers) < 4 {
			p.Servers = append(p.Servers, a.String())
		}
	}
	if p.Key != "" {
		k, err := secret.Parse(p.Key)
		if err != nil {
			return nil, err
		}
		p.Fid = k.FolderID()
		return p, nil
	}
	if p.Fid == "" || p.Token == "" {
		return nil, errors.New("incomplete link")
	}
	return p, nil
}

// AcceptLink joins a folder from a link (or raw key).
func (n *Node) AcceptLink(link string, o AddOptions) (string, error) {
	p, err := ParseLink(link)
	if err != nil {
		return "", err
	}
	if o.Name == "" {
		o.Name = p.Name
	}
	if p.Key != "" {
		o.Key = p.Key
		fid, err := n.AddFolder(o)
		if err == nil {
			n.addServers(p.Servers)
		}
		return fid, err
	}
	if n.getFolder(p.Fid) != nil {
		return p.Fid, errors.New("this folder is already synced on this device")
	}
	if o.Path == "" {
		name := o.Name
		if name == "" {
			name = "Folder-" + p.Fid[:6]
		}
		o.Path = filepath.Join(n.cfg.DefaultFolderPath, name)
	}
	if p.Identity {
		o.Path = filepath.Join(n.Home, "identity")
		o.Name = "Identity"
		o.Identity = true
	}
	abs, err := filepath.Abs(o.Path)
	if err != nil {
		return "", err
	}
	if err := n.checkPathFree(abs); err != nil {
		return "", err
	}
	if o.Name == "" {
		o.Name = filepath.Base(abs)
	}
	fc := config.NewFolderConfig(p.Fid, o.Name, abs, "", n.cfg.ArchiveDays)
	fc.Selective, fc.SendOnly, fc.KeepDeletes, fc.Identity = o.Selective, o.SendOnly, o.KeepDeletes, o.Identity
	fc.Pending = &config.PendingJoin{Token: p.Token, Issuer: p.Issuer, Hosts: p.Hosts, Status: "waiting"}
	n.cfg.Lock()
	n.cfg.Folders = append(n.cfg.Folders, fc)
	n.cfg.Unlock()
	if err := n.cfg.Save(); err != nil {
		return "", err
	}
	n.addServers(p.Servers)
	for _, h := range p.Hosts {
		n.addCandidate(p.Issuer, h, "link")
	}
	for _, c := range n.allConns() {
		c.refresh(p.Fid)
	}
	go n.announceFolder(p.Fid)
	n.Event("join-requested", p.Fid, "", n.DeviceID, o.Name)
	return p.Fid, nil
}

// handleInvite runs on a device that may hold the invite token.
func (n *Node) handleInvite(c *Conn, m *proto.Msg) {
	var inv Invite
	found, _ := n.db.Get("invites", m.Token, &inv)
	if !found || inv.Fid != m.Fid || n.getFolder(m.Fid) == nil {
		return // another member may hold this invite
	}
	reply := func(status, key string) {
		f := n.getFolder(m.Fid)
		name := ""
		if f != nil {
			name = f.Cfg().Name
		}
		_ = c.send(&proto.Msg{T: "invite_res", Fid: m.Fid, Status: status, Key: key, Folder: name})
	}
	if inv.Expires != 0 && time.Now().Unix() > inv.Expires || inv.UsesLeft == 0 {
		reply("expired", "")
		return
	}
	if inv.Denied[c.Dev] {
		reply("denied", "")
		return
	}
	if inv.Approval && !inv.Approved[c.Dev] {
		ap := Approval{ID: inv.Token[:8] + "-" + ShortID(c.Dev), Token: inv.Token, Fid: inv.Fid, Device: c.Dev,
			DeviceName: m.Name, Level: inv.Level, Time: time.Now().Unix()}
		if f := n.getFolder(inv.Fid); f != nil {
			ap.FolderName = f.Cfg().Name
		}
		var existing Approval
		if ok, _ := n.db.Get("approvals", ap.ID, &existing); !ok {
			_ = n.db.Put("approvals", ap.ID, &ap)
			n.Event("approval-needed", inv.Fid, "", c.Dev, fmt.Sprintf("%s wants %s access", m.Name, inv.Level))
		}
		reply("pending", "")
		return
	}
	n.grant(c, &inv)
}

func (n *Node) grant(c *Conn, inv *Invite) {
	f := n.getFolder(inv.Fid)
	if f == nil {
		return
	}
	key := f.Key().At(secret.ParseLevel(inv.Level))
	if key == "" {
		return
	}
	if inv.UsesLeft > 0 {
		inv.UsesLeft--
	}
	_ = n.db.Put("invites", inv.Token, inv)
	_ = c.send(&proto.Msg{T: "invite_res", Fid: inv.Fid, Status: "granted", Key: key, Folder: f.Cfg().Name})
	n.Event("access-granted", inv.Fid, "", c.Dev, inv.Level)
}

func (n *Node) Approvals() []Approval {
	out := []Approval{}
	_ = n.db.ForEach("approvals", func(k string, js []byte) error {
		var a Approval
		if jsonUnmarshal(js, &a) == nil {
			out = append(out, a)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return out
}

func (n *Node) Decide(id string, allow bool) error {
	var ap Approval
	if ok, _ := n.db.Get("approvals", id, &ap); !ok {
		return errors.New("no such request")
	}
	_ = n.db.Delete("approvals", id)
	var inv Invite
	if ok, _ := n.db.Get("invites", ap.Token, &inv); !ok {
		return errors.New("invite no longer exists")
	}
	if inv.Approved == nil {
		inv.Approved, inv.Denied = map[string]bool{}, map[string]bool{}
	}
	if allow {
		inv.Approved[ap.Device] = true
	} else {
		inv.Denied[ap.Device] = true
	}
	_ = n.db.Put("invites", inv.Token, &inv)
	n.mu.Lock()
	c := n.conns[ap.Device]
	n.mu.Unlock()
	if c != nil {
		if allow {
			n.grant(c, &inv)
		} else {
			_ = c.send(&proto.Msg{T: "invite_res", Fid: inv.Fid, Status: "denied"})
		}
	}
	return nil
}

// handleInviteResult runs on the joining device.
func (n *Node) handleInviteResult(c *Conn, m *proto.Msg) {
	n.cfg.Lock()
	fc := n.cfg.Folder(m.Fid)
	if fc == nil || fc.Pending == nil {
		n.cfg.Unlock()
		return
	}
	pc := *fc
	if m.Status != "granted" {
		fc.Pending.Status = map[string]string{"pending": "pending-approval", "denied": "denied", "expired": "expired"}[m.Status]
		n.cfg.Unlock()
		_ = n.cfg.Save()
		n.Event("join-"+m.Status, m.Fid, "", c.Dev, "")
		return
	}
	n.cfg.Unlock()
	k, err := secret.Parse(m.Key)
	if err != nil || k.FolderID() != m.Fid {
		return
	}
	_ = os.MkdirAll(pc.Path, 0o755)
	_, err = n.AddFolder(AddOptions{Path: pc.Path, Name: pc.Name, Key: m.Key, Selective: pc.Selective && k.CanRead(),
		SendOnly: pc.SendOnly, KeepDeletes: pc.KeepDeletes, Identity: pc.Identity})
	if err != nil {
		n.Event("join-failed", m.Fid, "", c.Dev, err.Error())
		return
	}
	n.Event("joined", m.Fid, "", c.Dev, k.Level.String())
}
