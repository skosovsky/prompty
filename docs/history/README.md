# Перенос исторических задач

Карточки 0001–0046 сохраняют номер постановки. 0047–0049 соответствуют подзадачам 17.1–17.3. Затем идут обзоры, планы и 18 этапов выпуска v0.18.0. Нумерацию продолжайте с 0079.

Текст внутри архивного блока воспроизводит постановку без конечных пробелов строк. Относительные ссылки, локальные пути и имена файлов в этих цитатах относятся к старой среде. Ни один из них не нужен для сборки. Сырые журналы, рабочие копии, приватные данные и дампы проверок в репозиторий не входят.

Для дат использованы время создания локального файла или дата каталога релиза. Это метаданные архива, точная дата постановки требует подтверждения. Приоритет P1 соответствует high, P2 и смешанный P1/P2 — medium. Без указанного приоритета архив получает low. Статус done указывает на историческую реализацию, связанную с коммитом и материалами приёмки. Он не подтверждает сегодняшнюю совместимость и работу с живыми провайдерами. Статус blocked требует подтверждения исходной постановки или связи с реализацией. Не начинайте такой рефакторинг автоматически.

Дополнительные материалы — [первый проект](initial-design.md), [порядок задач 38–44](review-index.md), [план](release-index.md), [цель](release-goal.md) и [покрытие](release-coverage.md) перехода на v0.18.0.

| ID | Задача | Статус | Источник внутри .cursor |
|---|---|---|---|
| [0001](../tasks/0001-core-contracts.md) | Публичные типы ядра и передача контекста | done | `docs/task1.md` |
| [0002](../tasks/0002-streaming.md) | Потоковые ответы, структурированный вывод и кеш | blocked | `docs/task2.md` |
| [0003](../tasks/0003-roles.md) | Открытые роли сообщений и границы адаптера | blocked | `docs/task3.md` |
| [0004](../tasks/0004-multimodal-tools.md) | Мультимодальные результаты инструментов | blocked | `docs/task4.md` |
| [0005](../tasks/0005-composition.md) | Композиция шаблонов и управление кешем | blocked | `docs/task5.md` |
| [0006](../tasks/0006-api-validation.md) | Валидация запросов и уточнение API | blocked | `docs/task6.md` |
| [0007](../tasks/0007-git-registry.md) | Обновление Git-реестра | blocked | `docs/task7.md` |
| [0008](../tasks/0008-documentation.md) | Примеры и документация библиотеки | blocked | `docs/task8.md` |
| [0009](../tasks/0009-missing-source.md) | Восстановление пустой постановки № 9 | blocked | `docs/task9.md` |
| [0010](../tasks/0010-core-interfaces.md) | Интерфейсы ядра версии 0.4 | blocked | `docs/task10.md` |
| [0011](../tasks/0011-runtime-cache.md) | Модернизация выполнения и кеширования | blocked | `docs/task11.md` |
| [0012](../tasks/0012-isolation.md) | Изоляция компонентов и каркас безопасности | blocked | `docs/task12.md` |
| [0013](../tasks/0013-v2-architecture.md) | Границы компонентов Prompty v2 | blocked | `docs/task13.md` |
| [0014](../tasks/0014-typed-generator.md) | Типобезопасный генератор манифестов | blocked | `docs/task14.md` |
| [0015](../tasks/0015-generator-modes.md) | Режимы генератора по образцу sqlc | blocked | `docs/task15.md` |
| [0016](../tasks/0016-id-middleware.md) | Разрешение идентификаторов и middleware | blocked | `docs/task16.md` |
| [0017](../tasks/0017-adapter-stability.md) | Стабилизация ядра и адаптеров | blocked | `docs/task17.md` |
| [0018](../tasks/0018-execution.md) | Модернизация исполнения промптов | blocked | `docs/task18.md` |
| [0019](../tasks/0019-architecture-break.md) | Изменение контрактов компонентов | blocked | `docs/task19.md` |
| [0020](../tasks/0020-architecture-validation.md) | Валидация предложенных изменений ядра | blocked | `docs/task20.md` |
| [0021](../tasks/0021-migration-validation.md) | Проверка перехода на новые контракты | blocked | `docs/task21.md` |
| [0022](../tasks/0022-core-migration.md) | Миграция публичных типов ядра | blocked | `docs/task22.md` |
| [0023](../tasks/0023-foundation.md) | Базовые контракты выполнения и кеширования | blocked | `docs/task23.md` |
| [0024](../tasks/0024-resilience.md) | Разделение исполнения и политики повторов | blocked | `docs/task24.md` |
| [0025](../tasks/0025-optional-fields.md) | Согласование опциональных полей AST и JSON Schema | blocked | `docs/task25.md` |
| [0026](../tasks/0026-system-only.md) | Поддержка сообщений только с системным промптом | blocked | `docs/task26.md` |
| [0027](../tasks/0027-prompt-contracts.md) | Проверка контрактов промптов | blocked | `docs/task27.md` |
| [0028](../tasks/0028-provider-settings.md) | Трансляция настроек провайдеров | blocked | `docs/task28.md` |
| [0029](../tasks/0029-deferred-rendering.md) | Отложенный рендеринг и генерация каталога | blocked | `docs/task29.md` |
| [0030](../tasks/0030-core-boundaries.md) | Границы универсального ядра | blocked | `docs/task30.md` |
| [0031](../tasks/0031-execution-runtime.md) | Контракты среды исполнения | blocked | `docs/task31.md` |
| [0032](../tasks/0032-template-binding.md) | Привязка входных данных к шаблону | blocked | `docs/task32.md` |
| [0033](../tasks/0033-template-composition.md) | Композиция и шаблонизация | blocked | `docs/task33.md` |
| [0034](../tasks/0034-runtime-contract.md) | Контракт выполнения из issue 1 | done | `docs/task34.md` |
| [0035](../tasks/0035-runtime-binding.md) | Привязка данных во время выполнения | done | `docs/task35.md` |
| [0036](../tasks/0036-gemini-empty-args.md) | Пустые аргументы вызова Gemini | done | `docs/task36.md` |
| [0037](../tasks/0037-provider-contracts.md) | Контракты провайдеров и исправления адаптеров | done | `docs/task37.md` |
| [0038](../tasks/0038-schema-fidelity.md) | Сохранение точности JSON в схемах и DTO | done | `task/task38.md` |
| [0039](../tasks/0039-tool-scope.md) | Область действия инструментов и однократное исполнение | done | `task/task39.md` |
| [0040](../tasks/0040-snapshot.md) | Единый снимок для манифеста, плана и исполнения | done | `task/task40.md` |
| [0041](../tasks/0041-context-budget.md) | Сокращение контекста без разрыва зависимостей | done | `task/task41.md` |
| [0042](../tasks/0042-exchange.md) | Сохранение вызовов, результатов и состояния провайдеров | done | `task/task42.md` |
| [0043](../tasks/0043-capabilities.md) | Явные возможности провайдеров | done | `task/task43.md` |
| [0044](../tasks/0044-telemetry.md) | Телеметрия и карта возможностей | done | `task/task44.md` |
| [0045](../tasks/0045-review.md) | Исправления по итогам проверки публичных контрактов | done | `tasks/task45-prompty-review-remediation.md` |
| [0046](../tasks/0046-dispatch.md) | Диспетчеризация инструментов приложением | done | `docs/task46.md` |
| [0047](../tasks/0047-schema-properties.md) | Потеря properties при преобразовании схемы | blocked | `docs/task17-1.md` |
| [0048](../tasks/0048-yaml-properties.md) | Восстановление properties при десериализации | blocked | `docs/task17-2.md` |
| [0049](../tasks/0049-recursive-schema.md) | Обход вложенных схем генератором | blocked | `docs/task17-3.md` |
| [0050](../tasks/0050-issue-7-gemini-empty-stream-part.md) | Пустая часть в потоке Gemini | done | `tasks/issue-7-gemini-empty-stream-part.md` |
| [0051](../tasks/0051-official-provider-sdk-migration.md) | Переход на официальные SDK провайдеров | done | `tasks/official-provider-sdk-migration.md` |
| [0052](../tasks/0052-performance-memory-2026-10-12.md) | Копирование данных и ограничения кеша | done | `tasks/performance-memory-2026-10-12.md` |
| [0053](../tasks/0053-post-review-gemini-consumer-schema-parity.md) | Согласование схем Gemini у потребителя | done | `tasks/post-review-gemini-consumer-schema-parity.md` |
| [0054](../tasks/0054-post-review-gemini-native-schema.md) | Передача нативной схемы Gemini | done | `tasks/post-review-gemini-native-schema.md` |
| [0055](../tasks/0055-post-review-generator-source-contract.md) | Снимок исходников в генераторе | done | `tasks/post-review-generator-source-contract.md` |
| [0056](../tasks/0056-sdk-capability-contract.md) | Согласование возможностей SDK с контрактами | done | `tasks/sdk-capability-contract.md` |
| [0057](../tasks/0057-fix-prompty-gen-and-deps.md) | Исправление генератора и консолидация зависимостей | blocked | `plans/fix_prompty-gen_and_deps_7887468c.plan.md` |
| [0058](../tasks/0058-prompty-gen-cli-and-core-integration.md) | Связь CLI генератора с ядром | blocked | `plans/prompty-gen-cli-and-core-integration_b829cf68.plan.md` |
| [0059](../tasks/0059-prompty-v2-clean-break.md) | План миграции Prompty v2 | blocked | `plans/prompty_v2_clean_break_4fba349f.plan.md` |
| [0060](../tasks/0060-task5-code-review-fixes.md) | Ревью задачи 5 и исправления | blocked | `plans/task5_code_review_fixes_36860888.plan.md` |
| [0061](../tasks/0061-release-contract.md) | Подготовить prompty к полному clear break и команде make release | done | `tasks/clear-break-2026-12-18/00-release-contract.md` |
| [0062](../tasks/0062-checkout-go.md) | Восстановить проверяемую сборку и обновить Go во всех модулях | done | `tasks/clear-break-2026-12-18/01-checkout-go.md` |
| [0063](../tasks/0063-strict-text.md) | Возвращать текст только при завершённом ответе | done | `tasks/clear-break-2026-12-18/02-strict-text.md` |
| [0064](../tasks/0064-stream-identity.md) | Согласовать данные парсера и терминальную проверку потока | done | `tasks/clear-break-2026-12-18/03-stream-identity.md` |
| [0065](../tasks/0065-model-profile.md) | Требовать явную модель и показать влияние смены профиля | done | `tasks/clear-break-2026-12-18/04-model-profile.md` |
| [0066](../tasks/0066-openai-responses.md) | Разделить комментарий и итог OpenAI Responses | done | `tasks/clear-break-2026-12-18/05-openai-responses.md` |
| [0067](../tasks/0067-gemini-continuation.md) | Сделать продолжение Gemini явным и сохранить подписи | done | `tasks/clear-break-2026-12-18/06-gemini-continuation.md` |
| [0068](../tasks/0068-anthropic.md) | Проверить Messages, паузу и пакетные операции Anthropic | done | `tasks/clear-break-2026-12-18/07-anthropic.md` |
| [0069](../tasks/0069-ollama.md) | Проверить Ollama на клиенте и сервере раздельно | done | `tasks/clear-break-2026-12-18/08-ollama.md` |
| [0070](../tasks/0070-local-functions.md) | Отделить локальные функции от допуска инструментов | done | `tasks/clear-break-2026-12-18/09-local-functions.md` |
| [0071](../tasks/0071-toolsy-dispatch.md) | Реализовать диспетчер пакета в отдельном модуле integration/toolsy | done | `tasks/clear-break-2026-12-18/10-toolsy-dispatch.md` |
| [0072](../tasks/0072-toolsy-resume.md) | Восстанавливать пакет после согласия и утраты ответа | done | `tasks/clear-break-2026-12-18/11-toolsy-resume.md` |
| [0073](../tasks/0073-structured-steps.md) | Дать доступ к ответу и продолжению одной типизированной попытки | done | `tasks/clear-break-2026-12-18/12-structured-steps.md` |
| [0074](../tasks/0074-observation.md) | Обновить OTel и проверить границы диагностики | done | `tasks/clear-break-2026-12-18/13-observation.md` |
| [0075](../tasks/0075-consumers.md) | Проверить внешних потребителей, историю и жизненный цикл | done | `tasks/clear-break-2026-12-18/14-consumers.md` |
| [0076](../tasks/0076-count-decisions.md) | Измерить пользу подсчёта входа и классификации | done | `tasks/clear-break-2026-12-18/15-count-decisions.md` |
| [0077](../tasks/0077-remote-pilots.md) | Проверить потребность в удалённых операциях и повторном использовании файлов | done | `tasks/clear-break-2026-12-18/16-remote-pilots.md` |
| [0078](../tasks/0078-notice-and-acceptance.md) | Проверить полный переход v0.17.3 → v0.18.0 и подготовить NOTICE | done | `tasks/clear-break-2026-12-18/17-notice-and-acceptance.md` |
