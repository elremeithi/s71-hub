package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests run against a stand-in for Nginx Proxy Manager, below. To run the same ones against a
// real one (tried with 2.17.1), start an empty one and set NPM_TEST_URL, NPM_TEST_USER and
// NPM_TEST_PASS; its certificates must come from something that says yes to every name but those
// with "refused" in them.

const (
	npmUser = "raidpilot@example.com"
	npmPass = "npm-test-password"
)

// fakeNPM answers like Nginx Proxy Manager's API.
type fakeNPM struct {
	mu      sync.Mutex
	seq     int
	rows    map[string][]map[string]any // by path
	token   string
	otp     string // two-step sign-in, when set
	noRole  bool
	logins  int
	pass    string
	slow    time.Duration // how long a certificate takes
	unknown map[string]any
	files   map[int][]byte // what a certificate's download gives
}

// what each kind takes; the real one refuses anything else
var fakeTakes = map[string][]string{
	"proxy-hosts": {"domain_names", "forward_scheme", "forward_host", "forward_port", "certificate_id", "ssl_forced", "hsts_enabled", "hsts_subdomains", "trust_forwarded_proto",
		"http2_support", "block_exploits", "caching_enabled", "allow_websocket_upgrade", "access_list_id", "advanced_config", "enabled", "meta", "locations"},
	"redirection-hosts": {"domain_names", "forward_http_code", "forward_scheme", "forward_domain_name", "preserve_path", "certificate_id", "ssl_forced", "hsts_enabled", "hsts_subdomains",
		"http2_support", "block_exploits", "advanced_config", "meta"},
	"streams":    {"incoming_port", "forwarding_host", "forwarding_port", "tcp_forwarding", "udp_forwarding", "certificate_id", "meta", "domain_names"},
	"dead-hosts": {"domain_names", "certificate_id", "ssl_forced", "hsts_enabled", "hsts_subdomains", "http2_support", "advanced_config", "meta"},
}

func (f *fakeNPM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	say := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	bad := func(code int, msg string) {
		say(code, map[string]any{"error": map[string]any{"code": code, "message": msg}})
	}
	path := strings.TrimPrefix(r.URL.Path, "/api")
	var in map[string]any
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		_ = json.NewDecoder(r.Body).Decode(&in)
	}
	give := func() {
		f.token = randHex(8)
		say(200, map[string]any{"token": f.token, "expires": time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)})
	}
	switch {
	case path == "/":
		say(200, map[string]any{"status": "OK", "version": map[string]int{"major": 2, "minor": 17, "revision": 1}})
		return
	case path == "/tokens" && r.Method == "POST":
		f.logins++
		if in["identity"] != npmUser || in["secret"] != f.pass {
			bad(401, "Invalid email or password")
		} else if f.otp != "" {
			say(200, map[string]any{"requires_2fa": true, "challenge_token": "challenge"})
		} else {
			give()
		}
		return
	case path == "/tokens/2fa":
		if in["challenge_token"] != "challenge" || in["code"] != f.otp {
			bad(401, "Invalid verification code")
		} else {
			give()
		}
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token || f.token == "" {
		bad(401, "Token has expired")
		return
	}
	switch path {
	case "/tokens":
		give()
		return
	case "/users/me":
		roles := []string{"admin"}
		if f.noRole {
			roles = []string{}
		}
		say(200, map[string]any{"roles": roles})
		return
	case "/settings/default-site":
		if r.Method == "PUT" {
			f.unknown = in
		}
		say(200, f.unknown)
		return
	case "/audit-log":
		say(200, []any{})
		return
	case "/nginx/certificates/dns-providers":
		say(200, []map[string]string{{"id": "cloudflare", "name": "Cloudflare", "credentials": "dns_cloudflare_api_token=0123"}})
		return
	}
	p := strings.Split(strings.TrimPrefix(path, "/nginx/"), "/")
	kind, takes := p[0], fakeTakes[p[0]]
	at := -1
	if len(p) > 1 {
		id, _ := strconv.Atoi(p[1])
		at = slices.IndexFunc(f.rows[kind], func(x map[string]any) bool { return x["id"] == id })
		if at < 0 {
			bad(404, "Not Found")
			return
		}
	}
	// nginx tests the settings, and the entry goes offline when it doesn't like them
	test := func(x map[string]any) {
		if s, _ := x["advanced_config"].(string); strings.Contains(s, "nonsense") {
			x["meta"] = map[string]any{"nginx_online": false, "nginx_err": "2026/12/25 12:09:29 [emerg] 11867#11867: unknown directive \"nonsense\" in /data/nginx/proxy_host/1.conf:61\nnginx: configuration file /etc/nginx/nginx.conf test failed\n"}
		} else if takes != nil {
			x["meta"] = map[string]any{"nginx_online": true, "nginx_err": nil}
		}
	}
	fits := func() bool {
		for k := range in {
			if takes != nil && !slices.Contains(takes, k) {
				bad(400, "data must NOT have additional properties: "+k)
				return false
			}
		}
		names, _ := in["domain_names"].([]any)
		for _, o := range []string{"proxy-hosts", "redirection-hosts", "dead-hosts"} {
			for i, x := range f.rows[o] {
				l, _ := x["domain_names"].([]any)
				for _, n := range names {
					if takes != nil && slices.Contains(l, n) && (o != kind || i != at) {
						bad(400, fmt.Sprint(n, " is already in use"))
						return false
					}
				}
			}
		}
		return true
	}
	clean := func(x map[string]any) {
		if id, _ := x["certificate_id"].(float64); id == 0 {
			x["ssl_forced"], x["http2_support"] = false, false
		}
		if x["ssl_forced"] != true {
			x["hsts_enabled"] = false
		}
		if x["hsts_enabled"] != true {
			x["hsts_subdomains"] = false
		}
	}
	switch {
	case r.Method == "GET" && at < 0:
		l := f.rows[kind]
		if l == nil {
			l = []map[string]any{}
		}
		say(200, l)
	case r.Method == "GET" && len(p) > 2 && p[2] == "download":
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(f.files[f.rows[kind][at]["id"].(int)])
	case r.Method == "GET":
		say(200, f.rows[kind][at])
	case r.Method == "POST" && at < 0:
		if !fits() {
			return
		}
		if kind == "certificates" && in["provider"] == "letsencrypt" {
			time.Sleep(f.slow)
			if strings.Contains(fmt.Sprint(in["domain_names"]), "refused") {
				bad(400, "Let's Encrypt could not look up the domain.")
				return
			}
			in["expires_on"] = time.Now().AddDate(0, 0, 90).UTC().Format("2006-01-02 15:04:05")
		}
		f.seq++
		in["id"], in["enabled"] = f.seq, true
		if takes != nil {
			clean(in)
		}
		say(201, in) // before nginx was asked
		x := maps.Clone(in)
		test(x)
		f.rows[kind] = append(f.rows[kind], x)
	case r.Method == "PUT":
		if !fits() {
			return
		}
		x := maps.Clone(f.rows[kind][at])
		maps.Copy(x, in)
		if takes != nil {
			clean(x)
		}
		if x["enabled"] == true {
			test(x)
		}
		f.rows[kind][at] = x
		say(200, x)
	case r.Method == "DELETE":
		f.rows[kind] = slices.Delete(f.rows[kind], at, at+1)
		say(200, true)
	case p[2] == "enable" || p[2] == "disable":
		x := f.rows[kind][at]
		if x["enabled"] == (p[2] == "enable") {
			bad(400, "Host is already "+p[2]+"d")
			return
		}
		x["enabled"] = p[2] == "enable"
		if p[2] == "enable" {
			test(x)
		}
		say(200, true)
	case p[2] == "upload":
		if err := r.ParseMultipartForm(1 << 20); err != nil || len(r.MultipartForm.File["certificate"]) != 1 || len(r.MultipartForm.File["certificate_key"]) != 1 {
			bad(400, "Certificate file was not provided")
			return
		}
		f.rows[kind][at]["expires_on"] = "2027-05-01 10:00:00"
		say(200, true)
	default:
		say(200, f.rows[kind][at])
	}
}

type ngxEnv struct {
	t      *testing.T
	h      *Hub
	mux    http.Handler
	cookie *http.Cookie
	npm    *fakeNPM // nil when the tests run against a real one
	url    string
	code   string
}

func nginxEnv(t *testing.T, connect bool) *ngxEnv {
	t.Helper()
	g := gatewayEnv(t)
	e := &ngxEnv{t: t, h: g.h, mux: g.routes, cookie: g.cookie, code: "testpass123"}
	e.h.cfg.AppKey = strings.Repeat("k", 64)
	e.h.nginx = newNginx(e.h)
	e.h.nginx.routes(g.routes)
	g.sites()
	pass := npmPass
	if e.url = os.Getenv("NPM_TEST_URL"); e.url != "" {
		pass = os.Getenv("NPM_TEST_PASS")
	} else {
		e.npm = &fakeNPM{rows: map[string][]map[string]any{}, pass: npmPass, unknown: map[string]any{"value": "congratulations", "meta": map[string]any{}}}
		srv := httptest.NewServer(e.npm)
		t.Cleanup(srv.Close)
		e.url = srv.URL
	}
	if connect {
		e.want(200, "PUT", "/api/nginx/connection", map[string]any{"url": e.url, "user": npmUser, "password": pass, "confirm": e.code})
		for _, k := range ngxKinds { // a real one may have something from the test before
			rows, err := e.h.nginx.rows(t.Context(), k)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range rows {
				_ = e.h.nginx.call(t.Context(), "DELETE", fmt.Sprintf("%s/%d", k.path, r.num("id")), nil, nil)
			}
		}
		e.want(200, "PUT", "/api/nginx/defaults", map[string]any{"domain": "example.com", "host": "192.168.1.10", "cert": "none", "ssl": true, "http2": true, "websockets": true, "exploits": true})
	}
	return e
}

func (e *ngxEnv) do(method, path string, body any, hd ...string) (int, map[string]any) {
	e.t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
	r.Host = "hub.example.com"
	r.Header.Set("X-S71", "1")
	r.AddCookie(e.cookie)
	for i := 0; i+1 < len(hd); i += 2 {
		r.Header.Set(hd[i], hd[i+1])
	}
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (e *ngxEnv) want(code int, method, path string, body any, hd ...string) map[string]any {
	e.t.Helper()
	got, out := e.do(method, path, body, hd...)
	if got != code {
		e.t.Fatalf("%s %s %v: HTTP %d %v, want %d", method, path, body, got, out, code)
	}
	return out
}

func (e *ngxEnv) row(kind string, id any) ngxRow {
	e.t.Helper()
	k, _ := ngxKindOf(kind)
	r, err := e.h.nginx.one(e.t.Context(), k, toInt(id))
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *ngxEnv) says(out map[string]any, words string) {
	e.t.Helper()
	if s, _ := out["error"].(string); !strings.Contains(s, words) {
		e.t.Fatalf("it says %q, want something with %q", s, words)
	}
}

// A name and an address are enough; the rest comes from the defaults.
func TestNginxNewSite(t *testing.T) {
	e := nginxEnv(t, true)
	out := e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "films", "target": "7878"})
	r := e.row("sites", out["id"])
	if n := r.names(); len(n) != 1 || n[0] != "films.example.com" {
		t.Fatalf("names %v", n)
	}
	if r.str("forward_host") != "192.168.1.10" || r.num("forward_port") != 7878 || r.str("forward_scheme") != "http" || !r.yes("allow_websocket_upgrade") || !r.yes("block_exploits") || r.yes("caching_enabled") {
		t.Fatalf("it's %v", r)
	}
	if r.yes("ssl_forced") {
		t.Fatal("https is forced without a certificate")
	}
	// the same name again
	e.says(e.want(400, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "films", "target": "192.168.1.10:1"}), "already in use")
	for _, x := range []struct{ names, target, says string }{
		{"", "192.168.1.10:1", "enter a name"},
		{"fi{lms", "192.168.1.10:1", "can't be a site's name"},
		{"x", "", "enter where it goes"},
		{"x", "192.168.1.10:99999", "no port that exists"},
		{"x", "ftp://192.168.1.10", "http or https"},
		{"x", "192.168.1.10;}:80", "isn't an address"},
		{"x", "http://192.168.1.10:80/a b;", "isn't an address"},
		{"192.168.1.20", "192.168.1.10:1", "can't be a site's name"},
	} {
		e.says(e.want(400, "POST", "/api/nginx/hosts/sites", map[string]any{"names": x.names, "target": x.target}), x.says)
	}
	// several names, and an address of its own domain
	out = e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "a, b.example.com @ https://other.example.net/", "target": "https://nas:5001/web/", "exploits": false})
	r = e.row("sites", out["id"])
	if n := strings.Join(r.names(), " "); n != "a.example.com b.example.com example.com other.example.net" {
		t.Fatalf("names %s", n)
	}
	if r.str("forward_scheme") != "https" || r.str("forward_host") != "nas/web" || r.num("forward_port") != 5001 || r.yes("block_exploits") {
		t.Fatalf("it's %v", r)
	}
}

// Nobody has to know whether an app speaks http or https.
func TestNginxFindsHTTPS(t *testing.T) {
	e := nginxEnv(t, true)
	h := func(w http.ResponseWriter, _ *http.Request) {}
	plain, tls := httptest.NewServer(http.HandlerFunc(h)), httptest.NewTLSServer(http.HandlerFunc(h))
	defer plain.Close()
	defer tls.Close()
	tls.Config.ErrorLog, plain.Config.ErrorLog = nil, nil
	for i, x := range []struct{ srv, want string }{{plain.URL, "http"}, {tls.URL, "https"}} {
		_, at, _ := strings.Cut(x.srv, "://")
		out := e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": fmt.Sprint("s", i), "target": at})
		if got := e.row("sites", out["id"]).str("forward_scheme"); got != x.want {
			t.Errorf("%s: %s, want %s", at, got, x.want)
		}
	}
	if s, ok := speaks(t.Context(), ngxAim{host: "127.0.0.1", port: 1}); ok || s != "http" {
		t.Fatalf("nothing there: %s %v", s, ok)
	}
}

// nginx refuses something: a new site isn't left behind, and a changed one is as it was.
func TestNginxPutsBack(t *testing.T) {
	e := nginxEnv(t, true)
	bad := e.want(400, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "films", "target": "7878", "advanced": "nonsense on;", "confirm": e.code})
	e.says(bad, `unknown directive "nonsense"`)
	if s := bad["error"].(string); strings.Contains(s, "/data/") || strings.Contains(s, "emerg") {
		t.Errorf("it says %s", s)
	}
	if rows, _ := e.h.nginx.rows(t.Context(), ngxKinds[0]); len(rows) != 0 {
		t.Fatalf("left behind: %v", rows)
	}
	id := e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "films", "target": "7878"})["id"]
	at := fmt.Sprintf("/api/nginx/hosts/sites/%v", id)
	e.says(e.want(400, "PUT", at, map[string]any{"target": "192.168.1.11:9", "advanced": "nonsense on;", "confirm": e.code}), "everything is as it was")
	r := e.row("sites", id)
	if _, off := r.offline(); off || r.str("forward_host") != "192.168.1.10" || r.str("advanced_config") != "" {
		t.Fatalf("it's %v", r)
	}
	if v := e.want(200, "GET", "/api/nginx", nil); len(v["undo"].([]any)) != 0 {
		t.Fatalf("a change that didn't happen can be undone: %v", v["undo"])
	}
}

// The certificate: the one that was chosen, the one that fits, or a new one.
func TestNginxCertificates(t *testing.T) {
	e := nginxEnv(t, true)
	e.h.nginx.patience = 20 * time.Second
	def := func(cert string) {
		e.want(200, "PUT", "/api/nginx/defaults", map[string]any{"domain": "example.com", "host": "192.168.1.10", "cert": cert, "ssl": true, "http2": true, "hsts": true})
	}
	def("auto")
	r := e.row("sites", e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "one", "target": "1"})["id"])
	first := r.num("certificate_id")
	if first == 0 || !r.yes("ssl_forced") || !r.yes("http2_support") || !r.yes("hsts_enabled") {
		t.Fatalf("it's %v", r)
	}
	// a certificate of the owner's own for the whole domain
	wild := e.want(200, "POST", "/api/nginx/certs", map[string]any{"names": "*, @", "dns": "cloudflare", "credentials": "dns_cloudflare_api_token=0123"})["id"]
	r = e.row("sites", e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "two", "target": "2"})["id"])
	if r.num("certificate_id") != toInt(wild) {
		t.Fatalf("certificate %d, want %v", r.num("certificate_id"), wild)
	}
	def(fmt.Sprint(first)) // chosen, but not good for this name: the one that fits instead
	r = e.row("sites", e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "three", "target": "3"})["id"])
	if r.num("certificate_id") != toInt(wild) {
		t.Fatalf("certificate %d, want %v", r.num("certificate_id"), wild)
	}
	e.says(e.want(400, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "*.sub", "target": "3", "cert": "new"}), "needs your domain's DNS")
	e.says(e.want(400, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "refused.example.net", "target": "3"}), "No certificate for refused.example.net")
	if rows, _ := e.h.nginx.rows(t.Context(), ngxKinds[0]); len(rows) != 3 {
		t.Fatalf("%d sites, want 3", len(rows))
	}
	e.says(e.want(409, "DELETE", fmt.Sprintf("/api/nginx/certs/%v", wild), nil), "three.example.com, two.example.com")
	v := e.want(200, "GET", "/api/nginx", nil)
	if s, _ := json.Marshal(v["certs"]); strings.Contains(string(s), "api_token") {
		t.Fatal("a DNS key went to the page")
	}
	if e.npm == nil {
		return
	}
	// one that takes long: the page is told to come back
	e.npm.mu.Lock()
	e.npm.slow = 300 * time.Millisecond
	e.npm.mu.Unlock()
	e.h.nginx.patience = 50 * time.Millisecond
	code, out := e.do("POST", "/api/nginx/hosts/sites", map[string]any{"names": "slow", "target": "4", "cert": "new"})
	if code != 202 || out["job"] == nil {
		t.Fatalf("HTTP %d %v", code, out)
	}
	job := "/api/nginx/jobs/" + out["job"].(string)
	for code == 202 {
		code, out = e.do("GET", job, nil)
	}
	if code != 200 || out["title"] != "slow.example.com" {
		t.Fatalf("HTTP %d %v", code, out)
	}
	e.want(404, "GET", job, nil)
	e.want(200, "POST", "/api/nginx/certs", map[string]any{"name": "Mine", "cert": "-----BEGIN CERTIFICATE-----\nx\n-----END CERTIFICATE-----", "key": "-----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY-----"})
}

// Behind RaidPilot's sign-in: the text goes in by itself, the page never sees its key, and taking
// it out needs the owner's code.
func TestNginxGuard(t *testing.T) {
	e := nginxEnv(t, true)
	e.h.nginx.patience = 20 * time.Second
	e.says(e.want(400, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "films", "target": "7878", "guard": true}), "needs https")
	e.says(e.want(400, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "films series", "target": "7878", "guard": true, "cert": "new"}), "one name at a time")
	out := e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "films", "target": "7878", "guard": true, "cert": "new", "advanced": "client_max_body_size 1g;", "confirm": e.code})
	id := out["id"]
	at := fmt.Sprintf("/api/nginx/hosts/sites/%v", id)
	site, ok := e.h.gateway.siteFor([]string{"films.example.com"})
	r := e.row("sites", id)
	if text, rest := cutGate(r.str("advanced_config")); !ok || !strings.Contains(text, site.ID+"."+site.Key) || rest != "client_max_body_size 1g;" || strings.TrimSpace(text) != strings.TrimSpace(gateNPM(site, "http://192.168.1.10:8080")) {
		t.Fatalf("the text is %s", r.str("advanced_config"))
	}
	v := e.want(200, "GET", "/api/nginx", nil)
	if s, _ := json.Marshal(v); strings.Contains(string(s), site.Key) {
		t.Fatal("the site's key went to the page")
	}
	if s := v["sites"].([]any)[0].(map[string]any); s["guard"].(map[string]any)["on"] != true || s["guard"].(map[string]any)["old"] != false || s["advanced_config"] != "client_max_body_size 1g;" {
		t.Fatalf("the page gets %v", s)
	}
	// it stays when something else changes, also under another name
	e.want(200, "PUT", at, map[string]any{"cache": true})
	e.want(200, "PUT", at, map[string]any{"target": "7879"})
	e.want(200, "PUT", at, map[string]any{"names": "movies", "cert": "new"})
	if s, ok := e.h.gateway.siteFor([]string{"movies.example.com"}); !ok || s.Key != site.Key || !strings.Contains(e.row("sites", id).str("advanced_config"), "RaidPilot gateway for Films (movies.example.com)") && !strings.Contains(e.row("sites", id).str("advanced_config"), "(movies.example.com)") {
		t.Fatalf("after the new name: %v %v", s, ok)
	}
	// opening it takes the code
	code, out := e.do("PUT", at, map[string]any{"guard": false})
	if code != 428 || !strings.Contains(out["why"].(string), "open to anybody") {
		t.Fatalf("HTTP %d %v", code, out)
	}
	e.want(403, "PUT", at, map[string]any{"guard": false, "confirm": "wrong"})
	if text, _ := cutGate(e.row("sites", id).str("advanced_config")); text == "" {
		t.Fatal("it's open")
	}
	// the gateway's address changed: the text is old, and one click puts the new one in
	if err := e.h.gateway.update(func(st *GatewayState) error { st.Local = "http://192.168.1.10:9090"; return nil }); err != nil {
		t.Fatal(err)
	}
	v = e.want(200, "GET", "/api/nginx", nil)
	if s := v["sites"].([]any)[0].(map[string]any); s["guard"].(map[string]any)["old"] != true {
		t.Fatalf("the page gets %v", s["guard"])
	}
	e.want(200, "POST", "/api/nginx/guard", map[string]any{})
	if s := e.row("sites", id).str("advanced_config"); !strings.Contains(s, "192.168.1.10:9090") || strings.Contains(s, ":8080") || strings.Count(s, "auth_request /.s71-gate/check;") != 1 {
		t.Fatalf("the text is %s", s)
	}
	e.want(200, "PUT", at, map[string]any{"guard": false, "confirm": e.code})
	if s := e.row("sites", id).str("advanced_config"); s != "client_max_body_size 1g;" {
		t.Fatalf("the text is %s", s)
	}
	if _, ok := e.h.gateway.siteFor([]string{"movies.example.com"}); !ok {
		t.Fatal("how it was protected is forgotten, though it may be switched on again")
	}
	e.want(200, "POST", "/api/nginx/guard", map[string]any{"host": "movies.example.com"})
	if text, _ := cutGate(e.row("sites", id).str("advanced_config")); text == "" {
		t.Fatal("it isn't protected")
	}
	e.says(e.want(400, "POST", "/api/nginx/guard", map[string]any{"host": "nowhere.example.com"}), "has no site named nowhere.example.com")
	// a list that lets people past
	list := e.want(200, "POST", "/api/nginx/lists", map[string]any{"name": "Home", "satisfy_any": true, "clients": []map[string]string{{"address": "192.168.1.0/24"}}})["id"]
	e.says(e.want(400, "PUT", at, map[string]any{"list": list}), "past RaidPilot's sign-in")
	e.says(e.want(400, "PUT", at, map[string]any{"locations": []map[string]any{{"path": "/x", "target": "1", "list": list}}}), "past RaidPilot's sign-in")
	both := e.want(200, "POST", "/api/nginx/lists", map[string]any{"name": "Both", "clients": []map[string]string{{"address": "192.168.1.0/24"}}})["id"]
	e.want(200, "PUT", at, map[string]any{"list": both})
	e.says(e.want(400, "PUT", fmt.Sprintf("/api/nginx/lists/%v", both), map[string]any{"name": "Both", "satisfy_any": true, "clients": []map[string]string{{"address": "192.168.1.0/24"}}, "confirm": e.code}), "movies.example.com uses this list")
}

// Old texts, from when RaidPilot had another name, are found too.
func TestNginxOldText(t *testing.T) {
	for _, name := range []string{"RaidPilot", "S71 Hub"} {
		text, rest := cutGate("client_max_body_size 0;\n\n# " + name + " gateway for X (x.example.com). Keep it.\nauth_request /x;\n# end of the " + name + " gateway\n\ngzip off;\n")
		if !strings.Contains(text, "auth_request") || strings.Contains(rest, "auth_request") || !strings.HasPrefix(rest, "client_max") || !strings.HasSuffix(rest, "gzip off;") {
			t.Errorf("%s: %q and %q", name, text, rest)
		}
	}
}

// RaidPilot's own site, and the one it reaches Nginx Proxy Manager through, stay.
func TestNginxOwnSite(t *testing.T) {
	e := nginxEnv(t, true)
	id := e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "hub hub2", "target": "8080"})["id"]
	at := fmt.Sprintf("/api/nginx/hosts/sites/%v", id)
	e.says(e.want(400, "DELETE", at, nil), "how you open RaidPilot")
	e.says(e.want(400, "POST", at+"/off", nil), "how you open RaidPilot")
	e.says(e.want(400, "PUT", at, map[string]any{"names": "other", "confirm": e.code}), "has to stay")
	e.says(e.want(400, "PUT", at, map[string]any{"names": "hub", "guard": true, "cert": "new", "confirm": e.code}), "has this sign-in already")
	e.want(428, "PUT", at, map[string]any{"names": "hub"})
	e.want(200, "PUT", at, map[string]any{"names": "hub", "confirm": e.code})
	list := e.want(200, "POST", "/api/nginx/lists", map[string]any{"name": "Home", "clients": []map[string]string{{"address": "192.168.1.0/24"}}})["id"]
	e.says(e.want(400, "PUT", at, map[string]any{"list": list, "confirm": e.code}), "keep you out")
	// another name that goes to RaidPilot, like a short domain: it may go, with the code
	id = e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "go.example.net", "target": "8080"})["id"]
	at = fmt.Sprintf("/api/nginx/hosts/sites/%v", id)
	e.want(428, "PUT", at, map[string]any{"target": "9999"})
	e.want(428, "POST", at+"/off", nil)
	e.want(428, "DELETE", at, nil)
	e.want(200, "DELETE", at, map[string]any{"confirm": e.code})
}

// What opens something to the internet asks for the owner's code.
func TestNginxAsksForTheCode(t *testing.T) {
	t.Setenv("UNRAID_URL", "http://192.168.1.10/graphql")
	e := nginxEnv(t, true)
	e.want(428, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "server", "target": "http://192.168.1.10"})
	e.want(428, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "x", "target": "1", "advanced": "location /etc { root /; }"})
	e.want(428, "POST", "/api/nginx/hosts/ports", map[string]any{"port": 2222, "target": "192.168.1.10:22"})
	list := e.want(200, "POST", "/api/nginx/lists", map[string]any{"name": "Home", "clients": []map[string]string{{"address": "192.168.1.0/24"}}, "items": []map[string]string{{"username": "sara", "password": "secret-one"}}})["id"]
	id := e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "x", "target": "1", "list": list})["id"]
	at := fmt.Sprintf("/api/nginx/hosts/sites/%v", id)
	e.want(428, "PUT", at, map[string]any{"list": 0})
	all := e.want(200, "POST", "/api/nginx/lists", map[string]any{"name": "Everybody", "clients": []map[string]string{{"address": "0.0.0.0/0"}}})["id"]
	e.want(428, "PUT", at, map[string]any{"list": all})
	e.want(428, "PUT", at, map[string]any{"locations": []map[string]any{{"path": "/x", "target": "http://192.168.1.10/"}}})
	e.want(428, "PUT", at, map[string]any{"locations": []map[string]any{{"path": "/x", "target": "1", "advanced": "root /;"}}})
	e.want(428, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "y", "target": "1", "locations": []map[string]any{{"path": "/x", "target": "1", "advanced": "root /;"}}})
	e.want(428, "PUT", "/api/nginx/defaults", map[string]any{"domain": "example.com", "cert": "none", "advanced": "root /;"})
	// a path with a list of its own, sent back as it was and then without its list
	path := map[string]any{"path": "/x", "target": "1", "list": list}
	e.want(200, "PUT", at, map[string]any{"locations": []map[string]any{path}})
	was := len(e.want(200, "GET", "/api/nginx", nil)["undo"].([]any))
	e.want(200, "PUT", at, map[string]any{"locations": []map[string]any{{"path": "/x", "target": "http://192.168.1.10:1", "list": list}}})
	if got := len(e.want(200, "GET", "/api/nginx", nil)["undo"].([]any)); got != was {
		t.Fatal("saving a path as it was counts as a change")
	}
	e.want(428, "PUT", at, map[string]any{"locations": []map[string]any{{"path": "/x", "target": "1"}}})
	e.want(200, "PUT", at, map[string]any{"locations": []map[string]any{}, "confirm": e.code})
	e.want(428, "PUT", at, map[string]any{"target": "http://192.168.1.10:80"})
	e.want(200, "PUT", at, map[string]any{"websockets": false})
	if s := e.want(409, "DELETE", fmt.Sprintf("/api/nginx/lists/%v", list), nil); !strings.Contains(s["error"].(string), "x.example.com") {
		t.Fatalf("it says %v", s)
	}
	e.want(428, "PUT", fmt.Sprintf("/api/nginx/lists/%v", list), map[string]any{"name": "Home", "clients": []map[string]string{{"address": "all"}}})
	e.want(200, "PUT", fmt.Sprintf("/api/nginx/lists/%v", list), map[string]any{"name": "Home", "clients": []map[string]string{{"address": "192.168.0.0/16"}}, "confirm": e.code})
	e.want(200, "PUT", at, map[string]any{"list": 0, "confirm": e.code})
	e.want(200, "DELETE", fmt.Sprintf("/api/nginx/lists/%v", list), nil)
	e.want(400, "POST", "/api/nginx/lists", map[string]any{"name": "Empty"})
}

func TestNginxUndo(t *testing.T) {
	e := nginxEnv(t, true)
	e.h.nginx.patience = 20 * time.Second
	id := e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "films", "target": "7878", "guard": true, "cert": "new"})["id"]
	at := fmt.Sprintf("/api/nginx/hosts/sites/%v", id)
	site, _ := e.h.gateway.siteFor([]string{"films.example.com"})
	site.Strong, site.Minutes = true, 60
	if _, err := e.h.gateway.put(site); err != nil {
		t.Fatal(err)
	}
	e.want(200, "PUT", at, map[string]any{"target": "192.168.1.11:9000", "websockets": false})
	undo := func(i int) map[string]any {
		return e.want(200, "GET", "/api/nginx", nil)["undo"].([]any)[i].(map[string]any)
	}
	u := undo(0)
	if u["title"] != "films.example.com" || u["what"] != "changed" || fmt.Sprint(u["changed"]) != "[allow_websocket_upgrade forward_host forward_port]" {
		t.Fatalf("undo %v", u)
	}
	e.want(200, "POST", "/api/nginx/undo/"+u["id"].(string), nil)
	r := e.row("sites", id)
	if r.str("forward_host") != "192.168.1.10" || r.num("forward_port") != 7878 || !r.yes("allow_websocket_upgrade") {
		t.Fatalf("it's %v", r)
	}
	// deleted, and back again as protected as it was
	e.want(200, "POST", at+"/off", nil)
	e.want(200, "DELETE", at, nil)
	if _, ok := e.h.gateway.siteFor([]string{"films.example.com"}); ok {
		t.Fatal("the gateway still has the site")
	}
	e.h.nginx.undos, e.h.nginx.read = nil, false // as after a restart
	b, err := os.ReadFile(e.h.nginx.undoFile())
	if err != nil || strings.Contains(string(b), site.Key) {
		t.Fatalf("a key is in the file (%v)", err)
	}
	if u = undo(0); u["what"] != "deleted" {
		t.Fatalf("undo %v", u)
	}
	out := e.want(200, "POST", "/api/nginx/undo/"+u["id"].(string), nil)
	r = e.row("sites", out["id"])
	back, ok := e.h.gateway.siteFor([]string{"films.example.com"})
	if !ok || !back.Strong || back.Minutes != 60 || back.Key == site.Key || !strings.Contains(r.str("advanced_config"), back.Key) || r.yes("enabled") || r.num("forward_port") != 7878 {
		t.Fatalf("it's %v, %v", r, back)
	}
	e.want(404, "POST", "/api/nginx/undo/"+u["id"].(string), nil)
}

func TestNginxOtherKinds(t *testing.T) {
	e := nginxEnv(t, true)
	id := e.want(200, "POST", "/api/nginx/hosts/redirects", map[string]any{"names": "www", "target": "https://films.example.com/"})["id"]
	if r := e.row("redirects", id); r.str("forward_scheme") != "https" || r.str("forward_domain_name") != "films.example.com" || r.num("forward_http_code") != 301 || !r.yes("preserve_path") {
		t.Fatalf("it's %v", r)
	}
	e.want(200, "PUT", fmt.Sprintf("/api/nginx/hosts/redirects/%v", id), map[string]any{"status": 302, "keepPath": false})
	e.says(e.want(400, "POST", "/api/nginx/hosts/redirects", map[string]any{"names": "w", "target": "x y"}), "where it sends people")
	id = e.want(200, "POST", "/api/nginx/hosts/ports", map[string]any{"port": 25565, "target": "25565", "udp": true})["id"]
	if r := e.row("ports", id); r.str("forwarding_host") != "192.168.1.10" || !r.yes("udp_forwarding") || !r.yes("tcp_forwarding") {
		t.Fatalf("it's %v", r)
	}
	e.says(e.want(400, "POST", "/api/nginx/hosts/ports", map[string]any{"port": 443, "target": "25565"}), "nginx's own")
	e.says(e.want(400, "POST", "/api/nginx/hosts/ports", map[string]any{"port": 5000, "target": "25565", "tcp": false}), "TCP, UDP")
	id = e.want(200, "POST", "/api/nginx/hosts/closed", map[string]any{"names": "old"})["id"]
	e.want(200, "POST", fmt.Sprintf("/api/nginx/hosts/closed/%v/off", id), nil)
	if e.row("closed", id).yes("enabled") {
		t.Fatal("it's still on")
	}
	e.want(200, "PUT", "/api/nginx/unknown", map[string]any{"value": "redirect", "redirect": "https://example.com"})
	e.want(400, "PUT", "/api/nginx/unknown", map[string]any{"value": "redirect", "redirect": "nowhere"})
	if v := e.want(200, "GET", "/api/nginx", nil); v["unknown"].(map[string]any)["redirect"] != "https://example.com" || len(v["ports"].([]any)) != 1 || v["version"] != "2.17.1" {
		t.Fatalf("the page gets %v", v)
	}
	e.want(404, "POST", "/api/nginx/hosts/nonsense", map[string]any{})
	e.want(200, "GET", "/api/nginx/history", nil)
	// paths that go elsewhere
	id = e.want(200, "POST", "/api/nginx/hosts/sites", map[string]any{"names": "p", "target": "1", "locations": []map[string]any{{"path": "api", "target": "http://192.168.1.12:81/v1"}, {"path": "", "target": ""}}})["id"]
	l := e.row("sites", id)["locations"].([]any)
	if x := ngxRow(l[0].(map[string]any)); len(l) != 1 || x.str("path") != "/api" || x.str("forward_path") != "/v1" || x.num("forward_port") != 81 {
		t.Fatalf("paths %v", l)
	}
	e.says(e.want(400, "PUT", fmt.Sprintf("/api/nginx/hosts/sites/%v", id), map[string]any{"locations": []map[string]any{{"path": "/.s71-gate/x", "target": "1"}}}), "RaidPilot's own")
}

// The sign-in is kept sealed, isn't tried again once it was turned down, and isn't for apps.
func TestNginxConnection(t *testing.T) {
	if os.Getenv("NPM_TEST_URL") != "" {
		t.Skip("only with the stand-in")
	}
	e := nginxEnv(t, false)
	in := map[string]any{"url": e.url + "/", "user": npmUser, "password": npmPass}
	if v := e.want(200, "GET", "/api/nginx", nil); v["set"] != false {
		t.Fatalf("the page gets %v", v)
	}
	e.want(403, "PUT", "/api/nginx/connection", in)
	in["confirm"] = e.code
	in["password"] = "wrong"
	e.says(e.want(401, "PUT", "/api/nginx/connection", in), "doesn't know this e-mail address")
	in["password"] = npmPass
	e.npm.noRole = true
	e.says(e.want(400, "PUT", "/api/nginx/connection", in), "isn't an administrator")
	e.npm.noRole = false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/login", 302) }))
	defer other.Close()
	in["url"] = other.URL
	e.says(e.want(400, "PUT", "/api/nginx/connection", in), "sends on to another page")
	in["url"] = e.url

	// a two-step account: the page asks for the code, and only the token is kept
	e.npm.otp = "123456"
	if v := e.want(200, "PUT", "/api/nginx/connection", in); v["needOtp"] != true {
		t.Fatalf("the page gets %v", v)
	}
	in["otp"] = "000000"
	e.says(e.want(401, "PUT", "/api/nginx/connection", in), "code isn't right")
	in["otp"] = "123456"
	e.want(200, "PUT", "/api/nginx/connection", in)
	st := e.h.store.Get().Nginx
	if s, err := e.h.nginx.secret(st); err != nil || s.Token == "" || s.Password != "" {
		t.Fatalf("kept %v %v", s, err)
	}
	if v := e.want(200, "GET", "/api/nginx", nil); v["error"] != nil {
		t.Fatalf("the page gets %v", v["error"])
	}
	e.npm.token = "another" // it was thrown out
	if v := e.want(200, "GET", "/api/nginx", nil); !strings.Contains(fmt.Sprint(v["error"]), "connect it again") {
		t.Fatalf("the page gets %v", v["error"])
	}

	e.npm.otp = ""
	delete(in, "otp")
	e.want(200, "PUT", "/api/nginx/connection", in)
	b, _ := json.Marshal(e.h.store.Get())
	if strings.Contains(string(b), npmPass) || strings.Contains(string(b), e.npm.token) {
		t.Fatal("the password is in the settings as it is")
	}
	e.npm.token = "" // it runs out: the hub signs in again by itself
	if v := e.want(200, "GET", "/api/nginx", nil); v["error"] != nil {
		t.Fatalf("the page gets %v", v["error"])
	}
	e.npm.token, e.npm.pass = "", "changed"
	was := e.npm.logins
	for range 5 {
		if v := e.want(200, "GET", "/api/nginx", nil); !strings.Contains(fmt.Sprint(v["error"]), "connect it again") {
			t.Fatalf("the page gets %v", v["error"])
		}
	}
	if e.npm.logins != was+1 {
		t.Fatalf("it tried %d times", e.npm.logins-was)
	}
	e.want(200, "DELETE", "/api/nginx/connection", nil)
	e.says(e.want(409, "POST", "/api/nginx/hosts/closed", map[string]any{"names": "x.example.com", "cert": "none"}), "isn't connected")

	// an app's token and a switched-off service
	r := httptest.NewRequest("GET", "/api/nginx", nil)
	tok, _ := e.h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Phone", "android")
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("an app gets HTTP %d", w.Code)
	}
	if err := e.h.store.Update(func(st *State) error { st.Off = append(st.Off, nginxService); return nil }); err != nil {
		t.Fatal(err)
	}
	e.want(404, "GET", "/api/nginx", nil)
}

// The first defaults are what most of the sites there are have in common.
func TestNginxLearns(t *testing.T) {
	n := newNginx(testHub(t))
	site := func(name, host string, ssl, cache bool) ngxRow {
		return ngxRow{"domain_names": []any{name}, "forward_host": host, "ssl_forced": ssl, "http2_support": float64(1), "caching_enabled": cache}
	}
	d := n.learn([]ngxRow{site("a.example.com", "192.168.1.10", true, false), site("b.example.com", "192.168.1.10", true, true), site("c.example.net", "nas", true, false), site("example.com", "192.168.1.9", false, false)},
		[]ngxCert{{ID: 4, Names: []string{"a.example.com"}, Expires: "2099-01-01 00:00:00"}, {ID: 7, Names: []string{"example.com", "*.example.com"}, Expires: "2099-01-01 00:00:00"}, {ID: 8, Names: []string{"*.example.com"}, Expires: "2020-01-01 00:00:00"}})
	if d.Domain != "example.com" || d.Host != "192.168.1.10" || d.Cert != "7" || !d.SSL || !d.HTTP2 || d.Cache || d.Websockets || d.Guard {
		t.Fatalf("it's %+v", d)
	}
	if d := n.learn(nil, nil); d.Cert != "auto" || !d.SSL || !d.Websockets {
		t.Fatalf("with no sites it's %+v", d)
	}
	for _, x := range []struct {
		cert, name string
		want       bool
	}{{"*.example.com", "a.example.com", true}, {"*.example.com", "a.b.example.com", false}, {"*.example.com", "example.com", false}, {"*.example.com", "*.example.com", true}, {"*.example.com", "*.a.example.com", false}, {"A.example.com", "a.example.com", true}} {
		if got := (ngxCert{Names: []string{x.cert}}).covers(x.name); got != x.want {
			t.Errorf("%s for %s: %v", x.cert, x.name, got)
		}
	}
}

func TestNginxCheck(t *testing.T) {
	e := nginxEnv(t, true)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	id := e.want(200, "POST", "/api/nginx/hosts/ports", map[string]any{"port": 5001, "target": l.Addr().String()})["id"]
	at := fmt.Sprintf("/api/nginx/hosts/ports/%v", id)
	if v := e.want(200, "POST", at+"/check", nil); v["state"] != "ok" {
		t.Fatalf("it says %v", v)
	}
	e.want(200, "PUT", at, map[string]any{"target": "127.0.0.1:1"})
	if v := e.want(200, "POST", at+"/check", nil); v["state"] != "bad" || !strings.Contains(v["text"].(string), "Nothing answers at 127.0.0.1:1") {
		t.Fatalf("it says %v", v)
	}
	e.want(200, "POST", at+"/off", nil)
	if v := e.want(200, "POST", at+"/check", nil); !strings.Contains(v["text"].(string), "switched off") {
		t.Fatalf("it says %v", v)
	}
}
