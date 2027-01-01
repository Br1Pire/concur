package api

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"testing"

	"concur/internal/note"
)

const (
	alice = "alice/7f3a000000000000"
	bob   = "bob/c2e1000000000000"
	carol = "carol/0b2d000000000000"
	noteA = "alice/9c1e000000000000"
	noteC = "carol/31c0000000000000"
)

// contractJSON devuelve los ejemplos JSON de la sección 5.1 del contrato. Allí los ids van
// acortados a 4 cifras, y aquí se completan con ceros.
func contractJSON(t *testing.T) (request, response string) {
	t.Helper()
	doc, err := os.ReadFile("../../../docs/CONTRATO-2.0.md")
	if err != nil {
		t.Fatal(err)
	}
	full := regexp.MustCompile(`(/[0-9a-f]{4})"`).ReplaceAllString(string(doc), `${1}000000000000"`)
	section := regexp.MustCompile("(?s)### 5.1 (.*?)### 5.2 ").FindString(full)
	blocks := regexp.MustCompile("(?s)```json\n(.*?)```").FindAllStringSubmatch(section, -1)
	if len(blocks) != 2 {
		t.Fatalf("la sección 5.1 tiene %d ejemplos, y se esperaban 2", len(blocks))
	}
	return blocks[0][1], blocks[1][1]
}

// same dice si dos textos JSON valen lo mismo, sin mirar los espacios ni el orden de los campos.
func same(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(x, y)
}

func TestMessagesOfTheContract(t *testing.T) {
	request, response := contractJSON(t)
	x := note.Op{ID: note.ID{Counter: 42, Author: alice}, Seq: 17, After: note.ID{Counter: 41, Author: bob}, Char: "x"}
	y := note.Op{ID: note.ID{Counter: 42, Author: bob}, Seq: 26, After: note.ID{Counter: 41, Author: bob}, Char: "y"}

	for _, c := range []struct {
		text      string
		got, want any
	}{
		{request, &SyncRequest{}, &SyncRequest{Notes: map[string]Update{
			noteA: {Vector: note.Vector{alice: 16, bob: 25}, Ops: []note.Op{x}},
			noteC: {Vector: note.Vector{carol: 9}, Ops: []note.Op{}},
		}}},
		{response, &SyncResponse{}, &SyncResponse{Server: "n2", CanConfirm: true, Notes: map[string]Result{
			noteA: {Status: 200, State: &State{
				Confirmed: 16, Vector: note.Vector{alice: 17, bob: 26}, Ops: []note.Op{y},
			}},
			noteC: {Status: 403},
		}}},
	} {
		if err := json.Unmarshal([]byte(c.text), c.got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s\nse lee como\n%+v", c.text, c.got)
		}
		if b, _ := json.Marshal(c.want); !same(t, string(b), c.text) {
			t.Errorf("%s\nse escribe\n%s", c.text, b)
		}
	}
}

// Un campo que falta y un campo vacío no dicen lo mismo: a quien está al día se le responde
// con ops vacío, y a quien no puede leer la nota, sin ops.
func TestEmptyFieldsAreNotLost(t *testing.T) {
	for _, c := range []struct {
		result Result
		want   string
	}{
		{Result{Status: 403}, `{"status":403}`},
		{Result{200, &State{Vector: note.Vector{}, Ops: []note.Op{}}}, `{"status":200,"confirmed":0,"vector":{},"ops":[]}`},
		{Result{200, &State{Vector: note.Vector{}, Snapshot: &note.Snapshot{}}},
			`{"status":200,"confirmed":0,"vector":{},
			  "snapshot":{"vector":null,"clock":0,"text":null,"meta":null,"waiting":null}}`},
	} {
		if b, err := json.Marshal(c.result); err != nil || !same(t, string(b), c.want) {
			t.Errorf("se escribe %s, %v", b, err)
		}
	}
}
