# 开放 API

网页和开放 API 用的是同一套接口，路径前缀 `/api/v1`，规范文件见[接口参考](./reference)。

## 认证

- 在会员中心「API Key」里创建，每人最多 5 个；只在创建时完整显示一次，服务器只存哈希。
- 权限可选：只读、发起测试、管理监控和通知渠道、管理节点；可以绑定 IP 白名单。
- 请求时带上：

```http
Authorization: Bearer <你的 API Key>
```

调用 API 不需要两步验证。游客不能使用 API。

## 三条命令完成第一次测试 {#first-test}

先创建一个带「发起测试」权限的 API Key。第 1 步会返回测试的 `id`，用它替换 `TEST_ID`。

```sh
export CMT_API_KEY=cmt_...

# 1. 发起测试
curl https://www.cloud.me/api/v1/tests \
  -H "Authorization: Bearer $CMT_API_KEY" -H 'Content-Type: application/json' \
  -d '{"kind": "ping", "targets": ["example.com"],
       "selection": {"regions": ["country:JP"], "count": 5}}'

# 2. 实时接收结果
curl -N https://www.cloud.me/api/v1/tests/TEST_ID/events \
  -H "Authorization: Bearer $CMT_API_KEY"

# 3. 保存为表格
curl -o results.csv 'https://www.cloud.me/api/v1/tests/TEST_ID/export?format=csv' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

每个接口的字段和示例见[接口参考](./reference)。

## 额度

- 与网页共用 5 小时和 7 天两个窗口的点数；任一窗口用完后改扣测速积分。
- 另有每分钟请求数限制，默认 60 次。
- 一小时内能测的[不同主机和端口](../guide/limits)也有上限，超过时返回 429 `too_many_hosts` 或 `too_many_ports`，`details.available_at` 是可以开始的时间。
- 重设密码后，全部 API Key 都会失效；修改密码后也会，除非你选择保留。我们会发邮件通知。
- 每个响应都带剩余额度：`X-Quota-5h-Remaining`、`X-Quota-5h-Reset`、`X-Quota-7d-Remaining`、`X-Quota-7d-Reset`。

## 发起测试和实时结果

1. `POST /api/v1/tests` 发起测试，响应里有测试编号。
2. `GET /api/v1/tests/{id}/events` 是 SSE 实时结果；断线后带上 `Last-Event-ID` 续传，每次连接会先重放已经落库的结果，按 `task_id` 去重。
3. `GET /api/v1/tests/{id}` 查询结果，`GET /api/v1/tests/{id}/export?format=csv|json` 导出。
4. `POST /api/v1/tests/{id}/cancel` 停止测试（持续 PING 主要靠它）。

PING、持续 PING、路由追踪和 MTR 没写地址族时默认 IPv4，要测 IPv6 请显式选择。

节点范围（`selection.regions`）：`continent:XX`、`country:XX`（香港、澳门、台湾各自单列）和 `cn:<省份>`，节点符合其中任意一项就会被选中。亚洲（`continent:AS`）包括中国大陆、香港、澳门和台湾。别名 `cn`（中国大陆）、`hmt`（港澳台）和 `overseas`（其余地方）含义不变。`continent:AS-legacy` 可能出现在 v1.1 之前保存的监控上，表示不含中国大陆和港澳台的亚洲，只能保留，不能新设。`selection.isps` 填中国大陆的运营商；`other` 是没有中国大陆运营商的节点：中国大陆以外的大多数节点（境外节点在中国大陆运营商的网络里时算那家运营商，常见于香港），以及中国大陆其他网络的节点。

`selection.networks`（v1.4.1）按节点显示的网络选点，`GET /api/v1/nodes` 里每个节点的 `network` 就是这个值：运营商对照表里的运营商 ID（例如 `digitalocean`、`vultr`、`hkbn`、`comcast`），或者对节点信息里带运营商（`NodeInfo.isp`）的 AS 填 `AS<号>`：对照表没有收录的 AS，或者管理员单独命名过的 AS。`network_kind` 说明种类：云服务商（`cloud`）的节点不限地区，网络运营商（`carrier`）的节点只取中国大陆以外的（中国大陆节点用 `selection.isps` 选）。和 `selection.isps` 同时填时，节点满足任一即可。节点的网络会变：管理员给它的 AS 起名后变成 `AS<号>`，删掉这个名字后又变回运营商 ID；对照表收录这个 AS 后变成运营商 ID。所以请从节点列表读取，不要长期保存；监控会保留保存时的 networks（原样保存、暂停和恢复都可以）。未知的运营商 ID 会被拒绝（`invalid_request`）；对照表已收录的 AS 写成 `AS<号>` 也会被拒绝（`details.reason` 为 `network_is_operator`，`details.operator` 给出应改用的 ID）；管理员把一个运营商的各个 AS 都单独命名后，这个运营商 ID 也会被拒绝（`details.reason` 为 `network_renamed`，`details.networks` 给出应改用的 `AS<号>`）。带 `broad_only` 的节点暂时只接受大范围的选点：按 `cn:<省份>`、`selection.isps`、`selection.networks`、`selection.node_ids` 或 `selection.reuse_test_id` 选点时不会用到它。带 `kinds` 的节点只接收列出的任务类型（托管者限制了类型，或者它是新节点，暂时只接收 `http`、`dns`、`tcping` 和 `ping`），测试里只要有别的任务类型就不会用到它（`cdn` 需要 `dns` 和 `http`；`hijack` 需要 `dns`、`pollution_probe` 和 `http`；`tls` 需要 `tls` 和 `http`；`ipv6check` 需要 `dns`、`http` 和 `ping`）；不带 `kinds` 的节点接收全部类型。不认识这些字段的客户端忽略即可，请求里不填 `selection.networks`。

## 加密 DNS 测试

`kind` 为 `doh`（DNS over HTTPS）、`dot`（DNS over TLS）或 `doq`（DNS over QUIC）时测的是解析器；测什么、怎么判定见[各工具和参数](../guide/tools#encrypted-dns)。目标是解析器：DoH 填 `https://` 网址，DoT 和 DoQ 填 `主机[:端口]`（端口默认 853）。批量测试可以填多个解析器，对比测试填两个。

```json
{"kind": "doh", "mode": "batch",
 "targets": ["https://dns.example.com/dns-query", "https://doh.example.net/dns-query"],
 "params": {"name": "example.com", "type": "AAAA", "count": 3, "method": "post", "http_version": "auto"}}
```

- `params`（节点通信协议的 `params-doh.json` 和 `params-dot.json`）：`name`、`type`（默认 `A`，另有 `HTTPS`、`SVCB`、`DS`、`DNSKEY`）、`count` 1–5（默认 2）、`do`、`cd`、`nsid`、`padding`（默认都关）、`timeout_ms` 1000–15000（默认 10000）；`doh` 另有 `method`（`post` 默认、`get` 或 `json`）、`http_version`（`auto`、`1.1`、`2` 或 `3`；`3` 只在支持 HTTP/3 的节点上跑）和 `resolve_ip`；`dot` 另有 `tls_name`。
- `"recursion": true` 打开全程递归（不走缓存）：每个节点查询一个一次性域名，而不是 `name`。这一项由中心处理，节点看不到；服务器没有提供这个模式时报错 `invalid_request`，`details.reason` 为 `recursion_unavailable`（是否提供见 `GET /api/v1/encdns/resolvers`）。监控不能用。
- `name` 和 DNS 测试的目标一样要过目标规则，包括站长的「不被测」申请。
- 私人专用的解析器只派给官方节点，测试概要里 `official_only` 为 `true`：路径里带账号编号或令牌、或者带额外查询参数的 DoH 网址，以及主机（或 `tls_name`）落在解析器服务按账号分配的域名下、或者第一级标签像令牌（16 位以上十六进制、UUID，或 20 位以上字母数字混排）的 DoH、DoT 或 DoQ。
- 结果：`result` 的结构见 `result-doh.json` / `result-dot.json`；测试的延迟取 `timing.cold_ms`，即含握手的首次查询。`error_reason` 新增 `dns_malformed`（回的不是对应这次查询的 DNS 报文）、`doh_status`（HTTP 状态码不是 200，跳转也算）和 `doh_not_dns`（状态码 200，但正文不是 DNS 答案，常见于拦截页）。`NXDOMAIN` 这类响应码是结果，不算失败。
- `verdict`：`ok`、`blocked`、`intercepted`、`filtered` 或 `inconsistent`，原因码在 `reasons` 里（界面文案 `encdnsReason.<code>`）：`port_refused`、`ip_timeout`、`conn_reset`（TLS 之前连接被重置，1.3.1 起）、`sni_reset`（发出 TLS 服务器名后被重置）、`http_blocked`（疑似拦截）；`cert_untrusted`、`cert_unknown_key`（疑似中间人）；`ede_blocked`、`nxdomain_vs_baseline`、`sinkhole_answer`（解析器过滤）；`outside_baseline`（答案不一致）。`ok` 表示答案核对过且一致；没法核对的答案（记录类型没有基准、空答案、SERVFAIL）没有 `verdict`。节点程序 1.3.0 起，`blocked` 还有两个原因来自节点自己解析解析器主机名的结果（`result.bootstrap_class`）：`dns_poisoned`（被解析到私网地址，或解析到不属于该解析器网络的公网地址、随后连不上；解析到 198.18.0.0/15 这种代理的假地址不判定）和 `dns_failed`（这里 NXDOMAIN 或 SERVFAIL，而其他网络的节点拿到了应答）。
- TLS 连接验证不通过时，`result.tls.certs[]` 只保留 `not_before` 和 `not_after`（`subject`、`issuer` 为空，没有 `sans`）；`verify_error` 和 `leaf_spki` 保留。
- `answer_digest`：这个节点的答案属于哪一组。`egress`（只在全程递归时有）：解析器为这个节点发出的查询从哪里到达我们的权威服务器，给出 `asn`、`country_code`、`region_code` 和 `city_geoname_id`；出口在节点自己的网络里时只有 `hidden: true`。不会给出 IP 地址。
- `GET /api/v1/tests/{id}` 新增 `encdns.targets[]`，按解析器汇总这次测试的全部结果：`nodes`、`answered`、`median_cold_ms` 和 `median_reused_ms`（没有时为 -1）、`checked`（能核对的答案数）和其中一致的 `consistent`、`verdicts` 和 `reasons`（计数）、`alt_svc_h3`、`health_score`（只用于展示）、`recursion`，以及 `answer_groups[]`（`digest`、`rcode`、排好序的 `"TYPE data"` 格式字符串 `answers`，最多 20 条，以及 `nodes`）。
- `GET /api/v1/encdns/resolvers` 列出网页上作为预设的公共解析器，`recursion` 表示全程递归模式是否可用。

## 结果里的 IP 地址网络信息 {#network-of-the-addresses-in-a-result}

测试完成后，`GET /api/v1/tests/{id}`（以及 JSON 导出）会多一个 `bgp`：结果里公网 IP 地址（路由跳点、解析出的 IP 地址、DNS 答案、CDN 节点，以及 IPv6 支持度检测报告里的记录）在测试完成时 bgp.cloud.me 所知道的网络信息。它和测试存在一起，所以分享链接和历史记录里看到的与第一次打开时一样。这次只是新增：已有字段都没有变。

- `bgp.ips`：IP 地址（规范写法；IPv4 映射的 IPv6 地址按其 IPv4 形式）→ 它所在的路由：`asn`、`prefix`、`country`、`rpki_status`（`valid`、`invalid` 或 `not_found`；不知道时没有这一项）。
- `bgp.asns`：AS 号（十进制字符串）→ 这个 AS 的名称，不管有多少个 IP 地址属于它都只写一次：`as_name` 和按语言的 `as_name_i18n`。要显示语言 L 的名称：取 `as_name_i18n[L]`，没有就取 `as_name_i18n.en`，再没有就取 `as_name`。
- 不在 `bgp.ips` 里的 IP 地址没有网络信息（bgp 站不路由它，或没能查到）：什么都不显示。
- 信息在测试完成后补上，约 30 秒内完成（通常几秒）。还在补的时候 `bgp_pending` 为 `true`：测试已完成、不是监控运行、一小时内完成，而且信息还没写入。`bgp_pending` 只对已完成的测试有意义（`summary.finished_at` 有值）。它是 `true` 时约每 2 秒再取一次测试，但约一分钟（约 30 次）后仍是 `true` 就停止轮询，显示已有的内容，等用户刷新页面时再看。它是 `false`（没有这个字段）时不要再为它取：不在 `bgp.ips` 里的 IP 地址就是没有信息，也不要显示「加载中」之类的占位。
- 监控运行永远没有 BGP 信息：没有 `bgp`，`bgp_pending` 永远是 `false`。

## 进行中测试的节点国家 {#node-countries-of-a-running-test}

还没结束的测试，`GET /api/v1/tests/{id}` 的第一页（`offset` 为 0）会多一个 `node_countries`：测试的节点在各个国家各有多少个，这样测试进行到一半时打开的页面，不用等第一个结果出来，就能先把国家行排好。这次只是新增，已有字段都没有变。

- 每一项形如 `{"country": "JP", "count": 12}`：`country` 取 `NodeInfo.country_code` 的值并写成大写（`CN` 是中国大陆，`HK`、`MO`、`TW` 各自单列），`count` 是测试在这个国家的节点数。各项按 `count` 从多到少排，数量相同时按 `country` 排（空的国家排在同数量的各项之前）。
- 数的是测试的全部节点，不只是已经确认接收或已经出结果的节点（接收确认不会保存，事后查不到），各项的 `count` 加起来等于 `summary.node_count`。任务因 `node_busy` 改发到别的节点时，按读取这一刻它所在的节点算。没有国家的节点（已停用或已移除，或者位置还不知道）算在 `country` 为 `""` 的一项里。
- `summary.finished_at` 没有值（测试在运行，或已停止但还没收尾）时才有，而且只在第一页有：已结束的测试和 `offset` 大于 0 的页都没有它。事件流没有变化，JSON 导出（`GET /api/v1/tests/{id}/export?format=json`）也没有 `node_countries`。
- 里面没有节点编号，也没有 IP 地址，节点只在结果里出现。页面如果每个节点、每个目标一行，一个国家的行数就是 `count` 乘以 `summary.targets` 里不同目标的个数（请求里写了两次的目标，在这里只算一个目标）。

## 用脚本添加节点 {#adding-nodes-from-a-script}

带「管理节点」权限的 Key 可以领取安装令牌、修改你自己的节点，其他 Key 调用这些接口返回 403（`forbidden`）。这个权限只给需要它的 Key：拿到这种 Key 的人都能往你的账号里加节点，也能看到你的节点的公网地址。

1. `POST /api/v1/account/node-tokens` 返回安装令牌（`token`），只能用一次，`expires_at` 之前有效。发送 `"accept_rules": true` 表示你已经阅读并同意[节点规则](../nodes/rules)。
2. 在要装节点的机器上，带着令牌运行[安装脚本](../nodes/install)。每个节点都要单独领一个令牌。
3. `GET /api/v1/account/nodes` 列出你的节点；`PATCH /api/v1/account/nodes/{id}` 暂停或恢复节点（`paused`），也可以改限额（`limits`）和细分地区（`district_geoname_id`）。带这个权限的 Key 在列表里还能看到每个节点的公网地址（`ipv4`、`ipv6`）。移除节点不能用 Key，要登录会员中心操作。

```sh
curl -fsS -X POST https://www.cloud.me/api/v1/account/node-tokens \
  -H "Authorization: Bearer $CMT_API_KEY" -H "Content-Type: application/json" \
  -d '{"accept_rules": true}'
```

邮箱要先验证。每个账号每小时最多领 10 个令牌，超过返回 429（`rate_limited`）；新节点数量也有上限，见节点规则，达到上限时返回 409（`node_limit`），上限写在 `details.limit` 里。

## 错误

错误统一返回 `code`、`message_key`、`details`；文案按语言在网页上显示，程序请判断 `code`。

`busy`（503）：列表的一页读取用时过长，已被中止。请在 `details.retry_after_sec` 秒后重试（`Retry-After` 头也会给出），或缩短时间范围。

修改请求收到答复，就已经生效；但紧接着用 API Key 发送的 `GET` 可能到达另一个中心，几秒内仍显示修改前的内容，这时请稍后再读一次。

`invalid_request` 用 `details.field` 指出是哪个输入。查询参数被格式检查或时间范围拒绝时写作 `query.<名称>`（如 `query.limit`、`query.from`），游标和其他筛选参数被服务器自己的检查拒绝时写参数名本身（如 `cursor`）；路径参数同理，写作 `path.<名称>` 或参数名本身。因两个时间参数先后关系不对而被拒绝时，写后一个参数（如监控图表的 `from` 不早于 `to`，写 `query.to`）。请求体字段写它在请求体里的路径，不带 `body.` 前缀（如 `expires_at`、`selection.node_ids`、`targets[0]`），整个请求体有问题时是 `body`。参数和请求体里的时间只接受 `0001-01-01T00:00:00Z` 至 `9999-12-31T23:59:59Z`（v1.5 起；超出时返回 `invalid_request`，`details.field` 指向该字段）。

## 节点忙

每个节点同时最多跑 16 个任务（路由器 4 个，托管者可以调低）。

- 发起测试时，没有在线节点符合条件返回 `no_nodes_available`（503）；有符合条件的节点但都已满返回 `nodes_busy`（503），`details.retry_after_sec` 和 `Retry-After` 头告诉你几秒后再试。
- 中心的三个地区和定时监控（共四处）各自派任务，彼此新派的任务要等节点下一次上报（最多 25 秒）才看得到。几处在这段时间里同时把同一个节点派满时，节点最多会多收到 3 倍上限的任务，多出来的由节点拒绝（`node_busy`）。被拒的任务是否补派由运维设置决定，默认不补派；打开后，付费的随机挑选、每个节点只跑一个任务时，被拒的任务在截止时间允许时改派一次，给另一个符合条件、有空位的节点（不会是已知属于你的节点）；其他情况（指定的节点、你自己的节点）则等该节点下一次上报显示有空位，再派给它一次。一个任务最多发 3 次。只有真正跑了的任务才扣点数；仍被拒绝的任务最后是 `rejected`，原因 `node_busy`，不扣点数。
- 一次测试给每个节点同时发的任务比节点上限多时（例如 IPv6 支持度检测一次最多约 16 个，路由器只接 4 个），随机挑选在每个地区和运营商的名额里先选接得下的节点，没有了才选这样的节点；选中或指定了这样的节点，它会跑得下的部分，其余同样按 `node_busy` 拒绝。

## 变更

加密 DNS（只增不改，见[加密 DNS 测试](#加密-dns-测试)）：
- `POST /api/v1/tests` 和监控接受 `doh`、`dot` 和 `doq`（v1.3 起）三种测试类型；`TestSummary.kind` 和 `NodeResult.kind` 可能是 `doh`、`dot` 或 `doq`。
- `NodeResult.verdict` 新增 `blocked`、`intercepted`、`filtered`、`inconsistent`（原来只用于劫持检测），原因码在 `reasons` 里；`NodeResult` 新增 `answer_digest` 和 `egress`；`TestDetail` 新增 `encdns`。
- `NodeResult.error_reason` 新增 `dns_malformed`、`doh_status`、`doh_not_dns`。
- 新接口 `GET /api/v1/encdns/resolvers`。

网站和 API 的默认语言改成了英文：
- `GET /api/v1/tests/{id}/export` 的 `lang`（CSV 里节点名称的语言）默认改为 `en`，原来是 `zh-CN`；要原来的结果请带 `lang=zh-CN`。
- `POST /api/v1/auth/register` 和 `POST /api/v1/auth/oauth/google/start` 的 `locale` 默认改为 `en`，原来是 `zh-CN`。
- 语言字段只接受 `en`、`zh-CN`、`zh-TW`、`ja`、`ko`、`es`、`ru`、`pt-BR`，大小写也要一致。

节点范围改为按大洲：
- `continent:AS` 现在包括中国大陆、香港、澳门和台湾，发送它的脚本也会选到这些地方的节点；原来指的是它们以外的亚洲（要原来的范围请列出国家和地区）。其他大洲以及 `cn`、`hmt`、`overseas` 不变。
- 网站的节点选择改为先选大洲，再选国家和地区，再选中国大陆的省份；不再提供 `cn`、`hmt`、`overseas`。
- 不指定节点的 IPv6 支持度检测用 12 个分布在各大洲的节点：亚洲 4 个（其中中国大陆 2 个，分属不同运营商）、欧洲 3 个、北美洲 2 个、南美洲 1 个、大洋洲 1 个、非洲 1 个。原来是中国大陆 6 个、港澳台 2 个、海外 4 个。
- v1.1 之前用 `continent:AS` 保存的监控改存 `continent:AS-legacy`（节点和原来一样），PUT 时可以保留。
- `selection.isps` 不变：`other` 是没有中国大陆运营商的节点（中国大陆以外的大多数节点）。

BGP 信息（只增不改，见[结果里的 IP 地址网络信息](#network-of-the-addresses-in-a-result)）：
- `TestDetail` 新增 `bgp` 和 `bgp_pending`；已有字段都没有变。

进行中测试的节点国家（只是新增，见[进行中测试的节点国家](#node-countries-of-a-running-test)）：
- `TestDetail` 新增 `node_countries`：还没结束的测试的第一页里，它的节点在各个国家各有多少个；已有字段都没有变。
