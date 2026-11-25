"""F1: crash de una réplica (kill -9), con y sin reinicio automático.

Uso, desde la raíz del repositorio:
    python scripts/f1.py                    # sin reinicio
    python scripts/f1.py --restart          # Ray reinicia la réplica (max_restarts=1)
    python scripts/f1.py --restart --edit-before-recovery

El guion prepara el estado, imprime el PID de la réplica `b` y ESPERA a que la
mates desde otra terminal:  kill -9 <pid>
Deja el registro del experimento en out/experiments/f1_<modo>.json.
"""
import argparse
import json
import os
import random
import shutil
import sys
import time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)
os.environ["PYTHONPATH"] = ROOT  # los workers de Ray también deben encontrar `concur`

import ray  # noqa: E402

from concur.registry import Registry  # noqa: E402
from concur.replica import Replica  # noqa: E402
from concur.sync import sync_pair, sync_round  # noqa: E402

NAMES = ["a", "b", "c"]

PREDICTION_NO_RESTART = (
    "Tras el kill, las llamadas a b fallan enseguida (en menos de 1 s) y nunca vuelven a funcionar. "
    "a y c siguen disponibles: editan y se sincronizan entre ellas. El registro sigue listando a b "
    "y las rondas de sincronización anotan el fallo con b sin caerse. El '!' de b, que solo b conocía, "
    "se pierde para siempre; la 'B' sobrevive porque a y c la tienen. a y c acaban con 'AholaB' más "
    "sus ediciones nuevas."
)
PREDICTION_RESTART = (
    "Ray reinicia a b en pocos segundos y sus llamadas vuelven a funcionar con otro PID. b vuelve "
    "VACÍA (se vuelve a ejecutar el constructor) y con una identidad de autor nueva. Por "
    "anti-entropía recupera de a y c todo lo que ellas tienen, incluida su 'B' (que conserva la "
    "identidad del arranque anterior), pero no el '!', que solo existía en su memoria. Lo que b "
    "escriba después del reinicio, antes o después de recuperarse, llega a las demás: las tres "
    "réplicas convergen, y sus vectores tienen dos entradas para b, una por arranque."
)


def is_alive(pid):
    """Vivo y no zombi (Linux): un proceso muerto sin recoger todavía aparece en /proc."""
    try:
        with open(f"/proc/{pid}/stat") as f:
            return f.read().rsplit(")", 1)[1].split()[0] not in ("Z", "X")
    except FileNotFoundError:
        return False


def wait_for_death(pid):
    print(f"\nLa réplica b corre en el proceso {pid}.", flush=True)
    print(f"Mátala ahora, en OTRA terminal de WSL:   kill -9 {pid}\n", flush=True)
    while is_alive(pid):
        time.sleep(0.02)
    return time.time()


def probe(handle):
    """'ok' si la réplica responde; si no, el nombre del error."""
    try:
        ray.get(handle.pid.remote(), timeout=10)
        return "ok"
    except Exception as e:  # noqa: BLE001: lo que importa es qué error devuelve Ray
        return type(e).__name__


def texts(replicas):
    return {n: ray.get(h.text.remote()) for n, h in replicas.items()}


def rounds_until_equal(registry, replicas, rng, limit=20):
    for n in range(1, limit + 1):
        sync_round(registry, rng)
        if len(set(texts(replicas).values())) == 1:
            return n
    return None


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--restart", action="store_true", help="la réplica se crea con max_restarts=1")
    parser.add_argument("--edit-before-recovery", action="store_true",
                        help="tras el reinicio, b edita antes de recuperar el estado de las demás")
    parser.add_argument("--wait", type=float, default=20, help="segundos esperando que b vuelva")
    parser.add_argument("--prediction", help="tu predicción; si no, se usa la del guion")
    parser.add_argument("--trigger", default="ejecutado a mano por una persona",
                        help="cómo se envió el kill -9 (queda en el registro)")
    args = parser.parse_args()

    mode = "restart" if args.restart else "norestart"
    if args.restart and args.edit_before_recovery:
        mode += "_edit_first"
    prediction = args.prediction or (PREDICTION_RESTART if args.restart else PREDICTION_NO_RESTART)
    log_dir = os.path.join(ROOT, "out", "logs", f"f1_{mode}")
    shutil.rmtree(log_dir, ignore_errors=True)
    rng = random.Random(0)

    ray.init(num_cpus=4, logging_level="ERROR")
    registry = Registry.remote()
    opts = {"max_restarts": 1 if args.restart else 0}
    r = {n: Replica.options(**opts).remote(n, os.path.join(log_dir, f"{n}.jsonl")) for n in NAMES}
    ray.get([registry.register.remote(n, h) for n, h in r.items()])

    # --- Estado de partida -------------------------------------------------
    def sync_all():
        sync_pair(r["a"], r["b"]); sync_pair(r["b"], r["c"]); sync_pair(r["a"], r["c"])

    for i, ch in enumerate("hola"):
        ray.get(r["a"].insert.remote(i, ch))
    sync_all()
    ray.get(r["b"].insert.remote(4, "B"))  # b escribe y todas lo saben
    sync_all()
    ray.get(r["b"].insert.remote(5, "!"))  # solo b lo sabe
    ray.get(r["a"].insert.remote(0, "A"))  # solo a y c lo saben
    sync_pair(r["a"], r["c"])
    before = texts(r)
    print("antes del crash:", before, flush=True)

    # --- Fallo: lo provoca una persona --------------------------------------
    pid_b = ray.get(r["b"].pid.remote())
    t_dead = wait_for_death(pid_b)

    # --- Observación ----------------------------------------------------------
    evidence = {"texto_antes": before, "pid_b_antes": pid_b}
    while (outcome := probe(r["b"])) == "ok":
        time.sleep(0.02)
    evidence["deteccion_s"] = round(time.time() - t_dead, 3)
    evidence["primer_error"] = outcome

    # ¿Qué sigue disponible? a y c editan y se sincronizan; el registro aún lista a b.
    ray.get(r["a"].insert.remote(0, "X"))
    ray.get(r["c"].insert.remote(0, "Y"))
    # Solo entre ellas: una ronda de gossip tocaría a b y la recuperaría antes de medirla.
    evidence["sync_a_c_durante_el_fallo"] = sync_pair(r["a"], r["c"])
    evidence["miembros_en_registro"] = sorted(ray.get(registry.members.remote()))

    # ¿Vuelve b?
    t_recovered, last = None, outcome
    deadline = t_dead + args.wait
    outcomes = [{"t": evidence["deteccion_s"], "resultado": outcome}]
    while time.time() < deadline:
        outcome = probe(r["b"])
        if outcome != last:
            outcomes.append({"t": round(time.time() - t_dead, 3), "resultado": outcome})
            last = outcome
        if outcome == "ok":
            t_recovered = time.time() - t_dead
            break
        time.sleep(0.1)
    evidence["linea_de_tiempo"] = outcomes
    evidence["recuperacion_s"] = round(t_recovered, 3) if t_recovered else None

    alive = {n: h for n, h in r.items() if n != "b" or t_recovered}
    if t_recovered:
        state = ray.get(r["b"].state.remote())
        evidence["b_tras_reinicio"] = {"pid": ray.get(r["b"].pid.remote()), "texto": state["text"],
                                       "vector": state["vector"]}
        if args.edit_before_recovery:
            ray.get(r["b"].insert.remote(0, "Q"))
        evidence["rondas_hasta_igualar"] = rounds_until_equal(registry, alive, rng)
        if not args.edit_before_recovery:
            ray.get(r["b"].insert.remote(0, "Q"))
            evidence["rondas_hasta_igualar_tras_Q"] = rounds_until_equal(registry, alive, rng)
    else:
        # b sigue caída: el registro la lista y las rondas anotan el fallo sin caerse.
        round_result = sync_round(registry, rng)
        evidence["ronda_con_b_caida"] = [[x, y, s] for x, y, s in round_result]
        evidence["rondas_hasta_igualar"] = rounds_until_equal(registry, alive, rng)

    final = texts(alive)
    evidence["texto_final"] = final
    evidence["vectores_finales"] = {n: ray.get(h.vector.remote()) for n, h in alive.items()}
    evidence["logs"] = f"out/logs/f1_{mode}/"
    ray.shutdown()

    record = {
        "scenario": "F1: crash abrupto de una réplica (kill -9 al proceso de b)",
        "workload": "a, b y c parten de 'hola'; b escribe 'B' (sincronizada) y '!' (sin sincronizar); "
                    "a escribe 'A' y la sincroniza solo con c",
        "claim under test": "las demás réplicas siguen disponibles y convergen; se pierde solo lo que "
                            "nadie más tenía; con reinicio, la réplica recupera el estado de las demás",
        "prediction": prediction,
        "configuration": {"max_restarts": opts["max_restarts"], "edita_antes_de_recuperar": args.edit_before_recovery,
                          "espera_max_s": args.wait, "sin_sincronizacion_de_fondo": True},
        "fault trigger": f"kill -9 {pid_b}, {args.trigger}",
        "collected evidence": evidence,
        "observed result": {"textos_finales": final, "convergen": len(set(final.values())) == 1},
        "conclusion": None,  # se escribe después de comparar con la predicción
        "remaining uncertainty": "un solo crash, 3 réplicas, sin sincronización de fondo, "
                                 "un único instante de fallo respecto al ciclo de sincronización",
    }
    out = os.path.join(ROOT, "out", "experiments", f"f1_{mode}.json")
    os.makedirs(os.path.dirname(out), exist_ok=True)
    with open(out, "w", encoding="utf-8") as f:
        json.dump(record, f, ensure_ascii=False, indent=2)
    print("\n--- resumen ---")
    for k in ("deteccion_s", "primer_error", "recuperacion_s", "texto_final", "vectores_finales"):
        print(f"{k}: {evidence.get(k)}")
    print("registro:", os.path.relpath(out, ROOT))


if __name__ == "__main__":
    main()
