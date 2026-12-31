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
| | Cambiar la contraseña | cierra también las sesiones de los demás dispositivos | mayoría |
| Notas | Crear, abrir, leer y editar | editar es insertar o borrar caracteres | nada |
| | Borrar y restaurar | la nota va a la papelera, de donde se puede restaurar durante 30 días | nada |
| Compartir | Añadir un miembro | por nombre de usuario, con rol de editor o de lector | un servidor vivo, para buscar el nombre |
| | Cambiar un rol o quitar un miembro | solo lo hace el dueño | nada |
| | Salir de una nota | un miembro se quita a sí mismo | nada |
| Sincronización | Intercambiar ediciones | enviar las propias y recibir las ajenas | un servidor vivo |
| | Consultar el estado | de cada edición (en el dispositivo, enviada o confirmada) y de la conexión | nada |

"Nada" quiere decir que la operación se hace en la réplica del dispositivo y llega a los demás en la siguiente sincronización. Así se declara, operación por operación, qué sigue disponible sin red.

Cada edición se convierte en una **operación** con un identificador único que nunca cambia, de la forma `contador@autor`, por ejemplo `42@alice/7f3a`; el contador es un reloj de Lamport (cap. 6). Una inserción indica qué carácter añade y detrás de qué carácter va, que es su **ancla**; un borrado indica qué carácter borra. Además, cada autor numera de forma consecutiva sus operaciones en cada nota (1, 2, 3…), y cada réplica resume lo que tiene con un **vector de versiones**: para cada autor, hasta qué número ha recibido. Una edición está **confirmada** cuando está guardada en disco en al menos 3 de los 5 servidores.

Todas las peticiones van sobre HTTPS con cuerpos JSON. El contrato 2.0 fija esta forma:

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
- **Revocación inmediata.** Si el dueño quita a Bob de una nota, cada servidor lo aplica en cuanto se entera, que con red es cuestión de milisegundos. Lo que Bob escribió antes de que su servidor lo supiera se conserva; lo que escriba después se rechaza, y su dispositivo le ofrece guardarlo como nota propia. Durante una partición, el lado que no se ha enterado puede seguir aceptándole. Con las cuentas pasa lo mismo: un servidor aislado puede seguir aceptando una contraseña cambiada o una sesión ya cerrada hasta reconectarse.
- **Servidores maliciosos** (fallos bizantinos). Quedan fuera del modelo de confianza (2.6).
- **Formato enriquecido, adjuntos y recuperación de una contraseña olvidada.** No existen.

**La interfaz no forma parte del contrato.** Toda la parte distribuida está en la réplica: la interfaz solo llama a la réplica local y nunca habla con la red. Lo que el cliente pueda ofrecer además de estas garantías, como búsqueda, presencia o cursores de otros usuarios, o versiones antiguas de una nota, no se promete. Si existe, es aproximado y puede faltar sin que se rompa ninguna garantía.

### 1.6 Cambios respecto al contrato de la Fase 1

El contrato pasa de la versión 1.6 a la 2.0. Es un cambio incompatible y justificado: P15 pide que las réplicas vivan en los clientes, y la Fase 1 las simulaba en el servidor. G1 a G7 se mantienen; lo que cambia es dónde está la réplica, que ahora es también cada dispositivo (en la versión 1.6, "réplica" quería decir nodo servidor). Las operaciones dejan de ser "inserta en la posición i de la réplica r" y pasan a tener id propio, y las de banco de pruebas de la Fase 1 (matar o crear réplicas, mover clientes) pasan a las herramientas de operación. Se añaden G8 a G11, junto con varias notas, cuentas y roles.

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

Los cinco nodos comparten una configuración: la lista fija de servidores (id y dirección de cada uno), el secreto del clúster, con el que se firman las sesiones y las llamadas entre servidores, y la autoridad de certificación (CA) del clúster para TLS. Cada nodo tiene un id fijo, de `n1` a `n5`, y un número de **encarnación** que se crea junto con su directorio de datos. Si un nodo vuelve sin su disco, vuelve con otra encarnación, y los demás saben que ya no tiene lo que tenía (3.2).

Un dispositivo es un proceso, sea una pestaña del navegador o el cliente CLI, con su almacenamiento.

Como cada nodo aloja un solo proceso, la caída del nodo y la de su proceso solo se diferencian en el disco: si cae el proceso, el disco sobrevive; si se pierde el nodo, puede perderse también su disco. El diseño cubre los dos casos.

### 2.3 Canales

| Canal | De → a | Qué lleva | Cuándo | Plazo |
|---|---|---|---|---|
| Sincronización | cliente → su servidor | `POST /v1/sync`: los vectores y las operaciones propias nuevas; de vuelta, lo que le falta al cliente, las confirmaciones y los cambios de acceso | cada 0,5 s y justo después de editar | 2 s |
| Cuentas | cliente → cualquier servidor | el registro, el cambio de contraseña y el cierre de sesión en todos, que el servidor pasa al líder de cuentas; el inicio de sesión, que resuelve el propio servidor | a petición | 2 s |
| Página | navegador → servidor de origen | los archivos de la página | la primera visita; después, desde la copia que guarda el navegador | — |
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

Con esa base, el cliente puede reintentar siempre con los mismos ids y cambiar de servidor sin riesgo de duplicar nada; su política concreta está en 3.11. El retroceso exponencial y el jitter sirven para no saturar a los servidores, pero no evitan los efectos duplicados; de eso se encarga el id (cap. 4). Entre servidores no hay colas de reintento: lo que no llegó lo repara la anti-entropía, que siempre pregunta "¿qué te falta?", y así no se amplifican los reintentos (F17). En las cuentas, el id de la cuenta, que crea el cliente, cumple el mismo papel (3.5).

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

Cada nodo servidor es un proceso con su directorio de datos y su puerto, y un guion arranca los cinco en Linux (WSL2 en el ordenador de desarrollo). Los nodos no se reinician solos: se reinician a mano o con el guion, para controlar el momento exacto en los experimentos. Una caída se provoca con `kill -9`, y la pérdida de un nodo con su disco, matando el proceso y borrando su directorio. El guion de instalación crea la CA del clúster, y al arrancar cada servidor recibe un certificado para sus direcciones, firmado por ella. El cliente CLI reconoce la CA por su huella, y el navegador confía en ella una vez instalada en el sistema.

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

