# Open API

The website and the open API share the same endpoints under `/api/v1`; see the [reference](./reference).

## Authentication

- Create keys in My account under "API keys", at most 5 per account. A key is shown in full only once;
  the server stores a hash.
- Permissions: read only, run tests, manage monitors and notification channels, manage nodes. A key can be bound to an IP allowlist.
- Send it with every request:

```http
Authorization: Bearer <your API key>
```

API calls do not need two-step verification. Guests cannot use the API.

## First test in three commands {#first-test}

Create a key with the permission "Run tests" first. Step 1 answers with the `id` of the test; put it in place of `TEST_ID`.

```sh
export CMT_API_KEY=cmt_...

# 1. Start it
curl https://www.cloud.me/api/v1/tests \
  -H "Authorization: Bearer $CMT_API_KEY" -H 'Content-Type: application/json' \
  -d '{"kind": "ping", "targets": ["example.com"],
       "selection": {"regions": ["country:JP"], "count": 5}}'

# 2. Follow the results as they come
curl -N https://www.cloud.me/api/v1/tests/TEST_ID/events \
  -H "Authorization: Bearer $CMT_API_KEY"

# 3. Save them as a table
curl -o results.csv 'https://www.cloud.me/api/v1/tests/TEST_ID/export?format=csv' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

Every operation with its fields and an example is in the [reference](./reference).

## Quota

- The API shares the 5-hour and 7-day point windows with the website; when either runs out, test credits are used.
- There is also a per-minute request limit, 60 by default.
- There is also a limit on [different hosts and ports](../guide/limits) within an hour. Over it a test answers 429 `too_many_hosts` or `too_many_ports`, and
  `details.available_at` is when it can start.
- Resetting your password revokes every API key, and so does changing it unless you choose to keep them. An email tells you.
- Every response carries the remaining quota: `X-Quota-5h-Remaining`, `X-Quota-5h-Reset`, `X-Quota-7d-Remaining`, `X-Quota-7d-Reset`.

## Starting a test and live results

1. `POST /api/v1/tests` starts a test and returns its id.
2. `GET /api/v1/tests/{id}/events` streams results over SSE; reconnect with `Last-Event-ID`. Every connection first
   replays the stored results; deduplicate by `task_id`.
3. `GET /api/v1/tests/{id}` returns the results; `GET /api/v1/tests/{id}/export?format=csv|json` exports them.
4. `POST /api/v1/tests/{id}/cancel` stops a test (mostly for continuous PING).

PING, continuous PING, traceroute and MTR default to IPv4 when no address family is given; choose IPv6 explicitly.

Node selection (`selection.regions`): `continent:XX`, `country:XX` (Hong Kong, Macau and Taiwan are their own) and
`cn:<province>`; a node matching any entry is used. Asia (`continent:AS`) includes mainland China, Hong Kong, Macau and
Taiwan. The aliases `cn` (mainland China), `hmt` (Hong Kong, Macau and Taiwan) and `overseas` (everywhere else) keep
their meaning. `continent:AS-legacy` can appear on monitors saved before v1.1. It means Asia excluding CN/HK/MO/TW, and
it can only be kept, not newly set. `selection.isps` takes mainland China's operators; `other` is a node without a
mainland operator: most nodes outside mainland China (a node abroad on a mainland carrier's network, often in Hong Kong,
carries that carrier) and mainland nodes of other networks.

`selection.networks` (v1.4.1) chooses nodes by the network they show, which `GET /api/v1/nodes` gives as each node's `network`: an operator ID of the operator table (for example `digitalocean`, `vultr`, `hkbn`, `comcast`) or `AS<number>` for an AS whose operator the node information sends (`NodeInfo.isp`): an AS the operator table does not list, or one an administrator gave a name of its own. `network_kind` tells which: a cloud provider's nodes (`cloud`) are used anywhere, a network operator's (`carrier`) outside mainland China (mainland nodes are chosen by `selection.isps`). With `selection.isps`, a node matching either is used. A node's network can change: it becomes `AS<number>` when an administrator names its AS and the operator ID again when that name is removed, and an operator ID when the operator table comes to list the AS, so read it from the node list rather than keeping it; a monitor keeps the networks it was saved with (saving it unchanged, pausing and resuming it are accepted). An unknown operator ID is refused (`invalid_request`), and so are `AS<number>` of an AS the operator table lists (`details.reason` `network_is_operator`, with the ID to use in `details.operator`) and an operator ID whose every AS an administrator named (`details.reason` `network_renamed`, with the `AS<number>` values to use in `details.networks`). A node with `broad_only` takes only broad selections for now: none by `cn:<province>`, `selection.isps`, `selection.networks`, `selection.node_ids` or `selection.reuse_test_id`. A node with `kinds` takes only those task types (its host restricted them, or it is new and takes only `http`, `dns`, `tcping` and `ping`), and a test whose tasks include another type does not use it (`cdn` needs `dns` and `http`; `hijack` `dns`, `pollution_probe` and `http`; `tls` `tls` and `http`; `ipv6check` `dns`, `http` and `ping`); a node without `kinds` takes every type. A client that does not know these fields ignores them and leaves `selection.networks` out.

## Encrypted DNS tests

`kind` `doh` (DNS over HTTPS), `dot` (DNS over TLS) or `doq` (DNS over QUIC) queries a resolver; the [tools guide](../guide/tools#encrypted-dns)
explains what is measured and the verdicts. The target is the resolver: a DoH `https://` URL, or for DoT and DoQ `host[:port]`
(port 853 by default). A batch test takes several resolvers, a compare test two.

```json
{"kind": "doh", "mode": "batch",
 "targets": ["https://dns.example.com/dns-query", "https://doh.example.net/dns-query"],
 "params": {"name": "example.com", "type": "AAAA", "count": 3, "method": "post", "http_version": "auto"}}
```

- `params` (the agent protocol schemas `params-doh.json` and `params-dot.json`): `name`, `type` (default `A`; also
  `HTTPS`, `SVCB`, `DS`, `DNSKEY`), `count` 1–5 (default 2), `do`, `cd`, `nsid`, `padding` (all off by default),
  `timeout_ms` 1000–15000 (default 10000); for `doh` also `method` (`post`, the default, `get` or `json`),
  `http_version` (`auto`, `1.1`, `2` or `3`; `3` only on nodes with HTTP/3) and `resolve_ip`; for `dot` and `doq` `tls_name`.
- `"recursion": true` turns on full recursion (no cache): each node asks a one-time name instead of `name`. The
  center decides it and the nodes never see the flag; a server that does not offer the mode answers
  `invalid_request` with `details.reason` `recursion_unavailable` (`GET /api/v1/encdns/resolvers` says whether it is
  offered). Monitors cannot use it.
- `name` goes through the same target rules as a DNS test's target, opt-outs of site owners included.
- A private resolver runs on official nodes only, and the test summary then has `official_only: true`: a DoH URL with
  an account ID or a token in its path, or with extra query parameters, and a DoH, DoT or DoQ host (or `tls_name`) under a
  resolver service's per-account domain or whose first label looks like a token (16 or more hex digits, a UUID, or 20
  or more letters and digits mixed).
- Results: `result` follows `result-doh.json` / `result-dot.json`; the latency of the test is `timing.cold_ms`, the
  first query including the handshakes. New `error_reason` values: `dns_malformed` (the answer was not a DNS message
  for the query sent), `doh_status` (the HTTP status was not 200, a redirect included) and `doh_not_dns` (status 200,
  but the body is not a DNS answer: often a block page). An rcode such as `NXDOMAIN` is a result, not a failure.
- `verdict`: `ok`, `blocked`, `intercepted`, `filtered` or `inconsistent`, with reason codes in `reasons` (UI text
  `encdnsReason.<code>`): `port_refused`, `ip_timeout`, `conn_reset` (reset before TLS began, from 1.3.1),
  `sni_reset` (reset after the TLS server name was sent), `http_blocked` (blocked); `cert_untrusted`,
  `cert_unknown_key` (intercepted); `ede_blocked`, `nxdomain_vs_baseline`, `sinkhole_answer` (filtered);
  `outside_baseline` (inconsistent). `ok` means the answer was checked and is consistent; an answer that could not be
  checked (no baseline for the record type, an empty answer, SERVFAIL) has no `verdict`. From agents 1.3.0, two more
  `blocked` reasons come from the node's own lookup of the resolver's host name (`result.bootstrap_class`):
  `dns_poisoned` (answered with a private address, or with a public one outside the resolver's networks that then did
  not connect; an answer in 198.18.0.0/15, a proxy's fake IP, gets no verdict) and `dns_failed` (NXDOMAIN or SERVFAIL
  there while a node in another network got an answer).
- For a TLS session that did not verify, `result.tls.certs[]` keep only `not_before` and `not_after` (`subject` and
  `issuer` are empty, no `sans`); `verify_error` and `leaf_spki` stay.
- `answer_digest`: the group of the node's answer. `egress` (full recursion only): where the resolver's queries for
  this node reached our authoritative server, as `asn`, `country_code`, `region_code` and `city_geoname_id`, or only
  `hidden: true` when that is the node's own network. Never an address.
- `GET /api/v1/tests/{id}` adds `encdns.targets[]`, a summary per resolver over all of the test's results: `nodes`,
  `answered`, `median_cold_ms` and `median_reused_ms` (-1 when there is none), `checked` (answers that could be checked)
  and `consistent` (of those), `verdicts` and `reasons` (counts), `alt_svc_h3`, `health_score` (display only),
  `recursion`, and `answer_groups[]` (`digest`, `rcode`, `answers` as sorted `"TYPE data"` strings, at most 20, and
  `nodes`).
- `GET /api/v1/encdns/resolvers` lists the public resolvers the website offers as presets, and `recursion`: whether
  full recursion mode is available.

## Network of the addresses in a result

`GET /api/v1/tests/{id}` (and the JSON export) of a finished test adds `bgp`: the network of the public addresses in its
results (route hops, resolved addresses, DNS answers, CDN nodes, and the records of an IPv6 readiness report), as
bgp.cloud.me knew it when the test finished. It is stored with the test, so a shared link and the history show what the
first view did. This is additive: no existing field changes.

- `bgp.ips` maps an address (in canonical text; an IPv4-mapped IPv6 address by its IPv4 form) to its route: `asn`,
  `prefix`, `country` and `rpki_status` (`valid`, `invalid` or `not_found`; absent when it is not known).
- `bgp.asns` maps an AS number (a decimal string) to its names, once however many addresses it has: `as_name` and
  `as_name_i18n` (by language). To show a name in language L: `as_name_i18n[L]`, else `as_name_i18n.en`, else `as_name`.
- An address that is not in `bgp.ips` has no information (the site does not route it, or could not be asked): show
  nothing for it.
- The information is added after the test is done, within about 30 seconds (usually a few). While it is on its way,
  `bgp_pending` is `true`: the test is done, is not a monitor run, finished within the last hour, and the information is
  not written yet. `bgp_pending` means something only for a finished test (`summary.finished_at` is set). Then fetch the
  test again about every 2 seconds while `bgp_pending` is `true`, but stop after about a minute (about 30 fetches) if it
  is still `true`: show what you have, and look again only when the user reloads. When it is `false` (absent), do not
  fetch again for it: an address missing from `bgp.ips` has no information, and no placeholder such as "loading" should
  be shown.
- A monitor run never has BGP information: `bgp` is absent and `bgp_pending` is always `false`.

## Node countries of a running test

`GET /api/v1/tests/{id}` of a test that has not ended adds `node_countries` to its first page (`offset` 0): how many of the test's nodes are in each country, so a page opened while the test runs can lay out its country rows before the first result comes. This is additive: no existing field changes.

- Each entry is `{"country": "JP", "count": 12}`: `country` is the code of `NodeInfo.country_code` in upper case (`CN` is mainland China; `HK`, `MO` and `TW` are their own) and `count` is the number of the test's nodes in it. Entries are sorted by `count`, most first, then by `country` (an empty country comes first among entries with the same `count`).
- It counts every node of the test, not only the nodes that have acknowledged or answered (an acknowledgement is not stored, so it cannot be looked up afterwards), and the counts add up to `summary.node_count`. A task sent again to another node (after `node_busy`) counts for the node it is on when the test is read. A node without a country (disabled or removed, or its place not known yet) is counted under `country` `""`.
- It is present while `summary.finished_at` is absent (the test is running, or stopped and not closed yet), and only on the first page: a finished test and every page with `offset` above 0 do not have it. The event stream does not change, and the JSON export (`GET /api/v1/tests/{id}/export?format=json`) does not have `node_countries`.
- It has no node IDs and no addresses; a node is named only in the results. In a page that shows one row per node and target, a country has `count` times as many rows as `summary.targets` has different targets (a target the request gave twice is one target there).

## Adding nodes from a script

A key with the scope "Manage nodes" can get install tokens and change your own nodes. Any other key gets 403 (`forbidden`)
there. Give the scope only to keys that need it: whoever holds such a key can add nodes to your
account and see the public addresses of your nodes.

1. `POST /api/v1/account/node-tokens` returns an install token (`token`), which works once, until `expires_at`. By sending
   `"accept_rules": true` you confirm that you have read and accept the [node rules](../nodes/rules).
2. Run the [installer](../nodes/install) with the token on the machine. Every node needs its own token.
3. `GET /api/v1/account/nodes` lists your nodes; `PATCH /api/v1/account/nodes/{id}` pauses or resumes one (`paused`) and
   changes its limits (`limits`) or its district (`district_geoname_id`). The list has each node's public addresses (`ipv4`, `ipv6`) for a key
   with this scope. Removing a node is not possible with a key: do it in My account, signed in.

```sh
curl -fsS -X POST https://www.cloud.me/api/v1/account/node-tokens \
  -H "Authorization: Bearer $CMT_API_KEY" -H "Content-Type: application/json" \
  -d '{"accept_rules": true}'
```

Your email address must be verified. An account can request 10 tokens an hour (429 `rate_limited` beyond that) and has a limit
on new nodes, described in the node rules; at that limit the answer is 409 `node_limit`, with the limit in `details.limit`.

## Errors

Errors carry `code`, `message_key` and `details`; the website shows the text in your language, programs should use `code`.

`busy` (503): a page of a list took too long to read and was ended. Try again after `details.retry_after_sec` seconds, also sent as `Retry-After`, or ask for a shorter time span.

A change is complete once its request has been answered, but a `GET` with an API key sent right after it may reach another center and show the state from before the change for a few seconds; send it again then.

`invalid_request` names the input in `details.field`. A query parameter is `query.<name>` when the schema check or a time parameter's range refuses it (`query.limit`, `query.from`), and its bare name when the server's own check refuses a cursor or another filter (`cursor`); a path parameter likewise `path.<name>` or its bare name. When a request is refused because two time parameters are in the wrong order, it names the later one (a monitor's chart with `from` not before `to`: `query.to`). A field of the request body is its path in the body without a `body.` prefix (`expires_at`, `selection.node_ids`, `targets[0]`), and `body` is the body as a whole. Times, in parameters and in bodies, run from `0001-01-01T00:00:00Z` to `9999-12-31T23:59:59Z` (since v1.5; outside that, `invalid_request` naming the field).

## Busy nodes

A node runs at most 16 tasks at once (a router 4; the host may set less).

- Starting a test answers `no_nodes_available` (503) when no online node matches, and `nodes_busy` (503) when nodes
  match but all of them are full; `details.retry_after_sec` and the `Retry-After` header say when to try again.
- The center's three regions and its monitor runs (four senders) each send tasks, and see each other's newest ones
  only with the node's next report, at most 25 seconds later. When several of them fill the same node in that time it
  may get up to 3 times its limit more tasks; the node refuses the excess (`node_busy`). Such tasks are sent again only while the
  operators have this turned on (it is off by default); then, in a paid random pick where each node runs one task, such a task goes once to another matching node with room (never one known to be yours)
  while its deadline allows; otherwise, and on named nodes or your own, it goes once more to the same node when that
  node's next report shows room. A task goes out at most three times in all. Only a task that runs is charged; one
  still refused ends `rejected` with code `node_busy` and is not charged.
- When a test sends each node more tasks at once than a node takes (an IPv6 readiness check sends up to about 16, a
  router takes 4), a random pick takes such nodes only after the nodes that take them all, within each location's
  share; such a node, picked or named, runs what fits and refuses the rest as `node_busy` too.

## Changes

Encrypted DNS (additive; see [Encrypted DNS tests](#encrypted-dns-tests)):
- `POST /api/v1/tests` and monitors accept the kinds `doh`, `dot` and, since v1.3, `doq`; `TestSummary.kind` and
  `NodeResult.kind` can be `doh`, `dot` or `doq`.
- `NodeResult.verdict` adds `blocked`, `intercepted`, `filtered` and `inconsistent` (it was set for hijacking checks
  only), with reason codes in `reasons`; `NodeResult` adds `answer_digest` and `egress`; `TestDetail` adds `encdns`.
- `NodeResult.error_reason` adds `dns_malformed`, `doh_status` and `doh_not_dns`.
- New endpoint `GET /api/v1/encdns/resolvers`.

English became the default language of the site and of the API:
- `GET /api/v1/tests/{id}/export`: the `lang` parameter (language of node names in CSV) defaults to `en`; it was
  `zh-CN`. Pass `lang=zh-CN` for the earlier output.
- `POST /api/v1/auth/register` and `POST /api/v1/auth/oauth/google/start`: `locale` defaults to `en`; it was `zh-CN`.
- Language fields accept `en`, `zh-CN`, `zh-TW`, `ja`, `ko`, `es`, `ru` and `pt-BR`, written exactly so.

Node selection by continent:
- `continent:AS` now includes mainland China, Hong Kong, Macau and Taiwan, so a script that sends it also gets nodes
  there; it meant Asia outside them (name the countries to keep that set). The other continents, `cn`, `hmt` and
  `overseas` are unchanged.
- The website's node selector chooses by continent, then country or region, then mainland province; it no longer offers
  `cn`, `hmt` and `overseas`.
- IPv6 readiness checks without a selection use 12 nodes across continents: Asia 4 (2 in mainland China, on different
  ISPs), Europe 3, North America 2, South America 1, Oceania 1, Africa 1. It was mainland China 6, Hong Kong/Macau/Taiwan
  2 and overseas 4.
- Monitors saved with `continent:AS` before v1.1 hold `continent:AS-legacy` (the nodes they had); a PUT may keep it.
- `selection.isps` is unchanged: `other` is a node without a mainland operator (most nodes outside mainland China).

BGP information (additive; see [Network of the addresses in a result](#network-of-the-addresses-in-a-result)):
- `TestDetail` adds `bgp` and `bgp_pending`; no existing field changes.

Node countries of a running test (additive; see [Node countries of a running test](#node-countries-of-a-running-test)):
- `TestDetail` adds `node_countries`: on the first page of a test that has not ended, how many of its nodes are in each country; no existing field changes.
