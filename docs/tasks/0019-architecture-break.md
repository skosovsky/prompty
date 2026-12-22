---
id: 0019
title: "Изменение контрактов компонентов"
status: blocked
priority: low
created: 2026-03-19
---

# Изменение контрактов компонентов

## Зачем

Согласовать проверку результата и управление повторами.

## Что сделать

Проверить извлечение схем и обработку ошибок.

## Критерии готовности

Поведение для явной схемы и автоматического вывода различимо.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task19.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
**Техническое Задание (ТЗ): Архитектура `prompty` 2026 (Clean Break)**

**Статус:** Утверждено к реализации.
**Архитектурные принципы:** The AI Way (максимальный DX), Clean Break (никакой обратной совместимости, нулевые зависимости ядра), Stateless Core, Interceptor-based Retries.

Это ТЗ полностью переписывает подход к структурированному выводу и ретраям, устраняя "преждевременную оптимизацию" и хардкод циклов.

---

### Раздел 1. Dual Schema Engine (Двойной движок JSON Schema)
**Цель:** Дать идеальный Developer Experience (Zod-like) без кодогенерации для прототипов, сохранив O(1) производительность для Production.
**Файлы:** `prompty/schema.go`, `prompty/schema_reflect.go`

**Требования:**
1. **Интерфейс Production-уровня (Утиная типизация):**
   Сохранить контракт `SchemaProvider`. Если тип его реализует, ядро берет схему оттуда.
   ```go
   type SchemaProvider interface {
       JSONSchema() map[string]any
   }
   ```
2. **Встроенный Reflect-генератор (Для прототипов):**
   Написать внутри ядра минималистичный генератор JSON Schema на базе пакета `reflect` (без использования сторонних библиотек вроде `invopop`). Он должен понимать базовые типы (struct, slice, int, string, bool) и читать стандартный тег `json:"name,omitempty"`.
3. **Единая точка входа `ExtractSchema(v any) map[string]any`:**
   Функция проверяет: реализует ли `v` `SchemaProvider`? Если да — возвращает O(1) схему. Если нет — прогоняет через встроенный `reflect`-генератор.

---

### Раздел 2. Stateless Executors (Атомарные исполнители без хардкода)
**Цель:** Выпилить все циклы `for` из ядра исполнителей. Методы должны стать детерминированными: один вызов — один результат (или типизированная ошибка с контекстом).
**Файлы:** `prompty/structured_output.go`, `prompty/tool_validation.go`

**Требования:**
1. **Переработка `ExecuteWithStructuredOutput`:**
   * Метод делает **ровно один запрос** к LLM.
   * Вызывает `extractSchema` и инжектит в запрос.
   * Получает ответ, очищает Markdown, делает `json.Unmarshal`.
   * Вызывает `Validatable.Validate()`, если интерфейс реализован.
   * **При любой ошибке** (схема или семантика) возвращает специальную ошибку `ValidationError`.
2. **Переработка `ExecuteWithToolValidation`:**
   * Делает **ровно один запрос**.
   * Проверяет тулы через `ToolValidator`.
   * При наличии галлюцинаций в параметрах тулов возвращает `ToolCallError`.

---

### Раздел 3. Информативные Ошибки (Контекст для исправления)
**Цель:** Ошибки должны содержать достаточно информации, чтобы вышестоящий слой (Retry Orchestrator) мог сформировать промпт для исправления (Self-Correction Scratchpad).
**Файлы:** `prompty/errors.go`

**Контракты:**
```go
// Возвращается при ошибках JSON или семантики (Validatable)
type ValidationError struct {
    RawAssistantMessage *ChatMessage // Ответ LLM, который вызвал ошибку
    FeedbackPrompt      string       // Текст для LLM: "Invalid JSON: ..." или "Age must be > 18"
    Err                 error        // Исходная ошибка
}

// Возвращается, если LLM вызвала тул с кривыми аргументами
type ToolCallError struct {
    RawAssistantMessage *ChatMessage   // Сообщение с ToolCallPart
    ToolResults         []*ContentPart // Готовые ToolResultPart с IsError=true и текстами ошибок
    Err                 error
}
```

---

### Раздел 4. Retry Orchestrator (Оркестрация повторных попыток)
**Цель:** Вынести логику повторных вызовов, бэкоффов и мутации контекста в переиспользуемую обертку.
**Файлы:** `prompty/retry.go`

**Требования:**
1. Создать функцию `WithRetry` (или структуру `RetryOrchestrator`), которая принимает функцию-экзекьютор и лимит попыток.
2. **Умная обработка ошибок (Pattern Matching):**
   Оркестратор вызывает экзекьютор. Если возвращается ошибка, он проверяет её тип:
   * `if errors.As(err, &valErr)`: Оркестратор клонирует `PromptExecution`, добавляет в историю `valErr.RawAssistantMessage`, затем добавляет `RoleUser` с текстом `valErr.FeedbackPrompt` и делает новый виток цикла.
   * `if errors.As(err, &toolErr)`: Оркестратор клонирует `PromptExecution`, добавляет `toolErr.RawAssistantMessage`, затем добавляет `RoleTool` с `toolErr.ToolResults` и делает новый виток.
3. Это позволит пользователям вешать метрики (OTel), логирование и кастомные бэкоффы на каждый виток ретрая, просто написав свой оркестратор, не меняя ядро.

---

### Раздел 5. The AI Way: Идеальный сахар (Convenience API)
**Цель:** Дать возможность в 2 строчки получить типизированную структуру из сырого текста, используя магию двойного движка.
**Файлы:** `prompty/convenience.go`

**Контракт:**
```go
// GenerateStructured - это обертка над Stateless экзекьютором и Retry Оркестратором.
// Она автоматически соберет PromptExecution, сгенерирует схему (через reflect или интерфейс),
// вызовет LLM и, при необходимости, исправит ошибки через Retry-цикл.
func GenerateStructured[T any](ctx context.Context, invoker Invoker, prompt string) (T, error) {
    // 1. Создаем PromptExecution с RoleUser(prompt)
    // 2. Вызываем Orchestrator( ExecuteWithStructuredOutput[T] )
    // 3. Возвращаем готовую структуру T
}
```

---

### Раздел 6. Definition of Done (Критерии приемки)

1. **Zero Dependencies:** В `go.mod` пакета `prompty` нет библиотеки `invopop/jsonschema` и других внешних пакетов генерации.
2. **Cross-Validation Test:** Написан тест `TestDualSchemaEngine_Consistency`. Берется сложная структура (со вложенностью и тегами `omitempty`), для нее генерируется мапа через `prompty-gen` (mock) и через внутренний `reflect`. `assert.Equal` доказывает, что мапы идентичны на 100%.
3. **Stateless Core Test:** Тесты `ExecuteWithStructuredOutput` и `ExecuteWithToolValidation` проверяют, что методы **никогда** не делают больше одного HTTP-вызова (mock invoker вызывается строго 1 раз), а при ошибке возвращают `ValidationError` / `ToolCallError` с корректно заполненным `RawAssistantMessage`.
4. **Retry Loop Test:** Тест `RetryOrchestrator` доказывает, что при получении `ValidationError` оркестратор корректно формирует хвост из двух сообщений (Assistant + User Correction) перед повторным вызовом.
5. **DX Test:** Написан `ExampleGenerateStructured`, в котором разработчик объявляет анонимную/новую структуру `type Result struct { Name string }` без методов, вызывает `GenerateStructured[Result]` и успешно получает типизированный ответ.

---

### 📝 Дополнения к ТЗ (Patch v1.1)

#### 1. Дополнение в Раздел 1: Поддержка Strict Mode (OpenAI / Claude)
**Контекст:** Чтобы заставить LLM гарантированно возвращать 100% валидный JSON без выдуманных полей, схема должна быть максимально жесткой.
**Новые требования к `reflect`-генератору (`prompty/schema_reflect.go`):**
* **Запрет фантазий:** Для каждого `object` (структуры) генератор **обязан** устанавливать поле `"additionalProperties": false`.
* **Явные требования:** Все поля структуры по умолчанию добавляются в массив `"required"`. Исключение делается **только** для тех полей, у которых явно указан тег `json:"...,omitempty"` или если это указатель (`*string`), допускающий `null`.

#### 2. Дополнение в Раздел 4: Предохранители Оркестратора
**Контекст:** Защита от утечек горутин, таймаутов HTTP-запросов и сжигания бюджета на API.
**Новые требования к `RetryOrchestrator` (`prompty/retry.go`):**
* **Обязательный лимит:** Оркестратор не имеет права существовать без жестко заданного лимита попыток. Сигнатура обязана требовать этот параметр:
  ```go
  func WithRetry[T any](maxRetries int, executor func() (T, error)) (T, error)
  ```
* **Проверка отмены (Context Aware):** В начале каждого витка цикла (до вызова экзекьютора и после добавления Scratchpad) оркестратор обязан проверять контекст:
  ```go
  if err := ctx.Err(); err != nil {
      return zero, fmt.Errorf("retry aborted due to context cancellation: %w", err)
  }
  ```

#### 3. Дополнение в Раздел 6: Обновление Definition of Done (DoD)
* **Проверка Strict Mode:** В тесте `TestDualSchemaEngine_Consistency` и в unit-тестах рефлексии должно быть явное `assert.False(t, schema["additionalProperties"])` и проверка того, что массив `required` содержит правильный набор полей.
* **Проверка таймаутов:** Написать тест `TestRetryOrchestrator_ContextCancellation`, который передает `context.WithTimeout(ctx, 10*time.Millisecond)` и мок-экзекьютор с задержкой, доказывая, что цикл ретраев прерывается мгновенно, не дожидаясь исчерпания `maxRetries`.

---

### Итог

С этими дополнениями архитектура становится не просто «чистой», она становится **пуленепробиваемой (bulletproof)**.

* Мы защитили DX через рефлексию.
* Мы защитили графовую логику через Stateless Executors.
* Мы защитили бюджет через лимиты и строгие JSON-схемы.
~~~~~~~~
