//go:build windows
// +build windows

package main

import (
	"errors"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

type shellFileOperationInfo struct {
	Window uintptr
	Operation uint32
	From *uint16
	To *uint16
	Flags uint16
	Aborted int32
	NameMappings uintptr
	ProgressTitle *uint16
}

var (
	shell32 = syscall.NewLazyDLL("shell32.dll")
	shFileOperationW = shell32.NewProc("SHFileOperationW")
	getFileAttributesW = processKernel32.NewProc("GetFileAttributesW")
)

func isReparsePoint(path string) bool {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil { return true }
	attributes, _, callErr := getFileAttributesW.Call(uintptr(unsafe.Pointer(name)))
	if attributes == ^uintptr(0) && callErr != syscall.Errno(0) { return true }
	return uint32(attributes)&0x00000400 != 0 // FILE_ATTRIBUTE_REPARSE_POINT
}

// moveFileToRecycleBin uses SHFileOperationW with FOF_ALLOWUNDO.
// It never falls back to os.Remove or permanent deletion.
func moveFileToRecycleBin(path string) error {
	from, err := syscall.UTF16FromString(path)
	if err != nil { return err }
	// SHFileOperation requires a double-NUL-terminated source list.
	from = append(from, 0)
	info := shellFileOperationInfo{
		Operation: 3, // FO_DELETE
		From: &from[0],
		Flags: 0x0040 | 0x0010 | 0x0400 | 0x0004, // ALLOWUNDO | NOCONFIRMATION | NOERRORUI | SILENT
	}
	result, _, callErr := shFileOperationW.Call(uintptr(unsafe.Pointer(&info)))
	if result != 0 { return fmt.Errorf("Windows не смогла переместить файл в Корзину (код %d)", result) }
	if info.Aborted != 0 { return errors.New("операция перемещения в Корзину была отменена Windows") }
	if callErr != syscall.Errno(0) { /* SHFileOperation reports its status as the return value. */ }
	return nil
}

type winTrustGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type winTrustFileInfo struct {
	Size uint32
	FilePath *uint16
	FileHandle uintptr
	KnownSubject *winTrustGUID
}

type winTrustData struct {
	Size uint32
	PolicyCallbackData uintptr
	SIPClientData uintptr
	UIChoice uint32
	RevocationChecks uint32
	UnionChoice uint32
	FileInfo uintptr
	StateAction uint32
	StateData uintptr
	URLReference *uint16
	ProviderFlags uint32
	UIContext uint32
}

var (
	wintrust = syscall.NewLazyDLL("wintrust.dll")
	winVerifyTrust = wintrust.NewProc("WinVerifyTrust")
	genericVerifyV2 = winTrustGUID{Data1:0x00AAC56B, Data2:0xCD44, Data3:0x11D0, Data4:[8]byte{0x8C,0xC2,0x00,0xC0,0x4F,0xC2,0x95,0xEE}}
)

func trustedProgramRoots() []string {
	roots := []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramW6432")}
	result := make([]string, 0, len(roots))
	for _, root := range roots {
		if strings.TrimSpace(root) == "" { continue }
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil { continue }
		result = append(result, filepath.Clean(resolved))
	}
	return result
}

func pathWithinRoots(path string, roots []string) bool {
	for _, root := range roots {
		rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
		if err != nil { continue }
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) {
			return true
		}
	}
	return false
}

func resolveTrustedProgram(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 || !filepath.IsAbs(raw) {
		return "", errors.New("требуется абсолютный путь к программе")
	}
	if !strings.EqualFold(filepath.Ext(raw), ".exe") {
		return "", errors.New("разрешены только исполняемые файлы .exe")
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(raw))
	if err != nil { return "", fmt.Errorf("программа недоступна: %w", err) }
	resolved = filepath.Clean(resolved)
	if !pathWithinRoots(resolved, trustedProgramRoots()) {
		return "", errors.New("разрешён запуск только из Program Files или Program Files (x86)")
	}
	info, err := os.Stat(resolved)
	if err != nil { return "", err }
	if !info.Mode().IsRegular() { return "", errors.New("цель должна быть обычным файлом") }
	if info.Size() <= 0 || info.Size() > 256*1024*1024 {
		return "", errors.New("размер EXE должен быть от 1 байта до 256 МиБ")
	}
	// Reject reparse points in every existing component to avoid redirected install paths.
	volume := filepath.VolumeName(resolved)
	rest := strings.TrimLeft(strings.TrimPrefix(resolved, volume), string(os.PathSeparator))
	current := volume + string(os.PathSeparator)
	for _, part := range strings.Split(rest, string(os.PathSeparator)) {
		if part == "" { continue }
		current = filepath.Join(current, part)
		if isReparsePoint(current) { return "", errors.New("пути с reparse points запрещены") }
	}
	return resolved, nil
}

func verifyAuthenticode(path string) error {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil { return err }
	fileInfo := winTrustFileInfo{Size:uint32(unsafe.Sizeof(winTrustFileInfo{})), FilePath:name}
	data := winTrustData{
		Size:uint32(unsafe.Sizeof(winTrustData{})),
		UIChoice:2, // WTD_UI_NONE
		RevocationChecks:1, // WTD_REVOKE_WHOLECHAIN
		UnionChoice:1, // WTD_CHOICE_FILE
		FileInfo:uintptr(unsafe.Pointer(&fileInfo)),
		StateAction:1, // WTD_STATEACTION_VERIFY
		ProviderFlags:0x00001000 | 0x00000080, // cached revocation data; exclude root from revocation
	}
	status, _, _ := winVerifyTrust.Call(0, uintptr(unsafe.Pointer(&genericVerifyV2)), uintptr(unsafe.Pointer(&data)))
	data.StateAction = 2 // WTD_STATEACTION_CLOSE
	winVerifyTrust.Call(0, uintptr(unsafe.Pointer(&genericVerifyV2)), uintptr(unsafe.Pointer(&data)))
	runtime.KeepAlive(name)
	runtime.KeepAlive(&fileInfo)
	runtime.KeepAlive(&data)
	if status != 0 { return fmt.Errorf("Authenticode не подтверждён доверенной цепочкой (WinVerifyTrust 0x%08x)", uint32(status)) }
	return nil
}

func hashProgram(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil { return "", err }
	defer file.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(file, 256*1024*1024+1))
	if err != nil { return "", err }
	if n > 256*1024*1024 { return "", errors.New("EXE превышает лимит хеширования 256 МиБ") }
	return hex.EncodeToString(h.Sum(nil)), nil
}

func inspectSignedProgram(raw string) (interface{}, error) {
	path, err := resolveTrustedProgram(raw)
	if err != nil { return nil, err }
	if err := verifyAuthenticode(path); err != nil { return nil, err }
	hash, err := hashProgram(path)
	if err != nil { return nil, err }
	return map[string]interface{}{"path":path, "sha256":hash, "authenticode":"valid", "signature_trusted":true}, nil
}

func launchSignedProgram(raw, expectedHash string) (int, string, error) {
	path, err := resolveTrustedProgram(raw)
	if err != nil { return 0, "", err }
	if err := verifyAuthenticode(path); err != nil { return 0, "", err }
	hash, err := hashProgram(path)
	if err != nil { return 0, "", err }
	if !strings.EqualFold(hash, expectedHash) {
		return 0, "", errors.New("SHA-256 файла изменился после проверки; запуск отменён")
	}
	command := exec.Command(path) // no shell and no caller-controlled arguments
	command.Dir = filepath.Dir(path)
	if err := command.Start(); err != nil { return 0, "", err }
	pid := command.Process.Pid
	_ = command.Process.Release()
	return pid, hash, nil
}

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


func resolveQuarantinedInstaller(raw string) (string, error) {
 raw = strings.TrimSpace(raw)
 if raw == "" || !filepath.IsAbs(raw) || !strings.EqualFold(filepath.Ext(raw), ".exe") {
  return "", errors.New("требуется абсолютный путь к EXE из карантина")
 }
 root, err := installerDownloadDir()
 if err != nil { return "", err }
 resolved, err := filepath.EvalSymlinks(filepath.Clean(raw))
 if err != nil { return "", err }
 if !pathWithinRoots(resolved, []string{root}) { return "", errors.New("разрешены только EXE внутри каталога карантина") }
 info, err := os.Stat(resolved)
 if err != nil { return "", err }
 if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxInstallerDownload { return "", errors.New("недопустимый файл установщика") }
 if isReparsePoint(resolved) { return "", errors.New("reparse points запрещены") }
 return resolved, nil
}

func inspectQuarantinedInstaller(raw string) (interface{}, error) {
 path, err := resolveQuarantinedInstaller(raw)
 if err != nil { return nil, err }
 if err := verifyAuthenticode(path); err != nil { return nil, err }
 hash, err := hashProgram(path)
 if err != nil { return nil, err }
 return map[string]interface{}{"path":path,"sha256":hash,"authenticode":"valid","signature_trusted":true,"status":"quarantined"},nil
}

func runQuarantinedInstaller(raw, expectedHash string) (int, string, error) {
 path, err := resolveQuarantinedInstaller(raw)
 if err != nil { return 0,"",err }
 if err := verifyAuthenticode(path); err != nil { return 0,"",err }
 hash, err := hashProgram(path)
 if err != nil { return 0,"",err }
 if !strings.EqualFold(hash,expectedHash) { return 0,"",errors.New("SHA-256 установщика изменился; запуск отменён") }
 command := exec.Command(path)
 command.Dir = filepath.Dir(path)
 if err := command.Start(); err != nil { return 0,"",err }
 pid := command.Process.Pid
 _ = command.Process.Release()
 return pid,hash,nil
}
