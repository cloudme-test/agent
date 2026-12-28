---
pageClass: cmt-reference
---

# Pruebas

Inicia una prueba, síguela en directo, consulta sus resultados y expórtalos.

[Todas las operaciones](./reference) · Las descripciones de los parámetros y los campos proceden de la especificación y están en inglés.

## Iniciar una prueba {#create-test}

`POST /api/v1/tests` · Permiso: Ejecutar pruebas

```sh
curl https://www.cloud.me/api/v1/tests \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "kind": "ping",
  "params": {
    "count": 4
  },
  "selection": {
    "count": 2,
    "regions": [
      "country:JP",
      "country:DE"
    ]
  },
  "targets": [
    "www.example.com"
  ]
}'
```

```json
{
  "created_at": "2026-12-01T08:00:00Z",
  "expires_at": "2026-12-31T08:00:00Z",
  "free": false,
  "id": "t4fK9sQ2mXzB7aLwP1cVeYd",
  "is_public": false,
  "kind": "ping",
  "mine": true,
  "mode": "single",
  "node_count": 2,
  "official_only": false,
  "ok_count": 0,
  "points_charged": 0,
  "request_params": {
    "count": 4
  },
  "status": "running",
  "targets": [
    "www.example.com"
  ]
}
```

Nodes that are offline, paused, over a traffic limit or unable to run the test are left out, and so are nodes without room for the test's tasks under their concurrency limit (16 tasks at once on a server, 4 on a router, or less if the host set it lower). Named nodes that are left out are skipped; the test runs on the rest.

- `no_nodes_available` (503): no online node matches the selection.
- `nodes_busy` (503): nodes match, but every one of them is at its concurrency limit right now. Try again after `details.retry_after_sec` seconds, also sent as `Retry-After`.
- `too_many_hosts` and `too_many_ports` (429): within an hour the account (or the guest) tested `details.limit` different hosts, or that many different ports of one host, and this test names more. `details.available_at` is when this very test can start, and `details.retry_after_sec` (also sent as `Retry-After`) the seconds until then. A test that names too many by itself has `details.reason` instead (`hosts_in_one_test`, `ports_in_one_test`): name fewer. `www.example.com` and `example.com` are one host, an address given in `params.resolve_ip` counts in place of the name, and a DNS server named in the request counts too. Monitors neither count nor are held back.

A continuous ping or TCPing test holds one task per node on its target for the whole run, with no exception for a test alone there: one that needs more than its target takes (the target's concurrency limit, or a per-minute limit some sites ask for) is refused at once with 422 `too_many_nodes`, `details.reason` `stream_nodes_over_target_limit` and `details.max` the nodes it takes (since v1.5; before, `target_rate_limited` on every attempt). Choose at most that many nodes.

An API check (kind `api`) runs on official nodes, on one unless `selection.count` says more, and only its owner can read it. What is refused, by `details.reason`:

- `unauthorized`: `login_required` (guests cannot use it). `forbidden`: `api_check_closed`, `writes_closed`.
- `invalid_request`: `body_with_read_method`; `capture_needs_https`, `capture_no_resolve_ip`; `write_needs_https`, `write_no_resolve_ip`, `write_no_redirects`, `write_nodes_limit` (details.max), `write_fixed_header` for a writing method; `method_override` (a header, or a query parameter such as _method, that names another method than GET, HEAD or OPTIONS: prove the domain and use the real method), `routing_header`; `repeat_alone` when `repeat` comes with targets, params or api. `settings_expired` (410): the test named in `repeat` ended more than 24 hours ago.
- `target_forbidden`: `domain_not_verified`, `domain_suspended` (details.domain is the host): a writing method, or `capture`, to a domain you have not proven to be yours; a file proves port 443 only. `domain_proof_missing`: the last look did not find your proof, put it back and prove the domain again. `domain_proof_unclear`: it was last found over 48 hours ago and could not be looked for just now, try again shortly.
- `rate_limited`: `write_rate_account` (10 writing tests of an account within any 60 seconds), `write_rate_domain` (30 writing requests, one per node, to one registrable domain within any 60 seconds, of all accounts together), with details.retry_after_sec.
- `no_nodes_available`: `no_capable_node`: no official node that is online can run it.

A local name (a single label, or a name under a local-use suffix such as .lan, .local or .home.arpa) is refused in every kind, as a target or as a name in params: 422 `target_forbidden`, `details.reason` `local_name`, `details.field` the field it is in. An http or cdn test with `params.resolve_ip` may name a local host: the node connects to that address without resolving the name. Since v1.5; before, dns, hijack, tls, the encrypted DNS kinds and dnscompare answered 400 `invalid_request` for such names.

The center keeps count of the tasks every node runs, but its three regions and its monitor runs (four senders) see each other's newest tasks only with the node's next report, at most 25 seconds later. When several of them fill the same node in that time it may get up to 3 x its limit more tasks than it takes; the node then refuses them (`node_busy`). Such tasks are sent again only while the operators have this turned on (it is off by default); then, in a paid random pick where each node runs one task, such a task goes once to another matching node with room (never a node known to be the requester's own) while its deadline allows; otherwise, and for tests on named nodes or one's own, it goes once more to the same node when that node's next report shows room. A task goes out at most three times in all. Only a task that runs is charged; one still refused ends `rejected` with code `node_busy` and is not charged. Within each location's share a random pick takes nodes whose own limit is below the tasks the test sends each node at once (a router takes 4; an IPv6 readiness check sends up to about 16) only after the nodes that take them all; such a node, picked or named, runs what fits and refuses the rest the same way.

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `Idempotency-Key` (encabezado) | string | A key of the caller's choice for this one test (letters, digits, - and _; at most 64), best a random one. A request sent again with it within 24 hours starts nothing: it is answered with the test the first one started. The same key with another request is refused (conflict, details.reason idempotency_mismatch). A new captcha_token does not make it another one. The key of a request without an account belongs to the address it comes from, unless it is a random UUID (version 4, in lower case): that one holds from any address |

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `api` | [APIRequest](#object-apirequest) | API checks (kind api) only, and required for them: the request to send and what to expect. The one target is the URL (http or https, no user name in it); params is not used. For signed-in members and API keys with the test scope |
| `captcha_token` | string (≤ 2048) | Cloudflare Turnstile token; required for guests |
| `kind` | `http`, `ping`, `tcping`, `dns`, `cdn`, `trace`, `mtr`, `hijack`, `ping_stream`, `tcping_stream`, `ipv6check`, `doh`, `dot`, `doq`, `dnscompare`, `tls`, `api` · obligatorio | doq (DNS over QUIC) runs on nodes with the doq capability (server builds, agents 1.3.0 and later). dnscompare compares resolvers: the targets are query names (single or batch mode), params.resolvers the resolvers |
| `mode` | `single`, `batch`, `compare` | single: one target (the default); batch: 2 or more targets, as many as your tier allows (at most 100; some tiers have no batches); compare: exactly 2 targets on the same nodes |
| `params` | object | Kind parameters without the target field; see the agent protocol schemas. doh, dot and doq: the target is the resolver (a DoH URL; a DoT or DoQ host or host:port), name and type are parameters, and recursion (boolean, the center's own, not sent to nodes) asks for full recursion mode: A or AAAA only, not for monitors, invalid_request (details.reason recursion_unavailable) where the mode is not offered. dns (since v1.3): recursion asks for full recursion mode too: every node asks a one-time name instead of the target, through its system resolver or params.resolver; single tests, A or AAAA, no trace. tls: the target is the server (host or host:port, default port 443, with starttls the protocol's: smtp 587, imap 143, pop3 110); tls_name (the name sent as SNI and checked against the certificate), starttls (smtp, imap or pop3: official nodes only) and timeout_ms are parameters; port 25 is invalid_request with details.reason smtp_port_25_unavailable. dnscompare: type (record type asked of every resolver, default A) and resolvers (1 to 6 objects: protocol system, udp, tcp, doh, dot or doq; server: none for system, an IP or ip:port for udp and tcp, a DoH URL, a DoT or DoQ host or host:port; tls_name for dot and doq; method and http_version for doh) |
| `repeat` | string (≤ 64) | API checks (kind api) only: ID of an API check of yours to run again as it was sent, on the nodes of selection. targets is empty then, params and api are left out. Every rule applies as for a new request: the switches, the proof of the domain as it is now, the limits, the points. Possible until 24 hours after that test ended (api.settings_kept), then 410 settings_expired; a test that is not yours is 404 not_found |
| `selection` | [NodeSelection](#object-nodeselection) | Omit to use the tier's node count, picked across locations. API checks (kind api) run on one node when count is left out, and on official nodes only |
| `targets` | lista de string · obligatorio | Local names are refused in every kind: a target, or a name in params (an encrypted DNS test's name, tls_name, a dnscompare resolver's server or tls_name), that only a local network can answer (a single label, or a name under a local-use suffix such as .lan, .local, .home.arpa, .internal, .corp or .home) is 422 target_forbidden with details.reason local_name and details.field the field it is in; an http or cdn target with params.resolve_ip may be a local name (the node connects to that address without resolving the name). Since v1.5: before, dns, hijack, tls, the encrypted DNS kinds and dnscompare answered such names with 400 invalid_request and the other kinds sent them to the nodes, which refused them |

**Respuesta** `201`

| Nombre | Tipo | Descripción |
|---|---|---|
| `api` | [APITestView](#object-apitestview) | API checks (kind api) only: the request, the checks and how many nodes passed. Only the test's owner can read such a test at all |
| `created_at` | string (RFC 3339) | When it was started |
| `expires_at` | string (RFC 3339) | The test and its results are deleted then |
| `finished_at` | string (RFC 3339) | When it ended; absent while it runs |
| `free` | boolean | Ran only on the caller's own nodes; nothing was charged |
| `id` | string | ID of the test |
| `ip_version` | `4`, `6` | The request's selection.ip_version; absent when it had none |
| `is_public` | boolean | Shared publicly; otherwise reachable by its unguessable link only (noindex) |
| `kind` | `http`, `ping`, `tcping`, `dns`, `cdn`, `trace`, `mtr`, `hijack`, `ping_stream`, `tcping_stream`, `ipv6check`, `doh`, `dot`, `doq`, `dnscompare`, `tls`, `api` | Kind of test |
| `mine` | boolean | The caller may stop and share this test: the member who started it (with an API key: one with the test scope), or the guest who did, from the same address. Absent for everybody else, and in exports |
| `mode` | `single`, `batch`, `compare` | single: one target; batch: several; compare: two on the same nodes |
| `node_count` | integer | Nodes it runs on |
| `notices` | lista de [Notice](#object-notice) | What the caller should know about how the test ran; the UI shows message_key in the user's language |
| `official_only` | boolean | The request carried credentials, or named a private encrypted DNS resolver (an account's DoH URL or DoT host), so only official nodes ran it |
| `ok_count` | integer | Results that went well. While the test runs, only GET /tests/{id} counts them; elsewhere it is 0 until the test ends |
| `points_charged` | integer | Points of the quota it cost; 0 until the test ends |
| `query_type` | string | Resolver comparisons (dnscompare) only: the record type every resolver was asked (params.type, upper case; A when the request had none) |
| `recursion` | boolean | Full recursion mode (doh, dot and, since v1.3, doq and dns): every node asked a one-time name of its own; the results carry the resolver egress once it is collected |
| `request_params` | object | The request's params as they were sent, for a rerun with the same settings; a parameter that was left out is not here (its default applies). What is in it depends on the caller. For whom mine is true: every parameter, where what may be secret reads \*\*\* and has to be entered again (the values of headers, the values of query and path parameters and the fragments of URLs, the TLS name of a private resolver, a keyword that looks like a credential, any parameter this version does not know). For everybody else, and in exports: only plain settings, that is method, http_version, type, transport, protocol, starttls, port, count, interval_ms, size_bytes, timeout_ms, duration_sec, max_redirects, max_hops, queries, rounds, trace, do, cd, nsid, padding and recursion, and of a resolver comparison the resolvers that are system or a public preset (list-encdns-resolvers); others are left out without a mark, so the list may be incomplete. Absent when there is nothing to show |
| `request_targets` | lista de string | IPv6 readiness checks (ipv6check) only: the request's targets in order, for a rerun (targets lists the names checked, the www names added free among them). A URL keeps its scheme, port and path, its host in lower case; its user info, query, path parameters (;name=value) and fragment are left out, so a rerun does not carry them. A target whose URL is the one its bare host name gives (`https://host`) is that host name. Absent for other kinds and when the stored plan lacks them: a rerun then uses targets |
| `resolvers` | lista de [CompareResolver](#object-compareresolver) | Resolver comparisons (dnscompare) only: params.resolvers as the request gave them (protocol in lower case, server trimmed), in order: NodeResult.resolver and DNSCompareResolverView.resolver index it. The values of a DoH server's query and path parameters and its fragment read \*\*\* as in targets (since v1.5, path parameters since 2026-12-26) |
| `retries` | lista de [TestRetry](#object-testretry) | The retries of this test, the oldest first; for a node that is in several, the last one counts. The figures and results of this test are always those of its first run. Not in the history (retry_count is); absent when there are none |
| `retry_count` | integer | How many retries this test has; absent when there are none |
| `retry_of` | string | This test is a retry (retry-test) of some nodes of that one; absent otherwise. It is shared, kept and deleted with that test, and the history does not list it |
| `retry_until` | string (RFC 3339) | The caller may retry failed nodes of this test (retry-test) until then: 24 hours after its end, or a few minutes before the test is deleted (expires_at) when that comes first. Absent when that is not possible: it runs, that time is over, it has 10 retries, its kind or mode has no retries, it is a retry or a monitor run itself, or somebody else's (mine) |
| `status` | `running`, `done`, `cancelled`, `failed` | running; done; cancelled: stopped; failed: it could not run |
| `targets` | lista de string | The request's targets in order, as every view of the test shows them (since v1.5, path parameters since 2026-12-26): the values of query and path parameters (;name=value) and the fragment read \*\*\* (parameter names are kept: ?access_token=\*\*\*, ;jsessionid=\*\*\*, #\*\*\*), and targets of this test that would read the same are numbered (\*\*\*~2, \*\*\*~3, … by their position), so two targets never read alike. The owner sees the same; the center keeps the original to run the test (notice query_hidden says something is hidden) |

## Seguir una prueba en directo {#stream-test-events}

`GET /api/v1/tests/{id}/events` · Permiso: Solo lectura

Stream test events (SSE): replays persisted results, then live events

```sh
curl -N https://www.cloud.me/api/v1/tests/t4fK9sQ2mXzB7aLwP1cVeYd/events \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```text
event: ack
data: {"node_id":"n3kP8sVq1ZtB","task_id":"kD5uY1nGc8PbT3jSfQ"}

event: result
id: kD5uY1nGc8PbT3jSfQ
data: {"node":{"id":"n3kP8sVq1ZtB","seq":3,"country_code":"JP","region_code":"JP-13","city_geoname_id":1850147,"node_type":"home","asn":2516,"online":true,"capabilities":["icmp4","ipv4"]},"task_id":"kD5uY1nGc8PbT3jSfQ","target":"www.example.com","kind":"ping","status":"ok","result":{"resolved_ip":"192.0.2.10","stats":{"sent":4,"received":4,"loss_pct":0,"min_ms":8.0,"avg_ms":8.2,"max_ms":8.4,"jitter_ms":0.4,"rtts":[8.1,8.4,8.0,8.3]}},"enrichment":{"resolved_ip":"192.0.2.10","country_code":"JP","asn":64500},"load1":0.12,"finished_at":"2026-12-01T08:00:03Z"}

event: done
data: {"id":"t4fK9sQ2mXzB7aLwP1cVeYd","kind":"ping","mode":"single","targets":["www.example.com"],"status":"done","created_at":"2026-12-01T08:00:00Z","finished_at":"2026-12-01T08:00:04Z","node_count":2,"ok_count":2,"points_charged":2,"is_public":false,"official_only":false,"free":false,"expires_at":"2026-12-31T08:00:00Z","request_params":{"count":4},"mine":true}
```

Server-sent events of one test. Anyone with the test ID may read it.

Every connection, with or without Last-Event-ID, first replays all persisted results, one event per task_id (the same entries get-test shows), then forwards live events until the test is done. Event names: `ack`, `progress`, `result`, `node_timeout`, `done`, `error`.
- `result` and `node_timeout` carry their task_id as the SSE event id; `ack` and `progress` are live only and never replayed.
- Clients de-duplicate by task_id, and a later event for the same task_id wins: a `result` replaces an earlier `node_timeout` placeholder of that task_id (for example the center's outcome, replayed after a reconnect); a `node_timeout` never replaces a result.
- `done` carries the test summary; the stream ends after it.
- `error` carries an Error body and is sent once, before the stream closes, when it cannot start or continue. Branch on its `code` only: not_found, forbidden and unauthorized are final; any other code (rate_limited with details.retry_after_sec, not_implemented, internal) means reconnect with back-off.
- A comment line (": keep-alive") is sent at least every 15 seconds.
- Node addresses are removed from live frames as from stored results.
- Targets and the URLs of HTTP results read as get-test has them: the values of query and path parameters (;name=value) and the fragment are `***` (since v1.5, path parameters since 2026-12-26).

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the test |
| `Last-Event-ID` (encabezado) | string | Accepted on reconnect; every connection replays all persisted results, de-duplicate them by task_id |

**Respuesta** `200` `text/event-stream`

## Obtener una prueba y sus resultados {#get-test}

`GET /api/v1/tests/{id}` · Permiso: Solo lectura

```sh
curl https://www.cloud.me/api/v1/tests/t4fK9sQ2mXzB7aLwP1cVeYd \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "results": [
    {
      "enrichment": {
        "asn": 64500,
        "country_code": "JP",
        "resolved_ip": "192.0.2.10"
      },
      "finished_at": "2026-12-01T08:00:03Z",
      "kind": "ping",
      "load1": 0.12,
      "node": {
        "asn": 2516,
        "capabilities": [
          "icmp4",
          "ipv4"
        ],
        "city_geoname_id": 1850147,
        "country_code": "JP",
        "id": "n3kP8sVq1ZtB",
        "node_type": "home",
        "online": true,
        "region_code": "JP-13",
        "seq": 3
      },
      "result": {
        "resolved_ip": "192.0.2.10",
        "stats": {
          "avg_ms": 8.2,
          "jitter_ms": 0.4,
          "loss_pct": 0,
          "max_ms": 8.4,
          "min_ms": 8,
          "received": 4,
          "rtts": [
            8.1,
            8.4,
            8,
            8.3
          ],
          "sent": 4
        }
      },
      "status": "ok",
      "target": "www.example.com",
      "task_id": "kD5uY1nGc8PbT3jSfQ"
    },
    {
      "enrichment": {
        "asn": 64500,
        "country_code": "DE",
        "resolved_ip": "192.0.2.20"
      },
      "finished_at": "2026-12-01T08:00:04Z",
      "kind": "ping",
      "load1": 0.31,
      "node": {
        "asn": 24940,
        "capabilities": [
          "icmp4",
          "icmp6",
          "ipv4",
          "ipv6"
        ],
        "city_geoname_id": 2925533,
        "country_code": "DE",
        "id": "n9wXe2LmR5aJ",
        "node_type": "idc",
        "online": true,
        "region_code": "DE-HE",
        "seq": 1
      },
      "result": {
        "resolved_ip": "192.0.2.20",
        "stats": {
          "avg_ms": 11.7,
          "jitter_ms": 0.4,
          "loss_pct": 0,
          "max_ms": 11.9,
          "min_ms": 11.5,
          "received": 4,
          "rtts": [
            11.6,
            11.9,
            11.5,
            11.8
          ],
          "sent": 4
        }
      },
      "status": "ok",
      "target": "www.example.com",
      "task_id": "kR7vB2xMw9KdH4gZa"
    }
  ],
  "summary": {
    "created_at": "2026-12-01T08:00:00Z",
    "expires_at": "2026-12-31T08:00:00Z",
    "finished_at": "2026-12-01T08:00:04Z",
    "free": false,
    "id": "t4fK9sQ2mXzB7aLwP1cVeYd",
    "is_public": false,
    "kind": "ping",
    "mine": true,
    "mode": "single",
    "node_count": 2,
    "official_only": false,
    "ok_count": 2,
    "points_charged": 2,
    "request_params": {
      "count": 4
    },
    "status": "done",
    "targets": [
      "www.example.com"
    ]
  },
  "total": 2
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the test |
| `offset` (consulta) | integer (≥ 0) | Results to skip |
| `limit` (consulta) | integer (≥ 0, ≤ 5000) | Results per page; 0 = 1000. A page has fewer when its results are very large (since v2.1): the next one begins at offset plus the number of results that came, until total |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `bgp` | [BGPView](#object-bgpview) | The network of the public addresses in the results (hops, resolved addresses, DNS answers, CDN nodes, the records of an IPv6 readiness report), as bgp.cloud.me knew it when the test finished: an address that is not in bgp.ips has no information (the site does not route it, or could not be asked for it). Absent while bgp_pending is true, and when no address has any. A monitor run never has it |
| `bgp_pending` | boolean | true while the BGP information of a finished test is still being added: the test is done, was not a monitor run, finished within the last hour and the center has not written the information yet (it does within about 30 seconds of the test being done). It means something only for a finished test (summary.finished_at is set). While it is true a client fetches the test again about every 2 seconds, and stops after about a minute (about 30 fetches) if it is still true: it shows what it has and looks again when the user reloads the page. false (absent): do not fetch again for it; an address that is not in bgp.ips has no information, so show none and no placeholder. A monitor run never has BGP information: bgp_pending is always false for it |
| `cdn` | [CDNView](#object-cdnview) | CDN tests only |
| `dnscompare` | [DNSCompareView](#object-dnscompareview) | Resolver comparisons (dnscompare) only: per query name and resolver |
| `encdns` | [EncDNSView](#object-encdnsview) | Encrypted DNS tests (doh, dot, doq) only |
| `ipv6` | lista de [IPv6Report](#object-ipv6report) | IPv6 readiness checks only: one report per checked name |
| `node_countries` | lista de [NodeCountry](#object-nodecountry) | How many of the test's nodes are in each country, so a page opened while the test runs can lay out its country rows before the first result comes. Present only while the test has not ended (summary.finished_at is absent: it is running, or stopped and not closed yet) and only on the first page (offset 0); a finished test and every later page do not have it. It counts all the nodes of the test, not only those that have acknowledged or answered, and the counts add up to summary.node_count. A task sent again to another node (after node_busy) counts for the node it is on when the test is read. A node without a country (disabled or removed, or its place not known yet) is counted under country "". Most nodes first, then by country code (an empty country before the others of the same count). The nodes themselves, their IDs and addresses are not in it: a node is named in the results only. The JSON export (GET /tests/{id}/export?format=json) does not have it. In a page that shows one row per node and target, a country has count times as many rows as summary.targets has different targets (a target the request gave twice is one target there) |
| `results` | lista de [NodeResult](#object-noderesult) | One entry per node and target of this page |
| `results_pending` | boolean | The test has just finished and some of its results are still on their way to this read (results from another region reach it a few seconds later): read again in a second or two for the rest. A read of a test that has just finished waits a few seconds for them before it answers, so this is rare. A result that has not come a minute after the end was lost: this is then absent, and results has fewer nodes than summary.node_count |
| `results_unavailable` | boolean | The result store could not be read: only the summary and the slots the center closed are shown; try again later |
| `summary` | [TestSummary](#object-testsummary) | The test itself |
| `tls` | [TLSView](#object-tlsview) | TLS inspections (tls) only: one summary per target |
| `total` | integer | Results available; page with offset and limit |

## Exportar los resultados {#export-test}

`GET /api/v1/tests/{id}/export` · Permiso: Solo lectura

Export a test's results (CSV for Excel, or JSON)

```sh
curl 'https://www.cloud.me/api/v1/tests/t4fK9sQ2mXzB7aLwP1cVeYd/export?format=csv' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```text
node,node_id,country,region,city_geoname_id,isp,node_type,target,kind,status,error_code,latency_ms,dns_ms,connect_ms,tls_ms,ttfb_ms,download_ms,total_ms,http_status,body_bytes,speed_bps,rtt_min_ms,rtt_avg_ms,rtt_max_ms,loss_pct,jitter_ms,resolved_ip,ip_country,ip_region,ip_asn,cdn_vendor,verdict,finished_at,error_reason,first_query_ms,reused_ms,protocol,rcode,resolver,retry_result
Tokyo 3,n3kP8sVq1ZtB,JP,JP-13,1850147,,home,www.example.com,ping,ok,,8.2,,,,,,,,,,8,8.2,8.4,0,0.4,192.0.2.10,JP,,64500,,,2026-12-01T08:00:03Z,,,,,,,
```

Anyone with the test ID may export it, like get-test. CSV (the default) is UTF-8 with a byte order mark, so Excel opens it directly; it is streamed, so a test of any size can be exported, one row per result, node names in `lang`. A text cell that a spreadsheet could take as a formula starts with a quote. The status column is the node's own: ok means that it got an answer, also when that answer is an error (http_status 400 and above, an error in rcode), which the result page counts as a problem. For a website latency_ms and total_ms are the last request's, without the redirects before it; for a traceroute or an MTR that did not reach its target latency_ms is -1. The results are always those of the test's first run; the column retry_result says how a node did when it was last retried (retry-test): ok, error (its answer was an error), failed, timeout, cancelled, rejected or running, on the row of the node's main result; empty when it was not. The last two columns (nodes 2.4.0 and later) are about the lookup: with dns_clock earlier the address was known from an earlier request of the same test, so there was no lookup and dns_ms is empty; with unsure dns_ms may contain waiting for the node's own name server; dns_wait_ms is how long the node waited for its own name servers, which is in none of the other times; empty: the node reported no wait: it did not have to wait, cannot tell (unsure), or is older than 2.4.0. JSON is the same document as get-test with every result in `results`; a test with more than 20000 results or 100000 route hops answers `export_too_large` (413), export it as CSV instead. Each caller may export 10 times a minute (`rate_limited`); a server that is already streaming several CSV exports also answers `rate_limited` (see `retry_after_sec`). A client must keep reading: a download that stalls for 10 seconds is cut off, and a CSV the server cannot finish after it has started is cut off too (the connection is closed without the end of the body), so check that the download completed. Targets (the CSV's target and resolver columns too) and the URLs of HTTP results read as get-test has them: the values of query and path parameters (;name=value) and the fragment are `***` (since v1.5, path parameters since 2026-12-26); the center keeps the originals to run the test. Never indexed (`X-Robots-Tag: noindex`).

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the test |
| `format` (consulta) | `csv`, `json` | csv: one row per node and target; json: the test as get-test gives it, with every result |
| `lang` (consulta) | `en`, `zh-CN`, `zh-TW`, `ja`, `ko`, `es`, `ru`, `pt-BR` | Language of node names (CSV) |

**Respuesta** `200` `application/json` `text/csv`

## Listar tus pruebas {#list-tests}

`GET /api/v1/tests` · Permiso: Solo lectura

List the caller's tests (history)

```sh
curl 'https://www.cloud.me/api/v1/tests?kind=ping&limit=20' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "tests": [
    {
      "created_at": "2026-12-01T08:00:00Z",
      "expires_at": "2026-12-31T08:00:00Z",
      "finished_at": "2026-12-01T08:00:04Z",
      "free": false,
      "id": "t4fK9sQ2mXzB7aLwP1cVeYd",
      "is_public": false,
      "kind": "ping",
      "mine": true,
      "mode": "single",
      "node_count": 2,
      "official_only": false,
      "ok_count": 2,
      "points_charged": 2,
      "request_params": {
        "count": 4
      },
      "status": "done",
      "targets": [
        "www.example.com"
      ]
    }
  ],
  "total": 1
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `kind` (consulta) | `http`, `ping`, `tcping`, `dns`, `cdn`, `trace`, `mtr`, `hijack`, `ping_stream`, `tcping_stream`, `ipv6check`, `doh`, `dot`, `doq`, `dnscompare`, `tls`, `api` | Only tests of this kind |
| `target` (consulta) | string (≤ 256) | Part of a target (see target_match), as the targets read in the list: the values of query and path parameters (;name=value) and the fragments are \*\*\* there (since v1.5, path parameters since 2026-12-26), so a search finds parameter names, paths and hosts but never a hidden value |
| `target_match` (consulta) | `substring`, `prefix`, `exact` | How target matches the targets as they read (the values of query and path parameters and the fragments \*\*\*): substring (default): anywhere in any target; prefix: the start of the first target, case-insensitive; exact: the whole first target, case-insensitive. Without from, substring and prefix searches cover only the last 90 days (target_window_from says so), and so does an exact search with one of ? # ; in it. Any other exact search covers the whole history. To search the whole history, pass an early from other than 0001-01-01T00:00:00Z (which counts as no from), such as 0001-01-01T00:00:01Z |
| `from` (consulta) | string (RFC 3339) | Created at or after (RFC 3339), from 0001-01-01T00:00:00Z to 9999-12-31T23:59:59Z; outside that 400 invalid_request with details.field query.from (since v1.5). A from after to (or equal to it) is an empty list, not an error. 0001-01-01T00:00:00Z is the same as leaving it out: a substring or prefix search of target (or an exact one with one of ? # ; in it) then covers only the last 90 days; for the whole history pass an early non-zero time such as 0001-01-01T00:00:01Z |
| `to` (consulta) | string (RFC 3339) | Created before (RFC 3339), from 0001-01-01T00:00:00Z to 9999-12-31T23:59:59Z; outside that 400 invalid_request with details.field query.to (since v1.5). A to before from (or equal to it) is an empty list, not an error. 0001-01-01T00:00:00Z is the same as leaving it out |
| `cursor` (consulta) | string (≤ 64) | next_cursor of the previous page |
| `limit` (consulta) | integer (≥ 0, ≤ 100) | 0 = 20 |
| `monitor_id` (consulta) | string | Only the runs of this monitor; without it monitor runs are not listed |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `next_cursor` | string | Pass as cursor to get the next page; absent on the last page |
| `target_window_from` | string (RFC 3339) | Set when a target search without from searched only the tests created since then (the last 90 days): a substring or prefix search, and an exact search with a ? or # (since v1.5) or a ; (since 2026-12-26) in it; give from to search further back |
| `tests` | lista de [TestSummary](#object-testsummary) | The tests, the newest first |
| `total` | integer | How many tests match the filters, with the first page (a request without cursor) only: exact up to 1,000, with total_more there are more. Absent on later pages, and when counting would have taken too long |
| `total_more` | boolean | There are more tests than total |

## Compartir una prueba o dejar de compartirla {#update-test}

`PATCH /api/v1/tests/{id}` · Permiso: Ejecutar pruebas

```sh
curl -X PATCH https://www.cloud.me/api/v1/tests/t4fK9sQ2mXzB7aLwP1cVeYd \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "is_public": true
}'
```

```json
{
  "created_at": "2026-12-01T08:00:00Z",
  "expires_at": "2026-12-31T08:00:00Z",
  "finished_at": "2026-12-01T08:00:04Z",
  "free": false,
  "id": "t4fK9sQ2mXzB7aLwP1cVeYd",
  "is_public": true,
  "kind": "ping",
  "mine": true,
  "mode": "single",
  "node_count": 2,
  "official_only": false,
  "ok_count": 2,
  "points_charged": 2,
  "request_params": {
    "count": 4
  },
  "status": "done",
  "targets": [
    "www.example.com"
  ]
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the test |

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `is_public` | boolean · obligatorio | true: shared publicly; false: only those who have its link can read it |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `api` | [APITestView](#object-apitestview) | API checks (kind api) only: the request, the checks and how many nodes passed. Only the test's owner can read such a test at all |
| `created_at` | string (RFC 3339) | When it was started |
| `expires_at` | string (RFC 3339) | The test and its results are deleted then |
| `finished_at` | string (RFC 3339) | When it ended; absent while it runs |
| `free` | boolean | Ran only on the caller's own nodes; nothing was charged |
| `id` | string | ID of the test |
| `ip_version` | `4`, `6` | The request's selection.ip_version; absent when it had none |
| `is_public` | boolean | Shared publicly; otherwise reachable by its unguessable link only (noindex) |
| `kind` | `http`, `ping`, `tcping`, `dns`, `cdn`, `trace`, `mtr`, `hijack`, `ping_stream`, `tcping_stream`, `ipv6check`, `doh`, `dot`, `doq`, `dnscompare`, `tls`, `api` | Kind of test |
| `mine` | boolean | The caller may stop and share this test: the member who started it (with an API key: one with the test scope), or the guest who did, from the same address. Absent for everybody else, and in exports |
| `mode` | `single`, `batch`, `compare` | single: one target; batch: several; compare: two on the same nodes |
| `node_count` | integer | Nodes it runs on |
| `notices` | lista de [Notice](#object-notice) | What the caller should know about how the test ran; the UI shows message_key in the user's language |
| `official_only` | boolean | The request carried credentials, or named a private encrypted DNS resolver (an account's DoH URL or DoT host), so only official nodes ran it |
| `ok_count` | integer | Results that went well. While the test runs, only GET /tests/{id} counts them; elsewhere it is 0 until the test ends |
| `points_charged` | integer | Points of the quota it cost; 0 until the test ends |
| `query_type` | string | Resolver comparisons (dnscompare) only: the record type every resolver was asked (params.type, upper case; A when the request had none) |
| `recursion` | boolean | Full recursion mode (doh, dot and, since v1.3, doq and dns): every node asked a one-time name of its own; the results carry the resolver egress once it is collected |
| `request_params` | object | The request's params as they were sent, for a rerun with the same settings; a parameter that was left out is not here (its default applies). What is in it depends on the caller. For whom mine is true: every parameter, where what may be secret reads \*\*\* and has to be entered again (the values of headers, the values of query and path parameters and the fragments of URLs, the TLS name of a private resolver, a keyword that looks like a credential, any parameter this version does not know). For everybody else, and in exports: only plain settings, that is method, http_version, type, transport, protocol, starttls, port, count, interval_ms, size_bytes, timeout_ms, duration_sec, max_redirects, max_hops, queries, rounds, trace, do, cd, nsid, padding and recursion, and of a resolver comparison the resolvers that are system or a public preset (list-encdns-resolvers); others are left out without a mark, so the list may be incomplete. Absent when there is nothing to show |
| `request_targets` | lista de string | IPv6 readiness checks (ipv6check) only: the request's targets in order, for a rerun (targets lists the names checked, the www names added free among them). A URL keeps its scheme, port and path, its host in lower case; its user info, query, path parameters (;name=value) and fragment are left out, so a rerun does not carry them. A target whose URL is the one its bare host name gives (`https://host`) is that host name. Absent for other kinds and when the stored plan lacks them: a rerun then uses targets |
| `resolvers` | lista de [CompareResolver](#object-compareresolver) | Resolver comparisons (dnscompare) only: params.resolvers as the request gave them (protocol in lower case, server trimmed), in order: NodeResult.resolver and DNSCompareResolverView.resolver index it. The values of a DoH server's query and path parameters and its fragment read \*\*\* as in targets (since v1.5, path parameters since 2026-12-26) |
| `retries` | lista de [TestRetry](#object-testretry) | The retries of this test, the oldest first; for a node that is in several, the last one counts. The figures and results of this test are always those of its first run. Not in the history (retry_count is); absent when there are none |
| `retry_count` | integer | How many retries this test has; absent when there are none |
| `retry_of` | string | This test is a retry (retry-test) of some nodes of that one; absent otherwise. It is shared, kept and deleted with that test, and the history does not list it |
| `retry_until` | string (RFC 3339) | The caller may retry failed nodes of this test (retry-test) until then: 24 hours after its end, or a few minutes before the test is deleted (expires_at) when that comes first. Absent when that is not possible: it runs, that time is over, it has 10 retries, its kind or mode has no retries, it is a retry or a monitor run itself, or somebody else's (mine) |
| `status` | `running`, `done`, `cancelled`, `failed` | running; done; cancelled: stopped; failed: it could not run |
| `targets` | lista de string | The request's targets in order, as every view of the test shows them (since v1.5, path parameters since 2026-12-26): the values of query and path parameters (;name=value) and the fragment read \*\*\* (parameter names are kept: ?access_token=\*\*\*, ;jsessionid=\*\*\*, #\*\*\*), and targets of this test that would read the same are numbered (\*\*\*~2, \*\*\*~3, … by their position), so two targets never read alike. The owner sees the same; the center keeps the original to run the test (notice query_hidden says something is hidden) |

## Detener una prueba {#cancel-test}

`POST /api/v1/tests/{id}/cancel` · Permiso: Ejecutar pruebas

Stop a running test

```sh
curl -X POST https://www.cloud.me/api/v1/tests/t4fK9sQ2mXzB7aLwP1cVeYd/cancel \
  -H "Authorization: Bearer $CMT_API_KEY"
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the test |

**Respuesta** `204`

Sin contenido.

## Reintentar los nodos fallidos de una prueba {#retry-test}

`POST /api/v1/tests/{id}/retry` · Permiso: Ejecutar pruebas

```sh
curl https://www.cloud.me/api/v1/tests/t4fK9sQ2mXzB7aLwP1cVeYd/retry \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "node_ids": [
    "n9wXe2LmR5aJ",
    "n3kP8sVq1ZtB"
  ]
}'
```

```json
{
  "id": "t8cJ2rHn5WqT0yGbD6uMxZk",
  "node_ids": [
    "n9wXe2LmR5aJ"
  ],
  "points": 1,
  "skipped": [
    {
      "node_id": "n3kP8sVq1ZtB",
      "reason": "not_failed"
    }
  ]
}
```

Runs a finished test again on nodes of it that failed, with the settings it was started with. Only who started the test may: the member, an API key of theirs with the test scope, or the guest from the same address (`forbidden` otherwise). The test itself, its figures and its results stay as they are; the retry is a test of its own, listed in `retries` of the test's summary.

A retry is checked, limited and charged like any new test on these nodes: the target rules, opt-outs, quota, rate limits, the captcha of guests, and whether the nodes are online now. Everything that refuses a new test (create-test) can refuse a retry. In addition:

- `test_running` (409): the test has not ended, or every node asked for is being retried right now.
- `retry_expired` (409): the test ended more than 24 hours ago, or is deleted (`expires_at`) before a retry could end.
- `retry_limit` (409): a test has at most 10 retries (`details.scope` test), one of its nodes at most 3 (`details.scope` node); `details.max` is the number.
- `nothing_to_retry` (409): none of the nodes asked for failed.
- `retry_not_supported` (422): only tests of one target of the kinds http, ping, tcping, dns, cdn, trace, mtr, doh, dot, doq and tls can be retried, not batches, comparisons, continuous tests, monitor runs or retries.

Nodes that cannot be retried are left out and listed in `skipped` with the reason; when none is left, the request is refused, with the same list in `details.skipped`.

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the test whose nodes to retry |
| `Idempotency-Key` (encabezado) | string | A key of the caller's choice for this one retry (letters, digits, - and _; at most 64). A request sent again with it starts nothing: it is answered with the retry the first one started. The same key with other node_ids is refused (conflict, details.reason idempotency_mismatch) |

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `captcha_token` | string (≤ 2048) | Cloudflare Turnstile token; required for guests |
| `node_ids` | lista de string | The nodes to try again, of the test's own; empty or left out: every node whose latest result is not a success. A node counts as failed when its result is not ok, or its answer is an error (an HTTP status of 400 or above, a DNS answer other than NOERROR and NXDOMAIN, a certificate that did not verify) |

**Respuesta** `201`

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` | string | ID of the retry, a test of its own: follow it with GET /tests/{id}/events, read it with GET /tests/{id} |
| `node_ids` | lista de string | The nodes it runs on |
| `points` | integer | Points it holds until it ends, as a new test on these nodes would; only what succeeds is charged. 0: free (the caller's own nodes) |
| `skipped` | lista de [RetrySkip](#object-retryskip) | The nodes that were asked for and are not retried; they cost nothing |

## Listar los resolvedores DNS públicos {#list-encdns-resolvers}

`GET /api/v1/encdns/resolvers` · Permiso: Solo lectura

Public resolver presets of the encrypted DNS tests

```sh
curl https://www.cloud.me/api/v1/encdns/resolvers \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "recursion": false,
  "resolvers": [
    {
      "doh": "https://cloudflare-dns.com/dns-query",
      "dot": "one.one.one.one",
      "id": "cloudflare",
      "name": "Cloudflare"
    }
  ]
}
```

Well-known public resolvers with their DoH URL (a `doh` target) and DoT host (a `dot` target), in display order. Any other resolver can be tested as well; a private one (an account's DoH URL or DoT host) runs on official nodes only.

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `recursion` | boolean | Full recursion mode is available: create-test accepts params.recursion for doh, dot and (since v1.3) dns tests, on the node's system resolver as well as on a named one (otherwise invalid_request, details.reason recursion_unavailable; AAAA also where the mode has no IPv6 answers) |
| `resolvers` | lista de [EncDNSResolver](#object-encdnsresolver) | The resolvers, in the order to show them |

## Objetos {#objects}

### APIAuth {#object-apiauth}

| Nombre | Tipo | Descripción |
|---|---|---|
| `name` | string (≤ 256) | header only: name of the header, e.g. X-API-Key |
| `type` | `bearer`, `basic`, `header` · obligatorio | bearer: Authorization: Bearer &lt;value>; basic: user name and password; header: &lt;name>: &lt;value> |
| `username` | string (≤ 256) | basic only: user name. Reads \*\*\* in every answer |
| `value` | string (≤ 1024) | The token, password or header value. Reads \*\*\* in every answer |

### APIBody {#object-apibody}

| Nombre | Tipo | Descripción |
|---|---|---|
| `content` | string (≤ 16384) · obligatorio | The body, at most 16384 bytes; { {$uuid}} and { {$timestamp}} are replaced by the node. Reads \*\*\* in every answer |
| `type` | `json`, `form`, `text` · obligatorio | Sets Content-Type unless a header does: application/json, application/x-www-form-urlencoded or text/plain. json must be valid JSON |

### APICheck {#object-apicheck}

| Nombre | Tipo | Descripción |
|---|---|---|
| `name` | string (≤ 256) | header: name of the header; json: path of the field, such as data.items[0].id (a key with a dot: ["a.b"]) |
| `op` | `in`, `lte`, `exists`, `eq`, `ne`, `contains`, `not_contains`, `gt`, `lt` · obligatorio | status: in; time: lte; header: exists, eq, contains; body: contains, not_contains; json: exists, eq, ne, contains, gt, lt |
| `type` | `status`, `time`, `header`, `body`, `json` · obligatorio | status: the status code; time: the total time; header: a response header; body: the text of the answer; json: a field of a JSON answer. Only the first 2 MB of a body are looked at |
| `want` | string (≤ 1024) | The value it is held against. status: codes and ranges, such as 200,201,300-399; time: milliseconds; exists: none |

### APICheckResult {#object-apicheckresult}

| Nombre | Tipo | Descripción |
|---|---|---|
| `actual` | string | What the answer had, at most 256 bytes; never with a body check; deleted with the excerpt 7 days after the test |
| `cut` | boolean | actual was longer |
| `ok` | boolean | The condition holds |
| `reason` | `missing`, `not_json`, `truncated`, `encoded`, `not_number`, `no_response` | Why it could not be judged: missing: no such header or field; not_json: the answer is no JSON; truncated: the answer is over 2 MB; encoded: the answer came compressed; not_number: gt or lt on something that is no number; no_response: there is no answer, or none before the time ran out |

### APIHeader {#object-apiheader}

| Nombre | Tipo | Descripción |
|---|---|---|
| `name` | string (≤ 256) · obligatorio | Name of the header |
| `value` | string (≤ 1024) · obligatorio | Its value; { {$uuid}} and { {$timestamp}} are replaced by the node (an ID of its own, the time in seconds). Reads \*\*\* in every answer |

### APINodeResult {#object-apinoderesult}

| Nombre | Tipo | Descripción |
|---|---|---|
| `checks` | lista de [APICheckResult](#object-apicheckresult) | One entry per condition of TestSummary.api.checks, in their order; empty without an answer |
| `excerpt` | string | With capture: the first 4 KB of the answer's text; absent once it was deleted, 7 days after the test (see APIRequest.capture) |
| `passed` | boolean | There is an answer and every check passed |
| `redirect_outside` | string | The answer is a redirect to this host, which is outside the domain of the URL: it was not followed, and the checks judged the redirect itself. The host of the URL itself means that the redirect leads from https to http. Deleted with the excerpt 7 days after the test |
| `sent` | boolean | The whole request went out. With a writing method and no answer the server may have carried it out (error_reason sent_no_answer). false: it was not sent completely; the server may have seen the beginning. With error_code stale_task it is not known: the node refused a copy of the task, and an earlier one may have run |

### APIRequest {#object-apirequest}

| Nombre | Tipo | Descripción |
|---|---|---|
| `auth` | [APIAuth](#object-apiauth) | Credentials, sent as a header |
| `body` | [APIBody](#object-apibody) | Request body; not with GET, HEAD or OPTIONS |
| `capture` | boolean | Bring back the first 4 KB of the answer's text, shown to you for 7 days. Only for a domain you have proven to be yours, over https and without resolve_ip. An API key without the test scope is not shown it (TestSummary.api.answers_hidden). On its way from the node to our database the answer lies in an internal queue for up to 24 hours; after that only encrypted copies are kept, in our encrypted database backups for some weeks longer |
| `checks` | lista de [APICheck](#object-apicheck) | What the answer must be like, judged on the node. None: the status is 200 to 399 |
| `headers` | lista de [APIHeader](#object-apiheader) | Request headers. Refused are Host, X-CloudMe-Test, Expect, headers about the connection and headers that lead to another host or path (X-Forwarded-Host, X-Original-URL and the like); headers that name another method (X-HTTP-Method-Override and the like) with GET, HEAD and OPTIONS; User-Agent with a writing method: such a request always says who sends it |
| `http_version` | `auto`, `1.1`, `2`, `3` | auto (the default): what the server offers |
| `max_redirects` | integer (≥ 0, ≤ 5) | Redirects to follow; 0 (the default): none, the redirect is the answer. Followed only within the domain of the URL (from api.example.com to example.com and every name below it) and never from https to http; a redirect that leads elsewhere is the answer (NodeResult.api.redirect_outside). Always 0 with a writing method |
| `method` | `GET`, `HEAD`, `OPTIONS`, `POST`, `PUT`, `PATCH`, `DELETE` · obligatorio | GET, HEAD and OPTIONS may go to any public target. POST, PUT, PATCH and DELETE go only to a domain you have proven to be yours (/account/domains), over https with a certificate valid for the host, from at most 10 nodes, and are sent at most once per node |
| `resolve_ip` | string (≤ 64) | Connect to this address instead of looking the host up. Not with a writing method |
| `timeout_ms` | integer (≥ 1000, ≤ 30000) | Longest time for the whole request, milliseconds; 10000 when left out |

### APITestView {#object-apitestview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `answers_hidden` | boolean | The caller is an API key without the test scope: what servers answered (response headers, addresses of redirects, values the checks found, the excerpt) and the whole address and conditions of the request are left out. Status, times and whether each check passed are there |
| `checks` | lista de [APICheck](#object-apicheck) | The conditions in effect, the default one included, want as in request.checks; NodeResult.api.checks has a result for each, in this order |
| `failed_check_nodes` | integer | Nodes that got an answer with at least one check failed |
| `failed_nodes` | integer | Nodes without an answer, for whatever reason |
| `passed_nodes` | integer | Nodes that got an answer with every check passed |
| `request` | [APIRequest](#object-apirequest) | The request as it was sent, for its owner: header values, credentials and the body read \*\*\*, and so does what the checks look for (want, but for status codes and times) once the request is deleted, and in lists and exports |
| `settings_kept` | boolean | The request is still kept with its values, so the test can be run again (CreateTestRequest.repeat). They are kept encrypted and deleted 24 hours after it ended; encrypted database backups hold the encrypted copy for some weeks longer |
| `test_header` | string | Writing methods only: the value of the header X-CloudMe-Test, the same in the request of every node, by which the test is found in the server's logs. It is not the test's ID and opens nothing |
| `url` | string | The whole address of the request, the values of its query and path parameters (;name=value) as \*\*\*. Only with one test read by itself, and only while settings_kept; targets has scheme, host and port |
| `write` | boolean | A writing method: every node sent the request at most once |

### AnswerGroup {#object-answergroup}

| Nombre | Tipo | Descripción |
|---|---|---|
| `answers` | lista de string | "TYPE data", sorted, at most 20 |
| `digest` | string | Short name of the answer; results of the group carry it as answer_digest |
| `nodes` | integer | Nodes that got it |
| `rcode` | string | Response code of the DNS answer, e.g. NOERROR |

### BGPView {#object-bgpview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `asns` | object | By AS number, written as a decimal string: the AS's names. Every ips[].asn has an entry here |
| `ips` | object | By address in canonical text (an IPv6 address as RFC 5952 writes it, an IPv4-mapped IPv6 address by its IPv4 form): the route the address is in |

### CDNAddress {#object-cdnaddress}

| Nombre | Tipo | Descripción |
|---|---|---|
| `asn` | integer | Number of the network (AS number) |
| `cdn_vendor` | string | The CDN it belongs to, as a code |
| `city_geoname_id` | integer | City, as a GeoNames ID |
| `country_code` | string | Where it is: country or region, ISO 3166-1 alpha-2 |
| `ip` | string | The address |
| `nodes` | integer | Nodes that were sent to it |
| `region_code` | string | Province or state, ISO 3166-2, e.g. CN-GD |
| `share` | number | Fraction of the nodes with an answer, 0..1 |

### CDNRegion {#object-cdnregion}

| Nombre | Tipo | Descripción |
|---|---|---|
| `ips` | lista de string | The addresses they were sent to |
| `nodes` | integer | Nodes in this area |
| `region` | string | cn:&lt;ISO 3166-2> on the mainland, hmt:&lt;country>, overseas:&lt;country> |

### CDNView {#object-cdnview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `ips` | lista de [CDNAddress](#object-cdnaddress) | The addresses the nodes were sent to |
| `regions` | lista de [CDNRegion](#object-cdnregion) | The same by area |

### CompareResolver {#object-compareresolver}

| Nombre | Tipo | Descripción |
|---|---|---|
| `http_version` | string | doh only: auto, 1.1, 2 or 3 |
| `method` | string | doh only: post, get or json |
| `protocol` | `system`, `udp`, `tcp`, `doh`, `dot`, `doq` | system: the node's own resolver; udp and tcp: plain DNS; doh, dot, doq: encrypted DNS |
| `server` | string | None for system; an IP address or ip:port for udp and tcp; a URL for doh; a host or host:port for dot and doq |
| `tls_name` | string | dot and doq only: the name to check the certificate against, when it is not the server's |

### DNSCompareResolverView {#object-dnscompareresolverview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `answered` | integer | Results with a DNS answer (any response code) |
| `checked` | integer | Answers checked against the baseline (record types A and AAAA, when one could be had) |
| `consistent` | integer | Checked answers consistent with the baseline (same addresses, network or CDN); at most checked |
| `fastest` | lista de string | Countries and regions (ISO codes of the nodes' locations) where this resolver had the lowest median time among the resolvers that answered there |
| `median_ms` | number | Median time of the answered results: the query time of plain DNS, the first query including the handshakes of encrypted DNS; -1 when none |
| `median_reused_ms` | number | Encrypted DNS: median query on an open connection; -1 when none (and for plain DNS) |
| `nodes` | integer | Results counted: ok, or failed for a reason of the resolver (node timeouts, cancelled tasks and nodes that cannot run the resolver's protocol excluded) |
| `resolver` | integer | Index into params.resolvers |
| `unsupported` | integer | Nodes of the test that cannot run this resolver's protocol (DoQ needs a server build; a resolver address of a family the node lacks): no task was sent to them |
| `verdicts` | object | Verdict → nodes (as NodeResult.verdict) |

### DNSCompareTargetView {#object-dnscomparetargetview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `resolvers` | lista de [DNSCompareResolverView](#object-dnscompareresolverview) | One per params.resolvers entry, in that order |
| `target` | string | The name asked |

### DNSCompareView {#object-dnscompareview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `targets` | lista de [DNSCompareTargetView](#object-dnscomparetargetview) | One entry per name asked |

### EncDNSResolver {#object-encdnsresolver}

| Nombre | Tipo | Descripción |
|---|---|---|
| `doh` | string | DNS over HTTPS URL (a doh target); absent when the operator offers none |
| `doq` | string | DNS over QUIC host (a doq target, UDP port 853); absent when the operator offers none |
| `dot` | string | DNS over TLS host (a dot target, port 853); absent when the operator offers none |
| `id` | string | Stable identifier (lower case), for UI state and links |
| `name` | string | Operator display name, the same in every language |

### EncDNSTargetView {#object-encdnstargetview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `alt_svc_h3` | boolean | DoH: the resolver offered HTTP/3 to at least one node |
| `answer_groups` | lista de [AnswerGroup](#object-answergroup) | The nodes by the answer they got |
| `answered` | integer | Results whose first query got a DNS answer |
| `checked` | integer | Answers that were checked: against the baseline (types A and AAAA), or in full recursion mode against what our authoritative server answers. An answer nothing could be compared with (another record type, no baseline, an empty answer, SERVFAIL or REFUSED) is not checked and gets no verdict |
| `consistent` | integer | Checked answers that are consistent (same addresses, network or CDN as the baseline; in full recursion mode exactly the expected addresses); at most checked |
| `health_score` | integer | 0–100: availability 50 %, latency 30 % (median query on an open connection, 20 ms full, 300 ms none), consistency 20 % (consistent of checked); a part that does not apply (no query on an open connection, checked 0) is left out and the others are scaled to 100; display only |
| `median_cold_ms` | number | Median first query including the handshakes; -1 when none |
| `median_reused_ms` | number | Median query on an open connection; -1 when none |
| `nodes` | integer | Results counted (node_timeout and cancelled slots excluded) |
| `reasons` | object | Reason code → nodes |
| `recursion` | boolean | Full recursion mode: every node asked a one-time name, so no answer came from a cache |
| `target` | string | The resolver as TestSummary.targets shows it (the values of a DoH URL's query and path parameters and its fragment read \*\*\*) |
| `verdicts` | object | Verdict → nodes |

### EncDNSView {#object-encdnsview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `targets` | lista de [EncDNSTargetView](#object-encdnstargetview) | One entry per resolver |

### Enrichment {#object-enrichment}

| Nombre | Tipo | Descripción |
|---|---|---|
| `asn` | integer | Number of the network (AS number) |
| `cdn_vendor` | string | The CDN the address belongs to, as a code; absent when it is none we know |
| `city_geoname_id` | integer | City, as a GeoNames ID |
| `country_code` | string | Where that address is: country or region, ISO 3166-1 alpha-2 |
| `isp_code` | string | Operator in mainland China |
| `region_code` | string | Province or state, ISO 3166-2, e.g. CN-GD |
| `resolved_ip` | string | The address the node connected to |

### IPv6Item {#object-ipv6item}

| Nombre | Tipo | Descripción |
|---|---|---|
| `code` | `aaaa`, `dns_v6`, `web_v6`, `consistent`, `reachability`, `performance` | aaaa: the name has IPv6 addresses; dns_v6: its name servers answer over IPv6; web_v6: the site opens over IPv6; consistent: with the same content as over IPv4; reachability: from how many nodes; performance: how fast |
| `node_ids` | lista de string | Nodes the reasons are about |
| `pass` | boolean | performance is shown only and always passes |
| `reasons` | lista de string | ipv6Reason.&lt;code> |
| `value` | number | reachability only, always present there (also when it is 0): share of the nodes that took part and opened the site over IPv6, 0..1; 0 when no node took part (few_nodes is then true). Absent on the other items |

### IPv6Node {#object-ipv6node}

| Nombre | Tipo | Descripción |
|---|---|---|
| `local_aaaa` | boolean | The node's own resolver returned AAAA records |
| `node` | [NodeInfo](#object-nodeinfo) | The node |
| `v4` | [IPv6Path](#object-ipv6path) | Over IPv4 |
| `v6` | [IPv6Path](#object-ipv6path) | Over IPv6 |

### IPv6Path {#object-ipv6path}

| Nombre | Tipo | Descripción |
|---|---|---|
| `connect_ms` | number | -1 without data |
| `http_status` | integer | HTTP status code; absent without an answer |
| `ping_by` | `icmp`, `tcp` | tcp when ICMP got no reply and TCPing was used |
| `ping_ms` | number | -1 when neither ICMP nor TCP answered |
| `status` | string | Status of the HTTP task; empty when it has no result |
| `ttfb_ms` | number | -1 without data |

### IPv6Perf {#object-ipv6perf}

| Nombre | Tipo | Descripción |
|---|---|---|
| `v4_connect_ms` | number | TCP connection over IPv4, milliseconds; -1 without data |
| `v4_ping_ms` | number | Ping over IPv4, milliseconds; -1 without data |
| `v4_ttfb_ms` | number | First byte over IPv4, milliseconds; -1 without data |
| `v6_connect_ms` | number | TCP connection over IPv6, milliseconds; -1 without data |
| `v6_ping_ms` | number | Ping over IPv6, milliseconds; -1 without data |
| `v6_ttfb_ms` | number | First byte over IPv6, milliseconds; -1 without data |

### IPv6Records {#object-ipv6records}

| Nombre | Tipo | Descripción |
|---|---|---|
| `a` | lista de string | IPv4 addresses |
| `aaaa` | lista de string | IPv6 addresses |
| `cname` | lista de string | The canonical name when the checked name is an alias; A and AAAA are then the final addresses |
| `ns` | lista de string | Name servers |
| `ns_with_aaaa` | lista de string | Name servers that have an IPv6 address |

### IPv6Report {#object-ipv6report}

| Nombre | Tipo | Descripción |
|---|---|---|
| `few_nodes` | boolean | Fewer than 3 nodes took part: show hints.few_nodes |
| `items` | lista de [IPv6Item](#object-ipv6item) | The checks, one by one |
| `name` | string | The name checked |
| `nodes` | lista de [IPv6Node](#object-ipv6node) | What each node measured over IPv4 and over IPv6 |
| `perf` | [IPv6Perf](#object-ipv6perf) | Medians over the nodes |
| `records` | [IPv6Records](#object-ipv6records) | DNS records of the name |
| `verdict` | `full`, `partial`, `none` | full: every check but performance passed; partial: some did not; none: the name has no IPv6 address |

### NodeCountry {#object-nodecountry}

| Nombre | Tipo | Descripción |
|---|---|---|
| `count` | integer | The test's nodes in it |
| `country` | string | The country or region code of NodeInfo.country_code, in upper case (ISO 3166-1 alpha-2; CN is mainland China, HK, MO and TW are their own). Empty: nodes the center has no country for |

### NodeISP {#object-nodeisp}

| Nombre | Tipo | Descripción |
|---|---|---|
| `kind` | `carrier`, `cloud` | carrier: a network operator (broadband, mobile, backbone), named in the node's name outside the mainland; cloud: a cloud platform or hosting company, shown only in the node's details |
| `names` | object | Names by UI language (zh-CN, zh-TW, en, ja, ko, es, ru, pt-BR); en is always present and stands in for a language without a name |

### NodeInfo {#object-nodeinfo}

| Nombre | Tipo | Descripción |
|---|---|---|
| `asn` | integer | Number of the network (AS number) |
| `broad_only` | boolean | The node takes only broad picks for now: not a pick by mainland province, operator code, network, node ID or reuse_test_id |
| `capabilities` | lista de string | What the node can do, as codes, e.g. ipv6, raw_socket or http3 |
| `city_geoname_id` | integer | City, as a GeoNames ID |
| `country_code` | string | Country or region, ISO 3166-1 alpha-2 |
| `district_geoname_id` | integer | A place within the node's city its host chose (GeoNames ID; named in the city names of its country); the node name shows it after the city |
| `id` | string | ID of the node |
| `is_phone` | boolean | The node is a rooted Android phone (v1.5). This says what the device is, not which network it is on: whether it is on a mobile network now is node_type (the class of the network of its current address, which also prices it and decides the mobile network filter). Its display name is its place and the type word of phones: no operator (isp_code, asn and isp follow the network it is on) and not the type word of node_type, so it keeps its name and number when it switches between Wi-Fi and mobile data or to another operator. Absent: not a phone |
| `isp` | [NodeISP](#object-nodeisp) | The operator of the node's AS when the operator table the site loads does not name it: an administrator's override, or the registered name of an AS outside the table. Absent: read the table by asn (or nothing is known) |
| `isp_code` | `telecom`, `unicom`, `mobile`, `cbn`, `cernet`, `bgp`, `other` | Operator in mainland China |
| `kinds` | lista de string | The task types the node takes now, when it does not take every one (its host restricted them, or it is new and takes only http, dns, tcping and ping): http, ping, tcping, dns, trace, mtr, ping_stream, tcping_stream, pollution_probe, doh, dot, doq, tls, api. A test whose tasks include another type does not use the node (cdn: dns and http; hijack: dns, pollution_probe and http; tls: tls and http; ipv6check: dns, http and ping; dnscompare: its resolvers' types). Absent: every type, api on official nodes only |
| `network` | string | The network the node shows, the value selection.networks takes for it (v1.4.1): an operator ID of the operator table, or AS&lt;number> when isp names the operator. It can change: it becomes AS&lt;number> when an administrator names the AS and the operator ID again when that name is removed, and an operator ID when the operator table comes to list the AS. Absent: none known |
| `network_kind` | `carrier`, `cloud` | carrier: a network operator (selection.networks takes the node outside mainland China only); cloud: a cloud provider (anywhere) |
| `node_type` | `idc`, `home`, `mobile` | The class of the network (ASN) of the address the node comes over, for every platform (v1.5: a rooted Android phone too, by the address of its latest connection, whatever it reports about its network): idc: a data center; home: a fixed (home) network; mobile: a mobile network; empty: unknown |
| `official` | boolean | An official node (one of ours); absent: a community node. Tests that must stay on official nodes (STARTTLS, a request that carries credentials, a private DoH or DoT resolver) run on these only |
| `online` | boolean | Connected now |
| `region_code` | string | Province or state, ISO 3166-2, e.g. CN-GD |
| `seq` | integer | The number of the node among the nodes whose display names would otherwise be equal: a name ends in " 2", " 3", … when seq is 2 or more (absent, 0 and 1: no number). Changed in v1.4: nodes are numbered by the name the v1.4 rule builds (the place with the district, the operator shown, which outside mainland China is the carrier of the AS and never a cloud platform, and the type word of home and mobile nodes; v1.5: for a phone no operator and always the type word of phones, see is_phone), so a client must build names by that rule (the site's @cmt/geo nodeName and the operator table); names built by an older rule can show two nodes alike |

### NodeResult {#object-noderesult}

| Nombre | Tipo | Descripción |
|---|---|---|
| `answer_digest` | string | Encrypted DNS tests (doh, dot, doq) and the encrypted resolvers of a resolver comparison: the group of this node's answer (EncDNSTargetView.answer_groups[].digest) |
| `api` | [APINodeResult](#object-apinoderesult) | API checks (api) only: whether the checks passed, and the excerpt. result has the shape of an HTTP result (result-http.json). Absent when the node told nothing of a request: with error_code node_busy, unsupported or invalid_params nothing was sent, and the test can be started again; otherwise (a timeout, node_offline, stale_task) it is not known whether a request went out |
| `cert_hidden` | `differs`, `unconfirmed` | Encrypted DNS (doh, dot, doq; also the encrypted resolvers of a resolver comparison), HTTP results (also those of CDN, hijack, IPv6 and TLS inspection tests) and TLS inspections (tls, whose tls_detail.chain is hidden the same way): why the certificates in result.tls.certs have no subject, issuer or names (only their validity is shown). differs: the leaf key is not one the server is known to use (a key our official nodes saw, or one that verified on at least two nodes of the test in other networks), so the session may have gone through a TLS inspection device; unconfirmed: no such reference exists and the key is not the one most of the test's nodes reported (at least two of them in known networks other than this node's), the result has no leaf key (HTTP results of agents before 1.3.0), or it was sent before the test's other results could confirm it (the live event stream and its replay; get-test and the JSON export decide). HTTP keys are compared per target and final host. Absent: the key is confirmed, or there is no certificate. A session that did not verify (result.tls.verified false) carries only the validity of its certificates even when cert_hidden is absent |
| `egress` | lista de [ResolverEgress](#object-resolveregress) | Full recursion mode only (doh, dot, dns): where the resolver's queries for this node's one-time name reached our authoritative server from |
| `enrichment` | [Enrichment](#object-enrichment) | What is known of the address the node connected to; absent when it connected to none |
| `error_code` | string | What failed, as a code: timeout, dns_failed, connect_refused, connect_failed, tls_failed, http_failed, blocked_by_policy, invalid_params, node_busy, node_limit_reached, unsupported, internal, node_offline or stale_task (API checks: the node refused a writing request that was not fresh; whether an earlier copy of it ran is not known); absent when the test went well |
| `error_reason` | string | Failed or timed-out results of agents 1.0.1 and later: what failed and how, more precisely than error_code, whose meaning does not change (for example tls_reset: TCP connected, then the connection was reset during the TLS handshake). Empty when nothing more specific is known. Values: dns_failed, dns_timeout, dns_not_found, dns_no_address, connect_refused, connect_timeout, host_unreachable, tls_reset, tls_closed, tls_timeout, tls_handshake_failed, tls_cert_invalid, conn_reset, conn_closed, http_timeout, and for encrypted DNS (agents 1.2.0 and later) dns_malformed, doh_status, doh_not_dns, and for TLS inspections with STARTTLS (agents 1.3.0 and later) starttls_refused, starttls_failed; newer agents may add others (lowercase letters, digits and _, at most 40 characters) |
| `finished_at` | string (RFC 3339) | Result completion time (test_results.created_at, RFC 3339 UTC). Used only to order results. Node clocks may differ by a few seconds, so this is unsuitable for displaying the exact completion time. Omitted when unavailable. |
| `flags` | lista de string | Judged when the result was stored, with the node's self-measurement of that time (a live result: the one at hand), and never changed afterwards. weak_cpu: by the node's own measurement (overhead), its processing may have added at least 5 ms and at least 10% to the result's main time (trace and MTR, which have no main time: at least 5 ms; never on a result without overhead); high_load: the 1-minute load at the end of the task was at least the node's CPU count (a node that had not measured itself: 2 on routers, 8 on other nodes). Results stored before v1.2: never weak_cpu, high_load by the 2/8 rule |
| `hops` | lista de [TraceHop](#object-tracehop) | Traceroute and MTR: every hop with its network and location |
| `kind` | `http`, `ping`, `tcping`, `dns`, `trace`, `mtr`, `ping_stream`, `tcping_stream`, `pollution_probe`, `doh`, `dot`, `doq`, `tls`, `api` | Agent task kind (CDN, hijack and TLS inspection tests run several per node) |
| `load1` | number | Load of the node's system when it answered (average of one minute) |
| `node` | [NodeInfo](#object-nodeinfo) | The node |
| `overhead` | [ResultOverhead](#object-resultoverhead) | How much the node's own processing may have added to the result's times, estimated when the result was stored; absent when the node had not measured itself (agents before 1.2), for a result that is not ok, for a result stored before v1.2 and for a node without a result |
| `reasons` | lista de string | Why the verdict, as codes. Hijack tests: dns_outside_baseline, local_answer, pollution_answer, keyword_missing, redirect_outside_baseline, title_differs. Encrypted DNS tests and dns tests in full recursion mode: port_refused, ip_timeout, conn_reset, sni_reset, http_blocked, cert_untrusted, cert_unknown_key, ede_blocked, nxdomain_vs_baseline, sinkhole_answer, outside_baseline, dns_poisoned, dns_failed |
| `resolver` | integer | Resolver comparisons (dnscompare) only: which resolver this result asked, an index into params.resolvers |
| `result` | object | Agent result; its shape per task kind is defined by the JSON Schemas of the agent protocol (result-&lt;kind>.json). The center reports some times differently and adds fields of its own (v1.3), which are not in those schemas: tcping: stats holds the reported RTTs (each probe's kernel TCP round trip, tcp_rtt_us, where the agent sent one, else the agent's time), agent_stats the agent's own stats, and rx_clock (set by the center) where the reported RTTs come from (kernel, mixed or user); http, in timing and in each hop's timing: connect_ms is the kernel's round trip with connect_clock kernel, total_ms is shortened by the same difference, and agent_connect_ms and agent_total_ms keep the agent's own times. Every timing with a dns_ms (nodes 2.4.0 and later): dns_clock says what the lookup time is worth, and is absent when there is nothing to say: answer is the time of the question that was answered; unsure may contain waiting for the node's own name server; earlier means that the address was known from an earlier request of the same test, so there was no lookup and dns_ms is 0. dns_wait_ms, only with answer, is how long the node had waited for its own name servers before that question, and is in neither dns_ms nor total_ms. A dns test with the node's own resolver has dns_wait_ms beside time_ms, which does not contain it, and system_server, the position of the node's name server that answered when it was not the first. Results of agents before 1.3.0 are as they sent them. HTTP results (since v1.5, path parameters since 2026-12-26): url, every hops[].url and the URLs of the Location and Content-Location headers read like targets (the values of query and path parameters and the fragment \*\*\*; a URL that is one of the test's targets reads as that target does), and the value of every Set-Cookie header reads \*\*\* (the cookie's name and attributes are kept). Link and Refresh are not read field by field: a value with a ?, a # or, in the path of a URL, a ; shows nothing from the first of them on (it reads ?\*\*\*, #\*\*\* or ;\*\*\*; with several links, the later ones and any title after it are hidden too), a value without any of them is shown as it is. A result that would be longer than 32 KB (continuous kinds: 128 KB) is shortened before it is stored (v2.1): shortened is true, long texts, those of the headers first, are cut and end in …, and long lists are cut; numbers, times, addresses and verdicts stay |
| `status` | `ok`, `failed`, `timeout`, `cancelled`, `rejected` | ok; failed; timeout; cancelled: stopped before it ended; rejected: the node did not take it (not charged) |
| `target` | string | The task's target as TestSummary.targets shows it (the values of query and path parameters and the fragment read \*\*\*) |
| `task_id` | string | ID of this result within the test; a later result with the same ID replaces it |
| `tls_detail` | [TLSNodeDetail](#object-tlsnodedetail) | TLS inspections (tls) only: the chain, stapled OCSP response, signed certificate timestamps and HSTS header of the node's session, as the center parsed them (result itself carries none of them raw) |
| `values_hidden` | boolean | HTTP results (since v1.5, path parameters since 2026-12-26): the center hid something of result, which reads \*\*\*: the value of a query or path parameter or the fragment of url, of a hops[].url or of a Location or Content-Location header, what a Link or Refresh header has from its first ? or # on, or from the first ; in the path of a URL, a Set-Cookie value, or a response header that carries a credential (its name is or ends in Authorization, Token, Secret, Password, API-Key or Session-ID). Cookies and credentials are hidden before a result is stored. Absent: nothing of result was hidden (the target may still be, as TestSummary.targets says) |
| `verdict` | `ok`, `hijacked`, `polluted`, `content_mismatch`, `blocked`, `intercepted`, `filtered`, `inconsistent` | Hijack tests (ok, hijacked, polluted, content_mismatch), encrypted DNS tests (ok, blocked, intercepted, filtered, inconsistent; absent when nothing could be concluded, for example an answer that could not be checked) dns tests in full recursion mode (ok, filtered, inconsistent against our authoritative server's answer; a plain DNS answer may also be rewritten on the way; absent for an empty answer, a failure or an answer withheld as local). Resolver comparisons (dnscompare): an encrypted DNS resolver's cell as for encrypted DNS tests; a plain DNS resolver's cell ok or inconsistent only (its answer checked against the baseline) |

### NodeSelection {#object-nodeselection}

| Nombre | Tipo | Descripción |
|---|---|---|
| `count` | integer | Maximum nodes; 0 means the tier maximum. Whatever the tier, continuous ping and TCPing tests (ping_stream, tcping_stream) use at most 100 nodes: a larger count, or node_ids or reuse_test_id naming more usable nodes without a count, is refused with invalid_request (details.reason stream_nodes, details.max 100), and 0 takes at most 100 |
| `ip_version` | integer | 0: any address family, except that ping, continuous ping, traceroute and MTR use IPv4 for domain names (default IPv4); 4 or 6 |
| `isps` | lista de string | telecom \| unicom \| mobile \| cbn \| cernet \| bgp \| other. The operators of mainland China, as in v1.0; other is a node without a mainland operator: most nodes outside mainland China (a node abroad on a mainland carrier's network carries that carrier) and mainland nodes of other networks |
| `networks` | lista de string | Nodes on these networks (v1.4.1), the values of NodeInfo.network: an operator ID of the operator table (digitalocean, hkbn, ...) or AS&lt;number> for an AS whose operator the node information sends (NodeInfo.isp: an AS the operator table does not list, by its registered name, or one an administrator named). A cloud platform's or hosting company's nodes are used anywhere, a network operator's outside mainland China (mainland nodes' operators are isps). With isps, a node matching either is used. AS&lt;number> of an AS the operator table lists is refused (details.reason network_is_operator, details.operator the ID to use), and so is an operator ID whose every AS an administrator named (details.reason network_renamed, details.networks the AS&lt;number> values to use). A monitor keeps the networks it was saved with: sending them back unchanged (saving, pausing, resuming) is accepted. A client that does not know the field leaves it out |
| `node_ids` | lista de string | Exactly these nodes, by ID (GET /nodes lists them), as many as your tier allows |
| `node_types` | lista de string | idc \| home \| mobile: the node type, which is the class of the network (ASN) of the address the node comes over, for every platform (v1.5: a rooted Android phone too, whatever it reports about its network). mobile (a mobile network) is a node on a mobile network's address |
| `regions` | lista de string | continent:AS \| country:JP \| cn:CN-GD \| cn \| hmt \| overseas. A node matching any entry is used. continent:XX (AF AN AS EU NA OC SA) is every node of that continent; Asia (continent:AS) includes mainland China, Hong Kong, Macau and Taiwan. country:XX is one country or region by its ISO 3166-1 code (country:CN is mainland China; country:HK, country:MO and country:TW are Hong Kong, Macau and Taiwan). cn:&lt;ISO 3166-2> is one province of mainland China. The aliases keep their meaning: cn is mainland China, hmt is Hong Kong, Macau and Taiwan, overseas is everywhere else. continent:AS-legacy can appear on monitors saved before v1.1. It means Asia excluding CN/HK/MO/TW, and it can only be kept, not newly set |
| `reuse_test_id` | string | Use the same nodes as this earlier test |

### Notice {#object-notice}

| Nombre | Tipo | Descripción |
|---|---|---|
| `code` | `regions_unavailable`, `mail_ports_blocked`, `query_hidden` | regions_unavailable: some matching nodes were not used because their region is temporarily unavailable; the test ran on the others. mail_ports_blocked (v1.3.1): a TLS inspection left out the matching nodes whose hosting provider blocks outbound connections to its port (mail ports, NodeList.blocked_ports). query_hidden (since v1.5, path parameters since 2026-12-26): a target, or a resolver comparison's resolver, has values of query or path parameters (;name=value) or a fragment, which this test's views show as \*\*\* (the test itself ran with them) |
| `message_key` | string | For this website: the key of the text it shows |

### ResolverEgress {#object-resolveregress}

| Nombre | Tipo | Descripción |
|---|---|---|
| `asn` | integer | Number of the network (AS number) |
| `city_geoname_id` | integer | City, as a GeoNames ID |
| `country_code` | string | Country or region, ISO 3166-1 alpha-2 |
| `hidden` | boolean | The egress is the node's own network: not shown |
| `region_code` | string | Province or state, ISO 3166-2, e.g. CN-GD |

### ResultOverhead {#object-resultoverhead}

| Nombre | Tipo | Descripción |
|---|---|---|
| `ms` | number | Estimated total, tls_ms + parse_ms + wake_ms |
| `parse_ms` | number | HTTP and HTTPS: CPU time of reading the response header, stretched by the load like tls_ms |
| `tls_ms` | number | HTTPS: CPU time of the node's side of the TLS 1.3 handshake (key exchange, certificate checks), stretched by the load when the node had more work than CPUs |
| `wake_ms` | number | How late the node notices that an answer has arrived (scheduling delay), over the round trips in the result's main time |

### RetrySkip {#object-retryskip}

| Nombre | Tipo | Descripción |
|---|---|---|
| `node_id` | string | The node |
| `reason` | `offline`, `busy`, `unavailable`, `retry_limit`, `in_progress`, `not_failed` | offline: not connected now; busy: at its concurrency limit; unavailable: it does not take this test now (paused, removed, over its traffic limit, restricted by its host, or it serves broad picks only); retry_limit: tried again 3 times already; in_progress: another retry of it is still running; not_failed: its latest result is a success |

### TLSCert {#object-tlscert}

| Nombre | Tipo | Descripción |
|---|---|---|
| `ca` | boolean | It may sign other certificates |
| `embedded_scts` | integer | Signed certificate timestamps in the certificate itself |
| `fingerprint` | string | SHA-256 of the certificate (DER), hexadecimal |
| `hidden` | boolean | Only the validity is shown (see NodeResult.cert_hidden) |
| `issuer` | string | Who issued it |
| `key_bits` | integer | RSA: modulus size; ECDSA: curve size |
| `key_type` | `rsa`, `ecdsa`, `ed25519`, `other` | Type of its key |
| `must_staple` | boolean | The certificate asks for a stapled OCSP response (TLS feature status_request) |
| `not_after` | integer | Unix seconds |
| `not_before` | integer | Unix seconds |
| `sans` | lista de string | DNS names and addresses (at most 100) |
| `self_signed` | boolean | It signed itself |
| `serial` | string | Hexadecimal |
| `signature` | string | Signature algorithm, as Go names it (for example SHA256-RSA, ECDSA-SHA384) |
| `subject` | string | Whom it was issued to |

### TLSCertGroup {#object-tlscertgroup}

| Nombre | Tipo | Descripción |
|---|---|---|
| `cert_hidden` | `differs`, `unconfirmed` | Why the leaf has only its validity (NodeResult.cert_hidden) |
| `leaf` | [TLSCert](#object-tlscert) | The certificate of the server itself |
| `leaf_spki` | string | SHA-256 of the leaf's public key, unpadded base64url |
| `nodes` | integer | Nodes that got it |
| `task_ids` | lista de string | The results of the group (NodeResult.task_id) |
| `verified` | integer | Nodes of the group whose chain verified |

### TLSHSTS {#object-tlshsts}

| Nombre | Tipo | Descripción |
|---|---|---|
| `include_subdomains` | boolean | The rule covers the subdomains too |
| `max_age` | integer | Seconds |
| `preload` | boolean | The site asks to be in the browsers' built-in list |
| `present` | boolean | The response carried a valid header |

### TLSNodeDetail {#object-tlsnodedetail}

| Nombre | Tipo | Descripción |
|---|---|---|
| `chain` | lista de [TLSCert](#object-tlscert) | The certificates as the server sent them, leaf first |
| `hsts` | [TLSHSTS](#object-tlshsts) | Absent: not checked (STARTTLS, a port that is not HTTPS), or the HTTP request failed |
| `ocsp` | [TLSOCSP](#object-tlsocsp) | Absent: no stapled response |
| `scts` | lista de [TLSSCT](#object-tlssct) | Signed certificate timestamps, from the handshake and the leaf certificate (none when the chain is hidden) |

### TLSOCSP {#object-tlsocsp}

| Nombre | Tipo | Descripción |
|---|---|---|
| `for_leaf` | boolean | The response is about the leaf certificate (its serial number) |
| `next_update` | integer | Unix seconds; absent when the responder gave none |
| `produced_at` | integer | Unix seconds |
| `revoked_at` | integer | Unix seconds (status revoked) |
| `signature_valid` | boolean | The response's signature verified against the issuer in the chain |
| `status` | `good`, `revoked`, `unknown`, `unparsed` | The certificate status the responder gave; unparsed: the response could not be read |
| `this_update` | integer | Unix seconds |

### TLSSCT {#object-tlssct}

| Nombre | Tipo | Descripción |
|---|---|---|
| `log_id` | string | The log's ID (SHA-256 of its key), base64 |
| `source` | `tls`, `cert` | tls: sent in the TLS handshake; cert: embedded in the leaf certificate |
| `timestamp` | integer | Unix milliseconds |

### TLSTargetView {#object-tlstargetview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `certs` | lista de [TLSCertGroup](#object-tlscertgroup) | The leaf certificates the nodes got, most nodes first |
| `expires_at` | integer | The earliest not_after of the leaf certificates the nodes got, Unix seconds |
| `handshakes` | integer | Results whose main handshake completed |
| `hsts` | integer | Results whose HTTP request found a valid Strict-Transport-Security header |
| `hsts_checked` | integer | Results whose HTTP request answered |
| `nodes` | integer | Results of the target, every status |
| `ocsp_stapled` | integer | Results with a stapled OCSP response |
| `starttls` | `smtp`, `imap`, `pop3` | The protocol the connection began with; absent for TLS from the start |
| `target` | string | The server, as the test was given it |
| `verified` | integer | Results whose chain verified |
| `versions` | lista de [TLSVersionTally](#object-tlsversiontally) | TLS 1.3 to 1.0, newest first |

### TLSVersionTally {#object-tlsversiontally}

| Nombre | Tipo | Descripción |
|---|---|---|
| `no` | integer | Nodes the server answered with an alert or another version |
| `unknown` | integer | Nodes that could not tell: the connection failed, was reset or closed, or ran out of time. Middleboxes on some networks break old versions this way; it is not the server's answer |
| `version` | `TLS 1.3`, `TLS 1.2`, `TLS 1.1`, `TLS 1.0` | The TLS version |
| `yes` | integer | Nodes whose handshake offered only this version completed |

### TLSView {#object-tlsview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `targets` | lista de [TLSTargetView](#object-tlstargetview) | One entry per server |

### TestRetry {#object-testretry}

| Nombre | Tipo | Descripción |
|---|---|---|
| `created_at` | string (RFC 3339) | When it was started |
| `id` | string | ID of the retry, to read its results with GET /tests/{id} |
| `node_ids` | lista de string | The nodes it runs on |
| `status` | `running`, `done`, `cancelled`, `failed` | As the status of a test |

### TestSummary {#object-testsummary}

| Nombre | Tipo | Descripción |
|---|---|---|
| `api` | [APITestView](#object-apitestview) | API checks (kind api) only: the request, the checks and how many nodes passed. Only the test's owner can read such a test at all |
| `created_at` | string (RFC 3339) | When it was started |
| `expires_at` | string (RFC 3339) | The test and its results are deleted then |
| `finished_at` | string (RFC 3339) | When it ended; absent while it runs |
| `free` | boolean | Ran only on the caller's own nodes; nothing was charged |
| `id` | string | ID of the test |
| `ip_version` | `4`, `6` | The request's selection.ip_version; absent when it had none |
| `is_public` | boolean | Shared publicly; otherwise reachable by its unguessable link only (noindex) |
| `kind` | `http`, `ping`, `tcping`, `dns`, `cdn`, `trace`, `mtr`, `hijack`, `ping_stream`, `tcping_stream`, `ipv6check`, `doh`, `dot`, `doq`, `dnscompare`, `tls`, `api` | Kind of test |
| `mine` | boolean | The caller may stop and share this test: the member who started it (with an API key: one with the test scope), or the guest who did, from the same address. Absent for everybody else, and in exports |
| `mode` | `single`, `batch`, `compare` | single: one target; batch: several; compare: two on the same nodes |
| `node_count` | integer | Nodes it runs on |
| `notices` | lista de [Notice](#object-notice) | What the caller should know about how the test ran; the UI shows message_key in the user's language |
| `official_only` | boolean | The request carried credentials, or named a private encrypted DNS resolver (an account's DoH URL or DoT host), so only official nodes ran it |
| `ok_count` | integer | Results that went well. While the test runs, only GET /tests/{id} counts them; elsewhere it is 0 until the test ends |
| `points_charged` | integer | Points of the quota it cost; 0 until the test ends |
| `query_type` | string | Resolver comparisons (dnscompare) only: the record type every resolver was asked (params.type, upper case; A when the request had none) |
| `recursion` | boolean | Full recursion mode (doh, dot and, since v1.3, doq and dns): every node asked a one-time name of its own; the results carry the resolver egress once it is collected |
| `request_params` | object | The request's params as they were sent, for a rerun with the same settings; a parameter that was left out is not here (its default applies). What is in it depends on the caller. For whom mine is true: every parameter, where what may be secret reads \*\*\* and has to be entered again (the values of headers, the values of query and path parameters and the fragments of URLs, the TLS name of a private resolver, a keyword that looks like a credential, any parameter this version does not know). For everybody else, and in exports: only plain settings, that is method, http_version, type, transport, protocol, starttls, port, count, interval_ms, size_bytes, timeout_ms, duration_sec, max_redirects, max_hops, queries, rounds, trace, do, cd, nsid, padding and recursion, and of a resolver comparison the resolvers that are system or a public preset (list-encdns-resolvers); others are left out without a mark, so the list may be incomplete. Absent when there is nothing to show |
| `request_targets` | lista de string | IPv6 readiness checks (ipv6check) only: the request's targets in order, for a rerun (targets lists the names checked, the www names added free among them). A URL keeps its scheme, port and path, its host in lower case; its user info, query, path parameters (;name=value) and fragment are left out, so a rerun does not carry them. A target whose URL is the one its bare host name gives (`https://host`) is that host name. Absent for other kinds and when the stored plan lacks them: a rerun then uses targets |
| `resolvers` | lista de [CompareResolver](#object-compareresolver) | Resolver comparisons (dnscompare) only: params.resolvers as the request gave them (protocol in lower case, server trimmed), in order: NodeResult.resolver and DNSCompareResolverView.resolver index it. The values of a DoH server's query and path parameters and its fragment read \*\*\* as in targets (since v1.5, path parameters since 2026-12-26) |
| `retries` | lista de [TestRetry](#object-testretry) | The retries of this test, the oldest first; for a node that is in several, the last one counts. The figures and results of this test are always those of its first run. Not in the history (retry_count is); absent when there are none |
| `retry_count` | integer | How many retries this test has; absent when there are none |
| `retry_of` | string | This test is a retry (retry-test) of some nodes of that one; absent otherwise. It is shared, kept and deleted with that test, and the history does not list it |
| `retry_until` | string (RFC 3339) | The caller may retry failed nodes of this test (retry-test) until then: 24 hours after its end, or a few minutes before the test is deleted (expires_at) when that comes first. Absent when that is not possible: it runs, that time is over, it has 10 retries, its kind or mode has no retries, it is a retry or a monitor run itself, or somebody else's (mine) |
| `status` | `running`, `done`, `cancelled`, `failed` | running; done; cancelled: stopped; failed: it could not run |
| `targets` | lista de string | The request's targets in order, as every view of the test shows them (since v1.5, path parameters since 2026-12-26): the values of query and path parameters (;name=value) and the fragment read \*\*\* (parameter names are kept: ?access_token=\*\*\*, ;jsessionid=\*\*\*, #\*\*\*), and targets of this test that would read the same are numbered (\*\*\*~2, \*\*\*~3, … by their position), so two targets never read alike. The owner sees the same; the center keeps the original to run the test (notice query_hidden says something is hidden) |

### TraceHop {#object-tracehop}

| Nombre | Tipo | Descripción |
|---|---|---|
| `asn` | integer | Number of the network (AS number) |
| `avg_ms` | number | Average time, milliseconds |
| `best_ms` | number | -1 when no probe came back |
| `city_geoname_id` | integer | City, as a GeoNames ID |
| `country_code` | string | Country or region, ISO 3166-1 alpha-2 |
| `hop` | integer | Number of the hop, from 1 |
| `ip` | string | Empty when every probe timed out or the address was withheld (the node's own network) |
| `jitter_ms` | number | Average difference between two answers in a row, milliseconds (MTR) |
| `lost` | integer | Probes without an answer |
| `ptr` | string | Name of the address (reverse lookup) |
| `region_code` | string | Province or state, ISO 3166-2, e.g. CN-GD |
| `sent` | integer | Probes sent |
| `stdev_ms` | number | Standard deviation of the times, milliseconds |
| `worst_ms` | number | Longest time, milliseconds |
