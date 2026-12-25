package main

import (
	_ "embed"
	"fmt"
	"strings"
)

// A session that is opened on a phone shows pages the way a phone does: it says it is Firefox on
// Android, so that sites send their mobile pages, and its own bar fits a narrow screen. The rest
// (the size, touch) is the page's part, browser/web/app.js and xpra/web/s71.js. Nothing of its
// protection depends on this.

//go:embed mobile.css
var mobileLook []byte // Firefox's own bar

func mobilePrefs(version, link string) string {
	major, _, _ := strings.Cut(version, ".")
	if major == "" || strings.Trim(major, "0123456789") != "" {
		major = "140"
	}
	var out strings.Builder
	for _, p := range [][2]any{
		{"general.useragent.override", fmt.Sprintf("Mozilla/5.0 (Android 15; Mobile; rv:%[1]s.0) Gecko/%[1]s.0 Firefox/%[1]s.0", major)},
		{"general.appversion.override", "5.0 (Android 15)"},
		{"general.platform.override", "Linux armv81"},
		{"general.oscpu.override", "Linux armv81"},
		// A finger, which can't hover. Touches arrive as clicks and scrolling, so pages aren't told
		// of a touch screen: some would then wait for touches only.
		{"ui.primaryPointerCapabilities", 1},
		{"ui.allPointerCapabilities", 1},
		{"toolkit.legacyUserProfileCustomizations.stylesheets", true},
		// Pages choose their layout as they load, so the first one waits for the phone's size (s71.cfg).
		{"browser.startup.homepage", "about:blank"},
		{"s71.first", link},
	} {
		if s, ok := p[1].(string); ok {
			p[1] = jsString(s)
		}
		fmt.Fprintf(&out, "user_pref(%q, %v);\n", p[0], p[1])
	}
	return out.String()
}
