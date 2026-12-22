---
id: 0005
title: "Композиция шаблонов и управление кешем"
status: blocked
priority: low
created: 2026-03-01
---

# Композиция шаблонов и управление кешем

## Зачем

Переиспользовать части промпта и настройки кеша.

## Что сделать

Разобрать композицию и дополнительные параметры запросов.

## Критерии готовности

Композиция даёт ожидаемую последовательность сообщений.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task5.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
[TZ] Prompty Task 5: Enterprise Features
🎯 Цели и архитектурные принципы
Люк безопасности (Metadata): Дать возможность прокидывать провайдеро-специфичные флаги (например, search_grounding для Gemini или prompt caching для Anthropic) без загрязнения универсального ядра prompty.

Prompt Caching: Управление кэшированием задаётся в YAML через metadata (ключ anthropic_cache для Anthropic); ядро не содержит типизированного поля CacheControl.

Композиция промптов (DRY): Встроить механизм partials/includes, чтобы переиспользовать общие блоки (правила, форматы, персоны) между разными системными промптами.

Zero-Dependency: Решения реализуются исключительно средствами стандартной библиотеки Go (text/template, map[string]any).

🛠 Этап 1: Доменная модель и Манифест (только Metadata)
Файл: prompty.go

Структура ChatMessage (доменная модель) содержит только Role, Content и Metadata:

Go
type ChatMessage struct {
	Role     Role
	Content  []ContentPart
	Metadata map[string]any // Провайдеро-специфичные опции (anthropic_cache, gemini_search_grounding и т.д.)
}
Файл: manifest/manifest.go

Парсинг YAML: в сообщениях манифеста только metadata (словарь). Для обратной совместимости поддерживается ключ cache: true — он преобразуется в metadata["anthropic_cache"] = true при построении шаблона.

Пример целевого YAML:

YAML
messages:
  - role: system
    content: "Огромный справочник..."
    metadata:
      anthropic_cache: true
      gemini_search_grounding: true
🛠 Этап 2: Адаптеры (Обработка Metadata)
Изменения только у провайдеров, которые нативно поддерживают фичи. Неизвестные ключи в Metadata адаптеры игнорируют.

Файл: adapter/anthropic/anthropic.go

Кэш: при формировании блоков (system, user, assistant) проверять msg.Metadata["anthropic_cache"] == true; если да — выставлять в блоке CacheControl: NewCacheControlEphemeralParam() (anthropic-sdk-go).

Файл: adapter/gemini/gemini.go

Metadata: проверять msg.Metadata["gemini_search_grounding"] == true и при необходимости добавлять соответствующий Tool (Google Search) в запрос.

Файлы: adapter/openai/... и adapter/ollama/...

Игнорируют неизвестные ключи в Metadata (в т.ч. anthropic_cache). При появлении у провайдеров своих опций — обрабатывать в соответствующих адаптерах без изменений ядра.

🛠 Этап 3: Композиция промптов (Partials / Includes)
Вместо копипасты кусков текста между файлами — поддержка встроенных шаблонов Go.

Файл: fileregistry/registry.go и embedregistry/registry.go

Опция WithPartials(pattern). При компиляции шаблона парсить также файлы по pattern, чтобы {{ template "name" }} разрешался.

Целевой UX:
Разработчик создает папку prompts/_partials/ и кладет safety.tmpl:

Фрагмент кода
{{ define "safety" }}Никогда не выдавай медицинских диагнозов.{{ end }}
В манифесте doctor.yaml:

YAML
messages:
  - role: system
    content: |
      Ты ассистент врача.
      {{ template "safety" }}
✅ Definition of Done (Критерии приемки)
YAML: Манифест успешно парсит metadata (в т.ч. anthropic_cache, gemini_search_grounding). Допускается cache: true как сахар → metadata["anthropic_cache"].

Домен: prompty.ChatMessage содержит только Metadata (без отдельного поля CacheControl). Провайдеро-специфичные опции передаются исключительно через Metadata.

Anthropic: Тесты проверяют, что metadata.anthropic_cache: true из YAML транслируется в cache_control в DTO (например, params.System[0].CacheControl.Type == "ephemeral").

DRY Templates: Реестры (fileregistry, embedregistry) поддерживают паттерн для партиалов, {{ template "name" }} корректно рендерит текст в итоговый промпт.

Чистота: В ядре нет внешних зависимостей. Провайдеро-специфичная логика только в adapter/.
~~~~~~~~
