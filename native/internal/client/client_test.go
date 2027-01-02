package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"concur/internal/note"
)

// device es un dispositivo de prueba. Si se para, lo único que queda es su memory.
type device struct {
	*Client
	t       *testing.T
	network http.RoundTripper
	memory  *Memory
}

func newDevice(t *testing.T, network http.RoundTripper) *device {
	t.Helper()
	d := &device{t: t, network: network, memory: &Memory{}}
	d.open()
	return d
}

// open abre el dispositivo con lo que tuviera guardado, como después de una caída.
func (d *device) open() {
	d.t.Helper()
	c, err := Open(d.memory, "alice", "http://n1", &http.Client{Transport: d.network})
	if err != nil {
		d.t.Fatal(err)
	}
	d.Client = c
}

func (d *device) new() string {
	d.t.Helper()
	id, err := d.New()
	if err != nil {
		d.t.Fatal(err)
	}
	return id
}

func (d *device) insert(id string, i int, text string) {
	d.t.Helper()
	if err := d.Insert(id, i, text); err != nil {
		d.t.Fatal(err)
	}
}

func (d *device) delete(id string, i, count int) {
	d.t.Helper()
	before := []rune(d.text(id))
	if erased, err := d.Delete(id, i, count); err != nil || erased != string(before[i:i+count]) {
		d.t.Fatalf("al borrar %d desde %d de %q, da %q, %v", count, i, string(before), erased, err)
	}
}

func (d *device) ids() []string {
	d.t.Helper()
	ids, err := d.Notes()
	if err != nil {
		d.t.Fatal(err)
	}
	return ids
}

func (d *device) text(id string) string {
	d.t.Helper()
	text, err := d.Text(id)
	if err != nil {
		d.t.Fatal(err)
	}
	return text
}

func (d *device) expect(id, text string, p Progress) {
	d.t.Helper()
	got, err := d.Progress(id)
	if err != nil {
		d.t.Fatal(err)
	}
	if d.text(id) != text || got != p {
		d.t.Errorf("se lee %q con las ediciones %+v, y se esperaba %q con %+v", d.text(id), got, text, p)
	}
}

// state es todo lo que tiene un dispositivo, en JSON.
func (d *device) state() string {
	var all []record
	for _, id := range d.ids() {
		n := d.notes[id]
		s := n.Snapshot()
		all = append(all, record{id, &s, append([]note.Op{}, n.pending...), n.sent, n.confirmed})
	}
	b, err := json.Marshal(all)
	if err != nil {
		d.t.Fatal(err)
	}
	return string(b)
}

// Al volver a abrir un dispositivo está todo, es el mismo autor y sigue numerando donde se quedó.
func TestADeviceKeepsItsEdits(t *testing.T) {
	a := newDevice(t, nil)
	author := a.Author
	first, second := a.new(), a.new()
	a.insert(first, 0, "hola")
	a.insert(second, 0, "otra")
	a.delete(first, 0, 2)
	before := a.state()
	a.open()
	if a.Author != author || a.state() != before {
		t.Errorf("era\n%s\ny al volver es\n%s", before, a.state())
	}
	a.insert(first, 2, "!")
	a.expect(first, "la!", Progress{OnDevice: 7})
	a.expect(second, "otra", Progress{OnDevice: 4})
	for i, op := range a.notes[first].pending {
		if op.Seq != i+1 || op.ID.Author != author {
			t.Errorf("la edición %d es %v, con el número %d", i+1, op.ID, op.Seq)
		}
	}
}

// full es un almacenamiento en el que deja de caber nada. Puede que una parte sí se guardara.
type full struct {
	*Memory
	partial int
}

func (f *full) Append(records ...[]byte) error {
	slices.SortFunc(records, bytes.Compare) // vienen en cualquier orden
	f.Memory.Append(records[:min(f.partial, len(records))]...)
	return errors.New("no cabe")
}

// Lo que no se ha podido guardar no se ve. Desde ahí el dispositivo no hace nada hasta que se
// vuelva a abrir, aunque vuelva a haber sitio.
func TestWhatIsNotSavedIsNotShown(t *testing.T) {
	a := newDevice(t, nil)
	id := a.new()
	a.insert(id, 0, "a")
	a.storage = &full{Memory: a.memory}
	if err := a.Insert(id, 1, "b"); !errors.Is(err, ErrStorage) {
		t.Fatalf("sin sitio, Insert da %v", err)
	}
	a.storage = a.memory
	_, textErr := a.Text(id)
	_, newErr := a.New()
	_, notesErr := a.Notes()
	for name, err := range map[string]error{
		"Insert": a.Insert(id, 1, "b"), "Text": textErr, "New": newErr, "Notes": notesErr,
	} {
		if !errors.Is(err, ErrStorage) {
			t.Errorf("después, %s da %v", name, err)
		}
	}
	a.open()
	a.expect(id, "a", Progress{OnDevice: 1})
}

func TestWhatCannotBeOpened(t *testing.T) {
	a := newDevice(t, nil)
	if _, err := Open(a.memory, "bob", "", nil); err == nil {
		t.Error("el dispositivo de alice se abre para bob")
	}
	if c, err := Open(a.memory, "", "", nil); err != nil || c.Author != a.Author {
		t.Errorf("sin decir el usuario: %v", err)
	}
	for _, user := range []string{"", "Al", "alice/7f3a"} {
		if _, err := Open(&Memory{}, user, "", nil); err == nil {
			t.Errorf("se crea un dispositivo para %q", user)
		}
	}
	for _, bad := range []string{`{"version": 2, "author": "` + a.Author + `"}`, `hola`} {
		if _, err := Open(&Memory{records: [][]byte{[]byte(bad)}}, "alice", "", nil); err == nil {
			t.Errorf("se abre %s", bad)
		}
	}
	if err := a.Insert("alice/0000000000000001", 0, "x"); err == nil {
		t.Error("se edita una nota que no existe")
	}
	id := a.new()
	a.insert(id, 0, "hola")
	for _, err := range []error{a.Insert(id, -2, "x"), a.Insert(id, 5, "x")} {
		if err == nil {
			t.Error("se escribe en una posición que no existe")
		}
	}
	for _, place := range [][2]int{{-1, 1}, {4, 1}, {3, 2}, {0, -1}} {
		if erased, err := a.Delete(id, place[0], place[1]); err == nil {
			t.Errorf("borra %q en %v", erased, place)
		}
	}
	a.expect(id, "hola", Progress{OnDevice: 4})
}
