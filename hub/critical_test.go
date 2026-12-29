package main

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestCritical(t *testing.T) {
	h := testHub(t)
	n := newNotices(h, filepath.Join(t.TempDir(), "n.json"))
	now := time.Now()
	n.now = func() time.Time { return now }
	for range 7 {
		n.loginFailure()
	}
	now = now.Add(5 * time.Minute)
	n.loginFailure()
	n.signal("intrusion", 2)
	if len(n.view()) != 0 {
		t.Fatal("false positive")
	}
	for range 7 {
		n.loginFailure()
	}
	if len(n.view()) != 1 || n.view()[0].Critical != "login" {
		t.Fatal("threshold")
	}
	for range 12 {
		n.loginFailure()
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { n.signal("login", 2) })
	}
	wg.Wait()
	if len(n.view()) != 2 || n.view()[0].Severity != 2 {
		t.Fatal("escalation")
	}
	var ar uArray
	ar.Array.State = "STARTED"
	ar.Array.Disks = []uDisk{{Status: "DISK_NP"}}
	ar.Array.Parities = []uDisk{{Status: "DISK_INVALID"}}
	n.sample(ar)
	if len(n.view()) != 2 {
		t.Fatal("unconfirmed")
	}
	now = now.Add(time.Minute)
	ar.Array.Disks[0].Status = "DISK_DSBL"
	n.sample(ar)
	if len(n.view()) != 4 || !n.coverage()["array"] || n.coverage()["smart"] {
		t.Fatal("storage")
	}
	n.sample(uArray{})
	if n.coverage()["array"] {
		t.Fatal("stale")
	}
	n.signal("rewrite", 1)
	if n.view()[0].Critical != "rewrite" {
		t.Fatal("guard")
	}
}
