package main

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	_ "embed"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Which town a point is in, for the names of photo folders. The list is made by towns/build.py from
// GeoNames and comes with the hub, so nobody is asked where a photo was taken.

//go:embed towns.tsv.gz
var townData []byte

type town struct {
	lat, lon float32
	reach    float32 // km: a city's centre counts as this much nearer
	zone     uint16
	cc       string
	name     string
}

type townList struct {
	towns     []town // by latitude
	countries map[string]string
	zones     []string
}

func readTowns() (*townList, error) {
	z, err := gzip.NewReader(bytes.NewReader(townData))
	if err != nil {
		return nil, err
	}
	l := &townList{countries: map[string]string{}, towns: make([]town, 0, 100_000)}
	part, codes := 0, map[string]string{}
	sc := bufio.NewScanner(z)
	for sc.Scan() {
		s := sc.Text()
		if s == "" {
			part++
			continue
		}
		f := strings.Split(s, "\t")
		switch {
		case part == 0 && len(f) == 2:
			l.countries[strings.Clone(f[0])] = strings.Clone(f[1])
		case part == 1:
			l.zones = append(l.zones, strings.Clone(s))
		case part == 2 && len(f) == 6:
			var t town
			a, _ := strconv.ParseFloat(f[0], 32)
			o, _ := strconv.ParseFloat(f[1], 32)
			r, _ := strconv.Atoi(f[2])
			n, _ := strconv.Atoi(f[4])
			if codes[f[3]] == "" {
				codes[strings.Clone(f[3])] = strings.Clone(f[3])
			}
			t.lat, t.lon, t.reach, t.zone, t.cc, t.name = float32(a), float32(o), float32(r)/10, uint16(n), codes[f[3]], strings.Clone(f[5])
			l.towns = append(l.towns, t)
		}
	}
	return l, sc.Err()
}

// spot is what a point is called: the town, or the country when there's none for miles, and the zone
// its clocks are in.
type townSpot struct {
	Town, Country string
	Zone          *time.Location
}

const (
	townNear = 40.0  // km: farther than this from a town isn't in it
	townFar  = 400.0 // km: farther from everything is the open sea
)

func (l *townList) at(lat, lon float64) (townSpot, bool) {
	if s, ok := l.within(lat, lon, townNear); ok {
		return s, true
	}
	s, ok := l.within(lat, lon, townFar)
	s.Town = ""
	return s, ok
}

func (l *townList) within(lat, lon, reach float64) (townSpot, bool) {
	deg := (reach + 10) / 111.2
	from, _ := slices.BinarySearchFunc(l.towns, float32(lat-deg), func(t town, v float32) int { return cmp.Compare(t.lat, v) })
	best, least := -1, reach
	for i := from; i < len(l.towns) && float64(l.towns[i].lat) <= lat+deg; i++ {
		t := &l.towns[i]
		if d := math.Abs(float64(t.lon) - lon); d > 1 && math.Min(d, 360-d)*math.Cos(lat*math.Pi/180) > deg {
			continue
		}
		if d := tlDist(lat, lon, float64(t.lat), float64(t.lon))/1000 - float64(t.reach); d < least {
			best, least = i, d
		}
	}
	if best < 0 {
		return townSpot{}, false
	}
	t := l.towns[best]
	s := townSpot{Town: t.name, Country: l.countries[t.cc]}
	if int(t.zone) < len(l.zones) {
		s.Zone, _ = time.LoadLocation(l.zones[t.zone])
	}
	return s, true
}
