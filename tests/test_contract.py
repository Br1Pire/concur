"""Tests de contrato: comprueban las garantías de docs/CONTRATO.md usando solo la API.

No miran dentro de la implementación. G6 (dependencia directa) no se puede
forzar desde la API, así que se prueba en tests/test_sequence.py.
"""


def text(api, name):
    return api("GET", f"/replicas/{name}")[1]["text"]


def test_g1_an_edit_is_visible_in_its_own_replica_immediately(api):
    status, state = api("POST", "/replicas/a/insert", {"index": 0, "char": "x"})
    assert status == 200 and state["text"] == "x"  # en la propia respuesta
    assert text(api, "a") == "x"  # y en la siguiente lectura, sin sincronizar
    assert text(api, "b") == ""  # las demás todavía no la ven


def test_g2_a_disconnected_replica_accepts_and_keeps_edits(api):
    api("POST", "/replicas/a/offline")
    for i, ch in enumerate("hola"):
        status, _ = api("POST", "/replicas/a/insert", {"index": i, "char": ch})
        assert status == 200
    api("POST", "/replicas/a/delete", {"index": 0})
    assert text(api, "a") == "ola"
    assert api("GET", "/replicas/a")[1]["online"] is False


def test_g3_and_g4_concurrent_edits_converge_without_losing_anything(api):
    for i, ch in enumerate("AB"):
        api("POST", "/replicas/a/insert", {"index": i, "char": ch})
    for i, ch in enumerate("xy"):
        api("POST", "/replicas/b/insert", {"index": i, "char": ch})  # concurrentes con las de a
    api("POST", "/sync")

    ta, tb = text(api, "a"), text(api, "b")
    assert ta == tb  # G3
    assert sorted(ta) == sorted("ABxy")  # G4: nada perdido ni repetido
    assert ta.index("A") < ta.index("B") and ta.index("x") < ta.index("y")  # G4: orden propio


def test_g4_a_deleted_character_does_not_come_back(api):
    api("POST", "/replicas/a/insert", {"index": 0, "char": "x"})
    api("POST", "/sync")
    api("POST", "/replicas/b/delete", {"index": 0})
    api("POST", "/sync")
    api("POST", "/sync")
    assert text(api, "a") == text(api, "b") == ""


def test_g5_repeating_the_synchronization_changes_nothing(api):
    api("POST", "/replicas/a/insert", {"index": 0, "char": "x"})
    api("POST", "/replicas/b/insert", {"index": 0, "char": "y"})
    api("POST", "/sync")
    before = api("GET", "/replicas")[1]
    for _ in range(3):
        api("POST", "/sync")
    assert api("GET", "/replicas")[1] == before


def test_g7_reconnecting_reconciles_both_directions(api):
    api("POST", "/replicas/a/offline")
    api("POST", "/replicas/a/insert", {"index": 0, "char": "x"})  # hecho desconectada
    api("POST", "/replicas/b/insert", {"index": 0, "char": "y"})  # perdido por a
    api("POST", "/sync")
    assert text(api, "a") == "x" and text(api, "b") == "y"

    status, state = api("POST", "/replicas/a/online")
    assert status == 200 and state["received"] == 1
    assert text(api, "a") == text(api, "b")
    assert sorted(text(api, "a")) == ["x", "y"]


def test_a_request_with_an_error_does_not_change_the_state(api):
    api("POST", "/replicas/a/insert", {"index": 0, "char": "x"})
    before = api("GET", "/replicas/a")[1]
    assert api("POST", "/replicas/a/insert", {"index": 9, "char": "y"})[0] == 400
    assert api("POST", "/replicas/a/insert", {"index": 0, "char": "yy"})[0] == 400
    assert api("POST", "/replicas/a/delete", {"index": 5})[0] == 400
    assert api("GET", "/replicas/a")[1] == before


def test_error_messages_do_not_expose_the_implementation(api):
    status, body = api("POST", "/replicas/a/insert", {"index": 9, "char": "x"})
    assert status == 400
    assert body["error"] == "posición fuera de rango: 9"  # el mensaje de uso, sin envoltorios
    assert "ray" not in body["error"].lower() and "pid" not in body["error"].lower()
