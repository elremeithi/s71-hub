package main

// Documents: papers you can find again. Bills, contracts, the passport, a warranty: scanned with the
// phone, uploaded, or put into one folder of Shelf. RaidPilot reads their words (documents_read.go),
// proposes what each one is and until when it's good (documents_guess.go), finds them by any word,
// and says in time that something runs out.
//
// The files stay ordinary files in that folder: nothing changes them, and without RaidPilot they are
// all still there. What's kept here is what is known about them.
//
//	/config/documents/documents.json   what's known
//	/config/documents/text/<id>.txt    the words, a page break between pages
//	/config/documents/thumbs/<id>.jpg  small pictures, made again when they're missing
//	/config/documents/pages, work      pictures of pages for a while, and papers being read
//
// An app's sign-in can add a paper and nothing else.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	"time"
	"unicode/utf8"
)

const (
	documentsApp = "documents"
	dcFolder     = "Documents" // proposed
	dcMost       = 20_000
	dcEvery      = 12 * time.Hour  // the folder is looked through by itself; also when the page is opened
	dcAgain      = 2 * time.Minute // but not more often than this
	dcTellAt     = 9               // o'clock: when reminders go out
	dcMostCache  = 48 << 20        // of words kept in memory for searching
	dcMostShown  = 200 << 20       // of pictures of pages
)

// dcLeaveOut isn't in backups: it's made again by itself.
var dcLeaveOut = []string{"thumbs", "pages", "work"}

type dcDoc struct {
	ID   string `json:"id"`
	Path string `json:"path"` // in the folder, with slashes
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"` // milliseconds
	Sum  string `json:"sum,omitempty"`

	Title  string   `json:"title"`
	Kind   string   `json:"kind"`
	Who    string   `json:"who,omitempty"`
	Number string   `json:"number,omitempty"`
	Amount string   `json:"amount,omitempty"`
	Date   string   `json:"date,omitempty"`  // of the paper itself
	Until  string   `json:"until,omitempty"` // when it runs out, or has to be paid
	Tags   []string `json:"tags,omitempty"`
	Note   string   `json:"note,omitempty"`
	Sure   bool     `json:"sure,omitempty"` // you've looked at these, so they aren't guessed again

	Remind []int    `json:"remind,omitempty"` // days before; none: the usual ones of its kind
	Quiet  bool     `json:"quiet,omitempty"`  // no reminders
	Done   bool     `json:"done,omitempty"`   // paid, or renewed
	Told   []string `json:"told,omitempty"`   // the reminders that went out

	State string    `json:"state"` // empty: waits to be read. ok, none (no words on it), locked, failed
	Error string    `json:"error,omitempty"`
	Pages int       `json:"pages,omitempty"`
	Thumb bool      `json:"thumb,omitempty"`
	Added time.Time `json:"added"`
	Gone  time.Time `json:"gone,omitzero"` // since when the file isn't there
}

type dcState struct {
	V      int               `json:"v"`
	Rev    int64             `json:"rev"`
	Folder string            `json:"folder,omitempty"`
	Cal    string            `json:"calendar,omitempty"`    // the calendar the dates go into
	CalHas map[string]string `json:"calendarHas,omitempty"` // what's in it: name -> fingerprint
	NoTell bool              `json:"noReminders,omitempty"` // reminders are off
	Docs   []*dcDoc          `json:"documents"`
}

type Documents struct {
	h     *Hub
	dir   string
	tools *dcTools
	trash func() *trash
	tell  func(page, subject, text string) error
	wake  chan struct{}
	now   func() time.Time

	mu      sync.Mutex
	st      dcState
	broken  error
	reading string // the id
	looked  time.Time
	want    bool // look through the folder now
	looking bool
	lookErr string // why that didn't work
	others  int    // files in the folder that aren't documents
	calErr  string
	told    time.Time

	textMu sync.Mutex
	texts  map[string]string // id -> folded words
	held   int

	showing chan struct{} // two pages at once are drawn
}

func newDocuments(h *Hub) *Documents {
	d := &Documents{h: h, dir: filepath.Join(h.cfg.ConfigDir, documentsApp), tools: newDcTools(), wake: make(chan struct{}, 1), now: time.Now, texts: map[string]string{}, showing: make(chan struct{}, 2)}
	d.trash = func() *trash { return newTrash(d.h.shelfRoot(), trashDays()) }
	d.tell = func(page, subject, text string) error { return d.h.guard.notifyAs("WARNING", page, subject, text) }
	d.reload()
	return d
}

func (d *Documents) Enabled() bool { return d != nil && d.h.serviceOn(documentsApp) }

func (d *Documents) file() string               { return filepath.Join(d.dir, "documents.json") }
func (d *Documents) textFile(id string) string  { return filepath.Join(d.dir, "text", id+".txt") }
func (d *Documents) thumbFile(id string) string { return filepath.Join(d.dir, "thumbs", id+".jpg") }

var errNoDoc = errors.New("there is no such document any more")

// reload reads what's known, at the start and after a restore.
func (d *Documents) reload() {
	var st dcState
	b, err := os.ReadFile(d.file())
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.broken = nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		d.broken = fmt.Errorf("the list of documents can't be read (%v), so nothing is changed: restore it from a backup", err)
	}
	st.Docs = slices.DeleteFunc(st.Docs, func(x *dcDoc) bool { return x == nil || !rePlaceID.MatchString(x.ID) || !fs.ValidPath(x.Path) })
	for _, x := range st.Docs {
		if x.State == "ok" {
			if _, err := os.Stat(d.textFile(x.ID)); err != nil {
				x.State = ""
			}
		}
	}
	if d.st.Rev != 0 {
		st.Rev = max(time.Now().UnixMilli(), d.st.Rev+1)
	}
	d.st = st
	d.want = true
	d.textMu.Lock()
	d.texts, d.held = map[string]string{}, 0
	d.textMu.Unlock()
	d.stir()
}

// save writes the list. d.mu is held.
func (d *Documents) save() error {
	if d.broken != nil {
		return d.broken
	}
	if err := os.MkdirAll(d.dir, 0o711); err != nil {
		return err
	}
	rev := d.st.Rev
	d.st.V, d.st.Rev = 1, max(time.Now().UnixMilli(), rev+1)
	b, err := json.MarshalIndent(d.st, "", " ")
	if err == nil {
		err = writeFileAtomic(d.file(), b, 0o600)
	}
	if err != nil {
		d.st.Rev = rev
	}
	return err
}

func (d *Documents) find(id string) *dcDoc {
	if i := slices.IndexFunc(d.st.Docs, func(x *dcDoc) bool { return x.ID == id }); i >= 0 {
		return d.st.Docs[i]
	}
	return nil
}

func (d *Documents) stir() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Run looks through the folder, reads what's new and reminds.
func (d *Documents) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.wake:
		case <-t.C:
		}
		if d.Enabled() {
			d.round(ctx)
		}
	}
}

func (d *Documents) round(ctx context.Context) {
	d.mu.Lock()
	on := d.st.Folder != "" && d.broken == nil
	look := on && (d.want || d.now().Sub(d.looked) > dcEvery)
	d.mu.Unlock()
	if !on {
		return
	}
	if look {
		d.look()
	}
	for ctx.Err() == nil && d.Enabled() {
		d.mu.Lock()
		i := slices.IndexFunc(d.st.Docs, func(x *dcDoc) bool { return x.State == "" && x.Gone.IsZero() })
		id := ""
		if i >= 0 {
			id = d.st.Docs[i].ID
		}
		d.mu.Unlock()
		if id == "" {
			break
		}
		if d.readOne(ctx, id) != nil {
			break
		}
	}
	if ctx.Err() == nil {
		d.remind()
		d.syncCalendar(ctx)
	}
}

// ---------- the folder ----------

// root opens the folder. Nothing opened through it leads out of it, not even over a link that another
// program put there.
func (d *Documents) root(folder string, make bool) (*os.Root, error) {
	if d.h.main != nil {
		if err := d.h.filesReady(); err != nil {
			return nil, err
		}
	}
	top, err := os.OpenRoot(d.h.shelfRoot())
	if err != nil {
		return nil, errors.New("RaidPilot doesn't see Shelf's folder: check the Shelf path in the container settings")
	}
	defer top.Close()
	if make {
		if err := (&PhoneApps{h: d.h}).mkdir(top, folder); err != nil {
			return nil, err
		}
	}
	r, err := top.OpenRoot(filepath.FromSlash(folder))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the folder %s isn't in Shelf now", folder)
	}
	return r, err
}

func dcCleanFolder(s string) (string, error) {
	s = path.Clean("/" + strings.ReplaceAll(strings.TrimSpace(s), "\\", "/"))[1:]
	if s == "" {
		return "", errors.New("pick a folder inside Shelf, for example " + dcFolder)
	}
	if !utf8.ValidString(s) || len(s) > 400 || strings.ContainsFunc(s, hidden) || slices.ContainsFunc(strings.Split(s, "/"), func(p string) bool { return strings.HasPrefix(p, ".") }) {
		return "", errors.New("that isn't a folder that can be used")
	}
	return s, nil
}

func (d *Documents) setFolder(in string) error {
	folder, err := dcCleanFolder(in)
	if err != nil {
		return err
	}
	if d.h.main == nil && d.h.drop != nil {
		if err := d.h.drop.refused(folder); err != nil {
			return err
		}
	}
	r, err := d.root(folder, true)
	if err != nil {
		return err
	}
	r.Close()
	d.mu.Lock()
	defer d.mu.Unlock()
	was := d.st.Folder
	d.st.Folder = folder
	if err := d.save(); err != nil {
		d.st.Folder = was
		return err
	}
	d.want, d.lookErr = true, ""
	d.stir()
	return nil
}

type dcSeen struct {
	size, mod int64
}

// look goes through the folder: what's new, changed, moved or gone.
func (d *Documents) look() {
	d.mu.Lock()
	folder := d.st.Folder
	d.want, d.looking = false, true
	d.mu.Unlock()
	defer func() { d.mu.Lock(); d.looking = false; d.mu.Unlock() }()
	seen, others := map[string]dcSeen{}, 0
	r, err := d.root(folder, false)
	if err == nil {
		defer r.Close()
		err = fs.WalkDir(r.FS(), ".", func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				if p == "." {
					return err
				}
				return nil // a folder that can't be opened
			}
			if n := e.Name(); p != "." && (strings.HasPrefix(n, ".") || strings.HasPrefix(n, "@") || strings.HasPrefix(n, "#") || strings.HasPrefix(n, "~$")) {
				if e.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !e.Type().IsRegular() {
				return nil
			}
			if dcType(p) == "" {
				others++
				return nil
			}
			fi, err := e.Info()
			if err != nil || fi.Size() == 0 || !utf8.ValidString(p) {
				return nil
			}
			if len(seen) == dcMost {
				return fmt.Errorf("there are more than %d documents in it, which is too many", dcMost)
			}
			seen[p] = dcSeen{fi.Size(), fi.ModTime().UnixMilli()}
			return nil
		})
	}
	now := d.now().UTC().Truncate(time.Second)
	d.mu.Lock()
	d.looked = d.now()
	if d.st.Folder != folder { // it was changed meanwhile
		d.mu.Unlock()
		return
	}
	if err != nil {
		if d.lookErr = err.Error(); d.lookErr != "" {
			L.Warnf(documentsApp, "the folder can't be looked through: %v", err)
		}
		d.mu.Unlock()
		return
	}
	d.lookErr, d.others = "", others
	changed := false
	var missing []*dcDoc
	for _, x := range d.st.Docs {
		s, ok := seen[x.Path]
		if !ok {
			missing = append(missing, x)
			continue
		}
		delete(seen, x.Path)
		if !x.Gone.IsZero() {
			x.Gone, changed = time.Time{}, true
		}
		if x.Size != s.size || x.Mod != s.mod {
			x.Size, x.Mod, x.State, x.Error, x.Sum, changed = s.size, s.mod, "", "", "", true
			d.forget(x.ID)
		}
	}
	d.mu.Unlock()

	// A file that's new here may be one that was somewhere else before.
	fresh := make([]string, 0, len(seen))
	for p := range seen {
		fresh = append(fresh, p)
	}
	slices.Sort(fresh)
	added := 0
	for _, p := range fresh {
		s := seen[p]
		var x *dcDoc
		if slices.ContainsFunc(missing, func(m *dcDoc) bool { return m.Size == s.size && m.Sum != "" }) {
			if sum := dcSum(r, p); sum != "" {
				if i := slices.IndexFunc(missing, func(m *dcDoc) bool { return m.Sum == sum }); i >= 0 {
					x = missing[i]
					missing = slices.Delete(missing, i, i+1)
				}
			}
		}
		d.mu.Lock()
		switch {
		case x != nil:
			x.Path, x.Mod, x.Gone = p, s.mod, time.Time{}
		case !slices.ContainsFunc(d.st.Docs, func(y *dcDoc) bool { return y.Path == p }): // an upload may have been faster
			d.st.Docs = append(d.st.Docs, &dcDoc{ID: plID(), Path: p, Size: s.size, Mod: s.mod, Title: dcTitle(nil, path.Base(p), dcGuess{Kind: "other"}), Kind: "other", Added: now})
			added++
		}
		changed = true
		d.mu.Unlock()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, x := range missing {
		if x.Gone.IsZero() {
			x.Gone, changed = now, true
		}
	}
	if changed {
		if err := d.save(); err != nil {
			L.Errorf(documentsApp, "%v", err)
		}
	}
	if added > 0 {
		L.Infof(documentsApp, "%s found in the folder", plural(added, "new document"))
	}
}

func dcSum(r *os.Root, p string) string {
	f, err := r.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ---------- reading ----------

// open makes a job of a document's file.
func (d *Documents) open(id string) (*dcJob, string, error) {
	d.mu.Lock()
	x, folder := d.find(id), d.st.Folder
	var p string
	if x != nil {
		p = x.Path
	}
	d.mu.Unlock()
	if x == nil {
		return nil, "", errNoDoc
	}
	r, err := d.root(folder, false)
	if err != nil {
		return nil, "", err
	}
	defer r.Close()
	f, err := r.Open(filepath.FromSlash(p))
	if err != nil {
		return nil, "", fmt.Errorf("the file can't be opened: %w", errDisk(err))
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, "", errDcBroken
	} else if fi.Size() > dcMostFile {
		return nil, "", errDcBig
	}
	return d.job(f, path.Ext(p))
}

// errDisk leaves the server's own path out of a message.
func errDisk(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}

// readOne reads one paper and fills in what it seems to be. An error means: don't go on now.
func (d *Documents) readOne(ctx context.Context, id string) error {
	select {
	case dcTurn <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-dcTurn }()
	d.mu.Lock()
	d.reading = id
	d.mu.Unlock()
	defer func() { d.mu.Lock(); d.reading = ""; d.mu.Unlock() }()

	ctx, cancel := context.WithTimeout(ctx, 90*time.Minute)
	defer cancel()
	var pages []string
	var thumb []byte
	count := 0
	j, sum, err := d.open(id)
	if err == nil {
		defer j.close()
		pages, count, err = j.read(ctx)
		if t := dcType(j.in); ctx.Err() == nil && (t == "pdf" || t == "image" || t == "tiff") && !errors.Is(err, errDcLocked) {
			thumb, _ = j.thumb(ctx)
		}
	}
	if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ctx.Err()
	}
	text := strings.Join(pages, "\f")
	if len(text) > dcMostText {
		text = strings.ToValidUTF8(text[:dcMostText], "")
	}
	if err == nil {
		err = d.keep(d.textFile(id), []byte(text))
	}
	if thumb != nil {
		_ = d.keep(d.thumbFile(id), thumb)
	}
	d.forget(id)

	d.mu.Lock()
	defer d.mu.Unlock()
	x := d.find(id)
	if x == nil { // deleted meanwhile
		os.Remove(d.textFile(id))
		os.Remove(d.thumbFile(id))
		return nil
	}
	if sum != "" {
		x.Sum = sum
	}
	x.Error, x.Pages, x.Thumb = "", count, thumb != nil
	switch {
	case errors.Is(err, errDcLocked):
		x.State, x.Error = "locked", err.Error()
	case err != nil:
		x.State, x.Error = "failed", err.Error()
		if errors.Is(err, errDcBroken) { // what the program said about it is for the log
			x.Error = errDcBroken.Error()
		}
		L.Warnf(documentsApp, "a document can't be read: %v", err)
	case letters(text) < 3:
		x.State = "none"
	default:
		x.State = "ok"
	}
	if !x.Sure {
		g := guessPaper(text, path.Base(x.Path), d.whos(id), d.now())
		x.Title, x.Kind, x.Who, x.Number, x.Amount, x.Date, x.Until = cmp.Or(g.Title, x.Title), g.Kind, g.Who, g.Number, g.Amount, g.Date, g.Until
	}
	if err := d.save(); err != nil {
		L.Errorf(documentsApp, "%v", err)
		return err
	}
	return nil
}

func (d *Documents) keep(name string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(name, b, 0o600)
}

// whos are the names on the papers you've gone through, the most used first. d.mu is held.
func (d *Documents) whos(but string) []string {
	n := map[string]int{}
	for _, x := range d.st.Docs {
		if x.Sure && x.Who != "" && x.ID != but {
			n[x.Who]++
		}
	}
	out := make([]string, 0, len(n))
	for w := range n {
		out = append(out, w)
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(cmp.Compare(n[b], n[a]), cmp.Compare(a, b)) })
	return out
}

// ---------- finding ----------

func (d *Documents) forget(id string) {
	d.textMu.Lock()
	defer d.textMu.Unlock()
	d.held -= len(d.texts[id])
	delete(d.texts, id)
}

// folded is a paper's words, ready to search. Kept in memory as far as there's room.
func (d *Documents) folded(id string) string {
	d.textMu.Lock()
	s, ok := d.texts[id]
	d.textMu.Unlock()
	if ok {
		return s
	}
	b, err := os.ReadFile(d.textFile(id))
	if err != nil {
		return ""
	}
	s = foldText(string(b))
	d.textMu.Lock()
	defer d.textMu.Unlock()
	if _, ok := d.texts[id]; !ok && d.held+len(s) <= dcMostCache {
		d.texts[id] = s
		d.held += len(s)
	}
	return s
}

type dcHit struct {
	ID    string   `json:"id"`
	Bit   *findBit `json:"bit,omitempty"` // the piece of the text, if the word is in there
	Page  int      `json:"page,omitempty"`
	score int
}

func (x *dcDoc) about() string {
	return foldText(strings.Join([]string{x.Title, x.Who, x.Number, x.Amount, strings.Join(x.Tags, " "), dcKindOf(x.Kind).Name, x.Note, x.Date, x.Until, strings.NewReplacer("/", " ", "_", " ").Replace(x.Path)}, " \n "))
}

// search gives the papers that have every word, the best first. near: there was none, so these have
// words that are a letter off.
func (d *Documents) search(q string, most int) (hits []dcHit, near bool) {
	words := findWords(q)
	if len(words) == 0 {
		return nil, false
	}
	type entry struct{ id, about, title string }
	d.mu.Lock()
	all := make([]entry, 0, len(d.st.Docs))
	for _, x := range d.st.Docs {
		if x.Gone.IsZero() {
			all = append(all, entry{x.ID, x.about(), foldText(x.Title)})
		}
	}
	d.mu.Unlock()
	for _, near = range []bool{false, true} {
		for _, e := range all {
			score, text, ok := 0, "", true
			for i := range words {
				w := &words[i]
				at := func(s string) bool {
					a, _ := w.at(s, 0)
					if a < 0 && near {
						a, _ = w.near(s)
					}
					return a >= 0
				}
				switch {
				case at(e.title):
					score += 8
				case at(e.about):
					score += 4
				default:
					if text == "" {
						text = d.folded(e.id)
					}
					if ok = at(text); ok {
						score++
					}
				}
				if !ok {
					break
				}
			}
			if ok {
				hits = append(hits, dcHit{ID: e.id, score: score})
			}
		}
		if len(hits) > 0 {
			break
		}
	}
	slices.SortStableFunc(hits, func(a, b dcHit) int { return cmp.Compare(b.score, a.score) })
	if len(hits) > most {
		hits = hits[:most]
	}
	for i := range hits {
		if i == 100 {
			break
		}
		b, err := os.ReadFile(d.textFile(hits[i].ID))
		if err != nil {
			continue
		}
		if bit, ok := bitOf(string(b), words, near); ok {
			hits[i].Bit, hits[i].Page = &bit, 1+strings.Count(string(b[:bit.at]), "\f")
		}
	}
	return hits, near && len(hits) > 0
}

// ---------- changing ----------

type dcChange struct {
	Title, Kind, Who, Number, Amount, Date, Until, Note string
	Tags                                                []string
	Remind                                              []int
	Quiet, Done                                         bool
	Rename                                              bool // call the file so too
}

var reDcDay = regexp.MustCompile(`^\d{4}-\d\d-\d\d$`)

func (c *dcChange) clean() error {
	c.Title, c.Who, c.Number, c.Amount = plLine(c.Title, 200), plLine(c.Who, 120), plLine(c.Number, 80), plLine(c.Amount, 60)
	if c.Title == "" {
		return errors.New("give it a title")
	}
	c.Kind = dcKindOf(c.Kind).ID
	for _, s := range []string{c.Date, c.Until} {
		if s == "" {
			continue
		}
		if _, err := time.Parse(dcDay, s); err != nil || !reDcDay.MatchString(s) {
			return errors.New("that isn't a date")
		}
	}
	c.Note = strings.TrimSpace(strings.ToValidUTF8(c.Note, ""))
	if utf8.RuneCountInString(c.Note) > 20_000 {
		return errors.New("the note is too long (20,000 characters at most)")
	}
	var tags []string
	for _, t := range c.Tags {
		if t = strings.Trim(plLine(t, 40), "#, "); t != "" && len(tags) < 20 && !slices.ContainsFunc(tags, func(o string) bool { return strings.EqualFold(o, t) }) {
			tags = append(tags, t)
		}
	}
	c.Tags = tags
	if len(c.Remind) > 10 || slices.ContainsFunc(c.Remind, func(n int) bool { return n < 0 || n > 3650 }) {
		return errors.New("reminders can be from 0 to 3650 days ahead, ten at most")
	}
	if c.Remind = slices.Clone(c.Remind); len(c.Remind) > 0 {
		slices.Sort(c.Remind)
		slices.Reverse(c.Remind)
		c.Remind = slices.Compact(c.Remind)
	}
	return nil
}

func (d *Documents) change(id string, c dcChange) (*dcDoc, error) {
	if err := c.clean(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	x := d.find(id)
	if x == nil {
		d.mu.Unlock()
		return nil, errNoDoc
	}
	was := *x
	x.Title, x.Kind, x.Who, x.Number, x.Amount, x.Date, x.Until, x.Note, x.Tags, x.Remind, x.Quiet, x.Done, x.Sure = c.Title, c.Kind, c.Who, c.Number, c.Amount, c.Date, c.Until, c.Note, c.Tags, c.Remind, c.Quiet, c.Done, true
	if x.Until != was.Until {
		x.Told = nil
	}
	if slices.Equal(x.Remind, dcKindOf(x.Kind).Days) {
		x.Remind = nil
	}
	if err := d.save(); err != nil {
		*x = was
		d.mu.Unlock()
		return nil, err
	}
	folder, out := d.st.Folder, *x
	d.mu.Unlock()
	d.stir() // the calendar
	if !c.Rename || !out.Gone.IsZero() {
		return &out, nil
	}
	to, err := d.rename(folder, &out)
	if err != nil {
		return &out, fmt.Errorf("saved, but the file keeps its name: %w", errDisk(err))
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if x = d.find(id); x != nil && x.Path == out.Path {
		x.Path = to
		if err := d.save(); err != nil {
			return &out, err
		}
	}
	out.Path = to
	return &out, nil
}

// rename calls the file as the paper: "2026-12-03 Water bill.pdf".
func (d *Documents) rename(folder string, x *dcDoc) (string, error) {
	r, err := d.root(folder, false)
	if err != nil {
		return "", err
	}
	defer r.Close()
	name := paName(strings.TrimSpace(x.Date+" "+x.Title), 150) + strings.ToLower(path.Ext(x.Path))
	if name == path.Base(x.Path) {
		return x.Path, nil
	}
	to, err := dcFreeName(r, path.Dir(x.Path), name)
	if err != nil {
		return "", err
	}
	return to, r.Rename(filepath.FromSlash(x.Path), filepath.FromSlash(to))
}

func dcFreeName(r *os.Root, dir, name string) (string, error) {
	ext := path.Ext(name)
	for i := 1; i < 1000; i++ {
		n := name
		if i > 1 {
			n = strings.TrimSuffix(name, ext) + " (" + strconv.Itoa(i) + ")" + ext
		}
		p := path.Join(dir, n)
		if _, err := r.Lstat(filepath.FromSlash(p)); errors.Is(err, fs.ErrNotExist) {
			return p, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", errors.New("there are too many files with that name")
}

// add takes in a file. A paper that's here already isn't taken twice.
func (d *Documents) add(name string, mod int64, body io.Reader) (doc *dcDoc, had bool, err error) {
	name = paName(plFileName(path.Base(strings.ReplaceAll(name, "\\", "/"))), 180)
	if dcType(name) == "" {
		return nil, false, errors.New("that kind of file can't be read here. Documents takes PDF, photos (JPG, PNG, HEIC, WebP, TIFF), Word, Excel, PowerPoint, OpenDocument and text files")
	}
	d.mu.Lock()
	folder, broken, n := d.st.Folder, d.broken, len(d.st.Docs)
	d.mu.Unlock()
	switch {
	case broken != nil:
		return nil, false, broken
	case folder == "":
		return nil, false, errors.New("choose a folder for your documents first: open Documents in RaidPilot")
	case n >= dcMost:
		return nil, false, fmt.Errorf("%d documents at most", dcMost)
	}
	r, err := d.root(folder, true)
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	if paFree(r) < dcMostFile {
		return nil, false, errors.New("the disk is almost full")
	}
	dir := d.now().Format("2006")
	if err := (&PhoneApps{h: d.h}).mkdir(r, dir); err != nil {
		return nil, false, fmt.Errorf("the folder %s can't be made: %w", dir, errDisk(err))
	}
	part := path.Join(dir, "."+randHex(8)+".part")
	f, err := r.OpenFile(filepath.FromSlash(part), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o664)
	if err != nil {
		return nil, false, fmt.Errorf("it can't be written into the folder: %w", errDisk(err))
	}
	defer r.Remove(filepath.FromSlash(part)) // unless it has its name by then
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, dcMostFile+1))
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	switch {
	case err != nil:
		return nil, false, errDisk(err)
	case size > dcMostFile:
		return nil, false, fmt.Errorf("a document can be %d MB at most", dcMostFile>>20)
	case size == 0:
		return nil, false, errors.New("that file is empty")
	}
	sum := hex.EncodeToString(h.Sum(nil))
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, x := range d.st.Docs {
		if x.Sum == sum && x.Gone.IsZero() {
			y := *x
			return &y, true, nil
		}
	}
	if os.Geteuid() == 0 {
		if err := r.Lchown(filepath.FromSlash(part), d.h.cfg.PUID, d.h.cfg.PGID); err != nil {
			return nil, false, errDisk(err)
		}
	}
	at := d.now()
	if t := time.UnixMilli(mod); mod > 0 && t.Before(at) && t.Year() > 1990 {
		at = t
	}
	_ = r.Chtimes(filepath.FromSlash(part), at, at)
	to, err := dcFreeName(r, dir, name)
	if err == nil {
		err = r.Rename(filepath.FromSlash(part), filepath.FromSlash(to))
	}
	if err != nil {
		return nil, false, errDisk(err)
	}
	fi, err := r.Lstat(filepath.FromSlash(to))
	if err != nil {
		return nil, false, errDisk(err)
	}
	x := &dcDoc{ID: plID(), Path: to, Size: size, Mod: fi.ModTime().UnixMilli(), Sum: sum, Title: dcTitle(nil, name, dcGuess{Kind: "other"}), Kind: "other", Added: d.now().UTC().Truncate(time.Second)}
	d.st.Docs = append(d.st.Docs, x)
	if err := d.save(); err != nil {
		d.st.Docs = d.st.Docs[:len(d.st.Docs)-1]
		return nil, false, err
	}
	d.stir()
	y := *x
	return &y, false, nil
}

// remove takes a paper out. Its file goes to Shelf's trash, unless it's gone already.
func (d *Documents) remove(id string) error {
	d.mu.Lock()
	x, folder := d.find(id), d.st.Folder
	if x == nil {
		d.mu.Unlock()
		return errNoDoc
	}
	p, gone := x.Path, !x.Gone.IsZero()
	d.mu.Unlock()
	if !gone {
		r, err := d.root(folder, false)
		if err != nil {
			return err
		}
		fi, err := r.Lstat(filepath.FromSlash(p))
		r.Close()
		if err == nil && !fi.Mode().IsRegular() {
			return errDcBroken
		}
		if err == nil {
			full := filepath.Join(d.h.shelfRoot(), filepath.FromSlash(folder), filepath.FromSlash(p))
			err = asFileUser(d.h.cfg.PUID, d.h.cfg.PGID, func() error {
				t := d.trash()
				if real, err := filepath.EvalSymlinks(filepath.Dir(full)); err != nil || !below(real, t.root) {
					return errTrashPlace
				}
				if t.days == 0 {
					return os.Remove(full)
				}
				_, err := t.put(full)
				return err
			})
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the file can't be deleted: %w", errDisk(err))
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	was := d.st.Docs
	d.st.Docs = slices.DeleteFunc(slices.Clone(was), func(x *dcDoc) bool { return x.ID == id })
	if err := d.save(); err != nil {
		d.st.Docs = was
		return err
	}
	d.drop(id)
	d.stir()
	return nil
}

func (d *Documents) drop(id string) {
	d.forget(id)
	os.Remove(d.textFile(id))
	os.Remove(d.thumbFile(id))
}

// clear forgets the papers whose files are gone.
func (d *Documents) clear() (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	was := d.st.Docs
	var gone []string
	d.st.Docs = slices.DeleteFunc(slices.Clone(was), func(x *dcDoc) bool {
		if !x.Gone.IsZero() {
			gone = append(gone, x.ID)
			return true
		}
		return false
	})
	if err := d.save(); err != nil {
		d.st.Docs = was
		return 0, err
	}
	for _, id := range gone {
		d.drop(id)
	}
	d.stir()
	return len(gone), nil
}

// ---------- reminding ----------

func (x *dcDoc) days() []int {
	if x.Remind != nil {
		return x.Remind
	}
	return dcKindOf(x.Kind).Days
}

// left is how many days there are, and whether it matters.
func (x *dcDoc) left(today time.Time) (int, bool) {
	t, err := time.Parse(dcDay, x.Until)
	if err != nil || x.Quiet || x.Done || !x.Gone.IsZero() {
		return 0, false
	}
	day := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	return int(t.Sub(day).Hours()) / 24, true
}

// due says whether it's time for a reminder, and marks it as given.
func (x *dcDoc) due(today time.Time) (int, bool) {
	n, ok := x.left(today)
	if !ok {
		return 0, false
	}
	x.Told = slices.DeleteFunc(x.Told, func(s string) bool { return !strings.HasPrefix(s, x.Until+":") })
	before, tell := len(x.Told) > 0, false
	for _, at := range x.days() {
		if key := x.Until + ":" + strconv.Itoa(at); n <= at && !slices.Contains(x.Told, key) {
			x.Told, tell = append(x.Told, key), true
		}
	}
	return n, tell && (n >= 0 || before) // an old paper that ran out long ago isn't news
}

func dcWhen(n int) string {
	switch {
	case n == 0:
		return "today"
	case n == 1:
		return "tomorrow"
	case n == -1:
		return "yesterday"
	case n < 0:
		return plural(-n, "day") + " ago"
	}
	return "in " + plural(n, "day")
}

func (x *dcDoc) line(n int) string {
	what := map[string]string{"Runs out": "runs out", "Ends": "ends", "Pay by": "has to be paid", "Hand in by": "has to be handed in", "Until": "is good until"}[dcKindOf(x.Kind).Until]
	if n < 0 {
		what = map[string]string{"runs out": "ran out", "ends": "ended", "has to be paid": "had to be paid", "has to be handed in": "had to be handed in", "is good until": "was good until"}[what]
	}
	t, _ := time.Parse(dcDay, x.Until)
	s := fmt.Sprintf("%s %s %s (%s)", x.Title, what, dcWhen(n), t.Format("2 January 2006"))
	if x.Amount != "" && dcKindOf(x.Kind).Until == "Pay by" {
		s += ", " + x.Amount
	}
	if !x.Sure {
		s += ". RaidPilot read this date itself: check it"
	}
	return s + "."
}

// remind sends what's due, once a day in the morning. Only the owner has a place for it to go to, the
// notices of Unraid; everybody can have the dates in their calendar.
func (d *Documents) remind() {
	now := d.now()
	if now.Hour() < dcTellAt || d.h.main != nil {
		return
	}
	d.mu.Lock()
	if d.st.NoTell || d.told.Format(dcDay) == now.Format(dcDay) {
		d.mu.Unlock()
		return
	}
	d.told = now
	var lines []string
	var was [][]string
	var who []*dcDoc
	for _, x := range d.st.Docs {
		old := slices.Clone(x.Told)
		n, tell := x.due(now)
		if !slices.Equal(old, x.Told) {
			who, was = append(who, x), append(was, old)
		}
		if tell {
			lines = append(lines, x.line(n))
		}
	}
	page := documentsApp
	if len(lines) == 1 {
		for _, x := range who {
			if n, _ := x.left(now); x.line(n) == lines[0] {
				page += "/" + x.ID
			}
		}
	}
	var err error
	if len(who) > 0 {
		err = d.save()
	}
	d.mu.Unlock()
	if len(lines) == 0 || err != nil {
		return
	}
	subject := "A document runs out soon"
	if len(lines) > 1 {
		subject = fmt.Sprintf("%d documents run out soon", len(lines))
	}
	if len(lines) > 8 {
		lines = append(lines[:8], fmt.Sprintf("And %d more, on the Documents page.", len(lines)-8))
	}
	if err := d.tell(page, subject, strings.Join(lines, " ")); err != nil {
		L.Warnf(documentsApp, "a reminder couldn't be sent: %v", err)
		d.mu.Lock() // again tomorrow
		for i, x := range who {
			x.Told = was[i]
		}
		_ = d.save()
		d.mu.Unlock()
	}
}

// ---------- the calendar ----------

const dcCalName = "Documents"

// calEvent is the day a paper runs out, as a file for the calendar, with alarms for phones that show it.
func (x *dcDoc) calEvent() string {
	esc := strings.NewReplacer("\\", "\\\\", ";", "\\;", ",", "\\,", "\n", "\\n").Replace
	day, _ := time.Parse(dcDay, x.Until)
	about := []string{}
	for _, s := range []string{x.Who, x.Number, x.Amount} {
		if s != "" {
			about = append(about, s)
		}
	}
	lines := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//RaidPilot//Documents//EN", "BEGIN:VEVENT", "UID:document-" + x.ID, "DTSTAMP:20260101T000000Z",
		"DTSTART;VALUE=DATE:" + day.Format("20060102"), "DTEND;VALUE=DATE:" + day.AddDate(0, 0, 1).Format("20060102"),
		"SUMMARY:" + esc(dcKindOf(x.Kind).Until+": "+x.Title), "DESCRIPTION:" + esc(strings.Join(about, "\n")), "TRANSP:TRANSPARENT"}
	for _, n := range x.days() {
		at := "PT9H" // at nine on the day itself
		if n > 0 {
			at = "-P" + strconv.Itoa(n-1) + "DT15H"
		}
		lines = append(lines, "BEGIN:VALARM", "ACTION:DISPLAY", "TRIGGER:"+at, "DESCRIPTION:"+esc(x.Title), "END:VALARM")
	}
	var b strings.Builder
	for _, s := range append(lines, "END:VEVENT", "END:VCALENDAR") {
		b.WriteString(calFold(s))
	}
	return b.String()
}

// setCalendar makes the calendar for the dates, or takes it away.
func (d *Documents) setCalendar(ctx context.Context, on bool) error {
	c := d.h.calendars
	d.mu.Lock()
	id := d.st.Cal
	d.mu.Unlock()
	if on == (id != "") {
		return nil
	}
	if c == nil || !c.Enabled() {
		if on {
			return errors.New("switch on Calendar & contacts first: Settings, Services")
		}
	} else if on {
		it, err := c.create(ctx, "calendar", dcCalName, "#ff8c2f")
		if err != nil {
			return err
		}
		id = it.ID
	} else if err := c.remove(ctx, id); err != nil && !errors.Is(err, errNoCalendar) {
		return err
	}
	if !on {
		id = ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.st.Cal, d.st.CalHas, d.calErr = id, nil, ""
	d.stir()
	return d.save()
}

// syncCalendar brings the calendar up to date with the papers.
func (d *Documents) syncCalendar(ctx context.Context) {
	c := d.h.calendars
	if c == nil || !c.Enabled() {
		return
	}
	d.mu.Lock()
	id, has := d.st.Cal, d.st.CalHas
	want := map[string]string{}
	if id != "" {
		old := d.now().AddDate(0, -1, 0).Format(dcDay)
		for _, x := range d.st.Docs {
			if _, ok := x.left(d.now()); ok && x.Until >= old {
				want["document-"+x.ID+".ics"] = x.calEvent()
			}
		}
	}
	d.mu.Unlock()
	if id == "" {
		return
	}
	mark := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:8]) }
	same := len(has) == len(want)
	for n, s := range want {
		same = same && has[n] == mark(s)
	}
	if same {
		return
	}
	now := map[string]string{}
	err := func() error {
		it, err := c.item(ctx, id)
		if err != nil {
			return err
		}
		for n, s := range want {
			if has[n] != mark(s) {
				if _, err := c.must(ctx, c.owner, "PUT", it.path()+n, "text/calendar; charset=utf-8", []byte(s)); err != nil {
					return err
				}
			}
			now[n] = mark(s)
		}
		for n := range has {
			if want[n] == "" {
				if code, _, err := c.do(ctx, c.owner, "DELETE", it.path()+n, "", nil); err != nil {
					now[n] = has[n]
					return err
				} else if code >= 300 && code != http.StatusNotFound {
					now[n] = has[n]
				}
			}
		}
		return nil
	}()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st.Cal != id {
		return
	}
	d.calErr = ""
	switch {
	case errors.Is(err, errNoCalendar): // somebody deleted it: then it isn't wanted
		d.st.Cal, d.st.CalHas = "", nil
	case err != nil:
		d.calErr = err.Error()
		for n, s := range has { // what's there is still there
			if now[n] == "" {
				now[n] = s
			}
		}
		d.st.CalHas = now
	default:
		d.st.CalHas = now
	}
	if err := d.save(); err != nil {
		L.Errorf(documentsApp, "%v", err)
	}
}

// ---------- the calls ----------

func (d *Documents) view() map[string]any {
	ready := d.tools.ready()
	d.mu.Lock()
	defer d.mu.Unlock()
	list := make([]dcDoc, 0, len(d.st.Docs))
	waiting := 0
	for _, x := range d.st.Docs {
		y := *x
		y.Told = nil
		if y.State == "" && y.Gone.IsZero() {
			waiting++
		}
		list = append(list, y)
	}
	out := map[string]any{"rev": d.st.Rev, "documents": list, "folder": d.st.Folder, "suggest": dcFolder, "kinds": dcKinds, "waiting": waiting, "looking": d.st.Folder != "" && (d.want || d.looking), "reading": d.reading, "others": d.others,
		"ready": ready, "trashDays": trashDays(), "calendar": d.st.Cal != "", "calendars": d.h.calendars != nil && d.h.calendars.Enabled(), "reminders": !d.st.NoTell, "owner": d.h.main == nil, "today": d.now().Format(dcDay), "most": dcMostFile}
	switch {
	case d.broken != nil:
		out["problem"] = d.broken.Error()
	case d.lookErr != "":
		out["problem"] = d.lookErr
	case d.calErr != "":
		out["problem"] = "The calendar: " + d.calErr
	}
	return out
}

// ready says whether a paper can be added now: it's on, and its folder is chosen.
func (d *Documents) ready() bool {
	if d == nil || !d.Enabled() {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.st.Folder != ""
}

func (d *Documents) routes(mux *http.ServeMux) {
	on := func(pattern string, app bool, fn func(w http.ResponseWriter, r *http.Request, s *Session) error) {
		mux.HandleFunc(pattern, d.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			switch {
			case !d.Enabled():
				jsonErr(w, 404, errors.New("Documents is switched off: Settings, Services"))
				return
			case s.App && !app:
				jsonErr(w, 403, errors.New("an app can only add documents: open RaidPilot in a browser"))
				return
			}
			if err := fn(w, r, s); err != nil {
				code := 400
				if errors.Is(err, errNoDoc) || errors.Is(err, fs.ErrNotExist) {
					code = 404
				}
				jsonErr(w, code, err)
			}
		}))
	}
	on("GET /api/documents", false, func(w http.ResponseWriter, r *http.Request, _ *Session) error {
		if r.URL.Query().Get("look") == "1" {
			d.mu.Lock()
			if d.st.Folder != "" && d.now().Sub(d.looked) > dcAgain {
				d.want = true
				d.stir()
			}
			d.mu.Unlock()
		}
		v := d.view()
		if rev := r.URL.Query().Get("rev"); rev != "" && rev == fmt.Sprint(v["rev"]) {
			v = map[string]any{"rev": v["rev"], "same": true, "waiting": v["waiting"], "looking": v["looking"], "reading": v["reading"], "problem": v["problem"]}
		}
		writeJSON(w, 200, v)
		return nil
	})
	on("GET /api/documents/find", false, func(w http.ResponseWriter, r *http.Request, _ *Session) error {
		hits, near := d.search(r.URL.Query().Get("q"), 500)
		writeJSON(w, 200, map[string]any{"found": append([]dcHit{}, hits...), "near": near})
		return nil
	})
	on("PUT /api/documents/settings", false, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct {
			Folder    *string
			Calendar  *bool
			Reminders *bool
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if in.Folder != nil {
			if err := d.setFolder(*in.Folder); err != nil {
				return err
			}
			L.Infof(documentsApp, "%s chose the folder", who(s))
		}
		if in.Calendar != nil {
			if err := d.setCalendar(r.Context(), *in.Calendar); err != nil {
				return err
			}
		}
		if in.Reminders != nil {
			d.mu.Lock()
			d.st.NoTell = !*in.Reminders
			err := d.save()
			d.mu.Unlock()
			if err != nil {
				return err
			}
		}
		writeJSON(w, 200, d.view())
		return nil
	})
	// To pick the folder: which ones there are.
	on("GET /api/documents/folders", false, func(w http.ResponseWriter, r *http.Request, _ *Session) error {
		at := ""
		if p := r.URL.Query().Get("path"); strings.Trim(p, "/") != "" {
			var err error
			if at, err = dcCleanFolder(p); err != nil {
				return err
			}
		}
		root, err := d.root(cmp.Or(at, "."), false)
		if err != nil {
			return err
		}
		defer root.Close()
		des, err := fs.ReadDir(root.FS(), ".")
		if err != nil {
			return errDisk(err)
		}
		list := []string{}
		for _, e := range des {
			if n := e.Name(); e.IsDir() && !strings.HasPrefix(n, ".") && !strings.HasPrefix(n, "@") && !strings.HasPrefix(n, "#") && len(list) < 1000 {
				list = append(list, n)
			}
		}
		slices.SortFunc(list, func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) })
		writeJSON(w, 200, map[string]any{"path": at, "folders": list})
		return nil
	})
	on("POST /api/documents/look", false, func(w http.ResponseWriter, _ *http.Request, _ *Session) error {
		d.mu.Lock()
		d.want = true
		d.mu.Unlock()
		d.stir()
		writeJSON(w, 200, map[string]any{"ok": true})
		return nil
	})
	on("POST /api/documents/clear", false, func(w http.ResponseWriter, _ *http.Request, _ *Session) error {
		n, err := d.clear()
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"forgotten": n})
		return nil
	})
	// The file is the body. From the page, and from the phone app.
	on("POST /api/documents", true, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		if r.ContentLength > dcMostFile {
			return fmt.Errorf("a document can be %d MB at most", dcMostFile>>20)
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(30 * time.Minute))
		mod, _ := strconv.ParseInt(r.URL.Query().Get("mod"), 10, 64)
		x, had, err := d.add(r.URL.Query().Get("name"), mod, r.Body)
		if err != nil {
			return err
		}
		if s.App { // it learns nothing about what's here
			writeJSON(w, 200, map[string]any{"ok": true, "had": had})
		} else {
			writeJSON(w, 200, map[string]any{"document": x, "had": had})
		}
		if !had {
			L.Infof(documentsApp, "%s added a document", who(s))
		}
		return nil
	})
	on("PUT /api/documents/{id}", false, func(w http.ResponseWriter, r *http.Request, _ *Session) error {
		var in dcChange
		if err := readJSON(r, &in); err != nil {
			return err
		}
		x, err := d.change(r.PathValue("id"), in)
		if err != nil {
			return err
		}
		writeJSON(w, 200, x)
		return nil
	})
	on("DELETE /api/documents/{id}", false, func(w http.ResponseWriter, r *http.Request, s *Session) error {
		if err := d.remove(r.PathValue("id")); err != nil {
			return err
		}
		L.Infof(documentsApp, "%s deleted a document", who(s))
		writeJSON(w, 200, map[string]any{"ok": true})
		return nil
	})
	// Reads it again: guess says to work out the title and dates again too.
	on("POST /api/documents/{id}/read", false, func(w http.ResponseWriter, r *http.Request, _ *Session) error {
		d.mu.Lock()
		defer d.mu.Unlock()
		x := d.find(r.PathValue("id"))
		if x == nil {
			return errNoDoc
		}
		x.State, x.Error = "", ""
		if r.URL.Query().Get("guess") == "1" {
			x.Sure = false
		}
		if err := d.save(); err != nil {
			return err
		}
		d.stir()
		writeJSON(w, 200, map[string]any{"ok": true})
		return nil
	})
	on("GET /api/documents/{id}/text", false, func(w http.ResponseWriter, r *http.Request, _ *Session) error {
		id := r.PathValue("id")
		d.mu.Lock()
		x := d.find(id)
		d.mu.Unlock()
		if x == nil {
			return errNoDoc
		}
		b, err := os.ReadFile(d.textFile(id))
		if err != nil {
			b = nil
		}
		writeJSON(w, 200, map[string]any{"pages": strings.Split(string(b), "\f")})
		return nil
	})
	on("GET /api/documents/{id}/thumb", false, func(w http.ResponseWriter, r *http.Request, _ *Session) error {
		id := r.PathValue("id")
		d.mu.Lock()
		x := d.find(id)
		d.mu.Unlock()
		if x == nil {
			return errNoDoc
		}
		b, err := os.ReadFile(d.thumbFile(id))
		if err != nil {
			return fs.ErrNotExist
		}
		dcPicture(w, b)
		return nil
	})
	on("GET /api/documents/{id}/page/{n}", false, func(w http.ResponseWriter, r *http.Request, _ *Session) error {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 1 || n > 100_000 {
			return fs.ErrNotExist
		}
		b, err := d.page(r.Context(), r.PathValue("id"), n)
		if err != nil {
			return err
		}
		dcPicture(w, b)
		return nil
	})
	on("GET /api/documents/{id}/file", false, func(w http.ResponseWriter, r *http.Request, _ *Session) error { return d.send(w, r) })
}

func dcPicture(w http.ResponseWriter, b []byte) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(b)
}

// page draws a page to look at, and keeps the picture for a while.
func (d *Documents) page(ctx context.Context, id string, n int) ([]byte, error) {
	d.mu.Lock()
	x := d.find(id)
	name := ""
	if x != nil {
		name = filepath.Join(d.dir, "pages", fmt.Sprintf("%s-%d-%d.jpg", id, x.Mod, n))
	}
	d.mu.Unlock()
	if x == nil {
		return nil, errNoDoc
	}
	if b, err := os.ReadFile(name); err == nil {
		now := time.Now()
		_ = os.Chtimes(name, now, now)
		return b, nil
	}
	select {
	case d.showing <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-d.showing }()
	j, _, err := d.open(id)
	if err != nil {
		return nil, err
	}
	defer j.close()
	b, err := j.show(ctx, n, 1600)
	if err != nil {
		return nil, err
	}
	if d.keep(name, b) == nil {
		d.prunePages()
	}
	return b, nil
}

func (d *Documents) prunePages() {
	dir := filepath.Join(d.dir, "pages")
	des, _ := os.ReadDir(dir)
	type old struct {
		name string
		at   time.Time
		size int64
	}
	var all []old
	sum := int64(0)
	for _, e := range des {
		if fi, err := e.Info(); err == nil {
			all = append(all, old{e.Name(), fi.ModTime(), fi.Size()})
			sum += fi.Size()
		}
	}
	slices.SortFunc(all, func(a, b old) int { return a.at.Compare(b.at) })
	for _, o := range all {
		if sum <= dcMostShown {
			return
		}
		if os.Remove(filepath.Join(dir, o.name)) == nil {
			sum -= o.size
		}
	}
}

func (d *Documents) send(w http.ResponseWriter, r *http.Request) error {
	d.mu.Lock()
	x, folder := d.find(r.PathValue("id")), d.st.Folder
	p := ""
	if x != nil {
		p = x.Path
	}
	d.mu.Unlock()
	if x == nil {
		return errNoDoc
	}
	root, err := d.root(folder, false)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(p))
	if err != nil {
		return fmt.Errorf("the file can't be opened: %w", errDisk(err))
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return errDcBroken
	}
	hd := w.Header()
	how, typ := "attachment", "application/octet-stream"
	if t := plShown[strings.ToLower(path.Ext(p))]; t != "" && r.URL.Query().Get("save") != "1" {
		how, typ = "inline", t
	}
	if typ != "application/pdf" { // Chrome's own viewer doesn't work in a sandbox
		hd.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	hd.Set("Content-Type", typ)
	hd.Set("Content-Disposition", mime.FormatMediaType(how, map[string]string{"filename": path.Base(p)}))
	hd.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "", fi.ModTime(), f)
	return nil
}
