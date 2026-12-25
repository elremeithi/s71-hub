// Package jail takes the network away from a program and everything it starts, for the browsers
// that run in a container (S71-Browser, S71-Fastmail).
//
// Before such a browser starts, the kernel is told (with a seccomp filter) that this process, and
// everything it ever starts, can't make a network socket: only sockets of the kind that are files
// in this container. One of those is the way out that the container gives it (package socks).
//
// The filter can't be taken off again, not by the browser and not by someone who has taken it
// over, and needs no extra rights for the container. A proxy setting alone would be a request; a
// firewall in the container would need NET_ADMIN.
package jail

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"syscall"
	"unsafe"
)

const (
	seccompSetModeFilter = 1
	seccompTSync         = 1 // for all of this program's threads
	prSetNoNewPrivs      = 38

	retAllow = 0x7fff0000
	retErrno = 0x00050000

	afUnix = 1
)

// auditArch names the machine whose system call numbers the filter knows. Others are refused: a
// 64-bit kernel also takes 32-bit calls, which have other numbers.
var auditArch = map[string]uint32{"amd64": 0xc000003e, "arm64": 0xc00000b7}

// System calls that make sockets some other way, reach into other processes, or leave something
// behind in the kernel that wiping the files wouldn't remove. The numbers above 400 are the same
// on every machine.
var refusedCalls = []uint32{
	425, 426, 427, // io_uring: its own way to make sockets, which filters don't see
	438, // pidfd_getfd: takes another process's socket
	syscall.SYS_PTRACE, sysProcessVMReadv, sysProcessVMWritev,
	syscall.SYS_ADD_KEY, syscall.SYS_REQUEST_KEY, syscall.SYS_KEYCTL,
	syscall.SYS_MQ_OPEN,
	sysBPF, syscall.SYS_PERF_EVENT_OPEN, sysUserfaultfd,
}

// Shared memory, semaphores and queues of the old kind outlive the program that made them. The
// browser does without; the screen's side needs the memory.
var ipcCalls = []uint32{syscall.SYS_SHMGET, syscall.SYS_SEMGET, syscall.SYS_MSGGET}

type bpf struct {
	code   uint16
	jt, jf uint8
	k      uint32
}

// filter is the program the kernel runs on each system call.
func filter(arch string, refuse []uint32) ([]bpf, error) {
	audit, ok := auditArch[arch]
	if !ok {
		return nil, fmt.Errorf("no filter for %s", arch)
	}
	const (
		load   = 0x20 // the word at offset k
		ifSame = 0x15 // == k
		ifMore = 0x35 // >= k
		ret    = 0x06
	)
	no := func(e syscall.Errno) bpf { return bpf{ret, 0, 0, retErrno | uint32(e)} }
	p := []bpf{
		{load, 0, 0, 4}, // which machine
		{ifSame, 1, 0, audit},
		no(syscall.ENOSYS),
		{load, 0, 0, 0},            // which call
		{ifMore, 0, 1, 0x40000000}, // amd64's "x32" calls, numbered from here
		no(syscall.ENOSYS),
	}
	for _, n := range refuse {
		p = append(p, bpf{ifSame, 0, 1, n}, no(syscall.EPERM))
	}
	return append(p,
		bpf{ifSame, 2, 0, syscall.SYS_SOCKET},
		bpf{ifSame, 1, 0, syscall.SYS_SOCKETPAIR},
		bpf{ret, 0, 0, retAllow},
		bpf{load, 0, 0, 16}, // the first argument, which kind of socket (the kernel reads 32 bits of it too)
		bpf{ifSame, 0, 1, afUnix},
		bpf{ret, 0, 0, retAllow},
		no(syscall.EAFNOSUPPORT)), nil
}

// noNetwork puts the filter on this program.
func noNetwork(refuse []uint32) error {
	p, err := filter(runtime.GOARCH, refuse)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	if _, _, e := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); e != 0 {
		return fmt.Errorf("no_new_privs: %w", e)
	}
	prog := struct {
		n uint16
		p *bpf
	}{uint16(len(p)), &p[0]}
	if r, _, e := syscall.RawSyscall(sysSeccomp, seccompSetModeFilter, seccompTSync, uintptr(unsafe.Pointer(&prog))); e != 0 || r != 0 {
		return fmt.Errorf("seccomp: %v (thread %d)", e, r)
	}
	return nil
}

// Run becomes a program without a network: [-screen] program arguments…
func Run(args []string) error {
	refuse := slices.Concat(refusedCalls, ipcCalls)
	if len(args) > 0 && args[0] == "-screen" {
		refuse, args = refusedCalls, args[1:]
	}
	if len(args) == 0 {
		return errors.New("nothing to run")
	}
	path, err := exec.LookPath(args[0])
	if err != nil {
		return err
	}
	if err := noNetwork(refuse); err != nil {
		return err // never without it
	}
	return syscall.Exec(path, args, os.Environ())
}

// Test, run inside the jail, says what still gets out. Nothing should.
func Test() error {
	for _, c := range []struct {
		name               string
		family, kind, prot int
	}{
		{"IPv4", syscall.AF_INET, syscall.SOCK_STREAM, 0}, {"IPv4 UDP", syscall.AF_INET, syscall.SOCK_DGRAM, 0},
		{"IPv6", syscall.AF_INET6, syscall.SOCK_STREAM, 0}, {"IPv6 UDP", syscall.AF_INET6, syscall.SOCK_DGRAM, 0},
		{"netlink", syscall.AF_NETLINK, syscall.SOCK_RAW, 0}, {"packet", syscall.AF_PACKET, syscall.SOCK_RAW, 0},
		{"vsock", 40, syscall.SOCK_STREAM, 0},
	} {
		fd, err := syscall.Socket(c.family, c.kind, c.prot)
		if err == nil {
			syscall.Close(fd)
			return errors.New("the browser could make its own network connections (" + c.name + ")")
		}
	}
	var params [120]byte
	if fd, _, e := syscall.RawSyscall(425, 8, uintptr(unsafe.Pointer(&params)), 0); e != syscall.EPERM {
		syscall.Close(int(fd))
		return errors.New("the browser could use io_uring")
	}
	a, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return fmt.Errorf("the browser can't use local sockets: %w", err)
	}
	syscall.Close(a[0])
	syscall.Close(a[1])
	if _, err := net.InterfaceAddrs(); err == nil {
		return errors.New("the browser could see the network's addresses")
	}
	return nil
}
