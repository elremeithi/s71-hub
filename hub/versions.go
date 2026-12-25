package main

import (
	_ "embed"
	"encoding/json"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// versions.json is written from each app's own source by scripts/versions.sh (a test keeps it current).
//
//go:embed versions.json
var versionsJSON []byte

var appVersions = func() map[string]string {
	m := map[string]string{}
	_ = json.Unmarshal(versionsJSON, &m)
	return m
}()

var nodeVersion = sync.OnceValue(func() string {
	b, err := exec.Command("node", "--version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(string(b)), "v")
})

// versionList is what the Settings page shows besides each app: the hub's own parts and what they run on.
func (h *Hub) versionList() []map[string]string {
	out := []map[string]string{
		{"name": "RaidPilot", "version": hubVersion(), "note": "Sign-in, Dashboard, Clipboard, Backup & restore, Firewall, Public page, Logs, panic button"},
		{"name": "RaidPilot for Windows", "version": version, "note": "The tray app on the Clipboard page"},
		{"name": "DialDeck", "version": appVersions["dialdeck"], "note": "Sync and the screenshot worker"},
		{"name": "Assistant engine (llama.cpp)", "version": appVersions["llama.cpp"]},
		{"name": "Go", "version": strings.TrimPrefix(runtime.Version(), "go")},
	}
	if v := nodeVersion(); v != "" {
		out = append(out, map[string]string{"name": "Node.js", "version": v, "note": "Runs Dashboard, Flowchat and the screenshot worker"})
	}
	return out
}

// hubVersion is the version and, in a published image, the build it came from, so you can see
// whether an update has arrived.
func hubVersion() string {
	if build == "" {
		return version
	}
	return version + " build " + build
}

// appVersion is an app's version for the Apps list.
func appVersion(id string) string {
	if id == "arrdeck" {
		return arrDeckVersion
	}
	if id == calendarsApp {
		return appVersions["radicale"]
	}
	if id == syncServer {
		return appVersions["syncking"]
	}
	return appVersions[id]
}
