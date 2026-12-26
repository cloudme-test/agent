---
pageClass: cmt-reference
---

# Referência da API

Todas as operações que uma chave de API pode chamar. As descrições dos parâmetros e dos campos vêm da especificação e estão em inglês.

A especificação completa, com o que só uma sessão do navegador pode chamar: [openapi.yaml](https://www.cloud.me/api/v1/openapi.yaml) (OpenAPI 3.1.0)

## Testes {#tests}

Inicie um teste, acompanhe-o ao vivo, leia e exporte os resultados.

| Operação | Requisição |
|---|---|
| [Iniciar um teste](./tests#create-test) | `POST /api/v1/tests` |
| [Acompanhar um teste ao vivo](./tests#stream-test-events) | `GET /api/v1/tests/{id}/events` |
| [Obter um teste e seus resultados](./tests#get-test) | `GET /api/v1/tests/{id}` |
| [Exportar os resultados](./tests#export-test) | `GET /api/v1/tests/{id}/export` |
| [Listar seus testes](./tests#list-tests) | `GET /api/v1/tests` |
| [Compartilhar um teste ou deixar de compartilhá-lo](./tests#update-test) | `PATCH /api/v1/tests/{id}` |
| [Parar um teste](./tests#cancel-test) | `POST /api/v1/tests/{id}/cancel` |
| [Tentar de novo os nós que falharam em um teste](./tests#retry-test) | `POST /api/v1/tests/{id}/retry` |
| [Listar os resolvedores de DNS públicos](./tests#list-encdns-resolvers) | `GET /api/v1/encdns/resolvers` |

## Nós {#nodes}

Os nós públicos que um teste pode usar e os seus próprios nós.

| Operação | Requisição |
|---|---|
| [Listar os nós públicos](./nodes#list-nodes) | `GET /api/v1/nodes` |
| [Listar seus nós](./nodes#list-my-nodes) | `GET /api/v1/account/nodes` |
| [Obter um token de instalação](./nodes#create-node-token) | `POST /api/v1/account/node-tokens` |
| [Pausar, retomar ou alterar um nó](./nodes#update-my-node) | `PATCH /api/v1/account/nodes/{id}` |
| [Listar os distritos de um nó](./nodes#get-my-node-districts) | `GET /api/v1/account/nodes/{id}/districts` |

## Monitores e alertas {#monitors}

Testes agendados, seus alertas e os canais que os recebem.

| Operação | Requisição |
|---|---|
| [Listar seus monitores](./monitors#list-monitors) | `GET /api/v1/monitors` |
| [Criar um monitor](./monitors#create-monitor) | `POST /api/v1/monitors` |
| [Obter um monitor](./monitors#get-monitor) | `GET /api/v1/monitors/{id}` |
| [Alterar um monitor](./monitors#update-monitor) | `PUT /api/v1/monitors/{id}` |
| [Pausar ou retomar um monitor](./monitors#switch-monitor) | `PATCH /api/v1/monitors/{id}` |
| [Excluir um monitor](./monitors#delete-monitor) | `DELETE /api/v1/monitors/{id}` |
| [Listar as execuções de um monitor](./monitors#list-monitor-runs) | `GET /api/v1/monitors/{id}/runs` |
| [Obter a disponibilidade e a latência](./monitors#get-monitor-stats) | `GET /api/v1/monitors/{id}/stats` |
| [Obter os certificados que um monitor vê](./monitors#get-monitor-tls-certs) | `GET /api/v1/monitors/{id}/tls-certs` |
| [Aceitar os certificados atuais](./monitors#accept-monitor-cert-baseline) | `POST /api/v1/monitors/{id}/cert-baseline` |
| [Adicionar uma janela de manutenção](./monitors#create-maintenance-window) | `POST /api/v1/monitors/{id}/maintenance-windows` |
| [Excluir uma janela de manutenção](./monitors#delete-maintenance-window) | `DELETE /api/v1/monitors/{id}/maintenance-windows/{window_id}` |
| [Listar os alertas](./monitors#list-alerts) | `GET /api/v1/alerts` |
| [Listar os canais de notificação](./monitors#list-channels) | `GET /api/v1/channels` |
| [Adicionar um canal de notificação](./monitors#create-channel) | `POST /api/v1/channels` |
| [Alterar um canal de notificação](./monitors#update-channel) | `PATCH /api/v1/channels/{id}` |
| [Excluir um canal de notificação](./monitors#delete-channel) | `DELETE /api/v1/channels/{id}` |
| [Enviar um novo código de verificação](./monitors#send-channel-code) | `POST /api/v1/channels/{id}/verification` |
| [Verificar um canal de e-mail](./monitors#verify-channel) | `POST /api/v1/channels/{id}/verify` |
| [Enviar uma notificação de teste](./monitors#test-channel) | `POST /api/v1/channels/{id}/test` |

## Cota e conta {#account}

O que resta da sua cota, seus créditos de teste e os dados da sua conta.

| Operação | Requisição |
|---|---|
| [Obter sua cota](./account#get-usage) | `GET /api/v1/usage` |
| [Listar seus créditos de teste](./account#list-credits) | `GET /api/v1/account/credits` |
| [Exportar seus créditos de teste](./account#export-credits) | `GET /api/v1/account/credits/export` |
| [Obter seu nível de colaborador](./account#get-contributor-level) | `GET /api/v1/account/contributor` |
| [Obter seu link de convite](./account#get-referral) | `GET /api/v1/account/referral` |
| [Listar seus recursos](./account#list-appeals) | `GET /api/v1/account/appeals` |
| [Obter suas configurações de visibilidade na comunidade](./account#get-community-profile) | `GET /api/v1/account/community/profile` |
| [Listar seus domínios](./account#list-domains) | `GET /api/v1/account/domains` |

## Comunidade e site {#community}

Onde faltam nós, os relatórios mensais e os avisos do site.

| Operação | Requisição |
|---|---|
| [Obter onde faltam nós](./community#community-gaps) | `GET /api/v1/community/gaps` |
| [Obter o histórico de um local](./community#community-gap-history) | `GET /api/v1/community/gaps/{key}/history` |
| [Listar os relatórios mensais](./community#community-reports) | `GET /api/v1/community/reports` |
| [Obter um relatório mensal](./community#community-report) | `GET /api/v1/community/reports/{month}` |
| [Obter o ranking da comunidade](./community#community-ranking) | `GET /api/v1/community/ranking` |
| [Obter os colaboradores de níveis altos](./community#community-honours) | `GET /api/v1/community/honours` |
| [Obter os agradecimentos e as recompensas](./community#community-thanks) | `GET /api/v1/community/thanks` |
| [Listar os avisos do site](./community#list-announcements) | `GET /api/v1/announcements` |
| [Obter as configurações do site](./community#get-site) | `GET /api/v1/site` |

## Erros {#errors}

Uma operação recusada responde com um status 400 ou superior e este objeto. `code` diz o motivo e `details`, a que ele se refere.

| Nome | Tipo | Descrição |
|---|---|---|
| `code` | `invalid_request`, `unauthorized`, `invalid_credentials`, `mfa_required`, `mfa_failed`, `reauth_required`, `api_key_invalid`, `forbidden`, `email_not_verified`, `account_banned`, `ip_not_allowed`, `captcha_required`, `captcha_failed`, `tier_forbidden`, `not_found`, `conflict`, `target_forbidden`, `target_opted_out`, `too_many_nodes`, `too_many_targets`, `rate_limited`, `target_rate_limited`, `quota_exhausted_5h`, `quota_exhausted_7d`, `concurrent_tests_exceeded`, `internal`, `not_implemented`, `no_nodes_available`, `maintenance`, `token_invalid`, `email_taken`, `weak_password`, `credits_insufficient`, `too_many_api_keys`, `passkey_last`, `mfa_not_enabled`, `recovery_login_expired`, `oauth_failed`, `oauth_email_unverified`, `identity_conflict`, `reauth_code_invalid`, `oauth_not_linked`, `not_open`, `verification_failed`, `export_too_large`, `nodes_busy`, `node_limit`, `too_many_hosts`, `too_many_ports`, `test_running`, `retry_expired`, `retry_limit`, `nothing_to_retry`, `retry_not_supported`, `settings_expired`, `too_many_assistants`, `assistant_quota`, `busy` | Machine-readable error code |
| `details` | object | Depends on the code. invalid_request has field, the input it is about. A query parameter is query.&lt;name> when the schema check or a time parameter's range refuses it (query.limit, query.from), and its bare name when a handler's own check refuses a cursor or another filter (cursor, online); a path parameter likewise path.&lt;name> or its bare name. When a request is refused because two time parameters are in the wrong order, field names the later one (to before from on the console's audit list, from not before to on a monitor's chart: query.to; a test list with to before from is just empty). A body field is its path in the request body without a body. prefix (expires_at, selection.node_ids, targets[0]), body the body as a whole. errors lists the failures of the schema check as {location, message} |
| `message` | string | English hint for developers; not for display |
| `message_key` | string | i18n key: errors.&lt;code> |
