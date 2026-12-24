package node

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"syncking/internal/relay"
)

const testServerKey = "abcdefghijklmnopqrstuvwxyz234567"

func startPrivate(t *testing.T) (*relay.Private, string) {
	t.Helper()
	p, err := relay.NewPrivate(relay.PrivateOptions{Key: testServerKey, Version: Version})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go p.Serve(ln)
	return p, ln.Addr().String()
}

func TestNormalizeServers(t *testing.T) {
	p := "http://sync.example.com:38401/key-" + testServerKey
	tr, rl := NormalizeServers([]string{"http://127.0.0.1:9", p}, []string{"r.example.com:38390"})
	if !slices.Equal(tr, []string{"http://127.0.0.1:9", p}) || !slices.Equal(rl, []string{"r.example.com:38390", "sync.example.com:38401"}) {
		t.Errorf("got %v %v", tr, rl)
	}
	tr, rl = NormalizeServers(nil, []string{p}) // pasted in the wrong field
	if !slices.Equal(tr, []string{p}) || !slices.Equal(rl, []string{"sync.example.com:38401"}) {
		t.Errorf("got %v %v", tr, rl)
	}
}

// The hub starts its Syncking with its server's address. A device linked with its QR code gets
// the server too, and the two find each other through it.
func TestHubServer(t *testing.T) {
	p, at := startPrivate(t)
	pub := "http://127.0.0.3:9/key-" + testServerKey // nothing there, as a public address may not work from the hub
	os.Setenv("SYNCKING_SERVER", pub)
	os.Setenv("SYNCKING_SERVER_LOCAL", at)
	defer os.Unsetenv("SYNCKING_SERVER")
	defer os.Unsetenv("SYNCKING_SERVER_LOCAL")
	home := t.TempDir()
	start := func() *Node {
		n, err := Open(home)
		if err != nil {
			t.Fatal(err)
		}
		n.cfg.LAN, n.cfg.ListenPort = false, 0
		if err := n.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		return n
	}
	hub := start()
	os.Unsetenv("SYNCKING_SERVER") // the phone below isn't started by the hub
	if !slices.Equal(hub.cfg.Trackers, []string{pub}) || !slices.Equal(hub.cfg.Relays, []string{"127.0.0.3:9"}) {
		t.Fatalf("servers: %v %v", hub.cfg.Trackers, hub.cfg.Relays)
	}
	waitFor(t, "the hub's Syncking on its server", 10*time.Second, func() bool {
		st := p.Status()
		return len(st.Devices) == 1 && st.Devices[0].Device == hub.DeviceID && st.Devices[0].Online && !st.Devices[0].Old
	})
	if c, err := hub.CheckServer(pub); err != nil || !c.TrackerOK || !c.RelayOK {
		t.Fatalf("check: %+v %v", c, err)
	}
	if c, _ := hub.CheckServer(strings.Replace(pub, "key-a", "key-b", 1)); c.TrackerOK || c.RelayOK || c.RelayError != relay.ErrKey.Error() {
		t.Fatalf("check with a wrong key: %+v", c)
	}

	// Only links for the user's own devices carry the server.
	dir := filepath.Join(t.TempDir(), "Photos")
	os.MkdirAll(dir, 0o755)
	fid := mustAdd(t, hub, AddOptions{Path: dir})
	inv, _ := hub.CreateLink(fid, LinkOptions{Level: "ro"})
	if strings.Contains(inv.Link, testServerKey) {
		t.Fatal("a link for others has the server's key")
	}
	inv, _ = hub.CreateLink(fid, LinkOptions{Level: "ro", Server: true})
	if l, _ := ParseLink(inv.Link); len(l.Servers) != 1 {
		t.Fatalf("link: %+v", l)
	}
	if err := hub.CreateIdentity("Me"); err != nil {
		t.Fatal(err)
	}
	inv, err := hub.LinkDeviceLink()
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := ParseLink(inv.Link); len(l.Servers) != 1 || l.Servers[0] != pub {
		t.Fatalf("link: %+v", l)
	}
	// The phone reaches the server at another name. The link's own addresses for the hub are
	// left out, so only the server can bring them together.
	i, j := strings.Index(inv.Link, "&h="), strings.Index(inv.Link, "&i=")
	link := inv.Link[:i] + inv.Link[j:]
	link = strings.Replace(link, "127.0.0.3%3A9", strings.Replace(at, ":", "%3A", 1), 1)
	phone := newTestNode(t, "Phone")
	if err := phone.JoinIdentity(link); err != nil {
		t.Fatal(err)
	}
	if !phone.cfg.UseTracker || !phone.cfg.UseRelay || !slices.Equal(phone.cfg.Relays, []string{at}) {
		t.Fatalf("phone's servers: %v %v", phone.cfg.Trackers, phone.cfg.Relays)
	}
	waitFor(t, "the phone's request through the server", 60*time.Second, func() bool { return len(hub.Approvals()) == 1 })
	_ = hub.Decide(hub.Approvals()[0].ID, true)
	waitFor(t, "linked, with the hub's address from the identity", 60*time.Second, func() bool {
		phone.syncIdentity()
		phone.cfg.Lock()
		defer phone.cfg.Unlock()
		return slices.Contains(phone.cfg.Trackers, pub)
	})

	// Another device's list doesn't take the hub's own server away from it.
	phone.cfg.Lock()
	phone.cfg.Trackers, phone.cfg.Relays = []string{"http://" + at + "/key-" + testServerKey, "http://127.0.0.1:9"}, []string{at}
	phone.cfg.Unlock()
	phone.ShareNetwork()
	waitFor(t, "the hub takes the phone's list", 60*time.Second, func() bool {
		hub.syncIdentity()
		hub.cfg.Lock()
		defer hub.cfg.Unlock()
		return slices.Contains(hub.cfg.Trackers, "http://127.0.0.1:9") && slices.Contains(hub.cfg.Trackers, pub)
	})
	hub.Stop()

	// A new key replaces the old address; the server switched off takes it away.
	pub2 := strings.Replace(pub, "key-abc", "key-xyz", 1)
	os.Setenv("SYNCKING_SERVER", pub2)
	hub = start()
	if slices.Contains(hub.cfg.Trackers, pub) || hub.cfg.Trackers[0] != pub2 {
		t.Fatalf("after a new key: %v", hub.cfg.Trackers)
	}
	hub.Stop()
	os.Unsetenv("SYNCKING_SERVER")
	hub = start()
	defer hub.Stop()
	if slices.Contains(hub.cfg.Trackers, pub2) || slices.Contains(hub.cfg.Relays, "127.0.0.3:9") || !slices.Contains(hub.cfg.Trackers, "http://127.0.0.1:9") {
		t.Fatalf("after switching off: %v %v", hub.cfg.Trackers, hub.cfg.Relays)
	}
}
