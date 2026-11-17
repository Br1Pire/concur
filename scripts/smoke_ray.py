"""Prueba de humo de Ray Core: tasks y actores corriendo en procesos distintos.

Uso, desde la raíz del repositorio:  python scripts/smoke_ray.py
"""
import os
import time

import ray


@ray.remote
def whoami(i):
    # Devuelve el PID del worker para ver en qué proceso corrió la task.
    time.sleep(0.5)
    return {"task": i, "pid": os.getpid()}


@ray.remote
class Counter:
    def __init__(self, name):
        self.name = name
        self.value = 0

    def increment(self):
        self.value += 1
        return {"actor": self.name, "value": self.value, "pid": os.getpid()}


def main():
    ray.init(num_cpus=4)
    print(f"driver pid={os.getpid()}")

    ref = whoami.remote(0)
    print(f".remote() vuelve enseguida con un {type(ref).__name__}: {ref}")
    print("ray.get(ref) espera el resultado:", ray.get(ref))

    # Primera ronda: Ray arranca los workers que faltan, así que no se mide.
    warmup = ray.get([whoami.remote(i) for i in range(1, 5)])
    pids = sorted({r["pid"] for r in warmup})
    print(f"4 tasks repartidas en {len(pids)} procesos: {pids}")

    start = time.time()
    for i in range(4):
        ray.get(whoami.remote(i))
    print(f"enviar y esperar una a una: {time.time() - start:.2f} s")

    start = time.time()
    ray.get([whoami.remote(i) for i in range(4)])
    print(f"enviar todas y esperar al final: {time.time() - start:.2f} s")

    # Cada actor es un proceso con su propio estado; las llamadas no lo comparten.
    a = Counter.remote("a")
    b = Counter.remote("b")
    for _ in range(3):
        print(ray.get(a.increment.remote()))
    print(ray.get(b.increment.remote()))

    ray.shutdown()


if __name__ == "__main__":
    main()
