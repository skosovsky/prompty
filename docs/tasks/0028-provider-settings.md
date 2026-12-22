---
id: 0028
title: "Трансляция настроек провайдеров"
status: blocked
priority: low
created: 2026-05-26
---

# Трансляция настроек провайдеров

## Зачем

Передавать специальные настройки провайдера.

## Что сделать

Сверить ProviderSettings с представлением SDK.

## Критерии готовности

Поддержанные настройки не теряются при трансляции.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task28.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: Универсальная трансляция ProviderSettings в адаптерах Prompty

## 1. Контекст и Цель

На данный момент библиотека `prompty` поддерживает базовые параметры (`temperature`, `max_tokens`, `top_p`) как строгие поля в `ModelOptions`. Однако провайдеры (LLM) регулярно добавляют специфичные параметры (например, управление reasoning/thinking, penalty-коэффициенты, seed, top_k).

**Цель:** Реализовать строгий, type-safe механизм передачи любых вендор-специфичных параметров из YAML-манифеста (`model_config.provider_settings`) напрямую в SDK провайдеров через соответствующие адаптеры библиотеки.
**Ограничение:** Ядро библиотеки `prompty` не должно ничего знать о специфичных ключах (например, `thinking_budget`). Вся логика маппинга должна быть инкапсулирована исключительно внутри пакетов `adapter/*`. Обратная совместимость не требуется (Clean Break).

## 2. Архитектурный контракт (Core)

1. Поле `ProviderSettings map[string]any` в структуре `prompty.ModelOptions` становится единственным и каноничным местом для всех не-базовых настроек.
2. YAML-парсер библиотеки должен гарантированно переносить блок `model_config.provider_settings` из манифеста в это поле без искажений.
3. Базовые, универсальные параметры (Temperature, MaxTokens, TopP) остаются строго типизированными полями `ModelOptions`.

## 3. Требования к утилитам (пакет `internal/cast`)

Поскольку YAML-парсеры распаковывают числа в `any` (обычно как `int` или `float64`), а SDK провайдеров требуют строгие типы (указатели на `float32`, `int32`), прямой type assertion (`val.(float32)`) вызовет панику.

Пакет `internal/cast` должен предоставлять (или быть расширен) безопасными функциями приведения:

* `ToFloat32(v any) (float32, error)`
* `ToInt32(v any) (int32, error)`
* `ToBool(v any) (bool, error)`
* `ToStringSlice(v any) ([]string, error)`
* `ToString(v any) (string, error)`

Адаптеры обязаны использовать этот пакет для извлечения значений из `ProviderSettings`, игнорируя ключи при ошибке приведения (fail-safe).

## 4. Обновление адаптеров (Пакет `adapter/*`)

Каждый адаптер должен реализовать внутреннюю функцию (например, `buildProviderConfig`) для трансляции `ModelOptions` + `ProviderSettings` во внутреннюю структуру SDK.

### 4.1. `adapter/gemini`

Реализовать маппинг следующих ключей из `ProviderSettings` в `genai.GenerateContentConfig`:

* `top_k` -> `TopK` (*float32)
* `presence_penalty` -> `PresencePenalty` (*float32)
* `frequency_penalty` -> `FrequencyPenalty` (*float32)
* `stop_sequences` -> `StopSequences` ([]string)
* **Reasoning (Thinking Config):** * `thinking` (bool) -> `ThinkingConfig.IncludeThoughts`
* `thinking_budget` (int) -> `ThinkingConfig.ThinkingBudget` (или эквивалентное поле в используемой версии SDK Google).



### 4.2. `adapter/openai`

Реализовать маппинг в `openai.ChatCompletionRequest`:

* `presence_penalty` -> `PresencePenalty` (float32)
* `frequency_penalty` -> `FrequencyPenalty` (float32)
* `seed` -> `Seed` (*int)
* `logprobs` -> `LogProbs` (bool)
* `top_logprobs` -> `TopLogProbs` (int)
* **Reasoning:**
* `reasoning_effort` (string) -> `ReasoningEffort` (enum: low, medium, high)
* *Примечание: Для o1/o3 моделей `temperature` может быть запрещена SDK, адаптер должен учитывать эти ограничения или делегировать ошибку вендору.*



### 4.3. `adapter/anthropic`

Реализовать маппинг в конфигурацию Anthropic:

* `top_k` -> `TopK` (int)
* `stop_sequences` -> `StopSequences` ([]string)

### 4.4. `adapter/ollama`

Реализовать маппинг (в структуру `api.Options`):

* `top_k` -> `TopK`
* `seed` -> `Seed`
* `num_ctx` -> `NumCtx`
* `repeat_penalty` -> `RepeatPenalty`

## 5. План выполнения (Clean Break)

1. **Cleanup:** Удалить любые специфичные для провайдеров хардкоды, костыли или фильтры на уровне ядра `prompty` или `ModelOptions` (если таковые имеются).
2. **Cast Utils:** Проверить и дополнить `internal/cast` необходимыми методами.
3. **Adapters Update:** Написать логику `buildConfig` для `gemini`, `openai`, `anthropic`, `ollama`.
4. **Unit Tests:** Для **каждого** адаптера написать тесты, проверяющие, что переданный `map[string]any` корректно преобразуется в структуры целевых SDK. (Например, что `top_k: 1` из YAML становится `*float32(1)` в Gemini SDK и `int(1)` в Anthropic SDK).
5. **Documentation:** Обновить README.md библиотеки: добавить раздел о том, как использовать `provider_settings` в YAML-манифестах для каждого провайдера.
~~~~~~~~
