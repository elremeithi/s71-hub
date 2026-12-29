package main

import (
	"context"
	"sync"
	"time"
)

// No HTTP event ingestion. Only typed signals from the owner's own services.
type criticalMonitor struct {
	mu             sync.Mutex
	failures       []time.Time
	lastSample     time.Time
	previousParity bool
}

var criticalKinds = map[string]string{
	"s61":     "Critical S61 system event",
	"drive":   "Drive failed or disabled",
	"parity":  "Parity degraded or invalid",
	"login":   "Repeated failed RaidPilot sign-ins",
	"rewrite": "Possible ransomware activity reported by the rewrite guard",
}

func (n *Notices) signal(kind string, severity int) {
	if n == nil || criticalKinds[kind] == "" || severity < 1 || severity > 2 {
		return
	}
	n.emit("ALERT", "home", criticalKinds[kind], "Check the dashboard. No action was taken by this alert.", false, kind, severity)(nil)
}
func (n *Notices) loginFailure() {
	if n == nil {
		return
	}
	m := &n.monitor
	m.mu.Lock()
	now := n.now()
	for len(m.failures) > 0 && now.Sub(m.failures[0]) >= 5*time.Minute {
		m.failures = m.failures[1:]
	}
	m.failures = append(m.failures, now)
	count := len(m.failures)
	if count > 20 {
		m.failures = m.failures[1:]
	}
	m.mu.Unlock()
	if count == 8 {
		n.signal("login", 1)
	}
	if count >= 20 {
		n.signal("login", 2)
	}
}
func (n *Notices) coverage() map[string]bool {
	m := &n.monitor
	m.mu.Lock()
	defer m.mu.Unlock()
	return map[string]bool{"s61": n.h.s61.online(), "array": !m.lastSample.IsZero() && n.now().Sub(m.lastSample) < 150*time.Second, "rewrite": n.h.guard != nil && n.h.guard.enabled, "login": true, "intrusion": false, "smart": false}
}
func (n *Notices) sample(ar uArray) {
	a := ar.Array
	drives, parity := 0, false
	valid := a.State == "STARTED" && a.Disks != nil && a.Parities != nil
	if valid {
		for _, d := range append(append([]uDisk{}, a.Disks...), a.Caches...) {
			switch d.Status {
			case "DISK_DSBL", "DISK_DSBL_NEW", "DISK_FAILED", "DISK_DISABLED":
				drives++
			}
		}
		for _, d := range a.Parities {
			switch d.Status {
			case "DISK_DSBL", "DISK_DSBL_NEW", "DISK_INVALID", "DISK_FAILED", "DISK_DISABLED", "DISK_DEGRADED":
				parity = true
			}
		}
	}
	m := &n.monitor
	m.mu.Lock()
	now := n.now()
	confirmed := parity && m.previousParity && now.Sub(m.lastSample) < 150*time.Second && now.Sub(m.lastSample) >= 30*time.Second
	m.previousParity = parity
	if valid {
		m.lastSample = now
	} else {
		m.lastSample = time.Time{}
	}
	m.mu.Unlock()
	if drives > 0 {
		n.signal("drive", min(drives, 2))
	}
	if confirmed {
		n.signal("parity", 1)
	}
}
func (n *Notices) watchHealth(ctx context.Context) {
	if n == nil || n.h.guard.url == "" || n.h.guard.key == "" {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		var ar uArray
		if n.h.status.gql(ctx, `query { array { state disks { status } parities { status } caches { status } } }`, &ar) != nil {
			ar = uArray{}
		}
		n.sample(ar)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
