---
id: 0052
title: "Копирование данных и ограничения кеша"
status: done
priority: low
created: 2026-10-12
---

# Копирование данных и ограничения кеша

## Зачем

Снизить лишние выделения памяти.

## Что сделать

Измерить проверку медиа и ограничить кеш.

## Критерии готовности

Результаты зафиксированы в документах performance-memory.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит 39922cb](https://github.com/skosovsky/prompty/commit/39922cb993650a51ac04f2858324aab5c17f0147).

Прежний путь `.cursor/tasks/performance-memory-2026-10-12.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Prompty: устранить копирование media при cache validation и ограничить retention registry

Статус: выполнено и принято. Commit `39922cb993650a51ac04f2858324aab5c17f0147`; A — 34/34 PASS (100%), B — APPROVE, найденных неисправленных ошибок нет. Отчёты и raw evidence: `.cursor/tasks/evidence/performance-memory-implementation/`. База: `c1847faec30e9c89037d8357716b02c94a49ee20` (2026-10-12).

## Цель задачи

Снизить временную память и allocations на read-only validation/render путях prompty и сделать retention remote registry управляемым при потоке уникальных prompt ID. Сохранить проверки, isolation, BYOT и точность JSON. Только prompty; не менять toolsy, consumers, provider SDK pins или публиковать release.

## Подтверждённые области и границы

1. `cache.go:ValidateCachePolicies` вызывает `RewriteCachePolicies`, который превращает весь content в wire и обратно. `wire.go:mediaPartToWire` и `contentPartFromWire` оба копируют MediaPart.Data. Даже при отсутствии cache policies validation выделяет примерно два размера media payload. Путь достижим из `adapter.ValidateExecution` и wire conversion. Исправить read-only traversal без копирования content payload, сохранив распознавание поддержанных value/pointer variants, typed nil, malformed/unknown content, nested ToolResult, порядок ошибок, пути и проверку controls. Нельзя просто early-return при nil message policy: nested parts содержат свои policies и ошибки.
2. `template.go:parseMessages` превращает metadata в map, затем каждый `renderTemplates` снова сериализует неизменяемую parsed metadata. Зафиксировать canonical JSON во время constructor и клонировать bytes для результата. Не менять существующие нормализацию/ошибки/точные json.Number, не отдавать shared mutable bytes. Добавить adversarial mutation тесты constructor input, public Messages, CloneTemplate и двух rendered outputs.
3. `remoteregistry/cache.go`: TTL определяет свежесть, но уникальные expired IDs остаются в map до повторной загрузки того же ID или ручного Evict/EvictAll. Это подтверждённый retention/design gap, **не нарушение обещания TTL eviction**. Очистка expired entries и ограничение числа свежих entries — разные изменения. Выполнить их по уточнённому контракту ниже; прежнее общее требование «bounded active cache» не распространять на существующий `WithCache`.

## Уточнённый контракт retention и capacity

Это уточнение заменяет неоднозначное требование ограничить любой cache. Исходный audit доказал удержание expired entries. Bounded capacity — отдельное явно включаемое расширение, а не основание молча изменить действующий API.

### Совместимость и новый opt-in API

- Существующий `WithCache(base, ttl)` сохраняет отсутствие capacity limit. Не вводить скрытый предел 512 или другую константу; не вытеснять свежие entries из-за кардинальности. При `TTL<=0` сохранять captured generation до явного Evict/EvictAll по текущему контракту.
- Для явного ограничения ёмкости добавить отдельный `WithCacheLimit(base, ttl, maxEntries)`. Лимит задаёт вызывающий код, `maxEntries` должен быть положительным. До реализации зафиксировать точную сигнатуру и поведение неверного лимита в API-документации и тестах; ноль/отрицательное значение не должны незаметно означать unbounded. Сохранить существующее поведение nil base.
- Новый API ограничивает **число записей, удерживаемых cache**, а не общий объём heap. Размер templates/snapshots, distinct in-flight fetch и результаты, удерживаемые caller, этим лимитом не ограничены. Byte budget, fetch admission/concurrency limits — вне этой задачи; не обещать их как следствие maxEntries.
- В bounded-варианте `TTL<=0` означает отсутствие истечения по времени, но допускает eviction по capacity. Повторный fetch после eviction может выбрать новую source generation; это явно документировать. Уже выданные snapshots остаются валидными.
- FIFO/LRU — отдельный выбор политики, не следствие числа 512. До кода описать выбранную политику и обоснование: какие операции меняют порядок, как учитываются refresh/replacement и успешный fetch, что происходит при превышении capacity. Зафиксировать это contract tests. Не объявлять FIFO согласованным по умолчанию. Не требовать повторного согласования обычных внутренних структур данных в пределах этих условий.

### Очистка expired entries и стоимость операций

- Не выполнять полный обход cache на каждом lookup **или завершении fetch**. Scan всех N записей под write lock переносит retention-проблему в CPU/lock contention; простое добавление TTL scan не считается выполнением performance-задачи.
- Использовать индекс expiration либо иной алгоритм с проверяемой стоимостью: при отсутствии expired entries lookup/maintenance не обходят все записи; удаление оплачивается количеством обработанных expired записей и стоимостью индекса. Не вводить линейный поиск capacity victim на каждом заполненном-cache insert.
- Если очистка выполняется порциями, определить бюджет работы и гарантию прогресса: при фиксированном expired backlog он полностью освобождается за документированное конечное число последующих операций. Новые hits/fetch не должны бесконечно откладывать старые expired entries. Сам TTL-check запрошенного ID остаётся обязательным: неполная cleanup-порция не разрешает вернуть expired value.
- Описать cleanup triggers, expiration boundary и поведение после idle. Без фоновых workers cache может удерживать expired записи до следующей обслуживающей операции; это явно допустимо и документируется. `EvictAll` освобождает cache-owned entries и вспомогательные индексы сразу. Не обещать освобождение памяти ровно в момент TTL при отсутствии вызовов.
- Expiration/eviction metadata также должны иметь ограниченный жизненный цикл. Повторные refresh/Evict одного ID не накапливают бесконечный хвост stale heap/queue/list nodes. Снижение map len само по себе не доказывает освобождение backing storage или payload.

### Конкурентность и неизменяемые generations

- Сохранить singleflight, независимую отмену waiters, отсутствие stale fallback при fetch error и правильный ID/version. Не держать cache mutex во время remote fetch либо пользовательского callback.
- Evict/EvictAll и capacity eviction не повреждают snapshots, используемые caller, и результат существующих waiters. Старый detached fetch не должен восстановить evicted generation или перезаписать более новую; сохранить текущую проверку принадлежности in-flight generation.
- Применять capacity admission/eviction атомарно с публикацией результата fetch. После каждой завершённой cache mutation число stored entries bounded-варианта не превышает maxEntries, включая конкурентное завершение fetch разных ID. Один fetch result может быть доставлен waiters даже если его не удалось удержать в cache; это поведение описать.
- Ошибка/отмена fetch не вытесняет свежую запись другого ID ради результата, которого нет. Для expired entries допустима независимая cleanup по описанной политике.


## Evidence и воспроизведение

См. соседний evidence каталог: `report.md`, `baseline.log`, `contracts.log`, `audit_performance_test.go`, `audit_retention_test.go`. Исходники проверялись в disposable git archive указанного HEAD; рабочая библиотека и dependencies не изменены. Repro — characterization текущего поведения, не regression expectations для новой реализации.

Измеренная исходная точка (Go 1.27.2, Darwin arm64, M1 Max, GOMAXPROCS=10; медианы трёх samples, fixture construction вне таймера):

| Fixture | ns/op | B/op | allocs/op |
|---|---:|---:|---:|
| ValidateCachePolicies, 1MiB media, no policy | 220250 | 2098560 | 14 |
| ValidateCachePolicies, 8MiB media, no policy | 850186 | 16778532 | 14 |
| Warm internal render, metadata 0 keys | 500.7 | 849 | 9 |
| Warm internal render, metadata 16 keys | 3327 | 1595 | 43 |
| Warm internal render, metadata 1024 keys | 238555 | 48160 | 2059 |

Retention repro: 16/128/512 expired IDs оставляют 1,048,598 / 8,388,882 / 33,555,858 bytes template text достижимыми после unrelated lookup + GC; EvictAll освобождает map. Это deterministic expiry injection, не wall-clock expiry test и не полная heap accounting. Baseline probes PASS (3 runs); focused root/remoteregistry race + cache/clone contracts PASS. Полный suite всех модулей не запускался. Следующие числовые gates — цели будущей реализации, не замеры готового кандидата.

## Приёмка

- Contract-first: описать immutable parsed metadata и cache retention/TTL/lifecycle до изменений реализации. Не ослаблять unknown/invalid content, nested cache policy, JSON numbers или мутабельность публичных outputs.
- Cache validation: для fixture одного media part без policy при 1MiB/8MiB B/op ≤16KiB и разница B/op между размерами ≤4KiB; baseline выполняет две payload copies. Allocations не растут с payload bytes. Проверить также mixed/nested media, controls, nil pointers и отсутствие мутаций input.
- Warm render metadata: fixture 1024 keys — allocations/op ≤20 и B/op ≤35% baseline, без переноса затрат в каждый Plan/Execute. Сохранить constructor validation и repeat outputs semantics. Малый fixture 0 keys — медиана времени не хуже baseline более чем 10% на той же машине (≥5 samples; при шуме повторить и объяснить).
- Expired retention: fixtures 16/128/512 IDs очищаются после документированного trigger либо конечной последовательности cleanup-порций. После этого expired payload не достижим через cache/вспомогательные индексы. Проверить idle→lookup, expiration boundary, same-ID refresh churn и EvictAll. Считать reachable payload/entry cardinality детерминированно; heap delta — дополнительное наблюдение, не единственный flaky assert.
- Совместимость WithCache: больше 512 свежих IDs не вызывает capacity eviction; при TTL<=0 ранее captured generation сохраняется до явного Evict/EvictAll. Новый лимит не влияет на существующий constructor, error/cancel и introspection contracts.
- Bounded-вариант: лимиты 1/16/128, входов больше лимита, TTL>0 и TTL<=0; stored entries никогда не превышают maxEntries после cache mutation. Проверить выбранные FIFO/LRU ordering rules, hit/refresh/replacement, неверный maxEntries и продолжительную серию churn/cleanup без накопления вспомогательных nodes. Это cardinality gate, не общий memory cap.
- Concurrent contracts: разные ID завершают fetch одновременно при полном cache; несколько waiters одного ID; частичная/полная отмена waiters; refresh failure; Evict/EvictAll между стартом и завершением fetch; старая generation завершается после новой. Проверить bound, singleflight, стабильность выданных snapshots, отсутствие stale republish и deadlock; meaningful AAA tests под race.
- Cache performance: добавить paired benchmarks hit без expired entries, idle-backlog cleanup, refresh, capacity eviction и concurrent access при 16/128/512/4096 entries. Материализация cache вне warm timer; lookup, maintenance и per-call bookkeeping — внутри. Детерминированным work test подтвердить отсутствие полного scan свежего cache на каждый hit/fetch и отсутствие линейного выбора victim. Для batching доказать бюджет и прогресс. Сохранить baseline/candidate ns/op, B/op, allocs/op минимум в 5 samples; необъяснённая регрессия median hit latency >10% требует разбора и отдельного обоснованного решения, не скрытого переноса работы в setup.
- В permanent AAA tests и benchmarks разделить cold construction, warm render, validation и cache hit/miss. Повторить benchmark -benchmem ≥5 раз на baseline/candidate при одной Go/CPU/GOMAXPROCS, сохранить raw logs и сравнение. Полный root tests + race; затронутые adapter/registry contract tests. Для публичных API проверить build downstream modules prompty, не менять их pins. Если API policy выходит за текущую спецификацию — согласовать конкретный контракт до реализации.
- Два независимых субагента принимают один и тот же final commit/diff: A — completeness по каждому пункту, итог 100%; B — correctness/races/ownership, нет найденных неисправленных ошибок. Любой fix после review требует повторной проверки изменённых критериев обоими. Отчёты содержат SHA, команды, ограничения, findings и verdict; performance улучшение не заменяет correctness acceptance.

## Не включать без новых доказательств

Не добавлять schema compilation cache только по source inspection: стоимость cold compile сама по себе не доказывает лишние повторные compile в warm execution. Не объявлять schema/streaming/SDK audit завершённым: текущий focused audit проверяет три перечисленных области. Не менять Clone contracts или buffers pool safeguards ради benchmark.


## Локальный пакет доказательств и правила завершения

Самодостаточный пакет исходного аудита расположен рядом с задачей: `.cursor/tasks/evidence/performance-memory-2026-10-12/` от корня этой библиотеки. Он содержит probes, raw logs и описание исследования; упоминания `ai-libs` и `/tmp` выше обозначают исходное место аудита, а не обязательные зависимости будущих проверок. Репозиторий библиотеки является единственным scope реализации.

Для воспроизведения создать изолированный checkout указанного baseline SHA, перенести probe-файлы в пакеты, указанные в report/README, и выполнить сохранённые команды с `GOWORK=off` и writable `GOCACHE`. Сохранённый `audit-run.py` сериализует Go-процессы, если воспроизводятся несколько аудитов: вызвать `python3 <путь-к-evidence>/audit-run.py go test ...` из нужного пакета/модуля. Установки cache/lock сами по себе не влияют на контракты библиотеки. Benchmark запускать отдельно от компиляции/race/другой тяжёлой нагрузки. Если baseline требует свою Go toolchain, сохранить её для candidate comparison.

Исходные characterization tests намеренно фиксируют старую неэффективность/retention. Их PASS подтверждает finding, а не завершение задачи; после исправления создать regression assertions на целевой контракт, не сохранять ожидание старого дефекта. Перенести постоянные regression tests/benchmarks в обычные test packages библиотеки. Не переносить затраты measured invocation в fixture setup ради gate.

Для окончательной приёмки заранее зафиксировать атомарный список обязательных требований. Reviewer A считает `100 × PASS / total`; FAIL, NOT RUN и частичные результаты не засчитываются. Reviewer B независимо ищет correctness/concurrency/compatibility ошибки и контрпримеры. DONE требует 100%/APPROVE A, APPROVE B без найденных неисправленных ошибок, все обязательные gates/checks PASS на одном final commit/tree. Новые изменения после verdict требуют повторной проверки затронутых требований обоими. Не менять знаменатель/пороги задним числом ради приёмки. Указать ограничения проверки: отсутствие найденных ошибок не является абсолютной гарантией.

Эта постановка не разрешает публикацию релиза, обновление consumer pins, изменения соседних библиотек или ослабление защит ради производительности. Результат — реализация и независимая приёмка на указанном commit. Измеренные performance-компромиссы и ограничения проверки сохранены в evidence/final-report.md и performance-decision.md.

## Goal

```text
Выполни .cursor/tasks/performance-memory-2026-10-12.md. Доведи до приёмки двумя независимыми субагентами: полнота 100%, отсутствие найденных неисправленных ошибок.
```
~~~~~~~~
