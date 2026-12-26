package main

import (
	"slices"
	"testing"
	"time"
)

func TestServicesSwitch(t *testing.T) {
	h := testHub(t)
	inMenu := func(id string) bool {
		return slices.ContainsFunc(h.menu(), func(m MenuItem) bool { return m.ID == id })
	}

	// An app stops when switched off and starts again when switched on.
	p := h.apps.Get("flowchat")
	p.def.Cmd, p.def.Dir, p.def.Config = []string{"sleep", "60"}, "/", ""
	h.apps.Start("flowchat")
	state := func() string { p.mu.Lock(); defer p.mu.Unlock(); return p.state }
	waitFor := func(want string) {
		t.Helper()
		for i := 0; i < 100 && state() != want; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if state() != want {
			t.Fatalf("flowchat: %s, want %s", state(), want)
		}
	}
	waitFor("starting")
	if err := h.setService("flowchat", false); err != nil {
		t.Fatal(err)
	}
	waitFor("off")
	if p.def.On() || inMenu("flowchat") || inMenu(notesApp) {
		t.Fatal("flowchat still on")
	}
	// Still off after a restart of the hub.
	if re := newSupervisor(h.cfg, h.store.Get().Off...); re.Get("flowchat").def.On() || !re.Get("shelf").def.On() {
		t.Fatal("not kept across restarts")
	}
	if err := h.setService("flowchat", true); err != nil {
		t.Fatal(err)
	}
	waitFor("starting")
	if !inMenu("flowchat") || slices.Contains(h.store.Get().Off, "flowchat") {
		t.Fatal("flowchat not back on")
	}
	h.apps.Stop("flowchat")

	// Notes is a page of Flowchat's with a switch of its own.
	if i := slices.IndexFunc(h.menu(), func(m MenuItem) bool { return m.ID == notesApp }); i < 0 || h.menu()[i].Path != "/app/flowchat/notes/" {
		t.Fatal("Notes isn't in the menu, or without its address")
	}
	if err := h.setService(notesApp, false); err != nil || inMenu(notesApp) || !inMenu("flowchat") {
		t.Fatalf("Notes switched off: %v", err)
	}
	if err := h.setService(notesApp, true); err != nil || !inMenu(notesApp) {
		t.Fatalf("Notes switched on: %v", err)
	}

	// A service the hub runs itself.
	if !h.office.Enabled() || !inMenu("office") {
		t.Fatal("office should start on")
	}
	if err := h.setService("office", false); err != nil {
		t.Fatal(err)
	}
	if h.office.Enabled() || inMenu("office") {
		t.Fatal("office still on")
	}
	_ = h.setService("office", false) // twice: listed once
	if n := len(slices.DeleteFunc(h.store.Get().Off, func(x string) bool { return x != "office" })); n != 1 {
		t.Fatalf("office listed %d times", n)
	}

	// Mail is one of three apps, each with a switch: in the menu with either, gone with neither.
	for _, x := range []struct {
		id string
		on bool
		in bool
	}{{"thunderbird", true, true}, {"fastmail", false, true}, {"thunderbird", false, false}, {"fastmail", true, true}, {"thunderbird", false, true},
		{"fastmail", false, false}, {"mail", true, true}} {
		if err := h.setService(x.id, x.on); err != nil || inMenu("mail") != x.in {
			t.Fatalf("%s %v: %v, in the menu %v", x.id, x.on, err, inMenu("mail"))
		}
	}

	// Off in the container settings: the hub can't turn it on.
	t.Setenv("ENABLE_PODCASTS", "false")
	if err := h.setService("podcasts", true); err == nil {
		t.Fatal("turned on a service the container switched off")
	}
	if err := h.setService("nothing", false); err != errNoService {
		t.Fatalf("unknown service: %v", err)
	}
	for _, v := range h.services() {
		if v.ID == "podcasts" && (!v.Locked || v.On) {
			t.Fatalf("podcasts row: %+v", v)
		}
		if v.ID == "office" && v.On {
			t.Fatalf("office row: %+v", v)
		}
	}
}
