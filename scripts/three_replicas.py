"""Tres réplicas en procesos distintos editan a la vez y convergen.

Uso, desde la raíz del repositorio:  python scripts/three_replicas.py
Deja un registro por réplica en out/logs/.
"""
import os
import shutil
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)
# Los workers de Ray son otros procesos: también tienen que encontrar `concur`.
os.environ["PYTHONPATH"] = ROOT

import ray  # noqa: E402

from concur.replica import Replica  # noqa: E402

LOG_DIR = os.path.join(ROOT, "out", "logs")
NAMES = ["a", "b", "c"]


def main():
    shutil.rmtree(LOG_DIR, ignore_errors=True)
    ray.init(num_cpus=4, logging_level="ERROR")
    r = {n: Replica.remote(n, os.path.join(LOG_DIR, f"{n}.jsonl")) for n in NAMES}

    # Punto de partida común: "hi" escrito en a y copiado a b y c.
    base = [ray.get(r["a"].insert.remote(0, "h")), ray.get(r["a"].insert.remote(1, "i"))]
    for n in ("b", "c"):
        ray.get(r[n].apply.remote(base))

    # Ediciones concurrentes: nadie ve las de los demás todavía.
    ops = {
        "a": ray.get(r["a"].insert.remote(1, "X")),
        "b": ray.get(r["b"].insert.remote(1, "Y")),
        "c": ray.get(r["c"].delete.remote(1)),
    }
    print("antes de sincronizar:")
    for n in NAMES:
        print(f"  {n}: {ray.get(r[n].text.remote())!r}")

    # Cada réplica recibe las operaciones de las otras en un orden distinto.
    for i, n in enumerate(NAMES):
        others = [NAMES[(i + 1) % 3], NAMES[(i + 2) % 3]]
        ray.get(r[n].apply.remote([ops[m] for m in others]))

    texts = ray.get([r[n].text.remote() for n in NAMES])
    pids = ray.get([r[n].pid.remote() for n in NAMES])
    print("después de intercambiar operaciones:")
    for n, text, pid in zip(NAMES, texts, pids):
        print(f"  {n}: {text!r}  (pid {pid})")
    print(f"driver pid {os.getpid()}")

    ray.shutdown()
    if len(set(texts)) != 1:
        print("NO convergen")
        sys.exit(1)
    print(f"convergen: {texts[0]!r}")


if __name__ == "__main__":
    main()
