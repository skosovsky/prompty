---
id: 0013
title: "Границы компонентов Prompty v2"
status: blocked
priority: low
created: 2026-03-16
---

# Границы компонентов Prompty v2

## Зачем

Изолировать парсеры и необязательные возможности.

## Что сделать

Разделить порты ядра, разбор манифестов и потоковые адаптеры.

## Критерии готовности

Потребитель может подключить только нужные компоненты.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task13.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: Архитектура библиотеки Prompty v2.0 (Clean Break)

## 1. Философия и Принципы ядра

1. **Zero Core Dependencies:** Ядро (`prompty`) не зависит от `gopkg.in/yaml.v3` и внешних SDK провайдеров.
2. **Generics-First (Type Safety):** Полный отказ от `any` в контрактах адаптеров. Использование дженериков для обеспечения безопасности на этапе компиляции.
3. **ISP & Polyfills:** Стриминг реализуется через опциональные интерфейсы и нативные итераторы Go 1.23 (`iter.Seq2`), с автоматическим фолбэком для простых провайдеров.
4. **Сквозная расширяемость:** Нативная поддержка паттерна Middleware (Interceptor).
5. **3 уровня DX (Developer Experience):** От хелперов-однострочников до подготовки под будущую кодогенерацию.

---

## 2. Изоляция парсеров (Zero Dependency Core)

Ядро должно уметь работать с манифестами, но парсинг делегируется.

**Реализация:**

1. В пакете `prompty/manifest` (или `prompty`) объявляется интерфейс:

```go
type Unmarshaler interface {
	Unmarshal(in []byte, out any) error
}

```

2. Сигнатура парсинга меняется: `func Parse(data []byte, u Unmarshaler) (*Manifest, error)`.
3. Создается отдельный подпакет (например, `prompty/parser/yaml`), который импортирует `gopkg.in/yaml.v3` и реализует `Unmarshaler`. Реестр (`Registry`) при инициализации принимает этот парсер извне.

---

## 3. Ядро и Дженерики (Интерфейсы Адаптеров)

Разделение ответственности: разработчики адаптеров работают с жестко типизированным SDK провайдера, а конечные пользователи — с единым фасадом.

**Внутренние контракты (`prompty/adapter`):**

```go
package adapter

import (
    "context"
    "iter"
)

// ProviderAdapter - базовый (синхронный) контракт (обязателен)
type ProviderAdapter[Req any, Resp any] interface {
	Translate(ctx context.Context, exec *prompty.PromptExecution) (Req, error)
	Execute(ctx context.Context, req Req) (Resp, error)
	ParseResponse(ctx context.Context, raw Resp) (*prompty.Response, error)
}

// StreamerAdapter - опциональный контракт (Capability Check)
type StreamerAdapter[Req any] interface {
	ExecuteStream(ctx context.Context, req Req) iter.Seq2[*prompty.ResponseChunk, error]
}

```

**Внешний контракт (Фасад для пользователя):**

```go
package prompty

type LLMClient interface {
	Generate(ctx context.Context, exec *PromptExecution) (*Response, error)
	GenerateStream(ctx context.Context, exec *PromptExecution) iter.Seq2[*ResponseChunk, error]
}

```

---

## 4. Паттерн Polyfill для Стриминга (LLMClient)

`LLMClient` должен скрывать от пользователя факт того, умеет ли адаптер стримить.

**Логика внутри `clientImpl.GenerateStream`:**

1. Проверить адаптер через приведение типов: `streamer, ok := c.adapter.(adapter.StreamerAdapter[any])` (с учетом типов).
2. **Если поддерживает:** Транслировать запрос и вернуть `streamer.ExecuteStream(...)`.
3. **Если НЕ поддерживает (Fallback):** * Сделать синхронный вызов `c.Generate(...)`.
* Вернуть `iter.Seq2`, который за одну итерацию отдает весь полученный текст как единый псевдо-чанк (`IsFinished: true`).



---

## 5. Паттерн Middleware

Движок перехватчиков для логирования, трейсинга и лимитов.

**Контракты:**

```go
type ExecutionHandler func(ctx context.Context, exec *PromptExecution) (*Response, error)

type Middleware func(next ExecutionHandler) ExecutionHandler

// Chain склеивает мидлвари (выполняется при инициализации клиента)
func Chain(base ExecutionHandler, middlewares ...Middleware) ExecutionHandler

```

*Интеграция:* В структуре `clientImpl` метод `Generate` должен просто вызывать собранный `handler(ctx, exec)`.

---

## 6. Structured Output & Validation Loop

Убийца галлюцинаций. Вынесен как высокоуровневая функция над клиентом.

**1. Защита чередования ролей (Role Alternation Guard):**
В структуру `PromptExecution` добавляется метод:

```go
// AppendValidationRetry сохраняет консистентность диалога (User -> Assistant -> User).
func (e *PromptExecution) AppendValidationRetry(badModelOutput string, validationError error) {
    e.AppendMessage(NewAssistantMessage(badModelOutput))
    correctionText := fmt.Sprintf("JSON validation failed: %v. Please fix your output.", validationError)
    e.AppendMessage(NewUserMessage(correctionText))
}

```

**2. Цикл ретраев (Generic Loop):**

```go
func ExecuteWithStructuredOutput[T any](
	ctx context.Context,
	client LLMClient,
	exec *PromptExecution,
	maxRetries int,
) (*T, error) {
    // 1. Цикл от 0 до maxRetries
    // 2. client.Generate(ctx, exec)
    // 3. json.Unmarshal([]byte(resp.Text()), &result)
    // 4. Если успех -> return &result, nil
    // 5. Если ошибка -> exec.AppendValidationRetry(resp.Text(), err) -> continue
    // 6. Если попытки исчерпаны -> вернуть ошибку
}

```

---

## 7. Уровень 1 DX: Хелперы (Convenience Builders)

Для снижения порога входа (чтобы не заставлять писать массивы структур для простых запросов).

**Правила реализации:**

1. Размещаются в отдельном файле `prompty/convenience.go`.
2. Строят `*PromptExecution`, используя ТОЛЬКО публичное API (например, `NewSystemMessage`, `NewUserMessage`).

**Сигнатуры:**

```go
// SimpleChat для базового диалога (System + User)
func SimpleChat(system, user string) *PromptExecution {
	return NewExecution([]Message{
		NewSystemMessage(system),
		NewUserMessage(user),
	})
}

// SimplePrompt для случаев без системных инструкций
func SimplePrompt(user string) *PromptExecution { ... }

```

---

## 8. Критерии приемки (Definition of Done) для библиотеки

1. **Clean Code & Interface:** В пакетах ядра (`prompty` и `prompty/adapter`) полностью отсутствует тип `any` в сигнатурах методов выполнения запросов к LLM.
2. **ISP Compliant:** Разработчик нового адаптера может реализовать только 3 метода `ProviderAdapter` и успешно зарегистрировать его. Стриминг при этом будет прозрачно сэмулирован через Polyfill.
3. **No Yaml Leaks:** Запуск `go list -m all` в корневом модуле `prompty` не показывает зависимости от `gopkg.in/yaml.v3`. (Она допускается только в подмодуле/подпакете).
4. **Validation Test:** Написан Unit-тест для `ExecuteWithStructuredOutput[T]`, где Mock-адаптер возвращает битый JSON на первый запрос и валидный на второй. Тест проверяет, что в `PromptExecution` корректно добавились два сообщения (`Assistant` с плохим JSON и `User` с текстом ошибки).
5. **Iterators Used:** Метод `GenerateStream` возвращает стандартный Go 1.23 `iter.Seq2`. В коде библиотеки для стриминга нет открытых `chan`, требующих ручного закрытия.
~~~~~~~~
