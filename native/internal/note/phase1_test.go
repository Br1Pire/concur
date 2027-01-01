package note

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"testing"
)

// Las historias de testdata/phase1.jsonl se hicieron con el núcleo del prototipo de la Fase 1
// (scripts/phase1_cases.py). Con las mismas operaciones, el texto tiene que ser el mismo.
func TestSameTextAsThePhase1Prototype(t *testing.T) {
	f, err := os.Open("testdata/phase1.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rng := rand.New(rand.NewPCG(1, 0))
	cases := 0
	for dec := json.NewDecoder(f); dec.More(); cases++ {
		var c struct {
			Ops  []Op
			Text string
		}
		if err := dec.Decode(&c); err != nil {
			t.Fatal(err)
		}
		deliver(t, c.Ops).reads(c.Text)
		rng.Shuffle(len(c.Ops), func(i, j int) { c.Ops[i], c.Ops[j] = c.Ops[j], c.Ops[i] })
		deliver(t, c.Ops).reads(c.Text)
	}
	if cases == 0 {
		t.Error("el archivo no tiene historias")
	}
}
