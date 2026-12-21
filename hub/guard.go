package main

// Guard watches for ransomware-like activity in the background, whether or not anyone has a page
// open: one or more computers on file sharing (SMB/NFS) while user shares are read and written at
// once, at a similar rate, for over a minute, with no mover running. Ransomware encrypting files
// reads each file and writes it back like this (so can a big sync or backup). When it lasts, the
// guard creates an Unraid notification with importance ALERT through the Unraid API, which
// Unraid's notification agents (email, Discord, ...) then deliver.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	guardEvery    = 5 * time.Second
	guardMinRate  = 10e6             // bytes per second read and written, each
	guardLasting  = time.Minute      // before alerting
	guardGap      = 15 * time.Second // a quieter sample or two does not end it
	guardEnd      = 2 * time.Minute  // quiet this long: the episode is over
	guardReminder = 30 * time.Minute // still going: remind
)

// GuardAlert is the current or most recent episode, as shown on Home.
type GuardAlert struct {
	Since    int64    `json:"since"` // ms
	Last     int64    `json:"last"`  // ms, last sample that matched
	Active   bool     `json:"active"`
	Clients  []string `json:"clients"`
	Read     float64  `json:"read"`
	Write    float64  `json:"write"`
	Notified int64    `json:"notified,omitempty"` // ms, when the Unraid notification was sent
	Error    string   `json:"error,omitempty"`    // why it could not be sent
}

type Guard struct {
	s       *Sampler
	url     string
	key     string
	name    string
	enabled bool
	mu      sync.Mutex
	cur     *GuardAlert
	sendFn  func(subject, description string) error // for tests
}

func newGuard(s *Sampler) *Guard {
	g := &Guard{s: s, url: unraidEndpoint(env("UNRAID_URL", "")), key: env("UNRAID_API_KEY", ""),
		name: env("UNRAID_NAME", "Unraid"), enabled: envBool("RANSOMWARE_ALERT", true)}
	g.sendFn = g.notify
	return g
}

// unraidEndpoint turns the Unraid address into its GraphQL URL, like RaidPilot does.
func unraidEndpoint(u string) string {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	if u == "" {
		return ""
	}
	if !regexp.MustCompile(`(?i)^https?://`).MatchString(u) {
		u = "https://" + u
	}
	if !strings.HasSuffix(strings.ToLower(u), "/graphql") {
		u += "/graphql"
	}
	return u
}

// State returns the episode to show: an active one, or one that ended in the last hour.
func (g *Guard) State() *GuardAlert {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cur == nil || (!g.cur.Active && time.Since(time.UnixMilli(g.cur.Last)) > time.Hour) {
		return nil
	}
	c := *g.cur
	return &c
}

func (g *Guard) Run(ctx context.Context) {
	if !g.enabled {
		log.Printf("ransomware alert: off (RANSOMWARE_ALERT=false)")
		return
	}
	if g.url == "" || g.key == "" {
		log.Printf("ransomware alert: watching, but alerts cannot be sent until UNRAID_URL and UNRAID_API_KEY are set")
	}
	t := time.NewTicker(guardEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		a, err := g.s.Sample()
		if err != nil {
			continue // no process list: nothing to watch
		}
		g.observe(a, time.Now())
	}
}

// matches reports whether a sample looks like files being read and rewritten over file sharing.
func matches(a *Activity) (hit bool, clients []string, rd, wr float64) {
	sharing := false
	for _, x := range a.Groups {
		switch x.Kind {
		case "mover":
			return false, nil, 0, 0
		case "shares":
			rd, wr = rd+x.Read, wr+x.Write
		case "smb", "nfs":
			if x.Calls >= 1e6 || x.Read+x.Write >= 1e6 {
				sharing = true
				if x.Ref != "" {
					clients = append(clients, x.Ref)
				}
			}
		}
	}
	sort.Strings(clients)
	ratio := 0.0
	if wr > 0 {
		ratio = rd / wr
	}
	return sharing && rd >= guardMinRate && wr >= guardMinRate && ratio > 0.4 && ratio < 2.5, clients, rd, wr
}

func (g *Guard) observe(a *Activity, now time.Time) {
	hit, clients, rd, wr := matches(a)
	g.mu.Lock()
	cur := g.cur
	switch {
	case hit && (cur == nil || !cur.Active || now.Sub(time.UnixMilli(cur.Last)) > guardGap):
		g.cur = &GuardAlert{Since: now.UnixMilli(), Last: now.UnixMilli(), Active: true, Clients: clients, Read: rd, Write: wr}
		g.mu.Unlock()
		return
	case hit:
		cur.Last, cur.Read, cur.Write = now.UnixMilli(), rd, wr
		cur.Clients = mergeClients(cur.Clients, clients)
	case cur != nil && cur.Active && now.Sub(time.UnixMilli(cur.Last)) > guardEnd:
		cur.Active = false
		g.mu.Unlock()
		return
	default:
		g.mu.Unlock()
		return
	}
	lasted := time.UnixMilli(cur.Last).Sub(time.UnixMilli(cur.Since))
	due := lasted >= guardLasting && (cur.Notified == 0 || now.Sub(time.UnixMilli(cur.Notified)) >= guardReminder)
	if !due {
		g.mu.Unlock()
		return
	}
	cur.Notified = now.UnixMilli() // set first, so a slow send is not repeated
	snap := *cur
	g.mu.Unlock()

	who := "a computer on the network"
	if len(snap.Clients) > 0 {
		who = strings.Join(snap.Clients, ", ")
	}
	subject := "Possible ransomware: files being rewritten from " + who
	desc := fmt.Sprintf("For %s, files on the user shares have been read and written back at the same time (%.0f MB/s read, %.0f MB/s write) by %s over file sharing, with no mover running. Ransomware encrypting files looks like this. If nobody there started a big copy, sync or backup, disconnect that computer from the network now. Seen by S71 Hub.",
		lasted.Round(time.Second), snap.Read/1e6, snap.Write/1e6, who)
	err := g.sendFn(subject, desc)
	g.mu.Lock()
	if g.cur != nil && g.cur.Since == snap.Since {
		if err != nil {
			g.cur.Error = err.Error()
			g.cur.Notified = 0 // try again on the next sample
		} else {
			g.cur.Error = ""
		}
	}
	g.mu.Unlock()
	if err != nil {
		log.Printf("ransomware alert: could not send the Unraid notification: %v", err)
	} else {
		log.Printf("ransomware alert: sent (%s)", who)
	}
}

func mergeClients(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range append(append([]string{}, a...), b...) {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

// notify creates an Unraid notification with importance ALERT.
func (g *Guard) notify(subject, description string) error {
	if g.url == "" || g.key == "" {
		return errors.New("set UNRAID_URL and UNRAID_API_KEY in the container settings so alerts can be sent")
	}
	body, _ := json.Marshal(map[string]any{
		"operationName": "NotifyCreate",
		"query":         `mutation NotifyCreate($input: NotificationData!) { createNotification(input: $input) { id } }`,
		"variables": map[string]any{"input": map[string]any{
			"title": "S71 Hub", "subject": subject, "description": description, "importance": "ALERT",
		}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, g.url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", g.key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the Unraid API: %w", err)
	}
	defer res.Body.Close()
	var out struct {
		Errors []struct{ Message string } `json:"errors"`
	}
	_ = json.NewDecoder(res.Body).Decode(&out)
	if len(out.Errors) > 0 {
		return fmt.Errorf("Unraid API: %s", out.Errors[0].Message)
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("Unraid API answered HTTP %d", res.StatusCode)
	}
	return nil
}
