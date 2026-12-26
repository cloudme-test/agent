# Herramientas y parámetros

| Herramienta | Qué mide |
|---|---|
| Sitio web (HTTP) | Una solicitud desde cada nodo. Se registran los tiempos de resolución DNS, conexión y negociación TLS, el tiempo hasta el primer byte, el tiempo total, el código de estado y las redirecciones. El total abarca solo el último salto. El tiempo de cada redirección se indica por separado |
| Comprobación de API | Una solicitud propia (método, encabezados, autenticación, cuerpo) a tu API HTTP. Indica si la respuesta supera tus comprobaciones de código de estado, tiempo, encabezados, texto y campos JSON (consulta [Comprobación de API](./api-check)) | <!-- api-check: on -->
| Ping | Tiempo de ida y vuelta y pérdida de paquetes ICMP |
| Ping continuo | Un Ping por segundo durante un periodo de 1 a 30 minutos (1 de forma predeterminada) o hasta que pulses Detener. Muestra cómo cambian la latencia y la pérdida de paquetes. Se descuentan puntos por cada minuto iniciado |
| TCPing | Tiempo que tarda en establecerse una conexión TCP con un puerto |
| TCPing continuo | Igual que Ping continuo, pero con una conexión TCP por segundo a un puerto |
| DNS | Lo que devuelve el resolvedor local de cada nodo, con un máximo de 256 registros por sección. Si una respuesta apunta a la propia red del nodo, solo se indica que está oculta |
| Traceroute | Cada salto hasta el destino |
| MTR | traceroute con mediciones de pérdida de paquetes, latencia y variación de la latencia por salto |
| CDN | A qué CDN pertenecen las direcciones observadas en cada ubicación |
| Detección de secuestro | Si se han manipulado las respuestas DNS o el contenido de la página |
| IPv6 | Si el destino se resuelve, acepta conexiones y sirve páginas completas por IPv6. La compatibilidad puede ser total, parcial o nula |
| DNS cifrado (DoH, DoT, DoQ) | Cada nodo envía consultas DNS a un resolvedor mediante DNS sobre HTTPS, DNS sobre TLS o DNS sobre QUIC. La prueba registra los tiempos de conexión, de negociación TLS, de la primera consulta y de las consultas en la conexión abierta, además del certificado y la respuesta. También comprueba si el acceso al resolvedor está bloqueado, si se intercepta la conexión o si el resolvedor filtra la respuesta (consulta [DNS cifrado](#encrypted-dns)) |
| Comparar resolvedores | Cada nodo consulta el mismo nombre en varios resolvedores. Se comparan la velocidad y la concordancia de las respuestas |
| TLS | Cada nodo comprueba la configuración TLS de un servidor. Se registran la versión, el conjunto de cifrado, ALPN y el intercambio de claves negociados, la cadena de certificados y el resultado de su validación, la respuesta OCSP adjunta, las marcas de tiempo de transparencia de certificados, HSTS y cuáles de las versiones TLS 1.0 a 1.3 acepta el servidor. También se pueden comprobar servidores de correo con STARTTLS (consulta [Comprobación TLS](#tls-check)) |

La prueba de preparación para IPv6 aún no se puede usar en monitores.

**Parámetros comunes**

- La **familia de direcciones** para Ping, Ping continuo, traceroute y MTR es IPv4, salvo que elijas IPv6 explícitamente.
- Para la **selección de nodos**, elige primero los continentes y luego los países y las regiones (Hong Kong, Macao y Taiwán figuran por separado
  en Asia y, en China continental, puedes acotar la selección por provincia e ISP). Los nodos se filtran según tu selección y luego se distribuyen
  de manera uniforme entre las ubicaciones (por lo general, país × ciudad, y en China continental, provincia × red).
- El **plazo** se calcula sumando 15 segundos al tiempo de espera máximo por nodo. Los nodos que sigan sin responder al vencer el plazo se marcan como «Tiempo de espera agotado».
- Cerrar la página deja la prueba en curso. Para cancelarla, pulsa el botón **Detener** (se usa sobre todo en Ping continuo y TCPing continuo).

Los **destinos que rechazamos** son las direcciones privadas y reservadas (indicadas como direcciones IP individuales o rangos), los dominios
que figuran en listas públicas de malware, nuestra propia infraestructura y los dominios cuyos propietarios han solicitado su exclusión de las pruebas (consulta [Administradores de sitios web](../webmasters)).

Para cada nodo que falla se indica el motivo, ya sea porque se agotó el tiempo de espera, el nodo estaba fuera de línea, el destino rechazó la solicitud, hubo un fallo de DNS, se aplicó un bloqueo por política o se alcanzó el límite del nodo.
Solo se descuentan puntos por los nodos que completan la prueba correctamente. Si se rechaza una tarea por haberse alcanzado el límite del nodo, no se envía a otro nodo (consulta
[Nodos ocupados (API)](../api/#busy-nodes)).

## DNS cifrado {#encrypted-dns}

En la herramienta de DNS cifrado, el resolvedor ocupa el lugar del sitio web como destino de la prueba. Cada nodo le envía consultas DNS mediante DNS sobre HTTPS
(DoH, RFC 8484), DNS sobre TLS (DoT, RFC 7858) o DNS sobre QUIC (DoQ, RFC 9250), según el protocolo que elijas en el selector de la parte superior de la página. Una prueba por lotes admite
varios resolvedores, uno por línea. Una prueba comparativa muestra dos resolvedores uno al lado del otro.

**El destino es el resolvedor**

- Para **DoH**, introduce la URL del resolvedor con `https://`, por ejemplo, `https://dns.example.com/dns-query`. Se admiten las plantillas de URL terminadas en
  `{?dns}` (se elimina esa parte de la plantilla) y se añade `/dns-query` si la URL carece de ruta. Se rechazan las URL con un nombre de usuario o
  una contraseña. Cualquier respuesta 3xx se devuelve como resultado, sin seguir redirecciones.
- Para **DoT y DoQ**, indica un dominio o una dirección IP con el formato `host[:port]`. El puerto predeterminado es 853 (TCP para DoT, UDP para DoQ).
  DoQ solo se ejecuta en los nodos que lo admiten: instalaciones en servidores, no en routers.
- La página ofrece resolvedores públicos conocidos y también puedes introducir uno propio. Las reglas sobre los destinos que rechazamos y
  los límites por destino se aplican al host del resolvedor.
- Si la dirección de un resolvedor parece privada, la prueba se ejecuta solo en nodos oficiales, al igual que las pruebas HTTP con credenciales.
  Esto se aplica a las URL de DoH con un identificador de cuenta o un token en la ruta, o con parámetros de consulta adicionales, y a los hosts de DoH,
  DoT o DoQ que están bajo un dominio asignado a una cuenta por el servicio de resolución, o cuya primera etiqueta parece un token (16 o más dígitos
  hexadecimales, un UUID o una secuencia de al menos 20 caracteres que combina letras y dígitos).

**Parámetros de consulta**

- En **Nombre y tipo**, indica un nombre de dominio público (una dirección IP pública para PTR) y el tipo de registro, que puede ser A (predeterminado), AAAA,
  CNAME, MX, NS, TXT, SRV, PTR, CAA, SOA, HTTPS, SVCB, DS o DNSKEY. El nombre se comprueba igual que un destino. Se excluyen de las consultas
  los nombres que rechazamos para las pruebas y los dominios cuyos propietarios han solicitado su exclusión de las pruebas (consulta
  [Administradores de sitios web](../webmasters)).
- Se envían de 1 a 5 **consultas** (2 de forma predeterminada), una tras otra en una misma conexión. La primera incluye el establecimiento de la conexión
  TCP y la negociación TLS. Las demás reutilizan la conexión abierta, lo que refleja el tiempo por consulta de un cliente que mantiene abierta su conexión.
- Los parámetros **DO y CD** activan, respectivamente, el bit DNSSEC OK (para solicitar los registros DNSSEC) y el bit Checking Disabled
  (para pedir al resolvedor que omita la validación).
- Con **NSID** se pregunta qué servidor respondió (RFC 5001), lo que permite identificar la instancia anycast. El **relleno** amplía la consulta hasta
  que su tamaño sea un múltiplo de 128 bytes (RFC 7830, RFC 8467). El sitio web activa ambas opciones. A través de la API solo se activan si
  las configuras.
- El **tiempo de espera máximo** es de 1 a 15 segundos (10 de forma predeterminada) y abarca toda la tarea, incluidas todas las consultas.
- **Solo para DoH** puedes elegir el método POST (`application/dns-message`, predeterminado), GET (`?dns=`) o JSON (la API
  `application/dns-json` que ofrecen algunos resolvedores carece de EDNS, por lo que NSID, el relleno y los errores extendidos no se aplican).
  También puedes elegir la versión de HTTP (auto, 1.1, 2 o 3). HTTP/3 solo se ejecuta en nodos compatibles instalados en servidores, ya que las instalaciones
  en enrutadores carecen de esa compatibilidad. Puedes indicar además una dirección IP de arranque a la que el nodo se conecta sin resolver el host de la URL.
- **Para DoT y DoQ** puedes indicar el nombre TLS, que se envía como SNI y se coteja con el certificado. Si el host es un dominio, se usa
  como nombre TLS de forma predeterminada. Si indicas una dirección IP sin un nombre TLS, se omite el SNI y el certificado debe ser válido para esa dirección.

**Recursión completa (sin caché)**

Con esta opción, cada nodo consulta un nombre de un solo uso dentro de nuestra zona de medición en sustitución del que introdujiste. Así, la respuesta
nunca procede de una caché. El tiempo medido corresponde a la consulta recursiva completa que realiza el resolvedor y la respuesta se puede comprobar con exactitud.
Nuestro servidor DNS autoritativo también ve de dónde proceden las consultas del resolvedor. Para cada nodo, el resultado solo muestra la red (ASN) y
la ubicación (país, región y ciudad) de ese punto de salida, sin indicar en ningún caso una dirección ni un valor de EDNS Client Subnet.
El punto de salida se oculta cuando está en la propia red del nodo (un resolvedor operado por quien aloja el nodo). La recursión completa aún no se puede usar
en monitores.

**Qué mide cada nodo**

- Los tiempos de resolución del propio nombre de host del resolvedor con el resolvedor del nodo (paso innecesario si se usa una dirección IP o una IP de arranque),
  de conexión (negociación QUIC para HTTP/3), de negociación TLS, de la primera consulta (que incluye las negociaciones iniciales y corresponde a la
  latencia de la prueba) y de cada consulta realizada al reutilizar la conexión.
- El protocolo (HTTP/1.1, HTTP/2, HTTP/3, DoT o DoQ), la versión de TLS, el conjunto de cifrado y ALPN, la cadena de certificados, el resultado de su validación
  (con el motivo en caso de fallo) y un hash de la clave pública del certificado de entidad final. Un fallo de validación de la conexión también es un
  hallazgo. Como el certificado de esa conexión podría proceder de un dispositivo de la propia red del nodo, solo se conservan el motivo del fallo,
  el hash de la clave y las fechas de validez. El sujeto, el emisor y los nombres del certificado se descartan siempre. De un certificado validado
  se conservan los nombres, salvo los nombres y las direcciones que solo existen en una red local. Los nombres solo se muestran si se sabe que el resolvedor
  usa esa clave o, a falta de esa referencia, si es la clave que registró la mayoría de los nodos de la prueba. En caso contrario, la página muestra
  «Certificado distinto (posible inspección de TLS)» o «Certificado no confirmado por otros nodos», porque un certificado de inspección en el que
  confía el nodo (de una empresa o de un antivirus) revelaría el nombre de la red del nodo.
- En DoH también se registran el código de estado HTTP, el encabezado Content-Type, el tamaño del cuerpo y si el resolvedor ofrece HTTP/3 (Alt-Svc).
- De la respuesta se registran el código de respuesta (NXDOMAIN, SERVFAIL y similares cuentan como resultados sin que se consideren fallos),
  los indicadores (AD y los demás), los registros (hasta 256), los errores extendidos de DNS (RFC 8914), el NSID y si la respuesta incluye relleno.

**Veredictos**

La página de resultados compara los nodos de la prueba y asigna un veredicto a cada uno.

| Veredicto | Significado |
|---|---|
| Coincidente (`ok`) | La respuesta se cotejó con la referencia (que en el modo de recursión completa es la respuesta exacta que esperamos) y coincide con ella |
| Posible bloqueo (`blocked`) | El resolvedor es inaccesible desde este nodo, aunque otros nodos de la prueba pudieron acceder a él. El puerto rechazó la conexión, se agotó el tiempo de espera al conectar con la dirección, se reinició la conexión tras el envío del nombre del servidor TLS (SNI) o DoH recibió un bloqueo HTTP (código 403 o 451, o una página que sustituye la respuesta DNS) |
| Posible interceptación (`intercepted`) | La sesión TLS correspondía a una entidad distinta del resolvedor. El certificado no superó la validación y su clave quedó fuera de las que se atribuyen al resolvedor, que son las observadas por nuestros nodos oficiales o las validadas en al menos dos nodos de la prueba situados fuera de la red de este nodo. Un fallo de validación por sí solo es insuficiente (algunos enrutadores tienen certificados raíz desactualizados). Los certificados caducados se excluyen siempre (el reloj de un enrutador puede estar desajustado) |
| Filtrado por el resolvedor (`filtered`) | El resolvedor retuvo o reescribió la respuesta al aplicar su propia política. Lo indican un error extendido de DNS de tipo Blocked, Censored, Filtered o Prohibited, una respuesta NXDOMAIN para un nombre que se resuelve en la referencia o una dirección de sumidero como 0.0.0.0 |
| Respuesta discrepante (`inconsistent`) | La respuesta queda fuera de la referencia y tampoco pertenece a la misma red ni a la misma CDN |

La referencia se obtiene de las respuestas de los servidores autoritativos para el nombre y de los resolvedores públicos al inicio de la prueba (consultas A y
AAAA). En el modo de recursión completa, es la respuesta exacta que esperamos. El veredicto «Coincidente» exige una comprobación. Cuando una respuesta no se
puede comprobar (otro tipo de registro, falta de referencia, respuesta vacía, SERVFAIL o REFUSED), queda sin veredicto. Si ningún nodo obtiene respuesta,
ninguno recibe el veredicto «Posible bloqueo», pues es posible que el resolvedor esté fuera de servicio para todos. El veredicto «Posible interceptación» sigue siendo posible en ese
caso, pues basta con conocer una clave que presenta el resolvedor. Cada resolvedor tiene también un resumen con el número de nodos que obtuvieron
respuesta, la mediana del tiempo de la primera consulta y la de las consultas que reutilizaron la conexión, cuántas de las respuestas que se pudieron comprobar
coincidieron con la referencia, los veredictos, si se ofreció HTTP/3 y una puntuación de estado de 0 a 100 (50 % para la disponibilidad, 30 % para la latencia
de las consultas que reutilizan la conexión y 20 % para la coincidencia con la referencia, que solo se tiene en cuenta si se pudo comprobar alguna respuesta).
La puntuación solo se muestra con fines informativos. Los nodos que obtuvieron la misma respuesta se agrupan para que puedas ver dónde difieren las respuestas.

**Puntos y monitores** — Una prueba de DNS cifrado cuesta 2 puntos por nodo. Puedes configurar monitores de DoH, DoT y DoQ con las reglas de alerta
«Nodos con fallos», «Latencia superior al umbral» (la primera consulta, incluidas las negociaciones iniciales), «Certificado próximo a caducar» (el
certificado del resolvedor) y «Cambio en las respuestas DNS».

## Comprobación TLS {#tls-check}

La comprobación TLS examina desde cada nodo cómo responde un servidor a las conexiones TLS. El destino es un dominio o una dirección IP con el formato `host[:port]`.
El puerto predeterminado es 443. Cada nodo inicia una negociación en la que ofrece de TLS 1.0 a 1.3 y luego ofrece cada una de las versiones restantes por separado
en una negociación independiente (hasta seis negociaciones en total). También envía una solicitud `HEAD /` sin seguir redirecciones para leer el encabezado
`Strict-Transport-Security`. Este paso se omite en los puertos que no usan HTTP, como el 993 o el 465, y en las pruebas con STARTTLS.

- El **nombre TLS** es opcional. Se envía como SNI y se coteja con el certificado. Si el host es un dominio, se usa como nombre TLS de forma predeterminada.
- Con **STARTTLS**, el nodo se conecta primero por SMTP, IMAP o POP3 y luego pasa a TLS (los puertos predeterminados son 587, 143 y 110, respectivamente).
  Estas pruebas se ejecutan solo en nuestros nodos oficiales. En SMTP, el nodo se identifica como `www.cloud.me` y cierra la conexión justo después de la
  negociación, sin enviar correo ni iniciar sesión. El puerto 25 no está disponible. Los nodos cuyo proveedor de alojamiento bloquea los puertos
  de correo salientes (DigitalOcean bloquea el 25, el 465 y el 587) quedan fuera de las comprobaciones a esos puertos; el
  recuento de nodos y el resultado lo indican.

Para cada nodo, el resultado muestra la versión, el conjunto de cifrado, ALPN y el grupo de intercambio de claves, si se pudo validar la cadena de certificados,
la fecha de caducidad del certificado de entidad final, el estado de OCSP y HSTS. Los detalles incluyen la cadena de certificados, la respuesta OCSP y las marcas de tiempo
de transparencia de certificados. El resumen de cada servidor indica, para cada versión, cuántos nodos detectaron que el servidor la aceptaba, cuántos detectaron que
la rechazaba y cuántos no pudieron determinarlo (en algunas redes, los dispositivos intermedios interrumpen las negociaciones con versiones antiguas e impiden saber
cómo responde el servidor). El resumen también agrupa los nodos por el certificado de entidad final que recibieron, lo que permite detectar si algún servidor de borde
sigue presentando un certificado antiguo. Al igual que en DNS cifrado, solo se muestran los nombres de un certificado si nuestros propios nodos o la mayoría de los nodos
de la prueba situados en otras redes han confirmado su clave.

**Puntos y monitores** — Una comprobación TLS cuesta 3 puntos por nodo. También se puede configurar como monitor, con el mismo coste en puntos por
ejecución. El monitor no envía ninguna solicitud para obtener la cabecera HSTS durante las ejecuciones, por lo que sus páginas de prueba no muestran
HSTS. Se pueden configurar las siguientes reglas de alerta.

- «Nodos con fallos» — Un nodo solo se considera fallido si no se completa la negociación TLS (fallo de conexión, tiempo de espera agotado o fallo de
  STARTTLS). Un error de validación de la cadena de certificados no cuenta como fallo del nodo.
- «Latencia superior al umbral» — Se mide el tiempo de negociación TLS. El gráfico de latencia del monitor también muestra ese tiempo.
- «Certificado próximo a caducar» — Se utiliza la fecha de caducidad más temprana de los certificados de hoja que recibieron los nodos.
- «Cambio en la clave pública del certificado» — Durante las 3 primeras ejecuciones, el monitor aprende las claves públicas que usa el servidor. El periodo de
  aprendizaje dura al menos 1 hora. Después, se genera una alerta si un nodo recibe una clave pública que el monitor no ha aprendido. Cuando el
  certificado pasa a usar una clave nueva, como sucede en muchas renovaciones, acepta el certificado actual en la pestaña «Resumen» del monitor.
  El aprendizaje de las claves se reinicia a partir de la siguiente ejecución. Cambiar el servidor, el puerto, el nombre TLS, STARTTLS o los nodos
  también reinicia el aprendizaje.
- «Falló la verificación del certificado» — Se activa cuando falla la validación de la cadena de certificados en nodos con una clave pública confirmada
  (nombre incorrecto, emisor desconocido o cadena no válida). Los certificados caducados corresponden a la regla «Certificado próximo a caducar».
- «Se detectó secuestro, envenenamiento o bloqueo» — Se activa si un nodo recibe una clave pública distinta de las de referencia y el certificado no
  supera la validación. Puede deberse a una inspección de TLS. Las claves públicas que reciben los nodos oficiales se toman como referencia, por lo
  que la regla nunca se activa si solo se usan nodos oficiales. Esta regla no está disponible para los monitores STARTTLS.

El intervalo mínimo entre ejecuciones es de 5 minutos para los monitores de servidores de correo que usan STARTTLS o uno de los puertos 110, 143, 465,
587, 993 y 995. La pestaña «Resumen» del monitor también enumera los certificados de hoja que recibieron los nodos e indica, para cada uno, el periodo
de validez, la primera y la última vez que se recibió y el número de nodos en los que se validó correctamente.
