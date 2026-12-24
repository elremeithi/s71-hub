package main

// The lock on real networks: a server, a PC, a phone on a VPN, a container and a host on the
// internet, each in its own network namespace, with the real iptables. It needs root, ip
// (iproute2) and iptables; without them it is skipped, and says so. Nothing outside the test's
// own namespaces is touched.
//
// Run by hand:  sudo go test -run Netns -v .

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	switch os.Getenv("S71P_HELPER") {
	case "":
		os.Exit(m.Run())
	case "main":
		main()
	case "listen":
		helperListen(os.Args[1:])
	case "dial":
		helperDial(os.Args[1:])
	}
}

// helperListen greets on tcp:port and echoes on udp:port.
func helperListen(on []string) {
	for _, v := range on {
		kind, port, _ := strings.Cut(v, ":")
		if kind == "udp" {
			c, err := net.ListenPacket("udp", ":"+port)
			if err != nil {
				fmt.Println(err)
				os.Exit(1)
			}
			go func() {
				b := make([]byte, 100)
				for {
					if n, from, err := c.ReadFrom(b); err == nil {
						_, _ = c.WriteTo(b[:n], from)
					}
				}
			}()
			continue
		}
		l, err := net.Listen("tcp", ":"+port)
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		go func() {
			for {
				if c, err := l.Accept(); err == nil {
					go func() { _, _ = io.Copy(c, c) }()
				}
			}
		}()
	}
	fmt.Println("ready")
	select {}
}

// helperDial connects, and then echoes a line for every line on its input.
func helperDial(a []string) {
	d := net.Dialer{Timeout: 1500 * time.Millisecond}
	if len(a) > 2 && a[2] == "marked" {
		d = *markedDialer()
		d.Timeout = 1500 * time.Millisecond
	}
	start := time.Now()
	c, err := d.Dial(a[0], a[1])
	if err != nil {
		fmt.Printf("no %v after %v\n", err, time.Since(start).Round(10*time.Millisecond))
		return
	}
	in := bufio.NewScanner(os.Stdin)
	b := make([]byte, 100)
	for in.Scan() {
		_ = c.SetDeadline(time.Now().Add(1500 * time.Millisecond))
		_, err := c.Write([]byte("hello"))
		if err == nil {
			_, err = c.Read(b)
		}
		if err != nil {
			fmt.Printf("no %v\n", err)
			continue
		}
		fmt.Println("yes")
	}
}

type netLab struct {
	t   *testing.T
	dir string
	env []string
}

func (n *netLab) cmd(ns, helper string, args ...string) *exec.Cmd {
	self, _ := os.Executable()
	c := exec.Command("ip", append([]string{"netns", "exec", ns, self}, args...)...)
	c.Env = append(append(os.Environ(), n.env...), "S71P_HELPER="+helper)
	return c
}

func (n *netLab) sh(script string) string {
	n.t.Helper()
	c := exec.Command("bash", "-euc", script)
	c.Env = append(os.Environ(), n.env...)
	out, err := c.CombinedOutput()
	if err != nil {
		n.t.Fatalf("%v\n%s\n%s", err, script, out)
	}
	return string(out)
}

func (n *netLab) srv(script string) string {
	n.t.Helper()
	// The service may be busy with the firewall just then: wait for it, as Docker does.
	const wait = `iptables() { command iptables -w 20 "$@"; }; ip6tables() { command ip6tables -w 20 "$@"; }; `
	return n.sh("ip netns exec srv bash -euc '" + wait + script + "'")
}

func (n *netLab) panic(args ...string) string {
	n.t.Helper()
	out, err := n.cmd("srv", "main", args...).CombinedOutput()
	if err != nil {
		n.t.Fatalf("s71-panic %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// can tells whether one can talk to another now.
func (n *netLab) can(from, network, to string, how ...string) (bool, string) {
	c := n.cmd(from, "dial", append([]string{network, to}, how...)...)
	c.Stdin = strings.NewReader("\n")
	out, _ := c.CombinedOutput()
	return strings.HasPrefix(string(out), "yes"), strings.TrimSpace(string(out))
}

func (n *netLab) expect(want bool, what, from, network, to string, how ...string) {
	n.t.Helper()
	got, out := n.can(from, network, to, how...)
	if got != want {
		n.t.Errorf("%s: got %v, want %v (%s to %s: %s)", what, got, want, from, to, out)
	} else {
		n.t.Logf("%-52s %v", what, map[bool]string{true: "passes", false: "cut"}[got])
	}
}

func (n *netLab) start(c *exec.Cmd) (io.WriteCloser, *bufio.Reader) {
	n.t.Helper()
	in, _ := c.StdinPipe()
	out, _ := c.StdoutPipe()
	c.Stderr = os.Stderr
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := c.Start(); err != nil {
		n.t.Fatal(err)
	}
	n.t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	return in, bufio.NewReader(out)
}

const labNet = `
mount -t tmpfs none /run
for n in srv pc rtr inet ct vpn; do ip netns add $n; ip -n $n link set lo up; done
ip link add sw type bridge; ip link set sw up
plug() { ip link add $1-p type veth peer name $2 netns $1; ip link set $1-p master sw up; ip -n $1 addr add $3 dev $2; ip -n $1 link set $2 up; }
plug srv eth0 192.168.1.10/24
plug pc eth0 192.168.1.50/24
plug rtr eth0 192.168.1.1/24
ip link add w0 netns rtr type veth peer name eth0 netns inet
ip -n rtr addr add 203.0.113.1/24 dev w0; ip -n rtr link set w0 up
ip -n inet addr add 203.0.113.9/24 dev eth0; ip -n inet link set eth0 up
ip -n srv route add default via 192.168.1.1
ip -n pc route add default via 192.168.1.1
ip -n inet route add default via 203.0.113.1
ip -n srv link add docker0 type bridge; ip -n srv addr add 172.17.0.1/16 dev docker0; ip -n srv link set docker0 up
ip link add ct0 netns srv type veth peer name eth0 netns ct
ip -n srv link set ct0 master docker0 up
ip -n ct addr add 172.17.0.2/16 dev eth0; ip -n ct link set eth0 up; ip -n ct route add default via 172.17.0.1
ip link add tailscale0 netns srv type veth peer name eth0 netns vpn
ip -n srv addr add 100.64.0.1/32 dev tailscale0; ip -n srv link set tailscale0 up; ip -n srv route add 100.64.0.0/10 dev tailscale0
ip -n vpn addr add 100.64.0.2/10 dev eth0; ip -n vpn link set eth0 up; ip -n vpn route add default via 100.64.0.1 dev eth0
for n in srv rtr; do ip netns exec $n sh -c 'echo 1 > /proc/sys/net/ipv4/ip_forward'; done
if [ -e /proc/net/if_inet6 ]; then
  for n in srv pc rtr inet ct vpn; do ip netns exec $n sh -c 'echo 0 > /proc/sys/net/ipv6/conf/all/disable_ipv6; for f in /proc/sys/net/ipv6/conf/*/accept_dad; do echo 0 > $f; done'; done
  ip -n srv addr add 2001:db8:1::10/64 dev eth0 nodad; ip -n pc addr add 2001:db8:1::50/64 dev eth0 nodad; ip -n rtr addr add 2001:db8:1::1/64 dev eth0 nodad
  ip -n rtr addr add 2001:db8:9::1/64 dev w0 nodad; ip -n inet addr add 2001:db8:9::9/64 dev eth0 nodad
  ip -n srv -6 route add default via 2001:db8:1::1; ip -n pc -6 route add default via 2001:db8:1::1; ip -n inet -6 route add default via 2001:db8:9::1
  ip -n srv addr add fd17::1/64 dev docker0 nodad; ip -n ct addr add fd17::2/64 dev eth0 nodad; ip -n ct -6 route add default via fd17::1
  ip -n inet -6 route add fd17::/64 via 2001:db8:9::1; ip -n rtr -6 route add fd17::/64 via 2001:db8:1::10; ip -n pc -6 route add fd17::/64 via 2001:db8:1::10
  for n in srv rtr; do ip netns exec $n sh -c 'echo 1 > /proc/sys/net/ipv6/conf/all/forwarding'; done
fi
`

// dockerRules are the rules Docker makes when it starts (the shape of Docker 28), with a
// container published on port 8080, and its VPN on UDP port 51821. Docker puts its jumps at the top of FORWARD.
const dockerRules = `
iptables -t nat -N DOCKER 2>/dev/null || iptables -t nat -F DOCKER
iptables -t nat -C PREROUTING -m addrtype --dst-type LOCAL -j DOCKER 2>/dev/null || iptables -t nat -A PREROUTING -m addrtype --dst-type LOCAL -j DOCKER
iptables -t nat -C POSTROUTING -s 172.17.0.0/16 ! -o docker0 -j MASQUERADE 2>/dev/null || iptables -t nat -A POSTROUTING -s 172.17.0.0/16 ! -o docker0 -j MASQUERADE
iptables -t nat -A DOCKER ! -i docker0 -p tcp --dport 8080 -j DNAT --to 172.17.0.2:80
iptables -t nat -A DOCKER ! -i docker0 -p udp --dport 51821 -j DNAT --to 172.17.0.2:51820
iptables -N DOCKER-USER 2>/dev/null || true
iptables -N DOCKER-FORWARD 2>/dev/null || iptables -F DOCKER-FORWARD
iptables -A DOCKER-FORWARD -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
iptables -A DOCKER-FORWARD -i docker0 -j ACCEPT
iptables -A DOCKER-FORWARD -o docker0 -j ACCEPT
iptables -D FORWARD -j DOCKER-FORWARD 2>/dev/null || true
iptables -D FORWARD -j DOCKER-USER 2>/dev/null || true
iptables -I FORWARD -j DOCKER-FORWARD
iptables -I FORWARD -j DOCKER-USER
iptables -P FORWARD DROP
`

const otherRules = `
iptables -N WIREGUARD; iptables -A WIREGUARD -j RETURN; iptables -A FORWARD -j WIREGUARD
iptables -A INPUT -p tcp --dport 9999 -j DROP
iptables -t mangle -A FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
`

// The IPv6 side: a DOCKER-USER chain as Docker makes with IPv6 on, and somebody else's rules.
const rules6 = `
ip6tables -N DOCKER-USER; ip6tables -A FORWARD -j DOCKER-USER
ip6tables -A INPUT -p tcp --dport 9999 -j DROP
ip6tables -t mangle -A FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
`

func TestNetns(t *testing.T) {
	if os.Getenv("S71P_INSIDE") == "" {
		for _, need := range []string{"ip", "iptables", "unshare"} {
			if _, err := exec.LookPath(need); err != nil {
				t.Skipf("NOT TESTED on real networks: no %s here", need)
			}
		}
		if out, err := exec.Command("unshare", "-n", "-m", "true").CombinedOutput(); err != nil {
			t.Skipf("NOT TESTED on real networks: can't make a network namespace (%s); run it as root", bytes.TrimSpace(out))
		}
		self, _ := os.Executable()
		for _, kind := range []string{"legacy", "nft"} {
			t.Run(kind, func(t *testing.T) {
				// iptables is whichever of the two kinds is being tried
				bin := t.TempDir()
				for _, c := range []string{"iptables", "ip6tables"} {
					for _, tail := range []string{"", "-restore", "-save"} {
						p, err := exec.LookPath(c + "-" + kind + tail)
						if err != nil {
							t.Skipf("NOT TESTED with iptables-%s: it isn't here", kind)
						}
						if err := os.Symlink(p, filepath.Join(bin, c+tail)); err != nil {
							t.Fatal(err)
						}
					}
				}
				c := exec.Command("unshare", "-n", "-m", "--propagation", "private", self, "-test.run", "^TestNetns$", "-test.v")
				c.Env = append(os.Environ(), "S71P_INSIDE=1", "PATH="+bin+":"+os.Getenv("PATH"))
				out, err := c.CombinedOutput()
				t.Logf("%s", out)
				if err != nil {
					t.Fatal(err)
				}
			})
		}
		return
	}

	n := &netLab{t: t, dir: t.TempDir()}
	n.env = []string{"S71P_BOOT=" + n.dir + "/boot", "S71P_RUN=" + n.dir + "/run", "S71P_TEMPLATES=" + n.dir + "/tpl", "S71P_PLUGIN=" + n.dir, "S71P_NOTIFY=/nowhere"}
	n.sh(labNet)
	n.srv(dockerRules + otherRules)
	six := false
	if _, err := os.Stat("/proc/net/if_inet6"); err == nil {
		six = true
	} else {
		t.Log("NOT TESTED over IPv6: it's off in this kernel")
	}
	for _, x := range []struct{ ns, on string }{{"srv", "tcp:22 udp:51820 udp:5353"}, {"pc", "tcp:445"}, {"inet", "tcp:443 udp:443 udp:51821"}, {"ct", "tcp:80 udp:51820"}, {"vpn", "tcp:445"}} {
		_, out := n.start(n.cmd(x.ns, "listen", strings.Fields(x.on)...))
		if l, _ := out.ReadString('\n'); l != "ready\n" {
			t.Fatalf("%s: %s", x.ns, l)
		}
	}
	if six {
		n.srv(rules6)
		// the first packets are lost while the new networks find each other's addresses
		for _, x := range [][2]string{{"inet", "[2001:db8:1::10]:22"}, {"inet", "[fd17::2]:80"}, {"ct", "[2001:db8:9::9]:443"}, {"pc", "[fd17::2]:80"}} {
			for range 10 {
				if ok, _ := n.can(x[0], "tcp", x[1]); ok {
					break
				}
			}
		}
	}
	save := func() string {
		s := n.srv("iptables-save | grep -v ^#; if [ -e /proc/net/if_inet6 ]; then ip6tables-save | grep -v ^#; fi")
		var keep []string
		for _, l := range strings.Split(s, "\n") { // counters change by themselves
			if i := strings.LastIndex(l, " ["); i > 0 && strings.HasPrefix(l, ":") {
				l = l[:i]
			}
			keep = append(keep, l)
		}
		return strings.Join(keep, "\n")
	}

	home := func(state string) {
		n.expect(true, state+": the server itself", "srv", "tcp", "127.0.0.1:22")
		n.expect(true, state+": PC to the server", "pc", "tcp", "192.168.1.10:22")
		n.expect(true, state+": PC to the hub (a container)", "pc", "tcp", "192.168.1.10:8080")
		n.expect(true, state+": the server to a PC", "srv", "tcp", "192.168.1.50:445")
		n.expect(true, state+": a container to a PC", "ct", "tcp", "192.168.1.50:445")
		n.expect(true, state+": a container to the server", "ct", "tcp", "172.17.0.1:22")
		n.expect(true, state+": the PC to the internet", "pc", "tcp", "203.0.113.9:443")
		if six {
			n.expect(true, state+": PC to the server, IPv6", "pc", "tcp", "[2001:db8:1::10]:22")
			n.expect(true, state+": a container to a PC, IPv6", "ct", "tcp", "[2001:db8:1::50]:445")
			n.expect(true, state+": PC to a container, IPv6", "pc", "tcp", "[fd17::2]:80")
		}
	}
	internet := func(state string, open bool) {
		n.expect(open, state+": the internet to the server", "inet", "tcp", "192.168.1.10:22")
		n.expect(open, state+": the internet to the hub", "inet", "tcp", "192.168.1.10:8080")
		n.expect(open, state+": the internet to the server, UDP", "inet", "udp", "192.168.1.10:5353")
		n.expect(open, state+": the server to the internet", "srv", "tcp", "203.0.113.9:443")
		n.expect(open, state+": the server to the internet, UDP", "srv", "udp", "203.0.113.9:443")
		n.expect(open, state+": a container to the internet", "ct", "tcp", "203.0.113.9:443")
		if six {
			n.expect(open, state+": the internet to the server, IPv6", "inet", "tcp", "[2001:db8:1::10]:22")
			n.expect(open, state+": the internet to a container, IPv6", "inet", "tcp", "[fd17::2]:80")
			n.expect(open, state+": the server to the internet, IPv6", "srv", "tcp", "[2001:db8:9::9]:443")
			n.expect(open, state+": a container to the internet, IPv6", "ct", "tcp", "[2001:db8:9::9]:443")
		}
	}

	home("before")
	internet("before", true)
	n.expect(true, "before: VPN to the server", "vpn", "tcp", "192.168.1.10:22")
	n.expect(true, "before: a VPN in a container", "inet", "udp", "192.168.1.10:51821")
	n.expect(true, "before: a container to someone's VPN", "ct", "udp", "203.0.113.9:51821")
	clean := save()

	// The dry run changes nothing.
	if out := n.panic("lock", "--dry-run"); !strings.Contains(out, "-A S71-PANIC-IN -i lo -j RETURN") || !strings.Contains(out, "-I DOCKER-USER 1 -j S71-PANIC-FWD") {
		t.Fatalf("dry run:\n%s", out)
	}
	if save() != clean {
		t.Fatal("the dry run changed the firewall")
	}

	// Connections that are open when the lock comes.
	hold := func(from, to string) func(want bool, what string) {
		in, out := n.start(n.cmd(from, "dial", "tcp", to))
		ask := func(want bool, what string) {
			t.Helper()
			_, _ = io.WriteString(in, "\n")
			if l, _ := out.ReadString('\n'); strings.HasPrefix(l, "yes") != want {
				t.Errorf("%s: want %v, got %q", what, want, l)
			} else {
				t.Logf("%-52s %v", what, map[bool]string{true: "passes", false: "cut"}[want])
			}
		}
		ask(true, "before: an open connection from "+from)
		return ask
	}
	fromPC, fromInet := hold("pc", "192.168.1.10:22"), hold("inet", "192.168.1.10:22")
	toInet, ctToInet := hold("srv", "203.0.113.9:443"), hold("ct", "203.0.113.9:443")
	pc6, toInet6 := fromPC, toInet
	if six {
		pc6, toInet6 = hold("pc", "[2001:db8:1::10]:22"), hold("srv", "[2001:db8:9::9]:443")
	}

	t.Log(n.panic("lock", "-y"))
	home("locked")
	internet("locked", false)
	fromPC(true, "locked: a connection the PC had open")
	fromInet(false, "locked: a connection the internet had open")
	toInet(false, "locked: a connection the server had open")
	ctToInet(false, "locked: a connection a container had open")
	if six {
		pc6(true, "locked: a connection the PC had open, IPv6")
		toInet6(false, "locked: a connection the server had open, IPv6")
		n.expect(true, "locked: the relay connection (marked), IPv6", "srv", "tcp", "[2001:db8:9::9]:443", "marked")
		if s := n.srv("ip6tables -S"); !strings.Contains(s, "-A DOCKER-USER -j S71-PANIC-FWD") {
			t.Errorf("not in DOCKER-USER, IPv6:\n%s", s)
		}
	}
	n.expect(false, "locked: a VPN that isn't in the settings", "vpn", "tcp", "192.168.1.10:22")
	n.expect(false, "locked: a VPN's port that isn't in the settings", "inet", "udp", "192.168.1.10:51820")
	n.expect(false, "locked: the same, in a container", "inet", "udp", "192.168.1.10:51821")
	n.expect(true, "locked: the relay connection (marked)", "srv", "tcp", "203.0.113.9:443", "marked")
	if _, out := n.can("srv", "tcp", "203.0.113.9:443"); !strings.Contains(out, "refused after 0s") && !strings.Contains(out, "refused after 10ms") {
		t.Errorf("programs on the server should fail at once, not hang: %s", out)
	}

	// Again, and with other settings: still one jump each.
	n.panic("settings", "RANGES=100.64.0.0/10", "VPN_PORTS=51820 51821", "RELAY=no")
	n.panic("lock", "-y")
	n.expect(true, "locked: a VPN you named", "vpn", "tcp", "192.168.1.10:22")
	n.expect(true, "locked: that VPN to a container", "vpn", "tcp", "172.17.0.2:80")
	n.expect(true, "locked: a VPN port you named", "inet", "udp", "192.168.1.10:51820")
	n.expect(true, "locked: a port you named, in a container", "inet", "udp", "192.168.1.10:51821")
	n.expect(false, "locked: a container calling out to such a port", "ct", "udp", "203.0.113.9:51821")
	n.expect(false, "locked: that container, elsewhere", "ct", "tcp", "203.0.113.9:443")
	n.expect(false, "locked: the internet to that container's other port", "inet", "tcp", "192.168.1.10:8080")
	n.expect(false, "locked: another UDP port", "inet", "udp", "192.168.1.10:5353")
	n.expect(false, "locked, relay off: a marked connection", "srv", "tcp", "203.0.113.9:443", "marked")
	if s := n.srv("iptables -S; iptables -t mangle -S"); strings.Count(s, "-j S71-PANIC-IN\n") != 1 || strings.Count(s, "-j S71-PANIC-FWD\n") != 3 {
		t.Errorf("jumps:\n%s", s)
	}

	// Docker starting again puts its rules above ours, and there's a moment before the service
	// sees it: nothing gets out then either.
	n.srv("iptables -D FORWARD -j DOCKER-USER; iptables -F DOCKER-USER; iptables -X DOCKER-USER")
	n.srv(dockerRules)
	n.expect(false, "Docker just restarted: a container to the internet", "ct", "tcp", "203.0.113.9:443")
	n.expect(false, "Docker just restarted: the internet to the hub", "inet", "tcp", "192.168.1.10:8080")

	// The service puts back what goes missing.
	svc := n.cmd("srv", "main", "service")
	svc.Stdout = os.Stderr
	svc.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() { _ = svc.Process.Kill(); _ = svc.Wait() }
	defer stop()
	first := func(chain string) string {
		return n.srv("iptables -S " + chain + " | grep -- ^-A | head -1")
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if ok() {
				t.Logf("%-52s yes", what)
				return
			}
		}
		t.Errorf("%s: no\n%s", what, n.srv("iptables -S; iptables -t mangle -S"))
	}
	wait("the rules are first again, in DOCKER-USER too", func() bool {
		return strings.Contains(first("FORWARD"), "S71-PANIC-FWD") && strings.Contains(first("DOCKER-USER"), "S71-PANIC-FWD")
	})
	n.srv("iptables -F INPUT; iptables -F S71-PANIC-OUT; iptables -A INPUT -p tcp --dport 9999 -j DROP")
	wait("rules someone flushed come back", func() bool {
		return strings.Contains(first("INPUT"), "S71-PANIC-IN") && strings.Contains(n.srv("iptables -S S71-PANIC-OUT"), "-g S71-PANIC-DST")
	})
	if six {
		n.srv("ip6tables -F INPUT; ip6tables -F S71-PANIC-OUT; ip6tables -A INPUT -p tcp --dport 9999 -j DROP")
		wait("and the IPv6 ones", func() bool {
			s := n.srv("ip6tables -S")
			return strings.Contains(s, "-A INPUT -j S71-PANIC-IN\n") && strings.Contains(s, "-g S71-PANIC-DST")
		})
	}
	home("locked, repaired")
	internet("locked, repaired", false)

	// Unlocking leaves everyone else's rules as they were.
	n.panic("firewall-off")
	home("unlocked")
	internet("unlocked", true)
	if now := save(); now != clean {
		t.Errorf("other rules changed.\nbefore:\n%s\nafter:\n%s", clean, now)
	}

	// Up when the time is over, by the service.
	n.panic("settings", "RELAY=yes", "RANGES=", "VPN_PORTS=")
	n.panic("lock", "-y", "--for", "1m")
	n.expect(false, "locked for a while", "srv", "tcp", "203.0.113.9:443")
	_ = os.WriteFile(n.dir+"/run/lock.json", []byte(fmt.Sprintf(`{"locked":true,"since":1,"until":%d}`, time.Now().Add(2*time.Second).UnixMilli())), 0o600)
	wait("a timed lock ends by itself", func() bool { ok, _ := n.can("srv", "tcp", "203.0.113.9:443"); return ok })

	// After a restart: no rules, nothing in /var/run, and the lock on the flash drive.
	n.panic("lock", "-y")
	stop()
	both := "iptables"
	if six {
		both = "iptables ip6tables"
	}
	n.srv("for ipt in " + both + "; do for c in INPUT OUTPUT FORWARD DOCKER-USER; do $ipt -F $c; done; $ipt -t mangle -F FORWARD; for t in filter mangle; do for c in IN OUT FWD DST; do $ipt -t $t -F S71-PANIC-$c 2>/dev/null || true; done; for c in IN OUT FWD DST; do $ipt -t $t -X S71-PANIC-$c 2>/dev/null || true; done; done; $ipt -P FORWARD ACCEPT; done")
	_ = os.RemoveAll(n.dir + "/run")
	n.expect(true, "restarted, before the plugin", "srv", "tcp", "203.0.113.9:443")
	n.panic("apply")
	n.expect(false, "restarted: locked again", "srv", "tcp", "203.0.113.9:443")
	if six {
		n.expect(false, "restarted: locked again, IPv6", "srv", "tcp", "[2001:db8:9::9]:443")
	}
	n.expect(true, "restarted: PC to the server", "pc", "tcp", "192.168.1.10:22")
	n.panic("firewall-off")

	// Something fails halfway: the home network stays open, and it says what isn't cut.
	bad := filepath.Join(n.dir, "bad")
	_ = os.MkdirAll(bad, 0o755)
	real, _ := exec.LookPath("iptables-restore")
	real, _ = filepath.EvalSymlinks(real)
	for _, x := range []struct{ name, script, want string }{
		{"nothing loads", "#!/bin/sh\necho 'iptables-restore: line 7 failed' >&2\nexit 1\n", "IPv4 is NOT cut off: iptables-restore: line 7 failed"},
		{"no marks", "#!/bin/bash\nin=$(cat)\ncase \"$in\" in *CONNMARK*) echo 'no CONNMARK here' >&2; exit 1;; esac\nprintf '%s\\n' \"$in\" | exec -a iptables-restore " + real + " \"$@\"\n", "the relay and Tailscale are too"},
	} {
		_ = os.WriteFile(filepath.Join(bad, "iptables-restore"), []byte(x.script), 0o755)
		c := n.cmd("srv", "main", "lock", "-y")
		c.Env = append(c.Env, "PATH="+bad+":"+os.Getenv("PATH"))
		out, err := c.CombinedOutput()
		if err == nil || !strings.Contains(string(out), x.want) {
			t.Errorf("%s: %v\n%s", x.name, err, out)
		}
		n.expect(true, x.name+": PC to the server", "pc", "tcp", "192.168.1.10:22")
		n.expect(x.name == "nothing loads", x.name+": the server to the internet", "srv", "tcp", "203.0.113.9:443")
		n.panic("firewall-off")
	}
	internet("the end", true)
}
