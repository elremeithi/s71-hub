package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The container's users. The browser and its screen each get one of their own per session, so
// that sessions can't reach each other, and so that everything a session made can be found by
// its owner and removed. They are in the image's /etc/passwd (Dockerfile).
const (
	uidWeb     = 7100 // the web page (web.go); its group may talk to root's socket, and it's in each screen's
	uidEgress  = 7101 // the way out (egress.go); its group, the browsers', may use it
	uidScreen  = 7110 // + slot: Xpra and the X server, each with its own group; 7110 is a group of them all
	uidBrowser = 7120 // + slot
	maxSlots   = 4
)

const (
	runDir       = "/run/s71"
	superSocket  = runDir + "/super/super.sock"
	egressSocket = runDir + "/net/out.sock"
	sessionRoot  = "/session"        // in memory (tmpfs): a session's profile and downloads
	downloadDir  = "/keep/downloads" // /keep is closed to the browsers' users
	xpraDir      = "/opt/xpra"
	self         = "/opt/s71/browser"
)

var firefox = cmp.Or(os.Getenv("IB_FIREFOX"), "/usr/lib/firefox-esr/firefox-esr")

// slotDir is a session's folder. It is root's, so the browser can't put something else in the
// place of the folders inside.
func slotDir(slot int) string       { return filepath.Join(sessionRoot, strconv.Itoa(slot)) }
func screenSocket(slot int) string  { return filepath.Join(slotDir(slot), "screen", "xpra.sock") }
func displayNumber(slot int) string { return ":" + strconv.Itoa(70+slot) }

// session is one throwaway browser, as the web process sees it.
type session struct {
	ID        string    `json:"id"`
	Slot      int       `json:"slot"`
	Created   time.Time `json:"created"`
	Ready     bool      `json:"ready"`
	Mobile    bool      `json:"mobile,omitempty"` // it shows pages as a phone does
	Downloads []string  `json:"downloads"`        // names in the downloads folder
	Problem   string    `json:"problem,omitempty"`

	done   chan struct{} // closed when it's gone
	stop   chan struct{} // closed to end it
	ending bool
}

// supervisor is the container's only root process: it starts sessions, ends them and wipes them.
// The web process asks it over a socket of its own, with one line of JSON per request.
type supervisor struct {
	mu       sync.Mutex
	sessions map[int]*session
	max      int
	version  string // Firefox's
	keep     *keeper
	fatal    func(error) // when a session can't be wiped
}

type request struct {
	Op  string `json:"op"` // open, close or list
	URL string `json:"url,omitempty"`
	ID  string `json:"id,omitempty"`

	Mobile bool `json:"mobile,omitempty"`
}

type answer struct {
	Error    string    `json:"error,omitempty"`
	Full     bool      `json:"full,omitempty"` // the error is that no more fit
	Sessions []session `json:"sessions"`
	ID       string    `json:"id,omitempty"`
}

// webLink checks a link from outside: http and https only, and without a name and password in it.
func webLink(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil // a blank page
	}
	if !strings.Contains(s, "://") && !strings.HasPrefix(strings.ToLower(s), "javascript:") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || len(s) > 8000 ||
		strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return "", errors.New("only http and https links can be opened")
	}
	if u.User != nil {
		return "", errors.New("this link has a name or password in front of the @, which hides where it really goes: it goes to " + u.Hostname())
	}
	return u.String(), nil
}

func (s *supervisor) serve(l net.Listener) error {
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(time.Minute))
			line, err := bufio.NewReaderSize(c, 32<<10).ReadSlice('\n')
			var q request
			if err != nil || json.Unmarshal(line, &q) != nil {
				return
			}
			_ = json.NewEncoder(c).Encode(s.do(q))
		}()
	}
}

func (s *supervisor) do(q request) (a answer) {
	switch q.Op {
	case "open":
		link, err := webLink(q.URL)
		if err != nil {
			return answer{Error: err.Error()}
		}
		ses, err := s.open(link, q.Mobile)
		if err != nil {
			return answer{Error: err.Error(), Full: errors.Is(err, errFull), Sessions: s.list()}
		}
		a.ID = ses.ID
	case "close":
		s.mu.Lock()
		var ses *session
		for _, x := range s.sessions {
			if x.ID == q.ID {
				ses = x
				if !x.ending {
					x.ending = true
					close(x.stop)
				}
			}
		}
		s.mu.Unlock()
		if ses != nil {
			<-ses.done
		}
	}
	a.Sessions = s.list()
	return a
}

func (s *supervisor) list() []session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []session{}
	for _, x := range s.sessions {
		out = append(out, session{ID: x.ID, Slot: x.Slot, Created: x.Created, Ready: x.Ready, Mobile: x.Mobile, Problem: x.Problem, Downloads: append([]string{}, x.Downloads...)})
	}
	slices.SortFunc(out, func(a, b session) int { return a.Created.Compare(b.Created) })
	return out
}

var errFull = errors.New("no more isolated browsers fit: close one first")

func (s *supervisor) open(link string, mobile bool) (*session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := 1
	for s.sessions[slot] != nil {
		slot++
	}
	if slot > s.max {
		return nil, errFull
	}
	ses := &session{ID: random(12), Slot: slot, Mobile: mobile, Created: time.Now(), done: make(chan struct{}), stop: make(chan struct{})}
	s.sessions[slot] = ses
	go s.run(ses, link)
	return ses, nil
}

// closeAll ends every session, for a stop of the container.
func (s *supervisor) closeAll() {
	for _, x := range s.list() {
		s.do(request{Op: "close", ID: x.ID})
	}
}

func (s *supervisor) run(ses *session, link string) {
	begin := time.Now()
	err := s.play(ses, link)
	if err != nil {
		log.Printf("session %d: %v", ses.Slot, err)
	}
	if err := wipe(ses.Slot); err != nil {
		s.fatal(fmt.Errorf("session %d couldn't be wiped: %w", ses.Slot, err))
		return
	}
	log.Printf("session %d ended after %s and was wiped", ses.Slot, time.Since(begin).Round(time.Second))
	s.mu.Lock()
	delete(s.sessions, ses.Slot)
	s.mu.Unlock()
	close(ses.done)
}

// play runs one session from start to end.
func (s *supervisor) play(ses *session, link string) error {
	slot := ses.Slot
	if err := wipe(slot); err != nil { // nothing should be there
		return err
	}
	dir := slotDir(slot)
	screenDir, home, loads := filepath.Join(dir, "screen"), filepath.Join(dir, "home"), filepath.Join(dir, "downloads")
	profile := filepath.Join(home, "profile")
	uidS, uidB := uidScreen+slot, uidBrowser+slot
	if err := os.Mkdir(dir, 0o711); err != nil {
		return err
	}
	for _, d := range []struct {
		path     string
		uid, gid int
		mode     os.FileMode
	}{
		{screenDir, uidS, uidS, 0o750}, {screenDir + "/tmp", uidS, uidS, 0o700},
		{home, uidB, uidEgress, 0o700}, {home + "/tmp", uidB, uidEgress, 0o700}, {profile, uidB, uidEgress, 0o700},
		{loads, uidB, uidEgress, 0o700},
	} {
		if err := os.Mkdir(d.path, d.mode); err != nil {
			return err
		}
		if err := os.Chown(d.path, d.uid, d.gid); err != nil {
			return err
		}
	}
	// The link goes in a file only this session can read. On the command line, other sessions
	// could see it.
	prefs := fmt.Sprintf("user_pref(\"browser.startup.homepage\", %s);\nuser_pref(\"browser.download.dir\", %q);\n", jsString(cmp.Or(link, "about:blank")), loads)
	if ses.Mobile {
		prefs += mobilePrefs(s.version, link)
		look := filepath.Join(profile, "chrome")
		if err := errors.Join(os.Mkdir(look, 0o700), os.Chown(look, uidB, uidEgress), writeFor(filepath.Join(look, "userChrome.css"), mobileLook, uidB, uidEgress)); err != nil {
			return err
		}
	}
	if err := writeFor(filepath.Join(profile, "user.js"), []byte(prefs), uidB, uidEgress); err != nil {
		return err
	}

	base := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "TZ=" + os.Getenv("TZ")}
	auth := filepath.Join(screenDir, "xpra", "Xauthority-"+strings.TrimPrefix(displayNumber(slot), ":")) // Xpra's place for it
	screen := exec.Command(self, slices.Concat([]string{"jail", "-screen", xpraDir + "/bin/xpra"}, xpraArgs(slot))...)
	screen.Env = append(base, "HOME="+screenDir, "TMPDIR="+screenDir+"/tmp", "XDG_RUNTIME_DIR="+screenDir, "XPRA_PRIVATE_XAUTH=1",
		"PYTHONPATH="+xpraDir+"/lib/python3/dist-packages", "PYTHONDONTWRITEBYTECODE=1")
	browser := exec.Command(self, "jail", firefox, "--no-remote", "--profile", profile)
	browser.Env = append(base, "HOME="+home, "TMPDIR="+home+"/tmp", "XDG_RUNTIME_DIR="+home+"/tmp", "XAUTHORITY="+home+"/.Xauthority",
		"DISPLAY="+displayNumber(slot), "MOZ_ENABLE_WAYLAND=0", "MOZ_CRASHREPORTER_DISABLE=1", "GTK_USE_PORTAL=0",
		"NO_AT_BRIDGE=1", "DBUS_SESSION_BUS_ADDRESS=disabled:", "GSETTINGS_BACKEND=memory", "GIO_USE_VFS=local")
	for _, c := range []*exec.Cmd{screen, browser} {
		c.Dir = "/"
		c.Stdout, c.Stderr = quiet{slot}, quiet{slot}
		c.WaitDelay = time.Second // a leftover program may still hold the output
	}
	screen.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Credential: &syscall.Credential{Uid: uint32(uidS), Gid: uint32(uidS), Groups: []uint32{uidScreen}}}
	browser.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Credential: &syscall.Credential{Uid: uint32(uidB), Gid: uidEgress}}

	if err := screen.Start(); err != nil {
		return err
	}
	screenGone := waitFor(screen)
	cookie := []byte(nil)
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if c, err := net.Dial("unix", screenSocket(slot)); err == nil {
			c.Close()
			if cookie, err = os.ReadFile(auth); err == nil && len(cookie) > 0 {
				break
			}
		}
		select {
		case <-screenGone:
			return errors.New("the screen didn't start")
		case <-ses.stop:
			return nil
		default:
		}
		if time.Now().After(end) {
			return errors.New("the screen didn't answer within 30 seconds")
		}
	}
	if err := writeFor(home+"/.Xauthority", cookie, uidB, uidEgress); err != nil {
		return err
	}
	if err := browser.Start(); err != nil {
		return err
	}
	browserGone := waitFor(browser)
	s.mu.Lock()
	ses.Ready = true
	s.mu.Unlock()
	log.Printf("session %d started", slot)

	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	box := &dropBox{dir: loads, uid: uidB}
	collect := func(last bool) {
		names, problem := s.keep.collect(box, last)
		s.mu.Lock()
		ses.Downloads = append(ses.Downloads, names...)
		if problem != "" {
			ses.Problem = problem
		}
		s.mu.Unlock()
	}
	for {
		select {
		case <-tick.C:
			collect(false)
			continue
		case <-browserGone: // its window was closed
		case <-screenGone:
			err := errors.New("the screen stopped by itself")
			killAll(uidB)
			collect(true)
			return err
		case <-ses.stop:
		}
		killAll(uidB)
		collect(true)
		return nil
	}
}

func waitFor(c *exec.Cmd) chan struct{} {
	gone := make(chan struct{})
	go func() { _ = c.Wait(); close(gone) }()
	return gone
}

// quiet passes on what a session's programs print, for docker logs, only when IB_DEBUG is set:
// it can hold the names of the pages that were open.
type quiet struct{ slot int }

var debug = os.Getenv("IB_DEBUG") != ""

func (q quiet) Write(b []byte) (int, error) {
	if debug {
		log.Printf("session %d| %s", q.slot, strings.TrimRight(string(b), "\n"))
	}
	return len(b), nil
}

// screenSize is the X screen's, which can't grow later. Clicks beyond it land on its edge, so it's as
// high as it's wide: a phone held upright is higher than most computers' screens.
func screenSize(set string) string {
	w, h, _ := strings.Cut(set, "x")
	a, _ := strconv.Atoi(w)
	b, _ := strconv.Atoi(h)
	side := max(a, b)
	if a < 640 || b < 480 || side > 8192 {
		side = 2560
	}
	return fmt.Sprintf("%dx%d", side, side)
}

func xpraArgs(slot int) []string {
	return []string{"start", displayNumber(slot), "--daemon=no", "--bind=" + screenSocket(slot), "--socket-dirs=" + filepath.Dir(screenSocket(slot)),
		"--socket-permissions=660", "--html=off", "--http-scripts=no", "--mdns=no", "--ssh=no", "--ssl=no",
		"--xvfb=Xvfb -screen 0 " + screenSize(os.Getenv("IB_MAX_SCREEN")) + "x24 -dpi 96 +extension GLX +extension RANDR +extension RENDER +extension Composite -extension DOUBLE-BUFFER -nolisten tcp -noreset -auth $XAUTHORITY",
		"--resize-display=yes", "--xsettings=yes", "--session-name=Browser",
		"--clipboard=yes", "--clipboard-direction=both", // the page decides what leaves, see browser/web/app.js
		"--notifications=no", "--open-url=no", "--file-transfer=no", "--open-files=no", "--start-new-commands=no", "--dbus=no", "--dbus-launch=",
		"--audio=no", "--speaker=no", "--microphone=no", "--pulseaudio=no", "--printing=no", "--webcam=no", "--system-tray=no", "--bell=no",
		"--sharing=no", "--exit-with-children=no", "--systemd-run=no", "--input-method=none"}
}

// ---------- wiping ----------

// wipe ends everything a session's two users run, removes everything they own, and makes sure of
// both.
func wipe(slot int) error {
	uids := []int{uidBrowser + slot, uidScreen + slot}
	for _, uid := range uids {
		if err := killAll(uid); err != nil {
			return err
		}
		if err := asUser(uid, "forget"); err != nil { // shared memory isn't a file
			return err
		}
	}
	if err := os.RemoveAll(slotDir(slot)); err != nil {
		return err
	}
	// The X server's lock and socket, and whatever was put where anyone may write.
	for range 2 {
		left := ownedBy(uids)
		if len(left) == 0 {
			return nil
		}
		for _, p := range left {
			_ = os.RemoveAll(p)
		}
	}
	if left := ownedBy(uids); len(left) > 0 {
		return fmt.Errorf("%s stayed", left[0])
	}
	return nil
}

// writable are the places outside its own folder where a session could leave files: all in memory.
var writable = []string{"/tmp", "/dev/shm", "/dev/mqueue", "/run", "/var/tmp", sessionRoot}

func ownedBy(uids []int) (out []string) {
	for _, d := range writable {
		_ = filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			var st syscall.Stat_t
			if syscall.Lstat(p, &st) == nil && slices.Contains(uids, int(st.Uid)) {
				out = append(out, p)
				if e.IsDir() {
					return fs.SkipDir
				}
			}
			return nil
		})
	}
	return out
}

// killAll ends every process of a user. They are first stopped, so that none can start another
// one while the rest are being ended.
func killAll(uid int) error {
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		seen := map[int]bool{}
		for range 20 {
			fresh := 0
			for _, pid := range processesOf(uid) {
				if !seen[pid] {
					seen[pid] = true
					fresh++
					_ = syscall.Kill(pid, syscall.SIGSTOP)
				}
			}
			if fresh == 0 {
				break
			}
		}
		if len(seen) == 0 {
			return nil
		}
		for pid := range seen {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	return fmt.Errorf("some of its programs (user %d) didn't end", uid)
}

// processesOf lists a user's processes, without the ones that have ended and wait to be cleared.
func processesOf(uid int) (out []int) {
	ds, _ := os.ReadDir("/proc")
	for _, d := range ds {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + d.Name() + "/status")
		if err != nil {
			continue
		}
		dead, mine := false, false
		for line := range strings.Lines(string(b)) {
			f := strings.Fields(line)
			switch {
			case len(f) > 1 && f[0] == "State:":
				dead = f[1] == "Z" || f[1] == "X"
			case len(f) > 1 && f[0] == "Uid:":
				mine = slices.Contains(f[1:], strconv.Itoa(uid))
			}
		}
		if mine && !dead {
			out = append(out, pid)
		}
	}
	return out
}

// asUser runs one of this program's own commands as another user.
func asUser(uid int, args ...string) error {
	c := exec.Command(self, args...)
	c.Dir = "/"
	c.Env = []string{}
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(groupOf(uid))}}
	out, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %s", strings.Join(args, " "), cmp.Or(strings.TrimSpace(string(out)), err.Error()))
	}
	return nil
}

func groupOf(uid int) int {
	if uid > uidBrowser {
		return uidEgress
	}
	return uid
}

// forget removes this user's System V shared memory, semaphores and message queues. Only their
// owner may, without extra rights for the container.
func forget() error {
	for _, k := range []struct {
		file string
		call uintptr
	}{{"shm", syscall.SYS_SHMCTL}, {"sem", syscall.SYS_SEMCTL}, {"msg", syscall.SYS_MSGCTL}} {
		b, err := os.ReadFile("/proc/sysvipc/" + k.file)
		if err != nil {
			continue // this kernel has none
		}
		lines := strings.Split(string(b), "\n")
		col := slices.Index(strings.Fields(lines[0]), "uid")
		for _, line := range lines[1:] {
			f := strings.Fields(line)
			if col < 0 || len(f) <= col || f[col] != strconv.Itoa(os.Getuid()) {
				continue
			}
			id, _ := strconv.Atoi(f[1])
			// In all three calls, "remove" is 0.
			if _, _, e := syscall.Syscall(k.call, uintptr(id), 0, 0); e != 0 && e != syscall.EINVAL && e != syscall.EIDRM {
				return fmt.Errorf("%s %d: %w", k.file, id, e)
			}
		}
	}
	return nil
}
