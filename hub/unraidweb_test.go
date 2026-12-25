package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func unraidSite(s GateSite, direct string) GateSite {
	s.Kind, s.Direct, s.Again, s.Strong, s.Open = gateUnraid, direct, true, true, nil
	return s
}

// The password signs in to the hub, but doesn't open a site that takes only the phone or a passkey.
func TestGatewayStrong(t *testing.T) {
	e := gatewayEnv(t)
	e.unraid = unraidSite(e.unraid, "http://192.168.1.10")
	e.sites(e.unraid, e.npm)
	_, start := e.begin(e.unraid, "/")
	gate := strings.TrimPrefix(start, "/gate/start?r=")
	if ways := e.h.logins.WaysFor(e.h.gateway.loginFor(gate)); strings.Join(ways, " ") != "device" {
		t.Fatalf("ways: %v", ways)
	}
	password := func(c *http.Cookie) *http.Cookie {
		t.Helper()
		w, _ := loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login", body: map[string]any{"user": "admin", "password": "testpass123"}, cookie: c})
		if w.Code != 200 {
			t.Fatalf("password: %d", w.Code)
		}
		return gwCookie(w, cookieName)
	}
	c := password(e.cookie)
	if w := e.hub(start, c); w.Code != 200 || !strings.Contains(w.Body.String(), "asks again") {
		t.Fatalf("the password opened it: %d", w.Code)
	}
	if w := e.hub(start, password(nil)); w.Code != 200 {
		t.Fatalf("the password opened it in a new browser: %d", w.Code)
	}
	// the same password still opens a site that takes it
	e.npm.Again = true
	e.sites(e.unraid, e.npm)
	_, other := e.begin(e.npm, "/")
	c = password(c)
	if w := e.hub(other, c); w.Code != 302 {
		t.Fatalf("a site that takes the password: %d", w.Code)
	}
	// an approval typed on a hub page doesn't either, and is refused with the reason
	w, q := loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login/request", body: map[string]any{"gate": gate}, cookie: c})
	if w.Code != 200 {
		t.Fatalf("request: %d %s", w.Code, w.Body)
	}
	if w, j := loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login/requests/" + q["id"].(string), body: map[string]any{"answer": "approve", "code": q["code"]}, cookie: c}); w.Code != 409 || strings.Contains(j["error"].(string), "password") {
		t.Fatalf("approved on a hub page: %d %v", w.Code, j)
	}
	// the phone does
	pid := e.h.approvals.Pending()[0]["id"].(string)
	if _, err := e.h.approvals.Answer(pid, "me", "kphone", signApprove(t, e.phone, pid), "phone"); err != nil {
		t.Fatal(err)
	}
	w, _ = loginDo(t, e.srv, loginCall{method: "POST", path: "/api/login/request/wait", body: map[string]any{"id": q["id"], "ticket": q["ticket"]}, cookie: c})
	c = gwCookie(w, cookieName)
	if c == nil {
		t.Fatal("not signed in after the phone's prompt")
	}
	if w := e.hub(start, c); w.Code != 302 {
		t.Fatalf("after the phone's prompt: %d", w.Code)
	}
	// the next trip asks again, and a password then doesn't bring the phone's answer back
	_, start = e.begin(e.unraid, "/")
	if w := e.hub(start, password(c)); w.Code != 200 {
		t.Fatalf("the password after the phone: %d", w.Code)
	}
}

func TestGatewayStrongProofs(t *testing.T) {
	e := gatewayEnv(t)
	for method, strong := range map[string]bool{"password": false, "device": false, "qr": false, "passkey": true} {
		w := httptest.NewRecorder()
		e.h.auth.NewSessionVia(w, httptest.NewRequest("POST", "/", nil), method)
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(w.Result().Cookies()[0])
		if s := e.h.auth.Session(r); s.Proved.IsZero() == strong {
			t.Errorf("%s: proved %v", method, s.Proved)
		}
	}
	// nothing set up: no way in, rather than the password
	if err := e.h.store.Update(func(s *State) error { s.UnlockKeys = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	if ways := e.h.logins.WaysFor(loginFor{Site: "Unraid", Person: true, Strong: true}); len(ways) != 0 {
		t.Errorf("ways with nothing set up: %v", ways)
	}
	if ways := e.h.logins.WaysFor(loginFor{}); ways[len(ways)-1] != "password" {
		t.Errorf("the hub's own sign-in must always take the password: %v", ways)
	}
}

func TestUnraidSiteSettings(t *testing.T) {
	t.Setenv("UNRAID_URL", "http://192.168.1.10/graphql")
	e := gatewayEnv(t)
	e.sites(e.npm)
	call := func(method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
		return loginDo(t, e.srv, loginCall{method: method, path: path, body: body, cookie: e.cookie})
	}
	site := func(more ...any) map[string]any {
		m := map[string]any{"host": "unraid.example.com", "label": "Unraid", "minutes": 60, "code": "testpass123", "kind": "unraid", "direct": "http://192.168.1.10", "strong": true}
		for i := 0; i+1 < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	for _, bad := range []map[string]any{site("direct", ""), site("direct", "192.168.1.10"), site("direct", "http://192.168.1.10/Main"), site("direct", "http://192.168.1.10;x"), site("direct", "http://unraid.example.com"),
		site("direct", "http://a$b"), site("open", []string{"/Main"}), site("open", []string{"/graphql", "/webterminal"}), site("kind", "router")} {
		if w, _ := call("POST", "/api/gateway/sites", bad); w.Code != 400 {
			t.Errorf("%v: %d", bad, w.Code)
		}
	}
	if _, j := call("GET", "/api/gateway", nil); j["suggestUnraid"] != "http://192.168.1.10" {
		t.Fatalf("suggested: %v", j["suggestUnraid"])
	}
	w, j := call("POST", "/api/gateway/sites", site())
	if w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	s, _ := e.h.gateway.site(j["id"].(string))
	if !s.Again || !s.Strong || s.Kind != gateUnraid || s.Direct != "http://192.168.1.10" || len(s.Open) != 0 {
		t.Fatalf("saved: %+v", s)
	}
	// an old page that doesn't know the kind can't take it away
	if w, _ := call("PUT", "/api/gateway/sites/"+s.ID, site("kind", "", "strong", false, "again", false)); w.Code != 200 {
		t.Fatalf("change: %d", w.Code)
	}
	if s, _ = e.h.gateway.site(s.ID); s.Kind != gateUnraid || s.Strong {
		t.Fatalf("changed: %+v", s)
	}
	// asking for more ends the sign-ins that gave less
	gate, _ := e.signIn(s, "/", e.cookie)
	e.check(s, 204, "signed in with less", gate)
	if w, _ := call("PUT", "/api/gateway/sites/"+s.ID, site()); w.Code != 200 {
		t.Fatalf("change back: %d", w.Code)
	}
	e.check(s, 401, "now takes only the phone or a passkey", gate)

	// UNRAID_URL going through this very site would lock the hub out
	t.Setenv("UNRAID_URL", "https://tower.example.com")
	if w, _ := call("POST", "/api/gateway/sites", site("host", "tower.example.com")); w.Code != 400 {
		t.Fatalf("the hub's own way to Unraid: %d", w.Code)
	}
}

func TestUnraidPages(t *testing.T) {
	t.Setenv("UNRAID_URL", "http://192.168.1.10")
	e := gatewayEnv(t)
	e.h.unraidRoutes(e.routes)
	ask := func(ip string, sites ...GateSite) map[string]any {
		e.sites(sites...)
		w, j := loginDo(t, e.srv, loginCall{method: "GET", path: "/api/unraid/web", cookie: e.cookie, ip: ip})
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return j
	}
	first := func(j map[string]any) map[string]any { return j["pages"].([]any)[0].(map[string]any) }
	if j := ask("192.168.1.55", e.npm); j["local"] != true || first(j)["home"] != "http://192.168.1.10" || first(j)["outside"] != nil {
		t.Fatalf("without the gateway: %v", j)
	}
	if j := ask("203.0.113.9", unraidSite(e.unraid, "http://192.168.1.11"), e.npm); j["local"] != false || first(j)["home"] != "http://192.168.1.11" || first(j)["outside"] != "https://unraid.example.com" {
		t.Fatalf("with it: %v", j)
	}
	r := httptest.NewRequest("GET", "/api/unraid/web", nil)
	tok, _ := e.h.auth.NewAppSession(r, "phone", "android")
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("an app: %d", w.Code)
	}
}

func TestUnraidNginxText(t *testing.T) {
	s := unraidSite(GateSite{ID: "aaaa0001", Host: "unraid.example.com:8443", Label: "Unraid", Minutes: 60, Key: strings.Repeat("a", 64)}, "https://192.168.1.10:444")
	npm := gateNPM(s, "http://192.168.1.10:8080")
	if regexp.MustCompile(`(?im)^(?:.*;)?\s*?location\s*?/\s*?{`).MatchString(npm) {
		t.Fatal("NPM would leave out its own location /")
	}
	for _, want := range []string{"proxy_redirect http://unraid.example.com/ https://unraid.example.com:8443/;", "proxy_redirect https://unraid.example.com/ https://unraid.example.com:8443/;",
		"proxy_redirect https://192.168.1.10:444/ https://unraid.example.com:8443/;", `(?!https://unraid\.example\.com:8443$)`, "include conf.d/include/proxy.conf;", "client_max_body_size 0;\n"} {
		if !strings.Contains(npm, want) {
			t.Errorf("NPM text lacks %s", want)
		}
	}
	if !strings.HasSuffix(npm, "\n# end of the RaidPilot gateway\n") || strings.Count(npm, "# end of the") != 1 {
		t.Error("the part to copy must end at its last line")
	}
	full := gateServer(s, "http://192.168.1.10:8080")
	if strings.Contains(full, "conf.d/include") || strings.Count(full, "proxy_pass https://192.168.1.10:444;") != 2 || strings.Count(full, "{") != strings.Count(full, "}") {
		t.Errorf("server block: %s", full)
	}
	for _, x := range []string{"{back}", "{pass}", "{origin}", "{site}"} {
		if strings.Contains(full+npm, x) {
			t.Errorf("%s not filled in", x)
		}
	}
	// other sites get none of it
	s.Kind = ""
	if text := gateNPM(s, "http://192.168.1.10:8080"); strings.Contains(text, "webterminal") || strings.Contains(text, "1d") {
		t.Error("another site got Unraid's text")
	}
}

// Unraid's SSL settings that keep its pages from opening under another name.
func TestUnraidSays(t *testing.T) {
	e := gatewayEnv(t)
	for name, x := range map[string]struct {
		code     int
		location string
		want     string
	}{
		"No":                 {200, "", ""},
		"Yes, by http":       {302, "https://unraid.example.com:444/login", "port 444"},
		"Yes, usual port":    {302, "https://unraid.example.com/login", "port 443"},
		"Strict, by http":    {302, "https://192-168-1-10.abcdef.myunraid.net/login", "Strict"},
		"Strict, by https":   {404, "", "Strict"},
		"a page of its own":  {302, "http://unraid.example.com/Main", ""},
		"signed in with SSO": {200, "", ""},
	} {
		us := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != "unraid.example.com" || r.URL.Path != "/login" || r.Header.Get("Cookie")+r.Header.Get("Authorization")+r.Header.Get("x-api-key") != "" {
				t.Errorf("asked for %s %s %v", r.Host, r.URL, r.Header)
			}
			if x.location != "" {
				w.Header().Set("Location", x.location)
			}
			w.WriteHeader(x.code)
		}))
		got := e.h.gateway.unraidSays(unraidSite(e.unraid, us.URL))
		us.Close()
		if (x.want == "") != (got == "") || !strings.Contains(got, x.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := e.h.gateway.unraidSays(unraidSite(e.unraid, "http://127.0.0.1:1")); !strings.Contains(got, "couldn't open Unraid") {
		t.Errorf("nothing there: %q", got)
	}
}

// Unraid's pages, by the rules in its own nginx setup (etc/rc.d/rc.nginx), behind a real nginx with
// the text the hub generates: once as Nginx Proxy Manager builds it, once as a plain server block.
func TestUnraidBehindNginx(t *testing.T) {
	go1 := make(chan struct{}, 2)
	origins := make(chan string, 20)
	n := gatewayNginxFor(t, func(n *gwNginx, at string) http.Handler {
		n.unraid, n.npm = unraidSite(n.unraid, at), unraidSite(n.npm, at)
		// what's tested is nginx, and the password is enough to sign in with here
		n.unraid.Again, n.unraid.Strong, n.npm.Again, n.npm.Strong = false, false, false, false
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			self := "http://" + r.Host // $scheme://$http_host
			switch {
			case r.URL.Path == "/":
				w.Header().Set("Location", self+"/Main")
				w.WriteHeader(302)
			case r.URL.Path == "/Docker":
				w.Header().Set("Location", self+"/login")
				w.WriteHeader(302)
			case strings.HasPrefix(r.URL.Path, "/webterminal/"), strings.HasPrefix(r.URL.Path, "/logterminal/"), strings.HasPrefix(r.URL.Path, "/sub/"):
				o := r.Header.Get("Origin")
				origins <- o
				if !strings.HasPrefix(r.URL.Path, "/sub/") && o != "" && o != self {
					w.WriteHeader(403)
					return
				}
				if r.Header.Get("Upgrade") == "" {
					fmt.Fprint(w, "TERMINAL PAGE")
					return
				}
				c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					return
				}
				defer c.CloseNow()
				_ = c.Write(r.Context(), websocket.MessageText, []byte("root@tower"))
				_, _, _ = c.Read(r.Context())
			case r.URL.Path == "/logging.htm": // shows a plugin being installed, line by line
				fmt.Fprint(w, "downloading\n")
				w.(http.Flusher).Flush()
				<-go1
				fmt.Fprint(w, "installed\n")
			default:
				size, _ := io.Copy(io.Discard, r.Body)
				fmt.Fprintf(w, "UNRAID %s host=%s body=%d", r.URL.Path, r.Host, size)
			}
		})
	})
	for _, base := range []string{"https://unraid.example.com", "https://npm.example.net"} {
		t.Run(base, func(t *testing.T) {
			c := n.browser()
			c.Timeout = 60 * time.Second
			host := strings.TrimPrefix(base, "https://")
			dial := func(path, origin string) (string, error) {
				hd := http.Header{}
				if origin != "" {
					hd.Set("Origin", origin)
				}
				ws, res, err := websocket.Dial(context.Background(), "wss://"+host+path, &websocket.DialOptions{HTTPClient: c, HTTPHeader: hd})
				if err != nil {
					if res != nil {
						return fmt.Sprint(res.StatusCode), err
					}
					return "", err
				}
				defer ws.CloseNow()
				_, b, err := ws.Read(context.Background())
				return string(b), err
			}
			// signed out nothing gets there, the API and the terminals included
			start := n.hits.Load()
			for _, p := range []string{"/", "/Main", "/webterminal/ttyd/", "/logterminal/syslog/", "/sub/session", "/login", "/webGui/images/x.png"} {
				if code, body, _ := n.do(c, "GET", base+p, nil); code != 401 {
					t.Fatalf("%s: %d %s", p, code, body)
				}
			}
			if code, body, _ := n.do(c, "POST", base+"/graphql", strings.NewReader("{}"), "x-api-key", "k"); code != 401 {
				t.Fatalf("/graphql: %d %s", code, body)
			}
			for _, p := range []string{"/webterminal/ttyd/ws", "/sub/session", "/wsproxy/5700/", "/graphql"} {
				if got, err := dial(p, base); err == nil || got != "401" {
					t.Fatalf("WebSocket %s signed out: %s %v", p, got, err)
				}
			}
			if n.hits.Load() != start {
				t.Fatal("something reached Unraid signed out")
			}

			n.loginHub(c)
			// Unraid's redirects stay on this name, over https
			code, body, res := n.do(c, "GET", base+"/", nil, "Accept", asPage)
			if code != 200 || res.Request.URL.String() != base+"/Main" || body != "UNRAID /Main host="+host+" body=0" {
				t.Fatalf("front page: %d %s at %s", code, body, res.Request.URL)
			}
			if _, _, res := n.do(c, "GET", base+"/Docker", nil, "Accept", asPage); res.Request.URL.String() != base+"/login" {
				t.Fatalf("to the login page: %s", res.Request.URL)
			}
			// the terminals: from this site's own pages, not from another one's
			for _, p := range []string{"/webterminal/ttyd/ws", "/webterminal/syslog/ws", "/logterminal/plex.log/ws"} {
				if got, err := dial(p, base); err != nil || got != "root@tower" {
					t.Fatalf("%s: %q %v", p, got, err)
				}
				if o := <-origins; o != "" {
					t.Fatalf("%s: Unraid was told %q", p, o)
				}
			}
			if code, body, _ := n.do(c, "GET", base+"/webterminal/ttyd/", nil); code != 200 || body != "TERMINAL PAGE" {
				t.Fatalf("terminal page: %d %s", code, body)
			}
			<-origins
			if got, err := dial("/sub/session,parity", base); err != nil || got != "root@tower" {
				t.Fatalf("live updates: %q %v", got, err)
			}
			<-origins
			before := n.hits.Load()
			for _, o := range []string{"https://evil.example.com", "http://" + host, "https://" + host + ".example.org", "https://x" + host, "null", "https://" + host + ":444"} {
				for _, p := range []string{"/webterminal/ttyd/ws", "/sub/session", "/wsproxy/5700/", "/graphql"} {
					if got, err := dial(p, o); err == nil || got != "403" {
						t.Fatalf("%s from %s: %q %v", p, o, got, err)
					}
				}
			}
			if n.hits.Load() != before {
				t.Fatal("another site's WebSocket reached Unraid")
			}
			// a plugin's output comes in while it's installing
			r, _ := http.NewRequest("GET", base+"/logging.htm", nil)
			lr, err := c.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			line := make([]byte, 12)
			if _, err := io.ReadFull(lr.Body, line); err != nil || string(line) != "downloading\n" {
				t.Fatalf("output: %q %v", line, err)
			}
			go1 <- struct{}{}
			rest, _ := io.ReadAll(lr.Body)
			_ = lr.Body.Close()
			if string(rest) != "installed\n" {
				t.Fatalf("output: %q", rest)
			}
			// a big upload, larger than a plain nginx takes
			const size = 40 << 20
			if code, body, _ := n.do(c, "POST", base+"/upload", io.LimitReader(zeros{}, size)); code != 200 || !strings.HasSuffix(body, fmt.Sprintf("body=%d", size)) {
				t.Fatalf("upload: %d %s", code, body)
			}

			// the hub locked: all of it closed, the terminals too
			n.h.panic.locked.Store(true)
			defer n.h.panic.locked.Store(false)
			before = n.hits.Load()
			for _, p := range []string{"/Main", "/webterminal/ttyd/", "/logterminal/x/", "/sub/session", "/graphql"} {
				if code, body, _ := n.do(c, "GET", base+p, nil); code != 503 || !strings.Contains(body, "is closed: RaidPilot") {
					t.Fatalf("locked, %s: %d %s", p, code, body)
				}
			}
			if got, err := dial("/webterminal/ttyd/ws", base); err == nil || got != "503" {
				t.Fatalf("locked, a terminal: %q %v", got, err)
			}
			if n.hits.Load() != before {
				t.Fatal("locked, and something reached Unraid")
			}
		})
	}
	n.hubSrv.Close()
	c := n.browser()
	for _, u := range []string{"https://unraid.example.com/webterminal/ttyd/", "https://npm.example.net/Main"} {
		if code, _, _ := n.do(c, "GET", u, nil); code != 503 {
			t.Fatalf("the hub stopped, %s: %d", u, code)
		}
	}
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) { clear(b); return len(b), nil }
