---
id: 0059
title: "План миграции Prompty v2"
status: blocked
priority: low
created: 2026-03-16
---

# План миграции Prompty v2

## Зачем

Спланировать переход между версиями API.

## Что сделать

Сопоставить старые и новые контракты.

## Критерии готовности

У каждого несовместимого изменения есть путь миграции.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/plans/prompty_v2_clean_break_4fba349f.plan.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
---
name: Prompty v2 Clean Break
overview: "План рефакторинга библиотеки Prompty до архитектуры v2.0: изоляция парсеров (zero yaml в ядре), дженерик-адаптеры с Execute/StreamerAdapter, фасад LLMClient с polyfill стриминга, middleware, structured output loop и convenience-хелперы."
todos: []
isProject: false
---

# План: Архитектура Prompty v2.0 (Clean Break)

## Текущее состояние

- **Ядро** ([prompty.go](prompty.go), [template.go](template.go)): сообщения, `PromptExecution`, `ChatPromptTemplate`, `FormatStruct`. Нет типов `Response`/`ResponseChunk`; нет `NewExecution`/`NewSystemMessage`/`NewUserMessage`.
- **Манифест** ([manifest/manifest.go](manifest/manifest.go)): напрямую импортирует `gopkg.in/yaml.v3`, парсит в `fileManifest` и строит `*ChatPromptTemplate` через `buildTemplate`. Вызовы: `ParseBytes`, `ParseFile`, `ParseFS`, `ParseFileWithOptions`, `ParseFSWithOptions`.
- **Адаптеры** ([adapter/adapter.go](adapter/adapter.go)): интерфейс `ProviderAdapter` с `Translate(ctx, exec) (any, error)`, `ParseResponse(ctx, raw any) ([]ContentPart, error)`, `ParseStreamChunk(ctx, rawChunk any) ([]ContentPart, error)`. Нет `Execute`; вызов API делается снаружи (см. [examples/basic_chat/main.go](examples/basic_chat/main.go)).
- **Реестры** (fileregistry, embedregistry, remoteregistry): вызывают `manifest.ParseFile`/`ParseBytes`/`ParseFS` без передачи парсера.
- **go.mod**: корневой модуль зависит от `gopkg.in/yaml.v3`.

---

## 1. Изоляция парсеров (Zero Dependency Core)

**Цель:** Ядро и пакет `manifest` не зависят от `gopkg.in/yaml.v3`; парсинг делегируется через интерфейс.

**Шаги:**

1. **Интерфейс Unmarshaler в ядре**
  В пакете `manifest` (или `prompty` — по месту использования) объявить:

```go
   type Unmarshaler interface {
       Unmarshal(in []byte, out any) error
   }


```

   Решение о пакете: оставить в `manifest`, т.к. парсинг манифеста — его зона ответственности; реестры уже импортируют `manifest`.

1. **Сигнатура Parse**
  Заменить текущие `ParseBytes`/`ParseFile`/… на единую точку входа для «сырых» байт:
  - `func Parse(data []byte, u Unmarshaler) (*ChatPromptTemplate, error)`
   Контракт: `u.Unmarshal(data, &target)` заполняет целевую структуру; `manifest` по этой структуре вызывает существующую логику сборки шаблона (аналог `buildTemplate`).
   Для этого в `manifest` ввести тип «сырого манифеста» без тегов `yaml` (например `RawManifest`), достаточный для `buildTemplate`: id, version, description, model_config, metadata, variables, tools, response_format, messages. Парсер будет заполнять именно его (или свою внутреннюю структуру и конвертировать в `RawManifest`).
2. **Пакет `parser/yaml` (отдельный модуль)**
  - Создать вложенный модуль, например `parser/yaml/go.mod`, с `require gopkg.in/yaml.v3`.
  - Реализовать тип (например `Parser`) с методом `Unmarshal(in []byte, out any) error`: внутри разбирать YAML во внутреннюю структуру с `yaml`-тегами (текущий `fileManifest`), затем конвертировать в `manifest.RawManifest` и записать в `out.(*manifest.RawManifest)` (или вызывать экспортируемую `manifest.BuildFromRaw(raw)` и записывать результат в `out` в зависимости от контракта).
  - Важно: корневой `go.mod` не должен импортировать `parser/yaml`, чтобы `go list -m all` в корне не показывал `gopkg.in/yaml.v3`.
3. **Файловые/сетевые обёртки в manifest**
  Оставить в `manifest` функции вида `ParseFile(path string, u Unmarshaler)`, `ParseFS(fsys, name string, u Unmarshaler)` и т.д. — они читают байты и вызывают `Parse(data, u)`. Опции (partials и т.д.) передавать через `ParseOption` как сейчас; при необходимости расширить контракт `Unmarshaler` или передавать опции отдельно в `Parse` (например `Parse(data []byte, u Unmarshaler, opts ...ParseOption)`).
4. **Реестры**
  - Добавить в опции реестров передачу парсера, например `WithParser(u manifest.Unmarshaler)`.
  - fileregistry, embedregistry, remoteregistry при загрузке вызывают `manifest.Parse(data, r.parser)` (или `ParseFile(path, r.parser)` и т.д.).
  - Если парсер не задан, реестр должен немедленно сигнализировать об ошибке: завести явную ошибку ядра (например, `var ErrNoParser = errors.New("parser is required but not provided")`) и возвращать её из `New(...)` или при первом `GetTemplate`/загрузке. Пример для пользователя: импорт `github.com/skosovsky/prompty/parser/yaml` и `fileregistry.New(".", fileregistry.WithParser(yamlparser.New()))`.
5. **Удаление yaml из корневого go.mod**
  Убрать `gopkg.in/yaml.v3` из корневого `go.mod`. Все места, где раньше использовался парсинг YAML в коде корневого модуля, должны использовать только `manifest.Parse(..., u)` с внешним `Unmarshaler`.

Итог: ядро и `manifest` не зависят от yaml; парсер живёт в отдельном модуле; реестры принимают парсер извне.

---

## 2. Типы Response и ResponseChunk

**Цель:** Единый канонический ответ и чанк стрима для фасада и адаптеров.

- **Usage** (в `prompty`): структура со статистикой токенов:
  - `PromptTokens`, `CompletionTokens`, `TotalTokens`.
- **Response** (в `prompty`): структура с полями `Content []ContentPart` (или `Parts`) и `Usage Usage`, а также методом `Text() string` (аналог `adapter.TextFromParts`). Конструктор из `[]ContentPart`: `NewResponse(parts []ContentPart) *Response`.
- **ResponseChunk**: структура с полями `Content []ContentPart`, `Usage Usage` и `IsFinished bool`. Используется в `GenerateStream` и в polyfill (один чанк с полным текстом, агрегированным `Usage` и `IsFinished: true`).

В стриминге адаптеры заполняют `Usage` по возможности только в финальном чанке (`IsFinished: true`), промежуточные чанки могут иметь нулевой `Usage`.

Адаптеры тогда возвращают не `[]ContentPart`, а `*Response` в `ParseResponse` и в стриме — итератор по `*ResponseChunk`.

---

## 3. Ядро и дженерики (интерфейсы адаптеров)

**Цель:** Убрать `any` из контрактов выполнения; разделение на внутренние типизированные контракты и внешний фасад.

**Внутренние контракты (`adapter`):**

- **ProviderAdapter[Req, Resp]** (дженерик):
  - `Translate(ctx, exec *PromptExecution) (Req, error)`
  - `Execute(ctx, req Req) (Resp, error)` — выполняет вызов к API провайдера (адаптер должен хранить клиент SDK или получать его через опции).
  - `ParseResponse(ctx, raw Resp) (*prompty.Response, error)`
- **StreamerAdapter[Req]** (опционально):
  - `ExecuteStream(ctx, req Req) iter.Seq2[*prompty.ResponseChunk, error]`

Текущие `ParseStreamChunk(ctx, rawChunk any)` убрать из общего интерфейса: стрим на выходе только как `iter.Seq2[*ResponseChunk, error]`.

**Изменения по пакетам:**

- В каждом адаптере (openai, anthropic, gemini, ollama):
  - Добавить хранение или внедрение клиента SDK (если его ещё нет), чтобы реализовать `Execute(ctx, req Req) (Resp, error)` (и при необходимости `ExecuteStream`).
  - Перейти на типизированные сигнатуры: `Translate` возвращает `Req`, `ParseResponse` принимает `Resp` и возвращает `*prompty.Response`.
  - Для стрима: реализовать `ExecuteStream(ctx, req Req) iter.Seq2[*ResponseChunk, error]` там, где провайдер поддерживает стриминг (внутри — вызов SDK и преобразование каждого чанка в `*ResponseChunk`).
- В `adapter`: объявить `ProviderAdapter[Req, Resp]` и `StreamerAdapter[Req]`; удалить старый `ProviderAdapter` с `any` и `ParseStreamChunk` из интерфейса.

**Внешний фасад (`prompty`):**

- Интерфейс **LLMClient** (без дженериков):
  - `Generate(ctx, exec *PromptExecution) (*Response, error)`
  - `GenerateStream(ctx, exec *PromptExecution) iter.Seq2[*ResponseChunk, error]`
- Реализацией будет тип, параметризованный по адаптеру, например `clientImpl[Req, Resp]`, держащий `ProviderAdapter[Req, Resp]` и в `Generate` делающий: `Translate` → `Execute` → `ParseResponse` → `*Response`; в `GenerateStream` — см. п. 4.
- Дженерик-конструктор фасада:
  - `func NewClient[Req any, Resp any](adapter ProviderAdapter[Req, Resp]) LLMClient` — создаёт `clientImpl[Req, Resp]` и возвращает его как `LLMClient`. Благодаря выводу типов в Go пользователь обычно не указывает параметры явно: `prompty.NewClient(openaiAdapter)`; компилятор выводит `Req`/`Resp` из типа адаптера.

---

## 4. Паттерн Polyfill для стриминга

**Цель:** Если адаптер не реализует `StreamerAdapter`, `GenerateStream` всё равно работает: один синхронный вызов и один псевдо-чанк.

**Логика в `clientImpl.GenerateStream`:**

1. Привести адаптер к `StreamerAdapter[Req]` (тип `Req` известен из типа клиента).
2. Если реализует: `req, err := Translate(ctx, exec)`; при ошибке — вернуть итератор с одной итерацией `(nil, err)`. Иначе вернуть `streamer.ExecuteStream(ctx, req)`.
3. Если не реализует: вызвать `Generate(ctx, exec)`. При ошибке — итератор с `(nil, err)`. При успехе — вернуть `iter.Seq2`, который за одну итерацию отдаёт один `*ResponseChunk` с полным текстом из `resp` и `IsFinished: true`.

В коде стриминга использовать только `iter.Seq2` (Go 1.23), без публичных `chan`, требующих ручного закрытия.

**Контракт отмены контекста:**

- Реализации `StreamerAdapter.ExecuteStream` обязаны уважать `ctx.Done()`:
  - при отмене контекста итератор должен как можно скорее завершиться с ошибкой `ctx.Err()`, а не висеть в ожидании сетевых данных;
  - внутренний сетевой/SDK-стрим должен корректно завершаться (закрытие соединений, остановка чтения).
- Внутри функции-итератора (замыкания для `iter.Seq2`) адаптер должен перед каждым потенциально блокирующим чтением проверять `ctx.Err()` и, при ненулевом значении, завершать стрим с этой ошибкой.

---

## 5. Паттерн Middleware

**Цель:** Цепочка перехватчиков для логирования, трейсинга, лимитов.

- В пакете `prompty` (или отдельном `prompty/middleware` по желанию) объявить:
  - `type Invoker interface { Generate(ctx context.Context, exec *PromptExecution) (*Response, error); GenerateStream(ctx context.Context, exec *PromptExecution) iter.Seq2[*ResponseChunk, error] }` — общий интерфейс исполнителя для синхронных и стриминговых вызовов.
  - `type Middleware func(next Invoker) Invoker`.
  - `func Chain(base Invoker, middlewares ...Middleware) Invoker` — склеивает `base` с мидлварями (первый в списке — внешний).
- В `clientImpl`: сам клиент реализует `Invoker` и при создании прогоняется через `Chain`. Методы `Generate` и `GenerateStream` вызываются не напрямую, а через получившийся обёрнутый `Invoker`. Это позволяет одному и тому же мидлварю перехватывать как обычные запросы, так и стримы (включая оборачивание возвращаемого итератора).
- **Рекомендованный паттерн для стримовых мидлварей:** при реализации `Middleware` для `GenerateStream` (логирование, метрики) мидлварь должен не только вызывать `next.GenerateStream`, но и **оборачивать возвращаемый итератор**, перехватывая переданную в него функцию `yield`. Типичный шаблон:
  - сохранить начальное время до вызова `next.GenerateStream`;
  - получить исходный `iter.Seq2` от `next`;
  - вернуть новый `iter.Seq2`, который внутри вызывает исходный итератор с собственной функцией `yield`, на каждом чанке накапливает нужные метрики (например, последний ненулевой `Usage`), а затем пробрасывает `(chunk, err)` во внешний `yield`;
  - после завершения внутреннего итератора (нормально или по ошибке/отмене) зафиксировать итоговые метрики (время, токены и т.п.) и записать их в лог/метрики.

---

## 6. Structured Output и цикл ретраев

**Цель:** Защита чередования ролей и цикл с ретраями при невалидном JSON.

- **PromptExecution:**
  - Добавить метод `AppendMessage(msg ChatMessage) *PromptExecution` (если ещё не дублирует существующий `AddMessage` — унифицировать имя; в ТЗ используется «Append», по смыслу то же, что текущий `AddMessage` с клонированием и возвратом нового `*PromptExecution`).
  - Добавить хелперы: `NewSystemMessage(text string) ChatMessage`, `NewUserMessage(text string) ChatMessage`, `NewAssistantMessage(text string) ChatMessage` (сообщение с одним `TextPart`).
  - Добавить метод `AppendValidationRetry(badModelOutput string, validationError error) *PromptExecution`: добавить к диалогу сообщение assistant с `badModelOutput` и user с текстом вида `"JSON validation failed: %v. Please fix your output."`, сохраняя чередование User → Assistant → User; возвращать новый `*PromptExecution` (через два `AddMessage` или один метод, добавляющий оба сообщения за один проход по клонированию).
- **ExecuteWithStructuredOutput[T]:**
  - Функция в пакете `prompty`: `func ExecuteWithStructuredOutput[T any](ctx context.Context, client LLMClient, exec *PromptExecution, maxRetries int) (*T, error)`.
  - Алгоритм: цикл от 0 до maxRetries; `resp, err := client.Generate(ctx, exec)`; при ошибке — return err; `json.Unmarshal([]byte(resp.Text()), &result)`; при успехе — return &result, nil; при ошибке парсинга — `exec = exec.AppendValidationRetry(resp.Text(), err)` и continue. После исчерпания попыток — вернуть ошибку.

---

## 7. Уровень 1 DX: Convenience-хелперы

**Цель:** Снижение порога входа без ручного набора слайсов сообщений.

- Файл `prompty/convenience.go`.
- Строить `*PromptExecution` только через публичное API (например `NewExecution([]Message)`, `NewSystemMessage`, `NewUserMessage`).
- Реализовать:
  - `SimpleChat(system, user string) *PromptExecution` — System + User.
  - `SimplePrompt(user string) *PromptExecution` — один User (без системных инструкций).

Для этого в ядре должен быть конструктор исполнения из слайса сообщений, например `NewExecution(messages []ChatMessage) *PromptExecution` (с пустыми Tools, ModelConfig, Metadata при необходимости), если его ещё нет — добавить.

---

## 8. Критерии приемки и тесты

- **Clean Code:** В пакетах `prompty` и `prompty/adapter` в сигнатурах методов выполнения запросов к LLM не должно быть типа `any` (контракты с дженериками и `*Response`/`*ResponseChunk`).
- **ISP:** Адаптер может реализовать только `ProviderAdapter` (Translate + Execute + ParseResponse); без `StreamerAdapter` стриминг через polyfill (один чанк с полным ответом).
- **No Yaml Leaks:** В корневом модуле `prompty` выполнить `go list -m all` и убедиться, что `gopkg.in/yaml.v3` не фигурирует (yaml только в подмодуле `parser/yaml`).
- **Validation Test:** Unit-тест для `ExecuteWithStructuredOutput[T]`: mock-адаптер при первом вызове возвращает ответ с битым JSON, при втором — валидный JSON. Проверить, что в `exec` после первого ретрая появились два ожидаемых сообщения (Assistant с плохим выводом и User с текстом ошибки валидации).
- **Iterators:** `GenerateStream` возвращает `iter.Seq2[*ResponseChunk, error]`; в публичном API стриминга не использовать открытые `chan`, требующие ручного закрытия. Реализации `StreamerAdapter.ExecuteStream` уважают `ctx.Done()` и в случае отмены корректно завершают стрим с `ctx.Err()`.
- **Usage:** `Response` и `ResponseChunk` содержат поле `Usage`; адаптеры, у которых провайдер отдаёт статистику токенов, маппят её в это поле (в стриминге — как минимум в финальном чанке).

---

## Порядок внедрения (рекомендуемый)

1. Типы `Response`, `ResponseChunk` и конструкторы ответов в `prompty`.
2. Unmarshaler и `Parse(data, u)` в `manifest`; тип `RawManifest` и вынос YAML-структуры в `parser/yaml`; отдельный модуль `parser/yaml`; обновление реестров (WithParser); удаление yaml из корневого go.mod.
3. Интерфейсы `ProviderAdapter[Req, Resp]` и `StreamerAdapter[Req]` в `adapter`; добавление `Execute` (и при необходимости `ExecuteStream`) в существующие адаптеры с инъекцией клиента SDK; переход на возврат `*prompty.Response` из `ParseResponse`.
4. `clientImpl[Req, Resp]`, реализация `LLMClient`, polyfill для `GenerateStream`.
5. Middleware: `ExecutionHandler`, `Middleware`, `Chain`; встраивание в `clientImpl`.
6. Хелперы сообщений и `AppendValidationRetry`; `NewExecution`; `ExecuteWithStructuredOutput[T]`.
7. Convenience: `SimpleChat`, `SimplePrompt` в `convenience.go`.
8. Тесты: полифилл стриминга, `ExecuteWithStructuredOutput` (mock с битым/валидным JSON), при необходимости e2e без yaml в корне.

---

## Зависимости и риски

- **Обратная совместимость:** ТЗ помечено как «Clean Break» — допустимы ломающие изменения: смена сигнатур адаптеров, удаление старых `ParseBytes`/`ParseFile` без Unmarshaler, обязательный парсер в реестрах.
- **Go 1.23:** Использование `iter.Seq2` уже заложено в проекте (go 1.26 в go.mod), проверка совместимости с минимальной версией при необходимости.
- **Реестры и примеры:** Все вызовы `manifest.Parse`* и создание реестров нужно обновить под передачу Unmarshaler; примеры и тесты реестров — под новый API.
~~~~~~~~
