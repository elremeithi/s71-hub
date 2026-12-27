package transfer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Client sends files to a Server and fetches them.
type Client struct {
	HTTP    *http.Client
	Base    string            // https://raidpilot.example.com/api/pieces
	Header  map[string]string // with every request: the sign-in
	Lanes   int               // requests at once; 3
	Patient time.Duration     // how long it goes on trying while nothing gets through; 15 minutes

	run int // for measuring: pieces in a request, always
}

const (
	Small   = 4 << 20         // up to here a file goes in one request
	bigRun  = 32 << 20        // the most in one request: far below what Cloudflare lets through
	aimed   = 2 * time.Second // a request should take about this long: short enough to lose little
	oneMost = 90 * time.Second
)

// Answer is what the address said.
type Answer struct {
	Code int
	Type string
	Body []byte
}

// Refused is an answer that trying again doesn't change.
type Refused struct {
	Code int
	Text string
}

func (e *Refused) Error() string { return e.Text }

func random() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, size int64, head map[string]string) (*http.Response, error) {
	q, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		q.ContentLength = size
		q.Header.Set("Content-Type", "application/octet-stream")
	}
	for k, v := range c.Header {
		q.Header.Set(k, v)
	}
	for k, v := range head {
		q.Header.Set(k, v)
	}
	h := c.HTTP
	if h == nil {
		h = http.DefaultClient
	}
	return h.Do(q)
}

// ask is a request with an answer about a file. An error is one that may pass; *Refused is one that won't.
func (c *Client) ask(ctx context.Context, method, path string, body io.Reader, size int64, head map[string]string) (int, State, error) {
	var st State
	r, err := c.do(ctx, method, path, body, size, head)
	if err != nil {
		return 0, st, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return 0, st, err
	}
	if json.Unmarshal(b, &st) != nil || st.State == "" && st.Error == "" { // a proxy's own page
		if r.StatusCode >= 400 && r.StatusCode < 500 && !passing(r.StatusCode) && r.StatusCode != 413 {
			return r.StatusCode, st, &Refused{r.StatusCode, fmt.Sprintf("the server answered %d", r.StatusCode)}
		}
		return r.StatusCode, st, fmt.Errorf("the server answered %d", r.StatusCode)
	}
	if r.StatusCode >= 500 && r.StatusCode != 507 {
		return r.StatusCode, st, errors.New(st.Error)
	}
	return r.StatusCode, st, nil
}

func passing(code int) bool { return code == 408 || code == 425 || code == 429 || code >= 500 }

type send struct {
	c        *Client
	src      io.ReaderAt
	in       Start
	progress func(done, all int64)

	mu    sync.Mutex
	id    string
	piece int64
	got   []bool
	on    []bool // on its way
	sums  []Hash
	know  []bool
	n     int
	most  int // pieces a proxy lets through
	last  time.Time
	moved atomic.Int64
	fail  error
	old   bool // some of it was there from before
}

// Send sends a file to the address in.To and returns its answer. It goes on through broken connections and
// restarts, of either side: in.Key is what a file that was cut off is found by.
func (c *Client) Send(ctx context.Context, in Start, src io.ReaderAt, progress func(done, all int64)) (*Answer, error) {
	if in.Run == "" {
		in.Run = random()
	}
	if progress == nil {
		progress = func(int64, int64) {}
	}
	s := &send{c: c, src: src, in: in, progress: progress, last: time.Now(), most: bigRun}
	piece := PieceSize(in.Size)
	n := Count(in.Size, piece)
	s.sums, s.know = make([]Hash, n), make([]bool, n)

	if in.Size <= Small && c.run == 0 {
		if a, err, sure := s.one(ctx, piece, n); sure {
			return a, err
		}
	}
	for tries := 0; ; tries++ {
		a, err := s.all(ctx)
		var no *Refused
		if err == nil || ctx.Err() != nil || errors.As(err, &no) && no.Code != 404 {
			if no != nil && no.Code == 409 && s.id != "" { // the file changed: what's there is of no use
				s.bye(&Answer{})
			}
			return a, err
		}
		if tries > 20 {
			return nil, err
		}
	}
}

func (s *send) read(i int) ([]byte, error) {
	piece := PieceSize(s.in.Size)
	b := make([]byte, min(piece, s.in.Size-int64(i)*piece))
	if _, err := s.src.ReadAt(b, int64(i)*piece); err != nil && !errors.Is(err, io.EOF) {
		return nil, &Refused{0, "the file can't be read: " + err.Error()}
	} else if errors.Is(err, io.EOF) {
		if n, e := s.src.ReadAt(b[len(b)-1:], int64(i)*piece+int64(len(b))-1); n != 1 && e != nil {
			return nil, &Refused{0, "the file got shorter while it was being sent"}
		}
	}
	sum := PieceSum(b, piece, len(s.sums) == 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.know[i] && s.sums[i] != sum {
		return nil, &Refused{409, errChanged.Error()}
	}
	s.sums[i], s.know[i] = sum, true
	return b, nil
}

// one: everything in a single request. sure: that was all; else it goes on piece by piece.
func (s *send) one(ctx context.Context, piece int64, n int) (*Answer, error, bool) {
	var body bytes.Buffer
	for i := 0; i < n; i++ {
		b, err := s.read(i)
		if err != nil {
			return nil, err, true
		}
		body.Write(s.sums[i][:])
		body.Write(b)
	}
	root := Root(s.sums, piece)
	in := s.in
	in.Root = hex.EncodeToString(root[:])
	h, _ := json.Marshal(in)
	x, stop := context.WithTimeout(ctx, oneMost)
	defer stop()
	code, st, err := s.c.ask(x, "PUT", "/one", bytes.NewReader(body.Bytes()), int64(body.Len()), map[string]string{"X-Transfer": base64.StdEncoding.EncodeToString(h)})
	if ctx.Err() != nil {
		return nil, ctx.Err(), true
	}
	var no *Refused
	if errors.As(err, &no) && no.Code != 404 {
		return nil, err, true
	}
	if err != nil || code == 413 {
		return nil, nil, false
	}
	s.id = st.ID
	if a, err, ok := s.result(st); ok {
		s.progress(in.Size, in.Size)
		s.bye(a)
		return a, err, true
	}
	if st.State == "refused" && !passing(code) {
		return nil, &Refused{code, st.Error}, true
	}
	return nil, nil, false
}

func (s *send) result(st State) (*Answer, error, bool) {
	if st.State != "done" && !(st.State == "failed" && !passing(st.Code)) {
		return nil, nil, false
	}
	return &Answer{st.Code, st.Type, st.Body}, nil, true
}

// bye lets the server forget the file: the answer has arrived.
func (s *send) bye(a *Answer) {
	if a.Code >= 500 || a.Code == 401 || a.Code == 403 || a.Code == 409 || a.Code == 423 {
		return // it says no for now: the file stays, and goes there at once the next time
	}
	x, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if r, err := s.c.do(x, "DELETE", "/"+s.id, nil, 0, nil); err == nil {
		r.Body.Close()
	}
}

func (s *send) patient() time.Duration {
	if s.c.Patient > 0 {
		return s.c.Patient
	}
	return 15 * time.Minute
}

// again waits before another try, longer each time. It gives up when nothing got through for too long.
func (s *send) again(ctx context.Context, tries int, err error) error {
	s.mu.Lock()
	quiet := time.Since(s.last)
	s.mu.Unlock()
	if quiet > s.patient() {
		return fmt.Errorf("nothing got through for %s: %w", quiet.Round(time.Second), err)
	}
	d := min(300*time.Millisecond<<min(tries, 7), 20*time.Second)
	d = d/2 + mrand.N(d/2+1)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (s *send) learn(st State) {
	if st.Piece == 0 {
		return
	}
	b, _ := base64.StdEncoding.DecodeString(st.Have)
	s.mu.Lock()
	n := 0
	for i := range s.got {
		s.got[i] = i/8 < len(b) && b[i/8]&(0x80>>(i%8)) != 0
		if s.got[i] {
			n++
		}
	}
	if n > s.n {
		s.last = time.Now()
	}
	s.n = n
	s.mu.Unlock()
	s.show()
}

func (s *send) show() {
	s.mu.Lock()
	n := min(int64(s.n)*s.piece, s.in.Size)
	s.mu.Unlock()
	s.progress(n, s.in.Size)
}

func (s *send) all(ctx context.Context) (*Answer, error) {
	j, _ := json.Marshal(s.in)
	var st State
	for tries := 0; ; tries++ {
		x, stop := context.WithTimeout(ctx, 30*time.Second)
		code, v, err := s.c.ask(x, "POST", "/start", bytes.NewReader(j), int64(len(j)), map[string]string{"Content-Type": "application/json"})
		stop()
		var no *Refused
		if errors.As(err, &no) {
			return nil, &Refused{no.Code, no.Text + " "} // not taken for a file that was forgotten
		}
		if err == nil && code != 200 && !passing(code) || code == 507 {
			return nil, &Refused{code, v.Error}
		}
		if err == nil && code == 200 {
			st = v
			break
		}
		if err == nil {
			err = errors.New(v.Error)
		}
		if err := s.again(ctx, tries, err); err != nil {
			return nil, err
		}
	}
	s.id, s.piece = st.ID, st.Piece
	s.got, s.on = make([]bool, Count(s.in.Size, st.Piece)), make([]bool, Count(s.in.Size, st.Piece))
	if st.Piece != PieceSize(s.in.Size) {
		return nil, &Refused{0, "the server cuts files another way: update it"}
	}
	s.learn(st)

	for tries := 0; ; tries++ {
		if err := s.lanes(ctx); err != nil {
			return nil, err
		}
		// Pieces that were there from before: are they this file's? Reading them here costs next to nothing.
		for i, known := range s.know {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if known {
				continue
			}
			s.old = true
			if _, err := s.read(i); err != nil {
				return nil, err
			}
		}
		sum := Root(s.sums, s.piece)
		root := hex.EncodeToString(sum[:])
		b, _ := json.Marshal(map[string]string{"root": root})
		x, stop := context.WithTimeout(ctx, oneMost)
		code, v, err := s.c.ask(x, "POST", "/"+s.id+"/finish", bytes.NewReader(b), int64(len(b)), map[string]string{"Content-Type": "application/json"})
		for err == nil && v.State == "working" { // the address takes its time
			code, v, err = s.c.ask(x, "GET", "/"+s.id+"?wait=1", nil, 0, nil)
			stop()
			x, stop = context.WithTimeout(ctx, oneMost)
		}
		stop()
		if err == nil {
			s.mu.Lock()
			s.last = time.Now()
			s.mu.Unlock()
			if a, err, ok := s.result(v); ok {
				s.bye(a)
				return a, err
			}
			if code == 409 && v.State == "refused" && s.old { // they're another file's: all of it is sent again
				s.old = false
				return nil, &Refused{404, v.Error}
			}
			if code == 404 || code == 409 && v.State == "refused" {
				return nil, &Refused{code, v.Error}
			}
			if v.State == "failed" {
				if tries > 5 {
					return &Answer{v.Code, v.Type, v.Body}, nil
				}
				err = fmt.Errorf("the server answered %d", v.Code)
			} else {
				s.learn(v)
				err = errors.New(v.Error)
			}
		}
		if err := s.again(ctx, tries, err); err != nil {
			return nil, err
		}
	}
}

// next takes up to n pieces in a row that aren't there and aren't on their way.
func (s *send) next(n int) (from, count int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for from = 0; from < len(s.got) && (s.got[from] || s.on[from]); from++ {
	}
	for i := from; i < len(s.got) && count < n && !s.got[i] && !s.on[i]; i++ {
		s.on[i] = true
		count++
	}
	return
}

func (s *send) lanes(ctx context.Context) error {
	x, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	n := s.c.Lanes
	if n < 1 {
		n = 3
	}
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.lane(x); err != nil {
				stop(err)
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := context.Cause(x); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func (s *send) lane(ctx context.Context) error {
	run, tries := 2, 0
	for ctx.Err() == nil {
		s.mu.Lock()
		most := max(1, int(int64(s.most)/s.piece))
		s.mu.Unlock()
		run = max(1, min(run, most))
		if s.c.run > 0 {
			run = s.c.run
		}
		from, n := s.next(run)
		if n == 0 {
			return nil
		}
		start := time.Now()
		code, st, err := s.piecesOf(ctx, from, n)
		took := time.Since(start)
		s.mu.Lock()
		for i := from; i < from+n; i++ {
			s.on[i] = false
			if err == nil && code == 200 { // what other lanes sent meanwhile is known to them
				if !s.got[i] {
					s.got[i] = true
					s.n++
				}
			}
		}
		if err == nil && code == 200 {
			s.last = time.Now()
		}
		s.mu.Unlock()
		if err == nil && code == 200 {
			s.show()
			tries = 0
			run = max(1, min(run*2, int(float64(n)*aimed.Seconds()/max(took.Seconds(), 0.01))))
			continue
		}
		if ctx.Err() != nil {
			return nil
		}
		var no *Refused
		if errors.As(err, &no) {
			return err
		}
		switch code {
		case 413:
			s.mu.Lock()
			small := run == 1
			s.most = int(int64(max(1, run/2)) * s.piece)
			s.mu.Unlock()
			if small {
				return &Refused{413, "a proxy in front of the server lets nothing bigger than 128 KB through"}
			}
			continue
		case 404, 409, 507, 400, 403, 401:
			return &Refused{code, st.Error}
		case 422:
			err = errors.New("pieces arrived damaged")
		}
		if err == nil {
			err = fmt.Errorf("the server answered %d", code)
		}
		run = max(1, run/2)
		if e := s.again(ctx, tries, err); e != nil {
			if ctx.Err() != nil {
				return nil
			}
			return e
		}
		tries++
		// What arrived before it broke counts: ask, instead of sending it again.
		y, stop := context.WithTimeout(ctx, 20*time.Second)
		code, v, err := s.c.ask(y, "GET", "/"+s.id, nil, 0, nil)
		stop()
		if err == nil && code == 200 {
			s.learn(v)
		} else if err == nil && code == 404 {
			return &Refused{404, v.Error}
		}
	}
	return nil
}

func (s *send) piecesOf(ctx context.Context, from, n int) (int, State, error) {
	r, w := io.Pipe()
	size := int64(0)
	for i := from; i < from+n; i++ {
		size += Sum + min(s.piece, s.in.Size-int64(i)*s.piece)
	}
	var bad error
	go func() {
		for i := from; i < from+n; i++ {
			b, err := s.read(i)
			if err != nil {
				bad = err
				w.CloseWithError(err)
				return
			}
			s.mu.Lock()
			sum := s.sums[i]
			s.mu.Unlock()
			if _, err := w.Write(sum[:]); err != nil {
				return
			}
			if _, err := w.Write(b); err != nil {
				return
			}
		}
		w.Close()
	}()
	defer r.Close()
	x, stop := context.WithTimeout(ctx, oneMost)
	defer stop()
	code, st, err := s.c.ask(x, "PUT", "/"+s.id+"?from="+strconv.Itoa(from), r, size, nil)
	var no *Refused
	if errors.As(err, &no) {
		return code, st, err
	}
	if err != nil && errors.As(bad, &no) {
		return 0, st, bad
	}
	return code, st, err
}

// Fetch gets what's at the address of, from a server's read, and writes it. have is what's there already of
// it, from the beginning, and tag its version. It returns the size and the version.
func (c *Client) Fetch(ctx context.Context, of string, w io.WriterAt, have int64, tag string, progress func(done, all int64)) (int64, string, error) {
	s := &send{c: c, last: time.Now()}
	var mu sync.Mutex
	size, next := int64(-1), max(0, have/MinPiece-1) // one more than needed: it shows that the version is still the same
	done := next * MinPiece
	back := []int64{} // pieces that have to be fetched again
	x, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	part := func(ctx context.Context, from, n int64) (int64, error) { // how many arrived
		y, end := context.WithTimeout(ctx, oneMost)
		defer end()
		mu.Lock()
		q := url.Values{"of": {of}, "from": {strconv.FormatInt(from, 10)}, "count": {strconv.FormatInt(n, 10)}, "tag": {tag}}
		mu.Unlock()
		r, err := c.do(y, "GET", "/read?"+q.Encode(), nil, 0, nil)
		if err != nil {
			return 0, err
		}
		defer r.Body.Close()
		if r.StatusCode != 200 {
			b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
			var st State
			_ = json.Unmarshal(b, &st)
			if st.Error == "" {
				st.Error = fmt.Sprintf("the server answered %d", r.StatusCode)
			}
			if passing(r.StatusCode) && r.StatusCode != 501 {
				return 0, errors.New(st.Error)
			}
			return 0, &Refused{r.StatusCode, st.Error}
		}
		all, err := strconv.ParseInt(r.Header.Get("X-Transfer-Size"), 10, 64)
		if err != nil {
			return 0, errors.New("a proxy answered instead of the server")
		}
		mu.Lock()
		size, tag = all, r.Header.Get("X-Transfer-Tag")
		mu.Unlock()
		buf := make([]byte, MinPiece)
		for i := from; i < from+n && i*MinPiece < all; i++ {
			var sum Hash
			if _, err := io.ReadFull(r.Body, sum[:]); err != nil {
				return i - from, err
			}
			b := buf[:min(MinPiece, all-i*MinPiece)]
			if _, err := io.ReadFull(r.Body, b); err != nil {
				return i - from, err
			}
			if PieceSum(b, MinPiece, all <= MinPiece) != sum {
				return i - from, errors.New("a piece arrived damaged")
			}
			if _, err := w.WriteAt(b, i*MinPiece); err != nil {
				return i - from, &Refused{0, err.Error()}
			}
			mu.Lock()
			done += int64(len(b))
			d := done
			mu.Unlock()
			s.mu.Lock()
			s.last = time.Now()
			s.mu.Unlock()
			if progress != nil {
				progress(d, all)
			}
		}
		return n, nil
	}
	lane := func() error {
		run, tries := int64(2), 0
		for x.Err() == nil {
			mu.Lock()
			var from, n int64
			if len(back) > 0 {
				from, n = back[0], 1
				back = back[1:]
			} else {
				from, n = next, run
				if size >= 0 {
					n = min(n, int64(Count(size, MinPiece))-next)
				}
				next += max(n, 0)
			}
			mu.Unlock()
			if n <= 0 {
				return nil
			}
			start := time.Now()
			k, err := part(x, from, n)
			if err == nil {
				run, tries = max(1, min(run*2, bigRun/MinPiece, int64(float64(n)*aimed.Seconds()/max(time.Since(start).Seconds(), 0.01)))), 0
				continue
			}
			var no *Refused
			if errors.As(err, &no) {
				return err
			}
			mu.Lock()
			for i := from + k; i < from+n; i++ {
				back = append(back, i)
			}
			mu.Unlock()
			run = max(1, run/2)
			if err := s.again(x, tries, err); err != nil {
				return err
			}
			tries++
		}
		return nil
	}
	// The first pieces alone: they tell the size.
	k, err := part(x, next, 2)
	for tries := 0; err != nil; tries++ {
		var no *Refused
		if errors.As(err, &no) {
			return size, tag, err
		}
		next += k
		if err = s.again(x, tries, err); err != nil {
			return size, tag, err
		}
		k, err = part(x, next, 2)
	}
	next += 2
	for {
		var wg sync.WaitGroup
		n := c.Lanes
		if n < 1 {
			n = 3
		}
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := lane(); err != nil {
					stop(err)
				}
			}()
		}
		wg.Wait()
		if ctx.Err() != nil {
			return size, tag, ctx.Err()
		}
		if e := context.Cause(x); e != nil {
			return size, tag, e
		}
		if len(back) == 0 {
			return size, tag, nil
		}
	}
}
