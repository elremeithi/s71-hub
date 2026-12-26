package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	pngenc "image/png"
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

func TestDetectOTP(t *testing.T) {
	cases := []struct{ text, want string }{
		{"Your verification code is 482913. Don't share it.", "482913"},
		{"G-583021 is your Google verification code.", "583021"},
		{"Use 123-456 to sign in to Contoso", "123456"},
		{"رمز التحقق الخاص بك هو 7391", "7391"},
		{"Your OTP for the payment of AED 1250 is 884421", "884421"},
		{"Your login code: 5521 (valid until 2026)", "5521"},
		{"Your code is 004417", "004417"},
		{"Payment of AED 4500 received", ""},            // no keyword
		{"Call me on +971501234567 about the code", ""}, // a phone number, not a code
		{"Meeting at 1530 tomorrow", ""},
		{"Order 12345678901 shipped, tracking code inside", ""}, // too long
		{"Your bank PIN was changed at 14:32", ""},
	}
	for _, c := range cases {
		if got := detectOTP(c.text, nil); got != c.want {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
	if detectOTP("Zylo: 991122", nil) != "" || detectOTP("Zylo: 991122", []string{"zylo"}) != "991122" {
		t.Error("extra keywords not used")
	}
}

func TestClipBlocked(t *testing.T) {
	rules := []string{"password", `/\bAE\d{21}\b/`}
	if !blocked("my Password is x", rules) || !blocked("IBAN AE070331234567890123456", rules) || blocked("hello", rules) {
		t.Fatal("never-sync rules")
	}
}

func testClipHub(t *testing.T) (*Hub, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	st, err := openStore(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{User: "admin", Password: "testpass123"}
	auth, err := newAuth(cfg, filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := &Hub{cfg: cfg, store: st, auth: auth}
	h.clip = newClipboard(h)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/app/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ User, Password, Code, Device string }
		_ = readJSON(r, &in)
		if err := h.auth.CheckCredentials(r, in.User, in.Password, in.Code); err != nil {
			jsonErr(w, 401, err)
			return
		}
		tok, _ := h.auth.NewAppSession(r, in.Device, "")
		writeJSON(w, 200, map[string]any{"token": tok})
	})
	h.clipRoutes(mux)
	mux.HandleFunc("/app/{id}/", func(w http.ResponseWriter, r *http.Request) {
		if h.auth.Session(r) != nil {
			_, _ = io.WriteString(w, "signed in")
			return
		}
		_, _ = io.WriteString(w, "anonymous")
	})
	return h, mux
}

func appLogin(t *testing.T, base, device string) string {
	t.Helper()
	res, err := http.Post(base+"/api/app/login", "application/json", strings.NewReader(`{"user":"admin","password":"testpass123","device":"`+device+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct{ Token string }
	_ = json.NewDecoder(res.Body).Decode(&out)
	if len(out.Token) != 64 {
		t.Fatalf("no token: %d", res.StatusCode)
	}
	return out.Token
}

func call(t *testing.T, method, url, tok, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("X-S71", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestClipSyncBetweenDevices(t *testing.T) {
	h, mux := testClipHub(t)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	pc := appLogin(t, srv.URL, "Desktop PC")
	phone := appLogin(t, srv.URL, "Pixel 8")

	// The app token works only for the hub's own API, never for the apps behind it.
	req, _ := http.NewRequest("GET", srv.URL+"/app/shelf/", nil)
	req.Header.Set("Authorization", "Bearer "+pc)
	res, _ := http.DefaultClient.Do(req)
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "anonymous" {
		t.Fatal("app token must not sign in to /app/")
	}
	// ...and not as a browser cookie either.
	req, _ = http.NewRequest("GET", srv.URL+"/api/clip", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: pc})
	if res, _ = http.DefaultClient.Do(req); res.StatusCode != 401 {
		t.Fatalf("app token as cookie: %d", res.StatusCode)
	}
	res.Body.Close()

	// The phone listens.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ = http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/clip/stream", nil)
	req.Header.Set("Authorization", "Bearer "+phone)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("stream: %v %v", err, res.StatusCode)
	}
	defer res.Body.Close()
	events := make(chan [2]string, 10)
	go func() {
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		var name string
		for sc.Scan() {
			l := sc.Text()
			if n, ok := strings.CutPrefix(l, "event: "); ok {
				name = n
			} else if d, ok := strings.CutPrefix(l, "data: "); ok {
				events <- [2]string{name, d}
			}
		}
	}()
	next := func(want string) string {
		for {
			select {
			case e := <-events:
				if e[0] == want {
					return e[1]
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("no %s event", want)
			}
		}
	}
	next("hello")

	// The PC copies a code: the phone hears it at once, as a one-time code.
	code, out := call(t, "POST", srv.URL+"/api/clip", pc, `{"text":"Your verification code is 482913","source":"copy"}`)
	if code != 200 || out["item"] == nil {
		t.Fatalf("send: %d %v", code, out)
	}
	ev := next("clip")
	if !strings.Contains(ev, `"kind":"otp"`) || !strings.Contains(ev, `"code":"482913"`) || !strings.Contains(ev, `"from":"Desktop PC"`) {
		t.Fatalf("event: %s", ev)
	}
	// The same text straight back (the phone putting it on its clipboard) is not sent again.
	_, out = call(t, "POST", srv.URL+"/api/clip", phone, `{"text":"Your verification code is 482913"}`)
	if out["skipped"] != "already sent" {
		t.Fatalf("duplicate: %v", out)
	}
	// The phone's own sends don't come back to it.
	call(t, "POST", srv.URL+"/api/clip", phone, `{"text":"from the phone"}`)
	call(t, "POST", srv.URL+"/api/clip", pc, `{"text":"https://example.com/page"}`)
	if ev = next("clip"); !strings.Contains(ev, `"kind":"link"`) {
		t.Fatalf("expected only the PC's link: %s", ev)
	}
	// Notifications only ever send codes.
	_, out = call(t, "POST", srv.URL+"/api/clip", phone, `{"text":"Dinner at 8?","source":"notification","kind":"otp"}`)
	if out["item"] != nil {
		t.Fatalf("a notification without a code was sent: %v", out)
	}
	// Never-sync rules.
	rules := `{"keep":60,"block":["secret"]}`
	if code, _ := call(t, "PUT", srv.URL+"/api/clip/settings", pc, rules); code != 403 {
		t.Fatalf("an app changed the rules: %d", code)
	}
	req, _ = http.NewRequest("PUT", srv.URL+"/api/clip/settings", strings.NewReader(rules))
	req.Header.Set("X-S71", "1")
	signedIn(t, h, req)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 {
		t.Fatalf("a browser can't change the rules: %v %v", err, res)
	}
	next("rules")
	_, out = call(t, "POST", srv.URL+"/api/clip", pc, `{"text":"my SECRET note"}`)
	if out["skipped"] != "matches a never-sync rule" {
		t.Fatalf("blocked: %v", out)
	}
	_, out = call(t, "GET", srv.URL+"/api/clip", pc, "")
	if n := len(out["items"].([]any)); n != 3 {
		t.Fatalf("items: %d", n)
	}
	// Signed out apps lose access.
	call(t, "DELETE", srv.URL+"/api/clip", pc, "")
	if code, _ = call(t, "GET", srv.URL+"/api/clip", "0000000000000000000000000000000000000000000000000000000000000000", ""); code != 401 {
		t.Fatalf("unknown token: %d", code)
	}
}

func TestClipNothingIsAList(t *testing.T) {
	h, _ := testClipHub(t)
	if b, _ := json.Marshal(h.clip.Items()); string(b) != "[]" {
		t.Errorf("an empty clipboard is %s", b)
	}
}

func TestClipExpiry(t *testing.T) {
	h, _ := testClipHub(t)
	now := time.Now()
	h.clip.now = func() time.Time { return now }
	s := &Session{ID: "a", Device: "PC"}
	h.clip.Add(s, "plain text", "copy", "", "")
	h.clip.Add(s, "Your code is 123456", "copy", "", "")
	now = now.Add(11 * time.Minute) // codes go after 10 minutes, text after the hour
	if it := h.clip.Items(); len(it) != 1 || it[0].Kind != "text" {
		t.Fatalf("after 11 min: %+v", it)
	}
	now = now.Add(time.Hour)
	if len(h.clip.Items()) != 0 {
		t.Fatal("text should go after an hour")
	}
}

func TestClipSignOutEndsStream(t *testing.T) {
	h, mux := testClipHub(t)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	tok := appLogin(t, srv.URL, "PC")
	req, _ := http.NewRequest("GET", srv.URL+"/api/clip/stream", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, res.Body); close(ended) }()
	time.Sleep(100 * time.Millisecond)
	id := h.auth.List()[0].ID
	h.auth.Revoke(id)
	h.clip.Kick(id)
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("the stream kept going after sign-out")
	}
	if len(h.clip.Devices()) != 0 {
		t.Fatal("still listed as connected")
	}
}

// A phone that saves power hears half as many pings and nothing of other devices, and a prompt or a
// copy as soon as the others.
func TestClipSlowStream(t *testing.T) {
	h, mux := testClipHub(t)
	h.clip.ping = 40 * time.Millisecond
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, stop := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer stop()
	var got [2]strings.Builder
	var wg sync.WaitGroup
	for i, q := range []string{"", "?slow=1"} {
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/clip/stream"+q, nil)
		req.Header.Set("Authorization", "Bearer "+appLogin(t, srv.URL, "Phone "+q))
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(err)
		}
		wg.Go(func() { _, _ = io.Copy(&got[i], res.Body); res.Body.Close() })
	}
	time.Sleep(200 * time.Millisecond)
	h.clip.broadcast(clipEvent{"devices", h.clip.Devices()}, "")
	h.clip.broadcast(clipEvent{"approval", map[string]string{"id": "p1"}}, "")
	wg.Wait()
	fast, slow := got[0].String(), got[1].String()
	if a, b := strings.Count(fast, ": ping"), strings.Count(slow, ": ping"); b < 3 || a*3 < b*4 {
		t.Errorf("%d pings, and %d to the one that saves power", a, b)
	}
	if !strings.Contains(fast, "event: devices") || strings.Contains(slow, "event: devices") {
		t.Error("the phone that saves power is told of other devices, or the other isn't")
	}
	if !strings.Contains(slow, "event: approval") || !strings.Contains(slow, "event: hello") {
		t.Errorf("a prompt didn't reach the phone that saves power: %s", slow)
	}
}

func TestClipImages(t *testing.T) {
	h, mux := testClipHub(t)
	dir := t.TempDir()
	if err := h.clip.loadImages(dir); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()
	pc := appLogin(t, srv.URL, "Desktop PC")
	phone := appLogin(t, srv.URL, "Pixel 8")
	var png bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	img.Set(3, 3, color.RGBA{255, 0, 0, 255})
	_ = pngenc.Encode(&png, img)

	post := func(tok string, body []byte) (int, map[string]any) {
		req, _ := http.NewRequest("POST", srv.URL+"/api/clip/image?source=copy", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("X-S71", "1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	code, out := post(pc, png.Bytes())
	if code != 200 || out["skipped"] != "" {
		t.Fatalf("image: %d %v", code, out)
	}
	item := out["item"].(map[string]any)
	id := item["id"].(string)
	if item["kind"] != "image" || item["text"] != "Image 40 × 30" {
		t.Fatalf("item = %v", item)
	}
	if _, out = post(pc, png.Bytes()); out["skipped"] != "already sent" {
		t.Fatalf("duplicate: %v", out)
	}
	if code, _ = post(pc, []byte("just some text, not an image")); code != 409 {
		t.Fatalf("not an image: %d", code)
	}
	// The phone fetches it; signed-out requests can't.
	req, _ := http.NewRequest("GET", srv.URL+"/api/clip/image/"+id+"?download=1", nil)
	req.Header.Set("Authorization", "Bearer "+phone)
	res, _ := http.DefaultClient.Do(req)
	got, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !bytes.Equal(got, png.Bytes()) || res.Header.Get("Content-Type") != "image/png" ||
		!strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("fetch: %d %q", res.StatusCode, res.Header)
	}
	if res, _ = http.Get(srv.URL + "/api/clip/image/" + id); res.StatusCode != 401 {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
	// Images outlast a restart; text doesn't.
	call(t, "POST", srv.URL+"/api/clip", phone, `{"text":"hello"}`)
	c2 := newClipboard(h)
	if err := c2.loadImages(dir); err != nil {
		t.Fatal(err)
	}
	if l := c2.Items(); len(l) != 1 || l[0].ID != id || l[0].Image.Size != int64(png.Len()) {
		t.Fatalf("after restart: %+v", l)
	}
	// A shorter time set later applies to images already kept; their files go.
	c2.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	_ = h.store.Update(func(s *State) error { s.Clip.ImageKeep = 1; return nil })
	if len(c2.Items()) != 0 {
		t.Fatal("image kept past its time")
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("files left: %d", len(ents))
	}
	// Images turned off.
	_ = h.store.Update(func(s *State) error { s.Clip.ImagesOff = true; return nil })
	if _, out = post(pc, png.Bytes()); out["skipped"] != "images are turned off on the hub" {
		t.Fatalf("images off: %v", out)
	}
}

// The phone's app can know the code better than the text says, from a button "Copy 482913".
func TestClipCodeFromThePhone(t *testing.T) {
	h, _ := testClipHub(t)
	s := &Session{ID: "a", Device: "Phone"}
	for _, c := range []struct{ text, found, want string }{
		{"Zylo 48-29-13", "482913", "482913"},
		{"Zylo 482913", "", ""},
		{"Zylo 482913", "111222", ""}, // not in the message
		{"Zylo abcdef", "abcdef", ""}, // no figure in it
		{"Your code is 482913 for order 77123", "482913", "482913"},
	} {
		it, _, err := h.clip.Add(s, c.text, "notification", "otp", c.found)
		got := ""
		if it != nil {
			got = it.Code
		}
		if err != nil || got != c.want {
			t.Errorf("%q with %q: %q, want %q (%v)", c.text, c.found, got, c.want, err)
		}
	}
}
