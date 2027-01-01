// Package store guarda en el disco lo que tiene un servidor y lo recupera al arrancar. Nada
// cuenta como recibido hasta que está en el disco: por eso el vector de una nota dice lo que
// este servidor tiene guardado de verdad, y los demás pueden contarlo como una copia.
package store

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"concur/internal/note"
)

// Store es el directorio de datos de un servidor:
//
//	notes/<nota>.log    las operaciones que ha aceptado, en orden
//
// Se puede usar desde varias goroutines, pero cada nota, solo desde una a la vez.
type Store struct {
	Torn []string // las notas que tenían al final algo a medio escribir, ya descartado

	dir   string
	mu    sync.Mutex // protege notes
	notes map[string]*Note
}

// Open abre un directorio de datos o, si no existe, lo crea. Cuando termina ya está todo en
// memoria, y el servidor puede empezar a atender.
func Open(dir string) (*Store, error) {
	s := &Store{dir: dir, notes: map[string]*Note{}}
	if err := os.MkdirAll(filepath.Join(dir, "notes"), 0o700); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(filepath.Join(dir, "notes"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		name, isLog := strings.CutSuffix(f.Name(), ".log")
		if !isLog {
			continue
		}
		n, err := s.Note(strings.Replace(name, ".", "/", 1))
		if err != nil {
			return nil, err
		}
		if err := n.load(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Note devuelve una nota. Si no existe la crea vacía, y llega al disco con su primera
// operación.
func (s *Store) Note(id string) (*Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := s.notes[id]; n != nil {
		return n, nil
	}
	replica, err := note.New(id)
	if err != nil {
		return nil, err
	}
	// Un nombre de usuario no lleva puntos, así que del archivo se vuelve a sacar el id.
	path := filepath.Join(s.dir, "notes", strings.Replace(id, "/", ".", 1))
	n := &Note{Note: replica, ID: id, store: s, path: path}
	s.notes[id] = n
	return n, nil
}
