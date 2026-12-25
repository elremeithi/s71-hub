package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What Vaultwarden itself does with all this is tested with the real one: vaultwarden/test.

// A stand-in for the program: it copies its database as the real one does, and otherwise just runs.
const vaultScript = `#!/bin/sh
if [ "$1" = backup ]; then
  if [ -e "$DATA_FOLDER/broken" ]; then echo "[ERROR] the disk is full"; exit 1; fi
  f="$DATA_FOLDER/db_20261225_174502.sqlite3"
  cp "$DATA_FOLDER/db.sqlite3" "$f" && echo "+---+" && echo "Backup to '$f' was successful"
  exit
fi
env > "$DATA_FOLDER/tmp-env"
exec sleep 600
`

type vaultEnv struct {
	pplCase
	h     *Hub
	owner *http.Cookie
	last  *http.Request // what reached Vaultwarden
}

func newVaultEnv(t *testing.T) *vaultEnv {
	t.Helper()
	h, mux, owner := pplEnv(t)
	h.cfg.BackupDir = t.TempDir()
	h.apps.Extra = h.appEnv
	e := &vaultEnv{pplCase: pplCase{t, mux}, h: h, owner: owner}
	program := t.TempDir()
	bin := filepath.Join(program, "vaultwarden")
	if err := os.WriteFile(bin, []byte(vaultScript), 0o755); err != nil {
		t.Fatal(err)
	}
	h.vault.bin = bin
	def := h.apps.Get(vaultApp).def
	def.Cmd, def.Dir = []string{bin}, program
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.last = r.Clone(r.Context())
		switch {
		case r.Method == "POST" && r.URL.Path == "/admin":
			if r.FormValue("token") != h.vault.token {
				http.Error(w, "no", 401)
				return
			}
			w.Header().Set("Set-Cookie", "VW_ADMIN=1; HttpOnly; SameSite=Strict; Path=/admin")
			http.Redirect(w, r, "/admin", http.StatusSeeOther)
		case r.URL.Path == "/alive":
			_, _ = io.WriteString(w, `"now"`)
		default:
			w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'self' chrome-extension://abc; object-src 'self'")
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
			fmt.Fprintf(w, "vaultwarden %s", r.URL.Path)
		}
	}))
	t.Cleanup(s.Close)
	h.vault.base = s.URL
	t.Cleanup(func() { h.apps.SetOn(vaultApp, false) })
	return e
}

// on gives the vault its address and something to keep.
func (e *vaultEnv) on() {
	e.t.Helper()
	if code, out := e.do(e.owner, "PUT", "/api/services/vaultwarden", map[string]any{"on": true}); code != 200 || !strings.Contains(fmt.Sprint(out["note"]), "address") {
		e.t.Fatalf("switching on: %d %v", code, out)
	}
	if code, out := e.do(e.owner, "PUT", "/api/vaultwarden", map[string]any{"address": "https://vault.example.com"}); code != 200 || out["address"] != "https://vault.example.com" {
		e.t.Fatalf("the address: %d %v", code, out)
	}
	e.put("db.sqlite3", "one")
	e.put("rsa_key.pem", "the key")
}

func (e *vaultEnv) put(name, text string) {
	e.t.Helper()
	p := filepath.Join(e.h.vault.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// ask is a request at the vault's address.
func (e *vaultEnv) ask(method, path string, head map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Host, r.RemoteAddr = "vault.example.com", "192.168.1.44:1234"
	for k, v := range head {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.last = nil
	e.mux.ServeHTTP(w, r)
	return w
}

func (e *vaultEnv) wait() {
	e.t.Helper()
	for range 400 {
		if !e.h.backups.busy() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("the job doesn't end")
}

func (e *vaultEnv) zips() []string {
	l, _ := filepath.Glob(filepath.Join(e.h.cfg.BackupDir, "s71-hub-vaultwarden-*.zip"))
	return l
}

func zipFiles(t *testing.T, file string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestVaultStartsOff(t *testing.T) {
	e := newVaultEnv(t)
	if e.h.appOn(vaultApp) || e.h.vault.Enabled() {
		t.Error("it's on from the start")
	}
	if code, _ := e.do(e.owner, "GET", "/api/vaultwarden", nil); code != 404 {
		t.Error("its page answers while it's off:", code)
	}
	_, me := e.do(e.owner, "GET", "/api/me", nil)
	if m := fmt.Sprint(me["menu"]); strings.Contains(m, vaultApp) {
		t.Error("it's in the menu while it's off")
	}
	e.on()
	_, me = e.do(e.owner, "GET", "/api/me", nil)
	if m := fmt.Sprint(me["menu"]); !strings.Contains(m, "Vaultwarden") {
		t.Error("it's not in the menu:", m)
	}
	if v := me[vaultApp].(map[string]any); v["enabled"] != true || v["ready"] != false {
		t.Errorf("before its address was seen to lead here: %v", v)
	}
	if code, _ := e.do(e.owner, "PUT", "/api/services/vaultwarden", map[string]any{"on": false}); code != 200 {
		t.Fatal(code)
	}
	if w := e.ask("GET", "/", nil); w.Code != 503 || e.last != nil {
		t.Error("it answers while it's off:", w.Code)
	}
	t.Setenv("ENABLE_VAULTWARDEN", "false")
	if code, _ := e.do(e.owner, "PUT", "/api/services/vaultwarden", map[string]any{"on": true}); code == 200 {
		t.Error("the container settings should win")
	}
}

func TestVaultAddress(t *testing.T) {
	e := newVaultEnv(t)
	t.Setenv("HUB_PUBLIC_URL", "https://hub.example.com")
	if err := e.h.store.Update(func(s *State) error {
		s.Links.Host, s.Public.Host, s.Drop.Address = "go.example.com", "status.example.com", "https://share.example.com"
		s.Import.Hosts = map[string]string{"files.example.com": "shelf"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"vault.example.com": "https://vault.example.com", " https://Vault.Example.com/ ": "https://vault.example.com", "https://vault.example.com:443": "https://vault.example.com",
		"https://vault.example.com:8443": "https://vault.example.com:8443", "http://localhost:8080": "http://localhost:8080", "": "",
	} {
		if got, err := e.h.vault.vaultAddress(in, "192.168.1.10:8080"); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"http://vault.example.com", "https://192.168.1.10", "https://example.com/vault", "https://a:b@vault.example.com", "ftp://vault.example.com", "https://vault", "https://vault.example.com?x=1",
		"https://home.example.com", "https://hub.example.com", "https://go.example.com", "https://status.example.com", "https://share.example.com:9000", "https://files.example.com"} {
		if got, err := e.h.vault.vaultAddress(in, "home.example.com"); err == nil {
			t.Errorf("%q was taken: %q", in, got)
		}
	}
	// and nothing else may take the vault's
	e.on()
	if code, _ := e.do(e.owner, "PUT", "/api/import/hosts", map[string]any{"shelf": []string{"vault.example.com"}}); code != 400 {
		t.Error("an app took the vault's address:", code)
	}
	if code, _ := e.do(e.owner, "PUT", "/api/links/settings", map[string]any{"host": "vault.example.com"}); code != 400 {
		t.Error("the short links took the vault's address:", code)
	}
}

func TestVaultAtItsAddress(t *testing.T) {
	e := newVaultEnv(t)
	e.on()
	e.do(e.owner, "GET", "/api/me", nil)            // RaidPilot is open at http://example.com
	w := e.ask("GET", "/api/me", map[string]string{ // a path the hub has too
		"Cookie":          e.owner.Name + "=" + e.owner.Value + "; theme=dark; " + vaultCookie + "=x",
		"X-Real-IP":       "10.9.9.9",
		"X-Forwarded-For": "10.9.9.9", "X-Forwarded-Host": "evil.example.com", "X-S71": "1", "Forwarded": "for=10.9.9.9",
	})
	if w.Code != 200 || w.Body.String() != "vaultwarden /api/me" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := e.last.Header.Get("X-Real-IP"); got != "192.168.1.44" {
		t.Errorf("Vaultwarden counts the wrong visitor's attempts: %q", got)
	}
	for _, k := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-S71", "Forwarded"} {
		if v := e.last.Header.Get(k); v != "" {
			t.Errorf("%s: %q went through", k, v)
		}
	}
	if c := e.last.Header.Get("Cookie"); c != "theme=dark" {
		t.Errorf("cookies: %q", c)
	}
	if e.last.Host != "vault.example.com" {
		t.Errorf("host: %q", e.last.Host)
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'self' http://example.com chrome-extension://abc;") || !strings.Contains(csp, "object-src 'self'") || w.Header().Get("X-Frame-Options") != "" {
		t.Errorf("only the page RaidPilot was opened at may show it: %q %q", csp, w.Header().Get("X-Frame-Options"))
	}
	if w := e.ask("GET", vaultOwn+"else", nil); w.Code != 404 || e.last != nil {
		t.Error("a path of the hub's:", w.Code)
	}
	var hi struct{ ID string }
	if w := e.ask("GET", vaultOwn+"hello", nil); json.Unmarshal(w.Body.Bytes(), &hi) != nil || hi.ID != e.h.vault.id {
		t.Error("it doesn't know itself:", w.Body)
	}
	if w := e.ask("GET", "/healthz", nil); w.Code != 200 || e.last != nil {
		t.Error("the container's health check:", w.Code)
	}
}

// A page that isn't RaidPilot's can't get itself into the list of those that may show the vault.
func TestVaultFrames(t *testing.T) {
	e := newVaultEnv(t)
	e.on()
	for _, host := range []string{"home.example.com", "evil.example.com; script-src *", "a'b", "x/y"} {
		r := httptest.NewRequest("GET", "/api/me", nil)
		r.Host = host
		r.AddCookie(e.owner)
		e.mux.ServeHTTP(httptest.NewRecorder(), r)
	}
	r := httptest.NewRequest("GET", "/api/me", nil) // nobody's
	r.Host = "stranger.example.com"
	e.mux.ServeHTTP(httptest.NewRecorder(), r)
	csp := e.ask("GET", "/", nil).Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "http://home.example.com") || strings.Contains(csp, "evil") || strings.Contains(csp, "stranger") || strings.Contains(csp, "x/y") || strings.Contains(csp, "a'b") {
		t.Error(csp)
	}
}

func TestVaultAdminPage(t *testing.T) {
	e := newVaultEnv(t)
	e.on()
	for _, p := range []string{"/admin", "/admin/users", "/admin/"} {
		if w := e.ask("GET", p, map[string]string{"Cookie": "VW_ADMIN=1"}); w.Code != 403 || e.last != nil {
			t.Errorf("%s is open: %d", p, w.Code)
		}
	}
	if code, _ := e.do(e.owner, "POST", "/api/vaultwarden/admin", map[string]any{"confirm": "nope"}); code != 403 {
		t.Error("opened without the owner's password:", code)
	}
	time.Sleep(1100 * time.Millisecond)
	code, out := e.do(e.owner, "POST", "/api/vaultwarden/admin", map[string]any{"confirm": "testpass123"})
	link, _ := out["url"].(string)
	path, ok := strings.CutPrefix(link, "https://vault.example.com")
	if code != 200 || !ok {
		t.Fatalf("%d %v", code, out)
	}
	w := e.ask("GET", path, nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), e.h.vault.token) {
		t.Fatalf("the link: %d %s", w.Code, w.Body)
	}
	var jar []string
	for _, c := range w.Result().Cookies() {
		if c.Name == vaultCookie && (!c.Secure || !c.HttpOnly || c.Path != "/admin" || c.SameSite != http.SameSiteStrictMode) {
			t.Errorf("a loose cookie: %v", c)
		}
		jar = append(jar, c.Name+"="+c.Value)
	}
	if w := e.ask("GET", "/admin/users", map[string]string{"Cookie": strings.Join(jar, "; ")}); w.Code != 200 || e.last.Header.Get("Cookie") != "VW_ADMIN=1" {
		t.Errorf("after the link: %d", w.Code)
	} else if strings.Contains(w.Header().Get("Content-Security-Policy"), "http://") {
		t.Error("the admin page can be shown inside another page")
	}
	if w := e.ask("GET", path, nil); w.Code != 403 {
		t.Error("the link works twice:", w.Code)
	}
	old := e.h.vault.ticket()
	e.h.vault.mu.Lock()
	e.h.vault.tickets[old] = time.Now().Add(-time.Second)
	e.h.vault.adminTo = time.Now().Add(-time.Second)
	e.h.vault.mu.Unlock()
	if w := e.ask("GET", vaultOwn+"admin?t="+old, nil); w.Code != 403 {
		t.Error("an old link works:", w.Code)
	}
	if w := e.ask("GET", "/admin", map[string]string{"Cookie": strings.Join(jar, "; ")}); w.Code != 403 {
		t.Error("still open after its hour:", w.Code)
	}
}

// Nobody but the owner, in a browser, gets to the vault's settings.
func TestVaultIsTheOwners(t *testing.T) {
	e := newVaultEnv(t)
	e.on()
	tok, _ := e.h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Phone", "android")
	for _, c := range [][2]string{{"GET", "/api/vaultwarden"}, {"PUT", "/api/vaultwarden"}, {"POST", "/api/vaultwarden/check"}, {"POST", "/api/vaultwarden/admin"}, {"GET", "/api/vaultwarden/old"}, {"POST", "/api/vaultwarden/old"}, {"PUT", "/api/services/vaultwarden"}} {
		r := httptest.NewRequest(c[0], c[1], strings.NewReader(`{"on":false}`))
		r.Header.Set("X-S71", "1")
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		e.mux.ServeHTTP(w, r)
		if w.Code != 403 && w.Code != 401 {
			t.Errorf("%s %s with an app's key: %d", c[0], c[1], w.Code)
		}
		if code, _ := e.do(nil, c[0], c[1], map[string]any{}); code != 401 {
			t.Errorf("%s %s without a sign-in: %d", c[0], c[1], code)
		}
	}
	if !e.h.vault.Enabled() {
		t.Error("switched off by an app")
	}
}

func TestVaultSettings(t *testing.T) {
	e := newVaultEnv(t)
	e.on()
	v := e.h.vault
	code, out := e.do(e.owner, "PUT", "/api/vaultwarden", map[string]any{"extra": "# mail\nSMTP_HOST=mail.example.com\nexport SMTP_PASSWORD=\"a secret=1\"\nPUSH_ENABLED=true\n\n"})
	if code != 200 || out["extra"] != "PUSH_ENABLED=true\nSMTP_HOST=mail.example.com\nSMTP_PASSWORD=********\n" {
		t.Fatalf("%d %v", code, out)
	}
	if code, _ = e.do(e.owner, "PUT", "/api/vaultwarden", map[string]any{"extra": "SMTP_HOST=other.example.com\nSMTP_PASSWORD=********\n", "signUps": true}); code != 200 {
		t.Fatal(code)
	}
	env := v.env()
	for k, want := range map[string]string{"SMTP_HOST": "other.example.com", "SMTP_PASSWORD": "a secret=1", "PUSH_ENABLED": "", "SIGNUPS_ALLOWED": "true", "DOMAIN": "https://vault.example.com",
		"ROCKET_ADDRESS": "127.0.0.1", "ROCKET_PORT": strconv.Itoa(vaultPort), "DATA_FOLDER": v.dir, "ADMIN_TOKEN": v.token, "IP_HEADER": "X-Real-IP"} {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
	for _, line := range []string{"DATABASE_URL=mysql://x", "ROCKET_PORT=80", "ADMIN_TOKEN=x", "DOMAIN=https://x.example.com", "SENDMAIL_COMMAND=/bin/sh", "LD_PRELOAD=/x.so", "PATH=/x", "TEMPLATES_FOLDER=/x", "smtp_host=x", "SMTP_HOST", "S71_HUB_SECRET=x"} {
		if code, _ := e.do(e.owner, "PUT", "/api/vaultwarden", map[string]any{"extra": line}); code != 400 {
			t.Errorf("%s was taken: %d", line, code)
		}
	}
	if fi, err := os.Stat(v.confFile()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Error("others can read its settings:", err)
	}
	// what its admin page saved can't change where it is, or open it up
	e.put("config.json", `{"domain":"https://evil.example.com","signups_allowed":true,"admin_token":"x","rocket_port":1,"_enable_sendmail":true,"smtp_host":"kept.example.com"}`)
	v.env()
	if b, _ := os.ReadFile(filepath.Join(v.dir, "config.json")); strings.Join(strings.Fields(string(b)), "") != `{"smtp_host":"kept.example.com"}` {
		t.Errorf("config.json: %s", b)
	}
	for _, s := range []map[string]any{{"every": "5m", "keep": 1}, {"every": "1h", "keep": 0}, {"every": "1h", "keep": 1, "days": 900}, {"every": "weekly", "keep": 1}} {
		if code, _ := e.do(e.owner, "PUT", "/api/vaultwarden", map[string]any{"schedule": s}); code != 400 {
			t.Errorf("schedule %v: %d", s, code)
		}
	}
}

func TestVaultLogLines(t *testing.T) {
	for in, want := range map[string]string{
		"[2026-12-25 17:45:03.513][vaultwarden::auth][INFO] User x logged in":               "info User x logged in",
		"[2026-12-25 17:45:03.513][vaultwarden::api::identity][ERROR] Username or password": "error Username or password",
		"[2026-12-25 17:45:03.513][request][INFO] GET /api/sync":                            "info ",
		"/--------------------------------------------------------------------\\":           "info ",
		"|                        Starting Vaultwarden                        |":            "info ",
		"[NOTICE] You are using a plain text `ADMIN_TOKEN` which is insecure.":              "info ",
		"Please generate a secure Argon2 PHC string by using `vaultwarden hash`":            "info ",
		"            NoRecords {": "debug ",
		"":                        "info ",
	} {
		if l, s := vaultLogLine(in); l+" "+s != want {
			t.Errorf("%q: %q %q", in, l, s)
		}
	}
}

func TestVaultBackup(t *testing.T) {
	e := newVaultEnv(t)
	e.on()
	e.put("db.sqlite3-wal", "half")
	e.put("db.sqlite3-shm", "half")
	e.put("db_20200101_000000.sqlite3", "somebody's own copy")
	e.put("attachments/a/b", "a file")
	e.put("icon_cache/x.png", "icon")
	e.put("tmp/upload", "half")
	started := e.h.apps.Get(vaultApp).since
	if code, out := e.do(e.owner, "POST", "/api/backups", map[string]any{"part": vaultApp}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	e.wait()
	l := e.zips()
	if len(l) != 1 {
		t.Fatalf("%v, %+v", l, e.h.backups.lastJob())
	}
	got := zipFiles(t, l[0])
	for name, want := range map[string]string{"vaultwarden/db.sqlite3": "one", "vaultwarden/rsa_key.pem": "the key", "vaultwarden/attachments/a/b": "a file"} {
		if got[name] != want {
			t.Errorf("%s: %q", name, got[name])
		}
	}
	if !strings.Contains(got["vaultwarden/raidpilot.json"], "https://vault.example.com") {
		t.Error("its settings aren't in it")
	}
	for name := range got {
		if strings.Contains(name, "sqlite3-") || strings.Contains(name, "db_") || strings.Contains(name, "icon_cache") || strings.Contains(name, "/tmp/") {
			t.Error("the backup has", name)
		}
	}
	if _, err := os.Stat(filepath.Join(e.h.vault.dir, "db_20261225_174502.sqlite3")); err == nil {
		t.Error("the copy is left behind")
	}
	if _, err := os.Stat(filepath.Join(e.h.vault.dir, "db_20200101_000000.sqlite3")); err != nil {
		t.Error("a copy that isn't ours is gone")
	}
	if e.h.apps.Get(vaultApp).since != started {
		t.Error("it was stopped for its backup")
	}

	// it's in the full ones too
	e.h.vault.last = vaultLast{}
	if _, err := e.h.backups.start("full"); err != nil {
		t.Fatal(err)
	}
	e.wait()
	full, _ := filepath.Glob(filepath.Join(e.h.cfg.BackupDir, "s71-hub-full-*.zip"))
	if len(full) != 1 || zipFiles(t, full[0])["vaultwarden/db.sqlite3"] != "one" {
		t.Fatalf("the full backup: %v %+v", full, e.h.backups.lastJob())
	}

	// one that can't be made says so, and doesn't leave half a file
	e.put("broken", "")
	if _, err := e.h.backups.start(vaultApp); err != nil {
		t.Fatal(err)
	}
	e.wait()
	if len(e.zips()) != 1 || !strings.Contains(e.h.vault.last.Error, "the disk is full") {
		t.Errorf("%v %+v", e.zips(), e.h.vault.last)
	}
}

func TestVaultRestoreOnACleanInstall(t *testing.T) {
	a := newVaultEnv(t)
	a.on()
	a.put("db.sqlite3-wal", "")
	a.do(a.owner, "PUT", "/api/vaultwarden", map[string]any{"extra": "SMTP_PASSWORD=hush", "schedule": map[string]any{"every": "3h", "keep": 9, "days": 2}})
	if _, err := a.h.backups.start(vaultApp); err != nil {
		t.Fatal(err)
	}
	a.wait()
	b, err := os.ReadFile(a.zips()[0])
	if err != nil {
		t.Fatal(err)
	}

	c := newVaultEnv(t)
	name := filepath.Base(a.zips()[0])
	if err := os.WriteFile(filepath.Join(c.h.cfg.BackupDir, name), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := c.do(c.owner, "POST", "/api/restore", map[string]any{"name": name}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	c.wait()
	if j := c.h.backups.lastJob(); j.Error != "" {
		t.Fatal(j.Error)
	}
	got := c.h.vault.conf()
	if !got.On || got.Address != "https://vault.example.com" || got.Extra["SMTP_PASSWORD"] != "hush" || got.Backup != (VaultSchedule{Every: "3h", Keep: 9, Days: 2}) {
		t.Errorf("its settings: %+v", got)
	}
	for f, want := range map[string]string{"db.sqlite3": "one", "rsa_key.pem": "the key"} {
		if b, _ := os.ReadFile(filepath.Join(c.h.vault.dir, f)); string(b) != want {
			t.Errorf("%s: %q", f, b)
		}
	}
	if !c.h.appOn(vaultApp) {
		t.Error("it isn't running again")
	}
	if w := c.ask("GET", "/api/sync", nil); w.Code != 200 {
		t.Error("at its address:", w.Code)
	}

	// restoring over a vault in use takes its half-written journal away with it
	a.put("db.sqlite3", "two")
	a.put("db.sqlite3-wal", "of two")
	if code, _ := a.do(a.owner, "POST", "/api/restore", map[string]any{"name": name}); code != 200 {
		t.Fatal(code)
	}
	a.wait()
	if b, _ := os.ReadFile(filepath.Join(a.h.vault.dir, "db.sqlite3")); string(b) != "one" {
		t.Errorf("not restored: %q", b)
	}
	if _, err := os.Stat(filepath.Join(a.h.vault.dir, "db.sqlite3-wal")); err == nil {
		t.Error("the old journal would be played into the restored database")
	}
}

func TestVaultSchedule(t *testing.T) {
	e := newVaultEnv(t)
	v := e.h.vault
	at := func(hour, min int) time.Time { return time.Date(2026, 12, 25, hour, min, 10, 0, time.Local) }
	tick := func(when time.Time) int { e.t.Helper(); v.tick(when); e.wait(); return len(e.zips()) }
	if tick(at(9, 0)) != 0 {
		t.Error("a backup while it's off")
	}
	e.on()
	if n := tick(at(9, 45)); n != 0 {
		t.Error("half an hour late, it waits for the next one:", n)
	}
	if n := tick(at(10, 0)); n != 1 {
		t.Fatalf("on the hour: %d %+v", n, v.last)
	}
	first := v.last
	if first.File != filepath.Base(e.zips()[0]) || first.Error != "" {
		t.Errorf("%+v", first)
	}
	if n := tick(at(10, 1)); n != 1 {
		t.Error("twice in an hour:", n)
	}
	if n := tick(at(11, 0)); n != 1 || !v.last.Checked.Equal(at(11, 0)) {
		t.Errorf("nothing had changed: %d %+v", n, v.last)
	}
	time.Sleep(1100 * time.Millisecond) // backups are named by the second
	e.put("attachments/a/b", "new")
	if n := tick(at(12, 0)); n != 2 {
		t.Errorf("a new file: %d %+v", n, v.last)
	}
	e.put("db.sqlite3", "broken into")
	e.put("broken", "")
	if n := tick(at(13, 0)); n != 2 || !strings.Contains(v.last.Error, "disk is full") {
		t.Errorf("a failure: %d %+v", n, v.last)
	}
	os.Remove(filepath.Join(v.dir, "broken"))
	// while another job runs it waits, and makes it a moment later
	time.Sleep(1100 * time.Millisecond)
	e.h.backups.mu.Lock()
	job := e.h.backups.job
	e.h.backups.job = &Job{}
	e.h.backups.mu.Unlock()
	v.tick(at(14, 0))
	e.h.backups.mu.Lock()
	e.h.backups.job = job
	e.h.backups.mu.Unlock()
	if n := tick(at(14, 1)); n != 3 || v.last.Error != "" {
		t.Errorf("after the other job: %d %+v", n, v.last)
	}
	// how it went is kept over a restart
	if again := newVault(e.h); again.last.File != v.last.File || again.conf().Address != "https://vault.example.com" || !e.h.appOn(vaultApp) {
		t.Errorf("after a restart: %+v", again.last)
	}
	if err := v.change(func(c *VaultConf) { c.Backup.Off = true }); err != nil {
		t.Fatal(err)
	}
	e.put("db.sqlite3", "later")
	if n := tick(at(15, 0)); n != 3 {
		t.Error("a backup while its schedule is off:", n)
	}
}

// The full backup waits for the vault's, instead of being left out until the next day.
func TestFullBackupWaits(t *testing.T) {
	e := newVaultEnv(t)
	b := e.h.backups
	if err := e.h.store.Update(func(s *State) error {
		s.Backup.Nightly, s.Backup.Every, s.Backup.At, s.Backup.Keep = true, "daily", "03:00", 5
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 3, 0, 10, 0, time.Local)
	b.job = &Job{}
	b.tick(now)
	b.job = nil
	b.tick(now.Add(30 * time.Second))
	e.wait()
	if l, _ := filepath.Glob(filepath.Join(e.h.cfg.BackupDir, "s71-hub-full-*.zip")); len(l) != 1 {
		t.Errorf("full backups: %v", l)
	}
}

func TestVaultSpare(t *testing.T) {
	now := time.Date(2026, 12, 25, 17, 30, 0, 0, time.Local)
	var l []listed
	for i := range 24 * 40 { // forty days, one an hour
		l = append(l, listed{Name: strconv.Itoa(i), Modified: now.Add(-time.Duration(i) * time.Hour)})
	}
	gone := vaultSpare(l, VaultSchedule{Every: "1h", Keep: 48, Days: 30}, now)
	days := map[string]int{}
	for i, b := range l {
		if slices.ContainsFunc(gone, func(g listed) bool { return g.Name == b.Name }) {
			if i < 48 {
				t.Fatal("one of the newest is gone:", b.Name)
			}
			continue
		}
		days[b.Modified.Format(time.DateOnly)]++
	}
	if len(days) != 30 || days["2026-12-25"] != 18 || days["2026-12-20"] != 1 || days["2026-11-26"] != 1 || days["2026-11-25"] != 0 {
		t.Errorf("%d days: %v", len(days), days)
	}
	if n := len(vaultSpare(l, VaultSchedule{Every: "1h", Keep: 10}, now)); n != len(l)-10 {
		t.Error("only the newest ten:", len(l)-n)
	}
	if len(vaultSpare(nil, VaultSchedule{Keep: 1}, now)) != 0 {
		t.Error("nothing to take away")
	}
}

// Backups of the vault don't push out those of anything else, nor the other way round.
func TestVaultPrune(t *testing.T) {
	e := newVaultEnv(t)
	e.on()
	if err := e.h.vault.change(func(c *VaultConf) { c.Backup.Keep, c.Backup.Days = 2, 0 }); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		for _, k := range []string{vaultApp, "full"} {
			p := filepath.Join(e.h.cfg.BackupDir, fmt.Sprintf("s71-hub-%s-2026120%d-000000.zip", k, i+1))
			writeT(t, p, "zip")
			at := time.Date(2026, 12, i+1, 0, 0, 0, 0, time.Local)
			_ = os.Chtimes(p, at, at)
		}
	}
	e.h.backups.prune(vaultApp)
	full, _ := filepath.Glob(filepath.Join(e.h.cfg.BackupDir, "s71-hub-full-*.zip"))
	if l := e.zips(); len(l) != 2 || !strings.Contains(l[1], "20261205") || len(full) != 5 {
		t.Errorf("%v, %d full", l, len(full))
	}
}

// Before another version of Vaultwarden starts on the vault, it's kept as it was.
func TestVaultBeforeAnUpdate(t *testing.T) {
	e := newVaultEnv(t)
	e.on()
	v := e.h.vault
	last := func() vaultLast { v.mu.Lock(); defer v.mu.Unlock(); return v.last }
	for range 400 { // it started, and nothing was there before
		if last().Version != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if l := last(); l.Version != appVersions[vaultApp] || l.Before != "" || len(e.zips()) != 0 {
		t.Fatalf("after the first start: %+v, %v", l, e.zips())
	}
	v.beforeNew(appVersions[vaultApp])
	if len(e.zips()) != 0 {
		t.Fatal("the same version makes no backup")
	}
	v.beforeNew("9.1.0")
	l := last()
	if l.Version != "9.1.0" || len(e.zips()) != 1 || l.Before != filepath.Base(e.zips()[0]) || zipFiles(t, e.zips()[0])["vaultwarden/db.sqlite3"] != "one" {
		t.Fatalf("after an update: %+v, %v", l, e.zips())
	}
	// It stays while the others go.
	old := time.Now().AddDate(-1, 0, 0)
	_ = os.Chtimes(e.zips()[0], old, old)
	if err := v.change(func(c *VaultConf) { c.Backup.Keep, c.Backup.Days = 1, 0 }); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"20261201", "20261202"} {
		writeT(t, filepath.Join(e.h.cfg.BackupDir, "s71-hub-vaultwarden-"+d+"-000000.zip"), "zip")
	}
	e.h.backups.prune(vaultApp)
	if z := e.zips(); len(z) != 2 || !slices.ContainsFunc(z, func(s string) bool { return filepath.Base(s) == l.Before }) {
		t.Fatalf("kept: %v", z)
	}
	// A backup that can't be made doesn't keep the vault shut, and isn't tried again at every start.
	e.put("broken", "")
	v.beforeNew("9.2.0")
	if l := last(); l.Version != "9.2.0" || l.Before != "" || !strings.Contains(l.Error, "the disk is full") {
		t.Fatalf("with a full disk: %+v", l)
	}
}

func TestVaultMovesIn(t *testing.T) {
	h, u, dir := importEnv(t)
	h.backups = newBackups(h)
	tpl := os.Getenv("UNRAID_TEMPLATES_DIR")
	writeT(t, filepath.Join(tpl, "my-vaultwarden.xml"), tplXML("Shelf", "vaultwarden/server:latest", // the name of a container that runs, for the list of them above
		pathC("/data", "/mnt/user/appdata/vaultwarden"), varC("DOMAIN", "https://old.example.com"), varC("SIGNUPS_ALLOWED", "false"), varC("ADMIN_TOKEN", "old-admin"), varC("SMTP_HOST", "mail.example.com"), varC("SMTP_PASSWORD", "hush"), varC("ROCKET_PORT", "80"), varC("TZ", "Asia/Dubai")))
	writeT(t, filepath.Join(tpl, "my-vaultwarden2.xml"), tplXML("second", "vaultwarden/server",
		pathC("/data", "/mnt/user/appdata/second"), varC("DATABASE_URL", "postgresql://x")))
	writeT(t, filepath.Join(tpl, "my-vaultwarden-backup.xml"), tplXML("third", "someone/vaultwarden-backup", pathC("/data", "/mnt/user/appdata/third")))
	old := filepath.Join(dir, "vaultwarden")
	writeT(t, filepath.Join(old, "db.sqlite3"), "accounts")
	writeT(t, filepath.Join(old, "db.sqlite3-wal"), "the last ones")
	writeT(t, filepath.Join(old, "rsa_key.pem"), "old key")
	writeT(t, filepath.Join(old, "attachments", "a", "b"), "file")
	writeT(t, filepath.Join(old, "icon_cache", "i.png"), "icon")
	writeT(t, filepath.Join(old, "config.json"), `{"domain":"https://vault.example.com","invitations_allowed":false}`)
	writeT(t, filepath.Join(dir, "second", "x"), "x")

	v := h.vault
	if err := v.change(func(c *VaultConf) { c.On, c.Backup.Keep = true, 7 }); err != nil {
		t.Fatal(err)
	}
	items, note := v.old(t.Context())
	if len(items) != 2 || note != "" {
		t.Fatalf("%d found, %q", len(items), note)
	}
	it := items[slices.IndexFunc(items, func(i *importItem) bool { return i.Container == "Shelf" })]
	if it.Blocked != "" || it.State != "running" || strings.Join(it.Settings, " ") != "DOMAIN SIGNUPS_ALLOWED SMTP_HOST SMTP_PASSWORD" {
		t.Errorf("%+v", it)
	}
	b, _ := json.Marshal(items)
	if strings.Contains(string(b), "hush") || strings.Contains(string(b), "old-admin") {
		t.Error("the list shows a secret")
	}
	if two := items[slices.IndexFunc(items, func(i *importItem) bool { return i.Container == "second" })]; !strings.Contains(two.Blocked, "another database") {
		t.Errorf("%+v", two)
	}

	imp.Running = true
	h.runItems(t.Context(), []*importItem{it})
	if imp.Err != "" || !strings.HasPrefix(strings.Join(u.muts, ";"), "stop c:shelf;autostart c:shelf=false") {
		t.Fatalf("%+v, %v", imp.view(), u.muts)
	}
	for f, want := range map[string]string{"db.sqlite3": "accounts", "db.sqlite3-wal": "the last ones", "rsa_key.pem": "old key", "attachments/a/b": "file"} {
		if b, _ := os.ReadFile(filepath.Join(v.dir, f)); string(b) != want {
			t.Errorf("%s: %q", f, b)
		}
	}
	if _, err := os.Stat(filepath.Join(v.dir, "icon_cache")); err == nil {
		t.Error("the icons came along, which it can get again")
	}
	c := v.conf()
	if !c.On || c.Address != "https://vault.example.com" || c.SignUps || c.Backup.Keep != 7 || c.Extra["SMTP_PASSWORD"] != "hush" || c.Extra["ADMIN_TOKEN"] != "" || c.Extra["ROCKET_PORT"] != "" || c.Extra["TZ"] != "" {
		t.Errorf("%+v", c)
	}
	if b, _ := os.ReadFile(filepath.Join(old, "db.sqlite3")); string(b) != "accounts" {
		t.Error("the old container's data changed")
	}
}

func TestVaultNightCheck(t *testing.T) {
	e := newCheckEnv(t)
	v := e.h.vault
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, `"now"`) }))
	t.Cleanup(s.Close)
	v.base = s.URL
	e.want(e.round(), "vault", "skip", "off")
	port := e.h.cfg.Listen[strings.LastIndex(e.h.cfg.Listen, ":"):]
	if err := v.change(func(c *VaultConf) { c.On, c.Address = true, "http://localhost"+port }); err != nil {
		t.Fatal(err)
	}
	got := e.round()
	e.want(got, "vault:backup", "warn", "hasn't been backed up")
	if i, ok := got["vault:address"]; ok {
		t.Errorf("its address leads here: %+v", i)
	}
	v.note(func(l *vaultLast) { l.Checked = time.Now().Add(-5 * time.Hour) })
	e.want(e.round(), "vault:backup", "bad", "ago")
	v.note(func(l *vaultLast) { l.Checked, l.Error = time.Now(), "the disk is full" })
	e.want(e.round(), "vault:backup", "bad", "the disk is full")
	v.note(func(l *vaultLast) { l.Error, l.File = "", "s71-hub-full-20260101-000000.zip" })
	e.want(e.round(), "vault", "ok", "answers")
	s.Close()
	e.want(e.round(), "vault:alive", "bad", "doesn't answer")
}
