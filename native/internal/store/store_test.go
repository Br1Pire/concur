package store

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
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
func open(t *testing.T, dir string) (*Store, *Note) {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.Note(noteID)
	if err != nil {
		t.Fatal(err)
	}
	return s, n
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
	dir := t.TempDir()
	_, n := open(t, dir)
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

	_, again := open(t, dir)
	if state(t, again) != state(t, n) {
		t.Errorf("antes:\n%s\ndespués:\n%s", state(t, n), state(t, again))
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
	dir := t.TempDir()
	_, n := open(t, dir)
	ops := newDevice(t, alice).insert(0, "sol")
	n.apply(t, ops)
	log := get(t, n.path+".log")
	for size := range len(log) + 1 {
		put(t, n.path+".log", log[:size])
		s, cut := open(t, dir)
		if whole := cut.logSize == int64(size); whole != (len(s.Torn) == 0) {
			t.Fatalf("con %d bytes, hay cosas a medio escribir en %v", size, s.Torn)
		}
		known := cut.Vector()[alice]
		if got, want := cut.Text(), "sol"[:known]; got != want {
			t.Fatalf("con %d bytes se lee %q y no %q", size, got, want)
		}
		// Quien escribe vuelve a enviar lo que no le confirmaron, y se acepta solo lo que falta.
		if accepted, err := cut.Apply(ops); err != nil || len(accepted) != len(ops)-known {
			t.Fatalf("con %d bytes se aceptan %v, %v", size, accepted, err)
		}
		if _, again := open(t, dir); again.Text() != "sol" {
			t.Fatalf("con %d bytes y lo que faltaba se lee %q", size, again.Text())
		}
	}
}

func TestADamagedLogIsNotOpened(t *testing.T) {
	dir := t.TempDir()
	_, n := open(t, dir)
	n.apply(t, newDevice(t, alice).insert(0, "sol"))
	log := bytes.SplitAfter(get(t, n.path+".log"), []byte("\n"))
	for _, bad := range []struct {
		log  []byte
		want string
	}{
		{slices.Concat(log[0], bytes.Replace(log[1], []byte(`"o"`), []byte(`"a"`), 1), log[2]), "la línea 2 está dañada"},
		{slices.Concat(log[0], log[2]), "línea 2: falta la operación 2 de " + alice},
		{lines(t, "hola"), "línea 1: json"},
	} {
		put(t, n.path+".log", bad.log)
		if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("se esperaba %q, y sale %v", bad.want, err)
		}
	}
}
