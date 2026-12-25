package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const calPixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func TestCalLite(t *testing.T) {
	card := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:1\r\nFN:Ann\r\nitem1.PHOTO;ENCODING=b;TYPE=PNG:" + calPixel[:40] + "\r\n " + calPixel[40:] + "\r\nTEL;TYPE=CELL:1\r\nEND:VCARD\r\n"
	lite, photo := calLite(card)
	if !photo || strings.Contains(lite, "PHOTO") || !strings.Contains(lite, "TEL;TYPE=CELL:1\r\nEND:VCARD") {
		t.Fatalf("%v %q", photo, lite)
	}
	if b, typ := calPicture(card); typ != "image/png" || base64.StdEncoding.EncodeToString(b) != calPixel {
		t.Fatalf("%q %d", typ, len(b))
	}
	for v, want := range map[string]string{
		"PHOTO:data:image/png;base64," + calPixel:                                                    "image/png",
		"PHOTO:data:image/jpeg\\;base64\\," + calPixel:                                               "image/png", // as Radicale writes it, and its kind told wrong
		"PHOTO;VALUE=uri:https://example.com/a.png":                                                  "",
		"PHOTO;ENCODING=b:" + base64.StdEncoding.EncodeToString([]byte("<svg onload=alert(1)>")):     "",
		"PHOTO:data:text/html;base64," + base64.StdEncoding.EncodeToString([]byte("<html><script>")): "",
		"PHOTO;ENCODING=b:%%%": "",
		"PHOTO:":               "",
	} {
		if _, typ := calPicture("BEGIN:VCARD\n" + v + "\nEND:VCARD\n"); typ != want {
			t.Errorf("%s: %q", trimTo(v, 60), typ)
		}
	}
	for name, want := range map[string]bool{"a.ics": true, "a b@c.vcf": true, "": false, ".Radicale.props": false, "..": false, "a/b": false, `a\b`: false, "a\nb": false} {
		if calEntryName(name) != want {
			t.Errorf("%q", name)
		}
	}
}

func TestCalendarsPage(t *testing.T) {
	h, srv, api := calEnv(t)
	if code, v := api("GET", "/api/calendars/page", nil); code != 200 || v["on"] != false {
		t.Fatalf("while off: %d %v", code, v)
	}
	if code, _ := api("GET", "/api/calendars/contacts", nil); code != 409 {
		t.Fatalf("while off: %d", code)
	}
	calOn(t, h)
	_, v := api("POST", "/api/calendars/items", map[string]string{"kind": "calendar", "name": "Work", "color": "#ff8800"})
	_, v = api("POST", "/api/calendars/items", map[string]string{"kind": "calendar", "name": "Home"})
	_, v = api("POST", "/api/calendars/items", map[string]string{"kind": "contacts", "name": "People"})
	id := func(name string) string {
		for _, x := range v["items"].([]any) {
			if m := x.(map[string]any); m["name"] == name {
				return m["id"].(string)
			}
		}
		t.Fatalf("no %s in %v", name, v)
		return ""
	}
	work, home, people := id("Work"), id("Home"), id("People")
	_, dev := api("POST", "/api/calendars/devices", map[string]any{"name": "Phone"})
	pw := dev["password"].(string)
	at := func(cal, name string) string {
		return "/api/calendars/items/" + cal + "/entries/" + url.PathEscape(name)
	}
	get := func(path string) map[string]any {
		t.Helper()
		code, v := api("GET", path, nil)
		if code != 200 {
			t.Fatalf("%s: %d %v", path, code, v)
		}
		return v
	}
	entries := func(path, cal string) []any {
		t.Helper()
		l := get(path)["lists"].(map[string]any)[cal].(map[string]any)
		if l["error"] != nil {
			t.Fatal(l["error"])
		}
		return l["entries"].([]any)
	}
	tag := func(cal string) string {
		for _, x := range get("/api/calendars/page")["items"].([]any) {
			if m := x.(map[string]any); m["id"] == cal {
				return m["tag"].(string)
			}
		}
		return ""
	}

	// ---- the page and a phone see each other's changes
	before := tag(work)
	code, e := api("PUT", at(work, "a b.ics"), map[string]string{"data": calEvent("a", "Dentist <b>")})
	if code != 200 || e["name"] != "a b.ics" || e["etag"] == "" || !strings.Contains(e["data"].(string), "Dentist <b>") {
		t.Fatalf("a new event: %d %v", code, e)
	}
	if tag(work) == before || tag(work) != tag(work) || tag(home) == tag(work) {
		t.Fatal("the tag changes with the calendar, and only then")
	}
	if w := calDav(srv, pw, "GET", "/cal/s71/"+work+"/a%20b.ics", ""); w.Code != 200 || w.Header().Get("ETag") != e["etag"] || !strings.Contains(w.Body.String(), "Dentist") {
		t.Fatalf("the phone sees it: %d %s", w.Code, w.Body)
	}
	if w := calDav(srv, pw, "PUT", "/cal/s71/"+work+"/a%20b.ics", calEvent("a", "Dentist, moved"), "If-Match", e["etag"].(string)); w.Code != 204 && w.Code != 201 {
		t.Fatalf("the phone changes it: %d", w.Code)
	}
	if code, x := api("PUT", at(work, "a b.ics"), map[string]string{"data": calEvent("a", "Mine"), "etag": e["etag"].(string)}); code != 412 || !strings.Contains(x["error"].(string), "another device") {
		t.Fatalf("the page didn't see that change, so it must not undo it: %d %v", code, x)
	}
	if code, _ := api("DELETE", at(work, "a b.ics")+"?etag="+url.QueryEscape(e["etag"].(string)), nil); code != 412 {
		t.Fatalf("nor delete it: %d", code)
	}
	if code, _ := api("PUT", at(work, "a b.ics"), map[string]string{"data": calEvent("a", "Mine")}); code != 412 {
		t.Fatalf("a new one never replaces another: %d", code)
	}
	if code, _ := api("PUT", at(work, "other.ics"), map[string]string{"data": calEvent("a", "Twice")}); code != 400 {
		t.Fatalf("the same event twice: %d", code)
	}
	e = get(at(work, "a b.ics"))
	if !strings.Contains(e["data"].(string), "Dentist, moved") && !strings.Contains(e["data"].(string), `Dentist\, moved`) {
		t.Fatal(e)
	}

	// ---- what the page may not store
	for what, data := range map[string]string{
		"nothing": "", "not a calendar": "hello", "a contact": "BEGIN:VCARD\nVERSION:3.0\nUID:x\nFN:X\nEND:VCARD\n",
		"two events":    strings.Replace(calEvent("x", "X"), "END:VCALENDAR", "BEGIN:VEVENT\r\nUID:y\r\nDTSTART:20261224T100000Z\r\nEND:VEVENT\r\nEND:VCALENDAR", 1),
		"a broken date": strings.Replace(calEvent("x", "X"), "DTSTART:20261224T100000Z", "DTSTART:soon", 1),
	} {
		if code, _ := api("PUT", at(work, "x.ics"), map[string]string{"data": data}); code != 400 {
			t.Errorf("%s: %d", what, code)
		}
	}
	for _, name := range []string{".Radicale.props", "../" + home + "/x.ics", `a\b.ics`} {
		if code, _ := api("PUT", at(work, name), map[string]string{"data": calEvent("x", "X")}); code != 404 {
			t.Errorf("%q: %d", name, code)
		}
	}
	if code, _ := api("PUT", at("nowhere", "x.ics"), map[string]string{"data": calEvent("x", "X")}); code != 404 {
		t.Errorf("no such calendar: %d", code)
	}

	// ---- a range of days, with repeating events from before it
	weekly := strings.NewReplacer("20261224T100000Z\r\nSUMMARY", "20250102T100000Z\r\nRRULE:FREQ=WEEKLY\r\nSUMMARY").Replace(calEvent("w", "Every week"))
	task := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VTODO\r\nUID:t\r\nSUMMARY:Buy milk\r\nEND:VTODO\r\nEND:VCALENDAR\r\n"
	for name, data := range map[string]string{"w.ics": weekly, "t.ics": task} {
		if code, x := api("PUT", at(home, name), map[string]string{"data": data}); code != 200 {
			t.Fatalf("%s: %d %v", name, code, x)
		}
	}
	if n := len(entries("/api/calendars/events?from=2026-12-24&to=2026-12-25", work)); n != 1 {
		t.Fatal(n)
	}
	if l := entries("/api/calendars/events?from=2030-01-01&to=2030-02-01", home); len(l) != 1 || !strings.Contains(fmt.Sprint(l), "Every week") {
		t.Fatal(l)
	}
	if l := get("/api/calendars/events?from=2030-01-01&to=2030-02-01&ids=" + work)["lists"].(map[string]any); len(l) != 1 || len(l[work].(map[string]any)["entries"].([]any)) != 0 {
		t.Fatal(l)
	}
	if l := entries("/api/calendars/tasks", home); len(l) != 1 || !strings.Contains(fmt.Sprint(l), "Buy milk") {
		t.Fatal(l)
	}
	for _, q := range []string{"", "?from=2026-01-01", "?from=2026-01-01&to=2026-01-01", "?from=2026-01-01&to=2029-01-01", "?from=x&to=y"} {
		if code, _ := api("GET", "/api/calendars/events"+q, nil); code != 400 {
			t.Errorf("%q: %d", q, code)
		}
	}

	// ---- moving and deleting
	e = get(at(work, "a b.ics"))
	if code, x := api("POST", at(work, "a b.ics")+"/move", map[string]string{"to": people, "etag": e["etag"].(string)}); code != 400 {
		t.Fatalf("an event isn't a contact: %d %v", code, x)
	}
	if code, x := api("POST", at(work, "a b.ics")+"/move", map[string]string{"to": home, "etag": "old"}); code != 412 {
		t.Fatalf("%d %v", code, x)
	}
	code, m := api("POST", at(work, "a b.ics")+"/move", map[string]string{"to": home, "etag": e["etag"].(string)})
	if code != 200 || m["name"] != "a b.ics" || len(entries("/api/calendars/events?from=2026-12-24&to=2026-12-25", work)) != 0 {
		t.Fatalf("moving: %d %v", code, m)
	}
	if code, _ := api("PUT", at(work, "a b.ics"), map[string]string{"data": calEvent("other", "Same file name")}); code != 200 {
		t.Fatal(code)
	}
	e = get(at(work, "a b.ics"))
	if code, m = api("POST", at(work, "a b.ics")+"/move", map[string]string{"to": home, "etag": e["etag"].(string)}); code != 200 || m["name"] == "a b.ics" {
		t.Fatalf("its name is taken there: %d %v", code, m)
	}
	name, etag := m["name"].(string), m["etag"].(string)
	if code, _ = api("DELETE", at(home, name), nil); code != 400 {
		t.Fatalf("without saying which version: %d", code)
	}
	if code, _ = api("DELETE", at(home, name)+"?etag="+url.QueryEscape(etag), nil); code != 200 {
		t.Fatal(code)
	}
	if code, x := api("DELETE", at(home, name)+"?etag="+url.QueryEscape(etag), nil); code != 404 {
		t.Fatalf("twice: %d %v", code, x)
	}
	if code, _ = api("PUT", at(home, name), map[string]string{"data": m["data"].(string)}); code != 200 {
		t.Fatalf("undoing it: %d", code)
	}

	// ---- contacts, with their pictures apart
	card := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:c\r\nN:Lee;Ann;;;\r\nFN:Ann Lee\r\nBDAY:1990-03-05\r\nitem1.EMAIL:ann@example.com\r\nitem1.X-ABLabel:School\r\nPHOTO;ENCODING=b;TYPE=PNG:" + calPixel + "\r\nEND:VCARD\r\n"
	if code, x := api("PUT", at(people, "c.vcf"), map[string]string{"data": card}); code != 200 || !strings.Contains(x["data"].(string), "PHOTO") || x["photo"] != true {
		t.Fatalf("%d %v", code, x)
	}
	for range 2 { // the second time from what's kept
		l := entries("/api/calendars/contacts", people)
		if x := l[0].(map[string]any); len(l) != 1 || x["photo"] != true || strings.Contains(x["data"].(string), "PHOTO") || !strings.Contains(x["data"].(string), "item1.X-ABL") {
			t.Fatal(l)
		}
	}
	photo := func(path string) *httptest.ResponseRecorder {
		r := preq("GET", "192.168.1.20", path, "")
		signedIn(t, h, r)
		return pcall(srv, r)
	}
	w := photo(at(people, "c.vcf") + "/photo?v=1")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || base64.StdEncoding.EncodeToString(w.Body.Bytes()) != calPixel || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	for _, path := range []string{at(people, "none.vcf"), at(home, "w.ics"), at("..", "x"), at(people, "..")} {
		if w := photo(path + "/photo"); w.Code == 200 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	if code, x := api("PUT", at(people, "c.vcf"), map[string]string{"etag": get(at(people, "c.vcf"))["etag"].(string), "data": strings.Replace(card, "Ann Lee", "Ann Li", 1)}); code != 200 {
		t.Fatalf("%d %v", code, x)
	}
	if l := fmt.Sprint(entries("/api/calendars/contacts", people)); !strings.Contains(l, "Ann Li") {
		t.Fatalf("a change must show: %s", l)
	}
	// Once a book is known, only what changed is asked for: one added, one changed elsewhere, one deleted.
	other := strings.NewReplacer("UID:c", "UID:d", "Ann Lee", "Bob Roe").Replace(card)
	if code, x := api("PUT", at(people, "d.vcf"), map[string]string{"data": other}); code != 200 {
		t.Fatalf("%d %v", code, x)
	}
	if l := entries("/api/calendars/contacts", people); len(l) != 2 || !strings.Contains(fmt.Sprint(l), "Bob Roe") || !strings.Contains(fmt.Sprint(l), "Ann Li") || strings.Contains(fmt.Sprint(l), "PHOTO") {
		t.Fatal(l)
	}
	if w := calDav(srv, pw, "PUT", "/cal/s71/"+people+"/d.vcf", strings.Replace(other, "Bob Roe", "Bob Rowe", 1)); w.Code >= 300 {
		t.Fatal(w.Code)
	}
	if l := fmt.Sprint(entries("/api/calendars/contacts", people)); !strings.Contains(l, "Bob Rowe") {
		t.Fatal(l)
	}
	if w := calDav(srv, pw, "DELETE", "/cal/s71/"+people+"/d.vcf", ""); w.Code >= 300 {
		t.Fatal(w.Code)
	}
	if l := entries("/api/calendars/contacts", people); len(l) != 1 {
		t.Fatal(l)
	}

	// ---- birthdays: to look at only
	if code, _ := api("PUT", "/api/calendars/items/"+people+"/birthdays", map[string]bool{"on": true}); code != 200 {
		t.Fatal(code)
	}
	list := get("/api/calendars/page")["items"].([]any)
	last := list[len(list)-1].(map[string]any)
	if last["id"] != calBdays+people || last["readOnly"] != true || last["name"] != "Birthdays: People" || last["tag"] != tag(people) {
		t.Fatal(last)
	}
	l := entries("/api/calendars/events?from=2027-03-01&to=2027-03-31", calBdays+people)
	if len(l) != 1 || !strings.Contains(fmt.Sprint(l), "Ann Li") || !strings.Contains(fmt.Sprint(l), "FREQ=YEARLY") {
		t.Fatal(l)
	}
	bday := l[0].(map[string]any)
	if code, _ := api("DELETE", at(calBdays+people, bday["name"].(string))+"?etag="+url.QueryEscape(bday["etag"].(string)), nil); code != 400 {
		t.Fatalf("deleting a birthday would delete the contact: %d", code)
	}
	if code, _ := api("PUT", at(calBdays+people, "x.ics"), map[string]string{"data": calEvent("x", "X")}); code != 400 {
		t.Fatal(code)
	}

	// ---- an app's token gets none of it
	tok, _ := h.auth.NewAppSession(preq("POST", "192.168.1.20", "/", ""), "PC", "")
	for _, try := range [][2]string{{"GET", "/api/calendars/page"}, {"GET", "/api/calendars/events"}, {"GET", "/api/calendars/contacts"}, {"GET", at(people, "c.vcf")}, {"GET", at(people, "c.vcf") + "/photo"}, {"PUT", at(people, "c.vcf")}, {"DELETE", at(people, "c.vcf")}} {
		r := preq(try[0], "192.168.1.20", try[1], "{}")
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("X-S71", "1")
		if w := pcall(srv, r); w.Code != 403 {
			t.Errorf("an app: %s %s: %d %s", try[0], try[1], w.Code, w.Body)
		}
	}
	var me map[string]any
	if json.Unmarshal(photo("/api/calendars/page").Body.Bytes(), &me) != nil || len(me["items"].([]any)) != 4 {
		t.Fatal(me)
	}
}
