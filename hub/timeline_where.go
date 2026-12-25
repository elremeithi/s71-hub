package main

import (
	"time"
)

// Where you were at a moment, for photos that don't say it themselves (photos.go).

// whereAt gives a place and how far off it may be, in metres.
func (t *Timeline) whereAt(at time.Time) (lat, lon, metres float64, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	all, _ := t.pointsBetweenLocked(at.Add(-14*time.Hour), at.Add(14*time.Hour))
	pts, ms := tlUsable(all), at.UnixMilli()
	i := 0
	for i < len(pts) && pts[i].T < ms {
		i++
	}
	min := func(a, b int64) float64 { return float64(b-a) / 60_000 }
	if i > 0 && i < len(pts) {
		a, b := pts[i-1], pts[i]
		gap, d := min(a.T, b.T), tlDist(a.Lat, a.Lon, b.Lat, b.Lon)
		switch {
		case d <= 300 && gap <= 14*60: // stayed there, or came back to it
			return (a.Lat + b.Lat) / 2, (a.Lon + b.Lon) / 2, max(d, a.Acc, b.Acc), true
		case gap <= 30: // on the way
			f := float64(ms-a.T) / float64(b.T-a.T)
			return a.Lat + (b.Lat-a.Lat)*f, a.Lon + (b.Lon-a.Lon)*f, d/4 + max(a.Acc, b.Acc), true
		}
	}
	best, away := -1, 45.0 // minutes
	for _, k := range []int{i - 1, i} {
		if k >= 0 && k < len(pts) {
			if m := min(pts[k].T, ms); max(m, -m) < away {
				best, away = k, max(m, -m)
			}
		}
	}
	if best < 0 {
		return 0, 0, 0, false
	}
	p := pts[best]
	return p.Lat, p.Lon, p.Acc + away*800, true // about 50 km/h
}

// awayPlace is what you said in vacation mode about a moment: a place, and a country's code.
func (t *Timeline) awayPlace(at time.Time) (place, country string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if a := t.awayAtLocked(at.UnixMilli(), at.UnixMilli()+1); a != nil {
		return a.Place, a.Country
	}
	return "", ""
}
