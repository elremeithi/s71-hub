// RaidPilot for Windows: a tray app that signs in to your RaidPilot. It starts with clipboard sync
// (copy here, paste on your phone, and the other way; one-time codes are copied at once and
// shown in its pop-up by the tray); more hub services join it later.
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"fyne.io/systray"
	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"s71desk/core"
)

//go:embed winres/icon.ico
var trayIcon []byte

//go:embed winres/icon-256.png
var iconPNG []byte

var (
	user32       = windows.NewLazySystemDLL("user32.dll")
	setForegnd   = user32.NewProc("SetForegroundWindow")
	messageBoxW  = user32.NewProc("MessageBoxW")
	showWindowFn = user32.NewProc("ShowWindow")
)

func init() { runtime.LockOSThread() } // the window lives on the main thread

type shell struct {
	app  *core.App
	ui   *core.UI
	data string

	mu     sync.Mutex
	w      webview2.WebView
	showCh chan struct{}
	// the pop-up (popup_windows.go)
	visible           bool
	shownAt, hiddenAt time.Time
	trayAt            point
	trayKnown         bool
	pending           *core.Note // what to show once the window exists
	pendingActive     bool
}

func main() {
	tray := flag.Bool("tray", false, "start in the system tray without a window")
	flag.Parse()
	link := ""
	if a := flag.Arg(0); strings.HasPrefix(a, "s71hub:") {
		link, *tray = a, true // a notification button: hand it to the running copy
	}

	appData, _ := os.UserConfigDir() // %APPDATA%
	data := filepath.Join(appData, "S71Hub")
	if forwardToRunning(data, link) {
		return
	}
	mutex, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(`Local\S71Hub`))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		time.Sleep(1500 * time.Millisecond) // another copy is starting up
		forwardToRunning(data, link)
		return
	}
	defer windows.CloseHandle(mutex)

	core.Protect, core.Unprotect = dpapiProtect, dpapiUnprotect
	cfg, err := core.LoadConfig(data)
	if err != nil {
		messageBox("RaidPilot", "Cannot read the settings in "+data+":\n"+err.Error())
		return
	}
	local, _ := os.UserCacheDir() // %LOCALAPPDATA%
	iconPath := filepath.Join(local, "S71Hub", "icon.png")
	os.MkdirAll(filepath.Dir(iconPath), 0o700)
	os.WriteFile(iconPath, iconPNG, 0o600)
	setupRegistry(iconPath)

	s := &shell{data: data, showCh: make(chan struct{}, 1)}
	s.app = core.NewApp(cfg, version)
	s.app.P = core.Platform{
		SetClipboard:      setClipboard,
		SetClipboardImage: setClipboardImage,
		Notify:            func(n core.Note) { s.popup(&n, false) }, // the pop-up, not Windows notifications
		Status:            func(t string) { systray.SetTooltip(t) },
		SetAutostart:      setAutostart,
		OpenURL:           openURL,
	}
	if err := watchClipboard(s.app.OnLocalCopy, s.app.OnLocalImage); err != nil {
		messageBox("RaidPilot", "Cannot watch the clipboard: "+err.Error())
	}
	if s.ui, err = core.StartUI(s.app); err != nil {
		messageBox("RaidPilot", "Cannot start: "+err.Error())
		return
	}
	s.ui.Show = func() { s.popup(nil, true) }
	s.ui.Hide = func() {
		s.mu.Lock()
		wv := s.w
		s.mu.Unlock()
		if wv != nil {
			wv.Dispatch(s.hideNow)
		}
	}
	s.ui.Protocol = s.ui.HandleLink
	// Lets a second start of the app (or a notification button) find this one.
	os.WriteFile(filepath.Join(data, "running.json"), mustJSON(map[string]string{"addr": s.ui.Addr, "key": s.ui.Key}), 0o600)
	defer os.Remove(filepath.Join(data, "running.json"))

	s.app.Start()
	go s.runTray()

	if !*tray || (!s.app.SignedIn() && link == "") { // not signed in yet: show the sign-in
		s.popup(nil, true)
	}
	if link != "" {
		go s.ui.HandleLink(link)
	}
	// The window is made the first time the pop-up opens, then kept (hidden) for good.
	<-s.showCh
	s.window()
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// forwardToRunning asks an already running copy to show its window, or to follow a link.
func forwardToRunning(data, link string) bool {
	b, err := os.ReadFile(filepath.Join(data, "running.json"))
	if err != nil {
		return false
	}
	var r struct{ Addr, Key string }
	if json.Unmarshal(b, &r) != nil {
		return false
	}
	path, body := "/api/show", "{}"
	if link != "" {
		path, body = "/api/protocol", string(mustJSON(map[string]string{"link": link}))
	}
	req, _ := http.NewRequest("POST", "http://"+r.Addr+path, strings.NewReader(body))
	req.Header.Set("X-Key", r.Key)
	c := &http.Client{Timeout: 3 * time.Second}
	res, err := c.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == 200
}

// window makes the pop-up's window and runs it; it is hidden and shown from then on.
func (s *shell) window() {
	local, _ := os.UserCacheDir()
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  filepath.Join(local, "S71Hub", "WebView2"),
		WindowOptions: webview2.WindowOptions{
			Title: "RaidPilot", Width: popupW, Height: popupH, IconId: 1,
		},
	})
	if w == nil {
		// No WebView2 runtime: the same page in the default browser, opened on each request.
		for {
			openURL(s.ui.URL())
			<-s.showCh
		}
	}
	hwnd := uintptr(w.Window())
	showWindowFn.Call(hwnd, swHide)
	s.makePopup(hwnd)
	s.mu.Lock()
	s.w = w
	n, active := s.pending, s.pendingActive
	s.mu.Unlock()
	if n != nil {
		w.Init(`window.s71First = ` + string(mustJSON(n)))
	}
	w.Navigate(s.ui.URL())
	s.showNow(n, active)
	w.Run()
}

func (s *shell) runTray() {
	runtime.LockOSThread()
	systray.Run(func() {
		systray.SetIcon(trayIcon)
		systray.SetTitle("RaidPilot")
		systray.SetTooltip("RaidPilot")
		// A click opens or closes the pop-up; the right button shows this menu.
		systray.SetOnTapped(s.trayClicked)
		open := systray.AddMenuItem("Open RaidPilot", "Codes, everything synced, and the settings")
		hub := systray.AddMenuItem("Open the hub in the browser", "Your hub's web page")
		systray.AddSeparator()
		pause := systray.AddMenuItemCheckbox("Pause sending copies", "Don't send what you copy on this PC", false)
		systray.AddSeparator()
		quit := systray.AddMenuItem("Quit", "Stop clipboard sync and close RaidPilot")
		go func() {
			for {
				select {
				case <-open.ClickedCh:
					s.popup(nil, true)
				case <-hub.ClickedCh:
					if server, _, _, _ := s.app.Cfg.Get(); server != "" {
						openURL(server + "/")
					} else {
						s.popup(nil, true)
					}
				case <-pause.ClickedCh:
					on := !pause.Checked()
					s.app.Cfg.Update(func(c *core.Config) { c.Settings.NoSend = on })
				case <-quit.ClickedCh:
					systray.Quit()
				}
			}
		}()
		go func() {
			for {
				// The window can change the same setting.
				_, _, _, st := s.app.Cfg.Get()
				if st.NoSend != pause.Checked() {
					if st.NoSend {
						pause.Check()
					} else {
						pause.Uncheck()
					}
				}
				time.Sleep(2 * time.Second)
			}
		}()
	}, func() {
		os.Remove(filepath.Join(s.data, "running.json"))
		os.Exit(0)
	})
}

func openURL(u string) {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	cmd.Start()
}

func messageBox(title, text string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	messageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x40) // MB_ICONINFORMATION
}
