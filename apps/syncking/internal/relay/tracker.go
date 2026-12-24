package relay

import (
	"errors"
	"slices"
	"sync"
	"time"
)

// Announce is what a device tells a tracker: "I have this folder, reach me here". Lookup is the
// folder's blinded ID, so the tracker never learns which folder it is.
type Announce struct {
	Lookup string   `json:"lookup"`
	Device string   `json:"device"`
	Port   int      `json:"port"`
	Addrs  []string `json:"addrs,omitempty"`
}

type AnnouncePeer struct {
	Device string   `json:"device"`
	Addrs  []string `json:"addrs"`
}

type AnnounceResponse struct {
	Peers    []AnnouncePeer `json:"peers"`
	Interval int            `json:"interval"`
}

const (
	announceTTL  = 15 * time.Minute
	maxPerFolder = 200 // devices a private server keeps for one folder
)

type trackerEntry struct {
	addrs   []string
	port    int  // the device's sync port
	local   bool // it runs on the tracker's own machine
	proven  bool // it proved its device ID with its certificate
	expires time.Time
}

// Tracker remembers for a quarter of an hour which devices asked about a folder, and tells each
// about the others.
type Tracker struct {
	mu        sync.Mutex
	swarms    map[string]map[string]*trackerEntry // lookup -> device -> entry
	announces int64
	max       int // lookups kept, 0 = no limit
}

func NewTracker() *Tracker { return &Tracker{swarms: map[string]map[string]*trackerEntry{}} }

// Valid says whether an announcement is one a Syncking device could have sent.
func (a *Announce) Valid() bool { return len(a.Lookup) == 32 && a.Device != "" && len(a.Device) <= 64 }

// Announce records a device under a folder and answers with the others there. addrs are the
// addresses seen for it, before the ones it gives itself.
func (t *Tracker) Announce(a Announce, addrs []string) AnnounceResponse {
	e := &trackerEntry{addrs: append(slices.Clone(addrs), a.Addrs[:min(len(a.Addrs), 16)]...), port: a.Port}
	r, _ := t.announce(a, e, nil)
	return r
}

var errTrackerFull = errors.New("too many folders")

// announce is Announce with the entry made by the caller. see, if set, may change the addresses
// of another device for the one asking.
func (t *Tracker) announce(a Announce, e *trackerEntry, see func(dev string, e *trackerEntry) []string) (AnnounceResponse, error) {
	now := time.Now()
	e.expires = now.Add(announceTTL)
	resp := AnnounceResponse{Interval: 240, Peers: []AnnouncePeer{}}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.announces++
	sw := t.swarms[a.Lookup]
	if sw == nil {
		if t.max > 0 && len(t.swarms) >= t.max {
			return resp, errTrackerFull
		}
		sw = map[string]*trackerEntry{}
		t.swarms[a.Lookup] = sw
	}
	if t.max > 0 && sw[a.Device] == nil && len(sw) >= maxPerFolder {
		return resp, errTrackerFull
	}
	if old := sw[a.Device]; old == nil || !old.proven || e.proven || now.After(old.expires) {
		sw[a.Device] = e
	}
	for dev, x := range sw {
		if dev == a.Device || now.After(x.expires) {
			continue
		}
		addrs := x.addrs
		if see != nil {
			addrs = see(dev, x)
		}
		resp.Peers = append(resp.Peers, AnnouncePeer{Device: dev, Addrs: addrs})
		if len(resp.Peers) >= 100 {
			break
		}
	}
	return resp, nil
}

func (t *Tracker) Stats() (swarms int, announces int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.swarms), t.announces
}

// GC forgets expired entries, once a minute, for as long as the program runs.
func (t *Tracker) GC() {
	for range time.Tick(time.Minute) {
		t.expire(time.Now())
	}
}

func (t *Tracker) expire(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, sw := range t.swarms {
		for d, e := range sw {
			if now.After(e.expires) {
				delete(sw, d)
			}
		}
		if len(sw) == 0 {
			delete(t.swarms, k)
		}
	}
}
