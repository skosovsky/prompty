---
id: 0037
title: "Контракты провайдеров и исправления адаптеров"
status: done
priority: low
created: 2026-10-03
---

# Контракты провайдеров и исправления адаптеров

## Зачем

Выявлять недопустимые ответы до продолжения.

## Что сделать

Сверить расширенные контракты обмена с адаптерами.

## Критерии готовности

Ошибки протокола воспроизводятся локальными тестами.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит 70fc301](https://github.com/skosovsky/prompty/commit/70fc3018b387caf96689c4142acff239c0d5cecc).

Прежний путь `.cursor/docs/task37.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: task37 — Provider contracts и критические исправления

**Источник:** https://github.com/skosovsky/prompty/issues/4
**Уточнение обязательного scope:** [ответ владельца issue](https://github.com/skosovsky/prompty/issues/4#issuecomment-6008749968), 6 октября 2026.
**Статус:** к реализации; сначала зафиксировать публичные контракты и conformance fixtures
**Релиз:** `make release-break`
**Проверка кода:** 6 октября 2026, HEAD `860146dd6e74154abbaad415d9a44e112a05c16d` и текущие незакоммиченные изменения. Уже реализованный базовый контракт не писать повторно; детали ниже.

## 1. Цель, clear break и границы

Реализовать полный выбранный владельцем issue объём PRM-001–007 и AUD-01–05. Все пять уточнённых направлений обязательны сейчас: native streaming Anthropic/Gemini/Ollama; отдельный OpenAI Responses adapter с continuation, web_search/file_search и background; batch adapters OpenAI/Anthropic/Gemini; Gemini managed context-cache lifecycle; явно выбираемый Anthropic synthetic-tool structured-output profile. Optional означает выбор consumer при вызове, не отложенную реализацию. Промежуточный MVP issue не закрывает.

Сначала Spec/Contract-First: публичные inputs/results/state/errors/invariants, wire JSON Schema, godoc и AAA fixtures; затем реализация. Перед началом сверить delta к указанному snapshot. Новые имена типов выбрать по архитектуре существующего API; не создавать вторые descriptor, execution или schema contracts рядом с нынешними.

**Обратную совместимость не сохранять.** Заменить мешающие типы, сигнатуры и semantics; удалить legacy paths, deprecated aliases, compatibility bridges и silent fallback вместе с устаревшими тестами и примерами. Неподдерживаемые сохранённые форматы отвергать явно, без восстановления с потерями. Новый wire/envelope имеет проверяемый маркер формата; конкретные номера релизов в ТЗ не задаются.

Границы реализации:

- Core — универсальные execution/result/wire-контракты, preflight/schema semantics и порты. Provider SDK types и mapping — отдельные adapter-модули.
- Bring Your Own Types: доменные DTO, validators, transport, capture sink и policy принадлежат caller. Не вводить обязательную общую модель приложения.
- Model routing, agent loop, scheduler, daemon/polling loop, retry coordinator, IAM, approval UI, billing, storage/retention backend, dataset runner и prompt optimization находятся вне библиотеки. Допустим только явно вызванный bounded Wait с context/deadline, без фонового worker или скрытого повторного submit.
- Credentials, endpoint, разрешённые remote tools, egress и persistence policy инъецирует host. Библиотека проверяет согласованность переданного scope, но не принимает решения о правах пользователя.
- Endpoint identity не является transport URL с credentials: malformed URI, userinfo, query/пустой query marker и fragment отвергать до diagnostics/dispatch и при wire restore. Использовать secret-free stable reference; auth и request URL parameters остаются в инъецируемом transport. Произвольные opaque references, path/prompt/payload требуют host redaction policy, не универсального поиска секретов.
- Capture и explicit cache resources optional: обычному запросу sink/cache service не нужен. Required-политика действует по явному требованию caller; запрошенные гарантии всегда проверяются fail-closed.
- Переиспользовать recipes, runtime binding, manifests, JSONDocument, execution wire и clone paths. Полный JSON Schema engine самостоятельно не писать; validator подключается через небольшой проверяемый порт.
- Realtime duplex, voice sessions, VAD, interruption, reconnect и audio synchronization вне задачи. Request/response media принадлежит adapters; media input не доказывает output/realtime parity.
- Исполнение local tools остаётся ограниченным явно вызванным one-shot helper с execution scope. Не превращать исправление helper в агентный runtime.
- Не объявлять поддержку всех моделей/endpoint/MIME/features провайдера по наличию одного SDK-поля или успешного тестового запроса.

## 2. Сверка с текущим кодом

### Текущее состояние после базовой реализации

IA21 / P2 — независимый аудит подтвердил потерю исходной advisory RequestCache
при canonical capture Responses: PrepareCacheControls изменял working execution,
а capture ошибочно объявлял этот pruned input исходным полным запросом. Canonical
operation input должен иметь отдельный snapshot до преобразований. SDK payload
по-прежнему не содержит отклонённых controls; исходный execution не изменяется.
Permanent actual SDK fixture проверяет request/block policy, точный canonical
input, безопасный disposition и отсутствие controls в translated/HTTP payload.
Valid CacheOmit после checked advisory pruning не является неподдержанным marker
и не должен отклонять обычный text/media input или caller-owned ToolResult/message,
включая вложенные text/media parts. Повторный аудит воспроизвёл zero dispatch на
обычном tool result; resultInput теперь использует тот же checked omission gate.
Permanent SDK fixtures проверяют четыре уровня policy, correlation и порядок
вложенных частей. Signed/native-history bindings не ослаблены. Invalid omit не
обходит preflight.
Исправление и targeted regression добавлены; all-module gates и оба повторных
независимых аудита обязательны. Предыдущий checkpoint полноты — 222/225 (98.67%),
три partial документации/ledger; новая матрица сохраняет все ID и добавляет IA21.

Operation conformance checkpoint: actual SDK fixtures проверяют активную
отмену/deadline после dispatch в Responses Create/Get/Cancel и OpenAI/Anthropic
Batch Cancel/Results; Gemini file port имеет отдельный active-download fixture.
Body закрывается ровно один раз; partial JSONL и missing IDs сохраняются,
retrieval failure не переписывает известный remote status. Reconcile — отдельный
явный host Get, не автоматический replay. Native truncation и unknown usage
проверены у трёх batch adapters, включая Gemini inline/file. Неподдержанный
нормализованный per-item canceled/expired у Gemini не выдумывается из RPC error;
original source остаётся доступен. SDK/API/profile inventory и границы evidence —
docs/task37/operation-conformance.md. All-module lint/test этого checkpoint прошли;
полная сверка матрицы и оба итоговых независимых аудита обязательны.

IA20 / P1 — parent regression выявила потерю CacheResource при Normalize:
ручное построение execution отбрасывало remote binding и могло отправить
generation без явно выбранного cached content. Новый RequestCache терялся тем же
путём. Normalize теперь использует общий cloneExecutionWithMessages, сохраняя
оба независимых контракта и ownership. Permanent AAA fixtures проверяют wire,
Clone/Normalize и отсутствие aliasing. Итоговые gates и независимые аудиты
обязательны; исправление не подтверждает полный cache scope.

IA19 / P1 — независимый итоговый аудит подтвердил расширение state-expiry gap:
shared sync/buffered/native generation и Anthropic batch после capture проверяют
cache/context, но не повторяют provider-state gate. Actual SDK/local HTTP repro
отправил просроченный signed state в обоих проверенных transports. Сохранить
отдельный immutable state snapshot независимо от capture; проверить scope/expiry/
codec/canonical binding после host callbacks и native StreamStart, непосредственно
перед generation/job dispatch. Batch проверяет каждый исходный item; file flow
также после upload, сохраняя known resource при zero job calls. ErrStateExpired
остаётся local known failure, без refresh/recache/retry. Results-only чтение не
проверяет generation lease повторно: IA13 не ослаблять. Общий immutable snapshot/
ValidateDispatchState и gates generation/трёх batch adapters добавлены; permanent
actual SDK fixtures покрывают все checked modes и Gemini inline/file post-upload.
Оба reproductions аудитора теперь дают zero calls/ErrStateExpired. Финальные gates
и оба повторных независимых аудита обязательны.

Независимая полнота frozen snapshot до IA19: 203/223 (91.03%), 20 partial;
изменённый snapshot/матрица требуют нового подсчёта. Перечень конкретных оставшихся
действий сохранён в docs/task37/progress.md, без исключения требований из scope.

IA18 — подтверждённая P2 ошибка sync capture lifecycle: required sink failure на
canonical execution или translated request завершал checked вызов без terminal
record/закрытия capture session. Общий sync error path должен явно завершать
capture до возврата, сохраняя исходную ошибку, pre-dispatch classification и zero
provider calls. Buffered closeout принадлежит существующему stream handle, второй
terminal не добавлять. Synthetic SDK capture fixtures проверяют все пять стадий
в sync/buffered, redaction, стабильные sequence/identity, сохранённый known result
после dispatch и отсутствие retry. Semantic raw tool payload отличается от
canonical schema-validated text; SDK build identity объявляется честно, physical
attempts/transport bytes/native synthetic stream не выдумываются.

IA17 — подтверждённая P1 ошибка cache Create: valid signed provider state может
истечь в host capture callback после Translate. Перед фактическим Create повторно
проверять исходный snapshot: scope/expiry/codec/payload и canonical binding.
Просроченный state возвращает ErrStateExpired, zero provider I/O, no handle,
закрытый capture с pre-dispatch terminal; это не unknown remote acceptance.
Actual SDK regression TestCacheCreateRejectsStateExpiredDuringCapture сначала
воспроизвёл ошибку; dispatch-time проверка добавлена. Финальные gates и независимая
проверка обязательны; никаких recache/state renewal/retry внутри библиотеки.

Native concurrency checkpoint: общий local protocol harness и actual adapter
fixtures проверяют два параллельных запроса одного client с одинаковыми native
call IDs/indices. Отмена одного освобождает его transport и сохраняет partial,
не прерывая второй; canonical message identity, tool arguments и late usage
изолированы, terminal ровно один, replay отсутствует. Unknown model/tools intent
отклоняется до HTTP. Provider outcome без наблюдаемого finish остаётся unknown,
не выдумывается из transport cancellation. Полная schema/state/capture conformance
и финальные независимые аудиты остаются обязательными.

OpenAI batch checkpoint: NewBatches и SDK-backed NewBatchFiles реально upload
input JSONL → create/get/cancel batch → download обеих error/output files. Profiles,
schema/state/cache и IDs проверяются до upload; file port имеет явный destination/
account binding и не становится store. Handle сохраняет resources/provider status;
Resources и SubmissionAttempted отличают known upload от job submit при ошибке.
JSONL correlation, original schema validation, partial retention и capture reuse
покрыты local SDK/multipart fixtures. Этот port использует Chat Completions batch
endpoint; остальные Batch endpoints не объявлены поддержанными. Gemini inline и
file-backed batch также реализованы отдельными adapters, как описано ниже;
expanded conformance и final independent audits ещё обязательны.

Gemini NewBatches реализует BatchManager для native inline requests: SDK Create/
Get/Cancel и source-based Results. Проверяются scoped profile/handle, один model,
unique item keys, lineage и original execution digest до I/O; cache expiry повторно
проверяется после capture. Results сохраняет reverse metadata-key correlation,
per-item outcomes/usage и partial prefix при malformed item. Bounded reader
ограничивает SDK decode; cancel acknowledgement не считается terminal cancellation,
unknown submit не повторяется. SDK fixtures и runnable example есть.
File-backed NewFileBatches явно инъецирует scoped host transport: checked native
JSONL encoding без generation I/O → один upload → SDK Create; Get сохраняет
наблюдаемый output reference, Results читает его с bounds и ровно одним close.
Fixtures проверяют reverse correlation, original JSON, HTTP/close/malformed/size
failure, zero-I/O preflight и known file при unknown job без replay. Runnable
file example есть. Expanded conformance и final audits ещё обязательны;
этот checkpoint не закрывает полный batch scope.

Обязательная проверка Results: rebind исходной schema/profile не должен требовать,
чтобы generation-only cache/state lease оставался действующим после завершения
batch. Подтверждённый post-submit expiry repro исправлен отдельной result-only
подготовкой: только capability чтения и исходные schema/tool-selection contracts,
без generation translation, повторного lowering и lease validation.
Не менять исходный execution digest и не ослаблять проверки Submit ради чтения
результатов. Regression остаётся отдельной строкой acceptance matrix и требует
финальной независимой проверки.

Batch checkpoint: core BatchManager/BatchHandle/JSON Schema задают явные операции,
scoped identity, caller lineage и input digest. Anthropic NewMessageBatches реально
вызывает SDK Submit/Get/Cancel/Results; каждый item использует checked Messages
preparation и original-schema validation. Results связывает provider-order records
по caller ID, удерживает исходные JSON lines, отдельно показывает download и
correlation completeness. Бounded reader не скрывает read/close errors SDK JSONL
scanner. Fixtures покрывают reversed success/error/expired, missing/duplicate,
обрыв HTTP body, большие lines, schema/refusal, scope/digest mismatch и capture
failure до/после dispatch. Gemini inline/file-backed transport уже присутствует;
expanded conformance ещё обязательна. Этот checkpoint не закрывает batch scope
или issue.

Responses input checkpoint: native content arrays сохраняют порядок TextPart и
user MediaPart. Profile InputMIME проверяется до mapping; image URL/raw bytes и
document URL/inline PDF передаются через native fields без local fetch/upload.
Exactly-one source, media kind/MIME, roles и unsupported combinations проверяются
до I/O. Actual SDK fixtures проверяют wire payload, исходные bytes/order, отсутствие
fetch/upload и zero-I/O negative cases; runnable example и migration обновлены.
Reasoning summary и encrypted state теперь имеют ordered projection/opaque codec
и checked stateless input через original SDK item. Fixtures проверяют Create/Get,
wire/next Create, missing state, invalid bindings, privacy и original schema.
Get включает encrypted state по сохраняемому ProviderStateRequired; старый wire
без explicit boolean отвергается. Следующий Create не наследует requirement.
Cancel не выдумывает include и сохраняет observed result при missing-state error.
Get/Cancel валидируют исходную schema без требования текущей generation capability.
Local functions имеют native declarations/named choice, original-schema received
validation и ordered calls с original opaque item state. Handle сохраняет schema
digests/selection; Get/Cancel требуют original Tools rebind, не generation support.
Actual SDK fixtures покрывают смешанный hosted/local request, response wire,
invalid/unfinished/duplicate calls, scope/schema/preflight и runnable example.
Completed function-call history теперь replay исходного item через scoped required
state; текстовые ToolResultPart передаются native array с correlation по call_id
из предыдущей history или Previous.ToolCalls. Duplicate/foreign/premature results
и edited/unfinished state отвергаются до I/O. SDK fixtures проверяют wire, две calls
одной функции, обратный порядок results и explicit empty current tools; offline
example есть. Hosted stateless history теперь сохраняет scoped native output-order
manifest: public message/search JSON с citations и coverage; private items только
по canonical indices к required envelopes. SDK/wire/next-Create и negative fixtures
проверяют mixed order, original numbers, missing/edited/foreign history, duplicate
IDs и privacy при StateOmit; offline example есть. Tool-result arrays теперь
сохраняют text/image URL/bytes/document URL/inline PDF с MIME gates, без fetch/upload;
SDK/negative fixtures и mixed example есть. IsError=true явно unsupported:
native item не имеет отдельного error-флага, wrapper не выдумывается.
Расширенная provider-state
conformance и final audits ещё обязательны; checkpoint не означает полноту Responses.

Responses hosted search: реальный SDK Create/Get передаёт отдельно выбранные
web_search/file_search, проверенные settings и host vector-store references.
Include запрашивает sources/results; handle сохраняет выбранные kinds для Get,
не для наследования в следующий Create. Tools пересылаются явно, включая пустой
список. HostedSearchItems читает typed ordered provider items из сохраняемых
MessageAnnotations, удерживая source JSON/output indices и precision; citations
привязаны к canonical text parts. Missing/null/empty/unfinished results различаются
coverage. Protocol fixtures проверяют wire/history, preflight zero-I/O и partial
при malformed results. Expanded conformance, другие обязательные направления и
два финальных независимых аудита ещё не завершены; полного acceptance нет.

Дополнительная основа signed incremental calls: shared stream принимает явные
`ResponseChunk.StateUpdates` для одной проверенной logical tool-call identity.
Update связывает новый opaque envelope с exact текущей part и атомарно заменяет
единственный прежний binding; scope/codec/required/expiry не меняются. Обычный
ProviderState остаётся append-only. AAA проверяют interleaving, ID-less/pointer
calls, cancellation, invalid update retention и capture update indices.
Gemini теперь использует отдельный bounded ordered-parts codec для
signed incremental call: unsigned и signed original fragments сохраняются,
canonical args служат только projection; actual Vertex SDK fixture проверяет
stream → wire restore → continuation с исходными parts и signature positions.
Canceled/incomplete sequences и edited canonical content не проходят continuation
до I/O. Source-part ordinals и annotations сохраняют глобальный порядок при
interleaving; подписанный source остаётся только в opaque state. Actual Vertex
SDK fixture проверяет две incremental calls одной функции, late usage, wire/
restore и исходные signature positions в outgoing request. Missing/duplicate
provenance отвергается до I/O, без восстановления порядка по canonical calls.
Expanded conformance и final independent audits всё ещё обязательны.

Parent-confirmed исправление при этой проверке: stream materialization ранее
отвергала неизменившуюся signed `*ToolCallPart`, потому что assembler выдаёт
value `ToolCallPart`. Сравнение теперь нормализует только pointer/value tool
representation и по-прежнему сравнивает все поля, включая args/cache policy.
Проверки ID-less state updates и unchanged/changed state-bound content покрывают
это поведение; окончательная независимая проверка ещё обязательна.

- `adapter/adapter.go` уже содержит `StreamerAdapter.StreamEvents`; `adapter/client.go`, `stream.go` и OpenAI `StreamEvents` реализуют checked native/buffered lifecycle. Переиспользовать их single-use/cancel/terminal и capture контракты, не заводить второй handle/assembler.
- Anthropic содержит `StreamEvents`/`StreamEventsForProfile` через Messages SSE: text/tool deltas, cumulative usage, полный checked destination для signed thinking, capture hook и close без retries. Неработающий `ParseStreamChunk` stub удалён. Ollama реализует native Chat callbacks со snapshots, cleanup и offline fixtures/example; sync остаётся отдельным режимом. Gemini содержит native `StreamEvents`/`StreamEventsForProfile` через GenerateContent SSE, exact complete snapshots, scoped signed state, late usage, retained read failure и runnable example; старый lossy `ParseStreamChunk` удалён. Unsigned incremental partialArgs, message-level metadata-only updates и signed incremental binding с глобальным source order подключены; расширенная проверка остаётся обязательной. Расширенная conformance всех adapters и финальные независимые audits обязательны. Ollama IA10 имеет parent correction, ждёт финальных audits.
- Profiles/preflight, exact provider state/wire, usage presence, исходная schema validation, request cache disposition и capture уже реализованы. Расширять эти пути, не заменять новыми параллельными contracts и не возвращать старые shortcuts.
- `NewResponses` — отдельный OpenAI Responses adapter/profile с реальными SDK Create/Get/Cancel, explicit storage/background/previous_response_id, scoped handle/wire, исходной output-schema validation и semantic capture/redaction. Local SDK fixtures/example проверяют lifecycle, cancel race, неизвестное принятие без retry, bindings и numeric/schema fidelity. Hosted web_search/file_search подключены, включая settings, typed items, citations и coverage; ordered text/media input подключён; local tools, provider-state projection и расширенная conformance ещё обязательны. Responses остаётся partial. Batch lifecycle ports и native OpenAI/Anthropic/Gemini adapters существуют, включая Gemini inline/file-backed transport; расширенная conformance ещё обязательна.
- Gemini `NewCacheResources` уже имеет Create/Get/UpdateExpiry/Delete через SDK, portable scoped handle/wire/clone, presence-bearing resource TokenCount и checked generation reuse через CacheResource/WithCacheAccountBinding; actual SDK fixtures проверяют lifecycle, invalid bindings, faults и no retry. Все четыре cache-операции подключены к общему semantic capture с redaction по умолчанию; Get/UpdateExpiry/Delete принимают runtime CacheResourceOperationOptions, Create использует execution capture intent. Fixtures проверяют пять стадий, исходный provider JSON, required sink failure до/после dispatch, durable ack и сохранение известного результата без rollback/retry. Byte/physical-attempt coverage не заявляется. Расширенная conformance и итоговые независимые проверки остаются обязательными; lifecycle остаётся partial в общем scope.
- Anthropic native output mapping реализован. Отдельный `NewSyntheticOutput` уже имеет explicit mode, request-local name, sync extraction/original-schema finalizer, zero-I/O conflicts и SDK fault fixtures/example; расширенная conformance/capture/reasoning проверка ещё обязательна, промежуточный срез не закрывает scope.
- Live provider calls не выполнялись. Fixture/SDK evidence не выдавать за credentials/account/model интеграцию.
- Gemini `stream_source.go` наблюдает bounded SSE JSON до округляющего SDK conversion; actual SDK fixtures подтверждают event/source association, exact state/parts/usage, consumer break/cancel/close, limits и read failure. `stream.go` подключён к shared lifecycle; source JSON capture не обещает original transport bytes. Unsigned partialArgs используют точные source progress annotations и complete-only snapshots; Candidate citations/grounding сохраняются как exact ordered MessageAnnotations, без фиктивной part binding; signed incremental сохраняет исходные parts/ordinals в opaque codec и проверяет global source provenance при continuation; incomplete/corrupt/edited state остаётся fail-closed. Полный выбранный scope остаётся partial, без completion credit.
- Shared stream materialization теперь использует проверенные source PartIDs для ID-less tool fragments: interleaved calls с одинаковым именем сохраняются раздельно, provider ID остаётся пустым. Standalone assembly без source proof по-прежнему запрещает ID-less deltas; local/provider namespaces не пересекаются. Допуск handlers и явная уникальная name correlation остаются отдельной проверкой. Это основа Gemini partialArgs, не её готовая реализация.
- Gemini partialArgs accumulator подключён через `partial_stream.go`: original Number/value presence, open string fragments, singular nested paths, sparse arrays, atomic updates, provider-ID interleaving и unique-open ID-less correlation. Provisional ToolCallPart.Args пустой; source functionCall сохраняется в `gemini.partial_function_call` annotation, не притворяется JSON ArgsChunk. Provider close даёт complete snapshot общему assembler. `CapabilityIncrementalToolArguments` — отдельный explicit endpoint/model opt-in; actual Vertex SDK request включает флаг. MLDev mapper не выдумывает отсутствующее поле; sync запрещает incremental request до I/O. AAA protocol/request/fault fixtures и runnable example есть. Signed incremental state с global ordering подключён; расширенная conformance ещё обязательна. Metadata-only updates имеют protocol/fault, wire/history и capture evidence.

### Историческая baseline-сверка до базовой реализации

Таблица ниже сохраняет исходные причины задачи, не описывает текущие gaps как ещё неисправленные.

| Участок | Проверенное поведение | Требуемый срез |
|---|---|---|
| `adapter/runtime_descriptor.go:14` | Name и Capabilities; descriptors четырёх adapters возвращают только Name | PRM-001 расширяет имеющийся descriptor |
| `adapter/adapter.go`, ValidateExecution | Проверяет nil execution и наличие ForcedTool в Tools | Profile/combinations/schema/cache/state preflight |
| `adapter/client.go:16`, `:32` | Translate → Execute → ParseResponse; без StreamerAdapter вызывается sync Execute и выдаётся один chunk без FinishReason | PRM-002, explicit mode и lifecycle |
| `adapter/openai/openai.go:561` | Native stream есть; index tool delta отбрасывается; finish и usage могут быть разными chunks | PRM-002/003 |
| `adapter/gemini/gemini.go:301`, `:328` | Text()/FunctionCalls() агрегируют parts; NewResponse не заполняет usage/finish/state; отдельный chunk parser не означает native transport | PRM-002/003 |
| `adapter/ollama/ollama.go:317`, `:349` | Sync теряет usage/finish; chunk parser есть, native ExecuteStream отсутствует | PRM-002/003 |
| `adapter/anthropic/anthropic.go:665`, `:719` | Parser принимает text/tool_use, другие blocks отвергает; stream parser — stub | PRM-002/003 |
| `response.go:4`, `wire.go:16` | Usage — int без presence; response envelope/wire отсутствует; execution wire уже реализован | PRM-003 |
| `adapter/openai/openai.go:59` | Optional → required nullable; обход properties/items | PRM-006, diagnostics и исходная validation |
| `adapter/gemini/schema.go:11` | Переносит подмножество keywords; numeric enum/minimum теряются без ошибки | PRM-006 |
| `adapter/anthropic/anthropic.go:64`, `:134` | Tools + ResponseFormat запрещены; output оформляется synthetic tool | PRM-006, native output profile |
| `structured_output.go:22`, `:100`, `:149` | Строгий JSON decode и optional Validate(), но не полная исходная JSON Schema и не finish outcome | PRM-003/006 |
| `stream_structured_output.go:44`, `:85` | Каждый chunk обязан иметь текст; items выдаются до terminal | PRM-002/006, аудит |
| `prompty.go:36`, `adapter/anthropic/anthropic.go:592` | Type-only CachePolicy; Anthropic ephemeral без TTL; Gemini/OpenAI игнорируют hint | PRM-007 |
| `adapter/adapter.go:15`, `middleware.go` | Sync можно обернуть generic adapter; общего capture-протокола нет | PRM-005, расширить недоступные boundaries |

В закреплённом Anthropic SDK проверено наличие `MessageNewParams.OutputConfig.Format`: native structured mapping отсутствует именно в adapter. Наличие поля не доказывает поддержку каждой модели.

Gemini empty function args уже исправлены: `ParseResponse` выдаёт `{}` для nil/empty map; это покрывает `TestParseResponse_EmptyFunctionCallArgs`. Повторно не реализовывать и не включать в новые ошибки.

## 3. Матрица полноты и порядок

| ID | Объём | Условие / порядок |
|---|---|---|
| PRM-001 | Profiles, capability combinations, preflight | Обязательный базовый контракт |
| PRM-002 | Native stream lifecycle, correlation, terminal | OpenAI плюс обязательные Anthropic Messages, Gemini GenerateContent, Ollama chat |
| PRM-003 | Parts/state/usage/outcomes и round-trip | Обязательный контракт; Gemini/Ollama metadata и один opaque-state round-trip |
| PRM-004 | Responses, hosted tools, background и batch | OpenAI Responses continuation/web_search/file_search/background; OpenAI/Anthropic/Gemini batch обязательны |
| PRM-005 | Capture stages, accuracy, attempts и sink | Optional; первый полный путь OpenAI sync/native stream |
| PRM-006 | Schema fidelity, original validation, native output | Native Anthropic плюс явно выбранный lower-guarantee synthetic-output profile |
| PRM-007 | Disposition, provider controls, cache resources | Request controls поддержанных profiles и обязательный Gemini explicit cache lifecycle |

Последовательность: сохранить проверенные регрессии → зафиксировать расширения profiles/operation identity/wire/contracts → native adapters → Responses/hosted/background → batch → managed cache → synthetic-output profile; каждый с protocol/fault fixtures и runnable example. Общие identity/outcome/usage/schema/capture semantics проектировать вместе.

Ответ владельца issue активировал все пять triggers. Reference-сценарии достаточны для contract design и приёмки; production workload не является дополнительным условием. Ничего из выбранного scope не помечать deferred или rejected из-за отсутствия consumers/credentials. Матрица сохраняет устойчивые ID, делает прежние roadmap rows обязательными и отдельно отражает ещё не реализованные details. Исторические проценты не пересчитывать задним числом.

### Решения по полученному ответу

Повторно получены все комментарии issue и сверены с [ответом в issue](https://github.com/skosovsky/prompty/issues/4#issuecomment-6008749968). Более позднего ответа, меняющего scope, нет. Новых решений о выборе scope от пользователя не требуется: все пять направлений выбраны. При реализации проверять не только наличие порта, но и работающий adapter, protocol/fault fixtures и runnable example. Наличие текущих entry points сверено с кодом; исторические checkpoints не являются доказательством полной приёмки.

| Вопрос | Принятое решение | Где проверять полноту |
|---|---|---|
| Native streaming | Anthropic Messages, Gemini GenerateContent и Ollama chat наряду с OpenAI; capabilities зависят от endpoint/model, без realtime duplex | PRM-002/003: order/identity/state, late usage, refusal, partial failure, cancel/close и отсутствие replay |
| Responses / hosted / background | Отдельный OpenAI Responses adapter; continuation, web_search, file_search и background — независимые capabilities | PRM-004: явные instructions/tools/storage, scoped handle, citations/coverage, status/cancel race и unknown acceptance |
| Batch | Работающие OpenAI, Anthropic и Gemini adapters; optional injected files port — transport, не store | PRM-004: caller IDs/lineage, обратный порядок, per-item outcomes, usage presence, missing/duplicate и partial download |
| Cache resources | Gemini create/get/update TTL или expiry/delete/reuse; обычные request controls остаются отдельным контрактом | PRM-007: scope/model/expiry, unknown outcomes, advisory/required, cached usage, отсутствие скрытого recache |
| Synthetic output | Явно выбранный Anthropic profile, ровно один private output call, исходная schema validation | PRM-006: отказ/обрыв, неверное имя/число calls, collision/real tools/reasoning conflicts до I/O; не native decoding и не внешний handler |

Ответ уточняет требования, но не подтверждает готовность реализации. Финальная приёмка — два независимых аудита одного итогового snapshot: полнота по всей матрице и отсутствие неустранённых подтверждённых ошибок. Live calls, публикация релиза и закрытие issue не разрешены самим ответом.

**Границы выбранного scope:** scheduler/daemon/polling loops, очередь jobs, dataset runner, storage/retention backend, IAM/approval, бизнес-логика hosted tools, application response cache и автоматическое продление ресурсов вне core/adapters. Adapters вызывают provider API и переводят request/result/state/errors по явному вызову host. Background/batch/cache не дают библиотеке ответственность за хранение, планирование или перезапуск работы. Synthetic-output profile — новый явно выбранный contract с более слабыми guarantees, не сохранение legacy, не silent fallback и не обычный выбор local tool.

## 4. PRM-001 — Capability contract и preflight

**Вход:** execution, effective adapter/endpoint/model profile, required guarantees, MIME/input/output requirements, явные overrides. Effective model учитывать после ModelOptions/defaults.

**Результат:** supported/unsupported/unknown по требованиям и сочетаниям, причина, provenance, snapshot identity. Native/buffered stream, JSON-only/native constrained/forced-tool output/local validation, state/media/usage preservation и capture coverage — разные capabilities.

**State/errors:** immutable descriptor snapshot без скрытого сетевого обновления. Typed unknown-profile, unsupported-capability/combination, invalid-override errors. Required unknown/unsupported → отказ до provider call. Override неизвестных сведений содержит provenance и не делает отсутствующий метод реализованным.

Реализация:

- Расширить RuntimeDescriptor/RuntimeClient; shared validator используется всеми high-level execution paths.
- Compiled request сохраняет связь с profile и diagnostics. Raw transport Execute не рекламировать как проверенный canonical execution.
- Profile определяется фактическим endpoint/model конкретного запроса. Не заводить каталог всех моделей: portable caller-owned profiles и консервативные adapter fixtures.
- Возвращать детерминированные diagnostic paths без secrets/raw prompts; исключить mutable alias descriptor slices/maps.
- Удалить name-only shortcuts и silent fallback, обходящие запрошенные guarantees. Supported не гарантирует качество ответа, аккаунт, квоты или отсутствие provider error.

**Дополнение проверки при реализации:** несколько descriptor profiles одного effective destination не должны выбирать guarantees по порядку slice. Отвергать ambiguity до Translate/dispatch; валидный explicit override заменяет descriptor knowledge. Проверять выбранный profile и persisted override: непустые destination/provenance, распознанные support states, непустые capability/MIME entries, корректные combinations и schema shape. Сохранять caller-owned extension capabilities, conservative unknown и immutable clone semantics; malformed data не восстанавливать permissive legacy path.

Injected SDK client имеет opaque transport configuration: не приписывать ему default endpoint без явного caller binding. Checked calls требуют переданного endpoint даже без capability profiles; execution override не создаёт transport identity. Missing/blank binding → ошибка до Translate/dispatch во всех modes. Не читать SDK-private fields, не менять client и не вводить network probe; соответствие явно переданного endpoint actual transport подтверждает host. Покрыть все четыре adapters, оба порядка options и нулевые provider calls при отсутствии binding.

ForcedTool — native selection объявленного local tool, не подсказка в system prompt. Проверять отдельный capability и actual mapping port до Translate/dispatch; override не создаёт отсутствующую реализацию. Использовать поддержанный native request field либо typed unsupported error, без silent instruction fallback. Это не synthetic structured-output compatibility mode и не обещание безошибочного provider response; helper отдельно проверяет весь returned batch перед handlers. AAA: unknown/unsupported knowledge и отсутствующий port во всех modes → ноль calls; поддержанный mapping сохраняет named choice и исходные messages.

**Acceptance criteria (AAA):**

- [ ] Tools/JSON поддержаны отдельно, вместе запрещены → combined preflight даёт typed incompatibility, provider не вызван.
- [ ] Unknown model + required native stream → error; допустимый explicit override отражён в diagnostics.
- [ ] Override не позволяет native stream без реализации; model override проверяется по effective profile.
- [ ] Неподдерживаемые MIME/output/combination отвергаются до отправки.
- [ ] Snapshot детерминирован и не изменяется через возвращённые коллекции.

**Миграция:** заменить provider-name checks на profile + execution requirements; обрабатывать unknown/unsupported вместо best-effort fallback.

## 5. PRM-002 — Native streaming и управляемый lifecycle

**Вход:** checked execution, context, explicit stream mode. Buffered разрешён только явным выбором; native required исключает sync подмену.

**Результат:** ordered typed events со stable message/part/tool identity, content deltas, usage и terminal status. Новый handle/эквивалент предоставляет stop/close и итоговый status после раннего прекращения чтения.

**Уточнение logical identity при реализации:** один локальный message ID на handle, source-declared part references для каждого Content entry; fragment offsets и provider IDs — отдельные понятия. Не угадывать references по соседству. Проверять nonblank/unique frame refs, стабильный part type/tool binding, отсутствие нескольких logical refs для одного tool ID. Неверный frame не меняет принятые content/usage/refs. Clone, consumer stop и terminal tool assembly сохраняют references; text fragments не склеивать ценой потери exact state/annotation bindings. В terminal/status refs соответствуют Result.Content и могут повторяться для fragments одного logical text part. Native/buffered canonical capture получает те же refs после проверки и один terminal исходного handle. Middleware наблюдает lifecycle этого handle, не создаёт второй assembler; проверить finalizer/capture preservation, cancellation и известный response вместе с sync error.

**Подтверждённые implementation-time regressions:** `ext/otelprompty/otel.go` пересоздавал handle для уже нормализованных events, из-за чего появлялась вторая identity/assembly и терялось authoritative terminal state/capture исходного handle. Sync error path также возвращал nil вместо известного response. Требуется наблюдение исходного lifecycle без reassembly; AAA проверяет тот же pointer/message ID, единственный source dispatch, original finalizer failure и сохранённые partial/usage. Отдельный sync fixture: invoker возвращает известный response и sentinel validation error → middleware сохраняет оба. Core observer ports остаются универсальными и optional, не зависят от конкретного tracing runtime. Buffered capture не должен записывать sync canonical terminal раньше stream identity; canonical closeout принадлежит одному handle после validation, включая required sink failure до/после dispatch.

**State:** created → streaming → ровно один completed/failed/canceled. До завершения итог pending; после доступны partial content, usage и provider outcome. Choice finish reason не закрывает transport: usage-only event может прийти позже.

Реализация и инварианты:

- Service/start/role/usage-only events без текста допустимы. Пустой chunk не равен пустому ответу.
- OpenAI: учитывать choice/tool index, запоминать index → identity; continuation без ID/name сохраняет принадлежность. Interleaved calls одной функции не сливаются по имени или соседству.
- Для native choice/tool correlation index должен реально присутствовать в SDK JSON metadata. Missing/null не равны `0`; отрицательный tool index и отсутствующий/nonzero/multiple choice отвергаются typed error до успешной assembly. Проверить параллельные streams одного клиента с одинаковыми call ID/index и разными names/args: оба initial frames приняты до продолжения, correlation остаётся request-local.
- Различать incremental args и полный snapshot; нельзя конкатенировать полные JSON snapshots.
- Для одной call не смешивать snapshot/delta representations между frames: первый непустой argument frame определяет режим. Identity-only frames не выбирают режим; одинаковые полные snapshots idempotent. Даже случайно валидный JSON после смешения не доказывает корректность correlation. Typed error и AAA для обоих направлений смешения.
- Call исполним только после завершения и validation; ambiguity/conflicting identity — typed error.
- Protocol/transport failure, refusal и incomplete output различены. EOF без требуемого terminal не success.
- Неизвестный provider finish reason не считать completed. Сохранить original reason, content и trailing usage при conservative incomplete outcome; transport completion и успешность provider output — разные состояния. Для OpenAI completed подтверждает только распознанный `stop`.
- Break/close/cancel освобождает transport/body и goroutines; после false от yield новых yield нет, status доступен отдельно.
- Consumer break отменяет producer, затем выполняет capture closeout без дополнительного yield и без whole-document finalizer. Уже полученная frame/capture error сохраняется вместе с cancellation. Close для running handle — nonblocking cancellation request; immutable terminal status фиксируется после unwind/closeout, не раньше. До потребления Close сразу отменяет created handle без dispatch. Caller cancellation не отключать для записи capture; failed closeout остаётся видимым в status/report. AAA включает break, concurrent Close/cancel, terminal capture failure и отсутствие повторной записи/dispatch.
- Нет автоматического повторного completion после partial output. SDK retry semantics описаны; повторенные deltas не маскируются.
- Определить момент dispatch и single-use semantics: получение stream handle само по себе не должно незаметно выполнить buffered запрос.
- Заменить неоднозначные Invoker/ResponseChunk/StreamerAdapter semantics, общий tool assembler и structured-stream consumer.
- Обязательны настоящие native transports Anthropic Messages, Gemini GenerateContent и Ollama chat в существующих adapters, помимо OpenAI. Reference-сценарии: ранняя выдача текста, incremental tool arguments где протокол поддерживает deltas, локальный/offline Ollama consumer. CLI/HTTP/batch consumer выбирает host, собственного UI нет. SDK chunk parser/stub и sync callback не являются transport.
- Capabilities по фактическому endpoint/model; streaming не обещает все kinds/events. Ollama tool support model-dependent. Snapshot arguments не превращать в выдуманные JSON deltas; ID/correlation использовать только подтверждённые протоколом, без name/adjacency guessing. Opaque state сохранять до response/execution-wire continuation либо fail-closed.

**Acceptance criteria (AAA):**

- [ ] Role-only → content → finish → usage-only → EOF: один terminal completed, usage учтён один раз.
- [ ] Interleaved calls с ID/name только в первом delta, включая одну функцию: ровно два правильно собранных calls без смешения.
- [ ] Ошибка после двух deltas: partial result + failed, без второго provider call.
- [ ] Cancel/consumer break: body закрыт, goroutines не остаются, canceled status доступен без нового yield.
- [ ] Преждевременный EOF/незавершённые args дают explicit error.
- [ ] Buffered result маркирован, сохраняет finish/usage/outcome, не проходит native requirement.
- [ ] Conformance suite проходит для каждого заявленного native profile.
- [ ] Каждый новый adapter: fake native transport с несколькими text/tool parts, interleaving где разрешён, late usage, refusal, transport/protocol break, consumer cancellation. Order/identity/state/outcome сохранены, usage не удвоен, unknown не стал zero; ровно один terminal, partial доступен после ошибки, Close освобождает transport, автоматического второго completion нет.

**Миграция:** заменить IsFinished на terminal contract, передавать stream mode и использовать assembler по identity.

## 6. PRM-003 — Provider state и полные результаты

**Вход:** raw provider response/events либо сохранённый response wire; destination profile и policy. **Результат:** ordered canonical parts, доступные reasoning summaries, annotations/citations, media output по capabilities, usage, typed outcome и opaque envelope.

**Envelope:** маркер формата, provider/endpoint/model-family scope, part association, opaque bytes/signatures, optional expiry. Payload интерпретирует provider module, core переносит и клонирует без потерь. Credentials исключены. Envelope не даёт доступа к скрытому reasoning; исправить вводящий в заблуждение комментарий ReasoningPart.

**Usage:** known/partial/unknown и presence счётчиков, delta/cumulative semantics, cache read/write и reasoning breakdown. Unknown не равен нулю; breakdown не суммируется повторно в total. Состав total задокументирован по provider semantics.

Derived counters складывать с проверкой nonnegative/platform range до arithmetic/conversion. Overflow → ErrUsage вместе с известным response и representable counters, без выдуманного total и replay. Checked client сохраняет partial result, возвращённый parser вместе с error; terminal capture отражает failure после dispatch. AAA покрывает positive-wrap суммы input counters, total overflow и prompt+completion overflow.

**Errors:** corrupt/unsupported format, incompatible destination, expired state, missing required continuation. Refusal, incomplete/truncated, completed и tool-call outcome различены; пустой content не уничтожает metadata/refusal.

Реализация:

- Gemini: обходить исходные parts вместо агрегирования Text()/FunctionCalls(); сохранить ordering/signatures/annotations.
- Gemini part с несколькими content variants не должен выбирать первый по порядку switch: ambiguous shape → typed invalid response. Поля, которые canonical mapping не сохраняет (code/function-response payload, media resolution/video metadata/display name), явно отвергать как unsupported вместо silent dropping. Supported incremental function arguments в native protocol events собирать через общий correlation-aware assembler, а не отвергать старым sync правилом; незавершённые PartialArgs/WillContinue не выдавать за complete sync response или допустимую persisted continuation. AAA отдельно проверяет incremental native сборку. Signed envelope остаётся required; optional signed state не восстанавливать как допустимую continuation. AAA проверяет mixed/unsupported response parts и ноль calls при таком payload в сохранённой continuation.
- Persisted Gemini codec принимает только однозначный JSON, который SDK восстанавливает без изменения keys/values: duplicate keys на любом уровне, case aliases, unknown fields, discarded null/zero fields и изменённая signature encoding → ErrProviderState до dispatch. Key order/whitespace не являются signed values; произвольные caller-owned keys внутри function args сохраняются, включая точные JSON numbers. Не исправлять malformed payload в permissive request.
- Проверять также фактический SDK transport encoding, не только DTO marshal. Если signed JSON number не сохраняет точное числовое значение после внутреннего SDK float conversion, continuation получает ErrProviderState до Translate/dispatch; не отправлять rounded args с прежней signature. Codec/wire по-прежнему хранит точные numbers без нормализации caller payload. AAA: actual SDK/local HTTP сохраняет представимые большие integers, decimal/nested args и signature; непредставимый integer/decimal/overflow даёт ноль calls во всех доступных checked modes. Profile override не создаёт SDK encoding capability.
- Проверка SDK boundary включает ingress: SDK может округлить signed function args ещё при response decoding. Не сохранять изменённый DTO как исходный signed envelope. Получить подтверждённый original payload до lossy decode либо fail-closed, если его сохранность подтвердить невозможно. AAA: actual SDK/local HTTP response с точным signed number → canonical/wire/state сохраняют исходное значение либо typed error, дальнейшая continuation с округлёнными args и прежней signature не отправляется. Outbound guard уже повреждённого DTO не является доказательством ingress fidelity.
- Ingress observation — invocation-local bounded bytes из одного response, без storage/queue/retry. Если используется копия public SDK/HTTP configuration, caller client/transport/headers не изменяются, auth/redirect/timeout policy сохраняются; endpoint по конфигурации не угадывается. WithResponsePayloadLimit задаёт positive byte bound; exact limit допустим, превышение не выдаётся за original signed payload. Raw signed float DTO без original source → typed error, точные caller-owned Number/integer значения остаются semantic input. AAA включает shared-client concurrency, original-source/SDK part association, malformed/ambiguous body, read failure/body Close, safe overflow error и отсутствие replay.
- Ошибка SDK response decoding/conversion после полного observed HTTP 2xx body возвращает статический ErrProviderState без исходного SDK error, body или signature, независимо от валидности JSON и возможности найти signature. Read/transport/host-policy causes сохраняются; одновременная cancellation/deadline сохраняет error identity отдельно от sanitized decode failure. AAA: signed/unsigned malformed JSON, неизвестная shape, numeric overflow, ниже/выше observation bound, sync/buffered, один dispatch, отсутствие raw values в error chain; read/cancel/timeout/auth и отрицательная body↔SDK association проверяются отдельно.
- Заполнить доступные usage/finish Gemini/Ollama; обработать supported Anthropic reasoning/signature blocks и OpenAI refusal/annotations.
- Создать response wire и response → next request projection; расширить execution wire, history/clone и error scratchpad paths.
- AddMessage/Clone/Normalize не теряют envelope, не объединяют signature-bound blocks.
- Persistence projection сохраняет state по явной policy; logging projection исключает raw state по умолчанию. Старые неподдерживаемые форматы — migration error, без legacy decoding.
- Logging/capture credentials проверять через явную host allowlist policy: штатная state-omission projection не является универсальным secrets filter для prompt/media/annotations/provider settings. AAA подтверждает отсутствие credential-bearing fields в одобренном log/capture output, unchanged отдельно разрешённый persistence source и incomplete/redacted capture без byte-exact replay claim.
- Reasoning effort/adaptive/budget/visibility проверяются конкретным profile; одно число budget не заменяет все provider modes.

**Acceptance criteria (AAA):**

- [ ] Alternating parts + signature + citation + partial usage → parse → response wire → restore → next execution wire → translate: порядок/opaque bytes идентичны, unknown не стал нулём.
- [ ] Изменение clone не влияет на оригинал; Normalize сохраняет part association.
- [ ] Incompatible destination/missing state → error до provider call.
- [ ] Logging исключает state/credentials; persistence подчиняется явной policy.
- [ ] Refusal без текста и truncated output сохраняют outcome/usage.
- [ ] Delta/cumulative/cache/reasoning counters не удваивают total.
- [ ] Valid JSON при incomplete/refusal не выдаётся как successful structured result.

**Миграция:** хранить новый response wire, использовать continuation projection, обновить обработку usage/outcomes; одного Content недостаточно.

## 7. PRM-004 — Responses, hosted tools, background и batch

**Статус:** обязательный выбранный scope по ответу владельца issue. Optional ports подключаются consumer по выбору; отсутствие production workload не отменяет реализации. Scheduler/daemon, job queue, хранение handles, dataset execution и IAM не добавляются.

### PRM004-R — OpenAI Responses

Отдельный adapter/profile от Chat Completions; не compatibility shim для всех providers. Continuation, hosted tools и background — три независимые capabilities, не одна общая Responses capability; web_search/file_search также проверяются раздельно. Независимый preflight проверяет unsupported каждого признака без I/O. Общие execution, profile, schema, usage, state, capture/redaction и error guarantees переиспользовать; provider SDK types не попадают в core.

**Continuation:** create → сохранить response identity и required state → следующий вызов с previous_response_id. Caller явно задаёт инструкции и tools следующего запроса; не предполагать наследование настроек. Reference-сценарий — многоходовое извлечение/уточнение без ручного восстановления provider state. Restore/clone/history сохраняют scoped identity; destination mismatch отвергается до dispatch.

**Hosted tools:** первая поставка ровно web_search и file_search, отдельные capabilities. Caller передаёт выбранные tools/settings и references уже подготовленного vector store. Сохранить typed call/result items, annotations/citations и coverage, не выдавать недоступные results за сохранённые. Hosted items не превращаются в local handlers. Создание corpus/vector store, собственный retrieval engine и local execution hosted tools вне adapter. Сценарии — ответ по внешним источникам и по host-owned vector store.

**Background:** submit → retrieve/status → terminal result, cancel где поддержан API. Queued/in_progress/terminal, failed/incomplete/canceled/unknown сохраняют provider semantics. Caller хранит handle и решает, когда inspect; допускается явно вызванный bounded Wait с context/deadline. Сценарий — длинный анализ/hosted search, переживающий HTTP lifetime consumer. Settings storage/retention передать явно; не обещать durability или отсутствие provider storage сверх API.

**Handle/errors:** secret-free provider/endpoint/account binding, remote identity, kind, observed state, необходимые continuation данные. Account scope — проверка совместимости binding, не IAM. Unknown submit после remote acceptance не означает not-executed: доступная identity → reconcile; иначе explicit unknown, без второго create. Cancel не rollback. Corrupt/foreign/expired/unavailable handles → typed errors; handle wire не содержит credentials/SDK client, runtime порты rebinding после restore.

**Acceptance (AAA):**

- [ ] Continuation create → response wire/handle → restore → next previous_response_id; новые instructions/tools явно принадлежат caller, source неизменен.
- [ ] web_search/file_search request settings/resources и typed call/result/citations/coverage сохраняются; hosted item не вызывает local handler; forbidden/unknown capability/combination → zero I/O.
- [ ] Handle round-trip, wrong destination/account binding, queued/in_progress/completed/failed/incomplete; cancel race, stale/unavailable response, deadline проверены.
- [ ] Timeout после remote acceptance → known identity/reconcile либо unknown; нет automatic resubmit/retry и ложного not-executed.
- [ ] Explicit retention/storage request mapping и diagnostics отражают ограничения, без обещания durable host storage.
- [ ] Working adapter + deterministic protocol/fault fixtures + runnable example; live credentials mode отдельно, непроверенная интеграция честно обозначена.

### PRM004-B — Offline batch

Обязательные provider transports: OpenAI Batch, Anthropic Message Batches, Gemini Batch. Profile конкретного batch endpoint/model проверяется до submit; unsupported/unknown не становится async fallback. Reference workload — offline классификация/извлечение из документов и model outputs для eval-корпуса. Dataset management, graders/experiments, queues и scheduling остаются consumer.

**Контракт:** submit batch, scoped provider handle, inspect status, cancel где поддержан, read per-item results. Caller item ID обязателен и уникален; provider correlation не зависит от порядка. Item success/error/refusal/incomplete/expired/canceled сохраняются только для доступных outcomes; неподдержанный исход не выдумывать. Usage presence и batch completeness отдельны от success всех items.

Files/upload/download, требуемые API, — optional transport port с caller-owned data/credentials/limits/egress; это не файловое хранилище. Restore handle требует rebinding; unknown submit не повторяется автоматически. Partial/failed download сохраняет уже прочитанные item results и отдельную retrieval completeness, не меняя подтверждённый remote execution status. Unknown execution показывать только при действительно неизвестном remote outcome. Caller retry failed items сохраняет original item lineage и новую attempt identity, а библиотека сама retry не запускает.

**Acceptance (AAA):**

- [ ] Все три adapters действительно submit/inspect/results и cancel где API поддерживает через protocol transport, а не возвращают synthetic local handles.
- [ ] Три caller item IDs; результаты в обратном порядке: success, provider error, expired/canceled где поддержано либо отдельный unsupported-outcome fixture. Все items связаны, completeness не подменяет общий успех.
- [ ] Duplicate input IDs до I/O; missing/duplicate result, unexpected correlation и partial download явно видны, без silent loss.
- [ ] Item refusal/incomplete и usage known/unknown сохранены; cached/reasoning breakdown не удваивает total.
- [ ] Foreign/stale handle, unknown accepted submit/cancel, read error и context cancel не дают blind retry или rollback claim.
- [ ] Small protocol/fault fixtures + runnable examples; большой платный batch не обязателен для приёмки, live integration только explicit с credentials.

**Миграция:** dedicated Responses adapter вместо Chat Completions assumptions; явно выбрать hosted tools и storage settings, сохранять scoped handles через wire, rebind transport после restore, самостоятельно планировать retrieve/recovery. Batch caller связывает результаты по item ID, хранит lineage, не полагается на порядок или batch completion как success всех items.

## 8. PRM-005 — Запись на provider boundary

**Вход:** optional sink, policy, required stages/accuracy, invocation identity и caller correlation. **Результат:** events/acknowledgements и diagnostics coverage/completeness.

**Stages:** canonical execution; translated request; transport request/response при инструментированном client; provider chunks до normalization; canonical parts/terminal. Translated DTO не wire bytes; redacted/truncated capture не byte-exact replay.

**Record:** invocation ID, physical attempt ID при наблюдаемости этого уровня, sequence, stage, adapter/profile/SDK-build identity, codec/media type, известные status/request ID/usage, schema digests, redaction/completeness markers. Sink получает разрешённую projection без mutable alias.

- Sync использует существующий generic ProviderAdapter wrapper. Native OpenAI stream получает hook перед нормализацией.
- Первый provider — OpenAI; unsupported transport coverage объявляется честно. Required unsupported stages отклоняются до dispatch.
- Скрытые SDK retries либо инструментируются отдельными physical attempt IDs, либо отключаются при внешнем attempt coordinator. Не выдавать logical invocation за один physical attempt.
- Durable ack допустим только по подтверждённой sink capability.
- Required sink failure до dispatch → вызов остановлен. После dispatch → сохранить known/unknown execution outcome; capture error не означает not-executed и не вызывает retry.
- Auth headers/credentials исключены; error bodies/raw output/opaque state проходят host policy. Не обещать недоступное reasoning.
- Crash до persistence → incomplete, без обещания записи всех полученных bytes.
- Hook не меняет request, не потребляет stream дважды. Backpressure/буферизация ограничены и задокументированы; cancel/failure не ломают lifecycle.
- Storage/blobs/retention и обязательный recorder не добавляются.

**Acceptance criteria (AAA):**

- [ ] Поле, добавленное Translate, есть только на правильном stage.
- [ ] Два physical attempts различимы либо required coverage отвергнута до вызова.
- [ ] Pre-dispatch sink failure → ноль calls; post-dispatch failure не вызывает повтор и не становится not-executed.
- [ ] Secrets из headers/error body исключены по policy; redacted/truncated/incomplete явно отмечены.
- [ ] Payload неизменен, stream читается один раз, correlation/sequence устойчивы.
- [ ] Без sink и без capture requirement обычные calls работают.

**Миграция:** canonical logging не считать provider capture; явно выбирать coverage и post-dispatch failure handling.

## 9. PRM-006 — Schema fidelity и native structured output

**Вход:** исходная schema/dialect, output/tool-input role, profile, guarantees, lowering policy, validator port. **Результат:** immutable compiled provider schema, source/translated digests, diagnostics с JSON pointers, guarantee level.

**Режимы:** strict fidelity сохраняет исходный контракт либо отказывает; explicit lowering допускает конкретные преобразования и обязательно проверяет финальный результат по исходной схеме. Успешный Go decode не является ни одной из этих гарантий.

- Заменить silent dropping Gemini и silent OpenAI normalization отчётом. Учитывать nested constraints, references/definitions, compositions, arrays, optional/required, missing/null, additionalProperties, numeric enum.
- Source schema неизменна. Optional non-null → required nullable меняет semantics; не называть lossless. После lowering null должен пройти именно исходный контракт.
- Запретить скрытый сетевой $ref fetch; dependencies/resolver предоставляет caller с явной policy.
- Определить поддержанный dialect и validator completeness. Если required validation невозможна, preflight error. Validate() доменного DTO — отдельная бизнес-проверка.
- Anthropic native OutputConfig.Format для подтверждённого profile; tools + output разрешены по capability combination. Дополнительно реализовать явно выбранный synthetic-tool output profile для Anthropic Messages endpoint/model с tool choice, но без подходящего native output capability. Это новый lower-guarantee contract, не legacy bridge, не silent fallback после provider failure и не обычный ForcedTool selection.
- Synthetic output: объявить dedicated output tool, извлечь единственные complete arguments и валидировать исходную canonical schema до success. Гарантия — validated received result, не native constrained decoding. Synthetic tool не исполняется external handler и не подменяет реальные tools. Имя задаётся prepared request/profile, collision проверяется до I/O; глобального magic output_format нет.
- Базовый compatibility profile допускает ровно один synthetic output call и запрещает реальные tools одновременно. Unsupported combination → preflight error без удаления caller tools. Forced choice плюс несовместимый reasoning mode → explicit incompatible profile, без скрытого отключения reasoning. Совместный tools/output режим требует отдельной capability/conformance, не входит автоматически.
- Пользовательский tool output_format не перехватывается по глобальному magic name; interpretation учитывает prepared request/profile.
- Fidelity распространяется на canonical tool schemas. Сохранять association/digests; финальные args проверять по исходной схеме до handler, registration не заменяет validation.
- Refusal/incomplete/schema mismatch/JSON decode error различены; автоматических repair/retry нет.
- Stream items до завершения — provisional, не окончательный success. Whole-document constraints, включая minItems/maxItems, проверяются при finalization.

**Acceptance criteria (AAA):**

- [ ] Numeric enum/minimum/unsupported reference → strict compile error с pointer до provider call.
- Для missing fragment/anchor origin использовать authoritative engine reference edges/physical locations. Допустим отдельный diagnostic-only probe после исходного отказа: кандидат JSON position не является evidence, пока engine не подтвердил active/reachable ref edge. URI/$id/dialect resolution и schema semantics остаются у существующего engine; annotation/example/default objects не становятся schemas, неиспользованные definitions не выдаются за источник отказа. Diagnostic copies/placeholders никогда не возвращаются validator или mapper/provider; исходные cause/source/resources и zero-network сохраняются. AAA охватывает source и explicit/transitive resources, escaped paths, local/remote fragments и anchors, scoped IDs, annotations/unreachable siblings, оба dialects и zero-dispatch.
- [ ] Разрешён lowering, значение ниже minimum/нет required поля, Go decode успешен → schema mismatch.
- [ ] Optional non-null преобразован в nullable → diagnostics и проверка оригинала.
- [ ] Source/digest неизменны, mutable alias отсутствует.
- [ ] Native Anthropic output + реальные tools сохраняются одновременно.
- [ ] Реальный output_format остаётся ToolCallPart в обычном tool request.
- [ ] Compatibility profile: valid JSON → original-schema validated result; invalid enum/required, refusal, truncation, wrong name, missing/multiple synthetic calls → distinct typed failed result. Collision и real-tools/reasoning conflicts → zero I/O; source tools/settings не меняются и synthetic handler не выполняется.
- [ ] Unsupported tool schema → strict preflight failure; invalid args после lowering не достигают handler.
- [ ] Refusal, length/incomplete и оборванный JSON не success и не обычная repairable validation error.
- [ ] Leading/repeated/trailing/missing comma в массиве отвергаются; ранний item не скрывает ошибку terminal/document.

**Миграция:** передавать policy/validator, обрабатывать отдельные outcomes; synthetic arguments/Go decode/provisional item не заменяют original-schema validation. Lower-guarantee synthetic-output profile выбирать явно, без fallback из native; обычный ForcedTool selection остаётся другим API.

## 10. PRM-007 — Cache controls и optional resources

**Вход:** profile, advisory/required policy, provider-scoped options, optional scoped handle. **Результат:** applied controls, accepted/unsupported/not-applicable/unknown disposition, diagnostics, known read/write usage.

- Заменить Type-only contract: implicit prefix caching, explicit block markers и cache resource — разные механизмы.
- Advisory не обещает hit; ignored hint виден в diagnostics. Required unsupported/unknown → preflight failure.
- Nil part policy означает наследование, explicit omission — отсутствие marker на этом block. После снятия advisory controls или выбора implicit prefix нельзя заново применить родительский marker. Omission не является provider cache bypass/delete. Portable contract/wire/clone и actual SDK fixtures должны сохранять это различие; source и diagnostics исходного intent не меняются.
- Signed thinking continuation проверяет effective policy каждого signed block: explicit part policy заменяет message default, nil наследует его. Валидный CacheOmit не добавляет controls и не меняет signature/data/text; message marker допустим только если signed blocks его явно не наследуют. Полностью shadowed default получает not_applicable без profile requirements; malformed policy shape проверяется даже для неиспользованного default. Реальные effective cache policies на signed thinking отвергаются до dispatch. AAA: actual SDK request сохраняет signed/redacted payload без cache_control, source wire неизменен; fully shadowed required TTL без profile knowledge проходит, inherited marker и malformed default дают ноль calls.
- Message CachePolicy — default для blocks, не самостоятельный SDK block. Если все top-level blocks явно переопределяют policy или content пуст, default получает not_applicable без profile/combination requirements и снимается в prepared clone. Если хоть один block наследует default, required проверки сохраняются. ToolResult сам является block: child overrides не отменяют marker его enclosing block. Malformed portable policy shape по-прежнему отвергается. AAA включает fully/partially shadowed defaults, nested tool-result semantics, unchanged source и actual SDK mapping.
- Выбранные cache mechanism/control keys участвуют в ForbiddenCombinations вместе с остальными requested features. Required conflict → typed cache/combination error до Translate/dispatch; участвующие advisory policies снимаются с unsupported disposition, независимые controls сохраняются. Уже снятые hints не создают конфликт. Validator mapper получает isolated policy/controls и не переписывает intent. AAA покрывает все checked modes, nested paths, control-key и cache/cache combinations, сохранность source и ноль calls при required conflict.
- Request controls остаются для поддержанных OpenAI/Anthropic/Gemini profiles, с actual mapping и отдельными conservative guarantees/disposition. TTL/retention/bypass provider-scoped; bypass не удаляет remote cache и не обещает hit rate/экономию. Request controls не объявляют CRUD resource.
- Обязательный lifecycle adapter — Gemini explicit context cache: create, get/inspect, update expiry/TTL, delete, handle binding в generation request. Сценарий — неизменяемый большой документ/инструкции и несколько независимых вопросов. Shared optional port не требует cache service для обычного запроса; unsupported operation → typed unsupported, без локальной имитации.
- Handle связан с endpoint/account binding, model, content/config identity и expiry, без credentials. Wire/clone/restore сохраняют scoped данные; host отдельно хранит handle, разрешает доступ и планирует cleanup. Account scope не IAM. Required/advisory usage request selection следует отдельным profile/port checks.
- Errors: foreign/expired handle, unsupported control, unknown create/delete outcome. Никакого hidden upload/recache; timeout reconcile через доступную identity, без слепого создания.
- Не переиспользовать cache между scope; secrets/raw content не попадают в keys/logs; reuse не заменяет внешнюю авторизацию.
- Host решает допустимость данных и удаление. Scheduler/application response cache в core не добавляются.

**Acceptance criteria (AAA):**

- [ ] Required TTL unsupported → ноль calls.
- [ ] Advisory marker у implicit-cache provider → честный disposition без выдуманного hit.
- [ ] Expired/foreign handle → typed error без recache/upload.
- [ ] Timeout принятого create/delete → inspect либо unknown без повтора по умолчанию.
- [ ] Gemini create → generation reuse → TTL update → inspect → delete работает через настоящий protocol adapter/fixtures; wrong-model/wrong-binding/expired handle даёт error до generation I/O, без hidden recache/upload. Source immutable, handle wire restore требует runtime rebinding; cancel не rollback.
- [ ] Read/write/unknown различены, total не удвоен.
- [ ] Resource scope выбран ответом владельца issue; Gemini lifecycle поставлен, unsupported operations/providers не имитируются. Request controls и resource lifecycle имеют разные capabilities/diagnostics и examples.

**Миграция:** заменить CachePolicy.Type явными policy/options; читать disposition, самостоятельно управлять ресурсами и не считать unknown zero доказательством cache miss.

## 11. Независимый аудит: подтверждённые ошибки

Отдельный субагент проверил core structured output/tool execution, OpenAI streaming, mediafetch и выборочно остальные adapters. Родительский агент прочитал код и воспроизведения. P0 не обнаружены; ниже четыре P1 и один P2. Это ограниченный аудит, не доказательство отсутствия остальных ошибок.

### AUD-01 / P1 — Выполнение tool вне execution scope

**Код:** `tool_orchestration.go:55`, `:71`; `tool_binding.go:163`. ValidateToolCall проверяет общий registry; membership в exec.Tools перед handler не проверяется.

**Repro:** execution разрешает только lookup, registry содержит delete_all, модель возвращает delete_all с args `{}`. Фиктивный handler ставит флаг; фактического удаления в тесте нет. Результат: `destructive_handler_invoked=true err=<nil>`.

**Исправление:** до side effects проверить весь batch относительно execution-scoped allowlist и ForcedTool, args и call identity. Empty allowlist запрещает вызовы; общий registry не является разрешением. Непустые IDs должны быть уникальны; допустимость отсутствующего provider ID определяется явным profile и безопасной correlation, не универсальным запретом для всех providers. Проверка scope — локальный contract check, не IAM.

**AAA:** registry содержит lookup/delete_all, execution разрешает lookup, ответ содержит оба → typed error, ни один handler не вызван. Дополнительно empty allowlist, mismatch ForcedTool, unknown tool, duplicate nonempty IDs и profile без native IDs. Новый scope gate должен действовать и через ExecuteWithToolValidation.

**Связь:** PRM-001/006, обязательное исправление до release.

**Contract-first уточнение ID-less calls:** explicit capability `tool_name_correlation` в requirements и effective profile допускает correlation по имени только для complete calls с уникальным именем во всём batch. Checked adapter должен иметь actual name-correlation port; override не создаёт mapping. Helper проверяет profile-bound diagnostics/provenance/snapshot и supported checks до handlers; unknown/unsupported/неподтверждённая correlation → typed scope error. Не создавать фиктивные provider IDs. Повтор имени с ID-less call (включая смешанный ID/ID-less batch) неоднозначен и отвергается целиком. First mapper — существующее name-preserving SDK translation; другие adapters не получают этот capability автоматически. Custom invoker отвечает за правдивость supplied checked diagnostics; это не IAM/криптографическая аттестация.

### AUD-02 / P1 — Ложная ошибка structured stream на control chunk

**Код:** `stream_structured_output.go:56`, `:85`; `adapter/openai/openai.go:573`.
Пустой Content служебного события передаётся в strictTextPartsFromContent и вызывает ErrEmptyTextResponse.

**Repro:** chunk с `{"value":1}`, затем `IsFinished:true, FinishReason:"stop"` без Content → объект выдан, затем ложная ошибка. Начальный role-only chunk останавливает поток ещё до текста.

**Исправление:** разделить data/control events, сохранить terminal/usage; пустоту проверять на уровне завершённого ответа. Non-text content по-прежнему проверяется согласно выбранному output contract.

**AAA:** role-only → JSON deltas → finish → usage-only → EOF → ожидаемые items без ложной ошибки и один terminal. Отдельно empty stream, отсутствие terminal, truncated JSON, cancel и early break.

**Связь:** PRM-002/006, обязательное исправление.

### AUD-03 / P1 — Потеря tool-call identity в OpenAI stream

**Код:** `adapter/openai/openai.go:581`; `tool_args.go:34`, `:73`.
Adapter отбрасывает index и не восстанавливает ID/name следующего delta; GlueToolCallArgChunks объединяет только соседние calls с непустым одинаковым ID.

**Repro через локальный SSE и реальный SDK:** initial delta `index=0,id=call_1,name=lookup,args=""`; continuation `index=0,args={"x":1}` без ID/name. После Glue два parts: первый с ID/name без args, второй с args без identity; ошибки нет.

**Исправление:** request-local state по candidate/tool index, stable identity и assembler для interleaved deltas; конфликт/неоднозначность не угадывать. Определить delta/snapshot и completed-call semantics.

**Дополнение проверки при реализации:** обратная связь provider ID → index также обязательна. Одинаковый ID у разных indices может незаметно схлопнуть две calls в одну валидную `{}`; отвергать typed error до успешной materialization. Conflicting names/snapshots и одновременно Args/ArgsChunk также дают typed errors без caller values в diagnostics; равенство двух representations не разрешает legacy shortcut. AAA через реальный SDK и локальный HTTP body: повтор ID на другом index, break/cancel/Close с непрочитанными deltas, read failure после двух deltas; body закрыт, один dispatch, partial/status сохранены, нет yield после consumer stop.

**AAA:** два interleaved calls одной функции, identity только в initial deltas, JSON разрезан произвольно → два правильных calls, без смешения/повтора. Проверить conflicting identity, malformed/incomplete args, cancel, параллельные streams и отсутствие общего mutable state.

**Связь:** PRM-002, обязательное исправление.

### AUD-04 / P1 — Обход HTTPS-only через redirect

**Код:** `mediafetch/fetch.go:41`, `:51`, `:58`.
Начальный URL проверяется на https, DefaultClient.Do автоматически следует redirect на http.

**Repro:** локальный HTTPS server возвращает redirect на локальный HTTP server с MIME image/png. Результат: `internal_hit=true data="internal-secret" err=<nil>`. Секрет — строка локальной fixture.

**Исправление:** HTTPS проверяется на каждом redirect до следующего запроса. Инъекция client/redirect policy на instance вместо обязательной мутации глобального DefaultClient; не менять caller client и не ослаблять его CheckRedirect. Сохранять redirect limits/cancel/body limits.

Запрет private IP не заявлен нынешним контрактом и не навязывается универсальной библиотеке. Allowlist, DNS, proxy и egress policy принадлежат caller; библиотека предоставляет injection point и соблюдает собственный HTTPS-only invariant.

**AAA:** HTTPS→HTTP → errors.Is(ErrUnsafeScheme), HTTP handler ни разу не вызван. HTTPS→HTTPS работает, когда разрешено caller policy; caller denial сохраняется. Несколько redirects, limits, cancellation и независимые fetcher instances покрыты.

**Дополнение проверки при реализации:** `MaxBodySize = MaxInt64` переполнял `maxBytes+1` в чтении ограниченного body и возвращал пустые bytes без ошибки для непустого ответа. Исправить без произвольного глобального потолка: caller-owned positive limit, exact-limit success, one-byte excess → ErrBodyTooLarge, без overflow. Добавить постоянные AAA fixtures на exact/over/default/int64 boundary и сохранить read/cancel errors.

**Связь:** отдельное исправление существующего media helper, обязательное до release; не новая инфраструктурная подсистема.

### AUD-05 / P2 — Принятие синтаксически неверного JSON array

**Код:** `stream_structured_output.go:227`.
Parser пропускает commas без состояния separator и принимает следующий объект без обязательной запятой.

**Repro:** `[{"value":1}{"value":2}]` и `[, {"value":1},,]` возвращают items и завершаются без ошибки.

**Исправление:** состояния expect-value/expect-comma-or-end; reject leading/repeated/trailing/missing comma. Уже выданные provisional items не отзываются, но final status обязательно failed.

**AAA:** table-driven fixtures `[]`, `[{}]`, `[{},{}]` и все четыре invalid separator случая; separators/whitespace разделены между chunks. Final success только для корректного документа.

**Дополнение проверки при реализации:** ошибки incremental parser должны завершать тот же handle как failed, а не canceled через остановку consumer. Сохранить source cleanup, единственный terminal/capture и композицию исходной schema validation. Неверный JSON сохраняет typed decoder cause; доменный `Validate()` сохраняет исходную error identity и не классифицируется как синтаксическая ошибка. Известный refusal/incomplete не разбирается как успешный JSON, последующий usage сохраняется. Обычный consumer break по-прежнему canceled.

**Связь:** PRM-006; включить исправление в этот task.

### IA-05 / P1 — Malformed Gemini response раскрывается в SDK error

Независимый повторный аудит воспроизвёл HTTP 200 signed JSON с trailing comma: SDK возвращает error с полным private text/signature. Sanitization, требующий успешно найти signature в malformed JSON, пропускает такую ошибку. После полного observed HTTP 2xx body SDK decode/conversion failure должен возвращать статический ErrProviderState без raw SDK cause. Сохранить отдельно context cancellation/deadline identity и исходные transport/read/host-policy errors; один dispatch, без replay. Постоянные AAA через настоящий SDK покрывают signed/unsigned malformed body, numeric overflow, bounds и sync/buffered.

### IA-06 / P1 — Некорректная response shape вызывает SDK panic

Постоянная IA-05 regression дополнительно воспроизвела panic SDK conversion для валидного JSON `{"candidates":"private-response"}` после HTTP 200/EOF. На этом уже подтверждённом response-conversion boundary возвращать typed safe failure без panic value/raw body. Не скрывать panic caller transport до полного observed successful response и не заменять SDK собственным parser/validator. AAA: actual SDK malformed shape в sync/buffered, nil successful result, ErrProviderState, один dispatch; отдельно caller transport panic не становится provider-state error.

### Evidence и ограничения

Субагент успешно запустил:

- `go test ./...`
- `go test ./adapter/openai/... ./adapter/anthropic/... ./adapter/gemini/... ./adapter/ollama/...`

Регрессии воспроизведены standalone программами вне репозитория: `go run /private/tmp/prompty-critical-audit.go`, `go run /private/tmp/prompty-tool-scope-audit.go`, `go run /private/tmp/prompty-openai-audit.go`. Сценарии полностью описаны выше; при реализации превратить их в постоянные AAA regression tests, не зависеть от сохранности /private/tmp.

Baseline tests проходят, хотя эти сценарии ошибочны. Production-provider requests, полный race-аудит и fuzzing при подготовке ТЗ не выполнялись. Отсутствие проверки finish outcome в sync structured output подтверждено чтением кода и покрыто требованиями PRM-003/006; это не отдельно воспроизведённый P1. Потери state/schema fidelity описаны как контрактные gaps, а не дополнительные подтверждённые критические находки.

## 12. Общая приёмка

### IA10 / P1 — Ollama SDK argument precision на ingress

Исходный actual SDK/local HTTP repro: аргумент id 9007199254740993 до adapter callback округлялся до 9007199254740992. Parent correction реализована: ChatClient/NewHTTPChatClient сохраняют Number до SDK conversion, SDK floats без source proof отвергаются; outbound history и shared assembler/DTO dynamic decode тоже Number-preserving. Постоянные AAA fixtures проверяют sync/native/buffered, nested numbers/long decimals/1e1000, response wire → actual next HTTP request, bounded frames, safe errors и zero handler execution для SDK loss. Capture не выдаётся за original wire. IA10 требует финальных all-module gates и двух независимых перепроверок; parent evidence не означает окончательную приёмку.

- [ ] PRM-001–007 и все пять выбранных направлений обязательны и полностью отражены в матрице implementation/evidence. Optional означает consumer opt-in, не deferral. Прежние backlog/rejected rows пересмотрены по ответу; промежуточный MVP не принимается как завершение.
- [ ] AUD-01–05 исправлены, воспроизведения стали постоянными AAA tests.
- [ ] Public contracts, wire schemas, adapters, helpers, examples и godoc согласованы; legacy обходы удалены.
- [ ] BYOT/dependency boundaries сохранены, обязательные SDK/infra integrations в core не появились.
- [ ] Fake transports проверяют dispatch, cancellation, terminal, retry/attempt coverage и zero-call preflight без платных API.
- [ ] `make lint` и `make test` проходят во всех модулях и generator fixtures; Makefile включает race checks.
- [ ] Заявленный provider profile имеет conformance evidence; unit fixture не выдаётся за live проверку endpoint.
- [ ] Работающие adapters, protocol/fault-injection tests и runnable examples поставлены для каждого выбранного provider. SDK/API/model evidence фиксируется в conformance документах, не через список номеров в этом ТЗ. Live checks отдельно и explicit; отсутствие credentials означает непроверенную интеграцию, не successful test и не разрешение заменить adapter заглушкой.
- [ ] Migration guide показывает точные новые API/semantics и удалённые shortcuts, изменения сохранённых форматов.

### IA16 / P1 — Generation-only options блокировали reconciliation

Parent-confirmed repro: Responses Get/Cancel завершались model_options unsupported
до I/O, если корректный generation ModelOptionsSchema требовал max_tokens. Это
проверка нового completion, которого read/cancel operation не создаёт. Такие же
вызовы generation preflight найдены в batch inspect/cancel/results и cache handle
operations. Исправление: общий adapter.PreflightOperation проверяет полный scoped
profile, capabilities/combinations и snapshot, но не выдумывает generation options.
Generation Create/Submit сохраняют полный прежний gate. Cache-content Create также
не является generation: PreflightInputOperation сохраняет content/tools/state/MIME
checks, запрещая generation settings/output intent без выдуманных defaults;
original output/tool contracts и handle bindings остаются обязательными. Snapshot
включает исходный generation schema, не урезанную копию profile. SDK regressions
покрывают Responses, три batch providers и Gemini cache lifecycle; shared tests
проверяют generation rejection, override/binding, snapshot/clone и forbidden
combinations. Эта correction требует финальных независимых audits и не закрывает
расширенную conformance сама по себе.

### IA11 / P2 — Cache expiry между preflight и dispatch

Подтверждённый local SDK repro: валидный handle истекал во время capture callback либо паузы consumer после StreamStart, но generation всё равно отправлялась. Create/update также отправляли уже прошедший абсолютный expiry после callback. Parent correction: PreparedRequest сохраняет отдельный snapshot handle и повторно проверяет binding/expiry непосредственно перед dispatch во всех modes; lifecycle повторно проверяет absolute expiry после capture. AAA TestCacheReuseExpiryAtDispatch и TestCacheAbsoluteExpiryAtMutationDispatch требуют typed error, ноль provider calls и один pre-dispatch capture terminal, без unknown mutation/retry/recache. Истечение во время remote call не исключается: локальная проверка не обещает remote lease или rollback. Финальные независимые audits всё ещё обязательны.

### IA12 / P1 — SDK JSONL скрывает scanner error: integration risk

Чтение установленного SDK подтвердило: Message Batches JSONL Stream.Next прекращает
итерацию при scanner failure, но Stream.Err возвращает только decode error и не
scanner.Err. При прямом переиспользовании такого reader большая line или обрыв
может превратиться в «успешную» неполную загрузку. Это dependency integration risk,
не утверждение о ранее существовавшем batch transport prompty: до этого checkpoint
batch transport отсутствовал. Реализация Results использует bounded original-line
reader поверх того же SDK dispatch/auth, видит EOF/read/close errors, сохраняет
prefix и known remote status отдельно от download completeness. AAA покрывают
line больше scanner capacity, caller line limit, malformed suffix и реальный
HTTP Content-Length/EOF mismatch. Expanded conformance и финальные независимые
аудиты остаются обязательными; SDK semantic JSON не объявляется HTTP bytes.

### IA13 / P1 — Results зависел от истёкшего generation cache

Local SDK repro: cache действителен при Submit, истекает после remote acceptance,
batch завершён, но Results возвращает ErrCacheResourceExpired до Get. Причина —
повторное использование generation preparation для чтения уже созданного output.
Correction: все batch adapters используют отдельные PrepareBatchResultItem /
ParseBatchResultItem без outgoing request и повторного provider schema lowering.
Проверяются destination/profile, results capability, исходный execution digest,
original schemas и ForcedTool selection; generation-only leases не продлеваются
и не воспроизводятся. AAA проверяют чтение после expiry, original minimum/enum,
неверный forced choice и zero Translate/Execute. Тот же expired input по-прежнему
запрещён для нового Submit без I/O/recache. Final audits остаются обязательными.

## 13. Release и closeout

Полный объём выпускается через **`make release-break`**: меняются execution/result/stream/schema/cache contracts. Обратную совместимость не сохранять.

`make release-patch` допустим только для отдельно выделенного несущественного исправления без смены публичного контракта; им нельзя выпустить и закрыть весь task37. Команды запускаются после реализации и приёмки, не при подготовке ТЗ.

После полной реализации выбранного scope и closeout закрыть issue #4. Создание ТЗ/дочерних задач или промежуточный MVP недостаточны. Ответ владельца не разрешает deferral пяти выбранных направлений, provider calls, публикацию или закрытие; релиз/комментарий closeout/закрытие требуют отдельного разрешения после приёмки.

В комментарии авторам issue обязательно сообщить, что изменить в их коде:

1. Заменить name-only capability checks на profile/requirements и unknown/unsupported handling.
2. Перейти на новый stream API, close/terminal status и correlation-aware tool assembler.
3. Сохранять новый response wire/envelope, пользоваться continuation projection, учитывать unknown usage.
4. Выбирать strict/lowering policy и validator, обрабатывать refusal/incomplete, проверять tool args по исходной schema.
5. Заменить Type-only cache hints на provider-scoped controls и проверять disposition.
6. Подключать capture sink к нужным stages и обрабатывать post-dispatch ошибки без слепого retry.
7. Перейти на dedicated Responses adapter/явные hosted tools/background settings, scoped batch/cache handles и caller item IDs; хранить/планировать inspect/retry/cleanup у caller, rebind transport после wire restore, не обещать API за пределами поставленных providers. Synthetic-output profile выбирать явно и обрабатывать его lower guarantee.
8. Передавать execution-scoped tools, обновить media client injection, удалить обходные решения для исправленных streaming ошибок.
9. Обновить старые сигнатуры и сохранённые форматы вручную: legacy compatibility нет.

Дать ссылку на task37, implementation, проверки и migration guide с точными вызовами финального API. На этапе написания ТЗ issue не закрывать и сообщение авторам не публиковать.

## 14. Внешние основания

### Дополнительные подтверждённые находки реализации

- **IA07 / P2 — CPU amplification диагностики ссылок.** Проверка кода
  `schema_reference_probe.go` и независимое воспроизведение показали повторную
  компиляцию всего документа на каждую ссылку: небольшой отклоняемый документ
  с тысячей отсутствующих локальных ссылок занимал почти минуту. Устранить
  повторное сканирование/валидацию полного набора ресурсов без собственного
  URI resolver, произвольного лимита количества ссылок или потери source pointers.
  Acceptance: permanent scale fixtures для local/remote, valid+invalid в разных
  порядках, transitive/scoped resources и ref-подобных annotations; указатели
  точны, source/resources неизменны, сеть и provider не вызываются. Временная
  диагностическая схема не должна попасть в successful cache или стать validator.
  Ускорение одного воспроизведения само по себе не закрывает amplification.
- **IA08 / P2 — потеря origin из-за enum data.** Два различных значения
  `enum`, содержащих поле `$ref`, превращались в одинаковый placeholder;
  диагностическая схема становилась некорректной и теряла реальный pointer
  `/properties/a/$ref`. Сохранять различие и равенство исходных значений в
  диагностических копиях. Acceptance: enum/const/default/examples cases
  для обоих поддерживаемых dialects, exact origin активной schema edge,
  исходная cause сохранена; ref-подобные данные сами не становятся schema edges.
  Финальную достижимость и resolution определяет подключённый schema engine.

- **IA09 / P2 — данные annotations ошибочно проверяются как schema.** Легальные
  `examples:[{"$ref":"first","type":"not-a-schema-type"}]` либо
  `enum:[{"$ref":"first","type":42}]` обнуляли указатель реальной ошибки
  `/properties/a/$ref`: non-reference failure одного generic candidate прерывал
  всю диагностику. Acceptance: inconclusive candidate восстанавливается без
  изменений, не скрывает остальные origins, не выдаётся за валидную schema;
  окончательную достижимость проверяет engine. Обе dialects, сохранность cause,
  исходных данных, zero provider/network и реально невалидный referenced
  extension subtree покрыть постоянными регрессиями.

Все находки включены в обязательную матрицу. Исправления проходят полный lint/test
и повторные независимые проверки полноты и ошибок на одном конечном snapshot.
Библиотека остаётся универсальной, независимой и в своих границах; clear break
сохраняется. Release guidance исходной задачи действует: `make release-patch`
для несущественных изменений, `make release-break` для существенных. Closeout:
после реализации закрыть issue и явно сообщить авторам, что изменить в коде;
публикация/закрытие требуют отдельного разрешения, черновик не считается отправкой.

- [Claude structured outputs](https://platform.claude.com/docs/en/build-with-claude/structured-outputs): native output_config.format и сочетание с tool use; конкретная поддержка задаётся profile.
- [Gemini thought signatures](https://ai.google.dev/gemini-api/docs/thought-signatures): state связан с parts и переносится по правилам endpoint.
- [OpenAI streaming](https://developers.openai.com/api/docs/guides/streaming-responses): отдельный event/lifecycle contract.

Источники подтверждают upstream механизмы, не корректность нынешних adapters. Реализация сверяет provider docs с закреплённым SDK и conformance fixtures.
~~~~~~~~
