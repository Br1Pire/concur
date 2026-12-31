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

