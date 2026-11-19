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
