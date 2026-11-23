from concur.ops import Insert, OpId


def test_ids_are_ordered_by_counter_then_replica():
    assert OpId(1, "a") < OpId(2, "a")
    assert OpId(1, "a") < OpId(1, "b")
    assert OpId(2, "a") > OpId(1, "z")


def test_ids_with_same_values_are_equal_and_hashable():
    assert OpId(3, "a") == OpId(3, "a")
    assert len({OpId(3, "a"), OpId(3, "a"), OpId(3, "b")}) == 2


def test_insert_keeps_its_fields():
    op = Insert(OpId(1, "a"), None, "x", 1)
    assert op.id == OpId(1, "a")
    assert op.after is None
    assert op.char == "x"
    assert op.seq == 1
