//go:build !windows
// +build !windows

package main

import "errors"

func protectSecret([]byte) ([]byte, error) {
	return nil, errors.New("API key encryption is available only on Windows")
}

func unprotectSecret([]byte) ([]byte, error) {
	return nil, errors.New("API key decryption is available only on Windows")
}
