"""Hace historias al azar con el núcleo de la Fase 1 y guarda sus operaciones, en el formato
del contrato 2.0, y el texto que sale. El test de la versión nativa comprueba que con las
mismas operaciones lee el mismo texto.

Uso, desde la raíz del repo:

    python scripts/phase1_cases.py [casos] [archivo]
"""

import json
import random
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from concur.ops import Insert  # noqa: E402
from concur.sequence import Sequence  # noqa: E402

AUTHORS = ["alice/7f3a000000000000", "alice/d004000000000000", "bob/c2e1000000000000"]


def history(seed, steps=40):
    """Tres réplicas editan y se pasan operaciones sueltas; al final, todas las tienen todas."""
    rng = random.Random(seed)
    replicas = [Sequence(author) for author in AUTHORS]
    ops = []
    for _ in range(steps):
        r = rng.choice(replicas)
        size = len(r.text())
        action = rng.choice(["insert", "insert", "delete", "receive", "receive", "receive"])
        if action == "insert":
            ops.append(r.insert(rng.randint(0, size), rng.choice("abcdefgñ🙂\n")))
        elif action == "delete" and size > 0:
            ops.append(r.delete(rng.randrange(size)))
        elif ops:
            r.apply(rng.choice(ops))
    for r in replicas:
        for op in ops:
            r.apply(op)
    texts = {r.text() for r in replicas}
    assert len(texts) == 1
    return ops, texts.pop()


def to_contract(op):
    fields = {"id": show(op.id), "seq": op.seq}
    if not isinstance(op, Insert):
        return fields | {"target": show(op.target)}
    if op.after:
        fields["after"] = show(op.after)
    return fields | {"char": op.char}


def show(op_id):
    return f"{op_id.counter}@{op_id.replica}"


if __name__ == "__main__":
    cases = int(sys.argv[1]) if len(sys.argv) > 1 else 12
    default = ROOT / "native/internal/note/testdata/phase1.jsonl"
    path = Path(sys.argv[2]) if len(sys.argv) > 2 else default
    path.parent.mkdir(exist_ok=True)
    with path.open("w", encoding="utf-8", newline="\n") as f:
        for seed in range(cases):
            ops, text = history(seed)
            case = {"ops": [to_contract(op) for op in ops], "text": text}
            f.write(json.dumps(case, ensure_ascii=False) + "\n")
    print(f"{cases} historias en {path}")
