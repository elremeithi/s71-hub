package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePlugin stands in for the S71 Panic plugin on Unraid: it opens the hub's sealed messages with
// the key it was given and logs what it was asked, in the same list as Cloudflare and the rest.
type fakePlugin struct {
	s      *panicServer
	mu     sync.Mutex
	key    string
	status string // what it answers
	code   int
	asked  map[string]json.RawMessage
}

func (f *fakePlugin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := pluginSealKey(f.key)
	var e sealEnvelope
	_ = json.NewDecoder(r.Body).Decode(&e)
	plain, err := sealOpen(k, sealAAD("req", "hub", ""), e)
	if err != nil || e.K != "hub" || r.URL.Path != "/v1/hub" {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":"wrong key"}`))
		return
	}
	var in struct {
		P, N string
		B    json.RawMessage
		T    int64
	}
	_ = json.Unmarshal(plain, &in)
	f.asked[in.P] = in.B
	f.s.log("plugin " + in.P)
	b, _ := json.Marshal(map[string]any{"s": f.code, "b": json.RawMessage(f.status)})
	a, _ := sealBox(k, sealAAD("res", "hub", in.N), b)
	_ = json.NewEncoder(w).Encode(a)
}

func pluginEnv(t *testing.T) (*Hub, *panicServer, http.Handler, *fakePlugin) {
	t.Helper()
	f := &fakePlugin{key: "k1", code: 200, status: `{"version":"2026.12.24","lock":{"locked":true}}`, asked: map[string]json.RawMessage{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv("PANIC_PLUGIN_KEY", " k1\n")
	t.Setenv("PANIC_PLUGIN_URL", srv.URL+"/")
	h, s, hs := panicEnv(t)
	f.s = s
	return h, s, hs, f
}

func stepOf(h *Hub, key string) PanicStep {
	for _, s := range h.store.Get().Panic.Steps {
		if s.Key == key {
			return s
		}
	}
	return PanicStep{}
}

func (s *panicServer) index(c string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.IndexFunc(s.calls, func(x string) bool { return strings.HasPrefix(x, c) })
}

func TestPanicPlugin(t *testing.T) {
	h, s, _, f := pluginEnv(t)
	h.panic.after = func(time.Duration, func()) *time.Timer { return time.NewTimer(time.Hour) }
	if err := h.panic.Lock(nil, PanicOptions{Mode: "10m", Internet: true, Router: true}, "Chrome"); err != nil {
		t.Fatal(err)
	}
	waitLock(h.panic)
	if st := stepOf(h, "firewall"); st.State != "ok" || !strings.Contains(st.Info, "home network stays open") {
		t.Fatalf("%+v", st)
	}
	var in struct {
		Until int64
		By    string
	}
	_ = json.Unmarshal(f.asked["lock"], &in)
	if in.By != "Chrome" || in.Until != h.store.Get().Panic.Until || in.Until == 0 {
		t.Fatalf("%+v", in)
	}
	// Cloudflare and the router can't be reached once the firewall is on
	if a, b, c := s.index("cf add"), s.index("router lock"), s.index("plugin lock"); a < 0 || b < a || c < b {
		t.Fatalf("order: %v", s.calls)
	}
	f.status = `{"lock":{"locked":false}}`
	if err := h.panic.Unlock(false, "at home"); err != nil {
		t.Fatal(err)
	}
	if a, b := s.index("plugin unlock"), s.index("cf remove"); a < 0 || b < a {
		t.Fatalf("the firewall lets go first: %v", s.calls)
	}
	if st := h.store.Get().Panic; st.EndedHow != "at home" {
		t.Fatal(st.EndedHow)
	}
}

func TestPanicPluginProblems(t *testing.T) {
	h, s, _, f := pluginEnv(t)
	h.firewall.cfToken = "" // the plugin alone cuts the internet off: Cloudflare isn't a failure then
	f.status = `{"lock":{"locked":true},"uncovered":["pihole"]}`
	lock := func(o PanicOptions) PanicStep {
		t.Helper()
		if err := h.panic.Lock(nil, o, "Chrome"); err != nil {
			t.Fatal(err)
		}
		waitLock(h.panic)
		return stepOf(h, "firewall")
	}
	if st := lock(PanicOptions{Internet: true}); st.State != "ok" || !strings.Contains(st.Info, "pihole") || stepOf(h, "internet").Key != "" {
		t.Fatalf("%+v %+v", st, h.store.Get().Panic.Steps)
	}
	// it can't unlock: the hub unlocks what it can, and says where to do the rest
	f.code, f.status = 500, `{"error":"iptables is busy"}`
	if err := h.panic.Unlock(false, "at home"); err != nil {
		t.Fatal(err)
	}
	if st := h.store.Get().Panic; h.panic.Locked() || !strings.Contains(st.EndedHow, "iptables is busy") || !strings.Contains(st.EndedHow, "S71 Panic") {
		t.Fatal(st.EndedHow)
	}
	// it locks with problems, or doesn't answer: the step says so, and the rest goes on
	f.code, f.status = 200, `{"lock":{"locked":true,"problems":["no IPv6 rules"]}}`
	if st := lock(PanicOptions{Internet: true, Containers: true}); st.State != "failed" || !strings.Contains(st.Info, "no IPv6 rules") || !s.has("stop c:plex") {
		t.Fatalf("%+v", st)
	}
	f.status = `{"lock":{"locked":false}}`
	_ = h.panic.Unlock(false, "at home")
	h.panic.plugin.url = "http://127.0.0.1:1"
	if st := lock(PanicOptions{Internet: true}); st.State != "failed" || !strings.Contains(st.Info, "no answer") {
		t.Fatalf("%+v", st)
	}
	// the key was taken out of the container settings during the lock
	h.panic.plugin = nil
	_ = h.panic.Unlock(false, "at home")
	if st := h.store.Get().Panic; !strings.Contains(st.EndedHow, "PANIC_PLUGIN_KEY") {
		t.Fatal(st.EndedHow)
	}
	// "internet" not chosen: the plugin isn't asked
	h, s, _, _ = pluginEnv(t)
	_ = h.panic.Lock(nil, PanicOptions{}, "Chrome")
	waitLock(h.panic)
	_ = h.panic.Unlock(false, "at home")
	if s.index("plugin") >= 0 {
		t.Fatal(s.calls)
	}
}

func TestPanicPluginAnswers(t *testing.T) {
	h, _, _, f := pluginEnv(t)
	p := h.panic.plugin
	ctx := context.Background()
	if err := p.hello(ctx); err != nil || p.view()["ok"] != true || p.view()["version"] != "2026.12.24" {
		t.Fatal(err, p.view())
	}
	var in struct {
		Phones []map[string]string
		Proof  string
	}
	_ = json.Unmarshal(f.asked["hello"], &in)
	b := string(f.asked["hello"])
	if in.Phones == nil || len(in.Proof) != 64 || strings.Contains(b, h.cfg.Password) {
		t.Fatalf("the password itself is never sent: %s", b)
	}
	f.key = "another"
	if err := p.hello(ctx); err == nil || p.view()["ok"] != false || p.view()["error"] == nil {
		t.Fatal(err, p.view())
	}
	// something else on that port, or someone who doesn't have the key
	for _, body := range []string{`<html>`, `{}`, `{"iv":"AAAAAAAAAAAAAAAA","c":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
		p.url = srv.URL
		if err := p.hello(ctx); err == nil {
			t.Errorf("took %s", body)
		}
		srv.Close()
	}
	// an answer to another question
	var old []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if old == nil {
			rec := httptest.NewRecorder()
			f.ServeHTTP(rec, r)
			old = rec.Body.Bytes()
		}
		_, _ = w.Write(old)
	}))
	defer srv.Close()
	f.key, p.url = "k1", srv.URL
	if err := p.hello(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.hello(ctx); err == nil {
		t.Fatal("took an old answer")
	}
}

func TestPanicPluginAddress(t *testing.T) {
	h, _, _ := panicEnv(t)
	if newPanicPlugin(h) != nil {
		t.Fatal("off without a key")
	}
	t.Setenv("PANIC_PLUGIN_KEY", "k")
	for in, want := range map[string]string{"http://192.168.1.10": "http://192.168.1.10:5371", "https://192.168.1.10:4443/": "http://192.168.1.10:5371", "http://[fd00::1]:80": "http://[fd00::1]:5371", "": ""} {
		t.Setenv("UNRAID_URL", in)
		if p := newPanicPlugin(h); p.url != want {
			t.Errorf("%q: %q", in, p.url)
		}
	}
	t.Setenv("UNRAID_URL", "")
	if err := newPanicPlugin(h).hello(context.Background()); err == nil || !strings.Contains(err.Error(), "UNRAID_URL") {
		t.Fatal(err)
	}
}

// The real plugin, with a stand-in for iptables: the two halves have to agree on every byte.
func TestPanicPluginTogether(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the plugin")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "s71-panic")
	b := exec.Command("go", "build", "-o", bin, ".")
	b.Dir = "../panic-plugin"
	if out, err := b.CombinedOutput(); err != nil {
		t.Skipf("can't build the plugin here: %s", out)
	}
	h, _, _ := panicEnv(t)
	h.cfg.TOTPSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	a, err := newAuth(h.cfg, filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	h.auth = a
	for _, d := range []string{"boot", "run", "tpl", "bin"} {
		_ = os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	_ = os.WriteFile(filepath.Join(dir, "tpl", "my-S71-Hub.xml"), []byte(`<Container><Name>S71-Hub</Name><Repository>ghcr.io/example/s71-hub:latest</Repository>
<Config Target="HUB_PASSWORD">`+h.cfg.Password+`</Config><Config Target="HUB_TOTP_SECRET">`+h.cfg.TOTPSecret+`</Config></Container>`), 0o644)
	fake := `#!/bin/bash
f=` + dir + `/$(basename "$0" -restore)
case "$0" in *-restore) cat > "$f.in"; echo x >> "$f.loads"; exit 0;; esac
printf -- '-P INPUT ACCEPT\n-P FORWARD ACCEPT\n-P OUTPUT ACCEPT\n'
`
	for _, n := range []string{"iptables", "ip6tables", "iptables-restore", "ip6tables-restore"} {
		_ = os.WriteFile(filepath.Join(dir, "bin", n), []byte(fake), 0o755)
	}
	port := "58113"
	envs := append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"), "S71P_BOOT="+filepath.Join(dir, "boot"), "S71P_RUN="+filepath.Join(dir, "run"),
		"S71P_TEMPLATES="+filepath.Join(dir, "tpl"), "S71P_PLUGIN="+dir, "S71P_NOTIFY=/nowhere")
	run := func(args ...string) string {
		c := exec.Command(bin, args...)
		c.Env = envs
		out, _ := c.CombinedOutput()
		return strings.TrimSpace(string(out))
	}
	run("settings", "PORT="+port)
	key := run("key")
	svc := exec.Command(bin, "service")
	svc.Env = envs
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Process.Kill(); _ = svc.Wait() })

	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	t.Setenv("PANIC_PLUGIN_KEY", key)
	t.Setenv("PANIC_PLUGIN_URL", "http://127.0.0.1:"+port)
	p := newPanicPlugin(h)
	_ = h.store.Update(func(s *State) error {
		s.UnlockKeys = []UnlockKey{{ID: "k1", Device: "Pixel", Pub: base64.StdEncoding.EncodeToString(der), Seal: "AAAA"}}
		return nil
	})
	ctx := context.Background()
	for i := 0; i < 50 && p.hello(ctx) != nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if v := p.view(); v["ok"] != true || v["phones"] != 1 || v["phoneWhy"] != "" {
		t.Fatalf("%v", v)
	}
	st := PanicState{By: "Chrome", Opts: PanicOptions{Internet: true}}
	// this iptables keeps nothing, so the plugin has to notice that its rules aren't there
	if _, err := p.lock(ctx, &st); err == nil {
		t.Fatal("a lock that didn't take must be a failed step")
	}
	if !strings.Contains(run("status"), "LOCKED") {
		t.Fatal(run("status"))
	}
	if err := p.unlock(ctx, "at home"); err != nil {
		t.Fatal(err)
	}
	if out := run("status"); !strings.Contains(out, "Not locked") || !strings.Contains(out, "the hub: at home") {
		t.Fatal(out)
	}
}
