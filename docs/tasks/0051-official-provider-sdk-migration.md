---
id: 0051
title: "Переход на официальные SDK провайдеров"
status: done
priority: low
created: 2026-10-11
---

# Переход на официальные SDK провайдеров

## Зачем

Согласовать транспорт с официальными клиентами.

## Что сделать

Перенести разбор и передачу данных на SDK.

## Критерии готовности

Офлайн-фикстуры проверяют фактические запросы и ответы.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит c8dba09](https://github.com/skosovsky/prompty/commit/c8dba09acd789d6bfcf2a71598986f5eff19e621).

Прежний путь `.cursor/tasks/official-provider-sdk-migration.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Перевести provider transport и parsing prompty на официальные SDK

Статус: **Завершено: A 45/45 = 100% COMPLETE; B APPROVE на общем final snapshot.**
Дата: 11 октября 2026.
Baseline исследования: `1538c45414c31a1e1283907a1295327d6f22b6f2`. На момент постановки есть пользовательские изменения в `.cursor/tasks/post-review-gemini-native-schema.md`; не трогать и не откатывать их. Перед работой сверить актуальный HEAD/status и изменения других задач.

## Цель

Устранить альтернативные provider transports и повторный разбор wire-ответов там, где prompty уже использует официальный SDK. Сохранить каноническую модель prompty, templates, checked admission и host dispatch; delegate provider protocol официальным клиентам. Принять известные ограничения SDK явно, без форков и собственных исправляющих парсеров.

Это не переход с нуля: adapters/openai, anthropic, gemini и ollama уже зависят от официальных SDK. Основная работа — убрать обходные пути и пересобрать mapping на публичных API SDK. Не переписывать работающие adapter слои только ради единообразия.

## Пооперационный scope

| ID | Часть | Обязательное действие |
| --- | --- | --- |
| P-SDK-01 | adapters/ollama/chat_http.go и связанные NDJSON/decode helpers | Заменить собственный POST /api/chat и parser на github.com/ollama/ollama/api.Client.Chat; SDK limits/numeric behavior документировать |
| P-SDK-02 | adapters/gemini/response_source.go, stream_source.go, batch_source.go и wire hooks | Inventory исходных body observers, raw reparsing и request rewriting; заменить публичным google.golang.org/genai API, убрать обходы codec SDK |
| P-SDK-03 | adapters/openai/responses_source.go, responses_sse_source.go и связанные источники | Устранить альтернативное получение семантики body/SSE; использовать github.com/openai/openai-go/v3 responses, streaming и public raw-field APIs, если они есть |
| P-SDK-04 | adapters/anthropic/response_source.go, native_stream_source.go, batch_source.go, hosted_source.go | Тот же inventory и переход к github.com/anthropics/anthropic-sdk-go; не копировать Messages/SSE protocol |
| P-SDK-05 | adapter/numeric_source.go и shared helpers | Проверить callers и необходимость после миграции; удалить именно provider-wire обходы, сохранить независимые core validation/mapping функции |

Официальные проекты: https://github.com/ollama/ollama, https://github.com/googleapis/go-genai, https://github.com/openai/openai-go, https://github.com/anthropics/anthropic-sdk-go.

Область включает sync/native streaming, OpenAI Responses, provider batch/files/cache/resource operations, уже реализованные в текущем дереве. Полный список получить из docs/provider-capability-matrix.md и исходников, а не ограничить перечисленными файлами. Не добавлять новые провайдеры и функции только потому, что они есть в SDK.

Не входит: изменение Kosmify, ragy/toolsy, API моделей, host loops, собственный retry scheduler, новые OAuth flows, release/publication. Общие механизмы canonical validation, prompt rendering и генератор не удалять как якобы SDK duplication.

## Разделение нужного mapping и обхода SDK

Для каждого helper записать классификацию: domain mapping; SDK public extension point; generic transport policy/telemetry; alternate provider parser/transport; obsolete. Последние два provider обхода убрать или заменить штатным SDK API. Публичный RawJSON, event union или middleware SDK использовать допустимо; самостоятельный второй parser provider stream/response ради восстановления того, что SDK потерял, не создавать.

Generic HTTP limits/telemetry middleware допустимы, если они не интерпретируют provider payload, не воспроизводят API и не переписывают SDK request/response. Нельзя формально переименовать response_source в observer и оставить ту же альтернативную реализацию.

Точность numeric arguments, signed Gemini source и recovery provider identity из malformed body сейчас являются основаниями части обходов. Новый контракт может честно обозначать SDK representation/unknown outcome вместо прежнего raw-fidelity promise. Не запускать повторную операцию из-за утраченного ID и не выдавать подпись/содержимое за проверенное, если SDK representation этого не позволяет.

## Контракты и ownership

- Core prompty остаётся независимым от provider SDK; canonical content, request/result, ToolCallID, usage, finish reason, refusal и provider-specific extensions остаются нашим mapping.
- Сохранять все SDK-доступные content blocks и их порядок, text/image/audio/document/tool results, reasoning/signature/provider-state поля. Недоступность поля документировать; не обнулять известное поле как неизвестное.
- SDK client принадлежит host. Не заменять auth/endpoint/transport policy незаметно и не мутировать переданную конфигурацию. Public SDK opts и публичная injection остаются доступны.
- Native stream остаётся native stream; synchronous buffered mode не засчитывается как stream parity. События промежуточных tool arguments не становятся исполняемым завершённым вызовом.
- Не скрывать MRTR/provider continuation/retry в дополнительном цикле. Инструменты исполняет host; adapter не исполняет handler во время parsing.
- Errors, partial result, provider job/resource IDs, acceptance unknown, cancellation и EOF без terminal различаются. Не обещать recovery ID, который SDK не вернул. Consumer abort прекращает работу без повторного dispatch.
- Usage и billing неизвестны, если SDK не дал evidence; не превращать отсутствие счётчика в Known=0. Сохранить полученную usage при отказе downstream materialization там, где её выдаёт SDK.
- Config/model/backend capability profiles не выводить только из наличия SDK поля. Unsupported определяется до dispatch, если доступно; remote rejection остаётся remote rejection.
- Schema validation/generation остаются Contract-First. Сохранять JSON schema через официальный public native schema port, если он поддерживается. Не восстанавливать точность ручным HTTP request rewrite.
- Учесть выполненные задачи post-review-gemini-native-schema, post-review-gemini-consumer-schema-parity и post-review-generator-source-contract: не объявлять решённую проблему отсутствующей. Изменение гарантии из-за снятия обхода явно внести в migration matrix; generator functionality вне нужного delta не рефакторить.

## Матрица покрытия

Перед кодированием составить inventory по provider × operation × sync/stream/backend. Для каждой строки: прежний public API, нынешний SDK call, обходной helper и причина, целевой public API SDK, availability, limits/errors, поведение known limitation, regression fixture, migration note.

Обязательно проверить:

- OpenAI: chat/Responses, stream events, tool-call completion/correlation, files/batches, structured outputs, raw metadata и hosted outputs в поддерживаемом scope.
- Anthropic: Messages sync/stream, tool-use/input-json deltas, thinking/signatures, hosted blocks и batch results.
- Gemini: Developer API/Vertex различия, native schema, multimodal function results, signed parts, incremental arguments, batch/files/cache resources; не переносить unsupported MLDev/Vertex field на wire вручную.
- Ollama: Chat sync/stream, tool calls, numeric arguments, error handling, конец NDJSON stream, host endpoint/auth/client setup.

Наблюдавшиеся проблемы SDK не считать актуальными без повторной проверки выбранной версии. Подтверждённый workaround не переносить автоматически: пользователь принял документирование upstream limitations вместо его поддержки.

## Проверки, специфичные для prompty

- Действительный SDK client против локальных HTTP/SSE/NDJSON fixtures для каждой включённой операции; убедиться, что custom parser не участвует в production path.
- Sync/native-stream semantic parity в рамках SDK возможностей, content ordering, tool-call IDs, complete vs provisional arguments, consumer break и late/partial events.
- Request schema и media mapping через SDK: before/after fixtures, unsupported до I/O, отсутствие HTTP mutation для обхода SDK.
- Numeric precision, raw signed source, malformed-body identity и unknown event variants — отдельные documented characterization fixtures.
- SDK retry configuration проверять по фактическим network attempts. Не повторять неизвестно принятую batch/create/file операцию автоматически нашим кодом.
- Privacy тесты: provider decoding error, panic/transport error и body/credentials не попадают в неконтролируемые logs/errors; не ловить произвольные host panics blanket recovery.
- Public checked path, raw SDK mapping path и buffered/native modes имеют разные явные гарантии. Перенос capability matrix не должен завышать их.

## Этапы

- [x] P0. Сверить HEAD/status, прежние remediation, SDK releases и полный inventory операций/обходов.
- [x] P1. Spec-first target contract, matrix покрытия, limitation register и breaking migration plan.
- [x] P2. Перевести Ollama Chat на официальный api.Client; удалить собственный HTTP/NDJSON path.
- [x] P3. Устранить Gemini provider parsing/request rewrites через public SDK APIs и documented limitations.
- [x] P4. Устранить соответствующие OpenAI/Anthropic обходы; сохранить domain projections и host lifecycle.
- [x] P5. Cleanup shared helpers, dependencies, examples/docs, provider capability matrix и upgrade procedure.
- [x] P6. AAA offline integration/stream/regression и all-module/GOWORK=off consumer checks.
- [x] P7. Два независимых review-субагента, исправления и recheck одного final snapshot.

## Обязательное решение о зависимостях

- Использовать официальные опубликованные версии SDK, закреплённые в go.mod/go.sum. Перед реализацией проверить доступные релизы и выбрать точную версию по fixtures; текущий pin не объявлять последним без проверки.
- **Форки, patched vendor, replace на изменённую копию, cherry-pick upstream-кода, собственный HTTP/SSE/NDJSON parser ради обхода SDK запрещены.** Не импортировать internal packages SDK и не использовать unsafe/reflection для доступа к ним.
- Известные upstream-ограничения принимаются и документируются; не нужно ждать их исправления или создавать свой клиент. Это не оправдывает ошибки нашего mapping, потерю доступных SDK данных или обход authorization.
- Для каждого ограничения завести запись: ID, provider/operation, точная SDK version, воспроизводящий input, наблюдаемое поведение и влияние, ссылка на issue/PR либо явное отсутствие найденной ссылки, принимаемая семантика, characterization test, условие повторной проверки при обновлении. Комментарий у затронутого кода ссылается на запись.
- Characterization tests показывают поведение зависимости; passing такого теста не означает корректность upstream. При изменении поведения в новой версии явно пересмотреть запись и ожидаемые результаты, затем заменить проверкой исправленного поведения. Не использовать бессрочный Skip/xfail вместо evidence.
- Не обещать lossless числа, source fidelity, неизвестные usage counters, schema support или отмену удалённого эффекта, если SDK их не обеспечивает. Потерю после декодирования нельзя исправлять json.Marshal уже округлённого DTO.
- Где неподдерживаемый ввод распознаётся до вызова, вернуть явный unsupported до I/O. Если SDK не предоставляет целую операцию, обозначить capability unavailable и миграционное последствие; не скрывать исчезновение операции и не подменять её другой. Для обязательной пользовательской операции без SDK пути вынести scope-решение пользователю, не создавать fallback wire client.
- Использовать публичные настройки SDK для retry, HTTP client, endpoint, timeout и auth. Зафиксировать фактическую retry/cancellation семантику. Отключить SDK retries там, где это поддерживается и нужно host contract; не обещать single-dispatch при непроверенной настройке.
- Host владеет secrets, HTTP/SDK client и lifecycle. Не мутировать переданную конфигурацию, не закрывать заимствованный клиент/transport, не вводить глобальную конфигурацию. SDK-типы допустимы на границе optional adapter; core сохраняет BYOT и не зависит от provider SDK.

## Проверка двумя независимыми субагентами

После реализации и обязательных checks запустить двух отдельных review-субагентов, не участвовавших в реализации. Оба читают задачу, новый контракт, исходники/diff и evidence одного snapshot. До собственных verdict они не получают выводы друг друга. Самооценка основного агента и ранее зелёные тесты не заменяют ревью.

**Reviewer A — полнота в процентах.** Разложить обязательный scope на проверяемые пункты со стабильными ID, зафиксировать знаменатель и evidence по каждому. Полнота = 100 × полностью выполненные и подтверждённые пункты / все обязательные пункты. Показать числитель, знаменатель, процент и разбивку по адаптерам, контрактам, тестам, cleanup и docs. Частично, blocked и непроверено не засчитываются. Документированное и протестированное принятое ограничение SDK закрывает требование обработки ограничения, но не означает исправления upstream. Не уменьшать знаменатель ради 100%; исключения scope требуют явного решения пользователя. Verdict COMPLETE только при 100%, иначе INCOMPLETE с gaps.

**Reviewer B — ошибки и регрессии.** Независимо проверить mapping, ownership/concurrency, privacy, errors, cancellation, retries, usage, schemas и поведение на adversarial inputs. Каждый finding: severity, файл/строка, repro или проверяемое обоснование, влияние и условие закрытия. Известный принятый upstream defect не повторять как дефект адаптера; недокументированную зависимость от него или неверное обещание считать finding. Verdict APPROVE либо REQUEST_CHANGES; непроверенные области назвать явно.

Основной агент исправляет findings/gaps, запускает затронутые проверки и получает recheck. Финальные **100% + APPROVE** относятся к одному конечному snapshot: SHA и идентификатор uncommitted diff при его наличии. После содержательных изменений прежние verdict не выдавать за новое ревью. Неразрешённые подтверждённые дефекты адаптера блокируют завершение; принятые и зафиксированные SDK-ограничения — нет.

## Общие проверки и evidence

- Новые tests по AAA. Настоящий официальный SDK в локальных HTTP/stream fixtures; fake interface unit tests сами по себе не доказывают интеграцию SDK.
- Проверить request serialization, результат, ошибки и дополнительные фактические запросы; auth headers/secrets не записывать в evidence.
- Cancellation до dispatch, во время ответа и при остановке consumer; конкурентное использование; malformed/partial response; отсутствие ложного success и утечек goroutine/body.
- SDK upgrade regression fixtures, GOWORK=off consumer compile/run, корректный граф optional modules без скрытого workspace replace.
- Прочитать актуальный Makefile; выполнить make test, make lint и применимые integration/e2e targets. Root go test ./... не покрывает nested modules. Фиксировать команды, exit codes, версии и snapshot. Пустой набор tests не считать выполненной integration-проверкой.
- Не выполнять платные live calls без отдельной авторизации. Offline fixtures не объявлять live certification. Не публиковать релиз, не запускать release-* targets, не создавать внешние issues/PR и не менять соседние приложения.

## Общие критерии завершения

- [x] Для каждой включённой операции официальный SDK владеет provider wire protocol; обходной production backend удалён.
- [x] Core независим от provider SDK, BYOT и публичные execution/ownership границы сохранены.
- [x] Полная матрица current → target содержит owner, SDK API/version, status, evidence и миграционное последствие.
- [x] Известные ограничения зависимости зарегистрированы, отражены в коде/docs и characterization tests; гарантии не завышены.
- [x] Нет форков, patched vendor, обходных парсеров и скрытых fallback/retry.
- [x] Legacy cleanup, examples, migration docs и обязательные module/consumer checks завершены.
- [x] Reviewer A подтвердил 100% scope, Reviewer B выдал APPROVE на том же final snapshot; findings закрыты с recheck.
- [x] Итоговый отчёт разделяет implemented, SDK-limited, unsupported и not verified; upstream limitations не названы исправленными.

## Evidence реализации

Контракт и регистр: [official-sdk-migration](../../docs/official-sdk-migration.md). Логи gates, snapshot и независимые reviews: `evidence/official-provider-sdk-migration/`. Известные SDK limitations приняты, а не исправлены. Итоговый отчёт: `evidence/official-provider-sdk-migration/final-report.md`. Final snapshot: HEAD `1538c45414c31a1e1283907a1295327d6f22b6f2`, diff `sha256:4718263d53b22d5a4a32770ab91430fa678e59f77a4242b65a2fe7e68a480214`.

## Goal на реализацию

Текст для отдельного запуска; создание этого файла не активирует goal:

> Реализуй задачу `.cursor/tasks/official-provider-sdk-migration.md` в prompty по Spec/Contract-First до выполнения всех обязательных критериев. Переведи Ollama Chat на официальный api.Client и удали альтернативные provider wire parsing/transport/request-rewrite пути Gemini, OpenAI и Anthropic; сохрани канонический domain mapping и уже реализованные SDK-доступные операции. Используй только официальные опубликованные SDK и публичные API, закрепи версии. Форки, patched vendor, private API, копирование SDK-кода и собственные provider transport/parser обходы запрещены. Сохрани независимость core, BYOT, host ownership и корректность нашего mapping. Известные ограничения SDK прими явно: воспроизведи, зарегистрируй со ссылками/версиями, добавь комментарии и characterization tests, обнови документацию и процедуру проверки при upgrade. Они не блокируют завершение при выполненном требовании документирования, но не называй их исправленными и не обещай недоступных гарантий. Не теряй SDK-доступные возможности молча; неподдерживаемые операции отрази в capability/migration matrix, scope-конфликт вынеси пользователю без создания fallback. Удали заменённый legacy, поставь runnable examples, выполни AAA tests и применимые проверки всех модулей/GOWORK=off consumers. Запусти двух независимых review-субагентов: A — полнота обязательных требований в процентах с фиксированным знаменателем и evidence, B — ошибки/регрессии. Исправь замечания и получи 100% + APPROVE на одном конечном snapshot. Не запускай платные live calls, release/publish, внешние issues/PR и не меняй соседние приложения. Заверши отчётом о покрытии, проверках, обоих verdict и известных ограничениях зависимости.
~~~~~~~~
