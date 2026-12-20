# prompty-gen

prompty-gen — генератор Go-кода для prompty-манифестов. Генерирует typed contracts, recipe/checkpoint API и index по prompt id. **Вызов модели остается ответственностью runtime: generated recipe материализует `prompty.PromptExecution`, а дальше вы передаете его в invoker, middleware или streaming path.**

## Философия

- **SRP:** генератор = typed prompt contract + recipe/checkpoint/index; runtime = registry + invoker.
- Генератор не внедряет LLM-клиент и не генерирует provider call — только typed API для создания и восстановления prompt execution.

Генерация опциональна: прямые caller-owned types и checked execution работают без
каталога. Typed/NoLate варианты сохраняют статические контракты Go; повторение в
выходном коде обслуживается общими emitters, а shared core admission отвечает за
валидацию materialization. Генератор не добавляет reflection fallback или общий
agent runtime ради сокращения файла. Размер текущего fixture и публичной поверхности
зафиксирован в [измерениях task45](../../docs/task45-performance.md).
- Исполнение промптов: `recipe, _ := catalog.NewXxxRecipe(ctx, input)` → `exec, _ := recipe.ExecuteWithContract(ctx, registry, contract)` → `invoker.Execute(ctx, exec)`.

## Установка

```bash
go install github.com/skosovsky/prompty/cmd/prompty-gen@latest
```

Или сборка из репозитория:

```bash
cd cmd/prompty-gen && go build -o prompty-gen .
```

## Конфигурация

Создайте файл `prompty.yaml` в корне проекта:

```yaml
version: "1"

packages:
  - name: prompts
    path: ./internal/prompts
    queries:
      - "prompts/*.yaml"
      - "prompts/*.json"
    package: prompts
    mode: types  # consts | types (по умолчанию types)
```

### Параметры пакета

| Параметр  | Описание                                                                      |
| --------- | ----------------------------------------------------------------------------- |
| `name`    | Имя пакета (используется если не задан `package`)                             |
| `path`    | Директория для сгенерированных `*_gen.go` файлов                              |
| `queries` | Glob-паттерны или пути к директориям с манифестами (`.yaml`, `.yml`, `.json`) |
| `package` | Имя Go-пакета в сгенерированном коде (по умолчанию = `name`)                  |
| `mode`    | `consts` или `types` (по умолчанию `types`). См. ниже.                        |

### Режимы

| Режим      | Описание                                                                                                                                                     |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| **consts** | Только `PromptID` const и `AllPromptIDs()`. Манифесты должны использовать формат `messages` + `inputs`. Вывод: `<package>_consts_gen.go`.                     |
| **types**  | Полная модель: shared-файл (`PromptCatalog`, `NewPromptCatalog`, `validate`, `PromptIndex`) + per-manifest файлы (Input/Output, typed compose context при `condition.match`, recipe/checkpoint API, RequiredTools/ID). |

**Примечание:** Режимы `lite` и `full` удалены.

## Использование

```bash
# Генерация (конфиг prompty.yaml в текущей директории)
prompty-gen generate

# Указать путь к конфигу
prompty-gen -config path/to/prompty.yaml generate

# Список найденных манифестов
prompty-gen list
```

## Что генерируется

### consts mode

Один файл `<package>_consts_gen.go`:

- `type PromptID string`
- `const ( SupportAgent PromptID = "support_agent" ... )`
- `func AllPromptIDs() []PromptID`

### types mode

- **Shared** `<package>_shared_gen.go`: `type PromptID`, `type Recipe` с `CheckpointJSON()`, `ResponseFormat()` и `JSONSchema()`, `type PromptCatalog` (интерфейс), `PromptIndex` с static `Lookup(id)` entry metadata/required tools/descriptor, `NewRecipeFromJSON`, `DecodeRecipeCheckpoint`, `func NewPromptCatalog(r prompty.PromptCatalogRegistry) PromptCatalog`, `func AllPromptIDs() []PromptID`.
- **Per-manifest** `<id>_gen.go`: `const Xxx PromptID`, типы Input/Output, `type XxxPrompt struct`, typed `XxxRecipe`, `NewXxxRecipeFromCheckpoint`, `RequiredTools()`, `ID()`. Для prompt без compose conditions генерируется `NewRecipe`; для prompt с `condition.match` генерируются `XxxComposeContext`, `XxxRecipePayload` и `NewRecipeWithComposeContext`.

`NewRecipe` / `NewRecipeWithComposeContext` выполняют: defaults → validate input → fail-fast bind check → `registry.RecommendManifestDescriptor(ctx, id)` → typed recipe. `Checkpoint()` возвращает JSON-safe DTO, `CheckpointJSON()` сериализует DTO для generic `Recipe`, `NewXxxRecipeFromCheckpoint` повторно применяет defaults/validation/bind checks и восстанавливает typed recipe без ручного switch. `RequiredTools()` и `PromptIndex.Lookup(id)` возвращают generated literals без registry IO.

## Mapping JSON Schema → Go

- `object` с `properties` → именованный struct.
- `object` без `properties` требует `additionalProperties: { type: T }` (примитив или array) → `map[string]T`.
- `object` без `properties` и без typed `additionalProperties`, свойства без `type`, `oneOf`/`anyOf` union → ошибка codegen (strict, fail-closed).
- `additionalProperties: { type: string }` → `map[string]string`.
- Optional → `*T` для скаляров и object-with-properties; `T` (nil-check) для array/object-without-properties.
- Массивы структур: validate-тег `dive` для вложенной валидации.
- `minItems` / `maxItems` → validate `min` / `max` для длины среза.

### Семантика полей

- **required bool:** генерируется как `*bool` + `validate:"required"`. Presence проверяется через non-nil: `nil` = отсутствует (ошибка), `false` и `true` = валидны.
- **default:** применяется для optional pointer-полей в сгенерированном `NewRecipe(...)` до валидации и checkpoint creation.
- Supported defaults: `string`, `integer`, `number`, `boolean` (optional поля).
- Defaults для неподдерживаемых типов (например `array`, вложенный `object`) приводят к fail-fast ошибке генерации.
- `minItems` / `maxItems` → validate-теги `min` / `max` для длины массива.

### Template binding (`prompt` vs `json`)

- Генератор всегда эмитит `prompt:"<field>"` для полей, участвующих в шаблонизации (ключи `.Input` в манифесте).
- Теги `json` (включая `omitempty`) нужны только для transport/API; на рендеринг шаблона они **не влияют**.
- `NewRecipe*` с непустым input schema: `prompty.PlanInputFrom(input)` используется как fail-fast bind check; nil-указатели и пустые слайсы сохраняют ключи в `.Input` при execution.
- Пустой manifest input (без `properties` / без payload): generated recipe не вызывает `PlanInputFrom`.

## Tutorial: recipe + checkpoint + execute

```go
reg, _ := fileregistry.New("./prompts", fileregistry.WithParser(yaml.New()))
catalog := NewPromptCatalog(reg)
var invoker prompty.SyncInvoker // e.g. adapter.NewClient(openaiAdapter)

// 1. Typed recipe промпта
recipe, err := catalog.NewSupportAgentRecipe(ctx, SupportAgentInput{
	UserQuery: "Where is my order?",
})
if err != nil {
	return err
}

checkpoint, err := recipe.Checkpoint()
if err != nil {
	return err
}
restored, err := NewSupportAgentRecipeFromCheckpoint(checkpoint)
if err != nil {
	return err
}
contract := prompty.ToolManifestContractFunc(func(name string) (prompty.ToolManifest, bool) {
	return runtimeToolManifest(name)
})
exec, err := restored.ExecuteWithContract(ctx, reg, contract)
if err != nil {
	return err
}

// 2. Для запроса с инструментами сохраните ответ целиком.
resp, err := invoker.Execute(ctx, exec)
if err != nil {
    return err
}
if err := prompty.ValidateResponseMetadata(resp); err != nil {
    return err
}
// Выберите обработчик по resp.Outcome. Для обычного текста без
// инструментов вызывайте prompty.ExecuteAsText(ctx, invoker, exec).
```

### Full flow checklist

1. Генерация: `prompty-gen generate` -> `PromptCatalog` + typed recipes + `PromptIndex`.
2. Runtime handle: `catalog.NewXxxRecipe(...)`, `catalog.NewXxxRecipeWithComposeContext(...)` или `PromptIndex.NewRecipeFromJSON(...)` -> generated `Recipe`.
3. JSON decode: обычные prompts принимают JSON input; prompts с `condition.match` принимают generated `XxxRecipePayload{Input, Compose}` и требуют непустой `Compose`; unknown JSON fields отклоняются.
4. Checkpoint: `recipe.Checkpoint()` -> JSON DTO + error; restore через `NewXxxRecipeFromCheckpoint(...)` или `PromptIndex.DecodeRecipeCheckpoint(...)`.
5. Композиция: декларативные `imports`/`layers` в манифесте; runtime `condition.match` — через generated `XxxComposeContext`.
6. Late input: `recipe.BindLate(XxxLateInput{...})` для манифестов с late-полями.
7. Required tools: `recipe.ExecuteWithContract(ctx, reg, contract)` для preflight, когда runtime должен проверить tool manifests, schemas и capabilities.
8. Выполнение без required-tool preflight: `recipe.Execute(ctx, reg)` -> `*prompty.PromptExecution`; основной runtime path должен использовать `ExecuteWithContract`.
9. Вызов модели: `invoker.Execute(ctx, exec)`.

Для static metadata/descriptor lookup по всем ID:

```go
index := NewPromptIndex(nil)
for _, id := range AllPromptIDs() {
	entry, ok := index.Lookup(id)
	if !ok {
		continue
	}
	_ = entry.Metadata()
	_ = entry.RequiredTools()
	_ = entry.Descriptor()
}
```

### Static metadata and composition

Метаданные без registry IO:

```go
entry, ok := catalog.Index().Lookup(prompts.SupportAgent)
if !ok {
	return errUnknownPrompt
}
metadata := entry.Metadata()
tools := entry.RequiredTools()
descriptor := entry.Descriptor()
```

Композиция слоёв — в YAML/JSON манифесте (`imports`, `layers`, `import_ref`). Runtime values для `condition.match` передавайте через generated typed compose context:

```go
recipe, _ := catalog.NewMainAgentRecipeWithComposeContext(
	ctx,
	MainAgentInput{Query: "hi"},
	NewMainAgentComposeContext(true),
)
exec, _ := recipe.ExecuteWithContract(ctx, reg, contract)
resp, err := invoker.Execute(ctx, exec)
```

## Интеграция в Makefile / Git Sync проекта-потребителя

```makefile
.PHONY: generate
generate:
	go run ./cmd/prompty-gen -config prompty.yaml generate

.PHONY: gen-check
gen-check: generate
	git diff --exit-code  # fail CI если сгенерированный код не закоммичен
```

В CI проекта-потребителя вызывайте `make gen-check` перед сборкой. В репозитории prompty используйте `make test-e2e`: тест регенерирует fixtures во временной директории, сравнивает содержимое и набор файлов с сохранённым `testdata/gen_out`, затем запускает тесты generated consumer. Расхождение завершает проверку с ошибкой; рабочая директория не меняется.

## Интеграция в CI

```yaml
# .github/workflows/ci.yml
- run: go install github.com/skosovsky/prompty/cmd/prompty-gen@latest
- run: prompty-gen generate
- run: git diff --exit-code  # проверка, что сгенерированный код закоммичен
```

## Обновление golden-файлов

При изменении генератора обновите эталонные файлы в `testdata/`:

```bash
cd cmd/prompty-gen/gen && go test -run TestGenerate_GoldenCompare -args -- -golden=../testdata
```

Golden files in `cmd/prompty-gen/testdata/`:

- `shared_gen.go.golden`
- `support_agent_gen.go.golden`
- `consts_gen.go.golden`
- `no_vars_gen.go.golden`
- `late_binding_agent_gen.go.golden`
- `late_required_agent_gen.go.golden`
- `composed_main_gen.go.golden`
- `composed_child_gen.go.golden`
- `composed_conditional_main_gen.go.golden`

Without `-golden`, `TestGenerate_GoldenCompare` verifies generated output against these files.

DTO validation follows the [schema data contract](../../docs/schema-data-contract.md). Generated `ValidateSchema()` enforces the source schema; caller domain `Validate()` is independent. Regenerate existing DTOs for the breaking presence and numeric-data contract.

## Output ownership and failed generation

Generation prepares all configured packages in staging before publishing any file.
Output filenames (including the shared file) and generated package declarations
must be unique. Normalized source names such as `my-prompt.yaml` and
`my_prompt.yaml` fail with both sources identified. Generated helper/type/constant
and method collisions also fail; a failed preflight leaves consumer output intact.
Config version is `1` (the default when omitted), and the config contains exactly
one YAML document with nonempty package names, paths and source queries. A query set matching no manifests fails before output mutation; remove a retired output package explicitly rather than silently sweeping its directory.

Each output directory contains `.prompty-gen-files.json`, a deterministic map of
owned filenames to SHA-256 byte digests. Keep this inventory with generated files.
Regeneration replaces or removes only inventoried files; consumer edits to an
owned file fail instead of being overwritten. A source deletion or mode switch
removes its former owned outputs. Other consumer files are retained. Before the
first inventory exists, requested output paths bearing the exact
`Code generated by prompty-gen. DO NOT EDIT.` header are adopted; other files are
never adopted or swept. Legacy stale files outside those requested paths need
explicit removal by their owner.

File replacement uses atomic rename. An IO failure during publication attempts to
restore every affected package's preflight bytes and reports rollback errors.
This does not promise a filesystem transaction across multiple files or crash
recovery after process termination. Run one generator per output directory and
keep consumer files unchanged during generation.

## Custom source bundle

В `types` режиме один optional input `packages[].source_bundle` задаёт тот же
source bundle, который runtime передаёт в `manifest.CaptureSources`:

```yaml
packages:
  - name: core_prompts
    path: ./internal/core_prompts
    queries: [".prompts_cache/prompts/*.yaml"]
    source_bundle:
      root: ./.prompts_cache
      partials: templates/*.tmpl
      resolution:
        partials: templates/*.tmpl
        partial_resolution: root.v1
```

Относительный `root` вычисляется от директории config. Glob `partials` использует
`fs.Glob`; ключи partials — slash paths относительно root (`templates/base.tmpl`).
Absolute paths, parent traversal и symlinks за пределы root запрещены.
Ошибки glob/read останавливают генерацию пакета до записи generated files;
ноль совпадений означает пустой набор, как в runtime. `resolution` копируется
без добавления пустых полей: пример соответствует
`manifest.SourceResolutionConfig("", "templates/*.tmpl", "root.v1", "", "")`.
Без `source_bundle` сохраняются прежние nil partials/config и descriptors.
В `consts` режиме `source_bundle` отклоняется, поскольку descriptors не генерируются.

Manifest inventory, partial bytes и resolution захватываются один раз на пакет.
Все descriptors используют существующий `CaptureSources` и его digest verification.
Источник должен быть **immutable checkout** на протяжении захвата: несколько чтений
live filesystem сами по себе не атомарны. Git/Postgres revision и locking обеспечивает
приложение. Генератор не принимает готовые digest и не отключает проверку целостности.
Потребитель может использовать generated descriptor напрямую, без нормализации
source descriptors и без удаления unreachable Go AST.

### Model selection after generation

Recipes preserve the manifest's explicit `model_options.model`. Generation
does not choose a provider model. If the manifest omits it, set WithModel
on the application adapter or provide the execution ID before dispatch.
Regenerate and test service and batch paths with their own profiles.
See [model migration](../../docs/migration.md#explicit-model-selection).
