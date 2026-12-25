package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"s71gate"
	"s71gate/socks"
)

func TestSites(t *testing.T) {
	for _, h := range []string{"app.fastmail.com", "APP.Fastmail.com.", "api.fastmail.com", "a.b.fastmail.com", "x.fastmailusercontent.com",
		"assets.fastmailcdn.com", "user.fm", "hcaptcha.com", "js.hcaptcha.com"} {
		if !isSite(h) {
			t.Errorf("%s is refused", h)
		}
	}
	for _, h := range []string{"", ".", "example.com", "fastmail.com.example.com", "evilfastmail.com", "app.fastmail.com.example.com", "fastmail.example.com",
		"notuser.fm", "x.user.fm", "sentry.io", "innocraft.cloud", "app.fastmail.co", "93.184.215.14", "192.168.1.10", "localhost", "firefox.settings.services.mozilla.com"} {
		if isSite(h) {
			t.Errorf("%q is allowed", h)
		}
	}
}

func TestWayOut(t *testing.T) {
	var dialled []string
	names := map[string][]string{
		"app.fastmail.com": {"93.184.215.14"}, "home.fastmail.com": {"192.168.1.10"}, "this.fastmail.com": {"127.0.0.1"}, "meta.fastmail.com": {"169.254.169.254"},
		"mapped.fastmail.com": {"::ffff:10.0.0.1"}, "six.fastmail.com": {"2606:2800:21f::1"}, "bridge.fastmail.com": {"8.8.4.4"},
		"mixed.fastmail.com": {"192.168.1.10", "93.184.215.14"}, "example.com": {"93.184.215.14"},
	}
	o := &out{
		own: func() []netip.Prefix { return socks.Prefixes("8.8.4.0/24") },
		lookup: func(_ context.Context, n string) (a []netip.Addr, err error) {
			if names[n] == nil {
				return nil, &net.DNSError{Err: "no such host", Name: n, IsNotFound: true}
			}
			for _, s := range names[n] {
				a = append(a, netip.MustParseAddr(s))
			}
			return a, nil
		},
		dial: func(_ context.Context, to netip.AddrPort) (net.Conn, error) {
			dialled = append(dialled, to.String())
			a, _ := net.Pipe()
			return a, nil
		},
	}
	try := func(host string, port uint16) error {
		_, err := o.connect(context.Background(), host, port)
		return err
	}
	for _, h := range []string{"home.fastmail.com", "this.fastmail.com", "meta.fastmail.com", "mapped.fastmail.com", "six.fastmail.com", "bridge.fastmail.com",
		"example.com", "93.184.215.14", "192.168.1.10", "127.0.0.1", "::1", ""} {
		if err := try(h, 443); !errors.Is(err, socks.ErrRefused) {
			t.Errorf("%q: %v", h, err)
		}
	}
	for _, p := range []uint16{0, 22, 25, 80, 445, 993, 8443} {
		if err := try("app.fastmail.com", p); !errors.Is(err, socks.ErrRefused) {
			t.Errorf("port %d: %v", p, err)
		}
	}
	if len(dialled) != 0 {
		t.Fatalf("connected to %v", dialled)
	}
	if err := try("nowhere.fastmail.com", 443); err == nil || errors.Is(err, socks.ErrRefused) {
		t.Errorf("a name that doesn't exist: %v", err)
	}
	if err := errors.Join(try("app.fastmail.com", 443), try("mixed.fastmail.com", 443)); err != nil || !slices.Equal(dialled, []string{"93.184.215.14:443", "93.184.215.14:443"}) {
		t.Errorf("%v, connected to %v", err, dialled)
	}
}

func message(v any) []byte {
	b, _ := json.Marshal(v)
	return append(binary.NativeEndian.AppendUint32(nil, uint32(len(b))), b...)
}

func TestLinks(t *testing.T) {
	defer func(was func(string) error) { openURL = was }(openURL)
	var opened []string
	openURL = func(s string) error {
		opened = append(opened, s)
		if strings.Contains(s, "nobody") {
			return errors.New("nobody is there")
		}
		return nil
	}
	good := []string{"https://shop.example.com/offer?id=1&b=%20c#top", "http://example.com", "https://user@example.com:8443/", "https://مثال.example.com/ä"}
	bad := []string{"", "javascript:alert(1)", "JavaScript:alert(1)", "file:///etc/passwd", "data:text/html,x", "ftp://example.com/", "mailto:sam@example.com", "tel:123",
		"about:config", "blob:https://example.com/1", "//example.com/", "https:///x", "https:example.com", "--help", " https://example.com/", "https://example.com/\nx",
		"https://example.com/a b", "https://example.com/" + strings.Repeat("a", maxLink)}
	var in, out bytes.Buffer
	for _, l := range append(slices.Clone(good), bad...) {
		in.Write(message(map[string]string{"open": l}))
	}
	in.Write(message([]int{1}))
	in.Write(message(map[string]string{"open": "https://nobody.example.com/"}))
	if err := passLinks(&in, &out); err != nil {
		t.Fatal(err)
	}
	if want := append(slices.Clone(good), "https://nobody.example.com/"); !slices.Equal(opened, want) {
		t.Errorf("opened %q", opened)
	}
	for i := 0; out.Len() > 0; i++ {
		var n uint32
		_ = binary.Read(&out, binary.NativeEndian, &n)
		if a := string(out.Next(int(n))); (a == "{}") != (i < len(good)) {
			t.Errorf("answer %d: %s", i, a)
		}
	}
	if err := passLinks(bytes.NewReader(binary.NativeEndian.AppendUint32(nil, 1<<31)), io.Discard); err == nil {
		t.Error("a message of 2 GB was taken")
	}
}

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// What may open in a window here has to be reachable, and the parts have to agree on their names.
func TestPartsFit(t *testing.T) {
	js := read(t, "extension/background.js")
	pages := regexp.MustCompile(`const PAGES = \[(.*)\];`).FindStringSubmatch(js)
	if pages == nil {
		t.Fatal("no PAGES in the extension")
	}
	list := regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(pages[1], -1)
	if len(list) == 0 {
		t.Error("PAGES is empty")
	}
	for _, p := range list {
		if !slices.Contains(sites, "*."+p[1]) {
			t.Errorf("%s may open here, but can't be reached", p[1])
		}
	}
	var ext struct {
		Specific struct {
			Gecko struct{ ID string }
		} `json:"browser_specific_settings"`
	}
	var host struct {
		Name    string
		Path    string
		Allowed []string `json:"allowed_extensions"`
	}
	var pol struct {
		Policies struct {
			ExtensionSettings map[string]struct {
				Mode string `json:"installation_mode"`
				URL  string `json:"install_url"`
			}
		}
	}
	for name, v := range map[string]any{"extension/manifest.json": &ext, "defaults/s71.links.json": &host, "defaults/policies.json": &pol} {
		if err := json.Unmarshal([]byte(read(t, name)), v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	id := ext.Specific.Gecko.ID
	if id == "" || !slices.Equal(host.Allowed, []string{id}) {
		t.Errorf("the extension is %q, links are taken from %q", id, host.Allowed)
	}
	if e := pol.Policies.ExtensionSettings; e[id].Mode != "force_installed" || e[id].URL != "file:///opt/s71/links.xpi" || e["*"].Mode != "blocked" {
		t.Errorf("extensions: %+v", e)
	}
	if !strings.Contains(js, "connectNative('"+host.Name+"')") || host.Path != "/opt/s71/link" {
		t.Errorf("the program for links: %+v", host)
	}
}

func TestSignIn(t *testing.T) {
	g, err := gate.New(app, "sample-password", []byte("secret"), nil, "140.1")
	if err != nil {
		t.Fatal(err)
	}
	g.ShowXpra(filepath.Join(t.TempDir(), "none.sock"))
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if b := w.Body.String(); !strings.Contains(b, "your Fastmail password") || !strings.Contains(b, `type="password"`) {
		t.Errorf("signed out: %d %s", w.Code, b)
	}
	r := httptest.NewRequest("POST", "/signin", strings.NewReader("password=sample-password"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if c := w.Result().Cookies(); w.Code >= http.StatusBadRequest || len(c) != 1 || c[0].Name != "s71_fastmail" || !c[0].HttpOnly {
		t.Errorf("signed in: %d %v", w.Code, c)
	}
}
