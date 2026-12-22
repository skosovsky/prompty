---
id: 0058
title: "Связь CLI генератора с ядром"
status: blocked
priority: low
created: 2026-03-16
---

# Связь CLI генератора с ядром

## Зачем

Встроить генератор в рабочий процесс.

## Что сделать

Согласовать CLI с типами ядра.

## Критерии готовности

Сгенерированный пример использует публичный интерфейс.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/plans/prompty-gen-cli-and-core-integration_b829cf68.plan.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
---
name: prompty-gen-cli-and-core-integration
overview: Спроектировать и реализовать prompty-gen — изолированную CLI-утилиту для генерации строго типизированных Go-фасадов поверх prompty-манифестов с JSON Schema, с поддержкой validator-тегов и reflection-free Execute.
todos:
  - id: audit-core
    content: Проанализировать текущее ядро prompty (RawManifest, SchemaDefinition, парсеры) на готовность к prompty-gen
    status: completed
  - id: design-config
    content: Спроектировать формат и структуру prompty.yaml для конфигурации генератора
    status: completed
  - id: cmd-module
    content: Создать изолированный модуль cmd/prompty-gen с CLI и зависимостями для кодогенерации
    status: completed
  - id: schema-mapper
    content: Реализовать маппер JSON Schema → Go-типы с тегами json/prompt/validate
    status: completed
  - id: facade-generator
    content: Реализовать генератор фасадов (Input/Output структуры, Agent, Execute, functional options) на основе PromptSpec
    status: completed
  - id: tests-docs
    content: Добавить интеграционные тесты prompty-gen и документацию по использованию
    status: completed
isProject: false
---

## Общая стратегия

- **Шаг 1. Аудит ядра prompty v2.0**: подтвердить, что контракт `RawManifest` уже перешел на `InputSchema`/`ResponseFormat` и что парсеры YAML/JSON (`manifest.ParseFile`, `parser/yaml`, `manifest.JSONParser`) дают корректный `SchemaDefinition`.
- **Шаг 2. Требования к реестрам**: убедиться, что `prompty.Registry`-реализации (`embedregistry`, `fileregistry`, `remoteregistry`) кэшируют `*ChatPromptTemplate` с TTL и имеют API, подходящее для частых вызовов `GetTemplate` из фасадов.
- **Шаг 3. Архитектура и модульность prompty-gen**: создать отдельный модуль `cmd/prompty-gen` с собственным `go.mod`, минимальными зависимостями (например, `jennifer` для генерации кода, при необходимости — библиотека для JSON Schema→Go, либо собственный маппер).
- **Шаг 4. Формат конфигурации prompty-gen**: спроектировать `prompty.yaml` (по аналогии с `sqlc`), поддерживающий несколько пакетов, glob-паттерны манифестов, параметры генерации (имя пакета, выходная директория, настройки ретраев и валидации).
- **Шаг 5. Пайплайн CLI**: реализовать в `main.go` prompty-gen последовательность: чтение `prompty.yaml` → поиск манифестов по globs → для каждого манифеста вызов `manifest.ParseFile` → построение внутренней описательной модели (input/output схемы, tools, slug) → генерация `_gen.go`.
- **Шаг 6. Маппинг JSON Schema → Go-типы**: реализовать маппер JSON Schema (из `SchemaDefinition.Schema`) в Go-структуры (основные типы, вложенные объекты, массивы, optional через указатели), с поддержкой тегов `json`, `prompt` и `validate` (для `go-playground/validator/v10`), **строго избегая анонимных вложенных структур**: каждый вложенный `object` разворачивается в именованный Go-тип по стратегии `RootName + Path`, например `SupportAgentPatient`, `SupportAgentPatientAddress`. Для генерации кода использовать `github.com/dave/jennifer/jen`, а не `text/template`, чтобы безопасно управлять импортами и именами.
- **Шаг 7. Генерация фасадов (facades)**: для каждого манифеста генерировать:
  - `Input` и `Output` структуры.
  - фасадную структуру (`SupportAgent` и т.п.) с полями `client`, `registry`, `slug`, `maxRetries`.
  - functional options (`WithRetries`, `WithClient`, возможно `WithRegistry` или дополнительные настройки).
  - метод `Execute(ctx, input)` с reflection-free путём (`Format` + `map[string]any`) и вызовом `ExecuteWithStructuredOutput`.
- **Шаг 8. Валидация через validator/v10**: интегрировать (опционально) вызов `validator.Validate.Struct` в `Execute` фасада, основываясь на тегах, с возвратом осмысленной ошибки до рендеринга и запроса к LLM.
- **Шаг 9. Обработка response_format**: если `ResponseFormat` задана как JSON Schema — генерировать `Output` структуру по ней; если отсутствует — поддерживать fallback (например, `map[string]any` или отключить структурированный вывод).
- **Шаг 10. Поддержка YAML и JSON манифестов**: не парсить форматы в prompty-gen напрямую; полагаться на `manifest.ParseFile`, чтобы гибридный формат (YAML/JSON) поддерживался автоматически.
- **Шаг 11. Интеграционные тесты генератора**: добавить golden-тесты для prompty-gen (минимальный набор манифестов и ожидаемых `_gen.go` файлов), а также smoke-тест, который собирает небольшой пример, использующий сгенерированный фасад.
- **Шаг 12. Документация**: описать prompty-gen в отдельном README (или в `.cursor/docs/task14.md` дополнительно) — как настраивать `prompty.yaml`, как интегрировать в CI, как использовать в kosmify/клиентских сервисах.

## Детализация по шагам

- **1. Аудит ядра и схем**
  - Проверить `prompty.SchemaDefinition` и места, где оно используется (`template.go`, `option.go`, `RawManifest`), чтобы понимать, какие именно поля JSON Schema доступны генератору.
  - Убедиться, что старый блок `variables` действительно удалён, а примеры/тестовые манифесты приведены к `input_schema`/`response_format`.
- **2. Реестры и Smart Cache**
  - Проанализировать реализации `prompty.Registry` (embed/remote/file) на соответствие требованиям к TTL и кэшированию.
  - При необходимости, спланировать минимальные доработки (в отдельных задачах), чтобы `GetTemplate` был O(1) по времени в steady state.
- **3. Структура модуля prompty-gen**
  - В `cmd/prompty-gen` описать:
    - `main.go` с разбором CLI-флагов (путь к конфигу, режимы `generate`, `list` и т.п.).
    - локальный `go.mod` с зависимостями: `prompty` (root), `yaml` для `prompty.yaml`, кодоген-библиотека.
  - Спроектировать инвариант: модуль не импортируется рантайм-кодом приложения, а только выполняется как отдельный бинарник.
- **4. Формат prompty.yaml**
  - Описать структуру:
    - `version` генератора.
    - `packages[]`: `name`, `path` (куда писать код), `queries`/`sources` (globs промптов), `package` (Go package name), `options` (например, `max_retries`, `enable_validation`).
  - Обеспечить парсинг и валидацию конфига (отчётливые ошибки при неверных путях или конфликтующих настройках).
- **5. CLI-пайплайн**
  - Для каждого `packages[i]` из конфига:
    - Разрешить globs в список файлов.
    - Для каждого файла вызвать `manifest.ParseFile` (поддержка YAML/JSON).
    - На основе `RawManifest` сформировать внутреннюю `PromptSpec` (id/slug, InputSchema, ResponseFormat, tools при необходимости).
    - Передать `PromptSpec` в генератор кода.
- **6. Маппинг JSON Schema → Go**
  - Реализовать маппинг основных конструкций JSON Schema:
    - `type: string|integer|number|boolean|array|object` → базовые Go-типы.
    - `array.items` → слайсы.
    - `properties` + `required` → поля и указатели (optional).
    - Ограничения (`minLength`, `maxLength`, `minimum`, `maximum`, `enum`) → теги `validate`.
  - Поддержать вложенные объекты **без анонимных структур**: каждый nested-`object` становится отдельным именованным типом уровня пакета (`RootNameField`, `RootNameFieldNested`), чтобы код вызывался и тестировался удобно.
- **7. Генерация фасадов**
  - Для каждой `PromptSpec` генерировать файл `snake_case(id)_gen.go`:
    - Типы `XxxInput`, `XxxOutput`.
    - Тип `XxxAgent` с полями `client prompty.LLMClient`, `registry prompty.Registry`, `slug string`, `maxRetries int`.
    - Functional options: `WithRetries`, `WithClient`, возможно `WithSlugOverride`.
    - `NewXxxAgent(client, registry, opts...)` с дефолтами.
    - `Execute(ctx, input)`:
      - (Опционально) валидация через validator (один глобальный singleton на пакет, а не создание `validator.New()` на каждый вызов).
      - `tmpl, err := registry.GetTemplate(ctx, slug)`.
      - `vars := map[string]any{...}` собранный без reflect по полям `Input`, с безопасной обработкой optional-полей: для полей-указателей значения кладутся в `vars` только если `!= nil`, с разыменованием (`vars["age"] = *input.Age`).
      - `exec, err := tmpl.Format(ctx, vars)`.
      - `return prompty.ExecuteWithStructuredOutput[XxxOutput](ctx, client, exec, maxRetries)`.
- **8. Интеграция validator/v10**
  - В сгенерированном коде добавить импорт `github.com/go-playground/validator/v10` и объявить на уровне пакета singleton-валидатор `var validate = validator.New()`, который переиспользуется всеми фасадами. **Зависимость validator добавляется в `go.mod` целевого проекта, а не в модуль `cmd/prompty-gen`.**
  - Внутри `Execute` вызывать `validate.Struct(input)` (или другой сформированный валидатор) до рендеринга и сетевого вызова, реализуя fail-fast-поведение.
  - Генерировать `validate`-теги исходя из ограничений `input_schema` (минимально — `required`, `min/max`, `enum`).
- **9. Работа с response_format**
  - Если `ResponseFormat` содержит JSON Schema — аналогично `InputSchema` сгенерировать `Output` тип.
  - Если формат другой или отсутствует схема — либо пропустить генерацию `Output` (использовать `any`/`map[string]any`), либо явно падать с читаемой ошибкой при генерации.
- **10. Тестирование и примеры**
  - Добавить golden-тесты на генерацию кода из `manifest/testdata/*.yaml|json` (в отдельной директории для prompty-gen).
  - Создать простой пример интеграции (мини-сервис или CLI), использующий сгенерированный фасад вместо ручного кода.
- **11. Документация и Developer Experience**
  - Обновить `.cursor/docs/task14.md` ссылками на реальные пути (`cmd/prompty-gen`, `prompty.yaml`).
  - Написать README для prompty-gen с разделами: установка, пример конфига, пример использования, типичные ошибки и их диагностика.

## Замечания по безопасности и изоляции

- Убедиться, что все тяжёлые зависимости (AST, JSON Schema tooling, validator) находятся **только** в модуле `cmd/prompty-gen`.
- Избегать выполнения произвольных команд из манифестов или конфига.
- Генерируемый код не должен содержать чувствительных данных (API-ключей, секретов) — только схемы и фасады.
~~~~~~~~
