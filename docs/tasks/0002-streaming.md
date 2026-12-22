---
id: 0002
title: "Потоковые ответы, структурированный вывод и кеш"
status: blocked
priority: low
created: 2026-02-28
---

# Потоковые ответы, структурированный вывод и кеш

## Зачем

Показывать ответ по частям и получать типизированный результат.

## Что сделать

Реализовать разбор частей потока и структурированных ответов.

## Критерии готовности

В потоке сохраняются текст и аргументы вызовов.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task2.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
[TZ] Prompty Task 2: Streaming, Structured Outputs & Caching
🎯 Мотивация и цели
Streaming (Agentic UI): Реализовать ParseStreamChunk во всех адаптерах для поддержки потоковой передачи текста и вызовов инструментов в реальном времени. Без сетевой логики — только чистый парсинг (сеть остается на откуп клиентам вроде kosmify).

Structured Outputs: Довести до конца поддержку ResponseFormat, добавленную в Task 1, научив адаптеры передавать схемы провайдерам. Это критично для стабильного JSON-вывода (Type-Safe LLM).

Prompt Caching: Внедрить абстракцию для кэширования контекста, чтобы экономить бюджет на огромных системных промптах и документах (в первую очередь для Anthropic, где требуется явная разметка).

🛠 Этап 1: Доработка доменной модели и YAML Манифеста
1.1. Интеграция ResponseFormat в манифесты

Файл: manifest/manifest.go

Действие:

Добавить поле в fileManifest: ResponseFormat *prompty.SchemaDefinition yaml:"response_format"

В функции buildTemplate проверять: если m.ResponseFormat != nil, добавлять опцию компилятора.

Файл: option.go

Создать опцию WithResponseFormat(schema *SchemaDefinition) Option (если её еще нет), которая сохраняет схему в ChatPromptTemplate (и далее в PromptExecution).

1.2. Абстракция CacheControl (Prompt Caching)

Файл: prompty.go

Действие:
Добавить поле CacheControl string (для расширяемости, типичные значения: "" - отключено, "ephemeral" - включено) в следующие структуры:

MessageTemplate

Структуры, реализующие ContentPart (например, TextPart, MediaPart).

Файл: manifest/manifest.go
Добавить маппинг cache_control из YAML для MessageTemplate.

🛠 Этап 2: Structured Outputs в Адаптерах
Адаптеры должны научиться читать exec.ResponseFormat в методе TranslateTyped и мапить его в DTO провайдеров.

2.1. OpenAI (adapter/openai/openai.go)

Если exec.ResponseFormat != nil, добавить в ChatCompletionNewParams:

JSON
"response_format": {
  "type": "json_schema",
  "json_schema": {
     "name": "response_schema",
     "schema": <exec.ResponseFormat.Schema>
  }
}
2.2. Gemini (adapter/gemini/gemini.go)

Если exec.ResponseFormat != nil, добавить в GenerateContentConfig:

ResponseMimeType: "application/json"

ResponseSchema: <маппинг exec.ResponseFormat в схему Gemini>

2.3. Anthropic / Ollama

Anthropic пока не имеет нативного поля response_format (обычно это решается форсированным вызовом Tool). Если нативная передача схемы невозможна — явно возвращать ошибку (например, ErrStructuredOutputNotSupported), либо игнорировать с warning (в лог или комментарий), чтобы сохранить абстракцию.

🛠 Этап 3: Prompt Caching в Адаптерах
3.1. Anthropic (adapter/anthropic/anthropic.go)

Anthropic требует явной передачи флага кэширования.

В методе TranslateTyped, при формировании блоков (TextBlock, ImageBlock), если исходный ContentPart или MessageTemplate имеет CacheControl: "ephemeral", добавлять в структуру блока поле:
CacheControl: map[string]string{"type": "ephemeral"}.

3.2. OpenAI / Gemini

Явно игнорировать флаг CacheControl. OpenAI кэширует контекст автоматически по префиксу. Gemini использует отдельный Cache API (что выходит за рамки парсинга промпта).

🛠 Этап 4: Реализация Streaming (ParseStreamChunk)
Заменить заглушки ErrStreamNotImplemented на реальный парсинг дельт (deltas).

Правила для всех адаптеров:

Метод ParseStreamChunk(ctx context.Context, rawChunk any) ([]prompty.ContentPart, error) должен:

Делать строгий type assertion rawChunk в DTO ответа провайдера.

Извлекать текст и упаковывать его в prompty.TextPart.

Извлекать куски вызовов инструментов (ID, Name, Arguments string chunk) и упаковывать в prompty.ToolCallPart (или аналогичную структуру для потоковых тулов).

Задачи по провайдерам:

OpenAI: Парсинг *openai.ChatCompletionStreamResponse (извлечение Choices[0].Delta). Поддержка склейки ToolCalls.

Anthropic: Маппинг их event-driven стрима: content_block_delta (для текста) и tool_use (для тулов).

Gemini: Разбор чанков из genai.GenerateContentResponse (у Gemini чанки часто приходят целыми блоками текста).

Ollama: Парсинг api.ChatResponse при Done: false.

✅ Definition of Done (Критерии приемки)
Bugfix/Manifest: YAML с полем response_format успешно парсится и передается в PromptExecution.

Structured Outputs: Вызов Translate для OpenAI и Gemini корректно включает json_schema в итоговый payload, если задан ResponseFormat.

Prompt Caching: В маппинге Anthropic появляется узел cache_control, если в промпте задан флаг "ephemeral". Исключение: пока anthropic-sdk-go не экспортирует типы блоков с CacheControl, реализация отложена (хелперы передают cache_control в API вызовы, но узел в блоке не проставляется).

Streaming: Ни один адаптер не возвращает ErrStreamNotImplemented. Исключение: Anthropic — ParseStreamChunk пока не реализован, адаптер возвращает ErrStreamNotImplemented до появления маппинга их stream events (content_block_delta, tool_use).

Тесты:

Добавлен тест в manifest_test.go на парсинг response_format.

В тестах адаптеров добавлены кейсы для TranslateTyped (со Structured Outputs и Caching).

В тестах адаптеров добавлены кейсы для ParseStreamChunk (mocking stream deltas).

DRY & Границы: В коде prompty нет генераторов JSON-схем через рефлексию (это делает toolsy) и нет сетевых итераторов.
~~~~~~~~
