# Reglas de uso y planes

**Puntos** = número de nodos × peso del tipo de prueba. En las pruebas por lotes, el resultado se multiplica por el número de destinos. La página muestra el costo antes de que inicies la prueba.
Por ejemplo, una prueba de DNS cifrado (DoH o DoT) tiene un peso de 2 y cuesta 100 puntos con 50 nodos. Un lote de 3 resolvedores con 50
nodos cuesta 300 puntos.

Hay una cuota para la ventana de **5 horas** y otra para la ventana de **7 días**. Si se agota cualquiera de las dos cuotas, se pasa a usar créditos para pruebas (quienes aportan nodos
los obtienen, como se explica en las [reglas y recompensas](../nodes/rules)). El sitio web muestra cuántos puntos quedan en cada ventana y cuándo se restablece la cuota correspondiente. Cada respuesta de la API
incluye `X-Quota-5h-Remaining`, `X-Quota-5h-Reset`, `X-Quota-7d-Remaining` y `X-Quota-7d-Reset`.

Los valores iniciales de la tabla pueden cambiar. Los valores vigentes se muestran en el sitio web.

| Plan | Cuota de 5 horas | Cuota de 7 días | Nodos por prueba | Nodos para traceroute/MTR | Pruebas simultáneas | Destinos por lote | Monitores / intervalo mínimo / nodos por monitor | API | Historial |
|---|---|---|---|---|---|---|---|---|---|
| Invitado | 200 | 1000 | 50 | 5 | 1 | sin lotes | sin monitores | no | solo mediante enlaces para compartir, 30 días |
| Miembro | 1000 | 6000 | 200 | 20 | 3 | 20 | 5 / 5 min / 10 | sí | 30 días |
| Colaborador de nodos | 3000 | 20 000 | todos | 50 | 5 | 50 | 20 / 1 min / 30 | sí | 90 días |
| VIP 1 | 2000 | 12 000 | 500 | 50 | 5 | 50 | 10 / 5 min / 20 | sí | 90 días |
| VIP 2 | 5000 | 30 000 | todos | 100 | 10 | 100 | 30 / 1 min / 50 | sí | 180 días |
| VIP 3 | 10 000 | 60 000 | todos | 100 | 10 | 100 | 100 / 1 min / 100 | sí | 180 días |

Si cumples los requisitos de varios planes, se aplica el valor más alto para cada apartado.

**Para proteger los sitios que se prueban**, se permiten por defecto hasta 3000 tareas de nodo por minuto y hasta 600 simultáneas por destino,
independientemente de quién inicie las pruebas. El Ping continuo tiene un límite menor.
