package main

// Reading places: a link from a map app, numbers, a plus code, and files other apps save.

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type plAt struct {
	Name string   `json:"name,omitempty"`
	Lat  *float64 `json:"lat,omitempty"`
	Lon  *float64 `json:"lon,omitempty"`
	// Search is what to look for when the link had a name but no position.
	Search string `json:"search,omitempty"`
}

const plNum = `([-+]?\d{1,3}(?:\.\d+)?)`

var (
	rePair    = regexp.MustCompile(`^\(?\s*` + plNum + `\s*°?\s*([NS])?\s*(?:,|;|\s)\s*` + plNum + `\s*°?\s*([EW])?\s*\)?$`)
	reDMS     = regexp.MustCompile(`(?i)(\d{1,3})\s*[°d]\s*(\d{1,2}(?:\.\d+)?)?\s*['′’m]?\s*(\d{1,2}(?:\.\d+)?)?\s*(?:["″”]|''|s\b)?\s*([NSEW])`)
	rePin     = regexp.MustCompile(`!3d` + plNum + `!4d` + plNum)
	reCenter  = regexp.MustCompile(`@` + plNum + `,` + plNum)
	reMapHash = regexp.MustCompile(`#map=[\d.]+/` + plNum + `/` + plNum)
	reLink    = regexp.MustCompile(`(?i)\b(?:https?://|geo:|google\.navigation:|waze://)[^\s<>"]+`)
	reGeohash = regexp.MustCompile(`^/ul/h([0-9b-hjkmnp-z]{5,12})$`)
	rePlus    = regexp.MustCompile(`(?i)^[23456789CFGHJMPQRV][23456789CFGHJMPQRVWX]{7}\+[23456789CFGHJMPQRVWX]{2,7}$`)
	reGoogle  = regexp.MustCompile(`^(?:www\.|maps\.|consent\.)?google\.(?:[a-z]{2,3}|com?\.[a-z]{2})$`)
)

// plGoogle says whether a host is one of Google's that map links go through. The hub asks no other.
func plGoogle(host string) bool {
	return host == "maps.app.goo.gl" || host == "goo.gl" || host == "g.co" || reGoogle.MatchString(host)
}

func plPoint(la, lo string) (*plAt, bool) {
	a, e1 := strconv.ParseFloat(la, 64)
	o, e2 := strconv.ParseFloat(lo, 64)
	if e1 != nil || e2 != nil || !plOnEarth(a, o) || a == 0 && o == 0 {
		return nil, false
	}
	a, o = round6(a), round6(o)
	return &plAt{Lat: &a, Lon: &o}, true
}

// plPair reads "25.2048, 55.2708", also with N and E.
func plPair(s string) (*plAt, bool) {
	m := rePair.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return nil, false
	}
	sign := func(v, side, minus string) string {
		if side == minus {
			return "-" + strings.TrimLeft(v, "+-")
		}
		return v
	}
	return plPoint(sign(m[1], strings.ToUpper(m[2]), "S"), sign(m[3], strings.ToUpper(m[4]), "W"))
}

func plDMS(s string) (*plAt, bool) {
	m := reDMS.FindAllStringSubmatch(s, -1)
	if len(m) != 2 {
		return nil, false
	}
	var la, lo string
	for _, x := range m {
		d, _ := strconv.ParseFloat(x[1], 64)
		mi, _ := strconv.ParseFloat(cmp.Or(x[2], "0"), 64)
		se, _ := strconv.ParseFloat(cmp.Or(x[3], "0"), 64)
		if mi >= 60 || se >= 60 {
			return nil, false
		}
		v := d + mi/60 + se/3600
		side := strings.ToUpper(x[4])
		if side == "S" || side == "W" {
			v = -v
		}
		if t := strconv.FormatFloat(v, 'f', 7, 64); side == "N" || side == "S" {
			la = t
		} else {
			lo = t
		}
	}
	if la == "" || lo == "" {
		return nil, false
	}
	return plPoint(la, lo)
}

// plPlus reads a whole plus code (Open Location Code), such as 7HQQ6793+4F.
func plPlus(s string) (*plAt, bool) {
	const digits = "23456789CFGHJMPQRVWX"
	s = strings.ToUpper(strings.TrimSpace(s))
	if !rePlus.MatchString(s) {
		return nil, false
	}
	s = strings.Replace(s, "+", "", 1)
	lat, lon, step := -90.0, -180.0, 20.0
	for i := 0; i < 10; i += 2 {
		lat += float64(strings.IndexByte(digits, s[i])) * step
		lon += float64(strings.IndexByte(digits, s[i+1])) * step
		step /= 20
	}
	dy, dx := step*20, step*20 // the size of what is left
	for i := 10; i < len(s); i++ {
		n := strings.IndexByte(digits, s[i])
		dy, dx = dy/5, dx/4
		lat += float64(n/4) * dy
		lon += float64(n%4) * dx
	}
	return plPoint(strconv.FormatFloat(lat+dy/2, 'f', 7, 64), strconv.FormatFloat(lon+dx/2, 'f', 7, 64))
}

func plGeohash(s string) (*plAt, bool) {
	const digits = "0123456789bcdefghjkmnpqrstuvwxyz"
	la, lo := [2]float64{-90, 90}, [2]float64{-180, 180}
	even := true
	for _, c := range s {
		n := strings.IndexRune(digits, c)
		for b := 4; b >= 0; b-- {
			v := &la
			if even {
				v = &lo
			}
			mid := (v[0] + v[1]) / 2
			if n>>b&1 == 1 {
				v[0] = mid
			} else {
				v[1] = mid
			}
			even = !even
		}
	}
	return plPoint(strconv.FormatFloat((la[0]+la[1])/2, 'f', 7, 64), strconv.FormatFloat((lo[0]+lo[1])/2, 'f', 7, 64))
}

// plGe0 reads Organic Maps' and CoMaps' short code (ge0LatLon the other way round).
func plGe0(s string) (*plAt, bool) {
	const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	if len(s) < 5 || len(s) > 11 {
		return nil, false
	}
	var la, lo int64
	shift := 27
	for i := 1; i < len(s) && shift >= 0; i++ {
		n := strings.IndexByte(alpha, s[i])
		if n < 0 {
			return nil, false
		}
		la |= int64(n>>5&1<<2|n>>3&1<<1|n>>1&1) << shift
		lo |= int64(n>>4&1<<2|n>>2&1<<1|n&1) << shift
		shift -= 3
	}
	if shift >= 0 { // the middle of what is left
		la |= 1 << (shift + 2)
		lo |= 1 << (shift + 2)
	}
	const whole = float64(int64(1)<<30 - 1)
	return plPoint(strconv.FormatFloat(float64(la)/whole*180-90, 'f', 7, 64), strconv.FormatFloat(float64(lo)/float64(int64(1)<<30)*360-180, 'f', 7, 64))
}

func plWord(s string) string {
	if u, err := url.PathUnescape(strings.ReplaceAll(s, "+", " ")); err == nil {
		s = u
	}
	return plLine(s, 120)
}

// plFromLink reads one link, without asking anybody. A name alone comes back in Search.
func plFromLink(link string) (*plAt, bool) {
	low := strings.ToLower(link)
	if rest, ok := strings.CutPrefix(low, "geo:"); ok || strings.HasPrefix(low, "google.navigation:") {
		if ok {
			rest = link[len("geo:"):]
		} else {
			rest = "?" + strings.TrimPrefix(link[len("google.navigation:"):], "?")
		}
		at, params, _ := strings.Cut(rest, "?")
		v, _ := url.ParseQuery(params)
		q, name := cmp.Or(v.Get("q"), v.Get("ll")), ""
		if i := strings.IndexByte(q, '('); i > 0 && strings.HasSuffix(q, ")") {
			q, name = q[:i], plLine(q[i+1:len(q)-1], 120)
		}
		if x, ok := plPair(q); ok {
			x.Name = name
			return x, true
		}
		if x, ok := plPair(strings.SplitN(at, ";", 2)[0]); ok {
			x.Name = plLine(q, 120)
			return x, true
		}
		if q = plLine(q, 200); q != "" {
			return &plAt{Name: plLine(q, 120), Search: q}, true
		}
		return nil, false
	}
	u, err := url.Parse(link)
	if err != nil || u.Host == "" && u.Scheme != "waze" {
		return nil, false
	}
	host, v := strings.ToLower(u.Hostname()), u.Query()
	first := func(keys ...string) (*plAt, bool) {
		for _, k := range keys {
			if x, ok := plPair(strings.TrimPrefix(strings.TrimPrefix(v.Get(k), "loc:"), "ll.")); ok {
				return x, true
			}
		}
		return nil, false
	}
	switch {
	case strings.HasPrefix(host, "consent.google.") && v.Get("continue") != "":
		return plFromLink(v.Get("continue"))
	case plGoogle(host):
		name := ""
		if _, rest, ok := strings.Cut(u.EscapedPath(), "/place/"); ok {
			name = plWord(strings.SplitN(rest, "/", 2)[0])
		}
		if m := rePin.FindAllStringSubmatch(link, -1); m != nil {
			if x, ok := plPoint(m[len(m)-1][1], m[len(m)-1][2]); ok {
				x.Name = name
				if _, isPair := plPair(name); isPair || strings.Contains(name, "°") {
					x.Name = ""
				}
				return x, true
			}
		}
		if x, ok := plPair(name); ok {
			return x, true
		}
		if x, ok := plDMS(name); ok {
			return x, true
		}
		if x, ok := first("destination", "daddr", "q", "query", "ll", "viewpoint"); ok {
			return x, true
		}
		if m := reCenter.FindStringSubmatch(link); m != nil {
			if x, ok := plPoint(m[1], m[2]); ok {
				x.Name = name
				return x, true
			}
		}
		if x, ok := first("center", "sll"); ok {
			return x, true
		}
		if _, rest, ok := strings.Cut(u.EscapedPath(), "/dir/"); ok && name == "" { // the last stop with a name
			for _, s := range strings.Split(rest, "/") {
				if s = plWord(s); s == "" || strings.HasPrefix(s, "@") || strings.HasPrefix(s, "data=") {
					continue
				}
				if x, ok := plPair(s); ok {
					return x, true
				}
				name = s
			}
		}
		if name = cmp.Or(name, plLine(cmp.Or(v.Get("destination"), v.Get("daddr"), v.Get("q"), v.Get("query")), 200)); name != "" {
			return &plAt{Name: plLine(name, 120), Search: name}, true
		}
	case host == "waze.com" || strings.HasSuffix(host, ".waze.com") || u.Scheme == "waze":
		if x, ok := first("ll", "latlng", "to"); ok {
			return x, true
		}
		if m := reGeohash.FindStringSubmatch(u.Path); m != nil {
			return plGeohash(m[1])
		}
		if q := plLine(v.Get("q"), 200); q != "" {
			return &plAt{Name: plLine(q, 120), Search: q}, true
		}
	case strings.HasSuffix(host, "openstreetmap.org") || host == "osm.org":
		if x, ok := plPoint(v.Get("mlat"), v.Get("mlon")); ok {
			return x, true
		}
		if m := reMapHash.FindStringSubmatch(link); m != nil {
			return plPoint(m[1], m[2])
		}
	case host == "maps.apple.com" || host == "maps.apple":
		if x, ok := first("coordinate", "ll", "daddr", "q", "sll"); ok {
			x.Name = plLine(cmp.Or(v.Get("name"), v.Get("q")), 120)
			return x, true
		}
	case host == "omaps.app" || host == "ge0.me" || host == "comaps.at":
		s := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
		if x, ok := plGe0(s[0]); ok {
			if len(s) > 1 {
				x.Name = strings.ReplaceAll(plWord(s[1]), "_", " ")
			}
			return x, true
		}
	case strings.HasSuffix(host, "here.com"):
		if s := strings.SplitN(path.Base(u.Path), ",", 3); len(s) >= 2 {
			if x, ok := plPoint(s[0], s[1]); ok {
				if len(s) == 3 {
					x.Name = plLine(s[2], 120)
				}
				return x, true
			}
		}
	case host == "plus.codes":
		return plPlus(strings.Trim(u.Path, "/"))
	default: // any other map's link: the usual names for a position
		if x, ok := plPoint(cmp.Or(v.Get("mlat"), v.Get("lat")), cmp.Or(v.Get("mlon"), v.Get("lon"), v.Get("lng"))); ok {
			return x, true
		}
		if x, ok := first("ll", "q"); ok {
			return x, true
		}
	}
	return nil, false
}

// read finds the position in what was pasted. A short Google link has none in it: the hub follows
// it, which tells Google's servers that somebody opened it, and asks no other server.
func (p *Places) read(ctx context.Context, text string) (*plAt, error) {
	text = strings.TrimSpace(text)
	if len(text) > 8000 {
		return nil, errors.New("that's too long for a link")
	}
	for _, f := range []func(string) (*plAt, bool){plPair, plDMS, plPlus} {
		if x, ok := f(text); ok {
			return x, nil
		}
	}
	link := strings.TrimRight(reLink.FindString(text), ".,;)")
	if strings.HasPrefix(strings.ToLower(link), "geo:") && strings.Contains(link, "(") {
		link = reLink.FindString(text) // the name in it ends in a bracket
	}
	if link == "" {
		return nil, errors.New("there is no position in that: paste a link from a map app, or numbers like 25.1972, 55.2744")
	}
	best, _ := plFromLink(link)
	for hop := 0; hop < 6 && best == nil; hop++ {
		u, err := url.Parse(link)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Port() != "" || !p.short(strings.ToLower(u.Hostname())) {
			break
		}
		u.Scheme, u.User = "https", nil
		req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if err != nil {
			break
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) RaidPilot")
		res, err := p.client.Do(req)
		if err != nil {
			return nil, errors.New("the link's server can't be reached now")
		}
		res.Body.Close()
		to := res.Header.Get("Location")
		if to == "" {
			break
		}
		next, err := u.Parse(to)
		if err != nil {
			break
		}
		link = next.String()
		best, _ = plFromLink(link)
	}
	if best == nil {
		return nil, errors.New("there is no position in that link: open it in the map app, and copy the numbers")
	}
	if best.Name == "" && link != "" { // "Burj Khalifa https://maps.app.goo.gl/…", as map apps share it
		before, _, _ := strings.Cut(text, "http")
		if s := plLine(strings.SplitN(strings.TrimSpace(before), "\n", 2)[0], 80); before != text {
			best.Name = s
		}
	}
	return best, nil
}

// ---------- files from other apps ----------

var (
	reTag   = regexp.MustCompile(`<[^>]+>`)
	reBreak = regexp.MustCompile(`(?i)<(?:br|/p|/div|/li|/tr)\b[^>]*>`)
)

// plPlain makes text of a description that was a piece of a web page.
func plPlain(s string) string {
	if strings.Contains(s, "<") {
		s = reTag.ReplaceAllString(reBreak.ReplaceAllString(s, "\n"), "")
	}
	s = strings.TrimSpace(html.UnescapeString(s))
	if r := []rune(s); len(r) > 20_000 {
		s = string(r[:20_000])
	}
	return s
}

// plImport reads GPX, KML, KMZ, GeoJSON and CSV, as map apps and Google's export write them.
func plImport(name string, b []byte) ([]*plPlace, error) {
	base := plLine(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)), 60)
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	head := bytes.TrimSpace(b[:min(len(b), 2000)])
	var out []*plPlace
	var err error
	switch {
	case bytes.HasPrefix(b, []byte("PK\x03\x04")):
		z, e := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if e != nil {
			return nil, errors.New("that zip can't be read")
		}
		for _, f := range z.File {
			ext := strings.ToLower(path.Ext(f.Name))
			if f.FileInfo().IsDir() || !slices.Contains([]string{".kml", ".gpx", ".geojson", ".json", ".csv"}, ext) || len(out) > plMost {
				continue
			}
			r, e := f.Open()
			if e != nil {
				continue
			}
			in, e := io.ReadAll(io.LimitReader(r, plMostImport))
			r.Close()
			if e != nil || bytes.HasPrefix(in, []byte("PK")) {
				continue
			}
			got, e := plImport(f.Name, in)
			if e == nil {
				if ext == ".kml" && len(z.File) < 200 && strings.EqualFold(path.Base(f.Name), "doc.kml") {
					for _, x := range got {
						if x.Group == "doc" {
							x.Group = base
						}
					}
				}
				out = append(out, got...)
			}
		}
	case bytes.HasPrefix(head, []byte("{")), bytes.HasPrefix(head, []byte("[")):
		out, err = plGeoJSON(b, base)
	case bytes.HasPrefix(head, []byte("<")) && bytes.Contains(head, []byte("<gpx")):
		out, err = plGPX(b, base)
	case bytes.HasPrefix(head, []byte("<")):
		out, err = plKML(b, base)
	default:
		out, err = plCSV(b, base)
	}
	if err != nil {
		return nil, err
	}
	out = slices.DeleteFunc(out, func(x *plPlace) bool { return x.clean() != nil })
	if len(out) == 0 {
		return nil, errors.New("there are no places in that file: it takes GPX, KML, KMZ, GeoJSON and CSV")
	}
	return out, nil
}

func plMake(name, address, about, group string, at *plAt) *plPlace {
	x := &plPlace{Name: plLine(name, 120), Address: plLine(address, 300), About: plPlain(about), Group: plLine(group, 60)}
	if at != nil {
		x.Lat, x.Lon = at.Lat, at.Lon
	}
	if x.Lat == nil && x.Address == "" {
		x.Address = x.Name // a name alone: the map app looks for it
	}
	return x
}

func plGeoJSON(b []byte, group string) ([]*plPlace, error) {
	var in struct {
		Features []struct {
			Geometry *struct {
				Type   string
				Coords json.RawMessage `json:"coordinates"`
			}
			Properties map[string]any
		}
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, errors.New("that file can't be read as GeoJSON")
	}
	var out []*plPlace
	for _, f := range in.Features {
		text := func(m map[string]any, keys ...string) string {
			for k, v := range m {
				if s, ok := v.(string); ok && s != "" && slices.Contains(keys, strings.ToLower(k)) {
					return s
				}
			}
			return ""
		}
		sub, _ := f.Properties["location"].(map[string]any)
		if sub == nil {
			sub, _ = f.Properties["Location"].(map[string]any)
		}
		var at *plAt
		var c []float64
		if f.Geometry != nil && f.Geometry.Type == "Point" && json.Unmarshal(f.Geometry.Coords, &c) == nil && len(c) >= 2 {
			at, _ = plPoint(fmtCoord(c[1]), fmtCoord(c[0]))
		}
		link := text(f.Properties, "google_maps_url", "google maps url")
		if at == nil && link != "" {
			if x, ok := plFromLink(link); ok && x.Lat != nil {
				at = x
			}
		}
		name := cmp.Or(text(f.Properties, "name", "title"), text(sub, "name", "business name"))
		addr := cmp.Or(text(f.Properties, "address"), text(sub, "address"))
		x := plMake(cmp.Or(name, addr), addr, cmp.Or(text(f.Properties, "about", "description", "desc", "note", "comment"), text(sub, "note")), cmp.Or(text(f.Properties, "group", "folder", "list"), group), at)
		x.Icon, x.Mode = text(f.Properties, "icon"), text(f.Properties, "mode")
		x.Star, _ = f.Properties["star"].(bool)
		out = append(out, x)
	}
	return out, nil
}

func plGPX(b []byte, group string) ([]*plPlace, error) {
	var in struct {
		Points []struct {
			Lat  string `xml:"lat,attr"`
			Lon  string `xml:"lon,attr"`
			Name string `xml:"name"`
			Desc string `xml:"desc"`
			Cmt  string `xml:"cmt"`
			Type string `xml:"type"`
		} `xml:"wpt"`
	}
	if err := plXML(b, &in); err != nil {
		return nil, errors.New("that file can't be read as GPX")
	}
	var out []*plPlace
	for _, p := range in.Points {
		if at, ok := plPoint(p.Lat, p.Lon); ok {
			out = append(out, plMake(cmp.Or(strings.TrimSpace(p.Name), p.Lat+", "+p.Lon), "", cmp.Or(p.Desc, p.Cmt), cmp.Or(p.Type, group), at))
		}
	}
	return out, nil
}

func plXML(b []byte, v any) error {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	return d.Decode(v)
}

type kmlBox struct {
	Name  string   `xml:"name"`
	Docs  []kmlBox `xml:"Document"`
	Boxes []kmlBox `xml:"Folder"`
	Marks []struct {
		Name    string `xml:"name"`
		About   string `xml:"description"`
		Address string `xml:"address"`
		At      string `xml:"Point>coordinates"`
	} `xml:"Placemark"`
}

func plKML(b []byte, group string) ([]*plPlace, error) {
	var in kmlBox
	if err := plXML(b, &in); err != nil {
		return nil, errors.New("that file can't be read as KML")
	}
	var out []*plPlace
	var walk func(k kmlBox, group string, deep int)
	walk = func(k kmlBox, group string, deep int) {
		for _, m := range k.Marks {
			c := strings.Split(strings.TrimSpace(m.At), ",")
			if len(c) < 2 {
				if m.Address != "" {
					out = append(out, plMake(m.Name, m.Address, m.About, group, nil))
				}
				continue
			}
			if at, ok := plPoint(strings.TrimSpace(c[1]), strings.TrimSpace(c[0])); ok {
				out = append(out, plMake(m.Name, m.Address, m.About, group, at))
			}
		}
		if deep < 20 {
			for _, x := range append(slices.Clone(k.Docs), k.Boxes...) {
				walk(x, cmp.Or(strings.TrimSpace(x.Name), group), deep+1)
			}
		}
	}
	walk(in, group, 0)
	return out, nil
}

// plCSV reads a table with names at the top. Google's lists have Title, Note, URL, Tags, Comment:
// the link often has no position in it, only the name.
func plCSV(b []byte, group string) ([]*plPlace, error) {
	r := csv.NewReader(bytes.NewReader(b))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, errors.New("that file can't be read as a table")
	}
	col := map[string]int{}
	start := -1
	for i, row := range rows[:min(len(rows), 10)] { // Google writes a line about the list first
		for j, c := range row {
			switch strings.ToLower(strings.TrimSpace(c)) {
			case "title", "name":
				col["name"], start = j+1, i+1
			case "note", "description", "about", "desc":
				col["about"] = j + 1
			case "comment":
				col["comment"] = j + 1
			case "url", "link":
				col["url"] = j + 1
			case "lat", "latitude":
				col["lat"] = j + 1
			case "lon", "lng", "long", "longitude":
				col["lon"] = j + 1
			case "address":
				col["address"] = j + 1
			case "group", "category", "list", "folder":
				col["group"] = j + 1
			}
		}
		if start > 0 {
			break
		}
		clear(col)
	}
	if start < 0 {
		return nil, errors.New("there are no places in that file: a table needs a column called Name or Title")
	}
	var out []*plPlace
	for _, row := range rows[start:] {
		get := func(k string) string {
			if i := col[k]; i > 0 && i <= len(row) {
				return strings.TrimSpace(row[i-1])
			}
			return ""
		}
		at, _ := plPoint(get("lat"), get("lon"))
		if at == nil && get("url") != "" {
			if x, ok := plFromLink(get("url")); ok && x.Lat != nil {
				at = x
			}
		}
		if get("name") == "" && at == nil {
			continue
		}
		about := strings.TrimSpace(get("about") + "\n" + get("comment"))
		out = append(out, plMake(get("name"), get("address"), about, cmp.Or(get("group"), group), at))
	}
	return out, nil
}

// ---------- files for other apps ----------

func plExport(ext string, list []*plPlace) ([]byte, string) {
	var b strings.Builder
	at := func(x *plPlace) (string, string) { return fmtCoord(*x.Lat), fmtCoord(*x.Lon) }
	switch ext {
	case "gpx":
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<gpx version="1.1" creator="RaidPilot" xmlns="http://www.topografix.com/GPX/1/1">` + "\n")
		for _, x := range list {
			if x.Lat == nil {
				continue
			}
			la, lo := at(x)
			fmt.Fprintf(&b, "  <wpt lat=\"%s\" lon=\"%s\"><name>%s</name>", la, lo, xmlText(x.Name))
			if x.About != "" {
				fmt.Fprintf(&b, "<desc>%s</desc>", xmlText(x.About))
			}
			if x.Group != "" {
				fmt.Fprintf(&b, "<type>%s</type>", xmlText(x.Group))
			}
			b.WriteString("</wpt>\n")
		}
		b.WriteString("</gpx>\n")
		return []byte(b.String()), "application/gpx+xml"
	case "kml":
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<kml xmlns="http://www.opengis.net/kml/2.2">` + "\n<Document>\n  <name>RaidPilot places</name>\n")
		groups := []string{}
		for _, x := range list {
			if x.Lat != nil && !slices.Contains(groups, x.Group) {
				groups = append(groups, x.Group)
			}
		}
		slices.Sort(groups)
		for _, g := range groups {
			if g != "" {
				fmt.Fprintf(&b, "  <Folder><name>%s</name>\n", xmlText(g))
			}
			for _, x := range list {
				if x.Lat == nil || x.Group != g {
					continue
				}
				la, lo := at(x)
				fmt.Fprintf(&b, "  <Placemark><name>%s</name>", xmlText(x.Name))
				if x.Address != "" {
					fmt.Fprintf(&b, "<address>%s</address>", xmlText(x.Address))
				}
				if x.About != "" {
					fmt.Fprintf(&b, "<description>%s</description>", xmlText(x.About))
				}
				fmt.Fprintf(&b, "<Point><coordinates>%s,%s</coordinates></Point></Placemark>\n", lo, la)
			}
			if g != "" {
				b.WriteString("  </Folder>\n")
			}
		}
		b.WriteString("</Document>\n</kml>\n")
		return []byte(b.String()), "application/vnd.google-earth.kml+xml"
	case "geojson":
		fs := []map[string]any{}
		for _, x := range list {
			m := map[string]any{"name": x.Name}
			for k, v := range map[string]string{"address": x.Address, "about": x.About, "group": x.Group, "icon": x.Icon, "mode": x.Mode} {
				if v != "" {
					m[k] = v
				}
			}
			if x.Star {
				m["star"] = true
			}
			f := map[string]any{"type": "Feature", "geometry": nil, "properties": m}
			if x.Lat != nil {
				f["geometry"] = map[string]any{"type": "Point", "coordinates": []float64{*x.Lon, *x.Lat}}
			}
			fs = append(fs, f)
		}
		return mustJSON(map[string]any{"type": "FeatureCollection", "features": fs}), "application/geo+json"
	}
	return nil, ""
}
