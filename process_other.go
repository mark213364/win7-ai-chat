//go:build !windows
// +build !windows

package main

import "errors"

type processInfo struct {
	PID uint32 `json:"pid"`
	ParentPID uint32 `json:"parent_pid"`
	Name string `json:"name"`
}

func enumerateProcesses() ([]processInfo, error) {
	return nil, errors.New("просмотр процессов доступен только в Windows")
}

func isReparsePoint(path string) bool { return false }

func moveFileToRecycleBin(path string) error {
	return errors.New("Корзина Windows доступна только в Windows")
}

func requestProcessClose(pid uint32, expectedName string) (int, error) {
	return 0, errors.New("управление процессами доступно только в Windows")
}
