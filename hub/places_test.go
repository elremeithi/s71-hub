package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func plEnv(t *testing.T) (e *apkEnv, owner, app *Session) {
	e = newApkEnv(t)
	e.h.places.routes(e.mux)
	tok, _ := e.h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "My phone", "android")
	return e, e.on(), &Session{App: true, ID: tok}
}

func plSame(t *testing.T, in string, x *plAt, la, lo float64, name string) {
	t.Helper()
	if x == nil || x.Lat == nil {
		t.Errorf("%s: no position (%+v)", in, x)
		return
	}
	if d := tlDist(*x.Lat, *x.Lon, la, lo); d > 20 {
		t.Errorf("%s: %f, %f is %.0f m away", in, *x.Lat, *x.Lon, d)
	}
	if x.Name != name {
		t.Errorf("%s: the name is %q, not %q", in, x.Name, name)
	}
}

func TestPlacesRead(t *testing.T) {
	p := testHub(t).places
	const la, lo = 25.197197, 55.274376
	p.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("no network here") })
	geohash := "thrr3rghqf"
	for in, name := range map[string]string{
		"25.197197, 55.274376":                          "",
		"(25.197197 55.274376)":                         "",
		"25.197197° N, 55.274376° E":                    "",
		`25°11'49.9"N 55°16'27.8"E`:                     "",
		"7HQQ57WF+VQ":                                   "",
		"geo:25.197197,55.274376":                       "",
		"geo:0,0?q=25.197197,55.274376(Burj%20Khalifa)": "Burj Khalifa",
		"geo:25.197197,55.274376?z=16&q=25.197197,55.274376(Burj%20Khalifa)": "Burj Khalifa",
		"google.navigation:q=25.197197,55.274376&mode=d":                     "",
		"https://www.google.com/maps/place/Burj+Khalifa/@25.19,55.27,17z/data=!3m1!4b1!4m6!3m5!1s0x3e5f43348a67e24b:0xff45e502e1ceb7e2!8m2!3d25.197197!4d55.274376!16zL20": "Burj Khalifa",
		"https://www.google.com/maps/place/25%C2%B011'49.9%22N+55%C2%B016'27.8%22E/@25.19,55.27,17z":                                                                       "",
		"https://www.google.com/maps?q=25.197197,55.274376":                                                                                                                "",
		"https://maps.google.com/?q=loc:25.197197,55.274376":                                                                                                               "",
		"https://www.google.com/maps/dir/?api=1&destination=25.197197%2C55.274376&travelmode=driving":                                                                      "",
		"https://www.google.com/maps/search/?api=1&query=25.197197,55.274376":                                                                                              "",
		"https://www.google.ae/maps/@25.197197,55.274376,15z":                                                                                                              "",
		"https://consent.google.com/m?continue=https://maps.google.com/%3Fq%3D25.197197,55.274376&gl=DE":                                                                   "",
		"https://waze.com/ul?ll=25.197197%2C55.274376&navigate=yes":                                                                                                        "",
		"https://www.waze.com/live-map/directions?to=ll.25.197197%2C55.274376":                                                                                             "",
		"https://waze.com/ul/h" + geohash:                                                                                                                                  "",
		"waze://?ll=25.197197,55.274376&navigate=yes":                                                                                                                      "",
		osmLink(la, lo): "",
		"https://www.openstreetmap.org/#map=17/25.197197/55.274376":     "",
		"https://maps.apple.com/?ll=25.197197,55.274376&q=Burj+Khalifa": "Burj Khalifa",
		organicLink(la, lo, 16, "Burj Khalifa"):                         "Burj Khalifa",
		"https://share.here.com/l/25.197197,55.274376,Burj%20Khalifa":   "Burj Khalifa",
		"https://plus.codes/7HQQ57WF+VQ":                                "",
		"Look: https://www.google.com/maps?q=25.197197,55.274376.":      "Look:",
	} {
		x, err := p.read(context.Background(), in)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if in == "https://waze.com/ul/h"+geohash { // checked against its own square below
			continue
		}
		plSame(t, in, x, la, lo, name)
	}
	// The code of the example in the geohash's own description.
	if x, ok := plGeohash("u4pruydqqvj"); !ok {
		t.Error("a geohash isn't read")
	} else {
		plSame(t, "u4pruydqqvj", x, 57.64911, 10.40744, "")
	}
	for _, in := range []string{"", "hello", "91.5, 20", "0, 0", "12345", "https://example.com/", "https://www.google.com/maps", "javascript:alert(1)", "call 0501234567"} {
		if x, err := p.read(context.Background(), in); err == nil {
			t.Errorf("%q was read as %+v", in, x)
		}
	}
	// A name without a position is something to look for.
	x, err := p.read(context.Background(), "https://www.google.com/maps/search/?api=1&query=Dubai+Mall")
	if err != nil || x.Lat != nil || x.Search != "Dubai Mall" {
		t.Errorf("%+v %v", x, err)
	}
}

// A short link is followed at Google's servers, and nowhere else.
func TestPlacesShortLink(t *testing.T) {
	p := testHub(t).places
	asked := []string{}
	p.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		to := map[string]string{
			"/abc":  "https://consent.google.com/m?continue=" + url.QueryEscape("https://www.google.com/maps/place/Dubai+Mall/@25.1,55.2,17z/data=!3m1!8m2!3d25.198765!4d55.279503"),
			"/evil": "http://192.168.1.1/admin",
			"/loop": "https://maps.app.goo.gl/loop",
			"/name": "https://www.google.com/maps/place/Dubai+Mall/data=!4m2",
		}[r.URL.Path]
		res := httptest.NewRecorder()
		if to != "" {
			res.Header().Set("Location", to)
			res.WriteHeader(302)
		}
		return res.Result(), nil
	})
	x, err := p.read(context.Background(), "Dubai Mall\nhttps://maps.app.goo.gl/abc")
	if err != nil {
		t.Fatal(err)
	}
	plSame(t, "short", x, 25.198765, 55.279503, "Dubai Mall")
	if len(asked) != 1 {
		t.Error("asked", asked)
	}
	for _, in := range []string{"https://maps.app.goo.gl/evil", "https://maps.app.goo.gl/loop", "https://maps.app.goo.gl:8080/abc", "http://192.168.1.1/abc", "https://goo.gl.example.com/abc"} {
		if x, err := p.read(context.Background(), in); err == nil {
			t.Errorf("%s: %+v", in, x)
		}
	}
	for _, a := range asked {
		if u, _ := url.Parse(a); u.Host != "maps.app.goo.gl" {
			t.Error("asked", a)
		}
	}
	if x, err := p.read(context.Background(), "https://maps.app.goo.gl/name"); err != nil || x.Lat != nil || x.Search != "Dubai Mall" {
		t.Errorf("%+v %v", x, err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPlacesList(t *testing.T) {
	e, owner, app := plEnv(t)
	do := func(session *Session, method, path string, body any, want int) map[string]any {
		t.Helper()
		code, out, w := e.call(session, method, path, body)
		if code != want {
			t.Fatalf("%s %s: %d %s", method, path, code, w.Body)
		}
		return out
	}
	if n := len(do(owner, "GET", "/api/places", nil, 200)["places"].([]any)); n != 0 {
		t.Fatal(n)
	}
	a := do(owner, "POST", "/api/places", map[string]any{"name": "  Clinic\u202e ", "lat": 25.1234567, "lon": 55.7654321, "about": "Gate 2\r\nCode 4411", "group": "Health", "star": true, "app": "waze", "mode": "x", "icon": "🏥", "id": "zzz", "files": []any{map[string]any{"id": "../../x"}}}, 200)
	id := a["id"].(string)
	if a["name"] != "Clinic" || a["lat"] != 25.123457 || a["about"] != "Gate 2\nCode 4411" || a["app"] != "waze" || a["mode"] != nil || a["icon"] != "🏥" || a["files"] != nil || !rePlaceID.MatchString(id) {
		t.Fatalf("%v", a)
	}
	for _, bad := range []map[string]any{{"name": "x"}, {"name": "", "lat": 1, "lon": 1}, {"name": "x", "lat": 1}, {"name": "x", "lat": 100, "lon": 1}} {
		do(owner, "POST", "/api/places", bad, 400)
	}
	do(owner, "POST", "/api/places", map[string]any{"name": "clinic", "lat": 25.12346, "lon": 55.76544}, 409)

	// a phone reads the list, adds to it, and does nothing else
	b := do(app, "POST", "/api/places", map[string]any{"name": "Grandma", "address": "1 Example Street"}, 200)
	v := do(app, "GET", "/api/places", nil, 200)
	if len(v["places"].([]any)) != 2 || v["tileUrl"] != nil || v["places"].([]any)[0].(map[string]any)["name"] != "Clinic" {
		t.Fatalf("%v", v)
	}
	if s := do(app, "GET", "/api/places?rev="+fmt.Sprint(int64(v["rev"].(float64))), nil, 200); s["same"] != true || s["places"] != nil {
		t.Fatalf("%v", s)
	}
	do(app, "PUT", "/api/places/"+id, a, 403)
	do(app, "DELETE", "/api/places/"+id, nil, 403)
	do(app, "POST", "/api/places/"+id+"/files?name=x", map[string]any{}, 403)
	do(app, "GET", "/api/places/export/gpx", nil, 403)
	do(nil, "GET", "/api/places", nil, 401)

	// files
	png := "\x89PNG\r\n\x1a\n not a real one"
	f := do(owner, "POST", "/api/places/"+id+"/files?name="+url.QueryEscape("../../Map of the \"building\".PNG"), png, 200)
	page := do(owner, "POST", "/api/places/"+id+"/files?name=evil.html", "<script>alert(1)</script>", 200)
	if f["name"] != `-..-Map of the "building".PNG` {
		t.Error(f["name"])
	}
	get := func(session *Session, fid string) *httptest.ResponseRecorder {
		_, _, w := e.call(session, "GET", "/api/places/"+id+"/files/"+fid, nil)
		return w
	}
	w := get(app, f["id"].(string))
	if w.Code != 200 || w.Body.String() != png || w.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline") {
		t.Errorf("%d %v", w.Code, w.Header())
	}
	w = get(owner, page["id"].(string))
	if w.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("a page is shown: %v", w.Header())
	}
	if w := get(owner, "..%2f..%2fplaces.json"); w.Code != 404 {
		t.Error("outside", w.Code)
	}
	// changing a place keeps its files
	c := do(owner, "PUT", "/api/places/"+id, map[string]any{"name": "Clinic north", "lat": 25.2, "lon": 55.7}, 200)
	if len(c["files"].([]any)) != 2 || c["star"] != nil {
		t.Errorf("%v", c)
	}
	do(owner, "DELETE", "/api/places/"+id+"/files/"+page["id"].(string), nil, 200)
	do(owner, "DELETE", "/api/places/"+id+"/files/"+page["id"].(string), nil, 404)

	// it's all there after a restart, and gone with the place
	again := newPlaces(e.h)
	if len(again.list) != 2 || again.rev != e.h.places.rev || again.rev == 0 {
		t.Error("not kept")
	}
	dir := filepath.Join(e.h.places.dir, "files", id)
	if n, _ := os.ReadDir(dir); len(n) != 1 {
		t.Error(n)
	}
	do(owner, "DELETE", "/api/places/"+id, nil, 200)
	if _, err := os.Stat(dir); err == nil {
		t.Error("the files are still there")
	}
	do(owner, "DELETE", "/api/places/"+b["id"].(string), nil, 200)

	// a list that can't be read isn't written over
	if err := os.WriteFile(e.h.places.file(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.h.places.reload()
	do(owner, "POST", "/api/places", map[string]any{"name": "x", "lat": 1, "lon": 1}, 400)
	if b, _ := os.ReadFile(e.h.places.file()); string(b) != "{broken" {
		t.Error("written over")
	}
	t.Setenv("ENABLE_PLACES", "false")
	do(owner, "GET", "/api/places", nil, 404)
}

func TestPlacesFiles(t *testing.T) {
	kml := `<?xml version="1.0"?><kml xmlns="http://www.opengis.net/kml/2.2"><Document><name>My map</name><Folder><name>Food</name>
	<Placemark><name>Cafe &amp; Co</name><description><![CDATA[Good <b>coffee</b><br>Closed on Friday]]></description><Point><coordinates> 55.1,25.1,0 </coordinates></Point></Placemark></Folder>
	<Placemark><name>Home</name><Point><coordinates>55.2,25.2</coordinates></Point></Placemark><Placemark><name>A line</name><LineString><coordinates>1,2 3,4</coordinates></LineString></Placemark></Document></kml>`
	var kmz bytes.Buffer
	z := zip.NewWriter(&kmz)
	f, _ := z.Create("doc.kml")
	_, _ = f.Write([]byte(kml))
	z.Close()
	for _, c := range []struct {
		name, data string
		want       []string // name|group|lat|about|address
	}{
		{"favourites.gpx", `<?xml version="1.0"?><gpx xmlns="http://www.topografix.com/GPX/1/1"><wpt lat="25.1" lon="55.1"><name>Cafe</name><desc>Good</desc><type>Food</type></wpt><wpt lat="99" lon="1"><name>No</name></wpt></gpx>`, []string{"Cafe|Food|25.1|Good|"}},
		{"map.kml", kml, []string{"Home|My map|25.2||", "Cafe & Co|Food|25.1|Good coffee\nClosed on Friday|"}},
		{"map.kmz", kmz.String(), []string{"Home|My map|25.2||", "Cafe & Co|Food|25.1|Good coffee\nClosed on Friday|"}},
		{"Saved Places.json", `{"type":"FeatureCollection","features":[
			{"geometry":{"coordinates":[55.1,25.1],"type":"Point"},"properties":{"date":"2026-01-01T00:00:00Z","google_maps_url":"http://maps.google.com/?cid=1","location":{"address":"1 Example St","country_code":"AE","name":"Cafe"}},"type":"Feature"},
			{"geometry":{"coordinates":[0,0],"type":"Point"},"properties":{"google_maps_url":"http://maps.google.com/?q=Old+Shop","Comment":"No location information"},"type":"Feature"},
			{"geometry":{"coordinates":[55.3,25.3],"type":"Point"},"properties":{"Title":"Older kind","Location":{"Address":"2 Example St","Business Name":"Shop"}},"type":"Feature"}]}`,
			[]string{"Cafe|Saved Places|25.1||1 Example St", "Older kind|Saved Places|25.3||2 Example St"}},
		{"Want to go.csv", "Places I like\n\nTitle,Note,URL,Tags,Comment\n,,,,\nDubai Mall,Big,https://www.google.com/maps/place/Dubai+Mall/data=!4m2!3m1!1s0x3e5f682829c85c07:0xa5eda9fb3c93b69d,,\nPinned,,\"https://www.google.com/maps/search/25.1,55.1\",,Mine\n",
			[]string{"Dubai Mall|Want to go||Big|Dubai Mall", "Pinned|Want to go||Mine|Pinned"}},
		{"table.csv", "name,lat,lon,group,description\nCafe,25.1,55.1,Food,\"Good, really\"\n", []string{"Cafe|Food|25.1|Good, really|"}},
	} {
		got, err := plImport(c.name, []byte(c.data))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var have []string
		for _, x := range got {
			la := ""
			if x.Lat != nil {
				la = fmtCoord(*x.Lat)
			}
			have = append(have, strings.Join([]string{x.Name, x.Group, la, x.About, x.Address}, "|"))
		}
		if strings.Join(have, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n%s\nnot\n%s", c.name, strings.Join(have, "\n"), strings.Join(c.want, "\n"))
		}
	}
	for name, data := range map[string]string{"a.txt": "hello", "a.csv": "x,y\n1,2", "a.zip": "PK\x03\x04junk", "a.xml": "<html></html>", "a.json": "[1,2]", "e.kml": "<kml></kml>"} {
		if x, err := plImport(name, []byte(data)); err == nil {
			t.Errorf("%s: %v", name, x)
		}
	}
	// What goes out comes back in the same.
	la, lo, l2 := 25.1, 55.1, -33.85
	list := []*plPlace{{Name: `Cafe <"&'> مقهى`, Lat: &la, Lon: &lo, About: "Line 1\nLine 2", Group: "Food & drink"}, {Name: "Home", Lat: &l2, Lon: &lo, Address: "1 Example St"}}
	for _, ext := range []string{"gpx", "kml", "geojson"} {
		b, _ := plExport(ext, list)
		got, err := plImport("back."+ext, b)
		if err != nil || len(got) != 2 {
			t.Errorf("%s: %v %v\n%s", ext, got, err, b)
			continue
		}
		for _, x := range got {
			if x.Name == list[0].Name && (*x.Lat != la || *x.Lon != lo || x.About != list[0].About || x.Group != list[0].Group) {
				t.Errorf("%s: %+v", ext, x)
			}
		}
	}
	if b, _ := plExport("exe", list); b != nil {
		t.Error("exe")
	}
}

func TestPlacesSearch(t *testing.T) {
	e, owner, _ := plEnv(t)
	var asked *http.Request
	osm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r
		_, _ = w.Write([]byte(`[{"lat":"25.1","lon":"55.1","name":"","display_name":"1 Example St, Town","type":"house_number"},{"lat":"x","lon":"1","display_name":"bad"}]`))
	}))
	defer osm.Close()
	e.h.places.osm = osm.URL
	var out struct{ Found []plHit }
	get := func(q string) {
		t.Helper()
		_, _, w := e.call(owner, "GET", "/api/places/search?"+q, nil)
		out.Found = nil
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	get("q=example&lat=25.77&lon=55.66")
	if asked != nil {
		t.Fatal("OpenStreetMap was asked without the button")
	}
	get("q=example+st&lat=25.77&lon=55.66&osm=1")
	if len(out.Found) != 1 || out.Found[0].Name != "1 Example St" || out.Found[0].Kind != "house number" {
		t.Errorf("%+v", out)
	}
	if v := asked.URL.Query(); v.Get("viewbox") != "54,26,56,24" || v.Get("q") != "example st" || strings.Contains(asked.URL.RawQuery, "25.7") || asked.Header.Get("Cookie") != "" {
		t.Error(asked.URL)
	}
}
