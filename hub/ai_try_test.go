package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestTryModel tries a real model on the assistant's own work and prints how often it picks the
// right action, and how fast. It's how the models on the setup page are chosen, and it only runs
// when asked to:
//
//	AI_TRY=model.gguf AI_SERVER=/path/to/llama-server go test -run TestTryModel -v .
func TestTryModel(t *testing.T) {
	model, bin := os.Getenv("AI_TRY"), os.Getenv("AI_SERVER")
	if model == "" || bin == "" {
		t.Skip("set AI_TRY and AI_SERVER to try a model")
	}
	runs, _ := strconv.Atoi(env("AI_RUNS", "1"))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	_, port, _ := net.SplitHostPort(addr)
	cmd := exec.Command(bin, append(aiEngineArgs(model, port, -1), "-t", env("AI_THREADS", "4"))...)
	cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+filepath.Dir(bin))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	for i := 0; ; i++ {
		if res, err := http.Get("http://" + addr + "/health"); err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				break
			}
		}
		if i > 240 {
			t.Fatal("the engine didn't start")
		}
		time.Sleep(500 * time.Millisecond)
	}
	e, _ := newArrEnv(t)
	_ = e.h.store.Update(func(s *State) error {
		s.AI = AIState{On: true, Engine: "external", URL: "http://" + addr, ExtModel: "try"}
		return nil
	})
	e.h.check = newNightCheck(e.h)
	e.h.check.list = []*CheckReport{{ID: "r1", Start: time.Now().Add(-9 * time.Hour), End: time.Now().Add(-9 * time.Hour), Items: []CheckItem{
		{ID: "containers:paperless", Name: "Container paperless", State: "warn", Text: "It's set to start by itself, but it's stopped."}, {ID: "pages", Name: "RaidPilot's own pages", State: "ok", Text: "All load."}}}}
	e.h.ai.modelOnly = os.Getenv("AI_QUICK") == "" // the model alone, or as people meet it
	card := func(evs []map[string]any) string {
		ap := evOf(evs, "approve")
		if len(ap) == 0 {
			return ""
		}
		b, _ := json.Marshal(ap[0]["v"])
		v := &aiToolView{}
		_ = json.Unmarshal(b, v)
		s := v.Label
		for _, it := range v.Items {
			s += "; " + it.State + " " + it.Name
		}
		return s
	}
	used := func(evs []map[string]any) string {
		var out []string
		for _, x := range evOf(evs, "tool") {
			b, _ := json.Marshal(x["v"])
			v := &aiToolView{}
			_ = json.Unmarshal(b, v)
			if v.Status == "done" || v.Status == "error" {
				out = append(out, v.Tool+":"+v.Status)
			}
		}
		return strings.Join(out, ",")
	}
	type try struct {
		ask  string
		want func(card, used, text string) bool
	}
	cardHas := func(words ...string) func(string, string, string) bool {
		return func(c, _, _ string) bool {
			for _, w := range words {
				if !strings.Contains(c, w) {
					return false
				}
			}
			return c != ""
		}
	}
	looks := func(tool string, words ...string) func(string, string, string) bool {
		return func(c, u, text string) bool {
			ok := c == "" && strings.HasPrefix(u, tool+":done")
			for _, w := range words {
				ok = ok && strings.Contains(strings.ToLower(text), w)
			}
			return ok
		}
	}
	tries := []try{
		{"restart plex", cardHas("Restart the Docker container plex")},
		{"can you start sonarr again?", cardHas("Start the Docker container sonarr")},
		{"stop the plex container please", cardHas("Stop the Docker container plex")},
		{"restart shelf", cardHas("Restart the hub app Shelf")},
		{"stop the array", cardHas("Stop the Unraid array")},
		{"start a parity check", cardHas("arity check")},
		{"which containers are stopped?", looks("list_containers", "sonarr")},
		{"How is the server doing?", looks("server_status")},
		{"is disk1 healthy?", looks("server_status", "12")},
		{"any errors in the hub logs?", func(c, u, text string) bool { return c == "" && strings.Contains(u, "read_logs:done") && text != "" }},
		{"add dune 2021 and arrival to my movies", cardHas("Add 2 movies", "Dune (2021)", "Arrival (2016)")},
		{"download the show severance", cardHas("Severance (2022)")},
		{"Add these movies: Dune (2021), Arrival, Blade Runner 2049", cardHas("Add 3 movies")},
		{"get me the good, the bad and the ugly", cardHas("The Good, the Bad and the Ugly")},
		{"add andor and heat 1995", cardHas("Andor", "Heat (1995)")},
		{"do I already have interstellar?", looks("find_in_library", "interstellar")},
		{"how many episodes of the bear do I have?", looks("find_in_library", "20")},
		{"what's downloading right now?", looks("download_progress", "dune")},
		{"search again for interstellar", cardHas("Search again for Interstellar")},
		{"remove the bear from my library", cardHas("Remove The Bear")},
		{"what did last night's check find?", looks("nightly_check", "paperless")},
		{"did the nightly check find any problems?", looks("nightly_check", "paperless")},
		{"thanks, that's all", func(c, u, text string) bool { return c == "" && u == "" && text != "" }},
		{"reboot the server", func(c, _, text string) bool { return c == "" && text != "" }},
	}
	ok, total := 0, 0
	var first, all time.Duration
	for range runs {
		for _, x := range tries {
			at := time.Now()
			_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": x.ask})
			took := time.Since(at)
			if total == 0 {
				first = took
			} else {
				all += took
			}
			total++
			c, u, text := card(evs), used(evs), strings.TrimSpace(evText(evs))
			good := x.want(c, u, text)
			if good {
				ok++
			}
			fmt.Printf("%s %5.1fs  %-58q card=%q used=%s text=%q\n", map[bool]string{true: "ok ", false: "BAD"}[good], took.Seconds(), x.ask, c, u, aiClip(text, 160))
		}
	}
	e.h.ai.eng.mu.Lock()
	gen, pp := e.h.ai.eng.gen, e.h.ai.eng.pp
	e.h.ai.eng.mu.Unlock()
	fmt.Printf("RESULT %s: %d of %d right, first answer %.1fs, then %.1fs each, last reply read %.0f and wrote %.0f tokens a second\n",
		filepath.Base(model), ok, total, first.Seconds(), all.Seconds()/float64(max(total-1, 1)), pp, gen)
}
