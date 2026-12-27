package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yeka/zip"
	"raidpilot/transfer"
)

// Backups are standard ZIP64 files: no size limit, and any zip tool opens them (7-Zip, WinZip,
// Keka, `7z x`). With BACKUP_PASSWORD set every entry is AES-256 encrypted, except
// backup-info.json, which only says what the backup holds (no file names, no secrets).
//
//   backup-info.json         format, date, versions, which parts, sizes        (not encrypted)
//   manifest.json            every file: size, SHA-256, mode, owner, date       (encrypted)
//   README.txt               how to restore, also by hand
//   unraid/my-S71-Hub.xml    the container settings (Unraid's own file when the flash folder is mounted)
//   <part>/...               one folder per app: hub, raidpilot, shelf, syncking, fastdav, flowchat, dialdeck, arrdeck
//   shares/<app>/...         only when "include shares" is on
//
// Restoring reads every format version up to backupFormat; newer hubs keep reading older formats.

const backupFormat = 1

//go:embed unraid-template.xml
var unraidTemplate string

type Part struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Dir    string `json:"-"`
	App    string `json:"-"` // supervisor app to stop while copying ("" = none)
	Skip   []string
	Shares []string `json:"-"`
	// Big: large files, left out of full backups unless switched on. They are restored into the
	// folder as it is: what is there already stays, and isn't set aside.
	Big    bool `json:"-"`
	InFull bool `json:"-"`
	// Keep says which files go in, when Dir holds others too (rel is the path inside Dir).
	Keep func(rel string, fi os.FileInfo) bool `json:"-"`
	// Live, for an app that doesn't stop for its backup: copies it made of files that change while it
	// runs, by their names in Dir (Keep leaves those out), and what tidies them up.
	Live func() (map[string]string, func(), error) `json:"-"`
}

func (b *Backups) parts() []Part {
	cd := func(p string) string { return filepath.Join(b.h.cfg.ConfigDir, p) }
	ps := []Part{{ID: "hub", Name: "Hub", Dir: cd("hub"), Skip: []string{"sessions.json", "clip-images"}}}
	ps = append(ps, Part{ID: peoplePart, Name: "People (what everyone else keeps here)", Dir: cd("people"), Skip: []string{"clip-images", "feeds", "worker-status.json"}, Keep: keepPeople})
	for _, d := range b.h.apps.Defs() {
		if d.Config == "" { // the Syncking server: its settings are in the hub's
			continue
		}
		p := Part{ID: d.ID, Name: d.Name, Dir: d.Config, App: d.ID, Shares: d.Shares}
		if d.ID == calendarsApp {
			p.Skip = []string{"cache"}
		}
		if d.ID == vaultApp {
			p.Keep, p.Live = vaultKeep, b.h.vault.live
		}
		ps = append(ps, p)
	}
	ps = append(ps, Part{ID: "dialdeck", Name: "DialDeck", Dir: cd("dialdeck"), Skip: []string{"worker-status.json"}})
	ps = append(ps, Part{ID: "podcasts", Name: "Podcasts", Dir: cd("podcasts"), Skip: []string{"feeds"}})
	ps = append(ps, Part{ID: "links", Name: "Reader & Links", Dir: cd("links")})
	ps = append(ps, Part{ID: "timeline", Name: "Timeline (location history and places)", Dir: cd("timeline")})
	ps = append(ps, Part{ID: placesApp, Name: "Places (your list of locations, and their files)", Dir: cd(placesApp)})
	ps = append(ps, Part{ID: documentsApp, Name: "Documents (what RaidPilot knows about your papers; the files are in Shelf)", Dir: cd(documentsApp), Skip: dcLeaveOut})
	ps = append(ps, Part{ID: homenetApp, Name: "Home network (settings, devices, measurements)", Dir: cd(homenetApp)})
	ps = append(ps, Part{ID: dropApp, Name: "Drop (links for guests)", Dir: cd("drop"), Skip: []string{"uploads.json"}})
	ps = append(ps, Part{ID: apkCleaner, Name: "App cleaner (what it signs apps with)", Dir: cd(apkCleaner), Skip: []string{"work", "lists", "apps.json"}})
	ps = append(ps, Part{ID: "pctools", Name: "Tools: what's set up for PCs", Dir: cd("pctools")})
	ps = append(ps, Part{ID: "pctools-files", Name: "Tools: installer files for PCs", Dir: cd("pctools-files"), Big: true, InFull: b.h.pctools.filesInBackup()})
	ps = append(ps, Part{ID: "phoneapps", Name: "Tools: the list of your phones' apps", Dir: cd("phoneapps")})
	ps = append(ps, Part{ID: "office", Name: "Office (earlier versions of documents)", Dir: cd("office"), Skip: []string{"apps", "office-apps.tar.gz", "office-apps.tar.gz.installed"}})
	return append(ps, b.notesParts()...) // after Flowchat, whose settings say where they are (notes.go)
}

type FileRec struct {
	Path   string    `json:"path"`
	Type   string    `json:"type"` // file | dir | symlink
	Size   int64     `json:"size,omitempty"`
	SHA256 string    `json:"sha256,omitempty"`
	Mode   uint32    `json:"mode"`
	UID    int       `json:"uid"`
	GID    int       `json:"gid"`
	MTime  time.Time `json:"mtime"`
	Target string    `json:"target,omitempty"`
}

type BackupInfo struct {
	Format    int            `json:"format"`
	App       string         `json:"app"`
	Kind      string         `json:"kind"` // full | part
	Parts     []string       `json:"parts"`
	Shares    bool           `json:"shares"`
	Created   time.Time      `json:"created"`
	Version   string         `json:"hubVersion"`
	Encrypted bool           `json:"encrypted"`
	Files     int            `json:"files"`
	Bytes     int64          `json:"bytes"`
	PartBytes map[string]int `json:"-"`
}

type Manifest struct {
	BackupInfo
	Entries []FileRec `json:"entries"`
}

type Job struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"` // backup | restore
	What     string    `json:"what"`
	Phase    string    `json:"phase"`
	Done     int64     `json:"done"`
	Total    int64     `json:"total"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitempty"`
	Error    string    `json:"error,omitempty"`
	Result   string    `json:"result,omitempty"`
}

type Backups struct {
	h       *Hub
	mu      sync.Mutex
	job     *Job
	lastRun string // the scheduled run last started (see backupDue)

	// Folder sizes take a while on big libraries, so they are counted in the background and
	// the page shows the last count; infos are read once per zip.
	sizes   map[string]int64 // part id, and "shares"
	sizedAt time.Time
	sizing  bool
	infos   map[string]cachedInfo
}

type cachedInfo struct {
	mod  time.Time
	size int64
	info *BackupInfo
}

// countSizes counts the folder sizes again in the background, at most once a minute.
func (b *Backups) countSizes() {
	b.mu.Lock()
	if b.sizing || time.Since(b.sizedAt) < time.Minute {
		b.mu.Unlock()
		return
	}
	b.sizing = true
	b.mu.Unlock()
	go func() {
		out := map[string]int64{}
		var shares int64
		for _, p := range b.parts() {
			if p.App != "" && b.h.apps.Get(p.App).def.Locked {
				continue
			}
			out[p.ID], _ = dirSize(p.Dir, p.Skip, p.Keep)
			if fi, err := os.Stat(filepath.Join(p.Dir, "db.sqlite3")); p.Live != nil && err == nil {
				out[p.ID] += fi.Size()
			}
			for _, s := range p.Shares {
				n, _ := dirSize(s, shareSkip, nil)
				shares += n
			}
		}
		out["shares"] = shares
		b.mu.Lock()
		b.sizes, b.sizedAt, b.sizing = out, time.Now(), false
		b.mu.Unlock()
	}()
}

func newBackups(h *Hub) *Backups {
	_ = os.MkdirAll(h.cfg.BackupDir, 0o755)
	return &Backups{h: h}
}

var backupName = regexp.MustCompile(`^s71-hub-[a-z0-9-]+-\d{8}-\d{6}\.zip$`)
var uploadName = regexp.MustCompile(`^[A-Za-z0-9._ -]{1,120}\.zip$`)

func (b *Backups) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/backups", b.h.api(b.apiList))
	mux.HandleFunc("PUT /api/backups/settings", b.h.api(b.apiSettings))
	mux.HandleFunc("POST /api/backups", b.h.api(b.apiStart))
	mux.HandleFunc("GET /api/backups/file/{name}", b.h.api(b.apiDownload))
	mux.HandleFunc("DELETE /api/backups/file/{name}", b.h.api(b.apiDelete))
	mux.HandleFunc("POST /api/backups/upload", b.h.api(b.apiUpload))
	mux.HandleFunc("GET /api/backups/file/{name}/info", b.h.api(b.apiInfo))
	mux.HandleFunc("POST /api/restore", b.h.api(b.apiRestore))
}

type listed struct {
	Name     string      `json:"name"`
	Size     int64       `json:"size"`
	Modified time.Time   `json:"modified"`
	Info     *BackupInfo `json:"info,omitempty"`
}

func (b *Backups) list() []listed {
	des, _ := os.ReadDir(b.h.cfg.BackupDir)
	out := []listed{}
	for _, de := range des {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".zip") || strings.HasPrefix(de.Name(), ".") {
			continue
		}
		fi, err := de.Info()
		if err != nil {
			continue
		}
		l := listed{Name: de.Name(), Size: fi.Size(), Modified: fi.ModTime()}
		b.mu.Lock()
		c, ok := b.infos[de.Name()]
		b.mu.Unlock()
		if ok && c.mod.Equal(fi.ModTime()) && c.size == fi.Size() {
			l.Info = c.info
		} else {
			l.Info, _ = readInfo(filepath.Join(b.h.cfg.BackupDir, de.Name()))
			b.mu.Lock()
			if b.infos == nil {
				b.infos = map[string]cachedInfo{}
			}
			b.infos[de.Name()] = cachedInfo{fi.ModTime(), fi.Size(), l.Info}
			b.mu.Unlock()
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	return out
}

func readInfo(file string) (*BackupInfo, error) {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == "backup-info.json" {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			var bi BackupInfo
			if err := json.NewDecoder(io.LimitReader(rc, 1<<20)).Decode(&bi); err != nil {
				return nil, err
			}
			return &bi, nil
		}
	}
	return nil, errors.New("not a RaidPilot backup")
}

// lastJob is the last backup or restore since the hub started, or nil.
func (b *Backups) lastJob() *Job {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.job == nil {
		return nil
	}
	j := *b.job
	return &j
}

func (b *Backups) busy() bool { j := b.lastJob(); return j != nil && j.Finished.IsZero() }

func (b *Backups) apiList(w http.ResponseWriter, r *http.Request, _ *Session) {
	b.mu.Lock()
	var job *Job
	if b.job != nil {
		j := *b.job
		job = &j
	}
	sizes := b.sizes
	b.mu.Unlock()
	b.countSizes()
	list := b.list()
	size := func(id string) any { // null while the first count runs
		if n, ok := sizes[id]; ok {
			return n
		}
		return nil
	}
	parts := []map[string]any{}
	for _, p := range b.parts() {
		if p.App != "" && b.h.apps.Get(p.App).def.Locked {
			continue
		}
		var last *time.Time
		for _, l := range list {
			if l.Info != nil && slices.Contains(l.Info.Parts, p.ID) {
				t := l.Info.Created
				last = &t
				break
			}
		}
		name := p.Name
		if p.Big && !p.InFull {
			name += " (not in full backups)"
		}
		parts = append(parts, map[string]any{"id": p.ID, "name": name, "size": size(p.ID), "last": last})
	}
	writeJSON(w, 200, map[string]any{
		"settings": b.h.store.Get().Backup, "encrypted": b.h.cfg.BackupPassword != "", "dir": backupHostPath(b.h.cfg.BackupDir),
		"backups": list, "job": job, "parts": parts, "sharesBytes": size("shares"),
		"templateMounted": b.unraidTemplateFile() != "",
	})
}

// shareSkip is left out of a backup of the shared folders: what Shelf and FastDAV keep of deleted files.
var shareSkip = []string{".s71-trash"}

func dirSize(dir string, skip []string, keep func(string, os.FileInfo) bool) (int64, int) {
	var n int64
	var c int
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if slices.Contains(skip, fi.Name()) {
			return nil
		}
		if rel, _ := filepath.Rel(dir, p); keep != nil && !keep(rel, fi) {
			if fi.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if fi.Mode().IsRegular() {
			n += fi.Size()
		}
		c++
		return nil
	})
	return n, c
}

func (b *Backups) apiSettings(w http.ResponseWriter, r *http.Request, _ *Session) {
	var in BackupState
	if readJSON(r, &in) != nil {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	if _, err := time.Parse("15:04", in.At); err != nil {
		jsonErr(w, 400, errors.New("enter the time as HH:MM"))
		return
	}
	if in.Keep < 1 || in.Keep > 365 {
		jsonErr(w, 400, errors.New("keep between 1 and 365 backups"))
		return
	}
	switch in.Every {
	case "", "daily", "1h", "3h", "6h", "12h":
		in.Day = 0
	case "weekly":
		if in.Day < 0 || in.Day > 6 {
			jsonErr(w, 400, errors.New("pick a day of the week"))
			return
		}
	case "monthly":
		if in.Day < 1 || in.Day > 28 {
			jsonErr(w, 400, errors.New("pick a day of the month from 1 to 28"))
			return
		}
	default:
		jsonErr(w, 400, errors.New("how often: 1h, 3h, 6h, 12h, daily, weekly or monthly"))
		return
	}
	_ = b.h.store.Update(func(s *State) error { s.Backup = in; return nil })
	writeJSON(w, 200, map[string]any{"settings": in})
}

func (b *Backups) apiStart(w http.ResponseWriter, r *http.Request, _ *Session) {
	var in struct{ Part string }
	_ = readJSON(r, &in)
	job, err := b.start(in.Part)
	if err != nil {
		jsonErr(w, 409, err)
		return
	}
	writeJSON(w, 200, map[string]any{"job": job})
}

func (b *Backups) apiDownload(w http.ResponseWriter, r *http.Request, _ *Session) {
	name := r.PathValue("name")
	if !uploadName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Type", "application/zip")
	http.ServeFile(w, r, filepath.Join(b.h.cfg.BackupDir, name))
}

func (b *Backups) apiInfo(w http.ResponseWriter, r *http.Request, _ *Session) {
	name := r.PathValue("name")
	if !uploadName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	bi, err := readInfo(filepath.Join(b.h.cfg.BackupDir, name))
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	writeJSON(w, 200, bi)
}

func (b *Backups) apiDelete(w http.ResponseWriter, r *http.Request, _ *Session) {
	name := r.PathValue("name")
	if !uploadName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	if err := os.Remove(filepath.Join(b.h.cfg.BackupDir, name)); err != nil {
		jsonErr(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// apiUpload streams a zip from the browser into the backups folder (no size limit).
func (b *Backups) apiUpload(w http.ResponseWriter, r *http.Request, _ *Session) {
	name := filepath.Base(r.URL.Query().Get("name"))
	if !uploadName.MatchString(name) {
		jsonErr(w, 400, errors.New("the file must be a .zip with a plain name"))
		return
	}
	dst := filepath.Join(b.h.cfg.BackupDir, name)
	if _, err := os.Stat(dst); err == nil {
		dst = filepath.Join(b.h.cfg.BackupDir, strings.TrimSuffix(name, ".zip")+"-"+time.Now().Format("150405")+".zip")
	}
	tmp := dst + ".part"
	var err error
	if _, ok := transfer.Take(r, tmp); !ok {
		var f *os.File
		if f, err = os.Create(tmp); err != nil {
			jsonErr(w, 500, err)
			return
		}
		_, err = io.Copy(f, r.Body)
		f.Close()
	}
	if err != nil {
		os.Remove(tmp)
		jsonErr(w, 400, fmt.Errorf("upload stopped: %w", err))
		return
	}
	if _, err := readInfo(tmp); err != nil {
		os.Remove(tmp)
		jsonErr(w, 400, errors.New("this is not a RaidPilot backup"))
		return
	}
	b.ownBackup(tmp)
	_ = os.Rename(tmp, dst)
	writeJSON(w, 200, map[string]string{"name": filepath.Base(dst)})
}

// ---------- making a backup ----------

func (b *Backups) start(part string) (*Job, error) { return b.startBy(part, false) }

// startBy starts a backup. One that starts by itself and fails gives a notice: nobody is watching it.
func (b *Backups) startBy(part string, itself bool) (*Job, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.job != nil && b.job.Finished.IsZero() {
		return nil, errors.New("a backup or restore is already running")
	}
	parts := b.parts()
	var sel []Part
	kind := "full"
	if part == "" || part == "full" {
		for _, p := range parts {
			if (p.App == "" || !b.h.apps.Get(p.App).def.Locked) && (!p.Big || p.InFull) {
				sel = append(sel, p)
			}
		}
	} else {
		kind = "part"
		for _, p := range parts {
			if p.ID == part {
				sel = append(sel, p)
			}
		}
		if len(sel) == 0 {
			return nil, errors.New("unknown part")
		}
	}
	label := "full"
	if kind == "part" {
		label = part
	}
	j := &Job{ID: randHex(4), Kind: "backup", What: label, Phase: "Counting files", Started: time.Now()}
	b.job = j
	first := *j // the answer: j itself changes as it runs
	go func() {
		name, err := b.run(j, kind, sel)
		if label == vaultApp {
			b.h.vault.saved(name, err)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		j.Finished = time.Now()
		if err != nil {
			j.Error = err.Error()
			j.Phase = "Failed"
			log.Printf("backup failed: %v", err)
			if itself {
				b.h.notices.failed(map[string]string{"full": "of RaidPilot", vaultApp: "of Vaultwarden"}[label], err)
			}
			return
		}
		j.Phase, j.Result = "Done", name
		log.Printf("backup saved: %s", name)
	}()
	return &first, nil
}

func (b *Backups) setPhase(j *Job, p string) {
	b.mu.Lock()
	j.Phase = p
	b.mu.Unlock()
}

type progressWriter struct {
	b *Backups
	j *Job
}

func (p progressWriter) add(n int64) {
	p.b.mu.Lock()
	p.j.Done += n
	p.b.mu.Unlock()
}

func (b *Backups) run(j *Job, kind string, parts []Part) (string, error) {
	st := b.h.store.Get().Backup
	shares := kind == "full" && st.IncludeShares
	var total int64
	for _, p := range parts {
		n, _ := dirSize(p.Dir, p.Skip, p.Keep)
		total += n
		if shares {
			for _, s := range p.Shares {
				n, _ := dirSize(s, shareSkip, nil)
				total += n
			}
		}
	}
	b.mu.Lock()
	j.Total = total
	b.mu.Unlock()

	label := "full"
	if kind == "part" {
		label = parts[0].ID
	}
	name := fmt.Sprintf("s71-hub-%s-%s.zip", label, time.Now().Format("20060102-150405"))
	final := filepath.Join(b.h.cfg.BackupDir, name)
	tmpPath := filepath.Join(b.h.cfg.BackupDir, "."+name+".part")
	f, err := os.Create(tmpPath)
	if err != nil {
		return "", fmt.Errorf("cannot write to the backups folder: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmpPath)
		}
	}()
	zw := zip.NewWriter(f)
	pw := b.h.cfg.BackupPassword
	m := Manifest{BackupInfo: BackupInfo{Format: backupFormat, App: "s71-hub", Kind: kind, Shares: shares, Created: time.Now().UTC(), Version: version, Encrypted: pw != ""}}
	for _, p := range parts {
		m.Parts = append(m.Parts, p.ID)
	}
	prog := progressWriter{b, j}
	if b.h.notesFolder() != "" && kind == "full" {
		if _, err := b.h.notesDir(); err != nil {
			L.Warnf("backup", "the notes kept as files are not in this backup: %v", err)
		}
	}

	for _, p := range parts {
		stopped := false
		var live map[string]string
		if p.Live != nil {
			b.setPhase(j, "Copying "+p.Name)
			files, tidy, err := p.Live()
			if err != nil {
				return "", fmt.Errorf("%s: %w", p.Name, err)
			}
			defer tidy()
			live = files
		} else if p.App != "" && p.ID != "shelf" { // shelf's folder is a thumbnail cache: no need to stop it
			b.setPhase(j, "Pausing "+p.Name+" for a consistent copy")
			b.h.apps.Stop(p.App)
			stopped = true
		}
		if p.ID == "dialdeck" {
			davWrite.Lock()
		}
		resume := func() {}
		if p.ID == peoplePart && b.h.people != nil {
			b.setPhase(j, "Pausing "+p.Name+" for a consistent copy")
			resume = b.h.people.Pause()
		}
		b.setPhase(j, "Copying "+p.Name)
		err := addTree(zw, pw, p.Dir, p.ID, p.Skip, p.Keep, &m, prog)
		for name, file := range live {
			if err == nil {
				err = addFile(zw, pw, file, path.Join(p.ID, name), &m, prog)
			}
		}
		if p.ID == "dialdeck" {
			davWrite.Unlock()
		}
		resume()
		if stopped {
			b.h.apps.Start(p.App)
		}
		if err != nil {
			return "", fmt.Errorf("%s: %w", p.Name, err)
		}
		if shares {
			for _, s := range p.Shares {
				b.setPhase(j, "Copying the "+p.Name+" share")
				if err := addTree(zw, pw, s, "shares/"+p.ID, shareSkip, nil, &m, prog); err != nil {
					return "", fmt.Errorf("%s share: %w", p.Name, err)
				}
			}
		}
	}
	b.setPhase(j, "Writing the index")
	if kind == "full" {
		if err := addBytes(zw, pw, "unraid/my-S71-Hub.xml", []byte(b.unraidXML()), &m); err != nil {
			return "", err
		}
	}
	if err := addBytes(zw, pw, "README.txt", []byte(readmeText(m.BackupInfo)), &m); err != nil {
		return "", err
	}
	for _, e := range m.Entries {
		if e.Type == "file" {
			m.Files++
			m.Bytes += e.Size
		}
	}
	if err := addBytes(zw, pw, "manifest.json", mustJSON(m), nil); err != nil {
		return "", err
	}
	if err := addBytes(zw, "", "backup-info.json", mustJSON(m.BackupInfo), nil); err != nil {
		return "", err
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	f.Close()
	b.setPhase(j, "Checking the backup")
	if err := verifyZip(tmpPath, pw); err != nil {
		return "", fmt.Errorf("the new backup did not check out: %w", err)
	}
	b.ownBackup(tmpPath)
	if err := os.Rename(tmpPath, final); err != nil {
		return "", err
	}
	ok = true
	b.prune(label)
	return name, nil
}

var storedExt = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true, ".mp4": true, ".mkv": true,
	".mov": true, ".avi": true, ".webm": true, ".mp3": true, ".m4a": true, ".flac": true, ".zip": true, ".gz": true, ".7z": true, ".rar": true,
	".xz": true, ".zst": true, ".pack": true, ".bundle": true, ".enc": true, ".pdf": true}

func header(name string, pw string, method uint16) *zip.FileHeader {
	fh := &zip.FileHeader{Name: name, Method: method}
	if pw != "" {
		fh.SetPassword(pw)
		fh.SetEncryptionMethod(zip.AES256Encryption)
	}
	return fh
}

func addBytes(zw *zip.Writer, pw, name string, data []byte, m *Manifest) error {
	fh := header(name, pw, zip.Deflate)
	fh.SetModTime(time.Now())
	fh.SetMode(0o644)
	w, err := zw.CreateHeader(fh)
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if m != nil {
		s := sha256.Sum256(data)
		m.Entries = append(m.Entries, FileRec{Path: name, Type: "file", Size: int64(len(data)), SHA256: hex.EncodeToString(s[:]), Mode: 0o644, MTime: time.Now().UTC()})
	}
	return nil
}

func addTree(zw *zip.Writer, pw, root, prefix string, skip []string, keep func(string, os.FileInfo) bool, m *Manifest, prog progressWriter) error {
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil // vanished while copying
			}
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if slices.Contains(skip, fi.Name()) || strings.HasSuffix(fi.Name(), ".part") && strings.HasPrefix(fi.Name(), ".") || keep != nil && !keep(rel, fi) {
			if fi.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := path.Join(prefix, filepath.ToSlash(rel))
		rec := FileRec{Path: name, Mode: uint32(fi.Mode().Perm() | fi.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky)), MTime: fi.ModTime().UTC()}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			rec.UID, rec.GID = int(st.Uid), int(st.Gid)
		}
		switch {
		case fi.IsDir():
			rec.Type = "dir"
			// Folders hold no data; entry names are never encrypted in a zip anyway.
			fh := header(name+"/", "", zip.Store)
			fh.SetModTime(fi.ModTime())
			fh.SetMode(fi.Mode())
			if _, err := zw.CreateHeader(fh); err != nil {
				return err
			}
		case fi.Mode()&os.ModeSymlink != 0:
			t, err := os.Readlink(p)
			if err != nil {
				return err
			}
			rec.Type, rec.Target = "symlink", t
			fh := header(name, pw, zip.Store)
			fh.SetModTime(fi.ModTime())
			fh.SetMode(fi.Mode())
			w, err := zw.CreateHeader(fh)
			if err != nil {
				return err
			}
			if _, err := io.WriteString(w, t); err != nil {
				return err
			}
		case fi.Mode().IsRegular():
			rec.Type = "file"
			src, err := os.Open(p)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return nil
				}
				return err
			}
			method := zip.Deflate
			if storedExt[strings.ToLower(filepath.Ext(p))] {
				method = zip.Store
			}
			epw := pw
			if fi.Size() == 0 {
				epw = "" // nothing to protect, and AES entries need content to authenticate
			}
			fh := header(name, epw, method)
			fh.SetModTime(fi.ModTime())
			fh.SetMode(fi.Mode())
			w, err := zw.CreateHeader(fh)
			if err != nil {
				src.Close()
				return err
			}
			hs := sha256.New()
			n, err := io.Copy(io.MultiWriter(w, hs, countFn(prog.add)), src)
			src.Close()
			if err != nil {
				return err
			}
			rec.Size, rec.SHA256 = n, hex.EncodeToString(hs.Sum(nil))
		default:
			return nil // sockets, devices, pipes
		}
		m.Entries = append(m.Entries, rec)
		return nil
	})
}

// addFile adds one file under another name.
func addFile(zw *zip.Writer, pw, file, name string, m *Manifest, prog progressWriter) error {
	return addTree(zw, pw, file, name, nil, nil, m, prog)
}

type countFn func(int64)

func (c countFn) Write(p []byte) (int, error) { c(int64(len(p))); return len(p), nil }

// verifyZip opens the finished file and reads every entry through, which checks the zip structure,
// each CRC and, when encrypted, each AES authentication code.
func verifyZip(file, pw string) error {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.IsEncrypted() {
			f.SetPassword(pw)
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		_, err = io.Copy(io.Discard, rc)
		rc.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	return nil
}

func (b *Backups) prune(label string) {
	keep := b.h.store.Get().Backup.Keep
	if keep < 1 {
		keep = 7
	}
	var mine []listed
	for _, l := range b.list() {
		if backupName.MatchString(l.Name) && strings.HasPrefix(l.Name, "s71-hub-"+label+"-") {
			mine = append(mine, l)
		}
	}
	if label == vaultApp { // it has a schedule of its own
		b.h.vault.mu.Lock()
		before := b.h.vault.last.Before
		b.h.vault.mu.Unlock()
		mine = slices.DeleteFunc(mine, func(l listed) bool { return l.Name == before })
		for _, l := range vaultSpare(mine, b.h.vault.conf().Backup, time.Now()) {
			_ = os.Remove(filepath.Join(b.h.cfg.BackupDir, l.Name))
			log.Printf("removed old backup %s", l.Name)
		}
		return
	}
	for i := keep; i < len(mine); i++ {
		_ = os.Remove(filepath.Join(b.h.cfg.BackupDir, mine[i].Name))
		log.Printf("removed old backup %s", mine[i].Name)
	}
}

// backupDue says which run of the schedule is due at now: its key (so each runs once) and
// whether it's due. A run is skipped if the hub was off when it was due, past a grace time.
func backupDue(st BackupState, now time.Time) (key string, due bool) {
	at, err := time.ParseInLocation("15:04", st.At, now.Location())
	if err != nil {
		return "", false
	}
	start := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
	grace := 2 * time.Hour
	switch st.Every {
	case "1h", "3h", "6h", "12h":
		n := map[string]int{"1h": 1, "3h": 3, "6h": 6, "12h": 12}[st.Every]
		grace = min(grace, time.Duration(n)*time.Hour/2)
		// the latest slot at or before now: At's time, then every n hours, through the day
		if now.Before(start) {
			start = start.Add(-24 * time.Hour)
		}
		steps := int(now.Sub(start) / (time.Duration(n) * time.Hour))
		start = start.Add(time.Duration(steps*n) * time.Hour)
	case "weekly":
		if int(now.Weekday()) != st.Day {
			return "", false
		}
	case "monthly":
		if now.Day() != st.Day {
			return "", false
		}
	}
	if now.Before(start) || now.Sub(start) > grace {
		return "", false
	}
	return start.Format("2006-01-02T15:04"), true
}

func (b *Backups) scheduler() {
	for range time.Tick(30 * time.Second) {
		b.tick(time.Now())
		b.h.vault.tick(time.Now()) // after the full one, which has the vault too
	}
}

// tick makes the full backup when it's due. While another job runs, such as the vault's own
// backup, it waits for the next tick.
func (b *Backups) tick(now time.Time) {
	st := b.h.store.Get().Backup
	if !st.Nightly || b.busy() {
		return
	}
	key, due := backupDue(st, now)
	if !due || key == b.lastRun {
		return
	}
	b.lastRun = key
	if _, err := b.startBy("full", true); err != nil {
		log.Printf("scheduled backup: %v", err)
		b.h.notices.failed("of RaidPilot", err)
	}
}

// ---------- Unraid template ----------

// unraidTemplateFile finds Unraid's own saved template for this container, when the flash
// drive's templates-user folder is mounted at /unraid-templates.
func (b *Backups) unraidTemplateFile() string {
	dir := env("UNRAID_TEMPLATES_DIR", "/unraid-templates")
	des, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, de := range des {
		n := strings.ToLower(de.Name())
		if strings.HasPrefix(n, "my-") && strings.HasSuffix(n, ".xml") && strings.Contains(strings.ReplaceAll(n, "-", ""), "s71hub") {
			return filepath.Join(dir, de.Name())
		}
	}
	return ""
}

var configTag = regexp.MustCompile(`(<Config [^>]*Target="([^"]+)"[^>]*Type="(Variable|Path|Port)"[^>]*>)([^<]*)(</Config>)`)

func (b *Backups) unraidXML() string {
	if f := b.unraidTemplateFile(); f != "" {
		if data, err := os.ReadFile(f); err == nil {
			return string(data)
		}
	}
	// Not mounted: fill the shipped template with this container's values. Folders on the
	// server are read from the container's mounts; ports keep their defaults.
	mounts := hostMounts()
	return configTag.ReplaceAllStringFunc(unraidTemplate, func(s string) string {
		g := configTag.FindStringSubmatch(s)
		target, typ := g[2], g[3]
		switch typ {
		case "Variable":
			if v, ok := os.LookupEnv(target); ok {
				return g[1] + xmlEscape(v) + g[5]
			}
		case "Path":
			if h, ok := mounts[target]; ok {
				return g[1] + xmlEscape(h) + g[5]
			}
		}
		return s
	})
}

func xmlEscape(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch r {
		case '<':
			sb.WriteString("&lt;")
		case '>':
			sb.WriteString("&gt;")
		case '&':
			sb.WriteString("&amp;")
		case '"':
			sb.WriteString("&quot;")
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// hostMounts guesses the server-side folder of each container mount from /proc/self/mountinfo.
// Unraid's user shares are one FUSE file system (shfs) at /mnt/user, so its root field is the
// path under /mnt/user.
func hostMounts() map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		root, mnt := unescapeMount(f[3]), unescapeMount(f[4])
		sep := slices.Index(f, "-")
		if sep < 0 || sep+2 >= len(f) {
			continue
		}
		fstype, src := f[sep+1], f[sep+2]
		switch {
		case strings.HasPrefix(fstype, "fuse.shfs") || src == "shfs":
			out[mnt] = path.Join("/mnt/user", root)
		case strings.HasPrefix(src, "/dev/") && !strings.HasPrefix(root, "/var/lib/docker"):
			out[mnt] = root
		}
	}
	return out
}

func unescapeMount(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

func readmeText(bi BackupInfo) string {
	enc := "No: open it with any zip tool."
	if bi.Encrypted {
		enc = "Yes, AES-256. Open it with the backup password (BACKUP_PASSWORD in the container settings) in 7-Zip, WinZip, Keka or `7z x`. The built-in zip support of Windows and macOS cannot open AES-encrypted zips."
	}
	return fmt.Sprintf(`RaidPilot backup
==============

Made:        %s (UTC)
Hub version: %s
Contains:    %s
Shares:      %v
Encrypted:   %s

Restore on a new Unraid server
------------------------------
1. Copy this zip to the new server, for example to /mnt/user/backups/s71-hub.
2. Copy unraid/my-S71-Hub.xml from the zip to the flash drive:
   /boot/config/plugins/dockerMan/templates-user/my-S71-Hub.xml
   (in a full backup). Then Docker > Add Container > Template: S71-Hub.
   Every container setting comes back. Check the folders and ports, then Apply.
3. Open the hub, sign in, open Backup & restore, and pick this backup under "Restore".
   You can restore everything or chosen apps.

Restore by hand (no hub)
------------------------
Each folder in the zip is one app's folder inside the hub's AppData folder
(/mnt/user/appdata/s71-hub/<folder>). Stop the container, copy the folders back,
then start it. manifest.json lists every file with its SHA-256, permissions,
owner and date; shares/<app>/ holds the shares when they were included.
`, bi.Created.Format("2006-01-02 15:04"), bi.Version, strings.Join(bi.Parts, ", "), bi.Shares, enc)
}

// ---------- restore ----------

func (b *Backups) apiRestore(w http.ResponseWriter, r *http.Request, s *Session) {
	var in struct {
		Name     string
		Password string
		Parts    []string
		Shares   bool
	}
	if readJSON(r, &in) != nil || !uploadName.MatchString(in.Name) {
		jsonErr(w, 400, errors.New("pick a backup"))
		return
	}
	file := filepath.Join(b.h.cfg.BackupDir, in.Name)
	pw := in.Password
	if pw == "" {
		pw = b.h.cfg.BackupPassword
	}
	m, err := readManifest(file, pw)
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	if m.Format > backupFormat {
		jsonErr(w, 400, fmt.Errorf("this backup was made by a newer hub (format %d). Update the hub first", m.Format))
		return
	}
	parts := in.Parts
	if len(parts) == 0 {
		parts = m.Parts
	}
	for _, p := range parts {
		if !slices.Contains(m.Parts, p) {
			jsonErr(w, 400, fmt.Errorf("the backup has no %s", p))
			return
		}
	}
	if !b.h.pctools.mayRestore(w, s, parts) {
		return
	}
	b.mu.Lock()
	if b.job != nil && b.job.Finished.IsZero() {
		b.mu.Unlock()
		jsonErr(w, 409, errors.New("a backup or restore is already running"))
		return
	}
	j := &Job{ID: randHex(4), Kind: "restore", What: in.Name, Phase: "Starting", Started: time.Now()}
	for _, e := range m.Entries {
		if e.Type == "file" {
			j.Total += e.Size
		}
	}
	b.job = j
	first := *j // the answer: j itself changes as it runs
	b.mu.Unlock()
	go func() {
		err := b.restore(j, file, pw, m, parts, in.Shares && m.Shares)
		b.mu.Lock()
		defer b.mu.Unlock()
		j.Finished = time.Now()
		if err != nil {
			j.Error, j.Phase = err.Error(), "Failed"
			log.Printf("restore failed: %v", err)
			return
		}
		j.Phase, j.Result = "Done", strings.Join(parts, ", ")
	}()
	writeJSON(w, 200, map[string]any{"job": first})
}

func readManifest(file, pw string) (*Manifest, error) {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != "manifest.json" {
			continue
		}
		if f.IsEncrypted() {
			if pw == "" {
				return nil, errors.New("this backup is encrypted: enter its password")
			}
			f.SetPassword(pw)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, errors.New("wrong backup password, or the file is damaged")
		}
		defer rc.Close()
		var m Manifest
		if err := json.NewDecoder(rc).Decode(&m); err != nil {
			return nil, errors.New("wrong backup password, or the file is damaged")
		}
		return &m, nil
	}
	return nil, errors.New("this is not a RaidPilot backup")
}

func (b *Backups) restore(j *Job, file, pw string, m *Manifest, parts []string, shares bool) error {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer zr.Close()
	byName := map[string]*zip.File{}
	for _, f := range zr.File {
		byName[strings.TrimSuffix(f.Name, "/")] = f
	}
	allParts := map[string]Part{}
	for _, p := range b.parts() {
		allParts[p.ID] = p
	}
	stamp := time.Now().Format("20060102-150405")
	prog := progressWriter{b, j}
	joinPlaces := false
	for _, id := range parts {
		if id == notesPart { // into Shelf's files, where Flowchat's settings say
			b.setPhase(j, "Restoring the notes kept as files")
			if err := b.restoreNotes(byName, m, pw, prog); err != nil {
				return fmt.Errorf("notes as files: %w", err)
			}
			continue
		}
		p, ok := allParts[id]
		if !ok {
			continue // a part this hub no longer has
		}
		if p.App != "" {
			b.setPhase(j, "Stopping "+p.Name)
			b.h.apps.Stop(p.App)
		}
		if id == "dialdeck" {
			b.h.dialdeck.StopWorker()
		}
		if id == peoplePart {
			b.h.people.Close()
			defer b.h.people.Apply() // also when the restore fails
		}
		if id == dropApp {
			b.h.drop.pause()
			defer b.h.drop.reload() // also when the restore fails
		}
		b.setPhase(j, "Restoring "+p.Name)
		// keep the current folder, in case the restore is not what was wanted
		aside := filepath.Join(b.h.cfg.ConfigDir, ".before-restore-"+stamp, id)
		if _, err := os.Stat(p.Dir); err == nil && !p.Big {
			_ = os.MkdirAll(filepath.Dir(aside), 0o700)
			if err := os.Rename(p.Dir, aside); err != nil {
				return fmt.Errorf("could not set the current %s folder aside: %w", p.Name, err)
			}
		}
		if err := extract(byName, m.Entries, id, p.Dir, pw, prog); err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		if id == "hub" {
			if err := b.h.reloadState(); err != nil {
				return err
			}
			b.h.syncServer.Apply()
			b.h.calendars.Apply()
			b.h.drop.Apply()
			b.h.people.Apply()
		}
		if id == peoplePart {
			b.h.people.Apply()
		}
		if id == "podcasts" {
			b.h.podcasts.reload()
		}
		if id == "links" {
			b.h.links.reload()
		}
		if id == "timeline" {
			b.h.timeline.reload()
			joinPlaces = true
		}
		if id == placesApp {
			b.h.places.reload()
			joinPlaces = true
		}
		if id == documentsApp {
			b.h.documents.reload()
		}
		if id == homenetApp {
			b.h.homenet.reload()
		}
		if id == apkCleaner {
			b.h.apk.reload()
		}
		if id == "pctools" {
			b.h.pctools.reload()
		}
		if id == "phoneapps" {
			b.h.phoneApps.reload()
		}
		if shares {
			for _, s := range p.Shares {
				b.setPhase(j, "Restoring the "+p.Name+" share")
				if err := extract(byName, m.Entries, "shares/"+id, s, pw, prog); err != nil {
					return fmt.Errorf("%s share: %w", p.Name, err)
				}
			}
		}
		if id == vaultApp {
			b.h.vault.reload() // its settings came with it: it's switched on again, at the same address
		}
		if p.App != "" {
			b.h.apps.Start(p.App)
		}
		if id == "dialdeck" || id == "hub" {
			b.h.dialdeck.RestartWorker()
		}
	}
	if joinPlaces { // once both are back, or what was deleted since would come from the other one
		b.h.places.join()
	}
	return nil
}

// extract writes the entries under prefix/ to dest, checking each file's SHA-256 and restoring
// permissions, owner and dates.
func extract(byName map[string]*zip.File, entries []FileRec, prefix, dest string, pw string, prog progressWriter) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	var dirs []FileRec
	for _, e := range entries {
		if e.Path != prefix && !strings.HasPrefix(e.Path, prefix+"/") {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(e.Path, prefix), "/")
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if !strings.HasPrefix(target, filepath.Clean(dest)) {
			return fmt.Errorf("unsafe path in backup: %s", e.Path)
		}
		switch e.Type {
		case "dir":
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			dirs = append(dirs, e)
			continue
		case "symlink":
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			_ = os.Remove(target)
			if err := os.Symlink(e.Target, target); err != nil {
				return err
			}
			_ = os.Lchown(target, e.UID, e.GID)
			continue
		}
		zf := byName[e.Path]
		if zf == nil {
			return fmt.Errorf("missing from the zip: %s", e.Path)
		}
		if zf.IsEncrypted() {
			zf.SetPassword(pw)
		}
		rc, err := zf.Open()
		if err != nil {
			return fmt.Errorf("%s: %w", e.Path, err)
		}
		_ = os.MkdirAll(filepath.Dir(target), 0o755)
		tmp := target + ".restore-tmp"
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			rc.Close()
			return err
		}
		hs := sha256.New()
		_, err = io.Copy(io.MultiWriter(out, hs, countFn(prog.add)), rc)
		rc.Close()
		out.Close()
		if err != nil {
			os.Remove(tmp)
			return fmt.Errorf("%s: %w", e.Path, err)
		}
		if got := hex.EncodeToString(hs.Sum(nil)); e.SHA256 != "" && got != e.SHA256 {
			os.Remove(tmp)
			return fmt.Errorf("%s: checksum does not match, the backup is damaged", e.Path)
		}
		if err := os.Rename(tmp, target); err != nil {
			return err
		}
		_ = os.Chown(target, e.UID, e.GID)
		_ = os.Chmod(target, os.FileMode(e.Mode)&os.ModePerm|modeBits(e.Mode))
		_ = os.Chtimes(target, e.MTime, e.MTime)
	}
	// directories last, deepest first, so their dates are not changed by the files written into them
	for i := len(dirs) - 1; i >= 0; i-- {
		e := dirs[i]
		rel := strings.TrimPrefix(strings.TrimPrefix(e.Path, prefix), "/")
		target := filepath.Join(dest, filepath.FromSlash(rel))
		_ = os.Chown(target, e.UID, e.GID)
		_ = os.Chmod(target, os.FileMode(e.Mode)&os.ModePerm|modeBits(e.Mode))
		_ = os.Chtimes(target, e.MTime, e.MTime)
	}
	return nil
}

func modeBits(m uint32) os.FileMode {
	return os.FileMode(m) & (os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
}

func (h *Hub) reloadState() error {
	st, err := openStore(h.store.path)
	if err != nil {
		return err
	}
	h.store.mu.Lock()
	h.store.s = st.s
	h.store.mu.Unlock()
	return nil
}

// ownBackup gives a backup file to PUID:PGID, readable by the group (Unraid's "users"), so it can
// be copied off over SMB, and not by everyone (without BACKUP_PASSWORD it holds passwords).
func (b *Backups) ownBackup(p string) {
	_ = os.Chown(p, b.h.cfg.PUID, b.h.cfg.PGID)
	_ = os.Chmod(p, 0o660)
}
