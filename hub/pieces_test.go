package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"raidpilot/transfer"
)

func piecesFile(n int) []byte {
	b := make([]byte, n)
	c := rand.NewChaCha8([32]byte{7})
	_, _ = c.Read(b)
	return b
}

// Files sent in pieces reach the hub's own addresses as if they had come in one request, for whoever sent them,
// and only where the sender may send them.
func TestPieces(t *testing.T) {
	t.Setenv("SHELF_ROOT", t.TempDir())
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	_, key := c.invite(owner, "sara", "shelf", "clip")
	sara := c.join(key, pplPass)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	as := func(k *http.Cookie, app string) *transfer.Client {
		head := map[string]string{"X-S71": "1"}
		if k != nil {
			head["Cookie"] = k.Name + "=" + k.Value
		} else {
			head["Authorization"] = "Bearer " + app
		}
		return &transfer.Client{Base: srv.URL + "/api/pieces", Header: head}
	}
	send := func(x *transfer.Client, method, to string, b []byte) (int, map[string]any) {
		t.Helper()
		a, err := x.Send(context.Background(), transfer.Start{Key: "a-test-file", To: to, Method: method, Size: int64(len(b))}, bytes.NewReader(b), nil)
		if err != nil {
			var no *transfer.Refused
			if r, ok := err.(*transfer.Refused); ok {
				no = r
				return no.Code, map[string]any{"error": no.Text}
			}
			t.Fatal(err)
		}
		var v map[string]any
		_ = json.Unmarshal(a.Body, &v)
		return a.Code, v
	}

	// a backup, which is moved into place
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	f, _ := w.Create("backup-info.json")
	fmt.Fprint(f, `{"format":1}`)
	f, _ = w.CreateHeader(&zip.FileHeader{Name: "big"})
	_, _ = f.Write(piecesFile(9 << 20))
	w.Close()
	_ = os.MkdirAll(h.cfg.BackupDir, 0o755)
	code, v := send(as(owner, ""), "POST", "/api/backups/upload?name=mine.zip", z.Bytes())
	name, _ := v["name"].(string)
	if b, err := os.ReadFile(filepath.Join(h.cfg.BackupDir, name)); code != 200 || err != nil || !bytes.Equal(b, z.Bytes()) {
		t.Fatalf("backup: %d %v %v", code, v, err)
	}
	// what isn't one is refused in the hub's own words
	if code, v := send(as(owner, ""), "POST", "/api/backups/upload?name=other.zip", piecesFile(5<<20)); code != 400 || !strings.Contains(fmt.Sprint(v["error"]), "not a RaidPilot backup") {
		t.Errorf("not a backup: %d %v", code, v)
	}
	// a person's own hub takes it, and what's the owner's is shut to them
	if code, v := send(as(sara, ""), "POST", "/api/backups/upload?name=hers.zip", z.Bytes()); code != 403 {
		t.Errorf("a person sent a backup: %d %v", code, v)
	}
	folder := h.people.byUser("sara").shelfRoot()
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	big := piecesFile(6<<20 + 5)
	if code, v := send(as(sara, ""), "POST", "/api/share/shelf?name=film.mkv", big); code != 200 {
		t.Errorf("a person's file: %d %v", code, v)
	} else if b, _ := os.ReadFile(filepath.Join(folder, v["path"].(string))); !bytes.Equal(b, big) {
		t.Errorf("a person's file isn't whole: %v", v)
	}
	// nobody
	if code, _ := send(as(&http.Cookie{Name: cookieName, Value: strings.Repeat("a", 64)}, ""), "POST", "/api/share/shelf?name=x", big); code != 401 {
		t.Errorf("without a sign-in: %d", code)
	}
	// and without the header that other sites can't send
	r, _ := http.NewRequest("POST", srv.URL+"/api/pieces/start", strings.NewReader("{}"))
	r.AddCookie(owner)
	if a, err := http.DefaultClient.Do(r); err != nil || a.StatusCode != 403 {
		t.Errorf("without X-S71: %v %v", a, err)
	}
	// nothing is left of what went through
	l, _ := filepath.Glob(filepath.Join(h.cfg.ConfigDir, "transfers", "*"))
	for _, x := range l {
		t.Errorf("left: %s", x)
	}
}

// An app's sign-in reaches no more through the pieces than without them.
func TestPiecesApp(t *testing.T) {
	t.Setenv("SHELF_ROOT", t.TempDir())
	for _, p := range [][2]string{{"POST", "/api/pieces/start"}, {"PUT", "/api/pieces/one"}, {"GET", "/api/pieces/read"}, {"GET", "/api/pieces/x"}, {"PUT", "/api/pieces/x"}, {"POST", "/api/pieces/x/finish"}} {
		if !appMay(httptest.NewRequest(p[0], p[1], nil)) {
			t.Errorf("%s %s: an app needs it", p[0], p[1])
		}
	}
	h, mux, _ := pplEnv(t)
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Phone", "android")
	srv := httptest.NewServer(mux)
	defer srv.Close()
	x := &transfer.Client{Base: srv.URL + "/api/pieces", Header: map[string]string{"X-S71": "1", "Authorization": "Bearer " + tok}}
	b := piecesFile(5 << 20)
	for _, to := range []string{"/api/backups/upload?name=x.zip", "/api/apkclean/uploads/0?offset=0", "/api/backups/../share/shelf"} {
		_, err := x.Send(context.Background(), transfer.Start{Key: "a-test-file", To: to, Method: "POST", Size: int64(len(b))}, bytes.NewReader(b), nil)
		if no, ok := err.(*transfer.Refused); !ok || no.Code != 403 && no.Code != 400 {
			t.Errorf("%s: %v", to, err)
		}
	}
	for _, of := range []string{"/api/backups", "/api/state", "/app/shelf/"} {
		if _, _, err := x.Fetch(context.Background(), of, nil, 0, "", nil); err == nil {
			t.Errorf("an app read %s", url.QueryEscape(of))
		}
	}
	if err := os.MkdirAll(h.shelfRoot(), 0o755); err != nil {
		t.Fatal(err)
	}
	a, err := x.Send(context.Background(), transfer.Start{Key: "a-test-file", To: "/api/share/shelf?name=x.bin", Method: "POST", Size: int64(len(b))}, bytes.NewReader(b), nil)
	if err != nil || a.Code != 404 || !strings.Contains(string(a.Body), "Shelf is turned off") { // the address's own words
		t.Errorf("what an app may send: %v %+v", err, a)
	}
}
