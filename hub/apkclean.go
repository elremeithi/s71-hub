package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net/http"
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

// The app cleaner takes an Android app, says which trackers are in it, cuts them off and signs the
// result, so that it can be installed. The work on the app is done by a small Java program
// (apkclean/), which runs as the user the apps run as, on one app at a time, and never gets to see
// anything of the hub but the folder of that app. What it writes there is read as a stranger's.
//
// It's off until it's switched on under Settings, Services.
//
//	/config/apkclean/key.pem          what every cleaned app is signed with. Android lets a newer
//	                                  version replace an older one only when both have the same key.
//	/config/apkclean/apps.json        the apps, and what was found in them
//	/config/apkclean/lists/           the lists of trackers from the internet (apkclean_lists.go), and what the
//	                                  malware check looks with (apkmalware.go)
//	/config/apkclean/work/<id>/       one app: in.apk, scan.json, out.apk, …

const apkCleaner = "apkclean"

const (
	apkPiece    = 8 << 20
	apkMost     = 2 << 30            // the biggest app that's taken
	apkKeepFree = 1 << 30            // left free on the disk
	apkKeep     = 7 * 24 * time.Hour // how long an app's original stays, for another try
	apkMaxApps  = 100
	apkHeap     = 1536 // MB, for the biggest apps; a usual one needs a third of it
)

// ApkCleanState is what's kept in the hub's settings.
type ApkCleanState struct {
	On        bool `json:"on"`
	Every     int  `json:"every,omitempty"`     // days between two looks for newer lists; 0 is 1, -1 never
	NoMalware bool `json:"noMalware,omitempty"` // apps aren't checked for malware, and what that needs isn't kept
}

type apkApp struct {
	ID    string    `json:"id"`
	File  string    `json:"file"` // the name it had
	Size  int64     `json:"size"`
	By    string    `json:"by,omitempty"`
	At    time.Time `json:"at"`
	State string    `json:"state"` // uploading, scan, ready, clean, done, failed
	Error string    `json:"error,omitempty"`
	// Original says whether the file that was uploaded is still there.
	Original bool       `json:"original"`
	Scan     *apkScan   `json:"scan,omitempty"`
	Plan     *apkPlan   `json:"plan,omitempty"`
	Report   *apkReport `json:"report,omitempty"` // of the cleaned app that's there to download
	Cleaned  time.Time  `json:"cleaned,omitzero"`

	// the malware check (apkmalware.go)
	Study     *apkStudy `json:"study,omitempty"`
	Check     *apkCheck `json:"check,omitempty"`
	Unwatched bool      `json:"unwatched,omitempty"` // it isn't checked again, and its original goes after a week

	busy    sync.Mutex // one piece at a time
	percent int
	from    int // the part of the way that the program that runs now is: from, and how much
	span    int
	what    string
	stop    context.CancelFunc
}

type apkFound struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	By      string   `json:"by,omitempty"`
	Kind    string   `json:"kind"`
	Note    string   `json:"note,omitempty"`
	Off     bool     `json:"off,omitempty"` // not ticked by itself: the app may need it
	Classes int      `json:"classes"`
	Hosts   []string `json:"hosts,omitempty"`
}

type apkOther struct {
	Host   string `json:"host"`
	Listed bool   `json:"listed,omitempty"` // a public block list has it
}

type apkScan struct {
	Parts    int        `json:"parts"`
	Package  string     `json:"package"`
	Name     string     `json:"name"`
	Version  string     `json:"version"`
	Code     int64      `json:"code"`
	MinSdk   int        `json:"minSdk"`
	Target   int        `json:"targetSdk"`
	ABIs     []string   `json:"abis"`
	Icon     string     `json:"icon,omitempty"`
	Intact   bool       `json:"intact"`
	Signer   string     `json:"signer,omitempty"`
	Signs    []string   `json:"signs"`
	Trackers []apkFound `json:"trackers"`
	Others   []apkOther `json:"others"`
}

type apkPlan struct {
	Trackers []string `json:"trackers"`
	Hosts    []string `json:"hosts"`
}

type apkReport struct {
	Calls     int   `json:"calls"`
	Functions int   `json:"functions"`
	Addresses int   `json:"addresses"`
	Switches  int   `json:"switches"`
	Rights    int   `json:"rights"`
	Files     int   `json:"files"`
	Left      int   `json:"left"`
	Size      int64 `json:"size"`
}

// ApkClean is the app cleaner.
type ApkClean struct {
	h    *Hub
	dir  string
	tool []string // how the Java program is started
	kick chan struct{}

	mu    sync.Mutex
	apps  []*apkApp
	lists apkLists
	// one look for newer lists at a time
	looking sync.Mutex

	soon                chan struct{} // the lists are looked for now, not at the next turn
	fetching            map[int]context.CancelFunc
	clamming            sync.Mutex
	clamscan, freshclam string             // the virus scanner's programs, or nothing
	newerAt             time.Time          // when something the malware check looks with last changed
	stopAgain           context.CancelFunc // while the apps are checked again
	src                 apkSources
}

func newApkClean(h *Hub) *ApkClean {
	at := env("APKCLEAN_DIR", "/opt/s71/apkclean")
	c := &ApkClean{h: h, dir: filepath.Join(h.cfg.ConfigDir, apkCleaner), kick: make(chan struct{}, 1), soon: make(chan struct{}, 1), fetching: map[int]context.CancelFunc{}, src: apkPublic,
		tool: []string{filepath.Join(at, "java/bin/java"), "-Xmx" + strconv.Itoa(apkHeap) + "m", "-Xss4m", "-XX:+UseSerialGC", "-XX:ActiveProcessorCount=2", "-cp", filepath.Join(at, "lib/*"), "cleaner.Main"}}
	c.clamscan, _ = exec.LookPath("clamscan")
	c.freshclam, _ = exec.LookPath("freshclam")
	c.reload()
	return c
}

func (c *ApkClean) allowed() bool { return envOn(apkCleaner) }

// Enabled is off until it's switched on in the hub.
func (c *ApkClean) Enabled() bool { return c.allowed() && c.h.store.Get().ApkClean.On }

func (c *ApkClean) Switch(on bool) error {
	if err := c.h.store.Update(func(st *State) error { st.ApkClean.On = on; return nil }); err != nil {
		return err
	}
	if on {
		c.look()
	} else {
		c.halt()
		c.forgetMalware()
	}
	c.wake()
	return nil
}

// halt stops what's being done now. It goes on when the cleaner is switched on again.
func (c *ApkClean) halt() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.apps {
		if a.stop != nil {
			a.stop()
		}
	}
	if c.stopAgain != nil {
		c.stopAgain()
	}
}

// look has the lists fetched soon, if they're old or there are none.
func (c *ApkClean) look() {
	select {
	case c.soon <- struct{}{}:
	default:
	}
}

func (c *ApkClean) wake() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

func (c *ApkClean) work(id string) string { return filepath.Join(c.dir, "work", id) }

// ---------- what's kept ----------

var reApkID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// reload reads the apps and the lists, at the start and after a restore.
func (c *ApkClean) reload() {
	var apps []*apkApp
	if b, err := os.ReadFile(filepath.Join(c.dir, "apps.json")); err == nil {
		if err := json.Unmarshal(b, &apps); err != nil {
			L.Warnf(apkCleaner, "the list of apps can't be read, so it starts empty: %v", err)
			apps = nil
		}
	}
	have := func(a *apkApp, name string) bool {
		fi, err := os.Lstat(filepath.Join(c.work(a.ID), name))
		return err == nil && fi.Mode().IsRegular()
	}
	apps = slices.DeleteFunc(apps, func(a *apkApp) bool {
		if a == nil || !reApkID.MatchString(a.ID) {
			return true
		}
		if a.State == "uploading" {
			return !have(a, "in.apk")
		}
		a.Original = a.Original && have(a, "in.apk")
		if !have(a, "out.apk") {
			a.Report = nil
		}
		if (a.State == "scan" || a.State == "clean") && !a.Original {
			a.State = "failed"
		}
		if a.State == "done" && a.Report == nil {
			a.State = "ready"
		}
		return !a.Original && a.Report == nil // nothing left of it, such as after a restore
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.apps {
		if a.stop != nil {
			a.stop()
		}
	}
	c.apps = apps
	c.lists = c.loadLists()
	c.newerAt = c.lists.Last
}

// save keeps the list of apps. c.mu is held.
func (c *ApkClean) save() error {
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(c.dir, "apps.json"), mustJSON(c.apps), 0o600)
}

func (c *ApkClean) find(id string) *apkApp {
	for _, a := range c.apps {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// folder makes the folder of an app, for the user the apps run as.
func (c *ApkClean) folder(id string) error {
	if err := os.MkdirAll(filepath.Join(c.dir, "work"), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(c.work(id), 0o700); err != nil {
		return err
	}
	return c.give(c.work(id))
}

func (c *ApkClean) give(path string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	return os.Lchown(path, c.h.cfg.PUID, c.h.cfg.PGID)
}

// put writes a file into an app's folder. The folder belongs to the user the apps run as, so a link
// may wait there under that name: it's taken away first, and never followed out of the folder.
func (c *ApkClean) put(root *os.Root, name string, data []byte) error {
	if err := root.RemoveAll(name); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if os.Geteuid() == 0 && err == nil {
		err = f.Chown(c.h.cfg.PUID, c.h.cfg.PGID)
	}
	return cmp.Or(err, f.Close())
}

// apkRead reads what the Java program wrote, up to 16 MB.
func apkRead(root *os.Root, name string) ([]byte, error) {
	f, err := apkOpen(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 16<<20+1))
	if err == nil && len(b) > 16<<20 {
		err = errors.New(name + " is too big")
	}
	return b, err
}

// apkOpen opens a plain file of an app's folder, and nothing else that may be there under its name.
func apkOpen(root *os.Root, name string) (*os.File, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, cmp.Or(err, errors.New(name+" isn't a file"))
	}
	return f, nil
}

func (c *ApkClean) free() int64 {
	var st syscall.Statfs_t
	dir := c.dir
	if _, err := os.Stat(dir); err != nil {
		dir = c.h.cfg.ConfigDir
	}
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0
	}
	return int64(st.Bavail)*int64(st.Bsize) - apkKeepFree
}

// key is what the cleaned apps are signed with: made once, and in RaidPilot's backup.
func (c *ApkClean) key() ([]byte, error) {
	p := filepath.Join(c.dir, "key.pem")
	b, err := os.ReadFile(p)
	if err == nil {
		if k, rest := pem.Decode(b); k == nil || k.Type != "PRIVATE KEY" || !bytes.Contains(rest, []byte("BEGIN CERTIFICATE")) {
			return nil, fmt.Errorf("the key for cleaned apps is damaged (%s): put it back from a backup of RaidPilot. With a new key, the cleaned apps on your phone have to be uninstalled before a newer one goes on", p)
		}
		return b, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "RaidPilot app cleaner"}, NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(40, 0, 0), SignatureAlgorithm: x509.SHA256WithRSA}
	crt, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	b = append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: crt})...)
	if err := writeFileAtomic(p, b, 0o600); err != nil {
		return nil, err
	}
	L.Infof(apkCleaner, "made the key that cleaned apps are signed with")
	return b, nil
}

// ---------- the work ----------

// Run does the waiting apps one after the other, looks for newer lists, and tidies up.
func (c *ApkClean) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	c.wake()
	go func() {
		for wait := 2 * time.Minute; ; wait = 20 * time.Minute {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			case <-c.soon:
			}
			c.mu.Lock()
			due := c.lists.Last.IsZero() || c.lists.due(c.h.store.Get().ApkClean.Every, time.Now())
			c.mu.Unlock()
			if c.Enabled() && due {
				c.clamLook(ctx)
				c.Look(ctx)
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.tidy(time.Now())
		case <-c.kick:
		}
		for ctx.Err() == nil && c.Enabled() && (c.h.panic == nil || !c.h.panic.Locked()) {
			if !c.next(ctx) && (c.again(ctx) || !c.waiting()) {
				break
			}
		}
	}
}

// next does the app that waits the longest, and says whether there was one.
func (c *ApkClean) next(ctx context.Context) bool {
	c.mu.Lock()
	var a *apkApp
	for _, x := range c.apps {
		if x.State == "scan" || x.State == "clean" {
			a = x
			break
		}
	}
	if a == nil {
		c.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Minute)
	defer cancel()
	a.stop, a.percent, a.from, a.span, a.what = cancel, 0, 0, 100, "Starting"
	state := a.State
	c.mu.Unlock()

	var err error
	if state == "scan" {
		c.stage(a, 0, 40, "Starting")
		err = c.scan(ctx, a)
		if ctx.Err() == nil && c.Malware() {
			c.stage(a, 40, 20, "Studying it")
			if e := c.check(ctx, a, err); e != nil && err == nil {
				err = e
			}
		}
	} else {
		err = c.clean(ctx, a)
	}
	late := errors.Is(ctx.Err(), context.DeadlineExceeded)

	c.mu.Lock()
	defer c.mu.Unlock()
	a.stop = nil
	if c.find(a.ID) != a { // deleted meanwhile
		_ = os.RemoveAll(c.work(a.ID))
		return true
	}
	if ctx.Err() != nil && !late {
		return false // switched off, or the hub stops: it starts again later
	}
	switch {
	case err == nil && state == "scan":
		a.State = "ready"
	case err == nil:
		a.State, a.Cleaned = "done", time.Now()
	default:
		a.State, a.Error = "failed", err.Error()
		if late {
			a.Error = "this took too long, so it was stopped"
		}
		L.Warnf(apkCleaner, "%s: %s", cmp.Or(a.title(), a.File), a.Error)
	}
	if err := c.save(); err != nil {
		L.Warnf(apkCleaner, "keeping the list of apps: %v", err)
	}
	return true
}

func (a *apkApp) title() string {
	if a.Scan == nil {
		return ""
	}
	return strings.TrimSpace(a.Scan.Name + " " + a.Scan.Version)
}

var errApkTool = errors.New("the app cleaner stopped with an error of its own. The app may be built in a way it doesn't know: what it said is in the Logs")

// run starts the Java program and follows what it says.
func (c *ApkClean) run(ctx context.Context, a *apkApp, stdin []byte, args ...string) error {
	if _, err := os.Stat(c.tool[0]); err != nil {
		return errors.New("the app cleaner isn't in this image of RaidPilot: update the container")
	}
	if free := apkMemory(); free > 0 && free < 1<<30 {
		return fmt.Errorf("the server has only %s of memory free, and this needs 1GB: try again later", sizeText(free))
	}
	full := slices.Concat(c.tool, args)
	if n, err := exec.LookPath("nice"); err == nil {
		full = slices.Concat([]string{n, "-n", "10"}, full) // the server's own work comes first
	}
	// no file of it may grow beyond 4 GB, whatever the app says about itself
	full = slices.Concat([]string{"/bin/sh", "-c", `ulimit -f 8388608; exec "$@"`, "apkclean"}, full)
	cmd := exec.Command(full[0], full[1:]...)
	dir := c.work(a.ID)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir, "LANG=C.UTF-8", "LC_ALL=C.UTF-8"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if os.Geteuid() == 0 {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(c.h.cfg.PUID), Gid: uint32(c.h.cfg.PGID)}
	}
	cmd.Stdin = bytes.NewReader(stdin)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	said := &tailBuffer{max: 4000}
	cmd.Stderr = said
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		case <-done:
		}
	}()
	sorry := ""
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		switch ln := lines.Text(); {
		case strings.HasPrefix(ln, "P "):
			n, what, _ := strings.Cut(ln[2:], " ")
			if p, err := strconv.Atoi(n); err == nil {
				c.mu.Lock()
				a.percent, a.what = min(max(a.from+p*a.span/100, a.percent), 100), apkLine(what, 80)
				c.mu.Unlock()
			}
		case strings.HasPrefix(ln, "E "):
			sorry = apkLine(ln[2:], 300)
		}
	}
	_, _ = io.Copy(io.Discard, out) // a line that was too long
	err = cmd.Wait()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case sorry != "":
		return errors.New(sorry)
	case err != nil:
		L.Warnf(apkCleaner, "%s: %v\n%s", a.File, err, said.String())
		return errApkTool
	}
	return nil
}

// tailBuffer keeps the start of what's written to it.
type tailBuffer struct {
	bytes.Buffer
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	if left := b.max - b.Len(); left > 0 {
		b.Buffer.Write(p[:min(left, len(p))])
	}
	return len(p), nil
}

// apkLine makes a text of the Java program fit for a page: one line, without anything invisible.
func apkLine(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if hidden(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if r := []rune(strings.TrimSpace(s)); len(r) > most {
		return string(r[:most]) + "…"
	}
	return strings.TrimSpace(s)
}

func apkMemory() int64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for ln := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(ln, "MemAvailable:"); ok {
			n, _ := strconv.ParseInt(strings.Fields(v + " 0")[0], 10, 64)
			return n << 10
		}
	}
	return 0
}

// apkLeave takes everything out of an app's folder but these files.
func apkLeave(root *os.Root, keep ...string) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	names, err := d.Readdirnames(-1)
	_ = d.Close()
	for _, n := range names {
		if !slices.Contains(keep, n) {
			err = cmp.Or(err, root.RemoveAll(n))
		}
	}
	return err
}

var (
	reApkPackage = regexp.MustCompile(`^[A-Za-z]\w*(\.[A-Za-z]\w*)*$`)
	reApkIcon    = regexp.MustCompile(`^icon\.(png|webp|jpg)$`)
	reApkSign    = regexp.MustCompile(`^[a-z]{2,20}$`)
	reApkABI     = regexp.MustCompile(`^[a-z0-9_-]{2,20}$`)
)

func (c *ApkClean) scan(ctx context.Context, a *apkApp) error {
	root, err := os.OpenRoot(c.work(a.ID))
	if err != nil {
		return err
	}
	defer root.Close()
	if err := apkLeave(root, "in.apk"); err != nil {
		return err
	}
	list := c.trackers()
	if err := c.put(root, "list.json", mustJSON(list)); err != nil {
		return err
	}
	if err := c.run(ctx, a, nil, "scan", "list.json", "in.apk", "."); err != nil {
		return err
	}
	b, err := apkRead(root, "scan.json")
	if err != nil {
		return err
	}
	var raw struct {
		apkScan
		Trackers []struct {
			ID      string   `json:"id"`
			Classes int      `json:"classes"`
			Hosts   []string `json:"hosts"`
		} `json:"trackers"`
		Others []string `json:"others"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	s := raw.apkScan
	if !reApkPackage.MatchString(s.Package) || len(s.Package) > 255 {
		return errors.New("this app has a name that Android doesn't take")
	}
	s.Name, s.Version, s.Signer = cmp.Or(apkLine(s.Name, 80), s.Package), apkLine(s.Version, 40), apkLine(s.Signer, 64)
	if !reApkIcon.MatchString(s.Icon) {
		s.Icon = ""
	}
	s.Signs = slices.DeleteFunc(s.Signs, func(x string) bool { return !reApkSign.MatchString(x) })
	s.ABIs = slices.DeleteFunc(s.ABIs, func(x string) bool { return !reApkABI.MatchString(x) })
	s.Trackers, s.Others = []apkFound{}, []apkOther{}
	byID := map[string]apkTracker{}
	for _, t := range list {
		byID[t.ID] = t
	}
	for _, x := range raw.Trackers {
		if t, ok := byID[x.ID]; ok {
			hosts := slices.DeleteFunc(x.Hosts, func(h string) bool { return !reApkHost.MatchString(h) })
			s.Trackers = append(s.Trackers, apkFound{ID: t.ID, Name: t.Name, By: t.By, Kind: t.Kind, Note: t.Note, Off: t.Off, Classes: x.Classes, Hosts: hosts[:min(len(hosts), 50)]})
		}
	}
	hosts := slices.DeleteFunc(raw.Others, func(h string) bool { return !reApkHost.MatchString(h) })
	listed := c.blocked(hosts)
	for _, h := range hosts {
		s.Others = append(s.Others, apkOther{Host: h, Listed: listed[h]})
	}
	c.mu.Lock()
	a.Scan, a.Plan, a.Error = &s, nil, ""
	c.mu.Unlock()
	L.Infof(apkCleaner, "looked through %s: %d trackers", a.title(), len(s.Trackers))
	return nil
}

func (c *ApkClean) clean(ctx context.Context, a *apkApp) error {
	key, err := c.key()
	if err != nil {
		return err
	}
	if need := 3*a.Size + 200<<20; c.free() < need {
		return fmt.Errorf("there isn't room for it: about %s is needed for the work, and %s is free (1 GB is always kept free)", sizeText(need), sizeText(max(0, c.free())))
	}
	root, err := os.OpenRoot(c.work(a.ID))
	if err != nil {
		return err
	}
	defer root.Close()
	icon := cmp.Or(a.Scan.Icon, "in.apk")
	if err := apkLeave(root, "in.apk", "whole.apk", "scan.json", "list.json", "out.apk", icon); err != nil {
		return err
	}
	if err := c.put(root, "plan.json", mustJSON(a.Plan)); err != nil {
		return err
	}
	if err := c.run(ctx, a, key, "clean", "list.json", "in.apk", ".", "plan.json", "new.apk"); err != nil {
		return err
	}
	b, err := apkRead(root, "report.json")
	if err != nil {
		return err
	}
	var r apkReport
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	f, err := apkOpen(root, "new.apk")
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	_ = f.Close()
	if err != nil {
		return err
	}
	r.Size = fi.Size()
	if r.Left > 0 {
		L.Warnf(apkCleaner, "%s: %d places still reach a tracker", a.title(), r.Left)
	}
	if err := root.Rename("new.apk", "out.apk"); err != nil {
		return err
	}
	_ = apkLeave(root, "in.apk", "whole.apk", "scan.json", "list.json", "out.apk", icon)
	c.mu.Lock()
	a.Report, a.Error = &r, ""
	c.mu.Unlock()
	L.Infof(apkCleaner, "cleaned %s: %d trackers cut (%d calls, %d addresses)", a.title(), len(a.Plan.Trackers), r.Calls, r.Addresses)
	return nil
}

// tidy deletes the originals after a week, with everything of an app that was never cleaned, and
// uploads that nobody goes on with.
func (c *ApkClean) tidy(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	changed, watched := false, c.watched()
	c.apps = slices.DeleteFunc(c.apps, func(a *apkApp) bool {
		last := a.At
		if a.Cleaned.After(last) {
			last = a.Cleaned
		}
		old := now.Sub(last)
		if watched[a] || a.stop != nil || a.State == "scan" || a.State == "clean" || old < apkKeep && (a.State != "uploading" || old < 24*time.Hour) {
			return false
		}
		if a.Report == nil {
			_ = os.RemoveAll(c.work(a.ID))
			changed = true
			return true
		}
		if a.Original {
			a.Original, changed = false, true
			for _, n := range []string{"in.apk", "whole.apk", "list.json"} {
				_ = os.Remove(filepath.Join(c.work(a.ID), n))
			}
		}
		return false
	})
	if changed {
		if err := c.save(); err != nil {
			L.Warnf(apkCleaner, "keeping the list of apps: %v", err)
		}
	}
}

// ---------- the page ----------

// Signs of an app that can't work any more once it's changed: it isn't cleaned, whoever asks.
var apkBlocks = map[string]string{
	"pairip": "This app has a protection of Google Play that stops it as soon as anything in it is changed. A cleaned one wouldn't start",
	"locked": "The code of this app is locked away, so that nobody can read it. Its trackers can't be cut, and a changed one wouldn't start",
	"part":   "This file is only a part of the app. Upload the whole app: a file that ends in .apks, .xapk or .apkm, or an .apk that says “universal”",
}

type apkView struct {
	*apkApp
	Percent int    `json:"percent"`
	What    string `json:"what,omitempty"`
	Offset  int64  `json:"offset,omitempty"`
	Block   string `json:"block,omitempty"`
	Icon    string `json:"icon,omitempty"`
	Until   string `json:"until,omitempty"` // when the original goes
	Watched bool   `json:"watched,omitempty"`
}

func (c *ApkClean) view() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	out, watched := []apkView{}, c.watched()
	for _, a := range slices.Backward(c.apps) {
		cp := &apkApp{ID: a.ID, File: a.File, Size: a.Size, By: a.By, At: a.At, State: a.State, Error: a.Error, Original: a.Original, Scan: a.Scan, Plan: a.Plan, Report: a.Report, Cleaned: a.Cleaned, Check: a.Check, Unwatched: a.Unwatched}
		v := apkView{apkApp: cp, Percent: a.percent, What: a.what}
		if a.State == "uploading" {
			v.Offset = c.offset(a)
		}
		if a.State != "scan" && a.State != "clean" {
			v.Percent, v.What = 0, ""
		}
		if a.Scan != nil {
			for _, s := range a.Scan.Signs {
				v.Block = cmp.Or(v.Block, apkBlocks[s])
			}
			if a.Scan.Icon != "" {
				v.Icon = "/api/apkclean/apps/" + a.ID + "/icon"
			}
		}
		v.Watched = watched[a]
		if a.Original && a.State != "uploading" && !v.Watched {
			last := a.At
			if a.Cleaned.After(last) {
				last = a.Cleaned
			}
			v.Until = last.Add(apkKeep).Format(time.RFC3339)
		}
		out = append(out, v)
	}
	_, err := os.Stat(c.tool[0])
	day := ""
	if made, _ := c.clamMade(); !made.IsZero() {
		day = made.Format(time.RFC3339)
	}
	return map[string]any{"apps": out, "lists": c.lists.view(c.h.store.Get().ApkClean.Every, time.Now()), "piece": apkPiece, "most": int64(apkMost), "free": max(0, c.free()), "ready": err == nil, "malware": c.Malware(),
		"clam": map[string]any{"here": c.clamscan != "", "made": day, "error": c.lists.Clam.Error}, "checking": c.stopAgain != nil}
}

func (c *ApkClean) offset(a *apkApp) int64 {
	if fi, err := os.Lstat(filepath.Join(c.work(a.ID), "in.apk")); err == nil {
		return fi.Size()
	}
	return 0
}

var (
	errAppApk   = errors.New("the app cleaner works on RaidPilot's web page only, not from an app")
	errApkOff   = errors.New("the app cleaner is off: switch it on first, under Settings, Services")
	errApkGone  = errors.New("this app isn't there any more: upload it again")
	errApkBusy  = errors.New("it's being worked on: wait until that's done")
	reApkUpload = regexp.MustCompile(`(?i)\.(apk|apks|xapk|apkm|zip)$`)
)

func (c *ApkClean) routes(mux *http.ServeMux) {
	raw := func(pattern string, fn func(w http.ResponseWriter, r *http.Request, s *Session) error) {
		mux.HandleFunc(pattern, c.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if s.App {
				jsonErr(w, http.StatusForbidden, errAppApk)
				return
			}
			if !c.Enabled() {
				jsonErr(w, http.StatusConflict, errApkOff)
				return
			}
			if err := fn(w, r, s); err != nil {
				code := http.StatusBadRequest
				if e, ok := errors.AsType[codeErr](err); ok {
					code = e.code
				}
				jsonErr(w, code, err)
			}
		}))
	}
	// an app of the list, for as long as nothing else changes it
	app := func(r *http.Request, fn func(a *apkApp) error) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		a := c.find(r.PathValue("id"))
		if a == nil {
			return codeErr{404, errApkGone}
		}
		return fn(a)
	}

	raw("GET /api/apkclean", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		writeJSON(w, 200, c.view())
		return nil
	})
	raw("PUT /api/apkclean/settings", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct {
			Every   int   `json:"every"`
			Malware *bool `json:"malware"`
		}
		if readJSON(r, &in) != nil || in.Malware == nil && !slices.Contains([]int{-1, 1, 7, 30}, in.Every) {
			return errBadRequest
		}
		if in.Malware != nil {
			if err := c.SwitchMalware(*in.Malware); err != nil {
				return codeErr{500, err}
			}
		} else if err := c.h.store.Update(func(st *State) error { st.ApkClean.Every = in.Every; return nil }); err != nil {
			return codeErr{500, err}
		}
		writeJSON(w, 200, c.view())
		return nil
	})
	raw("POST /api/apkclean/check", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		go func(ctx context.Context) { c.clamLook(ctx); c.wake() }(context.WithoutCancel(r.Context())) // the first time that's a few hundred megabytes
		c.Look(ctx)
		writeJSON(w, 200, c.view())
		return nil
	})

	// an upload: it starts with the name and the size, and the pieces follow
	raw("POST /api/apkclean/uploads", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		}
		if readJSON(r, &in) != nil {
			return errBadRequest
		}
		name, err := checkFileName(in.Name)
		if err != nil {
			return err
		}
		switch {
		case !reApkUpload.MatchString(name):
			return errors.New("this isn't an Android app: its name should end in .apk, .apks, .xapk or .apkm")
		case in.Size <= 0:
			return errors.New("the file is empty")
		case in.Size > apkMost:
			return fmt.Errorf("this is too big: apps of up to %s can be cleaned", sizeText(apkMost))
		}
		a, err := c.start(name, in.Size, who(s))
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]any{"id": a.ID, "offset": 0, "piece": apkPiece})
		return nil
	})
	raw("GET /api/apkclean/uploads/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		return app(r, func(a *apkApp) error {
			if a.State != "uploading" {
				return codeErr{404, errApkGone}
			}
			writeJSON(w, 200, map[string]any{"offset": c.offset(a), "size": a.Size})
			return nil
		})
	})
	// one piece: ?offset= says where it goes, which must be where the file ends now
	raw("PUT /api/apkclean/uploads/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var a *apkApp
		if err := app(r, func(x *apkApp) error {
			if x.State != "uploading" {
				return codeErr{404, errApkGone}
			}
			a = x
			return nil
		}); err != nil {
			return err
		}
		if !a.busy.TryLock() {
			return codeErr{409, errors.New("another piece of this file is still arriving")}
		}
		defer a.busy.Unlock()
		root, err := os.OpenRoot(c.work(a.ID))
		if err != nil {
			return codeErr{404, errApkGone}
		}
		defer root.Close()
		f, err := root.OpenFile("in.apk", os.O_WRONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return codeErr{500, err}
		}
		defer f.Close()
		at, err := f.Seek(0, io.SeekEnd)
		if err != nil {
			return codeErr{500, err}
		}
		if off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64); err != nil || off != at {
			writeJSON(w, 409, map[string]any{"error": "this piece doesn't follow the last one", "offset": at})
			return nil
		}
		n, err := takePiece(r, f, filepath.Join(root.Name(), "in.apk"), at, a.Size)
		if at+n > a.Size {
			_ = f.Truncate(at)
			return errors.New("this is more than the file was said to be: it changed meanwhile, or it's another one")
		}
		if err != nil { // what arrived stays: the page asks how far it got and goes on
			if c.free()+apkKeepFree < 16<<20 {
				return codeErr{507, errors.New("the disk is full")}
			}
			return fmt.Errorf("the upload stopped: %w", err)
		}
		if at+n < a.Size {
			writeJSON(w, 200, map[string]any{"offset": at + n})
			return nil
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.find(a.ID) != a {
			return codeErr{404, errApkGone}
		}
		a.State, a.At, a.Original = "scan", time.Now(), true
		if err := c.save(); err != nil {
			return codeErr{500, err}
		}
		L.Infof(apkCleaner, "%s uploaded %s (%s)", who(s), a.File, sizeText(a.Size))
		c.wake()
		writeJSON(w, 200, map[string]any{"offset": a.Size, "done": true})
		return nil
	})

	raw("POST /api/apkclean/apps/{id}/scan", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		if err := app(r, func(a *apkApp) error {
			switch {
			case a.State == "uploading" || a.State == "scan" || a.State == "clean":
				return codeErr{409, errApkBusy}
			case !a.Original:
				return codeErr{409, errApkGone}
			case a.Report != nil: // the cleaned one stays until there's another
				return codeErr{409, errors.New("this app is cleaned already: upload it again to look through it once more")}
			}
			a.State, a.Error = "scan", ""
			return c.save()
		}); err != nil {
			return err
		}
		c.wake()
		writeJSON(w, 200, c.view())
		return nil
	})
	raw("POST /api/apkclean/apps/{id}/clean", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct {
			apkPlan
			Sure bool `json:"sure"`
		}
		if readJSON(r, &in) != nil {
			return errBadRequest
		}
		if err := app(r, func(a *apkApp) error {
			switch {
			case a.State == "uploading" || a.State == "scan" || a.State == "clean":
				return codeErr{409, errApkBusy}
			case !a.Original:
				return codeErr{409, errors.New("the original was deleted after a week: upload the app again")}
			case a.Scan == nil:
				return codeErr{409, errors.New("this app hasn't been looked through")}
			}
			for _, x := range a.Scan.Signs {
				if why := apkBlocks[x]; why != "" {
					return codeErr{409, errors.New(why)}
				}
			}
			if slices.Contains(a.Scan.Signs, "secure") && !in.Sure {
				return codeErr{409, errors.New("this looks like an app for money or passwords: tick that you want it all the same")}
			}
			p := &apkPlan{Trackers: []string{}, Hosts: []string{}}
			for _, t := range a.Scan.Trackers {
				if slices.Contains(in.Trackers, t.ID) {
					p.Trackers = append(p.Trackers, t.ID)
				}
			}
			for _, o := range a.Scan.Others {
				if slices.Contains(in.Hosts, o.Host) {
					p.Hosts = append(p.Hosts, o.Host)
				}
			}
			if len(p.Trackers)+len(p.Hosts) == 0 {
				return errors.New("tick at least one thing to cut")
			}
			a.Plan, a.State, a.Error = p, "clean", ""
			return c.save()
		}); err != nil {
			return err
		}
		c.wake()
		writeJSON(w, 200, c.view())
		return nil
	})
	raw("PUT /api/apkclean/apps/{id}/watch", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		var in struct {
			On bool `json:"on"`
		}
		if readJSON(r, &in) != nil {
			return errBadRequest
		}
		if err := app(r, func(a *apkApp) error {
			if in.On && !a.Original {
				return codeErr{409, errApkGone}
			}
			a.Unwatched = !in.On
			if !in.On { // a week from now
				a.At = time.Now()
			}
			return c.save()
		}); err != nil {
			return err
		}
		writeJSON(w, 200, c.view())
		return nil
	})
	raw("GET /api/apkclean/apps/{id}/icon", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		return c.send(w, r, func(a *apkApp) (string, string, string) {
			if a.Scan == nil || a.Scan.Icon == "" {
				return "", "", ""
			}
			return a.Scan.Icon, map[string]string{".png": "image/png", ".webp": "image/webp", ".jpg": "image/jpeg"}[filepath.Ext(a.Scan.Icon)], ""
		})
	})
	raw("GET /api/apkclean/apps/{id}/file", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		return c.send(w, r, func(a *apkApp) (string, string, string) {
			if a.Report == nil {
				return "", "", ""
			}
			name := strings.TrimSpace(reNotInFile.ReplaceAllString(cmp.Or(a.title(), a.Scan.Package), " "))
			return "out.apk", "application/vnd.android.package-archive", name + " cleaned.apk"
		})
	})
	raw("DELETE /api/apkclean/apps/{id}", func(w http.ResponseWriter, r *http.Request, s *Session) error {
		if err := app(r, func(a *apkApp) error {
			if a.stop != nil {
				a.stop() // next() takes the folder away once the program is gone
			} else if err := os.RemoveAll(c.work(a.ID)); err != nil {
				return codeErr{500, err}
			}
			c.apps = slices.DeleteFunc(c.apps, func(x *apkApp) bool { return x == a })
			L.Infof(apkCleaner, "%s deleted %s", who(s), cmp.Or(a.title(), a.File))
			return c.save()
		}); err != nil {
			return err
		}
		writeJSON(w, 200, c.view())
		return nil
	})
}

// start makes room for an app that's about to arrive.
func (c *ApkClean) start(name string, size int64, by string) (*apkApp, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.apps) >= apkMaxApps {
		return nil, codeErr{409, fmt.Errorf("there are %d apps here: delete some first", apkMaxApps)}
	}
	// the work needs room too: the file itself, a joined one, and the cleaned one
	if room := c.free(); size*3 > room {
		return nil, codeErr{507, fmt.Errorf("there isn't room for it: %s is needed for the work and %s is free (1 GB is always kept free)", sizeText(size*3), sizeText(max(0, room)))}
	}
	a := &apkApp{ID: randHex(8), File: name, Size: size, By: by, At: time.Now(), State: "uploading"}
	if err := c.folder(a.ID); err != nil {
		return nil, codeErr{500, err}
	}
	root, err := os.OpenRoot(c.work(a.ID))
	if err != nil {
		return nil, codeErr{500, err}
	}
	defer root.Close()
	if err := c.put(root, "in.apk", nil); err != nil {
		return nil, codeErr{500, err}
	}
	c.apps = append(c.apps, a)
	if err := c.save(); err != nil {
		return nil, codeErr{500, err}
	}
	return a, nil
}

// take gets an app from the backup of the phones' apps (phoneapps.go), and starts looking through it.
func (c *ApkClean) take(name, by string, size int64, write func(io.Writer) error) (string, error) {
	if size > apkMost {
		return "", fmt.Errorf("this is too big: apps of up to %s can be cleaned", sizeText(apkMost))
	}
	a, err := c.start(name, size, by)
	if err != nil {
		return "", err
	}
	a.busy.Lock()
	defer a.busy.Unlock()
	err = func() error {
		root, err := os.OpenRoot(c.work(a.ID))
		if err != nil {
			return err
		}
		defer root.Close()
		f, err := root.OpenFile("in.apk", os.O_WRONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		if err := write(f); err != nil {
			_ = f.Close()
			return err
		}
		fi, err := f.Stat()
		if err == nil {
			size = fi.Size()
		}
		return cmp.Or(err, f.Close())
	}()
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil && c.find(a.ID) != a {
		err = errApkGone
	}
	if err != nil {
		_ = os.RemoveAll(c.work(a.ID))
		c.apps = slices.DeleteFunc(c.apps, func(x *apkApp) bool { return x == a })
		return "", cmp.Or(err, c.save())
	}
	a.Size, a.State, a.At, a.Original = size, "scan", time.Now(), true
	L.Infof(apkCleaner, "%s passed %s (%s) on from the phones' apps", by, a.File, sizeText(a.Size))
	c.wake()
	return a.ID, c.save()
}

// send hands out a file of an app: what gives its name, its type and the name to save it under.
func (c *ApkClean) send(w http.ResponseWriter, r *http.Request, what func(a *apkApp) (file, kind, as string)) error {
	c.mu.Lock()
	a := c.find(r.PathValue("id"))
	var file, kind, as string
	var at time.Time
	if a != nil {
		file, kind, as = what(a)
		at = a.At
		if a.Cleaned.After(at) {
			at = a.Cleaned
		}
	}
	c.mu.Unlock()
	if file == "" {
		return codeErr{404, errApkGone}
	}
	root, err := os.OpenRoot(c.work(a.ID))
	if err != nil {
		return codeErr{404, errApkGone}
	}
	defer root.Close()
	f, err := apkOpen(root, file)
	if err != nil {
		return codeErr{404, errApkGone}
	}
	defer f.Close()
	hd := w.Header()
	hd.Set("Content-Type", kind)
	hd.Set("Cache-Control", "private, no-cache")
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if as != "" {
		hd.Set("Content-Disposition", cmp.Or(mime.FormatMediaType("attachment", map[string]string{"filename": as}), "attachment"))
	}
	http.ServeContent(w, r, "", at, f)
	return nil
}
