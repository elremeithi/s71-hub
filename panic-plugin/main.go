// S71 Panic: the Unraid side of RaidPilot's Panic button. It locks the server with Unraid's own
// firewall, and gives ways to unlock that don't need Docker, the array or the hub.
//
// One program, for the terminal, Unraid's web page (web/) and the service that runs from boot
// (rc.s71-panic). See README.md in the repository, "The S71 Panic plugin".
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/syslog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

var version = "dev"

const usage = `s71-panic: lock and unlock this server with its own firewall

  s71-panic status                 is it locked, and what works
  s71-panic lock [--for 10m]       cut the internet off; your home network stays open
  s71-panic unlock [--restore]     let it back on, and undo the rest of the hub's panic lock
                                   (--restore: also start again what was running)
  s71-panic rules                  show the firewall rules a lock loads, and change nothing
  s71-panic firewall-off           take only this plugin's firewall rules out
  s71-panic settings [NAME=VALUE]  show or change the settings
  s71-panic key [--new]            the key for the hub's container settings

  -y answers yes to questions. lock --dry-run is the same as rules.
`

func main() {
	os.Setenv("PATH", os.Getenv("PATH")+":/usr/local/sbin:/usr/sbin:/sbin:/usr/local/bin:/usr/bin:/bin")
	a := newApp()
	if w, err := syslog.New(syslog.LOG_WARNING|syslog.LOG_USER, "s71-panic"); err == nil {
		a.log = func(f string, v ...any) { _ = w.Warning(fmt.Sprintf(f, v...)) }
	}
	os.Exit(run(a, os.Args[1:], os.Stdin, os.Stdout))
}

func run(a *App, args []string, in io.Reader, out io.Writer) int {
	var words []string
	flags := map[string]string{}
	for i := 0; i < len(args); i++ {
		switch v := args[i]; {
		case v == "--for" && i+1 < len(args):
			i++
			flags["--for"] = args[i]
		case v == "-h" || v == "--help":
			fmt.Fprint(out, usage)
			return 0
		case strings.HasPrefix(v, "-"):
			if !slices.Contains([]string{"-y", "--json", "--restore", "--dry-run", "--new"}, v) {
				fmt.Fprintf(out, "There is no option %s.\n\n%s", v, usage)
				return 1
			}
			flags[v] = "1"
		default:
			words = append(words, v)
		}
	}
	has := func(f string) bool { return flags[f] != "" }
	say := func(f string, v ...any) { fmt.Fprintf(out, f+"\n", v...) }
	if len(words) == 0 {
		fmt.Fprint(out, usage)
		return 1
	}
	if os.Getuid() != 0 && os.Getenv("S71P_BOOT") == "" {
		say("Run it as root (the Unraid terminal is).")
		return 1
	}
	sure := func(q string) bool {
		if has("-y") {
			return true
		}
		fmt.Fprintf(out, "%s (yes/no): ", q)
		l, _ := bufio.NewReader(in).ReadString('\n')
		if strings.ToLower(strings.TrimSpace(l)) == "yes" {
			return true
		}
		say("Nothing was changed.")
		return false
	}
	who := "the terminal"
	if v := os.Getenv("S71P_BY"); v != "" {
		who = oneLine(v)
	}
	report := func(l Lock, err error) int {
		for _, p := range l.Problems {
			say("  ! %s", p)
		}
		if err != nil {
			say("  ! %v", err)
		}
		if err != nil || len(l.Problems) > 0 {
			return 2
		}
		return 0
	}

	switch words[0] {
	case "status":
		st := readStatus(a)
		if has("--json") {
			b, _ := json.Marshal(st)
			say("%s", b)
			return 0
		}
		fmt.Fprint(out, st.text(a))
		return 0
	case "rules":
		fmt.Fprint(out, a.fw.Preview(a.settings()))
		return 0
	case "lock":
		if has("--dry-run") {
			fmt.Fprint(out, a.fw.Preview(a.settings()))
			return 0
		}
		until, long := int64(0), "until you unlock it"
		if has("--for") {
			d, err := time.ParseDuration(flags["--for"])
			if err != nil || d < time.Minute || d > 30*24*time.Hour {
				say("--for takes a time such as 10m or 2h, a minute at least.")
				return 1
			}
			t := a.now().Add(d)
			until, long = t.UnixMilli(), "until "+t.Format("Jan 2 15:04")
		}
		say("This cuts the internet off, for this server and its containers, %s.\nYour home network, the console and Unraid's web page stay open.", long)
		if !sure("Lock?") {
			return 0
		}
		l, err := a.Lock(until, who)
		code := report(l, err)
		if err != nil {
			say("Not locked.")
			return code
		}
		if un := a.uncovered(); len(un) > 0 {
			say("  ! Not covered, because they have their own address on your network: %s. Stop them if they shouldn't reach the internet.", strings.Join(un, ", "))
		}
		if l.Until > 0 {
			long = "until " + time.UnixMilli(l.Until).Format("Jan 2 15:04")
		} else {
			long = "until you unlock it"
		}
		say("Locked %s. To unlock: s71-panic unlock", long)
		return code
	case "unlock":
		if !sure("Unlock the server?") {
			return 0
		}
		l, err := a.Unlock(who)
		code := report(l, err)
		if code == 0 {
			say("The firewall lets the internet through again.\n")
		}
		text, rerr := a.Rest(has("--restore"))
		fmt.Fprint(out, text)
		if rerr != nil {
			say("  ! %v", rerr)
			code = 2
		}
		a.notify(code != 0, "Server unlocked", "The firewall lock was ended from "+who+".")
		return code
	case "firewall-off":
		return report(a.Unlock(who))
	case "apply": // at boot, before the service
		l, ok := a.Match()
		if l.Locked {
			say("The server is locked.")
		}
		if !ok {
			return 2
		}
		return 0
	case "settings":
		s := a.settings()
		if len(words) == 1 {
			for _, k := range settingNames {
				say("%s=%q", k, s.get(k))
			}
			return 0
		}
		for _, w := range words[1:] {
			k, v, _ := strings.Cut(w, "=")
			if err := s.set(k, v); err != nil {
				say("Not saved: %v.", err)
				return 1
			}
		}
		if err := a.saveSettings(s); err != nil {
			say("Not saved: %v.", err)
			return 1
		}
		say("Saved.")
		return 0
	case "key":
		k, err := a.hubKey()
		if has("--new") && err == nil {
			if !sure("Make a new key? The hub can't reach the plugin until you put it in the hub's container settings.") {
				return 0
			}
			k, err = a.newHubKey()
		}
		if err != nil {
			say("Can't keep a key on the flash drive: %v.", err)
			return 1
		}
		say("%s", k)
		return 0
	case "service":
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		a.log("S71 Panic %s starting", version)
		newService(a).Run(ctx)
		return 0
	}
	say("There is no command %s.\n\n%s", words[0], usage)
	return 1
}

// ---------- status ----------

// Status is what the web page, the terminal and the hub show.
type Status struct {
	Version   string     `json:"version"`
	Lock      Lock       `json:"lock"`
	Service   bool       `json:"service"`
	Port      int        `json:"port"`
	HubSeen   int64      `json:"hubSeen,omitempty"` // ms
	Phones    int        `json:"phones"`
	PhoneWhy  string     `json:"phoneWhy,omitempty"` // why phones can't unlock here
	Relay     relayState `json:"relay"`
	Uncovered []string   `json:"uncovered,omitempty"`
	WireGuard []string   `json:"wireguard,omitempty"` // UDP ports in use that aren't in the settings
}

func (a *App) baseStatus() Status {
	ps := a.phones()
	st := Status{Version: version, Lock: a.load(), Port: a.settings().Port, Phones: len(ps.Phones)}
	_, err := a.hubConf()
	switch {
	case st.Port == 0:
		st.PhoneWhy = "the port is turned off in the settings"
	case err != nil:
		st.PhoneWhy = err.Error()
	case st.Phones == 0:
		st.PhoneWhy = "no phone is set up in the hub yet"
	}
	return st
}

type serviceState struct {
	Pid     int
	HubSeen int64
	Relay   relayState
}

func (a *App) stateFile() string { return filepath.Join(a.run, "service.json") }

// writeState tells the commands how the service is doing.
func (s *Service) writeState() {
	s.mu.Lock()
	st := serviceState{Pid: os.Getpid(), Relay: s.relay}
	if !s.hubSeen.IsZero() {
		st.HubSeen = s.hubSeen.UnixMilli()
	}
	s.mu.Unlock()
	b, _ := json.Marshal(st)
	if old, _ := os.ReadFile(s.a.stateFile()); string(old) != string(b) {
		_ = writeFile(s.a.stateFile(), b)
	}
}

func (s *Service) status() Status {
	st := s.a.baseStatus()
	st.Service = true
	s.mu.Lock()
	st.Relay, st.HubSeen = s.relay, s.hubSeen.UnixMilli()
	s.mu.Unlock()
	if st.Lock.Locked {
		st.Uncovered = s.a.uncovered()
	}
	return st
}

func readStatus(a *App) Status {
	st := a.baseStatus()
	var sv serviceState
	b, _ := os.ReadFile(a.stateFile())
	if json.Unmarshal(b, &sv) == nil && sv.Pid > 0 && !errors.Is(syscall.Kill(sv.Pid, 0), syscall.ESRCH) {
		st.Service, st.HubSeen, st.Relay = true, sv.HubSeen, sv.Relay
	}
	if st.Lock.Locked {
		st.Uncovered = a.uncovered()
	}
	named := a.settings().VPNPorts
	files, _ := filepath.Glob(env("S71P_WIREGUARD", "/etc/wireguard") + "/wg*.conf")
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, l := range strings.Split(string(b), "\n") {
			k, v, _ := strings.Cut(strings.TrimPrefix(l, "#"), "=")
			var port int
			if strings.EqualFold(strings.TrimSpace(k), "ListenPort") {
				if _, err := fmt.Sscan(v, &port); err == nil && !slices.Contains(named, port) {
					st.WireGuard = append(st.WireGuard, fmt.Sprint(port))
				}
			}
		}
	}
	return st
}

func when(ms int64) string { return time.UnixMilli(ms).Format("Jan 2 15:04") }

func (st Status) text(a *App) string {
	var b strings.Builder
	p := func(f string, v ...any) { fmt.Fprintf(&b, f+"\n", v...) }
	if l := st.Lock; l.Locked {
		end := "until you unlock it"
		if l.Until > 0 {
			end = "until " + when(l.Until)
		}
		p("LOCKED since %s by %s, %s.", when(l.Since), l.By, end)
	} else if l.Ended > 0 {
		p("Not locked. The last lock ended %s, by %s.", when(l.Ended), l.EndedBy)
	} else {
		p("Not locked.")
	}
	for _, v := range st.Lock.Problems {
		p("  ! %s", v)
	}
	if len(st.Uncovered) > 0 {
		p("  ! Not covered, because they have their own address on your network: %s", strings.Join(st.Uncovered, ", "))
	}
	yes := func(ok bool, y, n string) string {
		if ok {
			return y
		}
		return n
	}
	p("  Service     %s", yes(st.Service, "running", "NOT RUNNING: /etc/rc.d/rc.s71-panic start"))
	p("  Hub         %s", yes(st.HubSeen > 0, "last heard from "+when(st.HubSeen), "not heard from since the service started"))
	p("  Phones      %s", yes(st.PhoneWhy == "", fmt.Sprintf("%d can unlock on your home network and VPN, port %d", st.Phones, st.Port), "can't unlock here: "+st.PhoneWhy))
	switch {
	case st.Relay.Error != "":
		p("  Relay       %s", st.Relay.Error)
	case st.Relay.Connected:
		p("  Relay       connected: phones can unlock from anywhere")
	case st.Relay.On:
		p("  Relay       ready: used during a lock")
	default:
		p("  Relay       not used")
	}
	if len(st.WireGuard) > 0 {
		p("  Note        WireGuard on UDP port %s isn't in VPN_PORTS: during a lock you can't connect to it from outside", strings.Join(st.WireGuard, ", "))
	}
	p("  Version     %s", st.Version)
	return b.String()
}
