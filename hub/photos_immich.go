package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// What the photo folder asks of Immich, through Immich's own API: to look at the library when there
// are new photos, and for its copies of its database. The key is made in Immich by its administrator
// and may do nothing else.

// immichRights are the rights the key needs, as Immich lists them.
var immichRights = []string{"user.read", "library.read", "library.create", "library.update", "library.statistics", "maintenance", "backup.download"}

var immichHTTP = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type immichLib struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	OwnerID     string    `json:"ownerId"`
	Paths       []string  `json:"importPaths"`
	Assets      int       `json:"assetCount"`
	RefreshedAt time.Time `json:"refreshedAt"`
}

// immichMount is how Immich's container sees the library, asked from Unraid.
type immichMount struct {
	Container string `json:"container"`
	Path      string `json:"path"`
	Writable  bool   `json:"writable"`
}

// immichSeen is what the page shows of Immich, kept for a moment.
type immichSeen struct {
	at      time.Time
	Version string
	Err     string
	Libs    []immichLib
	Mount   *immichMount
	Unraid  bool // Unraid could be asked
}

func (p *Photos) sealKey() []byte {
	m := hmac.New(sha256.New, []byte(p.h.cfg.AppKey))
	m.Write([]byte("immich key"))
	return m.Sum(nil)
}

type immichErr struct {
	code int
	msg  string
}

func (e *immichErr) Error() string { return e.msg }

func immichAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return "", errors.New("that isn't an address: enter one like http://192.168.1.10:2283")
	}
	return u.Scheme + "://" + u.Host, nil // Immich always lives at the top
}

func immichDo(ctx context.Context, base, key, method, at string, body any) (*http.Response, error) {
	var in io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		in = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+"/api"+at, in)
	if err != nil {
		return nil, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, application/octet-stream")
	if key != "" {
		req.Header.Set("x-api-key", key)
	}
	res, err := immichHTTP.Do(req)
	if err != nil {
		return nil, &immichErr{0, "Immich doesn't answer at " + base}
	}
	if res.StatusCode/100 == 2 {
		return res, nil
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var j struct{ Message any }
	_ = json.Unmarshal(b, &j)
	said := clipLine(fmt.Sprint(cmp.Or[any](j.Message, "")), 200)
	switch {
	case res.StatusCode == 401:
		return nil, &immichErr{401, "Immich doesn't accept this key"}
	case res.StatusCode == 403:
		return nil, &immichErr{403, "The key may not do this in Immich" + map[bool]string{true: ": " + said}[said != ""] + ". It has to be made by Immich's administrator, with the rights listed here"}
	case res.StatusCode/100 == 3:
		return nil, &immichErr{res.StatusCode, "that address leads somewhere else: use Immich's address at home, like http://192.168.1.10:2283"}
	}
	return nil, &immichErr{res.StatusCode, fmt.Sprintf("Immich answered HTTP %d%s", res.StatusCode, map[bool]string{true: ": " + said}[said != ""])}
}

func immichJSON(ctx context.Context, base, key, method, at string, body, out any) error {
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	res, err := immichDo(ctx, base, key, method, at, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		return nil
	}
	if json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(out) != nil {
		return &immichErr{res.StatusCode, "that isn't Immich: it answered something else"}
	}
	return nil
}

func (p *Photos) key(st PhotosState) (string, error) {
	if st.URL == "" || st.Key == nil {
		return "", errors.New("connect Immich first")
	}
	b, err := sealOpen(p.sealKey(), []byte(photosService), *st.Key)
	if err != nil {
		return "", errors.New("RaidPilot can't read Immich's key any more: enter it again")
	}
	return string(b), nil
}

func (p *Photos) ask(ctx context.Context, method, at string, body, out any) error {
	st := p.state()
	key, err := p.key(st)
	if err != nil {
		return err
	}
	return immichJSON(ctx, st.URL, key, method, at, body, out)
}

// connect tries the address and the key, and keeps them when they work.
func (p *Photos) connect(ctx context.Context, address, key string) error {
	base, err := immichAddress(address)
	if err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		if key, err = p.key(p.state()); err != nil || p.state().URL != base {
			return errors.New("enter the API key from Immich")
		}
	}
	var v struct{ Major, Minor, Patch *int }
	if err := immichJSON(ctx, base, "", "GET", "/server/version", nil, &v); err != nil {
		return err
	}
	if v.Major == nil {
		return errors.New("that isn't Immich: it answered something else")
	}
	var me struct{ ID, Name string }
	if err := immichJSON(ctx, base, key, "GET", "/users/me", nil, &me); err != nil {
		return err
	}
	var libs []immichLib
	if err := immichJSON(ctx, base, key, "GET", "/libraries", nil, &libs); err != nil {
		return err
	}
	e, err := sealBox(p.sealKey(), []byte(photosService), []byte(key))
	if err != nil {
		return err
	}
	L.Secrets(key)
	p.forget()
	return p.h.store.Update(func(st *State) error {
		if st.Photos.URL != base {
			st.Photos.Library = ""
		}
		st.Photos.URL, st.Photos.Key, st.Photos.User = base, &e, me.ID
		return nil
	})
}

func (p *Photos) forget() {
	p.mu.Lock()
	p.im = immichSeen{}
	p.mu.Unlock()
}

// immich is what's known of Immich, asked again when it's older than a minute.
func (p *Photos) immich(ctx context.Context) immichSeen {
	p.mu.Lock()
	s := p.im
	p.mu.Unlock()
	if time.Since(s.at) < time.Minute {
		return s
	}
	s = immichSeen{at: time.Now()}
	st := p.state()
	if st.URL != "" {
		var v struct{ Major, Minor, Patch int }
		err := immichJSON(ctx, st.URL, "", "GET", "/server/version", nil, &v)
		if err == nil {
			s.Version = fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
			err = p.ask(ctx, "GET", "/libraries", nil, &s.Libs)
		}
		if l := p.library(s); err == nil && l != nil { // the list itself always says 0
			var n struct{ Total int }
			if p.ask(ctx, "GET", "/libraries/"+url.PathEscape(l.ID)+"/statistics", nil, &n) == nil {
				l.Assets = n.Total
			}
		}
		if err != nil {
			s.Err = err.Error()
		}
	}
	if st.Folder != "" {
		s.Mount, s.Unraid = p.mount(ctx)
	}
	p.mu.Lock()
	p.im = s
	p.mu.Unlock()
	return s
}

// hostPath is where a folder of the hub is on the server, for the settings of Immich's container.
func (p *Photos) hostPath(at string) string { return mounts(hostMountsFn()).toHost(at) }

// mount finds the library among the folders of Immich's container.
func (p *Photos) mount(ctx context.Context) (*immichMount, bool) {
	if p.h.guard == nil || p.h.guard.url == "" || p.h.guard.key == "" {
		return nil, false
	}
	ctx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	var res struct {
		Docker struct {
			Containers []struct {
				Names  []string
				Image  string
				Mounts []json.RawMessage
			}
		}
	}
	if err := p.h.unraidGQL(ctx, `query { docker { containers { names image mounts } } }`, nil, &res); err != nil {
		return nil, false
	}
	lib := p.hostPath(filepath.Join(p.base(), photoLib))
	if lib == "" {
		return nil, false
	}
	var best *immichMount
	most := 0
	for _, c := range res.Docker.Containers {
		if !strings.Contains(strings.ToLower(c.Image+" "+strings.Join(c.Names, " ")), "immich") {
			continue
		}
		for _, raw := range c.Mounts {
			var m struct {
				Source, Destination string
				RW                  bool
			}
			var s string
			if json.Unmarshal(raw, &s) == nil { // some versions send text
				raw = []byte(s)
			}
			if json.Unmarshal(raw, &m) != nil || m.Source == "" {
				continue
			}
			rest, in := under(path.Clean(m.Source), lib)
			if !in || len(m.Source) < most {
				continue
			}
			name := ""
			if len(c.Names) > 0 {
				name = strings.TrimPrefix(c.Names[0], "/")
			}
			most, best = len(m.Source), &immichMount{Container: name, Path: path.Join(m.Destination, rest), Writable: m.RW}
		}
	}
	return best, true
}

// library is the photo folder in Immich, when it has it.
func (p *Photos) library(s immichSeen) *immichLib {
	id := p.state().Library
	for i, l := range s.Libs {
		if l.ID == id && id != "" {
			return &s.Libs[i]
		}
	}
	return nil
}

// addLibrary makes the folder an external library in Immich, or finds the one that has it.
func (p *Photos) addLibrary(ctx context.Context, at string) error {
	at = strings.TrimSpace(at)
	if !strings.HasPrefix(at, "/") || path.Clean(at) == "/" {
		return errors.New("enter the folder's path inside Immich's container, like /mnt/photos")
	}
	at = path.Clean(at)
	st := p.state()
	var libs []immichLib
	if err := p.ask(ctx, "GET", "/libraries", nil, &libs); err != nil {
		return err
	}
	var lib *immichLib
	for i, l := range libs {
		if slices.Contains(l.Paths, at) {
			lib = &libs[i]
			break
		}
		if l.ID == st.Library {
			lib = &libs[i]
		}
	}
	if lib == nil {
		lib = &immichLib{}
		if err := p.ask(ctx, "POST", "/libraries", map[string]any{"ownerId": st.User, "name": "Photo folder"}, lib); err != nil {
			return err
		}
	}
	if err := p.h.store.Update(func(s *State) error { s.Photos.Library = lib.ID; return nil }); err != nil {
		return err
	}
	defer p.forget()
	if !slices.Contains(lib.Paths, at) {
		// Immich looks whether the folder is there before it takes it. Asking for that alone
		// (…/validate) takes a key that may do everything.
		change := map[string]any{"importPaths": append(slices.Clone(lib.Paths), at)}
		err := p.ask(ctx, "PATCH", "/libraries/"+url.PathEscape(lib.ID), change, nil)
		var e *immichErr
		if errors.As(err, &e) && (e.code == 404 || e.code == 405) { // before version 4
			err = p.ask(ctx, "PUT", "/libraries/"+url.PathEscape(lib.ID), change, nil)
		}
		if errors.As(err, &e) && e.code == 400 {
			if _, why, ok := strings.Cut(e.msg, "Invalid import path: "); ok {
				if why = " (" + why + ")"; strings.Contains(why, "ENOENT") {
					why = ""
				}
				return fmt.Errorf("Immich doesn't see a folder at %s%s. Add it to Immich's container first, as shown here, and try again", at, why)
			}
		}
		if err != nil {
			return err
		}
	}
	return p.scan(ctx)
}

// scan tells Immich to look at the library.
func (p *Photos) scan(ctx context.Context) error {
	id := p.state().Library
	if id == "" {
		return errors.New("Immich doesn't have the folder yet")
	}
	err := p.ask(ctx, "POST", "/libraries/"+url.PathEscape(id)+"/scan", nil, nil)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mem.ScanErr = ""
	if err != nil {
		p.mem.ScanErr = err.Error()
	} else {
		p.mem.Scanned = p.now()
		p.scanAt, p.first = time.Time{}, time.Time{}
	}
	p.saveLocked()
	return err
}

// tellImmich asks for a scan when it's time for one (addedLocked).
func (p *Photos) tellImmich(ctx context.Context) {
	st := p.state()
	if st.URL == "" || st.Library == "" {
		return
	}
	p.mu.Lock()
	if p.scanAt.IsZero() && p.mem.LastAdd.After(p.mem.Scanned) {
		p.scanAt = p.now()
	}
	due := !p.scanAt.IsZero() && !p.now().Before(p.scanAt)
	p.mu.Unlock()
	if !due {
		return
	}
	if err := p.scan(ctx); err != nil {
		p.mu.Lock()
		p.scanAt = p.now().Add(5 * time.Minute)
		p.mu.Unlock()
		L.Once("immich-scan:"+err.Error(), 6*time.Hour, "immich", "warn", "Immich wasn't told about new photos: %v", err)
	}
}

// ---------- Immich's database ----------

var immichDump = regexp.MustCompile(`^immich-db-backup-(\d{8}T\d{6})[A-Za-z0-9._-]*\.sql(?:\.gz)?$`)

const (
	immichDumps    = 7 // copies kept
	immichDumpMost = 64 << 30
)

// dump keeps the newest copies of Immich's database beside the photos. Immich makes one a day.
func (p *Photos) dump(ctx context.Context, now bool) error {
	st := p.state()
	if st.NoDump || st.URL == "" {
		return nil
	}
	p.mu.Lock()
	due := now || p.now().Sub(p.mem.Dumped) > 6*time.Hour
	p.mu.Unlock()
	if !due {
		return nil
	}
	name, err := p.fetchDump(ctx, st)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mem.Dumped, p.mem.DumpErr = p.now(), ""
	if err != nil {
		p.mem.DumpErr = err.Error()
		L.Once("immich-dump:"+err.Error(), 24*time.Hour, "immich", "warn", "no copy of Immich's database: %v", err)
	} else {
		p.mem.Dump = name
	}
	p.saveLocked()
	return err
}

func (p *Photos) fetchDump(ctx context.Context, st PhotosState) (string, error) {
	var l struct {
		Backups []struct {
			Filename string
			Filesize int64
		}
	}
	err := p.ask(ctx, "GET", "/admin/database-backups", nil, &l)
	var e *immichErr
	if errors.As(err, &e) && e.code == 404 {
		return "", errors.New("this version of Immich can't hand out copies of its database: update it to 2.5 or newer")
	}
	if err != nil {
		return "", err
	}
	name, when, size := "", "", int64(0)
	for _, b := range l.Backups {
		if m := immichDump.FindStringSubmatch(b.Filename); m != nil && m[1] > when {
			name, when, size = b.Filename, m[1], b.Filesize
		}
	}
	if name == "" {
		return "", errors.New("Immich has made no copy of its database yet. It makes one a day, by default at 2:00")
	}
	dir := filepath.Join(p.base(), photoDumps)
	at := filepath.Join(dir, name)
	var f *os.File
	have := false
	err = p.files(func() (err error) {
		if err = photoMkdir(dir); err != nil {
			return err
		}
		photoGuide(filepath.Join(dir, "Moving to another PC.txt"))
		if fi, err := os.Stat(at); err == nil && fi.Size() == size {
			have = true
			return nil
		}
		f, err = os.OpenFile(filepath.Join(dir, ".s71-photo-dump.part"), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o660)
		return err
	})
	if err != nil {
		return "", dropDiskError(err)
	}
	if have {
		return name, nil
	}
	defer f.Close()
	key, err := p.key(st)
	if err != nil {
		return "", err
	}
	ctx, stop := context.WithTimeout(ctx, time.Hour)
	defer stop()
	res, err := immichDo(ctx, st.URL, key, "GET", "/admin/database-backups/"+url.PathEscape(name), nil)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	n, err := io.Copy(f, io.LimitReader(res.Body, immichDumpMost))
	if err == nil && size > 0 && n != size {
		err = errors.New("the copy of Immich's database came only in part")
	}
	if err = cmp.Or(err, f.Sync()); err != nil {
		return "", err
	}
	return name, p.files(func() error {
		if err := os.Rename(f.Name(), at); err != nil {
			return err
		}
		return photoOldDumps(dir)
	})
}

// photoOldDumps keeps the newest copies. Anything with another name stays.
func photoOldDumps(dir string) error {
	des, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var mine []string
	for _, d := range des {
		if immichDump.MatchString(d.Name()) && d.Type().IsRegular() {
			mine = append(mine, d.Name())
		}
	}
	slices.SortFunc(mine, func(a, b string) int {
		return cmp.Compare(immichDump.FindStringSubmatch(b)[1], immichDump.FindStringSubmatch(a)[1])
	})
	for _, n := range mine[min(len(mine), immichDumps):] {
		if err := os.Remove(filepath.Join(dir, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

const photoGuideText = `Moving to another PC or server
==============================

Everything is in one folder: the one this "Immich backup" folder is in.

  Library         your photos, in dated folders
  Immich backup   copies of Immich's database: albums, faces, favourites, users

1. Copy the whole folder to the new machine, and check that nothing is missing.
2. Install Immich there, the same version or a newer one. The version is in the
   names of the files here: immich-db-backup-...-v4.0.1-...
3. Give Immich's container the folder "Library" at the SAME path it had before
   (for example /mnt/photos). With another path Immich takes every photo for a
   new one, and albums and faces are lost.
4. Open Immich. On its welcome page choose "Restore from backup", and pick the
   newest file from here.
5. When it's back, open Administration, External Libraries, and press Scan.

Photos that were uploaded to Immich itself, from its phone app for example, are
not in this folder. They are in Immich's own upload folder: copy that one too,
to the place of the new Immich's upload folder, before step 4.

RaidPilot wrote this file and keeps it up to date.
`

func photoGuide(at string) {
	if b, err := os.ReadFile(at); err == nil && string(b) == photoGuideText {
		return
	}
	_ = os.WriteFile(at, []byte(photoGuideText), 0o664)
}
