---
id: 0017
title: "Стабилизация ядра и адаптеров"
status: blocked
priority: low
created: 2026-03-18
---

# Стабилизация ядра и адаптеров

## Зачем

Сохранить исходный запрос при обработке.

## Что сделать

Проверить сокращение контекста и конфликтующие директивы.

## Критерии готовности

Исходное исполнение не мутирует, конфликты возвращают ошибку.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task17.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Техническое Задание: Стабилизация ядра Prompty v2.0 и Адаптеров (Task 17)

## Контекст и Архитектурные Принципы
Данное ТЗ описывает финальный этап перехода на архитектуру **Clean Break v2.0**. Все доработки должны строго следовать принципам:
1. **Zero-Mutability (Неизменяемость):** Middleware никогда не мутирует входящий `PromptExecution`.
2. **Fail-Fast (Быстрое падение):** Адаптеры и генератор должны падать с явной ошибкой при малейшем нарушении контракта. Никаких «тихих» фоллбеков.
3. **Domain Isolation:** Ядро не знает о бизнес-логике, генератор не знает о рантайме.

---

## Задача 1: Исправление семантики тримминга в `middleware/contextx` (Критично)
**Файл:** `prompty/middleware/contextx/contextx.go`

**Суть проблемы:** Текущая реализация мутирует оригинальный слайс сообщений (что ломает ретраи и пайплайны), имеет баг в цикле подсчета токенов (ранний `break`) и не учитывает "вес" картинок (`MediaPart`).

**Требования к реализации:**
1. **Deep Copy Слайса:** В методах `Generate` и `GenerateStream` перед вызовом `trimToTokenBudget` необходимо создать глубокую копию слайса `Messages`.
   ```go
   execCopy := *exec
   execCopy.Messages = make([]prompty.ChatMessage, len(exec.Messages))
   copy(execCopy.Messages, exec.Messages)
   ```
2. **Исправление цикла (Turn-блоков):** Убедиться, что при `total - turnTokens <= cfg.maxTokens` переменная `trimEnd` обновляется **до** вызова `break`, чтобы последний удаляемый блок реально списывался из бюджета.
3. **Учет `MediaPart`:** В функции `countMessageTokens` добавить обработку `prompty.MediaPart`. Если у сообщения есть медиа-часть, добавлять к `total` значение `cfg.mediaPenalty`.

---

## Задача 2: Изоляция контрактов в Адаптерах (OpenAI & Anthropic)
**Файлы:** `prompty/adapter/openai/openai.go`, `prompty/adapter/anthropic/anthropic.go`

**Суть проблемы:** OpenAI не включает нативный `Strict Mode` для JSON, а Anthropic молча "проглатывает" конфликт между `Tools` и `ResponseFormat`.

**Требования к реализации:**
1. **OpenAI (Strict Mode):** В функции `Translate` при формировании `ResponseFormatJSONSchemaJSONSchemaParam` необходимо жестко передавать флаг `Strict: openai.Bool(true)`.
2. **Anthropic (Fail-Fast):** В функции `Translate` в самом начале (до сборки параметров) добавить проверку:
   ```go
   if exec.ResponseFormat != nil && len(exec.Tools) > 0 {
       return nil, fmt.Errorf("anthropic adapter: cannot use both Tools and ResponseFormat simultaneously: %w", prompty.ErrConflictingDirectives)
   }
   ```
   *(Убедиться, что переменная `ErrConflictingDirectives` объявлена в `prompty/errors.go`)*.

---

## Задача 3: Нормализация Env-суффиксов в `List()`
**Файлы:** `prompty/fileregistry/registry.go`, `prompty/embedregistry/registry.go`

**Суть проблемы:** Метод `List()` возвращает наружу ID с окружениями (например, `internal/router.prod`), что ломает консистентность, так как базовый ID промпта — это `internal/router`.

**Требования к реализации:**
1. При формировании списка ID в методе `List()` необходимо "схлопывать" environment-суффиксы.
2. **Алгоритм очистки:** Взять относительный путь без расширения (например, `internal/router.prod`). Найти *последний* сегмент пути (через `filepath.Base` или `path.Base`). Если в нем есть точка, всё начиная с первой точки — отбросить.
   * *Пример:* `internal/router.prod` -> `internal/router`.
   * *Пример:* `personas/sales` -> `personas/sales`.
3. Результирующий список ID должен содержать только уникальные базовые ID (использовать `map[string]struct{}` для дедупликации).

---

## Задача 4: Финализация телеметрии в `otelprompty` (Стримы)
**Файл:** `prompty/ext/otelprompty/otel.go` (или `middleware.go`)

**Суть проблемы:** В методе `GenerateStream`, если клиент прерывает чтение стрима (возвращает `yield = false`), метрики токенов и задержки (latency) не записываются в Span, так как код просто делает `return`.

**Требования к реализации:**
1. Вынести запись атрибутов (`span.SetAttributes`) и `span.End()` в блок `defer`.
2. Завести локальные переменные для `totalTokens` и `finishReason`, которые будут обновляться внутри цикла `for stream.Next()`.
3. При выходе из функции (по любой причине: конец стрима, `yield == false`, или ошибка) `defer` должен гарантированно записать собранные на данный момент метрики.

---

## Задача 5: Строгость генератора и зависимости
**Файлы:** `prompty/cmd/prompty-gen/main.go`, `prompty/cmd/prompty-gen/go.mod`

**Суть проблемы:** Режим `consts` пропускает сломанные манифесты, а `go.mod` конфликтует с нерелизным `parser/yaml`.

**Требования к реализации:**
1. **Строгий Consts Mode:** В `prompty-gen/main.go` функция, загружающая манифест (и для `types`, и для `consts`), обязана проверять, что манифест соответствует v2.0 (есть непустой `messages` и инициализированный `input_schema`). При отсутствии — возвращать ошибку (вызывающий код завершает программу с ненулевым кодом выхода).
2. **Запрет `filepath.Base`:** В функции вычисления ID из пути (`idFromRelativePath`) убрать фоллбек до имени файла. Если относительный путь от `query` вычислить невозможно — падать с ошибкой выполнения (runtime error).
3. **Стабилизация `go.mod`:** В файле `prompty/cmd/prompty-gen/go.mod` добавить (или убедиться в наличии) директиву:
   `replace github.com/skosovsky/prompty => ../../`
   Это легализованный Go-way для монорепозиториев.

---

## Критерии приемки (Definition of Done)

1. **Тесты Контекста:** Unit-тест для `contextx` подтверждает, что при тримминге оригинальный массив `Messages` в `*PromptExecution` остается нетронутым (проверка указателей/длины до и после).
2. **Тесты Адаптеров:** * Тест OpenAI проверяет, что в сгенерированном JSON-запросе присутствует `"strict": true`.
   * Тест Anthropic падает с `ErrConflictingDirectives`, если передать и `Tools`, и `ResponseFormat`.
3. **Тесты Реестра:** `fileregistry.List()` на папке с файлами `a.yaml` и `a.prod.yaml` возвращает ровно один ID: `a`.
4. **Интеграция:** Бэкенд `kosmify` успешно компилируется, кодогенератор не выдает `unknown revision` для `parser/yaml`.

---

## Реализованный контракт (Implementation Notes)

### ErrConflictingDirectives — единый fail-fast контракт
В `prompty/errors.go` добавлен `ErrConflictingDirectives`. Anthropic adapter при `exec.ResponseFormat != nil && len(exec.Tools) > 0` возвращает `fmt.Errorf(..., prompty.ErrConflictingDirectives)`. Тесты проверяют `errors.Is(err, prompty.ErrConflictingDirectives)`.

### Response.FinishReason и ResponseChunk.FinishReason
Опциональные поля `FinishReason string` добавлены в обе структуры (`response.go`). OpenAI проставляет в sync `ParseResponse` и в stream `ExecuteStream` из API. Anthropic — в sync `ParseResponse` из `msg.StopReason`. Стрим Anthropic пока возвращает `adapter.ErrStreamNotImplemented`.

### OpenAI strict mode — инварианты схемы
При `Strict: true` OpenAI требует: у всех объектов в `ResponseFormat.Schema` — массив `required` и `additionalProperties: false`. Адаптер добавляет `additionalProperties: false` через `normalizeSchemaForStrict`, если не задано. Если промпт-инженер не укажет `required` в YAML, API может вернуть 400.

### Телеметрия prompty.finish_reason
В `ext/otelprompty`: `Generate` (sync) и `GenerateStream` (defer) записывают атрибут `prompty.finish_reason` при непустом значении.
~~~~~~~~
