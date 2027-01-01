package note

import (
	"maps"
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

func (w *world) run(steps int) {
	for range steps {
		d := w.devices[w.rng.IntN(len(w.devices))]
		size := len([]rune(d.Text()))
		var made []Op
		switch p := w.rng.IntN(20); {
		case p < 6:
			made = d.insert(w.rng.IntN(size+1), []string{"a", "sí", "ñu\n"}[w.rng.IntN(3)])
		case p < 9 && size > 0:
			made = []Op{d.delete(w.rng.IntN(size))}
		case p < 10:
			made = []Op{d.set("member/bob", []Value{`"editor"`, `"reader"`, "null"}[w.rng.IntN(3)])}
		default:
			// Le llega algo de un autor cualquiera, quizá antes que aquello de lo que depende.
			from := w.devices[w.rng.IntN(len(w.devices))].author
			next := w.ops[from][d.Vector()[from]:]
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

func TestRandomHistoriesConverge(t *testing.T) {
	waited := 0
	for seed := range 300 {
		w := newWorld(t, seed)
		w.run(80)
		waited += w.waited
		want := expected(w.all())

		// Un servidor recibe lo de todos y les devuelve lo que les falta.
		server := newDevice(t, dave)
		for _, d := range w.devices {
			server.receive(d.missing(server.Vector())...)
		}
		for _, d := range append(w.devices, server) {
			for _, op := range server.missing(d.Vector()) {
				if r := d.receive(op); r != Applied {
					t.Errorf("semilla %d: %+v da %q", seed, op, r)
				}
			}
			d.reads(want)
			if len(d.Waiting()) > 0 || !maps.Equal(d.Vector(), server.Vector()) {
				t.Errorf("semilla %d: esperan %v; vectores %v y %v",
					seed, d.Waiting(), d.Vector(), server.Vector())
			}
		}
		if t.Failed() {
			t.Fatalf("falla con la semilla %d", seed)
		}
	}
	if waited < 300 {
		t.Errorf("solo han esperado %d operaciones: las historias no prueban la espera", waited)
	}
}
