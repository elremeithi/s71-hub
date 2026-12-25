package main

import (
	"cmp"
	"errors"
	"slices"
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

// allStaysLocked are the stays of every recorded day, oldest first. One that goes on over the end
// of a day is one stay.
func (t *Timeline) allStaysLocked() []tlStay {
	st := t.settings()
	if key := [2]float64{st.radius(), st.minStay().Minutes()}; t.stays == nil || t.staysFor != key {
		t.stays, t.staysFor = map[string]*tlFileStays{}, key
	}
	var out []tlStay
	open := false // the last stay lasted until its day's last point
	var before string
	for _, d := range t.dates() {
		f := t.stays[d]
		if f == nil {
			pts := tlUsable(t.readDayLocked(d))
			f = &tlFileStays{stays: detectStays(pts, st.radius(), st.minStay())}
			if n := len(f.stays); n > 0 {
				f.atStart, f.untilLast = f.stays[0].first == 0, f.stays[n-1].last == len(pts)-1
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

// visitsLocked gathers the stays: the saved places in their order, then the spots without a name,
// the most visited first.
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
	at := func(lat, lon float64) [2]int { return [2]int{int((lat + 90) / cell), int((lon + 180) / cell)} }
	for _, s := range t.allStaysLocked() {
		var v *tlVisits
		if p := matchPlace(s.Lat, s.Lon, t.places); p != nil {
			v = byID[p.ID]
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

// visitsView is what the page shows: every place's numbers, and the spots visited more than once.
func (t *Timeline) visitsView() map[string]any {
	t.mu.Lock()
	places, all := t.visitsLocked()
	t.mu.Unlock()
	spots := []*tlVisits{}
	once := 0
	for _, s := range all {
		if s.Count < 2 {
			once++
		} else if len(spots) < 100 {
			s.Guess = t.guesses(s.Lat, s.Lon, 3)
			spots = append(spots, s)
		}
	}
	if places == nil {
		places = []*tlVisits{}
	}
	return map[string]any{"places": places, "spots": spots, "once": once}
}

// visitsTo lists the times at one place, or at the spot around a point.
func (t *Timeline) visitsTo(id string, lat, lon float64) (map[string]any, error) {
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
			if d := tlDist(s.Lat, s.Lon, lat, lon); d <= radius {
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
