---
id: 0035
title: "Привязка данных во время выполнения"
status: done
priority: low
created: 2026-06-22
---

# Привязка данных во время выполнения

## Зачем

Связать поздние значения с допущенными инструментами.

## Что сделать

Проверить overlay, имена, схемы и область инструментов.

## Критерии готовности

Контрольная точка не содержит функций или указателей на окружение.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит b7e28af](https://github.com/skosovsky/prompty/commit/b7e28aff2d711318e41bc3ca244dc7cbbc772ce1).

Прежний путь `.cursor/docs/task35.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: task35 — Runtime binding и execution contract для issue #2

**Источник:** https://github.com/skosovsky/prompty/issues/2
**Статус:** ready for implementation
**Тип релиза:** `make release-break`

## Контекст

Issue показывает пять мест, где вызывающий код вынужден компенсировать недостающие runtime-контракты `prompty`: поздно мутировать recipe перед выполнением, сводить tool contract к проверке имени, получать JSON Schema через фиктивный prompt, дублировать wire DTO через loose maps и использовать fake invoker для render-only сценариев.

`prompty` должна закрыть эти сценарии универсальными публичными контрактами. Библиотека не должна знать домен вызывающего приложения, имена соседних библиотек, бизнес-сущности или конкретный orchestration layer. Обратную совместимость сохранять не нужно: если старый API мешает чистому контракту, допустим clear break.

## Цель

Добавить first-class runtime binding и execution contract, чтобы вызывающий код мог:

1. Сохранять durable recipe checkpoint без runtime-ссылок, функций и template AST.
2. Поздно привязывать overlay fields и runtime tool scope через один проверяемый путь.
3. Валидировать tool manifest contract по имени, schema, capabilities и required/allowed constraints.
4. Получать structured output schema из recipe contract без фиктивного рендера.
5. Сериализовать и восстанавливать `PromptExecution` через стабильный wire contract.
6. Получать render-only результат без имитации model invocation.

## Требования к API

### 1. Runtime checkpoint и overlay

Добавить публичные plain-data контракты:

```go
type RuntimeRecipeCheckpoint struct {
    Descriptor ManifestDescriptor
    Input      JSONDocument
    LateInput  JSONDocument
    State      RuntimeRecipeState
}

type RuntimeOverlay struct {
    LateInput JSONDocument
    Values    ComposeValues
}

type ToolScope struct {
    Required []ToolRequirement
    Allowed  []ToolManifest
}
```

Checkpoint должен быть JSON-safe и не должен содержать `RenderPlan`, registry, adapter, invoker, функции, context или runtime-ссылки.

Добавить один публичный path:

```go
func BindRuntime(ctx context.Context, checkpoint RuntimeRecipeCheckpoint, overlay RuntimeOverlay, scope ToolScope) (*RenderPlan, error)
```

Допустим другой нейминг, если он лучше ложится в текущую архитектуру, но контракт должен сохранять смысл: descriptor validation, late-field validation, tool-scope validation и fail-closed behavior выполняются внутри `prompty`.

### 2. Typed tool manifest contract

Заменить публичный name-only сценарий более сильным контрактом:

```go
type ToolManifestContract interface {
    ToolManifest(name string) (ToolManifest, bool)
}

type ToolManifest struct {
    Name         string
    Description  string
    Parameters   JSONDocument
    Capabilities []string
}
```

Валидация должна проверять:

- отсутствующие required tools;
- tool name mismatch;
- schema mismatch;
- отсутствующие required capabilities;
- tool вне allowed scope.

Ошибки должны быть audit-friendly: указывать prompt descriptor, tool name и конкретную причину mismatch.

### 3. Structured output schema contract

Добавить API для получения output schema без fake prompt execution:

```go
type StructuredOutputContract interface {
    ResponseFormat() (ResponseFormat, error)
    JSONSchema() (JSONDocument, error)
}
```

Generated recipe должен уметь экспортировать schema для output DTO напрямую. Если output schema недоступна, возвращать явную typed error, а не пустую map или best-effort result.

### 4. Prompt execution wire contract

Добавить стабильный wire DTO и helpers:

```go
type PromptExecutionWire struct {
    Messages       []MessageWire
    Tools          []ToolWire
    ResponseFormat *ResponseFormatWire
    Provider       JSONDocument
}

func MarshalExecution(exec *PromptExecution) (PromptExecutionWire, error)
func UnmarshalExecution(wire PromptExecutionWire) (*PromptExecution, error)
```

Wire contract должен использовать typed content-part union и `JSONDocument` для schema/provider payloads. Вызывающий код не должен дублировать структуры execution JSON и не должен хранить tool parameters/schema как loose `map[string]any`.

### 5. Render-only API

Добавить first-class render-only path:

```go
func (p *RenderPlan) RenderText(ctx context.Context) (string, error)
func (e *PromptExecution) Text(strict bool) (string, error)
```

API должен позволять получить уже отрендеренный текст без fake invoker и без pretend model response. В strict mode возвращать ошибку при non-text parts, нескольких сообщениях там, где ожидается одно, или пустом результате.

## Acceptance Criteria

- [ ] Runtime checkpoint сериализуется в JSON и восстанавливается без runtime-ссылок, registry, adapter, функций или template AST.
- [ ] `BindRuntime` или эквивалентный API применяет overlay и tool scope через один fail-closed path.
- [ ] Descriptor/digest mismatch возвращает явную ошибку до materialization.
- [ ] Late input валидируется до выполнения; отсутствующие required late fields дают typed error.
- [ ] Tool contract валидирует required/allowed tools, schema и capabilities внутри `prompty`.
- [ ] Tool mismatch error содержит descriptor, tool name и причину mismatch.
- [ ] Generated recipe экспортирует response format и JSON Schema напрямую, без fake prompt/template execution.
- [ ] `MarshalExecution` и `UnmarshalExecution` покрывают messages, content parts, tools, response format и provider payloads.
- [ ] Wire DTO использует `JSONDocument`, а не публичные loose `map[string]any`.
- [ ] Render-only API возвращает текст без invoker/model path и имеет strict/non-strict behavior.
- [ ] Старые публичные shortcuts, которые конфликтуют с новым контрактом, удалены или переведены в internal-only.
- [ ] Тесты написаны в AAA-стиле.

## Тесты

- Unit tests для runtime checkpoint: marshal/unmarshal, missing descriptor, digest mismatch, valid overlay, invalid late input.
- Unit tests для tool manifest contract: missing required tool, disallowed tool, schema mismatch, missing capability, valid scope.
- Codegen tests для structured output schema export из generated recipe.
- Wire contract tests: round trip для text parts, tool definitions, response format, provider payload и invalid union.
- Render-only tests: plain text success, strict failure на non-text part, strict failure на ambiguous messages, non-strict join behavior.

## Release

Основной путь релиза для этой задачи: `make release-break`, потому что меняется публичный runtime/execution contract и потребители должны переписать интеграцию.

`make release-patch` допустим только если реализация ограничится полностью additive helpers без удаления или замены публичного поведения. Для полного закрытия issue это не ожидается.

## Closeout для GitHub issue

После реализации закрыть issue #2.

В комментарии при закрытии указать:

- созданный/реализованный task: `.cursor/docs/task35.md`;
- что потребителям теперь нужно сохранять runtime recipe через `RuntimeRecipeCheckpoint`;
- что late overlay и tool scope нужно привязывать через новый runtime binding API;
- что name-only tool predicates нужно заменить на typed tool manifest contract;
- что output schema нужно получать из generated structured output contract;
- что execution JSON нужно сериализовать через `MarshalExecution` / `UnmarshalExecution`;
- что render-only сценарии нужно перевести на `RenderText` или `PromptExecution.Text`.
~~~~~~~~
