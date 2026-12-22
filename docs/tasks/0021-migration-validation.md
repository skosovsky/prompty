---
id: 0021
title: "Проверка перехода на новые контракты"
status: blocked
priority: low
created: 2026-03-25
---

# Проверка перехода на новые контракты

## Зачем

Исключить дублирование подготовки исполнения.

## Что сделать

Согласовать рендеринг и синхронные контракты адаптеров.

## Критерии готовности

Вспомогательные методы не меняют исходный запрос.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task21.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: Валидация и уточнение архитектурного clear-break рефакторинга `prompty`

## Контекст

Исходная версия ТЗ описывала pre-refactor состояние кода. До выполнения `task21` в репозитории действительно были такие проблемы:

- `ResolveMedia` жил в `prompty.go` и мутировал `PromptExecution` in-place;
- `Format(...)` и `FormatStruct(...)` дублировали тяжелый render pipeline;
- `ProviderAdapter.Translate(ctx, ...)` и `ParseResponse(ctx, ...)` держали лишний `context.Context` в sync mapping-path;
- `ModelConfig map[string]any` был transit-format для шаблонов, manifest parser chain и адаптеров;
- alias `type PromptRegistry = Registry` существовал как legacy compatibility слой;
- для multi-module задачи требовалась приемка через `make test-all` / `make lint-all`, а не только root-local `make test` / `make lint`.

Ниже приведено уточненное ТЗ, привязанное к текущему состоянию кодовой базы.

## Цель

Провести clear-break рефакторинг в рамках мажорного релиза и:

1. убрать мутации из `PromptExecution`-ориентированных helper-методов;
2. сократить дублирование в пайплайне рендеринга;
3. очистить sync adapter contracts от неиспользуемого `context.Context`;
4. заменить `ModelConfig map[string]any` на типизированную DTO-модель;
5. удалить легаси alias `PromptRegistry`.

## Обязательный scope

### Этап 1. Иммутабельный media resolution

**Файлы:**
- `prompty.go`
- `clone.go`
- `chat_template_test.go`
- документация/README, где упоминается `ResolveMedia`

**Проблема:**

`PromptExecution`-ориентированные helper-методы должны соответствовать stateless/immutable модели execution и не создавать data race при fan-out использовании одного и того же execution.

**Требования:**

1. Заменить mutating API на иммутабельный:

   ```go
   func (e *PromptExecution) ResolvedMedia(ctx context.Context, fetcher Fetcher) (*PromptExecution, error)
   ```

2. Сохранить `fetcher Fetcher` в сигнатуре. У ядра нет встроенного дефолтного fetcher, поэтому вариант без `fetcher` в текущей архитектуре невалиден.

3. Реализация должна:
- делать deep copy через существующий `Clone()`;
- записывать скачанные `Data` и `MIMEType` только в копию;
- возвращать новый `*PromptExecution`;
- оставлять исходный execution полностью неизменным.

4. Поведение fail-fast сохранить:
- URL без `Data` разрешается только для `MediaType == "image"`;
- ошибки `fetcher.Fetch(...)` пробрасываются с контекстом URL;
- при реальной необходимости скачивания `fetcher` обязан быть ненулевым; nil fetcher должен завершаться обычной ошибкой, а не panic.

5. Все места в документации и примерах, где сейчас рекомендуется `exec.ResolveMedia(ctx, fetcher)`, должны быть переведены на новый иммутабельный API.

### Этап 2. DRY в рендеринге `ChatPromptTemplate`

**Файлы:**
- `template.go`
- `chat_template_test.go`
- при необходимости benchmark/tests, которые проверяют поведение `Format` / `FormatStruct`

**Проблема:**

`Format(...)` и `FormatStruct(...)` содержат практически одинаковую тяжелую логику:
- merge `PartialVariables`;
- проверку required vars;
- обход `parsedTemplates`;
- работу с `renderPool`;
- сборку `[]ChatMessage`;
- клонирование metadata / response format / model config.

Различаются только источник входных данных (`vars` vs payload struct) и history splice в `FormatStruct`.

**Требования:**

1. Вынести общую логику рендеринга в приватный helper.

2. Helper должен покрывать как минимум:
- обход `parsedTemplates`;
- optional-message skip;
- рендер частей сообщения;
- сборку `ChatMessage`;
- создание результирующего `PromptExecution` с корректным клонированием mutable полей.

3. `Format(...)` и `FormatStruct(...)` должны стать thin facades:
- `Format(...)` отвечает только за map-based merge;
- `FormatStruct(...)` отвечает только за извлечение payload fields и history;
- heavy render path должен жить в одном месте.

4. Нельзя менять текущую семантику:
- `Format(...)` по-прежнему не принимает history;
- `FormatStruct(...)` по-прежнему делает `spliceHistory(...)`;
- `ResponseFormat`, `Metadata`, `Tools`, `ModelOptions` должны оставаться изолированными от мутаций вызывающего кода.

### Этап 3. Очистка sync adapter contracts

**Файлы:**
- `adapter/adapter.go`
- `adapter/client.go`
- `adapter/adapter_test.go`
- все sync adapter implementations и их тесты
- adapter README/doc files

**Проблема:**

Методы `Translate(ctx, ...)` и `ParseResponse(ctx, ...)` принимают `context.Context`, но в текущих sync mapping-path он по факту не нужен:
- OpenAI/Gemini используют `_ = ctx`;
- Anthropic/Ollama прокидывают `ctx` в helper-ы, которые его не используют;
- сетевой I/O уже живет в `Execute(ctx, ...)` / `ExecuteStream(ctx, ...)`.

**Требования:**

1. Изменить интерфейс `ProviderAdapter`:

   ```go
   type ProviderAdapter[Req any, Resp any] interface {
       Translate(exec *prompty.PromptExecution) (Req, error)
       Execute(ctx context.Context, req Req) (Resp, error)
       ParseResponse(raw Resp) (*prompty.Response, error)
   }
   ```

2. Оставить `context.Context` только в I/O-методах:
- `Execute(...)`;
- `ExecuteStream(...)`.

3. Обновить:
- все adapter implementations;
- `adapter/client.go`;
- mock adapters в тестах;
- examples/README/doc comments.

4. ТЗ должно использовать реальные имена методов текущего кода: `Execute` / `ExecuteStream`, а не абстрактные `Invoke` / `Stream`.

### Этап 4. Типизированные model options вместо `map[string]any`

**Файлы:**
- `prompty.go`
- `option.go`
- `manifest/raw.go`
- `manifest/parse.go`
- `parser/yaml/yaml.go`
- `adapter/adapter.go`
- все адаптеры, их тесты и README

**Проблема:**

`ModelConfig map[string]any` используется как transit-format почти во всем пайплайне:
- `PromptExecution.ModelConfig`;
- `ChatPromptTemplate.ModelConfig`;
- `WithConfig(...)`;
- `manifest.RawManifest.ModelConfig`;
- `parser/yaml` normalization;
- `adapter.ExtractModelConfig(...)`;
- provider-specific reads вроде `exec.ModelConfig["model"]`.

Это лишает код типобезопасности и сильно размывает контракт между ядром, манифестами и адаптерами.

**Требования:**

1. Ввести типизированную DTO-структуру для well-known model options. Рекомендуемый минимальный контракт:

   ```go
   type ModelOptions struct {
       Model            string         `json:"model,omitempty" yaml:"model,omitempty"`
       Temperature      *float64       `json:"temperature,omitempty" yaml:"temperature,omitempty"`
       MaxTokens        *int64         `json:"max_tokens,omitempty" yaml:"max_tokens,omitempty"`
       TopP             *float64       `json:"top_p,omitempty" yaml:"top_p,omitempty"`
       Stop             []string       `json:"stop,omitempty" yaml:"stop,omitempty"`
       ProviderSettings map[string]any `json:"provider_settings,omitempty" yaml:"provider_settings,omitempty"`
   }
   ```

2. `Model` должен быть частью DTO. Текущий код уже поддерживает per-execution override через `exec.ModelConfig["model"]`; если не типизировать это поле, реальный breaking change будет сильнее, чем заявлено в ТЗ.

3. Заменить `ModelConfig map[string]any` на новую DTO в:
- `PromptExecution`;
- `ChatPromptTemplate`;
- manifest/raw parser chain;
- template options API.

4. Заменить `WithConfig(...)` на типизированный API вроде `WithModelOptions(...)`.

5. После миграции удалить `adapter.ExtractModelConfig(...)` и все map-based casts для well-known полей.

6. `ProviderSettings map[string]any` допускается оставить как safety hatch для vendor-specific опций, которые не входят в ядро DTO.

### Этап 5. Удаление alias `PromptRegistry`

**Файлы:**
- `prompty.go`
- документация, examples, generator/tests при наличии упоминаний

**Проблема:**

`type PromptRegistry = Registry` — legacy alias для backward compatibility. В мажорном clear break он больше не нужен.

**Требования:**

1. Удалить alias `type PromptRegistry = Registry`.
2. Проверить repo-wide, что публичный API, docs и examples используют только `Registry`.

## Definition of Done

1. В `prompty.go` больше нет mutating `ResolveMedia(...)`; media resolution, `WithHistory(...)`, `AddMessage(...)` и `Normalize()` не меняют исходный `PromptExecution`.
2. `ProviderAdapter.Translate(...)` и `ProviderAdapter.ParseResponse(...)` больше не принимают `context.Context`; `Execute(...)` и `ExecuteStream(...)` сохраняют `ctx`.
3. `PromptExecution.ModelConfig`, `WithConfig(...)`, `manifest.RawManifest.ModelConfig`, `adapter.ExtractModelConfig(...)` удалены или заменены типизированным API.
4. `template.go` не содержит двух почти идентичных render pipelines для `Format(...)` и `FormatStruct(...)`.
5. Alias `PromptRegistry` отсутствует.
6. Тесты покрывают:
- отсутствие мутации исходного execution в media resolution;
- сохранение поведения `Format(...)` / `FormatStruct(...)`;
- новый adapter interface contract;
- manifest parsing и adapter mapping для typed model options, включая маппинг known keys, fallback unknown keys в `ProviderSettings` и приоритет явного `provider_settings`.
7. Приемка для этой задачи:
- `go test ./...` в корневом модуле;
- `make test-all`;
- `make lint-all`.

## Принятые решения

1. `ResolveMedia` удаляется сразу в рамках clear break. Deprecated wrapper не оставляется, чтобы не сохранять mutating API и не маскировать миграцию.

2. Per-execution override модели сохраняется через `ModelOptions.Model`. Это считается частью typed DTO-контракта и поддерживается на execution/template уровне.

3. `WithHistory(...)` и `AddMessage(...)` тоже считаются частью immutable execution contract: они возвращают новый execution и не мутируют receiver.
~~~~~~~~
