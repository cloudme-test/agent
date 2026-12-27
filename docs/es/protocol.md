# Protocolo del agente

<!-- open-source: on -->

El agente es de código abierto y se distribuye bajo la licencia Apache-2.0. El protocolo, que se resume a continuación, se define en el directorio `proto/` del repositorio `github.com/cloudme-test/agent` (tipos de Go y JSON Schema).

<!-- open-source: end -->
<!-- open-source: off -->

Este es un resumen del protocolo entre los nodos y los gateways.

<!-- open-source: end -->

1. **Registro**. Solo en el primer arranque, el agente genera su propia clave Ed25519 y envía por POST el token de instalación de un solo uso,
   la clave pública, su versión, la plataforma, el sistema operativo y la arquitectura a `https://www.cloud.me/api/agent/register`, que devuelve
   el identificador del nodo. A partir de entonces, el agente se autentica con esa clave y deja de usar el token.
2. **Arranque**. Para obtener la lista de gateways y el punto de entrada alternativo, el agente consulta `https://www.cloud.me/api/agent/bootstrap` (o su copia en caché).
3. **Selección del gateway**. El agente mide la latencia y se conecta al gateway más rápido mediante `wss://<gateway>/v1/ws`. Si falla la conexión por nombre,
   prueba con las direcciones IP de los gateways (verifica los certificados mediante la fijación de la clave pública) y solo recurre al punto de entrada alternativo si ese intento también falla.
4. **Negociación inicial**. El intercambio sigue la secuencia `hello` (identificador del nodo, versión, plataforma, sistema operativo, arquitectura, canal, modelo de CPU o de placa, memoria total,
   capacidades, resultados cuya entrega aún no se ha confirmado y la actualización fallida más reciente) → valor de un solo uso → el agente lo firma
   con su clave → `welcome` y la configuración del nodo.
   A partir de la versión 1.5, el agente puede enumerar en `hello` (campo `features`) las funciones del protocolo que admite. Cuando el agente
   incluye `handshake_park`, el gateway deja en espera la negociación inicial si en ese momento no puede comunicarse con el centro.
   Envía `park` y lo repite cada 5 segundos (`max_ms` indica cuánto tiempo más puede esperar esa conexión, con un límite predeterminado
   de 20 segundos en total). Cuando el centro vuelve a responder, el gateway reanuda la negociación inicial en la misma conexión. Si la
   espera comenzó tras `hello`, envía el valor de un solo uso. Si comenzó tras la firma, envía un nuevo valor de un solo uso que el agente
   vuelve a firmar. Si el centro no vuelve a responder a tiempo, el gateway rechaza la negociación inicial como antes. Los agentes que
   no incluyen esta función en la lista y los gateways que no la reconocen siguen funcionando como antes.
5. **Tareas**. Antes de responder con `ack`, el agente comprueba cada tarea (capacidades, límites y política de destinos). Después envía `result` con la
   medición y la carga media de 1 minuto al finalizar la tarea. Si la tarea falla, el resultado incluye un `code` de error y, a partir de la versión
   1.0.1, puede incluir un `reason` más específico, como `tls_reset`, que indica que la conexión TCP se estableció y luego se reinició durante la
   negociación TLS. `code` conserva su significado. Si el receptor desconoce un `reason`, se guía por `code`. Una vez que el gateway ha guardado el resultado,
   responde con `result_ack`. Desde la versión 1.2, los resultados de Ping y DNS usan la marca de tiempo de recepción que proporciona el núcleo para cada
   respuesta, cuando está disponible, e indican en `rx_clock` qué reloj se usó (`kernel`, `user` o
   `mixed`). Así se evita que el retardo de planificación de un nodo ocupado se sume al tiempo de ida y vuelta.
   Hasta recibir esa confirmación, el agente conserva el resultado y lo reenvía tras volver a conectarse. La versión 1.3 del protocolo añade campos
   opcionales a los resultados. Los de traceroute, MTR y TCPing pueden incluir `rx_clock`. Junto a los tiempos de TCPing y de conexión HTTP se incluye `tcp_rtt_us`,
   que recoge la medición que hace el propio núcleo del tiempo de ida y vuelta al establecer la conexión TCP. En la sesión TLS de un resultado HTTP se añaden
   `verified` y `leaf_spki` (el hash SHA-256 de la clave pública del certificado de entidad final). En los resultados de DNS cifrado,
   `bootstrap_class` indica cómo respondió el resolvedor del nodo a la consulta del nombre de host del resolvedor de destino. Si falla la conexión con las direcciones
   devueltas, el resultado incluye esas direcciones (pertenecen exclusivamente al resolvedor de destino y se mantienen ocultas).
   Desde la versión 1.3.1, también se incluyen cuando todas las direcciones que el nodo podría probar pertenecen a la red del propio nodo
   (`refused_local` indica que el resolvedor tiene un servidor en la red donde se aloja el nodo y que no se emite un veredicto). En los resultados de DNS,
   `synthetic` indica que el resolvedor del nodo respondió con una dirección de un resolvedor que usa IP falsas o de un NAT64 local (198.18.0.0/15,
   64:ff9b:1::/48). Los registros se envían tal como se recibieron (los agentes de versiones anteriores daban por fallida una consulta de este tipo con `internal` y los que
   envían el indicador declaran la capacidad `dns_synthetic`). El centro solo conserva una respuesta de este tipo si coincide exactamente con la que
   él mismo dio para un nombre de un solo uso y, como antes, contabiliza todas las demás como fallos del nodo. Los agentes que omiten estos campos
   y los receptores que los desconocen funcionan como antes.
   Desde la versión 2.4.0, los tiempos que incluyen `dns_ms` pueden llevar dos campos más. `dns_wait_ms` indica cuánto había esperado el nodo a sus
   propios servidores de nombres antes de hacer la consulta que obtuvo respuesta; ese tiempo no está ni en `dns_ms` ni en `total_ms`. `dns_clock` explica
   qué es `dns_ms` cuando no es simplemente el tiempo entre la consulta y la respuesta: `answer`, la espera está descontada; `unsure`, puede contener una
   espera que no se puede distinguir; `earlier`, no hubo consulta, porque una petición anterior de la misma prueba ya tenía la dirección. En una prueba de
   DNS con el resolver del propio nodo, `dns_wait_ms` figura junto a `time_ms`, y `system_server` es la posición del servidor que respondió: un número
   a partir de 2, que se omite si fue el primero. Las direcciones de los servidores de nombres del nodo no se envían nunca.
6. **Latido**. Cada 25 segundos, el agente informa de la carga media de 1 minuto, la memoria en uso, el número de tareas en ejecución, el tamaño de los resultados pendientes de envío,
   el tiempo que lleva en ejecución, el tráfico de hoy y de este mes y el límite vigente. A partir de la versión 1.2, aproximadamente
   una vez por hora (y una vez después del arranque), un latido también incluye una medición del rendimiento del propio agente en el campo opcional `perf`.
   Esta recoge el número de CPU, el tiempo de CPU de una negociación TLS y el del análisis de un encabezado de respuesta, el retardo de planificación,
   cuánto se prolonga una espera programada de 1 ms y la carga durante la medición. El centro usa estos datos para estimar cuánto tiempo puede haber añadido el
   procesamiento del propio nodo a sus resultados. La versión 2 de esta medición (`"v": 2`) también incluye datos sobre la cola de la distribución del
   retardo de planificación, con su percentil 99 y la proporción de muestras que superan 1 ms. El centro acepta las versiones 1 y 2.
   Desde la versión 2.4.0, el primer latido de una sesión, el primero después de cada cambio y uno aproximadamente cada hora llevan en el campo opcional
   `dns` el estado de los servidores de nombres que usa el nodo, `{"v": 1, "servers": [...]}`. De cada servidor: su posición en la lista (`n`, desde 1), dónde está
   (`net`: `loopback`, `private` o `public`), su estado (`state`: `ok`, responde; `lossy`, se perdió el 5 % o más de al menos 20 consultas; `silent`, no
   responde), las consultas que recibió en la última hora (`asked`), cuántas quedaron sin respuesta (`lost`) y la mediana del
   tiempo de respuesta (`ms`, se omite si no hubo ninguna). No contiene direcciones ni los nombres consultados. Una puerta de enlace que no conoce el campo lo ignora.
7. **Actualizaciones**. La información de actualización va firmada. El agente verifica la firma antes de sustituirse por la nueva versión.
8. **Sondeos de latencia**. Una vez poco después de iniciarse y luego aproximadamente cada 6 horas, el agente abre una conexión breve mediante `wss://<gateway>/v1/rtt-probe` con cada
   gateway de su lista (incluido aquel al que está conectado). Envía `hello` (sin los identificadores de los resultados ni el informe de
   actualización), firma el valor de un solo uso del gateway y espera a que este cierre la conexión. El mensaje firmado es distinto del de la negociación
   de la sesión, de modo que cada firma solo sirve para su propio intercambio. El gateway mide y registra el tiempo de ida y vuelta. El
   agente no realiza ni comunica ninguna medición. Mientras un gateway no haya aceptado ningún sondeo, uno fallido se repite antes, la primera vez al cabo de unos 15 minutos.
9. **Cambios en la lista de gateways**. La configuración incluye la versión de la lista. Cuando esa versión cambia, el agente vuelve a obtener los datos
   de arranque y, si hace falta, pasa a un nuevo gateway en un momento elegido al azar dentro de un plazo de varias decenas de minutos.

**Tipos de prueba y capacidades.** Cada tarea indica su tipo, que puede ser `http`, `ping`, `tcping`, `dns`, `trace`, `mtr`, `ping_stream`,
`tcping_stream`, `pollution_probe` o, a partir de la versión 1.2.0, `doh` o `dot` (DNS sobre HTTPS y DNS sobre TLS, respectivamente, con
el resolvedor como destino y el nombre y el tipo de la consulta como parámetros). Tanto los parámetros como el resultado de cada tipo se definen mediante JSON Schema (por
ejemplo, `params-doh.json` y `result-doh.json`). En `hello`, el agente enumera sus capacidades, como `ipv6`, `http3`
y `raw_socket`. Desde la versión 1.2.0, declara siempre `doh` y `dot`. El centro solo envía tareas de esos tipos a los agentes que
declaran esas capacidades (una consulta DoH sobre HTTP/3 también requiere `http3`). Desde la versión 1.3.0, también se admite `doq` (DNS sobre QUIC, RFC 9250), disponible solo
en compilaciones para servidores, con los parámetros de `dot`, el formato de resultado de las pruebas de DNS cifrado y la capacidad `doq`. El centro
solo envía tareas de ese tipo a los agentes que declaran `doq`. A partir de la versión 1.3.0, el agente también ejecuta `tls`, una inspección de TLS
en un servidor (el destino es `host[:port]`). En la primera negociación ofrece las versiones de TLS de la 1.0 a la 1.3 y comunica, tal como los recibe,
los datos de la sesión, la cadena de certificados, la respuesta OCSP adjunta y las marcas de tiempo firmadas de los certificados. Después realiza una negociación
por cada una de las demás versiones de TLS y ofrece solo esa versión en cada caso. En total realiza un máximo de seis negociaciones. Con el parámetro
`starttls` (`smtp`, `imap` o `pop3`), en cada conexión el agente pide primero al servidor de correo que inicie TLS. En SMTP, el agente se identifica
como `www.cloud.me`, no envía correo, direcciones ni datos de inicio de sesión y se despide justo después de la negociación. El centro envía las tareas
`starttls` solo a nodos oficiales y las tareas `tls` solo a agentes que declaran la capacidad `tls`. La configuración enumera los tipos que acepta el nodo
(`allowed_kinds`; una lista vacía equivale a todos los tipos salvo los exclusivos de los nodos oficiales, que deben indicarse). El agente rechaza cualquier otro tipo e ignora los tipos de la lista que
desconoce.

<!-- api-check: on -->
**Comprobaciones de API.** Desde la versión 2.1.0, el agente también ejecuta `api`, una solicitud de un miembro a su propia API HTTP (el destino es la URL; el método, los encabezados, el cuerpo y
las comprobaciones son parámetros). La capacidad es `api` y las compilaciones para routers no la tienen. El propio agente evalúa las comprobaciones e informa de si se cumple cada una,
de si se envió la solicitud completa y, si se le pide, de los primeros 4 KB del texto de la respuesta. Una tarea cuya solicitud puede modificar datos lleva la marca `once`:
el agente envía esa solicitud una vez como máximo y nunca la repite tras un error, y rechaza la tarea con `stale_task` si se emitió antes de que arrancara el agente o hace más de 15 segundos.
<!-- api-check: end -->

**Clasificación de los tipos de prueba.** El centro decide qué tipos se incluyen en la configuración de cada nodo. Los tipos predeterminados se ejecutan
en todos los nodos cuyos propietarios no hayan restringido los tipos. Los nuevos tipos predeterminados llegan a esos nodos en cuanto sus agentes son compatibles con ellos. Si un
propietario ha marcado tipos en la lista, la configuración conserva exactamente esa selección. Los tipos que requieren activación expresa se ejecutan en un nodo de la comunidad solo si su propietario
los ha marcado. Los tipos exclusivos de los nodos oficiales nunca se ejecutan en nodos de la comunidad.
Actualmente, todos los tipos son predeterminados (incluidos `doq` y `tls`). <!-- api-check: off -->
Actualmente, `api` es el único tipo exclusivo de los nodos oficiales y todos los demás son predeterminados. <!-- api-check: on -->
Las tareas que deben ejecutarse en nodos oficiales, como las
que incluyen credenciales en una solicitud HTTP o en una URL de DoH, se asignan individualmente.

Antes de ejecutar cualquier tarea, el agente comprueba el destino y rechaza las direcciones privadas, las reservadas y las de su propia red local
(si un nombre también apunta a una dirección privada o reservada, el agente no prueba ese nombre en ninguna de sus direcciones. Desde la versión 1.3.1,
el agente omite las direcciones de la red local del propio nodo y prueba el nombre en las demás direcciones públicas a las que apunta). El
User-Agent de todas las solicitudes HTTP empieza por `CloudMeTest/` (incluidas las consultas DoH, que nunca siguen redirecciones). En una tarea de DNS
cifrado, el agente se conecta al resolvedor únicamente a través de la dirección que comprobó.

Para saber qué datos comunica el agente, cuáles son públicos y cuánto tiempo se conservan, consulta [Privacidad y conservación de datos](./privacy).
