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
	"strconv"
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

// GuardAlert is the current or most recent episode, as shown on Dashboard.
type GuardAlert struct {
	Since    int64    `json:"since"` // ms
	Last     int64    `json:"last"`  // ms, last sample that matched
	Active   bool     `json:"active"`
	Clients  []string `json:"clients"`
	Read     float64  `json:"read"`
	Write    float64  `json:"write"`
	Notified int64    `json:"notified,omitempty"` // ms, when the Unraid notification was sent
	Error    string   `json:"error,omitempty"`    // why it could not be sent
	Action   string   `json:"action,omitempty"`   // what was done about it, e.g. "Array stopped at 08:20"
	prompted bool     // the phone was asked
}

type Guard struct {
	s       *Sampler
	url     string
	key     string
	actKey  string // the key for changes, if the work is split over two (unraidkeys.go)
	name    string
	enabled bool
	auto    time.Duration // stop the array this long after the alert if nobody reacted (0 = never)
	mu      sync.Mutex
	cur     *GuardAlert
	quiet   map[string]time.Time                    // computer -> silenced until (marked as expected)
	sendFn  func(subject, description string) error // for tests
	onAlert func(subject, description string)       // the phone prompt
	gqlFn   func(query string, vars map[string]any) error
	notices *Notices // every one of them is kept there, for the phone app
}

var errNoUnraid = errors.New("set UNRAID_URL and UNRAID_API_KEY in the container settings so the hub can reach the Unraid API")

// These two ask on the phone as well, with buttons (approve.go).
const (
	signInWaits = "A sign-in to RaidPilot is waiting for you"
	ransomware  = "Possible ransomware: "
)

func newGuard(s *Sampler) *Guard {
	g := &Guard{s: s, url: unraidEndpoint(env("UNRAID_URL", "")), key: env("UNRAID_API_KEY", ""), actKey: env("UNRAID_ACTION_API_KEY", ""),
		name: env("UNRAID_NAME", "Unraid"), enabled: envBool("RANSOMWARE_ALERT", true)}
	if m, err := strconv.Atoi(env("RANSOMWARE_AUTO_STOP_MINUTES", "0")); err == nil && m > 0 {
		g.auto = time.Duration(m) * time.Minute
	}
	g.sendFn = g.notify
	g.gqlFn = g.gql
	return g
}

// unraidEndpoint turns the Unraid address into its GraphQL URL, like Dashboard does.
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

// Start says whether it watches, and with what: call observe with every sample.
func (g *Guard) Start() bool {
	if !g.enabled {
		log.Printf("ransomware alert: off (RANSOMWARE_ALERT=false)")
		return false
	}
	if g.url == "" || g.key == "" {
		L.Warnf("guard", "watching, but alerts can't be sent until UNRAID_URL and UNRAID_API_KEY are set")
	}
	return true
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
	if hit && g.silenced(clients, now) {
		hit = false
	}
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
	// Nobody reacted to the alert in time: stop the array, if that was set up.
	if g.auto > 0 && cur.Notified > 0 && cur.Action == "" && now.Sub(time.UnixMilli(cur.Notified)) >= g.auto {
		cur.Action = "Stopping the array automatically"
		g.mu.Unlock()
		err := g.StopArray()
		g.mu.Lock()
		if err != nil && g.cur != nil {
			g.cur.Action, g.cur.Error = "", "Could not stop the array automatically: "+err.Error()
		} else if g.cur != nil {
			g.cur.Action = "Array stopped automatically at " + now.Format("15:04")
		}
		g.mu.Unlock()
		if err == nil {
			_ = g.sendFn("Array stopped: files were still being rewritten", "Nobody reacted to the ransomware alert, so RaidPilot stopped the array. File sharing is off until you start the array again. Check the computers on your network first.")
		}
		return
	}
	due := lasted >= guardLasting && (cur.Notified == 0 || now.Sub(time.UnixMilli(cur.Notified)) >= guardReminder)
	if !due {
		g.mu.Unlock()
		return
	}
	first := cur.Notified == 0 && !cur.prompted
	cur.prompted = true
	cur.Notified = now.UnixMilli() // set first, so a slow send is not repeated
	snap := *cur
	g.mu.Unlock()
	if first {
		g.notices.signal("rewrite", 1)
	}

	who := "a computer on the network"
	if len(snap.Clients) > 0 {
		who = strings.Join(snap.Clients, ", ")
	}
	subject := ransomware + "files being rewritten from " + who
	desc := fmt.Sprintf("For %s, files on the user shares have been read and written back at the same time (%.0f MB/s read, %.0f MB/s write) by %s over file sharing, with no mover running. Ransomware encrypting files looks like this. If nobody there started a big copy, sync or backup, disconnect that computer from the network now. Seen by RaidPilot.",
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
	if g.onAlert != nil && first && err == nil {
		g.onAlert(subject, desc) // once per alert, not for the reminders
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

// notify creates an Unraid notification with importance ALERT, linking to Dashboard when the hub's
// public address is known.
func (g *Guard) notify(subject, description string) error {
	return g.notifyAs("ALERT", "home", subject, description)
}

// notifyAs sends an Unraid notification of an importance (INFO, WARNING or ALERT), with a link to one
// of the hub's pages.
func (g *Guard) notifyAs(importance, page, subject, description string) error {
	in := map[string]any{"title": "RaidPilot", "subject": subject, "description": description, "importance": importance}
	sent := g.notices.add(importance, page, subject, description, subject == signInWaits || strings.HasPrefix(subject, ransomware))
	if pub := strings.TrimRight(env("HUB_PUBLIC_URL", ""), "/"); pub != "" {
		in["link"] = pub + "/#/" + page
	}
	err := g.gql(`mutation NotifyCreate($input: NotificationData!) { createNotification(input: $input) { id } }`, map[string]any{"input": in})
	sent(err)
	return err
}

// gql runs one GraphQL operation on the Unraid API.
func (g *Guard) gql(query string, vars map[string]any) error {
	if g.url == "" || g.key == "" {
		return errNoUnraid
	}
	body, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute) // stopping the array can take a while
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, g.url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", g.unraidKeyFor(query))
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

// ---- panic buttons ----

// silenced reports whether every computer in clients was marked as expected (caller holds mu).
func (g *Guard) silenced(clients []string, now time.Time) bool {
	if len(clients) == 0 {
		return g.quiet["*"].After(now)
	}
	for _, c := range clients {
		if !g.quiet[c].After(now) {
			return false
		}
	}
	return true
}

func (g *Guard) noteAction(what string) {
	g.mu.Lock()
	if g.cur != nil {
		g.cur.Action = what + " at " + time.Now().Format("15:04")
	}
	g.mu.Unlock()
}

// StopArray stops the Unraid array: all disks are unmounted and file sharing stops, so nothing
// more can be changed until the array is started again.
func (g *Guard) StopArray() error {
	if err := g.gqlFn(`mutation ArrayStop { array { setState(input: { desiredState: STOP }) { state } } }`, nil); err != nil {
		return err
	}
	g.noteAction("Array stopped")
	log.Printf("ransomware alert: array stopped from the panic button")
	return nil
}

// Expected silences the warning for the computers of the current episode (it was a copy, sync
// or backup someone started on purpose).
func (g *Guard) Expected(hours int) {
	if hours <= 0 || hours > 24 {
		hours = 4
	}
	until := time.Now().Add(time.Duration(hours) * time.Hour)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.quiet == nil {
		g.quiet = map[string]time.Time{}
	}
	clients := []string{"*"}
	if g.cur != nil && len(g.cur.Clients) > 0 {
		clients = g.cur.Clients
	}
	for _, c := range clients {
		g.quiet[c] = until
	}
	if g.cur != nil {
		g.cur.Active = false
		g.cur.Action = fmt.Sprintf("Marked as expected for %d hours at %s", hours, time.Now().Format("15:04"))
	}
}
