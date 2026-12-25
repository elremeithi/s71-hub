package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeEngine answers like llama.cpp's server: each request gets the next scripted reply,
// streamed. A reply is either text or a tool call "name {json args}".
type fakeEngine struct {
	mu      sync.Mutex
	replies []string
	got     []map[string]any
	delay   time.Duration // between words, for replies that take a while
}

func (f *fakeEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/models" {
		_, _ = w.Write([]byte(`{"data":[]}`))
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.mu.Lock()
	f.got = append(f.got, body)
	rep := "(no more replies)"
	if len(f.replies) > 0 {
		rep, f.replies = f.replies[0], f.replies[1:]
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(v any) { b, _ := json.Marshal(v); fmt.Fprintf(w, "data: %s\n\n", b) }
	if name, args, ok := strings.Cut(rep, " {"); ok && !strings.Contains(name, " ") {
		args = "{" + args
		send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "call1", "function": map[string]any{"name": name, "arguments": ""}}}}}}})
		half := len(args) / 2 // arguments arrive in pieces
		for _, p := range []string{args[:half], args[half:]} {
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "function": map[string]any{"arguments": p}}}}}}})
		}
	} else {
		for _, wd := range strings.SplitAfter(rep, " ") {
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": wd}}}})
			if f.delay > 0 {
				w.(http.Flusher).Flush()
				time.Sleep(f.delay)
			}
		}
		send(map[string]any{"choices": []any{}, "timings": map[string]any{"prompt_per_second": 120.5, "predicted_per_second": 17.2, "predicted_n": 20}})
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func (f *fakeEngine) add(r ...string) {
	f.mu.Lock()
	f.replies = append(f.replies, r...)
	f.mu.Unlock()
}

type aiUnraid struct {
	mu   sync.Mutex
	muts []string
}

func (u *aiUnraid) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Query     string
		Variables map[string]any
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	q := in.Query
	switch {
	case strings.Contains(q, "setState"):
		u.mu.Lock()
		u.muts = append(u.muts, fmt.Sprintf("array %v", in.Variables["s"]))
		u.mu.Unlock()
		_, _ = w.Write([]byte(`{"data":{"array":{"setState":{"state":"STOPPED"}}}}`))
	case strings.Contains(q, "mutation") && strings.Contains(q, "docker"):
		u.mu.Lock()
		u.muts = append(u.muts, fmt.Sprintf("docker %s", in.Variables["id"]))
		u.mu.Unlock()
		_, _ = w.Write([]byte(`{"data":{"docker":{"restart":{"state":"RUNNING","status":"Up"}}}}`))
	case strings.Contains(q, "containers"):
		_, _ = w.Write([]byte(`{"data":{"docker":{"containers":[{"id":"c:1","names":["/plex"],"state":"RUNNING","status":"Up 2 days"},{"id":"c:2","names":["/sonarr"],"state":"EXITED","status":"Exited (1)","isUpdateAvailable":true}]}}}`))
	case strings.Contains(q, "parityCheckStatus"):
		_, _ = w.Write([]byte(`{"data":{"array":{"state":"STARTED","capacity":{"kilobytes":{"free":"1000","used":"3000","total":"4000"}},
			"parityCheckStatus":{"status":"COMPLETED","running":false,"paused":false,"errors":0},
			"parities":[{"name":"parity","status":"DISK_OK","temp":34,"numErrors":"0","isSpinning":true}],
			"disks":[{"name":"disk1","status":"DISK_OK","temp":36,"numErrors":"12","isSpinning":true,"fsSize":"1000","fsFree":"250"}],"caches":[]},
			"metrics":{"cpu":{"percentTotal":7.5},"memory":{"percentTotal":58}}}}`))
	default:
		_, _ = w.Write([]byte(`{"errors":[{"message":"unexpected query"}]}`))
	}
}

type aiEnv struct {
	h      *Hub
	srv    *httptest.Server
	eng    *fakeEngine
	unraid *aiUnraid
	cookie *http.Cookie
}

func newAIEnv(t testing.TB) *aiEnv {
	t.Helper()
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.sampler = newSampler()
	fe, fu := &fakeEngine{}, &aiUnraid{}
	es, us := httptest.NewServer(fe), httptest.NewServer(fu)
	t.Cleanup(es.Close)
	t.Cleanup(us.Close)
	h.guard.url, h.guard.key = us.URL, "test-key"
	h.ai = newAssistant(h, h.cfg.ConfigDir)
	h.ai.modelOnly = true
	_ = h.store.Update(func(s *State) error {
		s.AI = AIState{On: true, Engine: "external", URL: es.URL, ExtModel: "test"}
		return nil
	})
	mux := http.NewServeMux()
	h.ai.routes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest(http.MethodPost, "/api/login", nil))
	var ck *http.Cookie
	for _, c := range rec.Result().Cookies() {
		ck = c
	}
	if ck == nil {
		t.Fatal("no session cookie")
	}
	return &aiEnv{h: h, srv: srv, eng: fe, unraid: fu, cookie: ck}
}

// post sends a request and collects the streamed events.
func (e *aiEnv) post(t *testing.T, path string, body any) (int, []map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+path, strings.NewReader(string(b)))
	req.Header.Set("X-S71", "1")
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(e.cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var evs []map[string]any
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		var j map[string]any
		_ = json.NewDecoder(res.Body).Decode(&j)
		return res.StatusCode, []map[string]any{j}
	}
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		if l := sc.Text(); strings.HasPrefix(l, "data: ") {
			var ev map[string]any
			_ = json.Unmarshal([]byte(l[6:]), &ev)
			evs = append(evs, ev)
		}
	}
	return res.StatusCode, evs
}

func evText(evs []map[string]any) string {
	var b strings.Builder
	for _, e := range evs {
		if e["t"] == "text" {
			b.WriteString(e["v"].(string))
		}
	}
	return b.String()
}

func evOf(evs []map[string]any, t string) []map[string]any {
	var out []map[string]any
	for _, e := range evs {
		if e["t"] == t {
			out = append(out, e)
		}
	}
	return out
}

func TestAssistantLooksUpAndAnswers(t *testing.T) {
	e := newAIEnv(t)
	e.eng.add(`server_status {}`, "The array is started and disk1 has **12 errors**.")
	sent := time.Now().UnixMilli() - 500
	code, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "How is the server?", "sent": sent})
	if code != 200 {
		t.Fatalf("HTTP %d %v", code, evs)
	}
	tools := evOf(evs, "tool")
	if len(tools) != 2 || tools[1]["v"].(map[string]any)["status"] != "done" {
		t.Fatalf("want a running then done look-up, got %v", tools)
	}
	if got := evText(evs); !strings.Contains(got, "12 errors") {
		t.Fatalf("answer: %q", got)
	}
	// the look-up's result went to the model, and the instructions stay first and unchanged
	e.eng.mu.Lock()
	second := e.eng.got[1]
	e.eng.mu.Unlock()
	msgs := second["messages"].([]any)
	if msgs[0].(map[string]any)["content"] != e.h.aiSystem() {
		t.Fatal("the instructions must come first, unchanged (prompt cache)")
	}
	res := msgs[len(msgs)-1].(map[string]any)
	if res["role"] != "tool" || !strings.Contains(res["content"].(string), "disk disk1: DISK_OK, 36°C, 12 ERRORS, 75% full") {
		t.Fatalf("tool result: %v", res)
	}
	if second["chat_template_kwargs"].(map[string]any)["enable_thinking"] != false {
		t.Fatal("thinking should be off")
	}
	if len(evOf(evs, "speed")) != 1 {
		t.Fatal("want the measured speed")
	}
	u, at := evOf(evs, "user"), evOf(evs, "at")
	if len(u) != 1 || int64(u[0]["sent"].(float64)) != sent || len(at) != 1 || at[0]["v"].(float64) < u[0]["got"].(float64) {
		t.Fatalf("times: %v %v", u, at)
	}
}

func TestAssistantActionNeedsApproval(t *testing.T) {
	e := newAIEnv(t)
	e.eng.add(`container {"name":"PLEX","action":"restart"}`)
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "restart plex"})
	ap := evOf(evs, "approve")
	if len(ap) != 1 {
		t.Fatalf("want an approval card, got %v", evs)
	}
	v := ap[0]["v"].(map[string]any)
	if v["label"] != "Restart the Docker container plex" || ap[0]["needCode"] != false {
		t.Fatalf("card: %v", ap[0])
	}
	if len(e.unraid.muts) != 0 {
		t.Fatal("nothing may run before approval")
	}
	chat := evOf(evs, "chat")[0]["v"].(string)
	// a stale or wrong id is refused
	if code, _ := e.post(t, "/api/ai/approve", map[string]any{"chat": chat, "id": "other", "ok": true}); code != 409 {
		t.Fatalf("wrong id: HTTP %d", code)
	}
	e.eng.add("Plex has been restarted.")
	_, evs = e.post(t, "/api/ai/approve", map[string]any{"chat": chat, "id": v["id"], "ok": true})
	if len(e.unraid.muts) != 1 || e.unraid.muts[0] != "docker c:1" {
		t.Fatalf("mutations: %v", e.unraid.muts)
	}
	if !strings.Contains(evText(evs), "restarted") {
		t.Fatalf("answer: %v", evs)
	}
	// approving twice does nothing
	if code, _ := e.post(t, "/api/ai/approve", map[string]any{"chat": chat, "id": v["id"], "ok": true}); code != 409 {
		t.Fatal("an action runs once")
	}
	found := false
	for _, le := range L.Find(LogQuery{Srcs: []string{"assistant"}, Limit: 50}) {
		if strings.Contains(le.Msg, "approved by") && strings.Contains(le.Msg, "plex") {
			found = true
		}
	}
	if !found {
		t.Fatal("the approval should be in the log")
	}
}

func TestAssistantDangerousNeedsPassword(t *testing.T) {
	e := newAIEnv(t)
	e.eng.add(`array {"action":"stop"}`)
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "stop the array"})
	ap := evOf(evs, "approve")
	if len(ap) != 1 || ap[0]["needCode"] != true {
		t.Fatalf("want a card that needs the password, got %v", evs)
	}
	chat, id := evOf(evs, "chat")[0]["v"], ap[0]["v"].(map[string]any)["id"]
	if code, _ := e.post(t, "/api/ai/approve", map[string]any{"chat": chat, "id": id, "ok": true}); code != 403 {
		t.Fatalf("no password: HTTP %d", code)
	}
	if code, _ := e.post(t, "/api/ai/approve", map[string]any{"chat": chat, "id": id, "ok": true, "code": "wrong"}); code != 403 {
		t.Fatal("wrong password must be refused")
	}
	if len(e.unraid.muts) != 0 {
		t.Fatal("the array must not stop")
	}
	e.eng.add("The array is stopped.")
	if code, _ := e.post(t, "/api/ai/approve", map[string]any{"chat": chat, "id": id, "ok": true, "code": "testpass123"}); code != 200 {
		t.Fatalf("right password: HTTP %d", code)
	}
	if len(e.unraid.muts) != 1 || e.unraid.muts[0] != "array STOP" {
		t.Fatalf("mutations: %v", e.unraid.muts)
	}
}

func TestAssistantDeclineAndOff(t *testing.T) {
	e := newAIEnv(t)
	e.eng.add(`container {"name":"sonarr","action":"start"}`)
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "start sonarr"})
	chat, id := evOf(evs, "chat")[0]["v"], evOf(evs, "approve")[0]["v"].(map[string]any)["id"]
	_, evs = e.post(t, "/api/ai/approve", map[string]any{"chat": chat, "id": id, "ok": false})
	if len(e.unraid.muts) != 0 || evText(evs) != "OK, I left it as it is." {
		t.Fatalf("declined: %v %v", e.unraid.muts, evs)
	}
	// an action set to off is not offered to the model at all, and a call to it is refused
	_ = e.h.store.Update(func(s *State) error { s.AI.Levels = map[string]string{"array": "off"}; return nil })
	e.eng.add(`array {"action":"stop"}`, "I can't do that.")
	_, evs = e.post(t, "/api/ai/chat", map[string]any{"chat": chat, "text": "stop the array"})
	if len(evOf(evs, "approve")) != 0 || len(e.unraid.muts) != 0 {
		t.Fatal("an action that is off must never run")
	}
	e.eng.mu.Lock()
	last := e.eng.got[len(e.eng.got)-1]
	e.eng.mu.Unlock()
	for _, tl := range last["tools"].([]any) {
		if tl.(map[string]any)["function"].(map[string]any)["name"] == "array" {
			t.Fatal("array should not be offered")
		}
	}
	// the setup page cannot lower a protected action below its minimum
	_ = e.h.store.Update(func(s *State) error { s.AI.Levels = map[string]string{"array": "auto"}; return nil })
	for _, tl := range e.h.aiTools() {
		if tl.Name == "array" && e.h.ai.level(tl) != "code" {
			t.Fatalf("array level %s", e.h.ai.level(tl))
		}
	}
	// the conversation is kept
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/api/ai/chats/"+chat.(string), nil)
	req.AddCookie(e.cookie)
	res, _ := http.DefaultClient.Do(req)
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(b), `"status":"declined"`) || !strings.Contains(string(b), "start sonarr") {
		t.Fatalf("saved conversation: %s", b)
	}
}

func TestAssistantBadToolCalls(t *testing.T) {
	e := newAIEnv(t)
	e.eng.add(`container {"name":"pl`, `container {"name":"nothing","action":"stop"}`, `no_such_tool {}`, "Sorry.")
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "do things with nothing"})
	if len(evOf(evs, "approve")) != 0 || len(e.unraid.muts) != 0 {
		t.Fatal("bad calls must not run")
	}
	e.eng.mu.Lock()
	defer e.eng.mu.Unlock()
	var results []string
	for _, m := range e.eng.got[len(e.eng.got)-1]["messages"].([]any) {
		if mm := m.(map[string]any); mm["role"] == "tool" {
			results = append(results, mm["content"].(string))
		}
	}
	if len(results) != 3 || !strings.Contains(results[0], "not valid JSON") || !strings.Contains(results[1], "They are: plex, sonarr") || !strings.Contains(results[2], "no tool") {
		t.Fatalf("results: %q", results)
	}
}

func TestLocalOnly(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:11434", "http://192.168.1.10:11434", "http://10.0.0.5", "http://[::1]:8080", "http://localhost:1"} {
		if err := localOnly(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"http://8.8.8.8", "https://1.1.1.1/v1", "ftp://192.168.1.1", "not a url"} {
		if localOnly(u) == nil {
			t.Errorf("%s should be refused", u)
		}
	}
}

func TestAINamed(t *testing.T) {
	for _, c := range []struct {
		target, said string
		ok           bool
	}{
		{"plex", "Restart Plex please", true},
		{"fastdav", "restart plex", false},
		{"Home Assistant", "reboot the homeassistant vm", true},
		{"Home Assistant", "reboot the home assistant vm", true},
		{"light.kitchen_ceiling", "turn off the kitchen lights", true},
		{"light.kitchen_ceiling", "turn off the light", false},
		{"S71-Hub", "restart s71 hub", true},
	} {
		if got := aiNamed(c.target, c.said); got != c.ok {
			t.Errorf("aiNamed(%q, %q) = %v", c.target, c.said, got)
		}
	}
}

func TestAssistantWrongTarget(t *testing.T) {
	e := newAIEnv(t)
	e.eng.add(`container {"name":"sonarr","action":"restart"}`, `container {"name":"plex","action":"restart"}`)
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "restart plex"})
	ap := evOf(evs, "approve")
	if len(ap) != 1 || ap[0]["v"].(map[string]any)["label"] != "Restart the Docker container plex" {
		t.Fatalf("the target the user did not name must be refused first: %v", evs)
	}
}

func TestAssistantRedirectsToWhatTheUserNamed(t *testing.T) {
	e := newAIEnv(t)
	// the model picks a hub app when the user asked for a container
	e.eng.add(`restart_app {"app":"fastdav"}`)
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "Restart plex", "sent": 1})
	ap := evOf(evs, "approve")
	if len(ap) != 1 || ap[0]["v"].(map[string]any)["label"] != "Restart the Docker container plex" {
		t.Fatalf("want the container the user named: %v", evs)
	}
	u := evOf(evs, "user")
	if len(u) != 1 || u[0]["sent"].(float64) != 0 || u[0]["got"].(float64) == 0 {
		t.Fatalf("times: %v (an unbelievable browser clock is dropped)", u)
	}
	e.eng.mu.Lock()
	msgs := e.eng.got[0]["messages"].([]any)
	e.eng.mu.Unlock()
	if _, ok := msgs[len(msgs)-1].(map[string]any)["got"]; ok {
		t.Fatal("times must not reach the model")
	}
}

func TestThinkFilter(t *testing.T) {
	var f thinkFilter
	out := ""
	for _, p := range []string{"<thi", "nk>\nlet me see", " more</th", "ink>\n\nHello", " there"} {
		out += f.feed(p)
	}
	if out != "Hello there" {
		t.Fatalf("%q", out)
	}
	var g thinkFilter
	if s := g.feed("Hi") + g.feed(" <b>"); s != "Hi <b>" {
		t.Fatalf("%q", s)
	}
}

// Leaving the page (the request ends) doesn't stop the reply: it's finished and kept, and the
// page opened again sees it going on.
func TestAssistantReplyOutlivesThePage(t *testing.T) {
	e := newAIEnv(t)
	e.eng.delay = 120 * time.Millisecond
	e.eng.add("one two three four five six seven eight")
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, e.srv.URL+"/api/ai/chat", strings.NewReader(`{"text":"count"}`))
	req.Header.Set("X-S71", "1")
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(e.cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(res.Body)
	chat := ""
	for sc.Scan() && chat == "" {
		if l := sc.Text(); strings.HasPrefix(l, "data: ") {
			var ev map[string]any
			_ = json.Unmarshal([]byte(l[6:]), &ev)
			if ev["t"] == "chat" {
				chat = ev["v"].(string)
			}
		}
	}
	cancel() // the page is left
	res.Body.Close()
	get := func() map[string]any {
		r, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/api/ai/chats/"+chat, nil)
		r.AddCookie(e.cookie)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var v map[string]any
		_ = json.NewDecoder(res.Body).Decode(&v)
		return v
	}
	time.Sleep(300 * time.Millisecond)
	if v := get(); v["running"] != true {
		t.Fatalf("still answering after the page was left: %v", v)
	}
	for i := 0; i < 50; i++ {
		v := get()
		if v["running"] != true {
			b, _ := json.Marshal(v["items"])
			if !strings.Contains(string(b), "one two three four five six seven eight") {
				t.Fatalf("the whole reply is kept: %s", b)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the reply never finished")
}

// The default, "At your first message": nothing loads when the hub starts; the first message wakes it.
func TestAssistantLoadsAtFirstMessage(t *testing.T) {
	e := newAIEnv(t)
	eng := e.h.ai.eng
	_ = os.MkdirAll(eng.dir, 0o755)
	_ = os.WriteFile(filepath.Join(eng.dir, "m.gguf"), []byte("x"), 0o644)
	_ = e.h.store.Update(func(s *State) error {
		s.AI = AIState{On: true, Engine: "builtin", Model: "m.gguf"}
		return nil
	})
	eng.Apply()
	defer eng.Stop()
	if st := eng.Status(context.Background()); st.State != "standby" {
		t.Fatalf("not loaded at start: %+v", st)
	}
	if _, _, err := eng.endpoint(); !errors.Is(err, errNotLoaded) {
		t.Fatalf("endpoint: %v", err)
	}
	eng.mu.Lock()
	eng.used = true // what the first message does
	eng.mu.Unlock()
	eng.Apply()
	if eng.isLazy() || eng.running == "" {
		t.Fatal("after the first message it runs, and stays")
	}
	_ = e.h.store.Update(func(s *State) error { s.AI.Start = "hub"; return nil })
	if eng.Apply(); eng.isLazy() {
		t.Fatal("when the hub starts: never lazy")
	}
}

// The Stop button frees the model's memory; it loads again at the next message, even when it
// is set to load when the hub starts.
func TestAssistantUnload(t *testing.T) {
	e := newAIEnv(t)
	eng := e.h.ai.eng
	_ = os.MkdirAll(eng.dir, 0o755)
	_ = os.WriteFile(filepath.Join(eng.dir, "m.gguf"), []byte("x"), 0o644)
	_ = e.h.store.Update(func(s *State) error {
		s.AI = AIState{On: true, Engine: "builtin", Model: "m.gguf", Start: "hub"}
		return nil
	})
	eng.Apply()
	defer eng.Stop()
	if eng.isLazy() || eng.running == "" {
		t.Fatal("loads when the hub starts")
	}
	eng.Unload()
	if !eng.isLazy() || eng.running != "" {
		t.Fatal("after Stop it is unloaded and waits")
	}
	if st := eng.Status(context.Background()); st.State != "standby" {
		t.Fatalf("status after Stop: %+v", st)
	}
	eng.mu.Lock()
	eng.used = true // the next message
	eng.mu.Unlock()
	if eng.Apply(); eng.isLazy() || eng.running == "" {
		t.Fatal("the next message loads it again")
	}
}
