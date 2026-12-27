package main

// Sharing from the phone (Android's Share sheet → RaidPilot): besides the clipboard, an item can
// be saved into a Shelf folder or sent to Flowchat. App tokens only work on the hub's own /api/,
// so the hub does it for the app: it writes into Shelf's share and hands the item to Flowchat
// as that device's session.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"raidpilot/transfer"
)

const shareMax = 1 << 38 // 256 GB for a file saved into Shelf; the room on the disk is what counts

func (h *Hub) shareRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/share/targets", h.api(h.apiShareTargets))
	h.shareShelfRoutes(mux)
	h.shareFlowchatRoutes(mux)
}

func (h *Hub) shareShelfRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/share/shelf/folders", h.api(h.apiShelfFolders))
	mux.HandleFunc("POST /api/share/shelf", h.api(h.apiShareShelf))
}

func (h *Hub) shareFlowchatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/share/flowchat", h.api(h.apiShareFlowchat))
	mux.HandleFunc("POST /api/share/notes", h.api(h.apiShareNotes))
}

func (h *Hub) appOn(id string) bool {
	p := h.apps.Get(id)
	return p != nil && p.def.On() && (h.main == nil || h.serviceOn(id))
}

// shelfRoot is the folder Shelf shows: the whole share for the owner, their own folder in it for
// anyone else.
func (h *Hub) shelfRoot() string {
	if h.main != nil {
		x, _ := h.main.people.person(h.person)
		if x.ID == "" { // taken out a moment ago
			return filepath.Join(h.cfg.ConfigDir, "no-files")
		}
		return filepath.Join(h.main.shelfRoot(), filepath.FromSlash(x.folder()))
	}
	return shelfShare()
}

func shelfShare() string { return env("SHELF_ROOT", "/data/shelf") }

// apiShareTargets: which of the share choices this hub offers.
func (h *Hub) apiShareTargets(w http.ResponseWriter, r *http.Request, _ *Session) {
	writeJSON(w, 200, map[string]any{"shelf": h.appOn("shelf"), "flowchat": h.appOn("flowchat"), "notes": h.notesOn(), "documents": h.documents.ready()})
}

// shelfDir turns a folder from the phone ("Photos/2026") into a path inside Shelf's share.
func (h *Hub) shelfDir(rel string) (string, error) {
	if h.main != nil {
		if err := h.filesReady(); err != nil {
			return "", err
		}
	}
	rel = strings.Trim(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	root := filepath.Clean(h.shelfRoot())
	full := filepath.Join(root, filepath.FromSlash(rel))
	if full != root && !strings.HasPrefix(full, root+string(filepath.Separator)) {
		return "", errors.New("that folder is outside Shelf")
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return "", errors.New("that folder is outside Shelf")
		}
	}
	if real, err := filepath.EvalSymlinks(full); err == nil {
		rr, _ := filepath.EvalSymlinks(root)
		if real != rr && !strings.HasPrefix(real, rr+string(filepath.Separator)) {
			return "", errors.New("that folder is outside Shelf")
		}
	}
	return full, nil
}

func (h *Hub) apiShelfFolders(w http.ResponseWriter, r *http.Request, _ *Session) {
	if !h.appOn("shelf") {
		jsonErr(w, 404, errors.New("Shelf is turned off on this hub"))
		return
	}
	dir, err := h.shelfDir(r.URL.Query().Get("path"))
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		jsonErr(w, 404, errors.New("folder not found"))
		return
	}
	out := []string{}
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".") {
			continue
		}
		if de.IsDir() {
			out = append(out, de.Name())
		} else if de.Type()&os.ModeSymlink != 0 {
			if fi, err := os.Stat(filepath.Join(dir, de.Name())); err == nil && fi.IsDir() {
				out = append(out, de.Name())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	writeJSON(w, 200, map[string]any{"folders": out})
}

// cleanShareName keeps a file name a plain name.
func cleanShareName(n string) string {
	n = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(n))
	n = strings.TrimLeft(n, ". ")
	if len(n) > 180 {
		ext := filepath.Ext(n)
		if len(ext) > 20 {
			ext = ""
		}
		n = n[:180-len(ext)] + ext
	}
	if n == "" {
		n = "shared-" + time.Now().Format("20060102-150405")
	}
	return n
}

func (h *Hub) apiShareShelf(w http.ResponseWriter, r *http.Request, _ *Session) {
	if !h.appOn("shelf") {
		jsonErr(w, 404, errors.New("Shelf is turned off on this hub"))
		return
	}
	dir, err := h.shelfDir(r.URL.Query().Get("dir"))
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		jsonErr(w, 404, errors.New("folder not found"))
		return
	}
	if r.ContentLength > shareMax {
		jsonErr(w, 413, errors.New("the file is larger than 256 GB"))
		return
	}
	name := cleanShareName(r.URL.Query().Get("name"))
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	var f *os.File
	for i := 1; i < 1000; i++ { // never overwrite: "photo (2).jpg"
		f, err = os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o664)
		if !errors.Is(err, os.ErrExist) {
			break
		}
		name = fmt.Sprintf("%s (%d)%s", base, i+1, ext)
	}
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	path := f.Name()
	n, whole := transfer.Take(r, path) // it came in pieces, checked, and only has to be put in its place
	if whole {
		err = os.Chmod(path, 0o664)
	} else {
		n, err = io.Copy(f, io.LimitReader(r.Body, shareMax+1))
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > shareMax {
		err = errors.New("the file is larger than 256 GB")
	}
	if err == nil && n == 0 {
		err = errors.New("nothing was received")
	}
	if err != nil {
		_ = os.Remove(path)
		jsonErr(w, 400, err)
		return
	}
	_ = os.Chown(path, h.cfg.PUID, h.cfg.PGID)
	rel, _ := filepath.Rel(filepath.Clean(h.shelfRoot()), path)
	L.Infof("share", "saved %s into Shelf (%s)", filepath.ToSlash(rel), bytesText(n))
	writeJSON(w, 200, map[string]any{"ok": true, "path": filepath.ToSlash(rel), "name": name})
}

func bytesText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d B", n)
}

// apiShareFlowchat: ?name= sends the body as a file, otherwise {"text": …} as a message.
// Flowchat sees it come from this device's own session, as if typed in its page.
// apiShareNotes makes a note of a text, or adds it to the one named Shared. Flowchat keeps the notes.
func (h *Hub) apiShareNotes(w http.ResponseWriter, r *http.Request, s *Session) {
	if !h.notesOn() {
		jsonErr(w, 404, errors.New("Notes is switched off on this hub"))
		return
	}
	var in struct {
		Title string `json:"title"`
		Text  string `json:"text"`
		Add   bool   `json:"add"`
	}
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
		jsonErr(w, 400, errors.New("nothing to write down"))
		return
	}
	h.toFlowchat(w, r, s, "/api/notes/share", "application/json", bytes.NewReader(mustJSON(in)))
}

func (h *Hub) apiShareFlowchat(w http.ResponseWriter, r *http.Request, s *Session) {
	if !h.appOn("flowchat") {
		jsonErr(w, 404, errors.New("Flowchat is turned off on this hub"))
		return
	}
	target := "/api/messages"
	var body io.Reader
	ctype := "application/json"
	if name := r.URL.Query().Get("name"); name != "" {
		target = "/api/upload?name=" + url.QueryEscape(cleanShareName(name))
		body, ctype = r.Body, r.Header.Get("Content-Type")
	} else {
		var in struct{ Text string }
		if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Text) == "" {
			jsonErr(w, 400, errors.New("nothing to send"))
			return
		}
		b, _ := json.Marshal(map[string]string{"text": in.Text})
		body = bytes.NewReader(b)
	}
	h.toFlowchat(w, r, s, target, ctype, body)
}

// toFlowchat passes something shared on to Flowchat, under the device's name.
func (h *Hub) toFlowchat(w http.ResponseWriter, r *http.Request, s *Session, target, ctype string, body io.Reader) {
	p := h.apps.Get("flowchat")
	done, err := h.apps.use(r.Context(), p)
	if err != nil {
		jsonErr(w, 503, err)
		return
	}
	defer done()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d%s", p.def.Port, target), body)
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	if r.ContentLength > 0 && ctype != "application/json" {
		req.ContentLength = r.ContentLength
	}
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("X-S71-Hub", h.cfg.Secret)
	req.Header.Set("X-S71-User", h.cfg.User)
	req.Header.Set("X-S71-Session", s.ID)
	req.Header.Set("X-S71-Device", s.Device)
	req.Header.Set("X-S71-Prefix", "")
	resp, err := (&http.Client{Timeout: 30 * time.Minute}).Do(req)
	if err != nil {
		jsonErr(w, 502, errors.New("Flowchat isn't running"))
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 1<<20))
}
