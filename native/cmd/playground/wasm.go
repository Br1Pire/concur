//go:build js

package main

import (
	"encoding/json"
	"strings"
	"syscall/js"

	"concur/internal/note"
)

// Dos réplicas de la misma nota, cada una con su autor.
var (
	authors  = []string{"alice/7f3a000000000000", "bob/c2e1000000000000"}
	replicas []*note.Note
)

func main() {
	for range authors {
		n, err := note.New("alice/9c1e000000000000")
		if err != nil {
			panic(err)
		}
		replicas = append(replicas, n)
	}
	// La página llama a estas funciones, y r dice en qué réplica.
	js.Global().Set("core", map[string]any{
		// insert(r, posición, texto)
		"insert": js.FuncOf(func(_ js.Value, args []js.Value) any {
			r := args[0].Int()
			return show(replicas[r].Insert(authors[r], args[1].Int(), args[2].String()))
		}),
		// delete(r, posición, cuántos)
		"delete": js.FuncOf(func(_ js.Value, args []js.Value) any {
			r := args[0].Int()
			return show(replicas[r].Delete(authors[r], args[1].Int(), args[2].Int()))
		}),
		// text(r)
		"text": js.FuncOf(func(_ js.Value, args []js.Value) any {
			return replicas[args[0].Int()].Text()
		}),
		// exchange()
		"exchange": js.FuncOf(func(js.Value, []js.Value) any {
			give(replicas[0], replicas[1])
			give(replicas[1], replicas[0])
			return nil
		}),
	})
	select {} // si main acabara, la página ya no podría llamar a las funciones
}

// show devuelve las operaciones en JSON, una por línea, o el error.
func show(ops []note.Op, err error) string {
	if err != nil {
		return err.Error()
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	for _, op := range ops {
		enc.Encode(op)
	}
	return b.String()
}

// give le pasa a una réplica las operaciones de la otra que le faltan.
func give(from, to *note.Note) {
	ops, err := from.Missing(to.Vector())
	if err != nil {
		panic(err)
	}
	for _, op := range ops {
		if _, err := to.Apply(op); err != nil {
			panic(err)
		}
	}
}
