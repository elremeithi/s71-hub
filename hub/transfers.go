package main

// Large file transfers: a big copy between a computer at home and the server, of any size, for as
// long as it takes. The hub recognises one by what it does to the server, every 5 seconds:
//
//   - the network cards carry it;
//   - a computer is connected to the file shares, and Samba (or NFS) is at work: with nobody copying
//     it takes no processor time at all, and at 100 MB/s 6 to 13 percent of a core;
//   - so it isn't the mover, a parity check, or an app's own download.
//
// None of that needs SYS_PTRACE. With it, the hub also knows for certain which computer it is; without
// it, it goes by who's connected and whose connection has bytes waiting. When Unraid's File Activity
// plugin keeps its log, that says which share and folder it's about.
//
// It also says what the copy does to the disks. Unraid can write to one disk of the array by reading
// all the others at the same time ("reconstruct write"), which looks as if the whole server is busy.
// Those that ran for a while are kept, with their size, speed and time, until you clear the list.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	trRate   = 20e6             // bytes a second over a minute: worth a closer look
	trLow    = 4e6              // less than this for a while: it's over
	trLasts  = 2 * time.Minute  // before it counts
	trLarge  = 3e9              // bytes, before it counts
	trQuiet  = 3 * time.Minute  // small files and a slow moment don't end it
	trAgain  = 10 * time.Minute // the same computer goes on this soon: the same transfer
	trWindow = time.Minute      // what "now" is an average of
	trKeep   = 200
	trShare  = 2.0         // percent of a core that file sharing takes at least, for every 100 MB/s
	trRoles  = time.Minute // the disks' names and a parity check, asked for while something goes on
)

// Transfer is one large copy.
type Transfer struct {
	From   int64    `json:"from"`           // ms
	Last   int64    `json:"last"`           // ms, when it was last seen moving
	Active bool     `json:"active"`         // still going on
	Out    bool     `json:"out"`            // from the server to the computer
	NFS    bool     `json:"nfs,omitempty"`  // SMB otherwise
	Who    []string `json:"who"`            // addresses: the computer, or those it could be
	Name   string   `json:"name,omitempty"` // what the computer calls itself
	Bytes  float64  `json:"bytes"`          // about
	Peak   float64  `json:"peak"`           // the fastest minute, bytes a second
	Disks  []string `json:"disks"`          // where it's written to, or read from
	Places []string `json:"places"`         // "roms/games", the latest last

	// While it's going on.
	Rate   float64 `json:"rate,omitempty"`
	Way    string  `json:"way,omitempty"`    // all: every disk of the array works for it; twice: reads before it writes
	Slow   string  `json:"slow,omitempty"`   // the disk that sets the pace
	Parity bool    `json:"parity,omitempty"` // a parity check runs at the same time
	Mover  bool    `json:"mover,omitempty"`
}

// arrayDisks is what each disk is for, by the name the server gives it ("sdb").
type arrayDisks struct {
	parity, data, pool map[string]string // sdb -> disk1
	check              bool              // a parity check, sync or rebuild is running
	at                 time.Time
}

type trPoint struct {
	at    time.Time
	bytes float64
}

type Transfers struct {
	h    *Hub
	path string
	ask  func(ctx context.Context) (*arrayDisks, error) // for tests, like the next
	logs func(ctx context.Context) []string             // the latest lines of the File Activity log

	mu     sync.Mutex
	list   []Transfer // finished, the latest last
	cur    *Transfer  // the one going on, also while it's too short to count
	counts bool       // it's a large one
	points []trPoint  // the last minutes
	busyAt time.Time
	tot    *hostTotals // at the last look
	totAt  time.Time
	seen   map[string]int     // how often each address had bytes waiting
	disks  map[string]float64 // bytes, by device
	last   map[string]float64 // the same for the transfer before
	hot    map[string]float64 // how hard each disk works, evened out
	roles  *arrayDisks
	asked  time.Time
	asking bool
	saved  time.Time
}

func newTransfers(h *Hub, path string) *Transfers {
	t := &Transfers{h: h, path: path}
	t.ask, t.logs = t.askUnraid, t.fileActivity
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &t.list); err != nil {
			L.Warnf("activity", "can't read the earlier file transfers: %v", err)
		}
	}
	for i := range t.list { // the hub was stopped in the middle of it
		t.list[i].end()
	}
	return t
}

func (x *Transfer) end() {
	x.Active, x.Rate, x.Way, x.Slow, x.Parity, x.Mover = false, 0, "", "", false, false
}

func (x *Transfer) avg() float64 {
	if s := float64(x.Last-x.From) / 1000; s > 0 {
		return x.Bytes / s
	}
	return 0
}

// Now is the large transfer that's going on, or nil.
func (t *Transfers) Now() *Transfer {
	if t == nil {
		return nil
	}
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur == nil || !t.counts {
		return nil
	}
	c := *t.cur
	return &c
}

// Kept is how many earlier ones there are to look back at.
func (t *Transfers) Kept() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.list)
}

// moved is what a sample says about files on their way: which way, how many bytes since the last
// look, and the disks they went to or came from.
type moved struct {
	bytes float64
	out   bool
	disks map[string]float64 // by device
	way   string
}

// look works out the bytes between two sets of counters.
func (t *Transfers) look(a *Activity, last *hostTotals, secs float64, r *arrayDisks) *moved {
	rd, wr := map[string]float64{}, map[string]float64{}
	var dataW, parW float64
	readers := 0
	for dev, c := range a.tot.disk {
		p, ok := last.disk[dev]
		if !ok || c.rd < p.rd || c.wr < p.wr {
			continue
		}
		x, y := float64(c.rd-p.rd), float64(c.wr-p.wr)
		switch {
		case r == nil:
		case r.parity[dev] != "":
			parW = max(parW, y)
		case r.data[dev] != "":
			rd[dev], wr[dev] = x, y
			dataW += y
		case r.pool[dev] != "":
			rd[dev], wr[dev] = x, y
		}
	}
	// The network's count is the better one: the server's memory takes in gigabytes before the disks
	// see any of it, and gives out what it still has without them.
	m := &moved{disks: map[string]float64{}, bytes: dataW}
	if n, p := a.tot.net, last.net; n != nil && p != nil && n[0] >= p[0] && n[1] >= p[1] {
		in, out := float64(n[0]-p[0])*0.965, float64(n[1]-p[1])*0.965 // without what the network adds
		m.bytes, m.out = max(in, out), out > in
	}
	if r == nil {
		return m
	}
	src, top := wr, 0.0
	if m.out {
		src = rd
	}
	for _, v := range src {
		top = max(top, v)
	}
	for dev, v := range src {
		if v >= 0.35*top && v >= trLow/2*secs {
			m.disks[dev] = v
		}
	}
	if m.out || dataW < 0.5*m.bytes || parW < 0.5*dataW || r.check {
		return m
	}
	for dev, v := range rd {
		if r.data[dev] != "" && m.disks[dev] == 0 && v >= 0.5*dataW {
			readers++
		}
	}
	own := 0.0
	for dev := range m.disks {
		own += rd[dev]
	}
	switch {
	case readers > 0 && readers >= len(r.data)-len(m.disks)-1:
		m.way = "all"
	case own >= 0.5*dataW:
		m.way = "twice"
	}
	return m
}

// observe looks at a sample. It's called every 5 seconds.
func (t *Transfers) observe(a *Activity, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	last, secs := t.tot, now.Sub(t.totAt).Seconds()
	tot := a.tot
	t.tot, t.totAt = &tot, now
	if last == nil || secs <= 0 || secs > 60 {
		return
	}
	m := t.look(a, last, secs, t.roles)
	rate := m.bytes / secs
	if t.cur == nil && rate < trRate/2 && t.roughly(a, last, secs) < trRate/2 {
		return
	}
	t.wantRoles(now)
	who, sure, nfs := t.computers(a, m.out)
	if rate >= trLow && !sure && (len(who) == 0 || a.sharing < trShare*rate/100e6) {
		m.bytes, rate = 0, 0 // nobody's connected, or it's an app that fetches something
	}
	if t.cur != nil && t.cur.Out != m.out && rate >= trRate/2 { // the other way: another transfer
		t.finish()
	}
	if t.cur == nil {
		if rate < trRate/2 {
			return
		}
		t.cur = &Transfer{From: now.Add(-time.Duration(secs * float64(time.Second))).UnixMilli(), Active: true, Out: m.out, NFS: nfs}
		t.counts, t.points, t.busyAt = false, []trPoint{{at: now.Add(-time.Duration(secs * float64(time.Second)))}}, now
		t.seen, t.disks, t.hot = map[string]int{}, map[string]float64{}, map[string]float64{}
	}
	c := t.cur
	c.Bytes += m.bytes
	t.points = append(t.points, trPoint{now, c.Bytes})
	for len(t.points) > 2 && now.Sub(t.points[1].at) >= trWindow {
		t.points = t.points[1:]
	}
	c.Rate = 0
	if p := t.points[0]; now.After(p.at) {
		c.Rate = (c.Bytes - p.bytes) / now.Sub(p.at).Seconds()
	}
	if rate >= trLow {
		t.busyAt, c.Last = now, now.UnixMilli()
		t.whose(who, sure)
		for dev, v := range m.disks {
			t.disks[dev] += v
		}
		c.Disks = t.names()
		if m.way != "" || rate >= trRate/2 {
			c.Way = m.way
		}
	}
	for _, d := range a.Disks {
		t.hot[d.Dev] += (d.Busy - t.hot[d.Dev]) * 0.2
	}
	c.Slow, c.Mover, c.Parity = t.slowest(m), a.mover, t.roles != nil && t.roles.check
	lasted := time.UnixMilli(c.Last).Sub(time.UnixMilli(c.From))
	if lasted >= trWindow {
		c.Peak = max(c.Peak, c.Rate)
	}
	switch {
	case now.Sub(t.busyAt) >= trQuiet, !t.counts && now.Sub(t.busyAt) >= 30*time.Second:
		t.finish()
	case !t.counts && lasted >= trLasts && c.Bytes >= trLarge && c.avg() >= trRate:
		t.counts = true
		t.join()
		L.Infof("activity", "large file transfer: %s", c.line())
		t.save(now)
	case t.counts && now.Sub(t.saved) >= 5*time.Minute:
		t.save(now)
	}
}

// roughly is the most this sample could be, before the disks' roles are known: it decides whether
// to ask Unraid for them.
func (t *Transfers) roughly(a *Activity, last *hostTotals, secs float64) float64 {
	if t.roles != nil || len(a.conns) == 0 {
		return 0
	}
	most := 0.0
	for dev, c := range a.tot.disk {
		if p, ok := last.disk[dev]; ok && c.wr >= p.wr {
			most = max(most, float64(c.wr-p.wr)/secs)
		}
	}
	return most
}

// computers are those that could be at it: the one the file sharing works for, when that can be
// measured, or everybody that's connected.
func (t *Transfers) computers(a *Activity, out bool) (who []string, sure, nfs bool) {
	best := 0.0
	for _, g := range a.Groups {
		if (g.Kind == "smb" || g.Kind == "nfs") && g.Ref != "" && g.Calls >= 1e6 && g.Calls > best {
			who, best, sure, nfs = []string{g.Ref}, g.Calls, true, g.Kind == "nfs"
		}
	}
	if sure {
		return who, sure, nfs
	}
	smb := false
	for _, c := range a.conns {
		if !slices.Contains(who, c.addr) {
			who = append(who, c.addr)
		}
		smb = smb || !c.nfs
		if t.seen != nil && (c.in && !out || c.out && out) {
			t.seen[c.addr]++
		}
	}
	return who, false, !smb && len(who) > 0
}

// whose names the computer as well as it's known.
func (t *Transfers) whose(who []string, sure bool) {
	c := t.cur
	if !sure && len(who) > 1 {
		slices.SortStableFunc(who, func(a, b string) int { return cmp.Compare(t.seen[b], t.seen[a]) })
		if n := t.seen[who[0]]; n >= 3 && n >= 3*t.seen[who[1]] {
			who = who[:1]
		}
	}
	c.Who, c.Name = who, ""
	if len(who) == 1 && t.h != nil && t.h.smb != nil {
		c.Name = t.h.smb.nameOf(who[0])
	}
}

// names are the disks that took the most of it.
func (t *Transfers) names() []string {
	if t.roles == nil {
		return nil
	}
	total := 0.0
	sum := map[string]float64{}
	for dev, v := range t.disks {
		n := t.roles.data[dev]
		if n == "" {
			n = t.roles.pool[dev]
		}
		if n != "" {
			total += v
			sum[n] += v
		}
	}
	var out []string
	for n, v := range sum {
		if v >= 0.1*total {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(cmp.Compare(sum[b], sum[a]), cmp.Compare(a, b)) })
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

// slowest is the disk the others wait for: one that works all the time.
func (t *Transfers) slowest(m *moved) string {
	if t.roles == nil {
		return ""
	}
	name, most, next := "", 0.0, 0.0
	for dev, busy := range t.hot {
		n := t.roles.parity[dev]
		if n == "" && (m.way == "all" || m.disks[dev] > 0) {
			n = cmp.Or(t.roles.data[dev], t.roles.pool[dev])
		}
		if n == "" {
			continue
		}
		if busy > most {
			name, most, next = n, busy, most
		} else {
			next = max(next, busy)
		}
	}
	if most >= 88 && most-next >= 4 {
		return name
	}
	return ""
}

// join makes one of two when a computer goes on soon after: a second folder, or a short break.
func (t *Transfers) join() {
	n := len(t.list)
	if n == 0 {
		return
	}
	p, c := &t.list[n-1], t.cur
	if p.Out != c.Out || c.From-p.Last > trAgain.Milliseconds() || !slices.ContainsFunc(c.Who, func(a string) bool { return slices.Contains(p.Who, a) }) {
		return
	}
	for i := range t.points {
		t.points[i].bytes += p.Bytes
	}
	c.From, c.Bytes, c.Peak = p.From, c.Bytes+p.Bytes, max(c.Peak, p.Peak)
	for dev, v := range t.last {
		t.disks[dev] += v
	}
	c.Disks = t.names()
	for _, d := range p.Disks {
		if !slices.Contains(c.Disks, d) && len(c.Disks) < 4 {
			c.Disks = append(c.Disks, d)
		}
	}
	places := c.Places
	c.Places = slices.Clone(p.Places)
	for _, x := range places {
		c.place(x)
	}
	t.list = t.list[:n-1]
}

// finish keeps the transfer if it was a large one.
func (t *Transfers) finish() {
	c, counts := t.cur, t.counts
	t.cur, t.counts = nil, false
	if c == nil || !counts {
		return
	}
	c.end()
	t.last = t.disks
	t.list = append(t.list, *c)
	if n := len(t.list); n > trKeep {
		t.list = slices.Clone(t.list[n-trKeep:])
	}
	L.Infof("activity", "large file transfer done: %s", c.line())
	t.save(time.Now())
}

func (t *Transfers) save(now time.Time) {
	t.saved = now
	list := slices.Clone(t.list)
	if t.cur != nil && t.counts {
		list = append(list, *t.cur)
	}
	if err := writeFileAtomic(t.path, mustJSON(list), 0o600); err != nil {
		L.Once("transfers-save", time.Hour, "activity", "warn", "can't keep the file transfers: %v", err)
	}
}

// line says it in words, for the log and the assistant.
func (x *Transfer) line() string {
	who := cmp.Or(x.Name, strings.Join(x.Who, " or "), "a computer")
	if x.Name != "" && len(x.Who) == 1 {
		who += " (" + x.Who[0] + ")"
	}
	s := "from " + who + " to the server"
	disks := " to "
	if x.Out {
		s, disks = "from the server to "+who, " from "
	}
	if len(x.Places) > 0 {
		s += "," + disks + strings.Join(x.Places, ", ")
	}
	if len(x.Disks) > 0 {
		s += ", on " + strings.Join(x.Disks, ", ")
	}
	took := time.UnixMilli(x.Last).Sub(time.UnixMilli(x.From)).Round(time.Minute)
	s += fmt.Sprintf(": %s in %d h %d min, %s/s on average", sizeText(int64(x.Bytes)), int(took.Hours()), int(took.Minutes())%60, sizeText(int64(x.avg())))
	if x.Active {
		s += fmt.Sprintf(", %s/s now", sizeText(int64(x.Rate)))
	}
	return s
}

// ---------- the disks' names ----------

// wantRoles asks Unraid for them in the background, at most once a minute. Called with the lock held.
func (t *Transfers) wantRoles(now time.Time) {
	if t.asking || now.Sub(t.asked) < trRoles {
		return
	}
	t.asking, t.asked = true, now
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		r, err := t.ask(ctx)
		lines := t.logs(ctx)
		t.mu.Lock()
		defer t.mu.Unlock()
		t.asking = false
		if t.cur != nil {
			t.cur.place(whereTo(lines, t.cur.Out, now))
		}
		if err != nil {
			L.Once("transfers-roles", time.Hour, "activity", "debug", "the disks' names for file transfers: %v", err)
			return
		}
		t.roles = r
	}()
}

// fileActivity reads what Unraid's File Activity plugin noted last, if it's installed and on.
func (t *Transfers) fileActivity(ctx context.Context) []string {
	if t.h.unraidLogSource() == "" {
		return nil
	}
	lines, err := t.h.unraidLogTail(ctx, "/var/log/file.activity/data.log", 500)
	if err != nil {
		return nil // no such plugin
	}
	return lines
}

// "…,CREATE|OPEN,/mnt/disk1/roms/games/Some file.iso,17589,/usr/libexec/unraid/shfs,"
var reFileActivity = regexp.MustCompile(`,([A-Z_|]+),/mnt/[^/,]+/([^/]+)/(?:([^/]+)/)?`)

// whereTo is the share, and the folder in it, that most of the latest lines are about.
func whereTo(lines []string, out bool, now time.Time) string {
	n, all := map[string]int{}, 0
	for _, ln := range lines {
		m := reFileActivity.FindStringSubmatch(ln)
		if m == nil || out == (strings.Contains(m[1], "WRITE") || strings.Contains(m[1], "CREATE")) || strings.Contains(m[1], "CHMOD") {
			continue
		}
		if at := parseUnraidLine("", ln, now).T; !at.IsZero() && now.Sub(at) > 2*time.Minute {
			continue
		}
		p := peerText(m[2])
		if m[3] != "" {
			p += "/" + peerText(m[3])
		}
		n[p]++
		all++
	}
	for p, k := range n {
		if k >= 5 && 2*k > all {
			return p
		}
	}
	return ""
}

func (x *Transfer) place(p string) {
	if p == "" {
		return
	}
	x.Places = append(slices.DeleteFunc(slices.Clone(x.Places), func(o string) bool { return o == p }), p)
	if n := len(x.Places); n > 5 {
		x.Places = x.Places[n-5:]
	}
}

func (t *Transfers) askUnraid(ctx context.Context) (*arrayDisks, error) {
	type disk struct{ Name, Device string }
	var v struct {
		Array struct {
			ParityCheckStatus       struct{ Running, Paused *bool }
			Parities, Disks, Caches []disk
		}
	}
	const q = `query { array { parityCheckStatus { running paused } parities { name device } disks { name device } caches { name device } } }`
	if err := t.h.status.gql(ctx, q, &v); err != nil {
		return nil, err
	}
	of := func(l []disk) map[string]string {
		out := map[string]string{}
		for _, d := range l {
			if dev := strings.TrimPrefix(d.Device, "/dev/"); dev != "" {
				out[dev] = cmp.Or(d.Name, dev)
			}
		}
		return out
	}
	st := v.Array.ParityCheckStatus
	return &arrayDisks{parity: of(v.Array.Parities), data: of(v.Array.Disks), pool: of(v.Array.Caches),
		check: st.Running != nil && *st.Running && (st.Paused == nil || !*st.Paused)}, nil
}

func (t *Transfers) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/transfers", t.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		now := t.Now()
		t.mu.Lock()
		list := slices.Clone(t.list)
		t.mu.Unlock()
		slices.Reverse(list)
		writeJSON(w, http.StatusOK, map[string]any{"now": now, "list": append([]Transfer{}, list...)})
	}))
	mux.HandleFunc("DELETE /api/transfers", t.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		t.mu.Lock()
		t.list = nil
		t.save(time.Now())
		t.mu.Unlock()
		L.Infof("activity", "%s cleared the list of large file transfers", who(s))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
}
