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
from concur.oplog import OpLog
from concur.sequence import Sequence


def op_name(op_id: OpId | None) -> str | None:
    """Id estable y legible para los registros: contador@réplica."""
    return None if op_id is None else f"{op_id.counter}@{op_id.replica}"


def describe(op: Insert | Delete) -> dict:
    if isinstance(op, Insert):
        return {"kind": "insert", "op": op_name(op.id), "seq": op.seq, "after": op_name(op.after), "char": op.char}
    return {"kind": "delete", "op": op_name(op.id), "seq": op.seq, "target": op_name(op.target)}


@ray.remote
class Replica:
    def __init__(self, replica_id: str, log_path: str | None = None):
        self.replica_id = replica_id
        self.seq = Sequence(replica_id)
        self.oplog = OpLog()  # todas las operaciones conocidas, para sincronizar
        self.online = True  # offline: edita en local pero no envía ni recibe
        self._log_file = None
        if log_path:
            os.makedirs(os.path.dirname(log_path) or ".", exist_ok=True)
            self._log_file = open(log_path, "a", buffering=1, encoding="utf-8")
        self._log("start")

    def insert(self, index: int, char: str):
        """Edición local; devuelve la operación para poder enviarla a otras réplicas."""
        op = self.seq.insert(index, char)
        self.oplog.add(op)
        self._log("local", **describe(op), text=self.seq.text())
        return op

    def delete(self, index: int):
        op = self.seq.delete(index)
        self.oplog.add(op)
        self._log("local", **describe(op), text=self.seq.text())
        return op

    def set_online(self, online: bool) -> None:
        """Interruptor de red. Offline equivale a una partición de esta réplica."""
        if online != self.online:
            self.online = online
            self._log("online" if online else "offline")

    def is_online(self) -> bool:
        return self.online

    def apply(self, ops) -> None:
        """Aplica operaciones que vienen de otra réplica."""
        if not self.online:
            # No se pierden: siguen en el log de quien las envió y el vector
            # las reclamará al reconectar.
            self._log("dropped", count=len(ops))
            return
        for op in ops:
            self.oplog.add(op)
            status = self.seq.apply(op)
            self._log(
                "remote",
                **describe(op),
                status=status,
                pending=len(self.seq.pending),
                text=self.seq.text(),
            )

    def vector(self) -> dict:
        """Resumen de lo que esta réplica conoce: {origen: operaciones seguidas}."""
        return self.oplog.vector()

    def missing(self, vector: dict) -> list:
        """Operaciones que esta réplica tiene y quien envió `vector` no."""
        return self.oplog.missing(vector)

    def text(self) -> str:
        return self.seq.text()

    def state(self) -> dict:
        """Todo lo que hace falta para mostrar esta réplica."""
        return {
            "name": self.replica_id,
            "online": self.online,
            "text": self.seq.text(),
            "vector": self.oplog.vector(),
            "pending": len(self.seq.pending),
        }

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
