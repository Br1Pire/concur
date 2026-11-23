"""Registro de réplicas: dónde se anuncian y se encuentran.

Guarda nombre -> handle del actor. No sabe si una réplica sigue viva: si muere,
su entrada queda obsoleta hasta que alguien la quite.
"""

import ray


@ray.remote
class Registry:
    def __init__(self):
        self._members = {}

    def register(self, name: str, handle) -> None:
        self._members[name] = handle

    def unregister(self, name: str) -> None:
        self._members.pop(name, None)

    def members(self) -> dict:
        """Copia del estado actual: nombre -> handle."""
        return dict(self._members)
