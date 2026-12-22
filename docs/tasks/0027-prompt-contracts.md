---
id: 0027
title: "Проверка контрактов промптов"
status: blocked
priority: low
created: 2026-05-17
---

# Проверка контрактов промптов

## Зачем

Проверять данные на границе манифеста.

## Что сделать

Согласовать схему, FuncMap и кодогенерацию.

## Критерии готовности

Манифест и сгенерированный код требуют одинаковый набор данных.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task27.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: Contract-Driven Prompts в библиотеке `prompty`

**Статус:** реализовано в `prompty` (интеграция в `kosmify` — follow-up)
**Репозиторий:** `prompty`
**Цель:** Расширить манифест промптов и шаблонизатор для поддержки строгих контрактов инструментов (Fail-Fast) и динамического рендеринга (Conditionals) без хардкода.

## 1. Изменение схемы манифеста (YAML/JSON)

Промпт должен уметь декларировать свои зависимости. В структуру манифеста добавляется новый опциональный массив `required_tools`.

**Файлы к изменению:**

* `prompty/manifest/raw.go` (структура для демаршалинга)
* `prompty/manifest/parse.go`

**Спецификация:**
В базовую структуру манифеста (на уровне `metadata`, `messages`, `model_config`) добавляем:

```go
// prompty/manifest/raw.go (или где описана структура RawManifest)
type RawManifest struct {
    ID             string                 `json:"id" yaml:"id"`
    Metadata       map[string]any         `json:"metadata" yaml:"metadata"`
    RequiredTools  []string               `json:"required_tools,omitempty" yaml:"required_tools,omitempty"` // <-- НОВОЕ
    // ... model_config, messages и т.д.
}

// prompty.Manifest (итоговая доменная модель библиотеки)
type Manifest struct {
    // ...
    RequiredTools []string
}

```

**Пример в YAML:**

```yaml
id: prompts/personas/doctor_agent
required_tools:
  - doctor_search_knowledge_base
  - get_current_time
messages:
  - role: system
    content: "..."

```

*Требование:* Если поле `required_tools` отсутствует, парсер должен возвращать пустой срез (`[]string{}`), а не падать.

## 2. Расширение стандартного `FuncMap` шаблонизатора

Чтобы внутри YAML-файлов (в блоках `content`) можно было писать логику `{{ if hasTool .AllowedTools "yield_control" }}`, библиотека `prompty` должна предоставлять такую функцию "из коробки" в своем `text/template`.

**Файлы к изменению:**

* `prompty/funcmap.go`

**Спецификация:**
Добавить функцию `hasTool` (или `contains`), которая проверяет наличие строки в срезе.

```go
// prompty/funcmap.go

// DefaultFuncMap возвращает стандартные функции для шаблонизатора
func DefaultFuncMap() template.FuncMap {
    fm := template.FuncMap{
        // ... существующие функции (escapeXML и т.д.)
        "hasTool": hasTool,
    }
    return fm
}

// hasTool проверяет, есть ли имя инструмента в списке разрешенных.
// Принимает пустой интерфейс или срез строк, чтобы прощать ошибки типов при рендеринге.
func hasTool(allowedTools []string, toolName string) bool {
    for _, t := range allowedTools {
        if t == toolName {
            return true
        }
    }
    return false
}

```

## 3. Обновление кодогенератора (`prompty-gen`)

Так как `kosmify` активно использует `make generate-prompts` (пакет `cmd/prompty-gen`), кодогенератор должен научиться прокидывать `RequiredTools` в генерируемый Go-код, чтобы приложение могло обращаться к нему статически.

**Файлы к изменению:**

* `prompty/cmd/prompty-gen/gen/types_manifest.go` (и/или `spec.go`)

**Спецификация:**
В генерируемые структуры для каждого промпта (например, `SupportAgentPrompt`) нужно добавить метод `RequiredTools() []string`.

```go
// Пример того, что должен генерировать prompty-gen:
func (p *DoctorAgentPrompt) RequiredTools() []string {
    return []string{"doctor_search_knowledge_base", "get_current_time"}
}

```

## 4. Критерии приемки (Definition of Done) в `prompty`

- [x] **Парсинг:** Манифесты с ключом `required_tools` парсятся через `manifest.Parse()` (JSON и YAML); поле доступно в `ChatPromptTemplate` и `PromptExecution`. Отсутствие поля → `[]string{}`.
- [x] **Шаблонизатор:** В тестах `prompty` рендерится шаблон вида:
```yaml
content: |
  {{ if hasTool .allowed "my_tool" }}
  Use my tool!
  {{ end }}

```


при передаче `map[string]any{"allowed": []string{"my_tool"}}`.
- [x] **Кодогенерация:** `prompty-gen` переносит `required_tools` из YAML/JSON в метод `RequiredTools() []string` на per-prompt типе (`DoctorAgentPrompt` и т.д.).
- [x] **Тесты:** Unit-тесты на парсинг (`manifest/manifest_test.go`, `parser/yaml/yaml_test.go`), `hasTool` (`funcmap_test.go`), codegen e2e (`cmd/prompty-gen/main_test.go`).

---

# Интеграция в `kosmify` (Следующий шаг после релиза `prompty`)

Только для контекста (как вы это примените в основном репозитории после обновления либы):

**1. Изменение `clinic_workspace_format.yaml`:**

```yaml
{{ if hasTool .AllowedTools "yield_control" }}
{{ template "intervention" . }}
{{ end }}

```

**2. Инъекция `AllowedTools` в контекст (`instruction_input.go`):**

```go
type StandardInstructionInput struct {
    // ...
    AllowedTools []string
}

```

**3. Fail-Fast валидация в `AgentRunner`:**

```go
// Сравниваем манифест.RequiredTools() с тем, что отдал toolsy Authorizer
if missing := checkMissingTools(prompt.RequiredTools(), authorizedTools); len(missing) > 0 {
    return fmt.Errorf("system mismatch: prompt requires %v, but they are denied", missing)
}

```
~~~~~~~~
