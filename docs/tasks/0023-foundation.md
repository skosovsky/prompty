---
id: 0023
title: "Базовые контракты выполнения и кеширования"
status: blocked
priority: low
created: 2026-03-27
---

# Базовые контракты выполнения и кеширования

## Зачем

Унифицировать кеширование и проверку медиатипов.

## Что сделать

Сверить настройки кеша и MIME на границе SDK.

## Критерии готовности

Правила поддерживаемых форматов воспроизводимы.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task23.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: task23 — Vision 2026 Foundation (Hard Clear Break)

**Статус:** Approved for implementation
**Дата обновления:** 2026-03-27
**Тип релиза:** Major / Hard Clear Break

## Резюме

`task23` не является doc-sync задачей.

Это задача внедрения двух намеренно ломающих изменений:

1. полная замена legacy-контракта prompt caching:
   - удалить `CachePoint bool`;
   - внедрить типизированный `CacheControl`;
   - поддержать cache control не только на уровне сообщения, но и на уровне content parts;
2. зачистка adapter layer от hand-written MIME allowlists:
   - убрать искусственные блокировки по `image/*` / `pdf` / similar;
   - перейти к strict pass-through, где адаптер доверяет `MIMEType` и пытается отправить контент в provider request без продуктовой MIME-валидации внутри `prompty`.

Truncation не входит в активную работу этой задачи: вынос в `ext/truncate` уже считается completed baseline.

## Executive Decisions

### 1. Prompt caching: Replace, не coexist

- `CachePoint bool` считается legacy и должен быть удален.
- В этой задаче не допускается модель "оставим `CachePoint`, а `CacheControl` добавим потом".
- Breaking change выполняется сразу.

### 2. Strict pass-through вместо fail-fast MIME filtering

- Адаптеры не являются продуктовыми валидаторами MIME-типов.
- Адаптер не должен блокировать новый формат только потому, что библиотека еще не обновлялась.
- Если провайдер не поддерживает формат, ошибку должен вернуть сам provider API.

### 3. Video roadmap не нужен

- Отдельный roadmap на `video/*` не требуется.
- Если provider API уже принимает `video/*` через стандартный content array / media block, библиотека должна пропустить его без нового релиза.

## Важное уточнение по типам Go

В Go нельзя добавить поле в интерфейс `ContentPart`.

Поэтому формулировка "CacheControl на уровне ContentPart" в рамках реализации означает:

1. интерфейс `ContentPart` остается marker/sealed interface;
2. `CacheControl *CacheControl` добавляется в concrete content part structs, для которых это имеет смысл;
3. clone/render/adapter pipeline обязан сохранить эти поля без потери.

Минимально ожидаемые кандидаты:

- `TextPart`
- `MediaPart`

При необходимости допускается распространить это и на другие part types, если это упрощает единообразие API.

## Цель

Подготовить `prompty` к 2026-style provider evolution:

1. cache policy задается явно и типизированно;
2. part-level cache annotations поддерживаются в core;
3. adapter layer не закрывает новые media capabilities hand-written allowlist-ами;
4. provider capability drift не требует релиза `prompty` только ради снятия локальной MIME-блокировки.

## Scope

### 1. Breaking change: заменить `CachePoint` на `CacheControl`

**Файлы минимум:**

- `prompty.go`
- `clone.go`
- `template.go`
- `manifest/raw.go`
- `manifest/parse.go`
- тесты и README, где упоминается `CachePoint` / `cache: true`

**Требования:**

1. Ввести новый core-type:

```go
type CacheControl struct {
    Type string `json:"type,omitempty" yaml:"type,omitempty"`
}
```

2. Удалить `CachePoint bool` из:
   - `ChatMessage`
   - `MessageTemplate`
   - internal parsed-template DTO
   - clone helpers
   - manifest build pipeline

3. Добавить `CacheControl *CacheControl` в:
   - `ChatMessage`
   - concrete `ContentPart` implementations, где поддерживается part-level caching

4. Семантика:
   - `nil` означает отсутствие cache hint;
   - `"ephemeral"` является первым поддерживаемым типом;
   - тип не зашивается в bool и не ограничивается единственным сценарием Anthropic.

5. Любые тесты и документация, завязанные на `CachePoint`, должны быть переписаны на новый контракт.

### 2. Manifest/template pipeline должен уметь message-level и part-level cache control

**Файлы минимум:**

- `manifest/raw.go`
- `manifest/parse.go`
- `parser/yaml/yaml.go`
- `template.go`
- генерация/рендеринг сообщений

**Требования:**

1. Манифест должен поддерживать явный `cache_control`, а не legacy `cache: true`.

2. Legacy `cache: true` не поддерживается в новом контракте:
   - YAML parser работает в strict режиме и должен отбрасывать unknown field `cache`;
   - в core допускается только `cache_control`.

3. Шаблонный pipeline обязан:
   - сохранять `CacheControl` на уровне message;
   - сохранять `CacheControl` на уровне part;
   - не терять эти поля при `Format`, `FormatStruct`, `WithHistory`, `WithMessages`, `Normalize`, cloning.

4. Если при слиянии/нормализации нескольких system/developer сообщений cache semantics становятся неоднозначными, это должно быть явно зафиксировано в коде и тестах.

### 3. Anthropic: перейти от message-bool semantics к typed cache control

**Файлы минимум:**

- `adapter/anthropic/anthropic.go`
- `adapter/anthropic/anthropic_test.go`
- `adapter/anthropic/README.md`

**Требования:**

1. Адаптер должен читать новый `CacheControl`, а не `CachePoint`.

2. Если `CacheControl` установлен на message-level, адаптер должен транслировать его в те provider blocks, где SDK/API это допускает.

3. Если `CacheControl` установлен на part-level, part-level значение имеет приоритет над message-level default.

4. Для `"ephemeral"` адаптер обязан формировать `cache_control: {"type":"ephemeral"}`.

5. Если конкретный block type в SDK не позволяет cache control, это ограничение должно быть отражено в тестах и документации, а не маскироваться старым bool API.

### 4. OpenAI/Gemini: новый cache contract разрешен, но может быть ignored

**Файлы минимум:**

- `adapter/openai/openai.go`
- `adapter/gemini/gemini.go`
- README/doc comments

**Требования:**

1. Адаптеры должны принимать новый `CacheControl` без ошибки.

2. Если provider не использует такой hint в текущем API, адаптер может безопасно игнорировать поле.

3. Комментарии и docs должны ссылаться на `CacheControl`, а не на `CachePoint`.

### 5. Удалить hand-written MIME allowlists из adapters

**Файлы минимум:**

- `adapter/openai/openai.go`
- `adapter/anthropic/anthropic.go`
- `adapter/ollama/ollama.go`
- соответствующие тесты и doc files

**Требования:**

1. Из adapter translation logic должны быть удалены продуктовые проверки вида:
   - "разрешены только image/*";
   - "разрешены только image/PDF";
   - другие локальные MIME allowlists, существующие только как защитный фильтр библиотеки.

2. Адаптер обязан доверять `MIMEType` и пытаться построить provider request максимально прозрачно.

3. Ошибка unsupported media type должна по возможности приходить от provider API, а не от hand-written проверки внутри `prompty`.

4. Если текущий typed SDK не позволяет прозрачно выразить generic media block, это не является основанием оставить старый fail-fast.

5. Если provider request shape в текущем API не имеет универсального media поля (например image-only input), адаптер обязан:
   - не искажать wire shape (не сериализовать audio/video/document в image field);
   - возвращать явную capability error вместо подмены семантики payload.

### 6. Provider-specific expectations

#### OpenAI

- MIME-driven routing остается.
- `audio/*` должно продолжать маппиться в `input_audio`, где это требуется API.
- `image/*` должно продолжать идти в image content part.
- Для новых типов не допускается legacy-блокировка только потому, что они не перечислены в if/switch.

#### Anthropic

- Текущая image/PDF-only логика считается legacy-ограничением адаптера.
- Задача адаптера: не решать продуктово, что "можно" и "нельзя", а формировать provider payload настолько generic, насколько позволяет transport layer.

#### Ollama

- В текущем API chat media field остается image-only (`images`).
- Следовательно, adapter должен явно принимать только `image/*` для user media и отклонять остальные MIME без искажения payload.

## Completed Baseline

Следующие вещи не являются новым scope task23:

1. `truncate` уже вынесен в `ext/truncate`.
2. `middleware/contextx` уже использует `ext/truncate.DropOldest(...)`.
3. Невалидные ссылки на `task24` / `Task 25` должны быть удалены как hygiene cleanup, но это сопутствующая правка, а не суть задачи.

## Out of Scope

- Отдельный продуктовый roadmap для `video/*`.
- Сохранение `CachePoint` ради backward compatibility.
- Поддержка coexistence старого и нового cache API как долгоживущего состояния.

## Definition of Done

1. Repo-wide отсутствует `CachePoint` в production code.
2. В core присутствует новый `CacheControl` contract.
3. `ChatMessage` и поддерживаемые concrete content parts несут `CacheControl`.
4. Manifest/template/render/clone pipeline не теряет `CacheControl`.
5. `adapter/anthropic` использует новый typed cache contract и покрыт unit-тестами:
   - message-level cache control;
   - part-level cache control;
   - приоритет part-level над message-level.
6. `adapter/openai`, `adapter/anthropic`, `adapter/ollama` не содержат hand-written MIME allowlists, которые блокируют новые media types сверх фактических ограничений provider transport layer.
7. README и adapter docs больше не используют термин `CachePoint`.
8. Truncation не возвращен в core и не смешан с этой migration.

## Acceptance

Минимум:

```bash
go test ./...
```

Дополнительно проверить целевые адаптеры:

```bash
(cd adapter/openai && go test ./...)
(cd adapter/anthropic && go test ./...)
(cd adapter/ollama && go test ./...)
```

Если реализация strict pass-through потребует отказа от текущего typed SDK transport в одном из адаптеров, это считается допустимым и ожидаемым последствием task23, а не scope creep.

## Риски, которые нужно осознавать заранее

1. Part-level caching ломает текущую простую bool-модель и затрагивает core DTO, manifest parser, template rendering и adapter tests.
2. Strict pass-through может потребовать не "удалить пару if", а переписать request-mapping слой там, где SDK не предоставляет generic media union.
3. `Normalize()` и другие merge helpers должны иметь явно проверенную семантику для cache inheritance/precedence, иначе поведение станет неочевидным после breaking change.
~~~~~~~~
