package main

import (
	"bytes"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMenuModes(t *testing.T) {
	h, mux, owner := pplEnv(t)
	// Include the standard authenticated-request activity marker in the baseline.
	h.approvals.MarkActive(time.Now())
	before := h.store.Get()
	do := func(body string, want int) {
		r := httptest.NewRequest("PUT", "/api/menu-mode", strings.NewReader(body))
		r.AddCookie(owner)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("status %d expected %d", w.Code, want)
		}
	}
	assert := func(local, remote, hybrid bool) {
		m := h.store.Get().MenuMode
		if m.visible(menuChoice{ID: "phone-battery", Kind: "Local"}) != local || m.visible(menuChoice{ID: "phone-sync", Kind: "Online"}) != remote || m.visible(menuChoice{ID: "phone-codes", Kind: "Hybrid"}) != hybrid {
			t.Fatal(m)
		}
	}
	assert(true, true, true)
	do(`{"mode":"User","id":"phone-sync","on":false}`, 200)
	assert(true, false, true)
	do(`{"mode":"Mobile","revision":1}`, 200)
	assert(true, false, true)
	for _, id := range presetServices {
		if h.serviceOn(id) {
			t.Fatal("Mobile left enabled", id)
		}
	}
	do(`{"mode":"Cloud","revision":1}`, 409)
	do(`{"mode":"Cloud","revision":2}`, 200)
	assert(false, true, true)
	for _, id := range presetServices {
		if !h.serviceOn(id) {
			t.Fatal("Cloud left disabled", id)
		}
	}
	do(`{"mode":"All","revision":3}`, 200)
	assert(true, true, true)
	do(`{"mode":"User","revision":4}`, 200)
	assert(true, false, true)
	do(`{"mode":"User","id":"privilege","on":true,"revision":5}`, 400)
	st, e := openStore(h.store.path)
	if e != nil {
		t.Fatal(e)
	}
	after := st.Get()
	if after.MenuMode.Revision != 5 || after.MenuMode.Mode != "User" {
		t.Fatal("persistence")
	}
	after.MenuMode = before.MenuMode
	if !bytes.Equal(mustJSON(before), mustJSON(after)) {
		t.Fatal("side effect")
	}
}

func TestMenuModeProtected(t *testing.T) {
	s := State{Off: []string{"places", "pihole", "syncking", "office"}, People: []Person{{May: []string{"office"}}}}
	applyMode(&s, "Cloud")
	s.MenuMode.Mode = "Cloud"
	if !slices.Equal(s.Off, []string{"pihole", "syncking", "office"}) {
		t.Fatal(s.Off)
	}
	applyMode(&s, "User")
	if !slices.Contains(s.Off, "places") {
		t.Fatal("missing restore")
	}
	t.Setenv("ENABLE_PLACES", "false")
	applyMode(&s, "All")
	if !slices.Contains(s.Off, "places") {
		t.Fatal("environment lock")
	}
}
