---
id: 0056
title: "Согласование возможностей SDK с контрактами"
status: done
priority: low
created: 2026-10-11
---

# Согласование возможностей SDK с контрактами

## Зачем

Не обещать возможности без реализации.

## Что сделать

Сверить возможности адаптеров с SDK.

## Критерии готовности

Матрица указывает ограничения и проверенные сценарии.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит c1847fa](https://github.com/skosovsky/prompty/commit/c1847faec30e9c89037d8357716b02c94a49ee20).

Прежний путь `.cursor/tasks/sdk-capability-contract.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Уточнить контракт Prompty по возможностям официальных SDK

Статус: **IMPLEMENTED — контракт и реализация применены; финальные gates и независимые verdicts зафиксированы в [evidence](evidence/sdk-capability-contract/requirements.md).**
Дата: 11 октября 2026.
Предшествующая задача: [official-provider-sdk-migration.md](official-provider-sdk-migration.md).

## Цель

После перехода на официальные SDK восстановить обычные tool calling и continuation сценарии, которые Prompty блокирует из-за чрезмерного требования exact JSON. Контракт библиотеки должен сохранять данные, доступные через публичный API конкретного SDK, и честно обозначать ограничения его представления. Не возвращать универсальное обещание исходной точности любых JSON-чисел, не добавлять строгий режим без доказанного потребителя.

Решение пользователя: официальные SDK, без форков; ограничения документируем. OpenAI/Anthropic не должны терять доступную точность ради одинакового поведения с Gemini/Ollama. Отсутствие raw evidence само по себе не делает обычный числовой аргумент malformed.

## Проверенный исходный контекст

- Опубликованная Prompty/Gemini v0.17.0: SHA `9e358f73fe79e4f8eaa406bc3e133354d93efdc9`. Локальный checkout может отличаться от опубликованного дерева; перед реализацией установить HEAD, tags, status и фактические SDK versions. Не терять исправления предыдущих релизов; проверить ancestry и содержательный diff, не считать более высокий номер версии доказательством включения исправлений.
- В Gemini `response_source.go:originalGeminiPart` проверка `containsSDKFloat` отклоняет аргументы с любым float32/float64, включая обычные небольшие числа. Shared helper `adapter/numeric_source.go` используется и другими путями; изменение требует inventory callers.
- В Gemini `state.go:geminiUsage` scalar zero не добавляется в Usage.Known. Это допустимая неопределённость SDK; не менять на безусловный known-zero.
- `state_sdk_encoding.go` и state codecs охраняют continuation от изменения данных при нормализации. Нельзя удалить эти защиты механически вместе с запретом float-аргументов.
- На genai v1.72.0 и Ollama v0.40.0 динамические числа могут терять точность. OpenAI v3.73.0 предоставляет аргументы как JSON-строку и публичные raw/field APIs; Anthropic v1.78.0 предоставляет RawMessage/RawJSON/field metadata. Версии здесь — исследованный baseline, не указание обновить SDK до latest.
- Проверки Космифай на Prompty v0.16.6 проходят, на v0.17.0 падают: TestCheckedToolsActualSDKPreservesExactExchange, TestCheckedActualSDKRequiredContinuationDestinationAndExpiry, TestCheckedNativeStreamActualSDKColdSnapshotAndCanonicalResult, TestGeminiActualSDKTrailingUsageOnlyUnsampledAccounting/known-zero, TestGeminiActualUnarySDKKnownZeroAccounting. Несколько тестов смешивают рабочий сценарий и synthetic `9007199254740993`: падение не доказывает отказ всех continuation или реальный production incident.
- В Космифай многие LLM-facing refs строковые (P1/S1/A1); есть и числовой message_ref. Не объявлять произвольную числовую точность продуктовым требованием без проверки реальных schemas. Это не полный аудит всех consumers.
- Существующую пользовательскую правку `.cursor/tasks/post-review-gemini-native-schema.md` не менять и не откатывать.

## Обязательные требования

| ID | Требование | Критерий приёмки |
| --- | --- | --- |
| C01 | Spec/Contract-First inventory | До правок составлена current → target матрица по provider/operation: args representation, outbound encoding, continuation, usage presence, SDK public API/version, limitation, test evidence. Покрыты Gemini и Ollama sync/native, их остальные затронутые callers; OpenAI Chat/Responses и Anthropic Messages проверены на отсутствие регрессий. |
| C02 | Обычные числовые аргументы | Gemini и Ollama принимают SDK-decoded конечные числа, включая nested object/array, integer 0/1 и обычную дробь. Наличие float64 не является причиной malformed/unsuccessful outcome. Canonical args сериализуются из SDK representation, без обещания исходной лексической/произвольной десятичной точности. |
| C03 | Валидация сохраняется | Checked schema validation, required/type/range/additionalProperties, malformed JSON, NaN/Inf и неподдерживаемые значения по-прежнему отклоняются. Валидация применяется к фактически доступному значению; она не способна доказать, что SDK ранее не округлил исходное число. Не выполнять tool handler внутри adapter. |
| C04 | Ограничения чисел | Characterization tests фиксируют большие integer и длинные decimal, фактическое SDK значение и canonical result. Документировать возможное округление, в том числе невозможность восстановить точность post-decode. Для exact identifiers/decimal рекомендовать строковые domain contracts. Не внедрять автоматическую смену типа, repair, новый strict mode или универсальный numeric policy framework. |
| C05 | Доступная точность других SDK | OpenAI/Anthropic сохраняют доступные raw arguments и presence metadata через публичные API. Не пропускать их через float64 для унификации. Проверки больших чисел, zero/missing и native streaming подтверждают отсутствие ухудшения. |
| C06 | Обычное continuation | Реальный SDK с local fixtures: response → canonical state → persistence round trip → следующий SDK request. Сохраняются SDK-provided signature bytes, association с part, порядок, tool ID/name и аргументы в поддерживаемом представлении. Строковые refs и небольшие числа проходят. |
| C07 | Границы continuation | Сохраняются scope/destination/model checks, expiry и required-state rejection. Различить состояние из SDK DTO и caller/persisted exact state, которое SDK меняет. Не объявлять подпись криптографически проверенной адаптером; не пересоздавать, не отбрасывать и не нормализовать защищённое состояние для обхода проверки. Несовместимое legacy state даёт понятную классифицированную ошибку и migration guidance. |
| C08 | Usage semantics | Сохранять known-zero там, где SDK даёт evidence присутствия. Иначе zero остаётся unknown; не выдумывать zero/total/cost. Сохранить nonzero counters, cumulative stream semantics, trailing usage-only events, partial usage при последующей ошибке и отсутствие двойного учёта. |
| C09 | Разделение тестов | Разделить ordinary functional contracts, domain validation и SDK limitation characterizations. Тест signature/scope не должен зависеть от pathological integer. Не удалять coverage предельных чисел: перенести в явные limitation cases. |
| C10 | Consumer evidence | На независимом GOWORK=off consumer с настоящими SDK воспроизвести ordinary numeric tool call, continuation round trip и zero/unknown accounting. Отдельно классифицировать перечисленные проверки Космифай: preserve, expectation change for accepted limitation, unresolved. Не выдавать новый consumer fixture за полный PASS Космифай. |
| C11 | Документация и cleanup | Обновить docs/official-sdk-migration.md, capability/migration docs, comments, examples и usage/state contracts. Удалить лишь ставшие ненужными проверки/helpers после caller audit. Уточнить ошибки: корректные SDK args не называются malformed только из-за отсутствия exact evidence. |
| C12 | Проверки и независимое review | Выполнены применимые module/consumer проверки; Reviewer A — 100% с evidence, Reviewer B — APPROVE на одном final snapshot. Принятые ограничения явно отделены от исправленных дефектов. |

## Решения по контракту до реализации

1. Зафиксировать, какие сведения обещает canonical result: значение SDK, а не обязательно original wire. Это относится к numeric values, lexical form и usage presence отдельно.
2. Проектировать минимальный mapping без новых публичных настроек, если они не нужны для выполнения scope. Core остаётся BYOT и не зависит от provider SDK.
3. Проверить реально поддерживаемые continuation пути через публичный SDK. Если ordinary continuation требует недоступной возможности SDK, предъявить конкретный repro и unresolved scope; не закрывать это одной записью limitation вместо C06.
4. Ошибки legacy signed state и unsupported representation должны быть различимы через существующие error contracts где возможно; новый public error только при доказанной необходимости. Не раскрывать signature, arguments, provider bodies или secrets в диагностике.
5. Пользователь принял SDK numeric/presence limitations, но не отказ от ordinary tool calling, schema validation, scope isolation и пригодного continuation. Эти дефекты остаются блокирующими.

## План реализации

1. **Baseline:** чтение локальных инструкций, versions/ancestry/status, inventory callers и реальных потребительских схем. Сохранить исходные результаты focused tests и матрицу C01–C12.
2. **Контракт:** описать target semantics и migration impact, определить evidence для каждого требования. Не менять тесты только ради зелёного результата.
3. **Args:** устранить blanket float rejection в Gemini/Ollama и затронутых путях, сохранив validation, partial outcomes и handler ownership. Проверить outbound и inbound отдельно.
4. **State:** проверить/исправить ordinary continuation mapping; сохранить scope/expiry/required checks и явное поведение incompatible legacy state.
5. **Usage:** закрепить provider-specific presence semantics и streaming accounting. Не ухудшать OpenAI/Anthropic.
6. **Cleanup/docs/consumer:** обновить examples, limitation register и migration instructions, выполнить применимые проверки и независимый consumer. Соседние приложения не редактировать.
7. **Review:** два независимых субагента, исправления, повторное review на общем final snapshot, итоговый отчёт.

## Тестирование и evidence

- Новые тесты — AAA. Настоящие опубликованные SDK против локальных HTTP/SSE/NDJSON fixtures, без реальных API keys и оплачиваемых запросов. Fake DTO unit tests дополняют, а не заменяют wire-to-SDK-to-canonical проверки.
- Args: small integer/zero/fraction, nested collections, string ref, large integer/long decimal characterization, schema mismatch, malformed/nonfinite values. Проверить sync и native completion, partial chunks не становятся завершённым вызовом.
- Continuation: подпись и обычные аргументы; persistence round trip; foreign destination, expiry, missing required state; legacy exact numeric state; captured next request без live provider. Fixtures проверяют перенос данных, но не доказывают принятие фиктивной подписи реальным сервисом.
- Usage: explicit-zero/missing/nonzero per provider; trailing usage-only; consumer stop/cancel; downstream failure with retained usage. Не превращать unknown в нулевую стоимость или доказанную бюджетную безопасность.
- OpenAI/Anthropic regression: exact args сохраняются, native deltas собираются без округления, presence остаётся доступным. Shared helper изменения проверять по всем callers, включая существующие batch/cache/state операции; не добавлять новые операции.
- Выполнить подходящие root/adapter test, race, lint и offline integration/e2e targets по фактическому Makefile. Сначала focused tests, затем обязательные общие gates; отсутствие live проверки отметить явно. Не запускать release targets.
- Сохранить команды, версии, exit codes, limitation reproductions, requirement matrix и snapshot manifest в `.cursor/tasks/evidence/sdk-capability-contract/`. Не сохранять secrets/provider payloads из production.

## Проверка двумя независимыми субагентами

Проверяется выполненная реализация; само создание этой задачи review не запускает.

**Reviewer A — полнота в процентах.** До оценки фиксирует обязательные C01–C12 и проверяемые подпункты со стабильными ID. Формула: `100 × полностью выполненные пункты с evidence / все обязательные пункты`. Публикует числитель, знаменатель и разбивку args/state/usage/providers/consumer/docs/tests. Partial, blocked и unverified не засчитываются. Нельзя уменьшать знаменатель ради 100%. Characterization закрывает обязанность документировать принятое ограничение, а не означает, что дефект SDK исправлен. Verdict COMPLETE только при 100%.

**Reviewer B — ошибки и регрессии.** Независимо проверяет код и контракты: numeric mapping, schema admission, continuation integrity/scope, usage presence, error classification, streaming/ownership, privacy и последствия для consumer. Проверяет adversarial inputs и попытки получить ложный PASS ослаблением tests. Finding содержит severity, file:line, repro/обоснование, влияние и критерий закрытия. Verdict APPROVE или REQUEST_CHANGES; непроверенные области явно перечислены.

Оба получают одну спецификацию и один implementation snapshot, но не выводы друг друга до первичных verdict. После fixes — повторное review затронутых findings и подтверждение обоих на одном final SHA + идентификатор uncommitted diff. Требование завершения: **100% COMPLETE + APPROVE**, все обязательные gates успешны, нерешённых дефектов нашего mapping нет.

## Границы и запреты

- Никаких форков, patched vendor, replace на модифицированные SDK, private/internal APIs, копирования SDK implementation или собственного provider transport/parser для восстановления потерянных данных.
- Публичные RawJSON/RawMessage/field metadata разрешены. Не считать domain parsing SDK-provided raw JSON самостоятельной заменой SDK.
- Не возвращать удалённые wire observers/request repair hooks. Не добавлять скрытые retry/fallback, автоматическое повторение принятой provider операции или глобальные конфигурации.
- Не менять Kosmify/Flowy/другие библиотеки, не создавать внешние issues/PR, не публиковать релиз. Read-only consumer audit и изолированные временные probes разрешены.
- Не ослаблять OpenAI/Anthropic до наименьшего общего набора возможностей. Не обещать complete Kosmify compatibility без проверок конкретного consumer.

## Goal на реализацию

Текст для отдельного запуска; этот документ не активирует goal:

> Реализуй `.cursor/tasks/sdk-capability-contract.md` в Prompty по Spec/Contract-First. Уточни контракт по публичным возможностям официальных SDK: убери blanket float rejection из ordinary Gemini/Ollama tool arguments, сохрани schema validation и SDK-доступную точность OpenAI/Anthropic. Проверь ordinary signed continuation через SDK и persistence round trip; сохрани подписи, association, scope/destination/expiry и required-state gates. Различай SDK representation и incompatible legacy exact state, не обещай восстановление утраченной точности. Сохрани usage known-zero только при evidence присутствия, иначе unknown; проверь native/trailing/partial accounting. Не возвращай универсальный exact-JSON контракт и не вводи новый strict mode без доказанного потребителя. Форки, patched SDK, private API и собственные wire repair пути запрещены. Раздели функциональные tests и characterization принятых numeric/presence limitations, сохрани coverage и проверь реальные consumer scenarios в изоляции. Закрой C01–C12 с evidence, обнови docs/examples/limitation register, удали ненужный legacy, выполни AAA tests и применимые module/race/lint/offline/consumer gates. Запусти двух независимых субагентов: A — полнота в процентах с фиксированным знаменателем, B — ошибки и регрессии. Исправь findings и получи 100% COMPLETE + APPROVE на одном final snapshot. Не меняй соседние приложения, не выполняй paid live calls, publish/release или внешние issues/PR. Заверши отчётом: изменения контракта, что сохранено, принятые ограничения, consumer gaps, результаты проверок и обоих review.
~~~~~~~~
