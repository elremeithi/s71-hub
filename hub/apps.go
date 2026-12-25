package main

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// AppDef describes one app the hub runs.
type AppDef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Desc string `json:"desc"`
	// Locked: switched off in the container settings (ENABLE_<ID>=false); the hub can't turn it on.
	Locked bool `json:"locked"`
	on     atomic.Bool
	Port   int      `json:"-"` // internal port on 127.0.0.1
	Entry  string   `json:"entry"`
	Allow  []string `json:"-"` // if set, only these path prefixes are proxied
	// AppLogin is set for apps with their own phone app (Shelf). Requests without a hub sign-in
	// go to the app without the hub's identity, and the app checks its own token; the hub answers
	// the app's sign-in (AppLogin.Path) itself and hands the app its internal credentials.
	AppLogin *AppLogin `json:"-"`
	Cmd      []string  `json:"-"`
	Env      []string  `json:"-"`
	Dir      string    `json:"-"`
	Config   string    `json:"-"` // app data folder under /config (backed up)
	Shares   []string  `json:"-"` // shares the app serves (backed up only on request)
	External []string  `json:"external,omitempty"`
	// OwnPort, if set, is a port of the container where the hub serves the whole app on its own,
	// with the app's own sign-in, as at an old address (see appports.go).
	OwnPort string `json:"-"`
	// OptIn: off until it's switched on in the hub. NoPage: it has no web page to show in the menu.
	OptIn  bool `json:"-"`
	NoPage bool `json:"-"`
	// LogLine, if set, reads the level from the app's own log format.
	LogLine func(string) (lvl, msg string) `json:"-"`
}

// demo runs Dashboard with made-up data (RAIDPILOT_DEMO=true), for trying the hub without a server.
func demo() []string {
	if envBool("RAIDPILOT_DEMO", false) {
		return []string{"MOCK=1"}
	}
	return nil
}

// AppLogin describes how an app's own phone app signs in through the hub.
type AppLogin struct {
	Path           string // the app's sign-in endpoint, answered by the hub
	Cookie         string // the app's session cookie (its web view uses it)
	User, Password string // internal credentials the app accepts, known only to the hub
	// UserEnv and PassEnv name the app's settings for them: an app moved in from its old
	// container keeps that container's, so the tokens it gave out stay valid.
	UserEnv, PassEnv string
	AppPassword      string // optional password for phone apps (needed when two-step sign-in is on)
	// For other people's (people_apps.go): Now is the password the app takes at the moment, and
	// Extra whether a password is the one they made for phone apps.
	Now   func() string
	Extra func(pass string) bool
}

// internalPass derives the password an app accepts from the hub only. It stays the same across
// restarts, since Shelf's tokens depend on it.
func internalPass(cfg *Config, app string) string {
	key := cfg.AppKey
	if key == "" {
		key = cfg.Secret
	}
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte("app-login:" + app))
	return hex.EncodeToString(m.Sum(nil))
}

// appEnvBase is what every app gets; none sees the rest of the hub's own settings.
func appEnvBase(cfg *Config) []string {
	return []string{"S71_HUB_SECRET=" + cfg.Secret, "HOME=/tmp", "PATH=" + os.Getenv("PATH"), "TZ=" + os.Getenv("TZ")}
}

// passEnv hands on container settings that are set.
func passEnv(keys ...string) []string {
	var out []string
	for _, k := range keys {
		if v := env(k, ""); v != "" {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func appDefs(cfg *Config) []*AppDef {
	cd := func(p string) string { return filepath.Join(cfg.ConfigDir, p) }
	ad := func(p string) string { return filepath.Join(cfg.AppsDir, p) }
	base, pass := appEnvBase(cfg), passEnv
	davPort := env("FASTDAV_PUBLIC_PORT", "8443")
	syncPort := env("SYNCKING_PORT", "38400")
	defs := []*AppDef{
		{
			ID: "raidpilot", Name: "Dashboard", Desc: "Docker, VMs, array, parity, disks, notifications and logs.",
			Port: 47801, Entry: "", Config: cd("raidpilot"),
			Cmd: []string{"node", ad("raidpilot/src/server.js")}, Dir: ad("raidpilot"),
			Env: append([]string{"PORT=47801", "HOST=127.0.0.1", "DATA_DIR=" + cd("raidpilot"), "NODE_ENV=production"},
				append(pass("UNRAID_URL", "UNRAID_API_KEY", "UNRAID_ACTION_API_KEY", "UNRAID_NAME"), demo()...)...),
			OwnPort: ownPortSetting("raidpilot"),
		},
		{
			ID: "shelf", Name: "Shelf", Desc: "File manager with a thumbnail gallery and a full-screen viewer.",
			Port: 47802, Entry: "", Config: cd("shelf"), Shares: []string{"/data/shelf"},
			AppLogin: &AppLogin{Path: "/api/login", Cookie: "shelf", User: "s71hub", Password: internalPass(cfg, "shelf"), UserEnv: "SHELF_USER", PassEnv: "SHELF_PASSWORD",
				AppPassword: env("SHELF_APP_PASSWORD", "")},
			Cmd: []string{ad("shelf/shelf")},
			Env: append([]string{"SHELF_ROOT=" + shelfShare(), "SHELF_CACHE=" + cd("shelf"), "SHELF_ADDR=127.0.0.1:47802",
				"SHELF_USER=s71hub", "SHELF_PASSWORD=" + internalPass(cfg, "shelf")},
				pass("SHELF_READONLY", "SHELF_SHOW_HIDDEN", "TRASH_DAYS")...),
			OwnPort: ownPortSetting("shelf"),
		},
		{
			ID: "syncking", Name: "Syncking", Desc: "Private peer-to-peer file sync with your PCs and phones.",
			Port: 47803, Entry: "", Config: cd("syncking"), Shares: []string{"/data/sync"},
			Cmd:      []string{ad("syncking/syncking"), "-headless", "-home", cd("syncking"), "-gui", "127.0.0.1:47803"},
			Env:      append([]string{"SYNCKING_PORT=" + syncPort, "SYNCKING_DATA=" + env("SYNCKING_DATA", "/data/sync")}, pass("SYNCKING_ADDRESS")...),
			External: []string{"Sync port " + syncPort}, OwnPort: ownPortSetting("syncking"),
		},
		{
			ID: "fastdav", Name: "FastDAV", Desc: "WebDAV server with per-device app passwords.",
			Port: 47804, Entry: ".fastdav/", Allow: []string{"/.fastdav/"}, Config: cd("fastdav"), Shares: []string{"/data/dav"},
			Cmd: []string{ad("fastdav/fastdav")},
			Env: append([]string{"LISTEN=:8443", "HTTP_LISTEN=127.0.0.1:47804", "DATA_DIR=/data/dav", "CONFIG_DIR=" + cd("fastdav"),
				"DAV_USER=" + env("DAV_USER", cfg.User), "DAV_PASSWORD=" + env("DAV_PASSWORD", cfg.Password), "DAV_PUBLIC_PORT=" + davPort, "DAV_PUBLIC_URL=" + env("FASTDAV_PUBLIC_URL", "")},
				pass("TLS_HOSTS", "READ_ONLY", "MAX_LOGIN_FAILURES", "ACCESS_LOG", "CORS_ORIGINS", "TRUST_PROXY", "TLS", "HTTP2", "TRASH_DAYS")...),
			External: []string{"WebDAV https port " + davPort}, OwnPort: ownPortSetting("fastdav"),
		},
		{
			ID: "flowchat", Name: "Flowchat", Desc: "Chat, notes and file drop between your devices.",
			Port: 47805, Entry: "", Config: cd("flowchat"),
			Cmd: []string{"node", ad("flowchat/server.js")}, Dir: ad("flowchat"),
			Env: append(append([]string{"PORT=47805", "HOST=127.0.0.1", "DATA_DIR=" + cd("flowchat"), "NODE_ENV=production"}, notesEnv(pass)...),
				pass("APP_PASSWORD", "OLD_APP_PASSWORD", "ENCRYPTION_KEY", "TOTP_SECRET", "SESSION_DAYS", "CODES_PIN", "RETENTION_DAYS", "MAX_UPLOAD_MB", "WEBHOOK_URL", "WEBHOOK_SECRET", "WEBHOOK_INCLUDE_TEXT")...),
			OwnPort: ownPortSetting("flowchat"),
		},
		{
			// ArrDeck is the hub's own program started in its "arrdeck" mode, so it runs, logs
			// and restarts on its own like the other apps (arrdeck_app.go).
			ID: "arrdeck", Name: "ArrDeck", Desc: "Radarr, Sonarr, Prowlarr and Mangarr in one place.",
			Port: 47806, Entry: "", Config: cd("arrdeck"),
			Cmd: []string{selfPath(), "arrdeck"}, Dir: "/",
			Env: append([]string{"PORT=47806", "ARRDECK_DATA=" + cd("arrdeck"), "HUB_BACKUP_DIR=" + cfg.BackupDir, "HUB_BACKUP_HOST=" + backupHostPath(cfg.BackupDir)}, // nzb360 backups can be picked from the backups folder
				pass("RADARR_URL", "RADARR_API_KEY", "SONARR_URL", "SONARR_API_KEY", "PROWLARR_URL", "PROWLARR_API_KEY", "MANGARR_URL", "MANGARR_API_KEY", "MANGARR_FLAVOR", "MANGAHARBOR_URL")...),
			OwnPort: ownPortSetting("arrdeck"), LogLine: arrDeckLogLine,
		},
		syncServerDef(ad),
		calendarsDef(cd(calendarsApp)),
		vaultDef(ad(vaultApp), cd(vaultApp)),
	}
	for _, d := range defs {
		d.Locked = !envOn(d.ID)
		d.on.Store(!d.Locked && !d.OptIn)
		d.Env = append(append([]string{}, base...), d.Env...)
		if d.OwnPort != "" {
			d.External = append(d.External, "Own port "+d.OwnPort)
		}
	}
	return defs
}

// ---------- supervisor ----------

type ring struct {
	mu    sync.Mutex
	lines []string
}

func (r *ring) add(s string) {
	r.mu.Lock()
	r.lines = append(r.lines, time.Now().Format("15:04:05 ")+s)
	if len(r.lines) > 400 {
		r.lines = r.lines[len(r.lines)-400:]
	}
	r.mu.Unlock()
}

func (r *ring) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lines...)
}

type Proc struct {
	def      *AppDef
	mu       sync.Mutex
	cmd      *exec.Cmd
	state    string // stopped | starting | running | crashed | off
	since    time.Time
	restarts int
	want     bool
	done     chan struct{}
	stopCh   chan struct{}
	logs     ring
	// For apps that run only while they're used (Supervisor.idle): who starts or stops one takes
	// turn, using counts the requests it's answering, and last is when the last one ended.
	turn  sync.Mutex
	held  atomic.Bool // kept from starting for a while (People.Pause)
	using int
	last  time.Time
}

type Supervisor struct {
	// Extra gives settings an app brought with it from its old container (see import.go).
	Extra func(id string) map[string]string
	// idle, for the apps of people besides the owner: one starts when it's asked for, after Ready
	// says it can, and stops when nobody used it for this long. who starts their lines in the log.
	idle  time.Duration
	Ready func(id string) error
	who   string
	cfg   *Config
	order []string
	procs map[string]*Proc
}

// On says whether the app runs: allowed by the container settings and not switched off in the hub.
func (d *AppDef) On() bool { return d.on.Load() }

// newSupervisor sets up the apps; those listed in off were switched off in the hub's settings.
func newSupervisor(cfg *Config, off ...string) *Supervisor {
	return supervise(cfg, appDefs(cfg), off...)
}

func supervise(cfg *Config, defs []*AppDef, off ...string) *Supervisor {
	s := &Supervisor{cfg: cfg, procs: map[string]*Proc{}}
	for _, d := range defs {
		if slices.Contains(off, d.ID) {
			d.on.Store(false)
		}
		st := "stopped"
		if !d.On() {
			st = "off"
		}
		s.procs[d.ID] = &Proc{def: d, state: st}
		s.order = append(s.order, d.ID)
	}
	return s
}

func (s *Supervisor) Get(id string) *Proc { return s.procs[id] }

func (s *Supervisor) Defs() []*AppDef {
	out := make([]*AppDef, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, s.procs[id].def)
	}
	return out
}

func (s *Supervisor) StartAll() {
	for _, id := range s.order {
		if p := s.procs[id]; p.def.On() {
			s.Start(id)
		}
	}
}

func (s *Supervisor) StopAll() {
	var wg sync.WaitGroup
	for _, id := range s.order {
		wg.Add(1)
		go func(id string) { defer wg.Done(); s.Stop(id) }(id)
	}
	wg.Wait()
}

// prepareDir makes an app folder and hands it to PUID:PGID, so the apps (which do not run as
// root) can write it.
func (s *Supervisor) prepareDir(dir string) {
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o755)
	if fi, err := os.Stat(dir); err == nil && s.idle > 0 { // looked through once, not every time one of these starts
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) == s.cfg.PUID && int(st.Gid) == s.cfg.PGID {
			return
		}
	}
	if os.Geteuid() == 0 {
		_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
			if err == nil {
				if st, ok := fi.Sys().(*syscall.Stat_t); ok && (int(st.Uid) != s.cfg.PUID || int(st.Gid) != s.cfg.PGID) {
					_ = os.Lchown(p, s.cfg.PUID, s.cfg.PGID)
				}
			}
			return nil
		})
	}
}

func (s *Supervisor) Start(id string) {
	p := s.procs[id]
	if p == nil || !p.def.On() {
		return
	}
	p.mu.Lock()
	if p.want {
		p.mu.Unlock()
		return
	}
	p.want = true
	p.done = make(chan struct{})
	p.stopCh = make(chan struct{})
	p.mu.Unlock()
	s.prepareDir(p.def.Config)
	go s.run(p)
}

func (s *Supervisor) run(p *Proc) {
	defer close(p.done)
	backoff := 2 * time.Second
	for {
		p.mu.Lock()
		if !p.want {
			p.state = "stopped"
			p.mu.Unlock()
			return
		}
		cmd := exec.Command(p.def.Cmd[0], p.def.Cmd[1:]...)
		cmd.Dir = p.def.Dir
		cmd.Env = p.def.Env
		if s.Extra != nil {
			cmd.Env = mergeEnv(p.def.Env, s.Extra(p.def.ID))
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if os.Geteuid() == 0 {
			cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(s.cfg.PUID), Gid: uint32(s.cfg.PGID)}
		}
		pr, pw := io.Pipe()
		cmd.Stdout, cmd.Stderr = pw, pw
		scanned := make(chan struct{})
		go func() {
			defer close(scanned)
			sc := bufio.NewScanner(pr)
			sc.Buffer(make([]byte, 64*1024), 1024*1024)
			for sc.Scan() {
				line := sc.Text()
				p.logs.add(line)
				if p.def.LogLine != nil {
					if lvl, msg := p.def.LogLine(line); msg != "" {
						L.Add(p.def.ID, lvl, s.who+msg)
					}
					continue
				}
				msg := reStamp.ReplaceAllString(line, "") // the app's own time stamp: the log has one
				L.Add(p.def.ID, guessLevel(msg), s.who+msg)
			}
		}()
		p.state, p.since = "starting", time.Now()
		p.cmd = cmd
		err := cmd.Start()
		p.mu.Unlock()
		started := err == nil
		if err != nil {
			p.logs.add("could not start: " + err.Error())
			_ = pw.Close()
		} else {
			L.Infof(p.def.ID, "%sstarted (process %d, port %d)", s.who, cmd.Process.Pid, p.def.Port)
			go s.watchReady(p, cmd)
			err = cmd.Wait()
			_ = pw.Close()
		}
		select { // the app's last lines, which usually say why it stopped
		case <-scanned:
		case <-time.After(2 * time.Second):
		}
		why := ""
		if out := p.logs.all(); started && len(out) > 0 {
			last := strings.TrimSpace(out[len(out)-1][9:])
			if p.def.LogLine != nil {
				_, last = p.def.LogLine(last)
			}
			why = ": " + reStamp.ReplaceAllString(last, "")
		}
		p.mu.Lock()
		p.cmd = nil
		if !p.want {
			p.state = "stopped"
			p.mu.Unlock()
			L.Infof(p.def.ID, "%sstopped", s.who)
			return
		}
		ran := time.Since(p.since)
		p.state = "crashed"
		p.restarts++
		n := p.restarts
		p.mu.Unlock()
		p.logs.add(fmt.Sprintf("exited (%v); restarting in %s", err, backoff))
		if started {
			L.Errorf(p.def.ID, "%scrashed after running %s (%s)%s; restart %d in %s", s.who, ran.Round(time.Second), exitText(err), why, n, backoff)
		} else {
			L.Errorf(p.def.ID, "%scould not start %s: %v; try %d in %s", s.who, p.def.Cmd[0], err, n+1, backoff)
		}
		if ran > 2*time.Minute {
			backoff = 2 * time.Second
		}
		select {
		case <-time.After(backoff):
		case <-p.stopCh:
		}
		backoff = min(backoff*2, time.Minute)
	}
}

func (s *Supervisor) watchReady(p *Proc, cmd *exec.Cmd) {
	addr := "127.0.0.1:" + strconv.Itoa(p.def.Port)
	for i := 0; i < 600; i++ {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
			p.mu.Lock()
			ok := p.cmd == cmd && p.state == "starting"
			if ok {
				p.state = "running"
			}
			since := p.since
			p.mu.Unlock()
			if ok {
				L.Infof(p.def.ID, "%srunning (answering after %s)", s.who, time.Since(since).Round(100*time.Millisecond))
			}
			return
		}
		p.mu.Lock()
		gone := p.cmd != cmd
		p.mu.Unlock()
		if gone {
			return
		}
		if i == 120 {
			L.Warnf(p.def.ID, "%sstill not answering on port %d after a minute", s.who, p.def.Port)
		}
		if i < 20 { // most are there in a moment, and somebody may be waiting for the page
			time.Sleep(100 * time.Millisecond)
			continue
		}
		time.Sleep(500 * time.Millisecond)
	}
	L.Errorf(p.def.ID, "%snever answered on port %d (5 minutes): the hub can't show it", s.who, p.def.Port)
}

// reStamp matches a time stamp at the start of a line (Go's log, ISO times, [12:00:00]).
var reStamp = regexp.MustCompile(`^(\d{4}[/-]\d\d[/-]\d\d[ T]\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:?\d\d)?\s+|\[?\d\d:\d\d:\d\d(\.\d+)?\]?\s+)`)

func exitText(err error) string {
	if err == nil {
		return "exit code 0"
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if st, ok := ee.Sys().(syscall.WaitStatus); ok && st.Signaled() {
			return "killed by " + st.Signal().String()
		}
		return fmt.Sprintf("exit code %d", ee.ExitCode())
	}
	return err.Error()
}

func (s *Supervisor) Stop(id string) {
	p := s.procs[id]
	if p == nil {
		return
	}
	p.mu.Lock()
	if !p.want {
		p.mu.Unlock()
		return
	}
	p.want = false
	close(p.stopCh)
	cmd, done := p.cmd, p.done
	p.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-done:
			return
		case <-time.After(15 * time.Second):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
	<-done
}

// ---------- apps that run only while they're used ----------

var (
	errAppBusy = errors.New("RaidPilot is copying this app's data for a backup: try again in a moment")
	errAppSlow = errors.New("this app doesn't start: the owner of this RaidPilot can see why in its log")
)

const appWait = 25 * time.Second // how long a page waits for its app to start

// use has an app running for as long as a request needs it: done ends that. The owner's apps run
// all the time, so there it does nothing.
func (s *Supervisor) use(ctx context.Context, p *Proc) (done func(), err error) {
	if s.idle == 0 {
		return func() {}, nil
	}
	p.mu.Lock()
	p.using++
	p.mu.Unlock()
	done = func() {
		p.mu.Lock()
		p.using--
		p.last = time.Now()
		p.mu.Unlock()
	}
	ctx, cancel := context.WithTimeout(ctx, appWait)
	defer cancel()
	for !p.turn.TryLock() {
		select {
		case <-ctx.Done():
			done()
			return nil, errAppBusy
		case <-time.After(30 * time.Millisecond):
		}
	}
	p.mu.Lock()
	on := p.want
	p.mu.Unlock()
	if !on && s.Ready != nil {
		err = s.Ready(p.def.ID)
	}
	if err == nil {
		s.Start(p.def.ID)
	}
	p.turn.Unlock()
	for err == nil {
		p.mu.Lock()
		state, on := p.state, p.want
		p.mu.Unlock()
		switch {
		case !on: // stopped again: it's closed to them now, or the hub is ending
			err = errAppSlow
		case state == "running":
			return done, nil
		default:
			select {
			case <-ctx.Done():
				err = errAppSlow
			case <-time.After(30 * time.Millisecond):
			}
		}
	}
	done()
	return nil, err
}

// halt stops an app that runs only while it's used, whoever uses it.
func (s *Supervisor) halt(id string) {
	p := s.procs[id]
	if p == nil {
		return
	}
	for !p.turn.TryLock() {
		if p.held.Load() { // it's stopped already
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.Stop(id)
	p.turn.Unlock()
}

func (s *Supervisor) haltAll() {
	var wg sync.WaitGroup
	for _, id := range s.order {
		wg.Go(func() { s.halt(id) })
	}
	wg.Wait()
}

// rest stops the apps nobody used for a while.
func (s *Supervisor) rest(now time.Time) {
	for _, id := range s.order {
		p := s.procs[id]
		if !p.turn.TryLock() {
			continue
		}
		p.mu.Lock()
		idle := p.want && p.using == 0 && now.Sub(p.last) >= s.idle
		p.mu.Unlock()
		if idle {
			s.Stop(id)
		}
		p.turn.Unlock()
	}
}

type AppStatus struct {
	*AppDef
	State    string    `json:"state"`
	Since    time.Time `json:"since"`
	Enabled  bool      `json:"enabled"`
	Restarts int       `json:"restarts"`
	Version  string    `json:"version,omitempty"`
}

func (s *Supervisor) Status() []AppStatus {
	out := []AppStatus{}
	for _, id := range s.order {
		p := s.procs[id]
		p.mu.Lock()
		out = append(out, AppStatus{AppDef: p.def, Enabled: p.def.On(), State: p.state, Since: p.since, Restarts: p.restarts, Version: appVersion(id)})
		p.mu.Unlock()
	}
	return out
}
