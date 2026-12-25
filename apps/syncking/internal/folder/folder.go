// Package folder is the per-folder sync engine: scanning, index management,
// pulling blocks from peers, conflict resolution, versioning (Archive),
// selective sync placeholders and encrypted (zero-knowledge) storage.
package folder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"

	"syncking/internal/config"
	"syncking/internal/db"
	"syncking/internal/ignore"
	"syncking/internal/proto"
	"syncking/internal/secret"
)

const (
	MetaDir        = ".syncking"
	PlaceholderExt = ".synckp"
	pullWorkers    = 4
	blockTimeout   = 60 * time.Second
	retryInterval  = 15 * time.Second

	// hubTrash is where RaidPilot's Shelf and FastDAV keep what was deleted from a share. If the
	// synced folder is a whole share, it is inside, and must not be sent to the other devices.
	hubTrash = ".s71-trash"
)

var ErrNotFound = errors.New("block not available")

// Net is implemented by the node/connection layer.
type Net interface {
	Broadcast(fid string, recs []*proto.Record)
	Request(ctx context.Context, dev, fid, block string) ([]byte, error)
	PeersFor(fid string) []string
}

type Events interface {
	Event(typ, fid, path, dev, msg string)
}

type LocalState struct {
	Path        string `json:"p"`
	Dir         bool   `json:"d,omitempty"`
	Size        int64  `json:"s"`
	MTime       int64  `json:"m"`
	Mode        uint32 `json:"o"`
	Placeholder bool   `json:"ph,omitempty"`
	Modified    bool   `json:"mod,omitempty"`  // read-only folder: local edit not propagated
	Gone        bool   `json:"gone,omitempty"` // deleted locally but deletion not propagated
	Restore     bool   `json:"rst,omitempty"`
}

type blockLoc struct {
	rec string
	idx int
}

type Transfer struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Done  int64  `json:"done"`
	Start int64  `json:"start"`
}

type Status struct {
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	Path      string              `json:"path"`
	Level     string              `json:"level"`
	State     string              `json:"state"`
	Error     string              `json:"error,omitempty"`
	Paused    bool                `json:"paused"`
	Files     int                 `json:"files"`
	Dirs      int                 `json:"dirs"`
	Bytes     int64               `json:"bytes"`
	NeedFiles int                 `json:"needFiles"`
	NeedBytes int64               `json:"needBytes"`
	Modified  int                 `json:"modified"`
	Peers     []string            `json:"peers"`
	LastScan  int64               `json:"lastScan"`
	LastSync  int64               `json:"lastSync"`
	Selective bool                `json:"selective"`
	SendOnly  bool                `json:"sendOnly"`
	BytesIn   int64               `json:"bytesIn"`
	BytesOut  int64               `json:"bytesOut"`
	Pending   *config.PendingJoin `json:"pending,omitempty"`
	Identity  bool                `json:"identity,omitempty"`
}

type Folder struct {
	ID    string
	key   *secret.Key
	self  string // short device id (version vector key)
	devID string
	db    *db.DB
	net   Net
	ev    Events

	cfgMu sync.RWMutex
	cfg   config.FolderConfig

	mu       sync.Mutex
	recs     map[string]*proto.Record
	local    map[string]*LocalState
	blocks   map[string]blockLoc
	remote   map[string]map[string]*proto.Record
	selected map[string]bool
	ign      *ignore.Matcher
	ignMod   time.Time

	transfers map[string]*Transfer
	state     string
	lastErr   string
	lastScan  time.Time
	lastSync  time.Time
	needFiles int
	needBytes int64
	suspended atomic.Bool

	bytesIn  atomic.Int64
	bytesOut atomic.Int64

	scanReq chan struct{}
	pullReq chan struct{}
	pending []*proto.Record
	pendMu  sync.Mutex

	watcher *fsnotify.Watcher
	watched map[string]bool
	stop    chan struct{}
	stopped sync.Once
	done    chan struct{}
}

func bucket(kind, fid string) string { return kind + "/" + fid }

func New(cfg config.FolderConfig, key *secret.Key, devID, self string, d *db.DB, n Net, ev Events) (*Folder, error) {
	f := &Folder{
		ID: key.FolderID(), key: key, self: self, devID: devID, db: d, net: n, ev: ev, cfg: cfg,
		recs: map[string]*proto.Record{}, local: map[string]*LocalState{}, blocks: map[string]blockLoc{},
		remote: map[string]map[string]*proto.Record{}, selected: map[string]bool{},
		transfers: map[string]*Transfer{}, state: "idle",
		scanReq: make(chan struct{}, 1), pullReq: make(chan struct{}, 1), watched: map[string]bool{},
		done: make(chan struct{}),
		stop: make(chan struct{}),
	}
	if err := d.ForEach(bucket("rec", f.ID), func(k string, js []byte) error {
		var r proto.Record
		if json.Unmarshal(js, &r) == nil {
			f.recs[k] = &r
		}
		return nil
	}); err != nil {
		return nil, err
	}
	_ = d.ForEach(bucket("loc", f.ID), func(k string, js []byte) error {
		var l LocalState
		if json.Unmarshal(js, &l) == nil {
			f.local[k] = &l
		}
		return nil
	})
	_ = d.ForEach(bucket("sel", f.ID), func(k string, js []byte) error {
		f.selected[k] = true
		return nil
	})
	for id, ls := range f.local {
		if r := f.recs[id]; r != nil && !r.Deleted && !ls.Placeholder && !ls.Modified && !ls.Dir {
			for i, b := range r.Blocks {
				f.blocks[b] = blockLoc{id, i}
			}
		}
	}
	return f, nil
}

func (f *Folder) Cfg() config.FolderConfig {
	f.cfgMu.RLock()
	defer f.cfgMu.RUnlock()
	return f.cfg
}

func (f *Folder) SetCfg(c config.FolderConfig) {
	f.cfgMu.Lock()
	f.cfg = c
	f.cfgMu.Unlock()
	f.RequestScan()
}

func (f *Folder) Key() *secret.Key { return f.key }
func (f *Folder) readable() bool   { return f.key.CanRead() }
func (f *Folder) root() string     { return f.Cfg().Path }
func (f *Folder) abs(rel string) string {
	return filepath.Join(f.root(), filepath.FromSlash(rel))
}
func (f *Folder) metaPath(parts ...string) string {
	return filepath.Join(append([]string{f.root(), MetaDir}, parts...)...)
}

func (f *Folder) SetSuspended(b bool) {
	f.suspended.Store(b)
	if !b {
		f.RequestScan()
	}
}

func (f *Folder) active() bool { return !f.Cfg().Paused && !f.suspended.Load() }

func (f *Folder) RequestScan() {
	select {
	case f.scanReq <- struct{}{}:
	default:
	}
}

func (f *Folder) RequestPull() {
	select {
	case f.pullReq <- struct{}{}:
	default:
	}
}

// Init prepares the folder directory (marker, ignore list). Called for new folders.
func (f *Folder) Init() error {
	if err := os.MkdirAll(f.metaPath(), 0o755); err != nil {
		return err
	}
	hideDir(f.metaPath())
	_ = os.MkdirAll(f.metaPath("tmp"), 0o755)
	if err := os.WriteFile(f.metaPath("ID"), []byte(f.ID+"\n"), 0o644); err != nil {
		return err
	}
	if f.readable() {
		il := f.metaPath("IgnoreList")
		if _, err := os.Stat(il); os.IsNotExist(err) {
			_ = os.WriteFile(il, []byte(ignore.DefaultList), 0o644)
		}
	} else {
		_ = os.MkdirAll(f.metaPath("blobs"), 0o755)
	}
	return nil
}

// checkMarker protects against syncing a missing/unmounted folder as "everything deleted".
func (f *Folder) checkMarker() error {
	b, err := os.ReadFile(f.metaPath("ID"))
	if err != nil {
		f.mu.Lock()
		empty := len(f.recs) == 0
		f.mu.Unlock()
		if empty {
			return f.Init()
		}
		return fmt.Errorf("folder marker %s missing — is the drive mounted? Re-add the folder to fix", filepath.Join(MetaDir, "ID"))
	}
	if strings.TrimSpace(string(b)) != f.ID {
		return errors.New("folder marker belongs to a different folder")
	}
	return nil
}

func (f *Folder) Run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer close(f.done)
	go func() {
		select {
		case <-f.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	if w, err := fsnotify.NewWatcher(); err == nil && f.readable() {
		f.watcher = w
		go f.watchLoop(ctx)
		defer w.Close()
	}
	f.RequestScan()
	rescan := time.NewTicker(time.Duration(max(f.Cfg().RescanSecs, 30)) * time.Second)
	defer rescan.Stop()
	maint := time.NewTicker(time.Hour)
	defer maint.Stop()
	retry := time.NewTimer(time.Hour)
	defer retry.Stop()
	f.maintenance()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.scanReq:
		case <-f.pullReq:
		case <-rescan.C:
		case <-retry.C:
		case <-maint.C:
			f.maintenance()
			continue
		}
		if !f.active() {
			f.setState("paused", "")
			continue
		}
		if err := f.checkMarker(); err != nil {
			f.setState("error", err.Error())
			continue
		}
		if f.readable() {
			if err := f.scan(); err != nil {
				f.setState("error", err.Error())
				continue
			}
		}
		f.flushBroadcast()
		more := f.pull(ctx)
		f.flushBroadcast()
		if more {
			retry.Reset(retryInterval)
		}
	}
}

func (f *Folder) Stop() {
	// Safe even if Run has only just been started: it sees the closed
	// channel as soon as it begins. Run is always started right after New.
	f.stopped.Do(func() { close(f.stop) })
	<-f.done
}

func (f *Folder) setState(s, err string) {
	f.mu.Lock()
	f.state, f.lastErr = s, err
	f.mu.Unlock()
}

func (f *Folder) watchLoop(ctx context.Context) {
	var t *time.Timer
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-f.watcher.Events:
			if !ok {
				return
			}
			rel, err := filepath.Rel(f.root(), ev.Name)
			if err != nil || rel == MetaDir || strings.HasPrefix(filepath.ToSlash(rel), MetaDir+"/") {
				continue
			}
			if t == nil {
				t = time.AfterFunc(2*time.Second, f.RequestScan)
			} else {
				t.Reset(2 * time.Second)
			}
		case <-f.watcher.Errors:
		}
	}
}

func (f *Folder) watch(dir string) {
	if f.watcher == nil || f.watched[dir] {
		return
	}
	if f.watcher.Add(dir) == nil {
		f.watched[dir] = true
	}
}

// ---------- records ----------

func (f *Folder) sign(r *proto.Record) {
	r.Sig = f.key.Sign(r.SigningBytes(f.ID))
}

func (f *Folder) verify(r *proto.Record) bool {
	return r != nil && r.ID != "" && f.key.Verify(r.SigningBytes(f.ID), r.Sig)
}

func (f *Folder) Info(r *proto.Record) (*proto.FileInfo, error) {
	pt, err := f.key.OpenMeta(r.Sealed)
	if err != nil {
		return nil, err
	}
	var fi proto.FileInfo
	if err := json.Unmarshal(pt, &fi); err != nil {
		return nil, err
	}
	p, ok := proto.CleanPath(fi.Path)
	if !ok || f.key.PathID(p) != r.ID {
		return nil, errors.New("record path mismatch")
	}
	return &fi, nil
}

func (f *Folder) newRecord(info proto.FileInfo, blocks []string, encSize int64, prev *proto.Record) *proto.Record {
	js, _ := json.Marshal(info)
	r := &proto.Record{ID: f.key.PathID(info.Path), Deleted: info.Deleted, Sealed: f.key.SealMeta(js),
		Blocks: blocks, Size: encSize, Author: f.devID}
	if prev != nil {
		r.Ver = prev.Ver.Bump(f.self)
	} else {
		r.Ver = proto.Vector{f.self: 1}
	}
	f.sign(r)
	return r
}

// store saves a record (caller holds f.mu) and queues it for broadcast.
func (f *Folder) store(r *proto.Record) {
	f.recs[r.ID] = r
	_ = f.db.Put(bucket("rec", f.ID), r.ID, r)
	f.pendMu.Lock()
	f.pending = append(f.pending, r)
	f.pendMu.Unlock()
}

func (f *Folder) setLocal(id string, ls *LocalState) {
	if ls == nil {
		delete(f.local, id)
		_ = f.db.Delete(bucket("loc", f.ID), id)
		return
	}
	f.local[id] = ls
	_ = f.db.Put(bucket("loc", f.ID), id, ls)
}

func (f *Folder) indexBlocks(id string, r *proto.Record) {
	if r == nil {
		return
	}
	for i, b := range r.Blocks {
		f.blocks[b] = blockLoc{id, i}
	}
}

func (f *Folder) unindexBlocks(id string) {
	if r := f.recs[id]; r != nil {
		for _, b := range r.Blocks {
			if l, ok := f.blocks[b]; ok && l.rec == id {
				delete(f.blocks, b)
			}
		}
	}
}

func (f *Folder) flushBroadcast() {
	f.pendMu.Lock()
	p := f.pending
	f.pending = nil
	f.pendMu.Unlock()
	for len(p) > 0 {
		n := min(len(p), 500)
		f.net.Broadcast(f.ID, p[:n])
		p = p[n:]
	}
}

// Records returns the full local index (for sending to a newly connected peer).
func (f *Folder) Records() []*proto.Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*proto.Record, 0, len(f.recs))
	for _, r := range f.recs {
		out = append(out, r)
	}
	return out
}

// RemoteCount is the number of records known from peers (diagnostics).
func (f *Folder) RemoteCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, idx := range f.remote {
		n += len(idx)
	}
	return n
}

// RemoteIndex ingests records announced by a peer.
func (f *Folder) RemoteIndex(dev string, recs []*proto.Record, full bool) int {
	downgraded := map[string]bool{}
	for _, d := range f.Cfg().Downgraded {
		downgraded[d] = true
	}
	f.mu.Lock()
	idx := f.remote[dev]
	if idx == nil {
		idx = map[string]*proto.Record{}
		f.remote[dev] = idx
	}
	// A full index is a snapshot taken when the peer (re)connected; a delta
	// for a newer change can arrive before it. Records only ever advance, so
	// never let an older snapshot entry replace a newer record from that peer.
	_ = full
	bad := 0
	for _, r := range recs {
		if !f.verify(r) || downgraded[r.Author] {
			bad++
			continue
		}
		if old := idx[r.ID]; old != nil && old.Ver.Compare(r.Ver) == proto.Greater {
			continue
		}
		idx[r.ID] = r
	}
	f.mu.Unlock()
	f.RequestPull()
	return bad
}

func (f *Folder) PeerGone(dev string) {
	f.mu.Lock()
	delete(f.remote, dev)
	f.mu.Unlock()
}

// ---------- scanning (readable folders) ----------

func (f *Folder) loadIgnore() {
	p := f.metaPath("IgnoreList")
	st, err := os.Stat(p)
	if err != nil {
		if f.ign == nil {
			f.ign = ignore.Parse(ignore.DefaultList)
		}
		return
	}
	if f.ign == nil || !st.ModTime().Equal(f.ignMod) {
		f.ign = ignore.Load(p)
		f.ignMod = st.ModTime()
	}
}

func (f *Folder) Ignored(rel string) bool {
	f.loadIgnore()
	return f.ign.Match(rel)
}

func isTempName(name string) bool {
	return strings.HasSuffix(name, ".synckpart")
}

func (f *Folder) scan() error {
	root := f.root()
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return fmt.Errorf("folder path %s is not accessible", root)
	}
	f.setState("scanning", "")
	f.loadIgnore()
	cfg := f.Cfg()
	seen := map[string]bool{}
	type changed struct {
		id   string
		rel  string
		info fs.FileInfo
	}
	var todo []changed
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped
		}
		if p == root {
			f.watch(p)
			return nil
		}
		rel := filepath.ToSlash(strings.TrimPrefix(p, root+string(filepath.Separator)))
		if rel == MetaDir {
			return filepath.SkipDir
		}
		name := d.Name()
		if name == hubTrash && d.IsDir() {
			return filepath.SkipDir
		}
		if f.ign.Match(rel) || isTempName(name) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, PlaceholderExt) {
			real := strings.TrimSuffix(rel, PlaceholderExt)
			seen[f.key.PathID(real)+":ph"] = true
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || (!d.IsDir() && !d.Type().IsRegular()) {
			return nil
		}
		if _, ok := proto.CleanPath(rel); !ok {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if d.IsDir() {
			f.watch(p)
		}
		id := f.key.PathID(rel)
		seen[id] = true
		f.mu.Lock()
		ls := f.local[id]
		f.mu.Unlock()
		if ls != nil && !ls.Placeholder && !ls.Gone && ls.Dir == d.IsDir() &&
			(d.IsDir() || (ls.Size == info.Size() && ls.MTime == info.ModTime().UnixNano() && ls.Mode == uint32(info.Mode().Perm()))) {
			return nil
		}
		todo = append(todo, changed{id, rel, info})
		return nil
	})
	if err != nil {
		return err
	}
	for _, c := range todo {
		if err := f.scanOne(c.id, c.rel, c.info); err != nil {
			log.Printf("[%s] scan %s: %v", cfg.Name, c.rel, err)
		}
	}
	// deletions
	f.mu.Lock()
	var gone []string
	for id, ls := range f.local {
		if seen[id] || ls.Gone {
			continue
		}
		if ls.Placeholder && seen[id+":ph"] {
			continue
		}
		gone = append(gone, id)
	}
	f.mu.Unlock()
	sort.Slice(gone, func(i, j int) bool { return f.local[gone[i]].Path > f.local[gone[j]].Path })
	for _, id := range gone {
		f.scanDeleted(id)
	}
	f.mu.Lock()
	f.lastScan = time.Now()
	if f.state == "scanning" {
		f.state = "idle"
	}
	f.mu.Unlock()
	return nil
}

func (f *Folder) hashFile(abs string) ([]string, int64, error) {
	fh, err := os.Open(abs)
	if err != nil {
		return nil, 0, err
	}
	defer fh.Close()
	buf := make([]byte, proto.BlockSize)
	var ids []string
	var enc int64
	for {
		n, err := io.ReadFull(fh, buf)
		if n > 0 {
			ct := f.key.SealBlock(buf[:n])
			ids = append(ids, secret.BlockID(ct))
			enc += int64(len(ct))
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return nil, 0, err
		}
	}
	return ids, enc, nil
}

func (f *Folder) scanOne(id, rel string, st fs.FileInfo) error {
	cfg := f.Cfg()
	info := proto.FileInfo{Path: rel, Dir: st.IsDir()}
	var blocks []string
	var enc int64
	if !st.IsDir() {
		info.Size, info.MTime, info.Mode = st.Size(), st.ModTime().UnixNano(), uint32(st.Mode().Perm())
		var err error
		blocks, enc, err = f.hashFile(f.abs(rel))
		if err != nil {
			return err
		}
		// file changed while hashing? try again next scan
		if st2, err := os.Stat(f.abs(rel)); err != nil || st2.Size() != st.Size() || !st2.ModTime().Equal(st.ModTime()) {
			f.RequestScan()
			return nil
		}
	} else {
		info.Mode = uint32(st.Mode().Perm())
	}
	ls := &LocalState{Path: rel, Dir: info.Dir, Size: info.Size, MTime: info.MTime, Mode: info.Mode}

	f.mu.Lock()
	defer f.mu.Unlock()
	prev := f.recs[id]
	if prev != nil && !prev.Deleted {
		if pi, err := f.Info(prev); err == nil {
			pi2 := *pi
			if pi2.Dir == info.Dir && pi2.Size == info.Size && pi2.MTime == info.MTime && pi2.Mode == info.Mode && sameBlocks(prev.Blocks, blocks) {
				// unchanged content (e.g. after restart or rename-in-place)
				f.setLocal(id, ls)
				if !info.Dir {
					f.indexBlocks(id, prev)
				}
				return nil
			}
		}
	}
	if !f.key.CanWrite() {
		ls.Modified = true
		f.unindexBlocks(id)
		f.setLocal(id, ls)
		f.ev.Event("local-modified", f.ID, rel, "", "changed locally in a read-only folder (not propagated)")
		return nil
	}
	r := f.newRecord(info, blocks, enc, prev)
	f.unindexBlocks(id)
	f.store(r)
	f.setLocal(id, ls)
	if !info.Dir {
		f.indexBlocks(id, r)
	}
	kind := "added"
	if prev != nil && !prev.Deleted {
		kind = "updated"
	}
	_ = cfg
	f.ev.Event("local-"+kind, f.ID, rel, f.devID, "")
	return nil
}

func sameBlocks(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (f *Folder) scanDeleted(id string) {
	cfg := f.Cfg()
	f.mu.Lock()
	defer f.mu.Unlock()
	ls := f.local[id]
	if ls == nil {
		return
	}
	prev := f.recs[id]
	if !f.key.CanWrite() {
		ls.Modified = true
		ls.Gone = true
		f.unindexBlocks(id)
		f.setLocal(id, ls)
		f.ev.Event("local-modified", f.ID, ls.Path, "", "deleted locally in a read-only folder (not propagated)")
		return
	}
	if cfg.KeepDeletes {
		ls.Gone = true
		f.unindexBlocks(id)
		f.setLocal(id, ls)
		return
	}
	f.unindexBlocks(id)
	if prev != nil && !prev.Deleted {
		r := f.newRecord(proto.FileInfo{Path: ls.Path, Dir: ls.Dir, Deleted: true}, nil, 0, prev)
		f.store(r)
		f.ev.Event("local-deleted", f.ID, ls.Path, f.devID, "")
	}
	f.setLocal(id, nil)
}

// ---------- pulling ----------

type job struct {
	r           *proto.Record
	info        *proto.FileInfo
	sources     []string
	restore     bool
	materialize bool
}

func (f *Folder) bestRemote() (map[string]*proto.Record, map[string][]string) {
	best := map[string]*proto.Record{}
	sources := map[string][]string{}
	devs := make([]string, 0, len(f.remote))
	for d := range f.remote {
		devs = append(devs, d)
	}
	sort.Strings(devs)
	for _, dev := range devs {
		for id, r := range f.remote[dev] {
			b := best[id]
			if b == nil {
				best[id], sources[id] = r, []string{dev}
				continue
			}
			switch r.Ver.Compare(b.Ver) {
			case proto.Greater:
				best[id], sources[id] = r, []string{dev}
			case proto.Equal:
				sources[id] = append(sources[id], dev)
			case proto.Concurrent:
				if proto.Winner(r, b) == r {
					best[id], sources[id] = r, []string{dev}
				}
			}
		}
	}
	return best, sources
}

// pull fetches everything newer from peers; returns true if work remains.
func (f *Folder) pull(ctx context.Context) bool {
	cfg := f.Cfg()
	f.mu.Lock()
	best, sources := f.bestRemote()
	var jobs []*job
	var needBytes int64
	for id, r := range best {
		l := f.recs[id]
		if l == nil {
			jobs = append(jobs, &job{r: r, sources: sources[id]})
			continue
		}
		switch r.Ver.Compare(l.Ver) {
		case proto.Greater:
			jobs = append(jobs, &job{r: r, sources: sources[id]})
		case proto.Concurrent:
			if f.resolveConflictLocked(l, r) {
				jobs = append(jobs, &job{r: r, sources: sources[id]})
			}
		}
	}
	for id, ls := range f.local {
		r := f.recs[id]
		if r == nil || r.Deleted {
			continue
		}
		if ls.Restore {
			jobs = append(jobs, &job{r: r, sources: sources[id], restore: true})
		} else if ls.Placeholder && f.isSelectedLocked(ls.Path) {
			jobs = append(jobs, &job{r: r, sources: sources[id], materialize: true})
		}
	}
	if cfg.SendOnly {
		// a send-only folder never applies remote changes; it still relays them on encrypted peers
		jobs = jobs[:0]
	}
	for _, j := range jobs {
		if !j.r.Deleted {
			needBytes += j.r.Size
		}
	}
	f.needFiles, f.needBytes = len(jobs), needBytes
	f.mu.Unlock()
	if len(jobs) == 0 {
		return false
	}
	f.setState("syncing", "")
	defer func() {
		f.mu.Lock()
		if f.state == "syncing" {
			f.state = "idle"
		}
		f.mu.Unlock()
	}()

	if !f.readable() {
		return f.pullEncrypted(ctx, jobs)
	}

	var dirs, files, dels []*job
	for _, j := range jobs {
		info, err := f.Info(j.r)
		if err != nil || f.Ignored(info.Path) {
			f.doneJob(j)
			continue
		}
		j.info = info
		switch {
		case j.r.Deleted:
			dels = append(dels, j)
		case info.Dir:
			dirs = append(dirs, j)
		default:
			files = append(files, j)
		}
	}
	sort.Slice(dirs, func(a, b int) bool { return depth(dirs[a].info.Path) < depth(dirs[b].info.Path) })
	sort.Slice(dels, func(a, b int) bool { return depth(dels[a].info.Path) > depth(dels[b].info.Path) })
	failed := false
	for _, j := range dirs {
		if err := f.applyDir(j); err != nil {
			failed = true
		} else {
			f.doneJob(j)
		}
	}
	var wg sync.WaitGroup
	ch := make(chan *job)
	var failCount atomic.Int32
	for i := 0; i < pullWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				if err := f.applyFile(ctx, j); err == nil {
					f.doneJob(j)
				} else {
					failCount.Add(1)
					if !errors.Is(err, context.Canceled) {
						log.Printf("[%s] pull %s: %v", cfg.Name, j.info.Path, err)
					}
				}
			}
		}()
	}
	for _, j := range files {
		if ctx.Err() != nil || !f.active() {
			break
		}
		ch <- j
	}
	close(ch)
	wg.Wait()
	for _, j := range dels {
		if err := f.applyDelete(j); err != nil {
			failed = true
		} else {
			f.doneJob(j)
		}
	}
	f.mu.Lock()
	f.lastSync = time.Now()
	f.mu.Unlock()
	return failed || failCount.Load() > 0
}

func depth(p string) int { return strings.Count(p, "/") }

// doneJob updates the remaining-work counters once a job is finished or skipped.
func (f *Folder) doneJob(j *job) {
	f.mu.Lock()
	if f.needFiles > 0 {
		f.needFiles--
	}
	if !j.r.Deleted {
		f.needBytes = max(0, f.needBytes-j.r.Size)
	}
	f.mu.Unlock()
}

// resolveConflictLocked handles concurrent versions. Returns true if the
// remote version should be applied.
func (f *Folder) resolveConflictLocked(l, r *proto.Record) bool {
	if proto.Winner(l, r) == r {
		if f.readable() && f.key.CanWrite() && !l.Deleted && !l.SameContent(r) {
			if ls := f.local[l.ID]; ls != nil && !ls.Dir && !ls.Placeholder {
				src := f.abs(ls.Path)
				dst := f.abs(conflictName(ls.Path, f.self))
				if err := os.Rename(src, dst); err == nil {
					f.ev.Event("conflict", f.ID, ls.Path, r.Author, "local version saved as "+path.Base(conflictName(ls.Path, f.self)))
					f.unindexBlocks(l.ID)
					f.setLocal(l.ID, nil)
					f.RequestScan()
				}
			}
		}
		return true
	}
	// Our version wins. Keep it as is: Winner is deterministic, so the losing
	// device reaches the same verdict, saves its version as a conflict copy
	// and adopts ours. Re-versioning ours to dominate theirs would make the
	// loser see a plain update and overwrite its edit without a conflict copy.
	return false
}

func conflictName(rel, dev string) string {
	ext := path.Ext(rel)
	base := strings.TrimSuffix(rel, ext)
	return fmt.Sprintf("%s.Conflict-%s-%s%s", base, dev[:min(6, len(dev))], time.Now().Format("20060102-150405"), ext)
}

func (f *Folder) applyDir(j *job) error {
	abs := f.abs(j.info.Path)
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return err
	}
	if j.info.Mode != 0 && runtime.GOOS != "windows" {
		_ = os.Chmod(abs, os.FileMode(j.info.Mode)|0o700)
	}
	f.mu.Lock()
	f.setLocal(j.r.ID, &LocalState{Path: j.info.Path, Dir: true, Mode: j.info.Mode})
	f.store(j.r)
	f.mu.Unlock()
	return nil
}

// localUnchanged reports whether the file on disk still matches what we last knew.
func (f *Folder) localUnchanged(id, abs string) (exists bool, unchanged bool) {
	st, err := os.Lstat(abs)
	if err != nil {
		return false, true
	}
	f.mu.Lock()
	ls := f.local[id]
	f.mu.Unlock()
	if ls == nil || ls.Placeholder {
		return true, false
	}
	return true, ls.Size == st.Size() && ls.MTime == st.ModTime().UnixNano() && !ls.Modified
}

func (f *Folder) applyDelete(j *job) error {
	abs := f.abs(j.info.Path)
	f.mu.Lock()
	ls := f.local[j.r.ID]
	f.mu.Unlock()
	if ls != nil && ls.Placeholder {
		_ = os.Remove(abs + PlaceholderExt)
	} else if st, err := os.Lstat(abs); err == nil {
		if st.IsDir() {
			_ = os.Remove(abs) // only if empty; leftover (ignored) content keeps the dir
		} else {
			exists, unchanged := f.localUnchanged(j.r.ID, abs)
			if exists && !unchanged && f.key.CanWrite() {
				f.RequestScan() // local edit beats remote delete; rescan creates a winning version
				return errors.New("local file changed")
			}
			if err := f.archive(j.info.Path); err != nil {
				return err
			}
		}
	}
	f.mu.Lock()
	f.unindexBlocks(j.r.ID)
	f.setLocal(j.r.ID, nil)
	f.store(j.r)
	f.mu.Unlock()
	f.ev.Event("remote-deleted", f.ID, j.info.Path, j.r.Author, "")
	return nil
}

func (f *Folder) isSelectedLocked(p string) bool {
	for {
		if f.selected[p] {
			return true
		}
		i := strings.LastIndex(p, "/")
		if i < 0 {
			return f.selected[""]
		}
		p = p[:i]
	}
}

type placeholder struct {
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	Fid   string `json:"folder"`
}

func (f *Folder) applyFile(ctx context.Context, j *job) error {
	info := j.info
	abs := f.abs(info.Path)
	cfg := f.Cfg()

	f.mu.Lock()
	ls := f.local[j.r.ID]
	wantPlaceholder := cfg.Selective && !f.isSelectedLocked(info.Path) && (ls == nil || ls.Placeholder) && !j.restore
	f.mu.Unlock()

	if wantPlaceholder {
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return err
		}
		js, _ := json.Marshal(placeholder{info.Size, info.MTime, f.ID})
		if err := os.WriteFile(abs+PlaceholderExt, js, 0o644); err != nil {
			return err
		}
		_ = os.Chtimes(abs+PlaceholderExt, time.Now(), time.Unix(0, info.MTime))
		f.mu.Lock()
		f.setLocal(j.r.ID, &LocalState{Path: info.Path, Size: info.Size, MTime: info.MTime, Mode: info.Mode, Placeholder: true})
		f.store(j.r)
		f.mu.Unlock()
		return nil
	}

	if !j.restore && !j.materialize {
		exists, unchanged := f.localUnchanged(j.r.ID, abs)
		if exists && !unchanged && f.key.CanWrite() {
			f.RequestScan()
			return errors.New("local file changed, rescanning first")
		}
	}

	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	tmp := f.metaPath("tmp", j.r.ID+".synckpart")
	_ = os.MkdirAll(filepath.Dir(tmp), 0o755)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	tr := &Transfer{Path: info.Path, Size: info.Size, Start: time.Now().Unix()}
	f.mu.Lock()
	f.transfers[j.r.ID] = tr
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.transfers, j.r.ID)
		f.mu.Unlock()
	}()
	var written int64
	for i, b := range j.r.Blocks {
		pt, err := f.fetchPlain(ctx, b, i, abs, j.sources)
		if err != nil {
			out.Close()
			os.Remove(tmp)
			return err
		}
		if _, err := out.WriteAt(pt, int64(i)*proto.BlockSize); err != nil {
			out.Close()
			os.Remove(tmp)
			return err
		}
		written += int64(len(pt))
		atomic.StoreInt64(&tr.Done, written)
	}
	if written != info.Size {
		out.Close()
		os.Remove(tmp)
		return fmt.Errorf("size mismatch: got %d want %d", written, info.Size)
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	out.Close()
	if info.Mode != 0 && runtime.GOOS != "windows" {
		_ = os.Chmod(tmp, os.FileMode(info.Mode))
	}
	mt := time.Unix(0, info.MTime)
	_ = os.Chtimes(tmp, mt, mt)

	if _, err := os.Lstat(abs); err == nil {
		if ids, _, err := f.hashFile(abs); err != nil || !sameBlocks(ids, j.r.Blocks) {
			if err := f.archive(info.Path); err != nil {
				return err
			}
		}
	}
	if err := os.Rename(tmp, abs); err != nil {
		return err
	}
	_ = os.Remove(abs + PlaceholderExt)
	st, err := os.Stat(abs)
	if err != nil {
		return err
	}
	f.mu.Lock()
	prevLocal := f.local[j.r.ID]
	f.unindexBlocks(j.r.ID)
	f.setLocal(j.r.ID, &LocalState{Path: info.Path, Size: st.Size(), MTime: st.ModTime().UnixNano(), Mode: uint32(st.Mode().Perm())})
	f.store(j.r)
	f.indexBlocks(j.r.ID, j.r)
	f.mu.Unlock()
	kind := "remote-added"
	if prevLocal != nil {
		kind = "remote-updated"
	}
	if j.restore {
		kind = "restored"
	}
	f.ev.Event(kind, f.ID, info.Path, j.r.Author, "")
	return nil
}

// fetchPlain finds a block locally (dedup) or from peers, verifying it.
func (f *Folder) fetchPlain(ctx context.Context, blk string, idx int, target string, sources []string) ([]byte, error) {
	f.mu.Lock()
	loc, ok := f.blocks[blk]
	var lpath string
	if ok {
		if ls := f.local[loc.rec]; ls != nil {
			lpath = f.abs(ls.Path)
		}
	}
	f.mu.Unlock()
	if lpath != "" {
		if pt, err := f.readPlain(lpath, loc.idx, blk); err == nil {
			return pt, nil
		}
	}
	if pt, err := f.readPlain(target, idx, blk); err == nil {
		return pt, nil
	}
	ct, err := f.fetchRemote(ctx, blk, sources)
	if err != nil {
		return nil, err
	}
	return f.key.OpenBlock(ct)
}

func (f *Folder) readPlain(abs string, idx int, blk string) ([]byte, error) {
	fh, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	buf := make([]byte, proto.BlockSize)
	n, err := fh.ReadAt(buf, int64(idx)*proto.BlockSize)
	if n == 0 {
		return nil, ErrNotFound
	}
	if err != nil && err != io.EOF {
		return nil, err
	}
	if secret.BlockID(f.key.SealBlock(buf[:n])) != blk {
		return nil, ErrNotFound
	}
	return buf[:n], nil
}

func (f *Folder) fetchRemote(ctx context.Context, blk string, sources []string) ([]byte, error) {
	tried := map[string]bool{}
	cands := append([]string{}, sources...)
	cands = append(cands, f.net.PeersFor(f.ID)...)
	var lastErr error = ErrNotFound
	for _, dev := range cands {
		if tried[dev] {
			continue
		}
		tried[dev] = true
		c, cancel := context.WithTimeout(ctx, blockTimeout)
		ct, err := f.net.Request(c, dev, f.ID, blk)
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		if secret.BlockID(ct) != blk {
			lastErr = errors.New("peer sent corrupt block")
			continue
		}
		f.bytesIn.Add(int64(len(ct)))
		return ct, nil
	}
	return nil, lastErr
}

// ---------- encrypted (zero-knowledge) peers ----------

func (f *Folder) blobPath(id string) string {
	return f.metaPath("blobs", id[:2], id)
}

func (f *Folder) pullEncrypted(ctx context.Context, jobs []*job) bool {
	failed := false
	for _, j := range jobs {
		if ctx.Err() != nil || !f.active() {
			return true
		}
		ok := true
		if !j.r.Deleted {
			for _, b := range j.r.Blocks {
				p := f.blobPath(b)
				if _, err := os.Stat(p); err == nil {
					continue
				}
				ct, err := f.fetchRemote(ctx, b, j.sources)
				if err != nil {
					ok = false
					break
				}
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				if err := os.WriteFile(p+".tmp", ct, 0o644); err != nil || os.Rename(p+".tmp", p) != nil {
					ok = false
					break
				}
			}
		}
		if !ok {
			failed = true
			continue
		}
		f.mu.Lock()
		f.store(j.r)
		f.mu.Unlock()
		f.doneJob(j)
	}
	f.mu.Lock()
	f.lastSync = time.Now()
	f.mu.Unlock()
	return failed
}

// GetBlock serves an encrypted block to a peer.
func (f *Folder) GetBlock(blk string) ([]byte, error) {
	if !f.active() {
		return nil, errors.New("folder paused")
	}
	var ct []byte
	if !f.readable() {
		if len(blk) < 3 || strings.ContainsAny(blk, "/\\.") {
			return nil, ErrNotFound
		}
		b, err := os.ReadFile(f.blobPath(blk))
		if err != nil {
			return nil, ErrNotFound
		}
		ct = b
	} else {
		f.mu.Lock()
		loc, ok := f.blocks[blk]
		var p string
		if ok {
			if ls := f.local[loc.rec]; ls != nil {
				p = f.abs(ls.Path)
			}
		}
		f.mu.Unlock()
		if p == "" {
			return nil, ErrNotFound
		}
		pt, err := f.readPlain(p, loc.idx, blk)
		if err != nil {
			f.RequestScan()
			return nil, ErrNotFound
		}
		ct = f.key.SealBlock(pt)
	}
	f.bytesOut.Add(int64(len(ct)))
	return ct, nil
}

// ---------- archive / maintenance ----------

func (f *Folder) archive(rel string) error {
	abs := f.abs(rel)
	cfg := f.Cfg()
	if !cfg.Archive {
		return os.Remove(abs)
	}
	ext := path.Ext(rel)
	dst := f.metaPath("Archive", filepath.FromSlash(strings.TrimSuffix(rel, ext)+"."+time.Now().Format("20060102-150405")+ext))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(abs, dst); err != nil {
		return err
	}
	now := time.Now()
	_ = os.Chtimes(dst, now, now)
	return nil
}

func (f *Folder) maintenance() {
	cfg := f.Cfg()
	if f.readable() {
		days := cfg.ArchiveDays
		if days <= 0 {
			days = 30
		}
		cut := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
		arch := f.metaPath("Archive")
		_ = filepath.WalkDir(arch, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if info, err := d.Info(); err == nil && info.ModTime().Before(cut) {
				_ = os.Remove(p)
			}
			return nil
		})
		// remove stale partial downloads
		ents, _ := os.ReadDir(f.metaPath("tmp"))
		for _, e := range ents {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
				_ = os.Remove(f.metaPath("tmp", e.Name()))
			}
		}
		return
	}
	// encrypted store: garbage-collect unreferenced blobs
	f.mu.Lock()
	live := map[string]bool{}
	for _, r := range f.recs {
		if !r.Deleted {
			for _, b := range r.Blocks {
				live[b] = true
			}
		}
	}
	f.mu.Unlock()
	_ = filepath.WalkDir(f.metaPath("blobs"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !live[d.Name()] {
			if info, err := d.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(p)
			}
		}
		return nil
	})
}

// ---------- user actions ----------

// OverwriteChanged restores locally modified files in a read-only folder.
func (f *Folder) OverwriteChanged() int {
	f.mu.Lock()
	n := 0
	for id, ls := range f.local {
		if ls.Modified {
			if r := f.recs[id]; r != nil && !r.Deleted {
				ls.Restore, ls.Modified, ls.Gone = true, false, false
				f.setLocal(id, ls)
				n++
			}
		}
	}
	// files deleted locally that have no local state any more
	f.mu.Unlock()
	f.RequestPull()
	return n
}

// SetSelected marks a path (file or directory) for download (true) or turns
// it back into placeholders to free space (false).
func (f *Folder) SetSelected(p string, sel bool) error {
	p = strings.Trim(p, "/")
	f.mu.Lock()
	if sel {
		f.selected[p] = true
		_ = f.db.Put(bucket("sel", f.ID), p, true)
		f.mu.Unlock()
		f.RequestPull()
		return nil
	}
	delete(f.selected, p)
	_ = f.db.Delete(bucket("sel", f.ID), p)
	var victims []string
	for id, ls := range f.local {
		if ls.Dir || ls.Placeholder || ls.Modified {
			continue
		}
		if p == "" || ls.Path == p || strings.HasPrefix(ls.Path, p+"/") {
			if !f.isSelectedLocked(ls.Path) {
				victims = append(victims, id)
			}
		}
	}
	f.mu.Unlock()
	for _, id := range victims {
		f.mu.Lock()
		ls := f.local[id]
		r := f.recs[id]
		f.mu.Unlock()
		if ls == nil || r == nil {
			continue
		}
		abs := f.abs(ls.Path)
		js, _ := json.Marshal(placeholder{ls.Size, ls.MTime, f.ID})
		if err := os.WriteFile(abs+PlaceholderExt, js, 0o644); err != nil {
			continue
		}
		_ = os.Remove(abs)
		f.mu.Lock()
		f.unindexBlocks(id)
		ls.Placeholder = true
		f.setLocal(id, ls)
		f.mu.Unlock()
	}
	return nil
}

type Entry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Dir         bool   `json:"dir"`
	Size        int64  `json:"size"`
	MTime       int64  `json:"mtime"`
	Placeholder bool   `json:"placeholder"`
	Selected    bool   `json:"selected"`
	Modified    bool   `json:"modified"`
	Deleted     bool   `json:"deleted"`
	Author      string `json:"author,omitempty"`
}

// Browse lists one directory level of the synced index (including placeholders).
func (f *Folder) Browse(dir string) []Entry {
	dir = strings.Trim(dir, "/")
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Entry{}
	if !f.readable() {
		return out
	}
	seenDirs := map[string]bool{}
	for id, r := range f.recs {
		if r.Deleted {
			continue
		}
		info, err := f.Info(r)
		if err != nil {
			continue
		}
		p := info.Path
		var rest string
		if dir == "" {
			rest = p
		} else if strings.HasPrefix(p, dir+"/") {
			rest = p[len(dir)+1:]
		} else {
			continue
		}
		if i := strings.Index(rest, "/"); i >= 0 {
			name := rest[:i]
			if !seenDirs[name] {
				seenDirs[name] = true
				sub := strings.TrimPrefix(dir+"/"+name, "/")
				out = append(out, Entry{Name: name, Path: sub, Dir: true, Selected: f.isSelectedLocked(sub)})
			}
			continue
		}
		if info.Dir {
			if !seenDirs[rest] {
				seenDirs[rest] = true
				out = append(out, Entry{Name: rest, Path: p, Dir: true, Selected: f.isSelectedLocked(p)})
			}
			continue
		}
		ls := f.local[id]
		e := Entry{Name: rest, Path: p, Size: info.Size, MTime: info.MTime, Author: r.Author,
			Selected: f.isSelectedLocked(p)}
		if ls != nil {
			e.Placeholder, e.Modified = ls.Placeholder, ls.Modified
		} else {
			e.Placeholder = true
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// LocalPath returns the absolute path of a synced file if present on disk.
func (f *Folder) LocalPath(rel string) (string, bool) {
	p, ok := proto.CleanPath(rel)
	if !ok || !f.readable() {
		return "", false
	}
	abs := f.abs(p)
	if _, err := os.Stat(abs); err != nil {
		return "", false
	}
	return abs, true
}

func (f *Folder) Transfers() []Transfer {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Transfer{}
	for _, t := range f.transfers {
		c := *t
		c.Done = atomic.LoadInt64(&t.Done)
		out = append(out, c)
	}
	return out
}

func (f *Folder) Status() Status {
	cfg := f.Cfg()
	f.mu.Lock()
	defer f.mu.Unlock()
	s := Status{ID: f.ID, Name: cfg.Name, Path: cfg.Path, Level: f.key.Level.String(), State: f.state, Error: f.lastErr,
		Paused: cfg.Paused, NeedFiles: f.needFiles, NeedBytes: f.needBytes, Selective: cfg.Selective, SendOnly: cfg.SendOnly,
		LastScan: f.lastScan.Unix(), LastSync: f.lastSync.Unix(), BytesIn: f.bytesIn.Load(), BytesOut: f.bytesOut.Load(),
		Identity: cfg.Identity}
	if f.lastSync.IsZero() {
		s.LastSync = 0
	}
	if f.suspended.Load() && !cfg.Paused {
		s.State = "suspended"
	}
	if f.readable() {
		for id, ls := range f.local {
			r := f.recs[id]
			if ls.Dir {
				s.Dirs++
				continue
			}
			if r == nil || r.Deleted {
				continue
			}
			s.Files++
			if !ls.Placeholder {
				s.Bytes += ls.Size
			}
			if ls.Modified {
				s.Modified++
			}
		}
	} else {
		for _, r := range f.recs {
			if !r.Deleted {
				s.Files++
				s.Bytes += r.Size
			}
		}
	}
	s.Peers = f.net.PeersFor(f.ID)
	return s
}

// Need reports remaining bytes and the total, used for peer progress messages.
func (f *Folder) Progress() proto.Progress {
	f.mu.Lock()
	defer f.mu.Unlock()
	var have int64
	files := 0
	for _, r := range f.recs {
		if !r.Deleted {
			have += r.Size
			files++
		}
	}
	return proto.Progress{Fid: f.ID, Need: f.needBytes, Have: have, Files: files, Level: f.key.Level.String()}
}

func hideDir(p string) { hideDirOS(p) }
