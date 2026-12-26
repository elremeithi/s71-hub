package main

// Finding words the way people type them: without accents, with either kind of digits, and in Arabic
// whatever way the hamza, the tied t or the vowel signs were written. Used by Documents and the search.
// Flowchat's find.js does the same.

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// foldEach gives every letter of s in its plain form, with where it is in s.
func foldEach(s string, put func(r rune, at int)) {
	for i, r := range s {
		if r < 0x80 {
			switch {
			case r >= 'A' && r <= 'Z':
				r += 32
			case r < ' ' || r == 0x7f:
				r = ' '
			}
			put(r, i)
			continue
		}
		if d := norm.NFKD.PropertiesString(s[i:]).Decomposition(); d != nil {
			for len(d) > 0 {
				x, n := utf8.DecodeRune(d)
				d = d[n:]
				foldOne(x, i, put)
			}
			continue
		}
		foldOne(r, i, put)
	}
}

func foldOne(r rune, at int, put func(r rune, at int)) {
	switch {
	case unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Cf, r) || r == 0x640: // signs above and below, marks nobody sees, the stretched line
		return
	case r >= 0x660 && r <= 0x669:
		r += '0' - 0x660
	case r >= 0x6f0 && r <= 0x6f9:
		r += '0' - 0x6f0
	case unicode.IsSpace(r) || unicode.IsControl(r):
		r = ' '
	}
	switch r {
	case 0x671: // alef with its wasla sign
		r = 0x627
	case 0x649, 0x6cc: // alef maqsura, the Persian yeh
		r = 0x64a
	case 0x629: // the tied t
		r = 0x647
	case 0x6a9: // the Persian kaf
		r = 0x643
	case 'ß', 'ẞ':
		put('s', at)
		r = 's'
	case 'æ', 'Æ':
		put('a', at)
		r = 'e'
	case 'œ', 'Œ':
		put('o', at)
		r = 'e'
	case 'ø', 'Ø':
		r = 'o'
	case 'đ', 'Đ', 'ð', 'Ð':
		r = 'd'
	case 'ł', 'Ł':
		r = 'l'
	case 'ı', 'İ':
		r = 'i'
	case '‐', '‑', '‒', '–', '—', '−':
		r = '-'
	case '’', '‘', '`', '´':
		r = '\''
	case '⁄':
		r = '/'
	}
	put(unicode.ToLower(r), at)
}

// foldText is s in plain small letters, with one space between words.
func foldText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := true
	foldEach(s, func(r rune, _ int) {
		if r == ' ' {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			return
		}
		space = false
		b.WriteRune(r)
	})
	return strings.TrimSuffix(b.String(), " ")
}

// foldMap is foldText with, for every byte of it, where that is in s. The last one is the end of s.
func foldMap(s string) (string, []int) {
	b, at := make([]byte, 0, len(s)), make([]int, 0, len(s)+1)
	space := true
	foldEach(s, func(r rune, i int) {
		if r == ' ' {
			if space {
				return
			}
			space = true
		} else {
			space = false
		}
		n := len(b)
		b = utf8.AppendRune(b, r)
		for range len(b) - n {
			at = append(at, i)
		}
	})
	if n := len(b); n > 0 && b[n-1] == ' ' {
		b, at = b[:n-1], at[:n-1]
	}
	return string(b), append(at, len(s))
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// findWord is one word (or "some words" in quotes) of what's looked for.
type findWord struct {
	s     string
	start bool           // it has to be at the start of a word
	re    *regexp.Regexp // for a number, which may be written with spaces or dashes in it
}

// findWords reads what was typed: every word has to be found.
func findWords(q string) []findWord {
	var out []findWord
	add := func(s string) {
		s = strings.TrimFunc(s, func(r rune) bool { return !wordRune(r) })
		if s == "" || len(out) == 12 {
			return
		}
		w := findWord{s: s, start: true}
		if first, _ := utf8.DecodeRuneInString(s); unicode.Is(unicode.Arabic, first) {
			// "and", "by", "for" and "the" are written against the word they belong to
			w.start = false
			if r := strings.TrimPrefix(s, "ال"); utf8.RuneCountInString(r) >= 3 {
				w.s = r
			}
		}
		if n := strings.TrimFunc(s, unicode.IsDigit); n == "" && len(s) >= 5 {
			w.re = regexp.MustCompile(strings.Join(strings.Split(s, ""), `[ ./-]?`))
		}
		out = append(out, w)
	}
	for i, part := range strings.Split(foldText(strings.NewReplacer("“", `"`, "”", `"`, "„", `"`, "«", `"`, "»", `"`).Replace(trimTo(q, 400))), `"`) {
		if i%2 == 1 {
			add(part)
			continue
		}
		for _, s := range strings.Fields(part) {
			add(s)
		}
	}
	return out
}

// at is where the word is in a folded text, from a place on: its first and last byte, or -1.
func (w *findWord) at(text string, from int) (int, int) {
	if w.re != nil {
		if m := w.re.FindStringIndex(text[from:]); m != nil {
			return from + m[0], from + m[1]
		}
		return -1, -1
	}
	for from < len(text) {
		i := strings.Index(text[from:], w.s)
		if i < 0 {
			break
		}
		i += from
		if w.start {
			if before, _ := utf8.DecodeLastRuneInString(text[:i]); i > 0 && wordRune(before) {
				_, n := utf8.DecodeRuneInString(text[i:])
				from = i + n
				continue
			}
		}
		return i, i + len(w.s)
	}
	return -1, -1
}

// near looks for a word that's one letter off (two for a long one): a typing mistake, or a letter
// that a scan was read wrong.
func (w *findWord) near(text string) (int, int) {
	want := []rune(w.s)
	if len(want) < 4 || w.re != nil || strings.Contains(w.s, " ") {
		return -1, -1
	}
	most := 1
	if len(want) >= 8 {
		most = 2
	}
	start := -1
	var word []rune
	for i, r := range text + " " {
		if wordRune(r) {
			if start < 0 {
				start = i
			}
			word = append(word, r)
			continue
		}
		if start >= 0 && len(word) >= len(want)-most && len(word) <= len(want)+most+2 && offBy(want, word, most, !w.start) {
			return start, i
		}
		start, word = -1, word[:0]
	}
	return -1, -1
}

// offBy says whether two words differ in at most so many letters: one more, one less, another one, or
// two that changed places. loose: "the" in front of the Arabic word doesn't count.
func offBy(a, b []rune, most int, loose bool) bool {
	if loose && len(b) > 4 && b[0] == 'ا' && b[1] == 'ل' && offBy(a, b[2:], most, false) {
		return true
	}
	if len(a)-len(b) > most || len(b)-len(a) > most {
		return false
	}
	var rows [3][64]int
	if len(b) >= 63 {
		return false
	}
	for j := range len(b) + 1 {
		rows[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		now, up, up2 := &rows[i%3], &rows[(i+2)%3], &rows[(i+1)%3]
		now[0] = i
		low := i
		for j := 1; j <= len(b); j++ {
			c := 1
			if a[i-1] == b[j-1] {
				c = 0
			}
			v := min(up[j]+1, now[j-1]+1, up[j-1]+c)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				v = min(v, up2[j-2]+1)
			}
			now[j] = v
			low = min(low, v)
		}
		if low > most {
			return false
		}
	}
	return rows[len(a)%3][len(b)] <= most
}

// findBit is a piece of a text around what was found, with the places to show in bold (in characters).
type findBit struct {
	Text string   `json:"text"`
	Bold [][2]int `json:"bold,omitempty"`
	at   int      // where the first word is, in the text itself
}

// bitOf cuts the piece out. near: the words may be a letter off.
func bitOf(text string, words []findWord, near bool) (findBit, bool) {
	folded, at := foldMap(text)
	type hit struct{ a, b int }
	var hits []hit
	for i := range words {
		a, b := words[i].at(folded, 0)
		if a < 0 && near {
			a, b = words[i].near(folded)
		}
		if a >= 0 {
			hits = append(hits, hit{a, b})
		}
	}
	if len(hits) == 0 {
		return findBit{}, false
	}
	first := hits[0]
	for _, h := range hits[1:] {
		if h.a < first.a {
			first = h
		}
	}
	from, to := at[first.a], len(text)
	bit := findBit{at: from}
	for n := 0; from > 0 && n < 60; n++ {
		_, k := utf8.DecodeLastRuneInString(text[:from])
		from -= k
	}
	for n, i := 0, from; i < len(text); n++ {
		if n == 220 {
			to = i
			break
		}
		_, k := utf8.DecodeRuneInString(text[i:])
		i += k
	}
	// not in the middle of a word
	if from > 0 {
		if i := strings.IndexFunc(text[from:at[first.a]], unicode.IsSpace); i >= 0 {
			from += i
		}
	}
	m := markBits(text[from:to], words, near)
	bit.Text, bit.Bold = m.Text, m.Bold
	return bit, true
}

// markBits is all of a text on one line, with every place where the words are.
func markBits(text string, words []findWord, near bool) (bit findBit) {
	var b strings.Builder
	n, space, open := 0, true, false
	low, back := foldMap(text)
	bold := make([]bool, len(text))
	for i := range words {
		for p := 0; ; {
			x, y := words[i].at(low, p)
			if x < 0 && near && p == 0 {
				x, y = words[i].near(low)
			}
			if x < 0 || y <= x {
				break
			}
			for k := back[x]; k < back[y]; k++ {
				bold[k] = true
			}
			p = y
		}
	}
	for i, r := range text {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			if space {
				continue
			}
			r, space = ' ', true
		} else {
			space = false
		}
		if bold[i] != open && (!bold[i] || r != ' ') {
			if open = bold[i]; open {
				bit.Bold = append(bit.Bold, [2]int{n, n})
			} else {
				bit.Bold[len(bit.Bold)-1][1] = n
			}
		}
		b.WriteRune(r)
		n++
	}
	if open {
		bit.Bold[len(bit.Bold)-1][1] = n
	}
	bit.Text = strings.TrimRight(b.String(), " ")
	return bit
}
