package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Drop: links that let guests look at one folder of Shelf's files, add to it, or both, with only a
// browser. This file has the links and the owner's page; drop_guest.go is what guests reach, on a
// port of its own; drop_files.go is the only way from there to the disk.
//
// A link is <address>/#<id><key>. What follows the # stays in the browser: the page sends the key
// once, in the body of a request, so it never shows in the log of a proxy, of Cloudflare or of the
// hub. The hub keeps the key itself, not only its hash, because the page has to show the link and its
// QR code again months later. It's in /config/drop/links.json, which only the hub's own user can read
// (0600), like the hub's other secrets, and only a signed-in browser gets to see it.
//
// It is off until it's switched on under Settings → Services: then nothing listens on its port.

const dropApp = "drop" // its service id

type DropState struct {
	On      bool   `json:"on,omitempty"`
	Address string `json:"address,omitempty"` // where guests reach it, e.g. https://share.example.com
}

const (
	dropMaxLinks = 200
	dropMaxDays  = 366
	dropMaxFiles = 5000 // files one link takes
	dropMaxOpen  = 200  // unfinished uploads, all links together
	dropLinkOpen = 50   // of one link
	dropGuestUps = 10   // of one guest
	dropIdle     = 24 * time.Hour
	dropLog      = 1000 // of the files added, how many the list remembers
)

// dropLink is one link. Its folder can't be changed: people who have the link would suddenly see
// another one.
type dropLink struct {
	ID       string      `json:"id"`   // names it in addresses; not a secret
	Key      string      `json:"key"`  // the secret
	Seal     []byte      `json:"seal"` // signs the guests' sign-ins; a new one ends them all
	Name     string      `json:"name"`
	Folder   string      `json:"folder"`
	Look     bool        `json:"look"`
	Add      bool        `json:"add"`
	Pass     string      `json:"pass,omitempty"` // salt and slow hash of its password
	Created  time.Time   `json:"created"`
	Ends     time.Time   `json:"ends"`
	MaxBytes int64       `json:"maxBytes,omitempty"` // for everything added
	MaxFile  int64       `json:"maxFile,omitempty"`
	Bytes    int64       `json:"bytes"` // added so far, also what has been moved or deleted since
	Files    int         `json:"files"`
	Opened   int         `json:"opened"`
	LastOpen time.Time   `json:"lastOpen,omitzero"`
	Added    []dropAdded `json:"added,omitempty"` // oldest first
}

type dropAdded struct {
	At   time.Time `json:"at"`
	By   string    `json:"by"` // the name the guest gave
	File string    `json:"file"`
	Size int64     `json:"size"`
	From string    `json:"from,omitempty"` // their address
}

func (l *dropLink) open() bool { return time.Now().Before(l.Ends) }

func (l *dropLink) lastDay() string { return l.Ends.Add(-time.Second).Format("2006-01-02") }

// takes says whether guests can add files now.
func (l *dropLink) takes() bool { return l.Add && !dropReadOnly() }

func dropReadOnly() bool { return envBool("SHELF_READONLY", false) }

func (l *dropLink) url(address string) string { return address + "/#" + l.ID + l.Key }

// dropUpload is a file on its way. What has arrived is in a hidden file in the link's folder.
type dropUpload struct {
	ID    string    `json:"id"`
	Link  string    `json:"link"`
	Guest string    `json:"guest"` // which guest's browser
	By    string    `json:"by"`
	Name  string    `json:"name"`
	Size  int64     `json:"size"`
	Time  int64     `json:"time,omitempty"` // when the file was made, in milliseconds
	Last  time.Time `json:"last"`           // when a piece last came
	busy  bool
	done  string // finished under this name; kept a while, in case the answer didn't reach the guest
}

// dropStore keeps the links and the unfinished uploads. It knows nothing else of the hub, as the
// guests' side works with it.
type dropStore struct {
	dir  string
	mu   sync.Mutex
	list []*dropLink
	ups  map[string]*dropUpload
	save *time.Timer // what guests add is saved a few seconds later, together
	ice  bool        // nothing is saved until the links are read again
}

func (s *dropStore) linksFile() string { return filepath.Join(s.dir, "links.json") }
func (s *dropStore) upsFile() string   { return filepath.Join(s.dir, "uploads.json") }

func (s *dropStore) load() {
	var list []*dropLink
	var ups []*dropUpload
	for p, v := range map[string]any{s.linksFile(): &list, s.upsFile(): &ups} {
		if b, err := os.ReadFile(p); err == nil {
			if err := json.Unmarshal(b, v); err != nil {
				L.Errorf(dropApp, "can't read %s: %v", p, err)
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ice = false
	s.list = slices.DeleteFunc(list, func(l *dropLink) bool { return l == nil || len(l.Key) < 26 || len(l.Seal) < 32 })
	s.ups = map[string]*dropUpload{}
	for _, l := range s.list {
		L.Secrets(l.Key) // it never gets near a log; if it ever does, it's masked
	}
	for _, u := range ups {
		if u != nil && s.findLocked(u.Link) != nil {
			u.Last = time.Now() // the time in the file is only that of the start
			s.ups[u.ID] = u
		}
	}
}

func (s *dropStore) saveLocked() error {
	if s.save != nil {
		s.save.Stop()
		s.save = nil
	}
	if s.ice {
		return errors.New("the links are being restored: try again in a moment")
	}
	b, err := json.Marshal(s.list)
	if err != nil {
		return err
	}
	return writeFileAtomic(s.linksFile(), b, 0o600)
}

func (s *dropStore) saveSoonLocked() {
	if s.save == nil {
		s.save = time.AfterFunc(5*time.Second, s.flush)
	}
}

// freeze keeps requests that are still going on from writing over a restored file.
func (s *dropStore) freeze() { s.mu.Lock(); defer s.mu.Unlock(); s.ice = true }

// flush saves what is waiting to be saved.
func (s *dropStore) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.save == nil {
		return
	}
	if err := s.saveLocked(); err != nil {
		L.Warnf(dropApp, "saving: %v", err)
	}
}

func (s *dropStore) saveUpsLocked() {
	if s.ice {
		return
	}
	ups := []*dropUpload{}
	for _, u := range s.ups {
		if u.done == "" {
			ups = append(ups, u)
		}
	}
	b, _ := json.Marshal(ups)
	if err := writeFileAtomic(s.upsFile(), b, 0o600); err != nil {
		L.Once("drop-ups", time.Hour, dropApp, "warn", "unfinished uploads can't be kept over a restart: %v", err)
	}
}

func (s *dropStore) findLocked(id string) *dropLink {
	for _, l := range s.list {
		if l.ID == id {
			return l
		}
	}
	return nil
}

// link gives a copy of a link, whether it's open or not.
func (s *dropStore) link(id string) (dropLink, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.findLocked(id); l != nil {
		return *l, true
	}
	return dropLink{}, false
}

// live says whether guests who came in with the link as it was may still add, or look: long transfers
// ask as they go. A new password ends them too.
func (s *dropStore) live(was *dropLink, add bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.findLocked(was.ID)
	return l != nil && l.open() && bytes.Equal(l.Seal, was.Seal) && (add && l.takes() || !add && l.Look)
}

// ---------- the service ----------

type Drop struct {
	h     *Hub
	store *dropStore
	guest *dropGuest

	mu      sync.Mutex // the listener
	srv     *http.Server
	problem string // why it isn't listening
	paused  bool   // while a restore replaces the links
}

func dropListen() string {
	v := strings.TrimSpace(env("DROP_LISTEN", ":8186"))
	if !strings.Contains(v, ":") {
		v = ":" + v
	}
	return v
}

func newDrop(h *Hub) *Drop {
	s := &dropStore{dir: filepath.Join(h.cfg.ConfigDir, "drop")}
	_ = os.MkdirAll(s.dir, 0o700) // so backups find the folder
	s.load()
	d := &Drop{h: h, store: s}
	d.guest = newDropGuest(s, h.cfg.PUID, h.cfg.PGID)
	d.guest.thumb = d.thumb
	return d
}

func (d *Drop) allowed() bool { return envOn(dropApp) }

// Enabled is off until it's switched on in the hub, as it opens a door to strangers.
func (d *Drop) Enabled() bool { return d.allowed() && d.h.store.Get().Drop.On }

// Switch turns it on or off, and says what went wrong with its port.
func (d *Drop) Switch(on bool) error {
	if err := d.h.store.Update(func(st *State) error { st.Drop.On = on; return nil }); err != nil {
		return err
	}
	d.Apply()
	return nil
}

// Apply opens or closes the port, as the settings and the panic lock say now.
func (d *Drop) Apply() {
	d.mu.Lock()
	defer d.mu.Unlock()
	want := d.Enabled() && !d.paused && (d.h.panic == nil || !d.h.panic.Locked())
	if !want {
		d.problem = ""
		if d.srv != nil {
			_ = d.srv.Close() // and with it everything that's going on
			d.srv = nil
			L.Infof(dropApp, "closed: guests' links don't answer")
		}
		return
	}
	if d.srv != nil {
		return
	}
	err := d.portErr()
	var l net.Listener
	if err == nil {
		l, err = net.Listen("tcp", dropListen())
	}
	if err != nil {
		d.problem = err.Error()
		L.Once("drop-port", time.Hour, dropApp, "error", "port %s can't be opened, so guests' links don't work: %v", portOf(dropListen()), err)
		return
	}
	d.problem = ""
	srv := d.guest.server(d.h.firewall)
	if d.h.panic != nil {
		srv.ConnState = d.h.panic.ConnState
	}
	srv.ErrorLog = log.New(L, "[http drop] ", 0)
	d.srv = srv
	L.Infof(dropApp, "listening on port %s for guests' links", portOf(dropListen()))
	go func() {
		if err := srv.Serve(limitDropConns(l)); err != nil && !errors.Is(err, http.ErrServerClosed) {
			L.Errorf(dropApp, "port %s: %v", portOf(dropListen()), err)
			d.mu.Lock()
			if d.srv == srv {
				d.srv, d.problem = nil, err.Error() // Run tries again
			}
			d.mu.Unlock()
		}
	}()
}

// portErr says whether something else in this container has Drop's port.
func (d *Drop) portErr() error {
	taken := d.h.portsTaken()
	for _, a := range d.h.apps.Defs() {
		if a.OwnPort != "" && !a.Locked {
			taken[a.OwnPort] = a.Name
		}
	}
	return ownPortErr(portOf(dropListen()), taken)
}

// pause closes the port and saves, before a restore replaces the links. reload opens it again.
func (d *Drop) pause() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.paused = true
	if d.srv != nil {
		_ = d.srv.Close()
		d.srv = nil
	}
	d.store.flush()
	d.store.freeze()
}

// reload reads the links again (after a restore).
func (d *Drop) reload() {
	d.store.load()
	d.mu.Lock()
	d.paused = false
	d.mu.Unlock()
	d.Apply()
}

// Stop is for the hub's own end.
func (d *Drop) Stop() { d.pause() }

// trouble says why the port isn't open though Drop is on, or "".
func (d *Drop) trouble() string { d.mu.Lock(); defer d.mu.Unlock(); return d.problem }

// Run cleans up uploads nobody finishes and those of links that ended, and tries a port that couldn't
// be opened again.
func (d *Drop) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		d.guest.tidy(true) // also while it's off
		if d.trouble() != "" {
			d.Apply()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// thumb asks Shelf for a small picture of a file. Shelf keeps them, and makes them in a process that
// doesn't run as root. The caller has made sure that the guest may see the file.
func (d *Drop) thumb(ctx context.Context, rel string, large bool) (*http.Response, error) {
	p := d.h.apps.Get("shelf")
	if p == nil || !p.def.On() {
		return nil, errDropGone
	}
	q := url.Values{"p": {"/" + rel}}
	if large {
		q.Set("s", "l")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/api/thumb?%s", p.def.Port, q.Encode()), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-S71-Hub", d.h.cfg.Secret)
	return http.DefaultClient.Do(req)
}

// ---------- making links ----------

const (
	dropABC   = "abcdefghijkmnpqrstuvwxyz23456789" // 32 characters, none of which look alike
	dropIDLen = 8
	dropKey   = 26 // 130 random bits
)

func dropRandom(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = dropABC[b[i]&31]
	}
	return string(b)
}

func dropBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// dropRounds makes each guess at a password slow. A saved password only fits the number it was made with.
var dropRounds = 600_000 // a variable only for the tests

// dropHash makes a password unreadable: a salt and PBKDF2-SHA256.
func dropHash(pw string) string {
	salt := dropBytes(16)
	k, err := pbkdf2.Key(sha256.New, pw, salt, dropRounds, 32)
	if err != nil {
		panic(err)
	}
	return base64.RawStdEncoding.EncodeToString(append(salt, k...))
}

func dropHashOK(hash, pw string) bool {
	b, err := base64.RawStdEncoding.DecodeString(hash)
	if err != nil || len(b) != 48 {
		return false
	}
	k, err := pbkdf2.Key(sha256.New, pw, b[:16], dropRounds, 32)
	return err == nil && subtle.ConstantTimeCompare(k, b[16:]) == 1
}

// dropAddress reads the address guests use, as typed.
func dropAddress(in, hub string) (string, error) {
	s := strings.TrimSpace(in)
	if s == "" {
		return "", errors.New("enter the address guests use, like https://share.example.com")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q isn't an address: enter one like https://share.example.com, without anything after it", strings.TrimSpace(in))
	}
	host := strings.ToLower(u.Host)
	if port := map[string]string{"https": ":443", "http": ":80"}[u.Scheme]; strings.HasSuffix(host, port) {
		host = strings.TrimSuffix(host, port)
	}
	if hu, err := url.Parse(hub); err == nil && strings.EqualFold(hu.Host, host) {
		return "", errors.New("that's the hub's own address. Guests need one of their own, which leads to Drop's port and to nothing else")
	}
	return u.Scheme + "://" + host, nil
}

// refused says why a folder can't be shared, or nothing. Shelf often shows the whole server, and
// with it the folders where the hub and other apps keep their passwords.
func (d *Drop) refused(rel string) error {
	if rel == "" {
		return errors.New("pick a folder inside this one: a link can't open all of Shelf's files")
	}
	full := filepath.Join(filepath.Clean(shelfShare()), filepath.FromSlash(rel))
	ms := mounts(hostMountsFn())
	where := func(p string) string { return cmp.Or(ms.toHost(p), filepath.Clean(p)) }
	at := where(full)
	for _, own := range []string{d.h.cfg.ConfigDir, d.h.cfg.BackupDir} {
		_, in := under(where(own), at)
		_, holds := under(at, where(own))
		if in || holds {
			return errors.New("the hub keeps its own settings or backups in there, with its passwords: pick another folder")
		}
	}
	if slices.ContainsFunc(strings.Split(at, "/"), func(s string) bool { return strings.EqualFold(s, "appdata") }) {
		return errors.New("apps keep their settings and passwords in appdata: pick another folder")
	}
	return nil
}

// folder opens a folder for the owner's page, with the rights that guests' files are handled with.
func (d *Drop) folder(rel string, fn func(dropDir) error) error {
	return asFileUser(d.h.cfg.PUID, d.h.cfg.PGID, func() error {
		dir, err := openDrop(shelfShare(), rel)
		if err != nil {
			if errors.Is(err, errDropGone) || errors.Is(err, fs.ErrNotExist) {
				return errDropNoFolder
			}
			return dropDiskError(err)
		}
		defer dir.Close()
		return fn(dir)
	})
}

var (
	errDropNoFolder = errors.New("this folder isn't there. Folders that are only a link to another one (a symbolic link) can't be shared")
	errDropNoLink   = errors.New("no such link")
	errAppDrop      = errors.New("links for guests can only be managed in a browser signed in to the hub, not by apps")
)

// dropDiskError says what's wrong with a folder in words the owner can act on.
func dropDiskError(err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return errors.New("the hub's apps may not do this in that folder: give the user in PUID and PGID (nobody:users) the rights to it")
	}
	return err
}

type dropIn struct {
	Name, Folder      string
	Look, Add         bool
	Ends              string  // 2027-01-23: open until the end of that day
	Password          *string // absent: as it is; empty: none
	MaxBytes, MaxFile int64
}

// fill checks what the page sent and puts it in l.
func (in dropIn) fill(l *dropLink, now time.Time) error {
	name := dropGuestName(in.Name, 80)
	if name == "" {
		name = path.Base(l.Folder)
	}
	if !in.Look && !in.Add {
		return errors.New("choose what guests may do: look, add, or both")
	}
	day, err := time.ParseInLocation("2006-01-02", in.Ends, now.Location())
	if err != nil {
		return errors.New("choose the last day of the link")
	}
	ends := day.AddDate(0, 0, 1)
	if !ends.After(now) {
		return errors.New("the last day is in the past")
	}
	if ends.After(now.AddDate(0, 0, dropMaxDays+1)) {
		return errors.New("a link can stay open for a year at most. You can always move the date later")
	}
	if in.Add {
		const tb = 1 << 40
		if in.MaxFile < 1<<20 || in.MaxBytes < 1<<20 || in.MaxBytes > 100*tb {
			return errors.New("set how much guests may add: for one file, and for all of them together (1 MB at least)")
		}
		if in.MaxFile > in.MaxBytes {
			return errors.New("one file can't be larger than all of them together")
		}
		l.MaxBytes, l.MaxFile = in.MaxBytes, in.MaxFile
	}
	if in.Password != nil {
		pw := strings.TrimSpace(*in.Password)
		if n := len([]rune(pw)); n > 0 && n < 6 || n > 100 {
			return errors.New("a password has 6 to 100 characters")
		}
		l.Pass = ""
		if pw != "" {
			l.Pass = dropHash(pw)
		}
		l.Seal = dropBytes(32) // who got in with the old one has to enter the new one
	}
	l.Name, l.Look, l.Add, l.Ends = name, in.Look, in.Add, ends
	return nil
}

func (d *Drop) create(in dropIn) (*dropLink, error) {
	folder := strings.Trim(strings.TrimSpace(in.Folder), "/")
	if err := d.refused(folder); err != nil {
		return nil, err
	}
	if d.h.store.Get().Drop.Address == "" {
		return nil, errors.New("enter the address guests use first")
	}
	l := &dropLink{ID: dropRandom(dropIDLen), Key: dropRandom(dropKey), Seal: dropBytes(32), Folder: folder, Created: time.Now()}
	if err := in.fill(l, time.Now()); err != nil {
		return nil, err
	}
	if err := d.canAdd(l); err != nil {
		return nil, err
	}
	s := d.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.list) >= dropMaxLinks {
		return nil, fmt.Errorf("that's %d links: delete one first", dropMaxLinks)
	}
	L.Secrets(l.Key)
	s.list = append(s.list, l)
	if err := s.saveLocked(); err != nil {
		s.list = s.list[:len(s.list)-1]
		return nil, err
	}
	return l, nil
}

// canAdd tries the folder, so that the owner hears now what guests would run into.
func (d *Drop) canAdd(l *dropLink) error {
	return d.folder(l.Folder, func(dir dropDir) error {
		list, _, err := dir.list()
		if err != nil {
			return dropDiskError(err)
		}
		// a whole pool or disk: guests would find every app's settings in it
		if slices.ContainsFunc(list, func(x dropFile) bool { return x.Dir && strings.EqualFold(x.Name, "appdata") }) {
			return errors.New("the appdata folder is in there, with the settings and passwords of your apps: pick a folder that's only for guests")
		}
		if !l.Add {
			return nil
		}
		if dropReadOnly() {
			return errors.New("Shelf's files are set to read only (SHELF_READONLY), so guests can only look")
		}
		id := randHex(16)
		if err := dir.startPart(id); err != nil {
			return dropDiskError(fmt.Errorf("nothing can be added to this folder: %w", err))
		}
		return dir.removePart(id)
	})
}

// change runs fn on a link and saves it.
func (d *Drop) change(id string, fn func(*dropLink) error) error {
	s := d.store
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.findLocked(id)
	if l == nil {
		return errDropNoLink
	}
	c := *l
	if err := fn(&c); err != nil {
		return err
	}
	*l = c
	return s.saveLocked()
}

func (d *Drop) remove(id string) error {
	if err := d.change(id, func(l *dropLink) error { l.Ends = l.Created; return nil }); err != nil {
		return err
	}
	d.guest.dropUploads(func(u *dropUpload) bool { return u.Link == id })
	s := d.store
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = slices.DeleteFunc(s.list, func(l *dropLink) bool { return l.ID == id })
	return s.saveLocked()
}

// ---------- the owner's page ----------

func (d *Drop) view(r *http.Request) map[string]any {
	all := d.h.store.Get()
	st := all.Drop
	d.mu.Lock()
	up, problem := d.srv != nil, d.problem
	d.mu.Unlock()
	d.store.mu.Lock()
	links := make([]dropLink, 0, len(d.store.list))
	sending := map[string]int{}
	for _, l := range d.store.list {
		links = append(links, *l)
	}
	for _, u := range d.store.ups {
		if u.done == "" {
			sending[u.Link]++
		}
	}
	d.store.mu.Unlock()
	slices.SortStableFunc(links, func(a, b dropLink) int {
		if a.open() != b.open() {
			return map[bool]int{true: -1, false: 1}[a.open()]
		}
		return b.Created.Compare(a.Created)
	})
	out := []map[string]any{}
	for _, l := range links {
		m := map[string]any{"id": l.ID, "name": l.Name, "folder": l.Folder, "look": l.Look, "add": l.Add, "created": l.Created, "ends": l.Ends, "lastDay": l.lastDay(),
			"open": l.open(), "password": l.Pass != "", "maxBytes": l.MaxBytes, "maxFile": l.MaxFile, "bytes": l.Bytes, "files": l.Files, "maxFiles": dropMaxFiles, "opened": l.Opened, "sending": sending[l.ID]}
		if !l.LastOpen.IsZero() {
			m["lastOpen"] = l.LastOpen
		}
		if st.Address != "" {
			m["url"] = l.url(st.Address)
		}
		if l.open() {
			if err := d.folder(l.Folder, func(dropDir) error { return nil }); err != nil {
				m["problem"] = err.Error()
			}
		}
		out = append(out, m)
	}
	hub := d.h.dialdeck.origin(r)
	res := map[string]any{"on": d.Enabled(), "up": up, "problem": problem, "port": portOf(dropListen()), "address": st.Address, "links": out, "today": time.Now().Format("2006-01-02"),
		"trustProxy": envBool("HUB_TRUST_PROXY", false), "shelf": d.h.appOn("shelf"), "someCountries": all.Firewall.Mode == "allow"}
	if u, err := url.Parse(st.Address); err == nil && st.Address != "" {
		hu, _ := url.Parse(hub)
		res["open"] = u.Scheme != "https"
		res["sameHost"] = hu != nil && strings.EqualFold(u.Hostname(), hu.Hostname())
	}
	return res
}

func (d *Drop) routes(mux *http.ServeMux) {
	browser := func(fn func(r *http.Request, s *Session) (any, error)) http.HandlerFunc {
		return d.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if s.App {
				jsonErr(w, http.StatusForbidden, errAppDrop)
				return
			}
			if !d.Enabled() {
				jsonErr(w, http.StatusConflict, errors.New("Drop is off: switch it on first, under Settings, Services"))
				return
			}
			out, err := fn(r, s)
			switch {
			case errors.Is(err, errDropNoLink):
				jsonErr(w, http.StatusNotFound, err)
			case err != nil:
				jsonErr(w, http.StatusBadRequest, err)
			default:
				if out == nil {
					out = d.view(r)
				}
				writeJSON(w, http.StatusOK, out)
			}
		})
	}
	bad := errors.New("bad request")

	mux.HandleFunc("GET /api/drop", browser(func(*http.Request, *Session) (any, error) { return nil, nil }))
	mux.HandleFunc("PUT /api/drop/address", browser(func(r *http.Request, s *Session) (any, error) {
		var in struct{ Address string }
		if readJSON(r, &in) != nil {
			return nil, bad
		}
		a, err := dropAddress(in.Address, d.h.dialdeck.origin(r))
		if err != nil {
			return nil, err
		}
		return nil, d.h.store.Update(func(st *State) error { st.Drop.Address = a; return nil })
	}))
	mux.HandleFunc("GET /api/drop/folders", browser(func(r *http.Request, s *Session) (any, error) {
		rel := strings.Trim(r.URL.Query().Get("path"), "/")
		out := map[string]any{"path": rel}
		if err := d.refused(rel); err != nil {
			out["refused"] = err.Error()
		}
		return out, d.folder(rel, func(dir dropDir) error {
			l, err := dir.folders()
			out["folders"] = l
			return dropDiskError(err)
		})
	}))
	mux.HandleFunc("POST /api/drop/folders", browser(func(r *http.Request, s *Session) (any, error) {
		var in struct{ Path, Name string }
		if readJSON(r, &in) != nil {
			return nil, bad
		}
		if dropReadOnly() {
			return nil, errors.New("Shelf's files are set to read only (SHELF_READONLY)")
		}
		name, err := dropName(in.Name)
		if err != nil {
			return nil, errors.New("enter a name for the folder that doesn't start with a dot")
		}
		rel := strings.Trim(in.Path, "/")
		if err := d.folder(rel, func(dir dropDir) error {
			err := dir.root.Mkdir(name, 0o777)
			if errors.Is(err, fs.ErrExist) {
				return errors.New("there is something with that name already")
			}
			return dropDiskError(err)
		}); err != nil {
			return nil, err
		}
		return map[string]any{"path": path.Join(rel, name)}, nil
	}))
	mux.HandleFunc("POST /api/drop/links", browser(func(r *http.Request, s *Session) (any, error) {
		var in dropIn
		if readJSON(r, &in) != nil {
			return nil, bad
		}
		l, err := d.create(in)
		if err != nil {
			return nil, err
		}
		L.Infof(dropApp, "%s made the link %q to %s, open until %s", who(s), l.Name, l.Folder, l.lastDay())
		out := d.view(r)
		out["made"] = l.ID
		return out, nil
	}))
	mux.HandleFunc("PUT /api/drop/links/{id}", browser(func(r *http.Request, s *Session) (any, error) {
		var in dropIn
		if readJSON(r, &in) != nil {
			return nil, bad
		}
		l, ok := d.store.link(r.PathValue("id"))
		if !ok {
			return nil, errDropNoLink
		}
		if in.Add && !l.Add {
			l.Add = true
			if err := d.canAdd(&l); err != nil {
				return nil, err
			}
		}
		if err := in.fill(&l, time.Now()); err != nil { // a password's slow hash: not while the store is locked
			return nil, err
		}
		if err := d.change(l.ID, func(x *dropLink) error {
			x.Name, x.Look, x.Add, x.Ends, x.MaxBytes, x.MaxFile, x.Pass, x.Seal = l.Name, l.Look, l.Add, l.Ends, l.MaxBytes, l.MaxFile, l.Pass, l.Seal
			return nil
		}); err != nil {
			return nil, err
		}
		L.Infof(dropApp, "%s changed the link %q", who(s), l.Name)
		return nil, nil
	}))
	mux.HandleFunc("POST /api/drop/links/{id}/end", browser(func(r *http.Request, s *Session) (any, error) {
		id, name := r.PathValue("id"), ""
		if err := d.change(id, func(l *dropLink) error {
			name = l.Name
			if l.open() {
				l.Ends = time.Now()
			}
			return nil
		}); err != nil {
			return nil, err
		}
		d.guest.dropUploads(func(u *dropUpload) bool { return u.Link == id })
		L.Infof(dropApp, "%s ended the link %q", who(s), name)
		return nil, nil
	}))
	mux.HandleFunc("DELETE /api/drop/links/{id}", browser(func(r *http.Request, s *Session) (any, error) {
		l, _ := d.store.link(r.PathValue("id"))
		if err := d.remove(r.PathValue("id")); err != nil {
			return nil, err
		}
		L.Infof(dropApp, "%s deleted the link %q; its folder stays", who(s), l.Name)
		return nil, nil
	}))
	mux.HandleFunc("GET /api/drop/links/{id}/added", browser(func(r *http.Request, s *Session) (any, error) {
		l, ok := d.store.link(r.PathValue("id"))
		if !ok {
			return nil, errDropNoLink
		}
		list := slices.Clone(l.Added)
		slices.Reverse(list)
		return map[string]any{"added": list, "files": l.Files}, nil
	}))
	mux.HandleFunc("GET /api/drop/links/{id}/qr", browser(func(r *http.Request, s *Session) (any, error) {
		l, ok := d.store.link(r.PathValue("id"))
		if !ok {
			return nil, errDropNoLink
		}
		q, err := qrMake(l.url(d.h.store.Get().Drop.Address))
		if err != nil {
			return nil, err
		}
		return map[string]any{"svg": string(qrSVG(q)), "png": "data:image/png;base64," + base64.StdEncoding.EncodeToString(qrPNGImage(q, 10))}, nil
	}))
}
