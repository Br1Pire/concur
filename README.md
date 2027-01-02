# Concur

**Write together. Stay in sync.**
Collaborative Document Editor.

Concur es un editor de texto colaborativo distribuido. Cada servidor tiene su propia
réplica del documento: las ediciones se aplican al momento en la réplica a la que escribe
cada cliente, un servidor aislado de los demás sigue aceptando ediciones y, al reconectarse,
las réplicas intercambian sus cambios y terminan con el mismo texto. En esta versión el
cliente no guarda copia propia, así que sin conexión con su servidor no puede escribir; la
edición sin conexión en el propio dispositivo es el objetivo de la versión nativa.

Proyecto final de Sistemas Distribuidos 2026 (MatCom, Universidad de La Habana),
tema P15: editor colaborativo offline distribuido.

## Estado

**Fase 1 completa:** prototipo sobre Ray Core 2.58.0, con contrato de comportamiento,
diagrama de arquitectura, mapa de dependencias y experimentos.

**Versión nativa en construcción:** en Go y sin Ray, en [`native/`](native/). Su diseño está en el
[informe de arquitectura](docs/INFORME.md), y lo que tiene que cumplir, en el
[contrato 2.0](docs/CONTRATO-2.0.md). Salvo la sección [Versión nativa](#versión-nativa), esta página
describe el prototipo.

Limitaciones conocidas del prototipo: el estado de cada réplica vive en memoria (no es
durable), la sincronización no corre sobre una red real y el cliente web envía cada letra por
posición (si dos personas escriben a la vez en el mismo sitio, alguna letra puede quedar
desplazada, aunque todos los servidores acaban con el mismo texto). Los detalles están en [docs/PUERTA_DE_SALIDA.md](docs/PUERTA_DE_SALIDA.md).

## Requisitos

- Linux (probado en Ubuntu 24.04 sobre WSL2) con Python 3.12 y el módulo `venv`
  (`sudo apt install python3.12-venv`).
- `git`, para descargar el repositorio.
- Conexión a internet solo para descargar el repositorio e instalar las dependencias.

## Instalación

Se descarga el repositorio y, desde su raíz, se crea el entorno virtual:

```sh
git clone https://github.com/Br1Pire/concur.git
cd concur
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

Son 75 tests y tardan entre uno y dos minutos, porque varios arrancan Ray de verdad. Los de
`tests/test_sequence.py`, `test_convergence.py`, `test_oplog.py` y `test_ops.py` son
puros (sin Ray). `tests/test_contract.py` comprueba el contrato solo a través de la API.

## Ejecutar el sistema

```sh
python scripts/serve.py
```

Levanta tres réplicas (`nodo1`, `nodo2` y `nodo3`), cada una en su proceso, y la API HTTP en el
puerto 8000. Para parar, `Ctrl+C`. Hay dos páginas, porque hay dos papeles distintos.

**Panel de servidores** (`http://127.0.0.1:8000`). Un banco de pruebas: a la izquierda los
servidores y a la derecha clientes de prueba, a la vez en pantalla. Arriba, fijo, si los servidores
en red tienen el mismo texto.

- Cada servidor muestra su copia del documento, sus clientes y su estado: *en red*, *aislado* (una
  partición: atiende a sus clientes, pero no envía ni recibe) o *caído*.
- **Aislar** y **Reconectar** cortan o devuelven su red. **Matar** mata su proceso de golpe, como un
  `kill -9`: su copia se pierde y sus clientes reciben un error 503 hasta pasar a otro servidor.
  **Arrancar de nuevo** lo levanta vacío y con una identidad nueva, como en el experimento F1, y se
  pone al día solo. Un servidor caído sigue en el registro, igual que tras un fallo real.
- **Nuevo servidor** crea `nodo4`, `nodo5`...: arrancan vacíos y reciben el documento en la siguiente
  ronda de sincronización.
- Pulsar la ficha de un cliente permite **moverlo** a otro servidor o ver sus ediciones.
- **Nuevo cliente** abre un editor dentro del panel, al que el sistema asigna servidor por turnos.
  **Cerrar** lo mata: deja de mandar latidos y desaparece de su servidor a los 3 s.
- **Conectar un móvil** enseña el QR y la dirección para otros dispositivos.
- **Identidades y vectores** muestra la identidad de autor y el vector de versiones de cada servidor.

**Cliente** (`/client`). Un editor para una persona: pide un nombre y el sistema le asigna un
servidor. Arriba dice qué pasa con lo que escribes: *Enviado a nodo2*, *Enviando…*, *Sin compartir*
(su servidor está aislado) o *nodo2 no responde* (su servidor cayó: la caja se bloquea para no
perder nada y un botón pasa a otro servidor). También muestra las iniciales de quién más está
editando; el botón con tu inicial cambia el nombre o el servidor.

Qué probar:

1. Crea dos clientes en el panel y escribe en uno: en uno o dos segundos aparece en el otro y en
   todos los servidores, y arriba se lee que coinciden.
2. Aísla el servidor de uno de ellos y escribe en los dos: los textos divergen, porque los clientes
   de un servidor aislado solo se ven entre ellos (es una partición de red).
3. Reconéctalo: recibe lo que le faltaba, envía lo suyo y todo vuelve a coincidir.
4. Mata el servidor de un cliente: el cliente avisa de que su servidor no responde. Muévelo desde el
   panel o con su botón *Cambiar de servidor*.

La API también se puede usar con `curl`:

```sh
curl 127.0.0.1:8000/replicas
curl -X POST 127.0.0.1:8000/replicas/nodo1/insert -d '{"index":0,"char":"h","user":"Ana"}'
curl -X POST 127.0.0.1:8000/replicas/nodo3/offline
curl -X POST 127.0.0.1:8000/replicas/nodo3/online
```

Todas las operaciones y sus errores están en [docs/CONTRATO.md](docs/CONTRATO.md).

## Ver lo que pasa: logs e historia

Cada réplica escribe su propio log (una línea JSON por evento) en una carpeta por arranque,
`out/logs/serve/<fecha_hora>/`, que `serve.py` imprime al arrancar. Para leerlos sin abrir archivos:

- **Historia** (`http://127.0.0.1:8000/history`, o el enlace del panel): los logs de todos los
  servidores mezclados por tiempo y traducidos a frases ("nodo1 recibe la inserción de «h» hecha en
  nodo2 → aplicada"). Se filtra por servidor y por cliente; cada fila guarda el registro original.
- **Log**, en cada servidor del panel: la historia de ese servidor.
- **Ver sus ediciones**, en la ficha de cada cliente del panel, y **Ver mis ediciones**, en los ajustes
  del cliente: lo que escribió ese cliente y su llegada a los demás servidores.
- **Por la API:** `curl "127.0.0.1:8000/logs?replica=nodo1&user=Ana&limit=100"` (todos los filtros son opcionales).
- **En la terminal:** `tail -f out/logs/serve/<fecha_hora>/nodo1.jsonl`.

## Probar desde otros dispositivos de la red local

`serve.py` deja el sistema abierto a la red local e imprime la dirección para otros dispositivos y
un QR (el panel también los enseña, con **Conectar un móvil**):

```
  Panel de servidores:               http://127.0.0.1:8000
  Historia (logs de todos):          http://127.0.0.1:8000/history
  Logs de esta sesión:               out/logs/serve/2026-11-30_101500/
  Cliente para otros dispositivos:   http://192.168.1.35:8000/client
  (QR)
```

La dirección se abre en cualquier dispositivo de la misma red (otra laptop, o el móvil escaneando el
QR). Cada dispositivo es un cliente: no elige servidor, el sistema le asigna uno por turnos
(`POST /assign`), prefiriendo los que están en red, y el navegador recuerda cuál fue;
`/client?replica=nodo2` fuerza uno concreto. El nombre que pide aparece como `"user"` en el log de la
réplica junto a cada edición: es solo una etiqueta, no forma parte de la operación ni de su identificador.

Conviene tener en cuenta:

- **No hay autenticación.** Solo entra quien conoce la dirección, el puerto y las rutas, pero quien
  las conoce puede hacer todo lo que permite la API: leer el documento y los logs, editar, y usar el
  panel para aislar, matar o crear servidores. El nombre que pide el cliente es solo una etiqueta:
  cualquiera puede escribir el de otra persona. El modelo de confianza de esta versión es "confiamos
  en la red donde se ejecuta"; úsalo en una red de confianza. Si la red no lo es,
  `python scripts/serve.py --local` solo acepta conexiones de la propia máquina (sin QR ni móviles).
- **El dispositivo no guarda el documento:** si pierde la conexión con el servidor, no puede editar.
  El modo desconectado de esta versión es el de la réplica del servidor (*Aislar*, en el panel).
- **Escribir a la vez en el mismo sitio:** el cliente envía cada letra por posición. Si justo antes
  llegan letras de otra persona delante de esa posición, la letra puede caer desplazada. Los
  servidores convergen igual, pero el texto puede no ser el que cada uno quería. Se resuelve en la
  versión nativa enviando "después de la letra X" en vez de una posición.
- **La IP se detecta al arrancar:** es la de la interfaz con la ruta por defecto (la del router), así
  que funciona en cualquier red y no la confunde con la de una VPN. Si aun así no es la buena,
  `--ip <IP>` la fija a mano.
- **WSL2:** por defecto los demás dispositivos no llegan a WSL. Hay que activar
  `networkingMode=mirrored` en el `.wslconfig` de Windows y permitir el puerto 8000 en el firewall;
  así la IP que imprime `serve.py` es la del propio Windows. Desde Windows, mejor `127.0.0.1` que
  `localhost`: con WSL, `localhost` prueba antes IPv6 y cada conexión nueva tarda unos 200 ms.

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

## Versión nativa

`native/` es un módulo de Go que solo usa la librería estándar. Por ahora contiene:

- `internal/note`: el núcleo de réplica, que guarda el texto y los datos de una nota y hace que todas
  sus copias converjan. No usa red, disco ni reloj.
- `internal/store`: el almacén durable, que guarda las notas en el disco antes de aceptar cada cambio y
  las recupera al arrancar.
- `internal/api`: los mensajes del contrato y la base de la comunicación por HTTP.
- `internal/server`: lo que hace un servidor, que es guardar las ediciones de cada dispositivo y darle
  las que le faltan.
- `internal/client`: lo que hace un dispositivo, que es editar sin red y sincronizarse cuando puede.
- `cmd/concur-server` y `cmd/concur`: un servidor y un cliente de línea de comandos.
- `cmd/playground`: una página de prueba con el núcleo dentro del navegador.
- `cmd/writer`: un programa que escribe sin parar, para matarlo y ver que no se pierde nada.
- `e2e`: tests que arrancan los programas y los matan mientras trabajan.

Todavía hay un solo servidor, así que ninguna edición llega a estar confirmada (hacen falta tres). Y
aún no hay cuentas ni cifrado: el servidor se cree quién es cada dispositivo, y por eso solo escucha
en la propia máquina.

Necesita Linux, Go 1.27 y un compilador de C, que usa el detector de carreras
(`sudo apt install build-essential`):

```sh
cd native
go test -race ./...
```

### Editar sin conexión

Hacen falta tres terminales, las tres en `native/`. En la primera, el servidor, y en cada una de las
otras, un dispositivo de Alicia:

```sh
go run ./cmd/concur-server -dir ~/demo/n1
go run ./cmd/concur -user alice -dir ~/demo/portatil
go run ./cmd/concur -user alice -dir ~/demo/movil
```

1. En el portátil, `new` crea una nota y dice su id, `alice/` y 16 cifras. Una nota se nombra con las
   primeras cifras: si empiezan por `7f3a`, `insert 7f3a 0 hola` escribe al principio.
2. En el móvil, `list` y `read 7f3a` ya la enseñan, e `insert 7f3a end  a todos` escribe al final.
3. Se mata el servidor con `pkill -9 concur-server` y se sigue escribiendo en los dos. `status` dice
   cuántas ediciones están solo en el dispositivo y cuántas tiene ya el servidor.
4. Se vuelve a arrancar el servidor con la misma orden. En un segundo los dos tienen lo de ambos.

Con `help` se ven todas las órdenes. Si se le da una al arrancar, como en
`go run ./cmd/concur -dir ~/demo/movil read 7f3a`, el programa solo hace eso y acaba.

`load` simula muchos dispositivos que escriben a la vez. Al acabar comprueba que todos tienen el mismo
texto y que no falta ni se repite un carácter, e imprime lo que ha medido. Se puede matar y arrancar
el servidor mientras tanto:

```sh
go run ./cmd/concur -user alice load -clients 20 -for 30s
```

El servidor escribe su log en la salida estándar, una línea JSON por evento. Cada edición lleva su id
(`contador@autor`): buscándolo se ve cuándo llegó, cuándo se guardó y a quién se envió. A un
dispositivo que no tenía la nota se le envía entera, y esa línea no lleva los ids, sino cuántas
ediciones de cada autor recibe.

### Las piezas por separado

```sh
go run ./cmd/playground    # y abrir http://localhost:8090
go run ./cmd/writer ~/prueba
```

En la página hay dos réplicas de la misma nota. Se escribe en las dos a la vez, se pulsa el botón
para que se pasen las operaciones, y las dos quedan con el mismo texto.

`writer` va diciendo cuántas operaciones tiene guardadas. Si se mata desde otra terminal con
`pkill -9 writer` y se vuelve a arrancar con el mismo directorio, tiene que encontrar, como mínimo,
las últimas que dijo. Un test hace lo mismo en momentos al azar, y se le puede pedir que lo repita
más veces: `go test ./cmd/writer -v -kills 250` son mil muertes.

Uno de los tests aplica operaciones hechas con el núcleo del prototipo y comprueba que sale el mismo
texto. Para hacer otras, desde la raíz del repositorio: `python scripts/phase1_cases.py`.

## Estructura

```
concur/     código del prototipo
native/     versión nativa en Go, sin Ray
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
- [INFORME.md](docs/INFORME.md): arquitectura de la versión nativa.
- [CONTRATO-2.0.md](docs/CONTRATO-2.0.md): lo que tiene que cumplir la versión nativa.
