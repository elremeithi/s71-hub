package main

// Moving from the separate containers: the hub finds the old Shelf, FastDAV, FlowChat,
// RaidPilot, Syncking and DialDeck containers (and Sonarr, Radarr and Prowlarr for ArrDeck)
// through their Unraid templates, stops them, copies their data in and carries their settings
// over, so phones, PCs and synced devices carry on as they were: same keys, same app passwords,
// same device identity, same sign-in tokens. Each app's old address (shelf.example.com) can then
// point at the hub, which serves the app there exactly as the old container did.

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// importRoot is where the server's appdata share is mounted, read only ("Old app data" in the
// template).
func importRoot() string { return env("HUB_IMPORT_DIR", "/import") }

type ImportRec struct {
	At        time.Time `json:"at"`
	Container string    `json:"container"`
	From      string    `json:"from"`
}

// ImportState is kept in the hub's state: when each app was moved in, the settings that came
// with it (used when the container settings don't set them), and the old addresses.
type ImportState struct {
	Done     map[string]ImportRec         `json:"done,omitempty"`
	Env      map[string]map[string]string `json:"env,omitempty"`   // app → setting → value
	Hosts    map[string]string            `json:"hosts,omitempty"` // old address → app
	LoginFor map[string][2]string         `json:"loginFor,omitempty"`
}

// ---------- Unraid templates ----------

type uConfig struct {
	Name   string `xml:"Name,attr"`
	Target string `xml:"Target,attr"`
	Type   string `xml:"Type,attr"`
	Mode   string `xml:"Mode,attr"`
	Value  string `xml:",chardata"`
}

type uTemplate struct {
	file       string
	Name       string    `xml:"Name"`
	Repository string    `xml:"Repository"`
	Network    string    `xml:"Network"`
	MyIP       string    `xml:"MyIP"`
	Configs    []uConfig `xml:"Config"`
}

func (t *uTemplate) path(target string) string {
	for _, c := range t.Configs {
		if strings.EqualFold(c.Type, "Path") && strings.TrimRight(c.Target, "/") == strings.TrimRight(target, "/") {
			return strings.TrimSpace(c.Value)
		}
	}
	return ""
}

func (t *uTemplate) vars() map[string]string {
	out := map[string]string{}
	for _, c := range t.Configs {
		if strings.EqualFold(c.Type, "Variable") && c.Target != "" {
			out[c.Target] = strings.TrimSpace(c.Value)
		}
	}
	return out
}

func (t *uTemplate) port(containerPort string) string {
	for _, c := range t.Configs {
		if strings.EqualFold(c.Type, "Port") && c.Target == containerPort {
			return strings.TrimSpace(c.Value)
		}
	}
	return ""
}

// image is the repository's last part without a tag: "ghcr.io/x/shelf:latest" → "shelf".
func (t *uTemplate) image() string {
	r := strings.ToLower(strings.TrimSpace(t.Repository))
	if i := strings.LastIndex(r, "/"); i >= 0 {
		r = r[i+1:]
	}
	r, _, _ = strings.Cut(r, ":")
	r, _, _ = strings.Cut(r, "@")
	return r
}

func readTemplates() []*uTemplate {
	dir := env("UNRAID_TEMPLATES_DIR", "/unraid-templates")
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []*uTemplate
	for _, de := range des {
		n := strings.ToLower(de.Name())
		if de.IsDir() || !strings.HasPrefix(n, "my-") || !strings.HasSuffix(n, ".xml") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, de.Name()))
		if err != nil || len(b) > 1<<20 {
			continue
		}
		t := &uTemplate{file: de.Name()}
		if xml.Unmarshal(b, t) == nil && t.Name != "" {
			out = append(out, t)
		}
	}
	return out
}

// ---------- server paths ----------

// normHost makes server paths comparable: a pool or user0 path is the same file as its
// /mnt/user path.
func normHost(p string) string {
	p = path.Clean("/" + strings.TrimSpace(p))
	parts := strings.SplitN(strings.TrimPrefix(p, "/"), "/", 3)
	if len(parts) >= 2 && parts[0] == "mnt" {
		switch parts[1] {
		case "user", "disks", "remotes", "addons", "rootshare":
		default: // user0, cache and other pools
			rest := ""
			if len(parts) == 3 {
				rest = "/" + parts[2]
			}
			if parts[1] == "user0" || !strings.HasPrefix(parts[1], "disk") {
				return "/mnt/user" + rest
			}
		}
	}
	return p
}

// under reports p's place inside dir ("" for dir itself) and whether it is inside.
func under(dir, p string) (string, bool) {
	dir, p = normHost(dir), normHost(p)
	if p == dir {
		return "", true
	}
	if strings.HasPrefix(p, strings.TrimRight(dir, "/")+"/") {
		return strings.TrimPrefix(p, strings.TrimRight(dir, "/")+"/"), true
	}
	return "", false
}

// mounts is where the hub's own folders are on the server, by container path.
type mounts map[string]string

// inside returns the hub's path for a server path, through the deepest of its mounts that
// holds it.
func (m mounts) inside(host string, only ...string) (string, bool) {
	best, bestLen := "", -1
	for target, h := range m {
		if len(only) > 0 && !slicesContains(only, target) {
			continue
		}
		if rel, ok := under(h, host); ok && len(normHost(h)) > bestLen {
			best, bestLen = filepath.Join(target, filepath.FromSlash(rel)), len(normHost(h))
		}
	}
	return best, bestLen >= 0
}

func slicesContains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ---------- the plan ----------

type importItem struct {
	ID        string     `json:"id"`   // the hub app
	Name      string     `json:"name"` // shown
	Container string     `json:"container"`
	State     string     `json:"state,omitempty"` // the old container: running, exited, …
	Data      string     `json:"data,omitempty"`  // its data folder on the server
	Size      int64      `json:"size"`
	Files     int        `json:"files"`
	Settings  []string   `json:"settings,omitempty"` // names, never values
	Keeps     []string   `json:"keeps,omitempty"`    // what carries on without signing in again
	Warnings  []string   `json:"warnings,omitempty"`
	Blocked   string     `json:"blocked,omitempty"` // why it can't be imported now
	Done      *time.Time `json:"done,omitempty"`
	Host      bool       `json:"host"` // can be served at its old address
	tpl       *uTemplate
	src       string // its data folder inside the hub (under /import)
	extra     []*uTemplate
}

type oldContainer struct {
	ID, State string
	AutoStart bool
}

func (h *Hub) oldContainers(ctx context.Context) (map[string]oldContainer, error) {
	if h.guard == nil || h.guard.url == "" || h.guard.key == "" {
		return nil, errors.New("UNRAID_URL and UNRAID_API_KEY are not set")
	}
	var res struct {
		Docker struct {
			Containers []struct {
				ID        string   `json:"id"`
				Names     []string `json:"names"`
				State     string   `json:"state"`
				AutoStart bool     `json:"autoStart"`
			} `json:"containers"`
		} `json:"docker"`
	}
	err := h.unraidGQL(ctx, `query { docker { containers { id names state autoStart } } }`, nil, &res)
	if err != nil && len(res.Docker.Containers) == 0 {
		// older Unraid API versions don't know autoStart
		err = h.unraidGQL(ctx, `query { docker { containers { id names state } } }`, nil, &res)
	}
	out := map[string]oldContainer{}
	for _, c := range res.Docker.Containers {
		for _, n := range c.Names {
			out[strings.ToLower(strings.TrimPrefix(n, "/"))] = oldContainer{c.ID, strings.ToLower(c.State), c.AutoStart}
		}
	}
	if len(out) == 0 && err != nil {
		return nil, err
	}
	return out, nil
}

var importApps = []struct{ id, name, image string }{
	{"shelf", "Shelf", "shelf"},
	{"fastdav", "FastDAV", "fastdav"},
	{"flowchat", "FlowChat", "flowchat"},
	{"raidpilot", "RaidPilot", "raidpilot"},
	{"syncking", "Syncking", "syncking"},
	{"dialdeck", "DialDeck", "dialdeck-worker"},
}

// importPlan looks at the server's containers and says what moving each one in would do.
func (h *Hub) importPlan(ctx context.Context) ([]*importItem, string) {
	tpls := readTemplates()
	if tpls == nil {
		return nil, "The hub can't see Unraid's templates. Map \"Unraid templates\" to /boot/config/plugins/dockerMan/templates-user in the hub's container settings."
	}
	ms := mounts(hostMountsFn())
	impHost := importHost(ms)
	_, err := os.Stat(importRoot())
	haveImp := err == nil
	running, cerr := h.oldContainers(ctx)
	var st State = h.store.Get()
	var items []*importItem
	for _, a := range importApps {
		for _, t := range tpls {
			if t.image() != a.image || strings.Contains(strings.ToLower(t.Name), "s71") {
				continue
			}
			if a.id == "syncking" && t.path("/config") == "" { // the tracker and relay server, not a device
				continue
			}
			it := &importItem{ID: a.id, Name: a.name, Container: t.Name, tpl: t}
			if c, ok := running[strings.ToLower(t.Name)]; ok {
				it.State = c.State
			}
			h.planApp(it, ms, impHost, haveImp)
			if r, ok := st.Import.Done[a.id]; ok && strings.EqualFold(r.Container, t.Name) {
				at := r.At
				it.Done = &at
			}
			items = append(items, it)
		}
	}
	// ArrDeck: the API keys of Sonarr, Radarr and Prowlarr
	arr := &importItem{ID: "arrdeck", Name: "ArrDeck"}
	for _, t := range tpls {
		img := t.image()
		for _, svc := range []string{"sonarr", "radarr", "prowlarr"} {
			if strings.Contains(img, svc) {
				arr.extra = append(arr.extra, t)
			}
		}
	}
	if len(arr.extra) > 0 {
		var names []string
		for _, t := range arr.extra {
			names = append(names, t.Name)
		}
		arr.Container = strings.Join(names, ", ")
		h.planArr(arr, impHost, haveImp)
		if _, ok := st.Import.Done["arrdeck"]; ok {
			at := st.Import.Done["arrdeck"].At
			arr.Done = &at
		}
		items = append(items, arr)
	}
	note := ""
	if cerr != nil {
		note = "The hub can't list the server's containers (" + cerr.Error() + "), so it can't stop the old ones for you: stop them in Unraid's Docker tab before importing."
	}
	return items, note
}

func (h *Hub) planApp(it *importItem, ms mounts, impHost string, haveImp bool) {
	t := it.tpl
	dataTarget := map[string]string{"shelf": "/cache", "fastdav": "/config", "flowchat": "/data", "raidpilot": "/config", "syncking": "/config", vaultApp: "/data"}[it.ID]
	if dataTarget != "" {
		it.Data = t.path(dataTarget)
		switch {
		case it.Data == "":
			it.Blocked = "Its template has no data folder (" + dataTarget + ")."
		case !haveImp:
			it.Blocked = "Map \"Old app data\" (/import) to /mnt/user/appdata in the hub's container settings, so the hub can read it."
		default:
			rel, ok := under(impHost, it.Data)
			if !ok {
				it.Blocked = fmt.Sprintf("Its data is in %s, outside the hub's \"Old app data\" folder (%s).", it.Data, impHost)
			} else {
				it.src = filepath.Join(importRoot(), filepath.FromSlash(rel))
				if fi, err := os.Stat(it.src); err != nil || !fi.IsDir() {
					it.Blocked = "The hub can't read " + it.Data + "."
				} else {
					it.Size, it.Files = filesIn(it.src)
				}
			}
		}
	}
	v := t.vars()
	carry := func(names ...string) {
		for _, n := range names {
			if v[n] != "" {
				it.Settings = append(it.Settings, n)
			}
		}
	}
	sameFolder := func(oldTarget, hubTarget, label string) {
		old, hub := t.path(oldTarget), ms[hubTarget]
		if old == "" || hub == "" {
			return
		}
		if normHost(old) != normHost(hub) {
			if _, ok := under(hub, old); !ok {
				if _, ok2 := under(old, hub); !ok2 {
					it.Warnings = append(it.Warnings, fmt.Sprintf("The old container used %s; the hub's \"%s\" is %s. Set it to %s to see the same files.", old, label, hub, old))
					return
				}
			}
			it.Warnings = append(it.Warnings, fmt.Sprintf("The old container used %s; the hub's \"%s\" is %s. Setting it to %s keeps every path the same.", old, label, hub, old))
		}
	}
	switch it.ID {
	case "shelf":
		carry("SHELF_READONLY", "SHELF_SHOW_HIDDEN")
		if v["SHELF_PASSWORD"] != "" {
			it.Settings = append(it.Settings, "sign-in for the phone and PC apps")
		}
		it.Keeps = []string{"Phones and PCs stay signed in (the same sign-in key moves over)", "Thumbnails"}
		it.Host = true
		sameFolder("/data", "/data/shelf", "Shelf: files")
	case "fastdav":
		carry("DAV_USER", "DAV_PASSWORD", "TLS_HOSTS", "READ_ONLY", "MAX_LOGIN_FAILURES", "ACCESS_LOG", "CORS_ORIGINS", "TRUST_PROXY", "TLS", "HTTP2")
		it.Keeps = []string{"Every user and device app password", "The HTTPS certificate devices already trust"}
		it.Host = true
		sameFolder("/data", "/data/dav", "FastDAV: files")
		if v["URL_PREFIX"] != "" {
			it.Warnings = append(it.Warnings, "It used the URL prefix "+v["URL_PREFIX"]+"; the hub serves FastDAV without one, so devices need the address without it.")
		}
		if p := t.port("8443"); p != "" && p != env("FASTDAV_PUBLIC_PORT", "8443") {
			it.Warnings = append(it.Warnings, fmt.Sprintf("It used port %s; the hub's WebDAV port is %s. Set the hub's to %s and devices connect as before.", p, env("FASTDAV_PUBLIC_PORT", "8443"), p))
		}
	case "flowchat":
		carry("APP_PASSWORD", "OLD_APP_PASSWORD", "ENCRYPTION_KEY", "TOTP_SECRET", "CODES_PIN", "RETENTION_DAYS", "WEBHOOK_URL", "WEBHOOK_SECRET", "WEBHOOK_INCLUDE_TEXT", "MAX_UPLOAD_MB", "SESSION_DAYS")
		it.Keeps = []string{"Messages, notes, files and codes", "Devices stay signed in"}
		it.Host = true
		if v["APP_PASSWORD"] == "" {
			it.Warnings = append(it.Warnings, "Its template has no password: if it generated one, the hub uses the one saved in its data folder.")
		}
	case vaultApp:
		if it.Blocked == "" {
			planVault(it)
		}
	case "raidpilot":
		it.Keeps = []string{"Its servers and settings"}
	case "syncking":
		it.Keeps = []string{"Its device identity: your devices reconnect by themselves, no pairing again", "Every folder and what has synced"}
		h.planSyncFolders(it, ms)
	case "dialdeck":
		carry("DAV_URL", "DAV_USER", "DAV_PASSWORD", "DAV_FOLDER", "PASSPHRASE", "BROWSERLESS_URL", "BROWSERLESS_TOKEN")
		it.Keeps = []string{"The browser extension carries on unchanged: the same Nextcloud folder and passphrase"}
		if v["DAV_URL"] == "" {
			it.Blocked = "Its template has no Nextcloud address."
		}
	}
}

// planSyncFolders checks that every synced folder is somewhere the hub can reach.
func (h *Hub) planSyncFolders(it *importItem, ms mounts) {
	if it.src == "" {
		return
	}
	cfg, err := readSyncConfig(filepath.Join(it.src, "config.json"))
	if err != nil {
		it.Warnings = append(it.Warnings, "Its settings file can't be read: "+err.Error())
		return
	}
	for _, f := range syncFolders(cfg) {
		host, ok := containerToHost(it.tpl, f.path)
		if !ok {
			it.Warnings = append(it.Warnings, fmt.Sprintf("Folder %q (%s) isn't in any of its mapped folders; check it after the import.", f.name, f.path))
			continue
		}
		if _, ok := ms.inside(host, "/data/sync", "/data/shelf", "/data/dav"); !ok {
			it.Warnings = append(it.Warnings, fmt.Sprintf("Folder %q is %s on the server, which the hub can't reach. Set \"Syncking: synced folders\" to a folder that holds it (for example /mnt/user).", f.name, host))
		}
	}
}

func (h *Hub) planArr(it *importItem, impHost string, haveImp bool) {
	if !haveImp {
		it.Blocked = "Map \"Old app data\" (/import) to /mnt/user/appdata in the hub's container settings, so the hub can read their API keys."
		return
	}
	for _, t := range it.extra {
		svc := arrService(t)
		k, base, port, err := arrConfig(t, impHost)
		if err != nil || k == "" {
			it.Warnings = append(it.Warnings, t.Name+": its API key can't be read")
			continue
		}
		_ = base
		_ = port
		it.Settings = append(it.Settings, t.Name+" ("+svc+")")
	}
	it.Keeps = []string{"Sonarr, Radarr and Prowlarr connect without typing their API keys"}
	if len(it.Settings) == 0 {
		it.Blocked = "None of their API keys can be read."
	}
}

func arrService(t *uTemplate) string {
	img := t.image()
	for _, s := range []string{"sonarr", "radarr", "prowlarr"} {
		if strings.Contains(img, s) {
			return s
		}
	}
	return ""
}

var (
	reArrKey  = regexp.MustCompile(`<ApiKey>([^<]+)</ApiKey>`)
	reArrBase = regexp.MustCompile(`<UrlBase>([^<]*)</UrlBase>`)
	reArrPort = regexp.MustCompile(`<Port>(\d+)</Port>`)
)

// arrConfig reads an *arr app's API key, URL base and port from its config.xml.
func arrConfig(t *uTemplate, impHost string) (key, base, port string, err error) {
	host := t.path("/config")
	rel, ok := under(impHost, host)
	if host == "" || !ok {
		return "", "", "", errors.New("its config folder is outside Old app data")
	}
	b, err := os.ReadFile(filepath.Join(importRoot(), filepath.FromSlash(rel), "config.xml"))
	if err != nil {
		return "", "", "", err
	}
	s := string(b)
	if m := reArrKey.FindStringSubmatch(s); m != nil {
		key = strings.TrimSpace(m[1])
	}
	if m := reArrBase.FindStringSubmatch(s); m != nil {
		base = strings.TrimSpace(m[1])
	}
	if m := reArrPort.FindStringSubmatch(s); m != nil {
		port = m[1]
	}
	return key, base, port, nil
}

// ---------- doing it ----------

type importJob struct {
	mu      sync.Mutex
	Running bool     `json:"running"`
	App     string   `json:"app,omitempty"`
	Step    string   `json:"step,omitempty"`
	Done    int64    `json:"done"`
	Total   int64    `json:"total"`
	Log     []string `json:"log"`
	Err     string   `json:"error,omitempty"`
}

func (j *importJob) say(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	j.mu.Lock()
	j.Step = s
	j.Log = append(j.Log, time.Now().Format("15:04:05 ")+s)
	j.mu.Unlock()
	L.Infof("import", "%s", s)
}

func (j *importJob) view() map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	return map[string]any{"running": j.Running, "app": j.App, "step": j.Step, "done": j.Done, "total": j.Total, "log": append([]string(nil), j.Log...), "error": j.Err}
}

var imp importJob

func (h *Hub) runImport(ids []string) {
	ctx := context.Background()
	items, _ := h.importPlan(ctx)
	byID := map[string]*importItem{}
	for _, it := range items {
		if _, dup := byID[it.ID]; !dup {
			byID[it.ID] = it
		}
	}
	var sel []*importItem
	for _, id := range ids {
		if it := byID[id]; it != nil {
			sel = append(sel, it)
		}
	}
	h.runItems(ctx, sel)
}

// runItems moves in what was picked, one after the other. imp.Running is set already.
func (h *Hub) runItems(ctx context.Context, items []*importItem) {
	var total int64
	for _, it := range items {
		total += it.Size
	}
	imp.mu.Lock()
	imp.Done, imp.Total, imp.Err, imp.Log = 0, total, "", nil
	imp.mu.Unlock()
	running, _ := h.oldContainers(ctx)
	var failed []string
	for _, it := range items {
		imp.mu.Lock()
		imp.App = it.Name
		imp.mu.Unlock()
		if it.Blocked != "" {
			imp.say("%s skipped: %s", it.Name, it.Blocked)
			failed = append(failed, it.Name)
			continue
		}
		if err := h.importOne(ctx, it, running); err != nil {
			imp.say("%s failed: %v", it.Name, err)
			L.Errorf("import", "%s: %v", it.Name, err)
			failed = append(failed, it.Name)
			continue
		}
		imp.say("%s is in the hub", it.Name)
	}
	imp.mu.Lock()
	imp.Running = false
	imp.App = ""
	if len(failed) > 0 {
		imp.Err = "Not imported: " + strings.Join(failed, ", ") + ". See the steps above."
	}
	imp.mu.Unlock()
}

func (h *Hub) importOne(ctx context.Context, it *importItem, running map[string]oldContainer) error {
	// 1. the old container stops first, so nothing changes while it is copied and its ports are free
	for _, t := range append([]*uTemplate{it.tpl}, it.extra...) {
		if t == nil || it.ID == "arrdeck" {
			continue
		}
		c, ok := running[strings.ToLower(t.Name)]
		if !ok {
			continue
		}
		if c.State == "running" || c.State == "paused" {
			imp.say("Stopping the container %s", t.Name)
			var out map[string]any
			if err := h.unraidGQL(ctx, `mutation($id: PrefixedID!) { docker { stop(id: $id) { state } } }`, map[string]any{"id": c.ID}, &out); err != nil {
				return fmt.Errorf("could not stop %s (%v); stop it in Unraid's Docker tab and try again", t.Name, err)
			}
		}
		if c.AutoStart {
			if err := h.setAutostart(ctx, map[string]bool{c.ID: false}); err != nil {
				imp.say("Turn off autostart for %s in Unraid's Docker tab, or it starts again with the server (%v)", t.Name, err)
			} else {
				imp.say("Autostart is off for %s", t.Name)
			}
		}
	}
	v := map[string]string{}
	if it.tpl != nil {
		v = it.tpl.vars()
	}
	// 2. the data
	if it.src != "" {
		dst := filepath.Join(h.cfg.ConfigDir, it.ID)
		if p := h.apps.Get(it.ID); p != nil {
			imp.say("Stopping %s in the hub", it.Name)
			h.apps.Stop(it.ID)
			defer h.apps.Start(it.ID)
		}
		if _, err := os.Stat(dst); err == nil {
			aside := filepath.Join(h.cfg.ConfigDir, ".before-import-"+time.Now().Format("20060102-150405"), it.ID)
			_ = os.MkdirAll(filepath.Dir(aside), 0o700)
			if err := os.Rename(dst, aside); err != nil {
				return fmt.Errorf("could not move the hub's own %s data aside: %w", it.Name, err)
			}
			imp.say("The hub's own %s data is kept in %s", it.Name, strings.TrimPrefix(aside, h.cfg.ConfigDir+"/"))
		}
		imp.say("Copying %s (%s, %d files)", it.Data, sizeText(it.Size), it.Files)
		skip := map[string][]string{"raidpilot": {"sessions.json"}, vaultApp: {"icon_cache", "tmp"}}[it.ID]
		if err := copyTree(it.src, dst, skip, func(n int64) {
			imp.mu.Lock()
			imp.Done += n
			imp.mu.Unlock()
		}); err != nil {
			return fmt.Errorf("copying: %w", err)
		}
		h.apps.prepareDir(dst) // owned by the user the apps run as
		ms := mounts(hostMountsFn())
		switch it.ID {
		case "fastdav":
			if err := fixDavRoots(filepath.Join(dst, "fastdav.json"), it.tpl.path("/data"), ms["/data/dav"]); err != nil {
				imp.say("Check FastDAV's users' folders: %v", err)
			}
		case "syncking":
			n, warn, err := fixSyncPaths(filepath.Join(dst, "config.json"), it.tpl, ms)
			if err != nil {
				return fmt.Errorf("Syncking's folders: %w", err)
			}
			for _, w := range warn {
				imp.say("%s", w)
			}
			imp.say("%d synced folders point at the hub's folders", n)
		}
	}
	// 3. the settings
	carried := map[string]string{}
	keep := func(names ...string) {
		for _, n := range names {
			if v[n] != "" {
				carried[n] = v[n]
			}
		}
	}
	var login [2]string
	switch it.ID {
	case "shelf":
		keep("SHELF_READONLY", "SHELF_SHOW_HIDDEN")
		if v["SHELF_PASSWORD"] != "" {
			// Shelf signs its tokens with its key, user and password: running it with the old
			// ones keeps every phone and PC signed in, and new sign-ins with them still work
			login = [2]string{firstNonEmpty(v["SHELF_USER"], "admin"), v["SHELF_PASSWORD"]}
			carried["SHELF_USER"], carried["SHELF_PASSWORD"] = login[0], login[1]
		}
	case "fastdav":
		keep("DAV_USER", "DAV_PASSWORD", "TLS_HOSTS", "READ_ONLY", "MAX_LOGIN_FAILURES", "ACCESS_LOG", "CORS_ORIGINS", "TRUST_PROXY", "TLS", "HTTP2")
	case "flowchat":
		keep("OLD_APP_PASSWORD", "ENCRYPTION_KEY", "TOTP_SECRET", "CODES_PIN", "RETENTION_DAYS", "WEBHOOK_URL", "WEBHOOK_SECRET", "WEBHOOK_INCLUDE_TEXT", "MAX_UPLOAD_MB", "SESSION_DAYS")
		if p := v["APP_PASSWORD"]; p != "" {
			if mine := os.Getenv("APP_PASSWORD"); mine != "" && mine != p {
				// the data is locked with the old password: FlowChat moves it to the hub's on its next start
				carried["OLD_APP_PASSWORD"] = p
			} else {
				carried["APP_PASSWORD"] = p
			}
		}
	case vaultApp:
		if err := h.vault.adopt(v); err != nil {
			return err
		}
	case "dialdeck":
		err := h.store.Update(func(s *State) error {
			d := &s.DialDeck
			d.Storage, d.DavURL, d.DavUser, d.DavPass = "webdav", v["DAV_URL"], v["DAV_USER"], v["DAV_PASSWORD"]
			d.Folder = firstNonEmpty(v["DAV_FOLDER"], "DialDeck")
			if v["PASSPHRASE"] != "" {
				d.Passphrase = v["PASSPHRASE"]
			}
			if v["BROWSERLESS_URL"] != "" {
				d.ShotsMode, d.ShotsURL, d.ShotsToken = "browserless", v["BROWSERLESS_URL"], v["BROWSERLESS_TOKEN"]
			}
			return nil
		})
		if err != nil {
			return err
		}
		h.dialdeck.RestartWorker()
	case "arrdeck":
		n, err := h.importArr(it)
		if err != nil {
			return err
		}
		imp.say("%d connections added to ArrDeck", n)
	}
	return h.store.Update(func(s *State) error {
		if s.Import.Done == nil {
			s.Import.Done = map[string]ImportRec{}
		}
		s.Import.Done[it.ID] = ImportRec{At: time.Now(), Container: it.Container, From: it.Data}
		if len(carried) > 0 {
			if s.Import.Env == nil {
				s.Import.Env = map[string]map[string]string{}
			}
			s.Import.Env[it.ID] = carried
		}
		if login[1] != "" {
			if s.Import.LoginFor == nil {
				s.Import.LoginFor = map[string][2]string{}
			}
			s.Import.LoginFor[it.ID] = login
		}
		return nil
	})
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

// importArr adds the *arr apps it finds to ArrDeck's first server, keeping connections that
// are already set.
func (h *Hub) importArr(it *importItem) (int, error) {
	impHost := importHost(mounts(hostMountsFn()))
	ip := ""
	if u, err := url.Parse(h.guard.url); err == nil {
		ip = u.Hostname()
	}
	a := h.arrdeck
	a.fresh()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.srv) == 0 {
		a.srv = []ArrServer{{ID: randHex(4), Name: "Home"}}
	}
	s := &a.srv[0]
	n := 0
	for _, t := range it.extra {
		svc := arrService(t)
		key, base, port, err := arrConfig(t, impHost)
		if err != nil || key == "" || s.get(svc) != nil {
			continue
		}
		host, hp := ip, t.port(port)
		if t.MyIP != "" { // its own address on the network
			host, hp = strings.TrimSpace(strings.Split(t.MyIP, ",")[0]), port
		}
		if hp == "" {
			hp = port
		}
		if host == "" || hp == "" {
			imp.say("%s: the hub doesn't know its address; add it in ArrDeck", t.Name)
			continue
		}
		s.set(svc, &ArrConn{URL: normURL("http://" + net.JoinHostPort(host, hp) + strings.TrimRight(base, "/")), Key: key})
		n++
	}
	return n, a.saveLocked()
}

// copyTree copies a folder, keeping modes, times and links; skip names files at the top.
func copyTree(src, dst string, skip []string, progress func(int64)) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if rel != "." && slicesContains(skip, filepath.ToSlash(rel)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		fi, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, fi.Mode().Perm()|0o700)
		case fi.Mode()&os.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(l, target)
		case fi.Mode().IsRegular():
			if err := copyFile(p, target, fi); err != nil {
				return err
			}
			progress(fi.Size())
		}
		return nil
	})
}

func copyFile(src, dst string, fi os.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, fi.ModTime(), fi.ModTime())
}

// ---------- adjusting folders ----------

// containerToHost turns a path inside the old container into its server path.
func containerToHost(t *uTemplate, p string) (string, bool) {
	best, bestLen := "", -1
	for _, c := range t.Configs {
		if !strings.EqualFold(c.Type, "Path") || c.Value == "" || c.Target == "" {
			continue
		}
		tg := path.Clean(c.Target)
		if p == tg || strings.HasPrefix(p, strings.TrimRight(tg, "/")+"/") {
			if len(tg) > bestLen {
				best, bestLen = path.Join(c.Value, strings.TrimPrefix(p, tg)), len(tg)
			}
		}
	}
	return best, bestLen >= 0
}

// fixDavRoots keeps every FastDAV user on the same server folder when the hub's files folder is
// another one than the old container's.
func fixDavRoots(file, oldData, hubData string) error {
	if oldData == "" || hubData == "" || normHost(oldData) == normHost(hubData) {
		return nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	users, _ := cfg["users"].([]any)
	var bad []string
	for _, u := range users {
		m, _ := u.(map[string]any)
		if m == nil {
			continue
		}
		root, _ := m["root"].(string)
		host := path.Join(normHost(oldData), root)
		rel, ok := under(hubData, host)
		if !ok {
			bad = append(bad, fmt.Sprint(m["username"]))
			continue
		}
		m["root"] = rel
	}
	out, _ := json.MarshalIndent(cfg, "", "  ")
	if err := writeFileAtomic(file, out, 0o600); err != nil {
		return err
	}
	if len(bad) > 0 {
		return fmt.Errorf("%s: their folders are outside the hub's \"FastDAV: files\" (%s); set it to %s", strings.Join(bad, ", "), hubData, oldData)
	}
	return nil
}

type syncFolder struct{ name, path string }

func readSyncConfig(file string) (map[string]any, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var cfg map[string]any
	return cfg, json.Unmarshal(b, &cfg)
}

func syncFolders(cfg map[string]any) []syncFolder {
	var out []syncFolder
	fl, _ := cfg["folders"].([]any)
	for _, f := range fl {
		if m, _ := f.(map[string]any); m != nil {
			p, _ := m["path"].(string)
			n, _ := m["name"].(string)
			out = append(out, syncFolder{firstNonEmpty(n, fmt.Sprint(m["id"])), p})
		}
	}
	return out
}

// fixSyncPaths points each synced folder at the same server folder through the hub's mounts.
func fixSyncPaths(file string, t *uTemplate, ms mounts) (int, []string, error) {
	cfg, err := readSyncConfig(file)
	if err != nil {
		return 0, nil, err
	}
	n := 0
	var warn []string
	fl, _ := cfg["folders"].([]any)
	for _, f := range fl {
		m, _ := f.(map[string]any)
		if m == nil {
			continue
		}
		p, _ := m["path"].(string)
		host, ok := containerToHost(t, p)
		if !ok {
			warn = append(warn, fmt.Sprintf("Folder %v (%s) was left as it is", m["name"], p))
			continue
		}
		hp, ok := ms.inside(host, "/data/sync", "/data/shelf", "/data/dav")
		if !ok {
			warn = append(warn, fmt.Sprintf("Folder %v is %s on the server, which the hub can't reach: it waits until \"Syncking: synced folders\" holds it", m["name"], host))
			continue
		}
		m["path"] = hp
		n++
	}
	out, _ := json.MarshalIndent(cfg, "", "  ")
	return n, warn, writeFileAtomic(file, out, 0o600)
}

// ---------- settings that came with an app ----------

// importedEnv gives the settings an app brought with it, for those the container settings
// don't set themselves.
func (h *Hub) importedEnv(id string) map[string]string {
	st := h.store.Get()
	out := map[string]string{}
	for k, v := range st.Import.Env[id] {
		if os.Getenv(k) == "" {
			out[k] = v
		}
	}
	return out
}

// mergeEnv sets each value in extra, replacing what env had for it.
func mergeEnv(env []string, extra map[string]string) []string {
	if len(extra) == 0 {
		return env
	}
	out := make([]string, 0, len(env)+len(extra))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := extra[k]; !ok {
			out = append(out, kv)
		}
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+extra[k])
	}
	return out
}

// ---------- old addresses ----------

// hostApps are the apps that can answer at their old address: each checks its own sign-in, as
// its old container did.
var hostApps = []string{"shelf", "flowchat", "fastdav"}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

// appHosts serves an app at its old address: the whole site is the app, as before.
func (h *Hub) appHosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.vault.at(r) && r.URL.Path != "/healthz" {
			h.vault.serve(w, r)
			return
		}
		if hosts := h.store.Get().Import.Hosts; len(hosts) > 0 {
			if id, ok := hosts[hostOnly(r.Host)]; ok && r.URL.Path != "/healthz" {
				h.appAtHost(w, r, id)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

var reHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

func (h *Hub) importRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/import", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		items, note := h.importPlan(ctx)
		st := h.store.Get()
		hosts := map[string][]string{}
		for host, id := range st.Import.Hosts {
			hosts[id] = append(hosts[id], host)
		}
		for _, l := range hosts {
			sort.Strings(l)
		}
		if items == nil {
			items = []*importItem{}
		}
		writeJSON(w, 200, map[string]any{"items": items, "note": note, "job": imp.view(), "hosts": hosts, "hostApps": hostApps})
	}))
	mux.HandleFunc("POST /api/import", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct{ Apps []string }
		if err := readJSON(r, &in); err != nil || len(in.Apps) == 0 {
			jsonErr(w, 400, errors.New("choose what to import"))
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
		L.Infof("import", "started by %s: %s", who(s), strings.Join(in.Apps, ", "))
		go h.runImport(in.Apps)
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	// the old addresses each app answers at
	mux.HandleFunc("PUT /api/import/hosts", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in map[string][]string // app → addresses
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, err)
			return
		}
		hub := hostOnly(r.Host)
		out := map[string]string{}
		for id, list := range in {
			if !slicesContains(hostApps, id) {
				jsonErr(w, 400, fmt.Errorf("%s can't be served at its own address", id))
				return
			}
			for _, a := range list {
				a = strings.TrimSpace(strings.ToLower(a))
				if u, err := url.Parse(a); err == nil && u.Host != "" {
					a = u.Host
				}
				a = hostOnly(a)
				if a == "" {
					continue
				}
				if !reHost.MatchString(a) || net.ParseIP(a) != nil {
					jsonErr(w, 400, fmt.Errorf("%q is not a host name, like shelf.example.com", a))
					return
				}
				if a == hub {
					jsonErr(w, 400, fmt.Errorf("%s is the hub's own address", a))
					return
				}
				if a == h.vault.host() {
					jsonErr(w, 400, fmt.Errorf("%s is Vaultwarden's address", a))
					return
				}
				if other, dup := out[a]; dup && other != id {
					jsonErr(w, 400, fmt.Errorf("%s is set for two apps", a))
					return
				}
				out[a] = id
			}
		}
		if err := h.store.Update(func(st *State) error { st.Import.Hosts = out; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("import", "old addresses changed by %s: %d", who(s), len(out))
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}

// hostMountsFn is hostMounts, replaceable in tests.
var hostMountsFn = hostMounts

// filesIn counts a folder's files and their size.
func filesIn(dir string) (int64, int) {
	var n int64
	c := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
				c++
			}
		}
		return nil
	})
	return n, c
}

// importHost is the server folder mounted at /import: as the container's mounts tell it, or the
// template's default.
func importHost(ms mounts) string {
	if h := ms[importRoot()]; h != "" {
		return h
	}
	return env("HUB_IMPORT_HOST", "/mnt/user/appdata")
}
