---
id: 0016
title: "Разрешение идентификаторов и middleware"
status: blocked
priority: low
created: 2026-03-17
---

# Разрешение идентификаторов и middleware

## Зачем

Исключить коллизии имён промптов.

## Что сделать

Согласовать разрешение ID и подключение middleware.

## Критерии готовности

Идентификаторы из манифеста и пути обрабатываются по заданным правилам.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task16.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Техническое Задание: Архитектурное развитие экосистемы Prompty (ID Resolution & Middleware)

## 1. Архитектурные границы и философия (The "Go-way")
Любые доработки в рамках данного ТЗ обязаны строго подчиняться следующим правилам:
1. **Zero Core Dependencies:** Ядро `prompty` (`github.com/skosovsky/prompty`) не должно получить ни одной новой внешней зависимости.
2. **Type-Safe Renderer (для генератора):** `prompty-gen` отвечает исключительно за генерацию структур данных (DTO) и маппинг переменных в `*PromptExecution`. Он **не должен** генерировать методы выполнения (Execute), сетевых клиентов или импортировать адаптеры.
3. **Domain Isolation:** Вся магия с рефлексией и маппингом Go-функций в инструменты (Tools) является зоной ответственности библиотеки `toolsy`. В `prompty` инструменты остаются простыми DTO.

---

## Задача 1. Исправление логики резолва PromptID в `prompty-gen`

**Проблема:**
Сейчас генератор формирует `PromptID` на основе имени файла, игнорируя иерархию папок и поле `id` внутри самого манифеста. Это приводит к конфликту контрактов (Mismatch ID) между рантайм-реестром и сгенерированным кодом.

**Решение (Clean Break — slash-only ID):**
Канонический Prompt ID — только `io/fs` slash-формат (например, `internal/router`). Dotted alias (`internal.router`) не поддерживается. User-facing API валидируется через `prompty.ValidateID` (`fs.ValidPath` + запрет расширений).

Алгоритм вычисления ID в генераторе (в `cmd/prompty-gen/main.go` при парсинге манифеста):

1. **Приоритет 1 (Explicit ID):** Если в манифесте заполнено поле `id` (например, `id: internal/router`), генератор обязан использовать именно эту строку как значение константы.
2. **Приоритет 2 (Relative Path Fallback):** Если поле `id` пустое, генератор вычисляет путь к файлу *относительно* директории поиска, отбрасывает расширение и сохраняет slash-путь.
   * *Пример:* Файл `prompts/internal/router.yaml` (поиск в `prompts/`) → ID: `internal/router`.
   * Функция `Pascal(...)` конвертирует `"internal/router"` в `InternalRouter` и `RenderInternalRouter`.

**Internal env-candidate:** Суффикс `.env` (например, `internal/router.prod`) допустим только во внутренних fetch/resolve путях (`ValidatePathForFetch`), но не как публичный user-facing ID.

**Windows:** fileregistry использует `filepath.FromSlash(id)` при резолве путей для совместимости с Windows.

**Критерии приемки (DoD 1):**
- [ ] При наличии поля `id: internal/router` в манифесте генерируется `const InternalRouter PromptID = "internal/router"`.
- [ ] При отсутствии поля `id`, для файла `prompts/workers/image_analyze.yaml` генерируется `const WorkersImageAnalyze PromptID = "workers/image_analyze"`.

---

## Задача 2. Управление контекстом (Context Management Middleware)

**Проблема:**
Для предотвращения переполнения контекстного окна (Context Window Limit) агентам нужны механизмы обрезки или суммаризации истории. Это не должно вшиваться в ядро или структуру `PromptExecution`.

**Решение:**
Реализовать паттерн обрезки истории с использованием существующего в ядре интерфейса `prompty.Middleware`.

1. Создать новый подпакет утилит: `prompty/middleware/contextx/` (или добавить в существующие примеры).
2. Реализовать функцию-конструктор, которая принимает лимит токенов и `prompty.TokenCounter`.
3. Middleware должен перехватывать `*PromptExecution`, вычислять размер токенов (игнорируя системные промпты, которые обрезать нельзя), и при превышении лимита — удалять старые сообщения с ролью `user` и `assistant` из `exec.Messages`, пока размер не уложится в бюджет.

**Пример сигнатуры:**
```go
package contextx

import "github.com/skosovsky/prompty"

func WithTokenBudget(maxTokens int, counter prompty.TokenCounter) prompty.Middleware {
    return func(next prompty.Invoker) prompty.Invoker {
        return prompty.InvokeFunc(func(ctx context.Context, exec *prompty.PromptExecution) (*prompty.Response, error) {
            // Логика обрезки exec.Messages
            // ...
            return next.Invoke(ctx, exec)
        })
    }
}
```

**Критерии приемки (DoD 2):**
- [ ] Логика реализована исключительно как `prompty.Middleware`.
- [ ] Ядро `prompty` (файлы `client.go`, `payload.go`) не изменено.
- [ ] Написан Unit-тест с моковым счетчиком токенов, доказывающий, что старые сообщения удаляются, а системное сообщение остается нетронутым.

---

## Задача 3. Observability & OpenTelemetry (Изолированный подмодуль)

**Проблема:**
Интеграция стандартов распределенной трассировки (OpenTelemetry) критически важна, но добавление `go.opentelemetry.io/otel` в `go.mod` основного модуля `prompty` недопустимо (нарушение Zero Dependency).

**Решение:**
Создать отдельный Go-модуль (со своим `go.mod`) для интеграции с Otel.

1. Создать директорию `prompty/ext/otelprompty`.
2. Инициализировать в ней отдельный модуль: `go mod init github.com/skosovsky/prompty/ext/otelprompty`.
3. В этом модуле реализовать `TracingMiddleware`, который будет извлекать ID промпта из `PromptExecution` и создавать Otel-спаны (Spans) с соответствующими атрибутами (model, tokens, latency).

**Пример реализации (`prompty/ext/otelprompty/middleware.go`):**
```go
package otelprompty

import (
    "context"
    "go.opentelemetry.io/otel"
    "go.opentelemetry.io/otel/trace"
    "github.com/skosovsky/prompty"
)

func TracingMiddleware(tracerName string) prompty.Middleware {
    tracer := otel.Tracer(tracerName)
    return func(next prompty.Invoker) prompty.Invoker {
        return prompty.InvokeFunc(func(ctx context.Context, exec *prompty.PromptExecution) (*prompty.Response, error) {
            spanName := "Generate"
            // Используем ID промпта (если генератор или пользователь его проставил)
            ctx, span := tracer.Start(ctx, spanName, trace.WithAttributes(
                // ... атрибуты ...
            ))
            defer span.End()

            resp, err := next.Invoke(ctx, exec)
            if err != nil {
                span.RecordError(err)
            }
            return resp, err
        })
    }
}
```

**Критерии приемки (DoD 3):**
- [ ] Папка `prompty/ext/otelprompty` содержит собственный `go.mod`.
- [ ] В корневом `prompty/go.mod` нет упоминаний `opentelemetry`.
- [ ] Middleware корректно оборачивает вызов `next.Invoke` и закрывает спан в `defer`.

---

## Что СТРОГО ЗАПРЕЩЕНО делать в рамках этого ТЗ (Анти-цели):
1. **Запрещено** добавлять в `prompty-gen` генерацию методов `Execute` или `ExecuteStream`. Генератор возвращает только `RenderXxx(...) (*prompty.PromptExecution, error)`.
2. **Запрещено** добавлять в ядро `prompty` логику рефлексии (пакет `reflect`) для парсинга сигнатур Go-функций в инструменты (`Tools`). Это остается зоной ответственности библиотеки `toolsy`.


ДОПОЛНЕНИЕ К ТЗ (Что я забыл включить в прошлый раз)

Раз мы делаем библиотеку готовой к 2026 году, к трем задачам из прошлого ТЗ добавляются еще две:

Задача 4. Constrained Decoding в Адаптерах
Проблема: Метод ExecuteWithStructuredOutput полагается на то, что модель "поймет" текстовую инструкцию вернуть JSON. Это ненадежно.
Решение:

В интерфейс адаптеров и их реализации (openai, gemini, anthropic) необходимо добавить проброс поля exec.ResponseFormat из PromptExecution.

Если ResponseFormat содержит схему (например, RouterOutput), адаптер обязан включить нативный JSON Mode (или Tool Use для Anthropic), передав эту схему напрямую в API провайдера.
Это радикально снизит количество ретраев и ошибок парсинга в рантайме.

Задача 5. Метаданные манифестов и Environment Fallback
Проблема: В логах сложно понять, какая версия промпта отработала.
Решение:

Манифест: В prompty/manifest/raw.go добавить парсинг блока metadata: (map[string]any). Передавать этот блок в PromptExecution.Metadata (чтобы Middleware из Задачи 3 мог забрать оттуда version или tags для трейсинга).

Реестры: Добавить в fileregistry опцию WithEnvironment(env string). Если опция задана (например, prod), метод GetTemplate должен сначала пытаться прочитать файл {id}.prod.yaml, и только при его отсутствии падать на {id}.yaml.

1. Уточнение к Задаче 5 (Не забыть про другие реестры!)

В ТЗ сказано: "Добавить в fileregistry опцию WithEnvironment(env string)".

В чем подвох: В архитектуре prompty есть не только файлы на диске. У вас есть embedregistry (для запеченных в бинарник промптов через go:embed) и remoteregistry/git (для удаленных).

Как поправить в ТЗ: Указать, что паттерн WithEnvironment должен быть добавлен консистентно во все 3 базовых реестра (fileregistry, embedregistry, git). Иначе при деплое в прод (где промпты часто запекаются в embed) фича фоллбека просто не сработает.

2. Уточнение к Задаче 4 (Специфика адаптера Anthropic)

В ТЗ сказано: "включить нативный JSON Mode (или Tool Use для Anthropic), передав эту схему напрямую".

В чем подвох: У OpenAI и Gemini есть нативные флаги response_format / response_schema. У Anthropic (Claude) такого API для JSON нет вообще! Там "Structured Output" делается хаком: мы передаем схему как инструмент (Tool) и ставим флаг tool_choice: {"type": "tool", "name": "output_format"}, заставляя модель "вызвать" этот инструмент.

Как поправить в ТЗ: Прямо написать подсказку для разработчика адаптера anthropic.go: "Для Anthropic ResponseFormat должен конвертироваться в единственный обязательный Tool, который модель обязана вызвать. Ядро prompty не меняется, маппинг происходит строго внутри адаптера Anthropic". Это сэкономит разработчику часы гугления документации Claude.

3. Уточнение к Задаче 5 (Поле Metadata в структуре)

В ТЗ сказано: "Передавать этот блок в PromptExecution.Metadata".

В чем подвох: Сейчас в PromptExecution (в ядре, файл payload.go) нет такого поля. Если маппер из raw.go попытается его передать, компилятор упадет.

Как поправить в ТЗ: Явно зафиксировать: "Добавить в структуру prompty.PromptExecution поле Metadata map[string]any. Оно должно инициализироваться на этапе Template.Format() и прокидываться до самого конца цепочки (до адаптеров и Middleware)".

2. Учли ли мы Clean Break в задачах?

Да, мы учли его идеологически, но ты прав, что в тексте ТЗ это нужно прописать явно, чтобы разработчик не пытался сохранить обратную совместимость там, где её нужно резать.

Вот где концепция Clean Break должна жестко применяться в наших задачах:

В Генераторе (Задача 1): Clean Break означает, что мы больше не поддерживаем старые YAML-манифесты без блоков messages или input_schema в режиме full. Генератор должен падать с ошибкой, заставляя переписать YAML под v2.0. Никаких фоллбеков для legacy-формата.

В Адаптерах (Задача 4): Clean Break означает, что мы меняем сигнатуры внутренних методов адаптеров, чтобы они строго требовали exec.ResponseFormat. Мы не оставляем старых методов-оберток ради совместимости.

В Метаданных (Задача 5 - то, что мы обсуждаем сейчас): Разработчик должен заменить старую реализацию PromptMetadata, а не пытаться расширить её сбоку, боясь сломать старые тесты. Старые тесты должны быть переписаны.

---

## Реализованный контракт (Implementation Notes)

### List() — base ID only, no env suffix
`fileregistry.List()` и `embedregistry.List()` возвращают только base ID (без env-суффикса). Файлы `agent.yaml` и `agent.prod.yaml` оба маппятся в `"agent"`. Алгоритм: после удаления расширения, в basename всё после первой точки считается env-suffix и отбрасывается (`router.prod` → `router`). Paths под WithPartials исключаются.

### Env fallback — internal only
Суффикс `.env` допустим только во внутренних fetch/resolve путях. User-facing ID всегда slash без точки (`internal/router`). GetTemplate(id, env) пробует `id.env` затем `id`.

### contextx trim — immutable, deep copy
`WithTokenBudget` не мутирует исходный `exec`. Trim выполняется на копии: `execCopy := *exec`, `execCopy.Messages = make([]ChatMessage, len(exec.Messages)); copy(...)`. MediaPart учитывается через `WithMediaTokenPenalty` (по умолчанию 256). При `total-turnTokens <= maxTokens` устанавливается `trimEnd = end` перед break.

### otelprompty — stream metrics via defer
В `GenerateStream` финализация атрибутов (latency_ms, tokens_total) вынесена в `defer`, чтобы метрики записывались даже при раннем `yield=false` (прерванный стрим).

### prompty-gen — no basename fallback
`idFromRelativePath` не использует `filepath.Base` при неудачном resolve. Если путь не под queries — возвращается `""`, callers возвращают ошибку. Clean-break v2 (messages, input_schema) проверяется и в consts flow (`loadManifestID`).

### Structured output (адаптеры)
- **OpenAI:** strict mode включён, схема нормализуется (additionalProperties: false для type: object).
- **Anthropic:** fail-fast при одновременных Tools и ResponseFormat (`ErrToolsWithResponseFormat`).

### Windows
fileregistry использует `filepath.FromSlash(id)` при резолве путей.
~~~~~~~~
