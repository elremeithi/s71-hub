package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

var arrayID = regexp.MustCompile("^[a-f0-9]{64}$")
var arrayKey = regexp.MustCompile("^[!-~]{32,}$")

// No URL setting, redirects, environment proxy or client-supplied headers.
func arraySecret(name string) (string, error) {
	path := env("ARRAYPILOT_"+strings.ToUpper(name)+"_FILE", "/run/secrets/raidpilot-"+name+".token")
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return "", nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 4096 {
		return "", errors.New("invalid secret file")
	}
	b, e := os.ReadFile(path)
	key := strings.TrimSpace(string(b))
	if e != nil || !arrayKey.MatchString(key) {
		return "", errors.New("invalid secret")
	}
	return key, nil
}

type arrayReview struct {
	id, nonce, action string
	until             time.Time
}

func (h *Hub) arrayPilotRoutes(mux *http.ServeMux, transport http.RoundTripper) {
	if h.main != nil {
		return
	}
	// This rollout is fixture-only. No production transport is installed, even
	// if old credential files are present. Test transports use a loopback fixture.
	sandbox := transport != nil
	client := http.Client{Transport: transport, Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var mu sync.Mutex
	reviews := map[string]arrayReview{}
	previews := map[string]arrayReview{}
	const prefix = "/api/arraypilot/"
	endpoint := h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		w.Header().Set("Cache-Control", "private, no-store")
		fail := func(status int, msg string) { jsonErr(w, status, errors.New(msg)) }
		if h.person != "" || s.App || !h.serviceOn("raidpilot") {
			http.NotFound(w, r)
			return
		}
		site := r.Header.Get("Sec-Fetch-Site")
		post := r.Method == "POST"
		if !isHTTPS(r) || r.Header.Get("X-S71") != "1" || site != "" && site != "same-origin" || r.URL.RawQuery != "" || post && (r.Header.Get("Origin") != "https://"+r.Host || r.Header.Get("Content-Type") != "application/json") {
			fail(403, "Same-origin HTTPS session required")
			return
		}
		action := strings.TrimPrefix(r.URL.Path, prefix)
		id := r.PathValue("id")
		if strings.HasPrefix(action, "plan/") && (!arrayID.MatchString(id) || action != "plan/"+id) {
			http.NotFound(w, r)
			return
		}
		if !sandbox {
			if action == "dashboard" {
				writeJSON(w, 200, map[string]bool{"configured": false})
				return
			}
			fail(403, "ArrayPilot is disabled outside sandbox tests")
			return
		}
		page := r.Header.Get("X-ArrayPilot-Page")
		reset := func() { mu.Lock(); delete(previews, s.ID); delete(reviews, s.ID); mu.Unlock() }
		if action == "preview" {
			reset()
		}
		read, e := arraySecret("read")
		op, f := arraySecret("operate")
		if e != nil || f != nil || op != "" && op == read {
			fail(503, "Check ArrayPilot service credentials")
			return
		}
		if read == "" && op == "" {
			if action == "dashboard" {
				writeJSON(w, 200, map[string]bool{"configured": false})
				return
			}
			fail(503, "ArrayPilot not configured")
			return
		}
		token := read
		if post || read == "" || id != "" && op != "" {
			token = op
		}
		if token == "" {
			fail(403, "ArrayPilot is read only")
			return
		}
		var payload []byte
		if post {
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
			var in map[string]json.RawMessage
			if err != nil || json.Unmarshal(raw, &in) != nil || in == nil {
				fail(400, "Expected a JSON object")
				return
			}
			payload = []byte("{}")
			switch action {
			case "execute", "resume":
				var req struct{ ID, Confirm, Review string }
				if len(in) != 3 || json.Unmarshal(raw, &req) != nil || !arrayID.MatchString(req.ID) || req.ID != req.Confirm {
					fail(400, "Enter the exact plan ID")
					return
				}
				mu.Lock()
				ticket := reviews[s.ID]
				ok := page != "" && page == previews[s.ID].nonce && ticket.id == req.ID && ticket.action == action && ticket.nonce == req.Review && time.Now().Before(ticket.until)
				if ok {
					delete(reviews, s.ID)
				}
				mu.Unlock()
				if !ok {
					fail(409, "Review the plan again before confirming")
					return
				}
				payload, _ = json.Marshal(map[string]any{"id": req.ID, "confirm": req.Confirm, "owner_confirmed": true})
			case "preview", "auto":
				selection := in
				if action == "auto" {
					selection = nil
					if len(in) != 6 || string(in["enabled"]) != "true" || string(in["dry_run"]) != "true" || in["start"] == nil || in["end"] == nil || in["min_usage_percent"] == nil || json.Unmarshal(in["request"], &selection) != nil || selection == nil {
						fail(403, "Only preview schedules are available here")
						return
					}
				}
				for k := range selection {
					switch k {
					case "mode", "shares", "sources", "targets", "metric", "priority_share", "budget_gib", "tolerance_percent", "max_files":
					default:
						fail(400, "Unknown plan option")
						return
					}
				}
				// ArrayPilot validates every identifier against its current disk/share policy.
				payload, _ = json.Marshal(in)
			default:
				if len(in) != 0 {
					fail(400, "Unexpected parameters")
					return
				}
			}
		}
		req, _ := http.NewRequestWithContext(r.Context(), r.Method, "http://arraypilot:8080/api/v1/"+action, bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+token)
		if post {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := client.Do(req)
		if err != nil {
			reset()
			fail(502, "ArrayPilot unavailable. Check history before retrying.")
			return
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			messages := map[int]string{400: "Check the selection, plan and policy in ArrayPilot", 401: "ArrayPilot credential rejected", 403: "ArrayPilot scope denied", 404: "Plan unavailable", 409: "Plan changed or another job is active", 503: "Host guard blocked this operation"}
			if msg := messages[res.StatusCode]; msg != "" {
				status := res.StatusCode
				if status == 401 {
					status = 502
				}
				fail(status, msg)
			} else {
				fail(502, "ArrayPilot request failed. Check history.")
			}
			return
		}
		const limit = 32 << 20
		data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		if err != nil || len(data) > limit || !json.Valid(data) || bytes.Contains(data, []byte(token)) {
			fail(502, "Invalid ArrayPilot response")
			return
		}
		if action == "preview" && arrayID.MatchString(page) {
			var plan struct{ ID string }
			if json.Unmarshal(data, &plan) == nil && arrayID.MatchString(plan.ID) {
				mu.Lock()
				for k, v := range previews {
					if time.Now().After(v.until) {
						delete(previews, k)
					}
				}
				previews[s.ID] = arrayReview{plan.ID, page, "", time.Now().Add(time.Hour)}
				mu.Unlock()
			}
		}
		if action == "dashboard" {
			mu.Lock()
			if previews[s.ID].nonce != page {
				delete(previews, s.ID)
				delete(reviews, s.ID)
			}
			mu.Unlock()
			w.Header().Set("X-ArrayPilot-Access", map[bool]string{true: "operate", false: "read"}[op != ""])
		}
		if id != "" && op != "" {
			var rec struct {
				Plan struct {
					ID      string
					Created int64
					Moves   []json.RawMessage
				}
				Status string
				Steps  []struct{ Phase string }
			}
			if json.Unmarshal(data, &rec) != nil || rec.Plan.ID != id {
				fail(502, "Unexpected plan")
				return
			}
			next := ""
			switch rec.Status {
			case "preview":
				next = "execute"
			case "error", "aborted":
				next = "resume"
			}
			for _, step := range rec.Steps {
				switch step.Phase {
				case "done", "safe_error", "aborted":
				default:
					next = ""
				}
			}
			mu.Lock()
			preview := previews[s.ID]
			mu.Unlock()
			if preview.id == id && preview.nonce == page && time.Now().Before(preview.until) && next != "" && len(rec.Plan.Moves) > 0 && time.Now().Unix() < rec.Plan.Created+3600 {
				nonce := rand.Text()
				mu.Lock()
				for k, v := range reviews {
					if time.Now().After(v.until) {
						delete(reviews, k)
					}
				}
				reviews[s.ID] = arrayReview{id, nonce, next, time.Now().Add(5 * time.Minute)}
				mu.Unlock()
				w.Header().Set("X-ArrayPilot-Review", nonce)
				w.Header().Set("X-ArrayPilot-Action", next)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(data)
	})
	for _, path := range []string{"dashboard", "history", "plan/{id}"} {
		mux.HandleFunc("GET "+prefix+path, endpoint)
	}
	for _, path := range []string{"preview", "execute", "resume", "abort", "pause", "stop", "auto", "disarm"} {
		mux.HandleFunc("POST "+prefix+path, endpoint)
	}
}
