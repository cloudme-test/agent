---
pageClass: cmt-reference
---

# 接口参考

API Key 可以调用的全部接口。参数和字段的说明取自接口规范，为英文。

完整规范，包括只有浏览器登录后才能调用的接口：[openapi.yaml](https://www.cloud.me/api/v1/openapi.yaml) (OpenAPI 3.1.0)

## 测试 {#tests}

发起测试、实时查看、读取和导出结果。

| 接口 | 请求 |
|---|---|
| [发起测试](./tests#create-test) | `POST /api/v1/tests` |
| [实时接收测试结果](./tests#stream-test-events) | `GET /api/v1/tests/{id}/events` |
| [获取测试和结果](./tests#get-test) | `GET /api/v1/tests/{id}` |
| [导出结果](./tests#export-test) | `GET /api/v1/tests/{id}/export` |
| [列出你的测试](./tests#list-tests) | `GET /api/v1/tests` |
| [公开或取消公开测试](./tests#update-test) | `PATCH /api/v1/tests/{id}` |
| [停止测试](./tests#cancel-test) | `POST /api/v1/tests/{id}/cancel` |
| [重试测试中失败的节点](./tests#retry-test) | `POST /api/v1/tests/{id}/retry` |
| [列出公共 DNS 解析器](./tests#list-encdns-resolvers) | `GET /api/v1/encdns/resolvers` |

## 节点 {#nodes}

测试可以使用的公开节点，以及你自己的节点。

| 接口 | 请求 |
|---|---|
| [列出公开节点](./nodes#list-nodes) | `GET /api/v1/nodes` |
| [列出你的节点](./nodes#list-my-nodes) | `GET /api/v1/account/nodes` |
| [获取安装令牌](./nodes#create-node-token) | `POST /api/v1/account/node-tokens` |
| [暂停、恢复或修改节点](./nodes#update-my-node) | `PATCH /api/v1/account/nodes/{id}` |
| [列出节点可选的细分地区](./nodes#get-my-node-districts) | `GET /api/v1/account/nodes/{id}/districts` |

## 监控与告警 {#monitors}

按计划运行的测试、它们的告警，以及接收告警的通知渠道。

| 接口 | 请求 |
|---|---|
| [列出你的监控](./monitors#list-monitors) | `GET /api/v1/monitors` |
| [创建监控](./monitors#create-monitor) | `POST /api/v1/monitors` |
| [获取监控](./monitors#get-monitor) | `GET /api/v1/monitors/{id}` |
| [修改监控](./monitors#update-monitor) | `PUT /api/v1/monitors/{id}` |
| [暂停或恢复监控](./monitors#switch-monitor) | `PATCH /api/v1/monitors/{id}` |
| [删除监控](./monitors#delete-monitor) | `DELETE /api/v1/monitors/{id}` |
| [列出监控的运行记录](./monitors#list-monitor-runs) | `GET /api/v1/monitors/{id}/runs` |
| [获取可用率和延迟](./monitors#get-monitor-stats) | `GET /api/v1/monitors/{id}/stats` |
| [获取监控看到的证书](./monitors#get-monitor-tls-certs) | `GET /api/v1/monitors/{id}/tls-certs` |
| [接受当前证书](./monitors#accept-monitor-cert-baseline) | `POST /api/v1/monitors/{id}/cert-baseline` |
| [添加维护时段](./monitors#create-maintenance-window) | `POST /api/v1/monitors/{id}/maintenance-windows` |
| [删除维护时段](./monitors#delete-maintenance-window) | `DELETE /api/v1/monitors/{id}/maintenance-windows/{window_id}` |
| [列出告警](./monitors#list-alerts) | `GET /api/v1/alerts` |
| [列出通知渠道](./monitors#list-channels) | `GET /api/v1/channels` |
| [添加通知渠道](./monitors#create-channel) | `POST /api/v1/channels` |
| [修改通知渠道](./monitors#update-channel) | `PATCH /api/v1/channels/{id}` |
| [删除通知渠道](./monitors#delete-channel) | `DELETE /api/v1/channels/{id}` |
| [重新发送验证码](./monitors#send-channel-code) | `POST /api/v1/channels/{id}/verification` |
| [验证邮箱渠道](./monitors#verify-channel) | `POST /api/v1/channels/{id}/verify` |
| [发送测试通知](./monitors#test-channel) | `POST /api/v1/channels/{id}/test` |

## 额度与账号 {#account}

剩余额度、测速积分，以及账号里的其他内容。

| 接口 | 请求 |
|---|---|
| [获取额度](./account#get-usage) | `GET /api/v1/usage` |
| [列出测速积分](./account#list-credits) | `GET /api/v1/account/credits` |
| [导出测速积分](./account#export-credits) | `GET /api/v1/account/credits/export` |
| [获取贡献者等级](./account#get-contributor-level) | `GET /api/v1/account/contributor` |
| [获取邀请链接](./account#get-referral) | `GET /api/v1/account/referral` |
| [列出你的申诉](./account#list-appeals) | `GET /api/v1/account/appeals` |
| [获取社区展示设置](./account#get-community-profile) | `GET /api/v1/account/community/profile` |
| [列出你的域名](./account#list-domains) | `GET /api/v1/account/domains` |

## 社区与网站 {#community}

哪些地方缺节点、社区月报，以及网站公告。

| 接口 | 请求 |
|---|---|
| [获取节点缺口](./community#community-gaps) | `GET /api/v1/community/gaps` |
| [获取某地的缺口历史](./community#community-gap-history) | `GET /api/v1/community/gaps/{key}/history` |
| [列出社区月报](./community#community-reports) | `GET /api/v1/community/reports` |
| [获取社区月报](./community#community-report) | `GET /api/v1/community/reports/{month}` |
| [获取社区排行](./community#community-ranking) | `GET /api/v1/community/ranking` |
| [获取高等级贡献者](./community#community-honours) | `GET /api/v1/community/honours` |
| [获取感谢名单和奖励](./community#community-thanks) | `GET /api/v1/community/thanks` |
| [列出网站公告](./community#list-announcements) | `GET /api/v1/announcements` |
| [获取网站设置](./community#get-site) | `GET /api/v1/site` |

## 错误 {#errors}

请求被拒绝时，返回 400 或以上的状态码和这个对象：`code` 说明原因，`details` 说明具体涉及什么。

| 名称 | 类型 | 说明 |
|---|---|---|
| `code` | `invalid_request`, `unauthorized`, `invalid_credentials`, `mfa_required`, `mfa_failed`, `reauth_required`, `api_key_invalid`, `forbidden`, `email_not_verified`, `account_banned`, `ip_not_allowed`, `captcha_required`, `captcha_failed`, `tier_forbidden`, `not_found`, `conflict`, `target_forbidden`, `target_opted_out`, `too_many_nodes`, `too_many_targets`, `rate_limited`, `target_rate_limited`, `quota_exhausted_5h`, `quota_exhausted_7d`, `concurrent_tests_exceeded`, `internal`, `not_implemented`, `no_nodes_available`, `maintenance`, `token_invalid`, `email_taken`, `weak_password`, `credits_insufficient`, `too_many_api_keys`, `passkey_last`, `mfa_not_enabled`, `recovery_login_expired`, `oauth_failed`, `oauth_email_unverified`, `identity_conflict`, `reauth_code_invalid`, `oauth_not_linked`, `not_open`, `verification_failed`, `export_too_large`, `nodes_busy`, `node_limit`, `too_many_hosts`, `too_many_ports`, `test_running`, `retry_expired`, `retry_limit`, `nothing_to_retry`, `retry_not_supported`, `settings_expired`, `too_many_assistants`, `assistant_quota`, `busy` | Machine-readable error code |
| `details` | object | Depends on the code. invalid_request has field, the input it is about. A query parameter is query.&lt;name> when the schema check or a time parameter's range refuses it (query.limit, query.from), and its bare name when a handler's own check refuses a cursor or another filter (cursor, online); a path parameter likewise path.&lt;name> or its bare name. When a request is refused because two time parameters are in the wrong order, field names the later one (to before from on the console's audit list, from not before to on a monitor's chart: query.to; a test list with to before from is just empty). A body field is its path in the request body without a body. prefix (expires_at, selection.node_ids, targets[0]), body the body as a whole. errors lists the failures of the schema check as {location, message} |
| `message` | string | English hint for developers; not for display |
| `message_key` | string | i18n key: errors.&lt;code> |
