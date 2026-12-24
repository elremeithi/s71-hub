package main

// Unraid's own logs (syslog, docker.log, dmesg, nginx, libvirt …), next to the hub's. Read from
// /unraid-logs when the container template maps Unraid's /var/log there (read-only; quickest,
// works without the API), otherwise through the Unraid API (UNRAID_URL / UNRAID_API_KEY).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type UnraidLogFile struct {
	Path     string    `json:"path"`
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

func unraidLogsDir() string { return env("HUB_UNRAID_LOGS", "/unraid-logs") }

// unraidLogSource says where Unraid's logs come from: "mount", "api" or "" (neither set up).
func (h *Hub) unraidLogSource() string {
	if st, err := os.Stat(unraidLogsDir()); err == nil && st.IsDir() {
		if ents, err := os.ReadDir(unraidLogsDir()); err == nil && len(ents) > 0 {
			return "mount"
		}
	}
	if h.guard != nil && h.guard.url != "" && h.guard.key != "" {
		return "api"
	}
	return ""
}

// skipLog leaves out what isn't text (login records, journals, compressed rotations).
func skipLog(name string) bool {
	n := strings.ToLower(name)
	for _, s := range []string{"wtmp", "btmp", "lastlog", "faillog", ".gz", ".xz", ".zst", ".bz2", ".zip", ".journal", ".db", ".sqlite", ".pid", ".sock", ".lock"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

func (h *Hub) unraidLogFiles(ctx context.Context) ([]UnraidLogFile, string, error) {
	switch src := h.unraidLogSource(); src {
	case "mount":
		root := unraidLogsDir()
		var out []UnraidLogFile
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			if d.IsDir() {
				if strings.Count(rel, string(filepath.Separator)) >= 2 || (rel != "." && strings.HasPrefix(d.Name(), ".")) {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || skipLog(d.Name()) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			out = append(out, UnraidLogFile{Path: "/var/log/" + filepath.ToSlash(rel), Name: filepath.ToSlash(rel), Size: info.Size(), Modified: info.ModTime()})
			return nil
		})
		sortUnraidLogs(out)
		return out, src, nil
	case "api":
		var res struct {
			LogFiles []struct {
				Name, Path string
				Size       int64
				ModifiedAt time.Time
			} `json:"logFiles"`
		}
		if err := h.unraidGQL(ctx, `query { logFiles { name path size modifiedAt } }`, nil, &res); err != nil {
			return nil, src, err
		}
		var out []UnraidLogFile
		for _, f := range res.LogFiles {
			if skipLog(f.Name) {
				continue
			}
			out = append(out, UnraidLogFile{Path: f.Path, Name: strings.TrimPrefix(f.Path, "/var/log/"), Size: f.Size, Modified: f.ModifiedAt})
		}
		sortUnraidLogs(out)
		return out, src, nil
	}
	return nil, "", errors.New("Unraid's logs aren't set up: map Unraid's /var/log to /unraid-logs (read-only) in the container settings, or set UNRAID_URL and UNRAID_API_KEY")
}

// syslog first, then the usual suspects, then the rest by name.
func sortUnraidLogs(fs []UnraidLogFile) {
	rank := func(n string) int {
		for i, s := range []string{"syslog", "docker.log", "dmesg", "libvirt/libvirtd.log", "nginx/error.log", "graphql-api.log", "unraid-api"} {
			if n == s || strings.HasPrefix(n, s) {
				return i
			}
		}
		return 99
	}
	slices.SortFunc(fs, func(a, b UnraidLogFile) int {
		if ra, rb := rank(a.Name), rank(b.Name); ra != rb {
			return ra - rb
		}
		return strings.Compare(a.Name, b.Name)
	})
}

// unraidLogTail returns the last n lines of one of Unraid's log files (secrets masked).
func (h *Hub) unraidLogTail(ctx context.Context, path string, n int) ([]string, error) {
	n = min(max(n, 1), 20000)
	files, src, err := h.unraidLogFiles(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(files, func(f UnraidLogFile) bool { return f.Path == path }) {
		return nil, errors.New("not one of Unraid's log files")
	}
	var lines []string
	if src == "mount" {
		root, _ := filepath.EvalSymlinks(unraidLogsDir())
		p, err := filepath.EvalSymlinks(filepath.Join(unraidLogsDir(), filepath.FromSlash(strings.TrimPrefix(path, "/var/log/"))))
		if err != nil || (p != root && !strings.HasPrefix(p, root+string(filepath.Separator))) {
			return nil, errors.New("not one of Unraid's log files")
		}
		lines = tailLines(readTail(p, int64(n)*400+64<<10), n)
	} else {
		var res struct {
			LogFile struct{ Content string } `json:"logFile"`
		}
		if err := h.unraidGQL(ctx, `query($path: String!, $lines: Int) { logFile(path: $path, lines: $lines) { content } }`,
			map[string]any{"path": path, "lines": n}, &res); err != nil {
			return nil, err
		}
		lines = strings.Split(strings.TrimRight(res.LogFile.Content, "\n"), "\n")
	}
	for i := range lines {
		lines[i] = L.Redact(lines[i])
	}
	return lines, nil
}

// Syslog-style time stamps: "Dec 21 21:19:59 Tower kernel: …", or ISO times at the start.
var (
	reSyslog = regexp.MustCompile(`^([A-Z][a-z]{2} [ \d]\d \d\d:\d\d:\d\d) (\S+) ([^:\[]+)(\[\d+\])?: ?(.*)$`)
	reISO    = regexp.MustCompile(`^\[?(\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:?\d\d)?)\]?\s*(.*)$`)
)

// parseUnraidLine turns a log line into an entry for the combined timeline. The time is zero
// when the line has none (a continuation line); the page then keeps it with the line before.
func parseUnraidLine(file, s string, now time.Time) LogEntry {
	e := LogEntry{Src: "unraid:" + file, Msg: s}
	if m := reSyslog.FindStringSubmatch(s); m != nil {
		if t, err := time.ParseInLocation("Jan _2 15:04:05", m[1], time.Local); err == nil {
			t = t.AddDate(now.Year(), 0, 0)
			if t.After(now.Add(24 * time.Hour)) { // December's lines read in January
				t = t.AddDate(-1, 0, 0)
			}
			e.T = t
			e.Msg = strings.TrimSpace(m[3]) + ": " + m[5]
		}
	} else if m := reISO.FindStringSubmatch(s); m != nil {
		for _, shape := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05"} {
			if t, err := time.ParseInLocation(shape, m[1], time.Local); err == nil {
				e.T, e.Msg = t, m[4]
				break
			}
		}
	}
	e.Lvl = guessLevel(e.Msg)
	return e
}

// unraidGQL runs one query against the Unraid API and decodes its data into out.
func (h *Hub) unraidGQL(ctx context.Context, query string, vars map[string]any, out any) error {
	g := h.guard
	if g == nil || g.url == "" || g.key == "" {
		return errors.New("set UNRAID_URL and UNRAID_API_KEY in the container settings so the hub can reach the Unraid API")
	}
	return h.unraidWith(ctx, g.unraidKeyFor(query), query, vars, out)
}

// unraidWith is unraidGQL with the given key.
func (h *Hub) unraidWith(ctx context.Context, key, query string, vars map[string]any, out any) error {
	g := h.guard
	body, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", key)
	res, err := unraidHTTP.Do(req)
	if err != nil {
		L.Once("unraid-api-down", 5*time.Minute, "unraid-api", "error", "cannot reach the Unraid API at %s: %v", g.url, err)
		return errors.New("cannot reach the Unraid API")
	}
	defer res.Body.Close()
	var env struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&env); err != nil {
		L.Once("unraid-api-http", 5*time.Minute, "unraid-api", "error", "the Unraid API answered HTTP %d (not GraphQL)", res.StatusCode)
		return fmt.Errorf("the Unraid API answered HTTP %d", res.StatusCode)
	}
	if len(env.Errors) > 0 && (len(env.Data) == 0 || string(env.Data) == "null") {
		L.Once("unraid-api-err:"+env.Errors[0].Message, 5*time.Minute, "unraid-api", "warn", "the Unraid API said: %s", env.Errors[0].Message)
		return errors.New("Unraid API: " + env.Errors[0].Message)
	}
	return json.Unmarshal(env.Data, out)
}

var unraidHTTP = &http.Client{Timeout: 90 * time.Second}
