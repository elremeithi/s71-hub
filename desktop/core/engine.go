package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Note is something to tell the person: the Windows shell opens the app's pop-up window next
// to the tray with it at the top (no Windows notifications).
type Note struct {
	Title, Body string
	CopyID      string // set: the pop-up offers Copy for this item
	CopyLabel   string
	// A one-time code delivered from another device, already on the clipboard when Copied.
	Code, From string
	Copied     bool
	Signin     string // set: a new browser asks to sign in (signin.go)
	At         time.Time
}

// Platform is what the Windows shell provides.
type Platform struct {
	SetClipboard func(text string) error
	// SetClipboardImage puts a picture on the clipboard, as PNG and as a DIB.
	SetClipboardImage func(png, dib []byte) error
	Notify            func(Note)
	Status            func(text string) // tray tooltip
	SetAutostart      func(on bool) error
	OpenURL           func(url string) // opens a page in the browser
}

const maxBytes = 64 << 10

type App struct {
	folders folderRunner
	Cfg     *Config
	Version string
	P       Platform
	Hist    *History // this PC's log of what was synced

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
	imgSent   string    // hash of the picture this app last sent or put on the clipboard
	imgAt     time.Time
	imgCache  map[string][]byte // recently fetched pictures, for the window
	note      Note              // the last thing the pop-up was opened for
	imgOrder  []string
	signins   []Signin // new browsers waiting to be let in
	signDone  []string // requests that ended a moment ago
	cancel    context.CancelFunc
	runID     int
	now       func() time.Time
}

func NewApp(cfg *Config, version string) *App {
	a := &App{Cfg: cfg, Version: version, now: time.Now, Hist: NewHistory(filepath.Dir(cfg.path))}
	if a.P.SetClipboard == nil {
		a.P.SetClipboard = func(string) error { return errors.New("no clipboard") }
	}
	a.imgCache = map[string][]byte{}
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
	a.startFolders(ctx)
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
			a.mu.Lock()
			a.signins = nil
			a.mu.Unlock()
			a.Stop()
			a.Cfg.SetToken("")
			a.notify(Note{Title: "RaidPilot", Body: "This PC was signed out of the hub. Open RaidPilot to sign in again."})
			return
		}
		a.loadSignins(ctx)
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
		a.P.Status("RaidPilot: not signed in")
	case connected:
		a.P.Status("RaidPilot: clipboard sync on")
	default:
		a.P.Status("RaidPilot: " + firstNonEmpty(errMsg, "connecting…"))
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
	n.At = a.now()
	a.mu.Lock()
	a.note = n
	a.mu.Unlock()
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
		a.log(h.Items...)
		a.setState(true, "")
		go a.loadSignins(context.Background())
	case "signin-request":
		var q Signin
		if json.Unmarshal(ev.Data, &q) == nil {
			a.addSignin(q)
		}
	case "signin-done":
		var d struct{ ID string }
		if json.Unmarshal(ev.Data, &d) == nil {
			a.endSignin(d.ID)
		}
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
			a.Hist.Delete(d.ID) // deleted on the hub: gone from every device's log too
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
	a.log(it)
	_, _, _, s := a.Cfg.Get()
	from := firstNonEmpty(it.From, "another device")
	if it.Kind == "image" {
		a.onRemoteImage(it, from, s)
		return
	}
	if it.Kind == "otp" {
		// A code goes on the clipboard at once, ready to paste, and the pop-up shows it.
		copied := !s.NoReceive && a.apply(it.Code) == nil
		if s.NoCodePopup {
			return
		}
		a.notify(Note{Title: "Code " + it.Code, Body: "From " + from + " · " + short(it.Text, 120), CopyID: it.ID, CopyLabel: "Copy code",
			Code: it.Code, From: from, Copied: copied})
		return
	}
	// Text goes quietly into the history (double-click the tray icon) and on the clipboard,
	// unless "Pop up text" is on.
	if !s.NoReceive {
		if err := a.apply(it.Text); err != nil {
			log.Printf("text from %s: %v", from, err)
		}
	}
	if s.PopText {
		a.notify(Note{Title: "Copied on " + from, Body: short(it.Text, 160), CopyID: it.ID, CopyLabel: "Copy"})
	}
}

// log adds items to this PC's history, unless it is turned off.
func (a *App) log(items ...Item) {
	if _, _, _, s := a.Cfg.Get(); !s.NoHistory {
		a.Hist.Add(items...)
	}
}

// ClearHistory empties this PC's history (the hub's own list is left as it is).
func (a *App) ClearHistory() { a.Hist.Delete("") }

// onRemoteImage puts a picture copied on another device on this PC's clipboard, like text.
func (a *App) onRemoteImage(it Item, from string, s Settings) {
	a.mu.Lock()
	off := a.rules.ImagesOff
	a.mu.Unlock()
	if off {
		return
	}
	// Pictures too: in the history with Copy picture, popping up only if that switch is on.
	if !s.NoReceive {
		if err := a.applyImage(it.ID); err != nil {
			log.Printf("picture from %s: %v", from, err)
		}
	}
	if s.PopImages {
		a.notify(Note{Title: "Picture copied on " + from, Body: it.Text, CopyID: it.ID, CopyLabel: "Copy picture"})
	}
}

// Image returns a picture item's bytes from the hub (kept for a while for the window).
func (a *App) Image(id string) ([]byte, string, error) {
	a.mu.Lock()
	b, ok := a.imgCache[id]
	a.mu.Unlock()
	if ok {
		return b, httpType(b), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, typ, err := a.client().FetchImage(ctx, id)
	if err != nil {
		return nil, "", err
	}
	a.mu.Lock()
	if _, ok := a.imgCache[id]; !ok {
		a.imgCache[id] = b
		a.imgOrder = append(a.imgOrder, id)
		for len(a.imgOrder) > 12 {
			delete(a.imgCache, a.imgOrder[0])
			a.imgOrder = a.imgOrder[1:]
		}
	}
	a.mu.Unlock()
	return b, typ, nil
}

func httpType(b []byte) string {
	if len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return "image/webp"
	}
	return http.DetectContentType(b)
}

// applyImage fetches a picture and puts it on the clipboard.
func (a *App) applyImage(id string) error {
	if a.P.SetClipboardImage == nil {
		return errors.New("pictures can't be put on the clipboard here")
	}
	b, _, err := a.Image(id)
	if err != nil {
		return err
	}
	pngData, dib, err := ForClipboard(b)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.imgSent, a.imgAt = hashOf(pngData), a.now()
	a.mu.Unlock()
	return a.P.SetClipboardImage(pngData, dib)
}

func hashOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// OnLocalImage is called when a picture is copied on this PC (PrintScreen, the Snipping Tool,
// "Copy image", Ctrl+C on one picture file). pngData is the copying program's own PNG (or the
// copied file's PNG, JPEG or GIF), if there is one; otherwise the DIB is turned into a PNG.
func (a *App) OnLocalImage(pngData, dib []byte, sensitive bool) {
	_, _, _, s := a.Cfg.Get()
	if s.NoSend || sensitive || !a.SignedIn() {
		return
	}
	a.mu.Lock()
	rules, connected := a.rules, a.connected
	a.mu.Unlock()
	if rules.Off || rules.ImagesOff || !connected {
		return
	}
	if !IsPicture(pngData) { // a JPEG or GIF (a copied photo file) goes as it is, like a PNG
		var err error
		if pngData, err = DIBToPNG(dib); err != nil {
			log.Printf("copied picture: %v", err)
			return
		}
	}
	if len(pngData) > MaxImage {
		a.notify(Note{Title: "Picture not sent", Body: "It is over 25 MB."})
		return
	}
	hash, now := hashOf(pngData), a.now()
	a.mu.Lock()
	if hash == a.imgSent && now.Sub(a.imgAt) < time.Minute {
		a.mu.Unlock()
		return // the one just received, or Windows reporting the copy twice
	}
	a.imgSent, a.imgAt = hash, now
	a.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		it, _, err := a.client().SendImage(ctx, pngData, "copy")
		if err != nil {
			log.Printf("sending a picture: %v", err)
			return
		}
		if it != nil {
			a.mu.Lock()
			a.items = append([]Item{*it}, slices.DeleteFunc(a.items, func(x Item) bool { return x.ID == it.ID })...)
			a.imgCache[it.ID] = pngData
			a.imgOrder = append(a.imgOrder, it.ID)
			a.mu.Unlock()
			a.log(*it)
		}
	}()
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
		if h, ok := a.Hist.Find(id); ok {
			it = &h
		}
	}
	if it == nil || (it.Kind == "otp" && !it.Expires.IsZero() && a.now().After(it.Expires)) {
		return errors.New("that item has expired")
	}
	if it.Kind == "otp" {
		return a.apply(it.Code)
	}
	if it.Kind == "image" {
		return a.applyImage(it.ID)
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
			a.log(*it)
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
		a.log(*it)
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
	a.items, a.devices, a.signins, a.connected = nil, nil, nil, false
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
	var items []Item
	if s.NoHistory {
		items = append([]Item{}, a.items...)
		now := a.now()
		items = slices.DeleteFunc(items, func(it Item) bool { return !it.Expires.IsZero() && now.After(it.Expires) })
	} else {
		items = a.Hist.List() // the log: everything synced this month
	}
	return map[string]any{"folders": a.folderState(), "signedIn": a.Cfg.Token() != "", "server": server, "user": user, "device": firstNonEmpty(device, DefaultDeviceName()),
		"connected": a.connected, "error": a.lastErr, "others": others, "items": items, "settings": s,
		"hubOff": a.rules.Off, "version": a.Version, "you": a.you, "note": a.note, "signins": a.waitingSignins()}
}
