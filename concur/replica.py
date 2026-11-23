"""Réplica del documento como actor de Ray.

Cada actor es un proceso con su propia `Sequence`. Esta capa solo la expone por
llamadas remotas; la lógica de convergencia vive en `concur.sequence`.
"""

import os

import ray

from concur.sequence import Sequence


@ray.remote
class Replica:
    def __init__(self, replica_id: str):
        self.replica_id = replica_id
        self.seq = Sequence(replica_id)

    def insert(self, index: int, char: str):
        """Edición local; devuelve la operación para poder enviarla a otras réplicas."""
        return self.seq.insert(index, char)

    def delete(self, index: int):
        return self.seq.delete(index)

    def apply(self, ops) -> None:
        """Aplica operaciones que vienen de otra réplica."""
        for op in ops:
            self.seq.apply(op)

    def text(self) -> str:
        return self.seq.text()

    def pid(self) -> int:
        return os.getpid()
