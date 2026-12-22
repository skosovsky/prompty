---
id: 0057
title: "Исправление генератора и консолидация зависимостей"
status: blocked
priority: low
created: 2026-03-17
---

# Исправление генератора и консолидация зависимостей

## Зачем

Согласовать версии генератора и библиотек.

## Что сделать

Проверить зависимости и сборку генератора.

## Критерии готовности

Нет конфликтов версий при сборке потребителя.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/plans/fix_prompty-gen_and_deps_7887468c.plan.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
---
name: Fix prompty-gen and deps
overview: Исправление ошибки "unknown revision parser/yaml/v0.0.0" при добавлении prompty-gen и консолидация версий зависимостей (golangci-lint, goose и др.) до последних.
todos: []
isProject: false
---

# План: исправление prompty-gen и консолидация зависимостей

## Проблема 1: parser/yaml "unknown revision"

**Причина:** `cmd/prompty-gen` и другие модули зависят от `github.com/skosovsky/prompty/parser/yaml` как от отдельного модуля. При fetch из сети (вне workspace) Go пытается разрешить этот подмодуль и падает с `unknown revision parser/yaml/v0.0.0`, т.к. в репозитории нет тегов вида `parser/yaml/v0.x.x`.

**Решение:** Встроить `parser/yaml` в основной модуль `github.com/skosovsky/prompty`. Пакет остаётся по пути `github.com/skosovsky/prompty/parser/yaml`, но перестаёт быть отдельным модулем — его не нужно отдельно резолвить.

### Шаги

1. **Удалить** [parser/yaml/go.mod](parser/yaml/go.mod) и [parser/yaml/go.sum](parser/yaml/go.sum).
2. **Обновить** [go.mod](go.mod):
  - Удалить `require github.com/skosovsky/prompty/parser/yaml v0.0.0`
  - Удалить `replace github.com/skosovsky/prompty/parser/yaml => ./parser/yaml`
  - Добавить `gopkg.in/yaml.v3` в `require` (если ещё нет в прямых зависимостях).
3. **Обновить** [go.work](go.work): убрать `./parser/yaml` из `use`.
4. **Обновить** [cmd/prompty-gen/go.mod](cmd/prompty-gen/go.mod):
  - Удалить `require github.com/skosovsky/prompty/parser/yaml v0.1.0`
  - Удалить `replace github.com/skosovsky/prompty/parser/yaml => ../../parser/yaml`
  - Оставить только `require github.com/skosovsky/prompty` (parser/yaml придёт транзитивно).
5. **Обновить** [remoteregistry/git/go.mod](remoteregistry/git/go.mod):
  - Удалить `require github.com/skosovsky/prompty/parser/yaml v0.0.0`
  - Удалить `replace github.com/skosovsky/prompty/parser/yaml => ../../parser/yaml`.
6. **Обновить go.mod примеров** (basic_chat, funcmap_tools, git_prompts, secure_prompt):
  - Удалить `require` и `replace` для `parser/yaml`.
7. **Обновить** [Makefile](Makefile): убрать `parser/yaml` из `SUBMODULES`.
8. **Проверить:** `go build ./...`, `go build ./cmd/prompty-gen`, `make test`.

---

## Проблема 2: «Зоопарк» версий (golangci-lint, goose, arch-go и т.д.)

**Контекст:** golangci-lint, goose, arch-go, oapi-codegen, gotest.tools в самом prompty не объявлены — их тянет проект, в который добавляют prompty-gen (например, через `tools.go`). Поэтому «зоопарк» относится к потребителю prompty, а не к prompty.

**Рекомендации для проекта-потребителя:**

1. Использовать только актуальные мажорные ветки:
  - `golangci-lint/v2` вместо `golangci-lint`
  - `pressly/goose/v3` вместо `pressly/goose`
  - `arch-go/arch-go/v2` вместо `arch-go/arch-go`
2. В `tools.go` (или аналоге) указывать только нужные инструменты и последние версии, например:

```go
//go:build tools
package tools

import (
    _ "github.com/golangci/golangci-lint/v2/cmd/golangci-lint"
    _ "github.com/pressly/goose/v3/cmd/goose"
)
```

1. Выполнить `go mod tidy` после правок.

**Если tools.go находится в prompty:** добавить/обновить `tools.go` в корне с актуальными версиями и выполнить `go mod tidy`.

---

## Схема изменений (parser/yaml)

```mermaid
flowchart TB
    subgraph before [До]
        A[cmd/prompty-gen] --> B[parser/yaml module]
        A --> C[prompty]
        B --> C
        B --> Y[gopkg.in/yaml.v3]
    end

    subgraph after [После]
        A2[cmd/prompty-gen] --> C2[prompty]
        C2 --> P[parser/yaml package]
        P --> Y2[gopkg.in/yaml.v3]
    end
```



---

## Проверка

- `go build ./...` — успешно
- `go build -o /tmp/prompty-gen ./cmd/prompty-gen` — успешно
- `make test` — успешно
- Вне workspace: `go get github.com/skosovsky/prompty/cmd/prompty-gen@latest` (после публикации) — без ошибки `unknown revision`
~~~~~~~~
