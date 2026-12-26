package main

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

// Visits: every stay of every recorded day, put together by place. A saved place has the stays
// inside it; the others are gathered into spots, so a shop or a friend's house you go to again
// and again shows up even before it has a name.

const tlMaxVisitsShown = 1000 // of one place, newest first

// tlVisit is one time somewhere: from and to, ms since 1970.
type tlVisit struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

// tlVisits is somewhere you've been, with all the times.
type tlVisits struct {
	ID     string   `json:"id,omitempty"` // the saved place's, or empty: a spot without a name
	Name   string   `json:"name,omitempty"`
	Kind   string   `json:"kind,omitempty"`
	Lat    float64  `json:"lat"`
	Lon    float64  `json:"lon"`
	Count  int      `json:"visits"`
	First  int64    `json:"first"`
	Last   int64    `json:"last"`  // when the last one began
	Total  int64    `json:"total"` // ms in all
	Guess  []tlName `json:"guess,omitempty"`
	visits []tlVisit
}

// tlFileStays are one UTC day file's stays, kept so that only days that changed are read again.
type tlFileStays struct {
	stays     []tlStay
	atStart   bool // the first stay begins with the day's first point: it may go on from the day before
	untilLast bool
}

// allStaysLocked are the stays of every recorded day, oldest first.
func (t *Timeline) allStaysLocked() []tlStay { return t.staysLocked(t.dates()) }

// staysLocked are the stays of some recorded days, in order. One that goes on over the end of a day
// is one stay.
func (t *Timeline) staysLocked(dates []string) []tlStay {
	st := t.settings()
	if key := [2]float64{st.radius(), st.minStay().Minutes()}; t.stays == nil || t.staysFor != key {
		t.stays, t.staysFor = map[string]*tlFileStays{}, key
	}
	var out []tlStay
	open := false // the last stay lasted until its day's last point
	var before string
	for _, d := range dates {
		f := t.stays[d]
		if f == nil {
			pts := tlUsable(t.readDayLocked(d))
			f = &tlFileStays{stays: detectStays(pts, st.radius(), st.minStay())}
			if n := len(f.stays); n > 0 {
				f.atStart, f.untilLast = f.stays[0].First == 0, f.stays[n-1].Final == len(pts)-1
			}
			t.stays[d] = f
		}
		for i, s := range f.stays {
			if n := len(out); i == 0 && f.atStart && open && nextDate(before) == d && tlDist(out[n-1].Lat, out[n-1].Lon, s.Lat, s.Lon) <= st.radius() {
				out[n-1].End = s.End
				continue
			}
			out = append(out, s)
		}
		if len(f.stays) > 0 {
			open, before = f.untilLast, d
		} else {
			open = false
		}
	}
	return out
}

func nextDate(d string) string {
	t, err := time.Parse(time.DateOnly, d)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, 1).Format(time.DateOnly)
}

// visitsLocked gathers the stays: the saved places in their order, then the other spots, the most
// visited first. The stays you gave a name are gathered by that name, so two shops in one building
// stay apart.
func (t *Timeline) visitsLocked() (places, spots []*tlVisits) {
	radius := t.settings().radius()
	byID := map[string]*tlVisits{}
	for _, p := range t.places {
		v := &tlVisits{ID: p.ID, Name: p.Name, Lat: p.Lat, Lon: p.Lon}
		byID[p.ID] = v
		places = append(places, v)
	}
	// Spots are looked up by the square they're in, so years of days stay quick.
	const cell = 0.01 // about 1 km; a stay's size is 500 m at most
	grid := map[[2]int][]*tlVisits{}
	named := map[string][]*tlVisits{}
	at := func(lat, lon float64) [2]int { return [2]int{int((lat + 90) / cell), int((lon + 180) / cell)} }
	for _, s := range t.allStaysLocked() {
		var v *tlVisits
		if p := matchPlace(s.Lat, s.Lon, t.places); p != nil {
			v = byID[p.ID]
		} else if a := t.answerLocked(s.Start, s.End, s.Lat, s.Lon); a != nil && !a.None {
			k := strings.ToLower(a.Name)
			for _, x := range named[k] {
				if tlDist(x.Lat, x.Lon, s.Lat, s.Lon) <= tlFarReach {
					v = x
					break
				}
			}
			if v == nil { // two branches of one shop are two places
				v = &tlVisits{Name: a.Name, Kind: a.Kind, Lat: cmp.Or(a.PLat, s.Lat), Lon: cmp.Or(a.PLon, s.Lon)}
				named[k] = append(named[k], v)
				spots = append(spots, v)
			}
		} else {
			c, near := at(s.Lat, s.Lon), radius
			for dy := -1; dy <= 1; dy++ {
				for dx := -2; dx <= 2; dx++ { // squares are narrower away from the equator
					for _, x := range grid[[2]int{c[0] + dy, c[1] + dx}] {
						if d := tlDist(x.Lat, x.Lon, s.Lat, s.Lon); d <= near {
							v, near = x, d
						}
					}
				}
			}
			if v == nil {
				v = &tlVisits{Lat: s.Lat, Lon: s.Lon}
				spots = append(spots, v)
				grid[c] = append(grid[c], v)
			} else { // towards the middle of all visits; it stays in its first square, which is near enough
				n := float64(v.Count)
				v.Lat, v.Lon = (v.Lat*n+s.Lat)/(n+1), (v.Lon*n+s.Lon)/(n+1)
			}
		}
		if v.Count == 0 {
			v.First = s.Start
		}
		v.Count++
		v.Last = s.Start
		v.Total += s.End - s.Start
		v.visits = append(v.visits, tlVisit{s.Start, s.End})
	}
	for _, s := range spots {
		s.Lat, s.Lon = round6(s.Lat), round6(s.Lon)
	}
	slices.SortStableFunc(spots, func(a, b *tlVisits) int { return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(b.Last, a.Last)) })
	return places, spots
}

// visitsView is what the page shows: every place's numbers, the spots you gave a name, and the ones
// visited more than once without one.
func (t *Timeline) visitsView(loc *time.Location) map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	places, all := t.visitsLocked()
	spots, named := []*tlVisits{}, []*tlVisits{}
	once := 0
	for _, s := range all {
		switch {
		case s.Name != "":
			if len(named) < 300 {
				named = append(named, s)
			}
		case s.Count < 2:
			once++
		case len(spots) < 100:
			spot := tlSpot{lat: s.Lat, lon: s.Lon}
			var nights []tlStay
			for _, v := range s.visits {
				nights = append(nights, tlStay{Start: v.Start, End: v.End, Lat: s.Lat, Lon: s.Lon})
			}
			spot.sleepsAt(nights, 1, loc)
			s.Guess, _ = t.namesLocked(spot, 3)
			spots = append(spots, s)
		}
	}
	if places == nil {
		places = []*tlVisits{}
	}
	return map[string]any{"places": places, "named": named, "spots": spots, "once": once}
}

// visitsTo lists the times at one place, or at the spot around a point: the one you gave this name.
func (t *Timeline) visitsTo(id, name string, lat, lon float64) (map[string]any, error) {
	t.mu.Lock()
	places, spots := t.visitsLocked()
	radius := t.settings().radius()
	t.mu.Unlock()
	var v *tlVisits
	if id != "" {
		if i := slices.IndexFunc(places, func(p *tlVisits) bool { return p.ID == id }); i >= 0 {
			v = places[i]
		}
	} else {
		for _, s := range spots {
			if d := tlDist(s.Lat, s.Lon, lat, lon); d <= radius && s.Name == name {
				v, radius = s, d
			}
		}
	}
	if v == nil {
		return nil, errors.New("no visits there")
	}
	list := slices.Clone(v.visits)
	slices.Reverse(list)
	if len(list) > tlMaxVisitsShown {
		list = list[:tlMaxVisitsShown]
	}
	if list == nil {
		list = []tlVisit{}
	}
	return map[string]any{"place": v, "list": list}, nil
}
