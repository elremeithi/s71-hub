package api

import (
	"net/http/httptest"
	"testing"
)

func TestFromHub(t *testing.T) {
	t.Setenv("S71_HUB_SECRET", "s3cret-from-the-hub")
	req := func(remote, hdr string) bool {
		r := httptest.NewRequest("GET", "/api/status", nil)
		r.RemoteAddr = remote
		if hdr != "" {
			r.Header.Set("X-S71-Hub", hdr)
		}
		return fromHub(r)
	}
	if !req("127.0.0.1:5000", "s3cret-from-the-hub") {
		t.Fatal("hub request refused")
	}
	if req("127.0.0.1:5000", "wrong-secret-xxxxxxx") || req("127.0.0.1:5000", "") {
		t.Fatal("wrong or missing secret accepted")
	}
	if req("192.168.1.5:5000", "s3cret-from-the-hub") {
		t.Fatal("secret accepted from outside the container")
	}
	t.Setenv("S71_HUB_SECRET", "")
	if req("127.0.0.1:5000", "") {
		t.Fatal("empty secret accepted")
	}
}
