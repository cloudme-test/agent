# Instalar un nodo

Regístrate en [www.cloud.me](https://www.cloud.me/), verifica tu correo electrónico, abre «Aportar un nodo» en el área de miembros,
lee y acepta las [reglas de los nodos](./rules) y obtén un **token de instalación de un solo uso**. El token es válido durante 24 horas
y solo se puede usar una vez. Los scripts de instalación (Linux, OpenWrt, Merlin) lo eliminan de la configuración tras la primera
conexión del nodo. Si el script deja de esperar antes de que el nodo se conecte, te indica dónde sigue guardado el token y cómo eliminarlo.
Si introduces el token directamente en la configuración (paquetes deb / rpm o página de LuCI), permanece guardado hasta que lo elimines.
En las secciones siguientes se indica dónde se guarda y cómo eliminarlo.

## Linux (systemd) {#linux-systemd}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

Necesitas acceso como root y un sistema con systemd. El agente se ejecuta con su propio usuario `cloudme-test`, con `CAP_NET_RAW` como
único privilegio, y se actualiza automáticamente mediante paquetes firmados. Para desinstalarlo, ejecuta el siguiente comando.

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

Los archivos se guardan en las mismas ubicaciones con el script y con los paquetes.

- `/etc/cloudme-test/` contiene la configuración. Su propietario es root, su grupo es `cloudme-test` y su modo es 0750. `agent.conf`
  y `extra-ca.pem` (si usas `--extra-ca`) pertenecen a root. El agente tiene acceso de solo lectura a ambos archivos.
- En `/var/lib/cloudme-test/` el agente guarda los archivos que escribe, entre ellos su identidad (`identity.json`), los contadores
  de tráfico y, en `bin/`, los programas de las nuevas versiones. El agente ejecuta esos programas desde allí, así que el sistema de
  archivos de `/var/lib` debe montarse sin `noexec`. Si se monta con esa opción, fallarán todas las actualizaciones.
- `/run/cloudme-test/status.json` contiene el estado actual.

### Repositorios de paquetes (deb / rpm) {#package-repositories-deb-rpm}

Puedes instalar los paquetes como alternativa. Elige un solo método de instalación, ya sea con el script de una sola línea que se muestra arriba o con los paquetes.

Debian / Ubuntu:

```sh
sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL https://www.cloud.me/dl/keys/cloudme-test-packages.gpg | sudo tee /etc/apt/keyrings/cloudme-test.gpg >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/cloudme-test.gpg] https://www.cloud.me/dl/apt stable main" | sudo tee /etc/apt/sources.list.d/cloudme-test.list
sudo apt update && sudo apt install cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedora:

```sh
sudo curl -fsSL -o /etc/yum.repos.d/cloudme-test.repo https://www.cloud.me/dl/rpm/cloudme-test.repo
sudo dnf install cloudme-test-agent
```

Después, añade el token a `/etc/cloudme-test/agent.conf` en una línea con el formato `CMT_TOKEN=YOUR_TOKEN` y ejecuta
`sudo systemctl restart cloudme-test` (el paquete habilita e inicia el servicio, que se queda a la espera si falta el token).
La línea permanece en el archivo hasta que la elimines. Cuando el nodo aparezca en «Mis nodos» en el área de miembros, bórrala con
`sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf`.

Si instalas el agente mediante un paquete, también se actualiza automáticamente y comprueba las firmas. Descarga las nuevas versiones
en `/var/lib/cloudme-test/bin` y las ejecuta desde allí, sin usar apt / dnf. En este caso también debes montar `/var/lib` sin `noexec`. Una
actualización del paquete con apt / dnf sustituye `/usr/bin/cloudme-test-agent`. El agente inicia la más reciente de las dos versiones.

<!-- open-source: on -->
## Docker {#docker}

```sh
docker run -d --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` y `NET_RAW` son necesarios para PING y traceroute. En el contenedor, el agente se ejecuta con el uid 377, sin usar root,
y con `NET_RAW` como único privilegio. Las actualizaciones se guardan en el volumen `/data`, así que puedes volver a crear el contenedor
con la misma imagen. Usa un volumen con nombre (como `cmt-data` en el ejemplo anterior). El usuario con uid 377 pasa a ser automáticamente
el propietario de un volumen nuevo. Si tienes que montar un directorio del host en `/data`, ejecuta primero `sudo chown 377:377` sobre ese directorio. No le asignes el modo 0777.
En un host con SELinux, añade `:Z` al montaje (`-v /srv/cloudme-test:/data:Z`).

El token permanece en la configuración del contenedor (puedes verlo con `docker inspect`). Cuando el nodo aparezca en el área de
miembros, vuelve a crear el contenedor sin `-e TOKEN` (la identidad se guarda en el volumen). Ejecuta `docker rm -f <container>` y, a
continuación, el comando anterior sin `-e TOKEN=...`.

### Docker Compose {#docker-compose}

Los mismos ajustes en un archivo `compose.yaml`:

```yaml
services:
  agent:
    image: ghcr.io/cloudme-test/agent:latest
    restart: always
    network_mode: host
    cap_drop: [ALL]
    cap_add: [NET_RAW]
    security_opt: [no-new-privileges:true]
    environment:
      TOKEN: ${TOKEN:-}
    volumes:
      - cmt-data:/data
volumes:
  cmt-data:
```

Inícialo en el directorio del archivo con `TOKEN=YOUR_TOKEN docker compose up -d`. Cuando el nodo aparezca en el área de
miembros, ejecuta de nuevo `docker compose up -d` sin `TOKEN=...`: Compose vuelve a crear el contenedor sin el token y la
identidad permanece en el volumen.

Compose llama al volumen `<project>_cmt-data` (`<project>` es el nombre del proyecto de Compose, por defecto el del
directorio). No es el volumen `cmt-data` de `docker run`, así que al pasar de uno a otro se empieza con una identidad de
nodo nueva. Para desinstalar, ejecuta `docker compose down -v` en el mismo directorio (elimina el contenedor y el volumen,
que contiene la identidad del nodo).

## Podman {#podman}

La misma imagen funciona con Podman. Con root, el nodo puede hacerlo todo; sin root, no puede ejecutar traceroute ni MTR.

### Con root (recomendado) {#podman-rootful}

Podman 4.4 o posterior ejecuta el nodo como un servicio de systemd a partir de un archivo Quadlet. Guarda el token en un archivo que solo root pueda leer:

```sh
sudo install -d -m 0755 /etc/cloudme-test
sudo install -m 0600 /dev/null /etc/cloudme-test/agent.env
echo 'TOKEN=YOUR_TOKEN' | sudo tee /etc/cloudme-test/agent.env >/dev/null
```

Guarda este contenido como `/etc/containers/systemd/cloudme-test-agent.container`:

```ini
[Unit]
Description=Cloud.me Test node

[Container]
Image=ghcr.io/cloudme-test/agent:latest
ContainerName=cloudme-test-agent
Network=host
DropCapability=all
AddCapability=NET_RAW
NoNewPrivileges=true
Volume=cmt-data:/data
EnvironmentFile=/etc/cloudme-test/agent.env

[Service]
Restart=always

[Install]
WantedBy=multi-user.target default.target
```

Después, inicia el servicio:

```sh
sudo systemctl daemon-reload
sudo systemctl start cloudme-test-agent
```

La sección `[Install]` lo inicia en cada arranque (`systemctl enable` no funciona con un servicio generado por Quadlet). Tras una
actualización, el agente termina y systemd lo inicia de nuevo con la versión nueva, que se conserva en el volumen `cmt-data`. Cuando el nodo
aparezca en el área de miembros, elimina el token y reinicia el servicio (la identidad se guarda en el volumen):

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

Sin systemd, basta un solo comando con las mismas opciones que en Docker. El contenedor se reinicia tras una actualización, pero no
se inicia de nuevo cuando se reinicia la máquina:

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

Para desinstalar, ejecuta `sudo systemctl stop cloudme-test-agent`, elimina los dos archivos (`/etc/containers/systemd/cloudme-test-agent.container`
y `/etc/cloudme-test/agent.env`), ejecuta `sudo systemctl daemon-reload` y, por último, `sudo podman volume rm cmt-data` (el volumen contiene
la identidad del nodo).

### Sin root (limitado) {#podman-rootless}

Un usuario sin root también puede ejecutar el nodo, pero con menos funciones: **sin traceroute ni MTR** (Podman sin root no da un socket sin procesar),
y PING funciona solo si el kernel permite que el grupo del contenedor use sockets de ping. Compruébalo:

```sh
sysctl net.ipv4.ping_group_range
```

Los dos números deben incluir el grupo con el que se ejecuta el contenedor en el host; `0 2147483647` incluye todos los grupos. Si muestra
`1 0` (ningún grupo), permítelos:

```sh
echo 'net.ipv4.ping_group_range = 0 2147483647' | sudo tee /etc/sysctl.d/90-cloudme-test-ping.conf
sudo sysctl --system
```

Como ese usuario, guarda el token junto a la misma unidad Quadlet en `~/.config/containers/systemd/`; solo cambia el archivo del token:

```sh
mkdir -p ~/.config/containers/systemd
cd ~/.config/containers/systemd
install -m 0600 /dev/null cloudme-test-agent.env
echo 'TOKEN=YOUR_TOKEN' > cloudme-test-agent.env
```

Guarda este contenido como `~/.config/containers/systemd/cloudme-test-agent.container`:

```ini
[Unit]
Description=Cloud.me Test node

[Container]
Image=ghcr.io/cloudme-test/agent:latest
ContainerName=cloudme-test-agent
Network=host
DropCapability=all
AddCapability=NET_RAW
NoNewPrivileges=true
Volume=cmt-data:/data
EnvironmentFile=cloudme-test-agent.env

[Service]
Restart=always

[Install]
WantedBy=default.target
```

Un `EnvironmentFile` sin directorio es el archivo que está junto a la unidad. Inicia el servicio y haz que siga en ejecución cuando cierres la sesión
y después de un reinicio:

```sh
systemctl --user daemon-reload
systemctl --user start cloudme-test-agent
sudo loginctl enable-linger "$USER"
```

`sudo loginctl enable-linger` y, si la comprobación anterior lo pide, el ajuste `net.ipv4.ping_group_range` son pasos únicos
que requieren un administrador; `systemctl --user` debe ejecutarse en la propia sesión de inicio de sesión de ese usuario,
no después de `su` ni de `sudo -u`, porque así no llega al systemd de ese usuario.

Cuando el nodo aparezca en el área de miembros, elimina el token (`sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env`)
y ejecuta `systemctl --user restart cloudme-test-agent`. «Mis nodos» indica que el nodo no puede ejecutar traceroute ni MTR; si lo ejecutas
con root como se explica arriba, podrá hacerlo.

Un directorio del host en lugar del volumen con nombre debe pertenecer al uid 377 dentro del espacio de nombres de ese usuario: ejecuta
`podman unshare chown 377:377 <directory>` como ese usuario (un simple `chown 377:377` se lo asigna a otro usuario). En un host con
SELinux, añade `:Z` (`Volume=/srv/cloudme-test:/data:Z`).

Para desinstalar, ejecuta como ese usuario `systemctl --user stop cloudme-test-agent`, elimina los dos archivos
(`~/.config/containers/systemd/cloudme-test-agent.container` y `~/.config/containers/systemd/cloudme-test-agent.env`),
ejecuta `systemctl --user daemon-reload` y, por último, `podman volume rm cmt-data` (el volumen contiene la identidad del nodo).

<!-- open-source: end -->

## OpenWrt {#openwrt}

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

Según el espacio libre, el script elige la versión que se conserva en la memoria flash o la que se descarga en memoria en cada arranque
(puedes forzar una u otra con `--mode flash` o `--mode tmp`). La opción `--luci` también instala la página de configuración de LuCI.
El agente se ejecuta con su propio usuario `cloudme-test` en un entorno ujail, con `CAP_NET_RAW` como único privilegio. La versión en
memoria comprueba la firma de la versión publicada del programa cada vez que lo descarga al arrancar.

El token se guarda en `/etc/config/cloudme-test` (modo 0600, con acceso de lectura exclusivo para root). Si introduces el token en la página
de LuCI, permanece guardado hasta que vacíes el campo o ejecutes `uci delete cloudme-test.main.token; uci commit cloudme-test`.

## Asuswrt-Merlin {#asuswrt-merlin}

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

En Asuswrt-Merlin, el agente se ejecuta como root porque el firmware carece de cuentas de usuario dedicadas y de separación de privilegios
para los complementos. Conserva el propietario y el modo que el firmware asigna a `/jffs` (root, 0755). No amplíes los permisos.

## Teléfonos Android (con root)

Para medir redes de datos móviles, necesitas un teléfono con root (Magisk, KernelSU o APatch) y Android 8.0 o posterior.

El nodo de Android está en el canal estable desde la versión v2.0.0. Antes estaba en el canal beta y el módulo escribía `CMT_CHANNEL=beta` en `agent.conf`, con `# CMT_CHANNEL_SET_BY=installer` en la línea inmediatamente anterior. El módulo v2.0.0 y los posteriores eliminan esas dos líneas. Si instalaste uno anterior, vuelve a descargar el módulo e instálalo encima del antiguo. El teléfono seguirá siendo el mismo nodo. Si configuras el canal manualmente en `agent.conf`, se conserva tu elección.

1. Descarga el módulo [cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip), instálalo desde el almacenamiento en
   «Módulos» de Magisk (o de KernelSU o APatch) y reinicia el teléfono. El módulo incluye los programas para arm64 y armv7. El instalador conserva
   el que corresponde a la CPU del teléfono y lo verifica con las sumas de comprobación incluidas en el paquete.
   Como Magisk no verifica la firma del módulo, tras descargar el archivo ZIP compara su suma de comprobación SHA-256 (`sha256sum cloudme-test-android.zip`) con la indicada en [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS).
2. Puedes vincular el teléfono de dos formas.
   - **Archivo del token** — Obtén un token de instalación en el área de miembros y toca «Descargar archivo del token». El navegador guarda
     `cloudme-test-token.txt` en la carpeta «Descargas» del teléfono. El módulo lee el archivo al arrancar el teléfono, cada cierto tiempo y al
     tocar el botón «Acción» del módulo en Magisk. El archivo debe contener exactamente un token de instalación y se elimina en cuanto se lee,
     sea cual sea su contenido. Ten en cuenta que las aplicaciones con el permiso «Acceso a todos los archivos» pueden leer los archivos de
     «Descargas». El token es válido durante 24 horas y solo se puede usar una vez. Si esto te preocupa, usa el comando de abajo.
   - **Consola con permisos de root** — Ejecuta el siguiente comando (`su` en Termux o `adb shell su` desde un ordenador).

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind YOUR_TOKEN'
     ```

   El token se elimina de la configuración en cuanto se conecta el nodo o el servidor central rechaza el token.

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

Con la batería y la pantalla apagada, el teléfono entra en suspensión como siempre. A partir de la versión v2.0.0, el nodo lo despierta
un instante cada 25 segundos aproximadamente para mantener la conexión, y también para realizar sus pruebas, por lo que sigue en línea.
Las versiones anteriores pasaban desconectadas la mayor parte de ese tiempo. Esto consume algo de batería. Con `WAKELOCK=off`, el nodo
no despierta el teléfono y se desconecta cada vez que este entra en suspensión. Con `WAKELOCK=always`, el teléfono no entra en
suspensión en ningún momento, lo que aumenta notablemente el consumo de batería.

Para consultar el estado, toca el botón «Acción» del módulo en Magisk o ejecuta
`su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'`.
La línea `network:` de la salida termina con `private_dns=`, que solo informa
de si el teléfono está usando DNS privado en esa red en ese momento (`off`,
`opportunistic`, `hostname`). Con el modo «Automático» seleccionado, muestra
`off` mientras los servidores DNS de la red no admitan DNS sobre TLS.

Al actualizar el módulo, se conserva `/data/adb/cloudme-test/module.conf`
tal como está, con los cambios que hayas hecho. El archivo se copia ahí solo
la primera vez que se instala el módulo. Los ajustes y las notas de la nueva
versión están en la copia del archivo que incluye el propio módulo,
`/data/adb/modules/cloudme-test/module.conf`.

De forma predeterminada, un nodo Android usa hasta **2 GB** de tráfico al mes. Puedes cambiar el límite en «Mis nodos», en el área de miembros,
hasta 30 GB. De forma predeterminada, no hay límite diario.

El nodo resuelve nombres con los servidores DNS de la red actual (la del operador) y no usa el «DNS privado» del teléfono. Esto se aplica en
cualquier modo, incluido «Nombre de host del proveedor de DNS privado». Tanto las consultas DNS del propio nodo como las pruebas de DNS con
«Resolvedor del nodo» usan los servidores DNS de la red sin recurrir al servidor DNS privado. El nodo solo usa los servidores para los que la
red tiene una ruta (en una red móvil que solo admite IPv4, el nodo sigue resolviendo nombres aunque el operador indique primero servidores IPv6).
Si no puede acceder a un servidor, el nodo consulta al siguiente y, en sus propias consultas DNS, también lo hace si un servidor no responde.
Si la red no proporciona servidores DNS o ninguno de ellos responde, el nodo usa resolvedores públicos (223.5.5.5, 1.1.1.1) solo para sus
propias conexiones con el servidor central. Las mediciones no usan esos resolvedores como alternativa.

Para desinstalar el nodo, elimina el módulo en Magisk y reinicia el teléfono. Se elimina todo el directorio `/data/adb/cloudme-test`, incluida
la identidad del nodo. Después, elimina el nodo en el área de miembros.

### Problemas conocidos (Android) {#known-issues-android}

- Si fallan todos los servidores DNS del operador, las consultas DNS del propio nodo usan resolvedores públicos durante 2 minutos. Si la red
  bloquea esos resolvedores, el nodo puede tardar hasta 2 minutos más en volver a conectarse, y aún más mientras el teléfono está en reposo.

## Después de la instalación {#after-installing}

- El nodo aparece en «Mis nodos», en el área de miembros. Los nodos nuevos pasan por una **prueba de 1 hora** que se evalúa automáticamente.
  Si el nodo supera la prueba, recibe tareas reales durante un período de observación de 72 horas. Los créditos que gane durante ese período
  se abonan al terminar la observación (consulta las [reglas de los nodos](./rules)).
- Puedes establecer límites de tráfico diarios y mensuales y horarios de actividad, pausar el nodo en cualquier momento o desinstalarlo (lo que elimina todos los archivos).
- El nodo solo establece conexiones salientes y no escucha en ningún puerto.

## Actualizaciones automáticas {#automatic-upgrades}

El nodo descarga las versiones nuevas, comprueba su firma y las instala automáticamente. Solo inicia un programa actualizado si cada
directorio de la ruta, desde el directorio raíz hasta el de actualización, pertenece a root o al usuario del nodo y carece de permisos
de escritura para su grupo y para otros usuarios (como excepción, un directorio por encima del de actualización puede pertenecer a root
y tener activado el bit pegajoso, como `/tmp`). Si estas condiciones no se cumplen, el nodo sigue ejecutando la versión actual sin instalar
ni iniciar la nueva. En «Mis nodos», en el área de miembros, la actualización figura como fallida. `cloudme-test-agent status` muestra
`unsafe_bin_dir` (`download_failed` en versiones anteriores) y el registro identifica el directorio inseguro.

- En **Asuswrt-Merlin**, el directorio de actualización es `/jffs/addons/cloudme-test/bin` y el nodo se ejecuta como root. De forma
  predeterminada, los directorios `/jffs` y `/jffs/addons` del firmware pertenecen a root y tienen el modo 0755, una configuración válida.
  No cambies el modo de `/jffs`, `/jffs/addons` ni `/jffs/addons/cloudme-test` a 0777 o 0775, ni les asignes otro propietario.
<!-- open-source: on -->
- En **Docker**, usa un volumen con nombre, como `-v cmt-data:/data`. El contenedor solo ve el punto de montaje, así que los directorios
  del host que están por encima quedan fuera de la comprobación. Se comprueban `/`, `/data` y `/data/bin` dentro del contenedor.
  Si haces un montaje por enlace de un directorio del host en `/data`, ese directorio debe pertenecer a root o al usuario con el que se
  ejecuta el nodo en el contenedor y carecer de permisos de escritura para su grupo y para otros usuarios (se rechazan los modos 0777 y 0775).
  La excepción es un directorio que pertenece a root y tiene activado el bit pegajoso, como `/tmp` con el modo 1777.
- En **Podman**, lo mismo que en Docker. Con Podman sin root, «el usuario con el que se ejecuta el nodo en el contenedor» de un directorio del host es
  el uid 377 dentro del espacio de nombres de tu usuario: asígnale el directorio con `podman unshare chown 377:377 <directory>`.
<!-- open-source: end -->
- En **OpenWrt**, el script de inicio crea `/tmp/cloudme-test` y asigna su propiedad al usuario `cloudme-test` sin que tengas que intervenir.
- En **Android**, el directorio de actualización es `/data/adb/cloudme-test/bin` y el nodo se ejecuta como root. Por la configuración
  predeterminada del sistema, `/data` pertenece al usuario `system` (uid 1000) y tiene permiso de escritura para su grupo (0771). El nodo
  permite ese acceso de escritura del grupo solo en ese directorio. Sigue rechazando directorios en los que puedan escribir otros usuarios
  y comprueba cada directorio por debajo de `/data` como se describe arriba.

Si una versión presenta un problema, solo podemos revertir la actualización en los nodos que la instalaron hace menos de 7 días. Para los
demás, publicamos una nueva versión corregida que los nodos instalan como de costumbre.
