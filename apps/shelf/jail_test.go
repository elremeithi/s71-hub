package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// jailServer is the Shelf of one person: a folder with links in it that lead to other people's.
func jailServer(t *testing.T) (s *server, mux *http.ServeMux, root, others string) {
	t.Helper()
	top := t.TempDir()
	root, others = filepath.Join(top, "sara"), filepath.Join(top, "omar")
	write(t, filepath.Join(root, "mine", "a.txt"), "mine")
	write(t, filepath.Join(others, "secret.txt"), "not hers")
	for _, l := range [][2]string{{others, "out"}, {filepath.Join(others, "secret.txt"), "file.txt"}, {filepath.Join(root, "mine"), "in"}, {filepath.Join(top, "nowhere"), "broken"},
		{others, "mine/deep"}, {filepath.Join(others, "secret.txt"), "mine/deep.txt"}} {
		if err := os.Symlink(l[0], filepath.Join(root, l[1])); err != nil {
			t.Fatal(err)
		}
	}
	real, _ := filepath.EvalSymlinks(root)
	s = &server{root: root, jail: real, cache: t.TempDir(), sem: make(chan struct{}, 2), huge: make(chan struct{}, 1), flight: map[string]chan struct{}{}}
	s.trash = newTrash(root, 30)
	mux = http.NewServeMux()
	mux.HandleFunc("GET /api/ls", s.auth(s.handleList))
	mux.HandleFunc("GET /api/zip", s.auth(s.handleZip))
	mux.HandleFunc("GET /files/", s.auth(s.handleFile))
	mux.HandleFunc("PUT /api/upload", s.write(s.handleUpload))
	mux.HandleFunc("POST /api/mkdir", s.write(s.handleMkdir))
	mux.HandleFunc("POST /api/rename", s.write(s.handleRename))
	mux.HandleFunc("POST /api/transfer", s.write(s.handleTransfer))
	mux.HandleFunc("POST /api/delete", s.write(s.handleDelete))
	mux.HandleFunc("GET /api/sync/tree", s.auth(s.handleSyncTree))
	mux.HandleFunc("GET /api/sync/hash", s.auth(s.handleSyncHash))
	return
}

func ask(mux *http.ServeMux, method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("X-Shelf", "1")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestJailKeepsLinksIn(t *testing.T) {
	s, mux, root, others := jailServer(t)
	w := ask(mux, "GET", "/api/ls?p=/", "")
	var l struct{ Entries []entry }
	json.Unmarshal(w.Body.Bytes(), &l)
	var names []string
	for _, e := range l.Entries {
		names = append(names, e.Name)
	}
	if got := strings.Join(names, " "); got != "in mine" {
		t.Fatalf("listed: %s", got)
	}
	for _, p := range []string{"/files/out/secret.txt", "/files/file.txt", "/files/mine/deep/secret.txt", "/api/ls?p=/out", "/api/ls?p=/mine/deep", "/api/sync/tree?p=/out", "/api/sync/hash?p=/file.txt", "/api/zip?p=/out"} {
		if w := ask(mux, "GET", p, ""); strings.Contains(w.Body.String(), "not hers") || strings.Contains(w.Body.String(), "secret") || w.Code == 200 {
			t.Errorf("%s: %d %s", p, w.Code, w.Body)
		}
	}
	for _, c := range [][3]string{
		{"PUT", "/api/upload?p=/out&name=x.txt", "x"}, {"PUT", "/api/upload?p=/mine/deep&name=x.txt", "x"},
		{"POST", "/api/mkdir", `{"path":"/out","name":"x"}`}, {"POST", "/api/rename", `{"path":"/file.txt","name":"b.txt"}`},
		{"POST", "/api/transfer", `{"from":["/mine/a.txt"],"to":"/out","copy":true}`}, {"POST", "/api/transfer", `{"from":["/out/secret.txt"],"to":"/mine","copy":true}`},
		{"POST", "/api/delete", `{"paths":["/out/secret.txt"],"forever":true}`},
	} {
		if w := ask(mux, c[0], c[1], c[2]); w.Code == 200 {
			t.Errorf("%s %s %s went through: %s", c[0], c[1], c[2], w.Body)
		}
	}
	if des, _ := os.ReadDir(others); len(des) != 1 || read(filepath.Join(others, "secret.txt")) != "not hers" {
		t.Fatal("the other folder was changed")
	}
	// Links inside the folder go on working, and new files can be made.
	if w := ask(mux, "GET", "/files/in/a.txt", ""); w.Code != 200 || w.Body.String() != "mine" {
		t.Fatalf("a link inside: %d %s", w.Code, w.Body)
	}
	if w := ask(mux, "PUT", "/api/upload?p=/mine/new/er&name=b.txt", "new"); w.Code != 200 && w.Code != 404 {
		t.Fatalf("a new file: %d %s", w.Code, w.Body)
	}
	if w := ask(mux, "PUT", "/api/upload?p=/mine&name=b.txt", "new"); w.Code != 200 || read(filepath.Join(root, "mine", "b.txt")) != "new" {
		t.Fatalf("a new file: %d %s", w.Code, w.Body)
	}
	// Going through a folder leaves the links out: a zip, the phone's list, a copy.
	w = ask(mux, "GET", "/api/zip?p=/mine", "")
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		if strings.Contains(f.Name, "deep") || strings.Contains(string(b), "not hers") {
			t.Errorf("in the zip: %s", f.Name)
		}
	}
	if w := ask(mux, "GET", "/api/sync/tree?p=/mine", ""); strings.Contains(w.Body.String(), "deep") || !strings.Contains(w.Body.String(), "a.txt") {
		t.Errorf("the phone's list: %s", w.Body)
	}
	if err := s.copyTree(filepath.Join(root, "mine"), filepath.Join(root, "copy")); err != nil || exists(filepath.Join(root, "copy", "deep.txt")) || exists(filepath.Join(root, "copy", "deep")) || !exists(filepath.Join(root, "copy", "a.txt")) {
		t.Errorf("copy: %v", err)
	}
	// Without the jail, which is the owner's own Shelf, links are followed as before.
	s.jail = ""
	if w := ask(mux, "GET", "/files/out/secret.txt", ""); w.Code != 200 {
		t.Errorf("the owner's links: %d", w.Code)
	}
}

func TestTokenSaysWhose(t *testing.T) {
	a, b := &server{user: "u", pass: "p", secret: []byte("k"), tag: "~aaaaaaaaaaaa"}, &server{user: "u", pass: "p", secret: []byte("k")}
	login := func(s *server) string {
		w := httptest.NewRecorder()
		s.handleLogin(w, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"user":"u","password":"p"}`)))
		var out struct{ Token string }
		json.Unmarshal(w.Body.Bytes(), &out)
		if out.Token == "" || !strings.HasSuffix(out.Token, s.tag) {
			t.Fatalf("token %q", out.Token)
		}
		return out.Token
	}
	in := func(s *server, tok string) bool {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		return s.authed(r)
	}
	ta, tb := login(a), login(b)
	if !in(a, ta) || !in(b, tb) || in(a, tb) || in(b, ta) {
		t.Fatal("a token opens the wrong Shelf, or not its own")
	}
	ct, _ := a.castToken("/x.mp4")
	if !a.castOK(ct, "/x.mp4") || b.castOK(ct, "/x.mp4") || !strings.HasSuffix(ct, a.tag) {
		t.Fatalf("cast link %q", ct)
	}
}

// Real media of every kind Shelf shows still opens; a list of other files that calls itself a video doesn't.
func TestOnlyRealMedia(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	mk := func(name string, args ...string) string {
		p := filepath.Join(dir, name)
		a := append([]string{"-v", "error", "-f", "lavfi", "-i", "testsrc=size=352x288:rate=25", "-f", "lavfi", "-i", "sine=sample_rate=48000", "-t", "1"}, args...)
		if out, err := exec.Command("ffmpeg", append(a, p)...).CombinedOutput(); err != nil {
			t.Logf("this ffmpeg can't make %s: %v %s", name, err, out)
			return ""
		}
		return p
	}
	tc := &transcoder{dir: t.TempDir(), jobs: map[string]*hlsJob{}, probes: map[string]*mediaInfo{}}
	for name, args := range map[string]string{
		"a.mp4": "-c:v mpeg4", "a.mov": "-c:v mpeg4", "a.mkv": "-c:v mpeg4", "a.webm": "-c:v libvpx -c:a libopus", "a.avi": "-c:v mpeg4", "a.ogv": "-c:v libtheora -c:a libvorbis",
		"a.mpg": "", "a.vob": "-f vob", "a.wmv": "", "a.flv": "-ar 44100", "a.ts": "", "a.mxf": "-c:v mpeg2video", "a.rm": "-c:v rv10 -c:a ac3",
	} {
		p := mk(name, strings.Fields(args)...)
		if p == "" {
			continue
		}
		if mi, err := tc.probe(p, mustStat(p)); err != nil || mi.Video == "" {
			t.Errorf("%s isn't known any more: %v", name, err)
		}
		if b, err := makeThumb(p, "v", 100, plainPixels); err != nil || len(b) < 100 {
			t.Errorf("%s has no thumbnail: %v", name, err)
		}
	}
	for name, args := range map[string]string{"a.mp3": "", "a.m4a": "", "a.flac": "", "a.ogg": "", "a.opus": "", "a.wav": "", "a.aac": "", "a.wma": "", "a.aiff": "", "a.mka": "", "a.ac3": "", "a.wv": ""} {
		p := mk(name, append([]string{"-map", "1:a"}, strings.Fields(args)...)...)
		if p == "" {
			continue
		}
		if mi, err := tc.probe(p, mustStat(p)); err != nil || mi.Audio == "" {
			t.Errorf("%s isn't known any more: %v", name, err)
		}
	}
	for _, name := range []string{"a.jpg", "a.png", "a.gif", "a.webp", "a.bmp", "a.tiff"} {
		p := mk(name, "-map", "0:v", "-frames:v", "1")
		if p == "" {
			continue
		}
		if b, err := ffmpegThumb(p, 100, 0, nil, ""); err != nil || len(b) < 100 {
			t.Errorf("%s has no thumbnail: %v", name, err)
		}
	}
	secret := mk("secret.mp4", "-c:v", "mpeg4", "-movflags", "+dash+frag_keyframe")
	fake := filepath.Join(dir, "in", "fake.mp4")
	for kind, text := range map[string]string{
		"dash":   fmt.Sprintf(`<?xml version="1.0"?><MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT1S" profiles="urn:mpeg:dash:profile:isoff-on-demand:2011"><Period><AdaptationSet mimeType="video/mp4"><Representation id="1" bandwidth="1000" width="352" height="288"><BaseURL>file:%s</BaseURL></Representation></AdaptationSet></Period></MPD>`, secret),
		"concat": "ffconcat version 1.0\nfile 'real.mp4'\n",
		"hls":    "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\n" + secret + "\n#EXT-X-ENDLIST\n",
	} {
		write(t, fake, text)
		write(t, filepath.Join(dir, "in", "real.mp4"), read(secret))
		if kind != "hls" { // it does work without the list, so this really tests it
			if out, err := exec.Command("ffprobe", "-v", "error", "-protocol_whitelist", "file,pipe", "-show_streams", "file:"+fake).Output(); err != nil || !strings.Contains(string(out), "codec_name=mpeg4") {
				t.Logf("%s isn't something this ffmpeg opens: %v", kind, err)
			}
		}
		if b, err := makeThumb(fake, "v", 100, plainPixels); err == nil {
			t.Errorf("%s: a picture of another file (%d bytes)", kind, len(b))
		}
		if mi, err := tc.probe(fake, mustStat(fake)); err == nil {
			t.Errorf("%s: %+v", kind, mi)
		}
	}
}
