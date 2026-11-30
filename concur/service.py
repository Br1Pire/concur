"""Servicio: el conjunto de réplicas visto desde fuera.

Es la única capa que habla con Ray para atender a la API. Lo que ofrece (estado,
insertar, borrar, desconectar, reconectar, sincronizar) no menciona actores.
"""

import json
import os
import random
import threading
import time

import ray
from ray.exceptions import RayTaskError

from concur.registry import Registry
from concur.replica import Replica
from concur.sync import reconnect, sync_periodically, sync_round


class NotFound(Exception):
    """La réplica pedida no existe."""


CLIENT_TTL = 3.0  # segundos que se recuerda a un cliente desde su último latido


class Service:
    def __init__(self, names, log_dir=None, sync_interval=None, client_ttl=CLIENT_TTL):
        self.registry = Registry.remote()
        self.log_dir = log_dir
        self.replicas = {}
        for name in names:
            log_path = os.path.join(log_dir, f"{name}.jsonl") if log_dir else None
            self.replicas[name] = Replica.remote(name, log_path)
        ray.get([self.registry.register.remote(n, r) for n, r in self.replicas.items()])

        self._rng = random.Random()
        self._next_client = 0  # turno del próximo cliente (round-robin)
        self._assign_lock = threading.Lock()  # la API atiende peticiones en paralelo
        # Clientes vistos: id -> (réplica, nombre, instante del último latido). Es estado
        # con caducidad: si un cliente deja de mandar latidos, desaparece solo.
        self._clients = {}
        self._moves = {}  # cliente -> réplica a la que debe pasar (se le dice en su próximo latido)
        self._client_ttl = client_ttl
        self._clients_lock = threading.Lock()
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

    def heartbeat(self, name, client: str, user: str | None) -> str:
        """Un cliente avisa de que sigue editando a través de la réplica `name`.

        Devuelve la réplica que debe usar: la misma, o otra si se pidió moverlo. El
        cliente no la elige solo; es la forma en que el sistema le redirige.
        """
        self._get(name)
        with self._clients_lock:
            self._clients[client] = (name, user, time.monotonic())
            target = self._moves.get(client, name)
            if target == name:
                self._moves.pop(client, None)  # ya está donde debe
            return target

    def move_client(self, client: str, name) -> None:
        """Pide que un cliente pase a la réplica `name`; cambiará en su próximo latido."""
        self._get(name)
        with self._clients_lock:
            self._expire()
            if client not in self._clients:
                raise NotFound(f"cliente {client}")
            self._moves[client] = name

    def clients_of(self, name) -> list[dict]:
        """Clientes que usan esta réplica, según latidos recientes: [{"id", "user"}]."""
        with self._clients_lock:
            self._expire()
            found = [{"id": c, "user": user or "anónimo"}
                     for c, (replica, user, _) in self._clients.items() if replica == name]
        return sorted(found, key=lambda c: (c["user"], c["id"]))

    def _expire(self) -> None:
        """Olvida a los clientes sin latido reciente (llamar con el cerrojo tomado)."""
        now = time.monotonic()
        for client in [c for c, (_, _, seen) in self._clients.items() if now - seen > self._client_ttl]:
            del self._clients[client]
            self._moves.pop(client, None)

    def logs(self, name=None, user=None, limit=500) -> list[dict]:
        """Registros de una réplica, o de todas mezclados por tiempo: la historia del sistema.

        Con `user`, las ediciones de ese cliente y también su llegada a las demás réplicas
        (el nombre solo está en el registro local; la operación se sigue por su id).
        """
        if name is not None:
            self._get(name)
        if not self.log_dir:
            return []
        records = []
        for n in self.names():
            path = os.path.join(self.log_dir, f"{n}.jsonl")
            if not os.path.exists(path):
                continue
            with open(path, encoding="utf-8") as f:
                for line in f:
                    try:
                        records.append(json.loads(line))
                    except json.JSONDecodeError:
                        pass  # la última línea puede estar a medio escribir
        if user is not None:
            ops = {r["op"] for r in records if r.get("event") == "local" and r.get("user") == user}
            records = [r for r in records if r.get("op") in ops]
        if name is not None:
            records = [r for r in records if r.get("replica") == name]
        records.sort(key=lambda r: r["ts"])
        return records[-limit:]

    def state(self, name) -> dict:
        return {**ray.get(self._get(name).state.remote()), "clients": self.clients_of(name)}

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
