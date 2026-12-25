package main

// What the user means when they write about movies and shows: lists they paste, one title in many
// ways of writing it, and plain requests that need no model.

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// ---- reading what the user asked for ----

// arrWant is one title the user asked for.
type arrWant struct {
	Title string
	Year  int
	Full  string // with a last number that may be a year or part of the title: Blade Runner 2049
	Kind  string // movie | show | "" (not said)
	Term  string // a lookup by id, from an IMDb, TMDB or TVDB link
	Raw   string // as it was written
}

var (
	reArrBullet  = regexp.MustCompile(`^(?:[-*•·–—>▪◦]+\s*|\[[ xX✓]?\]\s*|\(?\d{1,3}[.)\]:]\s+|#\d{1,3}\s+|\d{1,3}\s+[-–—]\s+)+`)
	reArrYear    = regexp.MustCompile(`\s*[\(\[]\s*((?:19|20)\d{2})(?:\s*[-–—]\s*(?:(?:19|20)\d{2}|present|now)?)?\s*[\)\]]`)
	reArrEndYear = regexp.MustCompile(`^(.+?)[\s,:|–—-]+((?:19|20)\d{2})$`)
	reArrShow    = regexp.MustCompile(`(?i)[\s,:|–—-]*(?:[\(\[]\s*(?:tv|tv ?-?(?:show|series)|series|show|mini-?series)\s*[\)\]]|\b(?:seasons?|s)\s?\d{1,2}(?:\s*(?:[-–—,&]|to|and)\s*(?:seasons?|s)?\s?\d{1,2})*|\bcomplete series)\s*$`)
	reArrMovie   = regexp.MustCompile(`(?i)\s*[\(\[]\s*(?:movie|film)\s*[\)\]]\s*$`)
	reArrQuality = regexp.MustCompile(`(?i)[\s,:|–—-]*[\(\[]?\b(?:2160p|1080p|720p|480p|4k|uhd|blu-?ray|web-?dl|remux|hdr|x26[45]|hevc)\b.*$`)
	reArrRating  = regexp.MustCompile(`[\s,:|–—-]*[\(\[]?\d{1,2}(?:\.\d)?\s*/\s*10[\)\]]?\s*$|\s*[★⭐✓✔]+\s*$`)
	reArrImdb    = regexp.MustCompile(`\btt\d{7,9}\b`)
	reArrTmdb    = regexp.MustCompile(`themoviedb\.org/(movie|tv)/(\d+)`)
	reArrTvdb    = regexp.MustCompile(`thetvdb\.com/\S*[?&]id=(\d+)`)
	reArrAsk     = regexp.MustCompile(`(?i)^\W*(?:(?:hi|hey|hello|please|pls|can|could|would|will|you|i|want|need|to|d|like|lets|let's|go|and|ahead|just|also|now)\W+)*(?:add|download|get|grab|fetch|put|queue|find|request|import)\b`)
	reArrThings  = regexp.MustCompile(`(?i)\b(?:movies?|films?|shows?|series|titles?|these|those|this|following|list|below|arrdeck|radarr|sonarr|library|them|all)\b`)
	reArrMovies  = regexp.MustCompile(`(?i)\b(?:movies?|films?|radarr)\b`)
	reArrShows   = regexp.MustCompile(`(?i)\b(?:shows?|series|seasons?|tv|sonarr|anime)\b`)
	reArrHead    = regexp.MustCompile(`(?i)^\W*(?:my |the )?(?:movies?|films?|(?:tv )?shows?|(?:tv )?series|tv|anime)(?: list| to add| to watch)?\W*$`)
	reArrBye     = regexp.MustCompile(`(?i)^\W*(?:thanks|thank you|thx|please|ty|cheers)\W*$`)
	reArrStamp   = regexp.MustCompile(`\d{1,2}:\d{2}:\d{2}`)
)

func arrKindOf(s string) string {
	m, t := reArrMovies.MatchString(s), reArrShows.MatchString(s)
	switch {
	case m && !t:
		return "movie"
	case t && !m:
		return "show"
	}
	return ""
}

// arrWantOf reads one title as people write them: with bullets, years, seasons, qualities, ratings
// or a link. It reports false when there's no title in it.
func arrWantOf(s, kind string) (arrWant, bool) {
	w := arrWant{Kind: kind, Raw: s}
	s = strings.TrimSpace(strings.ReplaceAll(s, "\u00a0", " "))
	if m := reArrTmdb.FindStringSubmatch(s); m != nil {
		w.Term, w.Kind = "tmdb:"+m[2], map[string]string{"movie": "movie", "tv": "show"}[m[1]]
	} else if m := reArrTvdb.FindStringSubmatch(s); m != nil {
		w.Term, w.Kind = "tvdb:"+m[1], "show"
	} else if id := reArrImdb.FindString(s); id != "" {
		w.Term = "imdb:" + id
	}
	if i := strings.Index(s, "http"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if a, _, ok := strings.Cut(s, "\t"); ok && strings.TrimSpace(a) != "" { // copied from a table: title, then the rest
		if y := regexp.MustCompile(`\b(?:19|20)\d{2}\b`).FindString(s[len(a):]); y != "" {
			w.Year, _ = strconv.Atoi(y)
		}
		s = a
	}
	s = strings.TrimSpace(reArrBullet.ReplaceAllString(s, ""))
	s = strings.Trim(s, "\"“”*_` ")
	s = reArrRating.ReplaceAllString(s, "")
	s = reArrQuality.ReplaceAllString(s, "")
	for range 2 { // "Severance (2022) season 2" and "Severance S02 (2022)"
		if m := reArrYear.FindStringSubmatchIndex(s); m != nil && m[0] > 0 {
			w.Year, _ = strconv.Atoi(s[m[2]:m[3]])
			s = strings.TrimSpace(s[:m[0]] + s[m[1]:])
		}
		if t := reArrShow.ReplaceAllString(s, ""); t != s && strings.TrimSpace(t) != "" {
			s, w.Kind = t, "show"
		}
		if t := reArrMovie.ReplaceAllString(s, ""); t != s && strings.TrimSpace(t) != "" {
			s, w.Kind = t, "movie"
		}
	}
	s = strings.TrimSpace(strings.TrimRight(s, " ,;:|–—-"))
	w.Title, w.Full = s, s
	if m := reArrEndYear.FindStringSubmatch(s); m != nil && w.Year == 0 {
		w.Title = strings.TrimSpace(m[1])
		w.Year, _ = strconv.Atoi(m[2])
	}
	if len([]rune(s)) > 120 {
		return w, false
	}
	return w, w.Term != "" || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// arrList reads a list from a message, one title a line. It's empty for a message that isn't one.
func arrList(msg string) []arrWant {
	var out []arrWant
	lines := []string{}
	for _, l := range strings.Split(strings.ReplaceAll(msg, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) < 2 || reArrStamp.MatchString(msg) { // times: lines from a log
		return nil
	}
	kind := ""
	for i, l := range lines {
		bullet := reArrBullet.MatchString(l)
		switch {
		case !bullet && strings.HasSuffix(l, ":"), !bullet && reArrHead.MatchString(l),
			!bullet && (i == 0 || i == len(lines)-1) && reArrAsk.MatchString(l) && reArrThings.MatchString(l):
			kind = arrKindOf(l)
			// "Add these: Dune, Arrival" as a first line has titles too
			if _, rest, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(rest) != "" && !strings.Contains(l, "://") && i == 0 {
				out = append(out, arrInline(rest, kind)...)
			}
			continue
		case reArrBye.MatchString(l):
			continue
		}
		if w, ok := arrWantOf(l, kind); ok {
			out = append(out, w)
		}
	}
	if len(out) < 2 {
		return nil
	}
	for i := range out { // "…can you add these movies?" below the list
		if out[i].Kind == "" && reArrAsk.MatchString(lines[len(lines)-1]) {
			out[i].Kind = kind
		}
	}
	return out
}

var (
	reArrAdd = regexp.MustCompile(`(?i)^(add|download|get|grab|fetch|put|queue)\s+(?:me\s+)?(.+)$`)
	// "… to my movies", "… in Radarr"
	reArrPlace = regexp.MustCompile(`(?i)\s+(?:to|on|in|into|with|using|from|via|through)\s+(?:my\s+|the\s+)?(?:movies?|films?|(?:tv\s+)?shows?|(?:tv\s+)?series|tv|media|library|collection|radarr|sonarr|arrdeck|watch ?list)(?:\s+(?:list|library|folder|collection))?$`)
	// "the movie …", "these shows: …"
	reArrLead = regexp.MustCompile(`(?i)^(?:(?:the|these|this|those|a|an|some|my|following|new)\s+)*(movies?\s+and\s+(?:tv\s+)?shows?|(?:tv\s+)?shows?\s+and\s+movies?|movies?|films?|tv[ -]?shows?|tv[ -]?series|shows?|series|anime|titles?)(?:\s+(?:called|named))?\s*[:\s]\s*(.+)$`)
	// not a title, or one only the model can guess
	reArrVague = regexp.MustCompile(`(?i)^(?:(?:the|all|my|a|an|any|latest|new|recent|hub|server)\s+)*(?:logs?|errors?|backups?|updates?|models?|files?|containers?|dockers?|users?|vms?|disks?|space|reports?|bundle|notes?|reminders?|events?|plugins?|apps?|status|info|folders?|shares?|that|this|it|them|those|these|some|something|any|anything|another|other|more|every|both|best|top|good|movies?|films?|shows?|series|list|enough|one|\d+ (?:movies?|films?|shows?|series|more))\b`)
	reArrHave  = regexp.MustCompile(`(?i)^(?:do|did|have) i\s+(?:already\s+|still\s+)?(?:have|has|got|own|download(?:ed)?|add(?:ed)?)\s+(.+?)(?:\s+(?:already|yet|downloaded|(?:in|on) (?:my|the) (?:library|server|collection)))*$`)
	reArrDo    = []struct {
		re  *regexp.Regexp
		act string
	}{
		{regexp.MustCompile(`(?i)^(?:re-?)?search\s+(?:again\s+)?(?:for\s+)?(.+?)(?:\s+again)?$`), "search"},
		{regexp.MustCompile(`(?i)^(?:stop following|stop monitoring|unfollow|unmonitor)\s+(.+)$`), "unfollow"},
		{regexp.MustCompile(`(?i)^(?:start following|start monitoring|follow|monitor)\s+(.+)$`), "follow"},
		{regexp.MustCompile(`(?i)^(?:remove|delete)\s+(.+)$`), "remove"},
	}
	reArrNow  = regexp.MustCompile(`(?i)^(?:what(?:'?s| is| are)(?: currently| still)?|is anything|anything|show me what(?:'?s| is)|how(?:'?s| is| are) (?:my|the))\s+(?:downloading|downloads?)\b(?:\s+(?:right now|now|at the moment|currently|doing|going))*$`)
	reArrSoon = regexp.MustCompile(`(?i)^(?:what(?:'?s| is)|which (?:movies|shows|episodes)(?: are| come)?|what (?:movies|shows|episodes)(?: are| come)?)\s+(?:coming(?: out| up)?|coming soon|out|airing|releasing|upcoming)(?:\s+(?:this week|soon|next|in the next (?:7 |few )?days))?$`)
)

// arrQuick recognises plain requests about movies and shows, so the hub starts on them at once,
// without the model: a pasted list, "add Dune (2021) and Arrival", "do I have Heat?". It only
// takes what it's sure about; the model gets the rest.
func arrQuick(ctx context.Context, h *Hub, msg string) *aiQuick {
	if len(arrList(msg)) > 1 {
		lines := strings.Split(strings.TrimSpace(msg), "\n")
		for _, l := range []string{lines[0], lines[len(lines)-1]} {
			if len(l) < 200 && reArrAsk.MatchString(l) && reArrThings.MatchString(l) && !strings.Contains(strings.ToLower(l), "remove") {
				return &aiQuick{Tool: "add_titles", Args: aiArgs{}}
			}
		}
		return nil
	}
	msg = strings.TrimSpace(msg)
	if len(msg) > 400 || strings.Contains(msg, "\n") {
		return nil
	}
	msg = aiPlain(msg)
	switch {
	case reArrNow.MatchString(msg):
		return &aiQuick{Tool: "download_progress", Args: aiArgs{"what": "downloading"}, Final: true}
	case reArrSoon.MatchString(msg):
		return &aiQuick{Tool: "download_progress", Args: aiArgs{"what": "upcoming"}, Final: true}
	}
	if m := reArrAdd.FindStringSubmatch(msg); m != nil {
		t := reAiThanks.ReplaceAllString(reArrPlace.ReplaceAllString(m[2], ""), "")
		sure := t != m[2]
		if l := reArrLead.FindStringSubmatch(t); l != nil && !strings.Contains(strings.ToLower(l[1]), " and ") {
			t, sure = l[2], true
		} else if l != nil && strings.Contains(t, ":") {
			t, sure = l[2], true
		}
		if v := strings.ToLower(m[1]); v == "add" || v == "download" {
			sure = true
		}
		if sure && !reArrVague.MatchString(t) && len(strings.Fields(t)) <= 60 {
			return &aiQuick{Tool: "add_titles", Args: aiArgs{"titles": []any{t}}}
		}
		return nil
	}
	// These need the title to be in the library, so it's certain what's meant.
	known := func(t string) bool {
		if reArrVague.MatchString(t) {
			return false
		}
		ts, _, err := h.arrInLibrary(ctx, t, msg)
		w, _ := arrWantOf(t, "")
		return err == nil && len(ts) == 1 && (ts[0].called(w.Title) || ts[0].called(w.Full))
	}
	strip := func(t string) string {
		t = reArrPlace.ReplaceAllString(t, "")
		if l := reArrLead.FindStringSubmatch(t); l != nil {
			t = l[2]
		}
		return strings.TrimRight(t, "?!. ")
	}
	if m := reArrHave.FindStringSubmatch(strings.TrimRight(msg, "?!. ")); m != nil {
		if t := strip(m[1]); known(t) {
			return &aiQuick{Tool: "find_in_library", Args: aiArgs{"title": t}, Final: true}
		}
		return nil
	}
	for _, d := range reArrDo {
		if m := d.re.FindStringSubmatch(msg); m != nil {
			if t := strip(m[1]); known(t) {
				return &aiQuick{Tool: "title_action", Args: aiArgs{"title": t, "action": d.act}, Final: true}
			}
		}
	}
	return nil
}

// arrInline splits titles written in one line. A comma can be part of a title, so this is only
// for when the model didn't give the titles.
func arrInline(s, kind string) []arrWant {
	var out []arrWant
	for _, p := range regexp.MustCompile(`\s*[,;]\s*(?:and\s+)?`).Split(s, -1) {
		if w, ok := arrWantOf(p, kind); ok {
			out = append(out, w)
		}
	}
	return out
}

// arrWanted is what the user wants added: the list in their message, else the titles the model
// took from it, else a list a little earlier in the conversation. said reports that every title
// comes from the user's own words, and isn't the model's idea.
func arrWanted(a aiArgs, msgs []string) (ws []arrWant, said bool) {
	last := ""
	if len(msgs) > 0 {
		last = msgs[0]
	}
	said = true
	rest := arrNorm(last) // without the titles: "The Truman Show" isn't a request for a show
	ws = arrList(last)
	if len(ws) > 0 {
		rest = "" // its own headings say what's what
	} else {
		for _, t := range a.list("titles") {
			if m := reArrAsk.FindString(t); m != "" && m != t { // the model passed on the whole sentence
				t = t[len(m):]
			}
			w, ok := arrWantOf(t, "")
			if !ok {
				continue
			}
			rest = strings.ReplaceAll(rest, arrNorm(w.Title), " ")
			if y, err := strconv.Atoi(w.Full); err == nil && len(w.Full) == 4 && len(ws) > 0 && ws[len(ws)-1].Year == 0 &&
				strings.Contains(arrSquash(last), arrSquash(ws[len(ws)-1].Title)+w.Full) { // "Heat", "1995": one title in two parts
				ws[len(ws)-1].Year = y
				continue
			}
			ws = append(ws, w)
			said = said && (w.Term != "" || strings.Contains(arrSquash(last), arrSquash(w.Title)))
		}
	}
	for _, m := range msgs[min(1, len(msgs)):] {
		if len(ws) == 0 {
			ws = arrList(m)
		}
	}
	if len(ws) == 0 {
		if before, after, ok := strings.Cut(last, ":"); ok {
			rest, ws = before, arrInline(after, "")
		}
	}
	seen, kind := map[string]bool{}, arrKindOf(rest)
	out := ws[:0]
	for _, w := range ws {
		if w.Kind == "" {
			w.Kind = kind
		}
		k := w.Term + "|" + arrNorm(w.Full) + "|" + strconv.Itoa(w.Year) + "|" + w.Kind
		if !seen[k] {
			seen[k] = true
			out = append(out, w)
		}
	}
	return out, said
}

func (a aiArgs) list(k string) []string {
	switch v := a[k].(type) {
	case []any:
		var out []string
		for _, x := range v {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if s := strings.TrimSpace(v); strings.HasPrefix(s, "[") {
			var out []string
			if json.Unmarshal([]byte(s), &out) == nil {
				return out
			}
		}
		return strings.FieldsFunc(v, func(r rune) bool { return r == '\n' || r == ';' })
	}
	return nil
}

var arrFold = strings.NewReplacer("à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "æ", "ae", "ç", "c", "è", "e", "é", "e", "ê", "e", "ë", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ñ", "n", "ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "œ", "oe", "ù", "u", "ú", "u", "û", "u", "ü", "u",
	"ý", "y", "ÿ", "y", "ß", "ss", "ō", "o", "ū", "u", "š", "s", "ž", "z", "č", "c", "ł", "l", "·", "", "'", "", "’", "", "&", " and ")

// arrNorm makes two ways of writing a title the same: case, accents, punctuation, a leading "the".
func arrNorm(s string) string {
	f := strings.FieldsFunc(arrFold.Replace(strings.ToLower(s)), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(f) > 1 && (f[0] == "the" || f[0] == "a" || f[0] == "an") {
		f = f[1:]
	}
	return strings.Join(f, " ")
}

func arrSquash(s string) string { return strings.ReplaceAll(arrNorm(s), " ", "") }

func (t *arrTitle) called(s string) bool {
	n := arrSquash(s)
	if n == "" {
		return false
	}
	if arrSquash(t.Title) == n || arrSquash(t.OriginalTitle) == n {
		return true
	}
	if reArrYear.MatchString(t.Title) && arrSquash(reArrYear.ReplaceAllString(t.Title, "")) == n { // Sonarr's "Shogun (2024)"
		return true
	}
	return slices.ContainsFunc(t.AlternateTitles, func(x struct{ Title string }) bool { return arrSquash(x.Title) == n })
}
