---
pageClass: cmt-reference
---

# Cuota y cuenta

Lo que queda de tu cuota, tus créditos para pruebas y los datos de tu cuenta.

[Todas las operaciones](./reference) · Las descripciones de los parámetros y los campos proceden de la especificación y están en inglés.

## Obtener tu cuota {#get-usage}

`GET /api/v1/usage` · Permiso: Solo lectura

Quota usage of the caller: two windows, the tier's limits, the points per kind and, for members, test credits

```sh
curl https://www.cloud.me/api/v1/usage \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "contributor_level": 0,
  "credits": {
    "available_milli": 12500,
    "pending_milli": 18400,
    "settled_milli": 12500
  },
  "limits": {
    "concurrent": 3,
    "min_interval_sec": 300,
    "monitors": 5,
    "nodes": 100,
    "retention_days": 30,
    "trace_nodes": 20
  },
  "points": {
    "http": 1,
    "ping": 1,
    "tls": 3
  },
  "tier": "registered",
  "window_5h": {
    "limit": 600,
    "remaining": 558,
    "reserved": 0,
    "resets_at": "2026-12-01T12:40:00Z",
    "used": 42
  },
  "window_7d": {
    "limit": 6000,
    "remaining": 5690,
    "reserved": 0,
    "resets_at": "2026-12-06T07:40:00Z",
    "used": 310
  }
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `confirm_email` | boolean | The account's email address is not confirmed: until it is, the account tests on the guests' allowance of its network address, shared with everybody there, and takes the captcha. Get-usage only; absent otherwise |
| `contributor_level` | integer (≥ 0, ≤ 8) | Level of the node contributor tier, 1 to 8; 0: not a node contributor |
| `credits` | [CreditBalance](#object-creditbalance) | Members only: test credits |
| `limits` | [UsageLimits](#object-usagelimits) | What the caller's tier allows; the higher value of each item for somebody with several tiers |
| `points` | object | Points a test costs per node and target, by kind. dnscompare is not listed: it costs the sum over its resolvers (system, udp and tcp as dns, the others as doh, dot and doq). A test that ran only on the caller's own nodes is free, and so are the www names an IPv6 readiness check adds. Get-usage only; absent while the prices cannot be read |
| `tier` | string | Code of the tier |
| `window_5h` | [WindowUsage](#object-windowusage) | The 5-hour window |
| `window_7d` | [WindowUsage](#object-windowusage) | The 7-day window |

## Listar tus créditos para pruebas {#list-credits}

`GET /api/v1/account/credits` · Permiso: Solo lectura

Test credit balance and ledger, newest first

```sh
curl 'https://www.cloud.me/api/v1/account/credits?limit=50&kind=spend' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "balance": {
    "available_milli": 12500,
    "pending_milli": 18400,
    "settled_milli": 12500
  },
  "entries": [
    {
      "amount_milli": -2000,
      "created_at": "2026-12-01T08:00:04Z",
      "id": 88120,
      "kind": "spend",
      "status": "settled",
      "test_id": "t4fK9sQ2mXzB7aLwP1cVeYd"
    }
  ]
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `limit` (consulta) | integer (≥ 1, ≤ 200) | Page size |
| `cursor` (consulta) | string (≤ 64) | next_cursor of the previous page |
| `kind` (consulta) | `earn`, `settle`, `spend`, `refund`, `expire`, `clawback`, `grant`, `referral` | Only lines of this kind |
| `status` (consulta) | `pending`, `settled` | Only lines that change this balance |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `balance` | [CreditBalance](#object-creditbalance) | The balance now |
| `entries` | lista de [CreditEntry](#object-creditentry) | The lines, the newest first |
| `next_cursor` | string | Pass as cursor to get the next page; absent on the last page |

## Exportar tus créditos para pruebas {#export-credits}

`GET /api/v1/account/credits/export` · Permiso: Solo lectura

Export the whole test credit ledger as CSV (UTF-8 with BOM)

```sh
curl 'https://www.cloud.me/api/v1/account/credits/export?kind=spend' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```text
id,created_at,kind,status,amount_credits,node_id,hour_bucket,test_id,expires_at,note
88120,2026-12-01T08:00:04Z,spend,settled,-2,,,t4fK9sQ2mXzB7aLwP1cVeYd,,
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `kind` (consulta) | `earn`, `settle`, `spend`, `refund`, `expire`, `clawback`, `grant`, `referral` | Only lines of this kind |
| `status` (consulta) | `pending`, `settled` | Only lines that change this balance |

**Respuesta** `200` `text/csv`

## Obtener tu nivel de colaborador {#get-contributor-level}

`GET /api/v1/account/contributor` · Permiso: Solo lectura

The caller's node contributor level: the score, what each level gives, each node's part and the way to the next level

```sh
curl https://www.cloud.me/api/v1/account/contributor \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "badge_kinds": [
    {
      "code": "steady",
      "needs": [
        30,
        100,
        365,
        1095
      ]
    },
    {
      "code": "phone",
      "needs": []
    }
  ],
  "badges": [
    {
      "code": "steady",
      "earned_at": "2026-12-01T00:20:00Z",
      "grade": 1,
      "need": 30
    },
    {
      "code": "founder",
      "earned_at": "2026-11-02T00:20:00Z",
      "grade": 0,
      "number": 7
    },
    {
      "code": "first_node",
      "earned_at": "2026-11-02T00:20:00Z",
      "grade": 0
    }
  ],
  "bar_online": 0.9,
  "factors": {
    "home": 1.5,
    "idc": 1,
    "mobile": 2
  },
  "full_online": 0.9,
  "history": [
    {
      "day": "2026-11-30",
      "score": 62.1
    },
    {
      "day": "2026-12-01",
      "score": 64.3
    }
  ],
  "level": 2,
  "levels": [
    {
      "batch_targets": 50,
      "level": 1,
      "limits": {
        "concurrent": 5,
        "min_interval_sec": 60,
        "monitors": 20,
        "nodes": -1,
        "retention_days": 90,
        "trace_nodes": 50
      },
      "min_score": 0,
      "monitor_nodes": 30,
      "quota_5h": 3000,
      "quota_7d": 20000,
      "reward": 0,
      "shows": [
        "ranking"
      ]
    },
    {
      "batch_targets": 50,
      "level": 2,
      "limits": {
        "concurrent": 6,
        "min_interval_sec": 60,
        "monitors": 30,
        "nodes": -1,
        "retention_days": 90,
        "trace_nodes": 50
      },
      "min_score": 60,
      "monitor_nodes": 30,
      "quota_5h": 4000,
      "quota_7d": 27000,
      "reward": 500,
      "shows": []
    },
    {
      "batch_targets": 100,
      "level": 3,
      "limits": {
        "concurrent": 8,
        "min_interval_sec": 60,
        "monitors": 50,
        "nodes": -1,
        "retention_days": 180,
        "trace_nodes": 100
      },
      "min_score": 150,
      "monitor_nodes": 50,
      "quota_5h": 6000,
      "quota_7d": 40000,
      "reward": 1500,
      "shows": [
        "link"
      ]
    },
    {
      "batch_targets": 100,
      "level": 4,
      "limits": {
        "concurrent": 10,
        "min_interval_sec": 60,
        "monitors": 80,
        "nodes": -1,
        "retention_days": 180,
        "trace_nodes": 100
      },
      "min_score": 400,
      "monitor_nodes": 80,
      "quota_5h": 8000,
      "quota_7d": 55000,
      "reward": 4000,
      "shows": [
        "home"
      ]
    },
    {
      "batch_targets": 100,
      "level": 5,
      "limits": {
        "concurrent": 15,
        "min_interval_sec": 60,
        "monitors": 150,
        "nodes": -1,
        "retention_days": 180,
        "trace_nodes": 100
      },
      "min_score": 1000,
      "monitor_nodes": 100,
      "quota_5h": 12000,
      "quota_7d": 80000,
      "reward": 10000,
      "shows": [
        "style"
      ]
    },
    {
      "batch_targets": 100,
      "level": 6,
      "limits": {
        "concurrent": 20,
        "min_interval_sec": 60,
        "monitors": 200,
        "nodes": -1,
        "retention_days": 180,
        "trace_nodes": 100
      },
      "min_score": 2000,
      "monitor_nodes": 100,
      "quota_5h": 16000,
      "quota_7d": 110000,
      "reward": 20000,
      "shows": [
        "home_link"
      ]
    },
    {
      "batch_targets": 100,
      "level": 7,
      "limits": {
        "concurrent": 25,
        "min_interval_sec": 60,
        "monitors": 250,
        "nodes": -1,
        "retention_days": 180,
        "trace_nodes": 100
      },
      "min_score": 4000,
      "monitor_nodes": 100,
      "quota_5h": 24000,
      "quota_7d": 160000,
      "reward": 40000,
      "shows": [
        "about"
      ]
    },
    {
      "batch_targets": 100,
      "level": 8,
      "limits": {
        "concurrent": 30,
        "min_interval_sec": 60,
        "monitors": 300,
        "nodes": -1,
        "retention_days": 180,
        "trace_nodes": 100
      },
      "min_score": 8000,
      "monitor_nodes": 100,
      "quota_5h": 40000,
      "quota_7d": 250000,
      "reward": 80000,
      "shows": [
        "hall"
      ]
    }
  ],
  "news": {
    "badges": [
      {
        "code": "steady",
        "earned_at": "2026-12-01T00:20:00Z",
        "grade": 1,
        "need": 30
      }
    ],
    "credits": 0,
    "level": 0
  },
  "next": {
    "add_home": 1,
    "days": 22,
    "level": 3,
    "min_score": 150
  },
  "next_badges": [
    {
      "code": "footprint",
      "grade": 1,
      "have": 2,
      "need": 3
    },
    {
      "code": "networks",
      "grade": 0,
      "have": 2,
      "need": 3
    },
    {
      "code": "tests",
      "grade": 1,
      "have": 5321,
      "need": 10000
    }
  ],
  "nodes": [
    {
      "days": 29.4,
      "id": "n3kP8sVq1ZtB",
      "left_days": 0,
      "node_type": "home",
      "removed": false,
      "score": 45,
      "taken_days": 0,
      "waiting_days": 0,
      "watch": false
    },
    {
      "days": 18,
      "id": "n7GqXw2LrTbZ",
      "left_days": 0,
      "node_type": "idc",
      "removed": false,
      "score": 20,
      "taken_days": 0,
      "waiting_days": 0,
      "watch": false
    },
    {
      "days": 0,
      "id": "nZ5vR8cYw1Hd",
      "left_days": 0,
      "node_type": "home",
      "removed": false,
      "score": 0,
      "taken_days": 0,
      "waiting_days": 1.6,
      "watch": true
    }
  ],
  "per_network": 2,
  "per_subnet": 2,
  "public_ranks": {
    "month": {
      "position": 2,
      "rank": 2,
      "score": 64.3
    },
    "new": {
      "position": 1,
      "rank": 1,
      "score": 64.3
    },
    "total": {
      "position": 2,
      "rank": 2,
      "score": 71.8
    },
    "updated_at": "2026-12-02T00:20:00Z"
  },
  "rank": 3,
  "rank_of": 17,
  "rewards": [
    {
      "at": "2026-11-29T00:20:00Z",
      "credits": 500,
      "level": 2,
      "state": "paid"
    }
  ],
  "score": 65,
  "score_before": 12.5,
  "subnet_days": 90,
  "window_days": 30
}
```

The level is worked out once a day (UTC) from what the caller's nodes did over the last `window_days` days. It goes up at once, by several levels if the score allows, and down by one after the score stayed too low for some days in a row (`lower_on`). The score here is the one of now; the level changes with the next daily check.

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `badge_kinds` | lista de [BadgeKind](#object-badgekind) | Every medal there is |
| `badges` | lista de [ContributorBadge](#object-contributorbadge) | Every medal the caller has, the newest first; one with grades has an entry for each |
| `bar_online` | number | What level 1 asks for: one live node, past its first days of checks, online at least this share of the last 7 days, 0..1 |
| `factors` | [ContributorFactors](#object-contributorfactors) | What a day online counts, by the type of the network the node was on |
| `full_online` | number | Share of the window a node must have been online to get its full score, 0..1 (0.9 is 90%) |
| `history` | lista de [ContributorDay](#object-contributorday) | The score at the end of each of the last 30 days, the oldest first; a day without a check is absent |
| `level` | integer (≥ 0, ≤ 8) | The level now, 1 to 8; 0: not a node contributor |
| `levels` | lista de [ContributorLevel](#object-contributorlevel) | Every level, the lowest first |
| `lower_on` | string | YYYY-MM-DD (UTC): the daily check of that day lowers the level by one, unless a check until then finds what the level asks for. At level 1 the tier ends that day. Absent while nothing is about to change, and once the nodes meet the level again |
| `news` | [ContributorNews](#object-contributornews) | What came since the caller last read it (mark-contributor-seen); absent: nothing |
| `next` | [ContributorNext](#object-contributornext) | The way to the next level; absent at the highest one |
| `next_badges` | lista de [BadgeProgress](#object-badgeprogress) | The medals the caller is closest to, at most 3, the closest first |
| `nodes` | lista de [ContributorNode](#object-contributornode) | The caller's nodes, the highest score first: every one that is not removed, also with no day yet, and a removed one while it has days in the window |
| `per_network` | integer | On any one day, at most this many hosted nodes of one country and network (AS number) count |
| `per_subnet` | integer | On any one day, at most this many nodes of one subnet (IPv4 /24, IPv6 /48) count |
| `public_ranks` | [ContributorPublicRanks](#object-contributorpublicranks) | The caller's places in the public ranking (community-ranking) |
| `rank` | integer | The caller's place among all hosts with a score, public or not, after the last daily check: equal scores have the same. Nobody else sees it. 0: no score then |
| `rank_of` | integer | How many hosts had a score then |
| `rewards` | lista de [ContributorReward](#object-contributorreward) | The rewards of the levels the caller has reached, the highest level first. Each level pays once: one that is here pays no more, whatever its state |
| `score` | number | What the caller's nodes contributed over the last window_days days: the sum of the scores of the nodes that count, rounded down to one decimal |
| `score_before` | number | The score 30 days before the last daily check; 0 when no node counted yet |
| `subnet_days` | integer | A subnet (IPv4 /24, IPv6 /48) counts for one account only: a day of a node does not count when the subnet counted for another account in this many days before it. Mobile networks are left out |
| `window_days` | integer | Days the score looks back |
| `withheld` | `cheating` | Why the account gets no rewards and no medals now and is on none of the community's pages. cheating: a confirmed case of cheating stands against it; an approved appeal ends that. Absent: nothing is withheld |

## Obtener tu enlace de invitación {#get-referral}

`GET /api/v1/account/referral` · Permiso: Solo lectura

Invitation link

```sh
curl https://www.cloud.me/api/v1/account/referral \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "claim_days": 7,
  "code": "K7P2QX",
  "invited": 3,
  "link": "https://www.cloud.me/?ref=K7P2QX",
  "min_online": 0.9,
  "monthly_max": 10,
  "monthly_remaining": 9,
  "online_days": 7,
  "reward_credits": 200,
  "rewarded": 1
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `claim_days` | integer | Days after signing up during which an inviter can be named (set by the site administrators) |
| `code` | string | Your invitation code |
| `invited` | integer | Accounts that named you as their inviter |
| `link` | string | The link that signs somebody up with the code |
| `min_online` | number | Share of the minutes of that window the node must have been online, 0..1 (0.9 is 90%) |
| `monthly_max` | integer | Most rewards one inviter gets in a calendar month (UTC); 0 also means no reward is paid |
| `monthly_remaining` | integer | Rewards still possible this month (UTC) |
| `online_days` | integer | Length in days of the window, counted from the node's first activation (when it went live after its trial), in which the invitee's node must have been online for the reward; the node must also be live at least that long |
| `reward_credits` | integer | Whole test credits the inviter gets once an invitee's node qualifies (set by the site administrators); 0 means referral rewards are off |
| `rewarded` | integer | How many of them brought you a reward |

## Listar tus apelaciones {#list-appeals}

`GET /api/v1/account/appeals` · Permiso: Solo lectura

The caller's appeals

```sh
curl https://www.cloud.me/api/v1/account/appeals \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "appeals": [
    {
      "body": "The node was offline because of a power cut.",
      "created_at": "2026-11-10T06:00:00Z",
      "id": 14,
      "node_id": "n3kP8sVq1ZtB",
      "resolution": "The credits were given back.",
      "resolved_at": "2026-11-11T03:20:00Z",
      "state": "approved"
    }
  ]
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `appeals` | lista de [Appeal](#object-appeal) | The appeals, the newest first |

## Obtener tus ajustes de visibilidad en la comunidad {#get-community-profile}

`GET /api/v1/account/community/profile` · Permiso: Solo lectura

How the caller appears on the community's pages

```sh
curl https://www.cloud.me/api/v1/account/community/profile \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "link_level": 3,
  "nickname": "tokyo-home",
  "shown_badges": [],
  "thanks_optin": true,
  "visibility": "ranking"
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `link` | [CommunityLink](#object-communitylink) | The host's own link; absent: none |
| `link_level` | integer | The contributor level from which a link is allowed and shown |
| `nickname` | string (≤ 128) | 1..32 characters; empty: none yet |
| `shown_badges` | lista de string | The medals beside the nickname in the ranking that the host chose, at most 3, each as code:grade (steady:2, phone:0); empty: the three highest ones |
| `thanks_optin` | boolean | Listed on the community's pages: true unless visibility is none |
| `visibility` | `none`, `name`, `ranking` | none: not public; name: the nickname and the places of the nodes; ranking: those with the level, the score, the rank, the medals and an approved link |
| `withheld` | `cheating` | Why the caller is on none of the community's pages now, whatever is chosen here, and cannot join the ranking. cheating: a confirmed case of cheating stands against the account. Absent: nothing is withheld |

## Listar tus dominios {#list-domains}

`GET /api/v1/account/domains` · Permiso: Solo lectura

The domains you have proven to be yours, or are to prove

```sh
curl https://www.cloud.me/api/v1/account/domains \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "items": [
    {
      "checked_at": "2026-12-24T03:10:00Z",
      "dns_name": "_cloudme-test-verify.api.example.com",
      "dns_value": "cmt-verify=k3Vd9sQ1mXzB7aLwP1cVeYd",
      "domain": "api.example.com",
      "id": 12,
      "method": "dns",
      "scope": "zone",
      "status": "verified",
      "token": "k3Vd9sQ1mXzB7aLwP1cVeYd",
      "verified_at": "2026-12-20T08:00:00Z"
    }
  ],
  "max": 20
}
```

API checks may send POST, PUT, PATCH and DELETE only to a proven domain. A proof is looked for again once a day; while the last look did not find it, writing requests are refused, and when it is not found for several days in a row, the domain is suspended and you get an email.

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `items` | lista de [VerifiedDomain](#object-verifieddomain) | The caller's domains, by name |
| `max` | integer | How many an account can have |

## Objetos {#objects}

### Appeal {#object-appeal}

| Nombre | Tipo | Descripción |
|---|---|---|
| `body` | string | What the host wrote |
| `created_at` | string (RFC 3339) | When it was sent |
| `id` | integer | Number of the appeal |
| `node_id` | string | The node it is about; absent when it is about none in particular |
| `resolution` | string | The answer; empty while the appeal is open |
| `resolved_at` | string (RFC 3339) | When it was decided; absent while open |
| `state` | `open`, `approved`, `rejected` | open: not decided yet |

### BadgeKind {#object-badgekind}

| Nombre | Tipo | Descripción |
|---|---|---|
| `code` | string | As ContributorBadge.code |
| `needs` | lista de integer | What grade 1, 2, … takes; empty for a medal without grades |

### BadgeProgress {#object-badgeprogress}

| Nombre | Tipo | Descripción |
|---|---|---|
| `code` | string | As ContributorBadge.code |
| `grade` | integer | The grade to come; 0 for a medal without grades |
| `have` | number | What the last daily check counted |
| `need` | number | What it takes |
| `year` | integer | annual only |

### CommunityLink {#object-communitylink}

| Nombre | Tipo | Descripción |
|---|---|---|
| `reason` | string | Why it was rejected |
| `status` | `pending`, `approved`, `rejected` | pending: an administrator has not looked at it yet, nobody else sees it; approved: shown in the ranking; rejected: not shown (reason) |
| `url` | string | The address, as it is shown once approved |

### ContributorBadge {#object-contributorbadge}

| Nombre | Tipo | Descripción |
|---|---|---|
| `code` | `steady`, `full_month`, `footprint`, `tests`, `pioneer`, `guide`, `networks`, `dual_stack`, `phone`, `first_node`, `founder`, `annual`, `open_source`, `security` | Which medal. steady: days in a row; full_month: months online throughout; footprint: countries and regions; tests: tests done for others; pioneer: places that were short of nodes; guide: invited hosts; networks: all three types of network; dual_stack: IPv4 and IPv6 on one node; phone; first_node; founder: one of the first contributors; annual: a year's; open_source and security: given by an administrator. More can come |
| `earned_at` | string (RFC 3339) | When it was given: medals are given once a day |
| `grade` | integer | From 1 up; 0 for a medal without grades |
| `need` | integer | What the grade takes: days, months, countries and regions, tests, places or hosts; absent for a medal without grades |
| `number` | integer | founder only: the how-manieth contributor, from 1 |
| `year` | integer | annual only |

### ContributorDay {#object-contributorday}

| Nombre | Tipo | Descripción |
|---|---|---|
| `day` | string | YYYY-MM-DD (UTC) |
| `score` | number | What the nodes contributed over the window_days days that ended with it, rounded down to one decimal |

### ContributorFactors {#object-contributorfactors}

| Nombre | Tipo | Descripción |
|---|---|---|
| `home` | number | A node on a home connection |
| `idc` | number | A hosted node |
| `mobile` | number | A node on a mobile network |

### ContributorLevel {#object-contributorlevel}

| Nombre | Tipo | Descripción |
|---|---|---|
| `batch_targets` | integer | Targets per batch test |
| `level` | integer (≥ 1, ≤ 8) | 1 to 8 |
| `limits` | [UsageLimits](#object-usagelimits) | Its other limits, as in the usage |
| `min_score` | integer | The score it takes; 0 for level 1, which asks for one node online enough (bar_online) |
| `monitor_nodes` | integer | Nodes per monitor; -1: unlimited |
| `quota_5h` | integer | Points per 5-hour window; -1: unlimited |
| `quota_7d` | integer | Points per 7-day window; -1: unlimited |
| `reward` | integer | Test credits for reaching it the first time, once per account; 0: none |
| `shows` | lista de `ranking`, `link`, `home`, `style`, `home_link`, `about`, `hall` | What the level shows, on top of the lower ones, of a host who joined the ranking. ranking: a place in it; link: an own link there; home: the nickname on the home page; style: a style of its own in the ranking; home_link: the link on the home page as well; about: thanks on the page about the site; hall: the hall, for good. Empty: nothing new |

### ContributorNews {#object-contributornews}

| Nombre | Tipo | Descripción |
|---|---|---|
| `badges` | lista de [ContributorBadge](#object-contributorbadge) | The new medals |
| `credits` | number | Test credits the new levels brought |
| `level` | integer | The level the caller rose to; 0: only medals are new |

### ContributorNext {#object-contributornext}

| Nombre | Tipo | Descripción |
|---|---|---|
| `add_home` | integer | Home nodes to add to get there; 0: the nodes of now are enough. Always 0 for level 1 |
| `days` | integer | Days until the score is reached if the nodes stay online, with add_home more of them from today; a node in its first days of checks counts from the day they end; 0: it is reached, and the next daily check raises the level. Absent for level 1 until it is reached |
| `level` | integer (≥ 1, ≤ 8) | The next level; a higher one when the score is enough for it already |
| `min_score` | integer | The score it takes; 0 for level 1 |

### ContributorNode {#object-contributornode}

| Nombre | Tipo | Descripción |
|---|---|---|
| `counts_from` | string | YYYY-MM-DD (UTC): the first day that can count while the node's subnet is another account's; it is a later one when the subnet counts for that account again until then. Absent: the days count now |
| `days` | number | Days online in the window that count, rounded down to one decimal. Hours at a low reliability and hours whose credits are withheld or were taken back do not count, those beyond the limits of a network or subnet are in left_days, and those of a node in its first days of checks wait (waiting_days) |
| `id` | string | ID of the node |
| `left` | `network`, `subnet` | Why most of the left_days do not count. network: on those days per_network other hosted nodes of its country and network counted; subnet: per_subnet other nodes of its subnet did. Absent: no day is left out |
| `left_days` | number | Days online that do not count because other nodes had the places of its network or subnet on them (per_network, per_subnet); rounded down to one decimal, 0: none |
| `node_type` | `idc`, `home`, `mobile` | The network the node is on now. idc: hosted; home: a home connection; mobile: a mobile network |
| `removed` | boolean | The node was removed |
| `score` | number | The node's part of the score: its days divided by full_online, at most window_days, times the factor of the network it was on hour by hour (a phone at home counts as a home node for that time); rounded down to one decimal. The parts add up to the score |
| `taken_days` | number | Days online that do not count because the node's subnet (IPv4 /24, IPv6 /48) had counted for another account in the subnet_days days before them; rounded down to one decimal, 0: none |
| `waiting_days` | number | Days online that will count once the node passes its first days of checks, rounded down to one decimal; 0 when watch is false |
| `watch` | boolean | The node is in its first days of checks after going live. The days it is online meanwhile are in waiting_days; once it passes the checks they count from the first one, and move to days |

### ContributorPublicRanks {#object-contributorpublicranks}

| Nombre | Tipo | Descripción |
|---|---|---|
| `month` | [PublicRank](#object-publicrank) | The last 30 days; absent: not on this board |
| `new` | [PublicRank](#object-publicrank) | Newcomers; absent: not on this board |
| `total` | [PublicRank](#object-publicrank) | All time; absent: not on this board |
| `updated_at` | string (RFC 3339) | The daily check they are from: the updated_at of community-ranking; absent before the first one |

### ContributorReward {#object-contributorreward}

| Nombre | Tipo | Descripción |
|---|---|---|
| `at` | string (RFC 3339) | When the level was reached first |
| `credits` | number | The reward in test credits: with state taken_back what was paid and taken back, 0 with state none |
| `level` | integer | The level reached |
| `state` | `paid`, `taken_back`, `none` | paid: the caller has got it; taken_back: it was taken back after confirmed cheating; none: the level paid nothing when it was reached |

### CreditBalance {#object-creditbalance}

| Nombre | Tipo | Descripción |
|---|---|---|
| `available_milli` | integer | Spendable now |
| `next_expires_at` | string (RFC 3339) | When the batch that expires first runs out |
| `pending_milli` | integer | Earned by hosted nodes, waiting for settlement |
| `settled_milli` | integer | Ledger balance; negative after a clawback, which blocks spending |

### CreditEntry {#object-creditentry}

| Nombre | Tipo | Descripción |
|---|---|---|
| `amount_milli` | integer | Thousandths of a test credit; negative: taken off |
| `created_at` | string (RFC 3339) | When it was booked |
| `expires_at` | string (RFC 3339) | Set on lines that created a batch of credits |
| `hour_bucket` | string (RFC 3339) | UTC hour a node earned in |
| `id` | integer | Number of the line |
| `kind` | `earn`, `settle`, `spend`, `refund`, `expire`, `clawback`, `grant`, `referral` | earn: tests a node ran for others; settle: such credits became usable; spend: tests and monitors; refund; expire; clawback: credits taken back; grant: a community reward; referral: a reward for an invitation |
| `node_id` | string | The node that earned it |
| `note` | string | A remark, e.g. the reason of a reward |
| `status` | `pending`, `settled` | Which balance the line changes |
| `test_id` | string | The test it was spent on or refunded for |

### PublicRank {#object-publicrank}

| Nombre | Tipo | Descripción |
|---|---|---|
| `position` | integer | The place in the list, from 1, no two the same: the caller is items[position-1], or not among the items when that is beyond them |
| `rank` | integer | Equal scores have the same; 0 while the community is too small to be ranked |
| `score` | number | The score on this board |

### UsageLimits {#object-usagelimits}

| Nombre | Tipo | Descripción |
|---|---|---|
| `concurrent` | integer | Tests that may run at the same time; -1: unlimited |
| `min_interval_sec` | integer | The shortest interval of a monitor, seconds; 0 without monitors |
| `monitors` | integer | Monitors; 0: not on this tier, -1: unlimited |
| `nodes` | integer | Nodes per test; -1: every node |
| `retention_days` | integer | How long a new test is kept, days |
| `trace_nodes` | integer | Nodes per traceroute or MTR; -1: every node |

### VerifiedDomain {#object-verifieddomain}

| Nombre | Tipo | Descripción |
|---|---|---|
| `checked_at` | string (RFC 3339) | When the proof was looked for last; once a day while it is verified |
| `dns_name` | string | dns: name of the TXT record |
| `dns_value` | string | dns: value of the TXT record |
| `domain` | string | The domain, in lower case and ASCII (Punycode) |
| `file_url` | string | file: address of the file, whose content is the token |
| `id` | integer | Number of the entry |
| `method` | `dns`, `file` | dns: a TXT record; file: a file on the host |
| `scope` | `zone`, `host` | What the proof covers. zone (dns): the domain and every name below it; host (file): this one host |
| `status` | `pending`, `verified`, `suspended` | pending: not proven yet; verified; suspended: writing requests are refused (suspended_reason) |
| `suspended_reason` | `proof_missing`, `administrator` | proof_missing: the proof was not found for several days in a row, prove it again; administrator: an administrator suspended it |
| `token` | string | Your token for this domain; another account's is different |
| `verified_at` | string (RFC 3339) | When it was proven first |

### WindowUsage {#object-windowusage}

| Nombre | Tipo | Descripción |
|---|---|---|
| `admin_reset_at` | string (RFC 3339) | When an administrator cleared this window; absent once a new window was opened |
| `limit` | integer | Points in this window; -1: unlimited |
| `remaining` | integer | Points left, never below 0; -1: unlimited |
| `reserved` | integer | Part of used that is held by running tests |
| `resets_at` | string (RFC 3339) | Absent when no window is open |
| `used` | integer | Points used, with those running tests hold |
