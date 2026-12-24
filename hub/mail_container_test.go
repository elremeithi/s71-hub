package main

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestMailContainerFollowsSwitch(t *testing.T) {
	h, s, _ := panicEnv(t)
	h.mail = newMail(h)
	s.extra = [][2]string{{"c:mail", "/S71-Mail"}}
	s.running["c:mail"], s.auto["c:mail"] = true, true

	note, err := h.mail.setContainer(context.Background(), false)
	if err != nil || !strings.Contains(note, "Stopped S71-Mail") {
		t.Fatalf("off: %q %v", note, err)
	}
	if s.running["c:mail"] || s.auto["c:mail"] || !slices.Contains(s.calls, "stop c:mail") {
		t.Fatalf("off: running %v autostart %v calls %v", s.running["c:mail"], s.auto["c:mail"], s.calls)
	}
	if s.auto["c:plex"] != true || !s.running["c:plex"] {
		t.Fatal("other containers changed")
	}
	if note, err = h.mail.setContainer(context.Background(), false); err != nil || !strings.Contains(note, "already stopped") {
		t.Fatalf("off again: %q %v", note, err)
	}
	if note, err = h.mail.setContainer(context.Background(), true); err != nil || !s.running["c:mail"] || !s.auto["c:mail"] {
		t.Fatalf("on: %q %v", note, err)
	}

	s.extra = nil
	if _, err = h.mail.setContainer(context.Background(), true); err == nil || !strings.Contains(err.Error(), "MAIL_CONTAINER") {
		t.Fatalf("missing container: %v", err)
	}
}
