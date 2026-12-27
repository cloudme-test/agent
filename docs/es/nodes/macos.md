# Nodos macOS

Cómo instalar, comprobar y desinstalar el nodo: [Instalar un nodo](./install#macos).

## Qué necesitas {#requirements}

- macOS 13 o posterior, en un Mac con chip de Apple o procesador Intel. El instalador elige el programa adecuado. Hemos probado el nodo
  en macOS 13, 15 y 27 con chip de Apple, pero todavía no en un Mac real con Intel: si algo no funciona, escribe a support@cloud.me.
- La contraseña de un administrador del Mac, tanto para instalar como para desinstalar.
- Un Mac que esté siempre encendido y no entre en reposo, como un Mac mini: [un Mac en reposo no gana nada](#sleep).

## Qué hace el instalador {#installer}

`sudo` pide la contraseña del administrador porque el instalador añade al sistema un servicio en segundo plano. Solo el instalador se ejecuta con
permisos de administrador; el nodo, nunca. El instalador crea:

- la cuenta y el grupo `_cloudmetest`, ocultos y sin inicio de sesión: el nodo se ejecuta con esta cuenta;
- el servicio `me.cloud.test-agent` (`/Library/LaunchDaemons/me.cloud.test-agent.plist`), que inicia el nodo al arrancar el Mac y cada vez que
  se detiene;
- `/Library/cloudme-test/`: el programa (`bin/`), su configuración (`etc/`) y su estado actual (`run/`);
- `/private/var/db/cloudme-test/`: la identidad del nodo, los contadores de tráfico y las versiones que descarga para actualizarse. Ninguna otra
  cuenta puede leerlo;
- `/private/var/log/cloudme-test/`: el registro.

El nodo no tiene ventana ni icono en la barra de menús, y el instalador no cambia ningún ajuste del Mac. macOS muestra el servicio como
`cloudme-test-agent` entre los ítems de inicio (Ajustes del Sistema > General). Mientras su interruptor esté desactivado ahí, el nodo no se ejecuta.

Al [desinstalarlo](./install#macos-uninstall) se elimina todo lo anterior. Hazlo en Terminal, en el propio Mac: por SSH, macOS no deja que el script elimine la
cuenta `_cloudmetest`, salvo que esté activada la opción «Permitir el acceso total al disco a los usuarios remotos» en Ajustes del Sistema > General >
Compartir > Sesión remota. En ese caso, el script elimina todo lo demás e indica qué queda. Siempre queda una
carpeta vacía que el propio macOS creó para los archivos temporales de la cuenta.

Si eliminas a mano la cuenta `_cloudmetest` y macOS asigna su número a otra cuenta, el instalador pide un token nuevo y el Mac pasa a ser un nodo nuevo:
esa otra cuenta podría haber leído la clave del nodo anterior.

## Todavía sin notarizar por Apple {#notarization}

Esta primera versión para macOS no está notarizada, es decir, Apple no la ha comprobado.

- **Con el comando de instalación** no notarás nada. macOS exige la notarización a los archivos que llevan una marca de descarga: los navegadores
  la ponen y `curl` no. El instalador compara el tamaño y el SHA-256 del programa con los publicados, y el nodo solo instala actualizaciones que
  lleven nuestra firma de publicación.
- **Si descargas el programa con un navegador** y lo abres, macOS se niega a ejecutarlo e indica que no puede comprobar si contiene software
  malicioso. Usa el comando de instalación. No hace falta cambiar los ajustes de seguridad del Mac.

Por el mismo motivo, algunas versiones de macOS indican junto al elemento, en los ítems de inicio, que el desarrollador no está identificado.

## Reposo {#sleep}

Mientras el Mac está en reposo, el nodo no está en línea: no ejecuta pruebas ni gana créditos, ni por tareas ni por horas en línea. Si el Mac está
configurado para entrar en reposo automáticamente, el instalador te avisa, pero no cambia el ajuste. Los breves momentos en que un Mac en reposo
se activa por sí solo no bastan para un nodo estable:

- **Mac de sobremesa**: en Ajustes del Sistema > Energía («Ahorro de energía» en macOS 13), activa «Impedir que el Mac entre en reposo automáticamente
  cuando se apaga la pantalla».
- **MacBook conectado al adaptador de corriente**: en Ajustes del Sistema > Batería > Opciones, activa «Impedir que el Mac entre en reposo automáticamente
  si está conectado a un adaptador de corriente cuando se apaga la pantalla». Con la tapa cerrada, un MacBook normalmente entra en reposo de todos modos.

Cuando el Mac se reactiva, el nodo vuelve a conectarse por sí solo. Una prueba que estuviera en curso cuando el Mac entró en reposo se cancela y no se
comunica nada de lo que midió.
La pantalla puede apagarse sin que afecte al nodo.

Si FileVault está activado, tras un reinicio el disco permanece bloqueado hasta que alguien inicia sesión. El nodo solo vuelve a funcionar después.

## VPN y apps de proxy {#vpn}

- El nodo mide a través de la conexión que usa el Mac. Si todo el Mac pasa por una VPN, la dirección IP, la ubicación y el proveedor del nodo son los de la
  VPN, y los resultados no dicen nada de tu propia línea. Cuando un nodo se incorpora, comprobamos si su salida es una VPN o un proxy, y los casos
  sospechosos pasan a revisión manual (consulta las [reglas para nodos](./rules#trial)). En un Mac que esté siempre conectado a una VPN, haz que el nodo
  [no pase por ella](#real-line) o no alojes ningún nodo.
- El nodo no usa el proxy configurado en Ajustes del Sistema.
- En las pruebas de DNS, «Resolvedor del nodo» es el servidor DNS predeterminado del Mac, que se lee de nuevo en cada prueba. Si una VPN o una app de proxy
  define ese servidor, la prueba muestra las respuestas de esa app.
- Algunas apps de proxy responden a las consultas DNS con direcciones ficticias (fake IP, 198.18.0.0/15). El nodo lo señala en los resultados y no
  descarga actualizaciones desde esas direcciones: excluye `www.cloud.me` en la app.

### La línea propia del Mac, también con una VPN activada {#real-line}

Si lo instalas [con `--real-line`](./install#macos-real-line), el nodo envía todo por la línea propia del Mac (Ethernet o wifi) y nunca por la VPN. Nuestros
servidores ven entonces tu dirección IP pública real, y los resultados son los de tu propia línea. Las demás apps siguen usando la VPN.

| VPN | ¿Puede evitarla el nodo? | Qué hace el nodo |
|---|---|---|
| sing-box, mihomo (modo TUN) | Sí | Usa la línea propia del Mac |
| OpenVPN, wg-quick, con todo el tráfico por la VPN | No | No está en línea mientras la VPN está activada; después se conecta solo |
| Una app de VPN con el kill switch activado | No | No está en línea mientras la VPN está activada; vuelve en torno a un minuto después |
| Una VPN en el router | Sin efecto | Funciona, pero con la salida de la VPN |

Hemos probado estos cuatro programas con IPv4 en macOS 13, 15 y 27. No hemos probado otras apps de VPN, las VPN que solo llevan algunas redes, IPv6 ni un Mac administrado por una organización.

- **No la uses con la VPN de tu empresa o centro de estudios.** En un Mac administrado por una organización, el instalador rechaza la opción. No puede
  reconocer todas esas VPN: tú debes saber si la tuya lo es. Si macOS no responde con claridad si una organización administra el Mac, el nodo sigue sin
  estar en línea y vuelve a preguntar.
- `status` ([cómo ejecutarlo](./install#macos-check)) muestra `"real_line"`: el nombre de la línea, por ejemplo `"en0"`, o `"unavailable: …"` con el motivo. En ese
  caso el nodo no está en línea y `"phase"` es `"no_real_line"`. El nodo no puede distinguir un kill switch de un
  cortafuegos o de un proveedor que bloquea nuestros servidores, y lo intenta de nuevo al menos una vez por minuto. En su siguiente
  conexión indica el motivo a nuestros servidores en una palabra, que no guardan.
- En un Mac con dos conexiones, por ejemplo Ethernet y wifi, el nodo usa la primera que llegue a internet según el orden de macOS (Ajustes del Sistema > Red >
  «Establecer orden de servicio») y pasa a la siguiente cuando esa desaparece. Para permitir solo una, indícala en `agent.conf`, por ejemplo
  `CMT_REAL_LINE=en1`, y [reinicia el nodo](#settings).
- Para el DNS, el nodo consulta entonces solo al servidor que macOS indica para esa línea (el que da el router o el que se ha introducido a mano para esa conexión),
  sin importar lo que una VPN o una app de proxy haya definido en el Mac. Si ese servidor es un programa del propio Mac (127.0.0.1), la línea se considera no disponible. Estas
  consultas no van cifradas, aunque en macOS esté configurado DNS over HTTPS o DNS over TLS: ese servidor ve qué nombres consulta el nodo, que son los de los
  destinos de las pruebas y los de nuestros propios servidores, nunca los que consultas tú. Las pruebas de DNS cifrado siguen cifradas, y tus demás apps conservan tu DNS cifrado.
- Como máximo una vez por hora, el nodo compara, en una página de la dirección de nuestros gateways, la salida de la línea propia del Mac con la habitual. Con una VPN
  activada, nuestros servidores ven entonces también la dirección de la VPN, como en cualquier visita; el Mac no guarda ni comunica ninguna de las dos. Si coinciden,
  `status` y el registro muestran `No other exit found (the VPN may be in the router)` (no se ha encontrado otra salida; la VPN puede estar en el router).

## Qué ve el nodo y qué no prueba nunca {#privacy}

- El nodo se ejecuta con una cuenta propia y sin permisos de administrador. No lee tus archivos ni observa tus otras apps o lo que haces en Internet.
  Tampoco lee el número de serie, el nombre del ordenador, el nombre de usuario, el nombre de la red Wi-Fi ni la dirección de hardware.
  Lo que comunica sobre el Mac figura en [Qué datos comunica el agente](../privacy#hosted-nodes-what-the-agent-reports).
- Nunca prueba la red de tu casa: si el destino tiene una dirección de las redes del propio Mac, se rechaza en el Mac. Si el nodo no puede determinar cuáles son
  esas redes, rechaza todos los destinos. Las direcciones y rutas que lee para ello no salen del Mac.
- Solo establece conexiones salientes y no escucha en ningún puerto.

## Pruebas {#tests}

Un Mac ejecuta pruebas de velocidad web, Ping, TCPing, DNS, DNS cifrado (DoH, DoT, DoQ), comprobación TLS, traceroute y MTR. Para IPv6, el Mac necesita una
conexión IPv6. Como en cualquier nodo, en «Mis nodos» eliges qué pruebas puede ejecutar.

- En las pruebas de velocidad web, un Mac muestra el tiempo de DNS que ha tardado su propio sistema. Si el nombre se resolvió poco antes, ese tiempo es casi 0,
  porque macOS lo recuerda. Las pruebas de DNS consultan directamente al servidor y no se ven afectadas.
- Cuando macOS indica que el nombre del destino de una prueba no existe, el nodo pregunta una vez más, sin cifrar, al servidor DNS de la red para averiguar el
  motivo. No lo hace si en macOS está configurado DNS over HTTPS o DNS over TLS, pero no puede reconocer el Relay privado de iCloud. Esto solo afecta a los
  nombres de los destinos de las pruebas, nunca a los nombres que consultas tú.
- macOS limita cuántos mensajes ICMPv6 recibe por segundo, y el límite varía de un Mac a otro. Cuando un nodo ejecuta muchos traceroutes por IPv6 en el mismo momento,
  pueden perderse algunas respuestas, y un salto puede mostrar entonces una pérdida que no está en la ruta. En nuestra prueba con rutas de 15 saltos, 8 traceroutes a la
  vez no perdieron nada. En IPv4 no hemos visto esa pérdida.

## Configuración y registro {#settings}

- Lo mejor es definir los límites en «Mis nodos», en Mi cuenta. La configuración en el propio Mac está en `/Library/cloudme-test/etc/agent.conf`. Después de
  cambiarla, reinicia el nodo:

  ```sh
  sudo launchctl kickstart -k system/me.cloud.test-agent
  ```

- El registro es `/private/var/log/cloudme-test/agent.log`, y el propio nodo limita su tamaño. Para ver las últimas líneas:

  ```sh
  tail -n 50 /private/var/log/cloudme-test/agent.log
  ```
