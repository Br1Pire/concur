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

Son 56 tests y tardan menos de un minuto, porque varios arrancan Ray de verdad. Los de
`tests/test_sequence.py`, `test_convergence.py`, `test_oplog.py` y `test_ops.py` son
puros (sin Ray). `tests/test_contract.py` comprueba el contrato solo a través de la API.

## Ejecutar el sistema

```sh
python scripts/serve.py
```

Levanta tres réplicas (`a`, `b` y `c`), cada una en su proceso, y la API HTTP en
`http://127.0.0.1:8000`. Abre esa dirección en el navegador (en WSL2, el navegador de
Windows también llega a `localhost:8000`). Para parar, `Ctrl+C`.

Qué probar en la página:

1. Escribe en una réplica: el texto aparece en las demás en uno o dos segundos.
2. Pulsa **Desconectar** en una réplica y escribe en ella y en otra. Los textos divergen.
3. Pulsa **Reconectar**: la réplica recibe lo que le faltaba, envía lo suyo y las tres
   vuelven a coincidir.

La API también se puede usar con `curl`:

```sh
curl localhost:8000/replicas
curl -X POST localhost:8000/replicas/a/insert -d '{"index":0,"char":"h"}'
curl -X POST localhost:8000/replicas/c/offline
curl -X POST localhost:8000/replicas/c/online
```

Todas las operaciones y sus errores están en [docs/CONTRATO.md](docs/CONTRATO.md).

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
