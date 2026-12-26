---
pageClass: cmt-reference
---

# Справочник API

Все операции, доступные по API-ключу. Описания параметров и полей взяты из спецификации и приведены на английском языке.

Полная спецификация, включая операции, доступные только в сеансе браузера: [openapi.yaml](https://www.cloud.me/api/v1/openapi.yaml) (OpenAPI 3.1.0)

## Тесты {#tests}

Запуск теста, просмотр в реальном времени, чтение и экспорт результатов.

| Операция | Запрос |
|---|---|
| [Запустить тест](./tests#create-test) | `POST /api/v1/tests` |
| [Следить за тестом в реальном времени](./tests#stream-test-events) | `GET /api/v1/tests/{id}/events` |
| [Получить тест и его результаты](./tests#get-test) | `GET /api/v1/tests/{id}` |
| [Экспортировать результаты](./tests#export-test) | `GET /api/v1/tests/{id}/export` |
| [Список ваших тестов](./tests#list-tests) | `GET /api/v1/tests` |
| [Открыть или закрыть доступ к тесту](./tests#update-test) | `PATCH /api/v1/tests/{id}` |
| [Остановить тест](./tests#cancel-test) | `POST /api/v1/tests/{id}/cancel` |
| [Повторить тест на узлах с ошибкой](./tests#retry-test) | `POST /api/v1/tests/{id}/retry` |
| [Список публичных DNS-резолверов](./tests#list-encdns-resolvers) | `GET /api/v1/encdns/resolvers` |

## Узлы {#nodes}

Публичные узлы, доступные для тестов, и ваши собственные узлы.

| Операция | Запрос |
|---|---|
| [Список публичных узлов](./nodes#list-nodes) | `GET /api/v1/nodes` |
| [Список ваших узлов](./nodes#list-my-nodes) | `GET /api/v1/account/nodes` |
| [Получить токен установки](./nodes#create-node-token) | `POST /api/v1/account/node-tokens` |
| [Приостановить, возобновить или изменить узел](./nodes#update-my-node) | `PATCH /api/v1/account/nodes/{id}` |
| [Список районов для узла](./nodes#get-my-node-districts) | `GET /api/v1/account/nodes/{id}/districts` |

## Мониторы и оповещения {#monitors}

Тесты по расписанию, оповещения по ним и каналы для оповещений.

| Операция | Запрос |
|---|---|
| [Список ваших мониторов](./monitors#list-monitors) | `GET /api/v1/monitors` |
| [Создать монитор](./monitors#create-monitor) | `POST /api/v1/monitors` |
| [Получить монитор](./monitors#get-monitor) | `GET /api/v1/monitors/{id}` |
| [Изменить монитор](./monitors#update-monitor) | `PUT /api/v1/monitors/{id}` |
| [Приостановить или возобновить монитор](./monitors#switch-monitor) | `PATCH /api/v1/monitors/{id}` |
| [Удалить монитор](./monitors#delete-monitor) | `DELETE /api/v1/monitors/{id}` |
| [Список запусков монитора](./monitors#list-monitor-runs) | `GET /api/v1/monitors/{id}/runs` |
| [Получить доступность и задержку](./monitors#get-monitor-stats) | `GET /api/v1/monitors/{id}/stats` |
| [Получить сертификаты, которые видит монитор](./monitors#get-monitor-tls-certs) | `GET /api/v1/monitors/{id}/tls-certs` |
| [Принять текущие сертификаты](./monitors#accept-monitor-cert-baseline) | `POST /api/v1/monitors/{id}/cert-baseline` |
| [Добавить окно обслуживания](./monitors#create-maintenance-window) | `POST /api/v1/monitors/{id}/maintenance-windows` |
| [Удалить окно обслуживания](./monitors#delete-maintenance-window) | `DELETE /api/v1/monitors/{id}/maintenance-windows/{window_id}` |
| [Список оповещений](./monitors#list-alerts) | `GET /api/v1/alerts` |
| [Список каналов уведомлений](./monitors#list-channels) | `GET /api/v1/channels` |
| [Добавить канал уведомлений](./monitors#create-channel) | `POST /api/v1/channels` |
| [Изменить канал уведомлений](./monitors#update-channel) | `PATCH /api/v1/channels/{id}` |
| [Удалить канал уведомлений](./monitors#delete-channel) | `DELETE /api/v1/channels/{id}` |
| [Отправить новый код подтверждения](./monitors#send-channel-code) | `POST /api/v1/channels/{id}/verification` |
| [Подтвердить канал электронной почты](./monitors#verify-channel) | `POST /api/v1/channels/{id}/verify` |
| [Отправить тестовое уведомление](./monitors#test-channel) | `POST /api/v1/channels/{id}/test` |

## Квота и аккаунт {#account}

Остаток квоты, кредиты на тесты и данные аккаунта.

| Операция | Запрос |
|---|---|
| [Получить квоту](./account#get-usage) | `GET /api/v1/usage` |
| [Список кредитов на тесты](./account#list-credits) | `GET /api/v1/account/credits` |
| [Экспортировать кредиты на тесты](./account#export-credits) | `GET /api/v1/account/credits/export` |
| [Получить уровень оператора узла](./account#get-contributor-level) | `GET /api/v1/account/contributor` |
| [Получить ссылку-приглашение](./account#get-referral) | `GET /api/v1/account/referral` |
| [Список ваших апелляций](./account#list-appeals) | `GET /api/v1/account/appeals` |
| [Получить настройки видимости в сообществе](./account#get-community-profile) | `GET /api/v1/account/community/profile` |
| [Список ваших доменов](./account#list-domains) | `GET /api/v1/account/domains` |

## Сообщество и сайт {#community}

Где не хватает узлов, ежемесячные отчеты и объявления сайта.

| Операция | Запрос |
|---|---|
| [Получить места, где не хватает узлов](./community#community-gaps) | `GET /api/v1/community/gaps` |
| [Получить историю места](./community#community-gap-history) | `GET /api/v1/community/gaps/{key}/history` |
| [Список ежемесячных отчетов](./community#community-reports) | `GET /api/v1/community/reports` |
| [Получить ежемесячный отчет](./community#community-report) | `GET /api/v1/community/reports/{month}` |
| [Получить рейтинг сообщества](./community#community-ranking) | `GET /api/v1/community/ranking` |
| [Получить операторов высоких уровней](./community#community-honours) | `GET /api/v1/community/honours` |
| [Получить благодарности и награды](./community#community-thanks) | `GET /api/v1/community/thanks` |
| [Список объявлений сайта](./community#list-announcements) | `GET /api/v1/announcements` |
| [Получить настройки сайта](./community#get-site) | `GET /api/v1/site` |

## Ошибки {#errors}

На отклоненный запрос приходит ответ с кодом состояния 400 или выше и этим объектом. `code` указывает причину, `details` — к чему она относится.

| Имя | Тип | Описание |
|---|---|---|
| `code` | `invalid_request`, `unauthorized`, `invalid_credentials`, `mfa_required`, `mfa_failed`, `reauth_required`, `api_key_invalid`, `forbidden`, `email_not_verified`, `account_banned`, `ip_not_allowed`, `captcha_required`, `captcha_failed`, `tier_forbidden`, `not_found`, `conflict`, `target_forbidden`, `target_opted_out`, `too_many_nodes`, `too_many_targets`, `rate_limited`, `target_rate_limited`, `quota_exhausted_5h`, `quota_exhausted_7d`, `concurrent_tests_exceeded`, `internal`, `not_implemented`, `no_nodes_available`, `maintenance`, `token_invalid`, `email_taken`, `weak_password`, `credits_insufficient`, `too_many_api_keys`, `passkey_last`, `mfa_not_enabled`, `recovery_login_expired`, `oauth_failed`, `oauth_email_unverified`, `identity_conflict`, `reauth_code_invalid`, `oauth_not_linked`, `not_open`, `verification_failed`, `export_too_large`, `nodes_busy`, `node_limit`, `too_many_hosts`, `too_many_ports`, `test_running`, `retry_expired`, `retry_limit`, `nothing_to_retry`, `retry_not_supported`, `settings_expired`, `too_many_assistants`, `assistant_quota`, `busy` | Machine-readable error code |
| `details` | object | Depends on the code. invalid_request has field, the input it is about. A query parameter is query.&lt;name> when the schema check or a time parameter's range refuses it (query.limit, query.from), and its bare name when a handler's own check refuses a cursor or another filter (cursor, online); a path parameter likewise path.&lt;name> or its bare name. When a request is refused because two time parameters are in the wrong order, field names the later one (to before from on the console's audit list, from not before to on a monitor's chart: query.to; a test list with to before from is just empty). A body field is its path in the request body without a body. prefix (expires_at, selection.node_ids, targets[0]), body the body as a whole. errors lists the failures of the schema check as {location, message} |
| `message` | string | English hint for developers; not for display |
| `message_key` | string | i18n key: errors.&lt;code> |
