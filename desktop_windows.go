//go:build windows
// +build windows

package main

import (
	"errors"
	"strings"
	"syscall"
	"unsafe"
)

type desktopWindowInfo struct {
	HWND uintptr `json:"hwnd"`
	PID uint32 `json:"pid"`
	Process string `json:"process"`
	Title string `json:"title"`
	Left int32 `json:"left"`
	Top int32 `json:"top"`
	Right int32 `json:"right"`
	Bottom int32 `json:"bottom"`
	Foreground bool `json:"foreground"`
}

type desktopRect struct { Left, Top, Right, Bottom int32 }

var (
	desktopUser32 = syscall.NewLazyDLL("user32.dll")
	desktopEnumWindows = desktopUser32.NewProc("EnumWindows")
	desktopIsWindowVisible = desktopUser32.NewProc("IsWindowVisible")
	desktopGetWindowTextLength = desktopUser32.NewProc("GetWindowTextLengthW")
	desktopGetWindowText = desktopUser32.NewProc("GetWindowTextW")
	desktopGetWindowRect = desktopUser32.NewProc("GetWindowRect")
	desktopGetWindowThreadProcessID = desktopUser32.NewProc("GetWindowThreadProcessId")
	desktopGetForegroundWindow = desktopUser32.NewProc("GetForegroundWindow")
	desktopGetSystemMetrics = desktopUser32.NewProc("GetSystemMetrics")
)

// enumerateDesktopWindows is read-only. It reports visible top-level windows only.
func enumerateDesktopWindows() ([]desktopWindowInfo, error) {
	processes, err := enumerateProcesses()
	if err != nil { return nil, err }
	processNames := make(map[uint32]string, len(processes))
	for _, p := range processes { processNames[p.PID] = p.Name }
	foreground, _, _ := desktopGetForegroundWindow.Call()
	windows := make([]desktopWindowInfo, 0, 32)
	callback := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if len(windows) >= 128 { return 0 }
		visible, _, _ := desktopIsWindowVisible.Call(hwnd)
		if visible == 0 { return 1 }
		length, _, _ := desktopGetWindowTextLength.Call(hwnd)
		if length == 0 || length > 512 { return 1 }
		buffer := make([]uint16, int(length)+1)
		read, _, _ := desktopGetWindowText.Call(hwnd, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
		title := strings.TrimSpace(syscall.UTF16ToString(buffer[:read]))
		if title == "" { return 1 }
		var pid uint32
		desktopGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		var rect desktopRect
		ok, _, _ := desktopGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect)))
		if ok == 0 { return 1 }
		windows = append(windows, desktopWindowInfo{
			HWND: hwnd, PID: pid, Process: processNames[pid], Title: title,
			Left: rect.Left, Top: rect.Top, Right: rect.Right, Bottom: rect.Bottom,
			Foreground: hwnd == foreground,
		})
		return 1
	})
	ok, _, callErr := desktopEnumWindows.Call(callback, 0)
	if ok == 0 && callErr != syscall.Errno(0) && len(windows) == 0 { return nil, callErr }
	return windows, nil
}

func desktopScreenInfo() (map[string]interface{}, error) {
	width, _, _ := desktopGetSystemMetrics.Call(0)
	height, _, _ := desktopGetSystemMetrics.Call(1)
	if width == 0 || height == 0 { return nil, errors.New("не удалось определить размер рабочего стола") }
	foreground, _, _ := desktopGetForegroundWindow.Call()
	var pid uint32
	if foreground != 0 { desktopGetWindowThreadProcessID.Call(foreground, uintptr(unsafe.Pointer(&pid))) }
	return map[string]interface{}{
		"width": int(width), "height": int(height),
		"foreground_hwnd": foreground, "foreground_pid": pid,
	}, nil
}


var desktopMessageBox = desktopUser32.NewProc("MessageBoxW")

func showStartupError(message string) {
	text, err := syscall.UTF16PtrFromString(message)
	if err != nil { return }
	caption, err := syscall.UTF16PtrFromString("Win7 AI Chat")
	if err != nil { return }
	desktopMessageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(caption)), 0x10)
}
