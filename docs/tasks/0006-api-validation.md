---
id: 0006
title: "Валидация запросов и уточнение API"
status: blocked
priority: low
created: 2026-03-01
---

# Валидация запросов и уточнение API

## Зачем

Сделать каталог доступным для инспекции.

## Что сделать

Уточнить API и валидацию данных.

## Критерии готовности

Каталог можно исследовать через публичные интерфейсы.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task6.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
[TZ] Task 6: Prompty v2.0 API Refinement (Enterprise Ready)
🎯 Мотивация и цели
Сделать ядро prompty готовым к сложным Enterprise-сценариям:

Дать возможность админкам интроспектировать реестры промптов без хаков.

Защитить продакшен от опечаток аналитиков в YAML (Strict Template Validation).

Обеспечить Observability (наблюдаемость) для точного трейсинга версий промптов.

Упростить код разработчикам, пишущим циклы агентов (Fluent API).

Ограничения: Строго Zero-Dependency (только стандартная библиотека Go), полная LLM-агностичность.

🛠 Этап 1. Расширение интерфейса Registry (Introspection)
Файл: prompty.go (или registry.go в корне/пакетах)

Ввести новую структуру для метаданных шаблона:

Go
type TemplateInfo struct {
    ID        string
    Version   string    // Хэш коммита, версия сборки или timestamp
    UpdatedAt time.Time // Время последнего изменения
}
Обновить интерфейс Registry (с добавлением context.Context ко всем методам для правильного I/O):

Go
type Registry interface {
    GetTemplate(ctx context.Context, id string) (*ChatPromptTemplate, error)

    // Возвращает список всех доступных ID (slugs) в реестре
    List(ctx context.Context) ([]string, error)

    // Возвращает метаданные шаблона без парсинга его содержимого
    Stat(ctx context.Context, id string) (TemplateInfo, error)
}
Реализация в адаптерах:

embedregistry: Метод List обходит файлы через fs.WalkDir. Stat может возвращать фиксированную версию (например, переданную при инициализации реестра) или хэш файла.

fileregistry: List использует filepath.Walk. Stat использует os.Stat для получения ModTime.

remoteregistry/git: List обходит локальную директорию клона. Stat выполняет вызов git log -1 --format="%H|%cI" -- <file> для получения хэша коммита и времени.

🛠 Этап 2. Strict Template Validation & Dry-Run
Файл: template.go

Строгий парсинг: В методе NewChatPromptTemplate (там, где создаются объекты template.Template) принудительно добавить опцию:

Go
// Ранее: t.New(name).Parse(content)
// Теперь:
t.New(name).Option("missingkey=error").Parse(content)
Метод валидации: Добавить метод для проверки переданных переменных:

Go
import "io"

// ValidateVariables выполняет "сухой прогон" (Dry Run) рендеринга.
// Если в шаблоне есть переменные, которых нет в data, он вернет ошибку.
func (c *ChatPromptTemplate) ValidateVariables(data map[string]any) error {
    for _, msg := range c.messages { // Итерация по скомпилированным шаблонам сообщений
        if err := msg.tpl.Execute(io.Discard, data); err != nil {
            return fmt.Errorf("template execution error in role %s: %w", msg.role, err)
        }
    }
    return nil
}
(Прим.: в FormatStruct эта защита сработает автоматически благодаря missingkey=error, но отдельный метод позволяет админке проверить промпт без генерации PromptExecution).

🛠 Этап 3. Версионирование для Observability
Файл: prompty.go, template.go

Версия хранится в **Metadata**, без дублирования полей в корне структур:

- `ChatPromptTemplate.Metadata.Version` — версия шаблона (опционально; заполняется реестром из Stat).
- `PromptExecution.Metadata.Version` — копируется из шаблона при вызове FormatStruct для логов и трейсинга.

Обновить template.go -> FormatStruct(): сигнатура `FormatStruct(ctx context.Context, payload any) (*PromptExecution, error)`. При сборке exec копировать `c.Metadata` в `exec.Metadata` (включая Version).

Связка с реестрами:
Методы GetTemplate во всех реестрах получают версию (вызывая под капотом Stat) и записывают её в `tpl.Metadata.Version` перед возвратом; при пустой версии в манифесте подставляется значение из Stat (например, ModTime для fileregistry, хэш коммита для git).

🛠 Этап 4. Fluent API для управления историей
Файл: prompty.go (или файл со структурой PromptExecution)
Сделать работу со слайсом Messages удобной и безопасной от гонок: **без изменения исходных массивов** — перед append выполняется клонирование (slices.Clone), чтобы вызывающий код и другие горутины не пострадали от мутации.

Go
// WithHistory добавляет массив сообщений (например, из БД или Contexty). Клонирует e.Messages перед append.
func (e *PromptExecution) WithHistory(history []ChatMessage) *PromptExecution {
    e.Messages = append(slices.Clone(e.Messages), history...)
    return e
}

// AddMessage добавляет одно сообщение. Клонирует e.Messages перед append.
func (e *PromptExecution) AddMessage(msg ChatMessage) *PromptExecution {
    e.Messages = append(slices.Clone(e.Messages), msg)
    return e
}
Пример использования в агенте Kosmify (сигнатура FormatStruct — ctx и payload):

Go
exec, _ := tmpl.FormatStruct(ctx, data)
exec.WithHistory(contextyMessages).AddMessage(toolResult)
🛠 Этап 5. Синхронизация манифеста (Cleanup)
Учитывая, что мы ранее договорились выпилить CacheControl и оставить только Metadata (Task 5), убедитесь, что в рамках этого мажорного релиза:

prompty.ChatMessage имеет только Role, Content и Metadata.

Интерфейс ContentPart и его реализации (TextPart, MediaPart, ToolCallPart, ToolResultPart) очищены от легаси-полей.

✅ Definition of Done (Критерии приемки)
Интроспекция: Метод registry.List() успешно возвращает список .yaml файлов для fileregistry, embedregistry и git.Registry.

Безопасность типов: Если попытаться отрендерить шаблон с отсутствующей переменной (missingkey), ValidateVariables и FormatStruct возвращают явную ошибку, а не паникуют и не подставляют <no value>.

Observability: Успешно отрендеренный PromptExecution содержит Version в Metadata (exec.Metadata.Version), соответствующую хэшу коммита (для Git) или времени файла (для локальной ФС).

Fluent API: Тесты демонстрируют цепочку вызовов exec.WithHistory(...).AddMessage(...) без изменения исходных массивов.

Библиотека по-прежнему не имеет внешних зависимостей (go list -m all показывает только стандартную библиотеку и тестовые фреймворки).
~~~~~~~~
