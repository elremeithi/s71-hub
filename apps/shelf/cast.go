package main

// Casting to TVs. A TV fetches media itself and cannot log in, so the app or
// page asks for a cast link: a URL carrying a token that is valid for 24
// hours and only for that one file (and its thumbnail, playlist and
// segments). Changing the password invalidates every link.
//
// For TVs that cannot play a file's format, /api/stream.ts converts video to
// H.264/AAC in an MPEG transport stream as it plays, and /api/stream.mp3
// converts audio, both readable from start to end, which is what DLNA
// renderers handle best.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const castTTL = 24 * time.Hour

var streamSlots = make(chan struct{}, 2)

func (s *server) castSig(rel, exp string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte("cast\x00" + s.user + "\x00" + s.pass + "\x00" + rel + "\x00" + exp))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *server) castToken(rel string) (string, int64) {
	exp := time.Now().Add(castTTL).Unix()
	e := strconv.FormatInt(exp, 10)
	return e + "." + s.castSig(rel, e) + s.tag, exp
}

// castOK reports whether ct is an unexpired cast token for the file rel.
func (s *server) castOK(ct, rel string) bool {
	ct, ok := strings.CutSuffix(ct, s.tag)
	if !ok {
		return false
	}
	exp, sig, ok := strings.Cut(ct, ".")
	if !ok {
		return false
	}
	t, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || time.Now().Unix() > t {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(s.castSig(rel, exp)))
}

// authOrCast lets a request through when it is logged in, or when it carries
// a cast token for the file it asks for. target extracts that file's path.
func (s *server) authOrCast(h http.HandlerFunc, target func(*http.Request) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.authed(r) {
			h(w, r)
			return
		}
		if ct := r.URL.Query().Get("ct"); ct != "" {
			if rel, _, err := s.resolve(target(r)); err == nil && s.castOK(ct, rel) {
				h(w, r)
				return
			}
		}
		httpError(w, http.StatusUnauthorized, "login required")
	}
}

func statFile(abs string) (os.FileInfo, error) {
	fi, err := os.Stat(abs)
	if err == nil && fi.IsDir() {
		err = fs.ErrNotExist
	}
	return fi, err
}

func pathParam(r *http.Request) string { return r.URL.Query().Get("p") }

func filesPath(r *http.Request) string { return strings.TrimPrefix(r.URL.Path, "/files") }

// handleCastLink returns the URLs a TV can open for one file.
func (s *server) handleCastLink(w http.ResponseWriter, r *http.Request) {
	rel, abs, err := s.resolve(r.URL.Query().Get("p"))
	if err != nil {
		fsError(w, err)
		return
	}
	fi, err := statFile(abs)
	if err != nil {
		fsError(w, err)
		return
	}
	tok, exp := s.castToken(rel)
	ct := "ct=" + url.QueryEscape(tok)
	p := "p=" + url.QueryEscape(rel)
	v := fmt.Sprintf("v=%d-%d", fi.ModTime().UnixMilli(), fi.Size())
	kind := kindOf(rel)
	out := map[string]any{
		"kind":    kind,
		"mime":    mimeOf(rel),
		"name":    fi.Name(),
		"size":    fi.Size(),
		"expires": exp,
		"file":    filesURL(rel) + "?" + ct,
	}
	if kind == "v" || kind == "i" {
		out["thumb"] = "/api/thumb?" + p + "&" + v + "&s=l&" + ct
	}
	if kind == "v" || kind == "a" {
		out["hls"] = "/api/hls/index.m3u8?" + p + "&q=src&" + v + "&" + ct
		if kind == "v" {
			out["stream"] = "/api/stream.ts?" + p + "&" + ct
		} else {
			out["stream"] = "/api/stream.mp3?" + p + "&" + ct
		}
	}
	writeJSON(w, out)
}

// filesURL is the /files URL of a path, each segment escaped.
func filesURL(rel string) string {
	var b strings.Builder
	b.WriteString("/files")
	for _, seg := range strings.Split(strings.TrimPrefix(rel, "/"), "/") {
		b.WriteString("/")
		b.WriteString(url.PathEscape(seg))
	}
	return b.String()
}

func mimeOf(name string) string {
	if m := mimes[extOf(name)]; m != "" {
		return m
	}
	switch extOf(name) {
	case "jpg", "jpeg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "avif":
		return "image/avif"
	}
	return "application/octet-stream"
}

// dlnaHeaders adds the headers DLNA TVs ask for (getcontentFeatures.dlna.org).
func dlnaHeaders(w http.ResponseWriter, r *http.Request, mime string, seekable bool) {
	if r.Header.Get("getcontentFeatures.dlna.org") == "" && r.Header.Get("transferMode.dlna.org") == "" {
		return
	}
	op := "DLNA.ORG_OP=01;DLNA.ORG_CI=0"
	if !seekable {
		op = "DLNA.ORG_OP=00;DLNA.ORG_CI=1"
	}
	mode := "Streaming"
	if strings.HasPrefix(mime, "image/") {
		mode = "Interactive"
	}
	w.Header().Set("transferMode.dlna.org", mode)
	w.Header().Set("contentFeatures.dlna.org", op+";DLNA.ORG_FLAGS=01700000000000000000000000000000")
}

// handleStream converts a video (to H.264/AAC in MPEG-TS) or an audio file
// (to MP3) while it plays, for TVs that cannot play the original. t= starts
// at a position in seconds.
func (s *server) handleStream(w http.ResponseWriter, r *http.Request) {
	_, abs, _, mi, ok := s.mediaFile(w, r)
	if !ok {
		return
	}
	audio := strings.HasSuffix(r.URL.Path, ".mp3") || mi.Video == ""
	mime := "video/mp2t"
	if audio {
		mime = "audio/mpeg"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Accept-Ranges", "none")
	dlnaHeaders(w, r, mime, false)
	if r.Method == http.MethodHead {
		return
	}
	select {
	case streamSlots <- struct{}{}:
		defer func() { <-streamSlots }()
	default:
		httpError(w, http.StatusServiceUnavailable, "two conversions are already running")
		return
	}

	args := append([]string{"-v", "error", "-nostdin"}, mediaOnly()...)
	if t, err := strconv.ParseFloat(r.URL.Query().Get("t"), 64); err == nil && t > 0 {
		args = append(args, "-ss", strconv.FormatFloat(t, 'f', 2, 64))
	}
	args = append(args, "-i", "file:"+abs, "-sn", "-dn", "-map_metadata", "-1")
	if audio {
		args = append(args, "-map", "0:a:0", "-vn", "-c:a", "libmp3lame", "-b:a", "256k", "-ac", "2", "-f", "mp3", "pipe:1")
	} else {
		args = append(args,
			"-map", "0:v:0", "-map", "0:a:0?",
			"-c:v", "libx264", "-preset", "veryfast", "-crf", "21",
			"-vf", "scale=-2:'min(1080,trunc(ih/2)*2)',format=yuv420p",
			"-g", "48", "-c:a", "aac", "-b:a", "192k", "-ac", "2", "-ar", "48000",
			"-f", "mpegts", "pipe:1")
	}
	cmd := exec.CommandContext(r.Context(), "ffmpeg", args...)
	cmd.Stdout = flushWriter{w}
	cmd.Run() // ends when the file is done or the TV hangs up
}

// flushWriter sends every write straight on, so the TV starts playing early.
type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if fl, ok := f.w.(http.Flusher); ok {
		fl.Flush()
	}
	return n, err
}
