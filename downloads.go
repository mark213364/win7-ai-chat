package main

import (
 "context"
 "crypto/sha256"
 "encoding/hex"
 "errors"
 "fmt"
 "io"
 "net"
 "net/http"
 "net/url"
 "os"
 "path/filepath"
 "regexp"
 "strings"
 "time"
)

const maxInstallerDownload = 100 * 1024 * 1024

var installerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}\.exe$`)

func installerDownloadDir() (string, error) {
 exe, err := os.Executable()
 if err != nil { return "", err }
 dir := filepath.Join(filepath.Dir(exe), "downloads", "quarantine")
 if err := os.MkdirAll(dir, 0700); err != nil { return "", err }
 return dir, nil
}

func allowedInstallerHost(host string) bool {
 host = strings.ToLower(strings.TrimSuffix(host, "."))
 switch host {
 case "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com",
  "github-releases.githubusercontent.com", "download.microsoft.com", "aka.ms":
  return true
 default:
  return false
 }
}

func validateInstallerURL(raw string) (*url.URL, error) {
 parsed, err := url.Parse(strings.TrimSpace(raw))
 if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
  return nil, errors.New("разрешены только HTTPS-ссылки без логина и пароля")
 }
 if parsed.Port() != "" && parsed.Port() != "443" { return nil, errors.New("разрешён только HTTPS-порт 443") }
 if net.ParseIP(parsed.Hostname()) != nil || !allowedInstallerHost(parsed.Hostname()) {
  return nil, errors.New("домен загрузки отсутствует в allowlist (GitHub Releases или Microsoft Download)")
 }
 return parsed, nil
}

func downloadVerifiedInstaller(ctx context.Context, rawURL, expectedHash string) (string, error) {
 parsed, err := validateInstallerURL(rawURL)
 if err != nil { return "", err }
 if len(expectedHash) != 64 { return "", errors.New("требуется ожидаемый SHA-256 из 64 hex-символов") }
 if _, err := hex.DecodeString(expectedHash); err != nil { return "", errors.New("SHA-256 должен содержать только hex-символы") }
 client := &http.Client{
  Timeout: 3 * time.Minute,
  CheckRedirect: func(req *http.Request, via []*http.Request) error {
   if len(via) >= 5 { return errors.New("слишком много перенаправлений") }
   if req.URL.Scheme != "https" || !allowedInstallerHost(req.URL.Hostname()) || req.URL.User != nil || (req.URL.Port() != "" && req.URL.Port() != "443") {
    return errors.New("перенаправление ведёт на запрещённый домен")
   }
   return nil
  },
 }
 req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
 if err != nil { return "", err }
 req.Header.Set("User-Agent", "Win7-AI-Chat/1.0")
 resp, err := client.Do(req)
 if err != nil { return "", err }
 defer resp.Body.Close()
 if resp.StatusCode != http.StatusOK { return "", fmt.Errorf("сервер загрузки вернул HTTP %d", resp.StatusCode) }
 if resp.ContentLength > maxInstallerDownload { return "", errors.New("установщик превышает лимит 100 МиБ") }
 dir, err := installerDownloadDir()
 if err != nil { return "", err }
 file, err := os.CreateTemp(dir, "verified-*.exe")
 if err != nil { return "", err }
 path := file.Name()
 keep := false
 defer func(){ file.Close(); if !keep { _ = os.Remove(path) } }()
 h := sha256.New()
 written, err := io.Copy(io.MultiWriter(file, h), io.LimitReader(resp.Body, maxInstallerDownload+1))
 if err != nil { return "", err }
 if written <= 0 || written > maxInstallerDownload { return "", errors.New("загруженный файл пуст или превышает 100 МиБ") }
 if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), expectedHash) {
  return "", errors.New("SHA-256 загруженного файла не совпал; файл удалён из карантина")
 }
 if err := file.Sync(); err != nil { return "", err }
 if err := file.Close(); err != nil { return "", err }
 keep = true
 return path, nil
}
