"""La API HTTP completa, con réplicas reales detrás."""

import urllib.request


def test_lists_replicas_empty_and_online(api):
    status, replicas = api("GET", "/replicas")
    assert status == 200
    assert [(r["name"], r["text"], r["online"]) for r in replicas] == [("a", "", True), ("b", "", True)]


def test_insert_and_delete_change_the_text(api):
    api("POST", "/replicas/a/insert", {"index": 0, "char": "h"})
    api("POST", "/replicas/a/insert", {"index": 1, "char": "i"})
    status, state = api("POST", "/replicas/a/delete", {"index": 0})
    assert status == 200 and state["text"] == "i"
    assert api("GET", "/replicas/a")[1]["text"] == "i"
    assert api("GET", "/replicas/b")[1]["text"] == ""  # cada réplica, su copia


def test_sync_makes_replicas_equal(api):
    api("POST", "/replicas/a/insert", {"index": 0, "char": "x"})
    api("POST", "/replicas/b/insert", {"index": 0, "char": "y"})
    api("POST", "/sync")
    texts = {api("GET", f"/replicas/{n}")[1]["text"] for n in "ab"}
    assert len(texts) == 1
    assert sorted(texts.pop()) == ["x", "y"]


def test_offline_replica_edits_locally_and_catches_up_on_reconnect(api):
    api("POST", "/replicas/a/offline")
    api("POST", "/replicas/a/insert", {"index": 0, "char": "x"})  # sigue editando
    api("POST", "/replicas/b/insert", {"index": 0, "char": "y"})
    api("POST", "/sync")
    state_a = api("GET", "/replicas/a")[1]
    assert state_a["online"] is False and state_a["text"] == "x"
    assert api("GET", "/replicas/b")[1]["text"] == "y"  # la sincronización no la alcanza

    status, state = api("POST", "/replicas/a/online")
    assert status == 200 and state["online"] is True and state["received"] == 1
    assert state["text"] == api("GET", "/replicas/b")[1]["text"]


def test_assign_hands_out_replicas_in_turn(api):
    turns = [api("POST", "/assign")[1]["replica"] for _ in range(3)]
    assert turns == ["a", "b", "a"]


def test_user_label_is_optional_and_validated(api):
    assert api("POST", "/replicas/a/insert", {"index": 0, "char": "h", "user": "Ana"})[0] == 200
    assert api("POST", "/replicas/a/insert", {"index": 1, "char": "i", "user": 5})[0] == 400
    assert api("POST", "/replicas/a/delete", {"index": 0, "user": "x" * 41})[0] == 400
    assert api("GET", "/replicas/a")[1]["text"] == "h"  # los rechazos no cambiaron nada


def test_user_label_goes_to_the_log_but_not_into_the_operation(ray_cluster, tmp_path):
    import json

    from concur.service import Service

    service = Service(["a"], log_dir=str(tmp_path))
    try:
        service.insert("a", 0, "h", user="Ana")
        service.insert("a", 1, "i")
    finally:
        service.close()
    local = [json.loads(line) for line in open(tmp_path / "a.jsonl", encoding="utf-8")
             if '"local"' in line]
    assert [r.get("user") for r in local] == ["Ana", None]
    assert local[0]["op"].endswith("@" + local[0]["id"])  # el id sigue siendo de la réplica


def test_heartbeat_lists_each_client_on_its_own_replica(api):
    assert api("POST", "/replicas/a/heartbeat", {"client": "k1", "user": "Ana"}) == (200, {"replica": "a"})
    api("POST", "/replicas/a/heartbeat", {"client": "k2"})
    api("POST", "/replicas/b/heartbeat", {"client": "k3", "user": "Luis"})
    assert api("GET", "/replicas/a")[1]["clients"] == [{"id": "k1", "user": "Ana"}, {"id": "k2", "user": "anónimo"}]
    assert api("GET", "/replicas/b")[1]["clients"] == [{"id": "k3", "user": "Luis"}]
    assert api("POST", "/replicas/zzz/heartbeat", {"client": "k1"})[0] == 404
    assert api("POST", "/replicas/a/heartbeat", {})[0] == 400  # falta client
    assert api("POST", "/replicas/a/heartbeat", {"client": ""})[0] == 400


def test_a_moved_client_is_told_on_its_next_heartbeat(api):
    api("POST", "/replicas/a/heartbeat", {"client": "k1", "user": "Ana"})
    assert api("POST", "/clients/k1/move", {"replica": "b"}) == (200, {"ok": True})
    # Sigue en a hasta su próximo latido, que le dice adónde ir.
    assert api("POST", "/replicas/a/heartbeat", {"client": "k1", "user": "Ana"})[1] == {"replica": "b"}
    assert api("POST", "/replicas/b/heartbeat", {"client": "k1", "user": "Ana"})[1] == {"replica": "b"}
    assert api("GET", "/replicas/a")[1]["clients"] == []
    assert api("GET", "/replicas/b")[1]["clients"] == [{"id": "k1", "user": "Ana"}]
    # Una vez en b, la orden ya está cumplida: volver a latir en b no lo mueve.
    assert api("POST", "/replicas/b/heartbeat", {"client": "k1"})[1] == {"replica": "b"}


def test_moving_needs_a_live_client_and_an_existing_replica(api):
    api("POST", "/replicas/a/heartbeat", {"client": "k1"})
    assert api("POST", "/clients/nadie/move", {"replica": "b"})[0] == 404
    assert api("POST", "/clients/k1/move", {"replica": "zzz"})[0] == 404
    assert api("POST", "/clients/k1/move", {})[0] == 400


def test_a_client_that_stops_sending_heartbeats_disappears(ray_cluster):
    import time

    from concur.service import Service

    service = Service(["a"], client_ttl=0.2)
    try:
        service.heartbeat("a", "k1", "Ana")
        assert service.clients_of("a") == [{"id": "k1", "user": "Ana"}]
        time.sleep(0.3)
        assert service.clients_of("a") == []
    finally:
        service.close()


def test_assign_prefers_servers_in_the_network(api):
    api("POST", "/replicas/a/offline")
    assert {api("POST", "/assign")[1]["replica"] for _ in range(3)} == {"b"}  # a está aislada
    api("POST", "/replicas/b/offline")
    # Sin ninguna en red, se reparte entre las vivas aunque estén aisladas.
    assert {api("POST", "/assign")[1]["replica"] for _ in range(4)} == {"a", "b"}


def test_errors_are_reported_with_the_right_status(api):
    assert api("GET", "/replicas/zzz")[0] == 404
    assert api("GET", "/nada")[0] == 404
    assert api("POST", "/replicas/zzz/insert", {"index": 0, "char": "x"})[0] == 404
    assert api("POST", "/replicas/a/insert", {"index": 5, "char": "x"})[0] == 400  # fuera de rango
    assert api("POST", "/replicas/a/insert", {"index": 0, "char": "xy"})[0] == 400
    assert api("POST", "/replicas/a/insert", {"index": 0})[0] == 400  # falta char
    assert api("POST", "/replicas/a/delete", {"index": 0})[0] == 400  # documento vacío


def test_by_default_the_server_listens_only_on_this_machine(ray_cluster):
    from concur.http_api import make_server
    from concur.service import Service

    service = Service(["a"])
    server = make_server(service, port=0)
    try:
        assert server.server_address[0] == "127.0.0.1"
    finally:
        server.server_close()
        service.close()


def test_serves_the_web_page(api):
    with urllib.request.urlopen(api.base + "/") as resp:
        assert resp.status == 200
        assert resp.headers["Content-Type"].startswith("text/html")
        page = resp.read().decode("utf-8")
    assert "Concur" in page and "/replicas" in page


def test_serves_the_client_page(api):
    with urllib.request.urlopen(api.base + "/client?replica=a") as resp:
        assert resp.status == 200
        assert resp.headers["Content-Type"].startswith("text/html")
        page = resp.read().decode("utf-8")
    assert "Concur" in page and "/replicas/" in page


def test_logs_of_one_replica_and_the_merged_history(api_with_logs):
    api = api_with_logs
    api("POST", "/replicas/a/insert", {"index": 0, "char": "h", "user": "Ana"})
    api("POST", "/sync")
    status, of_a = api("GET", "/logs?replica=a")
    assert status == 200
    assert {r["replica"] for r in of_a} == {"a"}
    assert [r["event"] for r in of_a][:2] == ["start", "local"]
    history = api("GET", "/logs")[1]
    assert {r["replica"] for r in history} == {"a", "b"}
    assert [r["ts"] for r in history] == sorted(r["ts"] for r in history)
    op = next(r["op"] for r in of_a if r["event"] == "local")
    assert any(r["replica"] == "b" and r["event"] == "remote" and r["op"] == op for r in history)


def test_logs_filtered_by_user_follow_each_edit_to_the_other_replicas(api_with_logs):
    api = api_with_logs
    api("POST", "/replicas/a/insert", {"index": 0, "char": "x", "user": "Ana"})
    api("POST", "/replicas/b/insert", {"index": 0, "char": "y", "user": "Luis"})
    api("POST", "/sync")
    of_ana = api("GET", "/logs?user=Ana")[1]
    assert [(r["replica"], r["event"]) for r in of_ana] == [("a", "local"), ("b", "remote")]
    assert api("GET", "/logs?replica=b&user=Ana")[1][0]["event"] == "remote"


def test_logs_errors_and_history_page(api_with_logs):
    api = api_with_logs
    assert api("GET", "/logs?replica=zzz")[0] == 404
    assert api("GET", "/logs?limit=muchos")[0] == 400
    with urllib.request.urlopen(api.base + "/history") as resp:
        assert resp.status == 200 and "/logs" in resp.read().decode("utf-8")


def test_a_new_server_catches_up_through_gossip(api):
    api("POST", "/replicas/a/insert", {"index": 0, "char": "h"})
    status, new = api("POST", "/replicas")
    assert status == 200 and new["name"] == "nodo3" and new["text"] == ""  # a y b ya existen
    assert [r["name"] for r in api("GET", "/replicas")[1]] == ["a", "b", "nodo3"]
    # El vecino de cada ronda es al azar: en una ronda nodo3 no habla con a con
    # probabilidad 1/4, así que tras 10 rondas fallaría una vez entre un millón.
    for _ in range(10):
        api("POST", "/sync")
    assert api("GET", "/replicas/nodo3")[1]["text"] == "h"


def test_a_killed_server_answers_503_and_the_rest_keep_working(api):
    api("POST", "/replicas/a/kill")
    state = api("GET", "/replicas/a")[1]
    assert state["alive"] is False and state["online"] is False
    assert api("POST", "/replicas/a/insert", {"index": 0, "char": "x"})[0] == 503
    assert api("GET", "/replicas")[0] == 200  # el listado no se cae por una réplica muerta
    assert api("POST", "/replicas/b/insert", {"index": 0, "char": "y"})[0] == 200
    assert {api("POST", "/assign")[1]["replica"] for _ in range(3)} == {"b"}  # no se asigna a la muerta
    assert api("POST", "/sync")[0] == 200


def test_a_restarted_server_comes_back_empty_with_a_new_identity(api):
    api("POST", "/replicas/a/insert", {"index": 0, "char": "h"})
    old_id = api("GET", "/replicas/a")[1]["id"]
    api("POST", "/sync")
    api("POST", "/replicas/a/kill")
    status, state = api("POST", "/replicas/a/restart")
    assert status == 200 and state["alive"] is True
    assert state["text"] == "" and state["id"] != old_id  # F1 con reinicio
    api("POST", "/sync")
    assert api("GET", "/replicas/a")[1]["text"] == "h"  # la recupera de b


def test_connect_is_empty_when_nothing_is_announced(api):
    assert api("GET", "/connect") == (200, {"url": None, "qr": None})


def test_connect_gives_the_address_for_other_devices_and_its_qr(ray_cluster):
    import json
    import threading

    from concur.http_api import make_server
    from concur.service import Service

    service = Service(["a"])
    server = make_server(service, port=0, client_url="http://192.168.1.50:8000/client")
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        with urllib.request.urlopen(f"http://127.0.0.1:{server.server_address[1]}/connect") as resp:
            data = json.load(resp)
    finally:
        server.shutdown()
        server.server_close()
        service.close()
    assert data["url"] == "http://192.168.1.50:8000/client"
    assert data["qr"].startswith("<svg")


def test_the_server_keeps_the_connection_open_between_requests(api):
    import http.client

    host, port = api.base.removeprefix("http://").split(":")
    conn = http.client.HTTPConnection(host, int(port))
    try:
        sockets = []
        for _ in range(3):
            conn.request("GET", "/replicas/a")
            resp = conn.getresponse()
            resp.read()
            assert resp.status == 200 and resp.version == 11
            sockets.append(conn.sock)
        assert sockets[0] is not None and all(s is sockets[0] for s in sockets)  # la misma conexión
    finally:
        conn.close()
