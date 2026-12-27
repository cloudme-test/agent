# API abierta

El sitio web y la API abierta comparten los mismos puntos de conexión con el prefijo `/api/v1`. Consulta la [referencia](./reference).

## Autenticación {#authentication}

- Crea claves en la sección «Claves de API» de Mi cuenta, con un máximo de 5 por cuenta. Cada clave se muestra completa
  una sola vez. El servidor almacena un valor hash.
- Los permisos disponibles son el acceso de solo lectura, la ejecución de pruebas, la gestión de monitores y canales de notificación, y la gestión de nodos. Puedes vincular una clave a una lista de direcciones IP permitidas.
- Envía la clave con cada solicitud.

```http
Authorization: Bearer <your API key>
```

Las llamadas a la API no requieren verificación en dos pasos. Los usuarios invitados no pueden usar la API.

## La primera prueba en tres comandos {#first-test}

Crea primero una clave con el permiso «Ejecutar pruebas». El paso 1 devuelve el `id` de la prueba; escríbelo en lugar de `TEST_ID`.

```sh
export CMT_API_KEY=cmt_...

# 1. Inicia la prueba
curl https://www.cloud.me/api/v1/tests \
  -H "Authorization: Bearer $CMT_API_KEY" -H 'Content-Type: application/json' \
  -d '{"kind": "ping", "targets": ["example.com"],
       "selection": {"regions": ["country:JP"], "count": 5}}'

# 2. Recibe los resultados en directo
curl -N https://www.cloud.me/api/v1/tests/TEST_ID/events \
  -H "Authorization: Bearer $CMT_API_KEY"

# 3. Guárdalos como tabla
curl -o results.csv 'https://www.cloud.me/api/v1/tests/TEST_ID/export?format=csv' \
  -H "Authorization: Bearer $CMT_API_KEY"
```

En la [referencia](./reference) están todas las operaciones, con sus campos y un ejemplo.

## Cuota {#quota}

- La API comparte con el sitio web la cuota de puntos de la ventana de 5 horas y la de la ventana de 7 días. Si se agotan los puntos de cualquiera de las dos, las pruebas consumen créditos.
- También hay un límite de solicitudes por minuto, que por defecto es de 60.
- También hay un límite de [hosts y puertos distintos](../guide/limits) por hora. Si una prueba lo supera, la respuesta es 429 `too_many_hosts` o `too_many_ports`, y `details.available_at` indica cuándo se podrá iniciar.
- Al restablecer la contraseña se revocan todas las claves de API, y también al cambiarla, salvo que elijas conservarlas. Te avisamos por correo electrónico.
- Cada respuesta indica la cuota restante mediante los encabezados `X-Quota-5h-Remaining`, `X-Quota-5h-Reset`, `X-Quota-7d-Remaining` y `X-Quota-7d-Reset`.

## Inicio de una prueba y resultados en tiempo real {#starting-a-test-and-live-results}

1. `POST /api/v1/tests` inicia una prueba y devuelve su identificador.
2. `GET /api/v1/tests/{id}/events` transmite los resultados mediante SSE. Usa `Last-Event-ID` para volver a conectarte. Cada conexión
   vuelve a enviar primero los resultados almacenados. Usa `task_id` para eliminar los duplicados.
3. `GET /api/v1/tests/{id}` devuelve los resultados y `GET /api/v1/tests/{id}/export?format=csv|json` los exporta.
4. `POST /api/v1/tests/{id}/cancel` detiene una prueba (se usa principalmente para Ping continuo).

Ping, Ping continuo, traceroute y MTR usan IPv4 por defecto si omites la familia de direcciones. Si quieres usar IPv6, selecciónalo explícitamente.

Para seleccionar nodos con `selection.regions`, usa `continent:XX`, `country:XX` (Hong Kong, Macao y Taiwán tienen entradas propias) y
`cn:<province>`. Se usan los nodos que coincidan con alguna de las entradas. Asia (`continent:AS`) incluye China continental, Hong Kong, Macao y
Taiwán. Los alias `cn` (China continental), `hmt` (Hong Kong, Macao y Taiwán) y `overseas` (el resto del mundo) conservan
su significado. `continent:AS-legacy` puede aparecer en monitores guardados antes de v1.1. Designa Asia sin CN/HK/MO/TW y
solo se puede conservar donde ya estaba configurado. `selection.isps` acepta operadores de China continental. `other` identifica a los nodos sin
operador de China continental. Abarca la mayoría de los nodos fuera de China continental (si un nodo del exterior está en la red de un operador de China continental, como ocurre a menudo en Hong Kong,
se considera que pertenece a ese operador) y los nodos de China continental que pertenecen a otras redes.

`selection.networks` (v1.4.1) selecciona nodos según el valor que `GET /api/v1/nodes` devuelve en el campo `network` de cada nodo. El valor puede ser un ID de operador de la tabla de operadores (por ejemplo, `digitalocean`, `vultr`, `hkbn` o `comcast`) o `AS<number>` para un AS cuyo operador se indica en la información del nodo (`NodeInfo.isp`). Este último formato se usa si el AS no figura en la tabla de operadores o si un administrador le ha asignado un nombre propio. `network_kind` indica el tipo de red. Los nodos de un proveedor de nube (`cloud`) se usan independientemente de su ubicación. En el caso de un operador de red (`carrier`), solo se usan sus nodos ubicados fuera de China continental. Sus nodos en China continental se seleccionan con `selection.isps`. Si también se especifica `selection.isps`, se usan los nodos que cumplen al menos uno de los dos criterios. El valor de red de un nodo puede cambiar. Pasa a ser `AS<number>` cuando un administrador asigna un nombre al AS del nodo y vuelve a ser un ID de operador cuando se elimina ese nombre. También pasa a ser un ID de operador cuando la tabla de operadores incorpora ese AS. Por eso, consulta el valor en la lista de nodos y evita guardarlo. Un monitor conserva los valores de red con los que se guardó (se puede guardar sin cambios, pausar y reanudar). Si se indica un ID de operador desconocido, se rechaza la solicitud con `invalid_request`. También se rechaza el uso de `AS<number>` para un AS que ya figura en la tabla de operadores. En ese caso, `details.reason` contiene `network_is_operator` y `details.operator` indica el ID de operador que se debe usar. Si un administrador ha asignado un nombre propio a cada AS de un operador, el ID de ese operador también se rechaza. En ese caso, `details.reason` contiene `network_renamed` y los valores `AS<number>` que se deben usar figuran en `details.networks`. Por ahora, los nodos con `broad_only` solo se usan en selecciones amplias. Quedan excluidos de las selecciones por `cn:<province>`, `selection.isps`, `selection.networks`, `selection.node_ids` o `selection.reuse_test_id`. Los nodos con `kinds` solo aceptan los tipos de tarea indicados (porque quien los aloja los ha restringido o porque son nuevos y solo aceptan `http`, `dns`, `tcping` y `ping`). Si una prueba incluye alguna tarea de un tipo que el nodo no acepta, el nodo queda excluido. Para `cdn` hacen falta `dns` y `http`, y para `hijack`, `dns`, `pollution_probe` y `http`. Para `tls` hacen falta `tls` y `http`, y para `ipv6check`, `dns`, `http` y `ping`. Los nodos sin `kinds` aceptan todos los tipos de tarea. Los clientes que no reconocen estos campos los ignoran y omiten `selection.networks` en la solicitud.

## Pruebas de DNS cifrado {#encrypted-dns-tests}

Una prueba con `kind` igual a `doh` (DNS sobre HTTPS), `dot` (DNS sobre TLS) o `doq` (DNS sobre QUIC) consulta a un resolvedor. La [guía de herramientas](../guide/tools#encrypted-dns)
explica qué se mide y qué significan los veredictos. El objetivo es el resolvedor, que se indica mediante una URL DoH que empiece por `https://` o una dirección DoT o DoQ con el formato `host[:port]`
(puerto 853 por defecto). Una prueba por lotes admite varios resolvedores y una de comparación, dos.

```json
{"kind": "doh", "mode": "batch",
 "targets": ["https://dns.example.com/dns-query", "https://doh.example.net/dns-query"],
 "params": {"name": "example.com", "type": "AAAA", "count": 3, "method": "post", "http_version": "auto"}}
```

- `params`, según los esquemas del protocolo del agente `params-doh.json` y `params-dot.json`, admite `name`, `type` (`A` por defecto, con
  `HTTPS`, `SVCB`, `DS` y `DNSKEY` como opciones adicionales), `count` de 1 a 5 (2 por defecto), `do`, `cd`, `nsid` y `padding` (todos desactivados por defecto),
  y `timeout_ms` de 1000 a 15000 (10000 por defecto). Para `doh` también admite `method` (`post` por defecto, con `get` y `json` como alternativas),
  `http_version` (`auto`, `1.1`, `2` o `3`, con `3` disponible solo en nodos compatibles con HTTP/3) y `resolve_ip`. Para `dot` y `doq` también admite `tls_name`.
- `"recursion": true` activa la recursión completa (sin caché). Cada nodo consulta un nombre de un solo uso que sustituye a `name`. El
  centro decide si se usa este modo y los nodos nunca reciben el indicador. Si un servidor carece de este modo, responde con
  `invalid_request` y `details.reason` igual a `recursion_unavailable` (`GET /api/v1/encdns/resolvers` indica si está
  disponible). Este modo no se puede usar en los monitores.
- `name` está sujeto a las mismas reglas que el objetivo de una prueba de DNS, incluida la exclusión (opt-out) por parte de los propietarios de sitios web.
- Un resolvedor privado solo se prueba en nodos oficiales y el resumen de la prueba incluye `official_only: true`. Se considera privado un resolvedor con
  una URL DoH que incluya en la ruta un identificador de cuenta o un token, o que contenga parámetros de consulta adicionales. También se considera privado si el nombre de host de DoH, DoT o DoQ (o `tls_name`) está bajo
  un dominio que el servicio de resolución asigna a una cuenta o si su primera etiqueta parece un token (16 o más dígitos hexadecimales, un UUID o
  al menos 20 caracteres que combinen letras y dígitos).
- En los resultados, `result` sigue el esquema de `result-doh.json` o `result-dot.json`. La latencia de la prueba corresponde a `timing.cold_ms`, que mide
  la primera consulta e incluye las negociaciones iniciales. Los nuevos valores de `error_reason` son `dns_malformed` (la respuesta no era un mensaje DNS
  correspondiente a la consulta enviada), `doh_status` (código de estado HTTP distinto de 200, incluidas las redirecciones) y `doh_not_dns` (código 200
  con un cuerpo que no contiene una respuesta DNS, a menudo una página de bloqueo). Un código de respuesta como `NXDOMAIN` cuenta como resultado válido de la prueba.
- Los valores de `verdict` son `ok`, `blocked`, `intercepted`, `filtered` o `inconsistent`. Los códigos de motivo figuran en `reasons` (texto de la interfaz
  `encdnsReason.<code>`). Para blocked, son `port_refused`, `ip_timeout`, `conn_reset` (reinicio de la conexión antes de iniciar TLS, a partir de la versión 1.3.1), `sni_reset` (reinicio de la conexión después de enviar el nombre del servidor TLS) y `http_blocked`. Para intercepted, son `cert_untrusted` y
  `cert_unknown_key`. Para filtered, son `ede_blocked`, `nxdomain_vs_baseline` y `sinkhole_answer`. Para inconsistent, el código es
  `outside_baseline`. `ok` indica que se comprobó la respuesta y que es coherente. Una respuesta que no se pudo
  comprobar (por falta de referencia para el tipo de registro, porque está vacía o por SERVFAIL) carece de `verdict`. A partir de la versión 1.3.0 de los agentes, hay otros dos
  motivos para `blocked` que proceden de la consulta que hace el propio nodo para resolver el nombre de host del resolvedor (`result.bootstrap_class`).
  `dns_poisoned` indica que la consulta devolvió una dirección privada o una dirección pública ajena a las redes del resolvedor a la que luego no se pudo
  conectar. Una respuesta con una dirección del rango 198.18.0.0/15 (una IP ficticia de un proxy) queda sin veredicto. `dns_failed` indica que el nodo obtuvo NXDOMAIN o SERVFAIL
  y que un nodo de otra red sí obtuvo una respuesta.
- Si falla la verificación de una sesión TLS, en `result.tls.certs[]` solo se conservan `not_before` y `not_after` (`subject` e
  `issuer` quedan vacíos y se omite `sans`). Se conservan `verify_error` y `leaf_spki`.
- `answer_digest` identifica el grupo al que pertenece la respuesta del nodo. `egress` (solo con recursión completa) indica desde dónde llegaron a nuestro
  servidor autoritativo las consultas que el resolvedor hizo para ese nodo. Se indica con `asn`, `country_code`, `region_code` y `city_geoname_id`, o solo con
  `hidden: true` si procedían de la propia red del nodo. La dirección IP se omite en todos los casos.
- `GET /api/v1/tests/{id}` añade `encdns.targets[]`, que resume por resolvedor todos los resultados de la prueba. El resumen incluye `nodes`,
  `answered`, `median_cold_ms` y `median_reused_ms` (-1 si no hay datos para calcular la mediana), `checked` (número de respuestas que se pudieron comprobar)
  y `consistent` (cuántas de esas respuestas fueron coherentes), `verdicts` y `reasons` (recuentos), `alt_svc_h3`, `health_score` (solo para su visualización),
  `recursion` y `answer_groups[]` (`digest`, `rcode`, `answers` como cadenas ordenadas en el formato `"TYPE data"`, hasta un máximo de 20, y
  `nodes`).
- `GET /api/v1/encdns/resolvers` enumera los resolvedores públicos que el sitio web ofrece como opciones predefinidas e incluye `recursion`, que indica si
  está disponible el modo de recursión completa.

## Red de las direcciones de un resultado {#network-of-the-addresses-in-a-result}

Para una prueba finalizada, `GET /api/v1/tests/{id}` (y la exportación en JSON) añade `bgp` con la red de las direcciones
públicas de sus resultados (saltos de ruta, direcciones resueltas, respuestas DNS, nodos de CDN y registros de un informe
de Preparación para IPv6), tal como la conocía bgp.cloud.me cuando terminó la prueba. Esta información se almacena con la
prueba, por lo que un enlace compartido y el historial muestran lo mismo que se vio la primera vez. El cambio solo añade
información y conserva intactos los campos existentes.

- `bgp.ips` asocia una dirección en texto canónico con su ruta. Si es una dirección IPv6 mapeada a IPv4, se usa su
  forma IPv4. La ruta incluye `asn`, `prefix`, `country` y `rpki_status`, que puede ser `valid`, `invalid` o `not_found`
  y se omite cuando se desconoce el estado.
- `bgp.asns` asocia un número de AS (una cadena decimal) con sus nombres una sola vez por AS, independientemente de
  cuántas direcciones tenga. Los nombres se indican en `as_name` y `as_name_i18n` (por idioma). Para mostrar un nombre
  en el idioma L, usa `as_name_i18n[L]` si está disponible. Si no, usa `as_name_i18n.en` y, en su defecto, `as_name`.
- Si una dirección no figura en `bgp.ips`, no hay información sobre ella (el sitio no la enruta o no fue posible
  consultarlo). No muestres nada para esa dirección.
- La información se añade una vez finalizada la prueba, en un plazo de unos 30 segundos (por lo general, solo unos segundos).
  Mientras está pendiente, `bgp_pending` vale `true`. Esto indica que la prueba ya terminó, que no es una ejecución de un
  monitor, que terminó en la última hora y que la información aún no se ha escrito. `bgp_pending` solo tiene sentido para
  una prueba finalizada (cuando `summary.finished_at` tiene un valor). En ese caso, vuelve a consultar la prueba
  aproximadamente cada 2 segundos mientras `bgp_pending` siga siendo `true`. Si al cabo de aproximadamente un minuto
  (unas 30 consultas) el campo sigue valiendo `true`, deja de consultar la prueba, muestra la información disponible y
  vuelve a consultarla solo cuando el usuario recargue la página. Si vale `false` o el campo está ausente, no vuelvas a
  consultar la prueba para obtener esa información. Una dirección que no figure en `bgp.ips` carece de información y no
  se debe mostrar ningún marcador de posición como «cargando».
- Una ejecución de un monitor nunca tiene información de BGP. El campo `bgp` está ausente y `bgp_pending` siempre vale `false`.

## Países de los nodos de una prueba en ejecución {#node-countries-of-a-running-test}

Para una prueba que aún no ha terminado, `GET /api/v1/tests/{id}` añade `node_countries` a su primera página (`offset` 0) para indicar cuántos nodos de la prueba hay en cada país. Así, una página que se abra mientras la prueba está en ejecución puede preparar sus filas por país antes de que llegue el primer resultado. El cambio se limita a añadir información y mantiene intactos los campos existentes.

- Cada entrada tiene la forma `{"country": "JP", "count": 12}`, donde `country` es el código de `NodeInfo.country_code` en mayúsculas (`CN` corresponde a China continental y `HK`, `MO` y `TW` se cuentan por separado) y `count` es el número de nodos de la prueba en ese país. Las entradas se ordenan primero por `count`, de mayor a menor, y después por `country` (una entrada sin país precede a las demás que tienen el mismo `count`).
- Se cuentan todos los nodos de la prueba, con independencia de si han confirmado la recepción o han respondido (la confirmación de recepción no se almacena, por lo que no se puede consultar después), y los recuentos suman `summary.node_count`. Si se vuelve a enviar una tarea a otro nodo (después de `node_busy`), se cuenta para el nodo al que está asignada cuando se consulta la prueba. Un nodo sin país (deshabilitado o eliminado, o cuya ubicación aún se desconoce) se cuenta en la entrada con `country` `""`.
- El campo está presente mientras `summary.finished_at` esté ausente (la prueba está en ejecución o está detenida y aún no se ha cerrado), y solo en la primera página. Se omite en las pruebas finalizadas y en todas las páginas con un `offset` mayor que 0. El flujo de eventos se mantiene intacto y la exportación en JSON (`GET /api/v1/tests/{id}/export?format=json`) no incluye `node_countries`.
- El campo carece de identificadores de nodos y de direcciones. Los nodos solo se nombran en los resultados. En una página que muestra una fila por nodo y destino, el número de filas de un país es `count` multiplicado por el número de destinos distintos en `summary.targets` (si la solicitud incluye un destino dos veces, se cuenta una sola vez).

## Añadir nodos desde un script {#adding-nodes-from-a-script}

Una clave con el permiso «Gestionar nodos» puede obtener tokens de instalación y modificar tus propios nodos. Las demás claves reciben 403 (`forbidden`)
en esas llamadas. Concede el permiso solo a las claves que lo necesiten: quien tenga una de ellas puede añadir nodos a tu cuenta
y ver las direcciones públicas de tus nodos.

1. `POST /api/v1/account/node-tokens` devuelve un token de instalación (`token`) que funciona una sola vez, hasta `expires_at`. Al enviar
   `"accept_rules": true` confirmas que has leído y aceptas las [reglas de los nodos](../nodes/rules).
2. Ejecuta el [instalador](../nodes/install) con el token en la máquina. Cada nodo necesita su propio token.
3. `GET /api/v1/account/nodes` muestra tus nodos. `PATCH /api/v1/account/nodes/{id}` pausa o reanuda un nodo (`paused`) y
   cambia sus límites (`limits`) o su zona (`district_geoname_id`). Con este permiso, la lista incluye las direcciones públicas de cada nodo
   (`ipv4`, `ipv6`). Un nodo no se puede eliminar con una clave: hazlo en Mi cuenta, con la sesión iniciada.

```sh
curl -fsS -X POST https://www.cloud.me/api/v1/account/node-tokens \
  -H "Authorization: Bearer $CMT_API_KEY" -H "Content-Type: application/json" \
  -d '{"accept_rules": true}'
```

Tu dirección de correo debe estar verificada. Cada cuenta puede solicitar 10 tokens por hora (a partir de ahí, 429 `rate_limited`) y tiene un límite
de nodos nuevos, descrito en las reglas de los nodos. Al alcanzarlo, la respuesta es 409 `node_limit`, con el límite en `details.limit`.

## Errores {#errors}

Los errores incluyen `code`, `message_key` y `details`. El sitio web muestra el texto en tu idioma. Los programas deberían usar `code`.

`busy` (503): la lectura de una página de una lista tardó demasiado y se interrumpió. Inténtalo de nuevo pasados `details.retry_after_sec` segundos, valor que también se envía en `Retry-After`, o pide un intervalo de tiempo más corto.

Un cambio queda hecho en cuanto se responde a su solicitud, pero un `GET` con una clave de API enviado justo después puede llegar a otro centro y mostrar durante unos segundos el estado anterior; en ese caso, repítelo.

En `invalid_request`, `details.field` indica la entrada. Un parámetro de consulta es `query.<nombre>` cuando lo rechaza la validación del esquema o el rango de un parámetro de fecha y hora (`query.limit`, `query.from`), y su nombre tal cual cuando la comprobación propia del servidor rechaza un cursor u otro filtro (`cursor`); un parámetro de ruta, igualmente, `path.<nombre>` o su nombre tal cual. Cuando una solicitud se rechaza porque dos parámetros de fecha y hora están en el orden equivocado, indica el posterior (el gráfico de un monitor con `from` no anterior a `to`: `query.to`). Un campo del cuerpo de la solicitud es su ruta dentro del cuerpo sin el prefijo `body.` (`expires_at`, `selection.node_ids`, `targets[0]`), y `body` es el cuerpo completo. Las fechas y horas, en parámetros y en el cuerpo, van de `0001-01-01T00:00:00Z` a `9999-12-31T23:59:59Z` (desde v1.5; fuera de ese rango, `invalid_request` con ese campo).

## Nodos ocupados {#busy-nodes}

Cada nodo ejecuta hasta 16 tareas a la vez (4 en un enrutador). Quien aloja el nodo puede reducir ese límite.

- Al iniciar una prueba, se devuelve `no_nodes_available` (503) si ningún nodo en línea cumple los criterios, y `nodes_busy` (503) si hay nodos que
  los cumplen y todos están al límite de su capacidad. `details.retry_after_sec` y el encabezado `Retry-After` indican cuándo volver a intentarlo.
- Las tres regiones del centro y las ejecuciones de sus monitores envían tareas por separado (cuatro emisores en total). Cada emisor solo conoce las tareas más recientes de los demás
  cuando el nodo envía su siguiente informe, como máximo 25 segundos después. Si varios emisores saturan el mismo nodo en ese intervalo, el nodo
  puede recibir hasta 3 veces su límite en tareas adicionales. El nodo rechaza el exceso (`node_busy`). Estas tareas solo se reenvían si los operadores lo han activado (está desactivado de forma predeterminada). En ese caso, en una selección aleatoria de pago en la que
  cada nodo ejecuta una sola tarea, una tarea rechazada se envía una vez a otro nodo que cumpla los requisitos y tenga capacidad disponible
  (nunca a uno que se sepa que te pertenece), si el plazo de la tarea lo permite. En los demás casos, así como para los nodos especificados o los tuyos,
  la tarea se envía una vez más al mismo nodo cuando su siguiente informe indique que tiene capacidad disponible. Una tarea se envía como máximo tres veces en total. Solo se cobran las tareas que se ejecutan.
  Si una tarea sigue siendo rechazada, su resultado tiene el estado `rejected` y el código `node_busy`. Esa tarea no se cobra.
- Si una prueba envía simultáneamente a cada nodo más tareas de las que este puede aceptar (una prueba de Preparación para IPv6 envía hasta unas 16 y un
  enrutador admite 4), la selección aleatoria solo elige esos nodos cuando se agotan los que pueden aceptar todas las tareas, dentro del cupo de cada ubicación.
  Un nodo con capacidad insuficiente, ya sea elegido al azar o indicado expresamente, ejecuta las tareas que puede admitir y también rechaza las demás con `node_busy`.

## Cambios {#changes}

Los cambios de DNS cifrado consisten solo en adiciones (consulta [Pruebas de DNS cifrado](#encrypted-dns-tests)).
- `POST /api/v1/tests` y los monitores aceptan los tipos `doh`, `dot` y, desde la v1.3, `doq`. Los valores de `TestSummary.kind` y `NodeResult.kind` pueden ser
  `doh`, `dot` o `doq`.
- `NodeResult.verdict` incorpora `blocked`, `intercepted`, `filtered` e `inconsistent` (antes solo se establecía
  para las pruebas de Detección de secuestro), con códigos de motivo en `reasons`. `NodeResult` incorpora `answer_digest` y `egress`, y `TestDetail` incorpora `encdns`.
- `NodeResult.error_reason` incorpora `dns_malformed`, `doh_status` y `doh_not_dns`.
- Nuevo punto de conexión `GET /api/v1/encdns/resolvers`.

El inglés pasó a ser el idioma predeterminado del sitio web y de la API.
- En `GET /api/v1/tests/{id}/export`, el valor predeterminado de `lang` (el idioma de los nombres de los nodos en CSV) es ahora `en`. Antes era
  `zh-CN`. Indica `lang=zh-CN` para obtener la salida en el idioma anterior.
- En `POST /api/v1/auth/register` y `POST /api/v1/auth/oauth/google/start`, el valor predeterminado de `locale` es ahora `en`. Antes era `zh-CN`.
- Los campos de idioma aceptan `en`, `zh-CN`, `zh-TW`, `ja`, `ko`, `es`, `ru` y `pt-BR`, escritos exactamente así.

La selección de nodos se organiza por continente.
- `continent:AS` ahora incluye China continental, Hong Kong, Macao y Taiwán, así que los scripts que lo envíen también obtendrán nodos
  de esos lugares. Antes designaba el resto de Asia (indica los países para conservar ese conjunto). Los demás continentes y los alias `cn`, `hmt` y
  `overseas` conservan su alcance.
- El selector de nodos del sitio web permite elegir primero el continente, después el país o la región y, por último, la provincia de China continental. Se retiraron las opciones
  `cn`, `hmt` y `overseas`.
- Las pruebas de Preparación para IPv6 sin selección de nodos usan 12 nodos repartidos entre continentes. La distribución es de 4 en Asia (2 en China continental, en redes de distintos
  ISP), 3 en Europa, 2 en América del Norte, 1 en América del Sur, 1 en Oceanía y 1 en África. Antes se usaban 6 en China continental, 2 entre Hong Kong, Macao y Taiwán
  y 4 en el resto del mundo.
- Los monitores guardados con `continent:AS` antes de v1.1 usan ahora `continent:AS-legacy` (con los mismos nodos que tenían). Una solicitud PUT puede conservar ese valor.
- `selection.isps` conserva su comportamiento. `other` corresponde a un nodo sin operador de China continental (la mayoría de los nodos fuera de China continental).

El cambio relativo a la información de BGP consiste solo en adiciones (consulta [Red de las direcciones de un resultado](#network-of-the-addresses-in-a-result)).
- `TestDetail` incorpora `bgp` y `bgp_pending` y conserva intactos todos los campos existentes.

Países de los nodos de una prueba en ejecución (cambio que solo añade información, descrito en [Países de los nodos de una prueba en ejecución](#node-countries-of-a-running-test)).
- En la primera página de una prueba que aún no ha terminado, `TestDetail` incorpora `node_countries`, que indica cuántos nodos de la prueba hay en cada país. Los campos existentes se mantienen intactos.
