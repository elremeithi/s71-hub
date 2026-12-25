package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"s71gate"
)

//go:embed pages
var pagesFS embed.FS

var app = gate.App{ID: "browser", Name: "Isolated browser", Env: "IB", Listen: ":8192",
	Hint: "Sign in to open links in a browser that runs on your server.", NoPass: "Anyone who opens this page can use your internet connection."}

const (
	leftAlone = 5 * time.Minute  // a session nobody is looking at ends after this
	warnFor   = 2 * time.Minute  // an idle one is announced this long before it ends
	ticketFor = 90 * time.Second // from the hub's answer to the page it opens
)

// web is the page: the list of sessions, a session's page with its bar, and the way to its
// screen. It doesn't run as root; it asks the supervisor to open and close sessions.
type web struct {
	g      *gate.Gate
	ask    func(request) (answer, error)
	screen func(slot int) string // a session's Xpra socket
	client fs.FS                 // Xpra's HTML5 client
	policy string                // the Content-Security-Policy of the client's page
	idle   time.Duration
	max    int
	now    func() time.Time

	order   sync.Mutex // answers of the supervisor are taken in in the order it gave them
	mu      sync.Mutex
	views   map[string]*view // by session
	tickets map[string]ticket
}

// view is what the page knows about a session.
type view struct {
	token   string // in the address of the session's screen, instead of the cookie
	site    string // the host of the link it was opened with
	slot    int
	viewers int
	seen    time.Time // when someone last looked at it
	used    time.Time // when someone last typed or clicked in it
	proxy   *httputil.ReverseProxy
}

type ticket struct {
	session string
	until   time.Time
}

func newWeb(g *gate.Gate, ask func(request) (answer, error), screen func(int) string, client fs.FS, idle time.Duration, max int) (*web, error) {
	index, err := fs.ReadFile(client, "index.html")
	if err != nil {
		return nil, err
	}
	v := &web{g: g, ask: ask, screen: screen, client: client, policy: clientPolicy(index), idle: idle, max: max, now: time.Now,
		views: map[string]*view{}, tickets: map[string]ticket{}}
	g.Healthy = func() error { _, err := ask(request{Op: "list"}); return err }
	g.Open = v.open
	g.Signed = http.HandlerFunc(v.signed)
	return v, nil
}

var inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// clientPolicy is for the page that draws the isolated browser. What it draws comes from the
// untrusted side, so should that side ever find a hole in it, there is little to gain: "sandbox"
// gives the page an origin of its own, without this site's cookies, storage or other pages, and
// only the scripts that came with it run (its own inline one is named by its hash).
func clientPolicy(index []byte) string {
	src := "'self' blob:"
	for _, m := range inlineScript.FindAllSubmatch(index, -1) {
		sum := sha256.Sum256(m[1])
		src += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	return "sandbox allow-scripts; default-src 'none'; script-src " + src + "; worker-src blob:; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'"
}

// ---------- what needs no cookie ----------

func (v *web) open(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.URL.Path == "/enter": // from the hub, with a ticket it asked for
		v.enter(w, r)
	case strings.HasPrefix(r.URL.Path, "/x/"):
		v.serveScreen(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get("Authorization") != "": // the hub, with the password
		pass, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if code := v.g.CheckPassword(r, pass); code != http.StatusOK {
			problem(w, code, map[int]string{403: "wrong password", 429: "too many wrong passwords: wait ten minutes"}[code])
			return true
		}
		v.api(w, r, true)
	case strings.HasPrefix(r.URL.Path, "/s/") && r.Method == http.MethodGet && !v.g.SignedIn(r):
		to := "/"
		if r.URL.Query().Has("signedin") { // it just was: the sign-in page explains what went wrong
			to = "/?signedin"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	default:
		return false
	}
	return true
}

func (v *web) enter(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("t")
	v.mu.Lock()
	t, ok := v.tickets[id]
	delete(v.tickets, id) // each works once
	v.mu.Unlock()
	if !ok || v.now().After(t.until) || r.Method != http.MethodGet {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	v.g.SignIn(w, r)
	http.Redirect(w, r, "/s/"+t.session+"/?signedin", http.StatusSeeOther)
}

// serveScreen serves Xpra's client and passes on its connection. The files come from the image,
// not from Xpra, which has to deal with the browser and so might be taken over by it.
func (v *web) serveScreen(w http.ResponseWriter, r *http.Request) {
	token, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/x/"), "/")
	v.mu.Lock()
	var id string
	var s *view
	for k, x := range v.views {
		if len(token) == len(x.token) && token == x.token {
			id, s = k, x
		}
	}
	v.mu.Unlock()
	if s == nil {
		http.Error(w, "This session has ended.", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Not allowed.", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Upgrade") != "" {
		// From the page itself, whose own origin is written as null.
		if o := r.Header.Get("Origin"); o != "null" && !gate.SameOrigin(r) || rest != "" {
			http.Error(w, "Wrong origin.", http.StatusForbidden)
			return
		}
		v.watch(id, 1)
		defer v.watch(id, -1)
		r.URL.Path, r.URL.RawPath, r.URL.RawQuery = "/", "", ""
		r.Header.Del("Origin")
		s.proxy.ServeHTTP(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", v.policy+"; "+frameAncestors(h.Get("Content-Security-Policy")))
	// To the browser, the page with an origin of its own is another site. These files are no secret.
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Referrer-Policy", "no-referrer")
	http.StripPrefix("/x/"+token, http.FileServerFS(v.client)).ServeHTTP(w, r)
}

func frameAncestors(policy string) string {
	return policy[strings.LastIndex(policy, "frame-ancestors"):]
}

func (v *web) watch(id string, n int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if s := v.views[id]; s != nil {
		s.viewers += n
		s.seen = v.now()
	}
}

// ---------- signed in ----------

func (v *web) signed(w http.ResponseWriter, r *http.Request) {
	switch p := r.URL.Path; {
	case strings.HasPrefix(p, "/api/"):
		if r.Method != http.MethodGet && r.Header.Get("X-S71") != "1" { // which another site can't send
			problem(w, http.StatusForbidden, "missing X-S71 header")
			return
		}
		v.api(w, r, false)
	case r.Method != http.MethodGet && r.Method != http.MethodHead:
		http.Error(w, "Not allowed.", http.StatusMethodNotAllowed)
	case p == "/":
		v.page(w, r, "start.html")
	case strings.HasPrefix(p, "/s/"):
		id, rest, slash := strings.Cut(strings.TrimPrefix(p, "/s/"), "/")
		if rest != "" || !slash {
			http.NotFound(w, r)
			return
		}
		if len(id) != 24 || strings.Trim(id, "0123456789abcdef") != "" {
			http.NotFound(w, r)
			return
		}
		v.page(w, r, "session.html") // also for one that has ended: the page says so
	case strings.HasPrefix(p, "/pages/") && !strings.HasSuffix(p, ".html"):
		http.ServeFileFS(w, r, pagesFS, strings.TrimPrefix(p, "/"))
	default:
		http.NotFound(w, r)
	}
}

func (v *web) page(w http.ResponseWriter, r *http.Request, name string) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-src 'self'; base-uri 'none'; form-action 'self'; "+
		frameAncestors(h.Get("Content-Security-Policy")))
	b, err := pagesFS.ReadFile("pages/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b)
}

type sessionInfo struct {
	ID        string    `json:"id"`
	Site      string    `json:"site"`
	Created   time.Time `json:"created"`
	Ready     bool      `json:"ready"`
	Mobile    bool      `json:"mobile"`
	Watched   bool      `json:"watched"`
	Left      int       `json:"left"` // seconds until it ends if nothing happens
	Warn      bool      `json:"warn"`
	Downloads []string  `json:"downloads"`
	Problem   string    `json:"problem,omitempty"`
	Screen    string    `json:"screen,omitempty"` // for the session's page only
}

func problem(w http.ResponseWriter, code int, text string) {
	reply(w, code, map[string]string{"error": text})
}

func reply(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// api is the same for the pages here and for the hub; the hub gets a ticket with each session,
// which signs the person's browser in.
func (v *web) api(w http.ResponseWriter, r *http.Request, hub bool) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/"), "/")
	if parts[0] != "sessions" || len(parts) > 3 {
		problem(w, 404, "no such address")
		return
	}
	opened := func(id string) {
		out := map[string]any{"id": id, "page": "/s/" + id + "/"}
		if hub {
			out["page"] = "/enter?t=" + v.newTicket(id)
		}
		reply(w, 200, out)
	}
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			list, err := v.list()
			if err != nil {
				problem(w, 502, err.Error())
				return
			}
			reply(w, 200, map[string]any{"sessions": list, "max": v.max, "idle": int(v.idle / time.Minute)})
		case http.MethodPost:
			var in struct {
				URL    string
				Mobile bool // it will be looked at on a phone
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&in); err != nil {
				problem(w, 400, "bad request")
				return
			}
			link, err := webLink(in.URL)
			if err != nil {
				problem(w, 400, err.Error())
				return
			}
			a, err := v.start(link, in.Mobile)
			if err != nil {
				problem(w, 502, err.Error())
				return
			}
			if a.Error != "" {
				reply(w, 409, map[string]any{"error": a.Error, "full": a.Full})
				return
			}
			opened(a.ID)
		default:
			problem(w, 405, "not allowed")
		}
		return
	}
	id := parts[1]
	list, err := v.list()
	if err != nil {
		problem(w, 502, err.Error())
		return
	}
	i := slices.IndexFunc(list, func(s sessionInfo) bool { return s.ID == id })
	if i < 0 {
		problem(w, 404, "this session has ended")
		return
	}
	switch what := r.Method + " " + strings.Join(parts[2:], ""); what {
	case "GET ":
		v.mu.Lock()
		if s := v.views[id]; s != nil {
			list[i].Screen = "/x/" + s.token + "/"
			s.seen = v.now()
		}
		v.mu.Unlock()
		reply(w, 200, list[i])
	case "DELETE ":
		if err := v.end(id); err != nil {
			problem(w, 502, err.Error())
			return
		}
		reply(w, 200, map[string]bool{"ok": true})
	case "POST used":
		v.mu.Lock()
		if s := v.views[id]; s != nil {
			s.used = v.now()
		}
		v.mu.Unlock()
		reply(w, 200, map[string]bool{"ok": true})
	case "POST enter":
		opened(id)
	default:
		problem(w, 405, "not allowed")
	}
}

func (v *web) newTicket(session string) string {
	t := random(24)
	v.mu.Lock()
	defer v.mu.Unlock()
	for k, x := range v.tickets {
		if v.now().After(x.until) {
			delete(v.tickets, k)
		}
	}
	v.tickets[t] = ticket{session, v.now().Add(ticketFor)}
	return t
}

// know brings the page's own notes in line with the sessions there are.
func (v *web) know(list []session, id, site string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	there := map[string]bool{}
	for _, s := range list {
		there[s.ID] = true
		if v.views[s.ID] == nil {
			v.views[s.ID] = &view{token: random(24), slot: s.Slot, seen: v.now(), used: v.now(), proxy: gate.Xpra(app.Name, v.screen(s.Slot))}
		}
		if s.ID == id {
			v.views[s.ID].site = site
		}
	}
	for k := range v.views {
		if !there[k] {
			delete(v.views, k)
		}
	}
}

func (v *web) start(link string, mobile bool) (answer, error) {
	v.order.Lock()
	defer v.order.Unlock()
	a, err := v.ask(request{Op: "open", URL: link, Mobile: mobile})
	if err != nil || a.Error != "" {
		return a, err
	}
	site := ""
	if u, err := url.Parse(link); err == nil {
		site = u.Hostname()
	}
	v.know(a.Sessions, a.ID, site)
	return a, nil
}

// end closes a session. The address of its screen stops working with it. The supervisor's answer
// only comes when the session is wiped, so this doesn't hold up the others.
func (v *web) end(id string) error {
	v.mu.Lock()
	delete(v.views, id)
	v.mu.Unlock()
	if _, err := v.ask(request{Op: "close", ID: id}); err != nil {
		return err
	}
	_, err := v.list()
	return err
}

func (v *web) list() ([]sessionInfo, error) {
	v.order.Lock()
	defer v.order.Unlock()
	a, err := v.ask(request{Op: "list"})
	if err != nil {
		return nil, err
	}
	v.know(a.Sessions, "", "")
	v.mu.Lock()
	defer v.mu.Unlock()
	out := []sessionInfo{}
	for _, s := range a.Sessions {
		x := v.views[s.ID]
		left := v.left(x)
		out = append(out, sessionInfo{ID: s.ID, Site: x.site, Created: s.Created, Ready: s.Ready, Mobile: s.Mobile, Watched: x.viewers > 0,
			Left: int(left / time.Second), Warn: left < warnFor && x.viewers > 0, Downloads: s.Downloads, Problem: s.Problem})
	}
	return out, nil
}

// left is how long a session has if nothing happens. The caller holds the lock.
func (v *web) left(s *view) time.Duration {
	left := s.used.Add(v.idle).Sub(v.now())
	if s.viewers == 0 {
		left = min(left, s.seen.Add(leftAlone).Sub(v.now()))
	}
	return max(left, 0)
}

// closeIdle ends the sessions nobody uses.
func (v *web) closeIdle() {
	list, err := v.list()
	if err != nil {
		return
	}
	for _, s := range list {
		if s.Left == 0 {
			log.Printf("closing a session nobody used")
			_ = v.end(s.ID)
		}
	}
}

// askSupervisor sends one request over the supervisor's socket.
func askSupervisor(q request) (a answer, err error) {
	c, err := net.DialTimeout("unix", superSocket, 5*time.Second)
	if err != nil {
		return a, errors.New("the part that runs the browsers isn't answering")
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(50 * time.Second))
	b, _ := json.Marshal(q)
	if _, err := c.Write(append(b, '\n')); err != nil {
		return a, err
	}
	line, err := bufio.NewReader(io.LimitReader(c, 1<<20)).ReadBytes('\n')
	if err != nil {
		return a, errors.New("the part that runs the browsers didn't answer in time")
	}
	return a, json.NewDecoder(bytes.NewReader(line)).Decode(&a)
}

func runWeb() {
	gate.Main(app, func(g *gate.Gate) error {
		idle, err := envNumber("IB_IDLE", 30, 1, 1440)
		if err != nil {
			return err
		}
		max, err := envNumber("IB_SESSIONS", 2, 1, maxSlots)
		if err != nil {
			return err
		}
		v, err := newWeb(g, askSupervisor, screenSocket, os.DirFS(filepath.Join(xpraDir, "share/xpra/www")), time.Duration(idle)*time.Minute, max)
		if err != nil {
			return err
		}
		go func() {
			for range time.Tick(10 * time.Second) {
				v.closeIdle()
			}
		}()
		return nil
	})
}
