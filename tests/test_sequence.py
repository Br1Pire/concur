import pytest

from concur.sequence import Sequence


def test_empty_sequence_has_empty_text():
    assert Sequence("a").text() == ""


def test_append_characters():
    s = Sequence("a")
    for i, c in enumerate("hola"):
        s.insert(i, c)
    assert s.text() == "hola"


def test_insert_at_front_and_in_the_middle():
    s = Sequence("a")
    s.insert(0, "a")
    s.insert(1, "c")
    s.insert(1, "b")
    s.insert(0, "_")
    assert s.text() == "_abc"


def test_ids_are_unique_and_increasing():
    s = Sequence("a")
    ops = [s.insert(0, c) for c in "abc"]
    ids = [op.id for op in ops]
    assert ids == sorted(ids)
    assert len(set(ids)) == 3
    assert all(op.id.replica == "a" for op in ops)


def test_operation_points_to_left_neighbour_by_id():
    s = Sequence("a")
    first = s.insert(0, "a")
    second = s.insert(1, "b")
    middle = s.insert(1, "x")  # entre "a" y "b"
    assert first.after is None
    assert second.after == first.id
    assert middle.after == first.id  # no dice "posición 1", dice "después de a"


def test_concurrent_inserts_at_same_index_have_distinct_ids():
    # Dos réplicas parten vacías y escriben en la posición 0 sin verse.
    a, b = Sequence("a"), Sequence("b")
    op_a = a.insert(0, "x")
    op_b = b.insert(0, "y")
    assert op_a.after == op_b.after is None
    assert op_a.id != op_b.id  # esa diferencia permitirá desempatar (día 3)


def test_invalid_arguments():
    s = Sequence("a")
    with pytest.raises(IndexError):
        s.insert(1, "x")
    with pytest.raises(IndexError):
        s.insert(-1, "x")
    with pytest.raises(ValueError):
        s.insert(0, "xy")


def test_delete_hides_character():
    s = Sequence("a")
    for i, c in enumerate("abc"):
        s.insert(i, c)
    s.delete(1)
    assert s.text() == "ac"


def test_delete_returns_op_with_target_id():
    s = Sequence("a")
    ins = s.insert(0, "x")
    dele = s.delete(0)
    assert dele.target == ins.id
    assert dele.id != ins.id
    assert s.text() == ""


def test_insert_after_delete_uses_visible_positions():
    s = Sequence("a")
    for i, c in enumerate("abc"):
        s.insert(i, c)
    s.delete(1)
    s.insert(1, "X")
    assert s.text() == "aXc"


def test_delete_out_of_range():
    s = Sequence("a")
    s.insert(0, "a")
    with pytest.raises(IndexError):
        s.delete(1)


def test_remote_insert_and_delete_are_applied():
    a, b = Sequence("a"), Sequence("b")
    ops = [a.insert(0, "h"), a.insert(1, "i"), a.delete(0)]
    for op in ops:
        b.apply(op)
    assert b.text() == a.text() == "i"


def test_concurrent_inserts_at_same_place_converge():
    a, b = Sequence("a"), Sequence("b")
    op_a = a.insert(0, "x")  # id (1, a)
    op_b = b.insert(0, "y")  # id (1, b), mayor: queda primero
    a.apply(op_b)
    b.apply(op_a)
    assert a.text() == b.text() == "yx"


def test_clock_catches_up_with_remote_ops():
    a, b = Sequence("a"), Sequence("b")
    for i in range(5):
        a_op = a.insert(i, "x")
        b.apply(a_op)
    mine = b.insert(5, "y")
    assert mine.id.counter == 6


def test_insert_after_a_character_deleted_by_another_replica():
    a, b = Sequence("a"), Sequence("b")
    base = a.insert(0, "k")
    b.apply(base)
    op_a = a.insert(1, "Z")  # a escribe tras "k"
    op_b = b.delete(0)  # b borra "k" a la vez
    a.apply(op_b)
    b.apply(op_a)
    assert a.text() == b.text() == "Z"  # la Z no se pierde


def test_applying_an_operation_twice_changes_nothing():
    a, b = Sequence("a"), Sequence("b")
    ins = a.insert(0, "x")
    dele = a.delete(0)
    for op in (ins, ins, dele, dele, ins):
        b.apply(op)
    assert b.text() == ""
    assert b.pending == []


def test_operation_waits_for_its_cause():
    a, b = Sequence("a"), Sequence("b")
    first = a.insert(0, "a")
    second = a.insert(1, "b")  # depende de first
    b.apply(second)
    assert b.text() == ""
    assert b.pending == [second]
    b.apply(first)
    assert b.text() == "ab"
    assert b.pending == []


def test_delete_arriving_before_its_insert_waits():
    a, b = Sequence("a"), Sequence("b")
    ins = a.insert(0, "x")
    dele = a.delete(0)
    b.apply(dele)
    assert b.pending == [dele]
    b.apply(ins)
    assert b.text() == ""
    assert b.pending == []


def test_waiting_operation_is_not_queued_twice():
    a, b = Sequence("a"), Sequence("b")
    a.insert(0, "a")
    second = a.insert(1, "b")
    b.apply(second)
    b.apply(second)
    assert len(b.pending) == 1


def test_chain_of_waiting_operations_unblocks_in_cascade():
    a, b = Sequence("a"), Sequence("b")
    ops = [a.insert(i, c) for i, c in enumerate("abcd")]
    for op in reversed(ops):
        b.apply(op)
    assert b.text() == "abcd"
    assert b.pending == []


def test_apply_reports_what_happened():
    a, b = Sequence("a"), Sequence("b")
    first = a.insert(0, "a")
    second = a.insert(1, "b")
    assert b.apply(second) == "pending"
    assert b.apply(first) == "applied"
    assert b.apply(first) == "duplicate"
