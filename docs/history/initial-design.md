# Архив · docs/TD.md

Исторический документ. Не применять команды как действующие инструкции.

~~~~~~~~text
# Technical Design (post Task 1)

## Domain (prompty)

- **Roles**: `RoleSystem`, `RoleDeveloper`, `RoleUser`, `RoleAssistant`, `RoleTool`.
- **ContentPart**: `TextPart`, `MediaPart` (MediaType, MIMEType, URL, Data), `ReasoningPart`, `ToolCallPart`, `ToolResultPart`.
- **ChatMessage**: Role + []ContentPart.
- **ToolDefinition**: Name, Description, Parameters (JSON Schema).
- **SchemaDefinition**: Name, Description, Schema (for response_format).
- **PromptExecution**: Messages, Tools, ModelConfig, Metadata, ResponseFormat *SchemaDefinition.
- **MessageTemplate**: Role, Content (template string), Optional.

## ProviderAdapter (adapter package)

- `Translate(ctx context.Context, exec *prompty.PromptExecution) (any, error)`
- `ParseResponse(ctx context.Context, raw any) ([]prompty.ContentPart, error)`
- `ParseStreamChunk(ctx context.Context, rawChunk any) ([]prompty.ContentPart, error)` — return `(nil, ErrStreamNotImplemented)` if not supported.
- Helpers: `TextFromParts`, `ExtractModelConfig` (uses internal/cast for typed extraction).

## Manifest

- YAML bound to domain via `fileManifest` (no raw* DTOs). Direct unmarshal into `[]prompty.MessageTemplate`, `[]prompty.ToolDefinition`, etc. Validation and `buildTemplate()` produce `ChatPromptTemplate`.

## Payload (FormatStruct)

- Variable names: `prompt` tag first; if empty or `"-"`, fallback to `json` tag using `strings.Split(tag, ",")[0]`. Empty and `"-"` skipped.
- Reserved variable: `Tools`.

## Media URL (adapters)

- Adapters that do not accept URL (Anthropic, Ollama) download in `Translate(ctx, ...)` via `mediafetch.FetchImage`: https only, size limit, image MIME check. Data takes precedence over URL.

## Internal / packages

- **internal/cast**: ToFloat64, ToInt64, ToStringSlice (used by adapter.ExtractModelConfig).
- **mediafetch**: FetchImage(ctx, url, maxBytes) for safe image download.
~~~~~~~~
