package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type registeredAgentTool struct {
	definition agentToolDefinition
	risk       string
	permission string
	execute    func(context.Context, string) (interface{}, error)
}

func objectSchema(properties map[string]interface{}, required ...string) map[string]interface{} {
	schema := map[string]interface{}{
		"type": "object",
		"properties": properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func functionTool(name, description string, schema map[string]interface{}, risk, permission string, execute func(context.Context, string) (interface{}, error)) registeredAgentTool {
	return registeredAgentTool{
		definition: agentToolDefinition{
			Type: "function",
			Function: agentFunctionSchema{Name: name, Description: description, Parameters: schema},
		},
		risk: risk, permission: permission, execute: execute,
	}
}

// The registry is the single source of truth for provider schemas, policy metadata
// and execution handlers. State-changing tools require explicit one-time approval.
var agentToolRegistry = map[string]registeredAgentTool{
	"get_current_time": functionTool(
		"get_current_time", "Возвращает текущие локальные дату и время компьютера.",
		objectSchema(map[string]interface{}{}), "L0", "system.time.read",
		func(ctx context.Context, raw string) (interface{}, error) {
			var args map[string]interface{}
			if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
			if args == nil || len(args) != 0 { return nil, errors.New("инструмент не принимает аргументы и ожидает пустой объект") }
			if err := ctx.Err(); err != nil { return nil, err }
			return map[string]string{"local_time": time.Now().Format(time.RFC3339)}, nil
		},
	),
	"calculator": functionTool(
		"calculator", "Выполняет одно арифметическое действие над двумя числами.",
		objectSchema(map[string]interface{}{
			"operation": map[string]interface{}{"type":"string", "enum":[]string{"add","subtract","multiply","divide"}},
			"a": map[string]interface{}{"type":"number"},
			"b": map[string]interface{}{"type":"number"},
		}, "operation", "a", "b"), "L0", "math.calculate",
		func(ctx context.Context, raw string) (interface{}, error) {
			var args struct { Operation string `json:"operation"`; A *float64 `json:"a"`; B *float64 `json:"b"` }
			if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
			if args.A == nil || args.B == nil { return nil, errors.New("для calculator обязательны числовые аргументы a и b") }
			a, b := *args.A, *args.B
			if math.IsNaN(a) || math.IsInf(a, 0) || math.IsNaN(b) || math.IsInf(b, 0) { return nil, errors.New("аргументы должны быть конечными числами") }
			var value float64
			switch args.Operation {
			case "add": value = a+b
			case "subtract": value = a-b
			case "multiply": value = a*b
			case "divide":
				if b == 0 { return nil, errors.New("деление на ноль") }
				value = a/b
			default: return nil, errors.New("неизвестная операция")
			}
			if math.IsNaN(value) || math.IsInf(value, 0) { return nil, errors.New("результат выходит за допустимый диапазон") }
			if err := ctx.Err(); err != nil { return nil, err }
			return map[string]interface{}{"result":value}, nil
		},
	),
	"list_directory": functionTool(
		"list_directory", "Показывает имена и метаданные файлов и папок в указанной абсолютной директории. Содержимое файлов не читает; чувствительные области скрыты.",
		objectSchema(map[string]interface{}{"path":map[string]interface{}{"type":"string", "description":"Абсолютный путь к папке"}},"path"),
		"L0", "filesystem.metadata.read", executeListDirectory,
	),
	"create_text_file": functionTool(
		"create_text_file", "Создаёт новый UTF-8 текстовый файл. Не перезаписывает существующий файл. Требует подтверждения.",
		objectSchema(map[string]interface{}{
			"path": map[string]interface{}{"type":"string", "description":"Абсолютный путь нового файла"},
			"content": map[string]interface{}{"type":"string", "description":"Текстовое содержимое файла, максимум 64 КиБ UTF-8"},
		}, "path", "content"), "L1", "filesystem.file.create", executeCreateTextFile,
	),
	"replace_text_file": functionTool(
		"replace_text_file", "Полностью заменяет содержимое существующего безопасного UTF-8 текстового файла размером до 64 КиБ. Требует подтверждения.",
		objectSchema(map[string]interface{}{
			"path": map[string]interface{}{"type":"string", "description":"Абсолютный путь существующего файла"},
			"content": map[string]interface{}{"type":"string", "description":"Новое текстовое содержимое, максимум 64 КиБ UTF-8"},
		}, "path", "content"), "L1", "filesystem.file.write", executeReplaceTextFile,
	),
	"read_text_file": functionTool(
		"read_text_file", "Читает небольшой текстовый файл (до 64 КиБ). Секретные файлы, системные хранилища и бинарные данные запрещены.",
		objectSchema(map[string]interface{}{"path":map[string]interface{}{"type":"string", "description":"Абсолютный путь к текстовому файлу"}},"path"),
		"L0", "filesystem.content.read", executeReadTextFile,
	),
	"list_drives": functionTool(
		"list_drives", "Перечисляет доступные логические диски компьютера без чтения их содержимого.",
		objectSchema(map[string]interface{}{}), "L0", "filesystem.drives.read",
		func(ctx context.Context, raw string) (interface{}, error) {
			var args map[string]interface{}
			if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
			if args == nil || len(args) != 0 { return nil, errors.New("инструмент не принимает аргументы") }
			if err := ctx.Err(); err != nil { return nil, err }
			drives, err := enumerateDrives()
			if err != nil { return nil, err }
			return map[string]interface{}{"drives": drives, "count": len(drives)}, nil
		},
	),
	"find_files": functionTool(
		"find_files", "Ищет файлы и папки по части имени внутри выбранного корня. Не читает содержимое; ограничивает глубину и число проверок.",
		objectSchema(map[string]interface{}{
			"root": map[string]interface{}{"type":"string", "description":"Абсолютный путь к диску или папке"},
			"query": map[string]interface{}{"type":"string", "description":"Часть имени файла или папки"},
			"max_depth": map[string]interface{}{"type":"integer", "minimum":1, "maximum":6},
		}, "root", "query"), "L0", "filesystem.search",
		executeFindFiles,
	),
	"inspect_signed_program": functionTool(
		"inspect_signed_program", "Проверяет EXE из Program Files: доверенную Authenticode-подпись и SHA-256. Ничего не запускает.",
		objectSchema(map[string]interface{}{"path":map[string]interface{}{"type":"string", "description":"Абсолютный путь к EXE в Program Files"}}, "path"),
		"L0", "program.signature.inspect", executeInspectSignedProgram,
	),
	"launch_signed_program": functionTool(
		"launch_signed_program", "Запускает EXE только из Program Files после повторной проверки Authenticode и совпадения SHA-256. Без аргументов командной строки; требует подтверждения.",
		objectSchema(map[string]interface{}{
			"path": map[string]interface{}{"type":"string", "description":"Абсолютный путь к проверенному EXE"},
			"expected_sha256": map[string]interface{}{"type":"string", "description":"SHA-256 из inspect_signed_program, 64 hex символа"},
		}, "path", "expected_sha256"), "L2", "process.launch", executeLaunchSignedProgram,
	),
	"move_file_to_recycle_bin": functionTool(
		"move_file_to_recycle_bin", "Перемещает один обычный файл в Корзину Windows; постоянное удаление запрещено. Требует подтверждения.",
		objectSchema(map[string]interface{}{
			"path": map[string]interface{}{"type":"string", "description":"Абсолютный путь к одному файлу для перемещения в Корзину"},
		}, "path"), "L2", "filesystem.file.recycle", executeMoveFileToRecycleBin,
	),
	"request_close_process": functionTool(
		"request_close_process", "Просит приложение закрыть свои окна штатным сообщением WM_CLOSE. Не завершает процесс принудительно; требует подтверждения.",
		objectSchema(map[string]interface{}{
			"pid": map[string]interface{}{"type":"integer", "minimum":5},
			"expected_name": map[string]interface{}{"type":"string", "description":"Имя процесса из list_processes для защиты от повторного использования PID"},
		}, "pid", "expected_name"), "L2", "process.window.close", executeRequestCloseProcess,
	),
	"list_windows": functionTool(
		"list_windows", "Показывает видимые окна рабочего стола: заголовок, процесс, PID и координаты. Только чтение, максимум 128 окон.",
		objectSchema(map[string]interface{}{}), "L0", "desktop.windows.read",
		func(ctx context.Context, raw string) (interface{}, error) {
			var args map[string]interface{}
			if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
			if args == nil || len(args) != 0 { return nil, errors.New("инструмент не принимает аргументы") }
			if err := ctx.Err(); err != nil { return nil, err }
			windows, err := enumerateDesktopWindows()
			if err != nil { return nil, err }
			return map[string]interface{}{"windows": windows, "count": len(windows)}, nil
		},
	),
	"get_screen_info": functionTool(
		"get_screen_info", "Возвращает разрешение рабочего стола и PID активного окна. Не делает снимок экрана.",
		objectSchema(map[string]interface{}{}), "L0", "desktop.screen.read",
		func(ctx context.Context, raw string) (interface{}, error) {
			var args map[string]interface{}
			if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
			if args == nil || len(args) != 0 { return nil, errors.New("инструмент не принимает аргументы") }
			if err := ctx.Err(); err != nil { return nil, err }
			return desktopScreenInfo()
		},
	),
	"click_mouse": functionTool(
		"click_mouse", "Выполняет один щелчок левой или правой кнопкой мыши в заданных экранных координатах. Требует подтверждения.",
		objectSchema(map[string]interface{}{
			"x": map[string]interface{}{"type":"integer","minimum":0},
			"y": map[string]interface{}{"type":"integer","minimum":0},
			"button": map[string]interface{}{"type":"string","enum":[]string{"left","right"}},
		}, "x", "y"), "L2", "desktop.mouse.click", executeClickMouse,
	),
	"type_text": functionTool(
		"type_text", "Вводит до 500 печатных символов Unicode в текущее активное поле. Горячие клавиши и управляющие символы запрещены. Требует подтверждения.",
		objectSchema(map[string]interface{}{"text":map[string]interface{}{"type":"string","minLength":1,"maxLength":500}}, "text"),
		"L2", "desktop.keyboard.type", executeTypeText,
	),
	"download_verified_installer": functionTool(
		"download_verified_installer", "Загружает EXE только с HTTPS-доменов GitHub Releases или Microsoft Download, проверяет SHA-256 и сохраняет файл в карантин. Не запускает его.",
		objectSchema(map[string]interface{}{
			"url": map[string]interface{}{"type":"string","format":"uri"},
			"sha256": map[string]interface{}{"type":"string","minLength":64,"maxLength":64},
		}, "url", "sha256"), "L2", "installer.download", executeDownloadVerifiedInstaller,
	),
	"inspect_quarantined_installer": functionTool(
		"inspect_quarantined_installer", "Проверяет Authenticode и SHA-256 EXE, который ранее был загружен приложением в карантин. Ничего не запускает.",
		objectSchema(map[string]interface{}{"path":map[string]interface{}{"type":"string"}}, "path"),
		"L0", "installer.signature.inspect", executeInspectQuarantinedInstaller,
	),
	"run_quarantined_installer": functionTool(
		"run_quarantined_installer", "Запускает EXE из карантина только после повторной проверки Authenticode и совпадения SHA-256. Установщик может изменить систему и вызвать UAC; требует подтверждения.",
		objectSchema(map[string]interface{}{
			"path":map[string]interface{}{"type":"string"},
			"expected_sha256":map[string]interface{}{"type":"string","minLength":64,"maxLength":64},
		}, "path", "expected_sha256"), "L2", "installer.run", executeRunQuarantinedInstaller,
	),
	"plugin_http_get": functionTool(
		"plugin_http_get", "Выполняет GET-запрос к настроенному GitHub, Cloudflare или Generic REST плагину. Доступен только закреплённый домен, ответ ограничен 1 МиБ.",
		objectSchema(map[string]interface{}{"plugin":map[string]interface{}{"type":"string","enum":[]string{"github","cloudflare","generic_rest"}},"path":map[string]interface{}{"type":"string"}}, "plugin","path"),
		"L0", "plugins.api.read", executePluginGet,
	),
	"plugin_http_post": functionTool(
		"plugin_http_post", "Выполняет POST с JSON-телом до 64 КиБ к настроенному плагину. Требует отдельного подтверждения.",
		objectSchema(map[string]interface{}{"plugin":map[string]interface{}{"type":"string","enum":[]string{"github","cloudflare","generic_rest"}},"path":map[string]interface{}{"type":"string"},"body":map[string]interface{}{"type":"string","maxLength":65536}}, "plugin","path","body"),
		"L2", "plugins.api.write", executePluginPost,
	),
	"show_overlay_cursor": functionTool(
		"show_overlay_cursor", "Показывает отдельный визуальный маркер AI на экране в указанных координатах. Не перемещает физическую мышь и не выполняет щелчок.",
		objectSchema(map[string]interface{}{"x":map[string]interface{}{"type":"integer","minimum":0},"y":map[string]interface{}{"type":"integer","minimum":0}}, "x","y"),
		"L0", "desktop.overlay.show", executeShowOverlayCursor,
	),
	"hide_overlay_cursor": functionTool(
		"hide_overlay_cursor", "Скрывает отдельный визуальный маркер AI. Не влияет на физический указатель мыши.",
		objectSchema(map[string]interface{}{}), "L0", "desktop.overlay.hide", executeHideOverlayCursor,
	),
	"list_processes": functionTool(
		"list_processes", "Показывает список процессов: PID, PID родителя и имя исполняемого файла. Не открывает процессы и не меняет их состояние.",
		objectSchema(map[string]interface{}{}), "L0", "process.metadata.read", executeListProcesses,
	),
}

func availableAgentTools() []agentToolDefinition {
	names := make([]string, 0, len(agentToolRegistry))
	for name := range agentToolRegistry { names = append(names, name) }
	sort.Strings(names)
	definitions := make([]agentToolDefinition, 0, len(names))
	for _, name := range names { definitions = append(definitions, agentToolRegistry[name].definition) }
	return definitions
}

func executeRegisteredAgentTool(ctx context.Context, name, rawArgs string) (interface{}, error) {
	if len(rawArgs) > 16*1024 { return nil, errors.New("аргументы инструмента превышают допустимый размер") }
	if err := ctx.Err(); err != nil { return nil, err }
	tool, ok := agentToolRegistry[name]
	if !ok { return nil, fmt.Errorf("инструмент %q не зарегистрирован", name) }
	if tool.risk != "L0" {
		if approved, _ := ctx.Value(toolApprovalGrantedKey{}).(bool); !approved {
			return nil, fmt.Errorf("инструмент %q заблокирован политикой: требуется подтверждение", name)
		}
	}
	return tool.execute(ctx, rawArgs)
}

type directoryEntry struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Size int64 `json:"size"`
	Modified string `json:"modified"`
}

const (
	maxDirectoryEntries = 200
	maxProcessEntries = 512
	maxTextFileBytes = 64 * 1024
)

func resolveReadablePath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 { return "", errors.New("путь пустой или слишком длинный") }
	if !filepath.IsAbs(raw) { return "", errors.New("требуется абсолютный путь") }
	absolute, err := filepath.Abs(filepath.Clean(raw))
	if err != nil { return "", errors.New("не удалось нормализовать путь") }
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil { return "", fmt.Errorf("путь недоступен: %w", err) }
	if isSensitivePath(resolved) { return "", errors.New("доступ к этой системной или чувствительной области запрещён") }
	return resolved, nil
}

func isSensitivePath(path string) bool {
	clean := strings.ToLower(filepath.Clean(path))
	base := strings.ToLower(filepath.Base(clean))
	blockedNames := map[string]bool{
		".ssh":true, ".gnupg":true, ".aws":true, ".azure":true,
		".env":true, "id_rsa":true, "id_ed25519":true, "api-key.dat":true,
		"credentials":true, "login data":true, "cookies":true, "web data":true,
		"local state":true, "key4.db":true, "key3.db":true, "cert9.db":true, "logins.json":true,
		"config.json":true, "credentials.json":true, "secrets.json":true, "token.json":true,
		"cookies.sqlite":true, "places.sqlite":true, ".npmrc":true, ".pypirc":true, ".netrc":true, ".git-credentials":true,
		"system volume information":true, "$recycle.bin":true,
		"wallet.dat":true, "secrets":true,
	}
	if blockedNames[base] || strings.HasPrefix(base, ".env.") || strings.HasPrefix(base, "credentials.") { return true }
	ext := strings.ToLower(filepath.Ext(base))
	switch ext {
	case ".pem", ".key", ".p12", ".pfx", ".kdbx":
		return true
	}
	parts := strings.FieldsFunc(clean, func(r rune) bool { return r == '\\' || r == '/' })
	for i, part := range parts {
		if blockedNames[part] || strings.HasPrefix(part, ".env.") || strings.HasPrefix(part, "credentials.") || part == "user data" || part == "vault" || part == "password manager" { return true }
		if part == "system32" || part == "syswow64" || part == "winsxs" || part == "system" {
			if i > 0 && parts[i-1] == "windows" { return true }
		}
		if part == "crypto" && i > 0 && parts[i-1] == "microsoft" { return true }
	}
	return false
}

func executeListDirectory(ctx context.Context, raw string) (interface{}, error) {
	var args struct { Path string `json:"path"` }
	if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
	if args.Path == "" { return nil, errors.New("не указан path") }
	path, err := resolveReadablePath(args.Path)
	if err != nil { return nil, err }
	info, err := os.Stat(path)
	if err != nil { return nil, err }
	if !info.IsDir() { return nil, errors.New("указанный путь не является папкой") }
	directory, err := os.Open(path)
	if err != nil { return nil, err }
	defer directory.Close()
	items, err := directory.ReadDir(maxDirectoryEntries + 1)
	if err != nil { return nil, err }
	truncated := len(items) > maxDirectoryEntries
	if truncated { items = items[:maxDirectoryEntries] }
	entries := make([]directoryEntry, 0, len(items))
	for _, item := range items {
		if err := ctx.Err(); err != nil { return nil, err }
		child := filepath.Join(path, item.Name())
		if isSensitivePath(child) { continue }
		entry := directoryEntry{Name:item.Name(), Kind:"file"}
		if item.IsDir() { entry.Kind = "directory" }
		if item.Type()&os.ModeSymlink != 0 { entry.Kind = "symlink" }
		if fileInfo, statErr := item.Info(); statErr == nil {
			entry.Size = fileInfo.Size()
			entry.Modified = fileInfo.ModTime().Format(time.RFC3339)
		}
		entries = append(entries, entry)
	}
	return map[string]interface{}{"path":path, "entries":entries, "truncated":truncated}, nil
}

func resolveWritableTarget(raw string, mustExist bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 || !filepath.IsAbs(raw) {
		return "", errors.New("требуется абсолютный путь допустимой длины")
	}
	target := filepath.Clean(raw)
	if isSensitivePath(target) { return "", errors.New("запись в чувствительную или системную область запрещена") }
	parent := filepath.Dir(target)
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil { return "", fmt.Errorf("родительская папка недоступна: %w", err) }
	parentInfo, err := os.Stat(resolvedParent)
	if err != nil || !parentInfo.IsDir() { return "", errors.New("родительский путь не является доступной папкой") }
	resolved := filepath.Join(resolvedParent, filepath.Base(target))
	if isSensitivePath(resolved) { return "", errors.New("запись в чувствительную область запрещена") }
	info, statErr := os.Lstat(resolved)
	if statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 { return "", errors.New("символические ссылки запрещены") }
		if !info.Mode().IsRegular() { return "", errors.New("разрешена запись только в обычные файлы") }
		if info.Size() > maxTextFileBytes { return "", errors.New("существующий файл превышает лимит 64 КиБ") }
		if !mustExist { return "", errors.New("файл уже существует; создание не перезаписывает данные") }
	} else if !os.IsNotExist(statErr) {
		return "", statErr
	} else if mustExist {
		return "", errors.New("файл для замены не существует")
	}
	return resolved, nil
}

func decodeTextWriteArguments(raw string) (string, string, error) {
	var args struct { Path string `json:"path"`; Content string `json:"content"` }
	if err := decodeStrictArguments(raw, &args); err != nil { return "", "", err }
	if !utf8.ValidString(args.Content) || strings.IndexByte(args.Content, 0) >= 0 {
		return "", "", errors.New("содержимое должно быть UTF-8 текстом без NUL")
	}
	if len(args.Content) > maxTextFileBytes { return "", "", fmt.Errorf("содержимое превышает лимит %d байт", maxTextFileBytes) }
	return args.Path, args.Content, nil
}

func executeCreateTextFile(ctx context.Context, raw string) (interface{}, error) {
	path, content, err := decodeTextWriteArguments(raw)
	if err != nil { return nil, err }
	target, err := resolveWritableTarget(path, false)
	if err != nil { return nil, err }
	if err := ctx.Err(); err != nil { return nil, err }
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil { return nil, err }
	_, writeErr := file.Write([]byte(content))
	closeErr := file.Close()
	if writeErr != nil { _ = os.Remove(target); return nil, writeErr }
	if closeErr != nil { _ = os.Remove(target); return nil, closeErr }
	return map[string]interface{}{"path":target, "bytes":len(content), "created":true}, nil
}

func executeReplaceTextFile(ctx context.Context, raw string) (interface{}, error) {
	path, content, err := decodeTextWriteArguments(raw)
	if err != nil { return nil, err }
	target, err := resolveWritableTarget(path, true)
	if err != nil { return nil, err }
	if err := ctx.Err(); err != nil { return nil, err }
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil { return nil, err }
	_, writeErr := file.Write([]byte(content))
	closeErr := file.Close()
	if writeErr != nil { return nil, writeErr }
	if closeErr != nil { return nil, closeErr }
	return map[string]interface{}{"path":target, "bytes":len(content), "replaced":true}, nil
}

func executeReadTextFile(ctx context.Context, raw string) (interface{}, error) {
	var args struct { Path string `json:"path"` }
	if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
	if args.Path == "" { return nil, errors.New("не указан path") }
	path, err := resolveReadablePath(args.Path)
	if err != nil { return nil, err }
	info, err := os.Stat(path)
	if err != nil { return nil, err }
	if !info.Mode().IsRegular() { return nil, errors.New("разрешено читать только обычные файлы") }
	if info.Size() > maxTextFileBytes { return nil, fmt.Errorf("файл больше лимита %d байт", maxTextFileBytes) }
	file, err := os.Open(path)
	if err != nil { return nil, err }
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxTextFileBytes+1))
	if err != nil { return nil, err }
	if len(data) > maxTextFileBytes { return nil, errors.New("файл превысил допустимый размер при чтении") }
	if !utf8.Valid(data) || strings.IndexByte(string(data), 0) >= 0 { return nil, errors.New("файл не распознан как безопасный UTF-8 текст") }
	if err := ctx.Err(); err != nil { return nil, err }
	return map[string]interface{}{"path":path, "content":string(data), "bytes":len(data)}, nil
}

type searchEntry struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	Size int64 `json:"size,omitempty"`
	Modified string `json:"modified,omitempty"`
}

const (
	maxSearchResults = 100
	maxSearchVisited = 10000
	maxSearchDepth = 6
)

func executeFindFiles(ctx context.Context, raw string) (interface{}, error) {
	var args struct {
		Root string `json:"root"`
		Query string `json:"query"`
		MaxDepth int `json:"max_depth"`
	}
	if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
	query := strings.TrimSpace(args.Query)
	if query == "" || len(query) > 128 { return nil, errors.New("поисковый запрос должен содержать от 1 до 128 символов") }
	root, err := resolveReadablePath(args.Root)
	if err != nil { return nil, err }
	info, err := os.Stat(root)
	if err != nil { return nil, err }
	if !info.IsDir() { return nil, errors.New("корень поиска должен быть папкой или диском") }
	depthLimit := args.MaxDepth
	if depthLimit == 0 { depthLimit = 4 }
	if depthLimit < 1 { depthLimit = 1 }
	if depthLimit > maxSearchDepth { depthLimit = maxSearchDepth }
	matches := make([]searchEntry, 0, 16)
	visited := 0
	truncated := false
	walkErr := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil { return err }
		if walkErr != nil { return nil }
		visited++
		if visited > maxSearchVisited { truncated = true; return filepath.SkipAll }
		if path != root {
			rel, relErr := filepath.Rel(root, path)
			if relErr == nil {
				depth := strings.Count(rel, string(os.PathSeparator)) + 1
				if depth > depthLimit { if entry.IsDir() { return filepath.SkipDir }; return nil }
			}
			if isSensitivePath(path) { if entry.IsDir() { return filepath.SkipDir }; return nil }
			if strings.Contains(strings.ToLower(entry.Name()), strings.ToLower(query)) {
				item := searchEntry{Path:path, Kind:"file"}
				if entry.IsDir() { item.Kind = "directory" }
				if fileInfo, statErr := entry.Info(); statErr == nil {
					item.Size = fileInfo.Size()
					item.Modified = fileInfo.ModTime().Format(time.RFC3339)
				}
				matches = append(matches, item)
				if len(matches) >= maxSearchResults { truncated = true; return filepath.SkipAll }
			}
		}
		return nil
	})
	if walkErr != nil && ctx.Err() == nil { return nil, walkErr }
	if err := ctx.Err(); err != nil { return nil, err }
	return map[string]interface{}{"root":root, "query":query, "matches":matches, "count":len(matches), "visited":visited, "truncated":truncated}, nil
}

func minInt(a, b int) int { if a < b { return a }; return b }

func resolveDeletableFile(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 || !filepath.IsAbs(raw) {
		return "", errors.New("требуется абсолютный путь допустимой длины")
	}
	target := filepath.Clean(raw)
	if isSensitivePath(target) {
		return "", errors.New("удаление из чувствительной или системной области запрещено")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return "", fmt.Errorf("родительская папка недоступна: %w", err)
	}
	resolved := filepath.Join(parent, filepath.Base(target))
	if isSensitivePath(resolved) {
		return "", errors.New("удаление из чувствительной области запрещено")
	}
	info, err := os.Lstat(resolved)
	if err != nil { return "", err }
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", errors.New("разрешено перемещать в Корзину только обычные файлы без ссылок")
	}
	if isReparsePoint(resolved) {
		return "", errors.New("файлы-точки повторной обработки Windows запрещены")
	}
	return resolved, nil
}

func executeInspectSignedProgram(ctx context.Context, raw string) (interface{}, error) {
	var args struct { Path string `json:"path"` }
	if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
	if err := ctx.Err(); err != nil { return nil, err }
	result, err := inspectSignedProgram(args.Path)
	if err != nil { return nil, err }
	return result, nil
}

func executeLaunchSignedProgram(ctx context.Context, raw string) (interface{}, error) {
	var args struct {
		Path string `json:"path"`
		ExpectedSHA256 string `json:"expected_sha256"`
	}
	if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
	if len(args.ExpectedSHA256) != 64 {
		return nil, errors.New("expected_sha256 должен содержать ровно 64 hex символа")
	}
	for _, r := range args.ExpectedSHA256 {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return nil, errors.New("expected_sha256 содержит недопустимые символы")
		}
	}
	if err := ctx.Err(); err != nil { return nil, err }
	pid, actualHash, err := launchSignedProgram(args.Path, strings.ToLower(args.ExpectedSHA256))
	if err != nil { return nil, err }
	return map[string]interface{}{"pid":pid, "path":args.Path, "sha256":actualHash, "started":true}, nil
}

func executeMoveFileToRecycleBin(ctx context.Context, raw string) (interface{}, error) {
	var args struct { Path string `json:"path"` }
	if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
	target, err := resolveDeletableFile(args.Path)
	if err != nil { return nil, err }
	if err := ctx.Err(); err != nil { return nil, err }
	if err := moveFileToRecycleBin(target); err != nil { return nil, err }
	return map[string]interface{}{"path":target, "recycled":true, "permanent":false}, nil
}

func executeRequestCloseProcess(ctx context.Context, raw string) (interface{}, error) {
	var args struct {
		PID uint32 `json:"pid"`
		ExpectedName string `json:"expected_name"`
	}
	if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
	if args.PID < 5 || strings.TrimSpace(args.ExpectedName) == "" || len(args.ExpectedName) > 260 {
		return nil, errors.New("требуются допустимый PID и ожидаемое имя процесса")
	}
	if err := ctx.Err(); err != nil { return nil, err }
	count, err := requestProcessClose(args.PID, args.ExpectedName)
	if err != nil { return nil, err }
	return map[string]interface{}{"pid":args.PID, "windows_notified":count, "method":"WM_CLOSE", "forced":false}, nil
}

func executeListProcesses(ctx context.Context, raw string) (interface{}, error) {
	var args map[string]interface{}
	if err := decodeStrictArguments(raw, &args); err != nil { return nil, err }
	if args == nil || len(args) != 0 { return nil, errors.New("инструмент не принимает аргументы и ожидает пустой объект") }
	if err := ctx.Err(); err != nil { return nil, err }
	processes, err := enumerateProcesses()
	if err != nil { return nil, err }
	return map[string]interface{}{"processes":processes, "count":len(processes), "truncated":len(processes) >= maxProcessEntries}, nil
}
