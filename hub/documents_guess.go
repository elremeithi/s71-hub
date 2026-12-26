package main

// What a paper is about, worked out from its words: the kind, who it's from, its dates, the amount.
// Plain rules for English and Arabic, no AI: a page takes well under a millisecond. All of it is a
// proposal. The page shows it as such until you've said it's right.

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const dcDay = "2006-01-02"

// dcKind is a kind of paper: how many days ahead you hear that it runs out, and the words it's known by.
type dcKind struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Days  []int  `json:"days"`
	Until string `json:"until"` // what its second date is called
	words []dcClue
}

type dcClue struct {
	s string // as foldText writes it
	n int
}

// The order decides between two that fit equally well.
var dcKinds = []dcKind{
	{"passport", "Passport", []int{210, 60, 14, 0}, "Runs out", []dcClue{{"passport", 5}, {"passeport", 5}, {"جواز سفر", 6}, {"جواز السفر", 6}, {"passport no", 4}}},
	{"id", "ID card", []int{60, 30, 7, 0}, "Runs out", []dcClue{{"identity card", 7}, {"id number", 3}, {"national id", 6}, {"resident identity", 7}, {"بطاقه هويه", 7}, {"بطاقه الهويه", 7}, {"رقم الهويه", 4}, {"card number", 2}, {"nationality", 1}}},
	{"visa", "Visa or residence", []int{60, 30, 7, 0}, "Runs out", []dcClue{{"entry permit", 7}, {"residence visa", 8}, {"residence permit", 8}, {"visa", 3}, {"اذن دخول", 7}, {"تاشيره", 5}, {"اقامه", 5}, {"sponsor", 1}, {"uid no", 2}}},
	{"car", "Car", []int{60, 30, 7, 0}, "Runs out", []dcClue{{"vehicle licence", 8}, {"vehicle license", 8}, {"vehicle registration", 7}, {"driving licence", 8}, {"driving license", 8}, {"driver licence", 7}, {"plate no", 4}, {"plate number", 4}, {"chassis", 4}, {"رخصه مركبه", 8}, {"رخصه القياده", 8}, {"رخصه قياده", 8}, {"رقم اللوحه", 5}, {"رقم القاعده", 4}, {"traffic", 2}, {"odometer", 3}}},
	{"insurance", "Insurance", []int{60, 30, 7, 0}, "Runs out", []dcClue{{"insurance", 4}, {"policy number", 5}, {"policy no", 5}, {"insured", 4}, {"policyholder", 5}, {"premium", 3}, {"coverage", 2}, {"وثيقه تامين", 8}, {"وثيقه التامين", 8}, {"التامين", 4}, {"المومن له", 6}, {"شركه التامين", 4}}},
	{"tenancy", "Tenancy", []int{100, 60, 30, 0}, "Ends", []dcClue{{"tenancy contract", 9}, {"tenancy", 6}, {"tenant", 5}, {"landlord", 5}, {"lease agreement", 8}, {"lessor", 5}, {"lessee", 5}, {"عقد ايجار", 9}, {"عقد الايجار", 9}, {"المستاجر", 6}, {"الموجر", 5}, {"العين الموجره", 5}, {"ejari", 6}}},
	{"warranty", "Warranty", []int{30, 7, 0}, "Ends", []dcClue{{"warranty certificate", 9}, {"warranty card", 9}, {"warranty", 5}, {"guarantee certificate", 8}, {"شهاده ضمان", 9}, {"بطاقه ضمان", 9}, {"ضمان", 5}, {"serial number", 2}, {"covered against", 3}}},
	{"bill", "Bill", []int{3, 0}, "Pay by", []dcClue{{"tax invoice", 7}, {"invoice", 6}, {"bill date", 7}, {"amount due", 6}, {"due date", 4}, {"total due", 5}, {"payment due", 5}, {"فاتوره", 6}, {"المبلغ المستحق", 5}, {"تاريخ الاستحقاق", 5}, {"meter reading", 5}, {"billing period", 5}, {"bill", 3}}},
	{"receipt", "Receipt", []int{0}, "Until", []dcClue{{"receipt", 6}, {"ايصال", 6}, {"سند قبض", 7}, {"paid by", 3}, {"cash", 2}, {"cashier", 5}, {"thank you for your purchase", 6}, {"thank you for shopping", 7}, {"subtotal", 3}, {"approval code", 4}, {"المبلغ المدفوع", 4}, {"exchange or refund", 4}}},
	{"statement", "Statement", []int{0}, "Until", []dcClue{{"statement of account", 9}, {"account statement", 9}, {"bank statement", 9}, {"opening balance", 6}, {"closing balance", 6}, {"كشف حساب", 9}, {"الرصيد الافتتاحي", 6}, {"iban", 2}}},
	{"contract", "Contract", []int{60, 30, 7, 0}, "Ends", []dcClue{{"employment contract", 8}, {"agreement", 5}, {"contract", 5}, {"hereinafter", 4}, {"the parties", 4}, {"عقد عمل", 8}, {"اتفاقيه", 6}, {"عقد", 4}, {"الطرف الاول", 5}, {"الطرف الثاني", 4}, {"first party", 4}}},
	{"medical", "Medical", []int{7, 0}, "Until", []dcClue{{"patient", 5}, {"prescription", 6}, {"diagnosis", 6}, {"laboratory", 4}, {"hospital", 3}, {"clinic", 3}, {"vaccination", 6}, {"reference range", 6}, {"وصفه طبيه", 8}, {"المريض", 6}, {"مستشفي", 4}, {"التشخيص", 6}, {"تطعيم", 6}, {"physician", 4}, {"dosage", 5}}},
	{"certificate", "Certificate", []int{30, 0}, "Runs out", []dcClue{{"birth certificate", 9}, {"marriage certificate", 9}, {"certificate of", 6}, {"certificate", 4}, {"this is to certify", 7}, {"diploma", 7}, {"degree of", 5}, {"شهاده ميلاد", 9}, {"عقد زواج", 9}, {"تشهد", 4}, {"شهاده", 4}, {"has successfully completed", 6}, {"attestation", 5}}},
	{"school", "School", []int{7, 0}, "Until", []dcClue{{"report card", 8}, {"student name", 6}, {"student", 3}, {"school fees", 7}, {"tuition", 6}, {"academic year", 6}, {"term report", 7}, {"grade", 2}, {"school", 3}, {"الطالب", 5}, {"مدرسه", 4}, {"العام الدراسي", 6}}},
	{"tax", "Tax", []int{14, 3, 0}, "Hand in by", []dcClue{{"tax return", 9}, {"tax registration certificate", 9}, {"tax assessment", 9}, {"corporate tax", 6}, {"vat return", 9}, {"الاقرار الضريبي", 9}, {"tax authority", 4}}},
	{"travel", "Travel", []int{2, 0}, "Until", []dcClue{{"boarding pass", 9}, {"e-ticket", 8}, {"itinerary", 7}, {"booking reference", 6}, {"hotel", 2}, {"check-in", 3}, {"flight", 4}, {"passenger", 4}, {"تذكره", 5}, {"رحله", 2}, {"reservation", 3}}},
	{"manual", "Manual", []int{0}, "Until", []dcClue{{"user manual", 9}, {"instruction manual", 9}, {"operating instructions", 8}, {"quick start guide", 8}, {"owner's manual", 9}, {"دليل المستخدم", 9}, {"دليل الاستخدام", 9}, {"troubleshooting", 4}}},
	{"other", "Other", []int{30, 7, 0}, "Until", nil},
}

func dcKindOf(id string) *dcKind {
	i := slices.IndexFunc(dcKinds, func(k dcKind) bool { return k.ID == id })
	if i < 0 {
		i = len(dcKinds) - 1
	}
	return &dcKinds[i]
}

type dcGuess struct{ Kind, Title, Who, Number, Amount, Date, Until string }

// dcLine is one line of a paper, as written and folded.
type dcLine struct {
	s, low string
	at     []int
}

const dcGuessLines = 400 // of a long paper, only its start says what it is

// guessPaper reads a paper. whos: the names you gave others, the most used first.
func guessPaper(text, file string, whos []string, now time.Time) dcGuess {
	var lines []dcLine
	for s := range strings.SplitSeq(strings.NewReplacer("\f", "\n", "\r", "").Replace(text), "\n") {
		if len(s) > 2000 {
			s = strings.ToValidUTF8(s[:2000], "")
		}
		if low, at := foldMap(s); low != "" {
			if lines = append(lines, dcLine{s, low, at}); len(lines) == dcGuessLines {
				break
			}
		}
	}
	g := dcGuess{Kind: dcGuessKind(lines, foldText(file))}
	if m := dcMachineZone(lines, now); m.kind != "" { // two lines for machines, with check digits: nothing to guess
		g.Kind, g.Number, g.Until = m.kind, m.number, m.until
		if g.Date = dcFirstDate(lines, now, g.Until, true); g.Date >= g.Until {
			g.Date = ""
		}
	} else {
		g.Until = dcUntil(lines, g.Kind, now)
		g.Date = dcFirstDate(lines, now, g.Until, false)
		if g.Until != "" && g.Until == g.Date {
			g.Date = ""
		}
		g.Number = dcNumber(lines, g.Kind)
	}
	switch g.Kind {
	case "bill", "receipt", "statement", "tenancy", "contract", "insurance", "warranty", "tax", "school", "travel":
		g.Amount = dcAmount(lines)
	}
	g.Who = dcWho(lines, whos)
	g.Title = dcTitle(lines, file, g)
	return g
}

func dcGuessKind(lines []dcLine, file string) string {
	points := make([]int, len(dcKinds))
	seen := map[string]bool{}
	take := func(low string, times int) {
		for i, k := range dcKinds {
			for _, c := range k.words {
				if seen[c.s] {
					continue
				}
				w := findWord{s: c.s, start: c.s[0] < 0x80}
				if a, _ := w.at(low, 0); a >= 0 {
					seen[c.s] = true
					points[i] += c.n * times
				}
			}
		}
	}
	take(strings.Map(func(r rune) rune {
		if r == '_' || r == '-' || r == '.' {
			return ' '
		}
		return r
	}, file), 2)
	n := 0
	for _, l := range lines {
		times := 1
		if n < 6 { // what it's called stands at the top
			times = 2
		}
		if len(l.low) > 3 {
			n++
		}
		take(l.low, times)
	}
	best, most := "other", 4
	for i, p := range points {
		if p > most {
			best, most = dcKinds[i].ID, p
		}
	}
	return best
}

// ---------- dates ----------

var dcMonths = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
	"يناير": 1, "فبراير": 2, "مارس": 3, "ابريل": 4, "مايو": 5, "يونيو": 6, "يونيه": 6, "يوليو": 7, "يوليه": 7, "اغسطس": 8, "سبتمبر": 9, "اكتوبر": 10, "نوفمبر": 11, "ديسمبر": 12,
	"كانون الثاني": 1, "شباط": 2, "اذار": 3, "نيسان": 4, "ايار": 5, "حزيران": 6, "تموز": 7, "ايلول": 9, "تشرين الاول": 10, "تشرين الثاني": 11, "كانون الاول": 12,
}

const (
	dcEnMonth = `(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)`
	dcArMonth = `(كانون الثاني|كانون الاول|تشرين الاول|تشرين الثاني|يناير|فبراير|مارس|ابريل|مايو|يونيو|يونيه|يوليو|يوليه|اغسطس|سبتمبر|اكتوبر|نوفمبر|ديسمبر|شباط|اذار|نيسان|ايار|حزيران|تموز|ايلول)`
)

var dcDateForms = []struct {
	re      *regexp.Regexp
	y, m, d int
}{
	{regexp.MustCompile(`\b((?:19|20)\d\d) ?[-/.] ?(\d{1,2}) ?[-/.] ?(\d{1,2})\b`), 1, 2, 3},
	{regexp.MustCompile(`\b(\d{1,2}) ?[-/.] ?(\d{1,2}) ?[-/.] ?((?:19|20)\d\d)\b`), 3, 2, 1},
	{regexp.MustCompile(`\b(\d{1,2}) ?[-/.] ?(\d{1,2}) ?[-/.] ?(\d\d)\b`), 3, 2, 1},
	{regexp.MustCompile(`\b(\d{1,2})(?:st|nd|rd|th)?[ ,./-]{0,3}(?:of )?` + dcEnMonth + `(?: ?/ ?[^ \d]{2,12})?[ ,./-]{1,3}((?:19|20)\d\d)\b`), 3, 2, 1},
	{regexp.MustCompile(`\b` + dcEnMonth + `[ .]{1,2}(\d{1,2})(?:st|nd|rd|th)?[ ,]{1,2}((?:19|20)\d\d)\b`), 3, 1, 2},
	{regexp.MustCompile(`(\d{1,2})[ ,./-]{0,3}(?:من )?` + dcArMonth + `[ ,./-]{0,3}((?:19|20)\d\d)`), 3, 2, 1},
}

type dcDate struct {
	from, to int
	day      string
}

// dcDates finds the dates in a folded line. 03/04/2026 is the third of April; where that can't be, the
// month comes first.
func dcDates(low string) []dcDate {
	var out []dcDate
	for _, f := range dcDateForms {
		for _, m := range f.re.FindAllStringSubmatchIndex(low, -1) {
			part := func(i int) string { return low[m[2*i]:m[2*i+1]] }
			num := func(i int) int { n, _ := strconv.Atoi(part(i)); return n }
			y, d, mon := num(f.y), num(f.d), 0
			if s := part(f.m); s[0] >= '0' && s[0] <= '9' {
				if mon, _ = strconv.Atoi(s); mon > 12 && d <= 12 && f.d == 1 {
					mon, d = d, mon
				}
			} else if s[0] < 0x80 {
				mon = dcMonths[s[:3]]
			} else {
				mon = dcMonths[s]
			}
			if y < 100 {
				if y += 2000; y > 2079 {
					y -= 100
				}
			}
			t := time.Date(y, time.Month(mon), d, 0, 0, 0, 0, time.UTC)
			if mon < 1 || mon > 12 || d < 1 || y < 1900 || y > 2099 || t.Day() != d {
				continue
			}
			if slices.ContainsFunc(out, func(o dcDate) bool { return m[0] < o.to && o.from < m[1] }) {
				continue
			}
			out = append(out, dcDate{m[0], m[1], t.Format(dcDay)})
		}
	}
	slices.SortFunc(out, func(a, b dcDate) int { return cmp.Compare(a.from, b.from) })
	return out
}

var (
	reDcExpiry = regexp.MustCompile(`\b(?:valid (?:until|till|to|thru|through|up ?to)|expiry(?: date)?|expiration(?: date)?|expires?(?: on)?|date of expiry|exp\.? date|renew(?:al)? (?:by|before|date|on)|warranty (?:until|till|ends)|not valid after)\b|تاريخ (?:ال)?انتهاء|تنتهي|ينتهي|الانتهاء|صالحه? (?:حتي|لغايه|الي)|ساريه? (?:حتي|لغايه|الي)|انتهاء الصلاحيه`)
	reDcEnd    = regexp.MustCompile(`\b(?:end date|ends? on|ending(?: date)?|contract end|lease end|to date|termination date|until)\b|تاريخ النهايه|نهايه العقد|الي تاريخ|لغايه`)
	reDcDue    = regexp.MustCompile(`\b(?:due (?:date|on|by)|payment due|payable by|pay (?:by|before)|last (?:payment )?date|please pay by|submit by|deadline)\b|تاريخ (?:ال)?استحقاق|(?:اخر|اقصي) (?:موعد|تاريخ)|يستحق في`)
	reDcBirth  = regexp.MustCompile(`\b(?:birth|dob|born)\b|الميلاد|الولاده`)
	reDcFrom   = regexp.MustCompile(`\b(?:date of issue|issue date|issued(?: on)?|invoice date|bill date|statement date|purchased?(?: on| date)?|date of purchase|contract date|start date|commencement date|dated|order date|date)\b|تاريخ (?:ال)?(?:اصدار|فاتوره|عقد|شراء|بدايه)|بتاريخ|حرر في|التاريخ`)
	reDcRange  = regexp.MustCompile(`\b(?:to|until|till|through)\b|[-~]|الي|حتي|تنتهي`)
	reDcSpan   = regexp.MustCompile(`\b(?:(\d{1,3})|(one|two|three|five|ten))(?: \(\d+\))?[ -]?(years?|months?)\b`)
	reDcSpanAr = regexp.MustCompile(`(سنه واحده|سنتين|سنتان|سنه|(\d{1,3}) ?(?:سنوات|سنه|شهرا?|اشهر))`)
)

// dcUntil is the day something runs out, ends or has to be paid by.
func dcUntil(lines []dcLine, kind string, now time.Time) string {
	last := now.AddDate(60, 0, 0).Format(dcDay)
	good := func(d string) bool { return d > "1990" && d < last }
	best, weight := "", 0
	put := func(d string, w int) {
		if good(d) && w > weight {
			best, weight = d, w
		}
	}
	type rule struct {
		re *regexp.Regexp
		n  int
	}
	rules := []rule{{reDcExpiry, 5}, {reDcEnd, 4}}
	switch kind {
	case "bill", "tax", "school":
		rules = []rule{{reDcDue, 6}, {reDcExpiry, 3}}
	case "receipt", "statement", "manual":
		return ""
	case "other", "certificate", "medical", "travel":
		rules = []rule{{reDcExpiry, 5}, {reDcDue, 3}}
	}
	for i, l := range lines {
		if reDcBirth.MatchString(l.low) {
			continue
		}
		dates := dcDates(l.low)
		for _, r := range rules {
			for _, m := range r.re.FindAllStringIndex(l.low, -1) {
				if j := slices.IndexFunc(dates, func(d dcDate) bool { return d.from >= m[1] && d.from < m[1]+120 }); j >= 0 {
					put(dates[j].day, r.n)
					continue
				}
				if len(dates) > 0 { // in an Arabic table the date can stand before its name
					put(dates[len(dates)-1].day, r.n-1)
					continue
				}
				for _, next := range lines[i+1 : min(i+3, len(lines))] { // names in one line, their dates in the next
					if d := dcDates(next.low); len(d) > 0 && !reDcBirth.MatchString(next.low) {
						put(slices.MaxFunc(d, func(a, b dcDate) int { return cmp.Compare(a.day, b.day) }).day, r.n-1)
						break
					}
				}
			}
		}
		// from … to …
		if kind != "bill" && kind != "other" && kind != "travel" && len(dates) >= 2 && dates[0].day < dates[1].day && reDcRange.MatchString(l.low[dates[0].to:dates[1].from]) {
			put(dates[1].day, 3)
		}
	}
	if best != "" || kind != "warranty" && kind != "insurance" && kind != "tenancy" {
		return best
	}
	// "24 months warranty", counted from the day it was bought
	from := dcFirstDate(lines, now, "", false)
	t, err := time.Parse(dcDay, from)
	if err != nil {
		return ""
	}
	for _, l := range lines {
		if !strings.Contains(l.low, "warrant") && !strings.Contains(l.low, "guarant") && !strings.Contains(l.low, "ضمان") && !strings.Contains(l.low, "covered") && !strings.Contains(l.low, "مده") && !strings.Contains(l.low, "period") {
			continue
		}
		y, m := 0, 0
		if s := reDcSpan.FindStringSubmatch(l.low); s != nil {
			n, _ := strconv.Atoi(s[1])
			if n == 0 {
				n = map[string]int{"one": 1, "two": 2, "three": 3, "five": 5, "ten": 10}[s[2]]
			}
			if s[3][0] == 'y' {
				y = n
			} else {
				m = n
			}
		} else if s := reDcSpanAr.FindStringSubmatch(l.low); s != nil {
			n, _ := strconv.Atoi(s[2])
			switch {
			case n > 0 && strings.Contains(s[1], "ش"):
				m = n
			case n > 0:
				y = n
			case strings.HasPrefix(s[1], "سنت"):
				y = 2
			default:
				y = 1
			}
		}
		if y > 0 && y <= 30 || m > 0 && m <= 360 {
			return t.AddDate(y, m, 0).Format(dcDay)
		}
	}
	return ""
}

// dcFirstDate is the paper's own date. issued: only one that's called so.
func dcFirstDate(lines []dcLine, now time.Time, until string, issued bool) string {
	tomorrow, first := now.AddDate(0, 0, 1).Format(dcDay), ""
	for i, l := range lines {
		if reDcBirth.MatchString(l.low) {
			continue
		}
		dates := slices.DeleteFunc(dcDates(l.low), func(d dcDate) bool { return d.day > tomorrow || d.day == until })
		if len(dates) > 0 && first == "" && !reDcExpiry.MatchString(l.low) && !reDcDue.MatchString(l.low) {
			first = dates[0].day
		}
		for _, m := range reDcFrom.FindAllStringIndex(l.low, -1) {
			if reDcExpiry.MatchString(l.low[max(0, m[0]-12):m[1]]) || reDcDue.MatchString(l.low[max(0, m[0]-12):m[1]]) {
				continue
			}
			if j := slices.IndexFunc(dates, func(d dcDate) bool { return d.from >= m[1] && d.from < m[1]+80 }); j >= 0 {
				return dates[j].day
			}
			if len(dates) > 0 && !reDcExpiry.MatchString(l.low) {
				return dates[0].day
			}
			if len(dcDates(l.low)) == 0 && i+1 < len(lines) && !reDcBirth.MatchString(lines[i+1].low) {
				if d := dcDates(lines[i+1].low); len(d) > 0 && d[0].day <= tomorrow && d[0].day != until {
					return d[0].day
				}
			}
		}
	}
	if issued {
		return ""
	}
	return first
}

// ---------- the lines for machines on a passport or an ID card ----------

type dcMRZ struct{ kind, number, until string }

var reDcMRZ = regexp.MustCompile(`^[A-Z0-9<]{28,46}$`)

func dcCheckDigit(s string) byte {
	n := 0
	for i := range len(s) {
		v := 0
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			v = int(c - '0')
		case c >= 'A' && c <= 'Z':
			v = int(c-'A') + 10
		}
		n += v * [3]int{7, 3, 1}[i%3]
	}
	return byte('0' + n%10)
}

func dcMachineZone(lines []dcLine, now time.Time) dcMRZ {
	digits := strings.NewReplacer("O", "0", "I", "1", "S", "5", "B", "8", "Z", "2", "G", "6", "D", "0", "Q", "0")
	day := func(s string) string {
		t, err := time.Parse("060102", s)
		if err != nil {
			return ""
		}
		if t.Year() < now.Year()-60 { // Go reads 69 to 99 as the last century
			t = t.AddDate(100, 0, 0)
		}
		return t.Format(dcDay)
	}
	was := ""
	for _, l := range lines {
		s := strings.NewReplacer(" ", "", "«", "<<", "‹", "<", "≪", "<<", "€", "<").Replace(strings.ToUpper(strings.TrimSpace(l.s)))
		if !reDcMRZ.MatchString(s) || !strings.Contains(s, "<") {
			continue
		}
		if len(s) >= 28 && strings.HasPrefix(was, "P") && len(was) >= 40 { // a passport's second line
			num, until := s[:9], digits.Replace(s[21:28])
			if dcCheckDigit(num) == digits.Replace(s[9:10])[0] && dcCheckDigit(until[:6]) == until[6] {
				if d := day(until[:6]); d != "" {
					return dcMRZ{"passport", strings.Trim(num, "<"), d}
				}
			}
		}
		if len(s) >= 28 && len(s) <= 32 && was != "" && len(was) <= 32 && strings.ContainsAny(was[:1], "IAC") { // a card's second line
			until := digits.Replace(s[8:15])
			num, check := was[5:14], digits.Replace(was[14:15])[0]
			if dcCheckDigit(until[:6]) == until[6] && dcCheckDigit(num) == check {
				if d := day(until[:6]); d != "" {
					n := strings.Trim(num, "<")
					if more := strings.Trim(was[15:], "<"); len(more) >= 12 && strings.Trim(more, "0123456789") == "" { // some cards have the long number behind it
						n = more
					}
					return dcMRZ{"id", n, d}
				}
			}
		}
		was = s
	}
	return dcMRZ{}
}

// ---------- the amount, the number, the sender, a title ----------

var (
	reDcMoney = regexp.MustCompile(`\d{1,3}(?:[, ]\d{3})+(?:\.\d{1,3})?|\d{1,3}(?:\.\d{3})+,\d\d|\d+[.,]\d{1,3}|\d+`)
	reDcCoin  = regexp.MustCompile(`\b(aed|dhs?|usd|eur|gbp|sar|qar|kwd|bhd|omr|egp|inr|pkr|jod|chf|cad|aud|try)\b|[$€£]|درهم|ريال سعودي|ريال قطري|ريال عماني|دينار كويتي|دينار بحريني|جنيه|روبيه|يورو|دولار`)
	dcCoins   = map[string]string{"dh": "AED", "dhs": "AED", "درهم": "AED", "$": "USD", "€": "EUR", "£": "GBP", "ريال سعودي": "SAR", "ريال قطري": "QAR", "ريال عماني": "OMR", "دينار كويتي": "KWD", "دينار بحريني": "BHD", "جنيه": "EGP", "روبيه": "INR", "يورو": "EUR", "دولار": "USD"}
	dcSums    = []*regexp.Regexp{
		regexp.MustCompile(`\b(?:total amount due|amount due|total due|balance due|amount payable|total payable|net payable)\b|المبلغ (?:الاجمالي )?المستحق|صافي المبلغ`),
		regexp.MustCompile(`\b(?:grand total|total amount|invoice total|total price|total incl|total to pay|annual rent|yearly rent|contract value|total premium|amount paid|total paid)\b|المبلغ الاجمالي|الاجمالي|قيمه الايجار|قيمه العقد|المبلغ المدفوع`),
		regexp.MustCompile(`\b(?:total|premium|amount|sum)\b|المجموع|المبلغ`),
	}
)

func dcAmount(lines []dcLine) string {
	coin := func(s string) string {
		c := reDcCoin.FindString(s)
		if c == "" {
			return ""
		}
		return cmp.Or(dcCoins[c], strings.ToUpper(c))
	}
	usual := ""
	for _, l := range lines {
		if usual = coin(l.low); usual != "" {
			break
		}
	}
	number := func(low string) (string, float64) {
		for _, d := range slices.Backward(dcDates(low)) {
			low = low[:d.from] + " " + low[d.to:]
		}
		best, most, cents := "", 0.0, false
		for _, m := range reDcMoney.FindAllStringIndex(low, -1) {
			s := low[m[0]:m[1]]
			if strings.HasPrefix(low[m[1]:], "%") || strings.HasPrefix(low[m[1]:], " %") {
				continue
			}
			t := strings.ReplaceAll(s, " ", "")
			if i := strings.LastIndexAny(t, ".,"); i >= 0 && t[i] == ',' && len(t)-i <= 3 {
				t = strings.ReplaceAll(t[:i], ".", "") + "." + t[i+1:]
			}
			t = strings.ReplaceAll(t, ",", "")
			v, err := strconv.ParseFloat(t, 64)
			if err != nil || v <= 0 || v >= 1e10 {
				continue
			}
			if c := strings.Contains(t, "."); c && !cents || c == cents && v > most {
				best, most, cents = t, v, c
			}
		}
		return best, most
	}
	for _, re := range dcSums {
		var got string
		var most float64
		sure := false // it has cents, or its currency beside it; a bare figure may be anything
		for i, l := range lines {
			m := re.FindStringIndex(l.low)
			if m == nil {
				continue
			}
			s, v := number(l.low[m[1]:])
			money := coin(l.low)
			if s == "" {
				s, v = number(l.low[:m[0]])
			}
			if s == "" && i+1 < len(lines) {
				if s, v = number(lines[i+1].low); money == "" {
					money = coin(lines[i+1].low)
				}
				if s != "" && !strings.Contains(s, ".") && money == "" { // just some number of the next line
					s = ""
				}
			}
			now := strings.Contains(s, ".") || money != ""
			if money = cmp.Or(money, usual); s == "" || money == "" || sure && !now || sure == now && v < most {
				continue
			}
			got, most, sure = money+" "+s, v, now
		}
		if got != "" {
			return got
		}
	}
	return ""
}

var dcNumbers = map[string]string{
	"passport": `passport|جواز(?: ال)?سفر`, "id": `id|identity|card|الهويه|البطاقه`, "visa": `visa|permit|file|uid|التاشيره|الاقامه`, "car": `licen[cs]e|plate|chassis|traffic (?:code|file)|t\.?c\.?|اللوحه|الرخصه`,
	"insurance": `policy|الوثيقه`, "tenancy": `contract|العقد`, "contract": `contract|agreement|العقد`, "bill": `account|invoice|bill|customer|الحساب|الفاتوره`, "receipt": `receipt|invoice|order|الايصال|الفاتوره`,
	"statement": `account|iban|الحساب`, "warranty": `serial|التسلسلي`, "certificate": `certificate|registration|الشهاده`, "travel": `booking reference|booking|pnr|reservation|ticket`, "medical": `file|patient|mrn|prescription`, "tax": `trn|registration`, "school": `student`,
}

var dcNumberForms = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for k, s := range dcNumbers {
		out[k] = regexp.MustCompile(`(?:^|[^a-z\x{600}-\x{6ff}])(?:رقم )?(?:` + s + `)(?: (?:no|number|num|id|code|ref|reference|رقم))?\.?(?: ?\([^)]{1,20}\))? ?[:#./]* ?([a-z]{0,6}[-/ ]?\d[a-z0-9]*(?:[-/][a-z0-9]+| [a-z0-9]*\d[a-z0-9]*){0,6})`)
	}
	return out
}()

func dcNumber(lines []dcLine, kind string) string {
	re := dcNumberForms[kind]
	if re == nil {
		return ""
	}
	for _, l := range lines {
		for _, m := range re.FindAllStringSubmatchIndex(l.low, -1) {
			for _, d := range dcDates(l.low) { // "account number … bill date 03/12/2026"
				if m[2] < d.to && d.from < m[3] {
					m[3] = d.from
				}
			}
			if m[3] <= m[2] {
				continue
			}
			s := strings.Trim(l.s[l.at[m[2]]:l.at[m[3]]], " -/.")
			if n := strings.Count(strings.Map(func(r rune) rune {
				if r >= '0' && r <= '9' {
					return 'n'
				}
				return ' '
			}, foldText(s)), "n"); n >= 4 && len(s) <= 40 {
				return strings.Join(strings.Fields(s), " ")
			}
		}
	}
	return ""
}

var (
	reDcFirm = regexp.MustCompile(`\b(?:llc|l\.l\.c|ltd|limited|inc|gmbh|company|corporation|bank|insurance company|hospital|clinic|municipality|authority|university|school|academy|telecom|electricity|water|airlines?|airways|ministry|department|pharmacy|hotel|trading|electronics)\b|شركه|بنك|مصرف|هييه|هيئه|بلديه|وزاره|مستشفي|جامعه|مدرسه|صيدليه|موسسه`)
	reDcTag  = regexp.MustCompile(`^(?:seller|sold by|from|issued by|issuer|company|vendor|supplier|merchant|landlord|insurer|bank|provider|البايع|الشركه|من|صادر عن)(?: name)? ?[:：] ?`)
	reDcGap  = regexp.MustCompile(`\s{3,}|\t|\|`)
)

func dcTidy(s string) string {
	return strings.TrimFunc(plLine(s, 80), func(r rune) bool {
		return !wordRune(r) && !strings.ContainsRune(".()&'\"", r)
	})
}

// dcWho is who it's from: a name you used before, or the first that looks like a company's.
func dcWho(lines []dcLine, whos []string) string {
	for _, w := range whos {
		f := foldText(w)
		if utf8.RuneCountInString(f) < 3 {
			continue
		}
		x := findWord{s: f, start: true}
		for _, l := range lines[:min(len(lines), 60)] {
			if _, b := x.at(l.low, 0); b >= 0 {
				if r, _ := utf8.DecodeRuneInString(l.low[b:]); b == len(l.low) || !wordRune(r) {
					return w
				}
			}
		}
	}
	n := 0
	for _, l := range lines {
		if len(l.low) < 4 {
			continue
		}
		if n++; n > 25 {
			break
		}
		if m := reDcTag.FindStringIndex(l.low); m != nil && m[1] < len(l.low) {
			part := reDcGap.Split(l.s[l.at[m[1]]:], 2)[0]
			if s := dcTidy(part); utf8.RuneCountInString(s) > 2 && len(dcDates(foldText(s))) == 0 {
				return s
			}
		}
		if n > 12 {
			continue
		}
		for _, part := range reDcGap.Split(l.s, -1) {
			low := foldText(part)
			if reDcFirm.MatchString(low) && len(strings.Fields(low)) <= 7 && !strings.Contains(low, ":") && len(dcDates(low)) == 0 && !dcSentence(low) {
				if s := dcTidy(part); utf8.RuneCountInString(s) > 3 {
					return s
				}
			}
		}
	}
	return ""
}

var reDcSentence = regexp.MustCompile(`\b(?:please|your|this|will|has|been|you|we|our|are|is|was)\b|يرجي|يمكن|[.;,] `)

func dcSentence(low string) bool {
	return reDcSentence.MatchString(low) || reDcKindTitle.MatchString(low)
}

// a heading such as "Insurance certificate" or "فاتورة الكهرباء" names the paper, not who sent it
var reDcKindTitle = regexp.MustCompile(`\b(?:certificate|invoice|bill|receipt|statement|contract|agreement|report|card|licen[cs]e|policy schedule)\b|فاتوره|شهاده|عقد|كشف|بطاقه|رخصه|وثيقه|ايصال`)

var reDcScanName = regexp.MustCompile(`(?i)^(?:img|image|scan|scanned|dsc|dscn|pxl|photo|doc|document|file|screenshot|adobe scan|camscanner|untitled|whatsapp image|unnamed|front|back|page|download|attachment|new doc)?[\s_\-.()]*[\d\s_\-.:()tT]*(?:at)?[\d\s_\-.:()]*(?:am|pm)?$|^[0-9a-f-]{16,}$`)

// dcTitle: what the file is called if somebody gave it a name, or else what the paper says it is.
func dcTitle(lines []dcLine, file string, g dcGuess) string {
	base := file
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	if n := strings.TrimSpace(strings.Join(strings.FieldsFunc(base, func(r rune) bool { return r == '_' || unicode.IsSpace(r) }), " ")); n != "" && !reDcScanName.MatchString(base) {
		if !strings.Contains(n, " ") {
			n = strings.ReplaceAll(n, "-", " ")
		}
		return plLine(n, 120)
	}
	n := 0
	for _, l := range lines { // a heading such as "Warranty certificate"
		if len(l.low) < 4 {
			continue
		}
		if n++; n > 8 {
			break
		}
		for _, part := range reDcGap.Split(l.s, -1) {
			low := foldText(part)
			if words := len(strings.Fields(low)); words >= 2 && words <= 7 && !strings.Contains(low, ":") && reDcKindTitle.MatchString(low) && !reDcSentence.MatchString(low) && len(dcDates(low)) == 0 && strings.IndexFunc(low, unicode.IsDigit) < 0 {
				s := dcTidy(part)
				if g.Who != "" && !strings.Contains(foldText(s), foldText(g.Who)) {
					s += ", " + g.Who
				}
				return plLine(s, 120)
			}
		}
	}
	if g.Kind != "other" {
		s := dcKindOf(g.Kind).Name
		if g.Who != "" {
			s += ", " + g.Who
		}
		return s
	}
	if g.Who != "" {
		return g.Who
	}
	for _, l := range lines[:min(len(lines), 12)] { // the first line that's made of words
		s := dcTidy(l.s)
		letters := 0
		for _, r := range s {
			if unicode.IsLetter(r) {
				letters++
			}
		}
		if len(strings.Fields(s)) >= 2 && letters*10 >= utf8.RuneCountInString(s)*7 {
			return s
		}
	}
	return plLine(base, 120)
}
