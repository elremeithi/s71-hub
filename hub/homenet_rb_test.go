package main

import (
	"strings"
	"testing"
	"time"
)

func TestUPSReplaceFlag(t *testing.T) {
	_, n, said, _ := hnEnv(t)
	n.st.Settings.UPS = "fixture.invalid:3493"
	n.st.Settings.UPSName = "ups"
	// The replacement advisory is now opt-in.
	n.st.Settings.UPSReplaceNotice = true
	at := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
	step := func(u *upsNow) {
		at = at.Add(10 * time.Second)
		n.upsStep(at, n.st.Settings, u, nil)
	}
	for _, s := range []string{"OL", "OL CHRG", "OL CAL", "OL LB", "OL XRB", "OL RB_TEST", "OL BYPASS"} {
		for _, v := range []string{"", "0", "1", "99", "unknown"} {
			u := upsLike(s, 100)
			u.Vars["battery.charge"] = v
			u.Vars["battery.runtime"] = v
			u.Vars["battery.date"] = "1999-01-01"
			u.Vars["vendor.health"] = "RB"
			if v == "" {
				delete(u.Vars, "battery.charge")
				delete(u.Vars, "battery.runtime")
			}
			step(u)
		}
	}
	if len(*said) != 0 {
		t.Fatal("unexpected wear inference")
	}
	step(upsLike("OL\tRB CHRG", 100))
	step(upsLike("OL", 100))
	if len(*said) != 1 {
		t.Fatal("missing flag")
	}
	notice := (*said)[0]
	if notice.level != "WARNING" || !strings.Contains(notice.text, "RB") || strings.Contains(notice.text, "worn out") {
		t.Fatalf("unsupported diagnosis: %s %s", notice.subject, notice.text)
	}
	step(upsLike("OL RB", 100))
	if len(*said) != 1 {
		t.Fatal("repeat warning")
	}
	at = at.Add(7 * 24 * time.Hour)
	u := upsLike("OL RB", 100)
	delete(u.Vars, "battery.charge")
	step(u)
	if len(*said) != 2 {
		t.Fatal("missing repeat")
	}
}
