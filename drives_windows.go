//go:build windows
// +build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

type driveInfo struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

var (
	driveKernel32 = syscall.NewLazyDLL("kernel32.dll")
	getLogicalDrives = driveKernel32.NewProc("GetLogicalDrives")
	getDriveTypeW = driveKernel32.NewProc("GetDriveTypeW")
)

func enumerateDrives() ([]driveInfo, error) {
	mask, _, callErr := getLogicalDrives.Call()
	if mask == 0 {
		return nil, callErr
	}
	result := make([]driveInfo, 0, 4)
	for index := 0; index < 26; index++ {
		if mask&(1<<uint(index)) == 0 {
			continue
		}
		root := fmt.Sprintf("%c:\\", 'A'+index)
		ptr, err := syscall.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		kind, _, _ := getDriveTypeW.Call(uintptr(unsafe.Pointer(ptr)))
		typeName := "unknown"
		switch kind {
		case 2: typeName = "removable"
		case 3: typeName = "fixed"
		case 4: typeName = "network"
		case 5: typeName = "optical"
		case 6: typeName = "ram"
		}
		result = append(result, driveInfo{Path: root, Type: typeName})
	}
	return result, nil
}
