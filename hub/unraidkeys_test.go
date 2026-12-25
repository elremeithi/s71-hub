package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestUnraidRights(t *testing.T) {
	viewer := unraidRightsOf([]string{"VIEWER"}, nil)
	if !viewer.may("DOCKER", 'r') || viewer.may("DOCKER", 'u') || viewer.may("API_KEY", 'r') {
		t.Fatalf("viewer: %v", viewer)
	}
	if r := unraidRightsOf([]string{"GUEST"}, nil); len(r) != 0 {
		t.Fatalf("guest: %v", r)
	}
	if r := unraidRightsOf([]string{"ADMIN"}, nil); !r.may("API_KEY", 'c') || !r.may("ANYTHING", 'd') {
		t.Fatalf("admin: %v", r)
	}
	// "own" rights open nothing in Unraid, and both spellings of an action are in use
	r := unraidRightsOf(nil, []unraidPerm{{"DOCKER", []string{"READ_ANY", "UPDATE_OWN"}}, {"VMS", []string{"update:any"}}})
	if !r.may("DOCKER", 'r') || r.may("DOCKER", 'u') || !r.may("VMS", 'u') {
		t.Fatalf("single permissions: %v", r)
	}
}

// The rights the Settings card tells people to give.
var (
	advisedDisplay = unraidRightsOf([]string{"VIEWER"}, nil)
	advisedChanges = []unraidPerm{
		{"DOCKER", []string{"READ_ANY", "UPDATE_ANY", "DELETE_ANY"}}, {"VMS", []string{"READ_ANY", "UPDATE_ANY"}}, {"ARRAY", []string{"READ_ANY", "UPDATE_ANY"}},
		{"NOTIFICATIONS", []string{"READ_ANY", "CREATE_ANY", "UPDATE_ANY", "DELETE_ANY"}}, {"ME", []string{"READ_ANY"}},
	}
)

func TestUnraidKeyJudged(t *testing.T) {
	judge := func(use string, r unraidRights) unraidKeyView {
		v := unraidKeyView{Use: use}
		v.judge(r)
		return v
	}
	if v := judge("read", advisedDisplay); v.Level != "read" || len(v.More)+len(v.Missing) != 0 || v.Root {
		t.Errorf("the advised display key is complained about: %+v", v)
	}
	if v := judge("change", unraidRightsOf(nil, advisedChanges)); v.Level != "change" || len(v.More)+len(v.Missing) != 0 || len(v.Extra) != 3 || v.Root {
		t.Errorf("the advised key for changes is complained about: %+v", v)
	}
	if v := judge("all", unraidRightsOf([]string{"ADMIN"}, nil)); v.Level != "admin" || len(v.More) != 1 || len(v.Missing) != 0 || !v.Root {
		t.Errorf("admin: %+v", v)
	}
	// a display key that can change things, and one that can change something the hub never touches
	v := judge("read", unraidRightsOf([]string{"VIEWER"}, []unraidPerm{{"DOCKER", []string{"UPDATE_ANY"}}, {"FLASH", []string{"UPDATE_ANY"}}}))
	if v.Level != "change" || !slices.Equal(v.More, []string{"change containers", "change flash"}) {
		t.Errorf("display key with more: %+v", v)
	}
	if v := judge("change", unraidRightsOf(nil, append([]unraidPerm{{"CONFIG", []string{"UPDATE_ANY"}}, {"API_KEY", []string{"CREATE_ANY", "READ_ANY"}}}, advisedChanges...))); !v.Root || !slices.Contains(v.More, "change API keys") {
		t.Errorf("key that installs plugins and makes keys: %+v", v)
	}
	if v := judge("change", unraidRightsOf([]string{"VIEWER"}, nil)); len(v.Missing) != 4 {
		t.Errorf("a key for changes that can't: %+v", v)
	}
}

func TestUnraidKeySplitAndCard(t *testing.T) {
	const view, act = "VIEWKEYVIEWKEY", "ACTKEYACTKEYACT"
	var mu sync.Mutex
	used := map[string][]string{} // key -> queries
	us := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var q struct{ Query string }
		_ = json.Unmarshal(b, &q)
		k := r.Header.Get("x-api-key")
		mu.Lock()
		used[k] = append(used[k], strings.Fields(q.Query)[0])
		mu.Unlock()
		switch {
		case strings.Contains(q.Query, "me {") && k == view:
			_, _ = w.Write([]byte(`{"data":{"me":{"name":"RaidPilot display","roles":["VIEWER"],"permissions":[]}}}`))
		case strings.Contains(q.Query, "me {"):
			_, _ = w.Write([]byte(`{"errors":[{"message":"Forbidden resource"}],"data":null}`))
		default:
			_, _ = w.Write([]byte(`{"data":{}}`))
		}
	}))
	defer us.Close()
	t.Setenv("UNRAID_URL", us.URL)
	t.Setenv("UNRAID_API_KEY", view)
	t.Setenv("UNRAID_ACTION_API_KEY", act)
	h := testHub(t)
	var err error
	if h.auth, err = newAuth(h.cfg, filepath.Join(h.cfg.ConfigDir, "sessions.json")); err != nil {
		t.Fatal(err)
	}
	h.guard = newGuard(newSampler())

	var out struct{}
	// reads go out with the one, changes with the other
	if err := h.unraidGQL(t.Context(), " query { online }", nil, &out); err != nil {
		t.Fatal(err)
	}
	if err := h.unraidGQL(t.Context(), "{ online }", nil, &out); err != nil {
		t.Fatal(err)
	}
	if err := h.unraidGQL(t.Context(), "\n mutation { archiveAll { unread { total } } }", nil, &out); err != nil {
		t.Fatal(err)
	}
	if err := h.guard.notify("s", "d"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(used[view], " ") + "|" + strings.Join(used[act], " "); got != "query {|mutation mutation" {
		t.Fatalf("keys used for: %s", got)
	}

	mux := http.NewServeMux()
	h.unraidRoutes(mux)
	ask := func(app bool) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/unraid/keys", nil)
		if app {
			tok, _ := h.auth.NewAppSession(r, "phone", "clip")
			r.Header.Set("Authorization", "Bearer "+tok)
		} else {
			w := httptest.NewRecorder()
			h.auth.NewSession(w, r)
			for _, c := range w.Result().Cookies() {
				r.AddCookie(c)
			}
		}
		mux.ServeHTTP(rec, r)
		return rec
	}
	rec := ask(false)
	body := rec.Body.String()
	if rec.Code != 200 || strings.Contains(body, view) || strings.Contains(body, act) {
		t.Fatalf("card: %d %s", rec.Code, body)
	}
	var d struct {
		Set, Split, Same bool
		Keys             []unraidKeyView
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &d)
	if !d.Set || !d.Split || d.Same || len(d.Keys) != 2 || d.Keys[0].Name != "RaidPilot display" || d.Keys[0].Level != "read" || !strings.Contains(d.Keys[1].Error, "Me: read") {
		t.Fatalf("card: %s", body)
	}
	if rec := ask(true); rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "display") {
		t.Fatalf("an app sees the keys: %d %s", rec.Code, rec.Body)
	}

	// the one key does all of it
	h.guard.actKey = ""
	if h.guard.unraidKeyFor("mutation { x }") != view {
		t.Fatal("a single key must keep making the changes")
	}
}
