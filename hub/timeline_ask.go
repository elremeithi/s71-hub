package main

// Timeline: which place a stay was at.
//
// Around most stays there are many names: the shop you were in, the ones next to it, the offices
// above. This ranks them by how near they are, set against how exact the phone was; by how long
// you stayed and at what time, set against the kind of place; and by what you answered here before.
//
//   - Your phone asks "Are you at …?" (POST near, then POST answers). It gets public names around the
//     point it sends, and nothing of yours: not your places, answers or days.
//   - The page asks the same for every stay, with your own answers taken into account.
//   - In vacation mode nobody is asked, and stays are named by themselves (timeline_away.go).
//   - Without an answer a stay gets the likeliest name by itself, and the page says that it's a guess.
//     Those names are worked out each time and never kept, so they follow your later answers, and a
//     guess never makes the next one more certain.
//
// A place you saved goes before all of this.

import (
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	tlMaxAnswers = 20_000
	tlFarReach   = 400.0              // metres: how far off the middle of a mall, an airport or a park may be
	tlMapOff     = 25.0               // metres: how far a place's point on the map may be from its door
	tlNoneWeight = 0.12               // that it's none of them
	tlLeast      = 0.1                // less likely than this: no name by itself
	tlAppBack    = 7 * 24 * time.Hour // how old a stay may be that the phone answers for
	tlNearAsks   = 40                 // for one phone, in 10 minutes
	tlNightsBack = 45                 // days before and after a stay, to see where you sleep
	tlHomeName   = "Home"
	tlNightKind  = "you're often here at night"
)

// tlAnswer is what you said about one stay.
type tlAnswer struct {
	At    int64   `json:"at"` // a moment of the stay, ms: a stay's ends can still move
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"` // where the phone was
	Name  string  `json:"name,omitempty"`
	Kind  string  `json:"kind,omitempty"`
	PLat  float64 `json:"plat,omitempty"` // where the place itself is, when it was picked from a list
	PLon  float64 `json:"plon,omitempty"`
	None  bool    `json:"none,omitempty"`  // not a place worth a name
	Phone bool    `json:"phone,omitempty"` // answered on the phone's notification
	Set   int64   `json:"set"`             // when you said so
}

// tlNamed is the name a stay has without a saved place.
type tlNamed struct {
	Name string `json:"name,omitempty"`
	Kind string `json:"kind,omitempty"`
	Auto bool   `json:"auto,omitempty"` // worked out here, not said by you
	Sure int    `json:"sure,omitempty"` // of 100
	None bool   `json:"none,omitempty"`
}

// ---------- kinds of places ----------

type placeKind struct {
	weight   float64 // how often people stop there, against other kinds
	min, max float64 // minutes that a visit usually takes
	from, to int     // hours it's open, roughly; the same: always
	big      bool    // its point on the map can be far from where you are in it
	night    bool    // people sleep there
}

// The kinds are Overture's ("coffee shop"), and new ones come now and then: the first line whose
// words are in it counts.
var placeKinds = []struct {
	re *regexp.Regexp
	placeKind
}{
	{regexp.MustCompile(`\b(atm|parking|fountain|utility|canal|telecommunications|radio|storage|geographic|built|land feature|bridge|military|jail|labor union)\b`), placeKind{0.06, 1, 15, 0, 0, false, false}},
	{regexp.MustCompile(`\b(mountain|lake|river|island|forest|waterfall|national park|nature reserve)\b`), placeKind{0.4, 20, 600, 5, 22, true, false}},
	{regexp.MustCompile(`\b(airport|air transport)\b`), placeKind{2, 30, 600, 0, 0, true, true}},
	{regexp.MustCompile(`\bshopping mall\b`), placeKind{2.2, 20, 360, 9, 1, true, false}},
	{regexp.MustCompile(`\b(hospital|emergency)\b`), placeKind{1.2, 30, 2880, 0, 0, true, true}},
	{regexp.MustCompile(`\b(hotel|resort|lodging|bed and breakfast|inn|campground)\b`), placeKind{1, 60, 1440, 0, 0, false, true}},
	{regexp.MustCompile(`\b(apartment|condominium|senior living|housing)\b`), placeKind{0.3, 60, 1440, 0, 0, false, true}},
	{regexp.MustCompile(`\b(coffee|cafe|bakery|dessert|ice cream|juice|beverage venue|kiosk)\b`), placeKind{1.1, 10, 120, 6, 1, false, false}},
	{regexp.MustCompile(`\b(restaurant|eatery|food (court|truck|service|and drink)|brewery|winery)\b`), placeKind{1, 12, 150, 7, 2, false, false}},
	{regexp.MustCompile(`\b(bar|lounge|dance club|nightlife|casino|comedy|music venue|adult)\b`), placeKind{0.6, 30, 300, 16, 4, false, false}},
	{regexp.MustCompile(`\b(gas|fueling) station\b`), placeKind{0.7, 3, 20, 0, 0, false, false}},
	{regexp.MustCompile(`\b(convenience|food and beverage store|pharmacy|market|superstore|warehouse club)\b`), placeKind{0.9, 8, 75, 7, 0, false, false}},
	{regexp.MustCompile(`\b(store|shopping|dealer)\b`), placeKind{0.6, 8, 100, 9, 23, false, false}},
	{regexp.MustCompile(`\b(worship|religious)\b`), placeKind{0.9, 8, 120, 4, 0, false, false}},
	{regexp.MustCompile(`\b(gym|fitness|sports?|swimming|golf|skat(e|ing)|recreation|recreational)\b`), placeKind{0.8, 30, 210, 5, 0, false, false}},
	{regexp.MustCompile(`\b(clinic|dental|medical|medicine|health|care|diagnostics|surgery|wellness)\b`), placeKind{0.6, 15, 150, 7, 22, false, false}},
	{regexp.MustCompile(`\b(beauty|laundry)\b`), placeKind{0.5, 15, 180, 8, 23, false, false}},
	{regexp.MustCompile(`\b(college|university|campus)\b`), placeKind{0.6, 30, 600, 6, 22, true, false}},
	{regexp.MustCompile(`\b(school|preschool|education|educational|learning|tutoring|library)\b`), placeKind{0.6, 20, 600, 6, 21, false, false}},
	{regexp.MustCompile(`\b(government|embassy|courthouse|police|civic|fire station|community and)\b`), placeKind{0.5, 10, 240, 7, 18, false, false}},
	{regexp.MustCompile(`\b(train station|transit|ferry|transportation|taxi)\b`), placeKind{0.4, 5, 60, 0, 0, false, false}},
	{regexp.MustCompile(`\bbank\b`), placeKind{0.5, 5, 60, 8, 18, false, false}},
	{regexp.MustCompile(`\b(automotive|vehicle)\b`), placeKind{0.4, 10, 240, 7, 21, false, false}},
	{regexp.MustCompile(`\b(service|office|supplier|manufacturer|wholesaler|law)\b`), placeKind{0.2, 20, 600, 7, 20, false, false}},
	{regexp.MustCompile(`\b(beach|park|zoo|stadium|marina|trail)\b`), placeKind{1, 20, 300, 5, 0, true, false}},
	{regexp.MustCompile(`\bhistoric site\b`), placeKind{0.4, 20, 300, 7, 23, false, false}},
	{regexp.MustCompile(`\b(amusement|aquarium|museum|gallery|theater|theatre|arts|art|event|cultural|monument|castle|fort|plaza|garden|playground|pier|arcade|gaming|fairgrounds|attraction|performing|center|lighthouse|farm|club)\b`), placeKind{1, 20, 300, 8, 0, false, false}},
}

var reOutside = regexp.MustCompile(`\b(beach|park|zoo|trail|marina|mountain|lake|river|island|forest|reserve)\b`)

var (
	kindUnknown = placeKind{0.25, 5, 600, 0, 0, false, false}
	kindOther   = placeKind{0.2, 10, 600, 7, 21, false, false}
	kindSeen    sync.Map // text -> placeKind
)

func kindOf(s string) placeKind {
	if s == "" {
		return kindUnknown
	}
	if k, ok := kindSeen.Load(s); ok {
		return k.(placeKind)
	}
	out := kindOther
	for _, k := range placeKinds {
		if k.re.MatchString(s) {
			out = k.placeKind
			break
		}
	}
	kindSeen.Store(s, out)
	return out
}

// one says whether a group of names of this kind close together is likely one place under several
// names: a mall, an airport or a mosque that many people added to the list.
func (k placeKind) one(kind string) bool { return k.big || strings.Contains(kind, "worship") }

var reNameEnd = regexp.MustCompile(`\s*[,(|،–—].*$|\s+-\s.*$`)

// plainName is a name to compare: small letters, no signs, no "the", and nothing after a comma.
func plainName(s string, whole bool) string {
	if !whole {
		s = cmp.Or(reNameEnd.ReplaceAllString(s, ""), s)
	}
	w := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return strings.Join(slices.DeleteFunc(w, func(x string) bool { return x == "the" }), " ")
}

// backing says for each name how much the others speak for it: "KFC Dubai Mall" and "Zara - The Dubai
// Mall" for "Dubai Mall". The list has many wrong kinds and points in it (an airport in a shop), and
// a landmark that is really there is named again and again.
func backing(names []tlName) []float64 {
	out := make([]float64, len(names))
	var plain []string
	kinds := map[string]int{}
	for _, v := range names {
		kinds[v.Kind]++
	}
	for i, v := range names {
		if !kindOf(v.Kind).one(v.Kind) {
			continue
		}
		if plain == nil {
			for _, x := range names {
				plain = append(plain, " "+plainName(x.Name, true)+" "+plainName(x.Other, true)+" ")
			}
		}
		said := 0
		if me := plainName(v.Name, false); len(me) >= 8 && strings.Contains(me, " ") {
			for j, x := range plain {
				if j != i && strings.Contains(x, " "+me+" ") {
					said++
				}
			}
		}
		out[i] = 0.3*float64(min(kinds[v.Kind]-1, 5)) + 0.6*float64(min(said, 10))
	}
	return out
}

// ---------- how likely ----------

// tlSpot is a stay whose place is looked for.
type tlSpot struct {
	lat, lon float64
	acc      float64   // how exact the phone was there, in metres; 0: not known
	from, to time.Time // in the time zone of the place; zero: not known
	nights   int       // spent at this spot
	settled  bool      // over more than two weeks: not a holiday
	away     bool      // on vacation (timeline_away.go)
}

func (s tlSpot) timed() bool { return !s.from.IsZero() && s.to.After(s.from) }

// nightHours are the hours of a stay between midnight and six, at most one night's.
func nightHours(from, to time.Time) float64 {
	best := 0.0
	for d := from; d.Before(to.AddDate(0, 0, 1)); d = d.AddDate(0, 0, 1) {
		a := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, d.Location())
		b := a.Add(6 * time.Hour)
		if a.Before(from) {
			a = from
		}
		if b.After(to) {
			b = to
		}
		best = max(best, b.Sub(a).Hours())
		if best >= 6 {
			break
		}
	}
	return best
}

func isNight(from, to time.Time) bool { return nightHours(from, to) >= 3 }

// fits says how well a stay's length and hours go with a kind of place, 0 to 1.
func (k placeKind) fits(from, to time.Time) float64 {
	p, m := 1.0, to.Sub(from).Minutes()
	if m > k.max {
		p = math.Pow(k.max/m, 1.5)
	} else if m < k.min {
		p = m / k.min
	}
	if k.from != k.to {
		shut, n := 0, 0
		step := max(10*time.Minute, to.Sub(from)/48)
		for t := from.Add(step / 2); t.Before(to); t = t.Add(step) {
			h := t.Hour()
			if open := h >= k.from && h < k.to || k.from > k.to && (h >= k.from || h < k.to); !open {
				shut++
			}
			n++
		}
		if n > 0 {
			p *= 1 - 0.9*float64(shut)/float64(n)
		}
	}
	return max(p, 0.02)
}

// likely is how likely it is that a stay was at a place; only good to compare it with others. said
// is how often you said that you were there, and back how much other names speak for it.
func (s tlSpot) likely(v tlName, said int, back float64) float64 {
	k := kindOf(v.Kind)
	off := math.Hypot(tlMapOff, min(max(cmp.Or(s.acc, 20), 10), 75))
	w := k.weight * (1 + back)
	if k.big && reOutside.MatchString(v.Kind) {
		off *= 3 // a park or a beach has few names in it to back it up
	} else if k.big {
		if back < 1 && said == 0 { // nothing around it says so
			if v.Metres > namesReach {
				return 0
			}
			w /= 2
		} else {
			off *= 1 + 2*min(max(back, float64(said))/4, 1) // the more is named after it, the bigger it is
		}
	}
	if v.From != "" { // it's in your own map app
		w = max(2*w, 1.5)
	}
	if said > 0 {
		w = max(w, 1) * float64(1+4*min(said, 5))
	}
	p := w * math.Exp(-float64(v.Metres*v.Metres)/(2*off*off))
	if s.timed() {
		p *= k.fits(s.from, s.to)
	}
	night := s.timed() && isNight(s.from, s.to)
	switch {
	case said > 0:
	case !k.night && (s.nights >= 3 || night):
		p *= 0.02 // where people sleep, the shop downstairs isn't where they are
	case k.night && k.weight <= 1 && s.timed() && !night && s.to.Sub(s.from) > 3*time.Hour:
		p *= 0.2 // a long day in a hotel, without a night
	}
	return p
}

// rank puts names in order, the likeliest first, and says whether the first will do as a stay's name.
func (s tlSpot) rank(names []tlName, said map[string]int, most int) ([]tlName, bool) {
	type one struct {
		tlName
		p float64
	}
	best := map[string]int{}
	var all []one
	back := backing(names)
	for i, v := range names {
		k := strings.ToLower(v.Name)
		x := one{v, s.likely(v, said[k], back[i])}
		if i, ok := best[k]; !ok {
			best[k] = len(all)
			all = append(all, x)
		} else if x.p > all[i].p {
			all[i] = x
		}
	}
	slices.SortStableFunc(all, func(a, b one) int { return cmp.Or(cmp.Compare(b.p, a.p), cmp.Compare(a.Metres, b.Metres)) })
	// The likeliest of a group that is one place stands for the group: the others neither take from
	// it nor fill the list.
	out, group, sum := []tlName{}, map[string]int{}, tlNoneWeight
	shown := []float64{}
	for _, x := range all {
		if k := kindOf(x.Kind); k.one(x.Kind) && said[strings.ToLower(x.Name)] == 0 {
			if group[x.Kind]++; group[x.Kind] > 2 {
				continue
			}
			if group[x.Kind] == 1 {
				sum += x.p
			}
		} else {
			sum += x.p
		}
		if len(out) < most && x.p > 0 {
			out, shown = append(out, x.tlName), append(shown, x.p)
		}
	}
	for i, p := range shown {
		out[i].Sure = int(math.Round(100 * p / sum))
	}
	return out, len(all) > 0 && all[0].p >= tlLeast
}

// around are the public names a stay may be at: the ones close by, and big places from further off.
func (n *placeNames) around(lat, lon float64) []tlName {
	return slices.DeleteFunc(n.within(lat, lon, tlFarReach), func(v tlName) bool { return v.Metres > namesReach && !kindOf(v.Kind).big })
}

// namesLocked are the names for a stay with everything that's known here: the public ones, those of
// your map app and your own answers.
func (t *Timeline) namesLocked(s tlSpot, most int) ([]tlName, bool) {
	names := t.names.around(s.lat, s.lon)
	for _, h := range t.hints {
		if d := tlDist(s.lat, s.lon, h.Lat, h.Lon); d <= namesReach {
			names = append(names, tlName{Name: h.Name, Lat: h.Lat, Lon: h.Lon, Metres: int(math.Round(d)), From: cmp.Or(h.From, "your phone")})
		}
	}
	// What you said here before. The phone's idea of where a place is can be off by the same bit
	// every time, so the nearest of those stays counts as well as the place's point on the map.
	said, none, home := map[string]int{}, 0, false
	mine := map[string]tlName{}
	for _, a := range t.answers {
		d := int(math.Round(tlDist(s.lat, s.lon, a.Lat, a.Lon)))
		k := strings.ToLower(a.Name)
		home = home || k == strings.ToLower(tlHomeName)
		if d > int(tlFarReach) {
			continue
		}
		if a.None {
			if d <= 75 {
				none++
			}
			continue
		}
		v := tlName{Name: a.Name, Kind: a.Kind, Lat: cmp.Or(a.PLat, a.Lat), Lon: cmp.Or(a.PLon, a.Lon), Metres: d}
		if d > int(namesReach) && !kindOf(a.Kind).big {
			continue
		}
		said[k]++
		if old, ok := mine[k]; !ok || d < old.Metres {
			mine[k] = v
		}
	}
	for i, v := range names {
		if m, ok := mine[strings.ToLower(v.Name)]; ok {
			names[i].Metres = min(v.Metres, m.Metres)
		}
	}
	for _, v := range mine {
		names = append(names, v)
	}
	for _, p := range t.places {
		home = home || strings.EqualFold(p.Name, tlHomeName)
	}
	list, ok := s.rank(names, said, most)
	if s.away && s.nights >= 1 && (len(list) == 0 || !ok) { // a rented flat, a friend's house
		list = append([]tlName{{Name: tlStayedName, Kind: tlStayedKind, Lat: s.lat, Lon: s.lon, Sure: 60}}, list...)
		return list[:min(len(list), most)], none == 0
	}
	// A spot where you sleep again and again, with no better name.
	if s.nights >= 3 && !home && !s.away && (len(list) == 0 || !ok || s.settled && said[strings.ToLower(list[0].Name)] == 0) {
		list = append([]tlName{{Name: tlHomeName, Kind: tlNightKind, Lat: s.lat, Lon: s.lon, Sure: map[bool]int{true: 80, false: 50}[s.settled]}}, list...)
		return list[:min(len(list), most)], none == 0
	}
	best := 0
	if len(list) > 0 {
		best = said[strings.ToLower(list[0].Name)]
	}
	return list, ok && none <= best
}

// ---------- what a stay is called ----------

func inZone(ms int64, loc *time.Location) time.Time { return time.UnixMilli(ms).In(loc) }

// staysAroundLocked are the stays some days before and after a time, whole ones.
func (t *Timeline) staysAroundLocked(from, to time.Time, days int) []tlStay {
	a, b := from.UTC().AddDate(0, 0, -days).Format(time.DateOnly), to.UTC().AddDate(0, 0, days).Format(time.DateOnly)
	return t.staysLocked(slices.DeleteFunc(t.dates(), func(d string) bool { return d < a || d > b }))
}

// nameStayLocked gives a stay without a saved place its name: yours, or the likeliest one. whole are
// the stays around it, as a day's stay may be the end of one that began the evening before.
func (t *Timeline) nameStayLocked(s *tlStay, whole []tlStay, loc *time.Location) {
	radius := t.settings().radius()
	from, to := s.Start, s.End
	for _, w := range whole {
		if w.Start <= s.End && w.End >= s.Start && tlDist(w.Lat, w.Lon, s.Lat, s.Lon) <= radius {
			from, to = min(from, w.Start), max(to, w.End)
		}
	}
	if a := t.answerLocked(from, to, s.Lat, s.Lon); a != nil {
		s.Named = &tlNamed{Name: a.Name, Kind: a.Kind, None: a.None}
		return
	}
	spot := tlSpot{lat: s.Lat, lon: s.Lon, acc: s.Acc, from: inZone(from, loc), to: inZone(to, loc)}
	spot.sleepsAt(whole, radius, loc)
	mid := from + (to-from)/2
	spot.away = t.awayAtLocked(mid, mid+1) != nil
	list, ok := t.namesLocked(spot, 3)
	s.Guess = list
	if ok && (spot.away || !t.settings().NoAuto) {
		s.Named = &tlNamed{Name: list[0].Name, Kind: list[0].Kind, Auto: true, Sure: list[0].Sure}
	}
}

// sleepsAt counts the nights spent at a spot.
func (s *tlSpot) sleepsAt(stays []tlStay, radius float64, loc *time.Location) {
	var first, last int64
	for _, w := range stays {
		if tlDist(w.Lat, w.Lon, s.lat, s.lon) > radius || !isNight(inZone(w.Start, loc), inZone(w.End, loc)) {
			continue
		}
		s.nights += max(1, int(time.Duration(w.End-w.Start)*time.Millisecond/(24*time.Hour)))
		if first == 0 {
			first = w.Start
		}
		last = w.End
	}
	s.settled = time.Duration(last-first)*time.Millisecond > 15*24*time.Hour
}

// ---------- answers ----------

func (t *Timeline) answersFile() string { return filepath.Join(t.dir, "answers.json") }

// answerLocked is what you said about the stay between two moments. What you said on the page goes
// before the phone, then the latest.
func (t *Timeline) answerLocked(from, to int64, lat, lon float64) *tlAnswer {
	i, _ := slices.BinarySearchFunc(t.answers, from, func(a tlAnswer, at int64) int { return cmp.Compare(a.At, at) })
	var best *tlAnswer
	for ; i < len(t.answers) && t.answers[i].At <= to; i++ {
		a := &t.answers[i]
		if tlDist(lat, lon, a.Lat, a.Lon) > 3*t.settings().radius() {
			continue
		}
		if best == nil || best.Phone && !a.Phone || best.Phone == a.Phone && a.Set >= best.Set {
			best = a
		}
	}
	return best
}

func checkAnswer(a tlAnswer, now time.Time) (tlAnswer, error) {
	a.Name, a.Kind = placeText(a.Name, 100), placeText(a.Kind, 40)
	bad := func(lat, lon float64) bool {
		return math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180
	}
	switch {
	case bad(a.Lat, a.Lon) || bad(a.PLat, a.PLon):
		return a, errors.New("that's not a place on Earth")
	case a.At <= 0 || a.At > now.Add(10*time.Minute).UnixMilli():
		return a, errors.New("that's not a time you've been anywhere")
	case a.None:
		a.Name, a.Kind, a.PLat, a.PLon = "", "", 0, 0
	case a.Name == "":
		return a, errors.New("give the place a name")
	}
	if a.PLat != 0 || a.PLon != 0 {
		if tlDist(a.Lat, a.Lon, a.PLat, a.PLon) > 2000 { // not where the phone was: only the name counts
			a.PLat, a.PLon = 0, 0
		}
	}
	a.Lat, a.Lon, a.PLat, a.PLon = round6(a.Lat), round6(a.Lon), round6(a.PLat), round6(a.PLon)
	return a, nil
}

func (t *Timeline) saveAnswersLocked() error {
	t.cache = map[string]*tlDay{}
	if len(t.answers) == 0 {
		if err := os.Remove(t.answersFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeFileAtomic(t.answersFile(), mustJSON(map[string]any{"answers": t.answers}), 0o600)
}

// answer keeps what you said, in place of what was said before in the same way about the same stay.
func (t *Timeline) answer(a tlAnswer, from, to int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.answers = slices.DeleteFunc(t.answers, func(x tlAnswer) bool {
		return x.At == a.At && x.Phone == a.Phone || !a.Phone && x.At >= from && x.At <= to
	})
	i, _ := slices.BinarySearchFunc(t.answers, a.At, func(x tlAnswer, at int64) int { return cmp.Compare(x.At, at) })
	t.answers = slices.Insert(t.answers, i, a)
	if n := len(t.answers); n > tlMaxAnswers {
		t.answers = slices.Clone(t.answers[n-tlMaxAnswers:])
	}
	return t.saveAnswersLocked()
}

// dropAnswersLocked forgets what was said about the time in [from, to).
func (t *Timeline) dropAnswersLocked(from, to int64) error {
	n := len(t.answers)
	t.answers = slices.DeleteFunc(t.answers, func(x tlAnswer) bool { return x.At >= from && x.At < to })
	if len(t.answers) == n {
		return nil
	}
	return t.saveAnswersLocked()
}

func (t *Timeline) loadAnswers() []tlAnswer {
	var in struct {
		Answers []tlAnswer `json:"answers"`
	}
	if b, err := os.ReadFile(t.answersFile()); err == nil {
		if err := json.Unmarshal(b, &in); err != nil {
			L.Errorf("timeline", "can't read answers.json: %v", err)
		}
	}
	slices.SortStableFunc(in.Answers, func(a, b tlAnswer) int { return cmp.Compare(a.At, b.At) })
	return in.Answers
}

func (t *Timeline) askRoutes(mux *http.ServeMux, api func(func(http.ResponseWriter, *http.Request, *Session)) http.HandlerFunc) {
	// What may be at a point: public names only, whoever asks. The phone asks this, and its token
	// must not tell anybody where you go.
	mux.HandleFunc("POST /api/timeline/near", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Lat, Lon, Acc float64
			From, To      int64
			TZ            string
		}
		if readJSON(r, &in) != nil || math.Abs(in.Lat) > 90 || math.Abs(in.Lon) > 180 || in.Acc < 0 {
			jsonErr(w, 400, errors.New("that's not a place on Earth"))
			return
		}
		if cmp.Or(t.h.main, t.h).logins.limited("near:"+s.ID, tlNearAsks) {
			jsonErr(w, http.StatusTooManyRequests, errors.New("too many questions: wait a few minutes"))
			return
		}
		if t.awayOn() { // nobody is asked on vacation
			writeJSON(w, 200, map[string]any{"names": []tlName{}, "likely": false, "away": true})
			return
		}
		spot := tlSpot{lat: in.Lat, lon: in.Lon, acc: in.Acc}
		if in.From > 0 && in.To > in.From && in.To-in.From < (30*24*time.Hour).Milliseconds() {
			spot.from, spot.to = inZone(in.From, tlZone(in.TZ)), inZone(in.To, tlZone(in.TZ))
		}
		names, ok := spot.rank(t.names.around(in.Lat, in.Lon), nil, 6)
		writeJSON(w, 200, map[string]any{"names": names, "likely": ok, "away": false})
	}))
	// What you said about a stay. From the phone it only fills in: the page's answers go before it.
	mux.HandleFunc("POST /api/timeline/answers", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			tlAnswer
			From, To int64
		}
		if err := readJSON(r, &in); err != nil {
			jsonErr(w, 400, errors.New("that's not an answer"))
			return
		}
		now := time.Now()
		if !s.App && in.From > 0 && in.To >= in.From {
			in.At = in.From + (in.To-in.From)/2
		}
		a, err := checkAnswer(in.tlAnswer, now)
		if err != nil {
			jsonErr(w, 400, err)
			return
		}
		if a.Phone, a.Set = s.App, now.UnixMilli(); a.Phone && a.At < now.Add(-tlAppBack).UnixMilli() {
			jsonErr(w, 400, errors.New("that was too long ago to answer on the phone"))
			return
		}
		if err := t.answer(a, in.From, in.To); err != nil {
			L.Errorf("timeline", "saving an answer: %v", err)
			jsonErr(w, 500, errors.New("the hub couldn't save the answer"))
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
	// Back to the name the hub works out.
	mux.HandleFunc("DELETE /api/timeline/answers", api(func(w http.ResponseWriter, r *http.Request, _ *Session) {
		from, e1 := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		to, e2 := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
		if e1 != nil || e2 != nil {
			jsonErr(w, 400, errors.New("which stay?"))
			return
		}
		t.mu.Lock()
		err := t.dropAnswersLocked(from, to+1)
		t.mu.Unlock()
		if err != nil {
			jsonErr(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))
}
