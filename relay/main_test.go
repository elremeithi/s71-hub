package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRelay(t *testing.T) {
	s := newRelay("0123456789abcdef0123456789abcdef")
	srv := httptest.NewServer(s.routes())
	defer srv.Close()

	send := func(body string) (int, string) {
		r, err := http.Post(srv.URL+"/v1/send", "application/json", bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		return r.StatusCode, string(b)
	}
	hub := func(method, path, token, body string) (int, []byte) {
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+token)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		return r.StatusCode, b
	}

	if c, _ := send(`{"k":"x"}`); c != 503 {
		t.Fatalf("no hub yet: %d", c)
	}
	if c, _ := hub("GET", "/v1/hub/next", "wrong", ""); c != 401 {
		t.Fatalf("wrong token: %d", c)
	}

	// the hub waits; a phone sends; the hub gets it and answers
	got := make(chan []map[string]json.RawMessage, 1)
	go func() {
		_, b := hub("GET", "/v1/hub/next", s.token, "")
		var out []map[string]json.RawMessage
		_ = json.Unmarshal(b, &out)
		got <- out
	}()
	for i := 0; i < 100; i++ {
		s.mu.Lock()
		ok := s.connected()
		s.mu.Unlock()
		if ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	done := make(chan string, 1)
	go func() { c, b := send(`{"k":"phone","c":"sealed"}`); done <- string(rune('0'+c/100)) + b }()
	jobs := <-got
	if len(jobs) != 1 || string(jobs[0]["body"]) != `{"k":"phone","c":"sealed"}` {
		t.Fatalf("the hub got %s", jobs)
	}
	var id string
	_ = json.Unmarshal(jobs[0]["id"], &id)
	if c, _ := hub("POST", "/v1/hub/reply/"+id, s.token, `{"c":"answer"}`); c != 200 {
		t.Fatalf("reply: %d", c)
	}
	if r := <-done; r != `2{"c":"answer"}` {
		t.Fatalf("the phone got %q", r)
	}
	if c, _ := hub("POST", "/v1/hub/reply/"+id, s.token, `{}`); c != 404 {
		t.Fatalf("an answer counts once: %d", c)
	}
	if c, _ := send(`not json`); c != 400 {
		t.Fatalf("garbage: %d", c)
	}
}

func TestRelayHubGone(t *testing.T) {
	s := newRelay("0123456789abcdef0123456789abcdef")
	now := time.Now()
	s.now = func() time.Time { return now }
	s.lastPoll = now
	if !s.connected() {
		t.Fatal("just polled")
	}
	now = now.Add(2 * time.Minute)
	if s.connected() {
		t.Fatal("gone after 90 s")
	}
}

func TestRelayRate(t *testing.T) {
	s := newRelay("0123456789abcdef0123456789abcdef")
	for i := 0; i < sendsPerIP; i++ {
		if !s.allow("1.2.3.4") {
			t.Fatal("within the limit")
		}
	}
	if s.allow("1.2.3.4") || !s.allow("5.6.7.8") {
		t.Fatal("per address")
	}
	_ = httptest.NewRecorder
}
