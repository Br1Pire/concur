from concur.oplog import OpLog
from concur.sequence import Sequence


def make_ops(replica, n):
    s = Sequence(replica)
    return [s.insert(i, "x") for i in range(n)]


def test_add_reports_duplicates():
    log = OpLog()
    op = make_ops("a", 1)[0]
    assert log.add(op) is True
    assert log.add(op) is False


def test_vector_counts_operations_without_gaps():
    a1, a2, a3 = make_ops("a", 3)
    log = OpLog()
    log.add(a1)
    log.add(a3)  # falta la 2
    assert log.vector() == {"a": 1}
    log.add(a2)
    assert log.vector() == {"a": 3}


def test_missing_returns_what_the_other_lacks():
    a1, a2, a3 = make_ops("a", 3)
    b1 = make_ops("b", 1)[0]
    log = OpLog()
    for op in (a1, a2, a3, b1):
        log.add(op)
    assert log.missing({"a": 1}) == [a2, a3, b1]
    assert log.missing({"a": 3, "b": 1}) == []
    assert log.missing({}) == [a1, a2, a3, b1]


def test_missing_resends_an_operation_beyond_a_gap():
    a1, a2, a3 = make_ops("a", 3)
    mine = OpLog()
    for op in (a1, a2, a3):
        mine.add(op)
    other = OpLog()
    other.add(a3)  # el otro tiene la 3 pero no la 1 ni la 2
    assert mine.missing(other.vector()) == [a1, a2, a3]


def test_two_replicas_converge_by_exchanging_vectors():
    sa, sb = Sequence("a"), Sequence("b")
    la, lb = OpLog(), OpLog()

    # Cada una edita sin ver a la otra.
    for op in (sa.insert(0, "h"), sa.insert(1, "i")):
        la.add(op)
    for op in (sb.insert(0, "y"), sb.insert(1, "o")):
        lb.add(op)

    def sync(src_log, dst_log, dst_seq):
        sent = src_log.missing(dst_log.vector())
        for op in sent:
            dst_log.add(op)
            dst_seq.apply(op)
        return len(sent)

    assert sync(la, lb, sb) == 2
    assert sync(lb, la, sa) == 2  # solo las de b: las de a ya las tiene a
    assert sa.text() == sb.text()
    assert la.vector() == lb.vector() == {"a": 2, "b": 2}

    # Una segunda ronda no tiene nada que enviar.
    assert sync(la, lb, sb) == 0
    assert sync(lb, la, sa) == 0
