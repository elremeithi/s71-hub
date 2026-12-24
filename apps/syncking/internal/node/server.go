package node

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"syncking/internal/relay"
)

// Default ports of syncking-server.
const (
	ServerTrackerPort = 38380
	ServerRelayPort   = 38390
)

// ServerHost normalizes what a user types for their Syncking server
// ("example.com", "http://example.com:38380/", "1.2.3.4") to a bare host.
func ServerHost(s string) (string, error) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	s = strings.TrimRight(strings.SplitN(s, "/", 2)[0], ".")
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.Trim(s, "[]")
	if s == "" || strings.ContainsAny(s, " \t@?#") {
		return "", errors.New("enter the server's address, for example sync.example.com or 203.0.113.5")
	}
	return s, nil
}

// ServerEndpoints are the tracker URL and relay address of a syncking-server.
func ServerEndpoints(host string) (tracker, relay string) {
	hp := func(p int) string { return net.JoinHostPort(host, fmt.Sprint(p)) }
	return "http://" + hp(ServerTrackerPort), hp(ServerRelayPort)
}

type ServerCheck struct {
	Host          string `json:"host"`
	Tracker       string `json:"tracker"`
	Relay         string `json:"relay"`
	TrackerOK     bool   `json:"trackerOk"`
	RelayOK       bool   `json:"relayOk"`
	TrackerError  string `json:"trackerError,omitempty"`
	RelayError    string `json:"relayError,omitempty"`
	ServerVersion string `json:"serverVersion,omitempty"`
}

// CheckServer tests, from this device, that both parts of a syncking-server
// answer: the tracker's status page and the relay's line protocol.
func (n *Node) CheckServer(input string) (*ServerCheck, error) {
	if a, ok := relay.ParseAddress(input); ok {
		return n.checkPrivate(a), nil
	}
	host, err := ServerHost(input)
	if err != nil {
		return nil, err
	}
	tr, rl := ServerEndpoints(host)
	res := &ServerCheck{Host: host, Tracker: tr, Relay: rl}

	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		c := &http.Client{Timeout: 8 * time.Second, Transport: httpClient.Transport}
		resp, err := c.Get(tr + "/")
		if err != nil {
			res.TrackerError = friendlyNetErr(err)
			return
		}
		defer resp.Body.Close()
		var st struct{ Service, Version string }
		if json.NewDecoder(resp.Body).Decode(&st) != nil || st.Service != "syncking-server" {
			res.TrackerError = "something answered, but it isn't a Syncking server"
			return
		}
		res.TrackerOK, res.ServerVersion = true, st.Version
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		c, err := net.DialTimeout("tcp", rl, 8*time.Second)
		if err != nil {
			res.RelayError = friendlyNetErr(err)
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(8 * time.Second))
		// Ask for a device that can't exist: a Syncking relay says it isn't registered.
		_, _ = c.Write([]byte("CONNECT syncking-check-" + n.DeviceID[:8] + " " + n.DeviceID + "\n"))
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "ERR ") {
			res.RelayError = "something answered, but it isn't a Syncking relay"
			return
		}
		res.RelayOK = true
	}()
	<-done
	<-done
	return res, nil
}

// checkPrivate tests a private server: that it takes the key, and that both parts answer.
func (n *Node) checkPrivate(a relay.Address) *ServerCheck {
	res := &ServerCheck{Host: a.Host, Tracker: a.String(), Relay: a.Host}
	func() {
		resp, err := n.trackerClient(a.String()).Get(a.String() + "/")
		if err != nil {
			res.TrackerError = friendlyNetErr(err)
			return
		}
		defer resp.Body.Close()
		var st struct{ Service, Version string }
		if json.NewDecoder(resp.Body).Decode(&st) != nil || st.Service != "syncking-server" {
			res.TrackerError = "something answered, but it isn't a Syncking server"
			return
		}
		res.TrackerOK, res.ServerVersion = true, st.Version
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := a.Dial(ctx, n.cert, n.dialServer)
	if err != nil {
		res.RelayError = friendlyNetErr(err)
		return res
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(8 * time.Second))
	_, _ = c.Write([]byte("CONNECT syncking-check-" + n.DeviceID[:8] + " " + n.DeviceID + "\n"))
	line, err := relay.ReadLine(c, 64)
	if err != nil || !strings.HasPrefix(line, "ERR not-registered") {
		res.RelayError = "it didn't answer as a Syncking relay"
		return res
	}
	res.RelayOK = true
	return res
}

func friendlyNetErr(err error) string {
	s := err.Error()
	switch {
	case errors.Is(err, relay.ErrKey):
		return relay.ErrKey.Error()
	case strings.Contains(s, "tls: "), errors.Is(err, io.EOF), strings.Contains(s, "reset by peer"):
		return "something answered, but not a private Syncking server (check the port)"
	case strings.Contains(s, "no such host"):
		return "address not found (check the spelling and DNS)"
	case strings.Contains(s, "refused"):
		return "connection refused (is the server running and the port forwarded?)"
	case strings.Contains(s, "timeout"), strings.Contains(s, "deadline"):
		return "no answer (check port forwarding and firewall)"
	}
	return s
}

// ---------- sharing the servers with linked devices ----------

type networkShare struct {
	Trackers []string `json:"trackers"`
	Relays   []string `json:"relays"`
	By       string   `json:"by"`
	Time     int64    `json:"time"`
}

// ShareNetwork publishes this device's tracker and relay servers to the
// identity, so linked devices use the same ones (the latest change wins).
func (n *Node) ShareNetwork() {
	_, path, pending := n.identityFolder()
	if path == "" || pending {
		return
	}
	n.cfg.Lock()
	ns := networkShare{Trackers: slices.Clone(n.cfg.Trackers), Relays: slices.Clone(n.cfg.Relays),
		By: n.DeviceID, Time: time.Now().UnixNano()}
	n.cfg.NetworkTime = ns.Time
	n.cfg.Unlock()
	_ = n.cfg.Save()
	writeIfChanged(filepath.Join(path, "network.json"), ns)
	if f := n.getFolder(n.identityFid()); f != nil {
		f.RequestScan()
	}
}

// adoptNetwork takes the servers another linked device shared, or shares
// this device's own if nobody has yet. Called from syncIdentity.
func (n *Node) adoptNetwork(path string) {
	var ns networkShare
	b, err := os.ReadFile(filepath.Join(path, "network.json"))
	if err != nil || json.Unmarshal(b, &ns) != nil {
		n.cfg.Lock()
		have := len(n.cfg.Trackers)+len(n.cfg.Relays) > 0 && n.cfg.NetworkTime != fromLink
		n.cfg.Unlock()
		if have {
			n.ShareNetwork()
		}
		return
	}
	n.cfg.Lock()
	if ns.By == n.DeviceID || ns.Time <= n.cfg.NetworkTime {
		n.cfg.Unlock()
		return
	}
	n.cfg.Trackers, n.cfg.Relays = withHubServers(cleanServers(ns.Trackers), cleanServers(ns.Relays), nil, n.cfg.HubServers)
	n.cfg.NetworkTime = ns.Time
	if len(n.cfg.Trackers) > 0 {
		n.cfg.UseTracker = true
	}
	if len(n.cfg.Relays) > 0 {
		n.cfg.UseRelay = true
	}
	n.cfg.Unlock()
	_ = n.cfg.Save()
	n.Event("servers-updated", "", "", ns.By, "lookup and relay servers updated from your devices")
	go n.Reconfigured()
}

func cleanServers(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && len(s) < 256 && !strings.ContainsAny(s, " \t\n") {
			out = append(out, s)
		}
		if len(out) == 8 {
			break
		}
	}
	return out
}
