# Puerta de salida de la Fase 1

Antes de quitar Ray hay que poder responder cuatro preguntas. Las respuestas remiten a la evidencia del repositorio. Al final, las preguntas abiertas para el diseño nativo.

## 1. ¿Qué problema resuelve la aplicación?

Un editor de texto colaborativo en el que cada participante tiene **su propia réplica** del documento. Las ediciones se aplican al instante en la réplica local, se puede seguir escribiendo **sin conexión**, y al reconectar las réplicas intercambian lo que les falta y **acaban con el mismo texto**, sin un servidor central que decida el orden y sin perder ediciones.

La dificultad está en que dos personas editen a la vez el mismo sitio, o sin verse, o que las operaciones lleguen repetidas o en otro orden. El sistema lo resuelve sin coordinación: cada carácter tiene un identificador único, las inserciones se refieren al carácter anterior (no a una posición), los borrados dejan una marca, y aplicar una operación es conmutativo e idempotente.

## 2. ¿Qué comportamiento externo debe sobrevivir al rediseño?

El de [CONTRATO.md](CONTRATO.md), versión 1.6, que no menciona Ray:

- **Operaciones:** listar y leer réplicas, insertar, borrar, desconectar, reconectar, sincronizar, asignar réplica a un cliente, latido de cliente, mover cliente, crear, matar y volver a arrancar réplicas, conexión de otros dispositivos.
- **Garantías:** G1 lectura de la propia escritura; G2 escritura local siempre disponible; G3 convergencia; G4 sin pérdida ni duplicación; G5 idempotencia; G6 dependencia directa; G7 reconciliación al reconectar.
- **Lo que no se promete** (también es contrato): cota de tiempo para converger, consistencia causal completa, orden global, posición del cursor, durabilidad, autenticación.

Los tests de contrato (`tests/test_contract.py`) usan solo la API HTTP y valen contra cualquier implementación que la ofrezca.

**Estado del contrato frente al prototipo:** no hay desviaciones conocidas. El experimento F1 encontró una (el vector de versiones daba por sincronizadas operaciones distintas tras un reinicio, violando G7) y se corrigió; el test de regresión es `tests/test_sync.py::test_a_replica_that_starts_again_does_not_reuse_operation_numbers`. G7 está verificada en pruebas de integración y en F1, no sobre una red real.

## 3. ¿Qué comportamiento viene de mi código y cuál de Ray?

Detalle completo en [DEPENDENCIAS.md](DEPENDENCIAS.md). En resumen:

- **De Ray:** procesos con estado propio (un actor por réplica), llamadas entre ellos, serialización de argumentos, arranque y reparto de procesos, reinicio opcional, y un error cuando se llama a un proceso muerto.
- **Del código propio:** todo lo que hace que el sistema sea un editor que converge: identificadores y reloj de Lamport, desempate de inserciones concurrentes, marcas de borrado, buffer causal, idempotencia, vector de versiones, anti-entropía y gossip, modo desconectado, reconexión, registro de réplicas, identidad de autor, logs estructurados, API y página web.
- **De nadie:** durabilidad, detección de fallos real (el registro no se entera de que un miembro murió), reintentos con semántica, autenticación.

El núcleo (`sequence.py`, `oplog.py`, `ops.py`) no importa Ray y se prueba sin levantar procesos.

## 4. ¿Qué semántica de fallos observé en lugar de suponer?

Todo registrado en [EXPERIMENTOS.md](EXPERIMENTOS.md), con la evidencia completa en `docs/experimentos/`.

| Lo que se observó | Experimento |
|---|---|
| Un `kill -9` a una réplica sin reinicio se detecta al instante (error a los 23 ms) y la réplica no vuelve | F1 |
| Con `max_restarts`, Ray reinicia la réplica y vuelve **vacía**; el primer error tarda 1,4 a 2,0 s | F1 |
| Mientras una réplica está caída, las demás siguen editando y convergiendo | F1 |
| Lo que solo existía en la réplica caída se pierde para siempre (el `!`) | F1 |
| Una réplica reiniciada recupera el documento de las demás por anti-entropía | F1 |
| El registro sigue listando a la réplica muerta; la ronda de gossip anota el fallo y continúa | F1 |
| Con orden de entrega barajado y duplicados, las réplicas convergen y los invariantes se mantienen | F19 |
| 3000 ediciones concurrentes en el mismo sitio, sin errores, convergencia en 0,2 a 0,35 s | W3 |

**Suposiciones que resultaron falsas:**
- *"Reiniciar la réplica y que se ponga al día basta."* No bastaba: la réplica reutilizaba su identidad y su numeración de operaciones, y el sistema daba por sincronizado lo que no lo estaba, sin ningún error visible. Se corrigió con una identidad de autor nueva por arranque.
- *"El experimento mide a la réplica recién reiniciada."* El primer guion de F1 la curaba con una ronda de gossip antes de medirla. Se corrigió el guion.

**Lo que no se observó** (no se debe leer más de lo que hay): fallos en una red real, varias máquinas, pérdida o retardo de mensajes, particiones de red (la desconexión es un interruptor), la caída del propio runtime de Ray, ni el comportamiento con más de tres réplicas. Cada experimento es una sola ejecución.

## Preguntas abiertas para el diseño nativo

### Ya decidido (decisión del 2026-11-25)

- **Cuenta e identidad de autor son cosas distintas.** La cuenta sirve para permisos y para mostrar quién escribió; nunca para numerar operaciones.
- **Identidad de autor por dispositivo, ligada a su estado guardado.** Se mantiene mientras el dispositivo conserve su log y su contador; si los pierde, toma una nueva y recupera el documento de las réplicas.
- **Durabilidad.** Conectado, una edición se confirma solo cuando está guardada en las réplicas. Desconectado, se guarda en el dispositivo. Si se borran los datos locales antes de reconectar, se pierde: límite aceptado, la salvaguarda es la conexión. El contrato nativo debe decirlo.

### Decidido en principio, con detalles por resolver

1. **Qué se persiste y cómo.** Log de operaciones en disco, instantáneas, política de escritura a disco y recuperación al arrancar.
2. **Cuándo se confirma una edición estando conectado.** ¿En cuántas réplicas tiene que estar guardada: una, la mayoría, todas las conectadas? Es el equilibrio entre latencia y durabilidad.
3. **Crecimiento de metadatos.** El vector gana una entrada por cada autor que existió y las marcas de borrado no se eliminan. Compactar con seguridad exige saber que todas las réplicas ya vieron la operación.

### Abiertas

4. **Idempotencia en la API.** `insert` por índice repetido por un cliente insertaría dos veces. ¿Identificadores de petición con deduplicación, o una API basada en ids de carácter en vez de posiciones?
5. **Detección de fallos y membresía.** ¿Latidos, plazos, caducidad de las entradas del registro? ¿Cómo se distingue una réplica lenta de una muerta? ¿Los dispositivos entran y salen dinámicamente?
6. **Quién inicia la sincronización.** Hoy la dirige un hilo externo. En la versión nativa cada nodo debe hacerlo por su cuenta: con quién, cada cuánto, qué hacer si el vecino no responde.
7. **Dónde vive la réplica del cliente.** Reutilizar el mismo núcleo compilado para el navegador, o reescribir el algoritmo en el lado del cliente.
8. **Cursor y presencia.** Mantener el cursor ante cambios remotos exige exponer ids de caracteres a los clientes, lo que cambia el contrato.
9. **Seguridad.** Autenticación, permisos por documento, protección frente a operaciones repetidas.
10. **Cómo se prueban los fallos.** Inyección de pérdida, retardo y partición de red (hoy solo hay interruptor y `kill -9`), y detector de carreras en la concurrencia interna de cada nodo.
11. **Plazos.** Con reinicio automático, el primer error tarda 1,4 a 2,0 s frente a 23 ms sin él. En la versión nativa, ¿qué plazo y qué reintento tiene cada llamada?
12. **Cambios de contrato.** Añadir la garantía de durabilidad y, quizá, ids de petición exige una versión nueva del contrato, justificada en el ADR.
