//go:build !windows

// A development build for Linux and macOS: the sync engine and the app's window page, without
// the Windows tray, clipboard and notifications. It prints the page's address; the clipboard is
// a file (clipboard.txt, or clipboard.png for a picture, in the data folder), and
// notifications are printed.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"s71desk/core"
)

func main() {
	home, _ := os.UserConfigDir()
	dir := flag.String("data", filepath.Join(home, "S71Hub"), "settings folder")
	flag.Parse()
	cfg, err := core.LoadConfig(*dir)
	if err != nil {
		log.Fatal(err)
	}
	clip := filepath.Join(*dir, "clipboard.txt")
	app := core.NewApp(cfg, version)
	app.P = core.Platform{
		SetClipboard: func(t string) error { return os.WriteFile(clip, []byte(t), 0o600) },
		SetClipboardImage: func(png, dib []byte) error {
			return os.WriteFile(filepath.Join(*dir, "clipboard.png"), png, 0o600)
		},
		Notify:  func(n core.Note) { fmt.Printf("NOTIFY %q %q copy=%q signin=%q\n", n.Title, n.Body, n.CopyID, n.Signin) },
		Status:  func(s string) { fmt.Println("STATUS", s) },
		OpenURL: func(u string) { fmt.Println("OPEN", u) },
	}
	app.Start()
	ui, err := core.StartUI(app)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("UI", ui.URL())
	// "Copying" on this machine: write the text to copy.txt in the data folder.
	in := filepath.Join(*dir, "copy.txt")
	inImg := filepath.Join(*dir, "copy.png") // a copied picture
	for {
		time.Sleep(300 * time.Millisecond)
		if b, err := os.ReadFile(inImg); err == nil {
			os.Remove(inImg)
			app.OnLocalImage(b, nil, false)
		}
		if b, err := os.ReadFile(in); err == nil {
			os.Remove(in)
			app.OnLocalCopy(string(b), false)
		}
	}
}
