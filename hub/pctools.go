package main

// Tools, Windows & Linux: everything for setting up a new Windows or Linux PC, on one page. Tick apps and
// settings, and get one script that does it all (pctools_script.go, pctools_tweaks.go); follow
// a checklist of your own, ticked off per PC; keep installers, drivers and licensed apps on the
// server (pctools_files.go).
//
// What ends up here runs on a PC, often with administrator rights, so:
//   - only a browser that signed in to the hub can use any of it: app tokens (the Windows app,
//     Shelf, the browser extension) get nothing here, not even the list;
//   - adding or changing what a PC will run (an app, a script, a command in the checklist, an
//     installer file) also needs the authenticator code, or the password without two-step
//     sign-in, once every pcUnlockFor, and so does restoring them from a backup. A stolen or
//     forgotten browser session can't plant anything;
//   - the one address that works without signing in, /pc/<code>, gives one script, once, within
//     pcLinkFor, over https or inside the home network.
//
// Kept in /config/pctools/pctools.json, and the installer files in /config/pctools-files.

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

//go:embed pctools_apps.json
var pcAppsJSON []byte

// pctools_zones.json: Windows' time zone names, each with the names the rest of the world uses
// (from Unicode CLDR, windowsZones.xml).
//
//go:embed pctools_zones.json
var pcZonesJSON []byte

const (
	pcUnlockFor = 15 * time.Minute // how long the code counts, for the browser that entered it
	pcLinkFor   = 10 * time.Minute
	pcMaxLinks  = 10
	pcMaxList   = 500 // of each kind of thing you can add
)

type pcSet struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	pcPick
}

type pcStep struct {
	ID    string `json:"id"`
	OS    string `json:"os"` // windows, linux or both
	Title string `json:"title"`
	Notes string `json:"notes,omitempty"`
	URL   string `json:"url,omitempty"` // a web address, or a page of the hub (#/pctools/files)
	Cmd   string `json:"cmd,omitempty"`
}

type pcPC struct {
	ID      string               `json:"id"`
	Name    string               `json:"name"`
	OS      string               `json:"os"`
	Created time.Time            `json:"created"`
	Done    map[string]time.Time `json:"done"` // step id: when it was ticked
}

type pcData struct {
	Apps   []*pcApp           `json:"apps"`   // your own, and built-in ones you changed (same id)
	Hidden []string           `json:"hidden"` // built-in or own apps left off the list
	Sets   []*pcSet           `json:"sets"`
	Tweaks []*pcTweak         `json:"tweaks"`
	Steps  []*pcStep          `json:"steps"`
	PCs    []*pcPC            `json:"pcs"`
	Files  map[string]*pcFile `json:"files"` // by name in the folder
	// FilesInBackup puts the installer files in full backups.
	FilesInBackup bool `json:"filesInBackup"`
}

// pcLink is a script waiting to be fetched once, by a PC that isn't signed in.
type pcLink struct {
	id      string // for the page: the code itself is only shown when it is made
	code    string
	title   string
	os      string
	text    string
	expires time.Time
	used    time.Time
	by      string
}

type PCTools struct {
	h      *Hub
	path   string
	dir    string // the installer files
	apps   []*pcApp
	tweaks []pcTweak
	zones  map[string]string // Europe/London → GMT Standard Time

	mu     sync.Mutex
	d      pcData
	links  []*pcLink
	unlock map[string]time.Time // session id: until when it may change what PCs run
	ups    map[string]*pcUpload
	hashes chan struct{} // wakes the one that works out SHA-256 sums
}

func newPCTools(h *Hub) *PCTools {
	t := &PCTools{h: h, path: filepath.Join(h.cfg.ConfigDir, "pctools", "pctools.json"), dir: filepath.Join(h.cfg.ConfigDir, "pctools-files"),
		tweaks: pcBuiltIn(), zones: map[string]string{}, unlock: map[string]time.Time{}, ups: map[string]*pcUpload{}, hashes: make(chan struct{}, 1)}
	if err := json.Unmarshal(pcAppsJSON, &t.apps); err != nil {
		panic(err) // built in, and checked by a test
	}
	var z map[string]string
	if err := json.Unmarshal(pcZonesJSON, &z); err != nil {
		panic(err)
	}
	for win, names := range z {
		for n := range strings.FieldsSeq(names) {
			t.zones[n] = win
		}
	}
	_ = os.MkdirAll(filepath.Dir(t.path), 0o700)
	t.reload()
	t.loadUploads()
	return t
}

func (t *PCTools) Enabled() bool { return t.h.serviceOn("pctools") }

// reload reads the data file again (after a restore). The first time there is none: the
// checklist starts with a short list to change.
func (t *PCTools) reload() {
	d := pcData{}
	b, err := os.ReadFile(t.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		d.Steps = pcFirstSteps()
	case err != nil:
		L.Errorf("pctools", "can't read %s: %v", t.path, err)
	default:
		if err := json.Unmarshal(b, &d); err != nil {
			L.Errorf("pctools", "can't read %s: %v", t.path, err)
		}
	}
	if d.Files == nil {
		d.Files = map[string]*pcFile{}
	}
	t.mu.Lock()
	t.d = d
	t.links = nil
	t.mu.Unlock()
}

// saveLocked writes the data; the caller holds t.mu.
func (t *PCTools) saveLocked() error {
	b, err := json.MarshalIndent(t.d, "", " ")
	if err != nil {
		return err
	}
	return writeFileAtomic(t.path, b, 0o600)
}

func (t *PCTools) filesInBackup() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.d.FilesInBackup
}

func pcFirstSteps() []*pcStep {
	s := func(id, os, title, notes, url, cmd string) *pcStep {
		return &pcStep{ID: "first-" + id, OS: os, Title: title, Notes: notes, URL: url, Cmd: cmd}
	}
	return []*pcStep{
		s("copy", "both", "Save what's on the old PC", "Files, browser bookmarks, licence keys, and the authenticator app if it lives there.", "", ""),
		s("update-win", "windows", "Run Windows Update until nothing is left", "Restart when it asks, then look again.", "", "start ms-settings:windowsupdate"),
		s("update-apt", "linux", "Update the system", "On Fedora: sudo dnf upgrade. On Arch: sudo pacman -Syu.", "", "sudo apt update && sudo apt full-upgrade"),
		s("drivers", "windows", "Install drivers", "Graphics, chipset and network. Keep the installers under Installer files.", "#/pctools/files", ""),
		s("name-win", "windows", "Name the PC", "Change NEW-NAME. In an administrator window; it restarts.", "", "Rename-Computer -NewName 'NEW-NAME' -Restart"),
		s("name-lin", "linux", "Name the PC", "Change new-name.", "", "sudo hostnamectl set-hostname new-name"),
		s("apps", "both", "Install apps and set things up", "Tick them under Apps and Settings, then run the script.", "#/pctools/apps", ""),
		s("bitlocker", "windows", "Turn on disk encryption and save the recovery key", "Keep the key somewhere that isn't this PC.", "", "start ms-settings:deviceencryption"),
		s("signin", "both", "Sign in to the browser and the password manager", "", "", ""),
		s("sync", "both", "Set up syncing and backups", "Syncking for folders, and a backup of everything else.", "#/app/syncking", ""),
		s("hub", "windows", "Install the RaidPilot app", "Clipboard and codes on this PC. Download it on the Clipboard page.", "#/clipboard", ""),
		s("printer", "both", "Add printers and test them", "", "", ""),
	}
}

// ---------- the list of apps ----------

type pcListed struct {
	pcApp
	Own     bool `json:"own,omitempty"`     // added by you
	Changed bool `json:"changed,omitempty"` // built in, changed by you
	Hidden  bool `json:"hidden,omitempty"`
}

// listLocked: the built-in apps, with your changes, and your own.
func (t *PCTools) listLocked() []pcListed {
	mine := map[string]*pcApp{}
	for _, a := range t.d.Apps {
		mine[a.ID] = a
	}
	var out []pcListed
	for _, a := range t.apps {
		l := pcListed{pcApp: *a}
		if m := mine[a.ID]; m != nil {
			l.pcApp, l.Changed = *m, true
			delete(mine, a.ID)
		}
		out = append(out, l)
	}
	for _, a := range t.d.Apps {
		if mine[a.ID] != nil {
			out = append(out, pcListed{pcApp: *a, Own: true})
		}
	}
	for i := range out {
		out[i].Hidden = slices.Contains(t.d.Hidden, out[i].ID)
	}
	return out
}

func (t *PCTools) builtIn(id string) bool {
	return slices.ContainsFunc(t.apps, func(a *pcApp) bool { return a.ID == id })
}

func (t *PCTools) allTweaksLocked() []pcTweak {
	out := slices.Clone(t.tweaks)
	for _, w := range t.d.Tweaks {
		c := *w
		c.Own = true
		out = append(out, c)
	}
	return out
}

// checkPick keeps only what a script can be made from.
func checkPick(p *pcPick) error {
	switch p.OS {
	case "windows":
		p.Distro, p.FlatpakFirst = "", false
	case "linux":
		if !slices.Contains(pcDistros, p.Distro) {
			return errors.New("pick the Linux distribution first")
		}
	default:
		return errors.New("pick Windows or Linux first")
	}
	if len(p.Apps) > pcMaxList || len(p.Tweaks) > pcMaxList {
		return errors.New("that's too many at once")
	}
	if p.Apps == nil {
		p.Apps = []string{}
	}
	if p.Tweaks == nil {
		p.Tweaks = []pcChosen{}
	}
	return nil
}

// script makes the script for what was ticked. What was ticked in a set but has gone since is
// left out, and said.
func (t *PCTools) script(title string, p pcPick, undo bool) (*pcScript, error) {
	if err := cmp.Or(checkPick(&p), checkLine("the name", title, 80)); err != nil {
		return nil, err
	}
	t.mu.Lock()
	list, tweaks := t.listLocked(), t.allTweaksLocked()
	t.mu.Unlock()
	j := &pcJob{title: title, pick: p, undo: undo, now: time.Now()}
	gone := 0
	for i, id := range p.Apps {
		k := slices.IndexFunc(list, func(a pcListed) bool { return a.ID == id })
		if k < 0 {
			gone++
			continue
		}
		if slices.Contains(p.Apps[:i], id) {
			continue
		}
		it := pcItem{pcApp: list[k].pcApp}
		if p.OS == "windows" {
			if it.Winget != "" {
				it.kind, it.pkgs = "winget", []string{it.Winget}
			}
		} else {
			it.kind, it.pkgs = it.how(p.Distro, p.FlatpakFirst)
		}
		j.apps = append(j.apps, it)
	}
	for i, c := range p.Tweaks {
		k := slices.IndexFunc(tweaks, func(w pcTweak) bool { return w.ID == c.ID && w.OS == p.OS })
		if k < 0 {
			gone++
			continue
		}
		if slices.ContainsFunc(p.Tweaks[:i], func(x pcChosen) bool { return x.ID == c.ID }) {
			continue
		}
		w, vals := tweaks[k], map[string]string{}
		for _, pa := range w.Params {
			// undoing needs only the values its text uses
			if undo && !strings.Contains(w.Undo, "$"+pa.ID) {
				continue
			}
			v, err := pa.value(&w, c.Values[pa.ID], t.zones)
			if err != nil {
				return nil, err
			}
			vals[pa.ID] = v
		}
		if undo {
			w.Params = slices.DeleteFunc(slices.Clone(w.Params), func(pa pcParam) bool { _, ok := vals[pa.ID]; return !ok })
		}
		j.tw, j.vals = append(j.tw, w), append(j.vals, vals)
	}
	s, err := j.build()
	if err == nil && gone > 0 {
		s.Notes = append(s.Notes, fmt.Sprintf("%d of what was ticked is no longer in the lists and was left out", gone))
	}
	return s, err
}

// ---------- the one-time link ----------

var tailnet = netip.MustParsePrefix("100.64.0.0/10")

// nearby: the visitor is on the home network, or on a VPN into it (Tailscale), not on the internet.
func nearby(r *http.Request) bool {
	ip, viaCF := realClient(r, cloudflareRanges)
	return !viaCF && (homeAddr(ip) || ip.Is4() && tailnet.Contains(ip))
}

// homeHost: a name or address that only means something at home.
func homeHost(h string) bool {
	h = strings.Trim(h, "[]")
	if ip, err := netip.ParseAddr(h); err == nil {
		return homeAddr(ip) || ip.Is4() && tailnet.Contains(ip)
	}
	for _, end := range []string{".local", ".lan", ".home", ".home.arpa", ".internal"} {
		if strings.HasSuffix(h, end) {
			return true
		}
	}
	return h != "" && !strings.Contains(h, ".")
}

var errPCPlain = errors.New("this address isn't encrypted, so anyone on the way could change the script: open the hub at its https address, or at its home address such as http://192.168.1.10:8080")

// makeLink keeps a script for one PC to fetch once.
func (t *PCTools) makeLink(r *http.Request, title string, s *pcScript, os string) (map[string]any, error) {
	base := t.h.dialdeck.origin(r)
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" && !(homeHost(hostOnly(u.Host)) && nearby(r)) {
		return nil, errPCPlain
	}
	code := randomSlug(12)
	now := time.Now()
	l := &pcLink{id: randHex(6), code: code, title: cmp.Or(title, s.File), os: os, text: s.Text, expires: now.Add(pcLinkFor)}
	t.mu.Lock()
	t.pruneLinksLocked(now)
	if len(t.links) >= pcMaxLinks {
		t.mu.Unlock()
		return nil, errors.New("there are already 10 links: remove one first")
	}
	t.links = append(t.links, l)
	t.mu.Unlock()
	addr := strings.TrimRight(base, "/") + "/pc/" + code
	cmd := "irm " + psQuote(addr) + " | iex"
	if os == "linux" {
		cmd = "curl -fsSL " + shQuote(addr) + " | sh"
	}
	return map[string]any{"id": l.id, "command": cmd, "url": addr, "expires": l.expires, "minutes": int(pcLinkFor.Minutes())}, nil
}

// pruneLinksLocked forgets links that ended, a while after, so the page can say what became of them.
func (t *PCTools) pruneLinksLocked(now time.Time) {
	t.links = slices.DeleteFunc(t.links, func(l *pcLink) bool { return now.After(l.expires.Add(pcLinkFor)) })
	for _, l := range t.links {
		if now.After(l.expires) {
			l.text = ""
		}
	}
}

// serveLink hands the script over, once. It says nothing about whether a code was ever right.
func (t *PCTools) serveLink(w http.ResponseWriter, r *http.Request) {
	pubHeaders(w)
	w.Header().Set("Cache-Control", "no-store")
	if !t.Enabled() {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet { // HEAD: something looking at the link must not use it up
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		linkPage(w, http.StatusOK, "One-time link", "This address is for the command on the Tools page: run it in PowerShell or a terminal on the new PC. Opening it here did nothing.")
		return
	}
	if !isHTTPS(r) && !(nearby(r) && homeHost(hostOnly(r.Host))) {
		http.Error(w, "This link only works over https or at home.", http.StatusForbidden)
		return
	}
	now := time.Now()
	code := strings.ToLower(r.PathValue("code"))
	text, title, late := "", "", false
	t.mu.Lock()
	t.pruneLinksLocked(now)
	for _, l := range t.links {
		if l.code != code {
			continue
		}
		title = l.title
		if !l.used.IsZero() || now.After(l.expires) {
			late = true
			break
		}
		text, l.text = l.text, ""
		l.used, l.by = now, clientIP(r)
	}
	t.mu.Unlock()
	if text == "" {
		if late {
			L.Warnf("pctools", "the one-time link for %s was asked for again by %s, and refused", title, clientIP(r))
		}
		http.Error(w, "This link was used already or has expired. Make a new one on the Tools page.", http.StatusNotFound)
		return
	}
	L.Infof("pctools", "the one-time link for %s was used by %s", title, clientIP(r))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(text))
}

// ---------- the API ----------

var errPCLocked = errors.New("this changes what PCs run: enter your code first")

func (t *PCTools) unlocked(s *Session) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	d := time.Until(t.unlock[s.ID])
	if d <= 0 {
		delete(t.unlock, s.ID)
		return 0
	}
	return d
}

// codeKind: what the hub asks for, the authenticator code or, without two-step sign-in, the password.
func (t *PCTools) codeKind() string {
	if t.h.auth.secondStep() != nil {
		return "totp"
	}
	return "password"
}

func (t *PCTools) askCode(w http.ResponseWriter) {
	writeJSON(w, 403, map[string]any{"error": errPCLocked.Error(), "needCode": true, "code": t.codeKind()})
}

// mayRestore: a backup can bring back other scripts and installers, so restoring those is
// changing them. It answers when it says no.
func (t *PCTools) mayRestore(w http.ResponseWriter, s *Session, parts []string) bool {
	if !slices.Contains(parts, "pctools") && !slices.Contains(parts, "pctools-files") {
		return true
	}
	if s.App {
		jsonErr(w, 403, errors.New("the backup has Tools for PCs in it: restore that in a browser signed in to the hub"))
		return false
	}
	if t.unlocked(s) == 0 {
		t.askCode(w)
		return false
	}
	return true
}

func (t *PCTools) routes(mux *http.ServeMux) {
	mux.HandleFunc("/pc/{code}", t.serveLink)

	type handler = func(w http.ResponseWriter, r *http.Request, s *Session) error
	// on: for a signed-in browser only
	on := func(route string, fn handler) {
		mux.HandleFunc(route, t.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !t.Enabled() && !strings.HasSuffix(route, "/unlock") { // restoring a backup needs the code even then
				jsonErr(w, 404, errors.New("Tools is switched off"))
				return
			}
			if s.App {
				jsonErr(w, 403, errors.New("Tools for PCs only works in a browser signed in to the hub, not for apps"))
				return
			}
			if err := fn(w, r, s); err != nil {
				code := 400
				var ce codeErr
				if errors.As(err, &ce) {
					code = ce.code
				}
				if errors.Is(err, errPCLocked) {
					t.askCode(w)
					return
				}
				jsonErr(w, code, err)
			}
		}))
	}
	// guarded: and the code was entered in the last few minutes
	guarded := func(route string, fn handler) {
		on(route, func(w http.ResponseWriter, r *http.Request, s *Session) error {
			if t.unlocked(s) == 0 {
				return errPCLocked
			}
			return fn(w, r, s)
		})
	}

	on("GET /api/pctools", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		writeJSON(w, 200, t.view(s))
		return nil
	})
	on("POST /api/pctools/unlock", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct{ Code string }
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		if err := t.h.checkCode(r, in.Code); err != nil {
			return codeErr{403, err}
		}
		t.mu.Lock()
		now := time.Now()
		for id, end := range t.unlock {
			if now.After(end) {
				delete(t.unlock, id)
			}
		}
		t.unlock[s.ID] = now.Add(pcUnlockFor)
		t.mu.Unlock()
		writeJSON(w, 200, map[string]any{"unlocked": int(pcUnlockFor.Seconds())})
		return nil
	})

	type ask struct {
		Title string `json:"title"`
		Undo  bool   `json:"undo"`
		pcPick
	}
	on("POST /api/pctools/script", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in ask
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		sc, err := t.script(in.Title, in.pcPick, in.Undo)
		if err != nil {
			return err
		}
		writeJSON(w, 200, sc)
		return nil
	})
	on("POST /api/pctools/link", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in ask
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		sc, err := t.script(in.Title, in.pcPick, in.Undo)
		if err != nil {
			return err
		}
		l, err := t.makeLink(r, in.Title, sc, in.OS)
		if err != nil {
			return codeErr{409, err}
		}
		L.Infof("pctools", "%s made a one-time link for %s", who(s), cmp.Or(in.Title, sc.File))
		writeJSON(w, 200, l)
		return nil
	})
	on("DELETE /api/pctools/link/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		t.mu.Lock()
		t.links = slices.DeleteFunc(t.links, func(l *pcLink) bool { return l.id == r.PathValue("id") })
		t.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true})
		return nil
	})

	// ---- apps
	saveApp := func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var a pcApp
		if err := readJSON(r, &a); err != nil {
			return errBadRequest
		}
		if err := checkPCApp(&a); err != nil {
			return err
		}
		a.ID = r.PathValue("id")
		return t.change(w, &a.ID, func() error {
			if a.ID == "" {
				if len(t.d.Apps) >= pcMaxList {
					return errPCFull
				}
				a.ID = "my-" + randHex(5)
				t.d.Apps = append(t.d.Apps, &a)
			} else if i := slices.IndexFunc(t.d.Apps, func(x *pcApp) bool { return x.ID == a.ID }); i >= 0 {
				t.d.Apps[i] = &a
			} else if t.builtIn(a.ID) {
				t.d.Apps = append(t.d.Apps, &a)
			} else {
				return errPCGone
			}
			L.Infof("pctools", "%s saved the app %s", who(s), a.Name)
			return nil
		})
	}
	guarded("POST /api/pctools/apps", saveApp)
	guarded("PUT /api/pctools/apps/{id}", saveApp)
	// removes an app of your own, or puts a built-in one back as it was
	on("DELETE /api/pctools/apps/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		return t.change(w, nil, func() error {
			if !deleteBy(&t.d.Apps, func(a *pcApp) bool { return a.ID == r.PathValue("id") }) {
				return errPCGone
			}
			return nil
		})
	})
	on("PUT /api/pctools/hidden/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct{ Hidden bool }
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		id := r.PathValue("id")
		return t.change(w, &id, func() error {
			if !slices.ContainsFunc(t.listLocked(), func(a pcListed) bool { return a.ID == id }) {
				return errPCGone
			}
			t.d.Hidden = slices.DeleteFunc(t.d.Hidden, func(x string) bool { return x == id })
			if in.Hidden {
				t.d.Hidden = append(t.d.Hidden, id)
			}
			return nil
		})
	})

	// ---- sets
	saveSet := func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in pcSet
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		in.ID, in.Name = r.PathValue("id"), strings.TrimSpace(in.Name)
		if in.Name == "" {
			return errors.New("give the set a name")
		}
		if err := cmp.Or(checkLine("the name", in.Name, 60), checkPick(&in.pcPick)); err != nil {
			return err
		}
		for _, c := range in.Tweaks {
			for _, v := range c.Values {
				if err := checkLine("a setting", v, 2000); err != nil {
					return err
				}
			}
		}
		return t.change(w, &in.ID, func() error {
			if in.ID == "" {
				if len(t.d.Sets) >= pcMaxList {
					return errPCFull
				}
				in.ID = randHex(5)
				t.d.Sets = append(t.d.Sets, &in)
				return nil
			}
			i := slices.IndexFunc(t.d.Sets, func(x *pcSet) bool { return x.ID == in.ID })
			if i < 0 {
				return errPCGone
			}
			t.d.Sets[i] = &in
			return nil
		})
	}
	on("POST /api/pctools/sets", saveSet)
	on("PUT /api/pctools/sets/{id}", saveSet)
	on("DELETE /api/pctools/sets/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		return t.change(w, nil, func() error {
			if !deleteBy(&t.d.Sets, func(x *pcSet) bool { return x.ID == r.PathValue("id") }) {
				return errPCGone
			}
			return nil
		})
	})

	// ---- your own settings scripts
	saveTweak := func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in pcTweak
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		own := pcTweak{ID: r.PathValue("id"), OS: in.OS, Cat: "My scripts", Name: strings.TrimSpace(in.Name), What: strings.TrimSpace(in.What), Admin: in.Admin && in.OS == "windows"}
		if own.OS != "windows" && own.OS != "linux" {
			return errors.New("pick Windows or Linux")
		}
		if own.Name == "" || own.What == "" {
			return errors.New("give it a name, and say what it changes")
		}
		var err error
		if err = cmp.Or(checkLine("the name", own.Name, 80), checkLine("what it changes", own.What, 300)); err != nil {
			return err
		}
		if own.Do, err = checkBody("the script", own.OS, in.Do); err != nil {
			return err
		}
		if own.Undo, err = checkBody("the undo script", own.OS, in.Undo); err != nil {
			return err
		}
		if own.Do == "" {
			return errors.New("the script is empty")
		}
		return t.change(w, &own.ID, func() error {
			if own.ID == "" {
				if len(t.d.Tweaks) >= pcMaxList {
					return errPCFull
				}
				own.ID = "my-" + randHex(5)
				t.d.Tweaks = append(t.d.Tweaks, &own)
			} else if i := slices.IndexFunc(t.d.Tweaks, func(x *pcTweak) bool { return x.ID == own.ID }); i >= 0 {
				t.d.Tweaks[i] = &own
			} else {
				return errPCGone
			}
			L.Infof("pctools", "%s saved the script %s", who(s), own.Name)
			return nil
		})
	}
	guarded("POST /api/pctools/tweaks", saveTweak)
	guarded("PUT /api/pctools/tweaks/{id}", saveTweak)
	on("DELETE /api/pctools/tweaks/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		return t.change(w, nil, func() error {
			if !deleteBy(&t.d.Tweaks, func(x *pcTweak) bool { return x.ID == r.PathValue("id") }) {
				return errPCGone
			}
			return nil
		})
	})

	t.checklistRoutes(on)
	t.fileRoutes(on, guarded)
}

var (
	errBadRequest = codeErr{400, errors.New("bad request")}
	errPCGone     = codeErr{404, errors.New("it isn't there any more: reload the page")}
	errPCFull     = codeErr{409, fmt.Errorf("%d at most: delete some first", pcMaxList)}
)

// codeErr is an error with the HTTP status it answers with.
type codeErr struct {
	code int
	error
}

func (e codeErr) Unwrap() error { return e.error }

func deleteBy[T any](list *[]T, is func(T) bool) bool {
	n := len(*list)
	*list = slices.DeleteFunc(*list, is)
	return len(*list) < n
}

// change runs fn with the data locked, saves, and answers.
func (t *PCTools) change(w http.ResponseWriter, id *string, fn func() error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := fn(); err != nil {
		return err
	}
	if err := t.saveLocked(); err != nil {
		return codeErr{500, err}
	}
	out := map[string]any{"ok": true}
	if id != nil {
		out["id"] = *id // set by fn for something new
	}
	writeJSON(w, 200, out)
	return nil
}

func (t *PCTools) view(s *Session) map[string]any {
	left := t.unlocked(s)
	files := t.fileView()
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.pruneLinksLocked(now)
	links := []map[string]any{}
	for _, l := range t.links {
		m := map[string]any{"id": l.id, "title": l.title, "os": l.os, "expires": l.expires}
		if !l.used.IsZero() {
			m["used"], m["by"] = l.used, l.by
		}
		links = append(links, m)
	}
	zones := make([]string, 0, len(t.zones))
	for z := range t.zones {
		zones = append(zones, z)
	}
	slices.Sort(zones)
	return map[string]any{
		"apps": t.listLocked(), "tweaks": t.allTweaksLocked(), "zones": zones, "sets": orEmpty(t.d.Sets),
		"steps": orEmpty(t.d.Steps), "pcs": orEmpty(t.d.PCs), "files": files, "links": links,
		"unlocked": int(left.Seconds()), "code": t.codeKind(),
	}
}

func orEmpty[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

// ---------- the checklist ----------

func (t *PCTools) checklistRoutes(on func(string, func(http.ResponseWriter, *http.Request, *Session) error)) {
	saveStep := func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in pcStep
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		in.ID, in.Title, in.URL = r.PathValue("id"), strings.TrimSpace(in.Title), strings.TrimSpace(in.URL)
		if !slices.Contains([]string{"windows", "linux", "both"}, in.OS) {
			return errors.New("pick Windows, Linux or both")
		}
		if in.Title == "" {
			return errors.New("say what to do")
		}
		var err error
		if err = checkLine("the step", in.Title, 200); err != nil {
			return err
		}
		if in.Notes, err = checkBody("the note", "", in.Notes); err != nil {
			return err
		}
		if in.Cmd, err = checkBody("the command", "", in.Cmd); err != nil {
			return err
		}
		if in.URL != "" && !strings.HasPrefix(in.URL, "#/") {
			if in.URL, err = checkTarget(in.URL); err != nil {
				return fmt.Errorf("the link: %w", err)
			}
		}
		left := t.unlocked(s)
		return t.change(w, &in.ID, func() error {
			i := slices.IndexFunc(t.d.Steps, func(x *pcStep) bool { return x.ID == in.ID })
			if in.ID != "" && i < 0 {
				return errPCGone
			}
			old := pcStep{}
			if i >= 0 {
				old = *t.d.Steps[i]
			}
			// a command is copied into a terminal, and a link leads to what gets installed
			if left == 0 && (in.Cmd != "" && in.Cmd != old.Cmd || in.URL != "" && in.URL != old.URL) {
				return errPCLocked
			}
			if i >= 0 {
				t.d.Steps[i] = &in
				return nil
			}
			if len(t.d.Steps) >= pcMaxList {
				return errPCFull
			}
			in.ID = randHex(5)
			t.d.Steps = append(t.d.Steps, &in)
			return nil
		})
	}
	on("POST /api/pctools/steps", saveStep)
	on("PUT /api/pctools/steps/{id}", saveStep)
	on("DELETE /api/pctools/steps/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		return t.change(w, nil, func() error {
			id := r.PathValue("id")
			if !deleteBy(&t.d.Steps, func(x *pcStep) bool { return x.ID == id }) {
				return errPCGone
			}
			for _, p := range t.d.PCs {
				delete(p.Done, id)
			}
			return nil
		})
	})
	on("PUT /api/pctools/order", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct{ Order []string }
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		return t.change(w, nil, func() error {
			place := map[string]int{}
			for i, id := range in.Order {
				place[id] = i + 1
			}
			// a step added on another device meanwhile isn't in the list: it goes to the end
			slices.SortStableFunc(t.d.Steps, func(a, b *pcStep) int {
				return cmp.Compare(cmp.Or(place[a.ID], 1<<30), cmp.Or(place[b.ID], 1<<30))
			})
			return nil
		})
	})

	savePC := func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct{ Name, OS string }
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" {
			return errors.New("give the PC a name")
		}
		if err := checkLine("the name", in.Name, 60); err != nil {
			return err
		}
		if in.OS != "windows" && in.OS != "linux" {
			return errors.New("pick Windows or Linux")
		}
		id := cmp.Or(r.PathValue("id"), randHex(5))
		return t.change(w, &id, func() error {
			if r.PathValue("id") == "" {
				if len(t.d.PCs) >= pcMaxList {
					return errPCFull
				}
				t.d.PCs = append(t.d.PCs, &pcPC{ID: id, Name: in.Name, OS: in.OS, Created: time.Now(), Done: map[string]time.Time{}})
				return nil
			}
			i := slices.IndexFunc(t.d.PCs, func(p *pcPC) bool { return p.ID == id })
			if i < 0 {
				return errPCGone
			}
			t.d.PCs[i].Name, t.d.PCs[i].OS = in.Name, in.OS
			return nil
		})
	}
	on("POST /api/pctools/pcs", savePC)
	on("PUT /api/pctools/pcs/{id}", savePC)
	on("DELETE /api/pctools/pcs/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		return t.change(w, nil, func() error {
			if !deleteBy(&t.d.PCs, func(p *pcPC) bool { return p.ID == r.PathValue("id") }) {
				return errPCGone
			}
			return nil
		})
	})
	on("PUT /api/pctools/pcs/{id}/steps/{step}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct{ Done bool }
		if err := readJSON(r, &in); err != nil {
			return errBadRequest
		}
		step := r.PathValue("step")
		return t.change(w, nil, func() error {
			i := slices.IndexFunc(t.d.PCs, func(p *pcPC) bool { return p.ID == r.PathValue("id") })
			if i < 0 || !slices.ContainsFunc(t.d.Steps, func(x *pcStep) bool { return x.ID == step }) {
				return errPCGone
			}
			p := t.d.PCs[i]
			if p.Done == nil {
				p.Done = map[string]time.Time{}
			}
			if in.Done {
				p.Done[step] = time.Now()
			} else {
				delete(p.Done, step)
			}
			return nil
		})
	})
}
