package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// claims writes a tiny PNG that says it has w × h pixels.
func claims(t *testing.T, p string, w, h uint32) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	x := b.Bytes()
	binary.BigEndian.PutUint32(x[16:], w)
	binary.BigEndian.PutUint32(x[20:], h)
	binary.BigEndian.PutUint32(x[29:], crc32.ChecksumIEEE(x[12:29]))
	if err := os.WriteFile(p, x, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A small file can unpack into gigabytes. Such pictures are made one at a time, whatever they're called.
func TestHugePicturesAlone(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg here")
	}
	d := t.TempDir()
	plain := filepath.Join(d, "plain.jpg")
	f, _ := os.Create(plain)
	_ = jpeg.Encode(f, image.NewGray(image.Rect(0, 0, 3000, 2000)), nil)
	_ = f.Close()
	if b, err := makeThumb(plain, "i", 100, plainPixels); err != nil || len(b) < 100 {
		t.Errorf("an ordinary picture: %v", err)
	}
	if _, err := makeThumb(plain, "i", 100, 1_000_000); !errors.Is(err, errHuge) {
		t.Errorf("a JPEG over the limit: %v", err)
	}
	if b, err := makeThumb(plain, "i", 100, 0); err != nil || len(b) < 100 {
		t.Errorf("without a limit: %v", err)
	}
	for _, name := range []string{"a.png", "a.heic", "a.tif"} { // the last two go straight to ffmpeg by name, and it looks inside
		claims(t, filepath.Join(d, name), 9000, 9000)
		if _, err := makeThumb(filepath.Join(d, name), "i", 100, plainPixels); !errors.Is(err, errHuge) {
			t.Errorf("%s: %v", name, err)
		}
	}
	claims(t, filepath.Join(d, "a.mp4"), 9000, 9000)
	if _, err := makeThumb(filepath.Join(d, "a.mp4"), "v", 100, plainPixels); !errors.Is(err, errHuge) {
		t.Errorf("as a video: %v", err)
	}
}

// While one huge picture is being made, another waits and ordinary ones don't.
func TestHugePicturesWait(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg here")
	}
	s, mux, root, _ := jailServer(t)
	mux.HandleFunc("GET /api/thumb", s.auth(s.handleThumb))
	claims(t, filepath.Join(root, "huge.png"), 9000, 9000)
	f, _ := os.Create(filepath.Join(root, "plain.png"))
	_ = png.Encode(f, image.NewGray(image.Rect(0, 0, 50, 50)))
	_ = f.Close()

	s.huge <- struct{}{} // one is on its way
	done := make(chan int, 1)
	go func() { done <- ask(mux, "GET", "/api/thumb?p=/huge.png", "").Code }()
	if w := ask(mux, "GET", "/api/thumb?p=/plain.png", ""); w.Code != http.StatusOK {
		t.Errorf("an ordinary picture meanwhile: %d", w.Code)
	}
	select {
	case code := <-done:
		t.Fatalf("the huge one didn't wait: %d", code)
	case <-time.After(300 * time.Millisecond):
	}
	if len(s.sem) != 0 {
		t.Error("it holds up the ordinary ones")
	}
	<-s.huge
	if code := <-done; code != http.StatusUnsupportedMediaType { // it only claims its size, so nothing comes of it
		t.Errorf("then: %d", code)
	}
}

// ffmpeg draws an SVG only when the file is called one.
func TestSVGOnlyByName(t *testing.T) {
	if out, err := exec.Command("ffmpeg", "-hide_banner", "-decoders").Output(); err != nil || !strings.Contains(string(out), " svg ") {
		t.Skip("this ffmpeg doesn't draw SVG")
	}
	d := t.TempDir()
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="64" height="64" fill="red"/></svg>`
	for name, want := range map[string]bool{"a.svg": true, "a.jpg": false, "a.mp4": false} {
		p := filepath.Join(d, name)
		_ = os.WriteFile(p, []byte(svg), 0o644)
		if _, err := ffmpegThumb(p, 64, 0, nil, ""); (err == nil) != want {
			t.Errorf("%s: %v", name, err)
		}
	}
}
