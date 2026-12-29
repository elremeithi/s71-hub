package main

// More people than the owner. The owner is who the container settings name; everyone else is made
// in Settings, People, and picks their own password with an invitation link that works once.
//
// Each person has a small hub of their own (a Hub with main set): their own clipboard, calendars,
// podcasts, links, timeline and DialDeck, kept in config/people/<id>/, and nobody else's. The
// owner's hub never sees their sign-in (auth.go), so all of it is closed to them; what they may
// open is what their own hub serves, service by service, as the owner allowed.

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/argon2"
)

// Person is someone else who signs in here.
type Person struct {
	ID   string `json:"id"`
	User string `json:"user"`           // what they sign in with; it stays the same
	Name string `json:"name,omitempty"` // what the lists show
	Pass string `json:"pass,omitempty"` // argon2id; empty until they used their invitation
	TOTP string `json:"totp,omitempty"` // their authenticator app's secret
	Off  bool   `json:"off,omitempty"`
	// Folder is where their files are, inside Shelf's share; empty: People/<username>.
	Folder string `json:"folder,omitempty"`
	// AppPass is the hash of the password they made for Shelf's folder sync, which can't ask for a
	// code. Outs counts how often they were signed out everywhere: Shelf's own sign-ins, which
	// aren't in the hub's list, end with it (people_apps.go).
	AppPass string `json:"appPass,omitempty"`
	Outs    int    `json:"outs,omitempty"`
	// May lists the services open to them (personServices).
	May []string `json:"may"`
	// Doors are the other sites and apps open to them, by id: behind the gateway (gateway.go), and
	// the ones that sign in with RaidPilot (oidc.go). Those tell people apart by the address, so only
	// the owner sets it.
	Doors       []string  `json:"doors,omitempty"`
	Mail        string    `json:"mail,omitempty"`
	Invite      string    `json:"invite,omitempty"` // the hash of their link's key
	InviteUntil time.Time `json:"inviteUntil,omitzero"`
	Created     time.Time `json:"created"`
}

func (p Person) shown() string { return cmp.Or(p.Name, p.User) }

const (
	clipApp       = "clip"
	peopleMost    = 50
	inviteDays    = 7
	personPassMin = 10
	peopleKept    = 30 * 24 * time.Hour // what a removed person had is kept this long
	peoplePart    = "people"
)

// personServices are the services a person can have, each with data of their own. The ones with a
// note are the owner's, shared (people_shared.go).
var personServices = []personService{
	{clipApp, "Clipboard", ""},
	{"shelf", "Shelf", ""},
	{"flowchat", "Flowchat", "Together with Shelf they get Notes too: files in a folder of their own."},
	{"office", "Office", ""},
	{"pdfcraft", "PdfCraft", ""},
	{"arrdeck", "ArrDeck", "Your movies and shows. They can look, add titles and have them searched for. They can't delete anything, or see manga, indexers and settings."},
	{"torrents", "Torrents", "They search with your indexers and download with your qBittorrent, into a folder of their own. They see and remove only what they added."},
	{calendarsApp, "Calendar & contacts", ""},
	{documentsApp, "Documents", ""},
	{"podcasts", "Podcasts", ""},
	{"links", "Reader & Links", ""},
	{"timeline", "Timeline", ""},
	{placesApp, "Places", ""},
	{"dialdeck", "DialDeck", ""},
}

type personService struct{ id, name, note string }

func isPersonService(id string) bool {
	return slices.ContainsFunc(personServices, func(s personService) bool { return s.id == id })
}

var (
	errOwnerSets = errors.New("only the owner of this RaidPilot can change this")
	errOwnerOnly = errors.New("only the owner of this RaidPilot can open this")
	errNotYours  = errors.New("this isn't open to you: ask the owner of this RaidPilot")
	errNoPerson  = errors.New("no such person")
	rePersonUser = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)
)

// ---------- passwords ----------

// Argon2id with the numbers OWASP gives for it: 19 MiB, two passes, one thread.
const argonMem, argonTime, argonLen = 19 * 1024, 2, 32

// argonTurns keeps a flood of sign-ins from taking all the memory: a few are checked at a time.
var argonTurns = make(chan struct{}, 4)

func argonKey(pass string, salt []byte) []byte {
	argonTurns <- struct{}{}
	defer func() { <-argonTurns }()
	return argon2.IDKey([]byte(pass), salt, argonTime, argonMem, 1, argonLen)
}

func hashPassword(pass string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	b := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=1$%s$%s", argon2.Version, argonMem, argonTime, b.EncodeToString(salt), b.EncodeToString(argonKey(pass, salt)))
}

// noPassword is the hash of nothing anyone knows: checked where there's none, so that an answer
// takes as long for a name nobody has as for one somebody has.
var noPassword = sync.OnceValue(func() string { return hashPassword(randHex(32)) })

// checkPassword compares a password with its hash. An empty hash never matches.
func checkPassword(hash, pass string) bool {
	known := hash != ""
	if !known {
		hash = noPassword()
	}
	p := strings.Split(hash, "$")
	if len(p) != 6 || p[1] != "argon2id" || p[2] != fmt.Sprintf("v=%d", argon2.Version) || p[3] != fmt.Sprintf("m=%d,t=%d,p=1", argonMem, argonTime) {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(p[4])
	want, err2 := base64.RawStdEncoding.DecodeString(p[5])
	if err1 != nil || err2 != nil || len(want) != argonLen || len(pass) > 1024 {
		return false
	}
	return subtle.ConstantTimeCompare(argonKey(pass, salt), want) == 1 && known
}

// ---------- everyone ----------

// People are the hubs of everyone but the owner.
type People struct {
	h    *Hub       // the owner's
	work sync.Mutex // one change of who there is at a time
	mu   sync.Mutex
	hubs map[string]*personHub // by id
}

type personHub struct {
	*Hub
	p     Person // under People.mu
	slot  int    // which two ports their apps have
	shelf string // what their Shelf was started with, under People.mu
	notes string // the folder their Flowchat was told to keep notes in, "-" for none, under People.mu
	own   *http.ServeMux
	parts []personPart
	stop  context.CancelFunc
	codes struct { // an authenticator app being set up
		sync.Mutex
		secret string
		until  time.Time
	}
}

// personPart is one service's routes, for whoever it's open to.
type personPart struct {
	id     string
	mux    *http.ServeMux
	shared bool // the owner's: it's shut as soon as the owner's is off (their own say so themselves)
}

func newPeople(h *Hub) *People { return &People{h: h, hubs: map[string]*personHub{}} }

func (p *People) root() string { return filepath.Join(p.h.cfg.ConfigDir, "people") }
func (p *People) kept() string { return filepath.Join(p.h.cfg.ConfigDir, "people-removed") }

// Apply makes the hubs match who there is now: after a start, a change and a restore.
func (p *People) Apply() {
	if p == nil {
		return
	}
	p.work.Lock()
	defer p.work.Unlock()
	list := p.h.store.Get().People
	p.h.auth.cover.Store(len(list) > 0)
	is := map[string]bool{}
	for _, x := range list {
		is[x.ID] = true
		p.mu.Lock()
		o := p.hubs[x.ID]
		if o != nil {
			o.p = x
		}
		p.mu.Unlock()
		if o != nil {
			continue
		}
		if strings.EqualFold(x.User, p.h.cfg.User) {
			L.Warnf("people", "%s can't sign in: the container settings give the owner the same username now", x.User)
		}
		o, err := p.open(x)
		if err != nil {
			L.Errorf("people", "%s can't sign in: %v", x.User, err)
			continue
		}
		p.mu.Lock()
		p.hubs[x.ID] = o
		p.mu.Unlock()
		o.start()
	}
	p.mu.Lock()
	var gone []*personHub
	for id, o := range p.hubs {
		if !is[id] {
			gone = append(gone, o)
			delete(p.hubs, id)
		}
	}
	p.mu.Unlock()
	for _, o := range gone {
		o.close()
	}
	// Someone who isn't there any more, or is switched off, has no sign-in either.
	off := map[string]bool{}
	for _, x := range list {
		off[x.ID] = x.Off
	}
	p.h.auth.endAll(func(id string) bool { return id != "" && (!is[id] || off[id]) })
	p.h.auth.keepGates(p.h.mayEnter)
	for _, o := range p.each() { // and what they had open live ends
		if off[o.person] || !o.may(clipApp) {
			o.clip.kickAll()
		}
		o.followApps()
	}
}

// Close ends everybody's hub: before the program ends, and while their data is replaced.
func (p *People) Close() {
	if p == nil {
		return
	}
	p.work.Lock()
	defer p.work.Unlock()
	p.mu.Lock()
	all := p.hubs
	p.hubs = map[string]*personHub{}
	p.mu.Unlock()
	var wg sync.WaitGroup
	for _, o := range all {
		wg.Go(o.close)
	}
	wg.Wait()
}

// each is everybody's hub, in the order of their names, the ones switched off too.
func (p *People) each() []*personHub {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]*personHub, 0, len(p.hubs))
	for _, o := range p.hubs {
		out = append(out, o)
	}
	slices.SortFunc(out, func(a, b *personHub) int { return cmp.Compare(a.p.User, b.p.User) })
	return out
}

func (p *People) all() []*Hub {
	var out []*Hub
	for _, o := range p.each() {
		out = append(out, o.Hub)
	}
	return out
}

// byID is a person's hub, unless they're switched off.
func (p *People) byID(id string) *personHub {
	if p == nil || id == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if o := p.hubs[id]; o != nil && !o.p.Off {
		return o
	}
	return nil
}

func (p *People) byUser(user string) *personHub {
	user = strings.TrimSpace(user)
	if p == nil || strings.EqualFold(user, p.h.cfg.User) { // the owner's, even if they took a name somebody had
		return nil
	}
	for _, o := range p.each() {
		if strings.EqualFold(o.cfg.User, user) {
			return p.byID(o.person)
		}
	}
	return nil
}

// person is what is known of someone now.
func (p *People) person(id string) (Person, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if o := p.hubs[id]; o != nil {
		return o.p, !o.p.Off
	}
	return Person{}, false
}

// change edits one person and has it work at once.
func (p *People) change(id string, fn func(*Person) error) error {
	err := p.h.store.Update(func(st *State) error {
		for i := range st.People {
			if st.People[i].ID == id {
				return fn(&st.People[i])
			}
		}
		return errNoPerson
	})
	if err == nil {
		p.Apply()
	}
	return err
}

// top is the owner's hub.
func (h *Hub) top() *Hub { return cmp.Or(h.main, h) }

// at is the hub of the person with this name, or this one when nobody else has it.
func (h *Hub) at(user string) *Hub {
	if o := h.top().people.byUser(user); o != nil {
		return o.Hub
	}
	return h
}

// by names a person in the log's lines; the owner needs no name there.
func (h *Hub) by() string {
	if h.main == nil {
		return ""
	}
	return h.cfg.User + ", "
}

// done closes when this hub does: a removed person's. The owner's never does.
func (h *Hub) done() <-chan struct{} {
	if h.life == nil {
		return nil
	}
	return h.life.Done()
}

// ---------- one person's hub ----------

func (p *People) open(x Person) (*personHub, error) {
	if !rePersonID.MatchString(x.ID) {
		return nil, errors.New("their id isn't one of this hub's")
	}
	m := p.h
	cfg := *m.cfg
	cfg.ConfigDir, cfg.BackupDir = filepath.Join(p.root(), x.ID), ""
	cfg.User, cfg.Password, cfg.TOTPSecret, cfg.BackupPassword = x.User, "", "", ""
	cfg.Secret = randHex(32)
	dir := filepath.Join(cfg.ConfigDir, "hub")
	for _, d := range []struct {
		path string
		mode os.FileMode
	}{{p.root(), 0o711}, {cfg.ConfigDir, 0o711}, {dir, 0o700}} { // the apps, which aren't root, go through the first two
		if err := os.MkdirAll(d.path, d.mode); err != nil {
			return nil, err
		}
		_ = os.Chmod(d.path, d.mode)
	}
	store, err := openStore(filepath.Join(dir, "state.json"))
	if err != nil {
		return nil, fmt.Errorf("their settings can't be read: %w", err)
	}
	cfg.AppKey = loadAppKey(filepath.Join(dir, "app-login.key"))
	o := &personHub{p: x, slot: p.freeSlot()}
	life, stop := context.WithCancel(context.Background())
	h := &Hub{cfg: &cfg, store: store, main: m, person: x.ID, firewall: m.firewall, life: life}
	o.Hub, o.stop = h, stop
	h.may = func(id string) bool {
		x, ok := p.person(h.person)
		return ok && slices.Contains(x.May, id)
	}
	h.auth = m.auth.forPerson(x.ID, &cfg, func() (Person, bool) { return p.person(x.ID) })
	o.setApps()
	h.office = newOffice(h)
	h.pdfcraft = newPDFCraft(h)
	h.dialdeck = newDialDeck(h)
	h.calendars = newCalendars(h)
	h.podcasts = newPodcasts(h)
	h.links = newLinks(h)
	h.timeline = newTimeline(h)
	h.places = newPlaces(h)
	h.places.join()
	h.documents = newDocuments(h)
	h.search = newOneSearch(h)
	h.clip = newClipboard(h)
	if err := h.clip.loadImages(filepath.Join(dir, "clip-images")); err != nil {
		L.Warnf("people", "%s: clipboard images: %v", x.User, err)
	}
	h.logins = newLogins(h)
	part := func(id string, routes func(*http.ServeMux)) {
		mux := http.NewServeMux()
		routes(mux)
		o.parts = append(o.parts, personPart{id, mux, id == "arrdeck" || id == "torrents"})
	}
	part(clipApp, h.clipRoutes)
	part("shelf", func(mux *http.ServeMux) { h.personApp(mux, "shelf"); h.shareShelfRoutes(mux) })
	part("flowchat", func(mux *http.ServeMux) { h.personApp(mux, "flowchat"); h.shareFlowchatRoutes(mux) })
	part("office", h.office.routes)
	part("pdfcraft", h.pdfcraft.routes)
	part("arrdeck", o.arrRoutes)
	part("torrents", o.torrentRoutes)
	part(calendarsApp, h.calendars.routes)
	part("podcasts", h.podcasts.routes)
	part("links", h.links.routes)
	part("timeline", h.timeline.routes)
	part(placesApp, h.places.routes)
	part(documentsApp, h.documents.routes)
	part("dialdeck", h.dialdeck.routes)
	o.own = http.NewServeMux()
	o.routes(o.own)
	h.piecesRoutes(o.own)
	return o, nil
}

func (o *personHub) start() {
	go o.links.Run(o.life)
	go o.timeline.Run(o.life)
	go o.documents.Run(o.life)
	go o.calendars.hol.run(o.life)
	go o.restApps()
}

func (o *personHub) close() {
	o.stop()
	o.apps.haltAll()
	o.clip.kickAll()
	o.links.mu.Lock()
	if o.links.save != nil { // what was about to be kept
		_ = o.links.saveLocked()
	}
	o.links.mu.Unlock()
}

// ServeHTTP answers a request that came with this person's sign-in, or their device's password.
func (o *personHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, pat := o.own.Handler(r); pat != "" {
		o.own.ServeHTTP(w, r)
		return
	}
	for _, x := range o.parts {
		if _, pat := x.mux.Handler(r); pat != "" {
			if !o.may(x.id) || x.shared && !o.open(x.id) {
				notYours(w, r)
				return
			}
			x.mux.ServeHTTP(w, r)
			return
		}
	}
	notYours(w, r)
}

// notYours refuses what isn't open to a person: with a page where they'd see one.
func notYours(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || r.Method != http.MethodGet && r.Method != http.MethodHead || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		jsonErr(w, http.StatusForbidden, errNotYours)
		return
	}
	linkPage(w, http.StatusForbidden, "Not open to you", `Ask the owner of this RaidPilot. <a href="/">Back to yours</a>`)
}

// notOwners is what a person sees at an address of its own that is the owner's.
func notOwners(w http.ResponseWriter, what string) {
	linkPage(w, http.StatusForbidden, "Not open to you", html.EscapeString(what)+" is only for the owner of this RaidPilot. To sign in as the owner here, sign out in RaidPilot first.")
}

// ---------- whose request it is ----------

// everybodys are the paths that belong to nobody in particular: signing in and out, and what the
// owner's hub shows anyone. They're answered by the owner's hub whoever is signed in.
var everybodys = func() *http.ServeMux {
	mux := http.NewServeMux()
	for _, p := range []string{
		"/healthz", "/assets/", "/manifest.webmanifest", "/sw.js", "/login/approve", "/status", "/status/data",
		"/api/config", "/api/login", "/api/login/request", "/api/login/request/wait", "/api/login/request/cancel", "/api/login/wait",
		"/api/login/passkey/begin", "/api/login/passkey/finish", "/api/app/login", "/api/phone-claim",
		"/join", "/api/join", "/api/join/look", "/gate/", "/oidc/", "/s/", "/qr/",
		"/dialdeck/connect", "/index.php/login/", "/status.php", "/.well-known/",
	} {
		mux.HandleFunc(p, func(http.ResponseWriter, *http.Request) {})
	}
	return mux
}()

// Wrap sends each request to the hub of whoever it comes from, and next is the owner's.
func (p *People) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o, device := p.device(r); device {
			if o != nil {
				o.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r) // the owner's device, or nobody's: it's refused there
			return
		}
		id := p.h.auth.whose(r)
		if id == "" {
			if o := p.shelfDevice(r); o != nil {
				o.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if _, pat := everybodys.Handler(r); pat != "" {
			next.ServeHTTP(w, r)
			return
		}
		if o := p.byID(id); o != nil {
			o.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r) // switched off a moment ago: not signed in
	})
}

// device finds whose device or app this is, for the services that devices sign in to with a
// password of their own. ok says whether the path is one of those.
func (p *People) device(r *http.Request) (o *personHub, ok bool) {
	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, "/dialdeck/dav/"), strings.HasPrefix(path, "/dialdeck/backups"):
	case strings.HasPrefix(path, "/index.php/apps/"), strings.HasPrefix(path, "/api/2/"), strings.HasPrefix(path, "/subscriptions/"):
		if c, err := r.Cookie("sessionid"); err == nil && r.Header.Get("Authorization") == "" {
			for _, x := range p.each() {
				if x.podcasts.hasSession(c.Value) {
					return p.byID(x.person), true
				}
			}
			return nil, true
		}
	case strings.HasPrefix(path, calPrefix+"/"):
		for _, x := range p.each() { // the password alone says whose it is
			if _, ok := x.calendars.device(r); ok {
				return p.byID(x.person), true
			}
		}
		return nil, true
	default:
		return nil, false
	}
	if user, _, ok := r.BasicAuth(); ok {
		return p.byUser(user), true
	}
	return nil, true
}

// ---------- a person's own pages ----------

func (o *personHub) routes(mux *http.ServeMux) {
	h := o.Hub
	static, _ := fs.Sub(webFS, "web")
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { serveFile(w, static, "index.html") })
	h.search.routes(mux)
	mux.HandleFunc("GET /api/me", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		x, _ := h.main.people.person(h.person)
		on := func(id string) map[string]any { return map[string]any{"enabled": o.open(id)} }
		writeJSON(w, 200, map[string]any{
			"person": true, "user": x.User, "name": x.shown(), "version": hubVersion(), "session": s.ID, "menu": searchFirst(r, h.menu()), "apps": o.appList(), "office": on("office"), "pdfcraft": on("pdfcraft"), "torrents": on("torrents"),
			"doors": h.main.doorsOf(x), "clip": on(clipApp), "calendars": on(calendarsApp), "podcasts": on("podcasts"), "links": on("links"), "timeline": on("timeline"), placesApp: on(placesApp), documentsApp: on(documentsApp), "dialdeck": on("dialdeck"),
		})
	}))
	h.menuRoute(mux)
	h.sessionRoutes(mux)
	mux.HandleFunc("GET /api/share/targets", h.api(h.apiShareTargets))
	h.loginRoutes(mux)
	// The phone app asks for prompts; the ones it approves with a fingerprint are the owner's.
	mux.HandleFunc("GET /api/approvals", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, map[string]any{"pending": []any{}, "recent": []any{}, "phones": 0})
	}))
	// The apps to install are the same ones for everybody.
	mux.HandleFunc("GET /api/downloads", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) { h.main.downloads.apiList(w, r, s) }))
	mux.HandleFunc("GET /api/downloads/{id}", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) { h.main.downloads.apiGet(w, r, s) }))
	o.accountRoutes(mux)
}

// open says whether a service is there for this person now.
func (o *personHub) open(id string) bool {
	switch id {
	case clipApp:
		return o.may(id)
	case calendarsApp:
		return o.calendars.Enabled()
	}
	return o.serviceOn(id)
}

func (h *Hub) personMenu() []MenuItem {
	out := []MenuItem{}
	for _, id := range h.menuOrder() {
		if id == notesApp {
			if h.notesOn() {
				out = append(out, notesItem())
			}
			continue
		}
		on := h.serviceOn(id)
		if id == calendarsApp {
			on = h.calendars.Enabled()
		}
		if on {
			i := slices.IndexFunc(personServices, func(s personService) bool { return s.id == id })
			m := MenuItem{ID: id, Name: personServices[i].name}
			if h.apps.Get(id) != nil || id == "arrdeck" {
				m.Path = "/app/" + id + "/"
			}
			out = append(out, m)
		}
	}
	return out
}

func personMenuIDs() []string {
	var out []string
	for _, s := range personServices {
		if s.id != clipApp { // it's among the settings, as for the owner
			out = append(out, s.id)
		}
		if s.id == "flowchat" {
			out = append(out, notesApp)
		}
	}
	return out
}

// ---------- the internet for people ----------

// web fetches what a page asks for: feeds and pictures. For everyone but the owner it reaches the
// internet only, so nobody can look around the home network through the hub.
func (h *Hub) web(timeout time.Duration) *http.Client {
	if h.main == nil {
		return &http.Client{Timeout: timeout}
	}
	d := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		a, err := netip.ParseAddrPort(address)
		if err != nil || !publicAddr(a.Addr()) {
			return errors.New("that address isn't on the internet")
		}
		return nil
	}}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{DialContext: d.DialContext, ForceAttemptHTTP2: true,
		MaxIdleConns: 20, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 60 * time.Second}}
}

var notPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24",
		"192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3",
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20", // tunnels carry a home address inside
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

var publicSix = netip.MustParsePrefix("2000::/3")

// publicAddr says whether an address is on the internet, not at home, on this machine or in a VPN.
func publicAddr(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	if !a.IsValid() || a.Is6() && !publicSix.Contains(a) {
		return false
	}
	return !slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(a) })
}
