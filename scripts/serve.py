"""Levanta las réplicas y la API HTTP en http://127.0.0.1:8000

Uso, desde la raíz del repositorio:  python scripts/serve.py [--port 8000] [--replicas a b c]
Se detiene con Ctrl+C. Los logs de las réplicas quedan en out/logs/serve/.
"""
import argparse
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)
os.environ["PYTHONPATH"] = ROOT  # los workers de Ray también deben encontrar `concur`

import ray  # noqa: E402

from concur.http_api import make_server  # noqa: E402
from concur.service import Service  # noqa: E402


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, default=8000)
    parser.add_argument("--replicas", nargs="+", default=["a", "b", "c"])
    parser.add_argument("--sync-interval", type=float, default=1.0)
    args = parser.parse_args()

    ray.init(num_cpus=4, logging_level="ERROR")
    service = Service(args.replicas, os.path.join(ROOT, "out", "logs", "serve"), args.sync_interval)
    server = make_server(service, args.port)
    print(f"réplicas {args.replicas} en http://127.0.0.1:{args.port}  (Ctrl+C para parar)", flush=True)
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
