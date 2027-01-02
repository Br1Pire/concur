# Contrato de comportamiento de Concur, versión 2.0

Lo que tiene que cumplir la versión nativa. Escrito el 2026-12-31; el 2027-01-01 se cambió quién recibe una instantánea (5.1) y se añadió el error 500 (5 y 5.3). El prototipo con Ray sigue la [versión 1.6](CONTRATO.md); qué cambia y por qué está en la sección 9.

Este documento describe **lo que se puede observar desde fuera**: qué puede hacer un usuario, qué se dicen un cliente y un servidor, qué se garantiza y qué no. Cómo se consigue está en el [informe de arquitectura](INFORME.md).

En los ejemplos, los ids están acortados a 4 cifras; los de verdad llevan 16 (sección 3).

## 1. Modelo

- **Nota.** Un texto, es decir, una secuencia de caracteres (puntos de código Unicode, saltos de línea incluidos). Tiene un dueño, puede tener más miembros y puede estar en la papelera. Su título es la primera línea del texto, no un dato aparte.
- **Dueño, editor y lector.** El dueño es quien creó la nota, y no cambia nunca. Un editor la lee y modifica el texto; un lector solo la lee. Los tres son miembros.
- **Dispositivo.** Una pestaña del navegador o un cliente de línea de comandos, con su propio almacenamiento. Dos pestañas abiertas a la vez son dos dispositivos.
- **Autor.** Un dispositivo de un usuario, escrito `usuario/dispositivo`. Quien usa dos dispositivos es dos autores.
- **Servidores.** Son cinco, de `n1` a `n5`. Todos guardan todas las notas. Un cliente puede usar cualquiera y cambiar a otro en cualquier momento.
- **Réplica.** Una copia completa de una nota, que aplica operaciones por su cuenta y se sincroniza con otras. La tienen los cinco servidores y cada dispositivo de sus miembros.
- **Operación.** Una edición del texto, o un cambio en los miembros o en la papelera. Tiene un id único, y ni su id ni su contenido cambian nunca.
- **Vector.** El resumen de lo que tiene una réplica: de cada autor, cuántas operaciones, contadas desde la primera y sin huecos.

Cada operación pasa por tres estados:

| Estado | Qué quiere decir |
|---|---|
| en el dispositivo | está guardada en el dispositivo que la hizo |
| enviada | un servidor ha respondido que la tiene en disco |
| confirmada | la tienen en disco al menos 3 de los 5 servidores |

## 2. Lo que puede hacer un usuario

"Nada" quiere decir que se hace en la réplica del dispositivo, sin red, y llega a los demás en la siguiente sincronización.

| Con una nota | Quién | Qué necesita | Resultado |
|---|---|---|---|
| Crearla | cualquier usuario | nada | una nota vacía, suya. Los demás dispositivos la ven cuando tiene su primera operación |
| Leerla | los miembros | nada | el texto de la réplica del dispositivo |
| Insertar `c` en `i` | el dueño y los editores | nada | `c`, un solo carácter, queda en la posición `i`, con `0 <= i <= longitud` |
| Borrar en `i` | el dueño y los editores | nada | desaparece el carácter de la posición `i`, con `0 <= i < longitud` |
| Consultar el estado | los miembros | nada | el de cada operación propia y el de la conexión |
| Añadir un miembro | el dueño | un servidor vivo, para buscar el nombre | entra como editor o como lector |
| Cambiar un rol o quitar a un miembro | el dueño | nada | vale en cada servidor desde que se entera |
| Salir | un miembro que no sea el dueño | nada | deja de ser miembro |
| Mandarla a la papelera | el dueño | nada | deja de poder editarse; lo que otro miembro edite sin saberlo se conserva |
| Restaurarla | el dueño | nada | vuelve como estaba, si no han pasado 30 días |

Las posiciones se cuentan en caracteres, desde 0. Si la posición no existe o el usuario no tiene permiso, el propio dispositivo rechaza la edición y no cambia nada.

| Con su cuenta | Qué necesita | Resultado |
|---|---|---|
| Registrarse | un servidor que alcance a la mayoría (3 de 5) | una cuenta con un nombre que no tiene nadie más |
| Iniciar sesión | un servidor vivo que ya conozca la cuenta | una sesión para ese dispositivo |
| Cerrar sesión en este dispositivo | nada | el dispositivo olvida su sesión |
| Cerrar sesión en todos | un servidor que alcance a la mayoría | dejan de valer todas las sesiones de la cuenta |
| Cambiar la contraseña | la contraseña actual y un servidor que alcance a la mayoría | dejan de valer las sesiones de los demás dispositivos |

**La papelera.** Los 30 días se cuentan desde que un servidor recibe la orden, con el reloj del servidor. Después, la nota ya no se puede abrir ni restaurar. Los servidores borran sus datos el día 37 y guardan solo su id, y el borrado es definitivo: el servidor que se entera de que otro la borró la borra también. Los 7 días de margen dan tiempo a que una restauración de última hora llegue a todos antes de que ninguno borre.

## 3. Identificadores y límites

| Id | Forma | Ejemplo | Quién lo crea |
|---|---|---|---|
| usuario | de 3 a 20 caracteres entre `a`-`z`, `0`-`9`, `-` y `_`; empieza por letra | `alice` | la persona, al registrarse |
| cuenta | `u-` y 16 cifras hexadecimales al azar | `u-5d2a` | el cliente, al registrarse |
| dispositivo | 16 cifras hexadecimales al azar | `7f3a` | el dispositivo |
| autor | `usuario/dispositivo` | `alice/7f3a` | |
| nota | `dueño/` y 16 cifras hexadecimales al azar | `alice/9c1e` | el dispositivo que la crea |
| operación | `contador@autor` | `42@alice/7f3a` | el dispositivo que la hace |

El id de una nota dice quién es su dueño, así que un servidor lo sabe aunque todavía no tenga la nota.

El contador de una operación nueva es uno más que el mayor que el dispositivo conoce en esa nota (reloj de Lamport). Un id es mayor que otro si su contador es mayor o, si empatan, si su autor es mayor, comparado byte a byte.

| Límite | Valor |
|---|---|
| contraseña | de 8 a 128 caracteres |
| sesión | caduca a los 30 días |
| cuerpo de una petición | 1 MiB |
| operaciones en una petición | 1000 |

Los dos últimos son valores iniciales, que se ajustan con las mediciones.

## 4. Operaciones

Hay tres clases, y en JSON se distinguen por sus campos:

```json
{"id": "42@alice/7f3a", "seq": 17, "after": "41@bob/c2e1", "char": "x"}
{"id": "43@alice/7f3a", "seq": 18, "target": "40@bob/c2e1"}
{"id": "44@alice/7f3a", "seq": 19, "set": "member/carol", "value": "reader"}
```

- **Insertar** el carácter `char` detrás del que tiene el id `after`; sin `after`, al principio del texto. Se coloca justo detrás, saltando los caracteres con id mayor que el suyo, también los borrados. Con esa regla, dos inserciones hechas a la vez en el mismo sitio quedan en el mismo orden en todas las réplicas.
- **Borrar** el carácter con el id `target`.
- **Dar un valor** a un dato de la nota. Si hay varias escrituras del mismo dato, gana la de id mayor.

| `set` | `value` | Quién puede |
|---|---|---|
| `member/<usuario>` | `"editor"`, `"reader"` o `null`, que lo quita | el dueño; y el propio usuario, solo con `null`, para salir |
| `trash` | `true` o `false` | el dueño |

Cualquier otro dato no es válido, y al dueño no se le puede quitar ni cambiar de rol.

Crear una nota no tiene operación propia: existe en un servidor desde la primera que le llega de su dueño, al que reconoce por el id de la nota.

`seq` numera las operaciones de cada autor en cada nota: 1, 2, 3…, sin huecos. Un servidor las acepta en ese orden. Si ya tiene ese número, ignora la operación; si le falta alguno anterior, no la acepta todavía, y el cliente la vuelve a enviar.

**Un número no se reutiliza.** Que un servidor rechace una operación no quiere decir que otro no la aceptara antes. Por eso el dispositivo guarda sus operaciones rechazadas tal como eran y, si el usuario recupera el permiso, las envía sin cambios. Dos operaciones distintas con el mismo número dejarían réplicas con textos distintos sin que nadie lo notara.

## 5. API HTTP

- Todo va sobre HTTPS, con cuerpos JSON y rutas que empiezan por `/v1/`. Los campos desconocidos se ignoran. Las horas van en UTC, en formato ISO 8601.
- La sesión es un texto que el cliente no interpreta, y va en la cabecera `Authorization: Bearer <sesión>`. No hace falta para registrarse, iniciar sesión ni pedir la lista de servidores.
- Cualquier petición se puede hacer a cualquiera de los cinco servidores. Los cinco sirven además la página del cliente, en `/`, y cada uno acepta peticiones de la página servida por los otros (CORS).
- Un error responde `{"error": "<código>"}`. Si es un 4xx, no ha cambiado nada. Un 500 o un 503 no aseguran eso: puede que una parte se hiciera, o que se complete después. Por eso el cliente repite la petición.

| Petición | Cuerpo | Si va bien |
|---|---|---|
| `POST /v1/accounts` | `id`, `user`, `password` | 201, cuenta creada; 200 si ya existía con ese mismo `id` |
| `POST /v1/sessions` | `user`, `password`, `device` | 201 con `session`, `account` y `expires` |
| `POST /v1/accounts/<cuenta>/password` | `current`, `new` | 200 con una `session` nueva para este dispositivo y su `expires` |
| `POST /v1/accounts/<cuenta>/logout-all` | | 200 |
| `GET /v1/users?name=<usuario>` | | 200 con `user` |
| `GET /v1/cluster` | | 200 con `servers`, una lista de `id` y `url` |
| `POST /v1/sync` | `notes` (sección 5.1) | 200, con un resultado por nota |

| Código | `error` | Cuándo |
|---|---|---|
| 400 | `bad_request` | el cuerpo no es JSON, o un campo falta o no es válido |
| 400 | `unsupported_version` | la versión de la API ya no se admite |
| 401 | `bad_session` | la sesión falta, no es auténtica, ha caducado o se cerró |
| 401 | `bad_password` | la contraseña no es la de la cuenta |
| 403 | `forbidden` | la cuenta de la ruta no es la de la sesión |
| 404 | `unknown_user` | este servidor no conoce a ese usuario; quizá otro sí |
| 409 | `name_taken` | ese nombre ya es de otra cuenta |
| 413 | `too_large` | el cuerpo o el número de operaciones pasa del límite |
| 500 | `internal` | el servidor ha fallado por dentro |
| 503 | `busy` | el servidor tiene demasiadas peticiones a la vez; la respuesta lleva `Retry-After` |
| 503 | `storage` | el servidor no puede escribir en su disco |
| 503 | `no_majority` | la mayoría no lo ha confirmado a tiempo; ahora no se puede crear ni cambiar una cuenta |

**Repetir una petición no repite su efecto.** Al registrarse, el id de la cuenta lo crea el cliente, y el mismo id no crea dos cuentas: la repetición recibe un 200. Cambiar la contraseña y cerrar sesión en todos dejan sin valor la sesión con la que se piden, así que la repetición recibe un 401. Al sincronizar, cada operación lleva su número.

### 5.1 Sincronizar

El cliente envía, de cada nota que tiene, su vector y las operaciones propias que le faltan al servidor, según el último `vector` que este le dio. El que envía no cuenta las que van en `ops`.

```json
{"notes": {"alice/9c1e": {"vector": {"alice/7f3a": 16, "bob/c2e1": 25},
                          "ops": [{"id": "42@alice/7f3a", "seq": 17, "after": "41@bob/c2e1", "char": "x"}]},
           "carol/31c0": {"vector": {"carol/0b2d": 9}, "ops": []}}}
```

La respuesta trae un resultado por cada una de esas notas y por cada otra de la que el usuario sea miembro:

```json
{"server": "n2", "can_confirm": true, "more": false,
 "notes": {"alice/9c1e": {"status": 200, "confirmed": 16,
                          "vector": {"alice/7f3a": 17, "bob/c2e1": 26},
                          "ops": [{"id": "42@bob/c2e1", "seq": 26, "after": "41@bob/c2e1", "char": "y"}]},
           "carol/31c0": {"status": 403}}}
```

Aquí, alicia y bob escribieron a la vez detrás del mismo carácter, y los dos acabarán leyendo `yx`. Y alicia ya no es miembro de la nota de carol.

| Campo | Qué es |
|---|---|
| `server` | el servidor que responde |
| `can_confirm` | si ahora alcanza a otros dos servidores, que es lo que hace falta para confirmar |
| `more` | si queda más por recibir; en ese caso, el cliente vuelve a sincronizar enseguida |
| `status` | qué ha pasado con esa nota |
| `vector` | lo que el servidor tiene en disco de esa nota |
| `confirmed` | hasta qué número sabe este servidor que están confirmadas las operaciones del dispositivo. Otro puede saber más; vale el mayor |
| `ops` | las operaciones que le faltan al dispositivo |
| `snapshot` | la nota entera, en lugar de `ops`, cuando el dispositivo no la tiene o le falta mucho |

| `status` | Cuándo | ¿Vienen los demás campos? |
|---|---|---|
| 200 | sin errores; lo que se ha aceptado se ve en `vector` | sí |
| 400 | alguna operación enviada no es válida | no |
| 403 | el autor de alguna operación no es el de la sesión, o el usuario no tiene permiso para hacerla o para leer la nota. No se acepta ninguna de esa nota | solo si aún puede leerla |
| 410 | la nota agotó sus 30 días en la papelera | no |
| 503 | este servidor va atrasado en esa nota | no |

**Antes de un 403 por falta de permiso, el servidor comprueba que no va atrasado.** Mira el vector del cliente y, si tiene operaciones del dueño que a él le faltan, responde 503 en esa nota en lugar de juzgar. Así, quien niega un permiso conoce al menos las mismas decisiones del dueño que el cliente. Queda un caso: que el dueño haya vuelto a añadir a alguien y todavía no lo sepan ni el servidor ni el cliente. Ese 403 se corrige solo, como se explica en 5.3.

### 5.2 Instantánea

Es la nota entera, sin la historia de sus operaciones:

```json
{"vector": {"alice/7f3a": 5, "bob/c2e1": 3}, "clock": 8,
 "text": [["1@alice/7f3a", "h"], ["2..3@alice/7f3a"], ["4@alice/7f3a", "a"], ["6@bob/c2e1", "!"]],
 "meta": {"member/bob": {"id": "5@alice/7f3a", "value": "editor"}},
 "waiting": []}
```

Se lee "ha!", con dos caracteres borrados detrás de la `h`.

| Campo | Qué es |
|---|---|
| `vector` | las operaciones que recoge la instantánea |
| `clock` | el contador más alto que conoce la réplica |
| `text` | los caracteres, en orden, cada uno con su id. Los borrados van sin el carácter; los seguidos de un mismo autor, como un rango |
| `meta` | cada dato de la nota, con su valor y el id de la operación que lo escribió |
| `waiting` | las operaciones que han llegado antes que el carácter del que dependen |

Quien la recibe la junta con lo que ya tiene, en lugar de sustituirlo:

- recorre `text` en orden, y cada carácter que le falte lo inserta, con la regla de la sección 4, detrás del que tiene a su izquierda en la instantánea;
- lo que esté borrado en una de las dos queda borrado;
- de cada dato de `meta` se queda con la escritura de id mayor, y de `vector` y `clock`, con el número mayor;
- las operaciones de `waiting` las aplica, o las deja esperando si sigue faltando el carácter del que dependen.

### 5.3 Qué hace el cliente con cada respuesta

| Respuesta | Qué hace |
|---|---|
| ninguna en 2 s, conexión rechazada, 500 o 503 | conserva lo pendiente y lo repite en otro servidor, con los mismos ids |
| 503 en una nota | lo mismo, solo con esa nota |
| 404, o 401 `bad_password` | pregunta a otro servidor antes de darlo por cierto, porque este puede no conocer todavía la cuenta o la contraseña nueva |
| 401 `bad_session` | deja seguir editando y pide iniciar sesión; lo pendiente se envía después |
| 400, 403 o 410 en una nota | deja de enviar sus cambios en esa nota y, si tenía alguno pendiente, ofrece guardarlo como nota propia |
| 400, 403, 409 o 413 en la petición entera | no la repite tal cual |

Lo pendiente no se tira. Si el usuario recupera el permiso, el dispositivo se entera en cuanto sincroniza con un servidor que ya lo sepa, y entonces lo envía.

## 6. Garantías

Las de seguridad se cumplen siempre, sea cual sea el comportamiento de la red y de los tiempos. Las de disponibilidad dicen qué sigue funcionando y bajo qué condiciones. La última columna indica con qué escenarios de la biblioteca del curso se pondrá a prueba cada una.

| | Garantía | Tipo | Escenarios |
|---|---|---|---|
| G1 | **Leo lo que escribo.** Una edición se ve en la réplica del cliente en cuanto se hace, sin esperar a ningún servidor. | seguridad | F12, F19 |
| G2 | **Escritura local siempre disponible.** Un cliente con rol de editor edita aunque no alcance ningún servidor, y lo editado se conserva en el dispositivo. | disponibilidad | F19 |
| G3 | **Convergencia.** Dos réplicas, de cliente o de servidor, que han recibido las mismas operaciones muestran el mismo texto, sea cual sea el orden en que llegaron y aunque alguna llegara repetida. | seguridad | F4, F7, F12, F19, W3 |
| G4 | **Sin pérdida ni duplicación.** Todo carácter insertado y no borrado aparece exactamente una vez, todo carácter borrado deja de aparecer y no reaparece, y lo que un autor escribe seguido conserva su orden. | seguridad | F8, F19, W3 |
| G5 | **Idempotencia.** Recibir otra vez una operación ya recibida no cambia nada. | seguridad | F8, F9, F21 |
| G6 | **Dependencia directa.** Una operación no se hace visible antes que aquello de lo que depende: el carácter detrás del que se inserta, o el que se borra. Mientras tanto, espera. | seguridad | F19 |
| G7 | **Reconciliación al reconectar.** Al recuperar la conexión, el cliente recibe lo que se perdió y envía lo que hizo mientras estaba desconectado. | disponibilidad | F4, F7, F19 |
| G8 | **Durabilidad de lo confirmado.** Una edición confirmada está en disco en al menos 3 de los 5 servidores. Sobrevive a la caída y el reinicio de cualquier número de servidores, y a la pérdida del disco de dos de ellos. Lo mismo vale para una cuenta creada. | seguridad | F1, F2, F5 |
| G9 | **Nivel dos.** Con dos componentes caídos a la vez (dos servidores, dos clientes, o uno de cada), todo cliente que alcance un servidor vivo sigue editando, recibiendo ediciones ajenas, obteniendo confirmaciones, iniciando sesión y registrando cuentas, y toda edición confirmada sigue disponible. Si uno de los caídos es el líder de cuentas, el registro se detiene unos segundos, mientras se elige otro. | disponibilidad | F1, F2, F10 y F15, con los fallos de dos en dos |
| G10 | **Acceso y autoría.** Solo los miembros de una nota la leen, y solo su dueño y sus editores la modifican. Solo el dueño cambia la lista de miembros, aunque cada miembro puede quitarse a sí mismo. Nadie crea operaciones a nombre de otro. | seguridad | F20 |
| G11 | **Nombres únicos.** Nunca hay dos cuentas con el mismo nombre de usuario. A cambio, registrarse puede no estar disponible si el servidor no alcanza a la mayoría. | seguridad | F5, F15 |

## 7. Modelo de consistencia, en historias observables

Para el texto de las notas, **consistencia eventual**, en una forma más fuerte que la mínima: dos réplicas que han recibido las mismas operaciones tienen el mismo texto, sin coordinarse para decidirlo. Mientras les falten operaciones, pueden diferir. Además, cada cliente:

- lee lo que escribe;
- no retrocede: su réplica solo avanza, aunque cambie a un servidor más atrasado;
- ve sus escrituras aceptadas en el orden en que las hizo.

Los cambios en las cuentas tienen un único orden, el mismo en todos los servidores. Un servidor puede ir atrasado al aplicarlos.

```
Permitida: editar sin conexión y sincronizar después
  alicia, sin red:  inserta "x" en 0   -> lee "x"; estado "en el dispositivo"
  alicia, con red:  sincroniza         -> estado "enviada"
                    sincroniza         -> estado "confirmada"
  bob:              sincroniza         -> lee "x"

Permitida: dos inserciones a la vez en el mismo sitio
  alicia: inserta "x" en 0      bob: inserta "y" en 0
  tras sincronizar, los dos leen "yx", o los dos leen "xy"

Permitida: partición entre {n1, n2} y {n3, n4, n5}
  con n1:   registrar "ana"   -> 503 no_majority
  con n3:   registrar "ana"   -> 201
  con cualquiera se sigue editando; lo editado con n1 o n2 queda sin confirmar
  hasta que se repare la red

Permitida: un servidor atrasado
  alicia, con n2:   añade a bob como editor
  bob, con n2:      sincroniza   -> recibe la nota
  bob, con n4, que todavía no tiene ese cambio:
                    sincroniza   -> 503 en esa nota; conserva lo pendiente
  bob, con n1:      sincroniza   -> 200

No permitidas
  alicia y bob han recibido las mismas operaciones, y una lee "yx" y el otro "xy"  (G3)
  una edición confirmada desaparece al perder el disco de dos servidores           (G8)
  mallory envía una operación del autor alice/7f3a y se acepta                     (G10)
  un servidor da un 403 a bob sin tener la operación que lo hizo editor, cuando
  el dispositivo de bob sí la tiene                                                (5.1)
  hay dos cuentas con el nombre "ana"                                              (G11)
```

## 8. Lo que no se garantiza

- **Cuándo se converge.** Dos réplicas coinciden cuando han recibido lo mismo, pero no se promete en cuánto tiempo, ni que dos réplicas muestren lo mismo en el mismo instante.
- **Causalidad completa y orden global.** Solo se respeta la dependencia directa (G6). Tampoco se promete cuál de dos inserciones hechas a la vez en el mismo sitio va primero, solo que es la misma en todas las réplicas.
- **Lo no confirmado de un dispositivo que pierde sus datos.** Si se borran los datos del navegador, o el archivo del cliente, antes de confirmar, eso se pierde.
- **Revocación inmediata.** Quitar a alguien de una nota, cambiar una contraseña o cerrar todas las sesiones vale en cada servidor desde que se entera. Un servidor aislado puede seguir aceptando lo anterior, y no reconocer la contraseña nueva, hasta reconectarse. Lo que aceptó mientras tanto se conserva.
- **Restaurar a última hora durante un aislamiento largo.** Si un servidor acepta una restauración y no consigue pasarla a los demás antes de que borren la nota, gana el borrado. Al dueño se le ofrece guardarla como nueva.
- **Servidores con la fecha equivocada.** Los plazos de la papelera y de las sesiones se miden con la hora de los servidores. Uno que vaya más de 7 días adelantado puede borrar una nota que aún se podía restaurar, y cualquier desajuste adelanta o retrasa la caducidad de las sesiones.
- **Registrarse después de perder discos.** Las notas se recuperan del todo, pero un servidor que perdió su disco deja de contar para la mayoría, y registrarse tolera un fallo menos por cada disco perdido.
- **Dos copias de un mismo dispositivo.** Si se copian los datos de un cliente a otro sitio, se restaura una copia antigua o se modifica el cliente a propósito, pueden salir dos operaciones distintas con el mismo número. Las réplicas de esa nota quedarían distintas sin aviso. Solo afecta a notas que ese usuario puede editar. Un dispositivo nuevo inicia sesión; no se copia de otro.
- **Servidores maliciosos.** Se confía en los cinco servidores y en quien los administra.
- **Formato enriquecido, adjuntos y recuperación de una contraseña olvidada.** No existen.

Tampoco forman parte del contrato la interfaz ni lo que el cliente ofrezca además de esto, como la búsqueda o los cursores de otros usuarios, ni las herramientas de operación, como el estado de un servidor, sus logs y la inyección de fallos.

## 9. Cambios respecto a la versión 1.6

La 2.0 es incompatible con la 1.6, y el motivo está en P15, que pide que los clientes mantengan réplicas locales y sigan trabajando sin conexión. La 1.6 lo simulaba: las réplicas vivían en los servidores y desconectarse era un interruptor.

| | 1.6 | 2.0 |
|---|---|---|
| Una réplica es | un servidor | la copia de una nota en un dispositivo o en un servidor |
| Editar | pedir a una réplica "inserta en la posición `i`" | editar en el dispositivo y enviar después una operación con id propio |
| Estar sin conexión | un interruptor de la réplica | no alcanzar ningún servidor |
| Documentos | uno | varias notas, con dueño, miembros y papelera |
| Durabilidad | ninguna | lo confirmado está en disco en 3 de 5 servidores |
| Quién edita | cualquiera que llegue a la API | usuarios con cuenta y permiso |
| Matar, crear y mover réplicas, y leer sus logs | parte de la API | herramientas de operación, fuera del contrato |
| Garantías | G1 a G7 | las mismas, ahora también en la réplica del dispositivo, y G8 a G11 |

**Versiones futuras.** Añadir campos no cambia la versión, porque los desconocidos se ignoran. Un cambio incompatible abriría `/v2/` junto a `/v1/`. Una versión que ya no se admita recibe un `unsupported_version`, para que el cliente pida actualizarse sin perder lo pendiente.

| Versión | Fecha | Cambio |
|---|---|---|
| 2.0 | 2026-12-31 | Primera versión del contrato nativo. |
