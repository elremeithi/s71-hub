package main

// The Unraid host's md driver publishes array-only status in /proc/mdstat.
// Parse only the small allowlist below; never expose raw text, disk serials,
// paths, device configuration, or files. No ioctl or command is executed.
import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type HostArrayOperation struct {
	Kind           string   `json:"kind"`
	Disks          []string `json:"disks"`
	Paused         bool     `json:"paused"`
	Progress       *float64 `json:"progress"`
	Speed          float64  `json:"speed,omitempty"`
	ETA            float64  `json:"eta,omitempty"`
	Correcting     bool     `json:"correcting"`
	position, size uint64
	signature      string
	at             time.Time
}

var hostArrayAction = regexp.MustCompile(`^(recon|check|clear)(?:[ ]+([dpq0-9 ]+))?$`)
var hostDataTarget = regexp.MustCompile(`^d([1-9][0-9]{0,2})$`)

func readHostArray(root string, prior *HostArrayOperation, now time.Time) (*HostArrayOperation, bool) {
	f, err := os.Open(filepath.Join(root, "mdstat"))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	return parseHostArray(io.LimitReader(f, 1<<20), prior, now)
}

func parseHostArray(r io.Reader, prior *HostArrayOperation, now time.Time) (*HostArrayOperation, bool) {
	scanner := bufio.NewScanner(r)
	v := map[string]string{}
	for scanner.Scan() {
		k, value, ok := strings.Cut(scanner.Text(), "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "mdResync", "mdResyncPos", "mdResyncSize", "mdResyncAction", "mdResyncCorr":
			v[strings.TrimSpace(k)] = strings.TrimSpace(value)
		}
	}
	if scanner.Err() != nil {
		return nil, false
	}
	active, err := strconv.ParseUint(v["mdResync"], 10, 64)
	if err != nil {
		return nil, false
	}
	pos, pe := strconv.ParseUint(v["mdResyncPos"], 10, 64)
	size, se := strconv.ParseUint(v["mdResyncSize"], 10, 64)
	action := strings.Join(strings.Fields(strings.ToLower(v["mdResyncAction"])), " ")
	match := hostArrayAction.FindStringSubmatch(action)
	incomplete := pe == nil && se == nil && size > 0 && pos > 0 && pos < size
	if active == 0 && !(incomplete && len(match) > 0) {
		return nil, true
	}
	op := &HostArrayOperation{Kind: "array-operation", Disks: []string{}, Paused: active == 0, at: now, position: pos, size: size, signature: action}
	if len(match) > 0 {
		hasParity := false
		seen := map[string]bool{}
		for _, target := range strings.Fields(match[2]) {
			if target == "p" || target == "q" {
				hasParity = true
			}
			if d := hostDataTarget.FindStringSubmatch(target); len(d) > 0 && !seen[d[1]] {
				seen[d[1]] = true
				op.Disks = append(op.Disks, "disk"+d[1])
			}
		}
		switch match[1] {
		case "recon":
			op.Kind = "reconstruct"
			if len(op.Disks) > 0 && hasParity {
				op.Kind = "rebuild-sync"
			} else if len(op.Disks) > 0 {
				op.Kind = "rebuild"
			} else if hasParity {
				op.Kind = "parity-sync"
			}
		case "check":
			op.Kind = "parity-check"
			op.Correcting = v["mdResyncCorr"] == "1"
		case "clear":
			op.Kind = "clear"
		}
	}
	if pe == nil && se == nil && size > 0 && pos <= size {
		p := 100 * float64(pos) / float64(size)
		op.Progress = &p
		if prior != nil && !prior.Paused && !op.Paused && prior.signature == op.signature && prior.size == size && pos > prior.position {
			elapsed := now.Sub(prior.at).Seconds()
			if elapsed >= 1 && elapsed <= 120 {
				op.Speed = float64(pos-prior.position) * 1024 / elapsed
				op.ETA = float64(size-pos) * 1024 / op.Speed
			}
		}
	}
	return op, true
}
