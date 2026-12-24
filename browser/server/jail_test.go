package main

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// The filter can't be taken off again, so it's tried in a copy of this test program.
func TestMain(m *testing.M) {
	switch os.Getenv("JAIL_TEST") {
	case "open": // the same questions without the jail
		if err := jailTest(); err != nil {
			println(err.Error())
			os.Exit(3)
		}
		os.Exit(0)
	case "jailed", "screen":
		args := []string{"/proc/self/exe"}
		if os.Getenv("JAIL_TEST") == "screen" {
			args = append([]string{"-screen"}, args...)
		}
		os.Setenv("JAIL_TEST", "open")
		println(jail(args).Error()) // it only comes back when it failed
		os.Exit(4)
	}
	os.Exit(m.Run())
}

func TestJail(t *testing.T) {
	run := func(how string) (string, int) {
		c := exec.Command("/proc/self/exe")
		c.Env = append(os.Environ(), "JAIL_TEST="+how)
		out, _ := c.CombinedOutput()
		return strings.TrimSpace(string(out)), c.ProcessState.ExitCode()
	}
	// The check has to find something without the jail, or it would prove nothing with it.
	if out, code := run("open"); code != 3 || !strings.Contains(out, "network connections") {
		t.Fatalf("without the jail: %d %q", code, out)
	}
	for _, how := range []string{"jailed", "screen"} {
		if out, code := run(how); code != 0 {
			t.Errorf("%s: %d %s", how, code, out)
		}
	}
}

// play runs the filter's program on a system call, as the kernel would.
func play(t *testing.T, p []bpf, arch, nr, arg0 uint32) uint32 {
	t.Helper()
	data := map[uint32]uint32{0: nr, 4: arch, 16: arg0}
	var a uint32
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c.code {
		case 0x20:
			a = data[c.k]
		case 0x15, 0x35:
			if (c.code == 0x15 && a == c.k) || (c.code == 0x35 && a >= c.k) {
				i += int(c.jt)
			} else {
				i += int(c.jf)
			}
		case 0x06:
			return c.k
		}
	}
	t.Fatal("the filter ends without an answer")
	return 0
}

func TestFilter(t *testing.T) {
	p, err := filter(runtime.GOARCH, append(refusedCalls, ipcCalls...))
	if err != nil {
		t.Skip(err)
	}
	arch := auditArch[runtime.GOARCH]
	no := func(e syscall.Errno) uint32 { return retErrno | uint32(e) }
	for _, c := range []struct {
		name          string
		arch, nr, arg uint32
		want          uint32
	}{
		{"local socket", arch, syscall.SYS_SOCKET, syscall.AF_UNIX, retAllow},
		{"local pair", arch, syscall.SYS_SOCKETPAIR, syscall.AF_UNIX, retAllow},
		{"IPv4", arch, syscall.SYS_SOCKET, syscall.AF_INET, no(syscall.EAFNOSUPPORT)},
		{"IPv6", arch, syscall.SYS_SOCKET, syscall.AF_INET6, no(syscall.EAFNOSUPPORT)},
		{"packet", arch, syscall.SYS_SOCKET, syscall.AF_PACKET, no(syscall.EAFNOSUPPORT)},
		{"IPv4 pair", arch, syscall.SYS_SOCKETPAIR, syscall.AF_INET, no(syscall.EAFNOSUPPORT)},
		{"io_uring", arch, 425, 0, no(syscall.EPERM)},
		{"another process's socket", arch, 438, 0, no(syscall.EPERM)},
		{"ptrace", arch, syscall.SYS_PTRACE, 0, no(syscall.EPERM)},
		{"shared memory", arch, syscall.SYS_SHMGET, 0, no(syscall.EPERM)},
		{"read", arch, syscall.SYS_READ, 0, retAllow},
		{"32-bit call", 0x40000003, 102, 0, no(syscall.ENOSYS)},
		{"x32 call", arch, 0x40000000 | syscall.SYS_SOCKET, syscall.AF_INET, no(syscall.ENOSYS)},
	} {
		if got := play(t, p, c.arch, c.nr, c.arg); got != c.want {
			t.Errorf("%s: %#x, want %#x", c.name, got, c.want)
		}
	}
	if _, err := filter("riscv64", nil); err == nil {
		t.Error("a machine without a filter must be refused")
	}
}
