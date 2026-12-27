package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func data(n int, seed uint64) []byte {
	b := make([]byte, n)
	c := rand.NewChaCha8([32]byte{byte(seed), byte(seed >> 8)})
	_, _ = c.Read(b)
	return b
}

// bench is a server that takes files at /in and gives them at /out, behind a bad network.
type bench struct {
	t      testing.TB
	mu     sync.Mutex
	dir    string
	s      *Server
	in     map[string][]byte // what arrived, by name
	times  map[string]int
	code   int // what /in answers
	slow   time.Duration
	net    *httptest.Server
	front  func(next http.Handler) http.Handler
	served atomic.Int64 // bytes of pieces that came in
}

func (b *bench) open() {
	s, err := New("/api/pieces", Options{State: b.dir, Owner: func(r *http.Request) string { return r.Header.Get("X-Who") },
		Allow: func(r *http.Request, m string, u *url.URL) error {
			if strings.HasPrefix(u.Path, "/secret") {
				return errors.New("not for you")
			}
			return nil
		}, Inner: http.HandlerFunc(b.inner)})
	if err != nil {
		b.t.Fatal(err)
	}
	b.mu.Lock()
	b.s = s
	b.mu.Unlock()
}

func (b *bench) inner(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if r.URL.Path == "/out" {
		w.Header().Set("ETag", `"`+name+r.URL.Query().Get("v")+`"`)
		b.mu.Lock()
		x, ok := b.in[name]
		b.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(x))
		return
	}
	if r.URL.Path == "/plain" {
		_, _ = io.WriteString(w, "no parts here")
		return
	}
	x, err := io.ReadAll(r.Body)
	time.Sleep(b.slow)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil || int64(len(x)) != r.ContentLength {
		b.t.Errorf("the address got %d of %d bytes: %v", len(x), r.ContentLength, err)
	}
	b.times[name]++
	if b.code != 0 {
		w.WriteHeader(b.code)
		_, _ = io.WriteString(w, "no")
		return
	}
	b.in[name] = x
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(201)
	fmt.Fprintf(w, `{"name":%q,"type":%q,"x":%q}`, name, r.Header.Get("Content-Type"), r.Header.Get("X-Extra"))
}

func setup(t testing.TB) *bench {
	b := &bench{t: t, dir: t.TempDir(), in: map[string][]byte{}, times: map[string]int{}}
	b.open()
	h := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		s := b.s
		b.mu.Unlock()
		if r.Method == "PUT" && r.ContentLength > 0 {
			b.served.Add(r.ContentLength)
		}
		s.ServeHTTP(w, r)
	}))
	b.net = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		f := b.front
		b.mu.Unlock()
		if f != nil {
			f(h).ServeHTTP(w, r)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(b.net.Close)
	return b
}

func (b *bench) client() *Client {
	return &Client{HTTP: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 8}}, Base: b.net.URL + "/api/pieces", Header: map[string]string{"X-Who": "me"}, Patient: 20 * time.Second}
}

func (b *bench) send(c *Client, name string, x []byte) (*Answer, error) {
	return c.Send(context.Background(), Start{Key: "key-key-" + name, To: "/in?name=" + url.QueryEscape(name), Type: "text/x-" + name, Size: int64(len(x)), Head: map[string]string{"X-Extra": "yes"}}, bytes.NewReader(x), nil)
}

func (b *bench) arrived(name string, x []byte, times int) {
	b.t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !bytes.Equal(b.in[name], x) {
		b.t.Fatalf("%s: %d bytes arrived, not the %d that were sent", name, len(b.in[name]), len(x))
	}
	if times > 0 && b.times[name] != times {
		b.t.Fatalf("%s was handed over %d times", name, b.times[name])
	}
}

// clean checks that nothing is left lying around.
func (b *bench) clean() {
	b.t.Helper()
	l, _ := os.ReadDir(b.dir)
	for _, e := range l {
		b.t.Errorf("left behind: %s", e.Name())
	}
}

func TestSizes(t *testing.T) {
	b := setup(t)
	c := b.client()
	for _, n := range []int{0, 1, Leaf - 1, Leaf, Leaf + 1, MinPiece - 1, MinPiece, MinPiece + 1, 3 * MinPiece, Small, Small + 1, 9*MinPiece + 77, 40*MinPiece + 5} {
		x, name := data(n, uint64(n)), fmt.Sprint("f", n)
		a, err := b.send(c, name, x)
		if err != nil || a.Code != 201 || a.Type != "application/json" || string(a.Body) != fmt.Sprintf(`{"name":%q,"type":%q,"x":"yes"}`, name, "text/x-"+name) {
			t.Fatalf("%d bytes: %v %+v", n, err, a)
		}
		b.arrived(name, x, 1)
		to := &mem{}
		size, tag, err := c.Fetch(context.Background(), "/out?name="+name, to, 0, "", nil)
		if err != nil || size != int64(n) || tag != `"`+name+`"` || !bytes.Equal(to.b, x) {
			t.Fatalf("fetching %d bytes: %v, %d, %s", n, err, size, tag)
		}
	}
	b.clean()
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

// The checksums are BitTorrent's: these are what libtorrent 2.1 says of the same bytes (i*7+i/251).
func TestAsBitTorrent(t *testing.T) {
	want := map[int]string{1: "6e340b9cffb37a989ca544e6bb780a2c78901d3fb33738768511a30617afa01d", 16384: "15345b8bcf83c9acd70121ebacc0aae2b90b2995b90a5143382a4f29fd125083", 16385: "4f06ab5d81301a6be8740291d8491edb35843daecf491a50c4d22d92eaf9acbc", 100000: "26ce98d1c2ad96891be47b6d01b8a5a8d5a91866997522ee3a57ae0ba846bba9", 524288: "7b73e54d10e54dad81ff329e4de18034f8b5f89504713207269670462f00eb7c", 524289: "f263d7f6a7aff3a8120baed69daf0a3ae6d768b0f27c3408a35fcafcda186d07", 1572864: "1fbf8f5ff90c0eef83691b34033de31be65a16c84e6c5547c3158a13c0430257", 5000000: "f49a35d1cf456051bfa0c4e15fe7cb17a0676b1f613acfd1fc63db2c43a37ba6"}
	for n, root := range want {
		x := make([]byte, n)
		for i := range x {
			x[i] = byte(i*7 + i/251)
		}
		var l []Hash
		for i := 0; i < n; i += MinPiece {
			l = append(l, PieceSum(x[i:min(n, i+MinPiece)], MinPiece, n <= MinPiece))
		}
		if r := Root(l, MinPiece); hex.EncodeToString(r[:]) != root {
			t.Errorf("%d bytes: %x, not %s", n, r, root)
		}
	}
	for size, piece := range map[int64]int64{0: MinPiece, 1 << 34: MinPiece, 1<<34 + 1: 2 * MinPiece, 1 << 40: 64 * MinPiece} {
		if PieceSize(size) != piece {
			t.Errorf("a file of %d has pieces of %d", size, PieceSize(size))
		}
	}
}

// bad is a network that does everything wrong at times: refuses, breaks requests and answers off, changes
// bytes, loses answers of what was done, and shows a proxy's error page.
func bad(r *rand.Rand, mu *sync.Mutex) func(http.Handler) http.Handler {
	roll := func() int { mu.Lock(); defer mu.Unlock(); return r.IntN(100) }
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cut := func() {
				c, _, err := http.NewResponseController(w).Hijack()
				if err == nil {
					if t, ok := c.(*net.TCPConn); ok {
						_ = t.SetLinger(0)
					}
					c.Close()
				}
			}
			switch d := roll(); {
			case d < 8:
				cut()
			case d < 14:
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader([]int{500, 502, 503, 504, 520, 524, 429}[d%7])
				_, _ = io.WriteString(w, "<html>Bad gateway</html>")
			case d < 24 && r.ContentLength > 1000: // the request breaks off
				r.Body = io.NopCloser(io.LimitReader(r.Body, r.ContentLength*int64(roll())/100))
				rec := httptest.NewRecorder()
				next.ServeHTTP(rec, r)
				cut()
			case d < 32 && r.ContentLength > 1000: // a bit falls over
				r.Body = io.NopCloser(&flip{r: r.Body, at: r.ContentLength * int64(roll()) / 100})
				next.ServeHTTP(w, r)
			case d < 40: // it's done, but the answer is lost
				next.ServeHTTP(httptest.NewRecorder(), r)
				cut()
			case d < 48 && strings.HasSuffix(r.URL.Path, "/read"): // half an answer, or a wrong one
				rec := httptest.NewRecorder()
				next.ServeHTTP(rec, r)
				x := rec.Body.Bytes()
				for k, v := range rec.Header() {
					w.Header()[k] = v
				}
				if len(x) > 100 && d < 44 {
					x[len(x)/2] ^= 4
				} else if len(x) > 100 {
					w.Header().Set("Content-Length", fmt.Sprint(len(x)))
					x = x[:len(x)/2]
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write(x)
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

type flip struct {
	r  io.Reader
	at int64
}

func (f *flip) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if f.at >= 0 && f.at < int64(n) {
		p[f.at] ^= 1
	}
	f.at -= int64(n)
	return n, err
}

// Files over a very bad network, while the server is started again and again: they all arrive, whole.
func TestBadNetwork(t *testing.T) {
	b := setup(t)
	var mu sync.Mutex
	b.front = bad(rand.New(rand.NewPCG(1, 2)), &mu)
	stop := make(chan struct{})
	var bg sync.WaitGroup
	bg.Add(1)
	go func() { // the server forgets all it has in memory
		defer bg.Done()
		for {
			select {
			case <-stop:
				return
			case <-time.After(700 * time.Millisecond):
				b.open()
			}
		}
	}()
	var wg sync.WaitGroup
	for i, n := range []int{1000, 700_000, 3 << 20, 6 << 20, 11<<20 + 3, 23 << 20, 31<<20 + 999, 64 << 20} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, x, name := b.client(), data(n, uint64(i)), fmt.Sprint("bad", i)
			c.Patient = 2 * time.Minute
			if a, err := b.send(c, name, x); err != nil || a.Code != 201 {
				t.Errorf("%s: %v %+v", name, err, a)
				return
			}
			b.arrived(name, x, 0)
			to := &mem{}
			if size, _, err := c.Fetch(context.Background(), "/out?name="+name, to, 0, "", nil); err != nil || size != int64(n) || !bytes.Equal(to.b, x) {
				t.Errorf("fetching %s: %v", name, err)
			}
		}()
	}
	wg.Wait()
	close(stop)
	bg.Wait()
}

// The sender goes away in the middle and comes back: only what was missing is sent. The server has started
// again meanwhile, and one piece was damaged on its disk.
func TestResume(t *testing.T) {
	b := setup(t)
	x := data(40<<20, 9)
	c := b.client()
	ctx, stop := context.WithCancel(context.Background())
	in := Start{Key: "resume-me", To: "/in?name=r", Size: int64(len(x))}
	_, err := c.Send(ctx, in, bytes.NewReader(x), func(done, all int64) {
		if done > all/2 {
			stop()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	b.open()
	var f *file
	for _, f = range b.s.files {
	}
	if f == nil || f.n*int(f.Piece) < len(x)/2-1<<20 {
		t.Fatalf("after a restart the server knows %+v", f)
	}
	p, _ := os.OpenFile(f.Part, os.O_RDWR, 0)
	_, _ = p.WriteAt([]byte("damaged"), 100)
	p.Close()
	b.served.Store(0)
	a, err := c.Send(context.Background(), in, bytes.NewReader(x), nil)
	if err != nil || a.Code != 201 {
		t.Fatal(err, a)
	}
	b.arrived("r", x, 1)
	if n := b.served.Load(); n > int64(len(x))*6/10 {
		t.Errorf("%d bytes were sent again", n)
	}
	b.clean()
}

// Another file with the same name, size and date, after half of the first: it isn't mixed with it.
func TestResumeOther(t *testing.T) {
	b := setup(t)
	x, y := data(30<<20, 9), data(30<<20, 10)
	ctx, stop := context.WithCancel(context.Background())
	in := Start{Key: "resume-me", To: "/in?name=r", Size: int64(len(x))}
	_, _ = b.client().Send(ctx, in, bytes.NewReader(x), func(done, all int64) {
		if done > all/2 {
			stop()
		}
	})
	time.Sleep(100 * time.Millisecond)
	if a, err := b.client().Send(context.Background(), in, bytes.NewReader(y), nil); err != nil || a.Code != 201 {
		t.Fatal(err, a)
	}
	b.arrived("r", y, 1)
	b.clean()
}

// Proxies that let only little through: nginx's 1 MB, and one with 8 MB.
func TestSmallProxy(t *testing.T) {
	for _, most := range []int64{1 << 20, 8 << 20} {
		b := setup(t)
		b.front = func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.ContentLength > most {
					w.WriteHeader(413)
					_, _ = io.WriteString(w, "<html>413 Request Entity Too Large</html>")
					return
				}
				next.ServeHTTP(w, r)
			})
		}
		for _, n := range []int{3 << 20, 30 << 20} {
			x := data(n, 5)
			if a, err := b.send(b.client(), fmt.Sprint(n), x); err != nil || a.Code != 201 {
				t.Fatalf("%d: %v %+v", most, err, a)
			}
			b.arrived(fmt.Sprint(n), x, 1)
		}
	}
}

func TestAnswers(t *testing.T) {
	b := setup(t)
	c := b.client()
	x := data(6<<20, 3)
	// the address says no: its words come back, and nothing stays
	b.code = 415
	if a, err := b.send(c, "no", x); err != nil || a.Code != 415 || string(a.Body) != "no" {
		t.Fatal(err, a)
	}
	b.clean()
	// it can't at the moment: it's asked again
	b.code = 503
	go func() { time.Sleep(time.Second); b.mu.Lock(); b.code = 0; b.mu.Unlock() }()
	if a, err := b.send(c, "later", x); err != nil || a.Code != 201 {
		t.Fatal(err, a)
	}
	b.arrived("later", x, 0)
	// the same file twice on purpose is there twice
	if _, err := b.send(c, "later", x); err != nil || b.times["later"] < 3 {
		t.Fatal(err, b.times)
	}
	// what isn't allowed, or no address
	for to, code := range map[string]int{"/secret": 403, "https://example.com/in": 400, "//example.com/in": 400, "/api/pieces/start": 400, "in": 400} {
		_, err := c.Send(context.Background(), Start{Key: "key-key-key", To: to, Size: 7 << 20}, bytes.NewReader(data(7<<20, 1)), nil)
		var no *Refused
		if !errors.As(err, &no) || no.Code != code {
			t.Errorf("%s: %v", to, err)
		}
	}
	for of, code := range map[string]int{"/out?name=none": 404, "/plain": 501, "/secret": 403, "/api/pieces/read": 400} {
		_, _, err := c.Fetch(context.Background(), of, &mem{}, 0, "", nil)
		var no *Refused
		if !errors.As(err, &no) || no.Code != code {
			t.Errorf("fetching %s: %v", of, err)
		}
	}
	// a file that changes while it's sent
	y := append([]byte(nil), x...)
	_, err := c.Send(context.Background(), Start{Key: "changing", To: "/in?name=c", Size: int64(len(y))}, &changing{x: y}, nil)
	if err == nil && len(b.in["c"]) != len(y) { // each piece is read once: it's what was there at that moment
		t.Error("a changing file came short")
	}
	b.clean()
}

type changing struct {
	x []byte
	n atomic.Int32
}

func (c *changing) ReadAt(p []byte, at int64) (int, error) {
	n := copy(p, c.x[at:])
	if c.n.Add(1) > 4 {
		p[0]++
	}
	return n, nil
}

// Other people can't see, change or finish what's on its way, and pieces come in any order.
func TestOwners(t *testing.T) {
	b := setup(t)
	x := data(3*MinPiece, 8)
	call := func(who, method, path string, body []byte) int {
		r, _ := http.NewRequest(method, b.net.URL+"/api/pieces"+path, bytes.NewReader(body))
		r.Header.Set("X-Who", who)
		a, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		a.Body.Close()
		return a.StatusCode
	}
	call("me", "POST", "/start", []byte(fmt.Sprintf(`{"key":"12345678","to":"/in?name=o","size":%d}`, len(x))))
	var id string
	for id = range b.s.files {
	}
	piece := func(i int) []byte {
		p := x[i*MinPiece : (i+1)*MinPiece]
		h := PieceSum(p, MinPiece, false)
		return append(h[:], p...)
	}
	for _, m := range []string{"GET ", "PUT ", "DELETE "} {
		if c := call("you", strings.TrimSpace(m), "/"+id+"?from=0", piece(0)); c != 404 {
			t.Errorf("%sby someone else: %d", m, c)
		}
	}
	for _, i := range []int{2, 0} {
		if c := call("me", "PUT", fmt.Sprintf("/%s?from=%d", id, i), piece(i)); c != 200 {
			t.Errorf("piece %d: %d", i, c)
		}
	}
	if c := call("me", "POST", "/"+id+"/finish", []byte("{}")); c != 409 {
		t.Errorf("finished with a piece missing: %d", c)
	}
	wrong := piece(1)
	wrong[50]++
	if c := call("me", "PUT", "/"+id+"?from=1", wrong); c != 422 {
		t.Errorf("a damaged piece: %d", c)
	}
	call("me", "PUT", "/"+id+"?from=1", piece(1))
	if c := call("me", "PUT", "/"+id+"?from=3", piece(1)); c != 400 {
		t.Errorf("a piece too many: %d", c)
	}
	if c := call("me", "POST", "/"+id+"/finish", []byte(`{"root":"00"}`)); c != 409 {
		t.Errorf("finished with another sum: %d", c)
	}
}

// Take moves a file instead of copying it.
func TestTake(t *testing.T) {
	dir, out := t.TempDir(), filepath.Join(t.TempDir(), "x")
	s, _ := New("/p", Options{State: dir, Owner: func(*http.Request) string { return "" }, Inner: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n, ok := Take(r, out); !ok || n != 5<<20 {
			t.Error("not moved", n)
		}
	})})
	h := httptest.NewServer(s)
	defer h.Close()
	x := data(5<<20, 1)
	if _, err := (&Client{Base: h.URL + "/p"}).Send(context.Background(), Start{Key: "12345678", To: "/x", Size: 5 << 20}, bytes.NewReader(x), nil); err != nil {
		t.Fatal(err)
	}
	if y, _ := os.ReadFile(out); sha256.Sum256(x) != sha256.Sum256(y) {
		t.Error("it's another file")
	}
}

// An address that needs a minute doesn't hold a request that long.
func TestSlowAddress(t *testing.T) {
	b := setup(t)
	b.slow = 3 * time.Second
	x := data(5<<20, 2)
	if a, err := b.send(b.client(), "slow", x); err != nil || a.Code != 201 {
		t.Fatal(err, a)
	}
	b.arrived("slow", x, 1)
}
