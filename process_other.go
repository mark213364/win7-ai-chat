//go:build !windows
// +build !windows

package main

import ("errors"; "os"; "path/filepath"; "strings")

type processInfo struct {
	PID uint32 `json:"pid"`
	ParentPID uint32 `json:"parent_pid"`
	Name string `json:"name"`
}

func inspectSignedProgram(path string) (interface{}, error) {
	return nil, errors.New("проверка Authenticode доступна только в Windows")
}

func launchSignedProgram(path, expectedHash string) (int, string, error) {
	return 0, "", errors.New("запуск программ доступен только в Windows")
}

func pathWithinRoots(path string, roots []string) bool {
	for _, root := range roots {
		rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
		if err != nil { continue }
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) { return true }
	}
	return false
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

func inspectQuarantinedInstaller(path string) (interface{}, error) { return nil, errors.New("проверка установщика доступна только в Windows") }
func runQuarantinedInstaller(path, expectedHash string) (int, string, error) { return 0, "", errors.New("запуск установщика доступен только в Windows") }
