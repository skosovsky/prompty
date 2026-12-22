---
id: 0053
title: "Согласование схем Gemini у потребителя"
status: done
priority: low
created: 2026-10-11
---

# Согласование схем Gemini у потребителя

## Зачем

Не терять ограничения схемы у потребителя.

## Что сделать

Проверить совместимость нативной схемы с клиентским примером.

## Критерии готовности

Потребитель компилируется с проверенной версией адаптера.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит 1538c45](https://github.com/skosovsky/prompty/commit/1538c45414c31a1e1283907a1295327d6f22b6f2).

Прежний путь `.cursor/tasks/post-review-gemini-consumer-schema-parity.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Довести Gemini native JSON Schema до проверенной parity с Kosmify

Статус: DONE. Выпущено v0.16.6; SDK-блокер удаления schema transport Kosmify закрыт. Это продолжение выполненной задачи `post-review-gemini-native-schema.md`, а не повторная реализация native mode.

## Основание и результат

Опубликованный `github.com/skosovsky/prompty/adapter/gemini@v0.16.5`, source SHA `ee1b7b8234d41f545f48489e7d11a3e86106500b`, реализует намеренно узкий native subset. Потребитель поддерживает больше: ациклические локальные `$defs/$ref`, `anyOf`, `format`, `prefixItems`, `minItems/maxItems`, `propertyOrdering`. Изолированное сравнение admission воспроизвело отказы SDK на схемах, принимаемых host mapper. Локальный SDK при постановке: `47d08b422f48fa601437523979a6286d34937743`.

Результат задачи: существующий native mode через публичный checked adapter покрывает требуемые consumer scenarios, сохраняет точную schema на wire и позволяет убрать schema-specific MapSchema/Translate overrides. Host Execute с budget/timeout/telemetry остаётся ответственностью приложения. Предыдущий PASS двух native-schema fixtures не считать полной parity.

Исследование и probe: `../ai-libs/reviews/kosmify-post-upgrade-2026-10-11/prompty-v0165-schema-parity.md`, `../ai-libs/reviews/kosmify-post-upgrade-2026-10-11/evidence/prompty-v0165-schema-parity/` (пути от корня prompty).

Официальные контракты: [GenerateContent](https://ai.google.dev/api/generate-content), [Go GenAI v1.72.0](https://raw.githubusercontent.com/googleapis/go-genai/v1.72.0/types.go). Документированное наличие keyword не заменяет проверку его формы и endpoint/model profile. Output и tool-parameter contracts сверять отдельно. Не обещать live certification по offline fixtures.

## Границы

- Расширить существующий `WithNativeJSONSchema`; второй mode, schema framework, generic resolver service и новые зависимости между AI-библиотеками не нужны.
- Не менять default typed mode, original-schema validation, caller-owned profile binding, retries и telemetry.
- Не inline/flatten refs, не отбрасывать keywords и не делать fallback на typed ResponseSchema. Не fetch внешние ресурсы.
- Не менять промпты, схемы и rubrics Kosmify ради прохождения проверки. Consumer-пробы выполнять в отдельной копии: основной Kosmify находится в активной работе.
- Source resolution генератора уже поддерживается; его доработки в эту задачу не входят.

## Точные точки изменения

| Файл / символ | Работа |
|---|---|
| `adapter/gemini/native_schema.go`: `validateNativeSchema` | Расширить строгий обход schema positions и type checks keyword |
| Там же: `mapNativeSchema`, `validateNativeExecution` | Переиспользовать одинаковую admission-функцию; сохранить identity/role checks, tool object-root |
| Новый приватный `adapter/gemini/native_schema_references.go`, если нужен | Локальная индексация JSON Pointer, resolution и cycle check; без публичного resolver API |
| `gemini.go`: `applyToolsAndResponseFormat` | Только если необходима коррекция передачи проверенного schema; native transport уже реализован |
| `native_schema.go`: `preserveNativeSchemaNumbers` / `preserveSchemaNumbers` | Сохранить существующий exact-number hook; проверить числа во вложенных `$defs`/branches, composition с caller hooks |
| `native_schema_test.go`, новый `native_schema_references_test.go` | Положительные и отрицательные checked/wire fixtures, а не только MapSchema unit tests |
| `adapter/gemini/README.md`, связанные capability docs | Обновить subset/ограничения и реальную consumer matrix; убрать утверждение о запрете всех refs |

Consumer anchors (пути относительно Kosmify):

- `internal/infrastructure/ai/gemini/json_schema_mapper.go`: `mapNativeJSONSchema`, `validateNativeJSONSchema`;
- `json_schema_references.go`: `rejectNativeJSONSchemaCycles`, `indexNativeJSONSchema`;
- `json_schema_references_test.go`: `TestCheckedJSONPreservesAcyclicReferencesAndPropertyNames`, `TestCheckedJSONRejectsRecursiveSchemasBeforeDispatch`;
- `checked_json_test.go`: `TestCheckedJSONNativeSchemaTransportPreservesExactConstraints`, `TestCheckedJSONNativeSchemaRejectsUnmappedSemanticsBeforeDispatch`;
- `checked_json.go`, `checked_tools.go`: boundaries для пробной замены host schema overrides.

## Алгоритм: ссылки без преобразования schema

1. Декодировать существующим `SchemaDocumentAsMap`, сохраняя `json.Number`. Обходить ключи детерминированно. Проверять только schema positions: корень, значения `properties`/`$defs`, schema-valued `items`/`additionalProperties`, элементы `anyOf`/`prefixItems`. Имена properties, instance values и enum values не являются keyword/schema positions.
2. Накапливать `map[JSONPointer]schemaNode` и структурные edges между schema positions. Для диагностик экранировать сегменты `~ -> ~0`, `/ -> ~1`. Не переписывать исходную map/JSONDocument.
3. `$defs` должен быть object с schema objects. `$ref` — string с локальным fragment JSON Pointer `#/...`. URI-fragment percent-decoding выполнять один раз, затем строго разрешать RFC6901 path, включая `~0/~1`; malformed escape, missing/non-schema target — отказ. Пустой root reference, anchor-reference, remote URI и resource identities не включать автоматически: текущий host их не требует как допустимые refs.
4. Добавить reference edges и проверить DFS colors: gray target означает cycle, black target — допустимый shared target. Структурные edges необходимы, чтобы увидеть ссылку потомка на предка. Отклонять direct/indirect/optional/nullable cycles одинаково; ограниченное provider unfolding не обещает exact fidelity.
5. При `$ref` отклонять semantic siblings, которые provider не сохраняет. Исключение для `$`-prefixed keyword не означает разрешение неизвестных `$id/$dynamicRef`: каждый keyword всё равно проходит allowlist. Обычное property с именем `$ref` проходит как имя property.
6. Если `$anchor` встречается в реальном consumer contract, отдельно проверить допустимость его формата и preservation на выбранном endpoint; не добавлять anchor-reference resolution в эту задачу. При unsupported нужной форме зафиксировать блокер полной parity, не удалять её из consumer схемы.
7. Возвращать clone исходной schema с прежней `SchemaMapping` semantics. Direct Translate и checked Prepare используют одну admission-логику. Checked core может отвергнуть malformed schema раньше через SchemaCompilationError: это допустимо при нулевом dispatch, не требует переупаковки всех ошибок в SchemaFidelityError.

## Остальные подтверждённые различия

Довести конечную matrix требуемых host forms, а не объявлять cleanup завершённым после одного `$ref`:

- `anyOf`: непустой массив допустимых schemas, preservation branches. `oneOf` не добавлять: provider может трактовать его как anyOf.
- `prefixItems`: массив schemas, проверка каждого schema position и точное сохранение порядка.
- `minItems/maxItems`: неотрицательные целые JSON numbers, без float64 loss. Взаимосвязи и original schema validity остаются в checked core; native admission проверяет представимость provider contract.
- `format`: тип string и конечный documented набор для actual endpoint/role; не разрешать произвольный format вслепую.
- `propertyOrdering`: массив строк с порядком без изменения payload; проверить documented ограничения endpoint.
- Формы `type` и `$anchor`, которые текущий host допускает шире SDK: инвентаризировать реальные fixtures/schemas и включить только необходимые документированные формы. Не считать loose host validator эталоном корректности всех значений.

Сначала зафиксировать таблицу «consumer fixture → output/tool role → supported form → positive/negative test». Нужную форму нельзя тихо переименовать в unsupported, а потом закрыть задачу как full parity. Если официальный контракт и требование consumer несовместимы, описать конкретный блокер и сохранить host protection; не расширять scope до новой продуктовой политики.

## AAA и условия приёмки

- [x] Shared target, escaped pointer `a~1b~0c`, percent-encoded pointer `%76alue` проходят checked adapter; exact wire сохраняет `$defs/$ref`, исходный execution не мутирует.
- [x] Property с именем `$ref` не интерпретируется как ссылка.
- [x] Direct/indirect/optional/nullable cycles, external/dangling/non-schema refs, invalid pointer и запрещённые siblings дают отказ до I/O; dispatch counter=0.
- [x] Все требуемые формы из matrix остальных различий покрыты positive/negative fixtures. Full cleanup не объявляется при остающемся несовпадении.
- [x] Output и tools проверены отдельно через fake HTTP transport и настоящий GenAI serialization. Tool root остаётся object; не обходить его для root ref.
- [x] Числа >2^53 и decimal constraints внутри `$defs`, items и branches сохраняются на wire. Caller request hooks, original-schema validation, immutable caller input и existing typed mode tests не регрессируют.
- [x] Provider response, нарушающий constraints через referenced target, отвергается checked original-schema validator; successful transport не равен успешной validation.
- [x] Consumer tests выполняются в копии Kosmify с удалёнными schema overrides и публичным native mode; неизменённый host workaround не может обеспечить ложный PASS. Не изменять fixtures, чтобы спрятать несовпадение.
- [x] После focused fixtures проходит весь пакет Gemini consumer. Existing generically unrelated failures отделены с evidence, но failures затронутого контракта блокируют приёмку.
- [x] Docs соответствуют проверенному subset. Опубликованный релиз подтверждён без local replace; consumer parity повторена на нём.

Команды из корня prompty:

```sh
(cd adapter/gemini && GOWORK=off go test -race -count=1 ./...)
(cd adapter/gemini && GOWORK=off go vet ./...)
make lint
make test
make test-integration
make test-e2e
```

Команды из отдельной копии Kosmify после пробной замены schema overrides:

```sh
go test -count=1 ./internal/infrastructure/ai/gemini -run '^(TestCheckedJSONNativeSchema.*|TestCheckedJSONPreservesAcyclicReferencesAndPropertyNames|TestCheckedJSONRejectsRecursiveSchemasBeforeDispatch)$'
go test -race -count=1 ./internal/infrastructure/ai/gemini
```

Сначала source check допустим с explicit local replacement в копии; после release повторить с опубликованными согласованными core/Gemini версиями, `GOWORK=off` и без replace. Одного regex `^TestCheckedJSONNativeSchema` недостаточно. Live/paid calls не требуются и не выполняются без отдельного указания.

## Приёмка двумя независимыми субагентами и релиз

A самостоятельно проверяет reference resolution, graph/cycles, schema fidelity, error paths, exact numbers и регрессии. B самостоятельно проверяет полный consumer scope, output/tool contracts, endpoint assumptions, документацию, отсутствие обходов/оверинижиниринга и реальность parity без host mapper. Каждый даёт verdict и evidence по каждому критерию, читая actual code и tests.

Исправить подтверждённые замечания, повторить затронутые tests и review. Приёмка — APPROVE обоих на одном final code SHA, без невыполненных обязательных проверок. NOT RUN не считать PASS. Не ослаблять критерии ради закрытия задачи.

Выпустить через существующий `make release-patch` при совместимом расширении; при обнаруженном break использовать предусмотренный репозиторием release path. Не создавать теги вручную в обход проверок. Проверить remote основную ветку с fix, tags затронутых modules, CI на верном SHA, module download Origin/checksums и consumer на published versions. Release-only metadata изменения допустимы; иной code diff требует повторной приёмки. До подтверждения публикации — «код принят, релиз не подтверждён».

В этом документе записать итоговую matrix, commands/results, SHA, verdict A/B, фактические module versions и остаточные блокеры. Изменение production Kosmify выполняется отдельной задачей 01 после этого handoff.

## Goal для запуска в корне prompty

```text
Выполни .cursor/tasks/post-review-gemini-consumer-schema-parity.md полностью.
Сверь текущий код и опубликованные версии, затем расширь существующий Gemini
native mode до требуемой consumer parity. Не реализовывай native mode заново.
Закрой локальные ациклические refs и остальные подтверждённые несовпадения
по конечной matrix, сохраняя fail-closed, точные числа и original-schema validation.
Не меняй промпты и активное дерево Kosmify; проверяй consumer в отдельной копии
без schema overrides, через публичный SDK API.
Выполни AAA-регрессии, полный затронутый consumer package и проверки библиотеки.
Запусти двух независимых reviewer-субагентов A/B по ролям задачи.
Исправь замечания и получи APPROVE обоих на одной финальной версии кода.
Выпусти исправление существующим make release path; проверь source/tags/CI/modules
и повтори consumer parity на опубликованных версиях без replace.
Запиши evidence и результат в задачу. Неполная parity, обязательный NOT RUN
или неподтверждённая публикация не считаются завершением.
```

## Выполнение 2026-10-11

Статус: DONE. Проверка выполнена только offline; live/paid calls не выполнялись.

### Конечная matrix

| Consumer fixture / inventory | Role | Поддерживаемая форма | Positive / negative evidence |
|---|---|---|---|
| `TestCheckedJSONPreservesAcyclicReferencesAndPropertyNames` | output; SDK дополнительно tool | Shared target, `a~1b~0c`, `%76alue`, property `$ref` | Consumer unchanged; `TestNativeSchemaConsumerFormsOnWire` shared/escaped/encoded/property |
| `TestCheckedJSONRejectsRecursiveSchemasBeforeDispatch` | output; SDK дополнительно tool rejection | Direct/indirect/optional/nullable cycles запрещены | Consumer unchanged; `TestNativeSchemaReferenceFailuresBeforeDispatch` |
| `TestCheckedJSONNativeSchemaTransportPreservesExactConstraints` | output; SDK дополнительно tool | Exact large integer/decimal, additionalProperties | Consumer unchanged; existing SDK exact-constraints + referenced/branches wire fixtures |
| `TestCheckedJSONNativeSchemaRejectsUnmappedSemanticsBeforeDispatch` | output | Fail-closed unsupported keywords | Consumer unchanged; SDK shape/reference negatives, zero dispatch |
| Original parity probe `anyOf` | output/tool | Nonempty array of schema objects; nullable branches | SDK forms; empty/nonarray/nonobject negatives |
| Original parity probe `prefixItems` | output/tool | Ordered array of schema objects | SDK forms; nonarray/nonobject negatives |
| Original parity probe `minItems/maxItems` | output/tool | Nonnegative integral JSON numbers | SDK forms; negative/fraction/string/bool negatives |
| Original parity probe `format=date` | output/tool | `date`, `date-time`, `time` strings | SDK date/time/date-time; unknown/uuid/nonstring negatives |
| Original parity probe `propertyOrdering` | output/tool | Ordered string array | SDK forms; nonarray/nonstring negatives |
| `configs/seeds/protocol_templates.yaml` nullable type | output/tool | Single JSON type or pair concrete type + null | SDK forms; empty/duplicate/nonnullable/nonstring/unknown negatives |
| `$anchor` inventory | no required native consumer use found | Outside admitted subset; anchor refs rejected | SDK keyword/reference negatives; no consumer schema edited |
| Tool parameter root contract | tool | Explicit `type: object` | SDK role fixtures; root reference/array roots must reject |

Contracts checked separately: [GenerateContent native response JSON Schema](https://ai.google.dev/api/generate-content#v1beta.GenerationConfig), [FunctionDeclaration parametersJsonSchema](https://ai.google.dev/api/generate-content#FunctionDeclaration), [structured output formats/nullable types](https://ai.google.dev/gemini-api/docs/structured-output), [GenAI v1.72.0 DTO](https://raw.githubusercontent.com/googleapis/go-genai/v1.72.0/types.go). Output documented keyword list is finite; tool field explicitly accepts JSON Schema with object parameters, independently of typed OpenAPI `parameters`. Property ordering is a string array preserved verbatim; no endpoint/model capabilities are inferred. Format subset follows documented native string formats, not permissive legacy typed mapper UUID behavior.

Consumer copy: `/tmp/kosmify-prompty-parity`, snapshot of tracked and untracked nonignored current Kosmify files; source tree unchanged. Schema-specific `checkedJSONAdapter.Translate`, `checkedJSONAdapter.MapSchema`, `checkedToolAdapter.Translate` and `checkedToolAdapter.MapSchema` removed in the copy. Adapter constructors opt into public `geminiadapter.WithNativeJSONSchema()`. Host Execute/parse, budget/timeout/telemetry retained. Initial full-package run exposed two continuation content-number failures because the removed wrapper also provided a generic contents precision hook. The copy retains a contents-only request hook inside host Execute, composing the SDK hook; it never rewrites tools or response schemas. The rerun passed the full Gemini package. Private mapper helpers remain only for standalone legacy unit tests, never checked execution; no test/fixture/prompt schema changes.

Evidence logs: `/tmp/prompty-parity-evidence/`. Source probe explicitly replaces core/Gemini only in consumer copy. Published repeat must remove those replaces, retain unrelated Deepgram fork replacement, use `GOWORK=off` and aligned published versions.

### Source acceptance

Final code/source SHA: `1538c45414c31a1e1283907a1295327d6f22b6f2` (`fix(gemini): preserve acyclic native schemas and consumer forms`). Base: `47d08b422f48fa601437523979a6286d34937743`. Existing dirty changes to the preceding native-schema task were not staged or overwritten; release runs the unchanged existing Makefile/script from a clean `/tmp/prompty-parity-release` clone of accepted source.

| Command | Result |
|---|---|
| `cd adapter/gemini; GOWORK=off go test -race -count=1 ./...` | PASS, entire module; final run 5.743s |
| `cd adapter/gemini; GOWORK=off go vet ./...` | PASS, exit 0 |
| `make lint` | PASS, zero issues across all modules |
| `make test` | PASS, fresh race tests across all modules |
| `make test-integration` | PASS, all modules |
| `make test-e2e` | PASS, all modules |
| Copy: `GOWORK=off go test -count=1 ./internal/infrastructure/ai/gemini -run '^(TestCheckedJSONNativeSchema.*\|TestCheckedJSONPreservesAcyclicReferencesAndPropertyNames\|TestCheckedJSONRejectsRecursiveSchemasBeforeDispatch)$'` | PASS 0.811s, all requested fixtures including references |
| Copy: `GOWORK=off go test -race -count=1 ./internal/infrastructure/ai/gemini` | PASS 7.922s, entire affected consumer package |

Writable `/tmp/prompty-parity-cache` and `/tmp/prompty-parity-lint` caches used. `gemini-module-race.log` is the explicit Gemini module evidence; an early `gemini-race.log` was accidentally overwritten by a concurrent root-module command and is not used as module evidence.

Reviewer A `/root/review_a`: **APPROVE**, SHA `1538c45414c31a1e1283907a1295327d6f22b6f2`. Independently reran all Gemini race/vet and all consumer Gemini race (6.111s); audited strict RFC6901 resolution, single decoding, graph/cycles, error paths, shared refs, nested numbers, hooks, immutability, original validation and unchanged typed mode. Requested tool negatives/root-ref gate and refs+caller-hook coverage were added and reviewed; no remaining correctness findings.

Reviewer B `/root/review_b`: **APPROVE**, same SHA. Independently reran forms/reference/keyword/original-validator fixtures (0.578s) and tool root gate (0.314s); inspected actual consumer copy and patch, complete matrix, separate official output/tool contracts, README/capability docs, nullable seed type, absent native anchors, generic contents-only transport hook, and all required gate logs. No host schema override, new mode/framework/dependency or typed regression; no remaining parity/scope findings.

Both initial verdicts accepted exact source code. Subsequent remote refs/CI/module-origin/published-consumer verification below all passed; both final verdicts are unconditional APPROVE. Hash comparison of every tracked Kosmify file between active tree and test copy found changes only in `go.mod` and the three adapter files listed in [consumer patch](evidence/gemini-consumer-schema-parity/consumer.patch): no prompt/schema/fixture/rubric changes.

### Published release verification

`make release-patch` completed successfully from the clean source clone. Its own repeated lint/unit/integration/e2e checks all PASS. Published version: **v0.16.6**, all 13 module tags produced atomically by the existing release script; no manual tags. `refs/heads/main` updated to accepted source `1538c45414c31a1e1283907a1295327d6f22b6f2`. Release candidate/tag SHA: `bb33dfe42095aa43cc588356d93e5295dc658b3c`, direct child of source; diff contains only 12 module `go.mod` dependency pins and replace removal, no implementation/test/doc changes. Every one of the 84 published Gemini Go files matches the accepted code byte-for-byte.

| Published module | Version | Origin SHA | Sum | GoModSum |
|---|---|---|---|---|
| `github.com/skosovsky/prompty` | v0.16.6 | bb33dfe42095aa43cc588356d93e5295dc658b3c | `h1:PJrCS66UZO+N4b9XcfDDxKoUFxdst1hzAGrZcBPvky8=` | `h1:GbdgRLCWq9qDeOO5Y4DszLR4XeWTkOOnejVTFaC4a4k=` |
| `github.com/skosovsky/prompty/adapter/gemini` | v0.16.6 | bb33dfe42095aa43cc588356d93e5295dc658b3c | `h1:iParrymi7vOUKOwbYuh/7opapJiMW8HXSYy3Nk9JG1g=` | `h1:9m7KbUMi9CdWlHcxe9Nzg/essZFbfjjWW+SB3emZWC0=` |

`GOWORK=off GOMODCACHE=/tmp/prompty-parity-fresh-download go mod download -json github.com/skosovsky/prompty@v0.16.6 github.com/skosovsky/prompty/adapter/gemini@v0.16.6` verified publication from a fresh cache. The consumer copy pins core/Gemini/generator v0.16.6 and has no core/Gemini replacements (published `go list -m -json` confirms module cache paths, versions and sums). Only the consumer's pre-existing remote Deepgram fork replace remains; it is unrelated to Prompty/schema transport.

Published repeat in the unchanged consumer copy with `GOWORK=off`:

- Full reference/exact-schema regex above: **PASS 0.771s**.
- `go test -race -count=1 ./internal/infrastructure/ai/gemini`: **PASS 6.355s**.
- `go mod verify`: **PASS**, all modules verified.

Permanent evidence: [directory](evidence/gemini-consumer-schema-parity/), including source gates, [consumer patch](evidence/gemini-consumer-schema-parity/consumer.patch), [published module origins](evidence/gemini-consumer-schema-parity/published-modules.json), [published bindings](evidence/gemini-consumer-schema-parity/consumer-published-bindings.json), [published full consumer log](evidence/gemini-consumer-schema-parity/consumer-published-package.log), [release log](evidence/gemini-consumer-schema-parity/release.log), and reviewers [A](evidence/gemini-consumer-schema-parity/review-a.md)/[B](evidence/gemini-consumer-schema-parity/review-b.md).

CI on the exact source SHA: [CI run 38131422625](https://github.com/skosovsky/prompty/actions/runs/38131422625), [Host dispatch run 38131422679](https://github.com/skosovsky/prompty/actions/runs/38131422679). Both completed **SUCCESS** on accepted source SHA `1538c45414c31a1e1283907a1295327d6f22b6f2`; CI lint/unit/integration/e2e all successful (4m10s).

Reviewer A reconfirmed **APPROVE** after publication on the same source SHA; independently compared all published Go files and reran the full published consumer race (**PASS 6.232s**). Reviewer B reconfirmed **APPROVE** after inspecting published Origin/checksums/no-Replace bindings, metadata-only diff and consumer repeat. No code changes since their common acceptance.


### Окончательный verdict и handoff

- **A: APPROVE**, без условий, source SHA `1538c45414c31a1e1283907a1295327d6f22b6f2`; повторно подтвердил после published consumer run и exact-source CI SUCCESS. Кодовых блокеров и обязательных NOT RUN нет.
- **B: APPROVE**, без условий, тот же source SHA; confirmed consumer matrix, isolated public SDK migration, published module parity, Origin/checksums, remote refs, CI и Host dispatch PASS. Блокеров и невыполненных обязательных проверок нет.
- Source и опубликованный Gemini code идентичны; release SHA `bb33dfe42095aa43cc588356d93e5295dc658b3c` отличается только релизными manifests.
- Полная требуемая offline transport parity подтверждена. Live model certification не заявляется; paid calls не выполнялись.
- Остаточных блокеров этой SDK-задачи нет. `$anchor`/anchor refs, произвольные formats, recursive/external refs и oneOf остаются явно вне необходимого subset, согласно inventory и fail-closed контракту.
- Production Kosmify не изменялся. Удаление production host schema transport и перенос contents-only hook — отдельная consumer задача 01; точная пробная миграция сохранена в consumer.patch.

`make release-finish`: **PASS**, exit 0. Release record archived as `v0.16.6-bb33dfe42095aa43cc588356d93e5295dc658b3c-shell` in the clean release clone; no active release remains. Portable [release record](evidence/gemini-consumer-schema-parity/release-record.json) preserves source/candidate/status and every published module tag.
~~~~~~~~
