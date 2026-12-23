package main

// The app's window is a pop-up by the tray, as Windows' own flyouts are: no title bar and no
// taskbar button, on top of other windows, next to the taskbar. A click on the tray icon opens
// and closes it, and it closes by itself when you click anywhere else (or press Esc). It also
// opens, without taking the keyboard away from where you're typing, when a one-time code
// arrives: the code is already on the clipboard by then.

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"s71desk/core"
)

var (
	setWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	getWindowLongPtr = user32.NewProc("GetWindowLongPtrW")
	callWindowProc   = user32.NewProc("CallWindowProcW")
	setWindowPos     = user32.NewProc("SetWindowPos")
	getCursorPos     = user32.NewProc("GetCursorPos")
	getWindowRect    = user32.NewProc("GetWindowRect")
	monitorFromPoint = user32.NewProc("MonitorFromPoint")
	getMonitorInfo   = user32.NewProc("GetMonitorInfoW")
	getDpiForWindow  = user32.NewProc("GetDpiForWindow")
	getAsyncKeyState = user32.NewProc("GetAsyncKeyState")
	setClassLongPtr  = user32.NewProc("SetClassLongPtrW")
	getClassLongPtr  = user32.NewProc("GetClassLongPtrW")
	dwmapi           = windows.NewLazySystemDLL("dwmapi.dll")
	dwmSetAttribute  = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	gwlpWndProc   = ^uintptr(3)  // -4
	gwlStyle      = ^uintptr(15) // -16
	gwlExStyle    = ^uintptr(19) // -20
	gclStyle      = ^uintptr(25) // -26
	hwndTopmost   = ^uintptr(0)  // -1
	wsPopup       = 0x80000000
	wsClipChild   = 0x02000000
	wsExTool      = 0x00000080
	wsExTopmost   = 0x00000008
	csDropShadow  = 0x00020000
	swpNoActivate = 0x0010
	swpFrame      = 0x0020
	swpShow       = 0x0040
	swHide        = 0
	wmActivate    = 0x0006
	wmClose       = 0x0010
	popupW        = 400 // at 100% scale
	popupH        = 620
	margin        = 12
)

type point struct{ X, Y int32 }
type rect struct{ L, T, R, B int32 }
type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

// makePopup turns the WebView2 window into the tray pop-up. It runs on the window's thread.
func (s *shell) makePopup(hwnd uintptr) {
	setWindowLongPtr.Call(hwnd, gwlStyle, wsPopup|wsClipChild)
	setWindowLongPtr.Call(hwnd, gwlExStyle, wsExTool|wsExTopmost)
	cs, _, _ := getClassLongPtr.Call(hwnd, gclStyle)
	setClassLongPtr.Call(hwnd, gclStyle, cs|csDropShadow)
	round := int32(2) // DWMWA_WINDOW_CORNER_PREFERENCE = DWMWCP_ROUND (Windows 11)
	dwmSetAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&round)), 4)
	setWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, 0x0001|0x0002|swpNoActivate|swpFrame) // SWP_NOSIZE|SWP_NOMOVE
	old, _, _ := getWindowLongPtr.Call(hwnd, gwlpWndProc)
	proc := windows.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
		switch msg {
		case wmActivate:
			if wp&0xFFFF == 0 { // WA_INACTIVE: another window was clicked or chosen
				s.hideNow()
			}
		case wmClose: // Alt+F4 hides it; the app stays in the tray
			s.hideNow()
			return 0
		}
		r, _, _ := callWindowProc.Call(old, h, msg, wp, lp)
		return r
	})
	setWindowLongPtr.Call(hwnd, gwlpWndProc, proc)
	go s.watchOutside(hwnd)
}

// place works out where the pop-up goes: by the taskbar, near where the tray was last
// clicked, on that screen; with no click yet, in the corner of the main screen.
func (s *shell) place(hwnd uintptr) (x, y, w, h int32) {
	s.mu.Lock()
	at, known := s.trayAt, s.trayKnown
	s.mu.Unlock()
	flags := uintptr(1) // MONITOR_DEFAULTTOPRIMARY
	if known {
		flags = 2 // MONITOR_DEFAULTTONEAREST
	}
	mon, _, _ := monitorFromPoint.Call(uintptr(uint32(at.X))|uintptr(uint32(at.Y))<<32, flags)
	mi := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
	getMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
	dpi, _, _ := getDpiForWindow.Call(hwnd)
	if dpi == 0 {
		dpi = 96
	}
	sc := func(v int32) int32 { return v * int32(dpi) / 96 }
	wk, mn, m := mi.Work, mi.Monitor, sc(margin)
	w, h = sc(popupW), sc(popupH)
	if max := wk.B - wk.T - 2*m; h > max {
		h = max
	}
	clamp := func(v, lo, hi int32) int32 { return min(max(v, lo), hi) }
	if !known {
		at = point{wk.R, wk.B}
	}
	switch {
	case wk.T > mn.T: // taskbar at the top
		return clamp(at.X-w/2, wk.L+m, wk.R-w-m), wk.T + m, w, h
	case wk.L > mn.L: // on the left
		return wk.L + m, clamp(at.Y-h/2, wk.T+m, wk.B-h-m), w, h
	case wk.R < mn.R: // on the right
		return wk.R - w - m, clamp(at.Y-h/2, wk.T+m, wk.B-h-m), w, h
	}
	return clamp(at.X-w/2, wk.L+m, wk.R-w-m), wk.B - h - m, w, h // at the bottom (or hidden)
}

// showNow opens the pop-up (on the window's thread) with what it's for.
func (s *shell) showNow(n *core.Note, activate bool) {
	s.mu.Lock()
	wv := s.w
	s.mu.Unlock()
	if wv == nil {
		return
	}
	hwnd := uintptr(wv.Window())
	x, y, w, h := s.place(hwnd)
	flags := uintptr(swpShow)
	if !activate {
		flags |= swpNoActivate
	}
	setWindowPos.Call(hwnd, hwndTopmost, uintptr(x), uintptr(y), uintptr(w), uintptr(h), flags)
	if activate {
		setForegnd.Call(hwnd)
	}
	note := "null"
	if n != nil {
		note = string(mustJSON(n))
	}
	wv.Eval(`window.s71Open && window.s71Open(` + note + `)`)
	s.mu.Lock()
	s.visible, s.shownAt = true, time.Now()
	s.mu.Unlock()
}

// hideNow closes the pop-up (the app stays in the tray).
func (s *shell) hideNow() {
	s.mu.Lock()
	wv, vis := s.w, s.visible
	s.visible = false
	if vis {
		s.hiddenAt = time.Now()
	}
	s.mu.Unlock()
	if wv != nil && vis {
		showWindowFn.Call(uintptr(wv.Window()), swHide)
	}
}

// watchOutside closes the pop-up when a mouse button goes down outside it. Windows tells an
// active window it lost the focus, but a pop-up opened for a code isn't active (so it doesn't
// take the keyboard), so clicks elsewhere are watched for as well.
func (s *shell) watchOutside(hwnd uintptr) {
	down := func() bool {
		for _, vk := range []uintptr{0x01, 0x02, 0x04} { // left, right, middle button
			if r, _, _ := getAsyncKeyState.Call(vk); r&0x8000 != 0 {
				return true
			}
		}
		return false
	}
	for range time.Tick(50 * time.Millisecond) {
		s.mu.Lock()
		vis, since := s.visible, time.Since(s.shownAt)
		wv := s.w
		s.mu.Unlock()
		if !vis || since < 300*time.Millisecond || !down() {
			continue
		}
		var p point
		var r rect
		getCursorPos.Call(uintptr(unsafe.Pointer(&p)))
		getWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		if p.X >= r.L && p.X < r.R && p.Y >= r.T && p.Y < r.B {
			continue
		}
		if wv != nil {
			wv.Dispatch(s.hideNow)
		}
	}
}

// trayClicked opens or closes the pop-up. A click on the tray icon while it's open first
// counts as a click outside it, which already closed it: that click doesn't reopen it.
func (s *shell) trayClicked() {
	var p point
	getCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	s.mu.Lock()
	s.trayAt, s.trayKnown = p, true
	vis, closedJustNow := s.visible, time.Since(s.hiddenAt) < 400*time.Millisecond
	wv := s.w
	s.mu.Unlock()
	if vis && wv != nil {
		wv.Dispatch(s.hideNow)
		return
	}
	if closedJustNow {
		return
	}
	s.popup(nil, true)
}

// popup opens the pop-up from any thread, creating the window the first time.
func (s *shell) popup(n *core.Note, activate bool) {
	s.mu.Lock()
	wv := s.w
	if wv == nil {
		s.pending, s.pendingActive = n, activate
		s.mu.Unlock()
		select {
		case s.showCh <- struct{}{}:
		default:
		}
		return
	}
	s.mu.Unlock()
	wv.Dispatch(func() { s.showNow(n, activate) })
}
