package main

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"raidpilot/transfer"
)

// What guests reach: a small web server of its own, on Drop's port (drop.go says what Drop is).
// Strangers can reach it, so it has as little as possible:
//
//   - a mux of its own with only the routes below. It holds the links, a way to one folder at a time
//     and a function that makes a small picture; nothing here leads to the hub itself.
//   - one answer, "Not found", for whatever isn't there or may not be seen: another path, a link
//     that's wrong, ended or deleted, no sign-in, a hidden file.
//   - a guest's file is only ever sent as a picture, video or sound of a type the hub chose, or as a
//     download, and no page here may run anything but its own script.
//   - everything is limited: how many at once, how long, how large, how many tries.
const (
	dropCookie  = "drop"
	dropPiece   = 8 << 20 // as Shelf's own uploads: Cloudflare's free plan refuses more than 100 MB
	dropStall   = time.Minute
	dropPieceIn = 10 * time.Minute // for one piece, however it trickles in
	dropSendIn  = 6 * time.Hour    // for one download
	dropStay    = 30 * 24 * time.Hour
)

var dropZipMax = 10000 // files in one zip; a variable only for the tests

type dropGuest struct {
	store    *dropStore
	uid, gid int
	mux      *http.ServeMux
	thumb    func(ctx context.Context, rel string, large bool) (*http.Response, error) // rel: inside Shelf's files, and already checked
	room     func(free, size int64) int64                                              // what a disk has left for guests

	byAddr, byLink dropTries  // wrong passwords
	hashing        sync.Mutex // one password at a time: checking one is slow on purpose

	quick, opens, sends, pieces, thumbs, zips *dropSlots
	drawing                                   chan struct{} // small pictures made at once
}

func newDropGuest(s *dropStore, uid, gid int) *dropGuest {
	g := &dropGuest{store: s, uid: uid, gid: gid, room: dropRoom, drawing: make(chan struct{}, 6),
		quick: newDropSlots(16, 128), opens: newDropSlots(8, 32), sends: newDropSlots(16, 256), pieces: newDropSlots(4, 32), thumbs: newDropSlots(128, 512), zips: newDropSlots(1, 3)}
	g.mux = http.NewServeMux()
	g.mux.HandleFunc("GET /{$}", dropAsset("page.html", "text/html; charset=utf-8"))
	g.mux.HandleFunc("GET /page.js", dropAsset("page.js", "text/javascript; charset=utf-8"))
	g.mux.HandleFunc("GET /transfer.js", dropAsset("transfer.js", "text/javascript; charset=utf-8"))
	g.mux.HandleFunc("GET /page.css", dropAsset("page.css", "text/css; charset=utf-8"))
	g.mux.HandleFunc("POST /g/{id}/open", g.open)
	g.mux.HandleFunc("GET /g/{id}/info", g.in(g.quick, g.info))
	g.mux.HandleFunc("GET /g/{id}/list", g.in(g.quick, g.list))
	g.mux.HandleFunc("GET /g/{id}/file", g.in(g.sends, g.file))
	g.mux.HandleFunc("GET /g/{id}/thumb", g.in(g.thumbs, g.preview))
	g.mux.HandleFunc("GET /g/{id}/zip", g.in(g.zips, g.zip))
	g.mux.HandleFunc("POST /g/{id}/add", g.in(g.quick, g.start))
	g.mux.HandleFunc("GET /g/{id}/add/{up}", g.in(g.quick, g.progress))
	g.mux.HandleFunc("PUT /g/{id}/add/{up}", g.in(g.pieces, g.piece))
	g.mux.HandleFunc("DELETE /g/{id}/add/{up}", g.in(g.quick, g.cancel))
	return g
}

func (g *dropGuest) server(fw *Firewall) *http.Server {
	var next http.Handler = g
	if fw != nil {
		next = fw.Wrap(next)
	}
	return &http.Server{Handler: dropRequests(next),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second, // pieces and downloads get more as they go
		WriteTimeout:      time.Minute,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,

		DisableGeneralOptionsHandler: true,
	}
}

// dropRequests logs what fails, and everything with detailed logging on. Without the part after the
// "?", which has file names in it. The link's key is never in an address.
func dropRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		start := time.Now()
		next.ServeHTTP(sw, r)
		code := cmp.Or(sw.code, 200)
		L.Add(dropApp, map[bool]string{true: "error", false: "debug"}[code >= 500 && code != http.StatusServiceUnavailable && code != http.StatusInsufficientStorage],
			fmt.Sprintf("%s %s %d %s %s %s", r.Method, clipLine(r.URL.EscapedPath(), 80), code, time.Since(start).Round(time.Millisecond), sizeText(sw.bytes), clientIP(r)))
	})
}

const dropCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; media-src 'self'; connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'"

func (g *dropGuest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("Content-Security-Policy", dropCSP)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("X-Frame-Options", "DENY")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("Cross-Origin-Resource-Policy", "same-origin")
	hd.Set("Cross-Origin-Opener-Policy", "same-origin")
	hd.Set("X-Robots-Tag", "noindex, nofollow")
	hd.Set("Cache-Control", "no-store")
	_, pattern := g.mux.Handler(r)
	if pattern == "" || path.Clean(r.URL.Path) != r.URL.Path || r.Method == http.MethodHead && r.URL.Path != "/" {
		dropGone(w)
		return
	}
	// Another site can't send this header without asking first, and nothing here says yes to that.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && (r.Header.Get("X-Drop") != "1" || !dropSameSite(r)) {
		dropGone(w)
		return
	}
	g.mux.ServeHTTP(w, r)
}

func dropSameSite(r *http.Request) bool {
	s := r.Header.Get("Sec-Fetch-Site")
	return s == "" || s == "same-origin"
}

// dropGone is the one answer for everything that isn't there.
func dropGone(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, "Not found\n")
}

func dropAsset(name, ct string) http.HandlerFunc {
	b, err := webFS.ReadFile("web/drop/" + name)
	if name == "transfer.js" { // for its checksums
		b, err = transfer.JS, nil
	}
	if err != nil {
		panic(err)
	}
	if name == "page.html" { // a new version of the script or the style gets a new address
		sum := sha256.New()
		for _, n := range []string{"page.js", "page.css"} {
			x, _ := webFS.ReadFile("web/drop/" + n)
			sum.Write(x)
		}
		sum.Write(transfer.JS)
		b = []byte(strings.ReplaceAll(string(b), "{{v}}", hex.EncodeToString(sum.Sum(nil))[:10]))
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "no-cache")
		if r.URL.Query().Has("v") {
			w.Header().Set("Cache-Control", "public, max-age=604800")
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		if r.Method != http.MethodHead {
			_, _ = w.Write(b)
		}
	}
}

// ---------- getting in ----------

// dropWho is a guest: the name they gave, and a number for their browser.
type dropWho struct {
	ID   string `json:"g"`
	Name string `json:"n"`
	Till int64  `json:"x"`
}

func (l *dropLink) mac(payload []byte) []byte {
	m := hmac.New(sha256.New, l.Seal)
	m.Write([]byte("drop-guest:" + l.ID + ":"))
	m.Write(payload)
	return m.Sum(nil)
}

func (l *dropLink) seal(who dropWho) string {
	b, _ := json.Marshal(who)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(l.mac(b))
}

func (l *dropLink) unseal(r *http.Request) (dropWho, bool) {
	var who dropWho
	c, err := r.Cookie(dropCookie)
	if err != nil {
		return who, false
	}
	a, b, _ := strings.Cut(c.Value, ".")
	payload, err1 := base64.RawURLEncoding.DecodeString(a)
	sum, err2 := base64.RawURLEncoding.DecodeString(b)
	if err1 != nil || err2 != nil || !hmac.Equal(sum, l.mac(payload)) || json.Unmarshal(payload, &who) != nil || time.Now().Unix() > who.Till {
		return dropWho{}, false
	}
	return who, true
}

// dropGuestName cleans a name people see: no invisible characters, one line, not long.
func dropGuestName(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		if unicode.IsSpace(r) {
			return ' '
		}
		return -1
	}, strings.ToValidUTF8(s, ""))
	x := []rune(strings.Join(strings.Fields(s), " "))
	return strings.TrimSpace(string(x[:min(len(x), n)]))
}

// dropAddr is what tries are counted by: an address, or the network it's in with IPv6, where one
// home has billions of them.
func dropAddr(r *http.Request) string {
	a, err := netip.ParseAddr(clientIP(r))
	if err != nil {
		return "?"
	}
	if a = a.Unmap(); a.Is6() {
		if p, err := a.WithZone("").Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}

func dropJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(v) != nil {
		jsonErr(w, http.StatusBadRequest, errors.New("bad request"))
		return false
	}
	return true
}

func dropWait(w http.ResponseWriter, d time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(d.Seconds())+1))
	jsonErr(w, http.StatusTooManyRequests, fmt.Errorf("too many tries: wait %s", max(d.Round(time.Second), time.Second)))
}

// open lets a guest in: with the key from the link, the link's password if it has one, and a name.
func (g *dropGuest) open(w http.ResponseWriter, r *http.Request) {
	addr := dropAddr(r)
	release, ok := g.opens.take(addr, "")
	if !ok {
		dropBusy(w)
		return
	}
	defer release()
	var in struct{ Key, Password, Name string }
	if !dropJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	l, found := g.store.link(id)
	want, got := sha256.Sum256([]byte(l.Key)), sha256.Sum256([]byte(in.Key)) // compared even when there is no such link
	if same := subtle.ConstantTimeCompare(want[:], got[:]) == 1; !same || !found || !l.open() {
		// Not counted: nobody guesses 130 random bits, and counting would only let one visitor lock
		// out others who share an address.
		dropGone(w)
		return
	}
	name := dropGuestName(in.Name, 40)
	if l.Pass != "" && in.Password == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"password": true}) // its title only after the password
		return
	}
	if l.Pass != "" {
		addr = id + " " + addr
		if d := max(g.byAddr.wait(addr), g.byLink.wait(id)); d > 0 {
			dropWait(w, d)
			return
		}
		g.hashing.Lock()
		d := max(g.byAddr.wait(addr), g.byLink.wait(id)) // others may have failed meanwhile
		good := d == 0 && dropHashOK(l.Pass, strings.TrimSpace(in.Password))
		if d == 0 && !good {
			g.byAddr.failed(addr, 5, time.Hour)
			g.byLink.failed(id, 30, 15*time.Minute)
		}
		g.hashing.Unlock()
		if d > 0 {
			dropWait(w, d)
			return
		}
		if !good {
			L.Warnf(dropApp, "wrong password for the link %q from %s", l.Name, clientIP(r))
			writeJSON(w, http.StatusUnauthorized, map[string]any{"password": true, "error": "That isn't the password."})
			return
		}
		g.byAddr.clear(addr)
	}
	if name == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"password": l.Pass != "", "title": l.Name})
		return
	}
	who := dropWho{ID: randHex(8), Name: name, Till: time.Now().Add(dropStay).Unix()}
	if old, ok := l.unseal(r); ok { // the same browser with another name
		who.ID = old.ID
	}
	http.SetCookie(w, &http.Cookie{Name: dropCookie, Value: l.seal(who), Path: "/g/" + l.ID, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: isHTTPS(r) || strings.HasPrefix(r.Header.Get("Origin"), "https://"), MaxAge: int(dropStay.Seconds())})
	g.store.mu.Lock()
	if x := g.store.findLocked(l.ID); x != nil {
		x.Opened++
		x.LastOpen = time.Now()
		g.store.saveSoonLocked()
	}
	g.store.mu.Unlock()
	L.Infof(dropApp, "%q opened the link %q from %s", name, l.Name, clientIP(r))
	writeJSON(w, http.StatusOK, g.about(&l, who))
}

// dropVisit is one request of a guest who is in.
type dropVisit struct {
	link dropLink
	who  dropWho
}

// in is the door of everything but the page itself and open: an open link, and its sign-in.
func (g *dropGuest) in(slots *dropSlots, fn func(http.ResponseWriter, *http.Request, dropVisit)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l, ok := g.store.link(r.PathValue("id"))
		if !ok || !l.open() {
			dropGone(w)
			return
		}
		who, ok := l.unseal(r)
		if !ok {
			dropGone(w)
			return
		}
		release, ok := slots.takeFor(l.ID, l.ID+who.ID, dropAddr(r))
		if !ok {
			dropBusy(w)
			return
		}
		defer release()
		fn(w, r, dropVisit{l, who})
	}
}

func dropBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "3")
	jsonErr(w, http.StatusServiceUnavailable, errors.New("too much at once: try again in a moment"))
}

func (g *dropGuest) about(l *dropLink, who dropWho) map[string]any {
	out := map[string]any{"title": l.Name, "look": l.Look, "add": l.takes(), "ends": l.Ends.Add(-time.Second).UnixMilli(), "name": who.Name}
	if l.takes() {
		g.store.mu.Lock()
		out["left"] = max(0, l.MaxBytes-l.Bytes-g.store.comingLocked(l.ID))
		g.store.mu.Unlock()
		out["maxFile"], out["piece"] = l.MaxFile, dropPiece
	}
	return out
}

func (g *dropGuest) info(w http.ResponseWriter, r *http.Request, v dropVisit) {
	writeJSON(w, http.StatusOK, g.about(&v.link, v.who))
}

// ---------- looking ----------

// dir runs fn on the link's folder, with the rights of PUID:PGID. What fn opens stays open after.
func (g *dropGuest) dir(l *dropLink, fn func(dropDir) error) error {
	return asFileUser(g.uid, g.gid, func() error {
		d, err := openDrop(shelfShare(), l.Folder)
		if err != nil {
			return err
		}
		defer d.Close()
		return fn(d)
	})
}

func (g *dropGuest) listAt(l *dropLink, parts []string) (list []dropFile, more bool, err error) {
	err = g.dir(l, func(d dropDir) error {
		sub, err := d.sub(parts)
		if err != nil {
			return err
		}
		defer sub.Close()
		list, more, err = sub.list()
		return err
	})
	return list, more, err
}

func (g *dropGuest) list(w http.ResponseWriter, r *http.Request, v dropVisit) {
	parts, err := dropPath(r.URL.Query().Get("p"))
	if err != nil || !v.link.Look {
		dropGone(w)
		return
	}
	files, more, err := g.listAt(&v.link, parts)
	if err != nil {
		dropGone(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "more": more})
}

// dropBody sends as long as the link is open and the other side keeps taking it.
type dropBody struct {
	http.ResponseWriter
	rc   *http.ResponseController
	live func() bool // the guest may still do this
	next time.Time
	end  time.Time
}

func (g *dropGuest) body(w http.ResponseWriter, l *dropLink) *dropBody {
	// nginx would fetch up to 1 GB ahead and keep it on its disk, and go on with that after the link ended
	w.Header().Set("X-Accel-Buffering", "no")
	return &dropBody{ResponseWriter: w, rc: http.NewResponseController(w), live: func() bool { return g.store.live(l, false) }, end: time.Now().Add(dropSendIn)}
}

func (b *dropBody) Write(p []byte) (n int, err error) {
	for first := true; err == nil && (first || len(p) > 0); first = false { // in parts, so that a slow phone gets its time for each
		part := p[:min(len(p), 64<<10)]
		p = p[len(part):]
		var m int
		m, err = b.write(part)
		n += m
	}
	return n, err
}

func (b *dropBody) write(p []byte) (int, error) {
	if now := time.Now(); now.After(b.next) {
		if !b.live() || now.After(b.end) {
			_ = b.rc.SetWriteDeadline(now) // cut, so that a part doesn't pass for the whole
			return 0, errDropGone
		}
		_ = b.rc.SetWriteDeadline(now.Add(dropStall))
		b.next = now.Add(2 * time.Second)
	}
	return b.ResponseWriter.Write(p)
}

func (g *dropGuest) file(w http.ResponseWriter, r *http.Request, v dropVisit) {
	parts, err := dropPath(r.URL.Query().Get("p"))
	if err != nil || len(parts) == 0 || !v.link.Look {
		dropGone(w)
		return
	}
	var f interface {
		io.ReadSeeker
		io.Closer
	}
	var fi fs.FileInfo
	if err := g.dir(&v.link, func(d dropDir) error {
		x, i, err := d.open(parts)
		if err == nil {
			f, fi = x, i
		}
		return err
	}); err != nil {
		dropGone(w)
		return
	}
	defer f.Close()
	name := parts[len(parts)-1]
	hd := w.Header()
	ct, how := dropType(name)[1], "attachment"
	if ct != "" && r.URL.Query().Get("view") == "1" {
		how = "inline"
	}
	hd.Set("Content-Type", cmp.Or(ct, "application/octet-stream"))
	hd.Set("Content-Disposition", cmp.Or(mime.FormatMediaType(how, map[string]string{"filename": name}), "attachment"))
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
	hd.Set("Cache-Control", "private, no-cache")
	http.ServeContent(g.body(w, &v.link), r, "", fi.ModTime(), f)
}

// preview is the small picture of a photo or a video, made by Shelf.
func (g *dropGuest) preview(w http.ResponseWriter, r *http.Request, v dropVisit) {
	parts, err := dropPath(r.URL.Query().Get("p"))
	if err != nil || len(parts) == 0 || !v.link.Look || g.thumb == nil {
		dropGone(w)
		return
	}
	if k := dropKind(parts[len(parts)-1]); k != "image" && k != "video" {
		dropGone(w)
		return
	}
	if err := g.dir(&v.link, func(d dropDir) error {
		f, _, err := d.open(parts)
		if err == nil {
			_ = f.Close()
		}
		return err
	}); err != nil {
		dropGone(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	b, err := g.draw(ctx, v.link.Folder+"/"+strings.Join(parts, "/"), r.URL.Query().Get("l") == "1")
	if errors.Is(err, context.DeadlineExceeded) {
		dropBusy(w)
		return
	}
	if err != nil {
		dropGone(w)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = g.body(w, &v.link).Write(b)
}

// draw gets a small picture from Shelf, a few at once: making one takes time and memory. Sending it to
// the guest comes after, so that a slow phone holds up nobody else.
func (g *dropGuest) draw(ctx context.Context, rel string, large bool) ([]byte, error) {
	select {
	case g.drawing <- struct{}{}:
		defer func() { <-g.drawing }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	res, err := g.thumb(ctx, rel, large)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/jpeg" {
		return nil, errDropGone
	}
	return io.ReadAll(io.LimitReader(res.Body, 32<<20))
}

// zip sends the folder, or one inside it, as one file.
func (g *dropGuest) zip(w http.ResponseWriter, r *http.Request, v dropVisit) {
	parts, err := dropPath(r.URL.Query().Get("p"))
	if err != nil || !v.link.Look {
		dropGone(w)
		return
	}
	all, err := g.zipList(&v.link, parts, nil)
	if errors.Is(err, errDropZip) {
		jsonErr(w, http.StatusRequestEntityTooLarge, err)
		return
	}
	if err != nil {
		dropGone(w)
		return
	}
	name := v.link.Name
	if len(parts) > 0 {
		name = parts[len(parts)-1]
	}
	if name, err = dropName(name); err != nil {
		name = "files"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	zw := zip.NewWriter(g.body(w, &v.link))
	for _, at := range all {
		if err := g.zipFile(zw, &v.link, at, strings.Join(at[len(parts):], "/")); err != nil {
			panic(http.ErrAbortHandler) // the browser sees that it isn't whole
		}
	}
	_ = zw.Close()
}

// zipList finds the files of a zip first, so that one with too many isn't started.
func (g *dropGuest) zipList(l *dropLink, parts []string, all [][]string) ([][]string, error) {
	list, more, err := g.listAt(l, parts)
	if err != nil {
		return nil, err
	}
	for _, x := range list {
		at := append(append([]string{}, parts...), x.Name)
		if !x.Dir {
			all = append(all, at)
		} else if len(at) <= dropDepth {
			if all, err = g.zipList(l, at, all); err != nil {
				return nil, err
			}
		}
		if more || len(all) > dropZipMax {
			return nil, errDropZip
		}
	}
	return all, nil
}

var errDropZip = errors.New("too many files for one zip")

func (g *dropGuest) zipFile(zw *zip.Writer, l *dropLink, at []string, name string) error {
	var f io.ReadCloser
	var fi fs.FileInfo
	if g.dir(l, func(d dropDir) error {
		o, i, err := d.open(at)
		if err == nil {
			f, fi = o, i
		}
		return err
	}) != nil {
		return nil // gone meanwhile, or not for PUID to read
	}
	defer f.Close()
	// photos and videos don't get smaller, so they go in as they are
	// "\" is a letter on the server, but goes to another folder where Windows unpacks this
	to, err := zw.CreateHeader(&zip.FileHeader{Name: strings.ReplaceAll(name, "\\", "_"), Modified: fi.ModTime(), Method: zip.Store})
	if err == nil {
		_, err = io.Copy(to, f)
	}
	return err
}

// ---------- adding ----------

// comingLocked is what the unfinished uploads of a link, or of all links (""), will take.
func (s *dropStore) comingLocked(link string) (n int64) {
	for _, u := range s.ups {
		if (link == "" || u.Link == link) && u.done == "" {
			n += u.Size
		}
	}
	return n
}

// dropRoom is what guests may still fill of a disk: 5% of it stays free, 10 GB at most, 1 GB at least.
func dropRoom(free, size int64) int64 { return free - max(1<<30, min(size/20, 10<<30)) }

var errDropSum = errors.New("a piece arrived damaged")

var errDropCrowd = errors.New("too many guests are adding files now: this one waits")

var errDropFull = errors.New("the server has no room for this now. Tell the person who sent you the link")

// reserve makes room for an upload under the limits, or says which one is in the way.
func (s *dropStore) reserve(u *dropUpload) (code int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.findLocked(u.Link)
	if l == nil || !l.open() || !l.Add {
		return http.StatusNotFound, errDropGone
	}
	ofLink, ofGuest, all := 0, 0, 0
	for _, x := range s.ups {
		if x.done != "" {
			continue
		}
		all++
		if x.Link == u.Link {
			ofLink++
			if x.Guest == u.Guest {
				ofGuest++
			}
		}
	}
	switch {
	case u.Size > l.MaxFile:
		return http.StatusRequestEntityTooLarge, fmt.Errorf("this file is too large: one file can have %s", dropSize(l.MaxFile))
	case l.Files+ofLink >= dropMaxFiles:
		return http.StatusRequestEntityTooLarge, fmt.Errorf("this link has taken all the files it can (%d)", dropMaxFiles)
	case l.Bytes+s.comingLocked(l.ID)+u.Size > l.MaxBytes:
		return http.StatusRequestEntityTooLarge, fmt.Errorf("there isn't enough room left in this link: it takes %s in all", dropSize(l.MaxBytes))
	case all >= dropMaxOpen:
		return http.StatusServiceUnavailable, errDropCrowd
	case ofGuest >= dropGuestUps || ofLink >= dropLinkOpen:
		return http.StatusServiceUnavailable, errors.New("too many files are on their way: this one waits")
	}
	s.ups[u.ID] = u
	s.saveUpsLocked()
	return 0, nil
}

// dropSize is a size as limits are set: 4 GB, 500 MB.
func dropSize(n int64) string {
	if n >= 1<<30 {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/(1<<30)), ".0") + " GB"
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/(1<<20)), ".0") + " MB"
}

func (g *dropGuest) start(w http.ResponseWriter, r *http.Request, v dropVisit) {
	var in struct {
		Name string
		Size int64
		Time int64
	}
	if !v.link.takes() {
		dropGone(w)
		return
	}
	if !dropJSON(w, r, &in) {
		return
	}
	name, err := dropName(in.Name)
	if err != nil {
		jsonErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	if in.Size <= 0 {
		jsonErr(w, http.StatusUnprocessableEntity, errors.New("this file is empty"))
		return
	}
	u := &dropUpload{ID: randHex(16), Link: v.link.ID, Guest: v.who.ID, By: v.who.Name, Name: name, Size: in.Size, Time: in.Time, Last: time.Now()}
	code, err := g.store.reserve(u)
	if err != nil && code != http.StatusNotFound {
		// Uploads nobody has continued for an hour make way: this link's, or all when the hub has too many.
		crowd := errors.Is(err, errDropCrowd)
		g.dropUploads(func(x *dropUpload) bool {
			return (crowd || x.Link == u.Link) && x.done == "" && !x.busy && time.Since(x.Last) > time.Hour
		})
		code, err = g.store.reserve(u)
	}
	if err != nil {
		if code == http.StatusNotFound {
			dropGone(w)
			return
		}
		jsonErr(w, code, err)
		return
	}
	err = g.dir(&v.link, func(d dropDir) error {
		g.store.mu.Lock()
		coming := g.store.comingLocked("")
		g.store.mu.Unlock()
		if g.room(d.free()) < coming {
			return errDropFull
		}
		if err := d.startPart(u.ID); err != nil {
			return err
		}
		if g.store.upload(u.Link, u.ID) == nil { // the link ended just now
			return d.removePart(u.ID)
		}
		return nil
	})
	if err != nil {
		g.dropUploads(func(x *dropUpload) bool { return x.ID == u.ID })
		g.diskError(w, &v.link, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "at": 0})
}

// diskError tells the guest that it isn't their fault, and the owner's log what it was.
func (g *dropGuest) diskError(w http.ResponseWriter, l *dropLink, err error) {
	if errors.Is(err, errDropFull) || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		L.Once("drop-full:"+l.ID, time.Hour, dropApp, "error", "the link %q can't take more files: the disk is nearly full", l.Name)
		jsonErr(w, http.StatusInsufficientStorage, errDropFull)
		return
	}
	L.Once("drop-disk:"+l.ID, 10*time.Minute, dropApp, "error", "a file for the link %q couldn't be written: %v", l.Name, dropDiskError(err))
	jsonErr(w, http.StatusInternalServerError, errors.New("the server couldn't keep this file. Tell the person who sent you the link"))
}

// upload finds an upload of this link; it may be finished.
func (s *dropStore) upload(link, id string) *dropUpload {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u := s.ups[id]; u != nil && u.Link == link {
		return u
	}
	return nil
}

// finished is the answer for an upload that's in: its name only for guests who may look.
func (g *dropGuest) finished(w http.ResponseWriter, l *dropLink, name string) {
	out := map[string]any{"done": true}
	if l.Look {
		out["name"] = name
	}
	writeJSON(w, http.StatusOK, out)
}

var reDropUp = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (g *dropGuest) progress(w http.ResponseWriter, r *http.Request, v dropVisit) {
	u := g.store.upload(v.link.ID, r.PathValue("up"))
	if u == nil {
		dropGone(w)
		return
	}
	if name := g.store.doneAs(u); name != "" {
		g.finished(w, &v.link, name)
		return
	}
	var at int64
	if g.dir(&v.link, func(d dropDir) error {
		f, fi, err := d.openPart(u.ID)
		if err == nil {
			at = fi.Size()
			_ = f.Close()
		}
		return err
	}) != nil {
		dropGone(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"at": at})
}

func (s *dropStore) doneAs(u *dropUpload) string { s.mu.Lock(); defer s.mu.Unlock(); return u.done }

// claim takes an upload for one piece. Two at once would write over each other.
func (s *dropStore) claim(u *dropUpload) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u.busy || u.done != "" || s.ups[u.ID] != u {
		return false
	}
	u.busy = true
	return true
}

func (s *dropStore) letGo(u *dropUpload) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u.busy, u.Last = false, time.Now()
}

// dropInput is a piece coming in: as long as something keeps coming, and the link is open.
type dropInput struct {
	r    io.Reader
	rc   *http.ResponseController
	live func() bool // the guest may still do this
	next time.Time
	end  time.Time
}

func (b *dropInput) Read(p []byte) (int, error) {
	if now := time.Now(); now.After(b.next) {
		if !b.live() || now.After(b.end) {
			return 0, errDropGone
		}
		_ = b.rc.SetReadDeadline(now.Add(dropStall))
		_ = b.rc.SetWriteDeadline(now.Add(2 * dropStall))
		b.next = now.Add(2 * time.Second)
	}
	return b.r.Read(p)
}

// piece takes the next piece of a file. What came before a break is kept, so the page asks how far
// it got (progress) and goes on from there.
func (g *dropGuest) piece(w http.ResponseWriter, r *http.Request, v dropVisit) {
	u := g.store.upload(v.link.ID, r.PathValue("up"))
	if u == nil || !v.link.takes() {
		dropGone(w)
		return
	}
	if name := g.store.doneAs(u); name != "" {
		g.finished(w, &v.link, name)
		return
	}
	at, err := strconv.ParseInt(r.URL.Query().Get("at"), 10, 64)
	if err != nil || at < 0 || r.ContentLength < 0 || r.ContentLength > dropPiece || at > u.Size-r.ContentLength || r.ContentLength == 0 && at < u.Size { // an empty one at the end finishes a file whose last step failed
		jsonErr(w, http.StatusBadRequest, errors.New("bad request"))
		return
	}
	if !g.store.claim(u) {
		writeJSON(w, http.StatusConflict, map[string]any{"busy": true})
		return
	}
	defer g.store.letGo(u)
	var f interface {
		io.WriterAt
		io.Closer
	}
	var have int64
	err = g.dir(&v.link, func(d dropDir) error {
		if g.room(d.free()) < r.ContentLength {
			return errDropFull
		}
		x, fi, err := d.openPart(u.ID)
		if err == nil {
			f, have = x, fi.Size()
		}
		return err
	})
	if errors.Is(err, fs.ErrNotExist) { // removed on the server: the page starts it again
		g.dropUploads(func(x *dropUpload) bool { return x.ID == u.ID })
		dropGone(w)
		return
	}
	if err != nil {
		g.diskError(w, &v.link, err)
		return
	}
	if have != at {
		_ = f.Close()
		writeJSON(w, http.StatusConflict, map[string]any{"at": have})
		return
	}
	in := &dropInput{r: io.LimitReader(r.Body, r.ContentLength), rc: http.NewResponseController(w), live: func() bool { return g.store.live(&v.link, true) }, end: time.Now().Add(dropPieceIn)}
	to := &dropAt{w: f, at: at}
	h := sha256.New()
	_, err = io.CopyBuffer(struct{ io.Writer }{to}, io.TeeReader(in, h), make([]byte, 128<<10))
	if want := r.Header.Get("X-Sum"); err == nil && to.failed == nil && want != "" && !strings.EqualFold(want, hex.EncodeToString(h.Sum(nil))) {
		// it was changed on its way: what came before it stays, and the page sends it again
		if x, ok := f.(interface{ Truncate(int64) error }); ok {
			to.failed = x.Truncate(at)
		}
		to.at, err = at, errDropSum
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if to.failed != nil {
		g.diskError(w, &v.link, to.failed)
		return
	}
	if err != nil { // the connection broke, or the link ended
		if !g.store.live(&v.link, true) {
			dropGone(w)
			return
		}
		writeJSON(w, http.StatusConflict, map[string]any{"at": to.at})
		return
	}
	if to.at < u.Size {
		writeJSON(w, http.StatusOK, map[string]any{"at": to.at})
		return
	}
	var name string
	if err := g.dir(&v.link, func(d dropDir) (err error) {
		if !g.store.live(&v.link, true) || g.store.upload(u.Link, u.ID) == nil {
			return errDropGone
		}
		// the date the file has on the guest's phone, if it can be true
		if t := time.UnixMilli(u.Time); t.Year() >= 1980 && t.Before(time.Now().Add(24*time.Hour)) {
			_ = d.root.Chtimes(dropPart(u.ID), t, t)
		}
		name, err = d.place(u.ID, u.Name)
		return err
	}); err != nil {
		if errors.Is(err, errDropGone) {
			dropGone(w)
			return
		}
		g.diskError(w, &v.link, err)
		return
	}
	g.store.added(u, name, clientIP(r))
	L.Debugf(dropApp, "%q added a file of %s to the link %q", u.By, bytesText(u.Size), v.link.Name)
	g.finished(w, &v.link, name)
}

type dropAt struct {
	w      io.WriterAt
	at     int64
	failed error // the disk's error, as opposed to the network's
}

func (a *dropAt) Write(p []byte) (int, error) {
	n, err := a.w.WriteAt(p, a.at)
	a.at += int64(n)
	a.failed = err
	return n, err
}

// added puts a finished file in the owner's list.
func (s *dropStore) added(u *dropUpload, name, from string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u.done = name
	s.saveUpsLocked()
	l := s.findLocked(u.Link)
	if l == nil {
		return
	}
	l.Files++
	l.Bytes += u.Size
	list := append(l.Added, dropAdded{At: time.Now(), By: u.By, File: name, Size: u.Size, From: from})
	if len(list) > dropLog+100 {
		list = append([]dropAdded{}, list[len(list)-dropLog:]...) // a new one: others may be reading the old one
	}
	l.Added = list
	s.saveSoonLocked()
}

func (g *dropGuest) cancel(w http.ResponseWriter, r *http.Request, v dropVisit) {
	id := r.PathValue("up")
	if !reDropUp.MatchString(id) || g.store.upload(v.link.ID, id) == nil {
		dropGone(w)
		return
	}
	g.dropUploads(func(u *dropUpload) bool { return u.ID == id && u.done == "" })
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// dropUploads forgets the uploads that match and removes what arrived of them.
func (g *dropGuest) dropUploads(match func(*dropUpload) bool) {
	s := g.store
	s.mu.Lock()
	gone := map[string][]string{} // folder -> uploads
	n := 0
	for id, u := range s.ups {
		if !match(u) {
			continue
		}
		if l := s.findLocked(u.Link); l != nil && u.done == "" {
			gone[l.Folder] = append(gone[l.Folder], id)
		}
		delete(s.ups, id)
		n++
	}
	if n > 0 {
		s.saveUpsLocked()
	}
	s.mu.Unlock()
	for folder, ids := range gone {
		_ = g.dir(&dropLink{Folder: folder}, func(d dropDir) error {
			for _, id := range ids {
				_ = d.removePart(id)
			}
			return nil
		})
	}
}

// tidy removes uploads nobody has continued for a day and those of ended links. With strays, it also
// looks in the links' folders for ones the hub doesn't know, as after a restore.
func (g *dropGuest) tidy(strays bool) {
	g.dropUploads(func(u *dropUpload) bool {
		if u.done != "" {
			return time.Since(u.Last) > time.Hour
		}
		l := g.store.findLocked(u.Link)
		return !u.busy && (time.Since(u.Last) > dropIdle || l == nil || !l.open())
	})
	if !strays {
		return
	}
	g.store.mu.Lock()
	folders := map[string]bool{}
	for _, l := range g.store.list {
		folders[l.Folder] = true
	}
	g.store.mu.Unlock()
	for f := range folders {
		_ = g.dir(&dropLink{Folder: f}, func(d dropDir) error {
			if n := d.oldParts(func(id string) bool { g.store.mu.Lock(); defer g.store.mu.Unlock(); return g.store.ups[id] != nil }); n > 0 {
				L.Infof(dropApp, "removed %d unfinished uploads from %s", n, f)
			}
			return nil
		})
	}
}

// ---------- limits ----------

// dropSlots limits how much goes on at once: for each guest, for one address (where many guests can
// be, or one with many names), for one link and for all of them.
type dropSlots struct {
	each, all int
	mu        sync.Mutex
	n         int
	by        map[string]int
}

func newDropSlots(each, all int) *dropSlots {
	return &dropSlots{each: each, all: all, by: map[string]int{}}
}

const dropPerAddr = 4 // times what one guest may

func (s *dropSlots) take(guest, addr string) (release func(), ok bool) {
	return s.takeFor("", guest, addr)
}

// takeFor is take for a guest of a link. One link never gets everything, so that its guests can't shut
// out those of the others.
func (s *dropSlots) takeFor(link, guest, addr string) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n >= s.all || s.by["g"+guest] >= s.each || addr != "" && s.by["a"+addr] >= s.each*dropPerAddr || link != "" && s.by["l"+link] >= s.all-max(1, s.all/4) {
		return nil, false
	}
	keys := []string{"g" + guest, "a" + addr, "l" + link}
	s.n++
	for _, k := range keys {
		s.by[k]++
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.n--
		for _, k := range keys {
			if s.by[k]--; s.by[k] <= 0 {
				delete(s.by, k)
			}
		}
	}, true
}

// dropTries counts failed tries, and makes whoever fails too often wait longer each time.
type dropTries struct {
	mu sync.Mutex
	m  map[string]*dropFails
}

type dropFails struct {
	n           int
	last, until time.Time
}

func (t *dropTries) wait(key string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if f := t.m[key]; f != nil {
		return max(0, time.Until(f.until))
	}
	return 0
}

// failed counts one. The first ones, up to free, cost nothing.
func (t *dropTries) failed(key string, free int, longest time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if t.m == nil {
		t.m = map[string]*dropFails{}
	}
	for k := range t.m { // strangers can't fill the memory. Each link has its own count too, so this gives no free tries
		if len(t.m) < 5000 {
			break
		}
		delete(t.m, k)
	}
	f := t.m[key]
	if f == nil || now.Sub(f.last) > 2*time.Hour {
		f = &dropFails{}
		t.m[key] = f
	}
	f.n++
	f.last = now
	if f.n >= free {
		f.until = now.Add(min(longest, 30*time.Second<<min(f.n-free, 10)))
	}
}

func (t *dropTries) clear(key string) { t.mu.Lock(); delete(t.m, key); t.mu.Unlock() }

// limitDropConns limits the open connections: all of them, and those of one address, unless that's a
// proxy, behind which everyone has the same one.
func limitDropConns(l net.Listener) net.Listener {
	return &dropConns{Listener: l, slots: newDropSlots(256, 1024)}
}

type dropConns struct {
	net.Listener
	slots *dropSlots
}

type dropConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *dropConn) Close() error { c.once.Do(c.release); return c.Conn.Close() }

func (l *dropConns) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		who := c.RemoteAddr().String()
		if ap, err := netip.ParseAddrPort(who); err == nil {
			if a := ap.Addr().Unmap(); !isLocalAddr(a) && !inPrefixes(a, cloudflareRanges) {
				who = a.String() // otherwise with its port, so that each counts by itself
			}
		}
		if release, ok := l.slots.take(who, ""); ok {
			return &dropConn{Conn: c, release: release}, nil
		}
		_ = c.Close()
	}
}
