---
aside: false
pageClass: cmt-wide
---
# Reglas de uso y planes

**Puntos** = número de nodos × peso del tipo de prueba. En las pruebas por lotes, el resultado se multiplica por el número de destinos. La página muestra el número de nodos y el costo antes de que inicies la prueba.
Por ejemplo, una prueba de DNS cifrado (DoH, DoT o DoQ) tiene un peso de 2 y cuesta 100 puntos con 50 nodos. Un lote de 3 resolvedores con 50
nodos cuesta 300 puntos.

## Cuota {#quota}

Hay una cuota para la ventana de **5 horas** y otra para la ventana de **7 días**. Si se agota cualquiera de las dos cuotas, se pasa a usar créditos para pruebas (quienes aportan nodos
los obtienen, como se explica en las [reglas y recompensas](../nodes/rules)). El sitio web muestra cuántos puntos quedan en cada ventana y cuándo se restablece la cuota correspondiente. Cada respuesta de la API
incluye `X-Quota-5h-Remaining`, `X-Quota-5h-Reset`, `X-Quota-7d-Remaining` y `X-Quota-7d-Reset`.

## Límites de cada plan {#plans}

Los valores iniciales de la tabla pueden cambiar. `GET /api/v1/usage` devuelve los que se te aplican: tus límites (`limits`) y los puntos que
cuesta cada tipo de prueba por nodo y destino (`points`).

| Plan | Cuota de 5 horas | Cuota de 7 días | Nodos por prueba | Nodos para traceroute/MTR | Pruebas simultáneas | Destinos por lote | Monitores / intervalo mínimo / nodos por monitor | API | Historial |
|---|---|---|---|---|---|---|---|---|---|
| Invitado | 200 | 1000 | 50 | 5 | 1 | sin lotes | sin monitores | no | solo mediante enlaces para compartir, 30 días |
| Miembro | 1000 | 6000 | 200 | 20 | 3 | 20 | 5 / 5 min / 10 | sí | 30 días |
| Colaborador de nodos, nivel 1 (Bronce) | 3000 | 20 000 | todos | 50 | 5 | 50 | 20 / 1 min / 30 | sí | 90 días |
| Colaborador de nodos, nivel 2 (Plata) | 4000 | 27 000 | todos | 50 | 6 | 50 | 30 / 1 min / 30 | sí | 90 días |
| Colaborador de nodos, nivel 3 (Oro) | 6000 | 40 000 | todos | 100 | 8 | 100 | 50 / 1 min / 50 | sí | 180 días |
| Colaborador de nodos, nivel 4 (Platino) | 8000 | 55 000 | todos | 100 | 10 | 100 | 80 / 1 min / 80 | sí | 180 días |
| Colaborador de nodos, nivel 5 (Diamante) | 12 000 | 80 000 | todos | 100 | 15 | 100 | 150 / 1 min / 100 | sí | 180 días |
| Colaborador de nodos, nivel 6 (Maestro) | 16 000 | 110 000 | todos | 100 | 20 | 100 | 200 / 1 min / 100 | sí | 180 días |
| Colaborador de nodos, nivel 7 (Gran maestro) | 24 000 | 160 000 | todos | 100 | 25 | 100 | 250 / 1 min / 100 | sí | 180 días |
| Colaborador de nodos, nivel 8 (Leyenda) | 40 000 | 250 000 | todos | 100 | 30 | 100 | 300 / 1 min / 100 | sí | 180 días |
| VIP 1 | 2000 | 12 000 | 500 | 50 | 5 | 50 | 10 / 5 min / 20 | sí | 90 días |
| VIP 2 | 5000 | 30 000 | todos | 100 | 10 | 100 | 30 / 1 min / 50 | sí | 180 días |
| VIP 3 | 10 000 | 60 000 | todos | 100 | 10 | 100 | 100 / 1 min / 100 | sí | 180 días |

Si cumples los requisitos de varios planes, se aplica el valor más alto para cada apartado.
Cómo se alcanza cada nivel de colaborador se explica en [Niveles, medallas y clasificación](./levels).

**Para proteger los sitios que se prueban**, se permiten por defecto hasta 3000 tareas de nodo por minuto y hasta 600 simultáneas por destino,
independientemente de quién inicie las pruebas. El Ping continuo tiene un límite menor.

**Hosts y puertos distintos**: en una hora, un miembro puede probar hasta 200 hosts distintos (400 en los planes con lotes de 100
objetivos) y un invitado hasta 30. De un mismo host se pueden probar como máximo 10 puertos distintos, sea cual sea el plan. `www.example.com` y `example.com` cuentan
como un solo host, un host probado varias veces en la hora cuenta una vez y los monitores no cuentan. Una prueba que supere el límite no
se inicia; el mensaje indica a partir de cuándo se podrá hacer.

<!-- api-check: on -->
**Comprobaciones de API**: 3 puntos por nodo. Una solicitud que puede modificar datos sale como máximo de 10 nodos y tiene límites propios (consulta [Comprobación de API](./api-check#limits)).
<!-- api-check: end -->
