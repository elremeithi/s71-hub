package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/webdav"
)

// Shelf, FastDAV and the hub share one trash on disk, so they must agree on how it works.
func TestTrashIsTheSameAsShelfs(t *testing.T) {
	ours, err1 := os.ReadFile("trash.go")
	if err1 != nil {
		t.Fatal(err1)
	}
	for _, name := range []string{"../shelf/trash.go", "../../hub/trash.go"} {
		if b, err := os.ReadFile(name); err != nil {
			t.Error(err)
		} else if !bytes.Equal(ours, b) {
			t.Errorf("apps/fastdav/trash.go and %s differ: change all of them the same way", name)
		}
	}
}

type client struct {
	t          *testing.T
	url        string
	user, pass string
}

func (c client) do(method, path string, body string, header ...string) (int, string) {
	c.t.Helper()
	req, err := http.NewRequest(method, c.url+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	req.SetBasicAuth(c.user, c.pass)
	req.Header.Set("X-FastDAV", "1")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func newTestDAV(t *testing.T, days int) (s *Server, data string, c client) {
	t.Helper()
	data = t.TempDir()
	o := Options{DataDir: data, ConfigDir: t.TempDir(), TLS: "off", DirListing: true, UI: true, MaxFails: 10, TrashDays: days}
	st, err := NewStore(configPath(o), data)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetUser("owner", "correct horse", func(u *User) { u.Admin = true }); err != nil {
		t.Fatal(err)
	}
	s = &Server{opt: o, store: st, locks: webdav.NewMemLS(), lim: newLimiter(10, time.Minute, time.Minute), sessions: newSessionStore()}
	s.ui = newUI(s)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return s, data, client{t, srv.URL, "owner", "correct horse"}
}

func (c client) trash() (items []trashed) {
	c.t.Helper()
	code, body := c.do("GET", "/.fastdav/api/trash", "")
	var out struct{ Items []trashed }
	if code != 200 || json.Unmarshal([]byte(body), &out) != nil {
		c.t.Fatalf("trash: %d %s", code, body)
	}
	return out.Items
}

// A web page or a drawing among the files, perhaps put there by someone else, runs nothing in the
// browser of whoever opens it. Pictures, videos and PDFs are shown as they are.
func TestFilesRunNothing(t *testing.T) {
	_, data, c := newTestDAV(t, 0)
	for name, held := range map[string]bool{"page.html": true, "page.xhtml": true, "drawing.svg": true, "data.xml": true, "script.js": true, "odd.zzz": true,
		"photo.jpg": false, "film.mp4": false, "paper.pdf": false} {
		if err := os.WriteFile(filepath.Join(data, name), []byte("<script>1</script>"), 0o644); err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest("GET", c.url+"/"+name, nil)
		req.SetBasicAuth(c.user, c.pass)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		csp := res.Header.Get("Content-Security-Policy")
		if res.StatusCode != 200 || strings.HasPrefix(csp, "sandbox; default-src 'none'") != held || res.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d, policy %q", name, res.StatusCode, csp)
		}
	}
}

func TestDeleteGoesToTheTrash(t *testing.T) {
	t.Parallel()
	_, data, c := newTestDAV(t, 30)
	c.do("MKCOL", "/docs", "")
	c.do("PUT", "/docs/a.txt", "first")
	if code, _ := c.do("DELETE", "/docs/a.txt", ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	items := c.trash()
	if len(items) != 1 || items[0].Name != "a.txt" || items[0].From != "/docs" {
		t.Fatalf("trash: %+v", items)
	}

	// WebDAV clients never see it, and can't reach, fill or replace it.
	inside := "/" + trashDir + "/" + items[0].ID + "/a.txt"
	if _, body := c.do("PROPFIND", "/", "", "Depth", "1"); strings.Contains(body, trashDir) {
		t.Error("PROPFIND lists the trash")
	}
	if _, body := c.do("GET", "/", ""); strings.Contains(body, trashDir) {
		t.Error("the folder page lists the trash")
	}
	for _, m := range []string{"GET", "PROPFIND", "DELETE", "PUT", "COPY", "MOVE"} {
		for _, p := range []string{inside, "/docs/.." + inside, "/" + trashDir} {
			if code, _ := c.do(m, p, "x", "Depth", "0", "Destination", c.url+"/stolen"); code < 400 {
				t.Errorf("%s %s: %d", m, p, code)
			}
		}
	}
	c.do("PUT", "/b.txt", "b")
	for _, m := range []string{"COPY", "MOVE"} {
		if code, _ := c.do(m, "/b.txt", "", "Destination", c.url+"/"+trashDir+"/b.txt"); code < 400 {
			t.Errorf("%s into the trash: %d", m, code)
		}
	}
	if code, _ := c.do("MKCOL", "/x/../"+trashDir, ""); code < 400 {
		t.Errorf("MKCOL of the trash: %d", code)
	}

	if code, body := c.do("POST", "/.fastdav/api/trash/restore", `{"id":"`+items[0].ID+`"}`); code != 200 || !strings.Contains(body, "/docs/a.txt") {
		t.Fatalf("restore: %d %s", code, body)
	}
	if _, body := c.do("GET", "/docs/a.txt", ""); body != "first" {
		t.Errorf("restored file: %q", body)
	}
	if code, body := c.do("POST", "/.fastdav/api/trash/restore", `{"id":"`+items[0].ID+`"}`); code != 400 || strings.Contains(body, data) {
		t.Errorf("restoring twice: %d %s", code, body)
	}
}

func TestReplacedFileIsNotKeptButFolderIs(t *testing.T) {
	t.Parallel()
	_, _, c := newTestDAV(t, 30)
	c.do("PUT", "/doc.txt", "old")
	c.do("PUT", "/doc.tmp", "new") // how many programs save
	if code, _ := c.do("MOVE", "/doc.tmp", "", "Destination", c.url+"/doc.txt", "Overwrite", "T"); code != 204 {
		t.Fatalf("move over a file: %d", code)
	}
	if _, body := c.do("GET", "/doc.txt", ""); body != "new" {
		t.Errorf("after the save: %q", body)
	}
	if n := len(c.trash()); n != 0 {
		t.Errorf("each save adds to the trash: %d", n)
	}

	c.do("MKCOL", "/photos", "")
	c.do("PUT", "/photos/one.jpg", "1")
	c.do("MKCOL", "/other", "")
	if code, _ := c.do("MOVE", "/other", "", "Destination", c.url+"/photos", "Overwrite", "T"); code != 204 {
		t.Fatalf("move over a folder: %d", code)
	}
	if l := c.trash(); len(l) != 1 || l[0].Name != "photos" || !l[0].Dir {
		t.Errorf("a replaced folder is lost: %+v", l)
	}
}

// Each user has a trash of their own, and an app password limited to a folder can't see it.
func TestTrashOfUsersAndAppPasswords(t *testing.T) {
	t.Parallel()
	s, data, owner := newTestDAV(t, 30)
	if err := s.store.SetUser("guest", "another pass", func(u *User) { u.Root = "guests" }); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(data, "guests"), 0o777)
	os.MkdirAll(filepath.Join(data, "phone"), 0o777)
	guest := client{t, owner.url, "guest", "another pass"}
	tok, _, err := s.store.CreateAppPassword("owner", "phone", false, "/phone", 0)
	if err != nil {
		t.Fatal(err)
	}
	phone := client{t, owner.url, "owner", tok}

	guest.do("PUT", "/g.txt", "g")
	guest.do("DELETE", "/g.txt", "")
	phone.do("PUT", "/p.txt", "p")
	if code, _ := phone.do("DELETE", "/p.txt", ""); code != 204 {
		t.Fatalf("delete with an app password: %d", code)
	}
	if l := owner.trash(); len(l) != 1 || l[0].Name != "p.txt" || l[0].From != "/phone" {
		t.Errorf("owner's trash: %+v", l)
	}
	if l := guest.trash(); len(l) != 1 || l[0].Name != "g.txt" {
		t.Errorf("guest's trash: %+v", l)
	}
	if code, _ := guest.do("POST", "/.fastdav/api/trash/restore", `{"id":"`+owner.trash()[0].ID+`"}`); code != 400 {
		t.Errorf("a guest restored the owner's file: %d", code)
	}
	if exists := len(owner.trash()); exists != 1 {
		t.Error("the owner's file left the trash")
	}
	for _, p := range []string{"trash", "trash/empty"} {
		m := map[bool]string{true: "GET", false: "POST"}[p == "trash"]
		if code, _ := phone.do(m, "/.fastdav/api/"+p, "{}"); code != 401 {
			t.Errorf("app password on %s: %d", p, code)
		}
	}
	if err := s.store.SetUser("guest", "", func(u *User) { u.Root, u.ReadOnly = "guests", true }); err != nil {
		t.Fatal(err)
	}
	if code, _ := guest.do("POST", "/.fastdav/api/trash/empty", "{}"); code != 403 {
		t.Errorf("a read-only user emptied the trash: %d", code)
	}
}

func TestTrashSwitchedOff(t *testing.T) {
	t.Parallel()
	_, data, c := newTestDAV(t, 0)
	c.do("PUT", "/a.txt", "a")
	if code, _ := c.do("DELETE", "/a.txt", ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if des, _ := os.ReadDir(data); len(des) != 0 {
		t.Errorf("left behind: %v", des)
	}
}
