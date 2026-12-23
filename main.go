package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/jchv/go-webview2"
)

//go:embed web/index.html
var content embed.FS

type Config struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	Model   string `json:"model"`
}

var (
	config     Config
	configLock sync.RWMutex
	configPath string
)

func init() {
	exe, err := os.Executable()
	if err != nil {
		exe = "."
	}
	configPath = filepath.Join(filepath.Dir(exe), "config.json")
	loadConfig()
}

func loadConfig() {
	data, err := os.ReadFile(configPath)
	if err != nil {
		config = Config{
			BaseURL: "https://api.deepseek.com/v1",
			APIKey:  "",
			Model:   "deepseek-chat",
		}
		return
	}
	_ = json.Unmarshal(data, &config)
}

func saveConfig() error {
	configLock.RLock()
	defer configLock.RUnlock()
	data, _ := json.MarshalIndent(config, "", "  ")
	return os.WriteFile(configPath, data, 0644)
}

func startServer() (string, error) {
	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		data, err := content.ReadFile("web/index.html")
		if err != nil {
			http.Error(w, "index.html not found", 404)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	})

	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		configLock.RLock()
		response := struct {
			BaseURL   string `json:"base_url"`
			Model     string `json:"model"`
			APIKeySet bool   `json:"api_key_set"`
		}{
			BaseURL: config.BaseURL,
			Model: config.Model,
			APIKeySet: config.APIKey != "",
		}
		configLock.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	})

	mux.HandleFunc("/api/config/save", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", 405)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
		var input struct {
			BaseURL     string `json:"base_url"`
			APIKey      string `json:"api_key"`
			ClearAPIKey bool   `json:"clear_api_key"`
			Model       string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			http.Error(w, "invalid config payload", http.StatusBadRequest)
			return
		}
		configLock.Lock()
		config.BaseURL = input.BaseURL
		config.Model = input.Model
		if input.ClearAPIKey {
			config.APIKey = ""
		} else if input.APIKey != "" {
			config.APIKey = input.APIKey
		}
		configLock.Unlock()
		if err := saveConfig(); err != nil {
			http.Error(w, "failed to save config", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	mux.HandleFunc("/api/chat", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", 405)
			return
		}

		configLock.RLock()
		cfg := config
		configLock.RUnlock()

		if cfg.APIKey == "" {
			http.Error(w, `{"error":"API Key не указан. Зайдите в настройки."}`, 400)
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}

		base := cfg.BaseURL
		if len(base) > 0 && base[len(base)-1] == '/' {
			base = base[:len(base)-1]
		}

		req, err := http.NewRequest("POST", base+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)

		client := &http.Client{Timeout: 120 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		defer resp.Body.Close()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	url := fmt.Sprintf("http://127.0.0.1:%d", port)

	go func() {
		_ = http.Serve(listener, mux)
	}()

	return url, nil
}

func openBrowser(url string) {
	var err error
	switch runtime.GOOS {
	case "windows":
		err = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		err = exec.Command("open", url).Start()
	default:
		err = exec.Command("xdg-open", url).Start()
	}
	if err != nil {
		fmt.Println("Откройте вручную:", url)
	}
}

func main() {
	url, err := startServer()
	if err != nil {
		log.Fatal("Не удалось запустить сервер:", err)
	}

	// Небольшая пауза, чтобы сервер успел подняться
	time.Sleep(300 * time.Millisecond)

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "Win7 AI Chat",
			Width:  960,
			Height: 700,
			Center: true,
		},
	})

	if w == nil {
		fmt.Println("WebView2 не найден.")
		fmt.Println("На Windows 7 нужен WebView2 Runtime версии 109 (x86).")
		fmt.Println("Открываю интерфейс в браузере как запасной вариант...")
		fmt.Println("Адрес:", url)
		openBrowser(url)
		// Держим процесс живым
		select {}
	}

	defer w.Destroy()
	w.Navigate(url)
	w.Run()
}
