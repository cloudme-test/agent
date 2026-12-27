# Reglas y recompensas

## Qué pruebas ejecuta el nodo {#what-runs}

El nodo ejecuta pruebas de velocidad web, Ping, TCPing, DNS, DNS cifrado (DoH, DoT, DoQ), comprobación TLS, traceroute, MTR y otras similares
sobre los destinos que eligen los usuarios. En Mi cuenta puedes limitar el tráfico del nodo, su horario de funcionamiento y los tipos de prueba. **Para obtener créditos
y que tu nodo se apruebe automáticamente, permite las pruebas de HTTP, DNS y TCPing**. Si un nodo bloquea alguno de esos tipos de prueba, no obtiene créditos y solo
puede aprobarse manualmente.

Los tipos de prueba se agrupan en tres categorías.

- Los tipos **predeterminados** se ejecutan en todos los nodos cuyos responsables no hayan restringido los tipos de prueba. Tu nodo incorpora un nuevo tipo predeterminado en cuanto
  ejecuta una versión del agente que lo admite. Si has marcado una lista de tipos, tu nodo conserva exactamente esa lista y cada tipo nuevo
  queda desactivado hasta que lo marques. Marcar todos los tipos equivale a no aplicar restricciones.
- Los tipos **de activación opcional** son más exigentes (te generan más tráfico o te suponen un costo mayor) y solo se ejecutan en un nodo de la comunidad si quien lo aloja los marca.
  Por ahora no hay ninguno.
<!-- api-check: off -->
- Los tipos **reservados para nodos oficiales** nunca se ejecutan en nodos de la comunidad. Por ahora no hay ninguno. Las tareas que, por sus
  parámetros, deben ejecutarse en nuestros propios nodos, como las solicitudes que incluyen credenciales, se asignan a esos nodos caso por caso.
<!-- api-check: end -->
<!-- api-check: on -->
- Los tipos **reservados para nodos oficiales** nunca se ejecutan en nodos de la comunidad. Por ahora solo lo es la [comprobación de API](../guide/api-check). Las demás tareas que, por sus
  parámetros, deben ejecutarse en nuestros propios nodos, como las solicitudes que incluyen credenciales, se asignan a esos nodos caso por caso.
<!-- api-check: end -->

El DNS cifrado (DoH, DoT y DoQ) es un tipo de prueba predeterminado. A partir de la versión 1.2.0 del agente (DoQ, desde la 1.3.0 y solo en servidores), tu nodo ejecuta estas pruebas si no has restringido los tipos de prueba.
Para desactivarlas, desmarca DoH, DoT y DoQ en «Mis nodos», dentro de Mi cuenta (o, en la configuración local del nodo, indica los
tipos de prueba que permites en `CMT_ALLOWED_KINDS`, sin incluir `doh`, `dot` ni `doq`). Este tipo de prueba no es un requisito para obtener créditos ni para
la aprobación automática.

La comprobación TLS también es un tipo de prueba predeterminado. A partir de la versión 1.3.0 del agente, tu nodo la ejecuta si no has restringido los tipos de prueba (para desactivarla, desmárcala
o no incluyas `tls` en `CMT_ALLOWED_KINDS`). Cada tarea realiza como máximo seis negociaciones TLS con el servidor que indique el usuario. Su
variante STARTTLS, que se comunica con servidores de correo, solo se ejecuta en nuestros nodos oficiales y nunca en el tuyo.

## Incorporación y período de prueba {#trial}

- Se comprueba automáticamente el tipo de red (de centro de datos, doméstica o móvil) y si la salida a Internet pasa por una VPN o un proxy (en ese caso, las pruebas no miden la red
  local). Las salidas sospechosas pasan a revisión manual. También se comprueba que se respete el límite de un nodo por dirección IPv4 pública (salvo si la dirección IP pertenece a una red móvil, ver más abajo) (por bloque /64 en IPv6) y se verifican el reloj y las capacidades del nodo.
  En un Mac, el nodo puede [no pasar por la VPN](./macos#real-line).
- El período de prueba dura 1 hora a partir de la primera conexión del nodo. Durante ese tiempo, el nodo solo ejecuta tareas de comparación cuyos resultados no se muestran a
  los usuarios. Esos resultados se comparan con los de nodos cercanos de confianza mientras se miden la disponibilidad, la tasa de éxito y la precisión del reloj y se evalúan los resultados de
  verificación. Después, el sistema evalúa automáticamente la prueba.
  - **Prueba superada** — El nodo entra en servicio y comienza su período de observación (ver más abajo).
  - **Aún faltan resultados** — El nodo sigue recopilando resultados y se vuelve a evaluar cada pocos minutos, con un límite de 6 horas
    desde el inicio del intento en curso. Si al cabo de ese tiempo siguen faltando resultados, un administrador revisa el nodo.
  - **Hay algo que corregir** — La disponibilidad del nodo fue demasiado baja, fallaron demasiadas pruebas o su reloj está desajustado. El nodo
    repite el período de prueba (hasta 3 intentos en total) y te indicamos por correo electrónico qué debes corregir. Mantén el nodo conectado, asegúrate de que sus pruebas puedan
    completarse correctamente (con una conexión estable y sin cortafuegos ni filtros que bloqueen su tráfico saliente de HTTP, DNS, TCPing o Ping) y mantén su
    reloj sincronizado (activa NTP). El siguiente intento empieza cuando el nodo vuelve a conectarse, así que el tiempo sin conexión no consume intentos. Si
    también falla el último intento, un administrador revisa el nodo.
  - **Rechazado** — Resultados falsificados, una ubicación físicamente imposible o un segundo nodo tuyo en el mismo bloque IPv6
    /64 (instalación duplicada). El nodo queda suspendido y puedes apelar en Mi cuenta.
  - **Revisión manual** — Se aplica a cualquier caso dudoso, como cuando los resultados parecen sospechosos pero no son concluyentes, y en los casos previstos por los límites indicados más abajo.
- Durante el período de observación (actualmente, de al menos 1 hora), un nodo que haya entrado en servicio automáticamente ejecuta tareas reales y obtiene créditos con estas condiciones.
  - Recibe más tareas de verificación que los demás nodos.
  - Los créditos que obtiene durante el período de observación quedan retenidos y se abonan cuando este termina. Para que termine, debe haber transcurrido ese tiempo y haberse comprobado un número suficiente
    de tareas de verificación (actualmente, 30), lo que suele llevar unas 8 horas en total. Si nuestro sistema de verificación deja de estar disponible temporalmente, los créditos siguen retenidos hasta que vuelva a estar
    disponible y haya verificado el nodo. Hasta entonces, el nodo no se selecciona para pruebas que especifiquen una provincia, un ISP o un
    nodo concreto.
  - Solo ejecuta tareas de HTTP, DNS, TCPing y Ping, y no se utiliza para verificar otros nodos. Las pruebas de HTTP, DNS y TCPing deben
    seguir permitidas hasta que termine el período, porque la verificación las utiliza; puedes pausar el nodo en cualquier momento.
- Si durante el período de observación se detectan resultados falsificados, el nodo queda suspendido y pierde los créditos retenidos (se devuelven si la apelación se resuelve
  a tu favor). Si se detecta una ubicación físicamente imposible (algo que también puede deberse a un error en una base de datos de geolocalización de direcciones IP),
  el nodo queda suspendido y sus créditos siguen retenidos hasta que se resuelva una apelación o un administrador tome una decisión.

## Límites de nodos nuevos {#limits}

- Para calcular el límite de nodos nuevos por cuenta, se cuentan los nodos en período de prueba, los que esperan revisión sin haber entrado nunca en servicio y los que están en período de observación, además de
  los tokens de instalación sin usar. El límite es de 10 a la vez y sube a 20 una vez que uno de tus nodos ha completado su período de observación (o ha recibido la
  aprobación de un administrador) y tu cuenta no tiene ningún caso de fraude. Si se rechaza uno de tus nodos por
  resultados falsificados o por una ubicación imposible, si uno de tus nodos no supera su período de observación o si se abre un caso de fraude contra tu cuenta, el límite es de 1
  durante los 30 días siguientes. En ese plazo, un nodo nuevo que supere el período de prueba pasa igualmente a revisión manual.
- Cuando muchos nodos de un mismo lugar entran en servicio automáticamente, los siguientes pasan a revisión manual. Actualmente, esto ocurre una vez que lo han hecho 2 nodos de un mismo bloque
  IPv4 /24 (/48 para nodos que solo usan IPv6) en un plazo de 7 días, o 10 nodos de una misma red de centro de datos (ASN) en un día.

Las cifras de esta sección y de la anterior son las vigentes y pueden cambiar.

## Nodos en teléfonos Android {#android-phone-nodes}

Un teléfono Android con root puede servir de nodo (consulta cómo [instalar un nodo](./install)) y aportar
mediciones de redes móviles. A estos nodos se les aplican además las siguientes reglas.

- **El factor depende de la red de la dirección IP, como en los demás nodos**. El tipo de nodo (centro de
  datos, banda ancha residencial o red móvil) se determina únicamente por la categoría de la red (ASN) a la
  que pertenece la dirección IP desde la que se conecta el teléfono. Se aplica un factor de 1× a los nodos
  de centro de datos, de 1,5× a los de banda ancha residencial y de 2× a los de red móvil. El filtro
  «Red móvil» utiliza el mismo tipo. La red que indica el teléfono (datos móviles o Wi-Fi) y el uso de un
  emulador no influyen en el cálculo de los créditos ni en la selección de nodos. La red indicada se muestra
  como nota en «Mis nodos», dentro de Mi cuenta. Si el teléfono pasa a otra red (por ejemplo, de banda
  ancha residencial a datos móviles), el tipo se determina según la nueva dirección IP.
- El nombre del nodo de un teléfono indica su ubicación y el tipo «Teléfono», sin incluir el operador. Si
  cambia de red o de operador, el nodo conserva su nombre y su número. El operador actual se muestra por
  separado en la información del nodo.
- De forma predeterminada, el módulo solo ejecuta el nodo con datos móviles y lo detiene cuando el teléfono
  se conecta a Wi-Fi. Si configuras `ONLY_CELLULAR=0` en el archivo `module.conf` del módulo, el nodo
  funciona en cualquier red.
- Si una dirección **IPv4 pública** pertenece a una red móvil (los operadores usan una misma dirección para
  la salida a Internet de muchos dispositivos), los nodos de distintos propietarios pueden compartirla, ya
  sean de teléfonos o de otras plataformas. En redes de banda ancha residencial, de centro de datos o sin
  clasificar se aplica el límite de un nodo por dirección IPv4. Los nodos de un mismo propietario no pueden
  compartir una dirección en ninguna red. Los créditos se siguen repartiendo por bloque IPv4 /24, como para
  el resto de los nodos.
- Si el teléfono usa una red de centro de datos (un ASN de esa categoría), el sistema da automáticamente por
  fallido el período de prueba (`platform_mismatch`). Si pasa a una red así después de entrar en servicio,
  también a través de una VPN, el nodo pasa a revisión. Los nodos de la comunidad no pueden ejecutarse en
  Android para x86_64 (amd64), que se usa en emuladores.
- Aparte de ese caso, después de entrar en servicio, un nodo de teléfono solo pasa a revisión por un traslado si la nueva
  dirección IP corresponde a otra ubicación según las reglas de tarificación (otra provincia en China
  continental o, en los demás lugares, otra división administrativa de primer nivel u otra ciudad, según
  cómo se tarifiquen allí los nodos) o a otro país. Si solo cambia de operador, de red (ASN) o de ciudad
  dentro de la misma ubicación, el sistema no lo considera un traslado. El operador y los datos de red del
  nodo se actualizan según la red a la que se conecta, y se mantiene la ubicación que se muestra.
- El límite de tráfico predeterminado es de 2 GB al mes. Puedes cambiarlo en «Mis nodos» hasta un máximo de
  30 GB. De forma predeterminada, no hay límite diario.

## Verificación {#verification}

El sistema envía tareas de verificación de vez en cuando, con mayor frecuencia durante el período de prueba y el de observación. Los nodos no pueden distinguirlas
de las tareas normales. Después del período de prueba, una parte de las tareas reales también se ejecuta en nodos cercanos de confianza para comparar los resultados.
Solo se aplican sanciones automáticas cuando hay pruebas claras (por ejemplo, contenido HTTPS modificado). Los demás casos pasan a revisión manual. Si la
puntuación de fiabilidad de un nodo baja demasiado, el nodo queda en pausa y repite el período de prueba tras recuperarse.

## Tus obligaciones al alojar un nodo {#your-duties-as-a-host}

Al alojar un nodo, aceptas los términos del servicio del sitio web, que establecen las obligaciones resumidas aquí.

- Las tareas que recibe tu nodo y sus datos de prueba (los destinos y parámetros de las tareas, el contenido de las solicitudes y las mediciones) solo pueden usarse para
  ejecutar esas tareas. **No los divulgues** (publicándolos, pasándoselos a otras personas o guardando copias y compartiéndolas) y **no
  los manipules** (cambiando cómo mide el nodo, falsificando los resultados o alterándolos).
- Si incumples estas obligaciones, pierdes la autorización para alojar nodos (se desactivan tus nodos o se suspende tu cuenta). Si nuestras
  comprobaciones confirman que hubo fraude, también se retiran los créditos correspondientes (todos los obtenidos desde 30 días antes de que se
  abriera el caso). Consulta los términos del servicio.

## Recompensas {#rewards}

Las tareas completadas generan créditos para pruebas, que puedes usar cuando agotes tu cuota. Los colaboradores que cumplan los requisitos obtienen el plan «Colaborador de
nodos» (consulta las [reglas de uso](../guide/limits)). Los créditos se registran cada hora como pendientes y se abonan automáticamente
al cabo de 48 horas si se supera la verificación durante ese plazo (los créditos que un nodo nuevo gana durante su período de observación se abonan cuando este
termina). Caducan 180 días después del abono, empezando por los más antiguos. El cálculo y los valores
actuales están en [Cómo se calculan](#rates). Las pruebas que inicies tú y aquellas en las que se elija tu propio nodo por su nombre no generan créditos.

### Cómo se calculan {#rates}

- Por cada tarea completada: puntos × escasez × factor del tipo de nodo × fiabilidad ÷ 100.
- Por cada hora en línea, además, una cantidad base: cantidad base × escasez × factor del tipo de nodo.

| Concepto | Valor actual |
|---|---|
| Puntos | lo que la prueba cuesta por nodo a quien la inicia (consulta las [reglas de uso](../guide/limits)) |
| Escasez | de 0,5 a 5; se calcula cada hora según la oferta y la demanda y es mayor donde faltan nodos. Los valores de cada lugar están en el [mapa de nodos](https://www.cloud.me/es/nodes#gaps) |
| Centro de datos | 1 |
| Banda ancha residencial | 1,5 |
| Red móvil | 2 |
| Un nodo con IPv6 | suma 0,1 al factor de su tipo |
| Cantidad base por hora en línea | 0,5 |
| Horas con una fiabilidad inferior a 60 | no generan créditos |
| Más de 2 nodos en un mismo bloque IPv4 /24 o IPv6 /48 | se reparten lo que obtendrían 2 nodos |

Estos valores pueden cambiar.

## Privacidad {#privacy}

La dirección IP de tu nodo solo es visible para ti y para los administradores: aparece en «Mis nodos», dentro de Mi cuenta, y en la API con una clave tuya que tenga el permiso
«Gestionar nodos». Nadie más la ve, ni en el sitio web, ni en la API, ni en los enlaces para compartir.

Si tu nodo solo admite algunos tipos de prueba, la lista pública de nodos (en el sitio web y a través de la API, siempre sin direcciones IP) muestra los que marcaste en Mi cuenta. Durante el período de observación, solo se muestran HTTP, DNS, TCPing y Ping.

Tu nodo no prueba direcciones de tu LAN. En traceroute y MTR, los saltos de tu lado de la red se marcan como ocultos. Si
una consulta DNS a través del resolvedor del propio nodo obtiene una respuesta que apunta a tu red (una dirección privada, una dirección de bucle invertido,
0.0.0.0 u otra dirección de tu red, o un nombre local como .lan o .local), se omite la respuesta y solo se indica
que está oculta.
Hay dos casos en los que se sigue mostrando información. Si un nombre interno tiene un sufijo público (como db.example.com), se siguen devolviendo sus registros TXT
y se puede saber si existe en la red interna. Si tu router responde por sí mismo a todas las consultas dirigidas al puerto 53, en realidad es tu router quien responde a las consultas al resolvedor que
haya elegido el usuario. Esas respuestas no se comprueban.

Como cualquier servidor con el que se comunica tu nodo, el destino de una prueba ve la dirección IP pública del nodo. En una prueba de DNS cifrado,
el destino es el operador del resolvedor, que también ve el nombre consultado, como ocurre con cualquier cliente DNS. En el trayecto por la red solo es visible el
nombre del servidor (SNI). Tu nodo nunca envía credenciales a un resolvedor (las pruebas con direcciones de resolvedores de uso privado, que incluyen un
identificador de cuenta o un token en la URL de DoH o en el nombre de host, solo se ejecutan en nodos oficiales). Sus solicitudes DoH llevan
`CloudMeTest/` en el encabezado User-Agent. En las pruebas de recursión completa, solo se muestran la red y la ubicación de origen de las consultas del resolvedor.
Si las consultas salen de tu propia red (porque tú operas el resolvedor), se oculta por completo su procedencia. Si la conexión TLS con un resolvedor no supera
la verificación (por ejemplo, porque respondió un proxy TLS de tu red), el resultado solo muestra el motivo del fallo, el hash de la clave y el
período de validez del certificado. Nunca muestra el sujeto, el emisor ni los nombres del certificado.
