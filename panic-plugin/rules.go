package main

// The rules of a lock, as text for iptables-restore. Nothing here touches the server.
//
// Traffic is judged by address only. Home addresses (every private range, the networks the
// server is plugged into, and the ranges the owner named) always pass, in both directions;
// everything else is the internet and is cut. So nothing here can cut the home network off: the
// home ranges come first in every chain, and a chain is loaded whole or not at all.
//
// Only chains named S71-PANIC-* are ever written, plus one jump to them at the top of INPUT,
// OUTPUT, FORWARD and Docker's DOCKER-USER.

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

const (
	chainIn  = "S71-PANIC-IN"  // to the server
	chainOut = "S71-PANIC-OUT" // from the server
	chainFwd = "S71-PANIC-FWD" // through the server (containers, VMs): is the sender at home?
	chainDst = "S71-PANIC-DST" // is the destination at home?

	// The plugin's own connection to the relay carries this mark; only root can set one. The top
	// byte, because Tailscale and WireGuard use the lower ones.
	relayMark = "0x53000000/0xff000000"
	// Tailscale marks its own packets, so they don't go round through itself.
	tailscaleMark = "0x80000/0xff0000"
)

var ownChains = []string{chainIn, chainOut, chainFwd, chainDst}

func prefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

var (
	private4 = prefixes("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16")
	private6 = prefixes("fc00::/7", "fe80::/10")
	// only as a sender: a device that has no address yet
	unset4, unset6 = prefixes("0.0.0.0/32"), prefixes("::/128")
	// only as a destination: they don't leave the home network
	many4, many6 = prefixes("224.0.0.0/4", "255.255.255.255/32"), prefixes("ff00::/8")
)

func isPrivate(p netip.Prefix) bool {
	return inside(p, private4) || inside(p, private6)
}

func inside(p netip.Prefix, list []netip.Prefix) bool {
	return slices.ContainsFunc(list, func(h netip.Prefix) bool { return h.Bits() <= p.Bits() && h.Contains(p.Addr()) })
}

// homeNets are the addresses a lock leaves alone, for one IP version.
func homeNets(six bool, named, connected []netip.Prefix) []netip.Prefix {
	out := slices.Clone(private4)
	if six {
		out = slices.Clone(private6)
	}
	for _, p := range slices.Concat(named, connected) {
		if p.Addr().Is6() == six && !inside(p, out) {
			out = append(out, p.Masked())
		}
	}
	return out
}

// tunnelNames are interfaces that lead somewhere else than the home network. What they connect
// to counts as home only when it's a private range or the owner named it.
var tunnelNames = []string{"wg", "tun", "tap", "ppp", "tailscale", "zt"}

func isTunnel(name string) bool {
	return slices.ContainsFunc(tunnelNames, func(t string) bool { return strings.HasPrefix(name, t) })
}

// connected4 and connected6 find the networks the server is plugged into in the kernel's route
// lists (/proc/net/route, /proc/net/ipv6_route): the routes without a gateway. They matter for
// homes whose network has public addresses, which is every home with IPv6.
func connected4(routes string) (out []netip.Prefix) {
	sc := bufio.NewScanner(strings.NewReader(routes))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 8 || f[2] != "00000000" || isTunnel(f[0]) {
			continue
		}
		dst, err1 := strconv.ParseUint(f[1], 16, 32)
		mask, err2 := strconv.ParseUint(f[7], 16, 32)
		if err1 != nil || err2 != nil {
			continue
		}
		var a, m [4]byte
		binary.LittleEndian.PutUint32(a[:], uint32(dst))
		binary.LittleEndian.PutUint32(m[:], uint32(mask))
		bits := 0
		for v := binary.BigEndian.Uint32(m[:]); v&(1<<31) != 0; v <<= 1 {
			bits++
		}
		// nothing as wide as half the internet (some VPNs add 0.0.0.0/1)
		if p := netip.PrefixFrom(netip.AddrFrom4(a), bits); bits >= 16 && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func connected6(routes string) (out []netip.Prefix) {
	sc := bufio.NewScanner(strings.NewReader(routes))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || len(f[0]) != 32 || strings.Trim(f[4], "0") != "" || f[9] == "lo" || isTunnel(f[9]) {
			continue
		}
		b, err := hex.DecodeString(f[0])
		bits, err2 := strconv.ParseUint(f[1], 16, 8)
		if err != nil || err2 != nil || bits < 48 || bits > 128 {
			continue
		}
		p := netip.PrefixFrom(netip.AddrFrom16([16]byte(b)), int(bits))
		if p.Addr().IsMulticast() || p.Addr().IsUnspecified() || slices.Contains(out, p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// ruleOpts is what goes into one table's rules.
type ruleOpts struct {
	six       bool
	home      []netip.Prefix
	vpnPorts  []int // UDP ports a VPN on this server, or in a container, listens on
	tailscale bool
	relay     bool
	plain     bool // without the marks and the polite refusals, for a kernel that lacks them
}

// filterRules are the lines for the filter table.
func filterRules(o ruleOpts) []string {
	unset, many := unset4, many4
	if o.six {
		unset, many = unset6, many6
	}
	var r []string
	add := func(chain, f string, a ...any) { r = append(r, "-A "+chain+" "+fmt.Sprintf(f, a...)) }

	add(chainIn, "-i lo -j RETURN")
	for _, p := range slices.Concat(o.home, unset) {
		add(chainIn, "-s %s -j RETURN", p)
	}
	add(chainOut, "-o lo -j RETURN")
	for _, port := range o.vpnPorts {
		add(chainIn, "-p udp -m udp --dport %d -j RETURN", port)
		add(chainOut, "-p udp -m udp --sport %d -j RETURN", port)
	}
	if !o.plain {
		var marks []string
		if o.relay {
			marks = append(marks, relayMark)
		}
		if o.tailscale {
			marks = append(marks, tailscaleMark)
		}
		for _, m := range marks {
			// remember the connection, so its answers get in, and only those
			add(chainOut, "-m mark --mark %s -j CONNMARK --set-xmark %s", m, relayMark)
			add(chainOut, "-m mark --mark %s -j RETURN", m)
		}
		if len(marks) > 0 {
			add(chainIn, "-m connmark --mark %s -j RETURN", relayMark)
		}
	}
	add(chainIn, "-j DROP")
	add(chainOut, "-g %s", chainDst)
	r = append(r, vpnForward(o)...)
	for _, p := range o.home {
		add(chainFwd, "-s %s -g %s", p, chainDst)
	}
	add(chainFwd, "-j DROP")
	for _, p := range slices.Concat(o.home, many) {
		add(chainDst, "-d %s -j RETURN", p)
	}
	if o.plain {
		add(chainDst, "-j DROP")
	} else {
		// refused, not dropped: programs fail at once instead of hanging, and connections that
		// were open are closed
		add(chainDst, "-p tcp -j REJECT --reject-with tcp-reset")
		add(chainDst, "-j REJECT")
	}
	return r
}

// vpnForward lets a VPN in a container keep working, such as the hub's own tunnel for phones:
// what came in at one of the VPN ports and was passed on to a container, and the answers. A
// container that calls out to such a port itself isn't DNATed, so it stays cut.
func vpnForward(o ruleOpts) (r []string) {
	if o.plain {
		return nil
	}
	for _, port := range o.vpnPorts {
		r = append(r, fmt.Sprintf("-A %s -p udp -m conntrack --ctstate DNAT --ctorigdstport %d -j RETURN", chainFwd, port))
	}
	return r
}

// mangleRules are the lines for the mangle table: the same check for traffic through the server,
// one step earlier. Docker puts its own rules above ours when it starts, and nobody else writes
// in this chain, so there isn't a moment when a container gets out.
func mangleRules(o ruleOpts) []string {
	many := many4
	if o.six {
		many = many6
	}
	r := vpnForward(o)
	for _, p := range o.home {
		r = append(r, fmt.Sprintf("-A %s -s %s -g %s", chainFwd, p, chainDst))
	}
	r = append(r, "-A "+chainFwd+" -j DROP")
	for _, p := range slices.Concat(o.home, many) {
		r = append(r, fmt.Sprintf("-A %s -d %s -j RETURN", chainDst, p))
	}
	return append(r, "-A "+chainDst+" -j DROP")
}

// hook is a place where traffic is sent to one of our chains. DOCKER-USER is there only once
// Docker has run.
type hook struct{ from, to string }

var hooks = map[string][]hook{
	"filter": {{"INPUT", chainIn}, {"OUTPUT", chainOut}, {"FORWARD", chainFwd}, {"DOCKER-USER", chainFwd}},
	"mangle": {{"FORWARD", chainFwd}},
}

func hasChain(listing, chain string) bool {
	return strings.Contains("\n"+listing+"\n", "\n-N "+chain+"\n") || strings.Contains("\n"+listing, "\n-P "+chain+" ")
}

// jumps counts our jumps in a chain, and tells whether the first rule is one, from what
// "iptables -S" printed.
func jumps(listing string, h hook) (n int, first bool) {
	i := 0
	for _, l := range strings.Split(listing, "\n") {
		if !strings.HasPrefix(l, "-A "+h.from+" ") {
			continue
		}
		if strings.TrimSpace(l) == "-A "+h.from+" -j "+h.to {
			n++
			first = first || i == 0
		}
		i++
	}
	return n, first
}

func hooked(listing, table string) bool {
	for _, h := range hooks[table] {
		if n, first := jumps(listing, h); hasChain(listing, h.from) && (n != 1 || !first) {
			return false
		}
	}
	return true
}

// loadScript fills our chains and puts the jumps first. iptables-restore does all of it or
// nothing.
func loadScript(table, listing string, rules []string) string {
	s := []string{"*" + table}
	for _, c := range ownChains {
		if slices.ContainsFunc(rules, func(r string) bool { return strings.HasPrefix(r, "-A "+c+" ") }) {
			s = append(s, ":"+c+" - [0:0]")
		}
	}
	s = append(s, rules...)
	for _, h := range hooks[table] {
		n, first := jumps(listing, h)
		if !hasChain(listing, h.from) || n == 1 && first {
			continue
		}
		for range n {
			s = append(s, "-D "+h.from+" -j "+h.to)
		}
		s = append(s, "-I "+h.from+" 1 -j "+h.to)
	}
	return strings.Join(append(s, "COMMIT", ""), "\n")
}

// clearSteps take our jumps out first, which lets traffic through again, and then our chains.
func clearSteps(table, listing string) (steps []string) {
	for _, h := range hooks[table] {
		n, _ := jumps(listing, h)
		for range n {
			steps = append(steps, "-D "+h.from+" -j "+h.to)
		}
	}
	for _, do := range []string{"-F ", "-X "} {
		for _, c := range ownChains {
			if hasChain(listing, c) {
				steps = append(steps, do+c)
			}
		}
	}
	return steps
}

// ownLines are our chains as iptables printed them.
func ownLines(listing string) string {
	var out []string
	for _, l := range strings.Split(listing, "\n") {
		if slices.ContainsFunc(ownChains, func(c string) bool { return strings.HasPrefix(l, "-A "+c+" ") || l == "-N "+c }) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
