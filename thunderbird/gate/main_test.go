package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"s71gate"
)

const pw = "correct horse battery"

func testGate(t *testing.T) *httptest.Server {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "x.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	xpra := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("the cookie reached Xpra")
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Security-Policy", "frame-ancestors *")
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			c, rw, _ := w.(http.Hijacker).Hijack()
			defer c.Close()
			io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			line, _ := rw.ReadString('\n')
			io.WriteString(c, "echo "+line)
			return
		}
		io.WriteString(w, "xpra "+r.URL.Path)
	})}
	go xpra.Serve(l)
	t.Cleanup(func() { xpra.Close() })
	g, err := gate.New(app, pw, []byte("secret"), nil, "140.1")
	if err != nil {
		t.Fatal(err)
	}
	g.ShowXpra(sock)
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, method, url, body string, hdr ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := (&http.Transport{}).RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func signIn(t *testing.T, srv *httptest.Server, hdr ...string) *http.Cookie {
	t.Helper()
	res, _ := do(t, "POST", srv.URL+"/signin", "password="+strings.ReplaceAll(pw, " ", "+"), hdr...)
	if res.StatusCode != 303 || len(res.Cookies()) != 1 {
		t.Fatalf("sign-in: %d %v", res.StatusCode, res.Cookies())
	}
	return res.Cookies()[0]
}

func TestNothingWithoutSignIn(t *testing.T) {
	srv := testGate(t)
	if res, body := do(t, "GET", srv.URL+"/", ""); res.StatusCode != 200 || !strings.Contains(body, "Sign in to open your mail") || strings.Contains(body, "xpra") {
		t.Fatalf("home: %d %s", res.StatusCode, body)
	}
	for _, p := range []string{"/index.html", "/js/Client.js", "/default-settings.txt", "/?x=1&password=x"} {
		if _, body := do(t, "GET", srv.URL+p, ""); strings.Contains(body, "xpra /") {
			t.Fatalf("%s passed without a sign-in", p)
		}
	}
	if res, _ := do(t, "GET", srv.URL+"/", "", "Upgrade", "websocket", "Connection", "Upgrade"); res.StatusCode != 401 {
		t.Fatalf("websocket: %d", res.StatusCode)
	}
	if res, body := do(t, "GET", srv.URL+"/healthz", ""); res.StatusCode != 200 || body != "ok\n" {
		t.Fatalf("health: %d %q", res.StatusCode, body)
	}
	if _, body := do(t, "GET", srv.URL+"/api/version", ""); !strings.Contains(body, `"app":"thunderbird"`) || !strings.Contains(body, `"version":"140.1"`) {
		t.Fatalf("version: %q", body)
	}
}

func TestSignInAndProxy(t *testing.T) {
	srv := testGate(t)
	c := signIn(t, srv)
	if c.Name != "s71_thunderbird" { // another name would sign everyone out
		t.Fatalf("cookie: %+v", c)
	}
	ck := c.Name + "=" + c.Value
	res, body := do(t, "GET", srv.URL+"/index.html", "", "Cookie", ck)
	if res.StatusCode != 200 || body != "xpra /index.html" || res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("page: %d %q %v", res.StatusCode, body, res.Header)
	}
	if v := res.Header.Values("Content-Security-Policy"); len(v) != 1 || !strings.HasSuffix(v[0], "frame-ancestors 'self'") {
		t.Fatalf("policy: %q", v)
	}
	// Settings in the address never reach Xpra's page.
	if res, _ := do(t, "GET", srv.URL+"/?server=evil.example.com", "", "Cookie", ck); res.StatusCode != 303 || res.Header.Get("Location") != "/" {
		t.Fatalf("query: %d", res.StatusCode)
	}
	if res, _ := do(t, "POST", srv.URL+"/", "x=1", "Cookie", ck); res.StatusCode != 405 {
		t.Fatalf("post: %d", res.StatusCode)
	}
}

func TestWebSocketOrigin(t *testing.T) {
	srv := testGate(t)
	c := signIn(t, srv)
	host := strings.TrimPrefix(srv.URL, "http://")
	try := func(origin string) string {
		conn, err := net.Dial("tcp", host)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(conn, "GET / HTTP/1.1\r\nHost: "+host+"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nOrigin: "+origin+"\r\nCookie: "+c.Name+"="+c.Value+"\r\n\r\n")
		b := make([]byte, 4096)
		n, _ := io.ReadAtLeast(conn, b, 12)
		io.WriteString(conn, "hello\n")
		rest, _ := io.ReadAll(conn)
		return string(b[:n]) + string(rest)
	}
	if got := try("http://" + host); !strings.Contains(got, "101") || !strings.Contains(got, "echo hello") {
		t.Fatalf("own origin: %q", got)
	}
	if got := try("http://evil.example.com"); !strings.Contains(got, "403") {
		t.Fatalf("other origin: %q", got)
	}
}
