---
id: 0050
title: "Пустая часть в потоке Gemini"
status: done
priority: low
created: 2026-11-08
---

# Пустая часть в потоке Gemini

## Зачем

Сохранить корректный поток Gemini при пустой части.

## Что сделать

Проверить пустую часть кадра с метриками.

## Критерии готовности

Уже полученный вызов и метрики не теряются.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит 6c59c68](https://github.com/skosovsky/prompty/commit/6c59c6831bebac6f8cd516a6d891b98dc4ac14b6).

Прежний путь `.cursor/tasks/issue-7-gemini-empty-stream-part.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# #7 Gemini stream rejects usage frame containing an empty part

https://github.com/skosovsky/prompty/issues/7

### Problem

With `prompty` and `prompty/adapter/gemini` v0.17.2, a Gemini stream can fail with `prompty: invalid or incomplete stream protocol` when a usage frame carries an empty SDK part. Reproduced with the official Gemini Go SDK against a local scripted SSE server. The same sequence occurred on three production attempts with Gemini 3.8 Flash.

### Minimal reproduction

Serve these SSE events in order to the official Go SDK, then consume the adapter with `prompty.NewStream(..., prompty.StreamNative, ...).Events()`:

```text
data: {"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"call_probe","name":"lookup","args":{"key":"example"}},"thoughtSignature":"AAI/"}]}}]}

data: {"candidates":[{"content":{"role":"model","parts":[{}]}}],"usageMetadata":{"promptTokenCount":100,"totalTokenCount":110}}

data: {"candidates":[{"finishReason":"STOP"}]}
```

The adapter emits a tool delta, then a `StreamUsage` frame with zero content parts and one `gemini.source_part` annotation. The core rejects that frame before consuming `STOP`. As a control, replacing the second event with plain `usageMetadata` completes the same stream.

### Expected behavior

Treat the empty placeholder as having no logical content in the Gemini adapter. Preserve usage, the tool call, provider signatures, and the ordering of substantive parts. Keep the core rule that usage frames carry metadata only.

Add an SDK-backed regression for the sequence above, checking completion with the original tool call and usage. Cover preservation of signed parts and source ordering when skipping the placeholder.
~~~~~~~~
