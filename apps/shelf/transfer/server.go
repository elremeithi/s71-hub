package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Options says how a server takes files.
type Options struct {
	State string // a folder for what's known of the files on their way
	// Dir is where the pieces of a file for this address are put together: best on the disk it ends up on,
	// so that it only has to be renamed there. Empty: in State.
	Dir   func(r *http.Request, method string, to *url.URL) string
	Owner func(r *http.Request) string                            // whose files these are; others can't see them
	Allow func(r *http.Request, method string, to *url.URL) error // may this visitor send there? The address itself asks again.
	Own   func(path string)                                       // a new file is there: gives it its owner and rights
	Inner http.Handler                                            // the addresses that files are for
	Log   func(format string, a ...any)
	Name  string        // how the names of files on their way begin; ".raidpilot-part-"
	Keep  time.Duration // how long a file nobody goes on with is kept; 7 days
}

const (
	partName  = ".raidpilot-part-"
	mostOpen  = 1000             // of one owner
	patience  = 20 * time.Second // a request waits this long for the answer of the address; then the sender asks again
	mostReply = 4 << 20
	spare     = 256 << 20
)

// State is what a sender is told.
type State struct {
	ID    string `json:"id"`
	Size  int64  `json:"size"`
	Piece int64  `json:"piece"`
	Have  string `json:"have"` // a bit for each piece, the first is the highest of the first byte
	Count int    `json:"count"`
	State string `json:"state"`           // open, working (the address has it), done, failed (the address said no; finish tries again)
	Code  int    `json:"code,omitempty"`  // the address's answer
	Type  string `json:"type,omitempty"`  //
	Body  []byte `json:"body,omitempty"`  //
	Bad   []int  `json:"bad,omitempty"`   // pieces that arrived damaged
	Error string `json:"error,omitempty"` //
}

// Start is what a sender says of a file.
type Start struct {
	Key    string            `json:"key"` // the sender's own name for it, the same after a restart
	Run    string            `json:"run"` // another one for each time it's sent on purpose
	To     string            `json:"to"`
	Method string            `json:"method"`
	Type   string            `json:"type"`
	Size   int64             `json:"size"`
	Head   map[string]string `json:"head,omitempty"` // headers for the address, X-… only
	Root   string            `json:"root,omitempty"`
}

type file struct {
	Start
	ID, Owner, Part string
	Piece           int64
	Status          string
	Code            int
	Kind            string
	Body            []byte
	Used            time.Time

	mu      sync.Mutex
	sums    []Hash
	got     []bool
	n       int
	restart bool // it was read from the disk after a restart: checked whole before it's handed on
	busy    int  // requests that write to it
	gone    bool
	ready   chan struct{} // closed when the address has answered
}

type Server struct {
	o     Options
	mu    sync.Mutex
	files map[string]*file
	room  chan struct{} // pieces in memory at once
	mux   *http.ServeMux
}

// New is a server for the addresses below prefix, such as /api/pieces.
func New(prefix string, o Options) (*Server, error) {
	if o.Keep == 0 {
		o.Keep = 7 * 24 * time.Hour
	}
	if o.Name == "" {
		o.Name = partName
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	if o.Own == nil {
		o.Own = func(string) {}
	}
	if err := os.MkdirAll(o.State, 0o700); err != nil {
		return nil, err
	}
	s := &Server{o: o, files: map[string]*file{}, room: make(chan struct{}, 24), mux: http.NewServeMux()}
	s.load()
	s.mux.HandleFunc("POST "+prefix+"/start", s.start)
	s.mux.HandleFunc("PUT "+prefix+"/one", s.one)
	s.mux.HandleFunc("GET "+prefix+"/read", s.read)
	s.mux.HandleFunc("GET "+prefix+"/{id}", s.with(s.state))
	s.mux.HandleFunc("PUT "+prefix+"/{id}", s.with(s.put))
	s.mux.HandleFunc("POST "+prefix+"/{id}/finish", s.with(s.finish))
	s.mux.HandleFunc("DELETE "+prefix+"/{id}", s.with(func(w http.ResponseWriter, r *http.Request, f *file) {
		s.forget(f)
		reply(w, 200, State{ID: f.ID, State: "gone"})
	}))
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func reply(w http.ResponseWriter, code int, v State) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, code int, text string) {
	reply(w, code, State{Error: text, State: "refused"})
}

func (f *file) state() State {
	bits := make([]byte, (len(f.got)+7)/8)
	for i, g := range f.got {
		if g {
			bits[i/8] |= 0x80 >> (i % 8)
		}
	}
	return State{ID: f.ID, Size: f.Size, Piece: f.Piece, Have: base64.StdEncoding.EncodeToString(bits), Count: f.n, State: f.Status, Code: f.Code, Type: f.Kind, Body: f.Body}
}

// ---------- what's on the disk ----------

func (s *Server) meta(f *file) string { return filepath.Join(s.o.State, f.ID+".json") }
func (s *Server) list(f *file) string { return filepath.Join(s.o.State, f.ID+".pieces") }

func (s *Server) save(f *file) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	t := s.meta(f) + ".new"
	if err := os.WriteFile(t, b, 0o600); err != nil {
		return err
	}
	return os.Rename(t, s.meta(f))
}

var fileID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (s *Server) load() {
	l, _ := filepath.Glob(filepath.Join(s.o.State, "*.json"))
	for _, p := range l {
		f := &file{}
		b, err := os.ReadFile(p)
		if err != nil || json.Unmarshal(b, f) != nil || f.ID+".json" != filepath.Base(p) || !fileID.MatchString(f.ID) || f.Size < 0 || f.Piece < MinPiece || filepath.Base(f.Part) != partName+f.ID {
			continue
		}
		n := Count(f.Size, f.Piece)
		if n > maxCount {
			continue
		}
		f.sums, f.got, f.restart = make([]Hash, n), make([]bool, n), true
		if f.Status == "working" { // stopped in the middle: the sender asks for it again
			f.Status = "open"
		}
		if fi, err := os.Stat(f.Part); err == nil && fi.Size() == f.Size {
			b, _ := os.ReadFile(s.list(f))
			for ; len(b) >= 4+Sum; b = b[4+Sum:] {
				i, h := int(binary.BigEndian.Uint32(b)), Hash(b[4:4+Sum])
				if i < n && h != (Hash{}) {
					if !f.got[i] {
						f.n++
					}
					f.got[i], f.sums[i] = true, h
				}
			}
		}
		s.files[f.ID] = f
	}
	s.clean()
}

// clean forgets what nobody goes on with. It's called when a new file comes, and at the start.
func (s *Server) clean() {
	var old []*file
	s.mu.Lock()
	for _, f := range s.files {
		f.mu.Lock()
		age := time.Since(f.Used)
		if f.busy == 0 && f.Status != "working" && (age > s.o.Keep || f.Status == "done" && age > 24*time.Hour) {
			old = append(old, f)
		}
		f.mu.Unlock()
	}
	s.mu.Unlock()
	for _, f := range old {
		s.forget(f)
	}
}

func (s *Server) forget(f *file) {
	s.mu.Lock()
	if s.files[f.ID] == f {
		delete(s.files, f.ID)
	}
	s.mu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone {
		return
	}
	f.gone = true
	_ = os.Remove(s.meta(f))
	_ = os.Remove(s.list(f))
	if f.Status != "working" { // else it goes when the address is done with it
		_ = os.Remove(f.Part)
	}
}

// Close is for tests: nothing is lost without it.
func (s *Server) Close() {}

// ---------- taking a file ----------

// plainPath: a path with /../ in it could look like another one to whoever decides what may be reached.
func plainPath(p string) bool { return path.Clean(p) == strings.TrimSuffix(p, "/") || p == "/" }

func (s *Server) begin(r *http.Request, in Start) (*file, int, error) {
	if in.Method == "" {
		in.Method = http.MethodPost
	}
	to, err := url.Parse(in.To)
	if err != nil || !strings.HasPrefix(in.To, "/") || strings.HasPrefix(in.To, "//") || to.Host != "" || to.Fragment != "" || !plainPath(to.Path) || in.Method != http.MethodPost && in.Method != http.MethodPut {
		return nil, 400, errors.New("this isn't an address for a file")
	}
	if len(in.Key) < 8 || len(in.Key) > 200 || len(in.Run) > 100 || len(in.To) > 8<<10 || in.Size < 0 || in.Size > 1<<45 || len(in.Head) > 8 {
		return nil, 400, errors.New("bad request")
	}
	for k, v := range in.Head {
		if !strings.HasPrefix(http.CanonicalHeaderKey(k), "X-") || len(v) > 1000 || strings.ContainsAny(v, "\r\n") {
			return nil, 400, errors.New("bad request")
		}
	}
	if _, p := s.mux.Handler(&http.Request{Method: in.Method, URL: to}); p != "" {
		return nil, 400, errors.New("this isn't an address for a file")
	}
	if s.o.Allow != nil {
		if err := s.o.Allow(r, in.Method, to); err != nil {
			return nil, 403, err
		}
	}
	owner := s.o.Owner(r)
	sum := sha256.Sum256([]byte(owner + "\x00" + in.Method + "\x00" + in.To + "\x00" + strconv.FormatInt(in.Size, 10) + "\x00" + in.Key))
	id := hex.EncodeToString(sum[:16])

	s.mu.Lock()
	f, mine := s.files[id], 0
	for _, x := range s.files {
		if x.Owner == owner {
			mine++
		}
	}
	s.mu.Unlock()
	if f != nil {
		f.mu.Lock()
		again := f.Status == "done" && f.Run != in.Run // it was sent before, and is now sent once more on purpose
		f.Head, f.Type, f.Used = in.Head, in.Type, time.Now()
		if !again {
			f.Run = in.Run
		}
		f.mu.Unlock()
		if !again {
			s.whole(f)
			return f, 200, nil
		}
		s.forget(f)
	}
	s.clean()
	if mine >= mostOpen {
		return nil, 429, errors.New("too many files at once")
	}
	dir := ""
	if s.o.Dir != nil {
		dir = s.o.Dir(r, in.Method, to)
	}
	if dir == "" {
		dir = s.o.State
	}
	if free, ok := freeSpace(dir); ok && in.Size > 0 && in.Size+spare > free {
		return nil, 507, errors.New("there isn't enough space on the server for this file")
	}
	f = &file{Start: in, ID: id, Owner: owner, Part: filepath.Join(dir, s.o.Name+id), Piece: PieceSize(in.Size), Status: "open", Used: time.Now()}
	n := Count(in.Size, f.Piece)
	f.sums, f.got = make([]Hash, n), make([]bool, n)
	s.mu.Lock()
	defer s.mu.Unlock()
	if x := s.files[id]; x != nil { // another request was faster
		return x, 200, nil
	}
	if err := s.fresh(f); err != nil {
		return nil, 507, fmt.Errorf("the server can't write the file: %w", plain(err))
	}
	if err := s.save(f); err != nil {
		_ = os.Remove(f.Part)
		return nil, 507, fmt.Errorf("the server can't write the file: %w", plain(err))
	}
	s.files[id] = f
	return f, 200, nil
}

// plain leaves the server's own paths out of an error.
func plain(err error) error {
	var p *os.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}

func (s *Server) fresh(f *file) error {
	_ = os.Remove(s.list(f))
	p, err := os.OpenFile(f.Part, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
	if err != nil {
		return err
	}
	err = p.Truncate(f.Size)
	if e := p.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(f.Part)
		return err
	}
	s.o.Own(f.Part)
	return nil
}

// whole sees whether the pieces are still there: someone may have tidied up.
func (s *Server) whole(f *file) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Status == "working" || f.Status == "done" || f.busy > 0 {
		return
	}
	if fi, err := os.Stat(f.Part); err != nil || fi.Size() != f.Size {
		clear(f.got)
		f.n = 0
		f.Status = "open"
		_ = s.fresh(f)
	}
}

func (s *Server) with(h func(http.ResponseWriter, *http.Request, *file)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		f := s.files[r.PathValue("id")]
		s.mu.Unlock()
		if f == nil || f.Owner != s.o.Owner(r) {
			refuse(w, 404, "the server doesn't know this file any more: it's started again")
			return
		}
		f.mu.Lock()
		f.Used = time.Now()
		f.mu.Unlock()
		h(w, r, f)
	}
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	var in Start
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in) != nil {
		refuse(w, 400, "bad request")
		return
	}
	f, code, err := s.begin(r, in)
	if err != nil {
		refuse(w, code, err.Error())
		return
	}
	s.state(w, r, f)
}

// state answers with what's there. With ?wait=1 it waits a while for the address's answer.
func (s *Server) state(w http.ResponseWriter, r *http.Request, f *file) {
	if r.URL.Query().Get("wait") == "1" {
		s.wait(r, f)
	}
	f.mu.Lock()
	st := f.state()
	f.mu.Unlock()
	reply(w, 200, st)
}

func (s *Server) wait(r *http.Request, f *file) {
	f.mu.Lock()
	c, on := f.ready, f.Status == "working"
	f.mu.Unlock()
	if !on {
		return
	}
	t := time.NewTimer(patience)
	defer t.Stop()
	select {
	case <-c:
	case <-t.C:
	case <-r.Context().Done():
	}
}

var (
	errChanged = errors.New("the file changed while it was being sent")
	errFull    = errors.New("the disk of the server is full")
)

func (s *Server) put(w http.ResponseWriter, r *http.Request, f *file) {
	from, err := strconv.Atoi(r.URL.Query().Get("from"))
	if err != nil || from < 0 || from >= max(1, len(f.got)) {
		refuse(w, 400, "bad request")
		return
	}
	bad, err := s.take(w, r, f, from)
	f.mu.Lock()
	st := f.state()
	f.mu.Unlock()
	st.Bad = bad
	code := 200
	switch {
	case errors.Is(err, errChanged):
		code = 409
	case errors.Is(err, errFull):
		code = 507
	case errors.Is(err, errGone):
		code = 404
	case errors.Is(err, errBusy):
		w.Header().Set("Retry-After", "2")
		code = 503
	case err != nil:
		code = 500
	case len(bad) > 0:
		code = 422
	default: // the sender knows what it sent; the whole list would be 20 KB each time with a big file
		st.Have = ""
	}
	if err != nil {
		st.Error = err.Error()
	}
	reply(w, code, st)
}

var errGone, errBusy = errors.New("the server doesn't know this file any more"), errors.New("the server is busy")

// take reads pieces from a request, checks each and writes it. What arrived whole counts, also when the
// connection breaks after it.
func (s *Server) take(w http.ResponseWriter, r *http.Request, f *file, from int) (bad []int, err error) {
	f.mu.Lock()
	if f.gone {
		f.mu.Unlock()
		return nil, errGone
	}
	if f.Status == "working" || f.Status == "done" { // a late copy of something that's there long since
		f.mu.Unlock()
		return nil, nil
	}
	f.busy++
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.busy--
		f.Used = time.Now()
		f.mu.Unlock()
	}()
	select {
	case s.room <- struct{}{}:
		defer func() { <-s.room }()
	case <-time.After(10 * time.Second):
		return nil, errBusy
	case <-r.Context().Done():
		return nil, nil
	}
	p, err := os.OpenFile(f.Part, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) { // someone removed it: from the beginning, then
		f.mu.Lock()
		clear(f.got)
		f.n = 0
		err = s.fresh(f)
		f.mu.Unlock()
		if err == nil {
			p, err = os.OpenFile(f.Part, os.O_RDWR, 0)
		}
	}
	if err != nil {
		return nil, plain(err)
	}
	defer p.Close()

	// Pieces are written down as there only once the disk has them, so that a power cut can't make a hole.
	var fresh []byte
	keep := func() error {
		if len(fresh) == 0 {
			return nil
		}
		if err := p.Sync(); err != nil {
			return err
		}
		l, err := os.OpenFile(s.list(f), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		_, err = l.Write(fresh)
		if e := l.Close(); err == nil {
			err = e
		}
		fresh = fresh[:0]
		return err
	}
	defer func() {
		if e := keep(); e != nil && err == nil {
			err = plain(e)
		}
		if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
			err = errFull
		}
	}()

	rc := http.NewResponseController(w)
	buf := make([]byte, f.Piece)
	last := time.Now()
	for i := from; i < len(f.got); i++ {
		_ = rc.SetReadDeadline(time.Now().Add(2 * time.Minute)) // for one piece: that's 4 KB a second at the least
		_ = rc.SetWriteDeadline(time.Now().Add(3 * time.Minute))
		var sum Hash
		if _, e := io.ReadFull(r.Body, sum[:]); e != nil {
			return bad, nil
		}
		b := buf[:min(f.Piece, f.Size-int64(i)*f.Piece)]
		if _, e := io.ReadFull(r.Body, b); e != nil {
			return bad, nil
		}
		if PieceSum(b, f.Piece, len(f.got) == 1) != sum {
			bad = append(bad, i)
			continue
		}
		f.mu.Lock()
		had, same, gone := f.got[i], f.sums[i] == sum, f.gone
		f.mu.Unlock()
		if gone {
			return bad, errGone
		}
		if had && same {
			continue
		}
		if had {
			return bad, errChanged
		}
		if _, e := p.WriteAt(b, int64(i)*f.Piece); e != nil {
			return bad, plain(e)
		}
		f.mu.Lock()
		if !f.got[i] {
			f.got[i], f.sums[i] = true, sum
			f.n++
		}
		f.mu.Unlock()
		fresh = append(binary.BigEndian.AppendUint32(fresh, uint32(i)), sum[:]...)
		if time.Since(last) > 3*time.Second {
			if e := keep(); e != nil {
				return bad, plain(e)
			}
			last = time.Now()
		}
	}
	return bad, nil
}

func (s *Server) finish(w http.ResponseWriter, r *http.Request, f *file) {
	var in struct{ Root string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in) != nil {
		refuse(w, 400, "bad request")
		return
	}
	s.hand(w, r, f, in.Root)
}

// hand gives the whole file to its address, as if it had come in one request from this visitor, and
// answers with what the address said.
func (s *Server) hand(w http.ResponseWriter, r *http.Request, f *file, root string) {
	f.mu.Lock()
	switch {
	case f.gone:
		f.mu.Unlock()
		refuse(w, 404, errGone.Error())
		return
	case f.Status == "open" || f.Status == "failed":
		if f.n < len(f.got) || f.busy > 0 {
			st := f.state()
			f.mu.Unlock()
			st.Error = "pieces are missing"
			reply(w, 409, st)
			return
		}
		if sum := Root(f.sums, f.Piece); root != "" && !strings.EqualFold(root, hex.EncodeToString(sum[:])) {
			f.mu.Unlock()
			s.forget(f)
			refuse(w, 409, errChanged.Error())
			return
		}
		f.Status, f.Code, f.Body, f.Kind, f.ready = "working", 0, nil, "", make(chan struct{})
		_ = s.save(f)
		go s.deliver(f, visitor(r))
	}
	f.mu.Unlock()
	s.wait(r, f)
	f.mu.Lock()
	st := f.state()
	f.mu.Unlock()
	code := 200
	if st.State == "working" {
		code = 202
	}
	reply(w, code, st)
}

// visitor is a request with who sent r, and nothing else of it.
func visitor(r *http.Request) *http.Request {
	x := r.Clone(context.WithoutCancel(r.Context()))
	x.Body, x.ContentLength, x.TransferEncoding, x.Trailer, x.Form, x.PostForm, x.MultipartForm = http.NoBody, 0, nil, nil, nil, nil, nil
	x.Pattern = ""
	for _, h := range []string{"Content-Length", "Content-Type", "Content-Encoding", "Transfer-Encoding", "Range", "If-Range", "If-Match", "If-None-Match", "If-Modified-Since", "Expect", "X-Transfer", "Connection", "Upgrade"} {
		x.Header.Del(h)
	}
	return x
}

func aim(x *http.Request, method, to string) {
	u, _ := url.Parse(to) // looked at in begin
	x.Method, x.URL, x.RequestURI = method, u, u.RequestURI()
}

func (s *Server) deliver(f *file, x *http.Request) {
	aim(x, f.Method, f.To)
	if f.Type != "" {
		x.Header.Set("Content-Type", f.Type)
	}
	for k, v := range f.Head {
		x.Header.Set(k, v)
	}
	a := &answer{head: http.Header{}, most: mostReply}
	missing, err := s.verify(f)
	if err == nil && len(missing) == 0 {
		var p *os.File
		if p, err = os.Open(f.Part); err == nil {
			x.Body, x.ContentLength = &Body{File: p, path: f.Part}, f.Size
			if f.Size == 0 {
				x.Body = &Body{File: p, path: f.Part}
			}
			func() {
				defer func() {
					if e := recover(); e != nil {
						err = fmt.Errorf("%v", e)
					}
				}()
				s.o.Inner.ServeHTTP(a, x)
			}()
			_ = p.Close()
		}
	}
	f.mu.Lock()
	switch {
	case len(missing) > 0: // the disk lost pieces: they're asked for again
		s.o.Log("%d pieces of a file for %s were damaged on the disk, and are sent again", len(missing), x.URL.Path)
		for _, i := range missing {
			if f.got[i] {
				f.got[i] = false
				f.n--
			}
		}
		f.Status = "open"
	case err != nil:
		s.o.Log("a file for %s: %v", x.URL.Path, err)
		f.Status, f.Code, f.Kind, f.Body = "failed", 500, "application/json", []byte(`{"error":"the server couldn't take the file"}`)
	default:
		f.Status, f.Code, f.Kind, f.Body = "done", a.status(), a.head.Get("Content-Type"), a.body.Bytes()
		if f.Code >= 400 {
			f.Status = "failed" // the pieces stay: perhaps it works later
		}
	}
	f.Used = time.Now()
	if f.Status == "done" || f.gone {
		_ = os.Remove(f.Part)
		_ = os.Remove(s.list(f))
	}
	if !f.gone {
		_ = s.save(f)
	}
	close(f.ready)
	f.mu.Unlock()
}

// verify reads a file once more that was begun before the server started, and says what's damaged.
func (s *Server) verify(f *file) (bad []int, err error) {
	f.mu.Lock()
	need := f.restart
	f.restart = false
	f.mu.Unlock()
	if !need {
		return nil, nil
	}
	p, err := os.Open(f.Part)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			for i := range f.got {
				bad = append(bad, i)
			}
			return bad, nil
		}
		return nil, err
	}
	defer p.Close()
	buf := make([]byte, f.Piece)
	for i := range f.got {
		b := buf[:min(f.Piece, f.Size-int64(i)*f.Piece)]
		if _, err := p.ReadAt(b, int64(i)*f.Piece); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if PieceSum(b, f.Piece, len(f.got) == 1) != f.sums[i] {
			bad = append(bad, i)
		}
	}
	return bad, nil
}

// one takes a small file in a single request.
func (s *Server) one(w http.ResponseWriter, r *http.Request) {
	var in Start
	b, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Transfer"))
	if err != nil || json.Unmarshal(b, &in) != nil {
		refuse(w, 400, "bad request")
		return
	}
	f, code, err := s.begin(r, in)
	if err != nil {
		refuse(w, code, err.Error())
		return
	}
	bad, err := s.take(w, r, f, 0)
	if err != nil || len(bad) > 0 {
		f.mu.Lock()
		st := f.state()
		f.mu.Unlock()
		st.Bad = bad
		if err != nil {
			st.Error = err.Error()
		}
		reply(w, 422, st) // the sender goes on piece by piece
		return
	}
	s.hand(w, r, f, in.Root)
}

// Body is the body of a request that came in pieces.
type Body struct {
	*os.File
	path string
}

// Take moves the whole file to dst when it came in pieces and is on the same disk, instead of copying it.
// dst may be there, empty. False: nothing happened, read the request's body as always.
func Take(r *http.Request, dst string) (int64, bool) {
	b, ok := r.Body.(*Body)
	if !ok {
		return 0, false
	}
	fi, err := b.Stat()
	if err != nil || os.Rename(b.path, dst) != nil {
		return 0, false
	}
	return fi.Size(), true
}

// answer collects what an address says.
type answer struct {
	head http.Header
	code int
	body bytes.Buffer
	most int
}

func (a *answer) Header() http.Header { return a.head }
func (a *answer) status() int {
	if a.code == 0 {
		return 200
	}
	return a.code
}
func (a *answer) WriteHeader(c int) {
	if a.code == 0 && c >= 200 {
		a.code = c
	}
}
func (a *answer) Write(b []byte) (int, error) {
	a.WriteHeader(200)
	if n := a.most - a.body.Len(); n > 0 {
		a.body.Write(b[:min(n, len(b))])
	}
	return len(b), nil
}
func (a *answer) Flush() {}

// ---------- the other way ----------

// read sends pieces of what's at an address. It asks the address itself for that part, in the visitor's
// name. X-Transfer-Size and -Tag say how big it all is, and which version; with ?tag= another version is
// refused (412), so that two of them are never mixed.
func (s *Server) read(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Transfer", "1") // so that a client tells an address's own 404 from a server without this
	q := r.URL.Query()
	of, tag := q.Get("of"), q.Get("tag")
	from, e1 := strconv.ParseInt(q.Get("from"), 10, 64)
	count, e2 := strconv.ParseInt(q.Get("count"), 10, 64)
	to, e3 := url.Parse(of)
	if e1 != nil || e2 != nil || e3 != nil || from < 0 || from > 1<<30 || count < 1 || count > 256 || !strings.HasPrefix(of, "/") || strings.HasPrefix(of, "//") || to.Host != "" || !plainPath(to.Path) {
		refuse(w, 400, "bad request")
		return
	}
	if _, p := s.mux.Handler(&http.Request{Method: "GET", URL: to}); p != "" {
		refuse(w, 400, "bad request")
		return
	}
	if s.o.Allow != nil {
		if err := s.o.Allow(r, http.MethodGet, to); err != nil {
			refuse(w, 403, err.Error())
			return
		}
	}
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	x := visitor(r).WithContext(ctx)
	aim(x, http.MethodGet, of)
	x.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from*MinPiece, (from+count)*MinPiece-1))
	x.Header.Set("Accept-Encoding", "identity")
	if tag != "" {
		x.Header.Set("If-Range", tag)
	}
	p := &pieces{w: w, rc: http.NewResponseController(w), head: http.Header{}, from: from, tag: tag, stop: stop}
	s.o.Inner.ServeHTTP(p, x)
	p.end()
}

// pieces turns an address's answer to a request for a part into pieces with their checksums.
type pieces struct {
	w     http.ResponseWriter
	rc    *http.ResponseController
	head  http.Header
	stop  func()
	code  int
	from  int64
	tag   string
	size  int64
	buf   []byte
	good  bool // it sends the part
	other *answer
}

func (p *pieces) Header() http.Header { return p.head }

func (p *pieces) WriteHeader(c int) {
	if p.code != 0 || c < 200 {
		return
	}
	p.code = c
	tag := p.head.Get("ETag")
	if tag == "" || strings.HasPrefix(tag, "W/") {
		tag = p.head.Get("Last-Modified")
	}
	_, all, _ := strings.Cut(p.head.Get("Content-Range"), "/")
	size, err := strconv.ParseInt(all, 10, 64)
	switch {
	case c == http.StatusPartialContent && err == nil && strings.HasPrefix(p.head.Get("Content-Range"), fmt.Sprintf("bytes %d-", p.from*MinPiece)) && p.head.Get("Content-Encoding") == "":
		if p.tag != "" && tag != p.tag {
			p.deny(412, "it changed meanwhile")
			return
		}
		p.good, p.size = true, size
	case c == 200 && p.head.Get("Content-Length") == "0" && p.head.Get("Content-Encoding") == "":
		p.good = true
	case c == 200 && p.tag != "":
		p.deny(412, "it changed meanwhile")
		return
	case c == 200:
		p.deny(501, "this can't be had in pieces")
		return
	default: // not found, not allowed, …: the address's own words
		p.other = &answer{head: p.head, code: c, most: 1 << 16}
		return
	}
	h := p.w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Transfer-Size", strconv.FormatInt(p.size, 10))
	h.Set("X-Transfer-Tag", tag)
	p.w.WriteHeader(200)
}

func (p *pieces) deny(code int, text string) {
	refuse(p.w, code, text)
	p.other = &answer{most: 0}
	p.stop()
}

func (p *pieces) Write(b []byte) (int, error) {
	p.WriteHeader(200)
	if p.other != nil {
		if p.other.most == 0 {
			return 0, context.Canceled
		}
		return p.other.Write(b)
	}
	all := len(b)
	for len(b) > 0 {
		k := min(len(b), MinPiece-len(p.buf))
		p.buf = append(p.buf, b[:k]...)
		b = b[k:]
		if len(p.buf) == MinPiece {
			if err := p.send(); err != nil {
				p.stop()
				return 0, err
			}
		}
	}
	return all, nil
}

func (p *pieces) send() error {
	sum := PieceSum(p.buf, MinPiece, p.size <= MinPiece)
	_ = p.rc.SetWriteDeadline(time.Now().Add(2 * time.Minute))
	if _, err := p.w.Write(sum[:]); err != nil {
		return err
	}
	_, err := p.w.Write(p.buf)
	p.buf = p.buf[:0]
	return err
}

func (p *pieces) end() {
	p.WriteHeader(200)
	if p.other != nil {
		if p.other.most > 0 {
			if t := p.other.head.Get("Content-Type"); t != "" {
				p.w.Header().Set("Content-Type", t)
			}
			p.w.WriteHeader(p.other.status())
			_, _ = p.w.Write(p.other.body.Bytes())
		}
		return
	}
	// An address that broke off leaves a piece too short: the receiver sees that by its length.
	if len(p.buf) > 0 {
		_ = p.send()
	}
}
