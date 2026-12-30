// RaidPilot: one container that runs Dashboard, Shelf, Syncking, FastDAV, Flowchat and DialDeck
// behind a single sign-in, with one menu, per-app and full backups.
//
// The hub is the only process that listens on the network for the web UI. Each app runs as a child
// process bound to 127.0.0.1 and is reached through the hub's reverse proxy at /app/<id>/. The hub
// adds a per-boot secret header (X-S71-Hub) to proxied requests; apps trust a request only when it
// carries that secret, so the hub's sign-in is the only one.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var version = "dev"

// build is the image's build number, counting up with every published image (set by the Docker build).
var build = ""

type Config struct {
	Listen         string
	ConfigDir      string
	BackupDir      string
	AppsDir        string
	User           string
	Password       string
	TOTPSecret     string
	MenuOrder      []string
	PUID, PGID     int
	Umask          int
	BackupPassword string
	CookieSecure   bool
	Secret         string // per boot, shared with the apps
	AppKey         string // kept: the apps' internal sign-ins stay the same across restarts
}

func env(k, def string) string {
	if f := os.Getenv(k + "_FILE"); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	if v, ok := os.LookupEnv(k); ok && v != "" {
		return v
	}
	return def
}

func envBool(k string, def bool) bool {
	switch strings.ToLower(env(k, "")) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return def
}

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(env(k, "")); err == nil {
		return n
	}
	return def
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func loadConfig() *Config {
	um, err := strconv.ParseInt(env("UMASK", "000"), 8, 32)
	if err != nil {
		um = 0
	}
	c := &Config{
		Listen:         env("HUB_LISTEN", ":8080"),
		ConfigDir:      env("HUB_CONFIG_DIR", "/config"),
		BackupDir:      env("HUB_BACKUP_DIR", "/backups"),
		AppsDir:        env("HUB_APPS_DIR", "/opt/s71/apps"),
		User:           env("HUB_USER", "admin"),
		Password:       env("HUB_PASSWORD", ""),
		TOTPSecret:     env("HUB_TOTP_SECRET", ""),
		PUID:           envInt("PUID", 99),
		PGID:           envInt("PGID", 100),
		Umask:          int(um),
		BackupPassword: env("BACKUP_PASSWORD", ""),
		CookieSecure:   envBool("HUB_COOKIE_SECURE", false),
		Secret:         randHex(32),
	}
	for _, id := range strings.Split(env("HUB_MENU_ORDER", ""), ",") {
		if id = strings.TrimSpace(strings.ToLower(id)); id != "" {
			c.MenuOrder = append(c.MenuOrder, id)
		}
	}
	return c
}

// ---------- persistent state (things changed in the UI, not in the container settings) ----------

type DeviceToken struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Hash     string    `json:"hash"` // sha256 of the token
	Hint     string    `json:"hint"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"lastUsed,omitempty"`
}

type DialDeckState struct {
	Storage    string        `json:"storage"` // "hub" (built in) or "webdav"
	DavURL     string        `json:"davUrl,omitempty"`
	DavUser    string        `json:"davUser,omitempty"`
	DavPass    string        `json:"davPass,omitempty"`
	Folder     string        `json:"folder,omitempty"`
	Passphrase string        `json:"passphrase,omitempty"`
	ShotsMode  string        `json:"shotsMode"` // off | browserless | cdp
	ShotsURL   string        `json:"shotsUrl,omitempty"`
	ShotsToken string        `json:"shotsToken,omitempty"`
	Devices    []DeviceToken `json:"devices"`
}

type BackupState struct {
	Nightly bool   `json:"nightly"` // automatic backups on (named before there was a choice of how often)
	At      string `json:"at"`      // HH:MM
	// Every is how often: 1h, 3h, 6h or 12h (starting at At's time), daily, weekly (on Day:
	// 0 Sunday … 6 Saturday) or monthly (on Day: 1-28). Empty means daily.
	Every         string `json:"every,omitempty"`
	Day           int    `json:"day,omitempty"`
	Keep          int    `json:"keep"`
	IncludeShares bool   `json:"includeShares"`
}

type State struct {
	MenuMode    MenuMode         `json:"menuMode"`
	ImageUpdate imageUpdateState `json:"imageUpdate,omitzero"`

	MenuOrder  []string      `json:"menuOrder,omitempty"`
	Backup     BackupState   `json:"backup"`
	DialDeck   DialDeckState `json:"dialdeck"`
	Firewall   FirewallState `json:"firewall"`
	Public     PublicState   `json:"public"`
	Clip       ClipState     `json:"clip"`
	Logs       LogsState     `json:"logs"`
	AI         AIState       `json:"ai"`
	Import     ImportState   `json:"import"`
	Panic      PanicState    `json:"panic"`
	UnlockKeys []UnlockKey   `json:"unlockKeys,omitempty"`
	Approvals  ApprovalState `json:"approvals"`
	Login      LoginState    `json:"login"`
	Pihole     PiholeState   `json:"pihole"`
	Nginx      NginxState    `json:"nginx,omitzero"`
	Photos     PhotosState   `json:"photos,omitzero"`
	Mail       MailState     `json:"mail"`
	Torrents   TorrentsState `json:"torrents"`
	WG         WGState       `json:"wireguard"`
	DNS        DNSState      `json:"privateDNS"`
	Links      LinksState    `json:"links"`
	Timeline   TimelineState `json:"timeline"`
	Gateway    GatewayState  `json:"gateway"`
	OIDC       OIDCState     `json:"oidc"` // apps that sign in with RaidPilot (oidc.go)
	SMB        SMBState      `json:"smb"`
	Off        []string      `json:"off,omitempty"` // services switched off in the hub (services.go)

	SyncServer SyncServerState `json:"syncServer"`
	Browser    BrowserState    `json:"browser"`
	Offsite    OffsiteState    `json:"offsite"`
	Check      CheckState      `json:"check,omitzero"` // the nightly check (nightcheck.go)
	Drop       DropState       `json:"drop"`
	ApkClean   ApkCleanState   `json:"apkclean,omitzero"`
	Calendars  CalendarsState  `json:"calendars"`
	Guides     GuidesState     `json:"guides,omitzero"`  // the setup guides (guides.go)
	People     []Person        `json:"people,omitempty"` // everyone but the owner (people.go)
}

type Store struct {
	mu   sync.Mutex
	path string
	s    State
}

func openStore(path string) (*Store, error) {
	st := &Store{path: path, s: State{
		Backup:   BackupState{Nightly: true, At: "03:00", Keep: 7},
		DialDeck: DialDeckState{Storage: "hub", Folder: "DialDeck", ShotsMode: "off"},
	}}
	b, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(b, &st.s); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return st, nil
}

// Get returns a copy of the state.
func (st *Store) Get() State {
	st.mu.Lock()
	defer st.mu.Unlock()
	b, _ := json.Marshal(st.s)
	var c State
	_ = json.Unmarshal(b, &c)
	return c
}

// Update changes the state under the lock and saves it atomically.
func (st *Store) Update(fn func(*State) error) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := fn(&st.s); err != nil {
		return err
	}
	return writeFileAtomic(st.path, mustJSON(st.s), 0o600)
}

func mustJSON(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return b
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---------- main ----------

type Hub struct {
	s61       s61Receiver
	pairing   phonePairs
	folderTx  http.Handler // restricted paired-folder transfers, never exposed to ordinary app tokens
	mux       http.Handler // the hub's routes, for the sign-in on apps' own ports
	panic     *Panic
	approvals *Approvals
	logins    *Logins
	gateway   *Gateway
	oidc      *OIDC
	relay     *RelayClient
	cfg       *Config
	store     *Store
	auth      *Auth
	apps      *Supervisor
	dialdeck  *DialDeck
	downloads *Downloads
	podcasts  *Podcasts
	office    *Office
	pdfcraft  *Office
	arrdeck   *ArrDeck
	backups   *Backups
	sampler   *Sampler
	guard     *Guard
	transfers *Transfers
	firewall  *Firewall
	status    *StatusPage
	clip      *Clipboard
	ai        *Assistant
	pihole    *Pihole
	nginx     *Nginx
	photos    *Photos
	mail      *Mail
	torrents  *Torrents
	links     *Links
	timeline  *Timeline
	places    *Places
	documents *Documents
	homenet   *HomeNet
	notices   *Notices
	search    *OneSearch
	pctools   *PCTools
	phoneApps *PhoneApps
	privacy   *PhonePrivacy
	phones    *Phones
	dns       *PhoneDNS

	syncServer *SyncServer
	calendars  *Calendars
	vault      *Vault // the owner's hub only
	people     *People
	smb        *SMBWatch
	browser    *Browser
	offsite    *Offsite
	drop       *Drop
	apk        *ApkClean
	check      *NightCheck

	// Another person's own small hub (people.go) has these: the owner's hub, their id, and what the
	// owner opened to them.
	main   *Hub
	person string
	may    func(service string) bool
	life   context.Context // ends when they're removed
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "arrdeck" {
		runArrDeckApp()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		r, err := http.Get("http://127.0.0.1" + env("HUB_LISTEN", ":8080") + "/healthz")
		if err != nil || r.StatusCode != 200 {
			os.Exit(1)
		}
		return
	}
	// Everything the hub logs goes through L: the Logs page, /config/hub/logs and docker logs.
	log.SetFlags(0)
	log.SetOutput(L)
	cfg := loadConfig()
	L.Secrets(cfg.Password, cfg.TOTPSecret, cfg.BackupPassword, cfg.Secret)
	for _, kv := range os.Environ() {
		if k, v, _ := strings.Cut(kv, "="); reSecretName.MatchString(k) {
			L.Secrets(v)
		}
	}
	syscall.Umask(cfg.Umask)
	if cfg.Password == "" {
		log.Fatal("HUB_PASSWORD is not set. Set a password for the hub in the container settings.")
	}
	if len(cfg.Password) < 8 {
		log.Fatal("HUB_PASSWORD must be at least 8 characters.")
	}
	hubDir := filepath.Join(cfg.ConfigDir, "hub")
	if err := os.MkdirAll(hubDir, 0o700); err != nil {
		log.Fatal(err)
	}
	if err := L.Open(filepath.Join(hubDir, "logs")); err != nil {
		log.Printf("logs: cannot keep them on disk: %v", err)
	}
	L.Infof("hub", "RaidPilot %s starting (Go %s, PUID %d, PGID %d, time zone %s)", hubVersion(), runtime.Version(), cfg.PUID, cfg.PGID, time.Now().Format("MST -07:00"))
	store, err := openStore(filepath.Join(hubDir, "state.json"))
	if err != nil {
		log.Fatalf("reading hub state: %v", err)
	}
	L.debug.Store(store.Get().Logs.Debug)
	cfg.AppKey = loadAppKey(filepath.Join(hubDir, "app-login.key"))
	h := &Hub{cfg: cfg, store: store}
	h.sampler = newSampler()
	h.guard = newGuard(h.sampler)
	h.notices = newNotices(h, filepath.Join(hubDir, "notices.json"))
	h.guard.notices = h.notices
	h.transfers = newTransfers(h, filepath.Join(hubDir, "transfers.json"))
	h.firewall = newFirewall(store, filepath.Join(hubDir, "geoip"))
	if h.auth, err = newAuth(cfg, filepath.Join(hubDir, "sessions.json")); err != nil {
		log.Fatal(err)
	}
	h.apps = newSupervisor(cfg, store.Get().Off...)
	h.apps.Extra = h.appEnv
	h.syncServer = newSyncServer(h)
	h.calendars = newCalendars(h)
	h.vault = newVault(h)
	h.dialdeck = newDialDeck(h)
	h.downloads = newDownloads(h)
	h.podcasts = newPodcasts(h)
	h.office = newOffice(h)
	h.pdfcraft = newPDFCraft(h)
	h.arrdeck = newArrDeck(h)
	h.pihole = newPihole(h)
	h.nginx = newNginx(h)
	h.photos = newPhotos(h)
	h.mail = newMail(h)
	h.browser = newBrowser(h)
	h.offsite = newOffsite(h)
	h.drop = newDrop(h)
	h.apk = newApkClean(h)
	h.torrents = newTorrents(h)
	h.links = newLinks(h)
	h.timeline = newTimeline(h)
	h.places = newPlaces(h)
	h.places.join()
	h.documents = newDocuments(h)
	h.homenet = newHomeNet(h)
	h.search = newOneSearch(h)
	h.pctools = newPCTools(h)
	h.phoneApps = newPhoneApps(h)
	h.privacy = newPhonePrivacy(h, hubDir)
	h.phones = newPhones(h)
	h.dns = newPhoneDNS(h, hubDir)
	h.backups = newBackups(h)
	h.clip = newClipboard(h)
	if err := h.clip.loadImages(filepath.Join(hubDir, "clip-images")); err != nil {
		log.Printf("clipboard images: %v", err)
	}
	h.status = newStatusPage(h, filepath.Join(hubDir, "status-history.csv"))
	h.ai = newAssistant(h, hubDir)
	h.panic = newPanic(h, filepath.Join(hubDir, "panic"))
	h.approvals = newApprovals(h)
	h.logins = newLogins(h)
	h.gateway = newGateway(h)
	h.oidc = newOIDC(h)
	h.relay = newRelayClient(h)
	h.guard.onAlert = h.approvals.Alert
	h.people = newPeople(h)
	h.smb = newSMBWatch(h, filepath.Join(hubDir, "smb-devices.json"))
	h.check = newNightCheck(h)

	if h.panic.Locked() {
		h.panic.Resume() // the apps stay stopped until it's unlocked
	} else {
		h.apps.StartAll()
		h.dialdeck.StartWorker()
		go h.phones.Apply()
		go h.ai.eng.Apply()
	}
	go h.dns.Run(context.Background())
	go h.pihole.dynamicLoop(context.Background())
	go h.pihole.dynamicTLS()
	h.people.Apply()
	go h.people.Run(context.Background())
	go h.backups.scheduler()
	go h.watchImageUpdates(context.Background())
	watch := []func(*Activity, time.Time){h.transfers.observe}
	if h.guard.Start() {
		watch = append(watch, h.guard.observe)
	}
	go h.sampler.Watch(context.Background(), guardEvery, watch...)
	go h.relay.Run(context.Background())
	go h.panic.watchHost(context.Background()) // an unlock done with s71-unlock in the Unraid terminal
	go h.panic.plugin.keepInTouch(context.Background())
	go h.firewall.Run(context.Background())
	if err := h.startS61(); err != nil {
		L.Warnf("hub", "S61 receiver disabled: check private address and TLS settings")
	}
	go h.notices.watchHealth(context.Background())
	go h.status.RunHistory(context.Background())
	go h.links.Run(context.Background())
	go h.calendars.hol.run(context.Background())
	go h.timeline.Run(context.Background())
	go h.documents.Run(context.Background())
	go h.homenet.Run(context.Background())
	go h.nginx.Run(context.Background())
	go h.photos.Run(context.Background())
	go h.pctools.Run(context.Background())
	go h.smb.Run(context.Background())
	go h.browser.Run()
	go h.offsite.Run(context.Background())
	h.drop.Apply()
	go h.drop.Run(context.Background())
	go h.apk.Run(context.Background())
	go h.check.Run(context.Background())

	srv := &http.Server{Addr: cfg.Listen, Handler: h.pdfcraft.withGuestPDF(requestLog(h.panic.Wrap(h.firewall.Wrap(h.gateway.Wrap(h.status.Wrap(h.routes())))))), ReadHeaderTimeout: 20 * time.Second,
		ConnState: h.panic.ConnState,
		ErrorLog:  log.New(L, "[http] ", 0)}
	go func() {
		log.Printf("RaidPilot %s listening on %s", version, cfg.Listen)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	guest := h.pdfcraft.guestServer()
	go func() {
		if err := guest.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("PdfCraft guest listener: %v", err)
		}
	}()
	appSrvs := h.appPortServers()
	serveAppPorts(appSrvs)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	L.Infof("hub", "stopping (signal received)")
	h.dialdeck.StopWorker()
	h.phones.Stop()
	h.dns.Stop()
	h.people.Close()
	h.apps.StopAll()
	h.ai.eng.Stop()
	h.drop.Stop()
	_ = guest.Close()
	_ = srv.Close()
	for _, s := range appSrvs {
		_ = s.Close()
	}
	L.Infof("hub", "stopped after %s", time.Since(hubStarted).Round(time.Second))
}

// loadAppKey reads the key the apps' internal sign-ins come from, making it on the first start.
// It is kept, so a phone app's sign-in to Shelf stays valid when the hub restarts.
func loadAppKey(p string) string {
	if b, err := os.ReadFile(p); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return strings.TrimSpace(string(b))
	}
	k := randHex(32)
	if err := writeFileAtomic(p, []byte(k+"\n"), 0o600); err != nil {
		log.Printf("app sign-in key: %v (phone apps sign in again after a restart)", err)
	}
	return k
}
