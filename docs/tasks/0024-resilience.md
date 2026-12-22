---
id: 0024
title: "Разделение исполнения и политики повторов"
status: blocked
priority: low
created: 2026-04-02
---

# Разделение исполнения и политики повторов

## Зачем

Оставить выбор политики повторов приложению.

## Что сделать

Проверить границы повторных вызовов.

## Критерии готовности

Библиотека не повторяет запрос по собственной инициативе.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task24.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: Архитектурный рефакторинг `prompty` (Zero-Resiliency)

## 1. Цели и Архитектурные Границы
**Проблема:** В текущем виде пакет `prompty` берет на себя несвойственные ему задачи управления сетью (ретраи, обработка ошибок LLM в цикле), что нарушает принцип единой ответственности и дублирует функционал `routery`. В адаптерах могут быть скрыты хардкод-таймауты.
**Решение:** Полный переход на парадигму **Zero-Resiliency**.

**Строгие границы слоев (Boundaries):**
* `prompty` (Домен): Рендеринг шаблонов, парсинг JSON-вывода, типизация ошибок (`ValidationError`, `ToolCallError`), подготовка мутаций (Self-Correction). **Не знает** про таймауты, попытки и стратегии отката.
* `routery` (Инфраструктура): Управляет временем (Timeout), количеством попыток (Retry), маршрутизацией при падениях (Fallback) и прерыванием цепи (Circuit Breaker).
* **Связующий контракт (Универсальность):** Пакеты общаются только через универсальную сигнатуру `func(ctx context.Context) (T, error)`. `prompty` ничего не импортирует из `routery`.

---

## 2. Объем работ (Scope)

### Этап 1: Clean Break (Удаление внутреннего контроля потока)
Необходимо полностью вырезать встроенные механизмы повторных попыток.
1.  **Удалить файлы:** `prompty/retry.go` и `prompty/retry_test.go`.
2.  Удалить любые упоминания ретраев из документации и тестов ядра `prompty`.

### Этап 2: Универсальный Stateful Executor (Self-Correction Loop)
Вместо внутреннего цикла `for`, `prompty` должен предоставлять генератор замыканий (closure factory). Это позволит внешнему оркестратору (`routery` или любому другому) управлять перезапусками, в то время как `prompty` будет умным образом мутировать состояние между попытками.

1.  **Создать файл `prompty/executor.go`** (или добавить в `structured_output.go`):
2.  **Реализовать функцию `NewStructuredExecutor`** (или `StructuredExecutor`):
    ```go
    // Сигнатура не зависит от routery, но идеально ложится в routery.Executor[T]
    func NewStructuredExecutor[T any](
        invoker Invoker,
        exec *PromptExecution,
    ) func(context.Context) (*T, error) {

        workExec := clonePromptExecution(exec) // Замыкаем состояние

        return func(ctx context.Context) (*T, error) {
            result, err := ExecuteWithStructuredOutput[T](ctx, invoker, workExec)
            if err != nil {
                // Мутируем состояние для следующей попытки (Self-Correction)
                var valErr *ValidationError
                if errors.As(err, &valErr) {
                    workExec = appendRetryAssistantMessage(workExec, valErr.RawAssistantMessage)
                    workExec = workExec.AddMessage(NewUserMessage(valErr.FeedbackPrompt))
                }

                var toolErr *ToolCallError
                if errors.As(err, &toolErr) {
                    workExec = appendRetryAssistantMessage(workExec, toolErr.RawAssistantMessage)
                    workExec = workExec.AddMessage(newToolMessageWithContent(toolErr.ToolResults))
                }
                return nil, err // Отдаем оригинальную ошибку наружу
            }
            return result, nil
        }
    }
    ```

### Этап 3: Зачистка адаптеров от "умной" сети (Zero-Resiliency Adapters)
Адаптеры (`openai`, `anthropic`, `gemini`, `ollama`) должны стать "глупыми" транспортными прослойками.

1.  **Аудит HTTP клиентов:** Проверить файлы `prompty/adapter/*/*.go`.
2.  **Удалить таймауты:** Вырезать любые конфигурации вида `client.Timeout = 30 * time.Second` или локальные `context.WithTimeout` внутри адаптеров. Адаптер должен прерывать запрос **только** если отменен переданный ему `ctx`.
3.  **Внедрение зависимостей (Dependency Injection):** Убедиться, что каждый конструктор адаптера принимает кастомный HTTP клиент через опции (например, `WithHTTPClient(c *http.Client)`). По умолчанию использовать `http.DefaultClient` (без форсированных таймаутов).

### Этап 4: Обновление контрактов и документации (The Go Way)
1.  Отрефакторить `README.md` и примеры в папке `prompty/examples/*`.
2.  Показать новый "золотой стандарт" оркестрации:
    ```go
    // 1. Создаем стейтфул-экзекутор (Prompty)
    llmExec := prompty.NewStructuredExecutor[MyStruct](invoker, exec)

    // 2. Оборачиваем в политики отказоустойчивости (Routery)
    safeExec := routery.Timeout(
        routery.Retry(
            llmExec,
            routery.WithMaxAttempts(3),
            routery.RetryIf(func(err error) bool {
                // Ретрай при сетевых проблемах ИЛИ ошибках валидации (Self-Correction)
                var valErr *prompty.ValidationError
                return isTransientNetworkError(err) || errors.As(err, &valErr)
            }),
        ),
        45 * time.Second, // Общий бюджет времени на все попытки
    )

    // 3. Выполняем
    res, err := safeExec(ctx)
    ```

---

## 3. Критерии приемки (Definition of Done)

* [ ] `make test` в пакете `prompty` проходит успешно (все тесты, завязанные на старый `retry.go`, переписаны на проверку замыкания `NewStructuredExecutor`).
* [ ] Поиск по коду `prompty` (исключая `examples`) не находит пакетов `routery` (полная изоляция слоев).
* [ ] В адаптерах (`prompty/adapter/`) нет импорта пакета `time` для установки дедлайнов.
* [ ] Поддержка Self-Correction для LLM (добавление сообщений с ошибками в контекст) сохранена, но вынесена в замыкание (stateful closure).
~~~~~~~~
