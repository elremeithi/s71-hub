// Command gate is the only thing in the S71-Thunderbird container that listens on the network.
// It asks for the password, remembers the sign-in with a cookie, decides which pages may show
// Thunderbird in a frame, and passes everything else to Xpra, which listens on a private socket.
//
// Xpra has a password of its own, but on a plain http:// home address its page refuses to take
// one, it asks again on every load, and it doesn't limit guesses.
package main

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
	cookieName   = "s71_thunderbird"
	signInFor    = 30 * 24 * time.Hour
	minPassword  = 8
	maxFailures  = 10 // wrong passwords from one address in failWindow
	failWindow   = 10 * time.Minute
	failureDelay = 400 * time.Millisecond
)

//go:embed signin.html
var signInHTML string
var signInPage = template.Must(template.New("signin").Parse(signInHTML))

type gate struct {
	password  string
	key       []byte   // signs the cookie; made from the password, so a new password ends every sign-in
	ancestors []string // origins that may show this in a frame
	version   string   // Thunderbird's, for the hub's Mail page
	proxy     *httputil.ReverseProxy
	health    *http.Client
	now       func() time.Time
	delay     time.Duration

	mu    sync.Mutex
	fails map[string][]time.Time
}

// parseOrigins reads the addresses that may frame Thunderbird. Anything that isn't exactly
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

func newGate(password string, secret []byte, ancestors []string, version, socket string) (*gate, error) {
	if len(password) < minPassword {
		return nil, fmt.Errorf("the password must have at least %d characters", minPassword)
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(password))
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
	}
	tr := &http.Transport{DialContext: dial, DisableKeepAlives: true, DisableCompression: true}
	g := &gate{password: password, key: mac.Sum(nil), ancestors: ancestors, version: version, now: time.Now, delay: failureDelay,
		fails: map[string][]time.Time{}, health: &http.Client{Transport: tr, Timeout: 5 * time.Second}}
	g.proxy = &httputil.ReverseProxy{
		Transport:     tr,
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
			http.Error(w, "Thunderbird is still starting. Try again in a few seconds.", http.StatusBadGateway)
		},
	}
	return g, nil
}

func (g *gate) sign(exp int64) string {
	mac := hmac.New(sha256.New, g.key)
	fmt.Fprintf(mac, "signin %d", exp)
	return strconv.FormatInt(exp, 10) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (g *gate) signedIn(r *http.Request) bool {
	for _, c := range r.CookiesNamed(cookieName) { // a framed and a full page can each have set one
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
func (g *gate) tooMany(ip string, failed bool) bool {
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

func (g *gate) setCookie(w http.ResponseWriter, r *http.Request, value string, age int) {
	c := &http.Cookie{Name: cookieName, Value: value, Path: "/", MaxAge: age, HttpOnly: true, SameSite: http.SameSiteLaxMode}
	if overHTTPS(r) {
		c.Secure = true
		if len(g.ancestors) > 0 { // the hub may be on another domain; browsers only allow that over https
			c.SameSite, c.Partitioned = http.SameSiteNoneMode, true
		}
	}
	http.SetCookie(w, c)
}

// sameOrigin rejects requests that another site makes with this one's cookie.
func sameOrigin(r *http.Request) bool {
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

func (g *gate) headers(w http.ResponseWriter) {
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

func (g *gate) showSignIn(w http.ResponseWriter, r *http.Request, code int, problem string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	if r.Method != http.MethodHead {
		_ = signInPage.Execute(w, map[string]string{"Problem": problem})
	}
}

func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.headers(w)
	switch r.URL.Path {
	case "/healthz":
		res, err := g.health.Get("http://xpra/favicon.ico")
		if err != nil {
			http.Error(w, "Xpra isn't answering", http.StatusServiceUnavailable)
			return
		}
		res.Body.Close()
		io.WriteString(w, "ok\n")
		return
	case "/api/version":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"app": "thunderbird", "version": g.version})
		return
	case "/signin":
		g.signIn(w, r)
		return
	case "/signout":
		if r.Method == http.MethodPost && sameOrigin(r) {
			g.setCookie(w, r, "", -1)
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !g.signedIn(r) {
		if r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.Header.Get("Upgrade") == "" {
			problem := ""
			if r.URL.Query().Has("signedin") {
				problem = "The password was right, but this browser didn't keep the sign-in. That happens when Thunderbird is shown inside a page on another domain. Open it full page, or give both addresses on the same domain."
			}
			g.showSignIn(w, r, http.StatusOK, problem)
			return
		}
		http.Error(w, "Sign in first.", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Not allowed.", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Upgrade") != "" && !sameOrigin(r) {
		http.Error(w, "Wrong origin.", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/" && r.URL.RawQuery != "" {
		// Xpra's page takes settings from the address (other servers, a password): none here.
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	g.proxy.ServeHTTP(w, r)
}

func (g *gate) signIn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "Wrong origin.", http.StatusForbidden)
		return
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if g.tooMany(ip, false) {
		g.showSignIn(w, r, http.StatusTooManyRequests, "Too many wrong passwords. Wait ten minutes and try again.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	got, want := sha256.Sum256([]byte(r.PostFormValue("password"))), sha256.Sum256([]byte(g.password))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		g.tooMany(ip, true)
		log.Printf("wrong password from %s", ip)
		time.Sleep(g.delay)
		g.showSignIn(w, r, http.StatusForbidden, "That password isn't right.")
		return
	}
	log.Printf("signed in from %s", ip)
	g.setCookie(w, r, g.sign(g.now().Add(signInFor).Unix()), int(signInFor/time.Second))
	http.Redirect(w, r, "/?signedin", http.StatusSeeOther)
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

func main() {
	log.SetFlags(log.LstdFlags)
	log.SetPrefix("gate: ")
	listen := cmp.Or(os.Getenv("TB_LISTEN"), ":8191")
	if len(os.Args) > 1 && os.Args[1] == "check" { // for the container's health check
		_, port, _ := net.SplitHostPort(listen)
		res, err := (&http.Client{Timeout: 8 * time.Second}).Get("http://127.0.0.1:" + port + "/healthz")
		if err != nil || res.StatusCode != 200 {
			fmt.Println("not healthy")
			os.Exit(1)
		}
		return
	}
	ancestors, err := parseOrigins(os.Getenv("TB_FRAME_ANCESTORS"))
	if err != nil {
		log.Fatal("Shown inside S71 Hub (TB_FRAME_ANCESTORS): ", err)
	}
	if len(os.Args) > 1 && os.Args[1] == "validate" { // before anything else starts
		if n := len(os.Getenv("TB_PASSWORD")); n < minPassword {
			log.Fatalf("set a password of at least %d characters (TB_PASSWORD). Thunderbird holds your mail, so it doesn't start without one.", minPassword)
		}
		return
	}
	secret, err := readSecret(cmp.Or(os.Getenv("TB_SECRET_FILE"), "/config/.s71/signin.key"))
	if err != nil {
		log.Fatal("couldn't keep the sign-in key: ", err)
	}
	g, err := newGate(os.Getenv("TB_PASSWORD"), secret, ancestors, os.Getenv("TB_VERSION"), cmp.Or(os.Getenv("TB_XPRA_SOCKET"), "/run/s71/web.sock"))
	if err != nil {
		log.Fatal(err)
	}
	_ = os.Unsetenv("TB_PASSWORD")
	srv := &http.Server{Addr: listen, Handler: g, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() { <-ctx.Done(); _ = srv.Close() }()
	log.Printf("listening on %s", listen)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
