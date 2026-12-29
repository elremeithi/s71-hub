package main

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type LogsState struct {
	Debug bool `json:"debug"` // keep debug entries too: every request, clipboard item details
}

var hubStarted = time.Now()

func logQuery(r *http.Request) LogQuery {
	q := r.URL.Query()
	lq := LogQuery{Min: q.Get("min"), Text: q.Get("q")}
	lq.After, _ = strconv.ParseUint(q.Get("after"), 10, 64)
	lq.Limit, _ = strconv.Atoi(q.Get("limit"))
	if s := strings.TrimSpace(q.Get("src")); s != "" {
		lq.Srcs = strings.Split(s, ",")
	}
	if _, ok := lvlRank[lq.Min]; !ok {
		lq.Min = "debug"
	}
	return lq
}

func (h *Hub) logRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/logs/s61", h.api(h.s61View))
	mux.HandleFunc("GET /api/logs", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		writeJSON(w, 200, map[string]any{"entries": L.Find(logQuery(r)), "sources": L.Sources(), "debug": L.debug.Load(),
			"unraid": h.unraidLogSource(), "started": hubStarted})
	}))
	mux.HandleFunc("GET /api/logs/stream", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		fl, ok := w.(http.Flusher)
		if !ok {
			jsonErr(w, 500, fmt.Errorf("streaming not supported"))
			return
		}
		lq := logQuery(r)
		words := strings.Fields(strings.ToLower(lq.Text))
		c, stop := L.Subscribe()
		defer stop()
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		send := func(e LogEntry) {
			b, _ := json.Marshal(e)
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		for _, e := range L.Find(lq) { // what came after the page's last line, so nothing is missed
			send(e)
		}
		fl.Flush()
		ping := time.NewTicker(25 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case e := <-c:
				if lq.match(e, words) {
					send(e)
					fl.Flush()
				}
			case <-ping.C:
				fmt.Fprint(w, ": ping\n\n")
				fl.Flush()
			}
		}
	}))
	mux.HandleFunc("PUT /api/logs/settings", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in LogsState
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, fmt.Errorf("bad request"))
			return
		}
		if err := h.store.Update(func(st *State) error { st.Logs = in; return nil }); err != nil {
			jsonErr(w, 500, err)
			return
		}
		L.debug.Store(in.Debug)
		L.Infof("hub", "detailed logging (every request) turned %s by %s", map[bool]string{true: "on", false: "off"}[in.Debug], who(s))
		writeJSON(w, 200, map[string]bool{"debug": in.Debug})
	}))
	mux.HandleFunc("GET /api/logs/unraid", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		files, src, err := h.unraidLogFiles(r.Context())
		out := map[string]any{"source": src, "files": files}
		if err != nil {
			out["error"] = err.Error()
		}
		if files == nil {
			out["files"] = []UnraidLogFile{}
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("GET /api/logs/unraid/file", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		n, _ := strconv.Atoi(r.URL.Query().Get("lines"))
		path := r.URL.Query().Get("path")
		lines, err := h.unraidLogTail(r.Context(), path, max(n, 500))
		if err != nil {
			jsonErr(w, 502, err)
			return
		}
		if r.URL.Query().Get("parse") == "1" { // for the combined timeline
			name := strings.TrimPrefix(path, "/var/log/")
			now, out := time.Now(), make([]LogEntry, 0, len(lines))
			var last time.Time
			for _, ln := range lines {
				e := parseUnraidLine(name, ln, now)
				if e.T.IsZero() {
					e.T = last
				}
				last = e.T
				out = append(out, e)
			}
			writeJSON(w, 200, map[string]any{"entries": out})
			return
		}
		writeJSON(w, 200, map[string]any{"lines": lines})
	}))
	mux.HandleFunc("GET /api/logs/bundle", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		L.Infof("hub", "troubleshooting bundle downloaded by %s", who(s))
		name := "s71-hub-logs-" + time.Now().Format("2006-01-02-1504") + ".zip"
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Cache-Control", "no-store")
		h.writeBundle(r.Context(), w)
	}))
}

func who(s *Session) string {
	by := ""
	if s.user != "" {
		by = s.user + " on "
	}
	if s.App {
		return by + s.Device
	}
	return by + "the web page (" + s.IP + ")"
}

// writeBundle zips everything needed to troubleshoot: the hub's log files, each app's recent
// output, the hub's state (no secrets: which settings are set, never their values) and the
// tail of each of Unraid's logs. Secrets are masked throughout.
func (h *Hub) writeBundle(ctx context.Context, w io.Writer) {
	z := zip.NewWriter(w)
	defer z.Close()
	add := func(name string, body func(io.Writer)) {
		f, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
		if err == nil {
			body(f)
		}
	}
	add("README.txt", func(f io.Writer) {
		fmt.Fprintf(f, "RaidPilot %s troubleshooting bundle, made %s.\n\n", version, time.Now().Format(time.RFC1123))
		fmt.Fprint(f, "hub/hub*.log     the hub's own log: every service and every app, oldest file first (hub.4.log … hub.log)\n")
		fmt.Fprint(f, "hub/apps/*.log   each app's most recent output\n")
		fmt.Fprint(f, "hub/state.json   versions, app states, which settings are set (never their values), disk space\n")
		fmt.Fprint(f, "unraid/*         the end of each of Unraid's logs (syslog, docker.log, …)\n\n")
		fmt.Fprint(f, "Passwords, API keys and tokens are replaced by ••• everywhere.\n")
	})
	for _, p := range L.Files() {
		if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
			add("hub/"+filepath.Base(p), func(f io.Writer) { _, _ = f.Write(b) })
		}
	}
	for _, d := range h.apps.Defs() {
		if p := h.apps.Get(d.ID); p != nil {
			lines := p.logs.all()
			add("hub/apps/"+d.ID+".log", func(f io.Writer) {
				for _, ln := range lines {
					fmt.Fprintln(f, L.Redact(ln))
				}
			})
		}
	}
	add("hub/state.json", func(f io.Writer) {
		e := json.NewEncoder(f)
		e.SetIndent("", "  ")
		_ = e.Encode(h.bundleState())
	})
	files, src, err := h.unraidLogFiles(ctx)
	add("unraid/_files.txt", func(f io.Writer) {
		if err != nil {
			fmt.Fprintln(f, "Unraid's logs: "+err.Error())
			return
		}
		fmt.Fprintf(f, "Read from: %s\n\n", map[string]string{"mount": "/var/log, mapped into the container", "api": "the Unraid API"}[src])
		for _, x := range files {
			fmt.Fprintf(f, "%10d  %s  %s\n", x.Size, x.Modified.Format("2006-01-02 15:04"), x.Path)
		}
	})
	budget := 40 << 20 // at most about 40 MB of Unraid's logs
	for i, x := range files {
		if i >= 40 || budget <= 0 || ctx.Err() != nil {
			break
		}
		n := 2000
		if x.Name == "syslog" || x.Name == "docker.log" {
			n = 20000
		}
		lines, err := h.unraidLogTail(ctx, x.Path, n)
		if err != nil {
			continue
		}
		add("unraid/"+strings.ReplaceAll(x.Name, "/", "_"), func(f io.Writer) {
			bw := bufio.NewWriter(f)
			for _, ln := range lines {
				budget -= len(ln) + 1
				_, _ = bw.WriteString(ln + "\n")
			}
			_ = bw.Flush()
		})
	}
}

var (
	reSecretName = regexp.MustCompile(`(?i)(PASS|KEY|SECRET|TOKEN|TOTP|CREDENTIAL|AUTH)`)
	reHarmless   = regexp.MustCompile(`^(ENABLE_[A-Z]+|HUB_(LISTEN|CONFIG_DIR|BACKUP_DIR|APPS_DIR|DESKTOP_DIR|UNRAID_LOGS|TRUST_PROXY|PUBLIC_URL|COOKIE_SECURE|MENU_ORDER|USER)|PUID|PGID|UMASK|TZ|RANSOMWARE_[A-Z_]+|SYNCKING_(ADDRESS|PORT|DATA)|DAV_(USER|PUBLIC_PORT)|SHELF_[A-Z_]*(PORT|ROOT|READONLY)|UNRAID_(URL|NAME)|[A-Z_]+_PORT)$`)
)

func (h *Hub) bundleState() map[string]any {
	// Values only for the hub's own harmless settings; anything else by name only, since a
	// value can hold a secret whatever it is called (a webhook address with a token in it).
	set, other, secret := []string{}, []string{}, []string{}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		switch {
		case v == "":
		case reSecretName.MatchString(k):
			secret = append(secret, k)
		case reHarmless.MatchString(k):
			set = append(set, L.Redact(kv))
		default:
			other = append(other, k)
		}
	}
	slices.Sort(other)
	slices.Sort(set)
	slices.Sort(secret)
	disk := map[string]string{}
	for _, d := range []string{h.cfg.ConfigDir, h.cfg.BackupDir} {
		var st syscall.Statfs_t
		if syscall.Statfs(d, &st) == nil {
			disk[d] = fmt.Sprintf("%.1f GB free of %.1f GB", float64(st.Bavail*uint64(st.Bsize))/1e9, float64(st.Blocks*uint64(st.Bsize))/1e9)
		}
	}
	host, _ := os.Hostname()
	st := h.store.Get()
	return map[string]any{
		"version": version, "go": runtime.Version(), "host": host, "time": time.Now(), "started": hubStarted,
		"uptime": time.Since(hubStarted).Round(time.Second).String(), "apps": h.apps.Status(),
		"dialdeck": h.dialdeck.Enabled(), "arrdeck": h.apps.Get("arrdeck").def.On(), "unraidLogs": h.unraidLogSource(),
		"unraidAPI": h.guard.url != "" && h.guard.key != "", "firewallMode": st.Firewall.Mode,
		"settings": set, "otherSettingsSet": other, "secretsSet": secret, "disk": disk, "logSources": L.Sources(), "detailedLogging": L.debug.Load(),
	}
}

// ---------- the request log ----------

type statusWriter struct {
	http.ResponseWriter
	code  int
	bytes int64
}

func (w *statusWriter) WriteHeader(c int) {
	if w.code == 0 {
		w.code = c
	}
	w.ResponseWriter.WriteHeader(c)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = 200
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter } // Hijack (WebSockets) etc.

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

// requestLog records requests: server errors always, slow ones as warnings, and every request
// when detailed logging is on. Paths only: query strings can carry tokens.
func requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.HasPrefix(p, "/pc/") {
			p = "/pc/…" // a one-time link: its code stays out of the logs
		}
		// nginx asks the gateway's check for every picture of a protected site
		if p == "/healthz" || strings.HasPrefix(p, "/assets/") || p == "/api/logs/stream" || p == gateNginx+"check" {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w}
		start := time.Now()
		next.ServeHTTP(sw, r)
		d := time.Since(start)
		code := sw.code
		if code == 0 {
			code = 200
		}
		src := "http"
		if strings.HasPrefix(p, "/app/") {
			if id, _, _ := strings.Cut(strings.TrimPrefix(p, "/app/"), "/"); id != "" {
				src = id
			}
		}
		live := strings.HasSuffix(p, "/stream") || strings.Contains(r.Header.Get("Accept"), "text/event-stream") || r.Header.Get("Upgrade") != ""
		msg := fmt.Sprintf("%s %s %d %s %s %s", r.Method, p, code, d.Round(time.Millisecond), sizeText(sw.bytes), clientIP(r))
		switch {
		case code >= 500:
			L.Add(src, "error", msg)
		case !live && d > 5*time.Second:
			L.Add(src, "warn", msg+" (slow)")
		default:
			L.Add(src, "debug", msg)
		}
	})
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<40:
		return fmt.Sprintf("%.1fTB", float64(n)/(1<<40))
	case n >= 1<<30:
		return fmt.Sprintf("%.1fGB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fKB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%dB", n)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8] + "…"
	}
	return id
}
