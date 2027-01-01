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
//	notes/<nota>.snapshot    la nota entera, sin su historia
//	notes/<nota>.log         las operaciones aceptadas desde entonces, en orden
//
// Se puede usar desde varias goroutines, pero cada nota, solo desde una a la vez.
type Store struct {
	Torn []string // las notas que tenían al final algo a medio escribir, ya descartado

	dir    string
	minLog int64      // por debajo de este tamaño, un log no se recorta
	mu     sync.Mutex // protege notes
	notes  map[string]*Note
}

// Open abre un directorio de datos o, si no existe, lo crea. Cuando termina ya está todo en
// memoria, y el servidor puede empezar a atender.
func Open(dir string) (*Store, error) {
	s := &Store{dir: dir, minLog: 64 << 10, notes: map[string]*Note{}}
	if err := os.MkdirAll(filepath.Join(dir, "notes"), 0o700); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(filepath.Join(dir, "notes"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		ext := filepath.Ext(f.Name())
		id := strings.Replace(strings.TrimSuffix(f.Name(), ext), ".", "/", 1)
		switch {
		case ext == ".tmp": // una instantánea que no se terminó
			err = os.Remove(filepath.Join(dir, "notes", f.Name()))
		case (ext == ".log" || ext == ".snapshot") && s.notes[id] == nil:
			err = s.load(id)
		}
		if err != nil {
			return nil, err
		}
	}
	return s, nil
}

// load trae del disco la nota con ese id.
func (s *Store) load(id string) error {
	n, err := s.Note(id)
	if err != nil {
		return err
	}
	return n.load()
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
