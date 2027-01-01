package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrationLabOwnerAndEmbeddedFixture(t *testing.T) {
	t.Setenv("SHELF_ROOT", t.TempDir())
	h, prod, owner := pplEnv(t)
	c := pplCase{t, prod}
	_, invite := c.invite(owner, "alice", "shelf")
	guest := c.join(invite, pplPass)
	_, invite2 := c.invite(owner, "bob", "shelf")
	guest2 := c.join(invite2, pplPass)
	script, err := filepath.Abs("../migration-helper/docker_worker.py")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.migrationRoutes(mux, script)
	handler := h.people.Wrap(mux)
	call := func(m http.Handler, method, path, body string, cookie *http.Cookie, csrf bool, origin string, code int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, "https://hub.invalid/api/migration/"+path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if csrf {
			r.Header.Set("X-S71", "1")
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %d wanted %d: %s", path, w.Code, code, w.Body.String())
		}
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	const origin = "https://hub.invalid"
	call(prod, "GET", "status", "", nil, true, origin, 401)
	status := call(prod, "GET", "status", "", owner, true, origin, 200)
	if status["live"] != false || status["embedded"] != true {
		t.Fatal(status)
	}
	for _, g := range []*http.Cookie{guest, guest2} {
		call(prod, "GET", "status", "", g, true, origin, 403)
		call(prod, "POST", "preview", "{}", g, true, origin, 403)
	}
	call(handler, "POST", "preview", "{}", owner, false, origin, 403)
	call(handler, "POST", "preview", "{}", owner, true, "https://attacker.invalid", 403)
	call(handler, "POST", "preview", `{"url":"https://not-allowed.invalid"}`, owner, true, origin, 400)
	call(handler, "POST", "preview", `{"destination":"/data"}`, owner, true, origin, 400)
	first := call(handler, "POST", "preview", "{}", owner, true, origin, 200)
	t.Cleanup(func() {
		r := httptest.NewRequest("POST", "https://hub.invalid/api/migration/reset", strings.NewReader("{}"))
		r.AddCookie(owner)
		r.Header.Set("X-S71", "1")
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(httptest.NewRecorder(), r)
	})
	v := first["view"].(map[string]any)
	token := v["preview_token"].(string)
	conflicts := v["conflicts"].([]any)
	if len(conflicts) != 1 || v["files"] != float64(3) || v["identical"] != float64(1) || v["excluded_roots"].(map[string]any)["nonlocal-mount"] != float64(2) {
		t.Fatal(v)
	}
	row := conflicts[0].(map[string]any)
	id := row["id"].(string)
	suffix := row["suggested_suffix"].(string)
	// Another signed-in owner session cannot see, decide or reset the first session's fixture.
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	second := rec.Result().Cookies()[0]
	call(handler, "POST", "preview", "{}", second, true, origin, 409)
	call(handler, "POST", "reset", "{}", second, true, origin, 409)
	conf := func(dec, suf string) string {
		b, _ := json.Marshal(migrationLabRequest{Confirm: token, ID: id, Decision: dec, Suffix: suf})
		return string(b)
	}
	verify := `{"confirm":"` + token + `"}`
	call(handler, "POST", "verify", verify, owner, true, origin, 409)
	call(handler, "POST", "review", conf("replace", ""), owner, true, origin, 400)
	call(handler, "POST", "review", conf("keep-both", ""), owner, true, origin, 400)
	call(handler, "POST", "review", conf("keep-both", " (import-000000000000)"), owner, true, origin, 409)
	call(handler, "POST", "review", conf("keep-both", suffix), owner, true, origin, 200)
	got := call(handler, "POST", "verify", verify, owner, true, origin, 200)
	if got["verified"] != true || got["copied"] != float64(2) || got["identical"] != float64(1) {
		t.Fatal(got)
	}
	again := call(handler, "POST", "verify", verify, owner, true, origin, 200)
	if again["verified"] != true || again["copied"] != nil {
		t.Fatal(again)
	}
	call(handler, "POST", "reset", "{}", owner, true, origin, 200)
	call(handler, "POST", "verify", verify, owner, true, origin, 409)
}
