package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Someone on the model that was recommended before is offered the new one: one press downloads it,
// checks it and uses it. Another model picked meanwhile stays, and so does one that only comes along.
func TestSwitchFromFormerModel(t *testing.T) {
	body := append([]byte("GGUF"), make([]byte, 1<<20)...)
	sum := sha256.Sum256(body)
	want := hex.EncodeToString(sum[:])
	var gate chan struct{}
	mux := http.NewServeMux()
	mux.HandleFunc("/model", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Linked-Etag", `"`+want+`"`)
		http.Redirect(w, r, "/file", http.StatusFound)
	})
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		if gate != nil {
			<-gate
		}
		_, _ = w.Write(body)
	})
	site := httptest.NewServer(mux)
	defer site.Close()
	was := aiCatalog
	aiCatalog = []aiModel{{ID: "new", Name: "New", File: "new.gguf", URL: site.URL + "/model", Size: int64(len(body))}}
	t.Cleanup(func() { aiCatalog = was })

	old := aiFormer[0]
	for _, m := range was {
		if m.File == old {
			t.Fatal("a model that's offered can't be a former one")
		}
	}
	for _, c := range []struct {
		name      string
		use, pick bool
		spoiled   bool
		want      string
	}{
		{"switch", true, false, false, "new.gguf"},
		{"only download", false, false, false, old},
		{"another picked meanwhile", true, true, false, "mine.gguf"},
		{"a file that isn't what the site says", true, false, true, old},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HUB_AI_MODELS", t.TempDir())
			h := testHub(t)
			h.ai = newAssistant(h, t.TempDir())
			e := h.ai.eng
			e.bin = "" // the file isn't a real model
			for _, f := range []string{old, "mine.gguf"} {
				if err := os.WriteFile(filepath.Join(e.dir, f), []byte("GGUF"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			pick := func(f string) {
				if err := h.store.Update(func(s *State) error { s.AI.Model = f; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			pick(old)
			for _, f := range e.Files() {
				if f.Former != (f.File == old) {
					t.Errorf("%s: former %v", f.File, f.Former)
				}
			}
			gate = make(chan struct{})
			want = hex.EncodeToString(sum[:])
			if c.spoiled {
				want = hex.EncodeToString(make([]byte, 32))
			}
			if err := e.Download("new", c.use); err != nil {
				t.Fatal(err)
			}
			if c.pick {
				pick("mine.gguf")
			}
			if m := h.store.Get().AI.Model; m == "new.gguf" {
				t.Error("switched before the file was there")
			}
			close(gate)
			for end := time.Now().Add(10 * time.Second); !e.DownloadState().Done && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
			if d := e.DownloadState(); !d.Done || (d.Err != "") != c.spoiled {
				t.Fatalf("%+v", d)
			}
			if m := h.store.Get().AI.Model; m != c.want {
				t.Errorf("the assistant uses %s, not %s", m, c.want)
			}
			if _, err := os.Stat(filepath.Join(e.dir, old)); err != nil {
				t.Errorf("the old file is gone: %v", err)
			}
		})
	}
}
