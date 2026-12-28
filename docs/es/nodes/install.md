---
outline: 2
---
# Instalar un nodo

[Obtener un token de instalación](https://www.cloud.me/es/account/contribute){.cmt-get-token}

Regístrate en [www.cloud.me](https://www.cloud.me/es/), verifica tu correo electrónico, abre «Aportar un nodo» en Mi cuenta,
lee y acepta las [reglas de los nodos](./rules) y obtén un **token de instalación de un solo uso**. El token es válido durante 24 horas
y solo se puede usar una vez. Ponlo en lugar de `YOUR_TOKEN` en los comandos de abajo.

<!-- open-source: on -->
El software para nodos es de código abierto: [github.com/cloudme-test/agent](https://github.com/cloudme-test/agent).
<!-- open-source: end -->

## Elige el método para tu dispositivo {#choose}

| Tu dispositivo | Cómo instalarlo |
|---|---|
| Linux con systemd | [Un solo comando](#linux) |
| Linux, si prefieres apt o dnf | [Paquete deb o rpm](#packages) |
| Equipo con Docker | [docker run](#docker) o [Docker Compose](#compose) |
| Equipo con Podman | [Con root](#podman) o [sin root](#podman-rootless) |
| Mac | [Un solo comando](#macos) | <!-- macos: on -->
| Router con OpenWrt o ImmortalWrt | [Script de instalación](#openwrt) |
| Router ASUS con Asuswrt-Merlin | [Script de instalación](#merlin) |
| Teléfono Android con root | [Módulo](#android) |

Los scripts de instalación eliminan el token de la configuración tras la primera conexión del nodo. Si el script
deja de esperar antes de que el nodo se conecte, te indica dónde sigue guardado el token y cómo eliminarlo. Un token que hayas introducido tú
(paquetes, contenedores, página de LuCI) permanece guardado hasta que lo elimines: cada método de abajo incluye ese paso.

### Si otras personas tienen cuenta en el dispositivo {#token-file}

Mientras se ejecuta un script de instalación, todos los usuarios del dispositivo pueden ver su línea de comandos, incluido el token. Si solo tú
puedes iniciar sesión, no importa. Si no es así, guarda el token en un archivo que solo tú puedas leer: ejecuta este comando, pega el token,
pulsa Intro y después Ctrl+D.

```sh
(umask 077; cat > cloudme-token)
```

En los comandos de los scripts de instalación de abajo, escribe `--token-file cloudme-token` en lugar de `--token YOUR_TOKEN` y borra el archivo
al terminar. En Linux:

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token-file cloudme-token
rm cloudme-token
```

## Linux (systemd) {#linux}

Necesitas acceso como root y un sistema con systemd. El agente se ejecuta con su propio usuario `cloudme-test`, con `CAP_NET_RAW` como
único privilegio, y [se actualiza automáticamente](./upgrades) mediante paquetes firmados.

### Instalar {#linux-install}

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

### Comprobar {#linux-check}

El script te avisa cuando el nodo se ha conectado. Más adelante, `cloudme-test-agent status` muestra `"connected": true` si el nodo está en
línea, y `sudo journalctl -u cloudme-test` muestra el registro.

### Eliminar el token {#linux-token}

Lo hace el script. Si dejó de esperar antes de que el nodo se conectara, vuelve a ejecutar el comando de instalación sin `--token YOUR_TOKEN`
cuando el nodo esté en línea.

### Desinstalar {#linux-uninstall}

Se eliminan todos los archivos, incluida la identidad del nodo.

```sh
curl -fsSL https://www.cloud.me/dl/install.sh | sudo sh -s -- --uninstall
```

### Dónde están los archivos {#linux-files}

Los archivos se guardan en las mismas ubicaciones con el script y con los paquetes.

- `/etc/cloudme-test/` contiene la configuración. Su propietario es root, su grupo es `cloudme-test` y su modo es 0750. `agent.conf`
  y `extra-ca.pem` (si usas `--extra-ca`) pertenecen a root. El agente tiene acceso de solo lectura a ambos archivos.
- En `/var/lib/cloudme-test/` el agente guarda los archivos que escribe, entre ellos su identidad (`identity.json`), los contadores
  de tráfico y, en `bin/`, los programas de las nuevas versiones. El agente ejecuta esos programas desde allí, así que el sistema de
  archivos de `/var/lib` debe montarse sin `noexec`. Si se monta con esa opción, fallarán todas las actualizaciones.
- `/run/cloudme-test/status.json` contiene el estado actual.

## Paquetes deb / rpm {#packages}

Usa los paquetes o el script de arriba, no ambos.

### Instalar {#packages-install}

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

Después, añade el token y reinicia el servicio (el paquete ya lo ha iniciado y, sin token, se queda a la espera):

```sh
echo 'CMT_TOKEN=YOUR_TOKEN' | sudo tee -a /etc/cloudme-test/agent.conf >/dev/null
sudo systemctl restart cloudme-test
```

### Comprobar {#packages-check}

`cloudme-test-agent status` muestra `"connected": true` si el nodo está en línea, y `sudo journalctl -u cloudme-test` muestra el registro.

### Eliminar el token {#packages-token}

Cuando el nodo aparezca en «Mis nodos», dentro de Mi cuenta:

```sh
sudo sed -i '/^CMT_TOKEN=/d' /etc/cloudme-test/agent.conf
```

### Desinstalar {#packages-uninstall}

Se eliminan todos los archivos, incluida la identidad del nodo.

Debian / Ubuntu:

```sh
sudo apt remove cloudme-test-agent
```

RHEL / AlmaLinux / Rocky / Fedora:

```sh
sudo dnf remove cloudme-test-agent
```

<!-- open-source: on -->
## Docker {#docker}

Imagen: `ghcr.io/cloudme-test/agent` (amd64, arm64, armv7). Código fuente: [github.com/cloudme-test/agent](https://github.com/cloudme-test/agent).

### Instalar {#docker-install}

```sh
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

`--network host` y `NET_RAW` son necesarios para PING y traceroute. En el contenedor, el agente se ejecuta con el uid 377, sin usar root,
y con `NET_RAW` como único privilegio. Las actualizaciones se guardan en el volumen `/data`, así que puedes volver a crear el contenedor
con la misma imagen. Usa un volumen con nombre (como `cmt-data` en el ejemplo anterior). El usuario con uid 377 pasa a ser automáticamente
el propietario de un volumen nuevo. Si tienes que montar un directorio del host en `/data`, ejecuta primero `sudo chown 377:377` sobre ese directorio. No le asignes el modo 0777.
En un host con SELinux, añade `:Z` al montaje (`-v /srv/cloudme-test:/data:Z`).

### Comprobar {#docker-check}

```sh
docker exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` significa que el nodo está en línea. El registro: `docker logs cloudme-test-agent`.

### Eliminar el token {#docker-token}

El token permanece en la configuración del contenedor (puedes verlo con `docker inspect`). Cuando el nodo aparezca en Mi cuenta, vuelve a crear
el contenedor sin el token; la identidad está en el volumen:

```sh
docker rm -f cloudme-test-agent
docker run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

### Desinstalar {#docker-uninstall}

El volumen contiene la identidad del nodo.

```sh
docker rm -f cloudme-test-agent
docker volume rm cmt-data
```

Un contenedor iniciado sin `--name` tiene un nombre asignado por Docker: búscalo con `docker ps` y úsalo en lugar de `cloudme-test-agent`.

## Docker Compose {#compose}

### Instalar {#compose-install}

Guarda este contenido como `compose.yaml`:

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

Inícialo en el directorio del archivo:

```sh
TOKEN=YOUR_TOKEN docker compose up -d
```

Compose llama al volumen `<project>_cmt-data` (`<project>` es el nombre del proyecto de Compose, por defecto el del
directorio). No es el volumen `cmt-data` de `docker run`, así que al pasar de uno a otro se empieza con una identidad de
nodo nueva.

### Comprobar {#compose-check}

```sh
docker compose exec agent /usr/bin/cloudme-test-agent status
```

`"connected": true` significa que el nodo está en línea. El registro: `docker compose logs agent`.

### Eliminar el token {#compose-token}

Cuando el nodo aparezca en Mi cuenta, ejecuta de nuevo el comando sin `TOKEN=...`. Compose vuelve a crear el contenedor sin el token y la
identidad permanece en el volumen:

```sh
docker compose up -d
```

### Desinstalar {#compose-uninstall}

En el mismo directorio (elimina el contenedor y el volumen, que contiene la identidad del nodo):

```sh
docker compose down -v
```

## Podman (con root) {#podman}

La misma imagen funciona con Podman. Con root, el nodo puede hacerlo todo; [sin root](#podman-rootless), no puede ejecutar traceroute ni MTR.

### Instalar {#podman-install}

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
actualización, el agente termina y systemd lo inicia de nuevo con la versión nueva, que se conserva en el volumen `cmt-data`.

### Comprobar {#podman-check}

```sh
sudo podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` significa que el nodo está en línea. El registro: `sudo journalctl -u cloudme-test-agent`.

### Eliminar el token {#podman-token}

Cuando el nodo aparezca en Mi cuenta, elimina el token y reinicia el servicio (la identidad está en el volumen):

```sh
sudo sed -i '/^TOKEN=/d' /etc/cloudme-test/agent.env
sudo systemctl restart cloudme-test-agent
```

### Desinstalar {#podman-uninstall}

El volumen contiene la identidad del nodo.

```sh
sudo systemctl stop cloudme-test-agent
sudo rm /etc/containers/systemd/cloudme-test-agent.container /etc/cloudme-test/agent.env
sudo systemctl daemon-reload
sudo podman volume rm cmt-data
```

### Sin systemd {#podman-single}

Sin systemd, basta un solo comando con las mismas opciones que en Docker. El contenedor se reinicia tras una actualización, pero no
se inicia de nuevo cuando se reinicia la máquina:

```sh
sudo podman run -d --name cloudme-test-agent --restart=always --network host \
  --cap-drop=ALL --cap-add=NET_RAW --security-opt=no-new-privileges \
  -e TOKEN=YOUR_TOKEN -v cmt-data:/data ghcr.io/cloudme-test/agent:latest
```

Para desinstalarlo:

```sh
sudo podman rm -f cloudme-test-agent
sudo podman volume rm cmt-data
```

## Podman sin root (limitado) {#podman-rootless}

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

### Instalar {#podman-rootless-install}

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

Un directorio del host en lugar del volumen con nombre debe pertenecer al uid 377 dentro del espacio de nombres de ese usuario: ejecuta
`podman unshare chown 377:377 <directory>` como ese usuario (un simple `chown 377:377` se lo asigna a otro usuario). En un host con
SELinux, añade `:Z` (`Volume=/srv/cloudme-test:/data:Z`).

### Comprobar {#podman-rootless-check}

```sh
podman exec cloudme-test-agent /usr/bin/cloudme-test-agent status
```

`"connected": true` significa que el nodo está en línea. El registro: `journalctl --user -u cloudme-test-agent`.

«Mis nodos» indica que el nodo no puede ejecutar traceroute ni MTR; si lo ejecutas [con root](#podman), podrá hacerlo.

### Eliminar el token {#podman-rootless-token}

Cuando el nodo aparezca en Mi cuenta, elimina el token y reinicia el servicio:

```sh
sed -i '/^TOKEN=/d' ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user restart cloudme-test-agent
```

### Desinstalar {#podman-rootless-uninstall}

Ejecútalo como ese usuario. El volumen contiene la identidad del nodo.

```sh
systemctl --user stop cloudme-test-agent
rm ~/.config/containers/systemd/cloudme-test-agent.container ~/.config/containers/systemd/cloudme-test-agent.env
systemctl --user daemon-reload
podman volume rm cmt-data
```

<!-- open-source: end -->

<!-- macos: on -->
## macOS {#macos}

Para un Mac que esté siempre encendido, como un Mac mini, con macOS 13 o posterior y chip de Apple o procesador Intel. Qué hace el instalador, el
reposo, las VPN y la privacidad: [Nodos macOS](./macos).

### Instalar {#macos-install}

Abre Terminal, pega el comando y, cuando te la pida, escribe la contraseña de un administrador de este Mac (no se ve nada mientras escribes):

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN
```

Solo el instalador necesita permisos de administrador. El nodo se ejecuta sin ellos, con una cuenta propia, y [se actualiza automáticamente](./upgrades)
mediante paquetes firmados.

### Sin pasar por la VPN {#macos-real-line}

Con este comando, el nodo usa la línea y la dirección IP pública propias del Mac, también con una app de VPN activada. No lo uses con la VPN de tu empresa
o centro de estudios. Qué VPN puede evitar: [VPN y apps de proxy](./macos#real-line).

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --token YOUR_TOKEN --real-line
```

En un Mac que ya aloja un nodo, omite `--token YOUR_TOKEN`. La opción se mantiene cuando vuelves a ejecutar el instalador. Para desactivarla, ejecuta el
comando siguiente: no requiere token, y el nodo y sus demás ajustes se conservan.

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --no-real-line
```

### Comprobar {#macos-check}

El script te avisa cuando el nodo se ha conectado. Más adelante:

```sh
/Library/cloudme-test/bin/cloudme-test-agent status
```

`"connected": true` significa que el nodo está en línea. El registro: `/private/var/log/cloudme-test/agent.log`.

### Eliminar el token {#macos-token}

Lo hace el script. Si dejó de esperar antes de que el nodo se conectara, vuelve a ejecutar el comando de instalación sin `--token YOUR_TOKEN`
cuando el nodo esté en línea.

### Desinstalar {#macos-uninstall}

Se eliminan todos los archivos, incluida la identidad del nodo, así como el servicio y su cuenta. Ejecútalo en Terminal, en el propio Mac. Como se
elimina una cuenta, macOS pregunta si Terminal puede administrar el ordenador: haz clic en «Permitir».

```sh
curl -fsSL https://www.cloud.me/dl/macos/install.sh | sudo sh -s -- --uninstall
```
<!-- macos: end -->

## OpenWrt {#openwrt}

### Instalar {#openwrt-install}

Solo en OpenWrt 21.02: si el router lleva más de 24 días sin reiniciarse, reinícialo antes de instalar el nodo, de actualizar tú mismo su paquete (con opkg o en LuCI) o de cambiar su configuración; de lo contrario, esta versión no puede iniciarlo. OpenWrt 22.03 y las versiones posteriores no se ven afectadas.

Con la versión v2.4.1 o posterior del paquete del nodo, aplicar una configuración nueva en LuCI o con `reload` ya no detiene un nodo en ejecución en un router así; la configuración nueva surte efecto cuando se reinicia el router. Las actualizaciones automáticas del nodo no actualizan el paquete; [así se hace](./upgrades#openwrt-package).

Ejecútalo en el router por SSH, como root:

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --token YOUR_TOKEN
```

Según el espacio libre, el script elige la versión que se conserva en la memoria flash o la que se descarga en memoria en cada arranque
(puedes forzar una u otra con `--mode flash` o `--mode tmp`). La opción `--luci` también instala la página de configuración de LuCI.
El agente se ejecuta con su propio usuario `cloudme-test` en un entorno ujail, con `CAP_NET_RAW` como único privilegio. La versión en
memoria comprueba la firma de la versión publicada del programa cada vez que lo descarga al arrancar.

### Comprobar {#openwrt-check}

```sh
cat /tmp/cloudme-test/status.json
```

`"connected": true` significa que el nodo está en línea. El registro: `logread -e cloudme-test`. Con `--luci`, la página Services > Cloud.me Test muestra lo mismo.

### Eliminar el token {#openwrt-token}

Lo hace el script. Si dejó de esperar antes de que el nodo se conectara, o si introdujiste el token en la página de LuCI (permanece hasta que vacíes el campo):

```sh
uci delete cloudme-test.main.token
uci commit cloudme-test
/etc/init.d/cloudme-test reload
```

### Desinstalar {#openwrt-uninstall}

Se eliminan los paquetes, el repositorio con sus claves y todos los archivos.

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --uninstall
```

## Asuswrt-Merlin {#merlin}

### Instalar {#merlin-install}

Ejecútalo por SSH con la cuenta de administrador del router. El router debe tener una CPU ARMv7 o ARM64 y JFFS activado (Administration > System >
Persistent JFFS2 partition).

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --token YOUR_TOKEN
```

En Asuswrt-Merlin, el agente se ejecuta como root porque el firmware carece de cuentas de usuario dedicadas y de separación de privilegios
para los complementos. Conserva el propietario y el modo que el firmware asigna a `/jffs` (root, 0755). No amplíes los permisos.

### Comprobar {#merlin-check}

```sh
/jffs/addons/cloudme-test/cloudme-test.sh status
```

`"connected": true` significa que el nodo está en línea. El registro: `/tmp/cloudme-test/agent.log`.

### Eliminar el token {#merlin-token}

Lo hace el script. Si dejó de esperar antes de que el nodo se conectara, vuelve a ejecutar el comando de instalación sin `--token YOUR_TOKEN`
cuando el nodo esté en línea.

### Desinstalar {#merlin-uninstall}

Se eliminan todos los archivos y la línea de `/jffs/scripts/services-start` que inicia el nodo en cada arranque.

```sh
curl -fsSL https://www.cloud.me/dl/merlin/install.sh | sh -s -- --uninstall
```

## Teléfonos Android (con root) {#android}

Para medir redes de datos móviles, necesitas un teléfono con root (Magisk, KernelSU o APatch) y Android 8.0 o posterior.

Configuración, batería, tráfico, DNS y problemas conocidos: [Nodos Android](./android).

### Instalar {#android-install}

1. Descarga el módulo [cloudme-test-android.zip](https://www.cloud.me/dl/android/cloudme-test-android.zip), instálalo desde el almacenamiento en
   «Módulos» de Magisk (o de KernelSU o APatch) y reinicia el teléfono. El módulo incluye los programas para arm64 y armv7. El instalador conserva
   el que corresponde a la CPU del teléfono y lo verifica con las sumas de comprobación incluidas en el paquete.
   Como Magisk no verifica la firma del módulo, tras descargar el archivo ZIP compara su suma de comprobación SHA-256 (`sha256sum cloudme-test-android.zip`) con la indicada en [SHA256SUMS](https://www.cloud.me/dl/android/SHA256SUMS).
2. Puedes vincular el teléfono de dos formas.
   - **Archivo del token** — Obtén un token de instalación en Mi cuenta y toca «Descargar archivo del token». El navegador guarda
     `cloudme-test-token.txt` en la carpeta «Descargas» del teléfono. El módulo lee el archivo al arrancar el teléfono, cada cierto tiempo y al
     tocar el botón «Acción» del módulo en Magisk. El archivo debe contener exactamente un token de instalación y se elimina en cuanto se lee,
     sea cual sea su contenido. Ten en cuenta que las aplicaciones con el permiso «Acceso a todos los archivos» pueden leer los archivos de
     «Descargas». El token es válido durante 24 horas y solo se puede usar una vez. Si esto te preocupa, usa el comando de abajo.
   - **Consola con permisos de root** — Ejecuta el siguiente comando (`su` en Termux o `adb shell su` desde un ordenador).

     ```sh
     su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh bind YOUR_TOKEN'
     ```

### Comprobar {#android-check}

Toca el botón «Acción» del módulo en Magisk o ejecuta:

```sh
su -c 'sh /data/adb/modules/cloudme-test/cloudme-test.sh status'
```

### Eliminar el token {#android-token}

Lo hace el módulo: el token se elimina de la configuración en cuanto se conecta el nodo o el servidor central rechaza el token.

### Desinstalar {#android-uninstall}

Elimina el módulo en Magisk y reinicia el teléfono. Se elimina todo el directorio `/data/adb/cloudme-test`, incluida la identidad del nodo.

## Después de la instalación {#after-installing}

- El nodo aparece en «Mis nodos», dentro de Mi cuenta. Los nodos nuevos pasan por un **período de prueba de 1 hora** que se evalúa automáticamente.
  Si el nodo supera la prueba, recibe tareas reales durante un período de observación. Los créditos que gane durante ese período
  se abonan al terminar la observación (consulta las [reglas de los nodos](./rules)).
- Puedes establecer límites de tráfico diarios y mensuales y un horario de funcionamiento, pausar el nodo en cualquier momento o desinstalarlo (lo que elimina todos los archivos).
- El nodo solo establece conexiones salientes y no escucha en ningún puerto.
- Para dejar de aportar un nodo, desinstálalo primero en el dispositivo y después elimínalo en «Mis nodos», dentro de Mi cuenta. El nodo eliminado desaparece de
  la lista, no recibe más tareas y no puede volver a conectarse; sus créditos pendientes se comprueban como siempre. Para volver a usar un nodo en ese dispositivo, necesitas un token nuevo.

## Actualizaciones automáticas {#automatic-upgrades}

El nodo instala las versiones nuevas automáticamente, tras comprobar su firma. Si «Mis nodos» muestra una actualización fallida o si quieres montar un
directorio propio, consulta [Actualizaciones y permisos de directorios](./upgrades).
