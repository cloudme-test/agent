---
pageClass: cmt-reference
---

# API reference

Every operation an API key can call.

The whole specification, with what only a browser session can call: [openapi.yaml](https://www.cloud.me/api/v1/openapi.yaml) (OpenAPI 3.1.0)

## Tests {#tests}

Start a test, follow it live, read and export its results.

| Operation | Request |
|---|---|
| [Start a test](./tests#create-test) | `POST /api/v1/tests` |
| [Follow a test live](./tests#stream-test-events) | `GET /api/v1/tests/{id}/events` |
| [Get a test and its results](./tests#get-test) | `GET /api/v1/tests/{id}` |
| [Export the results](./tests#export-test) | `GET /api/v1/tests/{id}/export` |
| [List your tests](./tests#list-tests) | `GET /api/v1/tests` |
| [Share or unshare a test](./tests#update-test) | `PATCH /api/v1/tests/{id}` |
| [Stop a test](./tests#cancel-test) | `POST /api/v1/tests/{id}/cancel` |
| [Retry the failed nodes of a test](./tests#retry-test) | `POST /api/v1/tests/{id}/retry` |
| [List the public DNS resolvers](./tests#list-encdns-resolvers) | `GET /api/v1/encdns/resolvers` |

## Nodes {#nodes}

The public nodes a test can use, and your own nodes.

| Operation | Request |
|---|---|
| [List the public nodes](./nodes#list-nodes) | `GET /api/v1/nodes` |
| [List your nodes](./nodes#list-my-nodes) | `GET /api/v1/account/nodes` |
| [Get an install token](./nodes#create-node-token) | `POST /api/v1/account/node-tokens` |
| [Pause, resume or change a node](./nodes#update-my-node) | `PATCH /api/v1/account/nodes/{id}` |
| [List the districts for a node](./nodes#get-my-node-districts) | `GET /api/v1/account/nodes/{id}/districts` |

## Monitors and alerts {#monitors}

Tests on a schedule, their alerts, and the channels the alerts go to.

| Operation | Request |
|---|---|
| [List your monitors](./monitors#list-monitors) | `GET /api/v1/monitors` |
| [Create a monitor](./monitors#create-monitor) | `POST /api/v1/monitors` |
| [Get a monitor](./monitors#get-monitor) | `GET /api/v1/monitors/{id}` |
| [Change a monitor](./monitors#update-monitor) | `PUT /api/v1/monitors/{id}` |
| [Pause or resume a monitor](./monitors#switch-monitor) | `PATCH /api/v1/monitors/{id}` |
| [Delete a monitor](./monitors#delete-monitor) | `DELETE /api/v1/monitors/{id}` |
| [List the runs of a monitor](./monitors#list-monitor-runs) | `GET /api/v1/monitors/{id}/runs` |
| [Get availability and latency](./monitors#get-monitor-stats) | `GET /api/v1/monitors/{id}/stats` |
| [Get the certificates a monitor sees](./monitors#get-monitor-tls-certs) | `GET /api/v1/monitors/{id}/tls-certs` |
| [Accept the current certificates](./monitors#accept-monitor-cert-baseline) | `POST /api/v1/monitors/{id}/cert-baseline` |
| [Add a maintenance window](./monitors#create-maintenance-window) | `POST /api/v1/monitors/{id}/maintenance-windows` |
| [Delete a maintenance window](./monitors#delete-maintenance-window) | `DELETE /api/v1/monitors/{id}/maintenance-windows/{window_id}` |
| [List the alerts](./monitors#list-alerts) | `GET /api/v1/alerts` |
| [List the notification channels](./monitors#list-channels) | `GET /api/v1/channels` |
| [Add a notification channel](./monitors#create-channel) | `POST /api/v1/channels` |
| [Change a notification channel](./monitors#update-channel) | `PATCH /api/v1/channels/{id}` |
| [Delete a notification channel](./monitors#delete-channel) | `DELETE /api/v1/channels/{id}` |
| [Send a new verification code](./monitors#send-channel-code) | `POST /api/v1/channels/{id}/verification` |
| [Verify an email channel](./monitors#verify-channel) | `POST /api/v1/channels/{id}/verify` |
| [Send a test notification](./monitors#test-channel) | `POST /api/v1/channels/{id}/test` |

## Allowance and account {#account}

What is left of your allowance, your test credits and what belongs to your account.

| Operation | Request |
|---|---|
| [Get your allowance](./account#get-usage) | `GET /api/v1/usage` |
| [List your test credits](./account#list-credits) | `GET /api/v1/account/credits` |
| [Export your test credits](./account#export-credits) | `GET /api/v1/account/credits/export` |
| [Get your contributor level](./account#get-contributor-level) | `GET /api/v1/account/contributor` |
| [Get your invitation link](./account#get-referral) | `GET /api/v1/account/referral` |
| [List your appeals](./account#list-appeals) | `GET /api/v1/account/appeals` |
| [Get how you appear in the community](./account#get-community-profile) | `GET /api/v1/account/community/profile` |
| [List your domains](./account#list-domains) | `GET /api/v1/account/domains` |

## Community and site {#community}

Where nodes are needed, the monthly reports, and the notices of the site.

| Operation | Request |
|---|---|
| [Get where nodes are needed](./community#community-gaps) | `GET /api/v1/community/gaps` |
| [Get the history of a place](./community#community-gap-history) | `GET /api/v1/community/gaps/{key}/history` |
| [List the monthly reports](./community#community-reports) | `GET /api/v1/community/reports` |
| [Get a monthly report](./community#community-report) | `GET /api/v1/community/reports/{month}` |
| [Get the community ranking](./community#community-ranking) | `GET /api/v1/community/ranking` |
| [Get the hosts of high levels](./community#community-honours) | `GET /api/v1/community/honours` |
| [Get the thanked hosts and rewards](./community#community-thanks) | `GET /api/v1/community/thanks` |
| [List the site notices](./community#list-announcements) | `GET /api/v1/announcements` |
| [Get the site settings](./community#get-site) | `GET /api/v1/site` |

## Errors {#errors}

An operation that is refused answers with a status of 400 or above and this object. `code` says why, `details` what it is about.

| Name | Type | Description |
|---|---|---|
| `code` | `invalid_request`, `unauthorized`, `invalid_credentials`, `mfa_required`, `mfa_failed`, `reauth_required`, `api_key_invalid`, `forbidden`, `email_not_verified`, `account_banned`, `ip_not_allowed`, `captcha_required`, `captcha_failed`, `tier_forbidden`, `not_found`, `conflict`, `target_forbidden`, `target_opted_out`, `too_many_nodes`, `too_many_targets`, `rate_limited`, `target_rate_limited`, `quota_exhausted_5h`, `quota_exhausted_7d`, `concurrent_tests_exceeded`, `internal`, `not_implemented`, `no_nodes_available`, `maintenance`, `token_invalid`, `email_taken`, `weak_password`, `credits_insufficient`, `too_many_api_keys`, `passkey_last`, `mfa_not_enabled`, `recovery_login_expired`, `oauth_failed`, `oauth_email_unverified`, `identity_conflict`, `reauth_code_invalid`, `oauth_not_linked`, `not_open`, `verification_failed`, `export_too_large`, `nodes_busy`, `node_limit`, `too_many_hosts`, `too_many_ports`, `test_running`, `retry_expired`, `retry_limit`, `nothing_to_retry`, `retry_not_supported`, `settings_expired`, `too_many_assistants`, `assistant_quota`, `busy` | Machine-readable error code |
| `details` | object | Depends on the code. invalid_request has field, the input it is about. A query parameter is query.&lt;name> when the schema check or a time parameter's range refuses it (query.limit, query.from), and its bare name when a handler's own check refuses a cursor or another filter (cursor, online); a path parameter likewise path.&lt;name> or its bare name. When a request is refused because two time parameters are in the wrong order, field names the later one (to before from on the console's audit list, from not before to on a monitor's chart: query.to; a test list with to before from is just empty). A body field is its path in the request body without a body. prefix (expires_at, selection.node_ids, targets[0]), body the body as a whole. errors lists the failures of the schema check as {location, message} |
| `message` | string | English hint for developers; not for display |
| `message_key` | string | i18n key: errors.&lt;code> |
