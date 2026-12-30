package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
)

// The local test host exposes only the preset fixture. Never use the browser
// with real account data, external endpoints or actual service integrations.
func TestMenuModeBrowser(t *testing.T) {
	if os.Getenv("RUN_MODE_BROWSER") != "1" {
		t.Skip("requires Playwright")
	}
	h, mux, owner := pplEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/menu-mode", "/api/services/office", "/api/pihole/dynamic":
			r.AddCookie(owner)
			mux.ServeHTTP(w, r)
		case "/fixture":
			writeJSON(w, 200, map[string]any{"user": "owner", "menuMode": h.modeView(), "services": h.services(), "menu": h.menu(), "apps": []string{}, "dialdeck": map[string]bool{"enabled": false}, "clip": map[string]bool{}, "pihole": map[string]bool{"enabled": true}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cmd := exec.Command("python3", "tests/combined_modes.py", srv.URL)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%s %v", b, e)
	} else {
		t.Log(string(b))
	}
}
