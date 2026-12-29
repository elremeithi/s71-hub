package main

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func samplePrefs() phonePrefs {
	return phonePrefs{"saving.scheduled": 1, "saving.start": 900, "saving.end": 330, "saving.days": 127, "saving.battery": 1, "saving.percent": 30,
		"super.scheduled": 0, "super.start": 990, "super.end": 390, "super.days": 127, "super.battery": 1, "super.percent": 15, "notifyAll": 0, "small": 1}
}
func TestPhoneSyncClashesAndBackups(t *testing.T) {
	var state phoneHistory
	base := samplePrefs()
	state.merge(nil, base, "A")
	first := maps.Clone(base)
	first["saving.percent"] = 25
	first["saving.start"] = 700
	first["notifyAll"] = 1
	state.merge(base, first, "A")
	second := maps.Clone(base)
	second["saving.start"] = 650
	second["super.percent"] = 28
	second["small"] = 0
	if !second.valid() || !state.merge(base, second, "B") {
		t.Fatal("lost conflict")
	}
	v := state.Current.Values
	if !v.valid() || v["saving.start"] != 700 || v["super.percent"] != 15 || v["saving.percent"] != 25 || v["small"] != 0 || v["notifyAll"] != 1 {
		t.Fatalf("unexpected merge %v", v)
	}
	if !maps.Equal(second, state.Previous[0].Values) || state.merge(base, second, "B") {
		t.Fatal("lost backup or non-idempotent replay")
	}
	state.merge(v, second, "A")
	if !maps.Equal(second, state.Current.Values) {
		t.Fatal("cannot restore")
	}
	for i := 0; i < 25; i++ {
		c := state.Current.Values
		n := maps.Clone(c)
		n["saving.start"] = 800 + i
		state.merge(c, n, "A")
	}
	if len(state.Previous) != 20 || state.Previous[0].Values["saving.start"] != 823 {
		t.Fatal("retention")
	}
	before := state.Current.Values
	state.merge(nil, base, "new")
	if !maps.Equal(before, state.Current.Values) || !maps.Equal(base, state.Previous[0].Values) {
		t.Fatal("new phone replaced existing data")
	}
}
func TestPhoneSyncAccountAndValidation(t *testing.T) {
	h, _, _, browser := loginEnv(t)
	mux := http.NewServeMux()
	h.phoneSyncRoutes(mux)
	req := httptest.NewRequest("POST", "/api/login", nil)
	phone, _ := h.auth.NewAppSession(req, "A", "android")
	another, _ := h.auth.NewAppSession(req, "B", "android")
	desktop, _ := h.auth.NewAppSession(req, "C", "windows")
	call := func(cookie, token string, v phonePrefs, want int) phoneHistory {
		t.Helper()
		var out phoneHistory
		w := tcall(mux, "POST", "/api/phone-sync", cookie, token, string(mustJSON(map[string]any{"values": v})), &out)
		if w.Code != want {
			t.Fatalf("status %d, wanted %d", w.Code, want)
		}
		return out
	}
	v := samplePrefs()
	call(browser.String(), "", v, 403)
	call("", desktop, v, 403)
	bad := maps.Clone(v)
	bad["secret"] = 1
	call("", phone, bad, 400)
	bad = maps.Clone(v)
	bad["saving.end"] = 900
	call("", phone, bad, 400)
	call("", phone, v, 200)
	other := maps.Clone(v)
	other["notifyAll"] = 1
	out := call("", another, other, 200)
	if !maps.Equal(v, out.Current.Values) || len(out.Previous) != 1 || !maps.Equal(other, out.Previous[0].Values) {
		t.Fatal("missing previous settings")
	}
	isolated, _, _, _ := loginEnv(t)
	mux = http.NewServeMux()
	isolated.phoneSyncRoutes(mux)
	separate, _ := isolated.auth.NewAppSession(req, "C", "android")
	if pl := call("", separate, other, 200); !maps.Equal(other, pl.Current.Values) || len(pl.Previous) != 0 {
		t.Fatal("settings leaked across accounts")
	}
}
func TestPhoneTimelineSameTime(t *testing.T) {
	_, srv, _, tok := timelineEnv(t)
	when := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	body := pointsJSON([]synthPt{{when, 25, 55, 10}, {when, 26, 56, 10}, {when, 25, 55, 10}})
	var result tlResult
	if w := tcall(srv, "POST", "/api/timeline/points", "", tok, body, &result); w.Code != 200 || result.Accepted != 2 || result.Duplicates != 1 {
		t.Fatalf("same-time fixes %d %+v", w.Code, result)
	}
}
func TestPhonePlacesExtraDetails(t *testing.T) {
	p := &Places{list: []*plPlace{{Name: "Cafe", Address: "One Street", About: "East door"}}}
	if !p.same(&plPlace{Name: "Cafe", Address: "One Street"}) || p.same(&plPlace{Name: "Cafe", Address: "One Street", About: "West door"}) {
		t.Fatal("distinct notes should survive")
	}
}
