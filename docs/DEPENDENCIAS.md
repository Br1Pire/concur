# Mapa de dependencias del middleware

Para cada requisito distribuido del sistema: quién lo provee hoy, con qué mecanismo, y qué pregunta abre para el rediseño nativo (Fase 2, sin Ray).

- **Quién:** **Ray** (lo aporta Ray), **Propio** (lógica de este repositorio) o **Nadie** (no existe en el prototipo).
- **Evidencia:** *observado* si lo vimos en un experimento (ver [EXPERIMENTOS.md](EXPERIMENTOS.md)); *curso* si es lo que dice el material de clase y no se probó aquí.

El diagrama de componentes está en [ARQUITECTURA.md](ARQUITECTURA.md) y el comportamiento externo que debe sobrevivir al rediseño, en [CONTRATO.md](CONTRATO.md).

## Mapa

| Requisito | Quién | Mecanismo en la Fase 1 | Evidencia | Pregunta para el rediseño nativo |
|---|---|---|---|---|
| Ejecución remota | Ray | Llamada a un método de un actor y espera del resultado | observado | ¿Qué protocolo explícito entre nodos (mensajes, errores, plazos)? ¿Qué plazo tiene cada llamada y qué ocurre al vencer? |
| Nodo con estado | Ray | Cada réplica es un actor: un proceso con su estado en memoria | observado | ¿Qué proceso posee el estado y cómo se recupera? (ver durabilidad) |
| Concurrencia dentro de un nodo | Ray | Un actor atiende una llamada cada vez, así que `Sequence` y `OpLog` no necesitan cerrojos | curso | ¿Qué sincronización interna hace falta cuando varias peticiones llegan a la vez? ¿Cómo se comprueba que no hay carreras? |
| Arranque y reparto de procesos | Ray | `ray.init` y la creación de actores; Ray decide dónde corre cada proceso | observado | ¿Cómo se lanzan, configuran y paran los nodos? ¿Qué puertos y direcciones usan? |
| Serialización | Ray | Argumentos y resultados de las llamadas viajan serializados por Ray | observado | ¿Qué formato de mensaje, y cómo evoluciona sin romper a nodos con versiones distintas? |
| Descubrimiento y membresía | Propio (con referencias de Ray) | `Registry`: nombre → referencia al actor. La referencia sigue valiendo si Ray reinicia el actor | observado | ¿Registro central, lista estática, gossip? ¿Cómo se anuncia un nodo y cómo se retira? |
| Detección de fallos | Ray, parcial | Ray devuelve un error al llamar a un actor muerto; nada actualiza el registro | observado | ¿Cómo se detecta un fallo (latidos, plazos) y cómo se distingue lento de muerto? ¿Leases para caducar entradas del registro? |
| Reinicio tras fallo | Ray | `max_restarts`: Ray crea otro proceso y vuelve a ejecutar el constructor (sin reinicio por defecto) | observado | ¿Quién reinicia los nodos? ¿Con qué estado vuelven? |
| Reintentos | Nadie | Ray, con la configuración por defecto, no reintenta la llamada que coincide con la caída; la falla | observado | ¿Cuál es la semántica real de reintento de `insert` y `delete` en la API? Hoy una petición `insert` repetida por el cliente insertaría dos veces: ¿hace falta un identificador de petición para deduplicar? |
| Identidad de autor | Propio | `name` estable e identidad `name-<aleatorio>` nueva en cada arranque (`replica.py`) | observado (F1) | Cuenta de usuario distinta de identidad de autor; identidad por dispositivo, ligada a su estado guardado; nueva si se pierde (decisión del 2026-11-25) |
| Ordenación y causalidad entre réplicas | Propio | Ids con reloj de Lamport, desempate por id, buffer de operaciones hasta que llegue su causa | observado | Se traslada tal cual; ¿cómo se prueba con el detector de carreras y con inyección de fallos? |
| Replicación y convergencia | Propio | CRDT de secuencia con borrado por marcas (`sequence.py`); aplicar es conmutativo e idempotente | observado | Se traslada tal cual; ¿cuándo se compactan las marcas de borrado y las entradas del vector? |
| Diseminación y reconciliación | Propio | Vector de versiones y anti-entropía, ronda de gossip dirigida desde fuera de las réplicas (`sync.py`) | observado | ¿Cómo inicia cada nodo su propia sincronización, sin un proceso externo que las coordine? ¿Cada cuánto y con quién? |
| Modo desconectado | Propio | Interruptor en la réplica; lo recibido estando desconectada se descarta y se reclama luego por vector | observado | ¿Cómo se simula y se prueba una partición real (pérdida y retardo de mensajes)? |
| Estado durable | Nadie | El estado vive en la memoria del proceso; el log JSON no se usa para recuperar | observado (F1: el `!` se pierde) | **Conectado:** una edición se confirma solo si está guardada en las réplicas. **Desconectado:** se guarda en el dispositivo y, si se borra antes de reconectar, se pierde (límite aceptado). ¿Qué se persiste y cómo se recupera al arrancar? |
| Monitoreo y evidencia | Propio, con salida de Ray | Log JSON por réplica con id estable de operación; Ray escribe su propio aviso cuando muere un proceso | observado | ¿Qué evidencia debe exponer cada nodo (logs estructurados, métricas, trazas) para reconstruir una historia? |
| Seguridad | Nadie | La API no autentica y solo escucha en la máquina local | curso | ¿Modelo de confianza? ¿Quién puede leer y editar qué documento? ¿Cómo se protegen las operaciones repetidas? |
| Ejecución local y reproducible | Ray | Un clúster local de Ray arrancado por `ray.init` | observado | ¿Qué hace falta para que todo corra en una máquina con un solo comando, sin dependencias externas? |

## Qué hace Ray por nosotros, en una frase

Ray aporta **procesos con estado, llamadas entre ellos, serialización, arranque, reinicio opcional y un error cuando un proceso muere.** Todo lo que hace que el sistema sea un editor colaborativo que converge (identidad, orden, replicación, sincronización, desconexión) es código propio. Y lo que haría que fuese un servicio fiable (durabilidad, detección de fallos real, retiro de miembros muertos, reintentos con semántica, seguridad) **no lo tiene ni Ray ni nosotros** en la Fase 1.

## Qué se traslada y qué hay que construir

| Se traslada casi tal cual a Go | Hay que construir en la versión nativa |
|---|---|
| El modelo de datos (ids, desempate, marcas de borrado, buffer causal) y sus tests de permutaciones | Un protocolo de red entre nodos, con plazos y errores definidos |
| El `OpLog` y el vector de versiones | Persistencia local del log y recuperación al arrancar |
| La lógica de anti-entropía (qué falta a cada lado) | Descubrimiento, membresía y detección de fallos con caducidad de entradas |
| El contrato y los tests de contrato (valen contra cualquier implementación) | Que cada nodo inicie sus rondas de sincronización por su cuenta |
| Los guiones de experimento F19, F1 y W3, adaptados | Identificadores de petición y deduplicación en la API; autenticación |
| | Concurrencia explícita dentro de cada nodo y su verificación con el detector de carreras |

## Hallazgos de los experimentos que condicionan el diseño nativo

1. **La identidad de autor no puede ser el nombre del nodo** (F1). Tiene que ser única por instancia y ligada a su estado guardado. Un nodo nuevo o sin estado es un autor nuevo.
2. **El registro no es un detector de fallos** (F1). Una entrada de un nodo muerto sigue ahí hasta que alguien intenta hablar con él.
3. **Recuperar un nodo vacío ya funciona sin Ray:** la anti-entropía repone el documento desde las demás réplicas (F1). Lo que no repone es lo que solo existía en ese nodo: de ahí el requisito de durabilidad.
4. **Con reinicio automático, el primer error tarda más** (1,4 a 2,0 s frente a 23 ms sin él). La política de espera y de plazos es una decisión de diseño, no algo que se herede.
