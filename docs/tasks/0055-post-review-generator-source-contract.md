---
id: 0055
title: "Снимок исходников в генераторе"
status: done
priority: low
created: 2026-10-11
---

# Снимок исходников в генераторе

## Зачем

Связать результат генератора с исходным набором файлов.

## Что сделать

Сверить захват источников и восстановление рецепта.

## Критерии готовности

Сгенерированный потребитель восстанавливает достижимые контрольные точки.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит 9dc2516](https://github.com/skosovsky/prompty/commit/9dc2516ec5afe2624c442791293baefbef017cf6).

Прежний путь `.cursor/tasks/post-review-generator-source-contract.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Исправить генерацию Go и согласовать source bundle с runtime

Статус: DONE. Код принят обоими reviewers на одном SHA, make release-patch успешно завершён; remote refs, скачанные модули и pinned consumer подтверждены.

**Основание:** PROMPTY-S1 — баг; PROMPTY-S2 — пробел композиции. Проверено на prompty-gen v0.16.0.

[Профильный отчёт](</Users/skosovsky/Library/Mobile Documents/com~apple~CloudDocs/Загрузки/Projects/ai/ai-libs/reviews/kosmify-post-upgrade-2026-10-11/prompty.md>) · [Общие результаты](</Users/skosovsky/Library/Mobile Documents/com~apple~CloudDocs/Загрузки/Projects/ai/ai-libs/reviews/kosmify-post-upgrade-2026-10-11/README.md>). Пути к коду ниже относительны репозиторию, указанному в контексте.

## Зависимости

Нет. Сначала сверить замечание с актуальным исходным кодом и опубликованными модулями.

## Конкретное изменение

В gen/types_shared.go убрать unreachable return после switch, все ветви которого возвращают результат. Ввести минимальный явный input/config генератора для того же source bundle, который получает runtime: manifest, root partials и resolution configuration. Выбрать один способ передачи; не добавлять несколько параллельных API. Сначала зафиксировать контракт и один consumer fixture.

Ориентиры аудита: cmd/prompty-gen/main.go:190, gen/types_shared.go:340–347; Kosmify cmd/prompts-normalize/main.go:86–146 и source_descriptors.go:86–103, internal/infrastructure/postgres/git_template_registry.go:93–110. Строки сверены с восстановленной веткой a36a343; использовать существующий CaptureSources contract, а не возвращать старый descriptor API.

Не ослаблять digest verification. Git/Postgres, получение prompt revision и locking остаются у приложения.

## Детализация реализации по коду

### Baseline и точка изменения

Повторная сверка 2026-10-11: текущий локальный prompty `a36a34382a24213f2db0c01a36ebd5d8d9694a67`. Коммит `14bb258` уже объединил историю v0.16 и вернул опубликованный API, `a36a343` восстановил проверки генерации/host dispatch без Python. Предыдущее предупреждение про старый checkout `4fe0d027` больше не описывает текущую ветку: **восстанавливать capture API заново не требуется**. `capturedManifestIndex.CaptureManifest` уже вызывает `manifest.CaptureSources(ctx, id, i, yaml.New(), nil, nil)`.

Оба требования остаются TODO: `cmd/prompty-gen/gen/types_shared.go:347` по-прежнему выдаёт заключительный return; в `config.go:Package` нет SourceBundle, capture всё ещё передаёт nil partials/config. Kosmify остаётся на опубликованном `v0.16.0`; наличие кода в текущем checkout не означает, что появился новый опубликованный релиз. Remote release/CI этой сверкой не проверялись.

| Файл / символ | Изменение |
| --- | --- |
| `cmd/prompty-gen/gen/types_shared.go`, построение `PromptIndex.DecodeRecipeCheckpoint` | Удалить только заключительный `jen.Return` после switch с default-return. |
| `cmd/prompty-gen/config.go`, `Package`, `LoadConfig` | Один optional source-bundle config, строгая валидация; сохранить `KnownFields(true)`. |
| `cmd/prompty-gen/main.go`, `indexManifests`, `capturedManifestIndex`, `CaptureManifest`, `runTypes` текущей ветки | Захватывать partial bytes и resolution config вместе с manifest inventory до генерации файлов; передавать их в существующий CaptureSources. |
| `cmd/prompty-gen/testdata/shared_gen.go.golden`, `testdata/gen_out/prompts_shared_gen.go` | Обновлять только генерацией, не ручным удалением строки. |
| `manifest/snapshot.go`, `CaptureSources` / `SourceResolutionConfig` текущей ветки | Использовать существующий контракт; второй digest algorithm не создавать. |

Минимальная правка S1 в builder:

```diff
 ).Parens(jen.List(jen.Id("Recipe"), jen.Bool(), jen.Error())).Block(
     jen.Switch(jen.Id("id")).Block(append(checkpointCases,
         jen.Default().Block(jen.Return(jen.Nil(), jen.False(), jen.Nil())),
     )...),
-    jen.Return(jen.Nil(), jen.False(), jen.Nil()),
 )
```

### Один source-bundle input

Ниже **предлагаемое расширение конфигурации, его пока нет**. Зафиксировать именно один путь настройки в config и README, без параллельного API для подстановки готовых digest:

Вложить в существующий элемент `packages[]` (`Package.SourceBundle`), а не в корень config. Фрагмент с остальными полями package, сокращёнными для ясности:

```yaml
packages:
  - name: core_prompts
    # Существующие package/path/mode/queries сохраняются.
    source_bundle:
      root: ./.prompts_cache
      partials: templates/*.tmpl
      resolution:
        partials: templates/*.tmpl
        partial_resolution: root.v1
```

Предлагаемые private/config types: `Package.SourceBundle *SourceBundleConfig`; `SourceBundleConfig{Root string, Partials string, Resolution map[string]string}`. Относительный root вычисляется от configDir; имена partials — slash paths относительно root, **не** basename, absolute path или `.prompts_cache/templates/...`. Поле resolution передаётся без искусственного добавления пустых значений: runtime сейчас получает `manifest.SourceResolutionConfig("", "templates/*.tmpl", "root.v1", "", "")`. При отсутствии source_bundle сохранить прежний nil/nil контракт и прежние digest. При заданном partial glob ошибка glob/read — явная ошибка, не silent fallback. Ноль совпадений даёт пустой partial set так же, как runtime fs.Glob; не вводить новый обязательный partial, если его нет в контракте. Не читать parent traversal/out-of-root paths как bundle files.

1. Прочитать manifest bytes существующим indexer один раз. Не менять разрешение manifest ID через `queries`.
2. Прочитать configured partials один раз в `map[string][]byte`; скопировать resolution map. Сохранить их в captured index на весь generation run. Все descriptors получают один и тот же захваченный набор bytes/config; не перечитывать partials внутри цикла по spec.
3. `CaptureManifest` вызывает существующий `manifest.CaptureSources(ctx, id, index, yaml.New(), capturedPartials, capturedResolution)` вместо nil/nil. Core уже включает `partial:<relative-name>` в sources. Повторно префиксовать ключи в генераторе нельзя.
4. Capture происходит **до** записи generated files. Не доверять присланному digest и не создавать режим «skip digest validation». Capture нескольких файлов сам по себе не обеспечивает атомарность live filesystem: документировать требование immutable source checkout, которое уже обеспечивает consumer. Не добавлять SDK git locks/watchers.
5. Snapshot descriptor, встроенный в generated catalog, должен совпасть с runtime `CaptureManifest` на тех же bytes/config. Принятие старого checkpoint при изменённом partial/config остаётся fail-closed через существующие descriptor verification APIs.

### Регрессии и команды

В текущем `cmd/prompty-gen/codegen_e2e_test.go` уже есть `TestE2EGeneratedPackage` под build tag `e2e`: он генерирует во временный fixture, сверяет bytes и запускает `go test -race` generated package. **Не создавать второй такой runner.** Расширить этот test явным `go vet` сгенерированного пакета и требуемыми behavioral cases. Обычный `go test` здесь не заменяет полный vet: unreachable-code analyzer по умолчанию не входит в его vet subset. Fixtures обновлять существующим `go run . -config testdata/prompty.yaml generate` из generator module, а не Python.

Добавить table tests рядом с generator config/main tests:

- **AAA S1:** минимальный manifest → generate → known ID decode success, bad known payload возвращает `ok=true,error`, unknown ID возвращает `nil,false,nil`; temporary standalone generated package проходит `go test` и `go vet`. Проверяется реально сгенерированный Go, не только отсутствие текста `return`.
- **AAA S2 parity:** два manifests, один import, `templates/base.tmpl`, resolution `root.v1` → generator + runtime CaptureSources по одному immutable fixture → descriptor equality. Без source_bundle получить прежние descriptors.
- **AAA S2 mutation:** изменение partial bytes / resolution / импортированного manifest → новый digest; старый descriptor/checkpoint отвергается. Перестановка map insertion order не меняет digest.
- **AAA S2 isolation:** изменить backing files после создания captured index → все последующие CaptureManifest того же run используют original captured bytes; следующий run видит новые. Невалидный glob/read failure завершается до записи output; ноль совпадений проверяется на parity с runtime.
- **AAA consumer:** fixture повторяет `gitTemplateRegistrySnapshot.CaptureManifest` из Kosmify с root-relative partial names; generated descriptor принимается без `normalizeSourceDescriptors` и без удаления unreachable AST. Существующий normalizer в Kosmify пока не удалять — это отдельная зависимая задача.

Focused команды из корня (submodules проверять отдельно):

```sh
(cd cmd/prompty-gen && GOWORK=off go test -count=1 ./...)
(cd cmd/prompty-gen && GOWORK=off go vet ./...)
(cd cmd/prompty-gen && GOWORK=off go test -tags=e2e -run '^TestE2EGeneratedPackage$' -count=1 .)
(cd cmd/prompty-gen && GOWORK=off go vet ./testdata/gen_out)
GOWORK=off go test -count=1 ./manifest/...
make lint
make test
make test-integration
make test-e2e
```

`go vet ./...` в generator module не гарантирует обход `testdata`: regression test обязан отдельно запустить vet на временном generated module. Если репозиторий уже имеет helper для такого fixture, использовать его. Команды здесь план проверок, а не утверждение о выполнении.

## Фактическая повторная проверка a36a343

В изолированном `git archive HEAD` snapshot, с `GOWORK=off` и временным GOCACHE: generator `go test -count=1 ./...` — PASS; `go vet ./testdata/gen_out` — **FAIL: `prompts_shared_gen.go:698:2: unreachable code`**. Это подтверждает оставшийся S1, а не новый дефект восстановления истории. Полный CI/release не запускался. `go test -tags=e2e -run '^TestE2EGeneratedPackage$' -count=1 .` — PASS. Это как раз показывает, почему regression должен явно запускать vet: успешные regeneration/compilation не закрывают S1/S2.

## Условия приёмки

- [x] Сгенерированный fixture компилируется и проходит go vet без AST-нормализации потребителем; known/unknown PromptID сохраняют прежний контракт decode.
- [x] Для одного immutable snapshot с root partial и resolution config descriptors generator/runtime совпадают; изменение partial или семантически значимой config меняет digest.
- [x] Отрицательные fixtures со stale/forged descriptor отклоняются; генератор не смешивает источники разных snapshots.
- [x] Документирован один поддерживаемый способ генерации custom source bundle. Consumer fixture подтверждает, что Kosmify может удалить оба AST-pass без потери проверок целостности.

## Порядок работы и приёмка двумя субагентами

Работа начинается с текущего git status, инструкций репозитория и проверки исходного finding: отчёт относится к Kosmify `2de8c9204f6108faaf06e2f329e0035e088c4003` и его pinned SDK. Локальный HEAD, remote основная ветка и опубликованный модуль могут различаться. Если уже исправлено, доказать это focused regression и версией, не переписывать работающий код. Чужие изменения не затрагивать.

Использовать contract-first и AAA. Только перечисленный scope; не создавать новые framework, Python-инфраструктуру, feature registry, harness или обязательные зависимости между независимыми библиотеками. Статус проверки: PASS / FAIL / NOT RUN с командой и причиной. Наличие теста не считается успешным прогоном.

Два независимых reviewer-субагента читают финальный diff, исходники и тесты сами:

- **A — корректность:** воспроизведение, контракты, ошибки, cancellation/concurrency, регрессии. Для каждого критерия — verdict и evidence.
- **B — интеграция и границы:** соответствие consumer-сценарию, совместимость, отсутствие обхода защит, лишних fallback/абстракций, достаточность документации и scope. Для каждого критерия — verdict и evidence.

Приёмка только при APPROVE обоих на одном и том же финальном code SHA и выполненных обязательных проверках. Замечания с нарушением критериев исправить, спорные — разрешить по коду/тесту; после изменений повторить затронутые проверки и review обоими. NOT RUN обязательной проверки или необоснованное отклонение замечания не превращать в Done. Не менять критерии, чтобы получить APPROVE. Краткие результаты, оставшиеся неблокирующие замечания и фактические команды записать в этот документ; отдельная система отчётности не нужна.

## Результат для потребителя

После двух APPROVE выполнить существующий release workflow из Makefile репозитория. Для обратно совместимого исправления — `make release-patch`, если эта цель поддерживается текущей инфраструктурой; для несовместимого изменения использовать предусмотренный репозиторием release path и явно описать break. Не обходить release checks ручной публикацией тегов. Несколько принятых задач одной библиотеки допустимо выпустить одним релизом.

Проверить remote основную ветку на наличие fix, удалённые теги всех затронутых модулей, соответствие tag исходному коду, успешность необходимых CI jobs на правильном SHA и доступность модулей через `GOWORK=off go mod download -json` без local replace. Проверить module sums/origin и consumer fixture на опубликованных версиях. Релизный commit может отличаться только ожидаемыми version metadata; иной code diff требует повторной приёмки. Записать фактические module/version/source SHA/tag/CI evidence. До этой проверки статус «код принят, релиз не подтверждён», а зависимая очистка Kosmify заблокирована.

## Goal для запуска в корне репозитория

```text
Выполни задачу .cursor/tasks/post-review-generator-source-contract.md полностью в её границах.
Сначала прочитай задачу и локальные инструкции, проверь актуальный код и зависимости.
Реализуй минимальное исправление, AAA-регрессии и необходимую документацию.
Не меняй чужие изменения, prompt content или бизнес-политику вне scope.
Запусти предусмотренные задачей проверки и существующие проверки репозитория.
Создай двух независимых reviewer-субагентов A и B с ролями из задачи.
Каждый должен самостоятельно прочитать код и проверить условия приёмки.
Исправь подтверждённые замечания; добейся APPROVE обоих на одном final code SHA.
Обязательный NOT RUN или неподтверждённый dependency release означает, что задача не завершена.
Выпусти через существующий make release path и проверь remote source, tags, CI и скачиваемые модули по разделу «Результат для потребителя».
Не объявляй опубликованным код по одному наличию локального тега.
Запиши в задачу фактические SHA, команды/результаты, verdict обоих reviewers и итоговый статус.
Если есть блокер, опиши его точно; не закрывай задачу формальным PASS.
```

## Фактическое выполнение 2026-10-11

Контракт зафиксирован в `cmd/prompty-gen/README.md`: один optional
`packages[].source_bundle` с required root, root-relative partial glob и resolution map;
без настройки сохраняется nil/nil. Config остаётся KnownFields(true).
Consumer fixture: `cmd/prompty-gen/testdata/source_bundle` (два manifests, import,
`templates/base.tmpl`, `root.v1`, caller-owned runtime CaptureSources).
Root confinement обеспечен `os.OpenRoot`, manifests разрешаются прежними queries.
Immutable checkout требуется при capture; SDK locking/revision API не добавлен.

Baseline: local/remote main `a36a34382a24213f2db0c01a36ebd5d8d9694a67`, чистый status,
ветка main. Опубликованные core и generator `v0.16.3` успешно скачаны без replace:
Origin Hash `0a171563b731e371c849620df64e306bca6ff411`, refs `v0.16.3` и
`cmd/prompty-gen/v0.16.3`. Core Sum `h1:hm1i90Vfqz3ma7JJ0+Sf1b/kEH0fLcvXm78p3+nVzDU=`;
generator Sum `h1:f8SkftuNURMW+U1PTwXn3bs3CUFLrWEmYqJwOzFCFM4=`.
Зависимости не изменены; новый runtime контракт не требуется.

Команды выполняются с `GOWORK=off`, `GOCACHE=/tmp/prompty-go-cache`,
`GOLANGCI_LINT_CACHE=/tmp/prompty-lint-cache` (обычный системный cache недоступен sandbox).
Baseline `cd cmd/prompty-gen && go vet ./testdata/gen_out` — FAIL:
`prompts_shared_gen.go:698:2: unreachable code`.

Fixtures обновлены генерацией:
- `cd cmd/prompty-gen && go run . -config testdata/prompty.yaml generate` — PASS.
- `go test ./gen -run '^TestGenerate_GoldenCompare$' -args -- -golden=../testdata` — PASS.
  Исходная попытка без `--` — FAIL (testing flag parser); исправлена командой выше.
- `go test -count=1 ./...` — PASS.
- `go vet ./...` — PASS.
- `go vet ./testdata/gen_out` — PASS.
- `go test -tags=e2e -run '^TestE2EGeneratedPackage$' -count=1 .` — PASS;
  временные standalone generated modules проходят `go mod tidy`, `go test -race -count=1 ./...`
  и `go vet ./...`; consumer проверяет known/bad/unknown decode, parity и stale/forged
  checkpoint execution fail-closed без обоих AST-pass.

Полные make проверки, reviewer verdict и release evidence будут внесены после завершения.

Обязательные repository checks:
- `GOWORK=off go test -count=1 ./manifest/...` — PASS.
- `make lint` — PASS на финальных файлах (первоначально FAIL на formatting и
  пяти lint findings; исправлены formatting, explicit fields, shadowing,
  slices.Contains и complexity через test helpers, затем повторный полный PASS).
- `make test` — PASS, все обнаруженные модули, race/count=1.
- `make test-integration` — PASS, все модули, race/count=1.
- `make test-e2e` — PASS, все модули, race/count=1; consumer standalone vet включён.
- После последних lint-only изменений `cd cmd/prompty-gen && go test -race -count=1 ./...`
  и `golangci-lint run --allow-serial-runners ./...` — PASS (`0 issues`).

Финальный implementation tree: `9ab3534f0a198ab1e17cf5cb553820fcd192de99`.
Локальный task-файл игнорируется существующими git rules (не tracked); результаты
записываются здесь, не создавая дополнительный коммит кода.

Единственный итоговый commit в main:
`9dc2516ec5afe2624c442791293baefbef017cf6`
(`fix(prompty-gen): capture runtime source bundles and emit reachable checkpoints`),
tree `9ab3534f0a198ab1e17cf5cb553820fcd192de99`, status чистый.
Final focused rerun: generator `go test -count=1 ./...`, `go vet ./...`,
`go vet ./testdata/gen_out`, `go test -tags=e2e -run '^TestE2EGeneratedPackage$' -count=1 .`
— PASS (e2e 6.199s).

Reviewer A — APPROVE tree; baseline S1 самостоятельно воспроизведён через git archive,
все четыре критерия PASS (generated decode/vet; runtime parity/mutation; isolation
и stale/forged rejection; один documented source_bundle/consumer). Проверил errors,
root confinement, cancellation; новых goroutines/locks нет. Независимые focused,
source-bundle race и root manifest tests PASS. Замечаний нет.
Reviewer B — APPROVE exact final code SHA `9dc2516ec5afe2624c442791293baefbef017cf6`,
самостоятельно подтвердил tree и чистый status; четыре критерия и scope PASS,
прочитал фактический Kosmify CaptureManifest и подтвердил fixture contract.
Независимые focused tests/vet/e2e PASS. Замечаний нет.
Reviewer A — APPROVE exact final code SHA `9dc2516ec5afe2624c442791293baefbef017cf6`;
повторно подтвердил identical tree, пустой diff и clean status.
Оба reviewers приняли один commit; релиз пока не подтверждён.

### Release evidence

`make release-patch RELEASE_SOURCE=9dc2516ec5afe2624c442791293baefbef017cf6` — PASS.
В существующем interactive prompt подтверждены ровно refs, уже разрешённые запросом
пользователя. Workflow повторил полный lint/test/integration/e2e в immutable isolated
checkout; все PASS, затем atomic push main + 13 tags и remote observation complete.
Релиз `v0.16.4`, candidate `962129e08e1c966c01156251319927ab0d5574f0`,
parent — принятый source `9dc2516ec5afe2624c442791293baefbef017cf6`.
Diff source→candidate: только 12 go.mod, internal module versions → v0.16.4,
удаление local replaces. Diff вне go.mod/go.sum пустой, иной code diff отсутствует.
Remote main равен source SHA; все remote module tags равны candidate SHA.

Fresh-cache consumer verification:
`/tmp/prompty-verify-release.sh "$PWD" v0.16.4 9dc2516ec5afe2624c442791293baefbef017cf6 962129e08e1c966c01156251319927ab0d5574f0`
— PASS. Скрипт выполняет для каждого inventory module
`GOWORK=off go mod download -json <module>@v0.16.4` с fresh GOMODCACHE/GOPATH
в /tmp, проверяет Version/Sum/GoModSum/Origin.Hash/Origin.Ref/отсутствие Replace.
Первая попытка — FAIL из-за sandbox записи sumdb в системный GOPATH;
повторная использовала temp GOPATH и установленный Go 1.27.2, checksum verification
не отключалась. Downloaded generator main.go/types_shared.go совпадают с source bytes.
`GOWORK=off go install github.com/skosovsky/prompty/cmd/prompty-gen@v0.16.4` — PASS.
Опубликованный binary генерирует исходный consumer fixture; standalone module требует
core v0.16.4, без replace: `go mod tidy`, `go test -race -count=1 ./...`, `go vet ./...`
— PASS. Это проверяет parity, checkpoint decode и stale/forged rejection на опубликованных
core + generator. Consumer module graph отдельно проверен на отсутствие Replace.

Каждый ref ниже имеет Origin.Hash `962129e08e1c966c01156251319927ab0d5574f0`,
Origin.URL `https://github.com/skosovsky/prompty`, Version v0.16.4; checksum
verification стандартная Go sumdb, без local replace:

| Module suffix | Remote tag / Origin.Ref | Sum | GoModSum |
| --- | --- | --- | --- |
| `.` | `refs/tags/v0.16.4` | `h1:JXHzu1vH/FERqbgsDTzDk7kk81g0PJEs9r5Ka8bCBf0=` | `h1:GbdgRLCWq9qDeOO5Y4DszLR4XeWTkOOnejVTFaC4a4k=` |
| `adapter/anthropic` | `refs/tags/adapter/anthropic/v0.16.4` | `h1:Ov8Zm6uIOIKPmFo7Olz25BjxbWyVhfTgarz63i/W5OU=` | `h1:m7Z9QT7L75xrztYUrtlXBQHU9KlnGy5TLzd+bEh5uKM=` |
| `adapter/gemini` | `refs/tags/adapter/gemini/v0.16.4` | `h1:8V+dFtcJLLhpaIGKJGCY57CEGiysEseyh6Zvg3r5Q3g=` | `h1:taI0B8FN2disZK0aax9Ye6oERmTruuKo0jJSRGdc4+c=` |
| `adapter/ollama` | `refs/tags/adapter/ollama/v0.16.4` | `h1:G9H5/+7fof3pLHgwOH2DQRzfouFPrDR7P8CAmifDEpc=` | `h1:Z6jD86/lRnER4dO6rIwN39DcbgONSC8skmj38Su6p6E=` |
| `adapter/openai` | `refs/tags/adapter/openai/v0.16.4` | `h1:u7h4j30d3GZxlz4j4P4FStlHMl6gguQBXyIrRYDWX6g=` | `h1:AWC4UmDY/DFf5/x3C6OPAn5fUfgCsXzs2uel9rxE6ME=` |
| `cmd/prompty-gen` | `refs/tags/cmd/prompty-gen/v0.16.4` | `h1:odmaNiuxXqEYMKtByhtD7KjnN+NRnaefzY2xTXxUQkM=` | `h1:AXTQvHrF4V48TkVY/1BCLZKqQCcH9/PFK+oUKk8kL14=` |
| `examples/basic_chat` | `refs/tags/examples/basic_chat/v0.16.4` | `h1:4fqCVrs0toyCpBIrjCc2twLOGcAvb18GxtNY7NHDggc=` | `h1:LChwKtj/ULhPteNTlKI6zWdUJu9OYRXwSb122rBK/4A=` |
| `examples/funcmap_tools` | `refs/tags/examples/funcmap_tools/v0.16.4` | `h1:qVLJFrR9K446JFtujlai+Vo8MkPP/YoAvsYG7y62C7E=` | `h1:o2Wt6BBBiUjgPNzbVPu0HAexAos4ZKNrsXPVm62U8KM=` |
| `examples/git_prompts` | `refs/tags/examples/git_prompts/v0.16.4` | `h1:p7vyHSy0G7Qy4wM/x0Ek5pdVNVQcodiOoCP7OfVD4qU=` | `h1:fyjrHfjxHJJKtvQd+V8ENUKfO13KNt6kj9cAYWPjXIo=` |
| `examples/host_dispatch` | `refs/tags/examples/host_dispatch/v0.16.4` | `h1:X8D6XIJ50r7/YpwVvmhXHEfJyWlyPoQ5u1rASdOuz0Y=` | `h1:CCiqoIHn6pfgrCkSEQSAo3/JrbJZg15zDGS13RT06RE=` |
| `examples/secure_prompt` | `refs/tags/examples/secure_prompt/v0.16.4` | `h1:WZli0rB3QABHrmhjJW7W4raQ9Uf+cX+q2kEdn+ErHzY=` | `h1:yL8HRDh1KQfIqctGMlJFQZmokYopWtDNLy2mw+DCKDk=` |
| `ext/otelprompty` | `refs/tags/ext/otelprompty/v0.16.4` | `h1:WkfaQ1AfqG+Es9LOugd+O7YOqNcy0cIpSu2vHbIEOdU=` | `h1:HPU1pUGe/h1ZrKgj8HwCYVohQeIcOrGUMXDj0G7bGZg=` |
| `remoteregistry/git` | `refs/tags/remoteregistry/git/v0.16.4` | `h1:UQX4EjCIFWL/DMisQW44TvPR6l4KTa9SocoWJqwVlFI=` | `h1:SWG04lvWl1KTMeXjkEewMZdJmigMdjzt5YNMdRWfKXw=` |

CI source SHA — `9dc2516ec5afe2624c442791293baefbef017cf6`:
- CI run https://github.com/skosovsky/prompty/actions/runs/38126366138 — pending.
- Host dispatch https://github.com/skosovsky/prompty/actions/runs/38126366062 —
  first attempt PASS обоих local/published jobs, но published artifact использовал
  закэшированный latest v0.16.3. Эта попытка не считается проверкой нового релиза;
  запущен rerun после доступности v0.16.4.


### Итог

CI https://github.com/skosovsky/prompty/actions/runs/38126366138 — PASS
на `9dc2516ec5afe2624c442791293baefbef017cf6`: check success; Lint, Unit tests,
Integration tests, End-to-end tests — все success.
Host dispatch https://github.com/skosovsky/prompty/actions/runs/38126366062 — PASS
на том же source SHA, attempt 2: local и published jobs success. Скачанный artifact
latest graph содержит v0.16.3; он не используется как доказательство нового релиза.
Доказательство нового релиза — pinned v0.16.4 downloads всех 13 modules с Origin SHA
и sums плюс published generator/core consumer fixture без local replace, test-race/vet PASS.
Основной CI проверяет принятый final code SHA; release candidate отличается только
ожидаемыми module metadata, это отдельно проверено diff.

Пользователь уточнил в конце: успешный `make release` завершает работу; дополнительную
погоню за latest CI artifact прекратить. Дальнейшие CI reruns/дополнительные проверки
не запускаются. Mandatory focused/make проверки уже PASS, dependency release blockers
отсутствуют; исходные критерии кода выполнены без изменения.

Итоговый source commit один в main: `9dc2516ec5afe2624c442791293baefbef017cf6`;
`git rev-list --count a36a34382a24213f2db0c01a36ebd5d8d9694a67..HEAD` — 1,
рабочая директория чистая. Релизные tags указывают на служебный metadata candidate
`962129e08e1c966c01156251319927ab0d5574f0`, который не добавлялся в main.
Результат для потребителя: core и prompty-gen v0.16.4 доступны без replace; consumer
может использовать generated descriptor без source normalizer и unreachable AST pass.
Kosmify normalizer не изменён (отдельная задача). Подтверждённых замечаний и блокеров нет.

`make release-finish` — PASS (exit 0); active release record архивирован существующим
workflow в `.git/library-releases/history/v0.16.4-962129e08e1c966c01156251319927ab0d5574f0-shell`.
~~~~~~~~
