package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func castServer(t *testing.T) (*server, *http.ServeMux, string) {
	t.Helper()
	s, _, root := newTestServer(t)
	s.user, s.pass = "u", "p"
	s.tc = newTranscoder(s.cache)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/cast/link", s.auth(s.handleCastLink))
	mux.HandleFunc("GET /files/", s.authOrCast(s.handleFile, filesPath))
	mux.HandleFunc("GET /api/thumb", s.authOrCast(s.handleThumb, pathParam))
	mux.HandleFunc("GET /api/hls/index.m3u8", s.authOrCast(s.handleHLSIndex, pathParam))
	mux.HandleFunc("GET /api/stream.ts", s.authOrCast(s.handleStream, pathParam))
	return s, mux, root
}

func get(mux *http.ServeMux, target string, hdr map[string]string, cookie string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", target, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if cookie != "" {
		req.Header.Set("Authorization", "Bearer "+cookie)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestCastLinkOpensOnlyItsFile(t *testing.T) {
	s, mux, root := castServer(t)
	os.MkdirAll(filepath.Join(root, "Movies"), 0o755)
	os.WriteFile(filepath.Join(root, "Movies", "a b.mp4"), []byte("video bytes"), 0o644)
	os.WriteFile(filepath.Join(root, "Movies", "secret.txt"), []byte("no"), 0o644)
	exp := "4102444800" // a session token valid until 2100
	session := exp + "." + s.sign(exp)

	if rec := get(mux, "/api/cast/link?p=/Movies/a%20b.mp4", nil, ""); rec.Code != 401 {
		t.Fatalf("cast link without login: %d", rec.Code)
	}
	rec := get(mux, "/api/cast/link?p=/Movies/a%20b.mp4", nil, session)
	var link map[string]any
	json.Unmarshal(rec.Body.Bytes(), &link)
	file := link["file"].(string)
	if !strings.HasPrefix(file, "/files/Movies/a%20b.mp4?ct=") || link["mime"] != "video/mp4" || link["hls"] == nil || link["stream"] == nil {
		t.Fatalf("link = %v", link)
	}

	// The TV, with no login, can fetch that file and gets DLNA headers.
	rec = get(mux, file, map[string]string{"getcontentFeatures.dlna.org": "1"}, "")
	if rec.Code != 200 || rec.Body.String() != "video bytes" || !strings.Contains(rec.Header().Get("contentFeatures.dlna.org"), "DLNA.ORG_OP=01") {
		t.Fatalf("TV fetch: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	// The same token opens nothing else.
	ct := file[strings.Index(file, "?"):]
	if rec := get(mux, "/files/Movies/secret.txt"+ct, nil, ""); rec.Code != 401 {
		t.Fatalf("other file with the token: %d", rec.Code)
	}
	// A forged or expired token is refused.
	if rec := get(mux, "/files/Movies/a%20b.mp4?ct=1."+s.castSig("/Movies/a b.mp4", "1"), nil, ""); rec.Code != 401 {
		t.Fatalf("expired token: %d", rec.Code)
	}
	// Changing the password invalidates links.
	s.pass = "new"
	if rec := get(mux, file, nil, ""); rec.Code != 401 {
		t.Fatalf("token after a password change: %d", rec.Code)
	}
}

func TestCastHLSAndStream(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	s, mux, root := castServer(t)
	clip := filepath.Join(root, "clip.avi")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=15", "-f", "lavfi", "-i", "sine",
		"-t", "3", "-c:v", "mpeg4", "-c:a", "libmp3lame", clip).CombinedOutput(); err != nil {
		t.Fatalf("make clip: %v %s", err, out)
	}
	exp := "4102444800"
	rec := get(mux, "/api/cast/link?p=/clip.avi", nil, exp+"."+s.sign(exp))
	var link map[string]string
	json.Unmarshal(rec.Body.Bytes(), &link)

	// The playlist carries the token into every segment URL.
	rec = get(mux, link["hls"], nil, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "seg?p=%2Fclip.avi") || !strings.Contains(rec.Body.String(), "&ct=") {
		t.Fatalf("playlist: %d %s", rec.Code, rec.Body.String())
	}
	// The converted stream is MPEG-TS (sync byte 0x47 every 188 bytes).
	rec = get(mux, link["stream"], map[string]string{"getcontentFeatures.dlna.org": "1"}, "")
	b := rec.Body.Bytes()
	if rec.Code != 200 || len(b) < 188*10 || b[0] != 0x47 || b[188] != 0x47 || rec.Header().Get("Content-Type") != "video/mp2t" {
		t.Fatalf("stream: %d, %d bytes, %v", rec.Code, len(b), rec.Header())
	}
	if !strings.Contains(rec.Header().Get("contentFeatures.dlna.org"), "DLNA.ORG_CI=1") {
		t.Fatalf("stream DLNA header: %v", rec.Header())
	}
}
