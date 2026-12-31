package main

// Activity: what the Unraid server the hub runs on is busy with (mover, parity, file sharing,
// containers, VMs, anything else). The Unraid API has no process list, so the hub reads the
// server's process table from /proc, mounted read-only at /host/proc (HUB_HOST_PROC), and sums it
// up per activity. Disk I/O of processes that do not run as root, and the address of the computer
// an SMB session serves, also need CAP_SYS_PTRACE; without it those parts are missing.
// Only stat, io, cgroup, cmdline, fd links, net/dev and net/tcp are read; never mem or environ.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type procSample struct {
	ticks  uint64 // utime + stime
	rd, wr uint64 // bytes from and to storage (io: read_bytes, write_bytes)
	calls  uint64 // bytes through read and write calls (io: rchar + wchar), network included
	io     bool
}

type procInfo struct {
	name, kind, ref string
	mem             uint64
}

// ActivityGroup is one thing the server is doing: the mover, a file-sharing session from one
// computer, one container, one VM, or other programs grouped by name.
type ActivityGroup struct {
	Kind  string  `json:"kind"`          // mover, array, smb, nfs, shares, container, vm, kernel, other
	Ref   string  `json:"ref,omitempty"` // computer address, container id, VM name or program name
	Name  string  `json:"name"`          // busiest program in the group
	Count int     `json:"count"`         // programs in the group
	CPU   float64 `json:"cpu"`           // percent of the whole CPU
	Mem   uint64  `json:"mem"`           // resident memory, bytes
	Read  float64 `json:"read"`          // bytes per second from storage
	Write float64 `json:"write"`         // bytes per second to storage
	Calls float64 `json:"calls"`         // bytes per second through read/write calls
}

type ActivityDisk struct {
	Dev   string  `json:"dev"`
	Read  float64 `json:"read"`
	Write float64 `json:"write"`
	Busy  float64 `json:"busy"` // percent of the time it was working
}

// ActivityNet is what the server's network cards carry, in bytes per second.
type ActivityNet struct {
	In  float64 `json:"in"`
	Out float64 `json:"out"`
}

// shareConn is a computer connected to the file shares, as the server's own table of connections
// has it. Bytes that wait in one, either way, mean that it's in use this moment.
type shareConn struct {
	addr    string
	nfs     bool
	in, out bool
}

type Activity struct {
	Available        bool                `json:"available"`
	Reason           string              `json:"reason,omitempty"`
	FullIO           bool                `json:"fullIO"` // every program's I/O was readable
	At               int64               `json:"at"`
	Seconds          float64             `json:"seconds"` // sampling window
	Groups           []ActivityGroup     `json:"groups"`
	Disks            []ActivityDisk      `json:"disks"`
	Net              *ActivityNet        `json:"net,omitempty"`
	ArrayDriverKnown bool                `json:"arrayDriverKnown"`
	ArrayOperation   *HostArrayOperation `json:"arrayOperation,omitempty"`
	Alert            *GuardAlert         `json:"alert,omitempty"`    // ransomware-like activity, from the background guard
	Transfer         *Transfer           `json:"transfer,omitempty"` // a large file transfer that's going on (transfers.go)
	Earlier          int                 `json:"transfers"`          // how many there have been

	conns   []shareConn // computers connected to the shares
	sharing float64     // processor time the file sharing took, in percent of one core
	mover   bool        // it runs, busy or not
	tot     hostTotals
}

// hostTotals are the server's own counters since it started. Whoever adds up what went by takes
// these: a sample only covers the time since the one before, which another page may have asked for.
type hostTotals struct {
	disk map[string]diskCount
	net  *[2]uint64 // in, out
}

type diskCount struct{ rd, wr, ms uint64 } // bytes, bytes, milliseconds at work

type Sampler struct {
	root string
	mu   sync.Mutex
	at   time.Time
	cpu  uint64 // jiffies of all CPUs together
	prev map[int]procSample
	tot  hostTotals
	last *Activity
}

func newSampler() *Sampler { return &Sampler{root: env("HUB_HOST_PROC", "/host/proc")} }

var (
	// "/docker/<id>", "docker-<id>.scope", or "/../<id>" when the hub's container has its own view of
	// the groups (the default with cgroup v2) and sees the others beside it.
	dockerID = regexp.MustCompile(`(?:docker[-/]|/\.\./)([0-9a-f]{64})`)
	guestRe  = regexp.MustCompile(`guest=([^,\x00]+)`)
	diskRe   = regexp.MustCompile(`^(sd[a-z]+|nvme\d+n\d+|md\d+(p\d+)?|dm-\d+|vd[a-z]+)$`)
	mdThread = regexp.MustCompile(`^(unraidd|mdrecoveryd|md\d+_|mdresync)`)
)

func (s *Sampler) apiActivity(w http.ResponseWriter, g *Guard, t *Transfers) {
	a, err := s.Sample()
	if err != nil {
		writeJSON(w, http.StatusOK, &Activity{Reason: err.Error()})
		return
	}
	c := *a // the sample is shared; add the guard's state to a copy
	c.Alert, c.Transfer, c.Earlier = g.State(), t.Now(), t.Kept()
	writeJSON(w, http.StatusOK, &c)
}

type activityErr struct{ s string }

func (e *activityErr) Error() string { return e.s }

var errNoProc = &activityErr{"The server's process list is not available. In the container settings, map /proc to /host/proc (read only)."}

// Sample returns the activity since the previous sample. Samples are taken on request and reused
// for a second, so several open pages cost the same as one.
func (s *Sampler) Sample() (*Activity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last != nil && time.Since(s.at) < time.Second {
		return s.last, nil
	}
	if _, err := os.Stat(filepath.Join(s.root, "1", "stat")); err != nil {
		return nil, errNoProc
	}
	if s.prev == nil || time.Since(s.at) > time.Minute {
		s.take() // first look, or an old baseline: measure over a short window
		time.Sleep(time.Second)
	}
	prevAt, prevCPU, prev, prevTot := s.at, s.cpu, s.prev, s.tot
	cur, info, fullIO := s.take()
	secs := s.at.Sub(prevAt).Seconds()
	cpuTotal := float64(s.cpu - prevCPU)
	a := &Activity{Available: true, At: s.at.UnixMilli(), Seconds: secs, FullIO: fullIO, tot: s.tot, conns: s.shareConns()}
	var priorArray *HostArrayOperation
	if s.last != nil {
		priorArray = s.last.ArrayOperation
	}
	a.ArrayOperation, a.ArrayDriverKnown = readHostArray(s.root, priorArray, s.at)

	groups := map[string]*ActivityGroup{}
	best := map[string]float64{}
	for pid, c := range cur {
		in := info[pid]
		a.mover = a.mover || in.kind == "mover"
		p, seen := prev[pid]
		var g ActivityGroup
		if seen {
			if cpuTotal > 0 && c.ticks >= p.ticks {
				g.CPU = float64(c.ticks-p.ticks) / cpuTotal * 100
				if in.kind == "smb" || in.kind == "nfs" {
					a.sharing += float64(c.ticks-p.ticks) / secs // 100 ticks a second
				}
			}
			if c.io && p.io && c.rd >= p.rd && c.wr >= p.wr && c.calls >= p.calls {
				g.Read, g.Write, g.Calls = float64(c.rd-p.rd)/secs, float64(c.wr-p.wr)/secs, float64(c.calls-p.calls)/secs
			}
		}
		key := in.kind + "\x00" + in.ref
		t := groups[key]
		if t == nil {
			t = &ActivityGroup{Kind: in.kind, Ref: in.ref}
			groups[key] = t
		}
		t.Count++
		t.CPU += g.CPU
		t.Mem += in.mem
		t.Read += g.Read
		t.Write += g.Write
		t.Calls += g.Calls
		if score := g.Read + g.Write + g.Calls/4 + g.CPU*1e6; t.Name == "" || score > best[key] {
			t.Name, best[key] = in.name, score
		}
	}
	for _, g := range groups {
		if g.Read+g.Write >= 256<<10 || g.CPU >= 2 || ((g.Kind == "smb" || g.Kind == "nfs") && g.Calls >= 256<<10) || g.Kind == "mover" {
			a.Groups = append(a.Groups, *g)
		}
	}
	sort.Slice(a.Groups, func(i, j int) bool {
		x, y := a.Groups[i], a.Groups[j]
		if wx, wy := x.Read+x.Write+x.Calls/4+x.CPU*2e6, y.Read+y.Write+y.Calls/4+y.CPU*2e6; wx != wy {
			return wx > wy
		}
		return x.Kind+x.Ref < y.Kind+y.Ref
	})
	if len(a.Groups) > 12 {
		a.Groups = a.Groups[:12]
	}
	for dev, d := range s.tot.disk {
		p, ok := prevTot.disk[dev]
		if !ok || d.rd < p.rd || d.wr < p.wr {
			continue
		}
		x := ActivityDisk{Dev: dev, Read: float64(d.rd-p.rd) / secs, Write: float64(d.wr-p.wr) / secs}
		if d.ms >= p.ms {
			x.Busy = min(100, float64(d.ms-p.ms)/secs/10)
		}
		a.Disks = append(a.Disks, x)
	}
	if n, p := s.tot.net, prevTot.net; n != nil && p != nil && n[0] >= p[0] && n[1] >= p[1] {
		a.Net = &ActivityNet{In: float64(n[0]-p[0]) / secs, Out: float64(n[1]-p[1]) / secs}
	}
	sort.Slice(a.Disks, func(i, j int) bool { return a.Disks[i].Dev < a.Disks[j].Dev })
	s.last = a
	return a, nil
}

// take reads every process once and stores the counters as the new baseline.
func (s *Sampler) take() (map[int]procSample, map[int]procInfo, bool) {
	s.cpu = s.readCPU()
	cur, info, fullIO := map[int]procSample{}, map[int]procInfo{}, true
	page := uint64(os.Getpagesize())
	ents, _ := os.ReadDir(s.root)
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(s.root, e.Name())
		st, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			continue
		}
		// pid (comm) state ppid ... ; comm may hold spaces and parentheses
		i, j := bytes.IndexByte(st, '('), bytes.LastIndexByte(st, ')')
		if i < 0 || j < i {
			continue
		}
		name := string(st[i+1 : j])
		f := strings.Fields(string(st[j+1:]))
		if len(f) < 22 {
			continue
		}
		ppid, _ := strconv.Atoi(f[1])
		ut, _ := strconv.ParseUint(f[11], 10, 64)
		stt, _ := strconv.ParseUint(f[12], 10, 64)
		rss, _ := strconv.ParseUint(f[21], 10, 64)
		kthread := pid == 2 || ppid == 2

		ps := procSample{ticks: ut + stt}
		if io, err := os.ReadFile(filepath.Join(dir, "io")); err == nil {
			ps.io = true
			for _, ln := range strings.Split(string(io), "\n") {
				k, v, _ := strings.Cut(ln, ": ")
				n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
				switch k {
				case "read_bytes":
					ps.rd = n
				case "write_bytes":
					ps.wr = n
				case "rchar", "wchar":
					ps.calls += n
				}
			}
		} else if !kthread {
			fullIO = false
		}
		cur[pid] = ps

		in := procInfo{name: name, kind: "other", ref: name, mem: rss * page}
		var cmd []byte
		if !kthread {
			cmd, _ = os.ReadFile(filepath.Join(dir, "cmdline"))
		}
		switch {
		case name == "nfsd" || name == "rpc.nfsd": // threads of the kernel
			in.kind, in.ref = "nfs", ""
		case kthread && mdThread.MatchString(name):
			in.kind, in.ref = "array", ""
		case kthread:
			in.kind, in.ref = "kernel", ""
		case name == "smbd":
			in.kind, in.ref = "smb", "" // the computer's address is filled in below
		case name == "mover" || name == "age_mover" || bytes.Contains(cmd, []byte("/usr/local/sbin/mover")) || bytes.Contains(cmd, []byte("/usr/local/emhttp/plugins/ca.mover.tuning")):
			in.kind, in.ref = "mover", ""
		case strings.HasPrefix(name, "qemu-system"):
			in.kind, in.ref = "vm", ""
			if m := guestRe.FindSubmatch(cmd); m != nil {
				in.ref = string(m[1])
			}
		case name == "shfs":
			in.kind, in.ref = "shares", ""
		}
		if !kthread && (in.kind == "other" || in.kind == "mover") {
			if cg, err := os.ReadFile(filepath.Join(dir, "cgroup")); err == nil {
				if m := dockerID.FindSubmatch(cg); m != nil {
					in.kind, in.ref = "container", string(m[1])
				}
			}
		}
		info[pid] = in
	}
	// One group per computer for file sharing: find the client of each SMB session.
	for pid, in := range info {
		if in.kind == "smb" {
			in.ref = s.smbClient(pid)
			info[pid] = in
		}
	}
	s.prev = cur
	s.at = time.Now()
	s.tot = hostTotals{disk: s.readDisks(), net: s.readNet()}
	return cur, info, fullIO
}

func (s *Sampler) readCPU() uint64 {
	f, err := os.Open(filepath.Join(s.root, "stat"))
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if ln := sc.Text(); strings.HasPrefix(ln, "cpu ") {
			var total uint64
			for _, v := range strings.Fields(ln)[1:] {
				x, _ := strconv.ParseUint(v, 10, 64)
				total += x
			}
			return total
		}
	}
	return 0
}

func (s *Sampler) readDisks() map[string]diskCount {
	out := map[string]diskCount{}
	b, err := os.ReadFile(filepath.Join(s.root, "diskstats"))
	if err != nil {
		return out
	}
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Fields(ln)
		if len(f) < 10 || !diskRe.MatchString(f[2]) {
			continue
		}
		rd, _ := strconv.ParseUint(f[5], 10, 64)
		wr, _ := strconv.ParseUint(f[9], 10, 64)
		c := diskCount{rd: rd * 512, wr: wr * 512}
		if len(f) > 12 {
			c.ms, _ = strconv.ParseUint(f[12], 10, 64)
		}
		out[f[2]] = c
	}
	return out
}

// readNet adds up what the server's own network cards have carried since it started. The server's
// first program is in the server's own network, and its tables can be read without SYS_PTRACE.
func (s *Sampler) readNet() *[2]uint64 {
	b, err := os.ReadFile(filepath.Join(s.root, "1", "net", "dev"))
	if err != nil {
		return nil
	}
	n, cards := [2]uint64{}, false
	for _, ln := range strings.Split(string(b), "\n") {
		name, rest, ok := strings.Cut(ln, ":")
		f := strings.Fields(rest)
		if !ok || len(f) < 9 || !netCard.MatchString(strings.TrimSpace(name)) {
			continue
		}
		in, _ := strconv.ParseUint(f[0], 10, 64)
		out, _ := strconv.ParseUint(f[8], 10, 64)
		n[0], n[1], cards = n[0]+in, n[1]+out, true
	}
	if !cards {
		return nil
	}
	return &n
}

// netCard is a real card: not a bridge or bond made of them, nor one of their VLANs, which would
// count the same bytes again.
var netCard = regexp.MustCompile(`^(eth\d+|en[opsx][0-9a-z]+|wlan\d+)$`)

// shareConns lists the computers connected to the file shares: SMB on port 445, NFS on 2049.
func (s *Sampler) shareConns() []shareConn {
	seen := map[shareConn]*shareConn{}
	var out []*shareConn
	for _, tbl := range []string{"tcp", "tcp6"} {
		b, err := os.ReadFile(filepath.Join(s.root, "1", "net", tbl))
		if err != nil {
			continue
		}
		for _, ln := range strings.Split(string(b), "\n")[1:] {
			f := strings.Fields(ln)
			if len(f) < 10 || f[3] != "01" { // 01 = established
				continue
			}
			nfs := strings.HasSuffix(f[1], ":0801")
			if !nfs && !strings.HasSuffix(f[1], ":01BD") {
				continue
			}
			c := shareConn{addr: hexAddr(f[2]), nfs: nfs}
			if c.addr == "" || strings.HasPrefix(c.addr, "127.") || c.addr == "::1" {
				continue
			}
			p := seen[c]
			if p == nil {
				p = &shareConn{addr: c.addr, nfs: nfs}
				seen[c] = p
				out = append(out, p)
			}
			tx, rx, _ := strings.Cut(f[4], ":")
			p.in, p.out = p.in || strings.Trim(rx, "0") != "", p.out || strings.Trim(tx, "0") != ""
		}
	}
	list := make([]shareConn, len(out))
	for i, p := range out {
		list[i] = *p
	}
	return list
}

// Watch looks at the server every so often for those who follow what it's doing in the background,
// so that its programs are gone through once for all of them.
func (s *Sampler) Watch(ctx context.Context, every time.Duration, who ...func(*Activity, time.Time)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		a, err := s.Sample()
		if err != nil {
			continue // no process list: nothing to watch
		}
		for _, fn := range who {
			fn(a, time.Now())
		}
	}
}

// smbClient finds the address of the computer an smbd process serves: the remote end of its
// connection to port 445. The main smbd (no client) returns "".
func (s *Sampler) smbClient(pid int) string {
	dir := filepath.Join(s.root, strconv.Itoa(pid))
	fds, err := os.ReadDir(filepath.Join(dir, "fd"))
	if err != nil {
		return ""
	}
	inodes := map[string]bool{}
	for _, fd := range fds {
		l, err := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
		if err == nil && strings.HasPrefix(l, "socket:[") {
			inodes[strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]")] = true
		}
	}
	if len(inodes) == 0 {
		return ""
	}
	for _, tbl := range []string{"tcp", "tcp6"} {
		b, err := os.ReadFile(filepath.Join(dir, "net", tbl))
		if err != nil {
			continue
		}
		for _, ln := range strings.Split(string(b), "\n")[1:] {
			f := strings.Fields(ln)
			if len(f) < 10 || !inodes[f[9]] || !strings.HasSuffix(f[1], ":01BD") || f[3] != "01" { // 01 = established
				continue
			}
			if ip := hexAddr(f[2]); ip != "" {
				return ip
			}
		}
	}
	return ""
}

// hexAddr turns /proc/net/tcp's "0100007F:1F90" into "127.0.0.1" (IPv4 or IPv6, host-order words).
func hexAddr(s string) string {
	h, _, _ := strings.Cut(s, ":")
	b, err := hex.DecodeString(h)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return ""
	}
	for i := 0; i+4 <= len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	ip := net.IP(b)
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.String()
}
