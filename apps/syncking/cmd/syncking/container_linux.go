package main

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// dropPrivileges applies the PUID/PGID/UMASK convention used by NAS systems
// such as Unraid: when started as root inside a container, take ownership of
// the config directory and keep running as the given user so synced files
// belong to that user instead of root.
func dropPrivileges(home string) {
	if m := os.Getenv("UMASK"); m != "" {
		if v, err := strconv.ParseUint(m, 8, 32); err == nil {
			syscall.Umask(int(v))
		}
	}
	uid, err1 := strconv.Atoi(os.Getenv("PUID"))
	gid, err2 := strconv.Atoi(os.Getenv("PGID"))
	if err1 != nil || err2 != nil || os.Getuid() != 0 || uid == 0 {
		return
	}
	_ = os.MkdirAll(home, 0o755)
	_ = filepath.Walk(home, func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			_ = os.Lchown(p, uid, gid)
		}
		return nil
	})
	if err := syscall.Setgroups([]int{gid}); err != nil {
		log.Fatalf("PGID: %v", err)
	}
	if err := syscall.Setgid(gid); err != nil {
		log.Fatalf("PGID: %v", err)
	}
	if err := syscall.Setuid(uid); err != nil {
		log.Fatalf("PUID: %v", err)
	}
}
