package main

import (
	"math"
	"slices"
	"strings"
	"time"
)

// The Timeline's named places and the Places page are one list to whoever uses them: what's added,
// changed or deleted on one side is so on the other. Each keeps its own file, because each knows more
// about a place than the other (its size; its description, files and icon). The two halves of a place
// have the same id. A place in Places without a position has no half in the Timeline.
//
// Places.both is held for the whole of a change, so that two changes can't pass each other. It comes
// before the locks of the two lists, which are never held together.

// halfOf is what the Timeline keeps of a place.
func halfOf(x *plPlace, radius int) *tlPlace {
	t := &tlPlace{ID: x.ID, Name: plLine(x.Name, 100), Radius: radius, Created: x.Created}
	if x.Lat != nil {
		t.Lat, t.Lon = *x.Lat, *x.Lon
	}
	return t
}

// toTimeline brings places to the Timeline as they are in Places now, and takes the gone ones out.
func (p *Places) toTimeline(changed []*plPlace, gone ...string) {
	t := p.h.timeline
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	was, any := t.places, false
	list := slices.Clone(was)
	for _, x := range changed {
		i := slices.IndexFunc(list, func(y *tlPlace) bool { return y.ID == x.ID })
		switch {
		case x.Lat == nil:
			gone = append(gone, x.ID)
		case i >= 0:
			n := halfOf(x, list[i].Radius)
			n.Created = list[i].Created
			if *n != *list[i] {
				list[i], any = n, true
			}
		case len(list) < tlMaxPlaces:
			list, any = append(list, halfOf(x, tlRadius)), true
		}
	}
	list = slices.DeleteFunc(list, func(y *tlPlace) bool { g := slices.Contains(gone, y.ID); any = any || g; return g })
	if !any {
		return
	}
	t.places = list
	if err := t.savePlacesLocked(); err != nil {
		t.places = was
		L.Warnf(placesApp, "the Timeline couldn't take the change of a place: %v", err)
	}
}

// fromTimeline brings a place of the Timeline to Places, or takes it out there. The caller holds both.
func (p *Places) fromTimeline(y tlPlace, gone bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	was := p.list
	i, x := p.find(y.ID)
	switch {
	case gone && x == nil:
		return
	case gone:
		p.list = slices.Delete(slices.Clone(was), i, i+1)
	case x == nil:
		if len(was) >= plMost {
			return
		}
		p.list = append(was[:len(was):len(was)], wholeOf(&y))
	default:
		n := *x
		if plLine(x.Name, 100) != y.Name { // a longer name here was only cut for the Timeline
			n.Name = y.Name
		}
		la, lo := y.Lat, y.Lon
		n.Lat, n.Lon, n.Changed = &la, &lo, time.Now().UTC().Truncate(time.Second)
		p.list = slices.Clone(was)
		p.list[i] = &n
	}
	if err := p.save(); err != nil {
		p.list = was
		L.Warnf(placesApp, "Places couldn't take the change of a place in the Timeline: %v", err)
		return
	}
	if gone {
		p.dropFiles(x.ID)
	}
}

func wholeOf(y *tlPlace) *plPlace {
	la, lo, now := y.Lat, y.Lon, time.Now().UTC().Truncate(time.Second)
	made := y.Created
	if made.IsZero() {
		made = now
	}
	return &plPlace{ID: y.ID, Name: y.Name, Lat: &la, Lon: &lo, Created: made, Changed: now}
}

// join makes one list of the two, at the start and after a restore: what only one side has goes to the
// other, and a place that was entered on both (the same name at the same spot) becomes one.
func (p *Places) join() {
	t := p.h.timeline
	if t == nil {
		return
	}
	p.both.Lock()
	defer p.both.Unlock()
	t.mu.Lock()
	theirs := make([]tlPlace, 0, len(t.places))
	for _, y := range t.places {
		theirs = append(theirs, *y)
	}
	t.mu.Unlock()

	p.mu.Lock()
	if p.broken != nil {
		p.mu.Unlock()
		return
	}
	was := p.list
	known := map[string]bool{}
	for _, x := range was {
		known[x.ID] = true
	}
	taken := map[string]bool{} // of Places, by a half in the Timeline
	for _, y := range theirs {
		if known[y.ID] {
			taken[y.ID] = true
		}
	}
	for i := range theirs {
		y := &theirs[i]
		if taken[y.ID] {
			continue
		}
		if x := sameSpot(was, y, taken); x != nil {
			y.ID = x.ID
		} else if !rePlaceID.MatchString(y.ID) || len(p.list) >= plMost {
			continue
		} else {
			p.list = append(p.list[:len(p.list):len(p.list)], wholeOf(y))
		}
		taken[y.ID] = true
	}
	if len(p.list) != len(was) {
		if err := p.save(); err != nil {
			p.list = was
			p.mu.Unlock()
			L.Warnf(placesApp, "the Timeline's places couldn't be added: %v", err)
			return
		}
		L.Infof(placesApp, "%d places of the Timeline were added", len(p.list)-len(was))
	}
	all := slices.Clone(p.list)
	p.mu.Unlock()

	t.mu.Lock()
	for i := range min(len(theirs), len(t.places)) {
		if n := *t.places[i]; n.ID != theirs[i].ID { // saved below, or found again at the next start
			n.ID = theirs[i].ID
			t.places[i] = &n
		}
	}
	t.mu.Unlock()
	p.toTimeline(all)
}

func sameSpot(list []*plPlace, y *tlPlace, taken map[string]bool) *plPlace {
	var best *plPlace
	near := math.Inf(1)
	for _, x := range list {
		if x.Lat == nil || taken[x.ID] || !strings.EqualFold(plLine(x.Name, 100), y.Name) {
			continue
		}
		if d := tlDist(*x.Lat, *x.Lon, y.Lat, y.Lon); d < 100 && d < near {
			best, near = x, d
		}
	}
	return best
}
