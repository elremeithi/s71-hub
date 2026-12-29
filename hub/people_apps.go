package main

// The apps of everyone but the owner that are programs of their own: each person's Shelf shows
// their own folder in Shelf's share, and their Flowchat has its own data. They start when they're
// opened and stop when nobody used them for a while, so they cost nothing in between.
//
// Office works on the same folder, in the hub itself.

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

var personPorts = 47900 // two for each person: Shelf and Flowchat

const (
	personAppIdle = 20 * time.Minute
	shelfTokenTag = "~" // before a person's id, at the end of what their Shelf signs
)

// folder is where someone's files are, inside Shelf's share.
func (p Person) folder() string { return cmp.Or(p.Folder, "People/"+p.User) }

// freeSlot is the lowest pair of ports nobody has.
func (p *People) freeSlot() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	for n := 0; ; n++ {
		taken := false
		for _, o := range p.hubs {
			taken = taken || o.slot == n
		}
		if !taken {
			return n
		}
	}
}

func (o *personHub) setApps() {
	cfg := o.cfg
	cd := func(p string) string { return filepath.Join(cfg.ConfigDir, p) }
	ad := func(p string) string { return filepath.Join(cfg.AppsDir, p) }
	port := personPorts + 2*o.slot
	shelf, chat := strconv.Itoa(port), strconv.Itoa(port+1)
	defs := []*AppDef{
		{
			ID: "shelf", Name: "Shelf", Port: port, Config: cd("shelf"), Cmd: []string{ad("shelf/shelf")},
			AppLogin: &AppLogin{Path: "/api/login", Cookie: "shelf", User: "s71hub", Now: o.shelfPass, Extra: o.appPass},
			// SHELF_ROOT and SHELF_PASSWORD can change, so they're looked up at each start
			Env: append([]string{"SHELF_CACHE=" + cd("shelf"), "SHELF_ADDR=127.0.0.1:" + shelf, "SHELF_USER=s71hub", "SHELF_JAIL=true", "SHELF_TOKEN_TAG=" + shelfTokenTag + o.person},
				passEnv("SHELF_READONLY", "SHELF_SHOW_HIDDEN", "TRASH_DAYS")...),
		},
		{
			ID: "flowchat", Name: "Flowchat", Port: port + 1, Config: cd("flowchat"), Cmd: []string{"node", ad("flowchat/server.js")}, Dir: ad("flowchat"),
			// the password locks their data, and comes from a key kept next to it: nobody types it
			Env: append([]string{"PORT=" + chat, "HOST=127.0.0.1", "DATA_DIR=" + cd("flowchat"), "NODE_ENV=production", "APP_PASSWORD=" + internalPass(cfg, "flowchat")},
				passEnv("SESSION_DAYS", "RETENTION_DAYS", "MAX_UPLOAD_MB", "SHELF_READONLY", "TRASH_DAYS")...),
		},
	}
	for _, d := range defs {
		d.on.Store(true) // whether it's open to them is asked at every request
		d.Env = append(appEnvBase(cfg), d.Env...)
	}
	s := supervise(cfg, defs)
	s.idle, s.who = personAppIdle, cfg.User+": "
	s.Ready = func(id string) error {
		if !o.appOn(id) {
			return errNotYours
		}
		if id == "shelf" {
			return o.filesReady()
		}
		return nil
	}
	s.Extra = func(id string) map[string]string {
		if id == "flowchat" {
			root := o.notesRoot()
			o.main.people.mu.Lock()
			o.notes = cmp.Or(root, "-")
			o.main.people.mu.Unlock()
			if root == "" || o.filesReady() != nil {
				return nil
			}
			// notes can't be fetched from a Nextcloud: that would let them ask around the home network
			return map[string]string{"NOTES_ROOT": root, "NOTES_FROM_CLOUD": "false"}
		}
		if id != "shelf" {
			return nil
		}
		env := map[string]string{"SHELF_ROOT": o.shelfRoot(), "SHELF_PASSWORD": o.shelfPass()}
		o.main.people.mu.Lock()
		o.shelf = env["SHELF_ROOT"] + "\n" + env["SHELF_PASSWORD"]
		o.main.people.mu.Unlock()
		return env
	}
	o.apps = s
}

// notesRoot is the folder their notes can be in: what their Shelf shows, when they have both.
func (o *personHub) notesRoot() string {
	if !envOn(notesApp) || !o.appOn("shelf") {
		return ""
	}
	return o.shelfRoot()
}

// shelfPass is the password their Shelf takes from the hub. The sign-ins it gives to their phones
// hang on it, so they all end when it changes: with a new password of theirs, a new password for
// apps, and when they're signed out everywhere.
func (o *personHub) shelfPass() string {
	x, _ := o.main.people.person(o.person)
	m := hmac.New(sha256.New, []byte(o.cfg.AppKey))
	_, _ = fmt.Fprintf(m, "app-login:shelf\n%s\n%s\n%d", x.Pass, x.AppPass, x.Outs)
	return hex.EncodeToString(m.Sum(nil))
}

// appPass says whether this is the password they made for Shelf's folder sync.
func (o *personHub) appPass(pass string) bool {
	x, _ := o.main.people.person(o.person)
	return x.AppPass != "" && hmac.Equal([]byte(hashToken(calPlain(pass))), []byte(x.AppPass))
}

// followApps stops the apps that aren't open to them any more, or were started with something that
// has changed since.
func (o *personHub) followApps() {
	for _, id := range o.apps.order {
		stop := !o.appOn(id)
		if id == "shelf" && !stop {
			o.main.people.mu.Lock()
			was := o.shelf
			o.main.people.mu.Unlock()
			stop = was != "" && was != o.shelfRoot()+"\n"+o.shelfPass()
		}
		if id == "flowchat" && !stop {
			o.main.people.mu.Lock()
			was := o.notes
			o.main.people.mu.Unlock()
			stop = was != "" && was != cmp.Or(o.notesRoot(), "-")
		}
		if stop {
			o.apps.halt(id)
		}
	}
}

// Follow has everybody's apps match what's open now: after the owner switched a service off.
func (p *People) Follow() {
	for _, o := range p.each() {
		o.followApps()
	}
}

func (o *personHub) restApps() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-o.life.Done():
			return
		case now := <-t.C:
			o.apps.rest(now)
		}
	}
}

// Pause stops everybody's apps, and keeps them from starting until resume is called: for a copy of
// their data that fits together.
func (p *People) Pause() (resume func()) {
	var held []*Proc
	for _, o := range p.each() {
		for _, id := range o.apps.order {
			x := o.apps.procs[id]
			x.turn.Lock()
			o.apps.Stop(id)
			x.held.Store(true)
			held = append(held, x)
		}
	}
	return func() {
		for _, x := range held {
			x.held.Store(false)
			x.turn.Unlock()
		}
	}
}

func (o *personHub) appList() []map[string]any {
	out := []map[string]any{}
	for _, d := range o.apps.Defs() {
		if o.open(d.ID) { // it runs when they open it, so for them it always does
			out = append(out, map[string]any{"id": d.ID, "name": d.Name, "enabled": true, "state": "running"})
		}
	}
	if o.open("arrdeck") {
		out = append(out, map[string]any{"id": "arrdeck", "name": "ArrDeck", "enabled": true, "state": "running"})
	}
	return out
}

// personApp serves one app at the address it has for the owner.
func (h *Hub) personApp(mux *http.ServeMux, id string) {
	serve := func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", id)
		h.appProxy(w, r)
	}
	mux.HandleFunc("/app/"+id, serve)
	mux.HandleFunc("/app/"+id+"/", serve)
}

// ---------- their folder ----------

// filesReady makes someone's folder if it isn't there yet. The owner's is the share itself.
func (h *Hub) filesReady() error {
	if h.main == nil {
		return nil
	}
	x, _ := h.main.people.person(h.person)
	if x.ID == "" {
		return errNoPerson
	}
	return h.main.makeFolder(x.folder())
}

// makeFolder makes a folder in Shelf's share for somebody, or finds that it's there.
func (h *Hub) makeFolder(rel string) error {
	top, err := filepath.EvalSymlinks(h.shelfRoot())
	if err != nil {
		return errors.New("Shelf's folder isn't there: map your Shelf share to /data/shelf in the container settings")
	}
	dir, err := h.shelfDir(rel)
	if err != nil {
		return err
	}
	fi, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if err := notesMkdir(top, filepath.FromSlash(rel), FileRec{UID: h.cfg.PUID, GID: h.cfg.PGID}); err != nil {
			return fmt.Errorf("the folder %s can't be made in Shelf: %w", rel, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("the folder %s can't be opened in Shelf: %w", rel, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s in Shelf is a file, not a folder", rel)
	}
	return nil
}

// goodFolder checks a folder the owner picked for somebody, and gives it as it's kept: empty for
// the usual one.
func (p *People) goodFolder(x Person, in string) (string, error) {
	x.Folder = ""
	rel := x.folder()
	if in = strings.TrimSpace(in); in != "" {
		rel = strings.Trim(path.Clean("/"+strings.ReplaceAll(in, "\\", "/")), "/")
	}
	if rel == "" {
		return "", errors.New("pick a folder inside Shelf: with the top one they'd see all of your files")
	}
	if rel != x.folder() {
		x.Folder = rel
	}
	at := x.folder()
	for _, s := range strings.Split(at, "/") {
		if strings.HasPrefix(s, ".") || strings.ContainsFunc(s, func(r rune) bool { return r < 32 }) || len(s) > 200 {
			return "", errors.New("that isn't a folder in Shelf")
		}
	}
	if p.h.drop != nil { // the hub's own folders, and other apps' settings, are no more for them than for guests
		if err := p.h.drop.refused(at); err != nil {
			return "", err
		}
	}
	for _, o := range p.h.store.Get().People {
		if o.ID == x.ID {
			continue
		}
		a, b := strings.ToLower(at)+"/", strings.ToLower(o.folder())+"/"
		if strings.HasPrefix(a, b) || strings.HasPrefix(b, a) {
			return "", fmt.Errorf("%s has %s: each person needs a folder of their own", o.shown(), o.folder())
		}
	}
	return x.Folder, nil
}

func usesFiles(may []string) bool {
	return slices.Contains(may, "shelf") || slices.Contains(may, "office") || slices.Contains(may, "pdfcraft")
}

// ---------- Shelf's own sign-ins ----------

// shelfDevice finds whose phone or TV is asking Shelf for something. Shelf's phone app signs in by
// name, and what Shelf gives it, like the links a TV opens, ends with whose Shelf it was.
func (p *People) shelfDevice(r *http.Request) *personHub {
	if !strings.HasPrefix(r.URL.Path, "/app/shelf/") || len(p.each()) == 0 || p.h.auth.Session(r) != nil {
		return nil
	}
	if r.Method == http.MethodPost && r.URL.Path == "/app/shelf/api/login" {
		b, err := io.ReadAll(io.LimitReader(r.Body, 4097))
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(b), r.Body), r.Body}
		var in struct{ User string }
		if err != nil || json.Unmarshal(b, &in) != nil {
			return nil
		}
		if o := p.byUser(in.User); o != nil && o.appOn("shelf") {
			return o
		}
		return nil // refused as a name nobody has would be
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		if tok = r.URL.Query().Get("ct"); tok == "" {
			if c, err := r.Cookie("shelf"); err == nil {
				tok = c.Value
			}
		}
	}
	if i := strings.LastIndex(tok, shelfTokenTag); i >= 0 {
		return p.byID(tok[i+1:])
	}
	return nil
}

// keepPeople leaves the pictures Shelf made out of a backup: it makes them again.
func keepPeople(rel string, _ os.FileInfo) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) > 2 && parts[1] == documentsApp && slices.Contains(dcLeaveOut, parts[2]) {
		return false
	}
	return len(parts) < 2 || parts[1] != "shelf"
}
