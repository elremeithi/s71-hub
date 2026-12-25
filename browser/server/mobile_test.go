package main

import (
	"strings"
	"testing"
)

func TestMobilePrefs(t *testing.T) {
	for v, want := range map[string]string{"153.9.0esr": "Firefox/153.0", "140.1": "Firefox/140.0", "": "Firefox/140.0", `1"x`: "Firefox/140.0"} {
		p := mobilePrefs(v)
		if !strings.Contains(p, "(Android 15; Mobile; rv:") || !strings.Contains(p, want+`");`) {
			t.Errorf("%q: %s", v, p)
		}
		for line := range strings.Lines(p) {
			if !strings.HasPrefix(line, `user_pref("`) || !strings.HasSuffix(line, ");\n") {
				t.Errorf("%q", line)
			}
		}
	}
	for set, want := range map[string]string{"": "2560x2560", "2560x1600": "2560x2560", "1280x1024": "1280x1280", "x": "2560x2560", "9x9 -x": "2560x2560", "99999x9999": "2560x2560"} {
		if got := screenSize(set); got != want {
			t.Errorf("%q: %s", set, got)
		}
	}
	// A default namespace would leave out Firefox's own HTML parts, the window itself among them.
	if len(mobileLook) == 0 || strings.Contains(string(mobileLook), "@namespace") {
		t.Error("mobile.css")
	}
}
