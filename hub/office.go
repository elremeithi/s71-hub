package main

// Office: ArtCraft's WordCraft, GridCraft, DeckCraft and PdfCraft (MIT or Apache-2.0), run in the
// browser from the hub, on documents in Shelf's folder. The apps' browser builds have a host mode
// (`?host=parent`): a same-origin page sends them a file and gets back every file they save, so
// documents never leave the server for a download. The builds come from this repository's
// "office-…" releases (.github/workflows/office.yml) and are installed once into
// /config/office/apps. The apps are served with a policy that lets them reach nothing but the hub.

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type officeApp struct {
	ID, Name, Kind string
	Exts           []string
	New            string // extension of a new file, "" when the app makes none
}

var officeApps = []officeApp{
	{ID: "wordcraft", Name: "WordCraft", Kind: "Document", Exts: []string{".docx", ".docm", ".dotx", ".dotm", ".doc", ".odt", ".rtf"}, New: ".docx"},
	{ID: "gridcraft", Name: "GridCraft", Kind: "Spreadsheet", Exts: []string{".xlsx", ".xlsm", ".xltx", ".xls", ".csv", ".tsv", ".ods"}, New: ".xlsx"},
	{ID: "deckcraft", Name: "DeckCraft", Kind: "Presentation", Exts: []string{".pptx", ".potx", ".ppsx", ".ppt", ".pot", ".pps"}, New: ".pptx"},
	{ID: "pdfcraft", Name: "PdfCraft", Kind: "PDF", Exts: []string{".pdf"}},
}

func officeAppFor(name string) *officeApp {
	ext := strings.ToLower(filepath.Ext(name))
	for i := range officeApps {
		for _, e := range officeApps[i].Exts {
			if e == ext {
				return &officeApps[i]
			}
		}
	}
	return nil
}

func officeAppByID(id string) *officeApp {
	for i := range officeApps {
		if officeApps[i].ID == id {
			return &officeApps[i]
		}
	}
	return nil
}

const (
	officeFileMax   = 512 << 20 // what one save may hold
	officeVersions  = 10        // earlier versions kept per file
	officeLockAfter = 90 * time.Second
)

type officeLock struct {
	Session, Who string
	Since, Seen  time.Time
}

type officeInstall struct {
	Running  bool   `json:"running"`
	Tag      string `json:"tag,omitempty"`
	Got      int64  `json:"got"`
	Total    int64  `json:"total"`
	Phase    string `json:"phase,omitempty"`
	Error    string `json:"error,omitempty"`
	Finished bool   `json:"finished,omitempty"`
}

type officeRelease struct {
	Tag, URL string
	Size     int64
	checked  time.Time
}

// officeOpen is who has which file open: one list for everybody, since the owner sees other
// people's folders in Shelf too.
type officeOpen struct {
	mu    sync.Mutex
	locks map[string]map[string]*officeLock // file → session → lock
}

type Office struct {
	pdfSessions map[string]*pdfSession
	service     string
	h           *Hub
	mu          sync.Mutex
	open        *officeOpen
	inst        officeInstall
	latest      *officeRelease
	api         string // GitHub's API, changed in tests
	nowFunc     func() time.Time
}

func newOffice(h *Hub) *Office {
	o := &Office{service: "office", h: h, open: &officeOpen{locks: map[string]map[string]*officeLock{}}, api: "https://api.github.com", nowFunc: time.Now}
	if h.main != nil && h.main.office != nil {
		o.open = h.main.office.open
	}
	return o
}

func newPDFCraft(h *Hub) *Office {
	o := newOffice(h)
	o.service = "pdfcraft"
	if h.main != nil && h.main.pdfcraft != nil {
		o.open = h.main.pdfcraft.open
	}
	return o
}

func (o *Office) Enabled() bool          { return o != nil && o.h.serviceOn(o.service) }
func (o *Office) accepts(id string) bool { return (id == "pdfcraft") == (o.service == "pdfcraft") }
func (o *Office) asset(name string) bool {
	first, _, _ := strings.Cut(strings.TrimPrefix(name, "/"), "/")
	if first == "versions.json" {
		return true
	}
	if first == "fonts" {
		return o.service == "office"
	}
	return officeAppByID(first) != nil && o.accepts(first)
}
func (o *Office) packageName() string {
	if o.service == "pdfcraft" {
		return "pdfcraft.tar.gz"
	}
	return "office-apps.tar.gz"
}
func (o *Office) dir() string { return filepath.Join(o.h.cfg.ConfigDir, o.service) }
func (o *Office) repo() string {
	return env("OFFICE_GITHUB_REPO", env("DOWNLOADS_GITHUB_OWNER", "elremeithi")+"/s71-hub")
}

// installed: the release the apps come from now, and the folder holding them.
func (o *Office) installed() (tag, dir string) {
	if o.h.main != nil { // the owner's, for everybody
		if o.service == "pdfcraft" {
			return o.h.main.pdfcraft.installed()
		}
		return o.h.main.office.installed()
	}
	b, err := os.ReadFile(filepath.Join(o.dir(), "apps", "current"))
	// Existing installations bundled PdfCraft. Reuse those files until a standalone install.
	if os.IsNotExist(err) && o.service == "pdfcraft" {
		legacy, folder := o.h.office.installed()
		if folder != "" {
			if _, e := os.Stat(filepath.Join(folder, "pdfcraft", "index.html")); e == nil {
				return "bundled-" + legacy, folder
			}
		}
	}
	if err != nil {
		return "", ""
	}
	tag = strings.TrimSpace(string(b))
	if tag == "" || strings.ContainsAny(tag, `/\`) || strings.HasPrefix(tag, ".") {
		return "", ""
	}
	dir = filepath.Join(o.dir(), "apps", tag)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", ""
	}
	return tag, dir
}

func (o *Office) routes(mux *http.ServeMux) {
	api := func(fn func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc {
		return o.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !o.Enabled() {
				http.NotFound(w, r)
				return
			}
			fn(w, r, s)
		})
	}
	base := "/api/" + o.service
	mux.HandleFunc("GET "+base, api(o.apiOverview))
	if o.h.main == nil {
		mux.HandleFunc("POST "+base+"/install", api(o.apiInstall))
	}
	if o.service == "pdfcraft" {
		mux.HandleFunc("POST "+base+"/session", api(o.pdfSession))
		mux.HandleFunc("DELETE "+base+"/session", api(o.pdfSession))
		mux.HandleFunc("PUT "+base+"/save", api(o.pdfSave))
		mux.HandleFunc("GET /pdfcraft/edit", o.page(func(w http.ResponseWriter, r *http.Request) { pdfPage(w, false) }))
		mux.HandleFunc("GET /pdfcraft/app/{rest...}", o.page(o.serveApp))
		return
	}
	mux.HandleFunc("GET "+base+"/list", api(o.apiList))
	mux.HandleFunc("GET "+base+"/file", api(o.apiGetFile))
	mux.HandleFunc("PUT "+base+"/file", api(o.apiPutFile))
	mux.HandleFunc("POST "+base+"/file", api(o.apiNewFile))
	mux.HandleFunc("POST "+base+"/upload", api(o.uploadDocument))
	mux.HandleFunc("POST "+base+"/lock", api(o.apiLock))
	mux.HandleFunc("DELETE "+base+"/lock", api(o.apiUnlock))
	mux.HandleFunc("GET "+base+"/versions", api(o.apiVersions))
	mux.HandleFunc("GET "+base+"/versions/file", api(o.apiVersionFile))
	mux.HandleFunc("POST "+base+"/versions/restore", api(o.apiRestore))
	mux.HandleFunc("GET /"+o.service+"/edit", o.page(func(w http.ResponseWriter, r *http.Request) {
		b, err := webFS.ReadFile("web/office-edit.html")
		if err != nil {
			http.Error(w, "missing page", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	}))
	mux.HandleFunc("GET /"+o.service+"/app/{rest...}", o.page(o.serveApp))
}

// page: signed-in browsers only; others go to the sign-in page and come back.
func (o *Office) page(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !o.Enabled() {
			http.NotFound(w, r)
			return
		}
		if o.h.auth.Session(r) == nil {
			if strings.HasPrefix(r.URL.Path, "/"+o.service+"/app/") && !strings.HasSuffix(r.URL.Path, "/") && !strings.HasSuffix(r.URL.Path, ".html") {
				http.Error(w, "sign in first", http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		fn(w, r)
	}
}

// The apps may load what the hub serves and nothing else: no fonts, scripts or reports from
// anywhere outside, whatever a document links to. A link the user clicks still opens a tab.
const officeCSP = "default-src 'self'; script-src 'self' 'unsafe-inline' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self' data: blob:; media-src 'self' data: blob:; connect-src 'self' data: blob:; " +
	"worker-src 'self' blob:; child-src 'self' blob:; frame-src 'self' blob:; frame-ancestors 'self'; base-uri 'self'; form-action 'none'; object-src 'none'"

func (o *Office) serveApp(w http.ResponseWriter, r *http.Request) {
	_, dir := o.installed()
	if dir == "" {
		http.Error(w, "The office apps aren't installed yet: install them on the hub's Office page.", http.StatusNotFound)
		return
	}
	rest := path.Clean("/" + r.PathValue("rest"))
	if strings.HasSuffix(r.URL.Path, "/") {
		rest += "/index.html"
	}
	for _, part := range strings.Split(rest, "/") {
		if strings.HasPrefix(part, ".") {
			http.NotFound(w, r)
			return
		}
	}
	if !o.asset(rest) {
		http.NotFound(w, r)
		return
	}
	file := filepath.Join(dir, filepath.FromSlash(rest))
	h := w.Header()
	h.Set("Content-Security-Policy", officeCSP)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	ctype := mime.TypeByExtension(filepath.Ext(file))
	switch filepath.Ext(file) {
	case ".wasm":
		ctype = "application/wasm"
	case ".js", ".mjs":
		ctype = "text/javascript; charset=utf-8"
	}
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	if strings.HasSuffix(file, ".html") {
		h.Set("Cache-Control", "no-cache")
	} else {
		h.Set("Cache-Control", "public, max-age=31536000, immutable") // trunk puts a hash in every name
	}
	if gz, err := os.Open(file + ".gz"); err == nil { // stored compressed at install
		defer gz.Close()
		h.Set("Content-Type", ctype)
		h.Set("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			h.Set("Content-Encoding", "gzip")
			if fi, err := gz.Stat(); err == nil {
				h.Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
			}
			if r.Method != http.MethodHead {
				_, _ = io.Copy(w, gz)
			}
			return
		}
		zr, err := gzip.NewReader(gz)
		if err != nil {
			http.Error(w, "damaged file", 500)
			return
		}
		_, _ = io.Copy(w, zr)
		return
	}
	f, err := os.Open(file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		http.NotFound(w, r)
		return
	}
	h.Set("Content-Type", ctype)
	http.ServeContent(w, r, "", fi.ModTime(), f) // ServeFile would redirect …/index.html
}

// ---------- installing the apps ----------

// latestRelease asks GitHub for the newest office-… release, at most once an hour.
func (o *Office) latestRelease() (*officeRelease, error) {
	o.mu.Lock()
	if l := o.latest; l != nil && time.Since(l.checked) < time.Hour {
		o.mu.Unlock()
		return l, nil
	}
	o.mu.Unlock()
	req, _ := http.NewRequest("GET", o.api+"/repos/"+o.repo()+"/releases?per_page=30", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("GitHub can't be reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	var rels []struct {
		Tag    string `json:"tag_name"`
		Draft  bool   `json:"draft"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
			Size int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rels); err != nil {
		return nil, err
	}
	for _, r := range rels {
		if r.Draft || !strings.HasPrefix(r.Tag, "office-") {
			continue
		}
		hasPDF := false
		for _, a := range r.Assets {
			if a.Name == "pdfcraft.tar.gz" {
				hasPDF = true
			}
		}
		for _, a := range r.Assets {
			if a.Name == o.packageName() || (o.service == "pdfcraft" && a.Name == "office-apps.tar.gz" && !hasPDF) {
				l := &officeRelease{Tag: r.Tag, URL: a.URL, Size: a.Size, checked: time.Now()}
				o.mu.Lock()
				o.latest = l
				o.mu.Unlock()
				return l, nil
			}
		}
	}
	return nil, errors.New("no office release has been built yet")
}

// localPackage: an office-apps.tar.gz put in /config/office by hand, for a hub that can't reach GitHub.
func (o *Office) localPackage() string {
	p := filepath.Join(o.dir(), o.packageName())
	if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
		return p
	}
	return ""
}

// officeFonts lists the fonts in the package's fonts/ folder (open Arabic fonts, for instance),
// which the editor hands WordCraft: the browser builds carry Latin fonts only, and the apps may
// not fetch fonts from the internet.
func officeFonts(dir string) []string {
	out := []string{}
	if dir == "" {
		return out
	}
	des, _ := os.ReadDir(filepath.Join(dir, "fonts"))
	for _, de := range des {
		n := strings.TrimSuffix(de.Name(), ".gz")
		switch strings.ToLower(filepath.Ext(n)) {
		case ".ttf", ".otf", ".woff", ".woff2":
			out = append(out, n)
		}
	}
	return out
}

func (o *Office) apiOverview(w http.ResponseWriter, r *http.Request, s *Session) {
	tag, dir := o.installed()
	apps := []map[string]any{}
	vers := map[string]map[string]string{}
	if dir != "" {
		if b, err := os.ReadFile(filepath.Join(dir, "versions.json")); err == nil {
			_ = json.Unmarshal(b, &vers)
		}
	}
	for _, a := range officeApps {
		if !o.accepts(a.ID) {
			continue
		}
		e := map[string]any{"id": a.ID, "name": a.Name, "kind": a.Kind, "exts": a.Exts, "new": a.New}
		if dir != "" {
			_, err := os.Stat(filepath.Join(dir, a.ID, "index.html"))
			e["installed"] = err == nil
			e["version"] = vers[a.ID]["version"]
		}
		apps = append(apps, e)
	}
	out := map[string]any{"installed": tag, "apps": apps, "local": o.h.main == nil && o.localPackage() != "", "fonts": officeFonts(dir)}
	if o.service != "pdfcraft" {
		if err := o.h.filesReady(); err != nil {
			L.Once(o.service+":"+o.h.cfg.User, time.Hour, o.service, "warn", "%s: %v", o.h.cfg.User, err)
		}
		if fi, err := os.Stat(o.h.shelfRoot()); err != nil || !fi.IsDir() {
			out["noFolder"] = true
		}
	}
	o.mu.Lock()
	out["install"] = o.inst
	o.mu.Unlock()
	if r.URL.Query().Get("check") == "1" && o.h.main == nil {
		if l, err := o.latestRelease(); err == nil {
			out["latest"] = l.Tag
			out["latestSize"] = l.Size
		} else {
			out["latestError"] = err.Error()
		}
	}
	writeJSON(w, 200, out)
}

func (o *Office) apiInstall(w http.ResponseWriter, r *http.Request, _ *Session) {
	o.mu.Lock()
	if o.inst.Running {
		o.mu.Unlock()
		jsonErr(w, 409, errors.New("already installing"))
		return
	}
	o.inst = officeInstall{Running: true, Phase: "Starting"}
	o.mu.Unlock()
	go func() {
		err := o.install()
		o.mu.Lock()
		o.inst.Running = false
		if err != nil {
			o.inst.Error = err.Error()
			L.Errorf(o.service, "editor installation failed: %v", err)
		} else {
			o.inst.Finished = true
		}
		o.mu.Unlock()
	}()
	writeJSON(w, 202, map[string]bool{"ok": true})
}

func (o *Office) setPhase(p string) {
	o.mu.Lock()
	o.inst.Phase = p
	o.mu.Unlock()
}

type countingReader struct {
	r  io.Reader
	fn func(int)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.fn(n)
	return n, err
}

func (o *Office) install() error {
	appsDir := filepath.Join(o.dir(), "apps")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		return err
	}
	var src io.Reader
	var tag string
	if p := o.localPackage(); p != "" {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		fi, _ := f.Stat()
		tag = o.service + "-local-" + time.Now().Format("20060102-150405")
		o.mu.Lock()
		o.inst.Tag, o.inst.Total = tag, fi.Size()
		o.mu.Unlock()
		src = f
	} else {
		rel, err := o.latestRelease()
		if err != nil {
			return err
		}
		tag = rel.Tag
		o.mu.Lock()
		o.inst.Tag, o.inst.Total = tag, rel.Size
		o.mu.Unlock()
		o.setPhase("Downloading")
		resp, err := (&http.Client{Timeout: 30 * time.Minute}).Get(rel.URL)
		if err != nil {
			return fmt.Errorf("download: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("download: HTTP %d", resp.StatusCode)
		}
		src = resp.Body
	}
	src = &countingReader{r: src, fn: func(n int) { o.mu.Lock(); o.inst.Got += int64(n); o.mu.Unlock() }}
	tmp := filepath.Join(appsDir, "."+tag+".part")
	_ = os.RemoveAll(tmp)
	o.setPhase("Unpacking")
	if err := unpackEditors(src, tmp, o.asset); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	ok := false
	for _, a := range officeApps {
		if !o.accepts(a.ID) {
			continue
		}
		if _, err := os.Stat(filepath.Join(tmp, a.ID, "index.html")); err == nil {
			ok = true
		}
	}
	if !ok {
		_ = os.RemoveAll(tmp)
		return errors.New("the package holds none of the apps")
	}
	if o.service == "office" {
		if err := o.h.pdfcraft.preserveBundled(); err != nil {
			_ = os.RemoveAll(tmp)
			return fmt.Errorf("keeping the existing PdfCraft installation: %w", err)
		}
	}
	final := filepath.Join(appsDir, tag)
	_ = os.RemoveAll(final)
	if err := os.Rename(tmp, final); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(appsDir, "current"), []byte(tag+"\n"), 0o644); err != nil {
		return err
	}
	des, _ := os.ReadDir(appsDir) // older builds go
	for _, de := range des {
		if de.IsDir() && de.Name() != tag {
			_ = os.RemoveAll(filepath.Join(appsDir, de.Name()))
		}
	}
	if p := o.localPackage(); p != "" {
		_ = os.Rename(p, p+".installed")
	}
	L.Infof(o.service, "editor installed (%s)", tag)
	return nil
}

// Office upgrades remove old build folders. Before the first upgrade, preserve
// the previously bundled PDF editor even if the admin has disabled the service.
func (o *Office) preserveBundled() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	tag, source := o.installed()
	if !strings.HasPrefix(tag, "bundled-") || source == "" || source == filepath.Join(o.dir(), "apps", tag) {
		return nil
	}
	if o.inst.Running {
		return errors.New("PdfCraft installation in progress, try again when it finishes")
	}
	apps := filepath.Join(o.dir(), "apps")
	if err := os.MkdirAll(apps, 0755); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(apps, ".migrate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if err := os.CopyFS(filepath.Join(temp, "pdfcraft"), os.DirFS(filepath.Join(source, "pdfcraft"))); err != nil {
		return err
	}
	if versions, err := os.ReadFile(filepath.Join(source, "versions.json")); err == nil {
		if err := os.WriteFile(filepath.Join(temp, "versions.json"), versions, 0644); err != nil {
			return err
		}
	}
	dest := filepath.Join(apps, tag)
	if err := os.Rename(temp, dest); err != nil {
		if _, e := os.Stat(filepath.Join(dest, "pdfcraft", "index.html")); e != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(apps, "current"), []byte(tag+"\n"), 0644)
}

var officeCompress = regexp.MustCompile(`\.(wasm|js|mjs|css|html|json|svg|txt|map)$`)

// officeUnpack writes a .tar.gz into dir, compressing big text and wasm files to name.gz.
func officeUnpack(r io.Reader, dir string) error { return unpackEditors(r, dir, nil) }
func unpackEditors(r io.Reader, dir string, accept func(string) bool) error {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return errors.New("this isn't an office package (.tar.gz)")
	}
	tr := tar.NewReader(zr)
	var total int64
	for {
		hd, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("unpacking: %w", err)
		}
		name := path.Clean("/" + strings.TrimPrefix(hd.Name, "./"))
		if name == "/" || (accept != nil && !accept(name)) {
			continue
		}
		dest := filepath.Join(dir, filepath.FromSlash(name))
		if !strings.HasPrefix(dest, filepath.Clean(dir)+string(filepath.Separator)) {
			return errors.New("unpacking: a file points outside the folder")
		}
		switch hd.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			total += hd.Size
			if total > 4<<30 {
				return errors.New("unpacking: the package is too big")
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			if err := officeWrite(dest, tr, hd.Size > 32<<10 && officeCompress.MatchString(dest)); err != nil {
				return err
			}
		}
	}
}

func officeWrite(dest string, r io.Reader, compress bool) error {
	if compress {
		dest += ".gz"
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	var w io.Writer = f
	var zw *gzip.Writer
	if compress {
		zw, _ = gzip.NewWriterLevel(f, gzip.BestCompression)
		w = zw
	}
	_, err = io.Copy(w, r)
	if zw != nil {
		if cerr := zw.Close(); err == nil {
			err = cerr
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// ---------- documents ----------

// file turns "Work/Report.docx" into a path inside Shelf's folder.
func (o *Office) file(rel string) (string, error) {
	rel = strings.Trim(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	dir, base := path.Split(rel)
	if base == "" || strings.HasPrefix(base, ".") {
		return "", errors.New("that file is outside Shelf")
	}
	if app := officeAppFor(base); app == nil || !o.accepts(app.ID) {
		return "", errors.New("unsupported document type")
	}
	d, err := o.h.shelfDir(dir)
	if err != nil {
		return "", err
	}
	p := filepath.Join(d, base)
	if o.h.main != nil { // a link in somebody's folder could lead out of it
		if fi, err := os.Lstat(p); err == nil && !fi.Mode().IsRegular() && !fi.IsDir() {
			return "", errors.New("that file is outside Shelf")
		}
	}
	return p, nil
}

func (o *Office) rel(p string) string {
	rel, _ := filepath.Rel(filepath.Clean(o.h.shelfRoot()), p)
	return filepath.ToSlash(rel)
}

// fileVersion identifies what is on disk now, so a save over a file changed since it was opened
// is caught.
func fileVersion(fi os.FileInfo) string {
	return strconv.FormatInt(fi.ModTime().UnixNano(), 36) + "-" + strconv.FormatInt(fi.Size(), 36)
}

func (o *Office) apiList(w http.ResponseWriter, r *http.Request, _ *Session) {
	dir, err := o.h.shelfDir(r.URL.Query().Get("path"))
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		jsonErr(w, 404, errors.New("folder not found"))
		return
	}
	folders, files := []string{}, []map[string]any{}
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".") || strings.HasPrefix(de.Name(), "~$") {
			continue
		}
		fi, err := os.Stat(filepath.Join(dir, de.Name()))
		if err != nil {
			continue
		}
		if fi.IsDir() {
			folders = append(folders, de.Name())
			continue
		}
		if a := officeAppFor(de.Name()); a != nil && o.accepts(a.ID) && fi.Mode().IsRegular() {
			files = append(files, map[string]any{"name": de.Name(), "size": fi.Size(), "modified": fi.ModTime(), "app": a.ID, "kind": a.Kind})
		}
	}
	sort.Slice(folders, func(i, j int) bool { return strings.ToLower(folders[i]) < strings.ToLower(folders[j]) })
	sort.Slice(files, func(i, j int) bool {
		return files[i]["modified"].(time.Time).After(files[j]["modified"].(time.Time))
	})
	writeJSON(w, 200, map[string]any{"path": o.rel(dir), "folders": folders, "files": files})
}

func (o *Office) apiGetFile(w http.ResponseWriter, r *http.Request, _ *Session) {
	p, err := o.file(r.URL.Query().Get("path"))
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		jsonErr(w, 404, errors.New("file not found"))
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		jsonErr(w, 404, errors.New("file not found"))
		return
	}
	if fi.Size() > officeFileMax {
		jsonErr(w, 413, errors.New("the file is larger than 512 MB"))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Office-Version", fileVersion(fi))
	w.Header().Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	_, _ = io.Copy(w, f)
}

// writeOver replaces a file's content in place of a new file, so its owner, permissions and
// hard links stay; the old content is kept as a version first.
func (o *Office) apiPutFile(w http.ResponseWriter, r *http.Request, s *Session) {
	p, err := o.file(r.URL.Query().Get("path"))
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		jsonErr(w, 404, errors.New("file not found: it was moved or deleted"))
		return
	}
	if v := r.URL.Query().Get("version"); v != "" && v != fileVersion(fi) {
		jsonErr(w, 409, errors.New("the file changed on the server since you opened it"))
		return
	}
	tmp, n, err := o.receive(filepath.Dir(p), r)
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	defer os.Remove(tmp)
	o.keepVersion(p, fi)
	if err := copyOver(tmp, p); err != nil {
		jsonErr(w, 500, err)
		return
	}
	nfi, _ := os.Stat(p)
	L.Infof(o.service, "saved %s (%s)", o.rel(p), bytesText(n))
	writeJSON(w, 200, map[string]any{"ok": true, "version": fileVersion(nfi)})
}

// apiNewFile saves a new file in a folder, never over another: "Report (2).docx".
func (o *Office) apiNewFile(w http.ResponseWriter, r *http.Request, s *Session) {
	dir, err := o.h.shelfDir(r.URL.Query().Get("dir"))
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		jsonErr(w, 404, errors.New("folder not found"))
		return
	}
	name := cleanShareName(r.URL.Query().Get("name"))
	// Exports can be other formats (for example, a spreadsheet exported to PDF).
	// Imports always belong to this service.
	if r.URL.Query().Get("export") != "1" {
		if a := officeAppFor(name); a == nil || !o.accepts(a.ID) {
			jsonErr(w, 400, errors.New("unsupported document type"))
			return
		}
	}
	tmp, n, err := o.receive(dir, r)
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	defer os.Remove(tmp)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	var dest string
	for i := 1; i < 1000; i++ {
		dest = filepath.Join(dir, name)
		if err = os.Link(tmp, dest); err == nil || !errors.Is(err, os.ErrExist) {
			break
		}
		name = fmt.Sprintf("%s (%d)%s", base, i+1, ext)
	}
	if err != nil && !errors.Is(err, os.ErrExist) { // a share that can't hard-link: copy
		for i := 1; i < 1000; i++ {
			dest = filepath.Join(dir, name)
			f, e := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o664)
			if errors.Is(e, os.ErrExist) {
				name = fmt.Sprintf("%s (%d)%s", base, i+1, ext)
				continue
			}
			if e != nil {
				err = e
				break
			}
			_ = f.Close()
			err = copyOver(tmp, dest)
			break
		}
	}
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	_ = os.Chmod(dest, 0o664)
	_ = os.Chown(dest, o.h.cfg.PUID, o.h.cfg.PGID)
	fi, _ := os.Stat(dest)
	L.Infof(o.service, "saved a new file %s (%s)", o.rel(dest), bytesText(n))
	writeJSON(w, 200, map[string]any{"ok": true, "path": o.rel(dest), "name": name, "version": fileVersion(fi)})
}

// receive reads a request body into a temporary file in dir (same disk, so it can be linked).
func (o *Office) receive(dir string, r *http.Request) (string, int64, error) {
	if r.ContentLength > officeFileMax {
		return "", 0, errors.New("the file is larger than 512 MB")
	}
	f, err := os.CreateTemp(dir, ".office-save-*")
	if err != nil {
		return "", 0, err
	}
	n, err := io.Copy(f, io.LimitReader(r.Body, officeFileMax+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > officeFileMax {
		err = errors.New("the file is larger than 512 MB")
	}
	if err == nil && n == 0 {
		err = errors.New("nothing was received")
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", 0, err
	}
	return f.Name(), n, nil
}

// copyOver writes src's bytes into dst, keeping dst's owner and permissions.
func copyOver(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// ---------- earlier versions ----------

func (o *Office) versionsDir(p string) string {
	s := sha1.Sum([]byte(o.rel(p)))
	// Keep existing PDF history and backup paths intact.
	return filepath.Join(o.h.cfg.ConfigDir, "office", "versions", hex.EncodeToString(s[:10]))
}

func (o *Office) keepVersion(p string, fi os.FileInfo) {
	vd := o.versionsDir(p)
	if err := os.MkdirAll(vd, 0o700); err != nil {
		L.Warnf(o.service, "can't keep an earlier version of %s: %v", o.rel(p), err)
		return
	}
	_ = os.WriteFile(filepath.Join(vd, "path"), []byte(o.rel(p)), 0o600)
	dst := filepath.Join(vd, fi.ModTime().UTC().Format("20060102T150405.000000000")+filepath.Ext(p))
	in, err := os.Open(p)
	if err != nil {
		return
	}
	out, err := os.Create(dst)
	if err == nil {
		_, err = io.Copy(out, in)
		_ = out.Close()
	}
	in.Close()
	if err != nil {
		_ = os.Remove(dst)
		return
	}
	_ = os.Chtimes(dst, fi.ModTime(), fi.ModTime())
	vs := o.versionList(p)
	for i := officeVersions; i < len(vs); i++ {
		_ = os.Remove(filepath.Join(vd, vs[i].id))
	}
}

type officeVersion struct {
	id   string
	When time.Time `json:"when"`
	Size int64     `json:"size"`
}

func (o *Office) versionList(p string) []officeVersion {
	vd := o.versionsDir(p)
	des, _ := os.ReadDir(vd)
	out := []officeVersion{}
	for _, de := range des {
		if de.Name() == "path" || de.IsDir() {
			continue
		}
		if fi, err := de.Info(); err == nil {
			out = append(out, officeVersion{id: de.Name(), When: fi.ModTime(), Size: fi.Size()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id > out[j].id })
	return out
}

func (o *Office) apiVersions(w http.ResponseWriter, r *http.Request, _ *Session) {
	p, err := o.file(r.URL.Query().Get("path"))
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	list := []map[string]any{}
	for _, v := range o.versionList(p) {
		list = append(list, map[string]any{"id": v.id, "when": v.When, "size": v.Size})
	}
	writeJSON(w, 200, map[string]any{"versions": list})
}

var versionID = regexp.MustCompile(`^[0-9T.]+(\.[A-Za-z0-9]{1,8})?$`)

func (o *Office) versionPath(r *http.Request) (string, string, error) {
	p, err := o.file(r.URL.Query().Get("path"))
	if err != nil {
		return "", "", err
	}
	id := r.URL.Query().Get("id")
	if !versionID.MatchString(id) {
		return "", "", errors.New("no such version")
	}
	v := filepath.Join(o.versionsDir(p), id)
	if _, err := os.Stat(v); err != nil {
		return "", "", errors.New("no such version")
	}
	return p, v, nil
}

func (o *Office) apiVersionFile(w http.ResponseWriter, r *http.Request, _ *Session) {
	p, v, err := o.versionPath(r)
	if err != nil {
		jsonErr(w, 404, err)
		return
	}
	name := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)) + " (earlier version)" + filepath.Ext(p)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeFile(w, r, v)
}

// apiRestore puts an earlier version back; what is there now becomes a version itself.
func (o *Office) apiRestore(w http.ResponseWriter, r *http.Request, _ *Session) {
	p, v, err := o.versionPath(r)
	if err != nil {
		jsonErr(w, 404, err)
		return
	}
	fi, err := os.Stat(p)
	if err != nil {
		jsonErr(w, 404, errors.New("file not found"))
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".office-restore-*")
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	in, err := os.Open(v)
	if err == nil {
		_, err = io.Copy(tmp, in)
		in.Close()
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	o.keepVersion(p, fi)
	if err := copyOver(tmp.Name(), p); err != nil {
		jsonErr(w, 500, err)
		return
	}
	nfi, _ := os.Stat(p)
	L.Infof(o.service, "put back an earlier version of %s", o.rel(p))
	writeJSON(w, 200, map[string]any{"ok": true, "version": fileVersion(nfi)})
}

// ---------- who has a file open ----------

func (o *Office) apiLock(w http.ResponseWriter, r *http.Request, s *Session) {
	p, err := o.file(r.URL.Query().Get("path"))
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	tab := r.URL.Query().Get("tab")
	if len(tab) > 64 {
		tab = tab[:64]
	}
	key := s.ID + "/" + tab
	now := o.nowFunc()
	o.open.mu.Lock()
	defer o.open.mu.Unlock()
	m := o.open.locks[p]
	if m == nil {
		m = map[string]*officeLock{}
		o.open.locks[p] = m
	}
	for k, l := range m {
		if now.Sub(l.Seen) > officeLockAfter {
			delete(m, k)
		}
	}
	if l := m[key]; l != nil {
		l.Seen = now
	} else {
		m[key] = &officeLock{Session: key, Who: deviceName(r), Since: now, Seen: now}
	}
	others := []map[string]any{}
	for k, l := range m {
		if k != key {
			others = append(others, map[string]any{"who": l.Who, "since": l.Since})
		}
	}
	writeJSON(w, 200, map[string]any{"others": others})
}

func (o *Office) apiUnlock(w http.ResponseWriter, r *http.Request, s *Session) {
	p, err := o.file(r.URL.Query().Get("path"))
	if err == nil {
		o.open.mu.Lock()
		delete(o.open.locks[p], s.ID+"/"+r.URL.Query().Get("tab"))
		if len(o.open.locks[p]) == 0 {
			delete(o.open.locks, p)
		}
		o.open.mu.Unlock()
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
