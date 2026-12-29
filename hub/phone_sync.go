package main

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Phone settings are deliberately separate from the administrator's settings.
// No generic preference names, credentials, grants, file paths or Android roles.
type phonePrefs map[string]int
type phoneSnapshot struct {
	Values phonePrefs `json:"values"`
	When   int64      `json:"when"`
	Device string     `json:"device"`
}
type phoneHistory struct {
	Current  phoneSnapshot   `json:"current"`
	Previous []phoneSnapshot `json:"previous"`
}

func (p phonePrefs) valid() bool {
	if len(p) != 14 {
		return false
	}
	within := func(key string, low, high int) bool {
		v, ok := p[key]
		return ok && v >= low && v <= high
	}
	for _, k := range []string{"saving.", "super."} {
		if !within(k+"start", 0, 1439) || !within(k+"end", 0, 1439) || !within(k+"days", 0, 127) ||
			!within(k+"scheduled", 0, 1) || !within(k+"battery", 0, 1) || !within(k+"percent", 1, 100) {
			return false
		}
		if p[k+"scheduled"] != 0 && (p[k+"start"] == p[k+"end"] || p[k+"days"] == 0) {
			return false
		}
	}
	return within("notifyAll", 0, 1) && within("small", 0, 1) &&
		(p["saving.battery"] == 0 || p["super.battery"] == 0 || p["super.percent"] < p["saving.percent"])
}

func (h *phoneHistory) keep(snapshot phoneSnapshot) {
	if snapshot.Values == nil || maps.Equal(snapshot.Values, h.Current.Values) {
		return
	}
	h.Previous = slices.DeleteFunc(h.Previous, func(s phoneSnapshot) bool { return maps.Equal(s.Values, snapshot.Values) })
	h.Previous = append([]phoneSnapshot{snapshot}, h.Previous...)
	if len(h.Previous) > 20 {
		h.Previous = h.Previous[:20]
	}
}

// Three-way merge relative to this phone's last acknowledged state. The first accepted edit
// wins a collision, independent of phone clocks. A competing version remains restorable.
func (h *phoneHistory) merge(base, local phonePrefs, device string) bool {
	before := h.Current
	if maps.Equal(before.Values, local) {
		return false
	}
	now := time.Now().UnixMilli()
	if before.Values == nil {
		h.Current = phoneSnapshot{maps.Clone(local), now, device}
		return true
	}
	merged := maps.Clone(before.Values)
	conflict := false
	for k, v := range local {
		if v == before.Values[k] || base != nil && base[k] == v {
			continue
		}
		if base == nil || base[k] != before.Values[k] {
			conflict = true
			continue
		}
		merged[k] = v
	}
	// Independently valid edits can combine into an invalid window or threshold.
	// Resolve only the coupled fields, keeping unrelated changes.
	for _, k := range []string{"saving.", "super."} {
		if merged[k+"scheduled"] != 0 && (merged[k+"start"] == merged[k+"end"] || merged[k+"days"] == 0) {
			conflict = true
			for _, field := range []string{"start", "end", "days", "scheduled"} {
				merged[k+field] = before.Values[k+field]
			}
		}
	}
	if !merged.valid() {
		conflict = true
		for _, key := range []string{"saving.battery", "super.battery", "saving.percent", "super.percent"} {
			merged[key] = before.Values[key]
		}
	}
	changed := !maps.Equal(merged, before.Values)
	if changed {
		h.Current = phoneSnapshot{merged, now, device}
		h.Previous = slices.DeleteFunc(h.Previous, func(s phoneSnapshot) bool { return maps.Equal(s.Values, merged) })
		h.keep(before)
	}
	if conflict && !slices.ContainsFunc(h.Previous, func(s phoneSnapshot) bool { return maps.Equal(s.Values, local) }) {
		h.keep(phoneSnapshot{maps.Clone(local), now, device})
		return true
	}
	return changed
}

// sessionRoutes runs once per account. Its config directory is part of the normal Docker backup.
func (h *Hub) phoneSyncRoutes(mux *http.ServeMux) {
	var mu sync.Mutex
	file := filepath.Join(h.cfg.ConfigDir, "hub", "phone-settings.json")
	mux.HandleFunc("POST /api/phone-sync", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if !s.App || s.Kind != "android" {
			jsonErr(w, 403, errors.New("use a signed-in Android phone"))
			return
		}
		var in struct{ Base, Values phonePrefs }
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || !in.Values.valid() || in.Base != nil && !in.Base.valid() {
			jsonErr(w, 400, errors.New("invalid phone settings"))
			return
		}
		mu.Lock()
		defer mu.Unlock()
		var state phoneHistory
		b, err := os.ReadFile(file)
		if !errors.Is(err, os.ErrNotExist) && (err != nil || json.Unmarshal(b, &state) != nil || !state.Current.Values.valid()) {
			jsonErr(w, 500, errors.New("cannot read phone settings"))
			return
		}
		if state.merge(in.Base, in.Values, s.Device) {
			if os.MkdirAll(filepath.Dir(file), 0700) != nil || writeFileAtomic(file, mustJSON(state), 0600) != nil {
				jsonErr(w, 500, errors.New("cannot save phone settings"))
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, state)
	}))
}
