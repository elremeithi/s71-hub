package main

// Tools, Android: the apps of your phones, kept in a folder of Shelf's share and put on another
// phone in one go. The RaidPilot app does the work on the phone, with Shizuku: it says which apps
// are there, sends the files RaidPilot doesn't have yet, and on another phone installs what's
// ticked. Only the apps themselves: what's in them stays on the phone.
//
//	<Shelf>/Phone apps/Mihon (app.mihon)/0.21.3 (42)/base.apk, split_config.arm64_v8a.apk, …
//
// What's here ends up installed on a phone, so:
//   - an app's sign-in may add apps, list them and fetch them; it can't take away or replace any,
//     and everything else (deleting, the folder, passing one to the app cleaner) takes the browser;
//   - each file's checksum is taken when it arrives and kept in RaidPilot's own settings, not next
//     to the file. One that was changed in the folder afterwards isn't handed out any more, and the
//     phone compares the checksum again, and who signed it, before it installs anything;
//   - each app says which phone it came from and who signed it. Android itself refuses an update
//     that somebody else signed.
//
// Kept in /config/phoneapps/apps.json, with the pictures of the apps next to it.

import (
	"archive/zip"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image/png"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"raidpilot/transfer"
)

const (
	paFolder   = "Phone apps"
	paPiece    = 8 << 20
	paMostApps = 1500
	paMostPart = 4 << 30
	paMostApp  = 12 << 30
	paKeepFree = 1 << 30
	paStale    = 7 * 24 * time.Hour // an upload that stopped halfway
)

var (
	rePaPkg    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z0-9_]+)+$`)
	rePaPart   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,140}\.apk$`)
	rePaHex    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	rePaPhone  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	rePaID     = regexp.MustCompile(`^[0-9a-f]{20}$`)
	errPaOff   = errors.New("Tools is switched off in RaidPilot (Settings, Services)")
	errPaApp   = errors.New("this works on RaidPilot's web page only, not from an app")
	errPaGone  = errors.New("this app isn't in the backup any more")
	errPaTouch = errors.New("the file in the backup folder was changed since the phone sent it, so it isn't handed out. Back the app up again")
)

type paPart struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
	CRC    uint32 `json:"crc,omitempty"`
	At     int64  `json:"at,omitempty"` // when the file was changed last, as SHA256 was taken
}

// paApp is one version of an app.
type paApp struct {
	ID      string    `json:"id"`
	Pkg     string    `json:"pkg"`
	Label   string    `json:"label"`
	Version string    `json:"version"`
	Code    int64     `json:"code"`
	MinSDK  int       `json:"minSdk,omitempty"`
	Signer  string    `json:"signer"` // SHA-256 of the certificate it's signed with
	Parts   []paPart  `json:"parts"`
	Dir     string    `json:"dir,omitempty"` // in the folder
	Added   time.Time `json:"added,omitzero"`
	From    string    `json:"from,omitempty"` // the phone that sent it
}

func (a *paApp) size() (n int64) {
	for _, p := range a.Parts {
		n += p.Size
	}
	return n
}

// paPhone is a phone, and what was on it the last time.
type paPhone struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Android string    `json:"android,omitempty"`
	SDK     int       `json:"sdk,omitempty"`
	ABIs    []string  `json:"abis,omitempty"`
	Seen    time.Time `json:"seen"`
	Apps    []string  `json:"apps"`
}

type paData struct {
	Folder string     `json:"folder,omitempty"`
	Keep   int        `json:"keep,omitempty"` // versions of each app; -1 keeps all
	Phones []*paPhone `json:"phones"`
	Apps   []*paApp   `json:"apps"`
}

type paUpload struct {
	app  *paApp
	busy sync.Mutex
	at   time.Time
}

type PhoneApps struct {
	h   *Hub
	dir string

	mu  sync.Mutex
	d   paData
	ups map[string]*paUpload
}

func newPhoneApps(h *Hub) *PhoneApps {
	p := &PhoneApps{h: h, dir: filepath.Join(h.cfg.ConfigDir, "phoneapps"), ups: map[string]*paUpload{}}
	p.reload()
	return p
}

func (p *PhoneApps) Enabled() bool { return p != nil && p.h.pctools.Enabled() }

func (p *PhoneApps) reload() {
	var d paData
	b, err := os.ReadFile(filepath.Join(p.dir, "apps.json"))
	if err == nil {
		if err := json.Unmarshal(b, &d); err != nil {
			L.Errorf("phoneapps", "apps.json: %v", err)
		}
	}
	d.Apps = slices.DeleteFunc(d.Apps, func(a *paApp) bool { return a == nil || !rePaID.MatchString(a.ID) || a.check() != nil || a.Dir == "" })
	d.Phones = slices.DeleteFunc(d.Phones, func(x *paPhone) bool { return x == nil || x.ID == "" })
	p.mu.Lock()
	p.d = d
	p.mu.Unlock()
}

// save writes the list. p.mu is held.
func (p *PhoneApps) save() error {
	if err := os.MkdirAll(p.dir, 0o755); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(p.dir, "apps.json"), mustJSON(p.d), 0o600)
}

// check makes sure that what a phone says about an app is something an app can be.
func (a *paApp) check() error {
	a.Label, a.Version = apkLine(a.Label, 80), apkLine(a.Version, 60)
	if a.Label == "" {
		a.Label = a.Pkg
	}
	switch {
	case len(a.Pkg) > 200 || !rePaPkg.MatchString(a.Pkg):
		return errors.New("that isn't the name of an app")
	case a.Code < 0 || a.MinSDK < 0 || a.MinSDK > 1000:
		return errors.New(a.Pkg + ": that isn't a version")
	case !rePaHex.MatchString(a.Signer):
		return errors.New(a.Pkg + ": it doesn't say who signed it")
	case len(a.Parts) == 0 || len(a.Parts) > 300:
		return errors.New(a.Pkg + ": it has no files, or too many")
	}
	slices.SortFunc(a.Parts, func(x, y paPart) int { // the app itself first
		if (x.Name == "base.apk") != (y.Name == "base.apk") {
			if x.Name == "base.apk" {
				return -1
			}
			return 1
		}
		return cmp.Compare(x.Name, y.Name)
	})
	names, sum := map[string]bool{}, int64(0)
	for _, x := range a.Parts {
		if !rePaPart.MatchString(x.Name) || names[strings.ToLower(x.Name)] || x.Size < 1 || x.Size > paMostPart {
			return errors.New(a.Pkg + ": a file of it can't be right")
		}
		names[strings.ToLower(x.Name)] = true
		sum += x.Size
	}
	if sum > paMostApp {
		return errors.New(a.Pkg + ": it's too big")
	}
	return nil
}

// id is the same for the same files of the same version, from whatever phone.
func (a *paApp) id() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%d\n%s\n", a.Pkg, a.Code, a.Signer)
	for _, x := range a.Parts {
		fmt.Fprintf(h, "%s %d\n", x.Name, x.Size)
	}
	return hex.EncodeToString(h.Sum(nil))[:20]
}

// paName makes a folder's name of a text.
func paName(s string, most int) string {
	s = strings.Map(func(c rune) rune {
		if c < 32 || c == utf8.RuneError || strings.ContainsRune(`/\:*?"<>|`, c) || hidden(c) {
			return '_'
		}
		return c
	}, s)
	for len(s) > most {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return strings.TrimRight(strings.TrimLeft(strings.TrimSpace(s), "."), ". ")
}

func (a *paApp) folder() string {
	return path.Join(cmp.Or(paName(a.Label, 80), "App")+" ("+paName(a.Pkg, 120)+")", cmp.Or(paName(a.Version, 60), "Version")+" ("+strconv.FormatInt(a.Code, 10)+")")
}

func (p *PhoneApps) find(id string) *paApp {
	for _, a := range p.d.Apps {
		if a.ID == id {
			return a
		}
	}
	return nil
}

func (p *PhoneApps) folderLocked() string { return cmp.Or(p.d.Folder, paFolder) }

// root opens the backup's folder. Other programs write in Shelf's share too: nothing opened
// through this can lead out of it, not even over a link.
func (p *PhoneApps) root(folder string) (*os.Root, error) {
	share := p.h.shelfRoot()
	if fi, err := os.Stat(share); err != nil || !fi.IsDir() {
		return nil, errors.New("RaidPilot doesn't see Shelf's folder: check the Shelf path in the container settings")
	}
	top, err := os.OpenRoot(share)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	if err := p.mkdir(top, folder); err != nil {
		return nil, err
	}
	return top.OpenRoot(filepath.FromSlash(folder))
}

// mkdir makes a folder and those above it, for the user the apps run as.
func (p *PhoneApps) mkdir(root *os.Root, dir string) error {
	made := ""
	for _, part := range strings.Split(dir, "/") {
		made = path.Join(made, part)
		err := root.Mkdir(made, 0o775)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		if os.Geteuid() == 0 {
			if err := root.Lchown(made, p.h.cfg.PUID, p.h.cfg.PGID); err != nil {
				return err
			}
		}
	}
	return nil
}

func paSize(root *os.Root, name string) int64 {
	fi, err := root.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return -1
	}
	return fi.Size()
}

// whole says whether all files of an app are still in the folder, at their size.
func (a *paApp) whole(root *os.Root) bool {
	for _, x := range a.Parts {
		if paSize(root, path.Join(a.Dir, x.Name)) != x.Size {
			return false
		}
	}
	return true
}

func paFree(root *os.Root) int64 {
	d, err := root.Open(".")
	if err != nil {
		return 0
	}
	defer d.Close()
	var st syscall.Statfs_t
	if err := syscall.Fstatfs(int(d.Fd()), &st); err != nil {
		return 0
	}
	return int64(st.Bavail)*int64(st.Bsize) - paKeepFree
}

// ---------- from a phone ----------

type paReport struct {
	ID      string   `json:"id"` // a random number the phone keeps
	Name    string   `json:"name"`
	Android string   `json:"android"`
	SDK     int      `json:"sdk"`
	ABIs    []string `json:"abis"`
	Apps    []*paApp `json:"apps"`
}

// report takes in what's on a phone, and says which of it RaidPilot doesn't have.
func (p *PhoneApps) report(in paReport) (need []string, err error) {
	if !rePaPhone.MatchString(in.ID) {
		return nil, errors.New("the phone didn't say which one it is")
	}
	if len(in.Apps) == 0 || len(in.Apps) > paMostApps || len(in.ABIs) > 10 {
		return nil, errors.New("there are no apps in this, or too many")
	}
	p.tidy(time.Now())
	sum := sha256.Sum256([]byte("phone " + in.ID)) // the number itself isn't shown to other phones
	x := &paPhone{ID: hex.EncodeToString(sum[:])[:20], Name: cmp.Or(apkLine(in.Name, 60), "Phone"), Android: apkLine(in.Android, 20), SDK: in.SDK, Seen: time.Now().UTC(), Apps: []string{}}
	for _, a := range in.ABIs {
		x.ABIs = append(x.ABIs, apkLine(a, 20))
	}
	for _, a := range in.Apps {
		if a == nil {
			return nil, errors.New("there's an empty app in this")
		}
		if err := a.check(); err != nil {
			return nil, err
		}
		if id := a.id(); !slices.Contains(x.Apps, id) {
			x.Apps = append(x.Apps, id)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	root, err := p.root(p.folderLocked())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	need = []string{}
	for _, id := range x.Apps {
		if a := p.find(id); a == nil || !a.whole(root) {
			need = append(need, id)
		}
	}
	if i := slices.IndexFunc(p.d.Phones, func(y *paPhone) bool { return y.ID == x.ID }); i >= 0 {
		p.d.Phones[i] = x
	} else if len(p.d.Phones) >= 50 {
		return nil, errors.New("there are 50 phones already: take one out on RaidPilot's page first")
	} else {
		p.d.Phones = append(p.d.Phones, x)
	}
	return need, p.save()
}

// begin starts sending an app, or goes on with one that stopped: how much of each file is there.
func (p *PhoneApps) begin(a *paApp, from, icon string) (string, map[string]int64, error) {
	if err := a.check(); err != nil {
		return "", nil, err
	}
	a.ID, a.Dir, a.Added, a.From = a.id(), "", time.Time{}, apkLine(from, 60)
	for i := range a.Parts {
		a.Parts[i].SHA256, a.Parts[i].CRC = "", 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	root, err := p.root(p.folderLocked())
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	if old := p.find(a.ID); old != nil && old.whole(root) {
		at := map[string]int64{}
		for _, x := range a.Parts {
			at[x.Name] = x.Size
		}
		return a.ID, at, nil
	}
	a.Dir = a.folder()
	taken := slices.ContainsFunc(p.d.Apps, func(o *paApp) bool { return o.ID != a.ID && strings.EqualFold(o.Dir, a.Dir) })
	for id, u := range p.ups {
		taken = taken || id != a.ID && strings.EqualFold(u.app.Dir, a.Dir)
	}
	if taken {
		a.Dir += " " + a.ID[:6] // the same version, signed by somebody else or for another kind of phone
	}
	u := p.ups[a.ID]
	if u == nil {
		if len(p.ups) >= 200 {
			return "", nil, errors.New("too many uploads at once: try again later")
		}
		u = &paUpload{app: a}
		p.ups[a.ID] = u
	}
	u.at = time.Now()
	at, left := map[string]int64{}, int64(0)
	for _, x := range u.app.Parts {
		n := p.has(root, u.app, x)
		at[x.Name] = n
		left += x.Size - n
	}
	if free := paFree(root); left > free {
		return "", nil, codeErr{507, fmt.Errorf("there's no room for %s on the server: it needs %s", a.Label, bytesText(left))}
	}
	if b, err := base64.StdEncoding.DecodeString(icon); err == nil && len(b) > 0 && len(b) < 200<<10 {
		if c, err := png.DecodeConfig(bytes.NewReader(b)); err == nil && c.Width <= 512 && c.Height <= 512 {
			d := filepath.Join(p.dir, "icons")
			if err := os.MkdirAll(d, 0o755); err == nil {
				_ = writeFileAtomic(filepath.Join(d, a.Pkg+".png"), b, 0o644)
			}
		}
	}
	return a.ID, at, nil
}

func (a *paApp) partFile(x paPart) string { return path.Join(a.Dir, "."+x.Name+".part") }

// has is how much of a file is there.
func (p *PhoneApps) has(root *os.Root, a *paApp, x paPart) int64 {
	if paSize(root, path.Join(a.Dir, x.Name)) == x.Size {
		return x.Size
	}
	n := paSize(root, a.partFile(x))
	if n > x.Size {
		_ = root.Remove(a.partFile(x))
	}
	return max(0, n%(x.Size+1))
}

func (p *PhoneApps) upload(id string) (*paUpload, *os.Root, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	u := p.ups[id]
	if u == nil {
		return nil, nil, codeErr{404, errors.New("RaidPilot doesn't know this upload any more: start it again")}
	}
	u.at = time.Now()
	root, err := p.root(p.folderLocked())
	return u, root, err
}

// piece adds to one file of an app, where the last piece ended.
func (p *PhoneApps) piece(id, part string, at int64, body io.Reader) (int64, error) {
	u, root, err := p.upload(id)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	u.busy.Lock()
	defer u.busy.Unlock()
	i := slices.IndexFunc(u.app.Parts, func(x paPart) bool { return x.Name == part })
	if i < 0 {
		return 0, errors.New("the app has no such file")
	}
	x := u.app.Parts[i]
	have := p.has(root, u.app, x)
	if have != at {
		return have, codeErr{409, fmt.Errorf("the next piece starts at %d", have)}
	}
	if have == x.Size {
		return have, nil
	}
	if err := p.mkdir(root, u.app.Dir); err != nil {
		return have, err
	}
	f, err := root.OpenFile(u.app.partFile(x), os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o664)
	if err != nil {
		return have, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() != have {
		return have, errors.New("something else is writing in the backup's folder")
	}
	n, err := io.Copy(f, io.LimitReader(body, x.Size-have))
	if err != nil {
		return have + n, err
	}
	if os.Geteuid() == 0 {
		_ = f.Chown(p.h.cfg.PUID, p.h.cfg.PGID)
	}
	return have + n, nil
}

// done checks that all of an app is there, takes its checksums and puts it in the list.
func (p *PhoneApps) done(id string) error {
	p.mu.Lock()
	if a := p.find(id); a != nil && p.ups[id] == nil {
		p.mu.Unlock()
		return nil // it was there already
	}
	p.mu.Unlock()
	u, root, err := p.upload(id)
	if err != nil {
		return err
	}
	defer root.Close()
	u.busy.Lock()
	defer u.busy.Unlock()
	a := u.app
	for i, x := range a.Parts {
		final := path.Join(a.Dir, x.Name)
		if p.has(root, a, x) != x.Size {
			return errors.New(a.Label + " isn't complete yet")
		}
		if paSize(root, final) != x.Size {
			_ = root.Remove(final)
			if err := root.Rename(a.partFile(x), final); err != nil {
				return err
			}
		}
		if a.Parts[i].SHA256, a.Parts[i].CRC, a.Parts[i].At, err = paSum(root, final); err != nil {
			return err
		}
	}
	if err := paLooksRight(root, path.Join(a.Dir, a.Parts[0].Name)); err != nil {
		for _, x := range a.Parts { // only what this upload brought: something else may be in the folder
			_ = root.Remove(path.Join(a.Dir, x.Name))
		}
		_ = root.Remove(a.Dir)
		_ = root.Remove(path.Dir(a.Dir))
		p.mu.Lock()
		delete(p.ups, id)
		p.mu.Unlock()
		return fmt.Errorf("%s: %w", a.Label, err)
	}
	a.Added = time.Now().UTC()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.d.Apps = append(slices.DeleteFunc(p.d.Apps, func(o *paApp) bool { return o.ID == id }), a)
	delete(p.ups, id)
	p.pruneLocked(root, a)
	return p.save()
}

func paSum(root *os.Root, name string) (sum string, crc uint32, at int64, err error) {
	f, err := apkOpen(root, name)
	if err != nil {
		return "", 0, 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", 0, 0, err
	}
	h, c := sha256.New(), crc32.NewIEEE()
	if _, err := io.Copy(io.MultiWriter(h, c), f); err != nil {
		return "", 0, 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), c.Sum32(), fi.ModTime().UnixNano(), nil
}

// paLooksRight: an app's file is a zip with a manifest in it.
func paLooksRight(root *os.Root, name string) error {
	f, err := apkOpen(root, name)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	z, err := zip.NewReader(f, fi.Size())
	if err != nil || !slices.ContainsFunc(z.File, func(f *zip.File) bool { return f.Name == "AndroidManifest.xml" }) {
		return errors.New("what arrived isn't an app")
	}
	return nil
}

func (p *PhoneApps) keepLocked() int { return cmp.Or(p.d.Keep, 2) }

// pruneLocked takes away the older versions of an app, but never one that a phone has now.
func (p *PhoneApps) pruneLocked(root *os.Root, of *paApp) {
	keep := p.keepLocked()
	if keep < 0 {
		return
	}
	var all []*paApp
	for _, a := range p.d.Apps {
		if a.Pkg == of.Pkg && a.Signer == of.Signer {
			all = append(all, a)
		}
	}
	slices.SortStableFunc(all, func(a, b *paApp) int { return cmp.Or(cmp.Compare(b.Code, a.Code), b.Added.Compare(a.Added)) })
	codes := []int64{}
	for _, a := range all {
		if !slices.Contains(codes, a.Code) {
			codes = append(codes, a.Code)
		}
		if slices.Index(codes, a.Code) < keep || a.ID == of.ID || slices.ContainsFunc(p.d.Phones, func(x *paPhone) bool { return slices.Contains(x.Apps, a.ID) }) {
			continue
		}
		p.removeLocked(root, a)
	}
}

// removeLocked deletes the files of an app that RaidPilot put there, and the folder if nothing
// else is in it.
func (p *PhoneApps) removeLocked(root *os.Root, a *paApp) {
	for _, x := range a.Parts {
		_ = root.Remove(path.Join(a.Dir, x.Name))
		_ = root.Remove(a.partFile(x))
	}
	_ = root.Remove(a.Dir)
	_ = root.Remove(path.Dir(a.Dir))
	p.d.Apps = slices.DeleteFunc(p.d.Apps, func(o *paApp) bool { return o == a })
	if !slices.ContainsFunc(p.d.Apps, func(o *paApp) bool { return o.Pkg == a.Pkg }) {
		_ = os.Remove(filepath.Join(p.dir, "icons", a.Pkg+".png"))
	}
}

// tidy forgets uploads that nobody goes on with, and their pieces.
func (p *PhoneApps) tidy(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var root *os.Root
	for id, u := range p.ups {
		if now.Sub(u.at) < paStale || !u.busy.TryLock() {
			continue
		}
		if root == nil {
			var err error
			if root, err = p.root(p.folderLocked()); err != nil {
				u.busy.Unlock()
				return
			}
			defer root.Close()
		}
		for _, x := range u.app.Parts {
			_ = root.Remove(u.app.partFile(x))
		}
		_ = root.Remove(u.app.Dir)
		_ = root.Remove(path.Dir(u.app.Dir))
		delete(p.ups, id)
		u.busy.Unlock()
	}
}

// ---------- to a phone ----------

// open gives one file of an app, if it's still the one the phone sent.
func (p *PhoneApps) open(id string, part int) (*os.File, *paApp, paPart, error) {
	p.mu.Lock()
	a, folder := p.find(id), p.folderLocked()
	p.mu.Unlock()
	if a == nil || part < 0 || part >= len(a.Parts) {
		return nil, nil, paPart{}, codeErr{404, errPaGone}
	}
	root, err := p.root(folder)
	if err != nil {
		return nil, nil, paPart{}, err
	}
	defer root.Close()
	x := a.Parts[part]
	f, err := apkOpen(root, path.Join(a.Dir, x.Name))
	if err != nil {
		return nil, nil, paPart{}, codeErr{404, errPaGone}
	}
	fi, err := f.Stat()
	if err == nil && fi.Size() == x.Size && fi.ModTime().UnixNano() != x.At { // copied back from somewhere, or changed
		var sum string
		if sum, _, _, err = paSum(root, path.Join(a.Dir, x.Name)); err == nil && sum != x.SHA256 {
			err = errPaTouch
		}
	}
	if err != nil || fi.Size() != x.Size {
		_ = f.Close()
		return nil, nil, paPart{}, codeErr{409, errPaTouch}
	}
	return f, a, x, nil
}

// zipTo writes all parts of an app into one .apks file, as they are.
func (p *PhoneApps) zipTo(w io.Writer, a *paApp) error {
	z := zip.NewWriter(w)
	for i := range a.Parts {
		f, _, x, err := p.open(a.ID, i)
		if err != nil {
			return err
		}
		o, err := z.CreateRaw(&zip.FileHeader{Name: x.Name, Method: zip.Store, CRC32: x.CRC, CompressedSize64: uint64(x.Size), UncompressedSize64: uint64(x.Size), Modified: a.Added})
		if err == nil {
			_, err = io.Copy(o, f)
		}
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	return z.Close()
}

func paSaveAs(name string) string {
	return cmp.Or(mime.FormatMediaType("attachment", map[string]string{"filename": name}), "attachment")
}

func (a *paApp) fileName() string {
	ext := ".apk"
	if len(a.Parts) > 1 {
		ext = ".apks"
	}
	return cmp.Or(paName(a.Label+" "+a.Version, 120), a.Pkg) + ext
}

// view is what the page and the phones see.
func (p *PhoneApps) view() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	problem, free := "", int64(0)
	root, err := p.root(p.folderLocked())
	if err != nil {
		problem = err.Error()
	} else {
		defer root.Close()
		free = max(0, paFree(root))
	}
	apps, total := []map[string]any{}, int64(0)
	for _, a := range p.d.Apps {
		m := map[string]any{"id": a.ID, "pkg": a.Pkg, "label": a.Label, "version": a.Version, "code": a.Code, "minSdk": a.MinSDK, "signer": a.Signer, "parts": a.Parts, "size": a.size(), "added": a.Added, "from": a.From}
		if root != nil && !a.whole(root) {
			m["gone"] = true
		}
		if _, err := os.Stat(filepath.Join(p.dir, "icons", a.Pkg+".png")); err == nil {
			m["icon"] = true
		}
		total += a.size()
		apps = append(apps, m)
	}
	slices.SortFunc(apps, func(a, b map[string]any) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a["label"].(string)), strings.ToLower(b["label"].(string))), cmp.Compare(a["pkg"].(string), b["pkg"].(string)), cmp.Compare(b["code"].(int64), a["code"].(int64)))
	})
	phones := slices.Clone(p.d.Phones)
	if phones == nil {
		phones = []*paPhone{}
	}
	slices.SortFunc(phones, func(a, b *paPhone) int { return b.Seen.Compare(a.Seen) })
	return map[string]any{"folder": p.folderLocked(), "keep": p.keepLocked(), "free": free, "size": total, "problem": problem, "phones": phones, "apps": apps, "cleaner": p.h.apk.Enabled()}
}

func (p *PhoneApps) set(folder string, keep int) error {
	if keep != -1 && (keep < 1 || keep > 20) {
		return errors.New("keep 1 to 20 versions, or all")
	}
	folder = strings.Trim(filepath.ToSlash(strings.TrimSpace(folder)), "/")
	if folder == "" {
		folder = paFolder
	}
	for _, part := range strings.Split(folder, "/") {
		if part == "" || part != paName(part, 120) {
			return errors.New("that isn't the name of a folder in Shelf")
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.ups) > 0 && folder != p.folderLocked() {
		return errors.New("a phone is sending apps now: change the folder when it's done")
	}
	if old := p.folderLocked(); folder != old {
		if len(p.d.Apps) > 0 { // the apps move along
			if strings.HasPrefix(folder+"/", old+"/") || strings.HasPrefix(old+"/", folder+"/") {
				return errors.New("choose a folder that isn't in the one from before")
			}
			top, err := os.OpenRoot(p.h.shelfRoot())
			if err != nil {
				return err
			}
			defer top.Close()
			if _, err := top.Lstat(folder); err == nil {
				return errors.New("there's a folder with that name already: choose one that isn't there yet")
			}
			if up := path.Dir(folder); up != "." {
				if err := p.mkdir(top, up); err != nil {
					return err
				}
			}
			if err := top.Rename(old, folder); err != nil {
				return fmt.Errorf("moving the backup to %s: %w", folder, err)
			}
		} else if r, err := p.root(folder); err != nil {
			return err
		} else {
			_ = r.Close()
		}
	}
	p.d.Folder, p.d.Keep = folder, keep
	return p.save()
}

// ---------- the API ----------

func (p *PhoneApps) routes(mux *http.ServeMux) {
	type handler = func(w http.ResponseWriter, r *http.Request, s *Session) error
	on := func(route string, app bool, fn handler) {
		mux.HandleFunc(route, p.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !p.Enabled() {
				jsonErr(w, 404, errPaOff)
				return
			}
			if s.App && !app {
				jsonErr(w, 403, errPaApp)
				return
			}
			if err := fn(w, r, s); err != nil {
				code := 400
				var ce codeErr
				if errors.As(err, &ce) {
					code = ce.code
				}
				jsonErr(w, code, err)
			}
		}))
	}
	say := func(w http.ResponseWriter) error { writeJSON(w, 200, p.view()); return nil }

	// what the phone app may do as well: see, add, fetch
	on("GET /api/phoneapps", true, func(w http.ResponseWriter, r *http.Request, s *Session) error { return say(w) })
	on("POST /api/phoneapps/phones", true, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in paReport
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&in); err != nil {
			return errors.New("the list of apps can't be read")
		}
		need, err := p.report(in)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"need": need})
		return nil
	})
	on("POST /api/phoneapps/uploads", true, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct {
			App  *paApp `json:"app"`
			From string `json:"from"`
			Icon string `json:"icon"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil || in.App == nil {
			return errors.New("the app can't be read")
		}
		id, at, err := p.begin(in.App, cmp.Or(in.From, s.Device), in.Icon)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"id": id, "at": at, "piece": paPiece})
		return nil
	})
	on("PUT /api/phoneapps/uploads/{id}", true, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		at, err := strconv.ParseInt(r.URL.Query().Get("at"), 10, 64)
		if err != nil {
			return errors.New("which piece is this?")
		}
		piece := r.Body
		if _, whole := piece.(*transfer.Body); !whole {
			piece = http.MaxBytesReader(w, piece, paPiece)
		}
		n, err := p.piece(r.PathValue("id"), r.URL.Query().Get("part"), at, piece)
		var ce codeErr
		if errors.As(err, &ce) && ce.code == 409 {
			writeJSON(w, 409, map[string]any{"error": err.Error(), "at": n})
			return nil
		}
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"at": n})
		return nil
	})
	on("POST /api/phoneapps/uploads/{id}/done", true, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		if err := p.done(r.PathValue("id")); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return nil
	})
	on("GET /api/phoneapps/apps/{id}/parts/{n}", true, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil {
			return codeErr{404, errPaGone}
		}
		f, _, x, err := p.open(r.PathValue("id"), n)
		if err != nil {
			return err
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/vnd.android.package-archive")
		w.Header().Set("Content-Disposition", paSaveAs(x.Name))
		http.ServeContent(w, r, "", time.Time{}, f)
		return nil
	})
	on("GET /api/phoneapps/icons/{pkg}", true, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		pkg := r.PathValue("pkg")
		if !rePaPkg.MatchString(pkg) {
			return codeErr{404, errPaGone}
		}
		b, err := os.ReadFile(filepath.Join(p.dir, "icons", pkg+".png"))
		if err != nil {
			return codeErr{404, errPaGone}
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		// The piece reader requests byte ranges. Keep ordinary icon GETs working too.
		w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(b)))
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
		return nil
	})

	// the browser only
	on("GET /api/phoneapps/apps/{id}/file", false, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		p.mu.Lock()
		a := p.find(r.PathValue("id"))
		p.mu.Unlock()
		if a == nil {
			return codeErr{404, errPaGone}
		}
		f, _, _, err := p.open(a.ID, 0) // is it there at all?
		if err != nil {
			return err
		}
		defer f.Close()
		w.Header().Set("Content-Disposition", paSaveAs(a.fileName()))
		if len(a.Parts) == 1 {
			w.Header().Set("Content-Type", "application/vnd.android.package-archive")
			http.ServeContent(w, r, "", time.Time{}, f)
			return nil
		}
		w.Header().Set("Content-Type", "application/zip")
		if err := p.zipTo(w, a); err != nil {
			L.Warnf("phoneapps", "sending %s: %v", a.Label, err)
			panic(http.ErrAbortHandler) // a cut-off download, not one that looks complete
		}
		return nil
	})
	on("DELETE /api/phoneapps/apps/{id}", false, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		p.mu.Lock()
		a := p.find(r.PathValue("id"))
		if a == nil {
			p.mu.Unlock()
			return codeErr{404, errPaGone}
		}
		root, err := p.root(p.folderLocked())
		if err == nil {
			p.removeLocked(root, a)
			_ = root.Close()
			err = p.save()
		}
		p.mu.Unlock()
		if err != nil {
			return err
		}
		return say(w)
	})
	on("DELETE /api/phoneapps/phones/{id}", false, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		p.mu.Lock()
		p.d.Phones = slices.DeleteFunc(p.d.Phones, func(x *paPhone) bool { return x.ID == r.PathValue("id") })
		err := p.save()
		p.mu.Unlock()
		if err != nil {
			return err
		}
		return say(w)
	})
	on("PUT /api/phoneapps/settings", false, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct {
			Folder string `json:"folder"`
			Keep   int    `json:"keep"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := p.set(in.Folder, in.Keep); err != nil {
			return err
		}
		return say(w)
	})
	on("POST /api/phoneapps/apps/{id}/clean", false, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		p.mu.Lock()
		a := p.find(r.PathValue("id"))
		p.mu.Unlock()
		if a == nil {
			return codeErr{404, errPaGone}
		}
		if !p.h.apk.Enabled() {
			return errors.New("switch on the app cleaner first: Settings, Services")
		}
		id, err := p.h.apk.take(a.fileName(), who(s), a.size(), func(w io.Writer) error {
			if len(a.Parts) > 1 {
				return p.zipTo(w, a)
			}
			f, _, _, err := p.open(a.ID, 0)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(w, f)
			return err
		})
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"id": id})
		return nil
	})
}
