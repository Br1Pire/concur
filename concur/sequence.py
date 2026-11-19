"""Secuencia replicada: el texto del documento en una réplica.

Módulo puro, sin Ray. Por ahora solo edición local; aplicar operaciones de
otras réplicas, borrar y desempatar concurrentes llegan después.
"""

from concur.ops import Insert, OpId


class Sequence:
    def __init__(self, replica_id: str):
        self.replica_id = replica_id
        self.clock = 0  # reloj de Lamport: solo sube
        self._items: list[Insert] = []  # en orden de documento

    def insert(self, index: int, char: str) -> Insert:
        """Inserta `char` en la posición `index` y devuelve la operación creada."""
        if len(char) != 1:
            raise ValueError("insert espera un solo carácter")
        if not 0 <= index <= len(self._items):
            raise IndexError(f"posición fuera de rango: {index}")

        # La operación guarda el id del vecino de la izquierda, no el índice.
        after = self._items[index - 1].id if index > 0 else None
        self.clock += 1
        op = Insert(OpId(self.clock, self.replica_id), after, char)

        # Su id es mayor que todos los que esta réplica conoce, así que
        # colocarla justo detrás de `after` es correcto sin más reglas.
        self._items.insert(index, op)
        return op

    def text(self) -> str:
        return "".join(item.char for item in self._items)
