"""Réplica del documento como actor de Ray.

Cada actor es un proceso con su propia `Sequence`. Esta capa solo la expone por
llamadas remotas y deja un registro de lo que ocurre; la lógica de convergencia
vive en `concur.sequence`.
"""

import json
import os
import time

import ray

from concur.ops import Delete, Insert, OpId
from concur.sequence import Sequence


def op_name(op_id: OpId | None) -> str | None:
    """Id estable y legible para los registros: contador@réplica."""
    return None if op_id is None else f"{op_id.counter}@{op_id.replica}"


def describe(op: Insert | Delete) -> dict:
    if isinstance(op, Insert):
        return {"kind": "insert", "op": op_name(op.id), "after": op_name(op.after), "char": op.char}
    return {"kind": "delete", "op": op_name(op.id), "target": op_name(op.target)}


@ray.remote
class Replica:
    def __init__(self, replica_id: str, log_path: str | None = None):
        self.replica_id = replica_id
        self.seq = Sequence(replica_id)
        self._log_file = None
        if log_path:
            os.makedirs(os.path.dirname(log_path) or ".", exist_ok=True)
            self._log_file = open(log_path, "a", buffering=1, encoding="utf-8")
        self._log("start")

    def insert(self, index: int, char: str):
        """Edición local; devuelve la operación para poder enviarla a otras réplicas."""
        op = self.seq.insert(index, char)
        self._log("local", **describe(op), text=self.seq.text())
        return op

    def delete(self, index: int):
        op = self.seq.delete(index)
        self._log("local", **describe(op), text=self.seq.text())
        return op

    def apply(self, ops) -> None:
        """Aplica operaciones que vienen de otra réplica."""
        for op in ops:
            status = self.seq.apply(op)
            self._log(
                "remote",
                **describe(op),
                status=status,
                pending=len(self.seq.pending),
                text=self.seq.text(),
            )

    def text(self) -> str:
        return self.seq.text()

    def pid(self) -> int:
        return os.getpid()

    def _log(self, event: str, **fields) -> None:
        """Una línea JSON por evento."""
        if self._log_file is None:
            return
        record = {
            "ts": round(time.time(), 6),
            "replica": self.replica_id,
            "pid": os.getpid(),
            "event": event,
            **fields,
        }
        self._log_file.write(json.dumps(record, ensure_ascii=False) + "\n")
