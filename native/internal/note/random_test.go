package note

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// world son varios dispositivos que editan la misma nota y se pasan operaciones al azar. Con
// la misma semilla pasa siempre lo mismo.
type world struct {
	rng     *rand.Rand
	devices []device
	ops     map[string][]Op // todas las operaciones de cada autor, en orden
	waited  int             // cuántas entregas acabaron en espera
}

func newWorld(t *testing.T, seed int) *world {
	w := &world{rng: rand.New(rand.NewPCG(uint64(seed), 0)), ops: map[string][]Op{}}
	for _, author := range []string{alice, alicePhone, bob, carol} {
		w.devices = append(w.devices, newDevice(t, author))
	}
	return w
}

// run hace pasos al azar en esos dispositivos, que solo se comunican entre ellos.
func (w *world) run(steps int, devices []device) {
	for range steps {
		d, other := devices[w.rng.IntN(len(devices))], devices[w.rng.IntN(len(devices))]
		size := len([]rune(d.Text()))
		var made []Op
		switch p := w.rng.IntN(20); {
		case p < 6:
			made = d.insert(w.rng.IntN(size+1), []string{"a", "sí", "ñu\n"}[w.rng.IntN(3)])
		case p < 9 && size > 0:
			made = []Op{d.delete(w.rng.IntN(size))}
		case p < 10:
			made = []Op{d.set("member/bob", []Value{`"editor"`, `"reader"`, "null"}[w.rng.IntN(3)])}
		case p < 11:
			d.merge(other.state())
		default:
			// Le llega algo del otro, quizá antes que aquello de lo que depende.
			next := w.ops[other.author][d.Vector()[other.author]:]
			for _, op := range next[:min(len(next), 1+w.rng.IntN(4))] {
				if d.receive(op) == Waiting {
					w.waited++
				}
			}
		}
		w.ops[d.author] = append(w.ops[d.author], made...)
	}
}

// all devuelve todas las operaciones, primero las de un autor y luego las de otro.
func (w *world) all() []Op {
	var ops []Op
	for _, d := range w.devices {
		ops = append(ops, w.ops[d.author]...)
	}
	return ops
}

// expected calcula el texto de otra manera, para comparar: con todas las operaciones a la vez,
// cada carácter cuelga de su ancla, y los que cuelgan de la misma van de mayor a menor id.
func expected(ops []Op) string {
	children, deleted := map[ID][]Op{}, map[ID]bool{}
	for _, op := range ops {
		if op.Char != "" {
			children[op.After] = append(children[op.After], op)
		}
		deleted[op.Target] = true
	}
	var b strings.Builder
	var visit func(ID)
	visit = func(anchor ID) {
		for _, op := range slices.Backward(sortByID(children[anchor])) {
			if !deleted[op.ID] {
				b.WriteString(op.Char)
			}
			visit(op.ID)
		}
	}
	visit(ID{})
	return b.String()
}

// sync le da a otro dispositivo lo que le falta, como en el contrato: las operaciones o, si ya
// no están todas en el log, una instantánea. Devuelve cuántas se han quedado esperando.
func (d device) sync(to device) (waited int) {
	ops, err := d.Missing(to.Vector())
	if err != nil {
		to.merge(d.state())
		return 0
	}
	for _, op := range ops {
		if to.receive(op) == Waiting {
			waited++
		}
	}
	return waited
}

const seeds = 100

func TestRandomHistoriesConverge(t *testing.T) {
	t.Parallel()
	waited := 0
	for seed := range seeds {
		w := newWorld(t, seed)
		w.run(80, w.devices)
		waited += w.waited

		// Un servidor recibe lo de todos y les devuelve lo que les falta.
		server := newDevice(t, dave)
		for _, d := range w.devices {
			d.sync(server)
		}
		server.reads(expected(w.all()))
		for _, d := range w.devices {
			if n := server.sync(d); n > 0 {
				t.Errorf("semilla %d: esperan %d, aunque van en orden de id", seed, n)
			}
			if d.state() != server.state() {
				t.Errorf("semilla %d: %s queda en\n%s\ny el servidor en\n%s",
					seed, d.author, d.state(), server.state())
			}
		}
		if t.Failed() {
			return
		}
	}
	if waited < seeds {
		t.Errorf("solo han esperado %d operaciones: las historias no prueban la espera", waited)
	}
}

func TestAcceptableIsWhatApplyAccepts(t *testing.T) {
	t.Parallel()
	for seed := range seeds {
		w := newWorld(t, seed)
		w.run(80, w.devices)
		// Llegan por lotes, repetidas y algunas cambiadas de sitio.
		ops := slices.Repeat(w.all(), 5)
		for i := range len(ops) - 1 {
			if w.rng.IntN(10) == 0 {
				ops[i], ops[i+1] = ops[i+1], ops[i]
			}
		}
		d := newDevice(t, dave)
		for batch := range slices.Chunk(ops, 9) {
			before := d.state()
			acceptable, err := d.Acceptable(batch)
			if err != nil || d.state() != before {
				t.Fatalf("semilla %d: error %v, o ha cambiado la nota", seed, err)
			}
			var accepted []Op
			for _, op := range batch {
				if result := d.receive(op); result == Applied || result == Waiting {
					accepted = append(accepted, op)
				}
			}
			if !slices.Equal(acceptable, accepted) {
				t.Fatalf("semilla %d: se iban a aceptar %v y se aceptan %v", seed, acceptable, accepted)
			}
		}
		if n := len(d.missing(Vector{})); 2*n < len(w.all()) {
			t.Fatalf("semilla %d: solo se aceptan %d de %d, y así se prueba poco", seed, n, len(w.all()))
		}
	}
}

func TestSnapshotPlusTheRestOfTheOperations(t *testing.T) {
	t.Parallel()
	for seed := range seeds {
		w := newWorld(t, seed)
		w.run(80, w.devices)
		all := newDevice(t, dave)
		all.receive(w.all()...)
		for _, d := range w.devices {
			// d se quedó a medias, quizá con operaciones en espera.
			fresh := newDevice(t, dave)
			fresh.merge(d.state())
			fresh.receive(all.missing(fresh.Vector())...)
			if fresh.state() != all.state() {
				t.Fatalf("semilla %d: queda\n%s\ny con todas las operaciones\n%s",
					seed, fresh.state(), all.state())
			}
		}
	}
}

func TestMergingBothSidesOfAPartition(t *testing.T) {
	t.Parallel()
	for seed := range seeds {
		w := newWorld(t, seed)
		w.run(40, w.devices)
		left, right := w.devices[:2], w.devices[2:]
		w.run(40, left)
		w.run(40, right)
		a, b := left[0], right[0]

		// Lo que saldría si se pasaran las operaciones.
		byOps := newDevice(t, dave)
		for _, d := range w.devices {
			known := max(a.Vector()[d.author], b.Vector()[d.author])
			byOps.receive(w.ops[d.author][:known]...)
		}

		fromA, fromB := a.state(), b.state()
		a.merge(fromB)
		b.merge(fromA)
		for _, d := range []device{a, b} {
			d.merge(fromA) // repetirlas no cambia nada
			d.merge(fromB)
			if d.state() != byOps.state() {
				t.Fatalf("semilla %d: con instantáneas queda\n%s\ny con operaciones\n%s",
					seed, d.state(), byOps.state())
			}
		}
	}
}

// Las leyes de fusión de un CRDT (cap. 9): da igual el orden, la agrupación y repetir.
func TestMergeLaws(t *testing.T) {
	t.Parallel()
	merge := func(x, y string) string {
		d := newDevice(t, dave)
		d.merge(x)
		d.merge(y)
		return d.state()
	}
	for seed := range seeds {
		w := newWorld(t, seed)
		w.run(80, w.devices)
		a, b, c := w.devices[0].state(), w.devices[1].state(), w.devices[2].state()
		if merge(a, b) != merge(b, a) {
			t.Fatalf("semilla %d: no es conmutativa", seed)
		}
		if merge(merge(a, b), c) != merge(a, merge(b, c)) {
			t.Fatalf("semilla %d: no es asociativa", seed)
		}
		if merge(a, a) != a {
			t.Fatalf("semilla %d: no es idempotente", seed)
		}
	}
}
