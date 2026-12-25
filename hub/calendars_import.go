package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"strings"
	"sync"
)

// Bringing in a calendar (.ics) or contacts (.vcf) file, from Nextcloud, Google, an iPhone or
// another program. It always becomes a new calendar or address book, so nothing you have is changed,
// and deleting the new one undoes it.
//
// Radicale refuses a whole file when it can't read one entry of it, such as an event with a broken
// date. So the hub takes the file apart itself: it sends everything at once first, and if that's
// refused, entry by entry, and names the ones that couldn't be read.

type calEntry struct {
	uid, title string
	text       string // its lines, each ending in \r\n
}

type calFile struct {
	kind, name, color string
	zones             string // the time zones, which each event needs next to it
	entries           []calEntry
}

// calLines gives a file's lines with folded ones put together again, and each as it was in raw.
func calLines(b []byte) (raw, whole []string) {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	for l := range strings.SplitSeq(string(b), "\n") {
		l = strings.TrimRight(l, "\r")
		if n := len(whole); n > 0 && l != "" && (l[0] == ' ' || l[0] == '\t') {
			raw[n-1] += "\r\n" + l
			whole[n-1] += l[1:]
			continue
		}
		if strings.TrimSpace(l) != "" {
			raw, whole = append(raw, l), append(whole, l)
		}
	}
	return raw, whole
}

// calProp splits "SUMMARY;LANGUAGE=en:Lunch" into SUMMARY and Lunch.
func calProp(l string) (name, value string) {
	i, quoted := 0, false
	for ; i < len(l) && (quoted || l[i] != ':'); i++ {
		if l[i] == '"' {
			quoted = !quoted
		}
	}
	if i == len(l) {
		return "", ""
	}
	name, _, _ = strings.Cut(l[:i], ";")
	if _, n, ok := strings.Cut(name, "."); ok { // item1.TEL in contacts
		name = n
	}
	return strings.ToUpper(strings.TrimSpace(name)), strings.TrimSpace(l[i+1:])
}

var calUnescape = strings.NewReplacer(`\n`, " ", `\N`, " ", `\,`, ",", `\;`, ";", `\\`, `\`)

func readCalFile(b []byte) (calFile, error) {
	raw, whole := calLines(b)
	var f calFile
	if len(whole) > 0 {
		switch _, v := calProp(whole[0]); strings.ToUpper(v) {
		case "VCALENDAR":
			f.kind = "calendar"
		case "VCARD":
			f.kind = "contacts"
		}
	}
	if f.kind == "" || !strings.HasPrefix(strings.ToUpper(whole[0]), "BEGIN:") {
		return f, errors.New("this isn't a calendar (.ics) or contacts (.vcf) file")
	}
	top := 1 // how deep an entry's own lines are: a contact stands alone, an event is in a VCALENDAR
	if f.kind == "calendar" {
		top = 2
	}
	depth, comp := 0, ""
	var cur calEntry
	var lines strings.Builder
	at := map[string]int{} // an event and its changed dates share a UID, and belong together
	zones := map[string]bool{}
	for i, l := range whole {
		name, value := calProp(l)
		if name == "BEGIN" {
			if depth++; depth == top {
				comp, cur = strings.ToUpper(value), calEntry{}
				lines.Reset()
			}
		}
		if depth >= top {
			lines.WriteString(raw[i] + "\r\n")
		}
		if depth == top {
			switch name {
			case "UID":
				cur.uid = value
			case "SUMMARY", "FN":
				cur.title = cmp.Or(cur.title, calUnescape.Replace(value))
			case "TZID":
				if comp == "VTIMEZONE" {
					cur.uid = value
				}
			}
		} else if depth == 1 {
			switch name {
			case "X-WR-CALNAME", "NAME":
				f.name = cmp.Or(f.name, calUnescape.Replace(value))
			case "X-APPLE-CALENDAR-COLOR", "COLOR":
				f.color = cmp.Or(f.color, reColor.FindString(value))
			}
		}
		if name != "END" {
			continue
		}
		if depth == top {
			switch text := lines.String(); {
			case comp == "VTIMEZONE":
				if !zones[cur.uid] {
					zones[cur.uid] = true
					f.zones += text
				}
			case f.kind == "calendar" && comp != "VEVENT" && comp != "VTODO" && comp != "VJOURNAL": // VFREEBUSY and the like
			default:
				if cur.uid == "" {
					cur.uid = randHex(16)
					head, rest, _ := strings.Cut(text, "\r\n")
					text = head + "\r\nUID:" + cur.uid + "\r\n" + rest
				}
				cur.text = text
				if j, ok := at[cur.uid]; ok && f.kind == "calendar" {
					f.entries[j].text += text
				} else {
					at[cur.uid] = len(f.entries)
					f.entries = append(f.entries, cur)
				}
			}
		}
		if depth--; depth < 0 {
			return f, errors.New("this file is damaged: an entry ends that never began")
		}
	}
	if depth != 0 {
		return f, errors.New("this file is damaged: it stops in the middle of an entry")
	}
	if len(f.entries) == 0 {
		return f, errors.New("there's nothing in this file")
	}
	return f, nil
}

// file puts entries together again as a file.
func (f calFile) file(list ...calEntry) []byte {
	var b bytes.Buffer
	if f.kind == "calendar" {
		b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//S71 Hub//Import//EN\r\n" + f.zones)
	}
	for _, e := range list {
		b.WriteString(e.text)
	}
	if f.kind == "calendar" {
		b.WriteString("END:VCALENDAR\r\n")
	}
	return b.Bytes()
}

type calImport struct {
	ID    string   `json:"id"`
	Kind  string   `json:"kind"`
	Name  string   `json:"name"`
	Total int      `json:"total"`
	Done  int      `json:"done"`
	Bad   []string `json:"bad"` // the names of those that couldn't be read
}

func (c *Calendars) bringIn(ctx context.Context, b []byte, name string) (calImport, error) {
	f, err := readCalFile(b)
	if err != nil {
		return calImport{}, err
	}
	if name, err = calName(cmp.Or(f.name, name, map[string]string{"calendar": "Calendar", "contacts": "Contacts"}[f.kind])); err != nil {
		name = trimTo(name, 80)
	}
	it := CalItem{ID: randHex(8), Kind: f.kind, Name: cmp.Or(name, "Brought in"), owner: c.owner}
	typ := map[string]string{"calendar": "text/calendar; charset=utf-8", "contacts": "text/vcard; charset=utf-8"}[f.kind]
	res := calImport{ID: it.ID, Kind: it.Kind, Name: it.Name, Total: len(f.entries), Bad: []string{}}

	code, _, err := c.do(ctx, c.owner, "PUT", it.path(), typ, f.file(f.entries...))
	if err != nil {
		return res, err
	}
	if code < 300 {
		if err := c.rename(ctx, it, it.Name, f.color); err != nil {
			return res, err
		}
		res.Done = c.count(it.ID)
		return res, nil
	}

	made, err := c.create(ctx, it.Kind, it.Name, f.color)
	if err != nil {
		return res, err
	}
	res.ID = made.ID
	refused := make([]bool, len(f.entries))
	var wg sync.WaitGroup
	var away error
	var mu sync.Mutex
	next := make(chan int)
	for range 4 {
		wg.Go(func() {
			for i := range next {
				code, _, err := c.do(ctx, c.owner, "PUT", made.path()+randHex(16)+made.ext(), typ, f.file(f.entries[i]))
				refused[i] = code >= 300
				if err != nil {
					mu.Lock()
					away = err
					mu.Unlock()
				}
			}
		})
	}
	for i := range f.entries {
		next <- i
	}
	close(next)
	wg.Wait()
	if away != nil {
		return res, errors.New("the calendar server stopped answering halfway: delete the new one and try again")
	}
	for i, no := range refused {
		if no {
			res.Bad = append(res.Bad, trimTo(cmp.Or(f.entries[i].title, "(no name)"), 100))
		}
	}
	res.Done = c.count(made.ID)
	return res, nil
}
