package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"raidpilot/transfer"
)

func TestPhoneImagePieces(t *testing.T) {
	e := newPaEnv(t)
	h := e.h
	h.mux = e.mux
	h.piecesRoutes(e.mux)
	h.clip = newClipboard(h)
	if err := h.clip.loadImages(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	h.clipRoutes(e.mux)
	srv := httptest.NewServer(e.mux)
	defer srv.Close()
	client := &transfer.Client{Base: srv.URL + "/api/pieces", Header: map[string]string{"X-S71": "1", "Authorization": "Bearer " + e.phone.ID}}
	var data bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 480, 320))
	copy(img.Pix, piecesFile(len(img.Pix)))
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	fetch := func(path string) {
		t.Helper()
		f, err := os.CreateTemp(t.TempDir(), "download")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		n, _, err := client.Fetch(context.Background(), path, f, 0, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(f.Name())
		if err != nil || n != int64(data.Len()) || !bytes.Equal(b, data.Bytes()) {
			t.Fatalf("%s: incorrect content", path)
		}
	}
	dir := filepath.Join(e.p.dir, "icons")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "com.example.test.png"), data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	fetch("/api/phoneapps/icons/com.example.test")
	a, err := client.Send(context.Background(), transfer.Start{Key: "image-test", Method: "POST", To: "/api/clip/image?source=share", Size: int64(data.Len())}, bytes.NewReader(data.Bytes()), nil)
	if err != nil {
		t.Fatal(err)
	}
	var reply struct{ Item struct{ ID string } }
	if json.Unmarshal(a.Body, &reply) != nil || reply.Item.ID == "" {
		t.Fatalf("clipboard status %d: %s", a.Code, a.Body)
	}
	fetch("/api/clip/image/" + reply.Item.ID)
}
