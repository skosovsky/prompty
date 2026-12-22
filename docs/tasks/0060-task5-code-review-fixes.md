---
id: 0060
title: "Ревью задачи 5 и исправления"
status: blocked
priority: low
created: 2026-03-01
---

# Ревью задачи 5 и исправления

## Зачем

Закрыть замечания к задаче 5.

## Что сделать

Сопоставить замечания с исправлениями.

## Критерии готовности

Для каждого подтверждённого дефекта указан тест.

Подробные требования и примеры — в [исходной постановке](#источник).

## Заметки

Нет однозначной привязки к реализации. Перед возобновлением сверить исходные требования с текущими контрактами и историей Git.

Прежний путь `.cursor/plans/task5_code_review_fixes_36860888.plan.md`. Дата и приоритет следуют [правилам миграции](../history/README.md).

## Источник

Архивная постановка. Команды и ссылки относятся к прежней версии.

~~~~~~~~text
---
name: Task5 code review fixes
overview: "Код-ревью по task5.md: реализация этапов 1–3 и DoD в целом выполнена. План фиксирует расхождения нейминга/документации с кодом, один пропуск тестов (embedregistry partials), явное документирование отложенной поддержки cache_control в DTO Anthropic и мелкие правки в task5."
todos: []
isProject: false
---

# Код-ревью Task 5 и план исправлений

## Соответствие DoD и коду


| Критерий                                         | Статус                                                                                                                                                                                                                                                                                                                                                                            |
| ------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| YAML парсит `cache: true` и `metadata`           | Выполнено: [manifest/manifest.go](manifest/manifest.go) `buildTemplate` выставляет `CacheControl: "ephemeral"` при `msg.Cache`, копирует `msg.Metadata`; тест [TestParseBytes_CacheTrueAndMetadata](manifest/manifest_test.go)                                                                                                                                                    |
| Домен: Message содержит CacheControl и Metadata  | Выполнено: в коде тип — **ChatMessage** ([prompty.go](prompty.go)), не Message; поля есть                                                                                                                                                                                                                                                                                         |
| Anthropic: cache: true → cache_control в DTO     | Частично: значение передаётся в хелперы ([anthropic.go](adapter/anthropic/anthropic.go) `systemTextBlock`, `textBlockWithCacheControl`), но в DTO не выставляется из‑за TODO до поддержки в anthropic-sdk-go; тест [TestTranslate_CacheControlOnMessage](adapter/anthropic/anthropic_test.go) проверяет успешный Translate и наличие system-блока, но не поле cache_control в DTO |
| DRY Templates: реестры + `{{ template "name" }}` | Выполнено: fileregistry [WithPartials](fileregistry/registry.go), embedregistry [WithPartials](embedregistry/registry.go) + ParseFSWithOptions; [TestFileRegistry_GetTemplate_WithPartials](fileregistry/registry_test.go) и [TestNewChatPromptTemplate_WithPartialsGlob](fileregistry/chat_template_test.go) проверяют подстановку                                               |
| Чистота ядра (zero deps)                         | Выполнено: в `prompty`, `template`, `payload` нет импортов mediafetch или net/http                                                                                                                                                                                                                                                                                                |


---

## 1. Нейминг и консистентность с кодом

- **task5.md везде использует "Message"**, тогда как в коде публичный тип — **ChatMessage** ([prompty.go](prompty.go)). DoD (строка 105): «prompty.Message содержит CacheControl и Metadata» — по факту это `ChatMessage`.
- **Рекомендация:** в [.cursor/docs/task5.md](.cursor/docs/task5.md) заменить упоминания «Message» (в контексте доменной модели и DoD) на **ChatMessage**, либо добавить одну сноску: «В коде используется тип ChatMessage».

---

## 2. Контракт metadata: пример YAML в task5

- В **этапе 1** (пример YAML, строка 49) указано `metadata: gemini_search: true`.
- В **этапе 2** и в коде контракт — **gemini_search_grounding: true** ([adapter/gemini/gemini.go](adapter/gemini/gemini.go), [manifest_test.go](manifest/manifest_test.go)).
- **Рекомендация:** в примере в task5 заменить на `gemini_search_grounding: true`, чтобы не вводить в заблуждение.

---

## 3. DoD Anthropic vs реализация (cache_control в DTO)

- **DoD (строка 107):** «флаг cache: true из YAML корректно транслируется в cache_control: {type: "ephemeral"} в DTO Anthropic».
- **Факт:** в адаптере Anthropic значение `CacheControl` передаётся в хелперы, но в сами блоки DTO не записывается (комментарии TODO в [anthropic.go](adapter/anthropic/anthropic.go) — до появления поддержки в SDK).
- **Рекомендация:** в task5 в разделе DoD явно сформулировать исключение, например: «Anthropic: значение cache: true из YAML доводится до адаптера (ChatMessage.CacheControl) и передаётся в хелперы; запись в DTO (cache_control на блоках) отложена до появления поддержки в anthropic-sdk-go. Тест проверяет успешный Translate с сообщением с CacheControl и наличие system-блока.»

---

## 4. Тесты: пропуск для embedregistry partials

- **fileregistry:** есть [TestFileRegistry_GetTemplate_WithPartials](fileregistry/registry_test.go) — проверка `WithPartials("partials/*.tmpl")` и подстановки `{{ template "safety" }}`.
- **embedregistry:** опция [WithPartials](embedregistry/registry.go) и [ParseFSWithOptions](manifest/manifest.go) с партиалами реализованы, но **теста на партиалы в embedregistry нет**.
- **Рекомендация:** добавить тест по аналогии с fileregistry (embed FS с манифестом и partials, вызов GetTemplate с WithPartials, проверка, что в срендеренном сообщении есть текст из партиала).

---

## 5. Ошибки в коде

- Явных логических ошибок в просмотренном коде не найдено: передача CacheControl/Metadata в домене, манифест, адаптеры и реестры согласованы.
- Стоит убедиться, что при отсутствии `msg.Metadata` в манифесте не происходит паники: в [template.go](template.go) используется `maps.Clone(pm.metadata)` — если `pm.metadata` nil, Clone возвращает nil — ок.

---

## 6. План правок (краткий)

1. **task5.md**
  - Привести нейминг к **ChatMessage** (или добавить сноску).
  - В примере YAML (этап 1): `gemini_search: true` → `gemini_search_grounding: true`.
  - В DoD уточнить формулировку по Anthropic (cache_control в DTO отложен до SDK; тест проверяет проход значения и Translate).
2. **embedregistry**
  - Добавить тест для партиалов (например, `TestEmbedRegistry_GetTemplate_WithPartials`): embed с манифестом и партиалом, WithPartials, проверка текста из `{{ template "safety" }}` в результате FormatStruct.
3. **По желанию**
  - В [adapter/anthropic/anthropic_test.go](adapter/anthropic/anthropic_test.go) в комментарии к `TestTranslate_CacheControlOnMessage` указать, что проверка cache_control в DTO будет добавлена при появлении поддержки в SDK.

После этих правок реализация и документация task5 будут согласованы, а покрытие тестами — полным для заявленного DoD (с явно зафиксированным исключением для Anthropic DTO).
~~~~~~~~
