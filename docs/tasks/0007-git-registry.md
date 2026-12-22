---
id: 0007
title: "Обновление Git-реестра"
status: blocked
priority: low
created: 2026-03-01
---

# Обновление Git-реестра

## Зачем

Управлять расположением и обновлением копии репозитория.

## Что сделать

Настроить Git-реестр и проверить повторное чтение.

## Критерии готовности

Выбор каталога и обновление покрыты локальным примером.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/docs/task7.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
План доработки пакета remoteregistry/git

1. Добавление опции WithCloneDir

Позволит нам контролировать, куда клонируется репозиторий (например, чтобы кэш переживал рестарты пода, или для дебага).

В prompty/remoteregistry/git/option.go:

Go
func WithCloneDir(dir string) Option {
    return func(g *Fetcher) {
        g.cloneDir = dir
    }
}
В prompty/remoteregistry/git/git.go:
В методе ensureClone вместо безусловного os.MkdirTemp мы проверяем: если g.cloneDir задан, используем его (и не удаляем при Close).

2. Реализация интерфейса Lister

Это позволит админке Kosmify просто вызывать registry.List(ctx), не зная ничего про внутреннее устройство Git и скрытые папки.

ID шаблона — относительный путь от baseDir **без расширения** (.yaml/.yml), с прямыми слэшами (filepath.ToSlash) для кроссплатформенности.

В prompty/remoteregistry/git/git.go:
Добавляем метод ListIDs:

Go
func (g *Fetcher) ListIDs(ctx context.Context) ([]string, error) {
    g.mu.Lock()
    defer g.mu.Unlock()
    if err := g.ensureClone(ctx); err != nil {
        return nil, err
    }

    var ids []string
    baseDir := filepath.Clean(filepath.Join(g.localDir, g.dir))
    err := filepath.Walk(baseDir, func(path string, info os.FileInfo, err error) error {
        if err != nil || info.IsDir() { return nil }
        if strings.HasSuffix(info.Name(), ".yaml") || strings.HasSuffix(info.Name(), ".yml") {
            rel, _ := filepath.Rel(baseDir, path)
            id := filepath.ToSlash(rel)
            id = strings.TrimSuffix(strings.TrimSuffix(id, ".yaml"), ".yml")
            ids = append(ids, id)
        }
        return nil
    })
    // дедупликация по id, сортировка slices.Sort(ids)
    return ids, err
}
3. Реализация интерфейса Statter

Это закроет наше требование по Observability (наблюдаемости).

В prompty/remoteregistry/git/git.go:
Добавляем метод Stat:

Go
func (g *Fetcher) Stat(ctx context.Context, id string) (prompty.TemplateInfo, error) {
    g.mu.Lock()
    defer g.mu.Unlock()
    if err := g.ensureClone(ctx); err != nil {
        return prompty.TemplateInfo{}, err
    }

    // 1. Проверяем наличие файла (как сейчас в Fetch)
    // 2. Используем библиотеку go-git (g.repo.Log) чтобы получить последний коммит для этого файла
    // 3. Возвращаем TemplateInfo с хэшем коммита
    return prompty.TemplateInfo{
        ID:        id,
        Version:   commitHash, // например "a1b2c3d"
        UpdatedAt: commitTime,
    }, nil
}
~~~~~~~~
