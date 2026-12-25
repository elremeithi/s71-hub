package main

// The photo folder: photos and videos dropped into one folder are sorted into dated ones, with the
// name of the place, for the official Immich to show as an external library. This file has the
// sorting, photos_read.go reads a photo, photos_towns.go names its town, photos_immich.go talks to
// Immich, photos_page.go is the page.
//
//	Photos/Drop here/       what comes in, from anywhere
//	Photos/Library/2026/2026-12-25 Dubai/IMG_1234.jpg
//	Photos/Needs a look/    no date in it, or not a photo
//	Photos/Copies/          exact copies, if they're kept
//	Photos/Immich backup/   copies of Immich's database, and how to move to another PC
//
// A photo is moved, never written to. Nothing is ever put over another file, and the only thing that
// is deleted is a file whose every byte is also in the library, looked at again right before.
//
// A file in the library stays where it is: Immich would take a moved one for a new photo and forget
// its albums and faces.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/unix"
)

const (
	photosService = "immich" // its service id

	photoDrop   = "Drop here"
	photoLib    = "Library"
	photoLook   = "Needs a look"
	photoCopies = "Copies"
	photoDumps  = "Immich backup"
)

// PhotosState is what the owner chose. Each choice is off in the way the tool starts out.
type PhotosState struct {
	Folder     string `json:"folder,omitempty"`     // in Shelf's files; empty until it's made
	NoYear     bool   `json:"noYear,omitempty"`     // no folder for each year
	NoPlace    bool   `json:"noPlace,omitempty"`    // no place in the folder's name
	NewNames   bool   `json:"newNames,omitempty"`   // "2026-12-25 13.05.11.jpg"
	Deletes    bool   `json:"deletes,omitempty"`    // Immich may delete files in the library
	NoTimeline bool   `json:"noTimeline,omitempty"` // don't look up where a photo without a place was taken
	NoSidecar  bool   `json:"noSidecar,omitempty"`  // don't tell Immich that place
	NoNameDate bool   `json:"noNameDate,omitempty"` // don't use the date in a file's name
	KeepCopies bool   `json:"keepCopies,omitempty"` // exact copies go to their own folder instead
	NoDump     bool   `json:"noDump,omitempty"`     // no copy of Immich's database

	URL     string        `json:"url,omitempty"` // Immich
	Key     *sealEnvelope `json:"key,omitempty"` // its API key, sealed with the hub's own key
	User    string        `json:"user,omitempty"`
	Library string        `json:"library,omitempty"` // the external library's id
}

// photoDone is one line of what was done lately.
type photoDone struct {
	At   int64  `json:"at"`
	Name string `json:"name"`
	To   string `json:"to,omitempty"`  // the folder in the library
	Kind string `json:"kind"`          // sorted, copy, look
	Why  string `json:"why,omitempty"` // for "Needs a look"
	How  string `json:"how,omitempty"` // where the date or place is from, when not from the photo itself
}

// photoMemory is kept in /config/immich/state.json.
type photoMemory struct {
	Recent  []photoDone       `json:"recent,omitempty"`
	Look    map[string]string `json:"look,omitempty"` // file in "Needs a look" -> why
	Sorted  int               `json:"sorted,omitempty"`
	Copies  int               `json:"copies,omitempty"`
	LastAdd time.Time         `json:"lastAdd,omitzero"` // when something was last put into the library
	Scanned time.Time         `json:"scanned,omitzero"` // when Immich was last told
	Dump    string            `json:"dump,omitempty"`   // the newest copy of its database
	Dumped  time.Time         `json:"dumped,omitzero"`  // when that was looked after
	DumpErr string            `json:"dumpErr,omitempty"`
	ScanErr string            `json:"scanErr,omitempty"`
}

type photoStamp struct {
	size, mtime, ctime int64
	seen               time.Time
}

type Photos struct {
	h      *Hub
	dir    string
	settle time.Duration // a file is left alone until it has been still for this long
	now    func() time.Time
	zone   *time.Location                                    // home's time zone (TZ)
	where  func(time.Time) (float64, float64, float64, bool) // the Timeline, replaced in tests
	wake   chan struct{}

	work  sync.Mutex // one round at a time
	seen  map[string]photoStamp
	towns *townList
	index *photoIndex

	mu     sync.Mutex
	mem    photoMemory
	doing  int // files done and to do in this round, for the page
	todo   int
	wait   int // files in "Drop here" at the last look
	err    string
	im     immichSeen
	scanAt time.Time // when to tell Immich, once it's quiet
	first  time.Time // the first new photo it doesn't know of
}

func newPhotos(h *Hub) *Photos {
	p := &Photos{h: h, dir: filepath.Join(h.cfg.ConfigDir, "immich"), settle: time.Minute, now: time.Now, zone: time.Local, wake: make(chan struct{}, 1), seen: map[string]photoStamp{}}
	p.where = func(t time.Time) (float64, float64, float64, bool) { return h.timeline.whereAt(t) }
	if b, err := os.ReadFile(filepath.Join(p.dir, "state.json")); err == nil {
		_ = json.Unmarshal(b, &p.mem)
	}
	if p.mem.Look == nil {
		p.mem.Look = map[string]string{}
	}
	return p
}

func (p *Photos) Enabled() bool { return p != nil && p.h.serviceOn(photosService) }

func (p *Photos) state() PhotosState { return p.h.store.Get().Photos }

// base is the tool's folder on the hub's disk, and what's in it.
func (p *Photos) base() string {
	return filepath.Join(filepath.Clean(shelfShare()), filepath.FromSlash(p.state().Folder))
}

func (p *Photos) saveLocked() {
	b, _ := json.Marshal(p.mem)
	if err := os.MkdirAll(p.dir, 0o700); err == nil {
		err = writeFileAtomic(filepath.Join(p.dir, "state.json"), b, 0o600)
		if err != nil {
			L.Once("immich-state", time.Hour, "immich", "error", "can't write what was sorted: %v", err)
		}
	}
}

// files runs fn with the file rights of PUID:PGID, like the apps that share these files.
func (p *Photos) files(fn func() error) error {
	return asFileUser(p.h.cfg.PUID, p.h.cfg.PGID, fn)
}

// Run looks into "Drop here" twice a minute. An empty folder costs next to nothing.
func (p *Photos) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		if p.Enabled() && p.state().Folder != "" {
			p.round()
			p.tellImmich(ctx)
			p.dump(ctx, false)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-p.wake:
		}
	}
}

func (p *Photos) nudge() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// ---------- the folder ----------

// make creates the folder and those in it. What's there already stays.
func (p *Photos) make(rel string) error {
	rel = strings.Trim(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if rel == "" || slices.Contains(strings.Split(filepath.ToSlash(rel), "/"), "..") {
		return errors.New("give the folder a name, like Photos")
	}
	rel = strings.Trim(path.Clean("/"+rel), "/")
	if rel == "" {
		return errors.New("give the folder a name, like Photos")
	}
	if err := p.h.drop.refused(rel); err != nil {
		return err
	}
	full, err := p.h.shelfDir(rel)
	if err != nil {
		return err
	}
	if err := p.files(func() error { return photoFolders(full) }); err != nil {
		return dropDiskError(err)
	}
	return p.h.store.Update(func(st *State) error { st.Photos.Folder = rel; return nil })
}

func photoFolders(base string) error {
	for _, d := range []string{"", photoDrop, photoLib, photoLook} {
		if err := photoMkdir(filepath.Join(base, d)); err != nil {
			return err
		}
	}
	return nil
}

// photoMkdir makes a folder that people on the network can use too, whatever the hub's umask is.
func photoMkdir(dir string) error {
	if fi, err := os.Stat(dir); err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("%s is a file, not a folder", filepath.Base(dir))
		}
		return nil
	}
	if up := filepath.Dir(dir); up != dir {
		if err := photoMkdir(up); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o775); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return os.Chmod(dir, 0o775)
}

// photoJunk are files that computers leave everywhere. They aren't photos and nobody wants to see them.
func photoJunk(name string) bool {
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~$") {
		return true
	}
	switch strings.ToLower(name) {
	case "thumbs.db", "desktop.ini", "ehthumbs.db", "@eadir":
		return true
	}
	e := strings.ToLower(filepath.Ext(name))
	return e == ".part" || e == ".crdownload" || e == ".tmp" || e == ".download" || e == ".partial"
}

type photoFile struct {
	path  string // on the disk
	rel   string // from "Drop here"
	size  int64
	ready bool
}

// look lists what's in "Drop here" and which of it has been still for long enough.
func (p *Photos) look(base string) ([]photoFile, error) {
	drop, now := filepath.Join(base, photoDrop), p.now()
	seen := map[string]photoStamp{}
	var out []photoFile
	err := filepath.WalkDir(drop, func(at string, d fs.DirEntry, err error) error {
		if err != nil {
			if at == drop {
				return err
			}
			return nil // gone meanwhile, or not for us to read
		}
		if at == drop {
			return nil
		}
		if d.IsDir() {
			if photoJunk(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if photoJunk(d.Name()) || !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(drop, at)
		s := photoStamp{size: fi.Size(), mtime: fi.ModTime().UnixNano(), seen: now}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			s.ctime = st.Ctim.Nano()
		}
		if old, ok := p.seen[rel]; ok && old.size == s.size && old.mtime == s.mtime && old.ctime == s.ctime {
			s.seen = old.seen
		}
		seen[rel] = s
		out = append(out, photoFile{path: at, rel: rel, size: s.size, ready: now.Sub(s.seen) >= p.settle})
		return nil
	})
	p.seen = seen
	return out, err
}

// photoStem is what belongs together: IMG_1.HEIC, IMG_1.MOV, IMG_1.AAE and IMG_1.HEIC.xmp.
func photoStem(rel string) string {
	dir, name := filepath.Split(rel)
	for range 4 {
		e := filepath.Ext(name)
		if before := strings.TrimSuffix(name, e); strings.HasPrefix(e, ".s") && !strings.Contains(e, "(") && (isPhoto(before) || isVideo(before)) {
			name = before // Google Photos: IMG_1.jpg.supplemental-metadata.json
			continue
		}
		if e == "" || e == name || !isPhoto(name) && !isVideo(name) && !slices.Contains([]string{".xmp", ".aae", ".json", ".thm", ".lrv"}, strings.ToLower(e)) {
			break
		}
		name = strings.TrimSuffix(name, e)
	}
	return dir + strings.ToLower(name)
}

// round sorts everything that's ready.
func (p *Photos) round() {
	p.work.Lock()
	defer p.work.Unlock()
	base := p.base()
	var all []photoFile
	err := p.files(func() (err error) {
		if fi, err := os.Stat(base); err != nil || !fi.IsDir() { // not made again: the disk may only be away
			return cmp.Or(err, errPhotosGone)
		}
		if err = photoFolders(base); err == nil {
			all, err = p.look(base)
		}
		return err
	})
	groups, order := map[string][]photoFile{}, []string{}
	if err == nil {
		for _, f := range all {
			k := photoStem(f.rel)
			if groups[k] == nil {
				order = append(order, k)
			}
			groups[k] = append(groups[k], f)
		}
		order = slices.DeleteFunc(order, func(k string) bool {
			return slices.ContainsFunc(groups[k], func(f photoFile) bool { return !f.ready })
		})
	}
	todo := 0
	for _, k := range order {
		todo += len(groups[k])
	}
	p.mu.Lock()
	p.wait, p.todo, p.doing = len(all), todo, 0
	p.mu.Unlock()
	if err == nil && len(order) > 0 {
		err = p.sort(base, order, groups)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.todo, p.doing, p.err = 0, 0, ""
	if errors.Is(err, fs.ErrNotExist) && !photoTaken(base) {
		err = errPhotosGone
	}
	if err != nil {
		p.err = dropDiskError(err).Error()
		L.Once("immich-sort:"+p.err, time.Hour, "immich", "error", "photo folder: %v", err)
	}
}

var errPhotosGone = errors.New("the photo folder isn't there any more")

func (p *Photos) sort(base string, order []string, groups map[string][]photoFile) error {
	towns, err := readTowns()
	if err != nil {
		return err
	}
	p.towns, p.index = towns, p.readIndex(base)
	defer func() { p.towns, p.index = nil, nil }() // some megabytes, for something that happens now and then
	st, sorted, last := p.state(), 0, error(nil)
	for _, k := range order {
		if !p.Enabled() {
			break
		}
		done, err := p.sortGroup(base, st, groups[k])
		p.mu.Lock()
		p.doing += len(groups[k])
		p.wait -= len(done)
		for _, d := range done {
			p.noteLocked(d)
			if d.Kind == "sorted" {
				sorted++
			}
		}
		if len(done) > 0 && p.mem.Sorted%50 == 0 {
			p.saveLocked()
		}
		p.mu.Unlock()
		if err != nil {
			last = err // the others may still go
			if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EROFS) {
				break
			}
		}
	}
	_ = p.files(func() error { photoTidy(filepath.Join(base, photoDrop)); return nil })
	p.index.save()
	p.mu.Lock()
	if sorted > 0 {
		p.addedLocked()
	}
	p.saveLocked()
	p.mu.Unlock()
	if sorted > 0 {
		L.Infof("immich", "sorted into the photo folder: %d", sorted)
	}
	return last
}

// addedLocked: Immich hears of new photos when it has been quiet for a minute, or after ten.
func (p *Photos) addedLocked() {
	now := p.now()
	if p.first.IsZero() {
		p.first = now
	}
	p.mem.LastAdd, p.scanAt = now, now.Add(time.Minute)
	if most := p.first.Add(10 * time.Minute); p.scanAt.After(most) {
		p.scanAt = most
	}
}

func (p *Photos) noteLocked(d photoDone) {
	d.At = p.now().UnixMilli()
	switch d.Kind {
	case "sorted":
		p.mem.Sorted++
	case "copy":
		p.mem.Copies++
	case "look":
		p.mem.Look[d.To] = d.Why
		d.To = ""
	}
	p.mem.Recent = append(p.mem.Recent, d)
	if n := len(p.mem.Recent) - 100; n > 0 {
		p.mem.Recent = slices.Delete(p.mem.Recent, 0, n)
	}
}

// photoTidy removes the empty folders inside those of "Drop here". The first ones stay: a phone or a
// PC may send its photos there.
func photoTidy(drop string) {
	var dirs []string
	_ = filepath.WalkDir(drop, func(at string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			if rel, _ := filepath.Rel(drop, at); strings.Contains(rel, string(filepath.Separator)) {
				dirs = append(dirs, at)
			}
		}
		return nil
	})
	slices.Reverse(dirs)
	for _, d := range dirs {
		_ = os.Remove(d) // only when it's empty
	}
}

// ---------- one photo and what belongs to it ----------

// sortGroup puts files that belong together into the library, side by side.
func (p *Photos) sortGroup(base string, st PhotosState, files []photoFile) (done []photoDone, err error) {
	media := []photoFile{}
	var rest []photoFile
	for _, f := range files {
		if isPhoto(f.path) || isVideo(f.path) {
			media = append(media, f)
		} else {
			rest = append(rest, f)
		}
	}
	// The photo says more than the short video that belongs to it.
	slices.SortStableFunc(media, func(a, b photoFile) int { return cmp.Compare(photoRank(a.path), photoRank(b.path)) })
	if len(media) == 0 {
		return p.toLook(base, rest, "This isn't a photo or a video.")
	}
	var all []photoFacts
	_ = p.files(func() error {
		for _, f := range media {
			x, _ := readPhoto(f.path)
			all = append(all, x)
		}
		return nil
	})
	// Cameras begin their numbers again: IMG_0001.MOV can be years younger than IMG_0001.JPG.
	for i := 1; i < len(media); i++ {
		if a, b := all[0].any(), all[i].any(); !a.IsZero() && !b.IsZero() && a.Sub(b).Abs() > 26*time.Hour {
			more, err := p.sortGroup(base, st, []photoFile{media[i]})
			if done = append(done, more...); err != nil {
				return done, err
			}
			media, all = slices.Delete(media, i, i+1), slices.Delete(all, i, i+1)
			i--
		}
	}
	facts, how := p.settleFacts(st, media, all, rest)
	var more []photoDone
	if facts.Wall.IsZero() {
		more, err = p.toLook(base, append(media, rest...), "There's no date in it, and none in its name.")
	} else {
		more, err = p.place(base, st, media, rest, facts, how)
	}
	return append(done, more...), err
}

// any is the time that's known, for a comparison by the day.
func (f photoFacts) any() time.Time {
	if f.Wall.IsZero() {
		return f.At
	}
	return f.Wall
}

func photoRank(name string) int {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".heic", ".heif", ".jpg", ".jpeg":
		return 0
	}
	if isPhoto(name) {
		return 1
	}
	return 2
}

// photoSpot is where a photo goes by.
type photoSpot struct {
	photoFacts
	Place   string
	Exact   bool // the spot is known, not only the town, and the photo itself doesn't have it
	Learned bool // the place is from the Timeline
	NoDay   bool // the photo itself doesn't have the day
}

// settleFacts works out when and where, from the photo, its companions, its name and the Timeline.
func (p *Photos) settleFacts(st PhotosState, media []photoFile, all []photoFacts, rest []photoFile) (photoSpot, string) {
	var s photoSpot
	how := []string{}
	for _, x := range all { // the first that knows
		if s.Wall.IsZero() && s.At.IsZero() {
			s.Wall, s.At, s.From = x.Wall, x.At, x.From
		}
		if !s.Placed && x.Placed {
			s.Lat, s.Lon, s.Placed = x.Lat, x.Lon, true
		}
	}
	s.NoDay = s.Wall.IsZero() && s.At.IsZero()
	if s.NoDay || !s.Placed {
		if x, ok := p.takeout(rest); ok { // Google Photos' own file beside an exported photo
			if s.NoDay {
				s.At = x.At
				how = append(how, "date from Google Photos")
			}
			if !s.Placed && x.Placed {
				s.Lat, s.Lon, s.Placed, s.Exact = x.Lat, x.Lon, true, true
			}
		}
	}
	if s.Wall.IsZero() && s.At.IsZero() && !st.NoNameDate {
		for _, f := range media {
			if x, ok := nameFacts(filepath.Base(f.path)); ok {
				s.Wall, s.At, s.From = x.Wall, x.At, x.From
				how = append(how, "date from its name")
				break
			}
		}
	}
	if s.Wall.IsZero() && s.At.IsZero() {
		return s, ""
	}
	zone := p.zone
	if s.Placed {
		if t, ok := p.towns.at(s.Lat, s.Lon); ok {
			s.Place, zone = cmp.Or(t.Town, t.Country), cmp.Or(t.Zone, zone)
		}
	} else if !st.NoTimeline && (s.From != "name" || hasClock(s)) && p.h.timeline.Enabled() {
		var away string
		s, zone, away = p.fromTimeline(s)
		if s.Learned {
			how = append(how, "place from the Timeline")
		} else if away != "" {
			s.Place = away
			how = append(how, "place from vacation mode")
		}
	}
	if s.Wall.IsZero() {
		s.Wall = asWall(s.At, zone)
	}
	return s, strings.Join(how, ", ")
}

func hasClock(s photoSpot) bool {
	return !s.At.IsZero() || s.Wall.Hour()+s.Wall.Minute()+s.Wall.Second() > 0
}

// fromTimeline looks up where you were. A camera without a zone says only what its clock showed, so
// the zone is that of the place it leads to, when the two agree.
func (p *Photos) fromTimeline(s photoSpot) (photoSpot, *time.Location, string) {
	const inTown, onSpot = 15_000, 300 // metres
	in := func(loc *time.Location) time.Time {
		if !s.At.IsZero() {
			return s.At
		}
		w := s.Wall
		return time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, loc)
	}
	zone, sure := p.zone, !s.At.IsZero()
	for range 2 {
		lat, lon, m, ok := p.where(in(zone))
		if !ok || m > inTown {
			break
		}
		t, ok := p.towns.at(lat, lon)
		if !ok {
			break
		}
		if t.Zone == nil || sure || sameClock(t.Zone, zone, in(zone)) {
			s.Lat, s.Lon, s.Learned, s.Exact = lat, lon, true, m <= onSpot && (sure || zone == p.zone)
			s.Place = cmp.Or(t.Town, t.Country)
			return s, cmp.Or(t.Zone, zone), ""
		}
		zone = t.Zone
	}
	place, cc := p.h.timeline.awayPlace(in(p.zone))
	return s, p.zone, cmp.Or(place, p.towns.countries[cc])
}

func sameClock(a, b *time.Location, t time.Time) bool {
	_, x := t.In(a).Zone()
	_, y := t.In(b).Zone()
	return x == y
}

// takeout reads the small file Google Photos puts beside each photo of an export.
func (p *Photos) takeout(rest []photoFile) (photoFacts, bool) {
	for _, f := range rest {
		if strings.ToLower(filepath.Ext(f.path)) != ".json" || f.size > 1<<20 {
			continue
		}
		var b []byte
		_ = p.files(func() (err error) { b, err = os.ReadFile(f.path); return err })
		var j struct {
			PhotoTakenTime struct {
				Timestamp string
			}
			GeoData struct{ Latitude, Longitude float64 }
		}
		if json.Unmarshal(b, &j) != nil {
			continue
		}
		s, _ := strconv.ParseInt(j.PhotoTakenTime.Timestamp, 10, 64)
		x := photoFacts{At: time.Unix(s, 0).UTC(), Lat: j.GeoData.Latitude, Lon: j.GeoData.Longitude}
		x.Placed = x.Lat != 0 || x.Lon != 0
		if s != 0 && goodDate(x.At) {
			return x, true
		}
	}
	return photoFacts{}, false
}

// photoFolder is the dated folder in the library: "2026/2026-12-25 Dubai".
func photoFolder(st PhotosState, s photoSpot) string {
	d := s.Wall.Format(time.DateOnly)
	if v := photoClean(s.Place); v != "" && !st.NoPlace {
		d += " " + v
	}
	if !st.NoYear {
		d = s.Wall.Format("2006") + "/" + d
	}
	return d
}

// photoClean makes a name that every computer takes as a folder's.
func photoClean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	return strings.Trim(s, " .")
}

// place moves a photo and what belongs to it into the library.
func (p *Photos) place(base string, st PhotosState, media, rest []photoFile, s photoSpot, how string) (done []photoDone, err error) {
	folder := photoFolder(st, s)
	dir := filepath.Join(base, photoLib, filepath.FromSlash(folder))
	err = p.files(func() error {
		// Exact copies of what's there already go first.
		left := media[:0:0]
		for _, f := range media {
			twin, err := p.index.twin(f)
			if err != nil {
				return err
			}
			if twin == "" {
				left = append(left, f)
				continue
			}
			if st.KeepCopies {
				err = photoMove(f.path, photoFree(filepath.Join(base, photoCopies, f.rel)))
			} else {
				err = os.Remove(f.path)
			}
			if err != nil {
				return err
			}
			done = append(done, photoDone{Name: f.rel, To: filepath.ToSlash(filepath.Dir(twin)), Kind: "copy"})
		}
		if len(left) == 0 { // notes that came with a copy: never deleted, as they may say something new
			for _, f := range rest {
				if err := photoMove(f.path, photoFree(filepath.Join(base, photoCopies, f.rel))); err != nil {
					return err
				}
				done = append(done, photoDone{Name: f.rel, Kind: "copy"})
			}
			return nil
		}
		if err := photoMkdir(dir); err != nil {
			return err
		}
		stem := ""
		if st.NewNames && hasClock(s) {
			stem = s.Wall.Format("2006-01-02 15.04.05")
		}
		all := append(left[:len(left):len(left)], rest...)
		to := photoNames(dir, all, stem)
		for i, f := range all {
			at := filepath.Join(dir, to[i])
			if photoTaken(at) { // two of them with one name
				at = photoFree(at)
			}
			if err := photoMove(f.path, at); err != nil {
				return err
			}
			if i < len(left) {
				p.index.add(at, f.size)
				if (s.Exact || s.NoDay) && !st.NoSidecar && !slices.ContainsFunc(to, func(v string) bool { return strings.EqualFold(filepath.Ext(v), ".xmp") }) {
					if err := photoSidecar(at, s, p.zone); err != nil {
						L.Once("immich-sidecar", time.Hour, "immich", "warn", "can't write the day and place beside a photo: %v", err)
					}
				}
			}
			done = append(done, photoDone{Name: f.rel, To: folder, Kind: "sorted", How: how})
		}
		return nil
	})
	return done, err
}

// photoNames gives files that belong together names that are free, with the same number for all of
// them: IMG_1 (2).HEIC and IMG_1 (2).MOV. An empty stem keeps their own.
func photoNames(dir string, all []photoFile, stem string) []string {
	old := strings.TrimSuffix(filepath.Base(all[0].path), filepath.Ext(all[0].path))
	stem = cmp.Or(stem, old)
	names := func(stem string) []string {
		out := make([]string, len(all))
		for i, f := range all {
			n := filepath.Base(f.path)
			if len(n) >= len(old) && strings.EqualFold(n[:len(old)], old) {
				n = stem + n[len(old):]
			}
			out[i] = n
		}
		return out
	}
	to := names(stem)
	for n := 2; slices.ContainsFunc(to, func(v string) bool { return photoTaken(filepath.Join(dir, v)) }); n++ {
		to = names(fmt.Sprintf("%s (%d)", stem, n))
	}
	return to
}

// toLook puts files that belong together aside for you to look at.
func (p *Photos) toLook(base string, files []photoFile, why string) (done []photoDone, err error) {
	dir := filepath.Join(base, photoLook)
	err = p.files(func() error {
		to := photoNames(dir, files, "")
		for i, f := range files {
			at := photoFree(filepath.Join(dir, to[i]))
			if err := photoMove(f.path, at); err != nil {
				return err
			}
			done = append(done, photoDone{Name: f.rel, To: filepath.Base(at), Kind: "look", Why: why})
		}
		return nil
	})
	return done, err
}

// ---------- files ----------

func photoTaken(at string) bool {
	_, err := os.Lstat(at)
	return err == nil
}

// photoFree is a path with nothing there yet: "beach (2).jpg".
func photoFree(at string) string {
	e := filepath.Ext(at)
	for out, n := at, 2; ; n++ {
		if !photoTaken(out) {
			return out
		}
		out = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(at, e), n, e)
	}
}

// photoMove moves a file to a place where nothing is yet. Its times stay.
func photoMove(from, to string) error {
	if err := photoMkdir(filepath.Dir(to)); err != nil {
		return err
	}
	if photoTaken(to) {
		return fmt.Errorf("%s is there already", filepath.Base(to))
	}
	err := photoRename(from, to)
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	// Another disk: a full copy under a hidden name, compared with the first, then the first goes.
	fi, err := os.Stat(from)
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(to), ".s71-photo-"+filepath.Base(to)+".part")
	if err := photoCopy(from, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chtimes(tmp, fi.ModTime(), fi.ModTime())
	if ok, err := photoSame(from, tmp); err != nil || !ok {
		_ = os.Remove(tmp)
		return cmp.Or(err, errors.New("a copy to the library's disk came out different"))
	}
	if err := photoRename(tmp, to); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Remove(from)
}

// photoRename never replaces a file, also not one that came a moment ago. Unraid's shares and some
// others don't know that kind of rename; there, photoMove has just looked.
func photoRename(from, to string) error {
	err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.ENOTSUP) {
		return os.Rename(from, to)
	}
	if err != nil {
		return &os.LinkError{Op: "move", Old: from, New: to, Err: err}
	}
	return nil
}

func photoCopy(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o664)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return cmp.Or(err, out.Sync(), out.Close())
}

// photoSame compares two files byte by byte.
func photoSame(a, b string) (bool, error) {
	x, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer x.Close()
	y, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer y.Close()
	one, two := make([]byte, 1<<20), make([]byte, 1<<20)
	for {
		n, e1 := io.ReadFull(x, one)
		m, e2 := io.ReadFull(y, two)
		if n != m || !bytes.Equal(one[:n], two[:m]) {
			return false, nil
		}
		end := func(e error) bool { return errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF) }
		switch {
		case end(e1) && end(e2):
			return true, nil
		case e1 != nil && !end(e1):
			return false, e1
		case e2 != nil && !end(e2):
			return false, e2
		case end(e1) || end(e2):
			return false, nil
		}
	}
}

// photoSidecar writes the day and the place that a photo itself doesn't have into a small file beside
// it, which Immich reads with it. Without the day, Immich goes by when the file was last changed.
func photoSidecar(photo string, s photoSpot, home *time.Location) error {
	deg := func(v float64, pos, neg string) string {
		if v < 0 {
			v, pos = -v, neg
		}
		return fmt.Sprintf("%d,%.6f%s", int(v), (v-float64(int(v)))*60, pos)
	}
	say := ""
	if s.NoDay {
		t, form := s.Wall, "2006-01-02T15:04:05"
		if !s.At.IsZero() {
			t, form = s.At.In(time.FixedZone("", int(s.Wall.Sub(s.At).Seconds()))), time.RFC3339
		} else if !hasClock(s) { // only the day is known: the file's time when that's the same day, or noon
			t = t.Add(12 * time.Hour)
			if fi, err := os.Stat(photo); err == nil && fi.ModTime().In(home).Format(time.DateOnly) == s.Wall.Format(time.DateOnly) {
				t, form = fi.ModTime().In(home), time.RFC3339
			}
		}
		say += "\n   <exif:DateTimeOriginal>" + t.Format(form) + "</exif:DateTimeOriginal>"
	}
	if s.Exact {
		say += "\n   <exif:GPSLatitude>" + deg(s.Lat, "N", "S") + "</exif:GPSLatitude>\n   <exif:GPSLongitude>" + deg(s.Lon, "E", "W") + "</exif:GPSLongitude>"
	}
	x := `<?xpacket begin="` + "\ufeff" + `" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/" x:xmptk="RaidPilot">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about="" xmlns:exif="http://ns.adobe.com/exif/1.0/">` + say + `
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>
`
	f, err := os.OpenFile(photo+".xmp", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o664)
	if err != nil {
		return err
	}
	_, err = f.WriteString(x)
	return cmp.Or(err, f.Close())
}

// ---------- what's in the library ----------

// photoIndex knows the size of every file in the library. Only files of the same size are compared,
// so nearly every photo costs no reading at all.
type photoIndex struct {
	file, lib string
	sizes     map[int64][]string
	more      []string // lines to add to the file
	whole     bool     // write all of it
}

const photoIndexAge = 24 * time.Hour

func (p *Photos) readIndex(base string) *photoIndex {
	x := &photoIndex{file: filepath.Join(p.dir, "library.tsv"), lib: filepath.Join(base, photoLib), sizes: map[int64][]string{}}
	if fi, err := os.Stat(x.file); err == nil && time.Since(fi.ModTime()) < photoIndexAge {
		if f, err := os.Open(x.file); err == nil {
			defer f.Close()
			sc := bufio.NewScanner(f)
			if sc.Scan() && sc.Text() == x.lib { // another folder has another list
				for sc.Scan() {
					if n, rel, ok := strings.Cut(sc.Text(), "\t"); ok {
						size, _ := strconv.ParseInt(n, 10, 64)
						x.sizes[size] = append(x.sizes[size], rel)
					}
				}
				return x
			}
		}
	}
	x.whole = true
	_ = p.files(func() error {
		return filepath.WalkDir(x.lib, func(at string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() && (isPhoto(at) || isVideo(at)) {
				if fi, err := d.Info(); err == nil {
					x.add(at, fi.Size())
				}
			}
			return nil
		})
	})
	return x
}

func (x *photoIndex) add(at string, size int64) {
	rel, err := filepath.Rel(x.lib, at)
	if err != nil || strings.ContainsAny(rel, "\n\t") {
		return
	}
	x.sizes[size] = append(x.sizes[size], rel)
	if !x.whole {
		x.more = append(x.more, strconv.FormatInt(size, 10)+"\t"+rel+"\n")
	}
}

// twin is a file in the library with exactly the same content, or "".
func (x *photoIndex) twin(f photoFile) (string, error) {
	for _, rel := range x.sizes[f.size] {
		ok, err := photoSame(f.path, filepath.Join(x.lib, rel))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
			continue // Immich or you took it away since
		}
		if err != nil {
			return "", err
		}
		if ok {
			return rel, nil
		}
	}
	return "", nil
}

func (x *photoIndex) save() {
	if x.whole {
		var b bytes.Buffer
		b.WriteString(x.lib + "\n")
		for size, l := range x.sizes {
			for _, rel := range l {
				fmt.Fprintf(&b, "%d\t%s\n", size, rel)
			}
		}
		if os.MkdirAll(filepath.Dir(x.file), 0o700) == nil {
			_ = writeFileAtomic(x.file, b.Bytes(), 0o600)
		}
		return
	}
	if len(x.more) == 0 {
		return
	}
	fi, err := os.Stat(x.file)
	if err != nil {
		return
	}
	if f, err := os.OpenFile(x.file, os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		_, _ = f.WriteString(strings.Join(x.more, ""))
		_ = f.Close()
		_ = os.Chtimes(x.file, fi.ModTime(), fi.ModTime()) // its age is that of the last whole look
	}
}
