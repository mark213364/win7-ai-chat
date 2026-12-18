# Win7 AI Chat

Русский AI-чат клиент для Windows 7 (включая 32-bit).

## Возможности (этап 1)

- Отдельное окно приложения (WebView2)
- Полностью русский интерфейс
- Чат + настройки API
- Поддержка OpenAI-совместимых API (DeepSeek, OpenRouter, Groq и др.)
- Сохранение настроек в `config.json` рядом с `.exe`

## Важно для Windows 7

На Windows 7 нужен **WebView2 Runtime версии 109 (x86)**.

Без него программа попробует открыть интерфейс в обычном браузере.

Где взять WebView2 109:
- https://github.com/westinyang/WebView2RuntimeArchive/releases
- или https://archive.org/details/microsoft-edge-web-view-2-runtime-installer-v109.0.1518.78

Нужна именно **x86 / 32-bit** версия.

## Сборка

Сборка 32-bit через GitHub Actions:

1. Открой вкладку **Actions**
2. Выбери workflow **Build Win7 32-bit**
3. Нажми **Run workflow**
4. Скачай артефакт `win7-ai-chat-386`

Или создай тег `v0.1.0` — тогда появится Release с `.exe`.

## Использование

1. Запусти `win7-ai-chat.exe`
2. Открой **Настройки**
3. Укажи:
   - Base URL (например `https://openrouter.ai/api/v1`)
   - API Key
   - Модель (например `google/gemma-2-9b-it:free`)
4. Начни чат

## Дальше (план)

- Работа с файлами
- Поиск в интернете
- Скачивание
- Запуск программ
- Управление мышкой
- Режимы безопасности
