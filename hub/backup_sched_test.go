package main

import (
	"testing"
	"time"
)

func TestBackupDue(t *testing.T) {
	loc := time.UTC
	at := func(s string) time.Time { v, _ := time.ParseInLocation("2006-01-02 15:04", s, loc); return v }
	cases := []struct {
		st  BackupState
		now string
		key string
		due bool
	}{
		{BackupState{At: "03:00"}, "2026-12-24 03:10", "2026-12-24T03:00", true},
		{BackupState{At: "03:00"}, "2026-12-24 02:59", "", false},
		{BackupState{At: "03:00"}, "2026-12-24 06:00", "", false}, // the hub was off when it was due
		{BackupState{At: "03:00", Every: "6h"}, "2026-12-24 15:20", "2026-12-24T15:00", true},
		{BackupState{At: "03:00", Every: "6h"}, "2026-12-24 01:05", "2026-12-23T21:00", false}, // 4 h late: skipped
		{BackupState{At: "03:00", Every: "6h"}, "2026-12-24 21:01", "2026-12-24T21:00", true},
		{BackupState{At: "00:30", Every: "1h"}, "2026-12-24 13:31", "2026-12-24T13:30", true},
		{BackupState{At: "00:30", Every: "1h"}, "2026-12-24 13:29", "", false},
		{BackupState{At: "03:00", Every: "weekly", Day: 4}, "2026-12-24 03:01", "2026-12-24T03:00", true}, // a Thursday
		{BackupState{At: "03:00", Every: "weekly", Day: 1}, "2026-12-24 03:01", "", false},
		{BackupState{At: "03:00", Every: "monthly", Day: 24}, "2026-12-24 04:00", "2026-12-24T03:00", true},
		{BackupState{At: "03:00", Every: "monthly", Day: 1}, "2026-12-24 04:00", "", false},
	}
	for _, c := range cases {
		key, due := backupDue(c.st, at(c.now))
		if due != c.due || (c.due && key != c.key) {
			t.Errorf("%+v at %s: %q %v, want %q %v", c.st, c.now, key, due, c.key, c.due)
		}
	}
}
