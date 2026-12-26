# Administradores de sitios web: identificar y bloquear

## Identificar {#identify}

Todas las solicitudes que Cloud.me Test envía en las pruebas HTTP incluyen este identificador en el encabezado User-Agent.

```txt
CloudMeTest/<version> (+https://www.cloud.me/bot)
```

El User-Agent que especifique el usuario solo se añade al final y nunca sustituye a este identificador. Las solicitudes
proceden de nodos de voluntarios y de nodos oficiales repartidos por muchos lugares, por lo que no hay una lista fija de direcciones IP.

<!-- api-check: off -->
Solo se envían solicitudes cuando un usuario inicia una prueba o cuando se ejecuta un monitor configurado por un usuario. Los nodos nunca
rastrean páginas por su cuenta ni devuelven su contenido. Las pruebas HTTP solo usan GET o HEAD, siguen un máximo de 5 redirecciones,
descargan un máximo de 2 MB del cuerpo de la respuesta y nunca envían formularios.
<!-- api-check: end -->
<!-- api-check: on -->
Solo se envían solicitudes cuando un usuario inicia una prueba o cuando se ejecuta un monitor configurado por un usuario. Los nodos nunca
rastrean páginas por su cuenta. Las pruebas HTTP solo usan GET o HEAD, siguen un máximo de 5 redirecciones, descargan un máximo de 2 MB del
cuerpo de la respuesta, nunca envían formularios y no devuelven el contenido de las páginas.

En una **comprobación de API**, un miembro puede enviar una solicitud propia, únicamente desde nuestros nodos oficiales. A un dominio que no ha verificado
solo puede enviar GET, HEAD u OPTIONS sin cuerpo. En ese caso, del texto de la respuesta solo se devuelven los valores de los campos JSON que comprueba el miembro, con un máximo de 256 bytes cada uno.
De un dominio que el miembro ha verificado también se devuelven, si lo solicita, los primeros 4 KB del texto de cada respuesta; se conservan durante 7 días y solo ese miembro puede verlos.
POST, PUT, PATCH y DELETE solo se envían a un dominio que el miembro ha verificado, con un registro TXT en `_cloudme-test-verify.<dominio>` o un archivo
en `/.well-known/cloudme-test-verify.txt`, y solo por HTTPS. El User-Agent de estas solicitudes es siempre el nuestro, sin cambios, y llevan el encabezado
`X-CloudMe-Test`, cuyo valor es el mismo en todas las solicitudes de una prueba: si nos escribes, indícalo y podremos encontrar la prueba. Una solicitud para que no se pruebe un dominio también abarca las comprobaciones de API, aunque un miembro haya verificado el dominio.
<!-- api-check: end -->

<!-- assistants: on -->
**Asistentes de IA**: un miembro también puede hacer que un asistente de IA inicie pruebas. Son iguales que las demás pruebas, tienen los mismos límites y una solicitud de exclusión también las incluye.
<!-- assistants: end -->

Las pruebas de DNS cifrado consultan el **resolvedor DNS** que indique el usuario, como lo haría cualquier cliente DNS.
Por HTTPS (DoH), cada consulta incluye el mismo User-Agent, ya se envíe mediante un `POST` con `application/dns-message`,
un `GET` con `?dns=` o, para los resolvedores con una API JSON, un `GET` con `?name=` y `?type=`. Cada prueba envía como máximo
5 consultas en una sola conexión y nunca sigue redirecciones. El DNS sobre TLS (DoT, por TCP) y el DNS sobre QUIC (DoQ, por UDP), en el puerto 853
salvo que el usuario indique otro, no incluyen User-Agent, al igual que Ping, TCPing y traceroute.

Una **comprobación TLS** realiza como máximo seis negociaciones TLS con el servidor (una en la que ofrece las versiones de TLS 1.0
a 1.3 y luego una por cada versión restante) y no envía datos a través de ellas. Sin STARTTLS, también envía una solicitud `HEAD /`
con el User-Agent indicado arriba y nunca sigue redirecciones. Los servidores de correo se comprueban con STARTTLS únicamente desde
nuestros nodos oficiales. El nodo envía `EHLO www.cloud.me` (en IMAP y POP3, los comandos de consulta de capacidades y de STARTTLS).
Nunca envía `MAIL FROM` ni `RCPT TO` ni inicia sesión. Cierra la conexión inmediatamente después de la negociación y nunca usa el
puerto 25. Una solicitud para que no se pruebe un dominio también abarca estas comprobaciones.

## Bloquear {#block}

- **En tu servidor**, rechaza las solicitudes cuyo User-Agent contenga `CloudMeTest/`, como en el siguiente ejemplo para nginx.

  ```nginx
  if ($http_user_agent ~ "CloudMeTest/") { return 403; }
  ```

- Para **solicitar que no se pruebe tu dominio**, demuestra que te pertenece mediante un registro TXT de DNS `_cloudme-test.<your domain>`
  o un archivo en `/.well-known/cloudme-test.txt` y luego presenta la solicitud en
  [Solicitar la exclusión de las pruebas](https://www.cloud.me/es/optout). Una vez aprobada la solicitud, se puede
  excluir el dominio por completo o limitar la frecuencia con que se prueba. En el caso de un resolvedor, la solicitud también
  abarca DoT y DoQ, que no incluyen User-Agent. Se aplica a las pruebas de DNS cifrado cuya URL de DoH o cuyo host de DoT o DoQ esté en ese dominio.
  También se aplica a los nombres solicitados en las pruebas. Una prueba de DNS cifrado no puede consultar un nombre bajo un dominio excluido.

## Nuestros propios límites {#our-own-limits}

Independientemente de quién inicie las pruebas, cada destino recibe de forma predeterminada un máximo de 3000 tareas de nodo
por minuto y 600 simultáneas. El límite para Ping continuo es menor; el de algunos sitios grandes y el de los dominios de prueba de los proveedores de CDN es mayor. En las pruebas de DNS cifrado, el destino es el host del resolvedor.

## Denunciar abusos {#report-abuse}

Si crees que alguien usa Cloud.me Test para atacar o acosar tu sitio web, escribe a abuse@cloud.me e indica el destino, la hora
(con la zona horaria) y el User-Agent de las solicitudes.
