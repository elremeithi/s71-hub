package main

// RaidPilot updates itself through Unraid's existing template and API. Only
// a public build status request goes to GitHub. The NAS keys stay on Unraid.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const hubBuildRuns = "https://api.github.com/repos/elremeithi/s71-hub/actions/workflows/build.yml/runs?branch=main&per_page=1"
const hubLatestImage = "ghcr.io/elremeithi/s71-hub:latest"

type imageUpdateState struct {
	On        bool      `json:"on"`
	Target    int       `json:"target,omitempty"`
	Attempts  int       `json:"attempts,omitempty"`
	Attempted time.Time `json:"attempted,omitzero"`
}

// Only the newest run matters. Don't fall back to an older success while a
// later push is still building, was cancelled or failed.
func latestHubBuild(ctx context.Context, endpoint string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "RaidPilot")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GitHub returned HTTP %d", resp.StatusCode)
	}
	var data struct {
		Runs []struct {
			Number                          int    `json:"run_number"`
			Branch                          string `json:"head_branch"`
			Path, Status, Conclusion, Event string
			Source                          struct {
				Name string `json:"full_name"`
			} `json:"head_repository"`
		} `json:"workflow_runs"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data); err != nil {
		return 0, err
	}
	if len(data.Runs) != 1 {
		return 0, errors.New("expected one RaidPilot build from GitHub")
	}
	r := data.Runs[0]
	if r.Source.Name != "elremeithi/s71-hub" || r.Path != ".github/workflows/build.yml" || r.Branch != "main" ||
		(r.Event != "push" && r.Event != "workflow_dispatch") || r.Number <= 0 {
		return 0, errors.New("unexpected GitHub build source")
	}
	if r.Status != "completed" || r.Conclusion != "success" {
		return 0, nil
	}
	return r.Number, nil
}

// Match the actual running Docker ID, not just a name on another server.
// Unraid prefixes its Docker IDs, and Docker may use the short ID as hostname.
func (h *Hub) hubUpdateID(ctx context.Context, self string) (string, error) {
	if (len(self) != 12 && len(self) != 64) || strings.Trim(self, "0123456789abcdef") != "" {
		return "", errors.New("cannot identify this container's Docker ID")
	}
	var result struct {
		Docker struct {
			Containers []struct {
				ID, Image, State, TemplatePath string
				Names                          []string
			}
		}
	}
	err := h.unraidGQL(ctx, `query { docker { containers { id names image state templatePath } } }`, nil, &result)
	if err != nil {
		return "", err
	}
	for _, c := range result.Docker.Containers {
		id := c.ID[strings.LastIndex(c.ID, ":")+1:]
		if len(id) != 64 || !strings.HasPrefix(id, self) || len(c.Names) == 0 || strings.TrimPrefix(c.Names[0], "/") != "S71-Hub" {
			continue
		}
		if c.Image != hubLatestImage || c.TemplatePath == "" || !strings.EqualFold(c.State, "running") {
			return "", errors.New("S71-Hub must be running from its Unraid template with " + hubLatestImage)
		}
		return c.ID, nil
	}
	return "", errors.New("Unraid could not match this running S71-Hub container")
}

func (h *Hub) imageUpdateReady() bool {
	return (h.panic == nil || !h.panic.Locked()) && (h.backups == nil || !h.backups.busy())
}

func (h *Hub) checkImageUpdate(ctx context.Context, endpoint, self string, current int) error {
	if current <= 0 || !h.store.Get().ImageUpdate.On || !h.imageUpdateReady() {
		return nil
	}
	next, err := latestHubBuild(ctx, endpoint)
	if err != nil {
		return err
	}
	if next <= current {
		if next == current {
			L.Once("hub-image-current", 6*time.Hour, "hub", "info", "automatic Unraid check: build %d is current", current)
		}
		return nil
	}
	state := h.store.Get().ImageUpdate
	if !state.On || (state.Target == next && (state.Attempts >= 3 || time.Since(state.Attempted) < 30*time.Minute)) {
		return nil
	}
	id, err := h.hubUpdateID(ctx, self)
	if err != nil {
		return err
	}
	if !h.imageUpdateReady() {
		return nil
	}
	// Unraid can disconnect the caller as it replaces this container. Record
	// the attempt first so a failed pull cannot cause a restart loop.
	skipped := errors.New("update paused")
	err = h.store.Update(func(s *State) error {
		if s.ImageUpdate != state || s.Panic.Active {
			return skipped
		}
		if state.Target != next {
			state.Target = next
			state.Attempts = 0
		}
		state.Attempts++
		state.Attempted = time.Now().UTC()
		s.ImageUpdate = state
		return nil
	})
	if err == skipped {
		return nil
	}
	if err != nil {
		return err
	}
	L.Infof("hub", "asking Unraid to update S71-Hub from build %d to %d (attempt %d)", current, next, state.Attempts)
	var result struct {
		Docker struct{ UpdateContainer struct{ ID string } }
	}
	err = h.unraidGQL(ctx, `mutation DockerUpdate($id: PrefixedID!) { docker { updateContainer(id: $id) { id } } }`, map[string]any{"id": id}, &result)
	if err == nil && result.Docker.UpdateContainer.ID == "" {
		return errors.New("Unraid did not confirm the update")
	}
	return err
}

func (h *Hub) watchImageUpdates(ctx context.Context) {
	current, err := strconv.Atoi(build)
	if err != nil || current <= 0 || envBool("RAIDPILOT_DEMO", false) {
		return
	}
	// One worker serializes checks. Give the hub time to start after a restart.
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if err := h.checkImageUpdate(ctx, hubBuildRuns, h.panic.selfID, current); err != nil {
				L.Once("hub-image-update", 15*time.Minute, "hub", "warn", "automatic Unraid update: %v", err)
			}
			timer.Reset(3 * time.Minute)
		}
	}
}

func (h *Hub) imageUpdateSetting(w http.ResponseWriter, r *http.Request) {
	current, _ := strconv.Atoi(build)
	if r.Method == http.MethodPut {
		var input struct {
			On *bool `json:"on"`
		}
		if readJSON(r, &input) != nil || input.On == nil {
			jsonErr(w, 400, errors.New("choose on or off"))
			return
		}
		if *input.On {
			if current <= 0 || h.panic == nil || envBool("RAIDPILOT_DEMO", false) {
				jsonErr(w, 409, errors.New("use the published RaidPilot Docker image"))
				return
			}
			if _, err := h.hubUpdateID(r.Context(), h.panic.selfID); err != nil {
				jsonErr(w, 409, err)
				return
			}
		}
		if err := h.store.Update(func(s *State) error {
			if *input.On != s.ImageUpdate.On {
				s.ImageUpdate = imageUpdateState{On: *input.On}
			}
			return nil
		}); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.Infof("hub", "automatic Unraid updates for S71-Hub enabled: %t", *input.On)
	}
	state := h.store.Get().ImageUpdate
	writeJSON(w, 200, map[string]any{"on": state.On, "build": current, "target": state.Target, "attempts": state.Attempts})
}
