# 공개 API

웹사이트와 공개 API는 `/api/v1` 아래의 엔드포인트를 공유합니다. 자세한 내용은 [API 참조 문서](./reference)를 확인하세요.

## 인증 {#authentication}

- 내 계정의 "API 키"에서 계정당 최대 5개의 키를 만들 수 있습니다. 키의 전체 값은 한 번만 표시되며
  서버에는 키의 해시가 저장됩니다.
- 권한은 읽기 전용, 테스트 실행, 모니터 및 알림 채널 관리, 노드 관리입니다. 키에 IP 허용 목록을 설정할 수 있습니다.
- 모든 요청에 다음과 같이 키를 포함하세요.

```http
Authorization: Bearer <your API key>
```

API 호출에는 2단계 인증이 필요하지 않습니다. 게스트는 API를 사용할 수 없습니다.

## 명령 세 개로 첫 테스트 실행 {#first-test}

먼저 ‘테스트 실행’ 권한이 있는 키를 만드세요. 1단계의 응답에 테스트의 `id`가 있습니다. `TEST_ID`를 그 값으로 바꾸세요.

```sh
export CMT_API_KEY=cmt_...

# 1. 테스트 시작
curl https://www.cloud.me/api/v1/tests \
  -H "Authorization: Bearer $CMT_API_KEY" -H 'Content-Type: application/json' \
  -d '{"kind": "ping", "targets": ["example.com"],
       "selection": {"regions": ["country:JP"], "count": 5}}'

# 2. 결과를 실시간으로 받기
curl -N https://www.cloud.me/api/v1/tests/TEST_ID/events \
  -H "Authorization: Bearer $CMT_API_KEY"

# 3. 표로 저장
curl -o results.csv 'https://www.cloud.me/api/v1/tests/TEST_ID/export?format=csv' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

각 작업의 필드와 예는 [참조](./reference)에 있습니다.

## 이용 한도 {#quota}

- API와 웹사이트는 5시간 구간과 7일 구간의 포인트를 공유합니다. 두 구간 중 하나라도 포인트가 소진되면 테스트 크레딧을 사용합니다.
- 분당 요청 수도 제한되며 기본값은 60회입니다.
- 한 시간 동안 테스트할 수 있는 [서로 다른 호스트와 포트](../guide/limits)에도 한도가 있습니다. 한도를 넘으면 429 `too_many_hosts` 또는 `too_many_ports`가 반환되며, `details.available_at`은 시작할 수 있는 시각입니다.
- 비밀번호를 재설정하면 모든 API 키가 폐기됩니다. 비밀번호를 변경할 때도 키를 유지하도록 선택하지 않으면 폐기됩니다. 폐기되면 이메일로 알려 드립니다.
- 모든 응답에는 남은 한도 정보를 담은 `X-Quota-5h-Remaining`, `X-Quota-5h-Reset`, `X-Quota-7d-Remaining`, `X-Quota-7d-Reset` 헤더가 포함됩니다.

## 테스트 시작 및 실시간 결과 {#starting-a-test-and-live-results}

1. `POST /api/v1/tests`는 테스트를 시작하고 테스트 ID를 반환합니다.
2. `GET /api/v1/tests/{id}/events`는 SSE로 결과를 스트리밍합니다. 다시 연결할 때는 `Last-Event-ID`를 사용하세요. 연결할 때마다
   저장된 결과를 먼저 다시 전송하므로 `task_id`를 기준으로 중복을 제거하세요.
3. `GET /api/v1/tests/{id}`는 결과를 반환하고 `GET /api/v1/tests/{id}/export?format=csv|json`은 결과를 내보냅니다.
4. `POST /api/v1/tests/{id}/cancel`은 테스트를 중지합니다. 주로 연속 Ping에 사용합니다.

Ping, 연속 Ping, 트레이스라우트, MTR은 주소 계열을 지정하지 않으면 기본적으로 IPv4를 사용합니다. IPv6를 사용하려면 명시적으로 선택하세요.

노드를 선택할 때는 `selection.regions`에 `continent:XX`, `country:XX`(홍콩, 마카오, 대만은 각각 별도 항목),
`cn:<province>` 형식의 값을 지정합니다. 지정한 항목 중 하나라도 일치하는 노드를 사용합니다. 아시아(`continent:AS`)에는 중국 본토, 홍콩, 마카오,
대만이 포함됩니다. 별칭 `cn`(중국 본토), `hmt`(홍콩, 마카오, 대만), `overseas`(그 외 모든 지역)의 의미는
그대로입니다. `continent:AS-legacy`는 v1.1 이전에 저장된 모니터에 나타날 수 있습니다. CN/HK/MO/TW를 제외한 아시아를 뜻하며
이미 설정된 경우에만 유지할 수 있습니다. `selection.isps`에는 중국 본토의 통신사를 지정합니다. `other`는
중국 본토 통신사의 네트워크를 사용하지 않는 노드입니다. 중국 본토 밖의 노드 대부분(본토 통신사 네트워크를 사용하는 본토 밖 노드는
해당 통신사로 분류되며, 이런 경우는 홍콩에서 흔합니다)과 중국 본토에서 다른 네트워크를 사용하는 노드가 여기에 해당합니다.

`selection.networks`(v1.4.1)는 `GET /api/v1/nodes`가 각 노드의 `network`로 반환하는 값을 기준으로 노드를 선택합니다. 이 값은 사업자 대조표에 있는 사업자 ID(`digitalocean`, `vultr`, `hkbn`, `comcast` 등)이거나 `AS<number>`입니다. 후자는 노드 정보의 `NodeInfo.isp`에 사업자가 명시된 AS 중 사업자 대조표에 없거나 관리자가 개별 이름을 붙인 AS를 나타냅니다. `network_kind`는 네트워크 유형을 나타냅니다. 클라우드 사업자(`cloud`)의 노드는 위치와 관계없이 사용합니다. 통신사(`carrier`)의 경우 중국 본토 밖에 있는 노드만 사용하며, 중국 본토에 있는 노드는 `selection.isps`로 선택합니다. `selection.isps`도 함께 지정하면 두 조건 중 하나 이상을 충족하는 노드를 사용합니다. 노드의 네트워크 값은 바뀔 수 있습니다. 관리자가 노드의 AS에 이름을 붙이면 `AS<number>`가 되고, 그 이름을 삭제하면 다시 사업자 ID가 됩니다. 해당 AS가 사업자 대조표에 추가될 때도 값이 사업자 ID로 바뀝니다. 따라서 값은 노드 목록에서 읽고 저장해 두지 마세요. 모니터는 저장 당시의 네트워크 값을 유지합니다(변경 없이 다시 저장하거나 일시 중지 또는 재개할 수 있습니다). 알 수 없는 사업자 ID를 지정하면 `invalid_request` 오류가 반환됩니다. 사업자 대조표에 등재된 AS를 `AS<number>`로 지정해도 요청이 거부되며, `details.reason`에는 `network_is_operator`가, `details.operator`에는 사용할 사업자 ID가 담깁니다. 관리자가 한 사업자의 모든 AS에 개별 이름을 붙인 경우 해당 사업자 ID를 지정한 요청도 거부됩니다. 이 경우 `details.reason`은 `network_renamed`이며, 사용할 `AS<number>` 값은 `details.networks`에 담깁니다. `broad_only`가 설정된 노드는 현재 범위가 넓은 선택에만 사용됩니다. `cn:<province>`, `selection.isps`, `selection.networks`, `selection.node_ids` 또는 `selection.reuse_test_id`를 기준으로 선택할 때는 사용되지 않습니다. `kinds`가 설정된 노드는 나열된 작업 유형만 받습니다. 운영자가 작업 유형을 제한했거나 새 노드여서 `http`, `dns`, `tcping`, `ping`만 받는 경우입니다. 테스트에 노드가 받지 않는 유형의 작업이 하나라도 포함되어 있으면 해당 노드는 사용되지 않습니다. `cdn`에는 `dns`와 `http`가, `hijack`에는 `dns`, `pollution_probe`, `http`가 필요합니다. `tls`에는 `tls`와 `http`가, `ipv6check`에는 `dns`, `http`, `ping`이 필요합니다. `kinds`가 없는 노드는 모든 작업 유형을 받습니다. 이 필드들을 인식하지 못하는 클라이언트는 이를 무시하고 요청에 `selection.networks`를 포함하지 않습니다.

## 암호화 DNS 테스트 {#encrypted-dns-tests}

`kind`가 `doh`(HTTPS를 통한 DNS), `dot`(TLS를 통한 DNS) 또는 `doq`(QUIC을 통한 DNS)이면 리졸버에 질의합니다. [도구 가이드](../guide/tools#encrypted-dns)에서
측정 항목과 각 판정의 의미를 확인할 수 있습니다. 테스트 대상은 리졸버이며, DoH는 `https://` URL로, DoT와 DoQ는 `host[:port]`
형식으로 지정합니다(기본 포트는 853). 일괄 테스트에는 리졸버를 여러 개 지정하고 비교 테스트에는 두 개를 지정합니다.

```json
{"kind": "doh", "mode": "batch",
 "targets": ["https://dns.example.com/dns-query", "https://doh.example.net/dns-query"],
 "params": {"name": "example.com", "type": "AAAA", "count": 3, "method": "post", "http_version": "auto"}}
```

- `params`는 에이전트 프로토콜 스키마 `params-doh.json`과 `params-dot.json`을 따릅니다. `name`, `type`(기본값은 `A`이며
  `HTTPS`, `SVCB`, `DS`, `DNSKEY`도 지원), `count`(1–5, 기본값 2), `do`, `cd`, `nsid`, `padding`(네 항목 모두 기본적으로 꺼짐),
  `timeout_ms`(1000–15000, 기본값 10000)를 받습니다. `doh`는 `method`(`post`가 기본값이며 `get` 또는 `json`도 가능),
  `http_version`(`auto`, `1.1`, `2`, `3` 중 하나이며 `3`은 HTTP/3을 지원하는 노드에서만 사용 가능), `resolve_ip`도 받습니다. `dot`와 `doq`는 `tls_name`도 받습니다.
- `"recursion": true`를 지정하면 캐시를 사용하지 않는 전체 재귀 모드가 켜집니다. 각 노드는 `name`의 값을 대체하는 일회용 이름을 질의합니다. 이 설정은
  중앙 시스템이 적용 여부를 결정하며, 노드에는 플래그가 전달되지 않습니다. 서버가 이 모드를 제공하지 않으면
  `invalid_request`로 응답하며 `details.reason`은 `recursion_unavailable`입니다(제공 여부는 `GET /api/v1/encdns/resolvers`에서
  확인할 수 있습니다). 모니터에서는 이 모드를 사용할 수 없습니다.
- `name`은 DNS 테스트 대상과 같은 규칙을 따르며, 사이트 소유자의 옵트아웃도 적용됩니다.
- 비공개 리졸버는 공식 노드에서만 테스트하며, 이 경우 테스트 요약에 `official_only: true`가 포함됩니다. 경로에
  계정 ID나 토큰이 있거나 추가 쿼리 매개변수가 있는 DoH URL이 여기에 해당합니다. DoH, DoT 또는 DoQ의 호스트(또는 `tls_name`)가
  리졸버 서비스의 계정별 도메인 아래에 있거나 첫 번째 레이블이 토큰(16자리 이상의 16진수, UUID 또는 문자와 숫자를 섞은 20자 이상의 문자열)처럼 보이는 경우도 해당합니다.
- `result`는 `result-doh.json` / `result-dot.json` 형식을 따릅니다. 테스트 지연 시간은 `timing.cold_ms`로,
  핸드셰이크를 포함한 첫 질의에 걸린 시간입니다. `error_reason`에 `dns_malformed`(응답이 보낸 질의에 대한 DNS 메시지가 아님),
  `doh_status`(HTTP 상태 코드가 200이 아님. 리디렉션도 포함), `doh_not_dns`(상태 코드는 200이지만
  본문이 DNS 응답이 아님. 흔히 차단 페이지가 반환됨)가 추가됩니다. `NXDOMAIN`과 같은 rcode는 유효한 테스트 결과로 처리합니다.
- `verdict`는 `ok`, `blocked`, `intercepted`, `filtered`, `inconsistent` 중 하나이며, 사유 코드는 `reasons`에 기록됩니다(UI 문구는
  `encdnsReason.<code>`). `port_refused`, `ip_timeout`, `conn_reset`(TLS 시작 전 연결 재설정, 1.3.1부터), `sni_reset`(TLS 서버 이름을 전송한 후 연결 재설정), `http_blocked`는 차단 사유이며, `cert_untrusted`와
  `cert_unknown_key`는 가로채기 사유입니다. `ede_blocked`, `nxdomain_vs_baseline`, `sinkhole_answer`는 필터링 사유이며,
  `outside_baseline`은 불일치 사유입니다. `ok`는 응답을 대조해 일치함을 확인했다는 뜻입니다. 확인할 수 없는 응답(레코드 유형에 대한
  기준이 없거나 응답이 비어 있거나 SERVFAIL인 경우)에는 `verdict`가 없습니다. 에이전트 1.3.0부터는 두 가지
  `blocked` 사유가 노드에서 리졸버의 호스트 이름을 직접 조회한 결과(`result.bootstrap_class`)에 따라 추가됩니다.
  `dns_poisoned`는 사설 주소가 반환되었거나 리졸버의 네트워크에 속하지 않는 공인 주소가 반환된 뒤 연결에 실패한 경우입니다.
  프록시가 가짜 IP로 사용하는 198.18.0.0/15 대역의 주소가 반환되면 판정이 없습니다. `dns_failed`는 해당 노드에서 NXDOMAIN 또는 SERVFAIL이
  반환되었고 다른 네트워크의 노드는 응답을 받은 경우입니다.
- TLS 세션 검증에 실패하면 `result.tls.certs[]`에는 `not_before`와 `not_after`만 남습니다(`subject`와
  `issuer`는 비어 있고 `sans`는 없습니다). `verify_error`와 `leaf_spki`는 유지됩니다.
- `answer_digest`는 노드의 응답이 속한 그룹입니다. 전체 재귀에서만 제공되는 `egress`는 리졸버가 이 노드를 위해 보낸 질의가
  어디에서 서비스의 권한 DNS 서버에 도달했는지 `asn`, `country_code`, `region_code`, `city_geoname_id`로 나타냅니다. 질의가
  노드 자체의 네트워크에서 들어온 경우에는 `hidden: true`만 제공됩니다. 주소는 제공하지 않습니다.
- `GET /api/v1/tests/{id}`는 테스트의 전체 결과를 리졸버별로 요약한 `encdns.targets[]`를 추가로 반환합니다. `nodes`,
  `answered`, `median_cold_ms`와 `median_reused_ms`(각각 값이 없으면 -1), `checked`(확인할 수 있었던 응답 수),
  `consistent`(그중 일치한 응답 수), `verdicts`와 `reasons`(건수), `alt_svc_h3`, `health_score`(표시 전용),
  `recursion`, `answer_groups[]`(`digest`, `rcode`, `answers`(정렬된 `"TYPE data"` 형식의 문자열 최대 20개),
  `nodes`)가 포함됩니다.
- `GET /api/v1/encdns/resolvers`는 웹사이트에서 사전 설정으로 제공하는 공개 리졸버 목록을 반환합니다. 응답의 `recursion`은
  전체 재귀 모드의 사용 가능 여부를 나타냅니다.

## 결과에 포함된 주소의 네트워크 {#network-of-the-addresses-in-a-result}

완료된 테스트의 `GET /api/v1/tests/{id}` 응답과 JSON 내보내기에 `bgp`가 추가됩니다. 이 필드에는 결과에 포함된
공인 주소(경로의 홉, 해석된 주소, DNS 응답, CDN 노드, IPv6 준비도 검사 보고서의 레코드)의 네트워크 정보가 담깁니다.
이 정보는 테스트 완료 시점에 bgp.cloud.me가 파악한 내용입니다. 테스트와 함께 저장되므로 공유 링크와 기록에서도
처음 조회했을 때와 같은 정보가 표시됩니다. 새 필드만 추가되며 기존 필드는 그대로입니다.

- `bgp.ips`는 주소를 해당 경로에 매핑합니다. 주소는 정규화된 텍스트로 표기하며, IPv4 매핑 IPv6 주소는 IPv4 형식으로 표기합니다.
  경로에는 `asn`, `prefix`, `country`와 `rpki_status`(`valid`, `invalid` 또는 `not_found`, 상태를 알 수 없으면 생략)가 포함됩니다.
- `bgp.asns`는 AS 번호(십진수 문자열)를 해당 AS의 이름에 매핑합니다. 한 AS에 주소가 몇 개 있든 `as_name`과 `as_name_i18n`(언어별 이름)은 한 번만 기록됩니다.
  언어 L로 이름을 표시하려면 `as_name_i18n[L]`을 사용하세요. 값이 없으면 `as_name_i18n.en`을, 그 값도 없으면 `as_name`을 사용하세요.
- `bgp.ips`에 없는 주소에는 정보가 없습니다(사이트에서 해당 주소를 라우팅하지 않거나 사이트에 질의할 수 없었던 경우).
  그 주소에 대해서는 아무것도 표시하지 마세요.
- 정보는 테스트가 끝난 뒤 약 30초 이내(보통 몇 초 이내)에 추가됩니다. 정보가 추가되기를 기다리는 동안 `bgp_pending`은 `true`입니다.
  이는 테스트가 모니터 실행에 해당하지 않고 최근 한 시간 이내에 완료되었으며, 정보가 아직 기록되지 않았음을 뜻합니다.
  `bgp_pending`은 완료된 테스트(`summary.finished_at`이 설정된 테스트)에서만 의미가 있습니다.
  이때는 `bgp_pending`이 `true`인 동안 약 2초마다 테스트를 다시 가져오되, 약 1분(약 30회)이 지나도 여전히 `true`이면
  다시 가져오기를 중단하고 지금까지 가져온 내용을 표시한 뒤, 사용자가 새로고침할 때만 다시 확인하세요.
  값이 `false`이거나 필드가 없으면 이 정보를 얻기 위해 테스트를 다시 가져오지 마세요. `bgp.ips`에 없는 주소에는 정보가 없으며,
  "불러오는 중"과 같은 임시 문구를 표시하지 마세요.
- 모니터 실행에는 BGP 정보가 제공되지 않습니다. `bgp`는 없으며 `bgp_pending`은 항상 `false`입니다.

## 실행 중인 테스트의 노드 국가 {#node-countries-of-a-running-test}

아직 끝나지 않은 테스트에 대해 `GET /api/v1/tests/{id}` 요청을 보내면 `node_countries`가 응답의 첫 페이지(`offset` 0)에 추가됩니다. 이 필드는 국가별로 해당 테스트의 노드가 몇 개인지 나타내므로 테스트 실행 중에 열린 페이지에서 첫 결과가 도착하기 전에 국가별 행을 배치할 수 있습니다. 이번 변경에서는 새 필드만 추가하고 기존 필드는 유지합니다.

- 각 항목의 형식은 `{"country": "JP", "count": 12}`입니다. `country`는 `NodeInfo.country_code`의 코드를 대문자로 표기한 값(`CN`은 중국 본토를 뜻하며 `HK`, `MO`, `TW`는 각각 별도로 구분됩니다)이고, `count`는 그 국가에 있는 해당 테스트의 노드 수입니다. 항목은 `count`의 내림차순으로, 그다음 `country` 순으로 정렬됩니다(`count`가 같은 항목 중에서는 국가 값이 비어 있는 항목이 먼저 옵니다).
- 수신을 확인했거나 응답한 노드를 포함해 테스트의 모든 노드를 집계합니다(수신 확인은 저장되지 않으므로 나중에 조회할 수 없습니다). 각 항목의 수를 합하면 `summary.node_count`가 됩니다. 다른 노드로 다시 전송된 작업(`node_busy` 이후)은 테스트 조회 시점에 그 작업이 배정되어 있는 노드로 집계됩니다. 국가가 없는 노드(비활성화되었거나 제거되었거나 아직 위치를 알 수 없는 경우)는 `country` 값이 `""`인 항목에 집계됩니다.
- 이 필드는 `summary.finished_at`이 없는 동안(테스트가 실행 중이거나 중지된 뒤 아직 닫히지 않은 경우) 첫 페이지에만 포함됩니다. 완료된 테스트의 응답과 `offset`이 0보다 큰 모든 페이지에는 이 필드가 없습니다. 이벤트 스트림은 기존 동작을 유지하며, JSON 내보내기(`GET /api/v1/tests/{id}/export?format=json`)에는 `node_countries`가 포함되지 않습니다.
- 이 필드에는 노드 ID와 주소가 포함되지 않습니다. 노드는 결과에만 명시됩니다. 노드와 대상의 조합마다 한 행을 표시하는 페이지에서 한 국가에 해당하는 행 수는 `count`에 `summary.targets`의 서로 다른 대상 수를 곱한 값입니다(요청에서 같은 대상을 두 번 지정해도 하나로 셉니다).

## 스크립트로 노드 추가 {#adding-nodes-from-a-script}

"노드 관리" 권한이 있는 키로 설치 토큰을 받고 내 노드를 변경할 수 있습니다. 다른 키로 호출하면 403(`forbidden`)이 반환됩니다.
이 키를 가진 사람은 누구나 내 계정에 노드를 추가하고 노드의 공인 주소를 볼 수 있으므로 꼭 필요한 키에만 권한을 부여하세요.

1. `POST /api/v1/account/node-tokens`는 설치 토큰(`token`)을 반환합니다. 토큰은 한 번만 사용할 수 있으며 `expires_at`까지 유효합니다. `"accept_rules": true`를 보내면
   [노드 규칙](../nodes/rules)을 읽고 동의한 것으로 간주됩니다.
2. 노드를 설치할 컴퓨터에서 토큰을 지정해 [설치 스크립트](../nodes/install)를 실행합니다. 노드마다 토큰이 하나씩 필요합니다.
3. `GET /api/v1/account/nodes`는 내 노드 목록을 반환합니다. `PATCH /api/v1/account/nodes/{id}`로 노드를 일시 중지하거나 재개하고(`paused`)
   한도(`limits`)와 세부 지역(`district_geoname_id`)을 변경할 수 있습니다. 이 권한이 있는 키에는 목록에 각 노드의 공인 주소(`ipv4`, `ipv6`)도 표시됩니다.
   키로는 노드를 삭제할 수 없습니다. 로그인한 뒤 내 계정에서 삭제하세요.

```sh
curl -fsS -X POST https://www.cloud.me/api/v1/account/node-tokens \
  -H "Authorization: Bearer $CMT_API_KEY" -H "Content-Type: application/json" \
  -d '{"accept_rules": true}'
```

이메일 주소가 인증되어 있어야 합니다. 계정당 토큰을 시간당 10번까지 요청할 수 있으며, 초과하면 429(`rate_limited`)가 반환됩니다.
새 노드 수에도 한도가 있습니다(노드 규칙 참조). 한도에 도달하면 409(`node_limit`)가 반환되고 한도는 `details.limit`에 표시됩니다.

## 오류 {#errors}

오류 응답에는 `code`, `message_key`, `details`가 포함됩니다. 웹사이트는 사용자의 언어로 오류 메시지를 표시합니다. 프로그램에서는 `code`를 사용하세요.

`busy`(503): 목록의 한 페이지를 읽는 데 시간이 너무 오래 걸려 중단되었습니다. `details.retry_after_sec`초 후(`Retry-After` 헤더로도 전달됩니다) 다시 시도하거나 기간을 줄이세요.

변경 요청에 응답이 오면 변경은 이미 적용된 것입니다. 다만 그 직후 API 키로 보낸 `GET`은 다른 센터로 전달되어 몇 초 동안 변경 전 내용을 보여 줄 수 있으니, 이 경우 잠시 후 다시 읽으세요.

`invalid_request`는 `details.field`로 문제가 된 입력을 알려 줍니다. 쿼리 매개변수는 형식 검사나 시각 범위에서 거부되면 `query.<이름>`(예: `query.limit`, `query.from`), 커서 등 필터 매개변수가 서버 자체 검사에서 거부되면 매개변수 이름 그대로(예: `cursor`)입니다. 경로 매개변수도 마찬가지로 `path.<이름>` 또는 매개변수 이름 그대로입니다. 두 시각 매개변수의 앞뒤 관계가 맞지 않아 거부되면 뒤쪽 매개변수를 가리킵니다(예: 모니터 차트에서 `from`이 `to`보다 이르지 않으면 `query.to`). 요청 본문의 필드는 `body.` 접두사 없이 본문 안의 경로(예: `expires_at`, `selection.node_ids`, `targets[0]`), 본문 전체가 문제일 때는 `body`입니다. 매개변수와 본문의 시각은 `0001-01-01T00:00:00Z`부터 `9999-12-31T23:59:59Z`까지만 받습니다(v1.5부터. 범위를 벗어나면 해당 필드를 가리키는 `invalid_request`가 반환됩니다).

## 노드 처리 한도 {#busy-nodes}

노드는 동시에 최대 16개의 작업을 실행할 수 있습니다(라우터는 최대 4개). 노드 운영자는 한도를 더 낮게 설정할 수 있습니다.

- 테스트 시작 시 조건에 맞는 온라인 노드가 없으면 `no_nodes_available`(503)을, 조건에 맞는 온라인 노드가 모두 처리 한도에 도달했으면
  `nodes_busy`(503)을 반환합니다. `details.retry_after_sec`와 `Retry-After` 헤더에서 재시도 시점을 확인할 수 있습니다.
- 중앙 시스템의 세 리전에서 각각 작업을 보내고 모니터를 실행할 때도 별도로 작업을 보냅니다. 이 네 곳은 서로가 새로 보낸 작업을
  노드의 다음 보고가 들어와야 확인할 수 있으며, 보고까지 최대 25초가 걸립니다. 그 사이 여러 곳에서 같은 노드의 한도를 채우면
  노드는 한도의 최대 3배에 해당하는 작업을 추가로 받을 수 있으며, 초과 작업은 거부합니다(`node_busy`). 거부된 작업은 운영자가 이 기능을 켠 경우에만 재전송합니다(기본값은 꺼짐). 켜져 있으면 유료 무작위 선택에서
  각 노드가 작업을 하나만 실행하는 경우, 거부된 작업은 작업의 기한이 허용하는 한 조건에 맞고 여유가 있는 다른 노드에 한 번만
  재배정됩니다(사용자 소유로 확인된 노드는 제외합니다). 그 밖의 경우나 지정된 노드 또는 사용자 소유 노드의 경우에는 해당 노드의
  다음 보고에서 여유가 확인되면 같은 노드에 작업을 한 번 더 보냅니다. 작업 하나당 총 세 번까지 보냅니다. 실행된 작업만 과금됩니다. 그래도 거부된 작업의 결과는
  `rejected`이며 코드는 `node_busy`입니다. 이 작업은 과금되지 않습니다.
- 테스트가 각 노드에 한 번에 보내는 작업 수가 노드의 처리 한도를 넘는 경우가 있습니다(IPv6 준비도 검사는 최대 약 16개를 보내고
  라우터는 4개를 받습니다). 이 경우 무작위 선택에서는 위치별 노드 배정 수 안에서 모든 작업을 받을 수 있는 노드를 먼저 고르고, 자리가 남을 때만
  처리 한도가 부족한 노드를 고릅니다. 이런 노드는 무작위로 선택되든 직접 지정되든 한도 내의 작업만 실행하고 나머지 작업은 마찬가지로 `node_busy`로 거부합니다.

## 변경 사항 {#changes}

암호화 DNS 지원 추가([암호화 DNS 테스트](#encrypted-dns-tests) 참조)
- `POST /api/v1/tests`와 모니터는 테스트 유형으로 `doh`, `dot`와 v1.3부터 `doq`를 받습니다. `TestSummary.kind`와 `NodeResult.kind`는
  `doh`, `dot` 또는 `doq`일 수 있습니다.
- `NodeResult.verdict`에 `blocked`, `intercepted`, `filtered`, `inconsistent`가 추가되었습니다(이전에는 하이재킹 검사에서만
  값이 설정되던 필드). 사유 코드는 `reasons`에 있습니다. `NodeResult`에는 `answer_digest`와 `egress`가, `TestDetail`에는 `encdns`가 추가되었습니다.
- `NodeResult.error_reason`에 `dns_malformed`, `doh_status`, `doh_not_dns`가 추가되었습니다.
- `GET /api/v1/encdns/resolvers` 엔드포인트가 추가되었습니다.

웹사이트와 API의 기본 언어가 영어로 변경되었습니다.
- `GET /api/v1/tests/{id}/export`의 `lang` 매개변수(CSV에 들어가는 노드 이름의 언어)는 이제 기본값이 `en`입니다. 이전 기본값은
  `zh-CN`이었습니다. 이전과 같은 출력을 받으려면 `lang=zh-CN`을 전달하세요.
- `POST /api/v1/auth/register`와 `POST /api/v1/auth/oauth/google/start`의 `locale` 기본값이 `en`으로 변경되었습니다(이전 기본값은 `zh-CN`).
- 언어 필드에는 `en`, `zh-CN`, `zh-TW`, `ja`, `ko`, `es`, `ru`, `pt-BR`만 사용할 수 있으며 대소문자까지 정확히 일치해야 합니다.

대륙별 노드 선택
- `continent:AS`는 이제 중국 본토, 홍콩, 마카오, 대만을 포함합니다. 이 값을 보내는 스크립트는 해당 지역의 노드도 받습니다.
  이전에는 이 지역들을 제외한 아시아를 뜻했습니다(이전 범위를 유지하려면 국가를 지정하세요). 다른 대륙과 `cn`, `hmt`,
  `overseas`의 범위는 그대로입니다.
- 웹사이트에서 노드를 선택할 때는 대륙을 먼저 고른 뒤 국가 또는 지역을 고릅니다. 중국 본토의 경우 이어서 성을 고릅니다.
  `cn`, `hmt`, `overseas`는 더 이상 제공하지 않습니다.
- 노드 선택 조건을 지정하지 않은 IPv6 준비도 검사는 여러 대륙에 분산된 노드 12개를 사용합니다. 아시아 4개(이 중 중국 본토의 2개는 서로 다른
  ISP 사용), 유럽 3개, 북아메리카 2개, 남아메리카 1개, 오세아니아 1개, 아프리카 1개입니다. 이전에는 중국 본토 6개, 홍콩·마카오·대만
  2개, 그 외 지역 4개를 사용했습니다.
- v1.1 이전에 `continent:AS`로 저장된 모니터는 `continent:AS-legacy`를 저장해 기존 노드 범위를 유지합니다. PUT 요청에서도 이 값을 유지할 수 있습니다.
- `selection.isps`의 동작은 그대로입니다. `other`는 중국 본토 통신사의 네트워크를 사용하지 않는 노드(중국 본토 밖의 노드 대부분)를 뜻합니다.

BGP 정보 추가([결과에 포함된 주소의 네트워크](#network-of-the-addresses-in-a-result) 참조)
- `TestDetail`에 `bgp`와 `bgp_pending`이 추가되었습니다. 기존 필드는 그대로입니다.

실행 중인 테스트의 노드 국가(필드 추가, [실행 중인 테스트의 노드 국가](#node-countries-of-a-running-test) 참조)
- `TestDetail`에 `node_countries`가 추가되었습니다. 아직 끝나지 않은 테스트의 첫 페이지에서 해당 테스트의 국가별 노드 수를 나타냅니다. 기존 필드는 유지됩니다.
