# Arquitectura del prototipo (Fase 1, con Ray)

Este documento describe cómo está construido el prototipo y de qué parte de Ray depende cada pieza. Lo que el sistema promete a quien lo usa está en [CONTRATO.md](CONTRATO.md) y no menciona Ray. Aquí sí se menciona, porque el objetivo es saber **qué hace Ray por nosotros** antes de quitarlo.

## 1. Componentes y procesos

```mermaid
flowchart LR
    subgraph cliente["Navegadores (este PC u otros dispositivos de la red)"]
        cli["Cliente: editor<br/>web/client.html"]
        web["Panel de servidores<br/>web/index.html"]
    end

    subgraph principal["Proceso principal"]
        api["API HTTP<br/>concur/http_api.py"]
        svc["Service<br/>concur/service.py"]
        sync["Sincronización periódica<br/>concur/sync.py<br/>(un hilo)"]
    end

    subgraph procesos["Un proceso por réplica"]
        ra["Réplica a<br/>Sequence + OpLog + log"]
        rb["Réplica b"]
        rc["Réplica c"]
    end

    reg["Registro de réplicas<br/>concur/registry.py<br/>(otro proceso)"]

    cli -- "HTTP + JSON: editar, latido" --> api
    web -- "HTTP + JSON: observar, aislar" --> api
    api --> svc
    svc -- "llamada remota" --> ra
    svc -- "llamada remota" --> rb
    svc -- "llamada remota" --> rc
    svc -- "alta de réplicas" --> reg
    sync -- "¿quiénes son los miembros?" --> reg
    sync -- "vector y operaciones" --> ra
    sync -- "vector y operaciones" --> rb
    sync -- "vector y operaciones" --> rc
```

Cada réplica es un proceso independiente con su propia copia del documento. **Las réplicas nunca se llaman entre sí:** la sincronización la dirige el hilo del proceso principal, que pregunta a cada una qué tiene y le entrega lo que le falta. Si una réplica esperase a otra mientras esa otra espera a la primera, las dos se bloquearían; con este diseño no puede pasar (día 5).

| Componente | Archivo | Qué hace | Estado que guarda |
|---|---|---|---|
| Panel de servidores | `web/index.html` | Banco de pruebas: cada réplica en una fila (texto en solo lectura, estado, clientes, identidad y vector) junto a clientes de prueba (la página de cliente dentro de un marco). Aísla, mata y arranca réplicas, crea otras, mueve clientes y enseña el QR; consulta el estado cada 500 ms | ninguno (todo está en el servidor) |
| Página de cliente | `web/client.html` | El editor. Pide el nombre de quien escribe y una réplica al servidor (`POST /assign`), traduce lo que se escribe en `insert` y `delete`, manda un latido cada segundo y muestra el estado de lo enviado y quién más edita. Si su réplica cae, bloquea la caja y ofrece otra; cambia de réplica tras esperar a que salgan sus ediciones pendientes | en la pestaña, solo el nombre, un id de cliente y la réplica asignada |
| Historia | `web/history.html` | Lee `GET /logs` y muestra los registros de todas las réplicas en orden de tiempo, con filtros por servidor y cliente | ninguno |
| API HTTP | `concur/http_api.py` | Traduce peticiones HTTP a llamadas de `Service` y sirve las páginas; mantiene abiertas las conexiones (HTTP/1.1) para no pagar una por cada letra | ninguno |
| `Service` | `concur/service.py` | Crea el registro y las réplicas (también durante la ejecución), las apaga y las vuelve a arrancar, marca como caída a la que no responde, ofrece las operaciones del contrato, reparte clientes por turnos y los mueve de réplica cuando se pide (se lo dice en el latido), lee los logs de las réplicas para la historia | referencias a las réplicas; clientes vistos en los últimos 3 s (se olvidan solos si dejan de mandar latidos) |
| Réplica | `concur/replica.py` | Una copia del documento: edición local, aplicar operaciones de otras, vector, modo desconectado, log de eventos. Tiene un nombre estable (`b`) y una identidad de autor nueva en cada arranque (`b-598c7385`) | `Sequence` y `OpLog` en memoria; log JSON en disco (no se usa para recuperar) |
| Núcleo | `concur/sequence.py`, `concur/oplog.py`, `concur/ops.py` | La lógica de convergencia: ids, desempate, borrado con marca, buffer causal, vector de versiones | lo que contiene cada réplica |
| Registro | `concur/registry.py` | Directorio nombre → referencia a la réplica | un diccionario en memoria |
| Sincronización | `concur/sync.py` | Intercambio por vector entre dos réplicas, rondas de gossip, reconexión | ninguno |

**Nada es durable.** El estado vive en la memoria de cada réplica. Si una réplica muere y se reinicia, vuelve vacía y recupera lo que puede de las demás por sincronización (experimento F1, ver [EXPERIMENTOS.md](EXPERIMENTOS.md)).

## 2. De qué parte de Ray depende cada componente

```mermaid
flowchart TB
    subgraph app["Componentes de la aplicación"]
        replica["Réplica"]
        registro["Registro"]
        service["Service"]
        sincro["Sincronización"]
        nucleo["Núcleo: Sequence, OpLog, ops<br/>(sin ninguna dependencia de Ray)"]
    end

    subgraph ray["Lo que aporta Ray"]
        actor["Actor: proceso con estado propio"]
        handle["Referencia a un actor (handle)"]
        remota["Llamada remota y espera del resultado"]
        serial["Serialización de argumentos y resultados"]
        arranque["Arranque y reparto de procesos"]
        reinicio["Reinicio de un actor muerto"]
        errores["Error al llamar a un actor muerto"]
    end

    replica --> actor
    registro --> actor
    replica -.-> reinicio
    service --> arranque
    service --> remota
    service --> handle
    registro --> handle
    sincro --> remota
    sincro --> errores
    replica --> serial
```

Lectura del diagrama:
- **El núcleo no tiene ninguna flecha:** no importa Ray. Se prueba con tests deterministas sin levantar ningún proceso (tests de permutaciones y duplicados).
- **La flecha punteada** de Réplica a "Reinicio" indica que es opcional: `Service` crea las réplicas sin reinicio automático. Solo el experimento F1 lo activa (`max_restarts`).
- **Lo que Ray no hace:** no replica estado entre actores, no ordena operaciones entre réplicas, no persiste nada y no actualiza el registro cuando un miembro muere (Ray sí informa del fallo, como error al llamar a ese actor, pero nada lo traslada al registro). Todo lo demás es lógica propia (vectores de versiones, anti-entropía, buffer causal, registro) o simplemente no existe.

El detalle de cada dependencia, con la pregunta que abre para el rediseño nativo, está en [DEPENDENCIAS.md](DEPENDENCIAS.md).

## 3. Una edición y una ronda de sincronización

```mermaid
sequenceDiagram
    participant W as Cliente (editor)
    participant A as API HTTP
    participant S as Service
    participant Ra as Réplica a
    participant Rb as Réplica b
    participant Y as Sincronización

    W->>A: POST /replicas/a/insert (índice 0, carácter x)
    A->>S: insert(a, 0, x)
    S->>Ra: insert(0, x)
    Ra-->>S: operación creada
    S-->>W: estado de a (texto x)
    Note over Ra,Rb: b todavía no ve la x

    loop cada intervalo
        Y->>Ra: vector()
        Y->>Rb: vector()
        Y->>Ra: missing(vector de b)
        Ra-->>Y: operaciones que b no tiene
        Y->>Rb: apply(operaciones)
    end
    Note over Ra,Rb: ahora las dos tienen la x
```

- La edición se aplica **primero en la réplica local** y se responde sin esperar a nadie (garantía G1 del contrato).
- La propagación ocurre **después**, por la sincronización: se comparan vectores y se envía solo lo que falta. Repetir una ronda no cambia nada (garantía G5).
- Con una réplica desconectada, la sincronización la salta; al reconectar se ejecuta una ronda con las demás y se pone al día (garantía G7).

## 4. Dónde corre cada cosa

| Proceso | Qué contiene | Cuántos |
|---|---|---|
| Principal (`scripts/serve.py`) | API HTTP, `Service`, hilo de sincronización | 1 |
| Réplica | una `Sequence`, un `OpLog` y su log | uno por réplica (por defecto 3) |
| Registro | el diccionario de miembros | 1 |
| Procesos internos de Ray | planificación, comunicación y supervisión de los procesos anteriores | los que arranque Ray |

Todo corre en una sola máquina. Ray reparte los procesos de réplicas y registro; no hay red real entre ellos (ver límites en [EXPERIMENTOS.md](EXPERIMENTOS.md)).
