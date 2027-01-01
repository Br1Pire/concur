# Contrato de comportamiento de Concur

Versión 1.6 (la 1.0 se congeló el 2026-11-23). Los cambios posteriores se justifican y se anotan al final.

Es el contrato del prototipo con Ray. La versión nativa sigue la [versión 2.0](CONTRATO-2.0.md).

Este documento describe **lo que se puede observar desde fuera** del sistema. No dice cómo se ejecuta ni qué tecnología hay debajo: cualquier implementación que cumpla esto es válida. Las garantías G1 a G7 son lo que debe sobrevivir a un rediseño interno.

## 1. Modelo

- Hay **un documento** de texto, una secuencia de caracteres (puntos de código Unicode).
- Hay un conjunto de **réplicas** con nombre (al arrancar, `nodo1`, `nodo2` y `nodo3`), que puede crecer mientras el sistema funciona. Cada réplica guarda una **copia completa** del documento. Una réplica puede **morir** (su proceso se apaga de golpe) y **volver a arrancar**: vuelve vacía, con una identidad de autor nueva, y recupera el documento de las demás.
- Un cliente edita **a través de una réplica**. Cada edición se aplica primero en esa réplica y llega a las demás por **sincronización**.
- Una réplica puede estar **conectada** o **desconectada**. Desconectada, sigue aceptando ediciones locales, pero ni envía ni recibe cambios.
- Una edición es de **un solo carácter**: insertar un carácter o borrar uno. Las posiciones se cuentan en caracteres, desde 0.

## 2. Operaciones

La forma concreta es HTTP con cuerpo JSON. Los errores devuelven `{"error": "..."}`.

| Operación | Petición | Efecto | Resultado |
|---|---|---|---|
| Listar | `GET /replicas` | ninguno | estado de todas las réplicas |
| Leer | `GET /replicas/<r>` | ninguno | estado de la réplica `r` |
| Insertar | `POST /replicas/<r>/insert` con `{"index": i, "char": "x"}` y, opcional, `"user"` | inserta `x` en la posición `i` de `r` | estado de `r` tras la edición |
| Borrar | `POST /replicas/<r>/delete` con `{"index": i}` y, opcional, `"user"` | borra el carácter en la posición `i` de `r` | estado de `r` tras la edición |
| Desconectar | `POST /replicas/<r>/offline` | `r` deja de enviar y recibir; sigue editando | estado de `r` |
| Reconectar | `POST /replicas/<r>/online` | `r` se conecta y se pone al día con las demás conectadas | estado de `r` y `received` (nº de operaciones recibidas) |
| Sincronizar | `POST /sync` | una ronda de intercambio entre réplicas conectadas | `{"ok": true}` |
| Latido de cliente | `POST /replicas/<r>/heartbeat` con `{"client": id}` y, opcional, `"user"` | anota que ese cliente usa `r`; se olvida 3 s después del último latido | `{"replica": "<r2>"}`: la réplica que el cliente debe usar (`r`, u otra si se pidió moverlo) |
| Crear réplica | `POST /replicas` | arranca una réplica nueva (`nodoN`), vacía; se pone al día por sincronización | estado de la nueva |
| Matar réplica | `POST /replicas/<r>/kill` | mata su proceso de golpe; lo que solo tenía ella se pierde | estado de `r` (`alive: false`) |
| Volver a arrancar | `POST /replicas/<r>/restart` | arranca `r` en un proceso nuevo, vacía y con identidad nueva | estado de `r` |
| Mover cliente | `POST /clients/<id>/move` con `{"replica": "<r2>"}` | el cliente pasará a `r2`; se le dice en su próximo latido | `{"ok": true}`; 404 si el cliente no tiene un latido reciente o `r2` no existe |
| Asignar réplica | `POST /assign` | elige la réplica por la que editará un cliente nuevo, por turnos entre las que están en red (o entre las vivas, si ninguna lo está) | `{"replica": "<r>"}` |

**Conexión de otros dispositivos.** `GET /connect` devuelve la dirección por la que otros dispositivos de la red abren el cliente y su código QR en SVG (`{"url": null, "qr": null}` si el sistema solo escucha en la propia máquina). No cambia el estado.

**Observación.** `GET /logs` (con `replica`, `user` y `limit` opcionales) devuelve los registros de una réplica, o de todas mezclados por tiempo. Con `user`, devuelve las ediciones de ese cliente y su llegada a las demás réplicas. No cambia el estado.

**`user`** es el nombre de quien edita, de hasta 40 caracteres. Solo es una etiqueta en el registro de la réplica: no cambia el resultado de la edición ni el identificador de la operación.

**Estado de una réplica:** `name`, `online`, `text` (su texto actual), `vector` (resumen de lo que conoce, por réplica de origen) `pending` (operaciones recibidas que esperan a aquello de lo que dependen) `alive` (si su proceso responde) y `clients` (los clientes que han mandado un latido a esa réplica en los últimos 3 s, como `{"id", "user"}`; no forma parte del documento).

**Errores:**

| Código | Cuándo |
|---|---|
| 400 | posición fuera de rango (`0 <= i <= longitud` al insertar, `0 <= i < longitud` al borrar); `char` que no es exactamente un carácter; `user` que no es texto o pasa de 40 caracteres; campo ausente o de tipo incorrecto; cuerpo que no es JSON |
| 404 | réplica o ruta inexistente |
| 503 | la réplica existe pero su proceso no responde (murió o se la mató); no se ha cambiado nada en ella |

Una petición con error **no cambia el estado**.

## 3. Garantías

| | Garantía | Evidencia |
|---|---|---|
| G1 | **Lectura de la propia escritura.** Cuando una edición devuelve éxito, la réplica ya muestra el cambio, sin esperar a ninguna otra. | `test_contract.py::test_g1_*` |
| G2 | **Escritura local siempre disponible.** Una réplica desconectada acepta ediciones y las conserva. | `test_g2_*` |
| G3 | **Convergencia.** Si todas las réplicas llegan a recibir las mismas operaciones, tienen el mismo texto, sea cual sea el orden de llegada y aunque haya repeticiones. | `test_g3_*`; `tests/test_convergence.py`; experimento F19 |
| G4 | **Sin pérdida ni duplicación.** Todo carácter insertado y no borrado aparece exactamente una vez; todo carácter borrado deja de aparecer y no reaparece; lo que escribe una réplica de forma seguida conserva su orden. | `test_g4_*`; F19 |
| G5 | **Idempotencia.** Recibir otra vez una operación ya recibida no cambia nada. | `test_g5_*`; `tests/test_sequence.py` |
| G6 | **Dependencia directa.** Una operación no se hace visible antes de aquello de lo que depende: insertar tras un carácter exige que ese carácter exista, y borrar un carácter exige que exista. Si aún no ha llegado, la operación espera (`pending`). | `tests/test_sequence.py` |
| G7 | **Reconciliación al reconectar.** Al reconectar, la réplica recibe lo que se perdió y las demás reciben lo que ella hizo desconectada. Tras ello, las réplicas conectadas coinciden. | `test_g7_*` |

## 4. Modelo de consistencia, en historias observables

**Consistencia eventual fuerte.** Dos réplicas que han recibido el mismo conjunto de operaciones tienen el mismo texto, sin necesidad de coordinarse para decidir. Mientras tanto, pueden diferir.

Una historia es la lista de lecturas y escrituras que un observador ve. Ejemplo permitido, con `a` y `b` partiendo de un documento vacío:

```
a: insert(0, "x")  -> a lee "x"
b: insert(0, "y")  -> b lee "y"       (concurrentes: ninguna ha visto a la otra)
sync
a lee "yx" ; b lee "yx"               (mismo texto en las dos)
```

Historias **no permitidas**:

```
tras recibir ambas ediciones:  a lee "yx" y b lee "xy"     (no convergen: viola G3)
tras recibir ambas ediciones:  a lee "y"                   (perdió la "x": viola G4)
tras recibir dos veces la misma edición:  a lee "xx"       (duplicó: viola G5)
```

El contrato **no fija** cuál de los dos órdenes (`"yx"` o `"xy"`) sale en una edición concurrente, solo que es el mismo en todas las réplicas.

## 5. Lo que NO se garantiza

- **Cota de tiempo** para converger. Se garantiza que las réplicas coinciden cuando han recibido lo mismo, no cuándo ocurre.
- **Lecturas iguales en el mismo instante.** Dos réplicas conectadas pueden mostrar textos distintos durante un rato.
- **Consistencia causal completa.** Solo se garantiza la dependencia directa (G6). Dos ediciones de una misma réplica que no dependen una de otra pueden hacerse visibles en otra réplica en orden distinto.
- **Orden global** de las operaciones ni relación con el tiempo real.
- **Posición del cursor** de un cliente: no forma parte del estado ni se preserva ante cambios remotos.
- **Durabilidad.** Si una réplica falla, no se promete que conserve su contenido.
- **Autenticación ni autorización.** Cualquiera que llegue a la API puede editar. La demo queda abierta a la red local, así que cualquier dispositivo de esa red puede leer y editar; arrancada con `--local`, solo escucha en la propia máquina.
- **Varios documentos, ediciones de varios caracteres, formato de texto, historial.** No existen en esta versión.

## 6. Cambios

| Versión | Fecha | Cambio |
|---|---|---|
| 1.0 | 2026-11-23 | Primera versión y congelación. |
| 1.1 | 2026-11-29 | Nueva operación *Asignar réplica*, para que un cliente no tenga que elegir servidor; la demo se abre a la red local salvo con `--local`; campo opcional `user` en insertar y borrar; réplicas por defecto `nodo1` a `nodo3`. Las garantías G1 a G7 no cambian. |
| 1.2 | 2026-11-29 | Nueva operación *Latido de cliente* y campo `clients` en el estado, para ver qué clientes usa cada réplica. Las garantías G1 a G7 no cambian. |
| 1.3 | 2026-11-29 | Nueva operación de observación `GET /logs` (registros de las réplicas, filtrables). Las garantías G1 a G7 no cambian. |
| 1.4 | 2026-11-29 | Nueva operación *Mover cliente*; el latido responde la réplica que debe usar el cliente; `clients` pasa a ser una lista de `{id, user}`. Las garantías G1 a G7 no cambian. |
| 1.5 | 2026-11-29 | El conjunto de réplicas deja de ser fijo: operaciones *Crear réplica*, *Apagar réplica* y *Volver a arrancar*; campo `alive`; error 503 para una réplica cuyo proceso no responde. Las garantías G1 a G7 no cambian. |
| 1.6 | 2026-11-29 | *Asignar réplica* prefiere las réplicas en red; nueva operación `GET /connect`; *Apagar réplica* pasa a llamarse *Matar réplica*. Las garantías G1 a G7 no cambian. |
