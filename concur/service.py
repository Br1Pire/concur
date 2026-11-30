"""Servicio: el conjunto de réplicas visto desde fuera.

Es la única capa que habla con Ray para atender a la API. Lo que ofrece (estado,
insertar, borrar, desconectar, reconectar, sincronizar) no menciona actores.
"""

import os
import random
import threading

import ray
from ray.exceptions import RayTaskError

from concur.registry import Registry
from concur.replica import Replica
from concur.sync import reconnect, sync_periodically, sync_round


class NotFound(Exception):
    """La réplica pedida no existe."""


class Service:
    def __init__(self, names, log_dir=None, sync_interval=None):
        self.registry = Registry.remote()
        self.replicas = {}
        for name in names:
            log_path = os.path.join(log_dir, f"{name}.jsonl") if log_dir else None
            self.replicas[name] = Replica.remote(name, log_path)
        ray.get([self.registry.register.remote(n, r) for n, r in self.replicas.items()])

        self._rng = random.Random()
        self._next_client = 0  # turno del próximo cliente (round-robin)
        self._assign_lock = threading.Lock()  # la API atiende peticiones en paralelo
        self._stop = threading.Event()
        self._thread = None
        if sync_interval:  # sincronización de fondo; sin intervalo, solo bajo petición
            self._thread = threading.Thread(
                target=sync_periodically, args=(self.registry, sync_interval, self._stop), daemon=True
            )
            self._thread.start()

    def close(self):
        self._stop.set()
        if self._thread:
            self._thread.join()
        for replica in self.replicas.values():
            ray.kill(replica)
        ray.kill(self.registry)

    def names(self):
        return list(self.replicas)

    def _get(self, name):
        if name not in self.replicas:
            raise NotFound(name)
        return self.replicas[name]

    def assign(self) -> str:
        """Reparte los clientes entre las réplicas por turnos (round-robin), para que el
        cliente no tenga que elegir servidor."""
        with self._assign_lock:
            names = self.names()
            name = names[self._next_client % len(names)]
            self._next_client += 1
        return name

    def state(self, name) -> dict:
        return ray.get(self._get(name).state.remote())

    def _wait(self, ref):
        """Espera el resultado. Si la réplica rechazó la petición (posición fuera de rango,
        carácter inválido), devuelve ese error tal cual y no el envoltorio de Ray, que
        incluye detalles internos (procesos, rutas) que no deben salir por la API."""
        try:
            return ray.get(ref)
        except RayTaskError as e:
            raise getattr(e, "cause", e) from None

    def insert(self, name, index: int, char: str, user: str | None = None) -> dict:
        self._wait(self._get(name).insert.remote(index, char, user))
        return self.state(name)

    def delete(self, name, index: int, user: str | None = None) -> dict:
        self._wait(self._get(name).delete.remote(index, user))
        return self.state(name)

    def go_offline(self, name) -> dict:
        ray.get(self._get(name).set_online.remote(False))
        return self.state(name)

    def go_online(self, name) -> dict:
        """Reconecta y pone al día; indica cuántas operaciones recibió."""
        self._get(name)
        received = reconnect(self.registry, name)
        return {**self.state(name), "received": received}

    def sync_now(self) -> None:
        sync_round(self.registry, self._rng)
