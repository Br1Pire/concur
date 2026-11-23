"""Sincronización entre réplicas por anti-entropía (pull-push).

Se hace desde fuera de los actores, no dentro: si `a` esperara a `b` con
`ray.get` mientras `b` espera a `a`, los dos quedarían bloqueados (un actor
atiende una llamada cada vez).
"""

import ray


def sync_pair(a, b) -> tuple[int, int]:
    """Intercambia con `a` y `b` lo que le falta a cada una.

    Devuelve cuántas operaciones se enviaron a `a` y a `b`.
    """
    vector_a, vector_b = ray.get([a.vector.remote(), b.vector.remote()])
    for_a, for_b = ray.get([b.missing.remote(vector_a), a.missing.remote(vector_b)])
    ray.get([a.apply.remote(for_a), b.apply.remote(for_b)])
    return len(for_a), len(for_b)
