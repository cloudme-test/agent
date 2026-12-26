---
pageClass: cmt-reference
---

# Nodos

Los nodos públicos que puede usar una prueba y tus propios nodos.

[Todas las operaciones](./reference) · Las descripciones de los parámetros y los campos proceden de la especificación y están en inglés.

## Listar los nodos públicos {#list-nodes}

`GET /api/v1/nodes` · Permiso: Solo lectura

List public nodes (no IP addresses)

```sh
curl https://www.cloud.me/api/v1/nodes \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "nodes": [
    {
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
    {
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
    }
  ]
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `blocked_ports` | lista de [PortBlock](#object-portblock) | Outbound ports hosting providers block for their customers, by AS number (for example DigitalOcean's mail ports): a tls test to such a port is not sent to the nodes of that AS number. Absent: none |
| `nodes` | lista de [NodeInfo](#object-nodeinfo) | Every node that is live, also those not connected now |

## Listar tus nodos {#list-my-nodes}

`GET /api/v1/account/nodes` · Permiso: Solo lectura

The caller's nodes: status, reliability, scarcity, credits (about three hours behind), limits

```sh
curl https://www.cloud.me/api/v1/account/nodes \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "nodes": [
    {
      "agent_version": "2.0.1",
      "created_at": "2026-10-02T11:00:00Z",
      "id": "n3kP8sVq1ZtB",
      "limits": {
        "active_windows": [
          {
            "end_min": 480,
            "start_min": 1320
          }
        ],
        "allowed_kinds": [],
        "max_concurrency": 0,
        "traffic_day_mb": 0,
        "traffic_month_mb": 51200,
        "window_utc_offset_min": 540
      },
      "location_key": "JP-13",
      "node_type": "home",
      "online": true,
      "pending_credits": 18.4,
      "reasons": [],
      "reliability": 97,
      "scarcity": 1.8,
      "status": "active",
      "today_credits": 6.2,
      "today_tasks": 412
    }
  ]
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `nodes` | lista de [MyNode](#object-mynode) | Every node of the account |

## Obtener un token de instalación {#create-node-token}

`POST /api/v1/account/node-tokens` · Permiso: Gestionar nodos

Get the install token of a community node

```sh
curl https://www.cloud.me/api/v1/account/node-tokens \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "accept_rules": true
}'
```

```json
{
  "expires_at": "2026-12-02T08:00:00Z",
  "token": "cmtn_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
}
```

`node_limit` (409, `details.limit`): the account has as many new nodes (on trial, in a first review, in the watch after going live, plus unused install tokens) as it may have.

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `accept_rules` | boolean · obligatorio | Must be true: the user has read and accepted the community node rules |
| `rules_version` | string (≤ 32) | Version of the rules page the user saw; stored with the acceptance |

**Respuesta** `201`

| Nombre | Tipo | Descripción |
|---|---|---|
| `expires_at` | string (RFC 3339) | The token works until then, for one node |
| `token` | string | Shown once; give it to the agent installer |

## Pausar, reanudar o cambiar un nodo {#update-my-node}

`PATCH /api/v1/account/nodes/{id}` · Permiso: Gestionar nodos

Pause or resume a node, change its limits, or choose its district

```sh
curl -X PATCH https://www.cloud.me/api/v1/account/nodes/n3kP8sVq1ZtB \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "limits": {
    "active_windows": [
      {
        "end_min": 480,
        "start_min": 1320
      }
    ],
    "allowed_kinds": [],
    "max_concurrency": 0,
    "traffic_day_mb": 0,
    "traffic_month_mb": 51200,
    "window_utc_offset_min": 540
  }
}'
```

```json
{
  "agent_version": "2.0.1",
  "created_at": "2026-10-02T11:00:00Z",
  "id": "n3kP8sVq1ZtB",
  "limits": {
    "active_windows": [
      {
        "end_min": 480,
        "start_min": 1320
      }
    ],
    "allowed_kinds": [],
    "max_concurrency": 0,
    "traffic_day_mb": 0,
    "traffic_month_mb": 51200,
    "window_utc_offset_min": 540
  },
  "location_key": "JP-13",
  "node_type": "home",
  "online": true,
  "pending_credits": 18.4,
  "reasons": [],
  "reliability": 97,
  "scarcity": 1.8,
  "status": "active",
  "today_credits": 6.2,
  "today_tasks": 412
}
```

While a node that went live a short time ago is still being checked (watch_state open or verifying), the types http, dns and tcping stay allowed: a change that takes one of them away answers conflict, reason kinds_in_watch. The node can be paused at any time.

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string (≤ 64) · obligatorio | ID of the node |

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `district_geoname_id` | integer (≥ 0, ≤ 2147483647) | The node's district: one of get-my-node-districts' list (invalid_request, reason not_a_district, otherwise), or 0 for none. Refused (conflict, reason place_by_admin or district_by_admin) while an administrator's place or district holds. Only the name changes: no review, and the node's place, pricing and tests stay |
| `limits` | [NodeLimits](#object-nodelimits) | The new limits, all of them; absent: as they are |
| `paused` | boolean | true: stop taking tasks; false: resume (only from paused) |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `agent_version` | string | Version of the node program |
| `container_engine` | `docker`, `podman` | A container node (is_container) only: the container engine it runs under, as its latest connection reported it. Shown only: it decides nothing. Absent when the node did not say (agents before the field) and for other nodes |
| `container_rootless` | boolean | With container_engine podman only: the container runs without root |
| `counts_from` | string | The first day (YYYY-MM-DD, UTC) that can count for the contributor level while the node's subnet is another account's, as in the contributor level's nodes; the credits are not affected. Absent: the days count now |
| `created_at` | string (RFC 3339) | When it was installed |
| `district_by_admin` | boolean | An administrator set (or cleared) the node's district: the host cannot change it |
| `district_geoname_id` | integer | The place within the node's city its name shows (GeoNames ID; named in the city names of its country); absent: none |
| `id` | string | ID of the node |
| `ipv4` | string | The node's public IPv4 address, shown to its owner only: to a signed-in session, and to an API key with the scope node. Absent while the node has none of its own |
| `ipv4_hold` | `own_node`, `other_node` | A phone (platform android) only: it is connected, but takes no tasks on the network it is on now, because the public IPv4 its connection came over is used by another of the host's nodes (own_node, for example the host's router at home) or by another node (other_node). It resumes on its own when it connects over another network (mobile data, another Wi-Fi). Its status stays (active, probation, ...) and the pause is no reason to fix, so it is not among the reasons. Absent: no such pause |
| `ipv4_hold_by` | string | With own_node only: the ID of the host's node that uses the address (one of the nodes in this list). Never given for other_node: it names nothing of another host's nodes |
| `ipv4_hold_since` | string (RFC 3339) | When the pause on this address began (present with ipv4_hold) |
| `ipv4_wait` | `own_node`, `other_node` | A node that is no phone only: it is connected, but takes no tasks, because the public IPv4 it comes over is used by another of the host's nodes (own_node) or by another node (other_node, or that node has left the address and the hand-off is due): one IPv4 takes tasks through one node. It waits: it takes the address, and tasks, once that node stops using it (it goes offline for 30 minutes, moves to another address, or is disabled or deleted). Its status stays and the wait is no reason to fix. Absent: no wait |
| `ipv4_wait_by` | string | With own_node only: the ID of the host's node that uses the address (one of the nodes in this list). Never given for other_node: it names nothing of another host's nodes |
| `ipv4_wait_since` | string (RFC 3339) | When the wait for this address began (present with ipv4_wait) |
| `ipv6` | string | The node's public IPv6 address, shown as ipv4 is |
| `is_container` | boolean | The node runs the agent's container image (platform docker), whatever engine runs it (container_engine) |
| `is_phone` | boolean | The node is a rooted Android phone (platform android, v1.5). It says nothing about the network the phone is on now (net_type, node_type) |
| `last_upgrade` | [UpgradeInfo](#object-upgradeinfo) | The last upgrade that failed or was undone; absent when there was none |
| `limited_by` | string | traffic_day \| traffic_month \| off_hours |
| `limits` | [NodeLimits](#object-nodelimits) | What its host allows the node to do |
| `location_key` | string | The place its credits are priced for, as location_key of the gap list |
| `net_type` | `cellular`, `wifi`, `ethernet`, `other` | A phone (platform android) only: the network its latest connection ran over, as the phone itself reports it (mobile data, Wi-Fi, ...). Shown only: it decides nothing (the node type, and so the earning factor and the mobile network filter, is the class of the network of the node's address, as for every node). Absent for other nodes and when the phone did not say |
| `no_raw_socket` | boolean | The node's latest connection reported no raw socket (capability raw_socket), so it is given no traceroute or MTR tests; its other tests are not affected. Absent for a node that has not reported its capabilities yet |
| `node_type` | string | Kind of network: idc (data center), home or mobile; empty when not known |
| `online` | boolean | Connected now |
| `pending_credits` | number | Credits not settled yet |
| `pioneer_until` | string (RFC 3339) | The node keeps the coefficient of its first days until then; absent for a node that is no pioneer |
| `place_by_admin` | boolean | An administrator set the node's place: the host cannot change its district |
| `reasons` | lista de string | Why the node is in review or suspended, what to fix on a trial that is being retried, or kinds_restricted when it earns nothing (codes) |
| `reliability` | integer | How dependable the node has been, 0 to 100 |
| `scarcity` | number | Coefficient in effect (a pioneer lock included) |
| `status` | `pending`, `probation`, `review`, `active`, `paused`, `suspended`, `disabled` | pending: not set up yet; probation: on trial; review: waiting for a decision; active; paused: by its host; suspended: by the site; disabled: for good |
| `today_credits` | number | Credits earned today (UTC), pending included |
| `today_tasks` | integer | Tasks completed today (UTC) |
| `trial_attempt` | integer | On trial: the attempt, from 1 |
| `trial_deadline` | string (RFC 3339) | On trial: the latest the review waits for missing evidence |
| `trial_ends_at` | string (RFC 3339) | On trial: when this attempt's automatic review is due; absent until the node is first seen online |
| `trial_max_attempts` | integer | On trial: attempts allowed |
| `watch_limited` | boolean | The watch has no verification evidence yet: the node serves no tests that pick a province, an operator or nodes by name |
| `watch_state` | `open`, `verifying`, `failed` | open: in the watch; verifying: the time is up, waiting for the last checks (credits stay held); failed: the watch failed (see reasons) |
| `watch_until` | string (RFC 3339) | When the watch after going live ends (open, verifying or failed watches) |
| `watch_usual_until` | string (RFC 3339) | When a watch like this one usually ends, later than watch_until: it takes a number of passed verification tasks as well as that time. A node that is offline or fails some takes longer. Absent when the watch usually ends at watch_until, and once it has failed |

## Listar las zonas de un nodo {#get-my-node-districts}

`GET /api/v1/account/nodes/{id}/districts` · Permiso: Solo lectura

The districts (places within the node's city) the caller may choose for its node (v1.4)

```sh
curl https://www.cloud.me/api/v1/account/nodes/n3kP8sVq1ZtB/districts \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "country_code": "JP",
  "districts": [
    1852140,
    1850144
  ]
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string (≤ 64) · obligatorio | ID of the node |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `country_code` | string | The node's country; "" before its location is known |
| `district_by_admin` | boolean | An administrator set (or cleared) the district: it cannot be changed |
| `district_geoname_id` | integer | The district the node has; absent: none |
| `districts` | lista de integer | GeoNames IDs the host may choose, most populous first; empty when the node's place has none (or the place data in force predates districts) |
| `place_by_admin` | boolean | An administrator set the node's place: the district cannot be changed |

## Objetos {#objects}

### MyNode {#object-mynode}

| Nombre | Tipo | Descripción |
|---|---|---|
| `agent_version` | string | Version of the node program |
| `container_engine` | `docker`, `podman` | A container node (is_container) only: the container engine it runs under, as its latest connection reported it. Shown only: it decides nothing. Absent when the node did not say (agents before the field) and for other nodes |
| `container_rootless` | boolean | With container_engine podman only: the container runs without root |
| `counts_from` | string | The first day (YYYY-MM-DD, UTC) that can count for the contributor level while the node's subnet is another account's, as in the contributor level's nodes; the credits are not affected. Absent: the days count now |
| `created_at` | string (RFC 3339) | When it was installed |
| `district_by_admin` | boolean | An administrator set (or cleared) the node's district: the host cannot change it |
| `district_geoname_id` | integer | The place within the node's city its name shows (GeoNames ID; named in the city names of its country); absent: none |
| `id` | string | ID of the node |
| `ipv4` | string | The node's public IPv4 address, shown to its owner only: to a signed-in session, and to an API key with the scope node. Absent while the node has none of its own |
| `ipv4_hold` | `own_node`, `other_node` | A phone (platform android) only: it is connected, but takes no tasks on the network it is on now, because the public IPv4 its connection came over is used by another of the host's nodes (own_node, for example the host's router at home) or by another node (other_node). It resumes on its own when it connects over another network (mobile data, another Wi-Fi). Its status stays (active, probation, ...) and the pause is no reason to fix, so it is not among the reasons. Absent: no such pause |
| `ipv4_hold_by` | string | With own_node only: the ID of the host's node that uses the address (one of the nodes in this list). Never given for other_node: it names nothing of another host's nodes |
| `ipv4_hold_since` | string (RFC 3339) | When the pause on this address began (present with ipv4_hold) |
| `ipv4_wait` | `own_node`, `other_node` | A node that is no phone only: it is connected, but takes no tasks, because the public IPv4 it comes over is used by another of the host's nodes (own_node) or by another node (other_node, or that node has left the address and the hand-off is due): one IPv4 takes tasks through one node. It waits: it takes the address, and tasks, once that node stops using it (it goes offline for 30 minutes, moves to another address, or is disabled or deleted). Its status stays and the wait is no reason to fix. Absent: no wait |
| `ipv4_wait_by` | string | With own_node only: the ID of the host's node that uses the address (one of the nodes in this list). Never given for other_node: it names nothing of another host's nodes |
| `ipv4_wait_since` | string (RFC 3339) | When the wait for this address began (present with ipv4_wait) |
| `ipv6` | string | The node's public IPv6 address, shown as ipv4 is |
| `is_container` | boolean | The node runs the agent's container image (platform docker), whatever engine runs it (container_engine) |
| `is_phone` | boolean | The node is a rooted Android phone (platform android, v1.5). It says nothing about the network the phone is on now (net_type, node_type) |
| `last_upgrade` | [UpgradeInfo](#object-upgradeinfo) | The last upgrade that failed or was undone; absent when there was none |
| `limited_by` | string | traffic_day \| traffic_month \| off_hours |
| `limits` | [NodeLimits](#object-nodelimits) | What its host allows the node to do |
| `location_key` | string | The place its credits are priced for, as location_key of the gap list |
| `net_type` | `cellular`, `wifi`, `ethernet`, `other` | A phone (platform android) only: the network its latest connection ran over, as the phone itself reports it (mobile data, Wi-Fi, ...). Shown only: it decides nothing (the node type, and so the earning factor and the mobile network filter, is the class of the network of the node's address, as for every node). Absent for other nodes and when the phone did not say |
| `no_raw_socket` | boolean | The node's latest connection reported no raw socket (capability raw_socket), so it is given no traceroute or MTR tests; its other tests are not affected. Absent for a node that has not reported its capabilities yet |
| `node_type` | string | Kind of network: idc (data center), home or mobile; empty when not known |
| `online` | boolean | Connected now |
| `pending_credits` | number | Credits not settled yet |
| `pioneer_until` | string (RFC 3339) | The node keeps the coefficient of its first days until then; absent for a node that is no pioneer |
| `place_by_admin` | boolean | An administrator set the node's place: the host cannot change its district |
| `reasons` | lista de string | Why the node is in review or suspended, what to fix on a trial that is being retried, or kinds_restricted when it earns nothing (codes) |
| `reliability` | integer | How dependable the node has been, 0 to 100 |
| `scarcity` | number | Coefficient in effect (a pioneer lock included) |
| `status` | `pending`, `probation`, `review`, `active`, `paused`, `suspended`, `disabled` | pending: not set up yet; probation: on trial; review: waiting for a decision; active; paused: by its host; suspended: by the site; disabled: for good |
| `today_credits` | number | Credits earned today (UTC), pending included |
| `today_tasks` | integer | Tasks completed today (UTC) |
| `trial_attempt` | integer | On trial: the attempt, from 1 |
| `trial_deadline` | string (RFC 3339) | On trial: the latest the review waits for missing evidence |
| `trial_ends_at` | string (RFC 3339) | On trial: when this attempt's automatic review is due; absent until the node is first seen online |
| `trial_max_attempts` | integer | On trial: attempts allowed |
| `watch_limited` | boolean | The watch has no verification evidence yet: the node serves no tests that pick a province, an operator or nodes by name |
| `watch_state` | `open`, `verifying`, `failed` | open: in the watch; verifying: the time is up, waiting for the last checks (credits stay held); failed: the watch failed (see reasons) |
| `watch_until` | string (RFC 3339) | When the watch after going live ends (open, verifying or failed watches) |
| `watch_usual_until` | string (RFC 3339) | When a watch like this one usually ends, later than watch_until: it takes a number of passed verification tasks as well as that time. A node that is offline or fails some takes longer. Absent when the watch usually ends at watch_until, and once it has failed |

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

### NodeLimits {#object-nodelimits}

| Nombre | Tipo | Descripción |
|---|---|---|
| `active_windows` | lista de [NodeWindow](#object-nodewindow) · obligatorio | Empty: always |
| `allowed_kinds` | lista de string · obligatorio | Agent task kinds the node accepts. Empty: not restricted, the node runs every default kind, also those added later (a list that names every default kind and no opt-in kind is saved as empty). A list keeps exactly its kinds: kinds added later stay off until listed |
| `max_concurrency` | integer (≥ 0, ≤ 64) · obligatorio | 0: the platform default |
| `traffic_day_mb` | integer (≥ 0) · obligatorio | 0: no daily cap |
| `traffic_month_mb` | integer (≥ 0) · obligatorio | 0: the default cap (community nodes 30720, phones 2048) |
| `window_utc_offset_min` | integer (≥ -720, ≤ 840) · obligatorio | Time zone of active_windows, in minutes east of UTC |

### NodeWindow {#object-nodewindow}

| Nombre | Tipo | Descripción |
|---|---|---|
| `end_min` | integer (≥ 0, ≤ 1439) · obligatorio | End, in minutes after midnight in the same time zone; before start_min: on the next day; the same as start_min: the whole day |
| `start_min` | integer (≥ 0, ≤ 1439) · obligatorio | Start, in minutes after midnight in the time zone of window_utc_offset_min |

### PortBlock {#object-portblock}

| Nombre | Tipo | Descripción |
|---|---|---|
| `asn` | integer | Number of the network (AS number) |
| `ports` | lista de integer | Ports it blocks |

### UpgradeInfo {#object-upgradeinfo}

| Nombre | Tipo | Descripción |
|---|---|---|
| `at` | string (RFC 3339) | When, by the clock of the node |
| `from_version` | string | Version the node ran before |
| `outcome` | string | failed: the new version was never installed; rolled_back: it was, and the node went back to the old one |
| `reason` | string | Why, as a code, e.g. download_failed or health_timeout |
| `to_version` | string | Version it was to run |
