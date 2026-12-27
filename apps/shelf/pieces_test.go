package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"raidpilot/transfer"
)

// An upload in pieces ends up where one in chunks would: beside a file of the same name, with its date, and with
// nothing left over.
func TestPieces(t *testing.T) {
	s, mux, root := newTestServer(t)
	mux.HandleFunc("GET /files/", s.auth(s.handleFile))
	s.piecesRoutes(mux)
	h := httptest.NewServer(mux)
	defer h.Close()
	c := &transfer.Client{Base: h.URL + "/api/pieces", Header: map[string]string{"X-Shelf": "1"}}
	x := bytes.Repeat([]byte("0123456789abcdef-"), 500_000)
	send := func(name, more string, b []byte) (*transfer.Answer, error) {
		to := fmt.Sprintf("/api/sync/upload?p=/films&name=%s&id=abcdefgh&offset=0&final=1&size=%d&mtime=1700000000000%s", url.QueryEscape(name), len(b), more)
		return c.Send(context.Background(), transfer.Start{Key: "abcdefgh", To: to, Method: "PUT", Size: int64(len(b))}, bytes.NewReader(b), nil)
	}
	if a, err := send("ä b/one.bin", "&mode=keep&sha256="+sum(x), x); err != nil || a.Code != 200 {
		t.Fatal(err, a)
	}
	p := filepath.Join(root, "films", "ä b", "one.bin")
	if b, err := os.ReadFile(p); err != nil || !bytes.Equal(b, x) || mustStat(p).ModTime().UnixMilli() != 1700000000000 {
		t.Fatal("it isn't there as it was", err)
	}
	y := append(bytes.Clone(x), 1)
	if a, err := send("ä b/one.bin", "&mode=keep", y); err != nil || a.Code != 200 {
		t.Fatal(err, a)
	}
	if a, err := send("bad.bin", "&mode=keep&sha256="+sum(y), x); err != nil || a.Code != 422 {
		t.Fatal(err, a)
	}
	l, _ := os.ReadDir(filepath.Dir(p))
	if len(l) != 2 {
		t.Errorf("%d files in the folder", len(l))
	}
	for _, d := range []string{filepath.Join(root, "films"), filepath.Join(s.cache, "transfers")} {
		l, _ := filepath.Glob(filepath.Join(d, ".*"))
		k, _ := filepath.Glob(filepath.Join(d, "*.json"))
		if len(l)+len(k) > 0 {
			t.Errorf("left: %v %v", l, k)
		}
	}
	var got mem
	if n, _, err := c.Fetch(context.Background(), "/files/films/"+url.PathEscape("ä b")+"/one.bin", &got, 0, "", nil); err != nil || n != int64(len(x)) || !bytes.Equal(got.b, x) {
		t.Errorf("fetched: %v %d", err, n)
	}
	// not out of the shared folder, not when it's read-only, not to other addresses
	for _, to := range []string{"/api/sync/upload?p=/../..&name=x&id=abcdefgh&offset=0&final=1&size=5000000", "/api/delete"} {
		a, err := c.Send(context.Background(), transfer.Start{Key: "abcdefgh", To: to, Method: "PUT", Size: 5_000_000}, bytes.NewReader(x[:5_000_000]), nil)
		if err == nil && a.Code < 400 && mustOutside(root) {
			t.Errorf("%s: %v", to, a)
		}
	}
	s.readonly = true
	if _, err := send("x", "", x); err == nil {
		t.Error("a read-only server took a file")
	}
	r, err := http.Post(h.URL+"/api/pieces/start", "application/json", nil)
	if err != nil || r.StatusCode != 403 {
		t.Error("without X-Shelf", err, r)
	}
}

func mustOutside(root string) bool {
	_, err := os.Stat(filepath.Join(root, "..", "x"))
	return err == nil
}

type mem struct {
	mu sync.Mutex
	b  []byte
}

func (m *mem) WriteAt(p []byte, at int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := int(at) + len(p); n > len(m.b) {
		m.b = append(m.b, make([]byte, n-len(m.b))...)
	}
	return copy(m.b[at:], p), nil
}
