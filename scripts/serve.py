"""Levanta las réplicas y la API HTTP en el puerto 8000.

Uso, desde la raíz del repositorio:  python scripts/serve.py [--port 8000] [--replicas nodo1 nodo2 nodo3] [--local] [--ip IP]
Se detiene con Ctrl+C. Los logs de cada arranque quedan en out/logs/serve/<fecha_hora>/.

Por defecto queda abierto a la red local: imprime la dirección para otros
dispositivos y un QR para el móvil. La API no tiene autenticación, así que con
--local solo se puede abrir desde esta máquina.
"""
import argparse
import io
import time
import os
import socket
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)
os.environ["PYTHONPATH"] = ROOT  # los workers de Ray también deben encontrar `concur`

import qrcode  # noqa: E402
import ray  # noqa: E402

from concur.http_api import make_server  # noqa: E402
from concur.service import Service  # noqa: E402


def lan_ip():
    """IP de esta máquina en la red local, o None. Se calcula en cada arranque.

    Se usa la interfaz de la ruta `default`, la que sale por el router: es la red
    que comparten los demás dispositivos. No basta con preguntar por dónde sale el
    tráfico, porque una VPN suele capturarlo con rutas más específicas
    (0.0.0.0/1 y 128.0.0.0/1) y daría la IP de la VPN, a la que el móvil no llega.
    """
    try:
        route = subprocess.run(["ip", "-4", "route", "show", "default"],
                               capture_output=True, text=True, check=True).stdout.split()
        dev = route[route.index("dev") + 1]
        addr = subprocess.run(["ip", "-4", "-o", "addr", "show", "dev", dev],
                              capture_output=True, text=True, check=True).stdout.split()
        return addr[addr.index("inet") + 1].split("/")[0]
    except (OSError, subprocess.CalledProcessError, ValueError, IndexError):
        pass
    # Sin `ip` (iproute2): la interfaz por la que saldría el tráfico. Conectar un
    # socket UDP no envía nada, solo hace que el sistema elija esa interfaz.
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    try:
        s.connect(("192.0.2.1", 80))  # dirección reservada para ejemplos; no se contacta
        return s.getsockname()[0]
    except OSError:
        return None
    finally:
        s.close()


def qr_text(url):
    qr = qrcode.QRCode(border=1)
    qr.add_data(url)
    qr.make(fit=True)
    out = io.StringIO()
    qr.print_ascii(out=out, invert=True)
    return out.getvalue()


def row(label, value):
    return f"  {label + ':':<34} {value}"


def banner(names, port, local, client_url=None, log_dir=None):
    lines = [
        f"Concur: réplicas {', '.join(names)}",
        "",
        # 127.0.0.1 y no localhost: en Windows con WSL, localhost prueba antes IPv6 y
        # tarda unos 200 ms en cada conexión nueva.
        row("Panel de servidores", f"http://127.0.0.1:{port}"),
        row("Historia (logs de todos)", f"http://127.0.0.1:{port}/history"),
    ]
    if log_dir:
        lines.append(row("Logs de esta sesión", os.path.relpath(log_dir, ROOT) + "/"))
    if local:
        lines.append("  Solo esta máquina (--local).")
    else:
        if client_url:
            lines += [row("Cliente para otros dispositivos", client_url), "", qr_text(client_url)]
        else:
            lines.append(f"  No se encontró la IP de la red; usa --ip <IP> o entra en http://<IP>:{port}/client")
        lines.append("  Sin autenticación: cualquiera en esta red puede leer y editar. --local lo cierra.")
    lines.append("  Ctrl+C para parar.")
    return "\n".join(lines)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, default=8000)
    parser.add_argument("--replicas", nargs="+", default=["nodo1", "nodo2", "nodo3"])
    parser.add_argument("--sync-interval", type=float, default=1.0)
    parser.add_argument("--local", action="store_true", help="solo esta máquina, sin abrir a la red")
    parser.add_argument("--ip", help="IP que se anuncia a los clientes, si la detectada no es la buena")
    args = parser.parse_args()

    ray.init(num_cpus=4, logging_level="ERROR")
    # Una carpeta por arranque: así la historia de una sesión no se mezcla con la anterior.
    log_dir = os.path.join(ROOT, "out", "logs", "serve", time.strftime("%Y-%m-%d_%H%M%S"))
    service = Service(args.replicas, log_dir, args.sync_interval)
    # La dirección para otros dispositivos se calcula al arrancar, en esta máquina y esta red.
    ip = None if args.local else (args.ip or lan_ip())
    client_url = f"http://{ip}:{args.port}/client" if ip else None
    server = make_server(service, args.port, "127.0.0.1" if args.local else "0.0.0.0", client_url)
    print(banner(args.replicas, args.port, args.local, client_url, log_dir), flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()
        service.close()
        ray.shutdown()


if __name__ == "__main__":
    main()
