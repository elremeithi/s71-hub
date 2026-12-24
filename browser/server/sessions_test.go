package main

import (
	"strings"
	"testing"
)

func TestWebLink(t *testing.T) {
	for in, want := range map[string]string{
		"":                                 "",
		" https://example.com/a?b=c#d ":    "https://example.com/a?b=c#d",
		"example.com/x":                    "https://example.com/x",
		"HTTP://example.com":               "http://example.com",
		"example.com:8080/":                "https://example.com:8080/",
		"https://example.com/?u=http://x/": "https://example.com/?u=http://x/",
	} {
		if got, err := webLink(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"javascript:alert(1)", "JavaScript:alert(1)//://", "data:text/html,x", "file:///etc/passwd", "ftp://example.com/", "about:config",
		"chrome://browser/content/", "view-source:https://example.com", "https://", "https:///x", "mailto:a@example.com", "moz-extension://x/", "blob:https://example.com/x",
		"https://example.com/\nuser_pref", "https://example.com/\x00", "https://bank.example.com@example.org/", "https://a:b@example.org/", "https://example.com/" + strings.Repeat("a", 8000)} {
		if got, err := webLink(in); err == nil {
			t.Errorf("took %q as %q", in, got)
		}
	}
}

// The link is written into a settings file: nothing in it may end the string or add a page.
func TestLinkInSettings(t *testing.T) {
	link, err := webLink(`https://example.com/"); user_pref("network.proxy.type", 0); //|http://192.168.1.10/`)
	if err != nil {
		t.Skip("refused") // also fine
	}
	s := jsString(link)
	if strings.Count(s, `"`) != 2+strings.Count(s, `\"`) || strings.Contains(s, "|") || strings.ContainsAny(s, "\n\r") {
		t.Error(s)
	}
}

func TestSlots(t *testing.T) {
	seen := map[int]string{uidWeb: "web", uidEgress: "egress", uidScreen: "screens"}
	for i := 1; i <= maxSlots; i++ {
		for _, u := range []int{uidScreen + i, uidBrowser + i} {
			if seen[u] != "" {
				t.Errorf("user %d is also %s", u, seen[u])
			}
			seen[u] = "a session"
		}
	}
	if groupOf(uidBrowser+1) != uidEgress || groupOf(uidScreen+1) != uidScreen+1 {
		t.Error("groups")
	}
}

func TestFull(t *testing.T) {
	s := &supervisor{sessions: map[int]*session{1: {ID: "a", Slot: 1}, 2: {ID: "b", Slot: 2}}, max: 2}
	if a := s.do(request{Op: "open", URL: "https://example.com"}); !a.Full || a.ID != "" || len(a.Sessions) != 2 {
		t.Errorf("%+v", a)
	}
	if a := s.do(request{Op: "open", URL: "file:///etc/passwd"}); a.Error == "" || a.Full {
		t.Errorf("%+v", a)
	}
	if a := s.do(request{Op: "close", ID: "nope"}); a.Error != "" || len(a.Sessions) != 2 {
		t.Errorf("%+v", a)
	}
}
