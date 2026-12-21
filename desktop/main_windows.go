// S71 Hub for Windows: a tray app that signs in to your S71 Hub. It starts with clipboard sync
// (copy here, paste on your phone, and the other way; one-time codes pop up with a Copy button);
// more hub services join it later.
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
	getDblClick  = user32.NewProc("GetDoubleClickTime")
)

func init() { runtime.LockOSThread() } // the window lives on the main thread

type shell struct {
	app  *core.App
	ui   *core.UI
	data string

	mu     sync.Mutex
	w      webview2.WebView
	showCh chan struct{}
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
		messageBox("S71 Hub", "Cannot read the settings in "+data+":\n"+err.Error())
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
		Notify:            notify,
		Status:            func(t string) { systray.SetTooltip(t) },
		SetAutostart:      setAutostart,
		OpenURL:           openURL,
	}
	if err := watchClipboard(s.app.OnLocalCopy, s.app.OnLocalImage); err != nil {
		messageBox("S71 Hub", "Cannot watch the clipboard: "+err.Error())
	}
	if s.ui, err = core.StartUI(s.app); err != nil {
		messageBox("S71 Hub", "Cannot start: "+err.Error())
		return
	}
	s.ui.Show = func() { s.open() }
	s.ui.Protocol = s.ui.HandleLink
	// Lets a second start of the app (or a notification button) find this one.
	os.WriteFile(filepath.Join(data, "running.json"), mustJSON(map[string]string{"addr": s.ui.Addr, "key": s.ui.Key}), 0o600)
	defer os.Remove(filepath.Join(data, "running.json"))

	s.app.Start()
	go s.runTray()

	first := !*tray || (!s.app.SignedIn() && link == "") // not signed in yet: show the sign-in
	if link != "" {
		go s.ui.HandleLink(link)
	}
	for {
		if first {
			s.window()
		}
		first = true
		<-s.showCh
	}
}

func doubleClickTime() time.Duration {
	ms, _, _ := getDblClick.Call()
	if ms == 0 || ms > 5000 {
		ms = 500
	}
	return time.Duration(ms) * time.Millisecond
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

// open shows the window.
func (s *shell) open() {
	s.mu.Lock()
	w := s.w
	s.mu.Unlock()
	if w == nil {
		select {
		case s.showCh <- struct{}{}:
		default:
		}
		return
	}
	w.Dispatch(func() {
		w.Eval(`location.hash = new URLSearchParams(location.hash.slice(1)).get('k') ? 'k=' + new URLSearchParams(location.hash.slice(1)).get('k') + '&tab=history' : location.hash`)
		hwnd := uintptr(w.Window())
		showWindowFn.Call(hwnd, 9) // SW_RESTORE
		setForegnd.Call(hwnd)
	})
}

// window shows the app's page and returns when it is closed; sync and the tray carry on.
func (s *shell) window() {
	local, _ := os.UserCacheDir()
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  filepath.Join(local, "S71Hub", "WebView2"),
		WindowOptions: webview2.WindowOptions{
			Title: "S71 Hub", Width: 820, Height: 860, IconId: 1, Center: true,
		},
	})
	if w == nil {
		// No WebView2 runtime: the same page in the default browser.
		openURL(s.ui.URL())
		return
	}
	s.mu.Lock()
	s.w = w
	s.mu.Unlock()
	w.Navigate(s.ui.URL())
	w.Run()
	s.mu.Lock()
	s.w = nil
	s.mu.Unlock()
	w.Destroy()
}

func (s *shell) runTray() {
	runtime.LockOSThread()
	systray.Run(func() {
		systray.SetIcon(trayIcon)
		systray.SetTitle("S71 Hub")
		systray.SetTooltip("S71 Hub")
		// Double-click opens the window on the history; a single click does nothing (the
		// tray only reports clicks, so two within the system's double-click time count).
		var lastTap time.Time
		systray.SetOnTapped(func() {
			now := time.Now()
			if now.Sub(lastTap) <= doubleClickTime() {
				lastTap = time.Time{}
				s.open()
				return
			}
			lastTap = now
		})
		open := systray.AddMenuItem("Show history", "Everything synced, and the settings")
		hub := systray.AddMenuItem("Open the hub in the browser", "Your hub's web page")
		systray.AddSeparator()
		pause := systray.AddMenuItemCheckbox("Pause sending copies", "Don't send what you copy on this PC", false)
		systray.AddSeparator()
		quit := systray.AddMenuItem("Quit", "Stop clipboard sync and close S71 Hub")
		go func() {
			for {
				select {
				case <-open.ClickedCh:
					s.open()
				case <-hub.ClickedCh:
					if server, _, _, _ := s.app.Cfg.Get(); server != "" {
						openURL(server + "/")
					} else {
						s.open()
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
