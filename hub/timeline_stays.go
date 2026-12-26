package main

// Timeline: turning a day's points into stays (time spent in one place) and the trips between
// them. Worked out on the hub, and kept in memory per day until that day's points or the places
// change (timeline.go).

import (
	"math"
	"slices"
	"time"
)

const (
	tlMaxAccuracy = 200.0           // points less precise than this (metres) are left out of the map and the stays
	tlOutlierGap  = 5 * time.Minute // a stay survives a stray point or two this long
	tlMergeGap    = 15 * time.Minute
	tlTripGap     = 20 * time.Minute // without a point for this long, and hardly any way made: another trip
)

// tlStay is a stay as the page sees it.
type tlStay struct {
	ID     string  `json:"id"` // its start, in ms
	Start  int64   `json:"start"`
	End    int64   `json:"end"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Points int     `json:"points"`
	Place  *tlRef  `json:"place,omitempty"`
	Acc    float64 `json:"acc"` // how exact its points are, in metres: the middle one
	// Named: the name you gave this stay, or the likeliest one (timeline_ask.go).
	Named *tlNamed `json:"named,omitempty"`
	// Guess: what may be there, the likeliest first, while you haven't said.
	Guess []tlName `json:"guess,omitempty"`
	// Before and After: the stay goes on past the start or the end of the day.
	Before bool `json:"before,omitempty"`
	After  bool `json:"after,omitempty"`
	// First and Final: its points, as indexes into the day's.
	First int `json:"from"`
	Final int `json:"to"`
}

type tlRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// tlTrip is the way from one stay to the next (or from the start of the day, or to its end).
type tlTrip struct {
	Start    int64   `json:"start"`
	End      int64   `json:"end"`
	Distance float64 `json:"distance"` // metres
	Speed    float64 `json:"speed"`    // average, m/s
	Mode     string  `json:"mode"`     // walking | cycling | driving | flying | unknown
	From     int     `json:"from"`     // index of the path point it starts at
	To       int     `json:"to"`
	Via      string  `json:"via,omitempty"` // the map app that led the way
}

// haversine distance in metres.
func tlDist(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371008.8
	p1, p2 := lat1*math.Pi/180, lat2*math.Pi/180
	dp, dl := (lat2-lat1)*math.Pi/180, (lon2-lon1)*math.Pi/180
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(a)))
}

// tlUsable leaves out imprecise points; the rest stay in time order.
func tlUsable(pts []tlPoint) []tlPoint {
	out := make([]tlPoint, 0, len(pts))
	for _, p := range pts {
		if p.Acc <= tlMaxAccuracy {
			out = append(out, p)
		}
	}
	return out
}

// detectStays finds the stretches where the phone stayed within radius metres of one spot for
// at least minDur. Phones record few points while still (a distance filter), so two points an
// hour apart at the same spot are an hour's stay. One or two stray points (a GPS jump) don't end
// a stay if the next ones are back within a few minutes.
func detectStays(pts []tlPoint, radius float64, minDur time.Duration) []tlStay {
	var stays []tlStay
	n := len(pts)
	for i := 0; i < n; {
		lat, lon, k := pts[i].Lat, pts[i].Lon, 1.0
		last, misses := i, 0
		for j := i + 1; j < n; j++ {
			if tlDist(lat, lon, pts[j].Lat, pts[j].Lon) <= radius {
				k++
				lat += (pts[j].Lat - lat) / k
				lon += (pts[j].Lon - lon) / k
				last, misses = j, 0
				continue
			}
			misses++
			if misses > 2 || time.Duration(pts[j].T-pts[last].T)*time.Millisecond > tlOutlierGap {
				break
			}
		}
		if time.Duration(pts[last].T-pts[i].T)*time.Millisecond >= minDur {
			stays = append(stays, tlStay{Start: pts[i].T, End: pts[last].T, Lat: lat, Lon: lon, Points: int(k), First: i, Final: last})
			i = last + 1
			continue
		}
		i++
	}
	// the same spot again after a short gap (a longer stray, a walk to the car and back): one stay
	out := stays[:0]
	for _, s := range stays {
		if m := len(out) - 1; m >= 0 && tlDist(out[m].Lat, out[m].Lon, s.Lat, s.Lon) <= radius &&
			time.Duration(s.Start-out[m].End)*time.Millisecond <= tlMergeGap {
			p := &out[m]
			w := float64(p.Points) + float64(s.Points)
			p.Lat = (p.Lat*float64(p.Points) + s.Lat*float64(s.Points)) / w
			p.Lon = (p.Lon*float64(p.Points) + s.Lon*float64(s.Points)) / w
			p.Points += s.Points
			p.End, p.Final = s.End, s.Final
			continue
		}
		out = append(out, s)
	}
	for i := range out {
		out[i].finish(pts)
	}
	return out
}

// finish gives a stay its id, and how exact its points are.
func (s *tlStay) finish(pts []tlPoint) {
	s.ID = itoa64(s.Start)
	acc := make([]float64, 0, s.Final-s.First+1)
	for _, p := range pts[s.First : s.Final+1] {
		acc = append(acc, p.Acc)
	}
	slices.Sort(acc)
	s.Acc = math.Round(acc[len(acc)/2])
}

// detectStops: the points that are in no stay and on no trip, such as the first minutes at a spot.
// Each stretch at one spot is a stop of its own, so every point on the page belongs to something.
func detectStops(pts []tlPoint, stays []tlStay, trips []tlTrip, radius float64) []tlStay {
	taken := make([]bool, len(pts))
	take := func(from, to int) {
		for i := from; i <= to; i++ {
			taken[i] = true
		}
	}
	for _, s := range stays {
		take(s.First, s.Final)
	}
	for _, tr := range trips {
		take(tr.From, tr.To)
	}
	var out []tlStay
	for i, p := range pts {
		if taken[i] {
			continue
		}
		if m := len(out) - 1; m >= 0 && out[m].Final == i-1 && tlDist(out[m].Lat, out[m].Lon, p.Lat, p.Lon) <= radius {
			s := &out[m]
			s.Points++
			s.Lat += (p.Lat - s.Lat) / float64(s.Points)
			s.Lon += (p.Lon - s.Lon) / float64(s.Points)
			s.End, s.Final = p.T, i
			continue
		}
		out = append(out, tlStay{Start: p.T, End: p.T, Lat: p.Lat, Lon: p.Lon, Points: 1, First: i, Final: i})
	}
	for i := range out {
		out[i].finish(pts)
	}
	return out
}

// detectTrips: the movement between stays, and before the first and after the last one.
func detectTrips(pts []tlPoint, stays []tlStay, radius float64) []tlTrip {
	var trips []tlTrip
	add := func(from, to int) {
		if from < 0 || to >= len(pts) || to <= from {
			return
		}
		d := 0.0
		for i := from + 1; i <= to; i++ {
			d += tlDist(pts[i-1].Lat, pts[i-1].Lon, pts[i].Lat, pts[i].Lon)
		}
		if d < radius { // drifting about, not a trip
			return
		}
		t := tlTrip{Start: pts[from].T, End: pts[to].T, Distance: math.Round(d), From: from, To: to}
		if sec := float64(t.End-t.Start) / 1000; sec > 0 {
			t.Speed = math.Round(d/sec*10) / 10
		}
		t.Mode = tlMode(pts[from:to+1], t.Speed)
		t.Via = tlVia(pts[from : to+1])
		trips = append(trips, t)
	}
	// split ends a trip where nothing was recorded for a while and the phone hardly got anywhere
	// (two drives on one day, and nothing between them). A flight does get somewhere.
	split := func(from, to int) {
		for i := max(from, 0) + 1; i <= to && i < len(pts); i++ {
			gap := float64(pts[i].T-pts[i-1].T) / 1000
			if gap >= tlTripGap.Seconds() && tlDist(pts[i-1].Lat, pts[i-1].Lon, pts[i].Lat, pts[i].Lon)/gap < 0.7 {
				add(from, i-1)
				from = i
			}
		}
		add(from, to)
	}
	if len(stays) == 0 {
		split(0, len(pts)-1)
		return trips
	}
	split(0, stays[0].First)
	for i := 1; i < len(stays); i++ {
		split(stays[i-1].Final, stays[i].First)
	}
	split(stays[len(stays)-1].Final, len(pts)-1)
	return trips
}

// tlVia is the map app that led the way for a good part of a trip. The phone notices it a little
// after the start, and people start it a little after leaving.
func tlVia(pts []tlPoint) string {
	n := map[string]int{}
	best := ""
	for _, p := range pts {
		if p.Via == "" {
			continue
		}
		n[p.Via]++
		if n[p.Via] > n[best] {
			best = p.Via
		}
	}
	if n[best] < 3 || n[best]*4 < len(pts) {
		return ""
	}
	return best
}

// tlMode guesses how a trip was made, from the speeds the phone reported or the average.
func tlMode(pts []tlPoint, avg float64) string {
	var sp []float64
	for _, p := range pts {
		if p.Spd != nil && *p.Spd >= 0.3 {
			sp = append(sp, *p.Spd)
		}
	}
	v := avg
	if len(sp) >= 3 {
		slices.Sort(sp)
		v = sp[len(sp)/2]
	}
	switch {
	case v <= 0:
		return "unknown"
	case v < 2.2: // 8 km/h
		return "walking"
	case v < 7: // 25 km/h
		return "cycling"
	case v < 70: // 250 km/h
		return "driving"
	default:
		return "flying"
	}
}

// matchPlace names a stay after the nearest saved place it is inside.
func matchPlace(lat, lon float64, places []*tlPlace) *tlPlace {
	var best *tlPlace
	bd := math.MaxFloat64
	for _, p := range places {
		if d := tlDist(lat, lon, p.Lat, p.Lon); d <= float64(p.Radius) && d < bd {
			best, bd = p, d
		}
	}
	return best
}
