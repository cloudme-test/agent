---
pageClass: cmt-reference
---

# API 참조

API 키로 호출할 수 있는 모든 작업입니다. 매개변수와 필드 설명은 명세의 영어 원문입니다.

브라우저 세션에서만 호출할 수 있는 작업까지 담은 전체 명세: [openapi.yaml](https://www.cloud.me/api/v1/openapi.yaml) (OpenAPI 3.1.0)

## 테스트 {#tests}

테스트를 시작하고, 실시간으로 확인하고, 결과를 읽고 내보냅니다.

| 작업 | 요청 |
|---|---|
| [테스트 시작](./tests#create-test) | `POST /api/v1/tests` |
| [테스트 결과 실시간 수신](./tests#stream-test-events) | `GET /api/v1/tests/{id}/events` |
| [테스트와 결과 가져오기](./tests#get-test) | `GET /api/v1/tests/{id}` |
| [결과 내보내기](./tests#export-test) | `GET /api/v1/tests/{id}/export` |
| [내 테스트 목록](./tests#list-tests) | `GET /api/v1/tests` |
| [테스트 공유 또는 공유 해제](./tests#update-test) | `PATCH /api/v1/tests/{id}` |
| [테스트 중지](./tests#cancel-test) | `POST /api/v1/tests/{id}/cancel` |
| [테스트에서 실패한 노드 다시 시도](./tests#retry-test) | `POST /api/v1/tests/{id}/retry` |
| [공개 DNS 리졸버 목록](./tests#list-encdns-resolvers) | `GET /api/v1/encdns/resolvers` |

## 노드 {#nodes}

테스트에 쓸 수 있는 공개 노드와 내 노드입니다.

| 작업 | 요청 |
|---|---|
| [공개 노드 목록](./nodes#list-nodes) | `GET /api/v1/nodes` |
| [내 노드 목록](./nodes#list-my-nodes) | `GET /api/v1/account/nodes` |
| [설치 토큰 받기](./nodes#create-node-token) | `POST /api/v1/account/node-tokens` |
| [노드 일시 중지, 재개 또는 변경](./nodes#update-my-node) | `PATCH /api/v1/account/nodes/{id}` |
| [노드에 설정할 수 있는 세부 지역 목록](./nodes#get-my-node-districts) | `GET /api/v1/account/nodes/{id}/districts` |

## 모니터와 경보 {#monitors}

일정에 따라 실행되는 테스트, 그 경보, 그리고 경보를 받을 채널입니다.

| 작업 | 요청 |
|---|---|
| [모니터 목록](./monitors#list-monitors) | `GET /api/v1/monitors` |
| [모니터 만들기](./monitors#create-monitor) | `POST /api/v1/monitors` |
| [모니터 가져오기](./monitors#get-monitor) | `GET /api/v1/monitors/{id}` |
| [모니터 변경](./monitors#update-monitor) | `PUT /api/v1/monitors/{id}` |
| [모니터 일시 중지 또는 재개](./monitors#switch-monitor) | `PATCH /api/v1/monitors/{id}` |
| [모니터 삭제](./monitors#delete-monitor) | `DELETE /api/v1/monitors/{id}` |
| [모니터 실행 목록](./monitors#list-monitor-runs) | `GET /api/v1/monitors/{id}/runs` |
| [가용률과 지연 시간 가져오기](./monitors#get-monitor-stats) | `GET /api/v1/monitors/{id}/stats` |
| [모니터가 받은 인증서 가져오기](./monitors#get-monitor-tls-certs) | `GET /api/v1/monitors/{id}/tls-certs` |
| [현재 인증서 수락](./monitors#accept-monitor-cert-baseline) | `POST /api/v1/monitors/{id}/cert-baseline` |
| [유지보수 기간 추가](./monitors#create-maintenance-window) | `POST /api/v1/monitors/{id}/maintenance-windows` |
| [유지보수 기간 삭제](./monitors#delete-maintenance-window) | `DELETE /api/v1/monitors/{id}/maintenance-windows/{window_id}` |
| [경보 목록](./monitors#list-alerts) | `GET /api/v1/alerts` |
| [알림 채널 목록](./monitors#list-channels) | `GET /api/v1/channels` |
| [알림 채널 추가](./monitors#create-channel) | `POST /api/v1/channels` |
| [알림 채널 변경](./monitors#update-channel) | `PATCH /api/v1/channels/{id}` |
| [알림 채널 삭제](./monitors#delete-channel) | `DELETE /api/v1/channels/{id}` |
| [인증 코드 다시 보내기](./monitors#send-channel-code) | `POST /api/v1/channels/{id}/verification` |
| [이메일 채널 인증](./monitors#verify-channel) | `POST /api/v1/channels/{id}/verify` |
| [테스트 알림 보내기](./monitors#test-channel) | `POST /api/v1/channels/{id}/test` |

## 이용 한도와 계정 {#account}

남은 이용 한도, 테스트 크레딧, 계정에 관한 정보입니다.

| 작업 | 요청 |
|---|---|
| [이용 한도 가져오기](./account#get-usage) | `GET /api/v1/usage` |
| [테스트 크레딧 목록](./account#list-credits) | `GET /api/v1/account/credits` |
| [테스트 크레딧 내보내기](./account#export-credits) | `GET /api/v1/account/credits/export` |
| [노드 기여자 레벨 가져오기](./account#get-contributor-level) | `GET /api/v1/account/contributor` |
| [초대 링크 가져오기](./account#get-referral) | `GET /api/v1/account/referral` |
| [이의 신청 목록](./account#list-appeals) | `GET /api/v1/account/appeals` |
| [커뮤니티 공개 설정 가져오기](./account#get-community-profile) | `GET /api/v1/account/community/profile` |
| [내 도메인 목록](./account#list-domains) | `GET /api/v1/account/domains` |

## 커뮤니티와 사이트 {#community}

노드가 필요한 지역, 월간 보고서, 사이트 공지입니다.

| 작업 | 요청 |
|---|---|
| [노드가 필요한 지역 가져오기](./community#community-gaps) | `GET /api/v1/community/gaps` |
| [한 지역의 기록 가져오기](./community#community-gap-history) | `GET /api/v1/community/gaps/{key}/history` |
| [월간 보고서 목록](./community#community-reports) | `GET /api/v1/community/reports` |
| [월간 보고서 가져오기](./community#community-report) | `GET /api/v1/community/reports/{month}` |
| [커뮤니티 순위 가져오기](./community#community-ranking) | `GET /api/v1/community/ranking` |
| [높은 레벨의 기여자 가져오기](./community#community-honours) | `GET /api/v1/community/honours` |
| [감사 명단과 보상 가져오기](./community#community-thanks) | `GET /api/v1/community/thanks` |
| [사이트 공지 목록](./community#list-announcements) | `GET /api/v1/announcements` |
| [사이트 설정 가져오기](./community#get-site) | `GET /api/v1/site` |

## 오류 {#errors}

거부된 요청에는 400 이상의 상태 코드와 이 객체가 반환됩니다. `code`는 이유를, `details`는 관련 내용을 알려 줍니다.

| 이름 | 형식 | 설명 |
|---|---|---|
| `code` | `invalid_request`, `unauthorized`, `invalid_credentials`, `mfa_required`, `mfa_failed`, `reauth_required`, `api_key_invalid`, `forbidden`, `email_not_verified`, `account_banned`, `ip_not_allowed`, `captcha_required`, `captcha_failed`, `tier_forbidden`, `not_found`, `conflict`, `target_forbidden`, `target_opted_out`, `too_many_nodes`, `too_many_targets`, `rate_limited`, `target_rate_limited`, `quota_exhausted_5h`, `quota_exhausted_7d`, `concurrent_tests_exceeded`, `internal`, `not_implemented`, `no_nodes_available`, `maintenance`, `token_invalid`, `email_taken`, `weak_password`, `credits_insufficient`, `too_many_api_keys`, `passkey_last`, `mfa_not_enabled`, `recovery_login_expired`, `oauth_failed`, `oauth_email_unverified`, `identity_conflict`, `reauth_code_invalid`, `oauth_not_linked`, `not_open`, `verification_failed`, `export_too_large`, `nodes_busy`, `node_limit`, `too_many_hosts`, `too_many_ports`, `test_running`, `retry_expired`, `retry_limit`, `nothing_to_retry`, `retry_not_supported`, `settings_expired`, `too_many_assistants`, `assistant_quota`, `busy` | Machine-readable error code |
| `details` | object | Depends on the code. invalid_request has field, the input it is about. A query parameter is query.&lt;name> when the schema check or a time parameter's range refuses it (query.limit, query.from), and its bare name when a handler's own check refuses a cursor or another filter (cursor, online); a path parameter likewise path.&lt;name> or its bare name. When a request is refused because two time parameters are in the wrong order, field names the later one (to before from on the console's audit list, from not before to on a monitor's chart: query.to; a test list with to before from is just empty). A body field is its path in the request body without a body. prefix (expires_at, selection.node_ids, targets[0]), body the body as a whole. errors lists the failures of the schema check as {location, message} |
| `message` | string | English hint for developers; not for display |
| `message_key` | string | i18n key: errors.&lt;code> |
