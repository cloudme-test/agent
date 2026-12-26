# Niveles, medallas y clasificación

Cuanto más aportan tus nodos, más alto es tu nivel de colaborador. Hay ocho niveles, además de medallas y una clasificación pública de la comunidad.
En la página [Nivel de colaborador](https://www.cloud.me/es/account/level) puedes ver tu nivel, tu puntuación y qué viene después.

## Los niveles {#levels}

| Nivel | Requisito | Recompensa única | Visibilidad |
|---|---|---|---|
| Nivel 1 · Bronce | Un nodo que haya superado la observación y esté en línea al menos el 90 % de los últimos 7 días | — | Puedes participar en la clasificación de la comunidad |
| Nivel 2 · Plata | Puntuación 60 | 500 créditos para pruebas | — |
| Nivel 3 · Oro | Puntuación 150 | 1500 créditos para pruebas | Un enlace personal en la clasificación |
| Nivel 4 · Platino | Puntuación 400 | 4000 créditos para pruebas | Tu alias puede aparecer en la página de inicio, primero los niveles más altos |
| Nivel 5 · Diamante | Puntuación 1000 | 10 000 créditos para pruebas | Un estilo propio en la clasificación |
| Nivel 6 · Maestro | Puntuación 2000 | 20 000 créditos para pruebas | Tu enlace en el alias cuando aparece en la página de inicio |
| Nivel 7 · Gran maestro | Puntuación 4000 | 40 000 créditos para pruebas | Agradecimiento en la página «Sobre nosotros» |
| Nivel 8 · Leyenda | Puntuación 8000 | 80 000 créditos para pruebas | Tu alias en el salón de la fama, aunque después bajes de nivel |

La cuota, las pruebas y los monitores de cada nivel están en las [reglas de uso](./limits).

La recompensa se paga la primera vez que alcanzas un nivel, por cada nivel que superas, y caduca a los 180 días, como los demás créditos para pruebas.
Lo que se muestra requiere participar en la clasificación (ver más abajo). Si bajas de nivel, se aplica lo del nivel inferior; solo se conserva el salón de la fama.

## Cómo se calcula la puntuación {#score}

**La puntuación** es la suma de lo que aportan tus nodos en los últimos 30 días. La de un nodo son sus días en línea que cuentan, divididos entre el 90 % (como máximo 30),
por el factor de su tipo. Por eso bastan 27 días en línea para la puntuación máxima, y un reinicio de vez en cuando no influye.

| Tipo de nodo | Factor | Puntuación máxima |
|---|---|---|
| Centro de datos | 1 | 30 |
| Banda ancha residencial | 1,5 | 45 |
| Red móvil | 2 | 60 |

Un teléfono cambia entre Wi-Fi y datos móviles: cada hora cuenta según la red en la que estaba.

**Qué no cuenta**:

- Las horas con una fiabilidad inferior a 80 y aquellas cuyos créditos están retenidos o se retiraron.
- El período de observación de un nodo nuevo. Cuando lo supera, se suman sus horas.
- Cada día, más de 2 nodos de centro de datos de la misma red (número de AS) en el mismo país y más de 2 nodos de la misma subred (IPv4 /24, IPv6 /48).
  Cuentan los de mayor puntuación ese día.
- Los días de un nodo cuya subred (IPv4 /24, IPv6 /48) contó para otra cuenta en los 90 días anteriores. Si dos cuentas están en la misma subred, la conserva
  la que contó primero. Por eso, los nodos que vuelves a instalar con otra cuenta empiezan a contar en ella al cabo de 90 días.
  Las redes móviles quedan excluidas de esta regla, porque un operador pone a desconocidos detrás de las mismas direcciones. Un teléfono con Wi-Fi está en la red de esa Wi-Fi.

Un nodo que eliminaste sigue contando por los días que estuvo en línea dentro de esos 30 días. La escasez de nodos en un lugar y la bonificación por IPv6 solo influyen en los créditos,
no en la puntuación.

La regla sobre otras cuentas solo afecta a la puntuación, no a los créditos que genera un nodo. Si te quedaste con el nodo de otra persona, o si en tu centro de datos hay un nodo ajeno en la
misma subred, escríbenos desde la [página de contacto](https://www.cloud.me/es/contact) y lo revisaremos.

**Subir y bajar**: el nivel se calcula una vez al día (UTC). En cuanto tu puntuación alcanza la de un nivel superior, subes en la siguiente comprobación, incluso varios niveles a la vez.
Si no llega a la de tu nivel, te avisamos por correo el primer día; tras 7 días seguidos, bajas un nivel.

## Medallas {#medals}

| Medalla | Por qué se concede | Grados |
|---|---|---|
| Constancia | Días seguidos aportando | 30 días · 100 días · 1 año · 3 años |
| Mes perfecto | Meses completos en línea | 1 mes · 3 meses · 12 meses |
| Alcance | Países y regiones con nodos | 3 países y regiones · 10 países y regiones · 20 países y regiones · 50 países y regiones |
| Pruebas realizadas | Total de pruebas hechas para otras personas | 10 000 pruebas · 100 000 pruebas · 1 000 000 pruebas · 10 000 000 pruebas |
| Pionero | Lugares cubiertos donde faltaban nodos | 1 lugar · 3 lugares · 10 lugares |
| Guía | Anfitriones invitados que cumplieron los requisitos | 1 anfitrión · 5 anfitriones · 20 anfitriones |
| Todas las redes | Nodos en centro de datos, banda ancha residencial y red móvil | — |
| Doble pila | Un mismo nodo con IPv4 e IPv6 | — |
| Nodo móvil | Un nodo en un teléfono | — |
| Primer nodo | El primer nodo empezó a aportar | — |
| Colaborador fundador | Uno de los primeros colaboradores de nodos | — |
| Colaborador anual | Aportó suficientes días ese año | — |
| Código abierto | Contribuyó al software de nodos de código abierto | — |
| Seguridad | Ayudó a hacer más seguro el servicio | — |

Las medallas se calculan una vez al día, junto con el nivel. Conservas una medalla aunque un nodo se desconecte o lo elimines; si se confirma un fraude, se retiran todas.

- Un día cuenta para los días seguidos si uno de tus nodos estuvo en línea y contó al menos 12 horas. Un día perdido no rompe la serie; dos seguidos, sí.
- Un mes cuenta si un nodo estuvo en línea y contó el 99,5 % del mes (UTC).
- Los países, las regiones y los tipos de red son los de los últimos 30 días.
- Los primeros 100 colaboradores de nodos tienen un número.
- La medalla anual requiere 180 días de aportación en el año; en 2026, el primer año, basta con haber aportado.
- Los administradores conceden las medallas de código abierto y de seguridad, con un motivo.

## La clasificación {#ranking}

La página [Colaboradores de la comunidad](https://www.cloud.me/es/thanks) tiene tres clasificaciones: los últimos 30 días (la misma puntuación que tu nivel), el total histórico y los nuevos
(los primeros 90 días desde la primera aportación). Cada una muestra hasta 100 colaboradores. Con la misma puntuación se comparte el puesto. Se actualizan una vez al día.

Mientras participen menos de 5 colaboradores, la página los muestra sin puestos.

## Qué ven los demás {#public}

Nada tuyo es público hasta que lo eliges en la [configuración de la cuenta](https://www.cloud.me/es/account/settings):

- **Nada**: tu nombre no aparece en ninguna parte. Solo tú ves tu puesto, en la página de tu nivel.
- **Alias y regiones**: la página te da las gracias por tu alias, sin nivel, puntuación ni medallas. La página para anfitriones muestra también los lugares de tus nodos, hasta la ciudad.
- **Unirme a la clasificación de la comunidad**: alias, nivel, puntuación, puesto, medallas y los lugares de tus nodos, hasta la ciudad. Eliges hasta tres medallas para mostrar junto a tu alias.

A partir del nivel 3 puedes añadir un enlace personal (https). Aparece cuando un administrador lo aprueba, y solo se muestra el dominio.

Tu correo electrónico, tu número de cuenta y las direcciones IP nunca se muestran. Como las dos opciones públicas muestran los lugares de tus nodos, otras personas podrían deducir qué nodos de la lista pública son tuyos; si no quieres eso, elige **Nada**. Puedes salir de la clasificación cuando quieras; se aplica en un minuto.
