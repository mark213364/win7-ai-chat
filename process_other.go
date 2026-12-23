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
