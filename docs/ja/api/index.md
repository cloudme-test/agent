# 公開API

ウェブサイトと公開APIは、`/api/v1` 配下のエンドポイントを共用します。詳細は [APIリファレンス](./reference)を参照してください。

## 認証 {#authentication}

- マイアカウントの「APIキー」で、1アカウントにつき最大5個のキーを作成できます。キーの値全体が表示されるのは1回だけです。
  サーバーはキーのハッシュを保存します。
- 権限は読み取り専用、テストの実行、監視と通知チャネルの管理、ノードの管理です。キーごとにIP許可リストを設定できます。
- すべてのリクエストにキーを付けて送信してください。

```http
Authorization: Bearer <your API key>
```

APIの呼び出しに2段階認証は不要です。ゲストはAPIを利用できません。

## 3つのコマンドで最初のテスト {#first-test}

最初に「テストの実行」の権限を持つキーを作成します。手順1のレスポンスにテストの `id` が含まれるので、`TEST_ID` をその値に置き換えてください。

```sh
export CMT_API_KEY=cmt_...

# 1. テストを開始する
curl https://www.cloud.me/api/v1/tests \
  -H "Authorization: Bearer $CMT_API_KEY" -H 'Content-Type: application/json' \
  -d '{"kind": "ping", "targets": ["example.com"],
       "selection": {"regions": ["country:JP"], "count": 5}}'

# 2. 結果をリアルタイムで受信する
curl -N https://www.cloud.me/api/v1/tests/TEST_ID/events \
  -H "Authorization: Bearer $CMT_API_KEY"

# 3. 表として保存する
curl -o results.csv 'https://www.cloud.me/api/v1/tests/TEST_ID/export?format=csv' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

各操作のフィールドと例は [リファレンス](./reference) にあります。

## 利用枠 {#quota}

- APIとウェブサイトで、ポイントの5時間枠と7日間枠を共用します。いずれかの枠でポイントを使い切ると、テスト用クレジットが消費されます。
- 1分あたりのリクエスト数にも上限があり、デフォルトは60件です。
- 1時間以内にテストできる[異なるホストとポート](../guide/limits)にも上限があります。上限を超えると、429 `too_many_hosts` または `too_many_ports` が返り、`details.available_at` に開始できる時刻が入ります。
- パスワードを再設定すると、すべてのAPIキーが失効します。パスワードを変更したときも、キーを残すことを選ばない限り失効します。失効するとメールでお知らせします。
- すべてのレスポンスに、利用枠の残りに関するヘッダー `X-Quota-5h-Remaining`、`X-Quota-5h-Reset`、`X-Quota-7d-Remaining`、`X-Quota-7d-Reset` が含まれます。

## テストの開始と結果のリアルタイム取得 {#starting-a-test-and-live-results}

1. `POST /api/v1/tests` はテストを開始し、そのテストのIDを返します。
2. `GET /api/v1/tests/{id}/events` はSSEで結果を配信します。再接続時は `Last-Event-ID` を指定してください。
   接続のたびに、まず保存済みの結果が再送されます。`task_id` を使って重複を除去してください。
3. `GET /api/v1/tests/{id}` は結果を返し、`GET /api/v1/tests/{id}/export?format=csv|json` は結果をエクスポートします。
4. `POST /api/v1/tests/{id}/cancel` はテストを停止します（主に連続Pingで使用します）。

Ping、連続Ping、トレースルート、MTRでは、アドレスファミリーを指定しない場合、デフォルトでIPv4を使用します。IPv6を使用する場合は明示的に指定してください。

ノード選択の `selection.regions` には、`continent:XX`、`country:XX`（香港、マカオ、台湾はそれぞれ個別の区分）、`cn:<province>` を指定できます。
いずれかの項目に一致するノードが使用されます。アジア（`continent:AS`）には、中国本土、香港、マカオ、台湾が含まれます。
別名の `cn`（中国本土）、`hmt`（香港、マカオ、台湾）、`overseas`（それ以外のすべての地域）の意味は従来どおりです。
`continent:AS-legacy` は、v1.1より前に保存されたモニターに含まれることがあります。CN/HK/MO/TWを除くアジアを指し、既存の値としてのみ保持できます。
`selection.isps` には、中国本土の通信事業者を指定します。`other` は、中国本土の通信事業者のネットワークに属さないノードを指します。
中国本土外のほとんどのノードと、中国本土のその他のネットワークにあるノードが該当します。
中国本土外でも、中国本土の通信事業者のネットワーク上にあるノードは、その事業者に分類されます。このようなノードは香港でよく見られます。

`selection.networks`（v1.4.1）は、`GET /api/v1/nodes` が各ノードの `network` として返す値でノードを選択します。この値は、事業者対照表に記載された事業者ID（`digitalocean`、`vultr`、`hkbn`、`comcast` など）、または `AS<number>` です。後者は、ノード情報の `NodeInfo.isp` に事業者が示されているASのうち、事業者対照表に記載されていないもの、または管理者が個別に名前を付けたものを表します。`network_kind` はネットワークの種別を示します。クラウド事業者（`cloud`）のノードは地域を問わず使用されます。通信事業者（`carrier`）の場合は中国本土以外にあるノードだけが使用され、中国本土にあるノードは `selection.isps` で選択します。`selection.isps` も指定した場合は、少なくとも一方の条件を満たすノードが使用されます。ノードのネットワークを示す値は変わることがあります。管理者がそのノードのASに名前を付けると `AS<number>` になり、その名前を削除すると事業者IDに戻ります。そのASが事業者対照表に追加された場合も、値は事業者IDになります。そのため、値はノード一覧から取得し、保存しないでください。モニターは保存時のネットワークの値を保持します（設定を変更せずに再保存でき、一時停止や再開もできます）。不明な事業者IDを指定すると `invalid_request` が返されます。事業者対照表に記載されているASを `AS<number>` で指定した場合も拒否され、`details.reason` は `network_is_operator` になり、`details.operator` に使用すべき事業者IDが示されます。管理者がある事業者のすべてのASに個別の名前を付けた場合は、その事業者IDを指定しても拒否されます。`details.reason` は `network_renamed` になり、使用すべき `AS<number>` の値が `details.networks` に示されます。`broad_only` が付いたノードは、現時点では広い範囲を対象とする選択でのみ使用されます。`cn:<province>`、`selection.isps`、`selection.networks`、`selection.node_ids`、`selection.reuse_test_id` による選択の対象にはなりません。`kinds` が付いたノードは、列挙された種類のタスクだけを受け付けます。このフィールドが付くのは、運用者がタスクの種類を制限したノードか、`http`、`dns`、`tcping`、`ping` だけを受け付ける新規ノードです。テストに対象外の種類のタスクが1つでも含まれる場合、そのノードは使用されません。`cdn` には `dns` と `http` が、`hijack` には `dns`、`pollution_probe`、`http` が必要です。`tls` には `tls` と `http` が、`ipv6check` には `dns`、`http`、`ping` が必要です。`kinds` が付いていないノードは、すべての種類のタスクを受け付けます。これらのフィールドを認識しないクライアントは、該当フィールドを無視し、リクエストに `selection.networks` を含めません。

## 暗号化DNSテスト {#encrypted-dns-tests}

`kind` が `doh`（DNS over HTTPS）、`dot`（DNS over TLS）、`doq`（DNS over QUIC）のいずれかの場合、リゾルバーに問い合わせます。測定項目と判定については、[ツールガイド](../guide/tools#encrypted-dns)を参照してください。
テスト対象となるリゾルバーは、DoHでは `https://` で始まるURL、DoTとDoQでは `host[:port]`（デフォルトのポートは853）で指定します。
バッチテストでは複数のリゾルバーを、比較テストでは2つのリゾルバーを指定します。

```json
{"kind": "doh", "mode": "batch",
 "targets": ["https://dns.example.com/dns-query", "https://doh.example.net/dns-query"],
 "params": {"name": "example.com", "type": "AAAA", "count": 3, "method": "post", "http_version": "auto"}}
```

- `params`（エージェントプロトコルのスキーマ `params-doh.json` と `params-dot.json`）の共通項目は、`name`、`type`（デフォルトは `A`。`HTTPS`、`SVCB`、`DS`、`DNSKEY` も指定可能）、
  `count`（1～5、デフォルトは2）、`do`、`cd`、`nsid`、`padding`（この4項目はすべてデフォルトで無効）、
  `timeout_ms`（1000～15000、デフォルトは10000）です。`doh` では、さらに `method`（`post` がデフォルト。`get` と `json` も指定可能）、
  `http_version`（`auto`、`1.1`、`2`、`3` のいずれか。`3` はHTTP/3対応ノードでのみ使用可能）、`resolve_ip` を指定できます。`dot` と `doq` では、さらに `tls_name` を指定できます。
- `"recursion": true` を指定すると、完全再帰（キャッシュなし）が有効になります。各ノードは `name` の代わりに一度限りのドメイン名を問い合わせます。
  この設定はセンター側で処理し、フラグはノードに渡しません。このモードを提供していないサーバーは `invalid_request` を返し、
  `details.reason` は `recursion_unavailable` になります（提供の有無は `GET /api/v1/encdns/resolvers` で確認できます）。
  モニターではこのモードを使用できません。
- `name` には、サイト所有者によるオプトアウトを含め、DNSテストの対象と同じルールが適用されます。
- プライベートリゾルバーのテストは公式ノードでのみ実行され、テスト概要に `official_only: true` が含まれます。
  対象となるDoH URLは、パスにアカウントIDまたはトークンが含まれるか、追加のクエリパラメーターが付いているものです。
  DoH、DoT、DoQのホスト（または `tls_name`）も、リゾルバーサービスのアカウント別ドメインの配下にあるか、
  先頭のラベルがトークンに似た形式（16桁以上の16進文字列、UUID、または英字と数字が混在する20文字以上の文字列）の場合は対象になります。
- `result` の形式は `result-doh.json` / `result-dot.json` に従います。テストの遅延には `timing.cold_ms`（ハンドシェイクを含む初回クエリの所要時間）が使われます。
  `error_reason` には、`dns_malformed`（送信したクエリに対応するDNSメッセージとして無効な応答）、
  `doh_status`（HTTPステータスコードが200以外。リダイレクトも該当）、`doh_not_dns`（ステータスコードが200で、本文がDNS応答以外。多くはブロックページ）が追加されます。
  `NXDOMAIN` などのrcodeは有効なテスト結果として扱われます。
- `verdict` は `ok`、`blocked`、`intercepted`、`filtered`、`inconsistent` のいずれかです。理由コードは `reasons` に格納されます（画面表示の文言は
  `encdnsReason.<code>`）。判定ごとの理由コードは、blockedが `port_refused`、`ip_timeout`、`conn_reset`（TLSの開始前に接続がリセットされた場合、1.3.1以降）、`sni_reset`（TLSサーバー名を送信した後に接続がリセットされた場合）、`http_blocked`、interceptedが `cert_untrusted`、
  `cert_unknown_key`、filteredが `ede_blocked`、`nxdomain_vs_baseline`、`sinkhole_answer`、inconsistentが
  `outside_baseline` です。`ok` は、照合の結果、応答の整合性が確認されたことを示します。照合できなかった応答には
  `verdict` が付きません（レコードタイプの基準がない場合、応答が空の場合、SERVFAILの場合）。エージェント1.3.0以降では、
  `blocked` の理由がさらに2つあり、いずれもノード自身がリゾルバーのホスト名を解決した結果（`result.bootstrap_class`）に基づきます。
  `dns_poisoned` は、プライベートアドレスが返った場合、またはリゾルバーのネットワーク外のパブリックアドレスが返り、そのアドレスに接続できなかった場合です。
  198.18.0.0/15のアドレス（プロキシの偽のIP）が返った場合は判定の対象外です。`dns_failed` は、このノードの問い合わせにNXDOMAINまたはSERVFAILが返り、
  別のネットワークのノードでは応答が得られた場合です。
- TLSセッションの検証に失敗した場合、`result.tls.certs[]` には `not_before` と `not_after` の値のみが保持されます（`subject` と
  `issuer` は空で、`sans` は省略されます）。`verify_error` と `leaf_spki` は保持されます。
- `answer_digest` は、ノードの応答が属するグループを示します。`egress`（完全再帰の場合のみ）は、そのノードのためにリゾルバーが送信したクエリが、どこから当サービスの権威サーバーに届いたかを示します。
  送信元は `asn`、`country_code`、`region_code`、`city_geoname_id` で表され、ノード自身のネットワークの場合は
  `hidden: true` のみが返ります。アドレスは一切返されません。
- `GET /api/v1/tests/{id}` のレスポンスに、テストの全結果をリゾルバーごとに集計した `encdns.targets[]` が追加されます。項目は `nodes`、
  `answered`、`median_cold_ms` と `median_reused_ms`（該当する値がなければ -1）、`checked`（照合できた応答の数）と
  `consistent`（そのうち整合性が確認された応答の数）、`verdicts` と `reasons`（件数）、`alt_svc_h3`、`health_score`（表示専用）、
  `recursion`、`answer_groups[]`（`digest`、`rcode`、`answers`（ソート済みの `"TYPE data"` 形式の文字列、最大20件）、
  `nodes`）です。
- `GET /api/v1/encdns/resolvers` は、ウェブサイトがプリセットとして提供する公開リゾルバーの一覧と、完全再帰モードの利用可否を示す
  `recursion` を返します。

## 結果に含まれるアドレスのネットワーク {#network-of-the-addresses-in-a-result}

完了したテストでは、`GET /api/v1/tests/{id}` のレスポンス（およびJSONエクスポート）に `bgp` が追加されます。
これには、結果に含まれるパブリックアドレス（経路上のホップ、名前解決で得られたアドレス、DNS応答、CDNノード、IPv6対応度のテストのレポートに含まれるレコード）について、
テスト完了時点でbgp.cloud.meが把握していたネットワーク情報が含まれます。この情報はテストとともに保存されるため、
共有リンクや履歴でも初回と同じ情報が表示されます。追加のみで、既存のフィールドに変更はありません。

- `bgp.ips` は、アドレス（正規化された文字列表記。IPv4射影IPv6アドレスの場合はIPv4表記）をその経路情報に対応付けます。
  経路情報には `asn`、`prefix`、`country`、`rpki_status`（`valid`、`invalid`、`not_found` のいずれか。不明な場合は省略されます）が含まれます。
- `bgp.asns` は、AS番号（十進数の文字列）を名前に対応付けます。アドレスの数にかかわらず、AS番号ごとに `as_name` と `as_name_i18n`（言語別）を一組だけ保持します。
  言語Lで名前を表示するには、`as_name_i18n[L]` を使い、なければ `as_name_i18n.en`、それもなければ `as_name` を使ってください。
- `bgp.ips` に含まれないアドレスには情報がありません（サイトにそのアドレスの経路がないか、サイトに問い合わせられなかった場合）。
  そのアドレスについては何も表示しないでください。
- 情報はテストの完了後、約30秒以内（通常は数秒）に追加されます。追加を待っている間、`bgp_pending` は `true` です。
  この状態では、テストは完了済みで、モニターの実行によるものではなく、完了から1時間以内で、情報はまだ書き込まれていません。
  `bgp_pending` は、完了済みのテスト（`summary.finished_at` が設定されているテスト）でのみ意味を持ちます。
  `bgp_pending` が `true` の間は約2秒ごとにテストを再取得し、約1分後（約30回の再取得後）も `true` のままであれば、再取得を停止してください。
  その時点で取得できている情報を表示し、ユーザーが再読み込みしたときにのみ再度確認してください。
  `false` の場合やフィールドが省略されている場合は、この情報を得るために再取得しないでください。
  `bgp.ips` に含まれないアドレスには情報がないため、「読み込み中」などのプレースホルダーは表示しないでください。
- モニターの実行によるテストにはBGP情報は一切含まれません。`bgp` は省略され、`bgp_pending` は常に `false` です。

## 実行中のテストにおけるノードの国 {#node-countries-of-a-running-test}

終了していないテストでは、`GET /api/v1/tests/{id}` のレスポンスに `node_countries` が追加されます。このフィールドは最初のページ（`offset` が0）に含まれ、そのテストのノードが各国にいくつあるかを示します。この情報を使うと、テストの実行中に開いたページで、最初の結果が届く前に国ごとの行を配置できます。追加のみで、既存のフィールドに変更はありません。

- 各項目の形式は `{"country": "JP", "count": 12}` です。`country` は `NodeInfo.country_code` を大文字にしたコード（`CN` は中国本土を指し、`HK`、`MO`、`TW` はそれぞれ別に扱います）で、`count` はそのテストのノードのうち、その国にあるものの数です。項目は `count` の降順で並び、同数の場合は `country` 順です（`count` が同じ項目の中では、国が空の項目が先に来ます）。
- 受領確認や応答を返したノードに限らず、テストのすべてのノードを数えます（受領確認は保存されないため、後から参照できません）。ノード数の合計は `summary.node_count` に一致します。別のノードにタスクが再送された場合（`node_busy` の後）、テストを取得した時点でそのタスクが割り当てられているノードを数えます。国の情報がないノード（無効化または削除されたか、所在地がまだ不明な場合）は、`country` が `""` の項目に含めます。
- `summary.finished_at` が設定されていない間（テストが実行中の場合、または停止していてまだクローズされていない場合）に限り、最初のページにのみ含まれます。完了済みのテストには含まれず、`offset` が0より大きいページにも含まれません。イベントストリームに変更はなく、JSONエクスポート（`GET /api/v1/tests/{id}/export?format=json`）に `node_countries` は含まれません。
- ノードIDもアドレスも含まれません。個々のノードが明示されるのは結果のみです。ノードとターゲットの組み合わせごとに一行を表示するページでは、国ごとの行数は `count` と `summary.targets` 内の重複を除いたターゲット数の積です（リクエストで同じターゲットが2回指定されていても、1つとして数えます）。

## スクリプトからのノード追加 {#adding-nodes-from-a-script}

「ノードの管理」スコープを付けたキーでは、インストール用トークンの取得と、自分のノードの変更ができます。それ以外のキーで呼び出すと403（`forbidden`）が返ります。
このキーを持つ人は誰でも、あなたのアカウントにノードを追加し、ノードのパブリックアドレスを確認できるため、必要なキーにだけ付けてください。

1. `POST /api/v1/account/node-tokens` はインストール用トークン（`token`）を返します。使用できるのは1回だけで、`expires_at` まで有効です。`"accept_rules": true` を送信すると、
   [ノードのルール](../nodes/rules)を読んで同意したことになります。
2. ノードを設置するマシンで、トークンを指定して[インストーラー](../nodes/install)を実行します。トークンはノードごとに必要です。
3. `GET /api/v1/account/nodes` は自分のノードの一覧を返します。`PATCH /api/v1/account/nodes/{id}` では、一時停止と再開（`paused`）、
   上限（`limits`）、地区（`district_geoname_id`）を変更できます。このスコープを付けたキーには、一覧に各ノードのパブリックアドレス（`ipv4`、`ipv6`）も返されます。
   ノードの削除はキーではできません。ログインしてマイアカウントで行ってください。

```sh
curl -fsS -X POST https://www.cloud.me/api/v1/account/node-tokens \
  -H "Authorization: Bearer $CMT_API_KEY" -H "Content-Type: application/json" \
  -d '{"accept_rules": true}'
```

メールアドレスの確認が済んでいる必要があります。トークンを取得できるのはアカウントごとに1時間あたり10回までで、超えると429（`rate_limited`）が返ります。
新しいノードの数にも上限があり（ノードのルールを参照）、達すると409（`node_limit`）が返ります。上限は `details.limit` で確認できます。

## エラー {#errors}

エラーには `code`、`message_key`、`details` が含まれます。ウェブサイトでは利用者の言語でメッセージを表示します。プログラムでは `code` を使用してください。

`busy`（503）：一覧の1ページの読み取りに時間がかかりすぎたため、中止されました。`details.retry_after_sec` 秒後（`Retry-After` ヘッダーでも通知されます）に再試行するか、期間を短くしてください。

変更のリクエストに応答が返った時点で、変更は完了しています。ただし、その直後にAPIキーで送信した`GET`は別のセンターに届き、数秒間は変更前の内容を返すことがあります。その場合は、少し待ってからもう一度取得してください。

`invalid_request` では `details.field` が対象の入力を示します。クエリパラメーターは、形式のチェックや日時の範囲で拒否された場合は `query.<名前>`（例：`query.limit`、`query.from`）、カーソルなどの絞り込みパラメーターがサーバー自身のチェックで拒否された場合はパラメーター名そのもの（例：`cursor`）です。パスパラメーターも同様に `path.<名前>` またはパラメーター名そのものです。2つの日時パラメーターの前後関係が正しくないために拒否された場合は、後ろのパラメーターを示します（例：監視グラフの `from` が `to` より前でない場合は `query.to`）。リクエストボディのフィールドは `body.` を付けないボディ内のパス（例：`expires_at`、`selection.node_ids`、`targets[0]`）、ボディ全体の場合は `body` です。パラメーターとボディの日時は `0001-01-01T00:00:00Z` から `9999-12-31T23:59:59Z` までです（v1.5以降。範囲外の場合は、そのフィールドを示す `invalid_request` になります）。

## ノードの混雑 {#busy-nodes}

1ノードが同時に実行できるタスクは最大16件です（ルーターは4件。ノードの運用者は上限をさらに低く設定できます）。

- テストの開始時に、条件に一致するオンラインノードがなければ `no_nodes_available`（503）が、条件に一致するノードがあっても
  すべてが上限に達していれば `nodes_busy`（503）が返ります。`details.retry_after_sec` と `Retry-After` ヘッダーは再試行までの待ち時間を示します。
- センターの3つのリージョンとモニターの実行処理は、計4つの送信元としてそれぞれタスクを送信します。各送信元がほかの送信元の最新タスクを把握できるのは、ノードからの次回報告時（最大25秒後）です。
  その間に複数の送信元がそれぞれ同じノードに上限までタスクを送ると、そのノードには最大で上限の3倍に相当する追加タスクが届くことがあります。
  ノードは上限を超えた分を拒否します（`node_busy`）。拒否されたタスクを再送信するのは、運営側がこの機能をオンにしている場合だけです（既定ではオフ）。オンの場合、有料のランダム選択で各ノードがタスクを1つだけ実行する場合、拒否されたタスクは、
  そのタスクの期限が許す限り、条件に合い、空きのある別のノードに1回だけ再割り当てされます（ユーザー自身のものだと分かっているノードは対象外です）。
  それ以外の場合や、指定したノードまたはユーザー自身のノードの場合は、そのノードからの次回報告で空きが確認できた時点で、同じノードにもう1回送信されます。1つのタスクは合計で最大3回送信されます。
  実行されたタスクだけが利用分として計上されます。それでも拒否されたタスクの結果は `rejected` で、コードは
  `node_busy` です。これらのタスクは利用分として計上されません。
- テストが各ノードに一度に送るタスク数が、ノードの上限を超える場合があります（IPv6対応度のテストでは最大約16件を送り、ルーターが受け付けるのは4件です）。
  この場合、ランダム選択では地域ごとの割り当て枠内で、すべてのタスクを受け付けられるノードから先に選び、枠が埋まらない場合に限り、一部しか受け付けられないノードを選びます。
  こうしたノードは、ランダムに選ばれた場合も明示的に指定された場合も、上限内のタスクを実行し、残りは同じく `node_busy` として拒否します。

## 変更点 {#changes}

暗号化DNSの追加事項（[暗号化DNSテスト](#encrypted-dns-tests)を参照）
- `POST /api/v1/tests` とモニターで、テストの種類として `doh`、`dot`、`doq`（v1.3以降）を指定できます。`TestSummary.kind` と `NodeResult.kind` の値が
  `doh`、`dot`、`doq` になる場合があります。
- 従来はハイジャック検査でのみ設定されていた `NodeResult.verdict` に、`blocked`、`intercepted`、`filtered`、`inconsistent` が追加されます。
  理由コードは `reasons` に格納されます。`NodeResult` に `answer_digest` と `egress`、`TestDetail` に `encdns` が追加されます。
- `NodeResult.error_reason` に `dns_malformed`、`doh_status`、`doh_not_dns` が追加されます。
- 新しいエンドポイントは `GET /api/v1/encdns/resolvers` です。

ウェブサイトとAPIのデフォルト言語が英語になりました。
- `GET /api/v1/tests/{id}/export` の `lang` パラメーター（CSV内のノード名の言語）は、デフォルトが `en` になりました。以前は
  `zh-CN` でした。従来と同じ出力にするには `lang=zh-CN` を指定してください。
- `POST /api/v1/auth/register` と `POST /api/v1/auth/oauth/google/start` の `locale` のデフォルトは `en` になりました。以前は `zh-CN` でした。
- 言語フィールドには、`en`、`zh-CN`、`zh-TW`、`ja`、`ko`、`es`、`ru`、`pt-BR` のいずれかを表記どおりに指定してください。

大陸別のノード選択
- `continent:AS` には中国本土、香港、マカオ、台湾も含まれるようになりました。この値を送信するスクリプトでは、これらの地域のノードも選択されます。
  以前はこれらの地域を除くアジアを指していました（従来と同じ範囲にするには、対象の国を個別に指定してください）。ほかの大陸の指定や `cn`、`hmt`、
  `overseas` は従来どおりです。
- ウェブサイトのノード選択では、大陸、国または地域、中国本土の省の順に指定します。`cn`、`hmt`、
  `overseas` は選択肢から外れました。
- ノードを指定せずにIPv6対応度をテストする場合は、複数の大陸に分散する12ノードを使用します。内訳はアジア4ノード（うち中国本土の2ノードはそれぞれ異なる
  ISPのネットワーク上）、ヨーロッパ3ノード、北米2ノード、南米1ノード、オセアニア1ノード、アフリカ1ノードです。
  従来は中国本土が6ノード、香港・マカオ・台湾が計2ノード、その他の地域が4ノードでした。
- v1.1より前に `continent:AS` を指定して保存されたモニターには、従来のノードの範囲を表す `continent:AS-legacy` が保存されています。PUTで更新するときは、この値を保持できます。
- `selection.isps` は従来どおりです。`other` は中国本土の通信事業者のネットワークに属さないノードを指します（中国本土外のほとんどのノードが該当します）。

BGP情報の追加（[結果に含まれるアドレスのネットワーク](#network-of-the-addresses-in-a-result)を参照）
- `TestDetail` に `bgp` と `bgp_pending` が追加されます。既存のフィールドに変更はありません。

実行中のテストにおけるノードの国（追加のみ。[実行中のテストにおけるノードの国](#node-countries-of-a-running-test)を参照）
- `TestDetail` に `node_countries` が追加されます。終了していないテストの最初のページで、そのテストのノードが各国にいくつあるかを示します。既存のフィールドに変更はありません。
