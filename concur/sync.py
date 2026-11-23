"""Sincronización entre réplicas por anti-entropía (pull-push).

Se hace desde fuera de los actores, no dentro: si `a` esperara a `b` con
`ray.get` mientras `b` espera a `a`, los dos quedarían bloqueados (un actor
atiende una llamada cada vez).
"""

import random
import threading

import ray
from ray.exceptions import RayActorError


def sync_pair(a, b) -> tuple[int, int] | None:
    """Intercambia entre `a` y `b` lo que le falta a cada una.

    Devuelve cuántas operaciones se enviaron a `a` y a `b`, o None si no hubo
    intercambio porque alguna está desconectada.
    """
    if not all(ray.get([a.is_online.remote(), b.is_online.remote()])):
        return None
    vector_a, vector_b = ray.get([a.vector.remote(), b.vector.remote()])
    for_a, for_b = ray.get([b.missing.remote(vector_a), a.missing.remote(vector_b)])
    ray.get([a.apply.remote(for_a), b.apply.remote(for_b)])
    return len(for_a), len(for_b)


def sync_round(registry, rng: random.Random) -> list[tuple[str, str, tuple[int, int] | None]]:
    """Una ronda de gossip: cada réplica se sincroniza con otra al azar.

    Los miembros se descubren en el registro. Devuelve (réplica, vecino, enviadas);
    `enviadas` es None si el vecino o la réplica no respondieron (entrada obsoleta
    en el registro): se anota y se sigue, para que el bucle no se caiga.
    """
    members = ray.get(registry.members.remote())
    names = sorted(members)
    results = []
    for name in names:
        others = [n for n in names if n != name]
        if not others:
            continue
        peer = rng.choice(others)
        try:
            sent = sync_pair(members[name], members[peer])
        except RayActorError:
            sent = None
        results.append((name, peer, sent))
    return results


def sync_periodically(registry, interval: float, stop: threading.Event, seed=None) -> None:
    """Repite rondas cada `interval` segundos hasta que se active `stop`."""
    rng = random.Random(seed)
    while not stop.is_set():
        sync_round(registry, rng)
        stop.wait(interval)


def reconnect(registry, name: str) -> int:
    """Reconecta la réplica `name` y la pone al día con las demás ahora mismo.

    Es el mismo intercambio por vector de siempre: lo que `name` hizo offline
    sale hacia las demás y lo que se perdió llega a `name`. Devuelve cuántas
    operaciones recibió.
    """
    members = ray.get(registry.members.remote())
    me = members[name]
    ray.get(me.set_online.remote(True))

    received = 0
    for other_name, other in members.items():
        if other_name == name:
            continue
        try:
            sent = sync_pair(me, other)
        except RayActorError:
            continue  # entrada obsoleta en el registro
        if sent:  # None si la otra está desconectada
            received += sent[0]
    return received
