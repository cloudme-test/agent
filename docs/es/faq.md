# Preguntas frecuentes

**¿Por qué algunos nodos muestran «Tiempo de espera agotado»?** No respondieron dentro del plazo (tiempo de espera por nodo + 15 segundos). No se descuentan puntos por los nodos que agotan el tiempo de espera.

**¿Por qué se ocultan las direcciones IP de los nodos?** Para proteger a los voluntarios que operan los nodos. Los resultados solo muestran la región, la red y el tipo de red.

**¿Los motores de búsqueda indexan las pruebas?** No. Las páginas de resultados incluyen `noindex` y solo se pueden abrir mediante su enlace.

**¿Cómo pruebo IPv6?** Ping, traceroute y MTR usan IPv4 de forma predeterminada. Elige IPv6 en los parámetros o usa «Preparación para IPv6».

**Se me agotó la cuota.** Espera a que se reinicie la ventana o usa créditos para pruebas. Si operas un nodo, obtienes créditos.

**¿La API requiere verificación en dos pasos?** No. Puedes crear hasta 5 claves de API en Mi cuenta y restringirlas por alcance y por IP de origen.

**¿En qué se diferencian DoH y DoT?** Ambos transportan consultas DNS convencionales dentro de una conexión TLS, por lo que las redes intermedias
no pueden leerlas ni modificarlas sin que se detecte el cambio. DoT (DNS sobre TLS) tiene su propio puerto, el 853, lo que facilita que una red lo identifique y lo bloquee.
DoH (DNS sobre HTTPS) envía las consultas como solicitudes HTTPS, normalmente por el puerto 443 junto con el tráfico web. Probar ambos permite saber
cuál funciona en cada lugar.

**¿Por qué una prueba de DNS cifrado muestra una primera consulta y otras que reutilizan la conexión?** La primera consulta incluye el establecimiento de la
conexión y la negociación de TLS. Indica cuánto tarda una consulta si el cliente tiene que conectarse primero. Las consultas posteriores se hacen
sobre la conexión ya abierta y muestran cuánto tarda cada consulta cuando el cliente mantiene abierta la conexión.

**¿Qué significan «Bloqueado», «Interceptado» y «Filtrado por el resolvedor»?** Si aparece «Bloqueado», no se puede acceder al resolvedor desde
la red de ese nodo, aunque otros nodos sí pudieron hacerlo. Si aparece «Interceptado», algo entre el nodo y el resolvedor respondió a la solicitud de
conexión TLS con otro certificado. Si aparece «Filtrado por el resolvedor», el propio resolvedor retuvo o modificó la respuesta según
su propia política.
Consulta [DNS cifrado](./guide/tools#encrypted-dns).

**¿Qué es la recursión completa?** Cada nodo consulta un nombre de dominio de un solo uso, por lo que la respuesta no puede proceder de una caché. Así mides todo el proceso
de resolución y ves de dónde salen las consultas del resolvedor. Del origen solo se muestran la red y la ubicación.

**No quiero que se pruebe mi sitio web.** Consulta [Administradores de sitios web](./webmasters).
