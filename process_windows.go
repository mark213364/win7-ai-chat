//go:build windows
// +build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"
)

type processInfo struct {
	PID uint32 `json:"pid"`
	ParentPID uint32 `json:"parent_pid"`
	Name string `json:"name"`
}

const maxProcessEntries = 512

type processEntry32 struct {
	Size uint32
	Usage uint32
	ProcessID uint32
	DefaultHeapID uintptr
	ModuleID uint32
	Threads uint32
	ParentProcessID uint32
	BasePriority int32
	Flags uint32
	ExeFile [260]uint16
}

var (
	processKernel32 = syscall.NewLazyDLL("kernel32.dll")
	createToolhelp32Snapshot = processKernel32.NewProc("CreateToolhelp32Snapshot")
	process32FirstW = processKernel32.NewProc("Process32FirstW")
	process32NextW = processKernel32.NewProc("Process32NextW")
)

func enumerateProcesses() ([]processInfo, error) {
	handle, _, callErr := createToolhelp32Snapshot.Call(0x00000002, 0)
	if handle == ^uintptr(0) {
		if callErr != syscall.Errno(0) { return nil, callErr }
		return nil, errors.New("не удалось получить снимок процессов Windows")
	}
	defer syscall.CloseHandle(syscall.Handle(handle))

	entry := processEntry32{Size:uint32(unsafe.Sizeof(processEntry32{}))}
	ok, _, callErr := process32FirstW.Call(handle, uintptr(unsafe.Pointer(&entry)))
	if ok == 0 {
		if callErr != syscall.Errno(0) { return nil, callErr }
		return nil, errors.New("не удалось прочитать список процессов Windows")
	}

	processes := make([]processInfo, 0, 64)
	for {
		processes = append(processes, processInfo{
			PID:entry.ProcessID,
			ParentPID:entry.ParentProcessID,
			Name:syscall.UTF16ToString(entry.ExeFile[:]),
		})
		if len(processes) >= maxProcessEntries { break }
		entry.Size = uint32(unsafe.Sizeof(processEntry32{}))
		ok, _, callErr = process32NextW.Call(handle, uintptr(unsafe.Pointer(&entry)))
		if ok == 0 {
			if errno, isErrno := callErr.(syscall.Errno); isErrno && errno != syscall.ERROR_NO_MORE_FILES {
				return nil, callErr
			}
			break
		}
	}
	return processes, nil
}
