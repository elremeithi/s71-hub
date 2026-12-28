package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSMSSync(t *testing.T) {
	e, owner, phone := plEnv(t)
	e.h.smsRoutes(e.mux)
	m := smsMessage{"p1", "Phone", "Bank", 123, false, "hello https://example.org"}
	b := smsBatch{smsVersion, []smsMessage{m, m}}
	check := func(user *Session, method, path string, body any, want int) map[string]any {
		t.Helper()
		code, out, w := e.call(user, method, "/api/sms"+path, body)
		if code != want {
			t.Fatalf("%s %s: %d %s", method, path, code, w.Body)
		}
		return out
	}
	check(nil, "GET", "", nil, 401)
	check(phone, "GET", "", nil, 403)
	check(phone, "GET", "/backup", nil, 403)
	check(phone, "POST", "/restore", b, 403)
	check(owner, "POST", "/sync", b, 403)
	check(owner, "POST", "/restore", `{"format":"raidpilot-sms-v1","messages":[{"phone":"p1","address":"Bank","date":123,"sent":false}]}`, 400)
	check(owner, "POST", "/restore", `{"format":"raidpilot-sms-v1","messages":[]} trailing`, 400)
	win, _ := e.h.auth.NewAppSession(httptest.NewRequest("POST", "/", nil), "PC", "windows")
	check(&Session{App: true, ID: win}, "POST", "/sync", b, 403)
	if check(phone, "POST", "/sync", b, 200)["added"] != float64(1) {
		t.Fatal("dedup")
	}
	backup := check(owner, "GET", "/backup", nil, 200)
	if check(owner, "POST", "/restore", backup, 200)["added"] != float64(0) {
		t.Fatal("restore duplicate")
	}
	m.Phone = "p2"
	check(owner, "POST", "/restore", smsBatch{smsVersion, []smsMessage{m, {}}}, 400)
	if check(owner, "GET", "", nil, 200)["total"] != float64(1) {
		t.Fatal("partial restore")
	}
	done := make(chan int, 1)
	go func() {
		code, out, _ := e.call(owner, "GET", "/api/sms?after=1&wait=1", nil)
		if out["total"] != float64(2) {
			code = 0
		}
		done <- code
	}()
	time.Sleep(30 * time.Millisecond)
	check(phone, "POST", "/sync", smsBatch{smsVersion, []smsMessage{m}}, 200)
	select {
	case code := <-done:
		if code != 200 {
			t.Fatal(code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no live update")
	}
	e.mux = http.NewServeMux()
	e.h.smsRoutes(e.mux)
	if check(owner, "GET", "", nil, 200)["total"] != float64(2) {
		t.Fatal("restart")
	}
	t.Setenv("ENABLE_SMS", "false")
	check(owner, "GET", "", nil, 403)
	check(phone, "POST", "/sync", b, 403)
}
