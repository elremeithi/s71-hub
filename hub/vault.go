package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Vaultwarden keeps passwords for the Bitwarden apps. RaidPilot runs the official program and web
// page, unmodified, like its other apps (the Dockerfile takes both from Vaultwarden's own image).
//
// It answers at an address of its own (https://vault.example.com), which leads to the hub's usual
// port: every path there is Vaultwarden's, with its own sign-in, so the Bitwarden apps work as with
// any other server. The hub's sign-in is only needed for its settings and its admin page.
//
// Everything about it is in one folder, the settings here included, so that one backup of it is
// all a new server needs. It has a schedule of its own, besides the full backups, and never stops
// for one: Vaultwarden makes a clean copy of its database while it runs.

const (
	vaultApp     = "vaultwarden"
	vaultPort    = 47809
	vaultOwn     = "/.s71/" // paths at its address that are the hub's
	vaultCookie  = "s71_vault_admin"
	vaultAdminOn = time.Hour
	vaultMask    = "********"
)

var errAppVault = errors.New("an app can't change Vaultwarden: open RaidPilot in a browser")

// VaultConf is kept in the vault's own folder (raidpilot.json).
type VaultConf struct {
	On      bool              `json:"on"`
	Address string            `json:"address,omitempty"`
	Reached string            `json:"reached,omitempty"` // the address, once it was seen to lead here
	SignUps bool              `json:"signUps,omitempty"` // anybody who opens the address may make an account
	Extra   map[string]string `json:"extra,omitempty"`   // more of Vaultwarden's own settings
	Backup  VaultSchedule     `json:"backup"`
}

// VaultSchedule is the vault's own backups: the newest Keep of them stay, and one of each of the last Days days.
type VaultSchedule struct {
	Off   bool   `json:"off,omitempty"`
	Every string `json:"every"` // 1h, 3h, 6h, 12h or daily
	Keep  int    `json:"keep"`
	Days  int    `json:"days"`
}

func (s VaultSchedule) every() time.Duration { return backupEvery(BackupState{Every: s.Every}) }

func (s *VaultSchedule) check() error {
	if !slices.Contains([]string{"1h", "3h", "6h", "12h", "daily"}, s.Every) {
		return errors.New("how often: 1h, 3h, 6h, 12h or daily")
	}
	if s.Keep < 1 || s.Keep > 500 {
		return errors.New("keep between 1 and 500 of the newest backups")
	}
	if s.Days < 0 || s.Days > 365 {
		return errors.New("keep one a day for 0 to 365 days")
	}
	return nil
}

// vaultLast says how the schedule is doing. It is the hub's, not the vault's: it isn't backed up.
type vaultLast struct {
	Checked time.Time `json:"checked,omitzero"` // the last time it was looked at, also when nothing had changed
	Saved   time.Time `json:"saved,omitzero"`
	File    string    `json:"file,omitempty"`
	Sum     string    `json:"sum,omitempty"` // of what's in File
	Error   string    `json:"error,omitempty"`
	Version string    `json:"version,omitempty"` // of Vaultwarden, the last time it started
	Before  string    `json:"before,omitempty"`  // the backup from just before it became that version: it stays until the next
}

type Vault struct {
	h    *Hub
	base string // Vaultwarden's address inside the container
	bin  string
	dir  string
	id   string // of this start of the hub, to see whether the address leads here
	http *http.Client
	rp   *httputil.ReverseProxy

	sw      sync.Mutex // one switch or restart at a time
	mu      sync.Mutex
	c       VaultConf
	last    vaultLast
	lastKey string // the scheduled run last dealt with
	pending string // the sum of the backup being made
	hubs    []string
	token   string // of Vaultwarden's admin page: only the hub knows it
	tickets map[string]time.Time
	admin   string // the cookie that opens the admin page, until adminTo
	adminTo time.Time
}

func vaultDef(program, dir string) *AppDef {
	return &AppDef{
		ID: vaultApp, Name: "Vaultwarden", Desc: "Passwords for the Bitwarden apps, with a backup every hour.",
		Port: vaultPort, OptIn: true, NoPage: true, Config: dir,
		Cmd: []string{filepath.Join(program, "vaultwarden")}, Dir: program, LogLine: vaultLogLine,
	}
}

// vaultLogLine reads Vaultwarden's log lines: "[2026-12-25 17:45:03.513][vaultwarden::auth][INFO] text".
var reVaultLog = regexp.MustCompile(`^\[\d{4}-[^\]]*\]\[([^\]]*)\]\[([A-Z]+)\s*\] (.*)$`)

func vaultLogLine(s string) (string, string) {
	if strings.Contains(s, "secure Argon2 PHC") || strings.Contains(s, "secure-the-admin_token") {
		return "info", "" // its admin page's password is random, new at each start, and never leaves the hub
	}
	m := reVaultLog.FindStringSubmatch(s)
	if m == nil {
		if t := strings.TrimSpace(s); t == "" || strings.ContainsAny(t[:1], `/|\`) || strings.Contains(t, "ADMIN_TOKEN") { // the box at its start
			return "info", ""
		}
		if strings.ContainsAny(s[len(s)-1:], "{}()[],") { // the inside of an error, spread over many lines
			return "debug", ""
		}
		return guessLevel(s), trimTo(strings.TrimSpace(s), 400)
	}
	if m[2] == "INFO" && (m[1] == "request" || m[1] == "response") { // each one: what goes wrong has a line of its own
		return "info", ""
	}
	lvl := map[string]string{"WARN": "warn", "ERROR": "error", "DEBUG": "debug", "TRACE": "debug"}[m[2]]
	return cmp.Or(lvl, "info"), trimTo(m[3], 400)
}

func newVault(h *Hub) *Vault {
	v := &Vault{h: h, base: "http://127.0.0.1:" + strconv.Itoa(vaultPort), id: randHex(16), token: randHex(32), tickets: map[string]time.Time{}}
	p := h.apps.Get(vaultApp)
	if p == nil {
		return v
	}
	v.dir, v.bin = p.def.Config, p.def.Cmd[0]
	tr := &http.Transport{MaxIdleConnsPerHost: 16, IdleConnTimeout: 30 * time.Second}
	v.http = &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	v.rp = v.proxy(tr)
	v.load()
	if b, err := os.ReadFile(v.lastFile()); err == nil {
		_ = json.Unmarshal(b, &v.last)
	}
	if c := v.conf(); c.On && c.Address != "" && !p.def.Locked {
		p.def.on.Store(true)
		p.state = "stopped"
	}
	return v
}

func (v *Vault) confFile() string { return filepath.Join(v.dir, "raidpilot.json") }
func (v *Vault) lastFile() string {
	return filepath.Join(v.h.cfg.ConfigDir, "hub", "vault-backup.json")
}

func (v *Vault) load() {
	c := VaultConf{Backup: VaultSchedule{Every: "1h", Keep: 48, Days: 30}}
	if b, err := os.ReadFile(v.confFile()); err == nil {
		if err := json.Unmarshal(b, &c); err != nil {
			L.Errorf(vaultApp, "its settings (raidpilot.json) can't be read: %v", err)
		}
	}
	if c.Backup.check() != nil {
		c.Backup = VaultSchedule{Off: c.Backup.Off, Every: "1h", Keep: 48, Days: 30}
	}
	v.mu.Lock()
	v.c = c
	v.mu.Unlock()
}

func (v *Vault) conf() VaultConf {
	v.mu.Lock()
	defer v.mu.Unlock()
	c := v.c
	c.Extra = maps.Clone(c.Extra)
	return c
}

// change changes the settings and keeps them.
func (v *Vault) change(fn func(c *VaultConf)) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	c := v.c
	c.Extra = maps.Clone(c.Extra)
	fn(&c)
	if err := v.write(c); err != nil {
		return err
	}
	v.c = c
	return nil
}

func (v *Vault) write(c VaultConf) error {
	if err := os.MkdirAll(v.dir, 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := writeFileAtomic(v.confFile(), append(b, '\n'), 0o600); err != nil {
		return err
	}
	_ = os.Chown(v.confFile(), v.h.cfg.PUID, v.h.cfg.PGID)
	return nil
}

// reload reads the settings again, after a backup was brought back or a vault moved in.
func (v *Vault) reload() {
	v.load()
	v.Apply()
}

func (v *Vault) app() *Proc {
	if v == nil || v.h == nil || v.h.apps == nil {
		return nil
	}
	return v.h.apps.Get(vaultApp)
}

func (v *Vault) allowed() bool { p := v.app(); return p != nil && !p.def.Locked }

// Enabled says whether it's switched on. It runs once it has an address too.
func (v *Vault) Enabled() bool { return v.allowed() && v.conf().On }

func (v *Vault) Switch(on bool) error {
	if err := v.change(func(c *VaultConf) { c.On = on }); err != nil {
		return err
	}
	go v.Apply()
	return nil
}

// Apply starts or stops it, as the settings say now.
func (v *Vault) Apply() {
	v.sw.Lock()
	defer v.sw.Unlock()
	c := v.conf()
	v.h.apps.SetOn(vaultApp, c.On && c.Address != "")
}

// restart makes it read its settings again.
func (v *Vault) restart() {
	v.sw.Lock()
	defer v.sw.Unlock()
	c := v.conf()
	if !c.On || c.Address == "" {
		v.h.apps.SetOn(vaultApp, false)
		return
	}
	if p := v.app(); !p.def.On() {
		v.h.apps.SetOn(vaultApp, true)
		return
	}
	v.h.apps.Stop(vaultApp)
	v.h.apps.Start(vaultApp)
}

// brief is what the menu and the page's routes need to know. It also notes where the owner has RaidPilot open.
func (v *Vault) brief(r *http.Request) map[string]any {
	if !v.Enabled() {
		return map[string]any{"enabled": false}
	}
	v.seen(r)
	c := v.conf()
	return map[string]any{"enabled": true, "address": c.Address, "ready": c.Address != "" && c.Reached == c.Address}
}

// ---------- its settings ----------

// Settings of Vaultwarden that the hub decides on: where things are, how it's reached and who
// gets in. They can't be set as "more settings", and are taken out of what the admin page saved.
var vaultManaged = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`DOMAIN SIGNUPS_ALLOWED ADMIN_TOKEN DISABLE_ADMIN_TOKEN ADMIN_SESSION_LIFETIME
		DATA_FOLDER DATABASE_URL ENV_FILE RSA_KEY_FILENAME ATTACHMENTS_FOLDER SENDS_FOLDER ICON_CACHE_FOLDER TMP_FOLDER TEMPLATES_FOLDER
		WEB_VAULT_FOLDER WEB_VAULT_ENABLED IP_HEADER LOG_FILE USE_SYSLOG EXTENDED_LOGGING LOG_TIMESTAMP_FORMAT ALLOWED_IFRAME_ANCESTORS
		ENABLE_WEBSOCKET WEBSOCKET_ENABLED WEBSOCKET_ADDRESS WEBSOCKET_PORT USE_SENDMAIL SENDMAIL_COMMAND
		ENABLE_DB_WAL TZ PATH HOME USER SHELL PWD`) {
		vaultManaged[k] = true
	}
}

var reVaultSet = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{1,60}$`)

func vaultSetting(k string) error {
	if !reVaultSet.MatchString(k) {
		return fmt.Errorf("%q isn't one of Vaultwarden's settings: they look like SMTP_HOST", k)
	}
	if vaultManaged[k] || strings.HasPrefix(k, "ROCKET_") || strings.HasPrefix(k, "LD_") || strings.HasPrefix(k, "S71_") {
		return fmt.Errorf("RaidPilot sets %s itself", k)
	}
	return nil
}

var reVaultSecret = regexp.MustCompile(`PASS|SECRET|KEY|TOKEN`)

// vaultLines reads "NAME=value" lines. A value left as it was shown keeps the one in old.
func vaultLines(s string, old map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, val, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		k, val = strings.TrimSpace(k), strings.TrimSpace(val)
		if !ok {
			return nil, fmt.Errorf("write each setting as NAME=value: %q", trimTo(line, 40))
		}
		if err := vaultSetting(k); err != nil {
			return nil, err
		}
		if n := len(val); n > 1 && (val[0] == '"' || val[0] == '\'') && val[n-1] == val[0] {
			val = val[1 : n-1]
		}
		if len(val) > 4000 || strings.ContainsRune(val, 0) {
			return nil, fmt.Errorf("the value of %s is too long", k)
		}
		if val == vaultMask {
			val = old[k]
		}
		if val != "" {
			out[k] = val
		}
	}
	if len(out) > 100 {
		return nil, errors.New("that's more settings than Vaultwarden has")
	}
	return out, nil
}

// vaultShown is the settings as lines, without the secret ones' values.
func vaultShown(m map[string]string) string {
	var sb strings.Builder
	for _, k := range slices.Sorted(maps.Keys(m)) {
		val := m[k]
		if reVaultSecret.MatchString(k) {
			val = vaultMask
		}
		sb.WriteString(k + "=" + val + "\n")
	}
	return sb.String()
}

// env is what Vaultwarden is started with. h.appEnv asks for it at every start.
func (v *Vault) env() map[string]string {
	c := v.conf()
	v.tidyConfig()
	v.beforeNew(appVersions[vaultApp])
	out := map[string]string{"SHOW_PASSWORD_HINT": "false"}
	maps.Copy(out, c.Extra)
	maps.Copy(out, map[string]string{
		"DATA_FOLDER": v.dir, "WEB_VAULT_FOLDER": filepath.Join(filepath.Dir(v.bin), "web-vault"),
		"ROCKET_PROFILE": "release", "ROCKET_ADDRESS": "127.0.0.1", "ROCKET_PORT": strconv.Itoa(vaultPort), "ROCKET_CLI_COLORS": "false",
		"DOMAIN": c.Address, "SIGNUPS_ALLOWED": strconv.FormatBool(c.SignUps), "IP_HEADER": "X-Real-IP",
		"ADMIN_TOKEN": v.token, "ADMIN_SESSION_LIFETIME": strconv.Itoa(int(vaultAdminOn / time.Minute)),
	})
	return out
}

// beforeNew keeps the vault as it was, before another version of Vaultwarden starts on it for the
// first time: that one may change the database, and the older one can't read it any more then.
// Vaultwarden waits for it, a second or so. A backup that fails doesn't keep the vault shut.
func (v *Vault) beforeNew(now string) {
	v.mu.Lock()
	last := v.last
	v.mu.Unlock()
	if v.h.backups == nil || now == "" || last.Version == now {
		return
	}
	file := ""
	if _, err := os.Stat(filepath.Join(v.dir, "db.sqlite3")); err == nil && last.Version != "" {
		if _, err := v.h.backups.start(vaultApp); err != nil {
			L.Warnf(vaultApp, "no backup before the update to %s: %v", now, err)
		} else {
			for v.h.backups.busy() {
				time.Sleep(20 * time.Millisecond)
			}
			if j := v.h.backups.lastJob(); j.Error != "" {
				L.Errorf(vaultApp, "the backup before the update to %s failed: %s", now, j.Error)
			} else {
				file = j.Result
				L.Infof(vaultApp, "updated from %s to %s. The vault as it was is in %s", last.Version, now, file)
			}
		}
	}
	v.note(func(l *vaultLast) {
		l.Version = now
		if last.Version != "" {
			l.Before = file
		}
	})
}

// tidyConfig takes the settings that the hub decides on out of config.json, where Vaultwarden's
// admin page keeps what was changed there: what's in it wins over what a program is started with.
func (v *Vault) tidyConfig() {
	file := filepath.Join(v.dir, "config.json")
	b, err := os.ReadFile(file)
	if err != nil {
		return
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return // Vaultwarden says so itself
	}
	n := len(m)
	maps.DeleteFunc(m, func(k string, _ json.RawMessage) bool {
		k = strings.ToUpper(k)
		return vaultManaged[k] || strings.HasPrefix(k, "ROCKET_") || k == "_ENABLE_SENDMAIL"
	})
	if len(m) == n {
		return
	}
	out, _ := json.MarshalIndent(m, "", "  ")
	if err := writeFileAtomic(file, out, 0o600); err != nil {
		L.Warnf(vaultApp, "config.json: %v", err)
		return
	}
	_ = os.Chown(file, v.h.cfg.PUID, v.h.cfg.PGID)
}

// vaultAddress reads the address the Bitwarden apps use. hub is where this RaidPilot was opened.
func (v *Vault) vaultAddress(s, hub string) (string, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(strings.ToLower(s))
	if err != nil || u.Host == "" {
		return "", errors.New("that isn't an address, like https://vault.example.com")
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	if port := u.Port(); port == "" || port == map[string]string{"https": "443", "http": "80"}[u.Scheme] {
		u.Host = host
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", errors.New("the vault needs an address of its own, without a path: https://vault.example.com")
	}
	if host != "localhost" { // which browsers trust without https, for trying things out
		if u.Scheme != "https" {
			return "", errors.New("the Bitwarden apps only work with https, so the address must start with https://")
		}
		if net.ParseIP(host) != nil || !reHost.MatchString(host) {
			return "", errors.New("the vault needs a name, like vault.example.com: an IP address has no https certificate that phones trust")
		}
	}
	if host == hostOnly(hub) {
		return "", errors.New("that's RaidPilot's own address. The vault needs another name, like vault.example.com")
	}
	if id := v.h.store.Get().Import.Hosts[host]; id != "" {
		return "", fmt.Errorf("%s already leads to %s", host, id)
	}
	st := v.h.store.Get()
	for _, own := range []string{env("HUB_PUBLIC_URL", ""), st.Drop.Address, "//" + st.Links.Host, "//" + st.Public.Host} {
		if o, err := url.Parse(strings.ToLower(own)); err == nil && o.Hostname() == host {
			return "", fmt.Errorf("%s is already used by RaidPilot", host)
		}
	}
	return u.Scheme + "://" + u.Host, nil
}

// ---------- at its address ----------

// host is the vault's name, without a port.
func (v *Vault) host() string {
	if v == nil {
		return ""
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	_, host, _ := strings.Cut(v.c.Address, "://")
	return hostOnly(host)
}

// at says whether a request came to the vault's address.
func (v *Vault) at(r *http.Request) bool {
	h := v.host()
	return h != "" && v.rp != nil && hostOnly(r.Host) == h
}

// seen remembers where the owner has RaidPilot open: only pages from there may show the vault inside them.
func (v *Vault) seen(r *http.Request) {
	if v == nil || v.rp == nil {
		return
	}
	u, err := url.Parse("http://" + r.Host)
	if err != nil || u.Host != r.Host || strings.ContainsAny(r.Host, " ;,'\"") {
		return
	}
	a := "http://" + r.Host
	if isHTTPS(r) {
		a = "https://" + r.Host
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if slices.Contains(v.hubs, a) {
		return
	}
	if len(v.hubs) >= 12 {
		v.hubs = v.hubs[1:]
	}
	v.hubs = append(v.hubs, a)
}

func (v *Vault) proxy(tr http.RoundTripper) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport: tr, FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			u, _ := url.Parse(v.base)
			pr.SetURL(u)
			pr.Out.Host = pr.In.Host
			for k := range pr.Out.Header { // Vaultwarden limits sign-in attempts by address, so nobody gives their own
				if l := strings.ToLower(k); strings.HasPrefix(l, "x-forwarded") || strings.HasPrefix(l, "x-s71") || l == "x-real-ip" || l == "forwarded" {
					pr.Out.Header.Del(k)
				}
			}
			pr.Out.Header.Set("X-Real-IP", clientIP(pr.In))
			stripHubCookie(pr.Out)
			withoutCookie(pr.Out, vaultCookie)
		},
		ModifyResponse: func(res *http.Response) error {
			p := res.Header.Get("Content-Security-Policy")
			if p == "" {
				return nil
			}
			v.mu.Lock()
			hubs := strings.Join(v.hubs, " ")
			v.mu.Unlock()
			if hubs != "" && strings.Contains(p, "frame-ancestors 'self'") && !strings.HasPrefix(res.Request.URL.Path, "/admin") {
				res.Header.Set("Content-Security-Policy", strings.Replace(p, "frame-ancestors 'self'", "frame-ancestors 'self' "+hubs, 1))
				res.Header.Del("X-Frame-Options") // says the same to old browsers, without the hub's address
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			L.Once("proxy:"+vaultApp, time.Minute, vaultApp, "error", "not answering through the hub (%s %s): %v", r.Method, r.URL.Path, err)
			vaultDown(w)
		},
	}
}

func withoutCookie(r *http.Request, name string) {
	cs := r.Cookies()
	if !slices.ContainsFunc(cs, func(c *http.Cookie) bool { return c.Name == name }) {
		return
	}
	r.Header.Del("Cookie")
	for _, c := range cs {
		if c.Name != name {
			r.AddCookie(c)
		}
	}
}

func vaultDown(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "30")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = io.WriteString(w, "Vaultwarden isn't answering. It may be starting: try again in a moment.\n")
}

// serve answers a request to the vault's address.
func (v *Vault) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == vaultOwn+"hello": // the hub itself, to see whether the address leads here (reach)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"id": v.id, "live": strings.EqualFold(r.Header.Get("Upgrade"), "websocket")})
	case strings.HasPrefix(r.URL.Path, vaultOwn) && r.URL.Path != vaultOwn+"admin":
		http.NotFound(w, r)
	case !v.Enabled():
		http.Error(w, "Vaultwarden is switched off in RaidPilot.", http.StatusServiceUnavailable)
	case r.URL.Path == vaultOwn+"admin":
		v.openAdmin(w, r)
	case (r.URL.Path == "/admin" || strings.HasPrefix(r.URL.Path, "/admin/")) && !v.isAdmin(r):
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "The admin page opens from RaidPilot: Vaultwarden, Settings, Admin page.", http.StatusForbidden)
	default:
		if p := v.app(); p == nil || !p.def.On() {
			vaultDown(w)
			return
		}
		v.rp.ServeHTTP(w, r)
	}
}

// ---------- the admin page ----------

// Vaultwarden's admin page (accounts, two-step sign-in, trying out mail) is closed to everybody at
// its address. The owner opens it from RaidPilot, with their code: a link that works once within a
// minute signs their browser in, for an hour.

func (v *Vault) ticket() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(v.tickets, func(_ string, to time.Time) bool { return now.After(to) })
	t := randHex(24)
	v.tickets[t] = now.Add(time.Minute)
	return t
}

func (v *Vault) isAdmin(r *http.Request) bool {
	c, err := r.Cookie(vaultCookie)
	if err != nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.admin != "" && time.Now().Before(v.adminTo) && subtle.ConstantTimeCompare([]byte(c.Value), []byte(v.admin)) == 1
}

func (v *Vault) openAdmin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	v.mu.Lock()
	t := r.URL.Query().Get("t")
	to, ok := v.tickets[t]
	delete(v.tickets, t)
	v.mu.Unlock()
	if !ok || time.Now().After(to) || r.Method != http.MethodGet {
		http.Error(w, "This link has been used, or is older than a minute. Open the admin page from RaidPilot again.", http.StatusForbidden)
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), "POST", v.base+"/admin", strings.NewReader(url.Values{"token": {v.token}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Real-IP", clientIP(r))
	req.Host = r.Host
	res, err := v.http.Do(req)
	if err != nil {
		vaultDown(w)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	res.Body.Close()
	cookies := res.Header.Values("Set-Cookie")
	if res.StatusCode >= 400 || len(cookies) == 0 {
		L.Errorf(vaultApp, "its admin page refused RaidPilot (%d)", res.StatusCode)
		http.Error(w, "Vaultwarden's admin page didn't open. Restart Vaultwarden under Settings, Apps, and try again.", http.StatusBadGateway)
		return
	}
	pass := randHex(24)
	v.mu.Lock()
	v.admin, v.adminTo = pass, time.Now().Add(vaultAdminOn)
	v.mu.Unlock()
	for _, c := range cookies {
		w.Header().Add("Set-Cookie", c)
	}
	http.SetCookie(w, &http.Cookie{Name: vaultCookie, Value: pass, Path: "/admin", MaxAge: int(vaultAdminOn / time.Second), HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: strings.HasPrefix(v.conf().Address, "https:")})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// a page in between: strict cookies aren't sent along with a redirect from another site
	_, _ = io.WriteString(w, `<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=/admin"><title>Vaultwarden</title><p><a href="/admin">Admin page</a></p>`)
}

// ---------- is its address right? ----------

type vaultReach struct {
	OK   bool   `json:"ok"`
	Live bool   `json:"live"` // changes show at once in the apps (WebSockets)
	Text string `json:"text"`
	More string `json:"more,omitempty"`
}

// reach asks for the vault's address as a phone would, and looks whether this hub answers.
func (v *Vault) reach(ctx context.Context) vaultReach {
	a := v.conf().Address
	host := strings.TrimPrefix(strings.TrimPrefix(a, "https://"), "http://")
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", a+vaultOwn+"hello", nil)
	if err != nil {
		return vaultReach{Text: err.Error()}
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	res, err := checkHTTP.Do(req)
	if err != nil {
		var dns *net.DNSError
		var cert *tls.CertificateVerificationError
		switch {
		case errors.As(err, &dns):
			return vaultReach{Text: host + " has no address yet: add the name to your domain (or to your home's DNS).", More: err.Error()}
		case errors.As(err, &cert):
			return vaultReach{Text: "The https certificate at " + host + " isn't right, so phones refuse it. Give the site a certificate for this name.", More: err.Error()}
		}
		return vaultReach{Text: "Nothing answers at " + host + ".", More: err.Error()}
	}
	defer res.Body.Close()
	var hi struct {
		ID   string
		Live bool
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if json.Unmarshal(b, &hi) != nil || hi.ID == "" {
		if res.StatusCode >= 500 {
			return vaultReach{Text: fmt.Sprintf("Your proxy answers at %s, but doesn't reach RaidPilot (%d). Check where the site goes.", host, res.StatusCode)}
		}
		return vaultReach{Text: "Something else answers at " + host + ", not this RaidPilot. Send the site to RaidPilot instead.", More: fmt.Sprintf("HTTP %d", res.StatusCode)}
	}
	if hi.ID != v.id {
		return vaultReach{Text: "Another RaidPilot answers at " + host + "."}
	}
	if v.conf().Reached != a {
		_ = v.change(func(c *VaultConf) { c.Reached = a })
	}
	if !hi.Live {
		return vaultReach{OK: true, Text: host + " leads here. WebSockets are off in your proxy, so a change on one device shows late on the others.", More: "Switch on WebSockets for this site."}
	}
	return vaultReach{OK: true, Live: true, Text: host + " leads here, with https."}
}

// ---------- backups ----------

var reVaultCopy = regexp.MustCompile(`Backup to '([^']+)' was successful`)

// copyDB has Vaultwarden make a clean copy of its database, while it runs. The path is empty when there's no database yet.
func (v *Vault) copyDB(ctx context.Context) (string, error) {
	if _, err := os.Stat(filepath.Join(v.dir, "db.sqlite3")); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, v.bin, "backup")
	cmd.Dir = filepath.Dir(v.bin)
	cmd.Env = []string{"DATA_FOLDER=" + v.dir, "HOME=/tmp", "PATH=" + os.Getenv("PATH"), "TZ=" + os.Getenv("TZ"), "WEB_VAULT_ENABLED=false"}
	if os.Geteuid() == 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(v.h.cfg.PUID), Gid: uint32(v.h.cfg.PGID)}}
	}
	out, err := cmd.CombinedOutput()
	m := reVaultCopy.FindSubmatch(out)
	if err != nil || m == nil {
		said := strings.TrimSpace(string(out))
		if i := strings.LastIndexByte(said, '\n'); i >= 0 {
			said = said[i+1:]
		}
		return "", fmt.Errorf("Vaultwarden couldn't copy its database: %s", trimTo(cmp.Or(said, fmt.Sprint(err)), 300))
	}
	file := filepath.Clean(string(m[1]))
	if filepath.Dir(file) != filepath.Clean(v.dir) || filepath.Base(file) == "db.sqlite3" {
		return "", fmt.Errorf("Vaultwarden put its copy somewhere else: %s", file)
	}
	if fi, err := os.Stat(file); err != nil || fi.Size() == 0 {
		return "", errors.New("Vaultwarden's copy of its database is empty")
	}
	return file, nil
}

// vaultKeep says what goes into a backup beside the clean copy of the database: the keys that keep
// the apps signed in, files attached to entries, Sends and the settings.
func vaultKeep(rel string, _ os.FileInfo) bool {
	top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	return top != "icon_cache" && top != "tmp" && !strings.HasPrefix(top, "db.sqlite3") && !(strings.HasPrefix(top, "db_") && strings.Contains(top, ".sqlite3")) &&
		!strings.HasSuffix(top, ".log") && !strings.HasSuffix(top, ".tmp")
}

// live gives a backup the clean copy, as the name it has in the folder.
func (v *Vault) live() (map[string]string, func(), error) {
	file, err := v.copyDB(context.Background())
	if err != nil || file == "" {
		return nil, func() {}, err
	}
	sum := v.sum(file)
	v.mu.Lock()
	v.pending = sum
	v.mu.Unlock()
	return map[string]string{"db.sqlite3": file}, func() { _ = os.Remove(file) }, nil
}

// sum tells one state of the vault from another.
func (v *Vault) sum(db string) string {
	h := sha256.New()
	if f, err := os.Open(db); err == nil {
		_, _ = io.Copy(h, f)
		f.Close()
	}
	_ = filepath.WalkDir(v.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(v.dir, p)
		if !vaultKeep(rel, nil) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if fi, err := d.Info(); err == nil && !d.IsDir() {
			fmt.Fprintf(h, "%s %d %d\n", rel, fi.Size(), fi.ModTime().UnixNano())
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

func (v *Vault) note(fn func(l *vaultLast)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	fn(&v.last)
	b, _ := json.Marshal(v.last)
	if err := writeFileAtomic(v.lastFile(), b, 0o600); err != nil {
		L.Warnf(vaultApp, "%v", err)
	}
}

// saved is told how a backup of the vault alone went.
func (v *Vault) saved(file string, err error) {
	if v == nil {
		return
	}
	v.note(func(l *vaultLast) {
		l.Checked = time.Now()
		if err != nil {
			l.Error = err.Error()
			return
		}
		l.Saved, l.File, l.Sum, l.Error = l.Checked, file, v.pending, ""
	})
}

// tick makes the scheduled backup when one is due, unless nothing has changed since the last one.
func (v *Vault) tick(now time.Time) {
	if v == nil || v.rp == nil || !v.Enabled() {
		return
	}
	c := v.conf()
	if c.Backup.Off || c.Address == "" {
		return
	}
	key, due := backupDue(BackupState{Every: c.Backup.Every, At: "00:00"}, now)
	v.mu.Lock()
	done, last := key == v.lastKey, v.last
	v.mu.Unlock()
	if !due || done || v.h.backups.busy() { // busy: again in half a minute
		return
	}
	mark := func() { v.mu.Lock(); v.lastKey = key; v.mu.Unlock() }
	file, err := v.copyDB(context.Background())
	if err != nil {
		mark()
		L.Errorf(vaultApp, "scheduled backup: %v", err)
		v.h.notices.failed("of Vaultwarden", err)
		v.note(func(l *vaultLast) { l.Checked, l.Error = now, err.Error() })
		return
	}
	if file == "" { // nothing in it yet
		mark()
		return
	}
	sum := v.sum(file)
	_ = os.Remove(file)
	if sum == last.Sum && last.Error == "" && last.File != "" {
		if _, err := os.Stat(filepath.Join(v.h.cfg.BackupDir, last.File)); err == nil {
			mark()
			v.note(func(l *vaultLast) { l.Checked = now })
			return
		}
	}
	if _, err := v.h.backups.startBy(vaultApp, true); err != nil {
		return // a full one began just now: again in half a minute
	}
	mark()
}

// vaultSpare picks the backups that can go: all but the newest keep, and the newest of each of the
// last days days. l is newest first.
func vaultSpare(l []listed, s VaultSchedule, now time.Time) []listed {
	from := time.Date(now.Year(), now.Month(), now.Day()-s.Days+1, 0, 0, 0, 0, now.Location())
	day := ""
	var out []listed
	for i, b := range l {
		d := b.Modified.In(now.Location())
		first := d.Format(time.DateOnly) != day
		day = d.Format(time.DateOnly)
		if i < s.Keep || first && s.Days > 0 && !d.Before(from) {
			continue
		}
		out = append(out, b)
	}
	return out
}

// ---------- the page ----------

func (v *Vault) view(r *http.Request) map[string]any {
	c := v.conf()
	v.mu.Lock()
	last := v.last
	v.mu.Unlock()
	st, bs := v.h.store.Get(), v.h.backups
	kept, size := 0, int64(0)
	if bs != nil {
		for _, b := range bs.list() {
			if strings.HasPrefix(b.Name, "s71-hub-"+vaultApp+"-") {
				kept, size = kept+1, size+b.Size
			}
		}
	}
	state := "off"
	if p := v.app(); p != nil {
		p.mu.Lock()
		state = p.state
		p.mu.Unlock()
	}
	_, local := v.h.gateway.addresses()
	if h := hostOnly(r.Host); local == "" && net.ParseIP(h) != nil && !isHTTPS(r) {
		local = "http://" + r.Host
	}
	out := map[string]any{
		"on": c.On, "address": c.Address, "reached": c.Address != "" && c.Reached == c.Address, "signUps": c.SignUps, "extra": vaultShown(c.Extra),
		"schedule": c.Backup, "last": last, "kept": kept, "keptSize": size, "version": appVersions[vaultApp], "state": state, "local": local,
		"encrypted": v.h.cfg.BackupPassword != "", "dir": backupHostPath(v.h.cfg.BackupDir), "nginx": v.h.nginx != nil && v.h.nginx.Connected(),
		"codeKind": v.h.codeKind(), "offsite": st.Offsite.On, "trustProxy": envBool("HUB_TRUST_PROXY", false),
	}
	return out
}

func (v *Vault) routes(mux *http.ServeMux) {
	on := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return v.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			switch {
			case s.App:
				jsonErr(w, http.StatusForbidden, errAppVault)
			case !v.Enabled():
				jsonErr(w, http.StatusNotFound, errors.New("Vaultwarden is switched off: Settings, Services"))
			default:
				fn(w, r, s)
			}
		})
	}
	mux.HandleFunc("GET /api/vaultwarden", on(func(w http.ResponseWriter, r *http.Request, s *Session) { writeJSON(w, 200, v.view(r)) }))
	mux.HandleFunc("PUT /api/vaultwarden", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Address  *string        `json:"address"`
			SignUps  *bool          `json:"signUps"`
			Extra    *string        `json:"extra"`
			Schedule *VaultSchedule `json:"schedule"`
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		old := v.conf()
		c := v.conf()
		var err error
		if in.Address != nil {
			if c.Address, err = v.vaultAddress(*in.Address, r.Host); err != nil {
				jsonErr(w, 400, err)
				return
			}
		}
		if in.SignUps != nil {
			c.SignUps = *in.SignUps
		}
		if in.Extra != nil {
			if c.Extra, err = vaultLines(*in.Extra, old.Extra); err != nil {
				jsonErr(w, 400, err)
				return
			}
		}
		if in.Schedule != nil {
			if err := in.Schedule.check(); err != nil {
				jsonErr(w, 400, err)
				return
			}
			c.Backup = *in.Schedule
		}
		if err := v.change(func(now *VaultConf) {
			now.Address, now.SignUps, now.Extra, now.Backup = c.Address, c.SignUps, c.Extra, c.Backup
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		if c.Address != old.Address || c.SignUps != old.SignUps || !maps.Equal(c.Extra, old.Extra) {
			L.Infof(vaultApp, "settings changed by %s", who(s))
			v.restart()
		}
		writeJSON(w, 200, v.view(r))
	}))
	mux.HandleFunc("POST /api/vaultwarden/check", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if v.conf().Address == "" {
			jsonErr(w, 400, errors.New("enter the vault's address first"))
			return
		}
		writeJSON(w, 200, v.reach(r.Context()))
	}))
	mux.HandleFunc("POST /api/vaultwarden/admin", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if err := v.h.checkCode(r, codeIn(r)); err != nil {
			L.Warnf(vaultApp, "admin page refused: %v (%s)", err, clientIP(r))
			jsonErr(w, http.StatusForbidden, err)
			return
		}
		a := v.conf().Address
		if a == "" {
			jsonErr(w, 400, errors.New("enter the vault's address first"))
			return
		}
		L.Infof(vaultApp, "admin page opened by %s", who(s))
		writeJSON(w, 200, map[string]string{"url": a + vaultOwn + "admin?t=" + v.ticket()})
	}))
	mux.HandleFunc("GET /api/vaultwarden/old", on(func(w http.ResponseWriter, r *http.Request, s *Session) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		items, note := v.old(ctx)
		if items == nil {
			items = []*importItem{}
		}
		writeJSON(w, 200, map[string]any{"items": items, "note": note, "job": imp.view()})
	}))
	mux.HandleFunc("POST /api/vaultwarden/old", on(v.moveIn))
}

// ---------- moving in from its own container ----------

// old finds the server's own Vaultwarden containers.
func (v *Vault) old(ctx context.Context) ([]*importItem, string) {
	h := v.h
	tpls := readTemplates()
	if tpls == nil {
		return nil, "RaidPilot can't see Unraid's templates. Map \"Unraid templates\" to /boot/config/plugins/dockerMan/templates-user in its container settings."
	}
	ms := mounts(hostMountsFn())
	impHost := importHost(ms)
	_, err := os.Stat(importRoot())
	haveImp := err == nil
	running, cerr := h.oldContainers(ctx)
	var items []*importItem
	for _, t := range tpls {
		repo := strings.ToLower(t.Repository)
		if !strings.Contains(repo, "vaultwarden") && !strings.Contains(repo, "bitwardenrs/server") || strings.Contains(repo, "backup") {
			continue
		}
		it := &importItem{ID: vaultApp, Name: "Vaultwarden", Container: t.Name, tpl: t}
		c, known := running[strings.ToLower(t.Name)]
		it.State = c.State
		h.planApp(it, ms, impHost, haveImp)
		if cerr == nil && !known && it.Blocked == "" {
			it.Warnings = append(it.Warnings, "The container is gone, but its data is still there.")
		}
		if d, ok := h.store.Get().Import.Done[vaultApp]; ok && strings.EqualFold(d.Container, t.Name) {
			at := d.At
			it.Done = &at
		}
		items = append(items, it)
	}
	note := ""
	if cerr != nil && len(items) > 0 {
		note = "RaidPilot can't list the server's containers (" + cerr.Error() + "), so it can't stop the old one for you: stop it in Unraid's Docker tab first."
	}
	return items, note
}

// planVault says what moving a container in would do, from its settings.
func planVault(it *importItem) {
	set := vaultCarried(it.tpl.vars(), it.src)
	if db := set["DATABASE_URL"]; db != "" && !strings.HasSuffix(db, "data/db.sqlite3") {
		it.Blocked = "It keeps its data in another database (DATABASE_URL), not in its own folder. RaidPilot only runs Vaultwarden with its own."
		return
	}
	for _, k := range []string{"DATA_FOLDER", "ATTACHMENTS_FOLDER", "SENDS_FOLDER", "RSA_KEY_FILENAME"} {
		if p := set[k]; p != "" && !strings.HasPrefix(strings.TrimPrefix(p, "/"), "data") {
			it.Blocked = "It keeps files in a folder of their own (" + k + " = " + p + ")."
			return
		}
	}
	if it.src != "" {
		if _, err := os.Stat(filepath.Join(it.src, "db.sqlite3")); err != nil {
			it.Blocked = "There's no db.sqlite3 in " + it.Data + "."
			return
		}
	}
	it.Keeps = []string{"Every account, entry, file and Send", "The apps stay signed in, once the same address leads here"}
	for _, k := range slices.Sorted(maps.Keys(set)) {
		if k == "DOMAIN" || k == "SIGNUPS_ALLOWED" || vaultSetting(k) == nil {
			it.Settings = append(it.Settings, k)
		}
	}
}

// vaultCarried is a container's settings, with what was changed on its admin page on top, as Vaultwarden does.
func vaultCarried(vars map[string]string, dir string) map[string]string {
	out := map[string]string{}
	for k, val := range vars {
		if val != "" {
			out[k] = val
		}
	}
	if dir == "" {
		return out
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	var m map[string]any
	if err != nil || json.Unmarshal(b, &m) != nil {
		return out
	}
	for _, k := range []string{"domain", "signups_allowed", "database_url", "data_folder", "attachments_folder", "sends_folder", "rsa_key_filename"} {
		if x, ok := m[k]; ok && x != nil {
			out[strings.ToUpper(k)] = fmt.Sprint(x)
		}
	}
	return out
}

// adopt takes over a container's settings, once its folder has been copied.
func (v *Vault) adopt(vars map[string]string) error {
	set := vaultCarried(vars, v.dir)
	v.mu.Lock()
	c := v.c // the schedule stays; the folder is another one now
	v.mu.Unlock()
	c.On, c.Address, c.Reached, c.Extra = true, "", "", map[string]string{}
	c.SignUps = !strings.EqualFold(set["SIGNUPS_ALLOWED"], "false") // on unless it says so
	if set["DOMAIN"] != "" {
		a, err := v.vaultAddress(set["DOMAIN"], "")
		if err != nil {
			imp.say("Enter the vault's address yourself (%s): %v", set["DOMAIN"], err)
		}
		c.Address = a
	}
	for k, val := range set {
		if vaultSetting(k) == nil {
			c.Extra[k] = val
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.write(c); err != nil {
		return err
	}
	v.c = c
	return nil
}

func (v *Vault) moveIn(w http.ResponseWriter, r *http.Request, s *Session) {
	var in struct{ Container string }
	if err := readJSON(r, &in); err != nil {
		jsonErr(w, 400, err)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	items, _ := v.old(ctx)
	i := slices.IndexFunc(items, func(it *importItem) bool { return it.Container == in.Container })
	if i < 0 {
		jsonErr(w, 404, errors.New("that container isn't there any more"))
		return
	}
	if items[i].Blocked != "" {
		jsonErr(w, 409, errors.New(items[i].Blocked))
		return
	}
	imp.mu.Lock()
	if imp.Running {
		imp.mu.Unlock()
		jsonErr(w, 409, errors.New("an import is already running"))
		return
	}
	imp.Running = true
	imp.mu.Unlock()
	L.Infof("import", "started by %s: Vaultwarden from %s", who(s), in.Container)
	go func() {
		v.h.runItems(ctx, items[i:i+1])
		v.Apply()
	}()
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---------- the nightly check ----------

func (n *NightCheck) vault(ctx context.Context, s *checkSheet) {
	v := n.h.vault
	if v == nil || !v.Enabled() {
		s.skip("Switched off.")
		return
	}
	c := v.conf()
	if c.Address == "" {
		s.warn("It's switched on, but has no address yet.", "")
		return
	}
	if r := v.reach(ctx); !r.OK {
		s.of("address", "Vaultwarden's address").put("bad", r.Text, r.More)
	} else if !r.Live {
		s.of("live", "Vaultwarden's address").put("warn", r.Text, r.More)
	}
	res, err := v.http.Get(v.base + "/alive") // it also asks the database
	if err != nil {
		s.of("alive", "Vaultwarden").put("bad", "Vaultwarden doesn't answer.", err.Error())
	} else {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1000))
		res.Body.Close()
		if res.StatusCode != 200 {
			s.of("alive", "Vaultwarden").put("bad", "Vaultwarden can't read its database.", string(bytes.TrimSpace(b)))
		}
	}
	v.mu.Lock()
	last := v.last
	v.mu.Unlock()
	b := s.of("backup", "Vaultwarden's own backup")
	switch {
	case c.Backup.Off:
		b.put("warn", "Vaultwarden's own backups are off.", "")
	case last.Error != "":
		b.put("bad", "The last backup of Vaultwarden failed.", last.Error)
	case last.Checked.IsZero():
		b.put("warn", "Vaultwarden hasn't been backed up on its own schedule yet.", "")
	case time.Since(last.Checked) > c.Backup.every()+2*time.Hour:
		b.put("bad", "Vaultwarden was last backed up "+ageText(time.Since(last.Checked))+" ago.", "")
	default:
		if last.File != "" {
			if err := openBackup(filepath.Join(n.h.cfg.BackupDir, last.File)); err != nil {
				b.put("bad", "The newest backup of Vaultwarden can't be opened.", last.File+": "+err.Error())
			}
		}
	}
	s.fine("It answers at its address, and its last backup check was " + ageText(time.Since(last.Checked)) + " ago.")
}
