import json
import os
import threading
import urllib.error
import urllib.request

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


@pytest.fixture(scope="session")
def ray_cluster():
    """Arranca Ray una vez; solo lo usan los tests que lo piden."""
    import ray

    # Los workers son otros procesos: también tienen que encontrar `concur`.
    os.environ["PYTHONPATH"] = ROOT
    ray.init(num_cpus=2, logging_level="ERROR")
    yield
    ray.shutdown()


def call(base, method, path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(base + path, data=data, method=method)
    try:
        with urllib.request.urlopen(req) as resp:
            return resp.status, json.load(resp)
    except urllib.error.HTTPError as e:
        return e.code, json.load(e)


@pytest.fixture
def api(ray_cluster):
    """Servidor HTTP con dos réplicas (a y b) vacías. Devuelve request(método, ruta, cuerpo)."""
    from concur.http_api import make_server
    from concur.service import Service

    service = Service(["a", "b"])  # sin sincronización de fondo: los tests la piden
    server = make_server(service, port=0)  # puerto libre
    threading.Thread(target=server.serve_forever, daemon=True).start()
    base = f"http://127.0.0.1:{server.server_address[1]}"

    def request(method, path, body=None):
        return call(base, method, path, body)

    request.base = base
    yield request
    server.shutdown()
    server.server_close()
    service.close()
