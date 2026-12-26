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
  sospechosos pasan a revisión manual (consulta las [reglas para nodos](./rules#trial)). No alojes un nodo en un Mac que esté siempre conectado a una VPN.
- El nodo no usa el proxy configurado en Ajustes del Sistema.
- En las pruebas de DNS, «Resolvedor del nodo» es el servidor DNS predeterminado del Mac, que se lee de nuevo en cada prueba. Si una VPN o una app de proxy
  define ese servidor, la prueba muestra las respuestas de esa app.
- Algunas apps de proxy responden a las consultas DNS con direcciones ficticias (fake IP, 198.18.0.0/15). El nodo lo señala en los resultados y no
  descarga actualizaciones desde esas direcciones: excluye `www.cloud.me` en la app.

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
