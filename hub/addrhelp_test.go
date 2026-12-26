package main

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"testing"
)

// A field that asks for an address says what to write there: each one names an explanation that's in
// addrhelp.js, and each explanation is still used.
func TestAddressExplanations(t *testing.T) {
	b, err := os.ReadFile("web/assets/addrhelp.js")
	if err != nil {
		t.Fatal(err)
	}
	src, _, _ := strings.Cut(string(b), "const ahPart")
	have := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^  (\w+): \{ (?:kind|name):`).FindAllStringSubmatch(src, -1) {
		have[m[1]] = false
	}
	if len(have) < 30 {
		t.Fatalf("only %d explanations read", len(have))
	}
	inline := map[string][]string{"svc": {"radarr", "sonarr", "prowlarr", "mangarr", "mangaharbor"}, "m.app": {"fastmail", "thunderbird"}}
	files, _ := fs.Glob(os.DirFS("web/assets"), "*.js")
	for _, f := range files {
		if f == "addrhelp.js" {
			continue
		}
		b, _ := os.ReadFile(path.Join("web/assets", f))
		for _, m := range regexp.MustCompile(`data-ah="(?:\$\{([\w.]+)\}|(\w+))"`).FindAllStringSubmatch(string(b), -1) {
			keys := inline[m[1]]
			if m[2] != "" {
				keys = []string{m[2]}
			}
			if len(keys) == 0 {
				t.Errorf("%s: data-ah=%q isn't known here", f, m[0])
			}
			for _, k := range keys {
				if _, ok := have[k]; !ok {
					t.Errorf("%s asks for the explanation %q, which addrhelp.js doesn't have", f, k)
				}
				have[k] = true
			}
		}
		// an address of something at home or outside, without an explanation
		for _, m := range regexp.MustCompile(`<input[^>]*placeholder="https?://192\.168[^>]*>`).FindAllString(string(b), -1) {
			if !strings.Contains(m, "data-ah") {
				t.Errorf("%s: a field for an address has no explanation (data-ah): %s", f, m)
			}
		}
	}
	for k, used := range have {
		if !used {
			t.Errorf("no field uses the explanation %q", k)
		}
	}
}
