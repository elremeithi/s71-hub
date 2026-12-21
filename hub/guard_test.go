package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func rewriting(client string) *Activity {
	return &Activity{Available: true, Groups: []ActivityGroup{
		{Kind: "shares", Read: 55e6, Write: 60e6},
		{Kind: "smb", Ref: client, Calls: 230e6},
	}}
}

func TestGuardAlertsOnceAfterAMinute(t *testing.T) {
	var sent []string
	g := &Guard{enabled: true}
	g.sendFn = func(subject, desc string) error { sent = append(sent, subject); return nil }
	t0 := time.Unix(1_800_000_000, 0)
	for i := 0; i <= 11; i++ { // 55 s
		g.observe(rewriting("192.168.1.57"), t0.Add(time.Duration(i)*guardEvery))
	}
	if len(sent) != 0 {
		t.Fatalf("alerted too early: %v", sent)
	}
	for i := 12; i <= 30; i++ { // up to 150 s
		g.observe(rewriting("192.168.1.57"), t0.Add(time.Duration(i)*guardEvery))
	}
	if len(sent) != 1 || !strings.Contains(sent[0], "192.168.1.57") {
		t.Fatalf("want one alert naming the computer, got %v", sent)
	}
	if st := g.State(); st == nil || !st.Active || st.Notified == 0 {
		t.Fatalf("state not shown: %+v", st)
	}
	// Still going after 30 minutes: one reminder.
	for i := 31; i <= 31+int(guardReminder/guardEvery); i++ {
		g.observe(rewriting("192.168.1.57"), t0.Add(time.Duration(i)*guardEvery))
	}
	if len(sent) != 2 {
		t.Fatalf("want a reminder after %v, got %d alerts", guardReminder, len(sent))
	}
}

func TestGuardIgnoresMoverAndOneWayCopies(t *testing.T) {
	g := &Guard{enabled: true}
	g.sendFn = func(string, string) error { t.Fatal("must not alert"); return nil }
	t0 := time.Unix(1_800_000_000, 0)
	mover := rewriting("192.168.1.57")
	mover.Groups = append(mover.Groups, ActivityGroup{Kind: "mover"})
	copyIn := &Activity{Groups: []ActivityGroup{{Kind: "shares", Read: 2e6, Write: 110e6}, {Kind: "smb", Ref: "192.168.1.23", Calls: 220e6}}}
	noSharing := &Activity{Groups: []ActivityGroup{{Kind: "shares", Read: 60e6, Write: 60e6}}} // e.g. a container unpacking
	for i := 0; i < 60; i++ {
		at := t0.Add(time.Duration(i) * guardEvery)
		g.observe(mover, at)
		g.observe(copyIn, at)
		g.observe(noSharing, at)
	}
}

func TestGuardRetriesWhenSendingFails(t *testing.T) {
	calls := 0
	g := &Guard{enabled: true}
	g.sendFn = func(string, string) error {
		calls++
		if calls == 1 {
			return errors.New("cannot reach the Unraid API")
		}
		return nil
	}
	t0 := time.Unix(1_800_000_000, 0)
	for i := 0; i <= 14; i++ {
		g.observe(rewriting(""), t0.Add(time.Duration(i)*guardEvery))
	}
	if calls != 2 || g.State().Error != "" {
		t.Fatalf("want a failed try then a successful retry, got %d calls, state %+v", calls, g.State())
	}
}

func TestGuardNotifySendsUnraidAlert(t *testing.T) {
	var got map[string]any
	var key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("x-api-key")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"data":{"createNotification":{"id":"x"}}}`))
	}))
	defer srv.Close()
	g := &Guard{url: unraidEndpoint(srv.URL), key: "k123"}
	if err := g.notify("Possible ransomware", "details"); err != nil {
		t.Fatal(err)
	}
	in := got["variables"].(map[string]any)["input"].(map[string]any)
	if key != "k123" || in["importance"] != "ALERT" || in["subject"] != "Possible ransomware" || !strings.Contains(got["query"].(string), "createNotification") {
		t.Fatalf("unexpected request: key %q, body %v", key, got)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errors":[{"message":"Forbidden resource"}]}`))
	}))
	defer bad.Close()
	g.url = bad.URL
	if err := g.notify("s", "d"); err == nil || !strings.Contains(err.Error(), "Forbidden") {
		t.Fatalf("want the API error, got %v", err)
	}
}

func TestGuardAutoStopsTheArray(t *testing.T) {
	var sent []string
	stops := 0
	g := &Guard{enabled: true, auto: 5 * time.Minute}
	g.sendFn = func(subject, desc string) error { sent = append(sent, subject); return nil }
	g.gqlFn = func(q string, _ map[string]any) error {
		if strings.Contains(q, "desiredState: STOP") {
			stops++
		}
		return nil
	}
	t0 := time.Unix(1_800_000_000, 0)
	for i := 0; i <= int((guardLasting+4*time.Minute)/guardEvery); i++ {
		g.observe(rewriting("192.168.1.57"), t0.Add(time.Duration(i)*guardEvery))
	}
	if stops != 0 {
		t.Fatal("stopped before the wait was over")
	}
	for i := int((guardLasting + 4*time.Minute) / guardEvery); i <= int((guardLasting+7*time.Minute)/guardEvery); i++ {
		g.observe(rewriting("192.168.1.57"), t0.Add(time.Duration(i)*guardEvery))
	}
	if stops != 1 || !strings.Contains(g.State().Action, "stopped automatically") || len(sent) != 2 {
		t.Fatalf("want one automatic stop and a second notice, got stops=%d action=%q sent=%v", stops, g.State().Action, sent)
	}
}

func TestGuardExpectedSilencesThatComputer(t *testing.T) {
	g := &Guard{enabled: true}
	g.sendFn = func(string, string) error { return nil }
	t0 := time.Now()
	g.observe(rewriting("192.168.1.23"), t0)
	g.Expected(4)
	for i := 1; i < 40; i++ {
		g.observe(rewriting("192.168.1.23"), t0.Add(time.Duration(i)*guardEvery))
	}
	if st := g.State(); st.Active {
		t.Fatalf("still alerting for a computer marked as expected: %+v", st)
	}
	g.observe(rewriting("192.168.1.99"), t0.Add(41*guardEvery))
	if st := g.State(); !st.Active || st.Clients[0] != "192.168.1.99" {
		t.Fatalf("another computer must still be caught: %+v", st)
	}
}
