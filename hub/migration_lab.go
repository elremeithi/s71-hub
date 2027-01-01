package main

// The Nextcloud migrator runs inside RaidPilot's Docker image, never as a
// separate service. This rollout deliberately enables only fixed synthetic
// preview/review/verification, with no live endpoint or destination inputs.
import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

const migrationWorker = "/opt/s71/migration/docker_worker.py"

var migrationHex = regexp.MustCompile("^[a-f0-9]{64}$")
var migrationSuffix = regexp.MustCompile("^ \\(import-[a-f0-9]{12}\\)$")

type migrationLabRequest struct {
	Action   string `json:"action,omitempty"`
	Confirm  string `json:"confirm,omitempty"`
	ID       string `json:"id,omitempty"`
	Decision string `json:"decision,omitempty"`
	Suffix   string `json:"suffix,omitempty"`
}
type migrationLabConflict struct {
	ID       string  `json:"id"`
	Incoming int64   `json:"incoming_bytes"`
	Existing int64   `json:"existing_bytes"`
	Suffix   *string `json:"suggested_suffix"`
	Decision string  `json:"decision"`
}
type migrationLabView struct {
	Preview   string                 `json:"preview_token"`
	Files     int                    `json:"files"`
	NewBytes  int64                  `json:"new_bytes"`
	Identical int                    `json:"identical"`
	Excluded  map[string]int         `json:"excluded_roots"`
	Conflicts []migrationLabConflict `json:"conflicts"`
}
type migrationLabReply struct {
	OK        bool              `json:"ok"`
	Verified  bool              `json:"verified,omitempty"`
	Copied    int               `json:"copied,omitempty"`
	Identical int               `json:"identical,omitempty"`
	Deferred  int               `json:"deferred,omitempty"`
	View      *migrationLabView `json:"view,omitempty"`
}
type migrationLabProc struct {
	owner  string
	until  time.Time
	cancel context.CancelFunc
	in     io.WriteCloser
	out    chan []byte
	done   chan struct{}
	timer  *time.Timer
}

func startMigrationLab(script, owner string) (*migrationLabProc, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-B", script)
	cmd.Dir = "/dev/shm"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "LANG=C.UTF-8"}
	cmd.Stderr = io.Discard
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	p := &migrationLabProc{owner: owner, until: time.Now().Add(5 * time.Minute), cancel: cancel, in: in, out: make(chan []byte, 1), done: make(chan struct{})}
	go func() {
		scanner := bufio.NewScanner(out)
		scanner.Buffer(make([]byte, 4096), 65536)
		for scanner.Scan() {
			line := append([]byte(nil), scanner.Bytes()...)
			select {
			case p.out <- line:
			case <-ctx.Done():
				return
			}
		}
		close(p.out)
	}()
	go func() { _ = cmd.Wait(); close(p.done) }()
	return p, nil
}
func (p *migrationLabProc) stop() {
	if p.timer != nil {
		p.timer.Stop()
	}
	_ = p.in.Close()
	go func() {
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
		}
		p.cancel()
	}()
}
func (p *migrationLabProc) send(q migrationLabRequest) (migrationLabReply, error) {
	var reply migrationLabReply
	if e := json.NewEncoder(p.in).Encode(q); e != nil {
		return reply, e
	}
	select {
	case line, ok := <-p.out:
		if !ok || json.Unmarshal(line, &reply) != nil {
			return reply, errors.New("invalid migration lab response")
		}
		if reply.OK && (reply.View == nil || !migrationHex.MatchString(reply.View.Preview)) {
			return reply, errors.New("invalid migration lab preview")
		}
		return reply, nil
	case <-p.done:
		return reply, errors.New("migration lab ended")
	case <-time.After(20 * time.Second):
		return reply, errors.New("migration lab timed out")
	}
}
func (h *Hub) migrationRoutes(mux *http.ServeMux, script string) {
	if h.main != nil {
		return
	}
	var mu sync.Mutex
	var active *migrationLabProc
	fail := func(w http.ResponseWriter, status int, msg string) { jsonErr(w, status, errors.New(msg)) }
	endpoint := h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		w.Header().Set("Cache-Control", "private, no-store")
		if h.person != "" || s.App || strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			http.NotFound(w, r)
			return
		}
		site := r.Header.Get("Sec-Fetch-Site")
		post := r.Method == "POST"
		if !isHTTPS(r) || r.Header.Get("X-S71") != "1" || site != "" && site != "same-origin" || r.URL.RawQuery != "" || (post && (r.Header.Get("Origin") != "https://"+r.Host || r.Header.Get("Content-Type") != "application/json")) {
			fail(w, 403, "Same-origin owner HTTPS browser session required")
			return
		}
		action := strings.TrimPrefix(r.URL.Path, "/api/migration/")
		if action == "status" {
			writeJSON(w, 200, map[string]any{"available": true, "live": false, "mode": "synthetic-only", "embedded": true})
			return
		}
		var q migrationLabRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF || q.Action != "" {
			fail(w, 400, "Invalid migration lab request")
			return
		}
		q.Action = action
		switch action {
		case "preview", "reset":
			if q.Confirm != "" || q.ID != "" || q.Decision != "" || q.Suffix != "" {
				fail(w, 400, "Unexpected parameters")
				return
			}
		case "review":
			if !migrationHex.MatchString(q.Confirm) || !migrationHex.MatchString(q.ID) || (q.Decision != "skip" && q.Decision != "defer" && q.Decision != "keep-both") || (q.Decision == "keep-both" && !migrationSuffix.MatchString(q.Suffix)) || (q.Decision != "keep-both" && q.Suffix != "") {
				fail(w, 400, "Invalid conflict review")
				return
			}
		case "verify":
			if !migrationHex.MatchString(q.Confirm) || q.ID != "" || q.Decision != "" || q.Suffix != "" {
				fail(w, 400, "Exact preview confirmation required")
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if active != nil && time.Now().After(active.until) {
			active.stop()
			active = nil
		}
		if active != nil && active.owner != s.ID {
			fail(w, 409, "A different owner session has an active lab")
			return
		}
		if action == "reset" {
			if active != nil {
				active.stop()
				active = nil
			}
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		if action == "preview" {
			if active != nil {
				active.stop()
				active = nil
			}
			var e error
			active, e = startMigrationLab(script, s.ID)
			if e != nil {
				fail(w, 503, "Embedded migration lab unavailable")
				return
			}
			p := active
			p.timer = time.AfterFunc(5*time.Minute, func() {
				mu.Lock()
				defer mu.Unlock()
				if active == p {
					p.stop()
					active = nil
				}
			})
		}
		if active == nil {
			fail(w, 409, "Start a new synthetic preview")
			return
		}
		reply, e := active.send(q)
		if e != nil {
			active.stop()
			active = nil
			fail(w, 503, "Synthetic migration lab stopped")
			return
		}
		if !reply.OK {
			fail(w, 409, "Review required, stale preview or safety gate blocked the operation")
			return
		}
		writeJSON(w, 200, reply)
	})
	mux.HandleFunc("GET /api/migration/status", endpoint)
	for _, action := range []string{"preview", "review", "verify", "reset"} {
		mux.HandleFunc("POST /api/migration/"+action, endpoint)
	}
}
