"""API HTTP del editor. Solo traduce peticiones a llamadas de `Service`.

    GET  /                              la página web (web/index.html)
    GET  /replicas                      estado de todas las réplicas
    GET  /replicas/<nombre>             estado de una
    POST /replicas/<nombre>/insert      {"index": 0, "char": "x"}
    POST /replicas/<nombre>/delete      {"index": 0}
    POST /replicas/<nombre>/offline     desconecta (sigue editando en local)
    POST /replicas/<nombre>/online      reconecta y la pone al día
    POST /sync                          fuerza una ronda de sincronización
"""

import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from concur.service import NotFound, Service

PAGE = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "web", "index.html")


def field(body: dict, key: str):
    if key not in body:
        raise ValueError(f"falta el campo '{key}'")
    return body[key]


def dispatch(service: Service, method: str, parts: list[str], body: dict):
    """Devuelve (código HTTP, datos). Lanza NotFound o ValueError."""
    if parts == ["replicas"] and method == "GET":
        return 200, [service.state(n) for n in service.names()]
    if parts == ["sync"] and method == "POST":
        service.sync_now()
        return 200, {"ok": True}
    if len(parts) >= 2 and parts[0] == "replicas":
        name = parts[1]
        if len(parts) == 2 and method == "GET":
            return 200, service.state(name)
        if len(parts) == 3 and method == "POST":
            action = parts[2]
            if action == "insert":
                char = field(body, "char")
                if not isinstance(char, str):
                    raise ValueError("'char' debe ser texto")
                return 200, service.insert(name, int(field(body, "index")), char)
            if action == "delete":
                return 200, service.delete(name, int(field(body, "index")))
            if action == "offline":
                return 200, service.go_offline(name)
            if action == "online":
                return 200, service.go_online(name)
    raise NotFound(method + " /" + "/".join(parts))


def make_handler(service: Service):
    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            self._handle("GET")

        def do_POST(self):
            self._handle("POST")

        def _handle(self, method):
            parts = [p for p in self.path.split("?")[0].split("/") if p]
            if method == "GET" and not parts:
                with open(PAGE, "rb") as f:
                    self._send(200, f.read(), "text/html; charset=utf-8")
                return
            try:
                body = {}
                length = int(self.headers.get("Content-Length") or 0)
                if length:
                    body = json.loads(self.rfile.read(length))
                    if not isinstance(body, dict):
                        raise ValueError("el cuerpo debe ser un objeto JSON")
                status, data = dispatch(service, method, parts, body)
            except NotFound as e:
                status, data = 404, {"error": f"no existe: {e}"}
            except (ValueError, TypeError, IndexError) as e:
                status, data = 400, {"error": str(e)}
            payload = json.dumps(data, ensure_ascii=False).encode("utf-8")
            self._send(status, payload, "application/json; charset=utf-8")

        def _send(self, status, payload: bytes, content_type: str):
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)

        def log_message(self, *args):  # sin ruido en la consola
            pass

    return Handler


def make_server(service: Service, port: int = 8000) -> ThreadingHTTPServer:
    # Solo local: es una demo sin autenticación.
    return ThreadingHTTPServer(("127.0.0.1", port), make_handler(service))
