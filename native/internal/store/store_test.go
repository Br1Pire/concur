package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"concur/internal/note"
)

const (
	alice  = "alice/7f3a000000000000"
	bob    = "bob/c2e1000000000000"
	noteID = "alice/9c1e000000000000"
)

// device es la réplica de quien escribe: hace operaciones y se las manda al servidor.
type device struct {
	*note.Note
	t      *testing.T
	author string
}

func newDevice(t *testing.T, author string) device {
	t.Helper()
	n, err := note.New(noteID)
	if err != nil {
		t.Fatal(err)
	}
	return device{n, t, author}
}

func (d device) insert(i int, text string) []note.Op {
	d.t.Helper()
	ops, err := d.Insert(d.author, i, text)
	if err != nil {
		d.t.Fatal(err)
	}
	return ops
}

func (d device) delete(i, count int) []note.Op {
	d.t.Helper()
	ops, err := d.Delete(d.author, i, count)
	if err != nil {
		d.t.Fatal(err)
	}
	return ops
}

// all son todas las operaciones que conoce el dispositivo.
func (d device) all() []note.Op {
	d.t.Helper()
	ops, err := d.Missing(note.Vector{})
	if err != nil {
		d.t.Fatal(err)
	}
	return ops
}

// open arranca un servidor sobre dir y devuelve su nota.
func open(t *testing.T, dir string) *Note {
	t.Helper()
	s, err := Open(dir, "n1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	n, err := s.Note(noteID)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// restart para el servidor de n y lo vuelve a arrancar.
func (n *Note) restart(t *testing.T) *Note {
	t.Helper()
	n.store.Close()
	return open(t, n.store.dir)
}

// apply espera que el servidor acepte todas las operaciones.
func (n *Note) apply(t *testing.T, ops []note.Op) {
	t.Helper()
	if accepted, err := n.Apply(ops); err != nil || !slices.Equal(accepted, ops) {
		t.Fatalf("se aceptan %v, %v", accepted, err)
	}
}

// state es la nota entera en JSON. Si dos dan lo mismo, están en el mismo estado.
func state(t *testing.T, n interface{ Snapshot() note.Snapshot }) string {
	t.Helper()
	b, err := json.Marshal(n.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestNotesSurviveARestart(t *testing.T) {
	n := open(t, t.TempDir())
	a, b := newDevice(t, alice), newDevice(t, bob)
	n.apply(t, a.insert(0, "hola"))
	n.apply(t, a.delete(1, 2))
	editor, err := a.Set(alice, "member/bob", `"editor"`)
	if err != nil {
		t.Fatal(err)
	}
	n.apply(t, []note.Op{editor})
	// Una de bob que depende de una letra de alicia que todavía no ha llegado al servidor.
	late := a.insert(2, "s")
	for _, op := range a.all() {
		b.Apply(op)
	}
	waiting := b.insert(3, "!")
	n.apply(t, waiting)

	again := n.restart(t)
	if state(t, again) != state(t, n) {
		t.Errorf("antes:\n%s\ndespués:\n%s", state(t, n), state(t, again))
	}
	if again.inSnapshot != nil {
		t.Error("se ha hecho una instantánea con el log tan corto")
	}
	if got := again.Waiting(); !slices.Equal(got, waiting) {
		t.Errorf("esperan %v", got)
	}
	again.apply(t, late)
	if again.Text() != "has!" {
		t.Errorf("se lee %q", again.Text())
	}
}

// Una caída puede cortar en cualquier byte lo último que se estaba escribiendo. Lo anterior
// sigue ahí, y se puede seguir escribiendo.
func TestALogCutAnywhere(t *testing.T) {
	n := open(t, t.TempDir())
	ops := newDevice(t, alice).insert(0, "sol")
	n.apply(t, ops)
	log := get(t, n.path+".log")
	for size := range len(log) + 1 {
		put(t, n.path+".log", log[:size])
		n = n.restart(t)
		if whole := n.logSize == int64(size); whole != (len(n.store.Torn) == 0) {
			t.Fatalf("con %d bytes, hay cosas a medio escribir en %v", size, n.store.Torn)
		}
		known := n.Vector()[alice]
		if got, want := n.Text(), "sol"[:known]; got != want {
			t.Fatalf("con %d bytes se lee %q y no %q", size, got, want)
		}
		// Quien escribe vuelve a enviar lo que no le confirmaron, y se acepta solo lo que falta.
		if accepted, err := n.Apply(ops); err != nil || len(accepted) != len(ops)-known {
			t.Fatalf("con %d bytes se aceptan %v, %v", size, accepted, err)
		}
		if n = n.restart(t); n.Text() != "sol" {
			t.Fatalf("con %d bytes y lo que faltaba se lee %q", size, n.Text())
		}
	}
}

// Si una operación con un hueco delante llegara al log, el servidor no volvería a arrancar.
func TestOnlyWhatIsAcceptedIsWritten(t *testing.T) {
	n := open(t, t.TempDir())
	ops := newDevice(t, alice).insert(0, "hola")
	n.apply(t, ops[:1])
	// Una repetida, la que toca y una que deja un hueco.
	accepted, err := n.Apply([]note.Op{ops[0], ops[1], ops[3]})
	if err != nil || !slices.Equal(accepted, ops[1:2]) {
		t.Errorf("se aceptan %v, %v", accepted, err)
	}
	if got := get(t, n.path+".log"); !bytes.Equal(got, lines(t, ops[0], ops[1])) {
		t.Errorf("el log es\n%s", got)
	}
}

func TestTheLogIsTrimmed(t *testing.T) {
	n := open(t, t.TempDir())
	n.store.minLog = 1000
	a := newDevice(t, alice)
	var largest, logged, snapshots int64
	for range 200 {
		for _, ops := range [][]note.Op{a.insert(0, "hola"), a.delete(1, 2)} {
			before, snapshot := n.logSize, n.snapshotSize
			n.apply(t, ops)
			if size := int64(len(get(t, n.path+".log"))); size != n.logSize {
				t.Fatalf("el log ocupa %d bytes, y se cuentan %d", size, n.logSize)
			}
			if n.snapshotSize != snapshot {
				before, snapshots = 0, snapshots+n.snapshotSize
			}
			logged += n.logSize - before
			largest = max(largest, n.logSize)
		}
	}
	t.Logf("%d bytes en el log y %d en instantáneas; la última ocupa %d", logged, snapshots, n.snapshotSize)
	// El disco que se usa va con el tamaño de la nota, no con su historia. Y a cambio no se
	// escribe mucho más.
	if largest > 2*n.snapshotSize {
		t.Errorf("la instantánea ocupa %d bytes, y el log ha llegado a %d", n.snapshotSize, largest)
	}
	if snapshots > 2*logged {
		t.Errorf("en el log se han escrito %d bytes, y en instantáneas, %d", logged, snapshots)
	}

	// A quien va poco atrasado se le envía lo que le falta. A quien empieza de cero, ya no.
	behind := a.Vector()
	behind[alice]--
	if err := n.compact(); err != nil {
		t.Fatal(err)
	}
	if ops, err := n.Missing(behind); err != nil || len(ops) != 1 {
		t.Errorf("a quien le falta una se le envían %v, %v", ops, err)
	}
	if _, err := n.Missing(note.Vector{}); err != note.ErrNotInLog {
		t.Errorf("a quien empieza de cero: %v", err)
	}

	n.apply(t, a.insert(0, "fin"))
	again := n.restart(t)
	if got := state(t, again); got != state(t, a) {
		t.Errorf("después de volver queda\n%s\ny el dispositivo tiene\n%s", got, state(t, a))
	}
	if again.logSize != n.logSize || again.snapshotSize != n.snapshotSize {
		t.Errorf("después de volver, el log cuenta %d bytes y la instantánea %d", again.logSize, again.snapshotSize)
	}
}

// Una caída puede pillar la instantánea a medias. En cada paso, lo que hay en el disco basta
// para rehacer la nota.
func TestCrashWhileTrimming(t *testing.T) {
	n := open(t, t.TempDir())
	a := newDevice(t, alice)
	n.apply(t, a.insert(0, "hola"))
	if err := n.compact(); err != nil {
		t.Fatal(err)
	}
	n.apply(t, a.insert(4, " mundo"))
	n.apply(t, a.delete(0, 1))
	want := state(t, n)
	snapshot, log := get(t, n.path+".snapshot"), get(t, n.path+".log")
	if err := n.compact(); err != nil {
		t.Fatal(err)
	}
	newer := get(t, n.path+".snapshot")
	next := a.insert(0, "H")

	for _, step := range []struct {
		name               string
		tmp, snapshot, log []byte
	}{
		{"a medio escribir", newer[:len(newer)/2], snapshot, log},
		{"escrita, pero sin su nombre", newer, snapshot, log},
		{"antes de vaciar el log", nil, newer, log},
		{"terminada", nil, newer, nil},
	} {
		put(t, n.path+".snapshot", step.snapshot)
		put(t, n.path+".log", step.log)
		if step.tmp != nil {
			put(t, n.path+".snapshot.tmp", step.tmp)
		}
		n = n.restart(t)
		if got := state(t, n); got != want {
			t.Errorf("%s: queda\n%s\ny tenía que quedar\n%s", step.name, got, want)
		}
		if _, err := os.Stat(n.path + ".snapshot.tmp"); !os.IsNotExist(err) {
			t.Errorf("%s: el archivo temporal sigue ahí (%v)", step.name, err)
		}
		n.apply(t, next)
		if n = n.restart(t); n.Text() != "Hola mundo" {
			t.Errorf("%s: después se lee %q", step.name, n.Text())
		}
	}
}

// Un servidor que se para muchas veces y recorta el log cada poco acaba igual que una réplica
// en memoria que no se para nunca.
func TestRandomHistoryWithRestarts(t *testing.T) {
	var trims, waited atomic.Int64
	t.Run("seed", func(t *testing.T) {
		for seed := range 20 {
			t.Run(strconv.Itoa(seed), func(t *testing.T) {
				t.Parallel()
				randomHistory(t, rand.New(rand.NewPCG(uint64(seed), 0)), &trims, &waited)
			})
		}
	})
	if trims.Load() < 100 || waited.Load() < 30 {
		t.Errorf("%d vueltas con instantánea y %d operaciones en espera: se prueba poco", trims.Load(), waited.Load())
	}
}

func randomHistory(t *testing.T, rng *rand.Rand, trims, waited *atomic.Int64) {
	n := open(t, t.TempDir())
	memory := newDevice(t, alice)
	devices := []device{newDevice(t, alice), newDevice(t, bob)}
	made := make([][]note.Op, 2)
	check := func() {
		if state(t, n) != state(t, memory) {
			t.Fatalf("queda\n%s\ny en memoria\n%s", state(t, n), state(t, memory))
		}
	}
	for range 300 {
		i := rng.IntN(2)
		d, size := devices[i], len([]rune(devices[i].Text()))
		switch p := rng.IntN(20); {
		case p < 7:
			made[i] = append(made[i], d.insert(rng.IntN(size+1), []string{"a", "sí", "ñu\n"}[rng.IntN(3)])...)
		case p < 10 && size > 0:
			made[i] = append(made[i], d.delete(rng.IntN(size), 1)...)
		case p < 12: // recibe lo del otro antes que el servidor
			if err := d.Merge(devices[1-i].Snapshot()); err != nil {
				t.Fatal(err)
			}
		case p < 18: // envía parte de lo suyo, con algo repetido
			sent := made[i][max(0, n.Vector()[d.author]-rng.IntN(3)):]
			accepted, err := n.Apply(sent[:rng.IntN(len(sent)+1)])
			if err != nil {
				t.Fatal(err)
			}
			for _, op := range accepted {
				memory.Apply(op)
			}
		default:
			check()
			waited.Add(int64(len(n.Waiting())))
			n = n.restart(t)
			n.store.minLog = 300
			if n.inSnapshot != nil {
				trims.Add(1)
			}
			check()
		}
	}
	check()
}

// Si falta o ha cambiado algo de lo guardado, el servidor no arranca. Con un vector que dijera
// menos de lo que confirmó, los demás contarían una copia que ya no existe.
func TestADamagedDirectoryIsNotOpened(t *testing.T) {
	n := open(t, t.TempDir())
	a := newDevice(t, alice)
	n.apply(t, a.insert(0, "hola"))
	if err := n.compact(); err != nil {
		t.Fatal(err)
	}
	n.apply(t, a.insert(0, "sol"))
	n.store.Close()

	node, snapshot, log := n.store.dir+"/node", n.path+".snapshot", n.path+".log"
	entire := map[string][]byte{node: get(t, node), snapshot: get(t, snapshot), log: get(t, log)}
	ops := bytes.SplitAfter(entire[log], []byte("\n"))
	for _, bad := range []struct {
		path string
		data []byte // nil si el archivo ya no está
		want string
	}{
		{log, slices.Concat(ops[0], bytes.Replace(ops[1], []byte(`"o"`), []byte(`"a"`), 1), ops[2]), "la línea 2 está dañada"},
		{log, slices.Concat(ops[0], ops[2]), "línea 2: falta la operación 6 de " + alice},
		{log, lines(t, "hola"), "línea 1: json"},
		{log, lines(t, note.Op{ID: note.ID{Counter: 9, Author: bob}, Seq: 1}), "línea 1: se inserta un solo carácter"},
		{log, nil, "no such file"},
		{snapshot, entire[snapshot][:20], "está dañado"},
		{snapshot, slices.Concat(entire[snapshot], entire[snapshot]), "está dañado"},
		{snapshot, slices.Concat(entire[snapshot], ops[0][:20]), "está dañado"},
		{snapshot, lines(t, "hola"), "json"},
		{snapshot, nil, "línea 1: falta la operación 4 de " + alice},
		{node, entire[node][:20], "está dañado"},
	} {
		os.Remove(bad.path)
		if bad.data != nil {
			put(t, bad.path, bad.data)
		}
		if _, err := Open(n.store.dir, "n1"); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%s: se esperaba %q, y sale %v", bad.path, bad.want, err)
		}
		put(t, bad.path, entire[bad.path])
	}
}

func TestIdentity(t *testing.T) {
	n := open(t, t.TempDir())
	node := n.store.Node
	if node.ID != "n1" || len(node.Incarnation) != 16 {
		t.Errorf("la identidad es %+v", node)
	}
	n = n.restart(t)
	if n.store.Node != node {
		t.Errorf("era %+v, y al volver con su disco es %+v", node, n.store.Node)
	}
	if other := open(t, t.TempDir()); other.store.Node.Incarnation == node.Incarnation {
		t.Error("sin su disco vuelve con la misma encarnación")
	}

	n.store.Close()
	if _, err := Open(n.store.dir, "n2"); err == nil {
		t.Error("el directorio de n1 sirve para n2")
	}
	node.Version++
	if _, err := replace(n.store.dir+"/node", node); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(n.store.dir, "n1"); err == nil {
		t.Error("se abre un formato que no se conoce")
	}
}

// Para el sistema, abrir dos veces desde aquí es como abrir desde dos procesos.
func TestOnlyOneProcessUsesTheDirectory(t *testing.T) {
	n := open(t, t.TempDir())
	if _, err := Open(n.store.dir, "n1"); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Errorf("mientras está abierto: %v", err)
	}
	n.restart(t)
}

func TestNothingIsAcceptedAfterTheDiskFails(t *testing.T) {
	for _, broken := range []struct{ name, file, device string }{
		{"no cabe la operación", ".log", "/dev/full"},
		{"falla el fsync", ".log", "/dev/null"},
		{"no cabe la instantánea", ".snapshot.tmp", "/dev/full"},
	} {
		n := open(t, t.TempDir())
		n.store.minLog = 0
		a := newDevice(t, alice)
		first := a.insert(0, "hola")
		n.apply(t, first)
		before := state(t, n)

		path := n.path + broken.file
		os.Rename(path, path+".bak")
		if err := os.Symlink(broken.device, path); err != nil {
			t.Fatal(err)
		}
		next := a.insert(4, "!")
		if accepted, err := n.Apply(next); !errors.Is(err, ErrDisk) || len(accepted) > 0 {
			t.Errorf("%s: se aceptan %v, %v", broken.name, accepted, err)
		}

		// Aunque el disco se arregle, hasta reiniciar no se acepta nada, en ninguna nota.
		os.Remove(path)
		os.Rename(path+".bak", path)
		other, err := n.store.Note("alice/0000000000000001")
		if err != nil {
			t.Fatal(err)
		}
		if accepted, err := n.Apply(next); !errors.Is(err, ErrDisk) {
			t.Errorf("%s: después se aceptan %v, %v", broken.name, accepted, err)
		}
		if accepted, err := other.Apply(first); !errors.Is(err, ErrDisk) {
			t.Errorf("%s: en otra nota se aceptan %v, %v", broken.name, accepted, err)
		}
		// Lo que había se sigue leyendo, y a quien lo repite se le puede decir que está.
		if accepted, err := n.Apply(first); err != nil || len(accepted) > 0 || state(t, n) != before {
			t.Errorf("%s: se aceptan %v, %v, y queda %s", broken.name, accepted, err, state(t, n))
		}
		n = n.restart(t)
		n.apply(t, next)
	}
}

func TestNotesAreListed(t *testing.T) {
	s := open(t, t.TempDir()).store
	for _, id := range []string{"alice/0000000000000001", "bob/0000000000000002"} {
		n, err := s.Note(id)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := note.New(id)
		ops, _ := a.Insert(alice, 0, "x")
		n.apply(t, ops)
	}
	ids := func(s *Store) []string {
		var ids []string
		for _, n := range s.Notes() {
			ids = append(ids, n.ID)
		}
		slices.Sort(ids)
		return ids
	}
	// open pide además noteID, que se queda vacía: está en memoria, pero no llega al disco.
	if got := ids(s); !slices.Equal(got, []string{"alice/0000000000000001", noteID, "bob/0000000000000002"}) {
		t.Errorf("hay %v", got)
	}
	s.Close()
	s, err := Open(s.dir, "n1")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := ids(s); !slices.Equal(got, []string{"alice/0000000000000001", "bob/0000000000000002"}) {
		t.Errorf("al volver hay %v", got)
	}
}

func TestAMalformedOperationDoesNotStopTheStore(t *testing.T) {
	n := open(t, t.TempDir())
	good := newDevice(t, alice).insert(0, "a")
	bad := note.Op{ID: note.ID{Counter: 9, Author: bob}, Seq: 1}
	if accepted, err := n.Apply(append(good, bad)); err == nil || errors.Is(err, ErrDisk) || len(accepted) > 0 {
		t.Errorf("se aceptan %v, %v", accepted, err)
	}
	n.apply(t, good)
}

// Las notas son independientes: cada una se puede escribir desde una goroutine distinta.
func TestSeveralNotesAtOnce(t *testing.T) {
	n := open(t, t.TempDir())
	n.store.minLog = 2000
	ops := newDevice(t, alice).insert(0, strings.Repeat("hola ", 20))
	id := func(i int) string { return fmt.Sprintf("alice/%016x", i) }
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			n, err := n.store.Note(id(i))
			for batch := range slices.Chunk(ops, 9) {
				if err == nil {
					_, err = n.Apply(batch)
				}
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	s := n.restart(t).store
	for i := range 8 {
		if n, err := s.Note(id(i)); err != nil || n.Text() != strings.Repeat("hola ", 20) {
			t.Errorf("la nota %d dice %q (%v)", i, n.Text(), err)
		}
	}
}
