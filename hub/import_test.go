package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type impUnraid struct {
	mu   sync.Mutex
	muts []string
}

func (u *impUnraid) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Query     string
		Variables map[string]any
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	switch {
	case strings.Contains(in.Query, "stop(id"):
		u.mu.Lock()
		u.muts = append(u.muts, "stop "+in.Variables["id"].(string))
		u.mu.Unlock()
		_, _ = w.Write([]byte(`{"data":{"docker":{"stop":{"state":"EXITED"}}}}`))
	case strings.Contains(in.Query, "updateAutostartConfiguration"):
		var es []string
		for _, x := range in.Variables["e"].([]any) {
			e := x.(map[string]any)
			es = append(es, e["id"].(string)+"="+strconv.FormatBool(e["autoStart"].(bool)))
		}
		u.mu.Lock()
		u.muts = append(u.muts, "autostart "+strings.Join(es, ","))
		u.mu.Unlock()
		_, _ = w.Write([]byte(`{"data":{"docker":{"updateAutostartConfiguration":true}}}`))
	case strings.Contains(in.Query, "containers"):
		_, _ = w.Write([]byte(`{"data":{"docker":{"containers":[
			{"id":"c:shelf","names":["/Shelf"],"state":"RUNNING","autoStart":true},
			{"id":"c:sync","names":["/syncking"],"state":"EXITED","autoStart":false},
			{"id":"c:fc","names":["/flowchat"],"state":"RUNNING","autoStart":false}]}}}`))
	default:
		_, _ = w.Write([]byte(`{"errors":[{"message":"unexpected"}]}`))
	}
}

func writeT(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func tplXML(name, repo string, cfgs ...string) string {
	return `<?xml version="1.0"?><Container version="2"><Name>` + name + `</Name><Repository>` + repo + `</Repository><Network>bridge</Network>` + strings.Join(cfgs, "") + `</Container>`
}

func pathC(target, host string) string {
	return `<Config Name="x" Target="` + target + `" Default="" Mode="rw" Type="Path" Display="always">` + host + `</Config>`
}
func varC(target, v string) string {
	return `<Config Name="x" Target="` + target + `" Default="" Type="Variable" Display="always">` + v + `</Config>`
}
func portC(target, v string) string {
	return `<Config Name="x" Target="` + target + `" Default="" Type="Port" Display="always">` + v + `</Config>`
}

func importEnv(t *testing.T) (*Hub, *impUnraid, string) {
	t.Helper()
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.apps.Extra = h.importedEnv
	root := t.TempDir()
	tpl, imp := filepath.Join(root, "templates"), filepath.Join(root, "import")
	t.Setenv("UNRAID_TEMPLATES_DIR", tpl)
	t.Setenv("HUB_IMPORT_DIR", imp)
	old := hostMountsFn
	hostMountsFn = func() map[string]string {
		return map[string]string{imp: "/mnt/user/appdata", "/data/shelf": "/mnt/user", "/data/sync": "/mnt/user/sync", "/data/dav": "/mnt/user/webdav", "/config": "/mnt/user/appdata/s71-hub"}
	}
	t.Cleanup(func() { hostMountsFn = old })
	u := &impUnraid{}
	us := httptest.NewServer(u)
	t.Cleanup(us.Close)
	h.guard.url, h.guard.key = us.URL, "k"

	writeT(t, filepath.Join(tpl, "my-Shelf.xml"), tplXML("Shelf", "ghcr.io/elremeithi/shelf:latest",
		pathC("/data", "/mnt/user/"), pathC("/cache", "/mnt/cache/appdata/shelf"), varC("SHELF_USER", "admin"), varC("SHELF_PASSWORD", "old-shelf-pass"), varC("SHELF_SHOW_HIDDEN", "1")))
	writeT(t, filepath.Join(imp, "shelf", ".secret"), "0123456789abcdef0123456789abcdef")
	writeT(t, filepath.Join(imp, "shelf", "thumbs", "a.jpg"), "jpeg")

	writeT(t, filepath.Join(tpl, "my-syncking.xml"), tplXML("syncking", "ghcr.io/elremeithi/syncking:latest",
		pathC("/config", "/mnt/user/appdata/syncking"), pathC("/data", "/mnt/user")))
	writeT(t, filepath.Join(imp, "syncking", "config.json"), `{"deviceName":"tower","folders":[{"id":"a","name":"Photos","path":"/data/Photos"},{"id":"b","name":"Elsewhere","path":"/somewhere/else"}]}`)
	writeT(t, filepath.Join(imp, "syncking", "cert.pem"), "device identity")
	writeT(t, filepath.Join(tpl, "my-syncking-server.xml"), tplXML("syncking-server", "ghcr.io/elremeithi/syncking:latest", portC("38380", "38380")))

	writeT(t, filepath.Join(tpl, "my-fastdav.xml"), tplXML("fastdav", "ghcr.io/elremeithi/fastdav",
		pathC("/data", "/mnt/user"), pathC("/config", "/mnt/user/appdata/fastdav"), varC("DAV_USER", "admin"), varC("DAV_PASSWORD", "old-dav-pass"), portC("8443", "8443")))
	writeT(t, filepath.Join(imp, "fastdav", "fastdav.json"), `{"users":[{"username":"bob","root":"webdav/bob","app_passwords":[{"id":"p1"}]},{"username":"eve","root":"media"}]}`)

	writeT(t, filepath.Join(tpl, "my-flowchat.xml"), tplXML("flowchat", "ghcr.io/elremeithi/flowchat:latest",
		pathC("/data", "/mnt/user/appdata/flowchat"), varC("APP_PASSWORD", "old-flowchat-password"), varC("TOTP_SECRET", "JBSWY3DPEHPK3PXP"), varC("ALLOWED_HOSTS", "flowchat.example.com")))
	writeT(t, filepath.Join(imp, "flowchat", "key.json"), `{"k":1}`)

	writeT(t, filepath.Join(tpl, "my-sonarr.xml"), tplXML("sonarr", "lscr.io/linuxserver/sonarr", pathC("/config", "/mnt/user/appdata/sonarr"), portC("8989", "8990")))
	writeT(t, filepath.Join(imp, "sonarr", "config.xml"), `<Config><Port>8989</Port><UrlBase></UrlBase><ApiKey>abc123</ApiKey></Config>`)

	writeT(t, filepath.Join(tpl, "my-S71-Hub.xml"), tplXML("S71-Hub", "ghcr.io/elremeithi/s71-hub"))
	return h, u, imp
}

func TestImportPlan(t *testing.T) {
	h, _, _ := importEnv(t)
	items, note := h.importPlan(t.Context())
	if note != "" {
		t.Fatal(note)
	}
	got := map[string]*importItem{}
	for _, it := range items {
		got[it.ID] = it
	}
	for _, id := range []string{"shelf", "syncking", "fastdav", "flowchat", "arrdeck"} {
		if got[id] == nil {
			t.Fatalf("%s not found: %+v", id, items)
		}
	}
	if len(items) != 5 {
		t.Fatalf("the tracker, the hub itself and missing apps must not be listed: %d items", len(items))
	}
	if s := got["shelf"]; s.State != "running" || s.Files != 2 || s.Blocked != "" || len(s.Warnings) != 0 {
		t.Fatalf("shelf: %+v", s)
	}
	if w := strings.Join(got["syncking"].Warnings, " "); !strings.Contains(w, "Elsewhere") {
		t.Fatalf("a folder outside the mapped ones must be named: %q", w)
	}
	if w := strings.Join(got["fastdav"].Warnings, " "); !strings.Contains(w, "Setting it to /mnt/user keeps every path the same") {
		t.Fatalf("fastdav: %q", w)
	}
	b, _ := json.Marshal(items)
	for _, secret := range []string{"old-shelf-pass", "old-dav-pass", "old-flowchat-password", "abc123", "JBSWY3DPEHPK3PXP"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("the plan must never show a setting's value: %s", secret)
		}
	}
}

func TestImportRun(t *testing.T) {
	h, u, _ := importEnv(t)
	imp.Running = true
	h.runImport([]string{"shelf", "syncking", "fastdav", "flowchat", "arrdeck"})
	if imp.Err != "" || imp.Running {
		t.Fatalf("job: %+v", imp.view())
	}
	// the running old containers stopped, and the one starting with the server no longer does
	if strings.Join(u.muts, ";") != "stop c:shelf;autostart c:shelf=false,c:sync=false,c:fc=false;stop c:fc" {
		t.Fatalf("Unraid calls: %v", u.muts)
	}
	cd := h.cfg.ConfigDir
	if b, _ := os.ReadFile(filepath.Join(cd, "shelf", ".secret")); string(b) != "0123456789abcdef0123456789abcdef" {
		t.Fatal("Shelf's sign-in key must move, so its apps stay signed in")
	}
	cfg, _ := readSyncConfig(filepath.Join(cd, "syncking", "config.json"))
	fl := syncFolders(cfg)
	if fl[0].path != "/data/shelf/Photos" || fl[1].path != "/somewhere/else" {
		t.Fatalf("synced folders: %+v", fl)
	}
	var dav struct{ Users []map[string]any }
	b, _ := os.ReadFile(filepath.Join(cd, "fastdav", "fastdav.json"))
	_ = json.Unmarshal(b, &dav)
	if dav.Users[0]["root"] != "bob" || dav.Users[1]["root"] != "media" || dav.Users[0]["app_passwords"] == nil {
		t.Fatalf("FastDAV users: %s", b)
	}
	st := h.store.Get()
	if se := h.importedEnv("shelf"); se["SHELF_USER"] != "admin" || se["SHELF_PASSWORD"] != "old-shelf-pass" || se["SHELF_SHOW_HIDDEN"] != "1" {
		t.Fatalf("Shelf must run with its old user and password, or its tokens stop working: %v", se)
	}
	if st.Import.LoginFor["shelf"] != [2]string{"admin", "old-shelf-pass"} {
		t.Fatalf("shelf login: %v", st.Import.LoginFor)
	}
	fe := h.importedEnv("flowchat")
	if fe["APP_PASSWORD"] != "old-flowchat-password" || fe["TOTP_SECRET"] != "JBSWY3DPEHPK3PXP" || fe["ALLOWED_HOSTS"] != "" {
		t.Fatalf("flowchat settings: %v", fe)
	}
	if de := h.importedEnv("fastdav"); de["DAV_PASSWORD"] != "old-dav-pass" {
		t.Fatalf("fastdav settings: %v", de)
	}
	if s := h.arrdeck.srv[0].Sonarr; s == nil || s.Key != "abc123" || !strings.HasSuffix(s.URL, ":8990") {
		t.Fatalf("sonarr: %+v", s)
	}
	for _, id := range []string{"shelf", "syncking", "fastdav", "flowchat", "arrdeck"} {
		if _, ok := st.Import.Done[id]; !ok {
			t.Fatalf("%s not recorded", id)
		}
	}
	// the container settings win over what came with the app
	t.Setenv("DAV_PASSWORD", "set-in-the-template")
	if _, ok := h.importedEnv("fastdav")["DAV_PASSWORD"]; ok {
		t.Fatal("a setting in the container settings must win")
	}
	env := mergeEnv([]string{"A=1", "DAV_USER=hub"}, map[string]string{"DAV_USER": "admin", "B": "2"})
	if strings.Join(env, " ") != "A=1 B=2 DAV_USER=admin" {
		t.Fatalf("mergeEnv: %v", env)
	}
}

func TestImportFlowchatPasswordMoves(t *testing.T) {
	h, _, _ := importEnv(t)
	t.Setenv("APP_PASSWORD", "the-hubs-own-flowchat-password")
	imp.Running = true
	h.runImport([]string{"flowchat"})
	fe := h.store.Get().Import.Env["flowchat"]
	if fe["OLD_APP_PASSWORD"] != "old-flowchat-password" || fe["APP_PASSWORD"] != "" {
		t.Fatalf("the old password must unlock the data once, then FlowChat moves it to the hub's: %v", fe)
	}
}

func TestAppAtOldAddress(t *testing.T) {
	h, _, _ := importEnv(t)
	var mu sync.Mutex
	var seen []*http.Request
	var bodies []string
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, r.Clone(r.Context()))
		bodies = append(bodies, string(b))
		mu.Unlock()
		_, _ = w.Write([]byte("shelf"))
	}))
	defer app.Close()
	u, _ := url.Parse(app.URL)
	port, _ := strconv.Atoi(u.Port())
	h.apps.Get("shelf").def.Port = port
	_ = h.store.Update(func(s *State) error {
		s.Import.Hosts = map[string]string{"shelf.example.com": "shelf"}
		s.Import.LoginFor = map[string][2]string{"shelf": {"admin", "old-shelf-pass"}}
		return nil
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("hub")) })
	srv := h.appHosts(mux)

	do := func(method, host, path, body string, hdr ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	if w := do("GET", "hub.example.com", "/", ""); w.Body.String() != "hub" {
		t.Fatal("the hub's own address stays the hub")
	}
	w := do("GET", "Shelf.Example.com:443", "/api/list?p=x", "", "Authorization", "Bearer old-token", "X-S71-Hub", "forged")
	if w.Body.String() != "shelf" || len(seen) != 1 {
		t.Fatalf("the old address goes to the app: %d %q", w.Code, w.Body.String())
	}
	r := seen[0]
	if r.URL.Path != "/api/list" || r.Header.Get("Authorization") != "Bearer old-token" || r.Header.Get("X-S71-Hub") != "" || r.Header.Get("X-S71-Prefix") != "" {
		t.Fatalf("request at the app: %s %v", r.URL, r.Header)
	}
	// a new sign-in from the phone app with the old container's user and password
	w = do("POST", "shelf.example.com", "/api/login", `{"user":"admin","password":"old-shelf-pass"}`, "Content-Type", "application/json")
	if len(seen) != 2 || !strings.Contains(bodies[1], `"user":"s71hub"`) { // not moved in: the internal sign-in
		t.Fatalf("old sign-in: %d %q %v", w.Code, w.Body.String(), bodies)
	}
	w = do("POST", "shelf.example.com", "/api/login", `{"user":"admin","password":"wrong"}`, "Content-Type", "application/json")
	if w.Code != 401 || len(seen) != 2 {
		t.Fatalf("wrong password: %d", w.Code)
	}
}

func TestImportHostsChecked(t *testing.T) {
	h, _, _ := importEnv(t)
	put := func(body string) int {
		r := httptest.NewRequest("PUT", "http://hub.example.com/api/import/hosts", strings.NewReader(body))
		w := httptest.NewRecorder()
		var in map[string][]string
		_ = json.Unmarshal([]byte(body), &in)
		// call the handler without the sign-in wrapper
		mux := http.NewServeMux()
		h.importRoutes(mux)
		r.Header.Set("X-S71", "1")
		rec := httptest.NewRecorder()
		h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
		for _, c := range rec.Result().Cookies() {
			r.AddCookie(c)
		}
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if c := put(`{"shelf":["https://shelf.example.com/"]}`); c != 200 || h.store.Get().Import.Hosts["shelf.example.com"] != "shelf" {
		t.Fatalf("a URL is fine: %d %v", c, h.store.Get().Import.Hosts)
	}
	for _, bad := range []string{`{"shelf":["hub.example.com"]}`, `{"raidpilot":["rp.example.com"]}`, `{"shelf":["not a host"]}`, `{"shelf":["192.168.1.5"]}`, `{"shelf":["a.example.com"],"flowchat":["a.example.com"]}`} {
		if c := put(bad); c != 400 {
			t.Errorf("%s: %d", bad, c)
		}
	}
}

func TestNormHost(t *testing.T) {
	for in, want := range map[string]string{"/mnt/cache/appdata/x": "/mnt/user/appdata/x", "/mnt/user0/a": "/mnt/user/a", "/mnt/disk1/a": "/mnt/disk1/a", "/mnt/user/": "/mnt/user", "/mnt/disks/ud/a": "/mnt/disks/ud/a"} {
		if got := normHost(in); got != want {
			t.Errorf("normHost(%s) = %s", in, got)
		}
	}
}
