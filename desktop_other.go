//go:build !windows
// +build !windows

package main

import "errors"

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

func enumerateDesktopWindows() ([]desktopWindowInfo, error) {
	return nil, errors.New("просмотр окон доступен только в Windows")
}

func desktopScreenInfo() (map[string]interface{}, error) {
	return nil, errors.New("информация о рабочем столе доступна только в Windows")
}


func showStartupError(message string) {
	println("Win7 AI Chat:", message)
}

func captureDesktopPNG() ([]byte, int, int, error) {
 return nil, 0, 0, errors.New("захват экрана доступен только в Windows")
}

func desktopClickAt(x, y int, button string) error { return errors.New("управление мышью доступно только в Windows") }
func desktopTypeUnicode(value string) error { return errors.New("ввод с клавиатуры доступен только в Windows") }

func showOverlayCursorAt(x,y int) error { return errors.New("overlay-курсор доступен только в Windows") }
func hideOverlayCursor() error { return errors.New("overlay-курсор доступен только в Windows") }
