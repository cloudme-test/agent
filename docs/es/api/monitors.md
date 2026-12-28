---
pageClass: cmt-reference
---

# Monitores y alertas

Pruebas programadas, sus alertas y los canales que las reciben.

[Todas las operaciones](./reference) · Las descripciones de los parámetros y los campos proceden de la especificación y están en inglés.

## Listar tus monitores {#list-monitors}

`GET /api/v1/monitors` · Permiso: Solo lectura

List the caller's monitors and free allowance

```sh
curl 'https://www.cloud.me/api/v1/monitors?state=running&sort=name' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "limits": {
    "kinds": [
      "http",
      "ping",
      "tcping",
      "dns"
    ],
    "max_nodes": 10,
    "min_interval_sec": 300,
    "monitor_max": 5
  },
  "monitors": [
    {
      "channel_ids": [
        7
      ],
      "created_at": "2026-11-20T09:30:00Z",
      "enabled": true,
      "id": "m7Hq2VnT9cRk4WzL8x",
      "interval_sec": 300,
      "kind": "http",
      "last_run_at": "2026-12-01T08:00:00Z",
      "maintenance_windows": [],
      "name": "Homepage",
      "next_run_at": "2026-12-01T08:05:00Z",
      "node_mode": "internal",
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
      ],
      "overage": false,
      "overage_reasons": [],
      "params": {
        "method": "GET"
      },
      "rules": [
        {
          "consecutive": 2,
          "enabled": true,
          "fail_pct": 30,
          "firing": false,
          "id": 31,
          "silence_sec": 1800,
          "type": "fail_ratio"
        }
      ],
      "selection": {
        "count": 2,
        "regions": [
          "country:JP",
          "country:DE"
        ]
      },
      "target": "https://www.example.com/",
      "updated_at": "2026-11-20T09:30:00Z"
    }
  ],
  "total": 1
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `q` (consulta) | string (≤ 200) | Only monitors with this in their name or target, in any case |
| `state` (consulta) | `firing`, `paused`, `running` | Only monitors in this state: firing (an alert of one of its rules is open), paused (by you or by the site) or running (neither); absent: all |
| `sort` (consulta) | `name`, `state`, `last_run` | name: A to Z; state: firing, paused, running; last_run: the newest run first, monitors that never ran last; absent: the oldest monitor first. State and last run change all the time: read such a list in one request (limit up to 500), because a monitor that runs or raises an alert between two pages can be missing or come twice |
| `reverse` (consulta) | boolean | Turn the order of sort round |
| `cursor` (consulta) | string (≤ 1000) | next_cursor of the previous page, with the same q, state, sort and reverse |
| `limit` (consulta) | integer (≥ 0, ≤ 500) | Page size; 0 or absent: 50. At most 100, with sort at most 500 |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `limits` | [MonitorLimits](#object-monitorlimits) | What the account's tier includes |
| `monitors` | lista de [Monitor](#object-monitor) | The monitors of this page |
| `next_cursor` | string | Pass as cursor to get the next page; absent on the last page |
| `total` | integer | How many monitors match q and state, on every page; without them, all of the caller's |

## Crear un monitor {#create-monitor}

`POST /api/v1/monitors` · Permiso: Gestionar monitores y canales de notificación

```sh
curl https://www.cloud.me/api/v1/monitors \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "channel_ids": [
    7
  ],
  "interval_sec": 300,
  "kind": "http",
  "name": "Homepage",
  "params": {
    "method": "GET"
  },
  "rules": [
    {
      "consecutive": 2,
      "fail_pct": 30,
      "type": "fail_ratio"
    }
  ],
  "selection": {
    "count": 2,
    "regions": [
      "country:JP",
      "country:DE"
    ]
  },
  "target": "https://www.example.com/"
}'
```

```json
{
  "channel_ids": [
    7
  ],
  "created_at": "2026-12-01T08:04:10Z",
  "enabled": true,
  "id": "m7Hq2VnT9cRk4WzL8x",
  "interval_sec": 300,
  "kind": "http",
  "maintenance_windows": [],
  "name": "Homepage",
  "next_run_at": "2026-12-01T08:05:00Z",
  "node_mode": "internal",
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
  ],
  "overage": false,
  "overage_reasons": [],
  "params": {
    "method": "GET"
  },
  "rules": [
    {
      "consecutive": 2,
      "enabled": true,
      "fail_pct": 30,
      "firing": false,
      "id": 31,
      "silence_sec": 1800,
      "type": "fail_ratio"
    }
  ],
  "selection": {
    "count": 2,
    "regions": [
      "country:JP",
      "country:DE"
    ]
  },
  "target": "https://www.example.com/",
  "updated_at": "2026-12-01T08:04:10Z"
}
```

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `channel_ids` | lista de integer | Channels that get its alerts |
| `enabled` | boolean | Create: default true. PUT: absent keeps the current value; true also resumes a monitor the center paused |
| `interval_sec` | integer (≥ 60, ≤ 86400) · obligatorio | Must also cover one run (the kind's timeout + 15 s). A tls monitor of a mail server (STARTTLS, or port 110, 143, 465, 587, 993 or 995) at least 300 (details.reason tls_mail_interval, min_interval_sec 300) |
| `kind` | `http`, `ping`, `tcping`, `dns`, `cdn`, `trace`, `mtr`, `hijack`, `doh`, `dot`, `doq`, `tls` · obligatorio | tls (v1.5): only where limits.kinds lists it (400 on kind, details.reason kind_not_available otherwise: creating one, or changing a monitor to tls); a tls monitor already there can always be saved |
| `name` | string (≤ 100) · obligatorio | Your name for the monitor |
| `params` | object | Kind parameters as in create-test |
| `rules` | lista de [AlertRule](#object-alertrule) | At most one rule per type. Default: one fail_ratio rule. Every save (PUT) takes a new dns_changed baseline. tls: no hijack rule with STARTTLS; a run's test has no HSTS request |
| `selection` | [NodeSelection](#object-nodeselection) | node_ids pins the nodes; otherwise the center picks count nodes (default: the tier's free node count, and since v1.5 also by selection.networks) once and keeps them. Since v1.5 a monitor that runs on official nodes only (credentials, a private resolver, STARTTLS) or to a port a hosting provider blocks (mail ports) is held to that: the center picks again when a change of kind, target or params makes a node it picked unfit (503 no_nodes_available on selection, details.reason official_only or mail_ports_blocked, when none is left), and named nodes that do not fit are 400 on selection.node_ids (details.reason official_only or mail_ports_blocked, details.node_ids) when they are added or the definition's needs change. Nodes that do not fit any more are skipped by runs and count for no allowance |
| `target` | string (≤ 2048) · obligatorio | What to test, as a target of a test of the same kind |

**Respuesta** `201`

| Nombre | Tipo | Descripción |
|---|---|---|
| `channel_ids` | lista de integer | Channels that get its alerts |
| `created_at` | string (RFC 3339) | When it was made |
| `enabled` | boolean | Switched on. It runs when paused_reason is absent as well |
| `id` | string | ID of the monitor |
| `interval_sec` | integer | Time between two runs, seconds |
| `kind` | string | Kind of test it runs |
| `last_run_at` | string (RFC 3339) | The last run; absent before the first |
| `maintenance_windows` | lista de [MaintenanceWindow](#object-maintenancewindow) | Current and future windows |
| `name` | string | Your name for it |
| `next_run_at` | string (RFC 3339) | The next run; absent while it does not run |
| `node_mode` | `internal`, `explicit` | explicit: nodes you named; internal: nodes picked once by the filters of selection |
| `nodes` | lista de [NodeInfo](#object-nodeinfo) | The nodes it runs on |
| `overage` | boolean | Runs go beyond the tier's free allowance and cost test credits |
| `overage_reasons` | lista de string | count \| interval \| nodes |
| `params` | object | Parameters of the kind, as they were sent |
| `paused_reason` | string | credits \| tier \| policy \| account \| invalid; resume with PATCH enabled true |
| `rules` | lista de [AlertRuleView](#object-alertruleview) | When it raises an alert |
| `selection` | [NodeSelection](#object-nodeselection) | How its nodes were chosen |
| `target` | string | What it tests |
| `updated_at` | string (RFC 3339) | When it was last changed |

## Obtener un monitor {#get-monitor}

`GET /api/v1/monitors/{id}` · Permiso: Solo lectura

```sh
curl https://www.cloud.me/api/v1/monitors/m7Hq2VnT9cRk4WzL8x \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "channel_ids": [
    7
  ],
  "created_at": "2026-11-20T09:30:00Z",
  "enabled": true,
  "id": "m7Hq2VnT9cRk4WzL8x",
  "interval_sec": 300,
  "kind": "http",
  "last_run_at": "2026-12-01T08:00:00Z",
  "maintenance_windows": [],
  "name": "Homepage",
  "next_run_at": "2026-12-01T08:05:00Z",
  "node_mode": "internal",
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
  ],
  "overage": false,
  "overage_reasons": [],
  "params": {
    "method": "GET"
  },
  "rules": [
    {
      "consecutive": 2,
      "enabled": true,
      "fail_pct": 30,
      "firing": false,
      "id": 31,
      "silence_sec": 1800,
      "type": "fail_ratio"
    }
  ],
  "selection": {
    "count": 2,
    "regions": [
      "country:JP",
      "country:DE"
    ]
  },
  "target": "https://www.example.com/",
  "updated_at": "2026-11-20T09:30:00Z"
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the monitor |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `channel_ids` | lista de integer | Channels that get its alerts |
| `created_at` | string (RFC 3339) | When it was made |
| `enabled` | boolean | Switched on. It runs when paused_reason is absent as well |
| `id` | string | ID of the monitor |
| `interval_sec` | integer | Time between two runs, seconds |
| `kind` | string | Kind of test it runs |
| `last_run_at` | string (RFC 3339) | The last run; absent before the first |
| `maintenance_windows` | lista de [MaintenanceWindow](#object-maintenancewindow) | Current and future windows |
| `name` | string | Your name for it |
| `next_run_at` | string (RFC 3339) | The next run; absent while it does not run |
| `node_mode` | `internal`, `explicit` | explicit: nodes you named; internal: nodes picked once by the filters of selection |
| `nodes` | lista de [NodeInfo](#object-nodeinfo) | The nodes it runs on |
| `overage` | boolean | Runs go beyond the tier's free allowance and cost test credits |
| `overage_reasons` | lista de string | count \| interval \| nodes |
| `params` | object | Parameters of the kind, as they were sent |
| `paused_reason` | string | credits \| tier \| policy \| account \| invalid; resume with PATCH enabled true |
| `rules` | lista de [AlertRuleView](#object-alertruleview) | When it raises an alert |
| `selection` | [NodeSelection](#object-nodeselection) | How its nodes were chosen |
| `target` | string | What it tests |
| `updated_at` | string (RFC 3339) | When it was last changed |

## Cambiar un monitor {#update-monitor}

`PUT /api/v1/monitors/{id}` · Permiso: Gestionar monitores y canales de notificación

Replace a monitor's definition (enabled absent keeps the current value; true also resumes a paused monitor)

```sh
curl -X PUT https://www.cloud.me/api/v1/monitors/m7Hq2VnT9cRk4WzL8x \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "channel_ids": [
    7
  ],
  "enabled": true,
  "interval_sec": 600,
  "kind": "http",
  "name": "Homepage",
  "params": {
    "method": "GET"
  },
  "rules": [
    {
      "consecutive": 2,
      "fail_pct": 30,
      "type": "fail_ratio"
    }
  ],
  "selection": {
    "count": 2,
    "regions": [
      "country:JP",
      "country:DE"
    ]
  },
  "target": "https://www.example.com/",
  "updated_at": "2026-12-01T07:40:00Z"
}'
```

```json
{
  "channel_ids": [
    7
  ],
  "created_at": "2026-11-20T09:30:00Z",
  "enabled": true,
  "id": "m7Hq2VnT9cRk4WzL8x",
  "interval_sec": 600,
  "kind": "http",
  "last_run_at": "2026-12-01T08:00:00Z",
  "maintenance_windows": [],
  "name": "Homepage",
  "next_run_at": "2026-12-01T08:10:00Z",
  "node_mode": "internal",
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
  ],
  "overage": false,
  "overage_reasons": [],
  "params": {
    "method": "GET"
  },
  "rules": [
    {
      "consecutive": 2,
      "enabled": true,
      "fail_pct": 30,
      "firing": false,
      "id": 31,
      "silence_sec": 1800,
      "type": "fail_ratio"
    }
  ],
  "selection": {
    "count": 2,
    "regions": [
      "country:JP",
      "country:DE"
    ]
  },
  "target": "https://www.example.com/",
  "updated_at": "2026-12-01T08:02:00Z"
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the monitor |

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `channel_ids` | lista de integer | Channels that get its alerts |
| `enabled` | boolean | Create: default true. PUT: absent keeps the current value; true also resumes a monitor the center paused |
| `interval_sec` | integer (≥ 60, ≤ 86400) · obligatorio | Must also cover one run (the kind's timeout + 15 s). A tls monitor of a mail server (STARTTLS, or port 110, 143, 465, 587, 993 or 995) at least 300 (details.reason tls_mail_interval, min_interval_sec 300) |
| `kind` | `http`, `ping`, `tcping`, `dns`, `cdn`, `trace`, `mtr`, `hijack`, `doh`, `dot`, `doq`, `tls` · obligatorio | tls (v1.5): only where limits.kinds lists it (400 on kind, details.reason kind_not_available otherwise: creating one, or changing a monitor to tls); a tls monitor already there can always be saved |
| `name` | string (≤ 100) · obligatorio | Your name for the monitor |
| `params` | object | Kind parameters as in create-test |
| `rules` | lista de [AlertRule](#object-alertrule) | At most one rule per type. Default: one fail_ratio rule. Every save (PUT) takes a new dns_changed baseline. tls: no hijack rule with STARTTLS; a run's test has no HSTS request |
| `selection` | [NodeSelection](#object-nodeselection) | node_ids pins the nodes; otherwise the center picks count nodes (default: the tier's free node count, and since v1.5 also by selection.networks) once and keeps them. Since v1.5 a monitor that runs on official nodes only (credentials, a private resolver, STARTTLS) or to a port a hosting provider blocks (mail ports) is held to that: the center picks again when a change of kind, target or params makes a node it picked unfit (503 no_nodes_available on selection, details.reason official_only or mail_ports_blocked, when none is left), and named nodes that do not fit are 400 on selection.node_ids (details.reason official_only or mail_ports_blocked, details.node_ids) when they are added or the definition's needs change. Nodes that do not fit any more are skipped by runs and count for no allowance |
| `target` | string (≤ 2048) · obligatorio | What to test, as a target of a test of the same kind |
| `updated_at` | string (RFC 3339) | updated_at of the monitor as you read it. When it was saved since then nothing is changed: 409 conflict with details.reason monitor_changed, read it again. Absent: your definition replaces whatever is there |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `channel_ids` | lista de integer | Channels that get its alerts |
| `created_at` | string (RFC 3339) | When it was made |
| `enabled` | boolean | Switched on. It runs when paused_reason is absent as well |
| `id` | string | ID of the monitor |
| `interval_sec` | integer | Time between two runs, seconds |
| `kind` | string | Kind of test it runs |
| `last_run_at` | string (RFC 3339) | The last run; absent before the first |
| `maintenance_windows` | lista de [MaintenanceWindow](#object-maintenancewindow) | Current and future windows |
| `name` | string | Your name for it |
| `next_run_at` | string (RFC 3339) | The next run; absent while it does not run |
| `node_mode` | `internal`, `explicit` | explicit: nodes you named; internal: nodes picked once by the filters of selection |
| `nodes` | lista de [NodeInfo](#object-nodeinfo) | The nodes it runs on |
| `overage` | boolean | Runs go beyond the tier's free allowance and cost test credits |
| `overage_reasons` | lista de string | count \| interval \| nodes |
| `params` | object | Parameters of the kind, as they were sent |
| `paused_reason` | string | credits \| tier \| policy \| account \| invalid; resume with PATCH enabled true |
| `rules` | lista de [AlertRuleView](#object-alertruleview) | When it raises an alert |
| `selection` | [NodeSelection](#object-nodeselection) | How its nodes were chosen |
| `target` | string | What it tests |
| `updated_at` | string (RFC 3339) | When it was last changed |

## Pausar o reanudar un monitor {#switch-monitor}

`PATCH /api/v1/monitors/{id}` · Permiso: Gestionar monitores y canales de notificación

Pause or resume a monitor, everything else stays as it is

```sh
curl -X PATCH https://www.cloud.me/api/v1/monitors/m7Hq2VnT9cRk4WzL8x \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "enabled": false
}'
```

```json
{
  "channel_ids": [
    7
  ],
  "created_at": "2026-11-20T09:30:00Z",
  "enabled": false,
  "id": "m7Hq2VnT9cRk4WzL8x",
  "interval_sec": 600,
  "kind": "http",
  "last_run_at": "2026-12-01T08:00:00Z",
  "maintenance_windows": [],
  "name": "Homepage",
  "node_mode": "internal",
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
  ],
  "overage": false,
  "overage_reasons": [],
  "params": {
    "method": "GET"
  },
  "rules": [
    {
      "consecutive": 2,
      "enabled": true,
      "fail_pct": 30,
      "firing": false,
      "id": 31,
      "silence_sec": 1800,
      "type": "fail_ratio"
    }
  ],
  "selection": {
    "count": 2,
    "regions": [
      "country:JP",
      "country:DE"
    ]
  },
  "target": "https://www.example.com/",
  "updated_at": "2026-12-01T09:15:00Z"
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the monitor |

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `enabled` | boolean · obligatorio | true: it runs, also when the center had paused it; false: it does not |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `channel_ids` | lista de integer | Channels that get its alerts |
| `created_at` | string (RFC 3339) | When it was made |
| `enabled` | boolean | Switched on. It runs when paused_reason is absent as well |
| `id` | string | ID of the monitor |
| `interval_sec` | integer | Time between two runs, seconds |
| `kind` | string | Kind of test it runs |
| `last_run_at` | string (RFC 3339) | The last run; absent before the first |
| `maintenance_windows` | lista de [MaintenanceWindow](#object-maintenancewindow) | Current and future windows |
| `name` | string | Your name for it |
| `next_run_at` | string (RFC 3339) | The next run; absent while it does not run |
| `node_mode` | `internal`, `explicit` | explicit: nodes you named; internal: nodes picked once by the filters of selection |
| `nodes` | lista de [NodeInfo](#object-nodeinfo) | The nodes it runs on |
| `overage` | boolean | Runs go beyond the tier's free allowance and cost test credits |
| `overage_reasons` | lista de string | count \| interval \| nodes |
| `params` | object | Parameters of the kind, as they were sent |
| `paused_reason` | string | credits \| tier \| policy \| account \| invalid; resume with PATCH enabled true |
| `rules` | lista de [AlertRuleView](#object-alertruleview) | When it raises an alert |
| `selection` | [NodeSelection](#object-nodeselection) | How its nodes were chosen |
| `target` | string | What it tests |
| `updated_at` | string (RFC 3339) | When it was last changed |

## Eliminar un monitor {#delete-monitor}

`DELETE /api/v1/monitors/{id}` · Permiso: Gestionar monitores y canales de notificación

```sh
curl -X DELETE https://www.cloud.me/api/v1/monitors/m7Hq2VnT9cRk4WzL8x \
  -H "Authorization: Bearer $CMT_API_KEY"
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the monitor |

**Respuesta** `204`

Sin contenido.

## Listar las ejecuciones de un monitor {#list-monitor-runs}

`GET /api/v1/monitors/{id}/runs` · Permiso: Solo lectura

List a monitor's runs, newest first (8 days)

```sh
curl https://www.cloud.me/api/v1/monitors/m7Hq2VnT9cRk4WzL8x/runs \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "next_cursor": "3181",
  "runs": [
    {
      "charged": 0,
      "evaluated_at": "2026-12-01T08:00:12Z",
      "failed_count": 0,
      "node_count": 2,
      "ok_count": 2,
      "scheduled_at": "2026-12-01T08:00:00Z",
      "seq": 3182,
      "status": "evaluated",
      "test_id": "t4fK9sQ2mXzB7aLwP1cVeYd"
    },
    {
      "charged": 0,
      "failed_count": 0,
      "node_count": 0,
      "ok_count": 0,
      "scheduled_at": "2026-12-01T07:55:00Z",
      "seq": 3181,
      "skip_reason": "no_nodes",
      "status": "skipped"
    }
  ]
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the monitor |
| `before` (consulta) | integer (≥ 0) | next_cursor of the previous page |
| `limit` (consulta) | integer (≥ 0, ≤ 200) | Page size; 0 or absent: 50 |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `next_cursor` | string | Pass as before to get the next page; absent on the last page |
| `runs` | lista de [MonitorRun](#object-monitorrun) | The runs, the newest first |

## Obtener la disponibilidad y la latencia {#get-monitor-stats}

`GET /api/v1/monitors/{id}/stats` · Permiso: Solo lectura

Availability and latency chart of a monitor

```sh
curl 'https://www.cloud.me/api/v1/monitors/m7Hq2VnT9cRk4WzL8x/stats?from=2026-12-01T07%3A55%3A00Z&to=2026-12-01T08%3A05%3A00Z' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "from": "2026-12-01T07:55:00Z",
  "points": [
    {
      "at": "2026-12-01T08:00:00Z",
      "availability": 1,
      "counted": 2,
      "latency_avg_ms": 182.4,
      "latency_p50_ms": 176.1,
      "latency_p95_ms": 214.9,
      "ok": 2,
      "runs": 2
    }
  ],
  "resolution": "5m",
  "to": "2026-12-01T08:05:00Z"
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the monitor |
| `from` (consulta) | string (RFC 3339) | RFC 3339, from 0001-01-01T00:00:00Z to 9999-12-31T23:59:59Z (outside that 400 invalid_request with details.field query.from, since v1.5); default 24 hours before to (0001-01-01T00:00:00Z is the same as leaving it out); at most 13 months ago (earlier is moved up) |
| `to` (consulta) | string (RFC 3339) | RFC 3339, from 0001-01-01T00:00:00Z to 9999-12-31T23:59:59Z (outside that 400 invalid_request with details.field query.to, since v1.5); default now (0001-01-01T00:00:00Z is the same as leaving it out), and a later time is now. A from not before to (after these defaults): 400 invalid_request with details.field query.to (before v1.5 it named from) |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `from` | string (RFC 3339) | Start of the span |
| `points` | lista de [MonitorStatsPoint](#object-monitorstatspoint) | One entry per interval that has results, the oldest first |
| `resolution` | `5m`, `1h`, `1d` | Length of the intervals; the longer the span, the longer they are |
| `to` | string (RFC 3339) | End of the span |
| `unavailable` | boolean | The result store cannot be read right now |

## Obtener los certificados que ve un monitor {#get-monitor-tls-certs}

`GET /api/v1/monitors/{id}/tls-certs` · Permiso: Solo lectura

The certificates a tls monitor's nodes got, and its cert_changed baseline

```sh
curl https://www.cloud.me/api/v1/monitors/m7Hq2VnT9cRk4WzL8x/tls-certs \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "as_of": "2026-12-01T08:00:00Z",
  "baseline": {
    "keys": [
      "3q2-7wABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhs"
    ],
    "state": "set"
  },
  "certs": [
    {
      "current": true,
      "days_left": 65,
      "first_seen": "2026-11-20T09:31:00Z",
      "in_baseline": true,
      "last_seen": "2026-12-01T08:00:00Z",
      "last_test_id": "t4fK9sQ2mXzB7aLwP1cVeYd",
      "leaf_spki": "3q2-7wABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhs",
      "nodes": 2,
      "not_after": 1801267200,
      "not_before": 1793491200,
      "verified": 2
    }
  ],
  "days_left": 65,
  "expires_at": 1801267200
}
```

At most 100, newest first, keys and validity only (the names are on a run's page). current: seen by the newest run that recorded certificates; as_of, expires_at and days_left come from those and are absent without any. Test IDs of runs older than 30 days are left out. Other kinds: no certificates. baseline is present when the monitor has a cert_changed rule.

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the monitor |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `as_of` | string (RFC 3339) | last_seen of the current certificates; absent without any |
| `baseline` | [MonitorCertBaseline](#object-monitorcertbaseline) | Present when the monitor has a cert_changed rule, enabled or not |
| `certs` | lista de [MonitorTLSCert](#object-monitortlscert) | At most 100, by first_seen, then not_after, newest first, then leaf_spki; empty for other kinds |
| `days_left` | integer | Whole days from now to expires_at; absent without any |
| `expires_at` | integer | The earliest not_after of the current certificates, Unix seconds; absent without any |

## Aceptar los certificados actuales {#accept-monitor-cert-baseline}

`POST /api/v1/monitors/{id}/cert-baseline` · Permiso: Gestionar monitores y canales de notificación

Accept the certificate keys a tls monitor's nodes see now: the cert_changed alert closes and the baseline is learned anew

```sh
curl -X POST https://www.cloud.me/api/v1/monitors/m7Hq2VnT9cRk4WzL8x/cert-baseline \
  -H "Authorization: Bearer $CMT_API_KEY"
```

The open cert_changed alert closes without a notice (details.closed baseline_accepted), the baseline is cleared and learned again from the next runs (at least 3 runs and 1 hour), and runs already claimed no longer count for the rule. Paused and disabled monitors can do it too. 409 conflict with details.reason no_cert_changed_rule when the monitor has no cert_changed rule.

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the monitor |

**Respuesta** `204`

Sin contenido.

## Añadir una ventana de mantenimiento {#create-maintenance-window}

`POST /api/v1/monitors/{id}/maintenance-windows` · Permiso: Gestionar monitores y canales de notificación

Add a maintenance window (no alerts during it)

```sh
curl https://www.cloud.me/api/v1/monitors/m7Hq2VnT9cRk4WzL8x/maintenance-windows \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "ends_at": "2026-12-05T20:00:00Z",
  "starts_at": "2026-12-05T18:00:00Z"
}'
```

```json
{
  "ends_at": "2026-12-05T20:00:00Z",
  "id": 12,
  "starts_at": "2026-12-05T18:00:00Z"
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the monitor |

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `ends_at` | string (RFC 3339) · obligatorio | After starts_at and after now, at most 30 days after starts_at; outside 0001-01-01T00:00:00Z to 9999-12-31T23:59:59Z: 400 invalid_request with details.field ends_at (since v1.5) |
| `starts_at` | string (RFC 3339) · obligatorio | At most 90 days ahead; outside 0001-01-01T00:00:00Z to 9999-12-31T23:59:59Z: 400 invalid_request with details.field starts_at (since v1.5) |

**Respuesta** `201`

| Nombre | Tipo | Descripción |
|---|---|---|
| `ends_at` | string (RFC 3339) | Alerts again from then on |
| `id` | integer | Number of the window |
| `starts_at` | string (RFC 3339) | No alerts from then on |

## Eliminar una ventana de mantenimiento {#delete-maintenance-window}

`DELETE /api/v1/monitors/{id}/maintenance-windows/{window_id}` · Permiso: Gestionar monitores y canales de notificación

```sh
curl -X DELETE https://www.cloud.me/api/v1/monitors/m7Hq2VnT9cRk4WzL8x/maintenance-windows/12 \
  -H "Authorization: Bearer $CMT_API_KEY"
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | string · obligatorio | ID of the monitor |
| `window_id` (ruta) | integer (≥ 1) · obligatorio | Number of the maintenance window |

**Respuesta** `204`

Sin contenido.

## Listar las alertas {#list-alerts}

`GET /api/v1/alerts` · Permiso: Solo lectura

List the alerts of the caller's monitors, newest first

```sh
curl 'https://www.cloud.me/api/v1/alerts?state=resolved' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "events": [
    {
      "details": {
        "counted": 2,
        "failed": 1,
        "pct": 50
      },
      "id": 905,
      "monitor_id": "m7Hq2VnT9cRk4WzL8x",
      "monitor_kind": "http",
      "monitor_name": "Homepage",
      "resolved_at": "2026-11-28T02:25:00Z",
      "rule_id": 31,
      "rule_type": "fail_ratio",
      "started_at": "2026-11-28T02:10:00Z",
      "state": "resolved",
      "test_id": "t4fK9sQ2mXzB7aLwP1cVeYd"
    }
  ],
  "total": 1
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `monitor_id` (consulta) | string (≤ 40) | Only the alerts of this monitor |
| `state` (consulta) | `firing`, `resolved` | Only alerts in this state; absent: both |
| `cursor` (consulta) | string (≤ 100) | next_cursor of the previous page |
| `limit` (consulta) | integer (≥ 0, ≤ 200) | Page size; 0 or absent: 50, at most 200 |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `events` | lista de [AlertEvent](#object-alertevent) | The alerts, the newest first |
| `next_cursor` | string | Pass as cursor to get the next page; absent on the last page |
| `total` | integer | How many alerts match the filters, with the first page (a request without cursor) only: exact up to 1,000, with total_more there are more. Absent on later pages, and when counting would have taken too long |
| `total_more` | boolean | There are more alerts than total |

## Listar los canales de notificación {#list-channels}

`GET /api/v1/channels` · Permiso: Solo lectura

List notification channels

```sh
curl https://www.cloud.me/api/v1/channels \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "channels": [
    {
      "created_at": "2026-11-20T09:25:00Z",
      "destination": "o***@example.com",
      "enabled": true,
      "id": 7,
      "last_sent_at": "2026-11-28T02:14:00Z",
      "name": "On call",
      "type": "email",
      "verified": true
    }
  ]
}
```

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `channels` | lista de [Channel](#object-channel) | Every channel of the account |

## Añadir un canal de notificación {#create-channel}

`POST /api/v1/channels` · Permiso: Gestionar monitores y canales de notificación

```sh
curl https://www.cloud.me/api/v1/channels \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "config": {
    "email": "oncall@example.com"
  },
  "name": "On call",
  "type": "email"
}'
```

```json
{
  "created_at": "2026-11-20T09:25:00Z",
  "destination": "o***@example.com",
  "enabled": true,
  "id": 7,
  "name": "On call",
  "type": "email",
  "verified": false
}
```

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `config` | [ChannelConfig](#object-channelconfig) · obligatorio | Address and secrets; which fields count depends on type |
| `enabled` | boolean | Default true |
| `name` | string (≤ 64) · obligatorio | Your name for the channel |
| `type` | `email`, `webhook`, `telegram`, `wecom`, `dingtalk`, `feishu` · obligatorio | Where the notifications go |

**Respuesta** `201`

| Nombre | Tipo | Descripción |
|---|---|---|
| `code_error` | [Error](#object-error) | In the answer to creating or changing an email channel that has to be confirmed: why no code was sent, as send-channel-code would answer (rate_limited with details.retry_after_sec). The channel is saved all the same. Absent: a code is on its way, or none is needed (verified) |
| `created_at` | string (RFC 3339) | When it was added |
| `destination` | string | Masked destination, e.g. a\*\*\*@example.com |
| `enabled` | boolean | Off: it gets no notifications |
| `id` | integer | Number of the channel |
| `last_error` | string | Why the last notification did not arrive, as a code: blocked, network, timeout, status, provider, config, unverified, rate_limited, expired, disabled, unavailable, no_mail (nothing arrives at the address at present, so nothing was sent), or stopped (somebody who got its mails ended them with the link in one); absent when it arrived |
| `last_sent_at` | string (RFC 3339) | The last notification that arrived; absent when there was none |
| `name` | string | Your name for the channel |
| `no_mail` | boolean | true: nothing arrives at the address of this email channel at present. Give the channel another address. Absent: nothing is held back for this reason |
| `type` | string | email, webhook, telegram, wecom, dingtalk or feishu |
| `verified` | boolean | Email channels get notifications only once verified |
| `webhook_secret` | string | Webhook signing key; returned once: on create, or on update when the stored key had to be replaced. Store it then. |

## Cambiar un canal de notificación {#update-channel}

`PATCH /api/v1/channels/{id}` · Permiso: Gestionar monitores y canales de notificación

```sh
curl -X PATCH https://www.cloud.me/api/v1/channels/7 \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "name": "Night shift"
}'
```

```json
{
  "created_at": "2026-11-20T09:25:00Z",
  "destination": "o***@example.com",
  "enabled": true,
  "id": 7,
  "last_sent_at": "2026-11-28T02:14:00Z",
  "name": "Night shift",
  "type": "email",
  "verified": true
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | integer (≥ 1) · obligatorio | Number of the channel |

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `config` | [ChannelConfig](#object-channelconfig) | The new address and secrets, all of them; absent: as they are |
| `enabled` | boolean | Off: it gets no notifications; absent: as it is |
| `name` | string (≤ 64) | Your name for the channel; absent: as it is |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `code_error` | [Error](#object-error) | In the answer to creating or changing an email channel that has to be confirmed: why no code was sent, as send-channel-code would answer (rate_limited with details.retry_after_sec). The channel is saved all the same. Absent: a code is on its way, or none is needed (verified) |
| `created_at` | string (RFC 3339) | When it was added |
| `destination` | string | Masked destination, e.g. a\*\*\*@example.com |
| `enabled` | boolean | Off: it gets no notifications |
| `id` | integer | Number of the channel |
| `last_error` | string | Why the last notification did not arrive, as a code: blocked, network, timeout, status, provider, config, unverified, rate_limited, expired, disabled, unavailable, no_mail (nothing arrives at the address at present, so nothing was sent), or stopped (somebody who got its mails ended them with the link in one); absent when it arrived |
| `last_sent_at` | string (RFC 3339) | The last notification that arrived; absent when there was none |
| `name` | string | Your name for the channel |
| `no_mail` | boolean | true: nothing arrives at the address of this email channel at present. Give the channel another address. Absent: nothing is held back for this reason |
| `type` | string | email, webhook, telegram, wecom, dingtalk or feishu |
| `verified` | boolean | Email channels get notifications only once verified |
| `webhook_secret` | string | Webhook signing key; returned once: on create, or on update when the stored key had to be replaced. Store it then. |

## Eliminar un canal de notificación {#delete-channel}

`DELETE /api/v1/channels/{id}` · Permiso: Gestionar monitores y canales de notificación

```sh
curl -X DELETE https://www.cloud.me/api/v1/channels/7 \
  -H "Authorization: Bearer $CMT_API_KEY"
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | integer (≥ 1) · obligatorio | Number of the channel |

**Respuesta** `204`

Sin contenido.

## Enviar un nuevo código de verificación {#send-channel-code}

`POST /api/v1/channels/{id}/verification` · Permiso: Gestionar monitores y canales de notificación

Email a new verification code to an email channel

```sh
curl -X POST https://www.cloud.me/api/v1/channels/7/verification \
  -H "Authorization: Bearer $CMT_API_KEY"
```

Older codes of the channel stop working. One address gets a few such mails an hour and a day, over all accounts. At most 3 codes an hour for a channel and 10 a day for an account, those sent when a channel is added or changed included; after that `rate_limited` with `details.retry_after_sec`, also sent as `Retry-After`.

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | integer (≥ 1) · obligatorio | Number of the channel |

**Respuesta** `202`

Sin contenido.

## Verificar un canal de correo {#verify-channel}

`POST /api/v1/channels/{id}/verify` · Permiso: Gestionar monitores y canales de notificación

Verify an email channel with its code

```sh
curl https://www.cloud.me/api/v1/channels/7/verify \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
  "code": "482913"
}'
```

```json
{
  "created_at": "2026-11-20T09:25:00Z",
  "destination": "o***@example.com",
  "enabled": true,
  "id": 7,
  "name": "On call",
  "type": "email",
  "verified": true
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | integer (≥ 1) · obligatorio | Number of the channel |

**Cuerpo de la solicitud**

| Nombre | Tipo | Descripción |
|---|---|---|
| `code` | string · obligatorio | The six digits from the email |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `code_error` | [Error](#object-error) | In the answer to creating or changing an email channel that has to be confirmed: why no code was sent, as send-channel-code would answer (rate_limited with details.retry_after_sec). The channel is saved all the same. Absent: a code is on its way, or none is needed (verified) |
| `created_at` | string (RFC 3339) | When it was added |
| `destination` | string | Masked destination, e.g. a\*\*\*@example.com |
| `enabled` | boolean | Off: it gets no notifications |
| `id` | integer | Number of the channel |
| `last_error` | string | Why the last notification did not arrive, as a code: blocked, network, timeout, status, provider, config, unverified, rate_limited, expired, disabled, unavailable, no_mail (nothing arrives at the address at present, so nothing was sent), or stopped (somebody who got its mails ended them with the link in one); absent when it arrived |
| `last_sent_at` | string (RFC 3339) | The last notification that arrived; absent when there was none |
| `name` | string | Your name for the channel |
| `no_mail` | boolean | true: nothing arrives at the address of this email channel at present. Give the channel another address. Absent: nothing is held back for this reason |
| `type` | string | email, webhook, telegram, wecom, dingtalk or feishu |
| `verified` | boolean | Email channels get notifications only once verified |
| `webhook_secret` | string | Webhook signing key; returned once: on create, or on update when the stored key had to be replaced. Store it then. |

## Enviar una notificación de prueba {#test-channel}

`POST /api/v1/channels/{id}/test` · Permiso: Gestionar monitores y canales de notificación

```sh
curl -X POST https://www.cloud.me/api/v1/channels/7/test \
  -H "Authorization: Bearer $CMT_API_KEY"
```

```json
{
  "delivered": true
}
```

**Parámetros**

| Nombre | Tipo | Descripción |
|---|---|---|
| `id` (ruta) | integer (≥ 1) · obligatorio | Number of the channel |

**Respuesta** `200`

| Nombre | Tipo | Descripción |
|---|---|---|
| `delivered` | boolean | The destination took the notification |
| `error` | string | Why it did not, as a code (see last_error of a channel) |
| `status` | integer | HTTP status the destination answered |

## Objetos {#objects}

### AlertEvent {#object-alertevent}

| Nombre | Tipo | Descripción |
|---|---|---|
| `details` | object | Rule values at the time it fired, e.g. failed, counted, pct; cert_changed: changed, compared, baseline_keys, new_keys (at most 3); cert_invalid: invalid, counted, errors (at most 3); an alert closed without a notice: closed (paused, monitor_disabled, monitor_changed, rule_changed, baseline_accepted) |
| `id` | integer | Number of the alert |
| `monitor_id` | string | ID of the monitor |
| `monitor_kind` | string | The monitor's kind now (v1.5): with rule_type it names what fired, e.g. the hijack rule of a tls monitor (possibly TLS inspection) |
| `monitor_name` | string | Its name now |
| `resolved_at` | string (RFC 3339) | When it was over; absent while it is open |
| `rule_id` | integer | Number of the rule |
| `rule_type` | string | Kind of the rule, as type of AlertRule |
| `started_at` | string (RFC 3339) | When the alert was raised |
| `state` | `firing`, `resolved` | firing: still open |
| `test_id` | string | The run that fired the alert |

### AlertRule {#object-alertrule}

| Nombre | Tipo | Descripción |
|---|---|---|
| `allowed_status` | lista de string | status_code: allowed codes or ranges such as 200-399 or 404; default 200-399 |
| `consecutive` | integer (≥ 0, ≤ 10) | Bad runs in a row before the alert fires; default 2 |
| `days` | integer (≥ 0, ≤ 365) | cert_expiry: alert when the certificate expires within this many days; default 14. tls: the earliest leaf of the sessions with the reference key or a chain that verified, and of those whose certificate expired |
| `enabled` | boolean | Default true |
| `fail_pct` | integer (≥ 0, ≤ 100) | fail_ratio, status_code, dns_changed, hijack, keyword_missing, cert_changed, cert_invalid: alert when at least this percent of the nodes that answered fail the check (at least one node). Default 30; hijack 1 |
| `metric` | `latency`, `ttfb` | latency: average latency (default) or HTTP time to first byte |
| `silence_sec` | integer (≥ 0, ≤ 86400) | A new alert of this rule is not notified again within this period after the last one; the notice waits until the period ends. Default 1800 |
| `threshold_ms` | integer (≥ 0, ≤ 600000) | latency: alert when the average over the answering nodes is above this |
| `type` | `fail_ratio`, `latency`, `status_code`, `cert_expiry`, `dns_changed`, `hijack`, `keyword_missing`, `cert_changed`, `cert_invalid` · obligatorio | hijack applies to hijack monitors (a node judged hijacked, polluted or content_mismatch), since v1.3 to doh and dot monitors (a node judged blocked, intercepted or filtered; not inconsistent) and since v1.5 to tls monitors without STARTTLS (a node whose certificate key differs from the reference and did not verify, other than expired: possibly TLS inspection; nodes without a reference are not counted, and while one of them cannot be judged the alert does not resolve). cert_changed and cert_invalid (v1.5) apply to tls monitors only: cert_changed, a node got a certificate key outside the baseline (learned over at least 3 runs and 1 hour after the baseline is cleared: by a change of the server, tls_name, STARTTLS or the nodes, by accepting it, or when the rule is enabled again); cert_invalid, a node with the reference key got a chain that does not verify (name_mismatch, unknown_authority, invalid) |

### AlertRuleView {#object-alertruleview}

| Nombre | Tipo | Descripción |
|---|---|---|
| `allowed_status` | lista de string | status_code: allowed codes or ranges such as 200-399 or 404; default 200-399 |
| `consecutive` | integer (≥ 0, ≤ 10) | Bad runs in a row before the alert fires; default 2 |
| `days` | integer (≥ 0, ≤ 365) | cert_expiry: alert when the certificate expires within this many days; default 14. tls: the earliest leaf of the sessions with the reference key or a chain that verified, and of those whose certificate expired |
| `enabled` | boolean | Default true |
| `fail_pct` | integer (≥ 0, ≤ 100) | fail_ratio, status_code, dns_changed, hijack, keyword_missing, cert_changed, cert_invalid: alert when at least this percent of the nodes that answered fail the check (at least one node). Default 30; hijack 1 |
| `firing` | boolean | An alert of this rule is open now |
| `id` | integer | Number of the rule |
| `metric` | `latency`, `ttfb` | latency: average latency (default) or HTTP time to first byte |
| `silence_sec` | integer (≥ 0, ≤ 86400) | A new alert of this rule is not notified again within this period after the last one; the notice waits until the period ends. Default 1800 |
| `threshold_ms` | integer (≥ 0, ≤ 600000) | latency: alert when the average over the answering nodes is above this |
| `type` | `fail_ratio`, `latency`, `status_code`, `cert_expiry`, `dns_changed`, `hijack`, `keyword_missing`, `cert_changed`, `cert_invalid` | hijack applies to hijack monitors (a node judged hijacked, polluted or content_mismatch), since v1.3 to doh and dot monitors (a node judged blocked, intercepted or filtered; not inconsistent) and since v1.5 to tls monitors without STARTTLS (a node whose certificate key differs from the reference and did not verify, other than expired: possibly TLS inspection; nodes without a reference are not counted, and while one of them cannot be judged the alert does not resolve). cert_changed and cert_invalid (v1.5) apply to tls monitors only: cert_changed, a node got a certificate key outside the baseline (learned over at least 3 runs and 1 hour after the baseline is cleared: by a change of the server, tls_name, STARTTLS or the nodes, by accepting it, or when the rule is enabled again); cert_invalid, a node with the reference key got a chain that does not verify (name_mismatch, unknown_authority, invalid) |

### Channel {#object-channel}

| Nombre | Tipo | Descripción |
|---|---|---|
| `code_error` | [Error](#object-error) | In the answer to creating or changing an email channel that has to be confirmed: why no code was sent, as send-channel-code would answer (rate_limited with details.retry_after_sec). The channel is saved all the same. Absent: a code is on its way, or none is needed (verified) |
| `created_at` | string (RFC 3339) | When it was added |
| `destination` | string | Masked destination, e.g. a\*\*\*@example.com |
| `enabled` | boolean | Off: it gets no notifications |
| `id` | integer | Number of the channel |
| `last_error` | string | Why the last notification did not arrive, as a code: blocked, network, timeout, status, provider, config, unverified, rate_limited, expired, disabled, unavailable, no_mail (nothing arrives at the address at present, so nothing was sent), or stopped (somebody who got its mails ended them with the link in one); absent when it arrived |
| `last_sent_at` | string (RFC 3339) | The last notification that arrived; absent when there was none |
| `name` | string | Your name for the channel |
| `no_mail` | boolean | true: nothing arrives at the address of this email channel at present. Give the channel another address. Absent: nothing is held back for this reason |
| `type` | string | email, webhook, telegram, wecom, dingtalk or feishu |
| `verified` | boolean | Email channels get notifications only once verified |
| `webhook_secret` | string | Webhook signing key; returned once: on create, or on update when the stored key had to be replaced. Store it then. |

### ChannelConfig {#object-channelconfig}

| Nombre | Tipo | Descripción |
|---|---|---|
| `bot_token` | string (≤ 128) | telegram: the bot token of your own bot |
| `chat_id` | string (≤ 64) | telegram: the chat ID or @channel |
| `email` | string (≤ 254) | email |
| `secret` | string (≤ 128) | dingtalk, feishu: the signing secret (optional) |
| `url` | string (≤ 2048) | webhook, wecom, dingtalk, feishu: the webhook address. A webhook gets each notification as a signed JSON POST whose monitor.target is the monitor's target with the values of query and path parameters (;name=value) and the fragment reading \*\*\* (since v1.5, path parameters since 2026-12-26; parameter names are kept), as in the text of every notification; the monitor itself keeps the full target |

### Error {#object-error}

| Nombre | Tipo | Descripción |
|---|---|---|
| `code` | `invalid_request`, `unauthorized`, `invalid_credentials`, `mfa_required`, `mfa_failed`, `reauth_required`, `api_key_invalid`, `forbidden`, `email_not_verified`, `account_banned`, `ip_not_allowed`, `captcha_required`, `captcha_failed`, `tier_forbidden`, `not_found`, `conflict`, `target_forbidden`, `target_opted_out`, `too_many_nodes`, `too_many_targets`, `rate_limited`, `target_rate_limited`, `quota_exhausted_5h`, `quota_exhausted_7d`, `concurrent_tests_exceeded`, `internal`, `not_implemented`, `no_nodes_available`, `maintenance`, `token_invalid`, `email_taken`, `weak_password`, `credits_insufficient`, `too_many_api_keys`, `passkey_last`, `mfa_not_enabled`, `recovery_login_expired`, `oauth_failed`, `oauth_email_unverified`, `identity_conflict`, `reauth_code_invalid`, `oauth_not_linked`, `not_open`, `verification_failed`, `export_too_large`, `nodes_busy`, `node_limit`, `too_many_hosts`, `too_many_ports`, `test_running`, `retry_expired`, `retry_limit`, `nothing_to_retry`, `retry_not_supported`, `settings_expired`, `too_many_assistants`, `assistant_quota`, `busy` | Machine-readable error code |
| `details` | object | Depends on the code. invalid_request has field, the input it is about. A query parameter is query.&lt;name> when the schema check or a time parameter's range refuses it (query.limit, query.from), and its bare name when a handler's own check refuses a cursor or another filter (cursor, online); a path parameter likewise path.&lt;name> or its bare name. When a request is refused because two time parameters are in the wrong order, field names the later one (to before from on the console's audit list, from not before to on a monitor's chart: query.to; a test list with to before from is just empty). A body field is its path in the request body without a body. prefix (expires_at, selection.node_ids, targets[0]), body the body as a whole. errors lists the failures of the schema check as {location, message} |
| `message` | string | English hint for developers; not for display |
| `message_key` | string | i18n key: errors.&lt;code> |

### MaintenanceWindow {#object-maintenancewindow}

| Nombre | Tipo | Descripción |
|---|---|---|
| `ends_at` | string (RFC 3339) | Alerts again from then on |
| `id` | integer | Number of the window |
| `starts_at` | string (RFC 3339) | No alerts from then on |

### Monitor {#object-monitor}

| Nombre | Tipo | Descripción |
|---|---|---|
| `channel_ids` | lista de integer | Channels that get its alerts |
| `created_at` | string (RFC 3339) | When it was made |
| `enabled` | boolean | Switched on. It runs when paused_reason is absent as well |
| `id` | string | ID of the monitor |
| `interval_sec` | integer | Time between two runs, seconds |
| `kind` | string | Kind of test it runs |
| `last_run_at` | string (RFC 3339) | The last run; absent before the first |
| `maintenance_windows` | lista de [MaintenanceWindow](#object-maintenancewindow) | Current and future windows |
| `name` | string | Your name for it |
| `next_run_at` | string (RFC 3339) | The next run; absent while it does not run |
| `node_mode` | `internal`, `explicit` | explicit: nodes you named; internal: nodes picked once by the filters of selection |
| `nodes` | lista de [NodeInfo](#object-nodeinfo) | The nodes it runs on |
| `overage` | boolean | Runs go beyond the tier's free allowance and cost test credits |
| `overage_reasons` | lista de string | count \| interval \| nodes |
| `params` | object | Parameters of the kind, as they were sent |
| `paused_reason` | string | credits \| tier \| policy \| account \| invalid; resume with PATCH enabled true |
| `rules` | lista de [AlertRuleView](#object-alertruleview) | When it raises an alert |
| `selection` | [NodeSelection](#object-nodeselection) | How its nodes were chosen |
| `target` | string | What it tests |
| `updated_at` | string (RFC 3339) | When it was last changed |

### MonitorCertBaseline {#object-monitorcertbaseline}

| Nombre | Tipo | Descripción |
|---|---|---|
| `keys` | lista de string | Sorted; may hold keys the timeline no longer lists |
| `learning_runs` | integer | Runs learned from; absent when state is none |
| `learning_since` | string (RFC 3339) | The first run learned from; absent when state is none |
| `state` | `none`, `learning`, `set`, `overflow` | none: cleared, nothing learned yet; learning: keys are still being added (at least 3 runs and 1 hour); set: learned, a key outside it is a change; overflow: more than 512 keys, the rule says nothing until the baseline is accepted again. This state judges the hour by the time of the request, the rule by the scheduled time of each run, so the two can differ by up to one interval |

### MonitorLimits {#object-monitorlimits}

| Nombre | Tipo | Descripción |
|---|---|---|
| `kinds` | lista de string | The kinds a monitor can be created with, or changed to, here (v1.5: tls only where the center offers it) |
| `max_nodes` | integer | Most nodes per monitor that are free of charge; -1: unlimited |
| `min_interval_sec` | integer | Shortest interval that is free of charge, seconds; 0: no monitors on this tier |
| `monitor_max` | integer | Monitors that run free of charge; 0: none on this tier, -1: unlimited |

### MonitorRun {#object-monitorrun}

| Nombre | Tipo | Descripción |
|---|---|---|
| `charged` | integer | Test credits charged for this run |
| `evaluated_at` | string (RFC 3339) | When its results were judged; absent before |
| `failed_count` | integer | Nodes whose test failed because of the target. A node that was offline, gave no answer in time or failed on its own side counts neither here nor in ok_count |
| `node_count` | integer | Nodes that were to answer |
| `ok_count` | integer | Nodes whose test went well |
| `scheduled_at` | string (RFC 3339) | When it was due |
| `seq` | integer | Number of the run, from 1 for each monitor |
| `skip_reason` | string | Why a run was skipped, as a code: no_nodes, nodes_busy, credits, tier, policy, account, rate_limited, unavailable, invalid or error |
| `status` | `pending`, `running`, `evaluated`, `skipped`, `lost`, `cancelled` | pending: about to start; running; evaluated: done; skipped: see skip_reason; lost: it never ran; cancelled: stopped |
| `test_id` | string | The run's test; open it like any test |

### MonitorStatsPoint {#object-monitorstatspoint}

| Nombre | Tipo | Descripción |
|---|---|---|
| `at` | string (RFC 3339) | Start of the interval |
| `availability` | number | ok / counted, 0..1; absent when counted is 0 |
| `counted` | integer | Results that say something about the target (not refused, cancelled or failed on the node itself) |
| `latency_avg_ms` | number | Average time, milliseconds; absent without a result |
| `latency_p50_ms` | number | Median time, milliseconds; absent without a result |
| `latency_p95_ms` | number | 95 % of the results were at least this fast, milliseconds; absent without a result |
| `ok` | integer | Results that went well |
| `runs` | integer | Node results in the bucket |

### MonitorTLSCert {#object-monitortlscert}

| Nombre | Tipo | Descripción |
|---|---|---|
| `current` | boolean | Seen in the newest run that recorded certificates |
| `days_left` | integer | Whole days from now to not_after, rounded down; negative once it expired |
| `first_seen` | string (RFC 3339) | The first run that saw it |
| `first_test_id` | string | The run that first saw it; absent after 30 days (the run's test is gone) |
| `in_baseline` | boolean | Its key is in the cert_changed rule's baseline |
| `last_seen` | string (RFC 3339) | The last run that saw it |
| `last_test_id` | string | The run that last saw it; absent after 30 days |
| `leaf_spki` | string | SHA-256 of the leaf's public key, unpadded base64url (43 characters) |
| `nodes` | integer | Nodes that got it in the last run that saw it |
| `not_after` | integer | Unix seconds |
| `not_before` | integer | Unix seconds |
| `verified` | integer | Of those, nodes whose chain verified |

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
