//go:build windows

package folder

import "syscall"

func hideDirOS(p string) {
	if ptr, err := syscall.UTF16PtrFromString(p); err == nil {
		_ = syscall.SetFileAttributes(ptr, syscall.FILE_ATTRIBUTE_HIDDEN)
	}
}
