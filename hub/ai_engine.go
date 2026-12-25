package main

// The assistant's model runs here, on the server: no online model is ever used. Either the
// hub's own engine (llama.cpp's llama-server, built into the image without any download code)
// runs a model file from the models folder, or the hub talks to an engine already running on
// the local network (Ollama, llama.cpp or LocalAI, on a GPU for example). The only time the hub
// goes online for the assistant is when you press Download to fetch a model file.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type AIState struct {
	On       bool              `json:"on"`
	Engine   string            `json:"engine"`          // builtin | external
	Model    string            `json:"model"`           // file in the models folder (builtin)
	URL      string            `json:"url"`             // external engine on the local network
	ExtModel string            `json:"extModel"`        // model name on the external engine
	Threads  int               `json:"threads"`         // 0: one per CPU core
	IdleMin  int               `json:"idleMin"`         // unload the model after this many idle minutes; 0: never
	Start    string            `json:"start,omitempty"` // when the model loads: "" or "first" (at the first message, then it stays loaded) or "hub" (when the hub starts)
	Levels   map[string]string `json:"levels,omitempty"`
	Picks    map[string]string `json:"picks,omitempty"` // what was last chosen on a card (aiOption), offered first next time
}

// aiModel is a model the setup page offers to download. The first is the recommended one: the
// smallest that still picks the right action reliably, so it stays quick on an older 4-core CPU
// with DDR3. They're compared with TestTryModel (ai_try_test.go).
type aiModel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	File  string `json:"file"`
	URL   string `json:"-"`
	Size  int64  `json:"size"` // about, bytes
	RAM   int64  `json:"ram"`  // memory while loaded, about: measured, the file's own pages included
	Speed string `json:"speed"`
	Note  string `json:"note"`
}

var aiCatalog = []aiModel{
	{ID: "lfm3-1.7b", Name: "LFM3 1.7B (recommended)", File: "LFM3-1.7B-QAD-Q4_0.gguf",
		URL:  "https://huggingface.co/LiquidAI/LFM3-1.7B-GGUF/resolve/main/LFM3-1.7B-QAD-Q4_0.gguf",
		Size: 1_049_615_680, RAM: 2_100_000_000, Speed: "fast",
		Note: "Small and quick, even on an older 4-core CPU, and the one that most often did the right thing in our tests. Free for personal use (LFM Open License)."},
	{ID: "qwen3-4b", Name: "Qwen3 4B Instruct", File: "Qwen3-4B-Instruct-2507-Q4_K_M.gguf",
		URL:  "https://huggingface.co/unsloth/Qwen3-4B-Instruct-2507-GGUF/resolve/main/Qwen3-4B-Instruct-2507-Q4_K_M.gguf",
		Size: 2_497_000_000, RAM: 5_400_000_000, Speed: "about half as fast",
		Note: "Better at long, multi-step requests and explaining logs, but writes about half as fast."},
}

// aiFormer are the models that were recommended before. Someone who still uses one is offered the
// new one on the setup page.
var aiFormer = []string{"Qwen3-1.7B-Q4_K_M.gguf"}

func aiModelsDir(cfg *Config) string {
	return env("HUB_AI_MODELS", filepath.Join(cfg.ConfigDir, "ai-models"))
}

const aiPort = 47820

type Engine struct {
	h    *Hub
	dir  string
	bin  string
	sup  *Supervisor
	proc *Proc

	mu      sync.Mutex
	running string // the command line in use, to restart only on a change
	dl      *aiDownload
	gen     float64 // last measured speed, tokens a second
	pp      float64 // prompt reading speed
	warmAt  time.Time
	lastErr string
	lazy    bool // "At your first message": not loaded yet
	used    bool // a message came since the hub started, so a lazy engine stays loaded
	parked  bool // stopped with the Stop button: it waits for the next message, whatever the setting
}

type aiDownload struct {
	ID     string  `json:"id"`
	File   string  `json:"file"`
	Got    int64   `json:"got"`
	Total  int64   `json:"total"`
	Rate   float64 `json:"rate"` // bytes a second
	Err    string  `json:"error,omitempty"`
	Done   bool    `json:"done"`
	cancel context.CancelFunc
}

func newEngine(h *Hub) *Engine {
	e := &Engine{h: h, dir: aiModelsDir(h.cfg), bin: env("HUB_LLAMA", "/opt/s71/llama/llama-server")}
	def := &AppDef{ID: "assistant-engine", Name: "Assistant engine", Port: aiPort, Config: e.dir, LogLine: llamaLogLine}
	def.on.Store(true)
	e.proc = &Proc{def: def, state: "stopped"}
	e.sup = &Supervisor{cfg: h.cfg, order: []string{def.ID}, procs: map[string]*Proc{def.ID: e.proc}}
	return e
}

// Apply starts, restarts or stops the built-in engine to match the settings.
func (e *Engine) Apply() {
	st := e.h.store.Get().AI
	want := ""
	var cmd []string
	if st.On && st.Engine != "external" && st.Model != "" {
		path := filepath.Join(e.dir, filepath.Base(st.Model))
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() && strings.HasSuffix(strings.ToLower(path), ".gguf") {
			cmd = e.command(st, path)
			want = strings.Join(cmd, " ")
		}
	}
	e.mu.Lock()
	e.lazy = want != "" && (st.Start != "hub" || e.parked) && !e.used
	if e.lazy {
		want = "" // it loads at the first message (wake)
	}
	same := want == e.running
	e.running = want
	e.mu.Unlock()
	if same {
		return
	}
	e.sup.Stop(e.proc.def.ID)
	if want == "" {
		return
	}
	e.proc.def.Cmd = cmd
	e.proc.def.Dir = e.dir
	e.proc.def.Env = append(os.Environ(), "LD_LIBRARY_PATH="+filepath.Dir(e.bin))
	e.sup.Start(e.proc.def.ID)
	e.mu.Lock()
	e.warmAt = time.Time{}
	e.mu.Unlock()
}

// aiEngineArgs is how the engine is started, for people and for trying models (ai_try_test.go).
func aiEngineArgs(model, port string, idleSec int) []string {
	return []string{"-m", model, "--host", "127.0.0.1", "--port", port,
		"-c", "8192", "-np", "1", // one conversation at a time keeps memory low and the prompt cache warm
		"-ctk", "q8_0", "-ctv", "q8_0", "-fa", "on", // a smaller memory cache for the conversation
		"--jinja", "--reasoning-format", "deepseek", "--no-ui",
		"--cache-ram", "256", "--sleep-idle-seconds", strconv.Itoa(idleSec), "-to", "600"}
}

func (e *Engine) command(st AIState, model string) []string {
	idle := st.IdleMin
	if idle == 0 {
		idle = -1 // keep it loaded
	} else {
		idle *= 60
	}
	args := append([]string{e.bin}, aiEngineArgs(model, strconv.Itoa(aiPort), idle)...)
	if st.Threads > 0 {
		args = append(args, "-t", strconv.Itoa(st.Threads))
	}
	// Low priority: the server's own work (mover, parity, transfers, Docker) always comes first,
	// and the assistant takes what is left, which on an idle server is nearly everything.
	if n, err := exec.LookPath("nice"); err == nil {
		args = append([]string{n, "-n", "10"}, args...)
	}
	return args
}

// Unload stops the built-in engine and frees its memory. It loads again at the next message.
func (e *Engine) Unload() {
	e.mu.Lock()
	e.used, e.parked = false, true
	e.mu.Unlock()
	e.Apply()
}

func (e *Engine) isLazy() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.lazy }

func (e *Engine) Stop() { e.sup.Stop(e.proc.def.ID) }

// endpoint is where chat requests go, and the model name to send.
func (e *Engine) endpoint() (string, string, error) {
	st := e.h.store.Get().AI
	if !st.On {
		return "", "", errors.New("the assistant is off: turn it on under Assistant → Setup")
	}
	if st.Engine == "external" {
		if err := localOnly(st.URL); err != nil {
			return "", "", err
		}
		return strings.TrimRight(st.URL, "/") + "/v1/chat/completions", st.ExtModel, nil
	}
	e.mu.Lock()
	running := e.running
	e.mu.Unlock()
	if running == "" {
		e.mu.Lock()
		lazy := e.lazy
		e.mu.Unlock()
		if lazy {
			return "", "", errNotLoaded
		}
		return "", "", errors.New("no model yet: download one under Assistant → Setup")
	}
	return "http://127.0.0.1:" + strconv.Itoa(aiPort) + "/v1/chat/completions", "local", nil
}

var errNotLoaded = errors.New("the model isn't loaded yet")

// wake starts the engine at the first message (the default, "At your first message") and waits
// for the model to load. From then on it stays running until the hub stops.
func (e *Engine) wake(ctx context.Context) error {
	e.mu.Lock()
	e.used = true
	e.mu.Unlock()
	L.Infof("assistant", "loading the model for the first message")
	e.Apply()
	for {
		switch e.Status(ctx).State {
		case "ready", "sleeping":
			return nil
		case "error", "off", "setup":
			return errors.New("the assistant's engine didn't start; see Logs → Assistant engine")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// localOnly refuses an engine address that is not on this server or the local network, so the
// assistant can never be pointed at an online service.
func localOnly(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("enter the engine's address, for example http://192.168.1.10:11434")
	}
	host := u.Hostname()
	ips := []net.IP{net.ParseIP(host)}
	if ips[0] == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(addrs) == 0 {
			return fmt.Errorf("cannot find %s on the network", host)
		}
		ips = ips[:0]
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	for _, ip := range ips {
		if !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
			return fmt.Errorf("%s is not on your local network: the assistant only uses engines on this server or your network", host)
		}
	}
	return nil
}

// llamaLogLine reads llama-server's log lines ("0.01.234.567 E message"): errors and warnings
// stay, the engine's busy per-request lines only go to detailed logging.
func llamaLogLine(s string) (string, string) {
	m := reLlamaLog.FindStringSubmatch(s)
	if m == nil {
		return guessLevel(s), strings.TrimSpace(s)
	}
	msg := strings.TrimSpace(m[2])
	switch m[1] {
	case "E":
		return "error", msg
	case "W":
		return "warn", msg
	}
	if strings.Contains(msg, "server is listening") || strings.Contains(msg, "model loaded") || strings.Contains(msg, "sleeping state") {
		return "info", msg
	}
	return "debug", msg
}

var reLlamaLog = regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+ ([EWID]) (.*)$`)

// EngineStatus is shown on the assistant page.
type EngineStatus struct {
	State  string  `json:"state"` // off | setup | starting | ready | sleeping | error
	Detail string  `json:"detail,omitempty"`
	Gen    float64 `json:"gen,omitempty"`
	PP     float64 `json:"pp,omitempty"`
}

func (e *Engine) Status(ctx context.Context) EngineStatus {
	st := e.h.store.Get().AI
	e.mu.Lock()
	out := EngineStatus{Gen: e.gen, PP: e.pp, Detail: e.lastErr}
	running := e.running
	e.mu.Unlock()
	switch {
	case !st.On:
		out.State = "off"
		return out
	case st.Engine == "external":
		if err := localOnly(st.URL); err != nil {
			return EngineStatus{State: "error", Detail: err.Error()}
		}
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(st.URL, "/")+"/v1/models", nil)
		res, err := localHTTP.Do(req)
		if err != nil {
			return EngineStatus{State: "error", Detail: "cannot reach the engine at " + st.URL}
		}
		res.Body.Close()
		out.State = "ready"
		return out
	case running == "" && e.isLazy():
		out.State = "standby" // loads at the first message
		return out
	case running == "":
		out.State = "setup"
		return out
	}
	e.proc.mu.Lock()
	ps := e.proc.state
	e.proc.mu.Unlock()
	if ps == "crashed" {
		out.State, out.Detail = "error", "the engine stopped; see Logs → Assistant engine"
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(aiPort)+"/props", nil)
	res, err := localHTTP.Do(req)
	if err != nil {
		out.State = "starting"
		return out
	}
	defer res.Body.Close()
	var p struct {
		Sleeping bool `json:"is_sleeping"`
	}
	_ = json.NewDecoder(res.Body).Decode(&p)
	switch {
	case res.StatusCode == http.StatusServiceUnavailable:
		out.State = "starting"
	case p.Sleeping:
		out.State = "sleeping"
	default:
		out.State = "ready"
	}
	return out
}

var localHTTP = &http.Client{Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext}}

// ---- chat completions (the format llama.cpp, Ollama and LocalAI all speak) ----

type chatMsg struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	// Times in Unix milliseconds, for the page only; history() leaves them out of what the model
	// sees, so the engine's cached prompt stays the same. Sent: the browser's clock when the user
	// pressed Send. Got: when the hub received it. At: when the assistant's reply was complete.
	Sent int64 `json:"sent,omitempty"`
	Got  int64 `json:"got,omitempty"`
	At   int64 `json:"at,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type llmReply struct {
	Text  string
	Calls []toolCall
}

// Complete sends the conversation and streams the reply's words to onText as they come.
func (e *Engine) Complete(ctx context.Context, msgs []chatMsg, tools []map[string]any, maxTokens int, onText func(string)) (*llmReply, error) {
	endpoint, model, err := e.endpoint()
	if errors.Is(err, errNotLoaded) {
		wctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		err = e.wake(wctx)
		cancel()
		if err == nil {
			endpoint, model, err = e.endpoint()
		}
	}
	if err != nil {
		return nil, err
	}
	body := map[string]any{"model": model, "messages": msgs, "stream": true, "max_tokens": maxTokens,
		"temperature": 0.2, "top_p": 0.9, "cache_prompt": true,
		// Qwen3 and similar models can "think" before answering: slow on a CPU and not needed here.
		"chat_template_kwargs": map[string]any{"enable_thinking": false}}
	if len(tools) > 0 {
		body["tools"] = tools
		body["parallel_tool_calls"] = false
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := localHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("the assistant's engine is not answering (it may still be starting)")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
		var j struct {
			Error struct{ Message string } `json:"error"`
		}
		if json.Unmarshal(msg, &j) == nil && j.Error.Message != "" {
			return nil, fmt.Errorf("engine: %s", j.Error.Message)
		}
		return nil, fmt.Errorf("engine answered HTTP %d", res.StatusCode)
	}
	out := &llmReply{}
	var think thinkFilter
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "[DONE]" {
			break
		}
		var ch struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Timings *struct {
				PP  float64 `json:"prompt_per_second"`
				Gen float64 `json:"predicted_per_second"`
				N   int     `json:"predicted_n"`
			} `json:"timings"`
		}
		if json.Unmarshal([]byte(data), &ch) != nil {
			continue
		}
		if t := ch.Timings; t != nil && t.N > 8 {
			e.mu.Lock()
			e.gen, e.pp = t.Gen, t.PP
			e.mu.Unlock()
		}
		for _, c := range ch.Choices {
			if s := think.feed(c.Delta.Content); s != "" {
				out.Text += s
				if onText != nil {
					onText(s)
				}
			}
			for _, tc := range c.Delta.ToolCalls {
				for len(out.Calls) <= tc.Index {
					out.Calls = append(out.Calls, toolCall{Type: "function"})
				}
				cl := &out.Calls[tc.Index]
				if tc.ID != "" {
					cl.ID = tc.ID
				}
				cl.Function.Name += tc.Function.Name
				cl.Function.Arguments += tc.Function.Arguments
			}
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return nil, fmt.Errorf("the engine stopped answering: %v", err)
	}
	for i := range out.Calls {
		if out.Calls[i].ID == "" {
			out.Calls[i].ID = "call_" + randHex(6)
		}
	}
	return out, ctx.Err()
}

// thinkFilter drops a <think>…</think> section from streamed text, for engines that leave it in.
type thinkFilter struct {
	buf    string
	inside bool
	seen   bool // past the start of the reply
}

func (f *thinkFilter) feed(s string) string {
	f.buf += s
	out := ""
	for f.buf != "" {
		if f.inside {
			i := strings.Index(f.buf, "</think>")
			if i < 0 {
				f.buf = f.buf[max(0, len(f.buf)-8):]
				return out
			}
			f.buf, f.inside = strings.TrimLeft(f.buf[i+8:], "\n "), false
			continue
		}
		if !f.seen {
			t := strings.TrimLeft(f.buf, "\n ")
			if strings.HasPrefix(t, "<think>") {
				f.buf, f.inside, f.seen = t[7:], true, true
				continue
			}
			if len(t) < 7 && strings.HasPrefix("<think>", t) {
				return out // could still become <think>
			}
			f.seen = true
		}
		out += f.buf
		f.buf = ""
	}
	return out
}

// Warm reads the assistant's instructions into the engine's cache, so the first answer starts
// quickly. It runs when the assistant page opens, at most every few minutes.
func (e *Engine) Warm(sys []chatMsg, tools []map[string]any) {
	st := e.h.store.Get().AI
	e.mu.Lock()
	if !st.On || st.Engine == "external" || e.running == "" || time.Since(e.warmAt) < 3*time.Minute {
		e.mu.Unlock()
		return
	}
	e.warmAt = time.Now()
	e.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		for i := 0; i < 60; i++ { // wait for the engine to load the model
			if s := e.Status(ctx).State; s == "ready" || s == "sleeping" {
				break
			}
			time.Sleep(2 * time.Second)
		}
		msgs := append(append([]chatMsg(nil), sys...), chatMsg{Role: "user", Content: "hi"})
		if _, err := e.Complete(ctx, msgs, tools, 1, nil); err != nil {
			L.Debugf("assistant", "warm-up: %v", err)
		}
	}()
}

// ---- model files ----

type aiModelFile struct {
	File    string `json:"file"`
	Size    int64  `json:"size"`
	Catalog string `json:"catalog,omitempty"`
	Former  bool   `json:"former,omitempty"` // recommended before (aiFormer)
}

func (e *Engine) Files() []aiModelFile {
	ents, _ := os.ReadDir(e.dir)
	out := []aiModelFile{}
	for _, d := range ents {
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".gguf") {
			continue
		}
		fi, err := d.Info()
		if err != nil {
			continue
		}
		f := aiModelFile{File: d.Name(), Size: fi.Size(), Former: slices.Contains(aiFormer, d.Name())}
		for _, m := range aiCatalog {
			if m.File == d.Name() {
				f.Catalog = m.ID
			}
		}
		out = append(out, f)
	}
	return out
}

// Download fetches a model in the background. With use, the assistant switches to it once it's
// there and checked, unless another model was picked meanwhile.
func (e *Engine) Download(id string, use bool) error {
	i := slices.IndexFunc(aiCatalog, func(m aiModel) bool { return m.ID == id })
	if i < 0 {
		return errors.New("no such model")
	}
	m := aiCatalog[i]
	was := e.h.store.Get().AI.Model
	e.mu.Lock()
	if e.dl != nil && !e.dl.Done {
		e.mu.Unlock()
		return errors.New("a download is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &aiDownload{ID: m.ID, File: m.File, Total: m.Size, cancel: cancel}
	e.dl = d
	e.mu.Unlock()
	go func() {
		err := e.fetch(ctx, m, d)
		if err == nil { // before it counts as done, so the page never shows the old model as the one in use
			_ = e.h.store.Update(func(s *State) error {
				if fi, err := os.Stat(filepath.Join(e.dir, s.AI.Model)); s.AI.Model == "" || err != nil || !fi.Mode().IsRegular() || use && s.AI.Model == was {
					s.AI.Model = m.File
				}
				return nil
			})
		}
		e.mu.Lock()
		d.Done = true
		if err != nil {
			d.Err = err.Error()
		}
		e.mu.Unlock()
		if err != nil {
			L.Warnf("assistant", "download of %s failed: %v", m.File, err)
			return
		}
		L.Infof("assistant", "downloaded %s (%s)", m.File, sizeText(d.Got))
		e.Apply()
	}()
	return nil
}

func (e *Engine) CancelDownload() {
	e.mu.Lock()
	if e.dl != nil && e.dl.cancel != nil {
		e.dl.cancel()
	}
	e.mu.Unlock()
}

func (e *Engine) DownloadState() *aiDownload {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dl == nil {
		return nil
	}
	c := *e.dl
	return &c
}

// fetch downloads a model file, resuming a partial download, and checks it against the
// checksum the site publishes for it.
func (e *Engine) fetch(ctx context.Context, m aiModel, d *aiDownload) error {
	if err := os.MkdirAll(e.dir, 0o755); err != nil {
		return err
	}
	part := filepath.Join(e.dir, "."+m.File+".part")
	var have int64
	if fi, err := os.Stat(part); err == nil {
		have = fi.Size()
	}
	want := "" // sha256 from the site, when it gives one
	cl := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 10 {
			return errors.New("too many redirects")
		}
		if h := r.Response; h != nil && want == "" { // the redirect from the model page names the file's sha256
			want = strings.Trim(h.Header.Get("X-Linked-Etag"), `"`)
		}
		return nil
	}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	req.Header.Set("User-Agent", "s71-hub")
	res, err := cl.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the download site: %v", err)
	}
	defer res.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch res.StatusCode {
	case http.StatusOK:
		have = 0
		flags |= os.O_TRUNC
	case http.StatusPartialContent:
		flags |= os.O_APPEND
	case http.StatusRequestedRangeNotSatisfiable:
		have = 0
		_ = os.Remove(part)
		return errors.New("the partial download was out of date; press Download again")
	default:
		return fmt.Errorf("the download site answered HTTP %d", res.StatusCode)
	}
	if res.ContentLength > 0 {
		d.Total = have + res.ContentLength
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	start, startGot := time.Now(), have
	got := have
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
			got += int64(n)
			e.mu.Lock()
			d.Got = got
			if s := time.Since(start).Seconds(); s > 0.5 {
				d.Rate = float64(got-startGot) / s
			}
			e.mu.Unlock()
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			if ctx.Err() != nil {
				return errors.New("cancelled (press Download to carry on where it stopped)")
			}
			return fmt.Errorf("the download broke off (press Download to carry on): %v", rerr)
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := checkModelFile(part, want); err != nil {
		_ = os.Remove(part)
		return err
	}
	return os.Rename(part, filepath.Join(e.dir, m.File))
}

func checkModelFile(path, sha string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	magic := make([]byte, 4)
	if _, err := io.ReadFull(f, magic); err != nil || string(magic) != "GGUF" {
		return errors.New("the downloaded file is not a model file")
	}
	if len(sha) != 64 {
		return nil
	}
	_, _ = f.Seek(0, io.SeekStart)
	hs := sha256.New()
	if _, err := io.Copy(hs, f); err != nil {
		return err
	}
	if hex.EncodeToString(hs.Sum(nil)) != strings.ToLower(sha) {
		return errors.New("the downloaded file is damaged (its checksum does not match); press Download again")
	}
	return nil
}

// Hardware is shown on the setup page, to help pick a model.
func hostHardware() map[string]any {
	out := map[string]any{"cores": runtime.NumCPU()}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, ln := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(ln, ":")
			if !ok {
				continue
			}
			n, _ := strconv.ParseInt(strings.Fields(v + " 0")[0], 10, 64)
			switch k {
			case "MemTotal":
				out["ram"] = n * 1024
			case "MemAvailable":
				out["ramFree"] = n * 1024
			}
		}
	}
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, ln := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(ln, ":"); ok && strings.TrimSpace(k) == "model name" {
				out["cpu"] = strings.TrimSpace(v)
				break
			}
		}
	}
	return out
}
