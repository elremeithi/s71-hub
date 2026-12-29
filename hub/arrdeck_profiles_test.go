package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestArrDeckProfiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "servers.json")
	mux := arrDeckMux(newArrDeckAt(path), "fixture")
	call := func(method, p string, body any, code int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/arrdeck/"+p, strings.NewReader(string(mustJSON(body))))
		r.Header.Set("X-S71-Hub", "fixture")
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code || strings.Contains(w.Body.String(), "fixture-key") {
			t.Fatalf("%s %s status %d or leaked credential", method, p, w.Code)
		}
		return w.Body.String()
	}
	var profiles []ArrServer
	services := map[string]string{"radarr": "api/v3", "sonarr": "api/v3", "prowlarr": "api/v1", "bazarr": "api"}
	for _, name := range []string{"one", "two"} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
			if len(parts) != 2 || r.Header.Get("X-Api-Key") != "fixture-key-"+name+parts[0] || !strings.HasPrefix(parts[1], services[parts[0]]+"/") {
				t.Error("wrong profile, API path or key")
				w.WriteHeader(401)
				return
			}
			if parts[0] == "bazarr" && parts[1] == "api/system/status" {
				w.Write([]byte(`{"data":{"bazarr_version":"1.5"}}`))
				return
			}
			if r.Method == "PATCH" {
				if parts[1] != "api/movies" {
					t.Error("incorrect subtitle action")
				}
				w.WriteHeader(204)
				return
			}
			writeJSON(w, 200, map[string]string{"appName": name, "version": "1"})
		}))
		defer upstream.Close()
		s := ArrServer{Name: "Same name"}
		for svc := range services {
			s.set(svc, &ArrConn{URL: upstream.URL + "/" + svc, Key: "fixture-key-" + name + svc})
		}
		profiles = append(profiles, s)
	}
	var list struct{ Servers []ArrServer }
	if json.Unmarshal([]byte(call("PUT", "servers", profiles, 200)), &list) != nil || len(list.Servers) != 2 || list.Servers[0].ID == list.Servers[1].ID {
		t.Fatal("profile IDs")
	}
	profiles = list.Servers
	call("PUT", "servers", profiles, 200)
	mux = arrDeckMux(newArrDeckAt(path), "fixture")
	for i, s := range profiles {
		for svc, root := range services {
			res := call("POST", "test", map[string]any{"server": s.ID, "svc": svc, "conn": s.get(svc)}, 200)
			if !strings.Contains(res, `"ok":true`) {
				t.Fatal(svc, res)
			}
			if !strings.Contains(call("GET", "s/"+s.ID+"/"+svc+"/"+root+"/test", nil, 200), []string{"one", "two"}[i]) {
				t.Fatal("wrong endpoint")
			}
		}
		call("PATCH", "s/"+s.ID+"/bazarr/api/movies", map[string]any{"action": "search-missing", "radarrid": 1}, 204)
	}
	call("GET", "s/bogus/bazarr/api/movies/wanted", nil, 404)
	call("PUT", "servers", []ArrServer{profiles[0], profiles[0]}, 400)
	profiles[0].Bazarr.URL = profiles[1].Bazarr.URL
	call("PUT", "servers", profiles, 400)
	call("PUT", "servers", profiles[1:], 200)
	call("GET", "s/"+profiles[0].ID+"/radarr/api/v3/test", nil, 404)
}
