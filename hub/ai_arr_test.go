package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeArr is a Radarr and a Sonarr with a small catalogue to look titles up in.
type fakeArr struct {
	mu     sync.Mutex
	got    []string         // what was changed: "POST /movie Dune 2021 q4 /movies"
	added  []map[string]any // the bodies of what was added
	movies []map[string]any
	shows  []map[string]any
	lib    map[string][]map[string]any // radarr | sonarr
	refuse string                      // adding this title fails
}

func mv(tmdb int, title string, year, votes int) map[string]any {
	return map[string]any{"title": title, "year": year, "tmdbId": tmdb, "ratings": map[string]any{"imdb": map[string]any{"votes": votes}},
		"images":           []any{map[string]any{"coverType": "poster", "remoteUrl": fmt.Sprintf("https://image.tmdb.org/t/p/original/%d.jpg", tmdb)}},
		"qualityProfileId": 0, "titleSlug": strconv.Itoa(tmdb)}
}

func tv(tvdb int, title string, year, votes int) map[string]any {
	return map[string]any{"title": title, "year": year, "tvdbId": tvdb, "network": "TV", "ratings": map[string]any{"votes": votes}, "seasons": []any{}}
}

func with(m map[string]any, kv ...any) map[string]any {
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

func newFakeArr() *fakeArr {
	return &fakeArr{
		movies: []map[string]any{mv(1, "Dune", 2021, 800000), mv(2, "Dune", 1984, 170000), mv(3, "Arrival", 2016, 700000), mv(4, "The Arrival", 1996, 40000),
			mv(5, "Blade Runner 2049", 2017, 600000), mv(6, "Blade Runner", 1982, 800000), mv(7, "Heat", 1995, 700000), mv(8, "Heat", 1986, 9000),
			mv(9, "Amélie", 2001, 700000), mv(10, "The Good, the Bad and the Ugly", 1966, 800000), mv(11, "Fargo", 1996, 700000),
			with(mv(12, "Spirited Away", 2001, 800000), "originalTitle", "千と千尋の神隠し"), mv(13, "Interstellar", 2014, 2000000)},
		shows: []map[string]any{tv(101, "Severance", 2022, 200000), tv(102, "Shōgun (2024)", 2024, 200000), tv(103, "Shogun", 1980, 9000),
			tv(104, "Fargo", 2014, 400000), tv(105, "The Bear", 2022, 200000), tv(106, "Andor", 2022, 200000)},
		lib: map[string][]map[string]any{
			"radarr": {with(mv(13, "Interstellar", 2014, 0), "id", 50, "hasFile", true, "monitored", true, "isAvailable", true, "qualityProfileId", 4, "path", "/data/movies/Interstellar (2014)", "sizeOnDisk", 20e9, "minimumAvailability", "announced")},
			"sonarr": {with(tv(105, "The Bear", 2022, 0), "id", 60, "monitored", true, "qualityProfileId", 1, "path", "/tv/The Bear", "statistics", map[string]any{"episodeFileCount": 20, "episodeCount": 28, "sizeOnDisk": 40e9})},
		},
	}
}

func (f *fakeArr) handler(svc string) http.Handler {
	cat, item, id := &f.movies, "/movie", "tmdbId"
	if svc == "sonarr" {
		cat, item, id = &f.shows, "/series", "tvdbId"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("X-Api-Key") != svc+"-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/api/v3")
		say := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		body := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case p == "/qualityprofile":
			say([]any{map[string]any{"id": 1, "name": "Any"}, map[string]any{"id": 4, "name": "HD-1080p"}})
		case p == "/rootfolder" && svc == "radarr":
			say([]any{map[string]any{"path": "/old", "freeSpace": 5e9}, map[string]any{"path": "/data/movies", "freeSpace": 900e9}})
		case p == "/rootfolder":
			say([]any{map[string]any{"path": "/tv", "freeSpace": 900e9}})
		case p == item+"/lookup/tmdb":
			for _, t := range *cat {
				if fmt.Sprint(t["tmdbId"]) == r.URL.Query().Get("tmdbId") {
					say(t)
					return
				}
			}
			w.WriteHeader(404)
		case p == item+"/lookup":
			term := strings.ToLower(r.URL.Query().Get("term"))
			out := []any{}
			for _, t := range *cat {
				switch {
				case term == "tmdb:"+fmt.Sprint(t["tmdbId"]), term == "tvdb:"+fmt.Sprint(t["tvdbId"]), term == "imdb:tt0000"+fmt.Sprintf("%03d", t[id]):
					out = append(out, t)
				case !strings.Contains(term, ":"):
					words := strings.Fields(arrNorm(term))
					if n := len(words); n > 1 && words[n-1] == fmt.Sprint(t["year"]) {
						words = words[:n-1]
					}
					name := " " + arrNorm(t["title"].(string)) + " "
					if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, " "+w+" ") }) {
						out = append(out, t)
					}
				}
			}
			say(out)
		case p == item && r.Method == http.MethodGet:
			say(f.lib[svc])
		case p == item && r.Method == http.MethodPost:
			if body["title"] == f.refuse {
				w.WriteHeader(400)
				say([]any{map[string]any{"errorMessage": "Path is already in use"}})
				return
			}
			f.got = append(f.got, fmt.Sprintf("POST %s %v %v q%v %v", item, body["title"], body["year"], body["qualityProfileId"], body["rootFolderPath"]))
			f.added = append(f.added, body)
			w.WriteHeader(201)
			say(body)
		case p == "/queue":
			if svc == "sonarr" {
				say(map[string]any{"totalRecords": 0, "records": []any{}})
				return
			}
			say(map[string]any{"totalRecords": 1, "records": []any{map[string]any{"title": "Dune.2021.1080p", "status": "downloading", "size": 10e9, "sizeleft": 4e9, "timeleft": "00:12:00", "movie": map[string]any{"title": "Dune", "year": 2021}}}})
		case p == "/calendar", p == "/health":
			say([]any{})
		case p == "/languageprofile":
			w.WriteHeader(404)
		case strings.HasPrefix(p, item+"/") && r.Method == http.MethodGet:
			say(f.lib[svc][0])
		default:
			f.got = append(f.got, strings.TrimSpace(fmt.Sprintf("%s %s %s %v", r.Method, p, r.URL.RawQuery, cmpAny(body["name"], body["monitored"]))))
			say(map[string]any{})
		}
	})
}

func cmpAny(vs ...any) any {
	for _, v := range vs {
		if v != nil {
			return v
		}
	}
	return ""
}

func (f *fakeArr) did() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

func newArrEnv(t testing.TB) (*aiEnv, *fakeArr) {
	e, f := newAIEnv(t), newFakeArr()
	setArr(t, e, f)
	return e, f
}

func setArr(t testing.TB, e *aiEnv, f *fakeArr) {
	rs, ss := httptest.NewServer(f.handler("radarr")), httptest.NewServer(f.handler("sonarr"))
	t.Cleanup(rs.Close)
	t.Cleanup(ss.Close)
	b, _ := json.Marshal([]ArrServer{{ID: "s1", Name: "Home", Radarr: &ArrConn{URL: rs.URL, Key: "radarr-key"}, Sonarr: &ArrConn{URL: ss.URL, Key: "sonarr-key"}}})
	_ = os.MkdirAll(filepath.Dir(e.h.arrdeck.path), 0o755)
	if err := os.WriteFile(e.h.arrdeck.path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if !arrOn(e.h) {
		t.Fatal("ArrDeck has Radarr and Sonarr, so the assistant should offer them")
	}
}

// cardOf is the approval card in a reply, as the page gets it.
func cardOf(t *testing.T, evs []map[string]any) *aiToolView {
	t.Helper()
	ap := evOf(evs, "approve")
	if len(ap) != 1 {
		t.Fatalf("no approval card: %v", evs)
	}
	b, _ := json.Marshal(ap[0]["v"])
	v := &aiToolView{}
	_ = json.Unmarshal(b, v)
	return v
}

func lines(v *aiToolView) []string {
	var out []string
	for _, it := range v.Items {
		out = append(out, fmt.Sprintf("%s %v %s", it.State, it.On, it.Name))
	}
	return out
}

func ticked(v *aiToolView) *aiPicks {
	p := &aiPicks{}
	for _, it := range v.Items {
		if it.On {
			p.On = append(p.On, it.ID)
		}
	}
	return p
}

func chatID(evs []map[string]any) string { return evOf(evs, "chat")[0]["v"].(string) }

func TestArrReadsLists(t *testing.T) {
	type w = arrWant
	show := func(ws []w) []string {
		var out []string
		for _, x := range ws {
			out = append(out, strings.TrimSpace(fmt.Sprintf("%s|%d|%s|%s", x.Title, x.Year, x.Kind, x.Term)))
		}
		return out
	}
	for name, c := range map[string]struct {
		in   string
		want []string
	}{
		"bullets, years, numbers": {"Add these movies please:\n1. Dune (2021)\n2) Arrival - 2016\n- [ ] Heat [1995]\n* \"Amélie\"\n12 Angry Men\n3:10 to Yuma (2007)\n\nThanks!",
			[]string{"Dune|2021|movie|", "Arrival|2016|movie|", "Heat|1995|movie|", "Amélie|0|movie|", "12 Angry Men|0|movie|", "3:10 to Yuma|2007|movie|"}},
		"headings":         {"Movies:\nDune\nArrival\nTV shows\nSeverance S01-S02\nThe Bear (2022–present)", []string{"Dune|0|movie|", "Arrival|0|movie|", "Severance|0|show|", "The Bear|2022|show|"}},
		"seasons, ratings": {"download\nSeverance season 2\nAndor (TV Series)\nInterstellar 4K 8.7/10\nFargo (movie)", []string{"download|0||", "Severance|0|show|", "Andor|0|show|", "Interstellar|0||", "Fargo|0|movie|"}},
		"links": {"https://www.imdb.com/title/tt1160419/\nhttps://www.themoviedb.org/tv/95396-severance\nArrival https://www.imdb.com/title/tt2543164/?ref_=x",
			[]string{"|0||imdb:tt1160419", "|0|show|tmdb:95396", "Arrival|0||imdb:tt2543164"}},
		"a table":     {"Title\tYear\tRating\nDune\t2021\t8.0\nArrival\t2016\t7.9", []string{"Title|0||", "Dune|2021||", "Arrival|2016||"}},
		"a question":  {"How is the server doing?", nil},
		"a log":       {"What is this?\nDec 25 10:11:12 tower kernel: hello\nDec 25 10:11:13 tower kernel: there", nil},
		"one title":   {"Add Dune", nil},
		"asked below": {"The Truman Show\nDune\ncan you add these movies", []string{"The Truman Show|0|movie|", "Dune|0|movie|"}},
		"number ends": {"add these\nBlade Runner 2049\nBlade Runner", []string{"Blade Runner|2049||", "Blade Runner|0||"}},
	} {
		if got := show(arrList(c.in)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	for msg, want := range map[string]bool{
		"Add these movies:\nDune\nArrival": true, "Dune\nArrival\ncan you please download these": true, "please add to radarr:\n- Dune\n- Heat": true,
		"Dune\nArrival": false, "Remove these movies:\nDune\nArrival": false, "Which of these do I have?\nDune\nArrival": false,
	} {
		if q := arrQuick(t.Context(), nil, msg); (q != nil && len(q.Args) == 0) != want {
			t.Errorf("%q: started by itself: %v, want %v", msg, !want, want)
		}
	}
}

// Plain requests start at once, without the model. Anything less than certain is left to it.
func TestAssistantQuickSay(t *testing.T) {
	e, _ := newArrEnv(t)
	e.h.ai.modelOnly = false
	for msg, want := range map[string]string{
		"reboot the server":                 "I can't restart the server",
		"Can you shut down my NAS please?":  "I can't shut down the server",
		"restart unraid":                    "I can't restart the server",
		"start the server":                  "",
		"stop the server from overheating":  "",
		"restart plex":                      "",
		"why did the server restart?":       "",
		"restart the server container":      "",
		"stop the media server":             "",
		"how do I shut down the server?":    "",
		"restart the minecraft server":      "",
		"turn off the server room's lights": "",
	} {
		if got := e.h.ai.quickSay(msg); (want == "") != (got == "") || !strings.HasPrefix(got, want) {
			t.Errorf("%q: %q, want %q", msg, got, want)
		}
	}
}

func TestAssistantQuick(t *testing.T) {
	e, _ := newArrEnv(t)
	e.h.ai.modelOnly = false
	tools, _ := e.h.ai.offered()
	for msg, want := range map[string]string{
		"restart plex": `container {"action":"restart","name":"plex"}`,
		"Hey, can you please start the Sonarr container again?": `container {"action":"start","name":"sonarr"}`,
		"shut down plex":                              `container {"action":"stop","name":"plex"}`,
		"stop the array":                              `array {"action":"stop"}`,
		"start a parity check please":                 `parity_check {"action":"start"}`,
		"stop the parity check":                       `parity_check {"action":"cancel"}`,
		"restart shelf":                               `restart_app {"app":"shelf"}`,
		"restart plexx":                               "",
		"restart plex and sonarr":                     "",
		"restart the server":                          "",
		"why did plex stop?":                          "",
		"turn off the kitchen lights":                 "",
		"add dune 2021 and arrival to my movies":      `add_titles {"titles":["dune 2021 and arrival"]}`,
		"download the show severance":                 `add_titles {"titles":["severance"]}`,
		"Please add: Dune, Heat":                      "",
		"Add these movies: Dune (2021), Arrival":      `add_titles {"titles":["Dune (2021), Arrival"]}`,
		"get me the good, the bad and the ugly":       "",
		"get me the movie heat":                       `add_titles {"titles":["heat"]}`,
		"can you grab andor for me in sonarr, thanks": `add_titles {"titles":["andor"]}`,
		"add apocalypse now":                          `add_titles {"titles":["apocalypse now"]}`,
		"add hello, dolly!":                           `add_titles {"titles":["hello, dolly"]}`,
		"add just go with it":                         `add_titles {"titles":["just go with it"]}`,
		"download the logs":                           "",
		"get the server status":                       "",
		"add that movie with al pacino":               "",
		"add the best movies of 2020":                 "",
		"do I have interstellar?":                     `find_in_library {"title":"interstellar"}`,
		"do i already have the show the bear":         `find_in_library {"title":"the bear"}`,
		"do I have heat?":                             "",
		"do I have any errors?":                       "",
		"what's downloading right now?":               `download_progress {"what":"downloading"}`,
		"what's coming out this week?":                `download_progress {"what":"upcoming"}`,
		"search again for interstellar":               `title_action {"action":"search","title":"interstellar"}`,
		"remove the bear from my library":             `title_action {"action":"remove","title":"the bear"}`,
		"search the logs for errors":                  "",
		"How is the server doing?":                    "",
	} {
		c := &aiChat{Tools: map[string]*aiToolView{}}
		got := ""
		if call, _ := e.h.ai.quick(t.Context(), c, tools, msg); call != nil {
			got = call.Function.Name + " " + call.Function.Arguments
		}
		if got != want {
			t.Errorf("%q: %s, want %s", msg, got, want)
		}
	}
	// It ends with the hub's own words: no model anywhere.
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "restart plex"})
	v := cardOf(t, evs)
	_, evs = e.post(t, "/api/ai/approve", map[string]any{"chat": chatID(evs), "id": v.ID, "ok": true})
	if s := evText(evs); s != "Done: restart plex." {
		t.Fatalf("%q", s)
	}
	if _, evs = e.post(t, "/api/ai/chat", map[string]any{"text": "do i have interstellar?"}); !strings.Contains(evText(evs), "Interstellar (2014), movie: downloaded, 18.6GB") {
		t.Fatalf("%q", evText(evs))
	}
	if len(e.eng.got) != 0 {
		t.Fatal("the model was asked")
	}
}

// The model picks something the user never spoke of, or the opposite of what they said.
func TestAssistantUsersWordsCount(t *testing.T) {
	e, _ := newArrEnv(t)
	e.eng.add(`parity_check {"action":"start"}`, "No errors.")
	if _, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "any errors in the hub logs?"}); len(evOf(evs, "approve")) != 0 {
		t.Fatal("offered a parity check nobody asked for")
	}
	e.eng.add(`container {"name":"plex","action":"stop"}`)
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "plex hangs, restart it"})
	if v := cardOf(t, evs); v.Label != "Restart the Docker container plex" {
		t.Fatalf("%q", v.Label)
	}
}

// What the user wants, from what the model passed on and what they wrote.
func TestArrWanted(t *testing.T) {
	for _, c := range []struct {
		said   []string
		titles []any
		want   string
		own    bool
	}{
		{[]string{"add the truman show"}, []any{"The Truman Show"}, "The Truman Show|", true},
		{[]string{"add the show severance"}, []any{"add the show severance"}, "the show severance|", true},
		{[]string{"add the show severance"}, []any{"Severance"}, "Severance|show", true},
		{[]string{"add that sea movie"}, []any{"Jaws"}, "Jaws|movie", false},
		{[]string{"add andor and heat 1995"}, []any{"Andor", "Heat", "1995"}, "Andor| Heat|", true},
		{[]string{"add 1917 and heat"}, []any{"1917", "Heat"}, "1917| Heat|", true},
		{[]string{"add those movies", "Dune\nArrival"}, nil, "Dune|movie Arrival|movie", true},
		{[]string{"add these shows: Andor, Severance"}, nil, "Andor|show Severance|show", true},
	} {
		ws, own := arrWanted(aiArgs{"titles": c.titles}, c.said)
		var got []string
		for _, w := range ws {
			got = append(got, w.Title+"|"+w.Kind)
		}
		if strings.Join(got, " ") != c.want || own != c.own {
			t.Errorf("%q: %q %v", c.said, got, own)
		}
	}
}

// A small model sometimes writes an action as text. It counts as one, with the same approval,
// and the page never shows the code.
func TestAssistantWrittenCall(t *testing.T) {
	e, _ := newArrEnv(t)
	for _, s := range []string{`{"name": "container", "arguments": {"name": "plex", "action": "restart"}}`,
		"<tool_call>\n{\"name\": \"container\", \"arguments\": \"{\\\"name\\\": \\\"plex\\\", \\\"action\\\": \\\"restart\\\"}\"}\n</tool_call>",
		"```json\n{\"name\": \"container\", \"parameters\": {\"name\": \"plex\", \"action\": \"restart\"}}\n```"} {
		e.eng.add(s)
		_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "restart plex"})
		if v := cardOf(t, evs); v.Label != "Restart the Docker container plex" || evText(evs) != "" {
			t.Fatalf("%s: %+v %q", s, v, evText(evs))
		}
	}
	for _, s := range []string{`{"name": "format_disk", "arguments": {}}`, `{"a": 1} is what the file says`, "```\nls\n```"} {
		e.eng.add(s)
		if _, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "restart plex"}); evText(evs) != s {
			t.Fatalf("other text is shown as it is: %q", evText(evs))
		}
	}
}

// A pasted list goes to Radarr and Sonarr without the model: looked up, shown, changed on the
// card, and added in one go.
func TestArrAddsAPastedList(t *testing.T) {
	e, f := newArrEnv(t)
	e.h.ai.modelOnly = false
	code, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "Add these movies and shows:\n- Dune (2021)\n- Dune 1984\n- Blade Runner 2049\n- Interstellar\n- amelie\n- Fargo\n- Severance S01\n- The Bear\n- Dune (2021)\n- Zzyzx Nothing"})
	if code != 200 {
		t.Fatal(code)
	}
	e.eng.mu.Lock()
	asked := len(e.eng.got)
	e.eng.mu.Unlock()
	if asked != 0 {
		t.Fatal("a pasted list needs no model")
	}
	v := cardOf(t, evs)
	want := []string{"new true Dune (2021)", "new true Dune (1984)", "new true Blade Runner 2049 (2017)", "have false Interstellar (2014)", "new true Amélie (2001)",
		"check true Fargo (1996)", "new true Severance (2022)", "have false The Bear (2022)", "none false Zzyzx Nothing"}
	if got := lines(v); !reflect.DeepEqual(got, want) {
		t.Fatalf("card:\n got %q\nwant %q", got, want)
	}
	if v.Label != "Add 5 movies and 1 show" || v.Level != "approve" || v.Items[0].Image != "https://image.tmdb.org/t/p/w92/1.jpg" {
		t.Fatalf("card: %+v", v)
	}
	// Quality and folder start at what most of the library uses.
	opts := map[string]string{}
	for _, o := range v.Options {
		opts[o.ID] = o.Value
	}
	if !reflect.DeepEqual(opts, map[string]string{"arr.s1.radarr.quality": "4", "arr.s1.radarr.folder": "/data/movies", "arr.s1.sonarr.quality": "1", "arr.s1.sonarr.folder": "/tv"}) {
		t.Fatalf("options: %v", opts)
	}
	if len(f.did()) != 0 {
		t.Fatal("nothing is added before it's approved")
	}
	id := chatID(evs)
	if code, _ := e.post(t, "/api/ai/approve", map[string]any{"chat": id, "id": v.ID, "ok": true}); code != 400 {
		t.Fatal("a card with a list needs its ticks")
	}
	// Leave one out, take the show Fargo instead of the movie, another quality. What the card
	// didn't offer is ignored.
	p := ticked(v)
	p.On = append(slices.DeleteFunc(p.On, func(s string) bool { return s == v.Items[1].ID }), v.Items[3].ID, "t99")
	p.Pick = map[string]string{v.Items[5].ID: "show-104", v.Items[0].ID: "movie-999"}
	p.Options = map[string]string{"arr.s1.radarr.quality": "1", "arr.s1.radarr.folder": "/etc"}
	_, evs = e.post(t, "/api/ai/approve", map[string]any{"chat": id, "id": v.ID, "ok": true, "picks": p})
	if got := f.did(); !reflect.DeepEqual(got, []string{"POST /movie Dune 2021 q1 /data/movies", "POST /movie Blade Runner 2049 2017 q1 /data/movies",
		"POST /movie Amélie 2001 q1 /data/movies", "POST /series Fargo 2014 q1 /tv", "POST /series Severance 2022 q1 /tv"}) {
		t.Fatalf("added: %q", got)
	}
	text := evText(evs)
	if !strings.HasPrefix(text, "Added 3 movies and 2 shows") || !strings.Contains(text, "Already in your library: Interstellar (2014), The Bear (2022)") ||
		!strings.Contains(text, "Not found: Zzyzx Nothing") || !strings.Contains(text, "Left out: Dune (1984)") {
		t.Fatalf("answer: %q", text)
	}
	b, _ := json.Marshal(f.added[0])
	for _, s := range []string{`"searchForMovie":true`, `"monitored":true`, `"minimumAvailability":"announced"`, `"tmdbId":1`} {
		if !strings.Contains(string(b), s) {
			t.Fatalf("movie is missing %s: %s", s, b)
		}
	}
	if b, _ = json.Marshal(f.added[3]); !strings.Contains(string(b), `"searchForMissingEpisodes":true`) || !strings.Contains(string(b), `"seasonFolder":true`) {
		t.Fatalf("show: %s", b)
	}
	// The next card starts with the quality chosen now.
	_, evs = e.post(t, "/api/ai/chat", map[string]any{"chat": id, "text": "Add these movies\nHeat\nSpirited Away\nShogun"})
	if v = cardOf(t, evs); v.Options[0].Value != "1" || v.Options[1].Value != "/data/movies" {
		t.Fatalf("the last choice wasn't kept: %+v", v.Options)
	}
	if got := lines(v)[2]; got != "none false Shogun" {
		t.Fatalf("a show in a list of movies: %q", got)
	}
	if e.h.store.Get().AI.Picks["arr.s1.radarr.folder"] == "/etc" {
		t.Fatal("only what the hub offered can be chosen")
	}
}

// Asked in a sentence, the model names the titles. Those the user never said always wait for
// approval, whatever the setting.
func TestArrAddsFromASentence(t *testing.T) {
	e, f := newArrEnv(t)
	_ = e.h.store.Update(func(s *State) error { s.AI.Levels = map[string]string{"add_titles": "auto"}; return nil })
	e.eng.add(`add_titles {"titles":["Dune (2021)","Arrival"]}`)
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "add dune 2021 and arrival to my movies"})
	if got := f.did(); len(got) != 2 || !strings.Contains(evText(evs), "Added 2 movies") {
		t.Fatalf("said by the user and set to run by itself: %q %q", got, evText(evs))
	}
	e.eng.add(`add_titles {"titles":["Heat"]}`)
	_, evs = e.post(t, "/api/ai/chat", map[string]any{"text": "add that pacino and de niro movie"})
	v := cardOf(t, evs)
	if len(f.did()) != 2 || lines(v)[0] != "new true Heat (1995)" {
		t.Fatalf("the model's own idea waits: %q", lines(v))
	}
	// Uncertain ones aren't added unseen.
	e.eng.add(`add_titles {"titles":["Fargo","Severance"]}`)
	_, evs = e.post(t, "/api/ai/chat", map[string]any{"text": "add fargo and severance"})
	if got := f.did(); len(got) != 3 || !strings.Contains(evText(evs), "not sure which one you mean: Fargo") {
		t.Fatalf("%q %q", got, evText(evs))
	}
	// Titles the model forgot are taken from the user's words.
	e.eng.add(`add_titles {}`)
	_, evs = e.post(t, "/api/ai/chat", map[string]any{"text": "Add to radarr: Spirited Away, Interstellar"})
	if got := f.did(); len(got) != 4 || !strings.Contains(evText(evs), "Already in your library: Interstellar") {
		t.Fatalf("%q %q", got, evText(evs))
	}
	e.eng.add(`add_titles {"titles":["shogun"]}`)
	_, evs = e.post(t, "/api/ai/chat", map[string]any{"text": "add the show shogun"})
	if got := f.did(); len(got) != 5 || !strings.Contains(got[4], "Shōgun (2024)") {
		t.Fatalf("the far better known of two: %q", got)
	}
	// Two titles the model passed on as one, with the request in front.
	e.eng.add(`add_titles {"titles":["add andor and blade runner"]}`)
	_, evs = e.post(t, "/api/ai/chat", map[string]any{"text": "add andor and blade runner"})
	if got := f.did(); len(got) != 7 || !strings.Contains(got[5]+got[6], "Andor 2022") || !strings.Contains(got[5]+got[6], "Blade Runner 1982") {
		t.Fatalf("%q %q", got, evText(evs))
	}
	e.eng.add(`add_titles {"titles":["Interstellar"]}`)
	_, evs = e.post(t, "/api/ai/chat", map[string]any{"text": "add interstellar"})
	if s := evText(evs); s != "Interstellar (2014) is already in your library (downloaded)." || len(f.did()) != 7 {
		t.Fatalf("%q", s)
	}
}

func TestArrProblems(t *testing.T) {
	e, f := newArrEnv(t)
	e.h.ai.modelOnly = false
	f.refuse = "Dune"
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "Add these movies:\nDune (2021)\nArrival"})
	v := cardOf(t, evs)
	_, evs = e.post(t, "/api/ai/approve", map[string]any{"chat": chatID(evs), "id": v.ID, "ok": true, "picks": ticked(v)})
	if s := evText(evs); !strings.HasPrefix(s, "Added 1 movie ") || !strings.Contains(s, "Not added: Dune (2021). Path is already in use") {
		t.Fatalf("%q", s)
	}
	// More than fits on a card: the rest is said, not dropped in silence.
	var b strings.Builder
	b.WriteString("Add these movies:\n")
	for i := range arrMost + 5 {
		fmt.Fprintf(&b, "Movie number %d of nothing\n", i)
	}
	_, evs = e.post(t, "/api/ai/chat", map[string]any{"text": b.String()})
	if s := evText(evs); !strings.Contains(s, "the last 5 titles weren't looked at") {
		t.Fatalf("%q", s)
	}
	// A wrong key is told as it is.
	c := e.h.arrdeck.srv
	c[0].Radarr.Key = "wrong"
	e.eng.add("Radarr refuses the key.")
	_, evs = e.post(t, "/api/ai/chat", map[string]any{"text": "Add these movies:\nDune (2021)\nArrival"})
	if !strings.Contains(fmt.Sprint(evs), "refused the API key") {
		t.Fatalf("%v", evs)
	}
	// Without ArrDeck, the model isn't told about any of it.
	_ = os.WriteFile(e.h.arrdeck.path, []byte("[]"), 0o600)
	e.h.arrdeck.load()
	if ts, _ := e.h.ai.offered(); slices.ContainsFunc(ts, func(t *aiTool) bool { return t.Need == "arr" }) || strings.Contains(e.h.aiSystem(), "add_titles") {
		t.Fatal("offered without Radarr or Sonarr")
	}
}

func TestArrLooksAfterTitles(t *testing.T) {
	e, f := newArrEnv(t)
	for _, c := range []struct{ call, want string }{
		{`find_in_library {"title":"interstellar"}`, "Interstellar (2014), movie: downloaded, 18.6GB"},
		{`find_in_library {"title":"the bear"}`, "20 of 28 episodes"},
		{`find_in_library {"title":"Dune"}`, "not in the library"},
		{`find_in_library {}`, "Movies: 1, 1 downloaded"},
		{`download_progress {"what":"downloading"}`, "Dune (2021): downloading, 60% of"},
		{`download_progress {"what":"upcoming"}`, "Nothing comes out"},
		{`download_progress {"what":"problems"}`, "report no problems"},
	} {
		e.eng.add(c.call, "ok")
		_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": "tell me"})
		if ts := evOf(evs, "tool"); len(ts) == 0 || !strings.Contains(fmt.Sprint(ts[len(ts)-1]), c.want) {
			t.Errorf("%s: %v", c.call, evs)
		}
	}
	for _, c := range []struct{ text, call, label, want string }{
		{"search for interstellar again", `title_action {"title":"Interstellar","action":"search"}`, "Search again for Interstellar (2014)", "POST /command  MoviesSearch"},
		{"stop following the bear", `title_action {"title":"The Bear","action":"unfollow"}`, "Stop following The Bear (2022)", "PUT /series/60  false"},
		{"remove interstellar", `title_action {"title":"Interstellar","action":"remove"}`, "Its files stay on the disk", "DELETE /movie/50 deleteFiles=false"},
	} {
		e.eng.add(c.call)
		_, evs := e.post(t, "/api/ai/chat", map[string]any{"text": c.text})
		v := cardOf(t, evs)
		if !strings.Contains(v.Label, c.label) {
			t.Fatalf("%s: %q", c.text, v.Label)
		}
		e.eng.add("Done.")
		_, _ = e.post(t, "/api/ai/approve", map[string]any{"chat": chatID(evs), "id": v.ID, "ok": true})
		if got := f.did(); got[len(got)-1] != c.want {
			t.Fatalf("%s: %q", c.text, got)
		}
	}
	// The model can't act on a title the user didn't name.
	n := len(f.did())
	e.eng.add(`title_action {"title":"Interstellar","action":"remove"}`, "Which one?")
	_, evs := e.post(t, "/api/ai/chat", map[string]any{"chat": "", "text": "clean up my library"})
	if len(evOf(evs, "approve")) != 0 || len(f.did()) != n {
		t.Fatal("removed something the user never named")
	}
}

// A long list is shortened for the model, never for the hub; other long text stays.
func TestAssistantShortensLists(t *testing.T) {
	l := "What do you think of these?\n" + strings.Repeat("Some Movie (2001)\n", 60)
	if s := aiShorten(l); len(s) > 400 || !strings.Contains(s, "60 lines") && !strings.Contains(s, "61 lines") {
		t.Fatalf("%d %q", len(s), s)
	}
	if s := "How is the server?"; aiShorten(s) != s {
		t.Fatal("a short message stays as it is")
	}
	if s := aiShorten(strings.Repeat("é", 5000)); len(s) > 4004 || strings.ContainsRune(s, '\uFFFD') {
		t.Fatal("cut inside a letter")
	}
}
