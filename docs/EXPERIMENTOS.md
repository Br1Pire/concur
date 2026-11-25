# Experimentos de la Fase 1

Tres experimentos controlados sobre el prototipo con Ray. Cada uno tiene su registro completo en `docs/experimentos/*.json`, con los campos del enunciado (scenario, workload, claim under test, prediction, configuration, fault trigger, collected evidence, observed result, conclusion, remaining uncertainty).

## Cómo se hicieron (para no leer más de lo que hay)

- Las **predicciones** están escritas en los propios guiones (`scripts/f1.py`, `scripts/w3.py`, `scripts/f19.py`) y se commitearon antes de ejecutar.
- En F1, el `kill -9` al proceso de la réplica lo envió un **guion de ensayo** que lee el PID de la salida del experimento. El campo `fault trigger` de cada registro lo dice. Es un crash abrupto del proceso, no un apagado ordenado.
- Todo corre en **una sola máquina** (WSL2, 4 CPUs), sin red real. Cada registro es **una** ejecución; no se mide la variación entre ejecuciones.
- Todos los registros de `docs/experimentos/` salen del mismo código. Los de `docs/experimentos/antes_del_arreglo/` son la evidencia del fallo que se corrigió (ver F1).
- El primer intento de F1 estaba mal diseñado: una ronda de gossip curaba a la réplica reiniciada antes de medirla. Se corrigió el guion (commit `stop gossip from healing the replica before F1 measures it`) antes de obtener los resultados de abajo.

## Resumen

| Experimento | Resultado |
|---|---|
| **F19** (desconexión, órdenes distintos y duplicados) | convergencia e invariantes 5/5, con 5 órdenes de entrega distintos |
| **F1 sin reinicio** | detección inmediata; `a` y `c` siguen disponibles; se pierde solo lo que nadie más tenía; el registro sigue listando a la réplica muerta |
| **F1 con reinicio** | **encontró un fallo de diseño** (identidad de autor reutilizada tras el reinicio), que se corrigió; tras la corrección, la réplica vuelve vacía, recupera el documento y todo converge |
| **W3** (hot key) | 0 errores, ~1000 ediciones/s, p50 ≈ 2,3 ms, convergencia en 0,2 a 0,35 s, invariantes 3/3; la cola de latencia se abre con 3000 ediciones y su causa no está demostrada |

## F1: crash de una réplica

Estado de partida: `a`, `b` y `c` con `hola`; `b` escribe `B` (todas la conocen) y `!` (solo `b`); `a` escribe `A` y la sincroniza solo con `c`. Se mata el proceso de `b` con `kill -9`.

| | Sin reinicio | Con reinicio (`max_restarts=1`) |
|---|---|---|
| Primer error | `ActorDiedError` a los 23 ms | `ActorUnavailableError` a los 1,4 a 2,0 s |
| ¿Vuelve `b`? | no | sí, con otro PID |
| Estado de `b` al volver | n/a | texto `''`, vector `{}` (vacía) |
| ¿Siguen `a` y `c`? | sí; convergen en 1 ronda | sí |
| Qué se pierde | el `!` | el `!` |
| Convergencia final | `a` y `c` iguales | las tres iguales (tras el arreglo) |

### El hallazgo: identidad de autor reutilizada

En la primera versión, la identidad de autor de una réplica era su nombre (`b`). Cada operación se numera por autor (`seq` = 1, 2, 3...), y el vector de versiones resume "tengo hasta la operación n de cada autor". Al reiniciar, `b` volvía vacía **con la misma identidad y la numeración otra vez desde 1**, aunque las demás ya conocían operaciones suyas con esos números:

- Si `b` recuperaba el estado y luego escribía, su `Q` salía con `seq=1`, el mismo número que su `B`. Su log la descartaba como repetida, nunca se enviaba, y `b` quedaba con `QYXAholaB` frente a `YXAholaB` en `a` y `c`.
- Si `b` escribía antes de recuperarse, su `Q` ocupaba el `seq=1` y las demás no le reenviaban su `B`: se perdían datos en las dos direcciones (`b` = `YXAQhola`).

En ambos casos los vectores de las tres réplicas quedaban **idénticos** mientras los textos **diferían**, y no había ningún error visible. Era una violación de la garantía G7 del contrato. Registros: `docs/experimentos/antes_del_arreglo/`.

### La corrección: una identidad de autor por arranque

Se separan dos cosas que estaban mezcladas: el **nombre** (`b`, la dirección estable por la que se la encuentra) y la **identidad de autor** (`b-598c7385`, única para cada arranque y nunca reutilizada). Una réplica que se reinicia es un autor nuevo, con su propia numeración desde 1, que no puede chocar con la de una vida anterior. Lo mismo serviría para una réplica abierta en otro dispositivo o restaurada desde una copia, casos en los que guardar el contador en disco no basta. No depende de Ray: el constructor se vuelve a ejecutar al reiniciar y genera la identidad nueva.

Tras la corrección (predicción reescrita y commiteada antes de volver a ejecutar, commit `update F1 prediction for per-start author ids`):

| | `b` escribe tras recuperarse | `b` escribe antes de recuperarse |
|---|---|---|
| Texto final en las tres | `QYXAholaB` | `YXAQholaB` |
| ¿Llega la `Q` a todas? | sí, en 2 rondas | sí, en 1 ronda |
| ¿Recupera `b` su `B`? | sí | sí |
| Entradas de `b` en el vector | dos (una por arranque) | dos |

**Lo que la corrección no resuelve:** el `!` sigue perdido. Solo existía en la memoria de `b`, y eso es un problema de **durabilidad**, distinto del de identidad: requiere guardar el log de operaciones en disco. **Coste de la corrección:** el vector gana una entrada por cada arranque de cada réplica; habrá que compactarlo.

### Otros hallazgos de F1

- El registro es un directorio, no un detector de fallos: sigue listando a `b` tras su muerte, y la ronda de gossip solo se entera al intentar hablar con ella (`None` en el resultado, sin caerse).
- Con `max_restarts=1`, la llamada a una réplica que se está reiniciando **espera** hasta que Ray decide y entonces devuelve `ActorUnavailableError`; sin reinicio el error es inmediato. Con la configuración por defecto (`max_task_retries=0`) la llamada que coincide con la caída falla en vez de reintentarse; no se probó otra configuración.

## W3: hot key

Tres clientes, uno por réplica, escriben a la vez siempre en el índice 0, con sincronización de fondo cada 0,2 s.

| | 200 por cliente (600) | 1000 por cliente (3000) |
|---|---|---|
| Errores | 0 | 0 |
| Ediciones por segundo | 1222 | 982 |
| Latencia p50 / p95 / p99 / máx (ms) | 2,2 / 3,6 / 6,2 / 15,9 | 2,5 / 4,0 / 18,8 / 79,0 |
| p50 en el primer 10 % → último 10 % (ms) | 2,73 → 2,11 | 2,19 → 2,64 |
| p99 en el último 10 % (ms) | 3,2 | 46,4 |
| Convergencia tras la última edición | 0,34 s | 0,20 s |
| Invariantes (convergen, nada perdido ni repetido, orden propio) | 3/3 | 3/3 |

**Lo que se sostiene:** el sistema acepta escritura concurrente en el mismo sitio sin errores ni pérdidas, y converge en uno o dos intervalos de sincronización.

**Lo que no se sostiene:** que la latencia crezca con el tamaño del documento. El p50 apenas se mueve. El aumento está en la cola del final de la carga grande, y apareció también en una ejecución anterior (p99 del último 10 % = 58,6 ms), así que el patrón se repite. Pero podría deberse a pausas de Python o a la sincronización de fondo: habría que variar el tamaño y repetir varias veces para atribuirlo.

## Límites comunes

Una sola máquina y una ejecución por registro; tres réplicas; sin red real ni particiones de red (la desconexión es un interruptor); un solo instante de fallo respecto al ciclo de sincronización.

## Reproducir

```sh
python scripts/f19.py --trials 5
python scripts/w3.py --ops 200      # y --ops 1000
python scripts/f1.py                              # sin reinicio
python scripts/f1.py --restart
python scripts/f1.py --restart --edit-before-recovery
```

En F1 el guion imprime una línea `kill -9 <pid>`: se pega en otra terminal para matar la réplica.
