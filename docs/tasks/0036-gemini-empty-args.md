---
id: 0036
title: "Пустые аргументы вызова Gemini"
status: done
priority: low
created: 2026-09-14
---

# Пустые аргументы вызова Gemini

## Зачем

Разобрать вызов Gemini без аргументов.

## Что сделать

Нормализовать пустой набор аргументов.

## Критерии готовности

Результат содержит корректный пустой JSON-объект.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит 860146d](https://github.com/skosovsky/prompty/commit/860146dd6e74154abbaad415d9a44e112a05c16d).

Прежний путь `.cursor/docs/task36.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: task36 — Пустые args function call в Gemini ParseResponse

**Источник:** https://github.com/skosovsky/prompty/issues/3
**Статус:** ready for implementation
**Тип релиза:** `make release-patch`

## Контекст

`adapter/gemini.ParseResponse` сейчас fail-closed: `len(fc.Args) == 0` даёт `adapter.ErrMalformedArgs`. Нестримовый путь (`GenerateWithTools`) падает на function call без параметров, хотя стримовый `ParseStreamChunk` уже принимает пустые args и не считает их ошибкой.

Провайдер часто опускает объект аргументов для tools без обязательных параметров. Пустой map и `nil` map — валидный вызов, а не битый JSON. Ошибка возникает в парсере ответа, до исполнения tool.

Границы: менять только контракт разбора ответа Gemini-адаптера. Не тащить в `prompty` домен вызывающего приложения, orchestration и чужие библиотеки. Обратную совместимость сохранять не нужно, если текущий fail-closed мешает чистому контракту.

## Цель

В `ParseResponse` трактовать пустые function-call args как пустой JSON-объект `{}`, в том же смысле, в каком stream уже принимает такой вызов.

## Реализация

В `adapter/gemini` `ParseResponse`:

- `len(fc.Args) == 0` (включая `nil` и пустой map) → `prompty.ToolCallPart{ID, Name, Args: "{}"}`.
- Не вызывать `json.Marshal` на `nil` map: это даст `null`, а не объект.
- Ошибки marshal по-прежнему `adapter.ErrMalformedArgs`.
- Не менять сигнатуры публичных типов.
- Не расширять задачу на другие адаптеры и на `ToolCallArgsForTranslate`.

Заменить `TestParseResponse_EmptyFunctionCallArgsFailsClosed` тестом, что пустые args успешны и дают `Args == "{}"`. Покрыть `nil` map и пустой map.

При необходимости уточнить `adapter/gemini/doc.go`: пустые args в non-stream — валидный `{}`; `ErrMalformedArgs` только для реально невалидного JSON / marshal error.

## Acceptance Criteria

- [ ] `ParseResponse` для function call с `Args: map[string]any{}` возвращает `ToolCallPart` с `Args == "{}"` и без ошибки.
- [ ] `ParseResponse` для function call с `Args: nil` возвращает `ToolCallPart` с `Args == "{}"` и без ошибки.
- [ ] Function call с непустыми сериализуемыми args по-прежнему маршалится в JSON-объект.
- [ ] Несериализуемые args по-прежнему дают ошибку, `errors.Is(..., adapter.ErrMalformedArgs)`.
- [ ] Тест fail-closed на пустые args удалён или заменён; новый тест фиксирует успех с `"{}"`.
- [ ] `ParseStreamChunk` не регрессирует: пустые args не являются ошибкой.
- [ ] Тесты в AAA-стиле.
- [ ] `make lint` и `make test` проходят.

## Release

Основной путь: `make release-patch`. Правка локальная: non-stream parse больше не считает пустые args malformed. Сигнатуры и набор ошибок не меняются.

`make release-break` не нужен: нет нового публичного API, нет удаления типов, нет смены сигнатур. Меняется только ложное отклонение валидного пустого объекта.

## Closeout для GitHub issue

После реализации закрыть issue #3.

В комментарии при закрытии явно написать авторам, что менять в своём коде:

- created/implemented task: `.cursor/docs/task36.md`;
- non-stream `ParseResponse` / `GenerateWithTools` больше не возвращает `adapter.ErrMalformedArgs` на пустые function-call args;
- такой вызов приходит как `prompty.ToolCallPart` с `Args` равным `{}`;
- убрать ветки, которые ловили `empty function call args` / `ErrMalformedArgs` и ретраили или роняли узел из-за tools без параметров;
- исполнять zero-parameter tools как вызов с пустым JSON-объектом, без обходных схем на стороне приложения;
- стримовый путь менять не требуется, если он уже принимал пустые args.
~~~~~~~~
