# Concur sin Ray: informe de arquitectura

**Proyecto P15, editor colaborativo offline distribuido.** Segunda entrega del proyecto final de Sistemas Distribuidos 2026. Diciembre de 2026.

Concur es un servicio de notas de texto colaborativas que funcionan sin conexión. Cada persona tiene sus notas y puede compartir cualquiera de ellas con otras. Cada dispositivo guarda su propia copia de las notas a las que tiene acceso y edita sobre ella al instante, haya red o no. Cuando recupera la conexión, intercambia con los servidores lo que falte, hasta que todas las copias coinciden.

La primera entrega fue un prototipo sobre Ray, descrito en [ARQUITECTURA.md](ARQUITECTURA.md), [DEPENDENCIAS.md](DEPENDENCIAS.md) y [PUERTA_DE_SALIDA.md](PUERTA_DE_SALIDA.md). Era pequeño a propósito: un solo documento, réplicas que vivían en el servidor (desconectarse era un interruptor), nada que sobreviviera a la caída de un proceso y ninguna autenticación. Este informe describe la versión nativa que lo sustituye: qué promete el servicio, de qué piezas está hecho, cómo viaja una edición desde el dispositivo hasta los servidores y qué ocurre cuando fallan dos componentes a la vez.

Toda la parte distribuida (comunicación, membresía, detección de fallos, replicación, reintentos, durabilidad, acuerdo y seguridad) la implementa código propio en Go, con su librería estándar. Ninguna biblioteca ni servicio externo toma decisiones distribuidas por el sistema.

Las secciones 1 a 5 siguen el modelo de informe del curso, y el anexo A recoge las decisiones de diseño en la tabla que pide la metodología. «Cap. N» remite a los capítulos del curso.

## 1. Servicio y garantías

### 1.1 Clientes

El servicio tiene dos tipos de cliente. El principal es una página web que se abre en el navegador. Lleva dentro una réplica completa de las notas del usuario, escrita en Go y compilada a WebAssembly, y guarda su estado en el almacenamiento del navegador, así que puede editar sin red. El segundo es un cliente de línea de comandos que ejecuta el mismo código en Go y guarda su estado en un archivo; se usa en los experimentos y para generar carga.

Cada dispositivo de un usuario es un **autor** distinto, identificado como `usuario/dispositivo`, por ejemplo `alice/7f3a`. Una misma cuenta abierta en un portátil y en un móvil son, por tanto, dos autores.

El administrador, que arranca los servidores, consulta su estado e inyecta fallos en los experimentos, no es un cliente del servicio: usa herramientas de operación.

### 1.2 Operaciones

| Grupo | Operación | Qué hace | Qué necesita |
|---|---|---|---|
| Cuentas | Registrarse | crea una cuenta con un nombre de usuario único y una contraseña | un servidor que alcance a la mayoría (3 de 5) |
| | Iniciar sesión | da una sesión a un dispositivo | un servidor vivo que ya conozca la cuenta |
| | Cerrar sesión | en este dispositivo, o en todos a la vez | en este, nada; en todos, mayoría |
| | Cambiar la contraseña | cierra también las sesiones de los demás dispositivos | la contraseña actual, y mayoría |
| Notas | Crear, abrir, leer y editar | editar es insertar o borrar caracteres | nada |
| | Borrar y restaurar | la nota va a la papelera, de donde se puede restaurar durante 30 días | nada |
| Compartir | Añadir un miembro | por nombre de usuario, con rol de editor o de lector | un servidor vivo, para buscar el nombre |
| | Cambiar un rol o quitar un miembro | solo lo hace el dueño | nada |
| | Salir de una nota | un miembro se quita a sí mismo | nada |
| Sincronización | Intercambiar ediciones | enviar las propias y recibir las ajenas | un servidor vivo |
| | Consultar el estado | de cada edición (en el dispositivo, enviada o confirmada) y de la conexión | nada |

"Nada" quiere decir que la operación se hace en la réplica del dispositivo y llega a los demás en la siguiente sincronización. Así se declara, operación por operación, qué sigue disponible sin red.

Cada edición se convierte en una **operación** con un identificador único que nunca cambia, de la forma `contador@autor`, por ejemplo `42@alice/7f3a`; el contador es un reloj de Lamport (cap. 6). Una inserción indica qué carácter añade y detrás de qué carácter va, que es su **ancla**; un borrado indica qué carácter borra. Además, cada autor numera de forma consecutiva sus operaciones en cada nota (1, 2, 3…), y cada réplica resume lo que tiene con un **vector de versiones**: para cada autor, hasta qué número ha recibido. Una edición está **confirmada** cuando está guardada en disco en al menos 3 de los 5 servidores.

Todas las peticiones van sobre HTTPS con cuerpos JSON. Son estas, y el [contrato 2.0](CONTRATO-2.0.md) fija sus formatos y sus errores:

| Petición | Para qué |
|---|---|
| `POST /v1/accounts` | registrarse |
| `POST /v1/sessions` | iniciar sesión en un dispositivo |
| `POST /v1/accounts/<id>/password` | cambiar la contraseña |
| `POST /v1/accounts/<id>/logout-all` | cerrar la sesión en todos los dispositivos |
| `GET /v1/users?name=<nombre>` | buscar a una persona para compartir una nota |
| `POST /v1/sync` | sincronizar todas las notas del dispositivo en una sola petición |
| `GET /v1/cluster` | obtener la lista de los cinco servidores |

### 1.3 Garantías

| | Garantía | Tipo |
|---|---|---|
| G1 | **Leo lo que escribo.** Una edición se ve en la réplica del cliente en cuanto se hace, sin esperar a ningún servidor. | seguridad |
| G2 | **Escritura local siempre disponible.** Un cliente con rol de editor edita aunque no alcance ningún servidor, y lo editado se conserva en el dispositivo. | disponibilidad |
| G3 | **Convergencia.** Dos réplicas, de cliente o de servidor, que han recibido las mismas operaciones muestran el mismo texto, sea cual sea el orden en que llegaron y aunque alguna llegara repetida. | seguridad |
| G4 | **Sin pérdida ni duplicación.** Todo carácter insertado y no borrado aparece exactamente una vez, todo carácter borrado deja de aparecer y no reaparece, y lo que un autor escribe seguido conserva su orden. | seguridad |
| G5 | **Idempotencia.** Recibir otra vez una operación ya recibida no cambia nada. | seguridad |
| G6 | **Dependencia directa.** Una operación no se hace visible antes que aquello de lo que depende: el carácter detrás del que se inserta, o el que se borra. Mientras tanto, espera. | seguridad |
| G7 | **Reconciliación al reconectar.** Al recuperar la conexión, el cliente recibe lo que se perdió y envía lo que hizo mientras estaba desconectado. | disponibilidad |
| G8 | **Durabilidad de lo confirmado.** Una edición confirmada está en disco en al menos 3 de los 5 servidores. Sobrevive a la caída y el reinicio de cualquier número de servidores, y a la pérdida del disco de dos de ellos. Lo mismo vale para una cuenta creada. | seguridad |
| G9 | **Nivel dos.** Con dos componentes caídos a la vez (dos servidores, dos clientes, o uno de cada), todo cliente que alcance un servidor vivo sigue editando, recibiendo ediciones ajenas, obteniendo confirmaciones, iniciando sesión y registrando cuentas, y toda edición confirmada sigue disponible. Si uno de los caídos es el líder de cuentas, el registro se detiene unos segundos, mientras se elige otro. | disponibilidad |
| G10 | **Acceso y autoría.** Solo los miembros de una nota la leen, y solo su dueño y sus editores la modifican. Solo el dueño cambia la lista de miembros, aunque cada miembro puede quitarse a sí mismo. Nadie crea operaciones a nombre de otro. | seguridad |
| G11 | **Nombres únicos.** Nunca hay dos cuentas con el mismo nombre de usuario. A cambio, registrarse puede no estar disponible si el servidor no alcanza a la mayoría. | seguridad |

Las garantías de seguridad se cumplen siempre, sea cual sea el comportamiento de la red y de los tiempos. Las de disponibilidad dicen qué sigue funcionando y bajo qué condiciones; son las que la campaña de fallos mide con tiempos.

**Modelo de consistencia.** Para el texto de las notas, el sistema ofrece consistencia eventual, que el cap. 9 describe como una promesa de convergencia, y en una forma más fuerte que la mínima: las réplicas pueden diferir mientras les faltan operaciones, pero dos réplicas que han recibido las mismas tienen el mismo texto, sin necesidad de coordinarse para decidirlo (G3). Cada cliente tiene además tres garantías centradas en el cliente:
- lee lo que escribe (G1);
- sus lecturas son monótonas: su réplica solo avanza y no vuelve a un estado anterior aunque cambie a un servidor más atrasado;
- sus escrituras son monótonas: los servidores aceptan las operaciones de cada autor en el orden en que las hizo.

Las cuentas siguen otro modelo. Sus cambios pasan por un log replicado con un único orden (Raft), aunque el inicio de sesión lee la copia de cada servidor, que puede ir unos instantes atrasada.

### 1.4 Historias observables

```
Permitida: editar sin conexión y sincronizar después
  alicia, sin red:  insert(0, "x") -> lee "x"; estado "en el dispositivo"
  alicia, con red:  sync           -> estado "enviada"
                    sync           -> estado "confirmada"
  bob:              sync           -> lee "x"

Permitida: inserciones concurrentes (ninguno ha visto la del otro)
  alicia: insert(0, "x")    bob: insert(0, "y")
  tras sincronizar, los dos leen "yx"
  (o los dos "xy": el contrato no fija cuál, solo que es el mismo)

Permitida: partición entre {n1, n2} y {n3, n4, n5}
  en el lado de 2:   registrar "ana" -> "no se puede registrar ahora"
  en el lado de 3:   registrar "ana" -> cuenta creada
  en los dos lados:  se sigue editando; lo editado en el lado de 2 queda sin
                     confirmar hasta que se repare la red

No permitidas
  tras recibir las mismas operaciones, alicia lee "yx" y bob lee "xy"     (viola G3)
  una edición confirmada desaparece al perder el disco de dos servidores  (viola G8)
  dos cuentas con el nombre "ana"                                        (viola G11)
  mallory envía una operación con autor alice/7f3a y se acepta           (viola G10)
```

### 1.5 Lo que no se garantiza

- **Cuándo se converge.** Se garantiza que dos réplicas coinciden cuando han recibido lo mismo, pero no en cuánto tiempo ocurre, ni que dos réplicas muestren lo mismo en el mismo instante.
- **Causalidad completa y orden global.** Solo se respeta la dependencia directa (G6). Tampoco se promete cuál de dos inserciones concurrentes en el mismo sitio va primero, solo que es la misma en todas las réplicas.
- **Lo no confirmado de un dispositivo que pierde sus datos.** Si se borran los datos del navegador, o el archivo del cliente, antes de confirmar, eso se pierde.
- **Revocación inmediata.** Si el dueño quita a Bob de una nota, cada servidor lo aplica en cuanto se entera, que con red es cuestión de milisegundos. Lo que Bob escribió antes de que su servidor lo supiera se conserva; lo que escriba después se rechaza, y su dispositivo le ofrece guardarlo como nota propia. Durante una partición, el lado que no se ha enterado puede seguir aceptándole. Con las cuentas pasa lo mismo: un servidor aislado puede seguir aceptando una contraseña cambiada o una sesión ya cerrada, y no reconocer la contraseña nueva, hasta reconectarse.
- **Restaurar a última hora durante un aislamiento largo.** Si un servidor acepta que se restaure una nota y no consigue pasarlo a los demás antes de que borren sus datos, gana el borrado (3.1).
- **Servidores con la fecha equivocada.** Los plazos de la papelera y de las sesiones se miden con la hora de los servidores. Uno que vaya más de 7 días adelantado puede borrar para siempre una nota que aún se podía restaurar, y cualquier desajuste adelanta o retrasa la caducidad de las sesiones.
- **Dos copias de un mismo dispositivo.** Si se copian los datos de un cliente a otro sitio, o se restaura una copia antigua, pueden salir dos operaciones distintas con el mismo número, y las réplicas de esa nota quedarían distintas sin aviso. Un dispositivo nuevo inicia sesión; no se copia de otro.
- **Servidores maliciosos** (fallos bizantinos). Quedan fuera del modelo de confianza (2.6).
- **Formato enriquecido, adjuntos y recuperación de una contraseña olvidada.** No existen.

**La interfaz no forma parte del contrato.** Toda la parte distribuida está en la réplica: la interfaz solo llama a la réplica local y nunca habla con la red. Lo que el cliente pueda ofrecer además de estas garantías, como búsqueda, presencia o cursores de otros usuarios, o versiones antiguas de una nota, no se promete. Si existe, es aproximado y puede faltar sin que se rompa ninguna garantía.

### 1.6 Cambios respecto al contrato de la Fase 1

El contrato pasa de la [versión 1.6](CONTRATO.md) a la [2.0](CONTRATO-2.0.md). Es un cambio incompatible y justificado: P15 pide que las réplicas vivan en los clientes, y la Fase 1 las simulaba en el servidor. G1 a G7 se mantienen; lo que cambia es dónde está la réplica, que ahora es también cada dispositivo (en la versión 1.6, "réplica" quería decir nodo servidor). Las operaciones dejan de ser "inserta en la posición i de la réplica r" y pasan a tener id propio, y las de banco de pruebas de la Fase 1 (matar o crear réplicas, mover clientes) pasan a las herramientas de operación. Se añaden G8 a G11, junto con varias notas, cuentas y roles.

Para que convivan clientes con páginas antiguas en caché y servidores nuevos, la API va bajo `/v1/` e ignora los campos desconocidos. Un cambio incompatible abriría `/v2/` junto a `/v1/`, y una versión que ya no se admite recibe un error explícito, para que el cliente pida actualizarse sin perder lo pendiente. El formato guardado en el dispositivo lleva número de versión, y los ids de las operaciones no cambian nunca.

## 2. Arquitectura sin Ray

### 2.1 Vista general

```
 DISPOSITIVOS                                     NODOS SERVIDORES (5, iguales)

 [navegador]                                         n1 ---- n2
   interfaz                                          |  \  /  |
   réplica (Go -> WebAssembly)  --- HTTPS + JSON --> |   n5   |
   almacenamiento del navegador <-- cada 0,5 s ----- |  /  \  |
                                                     n3 ---- n4
 [cliente CLI]
   réplica (Go) + archivo                         entre servidores (HTTPS + JSON):
                                                    - envío inmediato de lo nuevo
 cada cliente usa un servidor y cambia              - anti-entropía cada 1 s
 a otro si el suyo no responde                      - latidos cada 0,5 s
                                                    - Raft, solo para las cuentas
```

Hay dos clases de componentes con estado. Los **dispositivos**, donde nacen las ediciones, pueden pasar días sin red. Los **cinco nodos servidores** guardan todo en disco, se reparten lo nuevo y deciden qué está confirmado. Para las notas, los cinco servidores son iguales y ninguno manda sobre los demás. Para las cuentas, que tienen un invariante que exige acuerdo, esos mismos cinco servidores eligen un líder con Raft.

### 2.2 Nodos y procesos

Un nodo servidor es un proceso `concur-server` con su directorio de datos y su puerto. Los cinco ejecutan el mismo programa con distinta configuración. Dentro de ese proceso están el núcleo de réplica, el almacén durable, la API de sincronización, las sesiones y la autorización, el directorio de cuentas, el replicador, la anti-entropía, la membresía y el detector de fallos, el control de admisión y la observabilidad (fichas 3.1 a 3.10).

Los cinco nodos comparten una configuración: la lista fija de servidores (id y dirección de cada uno), el secreto del clúster, con el que se firman las sesiones y las llamadas entre servidores, y la autoridad de certificación (CA) del clúster para TLS. Cada nodo tiene un id fijo, de `n1` a `n5`, y un número de **encarnación** que se crea junto con su directorio de datos. La instalación crea los cinco directorios y anota en la configuración con qué encarnación nació cada nodo. Si un nodo vuelve sin su disco, crea otra encarnación, y los demás saben que ya no tiene lo que tenía (3.2). Como no es la anotada, tampoco vota en Raft (3.5).

Un dispositivo es un proceso, sea una pestaña del navegador o el cliente CLI, con su almacenamiento. Dos pestañas abiertas a la vez son dos dispositivos (3.11).

Como cada nodo aloja un solo proceso, la caída del nodo y la de su proceso solo se diferencian en el disco: si cae el proceso, el disco sobrevive; si se pierde el nodo, puede perderse también su disco. El diseño cubre los dos casos.

### 2.3 Canales

| Canal | De → a | Qué lleva | Cuándo | Plazo |
|---|---|---|---|---|
| Sincronización | cliente → su servidor | `POST /v1/sync`: los vectores y las operaciones propias nuevas; de vuelta, lo que le falta al cliente, las confirmaciones y los cambios de acceso | cada 0,5 s y justo después de editar | 2 s |
| Cuentas | cliente → cualquier servidor | el registro, el cambio de contraseña y el cierre de sesión en todos, que el servidor pasa al líder de cuentas; el inicio de sesión, que resuelve el propio servidor | a petición | 2 s |
| Página | navegador → cualquier servidor | los archivos de la página | la primera visita; después, desde la copia que guarda el navegador | — |
| Lista de servidores | cliente → servidor | `GET /v1/cluster` | la primera visita y al arrancar | 2 s |
| Envío inmediato | servidor → los demás | las operaciones recién guardadas; responden con su vector | al guardar algo nuevo | 1 s |
| Anti-entropía | servidor ↔ un compañero al azar | resúmenes, vectores, lo que falte y, si hace falta, una instantánea | cada 1 s | 2 s |
| Latidos | servidor → los demás | id, encarnación y versión del protocolo | cada 0,5 s | — |
| Raft | servidor ↔ servidor | `RequestVote` y `AppendEntries` | en las elecciones; el líder, cada 0,5 s | 1 s |
| Operación | administrador → servidor | `GET /v1/status` e interruptores de fallos | a petición | — |

Todos los canales van sobre HTTPS con la CA del clúster, llevan cuerpos JSON en rutas `/v1/`, ignoran los campos desconocidos y tienen un plazo explícito en cada llamada. Las llamadas entre servidores van además firmadas con el secreto del clúster (HMAC). Los plazos de la tabla son valores iniciales, que se ajustan con las mediciones de la campaña de fallos.

### 2.4 Lo que hacía Ray y quién lo hace ahora

Las filas son las del mapa de dependencias de la Fase 1 ([DEPENDENCIAS.md](DEPENDENCIAS.md)), más una nueva al final.

| Requisito | Con Ray (Fase 1) | Sin Ray |
|---|---|---|
| Ejecución remota | llamada a un método de un actor | peticiones HTTPS con plazo explícito; al vencer, sospecha y reintento en otro servidor |
| Nodo con estado | actor | proceso `concur-server`, con el estado en memoria y en disco |
| Concurrencia dentro de un nodo | el actor atiende una llamada cada vez | goroutines y un cerrojo por nota, sin llamadas de red con el cerrojo tomado |
| Arranque y reparto | `ray.init` | archivo de configuración y un guion que lanza los cinco nodos |
| Serialización | Ray | JSON con la librería estándar |
| Descubrimiento y membresía | actor `Registry` | lista estática de cinco servidores, publicada en `GET /v1/cluster` |
| Detección de fallos | error al llamar a un actor muerto | latidos entre servidores y plazos en el cliente |
| Reinicio tras un fallo | `max_restarts` | a mano o por guion; el nodo vuelve desde su disco |
| Reintentos | nadie | el cliente reintenta con el mismo id y cambia de servidor; entre servidores, la anti-entropía |
| Identidad de autor | id nuevo en cada arranque | `usuario/dispositivo`, guardado con el estado del dispositivo |
| Ordenación y causalidad | código propio | el mismo: reloj de Lamport, número por autor y dependencia directa |
| Replicación y convergencia | código propio, en el servidor | el mismo CRDT, ahora también en cada cliente |
| Diseminación y reconciliación | un hilo externo dirigía las rondas | cada servidor por su cuenta: envío inmediato y anti-entropía |
| Modo desconectado | un interruptor | real: el cliente edita sin ningún servidor alcanzable |
| Estado durable | nadie | log con suma de comprobación, fsync antes de responder e instantáneas; confirmación en 3 de 5 |
| Monitoreo y evidencia | log JSON por réplica | logs JSON con ids estables, el id de operación como traza y `GET /v1/status` |
| Seguridad | nadie | cuentas, sesiones firmadas, roles por nota, auditoría, TLS y límites de admisión |
| Ejecución local reproducible | `ray.init` | binarios Go, un guion y `go test ./...` con `-race` |
| **Acuerdo sobre nombres únicos** (nuevo) | no existía | Raft propio entre los cinco servidores, solo para las cuentas |

Ray aportaba procesos, llamadas remotas, serialización, arranque, reinicio y un error cuando moría un proceso, y todo eso lo hace ahora código propio. Lo que ni Ray ni la Fase 1 tenían, y el diseño añade, es durabilidad, detección de fallos, reintentos con una semántica definida, seguridad y acuerdo.

### 2.5 Cuatro decisiones que dan forma al diseño

Las decisiones que afectan a un solo componente se explican en su ficha de la sección 3. Las cuatro de este apartado afectan a todo el sistema.

#### 2.5.1 Las réplicas viven en los clientes

P15 pide que los clientes mantengan réplicas locales, apliquen los cambios al instante y sigan trabajando desconectados. Un cliente delgado, que solo muestra lo que tiene el servidor, no puede hacer nada de eso sin red. Por eso cada dispositivo tiene su propia réplica de las notas a las que tiene acceso.

En el navegador, esa réplica es el mismo código Go que usan los servidores, compilado a WebAssembly, algo que Go hace de serie (`GOOS=js GOARCH=wasm`). Así hay una sola implementación del algoritmo de convergencia, y lo que prueban los tests es exactamente lo que corre en el dispositivo. Reescribirla en JavaScript obligaría a mantener dos implementaciones y a demostrar que se comportan igual.

Esta decisión resuelve además dos preguntas que dejó abiertas la Fase 1 ([PUERTA_DE_SALIDA.md](PUERTA_DE_SALIDA.md)). El cursor se ancla al id de un carácter, que la réplica local conoce, y ya no salta con los cambios remotos. Y la API se vuelve idempotente: el cliente ya no pide "inserta en la posición i", sino que envía operaciones con un id propio.

#### 2.5.2 Cinco servidores sin líder, y una edición confirmada en tres de ellos

Para replicar las notas entre servidores se consideraron tres esquemas: primario y respaldos, un log común de ediciones ordenado por consenso, y servidores sin líder. Se eligen servidores sin líder, todos con todas las notas. El CRDT ya garantiza que las réplicas convergen sin acordar un orden (G3), y cualquier esquema con líder haría que el lado de una partición que no lo alcanza dejara de aceptar ediciones, justo lo contrario de lo que pide un editor sin conexión. Además, sin roles, cualquier par de servidores caídos se comporta igual que cualquier otro, lo que simplifica el análisis de la sección 5. Es el caso para el que el cap. 9 recomienda los CRDT: datos cuya semántica permite progresar de forma independiente y fusionar con seguridad.

Esto no quiere decir que no haya coordinación. El CRDT evita acordar el orden de las ediciones, pero los servidores siguen coordinándose para dos cosas: contar copias, para saber qué está confirmado, y reparar diferencias con la anti-entropía (3.7).

**Cuántos servidores y cuántas copias.** El requisito de nivel dos pide seguir funcionando con dos componentes caídos a la vez. Con N servidores y W copias en disco para dar una edición por confirmada:

| N, W | Con dos servidores caídos |
|---|---|
| 3, W = 1 | Se sigue confirmando, pero una edición confirmada puede estar solo en un servidor caído: nadie la ve hasta que vuelva, y si se pierde su disco, se pierde. |
| 3, W = 2 | No se puede confirmar nada: queda un solo servidor. |
| 4, W = 2 | Se sigue confirmando, pero si caen justo los dos servidores que tenían una edición, esa edición deja de estar disponible. |
| **5, W = 3** | **Se sigue confirmando, y toda edición confirmada sigue en algún servidor vivo.** |

La regla general, para tolerar f fallos, tiene dos partes. Una edición confirmada tiene que estar en f + 1 servidores, para que, aunque caigan f, quede una copia viva. Y tiene que haber al menos W + f servidores, para que con f caídos queden W con los que seguir confirmando. Con f = 2 salen W = 3 y N = 5, el mínimo que cumple las dos condiciones.

Un servidor sabe cuántas copias hay de una operación sin enviar mensajes nuevos. Guarda el último vector que conoce de cada compañero, que le llega en las respuestas del envío inmediato y de la anti-entropía. Si el vector del servidor s para una nota tiene al autor A en k o más, s tiene en disco la operación k de A, porque un vector solo cuenta lo que ya se escribió con fsync (3.2). Cuando tres servidores, contando el propio, cumplen eso, la operación está confirmada. Un vector conocido puede ir atrasado, pero nunca adelantado, así que el cálculo puede confirmar tarde, pero nunca confirma de más.

En una partición, el lado con tres o más servidores sigue confirmando. El otro lado sigue aceptando ediciones, que quedan pendientes de confirmar hasta que se repare la red. N y W son parámetros de despliegue, y la campaña puede comparar W = 1 con W = 3.

#### 2.5.3 El texto se edita sin coordinación; los nombres de usuario necesitan consenso

El texto de una nota no tiene más invariante que la convergencia, y por eso los dos lados de una partición pueden seguir editando: el CRDT junta después lo que hizo cada uno. Con los nombres de usuario no pasa lo mismo, porque no puede haber dos cuentas con el mismo nombre. Si cada lado de una partición aceptara un registro de `ana`, al reconectar las réplicas convergerían, pero a un estado con dos `ana`. El cap. 9 lo resume así: «Los CRDT ayudan a la convergencia; los invariantes determinan cuándo puede evitarse coordinación con seguridad», y «converger después no repara el hecho de que ya se aceptó una operación inválida». Reservar un nombre es acordar un único valor, es decir, un problema de consenso (cap. 7).

Se consideraron tres opciones:
- dejar registrar en los dos lados y, al reconectar, resolver el conflicto con una regla determinista (gana el registro de id menor), pidiendo al otro usuario que cambie de nombre;
- un quórum de reservas sin consenso, en el que cada servidor acepta la primera reserva que ve; si los votos se reparten 2 a 2, nadie llega a 3 y el nombre queda bloqueado, y evitarlo exige números de propuesta, que es reinventar Paxos;
- consenso.

Se elige el consenso, con un Raft implementado en el propio código, entre los mismos cinco servidores y solo para las cuentas. El precio es que, en el lado minoritario de una partición, nadie puede registrarse. Esta opción no afecta a menos personas que la primera, porque afecta a todo el que intente registrarse en ese lado, pero a cada una le hace menos daño, y nunca con efecto retroactivo: un "ahora no se puede registrar" en el momento es preferible a pedirle a alguien, días después, que cambie un nombre que quizá ya usó para compartir notas. Como las particiones son ocasionales y cada persona se registra una sola vez, el precio se paga pocas veces. Y como registrarse necesita red en cualquiera de las tres opciones, la elección no resta nada al trabajo sin conexión.

El cap. 7 pide usar consenso solo cuando el problema necesita de verdad un único orden replicado, y justificar su coste. La ficha del directorio de cuentas (3.5) responde las cinco preguntas que el curso plantea a todo diseño con consenso.

#### 2.5.4 Reintentar es seguro: el id de la operación es el id de la petición

Un cliente que no recibe respuesta no sabe si su petición tuvo efecto. Puede que el servidor la guardara y cayera antes de responder, que es el escenario del curso de respuesta perdida tras un efecto exitoso (F8), o que la misma operación llegue dos veces por caminos distintos (F9, entrega duplicada). En Concur, el id de cada operación hace también de id de petición. Cada servidor acepta las operaciones de cada autor en orden, nota por nota (la k + 1 solo si ya tiene la k), así que su vector dice exactamente qué tiene, y una operación ya conocida se reconoce por su número y se ignora. Un solo mecanismo resuelve los dos escenarios, sin una tabla aparte de peticiones ya vistas.

El efecto y la marca de "ya vista" son, además, atómicos. La línea del log que guarda la operación es a la vez las dos cosas, y no hay ningún instante en que exista una sin la otra. Por eso un servidor que cae y vuelve recuerda exactamente lo que ya había aceptado.

A cambio, un dispositivo no puede dar el mismo número a dos operaciones distintas: los servidores que ya tuvieran una ignorarían la otra, y quedarían textos distintos con vectores iguales. Tampoco puede reutilizar el número de una operación que un servidor rechazó, porque otro pudo haberla aceptado antes.

Con esa base, el cliente puede reintentar siempre con los mismos ids y cambiar de servidor sin riesgo de duplicar nada; su política concreta está en 3.11. El retroceso exponencial y el jitter sirven para no saturar a los servidores, pero no evitan los efectos duplicados; de eso se encarga el id (cap. 4). Entre servidores no hay colas de reintento: lo que no llegó lo repara la anti-entropía, que siempre pregunta "¿qué te falta?", y así no se amplifican los reintentos (F17). En las cuentas cumplen el mismo papel el id de la cuenta, que crea el cliente, y el número de sesión (3.5).

Ninguna capa inferior repite peticiones con efecto por su cuenta. El cliente HTTP de la librería estándar de Go solo reenvía un POST si no llegó a escribir nada en una conexión reutilizada, es decir, si el servidor no lo recibió; las peticiones GET sí puede repetirlas, pero son lecturas. Y si alguna capa repitiera una operación, la idempotencia haría que no tuviera efecto.

### 2.6 Modelo de confianza

Con el esquema del cap. 12:

| | |
|---|---|
| **Activos** | el texto de las notas; las cuentas, de cuyas contraseñas solo se guarda un verificador PBKDF2 con sal; las sesiones; el secreto del clúster y la clave de la CA |
| **Principales** | los usuarios con sus dispositivos; los nodos servidores; el administrador |
| **Atacante considerado** | alguien en la misma red que observa, repite o inyecta tráfico; un usuario autenticado que intenta leer o escribir notas ajenas, o escribir a nombre de otro; un cliente que envía demasiado |
| **De confianza** | los cinco servidores y su administrador |
| **Fronteras** | dispositivo ↔ servidor: TLS, sesión firmada y autorización en el servidor que recibe; servidor ↔ servidor: TLS y firma con el secreto del clúster |
| **Fuera de alcance** | servidores maliciosos (fallos bizantinos); un miembro legítimo que borra texto, que es un uso legítimo; un dispositivo robado y desbloqueado; la denegación de servicio a nivel de red |

Las defensas responden a ese atacante:
- TLS con la CA del clúster impide observar o alterar el tráfico.
- Las sesiones van firmadas con HMAC y caducan, y cada servidor las comprueba por su cuenta (3.4).
- Autenticar y autorizar son pasos distintos (cap. 12). La sesión dice quién es el usuario, y el servidor que recibe cada operación comprueba además que el autor es el de la sesión y que su rol en la nota le permite hacerla. Cada rechazo deja un evento de auditoría, como pide el escenario de operación no autorizada (F20).
- Repetir una petición capturada no tiene efecto, por la idempotencia de 2.5.4 (F21, repetición de una mutación autenticada).
- Los límites de admisión acotan lo que puede enviar un cliente (3.9).

En la Fase 1, la única protección era escuchar solo en la máquina local, y el cap. 12 advierte de que la ubicación no puede ser la única identidad de seguridad. Como un CRDT no decide si una actualización estaba autorizada (cap. 12), la comprobación se hace antes de aceptar la operación, no después de fusionarla. No se cubren servidores bizantinos: el curso pide no elegir un modelo de fallos más fuerte sin un requisito que lo exija, y ningún requisito del proyecto lo hace.

### 2.7 Despliegue e inyección de fallos

Cada nodo servidor es un proceso con su directorio de datos y su puerto, y un guion arranca los cinco en Linux (WSL2 en el ordenador de desarrollo). Los nodos no se reinician solos: se reinician a mano o con el guion, para controlar el momento exacto en los experimentos. Una caída se provoca con `kill -9`, y la pérdida de un nodo con su disco, matando el proceso y borrando su directorio. El guion de instalación crea los cinco directorios de datos, anota sus encarnaciones en la configuración y crea la CA del clúster. Al arrancar, cada servidor recibe un certificado para sus direcciones, firmado por esa CA. El cliente CLI reconoce la CA por su huella, y el navegador confía en ella una vez instalada en el sistema.

Los fallos se inyectan sobre todo dentro de la propia aplicación, con interruptores que solo existen si el servidor arranca con una bandera explícita:
- bloquear a ciertos compañeros o clientes, para crear una partición;
- retrasar mensajes;
- descartar un porcentaje de mensajes;
- caer justo después del fsync y antes de responder (F8).

Para los nodos lentos y la pérdida de paquetes (F3 y F4) se usa `tc netem` sobre la red real, con espacios de nombres de red (`ip netns`) para aislar a cada nodo si hace falta. No se usan contenedores: el curso los declara opcionales, y en un mismo ordenador tampoco simularían máquinas distintas, porque compartirían kernel, CPU y disco.

### 2.8 Lo que no se hace, y por qué

- **Consenso o líder para las notas.** El CRDT no necesita acordar un orden, y un líder haría que la minoría dejara de editar (2.5.2). El consenso se usa solo para las cuentas (2.5.3).
- **Sharding y transacciones entre notas (2PC).** Las notas son pequeñas, y replicarlas enteras cuesta poco. Repartirlas obligaría a decidir propietarios y ubicación sin ganar nada a esta escala, y no hay operaciones que afecten a varias notas a la vez (cap. 11).
- **Membresía dinámica de servidores y cambios de configuración de Raft.** El conjunto de servidores es fijo en cada despliegue, y cambiarlo es una operación administrativa con reinicio.
- **Compactación del log de Raft.** Solo guarda cuentas, y es pequeño.
- **Reinicio automático de nodos.** Se reinician a mano o con el guion, para controlar el momento en los experimentos.
- **Scheduling.** No hay trabajos que repartir. La única elección de ubicación es qué servidor usa cada cliente, y la hace el propio cliente, al azar entre los que responden.
- **Servidores bizantinos y revocación inmediata.** Quedan fuera del modelo de confianza (2.6 y 1.5).
- **Quitar las marcas de borrado.** Rompería la convergencia con clientes desconectados (3.1).

**Expulsión por inactividad: analizada y no implementada.** Permitiría quitar marcas de borrado: se da de baja a un dispositivo que lleva demasiado tiempo sin aparecer, y se quitan las marcas que ya vieron todos los demás. Exigiría tres cosas:
- que los cinco servidores se comprometan en disco a no aceptar al expulsado sin que se rehaga, de modo que con un servidor caído la recolección se detiene;
- una condición de purga exacta, porque no se puede quitar una marca de la que cuelga algo pendiente, como muestra el ejemplo de 3.1;
- que el expulsado, al volver, descargue una instantánea y reescriba sus ediciones pendientes como ediciones nuevas.

Cassandra usa un plazo parecido, `gc_grace_seconds`, de 10 días por defecto: un nodo que vuelve pasado ese plazo puede resucitar datos borrados [1]. El plazo cambia memoria de metadatos por un tiempo máximo sin conexión, y en un editor pensado para trabajar desconectado sin límite no compensa en esta versión.

## 3. Fichas por componente

Cada ficha sigue el modelo del curso. Primero, responsabilidad, dónde corre, entradas y salidas, estado, dependencias y protocolo. Después, cómo decide, por qué ese diseño y cómo responde a su propio fallo o al de una dependencia. Las fichas 3.1 a 3.10 describen los componentes del nodo servidor; el núcleo de réplica (3.1) está también en cada cliente. La ficha 3.11 describe el cliente.

### 3.1 Núcleo de réplica

**Responsabilidad.** Mantener el estado replicado de una nota, es decir, su texto y sus metadatos (miembros con su rol y papelera), y aplicar las operaciones de forma que todas las réplicas converjan.

**Dónde corre.** Es una biblioteca Go sin red ni disco, la misma en los servidores y en los clientes; en el navegador, compilada a WebAssembly.

**Entradas y salidas.** Entran las ediciones locales (`insert(i, c)` y `delete(i)`), que el núcleo convierte en operaciones con id, y las operaciones remotas. Salen el texto visible, el vector, las operaciones que le faltan a otra réplica dado su vector, y las operaciones que esperan a su ancla.

**Estado.** La lista ordenada de elementos (id, carácter y marca de borrado), el reloj de Lamport, el vector, las operaciones en espera y los metadatos.

**Dependencias.** Ninguna. Es determinista, y por eso se prueba sin red y sin tiempo.

**Protocolo.** No tiene uno propio, pero define el formato de las operaciones:
```
{"id": "42@alice/7f3a", "seq": 17, "after": "41@bob/c2e1", "char": "x"}         inserción
{"id": "43@alice/7f3a", "seq": 18, "target": "40@bob/c2e1"}                     borrado
{"id": "44@alice/7f3a", "seq": 19, "set": "member/carol", "value": "reader"}    metadato
```
`seq` es el número de la operación de ese autor en esa nota; `after` y `target` son ids de carácter. `set` nombra un metadato y `value` es su valor: `member/<usuario>` guarda el rol de un miembro, o `null` si se le quita, y `trash` dice si la nota está en la papelera.

El dueño no es un metadato. Como no cambia nunca, va dentro del id de la nota, por ejemplo `alice/9c1e`, y un servidor sabe de quién es una nota aunque todavía no la tenga. Crear una nota tampoco es una operación aparte: la nota existe desde la primera operación de su dueño.

**Cómo decide.** Una inserción se coloca justo detrás de su ancla, saltando los elementos con id mayor que el suyo; los ids se comparan por su contador de Lamport y, si empatan, por su autor. Así, dos inserciones concurrentes en el mismo sitio quedan en el mismo orden en todas las réplicas: si detrás de `a` se insertan a la vez `x` = (2, A) e `y` = (2, B), el texto es `a y x`, llegue antes la que llegue. Un borrado no quita el elemento, sino que lo marca, y lo que queda se llama **marca de borrado**. Una operación cuyo número ya está en el vector es una repetición y se ignora (G5). Una operación cuya ancla aún no ha llegado espera a que llegue (G6). Los metadatos se resuelven con la regla "gana la escritura de id mayor", que es una política y se declara como tal: «Last-writer-wins es una política, no la verdad» (cap. 9). Por eso el título no es un metadato, sino la primera línea del texto: con esa regla, de dos cambios de título hechos a la vez se perdería uno.

**Por qué así.** Aplicar operaciones es conmutativo e idempotente y respeta la dependencia directa, así que no importan ni el orden de llegada ni las repeticiones, y no hace falta acordar un orden (cap. 9). Ordenar por (Lamport, autor) da un orden total, pero ese orden no crea causalidad (cap. 6). Por eso el contrato no promete cuál de dos inserciones concurrentes va primero, sino solo que es la misma en todas partes. Es el mismo CRDT de la Fase 1, ya probado. Se descartaron Logoot y LSEQ, que pueden intercalar letra a letra dos palabras escritas a la vez en el mismo sitio, y la transformación de operaciones (OT), que normalmente necesita un servidor que ordene todas las ediciones.

**Ante fallos.** Cae con su proceso. Su estado se reconstruye desde el almacén durable en el servidor (3.2), o desde el almacenamiento del dispositivo en el cliente (3.11).

#### Metadatos que crecen, y su compactación

P15 incluye la recolección de metadatos entre sus focos. En Concur crecen el log de operaciones de cada nota, las marcas de borrado, el vector (con una entrada por cada dispositivo que editó la nota), el log de cuentas y la lista de notas purgadas. La política es esta:
- **El log de cada nota se compacta con instantáneas,** en las que cada borrado queda solo como la marca del elemento borrado.
- **Las marcas de borrado se conservan sin su carácter:** de un elemento borrado solo quedan su id y la marca, y en instantáneas y transferencias, las marcas seguidas de un mismo autor con contadores consecutivos viajan como un rango.
- **El vector sustituye al conjunto de ids vistos de la Fase 1.** Como cada autor envía sus operaciones en orden, "ya la tengo" equivale a "su número es menor o igual que mi vector para ese autor", y basta una entrada por autor.
- **La papelera recolecta notas enteras.** Pasados 30 días, la nota ya no se puede abrir ni restaurar, y los servidores responden con un 410. A los 37 días se purga: se borran sus datos y solo queda el id. La purga es definitiva: cuando un servidor se entera de que otro ha purgado una nota, la purga también. Un dispositivo que vuelve con ediciones pendientes de esa nota ofrece guardarlas como nota nueva.
- **Los 7 días entre medias son un margen,** como el de `gc_grace_seconds` (2.8). Dan tiempo a que una restauración de última hora llegue a todos antes de que ninguno purgue. También cubren lo que discrepen los relojes: la hora la pone el servidor que recibe la orden, y comparar relojes de pared de máquinas distintas obliga a decir qué error se admite (cap. 10).
- **No se compactan** las entradas del vector, los ids de las notas purgadas ni el log de cuentas, que es pequeño.

En la campaña se mide cuántos bytes de metadatos hay frente al texto visible a lo largo del tiempo.

**Por qué no se quitan las marcas de borrado.** Quitar una marca solo es seguro si ninguna operación futura puede necesitarla para colocarse, y con clientes que pueden estar desconectados indefinidamente no hay forma de saberlo. Un ejemplo concreto:

```
Estado de partida, en todas las réplicas:
  a = (1, A)                 primer carácter
  x = (2, B), detrás de a    después se borra: queda su marca
  y = (3, C), detrás de x
Un cliente desconectado, que solo había visto la a, escribe:
  z = (2, D), detrás de a

Réplica que conserva la marca de x:  a [x] y   z encuentra a x, que es menor que z, y se coloca delante  ->  a z y
Réplica que quitó la marca de x:     a y       z encuentra a y, que es mayor que z, la salta y va detrás ->  a y z
```

Las dos réplicas tienen las mismas operaciones y muestran textos distintos, así que se rompe la convergencia (G3). El caso se comprobó con el CRDT de la Fase 1 (`concur/sequence.py`): con la marca sale `azy`, y sin ella, `ayz`. En la versión nativa queda como test. Es un ejemplo de una idea del cap. 6: para distinguir más historias, un sistema tiene que conservar más información o coordinar más. Quitar las marcas sería conservar menos información sin coordinar más.

Las referencias que cita el enunciado de P15 resuelven esto de forma parecida. Yjs también conserva las marcas de borrado y descarta su contenido [2], y Automerge conserva el historial completo del documento [3]. Google Docs, en cambio, ordena todas las ediciones en un servidor central [4], y ese orden central hace innecesarias las marcas, a costa de no permitir la misma libertad para editar sin conexión.

### 3.2 Almacén durable

**Responsabilidad.** Que lo que un servidor dice tener esté de verdad en su disco, y recuperarlo al arrancar.

**Dónde corre.** En cada servidor, sobre su directorio de datos.

**Entradas y salidas.** Entran los lotes de operaciones aceptadas, que llegan de la API, del envío inmediato y de la anti-entropía, además de las entradas del log de Raft y las instantáneas. Sale el estado recuperado al arrancar.

**Estado.** Por nota, un log de operaciones (una línea JSON por operación, con una suma de comprobación CRC) y su última instantánea. Además, el estado persistente de Raft (`currentTerm`, `votedFor` y su log), la identidad del nodo (id y encarnación) y la lista de notas purgadas.

**Dependencias.** El disco local, con `fsync` y renombrado atómico.

**Protocolo.** Formatos de archivo con número de versión.

**Cómo decide.** La regla central es que una operación se escribe en el log con fsync antes de contarla en el vector y antes de responder a nadie. Por eso "el vector de un servidor" significa siempre "lo que tiene en disco", y eso es lo que permite contar copias (2.5.2). Para no pagar un fsync por cada operación, se hace uno por lote. Cuando el log de una nota pasa de cierto tamaño, se escribe una instantánea de forma atómica (archivo temporal, fsync y renombrado) y después se recorta el log. Al arrancar, el nodo carga la instantánea, aplica el log, descarta la última línea si quedó a medio escribir y solo entonces abre su puerto, de modo que "escuchar" significa "estar listo".

Cuando un nodo vuelve sin su disco, crea una encarnación nueva, y los demás, al verla en sus latidos, olvidan el vector que conocían de él. Si no lo olvidaran, seguirían contando como copias unas operaciones que ese nodo ya no tiene. Es la idea del cap. 10 de un nombre lógico estable con una encarnación que cambia.

**Por qué así.** Confirmar en 3 de 5 solo tiene sentido si cada copia está de verdad en disco: es el límite de persistir antes de responder del cap. 7. Un servidor recién arrancado puede ir atrasado y, aun así, es seguro que atienda: el cliente nunca retrocede (3.11), y las confirmaciones que ese servidor calcula solo pueden quedarse cortas, nunca pasarse.

**Ante su fallo.** Si el proceso cae en mitad de una escritura, la última línea queda rota; como nunca se respondió sobre ella, se descarta sin perder nada prometido. Si cae en mitad de una instantánea, quedan la anterior y el log, que se vuelven a aplicar sin efecto doble, porque aplicar dos veces la misma operación no cambia nada. Si el disco se llena o da errores, el servidor deja de aceptar escrituras (responde 503) y lo registra. Si el disco se pierde, el nodo vuelve con encarnación nueva y se rehace desde los demás con instantáneas y anti-entropía; lo que eso supone para Raft está en 3.5.

**Un matiz de los experimentos.** Con `kill -9`, lo escrito sin fsync no se pierde, porque el sistema operativo sigue vivo y vacía su caché más tarde. El fsync protege ante la caída del sistema operativo o un apagón. Los experimentos con `kill -9` no distinguen esos dos casos, y así se declara.

### 3.3 API de sincronización

**Responsabilidad.** Atender `POST /v1/sync`: aceptar las operaciones nuevas de cada cliente y darle lo que le falta.

**Dónde corre.** En cada servidor.

**Entradas y salidas.** Entran la sesión del cliente y, por cada nota del dispositivo, su vector y las operaciones propias que el servidor aún no tiene. El cliente solo envía operaciones suyas: recibe las de otros autores, pero nunca las reenvía. Salen, por nota, las operaciones que le faltan al cliente, el vector del servidor y hasta qué número están confirmadas las operaciones de ese cliente. Salen también los cambios de acceso (notas que le han compartido, notas que ya no puede ver y notas que agotaron su plazo en la papelera) y si ese servidor alcanza ahora a otros dos, que es lo que hace falta para confirmar.

**Estado.** Ninguno propio; todo es del núcleo y del almacén.

**Dependencias.** Sesiones y autorización, control de admisión, núcleo, almacén y replicador.

**Protocolo.** HTTPS y JSON, con los formatos de la sección 5 del [contrato 2.0](CONTRATO-2.0.md). Como una petición lleva todas las notas, hay dos clases de errores. Los que afectan a la petición entera van en el código HTTP:
- 400: la petición está mal formada;
- 401: la sesión no es válida o ha caducado;
- 413: la petición pasa de los límites de tamaño o de operaciones;
- 503: el servidor está sobrecargado, y la respuesta lleva `Retry-After`, o no puede escribir en su disco.

Los que afectan a una sola nota van dentro de la respuesta, y las demás notas siguen adelante:
- 400: alguna operación no es válida;
- 403: falta permiso, o el autor no es el de la sesión;
- 410: la nota agotó sus 30 días en la papelera;
- 503: el servidor va atrasado en esa nota (3.4).

**Cómo decide.** Para cada lote, en este orden:
1. Control de admisión (3.9): si la petición es demasiado grande, 413; si hay demasiadas a la vez, 503.
2. Sesión: tienen que cuadrar la firma, la caducidad y el número de sesión; si no, 401.
3. Autorización de cada operación (3.4): si falla, 403 para esa nota y un evento de auditoría; si el servidor va atrasado, 503 para esa nota.
4. Toma el cerrojo de la nota y acepta, de cada autor, solo la siguiente operación que espera; las que ya conoce, las ignora.
5. Escribe el lote en el log con fsync, lo integra en la réplica y actualiza el vector.
6. Suelta el cerrojo, avisa al replicador y responde.

**Por qué así.** Una sola petición para todas las notas del dispositivo evita abrir una conexión por nota cada medio segundo. Que el cliente envíe solo lo suyo hace que cada operación entre al sistema por un único punto de control, el servidor que la recibe de su autor, que es donde se autoriza (3.4); lo ajeno circula entre servidores. Nunca se hace una llamada de red con el cerrojo tomado, porque dos servidores que se esperasen mutuamente quedarían bloqueados. Es el mismo riesgo que el diseño de la Fase 1 ya evitaba ([ARQUITECTURA.md](ARQUITECTURA.md)). Las carreras de datos se buscan con `go test -race` (cap. 3).

**Ante fallos.** Si el servidor cae, sus clientes cambian a otro (3.11) y no se pierde nada, porque lo no confirmado sigue en el dispositivo. Si falla el almacén, responde 503. Si el replicador no alcanza a los compañeros, las confirmaciones se retrasan, pero las ediciones siguen entrando.

### 3.4 Sesiones y autorización

**Responsabilidad.** Saber quién hace cada petición y si puede hacer lo que pide.

**Dónde corre.** En cada servidor.

**Entradas y salidas.** Entra cada petición con su sesión. Sale "aceptar" o "rechazar" (401 o 403) y, si rechaza, un evento de auditoría.

**Estado.** Ninguno propio. Lee el secreto del clúster, de la configuración; el número de sesión vigente de cada usuario, del directorio de cuentas (3.5); y los roles de cada nota, de sus metadatos (3.1).

**Dependencias.** El directorio de cuentas y el núcleo.

**Protocolo.** Una sesión tiene la forma `usuario.dispositivo.número.caducidad.firma`, donde la firma es un HMAC-SHA256 del resto, calculado con el secreto del clúster. La entrega `POST /v1/sessions` después de comprobar la contraseña, y caduca a los 30 días.

**Cómo decide.** Una sesión es válida si la firma cuadra, no ha caducado y su número no es menor que el número de sesión vigente del usuario. Ese número sube cuando el usuario cierra la sesión en todos sus dispositivos o cambia la contraseña. Cualquier servidor lo comprueba por su cuenta, sin tablas de sesiones compartidas.

Con la sesión validada, cada operación tiene que cumplir dos condiciones más. Su autor tiene que ser el `usuario/dispositivo` de la sesión. Y el rol del usuario en la nota, según lo que el servidor sabe en ese momento, tiene que permitirla. Editar el texto exige ser dueño o editor. Cambiar miembros o roles, o borrar y restaurar la nota, exige ser el dueño, aunque cada miembro puede quitarse a sí mismo. Quién es el dueño lo dice el id de la nota (3.1), así que un servidor que todavía no la tiene solo acepta que empiece con operaciones suyas.

**Antes de negar un permiso, el servidor comprueba que no va atrasado.** Bob puede cambiar a un servidor al que todavía no ha llegado la operación que lo hizo editor. Para no rechazarlo por error, el servidor mira el vector del cliente. Si tiene operaciones del dueño que a él le faltan, responde 503 en esa nota, y el cliente conserva lo pendiente y prueba otro servidor. Basta con mirar las del dueño, porque solo él da permisos. Queda un caso: que el dueño haya vuelto a añadir a Bob y todavía no lo sepan ni ese servidor ni el dispositivo de Bob. Ese 403 se corrige solo, porque lo rechazado se conserva y se envía cuando el dispositivo se entera (3.11).

Al rechazar, responde 403 y anota un evento de auditoría con la hora, el nodo, el usuario, la acción, la nota y el motivo; nunca anota la sesión ni contraseñas. Entre servidores, cada llamada lleva una firma HMAC del cuerpo y de la hora, hecha con el secreto del clúster.

**Por qué así.** Verificar las sesiones sin estado compartido evita tener que replicar estado de seguridad. La autorización se decide **en la frontera**: la hace el servidor que recibe la operación de su autor. Una vez aceptada, la operación forma parte de la historia de la nota, y los demás servidores, que son de confianza, no la vuelven a juzgar. Si cada servidor juzgara con su propia vista de los miembros, dos servidores con vistas distintas podrían acabar con historias distintas, y la convergencia se rompería. El coste es la ventana de revocación declarada en 1.5.

**Ejemplo: una operación a nombre de otro (F20).** Mallory tiene una sesión válida, que es suya, y envía una operación cuyo autor es `alice/7f3a`. La autenticación pasa, pero la autorización no, porque el autor no es el de la sesión. Mallory recibe un 403, el estado de la nota queda intacto y se anota un evento de auditoría.

**Ante fallos.** No tiene estado propio que perder. Si el directorio de un servidor va atrasado, ese servidor puede aceptar todavía una sesión que otro ya rechaza, o una de una cuenta que aún no conoce, siempre que la firma sea buena: es la misma ventana declarada.

### 3.5 Directorio de cuentas (Raft)

**Responsabilidad.** Gestionar las cuentas con nombres únicos (registro, cambio de contraseña y cierre de sesión en todos los dispositivos) y responder quién es cada usuario.

**Dónde corre.** En los cinco servidores, que forman un grupo Raft de membresía fija.

**Entradas y salidas.** Entran las peticiones de cuenta, que recibe cualquier servidor y pasa al líder, y los mensajes Raft de los compañeros. Sale el resultado de cada petición ("creada", "ya creada", "nombre ocupado" o "no se puede ahora") y el estado aplicado, que leen el inicio de sesión y la autorización.

**Estado.** En disco, `currentTerm`, `votedFor`, el log de Raft y el índice confirmado. En memoria, el estado aplicado: por cuenta, su id, su nombre, el verificador de la contraseña (PBKDF2 con sal) y el número de sesión vigente.

**Dependencias.** El almacén durable, el canal Raft y el reloj monotónico, para los plazos de elección.

**Protocolo.** Raft, el modelo de consenso que el cap. 7 toma como principal, con sus dos mensajes, `RequestVote` y `AppendEntries`, sobre HTTPS.

**Cómo decide.**
- *Elección.* Un seguidor que no oye al líder durante un plazo aleatorio de 2 a 4 s incrementa el term, se vota a sí mismo y pide votos. Cada nodo vota como mucho una vez por term, y solo a un candidato cuyo log esté al menos tan al día como el suyo. Con 3 votos de 5, el candidato es líder, y envía `AppendEntries` cada 0,5 s, que también le sirven de latido.
- *Persistencia.* `currentTerm`, `votedFor` y las entradas del log se guardan con fsync antes de responder a cualquier mensaje.
- *Confirmación.* Una entrada está confirmada cuando la tiene una mayoría, 3 de 5. El líder solo cuenta copias de entradas de su propio term, y las anteriores quedan confirmadas con ellas. Es la regla del artículo de Raft [5] que evita perder entradas tras un cambio de líder.
- *Registro.* El cliente crea el id de la cuenta y envía el nombre y la contraseña al servidor que esté usando. Ese servidor calcula el verificador, de modo que la contraseña nunca entra en el log, y pasa la petición al líder. Al aplicar la entrada confirmada, si el nombre está libre, se crea la cuenta. Si ya existe con el mismo id de cuenta, es un reintento, y la respuesta es "ya creada". Si existe con otro id, la respuesta es "nombre ocupado". Si no hay líder o vence el plazo, el servidor responde 503 ("no se puede registrar ahora"), y el cliente reintenta con el mismo id.
- *Cambio de contraseña y cierre de sesión en todos.* Siguen el mismo camino que un registro, y el primero pide además la contraseña actual. Los dos suben el número de sesión vigente (3.4), y la entrada solo se aplica si la sesión con la que se pidió sigue valiendo. Así, repetir la petición no la aplica dos veces: la repetición recibe un 401.
- *Inicio de sesión.* Lee el estado aplicado del propio servidor, sin pasar por el líder. Ese servidor puede ir atrasado y no conocer todavía la cuenta o la contraseña nueva; qué hace entonces el cliente está en 3.11.

**Las cinco preguntas que el cap. 7 plantea a un diseño con consenso:**
1. *Qué estado necesita consenso:* solo las cuentas.
2. *Por qué no basta una replicación más débil:* el nombre único es un invariante, y un CRDT solo garantiza convergencia (2.5.3).
3. *Cuántas réplicas y qué tolerancia:* los mismos cinco servidores, con mayoría de 3; con dos fallos cualesquiera se sigue registrando. Es el mismo 3 que W, porque los dos salen de f + 1 con f = 2.
4. *Qué ocurre en una partición minoritaria:* no se registra. Un líder antiguo que queda aislado no consigue mayoría y no confirma nada; al reconectarse, ve un term mayor y se retira.
5. *Qué queda fuera del consenso:* las notas, compartir y las ediciones, que no tienen líder; el inicio de sesión, que lee la copia local; y los reintentos del cliente. Estos últimos no los resuelve el consenso: «el problema de request ID e idempotencia del Capítulo 4 sobrevive al consenso» (cap. 7). Por eso el id de la cuenta hace de id de petición.

**Nodo que vuelve sin disco.** Raft supone que cada nodo recuerda su term, su voto y su log. Un nodo que los olvida podría votar dos veces en el mismo term, o votar a un candidato al que le faltan entradas confirmadas. Por eso un nodo que vuelve con una encarnación nueva no vota ni cuenta para la mayoría: recibe el log del líder y sirve lecturas, nada más. Se distingue de un nodo recién instalado porque la configuración guarda la encarnación con la que nació cada uno (2.2), y solo esa vota. Lo comprueban el propio nodo y quien recibe sus mensajes, sin preguntar a nadie más. Con esa regla, una cuenta confirmada sobrevive a la pérdida del disco de dos nodos. Sigue al menos en un nodo con voto, cualquier líder nuevo necesita ese voto, y ese nodo solo vota a candidatos tan al día como él; por tanto, el nuevo líder la tiene. Devolverle el voto a un nodo así es un cambio de configuración de Raft, que esta versión no implementa; la consecuencia se declara en 5.4.

**Por qué así.** La elección del consenso se justifica en 2.5.3. Además, Raft divide el problema en piezas que se pueden explicar y probar por separado: elección, replicación del log y restricciones de seguridad (cap. 7).

**Ante fallos.** Si cae un seguidor, nada cambia mientras queden tres nodos con voto. Si cae el líder, hay una elección de 2 a 4 s, durante la que los registros esperan; las cuentas ya creadas siguen funcionando. Sin una mayoría alcanzable no se registra nadie, pero se sigue iniciando sesión y editando.

### 3.6 Replicador y confirmaciones

**Responsabilidad.** Llevar enseguida a los demás servidores lo que entra por este, y calcular qué está confirmado.

**Dónde corre.** En cada servidor.

**Entradas y salidas.** Entran los lotes recién guardados y las respuestas de los compañeros, que traen su vector. Salen los envíos a los compañeros y, hacia la API, hasta dónde está confirmada cada operación.

**Estado.** Para cada compañero y cada nota, el último vector conocido, y la encarnación de cada compañero.

**Dependencias.** La membresía y el detector, para saber a quién enviar, y que cada compañero guarde con fsync antes de responder (3.2).

**Protocolo.** `POST /v1/peer/push` con las operaciones nuevas. El compañero responde con su vector después de escribirlas con fsync.

**Cómo decide.** Envía a todos los compañeros no sospechosos en paralelo, con un plazo de 1 s, sin esperar a las respuestas para seguir atendiendo. Como mucho hay un envío en curso por compañero: si el anterior sigue pendiente, ese envío se salta, y la anti-entropía lo repara después. Una operación está confirmada cuando al menos tres servidores, contando el propio, tienen en su vector de esa nota, para su autor, un número mayor o igual que el de la operación (2.5.2). Si cambia la encarnación de un compañero, olvida su vector.

**Por qué así.** El envío inmediato hace que una edición llegue a los demás servidores en milisegundos, en lugar de esperar a una ronda de anti-entropía. El cálculo de confirmaciones usa información que ya viaja en las respuestas, sin mensajes nuevos, y nunca confirma de más.

**Ante fallos.** Si cae, cae con el proceso, y lo que no llegó a enviar lo lleva la anti-entropía. Si cae un compañero, se lo salta y confirma con los otros.

### 3.7 Anti-entropía

**Responsabilidad.** Reparar cualquier diferencia entre servidores: lo que se perdió en el envío inmediato, lo que aceptó un nodo durante una partición y lo que le falta a un nodo que vuelve.

**Dónde corre.** En cada servidor, que la inicia por su cuenta. En la Fase 1, las rondas las dirigía un hilo externo.

**Entradas y salidas.** Entra el resumen del compañero; salen las operaciones que le faltan a cada uno, o una instantánea.

**Estado.** Ninguno propio; usa el del núcleo.

**Dependencias.** La membresía y el detector, para elegir compañero, el núcleo y el almacén.

**Protocolo.** `POST /v1/peer/sync`, de ida y vuelta, en tres pasos:
1. Se intercambia un resumen por nota (un hash de su vector), para no comparar en detalle las notas que ya coinciden. Van también los ids de las notas purgadas, para que el otro las purgue (3.1).
2. Para cada nota distinta, se intercambian los vectores, y cada uno envía al otro lo que le falta.
3. Si lo que falta ya no está en el log porque se compactó, se envía la instantánea de la nota (`GET /v1/peer/notes/<id>/snapshot`) y después lo nuevo. Quien la recibe la junta con lo que ya tiene, en lugar de sustituirlo.

Es el gossip de ida y vuelta del cap. 5, en el que los dos intercambian resúmenes o actualizaciones; aquí los resúmenes son los vectores.

**Cómo decide.** Cada segundo elige al azar un compañero entre los no sospechosos.

**Por qué así.** El envío inmediato es rápido, pero puede perder cosas. La anti-entropía es más lenta, pero, como siempre pregunta "¿qué te falta?", no deja nada sin reparar y no amplifica reintentos. El gossip mueve las operaciones y el CRDT decide cómo se combinan: son piezas complementarias (cap. 5).

**Qué se mide** (cap. 5): las rondas hasta que el 50 %, el 90 % y el 100 % de los servidores tienen una edición, los mensajes enviados y el efecto de la pérdida de mensajes, con mediana y p95 de varias ejecuciones con semillas fijas.

**Ante fallos.** Si el compañero elegido no responde, en la ronda siguiente se elige otro.

### 3.8 Membresía y detector de fallos

**Responsabilidad.** Saber cuáles son los servidores y cuáles parecen vivos ahora.

**Dónde corre.** En cada servidor.

**Entradas y salidas.** Entran los latidos de los compañeros. Sale el estado de cada uno, vivo o sospechoso, que usan los demás componentes, y la lista de servidores para los clientes (`GET /v1/cluster`).

**Estado.** La lista fija de los cinco servidores, que viene de la configuración. Por compañero, la hora de su último latido (en reloj monotónico), su encarnación y su versión de protocolo.

**Dependencias.** La configuración.

**Protocolo.** `POST /v1/peer/heartbeat` cada 0,5 s, con id, encarnación y versión del protocolo. Un compañero con una versión incompatible se rechaza, y queda anotado en el log.

**Cómo decide.** Un compañero pasa a sospechoso si no llega nada suyo en 2 s, y vuelve a estar vivo en cuanto llega algo. No hay un estado "muerto": la membresía es la lista fija, y el detector solo dice a quién no merece la pena enviar ahora. Así quedan separadas, como recomienda el cap. 10, la salida del detector y la autoridad sobre quién es miembro.

**Por qué así.** Con cinco nodos fijos basta saber quién responde: la configuración estática es adecuada para un clúster pequeño que cambia poco (cap. 8), y los estados de un protocolo de membresía como SWIM (cap. 5) no hacen falta. Los 2 s equivalen a cuatro latidos perdidos seguidos. En la Fase 1, la latencia local fue de milisegundos (p99 entre 6 y 19 ms, [EXPERIMENTOS.md](EXPERIMENTOS.md)), y el escenario de nodo lento del curso (F3) usa retrasos de 250 a 1000 ms, así que un nodo lento no se confunde con uno caído. Es la proporción del ejemplo del cap. 10 (latido cada 1 s, sospecha a los 4 s); como allí se dice, no hay un valor universalmente correcto, y este se ajusta con la campaña.

Sobre todo, una sospecha equivocada no rompe nada: «Un tiempo de espera es una decisión local, no un hecho remoto» (cap. 10). Lo peor que puede pasar es que un servidor deje de enviar a un compañero vivo durante un rato, o que un cliente cambie de servidor sin necesidad, y la anti-entropía lo pone todo al día. De que el detector acierte depende la rapidez del sistema, no su corrección (converger y no perder nada confirmado). Raft tampoco depende de este detector, porque tiene sus propios plazos y terms.

**Ante fallos.** No tiene estado que deba sobrevivir. Al arrancar, vuelve a saber quién responde con los primeros latidos.

### 3.9 Control de admisión

**Responsabilidad.** Que un servidor no acepte trabajo ilimitado.

**Dónde corre.** En cada servidor, antes de la API.

**Entradas y salidas.** Entra cada petición; sale aceptarla, un 413 si es demasiado grande, o un 503 con `Retry-After` si hay demasiadas a la vez.

**Estado.** El número de peticiones en curso.

**Dependencias.** Ninguna.

**Protocolo.** El de la API (3.3).

**Cómo decide.** Con límites al tamaño del cuerpo, al número de operaciones por lote y a las peticiones simultáneas: por ejemplo, 1 MiB, 1000 operaciones y 64 peticiones. Son valores iniciales que se ajustan en la campaña.

**Por qué así.** «Aceptar trabajo ilimitado no es "mayor disponibilidad"» (cap. 12): un servidor saturado responde tarde a todos. Como los clientes ya reintentan con retroceso exponencial y jitter, un 503 no los hace insistir más rápido. A una petición demasiado grande no se le responde 503, porque el cliente la repetiría igual y nunca funcionaría.

**Ante fallos.** No tiene estado que perder.

**Se prueba con** los escenarios de sobrecarga (F16: rendimiento útil, p50, p95 y p99, y rechazos) y de amplificación de reintentos (F17).

### 3.10 Observabilidad e inyección de fallos

**Responsabilidad.** Dejar evidencia para reconstruir cualquier historia, y permitir provocar fallos en los experimentos.

**Dónde corre.** En cada servidor; los clientes también escriben su historia.

**Entradas y salidas.** Entran los eventos de los demás componentes. Salen:
- **Un log JSON por proceso,** con una línea por evento e ids estables: nodo, encarnación, nota, operación (`contador@autor`), compañero, cliente y, en Raft, term e índice. Algunos eventos son `client_sync`, `ops_stored`, `push_sent`, `confirm_advance`, `peer_suspected`, `raft_leader`, `raft_commit` y `auth_denied`. El id de operación hace de id de traza: buscar `42@alice/7f3a` en todos los logs da el camino completo de esa edición (sección 4).
- **`GET /v1/status`:** por nota, el vector, hasta dónde está confirmado, el tamaño del log, las marcas de borrado y las operaciones en espera; por compañero, su estado, su último latido y su vector conocido; en Raft, el term, el líder y el índice confirmado.
- **Historias de cliente:** qué se pidió, qué se leyó y cuándo, para clasificar lo observado según el modelo de consistencia, como pide el escenario de lectura de réplica obsoleta (F11).

**Estado.** Solo los archivos de log.

**Dependencias.** Ninguna; los demás componentes dependen de él para registrar.

**Protocolo.** El formato de los eventos y `GET /v1/status`.

**Inyección de fallos.** Los interruptores de 2.7, que solo existen con la bandera de arranque. Cada fallo inyectado queda en el log.

**Panel de operación.** Una página que lee `/v1/status` de los cinco nodos y muestra el estado del clúster en vivo. Es una herramienta de operación, no parte del servicio.

### 3.11 Cliente: réplica, sincronizador y página web

**Responsabilidad.** Que el usuario pueda editar siempre, y que lo editado llegue a los servidores en cuanto se pueda.

**Dónde corre.** En el dispositivo: en el navegador, como WebAssembly dentro de la página, o en el cliente CLI.

**Entradas y salidas.** Entran las ediciones del usuario, a través de la interfaz, y las respuestas de los servidores. Salen hacia la interfaz el texto y el estado de cada edición, y hacia el servidor actual, las sincronizaciones.

**Estado.** Guardado en el dispositivo, con número de versión de formato:
- por nota, la réplica y las operaciones propias aún no confirmadas;
- la identidad: id del dispositivo, usuario y sesión (en el navegador, una por pestaña);
- la lista de servidores, y cuáles están en sospecha y hasta cuándo.

**Dependencias.** El núcleo (3.1), el almacenamiento del dispositivo y, solo para intercambiar ediciones, algún servidor vivo.

**Protocolo.** El de la API de sincronización (3.3) y el de cuentas (3.5).

**Cómo decide.** Cada edición se aplica en la réplica local y se guarda en el dispositivo antes de mostrarse como "en el dispositivo". El cliente sincroniza cada 0,5 s y justo después de editar, con un solo intento en curso y un plazo de 2 s. Una edición pasa a "confirmada" cuando el servidor dice que su número está confirmado. El cliente arranca conociendo una sola dirección, la del servidor del que se cargó. En la primera visita pide la lista de servidores (`GET /v1/cluster`) y la guarda, para poder seguir aunque ese servidor caiga.

Si vence el plazo, se rechaza la conexión o llega un 503, el cliente reintenta, siempre con los mismos ids. Marca ese servidor como sospechoso durante un tiempo creciente (5 s, 10 s… hasta 30 s) y prueba otro al azar entre los demás. Prefiere uno que alcance a otros dos, porque solo ese puede confirmar. Si el 503 es de una sola nota, pregunta a otro servidor solo por ella. Si no queda ninguno, espera con retroceso exponencial, de 200 ms a 10 s, con jitter. No hay un número máximo de intentos, porque un cliente sin red tiene que poder insistir durante días; el límite es de ritmo, y con todo caído hace como mucho un intento cada 10 s.

No reintenta un 400, un 401, un 403, un 410 ni un 413, que no se arreglan insistiendo. Con un 401 (sesión caducada), sigue editando y pide al usuario que vuelva a iniciar sesión; lo pendiente se envía después. Con un 400, un 403 o un 410 en una nota, deja de enviar sus cambios y ofrece guardarlos como nota propia. Aun así los conserva, con sus números (2.5.4), y si el usuario recupera el permiso, los envía tal como eran.

Si, al iniciar sesión o al buscar a alguien, un servidor responde que no conoce la cuenta o que la contraseña está mal, el cliente pregunta a otro antes de darlo por cierto, porque el primero puede ir atrasado.

**Por qué así.**
- **Guardar antes de mostrar** hace que lo que el usuario ve como guardado sobreviva a que se cierre la pestaña o se apague el dispositivo.
- **Cambiar de servidor sin balanceador.** El cliente lo hace él mismo: el cap. 8 presenta las dos formas, en el cliente o con un proxy, y un proxy sería otro punto único de fallo.
- **Lecturas monótonas.** Cambiar a un servidor más atrasado nunca hace retroceder la réplica, porque el cliente solo recibe las operaciones que le faltan y nunca descarta las que ya tiene.

**La página web.** La sirven los cinco servidores, así que un navegador nuevo puede entrar por cualquiera que esté vivo. A partir de ahí la abre siempre en la dirección de ese servidor, que pasa a ser su servidor de origen, porque el navegador separa el almacenamiento por origen (esquema, dirección y puerto): cargarla desde otro servidor daría otro almacenamiento, y lo editado sin conexión parecería perdido. Para poder recargarla aunque ese servidor haya caído, un service worker guarda sus archivos estáticos en el propio navegador. Un service worker es un script que el navegador ejecuta aparte de la página y que puede responder sin red; vive en el navegador, no en los servidores. Los demás servidores responden con cabeceras CORS para que la página pueda hablar con ellos. El estado se guarda en IndexedDB, y la página pide almacenamiento persistente (`navigator.storage.persist()`) para que el navegador no lo libere por falta de espacio.

La página tiene tres límites. La primera visita necesita vivo el servidor por el que se entra; si está caído, hay que entrar por otro. Si el usuario borra los datos del sitio, pierde lo que no se había sincronizado. Y un navegador que no confía en la CA del clúster no registra el service worker.

**Una identidad por pestaña.** Las pestañas abiertas en una misma dirección comparten el almacenamiento del navegador. Si dos usaran la misma identidad, acabarían dando el mismo número a operaciones distintas (2.5.4). Por eso cada pestaña, al abrirse, toma una identidad guardada que esté libre, o crea una si todas están en uso, y la reserva con un cerrojo del navegador (Web Locks) que se suelta solo cuando la pestaña se cierra o se cae. Una identidad nueva pide iniciar sesión.

**El cliente CLI** usa el mismo núcleo y el mismo sincronizador, con el estado en un archivo escrito con fsync, y reconoce la CA del clúster por su huella. Se usa en los experimentos y en los guiones de carga.

**Ante su fallo.** Al volver, carga su estado y reenvía lo pendiente a cualquier servidor vivo.

**Ante el fallo de su servidor.** Cambia a otro en unos 2 s y, si no queda ninguno, sigue trabajando sin conexión.

## 4. Operación de extremo a extremo: Alicia escribe una `x`

**Situación.** Alicia (usuario `alice`) es dueña de la nota «Lista de compras» (`alice/9c1e`) y la comparte con Bob (usuario `bob`), que tiene rol de editor. El navegador de Alicia usa ahora el servidor `n2`, y el de Bob, `n4`. La sesión de Alicia es `alice.7f3a.3.<caducidad>.<firma>`: usuario `alice`, dispositivo `7f3a` y número de sesión 3.

```
alicia (navegador)          n2                         n1, n3, n4, n5              bob (navegador)
  | insert(i, "x")          |                              |                              |
  | crea 42@alice/7f3a      |                              |                              |
  | (n.º 17), la aplica     |                              |                              |
  | y la guarda             |                              |                              |
  |-- POST /v1/sync ------->|                              |                              |
  |                         | sesión, autoría, rol         |                              |
  |                         | cerrojo; ¿toca la 17? sí     |                              |
  |                         | log + fsync; integrar        |                              |
  |<- lo que falta, vector -|                              |                              |
  |   confirmadas <= 16     |-- push(17) en paralelo ----->| cada uno: fsync, integrar    |
  |                         |<- vectores (n1 y n3 primero) |                              |
  |                         | 3 copias: la 17 confirmada   |                              |
  |-- POST /v1/sync ------->|                              |                              |
  |<- confirmadas <= 17 ----|                              |                              |
  |                         |                              |<-- POST /v1/sync (a n4) -----|
  |                         |                              |--- op 17 ------------------->| ve la x
```

**Paso a paso, con los cambios de estado:**

1. **En el navegador de Alicia,** la interfaz llama a la réplica local: `insert(i, "x")`. El núcleo crea la operación `42@alice/7f3a`, que es la número 17 de ese autor en esa nota y va detrás del carácter `41@bob/c2e1`. Se aplica al instante, y Alicia ya ve la `x` (G1). Se guarda en el almacenamiento del navegador, y el estado de la edición pasa a ser "en el dispositivo".
2. **Justo después de editar,** y como mucho a los 0,5 s, el cliente envía a `n2`, por TLS:
   ```
   POST /v1/sync
   Authorization: Bearer alice.7f3a.3.<caducidad>.<firma>
   {"notes": {"alice/9c1e": {"vector": {"alice/7f3a": 16, "bob/c2e1": 25},
                             "ops": [{"id": "42@alice/7f3a", "seq": 17,
                                      "after": "41@bob/c2e1", "char": "x"}]}}}
   ```
   El vector dice que la réplica de Alicia tiene las 16 primeras operaciones de su propio dispositivo y las 25 primeras de Bob. Son números por autor, no contadores de Lamport: la operación 25 de Bob es la que tiene el id `41@bob/c2e1`.
3. **`n2` procesa el lote.** La admisión está dentro de los límites. La sesión es válida: la firma cuadra, no ha caducado, y el número 3 no es menor que el número de sesión vigente de `alice`. La autorización pasa, porque el autor `alice/7f3a` es el de la sesión, y `alice` es la dueña de la nota, como dice el propio id. Toma el cerrojo de la nota y comprueba que la 17 es la siguiente que espera de `alice/7f3a`, porque tiene hasta la 16. La añade al log con fsync, la integra, y su vector pasa a `alice/7f3a = 17`. Suelta el cerrojo y responde con lo que le falta a Alicia, su vector y "confirmadas hasta la 16", porque la 17 solo está en `n2`. El estado de la edición pasa a ser "enviada".
4. **`n2` envía enseguida la 17 a `n1`, `n3`, `n4` y `n5`,** en paralelo, con un plazo de 1 s y la firma del clúster. Cada uno comprueba la firma, pero no vuelve a autorizar la operación, porque la autorización ya se decidió en la frontera. Cada uno toma el cerrojo, acepta en orden, escribe con fsync, integra y responde con su vector. Con las dos primeras respuestas, por ejemplo las de `n1` y `n3`, `n2` sabe que la 17 está en tres servidores: está **confirmada**.
5. **En la siguiente sincronización de Alicia,** como mucho 0,5 s después, `n2` responde "confirmadas hasta la 17". La interfaz muestra la edición como confirmada, y desde ese momento vale G8.
6. **Bob sincroniza con `n4`.** `n4` ve que el vector de Bob tiene `alice/7f3a = 16` y le envía la 17. La réplica de Bob ya tiene el ancla `41@bob/c2e1`, así que la integra, y Bob ve la `x`. Si no tuviera el ancla, la operación esperaría a que llegara (G6).

**Rastro en los logs,** buscando por el id de la operación:
```
n2  client_sync      client=alice/7f3a note=alice/9c1e ops=1
n2  ops_stored       op=42@alice/7f3a note=alice/9c1e
n2  push_sent        op=42@alice/7f3a peers=n1,n3,n4,n5
n1  ops_stored       op=42@alice/7f3a from=n2
n3  ops_stored       op=42@alice/7f3a from=n2
n2  confirm_advance  author=alice/7f3a note=alice/9c1e upto=17 copies=n1,n2,n3
n4  ops_stored       op=42@alice/7f3a from=n2
n4  client_sync      client=bob/c2e1 sent=42@alice/7f3a
```

En local, todo ocurre en menos de un segundo: el envío entre servidores tarda milisegundos, y lo que más tarda es esperar al siguiente ciclo de sincronización.

## 5. Dos fallos y recuperación

### 5.1 Qué puede fallar

Los componentes que pueden fallar son los cinco nodos servidores, cada uno con su proceso y su disco, y los dispositivos de los clientes, cada uno con su proceso y su almacenamiento. Como cada nodo aloja un solo proceso (2.2), que caiga el proceso o el nodo entero solo se diferencia en si el disco sobrevive.

**Con un solo fallo,** el sistema apenas lo nota. Si cae un servidor, sus clientes cambian a otro en unos 2 s, los cuatro restantes siguen confirmando (bastan tres) y Raft conserva la mayoría; si el caído era el líder de cuentas, se elige otro en 2 a 4 s. Si cae un cliente, solo quedan en espera sus ediciones no confirmadas, que siguen en su dispositivo. El caso que exige el curso son dos fallos a la vez, y el resto de esta sección lo analiza.

### 5.2 Por qué el diseño cubre cualquier par

Los pares se agrupan en tres clases, y dentro de cada clase todos se comportan igual:

- **A. Dos servidores,** por ejemplo `n2` y `n3`. Quedan tres, justo W: se sigue editando, sincronizando y confirmando, y los clientes de los caídos cambian de servidor en unos 2 s. Toda edición confirmada sigue en algún servidor vivo, porque estaba en tres y solo han caído dos. Para las cuentas quedan 3 nodos de 5, que es mayoría, así que se sigue registrando. Al volver, cada servidor arranca desde su disco y se pone al día: las notas, por anti-entropía, y las cuentas, por `AppendEntries`. Si vuelve sin disco, lo hace con una encarnación nueva: recibe instantáneas y, en Raft, vuelve sin voto (3.5).
- **B. Un servidor y un cliente,** por ejemplo `n2` y el portátil de Bob. Los demás clientes siguen igual, con cuatro servidores. Lo no confirmado de Bob está en su dispositivo: al volver, carga su estado y lo reenvía a cualquier servidor vivo. El servidor se recupera como en la clase A.
- **C. Dos clientes,** por ejemplo Alicia y Bob. Los servidores y los demás clientes no notan nada, y cada cliente se recupera desde su dispositivo.

Estas tres clases bastan por tres razones:
- Para las notas, todos los servidores son equivalentes: no tienen roles y guardan los mismos datos, así que dos servidores cualesquiera se comportan como otros dos cualesquiera.
- Los clientes son independientes entre sí y de los servidores: la caída de un cliente solo afecta a sus ediciones no confirmadas.
- Que fallen "dos nodos completos" o "dos procesos" es el mismo par, porque cada nodo aloja un solo proceso. Lo único que cambia es si el disco sobrevive, y eso lo cubre la recuperación.

**El único papel distinto es el líder de cuentas.** Que esté entre los caídos cambia cuánto dura la pausa del registro, pero no el resultado. Supongamos que caen el líder y otro servidor mientras Andrea se registra, con el id de cuenta `u-5d2a`. Hay dos casos, según cuándo cae el líder:
- **Antes de confirmar la entrada.** La llamada al líder vence, el servidor de Andrea le responde 503 y su cliente reintenta con el mismo id. Los tres nodos que quedan eligen un líder nuevo en 2 a 4 s. Tanto si la entrada sobrevivió en algún log como si no, el registro se aplica una sola vez: si sobrevivió y llega a confirmarse, el reintento recibe "ya creada", y si no, el reintento crea la cuenta.
- **Después de confirmarla y antes de responder.** La entrada está en tres nodos, y como solo han caído dos, al menos uno de los vivos la tiene. Un candidato sin esa entrada no conseguiría su voto, y necesita los tres. Por tanto, el nuevo líder la tiene. En cuanto confirma una entrada de su propio term, confirma también esta, y el reintento de Andrea recibe "ya creada" con la misma cuenta.

En ningún caso aparecen dos cuentas `andrea`, ni Andrea recibe "nombre ocupado" por culpa de su propio registro. Se comprueba así:
- se activa en el líder el punto de fallo "caer tras confirmar y antes de responder", y a la vez se mata a un seguidor;
- en los eventos `raft_leader` hay como mucho un líder por term;
- todos los servidores aplican la misma secuencia de entradas;
- queda una sola cuenta por nombre.

**Más allá del requisito.** Con un tercer servidor caído quedan dos. Se sigue editando, compartiendo e intercambiando ediciones, pero lo nuevo queda sin confirmar hasta que vuelva otro servidor, y nadie puede registrarse. El sistema se degrada de forma ordenada, sin dejar de funcionar.

### 5.3 Par representativo: el servidor de Alicia y otro, durante la edición de la sección 4

Caen `n2`, el servidor de Alicia, y `n3`, mientras `n2` atiende la sincronización que lleva la operación 17. `n2` puede caer en dos momentos distintos:

- **Si cae antes del fsync.** Alicia no recibe respuesta y, a los 2 s, marca `n2` como sospechoso. Elige otro servidor al azar entre `n1`, `n4` y `n5`, porque `n3` también ha caído; supongamos que `n1`. En su primera sincronización con `n1` le envía la 17, que sigue sin confirmar. `n1` ya tiene hasta la 16, así que la acepta, la guarda y la reenvía a `n4` y `n5`. Con tres copias (`n1`, `n4` y `n5`), queda confirmada.
- **Si cae después del fsync y antes de responder.** Es la respuesta perdida tras un efecto exitoso (F8). Para Alicia, es igual que el caso anterior: no recibe respuesta y reenvía la 17 a `n1`. La diferencia es que la 17 también está en el disco de `n2`. Cuando `n2` vuelva, la cargará de su log, y la anti-entropía la reconocerá como repetida, por su número, y la ignorará. La 17 queda exactamente una vez.

**Qué observa Alicia.** Nunca deja de poder escribir. La `x` pasa de "en el dispositivo" a "enviada" unos 2 o 3 s después, el tiempo que tarda en vencer el plazo y cambiar de servidor, y poco después a "confirmada". Bob la recibe por `n4`, como siempre.

**Recuperación.** `n2` y `n3` arrancan desde su disco, y la anti-entropía les lleva lo que les falta; a `n3`, también la 17. Si vuelven sin disco, lo hacen con una encarnación nueva. Los demás olvidan sus vectores, así que no cuentan como copias hasta que tienen de verdad los datos, que reciben por instantáneas.

**Cómo se comprueba.**
1. Se activa en `n2` el punto de fallo "caer tras el fsync" y se mata `n3` con `kill -9` durante una carga.
2. Al final, todas las réplicas, de clientes y de servidores, tienen el mismo texto, la 17 aparece exactamente una vez y las confirmaciones se reanudan con tres servidores.
3. Se mide cuánto tarda el cambio de servidor y cuánto tarda la 17 en confirmarse.
4. Se repite borrando los directorios de datos de los dos caídos, y se comprueba que no falta ninguna edición confirmada.

### 5.4 Límites que se declaran

**Una sola máquina.** En la demo, los cinco nodos son procesos en un mismo ordenador. Eso no prueba la tolerancia a la pérdida de una máquina, porque las copias que comparten máquina pueden fallar juntas (fallos correlacionados, cap. 10). Lo que se prueba es la tolerancia a la caída de procesos y a la pérdida de sus directorios de datos. El diseño no depende de estar en una sola máquina: llevar cada nodo a otra solo cambia las direcciones de la configuración.

**Raft después de perder discos.** Un nodo que vuelve sin disco vuelve sin voto (3.5), y hasta que se le devuelva, el registro tolera un fallo menos. Si se ha perdido el disco de un nodo, el registro sigue tolerando un fallo más; si se ha perdido el de dos, ya no tolera ninguno: necesita a los otros tres nodos, y un fallo más lo detiene. Devolver el voto es un cambio de configuración de Raft que esta versión no implementa. El resto del sistema se recupera por completo, y con caídas y reinicios que conservan el disco, Raft también. El requisito del curso no menciona la pérdida del disco; el diseño la cubre igualmente, con este límite.

## Anexo A. Tabla de decisiones

| Requisito | Ray (Fase 1) | Candidatos nativos | Diseño elegido | Razón o compromiso | Cap. |
|---|---|---|---|---|---|
| Comunicación | llamada a un método de un actor | gRPC / HTTP + JSON / TCP propio | HTTP + JSON sobre TLS, con la librería estándar; plazo explícito por llamada | el navegador habla HTTP; un solo protocolo; sin dependencias; se inspecciona con `curl` | 4 |
| Identidad | nombre e id de autor por arranque | cuenta / dispositivo / arranque | autor = `usuario/dispositivo`, ligado a su estado guardado, uno por pestaña; nodo = id fijo + encarnación, anotada al instalar; nota = su dueño + un número al azar | una cuenta con varios dispositivos son varios autores; la encarnación evita contar copias perdidas | 6, 10 |
| Descubrimiento | actor `Registry` | registro central / registro replicado / gossip / lista estática | lista estática + `GET /v1/cluster`, que el cliente guarda | membresía fija por despliegue; sin punto único | 8 |
| Membresía | registro sin caducidad | leases / latidos / gossip | estática, con estado vivo o sospechoso según los latidos | con cinco nodos fijos basta saber quién responde | 8, 10 |
| Propiedad del estado | cada actor, su copia | primario / shards / todos iguales | todas las réplicas son iguales; nadie es dueño | el CRDT converge sin dueño | 9 |
| Durabilidad | ninguna | memoria / disco local / quórum | log con CRC y fsync + instantáneas; confirmada en W = 3 de N = 5 | f + 1 copias y al menos W + f servidores | 9, 10 |
| Replicación | anti-entropía dirigida desde un hilo externo | primario y respaldos / consenso / sin líder | sin líder y completa; envío inmediato + anti-entropía | disponible sin acordar un orden | 5, 9 |
| Consistencia | consistencia eventual fuerte | linealizable / causal / eventual | eventual (mismas operaciones, mismo texto) + garantías centradas en el cliente | es lo que necesita un editor sin conexión | 9 |
| Cuentas | no había | AP con regla determinista / Raft propio / quórum de reservas | Raft propio entre los cinco, solo para cuentas; inicio de sesión con lectura local | el nombre único es un invariante; la minoría no registra, a cambio de no corregir nombres después | 7, 9 |
| Reintentos y duplicados | ninguno (Ray no reintenta) | ids de petición con tabla / id de operación | id de operación = id de petición; deduplicación por vector | sin tabla extra; durable con el log | 4 |
| Detección de fallos | error al llamar a un actor muerto | latidos / detector adaptativo / SWIM / solo plazos | latidos cada 0,5 s y sospecha a los 2 s; plazos de 2 s en el cliente | la corrección no depende del detector | 10 |
| Partición | un interruptor | CP (la minoría se detiene) / AP | AP para el texto: todos editan, y solo confirma el lado con al menos tres servidores; CP para los nombres | P15 exige editar sin conexión; el nombre único exige acuerdo | 9, 10 |
| Recuperación | Ray reinicia la réplica vacía | vacía + anti-entropía / desde disco | desde disco (instantánea + log), después anti-entropía; encarnación nueva si se perdió el disco | no perder lo confirmado | 10 |
| Reconciliación | vector + operaciones que faltan | vector / árbol de Merkle / estado completo | vector, con un resumen por nota; instantánea si el log ya no cubre lo que falta | simple; pocos autores por nota | 5, 9 |
| Scheduling | lo decide Ray | — | no hace falta; el cliente elige servidor al azar | no hay trabajos que repartir | 11 |
| Contrapresión | ninguna | colas sin límite / límites + rechazo + retroceso | límites de tamaño (413) y de concurrencia (503); retroceso con jitter | evitar el trabajo sin límite | 12 |
| Observabilidad | log JSON por réplica | logs / métricas / trazas | logs JSON con ids estables; `/v1/status`; el id de operación como traza | reconstruir historias | 12 |
| Seguridad | ninguna | sin autenticación / sesiones / firma por operación / TLS | sesiones HMAC con caducidad y número; roles por nota con autorización en la frontera; TLS con CA propia; HMAC entre nodos | sin estado de seguridad replicado; cubre F20 y F21 | 12 |
| Modelo de datos (P15) | CRDT de secuencia | el mismo / Logoot / OT | el mismo | probado; Logoot intercala; OT necesita un servidor que ordene | 6, 9 |
| Réplica del cliente (P15) | en el servidor | cliente delgado / reescrita en JavaScript / Go → WebAssembly | Go → WebAssembly + cliente CLI en Go; página servida por los cinco, service worker y CORS | una sola implementación del algoritmo | 9 |
| Compactación (P15) | ninguna | nada / solo el log / quitar marcas | instantáneas y recorte del log; marcas sin carácter y en rangos; vector en lugar de ids vistos; papelera que purga las notas a los 37 días | quitar marcas rompe la convergencia con clientes desconectados | 9 |
| Concurrencia interna | el actor atiende una llamada cada vez | cerrojo global / cerrojo por nota | cerrojo por nota, sin llamadas de red con el cerrojo tomado | simple; las carreras se buscan con `-race` | 3 |

## Referencias

Material del curso Sistemas Distribuidos 2026, capítulos 3 a 12, citados en el texto como «cap. N». https://matcom.github.io/distributed-systems-2026/es/

1. Apache Cassandra, documentación sobre las marcas de borrado (tombstones) y la opción `gc_grace_seconds`. https://cassandra.apache.org/doc/latest/cassandra/managing/operating/compaction/tombstones.html
2. Yjs, `INTERNALS.md` (versión 13.6.8). https://sources.debian.org/src/node-yjs/13.6.8-1/INTERNALS.md
3. Automerge, especificación del formato binario de documentos. https://automerge.org/automerge-binary-format-spec/
4. Google Drive Blog, *What's different about the new Google Docs* (serie, 2010). https://drive.googleblog.com/2010/09/whats-different-about-new-google-docs_22.html
5. D. Ongaro y J. Ousterhout, *In Search of an Understandable Consensus Algorithm (Extended Version)*, USENIX ATC 2014.
