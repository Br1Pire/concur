"""Integración: dos réplicas en procesos distintos sincronizadas por vector."""

import ray

from concur.replica import Replica
from concur.sync import sync_pair


def test_two_replicas_converge_after_sync(ray_cluster):
    a, b = Replica.remote("a"), Replica.remote("b")

    # Editan sin verse.
    for i, c in enumerate("hi"):
        ray.get(a.insert.remote(i, c))
    for i, c in enumerate("yo"):
        ray.get(b.insert.remote(i, c))
    assert ray.get(a.text.remote()) != ray.get(b.text.remote())

    sent = sync_pair(a, b)
    assert sent == (2, 2)
    text_a, text_b = ray.get([a.text.remote(), b.text.remote()])
    assert text_a == text_b
    assert sorted(text_a) == sorted("hiyo")  # no se pierde ni se duplica nada

    # Una segunda ronda no tiene nada que enviar.
    assert sync_pair(a, b) == (0, 0)


def test_sync_repairs_an_operation_that_arrived_alone(ray_cluster):
    a, b = Replica.remote("a"), Replica.remote("b")
    ops = [ray.get(a.insert.remote(i, c)) for i, c in enumerate("abc")]

    ray.get(b.apply.remote([ops[2]]))  # a b solo le llegó la última
    assert ray.get(b.text.remote()) == ""  # su causa falta: espera en pending

    sync_pair(a, b)
    assert ray.get(b.text.remote()) == "abc"
    assert ray.get(b.vector.remote()) == {"a": 3}
