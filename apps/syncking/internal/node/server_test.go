package node

import (
	"slices"
	"testing"
	"time"
)

func TestServerHost(t *testing.T) {
	for in, want := range map[string]string{
		"sync.example.com":                "sync.example.com",
		" http://sync.example.com:38380/": "sync.example.com",
		"203.0.113.5:38390":               "203.0.113.5",
		"[2001:db8::1]:38380":             "2001:db8::1",
		"https://sync.example.com/x":      "sync.example.com",
	} {
		if got, err := ServerHost(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "  ", "a b", "user@host"} {
		if _, err := ServerHost(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	tr, rl := ServerEndpoints("2001:db8::1")
	if tr != "http://[2001:db8::1]:38380" || rl != "[2001:db8::1]:38390" {
		t.Errorf("endpoints: %s %s", tr, rl)
	}
}

// Setting the server on one device reaches the linked devices.
func TestServersSharedWithLinkedDevices(t *testing.T) {
	a := newTestNode(t, "A")
	b := newTestNode(t, "B")
	linkedPair(t, a, b)
	a.cfg.Lock()
	a.cfg.Trackers, a.cfg.Relays = []string{"http://sync.example.com:38380"}, []string{"sync.example.com:38390"}
	a.cfg.Unlock()
	a.ShareNetwork()
	waitFor(t, "B uses A's servers", 30*time.Second, func() bool {
		b.syncIdentity()
		b.cfg.Lock()
		defer b.cfg.Unlock()
		return slices.Equal(b.cfg.Relays, []string{"sync.example.com:38390"}) && b.cfg.UseRelay && b.cfg.UseTracker
	})
	// A later change on B goes back to A.
	b.cfg.Lock()
	b.cfg.Relays = []string{"other.example.com:38390"}
	b.cfg.Unlock()
	b.ShareNetwork()
	waitFor(t, "A uses B's change", 30*time.Second, func() bool {
		a.syncIdentity()
		a.cfg.Lock()
		defer a.cfg.Unlock()
		return slices.Equal(a.cfg.Relays, []string{"other.example.com:38390"})
	})
}
