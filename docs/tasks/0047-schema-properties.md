---
id: 0047
title: "Потеря properties при преобразовании схемы"
status: blocked
priority: low
created: 2026-03-18
---

# Потеря properties при преобразовании схемы

## Зачем

Сохранить поля объектов в схеме.

## Что сделать

Проверить конвертацию properties.

## Критерии готовности

Имена и вложенные свойства переживают преобразование.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task17-1.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# Техническое Задание: Исправление потери свойств (properties) при генерации структур из YAML-манифестов

## Контекст и суть проблемы
В текущей реализации генератора `prompty-gen` структуры для `Input` и `Output` генерируются пустыми (например, `PromptsInternalRouterInput{}`), даже если в YAML-манифесте детально описан блок `input_schema.properties`.

**Причина (Root Cause):** Стандартное поведение библиотеки `gopkg.in/yaml.v3` заключается в том, что вложенные словари (без явно заданной структуры) парсятся в тип `map[any]any`.
В файле `prompty/cmd/prompty-gen/gen/schema.go` код ожидает строгий тип `map[string]any`:
```go
props, _ := spec.InputSchema.Schema["properties"].(map[string]any)
```
Из-за несовпадения типов (`map[any]any` != `map[string]any`) type assertion silently fails (возвращает `false` и `nil`), и генератор считает, что свойств у объекта нет.

---

## Требования к реализации (Action Items)

**Целевой файл:** `prompty/parser/yaml/yaml.go`

Необходимо внедрить слой нормализации (Normalization Layer) на этапе чтения YAML-файла, чтобы ядро `prompty` и кодогенератор всегда работали со строго типизированными ключами (`map[string]any`).

### 1. Добавление функций-хелперов нормализации
Добавить в конец файла `prompty/parser/yaml/yaml.go` две приватные функции для рекурсивного обхода и конвертации типов:

```go
// normalizeMap рекурсивно конвертирует map[any]any во вложенных структурах в map[string]any
func normalizeMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	res := make(map[string]any, len(m))
	for k, v := range m {
		res[k] = normalizeValue(v)
	}
	return res
}

func normalizeValue(v any) any {
	switch x := v.(type) {
	case map[any]any:
		m := make(map[string]any, len(x))
		for k, val := range x {
			if strKey, ok := k.(string); ok {
				m[strKey] = normalizeValue(val)
			}
		}
		return m
	case map[string]any:
		return normalizeMap(x)
	case []any:
		arr := make([]any, len(x))
		for i, val := range x {
			arr[i] = normalizeValue(val)
		}
		return arr
	default:
		return v
	}
}
```

### 2. Применение нормализации в методе `Unmarshal`
В функции `func (p *Parser) Unmarshal(in []byte, out any) error` сразу после успешного `yaml.Unmarshal(in, &fm)` необходимо пропустить все динамические поля (`map[string]any`) через `normalizeMap`.

Добавить следующий блок кода перед сборкой финального `raw.Messages`:
```go
	// Нормализация ключей для динамических блоков (фикс для yaml.v3 map[any]any)
	fm.ModelConfig = normalizeMap(fm.ModelConfig)
	fm.Metadata = normalizeMap(fm.Metadata)
	if fm.InputSchema != nil {
		fm.InputSchema.Schema = normalizeMap(fm.InputSchema.Schema)
	}
	if fm.ResponseFormat != nil {
		fm.ResponseFormat.Schema = normalizeMap(fm.ResponseFormat.Schema)
	}
    // Если в Tools тоже используются map[string]any для Parameters, их тоже нужно нормализовать
    for i := range fm.Tools {
        fm.Tools[i].Parameters = normalizeMap(fm.Tools[i].Parameters)
    }
```

### 3. Очистка генератора (Опционально, но рекомендуется)
Убедиться, что мы не пытаемся лечить симптомы в `prompty-gen`. Код в `schema.go` должен остаться без изменений, так как ожидание `map[string]any` — это правильный Contract-First подход. Источник данных должен предоставлять корректные типы.

---

## Критерии приемки (Definition of Done)

1. **Компиляция ядра:** Код ядра `prompty` успешно компилируется с новыми функциями.
2. **Интеграционный тест генератора:** * Пересобрать генератор: `go install ./cmd/prompty-gen`
   * Запустить `make generate` в репозитории `kosmify-prompts`.
   * **Ожидаемый результат:** В файле `router_gen.go` структура `PromptsInternalRouterInput` должна содержать поля `CurrentDoctorTime`, `Timezone` и `ChatHistory` с соответствующими типами и тегами, а не быть пустой.
3. **Безопасность типов:** Другие парсеры (например, `manifest.NewJSONParser()`) не затронуты, так как стандартный `encoding/json` в Go из коробки парсит объекты в `map[string]any`. Проблема локализована исключительно в YAML-адаптере.
~~~~~~~~
