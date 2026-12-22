---
id: 0020
title: "Валидация предложенных изменений ядра"
status: blocked
priority: low
created: 2026-03-25
---

# Валидация предложенных изменений ядра

## Зачем

Сделать расчёт бюджета явным.

## Что сделать

Выделить сокращение контекста и убрать скрытые зависимости счётчика.

## Критерии готовности

Входные данные остаются неизменными.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task20.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: Валидация и уточнение архитектурного рефакторинга `prompty`

## Контекст

Исходная версия ТЗ описывает полезные направления, но в текущем репозитории она частично расходится с реальным кодом:

- файлы лежат в корне модуля (`truncate.go`, `client.go`, `token.go`, `response.go`), а не в `prompty/`;
- основная модель сообщений называется `ChatMessage`, а не `Message`;
- prompt caching уже частично реализован через `ChatMessage.CachePoint`, `cache: true` в manifest и трансляцию в Anthropic;
- `TokenCounter` сейчас имеет контракт `Count(text string) (int, error)`, поэтому новые API нельзя проектировать без учета `error`;
- `LLMClient` используется не только как alias, но и в сигнатурах, комментариях, документации и тестах.

Ниже приведено уточненное ТЗ, привязанное к текущему состоянию кодовой базы.

## Цель

Упростить и очистить публичный API и внутреннюю архитектуру библиотеки без дублирования уже реализованных возможностей:

1. декомпозировать truncation и сделать API обрезки иммутабельным;
2. убрать скрытый контракт `mediaPenaltyProvider` из `TokenCounter`;
3. убрать легаси-термин `LLMClient` из API и документации;
4. добавить token usage breakdown в том же цикле изменений;
5. не дублировать уже существующую поддержку prompt caching.

## Обязательный scope

### Этап 1. Truncation: стратегия + иммутабельность

**Файлы:**
- `truncate.go`
- `truncate_test.go`
- `middleware/contextx/contextx.go`
- при необходимости: `clone.go`, `prompty.go`

**Проблема:**

Сейчас `(*PromptExecution).Truncate(...)` изменяет `e.Messages` in-place. Это противоречит общей идее иммутабельного пайплайна и вынуждает middleware заранее клонировать execution.

**Требования:**

1. Ввести стратегию truncation для `[]ChatMessage`, а не для абстрактного `Message`.
   Рекомендуемый контракт:

   ```go
   type TruncationStrategy interface {
       Truncate(messages []ChatMessage, maxTokens int, counter TokenCounter) ([]ChatMessage, error)
   }
   ```

2. Вынести текущий алгоритм из `truncate.go` в реализацию по умолчанию, например `DropOldestStrategy`.

3. Добавить иммутабельный API на `PromptExecution`, который возвращает новый execution и не меняет исходный.
   Предпочтительный вариант:

   ```go
   func (e *PromptExecution) Truncated(maxTokens int, counter TokenCounter, strategy TruncationStrategy) (*PromptExecution, error)
   ```

4. Сохранить текущую функциональную семантику алгоритма:
- системный и developer prefix не удаляется;
- системные сообщения внутри истории остаются защищенными;
- tool call и связанный tool result не должны разрываться;
- ошибки token counter продолжают пробрасываться наружу.

5. `middleware/contextx` должен использовать новый иммутабельный API напрямую.

6. Старый mutating-метод `Truncate`:
- либо удалить в рамках clear break;
- либо оставить как deprecated wrapper на один релиз.

Это решение нужно зафиксировать до реализации.

### Этап 2. Удаление скрытого контракта `mediaPenaltyProvider`

**Файлы:**
- `token.go`
- `truncate.go`
- `truncate_test.go`
- `middleware/contextx/contextx.go`
- адаптеры/счетчики, если они реализуют новый контракт

**Проблема:**

Сейчас truncation зависит от скрытого type assertion:

```go
if provider, ok := counter.(mediaPenaltyProvider); ok { ... }
```

Это делает `TokenCounter` неполной абстракцией и переносит часть логики подсчета в обход интерфейса.

**Требования:**

1. Убрать `mediaPenaltyProvider`, `mediaPenaltyFromCounter(...)` и wrapper-каунтер в `middleware/contextx`.

2. Расширить контракт подсчета так, чтобы truncation мог считать не только текст, но и multimodal/message-level нагрузку без скрытых кастов.

3. Новый контракт должен сохранять возможность возвращать `error`, потому что текущие тесты и template helpers на это опираются.

4. Допустимы два направления, но нужно выбрать только одно:
- `CountMessage(msg ChatMessage) (int, error)`;
- `CountParts(parts []ContentPart) (int, error)`.

5. `CharFallbackCounter` должен остаться рабочей реализацией по умолчанию и явно инкапсулировать fallback-логику для media, reasoning, tool args и nested tool results.

### Этап 3. Удаление `LLMClient`

**Файлы:**
- `client.go`
- `adapter/client.go`
- `adapter/doc.go`
- `middleware.go`
- `README.md`
- комментарии, примеры, тесты, генератор кода

**Проблема:**

Alias `type LLMClient = Invoker` создает лишний термин и уже расходится с остальной лексикой API.

**Требования:**

1. Удалить alias `type LLMClient = Invoker`.

2. Обновить все публичные сигнатуры, где он фигурирует.
   В частности:

   ```go
   func NewClient[Req any, Resp any](adp ProviderAdapter[Req, Resp], mws ...prompty.Middleware) prompty.Invoker
   ```

3. Удалить все упоминания `LLMClient` из:
- документации;
- комментариев;
- примеров;
- тестов;
- генератора кода и golden-файлов, если они используют этот термин.

### Этап 4. Token usage breakdown

**Файлы:**
- `response.go`
- `adapter/openai/openai.go`
- `adapter/anthropic/anthropic.go`
- соответствующие тесты адаптеров

**Проблема:**

Сейчас token usage уже включен в текущий breaking-change scope, поэтому `Usage` должен расширяться сразу, а не отдельным follow-up после truncation/API cleanup.

**Требования:**

1. Добавить поля:

   ```go
   type Usage struct {
       PromptTokens              int
       CompletionTokens          int
       TotalTokens               int
       PromptTokensCached        int
       PromptTokensCacheCreation int
       CompletionTokensReasoning int
   }
   ```

2. OpenAI adapter должен маппить:
- `prompt_tokens_details.cached_tokens` -> `PromptTokensCached`;
- `completion_tokens_details.reasoning_tokens` -> `CompletionTokensReasoning`.

3. Anthropic adapter должен начать заполнять `Usage` и маппить cache usage:
- `cache_read_input_tokens` -> `PromptTokensCached`;
- `cache_creation_input_tokens` -> `PromptTokensCacheCreation`.

4. Aggregate-поля должны оставаться кросс-провайдерными totals:
- `PromptTokens` включает весь prompt/input budget;
- `TotalTokens` включает полный input budget и completion/output.

### Этап 5. Prompt caching API

В текущем коде уже есть рабочая база:

- `ChatMessage.CachePoint`;
- `cache: true` в manifest;
- Anthropic translation в `cache_control: ephemeral`;
- безопасный ignore в OpenAI/Gemini.

Поэтому **не нужно** в рамках этого ТЗ параллельно вводить новое поле `CacheControl` и дублировать уже существующий API.

Если нужен richer cache API для нескольких провайдеров, это должен быть отдельный дизайн-док с миграцией от `CachePoint` к более выразительной модели.

## Definition of Done

1. Truncation больше не требует hidden cast и возвращает новый `*PromptExecution`, не меняя исходный.

2. В коде отсутствуют:
- `mediaPenaltyProvider`;
- `counter.(mediaPenaltyProvider)`;
- `type LLMClient = Invoker`.

3. Все упоминания `LLMClient` удалены из публичного API, документации, примеров и тестов.

4. Тесты на truncation покрывают:
- текущее поведение алгоритма;
- отсутствие мутации исходного `PromptExecution`;
- отсутствие мутации исходного слайса `Messages`.

5. Добавлены adapter tests на parsing usage для OpenAI и Anthropic, включая breakdown-поля.

6. Baseline failure в `fileregistry/example_test.go` устранен:
- examples используют YAML parser для YAML fixture, поэтому `go test ./...` в корневом модуле больше не падает на этом кейсе.

7. После исправлений обязательная приемка для этой задачи:
- `go test ./...` в корневом модуле;
- `make test-all`.

## Зафиксированные решения

1. `Truncate` удаляем сразу в рамках clear break, deprecated wrapper не оставляем.

2. Для расширения token counting используется `CountMessage(ChatMessage) (int, error)`.

3. Для Anthropic cache usage breakdown делается сразу:
- `cache_read_input_tokens` -> `PromptTokensCached`;
- `cache_creation_input_tokens` -> `PromptTokensCacheCreation`.

4. Token usage breakdown входит в тот же PR, но реализуется после clear break по truncation/API cleanup.
~~~~~~~~
