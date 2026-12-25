package main

// File shares (SMB) in the phone prompts: "New computer on your file shares" with That was me,
// Block and Panic.
//
// The hub can't see Samba from its container, so the RaidPilot helper (web/host-smb.sh) passes on
// what Samba itself says every 10 seconds or so: smbstatus (who is connected, as whom, to which
// shares), the neighbour table (the network card behind an address) and, when wrong passwords are
// watched, Samba's own sign-in log. The hub remembers the computers it has seen and asks about
// the others. Blocking goes the other way: the hub writes the addresses in smb-want, and the
// helper makes Samba refuse them until you undo it.
//
// Names, users and shares come from other computers: they are only ever shown as text, cut
// short, and nothing is decided by a name, since a computer can call itself anything.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	smbHelperVersion = 3                // the first helper that can do this
	smbSettle        = 8 * time.Second  // from the first sight of a computer, for its shares to follow
	smbGone          = 30 * time.Minute // unseen this long: next time is a new connection
	smbAgain         = 12 * time.Hour   // between two prompts about the same computer
	smbForget        = 90 * 24 * time.Hour
	smbWrongWithin   = 10 * time.Minute
	smbMaxKnown      = 300
	smbMaxBlocks     = 64
	smbMaxOpen       = 3 // prompts waiting at once
	smbMaxHour       = 8 // prompts an hour
)

type SMBSettings struct {
	Set   bool     `json:"set"` // false: never saved, use the defaults
	On    bool     `json:"on"`
	Away  bool     `json:"away"`  // also computers seen before, during away hours
	Wrong int      `json:"wrong"` // this many wrong passwords within 10 minutes; 0: not watched
	Learn int      `json:"learn"` // days to remember computers without asking
	Then  string   `json:"then"`  // no answer: nothing | block
	Quiet []string `json:"quiet"` // addresses, ranges and network cards never asked about
}

func (s SMBSettings) norm() SMBSettings {
	if !s.Set {
		return SMBSettings{Wrong: 5, Learn: 3, Then: "nothing", Quiet: []string{}}
	}
	s.Wrong = max(0, min(s.Wrong, 100))
	s.Learn = max(0, min(s.Learn, 30))
	if s.Then != "block" {
		s.Then = "nothing"
	}
	if s.Quiet == nil {
		s.Quiet = []string{}
	}
	return s
}

// SMBState is kept in state.json; the computers seen are in a file of their own (smb-devices.json).
type SMBState struct {
	Settings SMBSettings `json:"settings"`
	Blocked  []SMBBlock  `json:"blocked,omitempty"`
}

type SMBBlock struct {
	Addr string `json:"addr"`
	Name string `json:"name,omitempty"`
	MAC  string `json:"mac,omitempty"`
	User string `json:"user,omitempty"`
	At   int64  `json:"at"`
	By   string `json:"by"`
}

// smbDevice is a computer that used the shares.
type smbDevice struct {
	ID     string   `json:"id"`
	Addrs  []string `json:"addrs"` // the latest first
	MAC    string   `json:"mac,omitempty"`
	Name   string   `json:"name,omitempty"`
	Users  []string `json:"users,omitempty"`
	Shares []string `json:"shares,omitempty"`
	First  int64    `json:"first"`
	Last   int64    `json:"last"`
	New    bool     `json:"new,omitempty"`   // nobody has said it's fine yet
	Asked  int64    `json:"asked,omitempty"` // the last prompt about it being new
	Away   int64    `json:"away,omitempty"`  // the last prompt about away hours
}

// smbConn is one address using the shares now, or in the last half hour.
type smbConn struct {
	addr, mac, name string
	users, shares   []string
	tried           bool // only a sign-in with a name the server doesn't know (at most guest access)
	first, last     time.Time
	live            bool // connected in the last report
	done            bool // looked at: known, asked about, or left alone
}

type smbFail struct {
	at     time.Time
	user   string
	noUser bool
}

type SMBWatch struct {
	h     *Hub
	path  string
	mu    sync.Mutex
	since int64 // when the first report came in after switching on (learning starts then), ms
	known []*smbDevice
	conns map[string]*smbConn
	fails map[string][]smbFail
	names map[string]string    // address -> the name it last gave
	hush  map[string]time.Time // address -> no prompts about wrong passwords until
	seen  map[string]bool      // lines of the sign-in log already counted
	asked []time.Time          // prompts in the last hour
	works map[string]bool      // blocks that were in force at some point
	told  map[string]bool      // blocks reported as not working
	state smbReport
	fresh bool // no report handled since the hub started
	over  time.Time
	start time.Time
	saved time.Time // zero: save on the next report
	dirty bool
	now   func() time.Time
}

// smbReport is the helper's own word on how it's going (smb.json).
type smbReport struct {
	At      int64    `json:"at"` // unix seconds
	Running bool     `json:"running"`
	JSON    bool     `json:"json"`
	Log     bool     `json:"log"`
	Blocked []string `json:"blocked"`
	Refused []string `json:"refused"` // the server's own addresses
	Error   string   `json:"error"`
}

func newSMBWatch(h *Hub, path string) *SMBWatch {
	w := &SMBWatch{h: h, path: path, conns: map[string]*smbConn{}, fails: map[string][]smbFail{}, names: map[string]string{},
		hush: map[string]time.Time{}, seen: map[string]bool{}, works: map[string]bool{}, told: map[string]bool{}, fresh: true, start: time.Now(), now: time.Now}
	var f struct {
		Since   int64
		Devices []*smbDevice
	}
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &f) == nil {
		w.since, w.known = f.Since, f.Devices
	}
	return w
}

func (w *SMBWatch) settings() SMBSettings { return w.h.store.Get().SMB.Settings.norm() }

// Run reads each new report from the helper.
func (w *SMBWatch) Run(ctx context.Context) {
	w.syncWant()
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.poll()
		}
	}
}

func (w *SMBWatch) poll() {
	st := w.h.store.Get().SMB
	if !st.Settings.On && len(st.Blocked) == 0 {
		return
	}
	var rep smbReport
	b := readCapped(filepath.Join(w.h.hostDir(), "smb.json"), 64<<10)
	if json.Unmarshal(b, &rep) == nil && rep.At != w.lastReport() && w.now().Sub(time.Unix(rep.At, 0)) < 2*time.Minute {
		snap := smbSnapshot{}
		if err := snap.readStatus(readCapped(filepath.Join(w.h.hostDir(), "smb-now.json"), 1<<20)); err != nil && rep.JSON {
			L.Once("smb-status", time.Hour, "shares", "warn", "couldn't read what smbstatus says: %v", err)
		}
		snap.neigh = parseNeigh(readCapped(filepath.Join(w.h.hostDir(), "smb-neigh"), 256<<10))
		if rep.Log {
			snap.events = parseSMBAuth(readCapped(filepath.Join(w.h.hostDir(), "smb-auth"), 256<<10))
		}
		w.handle(rep, snap)
	}
	w.checkBlocks()
}

func (w *SMBWatch) lastReport() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.state.At
}

func readCapped(p string, n int64) []byte {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, n))
	return b
}

// ---------- what the helper passes on ----------

type smbSession struct {
	addr, name, user string
	shares           []string
}

type smbEvent struct {
	line, addr, name, user, status string
	at                             time.Time
}

type smbSnapshot struct {
	sessions []smbSession
	neigh    map[string]string // address -> network card
	events   []smbEvent
}

// looseString takes what Samba writes as a string in one version and a number in another.
type looseString string

func (s *looseString) UnmarshalJSON(b []byte) error {
	var v string
	if json.Unmarshal(b, &v) != nil {
		v = strings.Trim(string(b), `"`)
	}
	*s = looseString(v)
	return nil
}

// readStatus reads "smbstatus -p --json" followed by "smbstatus -S --json".
func (n *smbSnapshot) readStatus(b []byte) error {
	type session struct {
		User    looseString `json:"username"`
		Machine looseString `json:"remote_machine"`
		Host    looseString `json:"hostname"`
	}
	type tcon struct {
		Service looseString `json:"service"`
		Session looseString `json:"session_id"`
	}
	all := map[string]*smbSession{}
	var order []string
	dec := json.NewDecoder(bytes.NewReader(b))
	for {
		var v struct {
			Sessions map[string]session `json:"sessions"`
			Tcons    map[string]tcon    `json:"tcons"`
		}
		if err := dec.Decode(&v); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		for id, s := range v.Sessions {
			addr := smbAddr(string(s.Host))
			if addr == "" {
				continue
			}
			name := peerText(string(s.Machine))
			if a, err := netip.ParseAddr(string(s.Machine)); err == nil && a.IsValid() {
				name = "" // Samba puts the address there when it has no name
			}
			all[id] = &smbSession{addr: addr, name: name, user: peerText(string(s.User))}
			order = append(order, id)
		}
		for _, t := range v.Tcons {
			if s := all[string(t.Session)]; s != nil && !strings.EqualFold(string(t.Service), "IPC$") {
				s.shares = addNew(s.shares, peerText(string(t.Service)), 16)
			}
		}
	}
	slices.Sort(order)
	for _, id := range order {
		slices.Sort(all[id].shares)
		n.sessions = append(n.sessions, *all[id])
	}
	return nil
}

// smbAddr is the address in Samba's "ipv4:192.168.1.10:49876" or "ipv6:fd00::10:49876".
func smbAddr(s string) string {
	kind, rest, ok := strings.Cut(s, ":")
	i := strings.LastIndexByte(rest, ':')
	if !ok || (kind != "ipv4" && kind != "ipv6") || i < 0 {
		return ""
	}
	a, err := netip.ParseAddr(strings.Trim(rest[:i], "[]"))
	if err != nil {
		return ""
	}
	return a.Unmap().WithZone("").String()
}

// parseNeigh reads "ip neigh show": "192.168.1.10 dev br0 lladdr 52:54:00:00:00:01 REACHABLE".
func parseNeigh(b []byte) map[string]string {
	out := map[string]string{}
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Fields(ln)
		if i := slices.Index(f, "lladdr"); i > 0 && i+1 < len(f) && reMAC.MatchString(f[i+1]) {
			if a, err := netip.ParseAddr(f[0]); err == nil {
				out[a.Unmap().WithZone("").String()] = strings.ToLower(f[i+1])
			}
		}
	}
	return out
}

var reMAC = regexp.MustCompile(`(?i)^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

// parseSMBAuth reads the sign-ins in Samba's JSON log. Everything the other computer said is
// inside JSON strings, so it can't pass for a line of its own.
func parseSMBAuth(b []byte) []smbEvent {
	var out []smbEvent
	for _, ln := range bytes.Split(b, []byte("\n")) {
		ln = bytes.TrimSpace(ln)
		if len(ln) == 0 || ln[0] != '{' {
			continue
		}
		var v struct {
			Timestamp string
			Type      string
			Auth      struct {
				Status        looseString `json:"status"`
				RemoteAddress looseString `json:"remoteAddress"`
				Service       looseString `json:"serviceDescription"`
				ClientAccount looseString `json:"clientAccount"`
				Workstation   looseString `json:"workstation"`
			} `json:"Authentication"`
		}
		if json.Unmarshal(ln, &v) != nil || v.Type != "Authentication" || !strings.HasPrefix(string(v.Auth.Service), "SMB") {
			continue
		}
		addr := smbAddr(string(v.Auth.RemoteAddress))
		if addr == "" {
			continue
		}
		at, _ := time.Parse("2006-01-02T15:04:05.999999-0700", v.Timestamp)
		out = append(out, smbEvent{line: string(ln), addr: addr, at: at, status: string(v.Auth.Status),
			name: peerText(strings.TrimLeft(string(v.Auth.Workstation), `\`)), user: peerText(string(v.Auth.ClientAccount))})
	}
	return out
}

// peerText makes text from another computer fit to show: no line breaks, no invisible or
// direction-changing characters, at most 40 characters.
func peerText(s string) string {
	if s == "null" {
		return ""
	}
	out := []rune{}
	for _, r := range s {
		if len(out) >= 40 {
			break
		}
		switch {
		case r == unicode.ReplacementChar || unicode.In(r, unicode.C, unicode.Zl, unicode.Zp):
			continue
		case unicode.IsSpace(r):
			r = ' '
		}
		out = append(out, r)
	}
	return strings.TrimSpace(string(out))
}

func addNew(list []string, s string, limit int) []string {
	if s == "" || slices.Contains(list, s) {
		return list
	}
	if len(list) >= limit {
		list = list[1:]
	}
	return append(list, s)
}

// ---------- looking at a report ----------

func (w *SMBWatch) handle(rep smbReport, snap smbSnapshot) {
	all := w.h.store.Get().SMB
	st, now := all.Settings.norm(), w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	first := w.fresh
	w.fresh, w.state = false, rep
	blocked := map[string]bool{}
	for _, b := range all.Blocked {
		blocked[b.Addr] = true
		w.works[b.Addr] = w.works[b.Addr] || slices.Contains(rep.Blocked, b.Addr)
	}
	if !st.On || w.h.panic != nil && w.h.panic.Locked() {
		return
	}
	starting := w.since == 0
	if starting {
		w.since, w.dirty = now.UnixMilli(), true
	}

	for _, c := range w.conns {
		c.live = false
	}
	touch := func(addr string) *smbConn {
		if blocked[addr] {
			return nil // the helper is closing it
		}
		c := w.conns[addr]
		if c == nil {
			if len(w.conns) >= 500 {
				return nil
			}
			c = &smbConn{addr: addr, first: now, tried: true}
			w.conns[addr] = c
		}
		c.last = now
		return c
	}
	seen := make(map[string]bool, len(snap.events))
	for _, e := range snap.events {
		seen[e.line] = true
		if w.seen[e.line] || first && now.Sub(e.at) > time.Minute {
			continue // counted before, perhaps by the hub before it restarted
		}
		if e.name != "" && len(w.names) < 1000 {
			w.names[e.addr] = e.name
		}
		switch e.status {
		case "NT_STATUS_OK":
			if c := touch(e.addr); c != nil {
				c.users, c.tried = addNew(c.users, e.user, 8), false
			}
		case "NT_STATUS_NO_SUCH_USER":
			// Windows tries its own user name first. Unraid lets a name it doesn't know in as a
			// guest, to public shares only. The same name again is no guessing; many names are.
			if c := touch(e.addr); c != nil && c.tried {
				c.users = addNew(c.users, e.user, 8)
			}
			if !slices.ContainsFunc(w.fails[e.addr], func(f smbFail) bool { return f.noUser && f.user == e.user }) {
				w.fail(e.addr, smbFail{now, e.user, true})
			}
		case "NT_STATUS_WRONG_PASSWORD", "NT_STATUS_LOGON_FAILURE", "NT_STATUS_ACCOUNT_LOCKED_OUT":
			w.fail(e.addr, smbFail{now, e.user, false})
		}
	}
	w.seen = seen
	for _, s := range snap.sessions {
		c := touch(s.addr)
		if c == nil {
			continue
		}
		if c.tried {
			c.users, c.tried = nil, false
		}
		c.live = true
		c.users = addNew(c.users, s.user, 8)
		for _, sh := range s.shares {
			c.shares = addNew(c.shares, sh, 16)
		}
		if s.name != "" {
			c.name = s.name
		}
	}

	learning := starting || now.UnixMilli() < w.since+int64(st.Learn)*24*3600*1000
	addrs := make([]string, 0, len(w.conns))
	for a, c := range w.conns {
		if n := w.names[a]; n != "" {
			c.name = n
		}
		if m := snap.neigh[a]; m != "" {
			c.mac = m
		}
		addrs = append(addrs, a)
	}
	slices.Sort(addrs)
	for _, a := range addrs {
		c := w.conns[a]
		switch {
		case blocked[a] || now.Sub(c.last) > smbGone:
			delete(w.conns, a)
		case c.done:
			if c.last.Equal(now) {
				if d := w.match(c); d != nil {
					w.remember(d, c, now)
				}
			}
		case learning || first || now.Sub(c.first) >= smbSettle:
			w.look(c, st, all.Blocked, now, learning, first)
		}
	}
	w.wrong(st, blocked, snap.neigh, now)
	w.tidy(now)
}

func (w *SMBWatch) fail(addr string, f smbFail) {
	if len(w.fails) >= 500 && w.fails[addr] == nil {
		return
	}
	l := append(w.fails[addr], f)
	if len(l) > 200 {
		l = l[len(l)-200:]
	}
	w.fails[addr] = l
}

// look decides about a computer that just connected: known, to be learned, or to be asked about.
// atStart: it was connected when the hub started, so a computer seen before isn't news.
func (w *SMBWatch) look(c *smbConn, st SMBSettings, blocked []SMBBlock, now time.Time, learning, atStart bool) {
	c.done = true
	d := w.match(c)
	if d == nil {
		if len(w.known) >= smbMaxKnown {
			w.known = w.known[1:] // sorted by when they were last seen (tidy)
		}
		d = &smbDevice{ID: randHex(6), First: now.UnixMilli(), New: true}
		w.known, w.saved = append(w.known, d), time.Time{}
	}
	namesake := w.namesake(d, c)
	w.remember(d, c, now)
	phones := w.h.approvals != nil && w.h.approvals.phones() > 0
	quiet := quietSMB(st.Quiet, c.addr, c.mac)
	for _, b := range blocked {
		if phones && !quiet && b.MAC != "" && b.MAC == c.mac && b.Addr != c.addr {
			c.done = w.ask(c, d, "back", "A blocked computer is back", "The computer you blocked at "+b.Addr+" is back at "+c.addr+", with the same network card. It "+c.what()+".", now)
			return
		}
	}
	if quiet || learning {
		d.New = false
		return
	}
	if !phones {
		return
	}
	if d.New {
		if now.UnixMilli()-d.Asked < smbAgain.Milliseconds() {
			return
		}
		text := c.who() + " " + c.what() + ". It hasn't been here before."
		if namesake != "" {
			text += " A computer with the same name was, at " + namesake + "."
		}
		if c.done = w.ask(c, d, "new", "New computer on your file shares", text, now); c.done {
			d.Asked, w.saved = now.UnixMilli(), time.Time{}
		}
		return
	}
	if away, why := w.h.approvals.Away(now); st.Away && away && !atStart && now.UnixMilli()-d.Away >= smbAgain.Milliseconds() {
		if c.done = w.ask(c, d, "away", "File shares used while you're away", c.who()+" "+c.what()+", during "+why+". It has been here before.", now); c.done {
			d.Away, w.saved = now.UnixMilli(), time.Time{}
		}
	}
}

// match finds the computer behind a connection: the same address and network card, the same card
// at a new address (DHCP), or the same address when there's no card to go by (through a router or
// VPN). Behind some Wi-Fi extenders every computer shows the extender's card, so a card moves to
// a new address only when its old one isn't in use and the names, when known, agree.
func (w *SMBWatch) match(c *smbConn) *smbDevice {
	var card, addr *smbDevice
	for _, d := range w.known {
		here := slices.Contains(d.Addrs, c.addr)
		switch {
		case here && c.mac != "" && d.MAC == c.mac:
			return d
		case c.mac != "" && d.MAC == c.mac:
			card = d
		case here && (c.mac == "" || d.MAC == ""):
			addr = d
		}
	}
	if card != nil && (card.Name == "" || c.name == "" || strings.EqualFold(card.Name, c.name)) {
		free := true
		for _, a := range card.Addrs {
			if o := w.conns[a]; o != nil && o != c && o.live && isV4(a) && isV4(c.addr) {
				free = false
			}
		}
		if free {
			return card
		}
	}
	return addr
}

// nameOf is what the computer at an address calls itself, when the helper has passed that on.
func (w *SMBWatch) nameOf(addr string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c := w.conns[addr]; c != nil && c.name != "" {
		return c.name
	}
	if d := w.at(addr); d != nil {
		return d.Name
	}
	return w.names[addr]
}

func isV4(a string) bool { return !strings.Contains(a, ":") }

// namesake is where another computer with the same name was seen, for the prompt.
func (w *SMBWatch) namesake(d *smbDevice, c *smbConn) string {
	for _, o := range w.known {
		if o != d && c.name != "" && strings.EqualFold(o.Name, c.name) && len(o.Addrs) > 0 && !o.New {
			return o.Addrs[0]
		}
	}
	return ""
}

func (w *SMBWatch) remember(d *smbDevice, c *smbConn, now time.Time) {
	if len(d.Addrs) == 0 || d.Addrs[0] != c.addr {
		d.Addrs = append([]string{c.addr}, slices.DeleteFunc(d.Addrs, func(a string) bool { return a == c.addr })...)
		if len(d.Addrs) > 6 {
			d.Addrs = d.Addrs[:6]
		}
		for _, o := range w.known { // the address belongs to this one now
			if o != d {
				o.Addrs = slices.DeleteFunc(o.Addrs, func(a string) bool { return a == c.addr })
			}
		}
	}
	if c.mac != "" {
		d.MAC = c.mac
	}
	if c.name != "" {
		d.Name = c.name
	}
	for _, u := range c.users {
		d.Users = addNew(d.Users, u, 8)
	}
	for _, s := range c.shares {
		d.Shares = addNew(d.Shares, s, 16)
	}
	d.Last = now.UnixMilli()
	w.dirty = true
}

// who and what are the prompt's words: "LAPTOP at 192.168.1.10", "connected as bob to media, docs".
func (c *smbConn) who() string {
	if c.name == "" {
		return "A device at " + c.addr
	}
	return c.name + " at " + c.addr
}

func (c *smbConn) what() string {
	if c.tried {
		return "tried to sign in as " + someOf(c.users, 3) + ", which isn't a user here, so it can have guest access at most"
	}
	s := "connected as " + someOf(c.users, 3)
	if len(c.users) == 1 && c.users[0] == "nobody" {
		s = "connected as a guest"
	}
	if len(c.shares) > 0 {
		s += " to " + someOf(c.shares, 5)
	}
	return s
}

func someOf(l []string, n int) string {
	if len(l) == 0 {
		return "an unknown user"
	}
	if len(l) <= n {
		return strings.Join(l, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(l[:n], ", "), len(l)-n)
}

// quietSMB reports whether an address or its network card is on the quiet list.
func quietSMB(quiet []string, addr, mac string) bool {
	a, _ := netip.ParseAddr(addr)
	for _, q := range quiet {
		if mac != "" && q == mac {
			return true
		}
		if p, err := netip.ParsePrefix(q); err == nil && p.Contains(a) {
			return true
		}
		if o, err := netip.ParseAddr(q); err == nil && o == a {
			return true
		}
	}
	return false
}

// parseQuiet checks one line of the quiet list. Names don't count: anyone can take one.
func parseQuiet(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if reMAC.MatchString(s) {
		return s, nil
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().WithZone("").String(), nil
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked().String(), nil
	}
	return "", fmt.Errorf("%q isn't an address (192.168.1.10), a range (192.168.1.0/28) or a network card (52:54:00:12:34:56)", peerText(s))
}

// wrong asks about an address with many wrong passwords.
func (w *SMBWatch) wrong(st SMBSettings, blocked map[string]bool, neigh map[string]string, now time.Time) {
	for addr, l := range w.fails {
		l = slices.DeleteFunc(l, func(f smbFail) bool { return now.Sub(f.at) > smbWrongWithin })
		w.fails[addr] = l
		if len(l) == 0 || blocked[addr] {
			delete(w.fails, addr)
			continue
		}
		if st.Wrong == 0 || len(l) < st.Wrong || w.hush[addr].After(now) || quietSMB(st.Quiet, addr, neigh[addr]) || w.h.approvals == nil || w.h.approvals.phones() == 0 {
			continue
		}
		c := &smbConn{addr: addr, mac: neigh[addr], name: w.names[addr]}
		var users []string
		passwords := 0
		for _, f := range l {
			users = addNew(users, f.user, 50)
			if !f.noUser {
				passwords++
			}
		}
		what := "wrong passwords"
		switch passwords {
		case 0:
			what = "user names that don't exist here"
		case len(l):
		default:
			what = "wrong passwords and user names"
		}
		text := fmt.Sprintf("%s tried %d %s in the last 10 minutes, as %s.", c.who(), len(l), what, someOf(users, 4))
		var d *smbDevice
		if d = w.match(c); d != nil && !d.New {
			text += " It has been here before, so it can also be an old password it saved."
		}
		if w.ask(c, d, "wrong", "Wrong passwords on your file shares", text, now) {
			w.hush[addr] = now.Add(time.Hour)
			delete(w.fails, addr)
		}
	}
}

// ask puts a prompt on the phones. False: too many already, so it's tried again on the next
// report (new computers), and the Server page lists it meanwhile.
func (w *SMBWatch) ask(c *smbConn, d *smbDevice, why, title, text string, now time.Time) bool {
	open, same := w.h.approvals.openShares(c.addr, why)
	if same {
		return true
	}
	w.asked = slices.DeleteFunc(w.asked, func(t time.Time) bool { return now.Sub(t) > time.Hour })
	if open >= smbMaxOpen || len(w.asked) >= smbMaxHour {
		if now.Sub(w.over) > 6*time.Hour {
			w.over = now
			L.Warnf("shares", "more computers on the file shares than the phone is asked about at once: see the Server page")
			go func() {
				_ = w.h.guard.sendFn("Many new computers on your file shares", "More computers are using the file shares, or trying passwords, than your phone is asked about at once. The hub's Server page lists them.")
			}()
		}
		return false
	}
	w.asked = append(w.asked, now)
	ap := &Approval{Kind: "share", Title: title, Text: text + " Block cuts it off and refuses its address until you undo it on the hub's Server page.", Device: c.name, IP: c.addr, why: why}
	if d != nil {
		ap.dev = d.ID
	}
	w.h.approvals.add(ap)
	return true
}

// tidy forgets computers unseen for 90 days, keeps the list in order and saves it.
func (w *SMBWatch) tidy(now time.Time) {
	n := len(w.known)
	w.known = slices.DeleteFunc(w.known, func(d *smbDevice) bool { return now.UnixMilli()-d.Last > smbForget.Milliseconds() })
	slices.SortStableFunc(w.known, func(a, b *smbDevice) int { return int((a.Last - b.Last) / 1000) })
	for a, t := range w.hush {
		if now.After(t) {
			delete(w.hush, a)
		}
	}
	for a := range w.names {
		if w.conns[a] == nil && w.fails[a] == nil {
			delete(w.names, a)
		}
	}
	if len(w.known) != n || w.dirty && now.Sub(w.saved) > 10*time.Minute {
		w.save(now)
	}
}

func (w *SMBWatch) save(now time.Time) {
	b, err := json.Marshal(map[string]any{"since": w.since, "devices": w.known})
	if err == nil {
		err = writeFileAtomic(w.path, b, 0o600)
	}
	if err != nil {
		L.Once("smb-save", time.Hour, "shares", "error", "can't save the computers seen: %v", err)
		return
	}
	w.saved, w.dirty = now, false
}

// ---------- blocking ----------

// syncWant tells the helper what to do. It works towards this file, so a missed run, a restart of
// Samba or a reboot of the server ends in the same place.
func (w *SMBWatch) syncWant() {
	st := w.h.store.Get().SMB
	s := st.Settings.norm()
	f := filepath.Join(w.h.hostDir(), "smb-want")
	var b strings.Builder
	if s.On {
		b.WriteString("watch\n")
		if s.Wrong > 0 {
			b.WriteString("log\n")
		}
	}
	for _, x := range st.Blocked {
		if a, err := netip.ParseAddr(x.Addr); err == nil {
			b.WriteString("block " + a.String() + "\n")
		}
	}
	b.WriteString("end\n")
	old, err := os.ReadFile(f)
	if err != nil && b.Len() == len("end\n") || string(old) == b.String() {
		return // never used, or nothing changed
	}
	if err := writeFileAtomic(f, []byte(b.String()), 0o644); err != nil {
		L.Errorf("shares", "can't tell the helper what to watch and block: %v", err)
	}
}

// Block keeps an address off the shares until it's undone.
func (w *SMBWatch) Block(addr, by string) (string, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(addr))
	if err != nil {
		return "", errors.New("that isn't an address")
	}
	a = a.Unmap().WithZone("")
	if a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() {
		return "", errors.New("that's the server itself")
	}
	now := w.now()
	w.mu.Lock()
	add := []SMBBlock{{Addr: a.String()}}
	if c := w.conns[a.String()]; c != nil && c.mac != "" {
		// a computer that uses IPv4 and IPv6 at once would just go on with the other
		for o, oc := range w.conns {
			if oc.mac == c.mac && oc.live && isV4(o) != isV4(c.addr) {
				add = append(add, SMBBlock{Addr: o})
			}
		}
	}
	for i := range add {
		b := &add[i]
		b.At, b.By = now.UnixMilli(), by
		if d := w.at(b.Addr); d != nil {
			b.Name, b.MAC, b.User = d.Name, d.MAC, someOf(d.Users, 3)
		} else {
			b.Name = w.names[b.Addr]
		}
		delete(w.conns, b.Addr)
		delete(w.fails, b.Addr)
		delete(w.told, b.Addr)
		delete(w.works, b.Addr)
	}
	w.mu.Unlock()
	fresh := false
	err = w.h.store.Update(func(s *State) error {
		for _, b := range add {
			if slices.ContainsFunc(s.SMB.Blocked, func(x SMBBlock) bool { return x.Addr == b.Addr }) {
				continue
			}
			if len(s.SMB.Blocked) >= smbMaxBlocks {
				return fmt.Errorf("%d addresses are blocked already: undo some on the Server page first", smbMaxBlocks)
			}
			s.SMB.Blocked = append(s.SMB.Blocked, b)
			fresh = true
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	w.syncWant()
	if !fresh {
		return a.String() + " was blocked already", nil
	}
	L.Warnf("shares", "%s is blocked from the file shares by %s", a, by)
	if hs, ok := w.h.helper(); !ok || hs.Version < smbHelperVersion {
		return "Not blocked yet: the RaidPilot helper isn't running on the server, or is too old. It's blocked once that runs", nil
	}
	return "Blocked: " + a.String() + " is cut off within seconds, until you undo it", nil
}

// at is the computer last seen at an address (caller holds mu).
func (w *SMBWatch) at(addr string) *smbDevice {
	for _, d := range w.known {
		if slices.Contains(d.Addrs, addr) {
			return d
		}
	}
	return nil
}

func (w *SMBWatch) Undo(addr, by string) error {
	found := false
	err := w.h.store.Update(func(s *State) error {
		s.SMB.Blocked = slices.DeleteFunc(s.SMB.Blocked, func(b SMBBlock) bool {
			found = found || b.Addr == addr
			return b.Addr == addr
		})
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return errors.New("that address isn't blocked")
	}
	w.mu.Lock()
	if d := w.at(addr); d != nil {
		d.New = false
		w.save(w.now())
	}
	w.mu.Unlock()
	w.syncWant()
	L.Warnf("shares", "%s may use the file shares again (%s)", addr, by)
	return nil
}

// checkBlocks says so, once, when a block hasn't taken hold after two minutes.
func (w *SMBWatch) checkBlocks() {
	now := w.now()
	for _, b := range w.h.store.Get().SMB.Blocked {
		if now.Sub(time.UnixMilli(b.At)) < 2*time.Minute || now.Sub(w.start) < 2*time.Minute {
			continue
		}
		w.mu.Lock()
		tell := !w.works[b.Addr] && !w.told[b.Addr]
		w.told[b.Addr] = w.told[b.Addr] || tell
		w.mu.Unlock()
		if tell {
			L.Errorf("shares", "%s is not blocked from the file shares: see the Server page", b.Addr)
			_ = w.h.guard.sendFn("A block on the file shares isn't working", b.Addr+" should be blocked from the file shares, but the server hasn't done it. Look at the hub's Server page, or turn file sharing off there.")
		}
	}
}

// ---------- the phone's side ----------

// openShares counts the file-share prompts waiting for an answer; same: one is this very question.
func (a *Approvals) openShares(addr, why string) (n int, same bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, ap := range a.pending {
		if ap.Kind == "share" {
			n++
			same = same || ap.IP == addr && ap.why == why
		}
	}
	return n, same
}

func (a *Approvals) finishShare(ap *Approval, answer, by string) string {
	w, act, result := a.h.smb, answer, ""
	if answer == "timeout" {
		act = w.settings().Then
	}
	switch act {
	case "me":
		result = w.trust(ap)
	case "block":
		var err error
		if result, err = w.Block(ap.IP, by); err != nil {
			result = "Not blocked: " + err.Error()
		} else {
			a.dismissShares(ap.IP, result)
		}
	case "panic":
		result = "Panic button pressed"
		go a.panic(by)
	default:
		result = "Left as it was"
	}
	if answer == "timeout" {
		result = "No answer: " + strings.ToLower(result[:1]) + result[1:]
	}
	a.closed(ap, answer, by, result)
	L.Warnf("approvals", "%s: %s (answered by %s)", ap.Title, result, by)
	return result
}

// trust is "That was me".
func (w *SMBWatch) trust(ap *Approval) string {
	now := w.now()
	w.mu.Lock()
	for _, d := range w.known {
		if d.ID == ap.dev && ap.why != "wrong" {
			d.New = false
			w.save(now)
		}
	}
	w.mu.Unlock()
	switch ap.why {
	case "wrong":
		w.mu.Lock()
		w.hush[ap.IP] = now.Add(24 * time.Hour)
		w.mu.Unlock()
		return "Confirmed: its wrong passwords aren't asked about for a day"
	case "back":
		// the address it was blocked at stays blocked; the card is no longer followed
		w.mu.Lock()
		d := w.at(ap.IP)
		w.mu.Unlock()
		_ = w.h.store.Update(func(s *State) error {
			for i := range s.SMB.Blocked {
				if d != nil && s.SMB.Blocked[i].MAC == d.MAC {
					s.SMB.Blocked[i].MAC = ""
				}
			}
			return nil
		})
		return "Confirmed: it may use its new address"
	case "new":
		return "Confirmed: it's remembered, and not asked about again"
	}
	return "Confirmed"
}

// shareAnswer says whether this sign-in may answer a file-share prompt. An app's token comes from
// the app password alone, so it could wave a stranger through or cut off a computer. The phones
// that got the prompt were set up with the hub code: only their own sign-in counts, or a browser.
func (h *Hub) shareAnswer(s *Session, promptID, keyID, answer string) error {
	h.approvals.mu.Lock()
	ap := h.approvals.pending[promptID]
	share := ap != nil && ap.Kind == "share"
	h.approvals.mu.Unlock()
	if !share || !s.App || answer == "panic" { // any app can press the panic button already
		return nil
	}
	for _, k := range h.store.Get().UnlockKeys {
		if k.ID != keyID || s.Kind != "android" {
			continue
		}
		// Phones set up before the hub kept their sign-in: the one that was there at the time,
		// with the same name.
		if k.Session == s.ID || k.Session == "" && k.Device == s.Device && s.Created.UnixMilli() <= k.Added {
			return nil
		}
	}
	// Shelf takes "signed out" as a reason to try the relay, where the phone's own key counts.
	return errors.New("this phone was signed out since it was set up to unlock the server: set that up again in the RaidPilot app, or answer on the hub's Server page")
}

// ---------- routes ----------

func (w *SMBWatch) view() map[string]any {
	all := w.h.store.Get().SMB
	st, now := all.Settings.norm(), w.now()
	hs, alive := w.h.helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	rep := w.state
	current := rep.At > 0 && now.Sub(time.Unix(rep.At, 0)) < 2*time.Minute
	blocked := []map[string]any{}
	for _, b := range all.Blocked {
		state := "waiting"
		switch {
		case current && slices.Contains(rep.Blocked, b.Addr):
			state = "on"
		case current && slices.Contains(rep.Refused, b.Addr):
			state = "own"
		}
		blocked = append(blocked, map[string]any{"addr": b.Addr, "name": b.Name, "user": b.User, "at": b.At, "by": b.By, "state": state})
	}
	devices := []map[string]any{}
	for i := len(w.known) - 1; i >= 0; i-- {
		d := w.known[i]
		live := slices.ContainsFunc(d.Addrs, func(a string) bool { c := w.conns[a]; return c != nil && c.live })
		m := map[string]any{"id": d.ID, "mac": d.MAC, "name": d.Name, "users": d.Users, "shares": d.Shares, "first": d.First, "last": d.Last, "new": d.New, "live": live && current}
		if len(d.Addrs) > 0 {
			m["addr"] = d.Addrs[0]
		}
		devices = append(devices, m)
	}
	learn := int64(0)
	if st.On {
		learn = w.since + int64(st.Learn)*24*3600*1000
		if w.since == 0 || learn < now.UnixMilli() {
			learn = 0
		}
	}
	return map[string]any{"settings": st, "helper": alive && hs.Version >= smbHelperVersion, "current": current, "running": rep.Running, "json": rep.JSON,
		"log": rep.Log, "error": rep.Error, "learnUntil": learn, "started": w.since > 0, "blocked": blocked, "devices": devices, "phones": w.h.approvals.phones()}
}

func (h *Hub) smbRoutes(mux *http.ServeMux) {
	w := h.smb
	// Browsers only: an app's token never sees the list, blocks, undoes or changes a setting.
	route := func(pat string, fn func(rw http.ResponseWriter, r *http.Request, s *Session)) {
		mux.HandleFunc(pat, h.api(func(rw http.ResponseWriter, r *http.Request, s *Session) {
			if s.App {
				jsonErr(rw, 403, errors.New("apps can't do this: use the hub in a browser"))
				return
			}
			fn(rw, r, s)
		}))
	}
	type body struct {
		Settings       SMBSettings
		Addr, ID, Code string
	}
	read := func(rw http.ResponseWriter, r *http.Request, code bool) (in body, ok bool) {
		if readJSON(r, &in) != nil {
			jsonErr(rw, 400, errors.New("bad request"))
			return in, false
		}
		if code {
			if err := h.checkCode(r, in.Code); err != nil {
				jsonErr(rw, 403, err)
				return in, false
			}
		}
		return in, true
	}
	route("GET /api/server/shares", func(rw http.ResponseWriter, r *http.Request, s *Session) { writeJSON(rw, 200, w.view()) })
	route("PUT /api/server/shares/settings", func(rw http.ResponseWriter, r *http.Request, s *Session) {
		in, ok := read(rw, r, true)
		if !ok {
			return
		}
		quiet := []string{}
		for _, q := range in.Settings.Quiet {
			if strings.TrimSpace(q) == "" {
				continue
			}
			v, err := parseQuiet(q)
			if err != nil {
				jsonErr(rw, 400, err)
				return
			}
			quiet = addNew(quiet, v, 100)
		}
		in.Settings.Set, in.Settings.Quiet = true, quiet
		n, was := in.Settings.norm(), w.settings()
		if err := h.store.Update(func(st *State) error { st.SMB.Settings = n; return nil }); err != nil {
			jsonErr(rw, 500, err)
			return
		}
		if n.On && !was.On { // learn again: what was connected meanwhile is unknown
			w.mu.Lock()
			w.since, w.conns, w.fails = 0, map[string]*smbConn{}, map[string][]smbFail{}
			w.save(w.now())
			w.mu.Unlock()
		}
		w.syncWant()
		L.Warnf("shares", "file-share prompt settings changed by %s: %s", who(s), onOff(n.On))
		writeJSON(rw, 200, n)
	})
	route("POST /api/server/shares/block", func(rw http.ResponseWriter, r *http.Request, s *Session) {
		in, ok := read(rw, r, false) // it only protects, so no code
		if !ok {
			return
		}
		res, err := w.Block(in.Addr, who(s))
		if err != nil {
			jsonErr(rw, 409, err)
			return
		}
		h.approvals.dismissShares(strings.TrimSpace(in.Addr), res)
		writeJSON(rw, 200, map[string]any{"result": res})
	})
	route("POST /api/server/shares/undo", func(rw http.ResponseWriter, r *http.Request, s *Session) {
		in, ok := read(rw, r, true)
		if !ok {
			return
		}
		if err := w.Undo(in.Addr, who(s)); err != nil {
			jsonErr(rw, 409, err)
			return
		}
		writeJSON(rw, 200, map[string]any{"ok": true})
	})
	route("POST /api/server/shares/forget", func(rw http.ResponseWriter, r *http.Request, s *Session) {
		in, ok := read(rw, r, false) // it's asked about again, so no code
		if !ok {
			return
		}
		w.mu.Lock()
		w.known = slices.DeleteFunc(w.known, func(d *smbDevice) bool { return d.ID == in.ID })
		w.save(w.now())
		w.mu.Unlock()
		writeJSON(rw, 200, map[string]any{"ok": true})
	})
}

// dismissShares closes the other prompts about an address that has just been blocked.
func (a *Approvals) dismissShares(addr, result string) {
	var ids []string
	a.mu.Lock()
	for _, ap := range a.pending {
		if ap.Kind == "share" && ap.IP == addr {
			ids = append(ids, ap.ID)
		}
	}
	a.mu.Unlock()
	for _, id := range ids {
		a.dismiss(id, result)
	}
}
