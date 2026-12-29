package main

import (
	"net/http/httptest"
	"testing"
)

func TestWindowsFolderLogin(t *testing.T) {
	h, mux, _ := pplEnv(t)
	h.apps.Get("shelf").def.on.Store(true)
	in := map[string]any{"user": h.cfg.User, "password": h.cfg.Password, "device": "Windows test", "kind": "windows", "folders": true}
	w, out := loginDo(t, mux, loginCall{method: "POST", path: "/api/app/login", host: "hub.example.com", body: in})
	if w.Code != 200 || out["folders"] == nil {
		t.Fatalf("login %d %v", w.Code, out["error"])
	}
	check := func(tok, route string, want bool) {
		t.Helper()
		req := httptest.NewRequest("GET", route, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		s := h.auth.Session(req)
		if (s != nil) != want || (s != nil && s.Kind != "windows") {
			t.Fatalf("%s access expected %t", route, want)
		}
	}
	token, folder := out["token"].(string), out["folders"].(string)
	check(token, "/api/clip/stream", true)
	check(token, "/app/shelf/api/sync/tree", false)
	check(folder, "/app/shelf/api/sync/tree", true)
	check(folder, "/api/clip/stream", false)
	check(token, "/api/phoneapps", false)
	h.auth.Revoke(out["id"].(string))
	check(folder, "/app/shelf/api/sync/tree", false)
}
