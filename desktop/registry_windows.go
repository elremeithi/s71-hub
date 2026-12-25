package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// setAutostart starts RaidPilot in the tray when the user signs in to Windows.
func setAutostart(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue("S71Hub"); err != nil && err != registry.ErrNotExist {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue("S71Hub", `"`+exe+`" -tray`)
}

// setupRegistry registers, for this Windows user only:
//   - the app's name and icon for notifications (AppUserModelId\S71Hub)
//   - s71hub: links, which notification buttons open, pointing at this exe.
//
// It runs at every start, so moving the exe keeps working.
func setupRegistry(iconPath string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\AppUserModelId\S71Hub`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	k.SetStringValue("DisplayName", "RaidPilot")
	k.SetStringValue("IconUri", iconPath)
	k.SetStringValue("IconBackgroundColor", "FF202020")
	k.Close()

	k, _, err = registry.CreateKey(registry.CURRENT_USER, `Software\Classes\s71hub`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	k.SetStringValue("", "URL:RaidPilot")
	k.SetStringValue("URL Protocol", "")
	k.Close()
	k, _, err = registry.CreateKey(registry.CURRENT_USER, `Software\Classes\s71hub\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue("", `"`+filepath.Clean(exe)+`" "%1"`)
}
