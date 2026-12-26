# Comprobación de API

Envía una solicitud a tu propia API HTTP desde nuestros nodos y comprueba la respuesta: código de estado, tiempo, encabezados, texto y campos JSON.
Abre la [Comprobación de API](https://www.cloud.me/es/api-check); necesitas una cuenta.

Por ahora, las comprobaciones de API se ejecutan únicamente en nuestros nodos oficiales. Los nodos de la comunidad nunca reciben una. Todavía no se
pueden usar en monitores, pruebas por lotes ni pruebas comparativas.

## Para qué sirve {#use}

- **¿Funciona desde otros lugares?** Que tu API responda en tu equipo no significa que responda en otros sitios. Aquí ves si responde también desde ellos y cuánto tarda.
- **¿Es correcta la respuesta?** Un código de estado 200 dice poco. Una comprobación mira el contenido de la respuesta, por ejemplo si el campo JSON `status` es `ok`.
- **¿Qué reciben los demás después de un cambio?** Repite la misma solicitud tras publicar una versión, cambiar de servidor o añadir una regla al cortafuegos.

No es una prueba de carga: cada nodo envía la solicitud una sola vez.

## Tu primera comprobación {#start}

1. Elige el método e introduce la dirección completa, por ejemplo `https://api.example.com/v1/orders`.
2. Añade lo que necesite la solicitud: encabezados, autenticación (token Bearer, usuario y contraseña o un encabezado propio) y, con POST, PUT, PATCH o DELETE, un cuerpo.
3. Añade comprobaciones si no te basta con que el código de estado esté entre 200 y 399. Esa condición solo se aplica mientras no añadas ninguna.
4. Selecciona **Prueba inicial**. La solicitud sale de un solo nodo.
5. Si la respuesta es la que esperas, elige más nodos en la página del resultado y vuelve a enviarla.

**Pegar cURL** rellena el formulario a partir de un comando que ya tengas. El comando se lee en tu navegador y no se envía a ninguna parte. La página indica lo que
no ha podido trasladar: por ejemplo, un archivo (`-d @order.json`), cuyo contenido debes pegar, o `-k`, porque los certificados se comprueban siempre.

Cada nodo sustituye estos dos nombres en los parámetros de la dirección, en los valores de los encabezados y en el cuerpo:

| Nombre | Se sustituye por |
|---|---|
| <span v-pre>`{{$uuid}}`</span> | un ID distinto en cada nodo, útil por ejemplo como clave de idempotencia |
| <span v-pre>`{{$timestamp}}`</span> | la hora en segundos |

## Comprobaciones {#checks}

| Qué | Condiciones |
|---|---|
| Código de estado | es uno de estos códigos o rangos, como `200,201` o `200-299` |
| Tiempo total | es como máximo de tantos milisegundos |
| Encabezado de respuesta | está presente, es igual a, contiene |
| Texto de la respuesta | contiene, no contiene |
| Campo JSON | está presente, es igual a, es distinto de, contiene, es mayor que, es menor que |

- Un campo JSON se indica con su ruta, como `data.items[0].id`. Una clave que contiene un punto se escribe `["a.b"]`. No se admiten comodines.
- Es el propio nodo quien evalúa la respuesta. Solo mira los primeros 2 MB: si la respuesta es más larga, las comprobaciones de campos JSON no se superan.
- Un nodo supera la prueba cuando hay respuesta y se cumplen todas las comprobaciones.

## Leer el resultado {#result}

| Se muestra | Qué significa |
|---|---|
| Comprobación no superada | El servidor respondió, pero al menos una comprobación no se cumple. El resultado muestra lo que se recibió |
| Solicitud fallida | No hay respuesta: el nombre no se resuelve, la conexión se rechaza o el certificado no es válido para el host |
| Enviada, sin respuesta | Se envió la solicitud completa, pero no llegó ninguna respuesta. Es posible que el servidor la haya ejecutado |
| No se sabe si se envió | El nodo no informó, así que es posible que el servidor haya recibido la solicitud |

En los dos últimos casos, comprueba tu servidor antes de volver a enviar la solicitud.

Solo tú puedes abrir el resultado. El enlace no muestra nada a los demás y el resultado no se puede compartir.

## Solicitudes que pueden modificar datos {#writes}

GET, HEAD y OPTIONS pueden enviarse a cualquier dirección pública. POST, PUT, PATCH y DELETE pueden modificar algo en el servidor, por lo que sus reglas son más estrictas:

- Solo se envían a un dominio que hayas verificado ([más abajo](#domains)), y solo por HTTPS con un certificado válido para el host.
- Cada nodo envía la solicitud una vez como máximo y nunca la repite, ni siquiera tras un error. Con 3 nodos, tu API la recibe 3 veces; por eso la página te pide
  confirmación cuando eliges más de un nodo.
- No se sigue ninguna redirección: la redirección es la respuesta.
- El User-Agent no se puede cambiar. La solicitud lleva además el encabezado `X-CloudMe-Test`. Su valor es el mismo en las solicitudes de todos los nodos de una prueba y aparece en la página del resultado, para que las encuentres en tus registros. No es el ID de la prueba ni sirve para abrir el resultado.

Envíalas solo a un servicio que tengas derecho a usar de este modo y empieza con un nodo, mejor en un entorno de pruebas.

## Verificar un dominio {#domains}

Abre [Mis dominios](https://www.cloud.me/es/account/domains), añade el dominio y elige cómo demostrar que es tuyo:

| | Registro DNS | Archivo en el sitio web |
|---|---|---|
| Dónde | Registro TXT `_cloudme-test-verify.<dominio>` | `https://<host>/.well-known/cloudme-test-verify.txt` |
| Contenido | `cmt-verify=<token>` | solo el token |
| Abarca | el dominio y todos los nombres por debajo de él | únicamente este host, en el puerto 443 |

La página muestra tu token. Después selecciona **Verificar**. Un registro DNS nuevo puede tardar unos minutos en ser visible.

- Cada cuenta tiene su propio token, así que varias personas pueden verificar el mismo dominio.
- El archivo debe estar disponible por HTTPS y sin redirecciones. Lo leemos con el User-Agent `CloudMeTest-verify` desde direcciones que cambian: el cortafuegos debe dejarlo pasar.
- Se rechazan los nombres bajo los que cualquiera puede obtener uno, como `com.cn` o `github.io`. Tu propio nombre por debajo de ellos sí vale.
- Si el propietario de un dominio nos ha pedido [que no se pruebe](../webmasters), sigue excluido aunque lo hayas verificado.
- El inicio de una respuesta solo se puede conservar si el dominio está verificado, también con GET.

### No quites el registro ni el archivo {#proof}

Lo buscamos una vez al día.

- **Ya no está**: desde ese momento se rechazan las solicitudes que pueden modificar datos. Vuelve a ponerlo y selecciona **Verificar**. Si falta 3 días seguidos, el dominio se suspende y te avisamos por correo.
- **No podemos saberlo**, porque tu DNS o tu sitio web no responde: de momento no cambia nada. Pero, para enviar una solicitud que puede modificar datos, tenemos que haber visto el registro o el archivo en las
  últimas 48 horas. Si hace más tiempo, lo buscamos de nuevo en ese instante. Si lo encontramos, la solicitud sale; si no, se rechaza y puedes intentarlo otra vez cuando tu DNS o tu sitio web responda. Tras 7 días sin una
  respuesta clara, el dominio se suspende.

Las demás pruebas del dominio no se ven afectadas.

## Límites {#limits}

| Qué | Límite |
|---|---|
| Puntos | 3 por nodo |
| Nodos | 1, salvo que elijas más, hasta el número de tu [plan](./limits); como máximo 10 en una solicitud que puede modificar datos |
| Pruebas que pueden modificar datos | 10 por minuto en cada cuenta |
| Solicitudes que pueden modificar datos | 30 por minuto a un mismo dominio con todos los nombres por debajo de él, sumando todas las cuentas |
| Dirección | 2048 caracteres |
| Encabezados | 20, con valores de hasta 1024 caracteres |
| Cuerpo | 16 KB |
| Comprobaciones | 10 |
| Tiempo de espera | De 1 a 30 segundos; 10 si no lo cambias |
| Redirecciones | Ninguna, salvo que las permitas; como máximo 5, solo dentro del dominio de la dirección y nunca de HTTPS a HTTP |
| Dominios verificados | 20 por cuenta |

Algunos encabezados no se pueden fijar: `Host`, los que se refieren a la conexión y los que llevan a otro host, ruta o método distintos de los que elegiste.

## Qué se guarda y durante cuánto tiempo {#kept}

| Qué | Cuánto tiempo |
|---|---|
| Lo que envías: ruta y parámetros de la dirección, valores de los encabezados, autenticación, cuerpo y lo que buscan tus comprobaciones | cifrado, hasta 24 horas después de terminar la prueba |
| Lo que responden los servidores: valores de los encabezados, redirecciones, valores encontrados por tus comprobaciones e inicio del texto | cifrado, 7 días |
| Todo lo demás: método, host, nombres de los encabezados, códigos de estado, tiempos y si se superaron las comprobaciones | como en tus demás pruebas |

- El inicio del texto solo se devuelve si activas **Conservar el inicio de la respuesta**: hasta 4 KB por nodo.
- Además, una copia sin cifrar de la respuesta permanece hasta 24 horas en una cola interna. Las copias de seguridad cifradas de las bases de datos conservan las copias cifradas entre 5 y 6 semanas más, aproximadamente.
- Durante 24 horas puedes repetir la prueba sin volver a rellenarla. Después tendrás que completar la dirección e introducir de nuevo los valores de los encabezados, la autenticación, el cuerpo y los valores esperados.
- En el resultado, los valores de los encabezados, la autenticación, el cuerpo y los valores de los parámetros de la dirección aparecen como `***`. Tu navegador tampoco los guarda, así que desaparecen al recargar la página.

Lo mejor es usar una clave creada para las pruebas, con los mínimos permisos posibles.

## Con la API {#api}

Una [clave de API](../api/) con el permiso «Ejecutar pruebas» puede iniciar una comprobación de API. La dirección es el único destino y todo lo demás va en `api`:

```sh
curl https://www.cloud.me/api/v1/tests \
  -H "Authorization: Bearer $CMT_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
    "kind": "api",
    "targets": ["https://api.example.com/v1/health"],
    "api": {
      "method": "GET",
      "checks": [
        {"type": "status", "op": "in", "want": "200"},
        {"type": "json", "name": "status", "op": "eq", "want": "ok"}
      ]
    }
  }'
```

Todos los campos y los motivos de rechazo están en la referencia: [Iniciar una prueba](../api/tests#create-test). Los dominios solo se verifican en el sitio web; con una clave puedes
[ver la lista](../api/account#list-domains). Lo que respondieron los servidores solo se entrega a las claves con el permiso «Ejecutar pruebas»: una clave de solo lectura
ve los códigos de estado, los tiempos y si se superaron las comprobaciones. Con el encabezado `Idempotency-Key`, una solicitud enviada dos veces por error inicia una sola prueba.
