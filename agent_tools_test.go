package main

import (
	"fmt"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func toolArgs(t *testing.T, value interface{}) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil { t.Fatal(err) }
	return string(data)
}

func TestAgentRegistryContainsReadOnlyWindowsTools(t *testing.T) {
	definitions := availableAgentTools()
	found := map[string]bool{}
	for _, definition := range definitions {
		found[definition.Function.Name] = true
		if definition.Function.Parameters["additionalProperties"] != false {
			t.Errorf("%s must reject unknown arguments", definition.Function.Name)
		}
	}
	for _, name := range []string{"calculator", "get_current_time", "list_directory", "read_text_file", "list_processes", "list_drives", "find_files", "create_text_file", "replace_text_file", "request_close_process", "move_file_to_recycle_bin", "inspect_signed_program", "launch_signed_program", "list_windows", "get_screen_info"} {
		if !found[name] { t.Errorf("tool %q is not registered", name) }
	}
}

func TestReadTextFileTool(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(path, []byte("hello from a local file"), 0600); err != nil { t.Fatal(err) }
	value, err := executeAgentTool(context.Background(), "read_text_file", toolArgs(t, map[string]string{"path":path}))
	if err != nil { t.Fatalf("read_text_file failed: %v", err) }
	result := value.(map[string]interface{})
	if result["content"] != "hello from a local file" { t.Fatalf("unexpected content: %#v", result["content"]) }
	if result["bytes"] != len("hello from a local file") { t.Fatalf("unexpected byte count: %#v", result["bytes"]) }
}

func TestReadTextFileRejectsUnsafeInputs(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, ".env")
	if err := os.WriteFile(secret, []byte("TOKEN=do-not-read"), 0600); err != nil { t.Fatal(err) }
	if _, err := executeAgentTool(context.Background(), "read_text_file", toolArgs(t, map[string]string{"path":secret})); err == nil {
		t.Fatal("expected secret file to be blocked")
	}

	binary := filepath.Join(dir, "binary.dat")
	if err := os.WriteFile(binary, []byte{0, 1, 2, 3}, 0600); err != nil { t.Fatal(err) }
	if _, err := executeAgentTool(context.Background(), "read_text_file", toolArgs(t, map[string]string{"path":binary})); err == nil {
		t.Fatal("expected binary file to be rejected")
	}

	large := filepath.Join(dir, "large.txt")
	if err := os.WriteFile(large, []byte(strings.Repeat("x", maxTextFileBytes+1)), 0600); err != nil { t.Fatal(err) }
	if _, err := executeAgentTool(context.Background(), "read_text_file", toolArgs(t, map[string]string{"path":large})); err == nil {
		t.Fatal("expected oversized file to be rejected")
	}

	if _, err := executeAgentTool(context.Background(), "read_text_file", toolArgs(t, map[string]string{"path":"relative.txt"})); err == nil {
		t.Fatal("expected relative path to be rejected")
	}
}

func TestListDirectoryHidesSensitiveEntries(t *testing.T) {
	dir := t.TempDir()
	for name, value := range map[string]string{"visible.txt":"ok", ".env":"secret", "id_rsa":"private"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil { t.Fatal(err) }
	}
	value, err := executeAgentTool(context.Background(), "list_directory", toolArgs(t, map[string]string{"path":dir}))
	if err != nil { t.Fatalf("list_directory failed: %v", err) }
	result := value.(map[string]interface{})
	entries := result["entries"].([]directoryEntry)
	if len(entries) != 1 || entries[0].Name != "visible.txt" {
		t.Fatalf("sensitive entries were not hidden: %#v", entries)
	}
}

func TestListProcessesAdapter(t *testing.T) {
	processes, err := enumerateProcesses()
	if runtime.GOOS == "windows" {
		if err != nil { t.Fatalf("enumerateProcesses failed on Windows: %v", err) }
		if len(processes) == 0 { t.Fatal("expected at least one running process") }
	} else if err == nil {
		t.Fatal("non-Windows adapter should report unsupported")
	}
}

func TestUnknownAgentToolIsRejected(t *testing.T) {
	if _, err := executeAgentTool(context.Background(), "run_shell", "{}"); err == nil {
		t.Fatal("unknown tool must not execute")
	}
}

func TestListDirectoryEnforcesEntryLimit(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < maxDirectoryEntries+25; i++ {
		name := filepath.Join(dir, fmt.Sprintf("file-%03d.txt", i))
		if err := os.WriteFile(name, []byte("x"), 0600); err != nil { t.Fatal(err) }
	}
	value, err := executeAgentTool(context.Background(), "list_directory", toolArgs(t, map[string]string{"path":dir}))
	if err != nil { t.Fatalf("list_directory failed: %v", err) }
	result := value.(map[string]interface{})
	entries := result["entries"].([]directoryEntry)
	if len(entries) != maxDirectoryEntries || result["truncated"] != true {
		t.Fatalf("expected capped result with truncated=true, got %d entries and %#v", len(entries), result["truncated"])
	}
}

func TestSensitiveWindowsAndCredentialPathsAreBlocked(t *testing.T) {
	paths := []string{
		"C:/Windows/System32/config/SAM",
		"C:/Windows/SysWOW64/example.dll",
		"C:/Users/test/AppData/Roaming/Microsoft/Credentials/blob",
		"C:/Users/test/.aws/credentials",
		"C:/Users/test/Google/Chrome/User Data/Default/Login Data",
		"/Users/test/.env.local",
		"/Users/test/config.json",
		"/Users/test/private.pem",
	}
	for _, path := range paths {
		if !isSensitivePath(path) { t.Errorf("expected sensitive path to be blocked: %s", path) }
	}
}

func TestFindFilesSearchesNamesAndSkipsSensitivePaths(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "docs"), 0700); err != nil { t.Fatal(err) }
	if err := os.Mkdir(filepath.Join(root, ".aws"), 0700); err != nil { t.Fatal(err) }
	for path, content := range map[string]string{
		filepath.Join(root, "report-final.txt"): "visible",
		filepath.Join(root, "docs", "report-notes.md"): "visible",
		filepath.Join(root, ".aws", "report-credentials"): "secret",
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil { t.Fatal(err) }
	}
	args := toolArgs(t, map[string]interface{}{"root":root, "query":"report", "max_depth":4})
	value, err := executeAgentTool(context.Background(), "find_files", args)
	if err != nil { t.Fatalf("find_files failed: %v", err) }
	result := value.(map[string]interface{})
	matches := result["matches"].([]searchEntry)
	if len(matches) != 2 { t.Fatalf("expected 2 safe matches, got %#v", matches) }
	for _, match := range matches {
		if strings.Contains(strings.ToLower(match.Path), ".aws") { t.Fatalf("sensitive path leaked into results: %s", match.Path) }
	}
}

func TestFindFilesRejectsInvalidQueryAndBoundsDepth(t *testing.T) {
	root := t.TempDir()
	if _, err := executeAgentTool(context.Background(), "find_files", toolArgs(t, map[string]interface{}{"root":root, "query":" " })); err == nil {
		t.Fatal("expected empty query to be rejected")
	}
	if maxSearchDepth != 6 { t.Fatalf("unexpected maximum search depth: %d", maxSearchDepth) }
}

func TestListDrivesAdapter(t *testing.T) {
	drives, err := enumerateDrives()
	if err != nil { t.Fatalf("enumerateDrives failed: %v", err) }
	if len(drives) == 0 { t.Fatal("expected at least one logical drive") }
}

func TestWriteToolsRequireApprovalAndRespectCreateReplaceModes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "draft.txt")
	args := toolArgs(t, map[string]string{"path":path, "content":"first version"})
	if _, err := executeRegisteredAgentTool(context.Background(), "create_text_file", args); err == nil {
		t.Fatal("write tool must reject execution without approval")
	}
	approved := context.WithValue(context.Background(), toolApprovalGrantedKey{}, true)
	if _, err := executeRegisteredAgentTool(approved, "create_text_file", args); err != nil {
		t.Fatalf("create_text_file failed: %v", err)
	}
	if _, err := executeRegisteredAgentTool(approved, "create_text_file", args); err == nil {
		t.Fatal("create_text_file must not overwrite an existing file")
	}
	replaceArgs := toolArgs(t, map[string]string{"path":path, "content":"second version"})
	if _, err := executeRegisteredAgentTool(approved, "replace_text_file", replaceArgs); err != nil {
		t.Fatalf("replace_text_file failed: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil { t.Fatal(err) }
	if string(data) != "second version" { t.Fatalf("unexpected replacement content: %q", string(data)) }
}

func TestWriteToolsRejectSensitiveAndSymlinkTargets(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, ".env")
	if _, err := resolveWritableTarget(secret, false); err == nil {
		t.Fatal("secret file path must be rejected")
	}
	real := filepath.Join(dir, "real.txt")
	if err := os.WriteFile(real, []byte("safe"), 0600); err != nil { t.Fatal(err) }
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}
	if _, err := resolveWritableTarget(link, true); err == nil {
		t.Fatal("symlink target must be rejected")
	}
}

func TestWriteToolsRejectOversizedAndInvalidText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	oversized := toolArgs(t, map[string]string{"path":path, "content":strings.Repeat("x", maxTextFileBytes+1)})
	if _, err := executeCreateTextFile(context.Background(), oversized); err == nil {
		t.Fatal("oversized content must be rejected")
	}
	binary := toolArgs(t, map[string]string{"path":path, "content":"bad\x00text"})
	if _, err := executeCreateTextFile(context.Background(), binary); err == nil {
		t.Fatal("NUL-containing content must be rejected")
	}
}

func TestRecycleBinToolRequiresApprovalAndValidatesTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "remove-me.txt")
	if err := os.WriteFile(path, []byte("temporary"), 0600); err != nil { t.Fatal(err) }
	args := toolArgs(t, map[string]string{"path":path})
	if _, err := executeRegisteredAgentTool(context.Background(), "move_file_to_recycle_bin", args); err == nil {
		t.Fatal("recycle-bin operation must reject execution without approval")
	}
	resolved, err := resolveDeletableFile(path)
	if err != nil { t.Fatalf("safe regular file should be accepted: %v", err) }
	resolvedInfo, statErr := os.Stat(resolved)
	originalInfo, originalErr := os.Stat(path)
	if statErr != nil || originalErr != nil || !os.SameFile(resolvedInfo, originalInfo) { t.Fatalf("resolved path does not identify original file: %q", resolved) }
	if _, err := resolveDeletableFile(dir); err == nil {
		t.Fatal("directories must not be accepted")
	}
	if _, err := resolveDeletableFile(filepath.Join(dir, ".env")); err == nil {
		t.Fatal("sensitive paths must be rejected")
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(path, link); err == nil {
		if _, err := resolveDeletableFile(link); err == nil { t.Fatal("symlinks must be rejected") }
	}
}

func TestSignedProgramLaunchRequiresApprovalAndValidHash(t *testing.T) {
	args := toolArgs(t, map[string]string{"path":filepath.Join("C:\\Program Files\\Vendor\\app.exe"), "expected_sha256":strings.Repeat("a", 64)})
	if _, err := executeRegisteredAgentTool(context.Background(), "launch_signed_program", args); err == nil {
		t.Fatal("program launch must reject execution without approval")
	}
	approved := context.WithValue(context.Background(), toolApprovalGrantedKey{}, true)
	badHash := toolArgs(t, map[string]string{"path":"C:\\Program Files\\Vendor\\app.exe", "expected_sha256":"not-a-hash"})
	if _, err := executeRegisteredAgentTool(approved, "launch_signed_program", badHash); err == nil {
		t.Fatal("invalid SHA-256 must be rejected before attempting launch")
	}
}

func TestPathWithinTrustedRoot(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "Vendor", "app.exe")
	outside := root + "-evil" + string(os.PathSeparator) + "app.exe"
	if !pathWithinRoots(inside, []string{root}) { t.Fatal("nested path should be within trusted root") }
	if pathWithinRoots(outside, []string{root}) { t.Fatal("sibling path with shared prefix must not be trusted") }
}

func TestProcessCloseRequiresApprovalAndValidIdentity(t *testing.T) {
	args := toolArgs(t, map[string]interface{}{"pid":123, "expected_name":"notepad.exe"})
	if _, err := executeRegisteredAgentTool(context.Background(), "request_close_process", args); err == nil {
		t.Fatal("process close must reject execution without approval")
	}
	approved := context.WithValue(context.Background(), toolApprovalGrantedKey{}, true)
	badPID := toolArgs(t, map[string]interface{}{"pid":4, "expected_name":"System"})
	if _, err := executeRegisteredAgentTool(approved, "request_close_process", badPID); err == nil {
		t.Fatal("system PID must be rejected")
	}
}
