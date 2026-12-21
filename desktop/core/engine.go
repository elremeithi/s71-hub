package core

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Note is a notification for the Windows shell to show.
type Note struct {
	Title, Body string
	CopyID      string // set: the notification gets a Copy button for this item
	CopyLabel   string
}

// Platform is what the Windows shell provides.
type Platform struct {
	SetClipboard func(text string) error
	Notify       func(Note)
	Status       func(text string) // tray tooltip
	SetAutostart func(on bool) error
	OpenURL      func(url string) // opens a page in the browser
}

const maxBytes = 64 << 10

type App struct {
	Cfg     *Config
	Version string
	P       Platform

	mu        sync.Mutex
	items     []Item // newest first
	rules     Rules
	devices   []Device
	you       string
	connected bool
	lastErr   string
	applied   string    // text this app last put on the clipboard (not to be sent back)
	sentText  string    // text this app last sent
	sentAt    time.Time //
	cancel    context.CancelFunc
	runID     int
	now       func() time.Time
}

func NewApp(cfg *Config, version string) *App {
	a := &App{Cfg: cfg, Version: version, now: time.Now}
	if a.P.SetClipboard == nil {
		a.P.SetClipboard = func(string) error { return errors.New("no clipboard") }
	}
	return a
}

func (a *App) SignedIn() bool { return a.Cfg.Token() != "" }

// Start connects to the hub (if signed in) and keeps reconnecting until stopped.
func (a *App) Start() {
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.runID++
	id := a.runID
	a.mu.Unlock()
	if !a.SignedIn() {
		a.setState(false, "")
		return
	}
	go a.run(ctx, id)
}

func (a *App) Stop() {
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.mu.Unlock()
}

func (a *App) client() *Client {
	server, _, _, _ := a.Cfg.Get()
	return NewClient(server, a.Cfg.Token())
}

func (a *App) run(ctx context.Context, id int) {
	wait := 2 * time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := a.client().Stream(ctx, func(ev Event) { a.onEvent(ev) })
		if ctx.Err() != nil {
			return
		}
		a.setState(false, errText(err))
		if errors.Is(err, ErrSignedOut) {
			a.Cfg.SetToken("")
			a.notify(Note{Title: "S71 Hub", Body: "This PC was signed out of the hub. Open S71 Hub to sign in again."})
			return
		}
		if time.Since(start) > time.Minute {
			wait = 2 * time.Second // it had been working: retry soon
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *App) setState(connected bool, errMsg string) {
	a.mu.Lock()
	a.connected, a.lastErr = connected, errMsg
	if !connected {
		a.devices = nil
	}
	a.mu.Unlock()
	if a.P.Status == nil {
		return
	}
	switch {
	case !a.SignedIn():
		a.P.Status("S71 Hub: not signed in")
	case connected:
		a.P.Status("S71 Hub: clipboard sync on")
	default:
		a.P.Status("S71 Hub: " + firstNonEmpty(errMsg, "connecting…"))
	}
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

func (a *App) notify(n Note) {
	if a.P.Notify != nil {
		a.P.Notify(n)
	}
}

func (a *App) onEvent(ev Event) {
	switch ev.Name {
	case "hello":
		var h Hello
		if json.Unmarshal(ev.Data, &h) != nil {
			return
		}
		a.mu.Lock()
		a.items, a.rules, a.devices, a.you = h.Items, h.Rules, h.Devices, h.You
		a.mu.Unlock()
		a.setState(true, "")
	case "clip":
		var it Item
		if json.Unmarshal(ev.Data, &it) == nil {
			a.onRemote(it)
		}
	case "delete":
		var d struct{ ID string }
		if json.Unmarshal(ev.Data, &d) == nil {
			a.mu.Lock()
			a.items = slices.DeleteFunc(a.items, func(it Item) bool { return d.ID == "" || it.ID == d.ID })
			a.mu.Unlock()
		}
	case "rules":
		var r Rules
		if json.Unmarshal(ev.Data, &r) == nil {
			a.mu.Lock()
			a.rules = r
			a.mu.Unlock()
		}
	case "devices":
		var d []Device
		if json.Unmarshal(ev.Data, &d) == nil {
			a.mu.Lock()
			a.devices = d
			a.mu.Unlock()
		}
	}
}

// onRemote handles an item copied on another device.
func (a *App) onRemote(it Item) {
	a.mu.Lock()
	if a.you != "" && it.FromID == a.you {
		a.mu.Unlock()
		return
	}
	a.items = append([]Item{it}, slices.DeleteFunc(a.items, func(x Item) bool { return x.ID == it.ID })...)
	if len(a.items) > 50 {
		a.items = a.items[:50]
	}
	a.mu.Unlock()
	_, _, _, s := a.Cfg.Get()
	from := firstNonEmpty(it.From, "another device")
	if it.Kind == "otp" {
		if s.AutoCopyCodes && !s.NoReceive {
			if a.apply(it.Code) == nil {
				a.notify(Note{Title: "Code " + it.Code + " copied", Body: "From " + from + ". Paste it where it's asked for."})
				return
			}
		}
		a.notify(Note{Title: "Code " + it.Code, Body: "From " + from + " · " + short(it.Text, 120), CopyID: it.ID, CopyLabel: "Copy code"})
		return
	}
	if s.NoReceive {
		if s.NotifyText {
			a.notify(Note{Title: "Copied on " + from, Body: short(it.Text, 160), CopyID: it.ID, CopyLabel: "Copy"})
		}
		return
	}
	if err := a.apply(it.Text); err != nil {
		a.notify(Note{Title: "Copied on " + from, Body: short(it.Text, 160), CopyID: it.ID, CopyLabel: "Copy"})
		return
	}
	if s.NotifyText {
		a.notify(Note{Title: "Clipboard from " + from, Body: short(it.Text, 160)})
	}
}

// apply puts text on this PC's clipboard, remembering it so it isn't sent straight back.
func (a *App) apply(text string) error {
	a.mu.Lock()
	a.applied = text
	a.mu.Unlock()
	return a.P.SetClipboard(text)
}

// CopyItem puts an item on the clipboard (the Copy button of a notification or the window).
func (a *App) CopyItem(id string) error {
	a.mu.Lock()
	var it *Item
	for i := range a.items {
		if a.items[i].ID == id {
			c := a.items[i]
			it = &c
		}
	}
	a.mu.Unlock()
	if it == nil {
		return errors.New("that item has expired")
	}
	if it.Kind == "otp" {
		return a.apply(it.Code)
	}
	return a.apply(it.Text)
}

// OnLocalCopy is called when something is copied on this PC. sensitive is set when the
// program that copied it asked clipboard tools to leave it alone (password managers do).
func (a *App) OnLocalCopy(text string, sensitive bool) {
	_, _, _, s := a.Cfg.Get()
	if s.NoSend || sensitive || !a.SignedIn() {
		return
	}
	if strings.TrimSpace(text) == "" || len(text) > maxBytes {
		return
	}
	now := a.now()
	a.mu.Lock()
	if text == a.applied {
		a.mu.Unlock()
		return // our own change, from another device
	}
	if text == a.sentText && now.Sub(a.sentAt) < 3*time.Second {
		a.mu.Unlock()
		return // Windows reports some copies more than once
	}
	rules := a.rules
	connected := a.connected
	a.mu.Unlock()
	if rules.Off || !connected || Blocked(text, rules.Block) {
		return
	}
	a.mu.Lock()
	a.sentText, a.sentAt = text, now
	a.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		it, _, err := a.client().Send(ctx, text, "copy")
		if err != nil {
			log.Printf("sending the clipboard: %v", err)
			return
		}
		if it != nil {
			a.mu.Lock()
			a.items = append([]Item{*it}, slices.DeleteFunc(a.items, func(x Item) bool { return x.ID == it.ID })...)
			a.mu.Unlock()
		}
	}()
}

// SendText sends typed text from the window.
func (a *App) SendText(text string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	it, skipped, err := a.client().Send(ctx, text, "typed")
	if err == nil && it != nil {
		a.mu.Lock()
		a.items = append([]Item{*it}, slices.DeleteFunc(a.items, func(x Item) bool { return x.ID == it.ID })...)
		a.mu.Unlock()
	}
	return skipped, err
}

// Blocked applies the hub's never-sync rules (plain words, or /regex/), like the hub does.
func Blocked(text string, rules []string) bool {
	low := strings.ToLower(text)
	for _, r := range rules {
		if len(r) > 2 && strings.HasPrefix(r, "/") && strings.HasSuffix(r, "/") {
			if re, err := regexp.Compile(r[1 : len(r)-1]); err == nil && re.MatchString(text) {
				return true
			}
			continue
		}
		if r != "" && strings.Contains(low, strings.ToLower(r)) {
			return true
		}
	}
	return false
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// SignIn signs this PC in to the hub and starts syncing.
func (a *App) SignIn(server, user, password, code string) error {
	server, err := NormalizeServer(server)
	if err != nil {
		return err
	}
	_, _, device, _ := a.Cfg.Get()
	if device == "" {
		device = DefaultDeviceName()
	}
	tok, err := SignIn(server, user, password, code, device)
	if err != nil {
		return err
	}
	if err := a.Cfg.Update(func(c *Config) { c.Server, c.User, c.Device = server, user, device }); err != nil {
		return err
	}
	if err := a.Cfg.SetToken(tok); err != nil {
		return err
	}
	a.Start()
	return nil
}

// SignOut ends this PC's sign-in at the hub and here.
func (a *App) SignOut() {
	if a.SignedIn() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = a.client().SignOut(ctx)
		cancel()
	}
	a.Stop()
	a.Cfg.SetToken("")
	a.mu.Lock()
	a.items, a.devices, a.connected = nil, nil, false
	a.mu.Unlock()
	a.setState(false, "")
}

// State is what the settings page shows.
func (a *App) State() map[string]any {
	server, user, device, s := a.Cfg.Get()
	a.mu.Lock()
	defer a.mu.Unlock()
	others := []string{}
	for _, d := range a.devices {
		if d.ID != a.you {
			others = append(others, d.Device)
		}
	}
	items := append([]Item{}, a.items...)
	now := a.now()
	items = slices.DeleteFunc(items, func(it Item) bool { return !it.Expires.IsZero() && now.After(it.Expires) })
	return map[string]any{"signedIn": a.Cfg.Token() != "", "server": server, "user": user, "device": firstNonEmpty(device, DefaultDeviceName()),
		"connected": a.connected, "error": a.lastErr, "others": others, "items": items, "settings": s,
		"hubOff": a.rules.Off, "version": a.Version}
}
