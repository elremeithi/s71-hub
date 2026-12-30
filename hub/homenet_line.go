package main

// The line to the internet: whether it answers, and how fast it is.

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// ---------- does it answer ----------

const (
	hnLook    = 30 * time.Second
	hnLookBad = 5 * time.Second // while something is wrong
	hnSayFrom = 2 * time.Minute // shorter ones are in the list, without a notice
)

// hnLine is what is known about the line right now. Its fields are under HomeNet.mu, except the first three.
type hnLine struct {
	dial  func(ctx context.Context, network, addr string) (net.Conn, error)
	to    []string                        // answer everywhere, and have done so for years
	names func(ctx context.Context) error // for tests

	turn     int
	bad      int       // so many times in a row nothing answered
	badFrom  time.Time // since the first of them
	badNames int
	hadNames bool // Pi-hole did find names once: before that, its address may simply be wrong
	namesAt  time.Time
	up       bool
	looked   time.Time
	began    time.Time // the first look since RaidPilot started
	hadUp    bool
	ms       int
	recent   []int // the last answers, in ms; -1: none
	hour     hnHour
	hourMs   []int
	routerIP string
	routerAt time.Time
}

func (l *hnLine) reset() {
	l.bad, l.badNames, l.looked, l.recent = 0, 0, time.Time{}, nil
}

func (l *hnLine) view() map[string]any {
	return map[string]any{"looked": l.looked, "up": l.up, "ms": l.ms, "recent": hnItems(l.recent), "router": l.routerIP, "to": hnItems(l.to)}
}

// reach connects to an address and says how long that took. A machine that refuses is there as well.
func (l *hnLine) reach(ctx context.Context, addr string) (time.Duration, bool) {
	from := time.Now()
	c, err := l.dial(ctx, "tcp", addr)
	took := time.Since(from)
	if err == nil {
		c.Close()
		return took, true
	}
	return took, errors.Is(err, syscall.ECONNREFUSED)
}

// answers asks one address after the other, so that no single one decides.
func (n *HomeNet) answers(ctx context.Context) (time.Duration, bool) {
	l := &n.line
	n.mu.Lock()
	l.turn++
	first := l.to[l.turn%len(l.to)]
	n.mu.Unlock()
	if took, ok := l.reach(ctx, first); ok {
		return took, true
	}
	type got struct {
		took time.Duration
		ok   bool
	}
	all := make(chan got, len(l.to))
	for _, a := range l.to {
		go func() {
			took, ok := l.reach(ctx, a)
			all <- got{took, ok}
		}()
	}
	for range l.to {
		if g := <-all; g.ok {
			return g.took, true
		}
	}
	return 0, false
}

// findRouter is the router's address, if it answers there while all is well: one that never answers
// couldn't say anything later either.
func (n *HomeNet) findRouter(ctx context.Context) string {
	var g struct {
		Gateway []struct{ Family, Address string }
	}
	var all []string
	if n.h.pihole != nil && n.h.pihole.Enabled() && n.h.pihole.call(ctx, http.MethodGet, "/network/gateway", nil, &g) == nil {
		for _, x := range g.Gateway {
			all = append(all, x.Address)
		}
	}
	for _, ip := range maybeRouter(unraidAddr(), all) {
		if n.routerThere(ctx, ip) {
			return ip
		}
	}
	return ""
}

// maybeRouter is where the router may be: where Pi-hole sends what goes out, unless that's Docker's own
// network, and else the first address at home, which it nearly always has.
func maybeRouter(home string, gateways []string) (out []string) {
	at, err := netip.ParseAddr(home)
	known := err == nil && at.Is4() && at.IsPrivate()
	docker := netip.MustParsePrefix("172.16.0.0/12")
	for _, g := range gateways {
		ip, err := netip.ParseAddr(g)
		if err != nil || !ip.Is4() || !ip.IsPrivate() || ip == at {
			continue
		}
		if known && ip.As4()[0] == at.As4()[0] && ip.As4()[1] == at.As4()[1] || !known && !docker.Contains(ip) {
			out = append(out, g)
		}
	}
	if known {
		b := at.As4()
		b[3] = 1
		if first := netip.AddrFrom4(b); first != at && !slices.Contains(out, first.String()) {
			out = append(out, first.String())
		}
	}
	return out
}

// routerThere asks the router itself: whether it's the line or something at home.
func (n *HomeNet) routerThere(ctx context.Context, ip string) bool {
	for _, port := range []string{"80", "443", "53"} {
		c, stop := context.WithTimeout(ctx, 1500*time.Millisecond)
		_, ok := n.line.reach(c, net.JoinHostPort(ip, port))
		stop()
		if ok {
			return true
		}
	}
	return false
}

// namesWork asks Pi-hole for a name that always exists. When only that fails, everything seems to be
// down while the line is fine.
func (n *HomeNet) namesWork(ctx context.Context) error {
	if n.line.names != nil {
		return n.line.names(ctx)
	}
	at := ""
	if n.h.pihole != nil && n.h.pihole.Enabled() {
		at = n.h.piholeDNS()
	}
	if at == "" {
		return nil
	}
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return n.line.dial(ctx, network, at)
	}}
	ctx, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	_, err := r.LookupHost(ctx, "one.one.one.one.")
	return err
}

func (n *HomeNet) lookLine(ctx context.Context) time.Duration {
	if !n.settings().Watch {
		n.mu.Lock()
		n.line.reset()
		n.endAway(n.now(), false) // nobody knows how long it still took
		n.mu.Unlock()
		return 20 * time.Second
	}
	took, ok := n.answers(ctx)
	if ctx.Err() != nil {
		return time.Second
	}
	now := n.now()
	n.mu.Lock()
	routerAt, routerIP, namesAt := n.line.routerAt, n.line.routerIP, n.line.namesAt
	n.mu.Unlock()
	if ok && (now.Sub(routerAt) > 6*time.Hour || routerIP == "" && now.Sub(routerAt) > 10*time.Minute) {
		routerIP = n.findRouter(ctx)
		n.mu.Lock()
		n.line.routerIP, n.line.routerAt = routerIP, now
		n.mu.Unlock()
	}
	var names error
	if ok && now.Sub(namesAt) > time.Minute || ok && n.badNames() > 0 {
		names = n.namesWork(ctx)
		n.mu.Lock()
		n.line.namesAt = now
		n.mu.Unlock()
	} else if ok {
		names = errSkipped
	}
	where := ""
	if !ok && routerIP != "" {
		where = "home"
		if n.routerThere(ctx, routerIP) {
			where = "line"
		}
	}
	return n.lineStep(now, ok, took, names, where)
}

var errSkipped = errors.New("not looked")

func (n *HomeNet) badNames() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.line.badNames
}

// lineStep takes in what one look found, and says when to look again.
func (n *HomeNet) lineStep(now time.Time, ok bool, took time.Duration, names error, where string) time.Duration {
	n.mu.Lock()
	defer n.mu.Unlock()
	l := &n.line
	l.looked, l.up, l.hadUp = now, ok, l.hadUp || ok
	if l.began.IsZero() {
		l.began = now
	}
	ms := max(1, int(took.Milliseconds()))
	if !ok {
		ms = -1
	}
	l.recent = lastOf(append(l.recent, ms), 60)
	n.lineHour(now, ms)
	open := n.openAway()
	if !ok {
		if l.bad++; l.bad == 1 {
			l.badFrom = now
		}
		// Once can be anything, and while the server starts the network may need a moment.
		if l.bad >= 2 && (l.hadUp || now.Sub(l.began) > 2*time.Minute) {
			if open != nil && open.What == "names" { // now it's all gone
				n.endAway(l.badFrom, true)
				open = nil
			}
			if open == nil {
				n.st.Aways = append(n.st.Aways, hnAway{From: l.badFrom, What: where})
				L.Warnf(homenetApp, "the internet doesn't answer%s", map[string]string{"line": ", but the router does", "home": ", and neither does the router"}[where])
				_ = n.save()
			} else if where == "line" && open.What != "line" { // the router is back, the line isn't
				open.What = where
			}
		}
		return hnLookBad
	}
	l.ms, l.bad = ms, 0
	if open != nil && open.What != "names" {
		n.endAway(now, true)
		open = nil
	}
	switch {
	case errors.Is(names, errSkipped):
	case names != nil:
		if !l.hadNames {
			return hnLook
		}
		if l.badNames++; l.badNames == 1 {
			l.badFrom = now
		}
		if l.badNames >= 3 && open == nil {
			n.st.Aways = append(n.st.Aways, hnAway{From: l.badFrom, What: "names"})
			L.Warnf(homenetApp, "the internet answers, but Pi-hole doesn't find names: %v", names)
			_ = n.save()
		}
		return hnLookBad
	default:
		l.badNames, l.hadNames = 0, true
		if open != nil {
			n.endAway(now, true)
		}
	}
	return hnLook
}

func (n *HomeNet) openAway() *hnAway {
	if len(n.st.Aways) > 0 {
		if a := &n.st.Aways[len(n.st.Aways)-1]; a.To == nil {
			return a
		}
	}
	return nil
}

func (n *HomeNet) endAway(now time.Time, sure bool) {
	a := n.openAway()
	if a == nil {
		return
	}
	a.To = &now
	long := a.long()
	_ = n.save()
	what := "The internet"
	if a.What == "names" {
		what = "Pi-hole"
	}
	L.Infof(homenetApp, "%s is back after %s", what, hnLong(long))
	if !sure || long < hnSayFrom || !n.st.Settings.WatchSay {
		return
	}
	text := map[string]string{
		"line":  "Your router answered all the time, so it was the provider's line.",
		"home":  "Your router didn't answer either, so it was something at home.",
		"names": "The line itself was fine: Pi-hole didn't find names, and then nothing opens.",
	}[a.What]
	n.say("WARNING", fmt.Sprintf("%s was away for %s", what, hnLong(long)),
		strings.TrimSpace(fmt.Sprintf("From %s to %s. %s", a.From.Local().Format("15:04"), now.Local().Format("15:04"), text)))
}

// hnLong writes how long something took: 40 seconds, 12 minutes, 1 h 5 min.
func hnLong(d time.Duration) string {
	switch {
	case d < 90*time.Second:
		return plural(int(d.Round(time.Second).Seconds()), "second")
	case d < 90*time.Minute:
		return plural(int(d.Round(time.Minute).Minutes()), "minute")
	case d < 48*time.Hour:
		m := int(d.Round(time.Minute).Minutes())
		return fmt.Sprintf("%d h %d min", m/60, m%60)
	}
	return plural(int(d.Hours()/24), "day")
}

// lineHour keeps one line for every hour: how long an answer usually takes, and how many were lost.
func (n *HomeNet) lineHour(now time.Time, ms int) {
	l := &n.line
	if t := now.Truncate(time.Hour).Unix(); l.hour.T != t {
		if l.hour.All > 0 {
			n.st.Hours = append(n.st.Hours, l.hour)
			n.dirty = true
		}
		l.hour, l.hourMs = hnHour{T: t}, nil
		if k := len(n.st.Hours); k > 0 && n.st.Hours[k-1].T == t { // RaidPilot was started again within the hour
			l.hour = n.st.Hours[k-1]
			n.st.Hours = n.st.Hours[:k-1]
		}
	}
	l.hour.All++
	if ms < 0 {
		l.hour.Lost++
		return
	}
	l.hourMs = append(l.hourMs, ms)
	s := slices.Sorted(slices.Values(l.hourMs))
	l.hour.Ms = s[len(s)/2]
}

// ---------- how fast it is ----------

type hnSpeed struct {
	T      int64   `json:"t"`
	Down   float64 `json:"down"` // Mbit/s
	Up     float64 `json:"up"`
	Ms     int     `json:"ms"`               // an answer while nothing else goes on
	Loaded int     `json:"loaded,omitempty"` // and while it's busy: what makes calls stutter
	Used   int     `json:"used"`             // MB
	From   string  `json:"from,omitempty"`   // the airport code of Cloudflare's nearest place
	By     string  `json:"by,omitempty"`     // "asked": by somebody on the page
	Err    string  `json:"err,omitempty"`
}

// hnSpeeding measures. One at a time.
type hnSpeeding struct {
	at string

	mu    sync.Mutex
	busy  bool
	phase string // ping, down, up
	now   float64
	tried time.Time
	slow  int
	said  time.Time
}

func (s *hnSpeeding) view() any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.busy {
		return nil
	}
	return map[string]any{"phase": s.phase, "now": s.now}
}

func (s *hnSpeeding) tell(phase string, now float64) {
	s.mu.Lock()
	s.phase, s.now = phase, now
	s.mu.Unlock()
}

// nextSpeed is when it measures by itself again, in unix seconds; 0: it doesn't. With n.mu held.
func (n *HomeNet) nextSpeed() int64 {
	if n.st.Settings.SpeedEvery == 0 {
		return 0
	}
	last := int64(0)
	for i := len(n.speeds) - 1; i >= 0; i-- {
		if n.speeds[i].By == "" {
			last = n.speeds[i].T
			break
		}
	}
	return max(n.now().Unix(), last+int64(n.st.Settings.SpeedEvery)*3600)
}

func (n *HomeNet) lookSpeed(ctx context.Context) time.Duration {
	n.mu.Lock()
	next, away := n.nextSpeed(), n.openAway() != nil
	n.mu.Unlock()
	n.speed.mu.Lock()
	tried := n.speed.tried
	n.speed.mu.Unlock()
	if next > 0 && !away && n.now().Unix() >= next && n.now().Sub(tried) > 30*time.Minute {
		n.speed.start(n, true)
	}
	return time.Minute
}

func (s *hnSpeeding) start(n *HomeNet, itself bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return false
	}
	s.busy, s.phase, s.now, s.tried = true, "ping", 0, n.now()
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), 90*time.Second)
		defer stop()
		r, err := s.measure(ctx, n.settings().SpeedMost, n.line.dial, n.line.to[0])
		r.T = n.now().Unix()
		if !itself {
			r.By = "asked"
		}
		if err != nil {
			r.Err = err.Error()
			L.Warnf(homenetApp, "the speed couldn't be measured: %v", err)
		} else {
			L.Infof(homenetApp, "%.0f Mbit/s down, %.0f up, %d ms, with %d MB", r.Down, r.Up, r.Ms, r.Used)
		}
		n.keepSpeed(r)
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()
	return true
}

func (n *HomeNet) keepSpeed(r hnSpeed) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.speeds = lastOf(append(n.speeds, r), hnMostSpeeds)
	b, err := json.Marshal(n.speeds)
	if err == nil {
		if err = os.MkdirAll(n.dir, 0o700); err == nil {
			err = writeFileAtomic(filepath.Join(n.dir, "speeds.json"), b, 0o600)
		}
	}
	if err != nil {
		L.Errorf(homenetApp, "the measurement can't be saved: %v", err)
	}
	set := n.st.Settings
	if r.Err != "" || r.By != "" || set.PlanDown == 0 {
		return
	}
	if r.Down >= float64(set.PlanDown)/2 {
		n.speed.slow = 0
		return
	}
	if n.speed.slow++; n.speed.slow >= 3 && set.WatchSay && n.now().Sub(n.speed.said) > 24*time.Hour {
		n.speed.said = n.now()
		n.say("WARNING", "The internet is slower than what you pay for",
			fmt.Sprintf("%d measurements in a row found less than half of your %d Mbit/s; the last one %.0f Mbit/s.", n.speed.slow, set.PlanDown, r.Down))
	}
}

// measure downloads and uploads for a few seconds each, or until its share of `most` MB is used.
func (s *hnSpeeding) measure(ctx context.Context, most int, dial func(context.Context, string, string) (net.Conn, error), near string) (r hnSpeed, err error) {
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment, MaxIdleConnsPerHost: 8, MaxConnsPerHost: 8, TLSHandshakeTimeout: 10 * time.Second, DisableCompression: true, ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10}
	tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{} // several connections, not one: HTTP/1.1
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr}
	var used atomic.Int64
	defer func() { r.Used = int((used.Load() + 1<<19) >> 20) }()

	get := func(ctx context.Context, bytes int64) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.at+"/__down?bytes="+strconv.FormatInt(bytes, 10), nil)
		if err != nil {
			return nil, err
		}
		res, err := c.Do(req)
		if err != nil {
			return nil, fmt.Errorf("Cloudflare's speed test doesn't answer: %w", bare(err))
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			if res.StatusCode == http.StatusTooManyRequests {
				return nil, errors.New("Cloudflare's speed test asks to wait a while: it was used too often")
			}
			return nil, fmt.Errorf("Cloudflare's speed test answered %d", res.StatusCode)
		}
		return res, nil
	}

	// How long an answer takes: from the end of the question to the first letter back, on a connection that's open.
	s.tell("ping", 0)
	var pings []int
	for i := range 7 {
		var asked, first time.Time
		t := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			WroteRequest: func(httptrace.WroteRequestInfo) { asked = time.Now() }, GotFirstResponseByte: func() { first = time.Now() },
		})
		res, err := get(t, 0)
		if err != nil {
			return r, err
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if _, code, ok := strings.Cut(res.Header.Get("Cf-Ray"), "-"); ok && len(code) == 3 {
			r.From = code
		}
		if i > 0 { // the first one opened the connection
			took := first.Sub(asked)
			if _, d, ok := strings.Cut(res.Header.Get("Server-Timing"), "dur="); ok { // what Cloudflare itself needed
				d, _, _ = strings.Cut(d, ",")
				if f, err := strconv.ParseFloat(strings.TrimSpace(d), 64); err == nil {
					took -= time.Duration(f * float64(time.Millisecond))
				}
			}
			pings = append(pings, max(1, int(took.Milliseconds())))
		}
	}
	slices.Sort(pings)
	r.Ms = pings[len(pings)/2]

	// run lets several workers go at once and works out the speed from the bytes that went by.
	run := func(phase string, workers int, most int64, long time.Duration, work func(ctx context.Context, count func(int)) error) (float64, error) {
		ctx, stop := context.WithTimeout(ctx, long)
		defer stop()
		var all atomic.Int64
		var wg sync.WaitGroup
		var bad atomic.Value
		began := time.Now()
		for range workers {
			wg.Go(func() {
				for ctx.Err() == nil {
					err := work(ctx, func(k int) {
						used.Add(int64(k))
						if all.Add(int64(k)) >= most {
							stop()
						}
					})
					if err != nil && ctx.Err() == nil {
						bad.CompareAndSwap(nil, err)
						return
					}
				}
			})
		}
		type mark struct {
			at time.Duration
			n  int64
		}
		marks := []mark{{0, 0}}
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		for going := true; going; {
			select {
			case <-tick.C:
			case <-ctx.Done():
				going = false
			case <-done:
				going = false
			}
			m := mark{time.Since(began), all.Load()}
			if marks = append(marks, m); len(marks) > 12 {
				o := marks[len(marks)-11]
				s.tell(phase, float64(m.n-o.n)*8/1e6/(m.at-o.at).Seconds())
			}
		}
		stop()
		<-done
		last := marks[len(marks)-1]
		if last.n == 0 {
			if e, _ := bad.Load().(error); e != nil {
				return 0, e
			}
			return 0, errors.New("nothing came through")
		}
		warm := min(1500*time.Millisecond, last.at/3) // a connection speeds up at first
		i := slices.IndexFunc(marks, func(m mark) bool { return m.at >= warm })
		if last.at-marks[i].at < 100*time.Millisecond { // over before it began: all of it counts
			i = 0
		}
		return float64(last.n-marks[i].n) * 8 / 1e6 / max((last.at-marks[i].at).Seconds(), 0.001), nil
	}

	// While it's busy, how long does a small question to somebody else take?
	var loadMu sync.Mutex
	var loaded []int
	busy, quiet := context.WithCancel(ctx)
	defer quiet()
	go func() {
		for {
			select {
			case <-time.After(400 * time.Millisecond):
			case <-busy.Done():
				return
			}
			from := time.Now()
			if k, err := dial(busy, "tcp", near); err == nil {
				k.Close()
				loadMu.Lock()
				loaded = append(loaded, int(time.Since(from).Milliseconds()))
				loadMu.Unlock()
			}
		}
	}()

	total := int64(most) * 1e6
	buf := sync.Pool{New: func() any { b := make([]byte, 128<<10); return &b }}
	if r.Down, err = run("down", 6, total*7/10, 8*time.Second, func(ctx context.Context, count func(int)) error {
		res, err := get(ctx, min(25_000_000, total/8))
		if err != nil {
			return err
		}
		defer res.Body.Close()
		b := buf.Get().(*[]byte)
		defer buf.Put(b)
		for {
			k, err := res.Body.Read(*b)
			count(k)
			if err == io.EOF {
				return nil
			} else if err != nil {
				return err
			}
		}
	}); err != nil {
		return r, err
	}
	if r.Up, err = run("up", 4, total*3/10, 7*time.Second, func(ctx context.Context, count func(int)) error {
		size := min(10_000_000, total/12)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.at+"/__up", &hnZeros{left: size, count: count})
		if err != nil {
			return err
		}
		req.ContentLength = size
		req.Header.Set("Content-Type", "application/octet-stream")
		res, err := c.Do(req)
		if err != nil {
			return fmt.Errorf("Cloudflare's speed test took no upload: %w", bare(err))
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("Cloudflare's speed test answered %d to an upload", res.StatusCode)
		}
		return nil
	}); err != nil {
		return r, err
	}
	quiet()
	loadMu.Lock()
	defer loadMu.Unlock()
	if len(loaded) > 4 {
		slices.Sort(loaded)
		r.Loaded = max(r.Ms, loaded[len(loaded)/2])
	}
	return r, nil
}

// hnZeros is something to upload.
type hnZeros struct {
	left  int64
	count func(int)
}

func (z *hnZeros) Read(p []byte) (int, error) {
	if z.left == 0 {
		return 0, io.EOF
	}
	k := int(min(int64(len(p)), z.left))
	clear(p[:k])
	z.left -= int64(k)
	z.count(k)
	return k, nil
}

// bare takes the long address out of a network error.
func bare(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}
