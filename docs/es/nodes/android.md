# Nodos Android

Cómo instalar, comprobar y desinstalar el módulo: [Instalar un nodo](./install#android).

## Archivos y configuración {#settings}

El nodo se ejecuta como root y guarda todos sus archivos en `/data/adb/cloudme-test`, un directorio accesible solo para root. Así se conserva
la identidad del nodo al actualizar el módulo.

- `module.conf` contiene la configuración del módulo. Con `ONLY_CELLULAR=1` (valor predeterminado), el nodo funciona solo con datos móviles,
  se detiene al conectarse a Wi-Fi y se vuelve a iniciar con datos móviles. Mantén ese valor si ya hay otro nodo en funcionamiento en casa
  (un router, un ordenador u otro teléfono). Con `ONLY_CELLULAR=0`, el teléfono compartiría la dirección IPv4 de ese nodo en la red Wi-Fi de casa.
  Si dos nodos comparten una dirección IPv4, pasan a revisión manual. `WAKELOCK=charging` (valor predeterminado) mantiene el teléfono
  activo mientras se carga. `always` lo mantiene activo todo el tiempo (consume más batería). `off` no lo mantiene activo y el nodo queda
  sin conexión cuando se apaga la pantalla. Cuando cambies la configuración, ejecuta `su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh restart'`.
- `agent.conf` e `identity.json` contienen la configuración y la identidad del nodo. `run/` contiene su estado y sus registros (`agent.log`,
  `supervisor.log`). `bin/` contiene los programas descargados por las actualizaciones automáticas.

Al actualizar el módulo, se conserva `/data/adb/cloudme-test/module.conf`
tal como está, con los cambios que hayas hecho. El archivo se copia ahí solo
la primera vez que se instala el módulo. Los ajustes y las notas de la nueva
versión están en la copia del archivo que incluye el propio módulo,
`/data/adb/modules/cloudme-test/module.conf`.

## Batería {#battery}

Cuando funciona con batería y tiene la pantalla apagada, el teléfono entra en suspensión como siempre. A partir de la versión v2.0.0, el nodo lo despierta
un instante cada 25 segundos aproximadamente para mantener la conexión, y también para realizar sus pruebas, por lo que sigue en línea.
Las versiones anteriores pasaban desconectadas la mayor parte de ese tiempo. Esto consume algo de batería. Con `WAKELOCK=off`, el nodo
no despierta el teléfono y se desconecta cada vez que este entra en suspensión. Con `WAKELOCK=always`, el teléfono no entra en
suspensión en ningún momento, lo que aumenta notablemente el consumo de batería.

## Estado {#status}

Para consultar el estado, toca el botón «Acción» del módulo en Magisk o ejecuta
`su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'`.
La línea `network:` de la salida termina con `private_dns=`, que solo informa
de si el teléfono está usando DNS privado en esa red en ese momento (`off`,
`opportunistic`, `hostname`). Con el modo «Automático» seleccionado, muestra
`off` mientras los servidores DNS de la red no admitan DNS sobre TLS.

## Tráfico {#traffic}

De forma predeterminada, un nodo Android usa hasta **2 GB** de tráfico al mes. Puedes cambiar el límite en «Mis nodos», dentro de Mi cuenta,
hasta 30 GB. De forma predeterminada, no hay límite diario.

## DNS {#dns}

El nodo resuelve nombres con los servidores DNS de la red actual (la del operador) y no usa el «DNS privado» del teléfono. Esto se aplica en
cualquier modo, incluido «Nombre de host del proveedor de DNS privado». Tanto las consultas DNS del propio nodo como las pruebas de DNS con
«Resolvedor del nodo» usan los servidores DNS de la red sin recurrir al servidor DNS privado. El nodo solo usa los servidores para los que la
red tiene una ruta (en una red móvil que solo admite IPv4, el nodo sigue resolviendo nombres aunque el operador indique primero servidores IPv6).
Si no puede acceder a un servidor, el nodo consulta al siguiente y, en sus propias consultas DNS, también lo hace si un servidor no responde.
Si la red no proporciona servidores DNS o ninguno de ellos responde, el nodo usa resolvedores públicos (223.5.5.5, 1.1.1.1) solo para sus
propias conexiones con el servidor central. Las mediciones no usan esos resolvedores como alternativa.

## Módulos anteriores a la v2.0.0 {#channel}

El nodo de Android está en el canal estable desde la versión v2.0.0. Antes estaba en el canal beta y el módulo escribía `CMT_CHANNEL=beta` en `agent.conf`, con `# CMT_CHANNEL_SET_BY=installer` en la línea inmediatamente anterior. El módulo v2.0.0 y los posteriores eliminan esas dos líneas. Si instalaste uno anterior, vuelve a descargar el módulo e instálalo encima del antiguo. El teléfono seguirá siendo el mismo nodo. Si configuras el canal manualmente en `agent.conf`, se conserva tu elección.

## Problemas conocidos {#known-issues}

- Si fallan todos los servidores DNS del operador, las consultas DNS del propio nodo usan resolvedores públicos durante 2 minutos. Si la red
  bloquea esos resolvedores, el nodo puede tardar hasta 2 minutos más en volver a conectarse, y aún más mientras el teléfono está en reposo.
- Una actualización del sistema Android puede eliminar el acceso root. En ese caso, el nodo permanece sin conexión hasta que el teléfono vuelva a tener root; después se inicia por sí solo. Si para ello se borraron los datos del teléfono, también se perdió la identidad del nodo: elimina primero el nodo anterior en «Mis nodos», dentro de Mi cuenta, y después vuelve a instalar el nodo con un token nuevo.
