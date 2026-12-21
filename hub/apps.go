package main

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// AppDef describes one app the hub runs.
type AppDef struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Desc    string   `json:"desc"`
	Enabled bool     `json:"enabled"`
	Port    int      `json:"-"` // internal port on 127.0.0.1
	Entry   string   `json:"entry"`
	Allow   []string `json:"-"` // if set, only these path prefixes are proxied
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
}

// demo runs RaidPilot with made-up data (RAIDPILOT_DEMO=true), for trying the hub without a server.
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
	AppPassword    string // optional password for phone apps (needed when two-step sign-in is on)
}

// internalPass derives a per-boot password an app accepts from the hub only.
func internalPass(cfg *Config, app string) string {
	m := hmac.New(sha256.New, []byte(cfg.Secret))
	m.Write([]byte("app-login:" + app))
	return hex.EncodeToString(m.Sum(nil))
}

func appDefs(cfg *Config) []*AppDef {
	cd := func(p string) string { return filepath.Join(cfg.ConfigDir, p) }
	ad := func(p string) string { return filepath.Join(cfg.AppsDir, p) }
	base := []string{"S71_HUB_SECRET=" + cfg.Secret, "HOME=/tmp", "PATH=" + os.Getenv("PATH"), "TZ=" + os.Getenv("TZ")}
	pass := func(keys ...string) []string {
		var out []string
		for _, k := range keys {
			if v := env(k, ""); v != "" {
				out = append(out, k+"="+v)
			}
		}
		return out
	}
	davPort := env("FASTDAV_PUBLIC_PORT", "8443")
	syncPort := env("SYNCKING_PORT", "38400")
	defs := []*AppDef{
		{
			ID: "raidpilot", Name: "RaidPilot", Desc: "Docker, VMs, array, parity, disks, notifications and logs.",
			Port: 47801, Entry: "", Config: cd("raidpilot"),
			Cmd: []string{"node", ad("raidpilot/src/server.js")}, Dir: ad("raidpilot"),
			Env: append([]string{"PORT=47801", "HOST=127.0.0.1", "DATA_DIR=" + cd("raidpilot"), "NODE_ENV=production"},
				append(pass("UNRAID_URL", "UNRAID_API_KEY", "UNRAID_NAME"), demo()...)...),
		},
		{
			ID: "shelf", Name: "Shelf", Desc: "File manager with a thumbnail gallery and a full-screen viewer.",
			Port: 47802, Entry: "", Config: cd("shelf"), Shares: []string{"/data/shelf"},
			AppLogin: &AppLogin{Path: "/api/login", Cookie: "shelf", User: "s71hub", Password: internalPass(cfg, "shelf"),
				AppPassword: env("SHELF_APP_PASSWORD", "")},
			Cmd: []string{ad("shelf/shelf")},
			Env: append([]string{"SHELF_ROOT=/data/shelf", "SHELF_CACHE=" + cd("shelf"), "SHELF_ADDR=127.0.0.1:47802",
				"SHELF_USER=s71hub", "SHELF_PASSWORD=" + internalPass(cfg, "shelf")},
				pass("SHELF_READONLY", "SHELF_SHOW_HIDDEN")...),
		},
		{
			ID: "syncking", Name: "Syncking", Desc: "Private peer-to-peer file sync with your PCs and phones.",
			Port: 47803, Entry: "", Config: cd("syncking"), Shares: []string{"/data/sync"},
			Cmd:      []string{ad("syncking/syncking"), "-headless", "-home", cd("syncking"), "-gui", "127.0.0.1:47803"},
			Env:      append([]string{"SYNCKING_PORT=" + syncPort, "SYNCKING_DATA=" + env("SYNCKING_DATA", "/data/sync")}, pass("SYNCKING_ADDRESS")...),
			External: []string{"Sync port " + syncPort},
		},
		{
			ID: "fastdav", Name: "FastDAV", Desc: "WebDAV server with per-device app passwords.",
			Port: 47804, Entry: ".fastdav/", Allow: []string{"/.fastdav/"}, Config: cd("fastdav"), Shares: []string{"/data/dav"},
			Cmd: []string{ad("fastdav/fastdav")},
			Env: append([]string{"LISTEN=:8443", "HTTP_LISTEN=127.0.0.1:47804", "DATA_DIR=/data/dav", "CONFIG_DIR=" + cd("fastdav"),
				"DAV_USER=" + env("DAV_USER", cfg.User), "DAV_PASSWORD=" + env("DAV_PASSWORD", cfg.Password), "DAV_PUBLIC_PORT=" + davPort},
				pass("TLS_HOSTS", "READ_ONLY", "MAX_LOGIN_FAILURES", "ACCESS_LOG", "CORS_ORIGINS")...),
			External: []string{"WebDAV https port " + davPort},
		},
		{
			ID: "flowchat", Name: "Flowchat", Desc: "Chat, notes and file drop between your devices.",
			Port: 47805, Entry: "", Config: cd("flowchat"),
			Cmd: []string{"node", ad("flowchat/server.js")}, Dir: ad("flowchat"),
			Env: append([]string{"PORT=47805", "HOST=127.0.0.1", "DATA_DIR=" + cd("flowchat"), "NODE_ENV=production"},
				pass("APP_PASSWORD", "OLD_APP_PASSWORD", "CODES_PIN", "RETENTION_DAYS", "MAX_UPLOAD_MB", "WEBHOOK_URL", "WEBHOOK_SECRET", "WEBHOOK_INCLUDE_TEXT")...),
		},
	}
	for _, d := range defs {
		d.Enabled = envBool("ENABLE_"+strings.ToUpper(d.ID), true)
		d.Env = append(append([]string{}, base...), d.Env...)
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
}

type Supervisor struct {
	cfg   *Config
	order []string
	procs map[string]*Proc
}

func newSupervisor(cfg *Config) *Supervisor {
	s := &Supervisor{cfg: cfg, procs: map[string]*Proc{}}
	for _, d := range appDefs(cfg) {
		st := "stopped"
		if !d.Enabled {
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
		if p := s.procs[id]; p.def.Enabled {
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
	if p == nil || !p.def.Enabled {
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
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if os.Geteuid() == 0 {
			cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(s.cfg.PUID), Gid: uint32(s.cfg.PGID)}
		}
		pr, pw := io.Pipe()
		cmd.Stdout, cmd.Stderr = pw, pw
		go func() {
			sc := bufio.NewScanner(pr)
			sc.Buffer(make([]byte, 64*1024), 1024*1024)
			for sc.Scan() {
				line := sc.Text()
				p.logs.add(line)
				log.Printf("[%s] %s", p.def.ID, line)
			}
		}()
		p.state, p.since = "starting", time.Now()
		p.cmd = cmd
		err := cmd.Start()
		p.mu.Unlock()
		if err != nil {
			p.logs.add("could not start: " + err.Error())
			log.Printf("[%s] could not start: %v", p.def.ID, err)
			_ = pw.Close()
		} else {
			go s.watchReady(p, cmd)
			err = cmd.Wait()
			_ = pw.Close()
		}
		p.mu.Lock()
		p.cmd = nil
		if !p.want {
			p.state = "stopped"
			p.mu.Unlock()
			return
		}
		ran := time.Since(p.since)
		p.state = "crashed"
		p.restarts++
		p.mu.Unlock()
		p.logs.add(fmt.Sprintf("exited (%v); restarting in %s", err, backoff))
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
			if p.cmd == cmd && p.state == "starting" {
				p.state = "running"
			}
			p.mu.Unlock()
			return
		}
		p.mu.Lock()
		gone := p.cmd != cmd
		p.mu.Unlock()
		if gone {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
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

type AppStatus struct {
	*AppDef
	State    string    `json:"state"`
	Since    time.Time `json:"since"`
	Restarts int       `json:"restarts"`
}

func (s *Supervisor) Status() []AppStatus {
	out := []AppStatus{}
	for _, id := range s.order {
		p := s.procs[id]
		p.mu.Lock()
		out = append(out, AppStatus{AppDef: p.def, State: p.state, Since: p.since, Restarts: p.restarts})
		p.mu.Unlock()
	}
	return out
}
