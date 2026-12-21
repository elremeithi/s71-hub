package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"syncking/internal/relay"
)

const LANPort = 38384

func lanHash(fid string) string {
	h := sha256.Sum256([]byte("syncking/lan/" + fid))
	return hex.EncodeToString(h[:8])
}

func TrackerLookup(fid string) string {
	h := sha256.Sum256([]byte("syncking/tracker/" + fid))
	return hex.EncodeToString(h[:16])
}

func (n *Node) addCandidate(dev, addr, source string) {
	if dev == n.DeviceID || dev == "" || addr == "" {
		return
	}
	n.mu.Lock()
	m := n.cands[dev]
	if m == nil {
		m = map[string]candidate{}
		n.cands[dev] = m
	}
	c := m[addr]
	c.source, c.seen = source, time.Now()
	m[addr] = c
	n.mu.Unlock()
}

// ---------- dialing ----------

var dialing sync.Map

func (n *Node) dialLoop(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		n.dialOnce()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (n *Node) dialOnce() {
	if n.cfg.Suspended {
		return
	}
	type target struct{ dev, addr string }
	var targets []target
	n.mu.Lock()
	now := time.Now()
	for dev, addrs := range n.cands {
		// A relayed peer is still dialled directly so the link can be upgraded;
		// register() swaps the relay connection out once a direct one succeeds.
		relayed := false
		if c := n.conns[dev]; c != nil {
			if c.Via != "relay" {
				continue
			}
			relayed = true
		}
		list := make([]string, 0, len(addrs))
		for a, c := range addrs {
			if now.Sub(c.seen) > 2*time.Hour && c.source != "peer" {
				delete(addrs, a)
				continue
			}
			if relayed && strings.HasPrefix(a, "relay://") {
				continue
			}
			backoff := time.Duration(min(c.fails, 20)) * 30 * time.Second
			if c.fails > 0 && now.Sub(c.lastFail) < backoff {
				continue
			}
			list = append(list, a)
		}
		// direct addresses first, relays last
		sort.Slice(list, func(i, j int) bool {
			return !strings.HasPrefix(list[i], "relay://") && strings.HasPrefix(list[j], "relay://")
		})
		for _, a := range list {
			targets = append(targets, target{dev, a})
		}
	}
	n.mu.Unlock()

	// predefined hosts (device unknown until connected)
	n.cfg.Lock()
	for _, fc := range n.cfg.Folders {
		if fc.Paused {
			continue
		}
		hosts := fc.Hosts
		if fc.Pending != nil {
			hosts = append(hosts, fc.Pending.Hosts...)
		}
		for _, h := range hosts {
			targets = append(targets, target{"", h})
		}
	}
	n.cfg.Unlock()

	byDev := map[string][]string{}
	for _, t := range targets {
		if t.dev == "" {
			n.mu.Lock()
			d := n.hostDev[t.addr]
			connected := d != "" && n.conns[d] != nil
			n.mu.Unlock()
			if !connected {
				go n.dialAddr("", t.addr)
			}
			continue
		}
		byDev[t.dev] = append(byDev[t.dev], t.addr)
	}
	for dev, addrs := range byDev {
		if _, busy := dialing.LoadOrStore(dev, true); busy {
			continue
		}
		go func(dev string, addrs []string) {
			defer dialing.Delete(dev)
			for _, a := range addrs {
				if n.dialAddr(dev, a) == nil {
					return
				}
			}
		}(dev, addrs)
	}
}

func (n *Node) dialAddr(dev, addr string) error {
	key := "addr:" + addr
	if _, busy := dialing.LoadOrStore(key, true); busy {
		return errors.New("busy")
	}
	defer dialing.Delete(key)
	var c *Conn
	var err error
	if strings.HasPrefix(addr, "relay://") {
		if dev == "" {
			return errors.New("relay needs device id")
		}
		c, err = n.relays.dial(strings.TrimPrefix(addr, "relay://"), dev)
	} else {
		var raw net.Conn
		raw, err = net.DialTimeout("tcp", addr, 10*time.Second)
		if err == nil {
			c, err = n.handshake(raw, true, "direct", dev)
			if err != nil {
				raw.Close()
			}
		}
	}
	n.mu.Lock()
	if dev != "" {
		if m := n.cands[dev]; m != nil {
			cd := m[addr]
			if err != nil {
				cd.fails++
				cd.lastFail = time.Now()
			} else {
				cd.fails = 0
			}
			if cd.source != "" {
				m[addr] = cd
			}
		}
	}
	if err == nil && c != nil {
		n.hostDev[addr] = c.Dev
	}
	n.mu.Unlock()
	return err
}

// ---------- LAN discovery ----------

type lanPacket struct {
	Magic   string   `json:"m"`
	Device  string   `json:"d"`
	Port    int      `json:"p"`
	Folders []string `json:"f"`
}

func (n *Node) lanFolders() []string {
	n.cfg.Lock()
	defer n.cfg.Unlock()
	if !n.cfg.LAN {
		return nil
	}
	var out []string
	for _, fc := range n.cfg.Folders {
		if fc.UseLAN && !fc.Paused {
			out = append(out, lanHash(fc.ID))
		}
	}
	return out
}

func (n *Node) lanLoop(ctx context.Context) {
	pc, err := listenUDPReuse(LANPort)
	if err == nil {
		go func() {
			<-ctx.Done()
			pc.Close()
		}()
		go n.lanRecv(pc)
	}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		n.lanSend()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (n *Node) lanSend() {
	fs := n.lanFolders()
	if len(fs) == 0 {
		return
	}
	pkt, _ := json.Marshal(lanPacket{Magic: "syncking-lan-1", Device: n.DeviceID, Port: n.ListenPort(), Folders: fs})
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return
	}
	defer conn.Close()
	dests := map[string]bool{"255.255.255.255": true, "127.0.0.1": true}
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			ip := ipn.IP.To4()
			bc := make(net.IP, 4)
			for i := range ip {
				bc[i] = ip[i] | ^ipn.Mask[len(ipn.Mask)-4+i]
			}
			dests[bc.String()] = true
		}
	}
	for d := range dests {
		_, _ = conn.WriteToUDP(pkt, &net.UDPAddr{IP: net.ParseIP(d), Port: LANPort})
	}
}

func (n *Node) lanRecv(pc net.PacketConn) {
	buf := make([]byte, 64<<10)
	for {
		nb, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		var p lanPacket
		if json.Unmarshal(buf[:nb], &p) != nil || p.Magic != "syncking-lan-1" || p.Device == n.DeviceID {
			continue
		}
		mine := map[string]bool{}
		for _, h := range n.lanFolders() {
			mine[h] = true
		}
		for _, h := range p.Folders {
			if mine[h] {
				ua, _ := from.(*net.UDPAddr)
				if ua != nil {
					n.addCandidate(p.Device, net.JoinHostPort(ua.IP.String(), strconv.Itoa(p.Port)), "lan")
				}
				break
			}
		}
	}
}

// announceFolder triggers immediate discovery for a newly added folder.
func (n *Node) announceFolder(fid string) {
	n.lanSend()
	n.trackerAnnounce()
	time.Sleep(500 * time.Millisecond)
	n.dialOnce()
}

// ---------- tracker ----------

type TrackerAnnounce struct {
	Lookup string   `json:"lookup"`
	Device string   `json:"device"`
	Port   int      `json:"port"`
	Addrs  []string `json:"addrs,omitempty"`
}

type TrackerPeer struct {
	Device string   `json:"device"`
	Addrs  []string `json:"addrs"`
}

type TrackerResponse struct {
	Peers    []TrackerPeer `json:"peers"`
	Interval int           `json:"interval"`
}

var httpClient = &http.Client{Timeout: 15 * time.Second}

// trackerLoop announces every 4 minutes, or every 30 seconds while some
// folder (including a pending join) has no connected peer, so new devices
// find each other quickly.
func (n *Node) trackerLoop(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	time.Sleep(2 * time.Second)
	var last time.Time
	for {
		if time.Since(last) >= 4*time.Minute || n.anyFolderAlone() {
			n.trackerAnnounce()
			last = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (n *Node) anyFolderAlone() bool {
	n.cfg.Lock()
	var fids []string
	for _, fc := range n.cfg.Folders {
		if !fc.Paused {
			fids = append(fids, fc.ID)
		}
	}
	n.cfg.Unlock()
	for _, fid := range fids {
		if n.getFolder(fid) == nil || len(n.connsFor(fid)) == 0 {
			return true
		}
	}
	return false
}

func (n *Node) trackerAnnounce() {
	n.cfg.Lock()
	if !n.cfg.UseTracker || n.cfg.Suspended {
		n.cfg.Unlock()
		return
	}
	trackers := append([]string(nil), n.cfg.Trackers...)
	var fids []string
	for _, fc := range n.cfg.Folders {
		if fc.UseTracker && !fc.Paused {
			fids = append(fids, fc.ID)
		}
	}
	n.cfg.Unlock()
	var extra []string
	if n.relays != nil {
		for _, r := range n.relays.registered() {
			extra = append(extra, "relay://"+r)
		}
	}
	extra = append(extra, n.localAddrs()...)
	found := false
	for _, tr := range trackers {
		tr = strings.TrimRight(tr, "/")
		if !strings.HasPrefix(tr, "http") {
			tr = "https://" + tr
		}
		for _, fid := range fids {
			body, _ := json.Marshal(TrackerAnnounce{Lookup: TrackerLookup(fid), Device: n.DeviceID, Port: n.ListenPort(), Addrs: extra})
			resp, err := httpClient.Post(tr+"/announce", "application/json", bytes.NewReader(body))
			if err != nil {
				continue
			}
			var tr TrackerResponse
			_ = json.NewDecoder(resp.Body).Decode(&tr)
			resp.Body.Close()
			for _, p := range tr.Peers {
				for _, a := range p.Addrs {
					n.addCandidate(p.Device, a, "tracker")
				}
				found = true
			}
		}
	}
	if found {
		go n.dialOnce()
	}
}

// ---------- relay client ----------

type relayClient struct {
	n    *Node
	mu   sync.Mutex
	reg  map[string]bool
	kick chan struct{}
}

func newRelayClient(n *Node) *relayClient {
	return &relayClient{n: n, reg: map[string]bool{}, kick: make(chan struct{}, 1)}
}

// reconfigure applies relay settings changes immediately.
func (r *relayClient) reconfigure() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

func (r *relayClient) registered() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for a, ok := range r.reg {
		if ok {
			out = append(out, a)
		}
	}
	return out
}

func (r *relayClient) run(ctx context.Context) {
	running := map[string]context.CancelFunc{}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		r.n.cfg.Lock()
		want := map[string]bool{}
		if r.n.cfg.UseRelay {
			for _, a := range r.n.cfg.Relays {
				want[a] = true
			}
		}
		r.n.cfg.Unlock()
		for a, cancel := range running {
			if !want[a] {
				cancel()
				delete(running, a)
			}
		}
		for a := range want {
			if running[a] == nil {
				c, cancel := context.WithCancel(ctx)
				running[a] = cancel
				go r.keep(c, a)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-r.kick:
		}
	}
}

func (r *relayClient) keep(ctx context.Context, addr string) {
	for ctx.Err() == nil {
		r.session(ctx, addr)
		r.mu.Lock()
		r.reg[addr] = false
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

func (r *relayClient) session(ctx context.Context, addr string) {
	c, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return
	}
	defer c.Close()
	go func() {
		<-ctx.Done()
		c.Close()
	}()
	if _, err := c.Write([]byte("REGISTER " + r.n.DeviceID + "\n")); err != nil {
		return
	}
	if l, err := relay.ReadLine(c, 64); err != nil || l != "OK" {
		return
	}
	r.mu.Lock()
	r.reg[addr] = true
	r.mu.Unlock()
	// Peers can now reach us through this relay: tell the trackers right away.
	go r.n.trackerAnnounce()
	go func() {
		t := time.NewTicker(60 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if _, err := c.Write([]byte("PING\n")); err != nil {
					return
				}
			}
		}
	}()
	for {
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Minute))
		line, err := relay.ReadLine(c, 256)
		if err != nil {
			return
		}
		f := strings.Fields(line)
		if len(f) == 3 && f[0] == "INCOMING" {
			go r.accept(addr, f[1])
		}
	}
}

func (r *relayClient) accept(addr, token string) {
	c, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return
	}
	if _, err := c.Write([]byte("ACCEPT " + token + "\n")); err != nil {
		c.Close()
		return
	}
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	if l, err := relay.ReadLine(c, 64); err != nil || l != "OK" {
		c.Close()
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	if _, err := r.n.handshake(c, false, "relay", ""); err != nil {
		c.Close()
	}
}

func (r *relayClient) dial(addr, dev string) (*Conn, error) {
	c, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if _, err := c.Write([]byte("CONNECT " + dev + " " + r.n.DeviceID + "\n")); err != nil {
		c.Close()
		return nil, err
	}
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	l, err := relay.ReadLine(c, 64)
	if err != nil || l != "OK" {
		c.Close()
		if err == nil {
			err = errors.New("relay: " + l)
		}
		return nil, err
	}
	_ = c.SetReadDeadline(time.Time{})
	conn, err := r.n.handshake(c, true, "relay", dev)
	if err != nil {
		c.Close()
	}
	return conn, err
}
