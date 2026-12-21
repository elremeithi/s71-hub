package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// setAutostart registers Syncking to start at login using each OS's native
// mechanism (no background helper process needed).
func setAutostart(on bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	registerLinks(exe, home, on)
	switch runtime.GOOS {
	case "linux", "freebsd":
		p := filepath.Join(home, ".config", "autostart", "syncking.desktop")
		if !on {
			return os.Remove(p)
		}
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		return os.WriteFile(p, []byte(fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Syncking\nExec=%q --no-browser\nX-GNOME-Autostart-enabled=true\n", exe)), 0o644)
	case "darwin":
		p := filepath.Join(home, "Library", "LaunchAgents", "app.syncking.agent.plist")
		if !on {
			return os.Remove(p)
		}
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		return os.WriteFile(p, []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>app.syncking.agent</string>
<key>ProgramArguments</key><array><string>%s</string><string>--no-browser</string></array>
<key>RunAtLoad</key><true/>
</dict></plist>
`, exe)), 0o644)
	case "windows":
		key := `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
		if !on {
			return exec.Command("reg", "delete", key, "/v", "Syncking", "/f").Run()
		}
		return exec.Command("reg", "add", key, "/v", "Syncking", "/t", "REG_SZ", "/d", fmt.Sprintf("\"%s\" --no-browser", exe), "/f").Run()
	}
	return fmt.Errorf("autostart not supported on %s", runtime.GOOS)
}

// registerLinks makes syncking:// links open in Syncking (Linux and Windows).
func registerLinks(exe, home string, on bool) {
	switch runtime.GOOS {
	case "linux", "freebsd":
		p := filepath.Join(home, ".local", "share", "applications", "syncking.desktop")
		if !on {
			_ = os.Remove(p)
			return
		}
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Syncking\nComment=Sync files between your devices\nExec=%q %%u\nTerminal=false\nCategories=Network;FileTransfer;\nMimeType=x-scheme-handler/syncking;\n", exe)), 0o644)
		_ = exec.Command("xdg-mime", "default", "syncking.desktop", "x-scheme-handler/syncking").Run()
	case "windows":
		key := `HKCU\Software\Classes\syncking`
		if !on {
			_ = exec.Command("reg", "delete", key, "/f").Run()
			return
		}
		_ = exec.Command("reg", "add", key, "/ve", "/d", "URL:Syncking link", "/f").Run()
		_ = exec.Command("reg", "add", key, "/v", "URL Protocol", "/d", "", "/f").Run()
		_ = exec.Command("reg", "add", key+`\shell\open\command`, "/ve", "/d", fmt.Sprintf("\"%s\" \"%%1\"", exe), "/f").Run()
	}
}
