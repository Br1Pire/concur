"""F19: ediciones concurrentes desconectadas, entregadas en órdenes distintos y con duplicados.

Uso, desde la raíz del repositorio:  python scripts/f19.py [--trials 5] [--seed 0]
Deja el registro del experimento en out/experiments/f19.json y los logs de cada
réplica en out/logs/f19/.
"""
import argparse
import json
import os
import random
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)
os.environ["PYTHONPATH"] = ROOT  # los workers de Ray también deben encontrar `concur`

import ray  # noqa: E402

from concur.ops import Delete  # noqa: E402
from concur.replica import Replica  # noqa: E402

NAMES = ["a", "b", "c"]
LOG_DIR = os.path.join(ROOT, "out", "logs", "f19")
OUT_FILE = os.path.join(ROOT, "out", "experiments", "f19.json")

# Escrita antes de ejecutar.
PREDICTION = (
    "En todas las pruebas las tres réplicas convergen al mismo texto y al mismo vector, "
    "aunque el orden de entrega y los duplicados cambien. Además: ningún carácter insertado "
    "y no borrado se pierde ni se repite, lo borrado no aparece, y lo que escribe cada "
    "réplica conserva su orden y queda contiguo (no se entrelaza con lo de otra)."
)


def edit_offline(r):
    """Cada réplica edita sin ver a las demás. Devuelve sus operaciones."""
    ops = {n: [] for n in NAMES}
    for i, ch in enumerate("ABC"):  # a: entre la "a" y la "b"
        ops["a"].append(ray.get(r["a"].insert.remote(1 + i, ch)))
    for i, ch in enumerate("xyz"):  # b: en el mismo sitio
        ops["b"].append(ray.get(r["b"].insert.remote(1 + i, ch)))
    ops["c"].append(ray.get(r["c"].delete.remote(0)))  # c: borra la "a"...
    for i, ch in enumerate("123"):  # ...y escribe al final
        ops["c"].append(ray.get(r["c"].insert.remote(1 + i, ch)))
    return ops


def deliver(r, ops, rng):
    """Entrega las operaciones ajenas a cada réplica: barajadas, en lotes y con duplicados."""
    duplicates = 0
    for n in NAMES:
        incoming = [op for m in NAMES if m != n for op in ops[m]]
        extra = [op for op in incoming if rng.random() < 0.5]  # repetidas
        extra += [op for op in ops[n] if rng.random() < 0.3]  # eco de las propias
        duplicates += len(extra)
        incoming += extra
        rng.shuffle(incoming)
        i = 0
        while i < len(incoming):
            k = rng.randint(1, 4)
            ray.get(r[n].apply.remote(incoming[i : i + k]))
            i += k
    return duplicates


def check(texts, vectors, base, ops):
    """Convergencia por un lado; invariantes de la aplicación por otro."""
    all_ops = base + [op for n in NAMES for op in ops[n]]
    deleted = {op.target for op in all_ops if isinstance(op, Delete)}
    expected = sorted(op.char for op in all_ops if not isinstance(op, Delete) and op.id not in deleted)
    text = texts[0]

    runs = {"a": "ABC", "b": "xyz", "c": "123"}
    in_order, contiguous = True, True
    for run in runs.values():
        pos = [text.find(ch) for ch in run]
        in_order &= pos == sorted(pos) and -1 not in pos
        contiguous &= -1 not in pos and max(pos) - min(pos) + 1 == len(run)

    return {
        "converge_texto": len(set(texts)) == 1,
        "converge_vector": all(v == vectors[0] for v in vectors),
        "sin_perdidas_ni_repetidos": sorted(text) == expected,
        "borrado_ausente": "a" not in text,
        "orden_propio_conservado": in_order,
        "sin_entrelazado": contiguous,
    }


def run_trial(trial, seed):
    rng = random.Random(seed)
    r = {n: Replica.remote(n, os.path.join(LOG_DIR, f"trial{trial}_{n}.jsonl")) for n in NAMES}
    try:
        base = [ray.get(r["a"].insert.remote(i, ch)) for i, ch in enumerate("ab")]
        ray.get([r["b"].apply.remote(base), r["c"].apply.remote(base)])

        ray.get([x.set_online.remote(False) for x in r.values()])  # fallo: desconexión
        ops = edit_offline(r)
        before = ray.get([r[n].text.remote() for n in NAMES])

        ray.get([x.set_online.remote(True) for x in r.values()])
        duplicates = deliver(r, ops, rng)

        texts = ray.get([r[n].text.remote() for n in NAMES])
        vectors = ray.get([r[n].vector.remote() for n in NAMES])
        result = check(texts, vectors, base, ops)
        return {"trial": trial, "seed": seed, "antes": before, "texto_final": texts,
                "duplicados_entregados": duplicates, "resultado": result}
    finally:
        for x in r.values():
            ray.kill(x)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--trials", type=int, default=5)
    parser.add_argument("--seed", type=int, default=0)
    args = parser.parse_args()

    ray.init(num_cpus=4, logging_level="ERROR")
    trials = []
    for t in range(args.trials):
        trial = run_trial(t, args.seed + t)
        trials.append(trial)
        failed = [k for k, ok in trial["resultado"].items() if not ok]
        print(f"prueba {t} (semilla {trial['seed']}): {trial['texto_final'][0]!r}  "
              f"duplicados={trial['duplicados_entregados']}  "
              + ("OK" if not failed else f"FALLA {failed}"))
    ray.shutdown()

    invariants = list(trials[0]["resultado"])
    totals = {k: sum(t["resultado"][k] for t in trials) for k in invariants}
    all_ok = all(v == len(trials) for v in totals.values())
    record = {
        "scenario": "F19: actualizaciones desconectadas entregadas en órdenes distintos, con duplicados",
        "workload": "3 réplicas parten de 'ab'; a escribe ABC, b escribe xyz (mismo sitio), c borra 'a' y escribe 123",
        "claim under test": "la convergencia no depende del orden ni de los duplicados, y los invariantes de la aplicación se mantienen",
        "prediction": PREDICTION,
        "configuration": {"replicas": NAMES, "pruebas": args.trials, "semilla_inicial": args.seed,
                          "entrega": "barajada, en lotes de 1 a 4, duplicados ~50 %"},
        "fault trigger": "las tres réplicas offline durante las ediciones; se reconectan y se les entregan las operaciones a mano",
        "collected evidence": {"pruebas": trials, "logs": "out/logs/f19/"},
        "observed result": {k: f"{v}/{len(trials)}" for k, v in totals.items()},
        "conclusion": ("Se cumple la predicción en todas las pruebas." if all_ok
                       else "La predicción NO se cumple en alguna prueba: revisar las pruebas que fallan."),
        "remaining uncertainty": "Solo 3 réplicas y ediciones de texto simples; sin fallos de proceso; "
                                 "la entrega la fuerza el guion, no una red real.",
    }
    os.makedirs(os.path.dirname(OUT_FILE), exist_ok=True)
    with open(OUT_FILE, "w", encoding="utf-8") as f:
        json.dump(record, f, ensure_ascii=False, indent=2)
    print("\nresultado por invariante:", record["observed result"])
    print("registro:", os.path.relpath(OUT_FILE, ROOT))
    if not all_ok:
        sys.exit(1)


if __name__ == "__main__":
    main()
