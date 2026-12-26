---
pageClass: cmt-reference
---

# API リファレンス

API キーで呼び出せるすべての操作です。パラメーターとフィールドの説明は仕様のもので、英語です。

ブラウザーのセッションでのみ呼び出せる操作も含む完全な仕様：[openapi.yaml](https://www.cloud.me/api/v1/openapi.yaml) (OpenAPI 3.1.0)

## テスト {#tests}

テストの開始、ライブでの確認、結果の取得とエクスポート。

| 操作 | リクエスト |
|---|---|
| [テストを開始する](./tests#create-test) | `POST /api/v1/tests` |
| [テストをライブで受信する](./tests#stream-test-events) | `GET /api/v1/tests/{id}/events` |
| [テストとその結果を取得する](./tests#get-test) | `GET /api/v1/tests/{id}` |
| [結果をエクスポートする](./tests#export-test) | `GET /api/v1/tests/{id}/export` |
| [自分のテストを一覧表示する](./tests#list-tests) | `GET /api/v1/tests` |
| [テストの共有を切り替える](./tests#update-test) | `PATCH /api/v1/tests/{id}` |
| [テストを停止する](./tests#cancel-test) | `POST /api/v1/tests/{id}/cancel` |
| [テストで失敗したノードを再試行する](./tests#retry-test) | `POST /api/v1/tests/{id}/retry` |
| [公開 DNS リゾルバーを一覧表示する](./tests#list-encdns-resolvers) | `GET /api/v1/encdns/resolvers` |

## ノード {#nodes}

テストで使える公開ノードと、自分のノード。

| 操作 | リクエスト |
|---|---|
| [公開ノードを一覧表示する](./nodes#list-nodes) | `GET /api/v1/nodes` |
| [自分のノードを一覧表示する](./nodes#list-my-nodes) | `GET /api/v1/account/nodes` |
| [インストール用トークンを取得する](./nodes#create-node-token) | `POST /api/v1/account/node-tokens` |
| [ノードを一時停止、再開、変更する](./nodes#update-my-node) | `PATCH /api/v1/account/nodes/{id}` |
| [ノードに設定できる地区を一覧表示する](./nodes#get-my-node-districts) | `GET /api/v1/account/nodes/{id}/districts` |

## 監視とアラート {#monitors}

定期実行するテストと、そのアラート、アラートの通知チャネル。

| 操作 | リクエスト |
|---|---|
| [監視を一覧表示する](./monitors#list-monitors) | `GET /api/v1/monitors` |
| [監視を作成する](./monitors#create-monitor) | `POST /api/v1/monitors` |
| [監視を取得する](./monitors#get-monitor) | `GET /api/v1/monitors/{id}` |
| [監視を変更する](./monitors#update-monitor) | `PUT /api/v1/monitors/{id}` |
| [監視を一時停止、再開する](./monitors#switch-monitor) | `PATCH /api/v1/monitors/{id}` |
| [監視を削除する](./monitors#delete-monitor) | `DELETE /api/v1/monitors/{id}` |
| [監視の実行履歴を一覧表示する](./monitors#list-monitor-runs) | `GET /api/v1/monitors/{id}/runs` |
| [可用率と遅延を取得する](./monitors#get-monitor-stats) | `GET /api/v1/monitors/{id}/stats` |
| [監視が受け取った証明書を取得する](./monitors#get-monitor-tls-certs) | `GET /api/v1/monitors/{id}/tls-certs` |
| [現在の証明書を受け入れる](./monitors#accept-monitor-cert-baseline) | `POST /api/v1/monitors/{id}/cert-baseline` |
| [メンテナンス時間帯を追加する](./monitors#create-maintenance-window) | `POST /api/v1/monitors/{id}/maintenance-windows` |
| [メンテナンス時間帯を削除する](./monitors#delete-maintenance-window) | `DELETE /api/v1/monitors/{id}/maintenance-windows/{window_id}` |
| [アラートを一覧表示する](./monitors#list-alerts) | `GET /api/v1/alerts` |
| [通知チャネルを一覧表示する](./monitors#list-channels) | `GET /api/v1/channels` |
| [通知チャネルを追加する](./monitors#create-channel) | `POST /api/v1/channels` |
| [通知チャネルを変更する](./monitors#update-channel) | `PATCH /api/v1/channels/{id}` |
| [通知チャネルを削除する](./monitors#delete-channel) | `DELETE /api/v1/channels/{id}` |
| [確認コードを再送信する](./monitors#send-channel-code) | `POST /api/v1/channels/{id}/verification` |
| [メールの通知チャネルを確認する](./monitors#verify-channel) | `POST /api/v1/channels/{id}/verify` |
| [テスト通知を送信する](./monitors#test-channel) | `POST /api/v1/channels/{id}/test` |

## 利用枠とアカウント {#account}

残りの利用枠、テストクレジット、アカウントに関する情報。

| 操作 | リクエスト |
|---|---|
| [利用枠を取得する](./account#get-usage) | `GET /api/v1/usage` |
| [テストクレジットを一覧表示する](./account#list-credits) | `GET /api/v1/account/credits` |
| [テストクレジットをエクスポートする](./account#export-credits) | `GET /api/v1/account/credits/export` |
| [ノード提供者レベルを取得する](./account#get-contributor-level) | `GET /api/v1/account/contributor` |
| [招待リンクを取得する](./account#get-referral) | `GET /api/v1/account/referral` |
| [異議申し立てを一覧表示する](./account#list-appeals) | `GET /api/v1/account/appeals` |
| [コミュニティでの公開設定を取得する](./account#get-community-profile) | `GET /api/v1/account/community/profile` |
| [自分のドメインを一覧表示する](./account#list-domains) | `GET /api/v1/account/domains` |

## コミュニティとサイト {#community}

ノードが不足している場所、月次レポート、サイトのお知らせ。

| 操作 | リクエスト |
|---|---|
| [ノードが不足している場所を取得する](./community#community-gaps) | `GET /api/v1/community/gaps` |
| [ある場所の履歴を取得する](./community#community-gap-history) | `GET /api/v1/community/gaps/{key}/history` |
| [月次レポートを一覧表示する](./community#community-reports) | `GET /api/v1/community/reports` |
| [月次レポートを取得する](./community#community-report) | `GET /api/v1/community/reports/{month}` |
| [コミュニティランキングを取得する](./community#community-ranking) | `GET /api/v1/community/ranking` |
| [高レベルのノード提供者を取得する](./community#community-honours) | `GET /api/v1/community/honours` |
| [謝辞の一覧と報酬を取得する](./community#community-thanks) | `GET /api/v1/community/thanks` |
| [サイトのお知らせを一覧表示する](./community#list-announcements) | `GET /api/v1/announcements` |
| [サイトの設定を取得する](./community#get-site) | `GET /api/v1/site` |

## エラー {#errors}

拒否されたリクエストには、400 以上のステータスとこのオブジェクトが返されます。`code` は理由、`details` は対象を示します。

| 名前 | 型 | 説明 |
|---|---|---|
| `code` | `invalid_request`, `unauthorized`, `invalid_credentials`, `mfa_required`, `mfa_failed`, `reauth_required`, `api_key_invalid`, `forbidden`, `email_not_verified`, `account_banned`, `ip_not_allowed`, `captcha_required`, `captcha_failed`, `tier_forbidden`, `not_found`, `conflict`, `target_forbidden`, `target_opted_out`, `too_many_nodes`, `too_many_targets`, `rate_limited`, `target_rate_limited`, `quota_exhausted_5h`, `quota_exhausted_7d`, `concurrent_tests_exceeded`, `internal`, `not_implemented`, `no_nodes_available`, `maintenance`, `token_invalid`, `email_taken`, `weak_password`, `credits_insufficient`, `too_many_api_keys`, `passkey_last`, `mfa_not_enabled`, `recovery_login_expired`, `oauth_failed`, `oauth_email_unverified`, `identity_conflict`, `reauth_code_invalid`, `oauth_not_linked`, `not_open`, `verification_failed`, `export_too_large`, `nodes_busy`, `node_limit`, `too_many_hosts`, `too_many_ports`, `test_running`, `retry_expired`, `retry_limit`, `nothing_to_retry`, `retry_not_supported`, `settings_expired`, `too_many_assistants`, `assistant_quota`, `busy` | Machine-readable error code |
| `details` | object | Depends on the code. invalid_request has field, the input it is about. A query parameter is query.&lt;name> when the schema check or a time parameter's range refuses it (query.limit, query.from), and its bare name when a handler's own check refuses a cursor or another filter (cursor, online); a path parameter likewise path.&lt;name> or its bare name. When a request is refused because two time parameters are in the wrong order, field names the later one (to before from on the console's audit list, from not before to on a monitor's chart: query.to; a test list with to before from is just empty). A body field is its path in the request body without a body. prefix (expires_at, selection.node_ids, targets[0]), body the body as a whole. errors lists the failures of the schema check as {location, message} |
| `message` | string | English hint for developers; not for display |
| `message_key` | string | i18n key: errors.&lt;code> |
