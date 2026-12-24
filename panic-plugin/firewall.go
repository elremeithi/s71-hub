package main

// Putting the rules in the server's firewall and taking them out again, with the iptables that
// Unraid has.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"
)

type Firewall struct {
	run  func(stdin, name string, args ...string) (string, error)
	proc string            // /proc/net
	last map[string]string // table -> the script's rules and what iptables made of them
}

func newFirewall() *Firewall {
	return &Firewall{run: runCommand, proc: "/proc/net", last: map[string]string{}}
}

func runCommand(stdin, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Stdin = strings.NewReader(stdin)
	var out, errs bytes.Buffer
	c.Stdout, c.Stderr = &out, &errs
	err := c.Run()
	if err != nil {
		if m := lastLine(errs.String()); m != "" {
			err = errors.New(m)
		}
		if errors.Is(err, exec.ErrNotFound) {
			err = fmt.Errorf("%s isn't on this server", name)
		}
	}
	return out.String(), err
}

func lastLine(s string) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	for _, l := range ls {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") && !strings.HasPrefix(l, "Try `") {
			return l
		}
	}
	return ""
}

type family struct {
	six  bool
	name string // IPv4, IPv6
	cmd  string
}

var (
	ipv4 = family{false, "IPv4", "iptables"}
	ipv6 = family{true, "IPv6", "ip6tables"}
)

// families: IPv6 only when the server has it.
func (fw *Firewall) families() []family {
	if _, err := os.Stat(fw.proc + "/if_inet6"); err != nil {
		return []family{ipv4}
	}
	return []family{ipv4, ipv6}
}

func (fw *Firewall) list(f family, table string) (string, error) {
	return fw.run("", f.cmd, "-w", "5", "-t", table, "-S")
}

func (fw *Firewall) restore(f family, script string) error {
	_, err := fw.run(script, f.cmd+"-restore", "-w", "5", "--noflush")
	return err
}

func (fw *Firewall) connected(f family) []netip.Prefix {
	if f.six {
		b, _ := os.ReadFile(fw.proc + "/ipv6_route")
		return connected6(string(b))
	}
	b, _ := os.ReadFile(fw.proc + "/route")
	return connected4(string(b))
}

func (fw *Firewall) opts(f family, s Settings) ruleOpts {
	return ruleOpts{six: f.six, home: homeNets(f.six, s.Ranges, fw.connected(f)), vpnPorts: s.VPNPorts, tailscale: s.Tailscale, relay: s.Relay}
}

// put loads one table, and checks that it's there.
func (fw *Firewall) put(f family, table string, rules []string) error {
	var err error
	for range 3 { // Docker may change the same chains between the look and the load
		var before, after string
		if before, err = fw.list(f, table); err != nil {
			return err
		}
		if err = fw.restore(f, loadScript(table, before, rules)); err != nil {
			continue
		}
		if after, err = fw.list(f, table); err != nil {
			return err
		}
		if hooked(after, table) {
			fw.last[f.cmd+" "+table] = strings.Join(rules, "\n") + "\n\n" + ownLines(after)
			return nil
		}
		err = errors.New("something else keeps changing the firewall")
	}
	return err
}

// Apply puts the lock's rules in place. It can be run again at any time. The problems say what
// isn't cut off; the home network is open whatever happens.
func (fw *Firewall) Apply(s Settings) (problems []string) {
	for _, f := range fw.families() {
		o := fw.opts(f, s)
		if err := fw.put(f, "filter", filterRules(o)); err != nil {
			full := err
			o.plain = true
			if err := fw.put(f, "filter", filterRules(o)); err != nil {
				problems = append(problems, fmt.Sprintf("%s is NOT cut off: %v", f.name, err))
				continue
			}
			if s.Relay || s.Tailscale || len(s.VPNPorts) > 0 {
				problems = append(problems, fmt.Sprintf("%s is cut off, but the relay and Tailscale are too, and a VPN in a container, because this server's firewall can't tell them apart (%v)", f.name, full))
			}
			// what to compare with later: the rules that were asked for
			key := f.cmd + " filter"
			_, own, _ := strings.Cut(fw.last[key], "\n\n")
			fw.last[key] = strings.Join(filterRules(fw.opts(f, s)), "\n") + "\n\n" + own
		}
		if err := fw.put(f, "mangle", mangleRules(o)); err != nil {
			problems = append(problems, fmt.Sprintf("%s: containers may get out for a few seconds when Docker restarts (%v)", f.name, err))
		}
	}
	return problems
}

// InPlace tells whether everything is as Apply left it, and still what the settings and the
// home network ask for.
func (fw *Firewall) InPlace(s Settings) bool {
	for _, f := range fw.families() {
		o := fw.opts(f, s)
		for table, rules := range map[string][]string{"filter": filterRules(o), "mangle": mangleRules(o)} {
			now, err := fw.list(f, table)
			if err != nil || !hooked(now, table) || fw.last[f.cmd+" "+table] != strings.Join(rules, "\n")+"\n\n"+ownLines(now) {
				return false
			}
		}
	}
	return true
}

// On tells whether any of our rules are in the firewall.
func (fw *Firewall) On() bool {
	for _, f := range []family{ipv4, ipv6} {
		for table := range hooks {
			if out, err := fw.list(f, table); err == nil && ownLines(out) != "" {
				return true
			}
		}
	}
	return false
}

// Clear takes all of our rules out, and nothing else.
func (fw *Firewall) Clear() (problems []string) {
	fw.last = map[string]string{}
	for _, f := range []family{ipv4, ipv6} {
		for table := range hooks {
			listing, err := fw.list(f, table)
			if err != nil {
				if f == ipv4 {
					problems = append(problems, fmt.Sprintf("can't read the server's firewall: %v", err))
				}
				continue
			}
			steps := clearSteps(table, listing)
			if len(steps) == 0 || fw.restore(f, "*"+table+"\n"+strings.Join(steps, "\n")+"\nCOMMIT\n") == nil {
				continue
			}
			// all at once didn't work: one by one, as far as it goes
			for _, st := range steps {
				_, _ = fw.run("", f.cmd, append([]string{"-w", "5", "-t", table}, strings.Fields(st)...)...)
			}
			if listing, err = fw.list(f, table); err != nil || ownLines(listing) != "" {
				problems = append(problems, fmt.Sprintf("%s rules are still in the server's firewall (%s table). Restarting the server clears them", f.name, table))
			}
		}
	}
	return problems
}

// Preview is what a lock would load, for the dry run.
func (fw *Firewall) Preview(s Settings) string {
	var b strings.Builder
	for _, f := range fw.families() {
		o := fw.opts(f, s)
		for _, t := range []struct {
			table string
			rules []string
		}{{"filter", filterRules(o)}, {"mangle", mangleRules(o)}} {
			listing, err := fw.list(f, t.table)
			if err != nil {
				fmt.Fprintf(&b, "# %s: can't read the server's firewall: %v\n", f.name, err)
			}
			fmt.Fprintf(&b, "# %s, %s table (%s-restore --noflush)\n%s\n", f.name, t.table, f.cmd, loadScript(t.table, listing, t.rules))
		}
	}
	if len(fw.families()) == 1 {
		b.WriteString("# IPv6 is off on this server, so there is nothing to cut there.\n")
	}
	return b.String()
}
