// Command browser runs the S71-Browser container: a browser that runs on the server, for links you
// don't trust, shown in a page through Xpra. Each session starts clean and is wiped at the end,
// and can reach the internet but not the home network.
//
// The container starts it as root ("supervise"). It starts itself again for each of the other
// parts, each as a user of its own:
//
//	web      the page and its sign-in, the only part that listens on the network (web.go)
//	egress   the browser's only way to the internet (egress.go)
//	jail     takes the network away from a program and then becomes it (xpra/gate/jail)
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"s71gate/jail"
)

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func main() {
	log.SetFlags(log.LstdFlags)
	cmd := "supervise"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "supervise":
		log.SetPrefix("s71-browser: ")
		err = supervise()
	case "egress":
		err = runEgress()
	case "jail":
		err = jail.Run(os.Args[2:])
	case "jail-test":
		err = jail.Test()
	case "forget":
		err = forget()
	default: // web, and the gate's own check and validate
		runWeb()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "s71-browser:", err)
		os.Exit(1)
	}
}

func envNumber(name string, def, low, high int) (int, error) {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < low || n > high {
		return 0, fmt.Errorf("%s must be a number from %d to %d", name, low, high)
	}
	return n, nil
}

// supervise checks the settings and the container, starts the web page and the way out, and runs
// the sessions until the container is stopped.
func supervise() error {
	if f := os.Getenv("IB_PASSWORD_FILE"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		os.Setenv("IB_PASSWORD", strings.TrimRight(string(b), "\r\n"))
	}
	check := exec.Command(self, "validate")
	check.Stdout, check.Stderr = os.Stdout, os.Stderr
	if check.Run() != nil {
		os.Exit(1) // it said why
	}
	max, err := envNumber("IB_SESSIONS", 2, 1, maxSlots)
	if err != nil {
		return err
	}
	if _, err := envNumber("IB_IDLE", 30, 1, 1440); err != nil {
		return err
	}
	size, err := envNumber("IB_MAX_DOWNLOAD", 500, 1, 100000)
	if err != nil {
		return err
	}
	puid, err := envNumber("PUID", 99, 1, 1<<31-1)
	if err != nil {
		return err
	}
	pgid, err := envNumber("PGID", 100, 0, 1<<31-1)
	if err != nil {
		return err
	}
	if _, err := parseBlocks(os.Getenv("IB_BLOCK")); err != nil {
		return fmt.Errorf("Also block (IB_BLOCK): %w", err)
	}
	if err := checkContainer(); err != nil {
		return err
	}
	if err := prepare(); err != nil {
		return err
	}
	// The checks that matter most, made as the browser's own user and from inside its jail.
	for slot := 1; slot <= max; slot++ {
		if err := asUser(uidBrowser+slot, "jail", self, "jail-test"); err != nil {
			return fmt.Errorf("not starting, because the block on the network doesn't work here: %w", err)
		}
		if err := asUser(uidScreen+slot, "jail", "-screen", self, "jail-test"); err != nil {
			return fmt.Errorf("not starting, because the block on the network doesn't work here: %w", err)
		}
		if err := asUser(uidBrowser+slot, "jail", "/bin/ls", filepath.Dir(downloadDir)); err == nil {
			return errors.New("not starting, because the browser could read the downloads folder")
		}
	}

	version := browserVersion()
	ended := make(chan error, 8)
	s := &supervisor{sessions: map[int]*session{}, max: max, version: version, keep: &keeper{dir: downloadDir, uid: puid, gid: pgid, max: int64(size) << 20},
		fatal: func(err error) { ended <- err }}
	l, err := net.Listen("unix", superSocket)
	if err != nil {
		return err
	}
	if err := errors.Join(os.Chown(superSocket, 0, uidWeb), os.Chmod(superSocket, 0o660)); err != nil {
		return err
	}
	go func() { ended <- s.serve(l) }()

	keepEnv := func(names ...string) (out []string) {
		for _, n := range names {
			if v, ok := os.LookupEnv(n); ok {
				out = append(out, n+"="+v)
			}
		}
		return out
	}
	part := func(uid int, name string, env ...string) *exec.Cmd {
		c := exec.Command(self, name)
		c.Dir, c.Env = "/", env
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid)}}
		return c
	}
	out := part(uidEgress, "egress", keepEnv("IB_BLOCK", "TZ")...)
	web := part(uidWeb, "web", append(keepEnv("IB_PASSWORD", "IB_FRAME_ANCESTORS", "IB_LISTEN", "IB_IDLE", "IB_SESSIONS", "TZ"),
		"IB_SECRET_FILE="+runDir+"/web/signin.key", "IB_VERSION="+version)...)
	for slot := 1; slot <= max; slot++ {
		web.SysProcAttr.Credential.Groups = append(web.SysProcAttr.Credential.Groups, uint32(uidScreen+slot))
	}
	_ = os.Unsetenv("IB_PASSWORD")
	for name, c := range map[string]*exec.Cmd{"the way out": out, "the page": web} {
		if err := c.Start(); err != nil {
			return err
		}
		go func() { err := c.Wait(); ended <- fmt.Errorf("%s stopped by itself (%v)", name, err) }()
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	select {
	case <-ctx.Done():
		log.Print("stopping: closing and wiping what is open")
		s.closeAll()
		log.Print("stopped")
		return nil
	case err := <-ended:
		// Without one of its parts, or with a session it can't wipe, the container ends. Docker
		// then ends every process in it, and its memory goes with it.
		s.closeAll()
		return err
	}
}

// checkContainer refuses to start in a container that would undo the protection.
func checkContainer() error {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(line, "CapEff:"); ok {
			caps, _ := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			const netAdmin, sysPtrace, sysAdmin = 1 << 12, 1 << 19, 1 << 21
			if caps&(netAdmin|sysPtrace|sysAdmin) != 0 {
				return errors.New("not starting: this container has rights it mustn't have. Turn Privileged off, and remove any --cap-add for NET_ADMIN, SYS_ADMIN or SYS_PTRACE")
			}
		}
	}
	if _, err := os.Stat("/sys/class/net/docker0"); err == nil {
		return errors.New("not starting: this container uses the server's own network (host). Set Network Type to bridge")
	}
	var fs syscall.Statfs_t
	const tmpfs, readOnly = 0x01021994, 1
	if err := syscall.Statfs("/", &fs); err != nil || fs.Flags&readOnly == 0 {
		return errors.New("not starting: something a page leaves behind could stay in the container. Add --read-only to Extra Parameters, as in the template")
	}
	for _, d := range []string{sessionRoot, "/tmp", "/run"} {
		if err := syscall.Statfs(d, &fs); err != nil || fs.Type != tmpfs {
			return fmt.Errorf("not starting: %s isn't in memory, so it couldn't be wiped for certain. Add --tmpfs %s to Extra Parameters, as in the template", d, d)
		}
	}
	return nil
}

// prepare makes the folders the parts share. All of them are in memory.
func prepare() error {
	for _, d := range []struct {
		path     string
		uid, gid int
		mode     os.FileMode
	}{
		{"/run", 0, 0, 0o755}, // whatever it was mounted with
		{runDir, 0, 0, 0o711},
		{runDir + "/super", 0, uidWeb, 0o750},
		{runDir + "/web", uidWeb, uidWeb, 0o700},
		{runDir + "/net", uidEgress, uidEgress, 0o750},
		{sessionRoot, 0, 0, 0o711},
		// The X servers put their lock and socket in /tmp. The browsers may only use the socket.
		{"/tmp", 0, uidScreen, 0o771 | os.ModeSticky},
		{"/tmp/.X11-unix", 0, uidScreen, 0o771 | os.ModeSticky},
		{"/dev/shm", 0, 0, 0o700},
	} {
		if err := os.MkdirAll(d.path, 0o700); err != nil {
			return err
		}
		if err := errors.Join(os.Chown(d.path, d.uid, d.gid), os.Chmod(d.path, d.mode)); err != nil {
			return err
		}
	}
	_ = os.Chmod("/dev/mqueue", 0o700)
	return nil
}

func browserVersion() string {
	c := exec.Command(self, "jail", firefox, "--version")
	c.Env = []string{"HOME=/tmp"}
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uidBrowser, Gid: uidEgress}}
	t := time.AfterFunc(20*time.Second, func() { _ = c.Process.Kill() })
	defer t.Stop()
	out, _ := c.Output()
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

func jsString(s string) string {
	b, _ := json.Marshal(strings.ReplaceAll(s, "|", "%7C")) // a | between two start pages means both
	return string(b)
}

// writeFor makes a new file that belongs to another user.
func writeFor(path string, b []byte, uid, gid int) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Chown(uid, gid), f.Close())
}
