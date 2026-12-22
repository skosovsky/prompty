---
id: 0025
title: "Согласование опциональных полей AST и JSON Schema"
status: blocked
priority: low
created: 2026-05-03
---

# Согласование опциональных полей AST и JSON Schema

## Зачем

Согласовать необязательность полей в генераторе и шаблоне.

## Что сделать

Сверить AST с обязательными полями JSON Schema.

## Критерии готовности

Отсутствующее опциональное поле не вызывает ошибку обязательного ввода.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task25.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
# ТЗ: Устранение рассинхрона опциональных полей (AST vs JSON Schema) в Prompty

## 1. Контекст и суть проблемы
**Симптом:** При вызове сгенерированного рендера (например, `RenderSalesCosmetology`) с `DoctorSite == nil` агент падает с ошибкой: `prompty: required template variable not provided`[cite: 3].
**Причина:**
1. `prompty-gen` считает поле опциональным (согласно `input_schema`) и не добавляет ключ `doctor_site` в карту `vars` при генерации рантайм-кода, если передан `nil`[cite: 3].
2. Ядро библиотеки `prompty` при компиляции шаблона (через `extractVarsFromTree`) находит обращение `{{ .Input.doctor_site }}` в AST-дереве (даже внутри ветки `if`) и заносит этот ключ в жесткий список `requiredFromAST`[cite: 3].
3. На этапе `Format` библиотека видит, что ключа `doctor_site` в `vars` нет, и прерывает работу с `ErrMissingVariable`[cite: 3].

**Цель:** Сделать так, чтобы опциональные поля из схемы могли безопасно использоваться в блоках `{{ if .field }}` без падения рантайма при их отсутствии в полезной нагрузке.

---

## 2. План реализации (Action Items)

### Шаг 1. Фикс кодогенератора `prompty-gen` (Обязательно)
Необходимо научить `prompty-gen` всегда инициализировать ключи в мапе `vars`, даже для опциональных полей. Если поле пришло как `nil` и у него нет `default` в манифесте, генератор должен класть Zero Value соответствующего типа (`""`, `0`, `false`). Это удовлетворит проверку AST в ядре.

**Файл:** `cmd/prompty-gen/gen/types_manifest.go`[cite: 3]
**Место:** Функция `buildVarsBlocks()`.

**Что сделать:**
1. Написать хелпер `zeroValueForTyp(typ string) jen.Code`, который возвращает:
   - `jsonSchemaTypeString` -> `jen.Lit("")`
   - `jsonSchemaTypeInteger`, `jsonSchemaTypeNumber` -> `jen.Lit(0)`
   - `jsonSchemaTypeBoolean` -> `jen.Lit(false)`
   - `jsonSchemaTypeArray` -> `jen.Nil()` или пустой слайс (учесть, что `nil` может не подойти для AST, лучше пустой слайс).
2. В блоке обработки `case isPointerOptional:`[cite: 3] добавить ветку `Else()` для тех случаев, когда нет `defaultLit`:
   ```go
   if hasDefault && defaultLit != nil {
       blk = blk.Else().Block(jen.Id("vars").Index(jen.Lit(propName)).Op("=").Add(defaultLit))
   } else {
       // ДОБАВИТЬ ЭТО:
       blk = blk.Else().Block(jen.Id("vars").Index(jen.Lit(propName)).Op("=").Add(zeroValueForTyp(typ)))
   }
   ```
3. Обновить unit-тесты генератора в `cmd/prompty-gen/gen/generate_test.go`[cite: 3] и `testdata`, чтобы они ожидали генерацию `else` веток с Zero Values.
~~~~~~~~
