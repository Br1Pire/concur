# Concur

**Write together. Stay in sync.**
Collaborative Document Editor.

Concur es un editor de texto colaborativo distribuido. Cada participante tiene su
propia réplica del documento: las ediciones se aplican al momento en la réplica
local, se puede seguir escribiendo sin conexión y, al reconectar, las réplicas
intercambian sus cambios y terminan con el mismo texto.

Proyecto final de Sistemas Distribuidos 2026 (MatCom, Universidad de La Habana),
tema P15: editor colaborativo offline distribuido.

## Estado

**Fase 1 completa:** prototipo sobre Ray Core 2.58.0, con contrato de comportamiento,
diagrama de arquitectura, mapa de dependencias y experimentos. La siguiente fase es
la versión nativa en Go, sin Ray.

Limitaciones conocidas del prototipo: el estado de cada réplica vive en memoria (no es
durable), la sincronización no corre sobre una red real y el cursor del cliente web puede
saltar ante cambios remotos. Los detalles están en [docs/PUERTA_DE_SALIDA.md](docs/PUERTA_DE_SALIDA.md).

## Requisitos

- Linux (probado en Ubuntu 24.04 sobre WSL2) con Python 3.12 y el módulo `venv`
  (`sudo apt install python3.12-venv`).
- Conexión a internet solo para instalar las dependencias.

## Instalación

Desde la raíz del repositorio:

```sh
python3 -m venv ~/.venvs/concur
source ~/.venvs/concur/bin/activate
pip install -r requirements.txt
```

El entorno virtual puede ir en cualquier ruta. En WSL conviene que esté dentro del
sistema de archivos de Linux y no en `/mnt/...`, porque ahí la instalación es mucho
más lenta. Los comandos siguientes se ejecutan desde la raíz del repositorio y con el
entorno activado.

## Tests

```sh
python -m pytest -q
```

Son 71 tests y tardan menos de un minuto, porque varios arrancan Ray de verdad. Los de
`tests/test_sequence.py`, `test_convergence.py`, `test_oplog.py` y `test_ops.py` son
puros (sin Ray). `tests/test_contract.py` comprueba el contrato solo a través de la API.

## Ejecutar el sistema

```sh
python scripts/serve.py
```

Levanta tres réplicas (`nodo1`, `nodo2` y `nodo3`), cada una en su proceso, y la API HTTP en el
puerto 8000. Para parar, `Ctrl+C`.

Hay dos páginas, porque hay dos papeles distintos:

- **Panel de servidores** (`http://localhost:8000`): una tarjeta por réplica, con su copia del
  documento (solo lectura), los clientes que la usan y un botón para aislarla de la red. Sirve
  para observar el sistema; aquí no se escribe.
- **Cliente** (`/client`): un editor. Cada pestaña o dispositivo es un cliente distinto, pide su
  nombre y el sistema le asigna una réplica por turnos. El botón **Abrir un cliente** del panel
  abre uno en una pestaña nueva.

Desde el panel se pueden **crear servidores** (`nodo4`, `nodo5`...: arrancan vacíos y reciben el
documento en la siguiente ronda de sincronización) y, en cada servidor, **apagarlo** de golpe, como un
`kill -9` (sus clientes reciben un error 503 hasta que se les mueve) o **volver a arrancarlo** (vacío y
con identidad nueva, como en el experimento F1). Un servidor apagado sigue en el registro, igual que
tras un fallo real: la sincronización se lo salta porque no responde.

También se puede, en cada servidor: abrir un **cliente de prueba** dentro del propio
panel (se cierra con *Cerrar*, y entonces deja de mandar latidos y desaparece de la lista en unos
segundos) y **mover** cualquier cliente a otro servidor. Desde el cliente se puede cambiar de servidor
con el selector y cambiar el nombre. Al cambiar de servidor, el cliente espera a que salgan sus
ediciones pendientes, porque se envían por posición sobre el texto del servidor anterior.

Qué probar:

1. Abre tres clientes (les tocan `nodo1`, `nodo2` y `nodo3`) y escribe en uno: el texto aparece en
   los demás y en las tres tarjetas del panel en uno o dos segundos.
2. En el panel, pulsa **Aislar de la red** en `nodo1` y escribe en su cliente y en otro. Los textos
   divergen: los clientes de `nodo1` solo se ven entre ellos (es una partición de red).
3. Pulsa **Reconectar**: `nodo1` recibe lo que le faltaba, envía lo suyo y todo vuelve a coincidir.

La API también se puede usar con `curl`:

```sh
curl localhost:8000/replicas
curl -X POST localhost:8000/replicas/nodo1/insert -d '{"index":0,"char":"h","user":"Ana"}'
curl -X POST localhost:8000/replicas/nodo3/offline
curl -X POST localhost:8000/replicas/nodo3/online
```

Todas las operaciones y sus errores están en [docs/CONTRATO.md](docs/CONTRATO.md).

## Ver lo que pasa: logs e historia

Cada réplica escribe su propio log (una línea JSON por evento) en una carpeta por arranque,
`out/logs/serve/<fecha_hora>/`, que `serve.py` imprime al arrancar. Para leerlos sin abrir archivos:

- **Historia** (`http://localhost:8000/history`, o el enlace del panel): los logs de todos los
  servidores mezclados por tiempo y traducidos a frases ("nodo1 recibe la inserción de «h» hecha en
  nodo2 → aplicada"). Se filtra por servidor y por cliente; cada fila guarda el registro original.
- **Ver log**, en cada tarjeta del panel: la historia de ese servidor.
- **Mis ediciones**, en cada cliente: lo que escribió ese cliente y su llegada a los demás servidores.
- **Por la API:** `curl "localhost:8000/logs?replica=nodo1&user=Ana&limit=100"` (todos los filtros son opcionales).
- **En la terminal:** `tail -f out/logs/serve/<fecha_hora>/nodo1.jsonl`.

## Probar desde otros dispositivos de la red local

`serve.py` deja el sistema abierto a la red local e imprime, además del panel, la dirección
para otros dispositivos y un QR:

```
  Panel de pruebas (todas las réplicas):  http://localhost:8000
  Cliente para otros dispositivos:        http://192.168.1.35:8000/client
  (QR)
```

La dirección se abre en cualquier dispositivo de la misma red (otra laptop, o el móvil
escaneando el QR). La primera vez pide un nombre, que aparece como `"user"` en el log de la
réplica junto a cada edición; es solo una etiqueta para leer los registros, no forma parte de la
operación ni de su identificador. Cada dispositivo es un cliente: no elige servidor, el sistema le asigna una
réplica por turnos (`POST /assign`) y el navegador recuerda cuál fue. La réplica asignada se
ve en pequeño bajo el editor; `/client?replica=nodo2` fuerza una concreta. El panel sigue mostrando
todas las réplicas y permite desconectarlas.

Conviene tener en cuenta:

- **No hay autenticación:** cualquiera en esa red puede leer y editar. En una red que no sea
  de confianza, `python scripts/serve.py --local` solo acepta conexiones de la propia máquina.
- **El dispositivo no guarda el documento:** si pierde la conexión con el servidor, no puede
  editar. El modo desconectado de esta versión es el de la réplica del servidor (botón del panel).
- **Un dispositivo por réplica** da la mejor experiencia: dos clientes en la misma réplica
  convergen, pero el cursor puede saltar.
- **La IP se detecta al arrancar:** es la de la interfaz con la ruta por defecto (la del router),
  así que funciona en cualquier red y no la confunde con la de una VPN. Si aun así no es la
  buena, `--ip <IP>` la fija a mano.
- **WSL2:** por defecto los demás dispositivos no llegan a WSL. Hay que activar
  `networkingMode=mirrored` en el `.wslconfig` de Windows y permitir el puerto 8000 en el
  firewall; así la IP que imprime `serve.py` es la del propio Windows.

## Guiones de demostración y experimentos

| Comando | Qué hace |
|---|---|
| `python scripts/smoke_ray.py` | prueba de humo de Ray: una task y dos actores |
| `python scripts/three_replicas.py` | tres réplicas editan a la vez y convergen |
| `python scripts/periodic_sync.py` | las réplicas se sincronizan solas |
| `python scripts/f19.py --trials 5` | F19: desconexión, entrega en órdenes distintos y con duplicados |
| `python scripts/w3.py --ops 200` | W3: tres clientes escriben a la vez en el mismo sitio |
| `python scripts/f1.py [--restart]` | F1: crash de una réplica; imprime un `kill -9 <pid>` que hay que ejecutar en otra terminal |

Cada experimento deja su registro en `out/experiments/` y los logs de cada réplica en
`out/logs/` (ambas carpetas se ignoran en git). Los resultados conservados y su análisis
están en [docs/EXPERIMENTOS.md](docs/EXPERIMENTOS.md) y `docs/experimentos/`.

## Estructura

```
concur/     código del sistema
web/        página web del cliente
scripts/    guiones para levantar el sistema y lanzar experimentos
tests/      tests deterministas
docs/       documentación
```

## Documentación

- [CONTRATO.md](docs/CONTRATO.md): lo que el sistema garantiza, sin conceptos de Ray.
- [ARQUITECTURA.md](docs/ARQUITECTURA.md): cómo está construido y de qué parte de Ray depende cada pieza.
- [DEPENDENCIAS.md](docs/DEPENDENCIAS.md): qué provee Ray, qué es código propio y qué hay que construir sin él.
- [EXPERIMENTOS.md](docs/EXPERIMENTOS.md): resultados de F19, F1 y W3.
- [PUERTA_DE_SALIDA.md](docs/PUERTA_DE_SALIDA.md): respuestas de cierre de la Fase 1 y preguntas abiertas para el diseño nativo.
