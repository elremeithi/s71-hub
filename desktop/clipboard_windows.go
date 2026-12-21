package main

// The Windows clipboard: a hidden message-only window is told of every change
// (AddClipboardFormatListener), reads the text (or, when there is no text, the picture: a
// PrintScreen, a Snipping Tool capture, "Copy image"), and notes whether the program that copied
// it asked clipboard tools to leave it alone, as password managers do. Copied files are left
// alone, except one picture file (Ctrl+C on it in File Explorer), which is sent as a picture. A
// copy of two or more files or pictures is ignored as a whole: at most one picture is synced.

import (
	"errors"
	"log"
	"os"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"s71desk/core"
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")

	pDragQueryFileW = shell32.NewProc("DragQueryFileW")

	pAddClipboardFormatListener = user32.NewProc("AddClipboardFormatListener")
	pRegisterClassExW           = user32.NewProc("RegisterClassExW")
	pCreateWindowExW            = user32.NewProc("CreateWindowExW")
	pDefWindowProcW             = user32.NewProc("DefWindowProcW")
	pGetMessageW                = user32.NewProc("GetMessageW")
	pTranslateMessage           = user32.NewProc("TranslateMessage")
	pDispatchMessageW           = user32.NewProc("DispatchMessageW")
	pOpenClipboard              = user32.NewProc("OpenClipboard")
	pCloseClipboard             = user32.NewProc("CloseClipboard")
	pEmptyClipboard             = user32.NewProc("EmptyClipboard")
	pGetClipboardData           = user32.NewProc("GetClipboardData")
	pSetClipboardData           = user32.NewProc("SetClipboardData")
	pIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	pRegisterClipboardFormatW   = user32.NewProc("RegisterClipboardFormatW")
	pGetClipboardOwner          = user32.NewProc("GetClipboardOwner")

	pGlobalAlloc  = kernel32.NewProc("GlobalAlloc")
	pGlobalFree   = kernel32.NewProc("GlobalFree")
	pGlobalLock   = kernel32.NewProc("GlobalLock")
	pGlobalUnlock = kernel32.NewProc("GlobalUnlock")
	pGlobalSize   = kernel32.NewProc("GlobalSize")
)

const (
	wmClipboardUpdate = 0x031D
	cfUnicodeText     = 13
	cfDIB             = 8
	cfDIBV5           = 17
	cfHDrop           = 15
	gmemMoveable      = 0x0002
	hwndMessage       = ^uintptr(2) // (HWND)-3
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

var (
	clipHwnd uintptr
	onCopy   func(text string, sensitive bool)
	onImage  func(png, dib []byte, sensitive bool)
	fmtPNG   = registerFormat("PNG")

	// Formats that mean "don't record this": password managers set them.
	fmtExclude      = registerFormat("ExcludeClipboardContentFromMonitorProcessing")
	fmtViewerIgnore = registerFormat("Clipboard Viewer Ignore")
	fmtNoHistory    = registerFormat("CanIncludeInClipboardHistory")
	fmtNoCloud      = registerFormat("CanUploadToCloudClipboard")
)

func registerFormat(name string) uintptr {
	p, _ := windows.UTF16PtrFromString(name)
	r, _, _ := pRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(p)))
	return r
}

// watchClipboard runs the listener window on its own locked thread and calls fn for every copy.
func watchClipboard(fn func(text string, sensitive bool), img func(png, dib []byte, sensitive bool)) error {
	onCopy, onImage = fn, img
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		name, _ := windows.UTF16PtrFromString("S71HubClipboard")
		inst, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
		wc := wndClassEx{wndProc: windows.NewCallback(clipWndProc), instance: windows.Handle(inst), className: name}
		wc.size = uint32(unsafe.Sizeof(wc))
		if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			ready <- err
			return
		}
		h, _, err := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, hwndMessage, 0, inst, 0)
		if h == 0 {
			ready <- err
			return
		}
		clipHwnd = h
		if r, _, err := pAddClipboardFormatListener.Call(h); r == 0 {
			ready <- err
			return
		}
		ready <- nil
		var m winMsg
		for {
			r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	return <-ready
}

func clipWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	if msg == wmClipboardUpdate {
		// Our own writes come back here too; the engine recognises them.
		if owner, _, _ := pGetClipboardOwner.Call(); owner != 0 && owner == clipHwnd {
			return 0
		}
		// Copied files: two or more, and the whole copy is ignored (even a picture or text that
		// comes with them); exactly one, and it is sent only if it is a picture.
		if n, name, sensitive := copiedFiles(); n > 0 {
			if n == 1 && onImage != nil {
				go sendPictureFile(name, sensitive)
			}
			return 0
		}
		text, sensitive, err := readClipboard()
		if err == nil && onCopy != nil {
			go onCopy(text, sensitive)
		} else if errors.Is(err, errNoText) && onImage != nil {
			// Text wins when there is both (Excel puts a picture of the cells there too).
			if png, dib, sensitive, err := readImage(); err == nil {
				go onImage(png, dib, sensitive)
			}
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

// openClipboard retries for a moment: another program may be holding the clipboard.
func openClipboard(owner uintptr) error {
	for i := 0; i < 20; i++ {
		if r, _, _ := pOpenClipboard.Call(owner); r != 0 {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return errors.New("the clipboard is busy")
}

var errNoText = errors.New("no text")

func readClipboard() (string, bool, error) {
	if r, _, _ := pIsClipboardFormatAvailable.Call(cfUnicodeText); r == 0 {
		return "", false, errNoText
	}
	if err := openClipboard(clipHwnd); err != nil {
		return "", false, err
	}
	defer pCloseClipboard.Call()
	sensitive := isSensitive()
	text, err := readTextOpen()
	return text, sensitive, err
}

// isSensitive says whether the copying program asked clipboard tools to leave the copy alone
// (the clipboard must be open).
func isSensitive() bool {
	sensitive := false
	for _, f := range []uintptr{fmtExclude, fmtViewerIgnore} {
		if f != 0 {
			if r, _, _ := pIsClipboardFormatAvailable.Call(f); r != 0 {
				sensitive = true
			}
		}
	}
	for _, f := range []uintptr{fmtNoHistory, fmtNoCloud} {
		if f == 0 {
			continue
		}
		if r, _, _ := pIsClipboardFormatAvailable.Call(f); r == 0 {
			continue
		}
		if h, _, _ := pGetClipboardData.Call(f); h != 0 {
			if p, _, _ := pGlobalLock.Call(h); p != 0 {
				if sz, _, _ := pGlobalSize.Call(h); sz >= 4 && *(*uint32)(winPtr(p)) == 0 {
					sensitive = true // the copying program said: keep out of history and the cloud
				}
				pGlobalUnlock.Call(h)
			}
		}
	}
	return sensitive
}

// readImage reads a copied picture: the program's own PNG if it gave one, else the bitmap.
func readImage() (pngData, dib []byte, sensitive bool, err error) {
	has := func(f uintptr) bool { r, _, _ := pIsClipboardFormatAvailable.Call(f); return f != 0 && r != 0 }
	if !has(fmtPNG) && !has(cfDIBV5) && !has(cfDIB) {
		return nil, nil, false, errors.New("no picture")
	}
	if err := openClipboard(clipHwnd); err != nil {
		return nil, nil, false, err
	}
	defer pCloseClipboard.Call()
	sensitive = isSensitive()
	if has(fmtPNG) {
		if b := globalBytes(fmtPNG); len(b) > 8 {
			return b, nil, sensitive, nil
		}
	}
	for _, f := range []uintptr{cfDIBV5, cfDIB} {
		if has(f) {
			if b := globalBytes(f); len(b) > 40 {
				return nil, b, sensitive, nil
			}
		}
	}
	return nil, nil, sensitive, errors.New("no picture")
}

// globalBytes copies one clipboard format's data (the clipboard must be open).
func globalBytes(f uintptr) []byte {
	h, _, _ := pGetClipboardData.Call(f)
	if h == 0 {
		return nil
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return nil
	}
	defer pGlobalUnlock.Call(h)
	sz, _, _ := pGlobalSize.Call(h)
	if sz == 0 || sz > 200<<20 {
		return nil
	}
	return append([]byte(nil), unsafe.Slice((*byte)(winPtr(p)), sz)...)
}

// setClipboardImage puts a picture on the clipboard as PNG (kept by programs that know it,
// with transparency) and as a bitmap (for everything else).
func setClipboardImage(pngData, dib []byte) error {
	if err := openClipboard(clipHwnd); err != nil {
		return err
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	put := func(f uintptr, b []byte) error {
		h, _, _ := pGlobalAlloc.Call(gmemMoveable, uintptr(len(b)))
		if h == 0 {
			return errors.New("out of memory")
		}
		p, _, _ := pGlobalLock.Call(h)
		if p == 0 {
			pGlobalFree.Call(h)
			return errors.New("out of memory")
		}
		copy(unsafe.Slice((*byte)(winPtr(p)), len(b)), b)
		pGlobalUnlock.Call(h)
		if r, _, err := pSetClipboardData.Call(f, h); r == 0 {
			pGlobalFree.Call(h)
			return err
		}
		return nil
	}
	if err := put(cfDIB, dib); err != nil {
		return err
	}
	if fmtPNG != 0 {
		put(fmtPNG, pngData)
	}
	return nil
}

// readTextOpen reads the text (the clipboard must be open).
func readTextOpen() (string, error) {
	h, _, _ := pGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", errNoText
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return "", errors.New("cannot read the clipboard")
	}
	defer pGlobalUnlock.Call(h)
	sz, _, _ := pGlobalSize.Call(h)
	n := int(sz / 2)
	if n > 1<<20 {
		n = 1 << 20 // over 2 MB: far beyond what is synced anyway
	}
	u := unsafe.Slice((*uint16)(winPtr(p)), n)
	for i, c := range u {
		if c == 0 {
			u = u[:i]
			break
		}
	}
	return windows.UTF16ToString(u), nil
}

// setClipboard puts text on the clipboard, owned by the listener window so its own change
// notification is recognised and not sent back.
func setClipboard(text string) error {
	u, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	if err := openClipboard(clipHwnd); err != nil {
		return err
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	size := uintptr(len(u) * 2)
	h, _, _ := pGlobalAlloc.Call(gmemMoveable, size)
	if h == 0 {
		return errors.New("out of memory")
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		pGlobalFree.Call(h)
		return errors.New("out of memory")
	}
	copy(unsafe.Slice((*uint16)(winPtr(p)), len(u)), u)
	pGlobalUnlock.Call(h)
	if r, _, err := pSetClipboardData.Call(cfUnicodeText, h); r == 0 {
		pGlobalFree.Call(h)
		return err
	}
	return nil // the clipboard owns the memory now
}

// winPtr turns an address of memory Windows owns (from GlobalLock) into a pointer. That memory is
// outside Go's heap, so the garbage collector never moves it.
func winPtr(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

// copiedFiles counts the files on the clipboard (CF_HDROP: Ctrl+C in File Explorer) and gives
// the first one's path.
func copiedFiles() (n int, first string, sensitive bool) {
	if r, _, _ := pIsClipboardFormatAvailable.Call(cfHDrop); r == 0 {
		return 0, "", false
	}
	if err := openClipboard(clipHwnd); err != nil {
		return 0, "", false
	}
	defer pCloseClipboard.Call()
	h, _, _ := pGetClipboardData.Call(cfHDrop)
	if h == 0 {
		return 0, "", false
	}
	c, _, _ := pDragQueryFileW.Call(h, 0xFFFFFFFF, 0, 0)
	if c != 1 {
		return int(c), "", false
	}
	l, _, _ := pDragQueryFileW.Call(h, 0, 0, 0)
	buf := make([]uint16, l+1)
	pDragQueryFileW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), l+1)
	return 1, windows.UTF16ToString(buf), isSensitive()
}

// maxPictureFile is the largest copied file read: the hub takes pictures up to this size.
const maxPictureFile = core.MaxImage

// sendPictureFile sends one copied file if it is a picture (PNG, JPEG, GIF or BMP).
func sendPictureFile(name string, sensitive bool) {
	fi, err := os.Stat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return // a folder, or something that isn't a file on disk
	}
	if fi.Size() > maxPictureFile {
		log.Printf("copied file %s: too big to be a picture to sync", fi.Name())
		return
	}
	b, err := os.ReadFile(name)
	if err != nil {
		return
	}
	if pic, dib, ok := core.PictureFile(b); ok {
		onImage(pic, dib, sensitive)
	}
}
