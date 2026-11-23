"""Tres réplicas que se sincronizan solas cada medio segundo.

Uso, desde la raíz del repositorio:  python scripts/periodic_sync.py
Escribe en `a` y en `c` a la vez y muestra cómo se va extendiendo el texto.
"""
import os
import sys
import threading
import time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)
os.environ["PYTHONPATH"] = ROOT  # los workers de Ray también deben encontrar `concur`

import ray  # noqa: E402

from concur.registry import Registry  # noqa: E402
from concur.replica import Replica  # noqa: E402
from concur.sync import sync_periodically  # noqa: E402

LOG_DIR = os.path.join(ROOT, "out", "logs")
NAMES = ["a", "b", "c"]


def main():
    ray.init(num_cpus=4, logging_level="ERROR")
    registry = Registry.remote()
    r = {n: Replica.remote(n, os.path.join(LOG_DIR, f"periodic_{n}.jsonl")) for n in NAMES}
    ray.get([registry.register.remote(n, r[n]) for n in NAMES])

    stop = threading.Event()
    thread = threading.Thread(target=sync_periodically, args=(registry, 0.5, stop))
    thread.start()

    for i, ch in enumerate("hola"):
        ray.get(r["a"].insert.remote(i, ch))
    for i, ch in enumerate("ok"):
        ray.get(r["c"].insert.remote(i, ch))

    start = time.time()
    while time.time() - start < 15:
        texts = ray.get([r[n].text.remote() for n in NAMES])
        print(f"{time.time() - start:4.1f} s  " + "  ".join(f"{n}={t!r}" for n, t in zip(NAMES, texts)))
        if len(set(texts)) == 1:
            break
        time.sleep(0.5)

    stop.set()
    thread.join()
    ray.shutdown()
    print("convergen" if len(set(texts)) == 1 else "NO convergen en 15 s")


if __name__ == "__main__":
    main()
