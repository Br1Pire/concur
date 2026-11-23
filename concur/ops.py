"""Identificadores y operaciones del documento.

Este módulo es puro: no sabe nada de Ray ni de la red.
"""

from typing import NamedTuple, Optional


class OpId(NamedTuple):
    """Identificador único de una operación (y del carácter que inserta).

    `counter` es un reloj de Lamport; `replica` desempata entre réplicas que usan
    el mismo contador. Las tuplas se comparan campo a campo, así que los ids
    quedan en un orden total igual en todas las réplicas.

    El contador da saltos (se adelanta al recibir operaciones ajenas), así que
    no sirve para saber si falta alguna operación: para eso está `seq` en la
    operación.
    """

    counter: int
    replica: str


class Insert(NamedTuple):
    """Inserta `char` justo después del carácter con id `after`.

    `after` es None cuando se inserta al principio del documento. Se referencia
    por id y no por posición: una posición numérica cambia según lo que haya
    llegado antes a cada réplica, un id no.
    """

    id: OpId
    after: Optional[OpId]
    char: str
    seq: int  # nº de operación de su réplica de origen: 1, 2, 3... sin huecos


class Delete(NamedTuple):
    """Marca como borrado el carácter con id `target`.

    El carácter no se quita de la secuencia (tombstone): otras réplicas pueden
    seguir usándolo como referencia en sus inserciones.
    """

    id: OpId
    target: OpId
    seq: int
