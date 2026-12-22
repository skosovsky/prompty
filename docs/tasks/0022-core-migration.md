---
id: 0022
title: "Миграция публичных типов ядра"
status: blocked
priority: low
created: 2026-03-26
---

# Миграция публичных типов ядра

## Зачем

Упростить публичные точки вызова.

## Что сделать

Перенести вызовы на Invoker и отделить кеш удалённого реестра.

## Критерии готовности

Потребители используют новые методы и явно подключают кеш.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task22.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: task22 — Clear-break migration ядра `prompty` (expanded scope)

**Статус:** In progress
**Дата обновления:** 2026-03-26
**Тип релиза:** Major / Clear Break

## Резюме

Task22 выполняется как единая clear-break миграция, а не как узкий cleanup:

1. Публичный контракт `Invoker` переведен на `Execute/ExecuteStream` без deprecated alias.
2. `ParseStreamChunk` в concrete adapters очищен от неиспользуемого `context.Context`.
3. Gemini grounding переведен на `ModelOptions.ProviderSettings`.
4. `remoteregistry` разделен на stateless base + явный cache decorator `WithCache`.
5. Truncation вынесен из core в `ext/truncate`.
6. Начата foundation-миграция мультимодальности (MIME-driven media routing в adapters) и она должна быть доведена до консистентного состояния.

## Зафиксированные решения

1. Rename `Generate* -> Execute*` делается как чистый breaking change.
2. `GenerateText(...)` и `GenerateStructured(...)` не переименовываются.
3. `WithTTL(...)` удаляется из базового `remoteregistry.New(...)`; кэш включается только явным `WithCache(...)`.
4. "Vision 2026 Foundation" не выносится в отдельную задачу: выполняется в рамках task22.

## Scope

### 1) Public API vocabulary

- `prompty.Invoker` использует только:
  - `Execute(ctx, exec) (*Response, error)`
  - `ExecuteStream(ctx, exec) iter.Seq2[*ResponseChunk, error]`
- Repo-wide не остается обращений `.Generate(` / `.GenerateStream(` на invoker wrappers.
- README/examples/tests синхронизируются с новым словарем.

### 2) Stream parsing API cleanup

- В `anthropic`, `gemini`, `ollama`:
  - `ParseStreamChunk(rawChunk any) ([]prompty.ContentPart, error)`
- Удаляется `ctx` из сигнатур и вызовов, поскольку parsing helper синхронный.

### 3) Gemini provider settings

- `gemini_search_grounding` читается только из:
  - `exec.ModelOptions.ProviderSettings["gemini_search_grounding"]`
- Путь через `ChatMessage.Metadata` не используется.

### 4) Remote registry split

- `remoteregistry.New(...)` остается stateless (fetch + parse + env fallback).
- Cache/dedupe живут только в `WithCache(base, ttl)`.
- `Evict/EvictAll` принадлежат только cached decorator.
- Тесты покрывают base/cached behavior, включая proxy `List/Stat/Close`.

### 5) Truncation extraction

- Root `truncate.go` удаляется из core API.
- Новый пакет: `github.com/skosovsky/prompty/ext/truncate`.
- `middleware/contextx` использует `ext/truncate` и immutable `exec.WithMessages(...)`.

### 6) Multimedia foundation (phase-in within task22)

- OpenAI adapter: MIME-driven routing (`image/*`, `audio/*`, file-like content).
- Gemini adapter: generic media bytes/URI, без image-only guard.
- Anthropic adapter: image + PDF support (base64-oriented flow).
- Ollama adapter: остается image-only по возможностям провайдера, но синхронизируется с новым vocabulary.
- Документация и тесты должны соответствовать реальному поведению adapters.

## Definition of Done

1. Нет `Generate/GenerateStream` в публичном invoker-контракте и invoker wrappers.
2. `ParseStreamChunk` без `context.Context` в `anthropic/gemini/ollama`.
3. Нет чтения `msg.Metadata["gemini_search_grounding"]`.
4. Базовый `remoteregistry` не содержит встроенный cache/mutex/singleflight.
5. `WithCache(...)` покрыт тестами cache hit/expiry/dedupe/evict и proxy `List/Stat/Close`.
6. Truncation в core удален; middleware работает через `ext/truncate`.
7. Adapter docs/README и root README не противоречат фактическому поведению кода.
8. MIME-routing изменения в OpenAI/Gemini/Anthropic подтверждены unit-тестами.
9. Приемка: `make test` и `make lint` (или зафиксированный blocker окружения).

## Acceptance

Из корня репозитория:

```bash
make test
make lint
```

Если в окружении отсутствуют `go`/`golangci-lint`, это фиксируется как verification blocker.
~~~~~~~~
