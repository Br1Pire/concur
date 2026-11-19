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


def test_invalid_arguments():
    s = Sequence("a")
    with pytest.raises(IndexError):
        s.insert(1, "x")
    with pytest.raises(IndexError):
        s.insert(-1, "x")
    with pytest.raises(ValueError):
        s.insert(0, "xy")
