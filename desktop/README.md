# RaidPilot for Windows

A tray app that signs in to your RaidPilot. The tray popup fits a 468 × 832 portrait layout to the monitor work area. Sign in with the hub address. Check **Enable folder sync** to request clipboard and folder access in one sign-in.

**Folders** links dedicated local data folders with named folders under your RaidPilot account. Both directions run every five minutes or on demand. Removing a pair leaves the files intact. Deletes do not propagate. A file missing on one side is copied back. Concurrent edits preserve both versions. Earlier Windows copies are kept in .raidpilot-history. Dot folders and links are skipped. Use an NTFS data folder and avoid system and startup directories.

Sign out from the PC or revoke the Windows session in RaidPilot Settings to revoke both grants. Folder access can also be revoked on its own.

- **Sending:** copy text, or take a picture with PrintScreen or the Snipping Tool, or use "Copy image", and it goes to your other devices (the RaidPilot phone app, other PCs, and the hub's Clipboard page). Ctrl+C on one picture file in File Explorer (PNG, JPEG, GIF or BMP) sends that picture. Other files are not sent, and a copy of two or more files or pictures is ignored as a whole: at most one picture is synced at a time.
- **Receiving:** text and pictures copied on your phone go on this PC's clipboard, ready to paste.
- **The pop-up:** the app is a pop-up by the tray, like Windows' own flyouts: a click on the tray icon opens and closes it, and it closes by itself when you click anywhere else or press Esc. It doesn't use Windows notifications.
- **One-time codes:** a code from your phone goes on the clipboard at once, ready to paste, and the pop-up opens with the code in large type (with **Copy again**). It opens without taking the keyboard from where you're typing.
- **What opens it:** codes open the pop-up; text and pictures go quietly onto the clipboard and into the history. In Settings each kind has its own switch (codes, text, pictures), with **Show all** and **Hide all**. With the code switch off, codes are still copied, quietly.
- **History:** click the tray icon to see everything synced, by day, with search, Copy and (for pictures) Save. It is kept on this PC for 30 days, sealed for your Windows user; codes and pictures leave when they expire on the hub. It can be turned off in Settings.
- **Sign-in requests:** when a new browser asks to sign in to your hub, the pop-up opens and says which device it is and from where. If it isn't you, **Turn down** ends it at once. If it is you, approve it on your phone or on a page of the hub, with the number on the new screen: the app itself can't approve, so a stolen PC sign-in lets nobody in. The pop-up closes by itself when the request is answered elsewhere. It has its own switch in Settings; with it off, a waiting request still shows when you open the pop-up.
- **Password managers:** text they copy is never sent. They mark it as private for clipboard tools, and the app respects that.
- **Sign-in:** the app has its own sign-in to the hub, sealed for your Windows user (DPAPI). You can sign it out at any time under the hub's Settings, and it stops at once.
- **Tray menu** (right-click): Open RaidPilot, Open the hub in the browser, Pause sending copies, Quit. It can start with Windows.

The window uses the Microsoft Edge WebView2 Runtime, which is part of Windows 11 and most Windows 10 PCs. Without it, the same page opens in your browser.

## Build

```bash
go install github.com/tc-hib/go-winres@latest   # only when the icon or version changes
go-winres make --in winres/winres.json --arch amd64,arm64
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o S71Hub.exe .
```

The hub's container image builds this app too and offers it on the Clipboard page.

`go run .` on Linux or macOS runs a test build with the same sync engine and window page, without the Windows tray. In that build the clipboard is `clipboard.txt` and `copy.txt` in the data folder (`clipboard.png` and `copy.png` for pictures).

## Files

| File | What it does |
|---|---|
| `core/` | Settings, the hub connection, sync rules and the window page. Plain Go, tested on any system. |
| `clipboard_windows.go` | Watches the clipboard (`AddClipboardFormatListener`) and writes to it: text, and pictures as PNG and bitmap (DIB). |
| `popup_windows.go` | The pop-up by the tray: no title bar or taskbar button, placed by the taskbar, closes on a click elsewhere. |
| `registry_windows.go` | The app's name, the `s71hub:` link handler, and start with Windows. All in `HKEY_CURRENT_USER`. |
