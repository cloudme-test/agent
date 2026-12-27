# Privacidad y conservación de datos

Este resumen describe brevemente cómo Cloud.me Test trata los datos. La política de privacidad y las condiciones del servicio
oficiales, enlazadas en el pie de página del sitio web, prevalecen sobre este resumen.

- **Quiénes somos** — Cloud.me Test está a cargo del equipo de operaciones de Cloud.me Test, que es responsable de tus datos
  personales (el «responsable del tratamiento» según el RGPD).
- **Direcciones IP de invitados** — Para limitar la frecuencia de las solicitudes solo usamos hashes con sal. Las direcciones IP originales se conservan 7 días en el registro de abusos. Las pruebas que inicias antes de confirmar tu dirección de correo electrónico cuentan para la cuota de invitado de tu red. Por eso se guardan con tu cuenta y con ese hash, durante el mismo tiempo que la prueba.
- **Registros** — En cada alta o cambio de dirección de correo guardamos durante 90 días la hora, el dominio de la dirección (nunca la dirección completa), el país, el operador de red y lo que decidió la comprobación automática, junto con hashes con sal de la dirección IP, de su rango de red y de la dirección de correo.
  Cuando alguien se registra o cambia su dirección de correo, podemos consultar el dominio de la dirección, nunca la dirección en sí, en el servicio público de DNS de Cloudflare para saber si puede recibir correo.
- **Correos** — Por cada correo que alguien nos pide (para registrarse, confirmar una dirección o establecer una contraseña nueva) y por cada aviso sobre una cuenta guardamos durante 31 días la hora, el tipo de correo y si nos llegó devuelto, junto con hashes con sal de la dirección de correo y del rango de red desde el que se hizo la solicitud. Solo sirve para limitar cuántos correos se pueden provocar a una misma dirección, desde una misma red y en total. La dirección en sí permanece en estos registros solo hasta que se envía el correo, un día como máximo.
- **Inicio de sesión con GitHub** — Allí donde se ofrece, solo pedimos a GitHub permiso para leer tus direcciones de correo. Guardamos el ID de tu cuenta de
  GitHub, su dirección principal verificada y el momento en que se vinculó. La primera vez, un código enviado a esa dirección confirma que es tuya; hasta que lo
  introduzcas, lo que hemos leído espera 30 minutos como máximo; cada código que enviamos reinicia este plazo.
- **Inicio de sesión con Apple** — Allí donde se ofrece, solo pedimos a Apple tu nombre y tu dirección de correo. Si creas una cuenta con Apple, el nombre que compartes pasa a ser el nombre visible de la cuenta, que puedes cambiar. Guardamos el ID que nos da Apple, la dirección
  (la tuya o una oculta que Apple reenvía), si está oculta y sigue reenviando el correo, el momento en que se vinculó y el de tu último inicio de sesión con Apple, además de un token cifrado que solo sirve para retirar nuestro permiso
  en Apple cuando desvinculas Apple o eliminas tu cuenta. Si eliminas tu cuenta de Apple y no tienes otra forma de entrar, tu cuenta de este sitio se elimina a
  los 30 días, sin excepción.
- **Direcciones IP de los nodos** — Se guardan en la tabla de nodos, en el historial de cambios de ubicación del nodo y en nuestros
  registros de verificación. Estos registros conservan la dirección que presenta el nodo al comunicarse con nuestros servidores
  de verificación (consulta el plazo en la tabla de «Qué datos comunica el agente de los nodos alojados» más abajo). Solo el
  propietario del nodo y los administradores pueden ver sus direcciones. Los resultados de las pruebas nunca guardan la IP del
  nodo. Del nodo solo guardan su identificador, ubicación, ISP y carga al ejecutar la tarea.
- **Pruebas de DNS cifrado** — El resolvedor y el nombre consultado se guardan como parámetros de la prueba, igual que el nombre
  consultado en una prueba DNS, y se conservan durante el mismo plazo que la prueba. En el modo de recursión completa, nuestro
  servidor DNS autoritativo ve la dirección del resolvedor que consulta el nombre de un solo uso de cada nodo y la conserva en
  memoria durante un máximo de 48 horas. Con los resultados solo guardamos la red (ASN) y la ubicación (país, región, ciudad)
  del resolvedor. Nunca incluimos la dirección ni valores de EDNS Client Subnet. Si la dirección pertenece a la propia red del
  nodo, solo guardamos la marca «oculto». Si falla la verificación de la conexión TLS con el resolvedor (puede haber respondido
  un dispositivo de la red del nodo), de los certificados solo conservamos el período de validez y descartamos siempre el sujeto,
  el emisor y los nombres. De los certificados verificados eliminamos las direcciones y los nombres que solo existen en una red local.
<!-- api-check: on -->
- **Comprobaciones de API** — Solo tú puedes abrir sus resultados. Lo que envías y lo que responden los servidores se guarda cifrado en nuestra base de datos y durante poco tiempo (consulta la tabla de más abajo).
  Además, una copia sin cifrar de la respuesta permanece hasta 24 horas en una cola interna. Por ahora, las comprobaciones de API se ejecutan únicamente en nuestros nodos oficiales.
<!-- api-check: end -->
- **Eliminación de una cuenta** — Se borran la dirección de correo electrónico y los demás datos personales, las pruebas
  anteriores se anonimizan y los resultados se conservan hasta que vence su plazo habitual.
- **Dónde se almacenan los datos** — En nuestros servidores de varias regiones (Asia, América del Norte y, más adelante, Europa), con replicación entre regiones.
- **Edad** — Debes tener al menos 16 años para crear una cuenta. Este requisito no se aplica a las pruebas que hagas como
  invitado, sin cuenta. Podemos eliminar las cuentas creadas por menores de 16 años.
- **Cookies** — El propio sitio solo establece las cookies siguientes. La cookie de inicio de sesión `__Host-cmt_session` tiene una
  validez de hasta 30 días y deja de ser válida al cerrar sesión. La cookie `__Host-cmt_fresh` se establece junto con
  la de inicio de sesión cuando inicias sesión y se renueva cada vez que guardas un cambio o inicias una prueba. Solo guarda su hora de caducidad y la firma correspondiente a este inicio de sesión, y permite que nuestros
  servidores de otra región te reconozcan en cuanto inicias sesión y te muestren lo que acabas de cambiar. Es válida durante 60 segundos y se elimina al
  cerrar sesión.
  La cookie `__Host-cmt_oauth` se usa para iniciar sesión
  con una cuenta externa, como la de Google, y es válida durante 10 minutos. La cookie `__Host-cmt_newcomer` se usa, allí donde se ofrecen GitHub o Apple, mientras
  el primer inicio de sesión con ellos espera a que confirmes tu dirección o la creación de la cuenta (un valor aleatorio, válida durante 30 minutos, que se reinician con cada código). La cookie `__Host-cmt_pk` se usa para iniciar sesión con una llave de acceso
  cuando se ofrece (un valor aleatorio, válida durante 10 minutos). La cookie de idioma `cmt_lang` guarda el idioma que elegiste en el menú
  de idiomas del sitio o de la documentación o, mientras tienes la sesión iniciada, el idioma guardado en tu cuenta. Es válida durante
  un año, los scripts de la página pueden leerla y no se usa para ningún otro fin.
  La cookie de tema `cmt_theme` contiene el tema del sitio guardado en tu cuenta (Oscuro, Claro o
  Según el sistema) para que el sitio se abra con ese tema. Se establece cuando inicias sesión y cuando, con la
  sesión iniciada, abres el sitio o cambias de tema. Se elimina si no hay ningún tema guardado en tu cuenta o si
  eliminas tu cuenta. Cerrar sesión no elimina la cookie. Es válida durante un año y los scripts de la página pueden
  leerla. No se usa para ningún otro fin.
  La cookie de cierre de sesión `cmt_out` guarda únicamente la fecha y la hora del último cierre de sesión en este navegador, para que un
  formulario rellenado antes no vuelva a mostrarse. Se establece cuando cierras sesión, cuando eliminas tu cuenta y cuando cierras sesión en otro
  de nuestros sitios de cloud.me y a la vez en este, pero no cuando la sesión simplemente caduca. Es válida durante un año y se actualiza con el
  siguiente cierre de sesión. Solo se envía a www.cloud.me y los scripts de la página pueden leerla. No se usa para ningún otro fin.
  Otras tres son comunes a nuestros sitios de cloud.me, como Cloud.me BGP. `cm_theme` y `cm_lang` guardan el tema y el
  idioma que elegiste por última vez y cuándo los elegiste. Son válidas durante un año y los scripts de la página pueden
  leerlas. Mientras tienes la sesión iniciada, una elección más reciente también se guarda en tu cuenta. `cm_auth` solo
  indica que es posible que este navegador tenga una sesión abierta. Es válida durante un máximo de 30 días, los scripts
  de la página no pueden leerla y se elimina al cerrar sesión. Cuando inicias o cierras sesión con tu cuenta en uno de
  esos sitios, `__Host-cmt_sso` (30 minutos) o `__Host-cmt_sso_lo` (10 minutos) guarda un valor aleatorio con el que
  encontramos tu solicitud. Cloudflare y su sistema Turnstile de
  verificación humana pueden establecer cookies por motivos de seguridad, como se describe en la documentación de Cloudflare.
  Ninguna de estas cookies se usa para publicidad ni para el seguimiento entre sitios web. El sitio de documentación
  comparte el tema y el idioma con el sitio principal, y si los cambias allí, cambia esa misma elección. El tema se guarda en tu navegador
  y en la cookie `cm_theme`; el idioma, en las cookies `cmt_lang` y `cm_lang`. No establece ninguna otra cookie, y la configuración de búsqueda se guarda
  solo en tu navegador. Para abrir la
  documentación en tu idioma, nuestro servidor lee las cookies `cm_lang` y `cmt_lang` y los idiomas que solicita tu navegador (en el
  encabezado `Accept-Language`).

| Datos | Plazo de conservación |
|---|---|
| Cuentas cuya dirección de correo nadie verifica | 30 días después del registro, salvo que haya un nodo, puntos, una cuenta externa vinculada o algo similar |
| Pruebas de invitados | El plazo establecido para los invitados, con un máximo de 180 días |
| Pruebas de miembros | Según el nivel de membresía, con un máximo de 180 días |
| Lo que envías en una comprobación de API | Cifrado, hasta 24 horas después de terminar la prueba | <!-- api-check: on -->
| Lo que responden los servidores a una comprobación de API, incluido el inicio del texto si lo pides | Cifrado, 7 días | <!-- api-check: on -->
| Copias cifradas de ambas cosas en las copias de seguridad cifradas de la base de datos | Unas 5–6 semanas más | <!-- api-check: on -->
| Dominios que verificas | Hasta que los quites o elimines tu cuenta; los que haya suspendido un administrador, hasta que elimines tu cuenta | <!-- api-check: on -->
| Resultados sin procesar de los monitores | 30 días |
| Resúmenes de los monitores en intervalos de 5 minutos y 1 hora | 13 meses |
| Estado operativo de los nodos y resultados de verificación | 90 días |
| Casos de fraude e informes de revisión de nodos | 2 años después del cierre del caso (apelaciones y reincidencia) |
| Estadísticas de disponibilidad en línea e ingresos de los nodos | 40 días |
| Latencia del nodo al gateway | 30 días |
| Deducciones de puntos | 1 año |
| Registro contable de créditos de pruebas | 2 años (los saldos no se ven afectados) |
| Lotes de créditos y totales iniciales necesarios para calcular un saldo | Mientras exista la cuenta. Se anulan al eliminarla y se borran 2 años después |
| Registros de recompensas | 2 años (registros financieros, como el registro contable de créditos) |
| Vínculos de invitación | Mientras exista la cuenta y durante los 2 años posteriores a su eliminación |
| Estadísticas de demanda (un hash con sal de la IP para los invitados y el ID de la cuenta para los miembros) | 35 días |
| ID de una cuenta externa desvinculada, como la de Google (para evitar que se vuelva a vincular automáticamente) | Hasta que vuelvas a vincularla o elimines tu cuenta |
| Registros de los servidores (con ID de cuenta y direcciones de correo electrónico enmascaradas) | En rotación, normalmente unos días |
| Conexiones de asistentes de IA (nombre, tipo, permisos, hash de la clave, fechas) | Hasta 90 días después de que terminen | <!-- assistants: on -->
| Llamadas de asistentes de IA (hora, herramienta, resultado, puntos y número de la prueba; no lo que se preguntó) | 30 días | <!-- assistants: on -->
| Copias de seguridad de la base de datos | Unas 5–6 semanas |

## Qué datos comunica el agente de los nodos alojados {#hosted-nodes-what-the-agent-reports}

El agente solo comunica los datos necesarios para realizar las mediciones y programar las tareas. Los campos se definen en el [protocolo del agente](./protocol).

- **Primer registro** — El agente comunica el token de instalación de un solo uso, la clave pública que generó el propio nodo, la
  versión del agente, la plataforma (Linux, un contenedor, OpenWrt, Merlin, Android), el sistema operativo y la arquitectura de la CPU. A partir <!-- macos: off -->
  versión del agente, la plataforma (Linux, macOS, un contenedor, OpenWrt, Merlin, Android), el sistema operativo y la arquitectura de la CPU. A partir <!-- macos: on -->
  de entonces, el nodo se autentica con su propia clave y el token no vuelve a usarse.
- **Cada conexión a un gateway y cada sondeo de latencia** — El agente comunica el identificador del nodo, la versión del agente,
  la plataforma, el sistema operativo, la arquitectura, el canal de publicación, el modelo de CPU o de placa que figura en
  `/proc/cpuinfo` (las placas ARM suelen indicar el modelo de placa), la memoria total y las pruebas que puede ejecutar el nodo. <!-- macos: off -->
  `/proc/cpuinfo` (las placas ARM suelen indicar el modelo de placa; en un Mac, el nombre del chip), la memoria total y las pruebas que puede ejecutar el nodo. <!-- macos: on -->
  Al conectarse, el agente también indica los resultados cuya entrega aún no se ha confirmado y la actualización fallida más
  reciente (las versiones y el motivo). A partir de la versión 1.5, el agente también indica las huellas digitales
  (información pública) de las claves públicas de publicación que acepta para verificar la firma de una actualización,
  y los nodos instalados mediante un paquete de OpenWrt indican la versión de ese paquete.
  Un agente que se ejecuta en un contenedor también indica qué motor de contenedores lo ejecuta y si se ejecuta sin root.
- **Un latido cada 25 segundos** — El agente comunica la carga media de 1 minuto, la memoria en uso, el número de tareas en
  ejecución, el tamaño de los resultados pendientes de envío, cuánto tiempo lleva en ejecución, el tráfico consumido hoy y
  este mes y qué límite le impide en ese momento aceptar tareas. La carga y la memoria corresponden a toda la máquina. En un
  contenedor Docker, suelen corresponder al equipo anfitrión.
  Al iniciarse y luego aproximadamente cada hora, el agente (desde la versión 1.2) mide su propio rendimiento. La prueba dura
  unos cientos de milisegundos, se realiza preferiblemente cuando el agente está desocupado y la parte que mide el rendimiento
  de la CPU se ejecuta con prioridad baja (en un Mac, con prioridad normal). Los datos se envían con el siguiente latido. El agente comunica el número de CPU y
  el tiempo de CPU empleado del lado del cliente en una negociación TLS 1.3 (intercambio de claves X25519MLKEM768,
  verificación de una firma ECDSA P-256 y comprobación de una cadena de dos certificados RSA-2048). También comunica el
  tiempo de CPU empleado en analizar un encabezado de respuesta HTTP, cuánto tarda una tarea en espera en detectar la llegada
  de datos (la mediana y los percentiles 90 y 99 del retraso de planificación, y la proporción de retrasos superiores a 1 ms), en cuánto supera una pausa de 1 ms su duración prevista
  y la carga durante la prueba.
  Al iniciar cada conexión, tras cada cambio y aproximadamente cada hora, el agente (desde la versión 2.4.0) también comunica el estado de los servidores DNS que usa el nodo.
  De cada uno indica su posición en la lista, si está en la propia máquina, en una red privada o en una red pública, si responde, cuántas consultas recibió en la última hora
  y cuántas quedaron sin respuesta, y la mediana de su tiempo de respuesta. No envía las direcciones de esos servidores ni los nombres consultados.
- **Cada resultado de prueba** incluye la medición en sí y la carga media de 1 minuto al finalizar la tarea.
  Los resultados de los agentes a partir de la versión 2.4.0 también indican cuánto tiempo esperó el nodo a sus propios servidores DNS
  y, en una prueba DNS con el resolvedor del propio nodo, qué servidor de la lista respondió cuando no fue el primero. No contienen la dirección de esos servidores.
<!-- macos: on -->
- **En un Mac** con [`--real-line`](./nodes/macos#real-line) activado, si el nodo dejó de estar en línea porque no podía usar la línea propia del Mac, comunica el motivo en una
  palabra (por ejemplo, `blocked`) en su siguiente conexión, y con ello que la opción está activada. No indica ni la línea ni la VPN, y no lo guardamos.
<!-- macos: end -->
- **Lo que observan los propios gateways** — Ven la dirección IP pública del nodo cuando se conecta y en cada sondeo de latencia, y el tiempo de ida y vuelta
  hasta el nodo. Una vez poco después de iniciarse y luego aproximadamente cada 6 horas, el nodo inicia un breve sondeo de latencia firmado con cada gateway. El sondeo
  no contiene datos de medición.

El agente no comunica el nombre de host de la máquina ni las direcciones MAC de sus interfaces de red. Usa las direcciones
de la red local únicamente dentro del nodo para rechazar las pruebas dirigidas a su propia red local. Antes de almacenar o
reenviar un resultado, los servidores también eliminan los datos que revela sobre la red del propio nodo. Sustituyen la
dirección IPv4 pública del nodo y su bloque IPv6 /64 por `[node]` y quitan las direcciones del primer salto de traceroute
(el propio router del propietario) y de los saltos con direcciones no públicas. En las pruebas DNS enviadas al resolvedor
del sistema, sustituyen la dirección del resolvedor por `system`. En una prueba de recursión completa, ocultan la dirección
de salida del resolvedor si coincide con la dirección IPv4 pública del nodo o pertenece a su bloque IPv6 /64.

Al igual que cualquier servidor con el que se comunica el nodo, el destino de una prueba ve la dirección IP pública del nodo.
En una prueba de DNS cifrado, el destino es el operador del resolvedor, que también ve el nombre consultado, como sucede con
cualquier cliente DNS. El nodo nunca envía credenciales a un resolvedor. Si la dirección del resolvedor contiene un ID de
cuenta o un token (en la ruta o la cadena de consulta de una URL de DoH, o en el nombre de host de DoH o DoT), la prueba se
ejecuta únicamente en nodos oficiales.

En un Mac, cuando macOS indica que el nombre del destino de una prueba no existe, el nodo pregunta una vez más, sin cifrar, al servidor DNS de la red, y ese servidor ve entonces el nombre ([detalles](./nodes/macos#tests)). Nunca lo hace con los nombres que consultas tú. Con [`--real-line`](./nodes/macos#real-line) activado, el nodo consulta así, sin cifrar, todos los nombres, aunque en macOS esté configurado un DNS cifrado: ese servidor ve entonces los nombres de los destinos de las pruebas y de nuestros propios servidores. <!-- macos: on -->

Con `--real-line` activado, un Mac también abre dos veces una página de la dirección de nuestros gateways (`agent.cloud.me/cdn-cgi/trace`), una por su propia línea y otra por la vía habitual, para averiguar si la opción sirve de algo: después de conectarse, después de un cambio de línea y luego cada hora, nunca más de una vez por hora. Cuando ningún gateway responde, prueba una conexión cifrada a nuestro sitio (`www.cloud.me`), sin enviar ninguna solicitud, por su propia línea y, si falla, por la vía habitual, aproximadamente una vez por minuto. Con una VPN activada, nuestros servidores ven entonces también la dirección de la VPN, como en cualquier visita. La solicitud de la página indica el agente y su versión, pero no contiene ID de nodo, token ni cookies. El propio Mac compara las dos direcciones; no las guarda ni las comunica. <!-- macos: on -->

**Qué información es pública** — Quien tenga el enlace al resultado de una prueba puede ver, para cada nodo que la ejecutó,
su identificador, su país o región y su ciudad, su ISP, su ASN, su tipo de red (centro de datos, banda ancha residencial, red
móvil), las pruebas que puede ejecutar y la carga de 1 minuto al finalizar la tarea (`load1`). Si el nodo ha medido su propio
rendimiento, también puede ver cuánto tiempo puede haber añadido el procesamiento del propio nodo a cada resultado. Esta
estimación se basa en la prueba de rendimiento del nodo y en esa carga. El campo `overhead` incluye el total y sus componentes
(el tiempo de CPU de la negociación TLS, el tiempo de CPU del análisis de la respuesta y el retraso de planificación). De estos
datos se derivan dos marcas. `weak_cpu` se aplica cuando la estimación es de al menos 5 ms y representa al menos el 10 % del
tiempo principal del resultado. Para traceroute y MTR, que carecen de un tiempo principal, basta con que sea de al menos
5 ms. `high_load` se aplica cuando la carga es igual o superior al número de CPU del nodo. Si el nodo no ha medido su propio
rendimiento, la marca se aplica con una carga de 2 o más en los routers y de 8 o más en los demás nodos. La lista de nodos y
la página de distribución de nodos muestran la misma información de ubicación, ISP y estado en línea. El número de CPU no
se muestra directamente, aunque puede deducirse de `high_load` y de la estimación. Cuando el nodo está desocupado, los
componentes de la estimación corresponden a los tiempos que midió en su prueba de rendimiento (con una precisión de 0,1 ms).
Nunca se muestran los modelos de CPU y de placa, la memoria, el tráfico, los tiempos de funcionamiento ni las direcciones IP de los nodos.

| Datos del nodo | Plazo de conservación |
|---|---|
| Direcciones del nodo (IPv4 e IPv6 públicas) | Mientras exista el nodo. Se borran al eliminar el nodo o la cuenta |
| Información del dispositivo del nodo, que incluye la plataforma, el sistema operativo, la arquitectura, el modelo de CPU o de placa, la memoria total, la versión del agente, la versión del paquete, el canal de publicación, las capacidades, las claves públicas de publicación que acepta el nodo, la actualización fallida más reciente, la última prueba de su propio rendimiento (solo se conserva la más reciente y la cola entre los gateways y nuestra base de datos también retiene cada prueba durante un máximo de 24 horas) y el momento en que se realizó, así como los límites que configures | Mientras exista el nodo. Se borra al eliminar el nodo o la cuenta |
| Historial de cambios de ubicación del nodo, con la nueva dirección IP pública, la anterior y la ubicación deducida de la IP | 90 días. La entrada más reciente de cada nodo se conserva con el nodo. Al eliminar el nodo o la cuenta, se borran las direcciones del historial |
| Dirección que presentó el nodo al comunicarse con nuestros servidores de verificación, guardada en los registros de verificación | 90 días. Se borra al eliminar el nodo o la cuenta |
| Qué rango de red (IPv4 /24 o IPv6 /48, salvo en redes móviles) contó para el nivel de colaborador en cada día y para quién: un hash con sal del rango y otro que representa la cuenta, sin dirección IP ni ID de cuenta | 90 días, también después de eliminar el nodo o la cuenta, porque un rango cuenta para una sola cuenta en 90 días |
| Datos que se conservan tras eliminar un nodo, como su identificador, propietario, clave pública, ubicación, ISP y fechas y horas de creación y eliminación | Junto con el registro del nodo, para mantener los registros financieros, atender apelaciones y prevenir abusos |
| Estado registrado cada minuto, que incluye si el nodo está en línea, la carga de 1 minuto, la memoria en uso, el número de tareas en ejecución, la latencia al gateway y el tiempo que lleva en ejecución el programa del nodo desde su último inicio (para detectar bucles de reinicio tras una actualización) | 90 días |
| Los demás valores del latido (tamaño de los resultados pendientes de envío, contadores de tráfico y límite vigente) | No se guardan de forma persistente. Solo se conservan en memoria los valores más recientes, que se pierden unos 90 segundos después de que el nodo se desconecte |
| Carga en los resultados de las pruebas y, desde la versión 1.2, estimación del tiempo atribuible al procesamiento del propio nodo, calculada al guardar el resultado, junto con sus marcas | Junto con el resultado de la prueba (hasta 180 días, o 30 días para los resultados sin procesar de los monitores). Se conservan aunque se elimine el nodo |
| Latencia del nodo al gateway (el tiempo de ida y vuelta más corto de cada día) | 30 días |

## Usuarios en el Espacio Económico Europeo (RGPD) {#users-in-the-european-economic-area-gdpr}

El servicio está disponible para los usuarios en el EEE y el RGPD se aplica al tratamiento que hacemos de sus datos personales.

- La política de privacidad detalla la finalidad y la base jurídica de cada tipo de tratamiento (el cumplimiento de nuestro
  acuerdo contigo, nuestros intereses legítimos, tu consentimiento o una obligación legal), así como los plazos de conservación.
- Puedes acceder a tus datos personales, rectificarlos y suprimirlos, limitar su tratamiento u oponerte a él, obtener una copia
  de tus datos y retirar tu consentimiento en cualquier momento. Para ejercer estos derechos, escribe a privacy@cloud.me y te
  responderemos en el plazo de un mes. También puedes presentar una reclamación ante la autoridad de control de protección
  de datos que te corresponda.
- Cloudflare, Google (Google Workspace) y Resend tratan datos por cuenta nuestra conforme a sus acuerdos de tratamiento de
  datos y los transfieren fuera del EEE al amparo de las cláusulas contractuales tipo de la UE.
- De acuerdo con el artículo 27, apartado 2, del RGPD, no hemos designado un representante en la UE, ya que el tratamiento
  es ocasional, a pequeña escala y de bajo riesgo, y no abarca categorías especiales de datos. Revisaremos esta decisión si el
  número de usuarios en Europa aumenta considerablemente o cuando entre en servicio nuestro centro de datos europeo.

## Ley aplicable {#governing-law}

Las condiciones del servicio se rigen por las leyes de la Región Administrativa Especial de Hong Kong y los tribunales de
Hong Kong tienen jurisdicción, sin perjuicio de los derechos que te reconoce como consumidor la legislación del lugar donde vives.

Envía las solicitudes de acceso, rectificación o supresión de datos personales, así como cualquier otra solicitud relativa a la privacidad, a privacy@cloud.me.
