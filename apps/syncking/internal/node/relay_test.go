package node

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"syncking/internal/relay"
)

func TestRelayConnect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rs := relay.NewServer()
	go rs.Serve(ln)
	defer ln.Close()

	mk := func(name string) *Node {
		home := t.TempDir()
		n, _ := Open(home)
		n.cfg.DeviceName = name
		n.cfg.LAN, n.cfg.UseTracker, n.cfg.UseRelay = false, false, true
		n.cfg.Relays = []string{ln.Addr().String()}
		n.cfg.ListenPort = 0
		if err := n.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(n.Stop)
		return n
	}
	a, b := mk("A"), mk("B")
	waitFor(t, "B registered at relay", 10*time.Second, func() bool { return len(b.relays.registered()) == 1 })

	pa := filepath.Join(t.TempDir(), "a")
	os.MkdirAll(pa, 0o755)
	os.WriteFile(filepath.Join(pa, "r.txt"), []byte("via relay"), 0o644)
	fid, _ := a.AddFolder(AddOptions{Path: pa})
	fv, _ := a.Folder(fid)
	pb := filepath.Join(t.TempDir(), "b")
	b.AddFolder(AddOptions{Path: pb, Key: fv.Keys["rw"]})
	// A only knows B through the relay
	a.addCandidate(b.DeviceID, "relay://"+ln.Addr().String(), "tracker")
	a.dialOnce()
	waitFor(t, "synced over relay", 20*time.Second, fileIs(filepath.Join(pb, "r.txt"), "via relay"))
	if p := a.Peers(); len(p) != 1 || p[0].Via != "relay" {
		t.Fatalf("expected relay peer, got %+v", p)
	}
}
