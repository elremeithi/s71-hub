package main

import (
	"bytes"
	"os/exec"
	"testing"
)

// The versions the hub shows must match the apps' sources: run scripts/versions.sh after a change.
func TestVersionsCurrent(t *testing.T) {
	cmd := exec.Command("sh", "scripts/versions.sh")
	cmd.Dir = ".."
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("versions.sh: %v", err)
	}
	if !bytes.Equal(bytes.TrimSpace(out), bytes.TrimSpace(versionsJSON)) {
		t.Fatalf("hub/versions.json is out of date: run  sh scripts/versions.sh > hub/versions.json\n%s", out)
	}
	for _, id := range []string{"raidpilot", "shelf", "syncking", "fastdav", "flowchat"} {
		if appVersions[id] == "" {
			t.Errorf("no version for %s", id)
		}
	}
}
