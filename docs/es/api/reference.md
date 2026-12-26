---
pageClass: cmt-reference
---

# Referencia de la API

Todas las operaciones que admite una clave de API. Las descripciones de los parámetros y los campos proceden de la especificación y están en inglés.

La especificación completa, con lo que solo admite una sesión del navegador: [openapi.yaml](https://www.cloud.me/api/v1/openapi.yaml) (OpenAPI 3.1.0)

## Pruebas {#tests}

Inicia una prueba, síguela en directo, consulta sus resultados y expórtalos.

| Operación | Solicitud |
|---|---|
| [Iniciar una prueba](./tests#create-test) | `POST /api/v1/tests` |
| [Seguir una prueba en directo](./tests#stream-test-events) | `GET /api/v1/tests/{id}/events` |
| [Obtener una prueba y sus resultados](./tests#get-test) | `GET /api/v1/tests/{id}` |
| [Exportar los resultados](./tests#export-test) | `GET /api/v1/tests/{id}/export` |
| [Listar tus pruebas](./tests#list-tests) | `GET /api/v1/tests` |
| [Compartir una prueba o dejar de compartirla](./tests#update-test) | `PATCH /api/v1/tests/{id}` |
| [Detener una prueba](./tests#cancel-test) | `POST /api/v1/tests/{id}/cancel` |
| [Reintentar los nodos fallidos de una prueba](./tests#retry-test) | `POST /api/v1/tests/{id}/retry` |
| [Listar los resolvedores DNS públicos](./tests#list-encdns-resolvers) | `GET /api/v1/encdns/resolvers` |

## Nodos {#nodes}

Los nodos públicos que puede usar una prueba y tus propios nodos.

| Operación | Solicitud |
|---|---|
| [Listar los nodos públicos](./nodes#list-nodes) | `GET /api/v1/nodes` |
| [Listar tus nodos](./nodes#list-my-nodes) | `GET /api/v1/account/nodes` |
| [Obtener un token de instalación](./nodes#create-node-token) | `POST /api/v1/account/node-tokens` |
| [Pausar, reanudar o cambiar un nodo](./nodes#update-my-node) | `PATCH /api/v1/account/nodes/{id}` |
| [Listar las zonas de un nodo](./nodes#get-my-node-districts) | `GET /api/v1/account/nodes/{id}/districts` |

## Monitores y alertas {#monitors}

Pruebas programadas, sus alertas y los canales que las reciben.

| Operación | Solicitud |
|---|---|
| [Listar tus monitores](./monitors#list-monitors) | `GET /api/v1/monitors` |
| [Crear un monitor](./monitors#create-monitor) | `POST /api/v1/monitors` |
| [Obtener un monitor](./monitors#get-monitor) | `GET /api/v1/monitors/{id}` |
| [Cambiar un monitor](./monitors#update-monitor) | `PUT /api/v1/monitors/{id}` |
| [Pausar o reanudar un monitor](./monitors#switch-monitor) | `PATCH /api/v1/monitors/{id}` |
| [Eliminar un monitor](./monitors#delete-monitor) | `DELETE /api/v1/monitors/{id}` |
| [Listar las ejecuciones de un monitor](./monitors#list-monitor-runs) | `GET /api/v1/monitors/{id}/runs` |
| [Obtener la disponibilidad y la latencia](./monitors#get-monitor-stats) | `GET /api/v1/monitors/{id}/stats` |
| [Obtener los certificados que ve un monitor](./monitors#get-monitor-tls-certs) | `GET /api/v1/monitors/{id}/tls-certs` |
| [Aceptar los certificados actuales](./monitors#accept-monitor-cert-baseline) | `POST /api/v1/monitors/{id}/cert-baseline` |
| [Añadir una ventana de mantenimiento](./monitors#create-maintenance-window) | `POST /api/v1/monitors/{id}/maintenance-windows` |
| [Eliminar una ventana de mantenimiento](./monitors#delete-maintenance-window) | `DELETE /api/v1/monitors/{id}/maintenance-windows/{window_id}` |
| [Listar las alertas](./monitors#list-alerts) | `GET /api/v1/alerts` |
| [Listar los canales de notificación](./monitors#list-channels) | `GET /api/v1/channels` |
| [Añadir un canal de notificación](./monitors#create-channel) | `POST /api/v1/channels` |
| [Cambiar un canal de notificación](./monitors#update-channel) | `PATCH /api/v1/channels/{id}` |
| [Eliminar un canal de notificación](./monitors#delete-channel) | `DELETE /api/v1/channels/{id}` |
| [Enviar un nuevo código de verificación](./monitors#send-channel-code) | `POST /api/v1/channels/{id}/verification` |
| [Verificar un canal de correo](./monitors#verify-channel) | `POST /api/v1/channels/{id}/verify` |
| [Enviar una notificación de prueba](./monitors#test-channel) | `POST /api/v1/channels/{id}/test` |

## Cuota y cuenta {#account}

Lo que queda de tu cuota, tus créditos para pruebas y los datos de tu cuenta.

| Operación | Solicitud |
|---|---|
| [Obtener tu cuota](./account#get-usage) | `GET /api/v1/usage` |
| [Listar tus créditos para pruebas](./account#list-credits) | `GET /api/v1/account/credits` |
| [Exportar tus créditos para pruebas](./account#export-credits) | `GET /api/v1/account/credits/export` |
| [Obtener tu nivel de colaborador](./account#get-contributor-level) | `GET /api/v1/account/contributor` |
| [Obtener tu enlace de invitación](./account#get-referral) | `GET /api/v1/account/referral` |
| [Listar tus apelaciones](./account#list-appeals) | `GET /api/v1/account/appeals` |
| [Obtener tus ajustes de visibilidad en la comunidad](./account#get-community-profile) | `GET /api/v1/account/community/profile` |
| [Listar tus dominios](./account#list-domains) | `GET /api/v1/account/domains` |

## Comunidad y sitio {#community}

Dónde faltan nodos, los informes mensuales y los avisos del sitio.

| Operación | Solicitud |
|---|---|
| [Obtener dónde faltan nodos](./community#community-gaps) | `GET /api/v1/community/gaps` |
| [Obtener el historial de un lugar](./community#community-gap-history) | `GET /api/v1/community/gaps/{key}/history` |
| [Listar los informes mensuales](./community#community-reports) | `GET /api/v1/community/reports` |
| [Obtener un informe mensual](./community#community-report) | `GET /api/v1/community/reports/{month}` |
| [Obtener la clasificación de la comunidad](./community#community-ranking) | `GET /api/v1/community/ranking` |
| [Obtener los colaboradores de niveles altos](./community#community-honours) | `GET /api/v1/community/honours` |
| [Obtener los agradecimientos y las recompensas](./community#community-thanks) | `GET /api/v1/community/thanks` |
| [Listar los avisos del sitio](./community#list-announcements) | `GET /api/v1/announcements` |
| [Obtener los ajustes del sitio](./community#get-site) | `GET /api/v1/site` |

## Errores {#errors}

Una operación rechazada responde con un estado 400 o superior y este objeto. `code` indica el motivo y `details`, a qué se refiere.

| Nombre | Tipo | Descripción |
|---|---|---|
| `code` | `invalid_request`, `unauthorized`, `invalid_credentials`, `mfa_required`, `mfa_failed`, `reauth_required`, `api_key_invalid`, `forbidden`, `email_not_verified`, `account_banned`, `ip_not_allowed`, `captcha_required`, `captcha_failed`, `tier_forbidden`, `not_found`, `conflict`, `target_forbidden`, `target_opted_out`, `too_many_nodes`, `too_many_targets`, `rate_limited`, `target_rate_limited`, `quota_exhausted_5h`, `quota_exhausted_7d`, `concurrent_tests_exceeded`, `internal`, `not_implemented`, `no_nodes_available`, `maintenance`, `token_invalid`, `email_taken`, `weak_password`, `credits_insufficient`, `too_many_api_keys`, `passkey_last`, `mfa_not_enabled`, `recovery_login_expired`, `oauth_failed`, `oauth_email_unverified`, `identity_conflict`, `reauth_code_invalid`, `oauth_not_linked`, `not_open`, `verification_failed`, `export_too_large`, `nodes_busy`, `node_limit`, `too_many_hosts`, `too_many_ports`, `test_running`, `retry_expired`, `retry_limit`, `nothing_to_retry`, `retry_not_supported`, `settings_expired`, `too_many_assistants`, `assistant_quota`, `busy` | Machine-readable error code |
| `details` | object | Depends on the code. invalid_request has field, the input it is about. A query parameter is query.&lt;name> when the schema check or a time parameter's range refuses it (query.limit, query.from), and its bare name when a handler's own check refuses a cursor or another filter (cursor, online); a path parameter likewise path.&lt;name> or its bare name. When a request is refused because two time parameters are in the wrong order, field names the later one (to before from on the console's audit list, from not before to on a monitor's chart: query.to; a test list with to before from is just empty). A body field is its path in the request body without a body. prefix (expires_at, selection.node_ids, targets[0]), body the body as a whole. errors lists the failures of the schema check as {location, message} |
| `message` | string | English hint for developers; not for display |
| `message_key` | string | i18n key: errors.&lt;code> |
