"""API HTTP del editor. Solo traduce peticiones a llamadas de `Service`.

    GET  /                              el panel con todas las réplicas (web/index.html)
    GET  /client?replica=<nombre>       editor de un solo cliente (web/client.html)
    GET  /replicas                      estado de todas las réplicas
    POST /replicas                      crea una réplica más (nodoN), que se pone al día sola
    POST /replicas/<nombre>/kill        mata su proceso de golpe (como kill -9)
    POST /replicas/<nombre>/restart     la vuelve a arrancar, vacía y con identidad nueva
    GET  /replicas/<nombre>             estado de una
    POST /replicas/<nombre>/insert      {"index": 0, "char": "x", "user": "Ana"}   (user es opcional)
    POST /replicas/<nombre>/delete      {"index": 0, "user": "Ana"}
    POST /replicas/<nombre>/offline     desconecta (sigue editando en local)
    POST /replicas/<nombre>/online      reconecta y la pone al día
    POST /sync                          fuerza una ronda de sincronización
    POST /assign                        asigna una réplica a un cliente nuevo, por turnos
    POST /replicas/<nombre>/heartbeat   {"client": "k3x9", "user": "Ana"}: el cliente sigue ahí;
                                        responde la réplica que debe usar
    POST /clients/<id>/move             {"replica": "nodo3"}: el cliente pasará a esa réplica
    GET  /logs?replica=&user=&limit=    registros (JSON); sin replica, todos mezclados por tiempo
    GET  /history                       página que muestra esos registros (web/history.html)
    GET  /connect                       dirección para conectar otros dispositivos y su QR (SVG)
"""

import json
import os
import sys
from functools import lru_cache
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs

import qrcode
import qrcode.image.svg

from concur.service import NotFound, Service, Unavailable

WEB = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "web")
PAGES = {"": "index.html", "client": "client.html", "history": "history.html"}  # ruta -> archivo de web/


def field(body: dict, key: str):
    if key not in body:
        raise ValueError(f"falta el campo '{key}'")
    return body[key]


MAX_USER = 40
MAX_CLIENT_ID = 64


def user_label(body: dict):
    """Nombre opcional de quien edita: solo aparece en el log de la réplica."""
    user = body.get("user")
    if user is None:
        return None
    if not isinstance(user, str) or len(user) > MAX_USER:
        raise ValueError(f"'user' debe ser texto de hasta {MAX_USER} caracteres")
    return user.strip() or None


@lru_cache
def connect_info(url: str | None) -> dict:
    """Dirección por la que otros dispositivos abren el cliente, y su QR como SVG.

    Sin dirección (servidor arrancado con --local), no hay nada que anunciar.
    """
    if not url:
        return {"url": None, "qr": None}
    image = qrcode.make(url, image_factory=qrcode.image.svg.SvgPathImage, border=2)
    return {"url": url, "qr": image.to_string(encoding="unicode")}


def dispatch(service: Service, method: str, parts: list[str], body: dict, query: dict | None = None,
             client_url: str | None = None):
    """Devuelve (código HTTP, datos). Lanza NotFound o ValueError."""
    query = query or {}
    if parts == ["connect"] and method == "GET":
        return 200, connect_info(client_url)
    if parts == ["logs"] and method == "GET":
        limit = min(max(int(query.get("limit", 500)), 1), 5000)
        return 200, service.logs(query.get("replica"), query.get("user"), limit)
    if parts == ["replicas"] and method == "GET":
        return 200, [service.state(n) for n in service.names()]
    if parts == ["replicas"] and method == "POST":
        return 200, service.state(service.add_replica())
    if parts == ["assign"] and method == "POST":
        return 200, {"replica": service.assign()}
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
                return 200, service.insert(name, int(field(body, "index")), char, user_label(body))
            if action == "delete":
                return 200, service.delete(name, int(field(body, "index")), user_label(body))
            if action == "offline":
                return 200, service.go_offline(name)
            if action == "online":
                return 200, service.go_online(name)
            if action == "kill":
                service.kill(name)
                return 200, service.state(name)
            if action == "restart":
                return 200, service.restart(name)
            if action == "heartbeat":
                client = field(body, "client")
                if not isinstance(client, str) or not 0 < len(client) <= MAX_CLIENT_ID:
                    raise ValueError(f"'client' debe ser texto de 1 a {MAX_CLIENT_ID} caracteres")
                return 200, {"replica": service.heartbeat(name, client, user_label(body))}
    if len(parts) == 3 and parts[0] == "clients" and parts[2] == "move" and method == "POST":
        target = field(body, "replica")
        if not isinstance(target, str):
            raise ValueError("'replica' debe ser texto")
        service.move_client(parts[1], target)
        return 200, {"ok": True}
    raise NotFound(method + " /" + "/".join(parts))


def make_handler(service: Service, client_url: str | None = None):
    class Handler(BaseHTTPRequestHandler):
        # HTTP/1.1 deja la conexión abierta entre peticiones: el navegador no paga una
        # conexión nueva por cada letra. Toda respuesta lleva Content-Length, que es lo
        # que permite saber dónde acaba. Una conexión sin uso se cierra a los 60 s.
        protocol_version = "HTTP/1.1"
        timeout = 60

        def do_GET(self):
            self._handle("GET")

        def do_POST(self):
            self._handle("POST")

        def _handle(self, method):
            path, _, qs = self.path.partition("?")
            parts = [p for p in path.split("/") if p]
            query = {k: v[0] for k, v in parse_qs(qs).items()}
            route = "/".join(parts)
            if method == "GET" and route in PAGES:
                with open(os.path.join(WEB, PAGES[route]), "rb") as f:
                    self._send(200, f.read(), "text/html; charset=utf-8")
                return
            try:
                body = {}
                length = int(self.headers.get("Content-Length") or 0)
                if length:
                    body = json.loads(self.rfile.read(length))
                    if not isinstance(body, dict):
                        raise ValueError("el cuerpo debe ser un objeto JSON")
                status, data = dispatch(service, method, parts, body, query, client_url)
            except NotFound as e:
                status, data = 404, {"error": f"no existe: {e}"}
            except Unavailable as e:
                status, data = 503, {"error": f"el servidor {e} no responde"}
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


class Server(ThreadingHTTPServer):
    def handle_error(self, request, client_address):
        # Un cliente que cierra la conexión de golpe (móvil bloqueado, pestaña cerrada)
        # no es un error del servidor: no se imprime su traceback. El resto sí.
        if isinstance(sys.exception(), (ConnectionResetError, BrokenPipeError)):
            return
        super().handle_error(request, client_address)


def make_server(service: Service, port: int = 8000, host: str = "127.0.0.1",
                client_url: str | None = None) -> ThreadingHTTPServer:
    # Por defecto solo local: la API no tiene autenticación. Abrirla a la red
    # (host="0.0.0.0") es una decisión explícita de quien la arranca. `client_url`
    # es la dirección que se anuncia a otros dispositivos (panel y QR).
    return Server((host, port), make_handler(service, client_url))
