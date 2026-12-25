package main

// Timeline: vacation mode.
//
// While it's on, the phone asks about no stay, and every stay gets the likeliest name by itself,
// also when names are otherwise only offered. Switching it on asks one thing, "Where are you?": the
// country brings in its place names, and the town goes with the days.
//
//   - It's switched on the page or in the phone's app; the phone hears of it with its next points.
//   - In another country a new stretch begins by itself: the phone says so, going by the mobile
//     network it's on. An answer for a country you're still on your way to isn't undone by that.
//   - A stretch that's over is kept, so its days keep their names and show where you were.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	tlMaxAway    = 1000
	tlAwayFix    = 6 * time.Hour    // saying where you are again this soon corrects it; later, you've moved on
	tlAwayTaps   = 10 * time.Minute // on for less than this: switched by mistake
	tlAwayAgain  = time.Hour        // on again this soon: it goes on as if it had never been off
	tlAwayPhone  = 20               // from one phone, in 10 minutes
	tlStayedName = "Where you stayed"
	tlStayedKind = "you slept here"
)

// tlAway is a stretch of vacation mode, in one place.
type tlAway struct {
	From    int64  `json:"from"`              // ms
	To      int64  `json:"to,omitempty"`      // 0: still on
	Country string `json:"country,omitempty"` // "JP"
	Place   string `json:"place,omitempty"`   // "Kyoto", as you said it
}

func (t *Timeline) awayFile() string { return filepath.Join(t.dir, "away.json") }

func (t *Timeline) loadAway() []tlAway {
	var in struct {
		Away []tlAway `json:"away"`
	}
	if b, err := os.ReadFile(t.awayFile()); err == nil {
		if err := json.Unmarshal(b, &in); err != nil {
			L.Errorf("timeline", "can't read away.json: %v", err)
		}
	}
	slices.SortStableFunc(in.Away, func(a, b tlAway) int { return cmp.Compare(a.From, b.From) })
	return in.Away
}

// setAwayLocked keeps the stretches; days are worked out again, as their names may change.
func (t *Timeline) setAwayLocked(list []tlAway) error {
	if n := len(list); n > tlMaxAway {
		list = slices.Clone(list[n-tlMaxAway:])
	}
	var err error
	if len(list) == 0 {
		if err = os.Remove(t.awayFile()); errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	} else {
		err = writeFileAtomic(t.awayFile(), mustJSON(map[string]any{"away": list}), 0o600)
	}
	if err == nil {
		t.away, t.cache = list, map[string]*tlDay{}
	}
	return err
}

// awayNowLocked is the stretch that's going on, or nil.
func (t *Timeline) awayNowLocked() *tlAway {
	if n := len(t.away); n > 0 && t.away[n-1].To == 0 {
		return &t.away[n-1]
	}
	return nil
}

func (t *Timeline) awayOn() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.awayNowLocked() != nil
}

// awayAtLocked is where you were on vacation in [from, to): the stretch that covers most of it.
func (t *Timeline) awayAtLocked(from, to int64) *tlAway {
	var best *tlAway
	most := int64(0)
	for i := range t.away {
		a := &t.away[i]
		end := a.To
		if end == 0 {
			end = max(to, a.From)
		}
		if n := min(end, to) - max(a.From, from); n > most {
			best, most = a, n
		}
	}
	return best
}

// goAway switches vacation mode on or off at a moment, or says where you are now. byPhone: the
// phone noticed another country, nobody said anything.
func (t *Timeline) goAway(on bool, country, place string, at int64, byPhone bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	list := slices.Clone(t.away)
	var cur *tlAway
	if n := len(list); n > 0 {
		at = max(at, list[n-1].From, list[n-1].To) // nothing goes before what's kept
		if list[n-1].To == 0 {
			cur = &list[n-1]
		}
	}
	since := time.Duration(0)
	if cur != nil {
		since = time.Duration(at-cur.From) * time.Millisecond
	}
	switch {
	case !on && cur == nil:
		return nil
	case !on && since < tlAwayTaps:
		list = list[:len(list)-1]
	case !on:
		cur.To = at
	case cur != nil && country == "" && place == "":
		return nil // it's on already
	case byPhone && (cur == nil || cur.Country == country):
		return nil // it never switches it on, and what it says is known
	case cur != nil && byPhone && cur.Country == "":
		cur.Country = country
	case cur != nil && !byPhone && (since < tlAwayFix || cur.Country == "" && cur.Place == "" || country == cur.Country && (place == cur.Place || cur.Place == "")):
		cur.Country, cur.Place = country, place
	case cur != nil: // moved on
		cur.To = at
		list = append(list, tlAway{From: at, Country: country, Place: place})
	default:
		if n := len(list); n > 0 && country == "" && place == "" && time.Duration(at-list[n-1].To)*time.Millisecond < tlAwayAgain {
			list[n-1].To = 0
			break
		}
		list = append(list, tlAway{From: at, Country: country, Place: place})
	}
	return t.setAwayLocked(list)
}

// bringNames adds a country to those whose place names are kept here. False: the owner has to, or
// there's no room for more.
func (t *Timeline) bringNames(country string) bool {
	have := t.settings().Names
	if country == "" || slices.Contains(have, country) {
		return true
	}
	if t.h.main != nil || len(have) >= tlMaxCountries {
		return false
	}
	if err := t.h.store.Update(func(st *State) error {
		if !slices.Contains(st.Timeline.Names, country) {
			st.Timeline.Names = append(slices.Clone(st.Timeline.Names), country)
			slices.Sort(st.Timeline.Names)
		}
		return nil
	}); err != nil {
		return false
	}
	L.Infof("timeline", "vacation mode: fetching the place names of %s", country)
	go t.names.update(context.Background())
	return true
}

// awayView is what the page shows.
func (t *Timeline) awayView() map[string]any {
	names := t.settings().Names
	t.mu.Lock()
	defer t.mu.Unlock()
	out := map[string]any{"on": false}
	past := slices.Clone(t.away)
	if a := t.awayNowLocked(); a != nil {
		out = map[string]any{"on": true, "from": a.From, "country": a.Country, "place": a.Place, "names": a.Country == "" || slices.Contains(names, a.Country)}
		past = past[:len(past)-1]
	}
	slices.Reverse(past)
	out["past"] = append([]tlAway{}, past[:min(len(past), 50)]...)
	return out
}

func (t *Timeline) awayRoutes(mux *http.ServeMux, api func(func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc) {
	// {on, country, place, at?, moved?, fill?}. The phone hears back only whether it's on.
	mux.HandleFunc("POST /api/timeline/away", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			On             bool
			Country, Place string
			At             int64 // when it was switched, if that couldn't be sent at once
			Moved          bool  // the phone is on another country's network now
			Fill           bool  // the phone says which country it's in, for when nobody has said
		}
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("that's not an answer"))
			return
		}
		if s.App && cmp.Or(t.h.main, t.h).logins.limited("away:"+s.ID, tlAwayPhone) {
			jsonErr(w, http.StatusTooManyRequests, errors.New("too many changes: wait a few minutes"))
			return
		}
		in.Country, in.Place = strings.ToUpper(strings.TrimSpace(in.Country)), placeText(in.Place, 60)
		if in.Country != "" && !reCountry.MatchString(in.Country) {
			jsonErr(w, 400, errors.New("pick a country from the list"))
			return
		}
		now := time.Now()
		at := now.UnixMilli()
		if s.App && in.At > now.Add(-tlAppBack).UnixMilli() && in.At < at {
			at = in.At
		}
		if s.App && in.Fill {
			t.mu.Lock()
			a := t.awayNowLocked()
			known := a == nil || a.Country != ""
			t.mu.Unlock()
			if known {
				writeJSON(w, 200, map[string]any{"ok": true, "away": a != nil})
				return
			}
		}
		if err := t.goAway(in.On, in.Country, in.Place, at, (in.Moved || in.Fill) && s.App); err != nil {
			L.Errorf("timeline", "saving vacation mode: %v", err)
			jsonErr(w, 500, errors.New("the hub couldn't save that"))
			return
		}
		on := t.awayOn()
		L.Infof("timeline", "vacation mode: %s by %s", map[bool]string{true: "on", false: "off"}[on], who(s))
		if on && in.On {
			t.bringNames(in.Country)
		}
		if s.App {
			writeJSON(w, 200, map[string]any{"ok": true, "away": on})
			return
		}
		writeJSON(w, 200, t.awayView())
	}))
	// Forgets a stretch that's over. Its days stay.
	mux.HandleFunc("DELETE /api/timeline/away", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		from := r.URL.Query().Get("from")
		t.mu.Lock()
		err := t.setAwayLocked(slices.DeleteFunc(slices.Clone(t.away), func(a tlAway) bool { return a.To != 0 && itoa64(a.From) == from }))
		t.mu.Unlock()
		if err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, t.awayView())
	}))
}
