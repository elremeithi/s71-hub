package main

// The gateway with a real nginx in front, using the text the hub generates: one site as Nginx
// Proxy Manager builds it (its server block and include files, with the text where its Advanced
// tab lands), the other a plain nginx server block. Needs nginx (or NGINX_BIN); skipped without.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// npmHost is a proxy host as Nginx Proxy Manager 2.17 writes it, with Cache Assets, Websockets
// Support and a custom location on. {advanced} is the Advanced tab.
const npmHost = `
map $host $forward_scheme { default http; }
server {
  set $forward_scheme http;
  set $server         "127.0.0.1";
  set $port           {upstream};
  listen {listen} ssl;
  server_name unraid.example.com;
  ssl_certificate {dir}/cert.pem;
  ssl_certificate_key {dir}/key.pem;

  # Asset Caching
  location ~* ^.*\.(css|js|jpe?g|gif|png|webp|woff|woff2|eot|ttf|svg|ico|css\.map|js\.map)$ {
    proxy_cache public-cache;
    proxy_cache_key $host$request_uri;
    proxy_ignore_headers Set-Cookie Cache-Control Expires X-Accel-Expires;
    proxy_cache_valid any 30m;
    include {dir}/proxy.conf;
  }

  proxy_set_header Upgrade $http_upgrade;
  proxy_set_header Connection $http_connection;
  proxy_http_version 1.1;

{advanced}

  location /custom {
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_pass http://127.0.0.1:{upstream};
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $http_connection;
    proxy_http_version 1.1;
  }

  location / {
    client_max_body_size 2000m;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $http_connection;
    proxy_http_version 1.1;
    include {dir}/proxy.conf;
  }
}
`

const npmProxyConf = `add_header       X-Served-By $host;
proxy_set_header Host $host;
proxy_set_header X-Forwarded-Scheme $scheme;
proxy_set_header X-Forwarded-Proto  $scheme;
proxy_set_header X-Forwarded-For    $proxy_add_x_forwarded_for;
proxy_set_header X-Real-IP          $remote_addr;
proxy_pass       $forward_scheme://$server:$port$request_uri;
`

type gwNginx struct {
	*gwEnv
	addr   string // nginx, for every host name
	hubSrv *httptest.Server
	hits   atomic.Int64 // requests that reached a protected site
	pool   *x509.CertPool
}

func gatewayNginx(t *testing.T) *gwNginx { return gatewayNginxFor(t, nil) }

// gatewayNginxFor can put something else behind it: pages gets the environment to change the two
// sites, and the address they're at.
func gatewayNginxFor(t *testing.T, pages func(n *gwNginx, at string) http.Handler) *gwNginx {
	t.Helper()
	bin := os.Getenv("NGINX_BIN")
	if bin == "" {
		var err error
		if bin, err = exec.LookPath("nginx"); err != nil {
			t.Skip("no nginx here (set NGINX_BIN)")
		}
	}
	n := &gwNginx{gwEnv: gatewayEnv(t)}
	n.hubSrv = httptest.NewServer(n.srv)
	t.Cleanup(n.hubSrv.Close)
	n.unraid.Open = []string{"/graphql"}

	// the sites themselves: they answer anything that gets to them
	var other http.Handler
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.hits.Add(1)
		switch {
		case other != nil:
			other.ServeHTTP(w, r)
		case r.Header.Get("Upgrade") != "":
			c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer c.CloseNow()
			_, b, err := c.Read(r.Context())
			if err == nil {
				_ = c.Write(r.Context(), websocket.MessageText, append([]byte("echo "), b...))
			}
		case strings.HasPrefix(r.URL.Path, "/status/"):
			code := 0
			_, _ = fmt.Sscanf(r.URL.Path, "/status/%d", &code)
			w.WriteHeader(code)
			_, _ = io.WriteString(w, "the site's own answer")
		default:
			b, _ := io.ReadAll(r.Body)
			fmt.Fprintf(w, "SECRET %s %s body=%d", r.Method, r.RequestURI, len(b))
		}
	}))
	t.Cleanup(site.Close)
	if pages != nil {
		other = pages(n, site.URL)
	}
	n.sites(n.unraid, n.npm)

	dir := t.TempDir()
	n.addr = freeAddr(t)
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	n.pool = gwCert(t, write, "hub.example.com", "unraid.example.com", "npm.example.net")
	_, up, _ := strings.Cut(strings.TrimPrefix(site.URL, "http://"), ":")
	plain := gateServer(n.npm, n.hubSrv.URL)
	for _, r := range [][2]string{{"listen 443 ssl", "listen " + n.addr + " ssl"}, {"/etc/nginx/certs/npm.example.net.crt", dir + "/cert.pem"}, {"/etc/nginx/certs/npm.example.net.key", dir + "/key.pem"}, {"http://192.168.1.10:80;", site.URL + ";"}} {
		if !strings.Contains(plain, r[0]) && (n.npm.Kind == "" || !strings.HasPrefix(r[0], "http:")) {
			t.Fatalf("%q isn't in the server block", r[0])
		}
		plain = strings.Replace(plain, r[0], r[1], 1)
	}
	write("proxy.conf", npmProxyConf)
	if err := os.MkdirAll(filepath.Join(dir, "conf.d/include"), 0o700); err != nil {
		t.Fatal(err)
	}
	write("conf.d/include/proxy.conf", npmProxyConf) // where Nginx Proxy Manager has it
	user := ""
	if os.Getuid() == 0 {
		user = "user root;" // the test's folder is closed to nginx's usual user
	}
	write("nginx.conf", strings.NewReplacer("{user}", user, "{dir}", dir, "{listen}", n.addr, "{upstream}", up, "{hub}", n.hubSrv.URL,
		"{npmhost}", strings.NewReplacer("{dir}", dir, "{listen}", n.addr, "{upstream}", up, "{advanced}", gateNPM(n.unraid, n.hubSrv.URL)).Replace(npmHost), "{plain}", plain).Replace(`
daemon off;
{user}
worker_processes 1;
pid {dir}/pid;
error_log {dir}/error.log warn;
events { worker_connections 256; }
http {
  access_log off;
  client_body_temp_path {dir}/t1; proxy_temp_path {dir}/t2; fastcgi_temp_path {dir}/t3; uwsgi_temp_path {dir}/t4; scgi_temp_path {dir}/t5;
  proxy_cache_path {dir}/cache levels=1:2 keys_zone=public-cache:1m;
  proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
  server {
    listen {listen} ssl;
    server_name hub.example.com;
    ssl_certificate {dir}/cert.pem;
    ssl_certificate_key {dir}/key.pem;
    location / {
      proxy_pass {hub};
      proxy_set_header Host $host;
      proxy_set_header X-Forwarded-Proto $scheme;
      proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }
  }
{npmhost}
{plain}
}
`))
	cmd := exec.Command(bin, "-p", dir, "-e", dir+"/error.log", "-c", dir+"/nginx.conf")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	for i := 0; ; i++ {
		c, err := net.Dial("tcp", n.addr)
		if err == nil {
			_ = c.Close()
			break
		}
		if i > 50 {
			b, _ := os.ReadFile(dir + "/error.log")
			t.Fatalf("nginx didn't start: %s %s", out.String(), b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return n
}

func freeAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func gwCert(t *testing.T, write func(name, s string), names ...string) *x509.CertPool {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalPKCS8PrivateKey(key)
	write("cert.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
	write("key.pem", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})))
	pool := x509.NewCertPool()
	c, _ := x509.ParseCertificate(der)
	pool.AddCert(c)
	return pool
}

func (n *gwNginx) tls(host string) *tls.Config { return &tls.Config{RootCAs: n.pool, ServerName: host} }

// browser is an HTTP client with cookies, for which every host name is this nginx.
func (n *gwNginx) browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: n.pool},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", n.addr)
		}}}
}

func (n *gwNginx) do(c *http.Client, method, u string, body io.Reader, hd ...string) (int, string, *http.Response) {
	n.t.Helper()
	r, err := http.NewRequest(method, u, body)
	if err != nil {
		n.t.Fatal(err)
	}
	r.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux) Firefox/130.0")
	for i := 0; i+1 < len(hd); i += 2 {
		r.Header.Set(hd[i], hd[i+1])
	}
	res, err := c.Do(r)
	if err != nil {
		n.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res
}

const asPage = "text/html,application/xhtml+xml"

func (n *gwNginx) loginHub(c *http.Client) {
	n.t.Helper()
	if code, b, _ := n.do(c, "POST", gwHub+"/api/login", strings.NewReader(`{"user":"admin","password":"testpass123"}`)); code != 200 {
		n.t.Fatalf("hub login: %d %s", code, b)
	}
}

// raw sends a request exactly as written, which an HTTP client would tidy up first.
func (n *gwNginx) raw(host, req string) string {
	n.t.Helper()
	c, err := tls.Dial("tcp", n.addr, n.tls(host))
	if err != nil {
		n.t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(c, req)
	b, _ := io.ReadAll(bufio.NewReader(c))
	return string(b)
}

func TestGatewayBehindNginx(t *testing.T) {
	n := gatewayNginx(t)
	for _, base := range []string{"https://unraid.example.com", "https://npm.example.net"} {
		t.Run(base, func(t *testing.T) {
			c := n.browser()
			start := n.hits.Load()
			// signed out: a page leads to the hub's sign-in, everything else gets a 401
			code, body, res := n.do(c, "GET", base+"/Main?tab=1", nil, "Accept", asPage)
			if code != 200 || res.Request.URL.Host != "hub.example.com" || !strings.Contains(body, "Sign in to open ") {
				t.Fatalf("signed out: %d at %s", code, res.Request.URL)
			}
			for _, x := range [][2]string{{"GET", "/"}, {"GET", "/data.json"}, {"GET", "/app.js"}, {"GET", "/custom/x"}, {"GET", "/custom"}, {"HEAD", "/"}, {"POST", "/save"}, {"PUT", "/save"}, {"DELETE", "/x"}, {"OPTIONS", "/x"}, {"PROPFIND", "/dav"}} {
				code, body, res := n.do(c, x[0], base+x[1], strings.NewReader("a=1"))
				if code != 401 || res.Header.Get("Location") != "" || !strings.HasPrefix(res.Header.Get("WWW-Authenticate"), "S71-Gateway ") {
					t.Fatalf("%s %s: %d %s", x[0], x[1], code, body)
				}
			}
			// what the visitor says about itself changes nothing
			for _, h := range [][]string{
				{"X-S71-Gate-Key", n.unraid.ID + "." + n.unraid.Key, "X-S71-Gate-Uri", "/graphql", "X-S71-Gate-Method", "GET"},
				{"X-Original-URL", "/graphql", "X-Rewrite-URL", "/graphql", "X-Forwarded-Uri", "/graphql", "X-Original-URI", "/graphql"},
				{"X-Forwarded-For", "127.0.0.1", "X-Real-IP", "127.0.0.1", "X-Forwarded-Host", "hub.example.com", "CF-IPCountry", "XX"},
				{"X-S71-Hub", "x", "X-S71-User", "admin", "Authorization", "Bearer x"},
			} {
				if code, body, _ := n.do(c, "GET", base+"/", nil, h...); code != 401 {
					t.Fatalf("%v: %d %s", h, code, body)
				}
			}
			if _, _, err := websocket.Dial(context.Background(), "wss"+strings.TrimPrefix(base, "https")+"/ws", &websocket.DialOptions{HTTPClient: c}); err == nil {
				t.Fatal("a WebSocket opened signed out")
			}
			if n.hits.Load() != start {
				t.Fatal("something reached the site signed out")
			}

			// signed in: back at the page asked for
			n.loginHub(c)
			code, body, res = n.do(c, "GET", base+"/Main?tab=1&q=a%2Fb", nil, "Accept", asPage)
			if code != 200 || res.Request.URL.String() != base+"/Main?tab=1&q=a%2Fb" || body != "SECRET GET /Main?tab=1&q=a%2Fb body=0" {
				t.Fatalf("signed in: %d %s at %s", code, body, res.Request.URL)
			}
			if code, body, _ := n.do(c, "GET", base+"/custom/x", nil); code != 200 || !strings.Contains(body, "SECRET") {
				t.Fatalf("custom location: %d %s", code, body)
			}
			// a form or upload arrives whole, also a big one and one of unknown length
			big := bytes.Repeat([]byte("x"), 3<<20)
			if base == "https://npm.example.net" {
				big = big[:900<<10] // a plain nginx takes 1 MB unless told otherwise
			}
			if code, body, _ := n.do(c, "POST", base+"/save", bytes.NewReader(big)); code != 200 || !strings.HasSuffix(body, fmt.Sprintf("body=%d", len(big))) {
				t.Fatalf("POST: %d %s", code, body)
			}
			if code, body, _ := n.do(c, "POST", base+"/save", io.MultiReader(strings.NewReader("abc"), strings.NewReader("def"))); code != 200 || !strings.HasSuffix(body, "body=6") {
				t.Fatalf("chunked POST: %d %s", code, body)
			}
			ws, _, err := websocket.Dial(context.Background(), "wss"+strings.TrimPrefix(base, "https")+"/ws", &websocket.DialOptions{HTTPClient: c})
			if err != nil {
				t.Fatal(err)
			}
			_ = ws.Write(context.Background(), websocket.MessageText, []byte("hi"))
			if _, b, err := ws.Read(context.Background()); err != nil || string(b) != "echo hi" {
				t.Fatalf("WebSocket: %q %v", b, err)
			}
			_ = ws.CloseNow()
			// the site's own errors stay its own
			for _, st := range []int{401, 403, 500, 503} {
				if code, body, _ := n.do(c, "GET", fmt.Sprintf("%s/status/%d", base, st), nil, "Accept", asPage); code != st || body != "the site's own answer" {
					t.Fatalf("the site's %d: %d %s", st, code, body)
				}
			}

			// revoked: closed at the next request, cached files too
			if code, _, _ := n.do(c, "GET", base+"/app.js", nil); code != 200 {
				t.Fatalf("app.js: %d", code)
			}
			for _, s := range n.h.auth.List() {
				n.h.auth.Revoke(s.ID)
			}
			for _, p := range []string{"/", "/app.js", "/custom/x"} {
				if code, body, _ := n.do(c, "GET", base+p, nil); code != 401 || strings.Contains(body, "SECRET") {
					t.Fatalf("revoked, %s: %d %s", p, code, body)
				}
			}
			if code, _, res := n.do(c, "GET", base+"/", nil, "Accept", asPage); code != 200 || res.Request.URL.Host != "hub.example.com" {
				t.Fatalf("revoked page: %d %s", code, res.Request.URL)
			}
		})
	}
}

func TestGatewayBehindNginxAcrossSites(t *testing.T) {
	n := gatewayNginx(t)
	c := n.browser()
	n.loginHub(c)
	if code, body, _ := n.do(c, "GET", "https://unraid.example.com/", nil, "Accept", asPage); code != 200 || !strings.Contains(body, "SECRET") {
		t.Fatalf("%d %s", code, body)
	}
	at := func(u string) string {
		p, _ := url.Parse(u)
		out := []string{}
		for _, ck := range c.Jar.Cookies(p) {
			out = append(out, ck.Name+"="+ck.Value)
		}
		return strings.Join(out, "; ")
	}
	site, hub := at("https://unraid.example.com/"), at(gwHub+"/")
	if strings.Contains(hub, gateCookie) || strings.Contains(site, cookieName+"=") || at("https://npm.example.net/") != "" || at("https://example.com/") != "" {
		t.Fatalf("cookies went to the wrong host: site %q, hub %q", site, hub)
	}
	// carried over by hand
	fresh := n.browser()
	for _, x := range [][2]string{{"https://npm.example.net/", site}, {"https://unraid.example.com/", hub}, {gwHub + "/api/login/settings", site}, {gwHub + "/api/login/settings", strings.ReplaceAll(site, gateCookie, cookieName)}} {
		if code, body, _ := n.do(fresh, "GET", x[0], nil, "Cookie", x[1]); code != 401 {
			t.Fatalf("%s took another host's cookie: %d %s", x[0], code, body)
		}
	}
	// the hub's nginx addresses are no use from outside either
	if code, _, _ := n.do(fresh, "GET", gwHub+"/gate/n/check", nil, "Cookie", site); code != 403 {
		t.Fatalf("check without a key: %d", code)
	}
}

// Addresses written to be read one way by nginx and another by what's behind it.
func TestGatewayBehindNginxPaths(t *testing.T) {
	n := gatewayNginx(t)
	before := n.hits.Load()
	for _, p := range []string{
		"/.s71-gate/check", "/.s71-gate/signin", "/.s71-gate/", "/.s71-gate/../Main", "/.s71-gate/cb/../../Main", "/.s71-gate/cb/x", "/.s71-gate/cb%2f..%2f..%2fMain", "/.s71-gate%2fcb", "//.s71-gate//check", "/%2es71-gate/check",
		"/.s71-gate/cb?code=x", "/.s71-gate/cb#/../Main", "/@s71_gate_signin", "/@s71_gate_closed",
		"/graphql/..%2fMain", "/graphql/../Main", "/graphql/%2e%2e/Main", "/graphql/..;/Main", "/graphql//Main", "/graphql%00/Main", "/graphql/%252e%252e/Main", "/graphql\\..\\Main", "//graphql", "https://unraid.example.com/graphql/../Main",
	} {
		out := n.raw("unraid.example.com", "GET "+p+" HTTP/1.1\r\nHost: unraid.example.com\r\nConnection: close\r\n\r\n")
		line, _, _ := strings.Cut(out, "\r\n")
		if strings.Contains(out, "SECRET") || !strings.HasPrefix(line, "HTTP/1.1 4") {
			t.Errorf("%s: %s", p, line)
		}
	}
	// two requests in one, and a request with two lengths, don't get a second one through
	for _, req := range []string{
		"POST / HTTP/1.1\r\nHost: unraid.example.com\r\nContent-Length: 4\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\nGET /Main HTTP/1.1\r\nHost: unraid.example.com\r\nConnection: close\r\n\r\n",
		"POST / HTTP/1.1\r\nHost: unraid.example.com\r\nContent-Length: 60\r\n\r\nGET /Main HTTP/1.1\r\nHost: unraid.example.com\r\nX-S71: 1\r\n\r\nGET /Main HTTP/1.1\r\nHost: unraid.example.com\r\nConnection: close\r\n\r\n",
		"GET /Main HTTP/1.0\r\n\r\n",
		"GET / HTTP/1.1\r\nHost: unraid.example.com\r\nX_S71_Gate_Key: x\r\nX-S71-Gate-Key: x\r\nX-S71-Gate-Key: y\r\nConnection: X-S71-Gate-Key, close\r\n\r\n",
	} {
		if out := n.raw("unraid.example.com", req); strings.Contains(out, "SECRET") {
			t.Errorf("%q got through: %s", req, out)
		}
	}
	if n.hits.Load() != before {
		t.Fatal("something reached the site")
	}
	// the path left open works for an app without a browser, WebSocket included, and nothing next to it does
	c := n.browser()
	if code, body, _ := n.do(c, "POST", "https://unraid.example.com/graphql", strings.NewReader("{}")); code != 200 || !strings.Contains(body, "SECRET POST /graphql body=2") {
		t.Fatalf("open path: %d %s", code, body)
	}
	ws, _, err := websocket.Dial(context.Background(), "wss://unraid.example.com/graphql", &websocket.DialOptions{HTTPClient: c})
	if err != nil {
		t.Fatalf("open path, WebSocket: %v", err)
	}
	_ = ws.CloseNow()
	for _, hd := range []string{"X-Original-URL", "X-Rewrite-URL", "X-Original-URI", "X-Forwarded-Uri"} {
		if code, _, _ := n.do(c, "GET", "https://unraid.example.com/graphql", nil, hd, "/Main"); code != 401 {
			t.Fatalf("open path with %s: %d", hd, code)
		}
	}
}

func TestGatewayBehindNginxHubGone(t *testing.T) {
	n := gatewayNginx(t)
	c := n.browser()
	n.loginHub(c)
	for _, u := range []string{"https://unraid.example.com/", "https://npm.example.net/"} {
		if code, _, _ := n.do(c, "GET", u, nil, "Accept", asPage); code != 200 {
			t.Fatalf("%s: %d", u, code)
		}
	}
	closed := func(why string) {
		t.Helper()
		before := n.hits.Load()
		for _, u := range []string{"https://unraid.example.com/", "https://unraid.example.com/app.js", "https://unraid.example.com/graphql", "https://unraid.example.com/custom", "https://npm.example.net/"} {
			code, body, res := n.do(c, "GET", u, nil, "Accept", asPage)
			if code != 503 || !strings.Contains(body, "is closed: RaidPilot") || res.Header.Get("Cache-Control") != "no-store" {
				t.Fatalf("%s, %s: %d %s", why, u, code, body)
			}
		}
		if n.hits.Load() != before {
			t.Fatal(why + ": something reached the site")
		}
	}
	n.h.panic.locked.Store(true)
	closed("locked with the panic button")
	n.h.panic.locked.Store(false)
	if code, _, _ := n.do(c, "GET", "https://unraid.example.com/", nil); code != 200 {
		t.Fatalf("unlocked again: %d", code)
	}
	n.hubSrv.Close()
	closed("the hub stopped")
}
