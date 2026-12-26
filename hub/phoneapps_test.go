package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// paFake makes a file that looks like an app.
func paFake(t *testing.T, what string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, n := range []string{"AndroidManifest.xml", "classes.dex"} {
		w, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(w, what+n)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

type paEnv struct {
	*apkEnv
	p          *PhoneApps
	share      string
	phone, web *Session
}

func newPaEnv(t *testing.T) *paEnv {
	share := t.TempDir()
	t.Setenv("SHELF_ROOT", share)
	e := &paEnv{apkEnv: newApkEnv(t), share: share}
	e.p = e.h.phoneApps
	e.p.routes(e.mux)
	tok, _ := e.h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "My phone", "android")
	e.phone = &Session{App: true, ID: tok}
	e.web = e.on() // a browser, with the app cleaner on
	return e
}

func paApk(pkg, label, version string, code int64, signer string, parts map[string]string) map[string]any {
	l := []map[string]any{}
	for n, d := range parts {
		l = append(l, map[string]any{"name": n, "size": len(d)})
	}
	return map[string]any{"pkg": pkg, "label": label, "version": version, "code": code, "minSdk": 26, "signer": strings.Repeat(signer, 64), "parts": l}
}

func (e *paEnv) report(phone, name string, apps ...map[string]any) []any {
	e.t.Helper()
	code, v, _ := e.call(e.phone, "POST", "/api/phoneapps/phones", map[string]any{"id": strings.Repeat(phone, 32), "name": name, "android": "16", "sdk": 36, "abis": []string{"arm64-v8a"}, "apps": apps})
	if code != 200 {
		e.t.Fatalf("report: %d %v", code, v)
	}
	return v["need"].([]any)
}

func (e *paEnv) send(app map[string]any, parts map[string]string) string {
	e.t.Helper()
	code, v, _ := e.call(e.phone, "POST", "/api/phoneapps/uploads", map[string]any{"app": app, "from": "My phone"})
	if code != 200 {
		e.t.Fatalf("start: %d %v", code, v)
	}
	id := v["id"].(string)
	for n, d := range parts {
		at := int(v["at"].(map[string]any)[n].(float64))
		if at == len(d) {
			continue
		}
		if code, r, _ := e.call(e.phone, "PUT", fmt.Sprintf("/api/phoneapps/uploads/%s?part=%s&at=%d", id, n, at), d[at:]); code != 200 || r["at"] != float64(len(d)) {
			e.t.Fatalf("%s: %d %v", n, code, r)
		}
	}
	if code, v, _ := e.call(e.phone, "POST", "/api/phoneapps/uploads/"+id+"/done", nil); code != 200 {
		e.t.Fatalf("done: %d %v", code, v)
	}
	return id
}

func TestPhoneAppsBackupAndBack(t *testing.T) {
	e := newPaEnv(t)
	one := map[string]string{"base.apk": paFake(t, "tunes")}
	two := map[string]string{"base.apk": paFake(t, "reader"), "split_config.arm64_v8a.apk": paFake(t, "arm")}
	a, b := paApk("com.example.tunes", "Tunes / \"best\"", "1.2", 12, "a", one), paApk("com.example.reader", "Reader", "3.0", 30, "b", two)
	need := e.report("1", "Old phone", a, b)
	if len(need) != 2 {
		t.Fatalf("both are new, and it wants %v", need)
	}

	// a piece, a stop, and on from there
	_, v, _ := e.call(e.phone, "POST", "/api/phoneapps/uploads", map[string]any{"app": a, "from": "Old phone"})
	id := v["id"].(string)
	if id != need[0] {
		t.Errorf("the report calls it %v, the upload %s", need[0], id)
	}
	if code, r, _ := e.call(e.phone, "PUT", "/api/phoneapps/uploads/"+id+"?part=base.apk&at=0", one["base.apk"][:50]); code != 200 || r["at"] != 50. {
		t.Fatalf("first piece: %d %v", code, r)
	}
	if code, r, _ := e.call(e.phone, "PUT", "/api/phoneapps/uploads/"+id+"?part=base.apk&at=0", one["base.apk"][:50]); code != 409 || r["at"] != 50. {
		t.Errorf("the same piece again: %d %v", code, r)
	}
	if code, _, _ := e.call(e.phone, "PUT", "/api/phoneapps/uploads/"+id+"?part=../../x.apk&at=0", "x"); code != 400 {
		t.Errorf("a file it never spoke of: %d", code)
	}
	if code, _, _ := e.call(e.phone, "POST", "/api/phoneapps/uploads/"+id+"/done", nil); code != 400 {
		t.Errorf("done with half of it: %d", code)
	}
	if got := e.send(a, one); got != id {
		t.Errorf("another number: %s", got)
	}
	reader := e.send(b, two)
	if need := e.report("1", "Old phone", a, b); len(need) != 0 {
		t.Errorf("all is here, and it still wants %v", need)
	}
	if got, err := os.ReadFile(filepath.Join(e.share, "Phone apps", "Tunes _ _best_ (com.example.tunes)", "1.2 (12)", "base.apk")); err != nil || string(got) != one["base.apk"] {
		t.Errorf("the file isn't in the folder as it was: %v", err)
	}

	// what the other phone sees, and fetches
	_, v, _ = e.call(e.phone, "GET", "/api/phoneapps", nil)
	apps := v["apps"].([]any)
	if len(apps) != 2 || len(v["phones"].([]any)) != 1 {
		t.Fatalf("the list: %v", v)
	}
	for i, x := range apps[0].(map[string]any)["parts"].([]any) { // Reader
		x := x.(map[string]any)
		_, _, w := e.call(e.phone, "GET", fmt.Sprintf("/api/phoneapps/apps/%s/parts/%d", reader, i), nil)
		sum := sha256.Sum256(w.Body.Bytes())
		if w.Code != 200 || hex.EncodeToString(sum[:]) != x["sha256"] || w.Body.String() != two[x["name"].(string)] {
			t.Errorf("part %d: %d, not what was sent", i, w.Code)
		}
	}
	if strings.Contains(fmt.Sprint(v), strings.Repeat("1", 32)) {
		t.Error("the number a phone names itself with is shown to others")
	}

	// the browser gets one file
	_, _, w := e.call(e.web, "GET", "/api/phoneapps/apps/"+reader+"/file", nil)
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil || len(z.File) != 2 || z.File[0].Name != "base.apk" {
		t.Fatalf("the .apks file: %v", err)
	}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if d, err := io.ReadAll(r); err != nil || string(d) != two[f.Name] { // checks its CRC too
			t.Errorf("%s in the .apks file: %v", f.Name, err)
		}
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "Reader 3.0.apks") {
		t.Error(w.Header().Get("Content-Disposition"))
	}

	// it can go to the app cleaner
	if code, v, _ := e.call(e.web, "POST", "/api/phoneapps/apps/"+id+"/clean", map[string]any{}); code != 200 || v["id"] == "" {
		t.Errorf("to the cleaner: %d %v", code, v)
	} else {
		e.wait(v["id"].(string))
	}

	// somebody changes a file in the folder
	dir := filepath.Join(e.share, "Phone apps", "Reader (com.example.reader)", "3.0 (30)")
	bad := []byte(two["base.apk"])
	bad[len(bad)/2] ^= 1
	if err := os.WriteFile(filepath.Join(dir, "base.apk"), bad, 0o664); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.call(e.phone, "GET", "/api/phoneapps/apps/"+reader+"/parts/0", nil); code != 409 {
		t.Errorf("a changed app is handed out: %d", code)
	}
	if code, _, _ := e.call(e.web, "GET", "/api/phoneapps/apps/"+reader+"/file", nil); code != 409 {
		t.Errorf("a changed app is handed out to the browser: %d", code)
	}
	// a copy of the right file, newer: fine
	if err := os.WriteFile(filepath.Join(dir, "base.apk"), []byte(two["base.apk"]), 0o664); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.call(e.phone, "GET", "/api/phoneapps/apps/"+reader+"/parts/0", nil); code != 200 {
		t.Errorf("the right file, copied back: %d", code)
	}
	// a link out of the folder
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte(two["base.apk"]), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "base.apk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "base.apk")); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.call(e.phone, "GET", "/api/phoneapps/apps/"+reader+"/parts/0", nil); code != 404 {
		t.Errorf("over a link: %d", code)
	}
}

func TestPhoneAppsOnlyAddsFromAPhone(t *testing.T) {
	e := newPaEnv(t)
	one := map[string]string{"base.apk": paFake(t, "x")}
	a := paApk("com.example.x", "X", "1", 1, "a", one)
	e.report("1", "P", a)
	id := e.send(a, one)
	for _, x := range []string{"GET /api/phoneapps/apps/" + id + "/file", "DELETE /api/phoneapps/apps/" + id, "DELETE /api/phoneapps/phones/x", "PUT /api/phoneapps/settings", "POST /api/phoneapps/apps/" + id + "/clean"} {
		m, p, _ := strings.Cut(x, " ")
		if code, _, _ := e.call(e.phone, m, p, map[string]any{}); code != 403 {
			t.Errorf("%s with an app's token: %d", x, code)
		}
	}
	for _, x := range []string{"GET /api/phoneapps", "POST /api/phoneapps/uploads", "GET /api/phoneapps/apps/" + id + "/parts/0"} {
		m, p, _ := strings.Cut(x, " ")
		if code, _, _ := e.call(nil, m, p, map[string]any{}); code != 401 {
			t.Errorf("%s by a stranger: %d", x, code)
		}
	}
	// names that would lead somewhere else, or aren't an app's
	for n, bad := range map[string]map[string]any{
		"package": paApk("../x", "X", "1", 1, "a", one), "no dot": paApk("x", "X", "1", 1, "a", one),
		"part": paApk("com.example.x", "X", "1", 1, "a", map[string]string{"../base.apk": "x"}), "hidden": paApk("com.example.x", "X", "1", 1, "a", map[string]string{".base.apk": "x"}),
		"no parts": paApk("com.example.x", "X", "1", 1, "a", nil), "signer": paApk("com.example.x", "X", "1", 1, "z", one),
	} {
		if code, _, _ := e.call(e.phone, "POST", "/api/phoneapps/uploads", map[string]any{"app": bad}); code != 400 {
			t.Errorf("%s: %d", n, code)
		}
	}
	// a version with a name that climbs
	up := paApk("com.example.y", "..", "../../..", 1, "a", one)
	e.send(up, one)
	if _, err := os.Stat(filepath.Join(e.share, "Phone apps", "App (com.example.y)", "_.._ (1)", "base.apk")); err != nil {
		l, _ := filepath.Glob(filepath.Join(e.share, "Phone apps", "*", "*", "*"))
		t.Errorf("%v in %v", err, l)
	}
	// something that isn't an app
	junk := map[string]string{"base.apk": strings.Repeat("junk", 100)}
	_, v, _ := e.call(e.phone, "POST", "/api/phoneapps/uploads", map[string]any{"app": paApk("com.example.junk", "Junk", "1", 1, "a", junk)})
	j := v["id"].(string)
	e.call(e.phone, "PUT", "/api/phoneapps/uploads/"+j+"?part=base.apk&at=0", junk["base.apk"])
	if code, _, _ := e.call(e.phone, "POST", "/api/phoneapps/uploads/"+j+"/done", nil); code != 400 {
		t.Errorf("junk taken for an app: %d", code)
	}
	t.Setenv("ENABLE_PCTOOLS", "false")
	if code, _, _ := e.call(e.phone, "GET", "/api/phoneapps", nil); code != 404 {
		t.Errorf("switched off: %d", code)
	}
}

func TestPhoneAppsVersionsAndFolder(t *testing.T) {
	e := newPaEnv(t)
	var ids []string
	v := func(n int64) (map[string]any, map[string]string) {
		p := map[string]string{"base.apk": paFake(t, fmt.Sprint("v", n))}
		return paApk("com.example.x", "X", fmt.Sprint(n), n, "a", p), p
	}
	other, op := v(1)
	e.report("2", "Tablet", other) // the tablet keeps version 1
	ids = append(ids, e.send(other, op))
	for n := int64(2); n <= 5; n++ {
		a, p := v(n)
		e.report("1", "Phone", a)
		ids = append(ids, e.send(a, p))
	}
	have := func() (l []string) {
		_, v, _ := e.call(e.web, "GET", "/api/phoneapps", nil)
		for _, a := range v["apps"].([]any) {
			l = append(l, a.(map[string]any)["version"].(string))
		}
		return l
	}
	if l := have(); !slices.Equal(l, []string{"5", "4", "1"}) { // two versions, and the one the tablet has
		t.Errorf("kept: %v", l)
	}
	if code, r, _ := e.call(e.web, "PUT", "/api/phoneapps/settings", map[string]any{"folder": "Backups/Apps", "keep": -1}); code != 200 || r["folder"] != "Backups/Apps" {
		t.Fatalf("another folder: %d %v", code, r)
	}
	if code, _, _ := e.call(e.phone, "GET", "/api/phoneapps/apps/"+ids[4]+"/parts/0", nil); code != 200 {
		t.Errorf("after the move: %d", code)
	}
	if _, err := os.Stat(filepath.Join(e.share, "Phone apps")); !os.IsNotExist(err) {
		t.Error("the old folder is still there")
	}
	for _, f := range []string{"../out", "a/../b", "/..", "a//b", "Backups/Apps/in"} {
		if code, _, _ := e.call(e.web, "PUT", "/api/phoneapps/settings", map[string]any{"folder": f, "keep": 2}); code != 400 {
			t.Errorf("folder %q: %d", f, code)
		}
	}
	if code, _, _ := e.call(e.web, "DELETE", "/api/phoneapps/apps/"+ids[0], nil); code != 200 {
		t.Error("deleting a version")
	}
	if l := have(); !slices.Equal(l, []string{"5", "4"}) {
		t.Errorf("after deleting: %v", l)
	}
	// it's there again after a restart
	e.h.phoneApps.reload()
	if l := have(); len(l) != 2 {
		t.Errorf("after a restart: %v", l)
	}
	// an upload that nobody goes on with
	a, _ := v(9)
	e.call(e.phone, "POST", "/api/phoneapps/uploads", map[string]any{"app": a})
	id := need(t, e, a)
	e.call(e.phone, "PUT", "/api/phoneapps/uploads/"+id+"?part=base.apk&at=0", "PK")
	e.p.tidy(time.Now().Add(paStale + time.Hour))
	if l, _ := filepath.Glob(filepath.Join(e.share, "Backups/Apps/*/9 (9)")); len(l) != 0 || len(e.p.ups) != 0 {
		t.Errorf("the stopped upload is still there: %v", l)
	}
}

func need(t *testing.T, e *paEnv, a map[string]any) string {
	t.Helper()
	l := e.report("1", "Phone", a)
	if len(l) != 1 {
		t.Fatalf("needs %v", l)
	}
	return l[0].(string)
}

// The phone's app works the number out by itself (PhoneAppsTest.java in shelf): both must agree.
func TestPhoneAppsNumber(t *testing.T) {
	a := &paApp{Pkg: "com.example.reader", Code: 30, Signer: strings.Repeat("b", 64), Parts: []paPart{{Name: "split_config.xxhdpi.apk", Size: 1000}, {Name: "base.apk", Size: 1001}, {Name: "split_config.arm64_v8a.apk", Size: 1002}}}
	if err := a.check(); err != nil {
		t.Fatal(err)
	}
	if got := a.id(); got != "1b05d01f824830e9386b" {
		t.Errorf("the number is %s", got)
	}
}
