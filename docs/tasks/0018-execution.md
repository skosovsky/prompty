---
id: 0018
title: "Модернизация исполнения промптов"
status: blocked
priority: low
created: 2026-03-19
---

# Модернизация исполнения промптов

## Зачем

Разделить простой текстовый запрос и типизированное исполнение.

## Что сделать

Сверить текстовый помощник и поставщика схемы.

## Критерии готовности

Оба пути документированы и покрыты примерами.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task18.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
**Техническое Задание (ТЗ): Модернизация ядра `prompty` до стандарта 2026 года (Enterprise LLM Orchestration)**

**Статус:** Утверждено к реализации.
**Архитектурные принципы:** Clean Break v2.0, Bring Your Own Types (BYOT), нулевые внешние зависимости (только `stdlib`), строгая изоляция слоев.

---

### Раздел 1. Упрощение синтаксиса (Convenience API)
**Цель:** Снизить порог входа для скриптов и тривиальных задач без ущерба для Contract-First подхода в основном коде.
**Файл:** `prompty/convenience.go`

**Требования:**
1. Реализовать высокоуровневую функцию `GenerateText`.
2. Функция должна брать на себя конструирование `PromptExecution` и `ChatMessage`.
3. **Защита архитектуры:** Функция должна сопровождаться явным комментарием-предупреждением для линтеров и разработчиков.

**Контракт:**
```go
// GenerateText is intended for prototyping, scripts, and simple tasks.
// For production, use prompty-gen and typed facade executions to maintain observability.
func GenerateText(ctx context.Context, invoker Invoker, prompt string, opts ...Option) (string, error) {
    // ...
}
```

---

### Раздел 2. Strict Structured Outputs & Semantic Retry
**Цель:** Гарантия 100% валидного JSON на уровне LLM и семантическая валидация без привязки ядра к сторонним библиотекам.
**Файлы:** `prompty/structured_output.go`

**Требования к Схемам (Strict Output):**
1. Ввести интерфейс `SchemaProvider` (утиная типизация).
2. Внутри `ExecuteWithStructuredOutput[T any]`, перед вызовом модели, проверять: реализует ли `*T` или `T` этот интерфейс.
3. Если да — автоматически инжектить возвращаемую мапу в параметры провайдера (`response_format` / `response_schema`).

```go
type SchemaProvider interface {
    JSONSchema() map[string]any
}
```

**Требования к Семантической валидации (Semantic Retry):**
1. Ввести интерфейс `Validatable` (утиная типизация).
2. После успешного `json.Unmarshal`, проверять реализацию интерфейса.
3. Если `Validate() error` возвращает ошибку, `prompty` автоматически формирует системное/пользовательское сообщение: `"The JSON format is valid, but data violates business rules: <err.Error()>. Fix it."` и уходит на retry-цикл.

```go
type Validatable interface {
    Validate() error
}
```

---

### Раздел 3. Встроенный Retry-цикл для Tool Calls
**Цель:** Автоматическое исправление галлюцинаций LLM в параметрах тулов без смешивания `prompty` и `toolsy`.
**Файл:** `prompty/tool_retry.go`

**Требования:**
1. Ввести интерфейс `ToolValidator` для абстрагирования от конкретной реализации реестра тулов.
2. Реализовать `ExecuteWithToolValidation`, который работает как цикл `while`.
3. Если модель возвращает `ToolCallPart`, ядро передает `name` и `args` в `ToolValidator`.
4. При ошибке валидации ядро само создает `ToolResultPart` с флагом ошибки и текстом, после чего сразу запрашивает модель повторно, не возвращая управление прикладному уровню.

**Контракт:**
```go
type ToolValidator interface {
    ValidateToolCall(name string, argsJSON string) error
}

func ExecuteWithToolValidation(ctx context.Context, invoker Invoker, exec *PromptExecution, validator ToolValidator, maxRetries int) (*PromptExecution, error)
```

---

### Раздел 4. Умная обрезка контекста (Context Window Truncation)
**Цель:** Защита от переполнения токенов (HTTP 400 Context Length Exceeded) с сохранением транзакционности тулов.
**Файл:** `prompty/truncate.go`

**Требования:**
1. Ввести интерфейс `TokenCounter` для подсчета токенов (абстрагируемся от конкретных токенизаторов tiktoken/gemini).
2. Реализовать метод `exec.Truncate`.
3. **Алгоритм усечения (Критически важно):**
    * Никогда не удалять сообщения с ролью `RoleSystem`.
    * Удаление происходит с начала истории (самые старые сообщения).
    * Если целевое на удаление сообщение — `RoleAssistant` с `ToolCalls`, алгоритм **обязан** удалить и все последующие `RoleTool` сообщения, которые являются ответами на эти вызовы. Разрывать пару "Вызов-Результат" строго запрещено (LLM API ответят HTTP 400).

**Контракт:**
```go
type TokenCounter interface {
    CountTokens(text string) int
}

func (e *PromptExecution) Truncate(maxTokens int, counter TokenCounter) error
```

---

### Раздел 5. Streaming Structured Output
**Цель:** Потоковый возврат валидных элементов структуры для мгновенного рендеринга на клиенте.
**Файл:** `prompty/stream_structured_output.go`

**Требования:**
1. Использовать стандартные итераторы Go 1.23 (`iter.Seq2`).
2. Обернуть существующий метод `GenerateStream`.
3. Реализовать легковесный стейт-машинный буфер (Bracket-counting) без внешних зависимостей. Буфер считает открывающие `{` и закрывающие `}` скобки.
4. Как только баланс скобок указывает на закрытие целостного объекта (например, элемента массива), кусок буфера отправляется в `json.Unmarshal`. Успешный результат передается в `yield(obj, nil)`.

**Контракт:**
```go
func StreamStructuredOutput[T any](ctx context.Context, invoker Invoker, exec *PromptExecution) iter.Seq2[T, error]
```

---

### Раздел 6. Definition of Done (Критерии приемки)
1. **Изоляция:** Файл `go.mod` модуля `prompty` не содержит новых зависимостей (включая валидаторы или токенизаторы).
2. **BYOT сохранено:** Пользовательские структуры для `ExecuteWithStructuredOutput` не обязаны встраивать базовые структуры `prompty`. Все работает через проверку наличия методов `Validate` и `JSONSchema`.
3. **Unit-Тесты:** Написан строгий тест для алгоритма `Truncate`, доказывающий, что сироты-тулы (`orphaned tool calls`) не остаются в массиве сообщений.
4. **Интеграция:** `toolsy.Registry` легко оборачивается в адаптер, реализующий `prompty.ToolValidator`, в коде самого приложения (`kosmify`), доказывая корректность развязки слоев.
~~~~~~~~
