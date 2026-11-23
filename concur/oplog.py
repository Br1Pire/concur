"""Log de operaciones y vector de versiones.

Módulo puro, sin Ray. Guarda todas las operaciones conocidas agrupadas por su
réplica de origen y numeradas por `seq`. Con eso una réplica puede resumir lo
que sabe (el vector) y calcular qué le falta a otra.
"""

from concur.ops import Delete, Insert


class OpLog:
    def __init__(self):
        self._ops: dict[str, dict[int, Insert | Delete]] = {}  # origen -> seq -> op
        self._vector: dict[str, int] = {}  # origen -> mayor n con 1..n completas

    def add(self, op: Insert | Delete) -> bool:
        """Guarda la operación. Devuelve False si ya estaba."""
        origin = op.id.replica
        ops = self._ops.setdefault(origin, {})
        if op.seq in ops:
            return False
        ops[op.seq] = op

        # El vector solo avanza por prefijo sin huecos: si llega la 3 sin la 2,
        # sigue en 1 hasta que llegue la 2.
        n = self._vector.get(origin, 0)
        while n + 1 in ops:
            n += 1
        self._vector[origin] = n
        return True

    def vector(self) -> dict[str, int]:
        """Resumen de lo que se conoce: {origen: operaciones seguidas desde la 1}."""
        return dict(self._vector)

    def missing(self, other: dict[str, int]) -> list[Insert | Delete]:
        """Operaciones que aquí se tienen y a quien envió el vector `other` le faltan.

        Si el otro ya tiene alguna suelta por encima de un hueco, se le reenvía;
        no hace daño porque aplicar es idempotente.
        """
        result = []
        for origin, ops in self._ops.items():
            known = other.get(origin, 0)
            result.extend(ops[seq] for seq in sorted(ops) if seq > known)
        return result
