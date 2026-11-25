"""Integración: dos réplicas en procesos distintos sincronizadas por vector."""

import random
import threading
import time

import ray

from concur.registry import Registry
from concur.replica import Replica
from concur.sync import reconnect, sync_pair, sync_periodically, sync_round


def start_cluster(names):
    """Réplicas registradas en un registro, listas para sincronizarse."""
    registry = Registry.remote()
    replicas = {n: Replica.remote(n) for n in names}
    ray.get([registry.register.remote(n, r) for n, r in replicas.items()])
    return registry, replicas


def texts(replicas):
    return ray.get([r.text.remote() for r in replicas.values()])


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
    a_id = ray.get(a.state.remote())["id"]  # la identidad de autor lleva un sufijo único
    assert ray.get(b.vector.remote()) == {a_id: 3}


def test_gossip_rounds_spread_an_edit_to_everyone(ray_cluster):
    registry, replicas = start_cluster(["a", "b", "c", "d"])
    for i, c in enumerate("hi"):
        ray.get(replicas["a"].insert.remote(i, c))

    rng = random.Random(0)
    for rounds in range(1, 21):
        sync_round(registry, rng)
        if texts(replicas) == ["hi"] * 4:
            break
    assert texts(replicas) == ["hi"] * 4, "no convergieron en 20 rondas"


def test_periodic_sync_runs_in_the_background(ray_cluster):
    registry, replicas = start_cluster(["a", "b", "c"])
    stop = threading.Event()
    thread = threading.Thread(target=sync_periodically, args=(registry, 0.1, stop, 0))
    thread.start()
    try:
        for i, c in enumerate("ok"):
            ray.get(replicas["a"].insert.remote(i, c))
        deadline = time.time() + 15
        while texts(replicas) != ["ok"] * 3 and time.time() < deadline:
            time.sleep(0.1)
        assert texts(replicas) == ["ok"] * 3
    finally:
        stop.set()
        thread.join()


def test_round_survives_a_dead_replica_still_in_the_registry(ray_cluster):
    registry, replicas = start_cluster(["a", "b", "c"])
    ray.kill(replicas["c"])  # el registro no se entera: sigue listándola

    results = sync_round(registry, random.Random(0))  # no debe lanzar excepción
    assert any(sent is None for _, _, sent in results)


def test_offline_replica_keeps_editing_but_is_not_synced(ray_cluster):
    a, b = Replica.remote("a"), Replica.remote("b")
    ray.get(a.set_online.remote(False))

    ray.get(a.insert.remote(0, "x"))  # sigue aceptando ediciones locales
    ray.get(b.insert.remote(0, "y"))

    assert sync_pair(a, b) is None  # no hay intercambio
    assert ray.get(a.text.remote()) == "x"
    assert ray.get(b.text.remote()) == "y"


def test_offline_replica_drops_incoming_operations(ray_cluster):
    a, b = Replica.remote("a"), Replica.remote("b")
    op = ray.get(b.insert.remote(0, "y"))
    ray.get(a.set_online.remote(False))

    ray.get(a.apply.remote([op]))
    assert ray.get(a.text.remote()) == ""
    assert ray.get(a.vector.remote()) == {}  # no la registró: se la reclamará luego


def test_reconnect_merges_edits_made_on_both_sides(ray_cluster):
    registry, r = start_cluster(["a", "b", "c"])
    base = [ray.get(r["a"].insert.remote(i, c)) for i, c in enumerate("hi")]
    ray.get([r["b"].apply.remote(base), r["c"].apply.remote(base)])

    # a se desconecta y escribe; mientras, b y c editan y se sincronizan entre ellas.
    ray.get(r["a"].set_online.remote(False))
    ray.get(r["a"].insert.remote(2, "A"))  # hiA
    ray.get(r["b"].insert.remote(0, "B"))  # Bhi
    ray.get(r["c"].delete.remote(0))  # i
    sync_pair(r["b"], r["c"])
    assert texts(r) == ["hiA", "Bi", "Bi"]  # divergen mientras a está offline

    received = reconnect(registry, "a")
    assert received == 2  # la B de b y el borrado de c
    assert texts(r) == ["BiA"] * 3  # ninguna edición se pierde
    vectors = ray.get([x.vector.remote() for x in r.values()])
    assert vectors[0] == vectors[1] == vectors[2]


def test_reconnect_with_nothing_to_catch_up_receives_nothing(ray_cluster):
    registry, r = start_cluster(["a", "b"])
    ray.get(r["a"].set_online.remote(False))
    assert reconnect(registry, "a") == 0
    assert ray.get(r["a"].is_online.remote()) is True


def test_a_replica_that_starts_again_does_not_reuse_operation_numbers(ray_cluster):
    """Regresión del hallazgo de F1: un nuevo arranque con el mismo nombre es otro autor."""
    a, b_before = Replica.remote("a"), Replica.remote("b")
    ray.get(b_before.insert.remote(0, "B"))  # seq 1 del primer arranque de b
    sync_pair(a, b_before)

    b_after = Replica.remote("b")  # mismo nombre, otro arranque: llega vacía
    assert ray.get(b_after.state.remote())["id"] != ray.get(b_before.state.remote())["id"]
    sync_pair(a, b_after)  # recupera la B de las demás
    ray.get(b_after.insert.remote(0, "Q"))  # antes recibía seq 1 y se perdía
    sync_pair(a, b_after)

    text_a, text_b = ray.get([a.text.remote(), b_after.text.remote()])
    assert text_a == text_b
    assert sorted(text_a) == ["B", "Q"]
