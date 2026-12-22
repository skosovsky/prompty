---
id: 0045
title: "Исправления по итогам проверки публичных контрактов"
status: done
priority: low
created: 2026-10-07
---

# Исправления по итогам проверки публичных контрактов

## Зачем

Устранить дефекты, обнаруженные при ревью.

## Что сделать

Сверить публичные контракты с реализацией и результатами приёмки.

## Критерии готовности

Закрытие критериев отражено в docs/task45-acceptance.md.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит 9f91f2c](https://github.com/skosovsky/prompty/commit/9f91f2c7cc63c5f66fb860df4bdd37e4e8c6a245).

Прежний путь `.cursor/tasks/task45-prompty-review-remediation.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Task 45 — prompty: устранить дефекты и завершить ревью публичных контрактов

Статус: **выполнено**. Дата: 2026-10-07. База: `085b18ec558aa8310eadabfcfe418f3223b19e2f`.

## Результат ревью

Архитектурную основу сохраняем: независимая библиотека материализации prompts и checked provider execution, BYOT, отдельные SDK-модули, явные порты и отсутствие скрытых retries. Переписывать всё в агентский framework не требуется. При этом реализация требует исправлений: **19 основных подтверждённых дефектов — 1 P1 и 18 P2**. Дополнительно подтверждён **P3** для typed-nil в публичном raw Ollama decoder. Он не достижим из штатного внутреннего streaming-пути.

Ревью выполнено восемью субагентами: core/binding; streaming; schema/tools; OpenAI/Anthropic; Gemini/Ollama; registries/resources; capture/OTel/budget; architecture/docs/codegen/release. Ниже — единый план и полный реестр наблюдений по областям. Проектные решения в приложениях пересекаются и **не являются дополнительным количеством багов**.

Clean break, удаление legacy API и реорганизация разрешены. Изменения контрактов делать Spec-First; не оставлять совместимые aliases и silent fallbacks только ради старого API. Этот документ ставит задачу: production-код в ходе ревью не менялся.

## Обязательные исправления

Для каждого пункта подробные файл/строки, воспроизведение, исправление и AAA acceptance приведены в соответствующем приложении. Строки относятся к указанному SHA.

| ID | Приоритет | Проблема | Критерий результата |
|---|---|---|---|
| A1 | P1 | release захватывает untracked-файлы и публикует посторонние tags | Изолированная подготовка, только ожидаемые файлы и refs |
| A2 | P2 | failed release оставляет detached HEAD и stale tag | Сохранён checkout, явное восстановление/сверка публикации |
| A3 | P2 | codegen нормализует разные имена в один файл, затирает типы | Коллизии обнаружены до записи, корректный consumer компилируется |
| CORE-F01 | P2 | вложенные PartialVariables разделены между clone и plan | Независимое владение JSON maps/slices с точными числами |
| CORE-F02 | P2 | range/with поля ошибочно считаются root variables | Корректное разрешение областей видимости шаблона |
| CORE-F03 | P2 | empty-recipe fallback подавляет ValidateSchema | Ошибка сохраняется, registry не вызывается |
| S-F01 | P2 | пустой fragment ломает structured streaming | Пустой fragment допустим; пустой документ проверяется в конце |
| S-F02 | P2 | trailing usage переписывает finish/outcome | Incomplete/refusal не становятся completed через metadata |
| S1 | P2 | schema inference проверяет shadowed поле до dominance | Schema строится только по реально выбранным JSON fields |
| S2 | P2 | strict mapper сравнивает числа лексически | Exact decimal equality при неизменных byte digests |
| OA01 | P2 | OpenAI Chat developer преобразуется в system | Роль сохраняется или явно отклоняется профилем |
| OA02 | P2 | Chat inline PDF без filename/MIME data URI | Полное wire-представление по документированному протоколу |
| AN01 | P2 | Anthropic sync доверяет SDK coercion текста/usage | Проверка исходных consumed fields до успешного результата |
| GO-F01 | P2 | Gemini/Ollama sync принимают чужую роль, Ollama теряет images | Sync/native parity; unsupported content явно отклоняется |
| R01 | P2 | HTTP ID с percent escapes превращается в URL syntax | Разные логические ID не alias; корректная Path/RawPath |
| R02 | P2 | HTTP read на границе 1 MiB подавляет read error | EOF/oversize/cancellation различаются без потери ошибок |
| R03 | P2 | inflight capture заполняет cache после Evict старым поколением | Новые callers получают новую generation |
| R04 | P2 | Git Fetch возвращает stale bytes при отмене | Cancellation никогда не становится успешным stale read |
| O-F01 | P2 | sync capture пишет transport для известной cancellation | Общая доказательная классификация причин |
| GO-F02 | P3 | typed-nil в raw Ollama ParseStreamChunk вызывает panic | Typed error либо удаление legacy публичного decoder |

P1 release подтверждён только на disposable локальных git-репозиториях и bare remote. Утечки реальных файлов или публикации в GitHub в ходе проверки не происходило. Malformed-provider fixtures подтверждают нарушение checked boundary, а не утверждение, что обычный провайдер всегда присылает такой ответ.

## Границы библиотеки и решения по спорным местам

- **Оставить в prompty:** prompt templates/materialization, BYOT binding, schemas, canonical messages/execution, проверку provider projection, transport stream lifecycle, opaque state fidelity, explicit cache/batch/remote response operations, source snapshots и минимальные порты capture/observation.
- **Оставить на стороне toolsy/host:** registry зрелого tool runtime, approval/auth/effect policies, parallel fanout, retry, rollback, compensation. В prompty допустим optional one-shot helper и caller-owned ToolInvoker; зависимость core от toolsy не нужна.
- **Оставить в contexty/memy/host:** сборку conversation, retrieval/memory, summarization, persistence и product context policy. Request-local remove-only budget допустим в prompty; определить его границу с contexty и переименовать contextx при необходимости.
- **Оставить в routery/host и metry:** routing/reconciliation/retries и pricing/meters/aggregation. Prompty сообщает честные outcomes, unknown usage и logical observation; не выдумывает physical attempts.
- **Оставить в harness/service:** agent loops, checkpoints агентского запуска, Ask/Plan/Action, UI, фоновые workers и cache renewal. Текущий recipe checkpoint описывает materialization и не становится универсальным agent state.
- **Executor scratchpad:** предпочтителен one-shot result + явный feedback builder у хоста; допускается optional serial helper с понятным владением. Не добавлять скрытый loop, mutex scheduler или retry policy. Окончательное решение зафиксировать в контракте до рефакторинга.
- **Fallback:** убрать подавление validation/cancellation; stale Git разрешать только явной политикой с видимой freshness/error. Heuristic tokens обозначить как approximation; не использовать как гарантию model window. Стандартный OTel global tracer fallback и conservative opaque-state protection сохранить.
- **Упрощение:** удалить неиспользуемые ToolHandler/toolInvoker.name и misleading ExecuteWithToolValidation alias; объединить повторяющиеся validated paths. Не удалять clone/state/precision safeguards ради числа строк. Оптимизации cloning, streaming accumulation и pools требуют benchmark, а не предположения.

Для всех остальных необычных мест в приложениях записать решение `оставить / изменить / удалить`, обоснование и ссылку на spec/test. Не откладывать реестр без решения. Для performance-гипотез результатом может быть benchmark и обоснованное сохранение реализации.

Отдельно, без завышения серьёзности: mutating injected schema compiler нарушает его read-only contract — это consistency/hardening (S3); model alias/snapshot equality пока проектное решение, не доказанный дефект native Responses; symlink в доверенном file/Git tree не объявляется sandbox escape, поскольку sandbox не обещан; panic недобросовестного callback не объявляется ошибкой обычного выполнения.

## Документация и публичный API

- [x] Исправить README basic_chat: текущая команда из root не находит manifest; дать рабочую команду/cwd или embed.
- [x] Сделать прямой BYOT quickstart исполнимым; manifest/codegen показать как optional workflow с полным config/input.
- [x] Убрать неподтверждённое общее zero-allocation обещание; указать измеряемый путь/benchmark.
- [x] Обновить doc.go и index актуальных contracts; historical task docs пометить superseded, не копировать противоречащие нормы.
- [x] Добавить таблицу ownership/concurrency: immutable snapshot, mutable DTO, serial executor, single-consumer stream, Close как cancellation request, cache/registry lifecycle.
- [x] Развести requested model/observed model, endpoint/profile evidence, native/buffered/raw/checked guarantees, supported events и реальные ограничения media/schema.
- [x] Явно описать cancellation ≠ rollback; unknown remote outcome; caller retries/reconciliation; usage unknown ≠ zero; estimate ≠ tokenizer truth; retention cap ≠ transport memory cap.
- [x] Уточнить capture privacy/errors, callback backpressure, payload/failure retention; host-owned egress, auth и source trust.
- [x] Исправить Git/HTTP JSON-support и environment fallback comments, Ollama setup/auth, устаревшие OTel test comments и naming из приложений.
- [x] Синхронизировать module inventory/go.work/Makefile/CI, добавить explicit generated consumer и regeneration diff.
- [x] Проверять publishable module graph с GOWORK=off; определить поддерживаемые release platforms и major-version import migration.

## Порядок реализации и приёмка

1. **Контракты:** утвердить ownership, stream event-shape/finish, schema numeric equality, source generation/cancellation, raw API invalid-input policy, release transaction. Обновить существующие normative docs, не заводить параллельный стандарт.
2. **Release + codegen:** A1–A3. Release тестировать исключительно на disposable local bare remotes; никаких настоящих tags/push в acceptance.
3. **Core/schema:** CORE-F01–03, S1–S2 и осознанное решение S3. Regression по public API, BYOT и точным числам.
4. **Streams/adapters:** S-F01–02, OA01–02, AN01, GO-F01–02. Одинаковые valid/malformed fixtures для sync/native/buffered; сохранить partial evidence и ровно один terminal.
5. **Sources/observation:** R01–04, O-F01. Для cache race использовать channels, не timing sleeps; не выполнять remote retries ради исправления diagnostics.
6. **Упрощение/API/docs:** пройти весь отдельный реестр приложений, убрать legacy по принятым решениям, обновить examples/migration и CI.

Definition of done:

- [x] Все 19 основных дефектов и P3 закрыты regression tests (AAA: Arrange–Act–Assert), с valid-path controls и negative cases.
- [x] Диагностические тесты ревью, которые утверждают текущее ошибочное поведение, переписаны на ожидаемый контракт; их прежний PASS не считается исправлением.
- [x] Нет silent validation/schema/media/cancellation fallback и ложного completed/known результата в исправленных путях.
- [x] Независимость библиотеки и BYOT сохранены; новая зависимость от соседних библиотек не требуется.
- [x] Все design items получили явное решение; спорные утверждения не повышены до багов без доказательства.
- [x] `make lint` и `make test` прошли по всем модулям, включая generated consumer; deterministic regeneration проверена.
- [x] Publishability проверена отдельно с GOWORK=off; release failure/recovery не трогает пользовательский checkout.
- [x] Docs/examples соответствуют новому API; актуальные guarantees и ограничения доступны из README/GoDoc.
- [x] Provider protocol claims отделены от live conformance. Offline suite не называется сертификацией живых моделей.

## Что проверено в этом ревью

- `make lint`: **PASS**, 12 модулей, 0 issues; предупреждение о deprecated exhaustruct (переход на exhaustruct_v5 — maintenance).
- `make test`: **PASS**, весь workspace из 12 модулей и explicit generated consumer, с `-race`; пакеты без тестов отмечены в логе. В логе нет cached результатов. Toolchain `go1.27.1 darwin/arm64`; проект требует Go1.26.3. Минимальный toolchain отдельно не проверялся.
- Полный test-run выполнен в `/tmp/prompty-review-checkout-20261007`, копии текущих исходников: штатный generator test перезаписывает fixtures, и первый запуск в исходном checkout остановился на sandbox `operation not permitted`. Это ограничение среды, не дефект реализации. Исходный checkout остался без изменений.
- Восемь субагентов выполнили локальные public API/actual SDK HTTP/Go overlay воспроизведения; parent повторно подтвердил CORE-F03 и три stream probes, включая race. Release — только local bare remote, codegen — temp consumer.
- Не выполнялись платные/live provider requests, настоящая публикация release, изменение GitHub issues, исчерпывающий аудит производительности и тест на всех ОС. Успешная штатная suite не опровергает новые воспроизведения.

## Материалы и подробные приложения

Полный evidence bundle: `../ai-libs/reviews/prompty-2026-10-07/` относительно корня prompty. Там восемь исходных role reports, диагностические Go probes/overlays, release script probe, codegen fixture, lint/race logs. Overlay-файлы в bundle перенастроены на сохранённые test sources; команды ниже исторически содержат `/tmp` — для повторения заменить путь к probe/overlay на соответствующий файл bundle. Исходный SHA обязателен для воспроизведения первоначального поведения.

Ниже включены полные отчёты, чтобы задача не зависела от существования временных файлов. Это технические приложения с локальными ID, используемыми в таблице. Нумерация design items независима для каждой области. Окончательная классификация GO-F02 — P3; S3 — hardening, без отдельного defect count.


---

# Prompty core review — 2026-10-07

Snapshot: 085b18ec558aa8310eadabfcfe418f3223b19e2f. Read runtime.go, recipe.go, render_plan.go, binding/template/binder/payload/clone, cache contracts, plan_input, executor, current schema/source/tool docs and task38–44 scope. No source edits. Parent owns full gates; only three public go-run probes executed, each exit 0 (diagnostic programs report undesirable successful behavior/errors).

## Confirmed defects

### CORE-F01 P2 — Shallow PartialVariables clone allows a returned template to change its owning RenderPlan

Evidence: template.go:265–266 `maps.Clone(c.PartialVariables)`; same shallow construction template.go:87–88; render_plan.go:141–146 exposes `Template()` explicitly as a clone. Nested JSON maps/slices remain shared across source template, render plan, and exported clone. This is not mutation of fields on the original immutable template: caller mutates a separately returned defensive clone.

Public repro `/tmp/prompty_core_probe.go`: build template `{{.Input.cfg.secret}}` with `MustWithPartialVariablesJSON({"cfg":{"secret":"original"}})`; NewRenderPlan; `exported := plan.Template()`; set `exported.PartialVariables["cfg"].(map[string]any)["secret"]="mutated"`; original plan.Execute outputs Text:mutated, err=nil. Exact observed output: `plan after returned clone mutation: [{Text:mutated CachePolicy:<nil>}] err=<nil>`.

Consequence: supposedly independent plan/source default input changes unexpectedly; concurrent modification would also violate isolation but race not separately reproduced. This is about prompt data isolation, not authorization/security proof.

Fix: deep-clone JSON-derived partial values at constructor/CloneTemplate boundaries; reuse existing JSON-preserving clone mechanisms, not JSON float64 roundtrip. Ensure reuse of one option across templates also isolates values. Do not deep-clone immutable parsed templates on every execution.

AAA: Arrange nested object+array defaults and original plan; Act modify source caller values, returned Template defaults and sibling clone separately; Assert original/sibling executions remain byte-identical, numbers exact. Race fixture with independent owned clones must not share nested maps.

### CORE-F02 P2 — Required-variable extraction mistakes range/with local fields for root input

Evidence: payload.go:68–83 visits every FieldNode without dot scope, and adds field's first identifier as a root required key. render_plan.go validateRequiredInputVars rejects before template rendering.

Public repro `/tmp/prompty_core_range.go`: no explicit InputSchema; BYOT `input{Items: []item{{Name:"hello"}}}` tagged `prompt:"items"` and `prompt:"name"`; template `{{range .Input.items}}{{.name}}{{end}}`; NewRenderPlanFromStruct succeeds; Execute returns `prompty: variable "name" in template "": prompty: required template variable not provided`. Expected successful `hello`; name is item member, not a top-level variable.

Fix: scope-aware dependency extraction (root .Input, scoped dot, variables and template invocation), or remove unsound inferred global requirement for constructs it cannot prove and rely on actual missingkey/schema errors. Do not add fake root input fields or weaken explicit schema required constraints. Review optional message skipping too because it shares extracted variable set.

AAA: Arrange nested range/with templates without explicit schema and valid tagged inputs; Act Execute; Assert expected output. Include `$root.Input`, `$item.name`, nested scopes, else, partial invocations; genuine missing root variable still fails. Optional message inclusion must depend on real inputs, not local member names.

### CORE-F03 P2 — Empty-recipe fallback suppresses explicit ValidateSchema failures

Evidence recipe.go:474–485: every PlanInputFrom error is swallowed if isEmptyRecipeInput returns true; predicate recipe.go:499 only sees absence of prompt fields. PlanInputFrom plan_input.go:19–22 deliberately invokes ValidateSchema before registry access.

Public repro `/tmp/prompty_core_recipe.go`: typed empty struct implements `ValidateSchema() error { return errors.New("must reject invalid input") }`; NewManifestSnapshot with static hello materializer; NewPromptRecipeNoLate using snapshot descriptor. Direct PlanInputFrom returns `plan input schema: must reject invalid input`; recipe.Execute returns nonnil execution with nil error. Observed `recipe: execution=true err=<nil>`.

Consequence: generated/custom BYOT validation can fail but recipe still invokes registry/materializer; history-only payload also classifies as 'empty' by this predicate, broadening affected shape.

Fix: explicitly permit valid empty structs at binding level after validation; never treat arbitrary validator/binding error as empty input. Distinguish genuine empty structural input from invalid anonymous embedding/history. Do not introduce compatibility silent fallback.

AAA: Arrange empty/history-only payload validator returning sentinel and registry spy; Act recipe.Plan/Execute (late and no-late variants); Assert errors.Is sentinel, registry not accessed. Valid empty payload still renders. Invalid history/anonymous binding errors preserved.

## Separate design/naming/boundary decisions (not extra confirmed defects)

1. **Nil render-plan template contract** (`NewRenderPlan`, WithLateInput/JSON, Execute): constructor accepts nil and later paths dereference p.template. Other public plan constructor returns error for nil. Choose uniform explicit error-returning constructor or clearly document invalid invariant; add one nil regression. Not counted as a runtime bug for valid templates.
2. **RegistryPlanInput ownership** (plan_input.go:31–34, template_binder.go bindSliceValue): opaque token keeps raw maps/basic slices until plan clones them. Document borrow-until-plan or snapshot at token construction. History is already deep-cloned while data shapes differ; users cannot inspect token to see the difference. No unconditional snapshot contract currently established, so design item.
3. **Generic clone supported domain** (clone.go:299–346): recursively clones map/slice/pointer, returns structs untouched, no cycle tracking. BYOT map values containing mutable structs or cycles need explicit admissibility/ownership rules; do not claim arbitrary Go-object deep copy. Prefer validated acyclic supported data domain, not a full reflection graph cloning framework.
4. **Recipe/checkpoint ownership** (recipe constructors/Checkpoint/BindLate): generic Input/LateInput returned as shallow values; RuntimeOptions carries mutable JSON bytes. These are mutable DTOs, unlike sealed snapshots. State this distinction; snapshot only where promised, avoid speculative universal deep-copy on every DTO operation.
5. **Compose path admission** (plan_input.go setComposeDotPath): empty segments silently ignored, intermediate objects may already be created; parent scalar/child path collision silently overwrites. A checked constructor with invalid-path/collision error is clearer than order-dependent silent correction. Runtime caller policy remains external.
6. **Compose validation symmetry**: PromptRuntimeOptionsFromComposeContext calls optional ValidateComposeContext; PlanInputWithComposeContext does not. Prefer one documented validation entrypoint or checked context helper rather than two apparently equivalent paths with different guarantees.
7. **Stateful executor ownership/concurrency** (executor.go): closure intentionally owns mutable scratchpad. Explicitly document one logical attempt chain, serial use, no concurrent calls, no automatic retries/limit/backoff. Stateless advance function can be considered if exposing attempt state helps; no mutex/agent scheduler by default.
8. **Executor policy boundary**: assistant+feedback assembly is a prompt mechanism and current single-attempt signature keeps retry policy in host. Do not migrate agent loops into core or couple to flowy; no mandatory new library needed.
9. **Map pooling** (binding.go:9–39): capacity retained regardless map size, unlike render buffer cap64KiB. Require benchmark evidence and retention bound or remove pool if marginal. Avoid arguing current pool is a proven leak; sync.Pool can be reclaimed.
10. **Repeated full clone cost** (RenderPlan.With* clone template plus payload/context extra copies): reduce measured duplicate ownership-boundary copies only; preserve F01 protection and immutable snapshots. No generic copy-on-write machinery without evidence.
11. **randomHex / escapeXML semantics** (funcmap.go): randomHex returns empty on injected rand failure (current crypto/rand practically fatal failure semantics); docs should not imply delimiters/XML escaping prevent model prompt injection. Keep these as formatting tools, no guardy-style security claim. If failure-returning RNG port remains, propagate error rather than silently weakening delimiter. Not an observed production crypto failure.
12. **truncate_tokens** uses CharFallbackCounter by default and binary search on prefix counts. Label approximate estimator; exact tokenizers may have non-monotonic counts so longest-prefix optimality is not guaranteed. Full request budget/protected history belongs in explicit execution budgeting/contexty integration; do not imply template string helper bounds billed request tokens.
13. **Runtime/checkpoint duplication** (generic/no-late/raw recipe) expresses different binding surfaces but duplicated validation/Execute paths invite drift (F03). Share internal validated path while retaining useful typed public variants; no universal agent checkpoint DTO.
14. **Cache lifecycle boundary**: CacheResourceManager is explicit single operation port and binding check explicitly not IAM. Keep manager/adapters, leave automatic renewal, storage, eviction, retries and egress in host. CacheOmit intentionally means block inheritance only; docs correctly avoid promising no provider cache. Preserve this good distinction.
15. **Public string enums** (CachePolicy.Mode vs CacheMechanism/Disposition typed): choose typed Mode when next clear break touches API; avoid aliases for legacy strings. Token semantics remain provider-specific options, not generic cross-provider TTL promises.
16. **RequiredVars extraction scope and docs**: advertised full Go text/template + explicit Input/LateVars need a documented supported expression set only if the implementation intentionally restricts it; currently error on ordinary range is F02, not a user-side unsupported construct. Shared-partial dependency and optional skip should be included in future conformance.

## Preserved positives

VerifiedManifestPlan binds descriptor and bytes together; SourceBundle clones and hash semantics are explicit. Input schema is validated before render-only optional defaults. ToolScope is cloned and rechecked at execution. JSON map binding preserves json.Number. Cache resource handles separate observed remote state/expiry from IAM; no hidden renewal loop. Executor performs one attempt and hands retry decision outward.


---

# Prompty review — core stream / structured stream

Snapshot: 085b18ec. No production edits. Local targeted overlay (AAA diagnostic tests) `/tmp/prompty-review-stream_test.go`, overlay `/tmp/prompty-review-stream-overlay.json`. Command: `GOCACHE=/tmp/prompty-review-go-cache go test -race -count=1 -overlay=/tmp/prompty-review-stream-overlay.json -run '^TestReview(TrailingUsageOutcome|IncompletePromotedByTrailingUsage|EmptyFragment)$' -v .` PASS, three diagnostic tests, 1.588s. PASS confirms observed defects, not correct behavior. No live providers tested.

## Confirmed defects

### S-F01 [P2] Empty text delta prematurely fails structured stream
- `stream_structured_output.go:203–225`: `strictTextPartsFromContent` treats a non-nil empty TextPart fragment as absence of the entire response. Called per frame at lines89–99, before the source finishes.
- Trigger: canonical empty TextPart delta, then `{"answer":"ok"}` or `{}` with a valid completed finish. Core Stream accepts all frames, but StreamStructuredOutput stops on the first with ErrEmptyTextResponse, cancels transport and never reads the actual document.
- Not merely custom/malicious source: `adapter/anthropic/stream.go:183` maps normal `content_block_start` text:"" to TextPart; line235 deliberately emits empty text plus annotation for citations_delta. Existing `adapter/anthropic/stream_test.go:161` has the empty block-start shape.
- Repro `TestReviewEmptyFragment`: valid `{}` after empty delta → `prompty: response contains no text`.
- Fix: distinguish no-op empty text fragments from malformed/non-text fragments. Keep nil part/non-text rejection, let empty strings contribute zero parser bytes; classify empty *whole document* only at finish. Preserve citation observation/part identity, do not drop metadata-bearing frames in adapters.
- AAA acceptance: valid empty first/middle/last text fragments + completed JSON succeed in native/buffered; truly empty document fails at finalization; actual Anthropic SDK/SSE empty block_start + JSON delta + block_stop/end_turn works; empty citation frame does not fail or duplicate provisional items; one capture/terminal and transport cleanup.

### S-F02 [P2] Trailing usage can rewrite a validated finish into success or invalid outcome
- `stream.go:423–431` accepts a trailing StreamUsage with zero content/finalizations but does not constrain Outcome/FinishReason. `stream.go:444–448` overwrites the accumulated final outcome from every event, without validating it except on StreamFinish.
- `TestReviewTrailingUsageOutcome`: completed StreamFinish, then StreamUsage Outcome("invalid") → StreamCompleted, outcome invalid, nil error.
- `TestReviewIncompletePromotedByTrailingUsage`: `{}` delta; StreamFinish OutcomeIncomplete; trailing usage OutcomeCompleted → StreamStructuredOutput yields the provisional object and finishes without error, status completed. Its finalizer reads the overwritten Outcome at `stream_structured_output.go:102–114`.
- Contract: `docs/task37/contracts.md:477` explicitly says observed unknown/incomplete finish must not be promoted by structured validation; finish is not terminal solely to consume trailing usage. Source-produced contradictory event must fail closed. This is public generic handle protocol enforcement, no claim current built-in provider intentionally emits this invalid combination.
- Fix: establish finish metadata as immutable, allow only documented trailing metadata/usage fields. Reject contradictory/invalid Outcome or FinishReason atomically; decide whether exact repeated finish fields are allowed or usage must omit them. Do not forbid legitimate ordered late MessageAnnotations (documented supported behavior).
- AAA acceptance: incomplete/refusal/paused/toolcalls finish cannot become completed via usage; invalid enum anywhere rejected; exact allowed repeated fields behave per contract; final partial snapshot still retains original finish and usage before bad frame; one terminal, no replay, capture records failure; trailing MessageAnnotations and usage continue to work.

## Separate design / oddity decisions (not additional proven defects)

1. **Whole stream retention is unbounded** (`stream.go:512–518`): all fragments stay in Result until terminal even though structured parser caps individual objects. Document O(total response) memory and give caller-owned cancellation/byte budget guidance; if adding a limit it belongs to this stream primitive, not a background budget scheduler or another library.
2. **10 MiB object limit is package variable but inaccessible to callers** (`stream_structured_output.go:19`,397). Make a positive per-invocation parser limit explicit if callers need policy; avoid a mutable exported global. Separate item limit from whole-document limit.
3. **Parser preview copies 1 KiB per byte after threshold** (`stream_structured_output.go:471–481`). This makes a large document spend ~1024 bytes copying per incoming byte even on the success path; use a fixed ring or retain bounded suffix per chunk. Measure a 1–10MiB fixture before choosing an implementation; not a correctness defect.
4. **Plain errors embed raw output tail** (`stream_structured_output.go:493–506`) and decoder errors may contain value/type details. Currently an explicit legacy behavior tested as preview, so record a contract/privacy decision rather than asserting new security defect. Prefer safe default error with opt-in redacted diagnostic port; do not let host capture-redaction falsely imply errors are redacted.
5. **StreamStart is not a mandatory/unique phase** (`stream.go:423`). Existing tests deliberately allow no Start, so do not tighten blindly. Document whether it is optional informational metadata and whether repeated Start is permitted; name Start accordingly if it isn't a phase transition.
6. **Chunk fields are a broad union** (`response.go:125–150`): Result is terminal-only in comment but source-provided Result is not rejected; several combinations are ignored. Add a small central event-shape table/validation after fixing F02, or explicitly mark ignored fields. Avoid separate framework/serializer for each event.
7. **No core panic recovery** (`stream.go:221–257`): caller source/finalizer/observer panics unwind cancel but may leave running status; currently no contract promises panic containment. Specify host callback responsibility; if cleanup-on-panic needed, guarantee cancellation/final closeout while repanicking, don't silently convert arbitrary panic into normal provider errors. Faulty caller callback is not counted as a library defect.
8. **Finalization scans and copies retained result** (`stream.go:539–543`, `stream_finalization.go:61–159`). Correct atomicity/association behavior is valuable. Benchmark many individually finalized parts; avoid adding mutable indexes/caches without evidence, but document resource scaling.
9. **Triple cloning around frame delivery** (`stream.go:367–383`) protects provider input, observer and consumer ownership. Keep unless measured; don't remove ownership guarantees to simplify code.
10. **Close is cancellation request, not join** (`stream.go:202–217`); status terminal only after iteration unwind. Already accurately documented in contracts/release closeout. Keep API minimal, clarify concurrent Close and consume ownership in public example; do not introduce Wait/background workers solely for aesthetic symmetry.
11. **Provider state validation inconsistent whitespace rules** (`provider_state.go:130–154` versus `ValidateMessageAnnotations`). Part envelope Codec/Provider and annotation Kind accept whitespace whereas message metadata trims. Normalize validation contracts consistently (reject invalid rather than trim opaque IDs); not proven destination bypass because exact scope checks remain.
12. **Provider state finalization/state updates deliberately distinct** (`stream_finalization.go`, `stream_state_update.go`). Keep immutable scope/expiry/Required checks; do not merge them into unconstrained generic patch operation. Document local frame indices vs logical IDs vs final result indices in one example.
13. **Structured helper hides stream handle** (`StreamStructuredOutput` return iter.Seq2): caller cannot directly read final usage/capture/status, but original handle still observed via lifecycle/capture ports. Evaluate an optional typed handle only with a concrete consumer use case; no need to add orchestration/UI or tool execution.
14. **Transport success vs provider outcome** (`StreamCompleted` + OutcomeIncomplete) is valid distinction. Preserve naming explanation; structured validation must reject incomplete but generic stream transport may be completed. Do not collapse refusal/toolcalls into transport errors globally.

## Positive / boundaries
- Lazy single-use iterator, no spawned producer goroutine, no implicit native→buffered fallback/retry.
- Status/Close use mutex; finalizer/frame/capture/lifecycle callbacks run outside status lock; accepted snapshots and observer/consumer data cloned.
- Failure revokes continuation while preserving evidence; opaque state remains provider-owned and scope-bound.
- Whole-document schema finalization composes on original handle; provisional items explicitly provisional, not irrevocable success.
- Stream correlation/finalization belongs inside prompty. Workflow orchestration, retry policies, background polling, persistence, tool handlers and product modes belong outside.


---

# Prompty review: schema + local tools

Срез: SHA 085b18ec. Исходники не менялись. Targeted overlay: `/tmp/prompty-review-schema-tools_test.go`, `/tmp/prompty-review-schema-tools-overlay.json`; команда `GOCACHE=/tmp/prompty-review-go-cache go test -overlay=/tmp/prompty-review-schema-tools-overlay.json -run '^TestReview(Schema|TypedToolNull)' -v .` завершилась exit 0 (диагностические тесты утверждают наблюдаемый дефект, а не исправленное поведение).

## Подтвержденные дефекты

### S1 P2: schema inference отвергает не участвующее в JSON поле до разрешения dominance

`schema_reflect.go:125–129,180–209` собирает схемы каждого embedded поля до `resolveSchemaFieldCandidates`. Тип `type hidden struct { X chan int }; type Args struct { hidden; X string }` совершенно нормально кодируется encoding/json: `{"X":"ok"}`. Канал shadowed ближайшим полем и не участвует в wire contract. Но `ExtractSchema(Args{X:"ok"})` возвращает `schema: field ...hidden.X: schema: unsupported type chan int`. Это противоречит заявленной поддержке embedded-field dominance в `docs/schema-data-contract.md:3`; аналогично рискуют custom codec/recursive поля, проигравшие dominance. NewTypedTool/structured helpers отклоняют допустимые BYOT DTO.

Решение: собирать metadata кандидатов (type/index/tag/optional/depth), разрешать dominance, затем выводить схемы лишь выбранных wire полей. Не ослаблять отказ для действительно сериализуемых unsupported полей. AAA: embedded chan shadowed string → json.Marshal + ExtractSchema + ValidateSchemaValue успешны; две ambiguous embedded chan с одним JSON name → поле отсутствует, schema работает; единственный видимый chan → ошибка. Проверить tagged precedence и глубину.

### S2 P2: strict provider compiler сравнивает числа лексически, вопреки общему schema contract

`schema_compile.go:259–280` использует UseNumber + reflect.DeepEqual, поэтому `{minimum:1.0}` и `{minimum:1}` не равны. `tool_contract.go:244` через jsonDocumentsEqual для тех же источников возвращает true. `docs/schema-data-contract.md:3` обещает exact decimal structural comparison: 1/1.0/1e0 agree. Identity-equivalent mapper, сериализующий числовой узел в нормализованном виде, отклоняется с `strict mapping changed the source schema`, хотя JSON Schema constraint не изменился. Документальные exact-byte digests должны различаться, но fidelity не обязана отвергать это.

Решение: единая exact decimal structural equality для compilation guard, scope, mutation guard; malformed JSON остается ошибкой, не равенством. Exact-byte digests оставить как есть. AAA: canonical mapper 1.0→1 проходит strict, reports retain different byte digests; nested enum/array/constraint 1e0→1 тоже; adjacent integers >2^53 и реально различающиеся decimals отвергаются. Не вводить float64 или semantic schema equivalence solver.

## Подтвержденное несоответствие защит; НЕ уязвимость при контрактно корректном compiler

### S3: CompileProviderSchema пропускает уже имеющийся mutation guard

`schema_compile.go:147,178` вызывает инъецированный compiler напрямую на clone. `schema_validation.go:184–196` имеет compileSchemaSnapshot, который дополнительно проверяет, что успешный compiler не изменил контракт. Overlay compiler изменяет minimum9→0 и компилирует получившуюся схему. CompileProviderSchema возвращает strict report с retained Source minimum9, но ValidateOriginal(1)==nil. Встроенный JSONSchemaValidator корректен; reproducer нарушает явно документированный read-only compiler contract. Поэтому классифицировать как hardening/API consistency decision, НЕ самостоятельный P1/provider escape. Документация tool-execution-contract описывает protection в tool/structured helper boundaries, а не гарантированную изоляцию произвольного враждебного callback.

Решение: использовать compileSchemaSnapshot для source и translated в CompileProviderSchema; AAA normalization callback меняет contract → rejected до mapper/dispatch, harmless exact-decimal normalization разрешена; обычный compiler работает. Не обещать обнаружение validator, который лжет, не меняя вход.

## Отдельные архитектурные решения и странности

1. `ExecuteWithToolValidation` (tool_validation.go:17–36) по имени обещает validation, но требует ToolInvoker и исполняет side effects, просто делегирует ExecuteWithTypedTools. При разрешенном clean break убрать alias/ErrToolInvokerRequired или переименовать в явное исполнение; валидация без запуска должна быть отдельным pure boundary. Это naming/API debt, существующий doc comment не скрывает side effects.
2. TypedToolRegistry/NewTypedTool фактически дублируют toolsy registry/typed binding. В prompty оставить schema/ToolDefinition/ToolCall/ToolResult + caller-owned ToolInvoker port. Легковесный optional helper допустим, но зрелая registry/auth/approval/policy/effect semantics принадлежат toolsy, agent loop/retry/compensation — harness. Не добавлять dependency на toolsy в core; показать адаптер в отдельном example/integration package. Текущий one-shot helper не является agent loop.
3. `ToolHandler[TArgs,TResult]` публичный интерфейс (tool_binding.go:14) не принимается constructor (только func) и не является registry port. Удалить неиспользуемую абстракцию либо добавить конкретный сценарий; не плодить reflection adapters.
4. `toolInvoker.name()` приватный метод не используется (`rg`), его реализация мертва. Убрать.
5. TypedTool invokes ValidateArgs (schema + decode), затем декодирует еще раз; orchestration дополнительно делает batch validation и затем invocation validation. Сохранять весь batch preflight перед side effects, но рассмотреть private prepared typed value вместо 3 decode. Не сохранять context/args между независимыми вызовами, не создавать public plan framework. Stateful custom codecs остаются caller responsibility.
6. Exported zero value TypedToolRegistry не готов к RegisterTool: запись в nil map. Constructor документирован и рабочий, поэтому не считать контрактным дефектом. Выбрать: lazy init для idiomatic zero-value или явная документация constructor-only; TypedTool exported generic value тоже constructor-only.
7. NewTypedTool позволяет non-object TArgs (например int); прямой Invoke такой tool работает, но orchestration tool args assembly требует JSON object. Документировать object root requirement и reject при construction для provider-facing tool или разделить general typed decoder от provider tool. Не утверждать, что каждый провайдер принимает scalar schema.
8. ExtractSchema root pointer специально dereference (schema_test проверяет pointer/value equality); pointer fields nullable. Overlay NewTypedTool[*struct] null rejected, это не новый баг: docs уточнить distinction root DTO schema vs nullable root schema supplied explicitly. Не менять root semantics без единого решения генератор/structured/tools.
9. Type inference int/uint сейчас задает только integer без machine min/max; typed decoder дополнительно отвергает переполнение. Это safe failure, но model может сгенерировать schema-valid/decode-invalid. Решить: точные integer bounds для выбранного DTO либо явно описанная projection gap; json.Number для переносимых чисел.
10. `json:",string"` inference намеренно fail-closed на поле с SchemaProvider; не заменять fallback/stringification. Nullability и omitempty различаются, сохранить тесты.
11. SchemaProvider конструируется на zero instance; JSONSchema обязан быть type-level чистым/стабильным и самодостаточным (external resources невозможны в ExtractSchema). Документировать; не вызывать provider на пользовательском live объекте ради state-dependent schema.
12. ProviderSchemaMapper trusted: ledger guard проверяет IDs/pointer syntax/reason, не доказывает перечисление всех изменений или validity pointer target. Четко отделить claims от proof; не строить semantic diff solver. Убрать возможность пустых/дублирующих ledger entries при желании через простой validation.
13. JSONSchemaValidator никогда не грузит filesystem/network, explicit resources cloned; это правильная граница. Byte/depth/time caps для caller-supplied schemas не заданы; reflection max depth32 — не общий resource budget. Документировать input-dependent compile/validation и host admission bounds. Не обещать interruptible ctx для CompileSchema, где ctx отсутствует.
14. Сложный reference diagnostic graph/probe — диагностический путь, а не альтернативный validator; failure не превращается в successful validation. Уже есть tests/benchmarks 1k/10k graph edges. Сохранять engine-owned reference semantics, запрет внешнего IO и отдельные performance gates; не заменять на самодельный keyword walk и не объявлять O(N) при engine-dependent compile.
15. Typed result handling json.RawMessage/[]byte bypass string JSON encoding намеренно различает ready JSON vs text. Уточнить ownership результата (raw slice возвращается без clone) и что custom ToolInvoker должен возвращать valid JSON. Не вводить implicit fallback от invalid JSON к success text.
16. RequiredTools/ToolScope.Required означают наличие определения, не обязательное исполнение каждого tool в ответе. ForcedTool ограничивает selected calls, policy/auth остается host. Дополнить naming/docs, не добавлять automatic execution missing required tools.
17. Handler error не прекращает последующие handler вызовы, cancellation прекращает. Документировать отдельно; fail-fast policy/rollback/retry не должны незаметно появляться в helper. Error+data сохраняется — полезный контракт для reconciliation.
18. Tool registration concurrent with invocation не поддерживается и это явно документировано. Не добавлять mutex/plugin registry lifecycle без требования. Caller-owned scope не является security token и не должен стать IAM.

## Проверки, ограничения

Targeted диагностические тесты PASS (0.492s), три наблюдения воспроизведены. Полная suite и adapters в этой роли не запускались. При помощи grep проверены актуальные контракты, tests и toolsy публичные типы. Базовый валидатор/обычный callback не подтверждают mutation defect; S3 вынесен отдельно сознательно. Pointer root behavior не считаю дефектом. Внешние provider live-requests не выполнялись.


---

# OpenAI / Anthropic adapter review

Scope: `adapter/openai`, `adapter/anthropic`, source at 085b18ec. No source edits, live endpoints or paid calls. Read sync/native/Responses state, input, schema, usage/cache/history mapping and relevant fixtures. Repros inject temporary tests through Go overlay. Parent owns full suites.

## Confirmed defects

### OA01 — P2: Chat silently changes developer role to system

`adapter/openai/openai.go:260–265`: one case groups RoleSystem and RoleDeveloper and returns `openai.SystemMessage(text)`. Native SDK exposes DeveloperMessage, so this is avoidable loss of caller intent. A canonical developer prompt is rendered as system, including on provider models that distinguish/require developer role. No diagnostic or opt-in lowering. Anthropic necessarily lowering both to system is a separate protocol limitation, not the same finding.

Repro `TestReviewDeveloperRoleAndPDF`, `/tmp/prompty-review-openai_test.go`: Translate Developer("policy") + PDF user. Marshalled actual SDK params:
`{"messages":[{"content":"policy","role":"system"},{"content":[{"file":{"file_data":"JVBERi1maXh0dXJl"},"type":"file"}],"role":"user"}],"model":"gpt-4o"}`.

Fix: preserve developer via SDK DeveloperMessage. If a specific endpoint lacks it, explicitly reject or opt-in documented mapping under its profile, no global model catalog. AAA: two distinct system/developer messages; Translate/checked HTTP; assert exact roles/order and unchanged input. Include supported endpoint/profile case.

### OA02 — P2: Chat inline document representation is incomplete

`adapter/openai/openai.go:353–355` writes only raw base64 `file_data`, discarding MIME and no filename. Responses sibling already correctly writes filename `input.pdf` and `data:application/pdf;base64,...` in `responses_input.go:125–126`. Existing `TestTranslate_FilePartData` only checks nonnil file and cannot catch wire incompatibility. Local repro above proves missing filename/MIME in actual SDK encoding.

Official [OpenAI file inputs](https://developers.openai.com/api/docs/guides/file-inputs) Chat Completions Go/Python/JS examples send a filename and MIME-bearing data URI for inline PDF. This is protocol comparison, not a claim we ran OpenAI/live 400 response. The SDK comment says filename is used when passing file as string. Fix Chat PDF mapping to complete documented representation; explicitly reject unsupported inline formats instead of routing every non-image/audio MIME into an underspecified file. Avoid inventing remote upload/fetch ownership.

AAA: use %PDF fixture and checked profile supporting application/pdf, observe actual local SDK HTTP body; require filename and exact reversible PDF data URI, no extra fetch/upload; malformed/unsupported media rejects before dispatch. Keep MIME/filename representation consistent across Chat and Responses without forcing both APIs into one giant generic media mapper.

### AN01 — P2: Anthropic synchronous checked execution accepts SDK source coercions as trusted content/usage

`adapter/anthropic/anthropic.go:695–697,718–727,759`; `usageFromAnthropic:772–818`. Ordinary messages trust SDK text/name/usage conversion. `observedMessageModel` validates only source model plus uniqueness; `preserveHostedHistory` returns immediately when no hosted blocks (`hosted_history.go:66–72`). Native SSE explicitly validates source types (`native_stream_source.go:131–145` for usage and text-block source). Therefore sync and native differ at the same canonical boundary.

Two actual SDK repros, including **checked HTTP invocation** `adapter.NewClient(...).Execute`, in `/tmp/prompty-review-anthropic_test.go`. Server source:
`{"id":"msg_x","model":"fixture","type":"message","role":"assistant","content":[{"type":"text","text":123}],"stop_reason":"end_turn","usage":{"input_tokens":"10","output_tokens":2,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}`

Observed: text becomes string "123", usage prompt10/total12 marked known, outcome completed, nil error, continuation available. This is malformed provider-source acceptance; do not claim a normal Claude response emits numeric text, or direct IAM bypass. Important for the library's checked fail-closed source contract and endpoint proxies. Native rejects these types.

Fix: validate consumed sync source fields before SDK coercion while preserving valid raw-free typed SDK low-level fixtures as explicitly documented. Reuse narrow source validation shared with native where identical. Do not enforce accidental exhaustive top-level whitelists on future optional metadata. Return invalid-response/usage errors and honest partial state. AAA: table text number/bool/null, usage string/bool/fraction, malformed tool IDs/names; checked actual SDK HTTP + buffered/batch paths where they reuse parser. Assert no successful completed continuation from malformed source; valid unknown optional fields and raw-free typed objects remain supported.

## Separate design/oddity decisions (not counted as confirmed defects)

1. **Responses selected model vs observed snapshot conflated.** `responses_parse.go:36` and `responses_stream_handle.go:80` require returned model equal handle.Identity.Model (requested selector). Local SDK fixture request `fixture`, response `fixture-2026-10-07` gives ErrRemoteResponseUnknown, safe handle retained, Response nil. Aliases/snapshots exist ([OpenAI model docs](https://developers.openai.com/api/docs/models/gpt-4.1)); [Cloudflare first-party endpoint docs](https://developers.cloudflare.com/ai/models/openai/gpt-4.1/) illustrate selector `openai/gpt-4.1` with observed model `gpt-4.1-2025-04-14`. That endpoint example is Chat, not proof for every OpenAI Responses alias. **Recommend separate requested binding and observed model, explicit host-owned acceptable resolution policy or documented snapshot-only limitation.** Do not silently accept any foreign model or introduce hardcoded rolling model catalog. Repro is actual local Responses HTTP; native same restriction source-confirmed. Consider promote to defect after native Responses alias contract fixture is agreed.
2. **OpenAI raw audio MIME inference.** `openAIInputAudioFormat:358–377` accepts arbitrary subtype and even falls back empty to mp3; `TestTranslate_AudioPartData_UnknownMIMEPassThrough` explicitly expects ogg. SDK native format comments restrict wav/mp3. Checked profile MIME knowledge cannot invent wire implementation. Decide narrow native mapping and explicit compatible-endpoint extension; remove mp3 fallback rather than guessing bytes. Don't count externally unsupported OGG as runtime bug absent real profile request reproduction.
3. **Unknown MIME→octet-stream→file fallback.** `mediaPartToOpenAI:315–317` supplies default MIME, then every other type goes file. Establish strict MIME/media-kind/source policy matching Responses; avoid treating arbitrary byte blobs as valid native docs. Related OA02 but separate removal decision, not another defect.
4. **Misleading variable name hasImage** `userMessage:287`: true for audio/document as well; rename hasMedia / needsMultipart.
5. **Responses role collapse** `responses_request.go:103–109`: combines system and developer into Instructions with double newline; unlike Chat, API Instructions is intentional single field in docs/contracts. Document chosen precedence/order semantics and allow native role preservation if needed. Don't blindly count same bug twice.
6. **Anthropic stream quadratic text reconstruction.** `stream.go:225–229` unmarshals prior full text, concatenates, remarshal on every text delta to preserve hosted history. Also core assembles text. Keep correctness but use builder/segments and materialize once at block close, with source/history clone ownership preserved. Benchmark growing segments before priority; no performance timing claim from this review.
7. **Signed thinking buffered until close is justified** `stream.go` private blocks: safe signatures and complete state take precedence over apparent token-by-token UI streaming. Explain this latency in docs, don't expose unverified state or call it fallback.
8. **OpenAI Chat / Responses / Batch separate ports are justified.** Different tool/media/state lifecycles must not collapse into one universal Execute signature. Keep duplicated provider-specific source checks only when protocol semantics differ; factor exact JSON primitives narrowly.
9. **Sync ParseResponse raw-free fixtures vs wire-backed decoding should be explicit.** Go-constructed SDK values lack presence metadata; retaining convenience nonzero counter detection is defensible for low-level inputs. Must not apply that convenience to malformed observed source (AN01).
10. **Cache policy scope is correct.** Anthropic bounded 4 markers and 1h-before-5m ordering matches official [Claude caching docs](https://platform.claude.com/docs/en/build-with-claude/prompt-caching). Retain deterministic error over silently dropping advisory markers. No feature request to hide TTL expiry/reissue or pick product policy.
11. **No retries / local stream close distinction correct.** Explicit SDK retries0 for each dispatch; Close transport does not cancel remote response resource. Preserve and document host retry/idempotency reconciliation responsibilities.
12. **Fail-closed unknown stream variants is sensible**, but add documented versioned supported-event matrix and upgrade fixtures; don't turn all unknown semantic events into ignored pings. No need automatically support every new hosted tool, agent service or compaction policy inside prompty.

## Verification

`GOCACHE=/tmp/prompty-review-go-cache go test -overlay /tmp/prompty-review-openai-overlay.json -run '^TestReview' -v ./adapter/openai/...`: PASS, 2 diagnostic tests.
`GOCACHE=/tmp/prompty-review-go-cache go test -overlay /tmp/prompty-review-anthropic-overlay.json -run '^TestReview' -v ./adapter/anthropic/...`: PASS, 2 diagnostic tests.
These assert/log current erroneous behavior; PASS does not mean fixes exist. Logs `/tmp/prompty-review-openai-repro.log`, `/tmp/prompty-review-anthropic-repro.log`. Source untouched. No live conformance claim.


---

# Ревью Gemini и Ollama адаптеров

Проверен checkout prompty `085b18ec`, без изменений исходников. Фокус: sync/native stream, tool/schema/media fidelity, cache lifecycle, usage, транспорт, публичные контракты. Live API не вызывались. Проверка — чтение исходников и offline HTTP fixtures; это не сертификация поддержки моделей на стороне провайдера.

## Подтверждённый дефект GO-F01 — P2: sync принимает ответ с чужой ролью и теряет неподдержанное содержимое

**Где:** `adapter/ollama/ollama.go:399–429`; `adapter/gemini/state.go:56–85`. Сравнить уже имеющиеся проверки `adapter/ollama/stream.go:104–110`, `adapter/gemini/stream.go:227`.

**Триггер:** 200 JSON Ollama `{"message":{"role":"user","content":"echo"},"done":true,"done_reason":"stop"}` или Gemini `{"candidates":[{"content":{"role":"user","parts":[{"text":"echo"}]},"finishReason":"STOP"}]}`. В обоих случаях sync публикует completed ответ с echo, nil error. В Gemini подтверждено через checked `adapter.NewClient(a).Execute`, а не только raw parser. Native streaming эти же роли отвергает. Отдельный Ollama вариант с корректной assistant role и `images:["AQID"]` возвращает только caption, silently discards image, success; stream возвращает ErrUnsupportedContentType.

**Почему ошибка:** канонический Response/AssistantMessage объявляет содержание ассистентским, хотя входное поле role говорит обратное; неподдержанный media payload нельзя молча выбросить с completed. Это не требование реализовать image generation: можно явно reject. Рассматривать role/image как одну недостающую границу проверки sync shape, а не искусственно увеличивать число дефектов.

**Воспроизведение:** `/tmp/prompty-ollama-review.go`, `/tmp/prompty-gemini-review.go` (обычные public API + httptest, точные команды ниже). Observed: sync err=nil Outcome=completed; equivalent native events return ErrInvalidResponse/ErrUnsupportedContentType/ErrStreamProtocol.

**Исправление:** общий для sync/native per-adapter validator допустимых role/content fields. Отсутствующий role сохранить допустимым, если это согласованный SDK contract. Явная чужая роль отклоняется. Ollama images либо map по новому контракту, либо reject. Не превращать malformed provider frame в authoritatively completed canonical message; уже принятый валидный prefix сохранять только согласно partial-response contract.

**AAA:** Arrange одинаковый fake response для sync/native и buffered; Act checked Execute/ExecuteStream, raw ParseResponse; Assert foreign role typed error, no completed/replayable false response; images not silently lost; valid assistant/model and omitted-role controls work. Отдельный вариант tools inside user-role response убеждается, что tool handler не вызывается.

## Малый дефект GO-F02 — P3 (raw invalid-input boundary): ParseStreamChunk typed nil вызывает panic

`adapter/ollama/ollama.go:461–466`: type assertion succeeds для `(*api.ChatResponse)(nil)`, затем dereference. `ParseResponse(nil)` уже возвращает ErrInvalidResponse. Public raw API отдаёт runtime panic вместо собственного typed error. Текущая внутренняя StreamEvents ветка передаёт адрес value, поэтому это не remote stream crash и не надо повышать приоритет как security incident.

Repro присутствует в `/tmp/prompty-ollama-review.go`: `ollama.New().ParseStreamChunk((*api.ChatResponse)(nil))` → recovered runtime invalid memory address.

Fix: `!ok || chunk == nil`, либо при clean break удалить из публичного API legacy chunk decoder и оставить internal helper. AAA: untyped nil, typed nil, wrong type return ErrInvalidResponse without panic; proper empty/valid chunks retain agreed behavior. Можно включить в shared public-nil cleanup, если аналогичное выявлено в других адаптерах.

## Отдельно разобранные решения и странности

1. **Неявный token fallback:** `adapter/gemini/estimate.go:10`, `adapter/ollama/estimate.go:10` всегда возвращают CharFallbackCounter chars/4 и обходят только Messages. Даже API `EstimateTokensStrict` означает наличие estimator, не точность; tools/schema/native wrapping не посчитаны. Рекомендация: явный ApproximateTextTokens/качество оценки или BYO estimator; документировать исключённые части. Не строить собственный tokenizer registry/router и не обещать hard-budget safety. Это design contract, не claim о точном завышении/занижении на каждом языке.
2. **Default models:** Gemini gemini-2.0-flash и Ollama llama3.2 — convenience constants, не model capability evidence. Рассмотреть обязательный WithModel в production-oriented API; в docs обозначить example defaults. Самостоятельно не объявлять модели снятыми/неподдержанными без live provider evidence.
3. **Разная metadata validation sync/native:** GO-F01 показывает drift. Выделить одинаковый envelope/content validator, а transport framing/state accumulation оставить раздельными. Не создавать универсальную кросс-провайдерную state machine поверх различающихся протоколов.
4. **Legacy ParseStreamChunk:** Ollama публичный decoder не умеет protocol finish, correlation или complete lifecycle; назван слишком широко и соседствует с полноценным StreamEvents. Сделать внутренним или явно документировать raw-parts-only. В Gemini такой API уже удалён по той же причине.
5. **SDK port и precise HTTP port Ollama:** два transport варианта оправданы числовой точностью. README правильно предупреждает о reject float arguments у SDK. Улучшить quickstart: number-preserving HTTPChatClient первым для инструментов; SDK только с явными ограничениями. Не чинить rounded numeric values постфактум.
6. **Оllama new-client validation error:** `NewHTTPChatClient` возвращает ErrInvalidResponse для неверной endpoint/config, хотя response ещё не существовал. Нужна конфигурационная категория/оборачиваемая ошибка, не новая сложная hierarchy.
7. **Ollama sync last-response callback:** Execute сохраняет последний callback. Для нарушившего stream=false сервера несколько callbacks заменяют ранее наблюдавшееся содержимое. Документировать single-response contract и reject несколько кадров вместо silent last-wins, если raw transport допускает их. Не классифицировать как подтверждённую ошибку conforming Ollama endpoint.
8. **HTTPChatClient same configured http.Client:** один Chat вызов не гарантирует один физический HTTP request при redirect/transport retry. Документировать границу; host отвечает за policy. Не добавлять скрытые retries/circuit breaker/rate limiter внутрь prompty.
9. **Gemini response limit:** WithResponsePayloadLimit ограничивает retained observation, а sync SDK продолжает читать полный body (`responseSourceBody.Read` возвращает n целиком). Native limit действует по SSE line включая framing. README говорит bounded observation корректно, но таблица API должна различать retention и actual transfer/memory cap. Общий host transport лимит не дублировать молча.
10. **Gemini supported schema subset:** typed mapper сознательно отклоняет keywords за type/properties/required/items/description/string enum. Это fail-closed, а не незаметная потеря схемы. Расширять только с конкретным SDK mapping и source-validation parity; не обещать весь JSON Schema по наличию ResponseFormat.
11. **Gemini exact source machinery:** isolated response client, Number, original part equality, signed envelopes и ExtrasRequestProvider restoration — существенная сложность, но у неё конкретный контракт numeric/signature fidelity. Не выкидывать ради меньшего количества файлов без сохранения fake-wire evidence. Документировать dependency-sensitive adapters tests при SDK upgrade.
12. **Gemini immutable config copying:** публичное SDK ClientConfig и HTTP client snapshot честно описаны; transports остаются host-owned references. Не обещать deep immutable network stack. После client reconfiguration rebind уже описан.
13. **Cache resources — допустимая граница prompty:** Create/Get/UpdateExpiry/Delete scoped handles и model/account identity — provider operations, не memory store. Оставить явные calls; worker, renewal, recache, policy scheduler, persistence/credential ownership не добавлять. Current code эти границы держит.
14. **Cache mutation uncertainty:** cacheOperationError сознательно выбрасывает SDK body/cause и возвращает Unknown плюс cancellation. Это не fallback. Добавить безопасную structured HTTP-status/category metadata, если нужна диагностика; не трактовать unknown как permission автоматически повторить mutation. Не возвращать raw provider text ради удобства.
15. **Capability profiles:** WithProfiles caller-owned knowledge и separate raw Translate/checked Preflight semantics правильны. Не подменять actual endpoint binding SDK representability. Для Gemini partial args и function result media важны backend gates плюс profile evidence; current code содержит эти проверки.
16. **Usage zero semantics:** Ollama SDK lacks presence, нули остаются unknown; Gemini source metadata подтверждает matching numeric presence. Это intentional conservative contract. Не назначать Known по scalar zero и не реконструировать provider total из breakdowns. В quality/docs сохранить разницу unknown и 0.
17. **Ollama IsError tool result unsupported:** explicit reject сохраняет семантику лучше, чем prefix "error:". Если нужно расширять, native schema/result mapping отдельным spec. Не вклеивать system-instruction fallback.
18. **Privacy boundary ошибок Gemini:** sync 2xx observed EOF conversion errors/panics sanitized, pre-boundary caller panics пробрасываются. Не превращать это в blanket recover. Offline malformed-source fixtures обязательны; existing tests хороший foundation.
19. **Документация Ollama setup:** Configuration paragraph "you send it with Ollama client" и "No API key" слишком категоричны рядом с WithClient/checked runtime и host auth transport. Переписать: adapters can execute using injected client; local default often unauthenticated, auth is host supplied. Не требовать пользователю ручного SDK dispatch как единственный путь.
20. **Тестовая структура:** добавить общую table sync/native envelope parity (role/media/terminal fields) вместо копий во множестве taskNN regression files; сохранить named cases и AAA. Не заменять wire fixtures only DTO mocks — здесь они поймали реальное расхождение.

## Команды и результаты

- `GOCACHE=/tmp/prompty-review-go-cache go run /tmp/prompty-ollama-review.go` из adapter/ollama — EXIT 0, diagnostic prints подтверждают GO-F01/F02.
- `GOCACHE=/tmp/prompty-review-go-cache go run /tmp/prompty-gemini-review.go` из adapter/gemini — EXIT 0, checked sync false completion vs native protocol error.
- Targeted existing tests results to be recorded below after completion. Full test suite/live calls не запускались этой ролью.
- Ollama `go test -count=1 -run 'Test(LaterMalformedHTTPFrameDisablesContinuation|.*Format.*|.*Thinking.*)' ./...` — PASS 0.641s.
- Gemini `go test -count=1 -run 'Test(GeminiUsage.*|OriginalSignedResponseSourceBounds|SignedSourceDecodeOverflowHasSafeTypedError)' ./...` — PASS 0.650s.


---

# Prompty review — resources/registries

Scope: SHA 085b18ec; mediafetch, file/embed/remote HTTP/Git registries and cache, portable cache_resource/batch_files/remote_response contracts. Source unchanged. Four confirmed defects below; design choices explicitly separate. Probes are /tmp/prompty-resources/{http.go,http_mux.go,http_read.go,cache.go,git.go}. Run root probes from prompty root; git.go from remoteregistry/git, with GOCACHE=/tmp/prompty-review-go-cache go run <file>. No external mutation; HTTP httptest or synthetic transport only, Git fixture has no remote configured.

## Confirmed defects

### R01 P2 — HTTPFetcher interprets escaped logical ID as URL syntax

Refs: remoteregistry/http.go:94–107; remoteregistry/fetcher.go:38–46; errors.go:132–157. `ValidateID` and `ValidatePathForFetch` allow `%`; `url.JoinPath(baseURL, pathSeg)` interprets already-escaped URL path, despite #nosec claiming escaped name. Public Fetch with `a%2fb` issues decoded request `/prompts/a/b.yaml`: two distinct logical IDs select same physical source. `%2e%2e/admin` becomes decoded `/prompts/../admin.yaml`, with configured Bearer token; routing/proxy interpretation may traverse base, but no universal base traversal/SSRF claim is necessary for the confirmed aliasing defect. This is not caller-auth responsibility: adapter should preserve logical path bytes.

Observed:
```
received path="/prompts/../admin.yaml" raw="/prompts/%2e%2e/admin.yaml"
id="%2e%2e/admin" bytes="{}" err=<nil>
received path="/prompts/a/b.yaml" raw="/prompts/a%2fb.yaml"
id="a%2fb" bytes="{}" err=<nil>
```
Fix: construct request URL by joining decoded logical path into URL.Path with correct escaping and clearing/synchronizing RawPath, or explicitly reject reserved ambiguous encoded syntax at public ID boundary with documented clean break. Do not decode ID then accept dot segments. AAA: httptest capture RequestURI and decoded Path for percent/slash/dot/query/fragment/non-ASCII; distinct logical IDs never silently alias and cannot inject extra decoded path components; base path/query policy explicit. Validate both direct Fetch and Registry.Plan imported source resolution.

### R02 P2 — HTTP bounded read suppresses terminal read error at exactly 1 MiB

Refs: remoteregistry/http.go:118–127. At exact limit `io.LimitReader` ends without consulting underlying body EOF, then one-byte probe ignores error entirely. A legal Reader returning `io.ErrUnexpectedEOF` on probe yields complete successful Fetch with 1048576 bytes. Also n=0,nil probe can incorrectly accept oversize body; one Read is not a guaranteed end-of-body test.

Observed synthetic RoundTripper (public injection) output: `body bytes=1048576 err=<nil>`, source terminal error io.ErrUnexpectedEOF. This can admit truncated manifest input if prefix still parses.

Fix: explicit one-byte probe with io.ReadFull or equivalent bounded read retaining errors; accept only EOF, return oversize if byte obtained; preserve context cancellation/read errors. mediafetch/readBoundedBody already has the right pattern; share small internal helper if worthwhile, not a new abstraction framework. AAA exact limit+EOF accepted; limit+1 rejected; terminal unexpectedEOF/canceled propagated; one zero-read then extra byte rejected; Close once.

### R03 P2 — eviction lets an old in-flight generation repopulate the cache

Refs: remoteregistry/cache.go:224–234,301–315; docs/source-snapshot-contract.md capture/restore policy says expiry or eviction selects new generation. Evict/EvictAll clear only materialized map. A capture begun before eviction remains in inflight, is joined by new calls, and installs its old source after Evict returns. TTL<=0 keeps it indefinitely. This defeats host-triggered explicit generation refresh.

Deterministic channel probe: Fetch begins generation1 and blocks, Evict("agent"), release source, first capture completes; subsequent Capture returns cached generation1, source calls remains1. Output:
```
first true <nil>
after eviction true <nil> source calls 1
```
Fix: detach in-flight entry or version generation on eviction so pre-eviction work cannot publish into new cache or attract new callers. Existing waiters may finish under old captured generation; no need cancel their useful work. EvictAll follows same rule. AAA gated overlapping capture/eviction (not sleeps), next generation fetch exactly once, old waiter gets consistent old snapshot, no stale replacement after fresh fetch; run race.

### R04 P2 — Git fetch ignores canceled context and swallows refresh failure into successful stale data

Refs: remoteregistry/git/git.go:76–100,209–232,236–289. No ctx.Err gate before/after mutex or local reads. Existing clone open/pull failures become slog.Warn and nil; canceled Fetch can return successful bytes. Minimal fixture creates local git repository, agent.yaml, then NewFetcher("https://example.invalid/repo", WithCloneDir(dir)); pre-canceled context. No configured remote, hence no network. Output:
```
WARN git pull failed, using cached clone err="remote not found"
canceled Fetch bytes="trusted stale bytes" err=<nil>
```
Even independent of cancellation, broken/missing remote/auth pull errors are hidden by implicit stale fallback. Source docs say mutable source, not guaranteed atomic revision; this does not justify ignoring cancellation. Split hard fix (cancellation) and policy decision (stale availability).

Fix: context gates at admission/post-lock/before result; never convert canceled/deadline refresh to success. Prefer fail-closed pull errors by default; if retaining stale policy, explicit host opt-in with observed freshness/error result instead of warning-only fallback. Do not introduce retries/watchers. AAA pre-cancel initialized + uninitialized/persistent/file sources; cancellation while waiting mutex and during Pull; old content exists but refresh unavailable; no returned bytes on canceled operation. Check ListIDs/Stat and bound revision too, without claiming their public repro already run.

## Separate design / naming / complexity decisions

1. `CachedRegistry` retains expired entries forever until revisit/eviction; TTL only freshness, not memory retention. Document exact semantics, offer bounded cache policy only if host needs high-cardinality catalogs. Do not add background GC or scheduler.
2. `CachedRegistry.Close` merely forwards Close, does not drain/cancel inflight or mark wrapper closed. Specify lifecycle/ownership and concurrent-close behavior; if terminal, enforce in one place. Shared base closure ownership needs explicit doc.
3. Shared cache capture starts context.Background, correctly separates waiter deadlines but discards context values/tracing. Registry trust domain must be configured instance-level as docs demand, not per-request auth. Document values not forwarded or provide explicit owner context rather than secretly selecting first request credentials.
4. `WithCache` statically advertises optional capabilities and returns empty List / notfound Stat / runtime unsupported Capture depending on base. Empty vs unsupported is semantically ambiguous. Prefer dedicated unsupported sentinel or split capability wrappers if clean break warranted; avoid inventing missing templates.
5. Raw metadata/read methods on CachedRegistry delegate fresh base while Plan/descriptor use cached generation. Document difference in public methods; consumers must not combine fresh metadata with cached identity as one snapshot. Source contract already distinguishes captured flow well.
6. `WithCloneDir` blindly opens existing .git without verifying configured URL/branch; existing origin drives Pull and configured auth can target it. Host-owned directory is trusted per explicit nonsandbox contract, so not reported as security exploit; reject mismatch or require explicit adopt-existing mode to avoid deployment misconfiguration and stale source identities.
7. Git `WithDir` accepts parent/absolute paths and mutable Fetch follows symlinks; bound revision enforces regular blobs. Docs explicitly say file/Git not sandbox, so no extra security bug. Still validate subdirectory contract and document differing supported trees, including why user-controlled manifests must not select arbitrary host trees.
8. File/Git os.ReadFile and revision io.ReadAll have no byte cap; HTTP1MiB/media10MiB are bounded. Configurable source/capture total limits would improve predictable resource use; host trusted trees assumption can remain. No arbitrary universal cap across legitimate manifests.
9. Git pulls on every mutable Fetch including each transitive import and performs redundant pull after fresh clone. Separate Refresh from reading one source snapshot or use commit binding; avoid hidden refresh storms. Preserve current honest non-atomic mutable bundle disclaimer.
10. Git default global slog logging couples library to application logging and potentially prints endpoint/errors; return structured error/freshness, leave logging to host.
11. `file://` suppresses pull because comment claims no remote; actual clones can have origin. Define intentional frozen-local vs refreshable-local behavior, don't imply transport fact. Host can select revision for frozen semantics.
12. Git exported docs say YAML/yml only though CandidatePaths includes JSON; HTTPFetcher docs similarly omit JSON. `env` comments and ValidatePathForFetch mention fallback although strict environment resolution is implemented.
13. File Stat ignores context entirely; embed Stat maps context.Canceled to ErrTemplateNotFound; remote/git List walkers don't check context during traversal. Unify cancellation error semantics (source-verified, not separately reproduced; can join R04 regression task).
14. File `Stat.Version` RFC3339 truncates subseconds while UpdatedAt preserves precision. Fine advisory metadata if documented, unsuitable content identity; stable captured descriptor already solves identity so do not overload Version.
15. File/embed List enumerate base IDs from all environments even configured environment absent. Existing docs state base-ID enumeration; decide catalog vs available inventory explicitly, don't silently filter unless clean break chosen.
16. File/embed capture holds whole registry mutex across capture and parser work; cold unrelated IDs serialize. Avoid optimizing before measured need, consider per-ID dedupe if catalogs are large. Current immutable snapshots and copies are good.
17. UnderPartialsDir only excludes root relative partial directory from file List even file partials are relative to each main manifest directory; nested partial YAML can surface as prompt IDs. Document allowed partial extensions or align exclusion with resolution, avoid heuristic overreach.
18. mediafetch correctly injects Client, copies client before enforcing HTTPS redirect, retains caller egress ownership, bounds body with nonoverflowing probe. Keep image-only naming/type restriction and missing Content-Type policy explicit; no SSRF sandbox promise. Package opening phrase “safe URL download” should be constrained to HTTPS/body limit rather than imply network policy.
19. Constructor consistency: remote New panics nil Fetcher and cache nil base but returns errors for parser; file/embed errors. Prefer common intentional programmer-misuse vs config-error convention. Typed nil dependencies remain caller contract unless explicit acceptance needed.
20. Portable cache/resource/remote handles separate account reference from authorization, retain state uncertainty, and use host ports: correct boundary. CacheResourceManager, RemoteResponseManager, BatchFileTransport belong here only as provider transport/lifecycle contracts; keep automatic renewals/polling/persistence, agent replay/state machines and retention policy in host/harness.
21. Core ValidateRemoteResponseHandle allows arbitrary HostedTools names and status/state combinations. Keep shape validation separate from adapter capability validation; don't accidentally claim arbitrary restored handles authenticated. Current comments explicitly state account binding != IAM.
22. BatchFileTransport Download ownership exactly-once closure and upload no unknown-acceptance retry are good contracts; add concise capability/ownership examples for custom host transports rather than shipping file storage service.
23. `CacheResourceWireFormat` and RemoteResponseWireFormat have schema/strict decode validation; core cloneRemoteResponseHandle copies nested maps/slices correctly. No additional confirmed alias/cross-scope defect in these root types found; provider implementations belong to provider-agent review.

## Evidence limits
All four repros use exported APIs and local deterministic fixtures. Git stale and HTTP path defects do not depend on hostile callbacks; bounded body fixture is legal io.Reader behavior. Full suite owned by parent. Did not claim source trees sandbox, immutable revision network availability, remote resource live guarantees, or production authorization bypass. No implementation changes.


---

# Ревью prompty: capture, usage, OTel, request-local budgeting

База: SHA 085b18ec. Исходники не изменены. Просмотрены capture.go, capture_report.go, capture_metadata.go, adapter/capture.go, adapter/client.go, usage.go, ext/otelprompty/{otel,telemetry,operations}.go, ext/truncate/{contracts,truncate,groups,estimate}.go, middleware/contextx/contextx.go, их тесты и документация.

## Подтверждённое замечание реализации

### O-F01 [P2] Sync capture неверно классифицирует известную cancellation как transport

Refs: adapter/client.go:53–56; adapter/capture.go:37–65; adapter/client.go:156.

При ошибке из ProviderAdapter.Execute синхронный executor безусловно передаёт `"transport"` в canonical terminal. Для того же `context.DeadlineExceeded` streaming classifier возвращает `"canceled"`. Это происходит после входа в Execute, даже когда родительский контекст жив (например, адаптер имеет собственный deadline). Оригинальная ошибка сохраняется, лишнего replay нет, но захваченная запись сообщает другую категорию, чем stream/OTel. Произвольная локальная ошибка адаптера также автоматически становится transport: API Execute не даёт доказательств transport stage.

Репро: /tmp/prompty-observation-repro_test.go; overlay /tmp/prompty-observation-overlay.json; результат /tmp/prompty-observation-repro.log. Команда из корня prompty: `GOCACHE=/tmp/prompty-review-go-cache go test -overlay=/tmp/prompty-observation-overlay.json -run '^TestReviewCaptureExecuteClassification$' -count=1 -v ./adapter` — PASS как диагностический тест текущего поведения:

```
error=context deadline exceeded sync=transport native_helper=canceled after=true
error=local provider preparation error sync=transport native_helper=transport after=true
```

Исправление: единый safe classifier для sync/buffered/native canonical capture; известные cancellation/schema/parse/capture категории проверять явно, для неизвестных ошибок использовать operation/unknown, transport — только при наличии принятого источника доказательства. Не смешивать error category с отдельным `AfterDispatch`; последнее остаётся «вызов исполнителя мог начаться», не подтверждением HTTP IO. Не экспортировать raw error text и не менять retry policy.

AAA: Arrange валидный checked fake adapter, alive caller context, Execute возвращает wrapped DeadlineExceeded, Canceled, arbitrary error, отдельно typed transport. Act sync/buffered/native. Assert одинаковая классификация известных причин, исходная errors.Is-идентичность, unknown не transport без доказательств, AfterDispatch true, provider outcome не выдуман. Репро проверяет sync и helper напрямую; полный native паритет — требование будущего regression test, а не заявление о запущенном provider streaming fixture.

## Отдельные проектные решения / странные места (не дополнительные доказанные дефекты)

| ID | Место | Решение |
|---|---|---|
| O-D01 | capture.go:164,287,394 | Фраза `bounded synchronous backpressure` не равна bound памяти/latency: emitMu сериализует callbacks, Failures растёт на каждый failing chunk. Уточнить контракт и при необходимости агрегировать повторы с count/first/last + dropped marker. Не вводить собственную очередь или backend. |
| O-D02 | capture.go:104,378; adapter/capture.go:163 | MaxBytes ограничивает только окончательный Payload; исходная SDK сериализация, metadata/digests, число records не ограничены. Это уже честно отмечено в поле, но добавить пример large payload и явный предел sink/retention на стороне хоста. Не обрезать JSON молча. |
| O-D03 | capture.go:286–317 | Emit не прерывает ожидание emitMu по отмене и вызывает projector до ctx.Err проверки. Для публичных concurrent callers задокументировать serialized/backpressure cancellation semantics либо сделать admission cancellable; проверять контекст перед callback полезно. Это не найденный дедлок: re-entry прямо запрещён, callbacks обязаны honor context. |
| O-D04 | capture.go:207,213; ext/truncate/estimate.go:37 | Typed-nil sink/projector не распознаётся, тогда как truncate использует nilPort. Решить единый контракт для injected ports (invalid config vs caller misuse), не размазывать reflection check по всему API без необходимости. |
| O-D05 | capture_metadata.go:28–40 | SchemaDigests не валидируются (role/name/digest), тогда как usage/status/outcome валидируются. Зафиксировать trusted adapter metadata vs portable contract boundary; если strict DTO — добавить точную validation, если opaque diagnostic — не называть Validate полной валидацией содержимого. |
| O-D06 | ext/otelprompty/otel.go:24; operations.go:30,72,227,314 | Sync Invoker имеет defer span.finish, resource wrappers — только normal-path finish. Panic из injected port оставляет resource span незавершённым; синхронный generation span заканчивается, но без panic category. Выбрать единый panic cleanup контракт: defer end, panic дальше, безопасная категория без panic payload; не превращать panic в success/error-return fallback. Это hardening caller panic, не обычный-return дефект. |
| O-D07 | ext/otelprompty/otel.go:25,79 | Observability middleware валидирует ToolScope до underlying invoker, хотя README требует checked Invoker. Избыточная policy в tracing; решить observer-only wrapper над checked port или явно сохранить defense-in-depth и parity tests. Не делать OTel самостоятельным admission engine. |
| O-D08 | ext/otelprompty/telemetry.go:105,139 | Global tracer fallback явно документирован и стандартен для OTel. Оставить; injected tracer/provider предпочтительны для изоляции. Убирать fallback ради чистоты не требуется. |
| O-D09 | ext/otelprompty/operations.go:107–141 | Сложный fallback при failed ObserveLifecycle сохраняет original remote result и закрывает исходный stream. Нужен чёткий ownership contract и regression already-started/closed malformed port, чтобы telemetry не управляла чужим lifecycle неожиданно. Для корректного fresh lazy port основной путь без второй producer loop — оправдан. |
| O-D10 | ext/otelprompty/telemetry.go:204–248; README | Сохранить разделение: logical spans в prompty, meters/pricing/limits/aggregation в metry/service, routing/retry/reconciliation в routery/host. Known-only usage, resource fetch suppress billing — удачный контракт; не добавлять attempt metrics без физического hook. |
| O-D11 | ext/truncate/truncate.go:53–105 | Полное переоценивание кандидата корректно для non-additive estimator, но O(groups × execution-size) + repeated clone/MarshalExecution может быть дорого. Задокументировать стоимость; оптимизация только через явный additive/incremental estimator contract после benchmark, а не subtract counts по умолчанию. |
| O-D12 | ext/truncate/groups.go:78–121 | Глобальное соединение всех opaque-state messages и защита ID-less/ambiguous exchanges намеренно conservative. Это может сделать старую историю неусекаемой, но не «лишний fallback»: нельзя распарсить/переписать provider signatures generic кодом. Оставить и дать recipe explicit Dependencies/CurrentTurnStart. |
| O-D13 | ext/truncate/README.md; middleware/contextx/contextx.go:82 | Budget middleware делает estimate/observer в ExecuteStream при создании handle, хотя provider stream остаётся lazy. Это прямо описано как IO-lazy contract, не нарушение provider laziness. Документировать estimator/Observe timing и cancellation; если хотят полностью lazy transformation — отдельный осознанный breaking design, а не скрытая смена. |
| O-D14 | ext/truncate/contracts.go; middleware/contextx | `truncate` фактически remove-only message-group budgeting; `contextx` слишком похоже на contexty и Go context. При clean break рассмотреть requestbudget/budget middleware, не заводить алиасы без конца. Область остаётся request-local adapter-facing budget; conversation assembly, persistence, retrieval, summarization, memory и plan policies принадлежат contexty/memy/host. |
| O-D15 | ext/truncate/estimate.go; README | CharFallbackCounter выбран явно в примере; Known означает наличие оценки, не точность tokenizer. ScopeMessages честно исключает tools/schema/native framing/output reserve. Сохранить различие и не обещать model window safety; provider-specific projection estimator возможен через caller port, без pricing/model catalog в core. |
| O-D16 | ext/otelprompty/otel_test.go:142,173,193 | Старые комментарии тестов говорят latency_ms, но текущий extension пишет spans/attributes и не экспортирует такой legacy field. Обновить тестовые комментарии с фактической проверкой; README migration уже актуальнее этих комментариев. |

## Что проверено и следует сохранить

- Default capture не отдаёт Payload/endpoint/request-response IDs; host-redaction.md честно требует allowlist для остальных caller-controlled строк. Утверждений «автоматически безопасен любой metadata» нет.
- Projection bytes/semantic/redacted/complete проверяются до sink; durable требует capability и per-write ack; physical attempts не синтезируются из invocation ID. Ошибки после dispatch типизированы и не запускают повторный вызов.
- Capture/Observation snapshots клонируют payload, usage.Known, metadata, resources; ошибки сохраняют identity с запретом host mutation. No discovered race в просмотренных обычных путях; новый общий race suite не запускался этим агентом.
- Usage validates отрицательные/unknown/duplicate counters, не выдумывает total composition; OTel emits only Known counters, не повторяет billing на Get/Cancel/batch Results.
- Truncate validates execution before удаления, защищает current turn/system/developer, whole turn, tool exchanges и opaque dependencies; estimator receives clone, re-estimation rejects changed scope, advisory accepts только валидный unsatisfied report. Не найден обход protection через strategy.
- Никаких live provider/API вызовов не делалось. Новое доказательство только targeted overlay test; внешний snapshot OTel conventions не перепроверялся, поэтому рекомендаций «обновить к latest» не выдвигаю.


---

# prompty — architecture, docs, codegen and release review

Snapshot: 085b18ec, 2026-10-07. Read-only production source. Public CLI fixtures and actual copied release script executed solely under temporary directories/local bare remotes. Current acceptance is `.cursor/task/task38.md`–`task44.md`; historical task37 is not current proof.

## Confirmed defects

### A1 [P1] Release captures untracked local files and publishes unrelated tags
- Source: `scripts/release.sh:31–36` tracked-only clean check, `:93` git add ., `:114` git push origin --tags.
- Repro `/tmp/prompty-review-release.py` copies actual script unchanged. Local clean tracked repo + private-untracked.txt + scratch-local tag; invoke bash release.sh patch . with confirmation. Exit0, remote v0.0.1 contains private-untracked.txt, remote tags include scratch-local and v0.0.1. No real remote touched.
- Evidence `/var/folders/46/5ywmz5gj26n7mnky51gd60g00000gn/T/prompty-release-review-1n1zwscp/success.log`.
- Fix: release preparation from explicit source commit in isolated staging checkout; stage only named module manifests; validate full intended diff and module list; publish only explicit newly-created tag refs. Untracked user files must never become release payload. Prefer atomic push for release ref set; no promise every remote supports atomic.
- AAA: local bare remote, tracked clean plus untracked fixture and unrelated tag; actual script; fixture excluded and unrelated remote tag absent, intended release refs point to verified commit.

### A2 [P2] Failed release leaves detached HEAD and stale release tags
- Source: `scripts/release.sh:78–80,103–118`; set -e exits before restoring original branch, no recovery trap; newly created local tags retained and feed next version computation.
- Same actual-script fixture, remote pre-receive rejects push. Exit1, `git branch --show-current` empty, local v0.0.1 exists, remote tags empty. Evidence same directory failure.log.
- Fix: isolate preparation and preserve original checkout; record exact tag set and transaction outcome, explicit safe resume/recovery rather than silently bumping a fresh patch. Never delete unrelated or potentially published refs without reconciliation. Handle detached starting state explicitly. Shell trap alone cannot prove remote rollback.
- AAA: remote hook rejects; verify checkout/working files restored, no silent next-version increment, failure report identifies unpublished local refs; exercise uncertain/partial push separately.

### A3 [P2] Codegen normalizes different source filenames into one output and succeeds with broken consumer
- Source `cmd/prompty-gen/main.go:253–268`. `a/my-prompt.yaml` id alpha and `b/my_prompt.yaml` id beta are distinct accepted manifests; replacing hyphen by underscore produces same my_prompt_gen.go. Shared output references both types, per-manifest second write overwrites first.
- Exact public CLI fixture `/tmp/prompty-codegen-review`, command `GOCACHE=/tmp/prompty-review-go-cache go run ./cmd/prompty-gen -config /tmp/prompty-codegen-review/prompty.yaml` from repo root exits0 and prints my_prompt_gen.go twice. Consumer `GOCACHE=/tmp/prompty-review-go-cache GOWORK=/tmp/prompty-codegen-review/go.work go test ./...` in `/private/tmp/prompty-codegen-review` fails undefined AlphaInput/AlphaRecipe/AlphaPrompt.
- Important falsification: identical basename prompt.yaml in different dirs is already rejected by alias collision guard. Do not claim that simple case silently overwrites; normalized distinct basenames above bypass guard.
- Fix: derive complete output path/symbol inventory before writes; reject collisions or use deterministic injective names. Include shared filename and Go identifier collisions (foo-bar/foo_bar etc.) in inventory. Generate staging content then publish validated files. Never overwrite arbitrary user files.
- AAA: distinct valid IDs and normalized colliding filenames; no successful partial output, actionable collision identifies both sources; valid noncolliding fixture compiles; check Go-symbol and shared-file names too.

## Separate design / oddity register (not extra confirmed bugs)

1. Core/package topology is substantially correct: vendor SDKs isolated in modules, OTel optional module, no direct dependency on sibling libs. Keep it; no blanket split into another framework.
2. README says generated recipes primary boundary despite equal direct BYOT support. Lead with minimal direct execution and optional manifest workflow; generated catalog must remain optional.
3. `NewStructuredExecutor` owns growing private scratchpad and error-driven assistant/feedback append (`executor.go:8–59`). This is host orchestration policy on prompt-domain boundary. Prefer one-shot error/result + explicit pure feedback builder consumed by host; if retained mark optional, sequential-only, bounded by host and distinguish provider attempt vs agent run. No hidden loop exists currently.
4. `ToolInvoker`/one-shot `ExecuteTools` should remain scope verification and dispatch boundary only. Approval, parallel fanout, compensation/retries, session scheduling belong toolsy/host. Avoid layering an alternate runtime around current API.
5. `ext/truncate` now implements execution-aware dependency-preserving budget mechanics. Keep compatibility with caller estimator/provenance contracts; decide explicit ownership relative to contexty: prompty canonical execution adapter/minimal truncation vs contexty full context assembly. Do not pull memory/retrieval/ranking into prompty.
6. `CharFallbackCounter` deliberately estimates runes/4 and fixed media penalty256 (`token.go:7–35`). Rename to explicit heuristic counter or preserve name with coverage warning. Never treat as model window proof or silently substitute in checked budgeting.
7. Runtime terminology (`PromptRuntimeOptions`, `RuntimeRecipeCheckpoint`, `RuntimeOverlay`, `ToolScope`) sounds wider than actual render/invocation contracts. Clarify godoc and consider PromptMaterialization/ExecutionBindings names where accurate; do not mechanically rename all Runtime occurrences.
8. `ManifestDescriptorVerifier` vs snapshot capture ports are justified distinct capabilities. Preserve immutable source verification; don't simplify back to verify-then-read TOCTOU.
9. Generated package has large repeated recipe APIs/NoLate variants. Measure maintenance size and emitted API; prefer internal generators sharing templates, avoid generic runtime framework or reflection fallback solely to shorten generated files.
10. Codegen LoadConfig defaults version1 but accepts arbitrary nonempty Version (`config.go:50–79`), accepts only first YAML document, little empty-package validation. Decide explicit accepted version and strict complete-document contract; fail config typos early. No claim this bypasses runtime prompt validation.
11. Codegen whole-directory output ownership/stale generated file cleanup is unspecified; manifest deletion/mode switch can leave old API. Define generated-only manifest inventory, atomic publish and cleanup constrained to owned files. Never recursive delete consumer files.
12. Source alias guard rejects same basename in different directories even with distinct explicit IDs. Fail-closed is safe but limits recursive query use. Document or replace implicit basename alias with explicit unambiguous lookup.
13. Identifier collision inventory should include normalized schema property names and public generated helper names, beyond output filename defect. Do not label each hypothetical collision separately before repro.
14. Makefile discovers modules with find; README calls go.work authoritative. Check set equality and make one declared inventory authoritative instead of relying on coincidentally matching lists.
15. CI `.github/workflows/ci.yml` only go test ./... per module; Makefile adds `cmd/prompty-gen/testdata/gen_out`, excluded automatically by Go test traversal. Add explicit generated consumer job/check and reproducible regeneration diff. Some generator tests compile their temp consumers, which is useful but not identical to checking committed gen_out.
16. Release preparation must validate published module graph with GOWORK=off, not workspace-only compile. Current replacements and v0.0.0 changes hidden by workspace; consider explicit publishable modules vs examples. Do not assume current workspace tests prove tagged modules install.
17. release-break permits v1→v2 by number without semantic import path migration. Define supported prerelease major range or enforce versioned module/import migration. Current v0 behavior not itself bug.
18. `sed -i ''` makes release script macOS-specific despite Linux CI. Either document host requirement or use portable module-aware edit tool; validate portability before claiming release supported on CI.
19. MIT root LICENSE exists. For module distribution verify license inclusion in published module archives, dependency notices and optional module docs; don't invent legal/compliance barrier.
20. Current contracts and acceptance docs are unusually thorough (schema/exchange/tools/snapshot, provider matrix with offline/live separation, migration38–43). Keep historical audit reports immutable but clearly marked superseded; avoid duplicate current normative requirements spread across task37 vs root docs.
21. Concurrency/ownership API table missing in main docs: sequential stateful executor, lazy single-consumer streams, caller mutation rules on DTOs, clone/capture ownership, registry/cache concurrency. Add before consumers infer goroutine safety from successful race suite.
22. Stream/capture lifecycle complexity is largely justified by exact state/fidelity/partial outcome invariants. Simplify with shared internal helpers after conformance, not by adding silent repair/fallback.

## Documentation changes confirmed from code

- README:443 advertises `go run ./examples/basic_chat` from root. Actual execution from root fails `Plan: prompty: template not found in registry: "support_agent"` before any provider IO, because example main.go:23 creates fileregistry.New("."). Fix command to cd example dir or embed/resolve manifest consistently. Do not claim live provider test ran. Public repro completed with no credentials/network.
- README:438 zero-allocation rendering claim is broader than evidence: pooled maps/buffers don't prove zero allocations for plan/clone/typed binding. State benchmark numbers for specified path/toolchain or soften claim.
- README:436 module inventory discrepancy with Makefile; include cmd/OTel modules and generated consumer exact validation command.
- README main abstractions says Registry verifies descriptors although ordinary BYOT Registry.Plan remains unverified. Name ManifestCheckpointRegistry/capture port for verification guarantee.
- README current quickstart is a generated scaffold (`your/module/prompts`) without immediately supplied manifest/config; link complete reproducible path or begin direct SimpleChat example.
- Document minimum Go1.26.3 (all go.mod), cancellation not rollback, unknown acceptance/retry ownership, capture privacy, expected profile provenance/actual SDK transport identity, and offline fixtures not live endpoint certification. Much already exists in contract docs: expose a compact navigation/index instead of duplicating prose.
- Package doc.go only describes templates and multimodal rendering; link checked execution, state/streams and contracts for GoDoc users.

## Validation limits

No source edits; no release/issue publication. Parent owns full lint/race. Public codegen compile used temp workspace matching repo module set (GOWORK=off failed on unavailable old dependency cache; unrelated to codegen defect). No live provider calls. Three implementation defects above (1P1+2P2), docs corrections separated; 22 design decisions not false bug count.


## Итог выполнения

Шесть этапов выполнены последовательно, каждый принят двумя независимыми reviewer и закоммичен: d11848d, c1ec3d4, bbd4fd1, d3bd29c, cbc9772, f7e9ea2. Итоговая приёмка обнаружила дополнительный случай S1 с recursive anonymous embedding; поправка отдельно принята обоими reviewer. Полнота всей задачи:181/181 (100%), корректность:PASS. Все141 design items имеют решения. Проверки и границы доказательств: [acceptance record](../../docs/task45-acceptance.md). Реальные releases и live provider calls не выполнялись.
~~~~~~~~
