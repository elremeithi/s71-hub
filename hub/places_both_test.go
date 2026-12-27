package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlacesAndTimelineAreOneList(t *testing.T) {
	h, srv, cookie, tok := timelineEnv(t)
	h.places.routes(srv.(*http.ServeMux))
	type pl struct {
		ID, Name, About string
		Lat, Lon        *float64
		Radius          int
	}
	call := func(method, path, body string, want int) pl {
		t.Helper()
		var out pl
		if w := tcall(srv, method, path, cookie, "", body, &out); w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return out
	}
	both := func(what string, want ...string) (here, there map[string]pl) {
		t.Helper()
		read := func(path string) map[string]pl {
			var v struct{ Places []pl }
			tcall(srv, "GET", path, cookie, "", "", &v)
			m := map[string]pl{}
			for _, x := range v.Places {
				m[x.Name] = x
			}
			if len(m) != len(want) || len(v.Places) != len(want) {
				t.Fatalf("%s: %s has %v, not %v", what, path, v.Places, want)
			}
			for _, n := range want {
				if m[n].ID == "" {
					t.Fatalf("%s: %s has no %s", what, path, n)
				}
			}
			return m
		}
		here, there = read("/api/places"), read("/api/timeline")
		for _, n := range want {
			if here[n].ID != there[n].ID {
				t.Fatalf("%s: %s isn't the same place", what, n)
			}
		}
		return
	}
	// from the Timeline
	a := call("POST", "/api/timeline/places", `{"name":"Home","lat":25.1,"lon":55.2,"radius":150}`, 200)
	both("named in the Timeline", "Home")
	// from Places, and from a phone
	b := call("POST", "/api/places", `{"name":"Clinic","lat":25.2,"lon":55.3,"about":"Gate 2"}`, 200)
	if w := tcall(srv, "POST", "/api/places", "", tok, `{"name":"School","lat":25.3,"lon":55.4}`, nil); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	_, there := both("added in Places", "Home", "Clinic", "School")
	if there["Clinic"].Radius != 100 {
		t.Error("size", there["Clinic"])
	}
	// changes keep what only one side knows
	call("PUT", "/api/timeline/places/"+b.ID, `{"name":"Dr Test","lat":25.21,"lon":55.3,"radius":60}`, 200)
	call("PUT", "/api/places/"+a.ID, `{"name":"Our home","lat":25.11,"lon":55.2}`, 200)
	here, there := both("changed", "Our home", "Dr Test", "School")
	if here["Dr Test"].About != "Gate 2" || *here["Dr Test"].Lat != 25.21 || there["Our home"].Radius != 150 || *there["Our home"].Lat != 25.11 {
		t.Errorf("%+v %+v", here, there)
	}
	// a long name isn't cut in Places when only the size changes
	long := strings.Repeat("n", 118)
	call("PUT", "/api/places/"+a.ID, `{"name":"`+long+`","lat":25.11,"lon":55.2}`, 200)
	call("PUT", "/api/timeline/places/"+a.ID, `{"name":"`+long[:100]+`","lat":25.11,"lon":55.2,"radius":70}`, 200)
	if _, x := h.places.find(a.ID); x.Name != long {
		t.Error("cut:", len(x.Name))
	}
	call("PUT", "/api/places/"+a.ID, `{"name":"Our home","lat":25.11,"lon":55.2}`, 200)
	// only an address: not in the Timeline
	call("PUT", "/api/places/"+b.ID, `{"name":"Dr Test","address":"1 Example Street"}`, 200)
	if len(h.timeline.places) != 2 || len(h.places.list) != 3 {
		t.Error(len(h.timeline.places), len(h.places.list))
	}
	call("PUT", "/api/places/"+b.ID, `{"name":"Dr Test","lat":25.2,"lon":55.3}`, 200)
	// deleting, with its files
	if w := tcall(srv, "POST", "/api/places/"+b.ID+"/files?name=x.txt", cookie, "", "hello", nil); w.Code != 200 {
		t.Fatal(w.Code)
	}
	call("DELETE", "/api/timeline/places/"+b.ID, "", 200)
	if _, err := os.Stat(filepath.Join(h.places.dir, "files", b.ID)); !os.IsNotExist(err) {
		t.Error("its files are still there", err)
	}
	call("DELETE", "/api/places/"+a.ID, "", 200)
	both("deleted", "School")
	call("DELETE", "/api/timeline", "", 200)
	both("the Timeline deleted", "School")
}

// Lists that were apart, from before they were one.
func TestPlacesJoin(t *testing.T) {
	h, _, _, _ := timelineEnv(t)
	f := func(v float64) *float64 { return &v }
	h.places.list = []*plPlace{{ID: "aaaaaaaaaaaa", Name: "Home", Lat: f(25.1), Lon: f(55.2), About: "x"}, {ID: "bbbbbbbbbbbb", Name: "Clinic", Lat: f(25.2), Lon: f(55.3)}, {ID: "cccccccccccc", Name: "Aunt", Address: "1 Example Street"}}
	h.timeline.places = []*tlPlace{{ID: "111111111111", Name: "home", Lat: 25.1001, Lon: 55.2, Radius: 90}, {ID: "222222222222", Name: "Work", Lat: 25.4, Lon: 55.5, Radius: 200}, {ID: "333333333333", Name: "Home", Lat: 26, Lon: 56, Radius: 50}}
	for range 2 { // the second time nothing is left to do
		h.places.join()
		if len(h.places.list) != 5 || len(h.timeline.places) != 4 {
			t.Fatalf("%d and %d", len(h.places.list), len(h.timeline.places))
		}
	}
	if x := h.timeline.places[0]; x.ID != "aaaaaaaaaaaa" || x.Radius != 90 {
		t.Errorf("%+v", x)
	}
	// what's on the disk is the same
	rev := h.places.rev
	h.timeline.reload()
	h.places.reload()
	h.places.join()
	if len(h.places.list) != 5 || len(h.timeline.places) != 4 || h.places.rev > rev+100_000 {
		t.Fatalf("again: %d and %d", len(h.places.list), len(h.timeline.places))
	}
	// a damaged list isn't replaced
	if err := os.WriteFile(h.places.file(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.places.reload()
	h.places.join()
	if b, _ := os.ReadFile(h.places.file()); string(b) != "{" {
		t.Error("the damaged file was written over")
	}
}
