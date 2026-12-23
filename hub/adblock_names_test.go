package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Ad blockers (uBlock Origin, Brave Shields, AdBlock: EasyList and its cosmetic rules) hide
// page parts whose class or id looks like an ad, on every site and a moment after the page
// draws. ArrDeck's header was named ad-top and vanished that way. This test fails when any
// page in the hub, its apps or the desktop client uses such a name.
var adLikeName = regexp.MustCompile(`(?i)^(` +
	`ads?|adv|ad[-_].*|ads[-_].*|(?-i:ad[A-Z0-9].*)|.*[-_]ads?|.*[-_]ads?[-_].*|` +
	`.*advert.*|.*sponsor.*|.*adsense.*|.*adslot.*|.*adunit.*|.*adbox.*|.*adbanner.*|` +
	`banner|banners?[-_].*|.*[-_]banners?|promo|promos?[-_].*|.*[-_]promos?|` +
	`.*doubleclick.*|.*taboola.*|.*outbrain.*|pub_300x250.*|.*300x250.*|.*728x90.*)$`)

var (
	cssName   = regexp.MustCompile(`[.#]([A-Za-z_][\w-]*)`)
	attrNames = regexp.MustCompile(`\b(?:class|id|className)\s*[=:]\s*["'\x60]([^"'\x60]*)["'\x60]`)
	listNames = regexp.MustCompile(`classList\.(?:add|remove|toggle|contains|replace)\(([^)]*)\)`)
	quoted    = regexp.MustCompile(`["'\x60]([A-Za-z_][\w-]*)["'\x60]`)
	cssBlock  = regexp.MustCompile(`(?s)\{[^{}]*\}`)
	jsSelect  = regexp.MustCompile(`(?:querySelector(?:All)?|getElementById|closest|matches|\$\$?)\(\s*["'\x60]([^"'\x60]*)["'\x60]`)
)

func adLikeNames(path, text string) []string {
	var names []string
	add := func(s string) {
		for _, f := range strings.Fields(s) {
			if strings.ContainsAny(f, "${}<>()") {
				continue
			}
			names = append(names, f)
		}
	}
	if strings.HasSuffix(path, ".css") {
		// selectors only: drop the declarations, so colours like #ad0000 don't count
		for _, m := range cssName.FindAllStringSubmatch(cssBlock.ReplaceAllString(text, "{}"), -1) {
			names = append(names, m[1])
		}
	}
	for _, m := range attrNames.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	for _, m := range listNames.FindAllStringSubmatch(text, -1) {
		for _, q := range quoted.FindAllStringSubmatch(m[1], -1) {
			names = append(names, q[1])
		}
	}
	for _, m := range jsSelect.FindAllStringSubmatch(text, -1) {
		for _, n := range cssName.FindAllStringSubmatch(m[1], -1) {
			names = append(names, n[1])
		}
		if !strings.ContainsAny(m[1], ".#[ ") { // getElementById('x')
			names = append(names, m[1])
		}
	}
	var bad []string
	for _, n := range names {
		if adLikeName.MatchString(n) {
			bad = append(bad, n)
		}
	}
	return bad
}

func TestNoAdBlockerNames(t *testing.T) {
	for _, n := range []string{"ad-top", "ad-tabs", "adBody", "ads", "top-ad", "banner", "sponsored-post", "promo-box"} {
		if !adLikeName.MatchString(n) {
			t.Errorf("%q should count as an ad-like name", n)
		}
	}
	for _, n := range []string{"arr-top", "head", "header", "badge", "load", "add", "address", "admin", "thread-list", "readonly"} {
		if adLikeName.MatchString(n) {
			t.Errorf("%q shouldn't count as an ad-like name", n)
		}
	}
	root := ".."
	if _, err := os.Stat(filepath.Join(root, "apps")); err != nil {
		t.Skip("the repository's apps aren't next to the hub")
	}
	checked := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "dist", "build", "target", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(p)
		if ext != ".css" && ext != ".js" && ext != ".html" && ext != ".go" && ext != ".svelte" && ext != ".tsx" && ext != ".jsx" {
			return nil
		}
		if strings.HasSuffix(p, "_test.go") || strings.HasSuffix(p, ".min.js") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || len(b) > 4<<20 {
			return err
		}
		checked++
		if bad := adLikeNames(p, string(b)); len(bad) > 0 {
			t.Errorf("%s uses names ad blockers hide (they vanish in Brave and with uBlock Origin): %s", p, strings.Join(bad, ", "))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 20 {
		t.Fatalf("only %d files checked: the walk missed the pages", checked)
	}
}
