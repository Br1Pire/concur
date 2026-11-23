"""W3 (hot key): tres clientes escriben a la vez en el mismo sitio del mismo documento.

Uso, desde la raíz del repositorio:
    python scripts/w3.py [--ops 200] [--sync-interval 0.2] [--prediction "..."]

Cada cliente escribe en su réplica, siempre en el índice 0 (el punto más disputado),
con caracteres únicos para poder comprobar que no se pierde ni se repite ninguno.
Deja el registro del experimento en out/experiments/w3_<ops>ops.json.
"""
import argparse
import json
import os
import statistics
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

NAMES = ["a", "b", "c"]
BLOCK = 5000  # caracteres únicos reservados a cada cliente (rango CJK)

PREDICTION = (
    "Las tres réplicas aceptan ediciones durante toda la carga sin bloquearse entre sí. "
    "Al terminar convergen. No se pierde ni se repite ningún carácter y cada cliente conserva "
    "su orden (invertido, porque siempre escribe en el índice 0). La latencia mediana de una "
    "edición es de unos pocos milisegundos (hipótesis: p50 < 20 ms) y p99 es varias veces "
    "mayor. La latencia crece a lo largo de la carga porque el coste depende del tamaño del "
    "documento. Tras la última edición, las réplicas convergen en pocos intervalos de "
    "sincronización (hipótesis: menos de 3 s con un intervalo de 0,2 s)."
)


def percentile(sorted_values, p):
    return sorted_values[min(len(sorted_values) - 1, int(p / 100 * len(sorted_values)))]


def client(i, handle, n_ops, start, sent, latencies, errors):
    """Un cliente: envía sus ediciones una tras otra, midiendo cuánto tarda cada una."""
    base = 0x4E00 + i * BLOCK
    start.wait()
    for j in range(n_ops):
        ch = chr(base + j)
        t0 = time.perf_counter()
        try:
            ray.get(handle.insert.remote(0, ch))
        except Exception as e:  # noqa: BLE001: se registra qué error devuelve Ray
            errors.append(type(e).__name__)
            continue
        latencies.append((time.perf_counter() - t0) * 1000)
        sent.append(ch)


def stats_ms(values):
    values = sorted(values)
    return {"n": len(values), "p50": round(percentile(values, 50), 2), "p95": round(percentile(values, 95), 2),
            "p99": round(percentile(values, 99), 2), "max": round(values[-1], 2),
            "media": round(statistics.fmean(values), 2)}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--ops", type=int, default=200, help="ediciones por cliente (máx. 5000)")
    parser.add_argument("--sync-interval", type=float, default=0.2)
    parser.add_argument("--wait", type=float, default=30, help="segundos máximos esperando la convergencia")
    parser.add_argument("--prediction", help="tu predicción; si no, se usa la del guion")
    args = parser.parse_args()
    if args.ops > BLOCK:
        sys.exit(f"--ops no puede pasar de {BLOCK}")

    ray.init(num_cpus=4, logging_level="ERROR")
    registry = Registry.remote()
    replicas = {n: Replica.remote(n) for n in NAMES}  # sin log a disco: no se mide el coste del log
    ray.get([registry.register.remote(n, h) for n, h in replicas.items()])
    ray.get([h.text.remote() for h in replicas.values()])  # esperar a que arranquen

    stop = threading.Event()
    syncer = threading.Thread(target=sync_periodically, args=(registry, args.sync_interval, stop, 0))
    syncer.start()

    # --- Carga ---------------------------------------------------------------
    start = threading.Event()
    sent = {n: [] for n in NAMES}
    lat = {n: [] for n in NAMES}
    errors = []
    threads = [threading.Thread(target=client, args=(i, replicas[n], args.ops, start, sent[n], lat[n], errors))
               for i, n in enumerate(NAMES)]
    for t in threads:
        t.start()
    t0 = time.perf_counter()
    start.set()
    for t in threads:
        t.join()
    load_s = time.perf_counter() - t0

    # --- Convergencia tras la carga -------------------------------------------
    expected_total = sum(len(v) for v in sent.values())
    t1 = time.perf_counter()
    converged = False
    while time.perf_counter() - t1 < args.wait:
        states = ray.get([h.state.remote() for h in replicas.values()])
        if len({s["text"] for s in states}) == 1 and len(states[0]["text"]) == expected_total \
                and all(s["vector"] == states[0]["vector"] for s in states):
            converged = True
            break
        time.sleep(0.05)
    convergence_s = time.perf_counter() - t1
    stop.set()
    syncer.join()

    final = {n: ray.get(h.text.remote()) for n, h in replicas.items()}
    ray.shutdown()

    # --- Invariantes -------------------------------------------------------------
    text = final["a"]
    all_sent = [ch for n in NAMES for ch in sent[n]]
    own_order = True
    for n in NAMES:
        pos = [text.find(ch) for ch in sent[n]]
        own_order &= -1 not in pos and pos == sorted(pos, reverse=True)  # índice 0: orden invertido
    invariants = {
        "convergen": converged and len(set(final.values())) == 1,
        "sin_perdidas_ni_repetidos": sorted(text) == sorted(all_sent),
        "orden_propio_conservado": own_order,
    }

    # --- Métricas -------------------------------------------------------------------
    all_lat = [x for n in NAMES for x in lat[n]]
    tenth = max(1, args.ops // 10)
    first = [x for n in NAMES for x in lat[n][:tenth]]
    last = [x for n in NAMES for x in lat[n][-tenth:]]
    evidence = {
        "ediciones_aceptadas": len(all_sent),
        "errores": errors,
        "duracion_carga_s": round(load_s, 3),
        "throughput_ediciones_por_s": round(len(all_sent) / load_s, 1),
        "latencia_ms": stats_ms(all_lat),
        "latencia_ms_primer_10_pct": stats_ms(first),
        "latencia_ms_ultimo_10_pct": stats_ms(last),
        "convergencia_tras_ultima_edicion_s": round(convergence_s, 3),
        "longitud_final": len(text),
    }
    record = {
        "scenario": "W3: hot key, tres clientes escribiendo a la vez en el índice 0 del mismo documento",
        "workload": f"3 réplicas, 1 cliente por réplica, {args.ops} inserciones por cliente, en bucle cerrado, "
                    "siempre en el índice 0, con sincronización de fondo",
        "claim under test": "bajo escritura concurrente en el mismo sitio, el sistema sigue aceptando ediciones, "
                            "converge y no pierde ni repite ninguna",
        "prediction": args.prediction or PREDICTION,
        "configuration": {"replicas": NAMES, "ediciones_por_cliente": args.ops,
                          "intervalo_sincronizacion_s": args.sync_interval, "log_a_disco": False,
                          "equipo": "una sola máquina, sin red real"},
        "fault trigger": "ninguno (carga sin fallos)",
        "collected evidence": evidence,
        "observed result": invariants,
        "conclusion": None,  # se escribe después de comparar con la predicción
        "remaining uncertainty": "una sola máquina y una sola ejecución: sin red real, sin repetir para medir "
                                 "la variación entre ejecuciones; los clientes comparten proceso con el servidor "
                                 "de la sincronización (hilos de Python)",
    }
    out = os.path.join(ROOT, "out", "experiments", f"w3_{args.ops}ops.json")
    os.makedirs(os.path.dirname(out), exist_ok=True)
    with open(out, "w", encoding="utf-8") as f:
        json.dump(record, f, ensure_ascii=False, indent=2)

    print(f"ediciones aceptadas: {evidence['ediciones_aceptadas']}  errores: {len(errors)}")
    print(f"throughput: {evidence['throughput_ediciones_por_s']} ediciones/s")
    for k in ("latencia_ms", "latencia_ms_primer_10_pct", "latencia_ms_ultimo_10_pct"):
        print(f"{k}: {evidence[k]}")
    print(f"convergencia tras la última edición: {evidence['convergencia_tras_ultima_edicion_s']} s")
    print("invariantes:", invariants)
    print("registro:", os.path.relpath(out, ROOT))
    if not all(invariants.values()):
        sys.exit(1)


if __name__ == "__main__":
    main()
