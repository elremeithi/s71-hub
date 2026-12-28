package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const workflowJSON = `{"workflow_runs":[{"head_repository":{"full_name":"elremeithi/s71-hub"},"path":".github/workflows/build.yml","head_branch":"main","event":"push","run_number":163,"status":"completed","conclusion":"success"}]}`

func TestHubBuildGate(t *testing.T) {
	for _, tc := range []struct {
		old, new string
		want     int
	}{
		{"success", "success", 163}, {"success", "failure", 0}, {"completed", "in_progress", 0}, {"main", "feature", 0}, {"push", "pull_request", 0}, {"elremeithi", "elsewhere", 0}, {"build.yml", "android.yml", 0},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("x-api-key") != "" || r.Header.Get("Authorization") != "" {
				t.Error("sent credentials to GitHub")
			}
			fmt.Fprint(w, strings.ReplaceAll(workflowJSON, tc.old, tc.new))
		}))
		n, _ := latestHubBuild(t.Context(), srv.URL)
		srv.Close()
		if n != tc.want {
			t.Fatalf("%s: got %d", tc.new, n)
		}
	}
}

func TestHubImageUpdate(t *testing.T) {
	h := testHub(t)
	self := strings.Repeat("a", 64)
	h.panic = &Panic{selfID: self}
	h.backups = &Backups{}
	var mutations, checks atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checks.Add(1)
		fmt.Fprint(w, workflowJSON)
	}))
	defer upstream.Close()
	nas := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Query     string
			Variables map[string]string
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		if strings.HasPrefix(q.Query, "mutation") {
			if q.Variables["id"] != "docker:"+self || !strings.Contains(q.Query, "updateContainer") || r.Header.Get("x-api-key") != "act" {
				t.Error("wrong action, target or key")
			}
			mutations.Add(1)
			fmt.Fprint(w, `{"data":{"docker":{"updateContainer":{"id":"replacement"}}}}`)
			return
		}
		if r.Header.Get("x-api-key") != "view" {
			t.Error("wrong read key")
		}
		fmt.Fprintf(w, `{"data":{"docker":{"containers":[
   {"id":"docker:%s","names":["/S71-Hub"],"image":"ghcr.io/elremeithi/s71-hub:1.0.1","state":"running","templatePath":"my-s71-hub.xml"},
   {"id":"docker:%s","names":["/S71-Hub"],"image":"ghcr.io/elremeithi/s71-hub:latest","state":"RUNNING","templatePath":"my-s71-hub.xml"}
  ]}}}`, strings.Repeat("b", 64), self)
	}))
	defer nas.Close()
	h.guard = &Guard{url: nas.URL, key: "view", actKey: "act"}
	if _, err := h.hubUpdateID(t.Context(), strings.Repeat("b", 64)); err == nil {
		t.Fatal("pinned image accepted")
	}
	if _, err := h.hubUpdateID(t.Context(), ""); err == nil {
		t.Fatal("unknown container accepted")
	}
	if _, err := h.hubUpdateID(t.Context(), self[:12]); err != nil {
		t.Fatal(err)
	}
	check := func(build int) {
		t.Helper()
		if err := h.checkImageUpdate(t.Context(), upstream.URL, self, build); err != nil {
			t.Fatal(err)
		}
	}
	check(162)
	if checks.Load() != 0 {
		t.Fatal("disabled by default")
	}
	if err := h.store.Update(func(s *State) error { s.ImageUpdate.On = true; return nil }); err != nil {
		t.Fatal(err)
	}
	h.backups.job = &Job{Kind: "restore"}
	check(162)
	h.backups.job = nil
	h.panic.locked.Store(true)
	check(162)
	h.panic.locked.Store(false)
	if checks.Load() != 0 {
		t.Fatal("check while locked or restoring")
	}
	check(163)
	check(164)
	if mutations.Load() != 0 {
		t.Fatal("updated current or older build")
	}
	check(162)
	restored, err := openStore(h.store.path)
	if err != nil {
		t.Fatal(err)
	}
	h.store = restored
	check(162)
	if mutations.Load() != 1 || h.store.Get().ImageUpdate.Target != 163 {
		t.Fatal("update or persisted cooldown failed")
	}
	for range 3 {
		if err := h.store.Update(func(s *State) error { s.ImageUpdate.Attempted = time.Now().UTC().Add(-time.Hour); return nil }); err != nil {
			t.Fatal(err)
		}
		check(162)
	}
	if mutations.Load() != 3 {
		t.Fatalf("attempts %d", mutations.Load())
	}
}

func TestHubUpdateSetting(t *testing.T) {
	h := testHub(t)
	var err error
	h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.unraidRoutes(mux)
	request := func(app, header bool, body string) int {
		r := httptest.NewRequest(http.MethodPut, "/api/unraid/hub-updates", strings.NewReader(body))
		if header {
			r.Header.Set("X-S71", "1")
		}
		if app {
			tok, _ := h.auth.NewAppSession(r, "phone", "clip")
			r.Header.Set("Authorization", "Bearer "+tok)
		} else {
			w := httptest.NewRecorder()
			h.auth.NewSession(w, r)
			for _, c := range w.Result().Cookies() {
				r.AddCookie(c)
			}
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec.Code
	}
	if request(true, true, `{"on":true}`) < 400 || request(false, false, `{"on":true}`) != 403 || request(false, true, "{}") != 400 {
		t.Fatal("invalid update request accepted")
	}
	if request(false, true, `{"on":false}`) != 200 {
		t.Fatal("owner could not turn updates off")
	}
}
