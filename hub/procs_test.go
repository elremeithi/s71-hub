package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestHexAddr(t *testing.T) {
	for in, want := range map[string]string{
		"0100007F:01BD":                         "127.0.0.1",
		"1701A8C0:D2F0":                         "192.168.1.23",
		"0000000000000000FFFF00001701A8C0:01BD": "192.168.1.23",
	} {
		if got := hexAddr(in); got != want {
			t.Errorf("hexAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSamplerSeesWriter runs a process that writes to disk and checks it tops the write list. Linux
// adds a finished child's I/O to its parent, so the writer is dd or the shell that runs it.
func TestSamplerSeesWriter(t *testing.T) {
	out := filepath.Join(t.TempDir(), "big")
	cmd := exec.Command("sh", "-c", "while :; do dd if=/dev/zero of="+out+" bs=1M count=64 conv=fsync status=none; done")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	// dd too, not only the shell: one still writing would put its file back while the folder is removed.
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	s := &Sampler{root: "/proc"}
	if _, err := s.Sample(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	s.last = nil
	a, err := s.Sample()
	if err != nil {
		t.Fatal(err)
	}
	if !a.Available || len(a.Groups) == 0 {
		t.Fatalf("bad sample: %+v", a)
	}
	var top ActivityGroup
	for _, g := range a.Groups {
		if g.Write > top.Write {
			top = g
		}
	}
	t.Logf("top writer: %s (%s) %.1f MB/s, %d groups, fullIO=%v, disks=%d", top.Name, top.Kind, top.Write/1e6, len(a.Groups), a.FullIO, len(a.Disks))
	if (top.Name != "dd" && top.Name != "sh") || top.Write < 1e6 {
		if _, err := os.Stat("/proc/self/io"); err != nil {
			t.Skip("no per-process I/O accounting here")
		}
		t.Fatalf("expected the dd loop as the top writer, got %+v", top)
	}
}
