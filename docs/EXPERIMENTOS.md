# Experimentos de la Fase 1

Tres experimentos controlados sobre el prototipo con Ray. Cada uno tiene su registro completo en `docs/experimentos/*.json`, con los campos del enunciado (scenario, workload, claim under test, prediction, configuration, fault trigger, collected evidence, observed result, conclusion, remaining uncertainty).

## Cómo se hicieron (para no leer más de lo que hay)

- Las **predicciones** están escritas en los propios guiones (`scripts/f1.py`, `scripts/w3.py`) y se commitearon antes de ejecutar nada.
- En F1, el `kill -9` al proceso de la réplica lo envió un **guion de ensayo** que lee el PID de la salida del experimento. El campo `fault trigger` de cada registro lo dice. Es un crash abrupto del proceso, no un apagado ordenado.
- Todo corre en **una sola máquina** (WSL2, 4 CPUs), sin red real, y cada experimento se ejecutó **una vez**. No se mide la variación entre ejecuciones.
- El primer intento de F1 estaba mal diseñado: una ronda de gossip curaba a la réplica reiniciada antes de medirla y los dos modos con reinicio daban lo mismo. Se corrigió el guion (commit `stop gossip from healing the replica before F1 measures it`) y los resultados de abajo son los del guion corregido.

## Resumen

| Experimento | Se cumplió | No se cumplió o sorprendió |
|---|---|---|
| **F19** (desconexión, órdenes distintos y duplicados) | convergencia e invariantes 5/5, con 5 órdenes de entrega distintos | nada |
| **F1 sin reinicio** | detección inmediata, `a` y `c` disponibles, se pierde solo lo que nadie más tenía | el registro sigue listando a la réplica muerta |
| **F1 con reinicio** | `b` vuelve vacía y recupera el documento por anti-entropía | **lo que `b` escribe tras reiniciar no se propaga y los vectores dicen que todo está sincronizado** |
| **W3** (hot key) | 0 errores, ~1000 ediciones/s, p50 ≈ 2,4 ms, convergencia en ~0,3 s, invariantes 3/3 | el crecimiento de latencia no se demuestra |

## F1: crash de una réplica

Estado de partida: `a`, `b` y `c` con `hola`; `b` escribe `B` (todas la conocen) y `!` (solo `b`); `a` escribe `A` y la sincroniza solo con `c`. Se mata el proceso de `b`.

| | Sin reinicio | Con reinicio (`max_restarts=1`) |
|---|---|---|
| Primer error | `ActorDiedError` a los 2 ms | `ActorUnavailableError` a los 1,2 a 1,6 s |
| ¿Vuelve `b`? | no | sí, a los ~1,6 s, con otro PID |
| Estado de `b` al volver | n/a | texto `''`, vector `{}` (vacía) |
| ¿Siguen `a` y `c`? | sí; convergen en 1 ronda | sí |
| Qué se pierde | el `!` | el `!` |
| Convergencia final | `a` y `c` iguales | **no** |

**Hallazgo principal.** Tras reiniciar, `b` reinicia también su numeración de operaciones (`seq`) desde 1, pero las demás réplicas ya conocen operaciones suyas con esos números. Los vectores de versiones de las tres réplicas acaban **idénticos** mientras los textos **difieren**:

- Si `b` recupera el estado y luego edita, su `Q` sale con `seq=1`, igual que su `B`. El `OpLog` la descarta como repetida, nunca se envía, y `b` queda con `QYXAholaB` frente a `YXAholaB` en `a` y `c`.
- Si `b` edita antes de recuperar, su `Q` ocupa el `seq=1`. Los demás creen que `b` ya tiene su operación 1 y no le reenvían su `B`. Se pierden datos en las dos direcciones: `b` queda con `YXAQhola` y `a` y `c` con `YXAholaB`.

En ambos casos no hay ningún error visible. Esto es una **desviación del prototipo respecto a la garantía G7 del contrato** ("tras reconectar, las réplicas coinciden"), no una limitación que el contrato admita (el contrato solo excluye la durabilidad). El prototipo no lo corrige: queda como pregunta abierta para el diseño nativo, donde la identidad y el contador de una réplica tendrán que sobrevivir al reinicio (persistirlos, o recuperarlos de otras réplicas antes de aceptar ediciones).

**Otros hallazgos de F1.**
- El registro es un directorio, no un detector de fallos: sigue listando a `b` tras su muerte, y la ronda de gossip solo se entera al intentar hablar con ella (`None` en el resultado, sin caerse).
- Con `max_restarts=1`, la llamada a una réplica que se está reiniciando **espera** hasta que Ray decide y entonces devuelve `ActorUnavailableError`; sin reinicio el error es inmediato. Con la configuración por defecto (`max_task_retries=0`) la llamada que coincide con la caída falla en vez de reintentarse; no se probó otra configuración.

## W3: hot key

Tres clientes, uno por réplica, escriben a la vez siempre en el índice 0, con sincronización de fondo cada 0,2 s.

| | 200 por cliente (600) | 1000 por cliente (3000) |
|---|---|---|
| Errores | 0 | 0 |
| Ediciones por segundo | 1097 | 1031 |
| Latencia p50 / p95 / p99 / máx (ms) | 2,5 / 4,2 / 5,8 / 14,1 | 2,3 / 4,0 / 17,0 / 79,5 |
| p50 en el primer 10 % → último 10 % (ms) | 2,74 → 2,37 | 2,04 → 2,31 |
| Convergencia tras la última edición | 0,27 s | 0,29 s |
| Invariantes (convergen, nada perdido ni repetido, orden propio) | 3/3 | 3/3 |

**Lo que se sostiene:** el sistema acepta escritura concurrente en el mismo sitio sin errores ni pérdidas, y converge en torno a 1,4 intervalos de sincronización.
**Lo que no se sostiene:** que la latencia crezca con el tamaño del documento. El p50 apenas se mueve y el aumento está en la cola (p99 y máximo), que podría deberse a pausas de Python o a la sincronización de fondo. Habría que repetir y variar el tamaño para atribuirlo.

## Límites comunes

Una sola máquina y una ejecución por experimento; tres réplicas; sin red real ni particiones de red (la desconexión es un interruptor); un solo instante de fallo respecto al ciclo de sincronización.

## Reproducir

```sh
python scripts/f19.py --trials 5
python scripts/w3.py --ops 200      # y --ops 1000
python scripts/f1.py                              # sin reinicio
python scripts/f1.py --restart
python scripts/f1.py --restart --edit-before-recovery
```

En F1 el guion imprime una línea `kill -9 <pid>`: se pega en otra terminal para matar la réplica.
