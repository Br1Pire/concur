"""Secuencia replicada: el texto del documento en una réplica.

Módulo puro, sin Ray. Las ediciones locales y las operaciones de otras réplicas
pasan por el mismo camino, `apply`.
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
        self._last_seq = 0  # nº de la última operación propia, sin huecos
        self._items: list[Element] = []  # en orden de documento, con tombstones
        self._by_id: dict[OpId, Element] = {}  # para saber si un carácter ya llegó
        self._seen: set[OpId] = set()  # ids de operaciones ya aplicadas
        self.pending: list[Insert | Delete] = []  # esperan a que llegue su causa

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
        self._last_seq += 1
        op = Insert(OpId(self.clock, self.replica_id), after, char, self._last_seq)
        self.apply(op)
        return op

    def delete(self, index: int) -> Delete:
        """Borra el carácter visible en `index` y devuelve la operación."""
        visible = self._visible()
        if not 0 <= index < len(visible):
            raise IndexError(f"posición fuera de rango: {index}")

        self.clock += 1
        self._last_seq += 1
        op = Delete(OpId(self.clock, self.replica_id), visible[index].id, self._last_seq)
        self.apply(op)
        return op

    def apply(self, op: Insert | Delete) -> str:
        """Aplica una operación, propia o de otra réplica.

        Es idempotente (repetirla no cambia nada) y, si su causa aún no ha
        llegado, la deja en `pending` hasta que llegue. Devuelve qué pasó:
        "applied", "duplicate" o "pending".
        """
        if op.id in self._seen:
            return "duplicate"
        if not self._ready(op):
            if op not in self.pending:
                self.pending.append(op)
            return "pending"
        self._apply_now(op)
        self._drain_pending()
        return "applied"

    def _ready(self, op: Insert | Delete) -> bool:
        """Una inserción necesita su `after`; un borrado, su `target`."""
        needed = op.after if isinstance(op, Insert) else op.target
        return needed is None or needed in self._by_id

    def _apply_now(self, op: Insert | Delete) -> None:
        # Regla de Lamport: lo que escriba después tendrá un id mayor que lo visto.
        self.clock = max(self.clock, op.id.counter)
        self._seen.add(op.id)
        if isinstance(op, Insert):
            self._integrate(op)
        else:
            self._by_id[op.target].deleted = True

    def _drain_pending(self) -> None:
        """Aplicar una operación puede desbloquear otras; repetir hasta que no."""
        progress = True
        while progress:
            progress = False
            for op in list(self.pending):
                if op.id in self._seen:
                    self.pending.remove(op)
                elif self._ready(op):
                    self.pending.remove(op)
                    self._apply_now(op)
                    progress = True

    def _integrate(self, op: Insert) -> None:
        """Coloca la inserción tras `after`, desempatando con las concurrentes.

        Justo detrás de `after` puede haber elementos insertados por otras
        réplicas en el mismo sitio (o colgando de ellos). Todos tienen id mayor
        que `after`. Se salta los que tengan id mayor que el nuevo: el id mayor
        queda más cerca de `after`. Así todas las réplicas llegan al mismo orden.
        """
        i = self._find(op.after) + 1
        while i < len(self._items) and self._items[i].id > op.id:
            i += 1
        element = Element(op.id, op.char)
        self._items.insert(i, element)
        self._by_id[op.id] = element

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
