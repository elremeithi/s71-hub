package main

// When and where a photo or video was taken, read from the file and never written to it.
//
// Nearly every format keeps this in the same small table (Exif, which is a TIFF file), each in its
// own wrapping: JPEG, HEIC and AVIF, PNG, WebP, JPEG XL, and the raw files of cameras. Videos
// (MP4, MOV) keep it in their index. Files come from anywhere, so every length is checked and only
// the parts that are needed are read.

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// photoFacts is what's known about a photo. Wall is the time on the clock where it was taken, with
// UTC as its zone in name only; At is the exact moment, when that's known too.
type photoFacts struct {
	Wall     time.Time
	At       time.Time
	Lat, Lon float64
	Placed   bool
	From     string // "photo", "name", "you"
}

var (
	photoExt = []string{".jpg", ".jpeg", ".jpe", ".jfif", ".heic", ".heif", ".hif", ".avif", ".png", ".webp", ".gif", ".bmp", ".tif", ".tiff", ".jxl", ".jp2",
		".dng", ".cr2", ".cr3", ".crw", ".nef", ".nrw", ".arw", ".srf", ".sr2", ".orf", ".rw2", ".raf", ".pef", ".srw", ".rwl", ".3fr", ".fff", ".iiq", ".mrw", ".x3f", ".erf", ".mef", ".mos", ".kdc", ".dcr", ".raw", ".insp", ".psd"}
	videoExt = []string{".mp4", ".mov", ".m4v", ".3gp", ".3g2", ".mts", ".m2ts", ".m2t", ".avi", ".mkv", ".webm", ".mpg", ".mpeg", ".mpe", ".wmv", ".flv", ".insv", ".mxf", ".vob", ".mp4v"}
)

func isPhoto(name string) bool { return slices.Contains(photoExt, strings.ToLower(filepath.Ext(name))) }
func isVideo(name string) bool { return slices.Contains(videoExt, strings.ToLower(filepath.Ext(name))) }

const (
	exifMost  = 64 << 10 // entries of one table and texts are far smaller
	photoWall = "2006:01:02 15:04:05"
)

// readPhoto reads what a file says about itself. Nothing found is no error.
func readPhoto(path string) (photoFacts, error) {
	f, err := os.Open(path)
	if err != nil {
		return photoFacts{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return photoFacts{}, err
	}
	head := make([]byte, 16)
	if n, err := f.ReadAt(head, 0); err != nil && err != io.EOF {
		return photoFacts{}, err
	} else if n < 12 {
		return photoFacts{}, nil
	}
	var x exifTags
	size := st.Size()
	switch {
	case head[0] == 0xff && head[1] == 0xd8:
		x.jpeg(f, 0, size)
	case string(head[4:8]) == "ftyp":
		x.boxes(f, size)
	case string(head[4:8]) == "JXL ":
		x.boxes(f, size)
	case slices.Contains([]string{"moov", "mdat", "wide", "free", "skip"}, string(head[4:8])): // old QuickTime
		x.boxes(f, size)
	case string(head[:8]) == "\x89PNG\r\n\x1a\n":
		x.png(f, size)
	case string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		x.webp(f, size)
	case string(head[:15]) == "FUJIFILMCCD-RAW":
		var at [8]byte
		if _, err := f.ReadAt(at[:], 84); err == nil {
			x.jpeg(f, int64(binary.BigEndian.Uint32(at[:4])), size)
		}
	case string(head[:2]) == "II" || string(head[:2]) == "MM":
		x.tiff(io.NewSectionReader(f, 0, size), 0)
	}
	return x.facts(), nil
}

// ---------- Exif ----------

type exifTags struct {
	taken, digitized, changed string // "2026:12:25 13:05:11"
	offset, offsetAny         string // "+04:00"
	gpsDate                   string
	gpsTime                   [3]float64
	hasTime                   bool
	lat, lon                  float64
	latRef, lonRef            byte
	hasLat, hasLon            bool
	video                     time.Time // a video's own time, in UTC
	videoWall                 string    // with its zone: "2026-12-25T13:05:11+0400"
}

type tiffTable struct {
	r     io.ReaderAt
	order binary.ByteOrder
}

// tiff reads a table and those it leads to. base is where the offsets count from.
func (x *exifTags) tiff(r io.ReaderAt, base int64) {
	if base != 0 {
		r = io.NewSectionReader(r, base, math.MaxInt64-base)
	}
	var h [8]byte
	if _, err := r.ReadAt(h[:], 0); err != nil {
		return
	}
	t := tiffTable{r: r}
	switch string(h[:2]) {
	case "II":
		t.order = binary.LittleEndian
	case "MM":
		t.order = binary.BigEndian
	default:
		return
	}
	x.table(t, int64(t.order.Uint32(h[4:])), 0)
}

func (x *exifTags) table(t tiffTable, at int64, kind int) {
	var c [2]byte
	if at < 8 {
		return
	}
	if _, err := t.r.ReadAt(c[:], at); err != nil {
		return
	}
	n := int(t.order.Uint16(c[:]))
	if n == 0 || n > 4096 {
		return
	}
	b := make([]byte, 12*n)
	if m, _ := t.r.ReadAt(b, at+2); m < len(b) {
		b = b[:m-m%12]
	}
	for ; len(b) >= 12; b = b[12:] {
		tag, typ, count := t.order.Uint16(b), t.order.Uint16(b[2:]), int64(t.order.Uint32(b[4:]))
		switch {
		case kind == 0 && tag == 0x8769: // the camera's settings, with the time
			x.table(t, int64(t.order.Uint32(b[8:])), 1)
		case kind == 0 && tag == 0x8825:
			x.table(t, int64(t.order.Uint32(b[8:])), 2)
		case kind == 0 && tag == 0x0132:
			x.changed = t.text(typ, count, b[8:12])
		case kind != 2 && tag == 0x9003:
			x.taken = t.text(typ, count, b[8:12])
		case kind != 2 && tag == 0x9004:
			x.digitized = t.text(typ, count, b[8:12])
		case kind != 2 && tag == 0x9011:
			x.offset = t.text(typ, count, b[8:12])
		case kind != 2 && (tag == 0x9010 || tag == 0x9012):
			x.offsetAny = t.text(typ, count, b[8:12])
		case kind == 2 && tag == 1:
			x.latRef = b[8]
		case kind == 2 && tag == 2:
			x.lat, x.hasLat = t.degrees(typ, count, b[8:12])
		case kind == 2 && tag == 3:
			x.lonRef = b[8]
		case kind == 2 && tag == 4:
			x.lon, x.hasLon = t.degrees(typ, count, b[8:12])
		case kind == 2 && tag == 7:
			x.gpsTime, x.hasTime = t.three(typ, count, b[8:12])
		case kind == 2 && tag == 29:
			x.gpsDate = t.text(typ, count, b[8:12])
		}
	}
}

func (t tiffTable) value(size int64, b []byte) []byte {
	if size <= 4 {
		return b[:size]
	}
	if size > exifMost {
		return nil
	}
	v := make([]byte, size)
	if _, err := t.r.ReadAt(v, int64(t.order.Uint32(b))); err != nil {
		return nil
	}
	return v
}

func (t tiffTable) text(typ uint16, count int64, b []byte) string {
	if typ != 2 || count <= 0 || count > 64 {
		return ""
	}
	v, _, _ := bytes.Cut(t.value(count, b), []byte{0})
	return strings.TrimSpace(string(v))
}

func (t tiffTable) three(typ uint16, count int64, b []byte) (out [3]float64, ok bool) {
	if (typ != 5 && typ != 10) || count < 1 || count > 3 {
		return out, false
	}
	v := t.value(count*8, b)
	if v == nil {
		return out, false
	}
	for i := range int(count) {
		num, den := float64(t.order.Uint32(v[8*i:])), float64(t.order.Uint32(v[8*i+4:]))
		if den == 0 {
			if num != 0 || i == 0 {
				return out, false
			}
			den = 1
		}
		out[i] = num / den
	}
	return out, true
}

func (t tiffTable) degrees(typ uint16, count int64, b []byte) (float64, bool) {
	v, ok := t.three(typ, count, b)
	return v[0] + v[1]/60 + v[2]/3600, ok
}

// ---------- the wrappings ----------

func (x *exifTags) jpeg(r io.ReaderAt, at, size int64) {
	end := size
	for at += 2; at+4 < end; {
		var h [10]byte
		if n, _ := r.ReadAt(h[:], at); n < 4 || h[0] != 0xff {
			return
		}
		if h[1] == 0xff { // filling
			at++
			continue
		}
		if h[1] == 0xda || h[1] == 0xd9 { // the picture itself begins
			return
		}
		if h[1] == 0x01 || h[1] >= 0xd0 && h[1] <= 0xd7 {
			at += 2
			continue
		}
		l := int64(binary.BigEndian.Uint16(h[2:]))
		if h[1] == 0xe1 && string(h[4:8]) == "Exif" && l > 8 {
			x.tiff(io.NewSectionReader(r, at+10, l-8), 0)
			return
		}
		at += 2 + l
	}
}

func (x *exifTags) png(r io.ReaderAt, size int64) {
	for at := int64(8); at+12 <= size; {
		var h [8]byte
		if _, err := r.ReadAt(h[:], at); err != nil {
			return
		}
		l := int64(binary.BigEndian.Uint32(h[:4]))
		if string(h[4:]) == "eXIf" {
			x.tiff(io.NewSectionReader(r, at+8, l), 0)
			return
		}
		at += 12 + l
	}
}

func (x *exifTags) webp(r io.ReaderAt, size int64) {
	for at := int64(12); at+8 <= size; {
		var h [14]byte
		if n, _ := r.ReadAt(h[:], at); n < 8 {
			return
		}
		l := int64(binary.LittleEndian.Uint32(h[4:]))
		if string(h[:4]) == "EXIF" {
			from := at + 8
			if string(h[8:12]) == "Exif" {
				from += 6
			}
			x.tiff(io.NewSectionReader(r, from, l), 0)
			return
		}
		at += 8 + l + l%2
	}
}

// mediaBox is one part of an MP4, MOV, HEIC, AVIF, CR3 or JPEG XL file.
type mediaBox struct {
	kind     string
	at, size int64 // of what's in it
}

func eachBox(r io.ReaderAt, at, end int64, fn func(mediaBox) bool) {
	for n := 0; at+8 <= end && n < 100_000; n++ {
		var h [16]byte
		if m, _ := r.ReadAt(h[:], at); m < 8 {
			return
		}
		l, head := int64(binary.BigEndian.Uint32(h[:4])), int64(8)
		switch l {
		case 0:
			l = end - at
		case 1:
			l, head = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		if l < head || l > end-at {
			return
		}
		if !fn(mediaBox{string(h[4:8]), at + head, l - head}) {
			return
		}
		at += l
	}
}

var cr3Box = []byte{0x85, 0xc0, 0xb6, 0x87, 0x82, 0x0f, 0x11, 0xe0, 0x81, 0x11, 0xf4, 0xce, 0x46, 0x2b, 0x6a, 0x48}

func (x *exifTags) boxes(r io.ReaderAt, size int64) {
	eachBox(r, 0, size, func(b mediaBox) bool {
		switch b.kind {
		case "meta":
			x.heif(r, b)
		case "moov":
			x.movie(r, b)
			return false
		case "Exif": // JPEG XL
			var o [4]byte
			if _, err := r.ReadAt(o[:], b.at); err == nil {
				x.tiff(r, b.at+4+int64(binary.BigEndian.Uint32(o[:])))
			}
			return false
		}
		return true
	})
}

// some reads a box whole, if it isn't too large.
func (b mediaBox) some(r io.ReaderAt, most int64) []byte {
	if b.size <= 0 || b.size > most {
		return nil
	}
	v := make([]byte, b.size)
	if _, err := r.ReadAt(v, b.at); err != nil {
		return nil
	}
	return v
}

// heif finds the Exif part of a HEIC or AVIF file: a list of parts, and where each one is.
func (x *exifTags) heif(r io.ReaderAt, meta mediaBox) {
	var iinf, iloc []byte
	var idat int64
	eachBox(r, meta.at+4, meta.at+meta.size, func(b mediaBox) bool {
		switch b.kind {
		case "iinf":
			iinf = b.some(r, 4<<20)
		case "iloc":
			iloc = b.some(r, 4<<20)
		case "idat":
			idat = b.at
		}
		return true
	})
	id, ok := heifExifID(iinf)
	if !ok {
		return
	}
	at, ok := heifWhere(iloc, id, idat)
	if !ok {
		return
	}
	var o [4]byte
	if _, err := r.ReadAt(o[:], at); err == nil {
		x.tiff(r, at+4+int64(binary.BigEndian.Uint32(o[:])))
	}
}

func heifExifID(b []byte) (uint32, bool) {
	if len(b) < 6 {
		return 0, false
	}
	at := 6
	if b[0] != 0 {
		at = 8
	}
	for at+8 <= len(b) {
		l := int(binary.BigEndian.Uint32(b[at:]))
		if l < 8 || l > len(b)-at {
			return 0, false
		}
		e := b[at+8 : at+l]
		if len(e) >= 12 && (e[0] == 2 && string(e[8:12]) == "Exif") {
			return uint32(binary.BigEndian.Uint16(e[4:])), true
		}
		if len(e) >= 14 && e[0] == 3 && string(e[10:14]) == "Exif" {
			return binary.BigEndian.Uint32(e[4:]), true
		}
		at += l
	}
	return 0, false
}

func heifWhere(b []byte, want uint32, idat int64) (int64, bool) {
	at := 0
	get := func(n int) int64 {
		if n < 0 || at < 0 || at+n > len(b) {
			at = -1
			return 0
		}
		v := uint64(0)
		for _, c := range b[at : at+n] {
			v = v<<8 | uint64(c)
		}
		at += n
		return int64(v)
	}
	v := get(1)
	get(3)
	sizes := get(2)
	offS, lenS, baseS, idxS := int(sizes>>12&15), int(sizes>>8&15), int(sizes>>4&15), int(sizes&15)
	two := func(old bool) int {
		if old {
			return 2
		}
		return 4
	}
	for n := get(two(v < 2)); n > 0 && at >= 0; n-- {
		id, method := get(two(v < 2)), int64(0)
		if v == 1 || v == 2 {
			method = get(2) & 15
		}
		get(2)
		base := get(baseS)
		for i, m := int64(0), get(2); i < m && at >= 0; i++ {
			if (v == 1 || v == 2) && idxS > 0 {
				get(idxS)
			}
			off := get(offS)
			get(lenS)
			if i == 0 && uint32(id) == want && at >= 0 {
				switch {
				case method == 0:
					return base + off, true
				case method == 1 && idat > 0:
					return idat + base + off, true
				}
				return 0, false
			}
		}
	}
	return 0, false
}

// movie reads a video's index: when it was made, and where.
func (x *exifTags) movie(r io.ReaderAt, moov mediaBox) {
	eachBox(r, moov.at, moov.at+moov.size, func(b mediaBox) bool {
		switch b.kind {
		case "mvhd":
			v := b.some(r, 4096)
			if len(v) < 12 {
				break
			}
			s := int64(binary.BigEndian.Uint32(v[4:]))
			if v[0] == 1 {
				s = int64(binary.BigEndian.Uint64(v[4:]))
			}
			if s -= 2082844800; s > 0 { // counted from 1904
				x.video = time.Unix(s, 0).UTC()
			}
		case "udta":
			eachBox(r, b.at, b.at+b.size, func(u mediaBox) bool {
				if u.kind == "\xa9xyz" {
					if v := u.some(r, 4096); len(v) > 4 {
						x.where(string(v[4:]))
					}
				}
				if u.kind == "loci" { // the 3GPP way
					v := u.some(r, 4096)
					if len(v) < 16 {
						return true
					}
					if n := bytes.IndexByte(v[6:], 0); n >= 0 && len(v) >= 6+n+1+9 {
						at := v[6+n+2:]
						x.lon, x.lat = float64(int32(binary.BigEndian.Uint32(at)))/65536, float64(int32(binary.BigEndian.Uint32(at[4:])))/65536
						x.hasLat, x.hasLon, x.latRef, x.lonRef = true, true, 'N', 'E'
					}
				}
				if u.kind == "meta" {
					x.keys(r, u)
				}
				return true
			})
		case "meta":
			x.keys(r, b)
		case "uuid": // Canon's CR3: three small tables
			var id [16]byte
			if _, err := r.ReadAt(id[:], b.at); err != nil || !bytes.Equal(id[:], cr3Box) {
				break
			}
			eachBox(r, b.at+16, b.at+b.size, func(c mediaBox) bool {
				if v := c.some(r, 1<<20); len(v) > 8 && strings.HasPrefix(c.kind, "CMT") {
					t := tiffTable{r: bytes.NewReader(v), order: binary.LittleEndian}
					if v[0] == 'M' {
						t.order = binary.BigEndian
					}
					if kind, ok := map[string]int{"CMT1": 0, "CMT2": 1, "CMT4": 2}[c.kind]; ok {
						x.table(t, int64(t.order.Uint32(v[4:])), kind)
					}
				}
				return true
			})
		}
		return true
	})
}

// keys reads Apple's own notes in a video: the time with its zone, and the place.
func (x *exifTags) keys(r io.ReaderAt, meta mediaBox) {
	from := meta.at
	var h [8]byte
	if _, err := r.ReadAt(h[:], from); err == nil && string(h[4:8]) != "hdlr" { // the other kind has a version first
		from += 4
	}
	names := []string{}
	eachBox(r, from, meta.at+meta.size, func(b mediaBox) bool {
		switch b.kind {
		case "keys":
			v := b.some(r, 1<<20)
			for at := 8; at+8 <= len(v); {
				l := int(binary.BigEndian.Uint32(v[at:]))
				if l < 8 || l > len(v)-at {
					break
				}
				names = append(names, string(v[at+8:at+l]))
				at += l
			}
		case "ilst":
			eachBox(r, b.at, b.at+b.size, func(i mediaBox) bool {
				n := int(binary.BigEndian.Uint32([]byte(i.kind)))
				if n < 1 || n > len(names) {
					return true
				}
				eachBox(r, i.at, i.at+i.size, func(d mediaBox) bool {
					if v := d.some(r, 4096); d.kind == "data" && len(v) > 8 {
						switch names[n-1] {
						case "com.apple.quicktime.creationdate":
							x.videoWall = string(v[8:])
						case "com.apple.quicktime.location.ISO6709":
							x.where(string(v[8:]))
						}
					}
					return true
				})
				return true
			})
		}
		return true
	})
}

var iso6709 = regexp.MustCompile(`^([+-]\d{1,2}(?:\.\d+)?)([+-]\d{1,3}(?:\.\d+)?)`)

func (x *exifTags) where(s string) {
	if m := iso6709.FindStringSubmatch(s); m != nil {
		x.lat, _ = strconv.ParseFloat(m[1], 64)
		x.lon, _ = strconv.ParseFloat(m[2], 64)
		x.hasLat, x.hasLon, x.latRef, x.lonRef = true, true, 'N', 'E'
	}
}

// ---------- what it all says ----------

// goodDate refuses the days clocks show that were never set, and days to come.
func goodDate(t time.Time) bool {
	if t.Year() < 1900 || t.After(time.Now().Add(48*time.Hour)) {
		return false
	}
	switch t.Format(time.DateOnly) {
	case "1904-01-01", "1970-01-01", "1980-01-01", "1980-01-06", "2000-01-01", "2001-01-01":
		return false
	}
	return true
}

func parseOffset(s string) (*time.Location, bool) {
	t, err := time.Parse("-07:00", s)
	if err != nil {
		return nil, false
	}
	_, sec := t.Zone()
	return time.FixedZone("", sec), sec > -13*3600 && sec < 15*3600
}

// asWall is a moment's time on the clock in a zone.
func asWall(t time.Time, loc *time.Location) time.Time {
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

func (x *exifTags) facts() photoFacts {
	f := photoFacts{From: "photo"}
	if x.hasLat && x.hasLon {
		f.Lat, f.Lon = x.lat, x.lon
		if x.latRef == 'S' {
			f.Lat = -f.Lat
		}
		if x.lonRef == 'W' {
			f.Lon = -f.Lon
		}
		f.Placed = !math.IsNaN(f.Lat+f.Lon) && math.Abs(f.Lat) <= 90 && math.Abs(f.Lon) <= 180 && (math.Abs(f.Lat) > .001 || math.Abs(f.Lon) > .001)
		if !f.Placed {
			f.Lat, f.Lon = 0, 0
		}
	}
	for _, s := range []string{x.taken, x.digitized, x.changed} {
		if len(s) < 19 {
			continue
		}
		t, err := time.Parse(photoWall, strings.NewReplacer("-", ":", "/", ":").Replace(s[:10])+" "+s[11:19])
		if err != nil || !goodDate(t) {
			continue
		}
		f.Wall = t
		for _, o := range []string{x.offset, x.offsetAny} {
			if loc, ok := parseOffset(o); ok {
				f.At = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, loc).UTC()
				break
			}
		}
		break
	}
	// GPS says the exact time. The difference to the clock is the zone; a fix can be old, so only a
	// whole quarter of an hour counts as one.
	if d, err := time.Parse("2006:01:02", strings.ReplaceAll(x.gpsDate, "-", ":")); err == nil && x.hasTime && x.gpsTime[0] < 24 {
		gps := d.Add(time.Duration((x.gpsTime[0]*3600 + x.gpsTime[1]*60 + x.gpsTime[2]) * float64(time.Second)))
		if goodDate(gps) {
			if f.Wall.IsZero() {
				f.At = gps
			} else if f.At.IsZero() {
				zone := f.Wall.Sub(gps).Round(15 * time.Minute)
				if diff := (f.Wall.Sub(gps) - zone).Abs(); diff < 5*time.Minute && zone > -13*time.Hour && zone < 15*time.Hour {
					f.At = f.Wall.Add(-zone)
				}
			}
		}
	}
	if f.Wall.IsZero() && x.videoWall != "" {
		for _, l := range []string{"2006-01-02T15:04:05-0700", time.RFC3339} {
			if t, err := time.Parse(l, x.videoWall); err == nil && goodDate(t) {
				f.Wall, f.At = asWall(t, t.Location()), t.UTC()
				break
			}
		}
	}
	if f.Wall.IsZero() && f.At.IsZero() && goodDate(x.video) {
		f.At = x.video
	}
	return f
}

// ---------- names of files ----------

var (
	// IMG_20261225_130511.jpg, 2026-12-25 13.05.11.jpg, Screenshot 2026-12-25 at 13.05.11.png,
	// IMG-20261225-WA0001.jpg, signal-2026-12-25-130511.jpg
	nameDate = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)\d\d)([-_.]?)(0[1-9]|1[0-2])([-_.]?)(0[1-9]|[12]\d|3[01])(?:(?:[-_ .T]| at |, )([01]\d|2[0-3])([-_.:h]?)([0-5]\d)([-_.:m]?)([0-5]\d))?(?:$|[^0-9]|\d{3}(?:$|[^0-9]))`)
	nameMS   = regexp.MustCompile(`(?:^|[^0-9])(1\d{12})(?:$|[^0-9])`) // FB_IMG_1766653511000.jpg
)

// nameFacts reads the time from a file's name, for the many that are named after it.
func nameFacts(name string) (photoFacts, bool) {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if m := nameDate.FindStringSubmatch(base); m != nil && m[2] == m[4] {
		n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
		t := time.Date(n(1), time.Month(n(3)), n(5), n(6), n(8), n(10), 0, time.UTC)
		if t.Day() == n(5) && goodDate(t) {
			f := photoFacts{Wall: t, From: "name"}
			if m[6] != "" && strings.HasPrefix(strings.ToUpper(base), "PXL_") { // Pixel phones write UTC
				f.Wall, f.At = time.Time{}, t
			}
			return f, true
		}
	}
	if m := nameMS.FindStringSubmatch(base); m != nil {
		ms, _ := strconv.ParseInt(m[1], 10, 64)
		if t := time.UnixMilli(ms).UTC(); goodDate(t) {
			return photoFacts{At: t, From: "name"}, true
		}
	}
	return photoFacts{}, false
}
