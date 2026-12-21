package main

// One place for every log: the hub itself, each of its services (sign-in, firewall, backups,
// clipboard, ransomware alert, DialDeck, ArrDeck, the public page, requests) and the output of
// every app it runs. Entries carry a time, a source and a level; secrets are masked before
// anything is kept. They stay in memory for the Logs page and live view, and in
// /config/hub/logs/hub.log (rotated), which also survives restarts and goes into the
// troubleshooting bundle. Unraid's own logs are read alongside (unraidlogs.go).

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type LogEntry struct {
	N   uint64    `json:"n"`
	T   time.Time `json:"t"`
	Src string    `json:"src"`
	Lvl string    `json:"lvl"` // debug | info | warn | error
	Msg string    `json:"msg"`
}

const (
	logRingSize  = 20000
	logFileMax   = 10 << 20 // rotate hub.log at 10 MB
	logFileKeep  = 5        // hub.log, hub.1.log … hub.4.log
	logTimeShape = "2006-01-02T15:04:05.000Z07:00"
)

type Logs struct {
	mu      sync.Mutex
	ring    []LogEntry
	next    uint64
	subs    map[chan LogEntry]struct{}
	dir     string
	f       *os.File
	size    int64
	out     io.Writer // the container's own output (docker logs)
	secrets []string
	once    map[string]time.Time
	debug   atomic.Bool // also keep debug entries (every request): Logs page switch
	partial []byte
}

// L is the hub's log. Package-wide, like the standard logger it replaces.
var L = newLogs(os.Stderr)

func newLogs(out io.Writer) *Logs {
	return &Logs{subs: map[chan LogEntry]struct{}{}, out: out, once: map[string]time.Time{}}
}

// Open keeps the log in dir as well, and loads its tail so the Logs page shows what happened
// before a restart.
func (l *Logs) Open(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, "hub.log")
	old := readTail(path, 4<<20)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	st, _ := f.Stat()
	l.mu.Lock()
	defer l.mu.Unlock()
	var loaded []LogEntry
	for _, line := range strings.Split(string(old), "\n") {
		if e, ok := parseLogLine(line); ok {
			loaded = append(loaded, e)
		}
	}
	if len(loaded) > logRingSize/2 {
		loaded = loaded[len(loaded)-logRingSize/2:]
	}
	// what was logged before Open (start-up) comes after the old file's lines
	early := l.ring
	l.ring = nil
	for _, e := range append(loaded, early...) {
		l.next++
		e.N = l.next
		l.ring = append(l.ring, e)
	}
	l.dir, l.f, l.size = dir, f, st.Size()
	for _, e := range early {
		l.writeFileLocked(e)
	}
	return nil
}

// Secrets registers values that must never appear in a log (passwords, API keys, tokens).
func (l *Logs) Secrets(vals ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, v := range vals {
		if len(v) >= 4 && !slices.Contains(l.secrets, v) {
			l.secrets = append(l.secrets, v)
		}
	}
	// longest first, so a secret that contains another is masked whole
	slices.SortFunc(l.secrets, func(a, b string) int { return len(b) - len(a) })
}

func (l *Logs) Debugf(src, f string, a ...any) { l.Add(src, "debug", fmt.Sprintf(f, a...)) }
func (l *Logs) Infof(src, f string, a ...any)  { l.Add(src, "info", fmt.Sprintf(f, a...)) }
func (l *Logs) Warnf(src, f string, a ...any)  { l.Add(src, "warn", fmt.Sprintf(f, a...)) }
func (l *Logs) Errorf(src, f string, a ...any) { l.Add(src, "error", fmt.Sprintf(f, a...)) }

// Once logs at most one entry per key in each period: for things that repeat (an app that
// doesn't answer, the Unraid API being down) so they don't flood the log.
func (l *Logs) Once(key string, every time.Duration, src, lvl, f string, a ...any) {
	l.mu.Lock()
	t, seen := l.once[key]
	if seen && time.Since(t) < every {
		l.mu.Unlock()
		return
	}
	l.once[key] = time.Now()
	if len(l.once) > 2000 {
		clear(l.once)
	}
	l.mu.Unlock()
	l.Add(src, lvl, fmt.Sprintf(f, a...))
}

func (l *Logs) Add(src, lvl, msg string) {
	if lvl == "debug" && !l.debug.Load() {
		return
	}
	msg = strings.TrimRight(msg, "\r\n")
	l.mu.Lock()
	msg = l.redactLocked(msg)
	l.next++
	e := LogEntry{N: l.next, T: time.Now(), Src: src, Lvl: lvl, Msg: msg}
	l.ring = append(l.ring, e)
	if len(l.ring) > logRingSize {
		l.ring = slices.Clip(l.ring[len(l.ring)-logRingSize:])
	}
	l.writeFileLocked(e)
	if l.out != nil {
		fmt.Fprintf(l.out, "%s %-5s [%s] %s\n", e.T.Format("2006/01/02 15:04:05"), strings.ToUpper(lvl), src, msg)
	}
	for c := range l.subs {
		select {
		case c <- e:
		default: // a slow viewer misses lines rather than slowing the hub
		}
	}
	l.mu.Unlock()
}

func formatLogLine(e LogEntry) string {
	return e.T.Format(logTimeShape) + " " + strings.ToUpper(e.Lvl) + " " + e.Src + " " + strings.ReplaceAll(e.Msg, "\n", "\n    ") + "\n"
}

func parseLogLine(s string) (LogEntry, bool) {
	p := strings.SplitN(s, " ", 4)
	if len(p) < 4 {
		return LogEntry{}, false
	}
	t, err := time.Parse(logTimeShape, p[0])
	if err != nil {
		return LogEntry{}, false
	}
	return LogEntry{T: t, Lvl: strings.ToLower(p[1]), Src: p[2], Msg: p[3]}, true
}

func (l *Logs) writeFileLocked(e LogEntry) {
	if l.f == nil {
		return
	}
	line := formatLogLine(e)
	n, _ := l.f.WriteString(line)
	l.size += int64(n)
	if l.size < logFileMax {
		return
	}
	_ = l.f.Close()
	for i := logFileKeep - 1; i >= 1; i-- {
		from := filepath.Join(l.dir, "hub.log")
		if i > 1 {
			from = filepath.Join(l.dir, fmt.Sprintf("hub.%d.log", i-1))
		}
		_ = os.Rename(from, filepath.Join(l.dir, fmt.Sprintf("hub.%d.log", i)))
	}
	l.f, _ = os.OpenFile(filepath.Join(l.dir, "hub.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY|os.O_TRUNC, 0o600)
	l.size = 0
}

// Files lists the log files on disk, newest last (for the bundle).
func (l *Logs) Files() []string {
	l.mu.Lock()
	dir := l.dir
	l.mu.Unlock()
	if dir == "" {
		return nil
	}
	var out []string
	for i := logFileKeep - 1; i >= 1; i-- {
		out = append(out, filepath.Join(dir, fmt.Sprintf("hub.%d.log", i)))
	}
	return append(out, filepath.Join(dir, "hub.log"))
}

// Write lets the standard logger (log.Printf, used all over the hub) feed this log: each line
// gets its source from its prefix and a level from its words.
func (l *Logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	buf := append(l.partial, p...)
	i := bytes.LastIndexByte(buf, '\n')
	var lines []byte
	if i >= 0 {
		lines, l.partial = buf[:i], append([]byte(nil), buf[i+1:]...)
	} else {
		l.partial = buf
	}
	l.mu.Unlock()
	if lines != nil {
		for _, s := range strings.Split(string(lines), "\n") {
			if s = strings.TrimSpace(s); s != "" {
				src, msg := classify(s)
				l.Add(src, guessLevel(msg), msg)
			}
		}
	}
	return len(p), nil
}

var logPrefixes = []struct{ prefix, src string }{
	{"firewall: ", "firewall"}, {"ransomware alert: ", "guard"}, {"public page: ", "public"},
	{"clipboard", "clipboard"}, {"backup", "backup"}, {"nightly backup", "backup"}, {"restore", "backup"},
	{"removed old backup", "backup"}, {"app signed in", "auth"}, {"failed sign-in", "auth"}, {"saving sessions", "auth"},
}

func classify(s string) (src, msg string) {
	if strings.HasPrefix(s, "[") {
		if i := strings.Index(s, "] "); i > 1 && i < 24 && !strings.ContainsAny(s[1:i], " []") {
			return s[1:i], s[i+2:]
		}
	}
	for _, p := range logPrefixes {
		if strings.HasPrefix(s, p.prefix) {
			return p.src, strings.TrimPrefix(s, p.src+": ")
		}
	}
	return "hub", s
}

var (
	reErrWords  = regexp.MustCompile(`(?i)\b(panic|fatal|error|errors|failed|failure|could not|cannot|can't|unable|refused|denied|exception|crash(ed)?|not answering|no such file|not a directory|invalid|missing|out of memory|no space left)\b`)
	reWarnWords = regexp.MustCompile(`(?i)\b(warn|warning|deprecated|retry|retrying|timeout|timed out|not set|ignoring|slow)\b`)
	reLvlTag    = regexp.MustCompile(`(?i)(^|[\s\[(|])(level=)?(err|error|fatal|crit|critical|warn|warning|info|debug|dbg|trace)([\]):|\s]|$)`)
)

// guessLevel reads a level from a line: an explicit tag (level=warn, [ERROR], WARN:) wins,
// otherwise its words.
func guessLevel(s string) string {
	if m := reLvlTag.FindStringSubmatch(s); m != nil {
		switch strings.ToLower(m[3]) {
		case "err", "error", "fatal", "crit", "critical":
			return "error"
		case "warn", "warning":
			return "warn"
		case "debug", "dbg", "trace":
			return "debug"
		case "info":
			return "info"
		}
	}
	if reErrWords.MatchString(s) {
		return "error"
	}
	if reWarnWords.MatchString(s) {
		return "warn"
	}
	return "info"
}

// Values after words like password, token, key or secret, and bearer tokens, are masked even
// when they aren't registered secrets.
var (
	reSecretKV = regexp.MustCompile(`(?i)\b(pass(word|wd)?|pwd|token|secret|api[_-]?key|apikey|authorization|x-api-key)(["']?\s*[:=]\s*["']?)((?:bearer|basic)\s+)?([^\s"'&,;]{3,})`)
	reBearer   = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	reURLCreds = regexp.MustCompile(`(?i)(https?://)[^/\s:@]+:[^/\s@]+@`)
)

func (l *Logs) redactLocked(s string) string {
	for _, v := range l.secrets {
		if strings.Contains(s, v) {
			s = strings.ReplaceAll(s, v, "•••")
		}
	}
	s = reSecretKV.ReplaceAllString(s, "${1}${3}${4}•••")
	s = reBearer.ReplaceAllString(s, "$1 •••")
	return reURLCreds.ReplaceAllString(s, "$1•••@")
}

// Redact masks secrets in text from elsewhere (Unraid's logs, for the page and the bundle).
func (l *Logs) Redact(s string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.redactLocked(s)
}

type LogQuery struct {
	After uint64   // entries after this number
	Srcs  []string // empty: all
	Min   string   // lowest level shown: debug | info | warn | error
	Text  string   // words that must all appear (case ignored)
	Limit int
}

var lvlRank = map[string]int{"debug": 0, "info": 1, "warn": 2, "error": 3}

func (q LogQuery) match(e LogEntry, words []string) bool {
	if e.N <= q.After || lvlRank[e.Lvl] < lvlRank[q.Min] {
		return false
	}
	if len(q.Srcs) > 0 && !slices.Contains(q.Srcs, e.Src) {
		return false
	}
	if len(words) > 0 {
		low := strings.ToLower(e.Src + " " + e.Msg)
		for _, w := range words {
			if !strings.Contains(low, w) {
				return false
			}
		}
	}
	return true
}

// Find returns the newest entries that match, oldest first.
func (l *Logs) Find(q LogQuery) []LogEntry {
	if q.Limit <= 0 || q.Limit > logRingSize {
		q.Limit = 2000
	}
	words := strings.Fields(strings.ToLower(q.Text))
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []LogEntry{}
	for i := len(l.ring) - 1; i >= 0 && len(out) < q.Limit; i-- {
		if q.match(l.ring[i], words) {
			out = append(out, l.ring[i])
		}
	}
	slices.Reverse(out)
	return out
}

type LogSource struct {
	Src      string    `json:"src"`
	Count    int       `json:"count"`
	Errors   int       `json:"errors"`
	Warnings int       `json:"warnings"`
	Last     time.Time `json:"last"`
}

// Sources counts what each source logged in the last day.
func (l *Logs) Sources() []LogSource {
	l.mu.Lock()
	defer l.mu.Unlock()
	day := time.Now().Add(-24 * time.Hour)
	m := map[string]*LogSource{}
	for _, e := range l.ring {
		s := m[e.Src]
		if s == nil {
			s = &LogSource{Src: e.Src}
			m[e.Src] = s
		}
		s.Last = e.T
		if e.T.Before(day) {
			continue
		}
		s.Count++
		switch e.Lvl {
		case "error":
			s.Errors++
		case "warn":
			s.Warnings++
		}
	}
	out := []LogSource{}
	for _, s := range m {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b LogSource) int { return strings.Compare(a.Src, b.Src) })
	return out
}

func (l *Logs) Subscribe() (chan LogEntry, func()) {
	c := make(chan LogEntry, 256)
	l.mu.Lock()
	l.subs[c] = struct{}{}
	l.mu.Unlock()
	return c, func() {
		l.mu.Lock()
		delete(l.subs, c)
		l.mu.Unlock()
	}
}

// readTail reads up to max bytes from the end of a file, starting at a whole line.
func readTail(path string, max int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	off := max64(0, st.Size()-max)
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(f, max))
	if off > 0 {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// tailLines gives the last n lines of b.
func tailLines(b []byte, n int) []string {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > n*2 {
			lines = lines[len(lines)-n:]
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}
