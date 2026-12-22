---
id: 0004
title: "Мультимодальные результаты инструментов"
status: blocked
priority: low
created: 2026-03-01
---

# Мультимодальные результаты инструментов

## Зачем

Передавать изображения и другие данные из инструментов.

## Что сделать

Проверить представление составного результата в адаптерах.

## Критерии готовности

Результат остаётся связан со своим вызовом.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task4.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
[TZ] Prompty Task 4: Multimodal Tool Results & Media DI
🎯 Мотивация и цели
Multimodal Tool Results: В современных Agentic-фреймворках инструменты (Tools) возвращают не только текст, но и сгенерированные графики, скриншоты браузера или файлы. Ограничение результата инструмента строкой (string) устарело. Нужно перевести ToolResultPart на слайс []ContentPart.

Dependency Inversion (DI) для медиа: Метод ResolveMedia, добавленный в Task 3, жестко привязал ядро prompty к конкретной реализации mediafetch. Это ломает архитектуру Zero-Dependency и не дает пользователям использовать кастомные загрузчики (S3, локальные файлы, прокси). Внедряем интерфейс Fetcher.

🛠 Этап 1: Мультимодальный ToolResultPart
1.1 Обновление доменной модели

Файл: prompty.go

Действие: Изменить структуру ToolResultPart.

Go
type ToolResultPart struct {
    ToolCallID string
    Name       string
    Content    []ContentPart // <--- Изменено: теперь это массив мультимодальных кусков
    IsError    bool
}
1.2 Обновление Адаптеров (Трансляция DTO)

Поскольку структура изменилась, старый код адаптеров перестанет компилироваться. Нужно обновить логику в мапперах.

Файлы: adapter/openai/openai.go, adapter/anthropic/anthropic.go, adapter/gemini/gemini.go, adapter/ollama/ollama.go

Действие: В местах, где адаптер мапит ToolResultPart в DTO провайдера:

Итерироваться по part.Content.

Если внутри лежит TextPart — добавлять как текст.

Если внутри лежит MediaPart — добавлять как картинку/документ (по правилам конкретного провайдера для tool results).

Примечание: Если провайдер (например, Ollama) пока не поддерживает картинки в результатах тулов, адаптер должен возвращать ошибку (Fail-fast), если в part.Content встретился MediaPart.

🛠 Этап 2: Dependency Injection в ResolveMedia
2.1 Создание интерфейса Fetcher

Файл: prompty.go (или payload.go, рядом с ResolveMedia)

Действие: Объявить абстрактный интерфейс для скачивания данных.

Go
// Fetcher defines how media URLs are resolved into raw bytes.
type Fetcher interface {
    Fetch(ctx context.Context, url string) (data []byte, mimeType string, err error)
}
2.2 Обновление метода ResolveMedia

Файл: prompty.go / payload.go

Действие:

Изменить сигнатуру: func (e *PromptExecution) ResolveMedia(ctx context.Context, fetcher Fetcher) error

Внутри цикла скачивания заменить жесткий вызов mediafetch.FetchImage на вызов интерфейса:

Go
data, mime, err := fetcher.Fetch(ctx, mp.URL)
Удалить импорт github.com/skosovsky/prompty/mediafetch из файла ядра. Теперь ядро prompty абсолютно ничего не знает про HTTP.

2.3 Адаптация пакета mediafetch (Дефолтная реализация)

Файл: mediafetch/fetch.go

Действие: Убедиться, что в пакете есть структура с методом `Fetch(ctx, url) ([]byte, string, error)`. В Go интерфейсы неявные — импорт prompty в mediafetch не нужен; при передаче в `ResolveMedia` из вызывающего кода тип совместим с prompty.Fetcher.

Go
// DefaultFetcher has Fetch(ctx, url) ([]byte, string, error); compatible with prompty.Fetcher when passed from caller.
type DefaultFetcher struct {
    MaxBodySize int64
    // Можно добавить http.Client для кастомизации
}

func (f DefaultFetcher) Fetch(ctx context.Context, url string) ([]byte, string, error) {
    // Существующая логика скачивания...
}
✅ Definition of Done (Критерии приемки)
Мультимодальность: Структура ToolResultPart содержит поле Content []ContentPart.

Адаптеры обновлены: Все адаптеры успешно компилируются и корректно мапят []ContentPart в нативные структуры провайдеров для ответов инструментов (Tool Message).

DI внедрен: Метод ResolveMedia принимает fetcher Fetcher.

Zero-Dependency Core: Выполнен поиск по файлам в корне пакета (prompty.go, template.go, payload.go) — нигде нет импортов "net/http" или "github.com/skosovsky/prompty/mediafetch".

Тесты обновлены:

В тестах ядра (например, TestPromptExecution_ResolveMedia) используется простой мок: mockFetcher{ data: []byte("test"), mime: "image/png" } вместо поднятия реального httptest.Server.

Добавлены тесты в адаптеры (OpenAI / Anthropic), проверяющие маппинг ToolResultPart, внутри которого лежит MediaPart.
~~~~~~~~
