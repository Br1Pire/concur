package note

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

// merge junta con la réplica el state de otra.
func (d device) merge(state string) {
	d.t.Helper()
	var s Snapshot
	if err := json.Unmarshal([]byte(state), &s); err != nil {
		d.t.Fatal(err)
	}
	if err := d.Merge(s); err != nil {
		d.t.Fatal(err)
	}
}

// state es la instantánea en JSON. Si dos réplicas dan lo mismo, están en el mismo estado.
func (d device) state() string {
	d.t.Helper()
	b, err := json.Marshal(d.Snapshot())
	if err != nil {
		d.t.Fatal(err)
	}
	return string(b)
}

func TestSnapshotOfTheContract(t *testing.T) {
	text := strings.ReplaceAll(strings.ReplaceAll(contractJSON(t)[3], "\n", ""), " ", "")
	var s Snapshot
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatal(err)
	}
	d := newDevice(t, carol)
	if err := d.Merge(s); err != nil {
		t.Fatal(err)
	}
	d.reads("ha!")
	d.hasRole("bob", "editor")
	if d.state() != text {
		t.Errorf("del contrato:\n%s\nsale:\n%s", text, d.state())
	}
}

// Los ejemplos de petición y respuesta: alicia y bob escriben a la vez detrás de la 41.
func TestSyncOfTheContract(t *testing.T) {
	type message struct {
		Notes map[string]struct {
			Vector Vector
			Ops    []Op
		}
	}
	var request, response message
	blocks := contractJSON(t)
	if err := errors.Join(json.Unmarshal([]byte(blocks[1]), &request),
		json.Unmarshal([]byte(blocks[2]), &response)); err != nil {
		t.Fatal(err)
	}
	fromAlice, fromServer := request.Notes[noteID], response.Notes[noteID]

	start := Snapshot{Vector: fromAlice.Vector, Clock: 41, Text: []Span{{41, ID{41, bob}, ""}}}
	a, server := newDevice(t, alice), newDevice(t, dave)
	for _, d := range []device{a, server} {
		if err := d.Merge(start); err != nil {
			t.Fatal(err)
		}
	}
	a.receive(fromAlice.Ops...)
	server.receive(fromServer.Ops...)
	if got := server.missing(fromAlice.Vector); !slices.Equal(got, fromServer.Ops) {
		t.Errorf("el servidor responde %+v", got)
	}
	server.receive(fromAlice.Ops...)
	a.receive(fromServer.Ops...)
	a.reads("yx")
	server.reads("yx")
	if got, _ := json.Marshal(server.Vector()); string(got) != toJSON(t, fromServer.Vector) {
		t.Errorf("el servidor queda con el vector %s", got)
	}
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEmptySnapshot(t *testing.T) {
	d := newDevice(t, alice)
	if got := d.state(); got != `{"vector":{},"clock":0,"text":[],"meta":{},"waiting":[]}` {
		t.Errorf("sale %s", got)
	}
	d.merge(newDevice(t, bob).state())
	d.reads("")
}

func TestTombstonesTravelInRangesAndWithoutTheirCharacter(t *testing.T) {
	a, b := newDevice(t, alice), newDevice(t, bob)
	a.insert(0, "abcdefg")
	b.merge(a.state())
	b.insert(4, "X") // abcdXefg
	for range 5 {
		b.delete(1) // quedan la a, la f y la g
	}
	b.delete(2)
	b.reads("af")
	want := []Span{
		{1, ID{1, alice}, "a"},
		{2, ID{4, alice}, ""}, // b, c y d
		{8, ID{8, bob}, ""},   // la X es de otro autor
		{5, ID{5, alice}, ""}, // e
		{6, ID{6, alice}, "f"},
		{7, ID{7, alice}, ""}, // g, borrada, pero no va seguida de la e
	}
	if got := b.Snapshot().Text; !slices.Equal(got, want) {
		t.Errorf("sale %+v", got)
	}
	if want := `["2..4@` + alice + `"]`; !strings.Contains(b.state(), want) {
		t.Errorf("no aparece %s en %s", want, b.state())
	}
}

// Un dispositivo que recibe una instantánea no pierde lo que había escrito sin conexión.
func TestMergingKeepsPendingOperations(t *testing.T) {
	a, server := newDevice(t, alice), newDevice(t, dave)
	server.receive(a.insert(0, "hola")...)
	b := newDevice(t, bob)
	b.merge(server.state())
	server.receive(b.insert(4, "!")...)
	pending := a.insert(4, "?")

	a.merge(server.state())
	a.reads("hola!?")
	if got := a.missing(server.Vector()); !slices.Equal(got, pending) {
		t.Errorf("al servidor le faltan %+v", got)
	}
	// De bob solo conoce lo que traía la instantánea, así que no puede dar sus operaciones.
	if _, err := a.Missing(Vector{}); err != ErrNotInLog {
		t.Errorf("error %v", err)
	}
}

func TestSnapshotDoesNotChangeAfterwards(t *testing.T) {
	a := newDevice(t, alice)
	a.insert(0, "hola")
	a.set("member/bob", `"editor"`)
	s := a.Snapshot()
	before := toJSON(t, s)
	a.delete(0)
	a.set("member/bob", "null")
	if after := toJSON(t, s); after != before {
		t.Errorf("la instantánea era\n%s\ny ahora es\n%s", before, after)
	}
}

func TestInvalidSnapshotsChangeNothing(t *testing.T) {
	a := newDevice(t, alice)
	a.insert(0, "hola")
	a.delete(1)
	before := a.state()
	const head = `{"vector": {"` + bob + `": 3}, "clock": 9, `
	for name, text := range map[string]string{
		"id mal escrito":                  head + `"text": [["1@bob", "x"]]}`,
		"elemento vacío":                  head + `"text": [[]]}`,
		"elemento de tres":                head + `"text": [["1@` + bob + `", "x", "y"]]}`,
		"dos letras":                      head + `"text": [["1@` + bob + `", "xy"]]}`,
		"letra vacía":                     head + `"text": [["1@` + bob + `", ""]]}`,
		"rango al revés":                  head + `"text": [["3..2@` + bob + `"]]}`,
		"rango desde cero":                head + `"text": [["0..2@` + bob + `"]]}`,
		"rango sin principio":             head + `"text": [["..2@` + bob + `"]]}`,
		"rango con letra":                 head + `"text": [["1..2@` + bob + `", "x"]]}`,
		"más caracteres que el vector":    head + `"text": [["1..3@` + bob + `"], ["4@` + bob + `", "x"]]}`,
		"rango enorme":                    head + `"text": [["1..999999999999999@` + bob + `"]]}`,
		"autor que no está":               head + `"text": [["1@` + carol + `", "x"]]}`,
		"id mayor que el reloj":           head + `"text": [["10@` + bob + `", "x"]]}`,
		"dato sin valor":                  head + `"meta": {"trash": {"id": "1@` + bob + `"}}}`,
		"dato posterior al reloj":         head + `"meta": {"trash": {"id": "10@` + bob + `", "value": true}}}`,
		"espera mal formada":              head + `"waiting": [{"id": "2@` + bob + `", "seq": 2}]}`,
		"espera que no está en el vector": head + `"waiting": [{"id": "5@` + bob + `", "seq": 4, "target": "1@` + carol + `"}]}`,
		"espera posterior al reloj":       head + `"waiting": [{"id": "10@` + bob + `", "seq": 3, "target": "1@` + carol + `"}]}`,
	} {
		var s Snapshot
		err := json.Unmarshal([]byte(text), &s)
		if err == nil {
			err = a.Merge(s)
		}
		if err == nil {
			t.Errorf("%s: se da por buena", name)
		}
		if a.state() != before {
			t.Fatalf("%s: cambia la nota", name)
		}
	}
}
