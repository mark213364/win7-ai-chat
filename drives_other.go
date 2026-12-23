//go:build !windows
// +build !windows

package main

import "os"

type driveInfo struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

func enumerateDrives() ([]driveInfo, error) {
	return []driveInfo{{Path: string(os.PathSeparator), Type: "filesystem"}}, nil
}
