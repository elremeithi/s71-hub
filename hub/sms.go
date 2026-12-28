package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const smsVersion = "raidpilot-sms-v1"
const smsLimit = 64 << 20

type smsMessage struct {
	Phone   string `json:"phone"`
	Label   string `json:"label"`
	Address string `json:"address"`
	Date    int64  `json:"date"`
	Sent    bool   `json:"sent"`
	Body    string `json:"body"`
}
type smsBatch struct {
	Format   string       `json:"format"`
	Messages []smsMessage `json:"messages"`
}

// Each successful batch is an immutable segment. A failed write cannot
// partially restore an archive or advance the cursor seen by a phone.
type smsArchive struct {
	mu      sync.Mutex
	dir     string
	rows    []smsMessage
	seen    map[[32]byte]bool
	size    int
	changed chan struct{}
}

func smsKey(m smsMessage) [32]byte {
	m.Label = "" // changing the display name should not duplicate a phone's history
	return sha256.Sum256(mustJSON(m))
}

func (a *smsArchive) load() error {
	if a.seen != nil {
		return nil
	}
	if err := os.MkdirAll(a.dir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return err
	}
	var rows []smsMessage
	seen := make(map[[32]byte]bool)
	size := 0
	for _, f := range entries {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(a.dir, f.Name()))
		if err != nil {
			return err
		}
		var part []smsMessage
		if err = json.Unmarshal(b, &part); err != nil {
			return err
		}
		for _, m := range part {
			seen[smsKey(m)] = true
			size += len(mustJSON(m)) + 1
		}
		rows = append(rows, part...)
	}
	a.rows, a.seen, a.size, a.changed = rows, seen, size, make(chan struct{})
	return nil
}

func (a *smsArchive) merge(w http.ResponseWriter, r *http.Request, restore bool) {
	limit := int64(2 << 20)
	if restore {
		limit = smsLimit
	}
	// Do not silently turn a damaged sent record into an incoming text.
	var batch struct {
		Format   string `json:"format"`
		Messages []struct {
			Phone   string  `json:"phone"`
			Label   string  `json:"label"`
			Address string  `json:"address"`
			Date    int64   `json:"date"`
			Sent    *bool   `json:"sent"`
			Body    *string `json:"body"`
		} `json:"messages"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	if d.Decode(&batch) != nil || d.Decode(new(any)) != io.EOF || batch.Format != smsVersion || batch.Messages == nil || (!restore && len(batch.Messages) > 250) {
		jsonErr(w, 400, errors.New("invalid or oversized SMS Sync file or batch"))
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.load() != nil {
		jsonErr(w, 500, errors.New("cannot open SMS archive"))
		return
	}
	keys := make(map[[32]byte]bool)
	var fresh []smsMessage
	size := a.size
	for _, input := range batch.Messages {
		if input.Body == nil || input.Sent == nil {
			jsonErr(w, 400, errors.New("missing SMS body or direction"))
			return
		}
		m := smsMessage{input.Phone, input.Label, input.Address, input.Date, *input.Sent, *input.Body}
		if strings.TrimSpace(m.Phone) == "" || len(m.Phone) > 100 || len(m.Label) > 200 || strings.TrimSpace(m.Address) == "" || len(m.Address) > 512 || m.Date <= 0 || m.Date > 253402300799999 || len(m.Body) > 256<<10 {
			jsonErr(w, 400, errors.New("invalid SMS record"))
			return
		}
		k := smsKey(m)
		if a.seen[k] || keys[k] {
			continue
		}
		keys[k] = true
		fresh = append(fresh, m)
		size += len(mustJSON(m)) + 1
	}
	if size+1024 > smsLimit || len(a.rows)+len(fresh) > 200000 {
		jsonErr(w, 413, errors.New("SMS archive limit reached"))
		return
	}
	if len(fresh) > 0 {
		file := filepath.Join(a.dir, fmt.Sprintf("%012d.json", len(a.rows)))
		if writeFileAtomic(file, mustJSON(fresh), 0600) != nil {
			jsonErr(w, 500, errors.New("cannot save SMS archive"))
			return
		}
		for k := range keys {
			a.seen[k] = true
		}
		a.size = size
		a.rows = append(a.rows, fresh...)
		close(a.changed)
		a.changed = make(chan struct{})
	}
	writeJSON(w, 200, map[string]any{"added": len(fresh)})
}

func (h *Hub) smsRoutes(mux *http.ServeMux) {
	a := &smsArchive{dir: filepath.Join(h.cfg.ConfigDir, "sms", "messages")}
	const push = "POST /api/sms/sync"
	for _, pattern := range []string{push, "GET /api/sms", "GET /api/sms/backup", "POST /api/sms/restore"} {
		handler := func(w http.ResponseWriter, r *http.Request, s *Session) {
			w.Header().Set("Cache-Control", "no-store")
			if h.main != nil || s.Person != "" || !h.serviceOn("sms") || s.App != (pattern == push) || s.App && s.Kind != "android" {
				jsonErr(w, 403, errors.New("SMS Sync unavailable"))
				return
			}
			if r.Method == "POST" {
				a.merge(w, r, pattern != push)
				return
			}
			a.mu.Lock()
			if a.load() != nil {
				a.mu.Unlock()
				jsonErr(w, 500, errors.New("cannot open SMS archive"))
				return
			}
			rows, changed := a.rows, a.changed
			a.mu.Unlock()
			if pattern == "GET /api/sms/backup" {
				w.Header().Set("Content-Disposition", `attachment; filename="raidpilot-sms.json"`)
				if rows == nil {
					rows = []smsMessage{}
				}
				writeJSON(w, 200, smsBatch{smsVersion, rows})
				return
			}
			at, _ := strconv.Atoi(r.URL.Query().Get("after"))
			if at < 0 || at > len(rows) {
				at = 0
			}
			if at == len(rows) && r.URL.Query().Get("wait") == "1" {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(20 * time.Second):
				case <-changed:
				}
				if h.auth.Quiet(r) == nil || !h.serviceOn("sms") {
					jsonErr(w, 403, errors.New("please reopen SMS Sync"))
					return
				}
				a.mu.Lock()
				rows = a.rows
				a.mu.Unlock()
			}
			end := min(len(rows), at+500)
			writeJSON(w, 200, map[string]any{"messages": rows[at:end], "start": at, "next": end, "total": len(rows)})
		}
		if pattern == "GET /api/sms" {
			// Live polling must not keep an idle sign-in alive, or teach the hub false active hours.
			mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					jsonErr(w, 403, errors.New("open SMS Sync in the hub"))
					return
				}
				s := h.auth.Quiet(r)
				if s == nil {
					jsonErr(w, 401, errors.New("not signed in"))
					return
				}
				handler(w, r, s)
			})
		} else {
			mux.HandleFunc(pattern, h.api(handler))
		}
	}
}
