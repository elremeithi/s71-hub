package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
)

// loginEnv: the approvals test hub (one phone set up) with the sign-in routes, and one browser
// signed in (its cookie), to approve with.
func loginEnv(t *testing.T) (*Hub, http.Handler, *ecdsa.PrivateKey, *http.Cookie) {
	t.Helper()
	h, _, priv, _, _ := approvalEnv(t)
	setApprovals(h, ApprovalSettings{SignIns: "off", Timeout: 10})
	h.logins = newLogins(h)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", h.loginPassword)
	h.approvalRoutes(mux)
	h.loginRoutes(mux)
	rec := httptest.NewRecorder()
	h.auth.NewSession(rec, httptest.NewRequest("POST", "/api/login", nil))
	return h, mux, priv, rec.Result().Cookies()[0]
}

type loginCall struct {
	method, path string
	body         any
	cookie       *http.Cookie
	ip           string
	host         string
}

func loginDo(t *testing.T, mux http.Handler, c loginCall) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var b []byte
	if c.body != nil {
		b, _ = json.Marshal(c.body)
	}
	r := httptest.NewRequest(c.method, c.path, bytes.NewReader(b))
	r.Header.Set("X-S71", "1")
	r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Chrome/130.0")
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	if c.ip != "" {
		r.RemoteAddr = c.ip + ":5000"
	}
	if c.host != "" {
		r.Host = c.host
		r.Header.Set("X-Forwarded-Proto", "https")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

func startReq(t *testing.T, mux http.Handler, qr bool) map[string]any {
	t.Helper()
	w, j := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request", body: map[string]any{"qr": qr}, ip: "203.0.113.9"})
	if w.Code != 200 {
		t.Fatalf("request: %d %s", w.Code, w.Body)
	}
	return j
}

func waitReq(t *testing.T, mux http.Handler, j map[string]any) (string, *httptest.ResponseRecorder) {
	t.Helper()
	w, out := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request/wait", body: map[string]any{"id": j["id"], "ticket": j["ticket"]}, ip: "203.0.113.9"})
	return out["state"].(string), w
}

func TestDeviceLoginApprove(t *testing.T) {
	h, mux, _, cookie := loginEnv(t)
	j := startReq(t, mux, false)
	if code, _ := j["code"].(string); len(code) != 2 {
		t.Fatalf("no two-digit number: %v", j)
	}
	if st, _ := waitReq(t, mux, j); st != "waiting" {
		t.Fatalf("state %s", st)
	}
	// signed-in devices see it, without the number
	w, list := loginDo(t, mux, loginCall{method: "GET", path: "/api/login/requests", cookie: cookie})
	if w.Code != 200 || strings.Contains(w.Body.String(), `"code"`) || !strings.Contains(w.Body.String(), j["id"].(string)) {
		t.Fatalf("pending: %d %s", w.Code, w.Body)
	}
	_ = list
	// not signed in: can't answer
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/requests/" + j["id"].(string), body: map[string]any{"answer": "approve", "code": j["code"]}}); w.Code != 401 {
		t.Fatalf("answered without a session: %d", w.Code)
	}
	w, out := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/requests/" + j["id"].(string), body: map[string]any{"answer": "approve", "code": j["code"]}, cookie: cookie})
	if w.Code != 200 || out["result"] != "Approved" {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	st, rec := waitReq(t, mux, j)
	if st != "approved" {
		t.Fatalf("state %s", st)
	}
	var got *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == cookieName {
			got = c
		}
	}
	if got == nil {
		t.Fatal("no session cookie")
	}
	// the same session as any other: the hub's API and the apps behind it trust the cookie
	r := httptest.NewRequest("GET", "/app/raidpilot/", nil)
	r.AddCookie(got)
	s := h.auth.Session(r)
	if s == nil || s.Method != "device" || s.App {
		t.Fatalf("session: %+v", s)
	}
	// once only
	if st, _ := waitReq(t, mux, j); st != "unknown" {
		t.Fatalf("replay: %s", st)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/requests/" + j["id"].(string), body: map[string]any{"answer": "approve", "code": j["code"]}, cookie: cookie}); w.Code != 409 {
		t.Fatalf("answered twice: %d", w.Code)
	}
	// a wrong ticket gets nothing
	if st, _ := waitReq(t, mux, map[string]any{"id": j["id"], "ticket": "nope"}); st != "unknown" {
		t.Fatalf("wrong ticket: %s", st)
	}
	recent := h.store.Get().Login.Recent
	if len(recent) == 0 || recent[0].Method != "device" || !recent[0].OK {
		t.Fatalf("not recorded: %+v", recent)
	}
}

// The RaidPilot app's web view is a browser like any other: its name shows in the lists, and that's all.
func TestHubAppNameGivesNothing(t *testing.T) {
	_, mux, _, _ := loginEnv(t)
	const ua = "Mozilla/5.0 (Linux; Android 15; Phone; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/131.0.0.0 Mobile Safari/537.36 S71HubApp/2.0"
	for _, path := range []string{"/api/login/requests", "/api/approvals"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("User-Agent", ua)
		r.Header.Set("X-S71", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Errorf("%s without a sign-in: %d", path, w.Code)
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("User-Agent", ua)
	if got := deviceName(r); got != "RaidPilot app on Android" {
		t.Errorf("name %q", got)
	}
	r.Header.Set("User-Agent", strings.TrimSuffix(ua, " S71HubApp/2.0"))
	if got := deviceName(r); got != "Chrome on Android" {
		t.Errorf("name %q", got)
	}
}

func TestTrustedBrowserApproval(t *testing.T) {
	h, mux, _, browser := loginEnv(t)
	r := httptest.NewRecorder()
	h.auth.NewSession(r, httptest.NewRequest("POST", "/api/login", nil))
	other := r.Result().Cookies()[0]
	trust := func(on bool, code string, want int) {
		t.Helper()
		w, _ := loginDo(t, mux, loginCall{method: "PUT", path: "/api/login/trust", cookie: browser,
			body: map[string]any{"trusted": on, "code": code}})
		if w.Code != want {
			t.Fatalf("trust %t: %d %s", on, w.Code, w.Body)
		}
	}
	answer := func(ck *http.Cookie, q map[string]any, want int) {
		t.Helper()
		w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/requests/" + q["id"].(string),
			cookie: ck, body: map[string]any{"answer": "approve", "quick": true, "trusted": true}})
		if w.Code != want {
			t.Fatalf("approve: %d %s", w.Code, w.Body)
		}
	}
	q := startReq(t, mux, false)
	trust(true, "wrong", 403)
	answer(browser, q, 403)
	trust(true, h.cfg.Password, 200)
	answer(other, q, 403)
	_, list := loginDo(t, mux, loginCall{method: "GET", path: "/api/login/requests", cookie: browser})
	if list["trusted"] != true || len(list["pending"].([]any)) != 1 {
		t.Fatal("trust did not leave a pending decision")
	}
	answer(browser, q, 200)
	answer(browser, q, 409)
	state, result := waitReq(t, mux, q)
	if state != "approved" {
		t.Fatalf("state %s", state)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(result.Result().Cookies()[0])
	if s := h.auth.Session(req); s == nil || s.Trusted || !s.Proved.IsZero() || !s.Verified.IsZero() {
		t.Fatal("trust or proof transferred to the new browser")
	}
	answer(browser, startReq(t, mux, true), 409) // the QR key is still required
	held, err := h.logins.start(httptest.NewRequest("POST", "/", nil), false, loginFor{Person: true}, h.person)
	if err != nil {
		t.Fatal(err)
	}
	answer(browser, map[string]any{"id": held.ID}, 409)
	trust(false, "", 200)
	answer(browser, startReq(t, mux, false), 403)
}

func TestDeviceLoginDecline(t *testing.T) {
	_, mux, _, cookie := loginEnv(t)
	j := startReq(t, mux, false)
	w, out := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/requests/" + j["id"].(string), body: map[string]any{"answer": "decline"}, cookie: cookie})
	if w.Code != 200 || out["result"] != "Turned down" {
		t.Fatalf("decline: %d %s", w.Code, w.Body)
	}
	if st, rec := waitReq(t, mux, j); st != "declined" || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("state %s", st)
	}
}

func TestDeviceLoginWrongCode(t *testing.T) {
	_, mux, _, cookie := loginEnv(t)
	j := startReq(t, mux, false)
	wrong := "10"
	if j["code"] == "10" {
		wrong = "11"
	}
	w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/requests/" + j["id"].(string), body: map[string]any{"answer": "approve", "code": wrong}, cookie: cookie})
	if w.Code != 409 {
		t.Fatalf("wrong number accepted: %d", w.Code)
	}
	// one wrong number ends it: the right one doesn't work after
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/requests/" + j["id"].(string), body: map[string]any{"answer": "approve", "code": j["code"]}, cookie: cookie}); w.Code != 409 {
		t.Fatalf("right number after a wrong one: %d", w.Code)
	}
	if st, _ := waitReq(t, mux, j); st != "declined" {
		t.Fatalf("state %s", st)
	}
}

func TestDeviceLoginExpiry(t *testing.T) {
	h, mux, _, cookie := loginEnv(t)
	j := startReq(t, mux, false)
	h.logins.now = func() time.Time { return time.Now().Add(loginReqTTL + time.Second) }
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/requests/" + j["id"].(string), body: map[string]any{"answer": "approve", "code": j["code"]}, cookie: cookie}); w.Code != 409 {
		t.Fatalf("approved after it ran out: %d", w.Code)
	}
	if st, _ := waitReq(t, mux, j); st != "expired" {
		t.Fatalf("state %s", st)
	}
}

func TestDeviceLoginRateLimit(t *testing.T) {
	_, mux, _, _ := loginEnv(t)
	for i := 0; i < loginReqPerIP; i++ {
		startReq(t, mux, false)
	}
	w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request", body: map[string]any{}, ip: "203.0.113.9"})
	if w.Code != 429 {
		t.Fatalf("no limit: %d", w.Code)
	}
	// another address still may
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request", body: map[string]any{}, ip: "198.51.100.7"}); w.Code != 200 {
		t.Fatalf("other address: %d", w.Code)
	}
	// and the header that stops forged requests from other sites is needed
	r := httptest.NewRequest("POST", "/api/login/request", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if rec.Code != 400 {
		t.Fatalf("without X-S71: %d", rec.Code)
	}
}

func TestDeviceLoginNeedsADevice(t *testing.T) {
	h, _, _, _, _ := approvalEnv(t)
	h.logins = newLogins(h)
	_ = h.store.Update(func(s *State) error { s.UnlockKeys = nil; return nil })
	mux := http.NewServeMux()
	h.loginRoutes(mux)
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request", body: map[string]any{}}); w.Code != 409 {
		t.Fatalf("no device to approve, yet: %d", w.Code)
	}
	if ways := h.logins.Ways(); len(ways) != 1 || ways[0] != "password" {
		t.Fatalf("ways %v", ways)
	}
}

func TestDeviceLoginFromPhone(t *testing.T) {
	h, mux, priv, _ := loginEnv(t)
	j := startReq(t, mux, false)
	pend := h.approvals.Pending()
	if len(pend) != 1 || pend[0]["kind"] != "login" || pend[0]["held"] != true || pend[0]["login"] != j["id"] || !strings.Contains(pend[0]["title"].(string), j["code"].(string)) {
		t.Fatalf("phone prompt: %v", pend)
	}
	id := pend[0]["id"].(string)
	// "That was me" needs the phone's fingerprint-signed key
	if _, err := h.approvals.Answer(id, "me", "kphone", "", "x"); err == nil {
		t.Fatal("approved without the phone's signature")
	}
	res, err := h.approvals.Answer(id, "me", "kphone", signApprove(t, priv, id), "x")
	if err != nil || res != "Approved" {
		t.Fatalf("answer: %q %v", res, err)
	}
	if st, _ := waitReq(t, mux, j); st != "approved" {
		t.Fatalf("state %s", st)
	}
	if len(h.approvals.Pending()) != 0 {
		t.Fatal("prompt left")
	}
	// approved on a hub page: the phone's prompt goes away
	j2 := startReq(t, mux, false)
	if len(h.approvals.Pending()) != 1 {
		t.Fatal("no prompt")
	}
	if _, err := h.logins.Answer(j2["id"].(string), true, j2["code"].(string), "", "PC", false); err != nil {
		t.Fatal(err)
	}
	if len(h.approvals.Pending()) != 0 {
		t.Fatal("prompt left after approving elsewhere")
	}
	// and a prompt that runs out doesn't do the "no answer" action (it would be panic here)
	setApprovals(h, ApprovalSettings{SignIns: "off", Timeout: 10, OnTimeout: "panic"})
	startReq(t, mux, false)
	p := h.approvals.Pending()[0]["id"].(string)
	if res, _ := h.approvals.finish(p, "timeout", "nobody"); res != "Ran out" {
		t.Fatalf("timeout: %q", res)
	}
}

func TestQRLogin(t *testing.T) {
	h, mux, _, cookie := loginEnv(t)
	j := startReq(t, mux, true)
	link, _ := j["link"].(string)
	if !strings.Contains(link, "/login/approve#"+j["id"].(string)+".") || !strings.HasPrefix(j["qr"].(string), "<svg") || j["code"] != nil {
		t.Fatalf("qr: %v", j)
	}
	key := link[strings.LastIndex(link, ".")+1:]
	// not offered to every device: it's answered from the link
	if len(h.logins.Pending()) != 0 || len(h.approvals.Pending()) != 0 {
		t.Fatal("QR request pushed to devices")
	}
	path := "/api/login/requests/" + j["id"].(string)
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: path + "/peek", body: map[string]any{"key": "wrong"}, cookie: cookie}); w.Code != 404 {
		t.Fatalf("peek, wrong key: %d", w.Code)
	}
	if w, out := loginDo(t, mux, loginCall{method: "POST", path: path + "/peek", body: map[string]any{"key": key}, cookie: cookie}); w.Code != 200 || out["state"] != "waiting" {
		t.Fatalf("peek: %d %s", w.Code, w.Body)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: path, body: map[string]any{"answer": "approve", "key": "wrong"}, cookie: cookie}); w.Code != 409 {
		t.Fatalf("approved with a wrong key: %d", w.Code)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: path, body: map[string]any{"answer": "approve", "key": key}}); w.Code != 401 {
		t.Fatalf("approved without a session: %d", w.Code)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: path, body: map[string]any{"answer": "approve", "key": key}, cookie: cookie}); w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	st, rec := waitReq(t, mux, j)
	if st != "approved" {
		t.Fatalf("state %s", st)
	}
	r := httptest.NewRequest("GET", "/", nil)
	for _, c := range rec.Result().Cookies() {
		r.AddCookie(c)
	}
	if s := h.auth.Session(r); s == nil || s.Method != "qr" {
		t.Fatalf("session %+v", s)
	}
}

func TestLoginWaysSettings(t *testing.T) {
	h, mux, _, cookie := loginEnv(t)
	if w, _ := loginDo(t, mux, loginCall{method: "PUT", path: "/api/login/settings", body: map[string]any{"ways": map[string]bool{}, "code": "wrong"}, cookie: cookie}); w.Code != 403 {
		t.Fatalf("changed without the code: %d", w.Code)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "PUT", path: "/api/login/settings", body: map[string]any{"ways": map[string]bool{"device": false, "passkey": false, "qr": false}, "code": h.cfg.Password}, cookie: cookie}); w.Code != 200 {
		t.Fatalf("change: %d %s", w.Code, w.Body)
	}
	// the password is always left
	if ways := h.logins.Ways(); len(ways) != 1 || ways[0] != "password" {
		t.Fatalf("ways %v", ways)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request", body: map[string]any{}}); w.Code != 409 {
		t.Fatalf("device approval while off: %d", w.Code)
	}
}

func TestPasswordLoginStillWorks(t *testing.T) {
	h, mux, _, _ := loginEnv(t)
	w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login", body: map[string]any{"user": "admin", "password": "wrong-one"}, ip: "192.0.2.4"})
	if w.Code != 401 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	w, _ = loginDo(t, mux, loginCall{method: "POST", path: "/api/login", body: map[string]any{"user": "Admin", "password": h.cfg.Password}, ip: "192.0.2.5"})
	if w.Code != 200 {
		t.Fatalf("password sign-in: %d %s", w.Code, w.Body)
	}
	r := httptest.NewRequest("GET", "/", nil)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	if s := h.auth.Session(r); s == nil || s.Method != "password" {
		t.Fatalf("session %+v", s)
	}
	rec := h.store.Get().Login.Recent
	if len(rec) < 2 || !rec[0].OK || rec[1].OK {
		t.Fatalf("recent: %+v", rec)
	}
}

// ---------- passkeys, with a software authenticator ----------

type softKey struct {
	priv   *ecdsa.PrivateKey
	id     []byte
	rpID   string
	origin string
	user   []byte
	count  uint32
}

func newSoftKey(rp string) *softKey {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &softKey{priv: priv, id: id, rpID: rp, origin: "https://" + rp}
}

var b64u = base64.RawURLEncoding

func (k *softKey) clientData(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": k.origin, "crossOrigin": false})
	return b
}

func (k *softKey) authData(flags byte, attested bool) []byte {
	rp := sha256.Sum256([]byte(k.rpID))
	k.count++
	var b bytes.Buffer
	b.Write(rp[:])
	b.WriteByte(flags)
	_ = binary.Write(&b, binary.BigEndian, k.count)
	if attested {
		b.Write(make([]byte, 16)) // AAGUID
		_ = binary.Write(&b, binary.BigEndian, uint16(len(k.id)))
		b.Write(k.id)
		x, y := make([]byte, 32), make([]byte, 32)
		k.priv.PublicKey.X.FillBytes(x)
		k.priv.PublicKey.Y.FillBytes(y)
		cose, _ := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
		b.Write(cose)
	}
	return b.Bytes()
}

// create answers navigator.credentials.create() options.
func (k *softKey) create(t *testing.T, opts map[string]any) map[string]any {
	pk := opts["publicKey"].(map[string]any)
	if rp := pk["rp"].(map[string]any)["id"]; rp != k.rpID {
		t.Fatalf("rp %v", rp)
	}
	k.user, _ = b64u.DecodeString(pk["user"].(map[string]any)["id"].(string))
	cd := k.clientData("webauthn.create", pk["challenge"].(string))
	att, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": k.authData(0x45, true)})
	return map[string]any{"id": b64u.EncodeToString(k.id), "rawId": b64u.EncodeToString(k.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64u.EncodeToString(cd), "attestationObject": b64u.EncodeToString(att)}}
}

// get answers navigator.credentials.get() options.
func (k *softKey) get(t *testing.T, opts map[string]any) map[string]any {
	pk := opts["publicKey"].(map[string]any)
	cd := k.clientData("webauthn.get", pk["challenge"].(string))
	ad := k.authData(0x05, false)
	sum := sha256.Sum256(cd)
	h := sha256.Sum256(append(append([]byte{}, ad...), sum[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, k.priv, h[:])
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"id": b64u.EncodeToString(k.id), "rawId": b64u.EncodeToString(k.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64u.EncodeToString(cd), "authenticatorData": b64u.EncodeToString(ad),
			"signature": b64u.EncodeToString(sig), "userHandle": b64u.EncodeToString(k.user)}}
}

func addSoftKey(t *testing.T, h *Hub, mux http.Handler, cookie *http.Cookie, host string) *softKey {
	t.Helper()
	k := newSoftKey(host)
	w, b := loginDo(t, mux, loginCall{method: "POST", path: "/api/passkeys/begin", body: map[string]any{"code": h.cfg.Password}, cookie: cookie, host: host})
	if w.Code != 200 {
		t.Fatalf("begin: %d %s", w.Code, w.Body)
	}
	cred := k.create(t, b["options"].(map[string]any))
	w, out := loginDo(t, mux, loginCall{method: "POST", path: "/api/passkeys/finish", body: map[string]any{"ceremony": b["ceremony"], "name": "Test key", "credential": cred}, cookie: cookie, host: host})
	if w.Code != 200 || out["name"] != "Test key" {
		t.Fatalf("finish: %d %s", w.Code, w.Body)
	}
	return k
}

func passkeySignIn(t *testing.T, mux http.Handler, k *softKey, host string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	w, b := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/passkey/begin", host: host})
	if w.Code != 200 {
		t.Fatalf("login begin: %d %s", w.Code, w.Body)
	}
	return loginDo(t, mux, loginCall{method: "POST", path: "/api/login/passkey/finish", body: map[string]any{"ceremony": b["ceremony"], "credential": k.get(t, b["options"].(map[string]any))}, host: host})
}

func TestPasskeyRegisterAndLogin(t *testing.T) {
	h, mux, _, cookie := loginEnv(t)
	const host = "hub.example.com"
	// none yet: the sign-in page doesn't offer it
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/passkey/begin", host: host}); w.Code != 409 {
		t.Fatalf("passkey sign-in with none: %d", w.Code)
	}
	// adding one takes the code (here the password)
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/passkeys/begin", body: map[string]any{"code": "nope"}, cookie: cookie, host: host}); w.Code != 403 {
		t.Fatalf("added without the code: %d", w.Code)
	}
	k := addSoftKey(t, h, mux, cookie, host)
	if ways := h.logins.Ways(); ways[1] != "passkey" {
		t.Fatalf("ways %v", ways)
	}
	w, _ := passkeySignIn(t, mux, k, host)
	if w.Code != 200 {
		t.Fatalf("passkey sign-in: %d %s", w.Code, w.Body)
	}
	r := httptest.NewRequest("GET", "/", nil)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	if s := h.auth.Session(r); s == nil || s.Method != "passkey" || !s.Trusted {
		t.Fatalf("session %+v", s)
	}
	pks := h.store.Get().Login.Passkeys
	if len(pks) != 1 || pks[0].LastUsed == 0 || pks[0].Cred.Authenticator.SignCount != 2 {
		t.Fatalf("passkey: %+v", pks)
	}

	// a key the hub doesn't know
	other := newSoftKey(host)
	other.user = k.user
	if w, _ := passkeySignIn(t, mux, other, host); w.Code != 401 {
		t.Fatalf("unknown key: %d", w.Code)
	}
	// another site's answer (wrong origin)
	k.origin = "https://evil.example.org"
	if w, _ := passkeySignIn(t, mux, k, host); w.Code != 401 {
		t.Fatalf("wrong origin: %d", w.Code)
	}
	k.origin = "https://" + host
	// a ceremony is used once
	_, b := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/passkey/begin", host: host})
	cred := k.get(t, b["options"].(map[string]any))
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/passkey/finish", body: map[string]any{"ceremony": b["ceremony"], "credential": cred}, host: host}); w.Code != 200 {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/passkey/finish", body: map[string]any{"ceremony": b["ceremony"], "credential": cred}, host: host}); w.Code != 409 {
		t.Fatalf("replayed: %d", w.Code)
	}
	// a copied key (its counter goes back) is refused
	k.count = 0
	if w, _ := passkeySignIn(t, mux, k, host); w.Code != 401 {
		t.Fatalf("counter went back: %d", w.Code)
	}

	// rename and remove
	id := pks[0].ID
	if w, _ := loginDo(t, mux, loginCall{method: "PUT", path: "/api/passkeys/" + id, body: map[string]any{"name": "  Laptop  "}, cookie: cookie}); w.Code != 200 || h.store.Get().Login.Passkeys[0].Name != "Laptop" {
		t.Fatalf("rename: %d", w.Code)
	}
	w, list := loginDo(t, mux, loginCall{method: "GET", path: "/api/login/settings", cookie: cookie, host: host})
	if w.Code != 200 || strings.Contains(w.Body.String(), "publicKey") || len(list["passkeys"].([]any)) != 1 {
		t.Fatalf("settings: %d %s", w.Code, w.Body)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "DELETE", path: "/api/passkeys/" + id, cookie: cookie}); w.Code != 200 {
		t.Fatalf("remove: %d", w.Code)
	}
	if w, _ := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/passkey/begin", host: host}); w.Code != 409 {
		t.Fatalf("sign-in after removing: %d", w.Code)
	}
}

func TestPasskeyRPID(t *testing.T) {
	h := &Hub{}
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "hub.example.com:8443"
	if rp, err := h.rpID(r); err != nil || rp != "hub.example.com" {
		t.Fatalf("%q %v", rp, err)
	}
	r.Host = "192.168.1.5:8080"
	if _, err := h.rpID(r); err == nil {
		t.Fatal("an IP address")
	}
	t.Setenv("HUB_PASSKEY_RPID", "example.com")
	r.Host = "hub.example.com"
	if rp, err := h.rpID(r); err != nil || rp != "example.com" {
		t.Fatalf("%q %v", rp, err)
	}
	r.Host = "hub.example.org"
	if _, err := h.rpID(r); err == nil {
		t.Fatal("not under the set RP ID")
	}
}

// An app's token (made with the app password, no authenticator code) must not become a browser
// sign-in by approving its own request.
func TestAppTokenCantApprove(t *testing.T) {
	h, mux, _, _ := loginEnv(t)
	tok, _ := h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Extension", "")
	answer := func(j map[string]any, body string) int {
		r := httptest.NewRequest("POST", "/api/login/requests/"+j["id"].(string), strings.NewReader(body))
		r.Header.Set("X-S71", "1")
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	j := startReq(t, mux, false)
	if c := answer(j, `{"answer":"approve","code":"`+j["code"].(string)+`"}`); c != 403 {
		t.Fatalf("app approved a sign-in: %d", c)
	}
	if st, _ := waitReq(t, mux, j); st != "waiting" {
		t.Fatalf("state %s", st)
	}
	q := startReq(t, mux, true)
	key := strings.SplitN(q["link"].(string), ".", 99)
	if c := answer(q, `{"answer":"approve","key":"`+key[len(key)-1]+`"}`); c != 403 {
		t.Fatalf("app approved a QR sign-in: %d", c)
	}
	if c := answer(j, `{"answer":"decline"}`); c != 200 {
		t.Fatalf("app can't turn one down: %d", c)
	}
	n := h.auth.Count()
	h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "Phone", "android")
	if h.auth.Count() != n {
		t.Fatal("apps count as approvers")
	}
}

func TestDeviceLoginOutsideLimit(t *testing.T) {
	h, mux, _, _ := loginEnv(t)
	h.logins.ways()
	ok, limited := 0, 0
	for i := 0; i < loginReqOutside+5; i++ {
		ip := "203.0.113." + string(rune('1'+i%9)) + string(rune('0'+i/9))
		w, j := loginDo(t, mux, loginCall{method: "POST", path: "/api/login/request", body: map[string]any{}, ip: ip})
		switch w.Code {
		case 200:
			ok++
			h.logins.Cancel(j["id"].(string), j["ticket"].(string)) // so the open limit isn't what stops it
		case 429:
			limited++
		}
	}
	if ok != loginReqOutside || limited != 5 {
		t.Fatalf("ok %d, limited %d", ok, limited)
	}
}

func TestSignInHistoryKeepsRealOnes(t *testing.T) {
	h, _, _, _ := loginEnv(t)
	h.record(SignInRecord{Method: "password", OK: true, IP: "192.168.1.5"})
	for i := 0; i < 7; i++ {
		h.record(SignInRecord{Method: "password", IP: "203.0.113.9", Note: "wrong username or password"})
	}
	h.record(SignInRecord{Method: "password", IP: "203.0.113.9", Note: "too many attempts, try again in 30s"})
	r := h.store.Get().Login.Recent
	if len(r) != 2 || r[0].Tries != 7 || !r[1].OK {
		t.Fatalf("%+v", r)
	}
	for i := 0; i < 80; i++ {
		h.record(SignInRecord{Method: "password", IP: "198.51.100." + string(rune('0'+i%10)) + string(rune('0'+i/10)), Note: "wrong username or password"})
	}
	r = h.store.Get().Login.Recent
	if len(r) != loginFailsKept+1 || !r[len(r)-1].OK {
		t.Fatalf("%d kept, last %+v", len(r), r[len(r)-1])
	}
}
