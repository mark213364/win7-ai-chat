package main

import (
	"bytes"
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
)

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
	json.Unmarshal(data, &config)
}

func saveConfig() error {
	configLock.RLock()
	defer configLock.RUnlock()
	data, _ := json.MarshalIndent(config, "", "  ")
	return os.WriteFile(configPath, data, 0644)
}

func main() {
	mux := http.NewServeMux()

	// Отдаём интерфейс
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "web/index.html")
	})

	// Получить настройки
	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		configLock.RLock()
		defer configLock.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(config)
	})

	// Сохранить настройки
	mux.HandleFunc("/api/config/save", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", 405)
			return
		}
		var newCfg Config
		if err := json.NewDecoder(r.Body).Decode(&newCfg); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		configLock.Lock()
		config = newCfg
		configLock.Unlock()
		if err := saveConfig(); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	})

	// Проксирование запросов к AI (чтобы не светить ключ в браузере)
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

		body, _ := io.ReadAll(r.Body)

		req, err := http.NewRequest("POST", cfg.BaseURL+"/chat/completions", 
			io.NopCloser(bytes.NewReader(body)))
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
		io.Copy(w, resp.Body)
	})

	// Ищем свободный порт
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	url := fmt.Sprintf("http://127.0.0.1:%d", port)

	fmt.Println("=================================")
	fmt.Println("  Win7 AI Chat запущен")
	fmt.Println("  Адрес:", url)
	fmt.Println("  Для выхода закройте это окно")
	fmt.Println("=================================")

	// Открываем браузер
	go func() {
		time.Sleep(500 * time.Millisecond)
		openBrowser(url)
	}()

	log.Fatal(http.Serve(listener, mux))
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
		fmt.Println("Не удалось открыть браузер автоматически.")
		fmt.Println("Откройте вручную:", url)
	}
}
