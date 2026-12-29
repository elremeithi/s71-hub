package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPhonePairApprovalAndScope(t *testing.T) {
	h, _, _, browser := loginEnv(t)
	mux := http.NewServeMux()
	h.phonePairRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	other := rec.Result().Cookies()[0]
	type obj = map[string]any
	post := func(browser *http.Cookie, path, host string, body obj, want int) obj {
		t.Helper()
		w, j := loginDo(t, mux, loginCall{method: "POST", path: "/api/phone-" + path, host: host, cookie: browser, body: body})
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s got %d, want %d (%v)", path, w.Code, want, j["error"])
		}
		cookies := w.Result().Cookies()
		if path == "claim" && j["token"] != nil {
			if len(cookies) != 1 || cookies[0].Name != cookieName || !cookies[0].HttpOnly || !cookies[0].Secure {
				t.Fatal("missing protected cookie")
			}
			check := httptest.NewRequest("GET", "/api/me", nil)
			check.AddCookie(cookies[0])
			if s := h.auth.Session(check); s == nil || s.App || s.Trusted || !s.Verified.IsZero() {
				t.Fatal("unexpected browser privileges")
			}
		} else if len(cookies) != 0 {
			t.Fatal("early cookie")
		}
		return j
	}
	host := "hub.example.com"
	create := obj{"action": "start", "grants": []string{"sms", "settings"}}
	post(browser, "pair", "", create, 403)
	post(browser, "pair", host, obj{"action": "start", "grants": []string{"admin"}}, 400)
	start := func() (string, *phonePair) {
		t.Helper()
		j := post(browser, "pair", host, create, 200)
		id, _ := j["id"].(string)
		if id == "" || !strings.Contains(j["qr"].(string), "<svg") {
			t.Fatalf("missing QR, verification %v", j["verify"])
		}
		return id, h.pairing.pending[id]
	}
	id, p := start()
	approval := obj{"action": "approve", "id": id}
	post(browser, "pair", host, approval, 409)
	claim := obj{"id": id, "invite": p.invite, "device": "Pixel"}
	post(nil, "claim", "other.example", claim, 410)
	post(nil, "claim", host, obj{"id": id, "invite": "bad", "device": "Pixel"}, 403)
	first := post(nil, "claim", host, claim, 200)
	if first["token"] != nil || first["match"] != p.match || p.ticket == "" {
		t.Fatal("unexpected first scan")
	}
	post(nil, "claim", host, claim, 403)
	poll := obj{"id": id, "ticket": first["ticket"]}
	if post(nil, "claim", host, poll, 200)["waiting"] != true {
		t.Fatal("did not wait")
	}
	post(other, "pair", host, approval, 410)
	post(browser, "pair", host, approval, 200)
	post(browser, "pair", host, approval, 409)
	post(nil, "claim", host, obj{"id": id, "ticket": "bad"}, 403)
	out := post(nil, "claim", host, poll, 200)
	post(nil, "claim", host, poll, 410)
	token := out["token"].(string)
	check := func(token, method, path string, want bool) {
		t.Helper()
		r := httptest.NewRequest(method, "https://"+host+path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		if got := h.auth.Session(r) != nil; got != want {
			t.Errorf("%s %s allowed %v, want %v", method, path, got, want)
		}
	}
	check(token, "POST", "/api/sms/sync", true)
	check(token, "POST", "/api/phone-sync", true)
	check(token, "POST", "/api/phone-pair", false)
	check(token, "GET", "/api/clip", false)
	check(token, "POST", "/api/timeline/points", false)
	check(token, "GET", "/api/phoneapps", false)
	check(token, "GET", "/api/backups", false)
	check(token, "POST", "/api/pieces/start", false)
	check(token, "GET", "/app/shelf/api/ls", false)
	h.apps.Get("shelf").def.on.Store(true)
	local := post(browser, "pair", host, obj{"action": "local", "device": "Test phone", "grants": []string{"folders"}}, 200)
	folder := local["folders"].(string)
	check(folder, "GET", "/app/shelf/api/ls", true)
	check(folder, "PUT", "/app/shelf/api/sync/upload", true)
	check(folder, "GET", "/app/shelf/files/test%20file.txt", true)
	check(folder, "GET", "/app/shelf/files/../api/ls", false)
	check(folder, "GET", "/app/shelf/api/admin", false)
	check(folder, "GET", "/app/other/api/ls", false)
	check(folder, "POST", "/api/sms/sync", false)
	check(strings.TrimPrefix(folder, "rpf."), "POST", "/api/app/logout", false)
	check(local["token"].(string), "GET", "/app/shelf/api/ls", false)
	id, p = start()
	p.until = time.Now().Add(-time.Second)
	post(nil, "claim", host, obj{"id": id, "invite": p.invite, "device": "Pixel"}, 410)
	id, p = start()
	post(browser, "pair", host, obj{"action": "cancel", "id": id}, 200)
	post(nil, "claim", host, obj{"id": id, "invite": p.invite, "device": "Pixel"}, 410)
	id, p = start()
	post(nil, "claim", host, obj{"id": id, "invite": p.invite, "device": "Pixel"}, 200)
	post(browser, "pair", host, obj{"action": "approve", "id": id}, 200)
	h.auth.Revoke(p.session)
	post(nil, "claim", host, obj{"id": id, "ticket": p.ticket}, 403)
}

func TestPhonePairUnverifiedBrowser(t *testing.T) {
	h, _, _, _ := loginEnv(t)
	mux := http.NewServeMux()
	h.phonePairRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSessionVia(rec, httptest.NewRequest("POST", "/api/login", nil), "device")
	for _, action := range []string{"start", "local"} {
		w, out := loginDo(t, mux, loginCall{method: "POST", path: "/api/phone-pair", host: "hub.example.com", cookie: rec.Result().Cookies()[0], body: map[string]any{"action": action, "device": "Pixel", "grants": []string{"sms"}}})
		if w.Code != 200 || out["verify"] == nil || out["token"] != nil || out["qr"] != nil {
			t.Fatalf("unverified browser %s got %d", action, w.Code)
		}
	}
}

func TestPhonePairFamily(t *testing.T) {
	h, mux, owner := pplEnv(t)
	c := pplCase{t, mux}
	_, key := c.invite(owner, "sara")
	member := c.join(key, pplPass)
	post := func(cookie *http.Cookie, path string, body map[string]any, want int) map[string]any {
		t.Helper()
		w, data := loginDo(t, mux, loginCall{method: "POST", path: "/api/phone-" + path, host: "hub.example.com", cookie: cookie, body: body})
		if w.Code != want {
			t.Fatalf("%s %d wanted %d %v", path, w.Code, want, data["error"])
		}
		return data
	}
	options := post(member, "pair", map[string]any{"action": "options"}, 200)
	if options["user"] != "sara" {
		t.Fatal("wrong account")
	}
	for _, grant := range options["grants"].([]any) {
		if grant == "sms" || grant == "apps" || grant == "privacy" {
			t.Fatalf("owner service shown: %v", grant)
		}
	}
	start := map[string]any{"action": "start", "code": pplPass, "grants": []string{"sms"}}
	post(member, "pair", start, 400)
	start["grants"] = []string{"settings"}
	id := post(member, "pair", start, 200)["id"].(string)
	p := h.pairing.pending[id]
	scan := post(nil, "claim", map[string]any{"id": id, "invite": p.invite, "device": "Phone"}, 200)
	allow := map[string]any{"action": "approve", "id": id}
	post(owner, "pair", allow, 410)
	post(member, "pair", allow, 200)
	out := post(nil, "claim", map[string]any{"id": id, "ticket": scan["ticket"]}, 200)
	if out["user"] != "sara" {
		t.Fatal("wrong paired account")
	}
	r := httptest.NewRequest("POST", "/api/phone-sync", nil)
	r.Header.Set("Authorization", "Bearer "+out["token"].(string))
	if h.auth.Session(r) != nil || h.people.byUser("sara").auth.Session(r) == nil {
		t.Fatal("paired account leaked")
	}
}
