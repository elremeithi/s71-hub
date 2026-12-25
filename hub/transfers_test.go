package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// tower is a made-up server: 13 disks, two parity disks and a cache, with counters that run on.
type tower struct {
	t    *testing.T
	x    *Transfers
	now  time.Time
	tot  hostTotals
	path string
}

func towerDisks() *arrayDisks {
	r := &arrayDisks{parity: map[string]string{"sdb": "parity", "sdc": "parity2"}, data: map[string]string{}, pool: map[string]string{"nvme0n1": "cache"}}
	for i := 1; i <= 13; i++ {
		r.data["sd"+string(rune('c'+i))] = fmt.Sprintf("disk%d", i) // sdd is disk1
	}
	return r
}

func newTower(t *testing.T) *tower {
	b := &tower{t: t, now: time.UnixMilli(1_798_000_000_000), path: filepath.Join(t.TempDir(), "transfers.json")}
	b.tot = hostTotals{disk: map[string]diskCount{"sdb": {}, "sdc": {}, "nvme0n1": {}}, net: &[2]uint64{}}
	for dev := range towerDisks().data {
		b.tot.disk[dev] = diskCount{}
	}
	b.open()
	return b
}

func (b *tower) open() {
	b.x = newTransfers(nil, b.path)
	b.x.roles = towerDisks()
	b.x.asked = b.now.Add(1000 * time.Hour) // nobody to ask
}

// load is what goes on: MB/s in and out of the network, and per disk {read, write}.
type load struct {
	in, out float64
	disks   map[string][2]float64
	busy    map[string]float64
	share   float64 // percent of a core
	conns   []shareConn
	groups  []ActivityGroup
	mover   bool
	noNet   bool
}

var onePC = []shareConn{{addr: "192.168.1.50"}}

func (b *tower) run(d time.Duration, l load) {
	b.t.Helper()
	const step = 5.0
	for end := b.now.Add(d); b.now.Before(end); {
		b.now = b.now.Add(step * time.Second)
		tot := hostTotals{disk: map[string]diskCount{}, net: &[2]uint64{b.tot.net[0] + uint64(l.in*step*1e6), b.tot.net[1] + uint64(l.out*step*1e6)}}
		a := &Activity{Available: true, sharing: l.share, conns: l.conns, Groups: l.groups, mover: l.mover}
		for dev, c := range b.tot.disk {
			v := l.disks[dev]
			tot.disk[dev] = diskCount{rd: c.rd + uint64(v[0]*step*1e6), wr: c.wr + uint64(v[1]*step*1e6)}
			a.Disks = append(a.Disks, ActivityDisk{Dev: dev, Read: v[0] * 1e6, Write: v[1] * 1e6, Busy: l.busy[dev]})
		}
		b.tot, a.tot = tot, tot
		if l.noNet {
			a.tot.net = nil
		}
		b.x.observe(a, b.now)
	}
}

// fast is Unraid writing to disk1 while it reads all the others, as on the owner's server.
func fast(mb float64) load {
	l := load{in: mb * 1.036, out: 1, share: 11, conns: onePC, busy: map[string]float64{}, disks: map[string][2]float64{"sdb": {0, mb}, "sdc": {0, mb}, "sdd": {0, mb}, "nvme0n1": {0, 12}}}
	for dev := range towerDisks().data {
		if dev != "sdd" {
			l.disks[dev] = [2]float64{mb, 0}
		}
		l.busy[dev] = 70
	}
	return l
}

func near(a, b, part float64) bool { return math.Abs(a-b) <= part*b }

func TestTransferLikeTheOwners(t *testing.T) {
	b := newTower(t)
	b.run(time.Minute, load{conns: onePC})
	l := fast(84)
	l.busy["sdj"] = 99 // disk7
	b.run(90*time.Second, l)
	if x := b.x.Now(); x != nil {
		t.Fatalf("too early to call it large: %+v", x)
	}
	b.run(time.Minute, l)
	x := b.x.Now()
	if x == nil || !x.Active || x.Out || x.NFS || x.Way != "all" || !slices.Equal(x.Disks, []string{"disk1"}) || !slices.Equal(x.Who, []string{"192.168.1.50"}) || x.Slow != "disk7" || !near(x.Rate, 84e6, 0.01) {
		t.Fatalf("got %+v", x)
	}
	b.run(3*time.Hour, l) // about a terabyte
	x = b.x.Now()
	if want := 84e6 * (3*3600 + 150); x == nil || !near(x.Bytes, want, 0.01) || !near(x.avg(), 84e6, 0.01) || !near(x.Peak, 84e6, 0.01) {
		t.Fatalf("got %+v", x)
	}
	if s := x.line(); s != "from 192.168.1.50 to the server, on disk1: 0.91 TB in 3 h 3 min, 84.0 MB/s on average, 84.0 MB/s now" && !strings.HasPrefix(s, "from 192.168.1.50 to the server, on disk1: ") {
		t.Fatal(s)
	}
	last := x.Last
	b.run(4*time.Minute, load{conns: onePC})
	if b.x.Now() != nil || len(b.x.list) != 1 {
		t.Fatalf("it ended: %+v, %d kept", b.x.Now(), len(b.x.list))
	}
	if y := b.x.list[0]; y.Active || y.Last != last || y.Rate != 0 || y.Way != "" || !near(y.Bytes, x.Bytes, 0.001) {
		t.Fatalf("kept %+v", y)
	}
	b.open() // the hub starts again
	if len(b.x.list) != 1 || b.x.list[0].Disks[0] != "disk1" {
		t.Fatalf("after a restart: %+v", b.x.list)
	}
}

func TestTransferOtherSizesAndWays(t *testing.T) {
	small := fast(110)
	b := newTower(t)
	b.run(45*time.Second, small)
	b.run(5*time.Minute, load{conns: onePC})
	if b.x.Now() != nil || len(b.x.list) != 0 {
		t.Fatal("5 GB in under a minute is nothing to report")
	}

	// 20 GB of it, written the slower way: read, then write, on disk1 and the parity disks.
	b.run(6*time.Minute, load{in: 57, share: 8, conns: onePC, disks: map[string][2]float64{"sdb": {55, 55}, "sdc": {55, 55}, "sdd": {55, 55}}})
	if x := b.x.Now(); x == nil || x.Way != "twice" || !slices.Equal(x.Disks, []string{"disk1"}) {
		t.Fatalf("got %+v", x)
	}

	// Into the cache: no disk of the array at work.
	b = newTower(t)
	b.run(4*time.Minute, load{in: 113, share: 13, conns: onePC, disks: map[string][2]float64{"nvme0n1": {0, 109}}})
	if x := b.x.Now(); x == nil || x.Way != "" || !slices.Equal(x.Disks, []string{"cache"}) || x.Slow != "" {
		t.Fatalf("got %+v", x)
	}
	// Straight after that, from the server: another transfer.
	b.run(4*time.Minute, load{out: 113, share: 6, conns: onePC, disks: map[string][2]float64{"sdf": {109, 0}}})
	if x := b.x.Now(); x == nil || !x.Out || !slices.Equal(x.Disks, []string{"disk3"}) || len(b.x.list) != 1 || b.x.list[0].Out {
		t.Fatalf("got %+v and %+v", x, b.x.list)
	}

	// Without a view of the server's network, by what's written to the array.
	b = newTower(t)
	l := fast(84)
	l.noNet = true
	b.run(4*time.Minute, l)
	if x := b.x.Now(); x == nil || !near(x.Rate, 84e6, 0.01) || x.Way != "all" {
		t.Fatalf("got %+v", x)
	}
	// Without the disks' names, by the network.
	b = newTower(t)
	b.x.roles = nil
	b.run(4*time.Minute, fast(84))
	if x := b.x.Now(); x == nil || !near(x.Rate, 84e6, 0.01) || len(x.Disks) != 0 {
		t.Fatalf("got %+v", x)
	}
}

// What else keeps the disks or the network busy.
func TestTransferNotTheRest(t *testing.T) {
	all := func(r, w float64, but map[string][2]float64) map[string][2]float64 {
		out := map[string][2]float64{"sdb": {r, w}, "sdc": {r, w}}
		for dev := range towerDisks().data {
			out[dev] = [2]float64{r, w}
		}
		for d, v := range but {
			out[d] = v
		}
		return out
	}
	for name, l := range map[string]load{
		"a parity check":           {disks: all(150, 0, nil), conns: onePC},
		"a parity sync":            {disks: all(150, 0, map[string][2]float64{"sdb": {0, 150}}), conns: onePC},
		"a disk that's rebuilt":    {disks: all(150, 0, map[string][2]float64{"sdd": {0, 150}}), conns: onePC},
		"the mover":                {disks: all(90, 0, map[string][2]float64{"sdd": {0, 90}, "sdb": {0, 90}, "sdc": {0, 90}, "nvme0n1": {90, 0}}), conns: onePC, mover: true},
		"an app's download":        {in: 95, disks: map[string][2]float64{"nvme0n1": {0, 91}}, conns: onePC},
		"an app that sends":        {out: 95, disks: map[string][2]float64{"sdd": {91, 0}}, conns: onePC},
		"a download, nobody there": {in: 95, share: 5, disks: map[string][2]float64{"nvme0n1": {0, 91}}},
		"a film from the share":    {out: 9, share: 1, disks: map[string][2]float64{"sdd": {9, 0}}, conns: onePC},
	} {
		b := newTower(t)
		b.run(10*time.Minute, l)
		if x := b.x.Now(); x != nil || len(b.x.list) != 0 {
			t.Errorf("%s was taken for a file transfer: %+v", name, x)
		}
	}
}

func TestTransferBreaksAndWho(t *testing.T) {
	b := newTower(t)
	b.run(5*time.Minute, fast(84))
	b.run(2*time.Minute, load{conns: onePC}) // a slow moment
	b.run(5*time.Minute, fast(84))
	if x := b.x.Now(); x == nil || !near(x.Bytes, 84e6*600, 0.01) || len(b.x.list) != 0 {
		t.Fatalf("a pause isn't the end: %+v", x)
	}
	b.run(6*time.Minute, load{conns: onePC})
	if len(b.x.list) != 1 {
		t.Fatal("it's over")
	}
	b.run(5*time.Minute, fast(84)) // the next folder
	if x := b.x.Now(); x == nil || len(b.x.list) != 0 || !near(x.Bytes, 84e6*900, 0.01) || x.From != 1_798_000_000_000+5000 && x.From != 1_798_000_000_000 {
		t.Fatalf("it goes on: %+v, %d kept", x, len(b.x.list))
	}
	b.run(20*time.Minute, load{conns: onePC})
	b.run(5*time.Minute, fast(84))
	if x := b.x.Now(); x == nil || len(b.x.list) != 1 || !near(x.Bytes, 84e6*300, 0.02) {
		t.Fatalf("much later is another one: %+v, %d kept", x, len(b.x.list))
	}

	// Two computers: both are named until one of the connections gives it away.
	b = newTower(t)
	l := fast(84)
	l.conns = []shareConn{{addr: "192.168.1.60"}, {addr: "192.168.1.50"}}
	b.run(3*time.Minute, l)
	if x := b.x.Now(); x == nil || len(x.Who) != 2 {
		t.Fatalf("got %+v", x)
	}
	l.conns = []shareConn{{addr: "192.168.1.60"}, {addr: "192.168.1.50", in: true}}
	b.run(time.Minute, l)
	if x := b.x.Now(); x == nil || !slices.Equal(x.Who, []string{"192.168.1.50"}) {
		t.Fatalf("got %+v", x)
	}
	// With SYS_PTRACE it's known.
	l.groups = []ActivityGroup{{Kind: "smb", Ref: "192.168.1.60", Calls: 170e6}, {Kind: "smb", Ref: "192.168.1.50", Calls: 2e6}}
	b.run(10*time.Second, l)
	if x := b.x.Now(); !slices.Equal(x.Who, []string{"192.168.1.60"}) {
		t.Fatalf("got %+v", x)
	}
}

func TestTransferWhereTo(t *testing.T) {
	now := time.Date(2026, 12, 25, 22, 29, 40, 0, time.Local)
	var lines []string
	for i := range 6 {
		f := fmt.Sprintf("/mnt/disk1/stuff/old games/Some, thing/Saves/part %d.bin,17589,/usr/libexec/unraid/shfs,", i)
		lines = append(lines, "2026-12-25 22:29:12,CREATE|OPEN,"+f, "2026-12-25 22:29:12,CHMOD,"+f, "2026-12-25 22:29:12,WRITE,"+f)
	}
	lines = append(lines, "2026-12-25 22:29:12,OPEN,/mnt/disk2/media/films/a.mkv,99,/usr/libexec/unraid/shfs,", "nonsense", ",WRITE,/mnt/disk1/loose.txt,1,x,")
	if got := whereTo(lines, false, now); got != "stuff/old games" {
		t.Fatalf("got %q", got)
	}
	if got := whereTo(lines, true, now); got != "" {
		t.Fatalf("one file read is no transfer from the server: %q", got)
	}
	if got := whereTo(lines, false, now.Add(time.Hour)); got != "" {
		t.Fatalf("an hour later that's old: %q", got)
	}
	x := &Transfer{}
	for _, p := range []string{"a", "b", "", "a", "c", "d", "e", "f"} {
		x.place(p)
	}
	if !slices.Equal(x.Places, []string{"a", "c", "d", "e", "f"}) {
		t.Fatal(x.Places)
	}

	// It asks in the background and keeps the place with the transfer.
	b := newTower(t)
	b.x.asked = time.Time{}
	b.x.ask = func(context.Context) (*arrayDisks, error) { return towerDisks(), nil }
	b.x.logs = func(context.Context) []string {
		return slices.Repeat([]string{",WRITE,/mnt/disk1/stuff/old games/x.bin,1,shfs,"}, 5)
	}
	b.run(3*time.Minute, fast(84))
	for range 100 {
		if x := b.x.Now(); x != nil && slices.Equal(x.Places, []string{"stuff/old games"}) {
			return
		}
		time.Sleep(10 * time.Millisecond)
		b.run(5*time.Second, fast(84))
	}
	t.Fatalf("no place: %+v", b.x.Now())
}

// The sampler on a made-up /proc: what can be read without SYS_PTRACE.
func TestSamplerSeesNetworkSharesAndContainers(t *testing.T) {
	root := t.TempDir()
	put := func(p, s string) {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stat := func(pid int, name string, ppid, ticks int) {
		put(fmt.Sprintf("%d/stat", pid), fmt.Sprintf("%d (%s) S %d 1 1 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 5 1000 100 0 0 0", pid, name, ppid, ticks))
	}
	id := strings.Repeat("ab", 32)
	write := func(step int) {
		put("stat", fmt.Sprintf("cpu  %d 0 0 0\n", 1000+800*step))
		put("1/net/dev", fmt.Sprintf(`Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 999999999%d 0 0 0 0 0 0 0 5 0 0 0 0 0 0 0
  eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0
   br0: %d 0 0 0 0 0 0 0 5 0 0 0 0 0 0 0
vethab12: 77777%d 0 0 0 0 0 0 0 5 0 0 0 0 0 0 0
`, step, 1000+80e6*step, 500+1e6*step, 1000+80e6*step, step))
		put("diskstats", fmt.Sprintf("   8       0 sda 1 0 %d 0 1 0 %d 0 0 %d 0 0 0 0 0 0 0\n", 100*step, 200000*step, 500*step))
		stat(1, "init", 0, 1)
		stat(2, "kthreadd", 0, 0)
		stat(3, "nfsd", 2, 10*step)
		stat(50, "smbd", 1, 100*step)
		stat(60, "jellyfin", 1, 100*step)
		put("60/cgroup", "0::/../"+id+"\n")
	}
	put("1/net/tcp", `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:01BD 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1 0 100 0 0 10 0
   1: 1701A8C0:01BD 3201A8C0:C001 01 00000000:00001234 02:00000000 00000000     0        0 2 1 0 100 0 0 10 0
   2: 1701A8C0:01BD 3C01A8C0:C002 01 00000000:00000000 02:00000000 00000000     0        0 3 1 0 100 0 0 10 0
   3: 1701A8C0:0801 3D01A8C0:C003 01 00000010:00000000 02:00000000 00000000     0        0 4 1 0 100 0 0 10 0
   4: 1701A8C0:01BB 4001A8C0:C004 01 00000000:00000000 02:00000000 00000000     0        0 5 1 0 100 0 0 10 0
   5: 0100007F:01BD 0100007F:C004 01 00000000:00000000 02:00000000 00000000     0        0 6 1 0 100 0 0 10 0
`)
	write(0)
	s := &Sampler{root: root}
	s.take()
	s.at = s.at.Add(-2 * time.Second) // as if two seconds went by
	write(1)
	a, err := s.Sample()
	if err != nil {
		t.Fatal(err)
	}
	if a.Net == nil || !near(a.Net.In, 40e6, 0.05) || !near(a.Net.Out, 0.5e6, 0.05) {
		t.Fatalf("the network: %+v", a.Net)
	}
	if want := []shareConn{{addr: "192.168.1.50", in: true}, {addr: "192.168.1.60"}, {addr: "192.168.1.61", nfs: true, out: true}}; !slices.Equal(a.conns, want) {
		t.Fatalf("connected: %+v", a.conns)
	}
	if !near(a.sharing, 55, 0.05) {
		t.Fatalf("file sharing took %.1f%% of a core", a.sharing)
	}
	if len(a.Disks) != 1 || !near(a.Disks[0].Write, 51.2e6, 0.05) || !near(a.Disks[0].Busy, 25, 0.05) {
		t.Fatalf("disks: %+v", a.Disks)
	}
	if !slices.ContainsFunc(a.Groups, func(g ActivityGroup) bool { return g.Kind == "container" && g.Ref == id && g.Name == "jellyfin" }) {
		t.Fatalf("a container seen from another: %+v", a.Groups)
	}
}

func TestTransferCalls(t *testing.T) {
	h := testHub(t)
	h.guard, h.sampler = &Guard{}, newSampler()
	b := newTower(t)
	h.transfers = b.x
	b.x.h = h
	mux := http.NewServeMux()
	b.x.routes(mux)
	do := func(method string) (int, map[string]any) {
		r := httptest.NewRequest(method, "/api/transfers", nil)
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, _ := do("GET"); code != 401 {
		t.Fatalf("without a sign-in: %d", code)
	}
}
