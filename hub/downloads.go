package main

// Installers for your devices, offered on the hub's Settings page so a new phone or PC can
// install straight from the hub: the RaidPilot and DialDeck Android apps (the latest GitHub release,
// fetched once and kept under /config/hub/downloads, so it still works when GitHub can't be
// reached) and the Windows app (built into the hub image).

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type dlDef struct {
	ID, Name, Repo string
	Asset          *regexp.Regexp
}

func dlDefs() []dlDef {
	owner := env("DOWNLOADS_GITHUB_OWNER", "elremeithi")
	return []dlDef{
		{ID: "shelf-android", Name: "RaidPilot for Android", Repo: owner + "/s71-hub", Asset: regexp.MustCompile(`^raidpilot-android-([1-9][0-9]*)-([0-9]+(?:\.[0-9]+){1,2})\.apk$`)},
		{ID: "dialdeck-android", Name: "DialDeck for Android", Repo: owner + "/Dialdeck", Asset: regexp.MustCompile(`^dialdeck-android-[0-9.]+\.apk$`)},
	}
}

type dlRelease struct {
	Version, Asset, URL string
	Size                int64
	Digest              string
	Code                int
	checked             time.Time
}

type Downloads struct {
	h    *Hub
	mu   sync.Mutex
	rel  map[string]*dlRelease
	gets map[string]*sync.Mutex
	api  string // GitHub's API, changed in tests
}

func newDownloads(h *Hub) *Downloads {
	return &Downloads{h: h, rel: map[string]*dlRelease{}, gets: map[string]*sync.Mutex{}, api: "https://api.github.com"}
}

func (d *Downloads) dir() string { return filepath.Join(d.h.cfg.ConfigDir, "hub", "downloads") }

func (d *Downloads) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/downloads", d.h.api(d.apiList))
	mux.HandleFunc("GET /api/downloads/{id}", d.h.api(d.apiGet))
}

// latest asks GitHub for the newest release with the asset, at most once an hour for DialDeck or every ten minutes for RaidPilot.
func (d *Downloads) latest(def dlDef) (*dlRelease, error) {
	d.mu.Lock()
	ttl := time.Hour
	if def.ID == "shelf-android" {
		ttl = 10 * time.Minute
	}
	if r := d.rel[def.ID]; r != nil && time.Since(r.checked) < ttl {
		d.mu.Unlock()
		return r, nil
	}
	d.mu.Unlock()
	url := d.api + "/repos/" + def.Repo + "/releases?per_page=15"
	if def.ID == "shelf-android" {
		url = d.api + "/repos/" + def.Repo + "/releases/tags/android-latest"
	}
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return d.cached(def), fmt.Errorf("GitHub can't be reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return d.cached(def), fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	type release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 4<<20))
	var rels []release
	if def.ID == "shelf-android" {
		// One Android channel, independent of Docker and Windows release frequency.
		var r release
		if err := decoder.Decode(&r); err != nil {
			return d.cached(def), err
		}
		var best *dlRelease
		if r.Tag == "android-latest" && !r.Draft && !r.Prerelease {
			for _, asset := range r.Assets {
				parts := def.Asset.FindStringSubmatch(asset.Name)
				if len(parts) != 3 || asset.Size <= 0 || asset.URL == "" {
					continue
				}
				code, err := strconv.Atoi(parts[1])
				if err != nil || code <= 26 || best != nil && code <= best.Code {
					continue
				}
				best = &dlRelease{Version: parts[2], Code: code, Asset: asset.Name, URL: asset.URL, Size: asset.Size, Digest: asset.Digest, checked: time.Now()}
			}
		}
		if best == nil {
			return d.cached(def), errors.New("no signed RaidPilot APK available")
		}
		if cached := d.cached(def); cached != nil && cached.Code > best.Code {
			return cached, nil
		}
		d.mu.Lock()
		d.rel[def.ID] = best
		d.mu.Unlock()
		return best, nil
	}
	if err := decoder.Decode(&rels); err != nil {
		return d.cached(def), err
	}
	for _, r := range rels {
		if r.Draft || r.Prerelease {
			continue
		}
		for _, a := range r.Assets {
			if def.Asset.MatchString(a.Name) {
				out := &dlRelease{Version: strings.TrimLeft(strings.TrimPrefix(r.Tag, "android-"), "v"), Asset: a.Name, URL: a.URL, Size: a.Size, checked: time.Now()}
				d.mu.Lock()
				d.rel[def.ID] = out
				d.mu.Unlock()
				return out, nil
			}
		}
	}
	return d.cached(def), errors.New("no release has it yet")
}

// cached: the newest copy already kept here, if any.
func (d *Downloads) cached(def dlDef) *dlRelease {
	des, _ := os.ReadDir(d.dir())
	var best *dlRelease
	var bestMod time.Time
	for _, de := range des {
		if !def.Asset.MatchString(de.Name()) {
			continue
		}
		if def.ID == "shelf-android" {
			parts := def.Asset.FindStringSubmatch(de.Name())
			code, err := strconv.Atoi(parts[1])
			if err == nil && code > 26 && (best == nil || code > best.Code) {
				if fi, err := de.Info(); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
					best = &dlRelease{Version: parts[2], Code: code, Asset: de.Name(), Size: fi.Size()}
				}
			}
			continue
		}
		if fi, err := de.Info(); err == nil && fi.ModTime().After(bestMod) {
			v := strings.TrimSuffix(de.Name()[strings.LastIndex(de.Name(), "-")+1:], ".apk")
			best, bestMod = &dlRelease{Version: v, Asset: de.Name(), Size: fi.Size()}, fi.ModTime()
		}
	}
	return best
}

func (d *Downloads) def(id string) (dlDef, bool) {
	for _, x := range dlDefs() {
		if x.ID == id {
			return x, true
		}
	}
	return dlDef{}, false
}

func (d *Downloads) apiList(w http.ResponseWriter, r *http.Request, _ *Session) {
	out := map[string]any{}
	for _, def := range dlDefs() {
		rel, err := d.latest(def)
		e := map[string]any{"name": def.Name}
		if rel != nil {
			e["version"], e["size"] = rel.Version, rel.Size
			if rel.Code > 0 {
				e["code"] = rel.Code
			}
		}
		if err != nil && rel == nil {
			e["error"] = err.Error()
		}
		out[def.ID] = e
	}
	_, err := os.Stat(filepath.Join(desktopDir(), "S71Hub.exe"))
	out["windows"] = map[string]any{"name": "RaidPilot for Windows", "available": err == nil}
	writeJSON(w, 200, out)
}

func (d *Downloads) apiGet(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	if id == "windows" {
		http.Redirect(w, r, "/api/clip/download/windows", http.StatusFound)
		return
	}
	def, ok := d.def(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	rel, lerr := d.latest(def)
	if rel == nil {
		jsonErr(w, 502, fmt.Errorf("%s isn't available: %v", def.Name, lerr))
		return
	}
	file := filepath.Join(d.dir(), rel.Asset)
	if _, err := os.Stat(file); err != nil {
		if rel.URL == "" {
			jsonErr(w, 502, fmt.Errorf("%s isn't available: %v", def.Name, lerr))
			return
		}
		if err := d.fetch(def, rel, file); err != nil {
			if c := d.cached(def); c != nil {
				file, rel = filepath.Join(d.dir(), c.Asset), c
			} else {
				jsonErr(w, 502, fmt.Errorf("couldn't get %s from GitHub: %v", def.Name, err))
				return
			}
		}
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="`+rel.Asset+`"`)
	http.ServeFile(w, r, file)
}

// fetch downloads the asset once (others asking at the same time wait), then removes older copies.
func (d *Downloads) fetch(def dlDef, rel *dlRelease, file string) error {
	d.mu.Lock()
	lk := d.gets[def.ID]
	if lk == nil {
		lk = &sync.Mutex{}
		d.gets[def.ID] = lk
	}
	d.mu.Unlock()
	lk.Lock()
	defer lk.Unlock()
	if _, err := os.Stat(file); err == nil {
		return nil
	}
	if err := os.MkdirAll(d.dir(), 0o755); err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Get(rel.URL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	tmp := file + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(resp.Body, 512<<20))
	if err == nil && rel.Digest != "" && fmt.Sprintf("sha256:%x", sum.Sum(nil)) != rel.Digest {
		err = errors.New("APK checksum mismatch")
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && rel.Size > 0 && n != rel.Size {
		err = fmt.Errorf("got %d of %d bytes", n, rel.Size)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		return err
	}
	des, _ := os.ReadDir(d.dir())
	for _, de := range des {
		if de.Name() != rel.Asset && def.Asset.MatchString(de.Name()) {
			_ = os.Remove(filepath.Join(d.dir(), de.Name()))
		}
	}
	L.Infof("hub", "downloaded %s %s for the Settings page", def.Name, rel.Version)
	return nil
}
