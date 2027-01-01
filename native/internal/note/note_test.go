package note

import (
	"maps"
	"math/rand/v2"
	"slices"
	"testing"
)

const noteID = "alice/9c1e000000000000"

// device es una réplica con su autor, como la que lleva un dispositivo. Sus métodos hacen
// fallar el test si algo da error.
type device struct {
	*Note
	t      *testing.T
	author string
}

func newDevice(t *testing.T, author string) device {
	t.Helper()
	n, err := New(noteID)
	if err != nil {
		t.Fatal(err)
	}
	return device{n, t, author}
}

func (d device) insert(i int, text string) []Op {
	d.t.Helper()
	ops, err := d.Insert(d.author, i, text)
	if err != nil {
		d.t.Fatal(err)
	}
	return ops
}

// delete borra un solo carácter.
func (d device) delete(i int) Op {
	d.t.Helper()
	ops, err := d.Delete(d.author, i, 1)
	if err != nil {
		d.t.Fatal(err)
	}
	return ops[0]
}

// receive entrega operaciones al dispositivo y devuelve qué pasó con la última.
func (d device) receive(ops ...Op) (last Result) {
	d.t.Helper()
	for _, op := range ops {
		var err error
		if last, err = d.Apply(op); err != nil {
			d.t.Fatal(err)
		}
	}
	return last
}

func (d device) reads(want string) {
	d.t.Helper()
	if got := d.Text(); got != want {
		d.t.Errorf("se lee %q, y se esperaba %q", got, want)
	}
}

// deliver entrega ops a una réplica nueva. Las que no se aceptan porque falta una anterior se
// vuelven a enviar al final, como hace un cliente.
func deliver(t *testing.T, ops []Op) device {
	t.Helper()
	d := newDevice(t, dave)
	for queue := slices.Clone(ops); len(queue) > 0; queue = queue[1:] {
		if d.receive(queue[0]) == Gap {
			queue = append(queue, queue[0])
		}
	}
	if left := d.Waiting(); len(left) > 0 {
		t.Errorf("siguen esperando %v", left)
	}
	return d
}

func TestNoteIDs(t *testing.T) {
	for _, bad := range []string{"", "alice", "alice/", "/9c1e000000000000", "alice/9c1e", noteID + "0"} {
		if _, err := New(bad); err == nil {
			t.Errorf("se crea una nota con el id %q", bad)
		}
	}
}

func TestEditing(t *testing.T) {
	d := newDevice(t, alice)
	d.reads("")
	d.insert(0, "hola")
	d.reads("hola")
	d.insert(0, "¡")
	d.insert(5, "!")
	d.reads("¡hola!")
	d.delete(2)
	d.reads("¡hla!")
	d.insert(3, "XY") // las posiciones cuentan solo lo que se ve
	d.reads("¡hlXYa!")
	if ops, err := d.Delete(alice, 1, 3); err != nil || len(ops) != 3 { // con la marca en medio
		t.Errorf("borrar tres da %+v, %v", ops, err)
	}
	d.reads("¡Ya!")
}

func TestOperationsPointToCharactersNotToPositions(t *testing.T) {
	d := newDevice(t, alice)
	got := append(d.insert(0, "ac"), d.insert(1, "b")...)
	got = append(got, d.delete(0))
	want := []Op{
		{ID: ID{1, alice}, Seq: 1, Char: "a"},
		{ID: ID{2, alice}, Seq: 2, Char: "c", After: ID{1, alice}},
		{ID: ID{3, alice}, Seq: 3, Char: "b", After: ID{1, alice}},
		{ID: ID{4, alice}, Seq: 4, Target: ID{1, alice}},
	}
	if !slices.Equal(got, want) {
		t.Errorf("salen %+v", got)
	}
}

func TestInvalidEditsChangeNothing(t *testing.T) {
	d := newDevice(t, alice)
	d.insert(0, "a")
	for name, edit := range map[string]func() ([]Op, error){
		"insertar después del final":   func() ([]Op, error) { return d.Insert(alice, 2, "x") },
		"insertar antes del principio": func() ([]Op, error) { return d.Insert(alice, -1, "x") },
		"insertar sin dispositivo":     func() ([]Op, error) { return d.Insert("alice", 0, "x") },
		"borrar más de lo que hay":     func() ([]Op, error) { return d.Delete(alice, 0, 2) },
		"borrar después del final":     func() ([]Op, error) { return d.Delete(alice, 1, 1) },
		"borrar antes del principio":   func() ([]Op, error) { return d.Delete(alice, -1, 1) },
		"borrar hacia atrás":           func() ([]Op, error) { return d.Delete(alice, 1, -1) },
	} {
		if ops, err := edit(); err == nil || len(ops) > 0 {
			t.Errorf("%s: sale %+v, %v", name, ops, err)
		}
	}
	d.reads("a")
	// Tampoco se ha gastado ningún número.
	if op := d.insert(1, "b")[0]; op.Seq != 2 || op.ID.Counter != 2 {
		t.Errorf("la siguiente es %+v", op)
	}
}

func TestMalformedOperationsAreNotAccepted(t *testing.T) {
	d := newDevice(t, alice)
	good, bad := d.insert(0, "a")[0], Op{ID: ID{1, bob}, Seq: 1}
	d = newDevice(t, carol)
	if _, err := d.Apply(bad); err == nil || len(d.Vector()) > 0 {
		t.Errorf("error %v, vector %v", err, d.Vector())
	}
	// Una mal formada estropea el lote entero.
	if ops, err := d.Acceptable([]Op{good, bad}); err == nil || len(ops) > 0 {
		t.Errorf("error %v, se aceptarían %v", err, ops)
	}
}

func TestConcurrentInsertsAtTheSamePlace(t *testing.T) {
	a, b := newDevice(t, alice), newDevice(t, bob)
	fromA, fromB := a.insert(0, "hola"), b.insert(0, "mundo")
	a.receive(fromB...)
	b.receive(fromA...)
	// 1@bob es mayor que 1@alice, así que va delante. Y las palabras no se mezclan.
	a.reads("mundohola")
	b.reads("mundohola")
}

func TestClockCatchesUpWithWhatArrives(t *testing.T) {
	a, b, c := newDevice(t, alice), newDevice(t, bob), newDevice(t, carol)
	b.receive(a.insert(0, "hola")...)
	fifth := b.insert(4, "!")[0]
	if fifth.ID != (ID{5, bob}) {
		t.Errorf("después de cuatro operaciones, bob escribe %v", fifth.ID)
	}
	// También cuenta una que se queda esperando.
	if r := c.receive(fifth); r != Waiting {
		t.Errorf("resultado %q", r)
	}
	if sixth := c.insert(0, "x")[0]; sixth.ID != (ID{6, carol}) {
		t.Errorf("después de la quinta, carol escribe %v", sixth.ID)
	}
}

func TestWritingAfterACharacterThatAnotherDeletes(t *testing.T) {
	a, b := newDevice(t, alice), newDevice(t, bob)
	b.receive(a.insert(0, "k")...)
	written, deleted := a.insert(1, "Z"), b.delete(0)
	a.receive(deleted)
	b.receive(written...)
	a.reads("Z")
	b.reads("Z")
}

func TestRepeatedOperationsChangeNothing(t *testing.T) {
	a, b := newDevice(t, alice), newDevice(t, bob)
	ops := append(a.insert(0, "ab"), a.delete(0))
	b.receive(ops...)
	for _, op := range ops {
		if r := b.receive(op); r != Duplicate {
			t.Errorf("%v: resultado %q", op.ID, r)
		}
	}
	b.reads("b")
	if v := b.Vector(); !maps.Equal(v, Vector{alice: 3}) {
		t.Errorf("vector %v", v)
	}
}

func TestEachAuthorIsAcceptedInOrder(t *testing.T) {
	a, b := newDevice(t, alice), newDevice(t, bob)
	ops := a.insert(0, "abc")
	b.receive(ops[0])
	if r := b.receive(ops[2]); r != Gap {
		t.Errorf("sin la segunda, la tercera da %q", r)
	}
	if v := b.Vector(); !maps.Equal(v, Vector{alice: 1}) || len(b.Waiting()) > 0 {
		t.Errorf("la tercera no se acepta todavía: vector %v, en espera %v", v, b.Waiting())
	}
	b.receive(ops[1], ops[2])
	b.reads("abc")
}

func TestOperationsWaitForTheCharacterTheyDependOn(t *testing.T) {
	a, b, c, d := newDevice(t, alice), newDevice(t, bob), newDevice(t, carol), newDevice(t, dave)
	// Cada uno escribe detrás de lo que escribió el anterior, y bob borra además la a.
	first := a.insert(0, "a")[0]
	b.receive(first)
	second, deleted := b.insert(1, "b")[0], b.delete(0)
	c.receive(first, second)
	third := c.insert(2, "c")[0]

	// A dave le llega todo al revés.
	for _, op := range []Op{third, second, deleted} {
		if r := d.receive(op); r != Waiting {
			t.Errorf("%+v: resultado %q", op, r)
		}
	}
	d.reads("")
	if got := d.Waiting(); !slices.Equal(got, []Op{second, deleted, third}) {
		t.Errorf("esperan %+v", got)
	}
	// Una operación en espera ya está aceptada, así que repetirla no la pone dos veces.
	if r := d.receive(third); r != Duplicate {
		t.Errorf("repetida: resultado %q", r)
	}
	if r := d.receive(first); r != Applied {
		t.Errorf("resultado %q", r)
	}
	d.reads("bc")
	if got := d.Waiting(); len(got) > 0 {
		t.Errorf("siguen esperando %+v", got)
	}
}

// Por qué no se quitan las marcas de borrado (sección 3.1 del informe).
func TestWithoutTombstonesReplicasWouldDiverge(t *testing.T) {
	a := Op{ID: ID{1, alice}, Seq: 1, Char: "a"}
	x := Op{ID: ID{2, bob}, Seq: 1, After: a.ID, Char: "x"}
	y := Op{ID: ID{3, carol}, Seq: 1, After: x.ID, Char: "y"}
	deleted := Op{ID: ID{4, bob}, Seq: 2, Target: x.ID}
	z := Op{ID: ID{2, dave}, Seq: 1, After: a.ID, Char: "z"} // dave solo había visto la a

	before, after, without := newDevice(t, alice), newDevice(t, bob), newDevice(t, carol)
	before.receive(a, z, x, y, deleted)
	before.reads("azy")
	after.receive(a, x, y, deleted, z)
	after.reads("azy")

	without.receive(a, x, y, deleted)
	without.byID[a.ID].next = without.byID[y.ID] // esta réplica quita la marca de la x
	without.receive(z)
	without.reads("ayz")
}

// scenario devuelve las operaciones de tres dispositivos que parten de "hi" y editan a la vez,
// sin verse, y el texto que tiene que salir.
func scenario(t *testing.T) ([]Op, string) {
	a, b, c := newDevice(t, alice), newDevice(t, bob), newDevice(t, carol)
	base := a.insert(0, "hi")
	b.receive(base...)
	c.receive(base...)
	return slices.Concat(base,
		a.insert(1, "X"),  // hXi
		b.insert(1, "Y!"), // hY!i, en el mismo sitio que la X
		[]Op{c.delete(1)}, // borra la i
		a.insert(3, "Z"),  // hXiZ, detrás de la i que borra carol
	), "hY!XZ"
}

func TestEveryDeliveryOrderGivesTheSameText(t *testing.T) {
	t.Parallel()
	ops, want := scenario(t)
	orders := 0
	var permute func(k int)
	permute = func(k int) {
		if k == len(ops) {
			deliver(t, ops).reads(want)
			orders++
			return
		}
		for i := k; i < len(ops); i++ {
			ops[k], ops[i] = ops[i], ops[k]
			permute(k + 1)
			ops[k], ops[i] = ops[i], ops[k]
		}
	}
	permute(0)
	if orders != 5040 {
		t.Errorf("se han probado %d órdenes de 5040", orders)
	}
}

func TestRepetitionsInAnyOrderGiveTheSameText(t *testing.T) {
	ops, want := scenario(t)
	rng := rand.New(rand.NewPCG(1, 0))
	for range 500 {
		noisy := slices.Clone(ops)
		for range 10 {
			noisy = append(noisy, ops[rng.IntN(len(ops))])
		}
		rng.Shuffle(len(noisy), func(i, j int) { noisy[i], noisy[j] = noisy[j], noisy[i] })
		deliver(t, noisy).reads(want)
	}
}

// missing devuelve lo que le falta a quien tiene ese vector.
func (d device) missing(v Vector) []Op {
	d.t.Helper()
	ops, err := d.Missing(v)
	if err != nil {
		d.t.Fatal(err)
	}
	return ops
}

func TestMissing(t *testing.T) {
	a, b := newDevice(t, alice), newDevice(t, bob)
	fromA, fromB := a.insert(0, "abc"), b.insert(0, "x")
	a.receive(fromB...)
	all := []Op{fromA[0], fromB[0], fromA[1], fromA[2]} // en orden de id
	for _, c := range []struct {
		vector Vector
		want   []Op
	}{
		{Vector{}, all},
		{Vector{alice: 1}, all[1:]},
		{Vector{alice: 2, bob: 1}, all[3:]},
		{Vector{alice: 3, bob: 1}, nil},
		{Vector{alice: 3, bob: 7, carol: 2}, nil}, // el otro tiene más
	} {
		if got := a.missing(c.vector); !slices.Equal(got, c.want) {
			t.Errorf("a quien tiene %v le faltan %+v", c.vector, got)
		}
	}
}

func TestTrimmingTheLog(t *testing.T) {
	a := newDevice(t, alice)
	fromBob := newDevice(t, bob).insert(0, "xy")
	a.receive(fromBob...)
	fromAlice := a.insert(2, "abc")
	before := a.state()
	for _, v := range []Vector{{alice: 1}, {alice: 2, carol: 7}, {alice: 1}} {
		a.TrimLog(v)
	}
	// De alicia solo queda la última.
	if got := a.missing(Vector{alice: 2}); !slices.Equal(got, slices.Concat(fromBob, fromAlice[2:])) {
		t.Errorf("a quien le falta una de alicia se le envían %v", got)
	}
	if ops, err := a.Missing(Vector{alice: 1}); err != ErrNotInLog {
		t.Errorf("a quien le faltan dos se le envían %v, %v", ops, err)
	}
	if a.state() != before {
		t.Errorf("la nota ha cambiado: %s", a.state())
	}
	a.TrimLog(Vector{alice: 9}) // más de las que hay
	next := a.insert(0, "z")
	if got := a.missing(Vector{alice: 3, bob: 2}); !slices.Equal(got, next) {
		t.Errorf("después del recorte se envían %v", got)
	}
}

func TestTwoReplicasConvergeByExchangingVectors(t *testing.T) {
	a, b := newDevice(t, alice), newDevice(t, bob)
	a.insert(0, "hola")
	b.insert(0, "mundo")
	b.delete(4)

	forB, forA := a.missing(b.Vector()), b.missing(a.Vector())
	if len(forB) != 4 || len(forA) != 6 {
		t.Errorf("se envían %d y %d operaciones", len(forB), len(forA))
	}
	a.receive(forA...)
	b.receive(forB...)
	a.reads("mundhola")
	b.reads("mundhola")
	if !maps.Equal(a.Vector(), b.Vector()) {
		t.Errorf("vectores %v y %v", a.Vector(), b.Vector())
	}
	// En una segunda ronda ya no hay nada que enviar.
	if again := append(a.missing(b.Vector()), b.missing(a.Vector())...); len(again) > 0 {
		t.Errorf("se vuelve a enviar %v", again)
	}
}
