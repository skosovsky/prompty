---
id: 0029
title: "Отложенный рендеринг и генерация каталога"
status: blocked
priority: low
created: 2026-05-27
---

# Отложенный рендеринг и генерация каталога

## Зачем

Отложить подстановку данных до исполнения.

## Что сделать

Согласовать рендеринг, композицию и типы каталога.

## Критерии готовности

Поздние значения доступны при материализации.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task29.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# 📄 Техническое задание: Архитектура Prompty v2.0

## 1. Общее описание и цели

**Prompty v2.0** — это строго типизированный Go-движок для управления, рендеринга и композиции LLM-промптов.
Главная парадигма новой версии — **Deferred Rendering (Отложенный рендеринг)** и **Type-Safe Codegen (Типобезопасная кодогенерация)**.

### 1.1 Архитектурные принципы (Clear Break)

* **Zero Legacy:** Полный отказ от обратной совместимости с v1.x. Устаревшие API (прямой `Format` в массив сообщений) удаляются.
* **Separation of Concerns:** Библиотека управляет *текстом и структурой*, клиентское приложение управляет *потоком выполнения (state machine)*.
* **Single Source of Truth:** YAML-манифест является единственным источником истины для структуры промпта, дефолтных значений и конфигурации модели.

---

## 2. Эпик 1: Позднее связывание (Deferred Rendering & Composition)

### 2.1 Концепция `RenderPlan`

Вместо мгновенной генерации массива `[]ChatMessage`, ядро должно возвращать объект `RenderPlan`. План содержит AST промпта и типизированные входные данные, но откладывает финальную сборку (materialization) до момента вызова `Execute()`.

### 2.2 Интерфейсы ядра (Core API)

```go
package prompty

import "context"

// Registry отвечает за загрузку и парсинг манифестов.
type Registry interface {
    // Возвращает непрозрачный план рендеринга.
    Plan(ctx context.Context, promptID string, typedInput any) (*RenderPlan, error)
}

// RenderPlan — отложенная операция сборки промпта.
type RenderPlan struct {
    // Внутренние поля скрыты от потребителя
}

// Методы RenderPlan (Builder Pattern для композиции)
func (p *RenderPlan) WithLateVariables(vars map[string]any) *RenderPlan
func (p *RenderPlan) ReplaceLayer(layerID string, newLayer *RenderPlan) *RenderPlan
func (p *RenderPlan) Execute(ctx context.Context) (*PromptExecution, error)

```

### 2.3 Композиция и слои (Layering)

Для поддержки бесшовной замены частей промпта, базовая структура сообщения расширяется метаданными источника.

```go
type ChatMessage struct {
    Role         Role
    Content      []ContentPart
    LayerID     string // ID манифеста (например, "system/formatting")
    LayerKind    string // "system_layer", "user_anchor" и т.д.
    CacheControl *CachePolicy // Нативная поддержка кэширования
}

```

*Требование:* Метод `Execute()` должен автоматически «схлопывать» (collapse) идущие подряд сообщения с `Role: System` в один текстовый блок, если это поддерживается настройками плана.

---

## 3. Эпик 2: Prompty-Gen 2.0 (Строгая типизация)

Утилита кодогенерации `prompty-gen` полностью переписывается для предоставления типобезопасного диспетчера (Catalog) и отказа от `map[string]any`.

### 3.1 Генерация интерфейса Catalog

Утилита генерирует единый интерфейс реестра для клиентского приложения:

```go
// Генерируется автоматически: gen/prompty_catalog.go
type PromptCatalog interface {
    // Универсальный метод маршрутизации по ID
    RenderByID(ctx context.Context, id string, input any) (*prompty.RenderPlan, error)

    // Типобезопасные методы для каждого манифеста
    RenderSalesAgent(ctx context.Context, input SalesAgentInput) (*prompty.RenderPlan, error)
    RenderSystemEvent(ctx context.Context, input SystemEventInput) (*prompty.RenderPlan, error)
}

```

### 3.2 Отказ от `map[string]any`

Сгенерированный код **не должен** использовать словари для передачи данных в `text/template`.
*Требование:* Использовать нативный `FormatStruct(input any)`, основанный на рефлексии тегов (например, `prompty:"patient_name"`), либо генерировать прямой код форматирования без аллокации `map`.

### 3.3 Манифест-driven дефолты

Если в YAML-манифесте указаны значения по умолчанию, `prompty-gen` обязан внедрить их на этапе инициализации структуры или внутри метода `Render...`. Клиентский код не должен содержать бизнес-логику заполнения пустых строк.

---

## 4. Эпик 3: Структура Манифеста (YAML Spec)

Манифест v2.0 становится строгим контрактом.

### 4.1 Формат файла

```yaml
id: "agents/support"
version: "2.0.0"
layer_kind: "system_layer" # Указание роли манифеста в композиции

# Описание контракта данных
inputs:
  user_name:
    type: string
    default: "Гость"       # prompty-gen использует это значение при пустом вводе
  allowed_tools:
    type: array
    items: { type: string }

# Опции модели (стабильный DTO)
model_options:
  temperature: 0.7
  provider_settings:
    top_k: 1

messages:
  - role: system
    content: |
      Ты ассистент.
      {{ if hasTool .allowed_tools "search" }}
      Используй поиск.
      {{ end }}

```

---

## 5. Эпик 4: Стерильные границы Адаптеров (Smart Adapters)

Пакет `prompty/adapter/*` обязан полностью инкапсулировать провайдер-специфичные проблемы (Polyfills). Структура `PromptExecution` должна оставаться агностической.

### 5.1 Требования к адаптерам (например, `gemini`, `openai`):

1. **ToolChoice:** При наличии в `PromptExecution` флага `ForcedTool: "name"`, адаптер (например, Gemini), не имеющий нативной поддержки `tool_choice`, **сам** подмешивает синтетический `RoleSystem` с инструкцией. Библиотека не пропускает эту логику в клиентский код.
2. **Execution Normalization:** Адаптеры самостоятельно выполняют пред-обработку AST (добавляют пустые `User` якоря для мультимодальности, если API провайдера падает без них).

---

## 6. Требования к документации (README)

Поскольку мажорная версия ломает API, `README.md` в корне библиотеки должен стать полноценным туториалом по новой парадигме.

### 6.1 Разделы для включения в README:

1. **Concept: RenderPlan vs Eager Rendering.** (Объяснение, почему библиотека возвращает план, а не массив сообщений, и как это решает проблему позднего связывания инструментов).
2. **Code Generation:** Инструкция по запуску `prompty-gen` и использованию интерфейса `PromptCatalog`.
3. **Layer Composition:** Пример слияния двух планов (например, системного слоя и пользовательского якоря) через `ReplaceLayer`.
4. **Migration Guide v1 -> v2:** Четкая таблица замен (например, `Format()` -> `Plan().Execute()`, `ToMap()` -> `Direct Struct Binding`).

---

**Критерии приемки (DoD):**

1. Отсутствие зависимости от `map[string]any` в сгенерированном коде.
2. Интерфейс `Registry` возвращает `RenderPlan`.
3. Все 100% тестов библиотеки проходят без использования внешних обёрток.
4. Внутренние адаптеры не экспортируют логику полифиллов наружу (чистый DTO на выходе).
~~~~~~~~
