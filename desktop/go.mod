module s71desk

go 1.26.0

require (
	raidpilot/transfer v0.0.0
	fyne.io/systray v1.12.2
	github.com/jchv/go-webview2 v0.0.0-20260205173254-56598839c808
	golang.org/x/sys v0.51.0
)

require (
	github.com/godbus/dbus/v5 v5.1.0 // indirect
	github.com/jchv/go-winloader v0.0.0-20250406163304-c1995be93bd1 // indirect
)

replace raidpilot/transfer => ../apps/shelf/transfer
