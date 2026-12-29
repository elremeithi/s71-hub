package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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

func TestPairedFolderPieces(t *testing.T) {
	h, _, _, _ := loginEnv(t)
	h.setupFolderPieces()
	payload := piecesFile(6<<20 + 7)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("credentials reached downstream")
		}
		switch r.URL.Path {
		case "/api/sync/upload":
			data, err := io.ReadAll(r.Body)
			if err != nil || !bytes.Equal(data, payload) {
				t.Error("upload mismatch")
			}
			w.Write([]byte("{}"))
		case "/files/movie":
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(payload))
		default:
			t.Errorf("unexpected destination %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer target.Close()
	p := h.apps.Get("shelf")
	p.def.on.Store(true)
	p.def.Port, _ = strconv.Atoi(strings.Split(target.URL, ":")[2])
	h.apps.idle = 0
	mux := http.NewServeMux()
	mux.HandleFunc("/app/{id}/", h.appProxy)
	h.mux = mux
	srv := httptest.NewServer(mux)
	defer srv.Close()
	tok, _ := h.auth.newPhoneToken(httptest.NewRequest("POST", "/api/phone-claim", nil), "Folders", "android", nil, true)
	client := &transfer.Client{Base: srv.URL + folderPiecePrefix, Header: map[string]string{"X-Shelf": "1", "X-Forwarded-Proto": "https", "Authorization": "Bearer rpf." + tok}}
	send := func(path string) error {
		_, err := client.Send(context.Background(), transfer.Start{Key: "folder-data", Method: "PUT", To: path, Size: int64(len(payload))}, bytes.NewReader(payload), nil)
		return err
	}
	if err := send("/api/sync/upload?name=movie"); err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(t.TempDir(), "movie")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, _, err = client.Fetch(context.Background(), "/files/movie", f, 0, "", nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(f.Name()); err != nil || !bytes.Equal(data, payload) {
		t.Fatal("download mismatch")
	}
	for _, dest := range []string{"/api/upload", "/api/sync/delete", "/api/clip/image", "/api/pieces/one"} {
		if err := send(dest); err == nil {
			t.Errorf("accepted %s", dest)
		}
	}
	for _, dest := range []string{"/api/me", "/api/ls", "/files/../api/me", "/files/x%2Fy", "/api/phoneapps"} {
		if _, _, err = client.Fetch(context.Background(), dest, f, 0, "", nil); err == nil {
			t.Errorf("read %s", dest)
		}
	}
	delete(client.Header, "X-Forwarded-Proto")
	if _, _, err = client.Fetch(context.Background(), "/files/movie", f, 0, "", nil); err == nil {
		t.Error("insecure transfer")
	}
}
