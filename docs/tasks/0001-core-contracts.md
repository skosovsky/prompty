---
id: 0001
title: "Публичные типы ядра и передача контекста"
status: done
priority: low
created: 2026-02-28
---

# Публичные типы ядра и передача контекста

## Зачем

Согласовать API разных провайдеров.

## Что сделать

Передать контекст через вызовы и сверить типы сообщений.

## Критерии готовности

Контекст запроса доходит до адаптера, все модули присутствуют в рабочей области.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Историческая реализация — [коммит 0e3b7a5](https://github.com/skosovsky/prompty/commit/0e3b7a5fb75af9b3ea62e3c08d991a9a658d0a33).

Прежний путь `.cursor/docs/task1.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Task 1 outcome (DRY, breaking, no legacy)

## Done

1. **Workspace gate**: `go.work` lists root and all submodules; README Development section has pre-check (`go work sync`, `go build ./...`).
2. **Domain v2**: RoleDeveloper, MediaPart, ReasoningPart, SchemaDefinition; ImagePart removed; ResponseFormat on PromptExecution.
3. **Adapter contract**: Translate/ParseResponse/ParseStreamChunk take `context.Context`; ParseStreamChunk returns ErrStreamNotImplemented where not implemented.
4. **internal/cast**: ToFloat64, ToInt64, ToStringSlice; adapter uses cast in ExtractModelConfig.
5. **Manifest DRY**: rawManifest/raw* and convert() removed; fileManifest with yaml bind to domain types; buildTemplate().
6. **Payload json fallback**: prompt tag first; if empty/"-", json tag with `strings.Split(tag, ",")[0]`.
7. **Media URL download**: Anthropic and Ollama fetch image URL in Translate(ctx) via mediafetch (https, size limit, MIME). doc.go updated.
8. **Tests and docs**: adapter tests use context.Background(); json fallback test; ParseStreamChunk test; cast tests in internal/cast; TD.md and task1.md synced with API.

## Adapter summary

| Adapter   | Translate(ctx, exec)      | ParseResponse(ctx, raw) | ParseStreamChunk     |
|-----------|---------------------------|--------------------------|----------------------|
| openai    | *ChatCompletionNewParams  | *Message                 | ErrStreamNotImplemented |
| anthropic | *MessageNewParams         | *Message                 | ErrStreamNotImplemented |
| gemini    | *GenerateContentRequest   | *GenerateContentResponse | ErrStreamNotImplemented |
| ollama    | *api.ChatRequest          | *api.ChatResponse        | ErrStreamNotImplemented |

MediaPart URL: OpenAI/Gemini can pass URL; Anthropic/Ollama download in Translate via mediafetch.
~~~~~~~~
