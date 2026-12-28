# Actualizaciones y permisos de directorios

El nodo descarga las versiones nuevas, comprueba su firma y las instala automáticamente. Solo inicia un programa actualizado si cada
directorio de la ruta, desde el directorio raíz hasta el de actualización, pertenece a root o al usuario del nodo y carece de permisos
de escritura para su grupo y para otros usuarios (como excepción, un directorio por encima del de actualización puede pertenecer a root
y tener activado el bit pegajoso, como `/tmp`). Si estas condiciones no se cumplen, el nodo sigue ejecutando la versión actual sin instalar
ni iniciar la nueva. En «Mis nodos», dentro de Mi cuenta, la actualización figura como fallida. `cloudme-test-agent status` muestra
`unsafe_bin_dir` (`download_failed` en versiones anteriores) y el registro identifica el directorio inseguro.

## Qué necesita cada método de instalación {#directories}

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
<!-- macos: on -->
- En **macOS**, el directorio de actualización es `/private/var/db/cloudme-test/bin` y pertenece a la cuenta propia del nodo, sin que tengas que
  intervenir. No cambies el propietario ni los permisos de `/private/var/db/cloudme-test`.
<!-- macos: end -->
- En **OpenWrt**, el script de inicio crea `/tmp/cloudme-test` y asigna su propiedad al usuario `cloudme-test` sin que tengas que intervenir.
- En **Android**, el directorio de actualización es `/data/adb/cloudme-test/bin` y el nodo se ejecuta como root. Por la configuración
  predeterminada del sistema, `/data` pertenece al usuario `system` (uid 1000) y tiene permiso de escritura para su grupo (0771). El nodo
  permite ese acceso de escritura del grupo solo en ese directorio. Sigue rechazando directorios en los que puedan escribir otros usuarios
  y comprueba cada directorio por debajo de `/data` como se describe arriba.

## Paquetes deb / rpm {#packages}

Si instalas el agente mediante un paquete, también se actualiza automáticamente y comprueba las firmas. Descarga las nuevas versiones
en `/var/lib/cloudme-test/bin` y las ejecuta desde allí, sin usar apt / dnf. En este caso también debes montar `/var/lib` sin `noexec`. Una
actualización del paquete con apt / dnf sustituye `/usr/bin/cloudme-test-agent`. El agente inicia la más reciente de las dos versiones.

<!-- macos: on -->
## macOS: qué requiere una nueva instalación {#macos-install-again}

Una actualización sustituye el programa que ejecuta el nodo, pero no el que el instalador ha puesto en `/Library/cloudme-test/bin`, que solo puede cambiar un
administrador. Por eso, en un Mac instalado con la versión 2.2.0, tres novedades de la versión 2.3.0 solo llegan cuando [vuelves a ejecutar el instalador](./install#macos-install),
sin token. El nodo y sus ajustes se conservan.

- La opción [`--real-line`](./macos#real-line).
- Una versión nueva no se inicia mientras no se pueda registrar su inicio porque el disco está lleno; entretanto sigue funcionando la anterior. Con la instalación
  antigua, una versión nueva defectuosa puede dejar el nodo sin conexión hasta que vuelva a haber espacio en el disco.
- El comando `/Library/cloudme-test/bin/cloudme-test-agent`: `status` indica cuándo el programa no está en ejecución, y `run` se niega a iniciarse como root.

Todo lo demás llega con la actualización.
<!-- macos: end -->

## OpenWrt 21.02: qué llega solo con el paquete {#openwrt-package}

Una actualización sustituye el programa que ejecuta el nodo, pero no el paquete de OpenWrt con el que se instaló, y el script de inicio forma parte de ese paquete. Por eso, en OpenWrt 21.02, un [router que lleva mucho tiempo sin reiniciarse](./install#openwrt-install) necesita el paquete de la versión 2.4.1 o posterior. Para ver qué paquete está instalado:

```sh
opkg list-installed | grep cloudme-test
```

Para actualizarlo, vuelve a ejecutar el instalador, sin token. Si el router lleva más de 24 días sin reiniciarse, reinícialo primero; de lo contrario, mientras el nodo esté en ejecución, el instalador no cambia nada y lo indica.

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh
```

Si has instalado la página de configuración de LuCI, ejecútalo con `--luci`, que también actualiza esa página:

```sh
wget -qO- https://www.cloud.me/dl/openwrt/install.sh | sh -s -- --luci
```

El nodo conserva su identidad y sus ajustes y solo está sin conexión unos segundos. Si opkg avisa de que el archivo de configuración `/etc/config/cloudme-test` es diferente, no es un error: tus ajustes no cambian.

## Si una versión tiene un problema {#rollback}

Si una versión presenta un problema, solo podemos revertir la actualización en los nodos que la instalaron hace menos de 7 días. Para los
demás, publicamos una nueva versión corregida que los nodos instalan como de costumbre.

Un router OpenWrt que descarga el programa en memoria en cada arranque vuelve a descargar la versión anterior. La conserva también después
de reiniciarse, hasta que publiquemos una versión corregida o pasen esos 7 días.
