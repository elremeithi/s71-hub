package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// What the app cleaner (apkclean.go) knows as a tracker. There are three lists, and the last two come
// from the internet, by themselves and as often as the page says:
//
//   - RaidPilot's own, in the image and with a newer one in this repository. It knows the most about
//     each: the maker's own switches, and what an app needs to go on working. It always wins.
//   - The public database of εxodus, which looks for trackers in the apps of Google Play. The hub
//     fetches it for its owner; it isn't part of this repository.
//   - A public block list of servers, HaGeZi's, for the addresses in an app that no tracker of the
//     other two explains.
//
// A list from the internet decides what is cut out of an app, so each one is checked whole: a name
// that's too short would take half the app with it. A bad list is refused, and the last good one stays.

//go:embed apk_trackers.json
var apkOwnList []byte

type apkTracker struct {
	ID    string            `json:"id"`
	Name  string            `json:"name"`
	By    string            `json:"by,omitempty"`
	Kind  string            `json:"kind"`
	Note  string            `json:"note,omitempty"`
	Off   bool              `json:"off,omitempty"`
	Pkgs  []string          `json:"pkgs,omitempty"`
	Seen  []string          `json:"seen,omitempty"` // names in the manifest that stay when an app's maker renames the rest
	Keep  []string          `json:"keep,omitempty"`
	Hosts []string          `json:"hosts,omitempty"`
	Meta  map[string]string `json:"meta,omitempty"`
	Stop  []string          `json:"stop,omitempty"`
}

type apkOwn struct {
	Made     string       `json:"made"`
	Trackers []apkTracker `json:"trackers"`
}

// apkSources are the addresses of the lists.
type apkSources struct{ own, exodus, blocks, rules, spies, spyFiles, reports, danger string }

var apkPublic = apkSources{
	own:    "https://raw.githubusercontent.com/elremeithi/s71-hub/main/hub/apk_trackers.json",
	exodus: "https://reports.exodus-privacy.eu.org/api/trackers",
	blocks: "https://raw.githubusercontent.com/hagezi/dns-blocklists/main/wildcard/pro-onlydomains.txt",

	rules:    "https://raw.githubusercontent.com/elremeithi/s71-hub/main/hub/apk_malware.json",
	spies:    "https://raw.githubusercontent.com/AssoEchap/stalkerware-indicators/master/ioc.yaml",
	spyFiles: "https://raw.githubusercontent.com/AssoEchap/stalkerware-indicators/master/samples.csv",
	reports:  "https://codeload.github.com/Zimperium/IOC/tar.gz/refs/heads/master",
	danger:   "https://raw.githubusercontent.com/hagezi/dns-blocklists/main/wildcard/tif.medium-onlydomains.txt",
}

// apkSource is what's known about one list from the internet.
type apkSource struct {
	Tag   string    `json:"tag,omitempty"` // the server's mark for this version of it
	At    time.Time `json:"at,omitzero"`   // when it last answered
	Error string    `json:"error,omitempty"`
	Count int       `json:"count"`
}

type apkLists struct {
	Last   time.Time `json:"last,omitzero"` // the last look
	Own    apkSource `json:"own"`
	Exodus apkSource `json:"exodus"`
	Blocks apkSource `json:"blocks"`

	// for the malware check
	Rules    apkSource `json:"rules"`
	Spies    apkSource `json:"spies"`
	SpyFiles apkSource `json:"spyFiles"`
	Reports  apkSource `json:"reports"`
	Danger   apkSource `json:"danger"`

	Clam apkClam `json:"clam"`

	rules    apkRules
	rulesRaw []byte
	spies    []apkSpy
	own      apkOwn
	exodus   []apkTracker
	all      []apkTracker
}

var apkKinds = []string{"ads", "analytics", "marketing", "source", "recording", "location", "broker", "crash", "push", "settings", "login", "consent", "support", "shop"}

var (
	reApkHost    = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
	reApkTracker = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,60}$`)
	reApkPkg     = regexp.MustCompile(`^[A-Za-z_][\w$]*(/[\w$]+)+/?$`)
	reApkStop    = regexp.MustCompile(`^[A-Za-z_][\w$]*(/[\w$]+)+\.\w+$`)
	reApkMeta    = regexp.MustCompile(`^[A-Za-z][\w.-]{3,120}$`)
)

// Parts that hold up apps of every kind. Nothing in them, and nothing around them, is a tracker.
var (
	apkCore = []string{"android/", "androidx/", "com/android/", "dalvik/", "java/", "javax/", "kotlin/", "kotlinx/", "org/jetbrains/", "org/json/", "org/apache/",
		"okhttp3/", "okio/", "retrofit2/", "com/squareup/", "coil/", "coil3/", "dagger/", "hilt/", "io/reactivex/", "io/ktor/", "com/bumptech/",
		"com/facebook/react/", "com/facebook/hermes/", "com/facebook/soloader/", "com/facebook/yoga/", "com/facebook/jni/", "com/facebook/fresco/", "com/facebook/imagepipeline/",
		"io/flutter/", "org/chromium/", "com/unity3d/player/", "org/libsdl/", "com/google/gson/", "com/google/protobuf/", "com/google/common/", "com/google/android/material/",
		"com/google/android/exoplayer2/", "com/google/android/gms/common/", "com/google/android/gms/tasks/", "com/google/android/gms/cast/", "com/google/android/gms/maps/",
		"com/google/firebase/components/", "com/google/firebase/auth/", "com/google/firebase/firestore/", "com/google/firebase/storage/", "com/google/firebase/database/"}
	apkWideHosts = []string{"google.com", "googleapis.com", "gstatic.com", "googleusercontent.com", "youtube.com", "facebook.com", "facebook.net", "fbcdn.net", "instagram.com",
		"whatsapp.com", "whatsapp.net", "amazonaws.com", "amazon.com", "akamai.net", "akamaihd.net", "akamaized.net", "fastly.net", "azure.com", "windows.net", "microsoft.com",
		"live.com", "office.com", "apple.com", "icloud.com", "github.com", "githubusercontent.com", "gitlab.com", "cloudflare.com", "twitter.com", "x.com", "yahoo.com",
		"yandex.ru", "yandex.net", "yandex.com", "baidu.com", "qq.com", "huawei.com", "hicloud.com", "dbankcloud.com", "xiaomi.com", "samsung.com", "mozilla.org",
		"mozilla.com", "linkedin.com", "adobe.com", "oracle.com", "salesforce.com", "snapchat.com", "tiktok.com", "tiktokcdn.com", "mapbox.com", "openstreetmap.org",
		"wikipedia.org", "reddit.com", "spotify.com", "soundcloud.com", "paypal.com", "stripe.com", "taobao.com", "alibaba.com", "aliyuncs.com", "myqcloud.com", "vk.com", "mail.ru"}
)

// apkWide says whether a name of classes takes in more than one maker's part of an app.
func apkWide(p string) bool {
	return slices.ContainsFunc(apkCore, func(c string) bool { return strings.HasPrefix(p, c) || strings.HasPrefix(c, p) })
}

func apkWideHost(h string) bool {
	if _, err := publicsuffix.EffectiveTLDPlusOne(h); err != nil {
		return true // something like co.uk, or a service where everybody gets a name
	}
	return slices.ContainsFunc(apkWideHosts, func(w string) bool { return h == w || strings.HasSuffix(w, "."+h) })
}

// checkOwn checks RaidPilot's own list whole.
func checkApkOwn(b []byte) (apkOwn, error) {
	var l apkOwn
	bad := func(id, what string) (apkOwn, error) { return apkOwn{}, fmt.Errorf("%s: %q", id, what) }
	if err := json.Unmarshal(b, &l); err != nil {
		return l, err
	}
	if _, err := time.Parse(time.DateOnly, l.Made); err != nil {
		return apkOwn{}, err
	}
	if len(l.Trackers) < 50 || len(l.Trackers) > 5000 {
		return bad("the list", fmt.Sprint(len(l.Trackers), " trackers"))
	}
	ids, pkgs, hosts := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, t := range l.Trackers {
		if !reApkTracker.MatchString(t.ID) || ids[t.ID] || strings.HasPrefix(t.ID, "ex-") {
			return bad("the name", t.ID)
		}
		ids[t.ID] = true
		if t.Name == "" || len(t.Name) > 80 || len(t.By) > 80 || len(t.Note) > 300 || apkLine(t.Name+t.By+t.Note, 500) != t.Name+t.By+t.Note {
			return bad(t.ID, "its texts")
		}
		if !slices.Contains(apkKinds, t.Kind) {
			return bad(t.ID, t.Kind)
		}
		if len(t.Pkgs)+len(t.Hosts) == 0 {
			return bad(t.ID, "nothing to find it by")
		}
		for _, p := range t.Pkgs {
			if !reApkPkg.MatchString(p) || apkWide(p) || pkgs[p] {
				return bad(t.ID, p)
			}
			pkgs[p] = true
		}
		for _, p := range t.Keep {
			if !reApkPkg.MatchString(p) {
				return bad(t.ID, p)
			}
		}
		for _, h := range t.Hosts {
			if !reApkHost.MatchString(h) || apkWideHost(h) || hosts[h] {
				return bad(t.ID, h)
			}
			hosts[h] = true
		}
		for k, v := range t.Meta {
			if !reApkMeta.MatchString(k) || v != "true" && v != "false" {
				return bad(t.ID, k)
			}
		}
		for _, s := range t.Stop {
			if !reApkStop.MatchString(s) {
				return bad(t.ID, s)
			}
		}
	}
	return l, nil
}

var reNotSlug = regexp.MustCompile(`[^a-z0-9]+`)

// readExodus turns the database of εxodus into trackers. Its names of classes and servers are written
// as search patterns: what isn't a plain name, or several with | between them, is left out.
func readExodus(b []byte) ([]apkTracker, error) {
	type entry struct {
		Name    string            `json:"name"`
		Code    string            `json:"code_signature"`
		Network string            `json:"network_signature"`
		Kinds   []json.RawMessage `json:"categories"`
	}
	var in struct {
		Trackers json.RawMessage `json:"trackers"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	var list []entry
	if err := json.Unmarshal(in.Trackers, &list); err != nil { // it's an object, by number
		m := map[string]entry{}
		if err := json.Unmarshal(in.Trackers, &m); err != nil {
			return nil, err
		}
		for _, k := range slices.SortedFunc(maps.Keys(m), func(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) }) {
			list = append(list, m[k])
		}
	}
	out, ids := []apkTracker{}, map[string]bool{}
	for _, e := range list {
		t := apkTracker{Name: apkLine(e.Name, 80), Kind: "broker"}
		slug := strings.Trim(reNotSlug.ReplaceAllString(strings.ToLower(t.Name), "-"), "-")
		t.ID = "ex-" + slug[:min(len(slug), 50)]
		if slug == "" || ids[t.ID] {
			continue
		}
		for _, p := range strings.Split(e.Code, "|") {
			p = strings.ReplaceAll(strings.Trim(strings.TrimSpace(strings.ReplaceAll(p, `\.`, ".")), ".*^$"), ".", "/") + "/"
			if reApkPkg.MatchString(p) && len(p) > 6 && !apkWide(p) && !slices.Contains(t.Pkgs, p) {
				t.Pkgs = append(t.Pkgs, p)
			}
		}
		for _, h := range strings.Split(e.Network, "|") {
			h = strings.ToLower(strings.Trim(strings.TrimSpace(strings.ReplaceAll(h, `\.`, ".")), ".*^$/"))
			if reApkHost.MatchString(h) && !apkWideHost(h) && !slices.Contains(t.Hosts, h) {
				t.Hosts = append(t.Hosts, h)
			}
		}
		if len(t.Pkgs)+len(t.Hosts) == 0 {
			continue
		}
		var kinds []string
		for _, k := range e.Kinds { // a name, or an object with one
			var s string
			if json.Unmarshal(k, &s) != nil {
				var o struct {
					Name string `json:"name"`
				}
				_ = json.Unmarshal(k, &o)
				s = o.Name
			}
			kinds = append(kinds, strings.ToLower(s))
		}
		has := func(s string) bool {
			return slices.ContainsFunc(kinds, func(k string) bool { return strings.Contains(k, s) })
		}
		switch {
		case has("advert"):
			t.Kind = "ads"
		case has("analytic"):
			t.Kind = "analytics"
		case has("profil"):
		case has("identif"):
			t.Kind = "source"
		case has("crash"):
			t.Kind = "crash"
		default: // a map, a sign-in, a chat window: the app may need it
			t.Off, t.Note = true, "RaidPilot doesn't know this one well. A part of the app may need it."
			if has("locat") {
				t.Kind = "location"
			}
		}
		ids[t.ID] = true
		out = append(out, t)
	}
	if len(out) < 100 || len(out) > 5000 {
		return nil, fmt.Errorf("only %d trackers could be read", len(out))
	}
	return out, nil
}

// apkMerge puts the two lists together. A tracker that RaidPilot's own list has is left out of the other.
func apkMerge(own, more []apkTracker) []apkTracker {
	out := slices.Clone(own)
	var pkgs, hosts []string
	add := func(t apkTracker) { pkgs, hosts = append(pkgs, t.Pkgs...), append(hosts, t.Hosts...) }
	for _, t := range own {
		add(t)
	}
	inPkg := func(p string) bool {
		return slices.ContainsFunc(pkgs, func(o string) bool { return strings.HasPrefix(o, p) || strings.HasPrefix(p, o) })
	}
	inHost := func(h string) bool {
		return slices.ContainsFunc(hosts, func(o string) bool {
			return o == h || strings.HasSuffix(o, "."+h) || strings.HasSuffix(h, "."+o)
		})
	}
	for _, t := range more {
		if slices.ContainsFunc(t.Pkgs, inPkg) {
			continue
		}
		t.Hosts = slices.DeleteFunc(slices.Clone(t.Hosts), inHost)
		if len(t.Pkgs)+len(t.Hosts) == 0 {
			continue
		}
		out = append(out, t)
		add(t)
	}
	return out
}

// readBlocks takes the names of a block list, one a line.
func readBlocks(b []byte) ([]byte, int, error) {
	var out bytes.Buffer
	n := 0
	for ln := range bytes.Lines(b) {
		s := strings.ToLower(strings.TrimPrefix(string(bytes.TrimSpace(ln)), "*."))
		if s == "" || s[0] == '#' || s[0] == '!' {
			continue
		}
		if reApkHost.MatchString(s) && !apkWideHost(s) {
			out.WriteString(s)
			out.WriteByte('\n')
			n++
		}
	}
	if n < 10_000 {
		return nil, 0, fmt.Errorf("only %d servers could be read", n)
	}
	return out.Bytes(), n, nil
}

// ---------- keeping them ----------

func (c *ApkClean) listFile(name string) string { return filepath.Join(c.dir, "lists", name) }

// loadLists reads what was fetched before. RaidPilot's own list is always there.
func (c *ApkClean) loadLists() apkLists {
	var l apkLists
	if b, err := os.ReadFile(c.listFile("lists.json")); err == nil {
		_ = json.Unmarshal(b, &l)
	}
	own, err := checkApkOwn(apkOwnList)
	if err != nil {
		L.Warnf(apkCleaner, "the list of trackers in this version is damaged: %v", err)
	}
	l.own = own
	if b, err := os.ReadFile(c.listFile("own.json")); err == nil {
		if o, err := checkApkOwn(b); err == nil && o.Made > own.Made {
			l.own = o
		}
	} else {
		l.Own.Tag = ""
	}
	if b, err := os.ReadFile(c.listFile("exodus.json")); err == nil {
		l.exodus, _ = readExodus(b)
	}
	if l.exodus == nil {
		l.Exodus.Tag, l.Exodus.Count = "", 0
	}
	if _, err := os.Stat(c.listFile("blocks.txt")); err != nil {
		l.Blocks.Tag, l.Blocks.Count = "", 0
	}
	c.loadMalware(&l)
	l.merge()
	return l
}

func (l *apkLists) merge() {
	l.Own.Count, l.Exodus.Count = len(l.own.Trackers), len(l.exodus)
	l.all = apkMerge(l.own.Trackers, l.exodus)
}

func (c *ApkClean) trackers() []apkTracker {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lists.all
}

// due says whether it's time to look. After a look that didn't get everything, the next one is after
// six hours.
func (l *apkLists) due(every int, now time.Time) bool {
	if every < 0 {
		return false
	}
	wait := time.Duration(cmp.Or(every, 1)) * 24 * time.Hour
	if l.Own.Error+l.Exodus.Error+l.Blocks.Error+l.malwareError() != "" {
		wait = min(wait, 6*time.Hour)
	}
	return now.Sub(l.Last) >= wait || l.Last.After(now)
}

func (l *apkLists) view(every int, now time.Time) map[string]any {
	src := func(id, name, what, by string, s apkSource) map[string]any {
		out := map[string]any{"id": id, "name": name, "what": what, "by": by, "count": s.Count, "error": s.Error}
		if !s.At.IsZero() {
			out["at"] = s.At
		}
		return out
	}
	out := map[string]any{"every": cmp.Or(every, 1), "trackers": len(l.all), "servers": l.Blocks.Count, "made": l.own.Made, "sources": []any{
		src("own", "RaidPilot's own list", "trackers", "https://github.com/elremeithi/s71-hub/blob/main/hub/apk_trackers.json", l.Own),
		src("exodus", "εxodus", "trackers", "https://reports.exodus-privacy.eu.org/en/trackers/", l.Exodus),
		src("blocks", "HaGeZi's block list", "servers", "https://github.com/hagezi/dns-blocklists", l.Blocks),
		src("rules", "RaidPilot's own rules", "ways malware behaves", "https://github.com/elremeithi/s71-hub/blob/main/hub/apk_malware.json", l.Rules),
		src("spies", "Echap's list of spying apps", "apps", "https://github.com/AssoEchap/stalkerware-indicators", l.Spies),
		src("spyFiles", "The files of those apps", "files", "https://github.com/AssoEchap/stalkerware-indicators", l.SpyFiles),
		src("reports", "Zimperium's reports", "files with malware", "https://github.com/Zimperium/IOC", l.Reports),
		src("danger", "HaGeZi's dangerous servers", "servers", "https://github.com/hagezi/dns-blocklists", l.Danger)}}
	if !l.Last.IsZero() {
		out["last"] = l.Last
	}
	return out
}

// errApkLater adds nothing to the words: it marks an answer that may be better in a moment.
var errApkLater = errors.New("")

var apkPause = 3 * time.Second

var apkWeb = &http.Client{Timeout: 2 * time.Minute}

// apkFetch gets a list. It gives nothing when it's still the one with this tag.
func apkFetch(ctx context.Context, u, tag string, most int64) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "RaidPilot")
	if tag != "" {
		req.Header.Set("If-None-Match", tag)
	}
	res, err := apkWeb.Do(req)
	if err != nil {
		return nil, "", errors.New("it didn't answer")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotModified && tag != "":
		return nil, tag, nil
	case res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests:
		return nil, "", fmt.Errorf("it answered %d%w", res.StatusCode, errApkLater)
	case res.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("it answered %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, most+1))
	if err != nil {
		return nil, "", errors.New("it stopped halfway")
	}
	if int64(len(b)) > most {
		return nil, "", errors.New("it's much bigger than it should be")
	}
	return b, res.Header.Get("ETag"), nil
}

// Look gets the newest lists.
func (c *ApkClean) Look(ctx context.Context) {
	c.looking.Lock()
	defer c.looking.Unlock()
	ctx, done := c.fetch(ctx)
	defer done()
	c.mu.Lock()
	l := c.lists
	c.mu.Unlock()
	malware := c.Malware()
	was, before := len(l.all), l.Own.At
	one := func(s *apkSource, name, u string, most int64, take func(b []byte) (func(), []byte, error)) {
		if !malware && (s == &l.Rules || s == &l.Spies || s == &l.SpyFiles || s == &l.Reports || s == &l.Danger) {
			return
		}
		b, tag, err := apkFetch(ctx, u, s.Tag, most)
		for i := 1; errors.Is(err, errApkLater) && i <= 3; i++ { // busy for a moment
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(i) * apkPause):
			}
			b, tag, err = apkFetch(ctx, u, s.Tag, most)
		}
		if err == nil && b == nil {
			s.At, s.Error = time.Now(), ""
			return
		}
		var use func()
		if err == nil {
			use, b, err = take(b)
			if err != nil {
				L.Warnf(apkCleaner, "%s was refused: %v", u, err)
				err = errors.New("what it sent can't be used, so the last good one stays")
			}
		}
		if err == nil {
			err = writeFileAtomic(c.listFile(name), b, 0o644)
		}
		if err != nil {
			s.Error = err.Error()
			return
		}
		use()
		s.Tag, s.At, s.Error = tag, time.Now(), ""
	}
	one(&l.Own, "own.json", c.src.own, 4<<20, func(b []byte) (func(), []byte, error) {
		o, err := checkApkOwn(b)
		return func() {
			if o.Made > l.own.Made { // this version of RaidPilot may have a newer one in it
				l.own = o
			}
		}, b, err
	})
	one(&l.Exodus, "exodus.json", c.src.exodus, 16<<20, func(b []byte) (func(), []byte, error) {
		x, err := readExodus(b)
		return func() { l.exodus = x }, b, err
	})
	one(&l.Blocks, "blocks.txt", c.src.blocks, 40<<20, func(b []byte) (func(), []byte, error) {
		b, n, err := readBlocks(b)
		return func() { l.Blocks.Count = n }, b, err
	})
	one(&l.Rules, "rules.json", c.src.rules, 4<<20, func(b []byte) (func(), []byte, error) {
		o, err := checkApkRules(b)
		return func() {
			if o.Made > l.rules.Made {
				l.rules, l.rulesRaw = o, b
			}
			l.Rules.Count = len(l.rules.Rules)
		}, b, err
	})
	one(&l.Spies, "spies.json", c.src.spies, 8<<20, func(b []byte) (func(), []byte, error) {
		x, err := readSpies(b)
		return func() { l.spies, l.Spies.Count = x, len(x) }, mustJSON(x), err
	})
	one(&l.SpyFiles, "spyfiles.txt", c.src.spyFiles, 16<<20, func(b []byte) (func(), []byte, error) {
		b, n, err := readSpyFiles(b)
		return func() { l.SpyFiles.Count = n }, b, err
	})
	one(&l.Reports, "reports.txt", c.src.reports, 80<<20, func(b []byte) (func(), []byte, error) {
		b, hosts, n, err := readReports(b)
		if err == nil {
			err = writeFileAtomic(c.listFile("servers.txt"), hosts, 0o644)
		}
		return func() { l.Reports.Count = n }, b, err
	})
	one(&l.Danger, "danger.txt", c.src.danger, 60<<20, func(b []byte) (func(), []byte, error) {
		b, n, err := readBlocks(b)
		return func() { l.Danger.Count = n }, b, err
	})
	if ctx.Err() != nil && l.Own.At.Equal(before) {
		return // the hub stops, or the page was closed
	}
	l.Last = time.Now()
	l.merge()
	c.mu.Lock()
	defer c.mu.Unlock()
	l.Clam = c.lists.Clam // the virus scanner's look may have ended meanwhile
	c.lists = l
	if err := writeFileAtomic(c.listFile("lists.json"), mustJSON(l), 0o644); err != nil {
		L.Warnf(apkCleaner, "keeping the lists of trackers: %v", err)
	}
	c.newerAt = time.Now() // the apps that are here are checked again
	defer c.wake()
	if n := len(l.all); n != was {
		L.Infof(apkCleaner, "the lists have %d trackers now, %d before", n, was)
	}
}

// blocked says which of these servers the block list has, themselves or as a part of a bigger name.
func (c *ApkClean) blocked(hosts []string) map[string]bool { return c.onList("blocks.txt", hosts) }

func (c *ApkClean) onList(list string, hosts []string) map[string]bool {
	out := map[string]bool{}
	f, err := os.Open(c.listFile(list))
	if err != nil || len(hosts) == 0 {
		return out
	}
	defer f.Close()
	names := map[string][]string{} // a name on the list -> the servers it's about
	for _, h := range hosts {
		for n := h; strings.Contains(n, "."); _, n, _ = strings.Cut(n, ".") {
			names[n] = append(names[n], h)
		}
	}
	for s := bufio.NewScanner(f); s.Scan(); {
		for _, h := range names[string(s.Bytes())] {
			out[h] = true
		}
	}
	return out
}
