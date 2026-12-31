package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHostArrayRebuildLargeCounters(t *testing.T) {
	const start = "mdResync=1\nmdResyncPos=100000000\nmdResyncSize=8000000000\nmdResyncAction=recon D12\nmdResyncCorr=0\nsbName=/private/config/super.dat\nrdevName.12=secretserial\n"
	now := time.Unix(1000, 0)
	a, known := parseHostArray(strings.NewReader(start), nil, now)
	if !known || a == nil || a.Kind != "rebuild" || len(a.Disks) != 1 || a.Disks[0] != "disk12" || a.Progress == nil || *a.Progress != 1.25 {
		t.Fatalf("bad operation: %+v", a)
	}
	b, known := parseHostArray(strings.NewReader(strings.Replace(start, "100000000", "100500000", 1)), a, now.Add(10*time.Second))
	if !known || b.Speed != 51200000 || b.ETA != 157990 {
		t.Fatalf("bad rate: %+v", b)
	}
	m, _ := json.Marshal(b)
	if strings.Contains(string(m), "secret") || strings.Contains(string(m), "/private") {
		t.Fatal("raw data leaked")
	}
}
func TestHostArrayClassification(t *testing.T) {
	for _, tc := range []struct{ action, kind string }{{"recon P Q", "parity-sync"}, {"recon D12 Q", "rebuild-sync"}, {"recon D9 D12", "rebuild"}, {"check P Q", "parity-check"}, {"clear D4", "clear"}, {"unexpected", "array-operation"}} {
		s := "mdResync=1\nmdResyncPos=200\nmdResyncSize=1000\nmdResyncAction=" + tc.action + "\n"
		a, ok := parseHostArray(strings.NewReader(s), nil, time.Now())
		if !ok || a == nil || a.Kind != tc.kind {
			t.Fatalf("%s: %+v", tc.action, a)
		}
	}
}
func TestHostArrayIdlePausedAndUnknown(t *testing.T) {
	for _, tc := range []struct {
		raw           string
		known, paused bool
		nilOp         bool
	}{
		{"Personalities : [raid1]\nunused devices: <none>", false, false, true},
		{"mdResync=0\nmdResyncPos=0\nmdResyncSize=1000\nmdResyncAction=recon D12", true, false, true},
		{"mdResync=0\nmdResyncPos=1000\nmdResyncSize=1000\nmdResyncAction=recon D12", true, false, true},
		{"mdResync=0\nmdResyncPos=200\nmdResyncSize=1000\nmdResyncAction=recon D12", true, true, false},
	} {
		a, known := parseHostArray(strings.NewReader(tc.raw), nil, time.Now())
		if known != tc.known || (a == nil) != tc.nilOp || (a != nil && a.Paused != tc.paused) {
			t.Fatalf("%+v: %+v %t", tc, a, known)
		}
	}
}
