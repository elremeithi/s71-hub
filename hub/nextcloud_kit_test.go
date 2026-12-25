package main

import (
	"os"
	"strings"
	"testing"
)

// The moving kit (nextcloud/move.sh) says how many events, tasks and contacts it saved, so that you
// can compare that with what the hub says after bringing the file in. Both have to count the same
// way. nextcloud/test/test_move.py has the same numbers for the same files.
func TestNextcloudKitCounts(t *testing.T) {
	for file, want := range map[string][3]int{ // events, tasks and the rest
		"../nextcloud/test/awkward.ics":              {4, 1, 1},
		"../nextcloud/test/awkward.vcf":              {0, 0, 3},
		"../nextcloud/test/real/export-personal":     {5, 0, 0},
		"../nextcloud/test/real/export-tasks":        {0, 3, 0},
		"../nextcloud/test/real/web-export-personal": {4, 0, 0},
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		f, err := readCalFile(b)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		var got [3]int
		for _, e := range f.entries {
			switch s := strings.ToUpper(e.text); {
			case strings.HasPrefix(s, "BEGIN:VEVENT"):
				got[0]++
			case strings.HasPrefix(s, "BEGIN:VTODO"):
				got[1]++
			default:
				got[2]++
			}
		}
		if got != want {
			t.Errorf("%s: %v, want %v", file, got, want)
		}
	}
}
