package main

// What is on the home network, and waking a computer that sleeps.
//
// A container can't look around at home: Docker keeps it on a network of its own. Two things can, and
// each knows what the other doesn't. Pi-hole knows every device that asks it for names; the RaidPilot
// helper on Unraid writes down who the server itself has spoken to (`ip neigh`). It also sends the
// signal that wakes a computer, which has to reach everyone at home at once.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	hnDevicesEvery    = 2 * time.Minute
	hnHere            = 15 * time.Minute // heard from since: it's on
	wakeHelperVersion = 4                // the first helper that can wake something, and that writes neigh
	hnWakeWait        = 3 * time.Minute
)

// hnFound is one device as the network sees it now.
type hnFound struct {
	ip, host, maker string
	ips             []string
	first, seen     time.Time
	asked           int // how often it asked Pi-hole
}

type hnWaking struct {
	At   time.Time `json:"at"`
	Took int       `json:"took,omitempty"` // seconds until it answered
	Over bool      `json:"over,omitempty"` // it hasn't
}

type hnDevices struct {
	mu    sync.Mutex
	found map[string]*hnFound
	from  []string // who said so: pihole, helper
	err   string
	at    time.Time // when it looked last
	wakes map[string]*hnWaking
	send  func(ctx context.Context, mac net.HardwareAddr, ip string) // for tests
	pi    func(ctx context.Context) (map[string]*hnFound, error)
}

// piholeDevices asks Pi-hole for everything it has seen.
func (h *Hub) piholeDevices(ctx context.Context) (map[string]*hnFound, error) {
	var in struct {
		Devices []struct {
			HWAddr, Interface, MacVendor     string
			FirstSeen, LastQuery, NumQueries int64
			IPs                              []struct {
				IP, Name string
				LastSeen int64
			}
		}
	}
	if err := h.pihole.call(ctx, http.MethodGet, "/network/devices?max_devices=1000&max_addresses=20", nil, &in); err != nil {
		return nil, err
	}
	out := map[string]*hnFound{}
	for _, x := range in.Devices {
		id := hnKey(x.HWAddr)
		if id == "" || !hnHome(x.Interface) {
			continue
		}
		f := &hnFound{maker: plLine(x.MacVendor, 80), first: time.Unix(x.FirstSeen, 0), seen: time.Unix(x.LastQuery, 0), asked: int(x.NumQueries)}
		slices.SortStableFunc(x.IPs, func(a, b struct {
			IP, Name string
			LastSeen int64
		}) int {
			return cmp.Compare(b.LastSeen, a.LastSeen)
		})
		for _, a := range x.IPs {
			ip := net.ParseIP(a.IP)
			if ip == nil || ip.IsLoopback() {
				continue
			}
			if at := time.Unix(a.LastSeen, 0); at.After(f.seen) {
				f.seen = at
			}
			if f.ip == "" && ip.To4() != nil {
				f.ip = a.IP
			}
			f.ips = append(f.ips, a.IP)
			f.host = cmp.Or(f.host, plLine(a.Name, 80))
		}
		if len(f.ips) > 0 {
			f.ip = cmp.Or(f.ip, f.ips[0])
			out[id] = f
		}
	}
	return out, nil
}

// hnHome says that a network card's name isn't one of Docker's or a virtual machine's own.
func hnHome(dev string) bool {
	for _, p := range []string{"docker", "br-", "veth", "virbr", "vnet", "wg", "tun", "tailscale", "lo"} {
		if strings.HasPrefix(dev, p) {
			return false
		}
	}
	return true
}

// neighbours reads what the helper wrote down: lines such as
// 192.168.1.50 dev br0 lladdr 3c:ec:ef:12:34:56 REACHABLE
func neighbours(b []byte, now time.Time) map[string]*hnFound {
	out := map[string]*hnFound{}
	for sc := bufio.NewScanner(bytes.NewReader(b)); sc.Scan(); {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || net.ParseIP(f[0]) == nil {
			continue
		}
		dev, mac := "", ""
		for i := 1; i+1 < len(f); i++ {
			switch f[i] {
			case "dev":
				dev = f[i+1]
			case "lladdr":
				mac = hnKey(f[i+1])
			}
		}
		if mac == "" || !hnHome(dev) || f[len(f)-1] == "FAILED" {
			continue
		}
		x := out[mac]
		if x == nil {
			x = &hnFound{ip: f[0], first: now}
			out[mac] = x
		}
		x.ips = append(x.ips, f[0])
		if slices.Contains([]string{"REACHABLE", "DELAY", "PROBE", "PERMANENT"}, f[len(f)-1]) { // STALE: it was there once
			x.seen, x.ip = now, f[0]
		}
	}
	return out
}

// putTogether adds what the server knows to what Pi-hole knows. byIP is whose address was whose the last
// time: after a restart of Unraid it has to hear everyone again first.
func putTogether(pi, near map[string]*hnFound, byIP map[string]string) map[string]*hnFound {
	out := map[string]*hnFound{}
	for mac, f := range near {
		for _, ip := range f.ips {
			byIP[ip] = mac
		}
	}
	for id, f := range pi {
		if ip, ok := strings.CutPrefix(id, "ip-"); ok && byIP[ip] != "" { // Pi-hole in a container sees no hardware addresses
			id = byIP[ip]
		}
		if o := out[id]; o != nil {
			if o.seen.After(f.seen) {
				o, f = f, o
			}
			f.ips = append(f.ips, slices.DeleteFunc(slices.Clone(o.ips), func(ip string) bool { return slices.Contains(f.ips, ip) })...)
			f.host, f.maker, f.asked = cmp.Or(f.host, o.host), cmp.Or(f.maker, o.maker), f.asked+o.asked
		}
		out[id] = f
	}
	for mac, f := range near {
		o := out[mac]
		if o == nil {
			out[mac] = f
			continue
		}
		if f.seen.After(o.seen) {
			o.seen, o.ip = f.seen, f.ip
		}
	}
	return out
}

func (n *HomeNet) lookDevices(ctx context.Context) time.Duration {
	now, d := n.now(), &n.devs
	var from []string
	var pi map[string]*hnFound
	var err error
	if d.pi != nil {
		pi, err = d.pi(ctx)
	} else if n.h.pihole == nil || !n.h.pihole.Enabled() {
		err = errPiholeNotSet
	} else {
		pi, err = n.h.piholeDevices(ctx)
	}
	if err == nil {
		from = append(from, "pihole")
	}
	var near map[string]*hnFound
	file := filepath.Join(n.h.hostDir(), "neigh")
	if fi, e := os.Stat(file); e == nil && now.Sub(fi.ModTime()) < 5*time.Minute {
		if b, e := os.ReadFile(file); e == nil {
			near, from = neighbours(b, now), append(from, "helper")
		}
	}
	byIP := n.addresses()
	d.mu.Lock()
	d.err, d.from, d.at = "", from, now
	if err != nil {
		d.err = err.Error()
	}
	if len(from) > 0 {
		d.found = putTogether(pi, near, byIP)
	}
	found := d.found
	d.mu.Unlock()
	if len(from) > 0 {
		n.devicesStep(now, found)
	}
	return hnDevicesEvery
}

// addresses is which hardware address had which address when it was seen last.
func (n *HomeNet) addresses() map[string]string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := map[string]string{}
	for id, d := range n.st.Devices {
		if d.IP == "" || strings.HasPrefix(id, "ip-") {
			continue
		}
		if o := out[d.IP]; o == "" || d.Seen.After(n.st.Devices[o].Seen) {
			out[d.IP] = id
		}
	}
	return out
}

// devicesStep adds what is new to the list, and says so.
func (n *HomeNet) devicesStep(now time.Time, found map[string]*hnFound) {
	n.mu.Lock()
	defer n.mu.Unlock()
	since := now.Add(-24 * time.Hour)
	if !n.st.Began {
		since = now.AddDate(0, 0, -30)
	}
	for id, d := range n.st.Devices { // it was known by its address only, until now
		ip, ok := strings.CutPrefix(id, "ip-")
		if !ok || found[id] != nil {
			continue
		}
		for mac, f := range found {
			if f.ip != ip || strings.HasPrefix(mac, "ip-") {
				continue
			}
			if o := n.st.Devices[mac]; o == nil {
				n.st.Devices[mac] = d
			} else {
				o.Name, o.Known = cmp.Or(o.Name, d.Name), o.Known || d.Known
				if d.First.Before(o.First) {
					o.First = d.First
				}
			}
			delete(n.st.Devices, id)
			n.dirty = true
			break
		}
	}
	var fresh []string
	for id, f := range found {
		d := n.st.Devices[id]
		if d == nil {
			if f.seen.Before(since) {
				continue // long gone
			}
			docker := strings.HasPrefix(id, "02:42:")
			d = &hnDevice{First: now, Known: !n.st.Began || docker}
			if !n.st.Began && f.first.Year() > 2000 && f.first.Before(now) {
				d.First = f.first
			}
			if docker {
				d.Maker = "A container"
			}
			n.st.Devices[id] = d
			n.dirty = true
			if !d.Known {
				fresh = append(fresh, id)
			}
		}
		if f.seen.Sub(d.Seen) > time.Hour || f.ip != d.IP && !d.Own || f.host != "" && f.host != d.Host || f.maker != "" && f.maker != d.Maker {
			n.dirty = true
		}
		if f.seen.After(d.Seen) {
			d.Seen = f.seen
			d.IP = cmp.Or(f.ip, d.IP)
		}
		d.Host, d.Maker = cmp.Or(f.host, d.Host), cmp.Or(f.maker, d.Maker)
	}
	if !n.st.Began && len(found) > 0 {
		n.st.Began, n.dirty = true, true
		L.Infof(homenetApp, "%s on the network", plural(len(n.st.Devices), "device"))
	}
	for id, d := range n.st.Devices { // guests that never came back
		if !d.Own && !d.Wake && d.Name == "" && now.Sub(d.Seen) > 180*24*time.Hour {
			delete(n.st.Devices, id)
			n.dirty = true
		}
	}
	if len(fresh) == 0 {
		return
	}
	_ = n.save()
	slices.Sort(fresh)
	var say []string
	for _, id := range fresh {
		t := n.deviceName(id)
		if ip := n.st.Devices[id].IP; ip != "" && ip != t {
			t += " at " + ip
		}
		if same := n.sameName(id); same != "" && hnRandom(id) {
			t += ". It has the same name as one you know and uses a made-up address, so it may be the same one with a new address"
		}
		say = append(say, t)
	}
	L.Infof(homenetApp, "new on the network: %s", strings.Join(say, "; "))
	if !n.st.Settings.NewSay {
		return
	}
	title := "A new device is on your network"
	if len(say) > 1 {
		title = fmt.Sprintf("%d new devices are on your network", len(say))
	}
	n.say("INFO", title, strings.Join(say[:min(len(say), 8)], "; ")+". Open Home network in RaidPilot to give it a name. If you don't know it, change the password of your Wi-Fi.")
}

func (n *HomeNet) deviceName(id string) string {
	d := n.st.Devices[id]
	if d == nil {
		return id
	}
	t := cmp.Or(d.Name, strings.TrimSuffix(strings.TrimSuffix(d.Host, ".lan"), ".local"))
	if t == "" && d.Maker != "" {
		return "Something made by " + d.Maker
	}
	return cmp.Or(t, "A device without a name")
}

func (n *HomeNet) sameName(id string) string {
	host := n.st.Devices[id].Host
	if host == "" {
		return ""
	}
	for k, d := range n.st.Devices {
		if k != id && d.Known && strings.EqualFold(d.Host, host) {
			return k
		}
	}
	return ""
}

type hnShown struct {
	ID     string    `json:"id"`
	Name   string    `json:"name,omitempty"`
	Host   string    `json:"host,omitempty"`
	Maker  string    `json:"maker,omitempty"`
	IP     string    `json:"ip,omitempty"`
	IPs    []string  `json:"ips"`
	Random bool      `json:"random,omitempty"`
	Known  bool      `json:"known"`
	Wake   bool      `json:"wake,omitempty"`
	Own    bool      `json:"own,omitempty"`
	Here   bool      `json:"here,omitempty"`
	First  time.Time `json:"first"`
	Seen   time.Time `json:"seen"`
	Asked  int       `json:"asked,omitempty"`
	Waking *hnWaking `json:"waking,omitempty"`
}

// deviceList is what the page shows. With n.mu held.
func (n *HomeNet) deviceList() []hnShown {
	n.devs.mu.Lock()
	defer n.devs.mu.Unlock()
	now := n.now()
	out := make([]hnShown, 0, len(n.st.Devices))
	for id, d := range n.st.Devices {
		x := hnShown{IPs: []string{}, ID: id, Name: d.Name, Host: d.Host, Maker: d.Maker, IP: d.IP, Random: hnRandom(id) && !strings.HasPrefix(id, "02:42:"), Known: d.Known, Wake: d.Wake, Own: d.Own, First: d.First, Seen: d.Seen, Here: now.Sub(d.Seen) < hnHere}
		if f := n.devs.found[id]; f != nil {
			x.IPs, x.Asked = hnItems(f.ips), f.asked
		}
		if w := n.devs.wakes[id]; w != nil && now.Sub(w.At) < time.Hour {
			c := *w
			x.Waking = &c
			x.Here = x.Here || c.Took > 0
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b hnShown) int {
		return cmp.Or(cmp.Compare(strings.ToLower(cmp.Or(a.Name, a.Host, "~"+a.Maker)), strings.ToLower(cmp.Or(b.Name, b.Host, "~"+b.Maker))), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// ---------- waking ----------

// magic is the signal: six times ff, then the address of the network card sixteen times. The card listens
// for it while the computer sleeps, and even when it's off, as long as it gets power.
func magic(mac net.HardwareAddr) []byte {
	return append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat(mac, 16)...)
}

// sendMagic sends it from here. In a container of its own that rarely arrives; with the host's network it does.
func sendMagic(ctx context.Context, mac net.HardwareAddr, ip string) {
	for _, to := range []string{"255.255.255.255", ip} {
		if to == "" {
			continue
		}
		c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "udp4", net.JoinHostPort(to, "9"))
		if err != nil {
			continue
		}
		_, _ = c.Write(magic(mac))
		c.Close()
	}
}

func (n *HomeNet) wake(id, by string) (string, error) {
	n.mu.Lock()
	d := n.st.Devices[id]
	if d == nil {
		n.mu.Unlock()
		return "", errors.New("that device isn't in the list any more")
	}
	name, ip := n.deviceName(id), d.IP
	n.mu.Unlock()
	b, err := hex.DecodeString(strings.ReplaceAll(id, ":", ""))
	if err != nil || len(b) != 6 {
		return "", errors.New("RaidPilot doesn't know the hardware address of this device, so it can't wake it: add it by hand, with its MAC address")
	}
	send := n.devs.send
	if send == nil {
		send = sendMagic
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	send(ctx, b, ip)
	if hs, ok := n.h.helper(); !ok || hs.Version < wakeHelperVersion {
		if ok {
			return "", errors.New("the RaidPilot helper on Unraid is an older version that can't wake devices: paste its script again (Server page)")
		}
		return "", errors.New("the RaidPilot helper isn't running on Unraid, and only it can send the signal to everyone at home: set it up on the Server page")
	}
	if err := n.h.hostWake(id); err != nil {
		return "", err
	}
	L.Infof(homenetApp, "waking %s (%s), by %s", name, id, by)
	w := &hnWaking{At: n.now()}
	n.devs.mu.Lock()
	if n.devs.wakes == nil {
		n.devs.wakes = map[string]*hnWaking{}
	}
	n.devs.wakes[id] = w
	n.devs.mu.Unlock()
	go n.awake(w, id, ip)
	return "The signal is on its way to " + name + ".", nil
}

// awake looks whether the computer answers.
func (n *HomeNet) awake(w *hnWaking, id, ip string) {
	ctx, stop := context.WithTimeout(context.Background(), hnWakeWait)
	defer stop()
	end := func(took time.Duration) {
		n.devs.mu.Lock()
		if took > 0 {
			w.Took = max(1, int(took.Seconds()))
		} else {
			w.Over = true
		}
		n.devs.mu.Unlock()
	}
	from := time.Now()
	for ip != "" && ctx.Err() == nil {
		yes := make(chan bool, 6)
		ports := []string{"445", "135", "3389", "22", "80", "5000"}
		for _, p := range ports {
			go func() {
				c, stop := context.WithTimeout(ctx, 2500*time.Millisecond)
				defer stop()
				_, ok := n.line.reach(c, net.JoinHostPort(ip, p))
				yes <- ok
			}()
		}
		for range ports {
			if <-yes {
				end(time.Since(from))
				L.Infof(homenetApp, "%s is awake after %s", id, hnLong(time.Since(from)))
				return
			}
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
		}
	}
	end(0)
}

// hostWake asks the helper on Unraid to send the signal to everyone at home.
func (h *Hub) hostWake(mac string) error {
	if hnKey(mac) != mac || strings.HasPrefix(mac, "ip-") {
		return errors.New("that isn't a hardware address")
	}
	d := h.hostDir()
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(struct {
		Action string `json:"action"`
		At     int64  `json:"at"`
		MAC    string `json:"mac"`
	}{"wake", time.Now().Unix(), mac})
	return writeFileAtomic(filepath.Join(d, fmt.Sprintf("req-%d-%s.json", time.Now().UnixNano(), randHex(3))), append(b, '\n'), 0o644)
}
