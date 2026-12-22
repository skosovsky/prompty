---
id: 0003
title: "Открытые роли сообщений и границы адаптера"
status: blocked
priority: low
created: 2026-03-01
---

# Открытые роли сообщений и границы адаптера

## Зачем

Поддерживать роли, добавленные провайдером.

## Что сделать

Отделить модель ролей от конкретной реализации адаптера.

## Критерии готовности

Допустимые роли передаются без подмены.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task3.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
[TZ] Prompty v2.1: Open-ended Roles & Pure Adapters
🎯 Мотивация и цели
Open-ended Roles (Future-proof): Провайдеры постоянно меняют названия системных ролей (system, developer, model, assistant). Шаблонизатор и парсер манифестов не должны ломаться от появления новых ролей. Ядро становится "глупым", а вся валидация переносится в Адаптеры (Gatekeepers).

Pure Adapters (Separation of Concerns): Адаптеры (Translate) должны быть строго синхронными функциями маппинга DTO. Любые HTTP-запросы (скачивание картинок) внутри Translate — это антипаттерн, приводящий к скрытым таймаутам и дублированию сетевых вызовов. Выносим резолв медиа на уровень ядра PromptExecution.

🛠 Этап 1: Открытые роли в Ядре и Манифесте
1.1. Отмена жесткой валидации в Манифесте

Файл: manifest/manifest.go (функция buildTemplate или метод валидации)

Действие:

Полностью удалить карту validRoles и проверку if !validRoles[string(msg.Role)].

Теперь парсер должен успешно "съедать" любую строку в поле role (например, role: tool, role: thought, role: custom_human) и просто прокидывать её в MessageTemplate.Role.

1.2. Багфикс вставки истории (Anchors)

Файл: template.go (метод spliceHistory)

Действие:

Изменить логику поиска места для вставки диалога. История должна вставляться после всех системных "якорей".

Go
// Пропускаем все системные сообщения
for i, m := range rendered {
    if string(m.Role) != string(RoleSystem) && string(m.Role) != string(RoleDeveloper) {
        insertAt = i
        break
    }
    insertAt = i + 1
}
1.3. Расширение констант (Опционально для DRY)

Файл: prompty.go

Действие: Добавить константу RoleTool Role = "tool" (просто для удобства использования в коде адаптеров, хотя парсер теперь примет "tool" и без неё).

🛠 Этап 2: Адаптеры как Gatekeepers (Строгая валидация ролей)
Поскольку Манифест теперь пропускает любой мусор, Адаптеры обязаны взять на себя роль стражников.

Файлы: adapter/openai/openai.go, adapter/gemini/gemini.go, adapter/anthropic/anthropic.go, adapter/ollama/ollama.go.

Действие:
В методах TranslateTyped переписать маппинг ролей на строгий switch:

Go
for _, msg := range exec.Messages {
    switch msg.Role {
    case prompty.RoleUser:
        // map to user
    case prompty.RoleAssistant:
        // map to assistant (or model for Gemini)
    case prompty.RoleSystem, prompty.RoleDeveloper:
        // map to system instruction
    case prompty.RoleTool:
        // map to tool/function role
    default:
        // FAIL FAST: Возвращаем ошибку, если адаптер не знает, как перевести эту роль
        return nil, fmt.Errorf("openai adapter: unsupported role %q", msg.Role)
    }
}
🛠 Этап 3: Вынос Media Fetching (Pure Adapters)
3.1. Метод ResolveMedia в Ядре

Файл: prompty.go (или payload.go, там где структура PromptExecution)

Действие:
Добавить новый метод, который ищет неразрешенные URL и скачивает их:

Go
// ResolveMedia downloads content for all MediaParts that have a URL but no Data.
func (e *PromptExecution) ResolveMedia(ctx context.Context) error {
    for i, msg := range e.Messages {
        for j, part := range msg.Content {
            if mp, ok := part.(MediaPart); ok {
                if mp.URL != "" && len(mp.Data) == 0 {
                    data, mime, err := mediafetch.Fetch(ctx, mp.URL)
                    if err != nil {
                        return fmt.Errorf("failed to fetch media at %s: %w", mp.URL, err)
                    }
                    mp.Data = data
                    mp.MimeType = mime
                    // Обновляем структуру по значению, т.к. part это копия
                    e.Messages[i].Content[j] = mp
                }
            }
        }
    }
    return nil
}
3.2. Очистка Адаптеров (Anthropic, Ollama)

Файлы: adapter/anthropic/anthropic.go, adapter/ollama/ollama.go

Действия:

Удалить все импорты и вызовы mediafetch.Fetch из адаптеров.

Добавить в adapter/errors.go новую ошибку: ErrMediaNotResolved = errors.New("media URL provided but data is empty, call ResolveMedia first").

В TranslateTyped, при обработке MediaPart:

Если адаптер требует сырые байты (Anthropic, Ollama), и len(mp.Data) == 0 (но есть URL), возвращать ErrMediaNotResolved.

Если адаптер поддерживает URL "из коробки" (OpenAI, Gemini), просто передавать URL провайдеру (как было раньше).

✅ Definition of Done (Критерии приемки)
Роли: Манифест с role: custom_alien успешно парсится (не возвращает ошибку на этапе buildTemplate).

Gatekeeping: Вызов adapter.Translate с role: custom_alien возвращает явную ошибку маппинга от конкретного адаптера (например, unsupported role).

История: При использовании role: developer история диалога (spliceHistory) вставляется строго после него, а не перед ним.

Синхронные адаптеры: В коде пакета adapter/... нет ни одного вызова mediafetch или http.Get.

Media Fail-Fast: Попытка передать MediaPart с URL (и без Data) в anthropic.Translate мгновенно возвращает ErrMediaNotResolved.

Тесты: Написан unit-тест для PromptExecution.ResolveMedia с моковым локальным URL-сервером, проверяющий, что байты и MIME-тип успешно заполняются.
~~~~~~~~
