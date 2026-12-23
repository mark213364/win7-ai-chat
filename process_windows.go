//go:build windows
// +build windows

package main

import (
	"errors"
	"fmt"
	"syscall"
	"strings"
	"unsafe"
)

type processInfo struct {
	PID uint32 `json:"pid"`
	ParentPID uint32 `json:"parent_pid"`
	Name string `json:"name"`
}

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
	enumWindows = syscall.NewLazyDLL("user32.dll").NewProc("EnumWindows")
	postMessageW = syscall.NewLazyDLL("user32.dll").NewProc("PostMessageW")
	getWindowThreadProcessID = syscall.NewLazyDLL("user32.dll").NewProc("GetWindowThreadProcessId")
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

func requestProcessClose(pid uint32, expectedName string) (int, error) {
	if pid == 0 || pid == 4 || pid == uint32(syscall.Getpid()) {
		return 0, errors.New("запрос закрытия системного процесса или самого приложения запрещён")
	}
	processes, err := enumerateProcesses()
	if err != nil { return 0, err }
	var actualName string
	for _, process := range processes {
		if process.PID == pid { actualName = process.Name; break }
	}
	if actualName == "" { return 0, errors.New("процесс не найден или недоступен") }
	if !strings.EqualFold(actualName, expectedName) { return 0, fmt.Errorf("имя процесса не совпало: найдено %q", actualName) }
	blocked := map[string]bool{
		"csrss.exe":true, "wininit.exe":true, "services.exe":true,
		"lsass.exe":true, "smss.exe":true, "winlogon.exe":true,
		"system":true, "registry":true,
	}
	if blocked[strings.ToLower(actualName)] { return 0, errors.New("закрытие критического системного процесса запрещено") }

	var posted int
	callback := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		var windowPID uint32
		getWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&windowPID)))
		if windowPID == pid {
			ok, _, _ := postMessageW.Call(hwnd, 0x0010, 0, 0) // WM_CLOSE
			if ok != 0 { posted++ }
		}
		return 1
	})
	ok, _, callErr := enumWindows.Call(callback, 0)
	if ok == 0 && callErr != syscall.Errno(0) { return posted, callErr }
	if posted == 0 { return 0, errors.New("у процесса нет доступных окон для безопасного запроса закрытия") }
	return posted, nil
}
