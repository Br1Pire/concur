"""Secuencia replicada: el texto del documento en una réplica.

Módulo puro, sin Ray. Por ahora solo edición local con borrado por tombstones;
aplicar operaciones de otras réplicas llega a continuación.
"""

from dataclasses import dataclass

from concur.ops import Delete, Insert, OpId


@dataclass
class Element:
    id: OpId
    char: str
    deleted: bool = False


class Sequence:
    def __init__(self, replica_id: str):
        self.replica_id = replica_id
        self.clock = 0  # reloj de Lamport: solo sube
        self._items: list[Element] = []  # en orden de documento, con tombstones

    def insert(self, index: int, char: str) -> Insert:
        """Inserta `char` en la posición visible `index` y devuelve la operación."""
        if len(char) != 1:
            raise ValueError("insert espera un solo carácter")
        visible = self._visible()
        if not 0 <= index <= len(visible):
            raise IndexError(f"posición fuera de rango: {index}")

        # La operación guarda el id del vecino de la izquierda, no el índice.
        after = visible[index - 1].id if index > 0 else None
        self.clock += 1
        op = Insert(OpId(self.clock, self.replica_id), after, char)

        # Su id es mayor que todos los que esta réplica conoce, así que
        # colocarla justo detrás de `after` es correcto sin más reglas.
        self._items.insert(self._find(after) + 1, Element(op.id, op.char))
        return op

    def delete(self, index: int) -> Delete:
        """Borra el carácter visible en `index` y devuelve la operación."""
        visible = self._visible()
        if not 0 <= index < len(visible):
            raise IndexError(f"posición fuera de rango: {index}")

        self.clock += 1
        op = Delete(OpId(self.clock, self.replica_id), visible[index].id)
        visible[index].deleted = True
        return op

    def text(self) -> str:
        return "".join(e.char for e in self._visible())

    def _visible(self) -> list[Element]:
        return [e for e in self._items if not e.deleted]

    def _find(self, char_id: OpId | None) -> int:
        """Posición en `_items` del carácter `char_id`; -1 para el inicio."""
        if char_id is None:
            return -1
        for i, e in enumerate(self._items):
            if e.id == char_id:
                return i
        raise KeyError(char_id)
