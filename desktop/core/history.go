package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// History is this PC's log of everything synced: what it sent and what came from other
// devices. The hub keeps items only for a short time; this keeps them for a month, sealed
// for this Windows user like the sign-in. One-time codes and pictures leave it when they
// expire on the hub.
type History struct {
	mu   sync.Mutex
	path string
	list []Item // newest first
	now  func() time.Time
}

const (
	histMax  = 500
	histKeep = 30 * 24 * time.Hour
)

// NewHistory loads the log kept in dir. An empty dir keeps it in memory only.
func NewHistory(dir string) *History {
	h := &History{now: time.Now}
	if dir == "" {
		return h
	}
	h.path = filepath.Join(dir, "history.bin")
	if b, err := os.ReadFile(h.path); err == nil {
		if plain, err := Unprotect(b); err == nil {
			json.Unmarshal(plain, &h.list)
		}
	}
	h.mu.Lock()
	h.trimLocked()
	h.mu.Unlock()
	return h
}

// Add puts items in the log (or refreshes ones already there).
func (h *History) Add(items ...Item) {
	if h == nil || len(items) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, it := range items {
		if it.ID == "" {
			continue
		}
		if i := slices.IndexFunc(h.list, func(x Item) bool { return x.ID == it.ID }); i >= 0 {
			h.list[i] = it
			continue
		}
		h.list = append(h.list, it)
	}
	slices.SortStableFunc(h.list, func(a, b Item) int { return b.At.Compare(a.At) })
	h.trimLocked()
	h.saveLocked()
}

// Delete removes one item, or all of them when id is "".
func (h *History) Delete(id string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	n := len(h.list)
	h.list = slices.DeleteFunc(h.list, func(x Item) bool { return id == "" || x.ID == id })
	if len(h.list) != n {
		h.saveLocked()
	}
}

// Find returns an item that is still in the log.
func (h *History) Find(id string) (Item, bool) {
	if h == nil {
		return Item{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.trimLocked() {
		h.saveLocked()
	}
	if i := slices.IndexFunc(h.list, func(x Item) bool { return x.ID == id }); i >= 0 {
		return h.list[i], true
	}
	return Item{}, false
}

// List returns the log, newest first.
func (h *History) List() []Item {
	if h == nil {
		return []Item{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.trimLocked() {
		h.saveLocked()
	}
	return append([]Item{}, h.list...)
}

// trimLocked drops expired codes, old items and the oldest beyond the limit.
func (h *History) trimLocked() bool {
	now, n := h.now(), len(h.list)
	h.list = slices.DeleteFunc(h.list, func(x Item) bool {
		// Codes and pictures leave with their time on the hub (pictures are only kept there).
		return (x.Kind == "otp" || x.Kind == "image") && !x.Expires.IsZero() && now.After(x.Expires) || now.Sub(x.At) > histKeep
	})
	if len(h.list) > histMax {
		h.list = h.list[:histMax]
	}
	return len(h.list) != n
}

func (h *History) saveLocked() {
	if h.path == "" {
		return
	}
	b, _ := json.Marshal(h.list)
	sealed, err := Protect(b)
	if err != nil {
		return
	}
	tmp := h.path + ".tmp"
	if os.WriteFile(tmp, sealed, 0o600) == nil {
		os.Rename(tmp, h.path)
	}
}
