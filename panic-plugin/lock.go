package main

// Locking and unlocking. The lock is a small file: a copy in memory (/var/run) that counts while
// the server runs, and one on the flash drive that brings the lock back after a restart. The
// firewall is then made to match, by the command that locked and, every few seconds, by the
// service, so a rule that goes missing comes back.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

type App struct {
	boot      string // the plugin's folder on the flash drive
	run       string // gone after a restart
	templates string // Unraid's container templates
	plugin    string // the plugin's folder in Unraid's web interface
	notifier  string // Unraid's notify command
	fw        *Firewall
	now       func() time.Time
	log       func(format string, a ...any)
}

func newApp() *App {
	return &App{
		boot:      env("S71P_BOOT", "/boot/config/plugins/s71-panic"),
		run:       env("S71P_RUN", "/var/run/s71-panic"),
		templates: env("S71P_TEMPLATES", "/boot/config/plugins/dockerMan/templates-user"),
		plugin:    env("S71P_PLUGIN", "/usr/local/emhttp/plugins/s71-panic"),
		notifier:  env("S71P_NOTIFY", "/usr/local/emhttp/webGui/scripts/notify"),
		fw:        newFirewall(), now: time.Now, log: func(string, ...any) {},
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

type Lock struct {
	Locked   bool     `json:"locked"`
	Since    int64    `json:"since,omitempty"` // ms
	Until    int64    `json:"until,omitempty"` // ms; 0: until unlocked
	By       string   `json:"by,omitempty"`
	Problems []string `json:"problems,omitempty"` // what isn't as it should be
	Ended    int64    `json:"ended,omitempty"`
	EndedBy  string   `json:"endedBy,omitempty"`
}

func (a *App) lockFile() string { return filepath.Join(a.boot, "lock.json") }

// load reads the lock. A lock file that can't be read counts as locked: the home network and
// the console are open either way.
func (a *App) load() Lock {
	for _, f := range []string{filepath.Join(a.run, "lock.json"), a.lockFile()} {
		b, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var l Lock
		if err != nil || json.Unmarshal(b, &l) != nil {
			return Lock{Locked: true, Since: 1, By: "a lock file that can't be read (" + f + ")"}
		}
		return l
	}
	return Lock{}
}

// save writes both copies. Only the one in memory has to work.
func (a *App) save(l Lock) (flash error, err error) {
	b, _ := json.Marshal(l)
	if err := writeFile(filepath.Join(a.run, "lock.json"), b); err != nil {
		return nil, err
	}
	if l.Locked {
		l.Problems = nil
		b, _ = json.Marshal(l)
		if old, err := os.ReadFile(a.lockFile()); err == nil && string(old) == string(b) {
			return nil, nil // the flash drive wears out: no needless writes
		}
		return writeFile(a.lockFile(), b), nil
	}
	if err := os.Remove(a.lockFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err, nil
	}
	return nil, nil
}

// alone runs f with no other s71-panic changing the lock or the firewall at the same time.
func (a *App) alone(f func()) error {
	if err := os.MkdirAll(a.run, 0o700); err != nil {
		return err
	}
	l, err := os.OpenFile(filepath.Join(a.run, "busy"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer l.Close()
	for end := time.Now().Add(time.Minute); ; {
		err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if time.Now().After(end) {
			return errors.New("another s71-panic command is still busy")
		}
		time.Sleep(50 * time.Millisecond)
	}
	f()
	return nil
}

// Lock cuts the internet off. Locked already, it keeps the longer of the two.
func (a *App) Lock(until int64, by string) (l Lock, err error) {
	err2 := a.alone(func() {
		l = a.load()
		if l.Locked {
			if until == 0 || l.Until == 0 {
				l.Until = 0
			} else {
				l.Until = max(l.Until, until)
			}
		} else {
			l = Lock{Locked: true, Since: a.now().UnixMilli(), Until: until, By: by}
		}
		l.Problems = nil
		flash, serr := a.save(l)
		if serr != nil {
			err = serr
			return
		}
		l.Problems = a.fw.Apply(a.settings())
		if flash != nil {
			l.Problems = append(l.Problems, fmt.Sprintf("the lock ends if the server restarts: the flash drive can't be written (%v)", flash))
		}
		_, err = a.save(l)
	})
	a.log("locked by %s", by)
	for _, p := range l.Problems {
		a.log("lock: %s", p)
	}
	return l, errors.Join(err, err2)
}

// Unlock takes the plugin's own rules out. The rest of the hub's lock is undone by the hub, or
// by Rest when the hub can't.
func (a *App) Unlock(by string) (l Lock, err error) {
	err2 := a.alone(func() {
		was := a.load()
		l = Lock{Since: was.Since, By: was.By, Ended: a.now().UnixMilli(), EndedBy: by}
		if !was.Locked {
			l = was
		}
		flash, serr := a.save(l)
		l.Problems = a.fw.Clear()
		if flash != nil {
			l.Problems = append(l.Problems, fmt.Sprintf("the server locks again when it restarts, because the lock file can't be removed (%v). Delete %s", flash, a.lockFile()))
		}
		if serr != nil {
			err = serr
			return
		}
		_, err = a.save(l)
		if was.Locked {
			a.log("unlocked by %s", by)
		}
	})
	for _, p := range l.Problems {
		a.log("unlock: %s", p)
	}
	return l, errors.Join(err, err2)
}

// Match makes the firewall agree with the lock: at boot, and every few seconds from the service.
// It returns the lock, and false when something is still wrong.
func (a *App) Match() (l Lock, ok bool) {
	ok = true
	err := a.alone(func() {
		l = a.load()
		if l.Locked && l.Until > 0 && a.now().UnixMilli() >= l.Until {
			l = Lock{Since: l.Since, By: l.By, Ended: a.now().UnixMilli(), EndedBy: "itself, when the time was up"}
			_, _ = a.save(l)
			a.log("the lock ended by itself: the time was up")
		}
		s := a.settings()
		var problems []string
		switch {
		case l.Locked && a.fw.InPlace(s):
			return
		case l.Locked:
			problems = a.fw.Apply(s)
		case a.fw.On():
			problems = a.fw.Clear()
		default:
			return
		}
		ok = len(problems) == 0
		if !slices.Equal(problems, l.Problems) {
			l.Problems = problems
			_, _ = a.save(l)
			for _, p := range problems {
				a.log("%s", p)
			}
		}
		if l.Locked && ok {
			a.log("the lock's firewall rules are in place")
		}
	})
	if err != nil {
		a.log("%v", err)
		ok = false
	}
	return l, ok
}

var reColour = regexp.MustCompile("\x1b\\[[0-9;]*m")

// Rest undoes the other things the hub's panic button did, without the hub: the Cloudflare rule,
// the router, file sharing and autostart. It's the s71-unlock command that the hub's helper
// installs, the same file.
func (a *App) Rest(restore bool) (out string, err error) {
	dir := "/mnt/user/appdata/s71-hub/hub/host"
	if c, err := a.hubConf(); c.hostDir != "" {
		_ = err // which code the hub uses doesn't matter here
		dir = c.hostDir
	}
	php := filepath.Join(a.plugin, "s71-unlock.php")
	if _, err := os.Stat(php); err != nil {
		return "", errors.New("the plugin's s71-unlock.php is missing: install the plugin again")
	}
	args := []string{php, "-y"}
	if restore {
		args = append(args, "--restore")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "php", args...)
	c.Env = append(os.Environ(), "S71_HOST_DIR="+dir, "S71_TEMPLATES="+a.templates)
	b, err := c.CombinedOutput()
	out = reColour.ReplaceAllString(string(b), "")
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		a.log("%s", strings.TrimSpace(l))
	}
	if err != nil {
		err = errors.New("not everything the hub's lock changed could be undone")
	}
	return out, err
}

func (a *App) notify(alert bool, subject, text string) {
	if _, err := os.Stat(a.notifier); err != nil {
		return
	}
	level := map[bool]string{true: "alert", false: "normal"}[alert]
	_, _ = runCommand("", a.notifier, "-e", "S71 Panic", "-s", subject, "-d", text, "-i", level)
}

// uncovered lists what has its own address on the home network: its traffic goes out through the
// network card without passing the server's firewall.
func (a *App) uncovered() (names []string) {
	quick := func(name string, args ...string) []string {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, _ := exec.CommandContext(ctx, name, args...).Output()
		return strings.Fields(string(out))
	}
	if nets := quick("docker", "network", "ls", "-q", "--filter", "driver=macvlan", "--filter", "driver=ipvlan"); len(nets) > 0 {
		for _, n := range quick("docker", append([]string{"network", "inspect", "-f", "{{range .Containers}}{{.Name}} {{end}}"}, nets...)...) {
			names = append(names, "container "+n)
		}
	}
	for _, n := range quick("virsh", "list", "--name") {
		names = append(names, "VM "+n)
	}
	return names
}
