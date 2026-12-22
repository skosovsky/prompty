---
id: 0048
title: "Восстановление properties при десериализации"
status: blocked
priority: low
created: 2026-03-18
---

# Восстановление properties при десериализации

## Зачем

Восстановить свойства объекта после чтения.

## Что сделать

Проверить разбор YAML и построение схемы.

## Критерии готовности

Поля не пропадают после десериализации.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task17-2.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Техническое Задание: Устранение потери `properties` при десериализации YAML-схем в генераторе

## Контекст и Root Cause (Истинная причина проблемы)
Несмотря на внедрение `normalizeMap` для исправления проблемы с `map[any]any` в `yaml.v3`, структуры (например, `PromptsInternalRouterInput`) всё ещё генерируются пустыми.

**Причина:** Структурное несовпадение (Silent Drop) на этапе первичного анмаршалинга.
В приватной структуре парсера `fileManifest` поля описаны так:
```go
InputSchema    *prompty.SchemaDefinition `yaml:"input_schema"`
```
Когда `yaml.Unmarshal` читает блок `input_schema` из файла `router.yaml`, он видит ключи `type: object` и `properties: {...}`. Однако в структуре `prompty.SchemaDefinition` **нет** полей `Type` и `Properties` (там есть только `Name`, `Description` и `Schema`). В результате парсер Go **молча отбрасывает** эти ключи. В поле `Schema` ничего не попадает, и до этапа кодогенерации доходит абсолютно пустая схема.

---

## Требования к реализации (Action Items)

**Целевой файл:** `prompty/parser/yaml/yaml.go`

Необходимо изменить логику чтения манифеста: сначала мы читаем схемы как абсолютно "сырые" словари (`map[string]any`), чтобы сохранить все ключи (`type`, `properties`, `required`), затем нормализуем их, и только после этого вручную упаковываем в DTO `SchemaDefinition`.

### 1. Изменение DTO `fileManifest`
Изменить типы полей `InputSchema` и `ResponseFormat` с указателей на структуру на сырые мапы.
```go
type fileManifest struct {
	// ...
	// ИЗМЕНЕНО: Читаем как сырые словари, чтобы не потерять ключи
	InputSchema    map[string]any            `yaml:"input_schema"`
	Tools          []prompty.ToolDefinition  `yaml:"tools"`
	ResponseFormat map[string]any            `yaml:"response_format"`
	Messages       []rawMessage              `yaml:"messages"`
}
```

### 2. Изменение логики маппинга в `Unmarshal`
Обновить функцию `Unmarshal`, добавив ручную упаковку нормализованных мап в структуру `prompty.SchemaDefinition`.

**Эталонный код для замены (полный метод):**
```go
func (p *Parser) Unmarshal(in []byte, out any) error {
	var fm fileManifest
	if err := yaml.Unmarshal(in, &fm); err != nil {
		return fmt.Errorf("%w: %w", prompty.ErrInvalidManifest, err)
	}

	// 1. Нормализация ключей (Фикс проблемы yaml.v3 map[any]any)
	fm.ModelConfig = normalizeMap(fm.ModelConfig)
	fm.Metadata = normalizeMap(fm.Metadata)
	fm.InputSchema = normalizeMap(fm.InputSchema)
	fm.ResponseFormat = normalizeMap(fm.ResponseFormat)

	raw, ok := out.(*manifest.RawManifest)
	if !ok {
		return fmt.Errorf("%w: out must be *manifest.RawManifest", prompty.ErrInvalidManifest)
	}
	raw.ID = fm.ID
	raw.Version = fm.Version
	raw.Description = fm.Description
	raw.ModelConfig = fm.ModelConfig
	raw.Metadata = fm.Metadata

	// 2. Оборачиваем сырые словари в SchemaDefinition (Фикс потери properties)
	if fm.InputSchema != nil {
		raw.InputSchema = &prompty.SchemaDefinition{
			Schema: fm.InputSchema,
		}
	}
	if fm.ResponseFormat != nil {
		raw.ResponseFormat = &prompty.SchemaDefinition{
			Schema: fm.ResponseFormat,
		}
	}

	raw.Tools = fm.Tools
	for i := range raw.Tools {
		raw.Tools[i].Parameters = normalizeMap(raw.Tools[i].Parameters)
	}

	raw.Messages = make([]manifest.RawMessage, len(fm.Messages))
	for i := range fm.Messages {
		m := &fm.Messages[i]
		raw.Messages[i] = manifest.RawMessage{
			Role:     m.Role,
			Optional: m.Optional,
			Cache:    m.Cache,
			Metadata: normalizeMap(m.Metadata),
		}
		raw.Messages[i].Content = make([]manifest.RawContentPart, len(m.Content))
		for j := range m.Content {
			c := &m.Content[j]
			raw.Messages[i].Content[j] = manifest.RawContentPart{
				Type: c.Type,
				Text: c.Text,
				URL:  c.URL,
			}
		}
	}
	return nil
}
```

*(Функции `normalizeMap` и `normalizeValue` остаются без изменений, как были написаны в предыдущем ТЗ).*

---

## Критерии приемки (Definition of Done)

1. **Модификация парсера:** Файл `prompty/parser/yaml/yaml.go` обновлен согласно эталонному коду.
2. **Обязательная пересборка:** Выполнена команда `go install .` (или `go build`) в директории `prompty/cmd/prompty-gen`, чтобы CLI-утилита генератора перекомпилировалась с новым парсером.
3. **Генерация:** Выполнена команда `make generate` в проекте `kosmify-prompts`.
4. **Валидация результата:** * В сгенерированном файле `gen/router_gen.go` структура `PromptsInternalRouterInput` **содержит типизированные поля** (`CurrentDoctorTime`, `Timezone`, `ChatHistory`), а не является пустой `struct{}`.
   * Код успешно компилируется, и рантайм `prompty` корректно подхватывает схемы при запуске.
~~~~~~~~
