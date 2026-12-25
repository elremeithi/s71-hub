// Package gate is the only thing that listens on the network in the containers that show a program
// in a browser page through Xpra (S71-Thunderbird, S71-Fastmail, S71-Browser). It asks for the
// password, remembers the sign-in with a cookie, and decides which pages may show it in a frame.
// What a signed-in browser gets is up to each container.
//
// Xpra has a password of its own, but on a plain http:// home address its page refuses to take
// one, it asks again on every load, and it doesn't limit guesses.
package gate

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	signInFor    = 30 * 24 * time.Hour
	minPassword  = 8
	maxFailures  = 10 // wrong passwords from one address in failWindow
	failWindow   = 10 * time.Minute
	failureDelay = 400 * time.Millisecond
)

//go:embed signin.html
var signInHTML string
var signInPage = template.Must(template.New("signin").Parse(signInHTML))

// App is what differs between the containers.
type App struct {
	ID     string // thunderbird: its cookie, /api/version and the name password managers see
	Name   string // Thunderbird: on the pages
	Env    string // TB: its settings are TB_PASSWORD, TB_LISTEN and so on
	Hint   string // on the sign-in page
	NoPass string // why it doesn't start without a password
	Listen string // :8191
}

type Gate struct {
	App
	// Healthy says what's wrong behind the gate, or nil.
	Healthy func() error
	// Open answers what needs no sign-in, and says whether it did. Optional.
	Open func(w http.ResponseWriter, r *http.Request) bool
	// Signed answers a signed-in browser.
	Signed http.Handler

	password  string
	key       []byte   // signs the cookie; made from the password, so a new password ends every sign-in
	ancestors []string // origins that may show this in a frame
	version   string   // the program's, for the hub
	now       func() time.Time
	delay     time.Duration

	mu    sync.Mutex
	fails map[string][]time.Time
}

// parseOrigins reads the addresses that may frame the page. Anything that isn't exactly
// scheme://host[:port] is an error: the list goes into a response header.
func parseOrigins(s string) ([]string, error) {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		u, err := url.Parse(f)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
			strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Host, "*;'\"") {
			return nil, fmt.Errorf("%q is not an address like https://hub.example.com or http://192.168.1.10:8088", f)
		}
		out = append(out, u.Scheme+"://"+u.Host)
	}
	return out, nil
}

func New(app App, password string, secret []byte, ancestors []string, version string) (*Gate, error) {
	if len(password) < minPassword {
		return nil, fmt.Errorf("the password must have at least %d characters", minPassword)
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(password))
	return &Gate{App: app, password: password, key: mac.Sum(nil), ancestors: ancestors, version: version,
		now: time.Now, delay: failureDelay, fails: map[string][]time.Time{}}, nil
}

func (g *Gate) cookieName() string { return "s71_" + g.ID }

// Xpra passes requests to the Xpra server on a private socket.
func Xpra(name, socket string) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport:     xpraTransport(socket),
		FlushInterval: -1,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host = "http", "xpra"
			r.Out.Host = r.In.Host // Xpra compares it with the Origin too
			r.Out.Header.Del("Cookie")
		},
		ModifyResponse: func(res *http.Response) error {
			for _, h := range []string{"Server", "Access-Control-Allow-Origin", "Cross-Origin-Resource-Policy", "Content-Security-Policy"} {
				res.Header.Del(h) // ours are set in ServeHTTP
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			w.Header().Set("Retry-After", "3")
			http.Error(w, name+" is still starting. Try again in a few seconds.", http.StatusBadGateway)
		},
	}
}

func xpraTransport(socket string) *http.Transport {
	return &http.Transport{DisableKeepAlives: true, DisableCompression: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
	}}
}

// XpraAnswers says whether the Xpra server on a socket is up.
func XpraAnswers(socket string) error {
	res, err := (&http.Client{Transport: xpraTransport(socket), Timeout: 5 * time.Second}).Get("http://xpra/favicon.ico")
	if err != nil {
		return errors.New("Xpra isn't answering")
	}
	return res.Body.Close()
}

// ShowXpra makes the page behind the gate all Xpra's, with its server on a private socket.
func (g *Gate) ShowXpra(socket string) {
	g.Healthy = func() error { return XpraAnswers(socket) }
	g.Signed = xpraPage{Xpra(g.Name, socket)}
}

type xpraPage struct{ xpra *httputil.ReverseProxy }

func (p xpraPage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Not allowed.", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Upgrade") != "" && !SameOrigin(r) {
		http.Error(w, "Wrong origin.", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/" && r.URL.RawQuery != "" {
		// Xpra's page takes settings from the address (other servers, a password): none here.
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	p.xpra.ServeHTTP(w, r)
}

func (g *Gate) sign(exp int64) string {
	mac := hmac.New(sha256.New, g.key)
	fmt.Fprintf(mac, "signin %d", exp)
	return strconv.FormatInt(exp, 10) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// SignedIn says whether a request carries a sign-in that still counts.
func (g *Gate) SignedIn(r *http.Request) bool {
	for _, c := range r.CookiesNamed(g.cookieName()) { // a framed and a full page can each have set one
		at, _, _ := strings.Cut(c.Value, ".")
		exp, err := strconv.ParseInt(at, 10, 64)
		if err == nil && g.now().Unix() < exp && subtle.ConstantTimeCompare([]byte(g.sign(exp)), []byte(c.Value)) == 1 {
			return true
		}
	}
	return false
}

// tooMany says whether an address has used up its guesses. Behind a reverse proxy everyone
// shares the proxy's address; X-Forwarded-For isn't used, as anyone can write one.
func (g *Gate) tooMany(ip string, failed bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	since := g.now().Add(-failWindow)
	for k, ts := range g.fails {
		for len(ts) > 0 && ts[0].Before(since) {
			ts = ts[1:]
		}
		if g.fails[k] = ts; len(ts) == 0 {
			delete(g.fails, k)
		}
	}
	if failed && len(g.fails[ip]) < maxFailures {
		g.fails[ip] = append(g.fails[ip], g.now())
	}
	return len(g.fails[ip]) >= maxFailures
}

func overHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (g *Gate) setCookie(w http.ResponseWriter, r *http.Request, value string, age int) {
	c := &http.Cookie{Name: g.cookieName(), Value: value, Path: "/", MaxAge: age, HttpOnly: true, SameSite: http.SameSiteLaxMode}
	if overHTTPS(r) {
		c.Secure = true
		if len(g.ancestors) > 0 { // the hub may be on another domain; browsers only allow that over https
			c.SameSite, c.Partitioned = http.SameSiteNoneMode, true
		}
	}
	http.SetCookie(w, c)
}

// SameOrigin rejects requests that another site makes with this one's cookie.
func SameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true // not a cross-site request from a browser
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" {
		return false
	}
	if _, _, err := net.SplitHostPort(r.Host); err != nil { // a reverse proxy may leave the port out
		return strings.EqualFold(u.Hostname(), strings.Trim(r.Host, "[]"))
	}
	return strings.EqualFold(u.Host, r.Host)
}

func (g *Gate) headers(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; "+
		"img-src 'self' data: blob:; media-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; worker-src 'self' blob:; "+
		"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors "+strings.Join(append([]string{"'self'"}, g.ancestors...), " "))
	if len(g.ancestors) == 0 {
		h.Set("X-Frame-Options", "SAMEORIGIN") // it can't name other origins, so only when there are none
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin") // with no-referrer, browsers send the sign-in form with "Origin: null"
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
}

func (g *Gate) showSignIn(w http.ResponseWriter, r *http.Request, code int, problem string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	if r.Method != http.MethodHead {
		_ = signInPage.Execute(w, map[string]string{"Problem": problem, "Name": g.Name, "Hint": g.Hint, "User": g.ID})
	}
}

func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.headers(w)
	switch r.URL.Path {
	case "/healthz":
		if err := g.Healthy(); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, "ok\n")
		return
	case "/api/version":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"app": g.ID, "version": g.version})
		return
	case "/signin":
		g.signIn(w, r)
		return
	case "/signout":
		if r.Method == http.MethodPost && SameOrigin(r) {
			g.setCookie(w, r, "", -1)
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if g.Open != nil && g.Open(w, r) {
		return
	}
	if !g.SignedIn(r) {
		if r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.Header.Get("Upgrade") == "" {
			problem := ""
			if r.URL.Query().Has("signedin") {
				problem = "The password was right, but this browser didn't keep the sign-in. That happens when " + g.Name + " is shown inside a page on another domain. Open it full page, or give both addresses on the same domain."
			}
			g.showSignIn(w, r, http.StatusOK, problem)
			return
		}
		http.Error(w, "Sign in first.", http.StatusUnauthorized)
		return
	}
	g.Signed.ServeHTTP(w, r)
}

// CheckPassword compares a password with the right one and counts wrong ones against the
// address they came from. The answer is an HTTP status: 200, 403 (wrong) or 429 (too many).
func (g *Gate) CheckPassword(r *http.Request, password string) int {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if g.tooMany(ip, false) {
		return http.StatusTooManyRequests
	}
	got, want := sha256.Sum256([]byte(password)), sha256.Sum256([]byte(g.password))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		g.tooMany(ip, true)
		log.Printf("wrong password from %s", ip)
		time.Sleep(g.delay)
		return http.StatusForbidden
	}
	return http.StatusOK
}

// SignIn sets the cookie that says this browser gave the password.
func (g *Gate) SignIn(w http.ResponseWriter, r *http.Request) {
	log.Printf("signed in from %s", r.RemoteAddr)
	g.setCookie(w, r, g.sign(g.now().Add(signInFor).Unix()), int(signInFor/time.Second))
}

func (g *Gate) signIn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !SameOrigin(r) {
		http.Error(w, "Wrong origin.", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	switch code := g.CheckPassword(r, r.PostFormValue("password")); code {
	case http.StatusOK:
		g.SignIn(w, r)
		http.Redirect(w, r, "/?signedin", http.StatusSeeOther)
	case http.StatusTooManyRequests:
		g.showSignIn(w, r, code, "Too many wrong passwords. Wait ten minutes and try again.")
	default:
		g.showSignIn(w, r, code, "That password isn't right.")
	}
}

// readSecret keeps a random key in the settings folder, so sign-ins survive a restart.
func readSecret(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err == nil && len(b) >= 32 {
		return b, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	b = make([]byte, 32)
	_, _ = rand.Read(b)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return b, os.WriteFile(path, b, 0o600)
}

// Main runs a container's gate: "check" for its health check, "validate" to look at the
// settings before anything else starts, and otherwise the web server. setup says what's behind it.
func Main(app App, setup func(g *Gate) error) {
	log.SetFlags(log.LstdFlags)
	log.SetPrefix("gate: ")
	get := func(name string) string { return os.Getenv(app.Env + "_" + name) }
	listen := cmp.Or(get("LISTEN"), app.Listen)
	if len(os.Args) > 1 && os.Args[1] == "check" { // for the container's health check
		_, port, _ := net.SplitHostPort(listen)
		res, err := (&http.Client{Timeout: 8 * time.Second}).Get("http://127.0.0.1:" + port + "/healthz")
		if err != nil || res.StatusCode != 200 {
			fmt.Println("not healthy")
			os.Exit(1)
		}
		return
	}
	ancestors, err := parseOrigins(get("FRAME_ANCESTORS"))
	if err != nil {
		log.Fatalf("Shown inside the hub (%s_FRAME_ANCESTORS): %v", app.Env, err)
	}
	if len(os.Args) > 1 && os.Args[1] == "validate" { // before anything else starts
		if n := len(get("PASSWORD")); n < minPassword {
			log.Fatalf("set a password of at least %d characters (%s_PASSWORD). %s", minPassword, app.Env, app.NoPass)
		}
		return
	}
	secret, err := readSecret(cmp.Or(get("SECRET_FILE"), "/config/.s71/signin.key"))
	if err != nil {
		log.Fatal("couldn't keep the sign-in key: ", err)
	}
	g, err := New(app, get("PASSWORD"), secret, ancestors, get("VERSION"))
	if err == nil {
		err = setup(g)
	}
	if err != nil {
		log.Fatal(err)
	}
	_ = os.Unsetenv(app.Env + "_PASSWORD")
	srv := &http.Server{Addr: listen, Handler: g, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() { <-ctx.Done(); _ = srv.Close() }()
	log.Printf("listening on %s", listen)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
