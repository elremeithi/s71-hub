// Package api serves the Syncking REST API and the embedded web UI used by the
// desktop app, the headless server and the Android app.
package api

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"syncking/internal/config"
	"syncking/internal/folder"
	"syncking/internal/node"
)

//go:embed ui
var uiFS embed.FS

type Server struct {
	n        *node.Node
	started  time.Time
	sessions sync.Map // token -> expiry
	Shutdown func()
}

func New(n *node.Node) *Server { return &Server{n: n, started: time.Now()} }

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(uiFS, "ui")
	static := http.FileServer(http.FS(sub))
	mux.HandleFunc("/api/login", s.login)
	mux.HandleFunc("/api/logout", s.logout)
	mux.HandleFunc("/api/", s.auth(s.route))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if tok := r.URL.Query().Get("token"); tok != "" && s.validKey(tok) {
			s.newSession(w)
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'")
		static.ServeHTTP(w, r)
	})
	return mux
}

// ---------- auth ----------

func (s *Server) validKey(k string) bool {
	return k != "" && subtle.ConstantTimeCompare([]byte(k), []byte(s.n.Config().APIKey)) == 1
}

func (s *Server) newSession(w http.ResponseWriter) {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	s.sessions.Store(tok, time.Now().Add(30*24*time.Hour))
	http.SetCookie(w, &http.Cookie{Name: "syncking_session", Value: tok, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: 30 * 24 * 3600})
}

func (s *Server) hasSession(r *http.Request) bool {
	c, err := r.Cookie("syncking_session")
	if err != nil {
		return false
	}
	v, ok := s.sessions.Load(c.Value)
	return ok && time.Now().Before(v.(time.Time))
}

// fromHub reports whether the request came through RaidPilot, which has already signed the user
// in (even when this config keeps a web UI password from an old container). The hub gives this
// process a per-boot secret in S71_HUB_SECRET and sends it in X-S71-Hub on loopback.
func fromHub(r *http.Request) bool {
	sec := os.Getenv("S71_HUB_SECRET")
	h := r.Header.Get("X-S71-Hub")
	return sec != "" && isLoopback(r) && len(h) == len(sec) && subtle.ConstantTimeCompare([]byte(h), []byte(sec)) == 1
}

func isLoopback(r *http.Request) bool {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) authorized(r *http.Request) bool {
	if s.validKey(r.Header.Get("X-API-Key")) {
		return true
	}
	if fromHub(r) {
		return true
	}
	if s.hasSession(r) {
		return true
	}
	cfg := s.n.Config()
	cfg.Lock()
	noPass := cfg.GUIUser == ""
	cfg.Unlock()
	return noPass && isLoopback(r)
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			jsonErr(w, http.StatusUnauthorized, errors.New("login required"))
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-Syncking") != "1" && r.Header.Get("X-API-Key") == "" {
			jsonErr(w, http.StatusForbidden, errors.New("missing X-Syncking header"))
			return
		}
		next(w, r)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct{ User, Password string }
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	cfg := s.n.Config()
	cfg.Lock()
	user, hash := cfg.GUIUser, cfg.GUIPassHash
	cfg.Unlock()
	if user == "" || req.User != user || bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		time.Sleep(time.Second)
		jsonErr(w, 401, errors.New("wrong username or password"))
		return
	}
	s.newSession(w)
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("syncking_session"); err == nil {
		s.sessions.Delete(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: "syncking_session", Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, map[string]bool{"ok": true})
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func jsonErr(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func decode(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v)
}

func ok(w http.ResponseWriter, err error) {
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// ---------- routing ----------

func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	p := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/"), "/"), "/")
	m := r.Method
	switch {
	case p[0] == "status":
		s.status(w)
	case p[0] == "folders" && len(p) == 1 && m == "GET":
		writeJSON(w, s.visibleFolders())
	case p[0] == "folders" && len(p) == 1 && m == "POST":
		var o node.AddOptions
		if err := decode(r, &o); err != nil {
			ok(w, err)
			return
		}
		fid, err := s.n.AddFolder(o)
		if err != nil {
			ok(w, err)
			return
		}
		writeJSON(w, map[string]string{"id": fid})
	case p[0] == "folders" && len(p) == 2 && p[1] == "link" && m == "POST":
		var req struct {
			Link string `json:"link"`
			node.AddOptions
		}
		if err := decode(r, &req); err != nil {
			ok(w, err)
			return
		}
		fid, err := s.n.AcceptLink(req.Link, req.AddOptions)
		if err != nil {
			ok(w, err)
			return
		}
		writeJSON(w, map[string]string{"id": fid})
	case p[0] == "folders" && len(p) >= 2:
		s.folderRoute(w, r, p[1], p[2:])
	case p[0] == "links" && len(p) == 2 && m == "DELETE":
		ok(w, s.n.RevokeInvite(p[1]))
	case p[0] == "links" && len(p) == 1 && m == "GET":
		writeJSON(w, s.n.Invites(""))
	case p[0] == "parse-link" && m == "POST":
		var req struct{ Link string }
		_ = decode(r, &req)
		pl, err := node.ParseLink(req.Link)
		if err != nil {
			ok(w, err)
			return
		}
		writeJSON(w, map[string]any{"name": pl.Name, "fid": pl.Fid, "hasKey": pl.Key != "", "identity": pl.Identity,
			"approval": pl.Token != "", "exists": s.n.FolderObj(pl.Fid) != nil, "server": len(pl.Servers) > 0})
	case p[0] == "server-check" && m == "POST":
		var req struct{ Host string }
		_ = decode(r, &req)
		res, err := s.n.CheckServer(req.Host)
		if err != nil {
			ok(w, err)
			return
		}
		writeJSON(w, res)
	case p[0] == "approvals" && len(p) == 1:
		writeJSON(w, s.n.Approvals())
	case p[0] == "approvals" && len(p) == 2 && m == "POST":
		var req struct{ Allow bool }
		_ = decode(r, &req)
		ok(w, s.n.Decide(p[1], req.Allow))
	case p[0] == "peers":
		writeJSON(w, s.n.Peers())
	case p[0] == "transfers":
		writeJSON(w, s.transfers())
	case p[0] == "events":
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		to, _ := strconv.Atoi(r.URL.Query().Get("timeout"))
		to = min(max(to, 0), 60)
		ev := s.n.Events(since, time.Duration(to)*time.Second)
		if ev == nil {
			ev = []node.Event{}
		}
		writeJSON(w, ev)
	case p[0] == "settings" && m == "GET":
		writeJSON(w, s.settings())
	case p[0] == "settings" && (m == "PATCH" || m == "POST"):
		ok(w, s.patchSettings(r))
	case p[0] == "suspend" && m == "POST":
		var req struct{ Suspended bool }
		_ = decode(r, &req)
		s.n.Suspend(req.Suspended)
		ok(w, nil)
	case p[0] == "identity":
		s.identityRoute(w, r, p[1:])
	case p[0] == "device" && len(p) == 2 && p[1] == "name" && m == "POST":
		var req struct{ Name string }
		_ = decode(r, &req)
		ok(w, s.n.RenameDevice(req.Name))
	case p[0] == "fs":
		s.fsRoute(w, r, p[1:])
	case p[0] == "shutdown" && m == "POST":
		ok(w, nil)
		if s.Shutdown != nil {
			go func() { time.Sleep(300 * time.Millisecond); s.Shutdown() }()
		}
	default:
		jsonErr(w, 404, errors.New("not found"))
	}
}

func (s *Server) visibleFolders() []node.FolderView {
	out := []node.FolderView{}
	for _, f := range s.n.Folders() {
		if !f.Config.Identity {
			out = append(out, f)
		}
	}
	return out
}

func (s *Server) status(w http.ResponseWriter) {
	cfg := s.n.Config()
	var up, down int64
	peers := s.n.Peers()
	for _, p := range peers {
		up += p.RateOut
		down += p.RateIn
	}
	id := s.n.Identity()
	autoAdd := s.n.AutoAddMode()
	cfg.Lock()
	defer cfg.Unlock()
	res := map[string]any{
		"device": s.n.DeviceID, "deviceName": cfg.DeviceName, "version": node.Version,
		"port": s.n.ListenPort(), "uptime": int64(time.Since(s.started).Seconds()), "suspended": cfg.Suspended,
		"upRate": up, "downRate": down, "peersOnline": len(peers), "approvals": len(s.n.Approvals()),
		"identity": id.Name, "os": runtime.GOOS, "home": s.n.Home, "defaultFolderPath": cfg.DefaultFolderPath,
		"passwordSet": cfg.GUIUser != "", "autoAdd": autoAdd,
	}
	writeJSON(w, res)
}

func (s *Server) folderRoute(w http.ResponseWriter, r *http.Request, fid string, rest []string) {
	m := r.Method
	action := ""
	if len(rest) > 0 {
		action = rest[0]
	}
	f := s.n.FolderObj(fid)
	switch {
	case action == "" && m == "GET":
		v, found := s.n.Folder(fid)
		if !found {
			jsonErr(w, 404, errors.New("no such folder"))
			return
		}
		writeJSON(w, v)
	case action == "" && (m == "PATCH" || m == "POST"):
		var p node.FolderPatch
		if err := decode(r, &p); err != nil {
			ok(w, err)
			return
		}
		ok(w, s.n.UpdateFolder(fid, p))
	case action == "" && m == "DELETE":
		ok(w, s.n.ForgetFolder(fid, r.URL.Query().Get("deleteFiles") == "1"))
	case action == "ignore":
		writeJSON(w, map[string]string{"text": s.n.IgnoreList(fid)})
	case action == "links" && m == "POST":
		var o node.LinkOptions
		_ = decode(r, &o)
		inv, err := s.n.CreateLink(fid, o)
		if err != nil {
			ok(w, err)
			return
		}
		writeJSON(w, inv)
	case action == "links":
		writeJSON(w, s.n.Invites(fid))
	case f == nil:
		jsonErr(w, 404, errors.New("folder not active"))
	case action == "rescan" && m == "POST":
		f.RequestScan()
		ok(w, nil)
	case action == "overwrite" && m == "POST":
		writeJSON(w, map[string]int{"restored": f.OverwriteChanged()})
	case action == "browse":
		writeJSON(w, f.Browse(r.URL.Query().Get("path")))
	case action == "select" && m == "POST":
		var req struct {
			Path     string `json:"path"`
			Selected bool   `json:"selected"`
		}
		_ = decode(r, &req)
		ok(w, f.SetSelected(req.Path, req.Selected))
	case action == "file":
		abs, found := f.LocalPath(r.URL.Query().Get("path"))
		if !found {
			jsonErr(w, 404, errors.New("file not downloaded"))
			return
		}
		if r.URL.Query().Get("download") == "1" {
			w.Header().Set("Content-Disposition", "attachment; filename=\""+strings.ReplaceAll(filepath.Base(abs), "\"", "")+"\"")
		}
		w.Header().Set("Content-Security-Policy", "sandbox")
		http.ServeFile(w, r, abs)
	case action == "open" && m == "POST":
		if !isLoopback(r) {
			jsonErr(w, 403, errors.New("only available on this computer"))
			return
		}
		ok(w, OpenPath(f.Cfg().Path))
	case action == "localpath":
		abs, found := f.LocalPath(r.URL.Query().Get("path"))
		writeJSON(w, map[string]any{"path": abs, "exists": found})
	case action == "peers" && len(rest) == 2 && m == "POST":
		var req struct{ Banned, Downgraded bool }
		_ = decode(r, &req)
		ok(w, s.n.SetPeerAccess(fid, rest[1], req.Banned, req.Downgraded))
	default:
		jsonErr(w, 404, errors.New("not found"))
	}
}

type transferView struct {
	folder.Transfer
	Folder     string `json:"folder"`
	FolderName string `json:"folderName"`
}

func (s *Server) transfers() []transferView {
	out := []transferView{}
	for _, fv := range s.n.Folders() {
		f := s.n.FolderObj(fv.ID)
		if f == nil {
			continue
		}
		for _, t := range f.Transfers() {
			out = append(out, transferView{t, fv.ID, fv.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// ---------- settings ----------

type settingsView struct {
	DeviceName        string                `json:"deviceName"`
	ListenPort        int                   `json:"listenPort"`
	GUIAddr           string                `json:"guiAddr"`
	GUIUser           string                `json:"guiUser"`
	APIKey            string                `json:"apiKey"`
	LAN               bool                  `json:"lan"`
	UseTracker        bool                  `json:"useTracker"`
	UseRelay          bool                  `json:"useRelay"`
	Trackers          []string              `json:"trackers"`
	Relays            []string              `json:"relays"`
	UploadLimit       int64                 `json:"uploadLimit"`
	DownloadLimit     int64                 `json:"downloadLimit"`
	LimitLAN          bool                  `json:"limitLan"`
	ScheduleEnabled   bool                  `json:"scheduleEnabled"`
	Schedule          []config.ScheduleRule `json:"schedule"`
	DefaultFolderPath string                `json:"defaultFolderPath"`
	ArchiveDays       int                   `json:"archiveDays"`
	Notify            bool                  `json:"notify"`
	AutoAdd           string                `json:"autoAdd"`
}

func (s *Server) settings() settingsView {
	c := s.n.Config()
	c.Lock()
	v := settingsView{c.DeviceName, c.ListenPort, c.GUIAddr, c.GUIUser, c.APIKey, c.LAN, c.UseTracker, c.UseRelay,
		c.Trackers, c.Relays, c.UploadLimit, c.DownloadLimit, c.LimitLAN, c.ScheduleEnabled, c.Schedule,
		c.DefaultFolderPath, c.ArchiveDays, c.NotifyOnNewFiles, ""}
	if v.Trackers == nil {
		v.Trackers = []string{}
	}
	if v.Relays == nil {
		v.Relays = []string{}
	}
	if v.Schedule == nil {
		v.Schedule = []config.ScheduleRule{}
	}
	c.Unlock()
	v.AutoAdd = s.n.AutoAddMode()
	return v
}

func (s *Server) patchSettings(r *http.Request) error {
	var p struct {
		DeviceName        *string                `json:"deviceName"`
		ListenPort        *int                   `json:"listenPort"`
		GUIAddr           *string                `json:"guiAddr"`
		GUIUser           *string                `json:"guiUser"`
		GUIPassword       *string                `json:"guiPassword"`
		LAN               *bool                  `json:"lan"`
		UseTracker        *bool                  `json:"useTracker"`
		UseRelay          *bool                  `json:"useRelay"`
		Trackers          *[]string              `json:"trackers"`
		Relays            *[]string              `json:"relays"`
		UploadLimit       *int64                 `json:"uploadLimit"`
		DownloadLimit     *int64                 `json:"downloadLimit"`
		LimitLAN          *bool                  `json:"limitLan"`
		ScheduleEnabled   *bool                  `json:"scheduleEnabled"`
		Schedule          *[]config.ScheduleRule `json:"schedule"`
		DefaultFolderPath *string                `json:"defaultFolderPath"`
		ArchiveDays       *int                   `json:"archiveDays"`
		Notify            *bool                  `json:"notify"`
		AutoAdd           *string                `json:"autoAdd"`
	}
	if err := decode(r, &p); err != nil {
		return err
	}
	var hash string
	if p.GUIPassword != nil && *p.GUIPassword != "" {
		h, err := bcrypt.GenerateFromPassword([]byte(*p.GUIPassword), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		hash = string(h)
	}
	c := s.n.Config()
	c.Lock()
	if p.DeviceName != nil && strings.TrimSpace(*p.DeviceName) != "" {
		c.DeviceName = strings.TrimSpace(*p.DeviceName)
	}
	if p.ListenPort != nil && *p.ListenPort > 0 && *p.ListenPort < 65536 {
		c.ListenPort = *p.ListenPort
	}
	if p.GUIAddr != nil && *p.GUIAddr != "" {
		c.GUIAddr = *p.GUIAddr
	}
	if p.GUIUser != nil {
		c.GUIUser = strings.TrimSpace(*p.GUIUser)
		if c.GUIUser == "" {
			c.GUIPassHash = ""
		}
	}
	if hash != "" {
		c.GUIPassHash = hash
	}
	if c.GUIUser != "" && c.GUIPassHash == "" {
		c.GUIUser = ""
		c.Unlock()
		return errors.New("set a password together with the username")
	}
	setB := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	setB(&c.LAN, p.LAN)
	setB(&c.UseTracker, p.UseTracker)
	setB(&c.UseRelay, p.UseRelay)
	setB(&c.LimitLAN, p.LimitLAN)
	setB(&c.ScheduleEnabled, p.ScheduleEnabled)
	setB(&c.NotifyOnNewFiles, p.Notify)
	oldServers := strings.Join(c.Trackers, "\n") + "|" + strings.Join(c.Relays, "\n")
	if p.Trackers != nil {
		c.Trackers = cleanList(*p.Trackers)
	}
	if p.Relays != nil {
		c.Relays = cleanList(*p.Relays)
	}
	c.Trackers, c.Relays = node.NormalizeServers(c.Trackers, c.Relays)
	serversChanged := oldServers != strings.Join(c.Trackers, "\n")+"|"+strings.Join(c.Relays, "\n")
	if p.UploadLimit != nil {
		c.UploadLimit = max(*p.UploadLimit, 0)
	}
	if p.DownloadLimit != nil {
		c.DownloadLimit = max(*p.DownloadLimit, 0)
	}
	if p.Schedule != nil {
		c.Schedule = *p.Schedule
	}
	if p.DefaultFolderPath != nil && *p.DefaultFolderPath != "" {
		c.DefaultFolderPath = *p.DefaultFolderPath
	}
	if p.ArchiveDays != nil && *p.ArchiveDays > 0 {
		c.ArchiveDays = *p.ArchiveDays
	}
	if p.AutoAdd != nil {
		switch *p.AutoAdd {
		case node.AutoAddAll, node.AutoAddOnDemand, node.AutoAddOff:
			c.AutoAdd = *p.AutoAdd
		}
	}
	c.Unlock()
	if err := c.Save(); err != nil {
		return err
	}
	if serversChanged {
		s.n.ShareNetwork() // linked devices use the same servers
	}
	s.n.Reconfigured()
	return nil
}

func cleanList(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ---------- identity ----------

func (s *Server) identityRoute(w http.ResponseWriter, r *http.Request, rest []string) {
	m := r.Method
	switch {
	case len(rest) == 0 && m == "GET":
		writeJSON(w, s.n.Identity())
	case len(rest) == 0 && m == "POST":
		var req struct{ Name string }
		_ = decode(r, &req)
		ok(w, s.n.CreateIdentity(req.Name))
	case len(rest) == 1 && rest[0] == "link" && m == "POST":
		inv, err := s.n.LinkDeviceLink()
		if err != nil {
			ok(w, err)
			return
		}
		writeJSON(w, inv)
	case len(rest) == 1 && rest[0] == "join" && m == "POST":
		var req struct{ Link string }
		_ = decode(r, &req)
		ok(w, s.n.JoinIdentity(req.Link))
	case len(rest) == 0 && m == "DELETE":
		ok(w, s.n.LeaveIdentity())
	case len(rest) == 4 && rest[0] == "folders" && rest[2] == "devices" && m == "POST":
		var req struct{ Undo bool }
		_ = decode(r, &req)
		ok(w, s.n.RemoveFolderFromDevice(rest[1], rest[3], req.Undo))
	case len(rest) == 2 && rest[0] == "devices" && m == "DELETE":
		ok(w, s.n.RemoveIdentityDevice(rest[1]))
	case len(rest) == 2 && rest[0] == "folders" && m == "POST":
		var o node.AddOptions
		_ = decode(r, &o)
		fid, err := s.n.ConnectIdentityFolderByHand(rest[1], o)
		if err != nil {
			ok(w, err)
			return
		}
		writeJSON(w, map[string]string{"id": fid})
	default:
		jsonErr(w, 404, errors.New("not found"))
	}
}

// ---------- server-side file system browsing (folder picker) ----------

type fsEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func (s *Server) fsRoute(w http.ResponseWriter, r *http.Request, rest []string) {
	if len(rest) == 1 && rest[0] == "mkdir" && r.Method == "POST" {
		var req struct{ Path string }
		_ = decode(r, &req)
		if !filepath.IsAbs(req.Path) {
			ok(w, errors.New("absolute path required"))
			return
		}
		ok(w, os.MkdirAll(req.Path, 0o755))
		return
	}
	p := r.URL.Query().Get("path")
	if p == "" {
		p, _ = os.UserHomeDir()
	}
	p = filepath.Clean(p)
	ents, err := os.ReadDir(p)
	if err != nil {
		ok(w, err)
		return
	}
	dirs := []fsEntry{}
	for _, e := range ents {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			dirs = append(dirs, fsEntry{e.Name(), filepath.Join(p, e.Name())})
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name) })
	parent := filepath.Dir(p)
	writeJSON(w, map[string]any{"path": p, "parent": parent, "dirs": dirs, "sep": string(filepath.Separator)})
}

// OpenPath opens a file or folder (or URL) with the desktop's default handler.
func OpenPath(p string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", p)
	case "darwin":
		cmd = exec.Command("open", p)
	default:
		cmd = exec.Command("xdg-open", p)
	}
	return cmd.Start()
}
