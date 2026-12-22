---
id: 0034
title: "Контракт выполнения из issue 1"
status: done
priority: low
created: 2026-06-19
---

# Контракт выполнения из issue 1

## Зачем

Сохранить рецепт между запусками.

## Что сделать

Сериализовать рецепт и проверить идентичность манифеста при восстановлении.

## Критерии готовности

Изменённый источник не проходит проверку старого снимка.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит 77eaf51](https://github.com/skosovsky/prompty/commit/77eaf518243e53227bf9de709261f6eaa881ef59).

Прежний путь `.cursor/docs/task34.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: task34 — Закрытие runtime-контракта для issue #1

**Источник:** https://github.com/skosovsky/prompty/issues/1
**Статус:** ready for implementation
**Тип релиза:** `make release-break`

## Контекст

Issue показывает, что вызывающий код вынужден достраивать вокруг `prompty` собственный runtime-контракт: хранить рецепт рендера, поздно подставлять данные, проверять digest, держать ручной dispatch по prompt id, прокидывать capabilities через нетипизированные структуры, проверять tool contract и знать детали оценки токенов.

Часть базовых примитивов в библиотеке уже есть: deferred `RenderPlan`, typed late input, manifest descriptor/checkpoint, required tools, provenance/cache metadata и token estimator. Новая задача не должна дублировать эти изменения. Цель task34 — закрыть недостающую публичную поверхность так, чтобы приложение собирало prompt execution через универсальные контракты библиотеки, а не через ручную оркестрацию вокруг нее.

## Архитектурные границы

- `prompty` остается универсальной библиотекой для prompt runtime и не знает домен вызывающего приложения.
- Нельзя добавлять в публичные контракты сущности, роли, маршруты, статусы или бизнес-термины потребителя.
- Нельзя требовать обратную совместимость. Если старый API мешает чистому контракту, удалить или заменить его через clear break.
- В ТЗ, коде и документации этой задачи не указывать версии и не называть другие библиотеки.
- Не возвращать старый универсальный render-by-id API с входом `any` как основной путь. Dynamic dispatch допустим только там, где типовая безопасность обеспечена сгенерированным кодом или явным decode contract.

## Цель

Сделать first-class runtime recipe/handle и generated typed index, которые позволяют:

1. Сохранить prompt recipe в checkpoint без ручного пересоздания render pipeline.
2. Восстановить recipe, проверить manifest digest и выполнить render на границе вызова модели.
3. Вызывать prompts по generated typed API без ручной карты `id -> mapper -> render method`.
4. Передавать compose capabilities и routing context типизированно, без вложенных `map[string]any` в прикладном коде.
5. Проверять required tool contract внутри `prompty` перед materialization или сразу при materialization.
6. Получать provider/runtime descriptor и token estimator через универсальный adapter contract.

## Требования к core API

### 1. Runtime recipe / handle

Добавить сериализуемый runtime handle поверх существующих `ManifestDescriptor` и `RenderPlan`.

Ожидаемый контракт:

```go
type PromptRecipe[TInput any, TLate any] struct {
    Descriptor prompty.ManifestDescriptor
    Input      TInput
    LateInput  *TLate
}
```

Минимальные операции:

- `BindLate(late TLate) (PromptRecipe[TInput, TLate], error)` — возвращает копию recipe с late input.
- `Verify(ctx, verifier) error` — проверяет descriptor перед render.
- `Plan(ctx, registry) (*prompty.RenderPlan, error)` — строит plan из сохраненного input.
- `Execute(ctx, registry) (*prompty.PromptExecution, error)` — делает verify, plan, late bind и materialization.

Если prompt не имеет late input, generated recipe не должен требовать фиктивный late type от потребителя.

### 2. Checkpoint DTO

Добавить JSON-safe DTO для сохранения recipe в checkpoint:

- descriptor;
- typed early input;
- typed late input, если он уже связан;
- флаг состояния late binding;
- опциональные runtime options, которые относятся к prompt contract, а не к домену приложения.

DTO должен быть plain data. Он не должен содержать `RenderPlan`, template AST, registry, adapter, функции, context или runtime-ссылки.

### 3. Contract-aware materialization

Добавить execution path, который валидирует required tool contract до возврата `PromptExecution`.

Ожидаемый универсальный интерфейс:

```go
type ToolContract interface {
    HasTool(name string) bool
}
```

Поддержать один из вариантов API:

- `RenderPlan.ExecuteWithContract(ctx, contract)`;
- или `PromptRecipe.ExecuteWithContract(ctx, registry, contract)`;
- или `prompty.ValidateExecutionContract(exec, contract)` как обязательный preflight helper, если execute path не меняется.

Критично: проверка должна жить в `prompty` и принимать минимальный интерфейс, а не конкретный registry/implementation из соседнего слоя.

## Требования к codegen

### 1. Generated recipe types

Для каждого prompt генератор должен создавать typed recipe API:

```go
func (p *SomePrompt) NewRecipe(ctx context.Context, input SomeInput) (SomeRecipe, error)
func (r SomeRecipe) BindLate(input SomeLateInput) (SomeRecipe, error)
func (r SomeRecipe) Execute(ctx context.Context, registry prompty.Registry) (*prompty.PromptExecution, error)
func (r SomeRecipe) Descriptor() prompty.ManifestDescriptor
```

Если prompt не имеет late input, метод `BindLate` не генерируется.

Generated recipe должен переиспользовать текущие правила binding/validation. Нельзя создавать второй ручной mapper с другими правилами.

### 2. Generated typed index

Генератор должен создавать index по известным prompt id:

```go
type PromptIndex struct {
    registry prompty.Registry
}

func (i PromptIndex) Lookup(id PromptID) (PromptEntry, bool)
```

`PromptEntry` должен давать metadata, required tools и descriptor. Он не должен заставлять приложение хранить собственную карту id к render-функциям.

Если нужен render из serialized payload, генератор должен предоставить explicit decode path per prompt id, где все type assertions остаются внутри generated package и покрыты тестами. Прикладной код не должен писать `switch id` с ручным mapping и не должен приводить payload к prompt-specific структурам через `any`.

### 3. Typed compose context

Заменить публичный сценарий с ручным `PlanInputWithCapabilities(map[string]any)` на typed compose context.

Допустимый контракт:

```go
type ComposeContext interface {
    ComposeValues() prompty.ComposeValues
}
```

Генератор должен создавать структуру capabilities/routing context из manifest conditions и давать метод:

```go
func (p *SomePrompt) WithComposeContext(input SomeInput, ctx SomeComposeContext) (SomeInput, error)
```

Итог: потребитель передает typed struct, а не nested map. Внутренний map, если он нужен template/condition engine, остается implementation detail внутри `prompty` или generated package.

### 4. Routing context as data, not prompt text

Если prompt принимает routing/context metadata, это должно быть объявлено в manifest contract и generated input/compose context.

Acceptance:

- нельзя требовать от приложения дописывать routing metadata строкой в prompt text;
- prompt templates читают context через typed input/context fields;
- отсутствие routing context валидируется или получает явный default по manifest contract.

## Требования к adapter/runtime descriptor

Добавить универсальный descriptor для adapter runtime:

```go
type RuntimeDescriptor struct {
    Name         string
    Capabilities []string
}
```

Adapter wrapper должен уметь вернуть:

- runtime descriptor;
- token estimator, если он поддержан;
- явную ошибку, если estimator недоступен.

Прикладной код не должен знать provider-specific token ratio, model family или внутренние эвристики adapter.

## Acceptance Criteria

- [ ] Можно создать typed recipe для prompt, сохранить его DTO, восстановить и выполнить без ручной пересборки render pipeline в приложении.
- [ ] Descriptor проверяется перед materialization; при digest mismatch возвращается явная ошибка.
- [ ] Для prompt с late input generated API создает late DTO и `BindLate`; для prompt без late input лишний метод не генерируется.
- [ ] Generated index позволяет получить prompt metadata, required tools и descriptor по prompt id без ручной карты в приложении.
- [ ] В прикладном коде больше не нужен manual `id -> mapper -> render` registry.
- [ ] Required tools проверяются через универсальный `ToolContract` внутри `prompty`.
- [ ] Compose capabilities/routing context передаются через typed struct или generated helper, а не через nested `map[string]any` в приложении.
- [ ] Routing metadata не добавляется в prompt text строковой конкатенацией.
- [ ] Token estimation и runtime descriptor доступны через adapter/runtime contract; вызывающий код не хранит provider-specific эвристики.
- [ ] Тесты написаны в AAA-стиле.
- [ ] Все существующие legacy shortcuts, которые конфликтуют с новым контрактом, удалены или явно помечены как internal-only.

## Тесты

- Unit tests для `PromptRecipe`: bind late, verify descriptor, execute, digest mismatch.
- Codegen golden tests для prompt с late input и без late input.
- Codegen tests для generated index и отсутствия ручного render map в generated consumer surface.
- Contract tests для `ToolContract`: missing tool, all tools present, empty required tools.
- Typed compose context tests: context on/off, unknown condition key, nil/default context.
- Adapter/runtime descriptor tests: descriptor present, estimator present, estimator missing returns explicit error.

## Release

Основной путь релиза для этой задачи: `make release-break`, потому что меняется public runtime/codegen contract и потребители должны переписать интеграцию.

`make release-patch` допустим только если реализация ограничится полностью additive helpers без удаления или замены публичного поведения. Для полного закрытия issue это не ожидается.

## Closeout для GitHub issue

После реализации закрыть issue #1.

В комментарии при закрытии указать:

- созданный/реализованный task: `.cursor/docs/task34.md`;
- что потребителям теперь нужно заменить ручное хранение prompt recipe на generated `PromptRecipe`;
- что ручной dispatch по prompt id нужно заменить на generated typed index;
- что compose capabilities и routing context нужно передавать через typed generated context;
- что required tools нужно проверять через `prompty` contract preflight;
- что token budget/runtime metadata нужно брать через adapter/runtime descriptor, а не через собственные эвристики.
~~~~~~~~
