package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------- photos made here ----------

type exifIn struct {
	taken, offset    string
	lat, lon         float64
	gpsDate, gpsTime string // UTC
	note             string // makes two files different
}

type byteOrder interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

// exifTable writes an Exif table by hand, in the byte order given.
func exifTable(o byteOrder, in exifIn) []byte {
	type tag struct {
		id, typ uint16
		n       uint32
		v       []byte
	}
	u32 := func(v ...uint32) (b []byte) {
		for _, x := range v {
			b = o.AppendUint32(b, x)
		}
		return
	}
	text := func(id uint16, s string) tag { return tag{id, 2, uint32(len(s) + 1), append([]byte(s), 0)} }
	deg := func(id uint16, v float64) tag {
		v = math.Abs(v)
		d, m := math.Floor(v), math.Mod(v, 1)*60
		return tag{id, 5, 3, u32(uint32(d), 1, uint32(m), 1, uint32(math.Round(math.Mod(m, 1)*60*1000)), 1000)}
	}
	var out bytes.Buffer
	if o.String() == binary.BigEndian.String() {
		out.WriteString("MM\x00\x2a")
	} else {
		out.WriteString("II\x2a\x00")
	}
	out.Write(u32(8))
	write := func(at uint32, tags []tag) []byte { // a table and what didn't fit into it
		b := o.AppendUint16(nil, uint16(len(tags)))
		extra := []byte{}
		after := at + 2 + uint32(12*len(tags)) + 4
		for _, t := range tags {
			b = o.AppendUint16(b, t.id)
			b = o.AppendUint16(b, t.typ)
			b = o.AppendUint32(b, t.n)
			if len(t.v) <= 4 {
				b = append(b, append(t.v, make([]byte, 4-len(t.v))...)...)
			} else {
				b = o.AppendUint32(b, after+uint32(len(extra)))
				extra = append(extra, t.v...)
			}
		}
		return append(append(b, 0, 0, 0, 0), extra...)
	}
	var cam, gps []tag
	if in.taken != "" {
		cam = append(cam, text(0x9003, in.taken))
	}
	if in.offset != "" {
		cam = append(cam, text(0x9011, in.offset))
	}
	cam = append(cam, text(0x9286, "note "+in.note))
	if in.lat != 0 || in.lon != 0 {
		ns, ew := "N", "E"
		if in.lat < 0 {
			ns = "S"
		}
		if in.lon < 0 {
			ew = "W"
		}
		gps = append(gps, text(1, ns), deg(2, in.lat), text(3, ew), deg(4, in.lon))
	}
	if in.gpsTime != "" {
		var h, m, s uint32
		fmt.Sscanf(in.gpsTime, "%d:%d:%d", &h, &m, &s)
		gps = append(gps, tag{7, 5, 3, u32(h, 1, m, 1, s, 1)}, text(29, in.gpsDate))
	}
	main := func(a, b uint32) []byte {
		t := []tag{{0x8769, 4, 1, u32(a)}}
		if len(gps) > 0 {
			t = append(t, tag{0x8825, 4, 1, u32(b)})
		}
		return write(8, t)
	}
	n := uint32(len(main(0, 0)))
	c := write(8+n, cam)
	out.Write(main(8+n, 8+n+uint32(len(c))))
	out.Write(c)
	out.Write(write(8+n+uint32(len(c)), gps))
	return out.Bytes()
}

func jpegOf(in exifIn) []byte {
	x := append([]byte("Exif\x00\x00"), exifTable(binary.LittleEndian, in)...)
	b := []byte{0xff, 0xd8, 0xff, 0xe0, 0, 4, 0, 0, 0xff, 0xe1}
	b = binary.BigEndian.AppendUint16(b, uint16(len(x)+2))
	b = append(b, x...)
	return append(b, append([]byte{0xff, 0xda, 0, 2}, []byte(in.note)...)...)
}

func boxOf(kind string, parts ...[]byte) []byte {
	in := bytes.Join(parts, nil)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(in)+8)), kind...), in...)
}

func b16(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
func b32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

func heicOf(in exifIn) []byte {
	x := append(b32(6), append([]byte("Exif\x00\x00"), exifTable(binary.BigEndian, in)...)...)
	head := boxOf("ftyp", []byte("heic\x00\x00\x00\x00mif1heic"))
	meta := func(at uint32) []byte {
		infe := boxOf("infe", []byte{2, 0, 0, 0}, b16(7), b16(0), []byte("Exif\x00"))
		iloc := boxOf("iloc", []byte{0, 0, 0, 0, 0x44, 0x00}, b16(1), b16(7), b16(0), b16(1), b32(at), b32(uint32(len(x))))
		return boxOf("meta", []byte{0, 0, 0, 0}, boxOf("iinf", []byte{0, 0, 0, 0}, b16(1), infe), iloc)
	}
	at := uint32(len(head) + len(meta(0)) + 8)
	return slices.Concat(head, meta(at), boxOf("mdat", x))
}

func pngOf(in exifIn) []byte {
	return slices.Concat([]byte("\x89PNG\r\n\x1a\n"), b32(4), []byte("tEXtabcd"), b32(0), b32(uint32(len(exifTable(binary.LittleEndian, in)))), []byte("eXIf"), exifTable(binary.LittleEndian, in), b32(0))
}

func webpOf(in exifIn) []byte {
	x := exifTable(binary.LittleEndian, in)
	return slices.Concat([]byte("RIFF\x00\x00\x00\x00WEBPVP8 \x03\x00\x00\x00abc\x00EXIF"), binary.LittleEndian.AppendUint32(nil, uint32(len(x))), x)
}

// movOf is a video: its time in UTC, where it was, and Apple's own note of the time with its zone.
func movOf(at time.Time, where, apple, note string) []byte {
	v := boxOf("mvhd", []byte{0, 0, 0, 0}, b32(uint32(at.Unix()+2082844800)), b32(0), b32(1000), b32(3000), make([]byte, 80))
	parts := [][]byte{v}
	if where != "" {
		parts = append(parts, boxOf("udta", boxOf("\xa9xyz", b16(uint16(len(where))), b16(0), []byte(where))))
	}
	if apple != "" {
		key := boxOf("mdta", []byte("com.apple.quicktime.creationdate"))
		val := boxOf(string(b32(1)), boxOf("data", b32(1), b32(0), []byte(apple)))
		parts = append(parts, boxOf("meta", boxOf("hdlr", make([]byte, 24)), boxOf("keys", b32(0), b32(1), key), boxOf("ilst", val)))
	}
	return slices.Concat(boxOf("ftyp", []byte("qt  \x00\x00\x00\x00qt  ")), boxOf("mdat", []byte(note)), boxOf("moov", parts...))
}

func TestReadPhoto(t *testing.T) {
	dir := t.TempDir()
	dubai := exifIn{taken: "2026:12:25 13:05:11", offset: "+04:00", lat: 25.1972, lon: 55.2744}
	rio := exifIn{taken: "2026:07:01 09:00:00", lat: -22.95, lon: -43.21, gpsDate: "2026:07:01", gpsTime: "12:00:20"}
	at := time.Date(2026, 12, 25, 9, 5, 11, 0, time.UTC)
	loci := boxOf("loci", []byte{0, 0, 0, 0, 0, 0, 0, 0}, b32(3622463), b32(1651324), b32(0), []byte("earth\x00\x00"))
	for name, c := range map[string]struct {
		b        []byte
		wall, at string
		lat, lon float64
	}{
		"a.jpg":      {jpegOf(dubai), "2026-12-25 13:05:11", "2026-12-25 09:05:11", 25.1972, 55.2744},
		"a.heic":     {heicOf(dubai), "2026-12-25 13:05:11", "2026-12-25 09:05:11", 25.1972, 55.2744},
		"a.png":      {pngOf(dubai), "2026-12-25 13:05:11", "2026-12-25 09:05:11", 25.1972, 55.2744},
		"a.webp":     {webpOf(dubai), "2026-12-25 13:05:11", "2026-12-25 09:05:11", 25.1972, 55.2744},
		"a.dng":      {exifTable(binary.BigEndian, dubai), "2026-12-25 13:05:11", "2026-12-25 09:05:11", 25.1972, 55.2744},
		"zone.jpg":   {jpegOf(rio), "2026-07-01 09:00:00", "2026-07-01 12:00:00", -22.95, -43.21}, // the zone from GPS time
		"clock.jpg":  {jpegOf(exifIn{taken: "2026:12:25 13:05:11"}), "2026-12-25 13:05:11", "", 0, 0},
		"never.jpg":  {jpegOf(exifIn{taken: "2000:01:01 00:03:00"}), "", "", 0, 0}, // a clock that was never set
		"zeros.jpg":  {jpegOf(exifIn{taken: "0000:00:00 00:00:00"}), "", "", 0, 0},
		"future.jpg": {jpegOf(exifIn{taken: "2099:01:02 00:00:00"}), "", "", 0, 0},
		"a.mp4":      {movOf(at, "+25.1972+055.2744/", "", ""), "", "2026-12-25 09:05:11", 25.1972, 55.2744},
		"apple.mov":  {movOf(at, "", "2026-12-25T13:05:11+0400", ""), "2026-12-25 13:05:11", "2026-12-25 09:05:11", 0, 0},
		"3gpp.mp4":   {slices.Concat(boxOf("ftyp", []byte("3gp4\x00\x00\x00\x00")), boxOf("moov", boxOf("udta", loci))), "", "", 25.1972, 55.2744},
		"empty.jpg":  {nil, "", "", 0, 0},
		"text.jpg":   {[]byte("this is not a photo at all"), "", "", 0, 0},
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, c.b, 0o644); err != nil {
			t.Fatal(err)
		}
		f, err := readPhoto(p)
		show := func(t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.Format(time.DateTime)
		}
		if err != nil || show(f.Wall) != c.wall || show(f.At) != c.at || math.Abs(f.Lat-c.lat) > 1e-4 || math.Abs(f.Lon-c.lon) > 1e-4 || f.Placed != (c.lat != 0) {
			t.Errorf("%s: %+v %v", name, f, err)
		}
		// Cut off anywhere, or with any byte wrong, it may find nothing, but never fails.
		for i := range c.b {
			_ = os.WriteFile(p, c.b[:i], 0o644)
			_, _ = readPhoto(p)
			broken := slices.Clone(c.b)
			broken[i] ^= 0xff
			_ = os.WriteFile(p, broken, 0o644)
			_, _ = readPhoto(p)
		}
	}
}

func TestPhotoNameDates(t *testing.T) {
	for name, want := range map[string]string{
		"IMG_20261225_130511.jpg":                    "2026-12-25 13:05:11",
		"IMG_20261225_130511_1.jpg":                  "2026-12-25 13:05:11",
		"IMG_20261225_130511123.jpg":                 "2026-12-25 13:05:11",
		"VID-20261225-WA0003.mp4":                    "2026-12-25 00:00:00",
		"WhatsApp Image 2026-12-25 at 13.05.11.jpeg": "2026-12-25 13:05:11",
		"Screenshot_2026-12-25-13-05-11.png":         "2026-12-25 13:05:11",
		"2026-12-25 13.05.11.jpg":                    "2026-12-25 13:05:11",
		"signal-2026-12-25-130511.jpg":               "2026-12-25 13:05:11",
		"PXL_20261225_090511123.jpg":                 "2026-12-25 09:05:11", // UTC
		"FB_IMG_1766653511000.jpg":                   "2025-12-25 09:05:11", // UTC
		"IMG_1234.jpg":                               "",
		"20261325_130511.jpg":                        "",
		"2026-02-31.jpg":                             "",
		"DSC20261.jpg":                               "",
		"4915112345678.jpg":                          "",
		"20991225_130511.jpg":                        "",
	} {
		f, ok := nameFacts(name)
		got := ""
		if ok {
			got = f.any().Format(time.DateTime)
		}
		if got != want {
			t.Errorf("%s: %q, not %q", name, got, want)
		}
	}
}

func TestTowns(t *testing.T) {
	l, err := readTowns()
	if err != nil || len(l.towns) < 80_000 {
		t.Fatalf("%d towns: %v", len(l.towns), err)
	}
	for _, c := range []struct {
		lat, lon            float64
		town, country, zone string
	}{
		{25.0805, 55.1403, "Dubai", "United Arab Emirates", "Asia/Dubai"}, // the Marina
		{24.4672, 54.6031, "Abu Dhabi", "United Arab Emirates", "Asia/Dubai"},
		{25.3463, 55.4209, "Sharjah", "United Arab Emirates", "Asia/Dubai"},
		{48.8584, 2.2945, "Paris", "France", "Europe/Paris"},
		{51.5007, -0.1246, "London", "United Kingdom", "Europe/London"},
		{43.7384, 7.4246, "Monaco", "Monaco", "Europe/Monaco"},
		{35.6586, 139.7454, "Tokyo", "Japan", "Asia/Tokyo"},
		{-22.9519, -43.2105, "Rio de Janeiro", "Brazil", "America/Sao_Paulo"},
		{21.5, 54.5, "", "Saudi Arabia", "Asia/Riyadh"}, // the Empty Quarter
	} {
		s, ok := l.at(c.lat, c.lon)
		if !ok || s.Town != c.town || c.town != "" && (s.Country != c.country || s.Zone == nil || s.Zone.String() != c.zone) {
			t.Errorf("%v: %+v", c, s)
		}
	}
	if s, ok := l.at(-40, -120); ok {
		t.Errorf("the open sea is %+v", s)
	}
	if _, ok := l.at(0, 179.9999); ok != func() bool { _, ok := l.at(0, -179.9999); return ok }() {
		t.Error("the two sides of the date line differ")
	}
}

// ---------- the folder ----------

type photoTry struct {
	t    *testing.T
	p    *Photos
	base string
	at   time.Time
}

func newPhotoTry(t *testing.T) *photoTry { return photoTryOn(t, testHub(t)) }

func photoTryOn(t *testing.T, h *Hub) *photoTry {
	t.Helper()
	dubai, err := time.LoadLocation("Asia/Dubai")
	if err != nil {
		t.Fatal(err)
	}
	share := t.TempDir()
	t.Setenv("SHELF_ROOT", share)
	h.cfg.AppKey = strings.Repeat("k", 64)
	p := newPhotos(h)
	h.photos = p
	e := &photoTry{t: t, p: p, base: filepath.Join(share, "Photos"), at: time.Now()}
	p.now, p.zone = func() time.Time { return e.at }, dubai
	p.where = func(time.Time) (float64, float64, float64, bool) { return 0, 0, 0, false }
	if err := p.make("Photos"); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *photoTry) drop(name string, b []byte) {
	e.t.Helper()
	p := filepath.Join(e.base, photoDrop, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o775); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// go lets a minute pass, so what was dropped is still, and sorts.
func (e *photoTry) sort() {
	e.p.round()
	e.at = e.at.Add(61 * time.Second)
	e.p.round()
}

// all lists every file below the photo folder.
func (e *photoTry) all() []string {
	out := []string{}
	_ = filepath.WalkDir(e.base, func(at string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(e.base, at)
			out = append(out, rel)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

func (e *photoTry) want(what string, files ...string) {
	e.t.Helper()
	slices.Sort(files)
	if got := e.all(); !slices.Equal(got, files) {
		e.t.Errorf("%s:\n  %s\nnot\n  %s", what, strings.Join(got, "\n  "), strings.Join(files, "\n  "))
	}
}

func (e *photoTry) choose(id string, on bool) {
	e.t.Helper()
	if err := e.p.h.store.Update(func(st *State) error {
		for _, c := range photoChoices() {
			if c.ID == id {
				c.set(&st.Photos, on)
				return nil
			}
		}
		return fmt.Errorf("no choice %q", id)
	}); err != nil {
		e.t.Fatal(err)
	}
}

var dubaiPhoto = exifIn{taken: "2026:12:25 13:05:11", offset: "+04:00", lat: 25.1972, lon: 55.2744}

func TestPhotosSorted(t *testing.T) {
	e := newPhotoTry(t)
	noon := time.Date(2026, 12, 25, 21, 30, 0, 0, time.UTC) // already the 26th in Dubai
	e.drop("IMG_1234.jpg", jpegOf(dubaiPhoto))
	e.drop("Phone/DCIM/IMG_1.HEIC", heicOf(dubaiPhoto))
	e.drop("Phone/DCIM/IMG_1.MOV", movOf(noon.Add(-12*time.Hour), "", "", "live"))
	e.drop("Phone/DCIM/IMG_1.AAE", []byte("<edits/>"))
	e.drop("clip.mp4", movOf(noon, "+48.8584+002.2945/", "", "eiffel")) // 22:30 in Paris
	e.drop("late.mp4", movOf(noon, "", "", "home"))                     // 1:30 the next day at home
	e.drop("nowhere.jpg", jpegOf(exifIn{taken: "2026:12:24 08:00:00"}))
	e.drop("IMG-20261220-WA0001.jpg", jpegOf(exifIn{}))
	e.drop("mystery.jpg", jpegOf(exifIn{note: "mystery"}))
	e.drop("notes.txt", []byte("not a photo"))
	e.drop(".DS_Store", []byte("x"))
	e.drop("half.jpg.part", []byte("x"))
	e.p.round()
	if n := len(e.all()); n != 12 {
		t.Fatalf("sorted before the files were still: %q", e.all())
	}
	e.sort()
	e.want("sorted",
		"Library/2026/2026-12-25 Dubai/IMG_1234.jpg",
		"Library/2026/2026-12-25 Dubai/IMG_1.HEIC", "Library/2026/2026-12-25 Dubai/IMG_1.MOV", "Library/2026/2026-12-25 Dubai/IMG_1.AAE",
		"Library/2026/2026-12-25 Paris/clip.mp4",
		"Library/2026/2026-12-26/late.mp4",
		"Library/2026/2026-12-24/nowhere.jpg",
		"Library/2026/2026-12-20/IMG-20261220-WA0001.jpg", "Library/2026/2026-12-20/IMG-20261220-WA0001.jpg.xmp",
		"Needs a look/mystery.jpg", "Needs a look/notes.txt",
		"Drop here/.DS_Store", "Drop here/half.jpg.part")
	if b, _ := os.ReadFile(filepath.Join(e.base, "Library/2026/2026-12-25 Dubai/IMG_1234.jpg")); !bytes.Equal(b, jpegOf(dubaiPhoto)) {
		t.Error("a photo was changed")
	}
	if _, err := os.Stat(filepath.Join(e.base, "Drop here/Phone")); err != nil {
		t.Error("the phone's own folder went too")
	}
	if _, err := os.Stat(filepath.Join(e.base, "Drop here/Phone/DCIM")); err == nil {
		t.Error("an emptied folder stayed")
	}
	if fi, _ := os.Stat(filepath.Join(e.base, "Library/2026")); fi.Mode().Perm() != 0o775 {
		t.Errorf("the year's folder is %v", fi.Mode())
	}
	look := e.p.looks()
	if len(look) != 2 || !strings.Contains(look[0].Why, "no date") || !strings.Contains(look[1].Why, "isn't a photo") {
		t.Errorf("needs a look: %+v", look)
	}

	// The day from you.
	if _, err := e.p.sortLooked([]string{"mystery.jpg"}, "2019-08-03", "Grandma's / garden"); err != nil {
		t.Fatal(err)
	}
	if !photoTaken(filepath.Join(e.base, "Library/2019/2019-08-03 Grandma's garden/mystery.jpg")) {
		t.Errorf("after the day was given: %q", e.all())
	}
	if _, err := e.p.sortLooked([]string{"mystery.jpg"}, "2019-08-03", ""); err == nil {
		t.Error("sorted a file that isn't there")
	}
	if _, err := e.p.sortLooked([]string{"notes.txt"}, "03/08/2019", ""); err == nil {
		t.Error("took a day that isn't one")
	}
}

func TestPhotoCopies(t *testing.T) {
	e := newPhotoTry(t)
	a, b := jpegOf(dubaiPhoto), dubaiPhoto
	b.note = "another"
	other := jpegOf(b)
	same := slices.Clone(a) // as long as a, but not the same
	same[len(same)-1] ^= 1
	e.drop("IMG_1.jpg", a)
	e.sort()
	e.drop("again/IMG_1.jpg", a)       // the same photo again
	e.drop("renamed.jpg", a)           // under another name
	e.drop("other/IMG_1.jpg", other)   // another photo with the same name
	e.drop("other/IMG_1.jpg.xmp", nil) // and what belongs to it
	e.drop("size.jpg", same)
	e.sort()
	e.want("copies", "Library/2026/2026-12-25 Dubai/IMG_1.jpg", "Library/2026/2026-12-25 Dubai/IMG_1 (2).jpg", "Library/2026/2026-12-25 Dubai/IMG_1 (2).jpg.xmp", "Library/2026/2026-12-25 Dubai/size.jpg")
	if e.p.mem.Copies != 2 {
		t.Errorf("%d copies", e.p.mem.Copies)
	}
	e.choose("copies", false)
	e.drop("IMG_9.jpg", a)
	e.sort()
	if !photoTaken(filepath.Join(e.base, "Copies/IMG_9.jpg")) {
		t.Errorf("not kept: %q", e.all())
	}
	// When the first one is gone from the library, the next one isn't a copy.
	if err := os.Remove(filepath.Join(e.base, "Library/2026/2026-12-25 Dubai/IMG_1.jpg")); err != nil {
		t.Fatal(err)
	}
	e.choose("copies", true)
	e.drop("IMG_1.jpg", a)
	e.sort()
	if got, _ := os.ReadFile(filepath.Join(e.base, "Library/2026/2026-12-25 Dubai/IMG_1.jpg")); !bytes.Equal(got, a) {
		t.Errorf("a photo that was deleted from the library was taken for a copy: %q", e.all())
	}
}

func TestPhotosTogetherOrNot(t *testing.T) {
	e := newPhotoTry(t)
	b := dubaiPhoto
	b.note = "b"
	e.drop("a/IMG_1.HEIC", heicOf(dubaiPhoto))
	e.drop("a/IMG_1.MOV", movOf(time.Date(2026, 12, 25, 9, 5, 12, 0, time.UTC), "", "", "a"))
	e.drop("b/IMG_1.HEIC", heicOf(b))
	e.drop("b/IMG_1.MOV", movOf(time.Date(2026, 12, 25, 9, 5, 12, 0, time.UTC), "", "", "b"))
	e.drop("c/IMG_2.JPG", jpegOf(dubaiPhoto))
	e.drop("c/IMG_2.MOV", movOf(time.Date(2023, 3, 1, 9, 0, 0, 0, time.UTC), "", "", "years older"))
	e.drop("d/x.jpg", jpegOf(exifIn{note: "1"}))
	e.drop("d/x.mov", movOf(time.Time{}, "", "", "1"))
	e.drop("e/x.jpg", jpegOf(exifIn{note: "2"}))
	e.sort()
	e.want("side by side",
		"Library/2026/2026-12-25 Dubai/IMG_1.HEIC", "Library/2026/2026-12-25 Dubai/IMG_1.MOV",
		"Library/2026/2026-12-25 Dubai/IMG_1 (2).HEIC", "Library/2026/2026-12-25 Dubai/IMG_1 (2).MOV",
		"Library/2026/2026-12-25 Dubai/IMG_2.JPG", "Library/2023/2023-03-01/IMG_2.MOV",
		"Needs a look/x.jpg", "Needs a look/x.mov", "Needs a look/x (2).jpg")
	one, _ := os.ReadFile(filepath.Join(e.base, "Library/2026/2026-12-25 Dubai/IMG_1 (2).HEIC"))
	two, _ := os.ReadFile(filepath.Join(e.base, "Library/2026/2026-12-25 Dubai/IMG_1 (2).MOV"))
	if bytes.Equal(one, heicOf(b)) != bytes.Contains(two, []byte("b")) {
		t.Error("the parts of two photos were mixed up")
	}
}

func TestPhotoChoices(t *testing.T) {
	e := newPhotoTry(t)
	on := map[string]bool{}
	st := e.p.state()
	for _, c := range photoChoices() {
		on[c.ID] = c.get(&st)
	}
	if want := map[string]bool{"year": true, "place": true, "names": true, "timeline": true, "sidecar": true, "nameDate": true, "copies": true, "dump": true, "deletes": false}; !maps.Equal(on, want) {
		t.Errorf("it starts with %v", on)
	}
	for _, id := range []string{"year", "place", "names", "nameDate"} {
		e.choose(id, false)
	}
	e.drop("IMG_1.HEIC", heicOf(dubaiPhoto))
	e.drop("IMG_1.MOV", movOf(time.Date(2026, 12, 25, 9, 5, 12, 0, time.UTC), "", "", "a"))
	b := dubaiPhoto
	b.note = "in the same second"
	e.drop("IMG_2.HEIC", heicOf(b))
	e.drop("IMG-20261220-WA0001.jpg", jpegOf(exifIn{}))
	e.sort()
	e.want("everything off", "Library/2026-12-25/2026-12-25 13.05.11.HEIC", "Library/2026-12-25/2026-12-25 13.05.11.MOV", "Library/2026-12-25/2026-12-25 13.05.11 (2).HEIC", "Needs a look/IMG-20261220-WA0001.jpg")
}

func TestPhotosFromTimeline(t *testing.T) {
	e := newPhotoTry(t)
	paris := time.Date(2026, 6, 10, 0, 0, 0, 0, time.UTC)
	e.p.where = func(at time.Time) (float64, float64, float64, bool) {
		if at.Before(paris) {
			return 25.1972, 55.2744, 20, true
		}
		if at.Before(paris.AddDate(0, 0, 5)) {
			return 48.8584, 2.2945, 20, true
		}
		if at.Before(paris.AddDate(0, 0, 10)) {
			return 24.4672, 54.6031, 9000, true // somewhere around here
		}
		return 0, 0, 0, false
	}
	if err := e.p.h.timeline.goAway(true, "IT", "Rome", time.Now().UnixMilli(), false); err != nil {
		t.Fatal(err)
	}
	e.drop("home.jpg", jpegOf(exifIn{taken: "2026:06:01 10:00:00"}))
	e.drop("abroad.jpg", jpegOf(exifIn{taken: "2026:06:12 10:00:00"})) // the camera was set to the time there
	e.drop("video.mp4", movOf(time.Date(2026, 6, 12, 22, 30, 0, 0, time.UTC), "", "", ""))
	e.drop("near.jpg", jpegOf(exifIn{taken: "2026:06:17 10:00:00", offset: "+04:00"}))
	e.drop("unknown.jpg", jpegOf(exifIn{taken: "2026:07:20 10:00:00"}))
	e.sort()
	e.want("places from the Timeline",
		"Library/2026/2026-06-01 Dubai/home.jpg", "Library/2026/2026-06-01 Dubai/home.jpg.xmp",
		"Library/2026/2026-06-12 Paris/abroad.jpg",
		"Library/2026/2026-06-13 Paris/video.mp4", "Library/2026/2026-06-13 Paris/video.mp4.xmp", // past midnight there
		"Library/2026/2026-06-17 Abu Dhabi/near.jpg", // too vague for a spot on the map
		"Library/2026/2026-07-20/unknown.jpg")
	b, _ := os.ReadFile(filepath.Join(e.base, "Library/2026/2026-06-01 Dubai/home.jpg.xmp"))
	if !strings.Contains(string(b), "<exif:GPSLatitude>25,11.832000N</exif:GPSLatitude>") || !strings.Contains(string(b), "<exif:GPSLongitude>55,16.464000E</exif:GPSLongitude>") {
		t.Errorf("the file with the place: %s", b)
	}
	// Vacation mode's word, for a photo the Timeline has no point for.
	now := time.Now().UTC().Add(4*time.Hour + time.Minute)
	e.drop("trip.jpg", jpegOf(exifIn{taken: now.Format(photoWall), offset: "+04:00"}))
	e.sort()
	if want := "Library/" + now.Format("2006/2006-01-02") + " Rome/trip.jpg"; !photoTaken(filepath.Join(e.base, want)) {
		t.Errorf("vacation mode's place wasn't used: %q", e.all())
	}
	e.choose("timeline", false)
	e.drop("off.jpg", jpegOf(exifIn{taken: "2026:06:01 11:00:00"}))
	e.sort()
	if !photoTaken(filepath.Join(e.base, "Library/2026/2026-06-01/off.jpg")) {
		t.Errorf("the Timeline was used though it's off: %q", e.all())
	}
}

// Immich goes by the day the file was last changed when a photo doesn't have one, so it's told.
func TestPhotoDayForImmich(t *testing.T) {
	e := newPhotoTry(t)
	at := func(name string, note string, when time.Time) {
		e.drop(name, jpegOf(exifIn{note: note}))
		if err := os.Chtimes(filepath.Join(e.base, photoDrop, name), when, when); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	at("IMG-20261220-WA0001.jpg", "a", time.Date(2026, 12, 19, 21, 30, 0, 0, time.UTC)) // 1:30 on the 20th at home
	at("IMG-20261221-WA0001.jpg", "b", old)
	at("IMG_20261220_130511.jpg", "c", old)
	at("PXL_20261220_210511123.jpg", "d", old) // UTC
	at("grandma.jpg", "e", old)
	e.drop("IMG_7.jpg", jpegOf(dubaiPhoto))
	e.sort()
	if _, err := e.p.sortLooked([]string{"grandma.jpg"}, "1961-04-09", ""); err != nil {
		t.Fatal(err)
	}
	for photo, want := range map[string]string{
		"2026/2026-12-20/IMG-20261220-WA0001.jpg":    "2026-12-20T01:30:00+04:00",
		"2026/2026-12-21/IMG-20261221-WA0001.jpg":    "2026-12-21T12:00:00",
		"2026/2026-12-20/IMG_20261220_130511.jpg":    "2026-12-20T13:05:11",
		"2026/2026-12-21/PXL_20261220_210511123.jpg": "2026-12-21T01:05:11+04:00",
		"1961/1961-04-09/grandma.jpg":                "1961-04-09T12:00:00",
	} {
		b, err := os.ReadFile(filepath.Join(e.base, photoLib, photo+".xmp"))
		if err != nil || !strings.Contains(string(b), "<exif:DateTimeOriginal>"+want+"</exif:DateTimeOriginal>") || strings.Contains(string(b), "GPS") {
			t.Errorf("%s: %v %s", photo, err, b)
		}
	}
	if photoTaken(filepath.Join(e.base, photoLib, "2026/2026-12-25 Dubai/IMG_7.jpg.xmp")) {
		t.Error("a photo that has its day and place got a file beside it")
	}
	e.choose("sidecar", false)
	at("IMG-20261222-WA0001.jpg", "f", old)
	e.sort()
	if !photoTaken(filepath.Join(e.base, photoLib, "2026/2026-12-22/IMG-20261222-WA0001.jpg")) || photoTaken(filepath.Join(e.base, photoLib, "2026/2026-12-22/IMG-20261222-WA0001.jpg.xmp")) {
		t.Errorf("with the switch off: %q", e.all())
	}
}

func TestGoogleTakeout(t *testing.T) {
	e := newPhotoTry(t)
	note := `{"title":"x.jpg","photoTakenTime":{"timestamp":"1781340000","formatted":"13 Jun 2026"},"geoData":{"latitude":48.8584,"longitude":2.2945,"altitude":0}}`
	e.drop("Takeout/x.jpg", jpegOf(exifIn{}))
	e.drop("Takeout/x.jpg.supplemental-metadata.json", []byte(note))
	e.drop("Takeout/y.jpg", jpegOf(exifIn{note: "y"}))
	e.drop("Takeout/y.jpg.json", []byte(note))
	e.sort()
	e.want("Google's export", "Library/2026/2026-06-13 Paris/x.jpg", "Library/2026/2026-06-13 Paris/x.jpg.supplemental-metadata.json", "Library/2026/2026-06-13 Paris/x.jpg.xmp",
		"Library/2026/2026-06-13 Paris/y.jpg", "Library/2026/2026-06-13 Paris/y.jpg.json", "Library/2026/2026-06-13 Paris/y.jpg.xmp")
	b, _ := os.ReadFile(filepath.Join(e.base, "Library/2026/2026-06-13 Paris/x.jpg.xmp"))
	if !strings.Contains(string(b), "<exif:DateTimeOriginal>2026-06-13T10:40:00+02:00</exif:DateTimeOriginal>") || !strings.Contains(string(b), "<exif:GPSLatitude>48,51.504000N</exif:GPSLatitude>") {
		t.Errorf("Google's day and place for Immich: %s", b)
	}
}

func TestPhotoFolderCare(t *testing.T) {
	e := newPhotoTry(t)
	for _, bad := range []string{"", "/", "..", "../x", ".hidden", "a/../.."} {
		if err := e.p.make(bad); err == nil {
			t.Errorf("made a photo folder at %q", bad)
		}
	}
	// A link inside Drop here leads nowhere.
	out := t.TempDir()
	_ = os.WriteFile(filepath.Join(out, "secret.jpg"), jpegOf(dubaiPhoto), 0o644)
	if err := os.Symlink(out, filepath.Join(e.base, photoDrop, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(out, "secret.jpg"), filepath.Join(e.base, photoDrop, "one.jpg")); err != nil {
		t.Fatal(err)
	}
	e.sort()
	if !photoTaken(filepath.Join(out, "secret.jpg")) || photoTaken(filepath.Join(e.base, "Library/2026")) {
		t.Error("followed a link out of the folder")
	}
	// A file is never put over another one.
	a, b := filepath.Join(e.base, "a.jpg"), filepath.Join(e.base, "b.jpg")
	_, _ = os.WriteFile(a, []byte("a"), 0o644), os.WriteFile(b, []byte("b"), 0o644)
	if photoMove(a, b) == nil || photoRename(a, b) == nil {
		t.Error("put a file over another one")
	}
	// Still being written.
	_ = os.Remove(filepath.Join(e.base, photoDrop, "one.jpg"))
	full := jpegOf(dubaiPhoto)
	e.drop("big.jpg", full[:40])
	e.p.round()
	for i := range 4 {
		e.at = e.at.Add(50 * time.Second)
		e.drop("big.jpg", full[:60+i])
		e.p.round()
	}
	if !photoTaken(filepath.Join(e.base, photoDrop, "big.jpg")) {
		t.Error("took a file that was still being written")
	}
	e.drop("big.jpg", full)
	e.sort()
	if !photoTaken(filepath.Join(e.base, "Library/2026/2026-12-25 Dubai/big.jpg")) {
		t.Errorf("not sorted when it was still: %q", e.all())
	}
	// The disk goes away: nothing is made in its place.
	if err := os.Rename(e.base, e.base+" away"); err != nil {
		t.Fatal(err)
	}
	e.sort()
	if photoTaken(e.base) || !strings.Contains(e.p.err, "isn't there any more") {
		t.Errorf("made the folder again, or said nothing: %q", e.p.err)
	}
}

// ---------- Immich ----------

// fakeImmich answers like Immich 4, as far as the photo folder asks.
type fakeImmich struct {
	*httptest.Server
	mu     sync.Mutex
	key    string
	seen   []string // folders its container has
	libs   []immichLib
	scans  int
	noScan bool
	dumps  map[string]string
	asked  []string
}

func newFakeImmich(t *testing.T) *fakeImmich {
	f := &fakeImmich{key: "k-secret-1234567890", dumps: map[string]string{}}
	mux := http.NewServeMux()
	say := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	on := func(p string, fn func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.asked = append(f.asked, r.Method+" "+r.URL.Path)
			if r.URL.Path != "/api/server/version" && r.Header.Get("x-api-key") != f.key {
				say(w, 401, map[string]any{"message": "Invalid API key"})
				return
			}
			fn(w, r)
		})
	}
	lib := func(r *http.Request) *immichLib {
		for i := range f.libs {
			if f.libs[i].ID == r.PathValue("id") {
				return &f.libs[i]
			}
		}
		return nil
	}
	on("GET /api/server/version", func(w http.ResponseWriter, r *http.Request) {
		say(w, 200, map[string]any{"major": 4, "minor": 0, "patch": 1})
	})
	on("GET /api/users/me", func(w http.ResponseWriter, r *http.Request) {
		say(w, 200, map[string]any{"id": "owner-1", "name": "Sam"})
	})
	on("GET /api/libraries", func(w http.ResponseWriter, r *http.Request) { say(w, 200, append([]immichLib{}, f.libs...)) })
	on("POST /api/libraries", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ OwnerID, Name string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.OwnerID != "owner-1" {
			say(w, 400, map[string]any{"message": []string{"ownerId must be a UUID"}})
			return
		}
		l := immichLib{ID: fmt.Sprintf("lib-%d", len(f.libs)+1), Name: in.Name, OwnerID: in.OwnerID, Paths: []string{}}
		f.libs = append(f.libs, l)
		say(w, 201, l)
	})
	on("POST /api/libraries/{id}/validate", func(w http.ResponseWriter, r *http.Request) {
		say(w, 403, map[string]any{"message": "Missing required permission: all"}) // as the real one does
	})
	on("PATCH /api/libraries/{id}", func(w http.ResponseWriter, r *http.Request) {
		l := lib(r)
		if l == nil {
			say(w, 400, map[string]any{"message": "Library not found"})
			return
		}
		var in struct{ ImportPaths []string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		for _, p := range in.ImportPaths {
			if !slices.Contains(f.seen, p) {
				say(w, 400, map[string]any{"message": "Invalid import path: Path does not exist (ENOENT)"})
				return
			}
		}
		l.Paths = in.ImportPaths
		say(w, 200, l)
	})
	on("GET /api/libraries/{id}/statistics", func(w http.ResponseWriter, r *http.Request) {
		say(w, 200, map[string]any{"photos": 40, "videos": 2, "total": 42, "usage": 1 << 30})
	})
	on("POST /api/libraries/{id}/scan", func(w http.ResponseWriter, r *http.Request) {
		if f.noScan || lib(r) == nil {
			say(w, 403, map[string]any{"message": "Missing required permission: library.update"})
			return
		}
		f.scans++
		w.WriteHeader(204)
	})
	on("GET /api/admin/database-backups", func(w http.ResponseWriter, r *http.Request) {
		l := []map[string]any{}
		for n, b := range f.dumps {
			l = append(l, map[string]any{"filename": n, "filesize": len(b), "timezone": "UTC"})
		}
		say(w, 200, map[string]any{"backups": l})
	})
	on("GET /api/admin/database-backups/{name}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(f.dumps[r.PathValue("name")]))
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func TestPhotosAndImmich(t *testing.T) {
	e, f, ctx := newPhotoTry(t), newFakeImmich(t), context.Background()
	p := e.p
	if err := p.connect(ctx, f.URL, "wrong"); err == nil || !strings.Contains(err.Error(), "doesn't accept this key") {
		t.Errorf("a wrong key: %v", err)
	}
	if err := p.connect(ctx, "ftp://x", f.key); err == nil {
		t.Error("took an address that isn't one")
	}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>hello</html>")) }))
	defer other.Close()
	if err := p.connect(ctx, other.URL, f.key); err == nil || !strings.Contains(err.Error(), "isn't Immich") {
		t.Errorf("another site: %v", err)
	}
	if err := p.connect(ctx, strings.TrimPrefix(f.URL, "http://")+"/photos", f.key); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(p.h.store.Get()); strings.Contains(string(b), f.key) {
		t.Error("the key is kept in the open")
	}
	if err := p.connect(ctx, f.URL, ""); err != nil {
		t.Errorf("connecting again without typing the key: %v", err)
	}
	if err := p.connect(ctx, other.URL, ""); err == nil {
		t.Error("the key kept for one address was used for another")
	}

	// The container doesn't have the folder yet, then it does.
	for range 2 {
		if err := p.addLibrary(ctx, "/mnt/photos"); err == nil || !strings.Contains(err.Error(), "doesn't see a folder at /mnt/photos") {
			t.Errorf("a folder Immich doesn't have: %v", err)
		}
	}
	if len(f.libs) != 1 || len(f.libs[0].Paths) != 0 {
		t.Errorf("a second try made another library: %+v", f.libs)
	}
	f.seen = []string{"/mnt/photos"}
	if err := p.addLibrary(ctx, "/mnt/photos/"); err != nil {
		t.Fatal(err)
	}
	if len(f.libs) != 1 || !slices.Equal(f.libs[0].Paths, []string{"/mnt/photos"}) || f.scans != 1 {
		t.Errorf("after adding: %+v, %d scans", f.libs, f.scans)
	}
	if err := p.addLibrary(ctx, "/mnt/photos"); err != nil || len(f.libs) != 1 || len(f.libs[0].Paths) != 1 {
		t.Errorf("adding it again: %v %+v", err, f.libs)
	}

	// New photos: told once it has been quiet for a minute, and never for nothing.
	was := f.scans
	e.at = e.at.Add(time.Hour)
	p.tellImmich(ctx)
	e.drop("IMG_1.jpg", jpegOf(dubaiPhoto))
	e.sort()
	p.tellImmich(ctx)
	if f.scans != was {
		t.Error("told right away")
	}
	e.at = e.at.Add(time.Minute)
	p.tellImmich(ctx)
	p.tellImmich(ctx)
	if f.scans != was+1 {
		t.Errorf("%d scans after new photos", f.scans-was)
	}
	// Photos that never stop coming don't put it off for ever.
	n := 0
	for i := range 30 {
		b := dubaiPhoto
		b.note = fmt.Sprint(i)
		e.drop(fmt.Sprintf("S_%d.jpg", i), jpegOf(b))
		e.p.round()
		e.at = e.at.Add(40 * time.Second)
		p.tellImmich(ctx)
		n++
	}
	if f.scans < was+2 {
		t.Errorf("no scan in %d rounds of new photos", n)
	}
	// Immich is away or refuses: it's asked again later, also after a restart.
	f.noScan = true
	e.drop("IMG_2.jpg", jpegOf(exifIn{taken: "2026:12:23 10:00:00"}))
	e.sort()
	e.at = e.at.Add(time.Minute)
	p.tellImmich(ctx)
	if !strings.Contains(p.mem.ScanErr, "Missing required permission") {
		t.Errorf("a refused scan: %q", p.mem.ScanErr)
	}
	f.noScan = false
	was = f.scans
	again := newPhotos(p.h)
	again.now = p.now
	again.tellImmich(ctx)
	if f.scans != was+1 || again.mem.ScanErr != "" {
		t.Errorf("after a restart: %d scans, %q", f.scans-was, again.mem.ScanErr)
	}
}

func TestImmichDatabaseCopies(t *testing.T) {
	e, f, ctx := newPhotoTry(t), newFakeImmich(t), context.Background()
	if err := e.p.connect(ctx, f.URL, f.key); err != nil {
		t.Fatal(err)
	}
	if err := e.p.dump(ctx, true); err == nil || !strings.Contains(err.Error(), "no copy of its database yet") {
		t.Errorf("without any: %v", err)
	}
	dir := filepath.Join(e.base, photoDumps)
	name := func(day int) string {
		return fmt.Sprintf("immich-db-backup-202612%02dT020000-v4.0.1-pg14.19.sql.gz", day)
	}
	if err := os.MkdirAll(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "mine.sql.gz"), []byte("mine"), 0o644)
	for day := 1; day <= 12; day++ {
		f.dumps[name(day)] = fmt.Sprintf("dump %d", day)
		f.dumps["../../evil-202612"+fmt.Sprint(day)] = "x"
		e.at = e.at.Add(24 * time.Hour)
		if err := e.p.dump(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	des, _ := os.ReadDir(dir)
	got := []string{}
	for _, d := range des {
		got = append(got, d.Name())
	}
	want := []string{"Moving to another PC.txt", "mine.sql.gz"}
	for day := 6; day <= 12; day++ {
		want = append(want, name(day))
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("kept %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, name(12))); string(b) != "dump 12" {
		t.Errorf("the newest: %q", b)
	}
	asked := len(f.asked)
	if err := e.p.dump(ctx, false); err != nil || len(f.asked) != asked {
		t.Error("asked again right away")
	}
	e.choose("dump", false)
	e.at = e.at.Add(24 * time.Hour)
	if err := e.p.dump(ctx, false); err != nil || len(f.asked) != asked {
		t.Error("asked though it's off")
	}
}

func TestImmichFolderOnUnraid(t *testing.T) {
	e := newPhotoTry(t)
	old := hostMountsFn
	t.Cleanup(func() { hostMountsFn = old })
	hostMountsFn = func() map[string]string { return map[string]string{filepath.Dir(e.base): "/mnt/user/data"} }
	if got := e.p.hostPath(filepath.Join(e.base, photoLib)); got != "/mnt/user/data/Photos/Library" {
		t.Fatalf("the folder on the server: %q", got)
	}
	for name, c := range map[string]struct {
		mounts string
		path   string
		write  bool
	}{
		"its own":    {`{"Source":"/mnt/user/data/Photos/Library","Destination":"/mnt/photos","RW":false}`, "/mnt/photos", false},
		"writable":   {`{"Source":"/mnt/user/data/Photos/Library/","Destination":"/mnt/photos","RW":true}`, "/mnt/photos", true},
		"the parent": {`{"Source":"/mnt/user/data","Destination":"/data","RW":true},{"Source":"/mnt/user/other","Destination":"/o","RW":true}`, "/data/Photos/Library", true},
		"nearest":    {`{"Source":"/mnt/user/data/Photos/Library","Destination":"/l","RW":false},{"Source":"/mnt/user/data","Destination":"/data","RW":true}`, "/l", false},
		"none":       {`{"Source":"/mnt/user/data/Photos/Lib","Destination":"/x","RW":true}`, "", false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"data":{"docker":{"containers":[{"names":["/plex"],"image":"plex","mounts":[{"Source":"/mnt/user/data/Photos/Library","Destination":"/plex","RW":true}]},{"names":["/Immich"],"image":"ghcr.io/immich-app/immich-server:release","mounts":[%s]}]}}}`, c.mounts)
		}))
		e.p.h.guard.url, e.p.h.guard.key = srv.URL, "k"
		m, ok := e.p.mount(context.Background())
		srv.Close()
		if !ok || (m == nil) != (c.path == "") || m != nil && (m.Path != c.path || m.Writable != c.write || m.Container != "Immich") {
			t.Errorf("%s: %+v %v", name, m, ok)
		}
	}
}

func TestPhotosPage(t *testing.T) {
	g := gatewayEnv(t)
	e, f := photoTryOn(t, g.h), newFakeImmich(t)
	mux := g.routes
	e.p.routes(mux)
	ask := func(method, at string, body any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, at, bytes.NewReader(b))
		r.Header.Set("X-S71", "1")
		r.AddCookie(g.cookie)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	code, d := ask("GET", "/api/immich", nil)
	if code != 200 || d["folder"] != "Photos" || len(d["choices"].([]any)) != len(photoChoices()) {
		t.Fatalf("%d %v", code, d)
	}
	for _, k := range []string{"recent", "look"} {
		if _, ok := d[k].([]any); !ok {
			t.Errorf("a new folder's %s is %v, not an empty list", k, d[k])
		}
	}
	if code, d = ask("PUT", "/api/immich/choices", map[string]bool{"year": false, "nonsense": true}); code != 200 || !e.p.state().NoYear {
		t.Errorf("a choice: %d %v", code, d)
	}
	if code, d = ask("POST", "/api/immich/connect", map[string]any{"url": f.URL, "key": f.key}); code != 200 || d["immich"].(map[string]any)["version"] != "4.0.1" {
		t.Errorf("connecting: %d %v", code, d)
	}
	if b, _ := json.Marshal(d); strings.Contains(string(b), f.key) {
		t.Error("the page gets the key")
	}
	f.seen = []string{"/mnt/photos"}
	if code, d = ask("POST", "/api/immich/library", map[string]any{"path": "/mnt/photos"}); code != 200 || d["immich"].(map[string]any)["library"] == nil {
		t.Errorf("the library: %d %v", code, d)
	}
	e.drop("x.jpg", jpegOf(exifIn{}))
	e.sort()
	if _, d = ask("GET", "/api/immich", nil); len(d["look"].([]any)) != 1 {
		t.Errorf("needs a look: %v", d)
	}
	if code, d = ask("POST", "/api/immich/look", map[string]any{"files": []string{"x.jpg"}, "date": "2020-02-02", "place": "Oslo"}); code != 200 || !photoTaken(filepath.Join(e.base, "Library/2020-02-02 Oslo/x.jpg")) {
		t.Errorf("a day from the page: %d %v %q", code, d, e.all())
	}
	if code, d = ask("DELETE", "/api/immich/connect", nil); code != 200 || e.p.state().Key != nil {
		t.Errorf("disconnecting: %d %v", code, d)
	}
	if err := e.p.h.store.Update(func(st *State) error { st.Off = append(st.Off, photosService); return nil }); err != nil {
		t.Fatal(err)
	}
	if code, _ = ask("GET", "/api/immich", nil); code != 404 {
		t.Errorf("switched off: %d", code)
	}
}

func TestWhereAt(t *testing.T) {
	h := testHub(t)
	tl := h.timeline
	day := time.Now().Add(-48 * time.Hour).Truncate(time.Hour)
	var pts []tlIn
	add := func(min int, lat, lon float64) {
		pts = append(pts, tlIn{T: day.Add(time.Duration(min) * time.Minute).UnixMilli(), Lat: &lat, Lon: &lon, Acc: 10})
	}
	add(0, 25.1972, 55.2744)
	add(300, 25.1973, 55.2745) // five hours at one place
	add(320, 25.2972, 55.3744) // and on
	if _, err := tl.add(pts, "Test phone"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		min      int
		lat, lon float64
		most     float64
		ok       bool
	}{
		{150, 25.1972, 55.2744, 100, true},
		{310, 25.2472, 55.3244, 6000, true},
		{340, 25.2972, 55.3744, 20_000, true},
		{-20, 25.1972, 55.2744, 20_000, true},
		{500, 0, 0, 0, false},
		{-90, 0, 0, 0, false},
	} {
		lat, lon, m, ok := tl.whereAt(day.Add(time.Duration(c.min) * time.Minute))
		if ok != c.ok || ok && (tlDist(lat, lon, c.lat, c.lon) > 200 || m > c.most) {
			t.Errorf("minute %d: %.4f %.4f %.0f m %v", c.min, lat, lon, m, ok)
		}
	}
	if _, _, m, _ := tl.whereAt(day.Add(340 * time.Minute)); m < 300 {
		t.Errorf("twenty minutes after the last point it's sure to %.0f m", m)
	}
}
