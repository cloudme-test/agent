---
pageClass: cmt-reference
---

# Comunidad y sitio

Dónde faltan nodos, los informes mensuales y los avisos del sitio.

[Todas las operaciones](./reference) · Las descripciones de los parámetros y los campos proceden de la especificación y están en inglés.

## Obtener dónde faltan nodos {#community-gaps}

`GET /api/v1/community/gaps` · Permiso: Solo lectura

Gap heat map: scarcity coefficient of every location; top lists the ten scarcest

```sh
curl https://www.cloud.me/api/v1/community/gaps \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "hour": "2026-12-01T08:00:00Z",
  "items": [
    {
      "est_hourly_credits": 0.6,
      "have": 6.5,
      "location_key": "JP-13",
      "pioneer": false,
      "scarcity": 1.8,
      "target": 12
    }
  ],
  "pioneer_days": 30,
  "top": [
    {
      "est_hourly_credits": 0.6,
      "have": 6.5,
      "location_key": "JP-13",
      "pioneer": false,
      "scarcity": 1.8,
      "target": 12
    }
  ]
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `hour` | string (RFC 3339) | Hour of the snapshot; absent before the first one |
| `items` | lista de [CommunityGap](#object-communitygap) | Every place |
| `pioneer_days` | integer | How many days a pioneer node keeps the coefficient it joined with |
| `top` | lista de [CommunityGap](#object-communitygap) | The ten scarcest places (home page) |

## Obtener el historial de un lugar {#community-gap-history}

`GET /api/v1/community/gaps/{key}/history` · Permiso: Solo lectura

Hourly scarcity coefficient of one location over 30 days

```sh
curl https://www.cloud.me/api/v1/community/gaps/JP-13/history \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "location_key": "JP-13",
  "points": [
    {
      "hour": "2026-12-01T07:00:00Z",
      "scarcity": 1.9
    },
    {
      "hour": "2026-12-01T08:00:00Z",
      "scarcity": 1.8
    }
  ]
}
```

The key is a location_key of the gap table (GET /community/gaps) under the current rules: CN-GD, HK, US|5368361, IN-MH, IN|0 (URL-encode the bar: US%7C5368361). A key of an earlier version is answered as follows.

- A mainland key with an operator, a province or CN, a bar and one of telecom, unicom, mobile, cbn, cernet, bgp, other (CN-GD|telecom, CN|other), is folded to its province (CN-GD, CN); the location_key of the answer is the folded key.
- A city key of a country or region priced by subdivision (IN|1275339, ZA|7302797) answers 400 invalid_request, with details.field key and, when it is known, details.use: the key to ask for instead (IN-MH). It comes from the nodes in that city, or else from the place data of the city; without either, details has no use.
- Any other key answers 400. A key of the current rules that nobody tracks answers 200 with no points.

Before the hour the current rules took over, the curve of a key only the current rules write (CN-GD, IN-MH) is a merged estimate: seeds, the largest published value of the keys it takes over, not a value that was published then. The curve of a key both versions write (HK, US|5368361, IN|0) before that hour is the earlier release's own published values.

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `key` (ruta) | string (≤ 64) · obligatorio | Location key of the current rules, URL-encoded (CN-GD, IN-MH, US%7C5368361); a mainland key of an earlier version (CN-GD%7Ctelecom) is folded to its province |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `location_key` | string | The key the points are of, under the current rules (see CommunityGap.location_key); a mainland key of an earlier version in the request (CN-GD\|telecom) is answered as its province (CN-GD) |
| `points` | lista de [ScarcityPoint](#object-scarcitypoint) | One point per hour, the oldest first |

## Listar los informes mensuales {#community-reports}

`GET /api/v1/community/reports` · Permiso: Solo lectura

Months with a community report

```sh
curl https://www.cloud.me/api/v1/community/reports \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "months": [
    "2026-11",
    "2026-10"
  ]
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `months` | lista de string | Months with a report, as YYYY-MM, the newest first |

## Obtener un informe mensual {#community-report}

`GET /api/v1/community/reports/{month}` · Permiso: Solo lectura

Monthly community report

```sh
curl https://www.cloud.me/api/v1/community/reports/2026-11 \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "community_nodes": 240,
  "community_task_share": 0.61,
  "created_at": "2026-12-01T00:10:00Z",
  "credits_issued": 18250.5,
  "credits_spent": 9120,
  "month": "2026-11"
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `month` (ruta) | string · obligatorio | The month, as YYYY-MM |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `community_nodes` | integer | Community nodes that completed tasks in the month |
| `community_task_share` | number | Share of node tasks done by community nodes, 0..1 |
| `created_at` | string (RFC 3339) | When the report was made |
| `credits_issued` | number | Credits settled, granted and given for referrals |
| `credits_spent` | number | Credits spent on tests and monitors, net of refunds |
| `month` | string | YYYY-MM (UTC) |

## Obtener la clasificación de la comunidad {#community-ranking}

`GET /api/v1/community/ranking` · Permiso: Solo lectura

Community ranking: the hosts who joined it, by what their nodes contributed

```sh
curl 'https://www.cloud.me/api/v1/community/ranking?board=month' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "also": [
    {
      "level": 0,
      "location_keys": [
        "BR|3448439"
      ],
      "nickname": "mira"
    }
  ],
  "board": "month",
  "goals": {
    "countries": {
      "now": 12,
      "target": 20
    },
    "nodes": {
      "now": 24,
      "target": 50
    }
  },
  "hall": [],
  "items": [
    {
      "badges": [
        {
          "code": "footprint",
          "earned_at": "2026-11-20T00:20:00Z",
          "grade": 1,
          "need": 3
        }
      ],
      "countries": 2,
      "level": 4,
      "link": "https://nordlicht.example.org/",
      "location_keys": [
        "DE|2950159",
        "US|5368361"
      ],
      "nickname": "nordlicht",
      "rank": 1,
      "score": 512
    },
    {
      "badges": [
        {
          "code": "steady",
          "earned_at": "2026-12-01T00:20:00Z",
          "grade": 1,
          "need": 30
        }
      ],
      "countries": 1,
      "level": 2,
      "location_keys": [
        "JP-13"
      ],
      "nickname": "tokyo-home",
      "rank": 2,
      "score": 64.3
    }
  ],
  "joined": 6,
  "min_public": 5,
  "private": 5,
  "ranked": true,
  "updated_at": "2026-12-02T00:20:00Z"
}
```

Worked out once a day (UTC), at `updated_at`. Only hosts who joined the ranking are in it; one who leaves it is gone within a minute. While fewer than `min_public` have joined there are no ranks (`ranked` false).

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `board` (consulta) | `month`, `total`, `new` | month: the last 30 days; total: all time; new: hosts whose first contribution is less than 90 days old |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `also` | lista de [ThanksHost](#object-thankshost) | Hosts who show their name and places only; level is always 0 |
| `board` | `month`, `total`, `new` | month: the score of the last 30 days, the one the levels go by; total: all time; new: hosts whose first contribution is less than 90 days old, by the score of month. While ranked is false every host who joined is on every board |
| `goals` | [RankingGoals](#object-rankinggoals) | What the community is heading for |
| `hall` | lista de [HallEntry](#object-hallentry) | Hosts who once reached the highest level, the first one first; empty: nobody yet |
| `items` | lista de [RankingItem](#object-rankingitem) | At most 100 |
| `joined` | integer | How many have |
| `min_public` | integer | How many hosts must have joined for a ranking |
| `private` | integer | Node contributors who are not public |
| `ranked` | boolean | false while fewer than min_public hosts have joined: the items are then in the order of their levels and have no rank |
| `updated_at` | string (RFC 3339) | The daily check the scores are from; absent before the first one |

## Obtener los colaboradores de niveles altos {#community-honours}

`GET /api/v1/community/honours` · Permiso: Solo lectura

The hosts of high contributor levels who joined the ranking, for the home page and the page about the site

```sh
curl https://www.cloud.me/api/v1/community/honours \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "about": [],
  "home": [
    {
      "level": 4,
      "nickname": "nordlicht"
    }
  ]
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `about` | lista de [AboutHonour](#object-abouthonour) | For the page about the site, the highest levels first |
| `home` | lista de [HomeHonour](#object-homehonour) | For the home page: at most 8, the highest levels first |

## Obtener los agradecimientos y las recompensas {#community-thanks}

`GET /api/v1/community/thanks` · Permiso: Solo lectura

Hosts who are public, and community rewards

```sh
curl https://www.cloud.me/api/v1/community/thanks \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "hosts": [
    {
      "level": 2,
      "location_keys": [
        "JP-13"
      ],
      "nickname": "tokyo-home"
    }
  ],
  "rewards": [
    {
      "at": "2026-11-12T00:00:00Z",
      "credits": 500,
      "nickname": "tokyo-home",
      "note": "Found a bug in the installer"
    }
  ]
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `hosts` | lista de [ThanksHost](#object-thankshost) | Hosts who asked to be listed |
| `rewards` | lista de [ThanksReward](#object-thanksreward) | Community rewards |

## Listar los avisos del sitio {#list-announcements}

`GET /api/v1/announcements` · Permiso: Solo lectura

Site notices in force

```sh
curl https://www.cloud.me/api/v1/announcements \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "items": [
    {
      "body": {
        "en": "Maintenance on 5 December, 18:00 to 19:00 UTC."
      },
      "ends_at": "2026-12-05T19:00:00Z",
      "id": 5,
      "level": "info",
      "starts_at": "2026-12-03T00:00:00Z"
    }
  ]
}
```

An empty list says that there is none. While the server cannot tell, it answers `maintenance` (503) with `details.retry_after_sec`: keep the notices you know.

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `items` | lista de [Announcement](#object-announcement) | The notices in force, the most serious first, at most 5 |

## Obtener los ajustes del sitio {#get-site}

`GET /api/v1/site` · Permiso: Solo lectura

Public site settings for the web UI (default theme, Turnstile site key)

```sh
curl https://www.cloud.me/api/v1/site \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "api_check": "all",
  "api_check_writes": true,
  "default_theme": "auto",
  "open": true,
  "turnstile_site_key": "0x4AAAAAAAexample"
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `api_check` | `off`, `admins`, `all` | The API check tool (kind api): off; admins: open to administrators' accounts only; all: open to members |
| `api_check_writes` | boolean | API checks may send POST, PUT, PATCH and DELETE (to proven domains) |
| `apple_sign_in` | `off`, `admins`, `all` | The same for Apple; the page offers it when it is opened with apple=1 |
| `default_theme` | `auto`, `b-light`, `b-dark` | Theme for visitors who have not chosen one; set by the site administrators |
| `github_sign_in` | `off`, `admins`, `all` | Signing in with GitHub. all: open; admins: to administrators' accounts only, the page offers it when it is opened with github=1; off or absent: closed |
| `macos_node` | boolean | true: a Mac can run a node, and the pages offer it among the devices. Absent otherwise |
| `open` | boolean | false = pre-open mode: the site is viewable, write operations are refused with 503 not_open for non-admin callers, and pages show 「即将开放」 and hide community node recruitment; set by the site administrators |
| `passkey_offer` | boolean | true: members without a passkey may be asked after signing in whether they want one. Absent: do not ask |
| `passkey_sign_in` | `off`, `admins`, `all` | Signing in with a passkey alone. all: open; admins: to administrators' accounts only, the page offers it when it is opened with passkey=1; off or absent: closed |
| `turnstile_site_key` | string | Site key of Cloudflare Turnstile; the widget is hidden when it is empty, and on an https origin the server then refuses the actions that need a captcha, so production must configure it |

## Objetos {#objects}

### AboutHonour {#object-abouthonour}

| Nombre | Tipo | Descripción |
|---|---|---|
| `level` | integer (≥ 1, ≤ 8) | Contributor level |
| `nickname` | string | The name the host chose |

### Announcement {#object-announcement}

| Nombre | Tipo | Descripción |
|---|---|---|
| `body` | object | Plain text by UI language tag: always en, and any other published language that has its own text (a language without one shows its fallback language's) |
| `ends_at` | string (RFC 3339) | Shown until then |
| `id` | integer | Number of the notice |
| `level` | `info`, `warning`, `critical` | How serious it is |
| `starts_at` | string (RFC 3339) | Shown from then on |

### CommunityGap {#object-communitygap}

| Nombre | Tipo | Descripción |
|---|---|---|
| `est_hourly_credits` | number | Expected credits per hour of a new home broadband node with reliability 95 |
| `have` | number | Nodes it has, weighted by online share and reliability |
| `location_key` | string | Pricing location. Mainland China by province, without the operator: CN-GD (CN when the province is not known). Hong Kong, Macau and Taiwan: HK, MO, TW. A country or region where 80 % or more of the people use the internet (World Bank WDI, IT.NET.USER.ZS, original source ITU, CC BY 4.0) by city: country code and GeoNames city ID, US\|5368361. Every other country or region, and one without data, by first-level subdivision (ISO 3166-2): IN-MH. CC\|0 (US\|0, IN\|0) is anywhere in the country or region (one none of whose cities or subdivisions is tracked yet, listed that way for the larger ones only, or a node whose subdivision or city is not known). Which group a country or region is in is fixed for a rules version and changes only with a new one, about once a year; keys of earlier versions with an operator in them (CN-GD\|telecom) no longer appear |
| `network_directory` | boolean | True: networks is the directory of the major networks of the location's country or region. Absent (false): the country or region has no directory yet, and networks lists only the networks of the location's nodes; it is not complete, so a page names it as the networks of the nodes here, never as major networks |
| `networks` | lista de [GapNetwork](#object-gapnetwork) | Networks of the location and how many of its nodes (active, out of their watch; official nodes count outside mainland China only) are on each. With network_directory: the major networks of the location's country or region, in order, nodes 0 for one without a node (mainland China: China Telecom, China Unicom, China Mobile; elsewhere derived from DB-IP IP to ASN Lite and IP to City Lite, CC BY 4.0 (`https://creativecommons.org/licenses/by/4.0/`), with the credit IP Geolocation by DB-IP linking to `https://db-ip.com`, and from Wikidata). Without network_directory: only the networks the location's nodes are on, most nodes first, and absent when it has none; that is not a list of the major networks of the country or region and must not be shown as one (say networks of the nodes here, not major networks). Absent in top |
| `pioneer` | boolean | A node joining now would lock this coefficient for pioneer_days days |
| `scarcity` | number | Current published scarcity coefficient |
| `target` | number | Nodes this location should have |

### ContributorBadge {#object-contributorbadge}

| Nombre | Tipo | Descripción |
|---|---|---|
| `code` | `steady`, `full_month`, `footprint`, `tests`, `pioneer`, `guide`, `networks`, `dual_stack`, `phone`, `first_node`, `founder`, `annual`, `open_source`, `security` | Which medal. steady: days in a row; full_month: months online throughout; footprint: countries and regions; tests: tests done for others; pioneer: places that were short of nodes; guide: invited hosts; networks: all three types of network; dual_stack: IPv4 and IPv6 on one node; phone; first_node; founder: one of the first contributors; annual: a year's; open_source and security: given by an administrator. More can come |
| `earned_at` | string (RFC 3339) | When it was given: medals are given once a day |
| `grade` | integer | From 1 up; 0 for a medal without grades |
| `need` | integer | What the grade takes: days, months, countries and regions, tests, places or hosts; absent for a medal without grades |
| `number` | integer | founder only: the how-manieth contributor, from 1 |
| `year` | integer | annual only |

### GapNetwork {#object-gapnetwork}

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` | string | Network: telecom, unicom or mobile in mainland China; elsewhere an operator ID of the network list (comcast, hkbn, ...) or AS&lt;number> with its English name |
| `name` | string | English name; the UI shows its own names of the mainland codes and of the operator IDs |
| `nodes` | integer | Nodes of the location on this network |

### HallEntry {#object-hallentry}

| Nombre | Tipo | Descripción |
|---|---|---|
| `at` | string (RFC 3339) | When the highest level was reached first |
| `level` | integer (≥ 0, ≤ 8) | The level now; 0: no node contributor any more |
| `nickname` | string | The name the host chose |

### HomeHonour {#object-homehonour}

| Nombre | Tipo | Descripción |
|---|---|---|
| `level` | integer (≥ 1, ≤ 8) | Contributor level |
| `link` | string | The host's own link, approved by an administrator, from a level of its own on; absent: none |
| `nickname` | string | The name the host chose |

### RankingGoal {#object-rankinggoal}

| Nombre | Tipo | Descripción |
|---|---|---|
| `now` | integer | Now, as in the list of nodes |
| `target` | integer | The next goal; reached goals make room for the next one, the last one stays |

### RankingGoals {#object-rankinggoals}

| Nombre | Tipo | Descripción |
|---|---|---|
| `countries` | [RankingGoal](#object-rankinggoal) | Countries and regions with one |
| `nodes` | [RankingGoal](#object-rankinggoal) | Live community nodes |

### RankingItem {#object-rankingitem}

| Nombre | Tipo | Descripción |
|---|---|---|
| `badges` | lista de [ContributorBadge](#object-contributorbadge) | At most 3 medals: those the host chose, or the highest ones |
| `countries` | integer | In how many countries and regions they are |
| `level` | integer (≥ 1, ≤ 8) | Contributor level |
| `link` | string | The host's own link, approved by an administrator; absent: none. Mark it rel="nofollow ugc noopener" |
| `location_keys` | lista de string | Where the host's live nodes are, every place, as location_key of the gap list |
| `nickname` | string | The name the host chose |
| `rank` | integer | Equal scores have the same; 0 while there is no ranking (ranked false) |
| `score` | number | The score of this board, rounded down to one decimal |

### ScarcityPoint {#object-scarcitypoint}

| Nombre | Tipo | Descripción |
|---|---|---|
| `hour` | string (RFC 3339) | Start of the hour (UTC) |
| `scarcity` | number | The scarcity coefficient published for that hour |

### ThanksHost {#object-thankshost}

| Nombre | Tipo | Descripción |
|---|---|---|
| `level` | integer (≥ 0, ≤ 8) | The host's contributor level; 0: the host did not join the ranking, or has none |
| `location_keys` | lista de string | Where the host's live nodes are |
| `nickname` | string | The name the host chose for this page |

### ThanksReward {#object-thanksreward}

| Nombre | Tipo | Descripción |
|---|---|---|
| `at` | string (RFC 3339) | When it was given |
| `credits` | number | Test credits given |
| `nickname` | string | Empty: the host did not opt in |
| `note` | string | What the reward was for |
