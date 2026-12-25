package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// DialDeck: the hub keeps DialDeck's sync data itself (no Nextcloud needed). Devices sign in with
// the hub's username and password once and get their own revocable device password; the browser
// extension then syncs over the small WebDAV subset DialDeck uses (PROPFIND, GET, PUT with
// If-Match / If-None-Match, MKCOL, DELETE). The data stays end-to-end encrypted by the extension.
//
// Optionally the hub runs DialDeck's screenshot worker, which renders thumbnails for new dials with
// a headless browser in another container (Browserless, or any Chrome with remote debugging).

const davPrefix = "/dialdeck/dav/"

type DialDeck struct {
	h        *Hub
	root     string // storage root; devices see it at /dialdeck/dav/
	mu       sync.Mutex
	worker   *exec.Cmd
	wDone    chan struct{}
	wToken   string // internal password the worker uses; never stored
	logs     ring
	statusF  string
	lastUsed map[string]time.Time
}

func newDialDeck(h *Hub) *DialDeck {
	d := &DialDeck{h: h, root: filepath.Join(h.cfg.ConfigDir, "dialdeck", "store"), wToken: randHex(24),
		statusF: filepath.Join(h.cfg.ConfigDir, "dialdeck", "worker-status.json"), lastUsed: map[string]time.Time{}}
	_ = os.MkdirAll(d.root, 0o700)
	go d.flushLastUsed()
	return d
}

func (d *DialDeck) Enabled() bool { return d.h.serviceOn("dialdeck") }

func (d *DialDeck) routes(mux *http.ServeMux) {
	mux.HandleFunc("/dialdeck/dav/", d.dav)
	mux.HandleFunc("OPTIONS /dialdeck/connect", d.cors(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	mux.HandleFunc("POST /dialdeck/connect", d.cors(d.connect))
	mux.HandleFunc("GET /api/dialdeck", d.h.api(d.apiGet))
	mux.HandleFunc("PUT /api/dialdeck", d.h.api(d.apiPut))
	mux.HandleFunc("POST /api/dialdeck/devices", d.h.api(d.apiNewDevice))
	mux.HandleFunc("DELETE /api/dialdeck/devices/{id}", d.h.api(d.apiDeleteDevice))
	mux.HandleFunc("POST /api/dialdeck/test-shots", d.h.api(d.apiTestShots))
	d.backupRoutes(mux)
}

// cors allows the browser extension and the Android app (other origins) to call the endpoint.
// Requests carry no cookies (Basic auth or a JSON body), so this exposes nothing.
func (d *DialDeck) cors(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Access-Control-Allow-Origin", "*")
		hd.Set("Access-Control-Allow-Methods", "GET, HEAD, PUT, DELETE, MKCOL, PROPFIND, OPTIONS, POST")
		hd.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Depth, If-Match, If-None-Match, Destination, Overwrite")
		hd.Set("Access-Control-Expose-Headers", "ETag, DAV, Content-Length")
		hd.Set("Access-Control-Max-Age", "600")
		fn(w, r)
	}
}

func (d *DialDeck) origin(r *http.Request) string {
	if o := env("HUB_PUBLIC_URL", ""); o != "" {
		return strings.TrimRight(o, "/")
	}
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	host := r.Host
	if fh := r.Header.Get("X-Forwarded-Host"); fh != "" && envBool("HUB_TRUST_PROXY", false) {
		host = fh
	}
	return scheme + "://" + host
}

// connect: a device signs in with the hub's credentials and gets its own device password.
func (d *DialDeck) connect(w http.ResponseWriter, r *http.Request) {
	if !d.Enabled() {
		jsonErr(w, 404, errors.New("DialDeck is turned off on this hub"))
		return
	}
	var in struct{ User, Password, Code, Device string }
	if readJSON(r, &in) != nil {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	if x := d.h.at(in.User); x != d.h {
		if d = x.dialdeck; !d.Enabled() {
			jsonErr(w, 403, errors.New("DialDeck isn't open to you: ask the owner of this RaidPilot"))
			return
		}
	}
	if err := d.h.auth.CheckCredentials(r, in.User, in.Password, in.Code); err != nil {
		jsonErr(w, 401, err)
		return
	}
	st := d.h.store.Get().DialDeck
	if st.Storage == "webdav" {
		writeJSON(w, 200, map[string]any{"url": st.DavURL, "username": st.DavUser, "password": st.DavPass, "folder": st.Folder, "storage": "webdav"})
		return
	}
	name := strings.TrimSpace(in.Device)
	if name == "" {
		name = deviceName(r)
	}
	tok, err := d.newDevice(name)
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"url": d.origin(r) + davPrefix, "username": d.h.cfg.User, "password": tok, "folder": "DialDeck", "storage": "hub"})
}

func (d *DialDeck) newDevice(name string) (string, error) {
	if len(name) > 60 {
		name = name[:60]
	}
	tok := "dd-" + randHex(20)
	err := d.h.store.Update(func(s *State) error {
		s.DialDeck.Devices = append(s.DialDeck.Devices, DeviceToken{ID: randHex(6), Name: name, Hash: hashToken(tok), Hint: tok[len(tok)-4:], Created: time.Now()})
		return nil
	})
	return tok, err
}

// ---------- WebDAV subset ----------

func (d *DialDeck) davAuth(r *http.Request) (string, bool) {
	u, p, ok := r.BasicAuth()
	if !ok || !strings.EqualFold(u, d.h.cfg.User) {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(p), []byte(d.wToken)) == 1 {
		return "worker", true
	}
	hsh := hashToken(p)
	for _, dv := range d.h.store.Get().DialDeck.Devices {
		if subtle.ConstantTimeCompare([]byte(hsh), []byte(dv.Hash)) == 1 {
			d.mu.Lock()
			d.lastUsed[dv.ID] = time.Now()
			d.mu.Unlock()
			return dv.ID, true
		}
	}
	return "", false
}

func (d *DialDeck) flushLastUsed() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-d.h.done():
			return
		case <-t.C:
		}
		d.mu.Lock()
		lu := d.lastUsed
		d.lastUsed = map[string]time.Time{}
		d.mu.Unlock()
		if len(lu) == 0 {
			continue
		}
		_ = d.h.store.Update(func(s *State) error {
			for i := range s.DialDeck.Devices {
				if t, ok := lu[s.DialDeck.Devices[i].ID]; ok {
					s.DialDeck.Devices[i].LastUsed = t
				}
			}
			return nil
		})
	}
}

// fsPath maps a request path to a file under the storage root, refusing anything outside it.
func (d *DialDeck) fsPath(p string) (string, string, bool) {
	rel := strings.TrimPrefix(p, strings.TrimSuffix(davPrefix, "/"))
	rel = path.Clean("/" + rel)
	if strings.Contains(rel, "\x00") {
		return "", "", false
	}
	return filepath.Join(d.root, filepath.FromSlash(rel)), rel, true
}

func etagOf(fi os.FileInfo) string {
	return fmt.Sprintf("%x-%x", fi.ModTime().UnixNano(), fi.Size())
}

var davWrite sync.Mutex // makes If-Match checks and the write that follows one step

func (d *DialDeck) dav(w http.ResponseWriter, r *http.Request) {
	d.cors(func(w http.ResponseWriter, r *http.Request) {}).ServeHTTP(w, r)
	w.Header().Set("DAV", "1")
	if r.Method == http.MethodOptions {
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PUT, DELETE, MKCOL, PROPFIND")
		w.WriteHeader(200)
		return
	}
	if !d.Enabled() || d.h.store.Get().DialDeck.Storage == "webdav" {
		http.Error(w, "DialDeck storage on this hub is turned off", 404)
		return
	}
	if _, ok := d.davAuth(r); !ok {
		w.Header().Set("WWW-Authenticate", `Basic realm="DialDeck on S71 Hub"`)
		http.Error(w, "sign in with your device password", 401)
		return
	}
	fp, rel, ok := d.fsPath(r.URL.Path)
	if !ok {
		http.Error(w, "bad path", 400)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		f, err := os.Open(fp)
		if err != nil {
			http.Error(w, "not found", 404)
			return
		}
		defer f.Close()
		fi, _ := f.Stat()
		if fi.IsDir() {
			http.Error(w, "is a folder", 405)
			return
		}
		w.Header().Set("ETag", `"`+etagOf(fi)+`"`)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/octet-stream")
		if inm := r.Header.Get("If-None-Match"); inm != "" && strings.Trim(inm, `"`) == etagOf(fi) {
			w.WriteHeader(304)
			return
		}
		http.ServeContent(w, r, "", fi.ModTime(), f)
	case http.MethodPut:
		if strings.HasSuffix(rel, "/") || rel == "/" {
			http.Error(w, "bad path", 400)
			return
		}
		tmp, err := os.CreateTemp(filepath.Dir(fp), ".upload-*")
		if err != nil {
			http.Error(w, "parent folder missing", 409)
			return
		}
		n, err := io.Copy(tmp, http.MaxBytesReader(w, r.Body, 1<<30))
		tmp.Close()
		if err != nil {
			os.Remove(tmp.Name())
			http.Error(w, "upload failed", 400)
			return
		}
		davWrite.Lock()
		fi, statErr := os.Stat(fp)
		exists := statErr == nil
		if im := r.Header.Get("If-Match"); im != "" && (!exists || (im != "*" && strings.Trim(strings.TrimPrefix(im, "W/"), `"`) != etagOf(fi))) {
			davWrite.Unlock()
			os.Remove(tmp.Name())
			http.Error(w, "changed on the server", 412)
			return
		}
		if inm := r.Header.Get("If-None-Match"); inm == "*" && exists {
			davWrite.Unlock()
			os.Remove(tmp.Name())
			http.Error(w, "already exists", 412)
			return
		}
		err = os.Rename(tmp.Name(), fp)
		var nfi os.FileInfo
		if err == nil {
			nfi, err = os.Stat(fp)
		}
		davWrite.Unlock()
		if err != nil {
			os.Remove(tmp.Name())
			http.Error(w, "write failed", 500)
			return
		}
		_ = n
		w.Header().Set("ETag", `"`+etagOf(nfi)+`"`)
		if exists {
			w.WriteHeader(204)
		} else {
			w.WriteHeader(201)
		}
	case "MKCOL":
		if _, err := os.Stat(fp); err == nil {
			http.Error(w, "exists", 405)
			return
		}
		if err := os.Mkdir(fp, 0o700); err != nil {
			http.Error(w, "parent folder missing", 409)
			return
		}
		w.WriteHeader(201)
	case http.MethodDelete:
		if rel == "/" {
			http.Error(w, "refused", 403)
			return
		}
		if _, err := os.Stat(fp); err != nil {
			http.Error(w, "not found", 404)
			return
		}
		davWrite.Lock()
		err := os.RemoveAll(fp)
		davWrite.Unlock()
		if err != nil {
			http.Error(w, "delete failed", 500)
			return
		}
		w.WriteHeader(204)
	case "PROPFIND":
		d.propfind(w, r, fp, rel)
	default:
		http.Error(w, "method not allowed", 405)
	}
}

func (d *DialDeck) propfind(w http.ResponseWriter, r *http.Request, fp, rel string) {
	fi, err := os.Stat(fp)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	type entry struct {
		href string
		fi   os.FileInfo
	}
	base := strings.TrimSuffix(davPrefix, "/")
	hrefOf := func(rp string, dir bool) string {
		u := (&url.URL{Path: base + rp}).EscapedPath()
		if dir && !strings.HasSuffix(u, "/") {
			u += "/"
		}
		return u
	}
	list := []entry{{hrefOf(rel, fi.IsDir()), fi}}
	if fi.IsDir() && r.Header.Get("Depth") != "0" {
		des, _ := os.ReadDir(fp)
		for _, de := range des {
			if strings.HasPrefix(de.Name(), ".upload-") {
				continue
			}
			if cfi, err := de.Info(); err == nil {
				list = append(list, entry{hrefOf(path.Join(rel, de.Name()), cfi.IsDir()), cfi})
			}
		}
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`)
	for _, e := range list {
		b.WriteString("<d:response><d:href>")
		_ = xml.EscapeText(&b, []byte(e.href))
		b.WriteString("</d:href><d:propstat><d:prop>")
		if e.fi.IsDir() {
			b.WriteString("<d:resourcetype><d:collection/></d:resourcetype>")
		} else {
			fmt.Fprintf(&b, `<d:resourcetype/><d:getcontentlength>%d</d:getcontentlength><d:getetag>"%s"</d:getetag>`, e.fi.Size(), etagOf(e.fi))
		}
		fmt.Fprintf(&b, "<d:getlastmodified>%s</d:getlastmodified>", e.fi.ModTime().UTC().Format(http.TimeFormat))
		b.WriteString("</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>")
	}
	b.WriteString("</d:multistatus>")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(207)
	_, _ = io.WriteString(w, b.String())
}

// ---------- hub API ----------

type ddStats struct {
	HasData   bool      `json:"hasData"`
	Encrypted bool      `json:"encrypted"`
	Size      int64     `json:"size"`
	Updated   time.Time `json:"updated"`
	Packs     int       `json:"packs"`
	Snapshots int       `json:"snapshots"`
}

func (d *DialDeck) stats(folder string) ddStats {
	var s ddStats
	dir := filepath.Join(d.root, folder)
	if fi, err := os.Stat(filepath.Join(dir, "dialdeck.bundle")); err == nil {
		s.HasData, s.Updated = true, fi.ModTime()
	}
	if _, err := os.Stat(filepath.Join(dir, "keyinfo.json")); err == nil {
		s.Encrypted = true
	}
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			s.Size += fi.Size()
			switch filepath.Base(filepath.Dir(p)) {
			case "packs":
				s.Packs++
			case "snapshots":
				s.Snapshots++
			}
		}
		return nil
	})
	return s
}

func (d *DialDeck) apiGet(w http.ResponseWriter, r *http.Request, _ *Session) {
	st := d.h.store.Get().DialDeck
	devs := st.Devices
	if devs == nil {
		devs = []DeviceToken{} // the page counts them
	}
	for i := range devs {
		devs[i].Hash = ""
	}
	var ws map[string]any
	if b, err := os.ReadFile(d.statusF); err == nil {
		_ = json.Unmarshal(b, &ws)
	}
	d.mu.Lock()
	running := d.worker != nil
	d.mu.Unlock()
	writeJSON(w, 200, map[string]any{
		"enabled": d.Enabled(), "person": d.h.main != nil, "storage": st.Storage, "davUrl": st.DavURL, "davUser": st.DavUser, "davPassSet": st.DavPass != "",
		"folder": st.Folder, "hubDavUrl": d.origin(r) + davPrefix, "user": d.h.cfg.User,
		"passphraseSet": st.Passphrase != "", "shotsMode": st.ShotsMode, "shotsUrl": st.ShotsURL, "shotsTokenSet": st.ShotsToken != "",
		"devices": devs, "stats": d.stats("DialDeck"), "worker": map[string]any{"running": running, "status": ws, "log": append([]string{}, tail(d.logs.all(), 12)...)},
	})
}

func tail(s []string, n int) []string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func (d *DialDeck) apiPut(w http.ResponseWriter, r *http.Request, _ *Session) {
	if d.h.main != nil { // other storage and pictures of pages reach into the home network
		jsonErr(w, 403, errOwnerSets)
		return
	}
	var in struct {
		Storage, DavURL, DavUser, Folder, ShotsMode, ShotsURL string
		DavPass, Passphrase, ShotsToken                       *string
	}
	if readJSON(r, &in) != nil {
		jsonErr(w, 400, errors.New("bad request"))
		return
	}
	err := d.h.store.Update(func(s *State) error {
		dd := &s.DialDeck
		if in.Storage == "hub" || in.Storage == "webdav" {
			dd.Storage = in.Storage
		}
		if in.Storage == "webdav" {
			if !strings.HasPrefix(in.DavURL, "http://") && !strings.HasPrefix(in.DavURL, "https://") {
				return errors.New("enter the WebDAV address, starting with https://")
			}
			dd.DavURL, dd.DavUser = strings.TrimSpace(in.DavURL), strings.TrimSpace(in.DavUser)
			if !strings.HasSuffix(dd.DavURL, "/") {
				dd.DavURL += "/"
			}
		}
		if in.Folder != "" {
			dd.Folder = strings.Trim(in.Folder, "/ ")
		}
		if in.DavPass != nil {
			dd.DavPass = *in.DavPass
		}
		if in.Passphrase != nil {
			dd.Passphrase = *in.Passphrase
		}
		if in.ShotsToken != nil {
			dd.ShotsToken = *in.ShotsToken
		}
		switch in.ShotsMode {
		case "off", "browserless", "cdp":
			dd.ShotsMode = in.ShotsMode
		case "":
		default:
			return errors.New("unknown screenshot mode")
		}
		if in.ShotsMode != "" && in.ShotsMode != "off" {
			u := strings.TrimSpace(in.ShotsURL)
			if !strings.Contains(u, "://") {
				return errors.New("enter the screenshot service address, for example http://192.168.1.10:3000")
			}
			dd.ShotsURL = u
		}
		return nil
	})
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	d.RestartWorker()
	d.apiGet(w, r, nil)
}

func (d *DialDeck) apiNewDevice(w http.ResponseWriter, r *http.Request, _ *Session) {
	var in struct{ Name string }
	_ = readJSON(r, &in)
	if strings.TrimSpace(in.Name) == "" {
		in.Name = "Device"
	}
	tok, err := d.newDevice(strings.TrimSpace(in.Name))
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]string{"password": tok, "url": d.origin(r) + davPrefix, "username": d.h.cfg.User})
}

func (d *DialDeck) apiDeleteDevice(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	_ = d.h.store.Update(func(s *State) error {
		out := s.DialDeck.Devices[:0]
		for _, dv := range s.DialDeck.Devices {
			if dv.ID != id {
				out = append(out, dv)
			}
		}
		s.DialDeck.Devices = out
		return nil
	})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// apiTestShots asks the worker script to take one screenshot of a test page with the given
// settings, so the DialDeck page can say whether the screenshot service is reachable.
func (d *DialDeck) apiTestShots(w http.ResponseWriter, r *http.Request, _ *Session) {
	var in struct{ Mode, URL, Token string }
	_ = readJSON(r, &in)
	st := d.h.store.Get().DialDeck
	if in.Token == "" {
		in.Token = st.ShotsToken
	}
	cmd := exec.Command("node", filepath.Join(d.h.cfg.AppsDir, "dialdeck/server/worker/worker.mjs"), "--test")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=/tmp", "SHOTS_MODE=" + in.Mode, "BROWSERLESS_URL=" + in.URL, "CDP_URL=" + in.URL, "BROWSERLESS_TOKEN=" + in.Token}
	cmd.SysProcAttr = d.creds()
	out, err := runWithTimeout(cmd, 90*time.Second)
	// The worker prints one JSON line: {ok, mode, bytes, ms} or {ok:false, error}.
	var res map[string]any
	if json.Unmarshal([]byte(lastLine(out, nil)), &res) == nil && res["ok"] != nil {
		writeJSON(w, 200, res)
		return
	}
	msg := strings.TrimSpace(lastLine(out, err))
	if msg == "" {
		msg = "the test did not finish"
	}
	writeJSON(w, 200, map[string]any{"ok": false, "error": msg})
}

func lastLine(out []byte, err error) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if l := lines[len(lines)-1]; l != "" {
		return l
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func runWithTimeout(cmd *exec.Cmd, t time.Duration) ([]byte, error) {
	var buf strings.Builder
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return []byte(buf.String()), err
	case <-time.After(t):
		_ = cmd.Process.Kill()
		return []byte(buf.String()), errors.New("timed out")
	}
}

func (d *DialDeck) creds() *syscall.SysProcAttr {
	a := &syscall.SysProcAttr{Setpgid: true}
	if os.Geteuid() == 0 {
		a.Credential = &syscall.Credential{Uid: uint32(d.h.cfg.PUID), Gid: uint32(d.h.cfg.PGID)}
	}
	return a
}

// ---------- screenshot worker ----------

func (d *DialDeck) StartWorker() {
	st := d.h.store.Get().DialDeck
	if d.h.main != nil || !d.Enabled() || st.ShotsMode == "" || st.ShotsMode == "off" {
		return
	}
	davURL, user, pass := "http://127.0.0.1"+listenPort(d.h.cfg.Listen)+davPrefix, d.h.cfg.User, d.wToken
	if st.Storage == "webdav" {
		davURL, user, pass = st.DavURL, st.DavUser, st.DavPass
	}
	_ = os.MkdirAll(filepath.Dir(d.statusF), 0o755)
	if os.Geteuid() == 0 {
		_ = os.Lchown(filepath.Dir(d.statusF), d.h.cfg.PUID, d.h.cfg.PGID)
	}
	cmd := exec.Command("node", filepath.Join(d.h.cfg.AppsDir, "dialdeck/server/worker/worker.mjs"))
	cmd.Dir = filepath.Join(d.h.cfg.AppsDir, "dialdeck")
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=/tmp", "TZ=" + os.Getenv("TZ"),
		"DAV_URL=" + davURL, "DAV_USER=" + user, "DAV_PASSWORD=" + pass, "DAV_FOLDER=" + st.Folder,
		"PASSPHRASE=" + st.Passphrase, "SHOTS_MODE=" + st.ShotsMode,
		"BROWSERLESS_URL=" + st.ShotsURL, "CDP_URL=" + st.ShotsURL, "BROWSERLESS_TOKEN=" + st.ShotsToken,
		"POLL_SECONDS=" + env("DIALDECK_POLL_SECONDS", "20"), "STATUS_FILE=" + d.statusF,
	}
	cmd.SysProcAttr = d.creds()
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	go func() {
		buf := make([]byte, 4096)
		var line []byte
		for {
			n, err := pr.Read(buf)
			for _, c := range buf[:n] {
				if c == '\n' {
					d.logs.add(string(line))
					log.Printf("[dialdeck] %s", line)
					line = line[:0]
				} else {
					line = append(line, c)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	if err := cmd.Start(); err != nil {
		d.logs.add("could not start the screenshot worker: " + err.Error())
		pw.Close()
		return
	}
	done := make(chan struct{})
	d.mu.Lock()
	d.worker, d.wDone = cmd, done
	d.mu.Unlock()
	go func() {
		err := cmd.Wait()
		pw.Close()
		d.mu.Lock()
		again := d.worker == cmd
		d.worker = nil
		d.mu.Unlock()
		close(done)
		if again { // crashed: try again shortly
			d.logs.add(fmt.Sprintf("screenshot worker stopped (%v); restarting in 30 s", err))
			time.Sleep(30 * time.Second)
			d.mu.Lock()
			idle := d.worker == nil
			d.mu.Unlock()
			if idle {
				d.StartWorker()
			}
		}
	}()
}

func (d *DialDeck) StopWorker() {
	d.mu.Lock()
	cmd, done := d.worker, d.wDone
	d.worker = nil
	d.mu.Unlock()
	if cmd == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}
}

func (d *DialDeck) RestartWorker() {
	d.StopWorker()
	d.StartWorker()
}

func listenPort(l string) string {
	if i := strings.LastIndex(l, ":"); i >= 0 {
		return l[i:]
	}
	return ":8080"
}

var _ = sha256.Sum256
var _ = hex.EncodeToString
