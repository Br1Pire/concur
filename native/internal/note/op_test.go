package note

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	alice = "alice/7f3a000000000000"
	bob   = "bob/c2e1000000000000"
	carol = "carol/0b2d000000000000"
	dave  = "dave/5e9a000000000000"
)

func TestIDsAreOrderedByCounterThenAuthor(t *testing.T) {
	sorted := []ID{{1, alice}, {1, bob}, {2, alice}, {10, alice}, {10, carol}}
	shuffled := []ID{sorted[3], sorted[1], sorted[4], sorted[0], sorted[2]}
	slices.SortFunc(shuffled, ID.Compare)
	if !slices.Equal(shuffled, sorted) {
		t.Errorf("orden %v", shuffled)
	}
}

func TestParseID(t *testing.T) {
	id, err := ParseID("42@" + alice)
	if err != nil || id != (ID{42, alice}) || id.String() != "42@"+alice {
		t.Errorf("%v, %v", id, err)
	}
	for _, bad := range []string{
		"", "42", "@" + alice, "0@" + alice, "-1@" + alice, "042@" + alice, "4 2@" + alice,
		"42@alice", "42@Alice/7f3a000000000000", "42@al/7f3a000000000000", "42@alice/7f3a",
		"42@alice/7F3A000000000000", "42@" + alice + "0", "42@" + alice + "\n",
		"9999999999999999@" + alice, // no cabe ninguna nota de verdad ahí
	} {
		if id, err := ParseID(bad); err == nil {
			t.Errorf("%q se acepta como %v", bad, id)
		}
	}
}

// contractJSON devuelve los ejemplos JSON del contrato. Allí los ids van acortados a 4
// cifras, y aquí se completan con ceros.
func contractJSON(t *testing.T) []string {
	t.Helper()
	doc, err := os.ReadFile("../../../docs/CONTRATO-2.0.md")
	if err != nil {
		t.Fatal(err)
	}
	full := regexp.MustCompile(`(/[0-9a-f]{4})"`).ReplaceAllString(string(doc), `${1}000000000000"`)
	var blocks []string
	for _, m := range regexp.MustCompile("(?s)```json\n(.*?)```").FindAllStringSubmatch(full, -1) {
		blocks = append(blocks, m[1])
	}
	if len(blocks) != 4 {
		t.Fatalf("el contrato tiene %d ejemplos, y se esperaban 4", len(blocks))
	}
	return blocks
}

func TestOperationsOfTheContract(t *testing.T) {
	want := []Op{
		{ID: ID{42, alice}, Seq: 17, After: ID{41, bob}, Char: "x"},
		{ID: ID{43, alice}, Seq: 18, Target: ID{40, bob}},
		{ID: ID{44, alice}, Seq: 19, Set: "member/carol", Value: `"reader"`},
	}
	lines := strings.Split(strings.TrimSpace(contractJSON(t)[0]), "\n")
	if len(lines) != len(want) {
		t.Fatalf("hay %d operaciones", len(lines))
	}
	for i, line := range lines {
		var op Op
		if err := json.Unmarshal([]byte(line), &op); err != nil {
			t.Fatal(err)
		}
		if op != want[i] || op.check() != nil {
			t.Errorf("%s\nse lee como %+v, %v", line, op, op.check())
		}
		// Y al escribirla sale igual, salvo los espacios.
		if b, _ := json.Marshal(op); string(b) != strings.ReplaceAll(line, " ", "") {
			t.Errorf("%s\nse escribe %s", line, b)
		}
	}
}

func TestNullIsNotTheSameAsNoValue(t *testing.T) {
	for text, want := range map[string]Value{
		`{"id": "1@` + alice + `", "seq": 1, "set": "member/bob", "value": null}`: "null",
		`{"id": "1@` + alice + `", "seq": 1, "set": "member/bob"}`:                "",
	} {
		var op Op
		if err := json.Unmarshal([]byte(text), &op); err != nil || op.Value != want {
			t.Errorf("%s: valor %q, %v", text, op.Value, err)
		}
		if b, _ := json.Marshal(op); strings.Contains(string(b), "value") != (want != "") {
			t.Errorf("se escribe %s", b)
		}
	}
}

func TestMalformedOperations(t *testing.T) {
	id, old := ID{5, alice}, ID{4, bob}
	for name, op := range map[string]Op{
		"sin id":               {Seq: 1, Char: "x"},
		"sin número":           {ID: id, Char: "x"},
		"vacía":                {ID: id, Seq: 1},
		"dos caracteres":       {ID: id, Seq: 1, Char: "xy"},
		"ancla posterior":      {ID: id, Seq: 1, After: ID{5, bob}, Char: "x"},
		"borra algo posterior": {ID: id, Seq: 1, Target: ID{6, bob}},
		"inserta y borra":      {ID: id, Seq: 1, Char: "x", Target: old},
		"borra detrás de":      {ID: id, Seq: 1, After: old, Target: old},
		"dato sin valor":       {ID: id, Seq: 1, Set: "trash"},
		"valor sin dato":       {ID: id, Seq: 1, Value: "true"},
		"letra con valor":      {ID: id, Seq: 1, Char: "x", Value: "true"},
	} {
		if op.check() == nil {
			t.Errorf("%s: se da por buena", name)
		}
	}
	for _, char := range []string{"x", "ñ", "\n", "🙂"} {
		if err := (Op{ID: id, Seq: 1, Char: char}).check(); err != nil {
			t.Errorf("%q: %v", char, err)
		}
	}
}
