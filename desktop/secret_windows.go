package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Passwords and session tokens are sealed with DPAPI: only this Windows user
// account on this PC can read them back.
func dpapiProtect(b []byte) ([]byte, error) {
	return dpapi(b, true)
}

func dpapiUnprotect(b []byte) ([]byte, error) {
	return dpapi(b, false)
}

func dpapi(b []byte, protect bool) ([]byte, error) {
	if len(b) == 0 {
		return nil, nil
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
