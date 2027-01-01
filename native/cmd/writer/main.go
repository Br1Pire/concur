// El programa writer escribe sin parar en un directorio de datos y va diciendo cuántas
// operaciones tiene guardadas. Está hecho para matarlo con kill -9: al volver a arrancarlo
// tiene que haber, como mínimo, las últimas que dijo.
package main

import (
	"fmt"
	"log"
	"math/rand/v2"
	"os"

	"concur/internal/note"
	"concur/internal/store"
)

const (
	author  = "alice/0000000000000001"
	perNote = 5000 // cuando una nota tiene estas operaciones, se pasa a la siguiente
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("uso: writer <directorio>")
	}
	log.Fatal(run(os.Args[1]))
}

func run(dir string) error {
	s, err := store.Open(dir, "n1")
	if err != nil {
		return err
	}
	i, total, err := check(s)
	if err != nil {
		return err
	}
	fmt.Printf("%s, encarnación %s\n", s.Node.ID, s.Node.Incarnation)
	fmt.Println("operaciones a medio escribir, descartadas:", len(s.Torn))
	fmt.Println("al arrancar hay", total)
	for ; ; i++ {
		if total, err = fill(s, i, total); err != nil {
			return err
		}
	}
}

// check comprueba que cada nota dice lo que tiene que decir. Devuelve la primera que no está
// llena y cuántas operaciones hay entre todas.
func check(s *store.Store) (i, total int, err error) {
	for i = 1; ; i++ {
		n, err := s.Note(noteID(i))
		if err != nil {
			return 0, 0, err
		}
		count := n.Vector()[author]
		if n.Text() != text(count) {
			return 0, 0, fmt.Errorf("con %d operaciones, la nota %s dice %q", count, n.ID, n.Text())
		}
		total += count
		if count < perNote {
			return i, total, nil
		}
	}
}

// fill escribe en la nota i hasta llenarla, en lotes de distinto tamaño.
func fill(s *store.Store, i, total int) (int, error) {
	n, err := s.Note(noteID(i))
	if err != nil {
		return 0, err
	}
	device, err := note.New(n.ID)
	if err != nil {
		return 0, err
	}
	if err := device.Merge(n.Snapshot()); err != nil {
		return 0, err
	}
	for count := n.Vector()[author]; count < perNote; {
		size := 1 + rand.IntN(50)
		if rand.IntN(10) == 0 {
			size = 1000 // no cabe en una página, y una caída puede cortar la escritura
		}
		var batch []note.Op
		for range min(size, perNote-count) {
			count++
			ops, err := edit(device, count)
			if err != nil {
				return 0, err
			}
			batch = append(batch, ops...)
		}
		if _, err := n.Apply(batch); err != nil {
			return 0, err
		}
		total += len(batch)
		fmt.Println("guardadas", total)
	}
	return total, nil
}

func noteID(i int) string { return fmt.Sprintf("alice/%016x", i) }

// edit hace la edición número k de una nota: escribe una letra al final y, cada cuatro, borra
// la última. Así, sabiendo cuántas hay, se sabe qué tiene que decir la nota.
func edit(device *note.Note, k int) ([]note.Op, error) {
	end := len(text(k - 1))
	if k%4 == 0 {
		return device.Delete(author, end-1, 1)
	}
	return device.Insert(author, end, letter(k))
}

// text es lo que dice una nota después de sus primeras count ediciones.
func text(count int) string {
	var b []byte
	for k := 1; k <= count; k++ {
		if k%4 == 0 {
			b = b[:len(b)-1]
		} else {
			b = append(b, letter(k)...)
		}
	}
	return string(b)
}

func letter(k int) string { return string(rune('a' + k%26)) }
