"""Convergencia: el resultado no depende del orden ni de las repeticiones."""

import itertools
import random

from concur.sequence import Sequence


def build_scenario():
    """Tres réplicas parten de "hi" y editan a la vez, sin verse."""
    a, b, c = Sequence("a"), Sequence("b"), Sequence("c")
    base = [a.insert(0, "h"), a.insert(1, "i")]
    for op in base:
        b.apply(op)
        c.apply(op)

    concurrent = [
        a.insert(1, "X"),  # a: hXi
        b.insert(1, "Y"),  # b: hYi, mismo sitio que X
        c.delete(1),  # c: borra la "i"
        b.insert(2, "!"),  # b: hY!i, depende de Y
        a.insert(3, "Z"),  # a: hXiZ, cuelga de la "i" que c borra
    ]
    return (a, b, c), base + concurrent


def text_after(ops):
    s = Sequence("fresh")
    for op in ops:
        s.apply(op)
    assert s.pending == []
    return s.text()


def test_replicas_converge_after_exchanging_operations():
    replicas, ops = build_scenario()
    for r in replicas:
        for op in ops:
            r.apply(op)
    texts = {r.text() for r in replicas}
    assert len(texts) == 1


def test_every_delivery_order_gives_the_same_text():
    replicas, ops = build_scenario()
    for r in replicas:
        for op in ops:
            r.apply(op)
    expected = replicas[0].text()

    # 7 operaciones: 5040 órdenes posibles, se prueban todos.
    for order in itertools.permutations(ops):
        assert text_after(order) == expected


def test_duplicated_operations_do_not_change_the_result():
    replicas, ops = build_scenario()
    expected = text_after(ops)

    rng = random.Random(1)
    for _ in range(500):
        noisy = ops + rng.choices(ops, k=10)  # 10 repeticiones al azar
        rng.shuffle(noisy)
        assert text_after(noisy) == expected
