//go:build windows
// +build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

var (
	crypt32 = syscall.NewLazyDLL("crypt32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	cryptProtectData = crypt32.NewProc("CryptProtectData")
	cryptUnprotectData = crypt32.NewProc("CryptUnprotectData")
	localFree = kernel32.NewProc("LocalFree")
)

func transformSecret(input []byte, protect bool) ([]byte, error) {
	if len(input) == 0 {
		return []byte{}, nil
	}
	in := dataBlob{cbData: uint32(len(input)), pbData: &input[0]}
	var out dataBlob
	proc := cryptProtectData
	if !protect {
		proc = cryptUnprotectData
	}
	flags := uintptr(1) // CRYPTPROTECT_UI_FORBIDDEN
	ok, _, callErr := proc.Call(
		uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, flags,
		uintptr(unsafe.Pointer(&out)),
	)
	if ok == 0 {
		if callErr != syscall.Errno(0) {
			return nil, callErr
		}
		return nil, errors.New("Windows Data Protection API failed")
	}
	defer localFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	if out.cbData == 0 || out.pbData == nil {
		return []byte{}, nil
	}
	result := make([]byte, out.cbData)
	copy(result, unsafe.Slice(out.pbData, out.cbData))
	return result, nil
}

func protectSecret(input []byte) ([]byte, error) {
	return transformSecret(input, true)
}

func unprotectSecret(input []byte) ([]byte, error) {
	return transformSecret(input, false)
}
