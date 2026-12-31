package main

// Finding the one-time code in a message: a text message, a notification, an email's subject and
// first lines. The phone app has the same thing in Java (Otp.java in elremeithi/shelf); both are
// tested with otp_cases.json, so change them together.
//
// Every number and letter-and-digit word that could be a code gets points for how it looks, for how
// close it stands to a word that means "code" (in some 30 languages), and for what surrounds it; and
// loses points for being a price, a card, an order, a phone number, a year. The best one counts, if
// it has enough. Nothing of a message is kept.

import (
	_ "embed"
	"slices"
	"strings"
	"sync"
)

// The words, in some 30 languages; what each list is for stands in the file.
//
//go:embed otp_words.txt
var otpWordList string

type otpPhrase struct {
	p          []rune
	start, end bool // a word has to start, or end, there
}

// otpSet is one of the lists above, by the first letter of the phrases.
type otpSet map[rune][]otpPhrase

func otpWords(list string) otpSet {
	s := otpSet{}
	for w := range strings.SplitSeq(list, "|") {
		w = strings.TrimSpace(w)
		body := strings.Trim(w, "*")
		if body == "" {
			continue
		}
		r := otpFold(body)
		if len(r) == 0 {
			continue
		}
		free := otpNoSpaces(r[0]) || r[0] >= 0x590 && r[0] < 0x700 && len(r) > 3 // the Arabic and Hebrew "the", "and", "for" are part of the word
		s[r[0]] = append(s[r[0]], otpPhrase{r, !free && !strings.HasPrefix(w, "*") && otpLetter(r[0]), !otpNoSpaces(r[len(r)-1]) && !strings.HasSuffix(w, "*") && otpLetter(r[len(r)-1])})
	}
	return s
}

// at says how long the longest phrase of the list is that stands at i, 0 for none.
func (s otpSet) at(t []rune, i int) int {
	best := 0
	for _, p := range s[t[i]] {
		n := len(p.p)
		if n <= best || i+n > len(t) || p.start && i > 0 && otpWordy(t[i-1]) || p.end && i+n < len(t) && otpWordy(t[i+n]) {
			continue
		}
		same := true
		for k := 1; k < n; k++ {
			if t[i+k] != p.p[k] {
				same = false
				break
			}
		}
		if same {
			best = n
		}
	}
	return best
}

type otpWordSets struct{ strong, weak, other, around, use, to, not, fill, unit, promo, prize, caps otpSet }

var otpLists = sync.OnceValue(func() (l otpWordSets) {
	lists, name := map[string][]string{}, ""
	for line := range strings.Lines(otpWordList) {
		if line = strings.TrimSpace(line); line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			name = strings.Trim(line, "[]")
			continue
		}
		lists[name] = append(lists[name], line)
	}
	of := func(name string) otpSet { return otpWords(strings.Join(lists[name], "|")) }
	return otpWordSets{of("strong"), of("weak"), of("other"), of("around"), of("use"), of("to"), of("not"), of("fill"), of("unit"), of("promo"), of("prize"), of("caps")}
})

// ---------- the text, made even ----------

var otpFoldMap = sync.OnceValue(func() map[rune]rune {
	m := map[rune]rune{}
	pairs := []string{
		"aàáâãäåāăąạảấầẩẫậắằẳẵặ", "cçćčĉċ", "dďđ", "eèéêëēĕėęěẹẻẽếềểễệəɛ", "gĝğġģ", "hĥħ", "iìíîïĩīĭįıịỉ", "jĵ", "kķ", "lĺļľł",
		"nñńņň", "oòóôõöøōŏőọỏốồổỗộớờởỡợơ", "rŕŗř", "sśŝşšș", "tţťț", "uùúûüũūŭůűųụủứừửữựư", "wŵ", "yýÿŷỳỵỷỹ", "zźżž",
		"αά", "εέ", "ηή", "ιίϊΐ", "οό", "υύϋΰ", "ωώ", "σς", "её", "иїі", "гґ", "уў",
		"اآأإٱ", "يىیئ", "هةہۃ", "كک", "وؤ",
	}
	for _, p := range pairs {
		r := []rune(p)
		for _, c := range r[1:] {
			m[c] = r[0]
		}
	}
	return m
})

// otpEven makes one form of a letter: digits of other scripts become 0-9, wide and unusual forms
// the usual ones, and what can't be seen goes (-1). Everything fits in 16 bits afterwards.
func otpEven(c rune) rune {
	switch {
	case c < 0x80:
		if c == '\t' {
			return ' '
		}
		if c == '\r' {
			return -1
		}
		return c
	case c == 0xa0 || c >= 0x2000 && c <= 0x200a || c == 0x202f || c == 0x205f || c == 0x3000:
		return ' '
	case c == 0x2028 || c == 0x2029 || c == 0x85:
		return '\n'
	case c == 0xad || c >= 0x200b && c <= 0x200f || c >= 0x202a && c <= 0x202e || c >= 0x2060 && c <= 0x206f || c == 0xfeff || c == 0x34f || c == 0x61c || c == 0x180e || c >= 0xfe00 && c <= 0xfe0f || c >= 0x300 && c <= 0x36f || c >= 0x64b && c <= 0x65f || c == 0x670 || c == 0x640 || c == 0x20e3:
		return -1
	case c == 0xff0c: // a wide comma isn't part of a number: 482913，5分钟
		return 0x3001
	case c >= 0xff01 && c <= 0xff5e:
		return c - 0xfee0
	case c >= 0x660 && c <= 0x669:
		return c - 0x660 + '0'
	case c >= 0x6f0 && c <= 0x6f9:
		return c - 0x6f0 + '0'
	case c >= 0x966 && c <= 0xd6f && (c-0x966)%0x80 < 10: // Devanagari to Malayalam: each script has 128 places
		return (c-0x966)%0x80 + '0'
	case c >= 0xe50 && c <= 0xe59:
		return c - 0xe50 + '0'
	case c >= 0x1d7ce && c <= 0x1d7ff:
		return (c-0x1d7ce)%10 + '0'
	case c >= 0x2010 && c <= 0x2015 || c == 0x2212:
		return '-'
	case c == 0x2018 || c == 0x2019 || c == 0x2bc || c == 0xb4:
		return '\''
	case c > 0xffff || c >= 0xd800 && c < 0xe000:
		return 0x25a1
	}
	return c
}

func otpLower(c rune) rune {
	switch {
	case c >= 'A' && c <= 'Z':
		return c + 32
	case c < 0xc0:
		return c
	case c >= 0xc0 && c <= 0xde && c != 0xd7:
		c += 32
	case c == 0x130:
		return 'i'
	case c == 0x178:
		return 'y'
	case c >= 0x139 && c <= 0x148 || c >= 0x179 && c <= 0x17e:
		if c%2 == 1 {
			c++
		}
	case c >= 0x100 && c <= 0x177 || c >= 0x1ea0 && c <= 0x1ef9 || c >= 0x218 && c <= 0x21b:
		c |= 1
	case c == 0x18f:
		return 'e'
	case c >= 0x391 && c <= 0x3ab:
		c += 32
	case c == 0x386:
		return 0x3b1
	case c >= 0x388 && c <= 0x38a:
		c += 37
	case c == 0x38c:
		return 0x3bf
	case c == 0x38e:
		return 0x3c5
	case c == 0x38f:
		return 0x3c9
	case c >= 0x410 && c <= 0x42f:
		c += 32
	case c >= 0x400 && c <= 0x40f:
		c += 80
	case c == 0x490:
		c++
	}
	if f, ok := otpFoldMap()[c]; ok {
		return f
	}
	return c
}

func otpFold(s string) []rune {
	out := make([]rune, 0, len(s))
	for _, c := range s {
		if c = otpEven(c); c >= 0 {
			out = append(out, otpLower(c))
		}
	}
	return out
}

func otpDigit(c rune) bool { return c >= '0' && c <= '9' }

// otpLetter: letters of alphabets that put spaces between words.
func otpLetter(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0xc0 && c <= 0x24f && c != 0xd7 && c != 0xf7 || c >= 0x250 && c <= 0x2af || c >= 0x370 && c <= 0x52f || c >= 0x5d0 && c <= 0x5ea || c >= 0x620 && c <= 0x6d3 || c >= 0x900 && c <= 0xdff && !(c >= 0x964 && c <= 0x965) || c >= 0x1ea0 && c <= 0x1eff
}
func otpWordy(c rune) bool { return otpLetter(c) || otpDigit(c) }

// otpNoSpaces: Thai, Chinese, Japanese and Korean, where a word can stand against the next.
func otpNoSpaces(c rune) bool {
	return c >= 0xe00 && c <= 0xe7f || c >= 0x3040 && c <= 0x30ff || c >= 0x3400 && c <= 0x9fff || c >= 0xac00 && c <= 0xd7a3
}

// otpTight: letters that a code can't stand against ("4521st", "x1234").
func otpTight(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0xc0 && c <= 0x24f && c != 0xd7 && c != 0xf7 || c >= 0x370 && c <= 0x52f || c >= 0x900 && c <= 0xdff && c != 0x964 && c != 0x965
}

// ---------- what could be a code ----------

type otpCandidate struct {
	from, to int
	code     string
	points   float64
	kind     byte // 'd' digits, 'a' letters and digits, 'l' letters
	hash     bool // #123456
	small    bool // has small letters in it
}

type otpText struct {
	t, low []rune // as written, and in small plain letters
	skip   []bool // part of an address
}

func (x *otpText) c(i int) rune {
	if i < 0 || i >= len(x.t) {
		return ' '
	}
	return x.t[i]
}

func otpSpace(c rune) bool { return c == ' ' || c == '\n' }

// links marks web and email addresses: numbers in them aren't codes.
func (x *otpText) links() {
	for i := 0; i < len(x.t); {
		if otpSpace(x.t[i]) {
			i++
			continue
		}
		j, link := i, false
		for ; j < len(x.t) && !otpSpace(x.t[j]); j++ {
			c := x.t[j]
			if c == '/' && x.c(j+1) == '/' && x.c(j-1) == ':' || c == '@' && j > i && otpWordy(x.c(j-1)) && otpWordy(x.c(j+1)) {
				link = true
			}
			if c == '.' && j > i && otpWordy(x.c(j-1)) && x.low[min(j+1, len(x.t)-1)] >= 'a' && x.low[min(j+1, len(x.t)-1)] <= 'z' && j+1 < len(x.t) { // example.com/123456
				for k := j; k < len(x.t) && !otpSpace(x.t[k]); k++ {
					if x.t[k] == '/' || x.t[k] == '?' {
						link = true
					}
				}
			}
		}
		if link { // up to the end of the word, but not what's in brackets before it
			for k := i; k < j; k++ {
				x.skip[k] = true
			}
		}
		i = j
	}
}

// candidates lists the numbers first, then words of letters and digits.
func (x *otpText) candidates() []otpCandidate {
	var out []otpCandidate
	n := len(x.t)
	type group struct {
		from, to int
		sep      rune // what's before it, 0 for the first
	}
	for i := 0; i < n; {
		if !otpDigit(x.t[i]) || x.skip[i] {
			i++
			continue
		}
		// groups of digits with one space, line or point between them
		var gs []group
		j, sep := i, rune(0)
		for j < n && otpDigit(x.t[j]) {
			k := j
			for k < n && otpDigit(x.t[k]) {
				k++
			}
			gs = append(gs, group{j, k, sep})
			j = k
			if k+1 < n && (x.t[k] == ' ' || x.t[k] == '-' || x.t[k] == '.' || x.t[k] == ',' || x.t[k] == ':' && !otpDigit(x.c(k+4)) || x.t[k] == '/') && otpDigit(x.t[k+1]) {
				sep, j = x.t[k], k+1
				continue
			}
			break
		}
		end := gs[len(gs)-1].to
		total, ones, twos, spaced := 0, true, true, true
		for g, a := range gs {
			total += a.to - a.from
			ones, twos = ones && a.to-a.from == 1, twos && a.to-a.from == 2
			spaced = spaced && (g == 0 || a.sep == ' ')
		}
		even := true // the same thing between all of them
		for _, a := range gs[1:] {
			even = even && a.sep == gs[1].sep && (a.sep == ' ' || a.sep == '-')
		}
		plus := x.c(i-1) == '+' || x.c(i-1) == '(' && x.c(i-2) == '+'
		size := func(g int) int { return gs[g].to - gs[g].from }
		add := func(from, to int, code string, points float64) {
			if x.edge(from, to) {
				out = append(out, otpCandidate{from: from, to: to, code: code, points: points, kind: 'd', hash: x.c(from-1) == '#'})
			}
		}
		join := func(points float64) {
			var b strings.Builder
			for _, a := range gs {
				b.WriteString(string(x.t[a.from:a.to]))
			}
			add(i, end, b.String(), points)
		}
		switch {
		case plus || !even && total > 8 && !spaced:
		case len(gs) == 1:
			if p := otpShape(size(0)); p > 0 {
				add(i, end, string(x.t[i:end]), p)
			}
		case len(gs) == 2 && even && size(0) == 3 && size(1) == 3:
			join(2.5)
		case len(gs) == 2 && even && size(0) == 4 && size(1) == 4:
			join(1)
		case len(gs) >= 4 && len(gs) <= 8 && even && ones:
			join(2)
		case (len(gs) == 3 || len(gs) == 4) && even && twos:
			join(1)
		case spaced && (total < 9 || len(gs) == 2 && x.t[i] != '0'): // numbers that happen to stand beside each other
			for g, a := range gs {
				if p := otpShape(size(g)); p > 0 {
					add(a.from, a.to, string(x.t[a.from:a.to]), p)
				}
			}
		default:
			// one by itself beside a date, a price or a time: "12/05 482913", "6182 400.00 AZN"
			for g, a := range gs {
				last := g == len(gs)-1
				if p := otpShape(size(g)); p > 0 && !even && !spaced && (g == 0 || a.sep == ' ') && (last || gs[g+1].sep == ' ') && (size(g) == 6 || g == 0 || last) {
					add(a.from, a.to, string(x.t[a.from:a.to]), p)
				}
			}
		}
		i = max(end, i+1)
	}
	for i := 0; i < n; { // words
		if !otpCode(x.t[i]) || x.skip[i] {
			i++
			continue
		}
		j := i
		for j < n && (otpCode(x.t[j]) || x.t[j] == '-' && j+1 < n && otpCode(x.t[j+1]) && otpCode(x.t[j-1])) {
			j++
		}
		if c, ok := x.word(i, j); ok {
			out = append(out, c)
		}
		i = j
	}
	return out
}

func otpCode(c rune) bool { return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || otpDigit(c) }

func otpShape(n int) float64 {
	switch n {
	case 6:
		return 3
	case 5, 7, 8:
		return 1.5
	case 4:
		return 1
	}
	return 0
}

// edge says whether a number stands by itself, and isn't part of a longer one, a price, a date or a time.
func (x *otpText) edge(from, to int) bool {
	b, b2, a, a2 := x.c(from-1), x.c(from-2), x.c(to), x.c(to+1)
	switch {
	case otpTight(b) || otpDigit(b) || otpTight(a) || otpDigit(a):
		return false
	case (b == '.' || b == ',' || b == '/' || b == '-') && otpDigit(b2) || b == ':' && otpDigit(b2) && (to-from < 5 || x.c(from-4) == '.' || otpDigit(x.c(from-4))):
		return false
	case b == ' ' && b2 == '-' && x.c(from-3) == ' ' && x.number(from-4) || a == ' ' && a2 == '-' && x.c(to+2) == ' ' && otpDigit(x.c(to+3)): // 1234 - 5678 - 9012
		return false
	case b == '/' || b == '+' || b == '=' && otpTight(b2) && x.skip[max(from-2, 0)] || b == '_' && a != '_':
		return false
	case (b == '*' || b == 0x2022 || b == 0xb7) && (a != b || b2 == b): // **1234 is the end of a card, *1234* is bold
		return false
	case b == '-' && otpTight(b2): // A-1234, but code-1234
		k := from - 2
		for k >= 0 && otpTight(x.t[k]) {
			k--
		}
		if from-2-k <= 3 {
			return false
		}
	case (a == '.' || a == ',' || a == ':' || a == '/' || a == '-') && otpDigit(a2):
		return false
	case a == '%' || a == ' ' && a2 == '%' && !otpTight(x.c(to+2)) || a == 0xb0 || a == '*' && b != '*' || a == '/' && !otpSpace(a2) || a == '+':
		return false
	}
	return true
}

// number: the word that ends at i is one, not XX1234.
func (x *otpText) number(i int) bool {
	if !otpDigit(x.c(i)) {
		return false
	}
	for i >= 0 && otpDigit(x.t[i]) {
		i--
	}
	return !otpTight(x.c(i)) && x.c(i) != '*'
}

// word: G-123456, ABC-123, 8F3K2Q, R4HKD.
func (x *otpText) word(from, to int) (c otpCandidate, ok bool) {
	b, a := x.c(from-1), x.c(to)
	if otpTight(b) || otpTight(a) || b == '@' || b == '/' || b == '&' || b == '_' || b == '.' && otpWordy(x.c(from-2)) || a == '@' || a == '_' || a == '/' && !otpSpace(x.c(to+1)) || a == '=' ||
		(a == '.' || a == ':' || a == ',') && otpWordy(x.c(to+1)) || b == '-' || a == '-' || (b == '.' || b == ',') && otpDigit(x.c(from-2)) {
		return c, false
	}
	masked, plain := false, false // XXX-XXX, 4xx26
	for i := from; i < to; i++ {
		masked = masked || i+1 < to && x.low[i] == 'x' && x.low[i+1] == 'x'
		plain = plain || otpTight(x.t[i]) && x.low[i] != 'x'
	}
	if masked && !plain {
		return c, false
	}
	upper, small, digits, dashes, last := 0, 0, 0, 0, from
	var parts []int
	for i := from; i < to; i++ {
		switch r := x.t[i]; {
		case r == '-':
			dashes++
			parts = append(parts, i-last)
			last = i + 1
		case otpDigit(r):
			digits++
		case r >= 'a':
			small++
		default:
			upper++
		}
	}
	parts = append(parts, to-last)
	n := to - from - dashes
	c = otpCandidate{from: from, to: to, kind: 'a', points: 1}
	s := string(x.t[from:to])
	switch {
	case digits == 0 && (small > 0 || n < 5 || dashes == 0 && n > 8):
		return c, false
	case digits == 0:
		if dashes > 1 || dashes == 1 && (parts[0] != parts[1] || parts[0] < 3) {
			return c, false
		}
		c.kind, c.points, c.code = 'l', 0, s
		return c, true
	case upper+small == 0:
		return c, false // a number: above
	case dashes == 1 && small == 0 && digits == parts[1] && parts[0] <= 3 && digits >= 4 && digits <= 8 && upper == parts[0]:
		c.kind, c.points, c.code = 'd', 4, s[parts[0]+1:] // G-123456, FB-12345: the number is what's typed
		return c, true
	case n < 4 || n > 10 || dashes > 2 || digits < 1 || upper > 0 && small > 0 && dashes > 0:
		return c, false
	case n == digits+1 && dashes == 0 && n < 6: // 24H, 5000K
		return c, false
	}
	if small > 0 {
		c.points, c.small = 0, true
	}
	c.code = s
	return c, true
}

// ---------- how likely each is ----------

const otpEnough = 6

// detectOTP returns the one-time code in text, or "". extra are more words that mean "code".
func detectOTP(text string, extra []string) string {
	if len(text) > 16<<10 {
		return ""
	}
	raw := make([]rune, 0, len(text))
	digits := false
	for _, c := range text {
		if c = otpEven(c); c >= 0 {
			raw = append(raw, c)
			digits = digits || otpDigit(c)
		}
	}
	if len(raw) < 4 || len(raw) > 4000 {
		return ""
	}
	x := &otpText{t: raw, low: make([]rune, len(raw)), skip: make([]bool, len(raw))}
	for i, c := range raw {
		x.low[i] = otpLower(c)
	}
	for i := 1; i+2 < len(raw); i++ { // 482913,5分钟: the comma isn't part of a number
		if raw[i] == ',' && otpDigit(raw[i-1]) && otpDigit(raw[i+1]) {
			j := i + 1
			for j < len(raw) && otpDigit(raw[j]) {
				j++
			}
			if j < len(raw) && j-i < 4 && otpNoSpaces(raw[j]) && raw[j] != 0x5143 && raw[j] != 0xc6d0 && raw[j] != 0x5186 { // but 1,234元
				raw[i], x.low[i] = 0x3001, 0x3001
			}
		}
	}
	x.links()
	cs := x.candidates()
	if len(cs) == 0 {
		return ""
	}
	l := otpLists()
	var more otpSet
	if len(extra) > 0 {
		more = otpWords(strings.ReplaceAll(strings.Join(extra, "|"), "*", ""))
	}

	// where words for "code" are, the sentences, and the words
	type noun struct {
		from, to int
		strong   bool
	}
	var nouns []noun
	around, promo, prize := 0, false, false
	sentence, words := make([]int, len(raw)+1), make([]int, len(raw)+1)
	sn, wn := 0, 0
	aroundTo, nounTo := 0, 0
	for i := range raw {
		c := x.low[i]
		sentence[i] = sn
		if otpNoSpaces(c) {
			wn++ // about right: a sign or two is a word
		} else if otpWordy(c) && (i == 0 || !otpWordy(x.low[i-1])) {
			wn += 2
		}
		words[i] = wn
		switch {
		case c == '\n':
			sn++
		case c == '!' || c == '?' || c == ';' || c == 0x3002 || c == 0x964 || c == 0x61f:
			sn++
		case c == '.' && otpSpace(x.c(i+1)) && !(i > 2 && (x.low[i-1] == 'o' && x.low[i-2] == 'n' || x.low[i-1] == 's' && x.low[i-2] == 'r' || x.low[i-1] == 'f' && x.low[i-2] == 'e' && x.low[i-3] == 'r')):
			sn++
		}
		if x.skip[i] {
			continue
		}
		if i >= nounTo {
			n, strong := l.strong.at(x.low, i), true
			if more != nil {
				n = max(n, more.at(x.low, i))
			}
			if o := l.other.at(x.low, i); o > n {
				nounTo = i + o
				n = 0
			} else if n == 0 {
				n, strong = l.weak.at(x.low, i), false
			}
			if n > 0 {
				nouns = append(nouns, noun{i, i + n, strong})
				nounTo = i + n
			}
		}
		if i >= aroundTo {
			if n := l.around.at(x.low, i); n > 0 {
				around++
				aroundTo = i + n
			}
		}
		promo = promo || l.promo.at(x.low, i) > 0
		prize = prize || l.prize.at(x.low, i) > 0
	}
	sentence[len(raw)], words[len(raw)] = sn, wn
	support := float64(min(around, 2))

	best, points := "", 0.0
	for _, c := range cs {
		if x.identityLabel(c.from) {
			continue
		}
		p := c.points + support
		// the nearest word for "code"
		near, direct, touch, said := 0.0, false, false, x.says(c.from)
		for _, n := range nouns {
			var v float64
			switch {
			case n.to <= c.from && sentence[n.from] == sentence[c.from]: // code … 123456
				gap := (words[max(c.from-1, 0)] - words[max(n.to-1, 0)]) / 2
				v = otpEither(n.strong, 4, 3)
				if gap <= 3 {
					v = otpEither(n.strong, 6, otpEither(gap == 0 || said, 4.5, 4))
				} else if gap > 12 {
					v--
				}
				if said {
					v += otpEither(gap > 3, otpEither(n.strong, 1.5, 2), 1)
				}
				touch = touch || gap == 0
				direct = direct || n.strong && (gap <= 1 || said && gap <= 12) || !n.strong && gap <= 3 && said && around > 0
			case n.from >= c.to && sentence[n.from] == sentence[c.to-1]: // 123456 is your code
				gap := (words[max(n.from-1, 0)] - words[c.to-1]) / 2
				is := x.next(c.to, "is ") || x.next(c.to, "- ") || x.next(c.to, ": ") || x.next(c.to, "as ")
				v = otpEither(n.strong, 4, 2)
				if gap <= 6 {
					v = otpEither(n.strong, 5.5, 4.5)
					if is {
						v++
					}
				}
				direct = direct || is && gap <= 6 && (n.strong || c.kind == 'a' && x.next(c.to, "is your "))
			default:
				v = otpEither(n.strong, 2.5, 1)
				if d := sentence[c.from] - sentence[n.from]; d >= 1 && d <= 3 && x.alone(c.from, c.to) { // a line of its own under it
					v = otpEither(n.strong, 5, 4)
					direct = direct || n.strong
				} else if d >= -2 && d < 0 && x.alone(c.from, c.to) {
					v = otpEither(n.strong, 4.5, 3.5)
				}
			}
			near = max(near, v)
		}
		// use 123456 to verify
		if x.before(l.use, c.from) && x.after(l.to, c.to) && around > 0 {
			near = max(near, 5)
		}
		// @example.com #123456: how texts tell a browser which site the code is for
		if c.hash && x.site(c.from-1) {
			near, p = max(near, 6), p+3
		}
		if near == 0 {
			continue
		}
		p += near
		for _, o := range cs { // said twice
			if o.from != c.from && o.code == c.code && c.kind == 'd' {
				p++
				break
			}
		}
		named, strong := false, false // a word for "code" is in the same sentence
		for _, n := range nouns {
			if sentence[n.from] == sentence[c.from] {
				named, strong = true, strong || n.strong
			}
		}
		p += x.against(c, l.not, l.fill, l.unit, named, strong, touch)
		if prize && near < 6 { // "quoting claim code 1234"
			p -= 4
		}
		if c.kind != 'd' {
			if promo {
				p -= 4
			}
			your := x.next(c.to, "is your ")
			if !direct || c.small && !said && !your || c.kind == 'l' && (!said && !your && (!touch || around == 0) || l.caps.at(x.low, c.from) == c.to-c.from || x.loud(c)) {
				continue
			}
		}
		if p >= otpEnough && p > points {
			best, points = c.code, p
		}
	}
	return best
}

func otpEither(a bool, yes, no float64) float64 {
	if a {
		return yes
	}
	return no
}

// back steps over spaces and signs before i, and says where the word there starts and ends.
func (x *otpText) back(i int) (from, to int) {
	for to = i; to > 0 && !otpWordy(x.low[to-1]) && !otpNoSpaces(x.low[to-1]) && x.low[to-1] != '\n'; to-- {
	}
	if to == 0 || x.low[to-1] == '\n' {
		return -1, -1
	}
	if otpNoSpaces(x.low[to-1]) {
		return to - 1, to
	}
	for from = to; from > 0 && (otpWordy(x.low[from-1]) || (x.low[from-1] == '/' || x.low[from-1] == '\'' || x.low[from-1] == '-') && from > 1 && otpWordy(x.low[from-2])); from-- {
	}
	return from, to
}

// identityLabel: a number explicitly identified as a username, not a verification code.
func (x *otpText) identityLabel(from int) bool {
	a, b := x.back(from)
	if a < 0 {
		return false
	}
	switch string(x.low[a:b]) {
	case "user", "username", "userid", "uid":
	default:
		return false
	}
	for i := b; i < from; i++ {
		switch x.low[i] {
		case ' ', ':', '=', '_':
		default:
			return false
		}
	}
	return true
}

// says: right before it stands "is" or a colon.
func (x *otpText) says(from int) bool {
	for i := from - 1; i >= 0; i-- {
		c := x.low[i]
		if c == ':' || c == '=' || c == '-' || c == 0x3010 || c == '[' {
			return true
		}
		if otpWordy(c) || otpNoSpaces(c) || c == '\n' {
			break
		}
	}
	a, b := x.back(from)
	if a < 0 {
		return false
	}
	return otpIs(string(x.low[a:b]))
}

func otpIs(w string) bool {
	switch w {
	case "is", "are", "es", "est", "ist", "lautet", "e", "هو", "هي", "adalah", "ialah", "la", "on", "ar", "er", "je", "to", "jest", "su", "ni", "है", "হল", "হলো", "是", "为", "為", "は", "는", "은", "คือ":
		return true
	}
	return false
}

func (x *otpText) next(to int, s string) bool {
	i := to
	for i < len(x.low) && (x.low[i] == ' ' || x.low[i] == '*' || x.low[i] == ')' || x.low[i] == ']' || x.low[i] == '"') {
		i++
	}
	r := []rune(s)
	if i+len(r) > len(x.low) {
		return false
	}
	for k := range r {
		if x.low[i+k] != r[k] {
			return false
		}
	}
	return true
}

// alone: nothing else is on its line.
func (x *otpText) alone(from, to int) bool {
	for i := from - 1; i >= 0 && x.low[i] != '\n'; i-- {
		if otpWordy(x.low[i]) || otpNoSpaces(x.low[i]) {
			return false
		}
	}
	for i := to; i < len(x.low) && x.low[i] != '\n'; i++ {
		if otpWordy(x.low[i]) || otpNoSpaces(x.low[i]) {
			return false
		}
	}
	return true
}

func (x *otpText) before(s otpSet, from int) bool {
	a, _ := x.back(from)
	for n := 0; a >= 0 && n < 3; n++ {
		if s.at(x.low, a) > 0 {
			return true
		}
		a, _ = x.back(a)
	}
	return false
}

func (x *otpText) after(s otpSet, to int) bool {
	for i := to; i < len(x.low) && i < to+4; i++ {
		if (i == 0 || !otpWordy(x.low[i-1]) || otpNoSpaces(x.low[i])) && s.at(x.low, i) > 0 {
			return true
		}
	}
	return false
}

// site: "@example.com " stands before the #.
func (x *otpText) site(hash int) bool {
	i := hash - 1
	for i >= 0 && x.t[i] == ' ' {
		i--
	}
	dot := false
	for ; i >= 0 && !otpSpace(x.t[i]); i-- {
		dot = dot || x.t[i] == '.'
		if x.t[i] == '@' {
			return dot
		}
	}
	return false
}

// loud: the message is written in capital letters, so a word in them says nothing.
func (x *otpText) loud(c otpCandidate) bool {
	n := 0
	for i := 0; i < len(x.t); i++ {
		if !otpTight(x.t[i]) {
			continue
		}
		j, up := i, true
		for ; j < len(x.t) && otpTight(x.t[j]); j++ {
			up = up && x.t[j] >= 'A' && x.t[j] <= 'Z'
		}
		if up && j-i > 3 && i != c.from {
			n++
		}
		i = j
	}
	return n > 2
}

// against: what speaks against it.
func (x *otpText) against(c otpCandidate, not, fill, unit otpSet, named, strong, touch bool) float64 {
	p := 0.0
	// money right before or after it
	i := c.from - 1
	for i >= 0 && (x.t[i] == ' ' || x.t[i] == '.') {
		i--
	}
	money := func(r rune) bool {
		return r == '$' || r == 0xa3 || r == 0xa5 || r >= 0x20a0 && r <= 0x20bf || r == 0xe3f || r == 0xfdfc
	}
	if i >= 0 && money(x.t[i]) {
		return -10
	}
	i = c.to
	for i < len(x.t) && x.t[i] == ' ' {
		i++
	}
	if i < len(x.t) && (money(x.t[i]) || unit.at(x.low, i) > 0) {
		p -= 8
	}
	// a word before it that says what it is; "the code for your order is 1234" is about the code
	a, b := x.back(c.from)
	is, word := false, false
	for n, after := 0, c.from; a >= 0 && n < 6; n++ {
		stop := false
		for i := b; i < after; i++ {
			switch x.low[i] {
			case ',', ';', ')', '!', '?', ']', '}', 0x3001, 0x60c, 0x61b:
				stop = true
			case '.':
				stop = stop || b-a > 5
			case ':', '=':
				is = true
			}
		}
		if stop {
			break
		}
		if n == 0 && c.kind == 'd' && x.currency(a, b) {
			return -10
		}
		word = word || otpIs(string(x.low[a:b]))
		cost := -8.0
		if word && strong {
			cost = 0
		} else if word && named {
			cost = -1
		} else if is && named {
			cost = -2
		}
		if m := not.at(x.low, a); m > 0 && a+m >= b {
			return p + cost
		}
		if otpNoSpaces(x.low[a]) { // 尾号1234
			for s := a - 1; s >= 0 && s > a-6 && otpNoSpaces(x.low[s]); s-- {
				if m := not.at(x.low, s); m > 0 && s+m >= b {
					return p + cost
				}
			}
		}
		if m := fill.at(x.low, a); m == 0 || a+m < b {
			break
		}
		after = a
		a, b = x.back(a)
	}
	// "text YES to 12345", "SMS BLOCK to 56767", "report it at 14440"
	if a, b := x.back(c.from); a >= 0 && c.kind == 'd' && slices.Contains([]string{"to", "at", "on", "a", "al", "au", "an"}, string(x.low[a:b])) {
		for n := 0; n < 7; n++ {
			if a, b = x.back(a); a < 0 {
				break
			}
			switch string(x.low[a:b]) {
			case "text", "txt", "sms", "send", "reply", "msg", "message", "forward", "fwd", "report", "envia", "envie", "envoyez", "gonder", "stop", "unsubscribe", "unsub", "optout", "opt-out", "call", "dial", "contact", "helpline", "complain", "complaint", "reach", "phone", "ring":
				return p - 8
			}
		}
	}
	// a time: "expires at 1430"
	if a, b := x.back(c.from); a >= 0 && c.to-c.from == 4 && c.kind == 'd' && slices.Contains([]string{"at", "by", "until", "till", "before", "after"}, string(x.low[a:b])) {
		return p - 5
	}
	// a year
	if c.to-c.from == 4 && c.kind == 'd' && (x.t[c.from] == '1' && x.t[c.from+1] == '9' || x.t[c.from] == '2' && x.t[c.from+1] == '0') {
		if !touch && !x.says(c.from) {
			p--
		}
		p--
		if a, b := x.back(c.from); a >= 0 {
			switch w := string(x.low[a:b]); {
			case w == "in" || w == "since" || w == "by" || w == "of" || w == "during" || w == "until" || w == "from" || w == "en" || w == "im" || w == "seit" || w == "c":
				p -= 6
			case b-a >= 3 && strings.Contains("january february march april may june july august september october november december enero febrero marzo abril mayo junio julio agosto septiembre octubre noviembre diciembre janvier fevrier mars avril mai juin juillet aout septembre octobre decembre januar februar marz juni juli oktober dezember ocak subat nisan mayis haziran temmuz agustos eylul ekim kasim aralik", w):
				p -= 6
			case otpDigit(x.low[b-1]) && b-a <= 2:
				p -= 6
			}
		}
	}
	return p
}

// currency: AED, Rs, but not a word that only counts after a number.
func (x *otpText) currency(a, b int) bool {
	w := string(x.low[a:b])
	return strings.Contains("|aed|usd|eur|sar|gbp|inr|pkr|egp|qar|kwd|bhd|omr|jod|bdt|tk|taka|lkr|npr|tl|ksh|kes|tsh|tzs|ugx|ghs|ngn|zar|idr|rp|myr|rm|sgd|php|thb|vnd|jpy|cny|rmb|hkd|twd|ntd|nt|krw|brl|r|mxn|cop|clp|ars|pen|chf|sek|nok|dkk|pln|czk|huf|ron|rub|uah|azn|mzn|btc|eth|usdt|dhs|dh|rs|درهم|بقيمه|بمبلغ|", "|"+w+"|")
}
